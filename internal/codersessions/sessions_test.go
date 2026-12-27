package codersessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv("MM_CODER_ROUND5_FAKE"); mode != "" {
		runRound5Fake(mode)
		os.Exit(0)
	}
	if os.Getenv("MM_CODER_TEST_SERVER") == "1" {
		fakeServer()
		if cleanupFile := os.Getenv("MM_CODER_EOF_CLEANUP_FILE"); cleanupFile != "" {
			delay := 150 * time.Millisecond
			if raw := os.Getenv("MM_CODER_EOF_CLEANUP_DELAY"); raw != "" {
				if d, err := time.ParseDuration(raw); err == nil {
					delay = d
				}
			}
			time.Sleep(delay)
			_ = os.WriteFile(cleanupFile, []byte("cleaned\n"), 0o600)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func fakeServer() {
	if len(os.Args) > 1 && os.Args[1] == "-p" {
		fakeClaude()
		return
	}
	if isFakeGrok(os.Args[1:]) {
		fakeGrok()
		return
	}
	if isFakeAgyStream(os.Args[1:]) {
		fakeAgyStream()
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"id": id, "result": v}) }
	event := func(method string, p any) { write(map[string]any{"method": method, "params": p}) }
	count := 0
	var pending json.RawMessage
	var pendingTask string
	var activePromptID json.RawMessage
	var activeTurnID string
	sessionID := "s1"
	backend := "codex"
	if len(os.Args) > 1 && os.Args[1] == "acp" {
		backend = "agy"
	}
	finish := func(id json.RawMessage, task string) {
		if backend == "agy" {
			if task == "stream-rich" {
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Checking repo"}}})
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "First part."}}})
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "plan", "entries": []any{map[string]any{"content": "Inspect files", "status": "in_progress"}}}})
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "kind": "execute", "title": "ls -la", "rawInput": map[string]any{"cmd": "ls -la"}, "content": []any{}}})
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "kind": "execute", "title": "ls -la", "content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "main.go"}}}}})
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed"}})
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "unknown_event_kind", "foo": "bar"}})
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Second part."}}})
				reply(id, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedReadTokens": 20, "thoughtTokens": 3}})
				return
			}
			if task == "echo-env" {
				event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "ovr=" + os.Getenv("OVR_VAR")}}})
				reply(id, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 100, "outputTokens": 10}})
				return
			}
			// As agy sends them: a tool call's content is a list, and its updates repeat or omit the title.
			event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "kind": "execute", "title": "ls -la", "content": []any{}}})
			event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "kind": "execute", "title": "ls -la", "content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "total 0"}}}}})
			event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed"}})
			event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "done"}}})
			reply(id, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedReadTokens": 20, "thoughtTokens": 3}})
			return
		}
		if task == "stream-rich" {
			tid := fmt.Sprint(count)
			event("item/started", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "r1", "type": "reasoning"}})
			event("item/reasoning/summaryTextDelta", map[string]any{"threadId": sessionID, "turnId": tid, "delta": "Checking repo"})
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "r1", "type": "reasoning"}})
			event("turn/plan/updated", map[string]any{"threadId": sessionID, "turnId": tid, "explanation": "Plan steps", "plan": []any{map[string]any{"step": "Inspect files", "status": "in_progress"}}})
			event("item/started", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m1", "type": "agentMessage"}})
			event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": tid, "delta": "First "})
			event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": tid, "delta": "part."})
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m1", "type": "agentMessage", "text": "First part."}})
			event("item/started", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "cmd1", "type": "commandExecution", "command": "ls -la"}})
			event("item/commandExecution/outputDelta", map[string]any{"threadId": sessionID, "turnId": tid, "itemId": "cmd1", "delta": "main.go\n"})
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "cmd1", "type": "commandExecution", "command": "ls -la", "status": "completed", "aggregatedOutput": "main.go\n", "exitCode": 0}})
			event("unknown/notification", "not-an-object")
			event("item/started", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m2", "type": "agentMessage"}})
			event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": tid, "delta": "Second part."})
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m2", "type": "agentMessage", "text": "Second part."}})
			event("thread/tokenUsage/updated", map[string]any{"threadId": sessionID, "turnId": tid, "tokenUsage": map[string]any{"total": map[string]any{"totalTokens": count * 110}, "last": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedInputTokens": 20}}})
			event("turn/completed", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": tid, "status": "completed"}})
			return
		}
		if task == "partial-cmd" {
			tid := fmt.Sprint(count)
			event("item/started", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m1", "type": "agentMessage"}})
			event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": tid, "itemId": "m1", "delta": "Hello"})
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m1", "type": "agentMessage", "text": "Hello world."}})
			event("thread/tokenUsage/updated", map[string]any{"threadId": sessionID, "turnId": tid, "tokenUsage": map[string]any{"total": map[string]any{"totalTokens": count * 110}, "last": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedInputTokens": 20}}})
			event("turn/completed", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": tid, "status": "completed"}})
			return
		}
		if task == "msg-ids" {
			tid := fmt.Sprint(count)
			event("item/started", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m1", "type": "agentMessage"}})
			event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": tid, "itemId": "m1", "delta": "Alpha"})
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m1", "type": "agentMessage"}})
			// Message B arrives whole (no delta, and no started line): its text must not be dropped.
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "m2", "type": "agentMessage", "text": "Beta"}})
			event("thread/tokenUsage/updated", map[string]any{"threadId": sessionID, "turnId": tid, "tokenUsage": map[string]any{"total": map[string]any{"totalTokens": count * 110}, "last": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedInputTokens": 20}}})
			event("turn/completed", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": tid, "status": "completed"}})
			return
		}
		if task == "plan-item" {
			tid := fmt.Sprint(count)
			event("item/started", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "p1", "type": "plan"}})
			event("item/completed", map[string]any{"threadId": sessionID, "turnId": tid, "item": map[string]any{"id": "p1", "type": "plan", "text": "step one\nstep two"}})
			event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": tid, "delta": "planned"})
			event("thread/tokenUsage/updated", map[string]any{"threadId": sessionID, "turnId": tid, "tokenUsage": map[string]any{"total": map[string]any{"totalTokens": count * 110}, "last": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedInputTokens": 20}}})
			event("turn/completed", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": tid, "status": "completed"}})
			return
		}
		if task == "echo-env" {
			event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": fmt.Sprint(count), "delta": "ovr=" + os.Getenv("OVR_VAR")})
			event("thread/tokenUsage/updated", map[string]any{"threadId": sessionID, "turnId": fmt.Sprint(count), "tokenUsage": map[string]any{"total": map[string]any{"totalTokens": count * 110}, "last": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedInputTokens": 20}}})
			event("turn/completed", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": fmt.Sprint(count), "status": "completed"}})
			return
		}
		event("item/agentMessage/delta", map[string]any{"threadId": sessionID, "turnId": fmt.Sprint(count), "delta": "done"})
		event("thread/tokenUsage/updated", map[string]any{"threadId": sessionID, "turnId": fmt.Sprint(count), "tokenUsage": map[string]any{"total": map[string]any{"totalTokens": count * 110}, "last": map[string]any{"inputTokens": 100, "outputTokens": 10, "cachedInputTokens": 20}}})
		status := "completed"
		if task == "fail" {
			status = "failed"
		}
		if task == "interrupt" {
			status = "interrupted"
		}
		event("turn/completed", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": fmt.Sprint(count), "status": status, "error": map[string]any{"message": "test failure"}}})
	}
	for scan.Scan() {
		var m message
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			return
		}
		if len(m.ID) > 0 && m.Method == "" {
			var decision map[string]any
			_ = json.Unmarshal(m.Result, &decision)
			if backend == "codex" && decision["decision"] == "decline" {
				pendingTask = "fail"
			}
			finish(pending, pendingTask)
			continue
		}
		switch m.Method {
		case "initialize":
			caps := map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}}
			if os.Getenv("MM_AGY_ACP_CAPS") == "none" {
				caps = map[string]any{"loadSession": false, "sessionCapabilities": map[string]any{}}
			}
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": caps})
		case "thread/start", "thread/resume":
			if m.Method == "thread/resume" {
				if os.Getenv("MM_CODER_SESSION") == "missing" {
					write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": "thread not found"}})
					continue
				}
				var p struct {
					ThreadID string `json:"threadId"`
				}
				_ = json.Unmarshal(m.Params, &p)
				if p.ThreadID != "" {
					sessionID = p.ThreadID
				}
				count = 1
			} else if os.Getenv("MM_CODER_FRESH_ID") != "" {
				sessionID = os.Getenv("MM_CODER_FRESH_ID")
			}
			reply(m.ID, map[string]any{"thread": map[string]any{"id": sessionID}, "model": "gpt-6.1-sol"})
		case "session/new", "session/resume":
			if os.Getenv("MM_CODER_AUTH") == "missing" {
				write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
			} else if m.Method == "session/resume" && os.Getenv("MM_CODER_SESSION") == "missing" {
				write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": "session not found"}})
			} else {
				if m.Method == "session/resume" {
					var p struct {
						SessionID string `json:"sessionId"`
					}
					_ = json.Unmarshal(m.Params, &p)
					if p.SessionID != "" {
						sessionID = p.SessionID
					}
				} else if os.Getenv("MM_CODER_FRESH_ID") != "" {
					sessionID = os.Getenv("MM_CODER_FRESH_ID")
				}
				reply(m.ID, map[string]any{"sessionId": sessionID, "models": map[string]any{"currentModelId": "gemini-3.8-flash-high"}})
			}
		case "turn/start", "session/prompt":
			count++
			var p struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(m.Params, &p)
			task := ""
			if len(p.Input) > 0 {
				task = p.Input[0].Text
			}
			if len(p.Prompt) > 0 {
				task = p.Prompt[0].Text
			}
			appendPromptLog(task)
			if backend == "codex" {
				reply(m.ID, map[string]any{"turn": map[string]any{"id": fmt.Sprint(count)}})
			}
			if task == "wait" {
				continue
			}
			if task == "wait-settle" {
				activePromptID = m.ID
				activeTurnID = fmt.Sprint(count)
				continue
			}
			if task == "approve" || task == "question" || task == "plan-permission" {
				pending = m.ID
				pendingTask = task
				method := "item/commandExecution/requestApproval"
				params := map[string]any{"command": "echo test"}
				if backend == "agy" {
					method = "session/request_permission"
					if task == "plan-permission" {
						params = map[string]any{
							"toolCall": map[string]any{
								"title": "Approve implementation plan",
								"kind":  "plan",
								"content": []any{
									map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "1. Edit main.go\n2. Run tests"}},
								},
							},
							"options": []any{
								map[string]any{"optionId": "yes", "name": "Allow", "kind": "allow_once"},
								map[string]any{"optionId": "no", "name": "Deny", "kind": "reject_once"},
							},
						}
					} else {
						params = map[string]any{"toolCall": map[string]any{"title": "run echo test"}, "options": []any{map[string]any{"optionId": "yes", "name": "Allow", "kind": "allow_once"}, map[string]any{"optionId": "no", "name": "Deny", "kind": "reject_once"}}}
					}
				}
				if task == "question" {
					method = "item/tool/requestUserInput"
					if backend == "agy" {
						method = "session/question"
					}
					params = map[string]any{"questions": []any{map[string]any{"id": "q", "question": "Which folder?"}}}
				}
				write(map[string]any{"id": "server-request", "method": method, "params": params})
				continue
			}
			finish(m.ID, task)
		case "account/rateLimits/read":
			reply(m.ID, map[string]any{"rateLimits": map[string]any{"primary": map[string]any{"usedPercent": 12, "windowDurationMins": 300, "resetsAt": 1800000000}}})
		case "turn/interrupt":
			reply(m.ID, map[string]any{})
			if activeTurnID != "" {
				event("turn/completed", map[string]any{"threadId": sessionID, "turn": map[string]any{"id": activeTurnID, "status": "interrupted"}})
				activeTurnID = ""
			}
		case "session/cancel":
			if activePromptID != nil {
				id := activePromptID
				activePromptID = nil
				reply(id, map[string]any{"stopReason": "cancelled"})
			}
		}
	}
}
func testSession(t *testing.T, m *Sessions, scope, backend string) *session {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.items {
		if k.scope == scope && k.backend == backend {
			return s
		}
	}
	t.Fatalf("no session found for scope=%q backend=%q", scope, backend)
	return nil
}

func fakeRequest(t *testing.T, backend, task string) Request {
	t.Helper()
	return Request{Backend: backend, Command: os.Args[0], Env: append(os.Environ(), "MM_CODER_TEST_SERVER=1", "CODEX_HOME="+t.TempDir()), CWD: t.TempDir(), Task: task, BypassApprovals: true}
}
func TestSessionReuseUsageAndScope(t *testing.T) {
	for _, backend := range []string{"codex", "agy", "claude", "grok"} {
		t.Run(backend, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "ok")
			var reports []coderusage.Run
			var quotas int
			req.Report = func(r coderusage.Run, q *coderusage.Quota) {
				reports = append(reports, r)
				if q != nil {
					quotas++
				}
			}
			var pids []int
			req.Process = func(pid int) { pids = append(pids, pid) }
			var steps []string
			req.Progress = func(step string) { steps = append(steps, step) }
			for i := 0; i < 2; i++ {
				out, err := sessions.Run(context.Background(), "run1", req)
				if err != nil || out != "done" {
					t.Fatalf("out=%q err=%v", out, err)
				}
			}
			if len(reports) != 2 || reports[0].Models[0].InputTokens != 100 || reports[1].Models[0].InputTokens != 100 || pids[0] != pids[1] {
				t.Fatalf("reports=%+v pids=%v", reports, pids)
			}
			// agy's usage goes under the model it said it runs, so the catalog can price it.
			if backend == "agy" && reports[0].Models[0].Model != "gemini-3.8-flash-high" {
				t.Fatalf("agy model = %q", reports[0].Models[0].Model)
			}
			// A tool call's updates say its step once.
			if backend == "agy" && strings.Join(steps, "|") != "execute: ls -la|execute: ls -la" {
				t.Fatalf("agy steps = %q", steps)
			}
			if backend == "codex" && (quotas != 2 || len(reports[0].Models[0].Requests) != 1) {
				t.Fatalf("quotas=%d reports=%+v", quotas, reports)
			}
			sessions.Reset("run1")
			if len(sessions.items) != 0 {
				t.Fatal("session retained")
			}
			if _, err := sessions.Run(context.Background(), "run2", req); err != nil {
				t.Fatal(err)
			}
			if pids[2] == pids[0] {
				t.Fatal("runs share a process")
			}
		})
	}
}
func TestSessionQuestionsFailureAndCancel(t *testing.T) {
	for _, backend := range []string{"codex", "agy", "claude", "grok"} {
		t.Run(backend, func(t *testing.T) {
			for _, task := range []string{"approve", "question", "wait", "fail", "interrupt"} {
				t.Run(task, func(t *testing.T) {
					var sessions Sessions
					defer sessions.Close()
					req := fakeRequest(t, backend, task)
					ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
					defer cancel()
					_, err := sessions.Run(ctx, "run", req)
					if task == "approve" {
						if err != nil {
							t.Fatal(err)
						}
					} else if err == nil {
						t.Fatal("expected failure")
					}
					if task == "question" && !strings.Contains(err.Error(), "Which folder?") {
						t.Fatal(err)
					}
				})
			}
		})
	}
}
func TestConsolePermissionAndResume(t *testing.T) {
	for _, name := range []string{"codex", "agy", "agy-acp", "claude", "grok"} {
		t.Run(name, func(t *testing.T) {
			backend := name
			useAgyACP := false
			if name == "agy-acp" {
				backend = "agy"
				useAgyACP = true
			}
			var sessions Sessions
			defer sessions.Close()
			if name == "agy" {
				// Headless agy stream-json has no interactive permission RPC: without bypass, a denied
				// action fails cleanly; allowed turns persist and reopen via --conversation s1.
				deniedReq := fakeRequest(t, "agy", "approve")
				deniedReq.CanAsk = true
				deniedReq.BypassApprovals = false
				if _, err := sessions.Run(context.Background(), "chat-denied", deniedReq); err == nil {
					t.Fatal("expected headless denied_actions failure when BypassApprovals is false")
				}

				logPath := filepath.Join(t.TempDir(), "agy-resume.jsonl")
				req := fakeRequest(t, "agy", "ok")
				req.CanAsk = true
				req.BypassApprovals = false
				req.Env = append(slices.Clone(req.Env), "MM_AGY_LOG="+logPath)
				if _, err := sessions.Run(context.Background(), "chat", req); err != nil {
					t.Fatal(err)
				}
				s := testSession(t, &sessions, "chat", "agy")
				s.rpc.close()
				if _, err := sessions.Run(context.Background(), "chat", req); err != nil {
					t.Fatal(err)
				}
				if s.id != "s1" {
					t.Fatalf("id=%s, want s1", s.id)
				}
				starts := agyStarts(t, logPath)
				if len(starts) != 2 || flagValue(starts[1], "--conversation") != "s1" {
					t.Fatalf("agy starts = %v, want second launch with --conversation s1", starts)
				}
				return
			}

			req := fakeRequest(t, backend, "approve")
			req.agyACP = useAgyACP
			req.CanAsk = true
			req.BypassApprovals = false
			asked := 0
			req.Ask = func(context.Context, Question) (Answer, error) {
				asked++
				return Answer{Option: 0}, nil
			}
			if _, err := sessions.Run(context.Background(), "chat", req); err != nil {
				t.Fatal(err)
			}
			s := testSession(t, &sessions, "chat", backend)
			s.rpc.close()
			if _, err := sessions.Run(context.Background(), "chat", req); err != nil {
				t.Fatal(err)
			}
			if asked != 2 || (backend != "claude" && s.id != "s1") {
				t.Fatalf("asked=%d id=%s", asked, s.id)
			}
		})
	}
}
func TestAgyNotSignedIn(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()
	req := fakeRequest(t, "agy", "ok")
	req.Env = append(req.Env, "MM_CODER_AUTH=missing")
	var run coderusage.Run
	req.Report = func(r coderusage.Run, _ *coderusage.Quota) { run = r }
	_, err := sessions.Run(context.Background(), "run", req)
	if err == nil || err.Error() != agySignIn || !run.NotSignedIn {
		t.Fatalf("%v %+v", err, run)
	}
}
func TestResetCancelsBusySession(t *testing.T) {
	for _, backend := range []string{"codex", "agy", "claude", "grok"} {
		t.Run(backend, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "wait")
			started := make(chan struct{})
			req.Process = func(int) { close(started) }
			done := make(chan error, 1)
			go func() { _, err := sessions.Run(context.Background(), "run", req); done <- err }()
			<-started
			sessions.Reset("run")
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("expected cancellation")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("reset did not stop the session")
			}
		})
	}
}

func appendPromptLog(task string) {
	path := os.Getenv("MM_CODER_PROMPT_LOG")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(task + "\n")
	_ = f.Close()
}

type recordingWriteCloser struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed bool
}

func (w *recordingWriteCloser) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	return w.buf.Write(p)
}

func (w *recordingWriteCloser) Close() error {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	return nil
}

func TestSendCtxDoesNotWriteAfterCancel(t *testing.T) {
	t.Run("rpc.sendCtx", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		for i := 0; i < 10; i++ {
			w := &recordingWriteCloser{}
			r := &rpc{in: w}
			err := r.sendCtx(ctx, map[string]any{"method": "session/prompt", "task": "must-not-write"})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("iter %d: err = %v, want context.Canceled", i, err)
			}
			w.mu.Lock()
			got := w.buf.String()
			w.mu.Unlock()
			if got != "" {
				t.Fatalf("iter %d: sendCtx wrote %q to stdin after context cancel", i, got)
			}
		}
	})

	for _, backend := range []string{"codex", "claude", "agy", "grok"} {
		t.Run(backend, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			logPath := filepath.Join(t.TempDir(), "prompts.log")
			req := fakeRequest(t, backend, "ok")
			req.Env = append(slices.Clone(req.Env), "MM_CODER_PROMPT_LOG="+logPath)
			if out, err := sessions.Run(context.Background(), "cancel-send", req); err != nil || out != "done" {
				t.Fatalf("warm turn: out=%q err=%v", out, err)
			}

			cancelledCtx, cancel := context.WithCancel(context.Background())
			cancel()
			req2 := req
			req2.Task = "must-not-reach-child"
			_, err := sessions.Run(cancelledCtx, "cancel-send", req2)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled turn err = %v, want context.Canceled", err)
			}
			data, readErr := os.ReadFile(logPath)
			if readErr != nil {
				t.Fatalf("ReadFile(%s) error = %v", logPath, readErr)
			}
			if strings.Contains(string(data), "must-not-reach-child") {
				t.Fatalf("%s child received cancelled task: log=%q", backend, string(data))
			}
		})
	}
}

func TestSessionsConcurrentDifferentCWDsAndCancelCleanup(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()

	dirA := t.TempDir()
	dirB := t.TempDir()

	// Start a blocking turn in dirA; while dirA is busy, a turn in dirB for the SAME backend and
	// scope must run concurrently without ErrScopeBusy, while a second turn in dirA gets ErrScopeBusy.
	startedA := make(chan struct{})
	var onceA sync.Once
	reqA := fakeRequest(t, "codex", "wait")
	reqA.CWD = dirA
	reqA.PerCWD = true
	reqA.Process = func(int) { onceA.Do(func() { close(startedA) }) }

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	doneA := make(chan error, 1)
	go func() {
		_, err := sessions.Run(ctxA, "shared-scope", reqA)
		doneA <- err
	}()
	<-startedA

	// Same (scope, backend, dirA) -> ErrScopeBusy.
	probeSame := reqA
	probeSame.Task = "ok"
	probeSame.Process = nil
	if _, err := sessions.Run(context.Background(), "shared-scope", probeSame); !errors.Is(err, ErrScopeBusy) {
		t.Fatalf("same dir concurrent Run err = %v, want ErrScopeBusy", err)
	}

	// Same (scope, backend), DIFFERENT dirB -> succeeds concurrently!
	reqB := fakeRequest(t, "codex", "ok")
	reqB.CWD = dirB
	reqB.PerCWD = true
	var pidB int
	reqB.Process = func(pid int) { pidB = pid }
	outB, err := sessions.Run(context.Background(), "shared-scope", reqB)
	if err != nil || outB != "done" || pidB <= 0 {
		t.Fatalf("different dir concurrent Run = %q, %v (pid=%d)", outB, err, pidB)
	}

	// Cancel dirA and Reset scope: both sessions clean up with no leftover entries or hung turns.
	cancelA()
	select {
	case err := <-doneA:
		if err == nil {
			t.Fatal("expected cancellation error for dirA")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("dirA did not unwind after cancel")
	}
	sessions.Reset("shared-scope")
	sessions.mu.Lock()
	remaining := len(sessions.items)
	sessions.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("sessions remaining after Reset = %d, want 0", remaining)
	}
}
