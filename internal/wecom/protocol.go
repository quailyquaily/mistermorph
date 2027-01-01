// Package wecom is the host of the private WeCom Intelligent Robot channel:
// the owner binding, authorization, tasks, approvals, reminders and the
// outbox. The socket protocol is the built-in channel-wecom plugin's
// (internal/plugins/builtin/channel-wecom); a Transport connects the two.
package wecom

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	respond      = "aibot_respond_msg"
	send         = "aibot_send_msg"
	passiveLimit = 20480
)

// DefaultProactiveLimit is the default WeCom Markdown byte limit for proactive delivery.
const DefaultProactiveLimit = passiveLimit

var errFrame = errors.New("invalid WeCom frame")

// callback is a private message as the admission path reads it. A transport
// hands over an Inbound; Inbound.callback checks it and makes this value.
type callback struct {
	RequestID string `json:"-"`
	MessageID string `json:"msgid"`
	Bot       string `json:"aibotid"`
	ChatType  string `json:"chattype"`
	ChatID    string `json:"chatid"`
	Type      string `json:"msgtype"`
	From      struct {
		User         string  `json:"userid"`
		Organization *string `json:"corpid"`
	} `json:"from"`
	Text *struct {
		Content string `json:"content"`
	} `json:"text"`
	Quote   json.RawMessage `json:"quote"`
	Created int64           `json:"create_time"`
}

func identifier(value string) bool {
	return value != "" && len(value) <= 256 && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == utf8.RuneError
	}) < 0
}

func ValidBotID(id string) bool { return identifier(id) }
