package codersessions

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

// Regression: an agy permission request carrying plan content must emit EventPlan (both asking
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
