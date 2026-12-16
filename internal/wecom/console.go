package wecom

import (
	"context"
	"crypto/hmac"
	"log/slog"
	"time"
)

// ConsoleBridge is installed only by the authenticated local Console. Validation
// is local, not inference. The bridge receives only the paired owner's text.
type ConsoleBridge struct {
	Valid func(string) bool
	Run   func(context.Context, *Runtime, Request) (string, error)
}

type ConsoleAccess struct {
	Enabled  bool   `json:"enabled"`
	Revision string `json:"revision"`
	Paused   bool   `json:"paused,omitempty"`
}

// Only these two values persist with consent inside wecom.json. They cannot
// start or replay a task. Socket generations, running grants, deadlines and
// replies stay volatile.
type consoleConsent struct {
	Topic string    `json:"topic"`
	Since time.Time `json:"since"`
}

func (c *consoleConsent) matches(state *installationState) bool {
	if c == nil || state.Binding == nil {
		return false
	}
	d := state.Binding.Direct
	return d != nil && c.Topic == d.Topic && c.Since.Equal(d.Since)
}

func (r *Runtime) bridgeAvailable() bool {
	b := r.config.Console
	return r.ConfirmedOwner() && b != nil && b.Valid != nil && b.Run != nil
}

// Revocation remains available while disconnected. A stale browser cannot
// enable a direct Console session.
func (r *Runtime) consoleAccess(s *installationState) *ConsoleAccess {
	if !r.ConfirmedOwner() || !s.Enabled || s.Binding == nil {
		return nil
	}
	d := s.Binding.Direct
	if d == nil && (r.OwnerSuspended() || r.blocked || !r.bridgeAvailable() || r.status != connected || r.generation == "") {
		return nil
	}
	if r.consoleNonce == "" {
		r.consoleNonce = randomToken()
	}
	topic := ""
	if d != nil {
		topic = d.Topic
	}
	rev := fingerprint(s.Key, "wecom:persistent-console:v1\x00"+r.consoleNonce+"\x00"+s.Revision+"\x00"+r.generation+"\x00"+topic)
	return &ConsoleAccess{
		Enabled:  d != nil,
		Revision: rev,
		Paused:   d != nil && (r.OwnerSuspended() || r.blocked || !r.bridgeAvailable() || !r.console.matches(s)),
	}
}

// SetConsole is exposed only in signed-in Console settings, never as a tool,
// channel command or configuration default. The pairing alone is insufficient.
func (r *Runtime) SetConsole(ctx context.Context, revision string, enable bool) error {
	if revision == "" || (enable && r.ownerAccess() == nil) {
		return errScope
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var next *consoleConsent
	err := r.store.update(ctx, func(s *installationState) error {
		a := r.consoleAccess(s)
		if a == nil || a.Enabled == enable || !hmac.Equal([]byte(a.Revision), []byte(revision)) {
			return errScope
		}
		if enable {
			if len(r.active) != 0 || r.chat.current(r.generation, time.Now()) {
				return errScope
			}
			next = &consoleConsent{Since: time.Now().UTC(), Topic: randomToken()}
		}
		s.Binding.Direct = next
		return nil
	}, nil)
	if err != nil {
		slog.Warn("wecom_direct_access_change_denied", "enable", enable)
		return err
	}
	r.chat, r.console, r.consoleNonce = nil, next, ""
	if !enable && r.owner != nil && r.owner.console != nil {
		if stop := r.active[r.owner.id]; stop != nil {
			stop()
		}
		r.interruptOwner()
	}
	slog.Info("wecom_direct_access_changed", "enabled", enable, "actor", "console:owner")
	return nil
}

// Bound local handoff, not proof of sender time.
func (g *ownerGrant) canStartConsole(now time.Time) bool {
	start := g.consoleStart
	return !start.IsZero() && !now.Before(start) && now.Sub(start) < ackBudget &&
		!now.UTC().Before(start.UTC()) && now.UTC().Sub(start.UTC()) < ackBudget
}

// The private grant can be consumed just once, within the admission budget.
// The callback only admits a job to the local queue; never wait for inference
// while holding channel locks. The topic is server generated, never user input.
func (r *Runtime) StartConsole(ctx context.Context, q Request, admit func(string) error) error {
	if !q.console || !r.ConfirmedOwner() || q.Approval != "" || len(q.History) != 0 || admit == nil {
		return errScope
	}
	return r.checkOwnerRun(ctx, q, func() error {
		g := r.owner
		if r.OwnerSuspended() || g.console == nil || g.console != r.console || g.consoleStarted || !g.canStartConsole(time.Now()) {
			return errScope
		}
		g.consoleStarted = true
		return admit(g.console.Topic)
	})
}

// Recheck the actual worker start (including after a queue wait), not just
// receipt. A signed-in approval resumes the same already-started run only.
func (r *Runtime) CheckConsole(ctx context.Context, q Request, resume bool) error {
	if !q.console || !r.ConfirmedOwner() {
		return errScope
	}
	return r.checkOwnerRun(ctx, q, func() error {
		g := r.owner
		if r.OwnerSuspended() || g.console == nil || g.console != r.console || !g.consoleStarted || g.consoleRunning != resume || (!resume && !g.canStartConsole(time.Now())) {
			return errScope
		}
		g.consoleRunning = true
		return nil
	})
}
