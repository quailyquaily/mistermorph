package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"
)

func sprintRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "sprint"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// installSprint installs plugins/sprint, linked in place, into a store of its own.
func installSprint(t *testing.T) (*Store, *Plugin) {
	t.Helper()
	store := NewStore(t.TempDir())
	rec, err := store.Install(context.Background(), InstallOptions{Source: sprintRoot(t)})
	if err != nil {
		t.Fatalf("Install(plugins/sprint): %v", err)
	}
	p, err := store.Load(rec)
	if err != nil {
		t.Fatalf("Load(sprint): %v", err)
	}
	return store, p
}

// sprintState is the part of the sprint harness's state.json the tests read.
type sprintState struct {
	Order    []string                 `json:"order"`
	Newest   string                   `json:"newest"`
	Missions map[string]sprintMission `json:"missions"`
	Service  struct {
		Error string `json:"error"`
	} `json:"service"`
}

type sprintMission struct {
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	WorkspaceDir  string  `json:"workspace_dir"`
	WorkDir       string  `json:"work_dir"`
	Phase         string  `json:"phase"`
	Status        string  `json:"status"`
	Reason        string  `json:"reason"`
	Error         string  `json:"error"`
	CurrentSprint int     `json:"current_sprint"`
	Iteration     int     `json:"iteration"`
	MaxIterations int     `json:"max_iterations"`
	BudgetUSD     float64 `json:"budget_usd"`
	CostUSD       float64 `json:"cumulative_cost_usd"`
	Spec          string  `json:"spec"`
	PlanSource    string  `json:"plan_source"`
	Inflight      *struct {
		Role      string `json:"role"`
		Sprint    int    `json:"sprint"`
		Iteration int    `json:"iteration"`
		SessionID string `json:"session_id"`
	} `json:"inflight"`
	Sessions []struct {
		Role        string  `json:"role"`
		Sprint      int     `json:"sprint"`
		Iteration   int     `json:"iteration"`
		SessionID   string  `json:"session_id"`
		ToolSession string  `json:"tool_session"`
		CostUSD     float64 `json:"cost_usd"`
	} `json:"sessions"`
	Sprints []struct {
		N              int    `json:"n"`
		Title          string `json:"title"`
		Status         string `json:"status"`
		ContractStatus string `json:"contract_status"`
		AgreedBy       string `json:"contract_agreed_by"`
		Criteria       []struct {
			ID        string  `json:"id"`
			Threshold float64 `json:"threshold"`
			Weight    float64 `json:"weight"`
			Source    string  `json:"source"`
		} `json:"criteria"`
		Evaluations map[string]struct {
			OverallPassed bool    `json:"overall_passed"`
			WeightedScore float64 `json:"weighted_score"`
			Source        string  `json:"source"`
			SessionID     string  `json:"session_id"`
			Feedback      string  `json:"feedback_summary"`
			Grades        []struct {
				CriterionID string  `json:"criterion_id"`
				Score       float64 `json:"score"`
				Passed      bool    `json:"passed"`
				Evidence    string  `json:"evidence"`
			} `json:"grades"`
		} `json:"evaluations"`
	} `json:"sprints"`
}

func (s sprintState) mission() sprintMission { return s.Missions[s.Newest] }

func (m sprintMission) running(role string) bool {
	return m.Inflight != nil && m.Inflight.Role == role && m.Inflight.SessionID != ""
}

func readSprintState(t *testing.T, p *Plugin) sprintState {
	t.Helper()
	var st sprintState
	raw, err := os.ReadFile(p.canvasStatePath())
	if err != nil {
		if os.IsNotExist(err) {
			return st
		}
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("state.json does not read: %v\n%s", err, raw)
	}
	return st
}

func waitSprint(t *testing.T, p *Plugin, what string, ok func(sprintMission) bool) sprintMission {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		m := readSprintState(t, p).mission()
		if ok(m) {
			return m
		}
		if time.Now().After(deadline) {
			raw, _ := os.ReadFile(p.canvasStatePath())
			t.Fatalf("timed out waiting for %s; state: %s", what, raw)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func TestSprintPluginValidatesAndLoads(t *testing.T) {
	root := sprintRoot(t)
	report := Validate(root)
	if !report.OK() || len(report.Notes) != 0 {
		t.Fatalf("Validate(plugins/sprint) problems=%v notes=%v", report.Problems, report.Notes)
	}
	_, p := installSprint(t)
	if !p.HasCapability(CapabilityWorkspace) || !p.HasCapability(CapabilityOrchestration) || len(p.Capabilities) != 2 {
		t.Fatalf("capabilities = %v", p.Capabilities)
	}
	if p.Service == nil || p.Service.Entry != "service.js" {
		t.Fatalf("service = %+v", p.Service)
	}
	if p.Tools == nil || p.Tools.Entry != "tools.js" || !p.Tools.OnDemand {
		t.Fatalf("tools = %+v (problem %q)", p.Tools, p.ToolsProblem)
	}
	if p.Canvas == nil || p.Canvas.Surface != "both" || !p.Canvas.StartExpanded {
		t.Fatalf("canvas = %+v (problem %q)", p.Canvas, p.CanvasProblem)
	}
	// Every action of the page is the JS module; only what throws something away asks first.
	confirms := map[string]bool{}
	for _, action := range p.Canvas.Actions {
		if action.Entry != "canvas/actions.js" || action.Command != "" {
			t.Errorf("action %s = %+v", action.Name, action)
		}
		confirms[action.Name] = action.Confirm
	}
	if want := map[string]bool{"pause": false, "resume": false, "confirm": false, "forget": true}; !reflect.DeepEqual(confirms, want) {
		t.Fatalf("canvas actions = %v", confirms)
	}

	// The roles, as the role set plugin:sprint. The Generator may use any tool; the Planner and
	// the Evaluator have no tool that writes a file, and both may record their artifact. A coding
	// CLI cannot take a tool-limited role, so each of the two has a variant without a tool list,
	// which differs from it in nothing but how the work is handed in.
	prompts := map[string]string{}
	for _, agent := range p.Agents {
		prompts[agent.ID] = agent.Prompt
	}
	for _, base := range []string{"planner", "evaluator"} {
		a, b := strings.Split(prompts[base], "\n"), strings.Split(prompts[base+"-cli"], "\n")
		differ := 0
		for i := range a {
			if len(a) != len(b) || a[i] != b[i] {
				differ++
			}
		}
		if len(a) != len(b) || differ != 2 || !strings.Contains(prompts[base+"-cli"], "coding CLI") || !strings.Contains(prompts[base+"-cli"], "final reply") {
			t.Errorf("role %s-cli differs from %s in %d of %d/%d lines", base, base, differ, len(a), len(b))
		}
	}
	roles := map[string][]string{}
	for _, agent := range p.Agents {
		roles[agent.ID] = agent.Tools
		if agent.Description == "" || len(agent.Prompt) < 400 {
			t.Errorf("role %s: description %q, prompt of %d", agent.ID, agent.Description, len(agent.Prompt))
		}
	}
	const write = "plugin_sprint__sprint_write_artifact"
	want := map[string][]string{
		"planner":       {"read_file", "bash", "web_search", "url_fetch", write},
		"planner-cli":   nil,
		"generator":     nil,
		"evaluator":     {"read_file", "bash", write},
		"evaluator-cli": nil,
	}
	if !reflect.DeepEqual(roles, want) {
		t.Fatalf("roles = %v", roles)
	}

	// The settings, with their defaults.
	defaults := map[string]string{}
	for _, field := range p.Config {
		defaults[field.Key+":"+field.Type] = fmt.Sprint(field.Default)
	}
	wantConfig := map[string]string{
		"generator_coder:string": "<nil>", "generator_model_profile:string": "<nil>",
		"evaluator_coder:string": "<nil>", "evaluator_model_profile:string": "<nil>",
		"planner_coder:string": "<nil>", "planner_model_profile:string": "<nil>",
		"max_iterations:number": "5", "budget_usd:number": "0",
		"confirm_contract:boolean": "false", "worktree_new:boolean": "true",
	}
	if !reflect.DeepEqual(defaults, wantConfig) {
		t.Fatalf("config = %v", defaults)
	}

	logo, err := os.Open(filepath.Join(root, "logo.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer logo.Close()
	if cfg, err := png.DecodeConfig(logo); err != nil || cfg.Width != cfg.Height || cfg.Width < 256 || cfg.Width > 512 {
		t.Fatalf("logo.png = %+v, %v", cfg, err)
	}

	// Every file the plugin is made of is in `files`, so an install from a manifest URL gets it.
	var manifest struct {
		Files []string `json:"files"`
	}
	raw, err := os.ReadFile(filepath.Join(root, NativeManifest))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	var onDisk []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".morph-plugin" || rel == "tests" {
				return filepath.SkipDir
			}
			return nil
		}
		onDisk = append(onDisk, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(onDisk)
	listed := append([]string(nil), manifest.Files...)
	sort.Strings(listed)
	if !reflect.DeepEqual(onDisk, listed) {
		t.Fatalf("files on disk %v\nfiles listed %v", onDisk, listed)
	}
	// The page is one file with nothing to fetch: the Canvas sandbox loads no sibling file.
	page, err := os.ReadFile(filepath.Join(root, "canvas", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"<script src", "<link", "fetch(", "http://", "https://"} {
		if bytes.Contains(page, []byte(banned)) {
			t.Errorf("canvas/index.html contains %q", banned)
		}
	}
	// The page shows what the item asks for, and calls only actions the manifest has.
	for _, part := range []string{`id="phases"`, "Weighted score", "data-act=\"evidence\"", "open_session", "cumulative_cost_usd", `chip user`, `"watch"`} {
		if !bytes.Contains(page, []byte(part)) {
			t.Errorf("canvas/index.html lacks %q", part)
		}
	}
	// Before anything is kept, the page gets a state it can show as "no mission yet".
	var seed sprintState
	seedRaw, err := os.ReadFile(p.canvasSeedPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(seedRaw, &seed); err != nil || seed.Order == nil || len(seed.Order) != 0 || seed.Missions == nil {
		t.Fatalf("seed state = %s (%v)", seedRaw, err)
	}
}

// The rules of the harness (lenient JSON, grading against thresholds, the retry with the failed
// round's feedback, the stale evaluation cleared before an Evaluator starts, the budget pause,
// the evidence a passed sprint needs, who may call which tool) are tested in JavaScript, in the
// runtime the plugin runs in, with a clock the test moves: plugins/sprint/tests/sprint_test.js
// imports lib/sprint.js and answers what failed.
func TestSprintModelUnitTests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	host, err := jsvm.Start(ctx, jsvm.Options{
		PluginName:      "sprint",
		PluginRoot:      sprintRoot(t),
		DataDir:         t.TempDir(),
		Entry:           "tests/sprint_test.js",
		RequiredHook:    "runTests",
		StateFile:       "unit_state.json",
		CanvasStatePath: filepath.Join(t.TempDir(), CanvasStateFile),
	})
	if err != nil {
		t.Fatalf("load tests/sprint_test.js: %v", err)
	}
	defer host.Close()
	var result struct {
		Count    int      `json:"count"`
		Failures []string `json:"failures"`
	}
	if err := host.CallHook(ctx, "runTests", map[string]any{}, &result); err != nil {
		t.Fatalf("runTests: %v", err)
	}
	if result.Count < 240 {
		t.Fatalf("only %d checks ran", result.Count)
	}
	for _, failure := range result.Failures {
		t.Error(failure)
	}
}

// sprintTopics stands in for the Console runtime behind host.topics: conversations that run
// until the test ends their turn, with a cost and a last reply.
type sprintTopics struct {
	mu sync.Mutex
	// limited holds the roles that have a tool list ("plugin:sprint/planner"), with the list.
	limited  map[string][]string
	refused  []map[string]any
	created  []map[string]any
	stopped  []string
	sessions map[string]map[string]any
	replies  map[string]string
}

// newSprintTopics takes the plugin as it was loaded: which of its roles limit tools is read from
// its agent files, as the runtime reads it.
func newSprintTopics(p *Plugin) *sprintTopics {
	limited := map[string][]string{}
	for _, agent := range p.Agents {
		if len(agent.Tools) > 0 {
			limited["plugin:"+p.Name+"/"+agent.ID] = agent.Tools
		}
	}
	return &sprintTopics{limited: limited, sessions: map[string]map[string]any{}, replies: map[string]string{}}
}

func (f *sprintTopics) handle(_ context.Context, op string, raw json.RawMessage) (any, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req map[string]any
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, 400, err
	}
	switch op {
	case "create":
		// The runtime's rule (resolveExplicitTopicRole): a role's tool list is never dropped, and
		// a coding CLI's own tools cannot be limited, so the two together are refused.
		role, _ := req["role"].(string)
		if coder, _ := req["coder"].(string); coder != "" && len(f.limited[role]) > 0 {
			f.refused = append(f.refused, req)
			return nil, 400, fmt.Errorf("the role %s may only use these tools: %s. A coding CLI has its own tools, which cannot be limited, so a coder cannot take this role", role, strings.Join(f.limited[role], ", "))
		}
		if _, known := f.limited[role]; !known && !strings.HasSuffix(role, "/generator") && !strings.HasSuffix(role, "-cli") {
			return nil, 400, fmt.Errorf("role %q not found", role)
		}
		f.created = append(f.created, req)
		id := fmt.Sprintf("t%d", len(f.created))
		f.sessions["console:"+id] = map[string]any{"exists": true, "state": "running"}
		dir := req["workspace"]
		if req["worktree"] == "new" {
			dir = "/state/worktrees/" + id
		}
		return map[string]any{"topic_id": id, "session_id": "console:" + id, "workspace_dir": dir}, 0, nil
	case "status":
		out := map[string]any{}
		for _, key := range req["sessions"].([]any) {
			if st, ok := f.sessions[key.(string)]; ok {
				out[key.(string)] = st
			} else {
				out[key.(string)] = map[string]any{"exists": false}
			}
		}
		return map[string]any{"sessions": out}, 0, nil
	case "read":
		session, _ := req["session_id"].(string)
		messages := []map[string]any{{"role": "user", "text": "the task", "created_at": ""}}
		if reply := f.replies[session]; reply != "" {
			messages = append(messages, map[string]any{"role": "assistant", "text": reply, "created_at": ""})
		}
		return map[string]any{"session_id": session, "messages": messages}, 0, nil
	case "stop":
		session, _ := req["session_id"].(string)
		f.stopped = append(f.stopped, session)
		return map[string]any{"stopped": true}, 0, nil
	}
	return nil, 400, fmt.Errorf("unexpected topics operation %q", op)
}

// settle ends the session's turn with what it has cost and what it last said.
func (f *sprintTopics) settle(session string, cost float64, reply string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[session] = map[string]any{
		"exists": true, "state": "done", "settled_at": time.Now().UTC().Format(time.RFC3339Nano), "last_reply": reply,
		"usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0, "cost_usd": cost},
	}
	f.replies[session] = reply
}

func (f *sprintTopics) request(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i >= len(f.created) {
		return nil
	}
	return f.created[i]
}

func (f *sprintTopics) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.created)
}

// sprintPage is the Console page's side: its JS actions, run as the Console runs them.
type sprintPage struct{ store *Store }

func (s sprintPage) act(name string, args map[string]any) error {
	raw, _ := json.Marshal(args)
	_, err := s.store.CanvasAction(context.Background(), CanvasActionRequest{Name: "sprint", Action: name, Args: raw}, nil)
	return err
}

// The three modules as the runtime runs them, on one state and in real time: a tool call starts
// a mission, the service starts the Planner, then a Generator and a fresh Evaluator for every
// round, a failed round's verdict goes back to the Generator, the budget pauses the mission, the
// page resumes it, and the mission is done only on the evaluations that prove it.
func TestSprintServiceToolsAndPageShareOneState(t *testing.T) {
	store, p := installSprint(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workspace := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	// The plugin's settings as the owner left them: a coding CLI builds, another profile grades,
	// and the owner confirms every contract.
	config := map[string]any{
		"generator_coder": "codex", "evaluator_model_profile": "strict",
		"max_iterations": 3, "budget_usd": 5, "confirm_contract": true, "worktree_new": true,
	}
	start := func(entry, required, stateFile string, topics func(context.Context, string, json.RawMessage) (any, int, error)) *jsvm.Host {
		t.Helper()
		host, err := jsvm.Start(ctx, jsvm.Options{
			PluginName:        p.Name,
			PluginRoot:        p.Root,
			DataDir:           p.DataDir,
			Entry:             entry,
			RequiredHook:      required,
			StateFile:         stateFile,
			CanvasStatePath:   p.canvasStatePath(),
			CanvasSeedPath:    p.canvasSeedPath(),
			Config:            config,
			OrchestrationFunc: topics,
		})
		if err != nil {
			t.Fatalf("start %s: %v", entry, err)
		}
		t.Cleanup(host.Close)
		return host
	}

	// The tools module has no orchestrator, as in the runtime: it only writes what is wanted.
	tools := start("tools.js", "execute", "tools_state.json", nil)
	var declared []struct {
		Name   string         `json:"name"`
		Schema map[string]any `json:"schema"`
	}
	if err := tools.ReadExport(ctx, "tools", &declared); err != nil {
		t.Fatal(err)
	}
	schemas := map[string]*jsonschema.Resolved{}
	var names []string
	for _, d := range declared {
		names = append(names, d.Name)
		if d.Schema["type"] != "object" || d.Schema["additionalProperties"] != false {
			t.Errorf("tool %s schema = %v", d.Name, d.Schema)
		}
		// The schema compiles in the validator the runtime checks arguments with.
		raw, _ := json.Marshal(d.Schema)
		var schema jsonschema.Schema
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("tool %s schema: %v", d.Name, err)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			t.Fatalf("tool %s schema does not resolve: %v", d.Name, err)
		}
		schemas[d.Name] = resolved
	}
	if want := []string{"sprint_start", "sprint_status", "sprint_pause", "sprint_resume", "sprint_write_artifact"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("tools = %v", names)
	}
	// A tool call carries the UUID the runtime makes of the conversation's key, and is checked
	// against the tool's schema first, as the runtime does.
	owner := SessionID("console:lead")
	call := func(session, name string, args map[string]any, audience map[string]any) (string, error) {
		if err := schemas[name].Validate(args); err != nil {
			return "", fmt.Errorf("schema: %w", err)
		}
		req := map[string]any{"name": name, "args": args, "session_id": session, "cwd": workspace}
		if audience != nil {
			req["audience"] = audience
		}
		raw, err := tools.CallHookRaw(ctx, "execute", req)
		return string(raw), err
	}
	must := func(session, name string, args map[string]any) string {
		t.Helper()
		out, err := call(session, name, args, map[string]any{"kind": "owner"})
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return out
	}

	// Nothing yet: a clear answer, and nothing written.
	if out := must(owner, "sprint_status", map[string]any{}); !strings.Contains(out, `"missions":[]`) || !strings.Contains(out, "no sprint mission yet") {
		t.Fatalf("sprint_status on nothing = %s", out)
	}
	if _, err := call(owner, "sprint_resume", map[string]any{}, nil); err == nil || !strings.Contains(err.Error(), "there is no sprint mission yet") {
		t.Fatalf("sprint_resume with no mission: %v", err)
	}
	if _, err := call(owner, "sprint_start", map[string]any{"goal": "x", "criteria": []any{"a sentence"}}, nil); err == nil || !strings.Contains(err.Error(), "schema") {
		t.Fatalf("a criterion that is no object passed the schema: %v", err)
	}
	// A contact's conversation can neither start a mission nor read one.
	contact := map[string]any{"kind": "contact", "id": "tg:42"}
	for _, name := range []string{"sprint_start", "sprint_status", "sprint_pause", "sprint_resume"} {
		args := map[string]any{}
		if name == "sprint_start" {
			args["goal"] = "Build something for me."
		}
		if _, err := call(SessionID("tg:42"), name, args, contact); err == nil || !strings.Contains(err.Error(), "only the owner can") {
			t.Fatalf("%s from a contact: %v", name, err)
		}
	}
	if _, err := os.Stat(p.canvasStatePath()); !os.IsNotExist(err) {
		t.Fatalf("the refused calls wrote a state: %v", err)
	}
	page := sprintPage{store}
	if err := page.act("resume", map[string]any{"mission": "m-nope"}); err == nil || !strings.Contains(err.Error(), `no sprint mission "m-nope"`) {
		t.Fatalf("the page's resume of nothing: %v", err)
	}

	// The owner starts a mission, with one criterion of their own.
	out := must(owner, "sprint_start", map[string]any{
		"goal":     "Build a CSV to JSON converter.\nIt must handle quoted fields.",
		"criteria": []any{map[string]any{"id": "quoted", "description": "A quoted field with a comma converts correctly.", "threshold": 90}},
	})
	if !strings.Contains(out, `"phase":"planning"`) || !strings.Contains(out, `"max_iterations":3`) || !strings.Contains(out, `"budget_usd":5`) || !strings.Contains(out, `"confirm_contract":true`) || !strings.Contains(out, `"worktree":"new"`) {
		t.Fatalf("sprint_start = %s", out)
	}
	st := readSprintState(t, p)
	id := st.Newest
	if m := st.mission(); m.WorkspaceDir != workspace || m.Title != "Build a CSV to JSON converter." || m.Inflight != nil || len(m.Sessions) != 0 {
		t.Fatalf("a mission before the service runs = %+v", m)
	}

	// The service starts the Planner: no model, no tool call.
	topics := newSprintTopics(p)
	service := start("service.js", "run", "service_state.json", topics.handle)
	served := make(chan error, 1)
	go func() { served <- service.RunService(ctx, nil) }()

	m := waitSprint(t, p, "the Planner", func(m sprintMission) bool { return m.running("planner") })
	if s := m.Sessions[0]; s.SessionID != "console:t1" || s.ToolSession != SessionID("console:t1") || s.Role != "planner" {
		t.Fatalf("the Planner's conversation = %+v", s)
	}
	created := topics.request(0)
	if created["title"] != "Build a CSV to JSON converter. · Planner" || created["role"] != "plugin:sprint/planner" || created["workspace"] != workspace ||
		created["worktree"] != "inherit" || !reflect.DeepEqual(created["attach_plugins"], []any{"sprint"}) || created["coder"] != nil || created["model_profile"] != nil {
		t.Fatalf("the Planner's create request = %v", created)
	}
	task, _ := created["task"].(string)
	for _, part := range []string{"You are the Planner", id, "It must handle quoted fields.", "quoted (threshold 90", "$plugin_sprint__sprint_write_artifact"} {
		if !strings.Contains(task, part) {
			t.Fatalf("the Planner's task lacks %q:\n%s", part, task)
		}
	}

	// The Planner records its work from its own conversation: the session of the call says who it is.
	planner := SessionID("console:t1")
	must(planner, "sprint_write_artifact", map[string]any{"kind": "spec", "content": "# Converter\nReads CSV on stdin, writes JSON."})
	plan := "```json\n" + `{"sprints":[
	  {"title":"Parser","description":"Parse CSV.","criteria":[
	    {"id":"tests","description":"go test ./... passes","threshold":80,"weight":2},
	    {"id":"quoted","description":"quoted fields, more or less","threshold":10,"source":"user"},],},
	  {"title":"CLI","description":"csv2json reads stdin.","criteria":[{"id":"cli","description":"echo a,b | csv2json prints JSON"}]}
	]}` + "\n```"
	if out := must(planner, "sprint_write_artifact", map[string]any{"kind": "sprints", "content": plan}); !strings.Contains(out, `"sprints":2`) || !strings.Contains(out, `"repaired":true`) {
		t.Fatalf("the plan = %s", out)
	}
	// A stranger's call is refused whatever it names.
	if _, err := call(SessionID("tg:42"), "sprint_write_artifact", map[string]any{"mission": id, "kind": "spec", "content": "mine now"}, contact); err == nil || !strings.Contains(err.Error(), "only the owner or a conversation of the mission") {
		t.Fatalf("a stranger's artifact: %v", err)
	}
	topics.settle("console:t1", 0.5, "Planned.")

	// The contract of sprint 1 waits for the owner; the owner's criterion kept its threshold.
	m = waitSprint(t, p, "the contract to wait", func(m sprintMission) bool { return m.Status == "waiting_user" })
	if m.Phase != "contract" || m.Reason != "contract" || m.Inflight != nil || len(m.Sprints) != 2 || m.Spec != "# Converter\nReads CSV on stdin, writes JSON." || m.PlanSource != "planner" {
		t.Fatalf("after planning = %+v", m)
	}
	first := m.Sprints[0]
	if first.ContractStatus != "draft" || len(first.Criteria) != 2 || first.Criteria[0].ID != "tests" || first.Criteria[0].Threshold != 80 || first.Criteria[0].Weight != 2 || first.Criteria[0].Source != "planner" ||
		first.Criteria[1].ID != "quoted" || first.Criteria[1].Threshold != 90 || first.Criteria[1].Source != "user" {
		t.Fatalf("sprint 1 = %+v", first)
	}
	time.Sleep(2500 * time.Millisecond)
	if n := topics.count(); n != 1 {
		t.Fatalf("%d conversations were started while the contract waited", n)
	}
	// The owner confirms on the page.
	if err := page.act("confirm", map[string]any{"mission": id}); err != nil {
		t.Fatal(err)
	}
	m = waitSprint(t, p, "the Generator", func(m sprintMission) bool { return m.running("generator") })
	if m.Sprints[0].ContractStatus != "agreed" || m.Sprints[0].AgreedBy != "user" || m.Phase != "generating" || m.Iteration != 1 || m.WorkDir != "/state/worktrees/t2" {
		t.Fatalf("round 1 = %+v", m)
	}
	gen := topics.request(1)
	if gen["title"] != "Build a CSV to JSON converter. · S1 R1 Generator" || gen["role"] != "plugin:sprint/generator" || gen["coder"] != "codex" || gen["worktree"] != "new" || gen["workspace"] != workspace {
		t.Fatalf("the Generator's create request = %v", gen)
	}

	// The Generator cannot grade its own work, and neither can the owner's conversation.
	passing := `{"grades":[{"criterion_id":"tests","score":100,"passed":true,"evidence":"ok"},{"criterion_id":"quoted","score":100,"passed":true,"evidence":"ok"}],"overall_passed":true}`
	for _, session := range []string{SessionID("console:t2"), owner} {
		if _, err := call(session, "sprint_write_artifact", map[string]any{"kind": "evaluation", "content": passing}, nil); err == nil || !strings.Contains(err.Error(), "only from the Evaluator of the round that is being graded") {
			t.Fatalf("an evaluation from %s: %v", session, err)
		}
	}
	topics.settle("console:t2", 1.0, "All done, everything passes, I promise.")

	// A fresh Evaluator, in the Generator's worktree, told nothing of what the Generator said.
	waitSprint(t, p, "the Evaluator", func(m sprintMission) bool { return m.running("evaluator") })
	ev := topics.request(2)
	evTask, _ := ev["task"].(string)
	if ev["title"] != "Build a CSV to JSON converter. · S1 R1 Evaluator" || ev["role"] != "plugin:sprint/evaluator" || ev["model_profile"] != "strict" || ev["coder"] != nil ||
		ev["worktree"] != "inherit" || ev["workspace"] != "/state/worktrees/t2" || ev["origin_session"] != nil {
		t.Fatalf("the Evaluator's create request = %v", ev)
	}
	if strings.Contains(evTask, "I promise") || strings.Contains(evTask, "console:t2") || !strings.Contains(evTask, `"kind": "evaluation", "sprint": 1, "iteration": 1`) || !strings.Contains(evTask, "# Converter") {
		t.Fatalf("the Evaluator's task:\n%s", evTask)
	}
	// It claims a pass with one score under its threshold: the round fails.
	evaluator := SessionID("console:t3")
	out = must(evaluator, "sprint_write_artifact", map[string]any{"kind": "evaluation", "sprint": 1, "iteration": 1, "content": `{"grades":[
	  {"criterion_id":"tests","score":95,"passed":true,"evidence":"go test ./... ok"},
	  {"criterion_id":"quoted","score":55,"passed":true,"evidence":"echo '\"a,b\",c' | csv2json printed three fields"}],
	  "overall_passed":true,"feedback_summary":"Quoted commas split the field."}`})
	if !strings.Contains(out, `"overall_passed":false`) {
		t.Fatalf("the evaluation = %s", out)
	}
	topics.settle("console:t3", 0.5, "Recorded.")

	m = waitSprint(t, p, "round 2", func(m sprintMission) bool { return m.Iteration == 2 && m.running("generator") })
	if e := m.Sprints[0].Evaluations["1"]; e.OverallPassed || e.SessionID != "console:t3" || e.Source != "tool" || len(e.Grades) != 2 || e.Grades[1].Passed || !e.Grades[0].Passed {
		t.Fatalf("round 1's evaluation = %+v", e)
	}
	retry := topics.request(3)
	retryTask, _ := retry["task"].(string)
	if retry["title"] != "Build a CSV to JSON converter. · S1 R2 Generator" || retry["worktree"] != "inherit" || retry["workspace"] != "/state/worktrees/t2" {
		t.Fatalf("round 2's create request = %v", retry)
	}
	for _, part := range []string{"round 2 of at most 3", "- quoted: 55/90 FAILED", "printed three fields", "Feedback: Quoted commas split the field."} {
		if !strings.Contains(retryTask, part) {
			t.Fatalf("round 2's task lacks %q:\n%s", part, retryTask)
		}
	}

	// Round 2 takes the mission over its budget: it is paused, and no Evaluator is started.
	topics.settle("console:t4", 3.5, "Fixed.")
	m = waitSprint(t, p, "the budget pause", func(m sprintMission) bool { return m.Status == "paused" && m.Inflight == nil })
	if m.Reason != "budget" || m.Phase != "evaluating" || m.CostUSD != 5.5 || !strings.Contains(m.Error, "$5.50 of its $5.00 budget") {
		t.Fatalf("over budget = %+v", m)
	}
	time.Sleep(2500 * time.Millisecond)
	if n := topics.count(); n != 4 {
		t.Fatalf("%d conversations: one was started over budget", n)
	}
	if err := page.act("resume", map[string]any{"mission": id}); err == nil || !strings.Contains(err.Error(), "pass a higher budget_usd") {
		t.Fatalf("resume over budget: %v", err)
	}
	if out := must(owner, "sprint_status", map[string]any{}); !strings.Contains(out, `"reason":"budget"`) || !strings.Contains(out, `"cumulative_cost_usd":5.5`) || !strings.Contains(out, `"score":55`) {
		t.Fatalf("sprint_status = %s", out)
	}
	if err := page.act("resume", map[string]any{"mission": id, "budget_usd": 20}); err != nil {
		t.Fatal(err)
	}

	// A new Evaluator for round 2. Its evaluation comes in its final reply, as a coding CLI's would.
	waitSprint(t, p, "round 2's Evaluator", func(m sprintMission) bool { return m.running("evaluator") && m.Inflight.Iteration == 2 })
	if topics.request(4)["title"] != "Build a CSV to JSON converter. · S1 R2 Evaluator" {
		t.Fatalf("round 2's Evaluator = %v", topics.request(4))
	}
	// The Evaluator of round 1 is too late to say anything about round 2.
	if _, err := call(evaluator, "sprint_write_artifact", map[string]any{"kind": "evaluation", "content": passing}, nil); err == nil || !strings.Contains(err.Error(), "not from the evaluator of sprint 1 round 1") {
		t.Fatalf("a stale Evaluator: %v", err)
	}
	topics.settle("console:t5", 0.5, "Verified.\n```json\n{\"grades\":[{\"criterion_id\":\"tests\",\"score\":90,\"evidence\":\"ok\"},{\"criterion_id\":\"quoted\",\"score\":96,\"evidence\":\"one field\"}],\"overall_passed\":true,}\n```")

	// Sprint 1 passed on that evaluation; sprint 2's contract waits; sprint_resume confirms it.
	m = waitSprint(t, p, "sprint 2's contract", func(m sprintMission) bool { return m.CurrentSprint == 1 && m.Status == "waiting_user" })
	if s := m.Sprints[0]; s.Status != "passed" || !s.Evaluations["2"].OverallPassed || s.Evaluations["2"].Source != "reply" || s.Evaluations["2"].SessionID != "console:t5" {
		t.Fatalf("sprint 1 = %+v", s)
	}
	if out := must(owner, "sprint_resume", map[string]any{}); !strings.Contains(out, `"confirmed_contract":true`) {
		t.Fatalf("sprint_resume = %s", out)
	}
	waitSprint(t, p, "sprint 2's Generator", func(m sprintMission) bool { return m.running("generator") && m.Inflight.Sprint == 2 })
	// The owner pauses on the page; the turn that runs is applied, and nothing follows it.
	if err := page.act("pause", map[string]any{"mission": id}); err != nil {
		t.Fatal(err)
	}
	topics.settle("console:t6", 0.25, "Built the CLI.")
	m = waitSprint(t, p, "the paused mission to take the Generator's turn", func(m sprintMission) bool { return m.Phase == "evaluating" && m.Inflight == nil })
	if m.Status != "paused" || m.Reason != "user" {
		t.Fatalf("paused = %+v", m)
	}
	if err := page.act("forget", map[string]any{"mission": id}); err != nil {
		t.Fatal(err)
	}
	if st := readSprintState(t, p); len(st.Order) != 0 || st.Newest != "" || st.Service.Error != "" {
		t.Fatalf("after forget = %+v", st)
	}

	// A second mission, without confirmation, runs to the end on its own: it is done only when
	// its one sprint has an evaluation that passes.
	must(owner, "sprint_start", map[string]any{"goal": "Add a --version flag.", "confirm_contract": false, "worktree": "inherit", "generator_model_profile": "fast"})
	waitSprint(t, p, "the second Planner", func(m sprintMission) bool { return m.running("planner") })
	topics.settle("console:t7", 0, "I have no plan.")
	m = waitSprint(t, p, "the second Generator", func(m sprintMission) bool { return m.running("generator") })
	if len(m.Sprints) != 1 || m.PlanSource != "default" || m.Sprints[0].AgreedBy != "auto" || m.WorkDir != workspace {
		t.Fatalf("a mission whose Planner planned nothing = %+v", m)
	}
	if g := topics.request(7); g["model_profile"] != "fast" || g["coder"] != nil || g["worktree"] != "inherit" {
		t.Fatalf("the second Generator = %v", g)
	}
	topics.settle("console:t8", 0, "Done.")
	waitSprint(t, p, "the second Evaluator", func(m sprintMission) bool { return m.running("evaluator") })
	must(SessionID("console:t9"), "sprint_write_artifact", map[string]any{"kind": "evaluation", "content": `{"grades":[{"criterion_id":"c1","score":88,"evidence":"app --version prints 1.2.0"}]}`})
	if m := readSprintState(t, p).mission(); m.Status != "running" || m.Sprints[0].Status == "passed" {
		t.Fatalf("the mission moved before the Evaluator ended: %+v", m)
	}
	topics.settle("console:t9", 0, "Recorded.")
	m = waitSprint(t, p, "the mission to be done", func(m sprintMission) bool { return m.Status == "done" })
	if m.Phase != "done" || m.Sprints[0].Status != "passed" || !m.Sprints[0].Evaluations["1"].OverallPassed || m.Inflight != nil {
		t.Fatalf("done = %+v", m)
	}

	// A third mission with a coding CLI for every role. The Planner and the Evaluator take their
	// variants without a tool list, since the runtime refuses a coding CLI in a tool-limited role;
	// the plan and the evaluation are read from what they said last.
	must(owner, "sprint_start", map[string]any{"goal": "Add a --help flag.", "confirm_contract": false, "worktree": "inherit", "planner_coder": "claude", "evaluator_coder": "grok"})
	m = waitSprint(t, p, "the third Planner", func(m sprintMission) bool { return m.running("planner") })
	if pl := topics.request(9); pl["role"] != "plugin:sprint/planner-cli" || pl["coder"] != "claude" || pl["model_profile"] != nil || !strings.Contains(pl["task"].(string), "runs in a coding CLI") {
		t.Fatalf("the Planner in a coding CLI = %v", pl)
	}
	if m.Sessions[0].Role != "planner" || m.Error != "" {
		t.Fatalf("the third mission = %+v", m)
	}
	topics.settle("console:t10", 0, "The flag prints the usage and exits with 0. Nothing else changes, and no other flag is in scope for this mission.\n\n```json\n"+`{"sprints":[{"title":"Help flag","description":"app --help prints the usage.","criteria":[{"id":"help","description":"app --help prints the usage","threshold":80}]}]}`+"\n```")
	m = waitSprint(t, p, "the third Generator", func(m sprintMission) bool { return m.running("generator") })
	if m.PlanSource != "planner reply" || len(m.Sprints) != 1 || len(m.Sprints[0].Criteria) != 1 {
		t.Fatalf("the plan of a Planner in a coding CLI = %+v", m)
	}
	if g := topics.request(10); g["role"] != "plugin:sprint/generator" || g["coder"] != "codex" {
		t.Fatalf("the third Generator = %v", g)
	}
	topics.settle("console:t11", 0, "Built.")
	waitSprint(t, p, "the third Evaluator", func(m sprintMission) bool { return m.running("evaluator") })
	if ev := topics.request(11); ev["role"] != "plugin:sprint/evaluator-cli" || ev["coder"] != "grok" || ev["model_profile"] != nil || ev["workspace"] != workspace || !strings.Contains(ev["task"].(string), "runs in a coding CLI") {
		t.Fatalf("the Evaluator in a coding CLI = %v", ev)
	}
	topics.settle("console:t12", 0, "Checked.\n```json\n"+`{"grades":[{"criterion_id":"help","score":90,"evidence":"app --help prints the usage"}],"overall_passed":true}`+"\n```")
	m = waitSprint(t, p, "the third mission to be done", func(m sprintMission) bool { return m.Status == "done" })
	if e := m.Sprints[0].Evaluations["1"]; !e.OverallPassed || e.Source != "reply" || e.SessionID != "console:t12" {
		t.Fatalf("the evaluation of an Evaluator in a coding CLI = %+v", e)
	}

	topics.mu.Lock()
	stopped := len(topics.stopped)
	refused := len(topics.refused)
	for _, req := range topics.created {
		role, _ := req["role"].(string)
		if coder, _ := req["coder"].(string); coder != "" && len(topics.limited[role]) > 0 {
			t.Errorf("a coding CLI was started in the tool-limited role %s", role)
		} else if coder == "" && strings.HasSuffix(role, "-cli") {
			t.Errorf("a model was started in the role %s, which has no tool list", role)
		}
	}
	topics.mu.Unlock()
	if stopped != 0 || refused != 0 || topics.count() != 12 {
		t.Fatalf("%d conversations started, %d refused, %d stopped", topics.count(), refused, stopped)
	}

	cancel()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not stop")
	}
}
