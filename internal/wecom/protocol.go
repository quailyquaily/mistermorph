// Package wecom implements the private Intelligent Robot protocol.
package wecom

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	endpoint        = "wss://openws.work.weixin.qq.com"
	subscribe       = "aibot_subscribe"
	ping            = "ping"
	messageCallback = "aibot_msg_callback"
	eventCallback   = "aibot_event_callback"
	respond         = "aibot_respond_msg"
	send            = "aibot_send_msg"
	passiveLimit    = 20480
)

// DefaultProactiveLimit is the default WeCom Markdown byte limit for proactive delivery.
const DefaultProactiveLimit = passiveLimit

var errFrame = errors.New("invalid WeCom frame")

type frame struct {
	Command string `json:"cmd,omitempty"`
	Headers struct {
		RequestID string `json:"req_id"`
	} `json:"headers"`
	Body json.RawMessage `json:"body,omitempty"`
	Code *int            `json:"errcode,omitempty"`
}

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

// protectedKeys are the field names V1 reads, by their folded form.
var protectedKeys = func() map[string]string {
	names := make(map[string]string)
	for _, name := range []string{"cmd", "headers", "req_id", "body", "errcode", "msgid", "aibotid", "chattype", "chatid", "msgtype", "from", "userid", "corpid", "text", "content", "quote", "create_time", "event", "eventtype"} {
		names[foldKey(name)] = name
	}
	return names
}()

// foldKey maps a key onto the form under which encoding/json matches struct
// fields: every rune becomes the smallest member of its simple case-fold
// orbit. strings.ToLower is not enough; it keeps U+017F apart from "s".
func foldKey(name string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, name)
}

// Check duplicate keys even in provider fields that V1 does not inspect.
// Go's JSON decoder also matches struct fields case-insensitively, so two
// keys that fold together are one key, and a protected name has one spelling.
func checkValue(dec *json.Decoder, depth int) error {
	token, err := dec.Token()
	if err != nil || depth > 32 {
		return errFrame
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[string]bool)
		for dec.More() {
			key, err := dec.Token()
			name, ok := key.(string)
			folded := foldKey(name)
			if err != nil || !ok || keys[folded] {
				return errFrame
			}
			if canonical, protected := protectedKeys[folded]; protected && name != canonical {
				return errFrame
			}
			keys[folded] = true
			if err := checkValue(dec, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for dec.More() {
			if err := checkValue(dec, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = dec.Token()
	return err
}

func decodeFrame(raw []byte) (frame, error) {
	var f frame
	if len(raw) > 256*1024 || !utf8.Valid(raw) {
		return f, errFrame
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if checkValue(dec, 0) != nil {
		return f, errFrame
	}
	if _, err := dec.Token(); err != io.EOF {
		return f, errFrame
	}
	if json.Unmarshal(raw, &f) != nil || !identifier(f.Headers.RequestID) {
		return frame{}, errFrame
	}
	return f, nil
}

func identifier(value string) bool {
	return value != "" && len(value) <= 256 && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == utf8.RuneError
	}) < 0
}

func privateCallback(f frame, bot string) (callback, error) {
	var c callback
	if f.Command != messageCallback || f.Code != nil || json.Unmarshal(f.Body, &c) != nil ||
		c.Bot != bot || c.ChatType != "single" || c.ChatID != "" ||
		(c.From.Organization != nil && !identifier(*c.From.Organization)) ||
		!identifier(c.From.User) || c.From.User == bot || !identifier(c.MessageID) {
		return callback{}, errFrame
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(f.Body, &fields) != nil || bytes.Equal(fields["chatid"], []byte("null")) {
		return callback{}, errFrame
	}
	// Only an omitted or null time is undated. An explicit invalid time
	// must not silently acquire the meaning of an omitted field.
	if stamp := fields["create_time"]; stamp != nil && !bytes.Equal(stamp, []byte("null")) && c.Created <= 0 {
		return callback{}, errFrame
	}
	var sender map[string]json.RawMessage
	if json.Unmarshal(fields["from"], &sender) != nil || bytes.Equal(sender["corpid"], []byte("null")) {
		return callback{}, errFrame
	}
	switch c.Type {
	case "text":
		if c.Text == nil || strings.TrimSpace(c.Text.Content) == "" {
			return callback{}, errFrame
		}
	case "voice", "image", "mixed", "file", "video":
		if c.Text != nil {
			return callback{}, errFrame
		}
	default:
		return callback{}, errFrame
	}
	c.RequestID = f.Headers.RequestID
	return c, nil
}

func command(name, id string, body any) frame {
	f := frame{Command: name}
	f.Headers.RequestID = id
	if body != nil {
		f.Body, _ = json.Marshal(body)
	}
	return f
}

func finishedReply(request, stream, content string) (frame, error) {
	if !identifier(request) || !identifier(stream) || content == "" || !utf8.ValidString(content) || len(content) > passiveLimit {
		return frame{}, errFrame
	}
	return command(respond, request, map[string]any{
		"msgtype": "stream",
		"stream":  map[string]any{"id": stream, "finish": true, "content": content},
	}), nil
}

func ValidBotID(id string) bool { return identifier(id) }
