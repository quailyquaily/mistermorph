package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/tools"
)

const spawnToolName = "spawn"

type spawnTool struct {
	deps spawnToolDeps
}

func newSpawnTool(deps spawnToolDeps) *spawnTool {
	return &spawnTool{deps: deps}
}

func (t *spawnTool) Name() string { return spawnToolName }

func (t *spawnTool) agentWorkerTool() bool { return true }

func (t *spawnTool) Description() string {
	limit := NormalizeAgentMaxConcurrency(t.deps.MaxConcurrency)
	concurrencyNote := fmt.Sprintf(
		"Several spawn and coder calls made in one turn run at the same time, up to %d workers in total shared with coder, with additional calls waiting and starting in call order; a sub-agent's own sub-agents run one at a time.",
		limit,
	)
	if limit == 1 {
		concurrencyNote = "Multiple spawn and coder calls made in one turn wait and run in call order, up to 1 worker at a time shared with coder; a sub-agent's own sub-agents also run one at a time."
	}
	return "Spawn a sub-agent to handle a self-contained sub-task. " +
		"The sub-agent runs with its own context and a restricted set of tools you specify, and does not see this conversation. " +
		"Include 'spawn' in its tools to let it start its own sub-agents; a sub-agent's sub-agent cannot spawn further. " +
		concurrencyNote + " " +
		"Each call blocks until its worker ends and returns a structured JSON envelope."
}

func (t *spawnTool) ParameterSchema() string {
	s := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"task": map[string]any{
				"type":        "string",
				"description": "Task prompt for the sub-agent.",
			},
			"tools": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Whitelist of tool names the sub-agent can use. Include 'spawn' to let it start sub-agents with tools from this whitelist (ignored for a sub-agent's sub-agent).",
			},
			"model_profile": map[string]any{
				"type":        "string",
				"description": "Optional model profile name for the sub-agent. Omit it to use the current model.",
			},
			"output_schema": map[string]any{
				"type":        "string",
				"description": "Optional schema identifier for the child task's structured output.",
			},
			"observe_profile": map[string]any{
				"type":        "string",
				"description": "Optional local observer profile for this child task. Supported values: default, long_shell, web_extract.",
			},
		},
		"required": []string{"task", "tools"},
	}
	if t.deps.Roles != nil {
		if roles := t.deps.Roles(); roles != nil {
			s["properties"].(map[string]any)["role"] = RoleParamSchema("the sub-agent", roles.Roles)
			s["required"] = []string{"task", "tools", "role"}
		}
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return string(b)
}

func (t *spawnTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	task, _ := params["task"].(string)
	task = strings.TrimSpace(task)
	if task == "" {
		return "", fmt.Errorf("missing required param: task")
	}
	if _, ok := params["model"]; ok {
		return "", fmt.Errorf("param model is not supported; use model_profile with a profile name, or omit it to use the current model")
	}

	role, err := workerRoleForCall(ctx, params)
	if err != nil {
		return "", err
	}

	rawTools, _ := params["tools"].([]any)
	if len(rawTools) == 0 {
		return "", fmt.Errorf("missing required param: tools (must be a non-empty array of tool names)")
	}

	subRegistry := tools.NewRegistry()
	allowSpawn := false
	var refused []string
	for _, raw := range rawTools {
		name, ok := raw.(string)
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		// A role that limits its tools gives the sub-agent no other: the call is refused and told the list.
		if role != nil && !role.AllowsTool(name) {
			refused = append(refused, name)
			continue
		}
		// The sub-agent gets its own spawn tool from its runner, not this one.
		if strings.EqualFold(name, spawnToolName) {
			allowSpawn = true
			continue
		}
		if t.deps.LookupTool == nil {
			return "", fmt.Errorf("spawn tool lookup is unavailable")
		}
		if tool, found := t.deps.LookupTool(name); found {
			if err := subRegistry.Register(tool); err != nil {
				return "", fmt.Errorf("register subtask tool %q: %w", name, err)
			}
		}
	}
	if len(refused) > 0 {
		return "", fmt.Errorf("the role %s may only use these tools: %s. Leave out %s, or pick another role",
			role.ID, strings.Join(role.Tools, ", "), strings.Join(refused, ", "))
	}
	if len(subRegistry.All()) == 0 {
		return "", fmt.Errorf("none of the requested tools are available in the parent registry")
	}

	modelProfile, _ := params["model_profile"].(string)
	// A role on a coding agent is the coder tool's to run: the sub-agent is not started on the
	// parent's model in its place. The call's own model_profile is the call's choice, and stands.
	if strings.TrimSpace(modelProfile) == "" {
		if err := SpawnRoleError(role); err != nil {
			return "", err
		}
	}
	outputSchema, _ := params["output_schema"].(string)
	outputSchema = strings.TrimSpace(outputSchema)
	observeProfile, _ := params["observe_profile"].(string)

	req := SubtaskRequest{
		Task:           task,
		ModelProfile:   strings.TrimSpace(modelProfile),
		Role:           role,
		AllowSpawn:     allowSpawn,
		OutputSchema:   outputSchema,
		ObserveProfile: NormalizeObserveProfile(observeProfile),
		Registry:       subRegistry,
	}

	runner := t.deps.Runner
	if runner == nil {
		return "", fmt.Errorf("subtask runner unavailable")
	}
	result, err := runner.RunSubtask(ctx, req)
	if err != nil {
		if result == nil {
			result = FailedSubtaskResult("", err)
		}
	}
	if result == nil {
		result = FailedSubtaskResult("", fmt.Errorf("subtask returned nil result"))
	}

	b, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
