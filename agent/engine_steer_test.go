package agent

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/llm"
)

type scriptedSteerSource struct {
	mu      sync.Mutex
	batches [][]string
	closed  bool
}

func (s *scriptedSteerSource) Drain() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if len(s.batches) == 0 {
		return nil
	}
	out := s.batches[0]
	s.batches = s.batches[1:]
	return out
}

func (s *scriptedSteerSource) DrainAndClose() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if len(s.batches) == 0 {
		return nil
	}
	out := s.batches[0]
	s.batches = s.batches[1:]
	return out
}

func (s *scriptedSteerSource) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

func TestSteerSourceExposesCloseOperations(t *testing.T) {
	source := SteerSource(&scriptedSteerSource{
		batches: [][]string{{"final note"}},
	})

	items := source.DrainAndClose()
	if len(items) != 1 || items[0] != "final note" {
		t.Fatalf("DrainAndClose() = %#v, want final note", items)
	}
	source.Close()
}

type pushableSteerSource struct {
	mu     sync.Mutex
	items  []string
	closed bool
}

func (s *pushableSteerSource) Drain() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) == 0 {
		return nil
	}
	out := make([]string, len(s.items))
	copy(out, s.items)
	s.items = nil
	return out
}

func (s *pushableSteerSource) DrainAndClose() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if len(s.items) == 0 {
		return nil
	}
	out := make([]string, len(s.items))
	copy(out, s.items)
	s.items = nil
	return out
}

func (s *pushableSteerSource) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.items = nil
}

func (s *pushableSteerSource) Push(input string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return context.Canceled
	}
	s.items = append(s.items, input)
	return nil
}

type forceConclusionPushClient struct {
	steer   *pushableSteerSource
	pushErr error

	mu    sync.Mutex
	calls []llm.Request
}

func (c *forceConclusionPushClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	c.calls = append(c.calls, req)
	callIndex := len(c.calls)
	c.mu.Unlock()

	if callIndex == 1 {
		return llm.Result{Text: `{"type":"plan","steps":["inspect"]}`}, nil
	}
	c.pushErr = c.steer.Push("too late for force conclusion")
	return finalResponse("forced"), nil
}

func (c *forceConclusionPushClient) allCalls() []llm.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]llm.Request, len(c.calls))
	copy(out, c.calls)
	return out
}

func TestRun_AppliesQueuedSteerBeforeLLMCall(t *testing.T) {
	client := newMockClient(finalResponse("ok"))
	engine := New(client, baseRegistry(), baseCfg(), DefaultPromptSpec())
	sink := &recordingEventSink{}
	steer := &scriptedSteerSource{
		batches: [][]string{{"prefer a short answer"}},
	}
	ctx := WithEventSinkContext(context.Background(), sink)

	_, _, err := engine.Run(ctx, "test", RunOptions{SteerSource: steer})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	calls := client.allCalls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	if !requestContains(calls, 0, "prefer a short answer") {
		t.Fatalf("first request did not include steer: %#v", calls[0].Messages)
	}
	if !eventsContainKind(sink.all(), EventKindSteerApplied) {
		t.Fatalf("events missing steer_applied: %#v", sink.all())
	}
}

func TestRun_ClosesSteerSourceWhenDone(t *testing.T) {
	client := newMockClient(finalResponse("ok"))
	engine := New(client, baseRegistry(), baseCfg(), DefaultPromptSpec())
	steer := &scriptedSteerSource{}

	_, _, err := engine.Run(context.Background(), "test", RunOptions{SteerSource: steer})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	steer.mu.Lock()
	closed := steer.closed
	steer.mu.Unlock()
	if !closed {
		t.Fatal("steer source was not closed after Run()")
	}
}

func TestRun_RejectsSteerDuringForceConclusionCall(t *testing.T) {
	steer := &pushableSteerSource{}
	client := &forceConclusionPushClient{steer: steer}
	engine := New(client, baseRegistry(), Config{MaxSteps: 1}, DefaultPromptSpec())

	final, _, err := engine.Run(context.Background(), "test", RunOptions{SteerSource: steer})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	got, _ := final.Output.(string)
	if final == nil || strings.TrimSpace(got) != "forced" {
		t.Fatalf("final = %#v, want forced", final)
	}
	if client.pushErr == nil {
		t.Fatal("Push() during forceConclusion succeeded; steer would be acknowledged but never consumed")
	}
	if calls := client.allCalls(); len(calls) != 2 {
		t.Fatalf("calls = %d, want plan call and force conclusion call", len(calls))
	}
}

func TestRun_AppliesQueuedSteerBeforeAcceptingFinal(t *testing.T) {
	client := newMockClient(
		finalResponse("draft"),
		finalResponse("revised"),
	)
	engine := New(client, baseRegistry(), baseCfg(), DefaultPromptSpec())
	steer := &scriptedSteerSource{
		batches: [][]string{
			nil,
			{"revise with risk notes"},
			nil,
		},
	}

	final, _, err := engine.Run(context.Background(), "test", RunOptions{SteerSource: steer})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	got, _ := final.Output.(string)
	if final == nil || strings.TrimSpace(got) != "revised" {
		t.Fatalf("final = %#v, want revised", final)
	}

	calls := client.allCalls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	if !requestContains(calls, 1, "revise with risk notes") {
		t.Fatalf("second request did not include final-stage steer: %#v", calls[1].Messages)
	}
}

func TestRun_AppliesQueuedSteerBeforeForceConclusion(t *testing.T) {
	client := newMockClient(
		llm.Result{Text: `{"type":"plan","steps":["inspect"]}`},
		finalResponse("forced"),
	)
	engine := New(client, baseRegistry(), Config{MaxSteps: 1}, DefaultPromptSpec())
	steer := &scriptedSteerSource{
		batches: [][]string{
			nil,
			{"include the late correction"},
		},
	}

	final, _, err := engine.Run(context.Background(), "test", RunOptions{SteerSource: steer})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	got, _ := final.Output.(string)
	if final == nil || strings.TrimSpace(got) != "forced" {
		t.Fatalf("final = %#v, want forced", final)
	}

	calls := client.allCalls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	if !requestContains(calls, 1, "include the late correction") {
		t.Fatalf("force conclusion request did not include late steer: %#v", calls[1].Messages)
	}
}

func eventsContainKind(events []Event, kind string) bool {
	for _, ev := range events {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

// settledSteerSource is a SettledSteerSource of a test: one batch of items per checkpoint.
type settledSteerSource struct {
	scriptedSteerSource
	mu          sync.Mutex
	settled     [][]SteerItem
	checkpoints []SteerCheckpoint
}

func (s *settledSteerSource) DrainSettled(_ context.Context, at SteerCheckpoint) []SteerItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkpoints = append(s.checkpoints, at)
	if len(s.settled) == 0 {
		return nil
	}
	out := s.settled[0]
	s.settled = s.settled[1:]
	return out
}

func TestRun_FinalStandsWhenSteerRepliesHandledEveryInput(t *testing.T) {
	client := newMockClient(finalResponse("the answer"))
	engine := New(client, baseRegistry(), baseCfg(), DefaultPromptSpec())
	sink := &recordingEventSink{}
	steer := &settledSteerSource{settled: [][]SteerItem{
		nil,
		{{Input: "what time is it?", Sidecar: true, Handled: true, Reply: "It is noon."}},
	}}
	final, _, err := engine.Run(WithEventSinkContext(context.Background(), sink), "test", RunOptions{SteerSource: steer})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, _ := final.Output.(string); got != "the answer" {
		t.Fatalf("final = %#v, want the answer already given", final)
	}
	if calls := client.allCalls(); len(calls) != 1 {
		t.Fatalf("calls = %d, want 1: a handled input starts no step", len(calls))
	}
	if len(steer.checkpoints) < 2 || steer.checkpoints[0] != SteerCheckpointStep || steer.checkpoints[1] != SteerCheckpointFinal {
		t.Fatalf("checkpoints = %v, want a step then the final", steer.checkpoints)
	}
	var applied []Event
	for _, event := range sink.all() {
		if event.Kind == EventKindSteerApplied {
			applied = append(applied, event)
		}
	}
	if len(applied) != 1 || applied[0].Text != "what time is it?" || applied[0].Args["handled_by_steer_reply"] != 1 {
		t.Fatalf("steer_applied events = %#v", applied)
	}
}

func TestRun_FinalContinuesWhenAnySteerInputIsLeftToTheRun(t *testing.T) {
	client := newMockClient(finalResponse("draft"), finalResponse("revised"))
	engine := New(client, baseRegistry(), baseCfg(), DefaultPromptSpec())
	steer := &settledSteerSource{settled: [][]SteerItem{
		nil,
		{
			{Input: "what time is it?", Sidecar: true, Handled: true, Reply: "It is noon.", Tools: []string{"work_thread: done: topic t-9"}},
			{Input: "use metric units", Sidecar: true, Reply: "The task will switch to metric."},
			{Input: "raw note"},
		},
	}}
	final, _, err := engine.Run(context.Background(), "test", RunOptions{SteerSource: steer})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, _ := final.Output.(string); got != "revised" {
		t.Fatalf("final = %#v, want revised", final)
	}
	calls := client.allCalls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	messages := calls[1].Messages
	tail := messages[len(messages)-4:]
	if tail[0].Role != "assistant" || !strings.Contains(tail[0].Content, "draft") {
		t.Fatalf("the answer given is not kept before the steer notes: %#v", tail[0])
	}
	for _, want := range []string{"[[ Runtime Steer: Already Handled ]]", "do NOT answer it again", "do not start another work_thread", "what time is it?", "work_thread: done: topic t-9", "It is noon."} {
		if !strings.Contains(tail[1].Content, want) {
			t.Errorf("handled note misses %q:\n%s", want, tail[1].Content)
		}
	}
	for _, want := range []string{"[[ Runtime Steer ]]", "Apply it to this same turn", "use metric units", "The task will switch to metric.", "do not repeat the actions it already completed"} {
		if !strings.Contains(tail[2].Content, want) {
			t.Errorf("apply note misses %q:\n%s", want, tail[2].Content)
		}
	}
	if tail[3].Content != formatSteerMessage("raw note") {
		t.Fatalf("an input nothing replied to = %q, want it as it came", tail[3].Content)
	}
}

func TestRun_PrefixRunSendsTheOtherRunsCachedPrefix(t *testing.T) {
	reg := baseRegistry()
	reg.Register(&mockTool{name: "read_file", result: "ok"})
	ctrl := &llm.CacheControl{TTL: "5m"}
	client := newMockClient(finalResponse("main done"))
	engine := New(client, reg, baseCfg(), DefaultPromptSpec(), WithSystemPromptCacheControl(ctrl))
	var prefix *RunPrefix
	_, _, err := engine.Run(context.Background(), "main task", RunOptions{
		SessionID:         "conv-1",
		Model:             "model-a",
		Scene:             "console.loop",
		History:           []llm.Message{{Role: "user", Content: "earlier question"}, {Role: "assistant", Content: "earlier answer"}},
		Meta:              map[string]any{"trigger": "ui"},
		AfterHistoryNotes: []string{"main note"},
		OnPrefix:          func(p RunPrefix) { prefix = &p },
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if prefix == nil || len(prefix.Messages) != 3 || prefix.Model != "model-a" || prefix.Scene != "console.loop" || prefix.SessionID != "conv-1" {
		t.Fatalf("prefix = %+v", prefix)
	}

	// The other run has its own registry: what it sends first is the prefix all the same.
	sideClient := newMockClient(finalResponse("side done"))
	side := New(sideClient, baseRegistry(), Config{MaxSteps: 2}, DefaultPromptSpec(), WithSystemPromptCacheControl(ctrl))
	onPrefixCalled := false
	final, _, err := side.RunSidecar(context.Background(), "side question", RunOptions{
		Prefix:            prefix,
		Model:             "ignored",
		Scene:             "ignored",
		Meta:              map[string]any{"trigger": "ui"},
		AfterHistoryNotes: []string{"side note"},
		CurrentMessage:    &llm.Message{Role: "user", Content: "side question"},
		OnPrefix:          func(RunPrefix) { onPrefixCalled = true },
	})
	if err != nil {
		t.Fatalf("RunSidecar() error = %v", err)
	}
	if got, _ := final.Output.(string); got != "side done" || onPrefixCalled {
		t.Fatalf("final = %#v, OnPrefix called = %v", final, onPrefixCalled)
	}
	mainReq, sideReq := client.allCalls()[0], sideClient.allCalls()[0]
	if sideReq.Model != mainReq.Model || sideReq.Scene != mainReq.Scene || sideReq.SessionID != mainReq.SessionID {
		t.Fatalf("side request = %q/%q/%q, want the main run's", sideReq.Model, sideReq.Scene, sideReq.SessionID)
	}
	hasReadFile := false
	for _, tool := range sideReq.Tools {
		hasReadFile = hasReadFile || tool.Name == "read_file"
	}
	if !reflect.DeepEqual(sideReq.Tools, mainReq.Tools) || !hasReadFile {
		t.Fatalf("side tools differ from the main run's, or miss its read_file")
	}
	// Everything before mister_morph_meta, with the history cache marker on the same message.
	if !reflect.DeepEqual(sideReq.Messages[:3], mainReq.Messages[:3]) {
		t.Fatalf("side prefix differs:\nmain=%+v\nside=%+v", mainReq.Messages[:3], sideReq.Messages[:3])
	}
	marked := sideReq.Messages[2]
	if len(marked.Parts) == 0 || marked.Parts[len(marked.Parts)-1].CacheControl == nil {
		t.Fatalf("the history cache marker is missing on the last prefix message: %+v", marked)
	}
	if !strings.Contains(sideReq.Messages[3].Content, "mister_morph_meta") || sideReq.Messages[4].Content != "side note" || sideReq.Messages[5].Content != "side question" || len(sideReq.Messages) != 6 {
		t.Fatalf("side messages after the prefix = %+v", sideReq.Messages[3:])
	}
}

func TestRun_NoApprovalsRefusesInsteadOfPausing(t *testing.T) {
	approvals, err := guard.NewFileApprovalStore(filepath.Join(t.TempDir(), "guard_approvals.json"), filepath.Join(t.TempDir(), ".locks"))
	if err != nil {
		t.Fatal(err)
	}
	newEngine := func(client llm.Client, tool *mockTool) *Engine {
		reg := baseRegistry()
		reg.Register(tool)
		g := guard.New(guard.Config{Enabled: true, Approvals: guard.ApprovalsConfig{Enabled: true}}, nil, approvals)
		return New(client, reg, baseCfg(), DefaultPromptSpec(), WithGuard(g))
	}
	bashCall := llm.Result{ToolCalls: []llm.ToolCall{{ID: "call_bash", Name: "bash", Arguments: map[string]any{"cmd": "echo ok"}}}}

	// As any run: the call pauses the run for the user's approval.
	paused, _, err := newEngine(newMockClient(bashCall), &mockTool{name: "bash", result: "ran"}).Run(context.Background(), "test", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if _, ok := paused.Output.(PendingOutput); !ok {
		t.Fatalf("final = %#v, want a pending approval (the guard asks for this call)", paused)
	}

	client := newMockClient(bashCall, finalResponse("done without it"))
	final, runCtx, err := newEngine(client, &mockTool{name: "bash", result: "ran"}).Run(context.Background(), "test", RunOptions{NoApprovals: true})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, _ := final.Output.(string); got != "done without it" {
		t.Fatalf("final = %#v, want the run to go on", final)
	}
	if len(runCtx.Steps) != 1 || runCtx.Steps[0].Error == nil || !strings.Contains(runCtx.Steps[0].Observation, "needs the user's approval") {
		t.Fatalf("steps = %+v, want the call refused", runCtx.Steps)
	}
}

// A run on another run's prefix has no history of its own: its context notes (WithRunContext) are
// found with the history the prefix carries, without the summary of compacted context.
func TestRun_PrefixRunFindsItsContextNotesWithThePrefixHistory(t *testing.T) {
	history := []llm.Message{
		{Role: "user", Content: "too old to count"},
		{Role: "user", Content: "earlier question"},
		{Role: "assistant", Content: "earlier answer"},
	}
	for _, tc := range []struct {
		name       string
		checkpoint bool
	}{
		{name: "history only"},
		{name: "after a checkpoint", checkpoint: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mainInput RunInput
			engine := New(newMockClient(finalResponse("main done")), baseRegistry(), baseCfg(), DefaultPromptSpec(),
				WithSystemPromptCacheControl(&llm.CacheControl{TTL: "5m"}),
				WithRunContext(func(_ context.Context, in RunInput) []string { mainInput = in; return nil }))
			opts := RunOptions{
				History: append([]llm.Message(nil), history...),
				Meta:    map[string]any{"trigger": "ui"},
			}
			if tc.checkpoint {
				store := newRunLocalCheckpointStore()
				now := time.Now().UTC()
				if err := store.Save(context.Background(), 0, ContextCheckpoint{
					Version: 1, Revision: 1, CompactionCount: 1, CreatedAt: now, UpdatedAt: now,
					Message: llm.Message{Role: "user", Content: `{"context_checkpoint":{"summary":"Earlier: a long talk."}}`},
				}); err != nil {
					t.Fatal(err)
				}
				opts.ContextCheckpointStore = store
			}
			var prefix *RunPrefix
			opts.OnPrefix = func(p RunPrefix) { prefix = &p }
			if _, _, err := engine.Run(context.Background(), "main task", opts); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			wantMessages := 1 + len(history)
			if tc.checkpoint {
				wantMessages++
			}
			if prefix == nil || len(prefix.Messages) != wantMessages || prefix.hasCheckpoint != tc.checkpoint {
				t.Fatalf("prefix = %+v, want %d messages", prefix, wantMessages)
			}
			if len(mainInput.History) != len(history) {
				t.Fatalf("the main run's context history = %+v", mainInput.History)
			}

			var sideInput RunInput
			calls := 0
			sideClient := newMockClient(finalResponse("side done"))
			side := New(sideClient, baseRegistry(), Config{MaxSteps: 2}, DefaultPromptSpec(),
				WithRunContext(func(_ context.Context, in RunInput) []string {
					sideInput = in
					calls++
					return []string{"side context note"}
				}))
			current := &llm.Message{Role: "user", Content: "side question"}
			if _, _, err := side.RunSidecar(context.Background(), "side question", RunOptions{
				Prefix:            prefix,
				History:           []llm.Message{{Role: "user", Content: "not the prefix's history"}},
				Meta:              map[string]any{"trigger": "ui"},
				AfterHistoryNotes: []string{"side note"},
				CurrentMessage:    current,
			}); err != nil {
				t.Fatalf("RunSidecar() error = %v", err)
			}
			if calls != 1 || sideInput.Task != "side question" || sideInput.Current != current {
				t.Fatalf("context input = %+v (calls %d), want the side run's task and current message", sideInput, calls)
			}
			if len(sideInput.History) != len(history) {
				t.Fatalf("context history = %+v, want the prefix's %d history messages", sideInput.History, len(history))
			}
			for i, want := range history {
				got := sideInput.History[i]
				text := got.Content
				for _, part := range got.Parts {
					if part.Type == llm.PartTypeText {
						text = part.Text
					}
				}
				if got.Role != want.Role || text != want.Content {
					t.Fatalf("context history[%d] = %+v, want %+v", i, got, want)
				}
			}
			// The prefix itself is sent as it was, with the notes after mister_morph_meta.
			sideReq := sideClient.allCalls()[0]
			if !reflect.DeepEqual(sideReq.Messages[:wantMessages], prefix.Messages) {
				t.Fatalf("side prefix differs:\nwant=%+v\ngot =%+v", prefix.Messages, sideReq.Messages[:wantMessages])
			}
			tail := sideReq.Messages[wantMessages:]
			if len(tail) != 4 || !strings.Contains(tail[0].Content, "mister_morph_meta") || tail[1].Content != "side context note" || tail[2].Content != "side note" || tail[3].Content != "side question" {
				t.Fatalf("side messages after the prefix = %+v", tail)
			}
		})
	}

	t.Run("a prefix without history, or with counts out of range", func(t *testing.T) {
		system := llm.Message{Role: "system", Content: "s"}
		summary := llm.Message{Role: "user", Content: "summary"}
		turn := llm.Message{Role: "user", Content: "turn"}
		for _, tc := range []struct {
			messages   []llm.Message
			fixed      int
			checkpoint bool
			want       int
		}{
			{[]llm.Message{system}, 1, false, 0},
			{[]llm.Message{system, summary}, 1, true, 0},
			{[]llm.Message{system, summary, turn}, 1, true, 1},
			{[]llm.Message{system, turn}, 1, false, 1},
			{[]llm.Message{system}, 1, true, 0},
			{[]llm.Message{system, turn}, 7, false, 0},
			{[]llm.Message{system, turn}, -3, false, 2},
			{nil, 0, true, 0},
		} {
			if got := prefixHistory(tc.messages, tc.fixed, tc.checkpoint); len(got) != tc.want {
				t.Errorf("prefixHistory(%d messages, fixed %d, checkpoint %v) = %d messages, want %d", len(tc.messages), tc.fixed, tc.checkpoint, len(got), tc.want)
			}
		}
	})
}
