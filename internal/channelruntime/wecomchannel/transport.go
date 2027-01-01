// Package wecomchannel runs the built-in channel-wecom plugin as the transport of the WeCom host
// (internal/wecom). The plugin keeps the Intelligent Robot socket; the host keeps the owner
// binding, the authorization and every delivery. This package is the wire between the two and
// decides nothing: what the plugin reports goes to the host's accept and acknowledge, and what
// the host has due is written by the plugin once.
//
// The plugin is not run by the generic plugin channel runtime (internal/channelruntime/
// pluginchannel refuses it), and its module is never given a way to hand a message to the agent:
// the bridge sets no deliver callback, and reads no owner flag, role or owner list from it.
package wecomchannel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pluginjs"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/internal/wecom"
)

const (
	// PluginName is the built-in plugin that holds the WeCom socket.
	PluginName = "channel-wecom"
	// ChannelID is the channel it declares.
	ChannelID = "wecom"

	deliverEvery = 200 * time.Millisecond
	// The module answers a write within the platform's 5 second budget; a call that takes
	// longer has an outcome nobody can tell.
	writeBudget = 6 * time.Second
)

// LoadPlugin loads the built-in channel-wecom plugin of the state folder. It fails when the
// plugin is switched off or when one somebody installed stands under its name: the socket then
// stays closed.
func LoadPlugin(stateDir string) (*plugins.Plugin, error) {
	p, err := plugins.NewStore(stateDir).LoadBuiltin(PluginName)
	if err != nil {
		return nil, err
	}
	if !IsBuiltin(p) {
		return nil, fmt.Errorf("plugin %q does not provide the WeCom channel", PluginName)
	}
	return p, nil
}

// IsBuiltin reports whether p is the built-in plugin that holds the WeCom socket.
func IsBuiltin(p *plugins.Plugin) bool {
	return p != nil && p.Builtin && p.Name == PluginName && p.Channel != nil && p.Channel.ID == ChannelID && p.Channel.HostManaged
}

// testDial, when set, is how every transport dials: see DialForTest.
var testDial func(ctx context.Context, network, addr string) (net.Conn, error)

// DialForTest makes every WeCom transport of this process dial through dial for the rest of a
// test, so that a test of another package can show where the built-in plugin connects without
// anything leaving the machine.
func DialForTest(t testing.TB, dial func(ctx context.Context, network, addr string) (net.Conn, error)) {
	t.Helper()
	prev := testDial
	testDial = dial
	t.Cleanup(func() { testDial = prev })
}

// Options start a Transport.
type Options struct {
	Plugin      *plugins.Plugin
	Bot, Secret string
	Logger      *slog.Logger
}

// Transport is the plugin as a wecom.Transport. One Transport serves one Run.
type Transport struct {
	plugin      *plugins.Plugin
	bot, secret string
	logger      *slog.Logger
	reconnect   chan struct{}

	// For tests: another entry module of the plugin, and the socket dialer.
	entry  string
	dialer *websocket.Dialer

	mu         sync.Mutex
	generation string // The subscribed connection; "" when there is none.
}

// New makes the transport of the built-in plugin. The credentials are the host's: the plugin
// has no settings of its own.
func New(opts Options) (*Transport, error) {
	if !IsBuiltin(opts.Plugin) {
		return nil, errors.New("the WeCom transport is the built-in channel-wecom plugin only")
	}
	return newTransport(opts), nil
}

func newTransport(opts Options) *Transport {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	t := &Transport{
		plugin: opts.Plugin, bot: opts.Bot, secret: opts.Secret,
		logger:    logger.With("channel", ChannelID, "plugin", PluginName),
		reconnect: make(chan struct{}, 1),
	}
	if testDial != nil {
		t.dialer = &websocket.Dialer{NetDialContext: testDial}
	}
	return t
}

// Reconnect lets the module dial again after credentials_rejected or displaced.
func (t *Transport) Reconnect() {
	select {
	case t.reconnect <- struct{}{}:
	default:
	}
}

// What the module's pull gives.
type event struct {
	Kind       string  `json:"kind"`
	Status     string  `json:"status"`
	Generation string  `json:"generation"`
	Record     *record `json:"record"`
	RequestID  string  `json:"requestId"`
	Command    string  `json:"command"`
	Result     string  `json:"result"`
}

// record is a private message as the module normalizes it. It names who wrote; it has no field
// that says whether that is the owner, and none is read.
type record struct {
	RequestID    string   `json:"requestId"`
	MessageID    string   `json:"messageId"`
	BotID        string   `json:"botId"`
	Organization *string  `json:"organization"`
	SenderID     string   `json:"senderId"`
	ChatType     string   `json:"chatType"`
	Type         string   `json:"type"`
	Text         *string  `json:"text"`
	Quoted       bool     `json:"quoted"`
	CreatedAt    *float64 `json:"createdAt"` // Milliseconds; nil when the platform sent no time.
}

// inbound is the record as the host takes it, or false for one the host must not see: a chat
// that is not private, or a time that is given and is not one. A time that is wrong must not
// come to mean that none was given, which the host reads as "undated".
func (m *record) inbound() (wecom.Inbound, bool) {
	if m == nil || m.ChatType != "single" {
		return wecom.Inbound{}, false
	}
	in := wecom.Inbound{
		Bot: m.BotID, Organization: m.Organization, Sender: m.SenderID,
		MessageID: m.MessageID, RequestID: m.RequestID,
		Type: m.Type, Text: m.Text, Quoted: m.Quoted,
	}
	if m.CreatedAt != nil {
		seconds := *m.CreatedAt / 1000
		if !(seconds >= 1) || seconds > float64(1<<53) || seconds != math.Trunc(seconds) {
			return wecom.Inbound{}, false
		}
		in.Created = int64(seconds)
	}
	return in, true
}

type writeRequest struct {
	Generation string `json:"generation"`
	Command    string `json:"command"`
	RequestID  string `json:"requestId"`
	StreamID   string `json:"streamId,omitempty"`
	Recipient  string `json:"recipient,omitempty"`
	Content    string `json:"content"`
}

type writeResult struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

var errEnded = errors.New("the WeCom transport ended")

// Run starts the plugin's module and serves the host until ctx ends. The module's host, and
// with it the socket, is closed before Run returns.
func (t *Transport) Run(ctx context.Context, host wecom.Link) error {
	if t == nil || t.plugin == nil || host == nil {
		return errors.New("no WeCom transport")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	js, err := pluginjs.Start(ctx, pluginjs.Options{
		Plugin:        t.plugin,
		Entry:         t.entry,
		RequiredHook:  "run",
		Config:        map[string]any{"bot_id": t.bot, "bot_secret": t.secret},
		RedactSecrets: []string{t.secret},
		Logger:        t.logger,
		WSDialer:      t.dialer,
		// No OnDeliver: the module has no path to the agent but the host's accept.
	})
	if err != nil {
		t.logger.Warn("wecom_transport_start_failed", "error", err.Error())
		return err
	}
	var workers sync.WaitGroup
	defer func() {
		// Close first: it ends every call of the module and closes the socket.
		stop()
		js.Close()
		workers.Wait()
		t.setGeneration("")
	}()
	for _, name := range []string{"pull", "write", "reconnect"} {
		if !js.HasHook(ctx, name) {
			return fmt.Errorf("plugin %q exports no %s", PluginName, name)
		}
	}

	ended := make(chan error, 3)
	workers.Add(3)
	go func() {
		defer workers.Done()
		err := js.CallHook(ctx, "run", nil, nil)
		if err == nil {
			err = errEnded
		}
		ended <- err
	}()
	go func() {
		defer workers.Done()
		ended <- t.pull(ctx, js, host)
	}()
	go func() {
		defer workers.Done()
		t.serve(ctx, js, host)
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-ended:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t.logger.Warn("wecom_transport_ended", "error", js.Redact(err.Error()))
		return errEnded
	}
}

func (t *Transport) setGeneration(generation string) {
	t.mu.Lock()
	t.generation = generation
	t.mu.Unlock()
}

func (t *Transport) currentGeneration() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// pull hands the host what the module reports, in the module's order.
func (t *Transport) pull(ctx context.Context, js *pluginjs.Host, host wecom.Link) error {
	for {
		var events []event
		if err := js.CallHook(ctx, "pull", nil, &events); err != nil {
			return err
		}
		for _, ev := range events {
			switch ev.Kind {
			case "status":
				if ev.Status == wecom.StatusConnected && ev.Generation != "" {
					// The host hears of the connection before anything is delivered on it.
					host.Status(wecom.StatusConnected)
					t.setGeneration(ev.Generation)
					continue
				}
				t.setGeneration("")
				if ev.Status == wecom.StatusConnected {
					// Connected without a connection to name is not connected.
					host.Status(wecom.StatusReconnecting)
					continue
				}
				host.Status(ev.Status)
			case "message":
				if in, ok := ev.Record.inbound(); ok && ev.Generation != "" {
					host.Accept(ev.Generation, in)
				}
			case "ack":
				var result wecom.AckResult
				switch ev.Result {
				case "accepted":
					result = wecom.AckAccepted
				case "rejected":
					result = wecom.AckRejected
				case "uncertain":
					result = wecom.AckUncertain
				default:
					continue
				}
				if ev.Generation != "" && ev.RequestID != "" {
					host.Acknowledge(ev.Generation, wecom.Ack{Request: ev.RequestID, Command: ev.Command, Result: result})
				}
			}
		}
	}
}

// serve asks the host for what is due while a connection is subscribed, and passes a
// reconnect on to the module.
func (t *Transport) serve(ctx context.Context, js *pluginjs.Host, host wecom.Link) {
	ticker := time.NewTicker(deliverEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.reconnect:
			_ = js.CallHook(ctx, "reconnect", nil, nil)
		case <-ticker.C:
			generation := t.currentGeneration()
			if generation == "" {
				continue
			}
			host.Deliver(generation, func(o wecom.Outbound) error {
				return t.write(ctx, js, generation, o)
			})
		}
	}
}

// write has the module write one message once. nil: it left. An error wrapping
// wecom.ErrNotWritten: it certainly did not. Any other error: nobody can tell. The platform's
// answer comes through pull, after this returned.
func (t *Transport) write(ctx context.Context, js *pluginjs.Host, generation string, o wecom.Outbound) error {
	ctx, cancel := context.WithTimeout(ctx, writeBudget)
	defer cancel()
	var result writeResult
	err := js.CallHook(ctx, "write", writeRequest{
		Generation: generation, Command: o.Command, RequestID: o.Request,
		StreamID: o.Stream, Recipient: o.Recipient, Content: o.Content,
	}, &result)
	if err != nil {
		return errors.New("WeCom write: outcome unknown")
	}
	switch result.State {
	case "written":
		return nil
	case "not_written":
		return fmt.Errorf("%w (%s)", wecom.ErrNotWritten, result.Reason)
	default:
		return errors.New("WeCom write: outcome unknown")
	}
}
