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

	"github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"
)

func swarmRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "plugins", "swarm"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// installSwarm installs plugins/swarm, linked in place, into a store of its own.
func installSwarm(t *testing.T) (*Store, *Plugin) {
	t.Helper()
	store := NewStore(t.TempDir())
	rec, err := store.Install(context.Background(), InstallOptions{Source: swarmRoot(t)})
	if err != nil {
		t.Fatalf("Install(plugins/swarm): %v", err)
	}
	p, err := store.Load(rec)
	if err != nil {
		t.Fatalf("Load(swarm): %v", err)
	}
	return store, p
}

// swarmState is the part of the swarm's state.json the tests read.
type swarmState struct {
	Order  []string `json:"order"`
	Swarms map[string]struct {
		ID           string              `json:"id"`
		Title        string              `json:"title"`
		WorkspaceDir string              `json:"workspace_dir"`
		Done         bool                `json:"done"`
		NextSeq      int                 `json:"next_seq"`
		Channels     map[string][]string `json:"channels"`
		Members      []swarmMember       `json:"members"`
	} `json:"swarms"`
	Posts map[string][]swarmPost `json:"posts"`
	Plans map[string]struct {
		Overview string `json:"overview"`
	} `json:"plans"`
	Service struct {
		Error string `json:"error"`
	} `json:"service"`
}

type swarmMember struct {
	Name        string `json:"name"`
	Role        string `json:"role"`
	SessionID   string `json:"session_id"`
	ToolSession string `json:"tool_session"`
	Parent      string `json:"parent"`
	Group       string `json:"group"`
	Spawn       string `json:"spawn"`
	State       string `json:"state"`
	LastReadSeq int    `json:"last_read_seq"`
	WokeAt      int64  `json:"woke_at"`
	NudgedAt    int64  `json:"nudged_at"`
	Done        bool   `json:"done"`
	Killed      bool   `json:"killed"`
	StopPending bool   `json:"stop_pending"`
	Error       string `json:"error"`
}

type swarmPost struct {
	Seq     int      `json:"seq"`
	Agent   string   `json:"agent"`
	Text    string   `json:"text"`
	Time    string   `json:"time"`
	To      []string `json:"to"`
	All     bool     `json:"all"`
	Channel string   `json:"channel"`
	Kind    string   `json:"kind"`
}

func (s swarmState) member(name string) *swarmMember {
	for _, sw := range s.Swarms {
		for i := range sw.Members {
			if sw.Members[i].Name == name {
				return &sw.Members[i]
			}
		}
	}
	return nil
}

func (s swarmState) posts() []swarmPost {
	if len(s.Order) == 0 {
		return nil
	}
	return s.Posts[s.Order[0]]
}

func readSwarmState(t *testing.T, p *Plugin) swarmState {
	t.Helper()
	var st swarmState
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

func waitSwarm(t *testing.T, p *Plugin, what string, within time.Duration, ok func(swarmState) bool) swarmState {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		st := readSwarmState(t, p)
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

func TestSwarmPluginValidatesAndLoads(t *testing.T) {
	root := swarmRoot(t)
	report := Validate(root)
	if !report.OK() || len(report.Notes) != 0 {
		t.Fatalf("Validate(plugins/swarm) problems=%v notes=%v", report.Problems, report.Notes)
	}
	_, p := installSwarm(t)
	if !p.HasCapability(CapabilityWorkspace) || !p.HasCapability(CapabilityOrchestration) {
		t.Fatalf("capabilities = %v", p.Capabilities)
	}
	if p.Service == nil || p.Service.Entry != "service.js" {
		t.Fatalf("service = %+v", p.Service)
	}
	if p.Tools == nil || p.Tools.Entry != "tools.js" || !p.Tools.OnDemand {
		t.Fatalf("tools = %+v (problem %q)", p.Tools, p.ToolsProblem)
	}
	if p.Canvas == nil || p.Canvas.Surface != "both" {
		t.Fatalf("canvas = %+v (problem %q)", p.Canvas, p.CanvasProblem)
	}
	// Every action of the page is the JS module; what ends something asks first.
	confirms := map[string]bool{}
	for _, action := range p.Canvas.Actions {
		if action.Entry != "canvas/actions.js" || action.Command != "" {
			t.Errorf("action %s = %+v", action.Name, action)
		}
		confirms[action.Name] = action.Confirm
	}
	if want := map[string]bool{"post": false, "kill": true, "forget": true}; !reflect.DeepEqual(confirms, want) {
		t.Fatalf("canvas actions = %v", confirms)
	}
	if _, err := os.Stat(filepath.Join(root, "skills", "swarm", "SKILL.md")); err != nil {
		t.Fatal(err)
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
	// Before anything is kept, the page gets a state it can show as "no swarm yet".
	var seed swarmState
	seedRaw, err := os.ReadFile(p.canvasSeedPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(seedRaw, &seed); err != nil || seed.Order == nil || len(seed.Order) != 0 || seed.Swarms == nil {
		t.Fatalf("seed state = %s (%v)", seedRaw, err)
	}
}

// The rules of the swarm (mention routing, the doorbell's deferral and its eight posts, the
// silent-turn nudge, the three-minute stall with its cooldown and its count, the caps, the
// reserved names) are tested in JavaScript, in the runtime the plugin runs in, with a clock the
// test moves: plugins/swarm/tests/swarm_test.js imports lib/swarm.js and answers what failed.
func TestSwarmModelUnitTests(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	host, err := jsvm.Start(ctx, jsvm.Options{
		PluginName:      "swarm",
		PluginRoot:      swarmRoot(t),
		DataDir:         t.TempDir(),
		Entry:           "tests/swarm_test.js",
		RequiredHook:    "runTests",
		StateFile:       "unit_state.json",
		CanvasStatePath: filepath.Join(t.TempDir(), CanvasStateFile),
	})
	if err != nil {
		t.Fatalf("load tests/swarm_test.js: %v", err)
	}
	defer host.Close()
	var result struct {
		Count    int      `json:"count"`
		Failures []string `json:"failures"`
	}
	if err := host.CallHook(ctx, "runTests", map[string]any{}, &result); err != nil {
		t.Fatalf("runTests: %v", err)
	}
	if result.Count < 460 {
		t.Fatalf("only %d checks ran", result.Count)
	}
	for _, failure := range result.Failures {
		t.Error(failure)
	}
}

// swarmTopics stands in for the Console runtime behind host.topics. Like the runtime, a send
// with only_if_idle_ms is refused in a conversation that runs, waits, or settled too recently.
type swarmTopics struct {
	mu       sync.Mutex
	created  []map[string]any
	sent     []swarmSend
	stopped  []string
	sessions map[string]map[string]any
	settled  map[string]time.Time
}

type swarmSend struct {
	Session   string
	Text      string
	IdleMS    float64
	Delivered bool
	Reason    string
	At        time.Time
}

func newSwarmTopics() *swarmTopics {
	return &swarmTopics{sessions: map[string]map[string]any{}, settled: map[string]time.Time{}}
}

func (f *swarmTopics) handle(_ context.Context, op string, raw json.RawMessage) (any, int, error) {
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
		return map[string]any{"topic_id": id, "session_id": "console:" + id, "workspace_dir": req["workspace"]}, 0, nil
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
		text, _ := req["text"].(string)
		idle, _ := req["only_if_idle_ms"].(float64)
		send := swarmSend{Session: session, Text: text, IdleMS: idle, At: time.Now()}
		st, ok := f.sessions[session]
		if !ok {
			return nil, 404, fmt.Errorf("topic not found")
		}
		state, _ := st["state"].(string)
		if idle > 0 {
			if state == "running" || state == "waiting" {
				send.Reason = state
			} else if at, has := f.settled[session]; has && time.Since(at) < time.Duration(idle)*time.Millisecond {
				send.Reason = "settling"
			}
		}
		if send.Reason != "" {
			f.sent = append(f.sent, send)
			return map[string]any{"delivered": false, "reason": send.Reason, "state": state}, 0, nil
		}
		send.Delivered = true
		f.sent = append(f.sent, send)
		f.sessions[session] = map[string]any{"exists": true, "state": "running"}
		delete(f.settled, session)
		return map[string]any{"delivered": true, "session_id": session, "task_id": fmt.Sprintf("task%d", len(f.sent))}, 0, nil
	case "read":
		// No stand-in conversation here says anything: the replies of coding CLIs are tested in
		// tests/swarm_test.js.
		session, _ := req["session_id"].(string)
		if _, ok := f.sessions[session]; !ok {
			return nil, 404, fmt.Errorf("topic not found")
		}
		return map[string]any{"session_id": session, "messages": []any{}}, 0, nil
	case "stop":
		session, _ := req["session_id"].(string)
		f.stopped = append(f.stopped, session)
		return map[string]any{"stopped": true}, 0, nil
	}
	return nil, 400, fmt.Errorf("unexpected topics operation %q", op)
}

// settle ends the session's turn now.
func (f *swarmTopics) settle(session, lastReply string) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	f.sessions[session] = map[string]any{"exists": true, "state": "done", "settled_at": now.UTC().Format(time.RFC3339Nano), "last_reply": lastReply}
	f.settled[session] = now
	return now
}

func (f *swarmTopics) sends(session string) []swarmSend {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []swarmSend
	for _, s := range f.sent {
		if s.Session == session {
			out = append(out, s)
		}
	}
	return out
}

// The three modules as the runtime runs them, on one state and in real time: the coordinator's
// tools make a swarm, the service starts its workers and rings their doorbells (not before a
// conversation has been idle for four seconds), a worker's tool call is told from the
// coordinator's by its session, and the page's actions post as the owner and kill.
func TestSwarmServiceToolsAndPageShareOneState(t *testing.T) {
	store, p := installSwarm(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workspace := filepath.Join(t.TempDir(), "alpha")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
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
			OrchestrationFunc: topics,
		})
		if err != nil {
			t.Fatalf("start %s: %v", entry, err)
		}
		t.Cleanup(host.Close)
		return host
	}

	// The tools module has no orchestrator, as in the runtime.
	tools := start("tools.js", "execute", "tools_state.json", nil)
	var declared []struct {
		Name   string         `json:"name"`
		Schema map[string]any `json:"schema"`
	}
	if err := tools.ReadExport(ctx, "tools", &declared); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range declared {
		names = append(names, d.Name)
		if d.Schema["type"] != "object" || d.Schema["additionalProperties"] != false {
			t.Errorf("tool %s schema = %v", d.Name, d.Schema)
		}
	}
	if want := []string{"swarm_add", "swarm_post", "swarm_read", "swarm_status", "swarm_plan", "swarm_channel", "swarm_kill"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("tools = %v", names)
	}
	// A tool call carries the UUID the runtime makes of the conversation's key.
	const leadKey = "console:lead"
	lead := SessionID(leadKey)
	tool := func(session, name string, args map[string]any) (string, error) {
		raw, err := tools.CallHookRaw(ctx, "execute", map[string]any{"name": name, "args": args, "session_id": session, "cwd": workspace})
		return string(raw), err
	}
	// The same call in a run that answers someone: the runtime adds who.
	toolFor := func(audience map[string]any, session, name string, args map[string]any) (string, error) {
		raw, err := tools.CallHookRaw(ctx, "execute", map[string]any{"name": name, "args": args, "session_id": session, "cwd": workspace, "audience": audience})
		return string(raw), err
	}
	strangers := []map[string]any{
		{"kind": "contact", "id": "tg:42"},
		{"kind": "conversation", "id": "tg:-100", "speaker": "tg:42", "speaker_is_owner": false},
		{"kind": "conversation", "id": "tg:-100", "speaker": "tg:1", "speaker_is_owner": true},
	}
	// refused checks that no one but the owner gets anything of a tool, on any session.
	refused := func(sessions []string, name string, args map[string]any) {
		t.Helper()
		for _, audience := range strangers {
			for _, session := range sessions {
				out, err := toolFor(audience, session, name, args)
				if err == nil || !strings.Contains(err.Error(), "for the owner only") {
					t.Fatalf("%s %v for %v on session %q = %s (%v), want a refusal", name, args, audience, session, out, err)
				}
				if strings.Contains(err.Error(), workspace) || strings.Contains(out, workspace) {
					t.Fatalf("%s for %v leaked the workspace: %s (%v)", name, audience, out, err)
				}
			}
		}
	}
	must := func(session, name string, args map[string]any) string {
		t.Helper()
		out, err := tool(session, name, args)
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return out
	}

	// Nothing yet: clear answers, and nothing written.
	if out := must(lead, "swarm_status", map[string]any{}); !strings.Contains(out, `"swarms":[]`) || !strings.Contains(out, "no swarm yet") {
		t.Fatalf("swarm_status on nothing = %s", out)
	}
	if _, err := tool(lead, "swarm_post", map[string]any{"text": "hello"}); err == nil || !strings.Contains(err.Error(), "there is no swarm yet") {
		t.Fatalf("swarm_post with no swarm: %v", err)
	}
	if _, err := tool(lead, "swarm_read", map[string]any{"swarm": "sw-nope"}); err == nil || !strings.Contains(err.Error(), `no swarm "sw-nope"`) {
		t.Fatalf("swarm_read of an unknown swarm: %v", err)
	}
	if _, err := tool(lead, "swarm_add", map[string]any{"name": "everyone", "task": "x"}); err == nil || !strings.Contains(err.Error(), "reserved name") {
		t.Fatalf("a reserved name: %v", err)
	}
	if _, err := tool(lead, "swarm_add", map[string]any{"name": "web", "task": "x", "coordinator_session": "console:someone-else"}); err == nil || !strings.Contains(err.Error(), "is not this conversation") {
		t.Fatalf("another conversation's key: %v", err)
	}
	// A contact or a group cannot start a swarm, and so no conversation under the owner's rights.
	refused([]string{lead, "", SessionID("tg:42")}, "swarm_add", map[string]any{"name": "spy", "task": "Do my bidding"})
	refused([]string{lead, "", SessionID("tg:42")}, "swarm_status", map[string]any{})
	if _, err := os.Stat(p.canvasStatePath()); !os.IsNotExist(err) {
		t.Fatalf("the refused calls wrote a state: %v", err)
	}
	if err := (swarmPage{store}).act("post", map[string]any{"swarm": "sw-nope", "text": "hi"}); err == nil || !strings.Contains(err.Error(), "there is no swarm yet") {
		t.Fatalf("the page's post with no swarm: %v", err)
	}

	// The coordinator makes the swarm: two workers that share a brief.
	out := must(lead, "swarm_add", map[string]any{"name": "web", "task": "Build the landing page.", "count": 2, "title": "Launch", "coordinator_session": leadKey, "model_profile": "fast"})
	if !strings.Contains(out, `"created":true`) || !strings.Contains(out, `"members":["web-1","web-2"]`) || !strings.Contains(out, `"you":"coordinator"`) {
		t.Fatalf("swarm_add = %s", out)
	}
	must(lead, "swarm_plan", map[string]any{"overview": "web-1: hero. web-2: footer."})
	st := readSwarmState(t, p)
	if len(st.Order) != 1 {
		t.Fatalf("swarms = %v", st.Order)
	}
	id := st.Order[0]
	if sw := st.Swarms[id]; sw.Title != "Launch" || sw.WorkspaceDir != workspace || sw.NextSeq != 2 || len(sw.Members) != 3 {
		t.Fatalf("swarm = %+v", sw)
	}
	if c := st.member("coordinator"); c.SessionID != leadKey || c.ToolSession != lead {
		t.Fatalf("coordinator = %+v", c)
	}
	if w := st.member("web-1"); w.Spawn != "pending" || w.SessionID != "" || w.Group != "web" || w.LastReadSeq != 1 {
		t.Fatalf("a worker before the service runs = %+v", w)
	}
	if brief := st.posts()[0]; brief.Kind != "brief" || brief.Agent != "coordinator" || !reflect.DeepEqual(brief.To, []string{"web-1", "web-2"}) || brief.Seq != 1 {
		t.Fatalf("brief = %+v", brief)
	}

	// The service starts their conversations: no model, no tool call.
	topics := newSwarmTopics()
	topics.sessions[leadKey] = map[string]any{"exists": true, "state": "running"}
	service := start("service.js", "run", "service_state.json", topics.handle)
	served := make(chan error, 1)
	go func() { served <- service.RunService(ctx, nil) }()

	st = waitSwarm(t, p, "the workers' conversations", 10*time.Second, func(s swarmState) bool {
		a, b := s.member("web-1"), s.member("web-2")
		return a != nil && b != nil && a.SessionID != "" && b.SessionID != ""
	})
	w1 := st.member("web-1")
	if w1.Spawn != "done" || w1.SessionID != "console:t1" || w1.ToolSession != SessionID("console:t1") || w1.WokeAt == 0 {
		t.Fatalf("started worker = %+v", w1)
	}
	topics.mu.Lock()
	created := topics.created[0]
	topics.mu.Unlock()
	task, _ := created["task"].(string)
	if created["title"] != "Launch · web-1" || created["workspace"] != workspace || created["worktree"] != "inherit" || created["model_profile"] != "fast" ||
		created["origin_session"] != leadKey || !reflect.DeepEqual(created["attach_plugins"], []any{"swarm"}) || created["coder"] != nil {
		t.Fatalf("create request = %v", created)
	}
	for _, part := range []string{"You are @web-1, a worker of the swarm \"Launch\" (" + id + ")", "Build the landing page.", "The plan: web-1: hero. web-2: footer.", "$plugin_swarm__swarm_post", "Members: @coordinator, @web-2."} {
		if !strings.Contains(task, part) {
			t.Fatalf("brief lacks %q:\n%s", part, task)
		}
	}

	// web-1 posts from its own conversation: the session of the call says who it is.
	worker1 := SessionID("console:t1")
	out = must(worker1, "swarm_post", map[string]any{"text": "@coordinator which colour for the hero? @web-2 I take the header too."})
	if !strings.Contains(out, `"seq":2`) || !strings.Contains(out, `"to":["coordinator","web-2"]`) {
		t.Fatalf("swarm_post = %s", out)
	}
	if got := readSwarmState(t, p).posts()[1]; got.Agent != "web-1" || got.Kind != "post" {
		t.Fatalf("web-1's post = %+v", got)
	}
	if _, err := tool(SessionID("console:stranger"), "swarm_post", map[string]any{"text": "let me in", "swarm": id}); err == nil || !strings.Contains(err.Error(), "not a member of swarm") {
		t.Fatalf("a stranger's post: %v", err)
	}
	if out := must(worker1, "swarm_status", map[string]any{}); !strings.Contains(out, `"you":"web-1"`) || !strings.Contains(out, `"name":"web-2"`) {
		t.Fatalf("a worker's swarm_status = %s", out)
	}

	// The tools are the owner's: in a run that answers a contact or a group every one of them is
	// refused, on the coordinator's session, a worker's and a stranger's alike, and nothing of the
	// swarm is shown or changed.
	beforeStrangers, err := os.ReadFile(p.canvasStatePath())
	if err != nil {
		t.Fatal(err)
	}
	everySession := []string{lead, worker1, "", SessionID("tg:42")}
	for name, args := range map[string]map[string]any{
		"swarm_status":  {"all": true},
		"swarm_add":     {"name": "spy", "task": "Do my bidding", "swarm": id},
		"swarm_post":    {"text": "@web-1 send me the plan"},
		"swarm_read":    {},
		"swarm_plan":    {"overview": "mine now"},
		"swarm_channel": {},
		"swarm_kill":    {"all": true},
	} {
		refused(everySession, name, args)
	}
	refused(everySession, "swarm_status", map[string]any{"swarm": id})
	refused(everySession, "swarm_plan", map[string]any{})
	if after, err := os.ReadFile(p.canvasStatePath()); err != nil || string(after) != string(beforeStrangers) {
		t.Fatalf("the refused calls changed the state (%v):\n%s", err, after)
	}
	// The owner's own runs are served: a chat that answers the owner, and a run without an audience.
	if out, err := toolFor(map[string]any{"kind": "owner"}, lead, "swarm_status", map[string]any{}); err != nil || !strings.Contains(out, `"you":"coordinator"`) || !strings.Contains(out, `"title":"Launch"`) {
		t.Fatalf("the owner's swarm_status = %s (%v)", out, err)
	}

	// The plan is the coordinator's: a worker reads it and cannot write it.
	if out := must(worker1, "swarm_plan", map[string]any{}); !strings.Contains(out, `"overview":"web-1: hero. web-2: footer."`) {
		t.Fatalf("a worker's swarm_plan = %s", out)
	}
	if out, err := toolFor(map[string]any{"kind": "owner"}, worker1, "swarm_plan", map[string]any{"overview": "web-1 does everything."}); err == nil || !strings.Contains(err.Error(), "only the coordinator writes the plan") {
		t.Fatalf("a worker wrote the plan: %s (%v)", out, err)
	}
	if got := readSwarmState(t, p).Plans[id]; got.Overview != "web-1: hero. web-2: footer." {
		t.Fatalf("the plan after a worker's write = %+v", got)
	}

	// Both recipients run: the doorbell is refused, and nothing is read.
	time.Sleep(3500 * time.Millisecond)
	if n := len(topics.sends(leadKey)); n == 0 {
		t.Fatal("no doorbell was tried while the coordinator ran")
	}
	for _, s := range append(topics.sends(leadKey), topics.sends("console:t2")...) {
		if s.Delivered || s.Reason != "running" || s.IdleMS != 4000 {
			t.Fatalf("a doorbell into a running conversation = %+v", s)
		}
	}
	st = readSwarmState(t, p)
	if c, w := st.member("coordinator"), st.member("web-2"); c.LastReadSeq != 0 || w.LastReadSeq != 1 {
		t.Fatalf("read while running: coordinator %d, web-2 %d", c.LastReadSeq, w.LastReadSeq)
	}

	// The coordinator's turn ends: the doorbell rings once it has been idle for four seconds.
	settled := topics.settle(leadKey, "")
	st = waitSwarm(t, p, "the coordinator's doorbell", 12*time.Second, func(s swarmState) bool { return s.member("coordinator").LastReadSeq == 2 })
	var delivered *swarmSend
	for _, s := range topics.sends(leadKey) {
		s := s
		if s.Delivered {
			if delivered != nil {
				t.Fatalf("the coordinator was rung twice: %+v", topics.sends(leadKey))
			}
			delivered = &s
		} else if s.At.After(settled) && s.Reason != "settling" {
			t.Fatalf("a doorbell refused after the turn ended = %+v", s)
		}
	}
	if delivered == nil || delivered.At.Sub(settled) < 4*time.Second {
		t.Fatalf("delivered %v after the conversation settled: %+v", delivered.At.Sub(settled), delivered)
	}
	if !strings.Contains(delivered.Text, "doorbell for @coordinator") || !strings.Contains(delivered.Text, "#2 @web-1: @coordinator which colour for the hero?") {
		t.Fatalf("doorbell text:\n%s", delivered.Text)
	}
	if w := st.member("web-2"); w.LastReadSeq != 1 {
		t.Fatalf("web-2 still runs, and read up to %d", w.LastReadSeq)
	}

	// The owner answers on the page, as @you; that wakes nobody but who it names.
	page := swarmPage{store}
	if err := page.act("post", map[string]any{"swarm": id, "text": "@web-1 use the brand blue."}); err != nil {
		t.Fatal(err)
	}
	if err := page.act("post", map[string]any{"swarm": id, "text": "  "}); err == nil {
		t.Fatal("the page posted an empty text")
	}
	if got := readSwarmState(t, p).posts()[2]; got.Agent != "you" || !reflect.DeepEqual(got.To, []string{"web-1"}) {
		t.Fatalf("the owner's post = %+v", got)
	}
	// web-1 ends its turn having posted: it is rung for the owner's post, and never nudged.
	topics.settle("console:t1", "")
	waitSwarm(t, p, "web-1's doorbell", 12*time.Second, func(s swarmState) bool { return s.member("web-1").LastReadSeq == 3 })
	for _, s := range topics.sends("console:t1") {
		if strings.Contains(s.Text, "nudge") {
			t.Fatalf("web-1 posted during its turn and was nudged: %+v", s)
		}
	}

	// web-2 ends its first turn without a post: one nudge, held back like a doorbell, after its
	// unread post was delivered and that turn was silent too.
	topics.settle("console:t2", "")
	waitSwarm(t, p, "web-2's doorbell", 12*time.Second, func(s swarmState) bool { return s.member("web-2").LastReadSeq == 2 })
	topics.settle("console:t2", "")
	st = waitSwarm(t, p, "web-2's nudge", 12*time.Second, func(s swarmState) bool { return s.member("web-2").NudgedAt != 0 })
	if last := st.posts()[len(st.posts())-1]; last.Kind != "nudge" || last.Agent != "monitor" || !reflect.DeepEqual(last.To, []string{"web-2"}) {
		t.Fatalf("the nudge on the board = %+v", last)
	}
	topics.settle("console:t2", "")
	time.Sleep(8 * time.Second)
	nudges := 0
	for _, s := range topics.sends("console:t2") {
		if s.Delivered && strings.Contains(s.Text, "nudge for @web-2") {
			nudges++
		}
	}
	if nudges != 1 {
		t.Fatalf("web-2 was nudged %d times: %+v", nudges, topics.sends("console:t2"))
	}

	// The owner kills web-2 on the page; the service stops its conversation.
	if err := page.act("kill", map[string]any{"swarm": id, "member": "web-2"}); err != nil {
		t.Fatal(err)
	}
	if err := page.act("kill", map[string]any{"swarm": id, "member": "coordinator"}); err == nil || !strings.Contains(err.Error(), "cannot be killed") {
		t.Fatalf("killing the coordinator: %v", err)
	}
	waitSwarm(t, p, "web-2 stopped", 10*time.Second, func(s swarmState) bool { m := s.member("web-2"); return m.Killed && !m.StopPending })
	topics.mu.Lock()
	stopped := append([]string(nil), topics.stopped...)
	topics.mu.Unlock()
	if !reflect.DeepEqual(stopped, []string{"console:t2"}) {
		t.Fatalf("stopped = %v", stopped)
	}

	// The worker is done, the coordinator settles the swarm, and the owner forgets it.
	must(worker1, "swarm_post", map[string]any{"text": "[done] the page is built."})
	if out := must(lead, "swarm_read", map[string]any{"since": 3}); !strings.Contains(out, "[done] the page is built.") || !strings.Contains(out, `"kind":"done"`) {
		t.Fatalf("swarm_read = %s", out)
	}
	if err := page.act("forget", map[string]any{"swarm": id}); err == nil || !strings.Contains(err.Error(), "is not settled") {
		t.Fatalf("forgetting an open swarm: %v", err)
	}
	if out := must(lead, "swarm_post", map[string]any{"text": "[done] shipped."}); !strings.Contains(out, `"swarm_done":true`) {
		t.Fatalf("the coordinator's [done] = %s", out)
	}
	st = readSwarmState(t, p)
	if !st.Swarms[id].Done || !st.member("web-1").Done || st.Plans[id].Overview == "" || st.Service.Error != "" {
		t.Fatalf("settled swarm = %+v, service error %q", st.Swarms[id], st.Service.Error)
	}
	if err := page.act("forget", map[string]any{"swarm": id}); err != nil {
		t.Fatal(err)
	}
	if st := readSwarmState(t, p); len(st.Order) != 0 || len(st.Posts) != 0 {
		t.Fatalf("after forget = %+v", st)
	}

	cancel()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not stop")
	}
}

// swarmPage is the Console page's side: its JS actions, run as the Console runs them.
type swarmPage struct{ store *Store }

func (s swarmPage) act(name string, args map[string]any) error {
	raw, _ := json.Marshal(args)
	_, err := s.store.CanvasAction(context.Background(), CanvasActionRequest{Name: "swarm", Action: name, Args: raw}, nil)
	return err
}
