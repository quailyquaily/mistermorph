package wecom

import (
	"context"
	"errors"
	"time"
)

// WeCom long connections allow a normal reply within 24h of the callback.
// We send one finished frame on the original connection, not an open stream.
// The extra time is for a bounded public read, output checks and the wire write.
const (
	MaxPrivateInference = 900 * time.Second
	PrivateReplyGrace   = 5 * time.Second
)

func (r *Runtime) HandsFree() bool      { return r.config.HandsFree }
func (r *Runtime) HandsFreeMac() bool   { return r.config.HandsFreeMac }
func (r *Runtime) HandsFreeFiles() bool { return r.HandsFreeMac() && r.config.HandsFreeShareID != "" }

// ErrShortcutTime permits only a passive refusal, never a retry or model fallback.
var ErrShortcutTime = errors.New("Mac shortcuts require a fresh verified WeCom send time")

// StartPrivateReply has no capability to run a host operation. It is for
// tool-free chat, static help/denials and (with distinct pairing consent)
// fixed public release reads. It cannot provide an action grant.
func (r *Runtime) StartPrivateReply(ctx context.Context, req Request) error {
	return r.claimPrivate(ctx, req, nil)
}

func (r *Runtime) StartShortcut(ctx context.Context, req Request, start func() error) error {
	if start == nil {
		return errScope
	}
	return r.claimPrivate(ctx, req, start)
}

// Check the grant under both the session and store locks at actual start.
// Even a refused or uncertain start consumes it; no approval is minted.
func (r *Runtime) claimPrivate(ctx context.Context, req Request, start func() error) error {
	if !r.HandsFree() || req.Approval != "" || len(req.History) != 0 {
		return errScope
	}
	return r.checkOwnerRun(ctx, req, func() error {
		if r.owner.console != nil || r.owner.shortcutStarted {
			return errScope
		}
		r.owner.shortcutStarted = true
		if start == nil {
			r.owner.privateReplyClaimed = true
			return nil
		}
		sent, now := r.owner.shortcutSent, time.Now()
		if !r.HandsFreeMac() || sent.IsZero() || sent.After(now) || now.Sub(sent) >= ackBudget {
			return ErrShortcutTime
		}
		return start()
	})
}

// A short text preview belongs only to the current passive callback. Keep
// both question and answer out of durable conversation history and outbox.
// The receipt and task state, never the message content, survive a restart.
type privateReply struct {
	exchange *Exchange
	id       string
	body     frame
}

func (r *Runtime) finishPrivate(ctx context.Context, req Request, answer string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var reply privateReply
	return r.store.update(ctx, func(s *installationState) error {
		t := s.Tasks[req.ID]
		if !r.HandsFree() || r.blocked || r.status != connected || r.generation == "" ||
			r.generation != t.Generation || r.active[t.ID] == nil || t.State != "running" ||
			!r.ownerRequest(s, t, req) || !r.owner.shortcutStarted || r.quickReply != nil {
			return errScope
		}
		if g := r.owner; g.console != nil && (g.console != r.console || !g.consoleRunning) {
			return errScope
		}
		f, err := finishedReply(t.Request, randomToken(), answer)
		if err != nil {
			return err
		}
		reply = privateReply{id: t.ID, body: f}
		if p := r.owner.exchange; p != nil && p.Answer == answer {
			reply.exchange = p
		}
		r.owner.exchange = nil
		t.State = "reply_pending"
		s.Tasks[t.ID] = t
		return nil
	}, func() error { r.quickReply = &reply; return nil })
}

// Called by the session owner with r.mu held. Never send a second time,
// even if the socket write may have failed. Never use a different callback.
func (r *Runtime) writePrivateReply(ctx context.Context, generation string, write func(frame) error) {
	p := r.quickReply
	r.quickReply = nil
	if p == nil || r.blocked || r.status != connected || generation == "" || r.generation != generation {
		return
	}
	state := "failed"
	err := r.store.access(ctx, func(s *installationState) error {
		t := s.Tasks[p.id]
		if t.State != "reply_pending" || t.Generation != generation || p.body.Headers.RequestID != t.Request || !s.authorized(t.Scope) || !r.ownerLive(t) || (r.owner.console != nil && !r.owner.console.matches(s)) || (r.owner.memory != "" && r.owner.memory != s.Binding.memoryConsent) {
			return errScope
		}
		return nil
	}, func() error { return write(p.body) }, false)
	if err == nil {
		state = "sent_unverified"
	}
	_ = r.store.update(ctx, func(s *installationState) error {
		t := s.Tasks[p.id]
		if t.State != "reply_pending" || t.Generation != generation || !s.authorized(t.Scope) {
			return errNoChange
		}
		t.State = state
		s.Tasks[t.ID] = t
		return nil
	}, func() error {
		if state == "sent_unverified" {
			r.commitExchange(p)
		}
		return nil
	})
}
