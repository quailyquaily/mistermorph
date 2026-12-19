package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// A role that lists tools gives its subagent no other, and cannot be a coder's.
func TestRoleToolsLimitASubagent(t *testing.T) {
	roles := &WorkerRoleSet{ID: "team", Roles: []WorkerRole{
		{ID: "auditor", Name: "Auditor", UseWhen: "Reviews.", Tools: []string{"read_file"}},
		{ID: "builder", Name: "Builder", UseWhen: "Builds."},
	}}
	run := func(t *testing.T, args map[string]any) (string, *mockClient) {
		t.Helper()
		// A named profile puts the subagent on its own client.
		args["model_profile"] = "fast"
		registry := tools.NewRegistry()
		registry.Register(&namedTool{name: "read_file"})
		registry.Register(&namedTool{name: "bash"})
		parent := newMockClient(
			llm.Result{ToolCalls: []llm.ToolCall{{ID: "s1", Name: "spawn", Arguments: args}}},
			finalResponse("done"),
		)
		sub := newMockClient(finalResponse("looked"))
		engine := New(parent, registry, Config{MaxSteps: 4, DefaultModel: "main"}, DefaultPromptSpec(),
			WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, WorkerRoles: rolesOf(roles)}),
			WithSubtaskProfileResolver(func(context.Context, string) (SubtaskProfile, error) {
				return SubtaskProfile{Client: sub, Model: "main"}, nil
			}))
		observation := ""
		if _, _, err := engine.Run(context.Background(), "work", RunOptions{}); err != nil {
			t.Fatal(err)
		}
		// What the agent read as the call's result is in its next request.
		calls := parent.allCalls()
		last := calls[len(calls)-1]
		for _, msg := range last.Messages {
			if strings.Contains(msg.Content, "may only use") {
				observation = msg.Content
			}
		}
		return observation, sub
	}

	t.Run("a tool outside the list refuses the call", func(t *testing.T) {
		observation, sub := run(t, map[string]any{"task": "review", "tools": []any{"read_file", "bash"}, "role": "auditor"})
		if !strings.Contains(observation, "auditor may only use these tools: read_file") || !strings.Contains(observation, "Leave out bash") {
			t.Fatalf("the agent read %q", observation)
		}
		if len(sub.allCalls()) != 0 {
			t.Fatal("the subagent ran")
		}
	})
	t.Run("the listed tools run", func(t *testing.T) {
		_, sub := run(t, map[string]any{"task": "review", "tools": []any{"read_file"}, "role": "auditor"})
		calls := sub.allCalls()
		if len(calls) != 1 {
			t.Fatalf("subagent calls = %d", len(calls))
		}
		if len(calls[0].Tools) != 1 || calls[0].Tools[0].Name != "read_file" {
			t.Fatalf("subagent tools = %+v", calls[0].Tools)
		}
	})
	t.Run("spawn is a tool like any other", func(t *testing.T) {
		observation, _ := run(t, map[string]any{"task": "review", "tools": []any{"read_file", "spawn"}, "role": "auditor"})
		if !strings.Contains(observation, "Leave out spawn") {
			t.Fatalf("the agent read %q", observation)
		}
	})
	t.Run("a role without a list limits nothing", func(t *testing.T) {
		_, sub := run(t, map[string]any{"task": "build", "tools": []any{"read_file", "bash"}, "role": "builder"})
		calls := sub.allCalls()
		if len(calls) != 1 || len(calls[0].Tools) != 2 {
			t.Fatalf("subagent calls = %+v", calls)
		}
	})
}

func TestRoleToolsAndCoders(t *testing.T) {
	roles := []WorkerRole{
		{ID: "auditor", Name: "Auditor", Tools: []string{"read_file"}},
		{ID: "builder", Name: "Builder"},
	}
	if got := CoderRoles(roles); len(got) != 1 || got[0].ID != "builder" {
		t.Fatalf("CoderRoles = %+v", got)
	}
	if list := RoleList(roles); !strings.Contains(list, "auditor (Auditor) [only these tools: read_file]") || strings.Contains(list, "builder (Builder) [") {
		t.Fatalf("RoleList = %q", list)
	}
	auditor := roles[0]
	if !auditor.AllowsTool("Read_File") || auditor.AllowsTool("bash") || !roles[1].AllowsTool("bash") {
		t.Fatal("AllowsTool")
	}

	tool := newCoderTool(coderToolDeps{Roles: rolesOf(&WorkerRoleSet{ID: "team", Roles: roles})})
	props, _ := schemaProperties(t, tool)
	role, _ := props["role"].(map[string]any)
	if ids, _ := role["enum"].([]any); len(ids) != 1 || ids[0] != "builder" {
		t.Fatalf("the coder is offered %v", role["enum"])
	}
	ctx := withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, &WorkerRoleSet{ID: "team", Roles: roles})
	_, err := tool.Execute(ctx, map[string]any{"coder": "codex", "task": "review", "role": "auditor"})
	if err == nil || !strings.Contains(err.Error(), "a coder cannot take this role") {
		t.Fatalf("Execute = %v", err)
	}
}

// A run's tool hooks also run around the tool calls of the subagents it starts.
func TestSubagentToolCallsGoThroughTheRunsHooks(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(&namedTool{name: "bash"})
	parent := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "s1", Name: "spawn", Arguments: map[string]any{"task": "do", "tools": []any{"bash"}, "model_profile": "fast"}}}},
		finalResponse("done"),
	)
	sub := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "b1", Name: "bash", Arguments: map[string]any{"cmd": "git merge x"}}}},
		finalResponse("could not"),
	)
	var mu sync.Mutex
	type seen struct {
		tool  string
		depth int
	}
	var before, after []seen
	engine := New(parent, registry, Config{MaxSteps: 4, DefaultModel: "main"}, DefaultPromptSpec(),
		WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true}),
		WithSubtaskProfileResolver(func(context.Context, string) (SubtaskProfile, error) {
			return SubtaskProfile{Client: sub, Model: "main"}, nil
		}),
		WithToolHooks(ToolHooks{
			Before: func(ctx context.Context, tc ToolCall) string {
				mu.Lock()
				defer mu.Unlock()
				before = append(before, seen{tc.Name, SubtaskDepthFromContext(ctx)})
				if tc.Name == "bash" {
					return "refused by the hook"
				}
				return ""
			},
			After: func(ctx context.Context, tc ToolCall, _ string, _ error) string {
				mu.Lock()
				defer mu.Unlock()
				after = append(after, seen{tc.Name, SubtaskDepthFromContext(ctx)})
				return ""
			},
		}))
	if _, _, err := engine.Run(context.Background(), "work", RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(before) != 2 || before[0] != (seen{"spawn", 0}) || before[1] != (seen{"bash", 1}) {
		t.Fatalf("before hooks = %+v", before)
	}
	// The refused call ran no tool, so only spawn has an after hook.
	if len(after) != 1 || after[0].tool != "spawn" {
		t.Fatalf("after hooks = %+v", after)
	}
	calls := sub.allCalls()
	if len(calls) != 2 {
		t.Fatalf("subagent calls = %d", len(calls))
	}
	told := false
	for _, msg := range calls[1].Messages {
		if strings.Contains(msg.Content, "refused by the hook") {
			told = true
		}
	}
	if !told {
		t.Fatal("the subagent was not told the hook refused its call")
	}
}
