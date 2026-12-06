package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func testWorkerRoles() *WorkerRoleSet {
	return &WorkerRoleSet{ID: "engineering", Name: "Engineering Team", Roles: []WorkerRole{
		{ID: "builder", Name: "Builder", UseWhen: "Structured changes across many files.", Prompt: "BUILDER-PROMPT: keep the tests green.", ModelProfile: "fast"},
		{ID: "reviewer", Name: "Reviewer", UseWhen: "Checking finished work. Read-only.", Prompt: "REVIEWER-PROMPT: change nothing."},
	}}
}

func rolesOf(set *WorkerRoleSet) func() *WorkerRoleSet {
	return func() *WorkerRoleSet { return set }
}

func systemPromptOf(t *testing.T, req llm.Request) string {
	t.Helper()
	for _, msg := range req.Messages {
		if msg.Role == "system" {
			return msg.Content
		}
	}
	t.Fatalf("request has no system message: %#v", req.Messages)
	return ""
}

func schemaProperties(t *testing.T, tool tools.Tool) (map[string]any, []any) {
	t.Helper()
	var schema struct {
		Properties map[string]any `json:"properties"`
		Required   []any          `json:"required"`
	}
	if err := json.Unmarshal([]byte(tool.ParameterSchema()), &schema); err != nil {
		t.Fatal(err)
	}
	return schema.Properties, schema.Required
}

// The `role` parameter is offered, and required, only while the workers are on a role set, and it
// tells the agent each role's id, name and "use when" line, never its prompt.
func TestRoleParameterIsOfferedOnlyOnARoleSet(t *testing.T) {
	for _, name := range []string{spawnToolName, coderToolName} {
		t.Run(name, func(t *testing.T) {
			var set *WorkerRoleSet
			e := New(newMockClient(), tools.NewRegistry(), Config{}, DefaultPromptSpec(),
				WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, CoderEnabled: true, WorkerRoles: func() *WorkerRoleSet { return set }}))
			tool, ok := e.registry.Get(name)
			if !ok {
				t.Fatalf("%s is not registered", name)
			}
			properties, required := schemaProperties(t, tool)
			if _, offered := properties["role"]; offered {
				t.Fatalf("role is offered without a role set: %v", properties["role"])
			}
			for _, param := range required {
				if param == "role" {
					t.Fatal("role is required without a role set")
				}
			}

			set = testWorkerRoles()
			properties, required = schemaProperties(t, tool)
			role, offered := properties["role"].(map[string]any)
			if !offered {
				t.Fatalf("role is not offered on a role set: %v", properties)
			}
			text := tool.ParameterSchema()
			for _, want := range []string{"builder", "Builder", "Structured changes across many files.", "reviewer", "Checking finished work."} {
				if !strings.Contains(text, want) {
					t.Fatalf("schema lacks %q: %s", want, text)
				}
			}
			if strings.Contains(text, "PROMPT") {
				t.Fatalf("schema shows a role's prompt: %s", text)
			}
			if enum, _ := role["enum"].([]any); len(enum) != 2 || enum[0] != "builder" || enum[1] != "reviewer" {
				t.Fatalf("role enum = %v", role["enum"])
			}
			found := false
			for _, param := range required {
				found = found || param == "role"
			}
			if !found {
				t.Fatalf("role is not required on a role set: %v", required)
			}

			// An empty set is no role set at all.
			set = &WorkerRoleSet{ID: "empty"}
			if properties, _ = schemaProperties(t, tool); properties["role"] != nil {
				t.Fatal("role is offered for a set without roles")
			}
		})
	}
}

// A spawn call's role reaches the subagent: its name, its prompt in the subagent's system prompt,
// and its model profile. The agent that picked the role never reads the prompt.
func TestSpawnWithARole(t *testing.T) {
	fetch := &namedTool{name: "url_fetch"}
	registry := tools.NewRegistry()
	registry.Register(fetch)
	parent := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "s1", Name: "spawn", Arguments: map[string]any{"task": "build it", "tools": []any{"url_fetch"}, "role": "builder"}}}},
		finalResponse("done"),
	)
	sub := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "f1", Name: "url_fetch", Arguments: map[string]any{}}}},
		finalResponse("built"),
	)
	var resolved []string
	engine := New(parent, registry, Config{MaxSteps: 6, DefaultModel: "gpt-main"}, DefaultPromptSpec(),
		WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, WorkerNameSet: WorkerNameSetMusicians, WorkerRoles: rolesOf(testWorkerRoles())}),
		WithSubtaskProfileResolver(func(_ context.Context, profile string) (SubtaskProfile, error) {
			resolved = append(resolved, profile)
			return SubtaskProfile{Client: sub, Model: "claude-fast"}, nil
		}))
	var mu sync.Mutex
	var worker *WorkerMetadata
	ctx := WithEventSinkContext(context.Background(), EventSinkFunc(func(_ context.Context, event Event) {
		mu.Lock()
		defer mu.Unlock()
		if event.Worker != nil && event.ToolName == "spawn" {
			worker = event.Worker
		}
	}))
	final, _, err := engine.Run(ctx, "work", RunOptions{})
	if err != nil || final == nil || final.Output != "done" {
		t.Fatalf("Run() = %#v, %v", final, err)
	}
	if worker == nil || worker.Name != "Builder" || worker.RoleSet != "engineering" || worker.Role != "builder" || worker.NameSet != "" || worker.NameIndex != nil || worker.ProfileImageIndex == nil {
		t.Fatalf("spawn worker = %+v", worker)
	}
	if len(fetch.workers) != 1 || fetch.workers[0].Name != "Builder" || fetch.workers[0].Role != "builder" {
		t.Fatalf("the subagent's tools ran as %+v", fetch.workers)
	}
	if len(resolved) != 1 || resolved[0] != "fast" {
		t.Fatalf("resolved profiles = %v, want the role's", resolved)
	}
	subCalls := sub.allCalls()
	if len(subCalls) != 2 || subCalls[0].Model != "claude-fast" {
		t.Fatalf("subagent calls = %#v", subCalls)
	}
	prompt := systemPromptOf(t, subCalls[0])
	if !strings.Contains(prompt, "BUILDER-PROMPT: keep the tests green.") || !strings.Contains(prompt, "Your role: Builder") {
		t.Fatalf("the subagent's system prompt lacks its role: %s", prompt)
	}
	if strings.Contains(prompt, "REVIEWER-PROMPT") {
		t.Fatal("the subagent reads another role's prompt")
	}
	for _, call := range parent.allCalls() {
		raw, _ := json.Marshal(call)
		if strings.Contains(string(raw), "BUILDER-PROMPT") || strings.Contains(string(raw), "REVIEWER-PROMPT") {
			t.Fatalf("the agent was shown a role's prompt: %s", raw)
		}
	}
	// The role adds no tool: the subagent has what the call listed.
	names := map[string]bool{}
	for _, tool := range subCalls[0].Tools {
		names[tool.Name] = true
	}
	if !names["url_fetch"] || names["spawn"] || names["coder"] || len(names) != 1 {
		t.Fatalf("subagent tools = %v", names)
	}
}

// The call's own model_profile wins over the role's, and a role's profile the config no longer has
// leaves the subagent on the model it would have had anyway.
func TestSpawnRoleModelProfile(t *testing.T) {
	run := func(t *testing.T, args map[string]any, resolver SubtaskProfileResolver) (parent, sub *mockClient, result SubtaskResult) {
		t.Helper()
		registry := tools.NewRegistry()
		registry.Register(&mockTool{name: "read_file", result: "content"})
		parent = newMockClient(finalResponse("parent ran it"))
		sub = newMockClient(finalResponse("sub ran it"))
		e := New(parent, registry, Config{MaxSteps: 5, DefaultModel: "gpt-main"}, DefaultPromptSpec(),
			WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, WorkerRoles: rolesOf(testWorkerRoles())}),
			WithSubtaskProfileResolver(func(ctx context.Context, profile string) (SubtaskProfile, error) {
				target, err := resolver(ctx, profile)
				if err == nil {
					target.Client = sub
				}
				return target, err
			}))
		ctx := withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, testWorkerRoles())
		out, err := spawnToolFor(t, e).Execute(ctx, args)
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		return parent, sub, result
	}

	t.Run("the role's profile", func(t *testing.T) {
		_, sub, result := run(t, map[string]any{"task": "t", "tools": []any{"read_file"}, "role": "builder"},
			func(_ context.Context, profile string) (SubtaskProfile, error) {
				return SubtaskProfile{Model: "model-of-" + profile}, nil
			})
		if calls := sub.allCalls(); result.Status != SubtaskStatusDone || len(calls) != 1 || calls[0].Model != "model-of-fast" {
			t.Fatalf("result = %+v, calls = %#v", result, calls)
		}
	})
	t.Run("the call's own profile wins", func(t *testing.T) {
		_, sub, result := run(t, map[string]any{"task": "t", "tools": []any{"read_file"}, "role": "builder", "model_profile": "deep"},
			func(_ context.Context, profile string) (SubtaskProfile, error) {
				return SubtaskProfile{Model: "model-of-" + profile}, nil
			})
		if calls := sub.allCalls(); result.Status != SubtaskStatusDone || len(calls) != 1 || calls[0].Model != "model-of-deep" {
			t.Fatalf("result = %+v, calls = %#v", result, calls)
		}
	})
	t.Run("a role without a profile", func(t *testing.T) {
		parent, sub, result := run(t, map[string]any{"task": "t", "tools": []any{"read_file"}, "role": "reviewer"},
			func(context.Context, string) (SubtaskProfile, error) {
				t.Fatal("no profile to resolve")
				return SubtaskProfile{}, nil
			})
		if calls := parent.allCalls(); result.Status != SubtaskStatusDone || len(calls) != 1 || calls[0].Model != "gpt-main" || len(sub.allCalls()) != 0 {
			t.Fatalf("result = %+v, parent calls = %#v", result, calls)
		}
	})
	t.Run("a profile the config no longer has", func(t *testing.T) {
		parent, sub, result := run(t, map[string]any{"task": "t", "tools": []any{"read_file"}, "role": "builder"},
			func(context.Context, string) (SubtaskProfile, error) {
				return SubtaskProfile{}, errors.New(`unknown profile "fast"`)
			})
		calls := parent.allCalls()
		if result.Status != SubtaskStatusDone || len(calls) != 1 || calls[0].Model != "gpt-main" || len(sub.allCalls()) != 0 {
			t.Fatalf("result = %+v, parent calls = %#v", result, calls)
		}
		// The role's prompt still applies.
		if prompt := systemPromptOf(t, calls[0]); !strings.Contains(prompt, "BUILDER-PROMPT") {
			t.Fatalf("system prompt lacks the role: %s", prompt)
		}
	})
	t.Run("the call's own unknown profile still fails", func(t *testing.T) {
		parent, _, result := run(t, map[string]any{"task": "t", "tools": []any{"read_file"}, "role": "builder", "model_profile": "gone"},
			func(context.Context, string) (SubtaskProfile, error) {
				return SubtaskProfile{}, errors.New(`unknown profile "gone"`)
			})
		if result.Status != SubtaskStatusFailed || len(parent.allCalls()) != 0 {
			t.Fatalf("result = %+v", result)
		}
	})
}

// On a role set a call with no role, or with one the set does not have, fails, and the error lists
// the roles: their ids, names and "use when" lines, never a prompt.
func TestSpawnAndCoderNeedARoleOnARoleSet(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(&mockTool{name: "read_file", result: "content"})
	client := newMockClient(finalResponse("must not run"))
	e := New(client, registry, Config{MaxSteps: 5}, DefaultPromptSpec(),
		WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, WorkerRoles: rolesOf(testWorkerRoles())}))
	ran := false
	coder := newCoderTool(coderToolDeps{
		Runner: &execDirectSubtaskRunner{},
		Env:    fakeCoderEnv(t),
		RunSessions: func(context.Context, CoderRequest) (string, error) {
			ran = true
			return "", nil
		},
	})
	ctx := withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, testWorkerRoles())
	dir := t.TempDir()
	calls := map[string]func(role any) (string, error){
		"spawn": func(role any) (string, error) {
			args := map[string]any{"task": "t", "tools": []any{"read_file"}}
			if role != nil {
				args["role"] = role
			}
			return spawnToolFor(t, e).Execute(ctx, args)
		},
		"coder": func(role any) (string, error) {
			args := map[string]any{"coder": "codex", "task": "t", "cwd": dir}
			if role != nil {
				args["role"] = role
			}
			return coder.Execute(ctx, args)
		},
	}
	for name, call := range calls {
		for label, role := range map[string]any{"no role": nil, "an empty role": " ", "an unknown role": "painter"} {
			t.Run(name+" with "+label, func(t *testing.T) {
				_, err := call(role)
				if err == nil {
					t.Fatal("the call ran without a role of the set")
				}
				for _, want := range []string{"builder (Builder): Structured changes across many files.", "reviewer (Reviewer): Checking finished work. Read-only."} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("error does not list %q: %v", want, err)
					}
				}
				if strings.Contains(err.Error(), "PROMPT") {
					t.Fatalf("error shows a prompt: %v", err)
				}
			})
		}
	}
	if ran || len(client.allCalls()) != 0 {
		t.Fatal("a helper started without a role")
	}

	// With no role set picked everything is as before: no role is needed, and one given is not used.
	plain := context.Background()
	out, err := spawnToolFor(t, e).Execute(plain, map[string]any{"task": "t", "tools": []any{"read_file"}, "role": "builder"})
	if err != nil {
		t.Fatalf("spawn on a name set: %v", err)
	}
	var result SubtaskResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Status != SubtaskStatusDone {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if prompt := systemPromptOf(t, client.allCalls()[0]); strings.Contains(prompt, "BUILDER-PROMPT") {
		t.Fatal("a role's prompt was used in a task on a name set")
	}
	if result.Worker == nil || result.Worker.Role != "" || result.Worker.NameSet != DefaultWorkerNameSet {
		t.Fatalf("worker = %+v", result.Worker)
	}
}

// A coder's role goes ahead of its task text, and the role's model profile is not used.
func TestCoderWithARole(t *testing.T) {
	dir := t.TempDir()
	var got CoderRequest
	coder := newCoderTool(coderToolDeps{
		Runner: &execDirectSubtaskRunner{},
		Env:    fakeCoderEnv(t),
		RunSessions: func(_ context.Context, req CoderRequest) (string, error) {
			got = req
			return "ok", nil
		},
	})
	ctx := withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, testWorkerRoles())
	raw, err := coder.Execute(ctx, map[string]any{"coder": "codex", "task": "fix the flaky test", "cwd": dir, "role": "builder"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var result SubtaskResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Status != SubtaskStatusDone {
		t.Fatalf("result = %+v, %v", result, err)
	}
	prompt, task := strings.Index(got.Task, "BUILDER-PROMPT: keep the tests green."), strings.Index(got.Task, "fix the flaky test")
	if prompt < 0 || task < 0 || prompt > task || !strings.Contains(got.Task, "Your role: Builder") {
		t.Fatalf("coder task = %q", got.Task)
	}
	if strings.Contains(got.Task, "fast") {
		t.Fatalf("the model profile reached the coder: %q", got.Task)
	}

	// A role without a prompt leaves the task as the agent wrote it.
	ctx = withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, &WorkerRoleSet{ID: "s", Roles: []WorkerRole{{ID: "plain", Name: "Plain"}}})
	if _, err := coder.Execute(ctx, map[string]any{"coder": "codex", "task": "fix it", "cwd": dir, "role": "plain"}); err != nil || got.Task != "fix it" {
		t.Fatalf("task = %q, %v", got.Task, err)
	}
}

// A worker goes by its role's name. Two with one role at one time are "Builder" and "Builder-2";
// the name is free again when its worker's call has ended.
func TestRoleWorkerNames(t *testing.T) {
	ctx := withWorkerScopeRoles(context.Background(), DefaultWorkerNameSet, testWorkerRoles())
	builder := map[string]any{"role": "builder"}
	first, releaseFirst := allocateToolWorker(ctx, "a", builder)
	second, releaseSecond := allocateToolWorker(ctx, "b", builder)
	third, _ := allocateToolWorker(ctx, "c", builder)
	reviewer, _ := allocateToolWorker(ctx, "d", map[string]any{"role": "reviewer"})
	names := []string{first.snapshot().Name, second.snapshot().Name, third.snapshot().Name, reviewer.snapshot().Name}
	if strings.Join(names, ",") != "Builder,Builder-2,Builder-3,Reviewer" {
		t.Fatalf("names = %v", names)
	}
	if got := second.snapshot(); got.ID != "worker-2" || got.RoleSet != "engineering" || got.Role != "builder" {
		t.Fatalf("second = %+v", got)
	}
	// The same call keeps its worker.
	if again, _ := allocateToolWorker(ctx, "b", builder); again != second {
		t.Fatal("a call was given a second worker")
	}
	releaseSecond()
	if next, _ := allocateToolWorker(ctx, "e", builder); next.snapshot().Name != "Builder-2" {
		t.Fatalf("after Builder-2 ended the next is %q", next.snapshot().Name)
	}
	releaseFirst()
	if next, _ := allocateToolWorker(ctx, "f", builder); next.snapshot().Name != "Builder" {
		t.Fatalf("after Builder ended the next is %q", next.snapshot().Name)
	}
	// A call without a role of the set gets no worker.
	if worker, _ := allocateToolWorker(ctx, "g", map[string]any{"role": "painter"}); worker != nil {
		t.Fatalf("worker without a role = %+v", worker.snapshot())
	}
	if worker, _ := allocateToolWorker(ctx, "h", nil); worker != nil {
		t.Fatalf("worker without a role = %+v", worker.snapshot())
	}
}

// A task paused for approval keeps its role set, each role's prompt and model profile included,
// and resumes with it whatever the owner changed since.
func TestApprovalResumeKeepsTheRoles(t *testing.T) {
	store := newMemoryApprovalStore()
	g := approvalsOnlyGuard(store)
	var installs int
	registry := tools.NewRegistry()
	registry.Register(&mockTool{name: "read_file", result: "content"})
	registry.Register(&countingTool{name: "skill_install", result: "installed", count: &installs})
	client := newMockClient(
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "i1", Name: "skill_install", Arguments: map[string]any{"preview_id": "p1"}}}},
		llm.Result{ToolCalls: []llm.ToolCall{{ID: "s1", Name: "spawn", Arguments: map[string]any{"task": "build", "tools": []any{"read_file"}, "role": "builder"}}}},
		finalResponse("built"),
		finalResponse("done"),
	)
	before := New(client, registry, Config{MaxSteps: 6, DefaultModel: "gpt-main"}, DefaultPromptSpec(), WithGuard(g),
		WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, WorkerRoles: rolesOf(testWorkerRoles())}))
	pending, _, err := before.Run(context.Background(), "work", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	approvalID := pendingApprovalID(t, pending)
	rec, _, err := store.Get(context.Background(), approvalID)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := unmarshalResumeState(rec.ResumeState)
	if err != nil || rs.WorkerRoleSet == nil || rs.WorkerRoleSet.ID != "engineering" || len(rs.WorkerRoleSet.Roles) != 2 {
		t.Fatalf("resume state roles = %+v, %v", rs.WorkerRoleSet, err)
	}
	if role := rs.WorkerRoleSet.Roles[0]; role.Prompt != "BUILDER-PROMPT: keep the tests green." || role.ModelProfile != "fast" {
		t.Fatalf("resume state role = %+v", role)
	}
	if err := g.ResolveApproval(context.Background(), approvalID, guard.ApprovalApproved, "tester", ""); err != nil {
		t.Fatal(err)
	}

	// Meanwhile the owner rewrote the role and gave it another model.
	changed := &WorkerRoleSet{ID: "engineering", Roles: []WorkerRole{{ID: "builder", Name: "Maker", Prompt: "CHANGED-PROMPT", ModelProfile: "slow"}}}
	var resolved []string
	sub := newMockClient(finalResponse("built"))
	after := New(client, registry, Config{MaxSteps: 6, DefaultModel: "gpt-main"}, DefaultPromptSpec(), WithGuard(g),
		WithEngineToolsConfig(EngineToolsConfig{SpawnEnabled: true, WorkerRoles: rolesOf(changed)}),
		WithSubtaskProfileResolver(func(_ context.Context, profile string) (SubtaskProfile, error) {
			resolved = append(resolved, profile)
			return SubtaskProfile{Client: sub, Model: "model-of-" + profile}, nil
		}))
	var worker *WorkerMetadata
	ctx := WithEventSinkContext(context.Background(), EventSinkFunc(func(_ context.Context, event Event) {
		if event.Worker != nil && event.ToolName == "spawn" {
			worker = event.Worker
		}
	}))
	final, _, err := after.Resume(ctx, approvalID)
	if err != nil || final == nil {
		t.Fatalf("Resume() = %#v, %v", final, err)
	}
	if installs != 1 {
		t.Fatalf("installs = %d", installs)
	}
	if len(resolved) != 1 || resolved[0] != "fast" {
		t.Fatalf("resolved profiles = %v, want the profile the task began with", resolved)
	}
	calls := sub.allCalls()
	if len(calls) != 1 {
		t.Fatalf("subagent calls = %d", len(calls))
	}
	if prompt := systemPromptOf(t, calls[0]); !strings.Contains(prompt, "BUILDER-PROMPT") || strings.Contains(prompt, "CHANGED-PROMPT") {
		t.Fatalf("the resumed task's subagent reads: %s", prompt)
	}
	if worker == nil || worker.Name != "Builder" || worker.Role != "builder" {
		t.Fatalf("worker = %+v", worker)
	}
}

// A task that began on a name set stays on it when it resumes, and records from before roles read
// as they did.
func TestRecordsWithoutARole(t *testing.T) {
	var worker WorkerMetadata
	if err := json.Unmarshal([]byte(`{"id":"worker-1","name":"Curie","name_set":"scientists","name_index":1,"profile_image_index":2}`), &worker); err != nil {
		t.Fatal(err)
	}
	if worker.Name != "Curie" || worker.NameSet != "scientists" || worker.RoleSet != "" || worker.Role != "" {
		t.Fatalf("worker = %+v", worker)
	}
	raw, err := json.Marshal(worker)
	if err != nil || strings.Contains(string(raw), "role") {
		t.Fatalf("a worker without a role writes %s, %v", raw, err)
	}
	role, _ := allocateToolWorker(withWorkerScopeRoles(context.Background(), "", testWorkerRoles()), "a", map[string]any{"role": "reviewer"})
	raw, err = json.Marshal(role.snapshot())
	if err != nil || !strings.Contains(string(raw), `"role_set":"engineering"`) || !strings.Contains(string(raw), `"role":"reviewer"`) ||
		!strings.Contains(string(raw), `"name":"Reviewer"`) || strings.Contains(string(raw), "name_set") || strings.Contains(string(raw), "name_index") {
		t.Fatalf("a worker with a role writes %s, %v", raw, err)
	}

	// A resume state from before roles: the resumed task is on names, even with a role set
	// picked now, and one given a role is not held to it.
	rs, err := unmarshalResumeState([]byte(`{"workers_allocated":1,"worker_seed":7,"worker_name_set":"musicians"}`))
	if err != nil || rs.WorkerRoleSet != nil {
		t.Fatalf("resume state = %+v, %v", rs.WorkerRoleSet, err)
	}
	ctx := withResumedWorkerScope(context.Background(), rs.WorkersAllocated, rs.WorkerSeed, rs.WorkerNameSet, DefaultWorkerNameSet)
	ctx = withResumedWorkerRoles(ctx, rs.WorkerRoleSet)
	if workerRolesFromContext(ctx) != nil {
		t.Fatal("a task from before roles resumed on a role set")
	}
	got, _ := allocateToolWorker(ctx, "after", map[string]any{"role": "builder"})
	if snap := got.snapshot(); snap.NameSet != WorkerNameSetMusicians || snap.Role != "" || snap.ID != "worker-2" {
		t.Fatalf("worker after the pause = %+v", snap)
	}
}
