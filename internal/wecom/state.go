package wecom

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/guard"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
)

var (
	errNoChange = errors.New("no WeCom state change")
	errState    = errors.New("WeCom state unavailable")
	errScope    = errors.New("WeCom authorization expired")
)

type binding struct {
	direct                          *consoleConsent // authenticated with the memory seal, never serialized in the pairing
	memoryConsent                   string          // transient, never change the strict pairing format
	Handle, Bot, User, Organization string
	Activated                       time.Time
	Eligible                        bool
}

type authorization struct {
	Binding string
	Epoch   string
}

type Turn struct {
	ID, Role, Text string
	At             time.Time
}

type task struct {
	Scope                         authorization
	ID, Request, Generation, Text string
	State                         string
	Created                       time.Time
	Delayed                       bool
	Approval                      string
}

type installationState struct {
	Key, Installation, Epoch string
	Revision                 string
	Enabled                  bool
	Binding                  *binding
	Credential               string
	Turns                    []Turn
	Receipts                 map[string]time.Time
	Tasks                    map[string]task
	Deliveries               map[string]delivery
	Asks                     map[string]peerAsk
	Approvals                map[string]pendingApproval
	Jobs                     map[string]jobRun
	Sends                    map[string]time.Time
}

type revisionFence struct {
	Current, Pending string
}

type store struct {
	mu           sync.Mutex
	path         string
	lockPath     string
	revisionPath string
	save         func(string, installationState) error
	failed       bool
}

func newStore(root string) *store {
	return &store{
		path:         filepath.Join(root, "wecom.json"),
		revisionPath: filepath.Join(root, "wecom.revision"),
		lockPath:     filepath.Join(root, "wecom.lock"),
		save: func(path string, state installationState) error {
			return fsstore.WriteJSONAtomic(path, state, fsstore.FileOptions{})
		},
	}
}

// update serializes both state transitions and the start of externally visible
// operations. No action may start following an ambiguous state write.
func (s *store) update(ctx context.Context, change func(*installationState) error, start func() error) error {
	return s.access(ctx, change, start, true)
}

func (s *store) view(ctx context.Context, read func(*installationState) error) error {
	return s.access(ctx, read, nil, false)
}

func (s *store) access(ctx context.Context, change func(*installationState) error, start func() error, persist bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed {
		return errState
	}
	return fsstore.WithLock(ctx, s.lockPath, func() error {
		var state installationState
		found, err := fsstore.ReadJSONStrict(s.path, &state)
		if err != nil {
			s.failed = true
			return errState
		}
		var fence revisionFence
		fenced, err := fsstore.ReadJSONStrict(s.revisionPath, &fence)
		if err != nil || (!fenced && state.Revision != "") ||
			(fenced && state.Revision != fence.Current && (fence.Pending == "" || state.Revision != fence.Pending)) {
			s.failed = true
			return errState
		}
		if !found {
			state = installationState{
				Key: randomToken(), Installation: randomToken(), Epoch: randomToken(),
				Receipts: make(map[string]time.Time), Tasks: make(map[string]task), Deliveries: make(map[string]delivery),
			}
		}
		if state.Key == "" || state.Installation == "" || state.Epoch == "" || state.Receipts == nil || state.Tasks == nil || state.Deliveries == nil {
			s.failed = true
			return errState
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		s.readMemoryConsent(&state)
		if err := change(&state); err != nil {
			if errors.Is(err, errNoChange) {
				return nil
			}
			return err
		}
		if persist {
			if err := s.commit(state); err != nil {
				s.failed = true
				return errState
			}
		}
		if start != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			return start()
		}
		return nil
	})
}

// Advance the independent revision fence before starting an external
// operation. A crash between state replacement and fence promotion still
// permits recovery of exactly the prepared revision.
func (s *store) commit(state installationState) error {
	sharing := state.Enabled && state.Binding != nil && state.Binding.memoryConsent != ""
	if !sharing {
		if err := s.removeMemoryConsent(); err != nil {
			return err
		}
	}
	next := randomToken()
	if err := fsstore.WriteJSONAtomic(s.revisionPath, revisionFence{
		Current: state.Revision, Pending: next,
	}, fsstore.FileOptions{}); err != nil {
		return err
	}
	state.Revision = next
	if err := s.save(s.path, state); err != nil {
		return err
	}
	if err := fsstore.WriteJSONAtomic(s.revisionPath, revisionFence{Current: next}, fsstore.FileOptions{}); err != nil {
		return err
	}
	if sharing {
		return s.writeMemoryConsent(&state)
	}
	return nil
}

func (state *installationState) authorized(scope authorization) bool {
	return state.Enabled && state.Binding != nil &&
		state.Binding.Handle == scope.Binding && state.Epoch == scope.Epoch
}

func (s *store) setEnabled(ctx context.Context, enabled, unpair bool) error {
	return s.update(ctx, func(state *installationState) error {
		if (!enabled && state.Enabled) || unpair {
			state.Epoch = randomToken()
			clear(state.Tasks)
			clear(state.Deliveries)
			state.purgeAsks("")
			clear(state.Approvals)
		}
		if !enabled && state.Binding != nil {
			state.Binding.memoryConsent = ""
		}
		if unpair {
			state.Binding = nil
			state.Turns = nil
		}
		state.Enabled = enabled
		return nil
	}, nil)
}

func (s *store) bind(ctx context.Context, owner candidate, now time.Time) error {
	return s.update(ctx, func(state *installationState) error {
		if !state.Enabled || state.Binding != nil || !identifier(owner.Bot) || !identifier(owner.User) {
			return errScope
		}
		state.Binding = &binding{Handle: randomToken(), Bot: owner.Bot, User: owner.User, Organization: owner.Organization, Activated: now}
		return nil
	}, nil)
}

func (state *installationState) ownerScope(c callback) (authorization, error) {
	b := state.Binding
	organization := ""
	if c.From.Organization != nil {
		organization = *c.From.Organization
	}
	if !state.Enabled || b == nil || b.Bot != c.Bot || b.User != c.From.User || b.Organization != organization {
		return authorization{}, errScope
	}
	return authorization{Binding: b.Handle, Epoch: state.Epoch}, nil
}

func messageReceipt(key string, c callback) string { return fingerprint(key, c.Bot+"\x00"+c.MessageID) }

// Keep the original bot-scoped receipt namespace across restarts, re-pairing
// and policy changes. The caller commits the receipt with the resulting work.
func (state *installationState) reserveMessage(c callback, now time.Time) error {
	for id, expiry := range state.Receipts {
		if !now.Before(expiry) {
			delete(state.Receipts, id)
		}
	}
	receipt := messageReceipt(state.Key, c)
	if _, exists := state.Receipts[receipt]; exists {
		return errNoChange
	}
	state.Receipts[receipt] = now.Add(7 * 24 * time.Hour)
	return nil
}

func (state *installationState) enqueueText(scope authorization, request, generation, text string, now time.Time) (task, error) {
	return state.enqueueRequest(scope, request, generation, text, now, true)
}

func (state *installationState) enqueueRequest(scope authorization, request, generation, text string, now time.Time, history bool) (task, error) {
	if len(state.Tasks) >= 1024 {
		return task{}, errState
	}
	t := task{Scope: scope, ID: "wcom-" + randomToken(), Request: request, Generation: generation,
		Text: text, State: "pending", Created: now}
	state.Tasks[t.ID] = t
	if history {
		state.addTurn(Turn{ID: t.ID, Role: "user", Text: text, At: now})
	}
	return t, nil
}

func (s *store) admit(ctx context.Context, c callback, generation string, now, verifiedCreated time.Time, approvalEnabled ...bool) (task, error) {
	var result task
	err := s.update(ctx, func(state *installationState) error {
		scope, err := state.ownerScope(c)
		if err != nil || generation == "" || !verifiedCreated.After(state.Binding.Activated) || verifiedCreated.After(now) ||
			now.Sub(verifiedCreated) > 5*time.Minute {
			return errScope
		}
		if err := state.reserveMessage(c, now); err != nil {
			return err
		}
		if c.Type != "text" {
			state.Deliveries[randomToken()] = delivery{
				Scope: scope, Final: randomToken(), Content: "Only plain text is supported.",
				State: "pending", Generation: generation, Request: c.RequestID,
				Expires: now.Add(ackBudget), Notice: true,
			}
			return nil
		}
		if c.Text == nil || len(c.Quote) != 0 {
			return nil
		}
		if c.Text.Content == "/clear" {
			state.Turns = nil
			clear(state.Tasks)
			clear(state.Deliveries)
			state.purgeAsks("")
			clear(state.Approvals)
			result.State = "clear"
			return nil
		}
		for prefix, decision := range map[string]guard.ApprovalStatus{"/approve ": guard.ApprovalApproved, "/deny ": guard.ApprovalDenied} {
			if id, found := strings.CutPrefix(c.Text.Content, prefix); found && identifier(id) {
				if decision == guard.ApprovalDenied || (len(approvalEnabled) != 0 && approvalEnabled[0]) {
					_ = state.decideApproval(id, decision, "", now)
				}
				return nil
			}
		}
		if strings.HasPrefix(strings.TrimSpace(c.Text.Content), "/") {
			return nil
		}
		result, err = state.enqueueText(scope, c.RequestID, generation, c.Text.Content, now)
		if err != nil {
			return err
		}
		state.Binding.Eligible = true
		return nil
	}, nil)
	if err != nil {
		return task{}, err
	}
	return result, nil
}

// startTask records the action boundary before handing off to an executor.
// An interrupted running task can never return to pending.
func (s *store) startTask(ctx context.Context, id string, now time.Time, start func(task) error) error {
	var claimed task
	return s.update(ctx, func(state *installationState) error {
		t, ok := state.Tasks[id]
		if !ok || (t.State != "pending" && t.State != "approval_ready") || !state.authorized(t.Scope) || !now.Before(t.Created.Add(time.Hour)) {
			return errScope
		}
		claimed = t
		t.State, t.Text = "running", ""
		state.Tasks[id] = t
		return nil
	}, func() error { return start(claimed) })
}

func (state *installationState) addTurn(turn Turn) {
	state.Turns = append(state.Turns, turn)
	if len(state.Turns) > 8 {
		state.Turns = append([]Turn(nil), state.Turns[len(state.Turns)-8:]...)
	}
}

func (s *store) maintain(ctx context.Context, generation string, now time.Time, delayed bool) error {
	return s.update(ctx, func(state *installationState) error {
		changed := false
		before := len(state.Turns)
		for len(state.Turns) > 0 && !now.Before(state.Turns[0].At.Add(24*time.Hour)) {
			state.Turns = state.Turns[1:]
		}
		changed = len(state.Turns) != before
		for id, expiry := range state.Sends {
			if !now.Before(expiry) {
				delete(state.Sends, id)
				changed = true
			}
		}
		for id, t := range state.Tasks {
			switch {
			case now.Sub(t.Created) >= 25*time.Hour:
				delete(state.Tasks, id)
				delete(state.Approvals, t.Approval)
				delete(state.Deliveries, id)
				changed = true
			case t.State == "pending" && !now.Before(t.Created.Add(time.Hour)):
				t.State, t.Text = "expired", ""
				state.Tasks[id], changed = t, true
			case (t.State == "approval_wait" || t.State == "approval_ready") && !now.Before(state.Approvals[t.Approval].Record.ExpiresAt):
				t.State = "expired"
				state.Tasks[t.ID] = t
				delete(state.Approvals, t.Approval)
				delete(state.Deliveries, t.ID+":approval")
				changed = true
			case delayed && !t.Delayed && (t.State == "pending" || t.State == "running") &&
				(t.Generation != generation || !now.Before(t.Created.Add(2*time.Second))):
				t.Delayed = true
				state.Tasks[id], changed = t, true
				if t.Generation == generation {
					state.Deliveries[id+":status"] = statusDelivery(t, now)
				}
			}
		}
		for key, d := range state.Deliveries {
			if d.Notice && now.After(d.Expires.Add(time.Minute)) {
				delete(state.Deliveries, key)
				changed = true
			}
		}
		if !changed {
			return errNoChange
		}
		return nil
	}, nil)
}

// Keep only committed replay markers when the owner invalidates private work.
func (state *installationState) purgeAsks(task string) {
	for id, ask := range state.Asks {
		if task != "" && ask.Task != task {
			continue
		}
		if ask.ReplyID == "" {
			delete(state.Asks, id)
			continue
		}
		ask.Prompt, ask.Findings, ask.Question, ask.Answer = "", "", "", ""
		ask.State = "closed"
		state.Asks[id] = ask
	}
}
