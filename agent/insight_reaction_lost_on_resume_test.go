package agent

import (
	"context"
	"testing"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// A run that reacted (message_react succeeded) may end with an empty final: the reaction was the
// reply (TestRunEndsWithEmptyFinalAfterReaction). The resume state carries that across an approval
// pause: the reaction was sent before the pause and is part of the same run.
func TestInsight_ReactionForgottenAcrossApprovalPause(t *testing.T) {
	store := newMemoryApprovalStore()
	g := approvalGuard(store, nil)

	var bashCalls int
	reg := tools.NewRegistry()
	reg.Register(&mockTool{name: "message_react", result: "sent emoji message: 👍"})
	reg.Register(&countingTool{name: "bash", result: "bash-result", count: &bashCalls})

	emptyFinal := llm.Result{Text: `{"type":"final","output":""}`}
	client := newMockClient(
		// The model reacts and, in the same response, calls a tool that needs approval.
		llm.Result{ToolCalls: []llm.ToolCall{
			{ID: "react-1", Name: "message_react", Arguments: map[string]any{"emoji": "👍"}},
			{ID: "bash-1", Name: "bash", Arguments: map[string]any{"cmd": "echo hi"}},
		}},
		// After the approved call ran, it ends with an empty final.
		emptyFinal,
		// What it is driven to if the empty final is refused.
		finalResponse("text the model had no wish to send"),
	)
	e := New(client, reg, Config{MaxSteps: 5, ParseRetries: 2}, DefaultPromptSpec(), WithGuard(g))

	pending, pausedCtx, err := e.Run(context.Background(), "OK OK", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	approvalID := pendingApprovalID(t, pending)
	if len(pausedCtx.Steps) != 1 || pausedCtx.Steps[0].Action != "message_react" || pausedCtx.Steps[0].Error != nil {
		t.Fatalf("steps at the pause = %#v, want the successful reaction", pausedCtx.Steps)
	}
	if err := g.ResolveApproval(context.Background(), approvalID, guard.ApprovalApproved, "tester", ""); err != nil {
		t.Fatalf("ResolveApproval() error = %v", err)
	}

	final, _, err := e.Resume(context.Background(), approvalID)
	if err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	if bashCalls != 1 {
		t.Fatalf("bash calls = %d, want 1", bashCalls)
	}

	calls := client.allCalls()
	// The request made after the resume is the one that follows the reaction.
	afterResume := calls[1]
	if err := afterResume.ValidateResult(emptyFinal); err != nil {
		t.Errorf("the request after the resume rejects an empty final although the run reacted before the pause: %v", err)
	}
	if len(calls) != 2 {
		t.Errorf("model requests = %d, want 2: the empty final after the reaction should end the run, not be refused and asked again", len(calls))
	}
	if final == nil || !final.IsLightweight {
		t.Errorf("final = %+v, want the lightweight final of a run that reacted", final)
	}
}

// The run's own progress flags are part of the resume state; a state stored before they were
// (no such fields) loads with them unset.
func TestInsight_ResumeStateCarriesRunFlags(t *testing.T) {
	store := newMemoryApprovalStore()
	var stopHookCalls []bool
	reg := tools.NewRegistry()
	reg.Register(&mockTool{name: "message_react", result: "sent"})
	reg.Register(&mockTool{name: "bash", result: "bash-result"})
	client := newMockClient(
		finalResponse("first"), // sent back by the stop hook
		llm.Result{ToolCalls: []llm.ToolCall{
			{ID: "react-1", Name: "message_react", Arguments: map[string]any{"emoji": "ok"}},
			{ID: "bash-1", Name: "bash", Arguments: map[string]any{"cmd": "echo hi"}},
		}},
		finalResponse("done"),
	)
	hook := func(_ context.Context, _ string, continued bool) string {
		stopHookCalls = append(stopHookCalls, continued)
		if !continued {
			return "go on"
		}
		return ""
	}
	e := New(client, reg, Config{MaxSteps: 6}, DefaultPromptSpec(), WithGuard(approvalGuard(store, nil)), WithStopHook(hook))

	pending, _, err := e.Run(context.Background(), "do it", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	id := pendingApprovalID(t, pending)
	rs, err := unmarshalResumeState(store.records[id].ResumeState)
	if err != nil {
		t.Fatalf("unmarshalResumeState() error = %v", err)
	}
	if !rs.Reacted || rs.StopHookContinues != 1 || rs.InsightSilentSteps != 1 {
		t.Fatalf("resume state flags = reacted %v, stop hook continues %d, insight silent steps %d; want true, 1, 1", rs.Reacted, rs.StopHookContinues, rs.InsightSilentSteps)
	}

	if err := store.Resolve(context.Background(), id, guard.ApprovalApproved, "tester", ""); err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if _, _, err := e.Resume(context.Background(), id); err != nil {
		t.Fatalf("Resume() error = %v", err)
	}
	// The hook that already kept the run going once is told so after the resume.
	if len(stopHookCalls) != 2 || stopHookCalls[0] || !stopHookCalls[1] {
		t.Fatalf("stop hook calls (continued before) = %v, want [false true]", stopHookCalls)
	}

	old, err := unmarshalResumeState([]byte(`{"v":2,"run_id":"r","model":"m","messages":[],"agent_ctx":{"task":"t","max_steps":1},"pending_tool":{"tool_call":{"tool_name":"bash"}}}`))
	if err != nil {
		t.Fatalf("unmarshalResumeState(old state) error = %v", err)
	}
	if old.Reacted || old.StopHookContinues != 0 || old.InsightSilentSteps != 0 || old.InsightReminded {
		t.Fatalf("old state flags = %+v, want all unset", old)
	}
}
