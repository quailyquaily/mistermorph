package agent

import (
	"context"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/tools"
)

type envTool struct{ seen map[string]string }

func (t *envTool) Name() string            { return "env_probe" }
func (t *envTool) Description() string     { return "reads the run's extra environment" }
func (t *envTool) ParameterSchema() string { return "{}" }
func (t *envTool) Execute(ctx context.Context, _ map[string]any) (string, error) {
	t.seen = shellenv.ExtraEnv(ctx)
	return "probed", nil
}

func TestToolHooksRefuseAndAnnotate(t *testing.T) {
	ran := 0
	reg := tools.NewRegistry()
	reg.Register(&countingTool{name: "alpha", result: "alpha ran", count: &ran})
	probe := &envTool{}
	reg.Register(probe)
	client := newMockClient(toolCallResponse("alpha"), toolCallResponse("env_probe"), finalResponse("done"))
	e := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithToolEnv(map[string]string{"MISTERMORPH_SESSION_ID": "console:t1"}),
		WithToolHooks(ToolHooks{
			Before: func(_ context.Context, tc ToolCall) string {
				if tc.Name == "alpha" {
					return "alpha is refused here"
				}
				return ""
			},
			After: func(_ context.Context, tc ToolCall, observation string, _ error) string {
				if tc.Name == "env_probe" && observation == "probed" {
					return "a note from the hook"
				}
				return ""
			},
		}),
	)
	if _, _, err := e.Run(context.Background(), "go", RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if ran != 0 {
		t.Fatalf("the refused tool ran %d times", ran)
	}
	calls := client.allCalls()
	if !requestContains(calls, 1, "alpha is refused here") {
		t.Fatal("the model was not told the call was refused")
	}
	if !requestContains(calls, 2, "probed\n\na note from the hook") {
		t.Fatal("the hook's note did not follow the tool's output")
	}
	if probe.seen["MISTERMORPH_SESSION_ID"] != "console:t1" {
		t.Fatalf("tool env = %v", probe.seen)
	}
}

func TestStopHookKeepsRunGoing(t *testing.T) {
	var actives []bool
	client := newMockClient(finalResponse("first"), finalResponse("second"), finalResponse("third"))
	e := New(client, baseRegistry(), baseCfg(), DefaultPromptSpec(),
		WithStopHook(func(_ context.Context, finalText string, active bool) string {
			actives = append(actives, active)
			if finalText == "first" {
				return "the page still has errors"
			}
			return ""
		}),
	)
	final, _, err := e.Run(context.Background(), "go", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := final.Output.(string); out != "second" {
		t.Fatalf("final = %v", final.Output)
	}
	if len(actives) != 2 || actives[0] || !actives[1] {
		t.Fatalf("active flags = %v", actives)
	}
	if !requestContains(client.allCalls(), 1, "the page still has errors") {
		t.Fatal("the stop hook's reason did not reach the model")
	}
}

func TestStopHookCannotLoopForever(t *testing.T) {
	asked := 0
	responses := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		responses = append(responses, "again")
	}
	client := newMockClient()
	for _, r := range responses {
		client.responses = append(client.responses, finalResponse(r))
	}
	e := New(client, baseRegistry(), Config{MaxSteps: 8}, DefaultPromptSpec(),
		WithStopHook(func(context.Context, string, bool) string {
			asked++
			return "no"
		}),
	)
	if _, _, err := e.Run(context.Background(), "go", RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if asked != maxStopHookContinues {
		t.Fatalf("stop hook asked %d times, want %d", asked, maxStopHookContinues)
	}
}
