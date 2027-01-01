package wecom

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config is supplied by the managed server.
type Config struct {
	Bot, Secret    string
	Enabled        bool
	ConfirmedChat  bool // Opt-in challenge/response with no tools or proactive sends.
	ProactiveLimit int  // Byte limit for proactive delivery (64..20480; 0 disables proactive sends).
	// NewTransport makes the transport a Run connects with. Without one, or
	// when it fails, the channel stays down as transport_unavailable.
	NewTransport func() (Transport, error)                     `json:"-"`
	CheckOutput  func(context.Context, string) (string, error) `json:"-"`
}

type Request struct {
	ID, Conversation, Text string
	Approval               string
	History                []Turn
}

type Candidate struct {
	ID           string `json:"id"`
	Bot          string `json:"bot"`
	User         string `json:"user"`
	Organization string `json:"organization"`
}

type TaskStatus struct {
	ID            string      `json:"id"`
	State         string      `json:"state"`
	Delivery      string      `json:"delivery,omitempty"`
	Resend        *ResendView `json:"resend,omitempty"`
	DuplicateRisk bool        `json:"duplicate_risk,omitempty"`
}

type ResendView struct {
	Final       string `json:"final"`
	Part        int    `json:"part"`
	Destination string `json:"destination"`
}

type Status struct {
	Connection      string         `json:"connection"`
	Candidate       *Candidate     `json:"candidate,omitempty"`
	Approvals       []ApprovalView `json:"approvals,omitempty"`
	Tasks           []TaskStatus   `json:"tasks,omitempty"`
	ConfirmedChat   bool           `json:"confirmed_chat"`
	DelayedDelivery bool           `json:"delayed_delivery"`
	JobTarget       string         `json:"job_target,omitempty"`
	Bound           bool           `json:"bound"`
	Owner           *Owner         `json:"owner,omitempty"`
}

// Owner is the bound identity, shown read-only in the authenticated Console.
type Owner struct {
	Bot          string `json:"bot"`
	User         string `json:"user"`
	Organization string `json:"organization"`
}

type resendRequest struct {
	ctx              context.Context
	task, generation string
	retry            resend
	result           chan error
}

type Runtime struct {
	blocked      bool // Teardown completed under mu.
	stopSession  context.CancelFunc
	reconnect    chan struct{}
	jobs         JobOptions
	lifetime     context.Context
	lastRecovery time.Time
	manual       chan resendRequest
	store        *store
	config       Config
	mu           sync.Mutex
	status       connectionStatus
	generation   string
	connectedAt  time.Time
	pairing      *challenge
	chat         *chatChallenge
	active       map[string]context.CancelFunc
	workers      sync.WaitGroup
	answer       func(context.Context, Request) (string, error)
	// transport makes the transport of one Run; live is the one running now.
	transport func() (Transport, error)
	live      Transport
}

func NewRuntime(root string, config Config, answer func(context.Context, Request) (string, error)) *Runtime {
	if config.ConfirmedChat {
		config.ProactiveLimit = 0
	}
	return &Runtime{
		store:     newStore(root),
		config:    config,
		status:    disabled,
		active:    make(map[string]context.CancelFunc),
		answer:    answer,
		manual:    make(chan resendRequest),
		reconnect: make(chan struct{}, 1),
		transport: config.NewTransport,
	}
}

func (r *Runtime) Enabled() bool       { return r.config.Enabled }
func (r *Runtime) ConfirmedChat() bool { return r.config.ConfirmedChat }

// RevocationFor compares this runtime's effective configuration against a
// candidate reload configuration and reports whether the old runtime must be
// disabled (and optionally unpaired) before other runtimes are prepared.
func (r *Runtime) RevocationFor(next Config) (disable, unpair bool) {
	if next.ConfirmedChat {
		next.ProactiveLimit = 0
	}
	r.mu.Lock()
	cur := r.config
	r.mu.Unlock()
	if cur.Bot != next.Bot || cur.Secret != next.Secret || cur.ConfirmedChat != next.ConfirmedChat {
		return true, true
	}
	if cur.Enabled && !next.Enabled {
		return true, false
	}
	return false, false
}

func (r *Runtime) canPair() bool { return r.config.Enabled }

func (r *Runtime) initialize(ctx context.Context) error {
	return r.store.update(ctx, func(state *installationState) error {
		credential := fingerprint(state.Key, r.config.Bot+"\x00"+r.config.Secret)
		// Domain-separate the binding across privilege levels so switching
		// modes always revokes the previous binding and pending work.
		if r.ConfirmedChat() {
			credential = fingerprint(credential, "wecom:confirmed-chat:v1")
		}
		if credential != state.Credential {
			state.Binding, state.Turns = nil, nil
			state.Credential = credential
			state.Epoch = randomToken()
			clear(state.Tasks)
			clear(state.Deliveries)
			clear(state.Approvals)
			clear(state.JobTargets)
		}
		if !r.config.Enabled {
			state.Epoch = randomToken()
			clear(state.Tasks)
			clear(state.Deliveries)
			clear(state.Approvals)
		}
		state.Enabled = r.config.Enabled
		for id, run := range state.Jobs {
			if run.State == "running" {
				run.State = "interrupted"
				state.Jobs[id] = run
			}
		}
		for id, t := range state.Tasks {
			if t.State == "running" || t.State == "pending" || t.State == "approval_wait" || t.State == "approval_ready" {
				delete(state.Approvals, t.Approval)
				if r.ConfirmedChat() {
					// The old callback is gone, even if a claim was committed
					// just before a crash. Retain its replay receipt only.
					delete(state.Tasks, id)
					delete(state.Deliveries, id)
					state.Turns = slices.DeleteFunc(state.Turns, func(turn Turn) bool { return turn.ID == id })
					continue
				}
				t.State, t.Text = "interrupted", ""
				state.Tasks[id] = t
			}
		}
		return nil
	}, nil)
}

func (r *Runtime) Run(ctx context.Context) error {
	r.mu.Lock()
	if r.blocked {
		r.mu.Unlock()
		return nil
	}
	if err := r.initialize(ctx); err != nil {
		r.mu.Unlock()
		return err
	}
	if !r.config.Enabled || r.blocked {
		r.mu.Unlock()
		return nil
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	r.lifetime, r.stopSession = ctx, stop
	r.mu.Unlock()
	if !identifier(r.config.Bot) || r.config.Secret == "" {
		r.mu.Lock()
		if !r.blocked {
			r.status = "credentials_missing"
		}
		r.mu.Unlock()
		return nil
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				r.work(workerCtx)
			}
		}
	}()
	defer func() {
		stopWorker()
		<-workerDone
		r.workers.Wait()
	}()
	defer r.reportConnection(disabled)
	for {
		_ = r.serve(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The transport is gone without being asked to, or never started.
		// Nothing is connected and nothing dials until the owner reconnects.
		r.reportConnection(unavailable)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.reconnect:
			r.reportConnection(connecting)
		}
	}
}

func (r *Runtime) reportConnection(status connectionStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked {
		return // A late connection report must not undo a stop.
	}
	r.status = status
	// A pairing challenge never outlives the connection it was requested on.
	r.pairing = nil
	if status == connected {
		r.connectedAt = time.Now()
	} else {
		r.connectedAt = time.Time{}
		r.generation, r.chat = "", nil
		for _, cancel := range r.active {
			cancel()
		}
		if !r.ConfirmedChat() {
			r.interruptDisconnectedTasks()
		}
	}
}

// Called with r.mu held. Revokes execution authority of unfinished tasks from
// the disconnected connection while leaving completed delayed deliveries intact.
func (r *Runtime) interruptDisconnectedTasks() {
	ctx, stop := context.WithTimeout(context.Background(), ackBudget)
	defer stop()
	_ = r.store.update(ctx, func(s *installationState) error {
		changed := false
		for id, t := range s.Tasks {
			switch t.State {
			case "pending", "running", "approval_wait", "approval_ready":
				delete(s.Approvals, t.Approval)
				delete(s.Deliveries, id+":approval")
				delete(s.Deliveries, id+":status")
				t.State, t.Text = "interrupted", ""
				s.Tasks[id] = t
				changed = true
			}
		}
		if !changed {
			return errNoChange
		}
		return nil
	}, nil)
}

func (r *Runtime) receive(ctx context.Context, generation string, incoming callback) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || r.status != connected || generation == "" || ctx.Err() != nil ||
		(r.generation != "" && r.generation != generation) {
		return
	}
	r.generation = generation
	now := time.Now()
	if !r.canPair() {
		return
	}
	// Pairing comes before the model, history, job triggers and delivery, and
	// is the only thing an unbound sender can reach.
	if pairRequest(incoming) && r.receivePair(ctx, generation, incoming, now) {
		return
	}
	if r.answer == nil {
		return
	}
	if r.ConfirmedChat() {
		r.receiveChat(ctx, generation, incoming, now)
		return
	}
	var verifiedCreated time.Time
	if incoming.Created > 0 {
		verifiedCreated = time.Unix(incoming.Created, 0)
	}
	t, err := r.store.admit(ctx, incoming, generation, now, verifiedCreated, r.proactiveLimit() > 0)
	if err == nil && t.State == "clear" {
		for _, cancel := range r.active {
			cancel()
		}
	}
}

// deliver hands the sink what is due on this connection, one durable attempt
// per write. A sink error wrapping ErrNotWritten says the write never left;
// any other error leaves the attempt uncertain.
func (r *Runtime) deliver(ctx context.Context, generation string, write func(Outbound) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Only the live connection is handed anything: a transport that lost its
	// connection, or another one's generation, cannot take it over.
	if r.blocked || r.status != connected || generation == "" ||
		(r.generation != "" && r.generation != generation) {
		return
	}
	r.generation = generation
	now := time.Now()
	if r.pairing != nil {
		r.writePairing(ctx, generation, write)
	}
	if r.chat != nil {
		r.writeChallenge(ctx, generation, write)
	}
	if err := r.store.reconcileDeliveries(ctx, generation, now); err != nil {
		return
	}
	select {
	case manual := <-r.manual:
		err := errScope
		if manual.generation == generation {
			err = r.writeDelivery(manual.ctx, manual.task, generation, now, &manual.retry, write)
		}
		manual.result <- err
	default:
	}
	var deliveries []string
	if err := r.store.view(ctx, func(state *installationState) error {
		deliveries = pendingDeliveries(state, generation, now, r.proactiveLimit() > 0)
		return nil
	}); err == nil {
		for _, id := range deliveries {
			err := r.writeDelivery(ctx, id, generation, now, nil, write)
			if err == nil || errors.Is(err, errState) {
				break
			}
			if errors.Is(err, errScope) || errors.Is(err, errFrame) || errors.Is(err, ErrNotWritten) || errors.Is(err, errTransientDelivery) {
				continue
			}
			break
		}
	}
}

func (r *Runtime) work(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now, generation := time.Now(), r.generation
	if generation == "" {
		_ = r.store.reconcileDeliveries(ctx, "", now)
	}
	if now.Sub(r.lastRecovery) >= time.Second {
		r.lastRecovery = now
		r.recoverJobs(ctx, now)
	}
	if err := r.store.maintain(ctx, generation, now, r.proactiveLimit() > 0); err != nil {
		return
	}
	// Chat tasks start only on the live callback, never via the background queue.
	// Never start or resume tasks while disconnected or blocked.
	if r.ConfirmedChat() || r.blocked || r.status != connected || generation == "" {
		return
	}
	var pendingTask task
	var request Request
	err := r.store.view(ctx, func(state *installationState) error {
		for _, t := range state.Tasks {
			if t.Generation != generation {
				continue
			}
			if (t.State == "pending" || t.State == "approval_ready") && state.authorized(t.Scope) &&
				(pendingTask.ID == "" || t.Created.Before(pendingTask.Created)) {
				pendingTask = t
			}
		}
		if pendingTask.ID != "" {
			request = state.requestFor(pendingTask, now)
		}
		return nil
	})
	if err != nil {
		return
	}
	if pendingTask.ID == "" || len(r.active) > 0 {
		return
	}
	_ = r.store.startTaskForGeneration(ctx, pendingTask.ID, generation, now, func(t task) error {
		r.launch(ctx, request, t.Created.Add(time.Hour))
		return nil
	})
}

func (state *installationState) requestFor(t task, now time.Time) Request {
	req := Request{ID: t.ID, Text: t.Text, Approval: t.Approval, Conversation: state.conversation(t)}
	for _, turn := range state.Turns {
		if now.Before(turn.At.Add(24*time.Hour)) && turn.ID != t.ID && (turn.Role == "assistant" || !turn.At.After(t.Created)) {
			req.History = append(req.History, turn)
		}
	}
	return req
}

// Called under r.mu, only after the running claim is durable.
func (r *Runtime) launch(ctx context.Context, request Request, deadline time.Time) {
	taskCtx, cancel := context.WithDeadline(ctx, deadline)
	r.active[request.ID] = cancel
	r.workers.Add(1)
	go r.runTask(taskCtx, request.ID, request, cancel)
}

func (r *Runtime) runTask(ctx context.Context, id string, request Request, cancel context.CancelFunc) {
	defer r.workers.Done()
	defer cancel()
	defer func() {
		r.mu.Lock()
		delete(r.active, id)
		r.mu.Unlock()
	}()
	var answer string
	err := ctx.Err()
	if err == nil && r.ConfirmedChat() {
		err = r.CheckChat(ctx, request)
	}
	if err == nil && !r.ConfirmedChat() {
		err = r.checkOwnerRun(ctx, request, nil)
	}
	if err == nil {
		answer, err = r.answer(ctx, request)
	}
	if err == nil && strings.TrimSpace(answer) != "" {
		err = r.store.complete(ctx, id, answer, time.Now(), r.proactiveLimit())
		if err == nil {
			return
		}
	}
	// A model timeout cancels ctx. Still retire this specific running task;
	// never resurrect work removed or stopped in the meantime.
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), ackBudget)
	defer stop()
	_ = r.store.update(cleanup, func(state *installationState) error {
		t, ok := state.Tasks[id]
		if ok && t.State == "running" {
			t.State = "failed"
			state.Tasks[id] = t
		}
		return nil
	}, nil)
}

func (r *Runtime) View(ctx context.Context) (Status, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := Status{
		Connection:      string(r.status),
		ConfirmedChat:   r.ConfirmedChat(),
		DelayedDelivery: r.DelayedDeliveryAvailable(),
	}
	err := r.store.view(ctx, func(state *installationState) error {
		result.Bound = state.Binding != nil
		if b := state.Binding; b != nil {
			result.Owner = &Owner{Bot: b.Bot, User: b.User, Organization: b.Organization}
		}
		if r.status == connected && state.Enabled {
			result.Connection = "unpaired"
			if state.Binding != nil && r.canPair() {
				result.Connection = "ready"
			}
		}
		if p := r.pairing; state.Binding == nil && p.live(time.Now(), r.generation) && p.validated {
			c := p.candidate
			result.Candidate = &Candidate{ID: c.ID, Bot: c.Bot, User: c.User, Organization: c.Organization}
			result.Connection = "awaiting_confirmation"
		}
		if !r.ConfirmedChat() && state.Enabled && state.Binding != nil && state.Binding.Eligible && r.proactiveLimit() > 0 {
			result.JobTarget = "wecom:" + state.Binding.Handle
		}
		for _, run := range state.Jobs {
			if state.authorized(run.Scope) {
				d := state.Deliveries[run.ID]
				result.Tasks = append(result.Tasks, r.describeDelivery(state, run.ID, run.State, d))
			}
		}
		for id, p := range state.Approvals {
			_, t, ok := state.matchApproval(id)
			if ok && t.State == "approval_wait" && time.Now().Before(p.Record.ExpiresAt) {
				result.Approvals = append(result.Approvals, ApprovalView{ID: id, Tool: p.Record.ToolName, Summary: p.Record.ActionSummaryRedacted, Expires: p.Record.ExpiresAt})
			}
		}
		for id, t := range state.Tasks {
			d := state.Deliveries[id]
			result.Tasks = append(result.Tasks, r.describeDelivery(state, id, t.State, d))
		}
		return nil
	})
	sort.Slice(result.Tasks, func(i, j int) bool { return result.Tasks[i].ID < result.Tasks[j].ID })
	sort.Slice(result.Approvals, func(i, j int) bool { return result.Approvals[i].Expires.Before(result.Approvals[j].Expires) })
	return result, err
}

func (r *Runtime) describeDelivery(state *installationState, id, status string, d delivery) TaskStatus {
	view := TaskStatus{ID: id, State: status, Delivery: d.State, DuplicateRisk: d.DuplicateRisk}
	if r.status == connected && r.proactiveLimit() > 0 && d.State == "unknown" &&
		state.authorized(d.Scope) && state.Binding.Eligible && !d.ManualSpent &&
		time.Now().Before(d.Expires) && d.Content != "" {
		view.Resend = &ResendView{Final: d.Final, Part: d.AcceptedParts + 1, Destination: state.Binding.User}
	}
	return view
}

func (r *Runtime) Control(ctx context.Context, action, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.store.update(ctx, func(state *installationState) error {
		switch action {
		case "unpair":
			state.Binding = nil
			state.Epoch = randomToken()
			clear(state.JobTargets)
			fallthrough
		case "clear":
			state.Turns = nil
			clear(state.Tasks)
			clear(state.Deliveries)
			clear(state.Approvals)
		case "stop":
			t, ok := state.Tasks[id]
			if !ok || !state.authorized(t.Scope) {
				for key, run := range state.Jobs {
					if run.ID == id && state.authorized(run.Scope) {
						run.State = "stopped"
						state.Jobs[key] = run
						delete(state.Deliveries, id)
						return nil
					}
				}
				return errScope
			}
			delete(state.Approvals, t.Approval)
			t.Text, t.State = "", "stopped"
			state.Tasks[id] = t
			delete(state.Deliveries, id)
			delete(state.Deliveries, id+":status")
			delete(state.Deliveries, id+":approval")
		default:
			return errors.New("invalid WeCom control")
		}
		return nil
	}, nil)
	if err != nil {
		return err
	}
	r.pairing, r.chat = nil, nil
	for taskID, cancel := range r.active {
		if action != "stop" || id == taskID {
			cancel()
		}
	}
	return nil
}

func HasState(root string) bool {
	if _, err := os.Stat(filepath.Join(root, "wecom.json")); !errors.Is(err, os.ErrNotExist) {
		return true
	}
	return false
}

func (r *Runtime) proactiveLimit() int {
	if r.ConfirmedChat() || !r.config.Enabled || r.config.ProactiveLimit < 64 || r.config.ProactiveLimit > passiveLimit {
		return 0
	}
	return r.config.ProactiveLimit
}

func (r *Runtime) Resend(ctx context.Context, task, final string, part int) error {
	r.mu.Lock()
	generation := r.generation
	ready := r.status == connected && generation != "" && r.proactiveLimit() > 0
	r.mu.Unlock()
	if !ready {
		return errScope
	}
	ctx, cancel := context.WithTimeout(ctx, ackBudget)
	defer cancel()
	request := resendRequest{ctx: ctx, task: task, generation: generation, retry: resend{final: final, part: part}, result: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r.manual <- request:
	}
	return <-request.result
}

// StartAction fences the actual synchronous host operation.
func (r *Runtime) StartAction(ctx context.Context, request Request, start func() error) error {
	if r.ConfirmedChat() {
		return errScope
	}
	return r.checkOwnerRun(ctx, request, start)
}

func (r *Runtime) checkOwnerRun(ctx context.Context, request Request, start func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.checkRunning(ctx, request, start)
}

func (r *Runtime) checkRunning(ctx context.Context, request Request, start func() error) error {
	return r.store.access(ctx, func(state *installationState) error {
		t, ok := state.Tasks[request.ID]
		if r.blocked || r.status != connected || r.generation == "" || !ok || t.Generation != r.generation {
			return errScope
		}
		if !r.ConfirmedChat() && r.active[request.ID] == nil {
			return errScope
		}
		if r.ConfirmedChat() && !time.Now().Before(t.Created.Add(ackBudget)) {
			return errScope
		}
		if t.State != "running" || !state.authorized(t.Scope) ||
			state.conversation(t) != request.Conversation || !time.Now().Before(t.Created.Add(time.Hour)) {
			return errScope
		}
		return nil
	}, start, false)
}

func (r *Runtime) DelayedDeliveryAvailable() bool { return r.proactiveLimit() > 0 }

func (r *Runtime) Reconnect(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() != nil || r.blocked {
		return errScope
	}
	switch r.status {
	case displaced, rejected:
		// The same connection's transport dials again; no second one is made.
		if r.live == nil {
			return errScope
		}
		r.live.Reconnect()
		return nil
	case unavailable:
		select {
		case r.reconnect <- struct{}{}:
			return nil
		default:
		}
	}
	return errScope
}

func (r *Runtime) Disable(ctx context.Context, unpair bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.store.setEnabled(ctx, false, unpair); err != nil {
		r.stopLocked()
		return err
	}
	r.stopLocked()
	return nil
}

func (r *Runtime) stopLocked() {
	r.blocked = true
	r.status, r.generation, r.pairing, r.chat = disabled, "", nil, nil
	r.connectedAt = time.Time{}
	if r.stopSession != nil {
		r.stopSession()
	}
	for _, cancel := range r.active {
		cancel()
	}
}
