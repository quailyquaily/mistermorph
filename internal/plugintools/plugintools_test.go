package plugintools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/tools"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func installPlugin(t *testing.T, stateDir, source string) *plugins.Store {
	t.Helper()
	store := plugins.NewStore(stateDir)
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: source, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestPluginToolsExecuteSchemaDeferredRedactionAndLimits(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()

	// Plugin 1: standard tools (string + object results, schema validation, secret redaction, duplicate skip).
	srcA := filepath.Join(t.TempDir(), "notes.core")
	writeFile(t, filepath.Join(srcA, plugins.NativeManifest), `{
  "name": "notes.core",
  "config": [
    { "key": "api_key", "type": "secret", "required": true }
  ],
  "tools": {
    "entry": "tools.js",
    "description": "Manage local notes."
  }
}`)
	writeFile(t, filepath.Join(srcA, "tools.js"), `
export const tools = [
  {
    name: "greet",
    description: "Returns a greeting string.",
    schema: {
      type: "object",
      required: ["who"],
      properties: { who: { type: "string" } },
      additionalProperties: false,
    },
  },
  {
    name: "greet",
    description: "Duplicate should be skipped.",
  },
  {
    name: "BadName",
    description: "Invalid uppercase name should be skipped.",
  },
  {
    name: "inspect_ctx",
    description: "Returns an object summarizing the call context.",
  },
  {
    name: "leak_error",
    description: "Throws an error containing the secret.",
  },
];

export async function execute(host, req) {
  if (req.name === "greet") {
    const count = ((await host.storage.get("calls")) || 0) + 1;
    await host.storage.set("calls", count);
    return "Hello " + req.args.who + " (#" + count + ") key=" + host.config.api_key;
  }
  if (req.name === "inspect_ctx") {
    return {
      session_id: req.session_id,
      cwd: req.cwd,
      audience: req.audience ? req.audience.kind : "none",
    };
  }
  if (req.name === "leak_error") {
    throw new Error("auth failed for " + host.config.api_key);
  }
  return null;
}
`)

	// Plugin 2: on_demand -> Deferred() == true.
	srcB := filepath.Join(t.TempDir(), "extra")
	writeFile(t, filepath.Join(srcB, plugins.NativeManifest), `{
  "name": "extra",
  "tools": {
    "entry": "tools.js",
    "on_demand": true
  }
}`)
	writeFile(t, filepath.Join(srcB, "tools.js"), `
export const tools = [
  { name: "ping", description: "Pings extra." }
];
export function execute() { return { ok: true }; }
`)

	// Plugin 3: >32 tools -> rejected/skipped with warning, does not break other plugins.
	srcC := filepath.Join(t.TempDir(), "too-many")
	writeFile(t, filepath.Join(srcC, plugins.NativeManifest), `{
  "name": "too-many",
  "tools": { "entry": "tools.js" }
}`)
	var manyBuilder strings.Builder
	manyBuilder.WriteString("export const tools = [\n")
	for i := 0; i < 33; i++ {
		fmt.Fprintf(&manyBuilder, "  { name: \"t_%d\", description: \"Tool %d\" },\n", i, i)
	}
	manyBuilder.WriteString("];\nexport function execute() { return \"ok\"; }\n")
	writeFile(t, filepath.Join(srcC, "tools.js"), manyBuilder.String())

	store := installPlugin(t, state, srcA)
	installPlugin(t, state, srcB)
	installPlugin(t, state, srcC)

	t.Setenv("NOTES_CORE_KEY", "SECRET_XYZ_777")
	if err := store.SetConfig(ctx, "notes.core", plugins.ConfigUpdate{
		Secrets: map[string]string{"api_key": "${NOTES_CORE_KEY}"},
	}); err != nil {
		t.Fatal(err)
	}

	mgr := For(state)
	t.Cleanup(mgr.Close)

	providers := mgr.Active(ctx, slog.Default())
	if len(providers) != 2 {
		t.Fatalf("expected 2 valid tool providers (too-many skipped), got %d", len(providers))
	}

	reg := tools.NewRegistry()
	callCtx := CallContext{
		SessionID: "sess-123",
		CWD:       "/workspace/demo",
		Audience:  plugins.Audience{Kind: "owner"},
	}
	for _, p := range providers {
		for _, tool := range p.Tools(callCtx) {
			if err := reg.Register(tool); err != nil {
				t.Fatalf("register %s: %v", tool.Name(), err)
			}
		}
	}

	// Verify normalized registration names and duplicate/invalid filtering.
	greetTool, ok := reg.Get("plugin_notes_core__greet")
	if !ok {
		t.Fatalf("missing plugin_notes_core__greet in %s", reg.ToolNames())
	}
	if tools.IsDeferred(greetTool) {
		t.Fatal("expected notes.core greet tool not to be deferred")
	}
	if _, bad := reg.Get("plugin_notes_core__BadName"); bad {
		t.Fatal("invalid uppercase tool name should have been skipped")
	}

	pingTool, ok := reg.Get("plugin_extra__ping")
	if !ok || !tools.IsDeferred(pingTool) {
		t.Fatalf("plugin_extra__ping: ok=%v deferred=%v", ok, tools.IsDeferred(pingTool))
	}

	// Verify $plugin_<plugin> reference resolution.
	refs := ReferencedToolNames("Use $plugin_extra and $plugin_notes.core please.", reg)
	if len(refs) != 4 {
		t.Fatalf("ReferencedToolNames = %v, want 4 tools", refs)
	}

	// Execute string return + secret redaction in result + storage persistence.
	outStr, err := greetTool.Execute(ctx, map[string]any{"who": "Ada"})
	if err != nil {
		t.Fatalf("greet Execute: %v", err)
	}
	if outStr != "Hello Ada (#1) key=[REDACTED]" {
		t.Fatalf("greet output = %q", outStr)
	}

	// Schema validation failure names the tool.
	if _, err := greetTool.Execute(ctx, map[string]any{"wrong": 1}); err == nil || !strings.Contains(err.Error(), "plugin_notes_core__greet") {
		t.Fatalf("expected schema validation error naming tool, got: %v", err)
	}

	// Execute object return -> JSON stringified.
	inspectTool, _ := reg.Get("plugin_notes_core__inspect_ctx")
	outJSON, err := inspectTool.Execute(ctx, nil)
	if err != nil {
		t.Fatalf("inspect_ctx Execute: %v", err)
	}
	if !strings.Contains(outJSON, `"session_id":"sess-123"`) || !strings.Contains(outJSON, `"audience":"owner"`) {
		t.Fatalf("inspect_ctx JSON = %s", outJSON)
	}

	// Thrown error redacts secret.
	leakTool, _ := reg.Get("plugin_notes_core__leak_error")
	if _, err := leakTool.Execute(ctx, nil); err == nil || strings.Contains(err.Error(), "SECRET_XYZ_777") || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected redacted error, got: %v", err)
	}
}

func TestToolsExampleModuleContract(t *testing.T) {
	ctx := context.Background()
	schemaDir := filepath.Join("..", "..", "assets", "schema")
	module, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-tools.example.js"))
	if err != nil {
		t.Fatal(err)
	}
	declared, err := os.ReadFile(filepath.Join(schemaDir, "morph-plugin-tools.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(declared), "export const tools:") || !strings.Contains(string(declared), "export function execute(host: Host, req: ToolExecuteRequest)") {
		t.Fatalf("morph-plugin-tools.d.ts missing expected declarations")
	}
	if !strings.Contains(string(module), "export const tools =") || !strings.Contains(string(module), "export async function execute(host, req)") {
		t.Fatalf("morph-plugin-tools.example.js missing expected exports")
	}

	src := filepath.Join(t.TempDir(), "extools")
	writeFile(t, filepath.Join(src, plugins.NativeManifest), `{"name":"extools","tools":{"entry":"tools.js"}}`)
	writeFile(t, filepath.Join(src, "tools.js"), string(module))
	state := t.TempDir()
	installPlugin(t, state, src)

	mgr := For(state)
	t.Cleanup(mgr.Close)
	providers := mgr.Active(ctx, slog.Default())
	if len(providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(providers))
	}
	reg := tools.NewRegistry()
	for _, tool := range providers[0].Tools(CallContext{SessionID: "s1", CWD: t.TempDir(), Audience: plugins.Audience{Kind: "owner"}}) {
		if err := reg.Register(tool); err != nil {
			t.Fatal(err)
		}
	}
	saveTool, ok := reg.Get("plugin_extools__save_note")
	if !ok {
		t.Fatal("missing plugin_extools__save_note")
	}
	if out, err := saveTool.Execute(ctx, map[string]any{"tag": "todo", "text": "ship FT374"}); err != nil || !strings.Contains(out, `"saved":true`) {
		t.Fatalf("save_note = %q, %v", out, err)
	}
	listTool, _ := reg.Get("plugin_extools__list_notes")
	if out, err := listTool.Execute(ctx, nil); err != nil || !strings.Contains(out, `"ship FT374"`) {
		t.Fatalf("list_notes = %q, %v", out, err)
	}
}

func TestPluginToolsCancelStopsSideEffectsAndHelperEditReloadsVM(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	src := filepath.Join(t.TempDir(), "helpertools")
	writeFile(t, filepath.Join(src, plugins.NativeManifest), `{
  "name": "helpertools",
  "tools": { "entry": "tools.js" }
}`)
	writeFile(t, filepath.Join(src, "helper.js"), `export const VERSION = "v1";`)
	writeFile(t, filepath.Join(src, "tools.js"), `
import { VERSION } from "./helper.js";
export const tools = [
  { name: "ver", description: "Returns helper version." },
  { name: "slow_write", description: "Sleeps then writes canvas state." }
];
export async function execute(host, req) {
  if (req.name === "slow_write") {
    await host.sleep(100);
    await host.canvas.writeState({ leaked: true });
    return "wrote";
  }
  return VERSION;
}
`)
	store := installPlugin(t, state, src)
	mgr := For(state)
	t.Cleanup(mgr.Close)

	callTool := func(callCtx context.Context, name string) (string, error) {
		providers := mgr.Active(context.Background(), slog.Default())
		if len(providers) != 1 {
			t.Fatalf("providers = %d, want 1", len(providers))
		}
		for _, tool := range providers[0].Tools(CallContext{SessionID: "s", CWD: t.TempDir()}) {
			if tool.Name() == name {
				return tool.Execute(callCtx, nil)
			}
		}
		t.Fatalf("missing tool %s", name)
		return "", nil
	}

	// 1. Canceling slow_write stops subsequent host.canvas.writeState.
	shortCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	_, err := callTool(shortCtx, "plugin_helpertools__slow_write")
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow_write err = %v, want context.DeadlineExceeded", err)
	}
	time.Sleep(140 * time.Millisecond)
	if _, statErr := os.Stat(filepath.Join(store.DataDir("helpertools"), plugins.CanvasStateFile)); !os.IsNotExist(statErr) {
		t.Fatalf("canceled tool call unexpectedly wrote state.json: err=%v", statErr)
	}

	// 2. Helper file edit is detected without touching tools.js or manifest.
	gotV1, err := callTool(ctx, "plugin_helpertools__ver")
	if err != nil || gotV1 != "v1" {
		t.Fatalf("ver before helper edit = %q, %v", gotV1, err)
	}
	time.Sleep(10 * time.Millisecond)
	writeFile(t, filepath.Join(src, "helper.js"), `export const VERSION = "v2-updated";`)
	gotV2, err := callTool(ctx, "plugin_helpertools__ver")
	if err != nil || gotV2 != "v2-updated" {
		t.Fatalf("ver after helper edit = %q, %v (want v2-updated)", gotV2, err)
	}
}
