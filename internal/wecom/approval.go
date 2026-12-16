package wecom

import (
	"context"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
)

type pendingApproval struct {
	Scope              authorization
	Task, Conversation string
	Prompt             string
	ConsoleActor       string
	Record             guard.ApprovalRecord
}

type approvalStore struct {
	store                      *store
	runtime                    *Runtime
	request                    Request
	task, conversation, prompt string
}

func (r *Runtime) Approvals(request Request) guard.ApprovalStore {
	return approvalStore{store: r.store, runtime: r, request: request, task: request.ID, conversation: request.Conversation, prompt: request.Text}
}

func (a approvalStore) Create(ctx context.Context, rec guard.ApprovalRecord) (string, error) {
	if a.runtime != nil {
		a.runtime.mu.Lock()
		defer a.runtime.mu.Unlock()
	}
	id := "wcom_" + randomToken()
	err := a.store.update(ctx, func(state *installationState) error {
		t, ok := state.Tasks[a.task]
		if !ok || t.State != "running" || !state.authorized(t.Scope) || rec.ActionHash == "" ||
			a.conversation != state.conversation(t) || len(rec.ResumeState) > 2<<20 {
			return errScope
		}
		if a.runtime != nil && (a.runtime.blocked || a.runtime.status != connected || a.runtime.generation == "" || t.Generation != a.runtime.generation) {
			return errScope
		}
		owner := a.runtime != nil && a.runtime.ConfirmedOwner()
		if owner && (!a.runtime.DelayedDeliveryAvailable() || !a.runtime.ownerRequest(state, t, a.request) || rec.ToolName != "bash" || rec.Status != guard.ApprovalPending || strings.TrimSpace(rec.ActionSummaryRedacted) == "" || !time.Now().Before(rec.ExpiresAt)) {
			return errScope
		}
		if state.Approvals == nil {
			state.Approvals = make(map[string]pendingApproval)
		}
		delete(state.Approvals, t.Approval)
		rec.ID = id
		rec.ExpiresAt = minTime(rec.ExpiresAt, t.Created.Add(time.Hour))
		state.Approvals[id] = pendingApproval{Scope: t.Scope, Task: a.task, Conversation: a.conversation, Prompt: a.prompt, Record: rec}
		t.Approval = id
		t.State = "approval_wait"
		state.Tasks[t.ID] = t
		if !t.Delayed && owner {
			state.Deliveries[t.ID+":approval"] = delivery{Scope: t.Scope, Final: randomToken(), Content: "Review the exact command in Morph → Settings → Channels → WeCom. Approve or deny it there.", State: "pending", Request: t.Request, Generation: t.Generation, Expires: t.Created.Add(ackBudget), SendBy: t.Created.Add(ackBudget), Notice: true}
		} else if !t.Delayed {
			state.Deliveries[t.ID+":approval"] = delivery{
				Scope: t.Scope, Final: randomToken(), Content: "Approval required for " + rec.ToolName + ". Review the action in Console.\n\n/approve " + id + "\n/deny " + id,
				State: "pending", Request: t.Request, Generation: t.Generation,
				Expires: time.Now().Add(ackBudget), Notice: true,
			}
		}
		return nil
	}, nil)
	return id, err
}

func minTime(first, second time.Time) time.Time {
	if first.Before(second) {
		return first
	}
	return second
}

func (state *installationState) conversation(t task) string {
	return "wecom:" + state.Installation + ":" + t.Scope.Binding
}

func (state *installationState) matchApproval(id string) (pendingApproval, task, bool) {
	p, ok := state.Approvals[id]
	t, exists := state.Tasks[p.Task]
	return p, t, ok && exists && t.Scope == p.Scope && state.authorized(p.Scope) &&
		p.Conversation == state.conversation(t) && t.Approval == id && p.Record.ID == id && p.Record.ActionHash != ""
}

func (a approvalStore) Get(ctx context.Context, id string) (guard.ApprovalRecord, bool, error) {
	var record guard.ApprovalRecord
	var found bool
	err := a.store.view(ctx, func(state *installationState) error {
		p, _, ok := state.matchApproval(id)
		if ok && p.Task == a.task && p.Conversation == a.conversation {
			record, found = p.Record, true
		}
		return nil
	})
	return record, found, err
}

func (a approvalStore) Resolve(ctx context.Context, id string, status guard.ApprovalStatus, actor, _ string) error {
	// Only the engine's compensating expiry uses this entry point.
	if status != guard.ApprovalExpired {
		return errScope
	}
	return a.store.update(ctx, func(state *installationState) error {
		p, _, ok := state.matchApproval(id)
		if !ok || p.Task != a.task || p.Conversation != a.conversation {
			return errScope
		}
		return state.decideApproval(id, status, actor, time.Now())
	}, nil)
}

func (a approvalStore) ConsumeApproved(ctx context.Context, id string) (guard.ApprovalRecord, error) {
	if a.runtime != nil {
		a.runtime.mu.Lock()
		defer a.runtime.mu.Unlock()
	}
	var result guard.ApprovalRecord
	err := a.store.update(ctx, func(state *installationState) error {
		p, t, ok := state.matchApproval(id)
		now := time.Now()
		if !ok || t.State != "running" || p.Task != a.task || p.Conversation != a.conversation ||
			p.Record.Status != guard.ApprovalApproved || p.Record.ConsumedAt != nil || !now.Before(p.Record.ExpiresAt) {
			return errScope
		}
		if a.runtime != nil && (a.runtime.blocked || a.runtime.status != connected || a.runtime.generation == "" || t.Generation != a.runtime.generation) {
			return errScope
		}
		if a.runtime != nil && a.runtime.ConfirmedOwner() && (p.ConsoleActor == "" || !a.runtime.ownerRequest(state, t, a.request)) {
			return errScope
		}
		result = p.Record
		p.Record.ConsumedAt = &now
		p.Record.ResumeState, p.Record.FinishedState = nil, nil
		state.Approvals[id] = p
		return nil
	}, nil)
	return result, err
}

func (state *installationState) decideApproval(id string, decision guard.ApprovalStatus, consoleActor string, now time.Time) error {
	p, t, ok := state.matchApproval(id)
	if !ok || t.State != "approval_wait" || p.Record.Status != guard.ApprovalPending ||
		(decision != guard.ApprovalExpired && !now.Before(p.Record.ExpiresAt)) {
		return guard.ErrApprovalNotPending
	}
	p.Record.Actor = "wecom_user:" + p.Scope.Binding
	p.ConsoleActor = consoleActor
	p.Record.Status, p.Record.ResolvedAt = decision, &now
	switch decision {
	case guard.ApprovalApproved:
		t.State, t.Text = "approval_ready", p.Prompt
		p.Prompt = ""
		// The original callback is spent or stale once the work resumes.
		t.Delayed = true
	case guard.ApprovalDenied, guard.ApprovalExpired:
		t.State = string(decision)
		p.Record.ResumeState, p.Record.FinishedState = nil, nil
		p.Prompt = ""
	default:
		return errScope
	}
	state.Tasks[t.ID], state.Approvals[id] = t, p
	delete(state.Deliveries, t.ID+":approval")
	return nil
}

func (r *Runtime) Decide(ctx context.Context, id string, approved bool, actor string) error {
	if strings.TrimSpace(actor) == "" || !identifier(id) || (approved && r.proactiveLimit() == 0) {
		return errScope
	}
	status := guard.ApprovalDenied
	if approved {
		status = guard.ApprovalApproved
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.store.update(ctx, func(state *installationState) error {
		if approved {
			_, t, ok := state.matchApproval(id)
			if !ok || r.blocked || r.status != connected || r.generation == "" || t.Generation != r.generation {
				return errScope
			}
			if r.ConfirmedOwner() && !r.ownerLive(t) {
				return errScope
			}
		}
		return state.decideApproval(id, status, actor, time.Now())
	}, nil)
}

type ApprovalView struct {
	ID      string    `json:"id"`
	Tool    string    `json:"tool"`
	Summary string    `json:"summary"`
	Expires time.Time `json:"expires"`
}
