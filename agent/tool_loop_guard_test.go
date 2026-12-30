package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

type loopGuardFixture struct {
	*toolLoopGuard
	observe func(string, map[string]any, string, int)
}

var testLoopGuard = func(_ *testing.T) *loopGuardFixture {
	return &loopGuardFixture{toolLoopGuard: newToolLoopGuard()}
}

// loopGuardRun drives a guard the way the loop does: check, then run or skip. It returns
// whether the call ran.
func loopGuardRun(g *loopGuardFixture, tool string, args map[string]any, observation string) (ran bool, blocked int) {
	if g.observe != nil {
		defer func() { g.observe(tool, args, observation, blocked) }()
	}
	signature := canonicalToolCallSignature(tool, args)
	if block, _ := g.check(signature, normalizedToolName(tool)); block != toolLoopNotBlocked {
		return false, g.noteSkipped(signature)
	}
	g.noteExecuted(signature, observation)
	return true, 0
}

func TestToolLoopGuardToolSearchRunsOnce(t *testing.T) {
	g := testLoopGuard(t)
	args := map[string]any{"query": "work_thread"}
	// The second result differs from the first (already_visible flips), which must not matter.
	if ran, _ := loopGuardRun(g, "tool_search", args, `{"already_visible":false}`); !ran {
		t.Fatal("first tool_search did not run")
	}
	for want := 1; want <= blockedRepeatsBeforeForceConclusion; want++ {
		ran, blocked := loopGuardRun(g, "tool_search", args, `{"already_visible":true}`)
		if ran || blocked != want {
			t.Fatalf("repeat %d: ran=%v blocked=%d, want blocked %d", want, ran, blocked, want)
		}
	}
	// Another query is another call.
	if ran, _ := loopGuardRun(g, "tool_search", map[string]any{"query": "send file"}, "{}"); !ran {
		t.Fatal("a different query did not run")
	}
	// A new call in between frees a blocked poll for one more run, but not a search: what it
	// finds does not depend on what else the run did.
	if ran, _ := loopGuardRun(g, "tool_search", args, "{}"); ran {
		t.Fatal("the first search ran again after another call")
	}
}

func TestToolLoopGuardSameResult(t *testing.T) {
	g := testLoopGuard(t)
	args := map[string]any{"cmd": "gh run view 1"}
	for i := 1; i <= identicalOutputRunsBeforeBlock; i++ {
		if ran, _ := loopGuardRun(g, "bash", args, "in_progress"); !ran {
			t.Fatalf("run %d was blocked, want %d runs", i, identicalOutputRunsBeforeBlock)
		}
	}
	if ran, blocked := loopGuardRun(g, "bash", args, "in_progress"); ran || blocked != 1 {
		t.Fatalf("run after the limit: ran=%v blocked=%d, want blocked once", ran, blocked)
	}
	// The same check with a longer wait is a different call, and runs.
	if ran, _ := loopGuardRun(g, "bash", map[string]any{"cmd": "sleep 30; gh run view 1"}, "in_progress"); !ran {
		t.Fatal("the check with a longer wait did not run")
	}
}

func TestToolLoopGuardChangedResultRestartsTheCount(t *testing.T) {
	g := testLoopGuard(t)
	args := map[string]any{"id": "job-1"}
	for i := 0; i < 3*identicalOutputRunsBeforeBlock; i++ {
		if ran, _ := loopGuardRun(g, "job_list", args, fmt.Sprintf("progress %d", i/2)); !ran {
			t.Fatalf("run %d was blocked although the result keeps changing", i+1)
		}
	}
}

func TestToolLoopGuardSameArgumentsWhateverTheResult(t *testing.T) {
	g := testLoopGuard(t)
	args := map[string]any{"cmd": "date"}
	for i := 1; i <= sameSignatureRunsBeforeBlock; i++ {
		if ran, _ := loopGuardRun(g, "bash", args, fmt.Sprintf("t=%d", i)); !ran {
			t.Fatalf("run %d was blocked, want %d runs", i, sameSignatureRunsBeforeBlock)
		}
	}
	signature := canonicalToolCallSignature("bash", args)
	if block, runs := g.check(signature, "bash"); block != toolLoopSameArguments || runs != sameSignatureRunsBeforeBlock {
		t.Fatalf("check = %v/%d, want same-arguments block at %d runs", block, runs, sameSignatureRunsBeforeBlock)
	}
	if ran, blocked := loopGuardRun(g, "bash", args, "new result"); ran || blocked != 1 {
		t.Fatalf("after argument limit: ran=%v blocked=%d", ran, blocked)
	}
}

// Editing and rerunning one test command is work, not a loop: every edit is a new call.
func TestToolLoopGuardEditAndTestIsNotALoop(t *testing.T) {
	for _, tt := range []struct {
		name   string
		output func(i int) string
	}{
		{name: "identical test output", output: func(int) string { return "FAIL TestX" }},
		{name: "changing test output", output: func(i int) string { return fmt.Sprintf("FAIL TestX (%d ms)", i) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := testLoopGuard(t)
			for i := 0; i < 25; i++ {
				if ran, _ := loopGuardRun(g, "write_file", map[string]any{"path": "a.go", "content": fmt.Sprint(i)}, "ok"); !ran {
					t.Fatalf("edit %d was blocked", i)
				}
				if ran, _ := loopGuardRun(g, "bash", map[string]any{"cmd": "go test ./..."}, tt.output(i)); !ran {
					t.Fatalf("test run %d was blocked", i)
				}
			}
		})
	}
}

func TestToolLoopGuardAlternatingCalls(t *testing.T) {
	for _, cycle := range [][]string{{"a", "b"}, {"a", "b", "c"}} {
		g := testLoopGuard(t)
		blockedAt := 0
		for round := 1; round <= identicalOutputRunsBeforeBlock+1 && blockedAt == 0; round++ {
			for _, name := range cycle {
				if ran, _ := loopGuardRun(g, "read_file", map[string]any{"path": name}, "same "+name); !ran {
					blockedAt = round
					break
				}
			}
		}
		if blockedAt != identicalOutputRunsBeforeBlock+1 {
			t.Fatalf("cycle %v: first block in round %d, want %d", cycle, blockedAt, identicalOutputRunsBeforeBlock+1)
		}
	}
}

// A blocked poll runs again once the model has done something new in between (waited, say).
func TestToolLoopGuardBlockedCallRunsAgainAfterANewCall(t *testing.T) {
	g := testLoopGuard(t)
	poll := map[string]any{"id": "job-1"}
	for i := 0; i < identicalOutputRunsBeforeBlock; i++ {
		loopGuardRun(g, "job_list", poll, "running")
	}
	if ran, blocked := loopGuardRun(g, "job_list", poll, "running"); ran || blocked != 1 {
		t.Fatalf("fifth poll: ran=%v blocked=%d, want blocked once", ran, blocked)
	}
	if ran, _ := loopGuardRun(g, "bash", map[string]any{"cmd": "sleep 60"}, ""); !ran {
		t.Fatal("the wait did not run")
	}
	if ran, _ := loopGuardRun(g, "job_list", poll, "running"); !ran {
		t.Fatal("the poll after a new call was blocked, want one more run")
	}
	// It returned the same again, so it is blocked again, and counted from one.
	if ran, blocked := loopGuardRun(g, "job_list", poll, "running"); ran || blocked != 1 {
		t.Fatalf("poll after the extra run: ran=%v blocked=%d, want blocked once", ran, blocked)
	}
	// The same wait is no longer new: it does not free the poll a second time.
	loopGuardRun(g, "bash", map[string]any{"cmd": "sleep 60"}, "")
	if ran, blocked := loopGuardRun(g, "job_list", poll, "running"); ran || blocked != 2 {
		t.Fatalf("poll after a repeated wait: ran=%v blocked=%d, want blocked twice", ran, blocked)
	}
}

func TestToolLoopGuardSkippedCallsAreNotNew(t *testing.T) {
	g := testLoopGuard(t)
	for _, path := range []string{"a", "b", "c"} {
		loopGuardRun(g, "read_file", map[string]any{"path": path}, "x")
	}
	// A refused call (an unknown tool, say) must not clear the full table.
	unknown := canonicalToolCallSignature("no_such_tool", nil)
	for want := 1; want <= 3; want++ {
		if got := g.noteSkipped(unknown); got != want {
			t.Fatalf("skipped count = %d, want %d", got, want)
		}
	}
	if len(g.streaks) != 3 {
		t.Fatalf("table holds %d calls after skipped ones, want 3", len(g.streaks))
	}
	// A fourth call that runs does clear it, and what was refused before no longer counts.
	loopGuardRun(g, "read_file", map[string]any{"path": "d"}, "x")
	if len(g.streaks) != 1 || g.skippedCount(unknown) != 0 {
		t.Fatalf("after a new call: table %d, skipped %d, want 1 and 0", len(g.streaks), g.skippedCount(unknown))
	}
}

func TestCanonicalToolCallSignature(t *testing.T) {
	a := canonicalToolCallSignature(" Read_File ", map[string]any{"path": "x", "limit": 3})
	b := canonicalToolCallSignature("read_file", map[string]any{"limit": 3, "path": "x"})
	if a == "" || a != b {
		t.Fatalf("signatures differ for the same call: %q, %q", a, b)
	}
	if c := canonicalToolCallSignature("read_file", map[string]any{"path": "y", "limit": 3}); c == a {
		t.Fatal("signature is the same for different arguments")
	}
	big := canonicalToolCallSignature("write_file", map[string]any{"content": strings.Repeat("x", 1<<20)})
	if len(big) > 64 {
		t.Fatalf("signature of a large call is %d bytes", len(big))
	}
	if canonicalToolCallSignature("  ", nil) != "" {
		t.Fatal("a call without a tool name has a signature")
	}
}

func repeatedToolCalls(name string, args map[string]any, n int) []llm.Result {
	out := make([]llm.Result, 0, n+1)
	for i := 0; i < n; i++ {
		out = append(out, llm.Result{ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("c%d", i), Name: name, Arguments: args}}})
	}
	return out
}

// A run that keeps making one call that returns the same is stopped: the call runs four times,
// is refused three times, and the model is then asked for its answer, with the call named.
func TestRunStopsAnIdenticalToolCallLoop(t *testing.T) {
	var calls int
	registry := tools.NewRegistry()
	registry.Register(&countingTool{name: "job_list", result: "running", count: &calls})
	responses := append(repeatedToolCalls("job_list", map[string]any{"id": "job-1"}, 20), finalResponse("unused"))
	wantRequests := identicalOutputRunsBeforeBlock + blockedRepeatsBeforeForceConclusion
	responses[wantRequests] = finalResponse("the job is still running")
	client := newMockClient(responses...)
	engine := New(client, registry, Config{MaxSteps: 50}, DefaultPromptSpec())

	final, runCtx, err := engine.Run(context.Background(), "wait for the job", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if calls != identicalOutputRunsBeforeBlock {
		t.Fatalf("tool ran %d times, want %d", calls, identicalOutputRunsBeforeBlock)
	}
	requests := client.allCalls()
	if len(requests) != wantRequests+1 {
		t.Fatalf("model requests = %d, want %d tool steps and the conclusion", len(requests), wantRequests)
	}
	if final == nil || final.Output != "the job is still running" {
		t.Fatalf("final = %#v, want the conclusion's answer", final)
	}
	conclusion := requests[len(requests)-1]
	if len(conclusion.Tools) != 0 {
		t.Fatalf("the conclusion request offers %d tools, want none", len(conclusion.Tools))
	}
	prompt := conclusion.Messages[len(conclusion.Messages)-1].Content
	if !strings.Contains(prompt, "job_list") || !strings.Contains(prompt, "job-1") || !strings.Contains(prompt, "still running") {
		t.Fatalf("conclusion prompt does not name the call or ask about running work:\n%s", prompt)
	}
	// The first refusal tells the model what to do instead.
	refusal := lastToolObservation(requests[identicalOutputRunsBeforeBlock+1], fmt.Sprintf("c%d", identicalOutputRunsBeforeBlock))
	if !strings.Contains(refusal, "ERR_IDENTICAL_TOOL_CALL_LOOP") || !strings.Contains(refusal, "wait longer") {
		t.Fatalf("refusal = %q, want the loop error and the way out", refusal)
	}
	if got := len(runCtx.Steps); got != wantRequests {
		t.Fatalf("recorded steps = %d, want %d", got, wantRequests)
	}
}

// A call that is refused every time (here: a tool the run does not have) ends the same way,
// without waiting for the step limit.
func TestRunStopsRepeatingARefusedCall(t *testing.T) {
	responses := append(repeatedToolCalls("no_such_tool", map[string]any{"x": 1}, 10), finalResponse("unused"))
	responses[blockedRepeatsBeforeForceConclusion] = finalResponse("that tool is not available")
	client := newMockClient(responses...)
	engine := New(client, tools.NewRegistry(), Config{MaxSteps: 50}, DefaultPromptSpec())

	final, _, err := engine.Run(context.Background(), "use the tool", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := len(client.allCalls()); got != blockedRepeatsBeforeForceConclusion+1 {
		t.Fatalf("model requests = %d, want %d refused steps and the conclusion", got, blockedRepeatsBeforeForceConclusion)
	}
	if final == nil || final.Output != "that tool is not available" {
		t.Fatalf("final = %#v", final)
	}
}

// Making different calls between the repeats is work: the run is not stopped.
func TestRunDoesNotStopEditAndTest(t *testing.T) {
	var edits, tests int
	registry := tools.NewRegistry()
	registry.Register(&countingTool{name: "write_file", result: "ok", count: &edits})
	registry.Register(&countingTool{name: "bash", result: "FAIL TestX", count: &tests})
	var responses []llm.Result
	const rounds = 12
	for i := 0; i < rounds; i++ {
		responses = append(responses,
			llm.Result{ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("e%d", i), Name: "write_file", Arguments: map[string]any{"path": "a.go", "content": fmt.Sprint(i)}}}},
			llm.Result{ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("t%d", i), Name: "bash", Arguments: map[string]any{"cmd": "go test ./..."}}}},
		)
	}
	responses = append(responses, finalResponse("done"))
	engine := New(newMockClient(responses...), registry, Config{MaxSteps: 50}, DefaultPromptSpec())

	final, _, err := engine.Run(context.Background(), "fix the test", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if edits != rounds || tests != rounds {
		t.Fatalf("edits/tests ran %d/%d times, want %d each", edits, tests, rounds)
	}
	if final == nil || final.Output != "done" {
		t.Fatalf("final = %#v, want the model's own answer", final)
	}
}

func TestToolLoopGuardStripsVolatileJSONFieldsButPreservesDomainChanges(t *testing.T) {
	t.Run("blocks JSON polling when only volatile timing and timestamp fields change", func(t *testing.T) {
		g := testLoopGuard(t)
		args := map[string]any{"id": "job-99"}
		for i := 1; i <= identicalOutputRunsBeforeBlock; i++ {
			obs := fmt.Sprintf(`{
				"status": "running",
				"items": ["a", "b"],
				"format": "json",
				"timestamp": "2026-12-27T01:00:%02dZ",
				"duration": "%ds",
				"elapsed": %d,
				"elapsed_ms": %d,
				"updated_at": "2026-12-27T01:00:%02dZ",
				"meta": {
					"startedAt": "2026-12-27T00:59:%02dZ",
					"latencyMs": %d,
					"checked_at": %d,
					"took_ms": %d
				}
			}`, i, i, i*100, i*1000, i, i, i*5, i*10, i*15)
			if ran, _ := loopGuardRun(g, "job_list", args, obs); !ran {
				t.Fatalf("run %d was blocked prematurely", i)
			}
		}
		nextObs := `{"status":"running","items":["a","b"],"format":"json","timestamp":"2026-12-27T02:00:00Z","meta":{"latencyMs":999}}`
		ran, blocked := loopGuardRun(g, "job_list", args, nextObs)
		if ran || blocked != 1 {
			t.Fatalf("run after identical normalized JSON outputs: ran=%v blocked=%d, want false/1", ran, blocked)
		}
	})

	t.Run("does not block when genuine domain keys change including words ending in ms or at", func(t *testing.T) {
		g := testLoopGuard(t)
		args := map[string]any{"id": "job-99"}
		for i := 0; i < 3*identicalOutputRunsBeforeBlock; i++ {
			// Alternate domain fields ("items", "format", "params", "chat") while volatile keys also change.
			obs := fmt.Sprintf(
				`{"status":"running","items":["step-%d"],"params":{"retry":%d},"format":"v%d","chat":"room-%d","updated_at":"2026-12-27T01:00:%02dZ","elapsedMs":%d}`,
				i, i, i%2, i, i%60, i*50,
			)
			if ran, _ := loopGuardRun(g, "job_list", args, obs); !ran {
				t.Fatalf("run %d with genuine domain change was blocked", i+1)
			}
		}
	})

	t.Run("normalizes standalone RFC3339 and Unix-ms timestamp prefix lines on non-JSON outputs without stripping domain values", func(t *testing.T) {
		gRFC := testLoopGuard(t)
		args := map[string]any{"cmd": "check-worker"}
		for i := 1; i <= identicalOutputRunsBeforeBlock; i++ {
			obs := fmt.Sprintf("2026-12-27T12:56:%02d.123456Z\nWorker state: waiting\nQueue depth: 0", i)
			if ran, _ := loopGuardRun(gRFC, "bash", args, obs); !ran {
				t.Fatalf("RFC3339 prefix run %d blocked prematurely", i)
			}
		}
		if ran, blocked := loopGuardRun(gRFC, "bash", args, "2026-12-27T13:10:00+09:00\nWorker state: waiting\nQueue depth: 0"); ran || blocked != 1 {
			t.Fatalf("RFC3339 prefix polling: ran=%v blocked=%d, want false/1", ran, blocked)
		}

		gUnixMs := testLoopGuard(t)
		for i := 1; i <= identicalOutputRunsBeforeBlock; i++ {
			obs := fmt.Sprintf("%d\nWorker state: waiting", 1766840160000+int64(i*750))
			if ran, _ := loopGuardRun(gUnixMs, "bash", args, obs); !ran {
				t.Fatalf("Unix-ms prefix run %d blocked prematurely", i)
			}
		}
		if ran, blocked := loopGuardRun(gUnixMs, "bash", args, "1766840999999\nWorker state: waiting"); ran || blocked != 1 {
			t.Fatalf("Unix-ms prefix polling: ran=%v blocked=%d, want false/1", ran, blocked)
		}

		// Timestamps or numeric values in the body (non-prefix lines) MUST NOT be stripped.
		gBody := testLoopGuard(t)
		for i := 0; i < 3*identicalOutputRunsBeforeBlock; i++ {
			obs := fmt.Sprintf("2026-12-27T12:56:%02dZ\nLast checkpoint: 2026-12-27T12:00:%02dZ\nProcessed: %d", i%60, i%60, 1766840160000+int64(i))
			if ran, _ := loopGuardRun(gBody, "bash", args, obs); !ran {
				t.Fatalf("run %d with changing body timestamp/domain value was falsely blocked", i+1)
			}
		}
	})
}
