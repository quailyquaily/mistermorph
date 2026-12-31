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
	"github.com/quailyquaily/mistermorph/internal/proctrack"
)

// museWantArgs is the whole command line of a Muse Code session's process.
var museWantArgs = []string{
	"acp",
	"-c", "feature_config.enabled=false",
	"-c", "local_session_messaging.enabled=false",
	"-c", "tools.cua.enabled=false",
	"-c", "telemetry.enabled=false",
	"-c", "tui.feedback_enabled=false",
	"-c", "tui.diagnostic_upload_enabled=false",
}

// museWantEnv are the variables every Muse Code process gets.
var museWantEnv = map[string]string{
	"MUSE_NO_AUTO_UPDATE":                       "1",
	"TBH_DISABLE_FEATURE_CONFIG":                "1",
	"TBH_DISABLE_TELEMETRY":                     "1",
	"MUSE_EXPERIMENTAL_REMOTE_MSP":              "0",
	"MUSE_EXPERIMENTAL_EXTERNAL_DOOR":           "0",
	"MUSE_EXPERIMENTAL_MUSE_SERVICE":            "0",
	"MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING": "0",
	"MUSE_EXPERIMENTAL_CUA":                     "0",
}

func isFakeMuse(args []string) bool {
	return len(args) > 0 && args[0] == "acp" && slices.Contains(args, "feature_config.enabled=false")
}

// fakeMuse stands in for `muse acp -c ...`, answering as Muse Code 1.5.5 was seen to (echo
// provider, 2026-12-31): its initialize result, session/new with its modes, session/load with a
// replay of the conversation, session/resume without one, session/set_mode, session/cancel.
// Environment controls:
//
//	MM_MUSE_LOG       path to append JSON log lines (args and environment, then received messages)
//	MM_CODER_AUTH     "missing" -> session/new, session/load and session/resume fail with -32000
//	MM_MUSE_REOPEN    "load" -> advertise loadSession only; "none" -> neither
//	MM_MUSE_SESSION   "missing" -> session/load and session/resume fail with -32020
//	MM_MUSE_MODE      the mode a reopened session is in (default onRequest)
//	MM_MUSE_SET_MODE  "fail" -> session/set_mode fails with -32602
//	MM_CODER_FRESH_ID the id session/new gives
func fakeMuse() {
	logLine := func(v any) {
		path := os.Getenv("MM_MUSE_LOG")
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
	logLine(map[string]any{"args": os.Args[1:], "env": os.Environ()})

	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"jsonrpc": "2.0", "id": id, "result": v}) }
	fail := func(id json.RawMessage, code int, message string, data any) {
		e := map[string]any{"code": code, "message": message}
		if data != nil {
			e["data"] = data
		}
		write(map[string]any{"jsonrpc": "2.0", "id": id, "error": e})
	}
	sessionID := "muse-s1"
	update := func(u map[string]any) {
		write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sessionID, "update": u}})
	}
	say := func(text string) {
		update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}, "messageId": "m-1"})
	}
	mode := "onRequest"
	modes := func() map[string]any {
		return map[string]any{
			"currentModeId": mode,
			"availableModes": []any{
				map[string]any{"id": "allowAll", "name": "Allow all"},
				map[string]any{"id": "promptUnmatched", "name": "Ask before unmatched actions"},
				map[string]any{"id": "onRequest", "name": "Ask on request"},
				map[string]any{"id": "denyUnmatched", "name": "Deny unmatched actions"},
			},
		}
	}

	var (
		promptID json.RawMessage
		answered func(m message)
		authed   = os.Getenv("MM_CODER_AUTH") != "missing"
		reqSeq   = 0
	)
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
			sessionCaps := map[string]any{"list": map[string]any{}, "resume": map[string]any{}, "additionalDirectories": map[string]any{}}
			load := true
			switch os.Getenv("MM_MUSE_REOPEN") {
			case "load":
				delete(sessionCaps, "resume")
			case "none":
				delete(sessionCaps, "resume")
				load = false
			}
			reply(m.ID, map[string]any{
				"protocolVersion": 1,
				"agentCapabilities": map[string]any{
					"loadSession":         load,
					"promptCapabilities":  map[string]any{"image": true, "audio": false, "embeddedContext": true},
					"mcpCapabilities":     map[string]any{"http": true, "sse": false},
					"sessionCapabilities": sessionCaps,
				},
				"authMethods": []any{map[string]any{"id": "muse-login", "name": "Log in to Muse"}},
				"agentInfo":   map[string]any{"name": "muse", "version": "1.5.5"},
			})
		case "session/new":
			if !authed {
				fail(m.ID, -32000, "log in to Muse before opening a session", nil)
				continue
			}
			if fresh := os.Getenv("MM_CODER_FRESH_ID"); fresh != "" {
				sessionID = fresh
			}
			reply(m.ID, map[string]any{"sessionId": sessionID, "modes": modes()})
		case "session/load", "session/resume":
			if !authed {
				fail(m.ID, -32000, "log in to Muse before opening a session", nil)
				continue
			}
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if os.Getenv("MM_MUSE_SESSION") == "missing" {
				fail(m.ID, -32020, "session "+p.SessionID+" not found", map[string]any{"kind": "sessionNotFound", "retryable": false, "sessionId": p.SessionID})
				continue
			}
			if p.SessionID != "" {
				sessionID = p.SessionID
			}
			if v := os.Getenv("MM_MUSE_MODE"); v != "" {
				mode = v
			}
			if m.Method == "session/load" {
				// The earlier conversation is replayed before session/load is answered.
				update(map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": "old prompt"}})
				update(map[string]any{"sessionUpdate": "usage_update", "used": 0, "size": 0})
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "REPLAYED HISTORY"}})
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "old-1", "kind": "execute", "title": "old command"})
			}
			reply(m.ID, map[string]any{"modes": modes()})
		case "session/set_mode":
			var p struct {
				ModeID string `json:"modeId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if os.Getenv("MM_MUSE_SET_MODE") == "fail" {
				fail(m.ID, -32602, "Invalid params: this session offers no mode `"+p.ModeID+"`", nil)
				continue
			}
			mode = p.ModeID
			update(map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{}})
			update(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": mode})
			reply(m.ID, map[string]any{})
		case "session/cancel":
			if promptID != nil {
				id := promptID
				promptID, answered = nil, nil
				reply(id, map[string]any{"stopReason": "cancelled"})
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
				// The same updates as fakeCopilot's stream-rich, for the parity test.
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
				reply(m.ID, map[string]any{"stopReason": "end_turn"})
			case "mode":
				say("mode=" + mode)
				reply(m.ID, map[string]any{"stopReason": "end_turn"})
			case "acp-usage":
				say("Used tokens.")
				reply(m.ID, map[string]any{
					"stopReason": "end_turn",
					"usage":      map[string]any{"inputTokens": 220, "outputTokens": 35, "totalTokens": 255, "thoughtTokens": 9, "cachedReadTokens": 60, "cachedWriteTokens": 15},
				})
			case "empty-reply":
				reply(m.ID, map[string]any{"stopReason": "end_turn"})
			case "permission":
				id := m.ID
				promptID = id
				reqSeq++
				write(map[string]any{"jsonrpc": "2.0", "id": reqSeq, "method": "session/request_permission", "params": map[string]any{
					"sessionId": sessionID,
					"toolCall":  map[string]any{"toolCallId": "perm-1", "title": "Run `rm -rf build`", "kind": "execute"},
					"options": []any{
						map[string]any{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
						map[string]any{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
					},
				}})
				answered = func(ans message) {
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
				}
			case "cancel-wait":
				promptID = m.ID
				say("working...")
			case "unknown-request":
				reqSeq++
				write(map[string]any{"jsonrpc": "2.0", "id": reqSeq, "method": "fs/read_text_file", "params": map[string]any{"sessionId": sessionID, "path": "/etc/hosts"}})
				promptID = m.ID
			default:
				say("echo: " + task)
				update(map[string]any{"sessionUpdate": "usage_update", "used": 0, "size": 0, "_meta": map[string]any{"dev.muse": map[string]any{"contextSizeUnknown": true}}})
				reply(m.ID, map[string]any{"stopReason": "end_turn"})
			}
		}
	}
}

// museTestEnv is a stand-in's environment under a throwaway home, with no Muse sign-in in it.
func museTestEnv(t *testing.T, extra ...string) []string {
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

func museRequest(t *testing.T, task string, extraEnv ...string) Request {
	t.Helper()
	return Request{Backend: "muse", Command: os.Args[0], CWD: t.TempDir(), Task: task, Env: museTestEnv(t, extraEnv...)}
}

// museLogMethods lists the methods the stand-in received, in order.
func museLogMethods(entries []map[string]any) []string {
	var methods []string
	for _, e := range entries {
		if method, _ := e["method"].(string); method != "" {
			methods = append(methods, method)
		}
	}
	return methods
}

func museLogEntry(entries []map[string]any, method string) map[string]any {
	for _, e := range entries {
		if e["method"] == method {
			return e
		}
	}
	return nil
}

func TestMuseLaunchContractAndApprovalMode(t *testing.T) {
	for _, tc := range []struct {
		name            string
		bypass, canAsk  bool
		wantElicitation bool
		wantSetMode     string
		wantMode        string
	}{
		{name: "manual interactive", canAsk: true, wantElicitation: true, wantMode: "onRequest"},
		{name: "manual non-interactive", wantMode: "onRequest"},
		{name: "bypass interactive", bypass: true, canAsk: true, wantSetMode: "allowAll", wantMode: "allowAll"},
		{name: "bypass non-interactive", bypass: true, wantSetMode: "allowAll", wantMode: "allowAll"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "muse.log")
			var sessions Sessions
			defer sessions.Close()
			// What the caller's environment says about these variables never reaches the process.
			req := museRequest(t, "mode", "MM_MUSE_LOG="+logPath,
				"MUSE_NO_AUTO_UPDATE=0", "TBH_DISABLE_TELEMETRY=0", "MUSE_EXPERIMENTAL_CUA=1", "MUSE_EXPERIMENTAL_REMOTE_MSP=1")
			req.BypassApprovals, req.CanAsk = tc.bypass, tc.canAsk
			out, err := sessions.Run(context.Background(), "scope-1", req)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if out != "mode="+tc.wantMode {
				t.Fatalf("out = %q, want mode=%s", out, tc.wantMode)
			}
			entries := readCopilotLog(t, logPath)
			if len(entries) < 2 {
				t.Fatalf("entries = %+v", entries)
			}

			var args []string
			for _, a := range entries[0]["args"].([]any) {
				args = append(args, a.(string))
			}
			if !slices.Equal(args, museWantArgs) {
				t.Fatalf("args = %q, want %q", args, museWantArgs)
			}
			for _, a := range args {
				if a == "serve" || strings.HasPrefix(a, "--allow") || a == "--listen" || a == "--join" || a == "--enable-remote" {
					t.Fatalf("args = %q hold %q", args, a)
				}
			}

			got := map[string][]string{}
			for _, raw := range entries[0]["env"].([]any) {
				name, value, _ := strings.Cut(raw.(string), "=")
				if _, ok := museWantEnv[name]; ok {
					got[name] = append(got[name], value)
				}
			}
			for name, want := range museWantEnv {
				if !slices.Equal(got[name], []string{want}) {
					t.Fatalf("%s = %q, want one entry %q", name, got[name], want)
				}
			}

			initReq := museLogEntry(entries, "initialize")
			if initReq == nil {
				t.Fatalf("initialize not logged: %+v", entries)
			}
			params := initReq["params"].(map[string]any)
			if params["protocolVersion"] != float64(1) {
				t.Fatalf("protocolVersion = %v", params["protocolVersion"])
			}
			caps := params["clientCapabilities"].(map[string]any)
			if _, has := caps["elicitation"]; has != tc.wantElicitation {
				t.Fatalf("elicitation capability = %v, want %v (%+v)", has, tc.wantElicitation, caps)
			}

			wantMethods := []string{"initialize", "session/new"}
			if tc.wantSetMode != "" {
				wantMethods = append(wantMethods, "session/set_mode")
			}
			wantMethods = append(wantMethods, "session/prompt")
			if methods := museLogMethods(entries); !slices.Equal(methods, wantMethods) {
				t.Fatalf("methods = %v, want %v", methods, wantMethods)
			}
			if tc.wantSetMode != "" {
				p := museLogEntry(entries, "session/set_mode")["params"].(map[string]any)
				if p["modeId"] != tc.wantSetMode || p["sessionId"] != "muse-s1" {
					t.Fatalf("session/set_mode params = %+v", p)
				}
			}
			if s := testSession(t, &sessions, "scope-1", "muse"); !s.acpCanReopen || !s.isResumable("muse") {
				t.Fatalf("acpCanReopen = %v, want a session that can sleep", s.acpCanReopen)
			}
		})
	}
}

func TestMuseReopenSessionAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, reopen, wantMethod string
	}{
		{name: "resume when advertised", reopen: "", wantMethod: "session/resume"},
		{name: "load when only loadSession", reopen: "load", wantMethod: "session/load"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "muse.log")
			var sessions Sessions
			defer sessions.Close()
			var notes, steps []string
			var events []Event
			var gotSession string
			req := museRequest(t, "follow up", "MM_MUSE_LOG="+logPath, "MM_MUSE_REOPEN="+tc.reopen)
			req.SessionID = "existing-muse-99"
			req.Note = func(s string) { notes = append(notes, s) }
			req.Progress = func(s string) { steps = append(steps, s) }
			req.Session = func(id string) { gotSession = id }
			req.Stream = func(ev Event) { events = append(events, ev) }
			out, err := sessions.Run(context.Background(), "reopen", req)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if out != "echo: follow up" {
				t.Fatalf("out = %q (leaked replay?)", out)
			}
			if gotSession != "existing-muse-99" {
				t.Fatalf("session = %q", gotSession)
			}
			if len(notes) != 0 || len(steps) != 0 || len(events) != 1 || events[0].Kind != EventTextDelta {
				t.Fatalf("replayed updates leaked: notes=%v steps=%v events=%+v", notes, steps, events)
			}
			entries := readCopilotLog(t, logPath)
			if methods := museLogMethods(entries); !slices.Equal(methods, []string{"initialize", tc.wantMethod, "session/prompt"}) {
				t.Fatalf("methods = %v", methods)
			}
			p := museLogEntry(entries, tc.wantMethod)["params"].(map[string]any)
			if p["sessionId"] != "existing-muse-99" || p["cwd"] != req.CWD {
				t.Fatalf("%s params = %+v", tc.wantMethod, p)
			}
		})
	}

	for _, reopen := range []string{"", "load"} {
		t.Run("falls back to session/new when the session is gone, reopen="+reopen, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "muse.log")
			var sessions Sessions
			defer sessions.Close()
			var notes []string
			var gotSession string
			req := museRequest(t, "fresh start", "MM_MUSE_LOG="+logPath, "MM_MUSE_REOPEN="+reopen, "MM_MUSE_SESSION=missing", "MM_CODER_FRESH_ID=muse-fresh-2")
			req.SessionID = "gone-session"
			req.BypassApprovals = true
			req.Note = func(s string) { notes = append(notes, s) }
			req.Session = func(id string) { gotSession = id }
			out, err := sessions.Run(context.Background(), "load-miss", req)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if out != "echo: fresh start" || gotSession != "muse-fresh-2" {
				t.Fatalf("out=%q session=%q", out, gotSession)
			}
			if !slices.Equal(notes, []string{museNewSessionNote}) {
				t.Fatalf("notes = %v", notes)
			}
			methods := museLogMethods(readCopilotLog(t, logPath))
			if len(methods) != 5 || methods[2] != "session/new" || methods[3] != "session/set_mode" || methods[4] != "session/prompt" {
				t.Fatalf("methods = %v", methods)
			}
		})
	}

	t.Run("no reopen capability starts a new session and cannot sleep", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := museRequest(t, "hello", "MM_MUSE_REOPEN=none")
		req.SessionID = "existing-muse-99"
		var notes []string
		req.Note = func(s string) { notes = append(notes, s) }
		if out, err := sessions.Run(context.Background(), "no-reopen", req); err != nil || out != "echo: hello" {
			t.Fatalf("out=%q err=%v", out, err)
		}
		if !slices.Equal(notes, []string{museNewSessionNote}) {
			t.Fatalf("notes = %v", notes)
		}
		if s := testSession(t, &sessions, "no-reopen", "muse"); s.acpCanReopen || s.isResumable("muse") {
			t.Fatal("a session that cannot be reopened is resumable")
		}
	})
}

// The CLI keeps a session's approval mode with the session: a session an allow-all run left
// behind must not run every action unasked for a run that asks.
func TestMuseReopenedSessionModeFollowsBypass(t *testing.T) {
	t.Run("allowAll session is put back to onRequest without bypass", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "muse.log")
		var sessions Sessions
		defer sessions.Close()
		req := museRequest(t, "mode", "MM_MUSE_LOG="+logPath, "MM_MUSE_MODE=allowAll")
		req.SessionID = "kept"
		out, err := sessions.Run(context.Background(), "mode-back", req)
		if err != nil || out != "mode=onRequest" {
			t.Fatalf("out=%q err=%v", out, err)
		}
		entries := readCopilotLog(t, logPath)
		if p := museLogEntry(entries, "session/set_mode")["params"].(map[string]any); p["modeId"] != "onRequest" {
			t.Fatalf("session/set_mode params = %+v", p)
		}
	})

	t.Run("allowAll session that cannot leave the mode is not used", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "muse.log")
		var sessions Sessions
		defer sessions.Close()
		req := museRequest(t, "mode", "MM_MUSE_LOG="+logPath, "MM_MUSE_MODE=allowAll", "MM_MUSE_SET_MODE=fail")
		req.SessionID = "kept"
		out, err := sessions.Run(context.Background(), "mode-stuck", req)
		if err == nil || !strings.Contains(err.Error(), "allow-all mode") {
			t.Fatalf("out=%q err=%v, want the allow-all refusal", out, err)
		}
		if methods := museLogMethods(readCopilotLog(t, logPath)); slices.Contains(methods, "session/prompt") {
			t.Fatalf("methods = %v: the prompt was sent", methods)
		}
	})

	t.Run("bypass keeps an allowAll session without another switch", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "muse.log")
		var sessions Sessions
		defer sessions.Close()
		req := museRequest(t, "mode", "MM_MUSE_LOG="+logPath, "MM_MUSE_MODE=allowAll")
		req.SessionID = "kept"
		req.BypassApprovals = true
		out, err := sessions.Run(context.Background(), "mode-keep", req)
		if err != nil || out != "mode=allowAll" {
			t.Fatalf("out=%q err=%v", out, err)
		}
		if methods := museLogMethods(readCopilotLog(t, logPath)); slices.Contains(methods, "session/set_mode") {
			t.Fatalf("methods = %v", methods)
		}
	})

	t.Run("bypass turned off restarts the process and leaves allowAll", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "muse.log")
		var sessions Sessions
		defer sessions.Close()
		req := museRequest(t, "mode", "MM_MUSE_LOG="+logPath)
		req.BypassApprovals = true
		var pids []int
		req.Process = func(pid int) { pids = append(pids, pid) }
		if out, err := sessions.Run(context.Background(), "toggle", req); err != nil || out != "mode=allowAll" {
			t.Fatalf("turn 1: out=%q err=%v", out, err)
		}
		// The stand-in keeps no state between processes; the real CLI keeps the mode, which
		// MM_MUSE_MODE stands for here.
		req.Env = append(slices.Clone(req.Env), "MM_MUSE_MODE=allowAll")
		req.BypassApprovals = false
		// The environment differs, so the process restarts as it does for the changed bypass.
		if out, err := sessions.Run(context.Background(), "toggle", req); err != nil || out != "mode=onRequest" {
			t.Fatalf("turn 2: out=%q err=%v", out, err)
		}
		if len(pids) != 2 || pids[0] == pids[1] {
			t.Fatalf("pids = %v, want a new process", pids)
		}
	})

	t.Run("bypass whose switch is refused goes on and allows requests once", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := museRequest(t, "permission", "MM_MUSE_SET_MODE=fail")
		req.BypassApprovals = true
		var notes []string
		req.Note = func(s string) { notes = append(notes, s) }
		out, err := sessions.Run(context.Background(), "mode-refused", req)
		if err != nil || out != "perm=selected:allow-once" {
			t.Fatalf("out=%q err=%v", out, err)
		}
		if len(notes) != 2 || notes[0] != museAllowAllNote || !strings.Contains(notes[1], "allowed once") {
			t.Fatalf("notes = %q", notes)
		}
	})
}

func TestMusePermissionThroughAsk(t *testing.T) {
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
			var askID string
			req := museRequest(t, "permission")
			req.CanAsk = true
			req.Ask = func(ctx context.Context, q Question) (Answer, error) {
				asked, askID = q, AskIDFromContext(ctx)
				return Answer{Option: tc.option}, nil
			}
			out, err := sessions.Run(context.Background(), "perm-"+tc.name, req)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if out != tc.want {
				t.Fatalf("out = %q, want %q", out, tc.want)
			}
			if !asked.ChoicesOnly || !strings.Contains(asked.Text, "rm -rf build") || !slices.Equal(asked.Options, []string{"Allow once", "Reject"}) || askID == "" {
				t.Fatalf("asked = %+v id=%q", asked, askID)
			}
		})
	}

	t.Run("nobody to ask fails the turn", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		_, err := sessions.Run(context.Background(), "perm-nobody", museRequest(t, "permission"))
		if err == nil || !strings.Contains(err.Error(), "coder needs a user answer") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a request this host does not answer ends the turn", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		_, err := sessions.Run(context.Background(), "unknown", museRequest(t, "unknown-request"))
		if err == nil || !strings.Contains(err.Error(), "fs/read_text_file") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestMuseCancelMidTurnKeepsSessionWarm(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "muse.log")
	var sessions Sessions
	defer sessions.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var pids []int
	req := museRequest(t, "cancel-wait", "MM_MUSE_LOG="+logPath)
	req.Process = func(pid int) { pids = append(pids, pid) }
	req.Stream = func(ev Event) {
		if ev.Kind == EventTextDelta {
			cancel()
		}
	}
	out, err := sessions.Run(ctx, "cancel-scope", req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if out != "working..." {
		t.Fatalf("out = %q, want the text before the cancel", out)
	}
	req.Task, req.Stream = "after cancel", nil
	out, err = sessions.Run(context.Background(), "cancel-scope", req)
	if err != nil || out != "echo: after cancel" {
		t.Fatalf("second Run: out=%q err=%v", out, err)
	}
	if len(pids) != 2 || pids[0] != pids[1] {
		t.Fatalf("pids = %v, want the warm process again after a settled cancel", pids)
	}
	methods := museLogMethods(readCopilotLog(t, logPath))
	if !slices.Equal(methods, []string{"initialize", "session/new", "session/prompt", "session/cancel", "session/prompt"}) {
		t.Fatalf("methods = %v", methods)
	}
}

func TestMuseNotSignedIn(t *testing.T) {
	for _, sessionID := range []string{"", "existing"} {
		t.Run("session="+sessionID, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			var gotRun coderusage.Run
			var reported []string
			req := museRequest(t, "hello", "MM_CODER_AUTH=missing")
			req.SessionID = sessionID
			req.Report = func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run }
			req.Session = func(id string) { reported = append(reported, id) }
			_, err := sessions.Run(context.Background(), "unauth", req)
			if err == nil || err.Error() != museSignIn || !strings.Contains(err.Error(), "muse login") {
				t.Fatalf("err = %v, want the sign-in message", err)
			}
			if !gotRun.NotSignedIn || gotRun.Backend != coderusage.BackendMuse {
				t.Fatalf("run = %+v, want NotSignedIn", gotRun)
			}
			if len(reported) != 0 {
				t.Fatalf("sessions reported = %v", reported)
			}
		})
	}
}

func TestMuseUsageFromPromptResultAndEmptyReply(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()

	var gotRun coderusage.Run
	req := museRequest(t, "acp-usage")
	req.Report = func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run }
	if out, err := sessions.Run(context.Background(), "usage", req); err != nil || out != "Used tokens." {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if gotRun.Backend != coderusage.BackendMuse || gotRun.Turns != 1 || len(gotRun.Models) != 1 {
		t.Fatalf("run = %+v", gotRun)
	}
	if m := gotRun.Models[0]; m.Model != "muse" || m.InputTokens != 220 || m.OutputTokens != 35 || m.CachedInputTokens != 60 || m.CacheCreationInputTokens != 15 || m.ReasoningTokens != 9 {
		t.Fatalf("model = %+v", m)
	}
	recs := gotRun.Records(context.Background(), time.Now())
	if len(recs) != 1 || recs[0].APIHost != "muse-code" || recs[0].Provider != "muse-code" {
		t.Fatalf("records = %+v", recs)
	}

	// A turn whose result names no usage records none: nothing is made up.
	gotRun = coderusage.Run{}
	req = museRequest(t, "hello")
	req.Report = func(run coderusage.Run, _ *coderusage.Quota) { gotRun = run }
	if out, err := sessions.Run(context.Background(), "no-usage", req); err != nil || out != "echo: hello" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if len(gotRun.Models) != 0 || len(gotRun.Records(context.Background(), time.Now())) != 0 {
		t.Fatalf("run without reported usage = %+v", gotRun)
	}

	out, err := sessions.Run(context.Background(), "empty", museRequest(t, "empty-reply"))
	if err != nil || out != museNoTextReply {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

// TestMuseLiveEchoProbe runs the real Muse Code CLI, offline: MM_MUSE_PROBE_COMMAND names its
// `muse` executable, and a wrapper adds `--provider echo` after the subcommand, so no sign-in,
// model or network is used. It checks what the stand-in above assumes of the CLI: the launch
// line is accepted, a session opens, switches to allowAll, answers, stays warm, sleeps, and is
// reopened (also by a run that asks, which puts its mode back). It runs in a throwaway home.
// Skipped unless the variable is set:
//
//	MM_MUSE_PROBE_COMMAND="$(command -v muse)" go test ./internal/codersessions -run TestMuseLiveEchoProbe -v
//
// What it cannot show: a cancel in the middle of a turn (the echo provider answers at once), and
// anything of a signed-in account (model turns, tool approvals, questions, token usage).
func TestMuseLiveEchoProbe(t *testing.T) {
	real := os.Getenv("MM_MUSE_PROBE_COMMAND")
	if real == "" {
		t.Skip("MM_MUSE_PROBE_COMMAND is not set")
	}
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	wrapper := filepath.Join(dir, "muse")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + argsLog + "'\n[ \"$1\" = acp ] || exit 64\nshift\nexec '" + real + "' acp --provider echo \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	base := time.Now()
	var sessions Sessions
	defer sessions.Close()
	now := base
	sessions.clock = func() time.Time { return now }
	sessions.procSnapshot = func() ([]proctrack.Proc, error) { return nil, nil }
	sessions.SetIdleSleepTimeout(30 * time.Minute)

	req := museRequest(t, "hello there")
	req.Command = wrapper
	req.BypassApprovals = true
	var pids []int
	var ids, notes []string
	req.Process = func(pid int) { pids = append(pids, pid) }
	req.Session = func(id string) { ids = append(ids, id) }
	req.Note = func(s string) { notes = append(notes, s) }
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	out, err := sessions.Run(ctx, "probe", req)
	if err != nil || out != "echo: hello there" {
		t.Fatalf("turn 1: out=%q err=%v", out, err)
	}
	s := testSession(t, &sessions, "probe", "muse")
	if !s.acpCanReopen {
		t.Fatal("muse advertised no way to reopen a session")
	}
	req.Task = "again"
	if out, err = sessions.Run(ctx, "probe", req); err != nil || out != "echo: again" {
		t.Fatalf("turn 2 (warm): out=%q err=%v", out, err)
	}

	now = base.Add(45 * time.Minute)
	if slept := sessions.SweepIdle(now); slept != 1 {
		t.Fatalf("SweepIdle = %d, want 1", slept)
	}
	req.Task = "after sleep"
	if out, err = sessions.Run(ctx, "probe", req); err != nil || out != "echo: after sleep" {
		t.Fatalf("turn 3 (woken): out=%q err=%v", out, err)
	}

	// Without the bypass the process restarts and the session, kept in allowAll, is put back.
	req.BypassApprovals = false
	req.Task = "asking"
	if out, err = sessions.Run(ctx, "probe", req); err != nil || out != "echo: asking" {
		t.Fatalf("turn 4 (asking): out=%q err=%v", out, err)
	}
	if len(notes) != 0 {
		t.Fatalf("notes = %q, want none (a note means a reopen or a mode switch failed)", notes)
	}
	if len(pids) != 4 || pids[0] != pids[1] || pids[1] == pids[2] || pids[2] == pids[3] {
		t.Fatalf("pids = %v, want warm, woken, restarted", pids)
	}
	if len(ids) == 0 || ids[0] == "" || len(slices.Compact(slices.Clone(ids))) != 1 {
		t.Fatalf("session ids = %q, want one session throughout", ids)
	}
	raw, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat(strings.Join(museWantArgs, " ")+"\n", 3)
	if string(raw) != want {
		t.Fatalf("launches = %q, want %q", raw, want)
	}
	t.Logf("muse echo probe: session %s, processes %v", ids[0], pids)
}
