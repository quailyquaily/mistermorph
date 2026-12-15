package wecom

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/livesend"
)

// Config is supplied by the managed server. FreshnessVerified is a deployment
// attestation for authenticated create_time and bot-scoped user identity.
type Config struct {
	Console                    *ConsoleBridge `json:"-"`
	OwnerSuspended             bool           // Missing security policy: keep the binding but never open a socket.
	MemoryAvailable            bool           // Separate per-binding, authenticated Console opt-in.
	Bot, Secret                string
	Enabled, FreshnessVerified bool
	ConfirmedChat              bool   // Opt-in challenge/response with no tools or proactive sends.
	ConfirmedOwner             bool   // Per-request proof unless using separate hands-free policy.
	HandsFree                  bool   // Paired private text; Console tasks need separate owner consent.
	HandsFreeMac               bool   // Separate deployment attestation for authenticated send times.
	WebShortcuts               bool   // Opt-in public release reads and separately challenged Chrome pages.
	HandsFreeShareID           string // Fingerprint of the explicitly shared file versions, or empty.
	ProactiveLimit             int
	Heartbeat                  bool
	// Pure, local selection for hands-free chat and fixed public lookups only.
	// Returning zero keeps the short callback window. Never used for Chrome.
	PrivateReplyTimeout func(string) time.Duration `json:"-"`
	// Managed owner tasks supply a read-only probe of their actual tool registry.
	OwnerAccess func(*Runtime) *OwnerAccess `json:"-"`
}

type Request struct {
	console                bool
	ID, Conversation, Text string
	Approval               string
	History                []Turn
	PreviousRelease        string `json:"-"` // Fixed public repo only; never a transcript or a grant.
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

// OwnerAccess describes the tools offered after confirmation, not permission to
// execute a command. Empty workspace means no reads. A nil view is unknown,
// never an assertion that all tools are off.
type OwnerAccess struct {
	Workspace string   `json:"workspace"`
	Commands  bool     `json:"commands"`
	Peers     []string `json:"peers"`
}

type Status struct {
	Console           *ConsoleAccess `json:"persistent_console,omitempty"`
	Memory            *MemoryAccess  `json:"memory,omitempty"`
	Connection        string         `json:"connection"`
	Candidate         *Candidate     `json:"candidate,omitempty"`
	Approvals         []ApprovalView `json:"approvals,omitempty"`
	Tasks             []TaskStatus   `json:"tasks,omitempty"`
	FreshnessVerified bool           `json:"freshness_verified"`
	ConfirmedChat     bool           `json:"confirmed_chat"`
	ConfirmedOwner    bool           `json:"confirmed_owner"`
	HandsFree         bool           `json:"hands_free"`
	HandsFreeMac      bool           `json:"hands_free_mac"`
	HandsFreeFiles    bool           `json:"hands_free_files"`
	WebShortcuts      bool           `json:"web_shortcuts"`
	DelayedDelivery   bool           `json:"delayed_delivery"`
	OwnerAccess       *OwnerAccess   `json:"owner_access,omitempty"`
	JobTarget         string         `json:"job_target,omitempty"`
	Bound             bool           `json:"bound"`
}

type resendRequest struct {
	ctx              context.Context
	task, generation string
	retry            resend
	result           chan error
}

type Runtime struct {
	// Admission closes before acquiring mu. Only a new runtime can reopen it.
	ownerSuspended atomic.Bool

	console      *consoleConsent
	consoleNonce string
	dialog       dialog // volatile, guarded by mu
	blocked      bool   // Teardown completed under mu.
	stopSession  context.CancelFunc
	reconnect    chan struct{}
	jobs         JobOptions
	lifetime     context.Context
	lastRecovery time.Time
	peer         PeerOptions
	manual       chan resendRequest
	store        *store
	config       Config
	mu           sync.Mutex
	status       connectionStatus
	generation   string
	connectedAt  time.Time
	pairing      *challenge
	chat         *chatChallenge
	quickReply   *privateReply
	owner        *ownerGrant // volatile; guarded by store.mu
	active       map[string]context.CancelFunc
	workers      sync.WaitGroup
	answer       func(context.Context, Request) (string, error)
	dial         func(context.Context) (socket, error)
}

func NewRuntime(root string, config Config, answer func(context.Context, Request) (string, error)) *Runtime {
	// The restrictive mode always wins, even if a legacy pilot flag is set.
	if config.ConfirmedChat {
		config.ConfirmedOwner = false
	}
	// A half-configured shortcut mode must not fall back to the legacy
	// timestamp pilot with broader integrations.
	if config.HandsFree {
		config.FreshnessVerified = false
	}
	config.HandsFree = config.HandsFree && config.ConfirmedOwner
	config.HandsFreeMac = config.HandsFree && config.HandsFreeMac
	config.WebShortcuts = config.HandsFree && config.WebShortcuts
	if !config.HandsFreeMac {
		config.HandsFreeShareID = ""
	}
	if config.HandsFree {
		config.ProactiveLimit, config.Heartbeat = 0, false
	}
	if config.ConfirmedChat || config.ConfirmedOwner {
		config.FreshnessVerified = false
	}
	return &Runtime{store: newStore(root), config: config, status: disabled, active: make(map[string]context.CancelFunc), answer: answer, manual: make(chan resendRequest), reconnect: make(chan struct{}, 1)}
}

func (r *Runtime) ConfirmedChat() bool { return r.config.ConfirmedChat }

func (r *Runtime) canPair() bool { return r.config.FreshnessVerified || r.liveOnly() }

func (r *Runtime) initialize(ctx context.Context) error {
	var saved *consoleConsent
	err := r.store.update(ctx, func(state *installationState) error {
		credential := fingerprint(state.Key, r.config.Bot+"\x00"+r.config.Secret)
		// Domain-separate the binding, including on downgrade to a binary
		// that knows only the original credential fingerprint. Never inherit
		// a binding, conversation or pending work across privilege levels.
		// The v2 hands-free bindings predate explicit consent for undated
		// text. Never reuse one, including when Mac actions are disabled.
		if r.ConfirmedChat() {
			credential = fingerprint(credential, "wecom:confirmed-chat:v1")
		} else if r.HandsFreeFiles() {
			credential = fingerprint(credential, "wecom:shortcuts-files:v3:"+r.config.HandsFreeShareID)
		} else if r.HandsFreeMac() {
			credential = fingerprint(credential, "wecom:shortcuts:v3")
		} else if r.HandsFree() {
			credential = fingerprint(credential, "wecom:direct-chat:v3")
		} else if r.ConfirmedOwner() {
			credential = fingerprint(credential, "wecom:confirmed-owner:v1")
		}
		if r.WebShortcuts() {
			credential = fingerprint(credential, "wecom:public-morph-chrome:v1")
		}
		if credential != state.Credential {
			state.Binding, state.Turns = nil, nil
			state.Credential = credential
			state.Epoch = randomToken()
			clear(state.Tasks)
			clear(state.Deliveries)
			state.purgeAsks("")
			clear(state.Approvals)
		}
		if state.Binding != nil && (!r.config.Enabled || !r.config.MemoryAvailable || !r.HandsFree()) {
			state.Binding.memoryConsent = ""
		} else if state.Binding != nil {
			saved = state.Binding.direct
		}
		if !r.config.Enabled || !r.canPair() {
			state.Epoch = randomToken()
			clear(state.Tasks)
			clear(state.Deliveries)
			state.purgeAsks("")
			clear(state.Approvals)
		}
		state.Enabled = r.config.Enabled
		for id, run := range state.Jobs {
			if run.State == "running" {
				run.State = "interrupted"
				state.Jobs[id] = run
			}
		}
		for id, ask := range state.Asks {
			if ask.State == "synthesizing" {
				ask.State, ask.Lease = "recover", ""
				state.Asks[id] = ask
			}
		}
		for id, t := range state.Tasks {
			if t.State == "reply_pending" || t.State == "running" || t.State == "pending" || t.State == "approval_wait" || t.State == "approval_ready" || (r.ConfirmedOwner() && t.State == "peer_wait") {
				delete(state.Approvals, t.Approval)
				if r.ConfirmedOwner() {
					state.purgeAsks(id)
					delete(state.Deliveries, id+":approval")
					delete(state.Deliveries, id+":status")
				}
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
	if err == nil {
		// A preference is not a live grant. Do not downgrade a saved direct
		// request into a shortcut when the Console cannot run it safely.
		r.console, r.consoleNonce = nil, ""
		if r.config.OwnerSuspended || (saved != nil && !r.bridgeAvailable()) {
			r.suspendOwnerLocked()
		} else if saved != nil {
			r.console = saved
			slog.Info("wecom_direct_access_restored")
		}
	}
	return err
}

func (r *Runtime) Run(ctx context.Context) error {
	r.mu.Lock()
	if r.blocked || r.OwnerSuspended() {
		r.mu.Unlock()
		return nil
	}
	if err := r.initialize(ctx); err != nil {
		r.mu.Unlock()
		return err
	}
	if !r.config.Enabled || r.blocked || r.OwnerSuspended() {
		r.mu.Unlock()
		return nil
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	r.lifetime, r.stopSession = ctx, stop
	r.mu.Unlock()
	defer livesend.Register("wecom", r)()
	if !identifier(r.config.Bot) || r.config.Secret == "" {
		r.mu.Lock()
		if !r.blocked {
			r.status = "credentials_missing"
		}
		r.mu.Unlock()
		return nil
	}
	if r.peer.Node != nil && r.proactiveLimit() > 0 {
		r.peer.Node.SetWeComRoutes(agentlink.WeComRoutes{Receive: r.receivePeer, Dispatch: r.dispatchPeer, Failed: r.failPeer})
		defer r.peer.Node.SetWeComRoutes(agentlink.WeComRoutes{})
	}
	c := connection{bot: r.config.Bot, secret: r.config.Secret, dial: r.dial, tick: r.tick, reconnect: r.reconnect}
	c.acknowledge = func(ctx context.Context, generation string, ack frame) {
		_ = r.store.settle(ctx, generation, ack, time.Now())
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
	return c.run(ctx, r.reportConnection, func(generation string, callback callback) {
		r.receive(ctx, generation, callback)
	})
}

func (r *Runtime) reportConnection(status connectionStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || r.OwnerSuspended() {
		return // A late connection report must not undo a stop or rotate the switch.
	}
	r.status = status
	if status == connected {
		r.connectedAt = time.Now()
	} else {
		r.connectedAt = time.Time{}
		r.consoleNonce = "" // never reuse a browser decision or task across connections
		r.dialog = dialog{}
		r.generation, r.pairing, r.chat, r.quickReply = "", nil, nil, nil
		if r.liveOnly() {
			for _, cancel := range r.active {
				cancel()
			}
		}
		if r.ConfirmedOwner() {
			r.interruptOwner()
		}
	}
}

func (r *Runtime) receive(ctx context.Context, generation string, incoming callback) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || r.OwnerSuspended() || r.status != connected || generation == "" || ctx.Err() != nil ||
		(r.generation != "" && r.generation != generation) {
		return
	}
	r.generation = generation
	now := time.Now()
	if r.pairing != nil && now.Before(r.pairing.expires) {
		r.pairing.observe(now, generation, incoming)
	}
	if !r.canPair() || r.answer == nil {
		return
	}
	if r.liveOnly() {
		r.receiveChat(ctx, generation, incoming, now)
		return
	}
	t, err := r.store.admit(ctx, incoming, generation, now, time.Unix(incoming.Created, 0), r.proactiveLimit() > 0)
	if err == nil && t.State == "clear" {
		for _, cancel := range r.active {
			cancel()
		}
	}
}

func (r *Runtime) tick(ctx context.Context, generation string, write func(frame) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || r.OwnerSuspended() {
		return
	}
	r.generation = generation
	now := time.Now()
	if r.HandsFree() {
		if r.WebShortcuts() && r.chat != nil {
			r.writeChallenge(ctx, generation, write)
		}
		r.writePrivateReply(ctx, generation, write)
		return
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
	}); err == nil && len(deliveries) > 0 {
		_ = r.writeDelivery(ctx, deliveries[0], generation, now, nil, write)
	}
}

func (r *Runtime) work(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now, generation := time.Now(), r.generation
	if generation == "" {
		_ = r.store.reconcileDeliveries(ctx, "", now)
	}
	r.advancePeer(ctx, now)
	if now.Sub(r.lastRecovery) >= time.Second {
		r.lastRecovery = now
		r.recoverJobs(ctx, now)
		r.retirePeerAsks(ctx, now)
	}
	if err := r.store.maintain(ctx, generation, now, r.proactiveLimit() > 0); err != nil {
		return
	}
	// Chat and shortcut tasks start only on the live callback, never
	// via the background queue (including during restart or reconnect).
	if r.ConfirmedChat() || r.HandsFree() {
		return
	}
	var pendingTask task
	var request Request
	err := r.store.view(ctx, func(state *installationState) error {
		for _, t := range state.Tasks {
			if r.ConfirmedOwner() && !r.canResumeOwner(state, t, now) {
				continue
			}
			if (t.State == "pending" || t.State == "approval_ready") && state.authorized(t.Scope) &&
				(pendingTask.ID == "" || t.Created.Before(pendingTask.Created)) {
				pendingTask = t
			}
		}
		if pendingTask.ID != "" {
			request = state.requestFor(pendingTask, now)
			if r.ConfirmedOwner() {
				request.History = nil
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	if pendingTask.ID == "" || len(r.active) > 0 {
		return
	}
	_ = r.store.startTask(ctx, pendingTask.ID, now, func(t task) error {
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
	if err == nil && r.ConfirmedOwner() {
		err = r.checkOwnerRun(ctx, request, nil)
		if err == nil && r.OwnerSuspended() {
			err = errScope
		}
	}
	if err == nil {
		if request.console {
			answer, err = r.config.Console.Run(ctx, r, request)
		} else {
			answer, err = r.answer(ctx, request)
		}
	}
	if err == nil && strings.TrimSpace(answer) != "" {
		if r.HandsFree() {
			err = r.finishPrivate(ctx, request, answer)
		} else {
			err = r.store.complete(ctx, id, answer, time.Now(), r.proactiveLimit())
		}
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
			if r.OwnerSuspended() {
				t.State = "interrupted"
			}
			state.Tasks[id] = t
		}
		return nil
	}, nil)
}

// Resolve outside the session and store locks: a workspace may need filesystem
// checks. The probe uses the same reader and paths as this runtime's tasks.
func (r *Runtime) ownerAccess() *OwnerAccess {
	if !r.ConfirmedOwner() || !r.config.Enabled || r.config.OwnerAccess == nil {
		return nil
	}
	return r.config.OwnerAccess(r)
}

func (r *Runtime) View(ctx context.Context) (Status, error) {
	access := r.ownerAccess()
	r.mu.Lock()
	defer r.mu.Unlock()
	result := Status{
		Connection: string(r.status), FreshnessVerified: r.config.FreshnessVerified,
		ConfirmedChat: r.ConfirmedChat(), ConfirmedOwner: r.ConfirmedOwner(), HandsFree: r.HandsFree(), HandsFreeMac: r.HandsFreeMac(), HandsFreeFiles: r.HandsFreeFiles(), WebShortcuts: r.WebShortcuts(),
		DelayedDelivery: r.DelayedDeliveryAvailable(), OwnerAccess: access,
	}
	err := r.store.view(ctx, func(state *installationState) error {
		result.Bound = state.Binding != nil
		// Even without a working owner policy the signed-in owner can revoke
		// an existing preference. Never offer a new grant in that state.
		if result.Bound && r.HandsFree() && ((r.config.MemoryAvailable && access != nil) || state.Binding.direct != nil) {
			result.Memory = state.memoryAccess()
			result.Console = r.consoleAccess(state)
		}
		if r.status == connected && state.Enabled {
			result.Connection = "unpaired"
			if state.Binding != nil && r.canPair() {
				result.Connection = "ready"
			}
		}
		if p := r.pairing; p != nil && p.candidate != nil && time.Now().Before(p.expires) {
			c := p.candidate
			result.Candidate = &Candidate{ID: c.ID, Bot: c.Bot, User: c.User, Organization: c.Organization}
			result.Connection = "awaiting_confirmation"
		}
		if !r.ConfirmedOwner() && state.Enabled && state.Binding != nil && state.Binding.Eligible && r.proactiveLimit() > 0 {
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

func (r *Runtime) BeginPairing(ctx context.Context) (string, error) {
	if r.ConfirmedOwner() && r.ownerAccess() == nil {
		return "", errPairing
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status != connected || r.generation == "" || !r.canPair() {
		return "", errPairing
	}
	err := r.store.view(ctx, func(state *installationState) error {
		if !state.Enabled || state.Binding != nil {
			return errPairing
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var code string
	r.pairing, code = newChallenge(time.Now())
	return code, nil
}

// Confirm binds consent to this exact candidate. Neither a saved mode nor
// echoing the status from an older Console accepts undated private text.
func (r *Runtime) Confirm(ctx context.Context, expected Candidate, acceptUndatedChat bool) error {
	return r.ConfirmAccess(ctx, expected, acceptUndatedChat, false)
}

// Older clients cannot grant permissions they never displayed.
func (r *Runtime) ConfirmAccess(ctx context.Context, expected Candidate, acceptUndatedChat, acceptWeb bool) error {
	if acceptWeb != r.WebShortcuts() || acceptUndatedChat != r.HandsFree() || (r.ConfirmedOwner() && r.ownerAccess() == nil) {
		return errPairing
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pairing == nil || r.status != connected {
		return errPairing
	}
	now := time.Now()
	owner, err := r.pairing.confirm(now, candidate{
		ID: expected.ID, Bot: expected.Bot, User: expected.User,
		Organization: expected.Organization, Generation: r.generation,
	}, r.generation, r.canPair())
	if err != nil {
		return err
	}
	r.pairing = nil
	return r.store.bind(ctx, owner, now)
}

func (r *Runtime) Control(ctx context.Context, action, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var retained *consoleConsent
	err := r.store.update(ctx, func(state *installationState) error {
		switch action {
		case "unpair":
			state.Binding = nil
			state.Epoch = randomToken()
			fallthrough
		case "clear":
			// Start a clean conversation without altering owner permissions.
			if state.Binding != nil && state.Binding.direct != nil {
				state.Binding.direct.Topic = randomToken()
				retained = state.Binding.direct
			}
			state.Turns = nil
			clear(state.Tasks)
			clear(state.Deliveries)
			state.purgeAsks("")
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
			state.purgeAsks(id)
		default:
			return errors.New("invalid WeCom control")
		}
		return nil
	}, nil)
	if err != nil {
		return err
	}
	r.pairing, r.chat = nil, nil
	if action == "clear" || action == "unpair" {
		if r.console != nil || r.blocked {
			slog.Info("wecom_direct_control", "action", action)
		}
		if !r.blocked {
			r.console = retained
		}
		r.consoleNonce = ""
		r.dialog = dialog{}
	}
	if r.HandsFree() && r.owner != nil && (action != "stop" || id == r.owner.id) {
		r.interruptOwner()
	}
	if r.quickReply != nil && (action != "stop" || id == r.quickReply.id) {
		r.quickReply = nil
	}
	for taskID, cancel := range r.active {
		if action != "stop" || id == taskID {
			cancel()
		}
	}
	return nil
}

func HasState(root string) bool {
	for _, name := range []string{"wecom.json", "wecom.revision"} {
		if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func (r *Runtime) proactiveLimit() int {
	if (r.ConfirmedOwner() && !r.config.Enabled) || (!r.config.FreshnessVerified && !r.ConfirmedOwner()) || r.config.ProactiveLimit < 64 || r.config.ProactiveLimit > 20480 {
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

// StartAction fences the actual process start or synchronous host operation.
func (r *Runtime) StartAction(ctx context.Context, request Request, start func() error) error {
	if r.HandsFree() {
		return errScope
	}
	return r.checkOwnerRun(ctx, request, start)
}

func (r *Runtime) checkOwnerRun(ctx context.Context, request Request, start func() error) error {
	if r.ConfirmedOwner() {
		r.mu.Lock()
		defer r.mu.Unlock()
	} else if !r.config.FreshnessVerified {
		return errScope
	}
	return r.checkRunning(ctx, request, start)
}

func (r *Runtime) checkRunning(ctx context.Context, request Request, start func() error) error {
	return r.store.access(ctx, func(state *installationState) error {
		t, ok := state.Tasks[request.ID]
		if r.ConfirmedOwner() && (r.active[request.ID] == nil || r.blocked || r.status != connected || r.generation == "" || t.Generation != r.generation ||
			!r.ownerRequest(state, t, request)) {
			return errScope
		}
		if r.ConfirmedChat() && (r.status != connected || r.blocked || r.generation == "" || t.Generation != r.generation || !time.Now().Before(t.Created.Add(ackBudget))) {
			return errScope
		}
		if !ok || t.State != "running" || !state.authorized(t.Scope) ||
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
	if ctx.Err() != nil || (r.status != displaced && r.status != rejected) {
		return errScope
	}
	select {
	case r.reconnect <- struct{}{}:
		return nil
	default:
		return errScope
	}
}

func (r *Runtime) Disable(ctx context.Context, unpair bool) error {
	if r.ConfirmedOwner() {
		r.ownerSuspended.Store(true)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.store.setEnabled(ctx, false, unpair); err != nil {
		if r.ConfirmedOwner() {
			r.suspendOwnerLocked()
		}
		return err
	}
	if r.console != nil {
		slog.Info("wecom_direct_control", "action", "disable_channel")
	}
	r.stopLocked()
	return nil
}

// OwnerSuspended is a lock-free veto, not a grant. Console also checks it
// under its own store lock, where taking the channel locks would deadlock.
func (r *Runtime) OwnerSuspended() bool { return r.ownerSuspended.Load() }

// SuspendOwner fences this runtime permanently, without deleting the sealed
// choice. Only a freshly validated runtime may use that choice again.
func (r *Runtime) SuspendOwner() {
	if !r.ConfirmedOwner() {
		return
	}
	// receive and StartConsole may already hold mu while waiting for I/O.
	r.ownerSuspended.Store(true)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.suspendOwnerLocked()
}

func (r *Runtime) suspendOwnerLocked() {
	r.ownerSuspended.Store(true) // also called during initialization
	if !r.blocked {
		slog.Info("wecom_owner_suspended", "reason", "security_policy")
		r.stopLocked()
	}
}

func (r *Runtime) stopLocked() {
	r.blocked = true
	r.console, r.consoleNonce = nil, ""
	r.dialog = dialog{}
	r.status, r.generation, r.pairing, r.chat, r.quickReply = disabled, "", nil, nil, nil
	r.connectedAt = time.Time{}
	if r.stopSession != nil {
		r.stopSession()
	}
	for _, cancel := range r.active {
		cancel()
	}
	if r.ConfirmedOwner() {
		r.interruptOwner()
	}
}
