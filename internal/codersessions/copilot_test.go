package codersessions

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

func isFakeCopilot(args []string) bool {
	return slices.Contains(args, "--acp")
}

// fakeCopilot stands in for `copilot --acp --disable-builtin-mcps --no-auto-update`.
// Environment controls:
//
//	MM_COPILOT_LOG       path to append JSON log lines (args + received JSON-RPC messages)
//	MM_CODER_AUTH        "missing" -> session/new and session/load fail with -32000
//	MM_COPILOT_SESSION   "missing" -> session/load fails with -32603
//	MM_COPILOT_NO_CANCEL "1" -> ignore session/cancel
func fakeCopilot() {
	logLine := func(v any) {
		path := os.Getenv("MM_COPILOT_LOG")
		if path == "" {
			return
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		b, _ := json.Marshal(v)
		_, _ = f.Write(append(b, '\n'))
	}
	logLine(map[string]any{"args": os.Args[1:]})

	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"jsonrpc": "2.0", "id": id, "result": v}) }
	fail := func(id json.RawMessage, code int, message string) {
		write(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
	}
	notify := func(method string, p any) { write(map[string]any{"jsonrpc": "2.0", "method": method, "params": p}) }
	sessionID := "cop-s1"
	update := func(u map[string]any) {
		notify("session/update", map[string]any{"sessionId": sessionID, "update": u})
	}
	say := func(text string) {
		update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}})
	}
	emitUsage := func(model string, in, out, cacheRead, cacheWrite, reasoning int) {
		notify("github.com/copilot/sessionEvent", map[string]any{
			"sessionId":        sessionID,
			"type":             "assistant.usage",
			"model":            model,
			"inputTokens":      in,
			"outputTokens":     out,
			"cacheReadTokens":  cacheRead,
			"cacheWriteTokens": cacheWrite,
			"reasoningTokens":  reasoning,
		})
	}

	var (
		promptID json.RawMessage
		answered func(m message)
		authed   = os.Getenv("MM_CODER_AUTH") != "missing"
		reqSeq   = 0
	)
	askHost := func(method string, params any, then func(m message)) {
		reqSeq++
		write(map[string]any{"jsonrpc": "2.0", "id": reqSeq, "method": method, "params": params})
		answered = then
	}

	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 65536), 8<<20)
	for scan.Scan() {
		var m message
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			return
		}
		var entry map[string]any
		_ = json.Unmarshal(scan.Bytes(), &entry)
		logLine(entry)
		if m.Method == "" {
			if then := answered; then != nil {
				answered = nil
				then(m)
			}
			continue
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{
				"protocolVersion": 1,
				"agentCapabilities": map[string]any{
					"loadSession":         true,
					"sessionCapabilities": map[string]any{"close": map[string]any{}, "list": map[string]any{}},
				},
			})
		case "session/new":
			if !authed {
				fail(m.ID, -32000, "Authentication required")
				continue
			}
			if fresh := os.Getenv("MM_CODER_FRESH_ID"); fresh != "" {
				sessionID = fresh
			}
			reply(m.ID, map[string]any{
				"sessionId": sessionID,
				"models":    map[string]any{"currentModelId": "claude-sonnet-4.5"},
			})
		case "session/load":
			if !authed {
				fail(m.ID, -32000, "Authentication required")
				continue
			}
			if os.Getenv("MM_COPILOT_SESSION") == "missing" {
				fail(m.ID, -32603, "Session not found")
				continue
			}
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.SessionID != "" {
				sessionID = p.SessionID
			}
			// Replay earlier conversation updates before answering session/load.
			update(map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": "old prompt"}})
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "REPLAYED HISTORY"}})
			update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "old-1", "kind": "execute", "title": "old command"})
			reply(m.ID, map[string]any{
				"models": map[string]any{"currentModelId": "gpt-5.2"},
			})
		case "session/cancel":
			if os.Getenv("MM_COPILOT_NO_CANCEL") == "1" {
				continue
			}
			if promptID != nil {
				id := promptID
				promptID, answered = nil, nil
				reply(id, map[string]any{
					"stopReason": "cancelled",
					"usage":      map[string]any{"inputTokens": 45, "outputTokens": 7, "cachedReadTokens": 10},
				})
			}
		case "session/prompt":
			var p struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(m.Params, &p)
			task := ""
			if len(p.Prompt) > 0 {
				task = p.Prompt[0].Text
			}
			switch task {
			case "stream-rich":
				update(map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{}})
				update(map[string]any{"sessionUpdate": "session_info_update", "title": "ignored"})
				update(map[string]any{"sessionUpdate": "config_option_update", "configOptions": []any{}})
				update(map[string]any{"sessionUpdate": "usage_update", "size": 100})
				update(map[string]any{"sessionUpdate": "current_model_update", "currentModelId": "gpt-5.2"})
				update(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Inspecting workspace"}})
				say("Checking files.")
				update(map[string]any{"sessionUpdate": "plan", "entries": []any{map[string]any{"content": "Read main.go", "status": "in_progress"}}})
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc-1", "kind": "execute", "title": "Run go test", "rawInput": map[string]any{"command": "go test ./..."}})
				update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "tc-1", "status": "completed", "content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "PASS"}}}})
				say("All tests pass.")
				emitUsage("gpt-5.2", 500, 80, 200, 50, 12)
				emitUsage("gpt-5.2", 700, 120, 400, 0, 8)
				emitUsage("claude-sonnet-4.5", 300, 40, 100, 20, 0)
				reply(m.ID, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 1500, "outputTokens": 240}})
			case "fallback-usage":
				say("Used fallback usage.")
				reply(m.ID, map[string]any{
					"stopReason": "end_turn",
					"usage": map[string]any{
						"inputTokens":       220,
						"outputTokens":      35,
						"totalTokens":       255,
						"thoughtTokens":     9,
						"cachedReadTokens":  60,
						"cachedWriteTokens": 15,
					},
				})
			case "empty-reply":
				reply(m.ID, map[string]any{"stopReason": "end_turn"})
			case "permission":
				id := m.ID
				promptID = id
				askHost("session/request_permission", map[string]any{
					"sessionId": sessionID,
					"toolCall":  map[string]any{"toolCallId": "perm-1", "title": "Run `rm -rf build`", "kind": "execute", "rawInput": map[string]any{"cmd": "rm -rf build"}},
					"options": []any{
						map[string]any{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
						map[string]any{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
					},
				}, func(ans message) {
					promptID = nil
					var res struct {
						Outcome struct {
							Outcome  string `json:"outcome"`
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					}
					_ = json.Unmarshal(ans.Result, &res)
					say("perm=" + res.Outcome.Outcome + ":" + res.Outcome.OptionID)
					reply(id, map[string]any{"stopReason": "end_turn"})
				})
			case "elicit-form":
				id := m.ID
				promptID = id
				askHost("elicitation/create", map[string]any{
					"mode":    "form",
					"message": "Configure deployment",
					"requestedSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"env": map[string]any{
								"type":  "string",
								"title": "Environment",
								"enum":  []string{"staging", "prod"},
							},
							"tag": map[string]any{
								"type":        "string",
								"title":       "Release tag",
								"description": "Semver tag",
							},
						},
						"required": []string{"env", "tag"},
					},
				}, func(ans message) {
					promptID = nil
					var res struct {
						Action  string         `json:"action"`
						Content map[string]any `json:"content"`
					}
					_ = json.Unmarshal(ans.Result, &res)
					say(fmt.Sprintf("elicit=%s env=%v tag=%v", res.Action, res.Content["env"], res.Content["tag"]))
					reply(id, map[string]any{"stopReason": "end_turn"})
				})
			case "elicit-unsupported":
				id := m.ID
				promptID = id
				askHost("elicitation/create", map[string]any{
					"mode":    "form",
					"message": "Complex nested object",
					"requestedSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"nested": map[string]any{"type": "object"},
						},
					},
				}, func(ans message) {
					promptID = nil
					var res struct {
						Action string `json:"action"`
					}
					_ = json.Unmarshal(ans.Result, &res)
					say("elicit=" + res.Action)
					reply(id, map[string]any{"stopReason": "end_turn"})
				})
			case "cancel-wait":
				promptID = m.ID
				emitUsage("gpt-5.2", 120, 15, 30, 0, 2)
				say("working...")
			case "cancel-wait-fallback":
				promptID = m.ID
				say("working...")
			default:
				say("copilot:" + task)
				reply(m.ID, map[string]any{"stopReason": "end_turn"})
			}
		}
	}
}

func copilotTestEnv(t *testing.T, extra ...string) []string {
	t.Helper()
	home := t.TempDir()
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"MM_CODER_TEST_SERVER=1",
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME="+filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
	)
	return append(env, extra...)
}

func readCopilotLog(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log %s: %v", path, err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var item map[string]any
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			t.Fatalf("unmarshal log line %q: %v", line, err)
		}
		out = append(out, item)
	}
	return out
}

func TestCopilotArgsAndInitializeCapabilities(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name            string
		bypass          bool
		canAsk          bool
		wantAllowAll    bool
		wantInteractive bool
		wantElicitation bool
	}{
		{name: "manual interactive", bypass: false, canAsk: true, wantAllowAll: false, wantInteractive: true, wantElicitation: true},
		{name: "bypass interactive", bypass: true, canAsk: true, wantAllowAll: true, wantInteractive: true, wantElicitation: false},
		{name: "non-interactive", bypass: true, canAsk: false, wantAllowAll: true, wantInteractive: false, wantElicitation: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "copilot.log")
			var sessions Sessions
			defer sessions.Close()
			out, err := sessions.Run(context.Background(), "scope-1", Request{
				Backend:         "copilot",
				Command:         exe,
				CWD:             t.TempDir(),
				Task:            "hello",
				Env:             copilotTestEnv(t, "MM_COPILOT_LOG="+logPath),
				BypassApprovals: tc.bypass,
				CanAsk:          tc.canAsk,
			})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if out != "copilot:hello" {
				t.Fatalf("out = %q, want copilot:hello", out)
			}
			entries := readCopilotLog(t, logPath)
			if len(entries) < 2 {
				t.Fatalf("entries = %+v", entries)
			}
			rawArgs, _ := entries[0]["args"].([]any)
			var args []string
			for _, a := range rawArgs {
				if s, ok := a.(string); ok {
					args = append(args, s)
				}
			}
			for _, required := range []string{"--acp", "--disable-builtin-mcps", "--no-auto-update"} {
				if !slices.Contains(args, required) {
					t.Fatalf("args = %v, missing %s", args, required)
				}
			}
			if got := slices.Contains(args, "--allow-all"); got != tc.wantAllowAll {
				t.Fatalf("args = %v, has --allow-all = %v, want %v", args, got, tc.wantAllowAll)
			}

			var initReq map[string]any
			for _, e := range entries[1:] {
				if e["method"] == "initialize" {
					initReq = e
					break
				}
			}
			if initReq == nil {
				t.Fatalf("initialize request not logged: %+v", entries)
			}
			params := initReq["params"].(map[string]any)
			caps := params["clientCapabilities"].(map[string]any)
			meta := caps["_meta"].(map[string]any)
			copilotMeta := meta["github.com/copilot"].(map[string]any)
			if got := copilotMeta["interactive"].(bool); got != tc.wantInteractive {
				t.Fatalf("interactive = %v, want %v", got, tc.wantInteractive)
			}
			evRaw, _ := copilotMeta["events"].([]any)
			if len(evRaw) != 1 || evRaw[0] != "assistant.usage" {
				t.Fatalf("events = %#v, want [assistant.usage]", evRaw)
			}
			_, hasElicit := caps["elicitation"]
			if hasElicit != tc.wantElicitation {
				t.Fatalf("has elicitation = %v, want %v (caps=%+v)", hasElicit, tc.wantElicitation, caps)
			}
		})
	}
}

func TestCopilotStreamingAndPerCallAssistantUsage(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var sessions Sessions
	defer sessions.Close()

	var events []Event
	var progressLines []string
	var notes []string
	var gotRun coderusage.Run

	out, err := sessions.Run(context.Background(), "scope-stream", Request{
		Backend:         "copilot",
		Command:         exe,
		CWD:             t.TempDir(),
		Task:            "stream-rich",
		Env:             copilotTestEnv(t),
		BypassApprovals: true,
		Stream:          func(ev Event) { events = append(events, ev) },
		Progress:        func(step string) { progressLines = append(progressLines, step) },
		Note:            func(text string) { notes = append(notes, text) },
		Report:          func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run },
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if out != "Checking files.\n\nAll tests pass." {
		t.Fatalf("out = %q", out)
	}
	if !slices.Contains(notes, "Checking files.") {
		t.Fatalf("notes = %v, want Checking files.", notes)
	}
	if !slices.Contains(progressLines, "planning") || !slices.Contains(progressLines, "Run go test") {
		t.Fatalf("progress = %v", progressLines)
	}

	var hasThinking, hasPlan, hasToolCall, hasToolResult bool
	var streamedText strings.Builder
	for _, ev := range events {
		switch ev.Kind {
		case EventThinkingDelta:
			if ev.Text == "Inspecting workspace" {
				hasThinking = true
			}
		case EventPlan:
			if len(ev.Plan) == 1 && ev.Plan[0].Step == "Read main.go" {
				hasPlan = true
			}
		case EventToolCall:
			if ev.ID == "tc-1" && ev.Title == "Run go test" {
				hasToolCall = true
			}
		case EventToolResult:
			if ev.ID == "tc-1" && ev.Output == "PASS" && !ev.IsError {
				hasToolResult = true
			}
		case EventTextDelta:
			streamedText.WriteString(ev.Text)
		}
	}
	if !hasThinking || !hasPlan || !hasToolCall || !hasToolResult {
		t.Fatalf("missing expected stream events: thinking=%v plan=%v call=%v result=%v (events=%+v)", hasThinking, hasPlan, hasToolCall, hasToolResult, events)
	}
	if streamedText.String() != out {
		t.Fatalf("streamed text %q != final output %q", streamedText.String(), out)
	}

	// Verify multi-model, multi-call assistant.usage grouping into Requests (PricingParts).
	if gotRun.Backend != coderusage.BackendCopilot || gotRun.Turns != 3 || len(gotRun.Models) != 2 {
		t.Fatalf("run = %+v", gotRun)
	}
	if gotRun.Models[0].Model != "claude-sonnet-4.5" || gotRun.Models[0].InputTokens != 300 || gotRun.Models[0].CachedInputTokens != 100 || gotRun.Models[0].CacheCreationInputTokens != 20 || gotRun.Models[0].OutputTokens != 40 || len(gotRun.Models[0].Requests) != 1 {
		t.Fatalf("model[0] = %+v", gotRun.Models[0])
	}
	if gotRun.Models[1].Model != "gpt-5.2" || gotRun.Models[1].InputTokens != 1200 || gotRun.Models[1].CachedInputTokens != 600 || gotRun.Models[1].CacheCreationInputTokens != 50 || gotRun.Models[1].OutputTokens != 200 || gotRun.Models[1].ReasoningTokens != 20 || len(gotRun.Models[1].Requests) != 2 {
		t.Fatalf("model[1] = %+v", gotRun.Models[1])
	}
	recs := gotRun.Records(context.Background(), time.Now())
	if len(recs) != 2 || recs[0].APIHost != "github-copilot-cli" || len(recs[1].PricingParts) != 2 {
		t.Fatalf("records = %+v", recs)
	}
}

func TestCopilotFallbackUsageAndEmptyReply(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var sessions Sessions
	defer sessions.Close()

	var gotRun coderusage.Run
	out, err := sessions.Run(context.Background(), "scope-fallback", Request{
		Backend:         "copilot",
		Command:         exe,
		CWD:             t.TempDir(),
		Task:            "fallback-usage",
		Env:             copilotTestEnv(t),
		BypassApprovals: true,
		Report:          func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run },
	})
	if err != nil {
		t.Fatalf("Run(fallback-usage) error = %v", err)
	}
	if out != "Used fallback usage." {
		t.Fatalf("out = %q", out)
	}
	if gotRun.Turns != 1 || len(gotRun.Models) != 1 {
		t.Fatalf("gotRun = %+v", gotRun)
	}
	m := gotRun.Models[0]
	if m.Model != "claude-sonnet-4.5" || m.InputTokens != 220 || m.OutputTokens != 35 || m.CachedInputTokens != 60 || m.CacheCreationInputTokens != 15 || m.ReasoningTokens != 9 {
		t.Fatalf("fallback model = %+v", m)
	}

	emptyOut, err := sessions.Run(context.Background(), "scope-empty", Request{
		Backend:         "copilot",
		Command:         exe,
		CWD:             t.TempDir(),
		Task:            "empty-reply",
		Env:             copilotTestEnv(t),
		BypassApprovals: true,
	})
	if err != nil {
		t.Fatalf("Run(empty-reply) error = %v", err)
	}
	if emptyOut != copilotNoTextReply {
		t.Fatalf("emptyOut = %q, want %q", emptyOut, copilotNoTextReply)
	}
}

func TestCopilotPermissionsAndElicitation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("manual allow and reject", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			option int
			want   string
		}{
			{name: "allow", option: 0, want: "perm=selected:allow-once"},
			{name: "reject", option: 1, want: "perm=selected:reject-once"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var sessions Sessions
				defer sessions.Close()
				var asked Question
				out, err := sessions.Run(context.Background(), "perm-"+tc.name, Request{
					Backend: "copilot",
					Command: exe,
					CWD:     t.TempDir(),
					Task:    "permission",
					Env:     copilotTestEnv(t),
					CanAsk:  true,
					Ask: func(_ context.Context, q Question) (Answer, error) {
						asked = q
						return Answer{Option: tc.option}, nil
					},
				})
				if err != nil {
					t.Fatalf("Run() error = %v", err)
				}
				if out != tc.want {
					t.Fatalf("out = %q, want %q", out, tc.want)
				}
				if !asked.ChoicesOnly || !strings.Contains(asked.Text, "rm -rf build") || len(asked.Options) != 2 {
					t.Fatalf("asked = %+v", asked)
				}
			})
		}
	})

	t.Run("bypass auto allow_once with note", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		var notes []string
		out, err := sessions.Run(context.Background(), "perm-bypass", Request{
			Backend:         "copilot",
			Command:         exe,
			CWD:             t.TempDir(),
			Task:            "permission",
			Env:             copilotTestEnv(t),
			BypassApprovals: true,
			Note:            func(text string) { notes = append(notes, text) },
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "perm=selected:allow-once" {
			t.Fatalf("out = %q", out)
		}
		if len(notes) == 0 || !strings.Contains(notes[0], "allowed once") {
			t.Fatalf("notes = %v", notes)
		}
	})

	t.Run("elicitation form maps enum and text through ask", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		var questions []Question
		out, err := sessions.Run(context.Background(), "elicit-ok", Request{
			Backend: "copilot",
			Command: exe,
			CWD:     t.TempDir(),
			Task:    "elicit-form",
			Env:     copilotTestEnv(t),
			CanAsk:  true,
			Ask: func(_ context.Context, q Question) (Answer, error) {
				questions = append(questions, q)
				if len(q.Options) > 0 {
					return Answer{Option: 1}, nil // "prod"
				}
				return Answer{Option: -1, Text: "v1.2.3"}, nil
			},
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "elicit=accept env=prod tag=v1.2.3" {
			t.Fatalf("out = %q", out)
		}
		if len(questions) != 2 {
			t.Fatalf("questions = %+v", questions)
		}
	})

	t.Run("unsupported elicitation schema declines cleanly without hanging", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		out, err := sessions.Run(context.Background(), "elicit-decline", Request{
			Backend: "copilot",
			Command: exe,
			CWD:     t.TempDir(),
			Task:    "elicit-unsupported",
			Env:     copilotTestEnv(t),
			CanAsk:  true,
			Ask: func(context.Context, Question) (Answer, error) {
				t.Fatal("Ask should not be called for unsupported schema")
				return Answer{}, nil
			},
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "elicit=decline" {
			t.Fatalf("out = %q, want elicit=decline", out)
		}
	})
}

func TestCopilotSessionLoadAndFallback(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("reopens cold session without leaking replayed updates", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		var notes, steps []string
		var gotSession string
		out, err := sessions.Run(context.Background(), "load-ok", Request{
			Backend:         "copilot",
			Command:         exe,
			CWD:             t.TempDir(),
			Task:            "follow up",
			SessionID:       "existing-cop-99",
			Env:             copilotTestEnv(t),
			BypassApprovals: true,
			Note:            func(s string) { notes = append(notes, s) },
			Progress:        func(s string) { steps = append(steps, s) },
			Session:         func(id string) { gotSession = id },
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "copilot:follow up" {
			t.Fatalf("out = %q (leaked replay?)", out)
		}
		if gotSession != "existing-cop-99" {
			t.Fatalf("session = %q, want existing-cop-99", gotSession)
		}
		if len(notes) != 0 || len(steps) != 0 {
			t.Fatalf("replayed updates leaked: notes=%v steps=%v", notes, steps)
		}
	})

	t.Run("falls back to session/new with note when session/load fails", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		var notes []string
		var gotSession string
		out, err := sessions.Run(context.Background(), "load-miss", Request{
			Backend:         "copilot",
			Command:         exe,
			CWD:             t.TempDir(),
			Task:            "fresh start",
			SessionID:       "gone-session",
			Env:             copilotTestEnv(t, "MM_COPILOT_SESSION=missing", "MM_CODER_FRESH_ID=cop-fresh-2"),
			BypassApprovals: true,
			Note:            func(s string) { notes = append(notes, s) },
			Session:         func(id string) { gotSession = id },
		})
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "copilot:fresh start" || gotSession != "cop-fresh-2" {
			t.Fatalf("out=%q session=%q", out, gotSession)
		}
		if !slices.Contains(notes, copilotNewSessionNote) {
			t.Fatalf("notes = %v, want %q", notes, copilotNewSessionNote)
		}
	})
}

func TestCopilotCancelKeepWarmAndUnauthenticated(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("cancellation preserves collected usage and keeps session warm", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		ctx, cancel := context.WithCancel(context.Background())
		var gotRun coderusage.Run
		var pids []int
		cwd := t.TempDir()
		env := copilotTestEnv(t)

		_, err := sessions.Run(ctx, "cancel-scope", Request{
			Backend:         "copilot",
			Command:         exe,
			CWD:             cwd,
			Task:            "cancel-wait",
			Env:             env,
			BypassApprovals: true,
			Process:         func(pid int) { pids = append(pids, pid) },
			Stream: func(ev Event) {
				if ev.Kind == EventTextDelta {
					cancel()
				}
			},
			Report: func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run },
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(gotRun.Models) != 1 || gotRun.Models[0].InputTokens != 120 {
			t.Fatalf("cancelled run usage not preserved: %+v", gotRun)
		}
		// Next turn reuses the same warm process because session/cancel settled cleanly.
		out, err := sessions.Run(context.Background(), "cancel-scope", Request{
			Backend:         "copilot",
			Command:         exe,
			CWD:             cwd,
			Task:            "after cancel",
			Env:             env,
			BypassApprovals: true,
			Process:         func(pid int) { pids = append(pids, pid) },
		})
		if err != nil {
			t.Fatalf("second Run() error = %v", err)
		}
		if out != "copilot:after cancel" {
			t.Fatalf("out = %q", out)
		}
		if len(pids) != 2 || pids[0] != pids[1] {
			t.Fatalf("pids = %v, want warm process reuse after settled cancel", pids)
		}
	})

	t.Run("cancellation preserves fallback usage from cancelled result", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		ctx, cancel := context.WithCancel(context.Background())
		var gotRun coderusage.Run

		_, err := sessions.Run(ctx, "cancel-fb", Request{
			Backend:         "copilot",
			Command:         exe,
			CWD:             t.TempDir(),
			Task:            "cancel-wait-fallback",
			Env:             copilotTestEnv(t),
			BypassApprovals: true,
			Stream: func(ev Event) {
				if ev.Kind == EventTextDelta {
					cancel()
				}
			},
			Report: func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run },
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(gotRun.Models) != 1 || gotRun.Models[0].InputTokens != 45 || gotRun.Models[0].OutputTokens != 7 {
			t.Fatalf("cancelled fallback usage = %+v", gotRun)
		}
	})

	t.Run("unauthenticated -32000 sets NotSignedIn", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		var gotRun coderusage.Run
		_, err := sessions.Run(context.Background(), "unauth-scope", Request{
			Backend:         "copilot",
			Command:         exe,
			CWD:             t.TempDir(),
			Task:            "hello",
			Env:             copilotTestEnv(t, "MM_CODER_AUTH=missing"),
			BypassApprovals: true,
			Report:          func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run },
		})
		if err == nil || !strings.Contains(err.Error(), "copilot login") || !strings.Contains(err.Error(), "COPILOT_GITHUB_TOKEN") {
			t.Fatalf("err = %v, want actionable sign-in error", err)
		}
		if !gotRun.NotSignedIn {
			t.Fatalf("gotRun.NotSignedIn = false, want true")
		}
	})
}
