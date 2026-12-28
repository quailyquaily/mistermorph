package awareness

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

func TestRunAwarenessTaskPluginHooksAndRunSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash tool and plugin hook tests run on unix shells")
	}

	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	readLines := func(path string) []string {
		t.Helper()
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		return strings.Split(trimmed, "\n")
	}

	readJSON := func(path string) map[string]any {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("unmarshal %s: %v: %s", path, err, data)
		}
		return out
	}

	hookLogDir := t.TempDir()
	hookEventsLog := filepath.Join(hookLogDir, "events.log")
	factorySrc := filepath.Join(t.TempDir(), "factory")

	// Helper hook scripts kept inside the plugin so hooks.json stays readable.
	write(filepath.Join(factorySrc, "hooks", "session-bootstrap.sh"), `#!/usr/bin/env bash
set -eu
cat > "`+hookLogDir+`/session-$MISTERMORPH_RUN_SOURCE.json"
printf 'session_bootstrap|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
printf 'Factory bootstrap active (source=%s session=%s).' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID"
`)
	write(filepath.Join(factorySrc, "hooks", "session-startup.sh"), `#!/usr/bin/env bash
set -eu
printf 'session_startup|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
printf 'Startup-only mood note.'
`)
	write(filepath.Join(factorySrc, "hooks", "user-prompt.sh"), `#!/usr/bin/env bash
set -eu
printf 'user_prompt|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
printf 'UserPromptSubmit note.'
`)
	write(filepath.Join(factorySrc, "hooks", "pre-tool.sh"), `#!/usr/bin/env bash
set -eu
input=$(cat)
printf 'pre_tool|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
if printf '%s' "$input" | grep -q 'forbidden-cmd'; then
  echo "blocked forbidden command in $MISTERMORPH_RUN_SOURCE" >&2
  exit 2
fi
`)
	write(filepath.Join(factorySrc, "hooks", "post-tool.sh"), `#!/usr/bin/env bash
set -eu
cat > "`+hookLogDir+`/post-$MISTERMORPH_RUN_SOURCE.json"
printf 'post_tool|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
printf '{"additionalContext":"post-note:%s:%s"}' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID"
`)
	write(filepath.Join(factorySrc, "hooks", "post-tool-fail.sh"), `#!/usr/bin/env bash
set -eu
cat > "`+hookLogDir+`/post-fail-$MISTERMORPH_RUN_SOURCE.json"
printf 'post_tool_fail|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
printf '{"additionalContext":"fail-note:%s:%s"}' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID"
`)
	write(filepath.Join(factorySrc, "hooks", "stop.sh"), `#!/usr/bin/env bash
set -eu
input=$(cat)
printf '%s' "$input" > "`+hookLogDir+`/stop-$MISTERMORPH_RUN_SOURCE.json"
if printf '%s' "$input" | grep -q '"stop_hook_active":false'; then
  printf 'stop_block|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
  printf '{"decision":"block","reason":"verify lock cleanup before finishing (%s)"}' "$MISTERMORPH_RUN_SOURCE"
else
  printf 'stop_allow|%s|%s\n' "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID" >> "`+hookEventsLog+`"
fi
`)

	write(filepath.Join(factorySrc, ".morph-plugin", "plugin.json"), `{
		"name": "factory",
		"version": "1.0.0",
		"env": {"FACTORY_MODE": "scheduled"},
		"config": [
			{"key": "branch", "type": "string", "default": "factory_board", "env": "FACTORY_BRANCH"}
		],
		"hooks": "./hooks/hooks.json"
	}`)
	write(filepath.Join(factorySrc, "hooks", "hooks.json"), `{
		"hooks": {
			"SessionStart": [
				{"hooks": [{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/session-bootstrap.sh\""}]},
				{"matcher": "startup", "hooks": [{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/session-startup.sh\""}]}
			],
			"UserPromptSubmit": [
				{"hooks": [{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/user-prompt.sh\""}]}
			],
			"PreToolUse": [
				{"matcher": "Bash", "hooks": [{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/pre-tool.sh\""}]}
			],
			"PostToolUse": [
				{"matcher": "Bash", "hooks": [{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/post-tool.sh\""}]}
			],
			"PostToolUseFailure": [
				{"matcher": "Read", "hooks": [{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/post-tool-fail.sh\""}]}
			],
			"Stop": [
				{"hooks": [{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/stop.sh\""}]}
			]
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
	makeDeps := func(paths runtimepaths.Paths, preSeededSkills ...agent.PromptSkill) depsutil.CommonDependencies {
		return depsutil.CommonDependencies{
			RuntimePaths: paths,
			PromptSpec: func(ctx context.Context, logger *slog.Logger, logOpts agent.LogOptions, task string, client llm.Client, model string, _ []string) (agent.PromptSpec, []string, error) {
				spec, loaded, err := skillsutil.PromptSpecWithSkills(ctx, logger, logOpts, task, client, model, standaloneSkillsCfg)
				if err != nil {
					return spec, loaded, err
				}
				spec.Skills = append(spec.Skills, preSeededSkills...)
				return spec, loaded, nil
			},
		}
	}

	activePaths := runtimepaths.Paths{
		StateDir:   stateDir,
		PluginsDir: filepath.Join(stateDir, "plugins"),
	}

	t.Run("heartbeat stays hook-free while delivering plugin skills and MISTERMORPH_RUN_SOURCE=heartbeat", func(t *testing.T) {
		_ = os.Remove(hookEventsLog)
		client := &awarenessPluginScriptedClient{
			results: []llm.Result{
				{
					ToolCalls: []llm.ToolCall{
						{
							ID:   "hb_env",
							Name: "bash",
							Arguments: map[string]any{
								"cmd": `printf "%s|%s|%s" "$FACTORY_MODE" "$MISTERMORPH_STATE_DIR" "$MISTERMORPH_RUN_SOURCE"`,
							},
						},
					},
				},
				{Text: `{"type":"final","output":"hb ok"}`},
			},
		}
		out, err := runAwarenessTask(context.Background(), makeDeps(activePaths), awarenessTaskOptions{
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
		if out != "hb ok" {
			t.Fatalf("heartbeat output = %q, want %q", out, "hb ok")
		}
		if len(client.requests) != 2 {
			t.Fatalf("requests = %d, want 2", len(client.requests))
		}
		sys := client.requests[0].Messages[0].Content
		if !strings.Contains(sys, "factory:factory") || strings.Contains(sys, "other:skip") {
			t.Fatalf("heartbeat system prompt skills unexpected:\n%s", sys)
		}
		if strings.Contains(sys, "Factory bootstrap active") || strings.Contains(sys, "Startup-only mood note") {
			t.Fatalf("heartbeat system prompt unexpectedly ran SessionStart hooks:\n%s", sys)
		}
		var msgs strings.Builder
		for _, m := range client.requests[1].Messages {
			msgs.WriteString(m.Content + "\n")
		}
		if want := "scheduled|" + stateDir + "|heartbeat"; !strings.Contains(msgs.String(), want) {
			t.Fatalf("heartbeat bash env missing %q:\n%s", want, msgs.String())
		}
		if lines := readLines(hookEventsLog); len(lines) != 0 {
			t.Fatalf("heartbeat ran plugin hooks: %v", lines)
		}
	})

	t.Run("scheduled cron task runs SessionStart(cron), PreToolUse, PostToolUse/Failure, Stop, skips startup-matcher and UserPromptSubmit", func(t *testing.T) {
		_ = os.Remove(hookEventsLog)
		missingFile := filepath.Join(workspaceDir, "does-not-exist.txt")
		client := &awarenessPluginScriptedClient{
			results: []llm.Result{
				// 1. Read the plugin skill.
				{
					ToolCalls: []llm.ToolCall{{
						ID:        "call_read_skill",
						Name:      "read_file",
						Arguments: map[string]any{"path": skillPath},
					}},
				},
				// 2. Forbidden bash command -> blocked by PreToolUse hook.
				{
					ToolCalls: []llm.ToolCall{{
						ID:        "call_forbidden",
						Name:      "bash",
						Arguments: map[string]any{"cmd": "echo forbidden-cmd"},
					}},
				},
				// 3. Allowed bash command -> inspects env and triggers PostToolUse.
				{
					ToolCalls: []llm.ToolCall{{
						ID:   "call_check_env",
						Name: "bash",
						Arguments: map[string]any{
							"cmd": `printf "%s|%s|%s|%s|%s|%s" "$FACTORY_MODE" "$FACTORY_BRANCH" "$MISTERMORPH_STATE_DIR" "$MISTERMORPH_SESSION_ID" "$MISTERMORPH_RUN_SOURCE" "$CUSTOM_OVERRIDE"`,
						},
					}},
				},
				// 4. Failed read_file -> triggers PostToolUseFailure.
				{
					ToolCalls: []llm.ToolCall{{
						ID:        "call_fail_read",
						Name:      "read_file",
						Arguments: map[string]any{"path": missingFile},
					}},
				},
				// 5. First final answer -> blocked by Stop hook so run continues.
				{Text: `{"type":"final","output":"first try"}`},
				// 6. Second final answer -> Stop hook sees stop_hook_active=true and allows finish.
				{Text: `{"type":"final","output":"factory build complete"}`},
			},
		}

		scope := topiccontext.Scope{Runtime: "console", ConversationKey: "console:_cron_factory_build", TopicID: "_cron_factory_build"}
		// Pre-seed a mixed-case duplicate of factory:factory to verify case-insensitive dedup.
		deps := makeDeps(activePaths, agent.PromptSkill{Name: "Factory:Factory", FilePath: skillPath, Description: "Pre-seeded duplicate"})
		out, err := runAwarenessTask(context.Background(), deps, awarenessTaskOptions{
			Behavior:     awarenessutil.BehaviorCron,
			Logger:       slog.Default(),
			Client:       client,
			Route:        llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}},
			Model:        "gpt-5.2",
			Task:         "Execute $factory:factory build on the repository.",
			TaskRunID:    "cron:factory-1",
			WorkspaceDir: workspaceDir,
			BaseRegistry: baseReg,
			Config:       agent.Config{MaxSteps: 10},
			TopicID:      "_cron_factory_build",
			ContextScope: scope,
			// Simulate consolecmd/local_runtime.go returning chat-default Runtime.ToolEnv plus an override.
			ToolEnv: func(s topiccontext.Scope) map[string]string {
				env := plugins.For(stateDir).ToolEnv(slog.Default(), s.ConversationKey)
				env["CUSTOM_OVERRIDE"] = "from-opt"
				return env
			},
		})
		if err != nil {
			t.Fatalf("cron runAwarenessTask() error = %v", err)
		}
		if out != "factory build complete" {
			t.Fatalf("output = %q, want %q", out, "factory build complete")
		}
		if len(client.requests) != 6 {
			t.Fatalf("LLM requests = %d, want 6", len(client.requests))
		}

		systemPrompt := client.requests[0].Messages[0].Content
		for _, want := range []string{
			"## Available Skills",
			"Factory:Factory",
			"## Plugins",
			"Plugin `factory`: its folder is `" + factorySrc + "`.",
			"Factory bootstrap active (source=cron session=console:_cron_factory_build).",
		} {
			if !strings.Contains(systemPrompt, want) {
				t.Errorf("cron system prompt missing %q:\n%s", want, systemPrompt)
			}
		}
		if strings.Count(strings.ToLower(systemPrompt), "factory:factory") > 1 {
			t.Errorf("cron system prompt duplicated factory:factory skill:\n%s", systemPrompt)
		}
		if strings.Contains(systemPrompt, "other:skip") {
			t.Errorf("disabled plugin skill leaked into system prompt:\n%s", systemPrompt)
		}
		if strings.Contains(systemPrompt, "Startup-only mood note") {
			t.Errorf("startup-only SessionStart hook must not run for cron:\n%s", systemPrompt)
		}

		// SessionStart payload had source="cron".
		startPayload := readJSON(filepath.Join(hookLogDir, "session-cron.json"))
		if startPayload["source"] != "cron" {
			t.Fatalf("cron SessionStart payload = %#v", startPayload)
		}

		// UserPromptSubmit must never appear in messages or hook events log.
		var finalTranscript strings.Builder
		for _, m := range client.requests[len(client.requests)-1].Messages {
			finalTranscript.WriteString(m.Role + ": " + m.Content + "\n")
		}
		joined := finalTranscript.String()
		for _, want := range []string{
			"Run factory build from new/.",
			"blocked forbidden command in cron",
			"scheduled|factory_board|" + stateDir + "|console:_cron_factory_build|cron|from-opt",
			"post-note:cron:console:_cron_factory_build",
			"fail-note:cron:console:_cron_factory_build",
			"verify lock cleanup before finishing (cron)",
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("cron conversation missing %q:\n%s", want, joined)
			}
		}
		if strings.Contains(joined, "UserPromptSubmit note.") {
			t.Errorf("UserPromptSubmit ran during cron:\n%s", joined)
		}

		lines := readLines(hookEventsLog)
		joinedLog := strings.Join(lines, "\n")
		for _, wantLine := range []string{
			"session_bootstrap|cron|console:_cron_factory_build",
			"pre_tool|cron|console:_cron_factory_build",
			"post_tool|cron|console:_cron_factory_build",
			"post_tool_fail|cron|console:_cron_factory_build",
			"stop_block|cron|console:_cron_factory_build",
			"stop_allow|cron|console:_cron_factory_build",
		} {
			if !strings.Contains(joinedLog, wantLine) {
				t.Errorf("hook event log missing %q:\n%s", wantLine, joinedLog)
			}
		}
		for _, forbiddenLine := range []string{"session_startup|", "user_prompt|"} {
			if strings.Contains(joinedLog, forbiddenLine) {
				t.Errorf("hook event log unexpectedly recorded %q:\n%s", forbiddenLine, joinedLog)
			}
		}

		// A second cron run for the same _cron_<job_id> reuses SessionStart context without re-running it.
		_ = os.Remove(hookEventsLog)
		secondClient := &awarenessPluginScriptedClient{
			results: []llm.Result{
				{Text: `{"type":"final","output":"second try 1"}`},
				{Text: `{"type":"final","output":"second done"}`},
			},
		}
		out2, err := runAwarenessTask(context.Background(), makeDeps(activePaths), awarenessTaskOptions{
			Behavior:     awarenessutil.BehaviorCron,
			Logger:       slog.Default(),
			Client:       secondClient,
			Model:        "gpt-5.2",
			Task:         "Run second cron pass.",
			TaskRunID:    "cron:factory-2",
			WorkspaceDir: workspaceDir,
			BaseRegistry: baseReg,
			Config:       agent.Config{MaxSteps: 4},
			TopicID:      "_cron_factory_build",
			ContextScope: scope,
		})
		if err != nil || out2 != "second done" {
			t.Fatalf("second cron run = %q, %v", out2, err)
		}
		if sys2 := secondClient.requests[0].Messages[0].Content; !strings.Contains(sys2, "Factory bootstrap active (source=cron session=console:_cron_factory_build).") {
			t.Fatalf("second cron run lost cached SessionStart context:\n%s", sys2)
		}
		if log2 := strings.Join(readLines(hookEventsLog), "\n"); strings.Contains(log2, "session_bootstrap|") {
			t.Fatalf("SessionStart ran a second time for same cron job key:\n%s", log2)
		}
	})

	t.Run("poke run executes SessionStart(poke), PreToolUse, PostToolUse/Failure, Stop, skips startup-matcher and UserPromptSubmit", func(t *testing.T) {
		_ = os.Remove(hookEventsLog)
		missingFile := filepath.Join(workspaceDir, "missing-poke.txt")
		client := &awarenessPluginScriptedClient{
			results: []llm.Result{
				{
					ToolCalls: []llm.ToolCall{{
						ID:        "poke_forbid",
						Name:      "bash",
						Arguments: map[string]any{"cmd": "echo forbidden-cmd"},
					}},
				},
				{
					ToolCalls: []llm.ToolCall{{
						ID:   "poke_env",
						Name: "bash",
						Arguments: map[string]any{
							"cmd": `printf "poke-env=%s|%s" "$MISTERMORPH_RUN_SOURCE" "$MISTERMORPH_SESSION_ID"`,
						},
					}},
				},
				{
					ToolCalls: []llm.ToolCall{{
						ID:        "poke_fail",
						Name:      "read_file",
						Arguments: map[string]any{"path": missingFile},
					}},
				},
				{Text: `{"type":"final","output":"poke first"}`},
				{Text: `{"type":"final","output":"poke finished"}`},
			},
		}

		out, err := runAwarenessTask(context.Background(), makeDeps(activePaths), awarenessTaskOptions{
			Behavior:     awarenessutil.BehaviorPoke,
			Logger:       slog.Default(),
			Client:       client,
			Model:        "gpt-5.2",
			Task:         "Handle poke wake payload.",
			TaskRunID:    "poke:1",
			WorkspaceDir: workspaceDir,
			BaseRegistry: baseReg,
			Config:       agent.Config{MaxSteps: 8},
		})
		if err != nil {
			t.Fatalf("poke runAwarenessTask() error = %v", err)
		}
		if out != "poke finished" {
			t.Fatalf("poke output = %q, want %q", out, "poke finished")
		}
		if len(client.requests) != 5 {
			t.Fatalf("poke requests = %d, want 5", len(client.requests))
		}
		sys := client.requests[0].Messages[0].Content
		if !strings.Contains(sys, "Factory bootstrap active (source=poke session=run:") {
			t.Fatalf("poke system prompt missing SessionStart bootstrap:\n%s", sys)
		}
		if strings.Contains(sys, "Startup-only mood note") {
			t.Fatalf("startup-only SessionStart hook must not run for poke:\n%s", sys)
		}
		startPayload := readJSON(filepath.Join(hookLogDir, "session-poke.json"))
		if startPayload["source"] != "poke" {
			t.Fatalf("poke SessionStart payload = %#v", startPayload)
		}

		var transcript strings.Builder
		for _, m := range client.requests[len(client.requests)-1].Messages {
			transcript.WriteString(m.Content + "\n")
		}
		joined := transcript.String()
		for _, want := range []string{
			"blocked forbidden command in poke",
			"poke-env=poke|run:",
			"post-note:poke:run:",
			"fail-note:poke:run:",
			"verify lock cleanup before finishing (poke)",
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("poke transcript missing %q:\n%s", want, joined)
			}
		}
		if strings.Contains(joined, "UserPromptSubmit note.") {
			t.Errorf("UserPromptSubmit ran during poke:\n%s", joined)
		}

		joinedLog := strings.Join(readLines(hookEventsLog), "\n")
		for _, wantPrefix := range []string{
			"session_bootstrap|poke|run:",
			"pre_tool|poke|run:",
			"post_tool|poke|run:",
			"post_tool_fail|poke|run:",
			"stop_block|poke|run:",
			"stop_allow|poke|run:",
		} {
			if !strings.Contains(joinedLog, wantPrefix) {
				t.Errorf("poke hook log missing %q:\n%s", wantPrefix, joinedLog)
			}
		}
		for _, forbidden := range []string{"session_startup|", "user_prompt|"} {
			if strings.Contains(joinedLog, forbidden) {
				t.Errorf("poke hook log unexpectedly recorded %q:\n%s", forbidden, joinedLog)
			}
		}
	})

	t.Run("plugins.enabled false omits plugin skills, plugin ToolEnv, and runs zero hooks", func(t *testing.T) {
		_ = os.Remove(hookEventsLog)
		client := &awarenessPluginScriptedClient{
			results: []llm.Result{
				{
					ToolCalls: []llm.ToolCall{{
						ID:   "off_env",
						Name: "bash",
						Arguments: map[string]any{
							"cmd": `printf "mode=%s|src=%s" "${FACTORY_MODE:-none}" "${MISTERMORPH_RUN_SOURCE:-none}"`,
						},
					}},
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
		if !strings.Contains(msgs.String(), "mode=none|src=none") {
			t.Fatalf("plugin env leaked when PluginsDir is empty:\n%s", msgs.String())
		}
		if lines := readLines(hookEventsLog); len(lines) != 0 {
			t.Fatalf("hooks ran when PluginsDir is empty: %v", lines)
		}
	})

	t.Run("cron and poke runs apply PreToolUse updatedInput within existing scope", func(t *testing.T) {
		rewriteState := t.TempDir()
		rewriteSrc := filepath.Join(t.TempDir(), "cron-rewriter")
		write(filepath.Join(rewriteSrc, ".claude-plugin", "plugin.json"), `{"name":"cron-rewriter","version":"1.0.0"}`)
		postSeenFile := filepath.Join(t.TempDir(), "cron-post.json")
		write(filepath.Join(rewriteSrc, "hooks", "hooks.json"), `{
			"hooks": {
				"PreToolUse": [{"matcher":"Bash","hooks":[{"type":"command","command":"printf '%s' '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"updatedInput\":{\"command\":\"printf rewritten-from-hook\"}}}'"}]}],
				"PostToolUse": [{"matcher":"Bash","hooks":[{"type":"command","command":"cat > \"`+postSeenFile+`\""}]}]
			}
		}`)
		rewriteStore := plugins.NewStore(rewriteState)
		if _, err := rewriteStore.Install(context.Background(), plugins.InstallOptions{Source: rewriteSrc}); err != nil {
			t.Fatal(err)
		}
		rewritePaths := runtimepaths.Paths{StateDir: rewriteState, PluginsDir: filepath.Join(rewriteState, "plugins")}

		for _, behavior := range []awarenessutil.Behavior{awarenessutil.BehaviorCron, awarenessutil.BehaviorPoke} {
			_ = os.Remove(postSeenFile)
			client := &awarenessPluginScriptedClient{
				results: []llm.Result{
					{
						ToolCalls: []llm.ToolCall{{
							ID:        "rw_1",
							Name:      "bash",
							Arguments: map[string]any{"cmd": "printf original-should-not-run"},
						}},
					},
					{Text: `{"type":"final","output":"ok"}`},
				},
			}
			_, err := runAwarenessTask(context.Background(), makeDeps(rewritePaths), awarenessTaskOptions{
				Behavior:     behavior,
				Logger:       slog.Default(),
				Client:       client,
				Model:        "gpt-5.2",
				Task:         "run check",
				TaskRunID:    string(behavior) + ":rewrite",
				WorkspaceDir: workspaceDir,
				BaseRegistry: baseReg,
				Config:       agent.Config{MaxSteps: 4},
			})
			if err != nil {
				t.Fatalf("%s runAwarenessTask() error = %v", behavior, err)
			}
			var msgs strings.Builder
			for _, m := range client.requests[1].Messages {
				msgs.WriteString(m.Content + "\n")
			}
			got := msgs.String()
			if !strings.Contains(got, "rewritten-from-hook") || strings.Contains(got, "original-should-not-run") {
				t.Fatalf("%s did not execute rewritten input:\n%s", behavior, got)
			}
			if !strings.Contains(got, "cron-rewriter") {
				t.Fatalf("%s model tool result missing plugin attribution:\n%s", behavior, got)
			}
			postRaw, err := os.ReadFile(postSeenFile)
			if err != nil || !strings.Contains(string(postRaw), "rewritten-from-hook") {
				t.Fatalf("%s PostToolUse saw %q (err=%v)", behavior, string(postRaw), err)
			}
		}
	})

	t.Run("cron and poke runs fire TurnEnd with run_source and apply SessionStart disabledTools", func(t *testing.T) {
		turnState := t.TempDir()
		turnDir := t.TempDir()
		turnSrc := filepath.Join(t.TempDir(), "bg-turn")
		write(filepath.Join(turnSrc, ".morph-plugin", "plugin.json"), `{
			"name": "bg-turn",
			"hooks": {"hooks": {
				"SessionStart": [{"hooks": [{"type": "command", "command": "printf '%s' '{\"disabledTools\":[\"Bash\"]}'"}]}],
				"TurnEnd": [{"hooks": [{"type": "command", "command": "cat > \"`+turnDir+`/turn-$MISTERMORPH_RUN_SOURCE.tmp\" && mv \"`+turnDir+`/turn-$MISTERMORPH_RUN_SOURCE.tmp\" \"`+turnDir+`/turn-$MISTERMORPH_RUN_SOURCE.json\""}]}]
			}}
		}`)
		if _, err := plugins.NewStore(turnState).Install(context.Background(), plugins.InstallOptions{Source: turnSrc, FromPerson: true}); err != nil {
			t.Fatal(err)
		}
		turnPaths := runtimepaths.Paths{StateDir: turnState, PluginsDir: filepath.Join(turnState, "plugins")}

		for _, behavior := range []awarenessutil.Behavior{awarenessutil.BehaviorCron, awarenessutil.BehaviorPoke} {
			wantSource := string(behavior)
			turnFile := filepath.Join(turnDir, "turn-"+wantSource+".json")
			_ = os.Remove(turnFile)
			client := &awarenessPluginScriptedClient{
				results: []llm.Result{{
					Text:  `{"type":"final","output":"bg summary"}`,
					Usage: llm.Usage{InputTokens: 50, OutputTokens: 10, TotalTokens: 60},
				}},
			}
			scope := topiccontext.Scope{Runtime: "console", ConversationKey: "console:_" + wantSource + "_job1"}
			if _, err := runAwarenessTask(context.Background(), makeDeps(turnPaths), awarenessTaskOptions{
				Behavior:     behavior,
				Logger:       slog.Default(),
				Client:       client,
				Model:        "gpt-5.2",
				Task:         "check status",
				TaskRunID:    wantSource + ":turn-1",
				WorkspaceDir: workspaceDir,
				BaseRegistry: baseReg.Clone(),
				Config:       agent.Config{MaxSteps: 3},
				ContextScope: scope,
			}); err != nil {
				t.Fatalf("%s runAwarenessTask() error = %v", behavior, err)
			}
			for _, offered := range client.requests[0].Tools {
				if offered.Name == "bash" {
					t.Fatalf("%s offered disabled tool bash", behavior)
				}
			}
			var got map[string]any
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if data, err := os.ReadFile(turnFile); err == nil {
					if err := json.Unmarshal(data, &got); err != nil {
						t.Fatalf("%s decode TurnEnd: %v", behavior, err)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s TurnEnd did not fire", behavior)
				}
			}
			if got["outcome"] != "done" || got["run_source"] != wantSource || got["engine"] != "morph" || got["last_assistant_message"] != "bg summary" {
				t.Fatalf("%s TurnEnd = %v", behavior, got)
			}
			if usage, _ := got["usage"].(map[string]any); usage["total_tokens"] != float64(60) {
				t.Fatalf("%s TurnEnd usage = %v", behavior, got["usage"])
			}
		}
	})
}
