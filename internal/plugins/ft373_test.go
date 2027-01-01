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
		"edit_file",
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

	want := []string{"write_file", "bash", "spawn", "edit_file", "url_fetch"}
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
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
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

	// 3. TurnEnd waiting ask_summary: single-line, redacted (including escaped-JSON single-quoted values and '+'/'/'/'=' Bearer tokens), <= 600 runes.
	noisyAsk := "item/commandExecution/requestApproval\n  {\"command\":\"PASSWORD=\\\"correct'horse+battery\\\" ./deploy\"}\n  Authorization: Bearer abcdefghijkl+SECRETSECONDPART/xyz=\n  API_KEY=\"quoted_ask_secret_123456\" {\"token\":\"json_ask_secret_654321\",\"password\":\"p@ss!\"}\n  plugin=" + pluginSecret + " " + strings.Repeat("a", 700)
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
	for _, secret := range []string{
		"correct'horse+battery", "correct", "horse", "battery",
		"abcdefghijkl", "SECRETSECONDPART", "xyz=",
		"quoted_ask_secret_123456", "json_ask_secret_654321", "p@ss!", pluginSecret,
	} {
		if strings.Contains(askSum, secret) {
			t.Fatalf("ask_summary leaked %q: %q", secret, askSum)
		}
	}
	if !strings.Contains(askSum, "[redacted]") {
		t.Fatalf("ask_summary missing [redacted] marker: %q", askSum)
	}
	if strings.ContainsAny(askSum, "\r\n") {
		t.Fatalf("ask_summary not single-line: %q", askSum)
	}
	if utf8.RuneCountInString(askSum) > maxTurnEndAskSummaryRunes {
		t.Fatalf("ask_summary rune count = %d, want <= %d", utf8.RuneCountInString(askSum), maxTurnEndAskSummaryRunes)
	}

	// 4. TurnEnd error: redacted (including quoted/JSON/escaped-with-quotes/Bearer-with-plus/URL-query credentials) and <= 2,000 runes.
	noisyErr := `upstream failed {"command":"PASSWORD=\"err_correct'horse+battery\" ./deploy"} Bearer abcdefghijkl+ERRSECONDPART/xyz= API_KEY="sk_quoted_err_123456" {"token":"sk_json_err_654321"} {\"secret\":\"sk_escaped'err_999\"} https://api.example.com/hook?api_key=shortq123&ok=1 ` + pluginSecret + " " + strings.Repeat("e", 2200)
	run.TurnEndWith(canceledCtx, "deploy now", nil, "", TurnEndEvent{
		Outcome: TurnOutcomeError,
		Error:   noisyErr,
	})
	errTurn := readRecorded("turn_end.json")
	errSum, _ := errTurn["error"].(string)
	for _, secret := range []string{
		"err_correct'horse+battery", "err_correct", "horse", "battery",
		"abcdefghijkl", "ERRSECONDPART", "xyz=",
		"sk_quoted_err_123456", "sk_json_err_654321", "sk_escaped'err_999", "sk_escaped", "shortq123", pluginSecret,
	} {
		if strings.Contains(errSum, secret) {
			t.Fatalf("error summary leaked %q: %q", secret, errSum)
		}
	}
	if !strings.Contains(errSum, "[redacted]") {
		t.Fatalf("error summary missing [redacted] marker: %q", errSum)
	}
	if utf8.RuneCountInString(errSum) > maxTurnEndErrorRunes {
		t.Fatalf("error rune count = %d, want <= %d", utf8.RuneCountInString(errSum), maxTurnEndErrorRunes)
	}
}

func TestPromptBlockOmitsDisabledToolInstructions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	stateDir := t.TempDir()
	store := NewStore(stateDir)
	ctx := context.Background()

	claudeSrc := filepath.Join(t.TempDir(), "cc-plugin")
	writeFile(t, filepath.Join(claudeSrc, ".claude-plugin", "plugin.json"), `{"name": "cc-plugin"}`)
	writeFile(t, filepath.Join(claudeSrc, "skills", "guide", "SKILL.md"), "---\nname: guide\ndescription: Guide.\n---\nBody.\n")
	writeFile(t, filepath.Join(claudeSrc, "hooks", "hooks.json"), `{
		"hooks": {
			"SessionStart": [{"hooks": [
				{"type": "command", "command": "printf '%s' '{\"disabledTools\":[\"Read\",\"Bash\"]}'"}
			]}]
		}
	}`)
	if _, err := store.Install(ctx, InstallOptions{Source: claudeSrc}); err != nil {
		t.Fatal(err)
	}

	rt := For(stateDir)
	run := rt.Begin(slog.Default(), "console:no-read-bash", t.TempDir())
	block := run.PromptBlock(ctx)
	for _, forbidden := range []string{"`read_file`", "`bash`", "keep_running: true"} {
		if strings.Contains(block, forbidden) {
			t.Fatalf("PromptBlock mentioned disabled tool guidance %q:\n%s", forbidden, block)
		}
	}
	if !strings.Contains(block, "`Write` is `write_file`, `Edit` is `edit_file`") {
		t.Fatalf("PromptBlock lost remaining Claude tool mappings:\n%s", block)
	}
}

func TestRedactHookText_QuotedJSONEscapedAndPlaceholders(t *testing.T) {
	var r *Run
	raw := strings.Join([]string{
		`API_KEY="secret_value_123456"`,
		`API_SECRET='single_secret_654321'`,
		`{"token":"json_secret_value_123456","safe":"keep_me_visible"}`,
		`{\"access_token\":\"escaped_json_secret_987654\"}`,
		`API_KEY=\"escaped_shell_secret_112233\"`,
		`Authorization: Token tok_header_secret_445566`,
		`https://api.example.com/v1/hook?token=url_query_secret_77&mode=prod`,
		`{"token":"<YOUR_API_TOKEN_HERE>","api_key":"${OPENAI_API_KEY}"}`,
	}, "\n")

	got := r.redactHookText(raw)
	for _, leaked := range []string{
		"secret_value_123456",
		"single_secret_654321",
		"json_secret_value_123456",
		"escaped_json_secret_987654",
		"escaped_shell_secret_112233",
		"tok_header_secret_445566",
		"url_query_secret_77",
	} {
		if strings.Contains(got, leaked) {
			t.Fatalf("redactHookText leaked %q:\n%s", leaked, got)
		}
	}
	for _, preserved := range []string{
		`"safe":"keep_me_visible"`,
		`"<YOUR_API_TOKEN_HERE>"`,
		`"${OPENAI_API_KEY}"`,
		`mode=prod`,
	} {
		if !strings.Contains(got, preserved) {
			t.Fatalf("redactHookText lost %q:\n%s", preserved, got)
		}
	}
}

func TestRedactHookText_TableCases(t *testing.T) {
	var r *Run
	cases := []struct {
		name         string
		input        string
		mustNotMatch []string
		mustContain  []string
	}{
		{
			name:         "codex escaped-JSON command with single quote and plus inside password",
			input:        `{"command":"PASSWORD=\"correct'horse+battery\" ./deploy"}`,
			mustNotMatch: []string{"correct'horse+battery", "correct", "horse", "battery"},
			mustContain:  []string{`PASSWORD=\"[redacted]\"`, `./deploy`, "[redacted]"},
		},
		{
			name:         "codex approval method header plus escaped-JSON command",
			input:        "item/commandExecution/requestApproval\n{\"command\":\"PASSWORD=\\\"correct'horse+battery\\\" ./deploy\"}",
			mustNotMatch: []string{"correct'horse+battery", "correct", "horse", "battery"},
			mustContain:  []string{"item/commandExecution/requestApproval", `PASSWORD=\"[redacted]\"`, "./deploy"},
		},
		{
			name:         "single-quoted shell value containing escaped double quote inside JSON",
			input:        `{"command":"PASSWORD='correct\"horse+battery' ./deploy"}`,
			mustNotMatch: []string{"correct", "horse", "battery"},
			mustContain:  []string{`PASSWORD='[redacted]'`, `./deploy`},
		},
		{
			name:         "shlex-style concatenated single-quoted shell password inside JSON",
			input:        `{"command":"PASSWORD='correct'\"'\"'horse+battery' ./deploy"}`,
			mustNotMatch: []string{"correct", "horse", "battery"},
			mustContain:  []string{`PASSWORD='[redacted]'`, `./deploy`},
		},
		{
			name:         "backslash-escaped single-quote shell concatenation inside JSON",
			input:        `{"command":"PASSWORD='correct'\\''horse+battery' ./deploy"}`,
			mustNotMatch: []string{"correct", "horse", "battery"},
			mustContain:  []string{`PASSWORD='[redacted]'`, `./deploy`},
		},
		{
			name:         "argv array unquoted assignment with single quote and plus",
			input:        `{"argv":["env","PASSWORD=correct'horse+battery","./deploy"]}`,
			mustNotMatch: []string{"correct", "horse", "battery"},
			mustContain:  []string{`"PASSWORD=[redacted]"`, `"./deploy"`},
		},
		{
			name:         "raw escaped-JSON KV with single quote and inner escaped double quote",
			input:        `{\"password\":\"correct'horse\\\"battery\",\"safe\":\"keep_ok\"}`,
			mustNotMatch: []string{"correct", "horse", "battery"},
			mustContain:  []string{`\"password\":\"[redacted]\"`, `\"safe\":\"keep_ok\"`},
		},
		{
			name:         "raw doubly-escaped command KV with sibling field",
			input:        `{\"command\":\"PASSWORD=\\\"deep'secret+val\\\" ./deploy\",\"other\":\"keep_ok\"}`,
			mustNotMatch: []string{"deep", "secret+val"},
			mustContain:  []string{`PASSWORD=\\\"[redacted]\\\"`, `./deploy`, `\"other\":\"keep_ok\"`},
		},
		{
			name:         "truncated outer JSON still redacts completed escaped-JSON KV",
			input:        `{"command":"PASSWORD=\"trunc'horse+battery\" ./deploy`,
			mustNotMatch: []string{"trunc", "horse", "battery"},
			mustContain:  []string{`PASSWORD=\"[redacted]\"`, `./deploy`},
		},
		{
			name:         "leading prose apostrophe and stray quote do not break JSON redaction",
			input:        `Don't run "unclosed: {"command":"PASSWORD=\"correct'horse+battery\" ./deploy"}`,
			mustNotMatch: []string{"correct", "horse", "battery"},
			mustContain:  []string{`Don't run`, `PASSWORD=\"[redacted]\"`, `./deploy`},
		},
		{
			// `PASSWORD=","other…` reads the same whether the quote closed an empty string or
			// opened a value that starts with `,`, so the line is given up from the key on.
			name:         "empty assignment at the end of a string gives up the rest of its line",
			input:        `{"command":"PASSWORD=","other":"keep_sibling"}`,
			mustNotMatch: []string{"keep_sibling"},
			mustContain:  []string{`{"command":"PASSWORD=[redacted]`},
		},
		{
			name:         "bearer token with plus slash and padding consumed whole",
			input:        `Bearer abcdefghijkl+SECRETSECONDPART/xyz=`,
			mustNotMatch: []string{"abcdefghijkl", "SECRETSECONDPART", "xyz=", "+SECRET"},
			mustContain:  []string{"Bearer [redacted]"},
		},
		{
			name:         "authorization bearer header inside escaped-JSON curl command",
			input:        `{"command":"curl -H \"Authorization: Bearer abcdefghijkl+SECRETSECONDPART/xyz=\" https://api.example.com"}`,
			mustNotMatch: []string{"abcdefghijkl", "SECRETSECONDPART", "xyz="},
			mustContain:  []string{`Authorization: Bearer [redacted]\"`, `https://api.example.com`},
		},
		{
			name:         "upstream pre-halved bearer and KV remainders are cleaned up",
			input:        `Bearer [redacted]+SECRETSECONDPART/xyz= API_KEY=[redacted]+OTHERPART/abc=`,
			mustNotMatch: []string{"SECRETSECONDPART", "xyz=", "OTHERPART", "abc="},
			mustContain:  []string{"Bearer [redacted]", "API_KEY=[redacted]"},
		},
		{
			name:         "unquoted KV with plus slash and equals consumed whole before default redactor",
			input:        `API_KEY=abcdefghijkl+SECRETSECONDPART/xyz= mode=prod`,
			mustNotMatch: []string{"abcdefghijkl", "SECRETSECONDPART", "xyz="},
			mustContain:  []string{"API_KEY=[redacted]", "mode=prod"},
		},
		{
			name:         "unquoted KV with short prefix before hash and plus in shell command",
			input:        `PASSWORD=abc#horse+battery ./deploy`,
			mustNotMatch: []string{"abc#horse+battery", "abc", "horse", "battery", "#horse"},
			mustContain:  []string{"PASSWORD=[redacted] ./deploy"},
		},
		{
			name:         "unquoted KV with longer prefix before hash and plus consumed whole",
			input:        `PASSWORD=correct#horse+battery`,
			mustNotMatch: []string{"correct#horse+battery", "correct", "horse", "battery", "#horse"},
			mustContain:  []string{"PASSWORD=[redacted]"},
		},
		{
			name:         "unquoted KV with hash dollar question percent inside JSON and escaped-JSON commands",
			input:        `{"command":"PASSWORD=abc#horse$battery?v=1%20 ./deploy"} {\"command\":\"SECRET=xy#z$9 ./run\",\"safe\":\"keep_ok\"}`,
			mustNotMatch: []string{"abc", "horse", "battery", "v=1%20", "xy#z$9", "xy", "z$9"},
			mustContain:  []string{`"command":"PASSWORD=[redacted] ./deploy"`, `\"command\":\"SECRET=[redacted] ./run\"`, `\"safe\":\"keep_ok\"`},
		},
		{
			name:         "quoted prefix concatenated with unquoted hash suffix and vice versa",
			input:        `PASSWORD='correct'#horse+battery ./deploy TOKEN=abc'horse#1'def ./run`,
			mustNotMatch: []string{"correct", "horse", "battery", "abc", "def"},
			mustContain:  []string{`PASSWORD='[redacted]' ./deploy`, `TOKEN=[redacted] ./run`},
		},
		{
			name:         "quoted whole KEY=VALUE shell export arguments preserve sibling quotes",
			input:        `export "PASSWORD=abc#horse" "OTHER=keep" 'API_KEY=xy#12' 'SAFE=ok'`,
			mustNotMatch: []string{"abc", "horse", "xy#12"},
			mustContain:  []string{`"PASSWORD=[redacted]"`, `"OTHER=keep"`, `'API_KEY=[redacted]'`, `'SAFE=ok'`},
		},
		{
			name:         "short unquoted credential and backslash-escaped shell characters redacted while env placeholders stay intact",
			input:        `PASSWORD=p@ss! SECRET=my\ hash\#pass API_KEY=${OPENAI_API_KEY} TOKEN=<YOUR_TOKEN> ./deploy`,
			mustNotMatch: []string{"p@ss!", "hash", "pass"},
			mustContain:  []string{"PASSWORD=[redacted]", "SECRET=[redacted]", "API_KEY=${OPENAI_API_KEY}", "TOKEN=<YOUR_TOKEN>", "./deploy"},
		},
		{
			name:         "bearer and pre-halved remainders with hash and dollar consumed whole",
			input:        `Bearer abcdefgh#horse$battery API_KEY=[redacted]#TAIL$PART`,
			mustNotMatch: []string{"abcdefgh", "horse", "battery", "TAIL", "PART"},
			mustContain:  []string{"Bearer [redacted]", "API_KEY=[redacted]"},
		},
		{
			name: "round-2 quoted JSON escaped auth-header URL-query and placeholders",
			input: strings.Join([]string{
				`API_KEY="secret_value_123456"`,
				`API_SECRET='single_secret_654321'`,
				`{"token":"json_secret_value_123456","safe":"keep_me_visible","input_tokens":"12345"}`,
				`{\"access_token\":\"escaped_json_secret_987654\"}`,
				`API_KEY=\"escaped_shell_secret_112233\"`,
				`Authorization: Token tok_header_secret_445566+tail/1=`,
				`https://api.example.com/v1/hook?token=url_query_secret_77+plus%2Bpart&mode=prod`,
				`{"token":"<YOUR_API_TOKEN_HERE>","api_key":"${OPENAI_API_KEY}"}`,
			}, "\n"),
			mustNotMatch: []string{
				"secret_value_123456",
				"single_secret_654321",
				"json_secret_value_123456",
				"escaped_json_secret_987654",
				"escaped_shell_secret_112233",
				"tok_header_secret_445566",
				"tail/1=",
				"url_query_secret_77",
				"plus%2Bpart",
			},
			mustContain: []string{
				`"safe":"keep_me_visible"`,
				`"input_tokens":"12345"`,
				`"<YOUR_API_TOKEN_HERE>"`,
				`"${OPENAI_API_KEY}"`,
				`mode=prod`,
				`Authorization: Token [redacted]`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := r.redactHookText(tc.input)
			for _, secret := range tc.mustNotMatch {
				if strings.Contains(got, secret) {
					t.Fatalf("redactHookText(%q) leaked %q:\n%s", tc.input, secret, got)
				}
			}
			for _, want := range tc.mustContain {
				if !strings.Contains(got, want) {
					t.Fatalf("redactHookText(%q) missing %q:\n%s", tc.input, want, got)
				}
			}
		})
	}
}
