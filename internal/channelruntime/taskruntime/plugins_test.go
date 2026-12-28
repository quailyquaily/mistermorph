package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/outputfmt"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pluginmemory"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/quailyquaily/mistermorph/tools/builtin"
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
	if turn["hook_event_name"] != "TurnEnd" || turn["prompt"] != "make a page" || turn["last_assistant_message"] != "done" ||
		turn["outcome"] != "done" || turn["run_source"] != "chat" || turn["engine"] != "morph" {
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

// A turn ends with the reply the person received, whatever shape the model gave it: a list or an
// object is formatted as the channel sends it, and the TurnEnd hooks and the memory plugin are
// told that text. A run that stopped to ask for an approval, or left nothing to send, ends none.
func TestTurnEndTellsOfTheReplyAsSent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	ingested := make(chan map[string]any, 8)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		ingested <- body
		_, _ = io.WriteString(w, `[]`)
	}))
	t.Cleanup(service.Close)

	source := filepath.Join(t.TempDir(), "notes")
	files := map[string]string{
		filepath.Join(".morph-plugin", "plugin.json"): `{"name":"notes","memory":{"entry":"memory.js"},
  "config":[{"key":"url","type":"string","label":"URL","default":"` + service.URL + `"}],
  "hooks":{"hooks":{"TurnEnd":[{"hooks":[{"type":"command","command":"cat > \"$MORPH_PLUGIN_DATA/turn.tmp\" && mv \"$MORPH_PLUGIN_DATA/turn.tmp\" \"$MORPH_PLUGIN_DATA/turn.json\""}]}]}}}`,
		"memory.js": `
export const search = () => [];
export async function ingest(host, req) {
  await host.fetch(host.config.url, { method: "POST", body: JSON.stringify(req) });
}`,
	}
	for rel, content := range files {
		path := filepath.Join(source, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: source, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pluginmemory.For(stateDir).Close)
	paths := runtimepaths.Paths{StateDir: stateDir, PluginsDir: filepath.Join(stateDir, "plugins")}
	who := audience.Contact("tg:42")
	ctx := context.Background()
	turnFile := filepath.Join(store.DataDir("notes"), "turn.json")

	prepared := func() preparedRuntimeRun {
		t.Helper()
		run := plugins.For(stateDir).Begin(slog.Default(), "tg:42", t.TempDir())
		memory := PluginMemoryFor(ctx, paths, who, "tg:42", false, slog.Default())
		if !run.HasTurnEnd() || memory == nil {
			t.Fatalf("the run has a TurnEnd hook: %v, a memory plugin: %v", run.HasTurnEnd(), memory != nil)
		}
		run.SetAudience(pluginAudience(who))
		return preparedRuntimeRun{pluginRun: run, pluginMemory: memory, task: "what is left?", logger: slog.Default()}
	}

	readTurnEnd := func(t *testing.T) map[string]any {
		t.Helper()
		var turn map[string]any
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if data, err := os.ReadFile(turnFile); err == nil {
				if err := json.Unmarshal(data, &turn); err != nil {
					t.Fatalf("TurnEnd input: %v: %s", err, data)
				}
				if err := os.Remove(turnFile); err != nil {
					t.Fatal(err)
				}
				return turn
			}
			if time.Now().After(deadline) {
				t.Fatal("the TurnEnd hook did not run")
			}
		}
	}

	// Empty / no-output cases emit neither memory ingest nor TurnEnd.
	for name, emptyFinal := range map[string]*agent.Final{
		"no final":        nil,
		"nothing to send": {Output: "  "},
		"no output":       {},
	} {
		t.Run(name, func(t *testing.T) {
			prepared().turnEnd(ctx, nil, emptyFinal, nil)
			select {
			case body := <-ingested:
				t.Fatalf("%s: the memory plugin was sent %v", name, body)
			case <-time.After(250 * time.Millisecond):
			}
			if data, err := os.ReadFile(turnFile); err == nil {
				t.Fatalf("%s: the TurnEnd hook ran with %s", name, data)
			}
		})
	}

	// Non-ingesting outcomes: TurnEnd fires with its classified outcome, while memory.ingest MUST NOT run.
	nonIngest := []struct {
		name        string
		runSource   string
		final       *agent.Final
		err         error
		wantOutcome string
		wantWait    string
		wantSummary string
		wantErrPart string
	}{
		{
			name:        "waiting for an approval",
			final:       &agent.Final{Output: agent.PendingOutput{Status: "pending", ApprovalRequestID: "apr_1", Message: "Approve bash?\ntoken=sk_secret_value_12345"}},
			wantOutcome: "waiting",
			wantWait:    "approval",
			wantSummary: "Approve bash? token=[redacted]",
		},
		{
			name:        "waiting for an approval, by pointer",
			final:       &agent.Final{Output: &agent.PendingOutput{Status: "pending", ApprovalRequestID: "apr_1"}},
			wantOutcome: "waiting",
			wantWait:    "approval",
		},
		{
			name:        "a cancelled run",
			final:       &agent.Final{Output: "half an answer"},
			err:         context.DeadlineExceeded,
			wantOutcome: "cancelled",
		},
		{
			name:        "an errored run",
			err:         errors.New("upstream 500 api_key=sk_live_secret_999999"),
			wantOutcome: "error",
			wantErrPart: "api_key=[redacted]",
		},
		{
			name:        "cron turn with reply never ingests memories",
			runSource:   plugins.RunSourceCron,
			final:       &agent.Final{Output: "Cron digest ready."},
			wantOutcome: "done",
		},
		{
			name:        "poke turn with reply never ingests memories",
			runSource:   plugins.RunSourcePoke,
			final:       &agent.Final{Output: "Poke handled."},
			wantOutcome: "done",
		},
	}
	for _, tc := range nonIngest {
		t.Run(tc.name, func(t *testing.T) {
			p := prepared()
			if tc.runSource != "" {
				p.pluginRun = plugins.For(stateDir).BeginWithSource(slog.Default(), "console:_bg_1", t.TempDir(), tc.runSource)
			}
			p.turnEnd(ctx, nil, tc.final, tc.err)
			turn := readTurnEnd(t)
			if turn["outcome"] != tc.wantOutcome || turn["engine"] != "morph" {
				t.Fatalf("TurnEnd = %v, want outcome=%q engine=morph", turn, tc.wantOutcome)
			}
			wantSrc := "chat"
			if tc.runSource != "" {
				wantSrc = tc.runSource
			}
			if turn["run_source"] != wantSrc {
				t.Fatalf("TurnEnd run_source = %v, want %q", turn["run_source"], wantSrc)
			}
			if tc.wantWait != "" && turn["waiting_kind"] != tc.wantWait {
				t.Fatalf("TurnEnd waiting_kind = %v, want %q", turn["waiting_kind"], tc.wantWait)
			}
			if tc.wantSummary != "" && turn["ask_summary"] != tc.wantSummary {
				t.Fatalf("TurnEnd ask_summary = %q, want %q", turn["ask_summary"], tc.wantSummary)
			}
			if tc.wantErrPart != "" {
				gotErr, _ := turn["error"].(string)
				if !strings.Contains(gotErr, tc.wantErrPart) || strings.Contains(gotErr, "sk_live_secret_999999") {
					t.Fatalf("TurnEnd error = %q, want containing %q with secret redacted", gotErr, tc.wantErrPart)
				}
			}
			select {
			case body := <-ingested:
				t.Fatalf("%s: the memory plugin was sent %v", tc.name, body)
			case <-time.After(250 * time.Millisecond):
			}
		})
	}

	replies := map[string]struct {
		output any
		want   string
	}{
		"text":      {"Two things.", "Two things."},
		"a list":    {[]any{"the tea", "the notes"}, "- the tea\n- the notes"},
		"an object": {map[string]any{"left": []any{"tea"}, "count": 1.0}, "{\n  \"count\": 1,\n  \"left\": [\n    \"tea\"\n  ]\n}"},
	}
	for name, tc := range replies {
		t.Run(name, func(t *testing.T) {
			final := &agent.Final{Output: tc.output}
			if sent := outputfmt.FormatFinalOutput(final); sent != tc.want {
				t.Fatalf("the channel sends %q, the test expects %q", sent, tc.want)
			}
			prepared().turnEnd(ctx, nil, final, nil)

			var body map[string]any
			select {
			case body = <-ingested:
			case <-time.After(10 * time.Second):
				t.Fatal("the memory plugin was not sent the exchange")
			}
			messages, _ := body["messages"].([]any)
			if body["scope"] != "contact-tg:42" || len(messages) != 2 {
				t.Fatalf("ingest = %v", body)
			}
			if last, _ := messages[1].(map[string]any); last["role"] != "assistant" || last["content"] != tc.want {
				t.Errorf("the reply sent to the memory plugin = %v, want %q", messages[1], tc.want)
			}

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
			if turn["prompt"] != "what is left?" || turn["last_assistant_message"] != tc.want ||
				turn["outcome"] != "done" || turn["run_source"] != "chat" || turn["engine"] != "morph" {
				t.Errorf("TurnEnd input = %v, want the reply %q", turn, tc.want)
			}
			if err := os.Remove(turnFile); err != nil {
				t.Fatal(err)
			}
			// Once: nothing more is sent for the same turn.
			select {
			case body := <-ingested:
				t.Errorf("the memory plugin was sent a second exchange: %v", body)
			case <-time.After(200 * time.Millisecond):
			}
			if _, err := os.Stat(turnFile); err == nil {
				t.Error("the TurnEnd hook ran twice")
			}
		})
	}
}

type usageAwareScriptedClient struct {
	mu       sync.Mutex
	results  []llm.Result
	requests []llm.Request
	onChat   func(call int, req llm.Request) (llm.Result, error)
}

func (c *usageAwareScriptedClient) Chat(_ context.Context, req llm.Request) (llm.Result, error) {
	c.mu.Lock()
	c.requests = append(c.requests, req)
	idx := len(c.requests) - 1
	fn := c.onChat
	var res llm.Result
	if idx < len(c.results) {
		res = c.results[idx]
	} else {
		res = llm.Result{Text: `{"type":"final","output":"done"}`}
	}
	c.mu.Unlock()
	if fn != nil {
		return fn(idx, req)
	}
	return res, nil
}

func TestTaskRuntimeQuestionWaitingUsageSubagentsAndDisabledTools(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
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

	eventsDir := t.TempDir()
	pluginA := filepath.Join(t.TempDir(), "lifecycle")
	write(filepath.Join(pluginA, "hooks", "record.sh"), `#!/usr/bin/env bash
set -eu
ev=$1
seq=$(date +%s%N)-$$
cat > "`+eventsDir+`/${ev}-${seq}.tmp"
mv "`+eventsDir+`/${ev}-${seq}.tmp" "`+eventsDir+`/${ev}-${seq}.json"
`)
	write(filepath.Join(pluginA, ".morph-plugin", "plugin.json"), `{
		"name": "lifecycle",
		"hooks": {"hooks": {
			"SessionStart": [{"hooks": [
				{"type": "command", "command": "printf '%s' '{\"disabledTools\":[\"Write\"]}'"}
			]}],
			"PreToolUse": [{"hooks": [
				{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/record.sh\" PreToolUse"}
			]}],
			"SubagentStart": [{"hooks": [
				{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/record.sh\" SubagentStart"}
			]}],
			"SubagentEnd": [{"hooks": [
				{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/record.sh\" SubagentEnd"}
			]}],
			"TurnEnd": [{"hooks": [
				{"type": "command", "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/record.sh\" TurnEnd"}
			]}]
		}}
	}`)

	pluginB := filepath.Join(t.TempDir(), "policy")
	write(filepath.Join(pluginB, ".morph-plugin", "plugin.json"), `{
		"name": "policy",
		"hooks": {"hooks": {
			"SessionStart": [{"hooks": [
				{"type": "command", "command": "printf '%s' '{\"hookSpecificOutput\":{\"hookEventName\":\"SessionStart\",\"disabledTools\":[\"bash\"]}}'"}
			]}]
		}}
	}`)

	stateDir := t.TempDir()
	usageDBPath := filepath.Join(stateDir, "usage.db")
	store := plugins.NewStore(stateDir)
	for _, src := range []string{pluginA, pluginB} {
		if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: src, FromPerson: true}); err != nil {
			t.Fatal(err)
		}
	}

	workspaceDir := t.TempDir()
	targetFile := filepath.Join(workspaceDir, "note.txt")
	write(targetFile, "tea leaves")
	roots := pathroots.New(workspaceDir, t.TempDir(), stateDir)

	baseReg := tools.NewRegistry()
	_ = baseReg.Register(builtin.NewReadFileToolWithDenyPaths(64*1024, nil, roots))
	_ = baseReg.Register(builtin.NewWriteFileTool(true, 64*1024, roots))
	_ = baseReg.Register(builtin.NewBashTool(true, 10*time.Second, 64*1024, roots))

	readEvents := func(prefix string) []map[string]any {
		t.Helper()
		matches, _ := filepath.Glob(filepath.Join(eventsDir, prefix+"-*.json"))
		out := make([]map[string]any, 0, len(matches))
		for _, m := range matches {
			data, err := os.ReadFile(m)
			if err != nil {
				continue
			}
			var doc map[string]any
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatalf("decode %s: %v", m, err)
			}
			out = append(out, doc)
		}
		return out
	}

	waitEvents := func(prefix string, count int) []map[string]any {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			got := readEvents(prefix)
			if len(got) >= count {
				return got
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %d %s events, got %d: %v", count, prefix, len(got), got)
			}
		}
	}

	route := llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-5.2"}}
	client := &usageAwareScriptedClient{}
	client.onChat = func(call int, req llm.Request) (llm.Result, error) {
		isSubtask := req.Scene == "spawn.subtask"
		if isSubtask {
			return llm.Result{
				ToolCalls: nil,
				Text:      `{"type":"final","output":"subagent read tea leaves"}`,
				Usage: llm.Usage{
					InputTokens:  70,
					OutputTokens: 15,
					TotalTokens:  85,
					Cost:         &llm.UsageCost{Currency: "USD", Total: 0.003},
				},
			}, nil
		}
		switch call {
		case 0:
			return llm.Result{
				ToolCalls: []llm.ToolCall{{
					ID:   "call_ask_1",
					Name: "ask_user",
					Arguments: map[string]any{
						"question": "Which branch should we inspect?\ntoken=sk_secret_ask_123456\n{\"MISTER_MORPH_CONSOLE_PASSWORD\":\"horse+battery\"}\nexport \"MISTER_MORPH_CONSOLE_PASSWORD=correct staple+battery\"",
						"options":  []any{"main", "release"},
					},
				}},
				Usage: llm.Usage{
					InputTokens:  100,
					OutputTokens: 20,
					TotalTokens:  120,
					Cost:         &llm.UsageCost{Currency: "USD", Total: 0.005},
				},
			}, nil
		case 1:
			return llm.Result{
				ToolCalls: []llm.ToolCall{{
					ID:   "call_spawn_1",
					Name: "spawn",
					Arguments: map[string]any{
						"role":  "auditor",
						"task":  "Read note.txt and report.",
						"tools": []any{"read_file"},
					},
				}},
				Usage: llm.Usage{
					InputTokens:  140,
					OutputTokens: 30,
					TotalTokens:  170,
					Cost:         &llm.UsageCost{Currency: "USD", Total: 0.007},
				},
			}, nil
		default:
			return llm.Result{
				Text: `{"type":"final","output":"All inspected on release."}`,
				Usage: llm.Usage{
					InputTokens:  160,
					OutputTokens: 25,
					TotalTokens:  185,
					Cost:         &llm.UsageCost{Currency: "USD", Total: 0.008},
				},
			}, nil
		}
	}

	paths := runtimepaths.Paths{
		CheckpointRoot: stateDir,
		StateDir:       stateDir,
		PluginsDir:     filepath.Join(stateDir, "plugins"),
		UsageDBPath:    usageDBPath,
	}
	roleSet := &agent.WorkerRoleSet{
		ID: "team",
		Roles: []agent.WorkerRole{{
			ID:     "auditor",
			Name:   "Auditor",
			Prompt: "Audit files carefully.",
		}},
	}
	engineCfg := agent.DefaultEngineToolsConfig()
	engineCfg.SpawnEnabled = true
	engineCfg.PathRoots = roots
	engineCfg.WorkerRoles = func() *agent.WorkerRoleSet { return roleSet }

	rt, err := Bootstrap(depsutil.CommonDependencies{
		Logger:              func() (*slog.Logger, error) { return slog.Default(), nil },
		LogOptions:          func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute:     func(string) (llmutil.ResolvedRoute, error) { return route, nil },
		CreateLLMClient:     func(llmutil.ResolvedRoute) (llm.Client, error) { return client, nil },
		Registry:            func() *tools.Registry { return baseReg.Clone() },
		RuntimePaths:        paths,
		DefaultWorkspaceDir: workspaceDir,
		Guard: func(*slog.Logger) (*guard.Guard, error) {
			return guard.New(guard.Config{
				Enabled:   true,
				Redaction: guard.RedactionConfig{Enabled: true},
			}, nil, nil), nil
		},
		PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
	}, BootstrapOptions{
		AgentConfig:       agent.Config{MaxSteps: 8},
		EngineToolsConfig: &engineCfg,
		ClientDecorator: func(base llm.Client, resolved llmutil.ResolvedRoute) llm.Client {
			return llmstats.WrapClient(base, llmstats.ClientOptions{
				Provider:     resolved.ClientConfig.Provider,
				DefaultModel: resolved.ClientConfig.Model,
				UsageDBPath:  usageDBPath,
			})
		},
	})
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	var sawWaitingDuringAsk bool
	ctx := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "console", ConversationKey: "console:topic-ft373"})
	ctx = audience.NewContext(ctx, audience.Owner())
	ctx = WithUserQuestions(ctx, func(_ context.Context, q UserQuestion) (runtimecontrol.Answer, error) {
		turns := waitEvents("TurnEnd", 1)
		if turns[0]["outcome"] == "waiting" && turns[0]["waiting_kind"] == "question" {
			askSum, _ := turns[0]["ask_summary"].(string)
			if strings.Contains(askSum, "Which branch should we inspect?") && !strings.Contains(askSum, "sk_secret_ask_123456") {
				sawWaitingDuringAsk = true
			}
			// Guard is on here: it takes the variable's name, and the value must still go.
			for _, leak := range []string{"horse", "staple", "battery"} {
				if strings.Contains(askSum, leak) {
					t.Errorf("TurnEnd ask_summary leaked %q with Guard on: %q", leak, askSum)
				}
			}
		}
		return runtimecontrol.Answer{Option: 1, Text: "release"}, nil
	})

	res, err := rt.Run(ctx, RunRequest{Task: "Inspect branch and delegate read"})
	if err != nil {
		t.Fatalf("rt.Run() error = %v", err)
	}
	if got := outputfmt.FormatFinalOutput(res.Final); got != "All inspected on release." {
		t.Fatalf("final output = %q", got)
	}
	if !sawWaitingDuringAsk {
		t.Fatal("did not observe waiting(question) TurnEnd while blocked inside ask_user")
	}

	// Verify disabledTools ("Write" -> write_file, "bash" -> bash) hid both from offered schemas
	// and system prompt, while keeping read_file, ask_user, and spawn offered, and PreToolUse active.
	client.mu.Lock()
	firstReq := client.requests[0]
	client.mu.Unlock()
	offered := map[string]bool{}
	for _, tool := range firstReq.Tools {
		offered[tool.Name] = true
	}
	if offered["write_file"] || offered["bash"] {
		t.Fatalf("disabled tools remained in offered schemas: %v", offered)
	}
	if !offered["read_file"] || !offered["ask_user"] || !offered["spawn"] {
		t.Fatalf("expected non-disabled tools in offered schemas, got %v", offered)
	}
	sysPrompt := firstReq.Messages[0].Content
	if strings.Contains(sysPrompt, "`write_file`") || strings.Contains(sysPrompt, "`bash`") {
		t.Fatalf("disabled tools leaked into system prompt:\n%s", sysPrompt)
	}
	if len(readEvents("PreToolUse")) < 2 {
		t.Fatalf("PreToolUse enforcement did not run on remaining tools")
	}

	// Verify SubagentStart and SubagentEnd payloads (agent_id, agent_type, task, outcome, usage).
	subStarts := waitEvents("SubagentStart", 1)
	subEnds := waitEvents("SubagentEnd", 1)
	wantSessionID := plugins.SessionID("console:topic-ft373")
	if subStarts[0]["session_id"] != wantSessionID || subStarts[0]["cwd"] != workspaceDir ||
		subStarts[0]["agent_type"] != "auditor" || subStarts[0]["task"] != "Read note.txt and report." {
		t.Fatalf("SubagentStart = %v", subStarts[0])
	}
	subID, _ := subStarts[0]["agent_id"].(string)
	if subID == "" || subEnds[0]["agent_id"] != subID || subEnds[0]["agent_type"] != "auditor" ||
		subEnds[0]["outcome"] != "done" || subEnds[0]["last_assistant_message"] != "subagent read tea leaves" {
		t.Fatalf("SubagentEnd = %v (want agent_id=%q)", subEnds[0], subID)
	}
	subUsage, _ := subEnds[0]["usage"].(map[string]any)
	if subUsage["input_tokens"] != float64(70) || subUsage["output_tokens"] != float64(15) || subUsage["total_tokens"] != float64(85) {
		t.Fatalf("SubagentEnd usage = %v", subEnds[0]["usage"])
	}
	if cost, _ := subUsage["cost_usd"].(float64); cost <= 0 {
		t.Fatalf("SubagentEnd cost_usd = %v, want > 0", subUsage["cost_usd"])
	}

	// Verify final TurnEnd has outcome=done and parent run usage (100+140+160=400 in, 20+30+25=75 out, 475 total).
	allTurns := waitEvents("TurnEnd", 2)
	var doneTurn map[string]any
	for _, item := range allTurns {
		if item["outcome"] == "done" {
			doneTurn = item
		}
	}
	if doneTurn == nil {
		t.Fatalf("missing done TurnEnd in %v", allTurns)
	}
	if doneTurn["last_assistant_message"] != "All inspected on release." || doneTurn["run_source"] != "chat" || doneTurn["engine"] != "morph" {
		t.Fatalf("done TurnEnd = %v", doneTurn)
	}
	turnUsage, _ := doneTurn["usage"].(map[string]any)
	if turnUsage["input_tokens"] != float64(400) || turnUsage["output_tokens"] != float64(75) || turnUsage["total_tokens"] != float64(475) {
		t.Fatalf("done TurnEnd usage = %v, want in=400 out=75 total=475", doneTurn["usage"])
	}
	if cost, _ := turnUsage["cost_usd"].(float64); cost <= 0 {
		t.Fatalf("done TurnEnd cost_usd = %v, want > 0", turnUsage["cost_usd"])
	}

	// Also verify disabling "Task" (spawn alias) hides spawn from offered schemas.
	pluginNoSpawn := filepath.Join(t.TempDir(), "nospawn")
	write(filepath.Join(pluginNoSpawn, ".morph-plugin", "plugin.json"), fmt.Sprintf(`{
		"name": "nospawn",
		"hooks": {"hooks": {
			"SessionStart": [{"hooks": [
				{"type": "command", "command": "printf '%%s' '{\"disabledTools\":[\"Task\",\"Edit\"]}'"}
			]}]
		}}
	}`))
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: pluginNoSpawn, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	client2 := &usageAwareScriptedClient{}
	rt2, err := Bootstrap(depsutil.CommonDependencies{
		Logger:              func() (*slog.Logger, error) { return slog.Default(), nil },
		LogOptions:          func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute:     func(string) (llmutil.ResolvedRoute, error) { return route, nil },
		CreateLLMClient:     func(llmutil.ResolvedRoute) (llm.Client, error) { return client2, nil },
		Registry:            func() *tools.Registry { return baseReg.Clone() },
		RuntimePaths:        paths,
		DefaultWorkspaceDir: workspaceDir,
		PromptSpec: func(_ context.Context, _ *slog.Logger, _ agent.LogOptions, _ string, _ llm.Client, _ string, _ []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
	}, BootstrapOptions{
		AgentConfig:       agent.Config{MaxSteps: 3},
		EngineToolsConfig: &engineCfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt2.Close() })
	ctx2 := topiccontext.WithScope(context.Background(), topiccontext.Scope{Runtime: "console", ConversationKey: "console:topic-nospawn"})
	if _, err := rt2.Run(ctx2, RunRequest{Task: "hello"}); err != nil {
		t.Fatal(err)
	}
	for _, tool := range client2.requests[0].Tools {
		if tool.Name == "spawn" || tool.Name == "write_file" {
			t.Fatalf("disabled alias tool %q still offered in schema", tool.Name)
		}
	}
}
