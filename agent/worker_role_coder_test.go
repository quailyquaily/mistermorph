package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/tools"
)

// A role's model profile can name a coding agent in place of a profile: "coder:<backend>", the
// value the Console's picker gives one.
func coderRoleSet() *WorkerRoleSet {
	return &WorkerRoleSet{ID: "engineering", Name: "Engineering Team", Roles: []WorkerRole{
		{ID: "builder", Name: "Builder", UseWhen: "Structured changes.", Prompt: "BUILDER-PROMPT", ModelProfile: "coder:claude"},
		{ID: "odd", Name: "Odd", UseWhen: "Nothing.", ModelProfile: "coder:cobol"},
		{ID: "thinker", Name: "Thinker", UseWhen: "Hard questions.", ModelProfile: "fast"},
		{ID: "plain", Name: "Plain", UseWhen: "Anything."},
	}}
}

func TestRoleProfileCoder(t *testing.T) {
	cases := []struct {
		value   string
		backend string
		isCoder bool
	}{
		{"", "", false},
		{"fast", "", false},
		{"codex", "", false},
		{"coders", "", false},
		{"coder:codex", "codex", true},
		{"coder:claude", "claude", true},
		{"coder:agy", "agy", true},
		{"coder:grok", "grok", true},
		{"coder:copilot", "copilot", true},
		{"coder:muse", "muse", true},
		{"coder:muse-code", "", true},
		{"  Coder: CODEX ", "codex", true},
		{"coder:cobol", "", true},
		{"coder:", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			backend, isCoder := RoleProfileCoder(tc.value)
			if backend != tc.backend || isCoder != tc.isCoder {
				t.Fatalf("RoleProfileCoder(%q) = %q, %v; want %q, %v", tc.value, backend, isCoder, tc.backend, tc.isCoder)
			}
			if got := (WorkerRole{ModelProfile: tc.value}).CoderBackend(); got != tc.backend {
				t.Fatalf("CoderBackend() = %q, want %q", got, tc.backend)
			}
		})
	}
}

// A coder call takes its role's coding agent when it names none, and its own when it names one.
// A role on a model profile, on none, or on a coding agent nobody knows leaves `coder` required.
func TestCoderTakesItsRolesCodingAgent(t *testing.T) {
	dir := t.TempDir()
	var got []CoderRequest
	coder := newCoderTool(coderToolDeps{
		Runner: &execDirectSubtaskRunner{},
		Env:    fakeCoderEnv(t),
		Roles:  rolesOf(coderRoleSet()),
		RunSessions: func(_ context.Context, req CoderRequest) (string, error) {
			got = append(got, req)
			return "ok", nil
		},
	})
	ctx := func() context.Context {
		return withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, coderRoleSet())
	}
	run := func(t *testing.T, args map[string]any) (CoderRequest, error) {
		t.Helper()
		got = nil
		args["task"], args["cwd"] = "fix it", dir
		raw, err := coder.Execute(ctx(), args)
		if err != nil {
			if len(got) != 0 {
				t.Fatalf("a refused call ran: %+v", got)
			}
			return CoderRequest{}, err
		}
		var result SubtaskResult
		if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Status != SubtaskStatusDone || len(got) != 1 {
			t.Fatalf("result = %+v, %v, runs = %+v", result, err, got)
		}
		return got[0], nil
	}

	t.Run("the role's coding agent", func(t *testing.T) {
		req, err := run(t, map[string]any{"role": "builder"})
		if err != nil || req.Backend != "claude" {
			t.Fatalf("backend = %q, %v", req.Backend, err)
		}
		// The role is still the role: its prompt goes ahead of the task, and the value itself
		// is no part of what the CLI reads.
		if !strings.Contains(req.Task, "BUILDER-PROMPT") || strings.Contains(req.Task, "coder:") {
			t.Fatalf("task = %q", req.Task)
		}
	})
	t.Run("the call's own coder wins", func(t *testing.T) {
		req, err := run(t, map[string]any{"role": "builder", "coder": "codex"})
		if err != nil || req.Backend != "codex" {
			t.Fatalf("backend = %q, %v", req.Backend, err)
		}
	})
	for _, role := range []string{"odd", "thinker", "plain"} {
		t.Run(role+" names no coding agent", func(t *testing.T) {
			if _, err := run(t, map[string]any{"role": role}); err == nil || !strings.Contains(err.Error(), "missing required param: coder") {
				t.Fatalf("err = %v", err)
			}
			req, err := run(t, map[string]any{"role": role, "coder": "grok"})
			if err != nil || req.Backend != "grok" {
				t.Fatalf("backend = %q, %v", req.Backend, err)
			}
		})
	}
	t.Run("an unsupported coder is still refused", func(t *testing.T) {
		if _, err := run(t, map[string]any{"role": "builder", "coder": "cobol"}); err == nil || !strings.Contains(err.Error(), "unsupported coder") {
			t.Fatalf("err = %v", err)
		}
	})

	// Two calls for one session wait for each other whichever of them named the backend.
	byRole := coder.sessionKey(ctx(), map[string]any{"task": "a", "cwd": dir, "role": "builder"})
	byParam := coder.sessionKey(ctx(), map[string]any{"task": "b", "cwd": dir, "role": "plain", "coder": "claude"})
	if byRole == "" || byRole != byParam {
		t.Fatalf("session keys = %q, %q", byRole, byParam)
	}

	// The schema lets `coder` be left out once a role names a coding agent, says which role runs
	// on which, and is as it was for a set where none does.
	props, required := schemaProperties(t, coder)
	if slices.Contains(required, any("coder")) || !slices.Contains(required, any("role")) || !slices.Contains(required, any("task")) {
		t.Fatalf("required = %v", required)
	}
	if desc := props["role"].(map[string]any)["description"].(string); !strings.Contains(desc, "builder (Builder): Structured changes. [runs on the coding agent claude]") ||
		strings.Contains(desc, "cobol") || strings.Contains(desc, "thinker (Thinker): Hard questions. [") {
		t.Fatalf("role description = %s", desc)
	}
	_, required = schemaProperties(t, newCoderTool(coderToolDeps{Roles: rolesOf(testWorkerRoles())}))
	if !slices.Contains(required, any("coder")) {
		t.Fatalf("required = %v", required)
	}
}

// A sub-agent is not started for a role on a coding agent: the value is never read as a model
// profile, and the parent's model does not stand in for it. The call's own model_profile is the
// call's choice and runs; roles on a profile and on none are as they were.
func TestSpawnWithACoderRole(t *testing.T) {
	run := func(t *testing.T, args map[string]any) (parent, sub *mockClient, resolved []string, result SubtaskResult, err error) {
		t.Helper()
		registry := tools.NewRegistry()
		registry.Register(&mockTool{name: "read_file", result: "content"})
		parent = newMockClient(finalResponse("parent ran it"))
		sub = newMockClient(finalResponse("sub ran it"))
		e := New(parent, registry, Config{MaxSteps: 5, DefaultModel: "gpt-main"}, DefaultPromptSpec(),
			WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, WorkerRoles: rolesOf(coderRoleSet())}),
			WithSubtaskProfileResolver(func(_ context.Context, profile string) (SubtaskProfile, error) {
				resolved = append(resolved, profile)
				return SubtaskProfile{Model: "model-of-" + profile, Client: sub}, nil
			}))
		ctx := withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, coderRoleSet())
		args["task"], args["tools"] = "t", []any{"read_file"}
		out, err := spawnToolFor(t, e).Execute(ctx, args)
		if err == nil {
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
		}
		return parent, sub, resolved, result, err
	}

	t.Run("a role on a coding agent is refused", func(t *testing.T) {
		parent, sub, resolved, _, err := run(t, map[string]any{"role": "builder"})
		if err == nil || !strings.Contains(err.Error(), "the role builder runs on the coding agent claude") || !strings.Contains(err.Error(), "use the coder tool with this role") {
			t.Fatalf("err = %v", err)
		}
		if len(parent.allCalls()) != 0 || len(sub.allCalls()) != 0 || len(resolved) != 0 {
			t.Fatalf("a sub-agent ran: parent %d, sub %d, resolved %v", len(parent.allCalls()), len(sub.allCalls()), resolved)
		}
	})
	t.Run("a role on a coding agent nobody knows is refused", func(t *testing.T) {
		parent, sub, resolved, _, err := run(t, map[string]any{"role": "odd"})
		if err == nil || !strings.Contains(err.Error(), `the role odd is set to run on "coder:cobol"`) {
			t.Fatalf("err = %v", err)
		}
		if len(parent.allCalls()) != 0 || len(sub.allCalls()) != 0 || len(resolved) != 0 {
			t.Fatalf("a sub-agent ran: parent %d, sub %d, resolved %v", len(parent.allCalls()), len(sub.allCalls()), resolved)
		}
	})
	t.Run("the call's own profile runs", func(t *testing.T) {
		_, sub, resolved, result, err := run(t, map[string]any{"role": "builder", "model_profile": "deep"})
		calls := sub.allCalls()
		if err != nil || result.Status != SubtaskStatusDone || len(calls) != 1 || calls[0].Model != "model-of-deep" || !slices.Equal(resolved, []string{"deep"}) {
			t.Fatalf("result = %+v, %v, calls = %#v, resolved = %v", result, err, calls, resolved)
		}
		if prompt := systemPromptOf(t, calls[0]); !strings.Contains(prompt, "BUILDER-PROMPT") {
			t.Fatalf("system prompt lacks the role: %s", prompt)
		}
	})
	t.Run("a role on a profile", func(t *testing.T) {
		_, sub, resolved, result, err := run(t, map[string]any{"role": "thinker"})
		if calls := sub.allCalls(); err != nil || result.Status != SubtaskStatusDone || len(calls) != 1 || calls[0].Model != "model-of-fast" || !slices.Equal(resolved, []string{"fast"}) {
			t.Fatalf("result = %+v, %v, calls = %#v", result, err, calls)
		}
	})
	t.Run("a role on none", func(t *testing.T) {
		parent, sub, resolved, result, err := run(t, map[string]any{"role": "plain"})
		if calls := parent.allCalls(); err != nil || result.Status != SubtaskStatusDone || len(calls) != 1 || calls[0].Model != "gpt-main" || len(sub.allCalls()) != 0 || len(resolved) != 0 {
			t.Fatalf("result = %+v, %v, parent calls = %#v", result, err, calls)
		}
	})
}

// The runner itself never reads a coding agent choice as a profile, whoever hands it the role.
func TestLocalRunnerRefusesACoderRole(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(&mockTool{name: "read_file", result: "content"})
	parent := newMockClient(finalResponse("parent ran it"))
	resolved := 0
	e := New(parent, registry, Config{MaxSteps: 5, DefaultModel: "gpt-main"}, DefaultPromptSpec(),
		WithSubtaskProfileResolver(func(context.Context, string) (SubtaskProfile, error) {
			resolved++
			return SubtaskProfile{Client: parent}, nil
		}))
	runner := &localSubtaskRunner{engine: e}
	role, _ := coderRoleSet().Role("builder")
	result, err := runner.RunSubtask(context.Background(), SubtaskRequest{Task: "t", Role: &role, Registry: registry})
	if err != nil || result == nil || result.Status != SubtaskStatusFailed || !strings.Contains(result.Error, "coding agent claude") {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if resolved != 0 || len(parent.allCalls()) != 0 {
		t.Fatalf("resolved %d, parent calls %d", resolved, len(parent.allCalls()))
	}
	// A direct run (the coder tool's own) is not a sub-agent on a model: the role is no obstacle.
	ran := false
	result, err = runner.RunSubtask(context.Background(), SubtaskRequest{Role: &role, RunFunc: func(context.Context) (*SubtaskResult, error) {
		ran = true
		return &SubtaskResult{Status: SubtaskStatusDone}, nil
	}})
	if err != nil || result == nil || result.Status != SubtaskStatusDone || !ran {
		t.Fatalf("result = %+v, %v", result, err)
	}
}

func TestResolveCoderWorkerBackend(t *testing.T) {
	roleCtx := withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, coderRoleSet())
	plainCtx := withWorkerScope(context.Background(), DefaultWorkerNameSet)

	if got := resolveCoderWorkerBackend(roleCtx, "spawn", map[string]any{"role": "builder", "coder": "claude"}); got != "" {
		t.Fatalf("spawn should never record coder backend, got %q", got)
	}
	if got := resolveCoderWorkerBackend(roleCtx, "coder", map[string]any{"role": "builder"}); got != "claude" {
		t.Fatalf("role coder backend = %q, want claude", got)
	}
	if got := resolveCoderWorkerBackend(roleCtx, "coder", map[string]any{"role": "builder", "coder": " CODEX "}); got != "codex" {
		t.Fatalf("explicit coder override = %q, want codex", got)
	}
	if got := resolveCoderWorkerBackend(roleCtx, "coder", map[string]any{"role": "builder", "coder": "cobol"}); got != "" {
		t.Fatalf("invalid explicit coder = %q, want empty", got)
	}
	if got := resolveCoderWorkerBackend(plainCtx, "coder", map[string]any{"coder": "agy"}); got != "agy" {
		t.Fatalf("plain name-set coder = %q, want agy", got)
	}
}
