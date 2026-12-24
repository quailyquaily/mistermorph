package taskruntime

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func TestRunUsesInstalledPlugins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(t.TempDir(), "demo")
	write(filepath.Join(source, ".claude-plugin", "plugin.json"), `{"name":"demo"}`)
	write(filepath.Join(source, "skills", "greet", "SKILL.md"), "---\nname: greet\ndescription: Says hello.\n---\nHello.\n")
	write(filepath.Join(source, "hooks", "hooks.json"), `{"hooks":{
		"SessionStart":[{"hooks":[{"type":"command","command":"echo 'You have Demo.'"}]}],
		"UserPromptSubmit":[{"hooks":[{"type":"command","command":"echo \"one unread comment for $(grep -o '\"speaker\":\"[^\"]*\"')\""}]}],
		"Stop":[{"hooks":[{"type":"command","command":"grep -q '\"stop_hook_active\":true' || echo '{\"decision\":\"block\",\"reason\":\"check the page first\"}'"}]}],
		"TurnEnd":[{"hooks":[{"type":"command","command":"cat > \"$CLAUDE_PLUGIN_DATA/turn.tmp\" && mv \"$CLAUDE_PLUGIN_DATA/turn.tmp\" \"$CLAUDE_PLUGIN_DATA/turn.json\""}]}]
	}}`)
	stateDir := t.TempDir()
	if _, err := plugins.NewStore(stateDir).Install(context.Background(), plugins.InstallOptions{Source: source}); err != nil {
		t.Fatal(err)
	}

	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	run := func(paths runtimepaths.Paths) *scriptedClient {
		t.Helper()
		// The Stop hook sends the first answer back, so the second is the one the person gets.
		client := &scriptedClient{results: []llm.Result{{Text: `{"type":"final","output":"a first draft"}`}}}
		rt, err := Bootstrap(depsutil.CommonDependencies{
			Logger:          func() (*slog.Logger, error) { return slog.Default(), nil },
			LogOptions:      func() agent.LogOptions { return agent.LogOptions{} },
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return route, nil },
			CreateLLMClient: func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
			Registry:        func() *tools.Registry { return tools.NewRegistry() },
			RuntimePaths:    paths,
			PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
				return agent.DefaultPromptSpec(), nil, nil
			},
		}, BootstrapOptions{AgentConfig: agent.Config{MaxSteps: 5}})
		if err != nil {
			t.Fatalf("Bootstrap() error = %v", err)
		}
		ctx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "console", ConversationKey: "console:t1"})
		who := audience.Conversation("tg:-100")
		who.Speaker = "tg:42"
		ctx = audience.NewContext(ctx, who)
		if _, err := rt.Run(ctx, RunRequest{Task: "make a page"}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		return client
	}
	all := func(req llm.Request) string {
		var b strings.Builder
		for _, m := range req.Messages {
			b.WriteString(m.Role + ": " + m.Content + "\n")
		}
		return b.String()
	}

	on := run(runtimepaths.Paths{CheckpointRoot: stateDir, StateDir: stateDir, PluginsDir: filepath.Join(stateDir, "plugins")})
	if len(on.requests) != 2 {
		t.Fatalf("requests = %d, want 2: the stop hook keeps the run going once", len(on.requests))
	}
	system := on.requests[0].Messages[0].Content
	for _, want := range []string{"demo:greet", filepath.Join(source, "skills", "greet", "SKILL.md"), "## Plugins", "You have Demo."} {
		if !strings.Contains(system, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	if first := all(on.requests[0]); !strings.Contains(first, `one unread comment for "speaker":"tg:42"`) {
		t.Errorf("the UserPromptSubmit note did not reach the model:\n%s", first)
	}
	if second := all(on.requests[1]); !strings.Contains(second, "check the page first") {
		t.Errorf("the stop hook's reason did not reach the model")
	}

	// TurnEnd hears the exchange once, in the background, with the reply that was final.
	turnFile := filepath.Join(plugins.NewStore(stateDir).DataDir("demo"), "turn.json")
	var turn map[string]any
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if data, err := os.ReadFile(turnFile); err == nil {
			if err := json.Unmarshal(data, &turn); err != nil {
				t.Fatalf("TurnEnd input: %v: %s", err, data)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the TurnEnd hook did not run")
		}
	}
	if turn["hook_event_name"] != "TurnEnd" || turn["prompt"] != "make a page" || turn["last_assistant_message"] != "done" {
		t.Errorf("TurnEnd input = %v", turn)
	}
	if who, _ := turn["audience"].(map[string]any); who["speaker"] != "tg:42" {
		t.Errorf("TurnEnd audience = %v", turn["audience"])
	}
	if err := os.Remove(turnFile); err != nil {
		t.Fatal(err)
	}

	off := run(runtimepaths.Paths{CheckpointRoot: stateDir, StateDir: stateDir})
	if len(off.requests) != 1 || strings.Contains(all(off.requests[0]), "Demo") {
		t.Fatalf("plugins reached a run with plugins off")
	}
}
