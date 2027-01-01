package wecom

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// The host keeps authorization and delivery state; a transport only moves
// messages. A transport holds one subscribed connection at a time, names it
// with a fresh unguessable generation, reports its status through
// reportConnection, and uses three operations: accept for a private message,
// deliver to be handed what is due on the wire, and acknowledge for the
// platform's answer to something it wrote. The Go socket (session.go) is one
// such transport; Runtime.Run adapts its frames to these operations.

// Inbound is a private message as any transport reports it. It carries
// platform identity only: no owner flag, role or owner list. Whether the
// sender may be served is decided here from the durable binding, never by the
// transport.
type Inbound struct {
	Bot          string  // Robot the message was sent to.
	Organization *string // Sender's organization; nil when the platform sent none.
	Sender       string  // Platform user ID.
	MessageID    string  // Platform message ID, unique per robot.
	RequestID    string  // Callback request a passive reply must answer.
	Created      int64   // Platform send time in Unix seconds; 0 when it sent none.
	Type         string  // text, voice, image, mixed, file or video.
	Text         *string // Set for text only.
	Quoted       bool    // The message quotes another one.
}

// callback checks the record as strictly as the Go decoder checks a frame and
// returns the value the admission path reads.
func (in Inbound) callback(bot string) (callback, error) {
	if !identifier(bot) || in.Bot != bot || !identifier(in.Sender) || in.Sender == bot ||
		!identifier(in.MessageID) || !identifier(in.RequestID) || in.Created < 0 ||
		(in.Organization != nil && !identifier(*in.Organization)) {
		return callback{}, errFrame
	}
	c := callback{
		RequestID: in.RequestID, MessageID: in.MessageID, Bot: in.Bot,
		ChatType: "single", Type: in.Type, Created: in.Created,
	}
	c.From.User = in.Sender
	if in.Organization != nil {
		organization := *in.Organization
		c.From.Organization = &organization
	}
	switch in.Type {
	case "text":
		if in.Text == nil || strings.TrimSpace(*in.Text) == "" || !utf8.ValidString(*in.Text) || len(*in.Text) > 256*1024 {
			return callback{}, errFrame
		}
		c.Text = &struct {
			Content string `json:"content"`
		}{Content: *in.Text}
	case "voice", "image", "mixed", "file", "video":
		if in.Text != nil {
			return callback{}, errFrame
		}
	default:
		return callback{}, errFrame
	}
	if in.Quoted {
		c.Quote = json.RawMessage("{}")
	}
	return c, nil
}

// Outbound is one message the host hands to the transport's sink. Request
// identifies the write: the platform's acknowledgement must carry it back.
type Outbound struct {
	Command   string // respond (finished passive reply) or send (proactive Markdown).
	Request   string // respond: the inbound RequestID. send: a fresh ID.
	Stream    string // respond only: the stream to finish.
	Recipient string // send only: the bound owner's platform user ID.
	Content   string
}

func passiveReply(request, stream, content string) (Outbound, error) {
	if !identifier(request) || !identifier(stream) || content == "" || !utf8.ValidString(content) || len(content) > passiveLimit {
		return Outbound{}, errFrame
	}
	return Outbound{Command: respond, Request: request, Stream: stream, Content: content}, nil
}

type AckResult string

const (
	AckAccepted  AckResult = "accepted"
	AckRejected  AckResult = "rejected"
	AckUncertain AckResult = "uncertain" // The transport gave up waiting; the write may have arrived.
)

// Ack is the outcome of one outbound write on the connection that wrote it.
type Ack struct {
	Request string
	Command string // respond, send, or empty when the platform names none.
	Result  AckResult
}

// accept admits a private message from the live connection. The binding is
// resolved inside receive, in the same store transaction that reserves the
// receipt and records the work.
func (r *Runtime) accept(ctx context.Context, generation string, in Inbound) {
	c, err := in.callback(r.config.Bot)
	if err != nil {
		return
	}
	r.receive(ctx, generation, c)
}

// acknowledge settles an attempt made on the live connection. An answer from
// any other connection is dropped: its attempts are already uncertain and only
// the owner's explicit resend moves them.
func (r *Runtime) acknowledge(ctx context.Context, generation string, result Ack) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || r.status != connected || generation == "" || r.generation != generation {
		return
	}
	_ = r.store.acknowledge(ctx, generation, result, time.Now())
}
