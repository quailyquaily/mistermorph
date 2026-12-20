package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// barrierSubtaskRunner coordinates deterministic overlap, ordering, failure, panic, and cancellation
// tests for spawn and coder workers without relying on sleeps.
type barrierSubtaskRunner struct {
	mu           sync.Mutex
	active       int
	peak         int
	startOrder   []string
	startedCh    chan string
	releases     map[string]chan struct{}
	failTasks    map[string]error
	panicTasks   map[string]string
	waitCanceled map[string]bool
	exited       atomic.Int32
	onStart      func(ctx context.Context, req SubtaskRequest, worker *WorkerMetadata)
}

func newBarrierSubtaskRunner() *barrierSubtaskRunner {
	return &barrierSubtaskRunner{
		startedCh:    make(chan string, 64),
		releases:     map[string]chan struct{}{},
		failTasks:    map[string]error{},
		panicTasks:   map[string]string{},
		waitCanceled: map[string]bool{},
	}
}

func (r *barrierSubtaskRunner) gate(task string) chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch := make(chan struct{})
	r.releases[task] = ch
	return ch
}

func (r *barrierSubtaskRunner) RunSubtask(ctx context.Context, req SubtaskRequest) (*SubtaskResult, error) {
	if err := ValidateSubtaskStart(ctx); err != nil {
		return FailedSubtaskResult("", err), nil
	}
	taskID, runCtx, _ := PrepareSubtaskContext(ctx, req.Meta)
	worker := WorkerFromContext(runCtx)
	label := strings.TrimSpace(req.Task)
	if label == "" && req.RunFunc != nil {
		// Direct coder run; extract label inside RunFunc via RunSubtask wrapper.
		return req.RunFunc(runCtx)
	}

	r.mu.Lock()
	r.active++
	if r.active > r.peak {
		r.peak = r.active
	}
	r.startOrder = append(r.startOrder, label)
	releaseCh := r.releases[label]
	failErr := r.failTasks[label]
	panicMsg := r.panicTasks[label]
	waitCancel := r.waitCanceled[label]
	onStart := r.onStart
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		r.active--
		r.mu.Unlock()
		r.exited.Add(1)
	}()

	if onStart != nil {
		onStart(runCtx, req, worker)
	}
	r.startedCh <- label

	if panicMsg != "" {
		panic(panicMsg)
	}
	if waitCancel {
		<-runCtx.Done()
		return FailedSubtaskResult(taskID, runCtx.Err()), nil
	}
	if releaseCh != nil {
		select {
		case <-releaseCh:
		case <-runCtx.Done():
			return FailedSubtaskResult(taskID, runCtx.Err()), nil
		}
	}
	if failErr != nil {
		res := FailedSubtaskResult(taskID, failErr)
		res.Worker = worker
		return res, nil
	}
	return &SubtaskResult{
		Worker:     worker,
		TaskID:     taskID,
		Status:     SubtaskStatusDone,
		Summary:    "done " + label,
		OutputKind: SubtaskOutputKindText,
		Output:     "out:" + label,
	}, nil
}

func (r *barrierSubtaskRunner) stats() (active, peak int, order []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active, r.peak, append([]string(nil), r.startOrder...)
}

func waitStarted(t *testing.T, ch <-chan string, count int) []string {
	t.Helper()
	got := make([]string, 0, count)
	deadline := time.After(3 * time.Second)
	for len(got) < count {
		select {
		case label := <-ch:
			got = append(got, label)
		case <-deadline:
			t.Fatalf("timed out waiting for %d workers to start (started so far: %v)", count, got)
		}
	}
	return got
}

func assertNoStart(t *testing.T, ch <-chan string) {
	t.Helper()
	select {
	case extra := <-ch:
		t.Fatalf("unexpected worker %q started before a slot was released", extra)
	case <-time.After(40 * time.Millisecond):
	}
}

func spawnCall(id, task string) llm.ToolCall {
	return llm.ToolCall{
		ID:   id,
		Name: spawnToolName,
		Arguments: map[string]any{
			"task":  task,
			"tools": []any{"probe"},
		},
	}
}

func coderCall(id, backend, task, cwd string) llm.ToolCall {
	args := map[string]any{
		"coder": backend,
		"task":  task,
	}
	if cwd != "" {
		args["cwd"] = cwd
	}
	return llm.ToolCall{
		ID:        id,
		Name:      coderToolName,
		Arguments: args,
	}
}

func TestWorkerConcurrency_DefaultLimitFourAndCallOrderQueue(t *testing.T) {
	runner := newBarrierSubtaskRunner()
	gates := make([]chan struct{}, 7)
	calls := make([]llm.ToolCall, 7)
	for i := range calls {
		label := fmt.Sprintf("task-%d", i)
		gates[i] = runner.gate(label)
		calls[i] = spawnCall(fmt.Sprintf("call_%d", i), label)
	}

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(llm.Result{ToolCalls: calls}, finalResponse("all done"))

	// Zero / unset AgentMaxConcurrency must default to 4.
	cfg := DefaultEngineToolsConfig()
	cfg.AgentMaxConcurrency = 0
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithSubtaskRunner(runner),
		WithEngineToolsConfig(cfg),
	)

	done := make(chan error, 1)
	go func() {
		_, _, err := engine.Run(context.Background(), "run 7 spawns", RunOptions{})
		done <- err
	}()

	// First 4 must overlap concurrently; 5th must not start yet.
	first4 := waitStarted(t, runner.startedCh, 4)
	assertNoStart(t, runner.startedCh)
	active, peak, _ := runner.stats()
	if active != 4 || peak != 4 {
		t.Fatalf("initial active=%d peak=%d, want 4/4 (started=%v)", active, peak, first4)
	}

	// Release running workers one by one; waiting calls 4, 5, 6 must start in exact call order.
	close(gates[0])
	if next := waitStarted(t, runner.startedCh, 1)[0]; next != "task-4" {
		t.Fatalf("5th started = %q, want task-4", next)
	}
	assertNoStart(t, runner.startedCh)

	close(gates[1])
	if next := waitStarted(t, runner.startedCh, 1)[0]; next != "task-5" {
		t.Fatalf("6th started = %q, want task-5", next)
	}
	assertNoStart(t, runner.startedCh)

	close(gates[2])
	if next := waitStarted(t, runner.startedCh, 1)[0]; next != "task-6" {
		t.Fatalf("7th started = %q, want task-6", next)
	}

	for i := 3; i < 7; i++ {
		close(gates[i])
	}
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	active, peak, _ = runner.stats()
	if active != 0 || peak != 4 {
		t.Fatalf("final active=%d peak=%d, want 0/4", active, peak)
	}
}

func TestWorkerConcurrency_ConfiguredLimitsAndFallback(t *testing.T) {
	tests := []struct {
		name      string
		limit     int
		total     int
		wantPeak  int
		wantOrder bool
	}{
		{name: "limit 2", limit: 2, total: 5, wantPeak: 2},
		{name: "limit 6 above default", limit: 6, total: 6, wantPeak: 6},
		{name: "limit 1 sequential", limit: 1, total: 3, wantPeak: 1, wantOrder: true},
		{name: "negative falls back to 4", limit: -2, total: 5, wantPeak: 4},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := newBarrierSubtaskRunner()
			gates := make([]chan struct{}, tt.total)
			calls := make([]llm.ToolCall, tt.total)
			for i := range calls {
				label := fmt.Sprintf("t%d", i)
				gates[i] = runner.gate(label)
				calls[i] = spawnCall(fmt.Sprintf("c%d", i), label)
			}

			reg := tools.NewRegistry()
			_ = reg.Register(&mockTool{name: "probe", result: "ok"})
			client := newMockClient(llm.Result{ToolCalls: calls}, finalResponse("done"))
			cfg := DefaultEngineToolsConfig()
			cfg.AgentMaxConcurrency = tt.limit
			engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
				WithSubtaskRunner(runner),
				WithEngineToolsConfig(cfg),
			)

			done := make(chan error, 1)
			go func() {
				_, _, err := engine.Run(context.Background(), tt.name, RunOptions{})
				done <- err
			}()

			started := waitStarted(t, runner.startedCh, tt.wantPeak)
			if tt.total > tt.wantPeak {
				assertNoStart(t, runner.startedCh)
			}
			active, peak, _ := runner.stats()
			if active != tt.wantPeak || peak != tt.wantPeak {
				t.Fatalf("active=%d peak=%d, want %d/%d (started=%v)", active, peak, tt.wantPeak, tt.wantPeak, started)
			}

			// Release started calls in order and verify queued ones follow in call order.
			for i := 0; i < tt.total; i++ {
				close(gates[i])
				if i+tt.wantPeak < tt.total {
					wantNext := fmt.Sprintf("t%d", i+tt.wantPeak)
					if got := waitStarted(t, runner.startedCh, 1)[0]; got != wantNext {
						t.Fatalf("next started = %q, want %q", got, wantNext)
					}
				}
			}
			if err := <-done; err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			_, peak, order := runner.stats()
			if peak != tt.wantPeak {
				t.Fatalf("final peak = %d, want %d", peak, tt.wantPeak)
			}
			if tt.wantOrder {
				want := []string{"t0", "t1", "t2"}
				if !slices.Equal(order, want) {
					t.Fatalf("sequential order = %v, want %v", order, want)
				}
			}
		})
	}
}

func TestWorkerConcurrency_LimitSnapshottedAtTaskStart(t *testing.T) {
	runner := newBarrierSubtaskRunner()
	gStep1 := []chan struct{}{runner.gate("s1-0"), runner.gate("s1-1"), runner.gate("s1-2")}
	gStep2 := []chan struct{}{runner.gate("s2-0"), runner.gate("s2-1"), runner.gate("s2-2"), runner.gate("s2-3")}

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{
			spawnCall("a0", "s1-0"),
			spawnCall("a1", "s1-1"),
			spawnCall("a2", "s1-2"),
		}},
		llm.Result{ToolCalls: []llm.ToolCall{
			spawnCall("b0", "s2-0"),
			spawnCall("b1", "s2-1"),
			spawnCall("b2", "s2-2"),
			spawnCall("b3", "s2-3"),
		}},
		finalResponse("done"),
	)
	cfg := DefaultEngineToolsConfig()
	cfg.AgentMaxConcurrency = 2
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithSubtaskRunner(runner),
		WithEngineToolsConfig(cfg),
	)

	done := make(chan error, 1)
	go func() {
		_, _, err := engine.Run(context.Background(), "snapshot test", RunOptions{})
		done <- err
	}()

	waitStarted(t, runner.startedCh, 2)
	assertNoStart(t, runner.startedCh)
	// Change config mid-task: running task must keep its snapshotted limit of 2.
	engine.engineToolsConfig.AgentMaxConcurrency = 6
	close(gStep1[0])
	waitStarted(t, runner.startedCh, 1)
	close(gStep1[1])
	close(gStep1[2])

	// Step 2 must still be capped at 2, not resized to 6.
	waitStarted(t, runner.startedCh, 2)
	assertNoStart(t, runner.startedCh)
	_, peak, _ := runner.stats()
	if peak != 2 {
		t.Fatalf("peak concurrency = %d after mid-task config change, want 2", peak)
	}
	for _, g := range gStep2 {
		close(g)
	}
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestWorkerConcurrency_ReverseFinishPreservesCallOrderAndIDs(t *testing.T) {
	runner := newBarrierSubtaskRunner()
	gates := make([]chan struct{}, 4)
	calls := make([]llm.ToolCall, 4)
	for i := range calls {
		label := fmt.Sprintf("item-%d", i)
		gates[i] = runner.gate(label)
		calls[i] = spawnCall(fmt.Sprintf("call_%d", i), label)
	}

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(llm.Result{ToolCalls: calls}, finalResponse("ordered"))
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(), WithSubtaskRunner(runner))

	done := make(chan error, 1)
	go func() {
		_, _, err := engine.Run(context.Background(), "reverse finish", RunOptions{})
		done <- err
	}()

	waitStarted(t, runner.startedCh, 4)
	// Finish strictly in reverse order: 3, 2, 1, 0.
	for i := 3; i >= 0; i-- {
		close(gates[i])
	}
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	llmCalls := client.allCalls()
	if len(llmCalls) < 2 {
		t.Fatalf("expected 2 LLM calls, got %d", len(llmCalls))
	}
	var toolMsgs []llm.Message
	for _, msg := range llmCalls[1].Messages {
		if msg.Role == "tool" {
			toolMsgs = append(toolMsgs, msg)
		}
	}
	if len(toolMsgs) != 4 {
		t.Fatalf("tool messages = %d, want 4", len(toolMsgs))
	}
	seenWorkers := map[string]bool{}
	seenTasks := map[string]bool{}
	for i, msg := range toolMsgs {
		wantID := fmt.Sprintf("call_%d", i)
		if msg.ToolCallID != wantID {
			t.Fatalf("toolMsgs[%d].ToolCallID = %q, want %q", i, msg.ToolCallID, wantID)
		}
		var res SubtaskResult
		if err := json.Unmarshal([]byte(msg.Content), &res); err != nil {
			t.Fatalf("toolMsgs[%d] invalid JSON %q: %v", i, msg.Content, err)
		}
		wantOut := fmt.Sprintf("out:item-%d", i)
		if res.Status != SubtaskStatusDone || res.Output != wantOut {
			t.Fatalf("toolMsgs[%d] result = %+v, want output %q", i, res, wantOut)
		}
		if res.Worker == nil || res.Worker.ID == "" || res.TaskID == "" {
			t.Fatalf("toolMsgs[%d] missing worker or task_id: %+v", i, res)
		}
		if seenWorkers[res.Worker.ID] || seenTasks[res.TaskID] {
			t.Fatalf("duplicate worker/task_id across calls: %+v", res)
		}
		seenWorkers[res.Worker.ID] = true
		seenTasks[res.TaskID] = true
	}
}

func TestWorkerConcurrency_IndependentFailuresAndPanicReleasesSlot(t *testing.T) {
	runner := newBarrierSubtaskRunner()
	runner.failTasks["fail-me"] = errors.New("worker boom")
	runner.panicTasks["panic-me"] = "unexpected crash"
	gGood1 := runner.gate("good-1")
	gGood2 := runner.gate("good-2")
	gQueued := runner.gate("good-queued")

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{
		spawnCall("c0", "good-1"),
		spawnCall("c1", "fail-me"),
		spawnCall("c2", "panic-me"),
		{ID: "c3", Name: spawnToolName, Arguments: map[string]any{"task": "", "tools": []any{"probe"}}},
		spawnCall("c4", "good-2"),
		spawnCall("c5", "good-queued"),
	}}, finalResponse("survived"))

	cfg := DefaultEngineToolsConfig()
	cfg.AgentMaxConcurrency = 2
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithSubtaskRunner(runner),
		WithEngineToolsConfig(cfg),
	)

	done := make(chan error, 1)
	go func() {
		_, _, err := engine.Run(context.Background(), "mixed failures", RunOptions{})
		done <- err
	}()

	// Despite fail-me, panic-me, and invalid params, slots are released and good-2 / good-queued run.
	waitStarted(t, runner.startedCh, 4) // good-1, fail-me, panic-me, good-2 (c3 fails before runner)
	close(gGood1)
	close(gGood2)
	waitStarted(t, runner.startedCh, 1) // good-queued starts once slot frees
	close(gQueued)

	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var toolMsgs []llm.Message
	for _, msg := range client.allCalls()[1].Messages {
		if msg.Role == "tool" {
			toolMsgs = append(toolMsgs, msg)
		}
	}
	if len(toolMsgs) != 6 {
		t.Fatalf("tool messages = %d, want 6", len(toolMsgs))
	}
	if !strings.Contains(toolMsgs[0].Content, "out:good-1") {
		t.Fatalf("c0 = %q", toolMsgs[0].Content)
	}
	if !strings.Contains(toolMsgs[1].Content, "worker boom") {
		t.Fatalf("c1 = %q", toolMsgs[1].Content)
	}
	if !strings.Contains(toolMsgs[2].Content, "panicked") {
		t.Fatalf("c2 = %q", toolMsgs[2].Content)
	}
	if !strings.Contains(toolMsgs[3].Content, "missing required param: task") {
		t.Fatalf("c3 = %q", toolMsgs[3].Content)
	}
	if !strings.Contains(toolMsgs[4].Content, "out:good-2") || !strings.Contains(toolMsgs[5].Content, "out:good-queued") {
		t.Fatalf("c4=%q c5=%q", toolMsgs[4].Content, toolMsgs[5].Content)
	}
}

func TestWorkerConcurrency_CancellationDrainsRunningAndSkipsQueued(t *testing.T) {
	runner := newBarrierSubtaskRunner()
	runner.waitCanceled["run-0"] = true
	runner.waitCanceled["run-1"] = true

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{
		spawnCall("c0", "run-0"),
		spawnCall("c1", "run-1"),
		spawnCall("c2", "wait-2"),
		spawnCall("c3", "wait-3"),
	}}, finalResponse("unused"))

	cfg := DefaultEngineToolsConfig()
	cfg.AgentMaxConcurrency = 2
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithSubtaskRunner(runner),
		WithEngineToolsConfig(cfg),
	)

	ctx, cancel := context.WithCancel(context.Background())
	type runRes struct {
		agentCtx *Context
		err      error
	}
	done := make(chan runRes, 1)
	go func() {
		_, agentCtx, err := engine.Run(ctx, "cancel mid batch", RunOptions{})
		done <- runRes{agentCtx: agentCtx, err: err}
	}()

	waitStarted(t, runner.startedCh, 2)
	assertNoStart(t, runner.startedCh)
	cancel()

	res := <-done
	if !errors.Is(res.err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", res.err)
	}
	active, _, order := runner.stats()
	if active != 0 {
		t.Fatalf("active workers after Run returned = %d, want 0 (leaked worker)", active)
	}
	if runner.exited.Load() != 2 {
		t.Fatalf("exited workers = %d, want 2", runner.exited.Load())
	}
	if len(order) != 2 {
		t.Fatalf("started workers = %v, waiting workers should never have started", order)
	}
	if len(res.agentCtx.Steps) != 4 {
		t.Fatalf("recorded steps = %d, want 4", len(res.agentCtx.Steps))
	}
	for i, step := range res.agentCtx.Steps {
		if !errors.Is(step.Error, context.Canceled) {
			t.Fatalf("step[%d] err = %v, want context.Canceled", i, step.Error)
		}
		if !strings.Contains(step.Observation, "did not return before cancellation") {
			t.Fatalf("step[%d] observation = %q, want cancellation text", i, step.Observation)
		}
	}
}

func TestWorkerConcurrency_ToolCallTimeoutDrainsAndContinues(t *testing.T) {
	runner := newBarrierSubtaskRunner()
	runner.waitCanceled["slow-0"] = true
	runner.waitCanceled["slow-1"] = true

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{
		spawnCall("c0", "slow-0"),
		spawnCall("c1", "slow-1"),
		spawnCall("c2", "queued-2"),
	}}, finalResponse("recovered"))

	cfg := baseCfg()
	cfg.ToolCallTimeout = 80 * time.Millisecond
	toolsCfg := DefaultEngineToolsConfig()
	toolsCfg.AgentMaxConcurrency = 2
	engine := New(client, reg, cfg, DefaultPromptSpec(),
		WithSubtaskRunner(runner),
		WithEngineToolsConfig(toolsCfg),
	)

	final, _, err := engine.Run(context.Background(), "timeout mid batch", RunOptions{})
	if err != nil || final == nil || final.Output != "recovered" {
		t.Fatalf("final=%+v err=%v", final, err)
	}
	active, _, order := runner.stats()
	if active != 0 || len(order) != 2 {
		t.Fatalf("active=%d started=%v, want 0 and only the 2 running workers", active, order)
	}
	var toolMsgs []llm.Message
	for _, msg := range client.allCalls()[1].Messages {
		if msg.Role == "tool" {
			toolMsgs = append(toolMsgs, msg)
		}
	}
	if len(toolMsgs) != 3 {
		t.Fatalf("tool messages = %d, want 3", len(toolMsgs))
	}
	for i, msg := range toolMsgs {
		if !strings.Contains(msg.Content, "did not return before cancellation") {
			t.Fatalf("toolMsgs[%d] = %q, want cancellation text", i, msg.Content)
		}
	}
}

func TestWorkerConcurrency_MixedSpawnAndCoderShareLimitAndSerializeSameSession(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	symlinkA := filepath.Join(t.TempDir(), "link-a")
	if err := os.Symlink(dirA, symlinkA); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	var mu sync.Mutex
	activeTotal := 0
	peakTotal := 0
	activeBySession := map[string]int{}
	sessionOverlap := false
	startedCh := make(chan string, 16)
	gates := map[string]chan struct{}{
		"spawn-0":     make(chan struct{}),
		"codex-a-1":   make(chan struct{}),
		"codex-a-2":   make(chan struct{}),
		"codex-b-1":   make(chan struct{}),
		"claude-a-1":  make(chan struct{}),
		"spawn-after": make(chan struct{}),
	}

	recordEnter := func(label, session string) {
		mu.Lock()
		activeTotal++
		if activeTotal > peakTotal {
			peakTotal = activeTotal
		}
		if session != "" {
			activeBySession[session]++
			if activeBySession[session] > 1 {
				sessionOverlap = true
			}
		}
		mu.Unlock()
		startedCh <- label
	}
	recordLeave := func(session string) {
		mu.Lock()
		activeTotal--
		if session != "" {
			activeBySession[session]--
		}
		mu.Unlock()
	}

	runner := &funcSubtaskRunner{
		run: func(ctx context.Context, req SubtaskRequest) (*SubtaskResult, error) {
			taskID, runCtx, _ := PrepareSubtaskContext(ctx, req.Meta)
			if req.RunFunc != nil {
				res, err := req.RunFunc(runCtx)
				if err != nil {
					return FailedSubtaskResult(taskID, err), nil
				}
				res = NormalizeDirectSubtaskResult(taskID, req.OutputSchema, res)
				res.Worker = WorkerFromContext(runCtx)
				return res, nil
			}
			label := req.Task
			recordEnter(label, "")
			defer recordLeave("")
			select {
			case <-gates[label]:
			case <-runCtx.Done():
				return FailedSubtaskResult(taskID, runCtx.Err()), nil
			}
			return &SubtaskResult{
				Worker:     WorkerFromContext(runCtx),
				TaskID:     taskID,
				Status:     SubtaskStatusDone,
				OutputKind: SubtaskOutputKindText,
				Output:     "done:" + label,
			}, nil
		},
	}

	coderSessions := func(ctx context.Context, req CoderRequest) (string, error) {
		resolvedCWD, _ := filepath.EvalSymlinks(req.CWD)
		session := req.Backend + ":" + resolvedCWD
		recordEnter(req.Task, session)
		defer recordLeave(session)
		select {
		case <-gates[req.Task]:
			return "coder:" + req.Task, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{
		spawnCall("c0", "spawn-0"),
		coderCall("c1", "codex", "codex-a-1", dirA),
		coderCall("c2", "codex", "codex-a-2", symlinkA), // same session as c1 via symlink!
		coderCall("c3", "codex", "codex-b-1", dirB),     // different dir -> runs concurrently!
		coderCall("c4", "claude", "claude-a-1", dirA),   // different coder -> runs concurrently!
		spawnCall("c5", "spawn-after"),
	}}, finalResponse("mixed done"))

	toolsCfg := DefaultEngineToolsConfig()
	toolsCfg.CoderEnabled = true
	toolsCfg.CoderEnv = fakeCoderEnv(t)
	toolsCfg.PathRoots = pathroots.New(dirA, "", "")
	toolsCfg.AgentMaxConcurrency = 3

	engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithSubtaskRunner(runner),
		WithCoderSessions(coderSessions),
		WithEngineToolsConfig(toolsCfg),
	)

	done := make(chan error, 1)
	go func() {
		_, _, err := engine.Run(context.Background(), "mixed spawn and coder", RunOptions{})
		done <- err
	}()

	// Limit is 3: spawn-0, codex-a-1, and codex-b-1 must start immediately!
	// codex-a-2 (same session as codex-a-1) must NOT hold a slot while waiting, so codex-b-1 gets slot 3.
	first3 := waitStarted(t, startedCh, 3)
	assertNoStart(t, startedCh)
	for _, want := range []string{"spawn-0", "codex-a-1", "codex-b-1"} {
		if !slices.Contains(first3, want) {
			t.Fatalf("first3 = %v, want %q among them (codex-a-2 should not block slot 3)", first3, want)
		}
	}

	// Releasing spawn-0 frees a slot, but codex-a-1 still owns session (codex, dirA),
	// so claude-a-1 (different coder) starts next instead of codex-a-2.
	close(gates["spawn-0"])
	if next := waitStarted(t, startedCh, 1)[0]; next != "claude-a-1" {
		t.Fatalf("next started = %q, want claude-a-1", next)
	}
	assertNoStart(t, startedCh)

	// Releasing codex-a-1 frees session (codex, dirA) AND a slot -> codex-a-2 starts now (earlier in call order than spawn-after)!
	close(gates["codex-a-1"])
	if next := waitStarted(t, startedCh, 1)[0]; next != "codex-a-2" {
		t.Fatalf("next started = %q, want codex-a-2", next)
	}
	assertNoStart(t, startedCh)

	close(gates["codex-b-1"])
	if next := waitStarted(t, startedCh, 1)[0]; next != "spawn-after" {
		t.Fatalf("next started = %q, want spawn-after", next)
	}

	close(gates["claude-a-1"])
	close(gates["codex-a-2"])
	close(gates["spawn-after"])
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if peakTotal != 3 {
		t.Fatalf("peak total concurrent workers = %d, want 3", peakTotal)
	}
	if sessionOverlap {
		t.Fatal("two coder calls for the same session overlapped")
	}
}

func TestWorkerConcurrency_NestedDepthOneStaysSequentialAndDepthLimitUnchanged(t *testing.T) {
	if SubtaskMaxDepth != 2 {
		t.Fatalf("SubtaskMaxDepth = %d, want 2", SubtaskMaxDepth)
	}

	var mu sync.Mutex
	depth2Active := 0
	depth2Peak := 0
	depth2Order := []string{}
	depth2Gate0 := make(chan struct{})
	depth2Started0 := make(chan struct{})

	// Depth 0 calls spawn("d1", tools:["probe","spawn"]).
	// Depth 1 calls TWO spawns in one turn: spawn("d2-first"), spawn("d2-second").
	// Depth 2 returns final output; d2-first blocks on depth2Gate0 so if d2-second ran
	// concurrently it would overlap while d2-first is active.
	client := deadlineTestClient(func(ctx context.Context, req llm.Request) (llm.Result, error) {
		depth := SubtaskDepthFromContext(ctx)
		hasToolResult := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				hasToolResult = true
				break
			}
		}
		switch depth {
		case 0:
			if !hasToolResult {
				return llm.Result{ToolCalls: []llm.ToolCall{{
					ID:   "d0_c0",
					Name: spawnToolName,
					Arguments: map[string]any{
						"task":  "d1",
						"tools": []any{"probe", spawnToolName},
					},
				}}}, nil
			}
			return finalResponse("root done"), nil
		case 1:
			if !hasToolResult {
				return llm.Result{ToolCalls: []llm.ToolCall{
					spawnCall("d1_c0", "d2-first"),
					spawnCall("d1_c1", "d2-second"),
				}}, nil
			}
			return finalResponse("d1 done"), nil
		case 2:
			task := ""
			for _, m := range req.Messages {
				if m.Role == "user" {
					task = strings.TrimSpace(m.Content)
				}
			}
			mu.Lock()
			depth2Active++
			if depth2Active > depth2Peak {
				depth2Peak = depth2Active
			}
			depth2Order = append(depth2Order, task)
			mu.Unlock()
			defer func() {
				mu.Lock()
				depth2Active--
				mu.Unlock()
			}()
			if task == "d2-first" {
				close(depth2Started0)
				<-depth2Gate0
			}
			return finalResponse("leaf:" + task), nil
		default:
			return llm.Result{}, fmt.Errorf("unexpected depth %d", depth)
		}
	})

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	cfg := DefaultEngineToolsConfig()
	cfg.AgentMaxConcurrency = 4
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(), WithEngineToolsConfig(cfg))

	done := make(chan error, 1)
	go func() {
		_, _, err := engine.Run(context.Background(), "nested test", RunOptions{})
		done <- err
	}()

	select {
	case <-depth2Started0:
	case <-time.After(3 * time.Second):
		t.Fatal("d2-first never started")
	}
	// Give plenty of time: d2-second MUST NOT start while d2-first is running.
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	if depth2Peak != 1 || len(depth2Order) != 1 {
		mu.Unlock()
		t.Fatalf("depth 1 fanned out concurrently: peak=%d order=%v", depth2Peak, depth2Order)
	}
	mu.Unlock()
	close(depth2Gate0)

	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if depth2Peak != 1 || !slices.Equal(depth2Order, []string{"d2-first", "d2-second"}) {
		t.Fatalf("depth2 peak=%d order=%v, want peak 1 and sequential order", depth2Peak, depth2Order)
	}
}

func TestWorkerConcurrency_MixedWithNonParallelToolStaysSequential(t *testing.T) {
	probe := &sideEffectOrderProbe{}
	runner := newBarrierSubtaskRunner()
	runner.onStart = func(_ context.Context, req SubtaskRequest, _ *WorkerMetadata) {
		probe.mu.Lock()
		probe.order = append(probe.order, req.Task)
		probe.mu.Unlock()
	}

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	_ = reg.Register(&orderedSideEffectTool{name: "side_effect", delay: 30 * time.Millisecond, probe: probe})

	client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{
		spawnCall("c0", "spawn-first"),
		{ID: "c1", Name: "side_effect", Arguments: map[string]any{}},
		spawnCall("c2", "spawn-second"),
	}}, finalResponse("done"))

	engine := New(client, reg, baseCfg(), DefaultPromptSpec(), WithSubtaskRunner(runner))
	if _, _, err := engine.Run(context.Background(), "mixed non-parallel", RunOptions{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	_, peak, _ := runner.stats()
	if peak != 1 {
		t.Fatalf("spawn peak = %d in non-parallel batch, want 1", peak)
	}
	if !slices.Equal(probe.order, []string{"spawn-first", "side_effect", "spawn-second"}) {
		t.Fatalf("execution order = %v, want [spawn-first side_effect spawn-second]", probe.order)
	}
}

func TestWorkerConcurrency_UniqueNamesAndRoleOrdinalsUnderConcurrency(t *testing.T) {
	t.Run("unique names", func(t *testing.T) {
		runner := newBarrierSubtaskRunner()
		var mu sync.Mutex
		names := map[string]bool{}
		ids := map[string]bool{}
		runner.onStart = func(_ context.Context, _ SubtaskRequest, w *WorkerMetadata) {
			mu.Lock()
			if w != nil {
				names[w.Name] = true
				ids[w.ID] = true
			}
			mu.Unlock()
		}
		gates := []chan struct{}{runner.gate("n0"), runner.gate("n1"), runner.gate("n2"), runner.gate("n3")}
		reg := tools.NewRegistry()
		_ = reg.Register(&mockTool{name: "probe", result: "ok"})
		client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{
			spawnCall("c0", "n0"), spawnCall("c1", "n1"), spawnCall("c2", "n2"), spawnCall("c3", "n3"),
		}}, finalResponse("done"))
		engine := New(client, reg, baseCfg(), DefaultPromptSpec(), WithSubtaskRunner(runner))

		done := make(chan error, 1)
		go func() {
			_, _, err := engine.Run(context.Background(), "unique names", RunOptions{})
			done <- err
		}()
		waitStarted(t, runner.startedCh, 4)
		for _, g := range gates {
			close(g)
		}
		if err := <-done; err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if len(names) != 4 || len(ids) != 4 {
			t.Fatalf("unique names=%v ids=%v, want 4 distinct each", names, ids)
		}
	})

	t.Run("unique concurrent role ordinals", func(t *testing.T) {
		runner := newBarrierSubtaskRunner()
		var mu sync.Mutex
		roleNames := []string{}
		runner.onStart = func(_ context.Context, _ SubtaskRequest, w *WorkerMetadata) {
			mu.Lock()
			if w != nil {
				roleNames = append(roleNames, w.Name)
			}
			mu.Unlock()
		}
		gates := []chan struct{}{runner.gate("r0"), runner.gate("r1"), runner.gate("r2")}
		roleCall := func(id, task string) llm.ToolCall {
			return llm.ToolCall{
				ID:   id,
				Name: spawnToolName,
				Arguments: map[string]any{
					"task":  task,
					"tools": []any{"probe"},
					"role":  "builder",
				},
			}
		}
		reg := tools.NewRegistry()
		_ = reg.Register(&mockTool{name: "probe", result: "ok"})
		client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{
			roleCall("c0", "r0"), roleCall("c1", "r1"), roleCall("c2", "r2"),
		}}, finalResponse("done"))
		cfg := DefaultEngineToolsConfig()
		cfg.WorkerRoles = func() *WorkerRoleSet {
			return &WorkerRoleSet{
				ID:    "eng",
				Roles: []WorkerRole{{ID: "builder", Name: "Builder", UseWhen: "Build things."}},
			}
		}
		engine := New(client, reg, baseCfg(), DefaultPromptSpec(),
			WithSubtaskRunner(runner),
			WithEngineToolsConfig(cfg),
		)

		done := make(chan error, 1)
		go func() {
			_, _, err := engine.Run(context.Background(), "concurrent roles", RunOptions{})
			done <- err
		}()
		waitStarted(t, runner.startedCh, 3)
		for _, g := range gates {
			close(g)
		}
		if err := <-done; err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		slices.Sort(roleNames)
		want := []string{"Builder", "Builder-2", "Builder-3"}
		if !slices.Equal(roleNames, want) {
			t.Fatalf("concurrent role names = %v, want %v", roleNames, want)
		}
	})
}

func TestWorkerConcurrency_GuardApprovalPauseResumePreservesLimitAndResults(t *testing.T) {
	store := newMemoryApprovalStore()
	g := approvalGuard(store, nil)

	runner := newBarrierSubtaskRunner()
	g2 := []chan struct{}{runner.gate("after-0"), runner.gate("after-1"), runner.gate("after-2")}

	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	_ = reg.Register(&mockTool{name: "bash", result: "bash-ok"})

	client := newMockClient(
		// Step 0: approval-gated bash tool + spawn -> pauses before bash, then resumes sequentially.
		llm.Result{ToolCalls: []llm.ToolCall{
			{ID: "g0", Name: "bash", Arguments: map[string]any{"cmd": "echo hi"}},
			spawnCall("s0", "resumed-spawn"),
		}},
		// Step 1 (after resume): 3 spawns -> must still respect the task's snapshotted limit of 2!
		llm.Result{ToolCalls: []llm.ToolCall{
			spawnCall("a0", "after-0"),
			spawnCall("a1", "after-1"),
			spawnCall("a2", "after-2"),
		}},
		finalResponse("all finished"),
	)

	cfg1 := DefaultEngineToolsConfig()
	cfg1.AgentMaxConcurrency = 2
	engine1 := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithGuard(g),
		WithSubtaskRunner(runner),
		WithEngineToolsConfig(cfg1),
	)

	final, _, err := engine1.Run(context.Background(), "pause and resume", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	approvalID := pendingApprovalID(t, final)
	if err := g.ResolveApproval(context.Background(), approvalID, guard.ApprovalApproved, "tester", ""); err != nil {
		t.Fatalf("ResolveApproval() error = %v", err)
	}

	// Resume on a new engine whose configured limit changed to 6: the resumed task must keep 2.
	cfg2 := DefaultEngineToolsConfig()
	cfg2.AgentMaxConcurrency = 6
	engine2 := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithGuard(g),
		WithSubtaskRunner(runner),
		WithEngineToolsConfig(cfg2),
	)

	done := make(chan struct {
		final *Final
		err   error
	}, 1)
	go func() {
		f, _, e := engine2.Resume(context.Background(), approvalID)
		done <- struct {
			final *Final
			err   error
		}{final: f, err: e}
	}()

	// First resumed-spawn finishes (ungated), then Step 1 starts 2 of 3 (snapped limit = 2).
	if first := waitStarted(t, runner.startedCh, 1)[0]; first != "resumed-spawn" {
		t.Fatalf("first resumed spawn = %q, want resumed-spawn", first)
	}
	waitStarted(t, runner.startedCh, 2)
	assertNoStart(t, runner.startedCh)
	_, peak, _ := runner.stats()
	if peak != 2 {
		t.Fatalf("resumed task peak concurrency = %d, want snapshotted 2", peak)
	}
	for _, ch := range g2 {
		close(ch)
	}
	res := <-done
	if res.err != nil || res.final == nil || res.final.Output != "all finished" {
		t.Fatalf("Resume() = %+v, %v", res.final, res.err)
	}
}

func TestWorkerConcurrency_SingleCallAndCoderDescription(t *testing.T) {
	// Single spawn call unchanged.
	runner := newBarrierSubtaskRunner()
	reg := tools.NewRegistry()
	_ = reg.Register(&mockTool{name: "probe", result: "ok"})
	client := newMockClient(llm.Result{ToolCalls: []llm.ToolCall{spawnCall("only", "single")}}, finalResponse("ok"))
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(), WithSubtaskRunner(runner))
	final, _, err := engine.Run(context.Background(), "single spawn", RunOptions{})
	if err != nil || final == nil || final.Output != "ok" {
		t.Fatalf("single spawn final=%+v err=%v", final, err)
	}
	var res SubtaskResult
	for _, m := range client.allCalls()[1].Messages {
		if m.Role == "tool" {
			if err := json.Unmarshal([]byte(m.Content), &res); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
		}
	}
	if res.Status != SubtaskStatusDone || res.Output != "out:single" || res.Worker == nil {
		t.Fatalf("single spawn result = %+v", res)
	}

	// Coder description reflects configured/default limit, same-session serialization, and same-folder warning.
	defaultCoder := newCoderTool(coderToolDeps{})
	desc := strings.ToLower(defaultCoder.Description())
	for _, want := range []string{"up to 4 workers", "shared with spawn", "same coder and working directory", "different coders or different working directories", "overwrite each other's files"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("coder default description missing %q: %q", want, defaultCoder.Description())
		}
	}
	customCoder := newCoderTool(coderToolDeps{MaxConcurrency: 7})
	if !strings.Contains(customCoder.Description(), "up to 7 workers") {
		t.Fatalf("coder custom description = %q, want up to 7 workers", customCoder.Description())
	}
	serialCoder := newCoderTool(coderToolDeps{MaxConcurrency: 1})
	if !strings.Contains(strings.ToLower(serialCoder.Description()), "up to 1 worker at a time") {
		t.Fatalf("coder limit 1 description = %q", serialCoder.Description())
	}

	// Verify spawn and coder do NOT implement tools.ParallelSafe (so codemode parallel rules are untouched).
	if _, safe := tools.Tool(newSpawnTool(spawnToolDeps{})).(tools.ParallelSafe); safe {
		t.Fatal("spawnTool must not implement tools.ParallelSafe")
	}
	if _, safe := tools.Tool(newCoderTool(coderToolDeps{})).(tools.ParallelSafe); safe {
		t.Fatal("coderTool must not implement tools.ParallelSafe")
	}
}

type funcSubtaskRunner struct {
	run func(ctx context.Context, req SubtaskRequest) (*SubtaskResult, error)
}

func (f *funcSubtaskRunner) RunSubtask(ctx context.Context, req SubtaskRequest) (*SubtaskResult, error) {
	return f.run(ctx, req)
}

var _ = shellenv.CoderEnv{}
