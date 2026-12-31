package contacts

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
)

// InboundSender is who sent an inbound message, as the channel reports it.
type InboundSender struct {
	Channel string
	// UserID is the platform's user ID: a number for Telegram, an open ID for Lark.
	UserID string
	// Username is the Telegram username, or the sender's username on a plugin channel, without "@".
	Username string
	// TeamID is the Slack workspace.
	TeamID string
	// ChatID and ChatType ("dm" or "group") are the chat the message came in, as a plugin channel
	// names it. ObservePluginChannelSender records a Telegram sender's chats from them; a lookup
	// does not read them.
	ChatID   string
	ChatType string
}

// SenderContactIDs are the contact IDs the inbound observer stores a sender under, primary first.
// They follow the observer's rules (bus_observe.go), so a lookup finds the contact it recorded.
func SenderContactIDs(sender InboundSender) []string {
	userID := strings.TrimSpace(sender.UserID)
	switch strings.ToLower(strings.TrimSpace(sender.Channel)) {
	case ChannelTelegram:
		numericID, _ := strconv.ParseInt(userID, 10, 64)
		var ids []string
		if id := telegramContactIDFromUser(sender.Username, numericID); id != "" {
			ids = append(ids, id)
		}
		if numericID > 0 && normalizeTelegramUsername(sender.Username) != "" {
			ids = append(ids, "tg:"+strconv.FormatInt(numericID, 10))
		}
		return ids
	case ChannelSlack:
		return nonEmptyIDs(slackContactIDFromUser(sender.TeamID, userID))
	case ChannelLine:
		return nonEmptyIDs(lineContactIDFromUser(userID))
	case ChannelLark:
		return nonEmptyIDs(larkContactIDFromUser(userID))
	case ChannelMixin:
		return prefixedID("mixin:", refid.NormalizeMixinID(userID))
	case ChannelWeChat:
		return prefixedID("wechat_user:", refid.NormalizeWeChatID(userID))
	case ChannelWhatsApp:
		return prefixedID("whatsapp_user:", refid.NormalizeWhatsAppID(userID))
	default:
		return PluginChannelSenderContactIDs(sender.Channel, userID, sender.Username)
	}
}

// LookupSender finds the stored contact of a sender. A Telegram contact that records a user ID
// matches only a sender with that ID, so a username that changed hands does not reach the old
// contact. The same holds for a plugin channel's "<protocol>:@<username>" contact once it records
// its user's ID (PluginUserID).
func (s *Service) LookupSender(ctx context.Context, sender InboundSender) (Contact, bool, error) {
	if s == nil || !s.ready() {
		return Contact{}, false, nil
	}
	for _, id := range SenderContactIDs(sender) {
		contact, ok, err := s.GetContact(ctx, id)
		if err != nil {
			return Contact{}, false, err
		}
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(sender.Channel), ChannelTelegram) && contact.TGUserID != 0 {
			numericID, _ := strconv.ParseInt(strings.TrimSpace(sender.UserID), 10, 64)
			if numericID != contact.TGUserID {
				continue
			}
		}
		if isUsernameContactID(id) && contact.PluginUserID != "" && contact.PluginUserID != strings.TrimSpace(sender.UserID) {
			continue
		}
		return contact, true, nil
	}
	return Contact{}, false, nil
}

func isUsernameContactID(contactID string) bool {
	_, id, ok := strings.Cut(contactID, ":")
	return ok && strings.HasPrefix(id, "@")
}

// observePluginChannelSenderMu makes ObservePluginChannelSender's read and write of a contact one
// step in this process.
var observePluginChannelSenderMu sync.Mutex

// ObservePluginChannelSender records who sent a message on a plugin channel, so that the agent can
// write to them later, and returns the contact.
//
// The sender is recorded as "<user protocol>:<userID>". One exception: a contact a person wrote
// beforehand as "<user protocol>:@<username>" is this sender when no contact has the sender's ID
// yet and the username contact names no other user. It is then given the sender's ID
// (PluginUserID) and stays as it was written: its kind, its nickname and whether it is the owner
// are not replaced by what the channel reports.
func (s *Service) ObservePluginChannelSender(ctx context.Context, sender InboundSender, kind Kind, nickname string, now time.Time) (Contact, error) {
	if s == nil || !s.ready() {
		return Contact{}, fmt.Errorf("nil contacts service")
	}
	// The stored contact is read, added to and written back. Two messages of one sender, in two
	// chats at once, would otherwise each write the chats it read, and one chat would be lost.
	observePluginChannelSenderMu.Lock()
	defer observePluginChannelSenderMu.Unlock()
	userID := strings.TrimSpace(sender.UserID)
	if strings.EqualFold(strings.TrimSpace(sender.Channel), ChannelSlack) {
		teamID := strings.TrimSpace(sender.TeamID)
		if teamID == "" {
			if parsedTeam, parsedUser, ok := strings.Cut(userID, ":"); ok {
				teamID, userID = strings.TrimSpace(parsedTeam), strings.TrimSpace(parsedUser)
			}
		}
		contactID := slackContactIDFromUser(teamID, userID)
		if contactID == "" {
			return Contact{}, fmt.Errorf("slack sender requires team_id and user_id")
		}
		now = normalizeNow(now)
		seen := now
		if strings.TrimSpace(nickname) == "" {
			nickname = userID
		}
		return s.UpsertContact(ctx, Contact{
			ContactID:         contactID,
			Kind:              kind,
			Channel:           ChannelSlack,
			ContactNickname:   nickname,
			SlackTeamID:       teamID,
			SlackUserID:       userID,
			LastInteractionAt: &seen,
		}, now)
	}
	if strings.EqualFold(strings.TrimSpace(sender.Channel), ChannelMixin) {
		return s.observeMixinSender(ctx, sender, kind, nickname, now)
	}
	ids := PluginChannelSenderContactIDs(sender.Channel, userID, "")
	if len(ids) == 0 {
		return Contact{}, fmt.Errorf("%q is not a plugin channel sender", sender.Channel)
	}
	now = normalizeNow(now)
	seen := now
	byID, hasID, err := s.GetContact(ctx, ids[0])
	if err != nil {
		return Contact{}, err
	}
	if alias := PluginChannelUsernameContactID(sender.Channel, sender.Username); alias != "" && !hasID {
		written, ok, err := s.GetContact(ctx, alias)
		if err != nil {
			return Contact{}, err
		}
		if ok && (written.PluginUserID == "" || written.PluginUserID == userID) && !namesOtherTelegramUser(written, userID) {
			// Kind and nickname are left empty: the stored ones stay.
			observed := Contact{
				ContactID:         alias,
				Channel:           sender.Channel,
				PluginUserID:      userID,
				LastInteractionAt: &seen,
			}
			observeTelegramSender(&observed, written, sender)
			return s.UpsertContact(ctx, observed, now)
		}
	}
	if strings.TrimSpace(nickname) == "" {
		nickname = userID
	}
	observed := Contact{
		ContactID:         ids[0],
		Kind:              kind,
		Channel:           sender.Channel,
		ContactNickname:   nickname,
		LastInteractionAt: &seen,
	}
	observeTelegramSender(&observed, byID, sender)
	observeLineSender(&observed, byID, sender)
	return s.UpsertContact(ctx, observed, now)
}

// observeLineSender puts on observed what a LINE message tells of its sender beside the ID: the
// user ID a message to them is pushed to, and the chats (their own, groups and rooms) they were
// met in, which a send with a chat_id may name. existing is the stored contact, if there is one.
// The contact of a sender on another channel is left as it is.
func observeLineSender(observed *Contact, existing Contact, sender InboundSender) {
	if !strings.EqualFold(strings.TrimSpace(sender.Channel), ChannelLine) {
		return
	}
	if userID := refid.NormalizeLineID(sender.UserID); userID != "" {
		observed.LineUserID = userID
	}
	chatID := strings.TrimSpace(sender.ChatID)
	if prefix, rest, ok := strings.Cut(chatID, ":"); ok && (strings.EqualFold(prefix, "line") || strings.EqualFold(prefix, "line_user")) {
		chatID = strings.TrimSpace(rest)
	}
	if chatID = refid.NormalizeLineID(chatID); chatID != "" {
		observed.LineChatIDs = mergeLineChatIDs(existing.LineChatIDs, chatID)
	}
}

// observeMixinSender records the sender of a Mixin message as the Go runtime did: under
// "mixin:<user UUID>", with the Mixin ID (the number on a profile, which the channel gives as the
// username) and the conversation the message came in.
func (s *Service) observeMixinSender(ctx context.Context, sender InboundSender, kind Kind, nickname string, now time.Time) (Contact, error) {
	userID := refid.NormalizeMixinID(sender.UserID)
	if userID == "" {
		return Contact{}, fmt.Errorf("mixin sender requires a user UUID")
	}
	now = normalizeNow(now)
	seen := now
	identityNumber := strings.TrimPrefix(strings.TrimSpace(sender.Username), "@")
	if strings.TrimSpace(nickname) == "" || strings.TrimSpace(nickname) == strings.TrimSpace(sender.UserID) {
		nickname = userID
		if identityNumber != "" {
			nickname = "@" + identityNumber
		}
	}
	observed := Contact{
		ContactID:           "mixin:" + userID,
		Kind:                kind,
		Channel:             ChannelMixin,
		ContactNickname:     nickname,
		MixinUserID:         userID,
		MixinIdentityNumber: identityNumber,
		LastInteractionAt:   &seen,
	}
	if conversationID := refid.NormalizeMixinID(sender.ChatID); conversationID != "" {
		existing, _, err := s.GetContact(ctx, observed.ContactID)
		if err != nil {
			return Contact{}, err
		}
		observed.MixinChatIDs = mergeMixinChatIDs(existing.MixinChatIDs, conversationID)
	}
	return s.UpsertContact(ctx, observed, now)
}

// observeTelegramSender puts on observed what a Telegram message tells of its sender beside the
// ID: the username, by which "tg:@<username>" finds the contact, the private chat a message to
// them goes to, and the groups they were met in. existing is the stored contact, if there is one.
// The contact of a sender on another channel is left as it is.
func observeTelegramSender(observed *Contact, existing Contact, sender InboundSender) {
	if !strings.EqualFold(strings.TrimSpace(sender.Channel), ChannelTelegram) {
		return
	}
	if username := normalizeTelegramUsername(sender.Username); username != "" {
		observed.TGUsername = username
	}
	if userID, err := strconv.ParseInt(strings.TrimSpace(sender.UserID), 10, 64); err == nil && userID > 0 {
		observed.TGUserID = userID
	}
	// A forum topic is "<chat>/<thread>": the chat is what the contact records.
	chatText, _, _ := refid.SplitTelegramChatThread(sender.ChatID)
	chatID, err := strconv.ParseInt(chatText, 10, 64)
	if err != nil || chatID == 0 {
		return
	}
	switch strings.ToLower(strings.TrimSpace(sender.ChatType)) {
	case "group":
		observed.TGGroupChatIDs = mergeObservedTGGroupChatIDs(existing.TGGroupChatIDs, chatID)
	case "dm":
		if existing.TGPrivateChatID == 0 {
			observed.TGPrivateChatID = chatID
		}
	}
}

func nonEmptyIDs(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}

func prefixedID(prefix, id string) []string {
	if id == "" {
		return nil
	}
	return []string{prefix + id}
}

// namesOtherTelegramUser reports whether a contact written before Telegram was a plugin channel
// records the ID of a user other than userID: its username has changed hands since.
func namesOtherTelegramUser(contact Contact, userID string) bool {
	return contact.TGUserID != 0 && strconv.FormatInt(contact.TGUserID, 10) != strings.TrimSpace(userID)
}
