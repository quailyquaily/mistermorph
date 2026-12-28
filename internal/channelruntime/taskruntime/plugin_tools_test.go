package taskruntime

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/pluginservice"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func writePluginTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunExecutesPluginJSToolsThroughHooksSearchAndService(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	t.Cleanup(plugintools.For(stateDir).Close)
	t.Cleanup(pluginservice.For(stateDir).Close)

	// Plugin 1: direct JS tool + PreToolUse/PostToolUse JS hooks + background JS service.
	notesSrc := filepath.Join(t.TempDir(), "notes")
	writePluginTestFile(t, filepath.Join(notesSrc, plugins.NativeManifest), `{
  "name": "notes",
  "tools": { "entry": "tools.js" },
  "service": { "entry": "service.js" },
  "hooks": {
    "hooks": {
      "PreToolUse": [
        {
          "matcher": "plugin_notes__add",
          "hooks": [{ "type": "js", "entry": "hooks.js", "export": "preAdd" }]
        }
      ],
      "PostToolUse": [
        {
          "matcher": "plugin_notes__add",
          "hooks": [{ "type": "js", "entry": "hooks.js", "export": "postAdd" }]
        }
      ]
    }
  }
}`)
	writePluginTestFile(t, filepath.Join(notesSrc, "tools.js"), `
export const tools = [
  {
    name: "add",
    description: "Adds a note.",
    schema: {
      type: "object",
      required: ["text"],
      properties: { text: { type: "string" } },
      additionalProperties: false,
    },
  },
];
export function execute(host, req) {
  return { saved: req.args.text };
}
`)
	writePluginTestFile(t, filepath.Join(notesSrc, "hooks.js"), `
export function preAdd(host, input) {
  return {
    hookSpecificOutput: {
      hookEventName: "PreToolUse",
      updatedInput: { text: input.tool_input.text + " [hooked]" },
    },
  };
}
export function postAdd() {
  return "post-hook-note";
}
`)
	writePluginTestFile(t, filepath.Join(notesSrc, "service.js"), `
export async function run(host, signal) {
  await host.canvas.writeState({ bg_running: true });
  while (!signal.aborted) {
    await host.sleep(60000);
  }
}
`)

	// Plugin 2: on_demand JS tool (hidden behind tool_search unless searched or $plugin_vault referenced).
	vaultSrc := filepath.Join(t.TempDir(), "vault")
	writePluginTestFile(t, filepath.Join(vaultSrc, plugins.NativeManifest), `{
  "name": "vault",
  "tools": {
    "entry": "tools.js",
    "on_demand": true,
    "description": "Vault lookup tools."
  }
}`)
	writePluginTestFile(t, filepath.Join(vaultSrc, "tools.js"), `
export const tools = [
  { name: "lookup", description: "Looks up an entry in vault." }
];
export function execute() { return "found"; }
`)

	if _, err := store.Install(ctx, plugins.InstallOptions{Source: notesSrc, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Install(ctx, plugins.InstallOptions{Source: vaultSrc, FromPerson: true}); err != nil {
		t.Fatal(err)
	}

	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	runWithTask := func(paths runtimepaths.Paths, task string, results []llm.Result) *scriptedClient {
		t.Helper()
		client := &scriptedClient{results: results}
		rt, err := Bootstrap(depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.Default(), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			RuntimePaths:    paths,
			RuntimeToolsConfig: toolsutil.RuntimeToolsRegisterConfig{
				ToolSearch: toolsutil.ToolSearchConfig{Enabled: true},
			},
			PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
		}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 5}})
		if err != nil {
			t.Fatalf("Bootstrap() error = %v", err)
		}
		runCtx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "console", ConversationKey: "console:js-e2e"})
		if _, err := rt.Run(runCtx, RunRequest{Task: task}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		return client
	}

	activePaths := runtimepaths.Paths{
		CheckpointRoot: stateDir,
		StateDir:       stateDir,
		PluginsDir:     filepath.Join(stateDir, "plugins"),
	}

	// 1. Ordinary run with tool_search on: plugin_notes__add is visible; plugin_vault__lookup (on_demand) is hidden;
	// calling plugin_notes__add passes through PreToolUse updatedInput and PostToolUse context!
	client := runWithTask(activePaths, "add a note", []llm.Result{
		{
			ToolCalls: []llm.ToolCall{{
				ID:        "tc_1",
				Name:      "plugin_notes__add",
				Arguments: map[string]any{"text": "buy tea"},
			}},
		},
		{Text: `{"type":"final","output":"done"}`},
	})
	if len(client.requests) < 2 {
		t.Fatalf("expected >= 2 LLM requests, got %d", len(client.requests))
	}
	if !hasRequestTool(client.requests[0], "plugin_notes__add") {
		t.Fatalf("expected plugin_notes__add visible in initial request: %v", requestTools(client.requests[0]))
	}
	if hasRequestTool(client.requests[0], "plugin_vault__lookup") {
		t.Fatalf("expected on_demand plugin_vault__lookup hidden behind tool_search in initial request")
	}
	if !hasRequestTool(client.requests[0], "tool_search") {
		t.Fatalf("expected tool_search registered when deferred plugin tool exists")
	}
	// Verify tool result seen in 2nd LLM request carries both PreToolUse rewritten input and PostToolUse note.
	var sawHookedResult bool
	for _, msg := range client.requests[1].Messages {
		if strings.Contains(msg.Content, `buy tea [hooked]`) && strings.Contains(msg.Content, `post-hook-note`) {
			sawHookedResult = true
		}
	}
	if !sawHookedResult {
		t.Fatalf("second request messages did not contain PreToolUse+PostToolUse JS hook effects: %+v", client.requests[1].Messages)
	}

	// Background service should also have reconciled and written state.json.
	svcState := filepath.Join(store.DataDir("notes"), plugins.CanvasStateFile)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if b, err := os.ReadFile(svcState); err == nil && strings.Contains(string(b), `"bg_running":true`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background service did not start on run beginPlugins")
		}
	}

	// 2. tool_search discovers on_demand plugin_vault__lookup and makes it visible on step 2.
	searchClient := runWithTask(activePaths, "find vault tool", []llm.Result{
		{
			ToolCalls: []llm.ToolCall{{
				ID:        "ts_1",
				Name:      "tool_search",
				Arguments: map[string]any{"query": "vault"},
			}},
		},
		{Text: `{"type":"final","output":"done"}`},
	})
	if len(searchClient.requests) < 2 || !hasRequestTool(searchClient.requests[1], "plugin_vault__lookup") {
		t.Fatalf("expected tool_search to expose plugin_vault__lookup on step 2")
	}

	// 3. Explicit $plugin_vault reference makes on_demand plugin_vault__lookup visible on turn 1.
	refClient := runWithTask(activePaths, "check $plugin_vault now", nil)
	if !hasRequestTool(refClient.requests[0], "plugin_vault__lookup") {
		t.Fatalf("expected $plugin_vault to expose plugin_vault__lookup, got %v", requestTools(refClient.requests[0]))
	}

	// 4. With plugins off (empty PluginsDir), neither JS plugin tools nor background services stay up.
	offClient := runWithTask(runtimepaths.Paths{CheckpointRoot: stateDir, StateDir: stateDir}, "hello", nil)
	if hasRequestTool(offClient.requests[0], "plugin_notes__add") {
		t.Fatal("plugin_notes__add exposed when plugins are disabled")
	}
	if running := pluginservice.For(stateDir).Running(); len(running) != 0 {
		t.Fatalf("expected 0 running background services when plugins disabled, got %v", running)
	}
}
