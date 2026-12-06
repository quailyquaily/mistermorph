package taskruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/llm"
)

type roleSpawnParentClient struct {
	requests []llm.Request
	args     map[string]any
}

func (c *roleSpawnParentClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.requests = append(c.requests, req)
	if len(c.requests) > 1 {
		return llm.Result{Text: `{"type":"final","output":"parent done"}`}, nil
	}
	args := map[string]any{"task": "run child task", "tools": []any{"allowed_tool"}}
	for k, v := range c.args {
		args[k] = v
	}
	return llm.Result{ToolCalls: []llm.ToolCall{{ID: "call_spawn", Name: "spawn", Arguments: args}}}, nil
}

func roleTestSet(profile string) *agent.WorkerRoleSet {
	return &agent.WorkerRoleSet{ID: "engineering", Roles: []agent.WorkerRole{
		{ID: "builder", Name: "Builder", UseWhen: "Writing code.", Prompt: "BUILDER-PROMPT: keep the tests green.", ModelProfile: profile},
		{ID: "reviewer", Name: "Reviewer", UseWhen: "Reading a change.", Prompt: "REVIEWER-PROMPT: find what is wrong."},
	}}
}

// The runtime the Console and the channels run tasks on: a spawn call's role reaches the subagent
// as its system prompt and its model, the call's own model_profile wins, and a role's profile the
// config no longer has leaves the subagent on the parent's model.
func TestPreparedEngineSpawnWithARole(t *testing.T) {
	cases := []struct {
		name        string
		roleProfile string
		args        map[string]any
		wantProfile string
		wantModel   string
		wantFailure string
	}{
		{name: "the role's profile", roleProfile: "fast", args: map[string]any{"role": "builder"}, wantProfile: "fast", wantModel: "claude-fast"},
		{name: "the call's profile wins", roleProfile: "missing", args: map[string]any{"role": "builder", "model_profile": "fast"}, wantProfile: "fast", wantModel: "claude-fast"},
		{name: "a profile the config lost", roleProfile: "missing", args: map[string]any{"role": "builder"}, wantProfile: "default", wantModel: "gpt-main"},
		{name: "an image-only profile", roleProfile: "painter", args: map[string]any{"role": "builder"}, wantProfile: "default", wantModel: "gpt-main"},
		{name: "no profile on the role", args: map[string]any{"role": "builder"}, wantProfile: "default", wantModel: "gpt-main"},
		{name: "no role", roleProfile: "fast", args: nil, wantFailure: "builder"},
		{name: "an unknown role", roleProfile: "fast", args: map[string]any{"role": "painter"}, wantFailure: "builder"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			values := subtaskProfileTestValues()
			parentClient := &roleSpawnParentClient{args: tc.args}
			childClient := &stubTaskRuntimeClient{result: llm.Result{Text: `{"type":"final","output":"child done"}`}}
			var created []llmutil.ResolvedRoute
			deps := subtaskProfileTestDeps(t, &values, func(llmutil.ResolvedRoute) llm.Client {
				if len(created) == 1 {
					return parentClient
				}
				return childClient
			}, &created)
			set := roleTestSet(tc.roleProfile)
			cfg := agent.DefaultEngineToolsConfig()
			cfg.SpawnEnabled = true
			cfg.WorkerRoles = func() *agent.WorkerRoleSet { return set }
			rt, err := NewRunPreparer(deps, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 3, ToolRepeatLimit: 2}, EngineToolsConfig: &cfg})
			if err != nil {
				t.Fatalf("NewRunPreparer() error = %v", err)
			}
			defer func() { _ = rt.Close() }()

			if _, err := rt.Run(context.Background(), RunRequest{Task: "run parent task", DisableRuntimeTools: true}); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			// The agent is offered the roles by id, name and use; it never reads a prompt.
			for _, req := range parentClient.requests {
				raw, _ := json.Marshal(req)
				if strings.Contains(string(raw), "BUILDER-PROMPT") || strings.Contains(string(raw), "REVIEWER-PROMPT") {
					t.Fatalf("the agent was shown a role's prompt: %s", raw)
				}
			}
			offered, _ := json.Marshal(parentClient.requests[0].Tools)
			if !strings.Contains(string(offered), "Writing code.") || !strings.Contains(string(offered), "reviewer") {
				t.Fatalf("spawn does not offer the roles: %s", offered)
			}
			observation := lastToolMessage(parentClient.requests[1])
			if tc.wantFailure != "" {
				if len(created) != 1 || len(childClient.requests) != 0 {
					t.Fatalf("a subagent started without a role: routes = %d", len(created))
				}
				if !strings.Contains(observation, tc.wantFailure) || !strings.Contains(observation, "reviewer") || !strings.Contains(observation, "role") {
					t.Fatalf("spawn observation = %s, want an error listing the roles", observation)
				}
				return
			}
			if len(created) != 2 {
				t.Fatalf("created routes = %d, want parent and child (%s)", len(created), observation)
			}
			if child := created[1]; child.Profile != tc.wantProfile || child.ClientConfig.Model != tc.wantModel {
				t.Fatalf("child route = %q/%q, want %q/%q", child.Profile, child.ClientConfig.Model, tc.wantProfile, tc.wantModel)
			}
			if len(childClient.requests) != 1 || childClient.requests[0].Model != tc.wantModel {
				t.Fatalf("child requests = %#v", childClient.requests)
			}
			system := ""
			for _, msg := range childClient.requests[0].Messages {
				if msg.Role == "system" {
					system += msg.Content
				}
			}
			if !strings.Contains(system, "BUILDER-PROMPT: keep the tests green.") || !strings.Contains(system, "Your role: Builder") || strings.Contains(system, "REVIEWER-PROMPT") {
				t.Fatalf("the subagent's system prompt lacks its role: %s", system)
			}
			// The role adds no tool.
			for _, tool := range childClient.requests[0].Tools {
				if tool.Name != "allowed_tool" {
					t.Fatalf("the subagent has tool %q", tool.Name)
				}
			}
		})
	}
}
