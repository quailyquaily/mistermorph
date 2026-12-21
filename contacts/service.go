package contacts

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
	"github.com/quailyquaily/mistermorph/internal/idempotency"
)

const (
	defaultFailureCooldown = 72 * time.Hour
	// outboxFinalWriteTimeout bounds the write that ends a send attempt after its caller has gone.
	outboxFinalWriteTimeout = 5 * time.Second
)

type Sender interface {
	Send(ctx context.Context, contact Contact, decision ShareDecision) (accepted bool, deduped bool, err error)
}

// PartialDeliveryError is a Send error after the file was delivered and only the text that follows
// it failed. The delivery counts as sent, so a retry never uploads the file again.
type PartialDeliveryError struct {
	Err error
}

func (e *PartialDeliveryError) Error() string {
	return "file sent, but the message text failed: " + e.Err.Error()
}

func (e *PartialDeliveryError) Unwrap() error { return e.Err }

// QueuedDeliveryError is a Send result for a message the transport holds for later delivery. It is
// not a failure: the transport keeps retrying it.
type QueuedDeliveryError struct {
	MessageID string
}

func (e *QueuedDeliveryError) Error() string {
	return "message queued for delivery: " + e.MessageID
}

type ServiceOptions struct {
	FailureCooldown time.Duration
	// AgentSendCooldown is the minimum interval between sends to the same Agent contact. Zero turns
	// it off.
	AgentSendCooldown time.Duration
}

type EnsureStore interface {
	Ensure(ctx context.Context) error
}

type ContactStore interface {
	GetContact(ctx context.Context, contactID string) (Contact, bool, error)
	PutContact(ctx context.Context, contact Contact) error
	ListContacts(ctx context.Context, status Status) ([]Contact, error)
}

type OutboxStore interface {
	GetBusOutboxRecord(ctx context.Context, channel string, idempotencyKey string) (BusOutboxRecord, bool, error)
	PutBusOutboxRecord(ctx context.Context, record BusOutboxRecord) error
}

type ServiceDeps struct {
	Ensure   EnsureStore
	Contacts ContactStore
	Outbox   OutboxStore
}

type Service struct {
	ensureStore       EnsureStore
	contactStore      ContactStore
	outboxStore       OutboxStore
	failureCooldown   time.Duration
	agentSendCooldown time.Duration
}

func NewService(store Store) *Service {
	return NewServiceWithOptions(store, ServiceOptions{})
}

func NewServiceWithOptions(store Store, opts ServiceOptions) *Service {
	return NewServiceWithDeps(ServiceDeps{
		Ensure:   store,
		Contacts: store,
		Outbox:   store,
	}, opts)
}

func NewServiceWithDeps(deps ServiceDeps, opts ServiceOptions) *Service {
	opts = normalizeServiceOptions(opts)
	return &Service{
		ensureStore:       deps.Ensure,
		contactStore:      deps.Contacts,
		outboxStore:       deps.Outbox,
		failureCooldown:   opts.FailureCooldown,
		agentSendCooldown: opts.AgentSendCooldown,
	}
}

func (s *Service) ready() bool {
	return s != nil &&
		s.ensureStore != nil &&
		s.contactStore != nil &&
		s.outboxStore != nil
}

func normalizeServiceOptions(opts ServiceOptions) ServiceOptions {
	if opts.FailureCooldown <= 0 {
		opts.FailureCooldown = defaultFailureCooldown
	}
	return opts
}

func (s *Service) UpsertContact(ctx context.Context, contact Contact, now time.Time) (Contact, error) {
	return s.upsertContact(ctx, contact, now, false)
}

// PairAgent creates or updates an Agent contact and grants the paired state.
// Ordinary contact observation uses UpsertContact and cannot grant or clear it.
func (s *Service) PairAgent(ctx context.Context, contact Contact, now time.Time) (Contact, error) {
	if s == nil || !s.ready() {
		return Contact{}, fmt.Errorf("nil contacts service")
	}
	contact.Kind = KindAgent
	contact.Paired = true
	now = normalizeNow(now)
	if contact.LastInteractionAt == nil {
		contact.LastInteractionAt = &now
	}
	existing, found, err := s.findPairContact(ctx, contact)
	if err != nil {
		return Contact{}, err
	}
	if found {
		contact.ContactID = existing.ContactID
		replaceNickname := normalizeContactChannel(contact.Channel) == ChannelTelegram && shouldReplaceTelegramNickname(
			existing.ContactNickname,
			existing.TGUsername,
			contact.TGUsername,
		)
		if strings.TrimSpace(existing.ContactNickname) != "" && !replaceNickname {
			contact.ContactNickname = existing.ContactNickname
		}
	}
	paired, err := s.upsertContact(ctx, contact, now, true)
	if err != nil {
		return Contact{}, err
	}
	// For the store a put is a new pairing only when the contact was not paired before. Pairing a
	// contact again is a person's request too, so it also makes a deactivated contact active.
	if activator, ok := s.contactStore.(contactActivator); ok {
		if _, err := activator.SetContactStatus(ctx, paired.ContactID, StatusActive); err != nil {
			return Contact{}, err
		}
	}
	return paired, nil
}

// contactActivator is a contact store that moves a contact between the active and inactive lists.
type contactActivator interface {
	SetContactStatus(ctx context.Context, contactID string, status Status) (bool, error)
}

func shouldReplaceTelegramNickname(currentNickname, existingUsername, observedUsername string) bool {
	currentNickname = strings.TrimSpace(currentNickname)
	currentUsername := normalizeTelegramUsername(currentNickname)
	existingUsername = normalizeTelegramUsername(existingUsername)
	observedUsername = normalizeTelegramUsername(observedUsername)
	return currentNickname == "" ||
		currentNickname == "Unnamed User" ||
		existingUsername != "" && strings.EqualFold(currentUsername, existingUsername) ||
		observedUsername != "" && strings.EqualFold(currentUsername, observedUsername)
}

func (s *Service) upsertContact(ctx context.Context, contact Contact, now time.Time, grantPaired bool) (Contact, error) {
	if s == nil || !s.ready() {
		return Contact{}, fmt.Errorf("nil contacts service")
	}
	now = normalizeNow(now)
	if !grantPaired {
		contact.Paired = false
	}
	if err := s.ensureStore.Ensure(ctx); err != nil {
		return Contact{}, err
	}

	// The store keeps the owner flag on every put; matching it here makes the returned contact say
	// what was stored.
	contact.Owner = false
	input := contact
	contact = normalizeContact(contact, now)
	if strings.TrimSpace(contact.ContactID) == "" {
		contact.ContactID = deriveContactID(contact)
	}
	if strings.TrimSpace(contact.ContactID) == "" {
		return Contact{}, fmt.Errorf("contact_id is required")
	}

	existing, ok, err := s.contactStore.GetContact(ctx, contact.ContactID)
	if err != nil {
		return Contact{}, err
	}
	if ok {
		contact.Owner = existing.Owner
		if grantPaired {
			contact.Paired = true
		} else {
			contact.Paired = existing.Paired
		}
		if input.Kind == "" {
			contact.Kind = existing.Kind
		}
		if strings.TrimSpace(input.Channel) == "" {
			contact.Channel = strings.TrimSpace(existing.Channel)
		}
		if strings.TrimSpace(contact.ContactNickname) == "" && strings.TrimSpace(existing.ContactNickname) != "" {
			contact.ContactNickname = strings.TrimSpace(existing.ContactNickname)
		}
		if strings.TrimSpace(contact.TGUsername) == "" && strings.TrimSpace(existing.TGUsername) != "" {
			contact.TGUsername = strings.TrimSpace(existing.TGUsername)
		}
		if contact.TGUserID == 0 && existing.TGUserID != 0 {
			contact.TGUserID = existing.TGUserID
		}
		if contact.TGPrivateChatID == 0 && existing.TGPrivateChatID != 0 {
			contact.TGPrivateChatID = existing.TGPrivateChatID
		}
		if len(contact.TGGroupChatIDs) == 0 && len(existing.TGGroupChatIDs) > 0 {
			contact.TGGroupChatIDs = append([]int64(nil), existing.TGGroupChatIDs...)
		}
		if strings.TrimSpace(contact.LineUserID) == "" && strings.TrimSpace(existing.LineUserID) != "" {
			contact.LineUserID = existing.LineUserID
		}
		if len(contact.LineChatIDs) == 0 && len(existing.LineChatIDs) > 0 {
			contact.LineChatIDs = append([]string(nil), existing.LineChatIDs...)
		}
		if strings.TrimSpace(contact.LarkOpenID) == "" && strings.TrimSpace(existing.LarkOpenID) != "" {
			contact.LarkOpenID = existing.LarkOpenID
		}
		if len(contact.LarkChatIDs) == 0 && len(existing.LarkChatIDs) > 0 {
			contact.LarkChatIDs = append([]string(nil), existing.LarkChatIDs...)
		}
		if contact.MixinUserID == "" && existing.MixinUserID != "" {
			contact.MixinUserID = existing.MixinUserID
		}
		if contact.MixinIdentityNumber == "" && existing.MixinIdentityNumber != "" {
			contact.MixinIdentityNumber = existing.MixinIdentityNumber
		}
		if len(contact.MixinChatIDs) == 0 && len(existing.MixinChatIDs) > 0 {
			contact.MixinChatIDs = append([]string(nil), existing.MixinChatIDs...)
		}
		if contact.DiscordUserID == "" && existing.DiscordUserID != "" {
			contact.DiscordUserID = existing.DiscordUserID
		}
		if contact.DiscordDMChannelID == "" && existing.DiscordDMChannelID != "" {
			contact.DiscordDMChannelID = existing.DiscordDMChannelID
		}
		if contact.WeChatUserID == "" && existing.WeChatUserID != "" {
			contact.WeChatUserID = existing.WeChatUserID
		}
		if contact.WhatsAppUserID == "" && existing.WhatsAppUserID != "" {
			contact.WhatsAppUserID = existing.WhatsAppUserID
		}
		if contact.BlueskyUserID == "" && existing.BlueskyUserID != "" {
			contact.BlueskyUserID = existing.BlueskyUserID
		}
		if contact.XUserID == "" && existing.XUserID != "" {
			contact.XUserID = existing.XUserID
		}
		if len(contact.DiscordChannelIDs) == 0 && len(existing.DiscordChannelIDs) > 0 {
			contact.DiscordChannelIDs = append([]string(nil), existing.DiscordChannelIDs...)
		}
		if strings.TrimSpace(contact.SlackTeamID) == "" && strings.TrimSpace(existing.SlackTeamID) != "" {
			contact.SlackTeamID = existing.SlackTeamID
		}
		if strings.TrimSpace(contact.SlackUserID) == "" && strings.TrimSpace(existing.SlackUserID) != "" {
			contact.SlackUserID = existing.SlackUserID
		}
		if strings.TrimSpace(contact.SlackDMChannelID) == "" && strings.TrimSpace(existing.SlackDMChannelID) != "" {
			contact.SlackDMChannelID = existing.SlackDMChannelID
		}
		if len(contact.SlackChannelIDs) == 0 && len(existing.SlackChannelIDs) > 0 {
			contact.SlackChannelIDs = append([]string(nil), existing.SlackChannelIDs...)
		}
		if contact.CooldownUntil == nil && existing.CooldownUntil != nil {
			ts := existing.CooldownUntil.UTC()
			contact.CooldownUntil = &ts
		}
		if contact.LastInteractionAt == nil && existing.LastInteractionAt != nil {
			ts := existing.LastInteractionAt.UTC()
			contact.LastInteractionAt = &ts
		}
	}

	contact = normalizeContact(contact, now)
	if strings.TrimSpace(contact.ContactID) == "" {
		contact.ContactID = deriveContactID(contact)
	}
	if strings.TrimSpace(contact.ContactID) == "" {
		return Contact{}, fmt.Errorf("contact_id is required")
	}
	if err := s.contactStore.PutContact(ctx, contact); err != nil {
		return Contact{}, err
	}
	return contact, nil
}

func (s *Service) findPairContact(ctx context.Context, candidate Contact) (Contact, bool, error) {
	if id := strings.TrimSpace(candidate.ContactID); id != "" {
		contact, ok, err := s.contactStore.GetContact(ctx, id)
		if err != nil || ok {
			return contact, ok, err
		}
	}
	records, err := s.pairCandidates(ctx, candidate)
	if err != nil {
		return Contact{}, false, err
	}
	matches := make([]Contact, 0, 1)
	for _, contact := range records {
		if pairContactIdentityMatches(contact, candidate) {
			matches = append(matches, contact)
		}
	}
	if len(matches) == 0 {
		return Contact{}, false, nil
	}
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	ids := make([]string, 0, len(matches))
	for _, contact := range matches {
		ids = append(ids, strings.TrimSpace(contact.ContactID))
	}
	sort.Strings(ids)
	return Contact{}, false, fmt.Errorf("Agent identity matches multiple contacts: %s", strings.Join(ids, ", "))
}

// HandleFinder is a contact store that finds contacts by a channel identifier with an index.
type HandleFinder interface {
	FindContactsByHandle(ctx context.Context, field, value string) ([]Contact, error)
}

// pairCandidates are the contacts that share an identifier with candidate: found by handle when
// the store can, every contact otherwise. pairContactIdentityMatches then decides.
func (s *Service) pairCandidates(ctx context.Context, candidate Contact) ([]Contact, error) {
	finder, ok := s.contactStore.(HandleFinder)
	if !ok {
		return s.contactStore.ListContacts(ctx, "")
	}
	candidate = normalizeContact(candidate, time.Now().UTC())
	probes := []struct{ field, value string }{
		{"tg_username", normalizeTelegramUsername(candidate.TGUsername)},
		{"slack_user_id", strings.TrimSpace(candidate.SlackUserID)},
		{"line_user_id", refid.NormalizeLineID(candidate.LineUserID)},
		{"lark_open_id", refid.NormalizeLarkID(candidate.LarkOpenID)},
		{"mixin_user_id", refid.NormalizeMixinID(candidate.MixinUserID)},
		{"discord_user_id", refid.NormalizeDiscordID(candidate.DiscordUserID)},
		{"wechat_user_id", refid.NormalizeWeChatID(candidate.WeChatUserID)},
		{"whatsapp_user_id", refid.NormalizeWhatsAppID(candidate.WhatsAppUserID)},
		{"bluesky_user_id", refid.NormalizeBlueskyID(candidate.BlueskyUserID)},
		{"x_user_id", refid.NormalizeXUserID(candidate.XUserID)},
	}
	if candidate.TGUserID > 0 {
		probes = append(probes, struct{ field, value string }{"tg_user_id", strconv.FormatInt(candidate.TGUserID, 10)})
	}
	if candidate.TGPrivateChatID > 0 {
		probes = append(probes, struct{ field, value string }{"tg_private_chat_id", strconv.FormatInt(candidate.TGPrivateChatID, 10)})
	}
	seen := map[string]bool{}
	var out []Contact
	for _, probe := range probes {
		if probe.value == "" {
			continue
		}
		found, err := finder.FindContactsByHandle(ctx, probe.field, probe.value)
		if err != nil {
			return nil, err
		}
		for _, contact := range found {
			if !seen[contact.ContactID] {
				seen[contact.ContactID] = true
				out = append(out, contact)
			}
		}
	}
	return out, nil
}

func pairContactIdentityMatches(a, b Contact) bool {
	if a.TGUserID > 0 && a.TGUserID == b.TGUserID {
		return true
	}
	if a.TGPrivateChatID > 0 && a.TGPrivateChatID == b.TGPrivateChatID {
		return true
	}
	if aUsername, bUsername := normalizeTelegramUsername(a.TGUsername), normalizeTelegramUsername(b.TGUsername); aUsername != "" && strings.EqualFold(aUsername, bUsername) {
		return true
	}
	if aTeam, bTeam := strings.TrimSpace(a.SlackTeamID), strings.TrimSpace(b.SlackTeamID); aTeam != "" && strings.EqualFold(aTeam, bTeam) {
		if aUser, bUser := strings.TrimSpace(a.SlackUserID), strings.TrimSpace(b.SlackUserID); aUser != "" && strings.EqualFold(aUser, bUser) {
			return true
		}
	}
	if aUser, bUser := refid.NormalizeLineID(a.LineUserID), refid.NormalizeLineID(b.LineUserID); aUser != "" && aUser == bUser {
		return true
	}
	if aOpenID, bOpenID := refid.NormalizeLarkID(a.LarkOpenID), refid.NormalizeLarkID(b.LarkOpenID); aOpenID != "" && aOpenID == bOpenID {
		return true
	}
	if aUserID, bUserID := refid.NormalizeMixinID(a.MixinUserID), refid.NormalizeMixinID(b.MixinUserID); aUserID != "" && aUserID == bUserID {
		return true
	}
	if aUserID, bUserID := refid.NormalizeDiscordID(a.DiscordUserID), refid.NormalizeDiscordID(b.DiscordUserID); aUserID != "" && aUserID == bUserID {
		return true
	}
	if aID, bID := refid.NormalizeWeChatID(a.WeChatUserID), refid.NormalizeWeChatID(b.WeChatUserID); aID != "" && aID == bID {
		return true
	}
	if aID, bID := refid.NormalizeWhatsAppID(a.WhatsAppUserID), refid.NormalizeWhatsAppID(b.WhatsAppUserID); aID != "" && aID == bID {
		return true
	}
	if aID, bID := refid.NormalizeBlueskyID(a.BlueskyUserID), refid.NormalizeBlueskyID(b.BlueskyUserID); aID != "" && aID == bID {
		return true
	}
	if aID, bID := refid.NormalizeXUserID(a.XUserID), refid.NormalizeXUserID(b.XUserID); aID != "" && aID == bID {
		return true
	}
	return false
}

func (s *Service) ListContacts(ctx context.Context, status Status) ([]Contact, error) {
	if s == nil || !s.ready() {
		return nil, fmt.Errorf("nil contacts service")
	}
	return s.contactStore.ListContacts(ctx, status)
}

func (s *Service) GetContact(ctx context.Context, contactID string) (Contact, bool, error) {
	if s == nil || !s.ready() {
		return Contact{}, false, fmt.Errorf("nil contacts service")
	}
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return Contact{}, false, fmt.Errorf("contact_id is required")
	}
	return s.contactStore.GetContact(ctx, contactID)
}

func (s *Service) ResolveSendContact(ctx context.Context, contactID string) (Contact, error) {
	if s == nil || !s.ready() {
		return Contact{}, fmt.Errorf("nil contacts service")
	}
	if err := s.ensureStore.Ensure(ctx); err != nil {
		return Contact{}, err
	}
	contact, ok, err := s.resolveSendContact(ctx, contactID)
	if err != nil {
		return Contact{}, err
	}
	if !ok {
		return Contact{}, contactNotFoundError(contactID)
	}
	return contact, nil
}

func (s *Service) SendDecision(ctx context.Context, now time.Time, decision ShareDecision, sender Sender) (ShareOutcome, error) {
	if s == nil || !s.ready() {
		return ShareOutcome{}, fmt.Errorf("nil contacts service")
	}
	if sender == nil {
		return ShareOutcome{}, fmt.Errorf("sender is required")
	}
	now = normalizeNow(now)
	if err := s.ensureStore.Ensure(ctx); err != nil {
		return ShareOutcome{}, err
	}

	decision.ContactID = strings.TrimSpace(decision.ContactID)
	if decision.ContactID == "" {
		return ShareOutcome{}, fmt.Errorf("contact_id is required")
	}
	contact, ok, err := s.resolveSendContact(ctx, decision.ContactID)
	if err != nil {
		return ShareOutcome{}, err
	}
	if !ok {
		return ShareOutcome{}, contactNotFoundError(decision.ContactID)
	}
	decision.ContentType = strings.TrimSpace(decision.ContentType)
	if decision.ContentType == "" {
		decision.ContentType = "application/json"
	}
	decision.PayloadBase64 = strings.TrimSpace(decision.PayloadBase64)
	if decision.PayloadBase64 == "" {
		return ShareOutcome{}, fmt.Errorf("payload_base64 is required")
	}
	if _, err := base64.RawURLEncoding.DecodeString(decision.PayloadBase64); err != nil {
		return ShareOutcome{}, fmt.Errorf("payload_base64 decode failed: %w", err)
	}
	decision.ItemID = strings.TrimSpace(decision.ItemID)
	if decision.ItemID == "" {
		decision.ItemID = "manual_" + uuid.NewString()
	}
	decision.IdempotencyKey = strings.TrimSpace(decision.IdempotencyKey)
	if decision.IdempotencyKey == "" {
		decision.IdempotencyKey = idempotency.ManualContactKey(contact.ContactID)
	}
	recipientContacts, err := s.resolveDecisionRecipientContacts(ctx, contact, decision.RecipientContactIDs)
	if err != nil {
		return ShareOutcome{}, err
	}

	outcome, attempted, err := s.sendWithBusOutbox(ctx, now, contact, decision, sender)
	if err != nil {
		return ShareOutcome{}, err
	}
	if attempted {
		if err := s.applySendOutcomeToContacts(ctx, now, recipientContacts, outcome); err != nil {
			return ShareOutcome{}, err
		}
	}
	return outcome, nil
}

func (s *Service) resolveDecisionRecipientContacts(ctx context.Context, primary Contact, recipientContactIDs []string) ([]Contact, error) {
	out := make([]Contact, 0, 1+len(recipientContactIDs))
	seen := map[string]bool{}
	add := func(contact Contact) {
		contactID := strings.TrimSpace(contact.ContactID)
		if contactID == "" {
			return
		}
		key := strings.ToLower(contactID)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, contact)
	}
	add(primary)
	for _, raw := range recipientContactIDs {
		contactID := strings.TrimSpace(raw)
		if contactID == "" {
			continue
		}
		contact, ok, err := s.resolveSendContact(ctx, contactID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, contactNotFoundError(contactID)
		}
		add(contact)
	}
	return out, nil
}

// ContactUpdater is a contact store that changes a stored contact in one transaction.
type ContactUpdater interface {
	UpdateContact(ctx context.Context, contactID string, update func(*Contact)) (bool, error)
}

// applySendOutcomeToContacts records the send on its recipients: the last interaction and the
// cooldown. recipientContacts were read before the send, and the send can take seconds, so the
// outcome is applied to each contact as stored now, and nothing else of it changes.
func (s *Service) applySendOutcomeToContacts(ctx context.Context, now time.Time, recipientContacts []Contact, outcome ShareOutcome) error {
	failed := outcome.Error != "" && !outcome.Partial
	apply := func(contact *Contact) {
		if contact.Kind == KindAgent {
			// An Agent contact cools down after each send it received, so two agents cannot keep
			// messaging each other. A failed send does not cool it down.
			if failed {
				return
			}
			ts := now
			contact.LastInteractionAt = &ts
			contact.CooldownUntil = nil
			if s.agentSendCooldown > 0 {
				until := now.Add(s.agentSendCooldown)
				contact.CooldownUntil = &until
			}
		} else if failed {
			cooldown := now.Add(s.failureCooldown)
			contact.CooldownUntil = &cooldown
		} else {
			ts := now
			contact.LastInteractionAt = &ts
			contact.CooldownUntil = nil
		}
	}
	updater, transactional := s.contactStore.(ContactUpdater)
	for _, contact := range recipientContacts {
		if contact.Synthetic {
			continue
		}
		if transactional {
			// A contact deleted during the send is not created again.
			if _, err := updater.UpdateContact(ctx, contact.ContactID, apply); err != nil {
				return err
			}
			continue
		}
		if contact.Kind == KindAgent && failed {
			continue
		}
		apply(&contact)
		if err := s.contactStore.PutContact(ctx, contact); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) resolveSendContact(ctx context.Context, contactID string) (Contact, bool, error) {
	if s == nil || s.contactStore == nil {
		return Contact{}, false, fmt.Errorf("contact store is required")
	}
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return Contact{}, false, fmt.Errorf("contact_id is required")
	}
	item, ok, err := s.contactStore.GetContact(ctx, contactID)
	if err != nil || ok {
		return item, ok, err
	}
	if contact, syntheticOK, syntheticErr := syntheticChatContact(contactID); syntheticErr != nil {
		return Contact{}, false, syntheticErr
	} else if syntheticOK {
		return contact, true, nil
	}
	username := extractTelegramUsernameRef(contactID)
	if username == "" {
		return Contact{}, false, nil
	}
	var records []Contact
	if finder, ok := s.contactStore.(HandleFinder); ok {
		records, err = finder.FindContactsByHandle(ctx, "tg_username", username)
	} else {
		records, err = s.contactStore.ListContacts(ctx, "")
	}
	if err != nil {
		return Contact{}, false, err
	}
	matches := make([]Contact, 0, 1)
	for _, candidate := range records {
		if !strings.EqualFold(telegramUsernameOfContact(candidate), username) {
			continue
		}
		matches = append(matches, candidate)
	}
	switch len(matches) {
	case 0:
		return Contact{}, false, nil
	case 1:
		return matches[0], true, nil
	default:
		ids := make([]string, 0, len(matches))
		for _, candidate := range matches {
			ids = append(ids, strings.TrimSpace(candidate.ContactID))
		}
		sort.Strings(ids)
		return Contact{}, false, fmt.Errorf("telegram username %q matches multiple contacts: %s", username, strings.Join(ids, ", "))
	}
}

func contactNotFoundError(contactID string) error {
	contactID = strings.TrimSpace(contactID)
	if protocol, id, ok := refid.Parse(contactID); ok {
		switch protocol {
		case "tg", "slack", "line", "line_user", "lark", "lark_user", "mixin", "discord", "discord_user", "wechat", "wechat_user", "whatsapp", "whatsapp_user", "bluesky", "bluesky_user", "x", "x_user":
			return fmt.Errorf("contact not found: %s", contactID)
		default:
			if _, ok := LookupPluginChannelByProtocol(protocol); ok {
				return fmt.Errorf("contact not found: %s", contactID)
			}
			return fmt.Errorf("hint: protocol '%q' is not mapped. Try to find other ways to send to '%s' in protocol/tool '%s'.", protocol, id, protocol)
		}
	}
	return fmt.Errorf("contact not found: %s", contactID)
}

func syntheticChatContact(contactID string) (Contact, bool, error) {
	value := strings.TrimSpace(contactID)
	if value == "" {
		return Contact{}, false, nil
	}
	if strings.HasPrefix(strings.ToLower(value), "tg:@") {
		return Contact{}, false, nil
	}
	if strings.HasPrefix(strings.ToLower(value), "tg:") {
		chatID, _, err := refid.ParseTelegramChatIDHint(value)
		if err != nil {
			return Contact{}, false, err
		}
		contact := Contact{
			ContactID: value,
			Synthetic: true,
			Kind:      KindHuman,
			Channel:   ChannelTelegram,
		}
		if chatID > 0 {
			contact.TGPrivateChatID = chatID
		} else {
			contact.TGGroupChatIDs = []int64{chatID}
		}
		return contact, true, nil
	}
	if teamID, channelID, ok, err := refid.ParseSlackChatIDHint(value); err != nil {
		return Contact{}, false, err
	} else if ok {
		return Contact{
			ContactID:       value,
			Synthetic:       true,
			Kind:            KindHuman,
			Channel:         ChannelSlack,
			SlackTeamID:     teamID,
			SlackChannelIDs: []string{channelID},
		}, true, nil
	}
	if chatID, ok, err := refid.ParseLineChatIDHint(value); err != nil {
		return Contact{}, false, err
	} else if ok {
		return Contact{
			ContactID:   value,
			Synthetic:   true,
			Kind:        KindHuman,
			Channel:     ChannelLine,
			LineChatIDs: []string{chatID},
		}, true, nil
	}
	if chatID, ok, err := refid.ParseLarkChatIDHint(value); err != nil {
		return Contact{}, false, err
	} else if ok {
		return Contact{
			ContactID:   value,
			Synthetic:   true,
			Kind:        KindHuman,
			Channel:     ChannelLark,
			LarkChatIDs: []string{chatID},
		}, true, nil
	}
	if chatID, ok, err := refid.ParseMixinChatIDHint(value); err != nil {
		return Contact{}, false, err
	} else if ok {
		return Contact{ContactID: value, Synthetic: true, Kind: KindHuman, Channel: ChannelMixin, MixinChatIDs: []string{chatID}}, true, nil
	}
	if chatID, ok, err := refid.ParseDiscordChatIDHint(value); err != nil {
		return Contact{}, false, err
	} else if ok {
		return Contact{ContactID: value, Synthetic: true, Kind: KindHuman, Channel: ChannelDiscord, DiscordChannelIDs: []string{chatID}}, true, nil
	}
	if protocol, id, ok := refid.Parse(value); ok && strings.TrimSpace(id) != "" {
		if ch, registered := LookupPluginChannelByProtocol(protocol); registered {
			return Contact{ContactID: protocol + ":" + strings.TrimSpace(id), Synthetic: true, Kind: KindHuman, Channel: ch}, true, nil
		}
	}
	return Contact{}, false, nil
}

func extractTelegramUsernameRef(contactID string) string {
	contactID = strings.TrimSpace(contactID)
	if !strings.HasPrefix(strings.ToLower(contactID), "tg:@") {
		return ""
	}
	return normalizeTelegramUsername(contactID[len("tg:@"):])
}

func telegramUsernameOfContact(contact Contact) string {
	if username := normalizeTelegramUsername(contact.TGUsername); username != "" {
		return username
	}
	contactID := strings.TrimSpace(contact.ContactID)
	if strings.HasPrefix(strings.ToLower(contactID), "tg:@") {
		return normalizeTelegramUsername(contactID[len("tg:@"):])
	}
	return ""
}

func ResolveDecisionChannel(contact Contact, decision ShareDecision) (string, error) {
	if channel, hasHint, err := resolveChannelFromChatIDHint(decision.ChatID); hasHint || err != nil {
		return channel, err
	}
	if channel := contactReferenceChannel(decision.ContactID); channel != "" {
		available := false
		switch channel {
		case ChannelTelegram:
			available = hasTelegramTarget(contact)
		case ChannelSlack:
			available = hasSlackTarget(contact)
		case ChannelLine:
			available = hasLineTarget(contact)
		case ChannelLark:
			available = hasLarkTarget(contact)
		case ChannelMixin:
			available = hasMixinTarget(contact)
		case ChannelDiscord:
			available = hasDiscordTarget(contact)
		case ChannelWeChat:
			available = refid.NormalizeWeChatID(contact.WeChatUserID) != ""
		case ChannelWhatsApp:
			available = refid.NormalizeWhatsAppID(contact.WhatsAppUserID) != ""
		case ChannelBluesky:
			available = refid.NormalizeBlueskyID(contact.BlueskyUserID) != ""
		case ChannelX:
			available = refid.NormalizeXUserID(contact.XUserID) != ""
		case ChannelAgentLink:
			_, available = AgentLinkInstanceID(contact.ContactID)
		default:
			if IsPluginChannel(channel) {
				available = HasPluginChannelTarget(channel, contact)
			}
		}
		if !available {
			return "", fmt.Errorf("explicit %s target is unavailable for contact_id=%s", channel, decision.ContactID)
		}
		return channel, nil
	}
	switch normalizeContactChannel(contact.Channel) {
	case ChannelSlack:
		if hasSlackTarget(contact) {
			return ChannelSlack, nil
		}
	case ChannelTelegram:
		if hasTelegramTarget(contact) {
			return ChannelTelegram, nil
		}
	case ChannelLine:
		if hasLineTarget(contact) {
			return ChannelLine, nil
		}
	case ChannelLark:
		if hasLarkTarget(contact) {
			return ChannelLark, nil
		}
	case ChannelMixin:
		if hasMixinTarget(contact) {
			return ChannelMixin, nil
		}
	case ChannelDiscord:
		if hasDiscordTarget(contact) {
			return ChannelDiscord, nil
		}
	case ChannelWeChat:
		if refid.NormalizeWeChatID(contact.WeChatUserID) != "" {
			return ChannelWeChat, nil
		}
	case ChannelWhatsApp:
		if refid.NormalizeWhatsAppID(contact.WhatsAppUserID) != "" {
			return ChannelWhatsApp, nil
		}
	case ChannelBluesky:
		if refid.NormalizeBlueskyID(contact.BlueskyUserID) != "" {
			return ChannelBluesky, nil
		}
	case ChannelX:
		if refid.NormalizeXUserID(contact.XUserID) != "" {
			return ChannelX, nil
		}
	default:
		if ch := normalizeContactChannel(contact.Channel); ch != "" && IsPluginChannel(ch) && HasPluginChannelTarget(ch, contact) {
			return ch, nil
		}
	}
	if hasSlackTarget(contact) {
		return ChannelSlack, nil
	}
	if hasTelegramTarget(contact) {
		return ChannelTelegram, nil
	}
	if hasLineTarget(contact) {
		return ChannelLine, nil
	}
	if hasLarkTarget(contact) {
		return ChannelLark, nil
	}
	if hasMixinTarget(contact) {
		return ChannelMixin, nil
	}
	if hasDiscordTarget(contact) {
		return ChannelDiscord, nil
	}
	if refid.NormalizeWhatsAppID(contact.WhatsAppUserID) != "" {
		return ChannelWhatsApp, nil
	}
	if refid.NormalizeWeChatID(contact.WeChatUserID) != "" {
		return ChannelWeChat, nil
	}
	if refid.NormalizeBlueskyID(contact.BlueskyUserID) != "" {
		return ChannelBluesky, nil
	}
	if refid.NormalizeXUserID(contact.XUserID) != "" {
		return ChannelX, nil
	}
	if _, ok := AgentLinkInstanceID(contact.ContactID); ok {
		return ChannelAgentLink, nil
	}
	if ch := contactReferenceChannel(contact.ContactID); ch != "" && IsPluginChannel(ch) {
		return ch, nil
	}
	return "", fmt.Errorf("unable to resolve delivery channel for contact_id=%s", contact.ContactID)
}

func contactReferenceChannel(contactID string) string {
	protocol, _, ok := refid.Parse(strings.TrimSpace(contactID))
	if !ok {
		return ""
	}
	switch protocol {
	case "tg":
		return ChannelTelegram
	case "slack":
		return ChannelSlack
	case "line", "line_user":
		return ChannelLine
	case "lark", "lark_user":
		return ChannelLark
	case "mixin":
		return ChannelMixin
	case "discord", "discord_user":
		return ChannelDiscord
	case "wechat", "wechat_user":
		return ChannelWeChat
	case "whatsapp", "whatsapp_user":
		return ChannelWhatsApp
	case "bluesky", "bluesky_user":
		return ChannelBluesky
	case "x", "x_user":
		return ChannelX
	case agentLinkProtocol:
		return ChannelAgentLink
	default:
		if ch, ok := LookupPluginChannelByProtocol(protocol); ok {
			return ch
		}
		return ""
	}
}

func (s *Service) sendWithBusOutbox(ctx context.Context, now time.Time, contact Contact, decision ShareDecision, sender Sender) (ShareOutcome, bool, error) {
	if s == nil || s.outboxStore == nil {
		return ShareOutcome{}, false, fmt.Errorf("outbox store is required")
	}
	channel, err := ResolveDecisionChannel(contact, decision)
	if err != nil {
		return ShareOutcome{}, false, err
	}
	if _, keyErr := busOutboxRecordKey(channel, decision.IdempotencyKey); keyErr != nil {
		return ShareOutcome{}, false, keyErr
	}

	outcome := ShareOutcome{
		ContactID:      contact.ContactID,
		PeerID:         decision.PeerID,
		ItemID:         decision.ItemID,
		IdempotencyKey: decision.IdempotencyKey,
		SentAt:         now,
	}

	existing, exists, err := s.outboxStore.GetBusOutboxRecord(ctx, channel, decision.IdempotencyKey)
	if err != nil {
		return ShareOutcome{}, false, err
	}
	if exists {
		if existing.Status == BusDeliveryStatusSent {
			outcome.Accepted = existing.Accepted
			outcome.Deduped = true
			if existing.SentAt != nil {
				outcome.SentAt = existing.SentAt.UTC()
			}
			return outcome, false, nil
		}
	}

	baseRecord := BusOutboxRecord{
		Channel:        channel,
		IdempotencyKey: decision.IdempotencyKey,
		ContactID:      contact.ContactID,
		PeerID:         decision.PeerID,
		ItemID:         decision.ItemID,
		ContentType:    decision.ContentType,
		PayloadBase64:  decision.PayloadBase64,
		File:           decision.File,
	}
	var current *BusOutboxRecord
	if exists {
		current = &existing
	}
	pendingRecord, err := NextOutboxRecord(current, baseRecord, OutboxTransition{
		Type: OutboxTransitionStartAttempt,
	}, now)
	if err != nil {
		return ShareOutcome{}, false, err
	}
	if err := s.outboxStore.PutBusOutboxRecord(ctx, pendingRecord); err != nil {
		return ShareOutcome{}, false, err
	}

	accepted, deduped, sendErr := sender.Send(ctx, contact, decision)
	var partial *PartialDeliveryError
	if errors.As(sendErr, &partial) {
		outcome.Partial = true
		outcome.Error = sendErr.Error()
		accepted, sendErr = true, nil
	}
	var queued *QueuedDeliveryError
	if errors.As(sendErr, &queued) {
		outcome.Queued = true
		accepted, sendErr = true, nil
	}
	if sendErr != nil {
		outcome.Error = sendErr.Error()
		failedRecord, err := NextOutboxRecord(&pendingRecord, baseRecord, OutboxTransition{
			Type:      OutboxTransitionMarkFailed,
			ErrorText: outcome.Error,
		}, now)
		if err != nil {
			return ShareOutcome{}, false, err
		}
		if err := s.putFinalOutboxRecord(ctx, failedRecord); err != nil {
			return ShareOutcome{}, false, err
		}
		return outcome, true, nil
	}

	outcome.Accepted = accepted
	outcome.Deduped = deduped
	sentRecord, err := NextOutboxRecord(&pendingRecord, baseRecord, OutboxTransition{
		Type:     OutboxTransitionMarkSent,
		Accepted: accepted,
		Deduped:  deduped,
	}, now)
	if err != nil {
		return ShareOutcome{}, false, err
	}
	if err := s.putFinalOutboxRecord(ctx, sentRecord); err != nil {
		return ShareOutcome{}, false, err
	}
	return outcome, true, nil
}

// putFinalOutboxRecord writes the sent or failed record that ends an attempt. The attempt is over
// whether or not its caller still waits, so the write does not stop with the caller's context:
// a record must not stay pending after its send returned.
func (s *Service) putFinalOutboxRecord(ctx context.Context, record BusOutboxRecord) error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outboxFinalWriteTimeout)
	defer cancel()
	return s.outboxStore.PutBusOutboxRecord(writeCtx, record)
}

func hasTelegramTarget(contact Contact) bool {
	if normalizeTelegramUsername(contact.TGUsername) != "" {
		return true
	}
	if contact.TGPrivateChatID != 0 {
		return true
	}
	if len(contact.TGGroupChatIDs) > 0 {
		return true
	}
	v := strings.TrimSpace(strings.ToLower(contact.ContactID))
	if strings.HasPrefix(v, "tg:@") {
		return true
	}
	if strings.HasPrefix(v, "tg:") && !strings.HasPrefix(v, "tg:@") {
		_, err := strconv.ParseInt(strings.TrimSpace(contact.ContactID[len("tg:"):]), 10, 64)
		return err == nil
	}
	return false
}

func hasSlackTarget(contact Contact) bool {
	if strings.TrimSpace(contact.SlackDMChannelID) != "" {
		return true
	}
	for _, raw := range contact.SlackChannelIDs {
		if strings.TrimSpace(raw) != "" {
			return true
		}
	}
	if _, userOrChannelID, ok := parseSlackContactID(contact.ContactID); ok {
		idUpper := strings.ToUpper(userOrChannelID)
		return strings.HasPrefix(idUpper, "C") || strings.HasPrefix(idUpper, "G") || strings.HasPrefix(idUpper, "D")
	}
	return false
}

func hasLineTarget(contact Contact) bool {
	if strings.TrimSpace(contact.LineUserID) != "" {
		return true
	}
	for _, raw := range contact.LineChatIDs {
		if refid.NormalizeLineID(raw) != "" {
			return true
		}
	}
	if userID, ok := refid.ParseLineUserContactID(contact.ContactID); ok && userID != "" {
		return true
	}
	chatID, ok := refid.ParseLineChatContactID(contact.ContactID)
	return ok && chatID != ""
}

func hasLarkTarget(contact Contact) bool {
	if refid.NormalizeLarkID(contact.LarkOpenID) != "" {
		return true
	}
	for _, raw := range contact.LarkChatIDs {
		if refid.NormalizeLarkID(raw) != "" {
			return true
		}
	}
	if openID, ok := refid.ParseLarkUserContactID(contact.ContactID); ok && openID != "" {
		return true
	}
	chatID, ok := refid.ParseLarkChatContactID(contact.ContactID)
	return ok && chatID != ""
}

func hasDiscordTarget(contact Contact) bool {
	if refid.NormalizeDiscordID(contact.DiscordUserID) != "" || refid.NormalizeDiscordID(contact.DiscordDMChannelID) != "" {
		return true
	}
	for _, raw := range contact.DiscordChannelIDs {
		if refid.NormalizeDiscordID(raw) != "" {
			return true
		}
	}
	if _, ok := refid.ParseDiscordUserContactID(contact.ContactID); ok {
		return true
	}
	_, ok, err := refid.ParseDiscordChatIDHint(contact.ContactID)
	return ok && err == nil
}

func hasMixinTarget(contact Contact) bool {
	if refid.NormalizeMixinID(contact.MixinUserID) != "" {
		return true
	}
	for _, raw := range contact.MixinChatIDs {
		if refid.NormalizeMixinID(raw) != "" {
			return true
		}
	}
	_, ok := refid.ParseMixinContactID(contact.ContactID)
	return ok
}

func deriveContactID(contact Contact) string {
	if v := strings.TrimSpace(contact.ContactID); v != "" {
		return v
	}
	if contact.TGUserID > 0 {
		return "tg:" + strconv.FormatInt(contact.TGUserID, 10)
	}
	if contact.TGPrivateChatID > 0 {
		return "tg:" + strconv.FormatInt(contact.TGPrivateChatID, 10)
	}
	if v := normalizeTelegramUsername(contact.TGUsername); v != "" {
		return "tg:@" + v
	}
	if teamID, userID := strings.TrimSpace(contact.SlackTeamID), strings.TrimSpace(contact.SlackUserID); teamID != "" && userID != "" {
		return "slack:" + teamID + ":" + userID
	}
	if teamID, dmChannelID := strings.TrimSpace(contact.SlackTeamID), strings.TrimSpace(contact.SlackDMChannelID); teamID != "" && dmChannelID != "" {
		return "slack:" + teamID + ":" + dmChannelID
	}
	if strings.EqualFold(strings.TrimSpace(contact.Channel), ChannelSlack) {
		teamID := strings.TrimSpace(contact.SlackTeamID)
		if teamID != "" {
			for _, raw := range contact.SlackChannelIDs {
				channelID := strings.TrimSpace(raw)
				if channelID != "" {
					return "slack:" + teamID + ":" + channelID
				}
			}
		}
	}
	if userID := refid.NormalizeLineID(contact.LineUserID); userID != "" {
		return "line_user:" + userID
	}
	for _, raw := range normalizeStringSlice(contact.LineChatIDs) {
		chatID := refid.NormalizeLineID(raw)
		if chatID != "" {
			return "line:" + chatID
		}
	}
	if strings.EqualFold(strings.TrimSpace(contact.Channel), ChannelLine) {
		for _, raw := range normalizeStringSlice(contact.LineChatIDs) {
			chatID := refid.NormalizeLineID(raw)
			if chatID != "" {
				return "line:" + chatID
			}
		}
	}
	if openID := refid.NormalizeLarkID(contact.LarkOpenID); openID != "" {
		return "lark_user:" + openID
	}
	if userID := refid.NormalizeMixinID(contact.MixinUserID); userID != "" {
		return "mixin:" + userID
	}
	for _, raw := range contact.MixinChatIDs {
		if chatID := refid.NormalizeMixinID(raw); chatID != "" {
			return "mixin:" + chatID
		}
	}
	if userID := refid.NormalizeDiscordID(contact.DiscordUserID); userID != "" {
		return "discord_user:" + userID
	}
	for _, raw := range contact.DiscordChannelIDs {
		if channelID := refid.NormalizeDiscordID(raw); channelID != "" {
			return "discord:" + channelID
		}
	}
	for _, raw := range normalizeStringSlice(contact.LarkChatIDs) {
		chatID := refid.NormalizeLarkID(raw)
		if chatID != "" {
			return "lark:" + chatID
		}
	}
	if strings.EqualFold(strings.TrimSpace(contact.Channel), ChannelLark) {
		for _, raw := range normalizeStringSlice(contact.LarkChatIDs) {
			chatID := refid.NormalizeLarkID(raw)
			if chatID != "" {
				return "lark:" + chatID
			}
		}
	}
	if contact.Channel == ChannelTelegram {
		ids := append([]int64(nil), contact.TGGroupChatIDs...)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			if id != 0 {
				return "tg:" + strconv.FormatInt(id, 10)
			}
		}
	}
	return ""
}

func normalizeNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now().UTC()
	}
	return now.UTC()
}

func resolveChannelFromChatIDHint(chatID string) (string, bool, error) {
	value := strings.TrimSpace(chatID)
	if value == "" {
		return "", false, nil
	}
	if protocol, _, ok := refid.Parse(value); ok {
		switch protocol {
		case "slack":
			_, _, _, err := refid.ParseSlackChatIDHint(value)
			return ChannelSlack, true, err
		case "line":
			_, _, err := refid.ParseLineChatIDHint(value)
			return ChannelLine, true, err
		case "lark":
			_, _, err := refid.ParseLarkChatIDHint(value)
			return ChannelLark, true, err
		case "mixin":
			_, _, err := refid.ParseMixinChatIDHint(value)
			return ChannelMixin, true, err
		case "discord":
			_, _, err := refid.ParseDiscordChatIDHint(value)
			return ChannelDiscord, true, err
		case "wechat":
			_, _, err := refid.ParseWeChatChatIDHint(value)
			return ChannelWeChat, true, err
		case "whatsapp":
			_, _, err := refid.ParseWhatsAppChatIDHint(value)
			return ChannelWhatsApp, true, err
		case "bluesky":
			_, _, err := refid.ParseBlueskyChatIDHint(value)
			return ChannelBluesky, true, err
		case "x":
			_, _, err := refid.ParseXChatIDHint(value)
			return ChannelX, true, err
		case agentLinkProtocol:
			if _, ok := AgentLinkInstanceID(value); !ok {
				return ChannelAgentLink, true, fmt.Errorf("invalid agent link chat_id %q", value)
			}
			return ChannelAgentLink, true, nil
		case "tg":
			_, _, err := refid.ParseTelegramChatIDHint(value)
			return ChannelTelegram, true, err
		default:
			if ch, registered := LookupPluginChannelByProtocol(protocol); registered {
				_, id, _ := refid.Parse(value)
				if strings.TrimSpace(id) == "" {
					return "", true, fmt.Errorf("invalid chat_id: %s", value)
				}
				return ch, true, nil
			}
			return "", true, fmt.Errorf("invalid chat_id: %s", value)
		}
	}
	return "", true, fmt.Errorf("invalid chat_id: %s", value)
}
