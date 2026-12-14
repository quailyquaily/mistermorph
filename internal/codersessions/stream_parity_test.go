package codersessions

import (
	"context"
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
