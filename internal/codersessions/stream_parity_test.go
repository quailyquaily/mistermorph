package codersessions

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

// Regression: Claude may stream two separate text content blocks and then repeat the whole
// assistant message. A single per-turn "already streamed" flag dropped or duplicated the
// second block; deltas must concatenate to exactly the final output.
func TestClaudeTwoContentBlocksNoDuplicate(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req := fakeRequest(t, "claude", "two-blocks")
	var deltas strings.Builder
	req.Stream = func(ev Event) {
		if ev.Kind == EventTextDelta {
			deltas.WriteString(ev.Text)
		}
	}
	out, err := sessions.Run(context.Background(), "claude-two-blocks", req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if deltas.String() != out {
		t.Fatalf("deltas=%q != out=%q (duplicate or dropped text)", deltas.String(), out)
	}
}

// Regression: a sub-agent result line (non-empty parent_tool_use_id) must not end the turn,
// leak into Output or top-level text_delta, or hijack the session ID.
func TestClaudeSubagentResultDoesNotLeakOrEndTurn(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req, logPath := claudeRequest(t, "subagent-result")
	var topDeltas strings.Builder
	var reportedSessions []string
	req.Stream = func(ev Event) {
		if ev.Kind == EventTextDelta && !ev.Subagent {
			topDeltas.WriteString(ev.Text)
		}
	}
	req.Session = func(id string) {
		reportedSessions = append(reportedSessions, id)
	}
	out, err := sessions.Run(context.Background(), "claude-subagent-result", req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	const wantOutput = "Top level. Done."
	if out != wantOutput {
		t.Fatalf("out = %q, want %q", out, wantOutput)
	}
	if strings.Contains(out, "SECRET") {
		t.Fatalf("sub-agent result leaked into Output: %q", out)
	}
	if topDeltas.String() != wantOutput {
		t.Fatalf("top-level text_delta = %q, want %q", topDeltas.String(), wantOutput)
	}
	if strings.Contains(topDeltas.String(), "SECRET") {
		t.Fatalf("sub-agent result leaked into top-level text_delta: %q", topDeltas.String())
	}
	starts := claudeStarts(t, logPath)
	if len(starts) != 1 {
		t.Fatalf("starts = %v, want 1", starts)
	}
	wantSession := flagValue(starts[0], "--session-id")
	if wantSession == "" {
		t.Fatalf("missing --session-id in %v", starts[0])
	}
	if len(reportedSessions) == 0 {
		t.Fatal("expected session ID to be reported")
	}
	for _, id := range reportedSessions {
		if id != wantSession {
			t.Fatalf("reported session ID %q != top-level %q (all=%v)", id, wantSession, reportedSessions)
		}
	}
	if stored := sessions.SessionID("claude-subagent-result", "claude"); stored != wantSession {
		t.Fatalf("SessionID() = %q, want %q", stored, wantSession)
	}
}

// Regression: Claude TodoWrite must emit EventPlan from input.todos in addition to EventToolCall.
func TestClaudeTodoWriteEmitsPlanEvent(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req := fakeRequest(t, "claude", "todo-plan")
	var toolCalls, plans []Event
	req.Stream = func(ev Event) {
		switch ev.Kind {
		case EventToolCall:
			toolCalls = append(toolCalls, ev)
		case EventPlan:
			plans = append(plans, ev)
		}
	}
	if _, err := sessions.Run(context.Background(), "claude-todo-plan", req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(toolCalls) == 0 {
		t.Fatal("expected EventToolCall for TodoWrite")
	}
	if len(plans) != 1 || len(plans[0].Plan) != 2 ||
		plans[0].Plan[0].Step != "Inspect files" || plans[0].Plan[0].Status != "in_progress" ||
		plans[0].Plan[1].Step != "Run tests" || plans[0].Plan[1].Status != "pending" {
		t.Fatalf("plan events = %+v, want 2 TodoWrite steps", plans)
	}
}

// Regression: agentMessage deltas for two different messages (with item ids) must not
// pool under one key, and the concatenated deltas must equal the final output.
func TestCodexPerMessageTextNoDuplicate(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req := fakeRequest(t, "codex", "msg-ids")
	var deltas strings.Builder
	req.Stream = func(ev Event) {
		if ev.Kind == EventTextDelta {
			deltas.WriteString(ev.Text)
		}
	}
	out, err := sessions.Run(context.Background(), "codex-msg-ids", req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if deltas.String() != out {
		t.Fatalf("deltas=%q != out=%q", deltas.String(), out)
	}
}

// Regression: a partial agentMessage delta followed by a longer item/completed text must
// emit the missing suffix rather than truncating the reply to the streamed buffer.
func TestCodexPartialDeltaEmitsMissingSuffix(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req := fakeRequest(t, "codex", "partial-cmd")
	var deltas strings.Builder
	req.Stream = func(ev Event) {
		if ev.Kind == EventTextDelta {
			deltas.WriteString(ev.Text)
		}
	}
	out, err := sessions.Run(context.Background(), "codex-partial", req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out, "Hello world.") {
		t.Fatalf("out=%q, want it to contain the full reply %q", out, "Hello world.")
	}
	if deltas.String() != out {
		t.Fatalf("deltas=%q != out=%q", deltas.String(), out)
	}
}

// Regression: a codex item/completed of type "plan" must surface as EventPlan with steps,
// not fall through to an empty tool_call/tool_result.
func TestCodexPlanItemEmitsPlanEvent(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req := fakeRequest(t, "codex", "plan-item")
	var plans []Event
	req.Stream = func(ev Event) {
		if ev.Kind == EventPlan {
			plans = append(plans, ev)
		}
	}
	if _, err := sessions.Run(context.Background(), "codex-plan-item", req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(plans) == 0 || len(plans[0].Plan) == 0 {
		t.Fatalf("plan events = %+v, want plan steps", plans)
	}
}

// Regression: grok _x.ai/exit_plan_mode must emit EventPlan both when asking and when bypassing approvals.
func TestGrokExitPlanModeEmitsPlanEvent(t *testing.T) {
	for _, bypass := range []bool{false, true} {
		name := "ask"
		if bypass {
			name = "bypass"
		}
		t.Run(name, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, "grok", "plan")
			req.BypassApprovals = bypass
			if !bypass {
				req.CanAsk = true
				req.Ask = func(context.Context, Question) (Answer, error) {
					return Answer{Option: 0}, nil
				}
			}
			var plans []Event
			req.Stream = func(ev Event) {
				if ev.Kind == EventPlan {
					plans = append(plans, ev)
				}
			}
			if _, err := sessions.Run(context.Background(), "grok-plan-"+name, req); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(plans) != 1 || !strings.Contains(plans[0].Text, "Do it") || len(plans[0].Plan) == 0 {
				t.Fatalf("plan events = %+v, want EventPlan with planContent", plans)
			}
		})
	}
}

// Regression: an agy ACP permission request carrying plan content must emit EventPlan (both asking
// and bypassed), while a normal tool permission request must not falsely emit EventPlan.
func TestAgyPermissionPlanReachesStream(t *testing.T) {
	for _, bypass := range []bool{false, true} {
		name := "ask"
		if bypass {
			name = "bypass"
		}
		t.Run("plan/"+name, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, "agy", "plan-permission")
			req.agyACP = true
			req.BypassApprovals = bypass
			if !bypass {
				req.CanAsk = true
				req.Ask = func(context.Context, Question) (Answer, error) {
					return Answer{Option: 0}, nil
				}
			}
			var plans []Event
			req.Stream = func(ev Event) {
				if ev.Kind == EventPlan {
					plans = append(plans, ev)
				}
			}
			if _, err := sessions.Run(context.Background(), "agy-plan-"+name, req); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(plans) != 1 || !strings.Contains(plans[0].Text, "Edit main.go") || len(plans[0].Plan) != 2 {
				t.Fatalf("plan events = %+v, want EventPlan with 2 steps", plans)
			}
		})
	}

	t.Run("non-plan-permission-no-plan-event", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "approve")
		req.agyACP = true
		req.BypassApprovals = true
		var plans []Event
		req.Stream = func(ev Event) {
			if ev.Kind == EventPlan {
				plans = append(plans, ev)
			}
		}
		if _, err := sessions.Run(context.Background(), "agy-approve-no-plan", req); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(plans) != 0 {
			t.Fatalf("unexpected EventPlan for non-plan permission: %+v", plans)
		}
	})
}

// Regression: a first ACP tool_call notification that already carries a terminal failed status
// must emit a tool_result event (after the tool_call start event).
func TestACPToolTrackerFirstToolCallTerminalStatus(t *testing.T) {
	var tracker acpToolTracker
	var events []Event
	req := Request{
		Stream: func(ev Event) {
			events = append(events, ev)
		},
	}
	tracker.emit(
		req,
		"tool_call",
		"call-1",
		"execute",
		"false",
		"failed",
		json.RawMessage(`{"cmd":"false"}`),
		nil,
		json.RawMessage(`[{"type":"text","text":"exit 1"}]`),
	)
	if len(events) != 2 {
		t.Fatalf("events = %+v, want [EventToolCall, EventToolResult]", events)
	}
	if events[0].Kind != EventToolCall || events[0].ID != "call-1" || events[0].Input != `{"cmd":"false"}` {
		t.Fatalf("events[0] = %+v, want EventToolCall with input", events[0])
	}
	if events[1].Kind != EventToolResult || events[1].ID != "call-1" || events[1].Status != "failed" || !events[1].IsError || events[1].Output != "exit 1" {
		t.Fatalf("events[1] = %+v, want failed EventToolResult", events[1])
	}
}

// Regression: a cold-start SessionID must not be stored as confirmed or reported via Session
// when starting or opening the backend process fails.
func TestColdStartSessionIDNotStoredOrReportedOnFailedStart(t *testing.T) {
	for _, backend := range []string{"claude", "codex", "agy", "grok"} {
		t.Run(backend+"/exec-fail", func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "ok")
			req.Command = filepath.Join(t.TempDir(), "does-not-exist-binary")
			req.SessionID = "unconfirmed-seed-1"
			var reported []string
			req.Session = func(id string) { reported = append(reported, id) }
			if _, err := sessions.Run(context.Background(), "cold-fail", req); err == nil {
				t.Fatal("expected start error for missing binary")
			}
			if len(reported) != 0 {
				t.Fatalf("reported unconfirmed session IDs on failed start: %v", reported)
			}
			if stored := sessions.SessionID("cold-fail", backend); stored != "" {
				t.Fatalf("SessionID() = %q after failed cold start, want empty", stored)
			}

			// A subsequent valid turn without SessionID must start a fresh confirmed session,
			// never reusing the unconfirmed seed from the failed start.
			validReq := fakeRequest(t, backend, "ok")
			validReq.Env = append(slices.Clone(validReq.Env), "MM_CODER_FRESH_ID=confirmed-fresh")
			var freshID string
			validReq.Session = func(id string) { freshID = id }
			if out, err := sessions.Run(context.Background(), "cold-fail", validReq); err != nil || out != "done" {
				t.Fatalf("valid follow-up turn: out=%q err=%v", out, err)
			}
			if freshID == "" || freshID == "unconfirmed-seed-1" {
				t.Fatalf("freshID = %q, want backend-confirmed id != unconfirmed-seed-1", freshID)
			}
		})
	}

	for _, backend := range []string{"agy", "grok"} {
		t.Run(backend+"/auth-fail", func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "ok")
			req.SessionID = "unconfirmed-seed-auth"
			req.Env = append(slices.Clone(req.Env), "MM_CODER_AUTH=missing", "XAI_API_KEY=")
			var reported []string
			req.Session = func(id string) { reported = append(reported, id) }
			if _, err := sessions.Run(context.Background(), "cold-auth-fail", req); err == nil {
				t.Fatal("expected auth error")
			}
			if len(reported) != 0 {
				t.Fatalf("reported unconfirmed session IDs on auth failure: %v", reported)
			}
			if stored := sessions.SessionID("cold-auth-fail", backend); stored != "" {
				t.Fatalf("SessionID() = %q after auth failure, want empty", stored)
			}
		})
	}
}

func round5Request(t *testing.T, backend, mode string, extraEnv ...string) Request {
	t.Helper()
	env := append(os.Environ(), "MM_CODER_ROUND5_FAKE="+mode)
	env = append(env, extraEnv...)
	return Request{
		Backend:         backend,
		Command:         os.Args[0],
		CWD:             t.TempDir(),
		Task:            "probe",
		Env:             env,
		BypassApprovals: true,
	}
}

func runRound5Fake(mode string) {
	writeJSON := func(v any) {
		b, _ := json.Marshal(v)
		os.Stdout.Write(append(b, '\n'))
	}
	appendLog := func(entry string) {
		if p := os.Getenv("MM_R5_LOG"); p != "" {
			f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err == nil {
				_, _ = f.WriteString(entry + "\n")
				_ = f.Close()
			}
		}
	}
	switch mode {
	case "claude-SyncClose":
		// Read one user line, emit one text_delta, then wait until stdin closes.
		var buf [4096]byte
		_, _ = os.Stdin.Read(buf[:])
		writeJSON(map[string]any{"type": "system", "subtype": "init", "session_id": "s-sync"})
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text"}}})
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "hi"}}})
		for {
			if _, err := os.Stdin.Read(buf[:]); err != nil {
				return
			}
		}
	case "codex-StuckStdin":
		// Perform initialize + thread/start + turn/start, then ask a question and STOP reading stdin.
		dec := json.NewDecoder(os.Stdin)
		for i := 0; i < 4; i++ {
			var m message
			if dec.Decode(&m) != nil {
				return
			}
			switch m.Method {
			case "initialize":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"protocolVersion": 1}})
			case "initialized":
			case "thread/start":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"thread": map[string]any{"id": "t-stuck"}, "model": "gpt-5"}})
			case "turn/start":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"turn": map[string]any{"id": "1"}}})
				writeJSON(map[string]any{"id": 99, "method": "item/tool/requestUserInput", "params": map[string]any{
					"questions": []any{map[string]any{"id": "q1", "question": "Give big answer"}},
				}})
			}
		}
		// Never read stdin again until killed.
		select {}
	case "acp-PlanCancelOrUsage":
		dec := json.NewDecoder(os.Stdin)
		var promptID json.RawMessage
		for {
			var m message
			if dec.Decode(&m) != nil {
				return
			}
			if len(m.ID) > 0 && m.Method == "" {
				appendLog("reply:" + string(m.Result))
				continue
			}
			appendLog("method:" + m.Method)
			switch m.Method {
			case "initialize":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{}}})
			case "session/new":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"sessionId": "acp-s1", "models": map[string]any{"currentModelId": "m1"}}})
			case "session/prompt":
				promptID = m.ID
				if os.Getenv("MM_R5_BACKEND") == "grok" {
					writeJSON(map[string]any{"id": 77, "method": "_x.ai/exit_plan_mode", "params": map[string]any{"planContent": "1. Step A\n2. Step B"}})
				} else {
					writeJSON(map[string]any{"id": 77, "method": "session/request_permission", "params": map[string]any{
						"planContent": "1. Step A\n2. Step B",
						"toolCall":    map[string]any{"title": "Approve plan", "kind": "plan"},
						"options":     []any{map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"}},
					}})
				}
			case "session/cancel":
				if os.Getenv("MM_R5_BACKEND") == "grok" {
					writeJSON(map[string]any{"id": promptID, "result": map[string]any{
						"stopReason": "cancelled",
						"_meta":      map[string]any{"modelId": "grok-4", "usage": map[string]any{"inputTokens": 120, "outputTokens": 18}},
					}})
				} else {
					writeJSON(map[string]any{"id": promptID, "result": map[string]any{
						"stopReason": "cancelled",
						"usage":      map[string]any{"inputTokens": 100, "outputTokens": 15},
					}})
				}
			}
		}
	case "claude-Crash17":
		appendLog(strings.Join(os.Args[1:], " "))
		var buf [4096]byte
		_, _ = os.Stdin.Read(buf[:])
		os.Exit(17)
	case "claude-Garbage":
		var buf [4096]byte
		_, _ = os.Stdin.Read(buf[:])
		os.Stdout.WriteString("garbage\n")
		os.Exit(1)
	case "claude-MidDeltaHold":
		appendLog(strings.Join(os.Args[1:], " "))
		dec := json.NewDecoder(os.Stdin)
		var u map[string]any
		if dec.Decode(&u) != nil {
			return
		}
		if slices.Contains(os.Args[1:], "--resume") {
			idx := slices.Index(os.Args[1:], "--resume")
			sid := os.Args[1:][idx+1]
			writeJSON(map[string]any{"type": "assistant", "session_id": sid, "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "resumed-ok"}}}})
			writeJSON(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "resumed-ok", "session_id": sid})
			return
		}
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text"}}})
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "partial"}}})
		for dec.Decode(&u) == nil {
		}
	case "claude-TwoBlockPartial":
		var buf [4096]byte
		_, _ = os.Stdin.Read(buf[:])
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text"}}})
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "Hello "}}})
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "text"}}})
		writeJSON(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "text_delta", "text": "wor"}}})
		writeJSON(map[string]any{"type": "assistant", "session_id": "s-2b", "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "text", "text": "Hello "},
			map[string]any{"type": "text", "text": "world"},
		}}})
		writeJSON(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "Hello world", "session_id": "s-2b"})
	case "codex-IdlessAfterComplete":
		dec := json.NewDecoder(os.Stdin)
		for {
			var m message
			if dec.Decode(&m) != nil {
				return
			}
			switch m.Method {
			case "initialize":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"protocolVersion": 1}})
			case "account/rateLimits/read":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{}})
			case "thread/start":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"thread": map[string]any{"id": "t-idless"}, "model": "gpt-5"}})
			case "turn/start":
				writeJSON(map[string]any{"id": m.ID, "result": map[string]any{"turn": map[string]any{"id": "1"}}})
				writeJSON(map[string]any{"method": "item/started", "params": map[string]any{"threadId": "t-idless", "turnId": "1", "item": map[string]any{"id": "m1", "type": "agentMessage"}}})
				writeJSON(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{"threadId": "t-idless", "turnId": "1", "delta": "A"}})
				writeJSON(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": "t-idless", "turnId": "1", "item": map[string]any{"id": "m1", "type": "agentMessage", "text": "A"}}})
				// Next message has an id-less delta with no item/started, then item/completed for m2.
				writeJSON(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{"threadId": "t-idless", "turnId": "1", "delta": "B"}})
				writeJSON(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": "t-idless", "turnId": "1", "item": map[string]any{"id": "m2", "type": "agentMessage", "text": "Beta"}}})
				writeJSON(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "t-idless", "turn": map[string]any{"id": "1", "status": "completed"}}})
			}
		}
	}
}

func TestTwoCallbacksClosingSimultaneouslyDoNotDeadlock(t *testing.T) {
	var sessions Sessions
	ready := make(chan struct{}, 2)
	proceed := make(chan struct{})
	done := make(chan error, 2)

	for _, scope := range []string{"s-a", "s-b"} {
		req := round5Request(t, "claude", "claude-SyncClose")
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				ready <- struct{}{}
				<-proceed
				sessions.Close()
			}
		}
		go func(sc string, r Request) {
			_, err := sessions.Run(context.Background(), sc, r)
			done <- err
		}(scope, req)
	}

	<-ready
	<-ready
	close(proceed)

	timeout := time.After(3 * time.Second)
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-timeout:
			t.Fatal("deadlock when two concurrent session callbacks both called Close()")
		}
	}
}

func TestBlockedReplyUnblocksOnContextCancel(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := round5Request(t, "codex", "codex-StuckStdin")
	req.BypassApprovals = false
	req.CanAsk = true
	big := strings.Repeat("x", 2<<20) // 2 MiB > OS pipe buffer
	req.Ask = func(context.Context, Question) (Answer, error) {
		time.AfterFunc(40*time.Millisecond, cancel)
		return Answer{Option: -1, Text: big}, nil
	}

	start := time.Now()
	_, err := sessions.Run(ctx, "stuck-reply", req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("blocked reply took %v after cancel, want prompt interrupt", elapsed)
	}
}

func TestPlanCallbackCancelSkipsAutoApprovalAndPreservesCancelUsage(t *testing.T) {
	for _, backend := range []string{"agy", "grok"} {
		t.Run(backend, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			logPath := filepath.Join(t.TempDir(), "acp.log")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			req := round5Request(t, backend, "acp-PlanCancelOrUsage", "MM_R5_LOG="+logPath, "MM_R5_BACKEND="+backend)
			if backend == "agy" {
				req.agyACP = true
			}
			req.BypassApprovals = true
			var gotUsage coderusage.Run
			req.Report = func(r coderusage.Run, _ *coderusage.Quota) { gotUsage = r }
			req.Stream = func(ev Event) {
				if ev.Kind == EventPlan {
					cancel()
				}
			}

			_, err := sessions.Run(ctx, "plan-cancel-"+backend, req)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			rawLog, _ := os.ReadFile(logPath)
			logText := string(rawLog)
			if strings.Contains(logText, `"selected"`) || strings.Contains(logText, `"approved"`) {
				t.Fatalf("auto-approval was sent after EventPlan cancelled the turn:\n%s", logText)
			}
			if len(gotUsage.Models) != 1 || gotUsage.Models[0].InputTokens <= 0 || gotUsage.Models[0].OutputTokens <= 0 {
				t.Fatalf("cancelled turn dropped usage: %+v", gotUsage)
			}
		})
	}
}

func TestClaudeRound5EdgeCases(t *testing.T) {
	t.Run("cold-start abnormal crash does not resubmit task", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		logPath := filepath.Join(t.TempDir(), "crash.log")
		req := round5Request(t, "claude", "claude-Crash17", "MM_R5_LOG="+logPath)
		req.SessionID = "seed-crash-17"
		if _, err := sessions.Run(context.Background(), "crash-17", req); err == nil {
			t.Fatal("expected error from exit 17")
		}
		raw, _ := os.ReadFile(logPath)
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 1 {
			t.Fatalf("process launched %d times (%v), want 1 (must not re-run task on non-missing crash)", len(lines), lines)
		}
	})

	t.Run("garbage stdout does not confirm candidate SessionID", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := round5Request(t, "claude", "claude-Garbage")
		req.SessionID = "garbage-seed"
		var reported []string
		req.Session = func(id string) { reported = append(reported, id) }
		if _, err := sessions.Run(context.Background(), "garbage-scope", req); err == nil {
			t.Fatal("expected error")
		}
		if len(reported) != 0 || sessions.SessionID("garbage-scope", "claude") != "" {
			t.Fatalf("garbage output confirmed seed: reported=%v stored=%q", reported, sessions.SessionID("garbage-scope", "claude"))
		}
	})

	t.Run("cancel after first text_delta marks session resumable", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		logPath := filepath.Join(t.TempDir(), "resume.log")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		req := round5Request(t, "claude", "claude-MidDeltaHold", "MM_R5_LOG="+logPath)
		var firstID string
		req.Session = func(id string) { firstID = id }
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				cancel()
			}
		}
		if _, err := sessions.Run(ctx, "mid-delta-resume", req); !errors.Is(err, context.Canceled) {
			t.Fatalf("turn 1 err = %v, want context.Canceled", err)
		}
		if firstID == "" {
			t.Fatal("expected session ID on turn 1")
		}

		req2 := req
		req2.Stream = nil
		req2.Session = nil
		out, err := sessions.Run(context.Background(), "mid-delta-resume", req2)
		if err != nil || out != "resumed-ok" {
			t.Fatalf("turn 2 out=%q err=%v, want resumed-ok", out, err)
		}
		raw, _ := os.ReadFile(logPath)
		if !strings.Contains(string(raw), "--resume "+firstID) {
			t.Fatalf("turn 2 did not pass --resume %s:\n%s", firstID, string(raw))
		}
	})

	t.Run("two-block partial deltas emit per-block missing suffix", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := round5Request(t, "claude", "claude-TwoBlockPartial")
		var deltas strings.Builder
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				deltas.WriteString(ev.Text)
			}
		}
		out, err := sessions.Run(context.Background(), "two-block-partial", req)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if out != "Hello world" || deltas.String() != "Hello world" {
			t.Fatalf("out=%q deltas=%q, want Hello world", out, deltas.String())
		}
	})
}

func TestCodexIDLessDeltaAfterCompletedMessage(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req := round5Request(t, "codex", "codex-IdlessAfterComplete")
	var deltas strings.Builder
	req.Stream = func(ev Event) {
		if ev.Kind == EventTextDelta {
			deltas.WriteString(ev.Text)
		}
	}
	out, err := sessions.Run(context.Background(), "codex-idless-after-complete", req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	const want = "A\n\nBeta"
	if out != want || deltas.String() != want {
		t.Fatalf("out=%q deltas=%q, want %q", out, deltas.String(), want)
	}
}

// Muse Code and GitHub Copilot CLI speak the same ACP session updates through the shared stream
// code: the same updates must give the same events, notes, steps and text, byte for byte, with
// and without a stream consumer.
func TestMuseStreamParityWithCopilot(t *testing.T) {
	type capture struct {
		Out    string
		Events []Event
		Notes  []string
		Steps  []string
	}
	run := func(t *testing.T, req Request, stream bool) []byte {
		t.Helper()
		var sessions Sessions
		defer sessions.Close()
		var got capture
		req.Task = "stream-rich"
		req.BypassApprovals = true
		if stream {
			req.Stream = func(ev Event) { got.Events = append(got.Events, ev) }
		}
		req.Note = func(s string) { got.Notes = append(got.Notes, s) }
		req.Progress = func(s string) { got.Steps = append(got.Steps, s) }
		out, err := sessions.Run(context.Background(), "parity", req)
		if err != nil {
			t.Fatalf("%s Run() error = %v", req.Backend, err)
		}
		got.Out = out
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, stream := range []bool{true, false} {
		name := "stream"
		if !stream {
			name = "no stream"
		}
		t.Run(name, func(t *testing.T) {
			copilot := run(t, Request{Backend: "copilot", Command: os.Args[0], CWD: t.TempDir(), Env: copilotTestEnv(t)}, stream)
			muse := run(t, museRequest(t, ""), stream)
			if string(muse) != string(copilot) {
				t.Fatalf("muse and copilot differ:\n muse    %s\n copilot %s", muse, copilot)
			}
			var got capture
			if err := json.Unmarshal(muse, &got); err != nil {
				t.Fatal(err)
			}
			if got.Out != "Checking files.\n\nAll tests pass." {
				t.Fatalf("out = %q", got.Out)
			}
			if !stream {
				return
			}
			var text strings.Builder
			kinds := map[EventKind]int{}
			for _, ev := range got.Events {
				kinds[ev.Kind]++
				if ev.Kind == EventTextDelta {
					text.WriteString(ev.Text)
				}
			}
			if text.String() != got.Out {
				t.Fatalf("streamed text %q != output %q", text.String(), got.Out)
			}
			if kinds[EventThinkingDelta] != 1 || kinds[EventPlan] != 1 || kinds[EventToolCall] != 1 || kinds[EventToolResult] != 1 {
				t.Fatalf("event kinds = %v", kinds)
			}
		})
	}
}
