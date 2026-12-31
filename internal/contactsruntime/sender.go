package contactsruntime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/contacts"
	busruntime "github.com/quailyquaily/mistermorph/internal/bus"
	linebus "github.com/quailyquaily/mistermorph/internal/bus/adapters/line"
	mixinbus "github.com/quailyquaily/mistermorph/internal/bus/adapters/mixin"
	slackbus "github.com/quailyquaily/mistermorph/internal/bus/adapters/slack"
	telegrambus "github.com/quailyquaily/mistermorph/internal/bus/adapters/telegram"
	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
	larkapi "github.com/quailyquaily/mistermorph/internal/larkapi"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/mixinapi"
	"github.com/quailyquaily/mistermorph/internal/slackclient"
	"github.com/quailyquaily/mistermorph/internal/telegramapi"
)

const defaultTelegramBaseURL = "https://api.telegram.org"
const defaultSlackBaseURL = "https://slack.com/api"
const defaultLineBaseURL = "https://api.line.me"
const defaultLarkBaseURL = "https://open.feishu.cn/open-apis"

type SenderOptions struct {
	TelegramBotToken string
	TelegramBaseURL  string
	// SlackBotToken and SlackBaseURL are what a Slack message is sent with when no Slack channel
	// runs in this process. SlackCredentials, when set, is asked first, at the first such send:
	// the token and address it gives come before these, each when it is not empty.
	SlackBotToken    string
	SlackBaseURL     string
	SlackCredentials func() (botToken, baseURL string)
	// LineChannelToken and LineBaseURL are what a LINE message is pushed with when no LINE channel
	// runs in this process. LineCredentials, when set, is asked first, at the first such push:
	// the token and address it gives come before these, each when it is not empty.
	LineChannelToken string
	LineBaseURL      string
	LineCredentials  func() (channelAccessToken, baseURL string)
	// LarkAppID, LarkAppSecret and LarkBaseURL are what a Lark message is sent with when no Lark
	// channel runs in this process. LarkCredentials, when set, is asked first, at the first such
	// send: what it gives comes before these, each when it is not empty.
	LarkAppID       string
	LarkAppSecret   string
	LarkBaseURL     string
	LarkCredentials func() (appID, appSecret, baseURL string)
	// MixinKeystoreFile is the keystore file a Mixin message is sent with when no Mixin channel
	// runs in this process. MixinCredentials, when set, is asked first, at the first such send:
	// the keystore it gives (as JSON) comes before the file, and its API address is used when it
	// is not empty.
	MixinKeystoreFile string
	MixinCredentials  func() (keystoreJSON, apiBaseURL string)
	// AgentLinkStateDir is the state dir of the runtime whose Agent Link node sends to mm: contacts.
	AgentLinkStateDir string
	BusMaxInFlight    int
	Logger            *slog.Logger
}

type RoutingSender struct {
	bus               *busruntime.Inproc
	telegramDelivery  *telegrambus.DeliveryAdapter
	slackDelivery     *slackbus.DeliveryAdapter
	lineDelivery      *linebus.DeliveryAdapter
	mixinDelivery     *mixinbus.DeliveryAdapter
	telegramClient    *http.Client
	lineClient        *http.Client
	slackPoster       *slackclient.Client
	slackPosterOnce   sync.Once
	slackBotToken     string
	slackBaseURL      string
	slackCredentials  func() (string, string)
	telegramBaseURL   string
	telegramBotToken  string
	lineBaseURL       string
	lineToken         string
	lineCredentials   func() (string, string)
	lineOnce          sync.Once
	lark              *larkapi.Client
	larkOnce          sync.Once
	larkAppID         string
	larkAppSecret     string
	larkBaseURL       string
	larkCredentials   func() (string, string, string)
	mixinClient       mixinSenderClient
	mixinBotID        string
	mixinMessages     *mixinapi.MessageSender
	mixinKeystoreFile string
	mixinCredentials  func() (string, string)
	mixinOnce         sync.Once
	mixinInitErr      error
	agentLinkStateDir string
	logger            *slog.Logger
	pendingMu         sync.Mutex
	pending           map[string]chan deliveryResult
	closeOnce         sync.Once
}

type deliveryResult struct {
	accepted bool
	deduped  bool
	err      error
}

type larkSendTarget struct {
	ReceiveIDType string
	ReceiveID     string
}

type mixinSendTarget struct {
	UserID         string
	ConversationID string
	// IdentityNumber is the Mixin ID (the number on a profile) of a person whose UUID is not
	// known: only the running Mixin channel can look them up.
	IdentityNumber string
}

type mixinSenderClient interface {
	ReadConversation(context.Context, string) (mixinapi.Conversation, error)
	CreateContactConversation(context.Context, string) (mixinapi.Conversation, error)
	SendMessages(context.Context, []mixinapi.MessageRequest) error
	CreateAttachment(context.Context) (mixinapi.Attachment, error)
	UploadAttachment(ctx context.Context, attachment mixinapi.Attachment, contentType string, size int64, source io.Reader) error
}

func NewRoutingSender(ctx context.Context, opts SenderOptions) (*RoutingSender, error) {
	if ctx == nil {
		return nil, fmt.Errorf("context is required")
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelWarn}))
	}

	baseURL := strings.TrimSpace(opts.TelegramBaseURL)
	if baseURL == "" {
		baseURL = defaultTelegramBaseURL
	}
	slackBaseURL := strings.TrimSpace(opts.SlackBaseURL)
	if slackBaseURL == "" {
		slackBaseURL = defaultSlackBaseURL
	}
	lineBaseURL := strings.TrimSpace(opts.LineBaseURL)
	if lineBaseURL == "" {
		lineBaseURL = defaultLineBaseURL
	}
	larkBaseURL := strings.TrimSpace(opts.LarkBaseURL)
	if larkBaseURL == "" {
		larkBaseURL = defaultLarkBaseURL
	}

	maxInFlight := opts.BusMaxInFlight
	if maxInFlight <= 0 {
		maxInFlight = 64
	}
	inprocBus, err := busruntime.StartInproc(busruntime.BootstrapOptions{
		MaxInFlight: maxInFlight,
		Logger:      logger,
		Component:   "contactsruntime_sender",
	})
	if err != nil {
		return nil, err
	}

	sender := &RoutingSender{
		agentLinkStateDir: strings.TrimSpace(opts.AgentLinkStateDir),
		bus:               inprocBus,
		telegramClient:    &http.Client{Timeout: 30 * time.Second},
		lineClient:        &http.Client{Timeout: 30 * time.Second},
		telegramBaseURL:   baseURL,
		telegramBotToken:  strings.TrimSpace(opts.TelegramBotToken),
		lineBaseURL:       lineBaseURL,
		lineToken:         strings.TrimSpace(opts.LineChannelToken),
		lineCredentials:   opts.LineCredentials,
		slackBotToken:     strings.TrimSpace(opts.SlackBotToken),
		slackBaseURL:      slackBaseURL,
		slackCredentials:  opts.SlackCredentials,
		logger:            logger,
		pending:           make(map[string]chan deliveryResult),
		mixinKeystoreFile: strings.TrimSpace(opts.MixinKeystoreFile),
		mixinCredentials:  opts.MixinCredentials,
	}
	sender.larkAppID, sender.larkAppSecret, sender.larkBaseURL = strings.TrimSpace(opts.LarkAppID), strings.TrimSpace(opts.LarkAppSecret), larkBaseURL
	sender.larkCredentials = opts.LarkCredentials
	sender.telegramDelivery, err = telegrambus.NewDeliveryAdapter(telegrambus.DeliveryAdapterOptions{
		SendText: sender.sendTelegramTarget,
	})
	if err != nil {
		_ = sender.Close()
		return nil, err
	}
	sender.slackDelivery, err = slackbus.NewDeliveryAdapter(slackbus.DeliveryAdapterOptions{
		SendText: sender.sendSlackTarget,
	})
	if err != nil {
		_ = sender.Close()
		return nil, err
	}
	sender.lineDelivery, err = linebus.NewDeliveryAdapter(linebus.DeliveryAdapterOptions{
		SendText: sender.sendLineTarget,
	})
	if err != nil {
		_ = sender.Close()
		return nil, err
	}
	sender.mixinDelivery, err = mixinbus.NewDeliveryAdapter(mixinbus.DeliveryAdapterOptions{SendText: sender.sendMixinTarget})
	if err != nil {
		_ = sender.Close()
		return nil, err
	}

	busHandler := func(deliverCtx context.Context, msg busruntime.BusMessage) error {
		switch msg.Direction {
		case busruntime.DirectionOutbound:
		default:
			deliverErr := fmt.Errorf("unsupported direction: %s", msg.Direction)
			if err := sender.completePending(msg.ID, deliveryResult{err: deliverErr}); err != nil {
				return err
			}
			return deliverErr
		}
		if !sender.hasPending(msg.ID) {
			// The caller's context ended while the message waited on the bus. Send already told
			// it the message was not sent, so it is not delivered now.
			return nil
		}
		var (
			accepted   bool
			deduped    bool
			deliverErr error
		)
		switch msg.Channel {
		case busruntime.ChannelTelegram:
			accepted, deduped, deliverErr = sender.telegramDelivery.Deliver(deliverCtx, msg)
		case busruntime.ChannelSlack:
			accepted, deduped, deliverErr = sender.slackDelivery.Deliver(deliverCtx, msg)
		case busruntime.ChannelLine:
			accepted, deduped, deliverErr = sender.lineDelivery.Deliver(deliverCtx, msg)
		case busruntime.ChannelMixin:
			accepted, deduped, deliverErr = sender.mixinDelivery.Deliver(deliverCtx, msg)
		default:
			deliverErr = fmt.Errorf("unsupported outbound channel: %s", msg.Channel)
		}
		if err := sender.completePending(msg.ID, deliveryResult{
			accepted: accepted,
			deduped:  deduped,
			err:      deliverErr,
		}); err != nil {
			return err
		}
		return deliverErr
	}
	for _, topic := range busruntime.AllTopics() {
		if err := inprocBus.Subscribe(topic, busHandler); err != nil {
			_ = sender.Close()
			return nil, err
		}
	}

	return sender, nil
}

func (s *RoutingSender) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.bus != nil {
			_ = s.bus.Close()
		}
		s.pendingMu.Lock()
		for id, ch := range s.pending {
			delete(s.pending, id)
			select {
			case ch <- deliveryResult{err: fmt.Errorf("sender is closed")}:
			default:
			}
		}
		s.pendingMu.Unlock()
	})
	return nil
}

func (s *RoutingSender) Send(ctx context.Context, contact contacts.Contact, decision contacts.ShareDecision) (bool, bool, error) {
	if s == nil {
		return false, false, fmt.Errorf("nil routing sender")
	}
	if ctx == nil {
		return false, false, fmt.Errorf("context is required")
	}
	channel, err := contacts.ResolveDecisionChannel(contact, decision)
	if err != nil {
		return false, false, err
	}
	switch channel {
	case contacts.ChannelSlack:
		target, threadTS, resolveErr := ResolveSlackSendTarget(contact, decision.ChatID)
		if resolveErr != nil {
			return false, false, resolveErr
		}
		if livesend.Running(channel) {
			// The Slack channel runs in this process: it sends, as it does its own replies.
			peer := SlackLiveTarget(target, threadTS)
			if decision.File != nil {
				return s.sendAccountDMFile(ctx, channel, peer, decision)
			}
			return s.publishAccountDM(ctx, channel, peer, decision)
		}
		// No Slack channel runs here (a one-shot `morph run`, a Console without Slack switched
		// on): the Web API is called with the bot token directly.
		if decision.File != nil {
			return s.sendSlackFile(ctx, target, threadTS, decision)
		}
		return s.publishSlack(ctx, target, threadTS, decision)
	case contacts.ChannelTelegram:
		var target any
		decisionContactID := strings.TrimSpace(decision.ContactID)
		if strings.TrimSpace(decision.ChatID) == "" && contact.TGPrivateChatID == 0 && strings.HasPrefix(strings.ToLower(decisionContactID), "tg:@") {
			username := strings.TrimSpace(decisionContactID[len("tg:@"):])
			if username == "" {
				return false, false, fmt.Errorf("telegram username is required")
			}
			target = "@" + username
		} else {
			var resolveErr error
			target, _, resolveErr = ResolveTelegramTargetWithChatID(contact, decision.ChatID)
			if resolveErr != nil {
				return false, false, resolveErr
			}
		}
		// A Telegram channel that runs in this process sends: it keeps the bot's order of
		// messages and knows the private chats of the usernames it has met. Without one (a
		// one-shot `morph run`), the Bot API is called from here.
		if sent, deduped, liveErr := s.sendTelegramLive(ctx, target, decision); !errors.Is(liveErr, livesend.ErrNotRunning) {
			return sent, deduped, liveErr
		}
		if decision.File != nil {
			return s.sendTelegramFile(ctx, target, decision)
		}
		return s.publishTelegram(ctx, target, decision)
	case contacts.ChannelLine:
		if decision.File != nil {
			return false, false, fmt.Errorf("line does not support file delivery")
		}
		target, resolveErr := ResolveLineTargetWithChatID(contact, decision.ChatID)
		if resolveErr != nil {
			return false, false, resolveErr
		}
		if livesend.Running(channel) {
			// The LINE channel runs in this process: it sends, as it does its own replies.
			return s.publishAccountDM(ctx, channel, LineLiveTarget(target), decision)
		}
		// No LINE channel runs here (a one-shot `morph run`, a Console without LINE switched on):
		// the message is pushed with the channel access token directly.
		return s.publishLine(ctx, target, decision)
	case contacts.ChannelLark:
		target, resolveErr := ResolveLarkTargetWithChatID(contact, decision.ChatID)
		if resolveErr != nil {
			return false, false, resolveErr
		}
		if livesend.Running(channel) {
			// The Lark channel runs in this process: it sends, as it does its own replies.
			peer := LarkLiveTarget(target)
			if decision.File != nil {
				return s.sendAccountDMFile(ctx, channel, peer, decision)
			}
			return s.publishAccountDM(ctx, channel, peer, decision)
		}
		// No Lark channel runs here (a one-shot `morph run`, a Console without Lark switched
		// on): the Open API is called with the app's credentials directly.
		if decision.File != nil {
			return s.sendLarkFile(ctx, target, decision)
		}
		return s.publishLark(ctx, target, decision)
	case contacts.ChannelMixin:
		target, resolveErr := ResolveMixinTargetWithChatID(contact, decision.ChatID)
		if resolveErr != nil {
			return false, false, resolveErr
		}
		if livesend.Running(channel) {
			// The Mixin channel runs in this process: it sends, as it does its own replies.
			peer := MixinLiveTarget(target)
			if decision.File != nil {
				return s.sendAccountDMFile(ctx, channel, peer, decision)
			}
			return s.publishAccountDM(ctx, channel, peer, decision)
		}
		// No Mixin channel runs here (a one-shot `morph run`, a Console without Mixin switched
		// on): the Mixin API is called with the bot's keystore directly.
		if decision.File != nil {
			return s.sendMixinFile(ctx, target, decision)
		}
		return s.publishMixin(ctx, target, decision)
	case contacts.ChannelWeChat, contacts.ChannelWhatsApp:
		peerID, resolveErr := ResolveAccountDMTarget(channel, contact, decision.ChatID)
		if resolveErr != nil {
			return false, false, resolveErr
		}
		// Both run as channel plugins, which are given the target with its prefix.
		peerID = channel + ":" + peerID
		if decision.File != nil {
			return s.sendAccountDMFile(ctx, channel, peerID, decision)
		}
		return s.publishAccountDM(ctx, channel, peerID, decision)
	case contacts.ChannelAgentLink:
		return s.sendAgentLink(ctx, contact, decision)
	default:
		if contacts.IsPluginChannel(channel) {
			target, resolveErr := contacts.ResolvePluginChannelTarget(channel, contact, decision.ChatID, decision.ContactID)
			if resolveErr != nil {
				return false, false, resolveErr
			}
			if decision.File != nil {
				return s.sendAccountDMFile(ctx, channel, target, decision)
			}
			return s.publishAccountDM(ctx, channel, target, decision)
		}
		return false, false, fmt.Errorf("unsupported delivery channel: %s", channel)
	}
}

// ResolveAccountDMTarget is the user of an account channel (WeChat, WhatsApp) to send
// to: the chat_id hint when given (it must be the contact's own), else the contact's user ID.
func ResolveAccountDMTarget(channel string, contact contacts.Contact, chatIDHint string) (string, error) {
	parse, known := refid.ParseWeChatChatIDHint, refid.NormalizeWeChatID(contact.WeChatUserID)
	switch channel {
	case contacts.ChannelWhatsApp:
		parse, known = refid.ParseWhatsAppChatIDHint, refid.NormalizeWhatsAppID(contact.WhatsAppUserID)
	}
	peerID, hasHint, err := parse(chatIDHint)
	if err != nil {
		return "", err
	}
	if !hasHint {
		if known == "" {
			return "", fmt.Errorf("contact %s has no %s user id", contact.ContactID, channel)
		}
		return known, nil
	}
	if known != "" && known != peerID && !contact.Synthetic {
		return "", fmt.Errorf("%s chat_id %q is not this contact's", channel, chatIDHint)
	}
	return peerID, nil
}

// publishAccountDM sends through the channel's runtime in this process: WeChat replies need the
// conversation context only that runtime holds.
func (s *RoutingSender) publishAccountDM(ctx context.Context, channel, peerID string, decision contacts.ShareDecision) (bool, bool, error) {
	text, _, err := decodeEnvelopeTextAndExtras(decision.ContentType, decision.PayloadBase64)
	if err != nil {
		return false, false, err
	}
	if strings.TrimSpace(text) == "" {
		return false, false, fmt.Errorf("%s message text is empty", channel)
	}
	if err := livesend.Send(ctx, channel, peerID, text); err != nil {
		return false, false, err
	}
	return true, false, nil
}

// sendTelegramLive sends through the Telegram channel plugin running in this process. Its error is
// livesend.ErrNotRunning when none does.
func (s *RoutingSender) sendTelegramLive(ctx context.Context, target any, decision contacts.ShareDecision) (bool, bool, error) {
	liveTarget, err := telegramLiveTarget(target)
	if err != nil {
		return false, false, err
	}
	if decision.File != nil {
		return s.sendAccountDMFile(ctx, contacts.ChannelTelegram, liveTarget, decision)
	}
	return s.publishAccountDM(ctx, contacts.ChannelTelegram, liveTarget, decision)
}

// telegramLiveTarget is a Telegram target as the channel plugin reads one: "tg:<chat>",
// "tg:<chat>/<thread>" or "tg:@<username>".
func telegramLiveTarget(target any) (string, error) {
	if username, ok, err := parseTelegramUsernameTarget(target); err != nil {
		return "", err
	} else if ok {
		return "tg:" + username, nil
	}
	resolved, err := normalizeTelegramSendTarget(target)
	if err != nil {
		return "", err
	}
	out := "tg:" + strconv.FormatInt(resolved.ChatID, 10)
	if resolved.MessageThreadID > 0 {
		out += "/" + strconv.FormatInt(resolved.MessageThreadID, 10)
	}
	return out, nil
}

func (s *RoutingSender) publishTelegram(ctx context.Context, target any, decision contacts.ShareDecision) (bool, bool, error) {
	if s == nil || s.bus == nil {
		return false, false, fmt.Errorf("sender bus is not configured")
	}
	idempotencyKey := strings.TrimSpace(decision.IdempotencyKey)
	if idempotencyKey == "" {
		return false, false, fmt.Errorf("idempotency_key is required")
	}
	topic := contacts.ShareTopic
	now := time.Now().UTC()
	payloadRaw, err := buildEnvelopePayload(decision, decision.ContentType, decision.PayloadBase64, now)
	if err != nil {
		return false, false, err
	}
	if username, ok, err := parseTelegramUsernameTarget(target); err != nil {
		return false, false, err
	} else if ok {
		var envelope busruntime.MessageEnvelope
		if decodeErr := json.Unmarshal(payloadRaw, &envelope); decodeErr != nil {
			return false, false, decodeErr
		}
		if sendErr := s.sendTelegramTarget(ctx, username, envelope.Text, telegrambus.SendTextOptions{
			ReplyTo:       envelope.ReplyTo,
			CorrelationID: "contactsruntime:telegram:" + idempotencyKey,
		}); sendErr != nil {
			return false, false, sendErr
		}
		return true, false, nil
	}
	payloadBase64 := base64.RawURLEncoding.EncodeToString(payloadRaw)
	conversationKey, participantKey, err := telegramConversationFromTarget(target)
	if err != nil {
		return false, false, err
	}
	msg := busruntime.BusMessage{
		ID:              "bus_" + uuid.NewString(),
		Direction:       busruntime.DirectionOutbound,
		Channel:         busruntime.ChannelTelegram,
		Topic:           topic,
		ConversationKey: conversationKey,
		ParticipantKey:  participantKey,
		IdempotencyKey:  idempotencyKey,
		CorrelationID:   "contactsruntime:telegram:" + idempotencyKey,
		PayloadBase64:   payloadBase64,
		CreatedAt:       now,
	}
	return s.publishAndAwait(ctx, msg)
}

func (s *RoutingSender) publishSlack(ctx context.Context, target any, threadTS string, decision contacts.ShareDecision) (bool, bool, error) {
	if s == nil || s.bus == nil {
		return false, false, fmt.Errorf("sender bus is not configured")
	}
	idempotencyKey := strings.TrimSpace(decision.IdempotencyKey)
	if idempotencyKey == "" {
		return false, false, fmt.Errorf("idempotency_key is required")
	}
	topic := contacts.ShareTopic
	now := time.Now().UTC()
	payloadRaw, err := buildEnvelopePayload(decision, decision.ContentType, decision.PayloadBase64, now)
	if err != nil {
		return false, false, err
	}
	payloadBase64 := base64.RawURLEncoding.EncodeToString(payloadRaw)
	conversationKey, participantKey, resolvedTarget, err := slackConversationFromTarget(target)
	if err != nil {
		return false, false, err
	}
	msg := busruntime.BusMessage{
		ID:              "bus_" + uuid.NewString(),
		Direction:       busruntime.DirectionOutbound,
		Channel:         busruntime.ChannelSlack,
		Topic:           topic,
		ConversationKey: conversationKey,
		ParticipantKey:  participantKey,
		IdempotencyKey:  idempotencyKey,
		CorrelationID:   "contactsruntime:slack:" + idempotencyKey,
		PayloadBase64:   payloadBase64,
		CreatedAt:       now,
		Extensions: busruntime.MessageExtensions{
			TeamID:    strings.TrimSpace(resolvedTarget.TeamID),
			ChannelID: strings.TrimSpace(resolvedTarget.ChannelID),
			ThreadTS:  strings.TrimSpace(threadTS),
		},
	}
	return s.publishAndAwait(ctx, msg)
}

func (s *RoutingSender) publishLine(ctx context.Context, target any, decision contacts.ShareDecision) (bool, bool, error) {
	if s == nil || s.bus == nil {
		return false, false, fmt.Errorf("sender bus is not configured")
	}
	idempotencyKey := strings.TrimSpace(decision.IdempotencyKey)
	if idempotencyKey == "" {
		return false, false, fmt.Errorf("idempotency_key is required")
	}
	topic := contacts.ShareTopic
	now := time.Now().UTC()
	payloadRaw, err := buildEnvelopePayload(decision, decision.ContentType, decision.PayloadBase64, now)
	if err != nil {
		return false, false, err
	}
	payloadBase64 := base64.RawURLEncoding.EncodeToString(payloadRaw)
	conversationKey, participantKey, resolvedTarget, err := lineConversationFromTarget(target)
	if err != nil {
		return false, false, err
	}
	msg := busruntime.BusMessage{
		ID:              "bus_" + uuid.NewString(),
		Direction:       busruntime.DirectionOutbound,
		Channel:         busruntime.ChannelLine,
		Topic:           topic,
		ConversationKey: conversationKey,
		ParticipantKey:  participantKey,
		IdempotencyKey:  idempotencyKey,
		CorrelationID:   "contactsruntime:line:" + idempotencyKey,
		PayloadBase64:   payloadBase64,
		CreatedAt:       now,
		Extensions: busruntime.MessageExtensions{
			ChannelID: strings.TrimSpace(resolvedTarget.ChatID),
		},
	}
	return s.publishAndAwait(ctx, msg)
}

func (s *RoutingSender) publishLark(ctx context.Context, target larkSendTarget, decision contacts.ShareDecision) (bool, bool, error) {
	if s == nil {
		return false, false, fmt.Errorf("sender is required")
	}
	if ctx == nil {
		return false, false, fmt.Errorf("context is required")
	}
	idempotencyKey := strings.TrimSpace(decision.IdempotencyKey)
	if idempotencyKey == "" {
		return false, false, fmt.Errorf("idempotency_key is required")
	}
	payloadRaw, err := buildEnvelopePayload(decision, decision.ContentType, decision.PayloadBase64, time.Now().UTC())
	if err != nil {
		return false, false, err
	}
	var env busruntime.MessageEnvelope
	if err := json.Unmarshal(payloadRaw, &env); err != nil {
		return false, false, fmt.Errorf("decode lark envelope: %w", err)
	}
	if err := env.Validate(contacts.ShareTopic); err != nil {
		return false, false, err
	}
	if err := s.sendLarkTarget(ctx, target, env); err != nil {
		return false, false, err
	}
	return true, false, nil
}

func (s *RoutingSender) publishMixin(ctx context.Context, target mixinSendTarget, decision contacts.ShareDecision) (bool, bool, error) {
	if s == nil || s.bus == nil {
		return false, false, fmt.Errorf("mixin sender is not configured")
	}
	if err := s.ensureMixinClient(); err != nil {
		return false, false, err
	}
	idempotencyKey := strings.TrimSpace(decision.IdempotencyKey)
	if idempotencyKey == "" {
		return false, false, fmt.Errorf("idempotency_key is required")
	}
	conversationID, err := s.mixinConversationID(ctx, target)
	if err != nil {
		return false, false, err
	}
	payloadRaw, err := buildEnvelopePayload(decision, decision.ContentType, decision.PayloadBase64, time.Now().UTC())
	if err != nil {
		return false, false, err
	}
	var envelope busruntime.MessageEnvelope
	if err := json.Unmarshal(payloadRaw, &envelope); err != nil {
		return false, false, err
	}
	envelope.MessageID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(idempotencyKey)).String()
	payloadRaw, err = json.Marshal(envelope)
	if err != nil {
		return false, false, err
	}
	conversationKey, err := busruntime.BuildMixinConversationKey(conversationID)
	if err != nil {
		return false, false, err
	}
	message := busruntime.BusMessage{
		ID:              "bus_" + uuid.NewString(),
		Direction:       busruntime.DirectionOutbound,
		Channel:         busruntime.ChannelMixin,
		Topic:           contacts.ShareTopic,
		ConversationKey: conversationKey,
		ParticipantKey:  strings.TrimSpace(target.UserID),
		IdempotencyKey:  idempotencyKey,
		CorrelationID:   "contactsruntime:mixin:" + idempotencyKey,
		PayloadBase64:   base64.RawURLEncoding.EncodeToString(payloadRaw),
		CreatedAt:       time.Now().UTC(),
		Extensions: busruntime.MessageExtensions{
			ChannelID: conversationID,
			ReplyTo:   strings.TrimSpace(envelope.ReplyTo),
		},
	}
	return s.publishAndAwait(ctx, message)
}

// mixinConversationID is the target's conversation, created for a user who has none.
func (s *RoutingSender) mixinConversationID(ctx context.Context, target mixinSendTarget) (string, error) {
	conversationID := strings.TrimSpace(target.ConversationID)
	if userID := strings.TrimSpace(target.UserID); conversationID == "" && userID != "" {
		conversation, err := s.mixinClient.CreateContactConversation(ctx, userID)
		if err != nil {
			return "", err
		}
		conversationID = strings.TrimSpace(conversation.ConversationID)
	}
	if conversationID == "" && strings.TrimSpace(target.IdentityNumber) != "" {
		return "", fmt.Errorf("sending to Mixin ID %s needs the Mixin channel running in this process; use the user's UUID (mixin:<user_uuid>) otherwise", strings.TrimSpace(target.IdentityNumber))
	}
	if conversationID == "" {
		return "", fmt.Errorf("mixin conversation_id is required")
	}
	return conversationID, nil
}

func (s *RoutingSender) publishAndAwait(ctx context.Context, msg busruntime.BusMessage) (bool, bool, error) {
	if s == nil || s.bus == nil {
		return false, false, fmt.Errorf("sender bus is not configured")
	}
	if ctx == nil {
		return false, false, fmt.Errorf("context is required")
	}
	msgID := strings.TrimSpace(msg.ID)
	if msgID == "" {
		return false, false, fmt.Errorf("message id is required")
	}

	resultCh := make(chan deliveryResult, 1)
	if err := s.registerPending(msgID, resultCh); err != nil {
		return false, false, err
	}

	if err := s.bus.PublishValidated(ctx, msg); err != nil {
		s.dropPending(msgID)
		return false, false, err
	}

	select {
	case result := <-resultCh:
		return result.accepted, result.deduped, result.err
	case <-ctx.Done():
		// The handler skips a message without a pending entry. A delivery it already began goes on,
		// and its result is dropped.
		s.dropPending(msgID)
		return false, false, ctx.Err()
	}
}

func (s *RoutingSender) hasPending(msgID string) bool {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	_, ok := s.pending[strings.TrimSpace(msgID)]
	return ok
}

func (s *RoutingSender) registerPending(msgID string, resultCh chan deliveryResult) error {
	if s == nil {
		return fmt.Errorf("sender is required")
	}
	if strings.TrimSpace(msgID) == "" {
		return fmt.Errorf("message id is required")
	}
	if resultCh == nil {
		return fmt.Errorf("result channel is required")
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if _, exists := s.pending[msgID]; exists {
		return fmt.Errorf("pending delivery already exists: %s", msgID)
	}
	s.pending[msgID] = resultCh
	return nil
}

func (s *RoutingSender) completePending(msgID string, result deliveryResult) error {
	if s == nil {
		return fmt.Errorf("sender is required")
	}
	msgID = strings.TrimSpace(msgID)
	if msgID == "" {
		return fmt.Errorf("message id is required")
	}
	s.pendingMu.Lock()
	resultCh, ok := s.pending[msgID]
	if ok {
		delete(s.pending, msgID)
	}
	s.pendingMu.Unlock()
	if !ok {
		return fmt.Errorf("pending delivery not found: %s", msgID)
	}
	resultCh <- result
	return nil
}

func (s *RoutingSender) dropPending(msgID string) {
	if s == nil {
		return
	}
	s.pendingMu.Lock()
	delete(s.pending, strings.TrimSpace(msgID))
	s.pendingMu.Unlock()
}

func buildEnvelopePayload(decision contacts.ShareDecision, contentType string, payloadBase64 string, now time.Time) ([]byte, error) {
	text, extras, err := decodeEnvelopeTextAndExtras(contentType, payloadBase64)
	if err != nil {
		return nil, err
	}
	messageID := strings.TrimSpace(decision.ItemID)
	if messageID == "" {
		messageID = "msg_" + uuid.NewString()
	}
	payload := map[string]any{
		"message_id": messageID,
		"text":       text,
		"sent_at":    now.Format(time.RFC3339),
	}
	sessionID := strings.TrimSpace(extras["session_id"])
	if sessionID == "" {
		return nil, fmt.Errorf("session_id is required for dialogue topics")
	}
	if err := validateSessionID(sessionID); err != nil {
		return nil, err
	}
	payload["session_id"] = sessionID
	if replyTo := strings.TrimSpace(extras["reply_to"]); replyTo != "" {
		payload["reply_to"] = replyTo
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal envelope payload: %w", err)
	}
	return raw, nil
}

func validateSessionID(sessionID string) error {
	id, err := uuid.Parse(strings.TrimSpace(sessionID))
	if err != nil {
		return fmt.Errorf("session_id must be uuid_v7")
	}
	if id.Version() != uuid.Version(7) {
		return fmt.Errorf("session_id must be uuid_v7")
	}
	return nil
}

func decodeEnvelopeTextAndExtras(contentType string, payloadBase64 string) (string, map[string]string, error) {
	payloadBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(payloadBase64))
	if err != nil {
		return "", nil, fmt.Errorf("decode payload_base64: %w", err)
	}
	extras := map[string]string{}
	lowerType := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(lowerType, "application/json") {
		var obj map[string]any
		if err := json.Unmarshal(payloadBytes, &obj); err == nil {
			for _, key := range []string{"text", "message", "content", "prompt"} {
				if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
					if session, ok := obj["session_id"].(string); ok {
						extras["session_id"] = strings.TrimSpace(session)
					}
					if replyTo, ok := obj["reply_to"].(string); ok {
						extras["reply_to"] = strings.TrimSpace(replyTo)
					}
					return strings.TrimSpace(v), extras, nil
				}
			}
			normalized, _ := json.Marshal(obj)
			return strings.TrimSpace(string(normalized)), extras, nil
		}
	}
	text := strings.TrimSpace(string(payloadBytes))
	if text == "" {
		text = "(empty)"
	}
	return text, extras, nil
}

func telegramConversationFromTarget(target any) (string, string, error) {
	resolvedTarget, err := normalizeTelegramSendTarget(target)
	if err != nil {
		return "", "", err
	}
	chatIDText := strconv.FormatInt(resolvedTarget.ChatID, 10)
	conversationKey, err := busruntime.BuildTelegramTopicConversationKey(chatIDText, resolvedTarget.MessageThreadID)
	if err != nil {
		return "", "", err
	}
	participantKey := chatIDText
	if resolvedTarget.MessageThreadID > 0 {
		participantKey += "_" + strconv.FormatInt(resolvedTarget.MessageThreadID, 10)
	}
	return conversationKey, participantKey, nil
}

func slackConversationFromTarget(target any) (string, string, slackbus.DeliveryTarget, error) {
	resolvedTarget, err := normalizeSlackSendTarget(target)
	if err != nil {
		return "", "", slackbus.DeliveryTarget{}, err
	}
	conversationID := resolvedTarget.TeamID + ":" + resolvedTarget.ChannelID
	conversationKey, err := busruntime.BuildSlackChannelConversationKey(conversationID)
	if err != nil {
		return "", "", slackbus.DeliveryTarget{}, err
	}
	return conversationKey, conversationID, resolvedTarget, nil
}

func lineConversationFromTarget(target any) (string, string, linebus.DeliveryTarget, error) {
	resolvedTarget, err := normalizeLineSendTarget(target)
	if err != nil {
		return "", "", linebus.DeliveryTarget{}, err
	}
	chatID := resolvedTarget.ChatID
	conversationKey, err := busruntime.BuildLineConversationKey(chatID)
	if err != nil {
		return "", "", linebus.DeliveryTarget{}, err
	}
	return conversationKey, chatID, resolvedTarget, nil
}

func normalizeTelegramSendTarget(target any) (telegrambus.DeliveryTarget, error) {
	switch value := target.(type) {
	case telegrambus.DeliveryTarget:
		if value.ChatID == 0 {
			return telegrambus.DeliveryTarget{}, fmt.Errorf("telegram chat id is required")
		}
		if value.MessageThreadID < 0 {
			return telegrambus.DeliveryTarget{}, fmt.Errorf("telegram message_thread_id is invalid")
		}
		return value, nil
	case int64:
		if value == 0 {
			return telegrambus.DeliveryTarget{}, fmt.Errorf("telegram chat id is required")
		}
		return telegrambus.DeliveryTarget{ChatID: value}, nil
	case int:
		if value == 0 {
			return telegrambus.DeliveryTarget{}, fmt.Errorf("telegram chat id is required")
		}
		return telegrambus.DeliveryTarget{ChatID: int64(value)}, nil
	case string:
		targetText := strings.TrimSpace(value)
		if targetText == "" {
			return telegrambus.DeliveryTarget{}, fmt.Errorf("telegram target is required")
		}
		if strings.HasPrefix(strings.ToLower(targetText), "tg:") {
			chatID, messageThreadID, err := busruntime.ParseTelegramConversationKey(targetText)
			if err != nil {
				return telegrambus.DeliveryTarget{}, fmt.Errorf("telegram target is invalid: %s", targetText)
			}
			return telegrambus.DeliveryTarget{ChatID: chatID, MessageThreadID: messageThreadID}, nil
		}
		chatID, err := strconv.ParseInt(targetText, 10, 64)
		if err != nil || chatID == 0 {
			return telegrambus.DeliveryTarget{}, fmt.Errorf("telegram target is invalid: %s", targetText)
		}
		return telegrambus.DeliveryTarget{ChatID: chatID}, nil
	default:
		return telegrambus.DeliveryTarget{}, fmt.Errorf("unsupported telegram target type: %T", target)
	}
}

func parseTelegramUsernameTarget(target any) (string, bool, error) {
	raw, ok := target.(string)
	if !ok {
		return "", false, nil
	}
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "@") {
		return "", false, nil
	}
	username := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
	if username == "" || strings.ContainsAny(username, " \t\r\n") {
		return "", true, fmt.Errorf("telegram username target is invalid")
	}
	return "@" + username, true, nil
}

func normalizeSlackSendTarget(target any) (slackbus.DeliveryTarget, error) {
	switch value := target.(type) {
	case slackbus.DeliveryTarget:
		teamID := strings.TrimSpace(value.TeamID)
		channelID := strings.TrimSpace(value.ChannelID)
		if teamID == "" || channelID == "" {
			return slackbus.DeliveryTarget{}, fmt.Errorf("slack team_id and channel_id are required")
		}
		return slackbus.DeliveryTarget{
			TeamID:    teamID,
			ChannelID: channelID,
		}, nil
	default:
		return slackbus.DeliveryTarget{}, fmt.Errorf("unsupported slack target type: %T", target)
	}
}

func normalizeLineSendTarget(target any) (linebus.DeliveryTarget, error) {
	switch value := target.(type) {
	case linebus.DeliveryTarget:
		chatID := strings.TrimSpace(value.ChatID)
		if chatID == "" {
			return linebus.DeliveryTarget{}, fmt.Errorf("line chat_id is required")
		}
		return linebus.DeliveryTarget{ChatID: chatID}, nil
	case string:
		chatID := strings.TrimSpace(value)
		if chatID == "" {
			return linebus.DeliveryTarget{}, fmt.Errorf("line chat_id is required")
		}
		return linebus.DeliveryTarget{ChatID: chatID}, nil
	default:
		return linebus.DeliveryTarget{}, fmt.Errorf("unsupported line target type: %T", target)
	}
}

func normalizeLarkSendTarget(target any) (larkSendTarget, error) {
	switch value := target.(type) {
	case larkSendTarget:
		receiveIDType := strings.TrimSpace(value.ReceiveIDType)
		receiveID := strings.TrimSpace(value.ReceiveID)
		if receiveIDType == "" || receiveID == "" {
			return larkSendTarget{}, fmt.Errorf("lark receive_id_type and receive_id are required")
		}
		return larkSendTarget{
			ReceiveIDType: receiveIDType,
			ReceiveID:     receiveID,
		}, nil
	default:
		return larkSendTarget{}, fmt.Errorf("unsupported lark target type: %T", target)
	}
}

func (s *RoutingSender) sendLarkTarget(ctx context.Context, target larkSendTarget, env busruntime.MessageEnvelope) error {
	if s == nil {
		return fmt.Errorf("sender is required")
	}
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	lark := s.larkClient()
	if lark == nil {
		return fmt.Errorf("lark sender is not configured")
	}
	resolvedTarget, err := normalizeLarkSendTarget(target)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(env.Text)
	if text == "" {
		return fmt.Errorf("lark text is required")
	}
	replyTo := strings.TrimSpace(env.ReplyTo)
	if replyTo != "" {
		replyErr := lark.ReplyMessage(ctx, replyTo, "text", map[string]string{"text": text})
		if replyErr == nil {
			return nil
		}
		if resolvedTarget.ReceiveIDType != "chat_id" {
			return replyErr
		}
		if sendErr := lark.SendMessage(ctx, resolvedTarget.ReceiveIDType, resolvedTarget.ReceiveID, "text", map[string]string{"text": text}); sendErr != nil {
			return fmt.Errorf("lark reply failed: %v; fallback send failed: %w", replyErr, sendErr)
		}
		return nil
	}
	return lark.SendMessage(ctx, resolvedTarget.ReceiveIDType, resolvedTarget.ReceiveID, "text", map[string]string{"text": text})
}

func (s *RoutingSender) sendTelegramTarget(ctx context.Context, target any, text string, opts telegrambus.SendTextOptions) error {
	if s == nil {
		return fmt.Errorf("sender is required")
	}
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	token := strings.TrimSpace(s.telegramBotToken)
	if token == "" {
		return fmt.Errorf("telegram sender is not configured")
	}
	if s.telegramClient == nil {
		return fmt.Errorf("telegram client is not configured")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("telegram text is required")
	}

	chatID := any(nil)
	messageThreadID := int64(0)
	if username, ok, err := parseTelegramUsernameTarget(target); err != nil {
		return err
	} else if ok {
		chatID = username
	} else {
		resolvedTarget, resolveErr := normalizeTelegramSendTarget(target)
		if resolveErr != nil {
			return resolveErr
		}
		chatID = resolvedTarget.ChatID
		messageThreadID = resolvedTarget.MessageThreadID
	}
	body := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}
	// The text is Markdown, as in the Telegram channel's replies; it goes as Telegram HTML, and
	// again as plain text when Telegram rejects the markup.
	rendered, renderErr := telegramapi.RenderHTMLFromMarkdown(text)
	if renderErr == nil && rendered != "" {
		body["text"] = rendered
		body["parse_mode"] = "HTML"
	}
	if messageThreadID > 0 {
		body["message_thread_id"] = messageThreadID
	}
	replyToRaw := strings.TrimSpace(opts.ReplyTo)
	if replyToRaw != "" {
		replyToMessageID, parseErr := strconv.ParseInt(replyToRaw, 10, 64)
		if parseErr != nil || replyToMessageID <= 0 {
			return fmt.Errorf("telegram reply_to is invalid")
		}
		body["reply_to_message_id"] = replyToMessageID
	}
	err := s.postTelegramMessage(ctx, token, body)
	if err != nil && body["parse_mode"] != nil && telegramapi.IsEntityParseError(err.Error()) {
		body["text"] = text
		delete(body, "parse_mode")
		err = s.postTelegramMessage(ctx, token, body)
	}
	return err
}

func (s *RoutingSender) postTelegramMessage(ctx context.Context, token string, body map[string]any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal telegram payload: %w", err)
	}

	url := strings.TrimRight(strings.TrimSpace(s.telegramBaseURL), "/") + "/bot" + token + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := telegramapi.Do(s.telegramClient, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respRaw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram http %d: %s", resp.StatusCode, strings.TrimSpace(string(respRaw)))
	}
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(respRaw, &out); err != nil {
		return fmt.Errorf("decode telegram response: %w", err)
	}
	if !out.OK {
		desc := strings.TrimSpace(out.Description)
		if desc == "" {
			desc = "ok=false"
		}
		return fmt.Errorf("telegram sendMessage failed: %s", desc)
	}
	return nil
}

func (s *RoutingSender) sendSlackTarget(ctx context.Context, target any, text string, opts slackbus.SendTextOptions) error {
	if s == nil {
		return fmt.Errorf("sender is required")
	}
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	poster := s.slackClient()
	if poster == nil {
		return fmt.Errorf("slack sender is not configured")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("slack text is required")
	}

	resolvedTarget, err := normalizeSlackSendTarget(target)
	if err != nil {
		return err
	}
	if err := poster.VerifyTeam(ctx, resolvedTarget.TeamID); err != nil {
		return err
	}
	channelID := resolvedTarget.ChannelID
	if isSlackUserID(channelID) {
		if channelID, err = poster.OpenDirectMessage(ctx, channelID); err != nil {
			return err
		}
	}
	return poster.PostMessage(ctx, channelID, text, strings.TrimSpace(opts.ThreadTS))
}

// slackClient is the Web API client of the sends made without a running Slack channel, with the
// credentials read when the first of them is made.
func (s *RoutingSender) slackClient() *slackclient.Client {
	s.slackPosterOnce.Do(func() {
		if s.slackPoster != nil {
			return
		}
		token, baseURL := s.slackBotToken, s.slackBaseURL
		if s.slackCredentials != nil {
			ownToken, ownBaseURL := s.slackCredentials()
			if ownToken = strings.TrimSpace(ownToken); ownToken != "" {
				token = ownToken
			}
			if ownBaseURL = strings.TrimSpace(ownBaseURL); ownBaseURL != "" {
				baseURL = ownBaseURL
			}
		}
		s.slackPoster = slackclient.New(&http.Client{Timeout: 30 * time.Second}, baseURL, token)
	})
	return s.slackPoster
}

// larkClient is the Open API client of the sends made without a running Lark channel, with the
// credentials read when the first of them is made.
func (s *RoutingSender) larkClient() *larkapi.Client {
	s.larkOnce.Do(func() {
		if s.lark != nil {
			return
		}
		appID, appSecret, baseURL := s.larkAppID, s.larkAppSecret, s.larkBaseURL
		if s.larkCredentials != nil {
			ownID, ownSecret, ownBaseURL := s.larkCredentials()
			if ownID = strings.TrimSpace(ownID); ownID != "" {
				appID = ownID
			}
			if ownSecret = strings.TrimSpace(ownSecret); ownSecret != "" {
				appSecret = ownSecret
			}
			if ownBaseURL = strings.TrimSpace(ownBaseURL); ownBaseURL != "" {
				baseURL = ownBaseURL
			}
		}
		httpClient := &http.Client{Timeout: 30 * time.Second}
		s.lark = larkapi.NewClient(httpClient, baseURL, larkapi.NewTenantTokenClient(httpClient, baseURL, appID, appSecret))
	})
	return s.lark
}

// LarkLiveTarget is a Lark target as the channel plugin reads one: "lark:<chat_id>" for a chat,
// "lark_user:<open_id>" for a person.
func LarkLiveTarget(target larkSendTarget) string {
	if strings.EqualFold(strings.TrimSpace(target.ReceiveIDType), "chat_id") {
		return "lark:" + strings.TrimSpace(target.ReceiveID)
	}
	return "lark_user:" + strings.TrimSpace(target.ReceiveID)
}

func (s *RoutingSender) sendMixinTarget(ctx context.Context, target mixinbus.DeliveryTarget, text string, opts mixinbus.SendTextOptions) error {
	if s == nil {
		return fmt.Errorf("mixin sender is not configured")
	}
	if err := s.ensureMixinClient(); err != nil {
		return err
	}
	messageID, err := uuid.Parse(strings.TrimSpace(opts.MessageID))
	if err != nil || messageID == uuid.Nil {
		return fmt.Errorf("mixin message_id is invalid")
	}
	quoteMessageID := strings.TrimSpace(opts.QuoteMessageID)
	if quoteMessageID != "" {
		quoteID, parseErr := uuid.Parse(quoteMessageID)
		if parseErr != nil || quoteID == uuid.Nil {
			return fmt.Errorf("mixin quote_message_id is invalid")
		}
	}
	message := mixinapi.MessageRequest{
		ConversationID: target.ConversationID,
		RecipientID:    strings.TrimSpace(target.RecipientID),
		MessageID:      messageID.String(),
		Category:       mixinapi.MessageCategoryEncryptedText,
		DataBase64:     base64.RawURLEncoding.EncodeToString([]byte(strings.TrimSpace(text))),
		QuoteMessageID: quoteMessageID,
	}
	if message.RecipientID == "" {
		// Proactive sends do not receive conversation system events, so refresh
		// group membership before each conversation-level delivery.
		s.mixinMessages.InvalidateConversation(message.ConversationID)
	}
	return s.mixinMessages.SendMessages(ctx, []mixinapi.MessageRequest{message})
}

func (s *RoutingSender) ensureMixinClient() error {
	s.mixinOnce.Do(func() {
		if s.mixinClient == nil {
			// The Mixin plugin's own keystore comes before the keystore file of the Go runtime.
			keystore, baseURL := "", ""
			if s.mixinCredentials != nil {
				keystore, baseURL = s.mixinCredentials()
			}
			var credentials mixinapi.Credentials
			var err error
			switch {
			case strings.TrimSpace(keystore) != "":
				if credentials, err = mixinapi.ParseKeystore([]byte(keystore)); err != nil {
					err = fmt.Errorf("parse mixin keystore: %w", err)
				}
			case s.mixinKeystoreFile != "":
				credentials, err = mixinapi.LoadKeystore(s.mixinKeystoreFile)
			default:
				err = fmt.Errorf("mixin sender is not configured")
			}
			if err != nil {
				s.mixinInitErr = err
				return
			}
			s.mixinClient, s.mixinInitErr = mixinapi.NewClient(credentials, mixinapi.ClientOptions{BaseURL: strings.TrimSpace(baseURL)})
			if s.mixinInitErr == nil {
				s.mixinBotID = credentials.ClientID
			}
		}
		if s.mixinInitErr == nil {
			if strings.TrimSpace(s.mixinBotID) == "" {
				s.mixinInitErr = fmt.Errorf("mixin bot user_id is required for conversation delivery")
				return
			}
			s.mixinMessages = mixinapi.NewMessageSender(s.mixinClient, s.mixinBotID, nil)
		}
	})
	return s.mixinInitErr
}

type lineTextMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type linePushRequest struct {
	To       string            `json:"to"`
	Messages []lineTextMessage `json:"messages"`
}

func (s *RoutingSender) sendLineTarget(ctx context.Context, target any, text string, _ linebus.SendTextOptions) error {
	if s == nil {
		return fmt.Errorf("sender is required")
	}
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	if s.lineClient == nil {
		return fmt.Errorf("line client is not configured")
	}
	token, baseURL := s.lineSendCredentials()
	if token == "" {
		return fmt.Errorf("line sender is not configured")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("line text is required")
	}

	resolvedTarget, err := normalizeLineSendTarget(target)
	if err != nil {
		return err
	}

	raw, err := json.Marshal(linePushRequest{
		To: strings.TrimSpace(resolvedTarget.ChatID),
		Messages: []lineTextMessage{
			{Type: "text", Text: text},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal line payload: %w", err)
	}

	url := strings.TrimRight(baseURL, "/") + "/v2/bot/message/push"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := s.lineClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respRaw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("line http %d: %s", resp.StatusCode, strings.TrimSpace(string(respRaw)))
	}
	return nil
}

func ResolveTelegramTarget(contact contacts.Contact) (any, string, error) {
	if chatID, chatType, ok := preferredChat(contact); ok {
		return chatID, chatType, nil
	}
	if username := strings.TrimPrefix(strings.TrimSpace(contact.TGUsername), "@"); username != "" {
		return "@" + username, "private", nil
	}
	value := strings.TrimSpace(contact.ContactID)
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "tg:@") {
		username := strings.TrimSpace(value[len("tg:@"):])
		if username == "" {
			return nil, "", fmt.Errorf("telegram username is required")
		}
		return "@" + username, "private", nil
	}
	if strings.HasPrefix(lower, "tg:") {
		idText := strings.TrimSpace(value[len("tg:"):])
		chatID, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			return nil, "", fmt.Errorf("invalid telegram id in %q", value)
		}
		return chatID, chatTypeFromChatID(chatID), nil
	}
	return nil, "", fmt.Errorf("telegram target not found in tg_private_chat_id/tg_group_chat_ids/contact_id")
}

func ResolveTelegramTargetWithChatID(contact contacts.Contact, chatIDHint string) (any, string, error) {
	hintTarget, hasHint, err := parseTelegramDeliveryTargetHint(chatIDHint)
	if err != nil {
		return nil, "", err
	}
	if !hasHint {
		return ResolveTelegramTarget(contact)
	}
	hintID := hintTarget.ChatID
	if chatID, chatType, ok := contactTelegramChatMatch(contact, hintID); ok {
		if hintTarget.MessageThreadID > 0 {
			return telegrambus.DeliveryTarget{ChatID: chatID, MessageThreadID: hintTarget.MessageThreadID}, chatType, nil
		}
		return chatID, chatType, nil
	}
	if contact.TGPrivateChatID != 0 {
		return contact.TGPrivateChatID, "private", nil
	}
	return nil, "", fmt.Errorf("telegram chat_id %d not found in tg_private_chat_id/tg_group_chat_ids and no tg_private_chat_id fallback", hintID)
}

func parseTelegramDeliveryTargetHint(chatIDHint string) (telegrambus.DeliveryTarget, bool, error) {
	value := strings.TrimSpace(chatIDHint)
	if value == "" {
		return telegrambus.DeliveryTarget{}, false, nil
	}
	if !strings.HasPrefix(strings.ToLower(value), "tg:") {
		_, hasHint, err := refid.ParseTelegramChatIDHint(value)
		return telegrambus.DeliveryTarget{}, hasHint, err
	}
	chatID, messageThreadID, err := busruntime.ParseTelegramConversationKey(value)
	if err != nil {
		return telegrambus.DeliveryTarget{}, true, fmt.Errorf("invalid chat_id: %s", value)
	}
	return telegrambus.DeliveryTarget{ChatID: chatID, MessageThreadID: messageThreadID}, true, nil
}

// lineSendCredentials are the channel access token and API address of a push made without a
// running LINE channel, with the plugin's own credentials before the configured ones.
func (s *RoutingSender) lineSendCredentials() (token, baseURL string) {
	s.lineOnce.Do(func() {
		if s.lineCredentials == nil {
			return
		}
		ownToken, ownBaseURL := s.lineCredentials()
		if ownToken = strings.TrimSpace(ownToken); ownToken != "" {
			s.lineToken = ownToken
		}
		if ownBaseURL = strings.TrimSpace(ownBaseURL); ownBaseURL != "" {
			s.lineBaseURL = ownBaseURL
		}
	})
	return strings.TrimSpace(s.lineToken), strings.TrimSpace(s.lineBaseURL)
}

// LineLiveTarget is target as the running LINE channel reads one: "line_user:<user id>" for a
// person and "line:<group or room id>" for a chat.
func LineLiveTarget(target linebus.DeliveryTarget) string {
	chatID := strings.TrimSpace(target.ChatID)
	if strings.HasPrefix(chatID, "U") {
		return "line_user:" + chatID
	}
	return "line:" + chatID
}

func ResolveLineTarget(contact contacts.Contact) (linebus.DeliveryTarget, error) {
	if userID := strings.TrimSpace(contact.LineUserID); userID != "" {
		return linebus.DeliveryTarget{ChatID: userID}, nil
	}
	chatIDs := append([]string(nil), contact.LineChatIDs...)
	sort.Slice(chatIDs, func(i, j int) bool { return chatIDs[i] < chatIDs[j] })
	for _, raw := range chatIDs {
		chatID := strings.TrimSpace(raw)
		if chatID == "" {
			continue
		}
		return linebus.DeliveryTarget{ChatID: chatID}, nil
	}
	if chatID, ok := refid.ParseLineChatContactID(contact.ContactID); ok {
		return linebus.DeliveryTarget{ChatID: chatID}, nil
	}
	if userID, ok := refid.ParseLineUserContactID(contact.ContactID); ok {
		return linebus.DeliveryTarget{ChatID: userID}, nil
	}
	return linebus.DeliveryTarget{}, fmt.Errorf("line target not found in line_user_id/line_chat_ids/contact_id")
}

func ResolveLineTargetWithChatID(contact contacts.Contact, chatIDHint string) (linebus.DeliveryTarget, error) {
	chatID, hasHint, err := refid.ParseLineChatIDHint(chatIDHint)
	if err != nil {
		return linebus.DeliveryTarget{}, err
	}
	if hasHint {
		chatID = strings.TrimSpace(chatID)
		if chatID == "" {
			return linebus.DeliveryTarget{}, fmt.Errorf("invalid chat_id: %s", strings.TrimSpace(chatIDHint))
		}
		if strings.EqualFold(strings.TrimSpace(contact.LineUserID), chatID) {
			return linebus.DeliveryTarget{ChatID: chatID}, nil
		}
		for _, raw := range contact.LineChatIDs {
			if strings.EqualFold(strings.TrimSpace(raw), chatID) {
				return linebus.DeliveryTarget{ChatID: chatID}, nil
			}
		}
		if userID := strings.TrimSpace(contact.LineUserID); userID != "" {
			return linebus.DeliveryTarget{ChatID: userID}, nil
		}
		return linebus.DeliveryTarget{}, fmt.Errorf("line chat_id %q not found in line_chat_ids and no line_user_id fallback", chatID)
	}
	return ResolveLineTarget(contact)
}

func ResolveLarkTarget(contact contacts.Contact) (larkSendTarget, error) {
	if openID := refid.NormalizeLarkID(contact.LarkOpenID); openID != "" {
		return larkSendTarget{ReceiveIDType: "open_id", ReceiveID: openID}, nil
	}
	chatIDs := append([]string(nil), contact.LarkChatIDs...)
	sort.Slice(chatIDs, func(i, j int) bool { return chatIDs[i] < chatIDs[j] })
	for _, raw := range chatIDs {
		chatID := refid.NormalizeLarkID(raw)
		if chatID == "" {
			continue
		}
		return larkSendTarget{ReceiveIDType: "chat_id", ReceiveID: chatID}, nil
	}
	if openID, ok := refid.ParseLarkUserContactID(contact.ContactID); ok {
		return larkSendTarget{ReceiveIDType: "open_id", ReceiveID: openID}, nil
	}
	if chatID, ok := refid.ParseLarkChatContactID(contact.ContactID); ok {
		return larkSendTarget{ReceiveIDType: "chat_id", ReceiveID: chatID}, nil
	}
	return larkSendTarget{}, fmt.Errorf("lark target not found in lark_open_id/lark_chat_ids/contact_id")
}

func ResolveLarkTargetWithChatID(contact contacts.Contact, chatIDHint string) (larkSendTarget, error) {
	chatID, hasHint, err := refid.ParseLarkChatIDHint(chatIDHint)
	if err != nil {
		return larkSendTarget{}, err
	}
	if hasHint {
		chatID = refid.NormalizeLarkID(chatID)
		if chatID == "" {
			return larkSendTarget{}, fmt.Errorf("invalid chat_id: %s", strings.TrimSpace(chatIDHint))
		}
		for _, raw := range contact.LarkChatIDs {
			if strings.EqualFold(refid.NormalizeLarkID(raw), chatID) {
				return larkSendTarget{ReceiveIDType: "chat_id", ReceiveID: chatID}, nil
			}
		}
		if contactChatID, ok := refid.ParseLarkChatContactID(contact.ContactID); ok && strings.EqualFold(contactChatID, chatID) {
			return larkSendTarget{ReceiveIDType: "chat_id", ReceiveID: chatID}, nil
		}
		if openID := refid.NormalizeLarkID(contact.LarkOpenID); openID != "" {
			return larkSendTarget{ReceiveIDType: "open_id", ReceiveID: openID}, nil
		}
		if openID, ok := refid.ParseLarkUserContactID(contact.ContactID); ok {
			return larkSendTarget{ReceiveIDType: "open_id", ReceiveID: openID}, nil
		}
		return larkSendTarget{}, fmt.Errorf("lark chat_id %q not found in lark_chat_ids and no lark_open_id fallback", chatID)
	}
	return ResolveLarkTarget(contact)
}

func ResolveMixinTarget(contact contacts.Contact) (mixinSendTarget, error) {
	if userID := refid.NormalizeMixinID(contact.MixinUserID); userID != "" {
		return mixinSendTarget{UserID: userID}, nil
	}
	chatIDs := append([]string(nil), contact.MixinChatIDs...)
	sort.Strings(chatIDs)
	for _, raw := range chatIDs {
		if chatID := refid.NormalizeMixinID(raw); chatID != "" {
			return mixinSendTarget{ConversationID: chatID}, nil
		}
	}
	if id, ok := refid.ParseMixinContactID(contact.ContactID); ok {
		return mixinSendTarget{UserID: id}, nil
	}
	if number, ok := refid.ParseMixinIdentityContactID(contact.ContactID); ok {
		return mixinSendTarget{IdentityNumber: number}, nil
	}
	return mixinSendTarget{}, fmt.Errorf("mixin target not found in mixin_user_id/mixin_chat_ids/contact_id")
}

func ResolveMixinTargetWithChatID(contact contacts.Contact, chatIDHint string) (mixinSendTarget, error) {
	chatID, hasHint, err := refid.ParseMixinChatIDHint(chatIDHint)
	if err != nil {
		return mixinSendTarget{}, err
	}
	if !hasHint {
		return ResolveMixinTarget(contact)
	}
	for _, raw := range contact.MixinChatIDs {
		if refid.NormalizeMixinID(raw) == chatID {
			return mixinSendTarget{ConversationID: chatID}, nil
		}
	}
	if userID := refid.NormalizeMixinID(contact.MixinUserID); userID != "" {
		return mixinSendTarget{UserID: userID}, nil
	}
	return mixinSendTarget{}, fmt.Errorf("mixin chat_id %q not found in mixin_chat_ids and no mixin_user_id fallback", chatID)
}

// MixinLiveTarget is target as the running Mixin channel reads one: "mixin:conversation:<uuid>"
// for a conversation and "mixin:user:<uuid>" for a person, whose conversation the channel opens.
func MixinLiveTarget(target mixinSendTarget) string {
	if conversationID := refid.NormalizeMixinID(target.ConversationID); conversationID != "" {
		return "mixin:conversation:" + conversationID
	}
	if userID := refid.NormalizeMixinID(target.UserID); userID != "" {
		return "mixin:user:" + userID
	}
	return "mixin:@" + strings.TrimSpace(target.IdentityNumber)
}

// ResolveSlackTarget is where a message to contact goes when no chat is named: the contact's
// direct message, and a channel only for a contact that is a channel or is known from channels
// alone. ChannelID is a user ID when the direct message is not open yet; Slack opens it.
func ResolveSlackTarget(contact contacts.Contact) (slackbus.DeliveryTarget, string, error) {
	teamID := strings.TrimSpace(contact.SlackTeamID)
	if teamID != "" {
		if channelID := strings.TrimSpace(contact.SlackDMChannelID); channelID != "" {
			return slackbus.DeliveryTarget{TeamID: teamID, ChannelID: channelID}, "im", nil
		}
	}
	contactIDTeam, userOrChannelID, hasContactID := parseSlackContactID(contact.ContactID)
	// A person is sent a direct message, never a channel they were seen in.
	if hasContactID && isSlackUserID(userOrChannelID) {
		return slackbus.DeliveryTarget{TeamID: contactIDTeam, ChannelID: userOrChannelID}, "im", nil
	}
	if userID := strings.TrimSpace(contact.SlackUserID); teamID != "" && isSlackUserID(userID) {
		return slackbus.DeliveryTarget{TeamID: teamID, ChannelID: userID}, "im", nil
	}
	if teamID != "" {
		channelIDs := append([]string(nil), contact.SlackChannelIDs...)
		sort.Slice(channelIDs, func(i, j int) bool { return channelIDs[i] < channelIDs[j] })
		for _, raw := range channelIDs {
			channelID := strings.TrimSpace(raw)
			if channelID == "" {
				continue
			}
			return slackbus.DeliveryTarget{
				TeamID:    teamID,
				ChannelID: channelID,
			}, slackChatTypeFromChannelID(channelID), nil
		}
	}
	if hasContactID {
		idUpper := strings.ToUpper(userOrChannelID)
		if strings.HasPrefix(idUpper, "C") || strings.HasPrefix(idUpper, "G") || strings.HasPrefix(idUpper, "D") {
			return slackbus.DeliveryTarget{
				TeamID:    contactIDTeam,
				ChannelID: userOrChannelID,
			}, slackChatTypeFromChannelID(userOrChannelID), nil
		}
	}
	return slackbus.DeliveryTarget{}, "", fmt.Errorf("slack target not found in slack_dm_channel_id/slack_channel_ids/contact_id")
}

func ResolveSlackTargetWithChatID(contact contacts.Contact, chatIDHint string) (slackbus.DeliveryTarget, string, bool, error) {
	target, _, chatType, hasHint, err := resolveSlackTarget(contact, chatIDHint)
	return target, chatType, hasHint, err
}

// ResolveSlackSendTarget is where a message to contact goes: the chat chatIDHint names, with its
// thread when it is a thread's chat, else the contact's own (ResolveSlackTarget).
func ResolveSlackSendTarget(contact contacts.Contact, chatIDHint string) (target slackbus.DeliveryTarget, threadTS string, err error) {
	target, threadTS, _, _, err = resolveSlackTarget(contact, chatIDHint)
	return target, threadTS, err
}

func resolveSlackTarget(contact contacts.Contact, chatIDHint string) (slackbus.DeliveryTarget, string, string, bool, error) {
	teamID, channelID, threadTS, hasHint, err := refid.ParseSlackChatID(chatIDHint)
	if err != nil {
		return slackbus.DeliveryTarget{}, "", "", hasHint, err
	}
	if hasHint {
		return slackbus.DeliveryTarget{
			TeamID:    teamID,
			ChannelID: channelID,
		}, threadTS, slackChatTypeFromChannelID(channelID), true, nil
	}
	target, chatType, err := ResolveSlackTarget(contact)
	return target, "", chatType, false, err
}

// SlackLiveTarget is target as the running Slack channel reads one: "slack:<team>:<channel or
// user>", with "/<thread_ts>" for a thread.
func SlackLiveTarget(target slackbus.DeliveryTarget, threadTS string) string {
	out := "slack:" + strings.TrimSpace(target.TeamID) + ":" + strings.TrimSpace(target.ChannelID)
	if threadTS = strings.TrimSpace(threadTS); threadTS != "" {
		out += "/" + threadTS
	}
	return out
}

func isSlackUserID(id string) bool {
	id = strings.ToUpper(strings.TrimSpace(id))
	return strings.HasPrefix(id, "U") || strings.HasPrefix(id, "W")
}

func parseSlackContactID(raw string) (string, string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "slack:") {
		return "", "", false
	}
	parts := strings.Split(strings.TrimSpace(value[len("slack:"):]), ":")
	if len(parts) != 2 {
		return "", "", false
	}
	teamID := strings.TrimSpace(parts[0])
	userOrChannelID := strings.TrimSpace(parts[1])
	if teamID == "" || userOrChannelID == "" {
		return "", "", false
	}
	return teamID, userOrChannelID, true
}

func contactTelegramChatMatch(contact contacts.Contact, chatID int64) (int64, string, bool) {
	if chatID == 0 {
		return 0, "", false
	}
	if contact.TGPrivateChatID == chatID {
		return chatID, "private", true
	}
	for _, groupID := range contact.TGGroupChatIDs {
		if groupID == chatID {
			return chatID, chatTypeFromChatID(chatID), true
		}
	}
	return 0, "", false
}

func slackChatTypeFromChannelID(channelID string) string {
	channelID = strings.ToUpper(strings.TrimSpace(channelID))
	switch {
	case strings.HasPrefix(channelID, "D"), strings.HasPrefix(channelID, "U"), strings.HasPrefix(channelID, "W"):
		return "im"
	case strings.HasPrefix(channelID, "G"):
		return "private_channel"
	default:
		return "channel"
	}
}

func preferredChat(contact contacts.Contact) (int64, string, bool) {
	privateChatID := contact.TGPrivateChatID
	groupIDs := append([]int64(nil), contact.TGGroupChatIDs...)
	sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })
	if privateChatID != 0 {
		return privateChatID, "private", true
	}
	for _, groupID := range groupIDs {
		if groupID != 0 {
			return groupID, chatTypeFromChatID(groupID), true
		}
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(contact.ContactID)), "tg:") && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(contact.ContactID)), "tg:@") {
		idText := strings.TrimSpace(strings.TrimSpace(contact.ContactID)[len("tg:"):])
		if chatID, err := strconv.ParseInt(idText, 10, 64); err == nil && chatID != 0 {
			return chatID, chatTypeFromChatID(chatID), true
		}
	}
	return 0, "", false
}

func chatTypeFromChatID(chatID int64) string {
	if chatID < 0 {
		return "supergroup"
	}
	return "private"
}
