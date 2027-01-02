package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
		// root is put at the manifest's root, before the claim.
		root    string
		problem string
	}{
		{name: "claimed", manifest: NativeManifest, root: `"title":"Wall",`, claim: `{"entry":"./canvas/index.html"}`, entry: "canvas/index.html", title: "Wall"},
		// The page's own title and capabilities were read once; now the plugin's are.
		{name: "a title of its own", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","title":"Call","capabilities":["camera"]}`, entry: "canvas/index.html", title: "demo"},
		{name: "a title of two lines", manifest: NativeManifest, root: `"title":"Wall\nof fame",`, claim: `{"entry":"canvas/index.html"}`, entry: "canvas/index.html", title: "demo"},
		{name: "no title", manifest: NativeManifest, claim: `{"entry":"canvas/index.html"}`, entry: "canvas/index.html", title: "demo"},
		{name: "no claim", manifest: NativeManifest, claim: `null`},
		{name: "not this runtime's manifest", manifest: claudeManifest, claim: `{"entry":"canvas/index.html"}`},
		{name: "not an object", manifest: NativeManifest, claim: `"canvas/index.html"`, problem: "must be a mapping"},
		{name: "no entry", manifest: NativeManifest, claim: `{}`, problem: "entry is required"},
		{name: "native without v2", manifest: NativeManifest, claim: `{"entry":"canvas/Page.tsx","type":"native"}`, problem: "requires schema_version 2"},
		{name: "native html", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","type":"native"}`, problem: ".tsx file"},
		{name: "unknown type", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","type":"other"}`, problem: "canvas.type must be"},
		{name: "outside", manifest: NativeManifest, claim: `{"entry":"../secret.html"}`, problem: "inside the plugin"},
		{name: "absolute", manifest: NativeManifest, claim: `{"entry":"/etc/x.html"}`, problem: "inside the plugin"},
		{name: "not a page", manifest: NativeManifest, claim: `{"entry":"hooks/run.sh"}`, problem: ".html file"},
		{name: "missing", manifest: NativeManifest, claim: `{"entry":"canvas/none.html"}`, problem: "is not there"},
		{name: "start_expanded that is no switch", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","start_expanded":"yes"}`, problem: "canvas.start_expanded must be true or false"},
		{name: "start_expanded that is a number", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","start_expanded":1}`, problem: "canvas.start_expanded must be true or false"},
		{name: "an unknown surface", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","surface":"modal"}`, problem: `canvas.surface must be "topic", "nav" or "both"`},
		{name: "an empty surface", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","surface":""}`, problem: `canvas.surface must be "topic", "nav" or "both"`},
		{name: "a null surface", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","surface":null}`, problem: `canvas.surface must be "topic", "nav" or "both"`},
		{name: "a surface that is no text", manifest: NativeManifest, claim: `{"entry":"canvas/index.html","surface":1}`, problem: `canvas.surface must be "topic", "nav" or "both"`},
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
			writeFile(t, filepath.Join(root, filepath.FromSlash(tc.manifest)), `{"name":"demo",`+tc.root+`"canvas":`+tc.claim+`}`)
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

func TestCanvasStartExpanded(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string // added to the claim
		want  bool
	}{
		{name: "true", field: `,"start_expanded":true`, want: true},
		{name: "false", field: `,"start_expanded":false`},
		{name: "null", field: `,"start_expanded":null`},
		{name: "left out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "demo")
			writeFile(t, filepath.Join(root, filepath.FromSlash(NativeManifest)), `{"name":"demo","canvas":{"entry":"canvas/index.html"`+tc.field+`}}`)
			writeFile(t, filepath.Join(root, "canvas", "index.html"), "<p>page</p>")
			p, err := Load(root, LoadOptions{})
			if err != nil || p.Canvas == nil {
				t.Fatalf("Load = %+v, %v", p, err)
			}
			if p.Canvas.StartExpanded != tc.want {
				t.Fatalf("StartExpanded = %v, want %v", p.Canvas.StartExpanded, tc.want)
			}
			// The Console reads it from the plugin list, where a canvas is this JSON.
			data, err := json.Marshal(p.Canvas)
			if err != nil {
				t.Fatal(err)
			}
			if has := strings.Contains(string(data), `"start_expanded":true`); has != tc.want {
				t.Fatalf("canvas JSON = %s", data)
			}

			state := t.TempDir()
			if _, err := NewStore(state).Install(context.Background(), InstallOptions{Source: root}); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			NewHTTPHandler(HTTPHandlerOptions{StateDir: state}).Routes()["/settings/plugins"](rec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /settings/plugins = %d %s", rec.Code, rec.Body.String())
			}
			var body struct {
				Items []struct {
					Name   string         `json:"name"`
					Canvas map[string]any `json:"canvas"`
				} `json:"items"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Items) != 1 || body.Items[0].Name != "demo" {
				t.Fatalf("items = %+v", body.Items)
			}
			got, present := body.Items[0].Canvas["start_expanded"]
			if tc.want {
				if !present || got != true {
					t.Fatalf("HTTP canvas.start_expanded = %v (present=%v), want true", got, present)
				}
			} else if present {
				t.Fatalf("HTTP canvas.start_expanded = %v, want omitted", got)
			}
		})
	}
}

func TestCanvasRoutes(t *testing.T) {
	source := filepath.Join(t.TempDir(), "demo")
	writeFile(t, filepath.Join(source, filepath.FromSlash(NativeManifest)), `{"name":"demo","title":"Wall","canvas":{"entry":"canvas/index.html"}}`)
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
	withoutSelfCallback(t)
	store := NewStore(t.TempDir())
	rec, err := store.Install(context.Background(), InstallOptions{Source: achievementsDir(t), FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	view, err := store.Canvas("achievements")
	if err != nil {
		t.Fatal(err)
	}
	if view.Name != "Achievements" || view.Problem != "" || !strings.Contains(view.HTML, `type: "ready"`) {
		t.Fatalf("canvas = %+v", view)
	}
	p, err := store.Load(rec)
	if err != nil {
		t.Fatal(err)
	}
	script := func(mode string) string {
		t.Helper()
		cmd := exec.Command("bash", filepath.Join(p.Root, "hooks", "achievements.sh"), mode)
		cmd.Env = append(os.Environ(), "MORPH_PLUGIN_DATA="+p.DataDir, "MISTERMORPH_SESSION_ID=s1", EnvRunSource+"="+RunSourceChat)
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
			Name   string `json:"name"`
			How    string `json:"how"`
			Earned string `json:"earned"`
			Count  int    `json:"count"`
			Target int    `json:"target"`
		} `json:"badges"`
		Totals map[string]int `json:"totals"`
	}
	if err := json.Unmarshal(kept.State, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Badges) != 64 || state.Totals["messages"] != 1 || state.Totals["lookups"] != 1 || state.Totals["streak"] != 1 {
		t.Fatalf("state = %+v", state)
	}
	// The page shows; it does not act: the plugin declares no action, and its state has no goal.
	if len(view.Actions) != 0 || strings.Contains(string(kept.State), "goal") {
		t.Fatalf("actions = %+v, state = %s", view.Actions, kept.State)
	}
	if _, err := store.CanvasAction(context.Background(), CanvasActionRequest{Name: "achievements", Action: "set_goal", Args: json.RawMessage(`{"id":"century"}`)}, nil); err == nil {
		t.Fatal("set_goal was taken")
	}
	for _, word := range []string{"set_goal", "Ask my agent", "Go for it", "http://", "https://"} {
		if strings.Contains(view.HTML, word) {
			t.Fatalf("the page has %q", word)
		}
	}
	seen := map[string]bool{}
	for _, badge := range state.Badges {
		seen[badge.ID] = true
		// A badge not yet earned is a secret: the state does not say what it is.
		if (badge.Earned == "") != (badge.Name == "") || (badge.Earned == "") != (badge.How == "") {
			t.Fatalf("%s = %+v", badge.ID, badge)
		}
		// The page has an outline and a colour for every badge of the script.
		if !strings.Contains(view.HTML, "\n"+badge.ID+"|") {
			t.Fatalf("the page does not know %s", badge.ID)
		}
		switch badge.ID {
		case "first-words":
			if badge.Earned == "" || badge.Name != "First words" || badge.Count != 1 {
				t.Fatalf("first-words = %+v", badge)
			}
		case "bookworm":
			if badge.Earned != "" || badge.Count != 1 || badge.Target != 50 {
				t.Fatalf("bookworm = %+v", badge)
			}
		}
	}
	if len(seen) != 64 {
		t.Fatalf("%d different badges", len(seen))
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

func TestCanvasSizeLimitsAndCapabilities(t *testing.T) {
	source := filepath.Join(t.TempDir(), "rich")
	writeFile(t, filepath.Join(source, filepath.FromSlash(NativeManifest)), `{"name":"rich","title":"Call","capabilities":["voice"],"canvas":{"entry":"canvas/index.html"}}`)
	// A 512 KB HTML entry (> 256 KB, <= 1 MB) loads cleanly.
	bigPage := "<p>" + strings.Repeat("a", 512*1024) + "</p>"
	writeFile(t, filepath.Join(source, "canvas", "index.html"), bigPage)
	writeFile(t, filepath.Join(source, "canvas", "state.json"), `{"ok":true}`)

	state := t.TempDir()
	store := NewStore(state)
	preview, err := store.Preview(context.Background(), InstallOptions{Source: source, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Capabilities) != 1 || preview.Capabilities[0] != CapabilityVoice {
		t.Fatalf("preview capabilities = %v, want [voice]", preview.Capabilities)
	}
	if _, err := store.Install(context.Background(), InstallOptions{Source: source}); err != nil {
		t.Fatal(err)
	}
	view, err := store.Canvas("rich")
	if err != nil {
		t.Fatalf("512 KB canvas failed: %v", err)
	}
	if len(view.Capabilities) != 1 || view.Capabilities[0] != CapabilityVoice {
		t.Fatalf("capabilities = %v, want [voice]", view.Capabilities)
	}

	// Root capabilities also validate on plugins without a canvas, and reject unknown/duplicate entries.
	noCanvas := filepath.Join(t.TempDir(), "voice-only")
	writeFile(t, filepath.Join(noCanvas, filepath.FromSlash(NativeManifest)), `{"name":"voice-only","capabilities":["voice"]}`)
	loaded, err := Load(noCanvas, LoadOptions{})
	if err != nil || !loaded.HasCapability(CapabilityVoice) {
		t.Fatalf("Load(root capabilities without canvas) = %+v, %v", loaded, err)
	}
	for _, bad := range []string{
		`{"name":"bad","capabilities":"voice"}`,
		`{"name":"bad","capabilities":["camera"]}`,
		`{"name":"bad","capabilities":["voice","voice"]}`,
	} {
		badDir := t.TempDir()
		writeFile(t, filepath.Join(badDir, filepath.FromSlash(NativeManifest)), bad)
		if _, err := Load(badDir, LoadOptions{}); err == nil {
			t.Fatalf("Load(%s) succeeded; want capability validation error", bad)
		}
	}

	// canvas.capabilities, where older manifests wrote them, is not read any more, and says so.
	legacy := filepath.Join(t.TempDir(), "legacy-voice")
	writeFile(t, filepath.Join(legacy, filepath.FromSlash(NativeManifest)), `{"name":"legacy-voice","canvas":{"entry":"canvas/index.html","capabilities":["voice"]}}`)
	writeFile(t, filepath.Join(legacy, "canvas", "index.html"), "<p>Legacy</p>")
	legacyLoaded, err := Load(legacy, LoadOptions{})
	if err != nil || legacyLoaded.HasCapability(CapabilityVoice) || legacyLoaded.Canvas.HasCapability(CapabilityVoice) ||
		!reflect.DeepEqual(legacyLoaded.Skipped, []string{"manifest field canvas.capabilities (use capabilities)"}) {
		t.Fatalf("Load(legacy canvas.capabilities) = %+v, %v", legacyLoaded, err)
	}

	// state.json accepts payloads above 256 KB up to 1 MB (1024 KB).
	largeState := `{"pad":"` + strings.Repeat("x", 600*1024) + `"}`
	writeFile(t, filepath.Join(store.DataDir("rich"), CanvasStateFile), largeState)
	kept, err := store.CanvasState("rich")
	if err != nil {
		t.Fatal(err)
	}
	if kept.Problem != "" || len(kept.State) != len(largeState) {
		t.Fatalf("600 KB state failed: problem=%q len=%d", kept.Problem, len(kept.State))
	}

	// state.json stays bounded at 1024 KB.
	tooBigState := `{"pad":"` + strings.Repeat("x", 1030*1024) + `"}`
	writeFile(t, filepath.Join(store.DataDir("rich"), CanvasStateFile), tooBigState)
	kept, err = store.CanvasState("rich")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(kept.Problem, "at most 1024 KB") {
		t.Fatalf("oversized state problem = %q, want 1024 KB bound", kept.Problem)
	}

	// Entry over 1 MB is refused.
	overLimit := filepath.Join(t.TempDir(), "huge")
	writeFile(t, filepath.Join(overLimit, filepath.FromSlash(NativeManifest)), `{"name":"huge","canvas":{"entry":"canvas/index.html"}}`)
	writeFile(t, filepath.Join(overLimit, "canvas", "index.html"), "<p>"+strings.Repeat("b", 1025*1024)+"</p>")
	p, err := Load(overLimit, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Canvas != nil || !strings.Contains(p.CanvasProblem, "at most 1024 KB") {
		t.Fatalf("oversized html: canvas=%+v, problem=%q", p.Canvas, p.CanvasProblem)
	}
}

func TestCanvasMedia(t *testing.T) {
	t.Run("origins", func(t *testing.T) {
		for address, want := range map[string]string{
			"https://media.example.com":            "https://media.example.com",
			" HTTPS://Media.Example.com:8443/a?b ": "https://media.example.com:8443",
			"http://127.0.0.1:3002/api":            "http://127.0.0.1:3002",
			"http://localhost":                     "http://localhost",
			"http://[::1]:9000/":                   "http://[::1]:9000",
		} {
			if got, err := canvasMediaOrigin(address); err != nil || got != want {
				t.Errorf("%q = %q, %v; want %q", address, got, err, want)
			}
		}
		for _, address := range []string{
			"", "media.example.com", "http://media.example.com", "ftp://media.example.com", "https://*.example.com",
			"https://user:pw@example.com", "https://example.com:0", "https://example.com:70000", "https://exa mple.com",
			"https://example.com; script-src *", "https://example.com'", "data:", "*", "'self'", "https://[::2]", "http://127.0.0.2",
		} {
			if got, err := canvasMediaOrigin(address); err == nil {
				t.Errorf("%q was taken as %q", address, got)
			}
		}
	})

	t.Run("claim", func(t *testing.T) {
		claim := func(media string) error {
			var raw any
			if err := json.Unmarshal([]byte(`{"entry":"canvas/index.html","media":`+media+`}`), &raw); err != nil {
				t.Fatal(err)
			}
			_, err := parseCanvasClaim(raw)
			return err
		}
		if err := claim(`["https://a.example.com",{"config":"service"}]`); err != nil {
			t.Fatal(err)
		}
		for _, media := range []string{
			`"https://a.example.com"`, `["https://a.example.com/audio"]`, `["http://a.example.com"]`, `[{"config":""}]`, `[{"config":"a","x":1}]`, `[7]`,
			`["https://a.example.com","https://a.example.com"]`,
			`["https://1.example.com","https://2.example.com","https://3.example.com","https://4.example.com","https://5.example.com","https://6.example.com","https://7.example.com","https://8.example.com","https://9.example.com"]`,
		} {
			if err := claim(media); err == nil {
				t.Errorf("canvas.media %s was accepted", media)
			}
		}
	})

	t.Run("policy", func(t *testing.T) {
		install := func(name, manifest string) *Store {
			t.Helper()
			source := filepath.Join(t.TempDir(), name)
			writeFile(t, filepath.Join(source, filepath.FromSlash(NativeManifest)), manifest)
			writeFile(t, filepath.Join(source, "canvas", "index.html"), "<p>page</p>")
			store := NewStore(t.TempDir())
			if _, err := store.Install(context.Background(), InstallOptions{Source: source}); err != nil {
				t.Fatal(err)
			}
			return store
		}
		mediaSrc := func(store *Store, name string) string {
			t.Helper()
			view, err := store.Canvas(name)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(view.HTML, `content="`+view.CSP+`"`) {
				t.Fatalf("the page's policy is not the one reported: %q", view.CSP)
			}
			for _, part := range strings.Split(view.CSP, "; ") {
				if strings.HasPrefix(part, "media-src ") {
					return part
				}
			}
			t.Fatalf("no media-src in %q", view.CSP)
			return ""
		}

		// Without the claim, and for every other kind of content, the policy is what it was.
		plain := install("plain", `{"name":"plain","canvas":{"entry":"canvas/index.html"}}`)
		if got := mediaSrc(plain, "plain"); got != "media-src data: blob:" {
			t.Fatalf("plain = %q", got)
		}
		if got := CanvasContentSecurityPolicy("https://a.example.com"); !strings.Contains(got, "connect-src 'none'") || !strings.Contains(got, "img-src data: blob:;") ||
			strings.Count(got, "https://a.example.com") != 1 {
			t.Fatalf("policy = %q", got)
		}

		radio := install("radio", `{"name":"radio","config":[{"key":"service","type":"string"}],
			"canvas":{"entry":"canvas/index.html","media":["https://cdn.example.com",{"config":"service"}]}}`)
		if got := mediaSrc(radio, "radio"); got != "media-src data: blob: https://cdn.example.com" {
			t.Fatalf("unset setting = %q", got)
		}
		set := func(value string) {
			t.Helper()
			if err := radio.SetConfig(context.Background(), "radio", ConfigUpdate{Values: map[string]any{"service": value}}); err != nil {
				t.Fatal(err)
			}
		}
		set("http://127.0.0.1:3002/api/")
		if got := mediaSrc(radio, "radio"); got != "media-src data: blob: https://cdn.example.com http://127.0.0.1:3002" {
			t.Fatalf("local service = %q", got)
		}
		// An address a page may not play from, or one that would add to the policy, adds nothing.
		for _, value := range []string{"http://radio.example.com", "https://x.example.com; script-src *", "https://cdn.example.com/again"} {
			set(value)
			if got := mediaSrc(radio, "radio"); got != "media-src data: blob: https://cdn.example.com" {
				t.Fatalf("%q = %q", value, got)
			}
		}

		// A source that names no string setting of the plugin: the claim does not read.
		for _, manifest := range []string{
			`{"name":"lost","canvas":{"entry":"canvas/index.html","media":[{"config":"service"}]}}`,
			`{"name":"lost","config":[{"key":"service","type":"secret"}],"canvas":{"entry":"canvas/index.html","media":[{"config":"service"}]}}`,
		} {
			root := filepath.Join(t.TempDir(), "lost")
			writeFile(t, filepath.Join(root, filepath.FromSlash(NativeManifest)), manifest)
			writeFile(t, filepath.Join(root, "canvas", "index.html"), "<p>page</p>")
			p, err := Load(root, LoadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if p.Canvas != nil || !strings.Contains(p.CanvasProblem, `"service"`) {
				t.Fatalf("canvas = %v, problem = %q", p.Canvas, p.CanvasProblem)
			}
		}
	})
}

func TestCanvasSurfaceAndActionHasCommand(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
		want  string
	}{
		{name: "left out", want: CanvasSurfaceTopic},
		{name: "topic", field: `,"surface":"topic"`, want: CanvasSurfaceTopic},
		{name: "nav", field: `,"surface":"nav"`, want: CanvasSurfaceNav},
		{name: "both", field: `,"surface":"both"`, want: CanvasSurfaceBoth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "demo")
			writeFile(t, filepath.Join(root, filepath.FromSlash(NativeManifest)), `{
				"name":"demo",
				"canvas":{
					"entry":"canvas/index.html"`+tc.field+`,
					"actions":[
						{"name":"quick_cmd","confirm":false,"command":"true"},
						{"name":"chat_task","confirm":true},
						{"name":"js_pin","confirm":false,"entry":"canvas/pin.js"}
					]
				}
			}`)
			writeFile(t, filepath.Join(root, "canvas", "index.html"), "<p>page</p>")
			writeFile(t, filepath.Join(root, "canvas", "pin.js"), "export function onAction() {}\n")

			p, err := Load(root, LoadOptions{})
			if err != nil || p.Canvas == nil {
				t.Fatalf("Load = %+v, %v (problem=%q)", p, err, p.CanvasProblem)
			}
			if p.Canvas.Surface != tc.want {
				t.Fatalf("Surface = %q, want %q", p.Canvas.Surface, tc.want)
			}
			if len(p.Canvas.Actions) != 3 || !p.Canvas.Actions[0].HasCommand || p.Canvas.Actions[1].HasCommand || p.Canvas.Actions[2].HasCommand {
				t.Fatalf("Actions = %+v", p.Canvas.Actions)
			}
			// A JS entry action is neither a command nor a task: has_entry tells it from a task.
			if p.Canvas.Actions[0].HasEntry || p.Canvas.Actions[1].HasEntry || !p.Canvas.Actions[2].HasEntry {
				t.Fatalf("Actions = %+v", p.Canvas.Actions)
			}

			state := t.TempDir()
			if _, err := NewStore(state).Install(context.Background(), InstallOptions{Source: root}); err != nil {
				t.Fatal(err)
			}
			routes := NewHTTPHandler(HTTPHandlerOptions{StateDir: state}).Routes()

			listRec := httptest.NewRecorder()
			routes["/settings/plugins"](listRec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
			if listRec.Code != http.StatusOK {
				t.Fatalf("GET /settings/plugins = %d %s", listRec.Code, listRec.Body.String())
			}
			var listBody struct {
				Items []struct {
					Name   string         `json:"name"`
					Canvas map[string]any `json:"canvas"`
				} `json:"items"`
			}
			if err := json.Unmarshal(listRec.Body.Bytes(), &listBody); err != nil {
				t.Fatal(err)
			}
			if len(listBody.Items) != 1 || listBody.Items[0].Canvas["surface"] != tc.want {
				t.Fatalf("GET /settings/plugins canvas = %+v, want surface %q", listBody.Items, tc.want)
			}

			canvasRec := httptest.NewRecorder()
			routes["/settings/plugins/canvas"](canvasRec, httptest.NewRequest(http.MethodGet, "/settings/plugins/canvas?name=demo", nil))
			if canvasRec.Code != http.StatusOK {
				t.Fatalf("GET /settings/plugins/canvas = %d %s", canvasRec.Code, canvasRec.Body.String())
			}
			var viewBody struct {
				Surface string           `json:"surface"`
				Actions []map[string]any `json:"actions"`
			}
			if err := json.Unmarshal(canvasRec.Body.Bytes(), &viewBody); err != nil {
				t.Fatal(err)
			}
			if viewBody.Surface != tc.want {
				t.Fatalf("GET /settings/plugins/canvas surface = %q, want %q", viewBody.Surface, tc.want)
			}
			if len(viewBody.Actions) != 3 {
				t.Fatalf("actions = %+v", viewBody.Actions)
			}
			for i, want := range []bool{false, false, true} {
				if got, ok := viewBody.Actions[i]["has_entry"].(bool); !ok || got != want {
					t.Fatalf("actions[%d].has_entry = %v (ok=%v), want %v", i, viewBody.Actions[i]["has_entry"], ok, want)
				}
			}
			if viewBody.Actions[2]["has_command"] != false || viewBody.Actions[2]["entry"] != "canvas/pin.js" {
				t.Fatalf("actions[2] = %+v, want a JS entry action without a command", viewBody.Actions[2])
			}
			if got, ok := viewBody.Actions[0]["has_command"].(bool); !ok || !got {
				t.Fatalf("actions[0].has_command = %v (ok=%v), want true", viewBody.Actions[0]["has_command"], ok)
			}
			if got, ok := viewBody.Actions[1]["has_command"].(bool); !ok || got {
				t.Fatalf("actions[1].has_command = %v (ok=%v), want false", viewBody.Actions[1]["has_command"], ok)
			}
		})
	}
}

func TestFirstPartyStandaloneHTMLCanvasesConsumeBottomInset(t *testing.T) {
	pluginsRoot := filepath.Join("..", "..", "plugins")
	entries, err := os.ReadDir(pluginsRoot)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", pluginsRoot, err)
	}
	wantStandalone := map[string][]string{
		"board": {
			"padding: 10px 12px calc(14px + var(--morph-bottom-inset, 0px))",
			"padding: 5vh 12px calc(5vh + var(--morph-bottom-inset, 0px))",
			"bottom: calc(12px + var(--morph-bottom-inset, 0px))",
		},
		"lead": {
			"padding: 10px 12px calc(24px + var(--morph-bottom-inset, 0px))",
		},
		"rearview": {
			"padding: 12px 12px calc(12px + var(--morph-bottom-inset, 0px))",
			"padding: 10px 10px calc(10px + var(--morph-bottom-inset, 0px))",
		},
		"sprint": {
			"padding: 4px 12px calc(16px + var(--morph-bottom-inset, 0px))",
		},
		"swarm": {
			"padding: 12px 12px calc(12px + var(--morph-bottom-inset, 0px))",
			"padding: 8px 12px calc(10px + var(--morph-bottom-inset, 0px))",
		},
	}
	seenStandalone := map[string]bool{}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		root := filepath.Join(pluginsRoot, entry.Name())
		p, err := Load(root, LoadOptions{})
		if err != nil {
			t.Fatalf("Load(%s): %v", root, err)
		}
		if p.CanvasProblem != "" {
			t.Fatalf("Load(%s) CanvasProblem = %q", root, p.CanvasProblem)
		}
		if p.Canvas == nil || p.Canvas.Type != CanvasTypeHTML {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p.Canvas.Entry)))
		if err != nil {
			t.Fatalf("ReadFile(%s/%s): %v", entry.Name(), p.Canvas.Entry, err)
		}
		html := string(raw)
		if p.Canvas.Surface == CanvasSurfaceNav || p.Canvas.Surface == CanvasSurfaceBoth {
			seenStandalone[entry.Name()] = true
			rules, ok := wantStandalone[entry.Name()]
			if !ok {
				t.Fatalf("standalone HTML plugin %q missing expected bottom-inset rules in test", entry.Name())
			}
			for _, rule := range rules {
				if !strings.Contains(html, rule) {
					t.Errorf("%s/%s missing bottom-inset clearance rule %q", entry.Name(), p.Canvas.Entry, rule)
				}
			}
		} else {
			if strings.Contains(html, "--morph-bottom-inset") {
				t.Errorf("topic-only HTML plugin %s/%s unexpectedly consumes --morph-bottom-inset", entry.Name(), p.Canvas.Entry)
			}
		}
	}
	for name := range wantStandalone {
		if !seenStandalone[name] {
			t.Errorf("expected standalone HTML plugin %q was not checked", name)
		}
	}
}
