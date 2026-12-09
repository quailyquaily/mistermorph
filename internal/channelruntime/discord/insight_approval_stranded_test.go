package discord

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

// insightFlakyApprovalStore fails Get once when armed: a transient read error of the approvals file.
type insightFlakyApprovalStore struct {
	guard.ApprovalStore
	failGet atomic.Bool
}

func (s *insightFlakyApprovalStore) Get(ctx context.Context, id string) (guard.ApprovalRecord, bool, error) {
	if s.failGet.CompareAndSwap(true, false) {
		return guard.ApprovalRecord{}, false, errors.New("approvals file is locked")
	}
	return s.ApprovalStore.Get(ctx, id)
}

type insightApprovalFixture struct {
	manager    *discordApprovalManager
	api        *fakeDiscordAPI
	store      *daemonruntime.MemoryStore
	approvals  *insightFlakyApprovalStore
	guard      *guard.Guard
	job        discordJob
	approvalID string
	taskID     string
}

// newInsightApprovalFixture is a task that reached "pending approval" the way the runner leaves it:
// the task record is pending with the approval ID, and the job is registered with the manager.
func newInsightApprovalFixture(t *testing.T, runnerCtx context.Context) *insightApprovalFixture {
	t.Helper()
	root := t.TempDir()
	base, err := guard.NewFileApprovalStore(filepath.Join(root, "approvals.json"), filepath.Join(root, "locks"))
	if err != nil {
		t.Fatalf("NewFileApprovalStore() error = %v", err)
	}
	const taskID = "task_discord_insight"
	approvalID, err := base.Create(context.Background(), guard.ApprovalRecord{
		ID: "apr_discord_insight", RunID: taskID, ExpiresAt: time.Now().UTC().Add(time.Hour),
		ActionType: guard.ActionToolCallPre, ToolName: "bash", ActionHash: "hash",
		RiskLevel: guard.RiskHigh, Decision: guard.DecisionRequireApproval, ActionSummaryRedacted: "ToolCallPre tool=bash",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	flaky := &insightFlakyApprovalStore{ApprovalStore: base}
	g := guard.New(guard.Config{Enabled: true, Approvals: guard.ApprovalsConfig{Enabled: true}}, nil, flaky)
	generations := runtimecore.NewStaticRuntimeGenerationManager(runtimecore.ChannelRuntimeBundle{
		TaskRuntime: &taskruntime.Runtime{SharedGuard: g},
	}, nil)
	lease, err := generations.Capture()
	if err != nil {
		t.Fatalf("Capture() error = %v", err)
	}
	store := daemonruntime.NewMemoryStore(8)
	pendingAt := time.Now().UTC()
	if err := store.Upsert(daemonruntime.TaskInfo{
		ID: taskID, Status: daemonruntime.TaskPending, CreatedAt: pendingAt, PendingAt: &pendingAt,
		ApprovalRequestID: approvalID, Result: map[string]any{"status": "pending"},
	}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	api := &fakeDiscordAPI{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	manager := newDiscordApprovalManager(api, nil, store, generations, runnerCtx, logger)
	manager.runner = runtimecore.NewConversationRunner(runnerCtx, make(chan struct{}, 1), 1,
		func(context.Context, string, discordJob) {}, runtimecore.ConversationRunnerOptions[string, discordJob]{})
	job := discordJob{TaskID: taskID, ConversationKey: "discord:300", ChannelID: "300", MessageID: "301", Generation: lease}
	if err := manager.register(approvalID, job); err != nil {
		t.Fatalf("register() error = %v", err)
	}
	t.Cleanup(manager.close)
	return &insightApprovalFixture{manager: manager, api: api, store: store, approvals: flaky, guard: g, job: job, approvalID: approvalID, taskID: taskID}
}

// stranded reports a task that can never leave "pending": the record still waits for the approval,
// but the manager no longer holds its handle, so no later Approve, Deny or expiry can reach it.
func (f *insightApprovalFixture) stranded(t *testing.T) bool {
	t.Helper()
	task, ok := f.store.Get(f.taskID)
	if !ok {
		t.Fatal("task record is gone")
	}
	_, registered := f.manager.pending.Get(f.approvalID)
	return task.Status == daemonruntime.TaskPending && !registered
}

// A decision that cannot read the approval record must not leave a pending task without its handle:
// the task ends (failed), as on Telegram and Slack, so it never waits for a decision nothing can
// deliver. The approval message's buttons are replaced by the outcome.
func TestInsight_DiscordApprovalReadErrorStrandsPendingTask(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newInsightApprovalFixture(t, ctx)

	f.approvals.failGet.Store(true)
	if _, _, err := f.manager.apply(ctx, f.approvalID, true, "discord:5", nil); err == nil {
		t.Fatal("apply() error = nil, want the read error")
	}
	if f.stranded(t) {
		_, _, retryErr := f.manager.apply(ctx, f.approvalID, true, "discord:5", nil)
		rec, _, _ := f.guard.GetApproval(ctx, f.approvalID)
		task, _ := f.store.Get(f.taskID)
		t.Fatalf("after one failed read: task is %q, approval record is %q, handle is gone, and a retry answers %q: the task can never be approved, denied or expired",
			task.Status, rec.Status, retryErr)
	}
	if task, _ := f.store.Get(f.taskID); task.Status != daemonruntime.TaskFailed {
		t.Fatalf("task status after a failed read = %q, want failed", task.Status)
	}
}

// An approval that expires replaces the buttons of its message too, and a decision by someone who
// may not decide leaves both the handle and the buttons in place.
func TestDiscordApprovalMessageSettlesOnlyOnTerminalOutcome(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newInsightApprovalFixture(t, ctx)
	if err := f.manager.notify(ctx, f.approvalID, f.job); err != nil {
		t.Fatalf("notify() error = %v", err)
	}
	edits := func() int {
		f.api.mu.Lock()
		defer f.api.mu.Unlock()
		return len(f.api.edits)
	}
	if _, _, err := f.manager.apply(ctx, f.approvalID, true, "discord:7", func(discordJob) bool { return false }); err == nil {
		t.Fatal("apply() by an unauthorized sender error = nil")
	}
	if got := edits(); got != 0 {
		t.Fatalf("approval message edits after a refused sender = %d, want 0", got)
	}
	if task, _ := f.store.Get(f.taskID); task.Status != daemonruntime.TaskPending {
		t.Fatalf("task status after a refused sender = %q, want pending", task.Status)
	}
	if _, resumed, err := f.manager.apply(ctx, f.approvalID, true, "discord:5", nil); err != nil || !resumed {
		t.Fatalf("apply() = resumed %v, err %v", resumed, err)
	}
	if got := edits(); got != 1 {
		t.Fatalf("approval message edits after the approval = %d, want 1", got)
	}
}

// An approved task that cannot be put back on the runner ends as failed: it is not left "queued"
// with no job behind it.
func TestInsight_DiscordApprovalEnqueueFailureLeavesTaskQueued(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := newInsightApprovalFixture(t, ctx)
	// The runner stops (runtime shutting down) while the decision arrives.
	cancel()
	f.manager.runner.WaitClosed()

	_, resumed, err := f.manager.apply(context.Background(), f.approvalID, true, "discord:5", nil)
	if err == nil || resumed {
		t.Fatalf("apply() = resumed %v, err %v; want an enqueue error", resumed, err)
	}
	task, ok := f.store.Get(f.taskID)
	if !ok {
		t.Fatal("task record is gone")
	}
	if task.Status == daemonruntime.TaskQueued {
		t.Fatalf("task is %q with no job behind it after apply() returned %q; want a terminal status (failed)", task.Status, err)
	}
}

// A decision made from the Console (the daemon's approve/deny routes) settles the approval message
// in Discord like a button does: the outcome replaces the buttons and the message is forgotten.
// docs/discord.md: "The message then shows the outcome in place of the buttons."
func TestInsight_DiscordConsoleDecisionLeavesButtons(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newInsightApprovalFixture(t, ctx)
	if err := f.manager.notify(ctx, f.approvalID, f.job); err != nil {
		t.Fatalf("notify() error = %v", err)
	}

	resp, err := f.manager.deny(ctx, daemonruntime.ApprovalDecisionRequest{ApprovalRequestID: f.approvalID, Actor: "console"})
	if err != nil {
		t.Fatalf("deny() error = %v", err)
	}
	if resp.Status != string(guard.ApprovalDenied) {
		t.Fatalf("deny() status = %q", resp.Status)
	}

	f.api.mu.Lock()
	edits := len(f.api.edits)
	f.api.mu.Unlock()
	f.manager.messagesMu.Lock()
	remembered := len(f.manager.messages)
	f.manager.messagesMu.Unlock()
	if edits != 1 || remembered != 0 {
		t.Fatalf("after a Console deny: approval message edits = %d (want 1: buttons replaced by the outcome), remembered approval messages = %d (want 0)", edits, remembered)
	}
}
