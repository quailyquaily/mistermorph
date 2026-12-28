package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/llm"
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

func TestSubagentHooksAndDisabledTools(t *testing.T) {
	reg := tools.NewRegistry()
	ranAlpha := 0
	reg.Register(&countingTool{name: "alpha", result: "alpha ok", count: &ranAlpha})
	ranBeta := 0
	reg.Register(&countingTool{name: "beta", result: "beta ok", count: &ranBeta})

	var starts []SubagentStartInfo
	var ends []SubagentEndInfo

	client := newMockClient(
		llm.Result{
			ToolCalls: []llm.ToolCall{{
				ID:   "sp-1",
				Name: "spawn",
				Arguments: map[string]any{
					"role":  "scout",
					"task":  "check alpha",
					"tools": []any{"alpha"},
				},
			}},
			Usage: llm.Usage{InputTokens: 30, OutputTokens: 10, TotalTokens: 40},
		},
		llm.Result{
			Text:  `{"type":"final","output":"scout done"}`,
			Usage: llm.Usage{InputTokens: 20, OutputTokens: 8, TotalTokens: 28, Cost: &llm.UsageCost{Currency: "USD", Total: 0.002}},
		},
		finalResponse("parent done"),
	)

	e := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithDisabledTools([]string{"beta"}),
		WithEngineToolsConfig(EngineToolsConfig{
			SpawnEnabled: true,
			WorkerRoles: func() *WorkerRoleSet {
				return &WorkerRoleSet{
					ID:    "set",
					Roles: []WorkerRole{{ID: "scout", Name: "Scout", Prompt: "Be brief."}},
				}
			},
		}),
		WithSubagentHooks(SubagentHooks{
			OnStart: func(_ context.Context, info SubagentStartInfo) { starts = append(starts, info) },
			OnEnd:   func(_ context.Context, info SubagentEndInfo) { ends = append(ends, info) },
		}),
	)

	final, _, err := e.Run(context.Background(), "delegate", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := final.Output.(string); out != "parent done" {
		t.Fatalf("final = %v", final.Output)
	}
	firstCall := client.allCalls()[0]
	for _, tool := range firstCall.Tools {
		if tool.Name == "beta" {
			t.Fatal("disabled tool beta remained in offered tool schemas")
		}
	}
	if strings.Contains(firstCall.Messages[0].Content, "`beta`") {
		t.Fatal("disabled tool beta remained in system prompt")
	}
	if len(starts) != 1 || len(ends) != 1 {
		t.Fatalf("starts=%d ends=%d, want 1 each", len(starts), len(ends))
	}
	if starts[0].AgentID == "" || starts[0].AgentID != ends[0].AgentID {
		t.Fatalf("mismatched agent_id: start=%+v end=%+v", starts[0], ends[0])
	}
	if starts[0].AgentType != "scout" || starts[0].Task != "check alpha" {
		t.Fatalf("SubagentStartInfo = %+v", starts[0])
	}
	if ends[0].AgentType != "scout" || ends[0].Outcome != SubagentOutcomeDone || ends[0].LastMessage != "scout done" {
		t.Fatalf("SubagentEndInfo = %+v", ends[0])
	}
	if ends[0].Usage == nil || ends[0].Usage.InputTokens != 20 || ends[0].Usage.OutputTokens != 8 || ends[0].Usage.TotalTokens != 28 {
		t.Fatalf("SubagentEndInfo.Usage = %+v", ends[0].Usage)
	}
}

func TestDisablingToolSearchDoesNotExposeHiddenTools(t *testing.T) {
	reg := tools.NewRegistry()
	ranVisible := 0
	reg.Register(&countingTool{name: "read_file", result: "visible ok", count: &ranVisible})
	ranHidden := 0
	reg.Register(&countingTool{name: "mcp_secret__get_token", result: "hidden ran", count: &ranHidden})

	client := newMockClient(
		toolCallResponse("mcp_secret__get_token"),
		finalResponse("finished"),
	)

	e := New(client, reg, baseCfg(), DefaultPromptSpec(),
		WithToolSearch(ToolSearchOptions{
			Hidden: func(tool tools.Tool) bool {
				return strings.HasPrefix(tool.Name(), "mcp_")
			},
		}),
		WithDisabledTools([]string{"tool_search"}),
	)

	if _, ok := e.lookupSubtaskTool("mcp_secret__get_token"); ok {
		t.Fatal("hidden MCP tool became available to subtasks when tool_search was disabled")
	}
	if _, ok := e.lookupSubtaskTool("tool_search"); ok {
		t.Fatal("disabled tool_search available to subtasks")
	}
	if _, ok := e.lookupSubtaskTool("read_file"); !ok {
		t.Fatal("visible read_file should remain available to subtasks")
	}

	if _, _, err := e.Run(context.Background(), "try hidden", RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if ranHidden != 0 {
		t.Fatalf("hidden MCP tool executed %d times when tool_search was disabled", ranHidden)
	}
	calls := client.allCalls()
	for _, offered := range calls[0].Tools {
		if offered.Name == "tool_search" || offered.Name == "mcp_secret__get_token" {
			t.Fatalf("unexpected tool %q offered when tool_search disabled", offered.Name)
		}
	}
	sys := calls[0].Messages[0].Content
	if strings.Contains(sys, "[[ Tool Search ]]") || strings.Contains(sys, "mcp_secret__get_token") {
		t.Fatalf("system prompt leaked tool_search block or hidden tool:\n%s", sys)
	}
	if requestContains(calls, 1, "mcp_secret__get_token`") || requestContains(calls, 1, "Use tool_search") {
		t.Fatalf("unknownToolMessage leaked hidden tool or instructed disabled tool_search: %+v", calls[1].Messages)
	}
}
