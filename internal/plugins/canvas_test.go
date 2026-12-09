package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCanvasClaim(t *testing.T) {
	cases := []struct {
		name     string
		manifest string // the manifest's path
		claim    string // the manifest's "canvas"
		entry    string // want
		title    string
		problem  string
	}{
		{name: "claimed", manifest: NativeManifest, claim: `{"entry":"./canvas/index.html","title":"Wall"}`, entry: "canvas/index.html", title: "Wall"},
		{name: "no title", manifest: NativeManifest, claim: `{"entry":"canvas/index.html"}`, entry: "canvas/index.html", title: "demo"},
		{name: "no claim", manifest: NativeManifest, claim: `null`},
		{name: "not this runtime's manifest", manifest: claudeManifest, claim: `{"entry":"canvas/index.html"}`},
		{name: "not an object", manifest: NativeManifest, claim: `"canvas/index.html"`, problem: "must be a mapping"},
		{name: "no entry", manifest: NativeManifest, claim: `{}`, problem: "entry is required"},
		{name: "outside", manifest: NativeManifest, claim: `{"entry":"../secret.html"}`, problem: "inside the plugin"},
		{name: "absolute", manifest: NativeManifest, claim: `{"entry":"/etc/x.html"}`, problem: "inside the plugin"},
		{name: "not a page", manifest: NativeManifest, claim: `{"entry":"hooks/run.sh"}`, problem: ".html file"},
		{name: "missing", manifest: NativeManifest, claim: `{"entry":"canvas/none.html"}`, problem: "is not there"},
		{name: "a bad action", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"Bad Name"}]}`, problem: "actions[0]"},
		{name: "actions that are no list", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":"go"}`, problem: "must be a list"},
		{name: "an action declared twice", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"go"},{"name":"go"}]}`, problem: "declared twice"},
		{name: "a run that is no task", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"go","run":"job:a"}]}`, problem: "run must be `task`"},
		{name: "a script to run", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"go","exec":"./run.sh"}]}`, problem: "exec is not supported"},
		{name: "a timeout too long", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"go","command":"true","timeout":600}]}`, problem: "timeout must be seconds"},
		{name: "instructions that are no text", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","instructions":["a"]}`, problem: "instructions must be text"},
		{name: "a schema that is no object", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"go","schema":"string"}]}`, problem: "schema must be a JSON Schema object"},
		{name: "a confirm that is no switch", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"go","confirm":"never"}]}`, problem: "confirm must be true or false"},
		{name: "a command and a task", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","actions":[{"name":"go","command":"true","run":"task"}]}`, problem: "not both"},
		{name: "a link out", manifest: NativeManifest, claim: `{"entry":"canvas/link.html"}`, problem: "leaves the plugin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "demo")
			writeFile(t, filepath.Join(dir, "secret.html"), "<p>secret</p>")
			writeFile(t, filepath.Join(root, filepath.FromSlash(tc.manifest)), `{"name":"demo","canvas":`+tc.claim+`}`)
			writeFile(t, filepath.Join(root, "canvas", "index.html"), "<p>page</p>")
			if err := os.Symlink(filepath.Join(dir, "secret.html"), filepath.Join(root, "canvas", "link.html")); err != nil {
				t.Skip("no symlinks here")
			}
			p, err := Load(root, LoadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.problem != "" {
				if p.Canvas != nil || !strings.Contains(p.CanvasProblem, tc.problem) {
					t.Fatalf("canvas = %+v, problem = %q, want a problem with %q", p.Canvas, p.CanvasProblem, tc.problem)
				}
				return
			}
			if p.CanvasProblem != "" {
				t.Fatalf("problem = %q", p.CanvasProblem)
			}
			if tc.entry == "" {
				if p.Canvas != nil {
					t.Fatalf("canvas = %+v, want none", p.Canvas)
				}
				return
			}
			if p.Canvas == nil || p.Canvas.Entry != tc.entry || p.Canvas.Title != tc.title {
				t.Fatalf("canvas = %+v", p.Canvas)
			}
		})
	}
}

func TestCanvasRoutes(t *testing.T) {
	source := filepath.Join(t.TempDir(), "demo")
	writeFile(t, filepath.Join(source, filepath.FromSlash(NativeManifest)), `{"name":"demo","canvas":{"entry":"canvas/index.html","title":"Wall"}}`)
	writeFile(t, filepath.Join(source, "canvas", "index.html"), "<p>page</p>")
	writeFile(t, filepath.Join(source, "canvas", "state.json"), `{"n":0}`)
	plain := filepath.Join(t.TempDir(), "plain")
	writeFile(t, filepath.Join(plain, filepath.FromSlash(NativeManifest)), `{"name":"plain"}`)

	state := t.TempDir()
	store := NewStore(state)
	for _, dir := range []string{source, plain} {
		if _, err := store.Install(context.Background(), InstallOptions{Source: dir}); err != nil {
			t.Fatal(err)
		}
	}
	routes := NewHTTPHandler(HTTPHandlerOptions{StateDir: state}).Routes()
	get := func(path string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		route := strings.SplitN(path, "?", 2)[0]
		routes[route](rec, httptest.NewRequest(http.MethodGet, path, nil))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v in %q", path, err, rec.Body.String())
		}
		return rec.Code, body
	}

	_, list := get("/settings/plugins")
	for _, item := range list["items"].([]any) {
		plugin := item.(map[string]any)
		canvas, _ := plugin["canvas"].(map[string]any)
		if has := canvas != nil; has != (plugin["name"] == "demo") {
			t.Fatalf("list item %v: canvas = %v", plugin["name"], canvas)
		}
	}

	code, page := get("/settings/plugins/canvas?name=demo")
	html, _ := page["html"].(string)
	if code != http.StatusOK || page["id"] != "demo" || page["name"] != "Wall" || page["source"] != "plugin" ||
		!strings.HasPrefix(html, `<!doctype html><meta http-equiv="Content-Security-Policy"`) || !strings.HasSuffix(html, "<p>page</p>") {
		t.Fatalf("canvas = %d %v", code, page)
	}
	if actions, ok := page["actions"].([]any); !ok || len(actions) != 0 {
		t.Fatalf("actions = %v", page["actions"])
	}
	if code, body := get("/settings/plugins/canvas/action"); code != http.StatusMethodNotAllowed || body["ok"] != false {
		t.Fatalf("GET action = %d %v", code, body)
	}
	// Until the plugin keeps a state, the one beside its page is shown.
	if seed, _ := json.Marshal(page["state"]); string(seed) != `{"n":0}` {
		t.Fatalf("state = %s", seed)
	}
	writeFile(t, filepath.Join(store.DataDir("demo"), CanvasStateFile), `{"n":3}`)
	code, kept := get("/settings/plugins/canvas/state?name=demo")
	if got, _ := json.Marshal(kept["state"]); code != http.StatusOK || string(got) != `{"n":3}` || kept["state_revision"] == page["state_revision"] {
		t.Fatalf("kept state = %d %v", code, kept)
	}
	writeFile(t, filepath.Join(store.DataDir("demo"), CanvasStateFile), `{"n":`)
	if _, broken := get("/settings/plugins/canvas/state?name=demo"); broken["state"] != nil || broken["state_problem"] == nil {
		t.Fatalf("broken state = %v", broken)
	}

	for name, want := range map[string]int{"plain": http.StatusNotFound, "none": http.StatusNotFound, "": http.StatusNotFound} {
		if code, body := get("/settings/plugins/canvas?name=" + name); code != want || body["ok"] != false {
			t.Fatalf("canvas of %q = %d %v", name, code, body)
		}
	}
	if err := store.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	if code, _ := get("/settings/plugins/canvas?name=demo"); code != http.StatusNotFound {
		t.Fatalf("canvas of a plugin switched off = %d", code)
	}
}

// The Achievements page starts from the state its script writes for someone who has done nothing.
func TestAchievementsCanvas(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	withBuiltinPlugins(t)
	store := NewStore(t.TempDir())
	view, err := store.Canvas("achievements")
	if err != nil {
		t.Fatal(err)
	}
	if view.Name != "Achievements" || view.Problem != "" || !strings.Contains(view.HTML, `type: "ready"`) {
		t.Fatalf("canvas = %+v", view)
	}
	p, err := store.Load(Record{Name: "achievements", Builtin: true, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	script := func(mode string) string {
		t.Helper()
		cmd := exec.Command("bash", filepath.Join(p.Root, "hooks", "achievements.sh"), mode)
		cmd.Env = append(os.Environ(), "MORPH_PLUGIN_DATA="+p.DataDir, "MISTERMORPH_SESSION_ID=s1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		return strings.TrimSpace(string(out))
	}
	if fresh := script("state"); fresh != strings.TrimSpace(string(view.State)) {
		t.Fatalf("canvas/state.json is not what the script writes at the start:\n%s", fresh)
	}
	script("message")
	script("lookup")
	kept, err := store.CanvasState("achievements")
	if err != nil || kept.Problem != "" {
		t.Fatalf("kept state = %+v, %v", kept, err)
	}
	var state struct {
		Badges []struct {
			ID     string `json:"id"`
			Earned string `json:"earned"`
			Count  int    `json:"count"`
			Target int    `json:"target"`
		} `json:"badges"`
		Totals map[string]int `json:"totals"`
	}
	if err := json.Unmarshal(kept.State, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Badges) != 12 || state.Totals["messages"] != 1 || state.Totals["lookups"] != 1 || state.Totals["streak"] != 1 {
		t.Fatalf("state = %+v", state)
	}
	// The page's set_goal action runs the plugin's own script, with no chat; "ask" is the agent's.
	goal := func(id string) (string, error) {
		t.Helper()
		result, err := store.CanvasAction(context.Background(), CanvasActionRequest{Name: "achievements", Action: "set_goal", Args: json.RawMessage(`{"id":"` + id + `"}`)}, nil)
		if err != nil {
			return "", err
		}
		var left struct {
			Goal string `json:"goal"`
		}
		if !result.Ran || result.State == nil || json.Unmarshal(result.State.State, &left) != nil {
			t.Fatalf("set_goal %s = %+v", id, result)
		}
		return left.Goal, nil
	}
	if got, err := goal("century"); err != nil || got != "century" {
		t.Fatalf("goal = %q, %v", got, err)
	}
	if got, err := goal("century"); err != nil || got != "" {
		t.Fatalf("the same goal again = %q, %v", got, err)
	}
	if _, err := goal("no-such-badge"); err == nil || !strings.Contains(err.Error(), "no badge") {
		t.Fatalf("an unknown badge: %v", err)
	}
	if _, err := goal("Bad Id"); err == nil {
		t.Fatal("an id off the schema was taken")
	}
	if _, err := store.CanvasAction(context.Background(), CanvasActionRequest{Name: "achievements", Action: "ask", Args: json.RawMessage(`{"id":"century"}`)}, nil); err == nil || !strings.Contains(err.Error(), "chat") {
		t.Fatalf("ask with no chat: %v", err)
	}
	if prompt := CanvasTaskPrompt(p.StateDir, "plugin:achievements#ask"); !strings.Contains(prompt, "Ask my agent") {
		t.Fatalf("the ask task's prompt = %q", prompt)
	}
	for _, badge := range state.Badges {
		switch badge.ID {
		case "first-words":
			if badge.Earned == "" || badge.Count != 1 {
				t.Fatalf("first-words = %+v", badge)
			}
		case "bookworm":
			if badge.Earned != "" || badge.Count != 1 || badge.Target != 50 {
				t.Fatalf("bookworm = %+v", badge)
			}
		}
	}
}

func TestCanvasActions(t *testing.T) {
	if !hasBash() {
		t.Skip("bash is not installed")
	}
	source := filepath.Join(t.TempDir(), "demo")
	writeFile(t, filepath.Join(source, filepath.FromSlash(NativeManifest)), `{
		"name": "demo",
		"env": {"DEMO_DATA": "${MORPH_PLUGIN_DATA}"},
		"canvas": {
			"entry": "canvas/index.html",
			"instructions": "rename: set the title in the state file.",
			"actions": [
				{"name": "bump", "confirm": false, "command": "bash \"${MORPH_PLUGIN_ROOT}/bump.sh\"",
				 "schema": {"type": "object", "additionalProperties": false, "required": ["by"], "properties": {"by": {"type": "integer", "minimum": 1}}}},
				{"name": "fail", "command": "echo no such badge >&2; exit 3"},
				{"name": "slow", "command": "sleep 5", "timeout": 0.2},
				{"name": "rename", "schema": {"type": "object", "required": ["title"]}}
			]
		}
	}`)
	writeFile(t, filepath.Join(source, "canvas", "index.html"), "<p>page</p>")
	writeFile(t, filepath.Join(source, "canvas", "state.json"), `{"n":0}`)
	// The command reads its input and the plugin's environment, and rewrites the state.
	writeFile(t, filepath.Join(source, "bump.sh"), `input=$(cat)
case "$input" in *'"action":"bump"'*'"plugin":"demo"'*) ;; *) echo "input: $input" >&2; exit 1 ;; esac
[ "$MORPH_CANVAS_ACTION" = bump ] && [ "$DEMO_DATA" = "$MORPH_PLUGIN_DATA" ] && [ -f "$MORPH_PLUGIN_DATA/state.json" ] || exit 1
printf '{"n":1,"input":%s}' "$input" > "$MORPH_PLUGIN_DATA/state.json"
`)
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: source}); err != nil {
		t.Fatal(err)
	}
	var started []CanvasTask
	start := func(_ context.Context, task CanvasTask) (CanvasTaskResult, error) {
		started = append(started, task)
		return CanvasTaskResult{TaskID: "task_1"}, nil
	}
	routes := NewHTTPHandler(HTTPHandlerOptions{StateDir: state, StartTask: start}).Routes()
	post := func(body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		routes["/settings/plugins/canvas/action"](rec, httptest.NewRequest(http.MethodPost, "/settings/plugins/canvas/action", strings.NewReader(body)))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v in %q", body, err, rec.Body.String())
		}
		return rec.Code, out
	}

	refusals := []struct {
		name, body, code string
		status           int
	}{
		{"undeclared", `{"name":"demo","action":"wipe"}`, "unknown_action", http.StatusBadRequest},
		{"args not an object", `{"name":"demo","action":"bump","args":[1]}`, "invalid_args", http.StatusBadRequest},
		{"args off the schema", `{"name":"demo","action":"bump","args":{"by":0}}`, "invalid_args", http.StatusBadRequest},
		{"an extra argument", `{"name":"demo","action":"bump","args":{"by":1,"x":1}}`, "invalid_args", http.StatusBadRequest},
		{"the command fails", `{"name":"demo","action":"fail"}`, "failed", http.StatusUnprocessableEntity},
		{"the command is slow", `{"name":"demo","action":"slow"}`, "failed", http.StatusGatewayTimeout},
		{"a task with no chat", `{"name":"demo","action":"rename","args":{"title":"x"}}`, "no_topic", http.StatusBadRequest},
		{"no such plugin", `{"name":"other","action":"bump"}`, "", http.StatusNotFound},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			code, body := post(tc.body)
			if got, _ := body["code"].(string); code != tc.status || got != tc.code || body["ok"] != false {
				t.Fatalf("= %d %v", code, body)
			}
		})
	}
	if _, body := post(`{"name":"demo","action":"fail"}`); body["error"] != "no such badge" {
		t.Fatalf("a failed command's reason = %v", body["error"])
	}

	// A command runs at once, with no chat, and the answer carries the state it left.
	code, ran := post(`{"name":"demo","action":"bump","args":{"by":2}}`)
	left, _ := ran["canvas_state"].(map[string]any)
	kept, _ := json.Marshal(left["state"])
	if code != http.StatusOK || ran["ran"] != true || !strings.Contains(string(kept), `"by":2`) || len(started) != 0 {
		t.Fatalf("bump = %d %v", code, ran)
	}

	// An action without a command starts a task in the chat, told what the page is and how to act.
	code, task := post(`{"name":"demo","action":"rename","args":{"title":"New"},"topic_id":"topic-1"}`)
	if code != http.StatusAccepted || task["task_id"] != "task_1" || task["topic_id"] != "topic-1" || len(started) != 1 {
		t.Fatalf("rename = %d %v, started %+v", code, task, started)
	}
	got := started[0]
	if got.TriggerRef != "plugin:demo#rename" || got.TopicID != "topic-1" || !strings.HasPrefix(got.Task, "Canvas action `rename` of plugin `demo`\n\n```json\n") || !strings.Contains(got.Task, `"title": "New"`) {
		t.Fatalf("task = %+v", got)
	}
	prompt := CanvasTaskPrompt(state, got.TriggerRef)
	for _, want := range []string{"plugin `demo`", "action `rename`", filepath.Join(store.DataDir("demo"), CanvasStateFile), "untrusted data", "rename: set the title in the state file."} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the task's prompt lacks %q:\n%s", want, prompt)
		}
	}
	for _, ref := range []string{"plugin:demo#bump", "plugin:demo#none", "plugin:other#rename", "demo#rename", ""} {
		if text := CanvasTaskPrompt(state, ref); text != "" {
			t.Fatalf("prompt of %q = %q", ref, text)
		}
	}

	rec := httptest.NewRecorder()
	NewHTTPHandler(HTTPHandlerOptions{StateDir: state}).CanvasAction(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"demo","action":"rename","args":{"title":"x"},"topic_id":"t"}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a task where none can be started = %d %s", rec.Code, rec.Body.String())
	}
}
