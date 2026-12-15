package wecom

import (
	"context"
	"crypto/hmac"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
)

// Only one outstanding owner request, including any wait for approval or a
// peer. The grant is never serialized. Access r.owner only inside store.access
// (including its change/start callbacks), or under store.mu. In particular an
// Agent Link dispatch may already hold the node lock and must not take r.mu.
type ownerGrant struct {
	console                *consoleConsent
	consoleStart           time.Time
	consoleRunning         bool
	memory                 string
	conversational         bool
	exchange               *Exchange
	id, generation, digest string
	scope                  authorization
	deadline               time.Time
	releaseTopic           string // Volatile, only for the next private question.
	startedApproval        string
	shortcutStarted        bool
	privateReplyClaimed    bool
	releaseStarted         bool
	priorRelease           string
	chromeIssued           time.Time // only a consumed live Chrome proof; never a send timestamp
	shortcutSent           time.Time // never supplied by a Request or derived from receipt time
}

func (r *Runtime) ConfirmedOwner() bool { return r.config.ConfirmedOwner }
func (r *Runtime) liveOnly() bool       { return r.ConfirmedChat() || r.ConfirmedOwner() }

func (r *Runtime) ownerLive(t task) bool {
	g := r.owner
	now := time.Now()
	return !r.OwnerSuspended() && g != nil && g.id == t.ID && g.scope == t.Scope && g.generation == t.Generation &&
		now.Before(g.deadline) && now.UTC().Before(g.deadline.UTC())
}

func (r *Runtime) ownerRequest(state *installationState, t task, req Request) bool {
	return r.ownerLive(t) && state.authorized(t.Scope) && (r.owner.console == nil || r.owner.console.matches(state)) && (r.owner.memory == "" || state.Binding.memoryConsent == r.owner.memory) && req.ID == t.ID && req.Approval == t.Approval &&
		req.Conversation == state.conversation(t) && hmac.Equal([]byte(r.owner.digest), []byte(fingerprint(state.Key, req.Text)))
}

func (r *Runtime) ownerBusy(state *installationState) bool {
	if r.owner != nil {
		t := state.Tasks[r.owner.id]
		if state.authorized(t.Scope) && r.ownerLive(t) {
			switch t.State {
			case "running", "reply_pending", "approval_wait", "approval_ready", "peer_wait":
				return true
			}
		}
	}
	return false
}

// An owner task is never launched from the pending queue. Only the exact
// paused task may resume after a separate, live, signed-in Console decision.
func (r *Runtime) canResumeOwner(state *installationState, t task, now time.Time) bool {
	if t.State != "approval_ready" || r.blocked || r.status != connected || r.generation == "" ||
		t.Generation != r.generation || !r.DelayedDeliveryAvailable() || !r.ownerRequest(state, t, state.requestFor(t, now)) {
		return false
	}
	p, _, ok := state.matchApproval(t.Approval)
	return ok && p.Task == t.ID && p.ConsoleActor != "" && p.Record.Status == guard.ApprovalApproved &&
		p.Record.ConsumedAt == nil && now.Before(p.Record.ExpiresAt)
}

// Called with r.mu held, ordered with writes and process starts by store.mu.
// Even if persistence is unavailable, dropping the volatile grant is final.
func (r *Runtime) interruptOwner() {
	r.store.mu.Lock()
	g := r.owner
	r.owner = nil
	r.store.mu.Unlock()
	if g == nil {
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), ackBudget)
	defer stop()
	_ = r.store.update(ctx, func(s *installationState) error {
		t, ok := s.Tasks[g.id]
		if !ok || t.Scope != g.scope || t.Generation != g.generation {
			return errNoChange
		}
		switch t.State {
		case "running", "reply_pending", "approval_wait", "approval_ready", "peer_wait":
			delete(s.Approvals, t.Approval)
			delete(s.Deliveries, t.ID+":approval")
			delete(s.Deliveries, t.ID+":status")
			s.purgeAsks(t.ID)
			t.State, t.Text = "interrupted", ""
			s.Tasks[t.ID] = t
			return nil
		}
		return errNoChange
	}, nil)
}

// A name mentioned incidentally is not permission to send model-generated
// text to a peer. Only the owner's exact, explicitly addressed question goes
// out, never inferred findings, other turns or workspace contents.
func (r *Runtime) PeerQuestion(req Request, name, proposed string) (string, error) {
	if !r.ConfirmedOwner() {
		return proposed, nil
	}
	q, ok := strings.CutPrefix(req.Text, "@"+name+" ")
	if !ok || !identifier(name) || strings.TrimSpace(q) == "" || len(q) > peerTextLimit {
		return "", errScope
	}
	return q, nil
}

// StartCommand adds a one-use fence at process creation, in addition to the
// engine's action hash validation and approval consumption on resume.
func (r *Runtime) StartCommand(ctx context.Context, req Request, preview string, start func() error) error {
	if !r.ConfirmedOwner() {
		return r.StartAction(ctx, req, start)
	}
	if r.HandsFree() || req.Approval == "" || preview == "" || start == nil {
		return errScope
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.store.access(ctx, func(s *installationState) error {
		p, t, ok := s.matchApproval(req.Approval)
		if !ok || r.active[req.ID] == nil || r.blocked || r.status != connected || r.generation == "" || t.Generation != r.generation ||
			t.State != "running" || !r.ownerRequest(s, t, req) || p.ConsoleActor == "" || p.Record.ToolName != "bash" ||
			p.Record.ActionSummaryRedacted != preview || p.Record.Status != guard.ApprovalApproved || p.Record.ConsumedAt == nil ||
			!time.Now().Before(p.Record.ExpiresAt) || r.owner.startedApproval == req.Approval {
			return errScope
		}
		return nil
	}, func() error { r.owner.startedApproval = req.Approval; return start() }, false)
}
