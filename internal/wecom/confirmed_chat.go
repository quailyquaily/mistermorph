package wecom

import (
	"context"
	"crypto/hmac"
	"log/slog"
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
	notice              *frame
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
	direct := r.HandsFree()
	full := r.console != nil
	if direct && (c.ChatType != "single" || c.ChatID != "" || !identifier(c.MessageID) || !identifier(c.RequestID) || (!full && r.quickReply != nil)) {
		return
	}
	var code string
	if confirm {
		if full { // Never treat an old proof as an owner instruction.
			return
		}
		var ok bool
		code, text, ok = strings.Cut(rest, " ")
		if !ok || len(code) != 22 || !identifier(code) {
			return
		}
	}
	// Outside a Console session the only hands-free confirmation is for a fixed
	// Chrome destination. A confirmation can never enter chat or a Mac shortcut.
	// Only a new request can be paraphrased. Confirmations must match the
	// exact static command printed next to the destination, byte for byte.
	if !full && direct && r.WebShortcuts() && !confirm && len(text) <= chatTextLimit && ChromeTarget(text) == "" {
		if cmd := chromeProposal(text); cmd != "" {
			text = cmd
		}
	}
	chrome := !full && direct && r.WebShortcuts() && ChromeTarget(text) != ""
	if direct && confirm && !chrome {
		return
	}
	var chromeIssued time.Time
	// No other slash commands, including /clear and /approve, from this route.
	if clean := strings.TrimSpace(text); clean == "" || strings.HasPrefix(clean, "/") || len(text) > chatTextLimit {
		return
	}
	if full && (!r.bridgeAvailable() || !r.config.Console.Valid(text)) {
		return
	}
	// Never queue for a busy model or replace a prompt before it is sent.
	if !full && (len(r.active) > 0 || (!confirm && r.chat.current(generation, received) &&
		(r.chat.notice != nil || received.Sub(r.chat.issued) < time.Second))) {
		return
	}
	var next *chatChallenge
	var request Request
	var grant *ownerGrant
	deadline := received.Add(ackBudget)
	// Decide from local syntax only, before taking the store lock. Keep the
	// five-second admission checks below even for a longer text response.
	var inference time.Duration
	if !full && direct && !chrome && r.config.PrivateReplyTimeout != nil {
		inference = min(MaxPrivateInference, r.config.PrivateReplyTimeout(text))
	}
	err := r.store.update(ctx, func(state *installationState) error {
		now := time.Now()
		scope, err := state.ownerScope(c)
		if err != nil {
			return err
		}
		if full != (state.Binding.direct != nil) || (full && !r.console.matches(state)) {
			return errScope
		}
		if !full && r.ConfirmedOwner() && r.ownerBusy(state) {
			return errScope
		}
		var shortcutSent time.Time
		consoleStart := received
		if c.Created != 0 {
			sent := time.Unix(c.Created, 0)
			if !sent.After(state.Binding.Activated) || sent.After(now) || now.Sub(sent) > 5*time.Minute {
				return errScope
			}
			// A supplied time can only restrict the direct session. Never
			// accept a known pre-session, delayed or future request.
			if full {
				if !sent.After(r.console.Since) || sent.After(received) || now.Sub(sent) >= ackBudget {
					return errScope
				}
				consoleStart = sent
			}
			// A dateless callback cannot establish a shortcut send time. Never
			// infer it from an ID, local receipt, Chrome proof or fresh socket.
			if !full && direct && !chrome && r.HandsFreeMac() && !r.connectedAt.IsZero() && sent.After(r.connectedAt) && !sent.After(received) && now.Sub(sent) < ackBudget {
				shortcutSent = sent
			}
		}
		if confirm {
			p := r.chat
			if !p.current(generation, now) || p.scope != scope || p.notice != nil || p.request == c.RequestID ||
				!hmac.Equal([]byte(p.proof), []byte(fingerprint(code, text))) {
				return errScope
			}
		}
		if confirm && chrome {
			chromeIssued = r.chat.issued
		}
		if err := state.reserveMessage(c, now); err != nil {
			return err
		}
		if direct && (c.Created == 0 || full) {
			// Undated or direct owner IDs may reappear even after a long disconnect. Never
			// expire them or evict an older receipt just to admit new work.
			state.Receipts[messageReceipt(state.Key, c)] = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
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
		// A pause may have started while validation or the store lock was
		// pending. Consume the receipt so a retry after restore is inert.
		if r.OwnerSuspended() {
			return nil
		}
		if full {
			// Consume even a busy delivery. It must not become an action if
			// retried later, or reuse another task’s passive callback.
			if len(r.active) != 0 || r.quickReply != nil || r.ownerBusy(state) {
				return nil
			}
			for _, prior := range state.Tasks {
				if prior.Generation == generation && prior.Request == c.RequestID {
					return nil
				}
			}
		}
		if confirm || (direct && !chrome) {
			if direct {
				r.chat = nil
			}
			// This transaction reserves the message, optionally records the turn and
			// marks it running. No pending work can outlive this socket.
			if !now.Before(received.Add(ackBudget)) {
				return errScope
			}
			t, err := state.enqueueRequest(scope, c.RequestID, generation, text, received, !direct)
			if err != nil {
				return err
			}
			request = state.requestFor(t, now)
			if r.ConfirmedOwner() {
				request.History = nil
				if !full && direct && r.WebShortcuts() && !chrome {
					request.PreviousRelease = r.previousRelease(state, scope, generation, now)
				}
				if full {
					deadline = received.Add(time.Hour)
					request.console = true
				} else if inference > 0 {
					deadline = received.Add(inference + PrivateReplyGrace)
					// Even a misclassified message cannot use the extra time
					// to start a host operation. No proactive recipient is set.
					shortcutSent = time.Time{}
				} else if r.DelayedDeliveryAvailable() {
					deadline = received.Add(time.Hour)
					// Only this verified private binding may receive a delayed final.
					state.Binding.Eligible = true
				}
				grant = &ownerGrant{id: t.ID, scope: scope, generation: generation, digest: fingerprint(state.Key, text), deadline: deadline, shortcutSent: shortcutSent, chromeIssued: chromeIssued, priorRelease: request.PreviousRelease}
				if full {
					grant.console = r.console
					grant.consoleStart = consoleStart
					grant.memory = state.Binding.memoryConsent
				}
				if direct && inference > 0 && r.config.MemoryAvailable && !chrome {
					grant.memory = state.Binding.memoryConsent
				}
			}
			t.State, t.Text = "running", ""
			state.Tasks[t.ID] = t
			return nil
		}
		token := randomToken()
		instructions := "Chat only. Within 60 seconds, copy the line below, add a space and repeat your exact message. Ignore unexpected requests.\n/confirm "
		if r.ConfirmedOwner() {
			instructions = "Owner task: may use tools. Only if you asked, copy the line below and append a space and your exact request within 60 seconds. Commands need separate approval in Morph.\n/confirm "
		}
		prompt := instructions + token
		if chrome {
			// Echo only the validated, static command. Include the actual destination
			// so the owner need not approve an opaque prompt or type the command again.
			prompt = "Open in your signed-in Chrome on the Mac: " + ChromeTarget(text) + ". Only if you requested this, send the entire line below within 60 seconds. Ignore unexpected prompts.\n/confirm " + token + " " + text
		}
		notice, err := finishedReply(c.RequestID, randomToken(), prompt)
		if err != nil {
			return err
		}
		next = &chatChallenge{scope: scope, generation: generation, request: c.RequestID, issued: received, proof: fingerprint(token, text), notice: &notice}
		return nil
	}, func() error {
		// store.access invokes start only after persistence, never for a
		// duplicate receipt, a failed write or a canceled context.
		if request.ID != "" {
			// The durable write can itself overlap suspension.
			if r.OwnerSuspended() || !time.Now().Before(received.Add(ackBudget)) {
				return errScope
			}
			if grant != nil {
				r.owner = grant
			}
			if full {
				slog.Info("wecom_direct_admitted", "request", request.ID, "undated", c.Created == 0)
			}
			r.launch(ctx, request, deadline)
		}
		return nil
	})
	if full && request.ID == "" {
		slog.Info("wecom_direct_not_admitted", "rejected", err != nil)
	}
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
			if r.OwnerSuspended() {
				t.State = "interrupted"
			}
			s.Tasks[t.ID] = t
			return nil
		}, nil)
	}
	if err == nil && next != nil {
		if chrome {
			// A proposal is an intervening turn even if not confirmed.
			r.store.mu.Lock()
			if r.owner != nil {
				r.owner.releaseTopic = ""
			}
			r.store.mu.Unlock()
		}
		r.chat = next
	}
}

func (r *Runtime) writeChallenge(ctx context.Context, generation string, write func(frame) error) {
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
		if r.console != nil || !state.authorized(p.scope) || !p.current(generation, time.Now()) || time.Since(p.issued) >= ackBudget {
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
