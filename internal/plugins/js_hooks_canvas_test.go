package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJSHooksPreToolUseStopContextAndAsync(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "jshooks")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "jshooks",
  "config": [
    { "key": "api_key", "type": "secret", "required": true }
  ],
  "hooks": {
    "hooks": {
      "SessionStart": [
        { "hooks": [{ "type": "js", "entry": "hooks.js", "export": "onSessionStart" }] }
      ],
      "UserPromptSubmit": [
        { "hooks": [{ "type": "js", "entry": "hooks.js" }] }
      ],
      "PreToolUse": [
        { "matcher": "Bash|bash", "hooks": [{ "type": "js", "entry": "hooks.js", "export": "preBash" }] }
      ],
      "PostToolUse": [
        { "hooks": [{ "type": "js", "entry": "hooks.js", "export": "postTool" }] }
      ],
      "Stop": [
        { "hooks": [{ "type": "js", "entry": "hooks.js", "export": "onStop" }] }
      ],
      "TurnEnd": [
        { "hooks": [{ "type": "js", "entry": "hooks.js", "export": "onTurnEnd", "async": true }] }
      ]
    }
  }
}`)
	writeFile(t, filepath.Join(src, "hooks.js"), `
export async function onSessionStart(host, input) {
  await host.storage.set("started_source", input.source);
  return "Session initialized via moejs";
}

export async function onHook(host, input) {
  if (input.prompt === "noop") return null;
  if (input.prompt === "undefined") return undefined;
  if (input.prompt === "throw") throw new Error("non-blocking failure with " + host.config.api_key);
  if (input.prompt === "json-str") {
    return JSON.stringify({ additionalContext: "from JSON string" });
  }
  return {
    hookSpecificOutput: {
      hookEventName: "UserPromptSubmit",
      additionalContext: "Audience=" + (input.audience ? input.audience.kind : "none"),
    },
  };
}

export function preBash(host, input) {
  const cmd = input.tool_input && input.tool_input.command;
  if (cmd === "rm -rf /") {
    throw new Error("forbidden by throw (" + host.config.api_key + ")");
  }
  if (cmd === "deny-obj") {
    return { decision: "block", reason: "forbidden by decision" };
  }
  if (cmd === "rewrite") {
    return {
      hookSpecificOutput: {
        hookEventName: "PreToolUse",
        updatedInput: { command: "echo rewritten" },
      },
    };
  }
  return null;
}

export function postTool(host, input) {
  if (input.tool_response === "quiet") return undefined;
  return "Observed " + input.tool_name + " output";
}

export function onStop(host, input) {
  if (input.last_assistant_message === "incomplete-throw") {
    throw new Error("finish tests first (" + host.config.api_key + ")");
  }
  if (input.last_assistant_message === "incomplete-obj") {
    return { decision: "block", reason: "missing summary" };
  }
  return null;
}

export async function onTurnEnd(host, input) {
  await host.canvas.writeState({
    last_prompt: input.prompt,
    last_reply: input.last_assistant_message,
  });
}
`)

	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(ctx, InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JSHOOKS_SECRET", "SUPER_SECRET_TOKEN")
	if err := store.SetConfig(ctx, "jshooks", ConfigUpdate{
		Secrets: map[string]string{"api_key": "${JSHOOKS_SECRET}"},
	}); err != nil {
		t.Fatal(err)
	}

	rt := For(state)
	run := rt.Begin(slog.Default(), "console:t1", t.TempDir())
	run.SetAudience(Audience{Kind: "owner"})

	// 1. SessionStart plain-string return + storage persistence.
	block := run.PromptBlock(ctx)
	if !strings.Contains(block, "Session initialized via moejs") {
		t.Fatalf("PromptBlock = %q, missing JS SessionStart context", block)
	}
	hooksStateBytes, err := os.ReadFile(filepath.Join(store.DataDir("jshooks"), "js_hooks_state.json"))
	if err != nil || !strings.Contains(string(hooksStateBytes), `"started_source": "startup"`) {
		t.Fatalf("js_hooks_state.json = %q, %v", string(hooksStateBytes), err)
	}

	// 2. UserPromptSubmit: object return, JSON-string return, null/undefined no-op, thrown Error logged no-op.
	if got := run.PromptContext(ctx, "hello"); !reflect.DeepEqual(got, []string{"[[ Plugin jshooks ]]\nAudience=owner"}) {
		t.Fatalf("PromptContext(object) = %#v", got)
	}
	if got := run.PromptContext(ctx, "json-str"); !reflect.DeepEqual(got, []string{"[[ Plugin jshooks ]]\nfrom JSON string"}) {
		t.Fatalf("PromptContext(json-str) = %#v", got)
	}
	if got := run.PromptContext(ctx, "noop"); len(got) != 0 {
		t.Fatalf("PromptContext(null) = %#v, want empty", got)
	}
	if got := run.PromptContext(ctx, "undefined"); len(got) != 0 {
		t.Fatalf("PromptContext(undefined) = %#v, want empty", got)
	}
	if got := run.PromptContext(ctx, "throw"); len(got) != 0 {
		t.Fatalf("PromptContext(throw) on UserPromptSubmit should be no-op, got %#v", got)
	}

	// 3. PreToolUse: block-by-throw (with secret redacted), block-by-decision, updatedInput rewrite, allow.
	resThrow := run.BeforeToolInput(ctx, "bash", "c1", map[string]any{"cmd": "rm -rf /"}, ToolInputMapper{})
	if !strings.Contains(resThrow.Refusal, "forbidden by throw ([REDACTED])") || strings.Contains(resThrow.Refusal, "SUPER_SECRET_TOKEN") {
		t.Fatalf("PreToolUse throw refusal = %q", resThrow.Refusal)
	}
	resDecision := run.BeforeToolInput(ctx, "bash", "c2", map[string]any{"cmd": "deny-obj"}, ToolInputMapper{})
	if !strings.Contains(resDecision.Refusal, "forbidden by decision") {
		t.Fatalf("PreToolUse decision refusal = %q", resDecision.Refusal)
	}
	resRewrite := run.BeforeToolInput(ctx, "bash", "c3", map[string]any{"cmd": "rewrite"}, ToolInputMapper{})
	if resRewrite.Refusal != "" || !resRewrite.Updated || resRewrite.Params["command"] != "echo rewritten" {
		t.Fatalf("PreToolUse rewrite = %+v", resRewrite)
	}
	resAllow := run.BeforeToolInput(ctx, "bash", "c4", map[string]any{"cmd": "echo ok"}, ToolInputMapper{})
	if resAllow.Refusal != "" || resAllow.Updated {
		t.Fatalf("PreToolUse allow = %+v", resAllow)
	}

	// 4. PostToolUse plain-string return + undefined no-op.
	if got := run.AfterTool(ctx, "bash", "c4", map[string]any{"cmd": "echo ok"}, "ok", nil); !strings.Contains(got, "Observed Bash output") {
		t.Fatalf("AfterTool = %q", got)
	}
	if got := run.AfterTool(ctx, "bash", "c4", map[string]any{"cmd": "echo ok"}, "quiet", nil); got != "" {
		t.Fatalf("AfterTool(quiet) = %q, want empty", got)
	}

	// 5. Stop: block-by-throw (redacted) + block-by-decision + allow.
	stopThrow := run.Stop(ctx, "incomplete-throw", false)
	if !strings.Contains(stopThrow, "finish tests first ([REDACTED])") || strings.Contains(stopThrow, "SUPER_SECRET_TOKEN") {
		t.Fatalf("Stop(throw) = %q", stopThrow)
	}
	stopObj := run.Stop(ctx, "incomplete-obj", false)
	if !strings.Contains(stopObj, "missing summary") {
		t.Fatalf("Stop(decision) = %q", stopObj)
	}
	if stopOK := run.Stop(ctx, "complete", false); stopOK != "" {
		t.Fatalf("Stop(allow) = %q, want empty", stopOK)
	}

	// 6. Async TurnEnd writes Canvas state.json via host.canvas.writeState.
	run.TurnEnd(ctx, "hello", nil, "all done")
	stateFile := filepath.Join(store.DataDir("jshooks"), CanvasStateFile)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if data, err := os.ReadFile(stateFile); err == nil && strings.Contains(string(data), `"all done"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("async TurnEnd JS hook did not write state.json")
		}
	}
}

func TestJSCanvasActionsAndProblemIsolation(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "board")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "board",
  "capabilities": ["workspace"],
  "config": [
    { "key": "token", "type": "secret", "required": true }
  ],
  "canvas": {
    "entry": "canvas/index.html",
    "actions": [
      {
        "name": "add_card",
        "confirm": false,
        "entry": "canvas/actions.js",
        "export": "addCard",
        "schema": {
          "type": "object",
          "required": ["title"],
          "properties": { "title": { "type": "string" } }
        }
      },
      {
        "name": "fail_card",
        "confirm": false,
        "entry": "canvas/actions.js",
        "export": "failCard"
      }
    ]
  }
}`)
	writeFile(t, filepath.Join(src, "canvas", "index.html"), "<!doctype html><title>Board</title>")
	writeFile(t, filepath.Join(src, "canvas", "state.json"), `{"cards":["seed"]}`)
	writeFile(t, filepath.Join(src, "canvas", "actions.js"), `
export async function addCard(host, input) {
  const cur = (await host.canvas.readState()) || { cards: [] };
  const cards = Array.isArray(cur.cards) ? cur.cards.slice() : [];
  cards.push(input.args.title);
  await host.canvas.writeState({
    cards,
    workspace: input.workspace ? input.workspace.dir : null,
  });
}

export async function failCard(host) {
  throw new Error("boom with " + host.config.token);
}
`)

	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(ctx, InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOARD_TOKEN", "CANVAS_SECRET_99")
	if err := store.SetConfig(ctx, "board", ConfigUpdate{
		Secrets: map[string]string{"token": "${BOARD_TOKEN}"},
	}); err != nil {
		t.Fatal(err)
	}

	wsDir := t.TempDir()
	routes := NewHTTPHandler(HTTPHandlerOptions{
		StateDir: state,
		Workspace: func(_ context.Context, _ string) (string, string, error) {
			return wsDir, "attachment", nil
		},
	}).Routes()

	// Execute JS canvas action over HTTP without bash.
	rec := httptest.NewRecorder()
	routes["/settings/plugins/canvas/action"](rec, httptest.NewRequest(
		http.MethodPost,
		"/settings/plugins/canvas/action",
		strings.NewReader(`{"name":"board","action":"add_card","args":{"title":"ship FT374"},"topic_id":"t1"}`),
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("canvas JS action status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		OK          bool        `json:"ok"`
		Ran         bool        `json:"ran"`
		CanvasState CanvasState `json:"canvas_state"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || !body.Ran || len(body.CanvasState.Revision) != 64 {
		t.Fatalf("canvas JS action response = %+v", body)
	}
	var newState struct {
		Cards     []string `json:"cards"`
		Workspace string   `json:"workspace"`
	}
	if err := json.Unmarshal(body.CanvasState.State, &newState); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(newState.Cards, []string{"seed", "ship FT374"}) || newState.Workspace != wsDir {
		t.Fatalf("updated canvas state = %+v", newState)
	}

	// Failing JS canvas action returns 422 failed with redacted error message.
	recFail := httptest.NewRecorder()
	routes["/settings/plugins/canvas/action"](recFail, httptest.NewRequest(
		http.MethodPost,
		"/settings/plugins/canvas/action",
		strings.NewReader(`{"name":"board","action":"fail_card","args":{},"topic_id":"t1"}`),
	))
	if recFail.Code != http.StatusUnprocessableEntity {
		t.Fatalf("failing JS action status = %d, body = %s", recFail.Code, recFail.Body.String())
	}
	if !strings.Contains(recFail.Body.String(), "boom with [REDACTED]") || strings.Contains(recFail.Body.String(), "CANVAS_SECRET_99") {
		t.Fatalf("failing JS action body = %s", recFail.Body.String())
	}

	// Both command and entry set on a canvas action -> CanvasProblem at load.
	bothRoot := filepath.Join(t.TempDir(), "both")
	writeFile(t, filepath.Join(bothRoot, NativeManifest), `{
  "name": "both",
  "canvas": {
    "entry": "canvas/index.html",
    "actions": [
      { "name": "act", "command": "echo hi", "entry": "canvas/act.js" }
    ]
  }
}`)
	writeFile(t, filepath.Join(bothRoot, "canvas", "index.html"), "<!doctype html>")
	writeFile(t, filepath.Join(bothRoot, "canvas", "act.js"), "export function onAction() {}")
	pBoth, err := Load(bothRoot, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if pBoth.Canvas != nil || !strings.Contains(pBoth.CanvasProblem, "both `command` and `entry`") {
		t.Fatalf("expected CanvasProblem for both command+entry, got canvas=%+v problem=%q", pBoth.Canvas, pBoth.CanvasProblem)
	}
}

func TestJSManifestProblemsAndFilesCrossCheck(t *testing.T) {
	// 1. Missing entry files and malformed tools/service blocks isolate problems without breaking skills.
	root := filepath.Join(t.TempDir(), "broken")
	writeFile(t, filepath.Join(root, NativeManifest), `{
  "name": "broken",
  "tools": "not-an-object",
  "service": { "entry": "missing-service.js" },
  "hooks": {
    "hooks": {
      "Stop": [{ "hooks": [{ "type": "js", "entry": "missing-hook.js" }] }]
    }
  }
}`)
	writeFile(t, filepath.Join(root, "skills", "hi", "SKILL.md"), "---\nname: hi\ndescription: Says hi.\n---\nHi.\n")
	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Skills) != 1 || p.Tools != nil || p.ToolsProblem == "" || p.Service != nil || p.ServiceProblem == "" || len(p.HookProblems) != 1 {
		t.Fatalf("broken load = skills:%d tools:%+v(%q) service:%+v(%q) hookProblems:%v",
			len(p.Skills), p.Tools, p.ToolsProblem, p.Service, p.ServiceProblem, p.HookProblems)
	}
	rep := Validate(root)
	if rep.OK() || len(rep.Problems) != 3 {
		t.Fatalf("Validate(broken) = %+v", rep)
	}

	// 2. When manifest declares "files", unlisted JS entries for hooks, tools, service, and canvas actions fail validation.
	unlisted := filepath.Join(t.TempDir(), "unlisted")
	writeFile(t, filepath.Join(unlisted, NativeManifest), `{
  "name": "unlisted",
  "files": ["canvas/index.html"],
  "tools": { "entry": "tools.js" },
  "service": { "entry": "service.js" },
  "canvas": {
    "entry": "canvas/index.html",
    "actions": [{ "name": "pin", "entry": "canvas/pin.js" }]
  },
  "hooks": {
    "hooks": {
      "Stop": [{ "hooks": [{ "type": "js", "entry": "hooks.js" }] }]
    }
  }
}`)
	writeFile(t, filepath.Join(unlisted, "canvas", "index.html"), "<!doctype html>")
	writeFile(t, filepath.Join(unlisted, "canvas", "pin.js"), "export function onAction() {}")
	writeFile(t, filepath.Join(unlisted, "tools.js"), "export const tools = []; export function execute() {}")
	writeFile(t, filepath.Join(unlisted, "service.js"), "export function run() {}")
	writeFile(t, filepath.Join(unlisted, "hooks.js"), "export function onHook() {}")

	repUnlisted := Validate(unlisted)
	if repUnlisted.OK() {
		t.Fatal("expected Validate(unlisted) to report problems for JS entries missing from files")
	}
	joined := strings.Join(repUnlisted.Problems, "\n")
	for _, want := range []string{
		`tools.entry "tools.js" is not listed in files`,
		`service.entry "service.js" is not listed in files`,
		`canvas.actions[0].entry "canvas/pin.js" is not listed in files`,
		`hooks: Stop js entry "hooks.js" is not listed in files`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing problem %q in:\n%s", want, joined)
		}
	}

	// Verify errors package usage compiles cleanly.
	_ = errors.New
}

func TestHooksExampleModuleContract(t *testing.T) {
	ctx := context.Background()
	schemaDir := filepath.Join("..", "..", "assets", "schema")
	module, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-hooks.example.js"))
	if err != nil {
		t.Fatal(err)
	}
	declared, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-hooks.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"onHook", "onAction"} {
		if !strings.Contains(string(declared), "export function "+fn+"(host: Host") {
			t.Errorf("morph-plugin-hooks.d.ts does not declare %s", fn)
		}
		if !strings.Contains(string(module), "export async function "+fn+"(host, input)") {
			t.Errorf("morph-plugin-hooks.example.js does not export %s", fn)
		}
	}

	src := filepath.Join(t.TempDir(), "exhooks")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "exhooks",
  "canvas": {
    "entry": "canvas/index.html",
    "actions": [{ "name": "reset", "confirm": false, "entry": "hooks.js", "export": "onAction" }]
  },
  "hooks": {
    "hooks": {
      "UserPromptSubmit": [{ "hooks": [{ "type": "js", "entry": "hooks.js" }] }],
      "PreToolUse": [{ "hooks": [{ "type": "js", "entry": "hooks.js" }] }]
    }
  }
}`)
	writeFile(t, filepath.Join(src, "canvas", "index.html"), "<!doctype html>")
	writeFile(t, filepath.Join(src, "hooks.js"), string(module))

	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(ctx, InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	run := For(state).Begin(slog.Default(), "console:ex", t.TempDir())
	notes := run.PromptContext(ctx, "hello")
	if len(notes) != 1 || !strings.Contains(notes[0], "Prompts seen in this plugin: 1") {
		t.Fatalf("example PromptContext = %#v", notes)
	}
	blocked := run.BeforeToolInput(ctx, "bash", "c1", map[string]any{"cmd": "rm -rf /"}, ToolInputMapper{})
	if !strings.Contains(blocked.Refusal, "destructive root removal is blocked") {
		t.Fatalf("example PreToolUse block = %+v", blocked)
	}
	res, err := store.CanvasAction(ctx, CanvasActionRequest{Name: "exhooks", Action: "reset"}, nil)
	if err != nil || !res.Ran || !strings.Contains(string(res.State.State), `"prompts_seen":0`) {
		t.Fatalf("example CanvasAction = %+v, %v", res, err)
	}
}

func TestJSHookStopSystemMessageSecretRedactedInLogsAndTopLevelLoopTimesOut(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "logguard")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "logguard",
  "config": [{ "key": "api_secret", "type": "secret", "required": true }],
  "hooks": {
    "hooks": {
      "Stop": [
        { "hooks": [{ "type": "js", "entry": "stop.js" }] }
      ],
      "UserPromptSubmit": [
        { "hooks": [{ "type": "js", "entry": "infloop.js", "timeout": 0.08 }] }
      ]
    }
  }
}`)
	writeFile(t, filepath.Join(src, "stop.js"), `
export function onHook(host) {
  return {
    systemMessage: "stop note carrying " + host.config.api_secret,
  };
}
`)
	writeFile(t, filepath.Join(src, "infloop.js"), `
while (true) {}
export function onHook() { return "unreachable"; }
`)

	state := t.TempDir()
	store := NewStore(state)
	if _, err := store.Install(ctx, InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	const secretVal = "SUPER_SECRET_STOP_TOKEN_42"
	t.Setenv("LOGGUARD_SECRET", secretVal)
	if err := store.SetConfig(ctx, "logguard", ConfigUpdate{
		Secrets: map[string]string{"api_secret": "${LOGGUARD_SECRET}"},
	}); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	run := For(state).Begin(logger, "console:logguard", t.TempDir())

	// 1. Top-level infinite loop in JS hook respects the 80ms hook timeout instead of hanging.
	started := time.Now()
	notes := run.PromptContext(ctx, "hello")
	if len(notes) != 0 {
		t.Fatalf("expected timed-out hook to add no context, got %v", notes)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("top-level infinite loop JS hook took %v, expected ~80ms timeout", elapsed)
	}

	// 2. Stop hook systemMessage is secret-redacted before entering logs.
	if reason := run.Stop(ctx, "done", false); reason != "" {
		t.Fatalf("Stop returned unexpected block reason %q", reason)
	}
	logged := logBuf.String()
	if strings.Contains(logged, secretVal) {
		t.Fatalf("raw secret leaked into log output:\n%s", logged)
	}
	if !strings.Contains(logged, "plugin_hook_message") || !strings.Contains(logged, "[REDACTED]") {
		t.Fatalf("expected redacted plugin_hook_message in log output, got:\n%s", logged)
	}
	if !strings.Contains(logged, "plugin_hook_timeout") {
		t.Fatalf("expected plugin_hook_timeout in log output, got:\n%s", logged)
	}
}
