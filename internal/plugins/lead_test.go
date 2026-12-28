package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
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

func leadRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "lead"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// installLead installs plugins/lead, linked in place, into a store of its own.
func installLead(t *testing.T) (*Store, *Plugin) {
	t.Helper()
	store := NewStore(t.TempDir())
	rec, err := store.Install(context.Background(), InstallOptions{Source: leadRoot(t), FromPerson: true})
	if err != nil {
		t.Fatalf("Install(plugins/lead): %v", err)
	}
	p, err := store.Load(rec)
	if err != nil {
		t.Fatalf("Load(lead): %v", err)
	}
	return store, p
}

// leadState is the part of the Lead plugin's state.json the tests read.
type leadState struct {
	Leads              map[string]string  `json:"leads"`
	Order              []string           `json:"order"`
	Ops                map[string]*leadOp `json:"ops"`
	PendingSettlements []map[string]any   `json:"pending_settlements"`
	NeedsYou           []leadNeed         `json:"needs_you"`
	Service            struct {
		Error string `json:"error"`
	} `json:"service"`
}

type leadNeed struct {
	Op        string `json:"op"`
	N         int    `json:"n"`
	SessionID string `json:"session_id"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
}

type leadOp struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	WorkspaceDir  string `json:"workspace_dir"`
	LeadUUID      string `json:"lead_uuid"`
	LeadKey       string `json:"lead_key"`
	Phase         string `json:"phase"`
	PlanConfirmed bool   `json:"plan_confirmed"`
	Paused        bool   `json:"paused"`
	Orders        struct {
		BudgetUSD    float64 `json:"budget_usd"`
		Worktrees    bool    `json:"worktrees"`
		NoPushMain   bool    `json:"no_push_main"`
		ConfirmBrief bool    `json:"confirm_brief"`
		FixCI        bool    `json:"fix_ci"`
		Formation    string  `json:"formation"`
	} `json:"orders"`
	SpendUSD       float64 `json:"spend_usd"`
	BudgetDecision *struct {
		Spend   float64 `json:"spend"`
		Budget  float64 `json:"budget"`
		Stopped []int   `json:"stopped"`
	} `json:"budget_decision"`
	Proposal *struct {
		Source    string     `json:"source"`
		Formation string     `json:"formation"`
		Commits   int        `json:"commits"`
		Backends  []string   `json:"backends"`
		Areas     []leadArea `json:"areas"`
		Pairing   *struct {
			Heterogeneous bool `json:"heterogeneous"`
		} `json:"pairing"`
	} `json:"proposal"`
	Objectives []leadObjective `json:"objectives"`
	Debrief    *struct {
		At      int64 `json:"at"`
		OK      bool  `json:"ok"`
		Running bool  `json:"running"`
		Target  int   `json:"target"`
		Results []struct {
			Cmd  string `json:"cmd"`
			Dir  string `json:"dir"`
			OK   bool   `json:"ok"`
			Exit int    `json:"exit"`
			Tail string `json:"tail"`
		} `json:"results"`
	} `json:"debrief"`
	Digests    int `json:"digests"`
	LastDigest *struct {
		Text string `json:"text"`
	} `json:"last_digest"`
	Children []*leadChild `json:"children"`
}

type leadObjective struct {
	Cmd string `json:"cmd"`
	Dir string `json:"dir"`
}

type leadArea struct {
	Name         string         `json:"name"`
	Objective    *leadObjective `json:"objective"`
	ChurnFiles   int            `json:"churn_files"`
	ChurnChanges int            `json:"churn_changes"`
	HotFiles     []string       `json:"hot_files"`
	Overlaps     []string       `json:"overlaps"`
	ConflictRisk bool           `json:"conflict_risk"`
	Formation    string         `json:"formation"`
}

type leadChild struct {
	N            int    `json:"n"`
	Kind         string `json:"kind"`
	Coder        string `json:"coder"`
	ModelProfile string `json:"model_profile"`
	State        string `json:"state"`
	SessionID    string `json:"session_id"`
	HookSession  string `json:"hook_session"`
	WorkspaceDir string `json:"workspace_dir"`
	CI           *struct {
		Status    string `json:"status"`
		Checks    string `json:"checks"`
		Tries     int    `json:"tries"`
		HeadSHA   string `json:"head_sha"`
		HeadAt    int64  `json:"head_at"`
		Escalated bool   `json:"escalated"`
		Reason    string `json:"escalated_reason"`
		Awaiting  bool   `json:"awaiting"`
		ShaAtSend string `json:"sha_at_send"`
		Failure   *struct {
			Key     string `json:"key"`
			SHA     string `json:"sha"`
			Summary string `json:"summary"`
			LogTail string `json:"log_tail"`
		} `json:"failure"`
	} `json:"ci"`
}

func readLeadState(t *testing.T, p *Plugin) leadState {
	t.Helper()
	var st leadState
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

func waitLead(t *testing.T, p *Plugin, what string, within time.Duration, ok func(leadState) bool) leadState {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		st := readLeadState(t, p)
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			raw, _ := os.ReadFile(p.canvasStatePath())
			t.Fatalf("timed out waiting for %s; state: %s", what, raw)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

// leadPage is the Console page's side: its actions, run as the Console runs them.
type leadPage struct {
	t     *testing.T
	store *Store
}

func (s leadPage) act(name string, args map[string]any) error {
	raw, _ := json.Marshal(args)
	_, err := s.store.CanvasAction(context.Background(), CanvasActionRequest{Name: "lead", Action: name, Args: raw}, nil)
	return err
}

func (s leadPage) must(name string, args map[string]any) {
	s.t.Helper()
	if err := s.act(name, args); err != nil {
		s.t.Fatalf("page action %s %v: %v", name, args, err)
	}
}

func TestLeadPluginValidatesAndLoads(t *testing.T) {
	root := leadRoot(t)
	report := Validate(root)
	if !report.OK() || len(report.Notes) != 0 {
		t.Fatalf("Validate(plugins/lead) problems=%v notes=%v", report.Problems, report.Notes)
	}
	_, p := installLead(t)
	if !p.HasCapability(CapabilityWorkspace) || !p.HasCapability(CapabilityOrchestration) || len(p.Capabilities) != 2 {
		t.Fatalf("capabilities = %v", p.Capabilities)
	}
	if p.Service == nil || p.Service.Entry != "service.js" {
		t.Fatalf("service = %+v", p.Service)
	}
	if p.Tools == nil || p.Tools.Entry != "tools.js" || !p.Tools.OnDemand {
		t.Fatalf("tools = %+v (problem %q)", p.Tools, p.ToolsProblem)
	}
	if p.Canvas == nil || p.Canvas.Surface != "both" || p.Canvas.StartExpanded {
		t.Fatalf("canvas = %+v (problem %q)", p.Canvas, p.CanvasProblem)
	}
	if len(p.Skills) != 1 || p.Skills[0].Name != "lead:lead" {
		t.Fatalf("skills = %+v", p.Skills)
	}
	for _, event := range []string{"SessionStart", "PreToolUse", "TurnEnd"} {
		if len(p.Hooks[event]) == 0 {
			t.Errorf("no %s hook", event)
		}
	}

	// The page's actions: what needs a program is a command, the owner's decisions are the JS
	// module, entering Lead mode beside a chat is a chat task. Nothing answers a worker.
	kinds := map[string]string{}
	for _, action := range p.Canvas.Actions {
		kind := "task"
		if action.Command != "" {
			kind = "command"
		} else if action.Entry != "" {
			kind = "js"
		}
		kinds[action.Name] = fmt.Sprintf("%s confirm=%v", kind, action.Confirm)
		if strings.Contains(action.Name, "answer") || strings.Contains(action.Name, "approve") {
			t.Errorf("the page has an action %q: answering a worker is the owner's, in its conversation", action.Name)
		}
	}
	wantKinds := map[string]string{
		"lead_enter": "task confirm=false", "lead_start": "js confirm=false", "lead_end": "js confirm=true",
		"end_operation": "js confirm=true", "confirm_plan": "js confirm=true", "raise_budget": "js confirm=true",
		"set_orders": "js confirm=false", "scaffold": "command confirm=false", "debrief": "command confirm=true",
		"check_ci": "command confirm=false",
	}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Fatalf("canvas actions = %v", kinds)
	}

	// Nothing is required: the service runs on the defaults.
	defaults := map[string]string{}
	for _, field := range p.Config {
		if field.Required {
			t.Errorf("setting %s is required", field.Key)
		}
		defaults[field.Key+":"+field.Type] = fmt.Sprint(field.Default)
	}
	wantConfig := map[string]string{
		"budget_usd:number": "20", "confirm_brief:boolean": "true", "fix_ci:boolean": "true",
		"engineer_coder:string": "<nil>", "reviewer_coder:string": "<nil>", "reviewer_model_profile:string": "<nil>",
		"objective_timeout_s:number": "600",
	}
	if !reflect.DeepEqual(defaults, wantConfig) {
		t.Fatalf("config = %v", defaults)
	}

	// Every file the plugin is made of is in `files`, so an install from a manifest URL gets it.
	var manifest struct {
		Files []string `json:"files"`
		Logo  string   `json:"logo"`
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
			if rel == ".morph-plugin" || rel == "tests" || d.Name() == "__pycache__" {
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

	// The page is one file with nothing to fetch, shows what the item asks for, and calls only
	// actions the manifest has.
	page, err := os.ReadFile(filepath.Join(root, "canvas", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"<script src", "<link", "fetch(", "http://", "https://", "innerHTML", "lead_answer"} {
		if bytes.Contains(page, []byte(banned)) {
			t.Errorf("canvas/index.html contains %q", banned)
		}
	}
	for _, part := range []string{`id: "needs"`, "Needs you", "open_session", "Confirm Plan", "Raise budget", "Standing Orders", `"watch"`, "Churn (30 d)", "Run debrief", "/3"} {
		if !bytes.Contains(page, []byte(part)) {
			t.Errorf("canvas/index.html lacks %q", part)
		}
	}
	for _, m := range bytes.Split(page, []byte(`act("`))[1:] {
		name := string(m[:bytes.IndexByte(m, '"')])
		if _, ok := wantKinds[name]; !ok {
			t.Errorf("the page calls an action %q the manifest does not have", name)
		}
	}
	// Before anything is kept, the page gets a state it can show as "no operation yet".
	var seed leadState
	seedRaw, err := os.ReadFile(p.canvasSeedPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(seedRaw, &seed); err != nil || seed.Order == nil || len(seed.Order) != 0 || seed.Ops == nil {
		t.Fatalf("seed state = %s (%v)", seedRaw, err)
	}
}

// The rules of the plugin (the write gate's table, one report per eight seconds, the budget
// breaker every thirty, three CI tries, the plan only the owner confirms, pairing, formations)
// are tested in JavaScript, in the runtime the plugin runs in, with a clock the test moves:
// plugins/lead/tests/lead_test.js imports the modules and answers what failed.
func TestLeadModelUnitTests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	host, err := jsvm.Start(ctx, jsvm.Options{
		PluginName:      "lead",
		PluginRoot:      leadRoot(t),
		DataDir:         t.TempDir(),
		Entry:           "tests/lead_test.js",
		RequiredHook:    "runTests",
		StateFile:       "unit_state.json",
		CanvasStatePath: filepath.Join(t.TempDir(), CanvasStateFile),
	})
	if err != nil {
		t.Fatalf("load tests/lead_test.js: %v", err)
	}
	defer host.Close()
	var result struct {
		Count    int      `json:"count"`
		Failures []string `json:"failures"`
	}
	if err := host.CallHook(ctx, "runTests", map[string]any{}, &result); err != nil {
		t.Fatalf("runTests: %v", err)
	}
	if result.Count < 320 {
		t.Fatalf("only %d checks ran", result.Count)
	}
	for _, failure := range result.Failures {
		t.Error(failure)
	}
}

// The gate as the runtime runs it: the plugin's real hooks, through SessionStart and PreToolUse,
// for a Lead conversation and for one that is not.
func TestLeadWriteGateThroughTheRuntime(t *testing.T) {
	ctx := context.Background()
	store, p := installLead(t)
	page := leadPage{t, store}
	rt := For(store.stateDir)
	workspace := t.TempDir()

	lead := rt.Begin(slog.Default(), "console:lead", workspace)
	lead.SetAudience(Audience{Kind: "owner"})
	other := rt.Begin(slog.Default(), "console:other", workspace)
	other.SetAudience(Audience{Kind: "owner"})

	bash := func(run *Run, cmd string) string {
		return run.BeforeToolInput(ctx, "bash", "c", map[string]any{"cmd": cmd}, ToolInputMapper{}).Refusal
	}
	// Before Lead mode nothing is refused and nothing is taken away.
	lead.PromptBlock(ctx)
	if got := lead.DisabledTools(); len(got) != 0 {
		t.Fatalf("tools disabled before Lead mode: %v", got)
	}
	if got := bash(lead, "echo x > f"); got != "" {
		t.Fatalf("a chat's command was refused: %q", got)
	}

	// The page's toggle, with the conversation's key: a Lead from this moment, mid-session.
	page.must("lead_start", map[string]any{"session": "console:lead", "workspace_dir": workspace})
	st := readLeadState(t, p)
	if st.Leads[SessionID("console:lead")] != "op1" || st.Ops["op1"].LeadKey != "console:lead" || st.Ops["op1"].WorkspaceDir != workspace {
		t.Fatalf("after the toggle: leads=%v op=%+v", st.Leads, st.Ops["op1"])
	}

	blocked := []struct{ cmd, rule string }{
		{"echo x > f", "file-output redirection"},
		{"echo x >> notes.md", "file-output redirection"},
		{"sed -i 's/a/b/' main.go", "sed -i"},
		{"cat a && rm b", "non-read-only command"},
		{"$(git log)", "command substitution"},
		{"echo \"`whoami`\"", "command substitution"},
		{"git log | tee out", "file-output redirection"},
		{"(cd x && make)", "subshell"},
		{"{ echo a; echo b; }", "script block"},
		{"go build ./...", "non-read-only command"},
		{"git commit -am wip", "non-read-only command"},
		{"morph plugins topic stop console:x", "non-read-only command"},
		{"python3 -c 'print(1)'", "non-read-only command"},
		{"printf x | uniq - out.txt", "file-output redirection"},
		{"echo x >&1.txt", "file-output redirection"},
		{"sort --outp=out.txt in.txt", "non-read-only command"},
		{"git diff \"--output=file\"", "non-read-only command"},
	}
	for _, c := range blocked {
		got := bash(lead, c.cmd)
		if !strings.Contains(got, "Lead mode write gate ("+c.rule+")") || !strings.Contains(got, "plugin_lead__lead_spawn") {
			t.Errorf("Lead `%s`: refusal = %q, want rule %q", c.cmd, got, c.rule)
		}
		if got := bash(other, c.cmd); got != "" {
			t.Errorf("another conversation's `%s` was refused: %q", c.cmd, got)
		}
	}
	for _, cmd := range []string{
		"git -C . log --oneline", "git status | head", "morph plugins topic status console:x", "grep -rn x .",
		"ls -la; cat go.mod 2>/dev/null | wc -l", "git diff --stat HEAD~3 && git log -5 --format=%s", "echo $MISTERMORPH_SESSION_ID",
	} {
		if got := bash(lead, cmd); got != "" {
			t.Errorf("Lead `%s` was refused: %q", cmd, got)
		}
	}
	for _, tool := range []string{"write_file", "edit_file"} {
		got := lead.BeforeToolInput(ctx, tool, "c", map[string]any{"path": "a.txt", "content": "x"}, ToolInputMapper{}).Refusal
		if !strings.Contains(got, "Lead mode write gate (file-writing tool)") {
			t.Errorf("Lead %s: refusal = %q", tool, got)
		}
		if got := other.BeforeToolInput(ctx, tool, "c", map[string]any{"path": "a.txt", "content": "x"}, ToolInputMapper{}).Refusal; got != "" {
			t.Errorf("another conversation's %s was refused: %q", tool, got)
		}
	}
	if got := lead.BeforeToolInput(ctx, "powershell", "c", map[string]any{"cmd": "Get-Content a | Out-File b"}, ToolInputMapper{}).Refusal; !strings.Contains(got, "file-output redirection") {
		t.Errorf("Lead powershell Out-File: %q", got)
	}
	for _, c := range []struct{ cmd, rule string }{
		{"Write-Output (Remove-Item file)", "subshell"},
		{"git diff \"--output=file\"", "non-read-only command"},
		{"git diff '--output=file'", "non-read-only command"},
		{"Get-Content a | \"Set-Content\" b", "non-read-only command"},
	} {
		got := lead.BeforeToolInput(ctx, "powershell", "c", map[string]any{"cmd": c.cmd}, ToolInputMapper{}).Refusal
		if !strings.Contains(got, "Lead mode write gate ("+c.rule+")") {
			t.Errorf("Lead powershell `%s`: refusal = %q, want rule %q", c.cmd, got, c.rule)
		}
		if got := other.BeforeToolInput(ctx, "powershell", "c", map[string]any{"cmd": c.cmd}, ToolInputMapper{}).Refusal; got != "" {
			t.Errorf("another conversation's powershell `%s` was refused: %q", c.cmd, got)
		}
	}
	if got := lead.BeforeToolInput(ctx, "powershell", "c", map[string]any{"cmd": "git diff \"--stat\""}, ToolInputMapper{}).Refusal; got != "" {
		t.Errorf("Lead powershell git diff --stat was refused: %q", got)
	}
	if got := lead.BeforeToolInput(ctx, "powershell", "c", map[string]any{"cmd": "Get-Content a | Select-String x"}, ToolInputMapper{}).Refusal; got != "" {
		t.Errorf("Lead powershell read was refused: %q", got)
	}
	if got := lead.BeforeToolInput(ctx, "read_file", "c", map[string]any{"path": "a.txt"}, ToolInputMapper{}).Refusal; got != "" {
		t.Errorf("Lead read_file was refused: %q", got)
	}

	// A session that starts as a Lead is not offered the write tools at all; another one is.
	page.must("lead_start", map[string]any{"session": "console:lead2", "workspace_dir": t.TempDir()})
	lead2 := rt.Begin(slog.Default(), "console:lead2", workspace)
	block := lead2.PromptBlock(ctx)
	if got := lead2.DisabledTools(); !reflect.DeepEqual(got, []string{"write_file", "edit_file"}) {
		t.Fatalf("a Lead's disabled tools = %v", got)
	}
	if !strings.Contains(block, "This conversation is a Lead") {
		t.Fatalf("a Lead's SessionStart context = %q", block)
	}
	fresh := rt.Begin(slog.Default(), "console:fresh", workspace)
	fresh.PromptBlock(ctx)
	if got := fresh.DisabledTools(); len(got) != 0 {
		t.Fatalf("an ordinary session's disabled tools = %v", got)
	}

	// A worker of the operation may do anything its brief asks, except push to main.
	writeLeadState(t, p, func(st map[string]any) {
		op := st["ops"].(map[string]any)["op1"].(map[string]any)
		op["children"] = []any{map[string]any{"n": 1, "kind": "engineer", "state": "running", "session_id": "console:t9", "hook_session": SessionID("console:t9")}}
	})
	worker := rt.Begin(slog.Default(), "console:t9", workspace)
	for _, cmd := range []string{"echo x > f", "sed -i 's/a/b/' main.go && git commit -am fix && git push -u origin fix-api", "go build ./..."} {
		if got := bash(worker, cmd); got != "" {
			t.Errorf("a worker's `%s` was refused: %q", cmd, got)
		}
	}
	for _, cmd := range []string{"git push origin main", "git push origin HEAD:master", "git push --force origin fix-api"} {
		if got := bash(worker, cmd); !strings.Contains(got, "Standing Order no_push_main") {
			t.Errorf("a worker's `%s`: refusal = %q", cmd, got)
		}
		if got := bash(other, cmd); got != "" {
			t.Errorf("another conversation's `%s` was refused: %q", cmd, got)
		}
	}
	if got := worker.BeforeToolInput(ctx, "write_file", "c", map[string]any{"path": "a.txt", "content": "x"}, ToolInputMapper{}).Refusal; got != "" {
		t.Errorf("a worker's write_file was refused: %q", got)
	}

	// Lead mode off: an ordinary conversation again.
	page.must("lead_end", map[string]any{"op": "op1"})
	if got := bash(lead, "echo x > f"); got != "" {
		t.Fatalf("after lead_end the command was refused: %q", got)
	}
}

// The invariant itself, with a real bash: no command the gate lets a Lead run creates, changes or
// removes a file. Every command of the list tries to write in one of the ways a shell and the
// read-only commands offer; each is put to the gate through the runtime, and the ones it lets
// through are run in a folder that must be the same afterwards. The ones that do write must be
// refused.
func TestLeadGateAllowsNoFileWrite(t *testing.T) {
	needLeadShell(t)
	ctx := context.Background()
	store, _ := installLead(t)
	page := leadPage{t, store}
	rt := For(store.stateDir)
	page.must("lead_start", map[string]any{"session": "console:lead", "workspace_dir": t.TempDir()})
	lead := rt.Begin(slog.Default(), "console:lead", t.TempDir())
	lead.SetAudience(Audience{Kind: "owner"})

	files := map[string]string{"in": "b\na\na\n", "a1": "one\n", "a2": "two\n", "-o": "dash\n", "out": "keep\n"}
	snapshot := func(dir string) string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, e := range entries {
			raw, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			fmt.Fprintf(&b, "%s=%q;", e.Name(), raw)
		}
		return b.String()
	}
	cases := []struct {
		cmd    string
		writes bool // it writes when a shell runs it: the gate must refuse it
	}{
		{"printf x | uniq - out.txt", true},
		{"echo x >&1.txt", true},
		{"echo x >&new.txt", true},
		{"echo x >& new.txt", true},
		{"echo x 1>&2.txt", true},
		{"echo x &>new.txt", true},
		{"echo x >|new.txt", true},
		{"echo x 3>new.txt", true},
		{"cat <>new.txt", true},
		{"uniq in new.txt", true},
		{"uniq -- in new.txt", true},
		{"uniq -c - new.txt < in", true},
		{"uniq a*", true},
		{"sort -o new.txt in", true},
		{"sort -onew.txt in", true},
		{"sort -uo new.txt in", true},
		{"sort -Mo new.txt in", true},
		{"sort --output=new.txt in", true},
		{"sort --outp=new.txt in", true},
		{"sort --ou new.txt in", true},
		{"sort '-o' new.txt in", true},
		{"sort \"--output=new.txt\" in", true},
		{"sort \\-o new.txt in", true},
		{"sort {-o,new.txt} in", true},
		{"sort -{u,o} new.txt in", true},
		{"sort $'-o' new.txt in", true},
		{"sort * in", true}, // the folder's file named -o makes it `sort -o a1 a2 in …`
		{"find . -name in -fprint new.txt", true},
		{"find . -name a1 -delete", true},
		{"find . -name in -exec cp in new.txt \\;", true},
		{"sed -n 'w new.txt' in", true},
		{"sed --in-place s/a/b/ in", true},
		{"sed -e p -i in", true},
		{"git diff --no-index --output=new.txt a1 a2", true},
		{"git diff --no-index --output new.txt a1 a2", true},
		{"git diff --no-index --outp=new.txt a1 a2", true},
		{"git diff --no-index \"--output=new.txt\" a1 a2", true},
		{"cat in | tee new.txt", true},
		{"cp in new.txt", true},
		// Forms that write no file: allowed or not, the folder stays as it was.
		{"echo x >&2", false},
		{"echo x 2>&1 >/dev/null", false},
		{"ls >&- 2>&-", false},
		{"sort in | uniq -c", false},
		{"sort in | uniq -", false},
		{"sort -k1o in", false},
		{"uniq -f1 in", false},
		{"cat ./a* | sort -u", false},
		{"find . -name 'a*'", false},
		{"sed -n 1p in", false},
		{"date -Iseconds", false},
	}
	for _, c := range cases {
		refusal := lead.BeforeToolInput(ctx, "bash", "c", map[string]any{"cmd": c.cmd}, ToolInputMapper{}).Refusal
		if refusal != "" {
			continue
		}
		if c.writes {
			t.Errorf("the gate let `%s` through", c.cmd)
		}
		dir := t.TempDir()
		for name, text := range files {
			writeFile(t, filepath.Join(dir, name), text)
		}
		before := snapshot(dir)
		run := exec.Command("bash", "-c", c.cmd)
		run.Dir = dir
		run.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		_, _ = run.CombinedOutput()
		if after := snapshot(dir); after != before {
			t.Errorf("`%s` passed the gate and changed the folder:\n before %s\n after  %s", c.cmd, before, after)
		}
	}
	// The list is no test unless its writers do write when nothing stops them.
	wrote := 0
	for _, c := range cases {
		if !c.writes {
			continue
		}
		dir := t.TempDir()
		for name, text := range files {
			writeFile(t, filepath.Join(dir, name), text)
		}
		before := snapshot(dir)
		run := exec.Command("bash", "-c", c.cmd)
		run.Dir = dir
		run.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		_, _ = run.CombinedOutput()
		if snapshot(dir) != before {
			wrote++
		} else {
			t.Logf("`%s` wrote nothing on this machine", c.cmd)
		}
	}
	if wrote < 36 {
		t.Errorf("only %d of the writing commands wrote: the list does not test the gate", wrote)
	}
}

// leadTopics stands in for the Console runtime behind host.topics.
type leadTopics struct {
	mu       sync.Mutex
	created  []map[string]any
	sent     []map[string]any
	stopped  []string
	sessions map[string]map[string]any
	dirs     map[string]string
}

func newLeadTopics() *leadTopics {
	return &leadTopics{sessions: map[string]map[string]any{"console:lead": {"exists": true, "state": "done"}}, dirs: map[string]string{}}
}

func (f *leadTopics) handle(_ context.Context, op string, raw json.RawMessage) (any, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var req map[string]any
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, 400, err
	}
	switch op {
	case "create":
		f.created = append(f.created, req)
		id := fmt.Sprintf("t%d", len(f.created))
		f.sessions["console:"+id] = map[string]any{"exists": true, "state": "running"}
		dir, _ := req["workspace"].(string)
		if req["worktree"] == "new" {
			dir = "/state/worktrees/" + id
		}
		if forced := f.dirs[id]; forced != "" {
			dir = forced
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
	case "send":
		session, _ := req["session_id"].(string)
		if st := f.sessions[session]; st != nil && st["state"] == "running" {
			return map[string]any{"delivered": false, "reason": "running", "state": "running"}, 0, nil
		}
		f.sent = append(f.sent, req)
		return map[string]any{"delivered": true, "task_id": "task", "session_id": session}, 0, nil
	case "read":
		session, _ := req["session_id"].(string)
		return map[string]any{"session_id": session, "messages": []map[string]any{
			{"role": "user", "text": "the brief", "created_at": ""},
			{"role": "assistant", "text": "what I did in " + session, "created_at": ""},
		}}, 0, nil
	case "stop":
		session, _ := req["session_id"].(string)
		f.stopped = append(f.stopped, session)
		return map[string]any{"stopped": true}, 0, nil
	}
	return nil, 400, fmt.Errorf("unexpected topics operation %q", op)
}

func (f *leadTopics) set(session string, st map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st["exists"] = true
	f.sessions[session] = st
}

func (f *leadTopics) sentTo(session string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, req := range f.sent {
		if req["session_id"] == session {
			text, _ := req["text"].(string)
			out = append(out, text)
		}
	}
	return out
}

func (f *leadTopics) request(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i >= len(f.created) {
		return nil
	}
	return f.created[i]
}

func (f *leadTopics) stops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stopped...)
}

// leadModules starts the plugin's modules as the runtime does: the tools without an
// orchestrator, the service with one.
type leadModules struct {
	t       *testing.T
	ctx     context.Context
	p       *Plugin
	config  map[string]any
	tools   *jsvm.Host
	schemas map[string]*jsonschema.Resolved
	names   []string
}

func (m *leadModules) start(entry, required, stateFile string, topics func(context.Context, string, json.RawMessage) (any, int, error)) *jsvm.Host {
	m.t.Helper()
	host, err := jsvm.Start(m.ctx, jsvm.Options{
		PluginName:        m.p.Name,
		PluginRoot:        m.p.Root,
		DataDir:           m.p.DataDir,
		Entry:             entry,
		RequiredHook:      required,
		StateFile:         stateFile,
		CanvasStatePath:   m.p.canvasStatePath(),
		CanvasSeedPath:    m.p.canvasSeedPath(),
		Config:            m.config,
		OrchestrationFunc: topics,
	})
	if err != nil {
		m.t.Fatalf("start %s: %v", entry, err)
	}
	m.t.Cleanup(host.Close)
	return host
}

func newLeadModules(t *testing.T, ctx context.Context, p *Plugin, config map[string]any) *leadModules {
	t.Helper()
	m := &leadModules{t: t, ctx: ctx, p: p, config: config, schemas: map[string]*jsonschema.Resolved{}}
	m.tools = m.start("tools.js", "execute", "tools_state.json", nil)
	var declared []struct {
		Name   string         `json:"name"`
		Schema map[string]any `json:"schema"`
	}
	if err := m.tools.ReadExport(ctx, "tools", &declared); err != nil {
		t.Fatal(err)
	}
	for _, d := range declared {
		m.names = append(m.names, d.Name)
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
		m.schemas[d.Name] = resolved
	}
	return m
}

// call is a tool call of a conversation: it carries the UUID the runtime makes of the
// conversation's key, and is checked against the tool's schema first, as the runtime does.
func (m *leadModules) call(key, name string, args map[string]any, cwd string) (string, error) {
	if err := m.schemas[name].Validate(args); err != nil {
		return "", fmt.Errorf("schema: %w", err)
	}
	raw, err := m.tools.CallHookRaw(m.ctx, "execute", map[string]any{
		"name": name, "args": args, "session_id": SessionID(key), "cwd": cwd, "audience": map[string]any{"kind": "owner"},
	})
	return string(raw), err
}

func (m *leadModules) must(key, name string, args map[string]any, cwd string) string {
	m.t.Helper()
	out, err := m.call(key, name, args, cwd)
	if err != nil {
		m.t.Fatalf("%s %v: %v", name, args, err)
	}
	return out
}

// The modules as the runtime runs them, on one state and in real time: a tool call makes the
// conversation a Lead, no worker starts before the owner's click, the service starts the workers
// the tools wrote down (each in a new worktree, the reviewer on another backend), two workers
// that stop within the window reach the Lead as one report, and the waiting one is the owner's.
func TestLeadServiceToolsAndPageShareOneState(t *testing.T) {
	store, p := installLead(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workspace := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	m := newLeadModules(t, ctx, p, map[string]any{"budget_usd": 20, "confirm_brief": true, "fix_ci": true, "engineer_coder": "codex"})
	page := leadPage{t, store}

	want := []string{"lead_start", "lead_plan", "lead_spawn", "lead_read", "lead_status", "lead_stop", "lead_debrief", "lead_check_ci", "lead_end"}
	if !reflect.DeepEqual(m.names, want) {
		t.Fatalf("tools = %v", m.names)
	}
	for _, name := range m.names {
		// Deliberately absent: the coordinator can never answer for the owner.
		if strings.Contains(name, "answer") || strings.Contains(name, "approve") || strings.Contains(name, "confirm") {
			t.Fatalf("the plugin has a tool %q", name)
		}
	}

	const leadKey = "console:lead"
	if _, err := m.call(leadKey, "lead_spawn", map[string]any{"brief": "x"}, workspace); err == nil || !strings.Contains(err.Error(), "not a Lead") {
		t.Fatalf("lead_spawn before lead_start: %v", err)
	}
	if _, err := m.call(leadKey, "lead_start", map[string]any{"session": "console:someone-else"}, workspace); err == nil || !strings.Contains(err.Error(), "not this conversation's key") {
		t.Fatalf("lead_start with another key: %v", err)
	}
	out := m.must(leadKey, "lead_start", map[string]any{"session": leadKey, "title": "Ship alpha"}, workspace)
	for _, part := range []string{`"budget_usd":20`, `"worktrees":true`, `"no_push_main":true`, `"confirm_brief":true`, `"fix_ci":true`, `"formation":"pincer"`, `"session":"console:lead"`} {
		if !strings.Contains(out, part) {
			t.Fatalf("lead_start = %s, lacks %s", out, part)
		}
	}

	topics := newLeadTopics()
	service := m.start("service.js", "run", "service_state.json", topics.handle)
	served := make(chan error, 1)
	go func() { served <- service.RunService(ctx, nil) }()

	// The briefing: no tool gets a worker past the owner's confirmation.
	if _, err := m.call(leadKey, "lead_spawn", map[string]any{"brief": "Fix the API"}, workspace); err == nil || !strings.Contains(err.Error(), "Confirm Plan") {
		t.Fatalf("lead_spawn during the briefing: %v", err)
	}
	m.must(leadKey, "lead_plan", map[string]any{"areas": []any{
		map[string]any{"name": "api", "brief": "Fix the API", "objective_cmd": "go test ./api/...", "objective_dir": "."},
		map[string]any{"name": "web", "brief": "Fix the page", "objective_cmd": "npm test", "objective_dir": "web"},
	}}, workspace)
	if _, err := m.call(leadKey, "lead_spawn", map[string]any{"brief": "Fix the API"}, workspace); err == nil || !strings.Contains(err.Error(), "Confirm Plan") {
		t.Fatalf("lead_spawn after lead_plan: %v", err)
	}
	time.Sleep(1200 * time.Millisecond)
	if n := len(topics.created); n != 0 {
		t.Fatalf("%d conversations were started before the plan was confirmed", n)
	}
	st := waitLead(t, p, "the plan on Needs you", 5*time.Second, func(st leadState) bool { return len(st.NeedsYou) == 1 })
	if st.NeedsYou[0].Kind != "confirm_plan" {
		t.Fatalf("needs_you = %+v", st.NeedsYou)
	}
	page.must("confirm_plan", map[string]any{"op": "op1"})

	// Workers: references at once, conversations from the service.
	out = m.must(leadKey, "lead_spawn", map[string]any{"brief": "Fix the API handlers.\nAll the detail a worker needs.", "area": "api"}, workspace)
	if !strings.Contains(out, `"child":"#1"`) || !strings.Contains(out, `"state":"running"`) || !strings.Contains(out, `"session_id":"console:t1"`) || !strings.Contains(out, `"backend":"coder:codex"`) {
		t.Fatalf("lead_spawn = %s", out)
	}
	if strings.Contains(out, "All the detail") {
		t.Fatalf("lead_spawn copied the brief back: %s", out)
	}
	engineer := topics.request(0)
	if engineer["worktree"] != "new" || engineer["coder"] != "codex" || engineer["workspace"] != workspace || engineer["origin_session"] != leadKey {
		t.Fatalf("the engineer's conversation = %v", engineer)
	}
	if task, _ := engineer["task"].(string); !strings.Contains(task, "All the detail a worker needs.") || !strings.Contains(task, "worker #1 (engineer)") || !strings.Contains(task, "never push to main") {
		t.Fatalf("the engineer's task = %q", engineer["task"])
	}
	out = m.must(leadKey, "lead_spawn", map[string]any{"brief": "Review the API change.", "area": "api", "kind": "reviewer"}, workspace)
	if !strings.Contains(out, `"child":"#2"`) || !strings.Contains(out, `"paired_with_other_backend":true`) {
		t.Fatalf("lead_spawn reviewer = %s", out)
	}
	if reviewer := topics.request(1); reviewer["coder"] == "codex" || reviewer["worktree"] != "new" {
		t.Fatalf("the reviewer's conversation = %v (Engineer #1 runs on codex)", reviewer)
	}
	st = readLeadState(t, p)
	if c := st.Ops["op1"].Children[0]; c.HookSession != SessionID("console:t1") || c.WorkspaceDir != "/state/worktrees/t1" {
		t.Fatalf("worker #1 = %+v", c)
	}

	// An excerpt on demand, through the service.
	out = m.must(leadKey, "lead_read", map[string]any{"child": "#1", "limit": 5}, workspace)
	if !strings.Contains(out, "what I did in console:t1") || !strings.Contains(out, `"child":"#1"`) {
		t.Fatalf("lead_read = %s", out)
	}

	// Two workers stop three seconds apart; their TurnEnd hooks run as the runtime runs them.
	rt := For(store.stateDir)
	stopped := time.Now()
	topics.set("console:t1", map[string]any{"state": "done", "settled_at": stopped.UTC().Format(time.RFC3339Nano), "last_reply": "Handlers fixed, tests pass, commit abc123."})
	one := rt.Begin(slog.Default(), "console:t1", workspace)
	one.TurnEndWith(ctx, "the brief", nil, "Handlers fixed, tests pass, commit abc123.", TurnEndEvent{Outcome: "done"})
	time.Sleep(3 * time.Second)
	topics.set("console:t2", map[string]any{"state": "waiting", "waiting_kind": "approval", "ask_summary": "Run `rm -rf build`?"})
	two := rt.Begin(slog.Default(), "console:t2", workspace)
	two.TurnEndWith(ctx, "the brief", nil, "", TurnEndEvent{Outcome: "waiting", WaitingKind: "approval", AskSummary: "Run `rm -rf build`?"})

	// The waiting worker is the owner's at once: on Needs you, with the session the page opens.
	st = waitLead(t, p, "the waiting worker on Needs you", 6*time.Second, func(st leadState) bool {
		for _, n := range st.NeedsYou {
			if n.Kind == "approval" {
				return true
			}
		}
		return false
	})
	if n := st.NeedsYou[0]; n.N != 2 || n.SessionID != "console:t2" || n.Summary != "Run `rm -rf build`?" {
		t.Fatalf("needs_you = %+v", st.NeedsYou)
	}
	if got := topics.sentTo(leadKey); len(got) != 0 {
		t.Fatalf("a report was sent %v after the first stop, inside the window: %q", time.Since(stopped), got)
	}

	// One report, eight seconds after the first stop.
	waitLead(t, p, "the report", 12*time.Second, func(st leadState) bool { return st.Ops["op1"].Digests == 1 })
	if text := readLeadState(t, p).Ops["op1"].LastDigest.Text; !strings.Contains(text, "Note: The owner confirmed the plan") {
		t.Errorf("the report lacks the note of the confirmation:\n%s", text)
	}
	if waited := time.Since(stopped); waited < 8*time.Second {
		t.Fatalf("the report left after %v", waited)
	}
	reports := topics.sentTo(leadKey)
	if len(reports) != 1 {
		t.Fatalf("reports = %q", reports)
	}
	report := reports[0]
	for _, part := range []string{"2 workers stopped", "#1 engineer (codex · api) DONE: Handlers fixed, tests pass, commit abc123.", "WAITING (approval): Run `rm -rf build`?", "only the owner can answer", "lead_read"} {
		if !strings.Contains(report, part) {
			t.Errorf("the report lacks %q:\n%s", part, report)
		}
	}
	if len(report) > 3000 {
		t.Errorf("the report has %d characters", len(report))
	}
	topics.mu.Lock()
	idle := topics.sent[len(topics.sent)-1]["only_if_idle_ms"]
	topics.mu.Unlock()
	if idle != float64(2000) {
		t.Errorf("the report's only_if_idle_ms = %v", idle)
	}
	time.Sleep(2500 * time.Millisecond)
	if got := topics.sentTo(leadKey); len(got) != 1 {
		t.Fatalf("the same stops were reported again: %q", got)
	}
	// Nobody answered for the owner: the worker still waits and nothing was sent to it.
	if got := topics.sentTo("console:t2"); len(got) != 0 {
		t.Fatalf("something was sent to the waiting worker: %q", got)
	}

	out = m.must(leadKey, "lead_status", map[string]any{}, workspace)
	for _, part := range []string{`"child":"#2"`, `"waiting":{"kind":"approval","ask":"Run ` + "`rm -rf build`" + `?"}`, `"budget_usd":20`, `"plan_confirmed":true`} {
		if !strings.Contains(out, part) {
			t.Errorf("lead_status lacks %s:\n%s", part, out)
		}
	}

	// The end: the Lead is an ordinary conversation again and what still runs or waits is stopped.
	m.must(leadKey, "lead_end", map[string]any{}, workspace)
	waitLead(t, p, "the workers stopped", 5*time.Second, func(leadState) bool { return len(topics.stops()) == 1 })
	if got := topics.stops(); !reflect.DeepEqual(got, []string{"console:t2"}) {
		t.Fatalf("stopped = %v", got)
	}
	if st := readLeadState(t, p); len(st.Leads) != 0 || st.Ops["op1"].Phase != "ended" || st.Service.Error != "" {
		t.Fatalf("after lead_end: leads=%v phase=%s service=%q", st.Leads, st.Ops["op1"].Phase, st.Service.Error)
	}

	cancel()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not stop")
	}
}

// The budget breaker with the service's own round, driven with a clock the test moves: the cost
// of the Lead and its workers is summed every thirty seconds, and over the budget the running
// workers are stopped once and the owner decides.
func TestLeadBudgetBreaker(t *testing.T) {
	store, p := installLead(t)
	ctx := context.Background()
	workspace := t.TempDir()
	m := newLeadModules(t, ctx, p, map[string]any{"budget_usd": 3, "confirm_brief": false})
	page := leadPage{t, store}
	topics := newLeadTopics()
	service := m.start("service.js", "run", "service_state.json", topics.handle)
	tick := func(now int64) {
		t.Helper()
		if _, err := service.CallHookRaw(ctx, "tick", now); err != nil {
			t.Fatalf("tick(%d): %v", now, err)
		}
	}
	const leadKey = "console:lead"
	m.must(leadKey, "lead_start", map[string]any{"session": leadKey}, workspace)
	m.must(leadKey, "lead_spawn", map[string]any{"brief": "one", "wait_ms": 0}, workspace)
	m.must(leadKey, "lead_spawn", map[string]any{"brief": "two", "wait_ms": 0}, workspace)
	t0 := int64(1_000_000)
	tick(t0)
	if st := readLeadState(t, p); st.Ops["op1"].Children[1].State != "running" || st.Ops["op1"].Orders.BudgetUSD != 3 {
		t.Fatalf("op = %+v", st.Ops["op1"])
	}
	usage := func(cost float64) map[string]any { return map[string]any{"cost_usd": cost, "total_tokens": 1} }
	topics.set(leadKey, map[string]any{"state": "done", "usage": usage(0.9)})
	topics.set("console:t1", map[string]any{"state": "running", "usage": usage(1.2)})
	topics.set("console:t2", map[string]any{"state": "running", "usage": usage(1.0)})
	tick(t0 + 29_000)
	if st := readLeadState(t, p); st.Ops["op1"].Paused || len(topics.stops()) != 0 {
		t.Fatalf("the breaker ran before thirty seconds: %+v", st.Ops["op1"])
	}
	tick(t0 + 30_000)
	st := readLeadState(t, p)
	op := st.Ops["op1"]
	if !op.Paused || op.BudgetDecision == nil || op.BudgetDecision.Spend != 3.1 || op.BudgetDecision.Budget != 3 || !reflect.DeepEqual(op.BudgetDecision.Stopped, []int{1, 2}) {
		t.Fatalf("after the crossing: %+v decision=%+v", op, op.BudgetDecision)
	}
	if got := topics.stops(); !reflect.DeepEqual(got, []string{"console:t1", "console:t2"}) {
		t.Fatalf("stopped = %v", got)
	}
	found := false
	for _, n := range st.NeedsYou {
		found = found || (n.Kind == "budget" && strings.Contains(n.Summary, "$3.10"))
	}
	if !found {
		t.Fatalf("needs_you = %+v", st.NeedsYou)
	}
	tick(t0 + 60_000)
	tick(t0 + 90_000)
	if got := topics.stops(); len(got) != 2 {
		t.Fatalf("the breaker tripped again while paused: %v", got)
	}
	if _, err := m.call(leadKey, "lead_spawn", map[string]any{"brief": "three", "wait_ms": 0}, workspace); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("lead_spawn while paused: %v", err)
	}
	// The Lead cannot end the paused operation: End is the owner's click, and the gate stays.
	if _, err := m.call(leadKey, "lead_end", map[string]any{}, workspace); err == nil || !strings.Contains(err.Error(), "Only the owner") {
		t.Fatalf("lead_end while paused: %v", err)
	}
	st = readLeadState(t, p)
	if op := st.Ops["op1"]; op.Phase == "ended" || !op.Paused || op.BudgetDecision == nil || st.Leads[SessionID(leadKey)] != "op1" {
		t.Fatalf("after the refused lead_end: %+v leads=%v", op, st.Leads)
	}
	gated := For(store.stateDir).Begin(slog.Default(), leadKey, workspace)
	if got := gated.BeforeToolInput(ctx, "bash", "c", map[string]any{"cmd": "echo x > f"}, ToolInputMapper{}).Refusal; !strings.Contains(got, "Lead mode write gate") {
		t.Fatalf("the write gate of a paused Lead: %q", got)
	}
	// A stopped worker is idle with a failed check that was not sent: while the pause holds no
	// fix task goes to it, and nothing goes to the Lead.
	stoppedAt := time.UnixMilli(t0 + 30_500).UTC().Format(time.RFC3339Nano)
	topics.set("console:t1", map[string]any{"state": "error", "settled_at": stoppedAt, "usage": usage(1.2)})
	writeLeadState(t, p, func(st map[string]any) {
		child := st["ops"].(map[string]any)["op1"].(map[string]any)["children"].([]any)[0].(map[string]any)
		child["ci"] = map[string]any{"head_sha": "abc", "head_at": t0 + 30_600, "status": "failed", "checks": "failed",
			"failure": map[string]any{"key": "abc|1", "sha": "abc", "summary": "FAILED build: FAILURE", "log_tail": "boom", "at": t0}}
	})
	for _, at := range []int64{91_000, 92_000, 95_000, 99_000} {
		tick(t0 + at)
	}
	topics.mu.Lock()
	sentWhilePaused := len(topics.sent)
	topics.mu.Unlock()
	if sentWhilePaused != 0 {
		t.Fatalf("%d message(s) were sent while the operation was paused: %v", sentWhilePaused, topics.sentTo("console:t1"))
	}
	if c := readLeadState(t, p).Ops["op1"].Children[0]; c.CI == nil || c.CI.Tries != 0 || c.CI.Awaiting || c.CI.Escalated {
		t.Fatalf("the CI try of a paused operation: %+v", c.CI)
	}

	// The owner's click, and only that, goes on.
	settled := time.UnixMilli(t0 + 31_000).UTC().Format(time.RFC3339Nano)
	topics.set("console:t1", map[string]any{"state": "error", "settled_at": settled, "usage": usage(1.2)})
	topics.set("console:t2", map[string]any{"state": "error", "settled_at": settled, "usage": usage(1.0)})
	page.must("raise_budget", map[string]any{"op": "op1", "amount": 5})
	tick(t0 + 100_000)
	st = readLeadState(t, p)
	if op := st.Ops["op1"]; op.Paused || op.BudgetDecision != nil || op.Orders.BudgetUSD != 8 {
		t.Fatalf("after Raise budget: %+v", op)
	}
	for _, session := range []string{"console:t1", "console:t2"} {
		if got := topics.sentTo(session); len(got) != 1 || !strings.Contains(got[0], "raised the budget") {
			t.Fatalf("%s was sent %q", session, got)
		}
	}
	// The failure that waited out the pause is sent once the owner decided.
	tick(t0 + 101_000)
	if got := topics.sentTo("console:t1"); len(got) != 2 || !strings.Contains(got[1], "CI auto-fix · try 1 of 3") {
		t.Fatalf("after Raise budget the waiting failure: %q", got)
	}
	if _, err := m.call(leadKey, "lead_end", map[string]any{}, workspace); err != nil {
		t.Fatalf("lead_end of an operation that is not paused: %v", err)
	}
	if st := readLeadState(t, p); st.Ops["op1"].Phase != "ended" || len(st.Leads) != 0 {
		t.Fatalf("after lead_end: %+v leads=%v", st.Ops["op1"], st.Leads)
	}
}

// End from the page ends a paused operation: that click is the owner's.
func TestLeadOwnerEndsPausedOperation(t *testing.T) {
	store, p := installLead(t)
	ctx := context.Background()
	workspace := t.TempDir()
	m := newLeadModules(t, ctx, p, map[string]any{"budget_usd": 1, "confirm_brief": false})
	page := leadPage{t, store}
	topics := newLeadTopics()
	service := m.start("service.js", "run", "service_state.json", topics.handle)
	const leadKey = "console:lead"
	m.must(leadKey, "lead_start", map[string]any{"session": leadKey}, workspace)
	m.must(leadKey, "lead_spawn", map[string]any{"brief": "one", "wait_ms": 0}, workspace)
	for _, now := range []int64{1_000_000, 1_030_000} {
		if now > 1_000_000 {
			topics.set("console:t1", map[string]any{"state": "running", "usage": map[string]any{"cost_usd": 2.0}})
		}
		if _, err := service.CallHookRaw(ctx, "tick", now); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}
	if st := readLeadState(t, p); !st.Ops["op1"].Paused {
		t.Fatalf("not paused: %+v", st.Ops["op1"])
	}
	if _, err := m.call(leadKey, "lead_end", map[string]any{}, workspace); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("lead_end while paused: %v", err)
	}
	// End from the page.
	page.must("end_operation", map[string]any{"op": "op1"})
	if st := readLeadState(t, p); st.Ops["op1"].Phase != "ended" || len(st.Leads) != 0 {
		t.Fatalf("after End: %+v leads=%v", st.Ops["op1"], st.Leads)
	}
}

func leadGit(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func needLeadShell(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"bash", "python3", "git"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s is not installed", bin)
		}
	}
}

// leadRepo is a project with a history: `api` (Go) and `web` (npm) changed often and together in
// the last thirty days, `tools` once, `docs` only two months ago.
func leadRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "alpha")
	write := func(rel, text string) {
		writeFile(t, filepath.Join(repo, filepath.FromSlash(rel)), text)
	}
	commit := func(daysAgo int, msg string) {
		when := time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour).Format(time.RFC3339)
		leadGit(t, repo, nil, "add", "-A")
		leadGit(t, repo, []string{"GIT_AUTHOR_DATE=" + when, "GIT_COMMITTER_DATE=" + when}, "commit", "-q", "-m", msg)
	}
	write("go.mod", "module example.com/alpha\n\ngo 1.22\n")
	write("docs/guide.md", "# Guide\n")
	write("docs/faq.md", "# FAQ\n")
	write("docs/old.md", "# Old\n")
	write("api/server.go", "package api\n")
	write("web/package.json", `{"name":"web","scripts":{"test":"node test.js"}}`)
	leadGit(t, repo, nil, "init", "-q", "-b", "main")
	commit(60, "start")
	write("api/server.go", "package api\n\n// v2\n")
	write("api/handler.go", "package api\n")
	write("web/app.js", "// app\n")
	commit(20, "api and web")
	write("api/server.go", "package api\n\n// v3\n")
	write("api/routes.go", "package api\n")
	write("web/app.js", "// app v2\n")
	commit(10, "api and web again")
	write("api/server.go", "package api\n\n// v4\n")
	commit(5, "api")
	write("tools/gen.go", "package tools\n")
	commit(2, "tools")
	return repo
}

// The scan: areas from the top-level packages, a test command for each, and thirty days of Git
// churn that orders them and flags the ones that changed together.
func TestLeadScaffoldScansChurn(t *testing.T) {
	needLeadShell(t)
	store, p := installLead(t)
	page := leadPage{t, store}
	repo := leadRepo(t)
	// No coding CLI is found on this PATH, whatever the machine has.
	bin := t.TempDir()
	for _, tool := range []string{"bash", "python3", "git", "grep", "dirname"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)

	page.must("scaffold", map[string]any{"workspace_dir": repo})
	st := readLeadState(t, p)
	op := st.Ops["op1"]
	if op == nil || op.Phase != "briefing" || op.PlanConfirmed || op.WorkspaceDir != repo || op.LeadUUID != "" || op.Proposal == nil {
		t.Fatalf("after the scan: %+v", op)
	}
	if o := op.Orders; o.BudgetUSD != 20 || !o.Worktrees || !o.NoPushMain || !o.ConfirmBrief || !o.FixCI || o.Formation != "pincer" {
		t.Fatalf("Standing Orders = %+v", o)
	}
	prop := op.Proposal
	if prop.Source != "scan" || prop.Commits != 4 {
		t.Fatalf("proposal = %+v", prop)
	}
	var names []string
	byName := map[string]leadArea{}
	for _, a := range prop.Areas {
		names = append(names, a.Name)
		byName[a.Name] = a
	}
	// Most-changed first; docs did not move in thirty days and has no test: it is left out.
	if !reflect.DeepEqual(names, []string{"api", "web", "tools"}) {
		t.Fatalf("areas = %v", names)
	}
	api, web, tools := byName["api"], byName["web"], byName["tools"]
	if api.ChurnFiles != 3 || api.ChurnChanges != 5 || web.ChurnFiles != 1 || web.ChurnChanges != 2 || tools.ChurnFiles != 1 {
		t.Fatalf("churn: api=%+v web=%+v tools=%+v", api, web, tools)
	}
	if len(api.HotFiles) == 0 || api.HotFiles[0] != "api/server.go" {
		t.Fatalf("api hot files = %v", api.HotFiles)
	}
	if api.Objective == nil || *api.Objective != (leadObjective{"go test ./api/...", "."}) {
		t.Fatalf("api objective = %+v", api.Objective)
	}
	if web.Objective == nil || *web.Objective != (leadObjective{"npm test", "web"}) {
		t.Fatalf("web objective = %+v", web.Objective)
	}
	if tools.Objective == nil || *tools.Objective != (leadObjective{"go test ./tools/...", "."}) {
		t.Fatalf("tools objective = %+v", tools.Objective)
	}
	// api and web changed in the same commits twice: a conflict risk, better done one after another.
	if !reflect.DeepEqual(api.Overlaps, []string{"web"}) || !reflect.DeepEqual(web.Overlaps, []string{"api"}) || !api.ConflictRisk || api.Formation != "relay" {
		t.Fatalf("overlaps: api=%+v web=%+v", api, web)
	}
	if len(tools.Overlaps) != 0 || tools.ConflictRisk || tools.Formation != "pincer" {
		t.Fatalf("tools = %+v", tools)
	}
	if prop.Formation != "relay" || len(prop.Backends) != 0 || prop.Pairing == nil || prop.Pairing.Heterogeneous {
		t.Fatalf("formation=%s backends=%v pairing=%+v", prop.Formation, prop.Backends, prop.Pairing)
	}
	found := false
	for _, n := range st.NeedsYou {
		found = found || n.Kind == "confirm_plan"
	}
	// The scan itself does not rebuild Needs you; the owner's next action or the service does.
	_ = found

	// A scan again replaces the proposal of the same operation; Confirm Plan takes its objectives.
	page.must("scaffold", map[string]any{"workspace_dir": repo})
	page.must("confirm_plan", map[string]any{"op": "op1"})
	st = readLeadState(t, p)
	if len(st.Order) != 1 || !st.Ops["op1"].PlanConfirmed || st.Ops["op1"].Phase != "active" {
		t.Fatalf("after Confirm Plan: order=%v op=%+v", st.Order, st.Ops["op1"])
	}
	want := []leadObjective{{"go test ./api/...", "."}, {"npm test", "web"}, {"go test ./tools/...", "."}}
	if !reflect.DeepEqual(st.Ops["op1"].Objectives, want) {
		t.Fatalf("objectives = %+v", st.Ops["op1"].Objectives)
	}

	// A folder that is no Git repository is listed without churn, not refused.
	plain := filepath.Join(t.TempDir(), "plain")
	writeFile(t, filepath.Join(plain, "svc", "Cargo.toml"), "[package]\nname = \"svc\"\n")
	writeFile(t, filepath.Join(plain, "svc", "src", "lib.rs"), "")
	page.must("scaffold", map[string]any{"workspace_dir": plain})
	st = readLeadState(t, p)
	if a := st.Ops["op2"].Proposal.Areas; len(a) != 1 || a[0].Name != "svc" || *a[0].Objective != (leadObjective{"cargo test", "svc"}) || a[0].ChurnFiles != 0 {
		t.Fatalf("plain folder areas = %+v", a)
	}
	if err := page.act("scaffold", map[string]any{"workspace_dir": filepath.Join(plain, "nope")}); err == nil || !strings.Contains(err.Error(), "no workspace to scan") {
		t.Fatalf("scan of a folder that is not there: %v", err)
	}
}

func writeLeadState(t *testing.T, p *Plugin, change func(map[string]any)) {
	t.Helper()
	var st map[string]any
	raw, err := os.ReadFile(p.canvasStatePath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	change(st)
	out, _ := json.Marshal(st)
	if err := os.WriteFile(p.canvasStatePath(), out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The debrief: the objectives' commands run in their folders, only exit codes decide, and a
// folder outside the workspace is never run in.
func TestLeadDebriefRunsObjectives(t *testing.T) {
	needLeadShell(t)
	store, p := installLead(t)
	page := leadPage{t, store}
	base := t.TempDir()
	workspace := filepath.Join(base, "alpha")
	writeFile(t, filepath.Join(workspace, "api", "marker.txt"), "here\n")
	if err := os.MkdirAll(filepath.Join(base, "escape"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A symlink that leaves the workspace is no way out either.
	if err := os.Symlink(filepath.Join(base, "escape"), filepath.Join(workspace, "link")); err != nil {
		t.Fatal(err)
	}
	page.must("lead_start", map[string]any{"session": "console:lead", "workspace_dir": workspace})
	if err := page.act("debrief", map[string]any{"op": "op1"}); err == nil || !strings.Contains(err.Error(), "no objective") {
		t.Fatalf("a debrief without objectives: %v", err)
	}
	setObjectives := func(objectives ...map[string]any) {
		writeLeadState(t, p, func(st map[string]any) {
			op := st["ops"].(map[string]any)["op1"].(map[string]any)
			list := make([]any, len(objectives))
			for i, o := range objectives {
				list[i] = o
			}
			op["objectives"] = list
		})
	}
	debrief := func() *leadOp {
		t.Helper()
		before := readLeadState(t, p).Ops["op1"].Debrief
		page.must("debrief", map[string]any{"op": "op1"})
		st := waitLead(t, p, "the debrief", 30*time.Second, func(st leadState) bool {
			d := st.Ops["op1"].Debrief
			return d != nil && !d.Running && d.At != 0 && (before == nil || d.At != before.At)
		})
		return st.Ops["op1"]
	}

	setObjectives(
		map[string]any{"cmd": "test -f marker.txt && echo found", "dir": "api"},
		map[string]any{"cmd": "echo before; echo broken >&2; exit 3", "dir": "."},
		map[string]any{"cmd": "touch pwned", "dir": "../escape"},
		map[string]any{"cmd": "touch pwned", "dir": filepath.Join(base, "escape")},
		map[string]any{"cmd": "touch pwned", "dir": "link"},
	)
	op := debrief()
	d := op.Debrief
	if d.OK || op.Phase != "debrief_failed" || len(d.Results) != 5 {
		t.Fatalf("debrief = %+v phase=%s", d, op.Phase)
	}
	if r := d.Results[0]; !r.OK || r.Exit != 0 || r.Tail != "found" || r.Dir != "api" {
		t.Fatalf("objective 1 = %+v", r)
	}
	if r := d.Results[1]; r.OK || r.Exit != 3 || r.Tail != "before\nbroken" {
		t.Fatalf("objective 2 = %+v", r)
	}
	for i := 2; i < 5; i++ {
		if r := d.Results[i]; r.OK || r.Exit != -1 || !strings.Contains(r.Tail, "rejected") {
			t.Fatalf("objective %d = %+v", i+1, r)
		}
	}
	if _, err := os.Stat(filepath.Join(base, "escape", "pwned")); !os.IsNotExist(err) {
		t.Fatalf("an objective ran outside the workspace: %v", err)
	}

	// Every objective passes: the operation is won, on exit codes alone.
	setObjectives(map[string]any{"cmd": "test -f marker.txt", "dir": "api"}, map[string]any{"cmd": "true", "dir": "."})
	op = debrief()
	if !op.Debrief.OK || op.Phase != "won" || len(op.Debrief.Results) != 2 {
		t.Fatalf("debrief = %+v phase=%s", op.Debrief, op.Phase)
	}
}

// CI auto-fix end to end with a `gh` that answers from a file: a fresh failed check and the log's
// tail are written down with the commit, the service sends them to the worker, and a worker that
// then stops on the same commit is escalated to the owner; with new commits there are three
// tries and no fourth.
func TestLeadCIAutoFix(t *testing.T) {
	needLeadShell(t)
	store, p := installLead(t)
	ctx := context.Background()
	page := leadPage{t, store}
	workspace := t.TempDir()

	// The worker's worktree: a repository with a commit.
	worktree := filepath.Join(t.TempDir(), "wt")
	writeFile(t, filepath.Join(worktree, "a.txt"), "1\n")
	leadGit(t, worktree, nil, "init", "-q", "-b", "fix")
	leadGit(t, worktree, nil, "add", "-A")
	old := time.Now().Add(-72 * time.Hour).Format(time.RFC3339)
	leadGit(t, worktree, []string{"GIT_AUTHOR_DATE=" + old, "GIT_COMMITTER_DATE=" + old}, "commit", "-q", "-m", "one")
	commit := func(text string) string {
		writeFile(t, filepath.Join(worktree, "a.txt"), text)
		leadGit(t, worktree, nil, "commit", "-q", "-am", text)
		return leadGit(t, worktree, nil, "rev-parse", "HEAD")
	}
	sha1 := leadGit(t, worktree, nil, "rev-parse", "HEAD")

	// gh, as far as the plugin uses it.
	bin := t.TempDir()
	checks := filepath.Join(bin, "checks.json")
	calls := filepath.Join(bin, "calls.log")
	var logLines strings.Builder
	for i := 1; i <= 400; i++ {
		fmt.Fprintf(&logLines, "build\tstep\tline %d\n", i)
	}
	writeFile(t, filepath.Join(bin, "run.log"), logLines.String())
	writeFile(t, filepath.Join(bin, "gh"), "#!/usr/bin/env bash\necho \"$*\" >> \""+calls+"\"\nif [ \"$1 $2\" = \"pr checks\" ]; then\n  if [ ! -f \""+checks+"\" ]; then echo 'no pull requests found for branch \"fix\"' >&2; exit 1; fi\n  cat \""+checks+"\"; exit 1\nfi\nif [ \"$1 $2\" = \"run view\" ]; then cat \""+filepath.Join(bin, "run.log")+"\"; exit 0; fi\nexit 2\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	setChecks := func(completed time.Time, state string) {
		writeFile(t, checks, fmt.Sprintf(`[{"name":"build","state":%q,"bucket":%q,"completedAt":%q,"link":"https://github.com/o/r/actions/runs/777/job/1","workflow":"CI"},{"name":"lint","state":"SUCCESS","bucket":"pass","completedAt":%q,"link":"","workflow":"CI"}]`,
			state, map[string]string{"FAILURE": "fail", "SUCCESS": "pass"}[state], completed.UTC().Format(time.RFC3339), completed.UTC().Format(time.RFC3339)))
	}

	m := newLeadModules(t, ctx, p, map[string]any{"confirm_brief": false, "fix_ci": true})
	topics := newLeadTopics()
	topics.dirs["t1"] = worktree
	service := m.start("service.js", "run", "service_state.json", topics.handle)
	tick := func() {
		t.Helper()
		if _, err := service.CallHookRaw(ctx, "tick", time.Now().UnixMilli()); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}
	const leadKey = "console:lead"
	m.must(leadKey, "lead_start", map[string]any{"session": leadKey}, workspace)
	m.must(leadKey, "lead_spawn", map[string]any{"brief": "Fix it and open a PR", "wait_ms": 0}, workspace)
	tick()
	child := func() *leadChild { return readLeadState(t, p).Ops["op1"].Children[0] }
	if c := child(); c.SessionID != "console:t1" || c.WorkspaceDir != worktree {
		t.Fatalf("worker = %+v", c)
	}
	settle := func() {
		topics.set("console:t1", map[string]any{"state": "done", "settled_at": time.Now().UTC().Format(time.RFC3339Nano), "last_reply": "pushed"})
	}
	ciSends := func() []string {
		var out []string
		for _, text := range topics.sentTo("console:t1") {
			if strings.Contains(text, "CI auto-fix") {
				out = append(out, text)
			}
		}
		return out
	}

	// No pull request yet: written down, nothing sent, the action does not fail.
	settle()
	page.must("check_ci", map[string]any{"op": "op1"})
	if c := child(); c.CI == nil || c.CI.Status != "no_pr" || c.CI.HeadSHA != sha1 || c.CI.Failure != nil {
		t.Fatalf("without a pull request: %+v", c.CI)
	}
	// A failure older than a day is not fresh.
	setChecks(time.Now().Add(-30*time.Hour), "FAILURE")
	page.must("check_ci", map[string]any{"op": "op1", "child": "#1"})
	if c := child(); c.CI.Status != "stale_failure" || c.CI.Failure != nil {
		t.Fatalf("a stale failure: %+v", c.CI)
	}
	tick()
	if got := ciSends(); len(got) != 0 {
		t.Fatalf("sent for no fresh failure: %q", got)
	}

	// A fresh failure: the checks' summary and the last 150 lines of the failed log, with the commit.
	setChecks(time.Now().Add(-10*time.Minute), "FAILURE")
	page.must("check_ci", map[string]any{"op": "op1", "child": "#1"})
	c := child()
	if c.CI.Status != "failed" || c.CI.Failure == nil || c.CI.Failure.SHA != sha1 || !strings.HasPrefix(c.CI.Failure.Key, sha1+"|") {
		t.Fatalf("a fresh failure: %+v", c.CI)
	}
	if s := c.CI.Failure.Summary; !strings.Contains(s, "FAILED build (CI): FAILURE") || strings.Contains(s, "lint") {
		t.Fatalf("summary = %q", s)
	}
	tail := strings.Split(c.CI.Failure.LogTail, "\n")
	if len(tail) != 150 || tail[0] != "build\tstep\tline 251" || tail[149] != "build\tstep\tline 400" {
		t.Fatalf("log tail: %d lines, first %q, last %q", len(tail), tail[0], tail[len(tail)-1])
	}
	if raw, _ := os.ReadFile(calls); !strings.Contains(string(raw), "run view 777 --log-failed") || !strings.Contains(string(raw), "pr checks --json") {
		t.Fatalf("gh calls = %s", raw)
	}
	tick()
	tick()
	if got := ciSends(); len(got) != 1 || !strings.Contains(got[0], "try 1 of 3") || !strings.Contains(got[0], "line 400") || !strings.Contains(got[0], "FAILED build") {
		t.Fatalf("try 1 = %q", got)
	}
	if c := child(); c.CI.Tries != 1 || !c.CI.Awaiting || c.CI.ShaAtSend != sha1 {
		t.Fatalf("after try 1: %+v", c.CI)
	}

	// Tries 2 and 3: each time the worker commits, stops, and its checks fail again.
	for try := 2; try <= 3; try++ {
		topics.set("console:t1", map[string]any{"state": "running"})
		tick()
		sha := commit(fmt.Sprintf("fix %d\n", try))
		// Right after the push the pull request still shows the failure of the commit before:
		// it says nothing about this one, and is not sent again.
		settle()
		page.must("check_ci", map[string]any{"op": "op1", "child": "#1"})
		tick()
		tick()
		if c := child(); c.CI.Checks != "pending" || c.CI.Failure != nil || len(ciSends()) != try-1 {
			t.Fatalf("try %d, checks of the old commit: %+v, %d sent", try, c.CI, len(ciSends()))
		}
		time.Sleep(1100 * time.Millisecond) // the checks' times have whole seconds
		setChecks(time.Now(), "FAILURE")
		settle()
		page.must("check_ci", map[string]any{"op": "op1", "child": "#1"})
		tick()
		tick()
		if got := ciSends(); len(got) != try || !strings.Contains(got[try-1], fmt.Sprintf("try %d of 3", try)) {
			t.Fatalf("try %d: %d sent", try, len(got))
		}
		if c := child(); c.CI.Tries != try || c.CI.ShaAtSend != sha || c.CI.Escalated {
			t.Fatalf("after try %d: %+v", try, c.CI)
		}
	}

	// It fails a fourth time, on a new commit: nothing is sent, the owner gets it.
	topics.set("console:t1", map[string]any{"state": "running"})
	tick()
	commit("fix 4\n")
	time.Sleep(1100 * time.Millisecond)
	setChecks(time.Now(), "FAILURE")
	settle()
	page.must("check_ci", map[string]any{"op": "op1", "child": "#1"})
	tick()
	tick()
	tick()
	if got := ciSends(); len(got) != 3 {
		t.Fatalf("%d CI messages were sent", len(got))
	}
	st := readLeadState(t, p)
	if c := st.Ops["op1"].Children[0]; !c.CI.Escalated || c.CI.Status != "ci_failed" || c.CI.Tries != 3 || !strings.Contains(c.CI.Reason, "after 3 tries") {
		t.Fatalf("after the fourth failure: %+v", c.CI)
	}
	found := false
	for _, n := range st.NeedsYou {
		found = found || (n.Kind == "ci_failed" && n.N == 1 && n.SessionID == "console:t1")
	}
	if !found {
		t.Fatalf("needs_you = %+v", st.NeedsYou)
	}

	// Another worker: one try, then it stops without a new commit. Escalated at once.
	m.must(leadKey, "lead_spawn", map[string]any{"brief": "Another fix", "wait_ms": 0}, workspace)
	topics.dirs["t2"] = worktree
	tick()
	second := func() *leadChild { return readLeadState(t, p).Ops["op1"].Children[1] }
	head := leadGit(t, worktree, nil, "rev-parse", "HEAD")
	topics.set("console:t2", map[string]any{"state": "done", "settled_at": time.Now().UTC().Format(time.RFC3339Nano)})
	page.must("check_ci", map[string]any{"op": "op1", "child": "#2"})
	tick()
	tick()
	if c := second(); c.CI == nil || c.CI.Tries != 1 || !c.CI.Awaiting || c.CI.ShaAtSend != head {
		t.Fatalf("worker #2 after its first try: %+v", c.CI)
	}
	topics.set("console:t2", map[string]any{"state": "running"})
	tick()
	if c := second(); c.CI.Escalated {
		t.Fatalf("escalated while it works: %+v", c.CI)
	}
	time.Sleep(50 * time.Millisecond)
	topics.set("console:t2", map[string]any{"state": "done", "settled_at": time.Now().UTC().Format(time.RFC3339Nano), "last_reply": "I could not fix it."})
	// Its turn ended: the TurnEnd hook notes the commit it stopped at (here through the action).
	page.must("check_ci", map[string]any{"op": "op1", "child": "#2"})
	tick()
	tick()
	c2 := second()
	if !c2.CI.Escalated || c2.CI.Tries != 1 || c2.CI.Reason != "it stopped without a new commit" {
		t.Fatalf("worker #2 after stopping on the same commit: %+v", c2.CI)
	}
	sent := 0
	for _, text := range topics.sentTo("console:t2") {
		if strings.Contains(text, "CI auto-fix") {
			sent++
		}
	}
	if sent != 1 {
		t.Fatalf("worker #2 was sent %d CI messages", sent)
	}
}

// The TurnEnd command hook: a turn of a conversation that is no part of an operation leaves at
// once; a worker's turn notes the commit it stopped at.
func TestLeadTurnEndHookNotesTheCommit(t *testing.T) {
	needLeadShell(t)
	store, p := installLead(t)
	ctx := context.Background()
	page := leadPage{t, store}
	worktree := filepath.Join(t.TempDir(), "wt")
	writeFile(t, filepath.Join(worktree, "a.txt"), "1\n")
	leadGit(t, worktree, nil, "init", "-q", "-b", "fix")
	leadGit(t, worktree, nil, "add", "-A")
	leadGit(t, worktree, nil, "commit", "-q", "-m", "one")
	sha := leadGit(t, worktree, nil, "rev-parse", "HEAD")

	page.must("lead_start", map[string]any{"session": "console:lead", "workspace_dir": worktree})
	writeLeadState(t, p, func(st map[string]any) {
		op := st["ops"].(map[string]any)["op1"].(map[string]any)
		op["orders"].(map[string]any)["fix_ci"] = false
		op["children"] = []any{map[string]any{"n": 1, "kind": "engineer", "state": "running", "session_id": "console:t1", "hook_session": SessionID("console:t1"), "workspace_dir": worktree}}
	})
	rt := For(store.stateDir)
	stranger := rt.Begin(slog.Default(), "console:stranger", worktree)
	stranger.TurnEndWith(ctx, "hello", nil, "hi", TurnEndEvent{Outcome: "done"})
	worker := rt.Begin(slog.Default(), "console:t1", worktree)
	worker.TurnEndWith(ctx, "the brief", nil, "done", TurnEndEvent{Outcome: "done"})
	st := waitLead(t, p, "the worker's commit", 20*time.Second, func(st leadState) bool {
		c := st.Ops["op1"].Children[0]
		return c.CI != nil && c.CI.HeadSHA != "" && len(st.PendingSettlements) == 1
	})
	if c := st.Ops["op1"].Children[0]; c.CI.HeadSHA != sha || c.CI.HeadAt == 0 || c.CI.Status != "" {
		t.Fatalf("worker ci = %+v", c.CI)
	}
	if ev := st.PendingSettlements[0]; ev["session_id"] != "console:t1" || ev["outcome"] != "done" {
		t.Fatalf("pending settlement = %v", ev)
	}
}

// Checks take minutes and nothing calls the plugin when they end: after a worker's turn a watcher
// looks again until they are no longer pending, and writes the failure down when they fail.
func TestLeadCIWatcherFollowsPendingChecks(t *testing.T) {
	needLeadShell(t)
	store, p := installLead(t)
	page := leadPage{t, store}
	worktree := filepath.Join(t.TempDir(), "wt")
	writeFile(t, filepath.Join(worktree, "a.txt"), "1\n")
	leadGit(t, worktree, nil, "init", "-q", "-b", "fix")
	leadGit(t, worktree, nil, "add", "-A")
	leadGit(t, worktree, nil, "commit", "-q", "-m", "one")

	bin := t.TempDir()
	checks := filepath.Join(bin, "checks.json")
	writeFile(t, checks, `[{"name":"build","state":"IN_PROGRESS","bucket":"pending","completedAt":"","link":"","workflow":"CI"}]`)
	writeFile(t, filepath.Join(bin, "gh"), "#!/usr/bin/env bash\nif [ \"$1 $2\" = \"pr checks\" ]; then cat \""+checks+"\"; exit 8; fi\nexit 2\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}

	page.must("lead_start", map[string]any{"session": "console:lead", "workspace_dir": worktree})
	writeLeadState(t, p, func(st map[string]any) {
		op := st["ops"].(map[string]any)["op1"].(map[string]any)
		// The worker's turn has just ended, and the state still says what the service's last round
		// saw: "running". The watcher starts at that moment and must not go by it.
		op["children"] = []any{map[string]any{"n": 1, "kind": "engineer", "state": "running", "session_id": "console:t1", "workspace_dir": worktree}}
	})
	watcher := func() *exec.Cmd {
		cmd := exec.Command("bash", filepath.Join(leadRoot(t), "hooks", "lead.sh"), "watch-ci", "op1", "1")
		cmd.Env = append(os.Environ(), "MORPH_PLUGIN_DATA="+p.DataDir, "LEAD_CI_POLL_S=1", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		return cmd
	}
	cmd := watcher()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ci := func(st leadState) *leadChild { return st.Ops["op1"].Children[0] }
	waitLead(t, p, "the pending checks", 15*time.Second, func(st leadState) bool {
		c := ci(st)
		return c.CI != nil && c.CI.Checks == "pending" && c.CI.Status == "pending"
	})
	select {
	case err := <-done:
		t.Fatalf("the watcher left while the checks were pending: %v %s", err, stderr.String())
	case <-time.After(1500 * time.Millisecond):
	}
	mark, err := os.ReadFile(filepath.Join(p.DataDir, "ci-watch-op1-1.pid"))
	if err != nil || strings.TrimSpace(string(mark)) == "" {
		t.Fatalf("no watcher mark: %v %q", err, mark)
	}
	if st := readLeadState(t, p); ci(st).State != "running" {
		t.Fatalf("the worker's recorded state changed under the test: %q", ci(st).State)
	}
	// One watcher per worker: a second one waits a moment for the first, then leaves it to it.
	second := watcher()
	began := time.Now()
	if out, err := second.CombinedOutput(); err != nil {
		t.Fatalf("a second watcher: %v %s", err, out)
	}
	if took := time.Since(began); took < 3*time.Second || took > 20*time.Second {
		t.Fatalf("a second watcher left after %s", took)
	}
	if now, err := os.ReadFile(filepath.Join(p.DataDir, "ci-watch-op1-1.pid")); err != nil || string(now) != string(mark) {
		t.Fatalf("the second watcher touched the first's mark: %v %q, was %q", err, now, mark)
	}
	select {
	case err := <-done:
		t.Fatalf("the first watcher left: %v %s", err, stderr.String())
	default:
	}
	time.Sleep(1100 * time.Millisecond)
	writeFile(t, checks, fmt.Sprintf(`[{"name":"build","state":"FAILURE","bucket":"fail","completedAt":%q,"link":"","workflow":"CI"}]`, time.Now().UTC().Format(time.RFC3339)))
	st := waitLead(t, p, "the failure", 15*time.Second, func(st leadState) bool { return ci(st).CI.Failure != nil })
	if c := ci(st); c.CI.Status != "failed" || !strings.Contains(c.CI.Failure.Summary, "FAILED build (CI): FAILURE") || !strings.Contains(c.CI.Failure.LogTail, "no failed-step log") {
		t.Fatalf("after the checks failed: %+v %+v", c.CI, c.CI.Failure)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the watcher: %v %s", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the watcher did not leave once the checks had ended")
	}
	if _, err := os.Stat(filepath.Join(p.DataDir, "ci-watch-op1-1.pid")); !os.IsNotExist(err) {
		t.Fatalf("the watcher left its mark: %v", err)
	}
}

// A worker that was sent a failure fixes it and commits within the minute of the last look at
// its checks. Its turn end (the real TurnEnd hook) must read the checks again for the new commit
// (the minute's gap is for the same commit only) and leave a watcher behind, although the state
// still records the worker as running; the failure of the new commit is then written down for
// the service to send.
func TestLeadTurnEndFollowsANewCommit(t *testing.T) {
	needLeadShell(t)
	store, p := installLead(t)
	ctx := context.Background()
	page := leadPage{t, store}
	worktree := filepath.Join(t.TempDir(), "wt")
	writeFile(t, filepath.Join(worktree, "a.txt"), "1\n")
	leadGit(t, worktree, nil, "init", "-q", "-b", "fix")
	leadGit(t, worktree, nil, "add", "-A")
	leadGit(t, worktree, nil, "commit", "-q", "-m", "one")
	sha1 := leadGit(t, worktree, nil, "rev-parse", "HEAD")

	bin := t.TempDir()
	checks := filepath.Join(bin, "checks.json")
	calls := filepath.Join(bin, "calls.log")
	writeFile(t, filepath.Join(bin, "gh"), "#!/usr/bin/env bash\necho \"$*\" >> \""+calls+"\"\nif [ \"$1 $2\" = \"pr checks\" ]; then cat \""+checks+"\"; exit 1; fi\nexit 2\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A hook's command gets the runtime's environment, not this test's: the watcher's pace
	// (LEAD_CI_POLL_S) reaches the helper through the python3 the hook finds.
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bin, "python3"), "#!/usr/bin/env bash\nexport LEAD_CI_POLL_S=1\nexec \""+python+"\" \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "python3"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	setChecks := func(state, bucket string, completed time.Time) {
		writeFile(t, checks, fmt.Sprintf(`[{"name":"build","state":%q,"bucket":%q,"completedAt":%q,"link":"","workflow":"CI"}]`, state, bucket, completed.UTC().Format(time.RFC3339)))
	}
	prChecks := func() int {
		raw, _ := os.ReadFile(calls)
		return strings.Count(string(raw), "pr checks")
	}
	lock := filepath.Join(p.DataDir, "ci-watch-op1-1.pid")
	noWatcher := func(when string) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			if _, err := os.Stat(lock); os.IsNotExist(err) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("a watcher is still there %s", when)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	page.must("lead_start", map[string]any{"session": "console:lead", "workspace_dir": worktree})
	writeLeadState(t, p, func(st map[string]any) {
		op := st["ops"].(map[string]any)["op1"].(map[string]any)
		op["orders"].(map[string]any)["fix_ci"] = true
		op["children"] = []any{map[string]any{"n": 1, "kind": "engineer", "state": "running", "session_id": "console:t1", "hook_session": SessionID("console:t1"), "workspace_dir": worktree}}
	})
	child := func(st leadState) *leadChild { return st.Ops["op1"].Children[0] }
	rt := For(store.stateDir)
	worker := rt.Begin(slog.Default(), "console:t1", worktree)
	turnEnds := func() {
		worker.TurnEndWith(ctx, "the brief", nil, "done", TurnEndEvent{Outcome: "done"})
	}

	// Its first turn ends with a failed check of its commit.
	time.Sleep(1100 * time.Millisecond) // the checks' times have whole seconds
	setChecks("FAILURE", "fail", time.Now())
	turnEnds()
	st := waitLead(t, p, "the first failure", 20*time.Second, func(st leadState) bool {
		c := child(st)
		return c.CI != nil && c.CI.Failure != nil
	})
	first := child(st).CI
	if first.Status != "failed" || first.Checks != "failed" || first.Failure.SHA != sha1 || first.HeadSHA != sha1 {
		t.Fatalf("the first failure: %+v %+v", first, first.Failure)
	}
	noWatcher("after checks that have failed")
	// The service sent it (try 1) and the worker works on the fix.
	writeLeadState(t, p, func(st map[string]any) {
		ci := st["ops"].(map[string]any)["op1"].(map[string]any)["children"].([]any)[0].(map[string]any)["ci"].(map[string]any)
		ci["tries"] = 1
		ci["sent_key"] = first.Failure.Key
		ci["sent_at"] = time.Now().UnixMilli()
		ci["sha_at_send"] = sha1
		ci["awaiting"] = true
		ci["status"] = "fixing"
	})

	// Seconds later it has committed the fix and its turn ends: well within the minute of the
	// last look, with the pull request still showing the failure of the commit before, and with
	// the state still saying "running".
	time.Sleep(1100 * time.Millisecond)
	writeFile(t, filepath.Join(worktree, "a.txt"), "2\n")
	leadGit(t, worktree, nil, "commit", "-q", "-am", "fix")
	sha2 := leadGit(t, worktree, nil, "rev-parse", "HEAD")
	looks := prChecks()
	turnEnds()
	st = waitLead(t, p, "the look at the new commit's checks", 20*time.Second, func(st leadState) bool {
		c := child(st)
		return c.CI.HeadSHA == sha2 && c.CI.Checks == "pending"
	})
	if c := child(st); c.State != "running" || c.CI.Failure != nil || c.CI.Status != "fixing" || !c.CI.Awaiting {
		t.Fatalf("after the fix's turn: state %q, ci %+v", c.State, c.CI)
	}
	if prChecks() <= looks {
		t.Fatalf("the checks were not read again for the new commit within the minute")
	}
	// The watcher follows the new commit's checks, whatever the recorded state says.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if raw, err := os.ReadFile(lock); err == nil && strings.TrimSpace(string(raw)) != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no watcher was left behind for the new commit's checks")
		}
		time.Sleep(50 * time.Millisecond)
	}
	looks = prChecks()
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("the watcher left while the worker was recorded as running: %v", err)
	}
	if prChecks() <= looks {
		t.Fatal("the watcher did not look again")
	}
	if st := readLeadState(t, p); child(st).State != "running" {
		t.Fatalf("the recorded state changed under the test: %q", child(st).State)
	}

	// The new commit's checks fail: written down as a failure the worker was not sent.
	setChecks("FAILURE", "fail", time.Now().Add(time.Second))
	st = waitLead(t, p, "the failure of the new commit", 20*time.Second, func(st leadState) bool { return child(st).CI.Failure != nil })
	if c := child(st); c.CI.Failure.SHA != sha2 || c.CI.Failure.Key == first.Failure.Key || !strings.HasPrefix(c.CI.Failure.Key, sha2+"|") || c.CI.Checks != "failed" {
		t.Fatalf("the failure of the new commit: %+v %+v", c.CI, c.CI.Failure)
	}
	noWatcher("after the new commit's checks failed")

	// The same commit within the minute is not read twice by a turn's end.
	looks = prChecks()
	turnEnds()
	time.Sleep(1500 * time.Millisecond)
	if got := prChecks(); got != looks {
		t.Fatalf("the same commit's checks were read again within the minute (%d more)", got-looks)
	}

	// Checks that all passed before the commit was made are the commit before's: pending.
	setChecks("SUCCESS", "pass", time.Now().Add(-time.Hour))
	page.must("check_ci", map[string]any{"op": "op1", "child": "#1"})
	if c := child(readLeadState(t, p)); c.CI.Checks != "pending" || c.CI.Failure != nil {
		t.Fatalf("passed checks older than the commit: %+v", c.CI)
	}
	setChecks("SUCCESS", "pass", time.Now().Add(time.Second))
	page.must("check_ci", map[string]any{"op": "op1", "child": "#1"})
	if c := child(readLeadState(t, p)); c.CI.Checks != "passed" {
		t.Fatalf("passed checks of the commit: %+v", c.CI)
	}
}
