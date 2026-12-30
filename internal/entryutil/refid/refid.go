package refid

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Protocol names allow lowercase letters/digits/underscore.
var protocolPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Parse parses a generic reference id in "protocol:id" form.
func Parse(raw string) (protocol string, id string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	idx := strings.IndexByte(raw, ':')
	if idx <= 0 || idx >= len(raw)-1 {
		return "", "", false
	}
	protocol = strings.ToLower(strings.TrimSpace(raw[:idx]))
	id = strings.TrimSpace(raw[idx+1:])
	if id == "" {
		return "", "", false
	}
	if !protocolPattern.MatchString(protocol) {
		return "", "", false
	}
	if strings.ContainsAny(id, " \t\r\n()") {
		return "", "", false
	}
	return protocol, id, true
}

// IsValid reports whether raw matches "protocol:id".
func IsValid(raw string) bool {
	_, _, ok := Parse(raw)
	return ok
}

// Normalize lowercases protocol and keeps id as-is.
func Normalize(raw string) (string, bool) {
	protocol, id, ok := Parse(raw)
	if !ok {
		return "", false
	}
	return protocol + ":" + id, true
}

// ParseTelegramChatIDHint parses "tg:<int64>" and the chat hint of a forum topic,
// "tg:<int64>/<message_thread_id>" (as the Telegram channel names a topic) or
// "tg:<int64>_<message_thread_id>" (as the bus keys one), and returns the chat's id.
// Empty input returns (0, false, nil).
func ParseTelegramChatIDHint(raw string) (int64, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, false, nil
	}
	if !strings.HasPrefix(strings.ToLower(value), "tg:") {
		return 0, true, fmt.Errorf("invalid chat_id: %s", strings.TrimSpace(raw))
	}
	chatText, threadText, hasThread := SplitTelegramChatThread(value[len("tg:"):])
	chatID, err := strconv.ParseInt(chatText, 10, 64)
	if err != nil || chatID == 0 {
		return 0, true, fmt.Errorf("invalid chat_id: %s", strings.TrimSpace(raw))
	}
	if hasThread {
		messageThreadID, threadErr := strconv.ParseInt(threadText, 10, 64)
		if threadErr != nil || messageThreadID <= 0 {
			return 0, true, fmt.Errorf("invalid chat_id: %s", strings.TrimSpace(raw))
		}
	}
	return chatID, true, nil
}

// SplitTelegramChatThread splits the id of a Telegram chat that may name a forum topic,
// "<chat>/<thread>" or "<chat>_<thread>", at the first of the two separators. hasThread is false
// for a chat id alone.
func SplitTelegramChatThread(id string) (chat, thread string, hasThread bool) {
	id = strings.TrimSpace(id)
	at := strings.IndexAny(id, "/_")
	if at < 0 {
		return id, "", false
	}
	return strings.TrimSpace(id[:at]), strings.TrimSpace(id[at+1:]), true
}

// ParseSlackChatIDHint parses "slack:<team_id>:<channel_id>" chat hints. A thread's chat,
// "slack:<team_id>:<channel_id>/<thread_ts>", gives its channel: ParseSlackChatID tells the thread.
// Empty input returns ("", "", false, nil).
func ParseSlackChatIDHint(raw string) (string, string, bool, error) {
	teamID, channelID, _, hasHint, err := ParseSlackChatID(raw)
	return teamID, channelID, hasHint, err
}

// ParseSlackChatID parses a Slack chat ID: "slack:<team_id>:<channel_id>" for a direct message or
// the top level of a channel, and "slack:<team_id>:<channel_id>/<thread_ts>" for a thread of one.
// threadTS is "" outside a thread. Empty input returns hasHint false and no error.
func ParseSlackChatID(raw string) (teamID, channelID, threadTS string, hasHint bool, err error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", "", "", false, nil
	}
	if !strings.HasPrefix(strings.ToLower(value), "slack:") {
		return "", "", "", false, nil
	}
	invalid := fmt.Errorf("invalid chat_id: %s", value)
	suffix := strings.TrimSpace(value[len("slack:"):])
	if chat, thread, inThread := strings.Cut(suffix, "/"); inThread {
		suffix, threadTS = strings.TrimSpace(chat), strings.TrimSpace(thread)
		if !isSlackTimestamp(threadTS) {
			return "", "", "", true, invalid
		}
	}
	parts := strings.Split(suffix, ":")
	if len(parts) != 2 {
		return "", "", "", true, invalid
	}
	teamID = strings.TrimSpace(parts[0])
	channelID = strings.TrimSpace(parts[1])
	if teamID == "" || channelID == "" {
		return "", "", "", true, invalid
	}
	return teamID, channelID, threadTS, true, nil
}

// isSlackTimestamp reports whether value is a message timestamp as Slack writes one
// ("1739500000.123456").
func isSlackTimestamp(value string) bool {
	seconds, fraction, ok := strings.Cut(value, ".")
	if !ok || seconds == "" || fraction == "" {
		return false
	}
	for _, r := range seconds + fraction {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ParseLineChatIDHint parses "line:<chat_id>" chat hints.
// Empty input returns ("", false, nil).
func ParseLineChatIDHint(raw string) (string, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", false, nil
	}
	if !strings.HasPrefix(strings.ToLower(value), "line:") {
		return "", false, nil
	}
	chatID := strings.TrimSpace(value[len("line:"):])
	if chatID == "" {
		return "", true, fmt.Errorf("invalid chat_id: %s", strings.TrimSpace(raw))
	}
	return chatID, true, nil
}

// ParseLarkChatIDHint parses "lark:<chat_id>" chat hints.
// Empty input returns ("", false, nil).
func ParseLarkChatIDHint(raw string) (string, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", false, nil
	}
	if !strings.HasPrefix(strings.ToLower(value), "lark:") {
		return "", false, nil
	}
	chatID := NormalizeLarkID(value[len("lark:"):])
	if chatID == "" {
		return "", true, fmt.Errorf("invalid chat_id: %s", strings.TrimSpace(raw))
	}
	return chatID, true, nil
}

// NormalizeLineID trims surrounding spaces.
func NormalizeLineID(raw string) string {
	return strings.TrimSpace(raw)
}

// NormalizeLarkID trims surrounding spaces.
func NormalizeLarkID(raw string) string {
	return strings.TrimSpace(raw)
}

// ParseLineChatContactID parses "line:<chat_id>" contact IDs.
func ParseLineChatContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "line:") {
		return "", false
	}
	chatID := NormalizeLineID(value[len("line:"):])
	if chatID == "" {
		return "", false
	}
	return chatID, true
}

// ParseLarkChatContactID parses "lark:<chat_id>" contact IDs.
func ParseLarkChatContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "lark:") {
		return "", false
	}
	chatID := NormalizeLarkID(value[len("lark:"):])
	if chatID == "" {
		return "", false
	}
	return chatID, true
}

// ParseLineUserContactID parses "line_user:<user_id>" contact IDs.
func ParseLineUserContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "line_user:") {
		return "", false
	}
	userID := NormalizeLineID(value[len("line_user:"):])
	if userID == "" {
		return "", false
	}
	return userID, true
}

// ParseLarkUserContactID parses "lark_user:<open_id>" contact IDs.
func ParseLarkUserContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "lark_user:") {
		return "", false
	}
	openID := NormalizeLarkID(value[len("lark_user:"):])
	if openID == "" {
		return "", false
	}
	return openID, true
}

// NormalizeMixinID returns the canonical UUID used by Mixin users and conversations.
func NormalizeMixinID(raw string) string {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil || id == uuid.Nil {
		return ""
	}
	return id.String()
}

// ParseMixinChatIDHint parses "mixin:<conversation_uuid>".
func ParseMixinChatIDHint(raw string) (string, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" || !strings.HasPrefix(strings.ToLower(value), "mixin:") {
		return "", false, nil
	}
	id := NormalizeMixinID(value[len("mixin:"):])
	if id == "" {
		return "", true, fmt.Errorf("invalid chat_id: %s", value)
	}
	return id, true, nil
}

// ParseMixinContactID parses "mixin:<user_uuid>".
func ParseMixinContactID(raw string) (string, bool) {
	id, hasHint, err := ParseMixinChatIDHint(raw)
	return id, hasHint && err == nil
}

// ParseMixinIdentityContactID parses "mixin:@<Mixin ID>": a person named by the number on their
// profile, which the running Mixin channel looks up.
func ParseMixinIdentityContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if len(value) <= len("mixin:@") || !strings.EqualFold(value[:len("mixin:@")], "mixin:@") {
		return "", false
	}
	number := value[len("mixin:@"):]
	if len(number) > 20 {
		return "", false
	}
	for _, c := range number {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return number, true
}

// NormalizeDiscordID returns a Discord snowflake ID in canonical decimal form, or "".
func NormalizeDiscordID(raw string) string {
	id, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

// ParseDiscordChatIDHint parses "discord:<channel_id>": a channel, thread or DM channel.
func ParseDiscordChatIDHint(raw string) (string, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" || !strings.HasPrefix(strings.ToLower(value), "discord:") {
		return "", false, nil
	}
	id := NormalizeDiscordID(value[len("discord:"):])
	if id == "" {
		return "", true, fmt.Errorf("invalid chat_id: %s", value)
	}
	return id, true, nil
}

// ParseDiscordUserContactID parses "discord_user:<user_id>" contact IDs.
func ParseDiscordUserContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "discord_user:") {
		return "", false
	}
	userID := NormalizeDiscordID(value[len("discord_user:"):])
	if userID == "" {
		return "", false
	}
	return userID, true
}

// LineIDLooksLikeUserID reports whether ID shape looks like a LINE user id.
func LineIDLooksLikeUserID(value string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(value)), "U")
}

// NormalizeWeChatID returns a WeChat iLink user or bot ID, or "" when it is empty or holds ":" or
// spaces (IDs are opaque, such as "o9cq...@im.wechat").
func NormalizeWeChatID(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" || strings.ContainsAny(value, ": \t\r\n") {
		return ""
	}
	return value
}

// ParseWeChatChatIDHint parses a "wechat:<user_id>" chat id into the user's id.
func ParseWeChatChatIDHint(raw string) (string, bool, error) {
	return parseChatIDHint(raw, "wechat:", NormalizeWeChatID)
}

// ParseWhatsAppChatIDHint parses a "whatsapp:<user_id>" chat id into the user's id.
func ParseWhatsAppChatIDHint(raw string) (string, bool, error) {
	return parseChatIDHint(raw, "whatsapp:", NormalizeWhatsAppID)
}

func parseChatIDHint(raw, prefix string, normalize func(string) string) (string, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" || !strings.HasPrefix(strings.ToLower(value), prefix) {
		return "", false, nil
	}
	id := normalize(value[len(prefix):])
	if id == "" {
		return "", true, fmt.Errorf("invalid chat_id: %s", value)
	}
	return id, true, nil
}

// ParseWeChatUserContactID parses "wechat_user:<id>" contact IDs.
func ParseWeChatUserContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "wechat_user:") {
		return "", false
	}
	id := NormalizeWeChatID(value[len("wechat_user:"):])
	return id, id != ""
}

// NormalizeWhatsAppID returns a WhatsApp user ID without its "user:" prefix (the API's ids are
// integers), or "".
func NormalizeWhatsAppID(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.TrimPrefix(value, "user:")
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

// ParseWhatsAppUserContactID parses "whatsapp_user:<id>" contact IDs.
func ParseWhatsAppUserContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "whatsapp_user:") {
		return "", false
	}
	id := NormalizeWhatsAppID(value[len("whatsapp_user:"):])
	return id, id != ""
}

// NormalizeBlueskyID returns a Bluesky DID in the form Morph's IDs use, without colons
// ("did:plc:abc" or "did.plc.abc" -> "did.plc.abc"), or "" when it is not a DID.
func NormalizeBlueskyID(raw string) string {
	value := strings.TrimSpace(raw)
	if strings.HasPrefix(value, "did:") {
		value = strings.Replace(value, ":", ".", 2)
	}
	if !strings.HasPrefix(value, "did.") || strings.Count(value, ".") < 2 || strings.ContainsAny(value, ": \t\r\n") {
		return ""
	}
	return value
}

// ParseBlueskyChatIDHint parses a "bluesky:<did>" chat id into the user's ID.
func ParseBlueskyChatIDHint(raw string) (string, bool, error) {
	return parseChatIDHint(raw, "bluesky:", NormalizeBlueskyID)
}

// ParseBlueskyUserContactID parses "bluesky_user:<did>" contact IDs.
func ParseBlueskyUserContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "bluesky_user:") {
		return "", false
	}
	id := NormalizeBlueskyID(value[len("bluesky_user:"):])
	return id, id != ""
}

// NormalizeXUserID returns an X user ID (an integer), or "".
func NormalizeXUserID(raw string) string {
	value := strings.TrimSpace(raw)
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

// ParseXChatIDHint parses an "x:<user_id>" chat id into the user's ID.
func ParseXChatIDHint(raw string) (string, bool, error) {
	return parseChatIDHint(raw, "x:", NormalizeXUserID)
}

// ParseXUserContactID parses "x_user:<id>" contact IDs.
func ParseXUserContactID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(value), "x_user:") {
		return "", false
	}
	id := NormalizeXUserID(value[len("x_user:"):])
	return id, id != ""
}
