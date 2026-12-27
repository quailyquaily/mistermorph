package plugins

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizeDisabledTools(t *testing.T) {
	got := NormalizeDisabledTools([]string{
		"Write",
		"Edit",
		"MultiEdit",
		"write_file",
		"Bash(git *)",
		"bash",
		"Read",
		"WebFetch",
		"WebSearch",
		"Task",
		"Agent",
		"todo_update",
		"mcp__notes__add",
		"custom_tool",
		"",
		"   ",
	})
	want := []string{
		"write_file",
		"bash",
		"read_file",
		"url_fetch",
		"web_search",
		"spawn",
		"job_manage",
		"mcp__notes__add",
		"mcp_notes__add",
		"custom_tool",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizeDisabledTools() = %v, want %v", got, want)
	}
}

func TestSessionStartDisabledToolsUnionAndPhaseIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	stateDir := t.TempDir()
	store := NewStore(stateDir)
	ctx := context.Background()

	p1 := filepath.Join(t.TempDir(), "alpha")
	writeFile(t, filepath.Join(p1, NativeManifest), `{
		"name": "alpha",
		"hooks": {"hooks": {
			"SessionStart": [{"hooks": [
				{"type": "command", "command": "printf '%s' '{\"additionalContext\":\"Alpha active.\",\"disabledTools\":[\"Write\",\"Bash\"]}'"},
				{"type": "command", "command": "printf '%s' '{\"hookSpecificOutput\":{\"hookEventName\":\"SessionStart\",\"disabledTools\":[\"Task\"]}}'"}
			]}],
			"UserPromptSubmit": [{"hooks": [
				{"type": "command", "command": "printf '%s' '{\"disabledTools\":[\"Read\"]}'"}
			]}]
		}}
	}`)
	p2 := filepath.Join(t.TempDir(), "beta")
	writeFile(t, filepath.Join(p2, NativeManifest), `{
		"name": "beta",
		"hooks": {"hooks": {
			"SessionStart": [{"hooks": [
				{"type": "command", "command": "printf '%s' '{\"disabledTools\":[\"Edit\",\"url_fetch\"]}'"}
			]}]
		}}
	}`)
	for _, src := range []string{p1, p2} {
		if _, err := store.Install(ctx, InstallOptions{Source: src, FromPerson: true}); err != nil {
			t.Fatal(err)
		}
	}

	rt := For(stateDir)
	run := rt.Begin(slog.Default(), "console:t1", t.TempDir())
	if got := run.DisabledTools(); len(got) != 0 {
		t.Fatalf("DisabledTools before PromptBlock = %v, want empty", got)
	}
	block := run.PromptBlock(ctx)
	if !strings.Contains(block, "Alpha active.") {
		t.Fatalf("PromptBlock missing SessionStart context: %s", block)
	}
	run.PromptContext(ctx, "hello")

	want := []string{"write_file", "bash", "spawn", "url_fetch"}
	if got := run.DisabledTools(); !reflect.DeepEqual(got, want) {
		t.Fatalf("DisabledTools after SessionStart+UserPromptSubmit = %v, want %v", got, want)
	}

	// Subsequent run on same conversation preserves cached SessionStart disabledTools.
	run2 := rt.Begin(slog.Default(), "console:t1", t.TempDir())
	_ = run2.PromptBlock(ctx)
	if got := run2.DisabledTools(); !reflect.DeepEqual(got, want) {
		t.Fatalf("second run DisabledTools = %v, want %v", got, want)
	}
}

func TestTurnEndWithAndSubagentHooksPayloadsRedactionAndCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	stateDir := t.TempDir()
	store := NewStore(stateDir)
	ctx := context.Background()

	src := filepath.Join(t.TempDir(), "audit")
	writeFile(t, filepath.Join(src, NativeManifest), `{
		"name": "audit",
		"config": [
			{"key": "api_secret", "type": "secret", "label": "Secret"}
		],
		"hooks": {"hooks": {
			"SubagentStart": [
				{"matcher": "researcher", "hooks": [{"type": "command", "command": "cat > \"$MORPH_PLUGIN_DATA/sub_start.json\""}]}
			],
			"SubagentEnd": [
				{"hooks": [{"type": "command", "command": "cat > \"$MORPH_PLUGIN_DATA/sub_end.json\""}]}
			],
			"TurnEnd": [
				{"hooks": [{"type": "command", "command": "cat > \"$MORPH_PLUGIN_DATA/turn_end.json\""}]}
			]
		}}
	}`)
	if _, err := store.Install(ctx, InstallOptions{Source: src, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	const pluginSecret = "plugsec_very_secret_987654"
	if err := store.SetConfig(ctx, "audit", ConfigUpdate{
		Secrets: map[string]string{"api_secret": pluginSecret},
	}); err != nil {
		t.Fatal(err)
	}

	rt := For(stateDir)
	workspaceDir := t.TempDir()
	run := rt.BeginWithSource(slog.Default(), "console:coder-topic-9", workspaceDir, RunSourcePoke)
	run.SetSessionID("console:coder-topic-9")
	run.SetAudience(Audience{Kind: "owner"})

	readRecorded := func(name string) map[string]any {
		t.Helper()
		path := filepath.Join(store.DataDir("audit"), name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("decode %s: %v (%s)", name, err, data)
		}
		_ = os.Remove(path)
		return out
	}

	// 1. SubagentStart matcher + 20,000-char task truncation + parent session_id/cwd.
	longTask := strings.Repeat("x", 20500)
	run.SubagentStart(ctx, SubagentStartEvent{
		AgentID:   "sub-1",
		AgentType: "researcher",
		Task:      longTask,
	})
	subStart := readRecorded("sub_start.json")
	if subStart["session_id"] != "console:coder-topic-9" || subStart["cwd"] != workspaceDir || subStart["agent_id"] != "sub-1" || subStart["agent_type"] != "researcher" {
		t.Fatalf("SubagentStart payload = %v", subStart)
	}
	if taskVal, _ := subStart["task"].(string); utf8.RuneCountInString(taskVal) != maxSubagentTaskRunes {
		t.Fatalf("SubagentStart task len = %d, want %d", utf8.RuneCountInString(taskVal), maxSubagentTaskRunes)
	}

	// Non-matching role does not trigger matchered SubagentStart.
	run.SubagentStart(ctx, SubagentStartEvent{AgentID: "sub-2", AgentType: "builder", Task: "build"})
	if _, err := os.Stat(filepath.Join(store.DataDir("audit"), "sub_start.json")); err == nil {
		t.Fatal("SubagentStart ran for non-matching agent_type")
	}

	// 2. SubagentEnd runs even when caller ctx is already cancelled.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	run.SubagentEnd(canceledCtx, SubagentEndEvent{
		AgentID: "sub-1",
		Outcome: TurnOutcomeCancelled,
		Usage:   &Usage{InputTokens: 100, OutputTokens: 25, TotalTokens: 125, CostUSD: 0.002},
	})
	subEnd := readRecorded("sub_end.json")
	if subEnd["outcome"] != "cancelled" || subEnd["agent_id"] != "sub-1" {
		t.Fatalf("SubagentEnd cancelled payload = %v", subEnd)
	}
	if usage, _ := subEnd["usage"].(map[string]any); usage["total_tokens"] != float64(125) {
		t.Fatalf("SubagentEnd usage = %v", subEnd["usage"])
	}

	// 3. TurnEnd waiting ask_summary: single-line, redacted, <= 600 runes.
	noisyAsk := "Approve command?\n  Authorization: Bearer supersecrettoken12345\n  plugin=" + pluginSecret + " " + strings.Repeat("a", 700)
	run.TurnEndWith(canceledCtx, "deploy now", nil, "", TurnEndEvent{
		Outcome:     TurnOutcomeWaiting,
		Engine:      TurnEngineCoder,
		Coder:       "codex",
		WaitingKind: TurnWaitingApproval,
		AskSummary:  noisyAsk,
	})
	waitingTurn := readRecorded("turn_end.json")
	if waitingTurn["outcome"] != "waiting" || waitingTurn["run_source"] != "poke" || waitingTurn["engine"] != "coder" || waitingTurn["coder"] != "codex" || waitingTurn["waiting_kind"] != "approval" {
		t.Fatalf("TurnEnd waiting payload = %v", waitingTurn)
	}
	askSum, _ := waitingTurn["ask_summary"].(string)
	if strings.ContainsAny(askSum, "\r\n") || strings.Contains(askSum, "supersecrettoken12345") || strings.Contains(askSum, pluginSecret) {
		t.Fatalf("ask_summary not sanitized/redacted: %q", askSum)
	}
	if utf8.RuneCountInString(askSum) > maxTurnEndAskSummaryRunes {
		t.Fatalf("ask_summary rune count = %d, want <= %d", utf8.RuneCountInString(askSum), maxTurnEndAskSummaryRunes)
	}

	// 4. TurnEnd error: redacted and <= 2,000 runes.
	noisyErr := "upstream failed api_key=sk_live_secret_value_123456 " + pluginSecret + " " + strings.Repeat("e", 2200)
	run.TurnEndWith(canceledCtx, "deploy now", nil, "", TurnEndEvent{
		Outcome: TurnOutcomeError,
		Error:   noisyErr,
	})
	errTurn := readRecorded("turn_end.json")
	errSum, _ := errTurn["error"].(string)
	if strings.Contains(errSum, "sk_live_secret_value_123456") || strings.Contains(errSum, pluginSecret) {
		t.Fatalf("error summary leaked secret: %q", errSum)
	}
	if utf8.RuneCountInString(errSum) > maxTurnEndErrorRunes {
		t.Fatalf("error rune count = %d, want <= %d", utf8.RuneCountInString(errSum), maxTurnEndErrorRunes)
	}
}
