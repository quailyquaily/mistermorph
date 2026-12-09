package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// Nobody resumes a paused subtask, so a subtask does not pause for an approval: its tool call
// does not run, no approval is left pending, and the spawn result is a failure that tells the
// parent to make the call itself.
func TestInsight_SubtaskPendingApprovalReportedDone(t *testing.T) {
	store := newMemoryApprovalStore()
	g := approvalGuard(store, nil)

	var bashCalls int
	registry := tools.NewRegistry()
	registry.Register(&countingTool{name: "bash", result: "bash-result", count: &bashCalls})

	// The subtask runs on the engine's client: its first (and only) response calls bash.
	client := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "bash-1", Name: "bash", Arguments: map[string]any{"cmd": "echo hi"}}}},
		finalResponse("should never be reached"),
	)
	engine := New(client, registry, Config{MaxSteps: 4}, DefaultPromptSpec(), WithGuard(g))
	spawn, ok := engine.registry.Get("spawn")
	if !ok {
		t.Fatal("spawn tool is not registered")
	}

	observation, err := spawn.Execute(context.Background(), map[string]any{
		"task":  "run echo hi",
		"tools": []any{"bash"},
	})
	if err != nil {
		t.Fatalf("spawn Execute error = %v", err)
	}
	var result SubtaskResult
	if err := json.Unmarshal([]byte(observation), &result); err != nil {
		t.Fatalf("decode spawn result %q: %v", observation, err)
	}

	if bashCalls != 0 {
		t.Fatalf("bash ran %d times without approval", bashCalls)
	}
	if len(store.records) != 0 {
		t.Fatalf("approval records = %d, want none: nobody is asked for a subtask's approval", len(store.records))
	}
	if result.Status != SubtaskStatusFailed {
		t.Fatalf("subtask status = %q (summary %q), want %q: its only tool call needs approval and never ran", result.Status, result.Summary, SubtaskStatusFailed)
	}
	if !strings.Contains(result.Error, "approval") || !strings.Contains(result.Error, "parent") || !strings.Contains(result.Error, `"bash"`) {
		t.Fatalf("subtask error = %q, want it to name the tool, the approval it needs and the parent that must call it", result.Error)
	}
	if calls := client.allCalls(); len(calls) != 1 {
		t.Fatalf("model requests = %d, want 1: the subtask ends at the call that needs approval", len(calls))
	}
}

// A run that paused for an approval is not a finished subtask, whoever ran it.
func TestInsight_SubtaskResultFromPendingFinalFails(t *testing.T) {
	for _, schema := range []string{"", "report.v1"} {
		result := SubtaskResultFromFinal("sub-1", schema, &Final{Output: PendingOutput{Status: "pending", ApprovalRequestID: "apr_1"}})
		if result.Status != SubtaskStatusFailed || !strings.Contains(result.Error, "approval") {
			t.Fatalf("schema %q: result = status %q error %q, want a failure that names the approval", schema, result.Status, result.Error)
		}
	}
}
