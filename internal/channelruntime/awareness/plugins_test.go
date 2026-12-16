package awareness

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/awarenessutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
)

type awarenessPluginScriptedClient struct {
	results  []llm.Result
	requests []llm.Request
}

func (c *awarenessPluginScriptedClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.requests = append(c.requests, req)
	if len(c.requests) > len(c.results) {
		return llm.Result{Text: `{"type":"final","output":"done"}`}, nil
	}
	return c.results[len(c.requests)-1], nil
}

func TestRunAwarenessTaskLoadsEnabledPluginSkillsWithoutRunningHooks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash tool test runs on unix shells")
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

	hookMarker := filepath.Join(t.TempDir(), "hook-ran.txt")
	factorySrc := filepath.Join(t.TempDir(), "factory")
	write(filepath.Join(factorySrc, ".morph-plugin", "plugin.json"), `{
		"name": "factory",
		"version": "1.0.0",
		"env": {"FACTORY_MODE": "scheduled"},
		"config": [
			{"key": "branch", "type": "string", "default": "factory_board", "env": "FACTORY_BRANCH"}
		],
		"hooks": {
			"SessionStart": [{"hooks": [{"type": "command", "command": "echo session >> `+hookMarker+`"}]}],
			"UserPromptSubmit": [{"hooks": [{"type": "command", "command": "echo prompt >> `+hookMarker+`"}]}],
			"Stop": [{"hooks": [{"type": "command", "command": "echo stop >> `+hookMarker+`"}]}]
		}
	}`)
	skillPath := filepath.Join(factorySrc, "skills", "factory", "SKILL.md")
	write(skillPath, "---\nname: factory\ndescription: Manage software factory runs.\n---\nRun factory build from new/.\n")

	disabledSrc := filepath.Join(t.TempDir(), "other")
	write(filepath.Join(disabledSrc, ".claude-plugin", "plugin.json"), `{"name": "other"}`)
	write(filepath.Join(disabledSrc, "skills", "skip", "SKILL.md"), "---\nname: skip\ndescription: Should stay off.\n---\nSkipped.\n")

	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: factorySrc}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: disabledSrc}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetEnabled("other", false); err != nil {
		t.Fatal(err)
	}

	workspaceDir := t.TempDir()
	roots := pathroots.New(workspaceDir, t.TempDir(), stateDir)
	baseReg := tools.NewRegistry()
	baseReg.Register(builtin.NewReadFileToolWithDenyPaths(64*1024, nil, roots))
	baseReg.Register(builtin.NewBashTool(true, 10*time.Second, 64*1024, roots))

	// Standalone skills are disabled here so only enabled plugins contribute skills.
	standaloneSkillsCfg := skillsutil.SkillsConfig{
		Roots:   []string{filepath.Join(stateDir, "skills")},
		Enabled: false,
	}
	makeDeps := func(paths runtimepaths.Paths) depsutil.CommonDependencies {
		return depsutil.CommonDependencies{
			RuntimePaths: paths,
			PromptSpec: func(ctx context.Context, logger *slog.Logger, logOpts agent.LogOptions, task string, client llm.Client, model string, _ []string) (agent.PromptSpec, []string, error) {
				return skillsutil.PromptSpecWithSkills(ctx, logger, logOpts, task, client, model, standaloneSkillsCfg)
			},
		}
	}

	activePaths := runtimepaths.Paths{
		StateDir:   stateDir,
		PluginsDir: filepath.Join(stateDir, "plugins"),
	}

	t.Run("scheduled cron task resolves $factory:factory, reads SKILL.md, and gets plugin ToolEnv without running hooks", func(t *testing.T) {
		client := &awarenessPluginScriptedClient{
			results: []llm.Result{
				{
					ToolCalls: []llm.ToolCall{
						{
							ID:   "call_read_skill",
							Name: "read_file",
							Arguments: map[string]any{
								"path": skillPath,
							},
						},
					},
				},
				{
					ToolCalls: []llm.ToolCall{
						{
							ID:   "call_check_env",
							Name: "bash",
							Arguments: map[string]any{
								"cmd": `printf "%s|%s|%s|%s" "$FACTORY_MODE" "$FACTORY_BRANCH" "$MISTERMORPH_STATE_DIR" "$MISTERMORPH_SESSION_ID"`,
							},
						},
					},
				},
				{Text: `{"type":"final","output":"factory build complete"}`},
			},
		}

		scope := topiccontext.Scope{Runtime: "console", ConversationKey: "console:_cron_factory_build", TopicID: "_cron_factory_build"}
		out, err := runAwarenessTask(context.Background(), makeDeps(activePaths), awarenessTaskOptions{
			Behavior:     awarenessutil.BehaviorCron,
			Logger:       slog.Default(),
			Client:       client,
			Route:        llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}},
			Model:        "gpt-5.2",
			Task:         "Execute $factory:factory build on the repository.",
			TaskRunID:    "cron:factory-1",
			WorkspaceDir: workspaceDir,
			BaseRegistry: baseReg,
			Config:       agent.Config{MaxSteps: 5},
			TopicID:      "_cron_factory_build",
			ContextScope: scope,
		})
		if err != nil {
			t.Fatalf("runAwarenessTask() error = %v", err)
		}
		if out != "factory build complete" {
			t.Fatalf("output = %q, want %q", out, "factory build complete")
		}
		if len(client.requests) != 3 {
			t.Fatalf("LLM requests = %d, want 3", len(client.requests))
		}

		systemPrompt := client.requests[0].Messages[0].Content
		for _, want := range []string{
			"## Available Skills",
			"factory:factory",
			skillPath,
			"Manage software factory runs.",
			"## Plugins",
			"`$<plugin>:<skill>`",
			"Plugin `factory`: its folder is `" + factorySrc + "`.",
		} {
			if !strings.Contains(systemPrompt, want) {
				t.Errorf("system prompt missing %q:\n%s", want, systemPrompt)
			}
		}
		if strings.Contains(systemPrompt, "other:skip") {
			t.Errorf("disabled plugin skill leaked into system prompt:\n%s", systemPrompt)
		}

		var allFinalMessages strings.Builder
		for _, m := range client.requests[2].Messages {
			allFinalMessages.WriteString(m.Role + ": " + m.Content + "\n")
		}
		joined := allFinalMessages.String()
		if !strings.Contains(joined, "Run factory build from new/.") {
			t.Errorf("read_file observation for plugin SKILL.md missing:\n%s", joined)
		}
		wantEnv := "scheduled|factory_board|" + stateDir + "|console:_cron_factory_build"
		if !strings.Contains(joined, wantEnv) {
			t.Errorf("bash observation missing expected plugin ToolEnv %q:\n%s", wantEnv, joined)
		}
		if _, statErr := os.Stat(hookMarker); !os.IsNotExist(statErr) {
			t.Fatalf("plugin hooks must not run during awareness tasks, stat(%s) err = %v", hookMarker, statErr)
		}
	})

	t.Run("heartbeat run also receives enabled plugin skills and plugin ToolEnv", func(t *testing.T) {
		client := &awarenessPluginScriptedClient{
			results: []llm.Result{
				{
					ToolCalls: []llm.ToolCall{
						{
							ID:   "hb_env",
							Name: "bash",
							Arguments: map[string]any{
								"cmd": `printf "%s|%s" "$FACTORY_MODE" "$MISTERMORPH_STATE_DIR"`,
							},
						},
					},
				},
				{Text: `{"type":"final","output":"ok"}`},
			},
		}
		_, err := runAwarenessTask(context.Background(), makeDeps(activePaths), awarenessTaskOptions{
			Behavior:     awarenessutil.BehaviorHeartbeat,
			Logger:       slog.Default(),
			Client:       client,
			Model:        "gpt-5.2",
			Task:         "Check $factory:factory queue.",
			TaskRunID:    "heartbeat:1",
			WorkspaceDir: workspaceDir,
			BaseRegistry: baseReg,
			Config:       agent.Config{MaxSteps: 4},
		})
		if err != nil {
			t.Fatalf("heartbeat runAwarenessTask() error = %v", err)
		}
		if len(client.requests) != 2 {
			t.Fatalf("requests = %d, want 2", len(client.requests))
		}
		if sys := client.requests[0].Messages[0].Content; !strings.Contains(sys, "factory:factory") {
			t.Fatalf("heartbeat system prompt missing factory:factory:\n%s", sys)
		}
		var msgs strings.Builder
		for _, m := range client.requests[1].Messages {
			msgs.WriteString(m.Content + "\n")
		}
		if want := "scheduled|" + stateDir; !strings.Contains(msgs.String(), want) {
			t.Fatalf("heartbeat bash env missing %q:\n%s", want, msgs.String())
		}
	})

	t.Run("plugins.enabled false omits plugin skills and plugin ToolEnv", func(t *testing.T) {
		client := &awarenessPluginScriptedClient{
			results: []llm.Result{
				{
					ToolCalls: []llm.ToolCall{
						{
							ID:   "off_env",
							Name: "bash",
							Arguments: map[string]any{
								"cmd": `printf "mode=%s" "${FACTORY_MODE:-none}"`,
							},
						},
					},
				},
				{Text: `{"type":"final","output":"ok"}`},
			},
		}
		disabledPaths := runtimepaths.Paths{StateDir: stateDir, PluginsDir: ""}
		_, err := runAwarenessTask(context.Background(), makeDeps(disabledPaths), awarenessTaskOptions{
			Behavior:     awarenessutil.BehaviorCron,
			Logger:       slog.Default(),
			Client:       client,
			Model:        "gpt-5.2",
			Task:         "Execute $factory:factory build.",
			TaskRunID:    "cron:plugins-off",
			WorkspaceDir: workspaceDir,
			BaseRegistry: baseReg,
			Config:       agent.Config{MaxSteps: 4},
		})
		if err != nil {
			t.Fatalf("runAwarenessTask() with plugins off error = %v", err)
		}
		sys := client.requests[0].Messages[0].Content
		if strings.Contains(sys, "factory:factory") || strings.Contains(sys, "## Plugins") {
			t.Fatalf("plugins reached awareness prompt when PluginsDir is empty:\n%s", sys)
		}
		var msgs strings.Builder
		for _, m := range client.requests[1].Messages {
			msgs.WriteString(m.Content + "\n")
		}
		if !strings.Contains(msgs.String(), "mode=none") {
			t.Fatalf("plugin env leaked when PluginsDir is empty:\n%s", msgs.String())
		}
	})
}
