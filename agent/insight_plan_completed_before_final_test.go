package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// Only the final that ends the run completes the plan. A final the engine sends back (here: the
// task asked for a file the run never wrote) leaves the plan's unfinished steps as they were: the
// run goes on, and here it then fails.
func TestInsight_PlanMarkedCompletedByRejectedFinal(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "report.md")
	if _, err := os.Stat(target); err == nil {
		t.Fatal("target exists before the run")
	}

	reg := tools.NewRegistry()
	reg.Register(&mockTool{name: "write_file", result: "ok"})

	plan := llm.Result{Text: `{"type":"plan","reasoning":"r","steps":[{"step":"collect","status":"in_progress"},{"step":"write the report","status":"pending"}]}`}
	client := newMockClient(
		plan,
		finalResponse("first try"),
		finalResponse("second try"),
		finalResponse("third try"),
		finalResponse("fourth try"),
	)
	e := New(client, reg, Config{MaxSteps: 8}, DefaultPromptSpec())

	// What the plan looks like at the model request that follows the first rejected final.
	var afterRejectedFinal []string
	requests := 0
	hook := func(_ context.Context, _ int, agentCtx *Context, _ *[]llm.Message) error {
		requests++
		if requests == 3 && agentCtx.Plan != nil {
			for _, step := range agentCtx.Plan.Steps {
				afterRejectedFinal = append(afterRejectedFinal, step.Status)
			}
		}
		return nil
	}
	WithHook(hook)(e)

	final, agentCtx, err := e.Run(context.Background(), "collect the numbers and write it to "+target, RunOptions{})
	if !errors.Is(err, ErrFileWriteUnsatisfied) {
		t.Fatalf("Run() final=%+v error = %v, want ErrFileWriteUnsatisfied (the file was never written)", final, err)
	}
	t.Logf("plan statuses while the run was sent back to work: %v", afterRejectedFinal)

	for i, status := range afterRejectedFinal {
		if status == PlanStatusCompleted {
			t.Errorf("after the first rejected final, plan step %d is %q while the run is still working: no step did any work (0 tool calls)", i, status)
		}
	}
	for i, step := range agentCtx.Plan.Steps {
		if step.Status == PlanStatusCompleted {
			t.Errorf("the run failed (%v), yet plan step %d %q is %q with %d tool calls", ErrFileWriteUnsatisfied, i, step.Step, step.Status, step.ToolCalls)
		}
	}
}
