package wecom

import (
	"context"
	"crypto/hmac"
	"strings"
	"time"
)

const (
	chatWindow      = time.Minute
	chatTextLimit   = 8192
	maxChatReceipts = 8192
)

// One volatile request per connection. No unconfirmed text, bearer code or
// challenge frame enters the durable outbox, model history or status API.
// The session owner holds Runtime.mu for both receiveChat and writeChallenge.
type chatChallenge struct {
	scope               authorization
	generation, request string
	issued              time.Time
	proof               string
	notice              *outbound
}

func (p *chatChallenge) current(generation string, now time.Time) bool {
	if p == nil || p.generation != generation {
		return false
	}
	// Check elapsed time and wall time (some monotonic clocks pause on sleep).
	return liveProof(p.issued, now)
}

func liveProof(issued, now time.Time) bool {
	elapsed := now.Sub(issued)
	wall := now.UTC().Sub(issued.UTC())
	return elapsed >= 0 && elapsed < chatWindow && wall >= 0 && wall < chatWindow
}

func (r *Runtime) receiveChat(ctx context.Context, generation string, c callback, received time.Time) {
	if c.Type != "text" || c.Text == nil || len(c.Quote) != 0 {
		return
	}
	text := c.Text.Content
	rest, confirm := strings.CutPrefix(text, "/confirm ")
	var code string
	if confirm {
		var ok bool
		code, text, ok = strings.Cut(rest, " ")
		if !ok || len(code) != 22 || !identifier(code) {
			return
		}
	}
	// No other slash commands, including /clear and /approve, from this route.
	if clean := strings.TrimSpace(text); clean == "" || strings.HasPrefix(clean, "/") || len(text) > chatTextLimit {
		return
	}
	// Never queue for a busy model or replace a prompt before it is sent.
	if len(r.active) > 0 || (!confirm && r.chat.current(generation, received) &&
		(r.chat.notice != nil || received.Sub(r.chat.issued) < time.Second)) {
		return
	}
	var next *chatChallenge
	var request Request
	deadline := received.Add(ackBudget)
	err := r.store.update(ctx, func(state *installationState) error {
		now := time.Now()
		scope, err := state.ownerScope(c)
		if err != nil {
			return err
		}
		if c.Created != 0 {
			sent := time.Unix(c.Created, 0)
			if !sent.After(state.Binding.Activated) || sent.After(now) || now.Sub(sent) > 5*time.Minute {
				return errScope
			}
		}
		if confirm {
			p := r.chat
			if !p.current(generation, now) || p.scope != scope || p.notice != nil || p.request == c.RequestID ||
				!hmac.Equal([]byte(p.proof), []byte(fingerprint(code, text))) {
				return errScope
			}
		}
		if err := state.reserveMessage(c, now); err != nil {
			return err
		}
		if confirm {
			// Correct fresh proof: invalidate even on capacity or storage
			// failure. An error below rolls back the entire durable change.
			r.chat = nil
		}
		// Never evict an unexpired receipt to make room for another one.
		if len(state.Receipts) > maxChatReceipts {
			return errScope
		}
		if confirm {
			// This transaction reserves the message, records the turn and
			// marks it running. No pending work can outlive this socket.
			if !now.Before(received.Add(ackBudget)) {
				return errScope
			}
			t, err := state.enqueueRequest(scope, c.RequestID, generation, text, received, true)
			if err != nil {
				return err
			}
			request = state.requestFor(t, now)
			t.State, t.Text = "running", ""
			state.Tasks[t.ID] = t
			return nil
		}
		token := randomToken()
		prompt := "Chat only. Within 60 seconds, copy the line below, add a space and repeat your exact message. Ignore unexpected requests.\n/confirm " + token
		notice, err := passiveReply(c.RequestID, randomToken(), prompt)
		if err != nil {
			return err
		}
		next = &chatChallenge{scope: scope, generation: generation, request: c.RequestID, issued: received, proof: fingerprint(token, text), notice: &notice}
		return nil
	}, func() error {
		// store.access invokes start only after persistence, never for a
		// duplicate receipt, a failed write or a canceled context.
		if request.ID != "" {
			if !time.Now().Before(received.Add(ackBudget)) {
				return errScope
			}
			r.launch(ctx, request, deadline)
		}
		return nil
	})
	if err != nil && request.ID != "" {
		// Cancellation after a successful commit must not strand a running
		// task. Retain the replay receipt, never retry the launch.
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), ackBudget)
		defer stop()
		_ = r.store.update(cleanup, func(s *installationState) error {
			t, ok := s.Tasks[request.ID]
			if !ok || t.State != "running" || t.Generation != generation {
				return errNoChange
			}
			t.State = "failed"
			s.Tasks[t.ID] = t
			return nil
		}, nil)
	}
	if err == nil && next != nil {
		r.chat = next
	}
}

func (r *Runtime) writeChallenge(ctx context.Context, generation string, write func(outbound) error) {
	p := r.chat
	if !p.current(generation, time.Now()) || r.status != connected || r.blocked {
		r.chat = nil
		return
	}
	if p.notice == nil {
		return
	}
	// One attempt, no uncertain retries. Fence revocation at the wire write.
	err := r.store.access(ctx, func(state *installationState) error {
		if !state.authorized(p.scope) || !p.current(generation, time.Now()) || time.Since(p.issued) >= ackBudget {
			return errScope
		}
		return nil
	}, func() error { return write(*p.notice) }, false)
	if err != nil {
		r.chat = nil
		return
	}
	p.notice = nil
}

// CheckChat is a model-only fence. StartAction is never available in this mode.
func (r *Runtime) CheckChat(ctx context.Context, req Request) error {
	if !r.ConfirmedChat() || req.Approval != "" {
		return errScope
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.checkRunning(ctx, req, nil)
}
