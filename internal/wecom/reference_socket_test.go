package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"sync/atomic"
	"time"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

var runningError = errors.New("WeCom connection already running")

type socket interface {
	ReadMessage() (int, []byte, error)
	WriteJSON(any) error
	SetWriteDeadline(time.Time) error
	Close() error
}

// connection is the Go socket transport the channel shipped with before the
// built-in channel-wecom plugin took the socket over. It is compiled into the
// tests only, where it drives the host through real frames on a fake socket:
// the reference the plugin's transport is held to.
type connection struct {
	reconnect   chan struct{}
	bot, secret string
	dial        func(context.Context) (socket, error)
	running     atomic.Bool
	tick        func(context.Context, string, func(frame) error)
	acknowledge func(context.Context, string, frame)
}

// socketTransport makes the runtime connect through dial with the Go socket.
func socketTransport(r *Runtime, dial func(context.Context) (socket, error)) func() (Transport, error) {
	return func() (Transport, error) {
		return &connection{bot: r.config.Bot, secret: r.config.Secret, dial: dial, reconnect: make(chan struct{}, 1)}, nil
	}
}

func (c *connection) Reconnect() {
	select {
	case c.reconnect <- struct{}{}:
	default:
	}
}

func (c *connection) Run(ctx context.Context, host Link) error {
	c.tick = func(_ context.Context, generation string, write func(frame) error) {
		host.Deliver(generation, frameSink(write))
	}
	c.acknowledge = func(_ context.Context, generation string, f frame) {
		if result, err := ackFrom(f); err == nil {
			host.Acknowledge(generation, result)
		}
	}
	return c.run(ctx, func(status connectionStatus) { host.Status(string(status)) }, func(generation string, callback callback) {
		host.Accept(generation, inboundFrom(callback))
	})
}

// tick is the Go socket's sink: the same deliveries, encoded as frames.
func (r *Runtime) tick(ctx context.Context, generation string, write func(frame) error) {
	r.deliver(ctx, generation, frameSink(write))
}

type event struct {
	Event struct {
		Type string `json:"eventtype"`
	} `json:"event"`
}

// run owns the socket until it closes. A caller must join run before replacing
// the connection. Callback handlers must return promptly.
func (c *connection) run(ctx context.Context, report func(connectionStatus), receive func(string, callback)) error {
	if !identifier(c.bot) || c.secret == "" {
		return errors.New("missing WeCom credentials")
	}
	if !c.running.CompareAndSwap(false, true) {
		return runningError
	}
	defer c.running.Store(false)
	defer report(disabled)
	dial := c.dial
	if dial == nil {
		return errors.New("no socket")
	}
	delay := time.Second
	report(connecting)
	for ctx.Err() == nil {
		ws, err := dial(ctx)
		if err == nil {
			status, healthy := c.serve(ctx, ws, report, receive)
			ws.Close()
			if status == rejected || status == displaced {
				report(status)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-c.reconnect:
					report(connecting)
					delay = time.Second
					continue
				}
			}
			if healthy {
				delay = time.Second
			}
		}
		if ctx.Err() != nil {
			break
		}
		report(reconnecting)
		wait := time.NewTimer(delay - delay/4 + rand.N(delay/4+1))
		select {
		case <-wait.C:
		case <-ctx.Done():
		}
		wait.Stop()
		delay = min(delay*2, 60*time.Second)
	}
	return ctx.Err()
}

func (c *connection) serve(ctx context.Context, ws socket, report func(connectionStatus), receive func(string, callback)) (connectionStatus, bool) {
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	frames := make(chan frame)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			kind, raw, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if kind != websocket.TextMessage {
				continue
			}
			f, err := decodeFrame(raw)
			if err != nil {
				continue
			}
			select {
			case frames <- f:
			case <-sessionCtx.Done():
				return
			}
		}
	}()
	defer func() {
		cancel()
		ws.Close()
		<-readDone
	}()

	generation := randomToken()
	request := randomToken()
	expected := subscribe
	write := func(f frame) bool {
		return ctx.Err() == nil && ws.SetWriteDeadline(time.Now().Add(ackBudget)) == nil && ws.WriteJSON(f) == nil
	}
	if !write(command(subscribe, request, map[string]string{"bot_id": c.bot, "secret": c.secret})) {
		return reconnecting, false
	}
	timer := time.NewTimer(ackBudget)
	defer timer.Stop()
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()
	healthy := false
	usedRequests := map[string]bool{request: true}
	work := time.NewTicker(200 * time.Millisecond)
	defer work.Stop()
	for {
		select {
		case <-ctx.Done():
			return disabled, healthy
		case <-readDone:
			return reconnecting, healthy
		case <-timer.C:
			return reconnecting, healthy
		case <-work.C:
			if healthy && c.tick != nil {
				c.tick(ctx, generation, func(f frame) error {
					if usedRequests[f.Headers.RequestID] {
						return errFrame
					}
					usedRequests[f.Headers.RequestID] = true
					if ctx.Err() != nil || ws.SetWriteDeadline(time.Now().Add(ackBudget)) != nil {
						return ErrNotWritten
					}
					return ws.WriteJSON(f)
				})
			}
		case <-heartbeat.C:
			if healthy && request == "" {
				request, expected = randomToken(), ping
				usedRequests[request] = true
				if !write(command(ping, request, nil)) {
					return reconnecting, true
				}
				timer.Reset(ackBudget)
			}
		case f := <-frames:
			if ctx.Err() != nil {
				return disabled, healthy
			}
			if request != "" && f.Headers.RequestID == request && f.Code != nil &&
				(f.Command == "" || f.Command == expected) {
				if *f.Code != 0 {
					if expected == subscribe {
						return rejected, false
					}
					return reconnecting, healthy
				}
				request = ""
				timer.Stop()
				if !healthy {
					healthy = true
					report(connected)
				}
				continue
			}
			if !healthy {
				continue
			}
			if f.Code != nil && c.acknowledge != nil {
				c.acknowledge(ctx, generation, f)
				continue
			}
			if f.Command == eventCallback && f.Code == nil {
				var e event
				if json.Unmarshal(f.Body, &e) == nil && e.Event.Type == "disconnected_event" {
					return displaced, true
				}
				continue
			}
			if callback, err := privateCallback(f, c.bot); err == nil {
				receive(generation, callback)
			}
		}
	}
}
