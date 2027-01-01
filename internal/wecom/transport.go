package wecom

import (
	"context"
	"errors"
	"time"
)

// ackBudget is how long the platform has to acknowledge a write, and how long
// a passive reply may take to leave after the message it answers.
const ackBudget = 5 * time.Second

type connectionStatus string

const (
	connecting   connectionStatus = "connecting"
	connected    connectionStatus = "connected"
	reconnecting connectionStatus = "reconnecting"
	rejected     connectionStatus = "credentials_rejected"
	displaced    connectionStatus = "displaced"
	disabled     connectionStatus = "disabled"
	// unavailable: the transport could not be started, or ended without being
	// asked to. Nothing is connected and nothing dials until Reconnect.
	unavailable connectionStatus = "transport_unavailable"
)

// The statuses a Transport reports through Link.Status.
const (
	StatusConnecting          = string(connecting)
	StatusConnected           = string(connected)
	StatusReconnecting        = string(reconnecting)
	StatusCredentialsRejected = string(rejected)
	StatusDisplaced           = string(displaced)
	StatusDisabled            = string(disabled)
)

// Transport moves the host's messages over the platform's socket and decides
// nothing: it holds no binding, no owner flag and no delivery state.
//
// It keeps at most one subscribed connection, names each with a fresh
// unguessable generation, reports StatusConnected only after the platform
// accepted the subscription, and reports another status as soon as that
// connection is gone. After StatusCredentialsRejected or StatusDisplaced it
// dials nothing until Reconnect.
type Transport interface {
	// Run connects and stays connected until ctx ends. Every socket is closed
	// when it returns. An error other than ctx's says the transport is gone.
	Run(ctx context.Context, host Link) error
	// Reconnect lets a transport that waits after credentials_rejected or
	// displaced dial again. It does not block and may be called at any time.
	Reconnect()
}

// Link is the host as a Transport sees it (see host.go). Its functions may be
// called from any goroutine, but one connection's calls must be in order: its
// StatusConnected before anything else of that generation.
type Link interface {
	// Status reports the connection's state: one of the Status constants.
	Status(status string)
	// Accept hands over a private message received on the connection.
	Accept(generation string, in Inbound)
	// Deliver asks for what is due on the connection: a few times a second
	// while it is connected. sink writes once and returns nil when the write
	// left, an error wrapping ErrNotWritten when it certainly did not, and any
	// other error when it cannot tell. It must not call the Link.
	Deliver(generation string, sink func(Outbound) error)
	// Acknowledge reports the platform's answer to a write, after its sink
	// returned.
	Acknowledge(generation string, result Ack)
}

var errTransport = errors.New("WeCom transport unavailable")

// link binds one run of a transport to the runtime. A transport that was
// stopped or replaced can no longer report through it.
type link struct {
	r   *Runtime
	ctx context.Context
}

func (l link) Status(status string) {
	if l.ctx.Err() != nil {
		return
	}
	switch next := connectionStatus(status); next {
	case connecting, connected, reconnecting, rejected, displaced, disabled:
		l.r.reportConnection(next)
	default:
		// A word this host does not know is not a connection.
		l.r.reportConnection(reconnecting)
	}
}

func (l link) Accept(generation string, in Inbound) {
	if l.ctx.Err() == nil {
		l.r.accept(l.ctx, generation, in)
	}
}

func (l link) Deliver(generation string, sink func(Outbound) error) {
	if l.ctx.Err() == nil {
		l.r.deliver(l.ctx, generation, sink)
	}
}

func (l link) Acknowledge(generation string, result Ack) {
	if l.ctx.Err() != nil {
		return
	}
	l.r.rejectPairing(generation, result)
	l.r.acknowledge(l.ctx, generation, result)
}

// serve runs one transport until it ends.
func (r *Runtime) serve(ctx context.Context) error {
	if r.transport == nil {
		return errTransport
	}
	t, err := r.transport()
	if err != nil {
		return err
	}
	if t == nil {
		return errTransport
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	r.mu.Lock()
	r.live = t
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.live = nil
		r.mu.Unlock()
	}()
	return t.Run(ctx, link{r: r, ctx: ctx})
}
