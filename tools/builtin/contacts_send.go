package builtin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/contacts"
	"github.com/quailyquaily/mistermorph/internal/chatinfo"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/contactsruntime"
	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/toolparams"
)

const (
	contactsSendContentType = "application/json"
)

type ContactsSendToolOptions struct {
	Enabled          bool
	ContactsDir      string
	TelegramBotToken string
	TelegramBaseURL  string
	// SlackBotToken and SlackBaseURL are the legacy slack.* settings, used for a send when no Slack
	// channel runs in this process and the built-in Slack plugin has no token of its own.
	SlackBotToken    string
	SlackBaseURL     string
	LineChannelToken string
	LineBaseURL      string
	// LarkAppID, LarkAppSecret and LarkBaseURL are the legacy lark.* settings, used for a send when
	// no Lark channel runs in this process and the built-in Lark plugin has none of its own.
	LarkAppID         string
	LarkAppSecret     string
	LarkBaseURL       string
	MixinKeystoreFile string
	FailureCooldown   time.Duration
	// AgentSendCooldown is the minimum interval between sends to the same Agent contact.
	AgentSendCooldown time.Duration
	// StateDir is the runtime's state dir; its Agent Link node sends to mm: contacts.
	StateDir string
	// AgentLinkReplyTimeout is how long agent_send waits for an Agent Link agent's answer.
	AgentLinkReplyTimeout time.Duration
	// PathRoots are where a file to send may come from: file_cache_dir and the task's workspace.
	// FileStateDir is never sent from.
	PathRoots pathroots.PathRoots
}

type ContactsSendTool struct {
	opts     ContactsSendToolOptions
	deferred bool
}

func NewContactsSendTool(opts ContactsSendToolOptions) *ContactsSendTool {
	return &ContactsSendTool{opts: opts}
}

// NewDeferredContactsSendTool is contacts_send as a tools.Deferred tool: with tool search on, it
// stays out of requests until the model finds it with tool_search. It sends exactly as
// NewContactsSendTool's does.
func NewDeferredContactsSendTool(opts ContactsSendToolOptions) *ContactsSendTool {
	return &ContactsSendTool{opts: opts, deferred: true}
}

func (t *ContactsSendTool) Name() string { return "contacts_send" }

// Deferred reports whether tool search hides the tool until the model finds it.
func (t *ContactsSendTool) Deferred() bool { return t != nil && t.deferred }

func (t *ContactsSendTool) Description() string {
	return `Sends a message or a file to one or more contacts.
		IF sending to multiple contacts THEN pass comma-separated contact_id values. Find contact_id values with contacts_list.
	  Message goes to the contact's own reachable route (Telegram, Slack, LINE, Lark, Discord, Mixin, WeChat, WhatsApp, Bluesky, X or Agent Link), or to the chat_id given; it is never sent to another contact. A contact_id with a channel prefix (tg:, slack:, ...) sends only on that channel.
		An unknown contact, a contact with no reachable route, or a chat_id the contact cannot receive in fails with an error. In the result, outcome.accepted=false with outcome.error means the channel did not deliver the message.
		To send a file, pass its path; text becomes an optional caption. One file per call, at most 20 MiB (64 MiB to Agent Link agents on a route that streams files).
		Files can be sent on Telegram, Slack, Lark, Discord, Mixin, WeChat, WhatsApp and Agent Link (at most 2 MiB there when the route does not stream files), not LINE.
		The file must be under file_cache_dir or workspace_dir; copy a file from anywhere else into file_cache_dir first.
		NEVER send a text message to the person who is talking with you, or to the people in the chat history: answer in the conversation instead. A file (path, caption optional) may be sent to the person talking with you.`
}

func (t *ContactsSendTool) ParameterSchema() string {
	return contactSendParameterSchema(true)
}

// contactSendParameterSchema is the schema of contacts_send, and of agent_send without the file
// parameters.
func contactSendParameterSchema(withFile bool) string {
	properties := map[string]any{
		"contact_id": map[string]any{
			"type":        "string",
			"description": "Target contact_id. Multiple contacts may be provided as a comma-separated list. e.g.: slack:<team_id>:<user_id>, tg:@<username>, tg:<chat_id>, line_user:<user_id>, line:<chat_id>, lark_user:<open_id>, lark:<chat_id>, mixin:<user_uuid>.",
		},
		"text": map[string]any{
			"type":        "string",
			"description": "Message body; tool wraps it into envelope JSON. Telegram renders Markdown in it (bold, italic, code, links); write plain Markdown, not Telegram MarkdownV2 escapes. With path, the file's caption.",
		},
		"message_base64": map[string]any{
			"type":        "string",
			"description": "Optional base64 JSON envelope payload when text is not used.",
		},
		"chat_id": map[string]any{
			"type":        "string",
			"description": "Optional chat id hint. e.g. slack:<team_id>:<channel_id>, tg:<chat_id>, line:<chat_id>, lark:<chat_id>, or mixin:<conversation_uuid>.",
		},
		"content_type": map[string]any{
			"type":        "string",
			"description": "Optional Payload type (default application/json).",
		},
		"session_id": map[string]any{
			"type":        "string",
			"description": "Optional UUIDv7 session_id; auto-generated when omitted.",
		},
		"reply_to": map[string]any{
			"type":        "string",
			"description": "Optional reply_to message_id.",
		},
	}
	if withFile {
		properties["path"] = map[string]any{
			"type":        "string",
			"description": "Optional local file to send. Supports file_cache_dir/... and workspace_dir/... aliases, absolute paths inside either, and relative paths (looked up in file_cache_dir, then workspace_dir). text becomes the caption; it may be omitted. Cannot be combined with message_base64.",
		}
		properties["filename"] = map[string]any{
			"type":        "string",
			"description": "Optional display filename for path; defaults to the file's name.",
		}
	}
	s := map[string]any{
		"type":       "object",
		"properties": properties,
		"required":   []string{"contact_id"},
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return string(b)
}

func (t *ContactsSendTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	if t == nil {
		return "", fmt.Errorf("contacts_send tool is disabled")
	}
	return executeContactSendTool(ctx, params, t.opts, contactsSendPolicy)
}

type contactSendExecutionPolicy struct {
	toolName                 string
	allowFiles               bool
	blockCurrentConversation bool
	activeAgentsOnly         bool
	activeAgentIDs           map[string]struct{}
	// waitForReplies makes a send over Agent Link wait for the agent's answer.
	waitForReplies bool
	// agentLinkFilesOnly sends files over Agent Link only.
	agentLinkFilesOnly bool
	stateDir           string
	replyTimeout       time.Duration
}

var contactsSendPolicy = contactSendExecutionPolicy{
	toolName:                 "contacts_send",
	allowFiles:               true,
	blockCurrentConversation: true,
}

func executeContactSendTool(ctx context.Context, params map[string]any, opts ContactsSendToolOptions, policy contactSendExecutionPolicy) (string, error) {
	params, paramErr := toolparams.Normalize(policy.toolName, params, nil)
	if paramErr != nil {
		return "", paramErr
	}

	if !opts.Enabled {
		return "", fmt.Errorf("%s tool is disabled", policy.toolName)
	}
	contactIDs, err := parseContactsSendContactIDs(params)
	if err != nil {
		return "", err
	}
	chatID, err := parseContactsSendChatID(params)
	if err != nil {
		return "", err
	}
	file, err := parseContactsSendFile(ctx, params, opts.PathRoots, policy)
	if err != nil {
		return "", err
	}
	// A text message to the person this conversation is with would repeat the task's own reply,
	// so it is refused; a file is not something the reply carries, so it may go to them.
	if policy.blockCurrentConversation && file == nil && len(contactIDs) == 1 {
		if runtimeCtx, ok := ContactsSendRuntimeContextFromContext(ctx); ok {
			if field, target, blocked := contactsSendBlockedTarget(contactIDs[0], chatID, runtimeCtx); blocked {
				return "", contactsSendCurrentConversationError(policy.toolName, field, target)
			}
		}
	}
	contactsDir := pathutil.ExpandHomePath(strings.TrimSpace(opts.ContactsDir))
	if contactsDir == "" {
		return "", fmt.Errorf("contacts dir is not configured")
	}
	store := contacts.NewStoreInStateDir(pathutil.ExpandHomePath(strings.TrimSpace(opts.StateDir)), contactsDir)
	if policy.activeAgentsOnly {
		activeAgentIDs, err := loadActiveAgentContactIDs(ctx, store)
		if err != nil {
			return "", err
		}
		policy.activeAgentIDs = activeAgentIDs
	}
	policy.stateDir = strings.TrimSpace(opts.StateDir)
	policy.replyTimeout = opts.AgentLinkReplyTimeout
	if policy.replyTimeout <= 0 {
		policy.replyTimeout = configdefaults.DefaultAgentLinkReplyTimeout
	}
	if policy.agentLinkFilesOnly {
		if out, handled, err := attachToAgentLinkReply(ctx, params, contactIDs, file, policy); handled {
			return out, err
		}
	}

	sender, err := contactsruntime.NewRoutingSender(ctx, contactsruntime.SenderOptions{
		TelegramBotToken: strings.TrimSpace(opts.TelegramBotToken),
		TelegramBaseURL:  strings.TrimSpace(opts.TelegramBaseURL),
		SlackBotToken:    strings.TrimSpace(opts.SlackBotToken),
		SlackBaseURL:     strings.TrimSpace(opts.SlackBaseURL),
		// The Slack plugin's own token comes before the legacy one above. It is read when a Slack
		// message is sent without a running Slack channel, and not before.
		SlackCredentials: func() (string, string) {
			return slacklegacy.OwnSendCredentials(pathutil.ExpandHomePath(strings.TrimSpace(opts.StateDir)))
		},
		LineChannelToken: strings.TrimSpace(opts.LineChannelToken),
		LineBaseURL:      strings.TrimSpace(opts.LineBaseURL),
		// As with Slack: the LINE plugin's own token comes before the legacy one above.
		LineCredentials: func() (string, string) {
			return linelegacy.OwnSendCredentials(pathutil.ExpandHomePath(strings.TrimSpace(opts.StateDir)))
		},
		LarkAppID:     strings.TrimSpace(opts.LarkAppID),
		LarkAppSecret: strings.TrimSpace(opts.LarkAppSecret),
		LarkBaseURL:   strings.TrimSpace(opts.LarkBaseURL),
		// The Lark plugin's own credentials come before the legacy ones above, as Slack's do.
		LarkCredentials: func() (string, string, string) {
			own := larklegacy.OwnSendCredentials(pathutil.ExpandHomePath(strings.TrimSpace(opts.StateDir)))
			return own.AppID, own.AppSecret, own.BaseURL
		},
		MixinKeystoreFile: strings.TrimSpace(opts.MixinKeystoreFile),
		// The Mixin plugin's own keystore comes before the legacy file above. It is read when a
		// Mixin message is sent without a running Mixin channel, and not before.
		MixinCredentials: func() (string, string) {
			return mixinlegacy.SendCredentials(nil, pathutil.ExpandHomePath(strings.TrimSpace(opts.StateDir)))
		},
		AgentLinkStateDir: strings.TrimSpace(opts.StateDir),
	})
	if err != nil {
		return "", err
	}
	defer sender.Close()

	svc := contacts.NewServiceWithOptions(
		store,
		contacts.ServiceOptions{
			FailureCooldown:   opts.FailureCooldown,
			AgentSendCooldown: opts.AgentSendCooldown,
		},
	)
	return executeContactsSendResolved(ctx, params, contactIDs, chatID, file, svc, sender, time.Now().UTC(), policy)
}

func executeContactsSendResolved(
	ctx context.Context,
	params map[string]any,
	contactIDs []string,
	chatID string,
	file *contacts.ShareFile,
	svc *contacts.Service,
	sender contacts.Sender,
	now time.Time,
	policy contactSendExecutionPolicy,
) (string, error) {
	if svc == nil {
		return "", fmt.Errorf("contacts service is required")
	}
	if sender == nil {
		return "", fmt.Errorf("contacts sender is required")
	}
	if len(contactIDs) == 1 {
		return executeContactsSendSingle(ctx, params, strings.TrimSpace(contactIDs[0]), chatID, file, svc, sender, now, policy)
	}
	baseText, err := contactsSendBaseText(params, file)
	if err != nil {
		return "", err
	}
	recipients, err := resolveContactsSendRecipients(ctx, svc, contactIDs, policy)
	if err != nil {
		return "", err
	}
	for _, recipient := range recipients {
		if err := checkFileRecipient(policy, recipient.ContactID, recipient.Contact, chatID, file); err != nil {
			return "", err
		}
	}
	for _, recipient := range recipients {
		if policy.skipsAgentSendCooldown(ctx, recipient.Contact, chatID) {
			continue
		}
		if err := checkAgentSendCooldown(policy.toolName, recipient.ContactID, recipient.Contact, now); err != nil {
			return "", err
		}
	}
	plan, err := planContactsSendBatch(recipients, chatID)
	if err != nil {
		return "", err
	}
	if policy.blockCurrentConversation && file == nil {
		if runtimeCtx, ok := ContactsSendRuntimeContextFromContext(ctx); ok {
			if err := checkContactsSendPlanBlocked(plan, runtimeCtx, policy.toolName); err != nil {
				return "", err
			}
		}
	}

	outcomes := make([]map[string]any, 0, len(plan))
	asks := make([]*agentLinkAsk, 0, len(plan))
	defer func() {
		for _, ask := range asks {
			if ask != nil {
				ask.stop()
			}
		}
	}()
	for _, item := range plan {
		sendParams := contactsSendParamsWithText(params, item.Text(baseText))
		var itemContact contacts.Contact
		if policy.waitForReplies {
			itemContact, err = svc.ResolveSendContact(ctx, item.ContactID)
			if err != nil {
				return "", err
			}
			if node, instanceID, ok := agentLinkInstanceFor(policy.stateDir, itemContact, item.ChatID); ok {
				sendParams = agentLinkSessionParams(ctx, sendParams, node, instanceID)
			}
		}
		contentType, payload, err := buildSendPayload(sendParams, now, file != nil)
		if err != nil {
			return "", err
		}
		decision := contacts.ShareDecision{
			ContactID:           item.ContactID,
			RecipientContactIDs: append([]string(nil), item.RecipientContactIDs...),
			ChatID:              item.ChatID,
			ContentType:         contentType,
			PayloadBase64:       payload,
			File:                file,
		}
		decision.ItemID = "manual_" + uuid.NewString()
		decision.IdempotencyKey = "manual:" + uuid.NewString()

		ask := expectAgentLinkReply(ctx, policy, itemContact, decision)
		outcome, err := svc.SendDecision(ctx, now, decision, sender)
		if err != nil || !outcome.Accepted && !outcome.Queued {
			ask.abandon()
			ask = nil
		}
		if err != nil {
			return "", err
		}
		if ask != nil {
			ask.sent(ctx, item.Text(baseText), file)
		}
		asks = append(asks, ask)
		result := map[string]any{
			"chat_id":    item.ChatID,
			"mentions":   append([]string(nil), item.Mentions...),
			"recipients": append([]string(nil), item.RecipientContactIDs...),
			"outcome":    outcome,
		}
		if file != nil {
			if err := auditContactsSendFile(ctx, policy.toolName, file, item.RecipientContactIDs, outcome); err != nil {
				result["audit_error"] = err.Error()
			}
		}
		outcomes = append(outcomes, result)
	}
	for i, reply := range waitAgentLinkReplies(ctx, asks, policy.replyTimeout) {
		if reply != nil {
			outcomes[i]["reply"] = reply
		}
	}
	out, _ := json.MarshalIndent(map[string]any{
		"outcomes": outcomes,
	}, "", "  ")
	return string(out), nil
}

func executeContactsSendSingle(
	ctx context.Context,
	params map[string]any,
	contactID string,
	chatID string,
	file *contacts.ShareFile,
	svc *contacts.Service,
	sender contacts.Sender,
	now time.Time,
	policy contactSendExecutionPolicy,
) (string, error) {
	resolvedChatID, err := resolveContactsSendChatTargetHint(contactID, chatID)
	if err != nil {
		return "", err
	}
	contact, err := svc.ResolveSendContact(ctx, contactID)
	if err != nil {
		return "", err
	}
	if policy.activeAgentsOnly {
		if err := validateActiveAgentRecipient(policy.activeAgentIDs, contactID, contact); err != nil {
			return "", err
		}
	}
	if err := checkFileRecipient(policy, contactID, contact, resolvedChatID, file); err != nil {
		return "", err
	}
	if !policy.skipsAgentSendCooldown(ctx, contact, resolvedChatID) {
		if err := checkAgentSendCooldown(policy.toolName, contactID, contact, now); err != nil {
			return "", err
		}
	}
	sendParams, err := contactsSendParamsWithSingleMention(params, contactID, resolvedChatID, contact, file)
	if err != nil {
		return "", err
	}
	if policy.waitForReplies {
		if node, instanceID, ok := agentLinkInstanceFor(policy.stateDir, contact, resolvedChatID); ok {
			sendParams = agentLinkSessionParams(ctx, sendParams, node, instanceID)
		}
	}
	contentType, payload, err := buildSendPayload(sendParams, now, file != nil)
	if err != nil {
		return "", err
	}
	decision := contacts.ShareDecision{
		ContactID:     contactID,
		ChatID:        resolvedChatID,
		ContentType:   contentType,
		PayloadBase64: payload,
		File:          file,
	}
	decision.ItemID = "manual_" + uuid.NewString()
	decision.IdempotencyKey = "manual:" + uuid.NewString()

	ask := expectAgentLinkReply(ctx, policy, contact, decision)
	outcome, err := svc.SendDecision(ctx, now, decision, sender)
	if err != nil || !outcome.Accepted && !outcome.Queued {
		ask.abandon()
		ask = nil
	}
	if err != nil {
		return "", err
	}
	result := map[string]any{
		"outcome": outcome,
	}
	if ask != nil {
		text, _ := sendParams["text"].(string)
		ask.sent(ctx, strings.TrimSpace(text), file)
		result["reply"] = waitAgentLinkReplies(ctx, []*agentLinkAsk{ask}, policy.replyTimeout)[0]
	}
	if file != nil {
		if err := auditContactsSendFile(ctx, policy.toolName, file, []string{contactID}, outcome); err != nil {
			result["audit_error"] = err.Error()
		}
	}
	out, _ := json.MarshalIndent(result, "", "  ")
	return string(out), nil
}

func resolveContactsSendChatTargetHint(contactID string, chatID string) (string, error) {
	chatID = strings.TrimSpace(chatID)
	contactChatID, err := chatinfo.NormalizeChatID(contactID)
	if err != nil {
		return chatID, nil
	}
	if chatID == "" {
		return contactChatID, nil
	}
	targetChatID, err := chatinfo.NormalizeChatID(chatID)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(contactChatID, targetChatID) {
		return "", fmt.Errorf("chat_id must be empty or match contact_id when contact_id is a chat target")
	}
	return targetChatID, nil
}

func contactsSendParamsWithSingleMention(params map[string]any, contactID string, chatID string, contact contacts.Contact, file *contacts.ShareFile) (map[string]any, error) {
	channel, err := contacts.ResolveDecisionChannel(contact, contacts.ShareDecision{
		ContactID: contactID,
		ChatID:    chatID,
	})
	if err != nil {
		return nil, err
	}
	mention := contactsSendMentionForContact(contact, channel)
	if mention == "" {
		return params, nil
	}
	baseText, err := contactsSendBaseText(params, file)
	if err != nil {
		return nil, err
	}
	return contactsSendParamsWithText(params, contactsSendPlanItem{
		Mentions: []string{mention},
	}.Text(baseText)), nil
}

func parseContactsSendContactIDs(params map[string]any) ([]string, error) {
	raw, ok := params["contact_id"].(string)
	if !ok {
		return nil, fmt.Errorf("missing required param: contact_id")
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("missing required param: contact_id")
	}
	return out, nil
}

type contactsSendRecipient struct {
	ContactID string
	Contact   contacts.Contact
}

type contactsSendPlanItem struct {
	ContactID           string
	ChatID              string
	RecipientContactIDs []string
	Mentions            []string
}

func (i contactsSendPlanItem) Text(baseText string) string {
	baseText = strings.TrimSpace(baseText)
	mentions := make([]string, 0, len(i.Mentions))
	seen := map[string]bool{}
	for _, raw := range i.Mentions {
		mention := strings.TrimSpace(raw)
		if mention == "" {
			continue
		}
		if seen[mention] {
			continue
		}
		seen[mention] = true
		mentions = append(mentions, mention)
	}
	if len(mentions) == 0 {
		return baseText
	}
	if baseText == "" {
		return strings.Join(mentions, " ")
	}
	return strings.Join(mentions, " ") + " " + baseText
}

type contactsSendRouteCandidate struct {
	Channel string
	ChatID  string
	Mention string
	Key     string
}

func resolveContactsSendRecipients(ctx context.Context, svc *contacts.Service, contactIDs []string, policy contactSendExecutionPolicy) ([]contactsSendRecipient, error) {
	recipients := make([]contactsSendRecipient, 0, len(contactIDs))
	for _, contactID := range contactIDs {
		contact, err := svc.ResolveSendContact(ctx, contactID)
		if err != nil {
			return nil, err
		}
		if policy.activeAgentsOnly {
			if err := validateActiveAgentRecipient(policy.activeAgentIDs, contactID, contact); err != nil {
				return nil, err
			}
		}
		if err := validateContactsSendDefaultRoute(contact); err != nil {
			return nil, err
		}
		recipients = append(recipients, contactsSendRecipient{
			ContactID: strings.TrimSpace(contactID),
			Contact:   contact,
		})
	}
	return recipients, nil
}

// checkAgentSendCooldown rejects a send to an Agent contact that is still cooling down from the
// previous send.
func checkAgentSendCooldown(toolName, contactID string, contact contacts.Contact, now time.Time) error {
	if !contact.AgentSendCoolingDown(now) {
		return nil
	}
	return fmt.Errorf("%s target %q is cooling down until %s; wait before messaging this Agent again", toolName, strings.TrimSpace(contactID), contact.CooldownUntil.UTC().Format(time.RFC3339))
}

func validateContactsSendDefaultRoute(contact contacts.Contact) error {
	channel, err := contacts.ResolveDecisionChannel(contact, contacts.ShareDecision{ContactID: contact.ContactID})
	if err != nil {
		return err
	}
	switch channel {
	case contacts.ChannelTelegram:
		_, _, err = contactsruntime.ResolveTelegramTarget(contact)
	case contacts.ChannelSlack:
		_, _, err = contactsruntime.ResolveSlackTarget(contact)
	case contacts.ChannelLine:
		_, err = contactsruntime.ResolveLineTarget(contact)
	case contacts.ChannelLark:
		_, err = contactsruntime.ResolveLarkTarget(contact)
	case contacts.ChannelMixin:
		_, err = contactsruntime.ResolveMixinTarget(contact)
	case contacts.ChannelAgentLink:
		if _, ok := contacts.AgentLinkInstanceID(contact.ContactID); !ok {
			err = fmt.Errorf("contact %s is not an Agent Link agent", contact.ContactID)
		}
	default:
		err = fmt.Errorf("unsupported delivery channel: %s", channel)
	}
	return err
}

func planContactsSendBatch(recipients []contactsSendRecipient, chatID string) ([]contactsSendPlanItem, error) {
	if len(recipients) == 0 {
		return nil, fmt.Errorf("contact_id is required")
	}
	if strings.TrimSpace(chatID) != "" {
		return planContactsSendExplicitChatBatch(recipients, chatID)
	}
	routesByIndex := make(map[int][]contactsSendRouteCandidate, len(recipients))
	for i, recipient := range recipients {
		routesByIndex[i] = contactsSendRouteCandidates(recipient.Contact)
	}
	remaining := make(map[int]bool, len(recipients))
	for i := range recipients {
		remaining[i] = true
	}

	plan := make([]contactsSendPlanItem, 0, len(recipients))
	for {
		routeGroups := map[string]struct {
			route   contactsSendRouteCandidate
			members []int
		}{}
		for i := range remaining {
			seenRoutes := map[string]bool{}
			for _, route := range routesByIndex[i] {
				if route.Key == "" || route.Mention == "" || seenRoutes[route.Key] {
					continue
				}
				seenRoutes[route.Key] = true
				group := routeGroups[route.Key]
				group.route = route
				group.members = append(group.members, i)
				routeGroups[route.Key] = group
			}
		}

		bestKey := ""
		var best struct {
			route   contactsSendRouteCandidate
			members []int
		}
		for key, group := range routeGroups {
			if len(group.members) < 2 {
				continue
			}
			sort.Ints(group.members)
			if bestKey == "" || len(group.members) > len(best.members) || (len(group.members) == len(best.members) && key < bestKey) {
				bestKey = key
				best = group
			}
		}
		if bestKey == "" {
			break
		}
		plan = append(plan, contactsSendPlanItemForRoute(recipients, best.members, best.route))
		for _, idx := range best.members {
			delete(remaining, idx)
		}
	}

	left := make([]int, 0, len(remaining))
	for idx := range remaining {
		left = append(left, idx)
	}
	sort.Ints(left)
	for _, idx := range left {
		routes := routesByIndex[idx]
		if len(routes) > 0 {
			plan = append(plan, contactsSendPlanItemForRoute(recipients, []int{idx}, routes[0]))
			continue
		}
		recipient := recipients[idx]
		plan = append(plan, contactsSendPlanItem{
			ContactID:           strings.TrimSpace(recipient.Contact.ContactID),
			RecipientContactIDs: []string{strings.TrimSpace(recipient.Contact.ContactID)},
		})
	}
	return plan, nil
}

func planContactsSendExplicitChatBatch(recipients []contactsSendRecipient, chatID string) ([]contactsSendPlanItem, error) {
	targetChatID, err := chatinfo.NormalizeChatID(chatID)
	if err != nil {
		return nil, err
	}
	matchChatID := targetChatID
	if strings.HasPrefix(targetChatID, "tg:") {
		telegramChatID, _, parseErr := refid.ParseTelegramChatIDHint(targetChatID)
		if parseErr != nil {
			return nil, parseErr
		}
		matchChatID = "tg:" + strconv.FormatInt(telegramChatID, 10)
	}

	memberIndexes := make([]int, 0, len(recipients))
	var selectedRoute contactsSendRouteCandidate
	for i, recipient := range recipients {
		route, matched := contactsSendExplicitChatRoute(recipient.Contact, targetChatID, matchChatID)
		if !matched {
			return nil, fmt.Errorf("chat_id %q is unavailable for contact_id %q", targetChatID, strings.TrimSpace(recipient.ContactID))
		}
		if selectedRoute.Channel == "" {
			selectedRoute = route
		}
		memberIndexes = append(memberIndexes, i)
	}
	return []contactsSendPlanItem{contactsSendPlanItemForRoute(recipients, memberIndexes, selectedRoute)}, nil
}

func contactsSendExplicitChatRoute(contact contacts.Contact, targetChatID string, matchChatID string) (contactsSendRouteCandidate, bool) {
	for _, route := range contactsSendRouteCandidates(contact) {
		if !strings.EqualFold(route.ChatID, matchChatID) {
			continue
		}
		route.ChatID = targetChatID
		route.Key = route.Channel + "|" + targetChatID
		return route, true
	}

	lineChatID, hasLineHint, err := refid.ParseLineChatIDHint(targetChatID)
	if err != nil || !hasLineHint {
		return contactsSendRouteCandidate{}, false
	}
	for _, raw := range contact.LineChatIDs {
		if strings.EqualFold(refid.NormalizeLineID(raw), lineChatID) {
			return contactsSendRouteCandidate{
				Channel: contacts.ChannelLine,
				ChatID:  targetChatID,
				Key:     contacts.ChannelLine + "|" + targetChatID,
			}, true
		}
	}
	if contactChatID, ok := refid.ParseLineChatContactID(contact.ContactID); ok && strings.EqualFold(contactChatID, lineChatID) {
		return contactsSendRouteCandidate{
			Channel: contacts.ChannelLine,
			ChatID:  targetChatID,
			Key:     contacts.ChannelLine + "|" + targetChatID,
		}, true
	}
	return contactsSendRouteCandidate{}, false
}

func contactsSendPlanItemForRoute(recipients []contactsSendRecipient, memberIndexes []int, route contactsSendRouteCandidate) contactsSendPlanItem {
	sort.Ints(memberIndexes)
	item := contactsSendPlanItem{
		ChatID:              strings.TrimSpace(route.ChatID),
		RecipientContactIDs: make([]string, 0, len(memberIndexes)),
		Mentions:            make([]string, 0, len(memberIndexes)),
	}
	for _, idx := range memberIndexes {
		recipient := recipients[idx]
		contactID := strings.TrimSpace(recipient.Contact.ContactID)
		if item.ContactID == "" {
			item.ContactID = contactID
		}
		item.RecipientContactIDs = append(item.RecipientContactIDs, contactID)
		if mention := contactsSendMentionForContact(recipient.Contact, route.Channel); mention != "" {
			item.Mentions = append(item.Mentions, mention)
		}
	}
	return item
}

func contactsSendRouteCandidates(contact contacts.Contact) []contactsSendRouteCandidate {
	var out []contactsSendRouteCandidate
	seen := map[string]bool{}
	add := func(channel, chatID, mention string) {
		channel = strings.TrimSpace(channel)
		chatID = strings.TrimSpace(chatID)
		mention = strings.TrimSpace(mention)
		if channel == "" || chatID == "" || mention == "" {
			return
		}
		key := channel + "|" + chatID
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, contactsSendRouteCandidate{
			Channel: channel,
			ChatID:  chatID,
			Mention: mention,
			Key:     key,
		})
	}

	if mention := contactsSendMentionForContact(contact, contacts.ChannelTelegram); mention != "" {
		groupIDs := append([]int64(nil), contact.TGGroupChatIDs...)
		sort.Slice(groupIDs, func(i, j int) bool { return groupIDs[i] < groupIDs[j] })
		for _, chatID := range groupIDs {
			if chatID != 0 {
				add(contacts.ChannelTelegram, "tg:"+strconv.FormatInt(chatID, 10), mention)
			}
		}
		if chatID, ok := contactsSendTelegramChatIDFromContactID(contact.ContactID); ok && chatID < 0 {
			add(contacts.ChannelTelegram, "tg:"+strconv.FormatInt(chatID, 10), mention)
		}
	}

	if mention := contactsSendMentionForContact(contact, contacts.ChannelSlack); mention != "" {
		teamID := strings.TrimSpace(contact.SlackTeamID)
		if contactTeamID, _, ok := contactsSendSlackContactParts(contact.ContactID); teamID == "" && ok {
			teamID = contactTeamID
		}
		if teamID != "" {
			channelIDs := append([]string(nil), contact.SlackChannelIDs...)
			sort.Strings(channelIDs)
			for _, raw := range channelIDs {
				channelID := strings.TrimSpace(raw)
				if contactsSendSlackChannelCanMention(channelID) {
					add(contacts.ChannelSlack, "slack:"+teamID+":"+channelID, mention)
				}
			}
			if _, channelID, ok := contactsSendSlackContactParts(contact.ContactID); ok && contactsSendSlackChannelCanMention(channelID) {
				add(contacts.ChannelSlack, "slack:"+teamID+":"+channelID, mention)
			}
		}
	}

	if mention := contactsSendMentionForContact(contact, contacts.ChannelLark); mention != "" {
		chatIDs := append([]string(nil), contact.LarkChatIDs...)
		sort.Strings(chatIDs)
		for _, raw := range chatIDs {
			if chatID := refid.NormalizeLarkID(raw); chatID != "" {
				add(contacts.ChannelLark, "lark:"+chatID, mention)
			}
		}
		if chatID, ok := refid.ParseLarkChatContactID(contact.ContactID); ok {
			add(contacts.ChannelLark, "lark:"+chatID, mention)
		}
	}

	if mention := contactsSendMentionForContact(contact, contacts.ChannelMixin); mention != "" {
		chatIDs := append([]string(nil), contact.MixinChatIDs...)
		sort.Strings(chatIDs)
		for _, raw := range chatIDs {
			if chatID := refid.NormalizeMixinID(raw); chatID != "" {
				add(contacts.ChannelMixin, "mixin:"+chatID, mention)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func contactsSendMentionForContact(contact contacts.Contact, channel string) string {
	switch channel {
	case contacts.ChannelTelegram:
		username := strings.TrimSpace(contact.TGUsername)
		if username == "" {
			contactID := strings.TrimSpace(contact.ContactID)
			if strings.HasPrefix(strings.ToLower(contactID), "tg:@") {
				username = strings.TrimSpace(contactID[len("tg:@"):])
			}
		}
		username = strings.TrimPrefix(strings.TrimSpace(username), "@")
		if username == "" || strings.ContainsAny(username, " \t\r\n") {
			return ""
		}
		return "@" + username
	case contacts.ChannelSlack:
		userID := strings.TrimSpace(contact.SlackUserID)
		if userID == "" {
			_, id, ok := contactsSendSlackContactParts(contact.ContactID)
			if ok && contactsSendSlackUserCanMention(id) {
				userID = id
			}
		}
		if !contactsSendSlackUserCanMention(userID) {
			return ""
		}
		return "<@" + strings.TrimSpace(userID) + ">"
	case contacts.ChannelLark:
		openID := refid.NormalizeLarkID(contact.LarkOpenID)
		if openID == "" {
			if parsed, ok := refid.ParseLarkUserContactID(contact.ContactID); ok {
				openID = parsed
			}
		}
		if openID == "" {
			return ""
		}
		name := strings.TrimSpace(contact.ContactNickname)
		if name == "" {
			name = openID
		}
		return `<at user_id="` + contactsSendEscapeLarkText(openID) + `">` + contactsSendEscapeLarkText(name) + `</at>`
	case contacts.ChannelMixin:
		identity := strings.TrimPrefix(strings.TrimSpace(contact.MixinIdentityNumber), "@")
		if identity == "" || strings.ContainsAny(identity, " \t\r\n") {
			return ""
		}
		return "@" + identity
	default:
		return ""
	}
}

func contactsSendTelegramChatIDFromContactID(raw string) (int64, bool) {
	value := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(value), "tg:@") || !strings.HasPrefix(strings.ToLower(value), "tg:") {
		return 0, false
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(value[len("tg:"):]), 10, 64)
	return chatID, err == nil && chatID != 0
}

func contactsSendSlackContactParts(raw string) (string, string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "slack:") {
		return "", "", false
	}
	parts := strings.Split(strings.TrimSpace(value[len("slack:"):]), ":")
	if len(parts) != 2 {
		return "", "", false
	}
	teamID := strings.TrimSpace(parts[0])
	id := strings.TrimSpace(parts[1])
	if teamID == "" || id == "" {
		return "", "", false
	}
	return teamID, id, true
}

func contactsSendSlackChannelCanMention(channelID string) bool {
	id := strings.ToUpper(strings.TrimSpace(channelID))
	return strings.HasPrefix(id, "C") || strings.HasPrefix(id, "G")
}

func contactsSendSlackUserCanMention(userID string) bool {
	id := strings.ToUpper(strings.TrimSpace(userID))
	return strings.HasPrefix(id, "U") || strings.HasPrefix(id, "W")
}

func contactsSendEscapeLarkText(value string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return replacer.Replace(strings.TrimSpace(value))
}

// contactsSendBaseText is the message text before mentions: a file's optional caption, or the
// required message text.
func contactsSendBaseText(params map[string]any, file *contacts.ShareFile) (string, error) {
	if file != nil {
		text, _ := params["text"].(string)
		return strings.TrimSpace(text), nil
	}
	return contactsSendBaseMessageText(params)
}

func contactsSendBaseMessageText(params map[string]any) (string, error) {
	if text, ok := params["text"].(string); ok {
		text = strings.TrimSpace(text)
		if text != "" {
			return text, nil
		}
	}
	raw, ok := params["message_base64"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("text or message_base64 is required")
	}
	if _, _, err := resolveSendPayload(params, time.Now().UTC()); err != nil {
		return "", err
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("message_base64 decode failed: %w", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(payloadBytes, &envelope); err != nil {
		return "", fmt.Errorf("message_base64 must be envelope json")
	}
	text, _ := envelope["text"].(string)
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("message envelope missing text")
	}
	return text, nil
}

func contactsSendParamsWithText(params map[string]any, text string) map[string]any {
	out := make(map[string]any, len(params)+1)
	for key, value := range params {
		out[key] = value
	}
	out["text"] = strings.TrimSpace(text)
	delete(out, "message_base64")
	if _, hasSession := out["session_id"]; !hasSession {
		if sessionID := contactsSendSessionIDFromMessageBase64(params); sessionID != "" {
			out["session_id"] = sessionID
		}
	}
	return out
}

func contactsSendSessionIDFromMessageBase64(params map[string]any) string {
	raw, ok := params["message_base64"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return ""
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	var envelope map[string]any
	if err := json.Unmarshal(payloadBytes, &envelope); err != nil {
		return ""
	}
	sessionID, _ := envelope["session_id"].(string)
	return strings.TrimSpace(sessionID)
}

func checkContactsSendPlanBlocked(plan []contactsSendPlanItem, runtimeCtx ContactsSendRuntimeContext, toolName string) error {
	for _, item := range plan {
		for _, contactID := range item.RecipientContactIDs {
			if field, target, blocked := contactsSendBlockedTarget(contactID, item.ChatID, runtimeCtx); blocked {
				return contactsSendCurrentConversationError(toolName, field, target)
			}
		}
	}
	return nil
}

// contactsSendCurrentConversationError refuses a text message to the current conversation's
// counterpart and says what to do instead.
func contactsSendCurrentConversationError(toolName, field, target string) error {
	return fmt.Errorf("%s blocked: %s %q matches current conversation counterpart; a text message to them would repeat your reply, so answer in this conversation instead, or pass path to send them a file", toolName, field, target)
}

func parseContactsSendChatID(params map[string]any) (string, error) {
	raw, exists := params["chat_id"]
	if !exists || raw == nil {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("chat_id must be a string")
	}
	return strings.TrimSpace(value), nil
}

func resolveSendPayload(params map[string]any, now time.Time) (string, string, error) {
	return buildSendPayload(params, now, false)
}

// buildSendPayload builds the message envelope. allowEmptyText is for a file, whose caption is
// optional.
func buildSendPayload(params map[string]any, now time.Time, allowEmptyText bool) (string, string, error) {
	contentType, _ := params["content_type"].(string)
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		contentType = contactsSendContentType
	}
	if !strings.HasPrefix(strings.ToLower(contentType), contactsSendContentType) {
		return "", "", fmt.Errorf("content_type must be application/json envelope")
	}

	sessionID, _ := params["session_id"].(string)
	sessionID = strings.TrimSpace(sessionID)
	if sessionID != "" {
		if err := validateUUIDv7SessionID(sessionID); err != nil {
			return "", "", fmt.Errorf("session_id must be uuid_v7")
		}
	}
	replyTo, _ := params["reply_to"].(string)
	replyTo = strings.TrimSpace(replyTo)

	if text, ok := params["text"].(string); ok || allowEmptyText {
		text = strings.TrimSpace(text)
		if text != "" || allowEmptyText {
			resolvedSessionID := sessionID
			if resolvedSessionID == "" {
				generatedSessionID, err := generateUUIDv7SessionID()
				if err != nil {
					return "", "", err
				}
				resolvedSessionID = generatedSessionID
			}
			envelope := map[string]any{
				"message_id": "msg_" + uuid.NewString(),
				"text":       text,
				"sent_at":    now.UTC().Format(time.RFC3339),
				"session_id": resolvedSessionID,
			}
			if replyTo != "" {
				envelope["reply_to"] = replyTo
			}
			raw, err := json.Marshal(envelope)
			if err != nil {
				return "", "", err
			}
			return contentType, base64.RawURLEncoding.EncodeToString(raw), nil
		}
	}

	if raw, ok := params["message_base64"].(string); ok {
		raw = strings.TrimSpace(raw)
		if raw != "" {
			payloadBytes, err := base64.RawURLEncoding.DecodeString(raw)
			if err != nil {
				return "", "", fmt.Errorf("message_base64 decode failed: %w", err)
			}
			var envelope map[string]any
			if err := json.Unmarshal(payloadBytes, &envelope); err != nil {
				return "", "", fmt.Errorf("message_base64 must be envelope json")
			}
			if _, ok := envelope["message_id"].(string); !ok {
				return "", "", fmt.Errorf("message envelope missing message_id")
			}
			if _, ok := envelope["text"].(string); !ok {
				return "", "", fmt.Errorf("message envelope missing text")
			}
			sentAt, ok := envelope["sent_at"].(string)
			if !ok || strings.TrimSpace(sentAt) == "" {
				return "", "", fmt.Errorf("message envelope missing sent_at")
			}
			if _, err := time.Parse(time.RFC3339, strings.TrimSpace(sentAt)); err != nil {
				return "", "", fmt.Errorf("message envelope sent_at must be RFC3339")
			}
			sessionRaw, _ := envelope["session_id"].(string)
			sessionRaw = strings.TrimSpace(sessionRaw)
			if sessionRaw == "" {
				sessionRaw = sessionID
			}
			if sessionRaw == "" {
				generatedSessionID, err := generateUUIDv7SessionID()
				if err != nil {
					return "", "", err
				}
				sessionRaw = generatedSessionID
			}
			if err := validateUUIDv7SessionID(sessionRaw); err != nil {
				return "", "", fmt.Errorf("message envelope session_id must be uuid_v7")
			}
			envelope["session_id"] = sessionRaw
			normalizedRaw, err := json.Marshal(envelope)
			if err != nil {
				return "", "", fmt.Errorf("marshal message envelope: %w", err)
			}
			return contentType, base64.RawURLEncoding.EncodeToString(normalizedRaw), nil
		}
	}
	return "", "", fmt.Errorf("text or message_base64 is required")
}

func validateUUIDv7SessionID(sessionID string) error {
	parsed, err := uuid.Parse(strings.TrimSpace(sessionID))
	if err != nil || parsed.Version() != uuid.Version(7) {
		return fmt.Errorf("session_id must be uuid_v7")
	}
	return nil
}

func generateUUIDv7SessionID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("generate session_id: %w", err)
	}
	return id.String(), nil
}
