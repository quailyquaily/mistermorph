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

// inbound is a private message as any transport reports it. It carries
// platform identity only: no owner flag, role or owner list. Whether the
// sender may be served is decided here from the durable binding, never by the
// transport.
type inbound struct {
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

func inboundFrom(c callback) inbound {
	in := inbound{
		Bot: c.Bot, Organization: c.From.Organization, Sender: c.From.User,
		MessageID: c.MessageID, RequestID: c.RequestID, Created: c.Created,
		Type: c.Type, Quoted: len(c.Quote) != 0,
	}
	if c.Text != nil {
		text := c.Text.Content
		in.Text = &text
	}
	return in
}

// callback checks the record as strictly as the Go decoder checks a frame and
// returns the value the admission path reads.
func (in inbound) callback(bot string) (callback, error) {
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

// outbound is one message the host hands to the transport's sink. Request
// identifies the write: the platform's acknowledgement must carry it back.
type outbound struct {
	Command   string // respond (finished passive reply) or send (proactive Markdown).
	Request   string // respond: the inbound RequestID. send: a fresh ID.
	Stream    string // respond only: the stream to finish.
	Recipient string // send only: the bound owner's platform user ID.
	Content   string
}

func passiveReply(request, stream, content string) (outbound, error) {
	if !identifier(request) || !identifier(stream) || content == "" || !utf8.ValidString(content) || len(content) > passiveLimit {
		return outbound{}, errFrame
	}
	return outbound{Command: respond, Request: request, Stream: stream, Content: content}, nil
}

func (o outbound) frame() frame {
	if o.Command == send {
		return command(send, o.Request, map[string]any{
			"chatid":   o.Recipient,
			"msgtype":  "markdown",
			"markdown": map[string]string{"content": o.Content},
		})
	}
	return command(respond, o.Request, map[string]any{
		"msgtype": "stream",
		"stream":  map[string]any{"id": o.Stream, "finish": true, "content": o.Content},
	})
}

type ackResult string

const (
	ackAccepted  ackResult = "accepted"
	ackRejected  ackResult = "rejected"
	ackUncertain ackResult = "uncertain" // The transport gave up waiting; the write may have arrived.
)

// ack is the outcome of one outbound write on the connection that wrote it.
type ack struct {
	Request string
	Command string // respond, send, or empty when the platform names none.
	Result  ackResult
}

func ackFrom(f frame) (ack, error) {
	if f.Code == nil {
		return ack{}, errFrame
	}
	result := ack{Request: f.Headers.RequestID, Command: f.Command, Result: ackRejected}
	if *f.Code == 0 {
		result.Result = ackAccepted
	}
	return result, nil
}

// accept admits a private message from the live connection. The binding is
// resolved inside receive, in the same store transaction that reserves the
// receipt and records the work.
func (r *Runtime) accept(ctx context.Context, generation string, in inbound) {
	c, err := in.callback(r.config.Bot)
	if err != nil {
		return
	}
	r.receive(ctx, generation, c)
}

// tick is the Go socket's sink: the same deliveries, encoded as frames.
func (r *Runtime) tick(ctx context.Context, generation string, write func(frame) error) {
	r.deliver(ctx, generation, frameSink(write))
}

func frameSink(write func(frame) error) func(outbound) error {
	return func(o outbound) error { return write(o.frame()) }
}

// acknowledge settles an attempt made on the live connection. An answer from
// any other connection is dropped: its attempts are already uncertain and only
// the owner's explicit resend moves them.
func (r *Runtime) acknowledge(ctx context.Context, generation string, result ack) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || r.status != connected || generation == "" || r.generation != generation {
		return
	}
	_ = r.store.acknowledge(ctx, generation, result, time.Now())
}
