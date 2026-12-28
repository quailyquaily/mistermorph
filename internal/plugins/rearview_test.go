package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// rearviewRow is the public line of a Rearview entry: time to the minute, id, chain, mark.
var rearviewRow = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\dZ  rv_[0-9a-f]{8}  [a-z_]+[?!]?(>[a-z_]+[?!]?)*  [✓?!]$`)

// rearviewWaypoints is the closed vocabulary: no other word may appear in a chain.
var rearviewWaypoints = strings.Fields("turn agent coder provider reference bash powershell read edit write glob grep task skill websearch webfetch url_fetch codemode image todo contacts job mcp plugin_tool tool")

type rearviewState struct {
	Rows     []string `json:"rows"`
	Sx       []int    `json:"sx"`
	Sessions []string `json:"sessions"`
	Total    int      `json:"total"`
	Cap      int      `json:"cap"`
	Seq      int      `json:"seq"`
	ByMark   struct {
		OK          int `json:"ok"`
		Unconfirmed int `json:"unconfirmed"`
		Failed      int `json:"failed"`
	} `json:"by_mark"`
	View *struct {
		Mark     string `json:"mark"`
		Waypoint string `json:"waypoint"`
		Matched  int    `json:"matched"`
	} `json:"view"`
	Ack *struct {
		Count int    `json:"count"`
		At    string `json:"at"`
		Total int    `json:"total"`
		Seq   int    `json:"seq"`
	} `json:"ack"`
	Frozen *struct {
		Name    string `json:"name"`
		At      string `json:"at"`
		Count   int    `json:"count"`
		Total   int    `json:"total"`
		Partial bool   `json:"partial"`
		Text    string `json:"text"`
	} `json:"frozen"`
}

type rearviewPlugin struct {
	t     *testing.T
	store *Store
	rt    *Runtime
	data  string
}

func rearviewRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "rearview"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// installRearview installs plugins/rearview from this repository into a store of its own.
func installRearview(t *testing.T) *rearviewPlugin {
	t.Helper()
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: rearviewRoot(t), FromPerson: true}); err != nil {
		t.Fatalf("Install(plugins/rearview): %v", err)
	}
	return &rearviewPlugin{t: t, store: store, rt: For(state), data: store.DataDir("rearview")}
}

func (r *rearviewPlugin) begin(key string) *Run {
	r.t.Helper()
	run := r.rt.Begin(slog.Default(), key, r.t.TempDir())
	if run == nil {
		r.t.Fatal("no run: the plugin is not enabled")
	}
	return run
}

func (r *rearviewPlugin) state() rearviewState {
	r.t.Helper()
	var st rearviewState
	data, err := os.ReadFile(filepath.Join(r.data, CanvasStateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return st
	}
	if err != nil {
		r.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &st); err != nil {
		r.t.Fatalf("state.json: %v\n%s", err, data)
	}
	return st
}

// chains are the chain and mark columns of the ledger's rows, as "chain mark".
func (r *rearviewPlugin) chains() []string {
	r.t.Helper()
	var out []string
	for _, row := range r.state().Rows {
		if !rearviewRow.MatchString(row) {
			r.t.Fatalf("row %q is not in the public shape", row)
		}
		cols := strings.Split(row, "  ")
		out = append(out, cols[2]+" "+cols[3])
	}
	return out
}

func (r *rearviewPlugin) action(name, args string) rearviewState {
	r.t.Helper()
	req := CanvasActionRequest{Name: "rearview", Action: name}
	if args != "" {
		req.Args = json.RawMessage(args)
	}
	res, err := r.store.CanvasAction(context.Background(), req, nil)
	if err != nil || !res.Ran {
		r.t.Fatalf("action %s = %+v, %v", name, res, err)
	}
	var st rearviewState
	if err := json.Unmarshal(res.State.State, &st); err != nil {
		r.t.Fatal(err)
	}
	return st
}

// everythingKept is every byte the plugin wrote to its data folder.
func (r *rearviewPlugin) everythingKept() string {
	r.t.Helper()
	var all strings.Builder
	err := filepath.WalkDir(r.data, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		all.WriteString(path + "\n")
		all.Write(data)
		all.WriteString("\n")
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.t.Fatal(err)
	}
	return all.String()
}

// hookStore is the hooks' store as it is on disk: the raw file, and the keys under "rearview".
func (r *rearviewPlugin) hookStore() (string, map[string]json.RawMessage) {
	r.t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.data, "js_hooks_state.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	var doc map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		r.t.Fatalf("js_hooks_state.json: %v\n%s", err, raw)
	}
	return string(raw), doc["rearview"]
}

// noClosedCopy fails when the hooks' store holds anything but the salt and the open chains: a
// closed entry is in the ledger and nowhere else.
func (r *rearviewPlugin) noClosedCopy(wantOpen int) {
	r.t.Helper()
	raw, store := r.hookStore()
	var keys []string
	for key := range store {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if got := strings.Join(keys, " "); got != "open salt v" {
		r.t.Fatalf("the hooks' store holds %q, want only open, salt and v:\n%s", got, raw)
	}
	var open map[string]map[string]json.RawMessage
	if err := json.Unmarshal(store["open"], &open); err != nil {
		r.t.Fatal(err)
	}
	if len(open) != wantOpen {
		r.t.Fatalf("open chains = %d, want %d:\n%s", len(open), wantOpen, raw)
	}
	ids := map[string]bool{}
	for key, chain := range open {
		var fields []string
		for f := range chain {
			if f != "x" {
				fields = append(fields, f)
			}
		}
		sort.Strings(fields)
		if got := strings.Join(fields, " "); got != "i s w" {
			r.t.Fatalf("open chain %s holds %q, want i, s, w (and x):\n%s", key, got, raw)
		}
		var id string
		_ = json.Unmarshal(chain["i"], &id)
		ids[id] = true
	}
	// Every id in the file is an open chain's, and no closed entry's time is there, to the minute
	// or to the millisecond (the only numbers are the open chains' own).
	for _, id := range regexp.MustCompile(`rv_[0-9a-f]{8}`).FindAllString(raw, -1) {
		if !ids[id] {
			r.t.Fatalf("the hooks' store holds %s, which is not an open chain:\n%s", id, raw)
		}
	}
	for _, left := range []string{`"recent"`, `"at"`, `"e"`, `"t"`, `"c"`, `"m"`} {
		if strings.Contains(raw, left) {
			r.t.Fatalf("the hooks' store holds %s:\n%s", left, raw)
		}
	}
	if wantOpen == 0 && (strings.Contains(raw, "console:") || regexp.MustCompile(`[:\[,]\s*\d{10,}`).MatchString(raw)) {
		r.t.Fatalf("with no chain open the hooks' store still holds a session or a time:\n%s", raw)
	}
}

// rowIDs are the ids of the ledger's rows.
func rowIDs(rows []string) []string {
	var ids []string
	for _, row := range rows {
		if cols := strings.Split(row, "  "); len(cols) == 4 {
			ids = append(ids, cols[1])
		}
	}
	return ids
}

// tool runs one tool call's hooks: before, and after with its result.
func rearviewTool(t *testing.T, ctx context.Context, run *Run, name string, params map[string]any, toolErr error) {
	t.Helper()
	if res := run.BeforeToolInput(ctx, name, "call-1", params, ToolInputMapper{}); res.Refusal != "" || res.Updated {
		t.Fatalf("PreToolUse(%s) = %+v: the hook must neither refuse nor change a call", name, res)
	}
	if note := run.AfterTool(ctx, name, "call-1", params, "OUTPUT_SECRET_7f3a of the tool", toolErr); note != "" {
		t.Fatalf("PostToolUse(%s) added %q to the tool's output", name, note)
	}
}

func TestRearviewPluginValidatesAndListsItsFiles(t *testing.T) {
	root := rearviewRoot(t)
	report := Validate(root)
	if !report.OK() || len(report.Notes) != 0 {
		t.Fatalf("Validate(plugins/rearview) problems=%v notes=%v", report.Problems, report.Notes)
	}
	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "com.mistermorph.rearview" || p.Title != "Rearview" || p.Version != "0.1.0" || p.Canvas == nil || p.Canvas.Surface != "both" {
		t.Fatalf("manifest = id %q title %q version %q canvas %+v (%s)", p.ID, p.Title, p.Version, p.Canvas, p.CanvasProblem)
	}
	var actions []string
	for _, a := range p.Canvas.Actions {
		if a.Confirm || a.Entry != "hooks.js" || a.Command != "" {
			t.Errorf("action %s: confirm=%v entry=%q command=%q, want a JS action that does not ask", a.Name, a.Confirm, a.Entry, a.Command)
		}
		actions = append(actions, a.Name)
	}
	if got := strings.Join(actions, " "); got != "filter freeze ack_milestone clear" {
		t.Fatalf("actions = %q", got)
	}
	// SessionStart is not listened to at all, so nothing can be added to a session's start.
	var events []string
	for event, groups := range p.Hooks {
		for _, g := range groups {
			for _, h := range g.Handlers {
				if h.Type != "js" || h.Entry != "hooks.js" || h.Async {
					t.Errorf("%s hook = %+v, want the in-process hooks.js, not async", event, h)
				}
			}
		}
		events = append(events, event)
	}
	sort.Strings(events)
	if got := strings.Join(events, " "); got != "PostToolUse PostToolUseFailure PreToolUse SubagentEnd SubagentStart TurnEnd UserPromptSubmit" {
		t.Fatalf("hook events = %q", got)
	}

	// The manifest's files are exactly the files of the folder.
	var onDisk []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if rel = filepath.ToSlash(rel); rel != NativeManifest {
			onDisk = append(onDisk, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Files []string `json:"files"`
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(NativeManifest)))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	listed := manifest.Files
	sort.Strings(listed)
	sort.Strings(onDisk)
	if strings.Join(listed, "\n") != strings.Join(onDisk, "\n") {
		t.Fatalf("files in the manifest = %v, in the folder = %v", listed, onDisk)
	}

	// Nothing in the plugin can reach the network: the module never calls fetch, and the page is
	// under the canvas policy besides.
	for _, name := range []string{"hooks.js", "canvas/index.html"} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range []string{"fetch(", "host.fetch", "XMLHttpRequest", "WebSocket", "sendBeacon", "http://", "https://"} {
			if strings.Contains(string(data), call) {
				t.Errorf("%s contains %q", name, call)
			}
		}
	}
}

func TestRearviewLedgerKeepsOnlyTheClosedVocabulary(t *testing.T) {
	ctx := context.Background()
	rv := installRearview(t)

	// Everything here that a person could mind being kept. None of it may be.
	const (
		sessionKey = "telegram:CHATID_SECRET_55aa"
		prompt     = "PROMPT_SECRET_91bc please read my diary"
		filePath   = "/home/alice_USERNAME_SECRET/PATH_SECRET_1d2e.txt"
		command    = "curl -H 'Authorization: Bearer TOKEN_SECRET_c0de' example.test"
		errText    = "ERROR_SECRET_44ff: permission denied for alice_USERNAME_SECRET"
		reply      = "REPLY_SECRET_6b6b here is your diary"
		agentID    = "AGENTID_SECRET_0a0b"
		role       = "ROLE_SECRET_researcher"
		task       = "TASK_SECRET_look into the diary"
		contact    = "CONTACT_SECRET_tg_4242"
	)
	planted := []string{
		"CHATID_SECRET", "PROMPT_SECRET", "diary", "alice", "USERNAME_SECRET", "PATH_SECRET", "TOKEN_SECRET",
		"Authorization", "curl", "ERROR_SECRET", "permission denied", "REPLY_SECRET", "AGENTID_SECRET", "ROLE_SECRET",
		"researcher", "TASK_SECRET", "CONTACT_SECRET", "OUTPUT_SECRET", "TOOLNAME_SECRET", "notes__add", "foo__bar",
		"__proto__", "constructor", "hasOwnProperty", SessionID(sessionKey),
	}

	run := rv.begin(sessionKey)
	run.SetAudience(Audience{Kind: "contact", ID: contact, Speaker: contact})

	// Turn 1: a failure, then a success of the same tool; MCP and plugin tools; names that are not known.
	if notes := run.PromptContext(ctx, prompt); len(notes) != 0 {
		t.Fatalf("UserPromptSubmit added %q to the prompt", notes)
	}
	rearviewTool(t, ctx, run, "read_file", map[string]any{"path": filePath}, nil)
	rearviewTool(t, ctx, run, "bash", map[string]any{"cmd": command}, errors.New(errText))
	rearviewTool(t, ctx, run, "bash", map[string]any{"cmd": command}, nil)
	rearviewTool(t, ctx, run, "mcp_notes__add", map[string]any{"text": prompt}, nil)
	rearviewTool(t, ctx, run, "mcp_other__TOOLNAME_SECRET", map[string]any{}, nil)
	rearviewTool(t, ctx, run, "plugin_foo__bar", map[string]any{"path": filePath}, nil)
	for _, unknown := range []string{"__proto__", "constructor", "hasOwnProperty", "toString", "TOOLNAME_SECRET_tool", "", "bash; rm -rf /", strings.Repeat("x", 300)} {
		rearviewTool(t, ctx, run, unknown, map[string]any{"path": filePath}, nil)
	}
	run.TurnEnd(ctx, prompt, []Steer{{Prompt: prompt, Reply: reply}}, reply)

	// Turn 2: a sub-agent's calls go to a chain of its own; the turn ends waiting.
	run.PromptContext(ctx, prompt)
	rearviewTool(t, ctx, run, "spawn", map[string]any{"task": task, "role": role}, nil)
	run.SubagentStart(ctx, SubagentStartEvent{AgentID: agentID, AgentType: role, Task: task})
	sub := WithSubagent(ctx, Subagent{ID: agentID, Type: role})
	rearviewTool(t, sub, run, "web_search", map[string]any{"q": prompt}, nil)
	rearviewTool(t, sub, run, "url_fetch", map[string]any{"url": "https://example.test/" + task}, errors.New(errText))
	rearviewTool(t, ctx, run, "write_file", map[string]any{"path": filePath, "content": reply}, nil)
	run.SubagentEnd(ctx, SubagentEndEvent{AgentID: agentID, AgentType: role, Outcome: "done", LastMessage: reply})
	run.TurnEndWith(ctx, prompt, nil, "", TurnEndEvent{Outcome: TurnOutcomeWaiting, Engine: TurnEngineMorph, WaitingKind: TurnWaitingApproval, AskSummary: command})

	// Turn 3: a call that never got its result, then the turn is cancelled.
	run.PromptContext(ctx, prompt)
	rearviewTool(t, ctx, run, "read_file", map[string]any{"path": filePath}, nil)
	if res := run.BeforeToolInput(ctx, "read_file", "c9", map[string]any{"path": filePath}, ToolInputMapper{}); res.Refusal != "" {
		t.Fatal(res.Refusal)
	}
	if res := run.BeforeToolInput(ctx, "bash", "c10", map[string]any{"cmd": command}, ToolInputMapper{}); res.Refusal != "" {
		t.Fatal(res.Refusal)
	}
	run.TurnEndWith(ctx, prompt, nil, "", TurnEndEvent{Outcome: TurnOutcomeCancelled, Engine: TurnEngineMorph})

	// Turn 4: the provider fails. Turn 5: nothing but a reply. Turn 6: one good call.
	run.PromptContext(ctx, prompt)
	rearviewTool(t, ctx, run, "contacts_send", map[string]any{"contact_id": contact, "text": reply}, nil)
	run.TurnEndWith(ctx, prompt, nil, "", TurnEndEvent{Outcome: TurnOutcomeError, Engine: TurnEngineMorph, Error: errText})
	run.PromptContext(ctx, prompt)
	run.TurnEnd(ctx, prompt, nil, reply)
	run.PromptContext(ctx, prompt)
	rearviewTool(t, ctx, run, "job_list", map[string]any{}, nil)
	run.TurnEnd(ctx, prompt, nil, reply)

	// A sub-agent that fails, started and ended with nothing between; one cancelled.
	run.SubagentStart(ctx, SubagentStartEvent{AgentID: agentID + "2", AgentType: role, Task: task})
	run.SubagentEnd(ctx, SubagentEndEvent{AgentID: agentID + "2", AgentType: role, Outcome: "error", Error: errText})
	run.SubagentStart(ctx, SubagentStartEvent{AgentID: agentID + "3", AgentType: role, Task: task})
	run.SubagentEnd(ctx, SubagentEndEvent{AgentID: agentID + "3", AgentType: role, Outcome: "cancelled"})

	// A Console Direct Coder turn: no prompt hook came before, and its session is a Console topic.
	coder := rv.begin("console:topic9")
	coder.SetSessionID("console:topic9")
	coder.TurnEndWith(ctx, prompt, nil, reply, TurnEndEvent{Outcome: TurnOutcomeDone, Engine: TurnEngineCoder, Coder: "codex"})
	coder.TurnEndWith(ctx, prompt, nil, "", TurnEndEvent{Outcome: TurnOutcomeError, Engine: TurnEngineCoder, Coder: "codex", Error: errText})

	want := []string{
		"turn>read>bash!>mcp>plugin_tool !", // failed, then succeeded: the failure stays
		"agent>websearch>webfetch! !",       // the sub-agent's own chain, under no role name
		"turn?>task>write ?",                // waiting
		"turn?>read?>bash? ?",               // read: one good call, one that never returned
		"turn>contacts>provider! !",
		"turn? ?",
		"turn>job ✓",
		"agent>provider! !",
		"agent? ?",
		"coder? ?",
		"coder>provider! !",
	}
	got := rv.chains()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ledger chains:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	st := rv.state()
	if st.Total != len(want) || st.ByMark.OK != 1 || st.ByMark.Unconfirmed != 5 || st.ByMark.Failed != 5 {
		t.Fatalf("counts = total %d %+v", st.Total, st.ByMark)
	}
	known := map[string]bool{}
	for _, w := range rearviewWaypoints {
		known[w] = true
	}
	ids := map[string]bool{}
	for _, row := range st.Rows {
		cols := strings.Split(row, "  ")
		ids[cols[1]] = true
		for _, w := range strings.Split(cols[2], ">") {
			if !known[strings.TrimRight(w, "?!")] {
				t.Errorf("row %q holds %q, which is not in the vocabulary", row, w)
			}
		}
	}
	if len(ids) != len(want) {
		t.Fatalf("ids are not all different: %v", ids)
	}
	// Only a Console topic is kept as a session to open, beside the row and never in it.
	if len(st.Sessions) != 2 || st.Sessions[1] != "console:topic9" || len(st.Sx) != len(st.Rows) {
		t.Fatalf("sessions = %v, sx = %v", st.Sessions, st.Sx)
	}
	for n, at := range st.Sx {
		if (at == 1) != (n >= 9) {
			t.Fatalf("sx = %v: only the two coder rows have a session", st.Sx)
		}
	}

	// Nothing of a closed entry is in the hooks' store: no copy of it, no time of it to the
	// millisecond, no session.
	rv.noClosedCopy(0)
	if st.Seq != len(want) {
		t.Fatalf("seq = %d, want %d: one for each entry added", st.Seq, len(want))
	}

	// The page's actions change no entry.
	rowsBefore := strings.Join(st.Rows, "\n")
	same := func(step string, st rearviewState) {
		t.Helper()
		if strings.Join(st.Rows, "\n") != rowsBefore {
			t.Fatalf("%s changed the ledger:\n%s", step, strings.Join(st.Rows, "\n"))
		}
	}
	st = rv.action("filter", `{"mark":"failed"}`)
	same("filter", st)
	if st.View == nil || st.View.Mark != "!" || st.View.Waypoint != "" || st.View.Matched != 5 {
		t.Fatalf("filter by mark = %+v", st.View)
	}
	st = rv.action("filter", `{"mark":"unconfirmed","waypoint":"read"}`)
	if st.View == nil || st.View.Mark != "?" || st.View.Waypoint != "read" || st.View.Matched != 1 {
		t.Fatalf("filter by mark and waypoint = %+v", st.View)
	}
	st = rv.action("filter", `{"waypoint":"PATH_SECRET_1d2e"}`)
	same("filter", st)
	if st.View != nil {
		t.Fatalf("a filter by a word outside the vocabulary was kept: %+v", st.View)
	}
	if _, err := rv.store.CanvasAction(ctx, CanvasActionRequest{Name: "rearview", Action: "filter", Args: json.RawMessage(`{"mark":"failed","note":"PROMPT_SECRET_91bc"}`)}, nil); err == nil {
		t.Fatal("filter took an argument its schema does not name")
	}
	st = rv.action("ack_milestone", "")
	same("ack_milestone", st)
	st = rv.action("ack_milestone", "")
	same("ack_milestone", st)
	if st.Ack == nil || st.Ack.Count != 2 || st.Ack.Total != len(want) || st.Ack.Seq != len(want) || !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\dZ$`).MatchString(st.Ack.At) {
		t.Fatalf("ack = %+v", st.Ack)
	}

	// Freeze: exactly the four public columns, a line an entry, and no session.
	st = rv.action("freeze", "")
	same("freeze", st)
	if st.Frozen == nil || st.Frozen.Count != len(want) || st.Frozen.Total != len(want) || st.Frozen.Partial {
		t.Fatalf("frozen = %+v", st.Frozen)
	}
	if !regexp.MustCompile(`^rearview-\d{8}-\d{4}\.txt$`).MatchString(st.Frozen.Name) {
		t.Fatalf("frozen name = %q", st.Frozen.Name)
	}
	if st.Frozen.Text != rowsBefore+"\n" {
		t.Fatalf("frozen text:\n%s\nwant the ledger's rows:\n%s", st.Frozen.Text, rowsBefore)
	}
	for _, line := range strings.Split(strings.TrimSuffix(st.Frozen.Text, "\n"), "\n") {
		if !rearviewRow.MatchString(line) || len(strings.Split(line, "  ")) != 4 {
			t.Errorf("frozen line %q is not `t  i  c  m`", line)
		}
	}
	if strings.Contains(st.Frozen.Text, "console:") || strings.Contains(st.Frozen.Text, "topic9") {
		t.Fatalf("the frozen text names a session:\n%s", st.Frozen.Text)
	}

	// Nothing planted is anywhere in what the plugin keeps: ledger, page state, frozen text, stores.
	kept := rv.everythingKept()
	for _, secret := range planted {
		if strings.Contains(kept, secret) {
			t.Errorf("%q is kept in the plugin's data folder", secret)
		}
	}
	if t.Failed() {
		t.Logf("kept:\n%s", kept)
	}

	// Clear empties the ledger; a chain that was open before it is dropped when it closes.
	before := append(rowIDs(rv.state().Rows), "console:topic9")
	run.PromptContext(ctx, prompt)
	rearviewTool(t, ctx, run, "bash", map[string]any{"cmd": command}, nil)
	_, store := rv.hookStore()
	for _, id := range regexp.MustCompile(`rv_[0-9a-f]{8}`).FindAllString(string(store["open"]), -1) {
		before = append(before, id)
	}
	if len(before) != len(want)+2 {
		t.Fatalf("ids before the clear = %v", before)
	}
	st = rv.action("clear", "")
	if len(st.Rows) != 0 || st.Total != 0 || st.Seq != 0 || st.Frozen != nil || st.Ack != nil || st.View != nil || len(st.Sessions) != 1 {
		t.Fatalf("after clear = %+v", st)
	}
	// Nothing of a closed entry is left anywhere in the plugin's data: the ledger was its only copy.
	residue := func(step string, ids []string) {
		t.Helper()
		kept := rv.everythingKept()
		for _, id := range ids {
			if strings.Contains(kept, id) {
				t.Fatalf("%s: %s is still in the plugin's data folder:\n%s", step, id, kept)
			}
		}
	}
	residue("after clear", before[:len(want)+1])
	rv.noClosedCopy(1)
	run.TurnEnd(ctx, prompt, nil, reply)
	if got := rv.chains(); len(got) != 0 {
		t.Fatalf("a chain from before the clear was kept: %v", got)
	}
	// The next hooks bring nothing back, and the chain that was open is gone with the rest.
	residue("after the chain from before the clear closed", before)
	rv.noClosedCopy(0)
	time.Sleep(2 * time.Millisecond)
	run.PromptContext(ctx, prompt)
	rearviewTool(t, ctx, run, "bash", map[string]any{"cmd": command}, nil)
	run.TurnEnd(ctx, prompt, nil, reply)
	if got := rv.chains(); len(got) != 1 || got[0] != "turn>bash ✓" {
		t.Fatalf("after clear and one turn = %v", got)
	}
	residue("after clear and one turn", before)
	rv.noClosedCopy(0)
	if st = rv.state(); st.Seq != 1 {
		t.Fatalf("seq after clear and one turn = %d", st.Seq)
	}
}

// A store written by the version that kept the last closed entries there ("recent", with their
// times to the millisecond and their sessions): the next hook writes it again without them, and
// does not put them in the ledger.
func TestRearviewDropsClosedEntriesAnOlderStoreKept(t *testing.T) {
	ctx := context.Background()
	rv := installRearview(t)
	run := rv.begin("console:legacy")
	run.PromptContext(ctx, "p")
	run.TurnEnd(ctx, "p", nil, "r")
	raw, _ := rv.hookStore()
	var doc map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	doc["rearview"]["recent"] = []any{
		map[string]any{"at": 1798419900123, "s": 1798419899456, "e": map[string]any{
			"i": "rv_0badc0de", "t": "2026-12-28T01:05Z", "c": "coder>provider!", "m": "!", "x": map[string]any{"session": "console:oldtopic"},
		}},
	}
	edited, _ := json.Marshal(doc)
	storePath := filepath.Join(rv.data, "js_hooks_state.json")
	if err := os.WriteFile(storePath, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	rv.action("clear", "")

	// A hook that changes nothing in the store by itself: a tool whose name is not known.
	next := rv.begin("console:legacy2")
	rearviewTool(t, ctx, next, "evil_tool", map[string]any{}, nil)
	rv.noClosedCopy(0)
	kept := rv.everythingKept()
	for _, left := range []string{"rv_0badc0de", "console:oldtopic", "1798419900123", "1798419899456", "recent"} {
		if strings.Contains(kept, left) {
			t.Fatalf("%q is still kept:\n%s", left, kept)
		}
	}
	next.PromptContext(ctx, "p")
	next.TurnEnd(ctx, "p", nil, "r")
	if got := rv.chains(); len(got) != 1 || got[0] != "turn? ?" {
		t.Fatalf("ledger = %v, want only the turn that ran after the clear", got)
	}
}

func TestRearviewClosesStaleChains(t *testing.T) {
	ctx := context.Background()
	rv := installRearview(t)

	// Two turns that never end: one with a failure in it, one with a call in flight.
	failed := rv.begin("console:failed")
	failed.PromptContext(ctx, "one")
	rearviewTool(t, ctx, failed, "bash", map[string]any{"cmd": "false"}, errors.New("exit 1"))
	rearviewTool(t, ctx, failed, "read_file", map[string]any{"path": "a"}, nil)
	hung := rv.begin("console:hung")
	hung.PromptContext(ctx, "two")
	rearviewTool(t, ctx, hung, "read_file", map[string]any{"path": "a"}, nil)
	hung.BeforeToolInput(ctx, "bash", "c1", map[string]any{"cmd": "sleep 1d"}, ToolInputMapper{})
	hung.SubagentStart(ctx, SubagentStartEvent{AgentID: "a1", Task: "three"})
	// And one that is young.
	young := rv.begin("console:young")
	young.PromptContext(ctx, "four")
	if got := rv.chains(); len(got) != 0 {
		t.Fatalf("open chains are in the ledger: %v", got)
	}

	// Age the chains in the hooks' store: the first three by 61 minutes, the young one by 59.
	storePath := filepath.Join(rv.data, "js_hooks_state.json")
	var doc map[string]map[string]any
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	open, _ := doc["rearview"]["open"].(map[string]any)
	if len(open) != 4 {
		t.Fatalf("open chains = %d, want 4:\n%s", len(open), raw)
	}
	type aged struct {
		key   string
		start float64
	}
	var chains []aged
	for key, c := range open {
		chains = append(chains, aged{key, c.(map[string]any)["s"].(float64)})
	}
	sort.Slice(chains, func(i, j int) bool {
		if chains[i].start != chains[j].start {
			return chains[i].start < chains[j].start
		}
		return chains[i].key < chains[j].key
	})
	for n, c := range chains {
		minutes := 61
		// The young chain is the main chain opened last.
		if n == len(chains)-1 {
			minutes = 59
		}
		open[c.key].(map[string]any)["s"] = c.start - float64(minutes*60*1000)
	}
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(storePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Any hook sweeps: here a tool call in a conversation that has nothing to do with them.
	other := rv.begin("console:other")
	rearviewTool(t, ctx, other, "bash", map[string]any{"cmd": "true"}, nil)

	got := rv.chains()
	sort.Strings(got)
	want := []string{"agent? ?", "turn?>bash!>read !", "turn?>read>bash? ?"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("swept chains = %v, want %v", got, want)
	}
	raw, _ = os.ReadFile(storePath)
	doc = nil
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if open, _ := doc["rearview"]["open"].(map[string]any); len(open) != 2 {
		t.Fatalf("open chains after the sweep = %d, want the young one and the sweeping one:\n%s", len(open), raw)
	}

	// The young turn ends as usual; an end that comes late for a swept one opens nothing old again.
	young.TurnEnd(ctx, "four", nil, "done")
	other.TurnEnd(ctx, "", nil, "done")
	got = rv.chains()
	if len(got) != 5 || got[3] != "turn? ?" || got[4] != "turn>bash ✓" {
		t.Fatalf("after the young turn ended = %v", got)
	}
}

// A sweep that closes many chains at once leaves a record for each of them.
func TestRearviewSweepClosesEveryStaleChain(t *testing.T) {
	ctx := context.Background()
	rv := installRearview(t)
	const stale = 20
	for i := 0; i < stale; i++ {
		run := rv.begin(fmt.Sprintf("console:stale%d", i))
		run.PromptContext(ctx, "p")
		if i%2 == 0 {
			rearviewTool(t, ctx, run, "bash", map[string]any{"cmd": "false"}, errors.New("exit 1"))
		}
	}
	storePath := filepath.Join(rv.data, "js_hooks_state.json")
	var doc map[string]map[string]any
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	open, _ := doc["rearview"]["open"].(map[string]any)
	if len(open) != stale {
		t.Fatalf("open chains = %d, want %d", len(open), stale)
	}
	var ids []string
	for _, c := range open {
		chain := c.(map[string]any)
		chain["s"] = chain["s"].(float64) - 61*60*1000
		ids = append(ids, chain["i"].(string))
	}
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(storePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	other := rv.begin("console:sweeper")
	other.PromptContext(ctx, "p")

	st := rv.state()
	if len(st.Rows) != stale || st.Total != stale || st.Seq != stale || st.ByMark.Failed != stale/2 || st.ByMark.Unconfirmed != stale/2 {
		t.Fatalf("%d stale chains left %d rows (total %d, seq %d, %+v)", stale, len(st.Rows), st.Total, st.Seq, st.ByMark)
	}
	got := rowIDs(st.Rows)
	sort.Strings(got)
	sort.Strings(ids)
	if strings.Join(got, " ") != strings.Join(ids, " ") {
		t.Fatalf("swept ids = %v, want every chain that was open: %v", got, ids)
	}
	for _, c := range rv.chains() {
		if c != "turn? ?" && c != "turn?>bash! !" {
			t.Fatalf("swept chain = %q", c)
		}
	}
	rv.noClosedCopy(1)
}

// rearviewFullState is a ledger as the plugin writes it, of rows of one length, as many as fit in
// budget bytes, with sessions no row uses to bring state.json within a few bytes of it.
func rearviewFullState(t *testing.T, budget int) ([]byte, []string) {
	t.Helper()
	type byMark struct {
		OK          int `json:"ok"`
		Unconfirmed int `json:"unconfirmed"`
		Failed      int `json:"failed"`
	}
	type full struct {
		V         int      `json:"v"`
		Rows      []string `json:"rows"`
		Sx        []int    `json:"sx"`
		Sessions  []string `json:"sessions"`
		Cap       int      `json:"cap"`
		ClearedAt int      `json:"cleared_at"`
		Seq       int      `json:"seq"`
		Total     int      `json:"total"`
		ByMark    byMark   `json:"by_mark"`
	}
	build := func(n int, pad ...string) ([]byte, []string) {
		st := full{V: 1, Rows: make([]string, n), Sx: make([]int, n), Sessions: append([]string{""}, pad...), Cap: 10000, Seq: n, Total: n, ByMark: byMark{Failed: n}}
		for i := range st.Rows {
			st.Rows[i] = fmt.Sprintf("2026-12-28T01:05Z  rv_%08x  turn>read>bash!>edit>write>glob>grep>task>skill>websearch>webfetch>mcp>plugin_tool  !", i)
		}
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(st); err != nil {
			t.Fatal(err)
		}
		return []byte(strings.TrimSpace(buf.String())), st.Rows
	}
	one, _ := build(1)
	two, _ := build(2)
	n := (budget - len(one)) / (len(two) - len(one))
	for {
		raw, rows := build(n)
		if len(raw) > budget {
			n--
			continue
		}
		// A session costs its name, two quotes and a comma.
		var pad []string
		for gap := budget - len(raw); gap >= 12; gap = budget - len(raw) {
			pad = append(pad, "console:"+strings.Repeat(string(rune('a'+len(pad))), min(96, gap-11)))
			raw, rows = build(n, pad...)
		}
		if len(raw) > budget || budget-len(raw) >= 12 || n >= 10000 {
			t.Fatalf("the sample is %d bytes with %d rows, not just under %d", len(raw), n, budget)
		}
		return raw, rows
	}
}

// At the byte budget, the actions that only look remove nothing, and a freeze answers even when
// no line fits beside the ledger.
func TestRearviewActionsAtTheByteBudgetRemoveNothing(t *testing.T) {
	ctx := context.Background()
	const budget = 1000000
	statePath := ""
	start := func(t *testing.T) (*rearviewPlugin, []string) {
		t.Helper()
		rv := installRearview(t)
		raw, rows := rearviewFullState(t, budget)
		statePath = filepath.Join(rv.data, CanvasStateFile)
		if err := os.MkdirAll(rv.data, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("sample: %d rows, %d bytes", len(rows), len(raw))
		return rv, rows
	}
	same := func(t *testing.T, step string, st rearviewState, rows []string) {
		t.Helper()
		if len(st.Rows) != len(rows) || strings.Join(st.Rows, "\n") != strings.Join(rows, "\n") {
			t.Fatalf("%s changed the ledger: %d rows, were %d", step, len(st.Rows), len(rows))
		}
		if st.Total != len(rows) || st.ByMark.Failed != len(rows) || st.Seq != len(rows) || len(st.Sx) != len(rows) {
			t.Fatalf("%s: total %d, %+v, seq %d, sx %d; want %d", step, st.Total, st.ByMark, st.Seq, len(st.Sx), len(rows))
		}
		info, err := os.Stat(statePath)
		if err != nil || info.Size() > MaxCanvasStateBytes {
			t.Fatalf("%s: state.json = %d bytes, %v", step, info.Size(), err)
		}
	}

	t.Run("filter", func(t *testing.T) {
		rv, rows := start(t)
		st := rv.action("filter", `{"mark":"failed","waypoint":"plugin_tool"}`)
		same(t, "filter", st, rows)
		if st.View == nil || st.View.Matched != len(rows) {
			t.Fatalf("view = %+v", st.View)
		}
		same(t, "filter off", rv.action("filter", `{}`), rows)
	})
	t.Run("ack_milestone", func(t *testing.T) {
		rv, rows := start(t)
		st := rv.action("ack_milestone", "")
		same(t, "ack_milestone", st, rows)
		if st.Ack == nil || st.Ack.Count != 1 || st.Ack.Total != len(rows) || st.Ack.Seq != len(rows) {
			t.Fatalf("ack = %+v", st.Ack)
		}
		same(t, "ack_milestone and filter", rv.action("filter", `{"mark":"ok"}`), rows)
	})
	t.Run("freeze", func(t *testing.T) {
		rv, rows := start(t)
		st := rv.action("freeze", "")
		same(t, "freeze", st, rows)
		// No line fits: the answer says so, it is not missing.
		if st.Frozen == nil || st.Frozen.Text != "" || st.Frozen.Count != 0 || st.Frozen.Total != len(rows) || !st.Frozen.Partial ||
			!regexp.MustCompile(`^rearview-\d{8}-\d{4}\.txt$`).MatchString(st.Frozen.Name) {
			t.Fatalf("frozen = %+v", st.Frozen)
		}
		// It stays through the actions that only look.
		st = rv.action("filter", `{"mark":"failed"}`)
		same(t, "filter after freeze", st, rows)
		if st.Frozen == nil || !st.Frozen.Partial {
			t.Fatalf("frozen after a filter = %+v", st.Frozen)
		}

		// Adding an entry is what makes room: the oldest go, the newest stay, and from then on a
		// freeze has room for lines.
		run := rv.begin("console:budget")
		run.PromptContext(ctx, "p")
		run.TurnEnd(ctx, "p", nil, "r")
		st = rv.state()
		info, err := os.Stat(statePath)
		if err != nil || info.Size() > budget {
			t.Fatalf("after an entry state.json = %d bytes, %v", info.Size(), err)
		}
		n := len(st.Rows)
		if n >= len(rows) || n < len(rows)*8/10 || st.Seq != len(rows)+1 || !strings.HasSuffix(st.Rows[n-1], "  turn?  ?") || st.Rows[n-2] != rows[len(rows)-1] {
			t.Fatalf("after an entry: %d rows of %d, seq %d, last %q", n, len(rows), st.Seq, st.Rows[n-1])
		}
		kept := st.Rows
		st = rv.action("freeze", "")
		if strings.Join(st.Rows, "\n") != strings.Join(kept, "\n") {
			t.Fatalf("freeze changed the ledger: %d rows, were %d", len(st.Rows), len(kept))
		}
		info, err = os.Stat(statePath)
		if err != nil || info.Size() > budget {
			t.Fatalf("after a freeze state.json = %d bytes, %v", info.Size(), err)
		}
		if st.Frozen == nil || st.Frozen.Count == 0 || !st.Frozen.Partial || st.Frozen.Total != n {
			t.Fatalf("frozen = %+v", st.Frozen)
		}
		lines := strings.Split(strings.TrimSuffix(st.Frozen.Text, "\n"), "\n")
		if len(lines) != st.Frozen.Count || lines[len(lines)-1] != st.Rows[n-1] || lines[0] != st.Rows[n-len(lines)] {
			t.Fatalf("frozen: %d lines, count %d", len(lines), st.Frozen.Count)
		}
	})
}

// A state file changed by hand: a line with a word outside the vocabulary is not kept, not counted
// and not frozen, though it has the shape of a public line.
func TestRearviewFreezeKeepsToTheVocabulary(t *testing.T) {
	rv := installRearview(t)
	good := []string{
		"2026-12-28T01:05Z  rv_00000001  turn>read>bash!  !",
		"2026-12-28T01:06Z  rv_00000002  agent?  ?",
		"2026-12-28T01:07Z  rv_00000003  coder>plugin_tool>url_fetch  ✓",
	}
	rows := []string{
		good[0],
		"2026-12-28T01:05Z  rv_0000000a  turn>constructor  !",
		"2026-12-28T01:05Z  rv_0000000b  turn>__proto__  !",
		"2026-12-28T01:05Z  rv_0000000c  turn>private_name  !",
		good[1],
		"2026-12-28T01:05Z  rv_0000000d  turn>read>to_string?  ?",
		"2026-12-28T01:05Z  rv_0000000e  secret_project  ✓",
		"2026-13-28T01:05Z  rv_0000000f  turn  ?",
		"2026-12-28T24:05Z  rv_00000010  turn  ?",
		"2026-12-28T01:05Z  rv_00000011  " + strings.Repeat("turn>", 25) + "turn  ?",
		good[2],
	}
	sx := []int{1, 1, 1, 1, 0, 1, 1, 1, 1, 1, 1}
	fixture := map[string]any{
		"v": 1, "rows": rows, "sx": sx, "sessions": []string{"", "console:t1"}, "seq": 40,
		"frozen": map[string]any{"name": "rearview-20261228-0105.txt", "at": "2026-12-28T01:05Z", "count": 1, "total": 1, "partial": false,
			"text": "2026-12-28T01:05Z  rv_0000000a  turn>constructor  !\n"},
		"ack": map[string]any{"count": 2, "at": "2026-12-28T01:05Z", "total": 3},
	}
	raw, _ := json.Marshal(fixture)
	if err := os.MkdirAll(rv.data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rv.data, CanvasStateFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	check := func(step string, st rearviewState) {
		t.Helper()
		if strings.Join(st.Rows, "\n") != strings.Join(good, "\n") {
			t.Fatalf("%s: rows =\n%s\nwant only the lines made of the vocabulary", step, strings.Join(st.Rows, "\n"))
		}
		if fmt.Sprint(st.Sx) != "[1 0 1]" || st.Total != 3 || st.ByMark.OK != 1 || st.ByMark.Unconfirmed != 1 || st.ByMark.Failed != 1 || st.Seq != 40 {
			t.Fatalf("%s: sx %v, total %d, %+v, seq %d", step, st.Sx, st.Total, st.ByMark, st.Seq)
		}
		kept := rv.everythingKept()
		for _, word := range []string{"constructor", "__proto__", "private_name", "to_string", "secret_project", "2026-13", "T24:"} {
			if strings.Contains(kept, word) {
				t.Fatalf("%s: %q is still kept:\n%s", step, word, kept)
			}
		}
	}
	st := rv.action("filter", `{"waypoint":"turn"}`)
	check("filter", st)
	// A frozen text with a line that is not public is not passed on either.
	if st.Frozen != nil || st.View == nil || st.View.Matched != 1 {
		t.Fatalf("after filter: frozen = %+v, view = %+v", st.Frozen, st.View)
	}
	// An acknowledgement from before seq was kept counts from the ledger's size then.
	if st.Ack == nil || st.Ack.Count != 2 || st.Ack.Total != 3 || st.Ack.Seq != 3 {
		t.Fatalf("ack = %+v", st.Ack)
	}

	if err := os.WriteFile(filepath.Join(rv.data, CanvasStateFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st = rv.action("freeze", "")
	check("freeze", st)
	if st.Frozen == nil || st.Frozen.Text != strings.Join(good, "\n")+"\n" || st.Frozen.Count != 3 || st.Frozen.Total != 3 || st.Frozen.Partial {
		t.Fatalf("frozen = %+v", st.Frozen)
	}
}

func TestRearviewLedgerCapAndSize(t *testing.T) {
	ctx := context.Background()
	rv := installRearview(t)
	if err := rv.store.SetConfig(ctx, "rearview", ConfigUpdate{Values: map[string]any{"ledger_cap": 100}}); err != nil {
		t.Fatal(err)
	}
	run := rv.begin("console:cap")
	turn := func() {
		t.Helper()
		run.PromptContext(ctx, "p")
		run.TurnEnd(ctx, "p", nil, "r")
	}
	for i := 0; i < 103; i++ {
		turn()
	}
	st := rv.state()
	if len(st.Rows) != 100 || st.Total != 100 || st.Cap != 100 || len(st.Sx) != 100 {
		t.Fatalf("rows = %d, total = %d, cap = %d, sx = %d; want 100", len(st.Rows), st.Total, st.Cap, len(st.Sx))
	}
	firstKept := st.Rows[0]

	// At the cap the ledger's size no longer grows, and seq still counts every entry: what is new
	// since an acknowledgement is the difference of the two seq, which the page shows.
	if st.Seq != 103 {
		t.Fatalf("seq = %d after 103 entries", st.Seq)
	}
	st = rv.action("ack_milestone", "")
	if st.Ack == nil || st.Ack.Total != 100 || st.Ack.Seq != 103 || len(st.Rows) != 100 {
		t.Fatalf("ack at the cap = %+v, rows = %d", st.Ack, len(st.Rows))
	}
	turn()
	turn()
	st = rv.state()
	if len(st.Rows) != 100 || st.Total != 100 || st.Seq != 105 || st.Ack == nil || st.Ack.Seq != 103 || st.Ack.Total != 100 {
		t.Fatalf("two entries after an ack at the cap: rows %d, seq %d, ack %+v; want seq 105 and ack.seq 103", len(st.Rows), st.Seq, st.Ack)
	}
	firstKept = st.Rows[0]

	// At the default cap, with a ledger already full: the newest stay, the file stays under 1 MB,
	// and a freeze that cannot hold every line says so.
	if err := rv.store.SetConfig(ctx, "rearview", ConfigUpdate{Values: map[string]any{"ledger_cap": 10000}}); err != nil {
		t.Fatal(err)
	}
	run = rv.begin("console:cap")
	if err := os.Remove(filepath.Join(rv.data, "js_hooks_state.json")); err != nil {
		t.Fatal(err)
	}
	full := map[string]any{"v": 1, "sessions": []string{"", "console:cap"}}
	rows := make([]string, 0, 10000)
	sx := make([]int, 0, 10000)
	for i := 0; i < 10000; i++ {
		rows = append(rows, fmt.Sprintf("2026-12-28T01:05Z  rv_%08x  turn>read>bash!>edit  !", i))
		sx = append(sx, i%2)
	}
	full["rows"], full["sx"] = rows, sx
	raw, _ := json.Marshal(full)
	statePath := filepath.Join(rv.data, CanvasStateFile)
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	turn()
	t.Logf("closing a turn on a full ledger of %d bytes took %v", len(raw), time.Since(started))
	st = rv.state()
	if len(st.Rows) != 10000 || st.Cap != 10000 || !strings.HasSuffix(st.Rows[9999], "  turn?  ?") || st.Rows[0] != rows[1] {
		t.Fatalf("rows = %d, cap = %d, last = %q, first = %q", len(st.Rows), st.Cap, st.Rows[len(st.Rows)-1], st.Rows[0])
	}
	st = rv.action("freeze", "")
	info, err := os.Stat(statePath)
	if err != nil || info.Size() > MaxCanvasStateBytes {
		t.Fatalf("state.json = %v bytes, %v", info.Size(), err)
	}
	if len(st.Rows) != 10000 || st.Frozen == nil || !st.Frozen.Partial || st.Frozen.Total != 10000 || st.Frozen.Count == 0 {
		t.Fatalf("rows = %d, frozen = %+v", len(st.Rows), st.Frozen)
	}
	lines := strings.Split(strings.TrimSuffix(st.Frozen.Text, "\n"), "\n")
	if len(lines) != st.Frozen.Count || lines[len(lines)-1] != st.Rows[9999] || lines[0] != st.Rows[10000-len(lines)] {
		t.Fatalf("frozen: %d lines, count %d", len(lines), st.Frozen.Count)
	}
	// The next entries keep the file within its size, and drop no entry for the frozen text.
	turn()
	turn()
	info, err = os.Stat(statePath)
	if st = rv.state(); err != nil || info.Size() > MaxCanvasStateBytes || len(st.Rows) != 10000 || !strings.HasSuffix(st.Rows[9999], "  turn?  ?") {
		t.Fatalf("rows = %d, state.json = %d bytes, %v", len(st.Rows), info.Size(), err)
	}
	if st.Rows[0] == firstKept {
		t.Fatal("the ledger of the first part is still there")
	}
}

// rearviewUnitModule calls the functions hooks.js exports, in the runtime plugins run in, and
// answers with what each case gave.
const rearviewUnitModule = `
import * as rv from "./hooks.js";

const fakeHost = {
  config: {},
  crypto: {
    n: 0,
    randomHex(bytes) { this.n++; return ("0000000000000000" + this.n.toString(16)).slice(-2 * (bytes || 16)); },
    sha256Base64URL(text) { let h = 7; for (const ch of text) h = (h * 31 + ch.charCodeAt(0)) >>> 0; return ("AAAAAAAAAAAAAAAAAAAAAA" + h.toString(36)).slice(-22); },
  },
};

export function unit() {
  const out = {};
  const marks = (chain) => rv.chainText(chain) + " " + rv.chainMark(chain);

  // Tool names to words.
  const names = {};
  for (const name of [
    "Bash", "bash", "PowerShell", "powershell", "Read", "read_file", "Edit", "MultiEdit", "Write", "write_file",
    "Glob", "Grep", "Task", "spawn", "Skill", "skill_install", "WebSearch", "web_search", "WebFetch", "url_fetch",
    "codemode", "image_generate", "image_edit", "todo_update", "TodoWrite", "contacts_list", "contacts_send",
    "job_list", "job_manage", "mcp_notes__add", "mcp__notes__add", "MCP_X__Y", "plugin_foo__bar", "plugin_foo",
    "plan_create", "channel_post", "tool_search",
    "__proto__", "constructor", "prototype", "toString", "valueOf", "hasOwnProperty", "__defineGetter__",
    "", "mcp_", "plugin_", "mcp", "plugin", "evil_tool", "bash ", " bash", "turn", "agent", "coder", "provider", "reference", "tool",
  ]) names[JSON.stringify(name)] = rv.mapWaypoint(name);
  for (const [label, value] of [["null", null], ["undefined", undefined], ["number", 7], ["object", { toString() { return "bash"; } }], ["array", ["bash"]], ["long", "mcp_" + "x".repeat(200)]]) {
    names[label] = rv.mapWaypoint(value);
  }
  out.names = names;
  out.vocabulary = rv.__test__.WAYPOINTS.join(" ");
  out.marks = rv.__test__.MARKS.join(" ");

  // A mark only gets worse.
  const c = rv.newChain("rv_00000001", "turn", 0);
  const steps = [];
  for (const [word, rank] of [["bash", 2], ["bash", 0], ["read", 0], ["read", 1], ["read", 0], ["edit", 1], ["edit", 2], ["edit", 1], ["glob", 0], ["nope", 2], ["__proto__", 2], [null, 2]]) {
    steps.push(rv.visitChain(c, word, rank));
  }
  rv.settleChain(c, "done");
  out.monotonic = marks(c);
  out.monotonic_changed = steps.join(" ");

  // How a chain closes.
  const closes = {};
  for (const how of ["done", "error", "waiting", "cancelled", "stale"]) {
    const empty = rv.newChain("rv_00000002", "turn", 0);
    rv.settleChain(empty, how);
    const used = rv.newChain("rv_00000003", "agent", 0);
    rv.visitChain(used, "read", 0);
    rv.visitChain(used, "bash", -1);
    rv.settleChain(used, how);
    const bad = rv.newChain("rv_00000004", "coder", 0);
    rv.visitChain(bad, "bash", 2);
    rv.settleChain(bad, how);
    closes[how] = [marks(empty), marks(used), marks(bad)].join(" | ");
  }
  out.closes = closes;

  // A chain cannot grow past the vocabulary.
  const wide = rv.newChain("rv_00000005", "turn", 0);
  for (const word of rv.__test__.WAYPOINTS.concat(rv.__test__.WAYPOINTS)) rv.visitChain(wide, word, 0);
  out.widest = wide.w.length;

  // Time to the minute; the frozen file's name.
  const at = Date.UTC(2026, 11, 28, 1, 5, 59, 999);
  out.minute = rv.formatMinute(at);
  out.freeze_name = rv.freezeName(at);
  out.entry = JSON.stringify(rv.entryOf(Object.assign(rv.newChain("rv_a1b2c3d4", "turn", at, "console:t1"), {}), at));
  out.entry_bad_session = JSON.stringify(rv.entryOf(Object.assign(rv.newChain("rv_a1b2c3d4", "turn", at), { x: "telegram:42" }), at));
  out.row = rv.rowOf({ i: "rv_a1b2c3d4", t: "2026-12-28T01:05Z", c: "turn>read>bash!", m: "!", x: { session: "console:t1" } });

  // The sweep.
  const hour = rv.__test__.STALE_MS;
  const store = rv.readStore({
    salt: "00112233",
    open: {
      m_aaaaaaaaaaaaaaaaaaaaaa: { i: "rv_0000000a", s: 1000, w: [["turn", -1, 0], ["bash", 2, 0], ["read", 0, 0]] },
      m_bbbbbbbbbbbbbbbbbbbbbb: { i: "rv_0000000b", s: 1000 + hour, w: [["turn", -1, 0]] },
      a_cccccccccccccccccccccc: { i: "rv_0000000c", s: 2000, w: [["agent", -1, 0], ["read", 0, 1]] },
      "m_dddddddddddddddddddddd": { i: "rv_0000000d", s: 3000, w: [["turn", -1, 0], ["/etc/passwd", 0, 0], ["grep", 9, 0]], x: "telegram:42", note: "secret" },
      "../escape": { i: "rv_0000000e", s: 1, w: [["turn", -1, 0]] },
      m_eeeeeeeeeeeeeeeeeeeeee: { i: "not an id", s: 1, w: [["turn", -1, 0]] },
    },
    recent: [{ at: 5, s: 4, e: { i: "rv_0000000f", t: "2026-12-28T01:05Z", c: "turn>read", m: "!", x: { session: "console:old" } } }, "junk"],
    extra: "secret",
  });
  out.store_read = JSON.stringify(store);
  const swept = rv.sweepStale(store, 1001 + hour);
  out.swept = swept.map((r) => rv.rowOf(r.e)).join(" | ");
  out.still_open = Object.keys(store.open).join(" ");
  out.not_yet = rv.sweepStale(store, 1000 + 2 * hour).length;
  out.then = rv.sweepStale(store, 1001 + 2 * hour).map((r) => rv.rowOf(r.e)).join(" | ");

  // Events, through the same code the hooks run.
  const st = rv.readStore(null);
  const closedShapes = new Set();
  const closedEntries = [];
  const ev = (input, now) => rv.applyEvent(fakeHost, st, Object.assign({ session_id: "s1" }, input), now).closed.map((r) => {
    closedShapes.add(Object.keys(r).sort().join(","));
    closedEntries.push(r.e);
    return rv.rowOf(r.e).split("  ").slice(2).join(" ");
  });
  const log = [];
  log.push(ev({ hook_event_name: "UserPromptSubmit", prompt: "SECRET" }, 0));
  log.push(ev({ hook_event_name: "PreToolUse", tool_name: "Bash", tool_input: { command: "SECRET" } }, 1));
  log.push(ev({ hook_event_name: "UserPromptSubmit", prompt: "SECRET", steer: true }, 2));
  log.push(ev({ hook_event_name: "PostToolUseFailure", tool_name: "Bash", error: "SECRET" }, 3));
  log.push(ev({ hook_event_name: "PreToolUse", tool_name: "Bash" }, 4));
  log.push(ev({ hook_event_name: "PostToolUse", tool_name: "Bash", tool_response: "SECRET" }, 5));
  log.push(ev({ hook_event_name: "PostToolUse", tool_name: "SECRET_TOOL" }, 6));
  log.push(ev({ hook_event_name: "PreToolUse", tool_name: "Read", agent_id: "SECRET_AGENT", agent_type: "SECRET_ROLE" }, 7));
  log.push(ev({ hook_event_name: "UserPromptSubmit", prompt: "next" }, 8));
  log.push(ev({ hook_event_name: "SessionStart", source: "startup" }, 9));
  log.push(ev({ hook_event_name: "Stop", last_assistant_message: "SECRET" }, 10));
  log.push(ev({ hook_event_name: "SubagentEnd", agent_id: "SECRET_AGENT", outcome: "done" }, 11));
  log.push(ev({ hook_event_name: "TurnEnd", outcome: "done", engine: "morph" }, 12));
  log.push(ev({ hook_event_name: "TurnEnd", outcome: "done", engine: "coder", session_id: "console:t7" }, 13));
  out.events = log.map((l) => l.join(",")).join(" / ");
  out.events_store = JSON.stringify(st);
  out.events_closed = [...closedShapes].join(" ") + " " + JSON.stringify(closedEntries[closedEntries.length - 1]);

  // A sweep of many chains: a record for each, and each reaches the ledger.
  const many = rv.readStore(null);
  for (let n = 0; n < 20; n++) many.open["m_" + ("000000000000000000000" + n).slice(-22)] = rv.newChain("rv_" + ("0000000" + n.toString(16)).slice(-8), "turn", n);
  const swept20 = rv.applyEvent(fakeHost, many, { hook_event_name: "PreToolUse", tool_name: "nope", session_id: "s9" }, hour + 100);
  const ledger20 = rv.readLedger(null);
  out.sweep_many = [swept20.closed.length, swept20.changed, Object.keys(many.open).length, rv.appendRecords(ledger20, swept20.closed), ledger20.rows.length, ledger20.seq, JSON.stringify(many).indexOf("rv_") < 0].join(" ");

  // The ledger: appending, the cap, the byte budget, the frozen text.
  const ledger = rv.readLedger({ rows: ["2026-12-28T01:05Z  rv_00000001  turn  ?", 7, null], sx: [0, 0, 0], sessions: ["", "telegram:42"], cleared_at: 100, frozen: { name: "x", text: "y" }, junk: "secret" });
  out.ledger_read = JSON.stringify(ledger);
  // A state changed by hand: only public lines, with their sessions, and a frozen text of public lines.
  out.ledger_read_hostile = JSON.stringify(rv.readLedger({
    rows: ["2026-12-28T01:05Z  rv_00000001  turn>constructor  ?", "2026-12-28T01:05Z  rv_00000002  turn>read  \u2713", "2026-12-28T01:05Z  rv_00000003  turn>__proto__  !", "2026-12-28T01:05Z  rv_00000004  agent?  ?"],
    sx: [1, 2, 1, 7], sessions: ["", "console:a", "console:b"], seq: 9, cap: 3, total: 99,
    ack: { count: 2, at: "2026-12-28T01:05:07.123Z", total: 4, seq: 4 },
    view: { mark: "failed", waypoint: "private_name", matched: 5 },
    frozen: { name: "rearview-20261228-0105.txt", at: "2026-12-28T01:05Z", count: 7, total: 1, partial: false, text: "2026-12-28T01:05Z  rv_00000002  turn>read  \u2713\n2026-12-28T01:05Z  rv_00000003  turn>private_name  !\n" },
  }));
  out.ledger_read_frozen = JSON.stringify(rv.readLedger({
    rows: ["2026-12-28T01:05Z  rv_00000002  turn>read  \u2713"], seq: 2,
    ack: { count: 2, at: "2026-12-28T01:05Z", total: 4, seq: 7 },
    frozen: { name: "rearview-20261228-0105.txt", at: "2026-12-28T01:05Z", count: 7, total: 0, partial: false, text: "2026-12-28T01:05Z  rv_00000002  turn>read  \u2713\n" },
  }));
  const rec = (n, s, session, chain) => ({ s, e: Object.assign({ i: "rv_" + ("0000000" + n).slice(-8), t: "2026-12-28T01:05Z", c: chain || "turn>read", m: "\u2713" }, session ? { x: { session } } : {}) });
  const fresh = rv.readLedger(null);
  fresh.cleared_at = 100;
  out.appended = [
    rv.appendRecords(fresh, [rec(1, 99), rec(2, 100, "console:a"), rec(3, 101)]),
    rv.appendRecords(fresh, [rec(4, 102, "console:a"), rec(6, 102, "", "turn>constructor"), rec(7, 102, "", "turn>private_name"), rec(8, 102, "", "turn>__proto__"), null, { s: 102 }, rec(5, 103, "console:b"), rec(9, 104, "telegram:42")]),
    fresh.seq,
  ].join(" ");
  rv.fitLedger(fresh, 3);
  out.capped = JSON.stringify(fresh);
  const big = rv.readLedger(null);
  for (let n = 0; n < 500; n++) rv.appendRecords(big, [rec(n, 1000 + n)]);
  big.frozen = { name: "rearview-20261228-0105.txt", at: "2026-12-28T01:05Z", count: 500, total: 500, partial: false, text: rv.freezeText(big.rows) };
  const sizeWithFrozen = rv.fitLedger(big, 10000, 60000);
  const keptFrozen = Boolean(big.frozen) && big.rows.length === 500;
  const sizeTight = rv.fitLedger(big, 10000, 20000);
  out.budget = [keptFrozen, sizeWithFrozen <= 60000, Boolean(big.frozen), sizeTight <= 20000, big.rows.length < 500 && big.rows.length > 100, big.rows.length === big.sx.length, big.total === big.rows.length, big.rows[big.rows.length - 1].indexOf("rv_00000499") > 0, big.seq].join(" ");

  // The counts remove nothing, whatever the size; a freeze removes nothing and always answers.
  const bytes = (text) => text.length + 2 * (text.split("\u2713").length - 1);
  const over = rv.readLedger(null);
  for (let n = 0; n < 300; n++) rv.appendRecords(over, [rec(n, 1000 + n, n % 2 ? "console:a" : "")]);
  over.view = { mark: "\u2713", waypoint: "read" };
  const rowsBefore = JSON.stringify([over.rows, over.sx, over.sessions]);
  rv.computeCounts(over);
  const base = bytes(JSON.stringify(over));
  out.counts = [JSON.stringify([over.rows, over.sx, over.sessions]) === rowsBefore, over.total, over.by_mark.ok, over.view.matched, over.seq, base > 12000].join(" ");
  const lineCost = bytes(over.rows[0]) + 2;
  const freeze = (budget) => {
    const f = rv.freezeLedger(over, at, budget);
    const size = bytes(JSON.stringify(over));
    return [f === over.frozen, f.name, f.at, f.count, f.total, f.partial, f.text === rv.freezeText(over.rows.slice(300 - f.count)), JSON.stringify([over.rows, over.sx, over.sessions]) === rowsBefore,
      budget ? size <= Math.max(budget, base + 256) : size <= rv.__test__.STATE_BUDGET].join(" ");
  };
  out.freeze_all = freeze(0);
  out.freeze_some = freeze(base + 258 + 10 * lineCost + lineCost - 1);
  out.freeze_none = freeze(base);
  out.freeze_none_text = JSON.stringify(over.frozen.text);
  // Fitting is what removes: here to a budget under the ledger's own size.
  rv.fitLedger(over, 10000, 12000);
  out.fit_removes = [over.rows.length < 300, Boolean(over.frozen), over.seq, over.total === over.rows.length].join(" ");

  // A public line, word by word.
  const head = "2026-12-28T01:05Z  rv_a1b2c3d4  ";
  const lineCases = [
    ["plain", head + "turn>read>bash!  !"], ["unsure", head + "agent?  ?"], ["all25", head + rv.__test__.WAYPOINTS.join(">") + "  \u2713"],
    ["constructor", head + "turn>constructor  !"], ["proto", head + "turn>__proto__  !"], ["private", head + "turn>private_name  !"],
    ["tostring", head + "turn>toString  !"], ["valueof", head + "valueOf  ?"], ["prefix", head + "turn>rea  ?"], ["two_marks", head + "turn>read?!  !"],
    ["empty_word", head + "turn>>read  ?"], ["lead", head + ">turn  ?"], ["trail", head + "turn>  ?"], ["only_mark", head + "?  ?"], ["no_chain", head + "  ?"],
    ["26", head + rv.__test__.WAYPOINTS.concat(["turn"]).join(">") + "  ?"], ["upper", head + "TURN  ?"], ["space", head + "turn >read  ?"],
    ["seconds", "2026-12-28T01:05:07Z  rv_a1b2c3d4  turn  ?"], ["month", "2026-13-28T01:05Z  rv_a1b2c3d4  turn  ?"], ["hour", "2026-12-28T24:05Z  rv_a1b2c3d4  turn  ?"],
    ["minute", "2026-12-28T01:60Z  rv_a1b2c3d4  turn  ?"], ["id_upper", "2026-12-28T01:05Z  rv_A1B2C3D4  turn  ?"], ["id_short", "2026-12-28T01:05Z  rv_a1b2c3  turn  ?"],
    ["mark", head + "turn  x"], ["marks", head + "turn  ?!"], ["no_mark", head + "turn  "], ["extra", head + "turn  ?  console:t1"], ["newline", head + "turn  ?\nsecret"],
    ["object", { toString() { return head + "turn  ?"; } }], ["null", null],
  ];
  out.public_lines = lineCases.filter((c) => rv.isPublicRow(c[1])).map((c) => c[0]).join(" ");
  out.frozen = rv.freezeText([
    "2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!  !",
    "2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!  !  console:t1",
    "2026-12-28T01:05Z  rv_a1b2c3d4  turn>/home/alice  !",
    "2026-12-28T01:05Z  rv_a1b2c3d4  turn>constructor  !",
    "2026-12-28T01:05Z  rv_a1b2c3d4  turn>__proto__  !",
    "2026-12-28T01:05Z  rv_a1b2c3d4  turn>private_name  !",
    "2026-12-28T01:05Z  rv_a1b2c3d4  private_name  ?",
    "2026-12-28T01:05:07Z  rv_a1b2c3d4  turn  ?",
    "2026-12-28T01:05Z  rv_A1B2C3D4  turn  ?",
    "2026-12-28T01:05Z  rv_a1b2c3d4  turn  ?\nsecret",
    "2026-12-28T01:06Z  rv_00000002  agent?  ?",
    { toString() { return "2026-12-28T01:05Z  rv_a1b2c3d4  turn  ?"; } },
  ]);
  out.frozen_empty = JSON.stringify(rv.freezeText([]));
  out.matches = ["!", "?", "\u2713"].map((mark) => rv.rowMatches("2026-12-28T01:05Z  rv_a1b2c3d4  turn>read?>bash!  !", { mark })).concat(
    ["read", "bash", "turn", "rea", "edit"].map((waypoint) => rv.rowMatches("2026-12-28T01:05Z  rv_a1b2c3d4  turn>read?>bash!  !", { waypoint }))).join(" ");
  return "RESULTS " + JSON.stringify(out);
}
`

func TestRearviewModuleUnits(t *testing.T) {
	ctx := context.Background()
	module, err := os.ReadFile(filepath.Join(rearviewRoot(t), "hooks.js"))
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "rvunit")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "rvunit",
  "hooks": { "hooks": { "UserPromptSubmit": [{ "hooks": [{ "type": "js", "entry": "unit.js", "export": "unit" }] }] } }
}`)
	writeFile(t, filepath.Join(src, "hooks.js"), string(module))
	writeFile(t, filepath.Join(src, "unit.js"), rearviewUnitModule)
	state := t.TempDir()
	if _, err := NewStore(state).Install(ctx, InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	logger := slog.New(slog.NewTextHandler(&logged, nil))
	notes := For(state).Begin(logger, "console:unit", t.TempDir()).PromptContext(ctx, "run")
	if len(notes) != 1 {
		t.Fatalf("the unit module answered %d notes, want its results: %v\n%s", len(notes), notes, logged.String())
	}
	var got struct {
		Names            map[string]*string `json:"names"`
		Vocabulary       string             `json:"vocabulary"`
		Marks            string             `json:"marks"`
		Monotonic        string             `json:"monotonic"`
		MonotonicChanged string             `json:"monotonic_changed"`
		Closes           map[string]string  `json:"closes"`
		Widest           int                `json:"widest"`
		Minute           string             `json:"minute"`
		FreezeName       string             `json:"freeze_name"`
		Entry            string             `json:"entry"`
		EntryBadSession  string             `json:"entry_bad_session"`
		Row              string             `json:"row"`
		StoreRead        string             `json:"store_read"`
		Swept            string             `json:"swept"`
		StillOpen        string             `json:"still_open"`
		NotYet           int                `json:"not_yet"`
		Then             string             `json:"then"`
		Events           string             `json:"events"`
		EventsStore      string             `json:"events_store"`
		EventsClosed     string             `json:"events_closed"`
		SweepMany        string             `json:"sweep_many"`
		LedgerRead       string             `json:"ledger_read"`
		LedgerReadBad    string             `json:"ledger_read_hostile"`
		LedgerReadFrozen string             `json:"ledger_read_frozen"`
		Counts           string             `json:"counts"`
		FreezeAll        string             `json:"freeze_all"`
		FreezeSome       string             `json:"freeze_some"`
		FreezeNone       string             `json:"freeze_none"`
		FreezeNoneText   string             `json:"freeze_none_text"`
		FitRemoves       string             `json:"fit_removes"`
		PublicLines      string             `json:"public_lines"`
		Appended         string             `json:"appended"`
		Capped           string             `json:"capped"`
		Budget           string             `json:"budget"`
		Frozen           string             `json:"frozen"`
		FrozenEmpty      string             `json:"frozen_empty"`
		Matches          string             `json:"matches"`
	}
	_, body, _ := strings.Cut(notes[0], "RESULTS ")
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("unit results: %v\n%s", err, notes[0])
	}

	t.Run("vocabulary", func(t *testing.T) {
		if got.Vocabulary != strings.Join(rearviewWaypoints, " ") || len(rearviewWaypoints) != 25 {
			t.Fatalf("vocabulary = %q", got.Vocabulary)
		}
		if got.Marks != "✓ ? !" {
			t.Fatalf("marks = %q", got.Marks)
		}
	})

	t.Run("tool names collapse to the vocabulary or are dropped", func(t *testing.T) {
		want := map[string]string{
			`"Bash"`: "bash", `"bash"`: "bash", `"PowerShell"`: "powershell", `"powershell"`: "powershell",
			`"Read"`: "read", `"read_file"`: "read", `"Edit"`: "edit", `"MultiEdit"`: "edit",
			`"Write"`: "write", `"write_file"`: "write", `"Glob"`: "glob", `"Grep"`: "grep",
			`"Task"`: "task", `"spawn"`: "task", `"Skill"`: "skill", `"skill_install"`: "skill",
			`"WebSearch"`: "websearch", `"web_search"`: "websearch", `"WebFetch"`: "webfetch", `"url_fetch"`: "url_fetch",
			`"codemode"`: "codemode", `"image_generate"`: "image", `"image_edit"`: "image",
			`"todo_update"`: "todo", `"TodoWrite"`: "todo", `"contacts_list"`: "contacts", `"contacts_send"`: "contacts",
			`"job_list"`: "job", `"job_manage"`: "job",
			`"mcp_notes__add"`: "mcp", `"mcp__notes__add"`: "mcp", `"MCP_X__Y"`: "mcp",
			`"plugin_foo__bar"`: "plugin_tool", `"plugin_foo"`: "plugin_tool",
			`"plan_create"`: "tool", `"channel_post"`: "tool", `"tool_search"`: "tool",
		}
		dropped := []string{
			`"__proto__"`, `"constructor"`, `"prototype"`, `"toString"`, `"valueOf"`, `"hasOwnProperty"`, `"__defineGetter__"`,
			`""`, `"mcp_"`, `"plugin_"`, `"mcp"`, `"plugin"`, `"evil_tool"`, `"bash "`, `" bash"`,
			// A tool cannot pass itself off as a root or a reserved word.
			`"turn"`, `"agent"`, `"coder"`, `"provider"`, `"reference"`, `"tool"`,
			"null", "undefined", "number", "object", "array",
			// A name longer than any tool's is not looked at.
			"long",
		}
		if len(got.Names) != len(want)+len(dropped) {
			t.Errorf("%d names came back, %d were checked", len(got.Names), len(want)+len(dropped))
		}
		for name, word := range want {
			if g := got.Names[name]; g == nil || *g != word {
				t.Errorf("mapWaypoint(%s) = %v, want %q", name, deref(g), word)
			}
		}
		for _, name := range dropped {
			g, ok := got.Names[name]
			if !ok || g != nil {
				t.Errorf("mapWaypoint(%s) = %v, want it dropped", name, deref(g))
			}
		}
	})

	checks := []struct{ name, got, want string }{
		{"a mark only gets worse", got.Monotonic, "turn>bash!>read?>edit!>glob !"},
		{"which visits changed the chain", got.MonotonicChanged, "true false true true false true true false true false false false"},
		{"close done", got.Closes["done"], "turn? ? | agent>read>bash? ? | coder>bash! !"},
		{"close error", got.Closes["error"], "turn>provider! ! | agent>read>bash?>provider! ! | coder>bash!>provider! !"},
		{"close waiting", got.Closes["waiting"], "turn? ? | agent?>read>bash? ? | coder?>bash! !"},
		{"close cancelled", got.Closes["cancelled"], "turn? ? | agent?>read>bash? ? | coder?>bash! !"},
		{"close stale", got.Closes["stale"], "turn? ? | agent?>read>bash? ? | coder?>bash! !"},
		{"time to the minute", got.Minute, "2026-12-28T01:05Z"},
		{"frozen file name", got.FreezeName, "rearview-20261228-0105.txt"},
		{"entry", got.Entry, `{"i":"rv_a1b2c3d4","t":"2026-12-28T01:05Z","c":"turn?","m":"?","x":{"session":"console:t1"}}`},
		{"entry without a Console session", got.EntryBadSession, `{"i":"rv_a1b2c3d4","t":"2026-12-28T01:05Z","c":"turn?","m":"?"}`},
		{"public row", got.Row, "2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!  !"},
		// Only chains in the right shape are read back; words outside the vocabulary, notes, a
		// session that is not a Console topic, the unknown key and the closed entries an older
		// version kept ("recent") are gone.
		{"store read", got.StoreRead, `{"v":1,"salt":"00112233","open":{"m_aaaaaaaaaaaaaaaaaaaaaa":{"i":"rv_0000000a","s":1000,"w":[["turn",-1,0],["bash",2,0],["read",0,0]]},"m_bbbbbbbbbbbbbbbbbbbbbb":{"i":"rv_0000000b","s":3601000,"w":[["turn",-1,0]]},"a_cccccccccccccccccccccc":{"i":"rv_0000000c","s":2000,"w":[["agent",-1,0],["read",0,1]]},"m_dddddddddddddddddddddd":{"i":"rv_0000000d","s":3000,"w":[["turn",-1,0],["grep",1,0]]}}}`},
		{"stale sweep closes with ?, keeps !", got.Swept, "1970-01-01T01:00Z  rv_0000000a  turn?>bash!>read  !"},
		{"open after the sweep", got.StillOpen, "m_bbbbbbbbbbbbbbbbbbbbbb a_cccccccccccccccccccccc m_dddddddddddddddddddddd"},
		{"an hour exactly is not stale: only the two older go", fmt.Sprint(got.NotYet), "2"},
		{"a millisecond later it is", got.Then, "1970-01-01T02:00Z  rv_0000000b  turn?  ?"},
		{"events", got.Events, " /  /  /  /  /  /  /  / turn?>bash! ! /  /  / agent>read? ? / turn? ? / coder? ?"},
		{"a closed chain is a start and an entry, the entry with a Console session", got.EventsClosed, `e,s {"i":"rv_00000005","t":"1970-01-01T00:00Z","c":"coder?","m":"?","x":{"session":"console:t7"}}`},
		{"a sweep of 20 chains gives 20 records and 20 rows", got.SweepMany, "20 true 0 20 20 20 true"},
		{"ledger read", got.LedgerRead, `{"v":1,"rows":["2026-12-28T01:05Z  rv_00000001  turn  ?"],"sx":[0],"sessions":[""],"cap":10000,"cleared_at":100,"seq":1}`},
		{"ledger read keeps only public lines", got.LedgerReadBad, `{"v":1,"rows":["2026-12-28T01:05Z  rv_00000002  turn>read  ✓","2026-12-28T01:05Z  rv_00000004  agent?  ?"],"sx":[2,0],"sessions":["","console:a","console:b"],"cap":10000,"cleared_at":0,"seq":9,"view":{"mark":"!"}}`},
		{"ledger read keeps a frozen text of public lines, with its own count", got.LedgerReadFrozen, `{"v":1,"rows":["2026-12-28T01:05Z  rv_00000002  turn>read  ✓"],"sx":[0],"sessions":[""],"cap":10000,"cleared_at":0,"seq":2,"ack":{"count":2,"at":"2026-12-28T01:05Z","total":4,"seq":2},"frozen":{"name":"rearview-20261228-0105.txt","at":"2026-12-28T01:05Z","count":1,"total":1,"partial":false,"text":"2026-12-28T01:05Z  rv_00000002  turn>read  ✓\n"}}`},
		// The last of them names a session that is not a Console topic: the entry is kept, without it.
		{"append skips entries from before a clear and entries that are not public", got.Appended, "2 3 5"},
		{"counts remove nothing", got.Counts, "true 300 300 300 300 true"},
		{"freeze of all", got.FreezeAll, "true rearview-20261228-0105.txt 2026-12-28T01:05Z 300 300 false true true true"},
		{"freeze of the newest that fit", got.FreezeSome, "true rearview-20261228-0105.txt 2026-12-28T01:05Z 10 300 true true true true"},
		{"freeze with no room still answers", got.FreezeNone, "true rearview-20261228-0105.txt 2026-12-28T01:05Z 0 300 true true true true"},
		{"freeze with no room: empty text", got.FreezeNoneText, `""`},
		{"fitting removes the frozen text, then the oldest; seq stays", got.FitRemoves, "true false 300 true"},
		{"public lines", got.PublicLines, "plain unsure all25"},
		{"cap drops the oldest", got.Capped, `{"v":1,"rows":["2026-12-28T01:05Z  rv_00000004  turn>read  ✓","2026-12-28T01:05Z  rv_00000005  turn>read  ✓","2026-12-28T01:05Z  rv_00000009  turn>read  ✓"],"sx":[1,2,0],"sessions":["","console:a","console:b"],"cap":3,"cleared_at":100,"seq":5,"total":3,"by_mark":{"ok":3,"unconfirmed":0,"failed":0}}`},
		{"byte budget", got.Budget, "true true false true true true true true 500"},
		{"frozen text passes public lines only", got.Frozen, "2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!  !\n2026-12-28T01:06Z  rv_00000002  agent?  ?\n"},
		{"frozen text of nothing", got.FrozenEmpty, `""`},
		{"row filter", got.Matches, "true false false true true true false false"},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("got  %s\nwant %s", c.got, c.want)
			}
		})
	}

	t.Run("events keep nothing of their input", func(t *testing.T) {
		for _, secret := range []string{"SECRET", "next", "s1", "startup"} {
			if strings.Contains(got.EventsStore, secret) {
				t.Errorf("%q is in the store after the events: %s", secret, got.EventsStore)
			}
		}
		// Every chain closed: the store is back to its salt.
		if !regexp.MustCompile(`^\{"v":1,"salt":"[0-9a-f]+","open":\{\}\}$`).MatchString(got.EventsStore) {
			t.Errorf("the store after the events = %s", got.EventsStore)
		}
	})
}

func deref(s *string) string {
	if s == nil {
		return "<dropped>"
	}
	return *s
}
