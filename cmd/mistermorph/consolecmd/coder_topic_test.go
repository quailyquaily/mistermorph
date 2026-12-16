package consolecmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/spf13/viper"
)

func TestHelperConsoleCoderCLI(t *testing.T) {
	if os.Getenv("MM_CONSOLE_CODER_HELPER") != "1" {
		return
	}
	idx := slices.Index(os.Args, "--")
	if idx < 0 || idx+1 >= len(os.Args) {
		os.Exit(2)
	}
	backend := os.Args[idx+1]
	cliArgs := os.Args[idx+2:]
	switch backend {
	case "claude":
		runFakeConsoleClaude(cliArgs)
	case "codex":
		runFakeConsoleCodex()
	default:
		os.Exit(3)
	}
	os.Exit(0)
}

func runFakeConsoleClaude(args []string) {
	write := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}
	session := "claude-sess-init"
	resumed := false
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--session-id":
			session = args[i+1]
		case "--resume":
			session = args[i+1]
			resumed = true
		}
	}
	cwd, _ := os.Getwd()
	sendResult := func(text string) {
		write(map[string]any{
			"type":       "result",
			"subtype":    "success",
			"is_error":   false,
			"result":     text,
			"num_turns":  1,
			"session_id": session,
			"model_usage_since_last_result": map[string]any{
				"claude-sonnet-4-6": map[string]any{
					"inputTokens":  40,
					"outputTokens": 12,
					"costUSD":      0.01,
				},
			},
		})
	}
	scan := bufio.NewScanner(os.Stdin)
	pendingAsk := false
	turn := 0
	for scan.Scan() {
		var line struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Response struct {
				Response struct {
					Behavior     string `json:"behavior"`
					UpdatedInput struct {
						Answers map[string]string `json:"answers"`
					} `json:"updatedInput"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(scan.Bytes(), &line) != nil {
			continue
		}
		if line.Type == "control_response" {
			if pendingAsk {
				pendingAsk = false
				ans := line.Response.Response.UpdatedInput.Answers["Deploy target?"]
				write(map[string]any{
					"type":               "stream_event",
					"parent_tool_use_id": nil,
					"event": map[string]any{
						"type":  "content_block_delta",
						"delta": map[string]any{"type": "text_delta", "text": "target=" + ans},
					},
				})
				sendResult("target=" + ans)
			}
			continue
		}
		if line.Type != "user" {
			continue
		}
		turn++
		task := strings.TrimSpace(line.Message.Content)
		write(map[string]any{"type": "system", "subtype": "init", "session_id": session})
		switch {
		case task == "ask":
			pendingAsk = true
			write(map[string]any{
				"type":       "control_request",
				"request_id": "req-ask-1",
				"request": map[string]any{
					"subtype":   "can_use_tool",
					"tool_name": "AskUserQuestion",
					"input": map[string]any{
						"questions": []any{
							map[string]any{
								"question": "Deploy target?",
								"options": []any{
									map[string]any{"label": "staging"},
									map[string]any{"label": "prod"},
								},
							},
						},
					},
				},
			})
		case task == "stream-all":
			write(map[string]any{
				"type":               "stream_event",
				"parent_tool_use_id": nil,
				"event": map[string]any{
					"type":  "content_block_delta",
					"delta": map[string]any{"type": "thinking_delta", "thinking": "checking repo"},
				},
			})
			write(map[string]any{
				"type":               "assistant",
				"session_id":         session,
				"parent_tool_use_id": nil,
				"message": map[string]any{
					"role": "assistant",
					"content": []any{
						map[string]any{
							"type":  "tool_use",
							"id":    "toolu_1",
							"name":  "TodoWrite",
							"input": map[string]any{"todos": []any{map[string]any{"content": "Inspect files", "status": "completed"}}},
						},
						map[string]any{
							"type":  "tool_use",
							"id":    "toolu_2",
							"name":  "Bash",
							"input": map[string]any{"command": "ls", "description": "List directory"},
						},
					},
				},
			})
			write(map[string]any{
				"type":               "user",
				"session_id":         session,
				"parent_tool_use_id": nil,
				"message": map[string]any{
					"role": "user",
					"content": []any{
						map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": "ok"},
						map[string]any{"type": "tool_result", "tool_use_id": "toolu_2", "content": "README.md"},
					},
				},
			})
			reply := fmt.Sprintf("cwd=%s resumed=%v turn=%d", cwd, resumed, turn)
			write(map[string]any{
				"type":               "stream_event",
				"parent_tool_use_id": nil,
				"event": map[string]any{
					"type":  "content_block_delta",
					"delta": map[string]any{"type": "text_delta", "text": reply},
				},
			})
			sendResult(reply)
		default:
			reply := fmt.Sprintf("claude:%s cwd=%s resumed=%v turn=%d", task, cwd, resumed, turn)
			write(map[string]any{
				"type":               "stream_event",
				"parent_tool_use_id": nil,
				"event": map[string]any{
					"type":  "content_block_delta",
					"delta": map[string]any{"type": "text_delta", "text": reply},
				},
			})
			sendResult(reply)
		}
	}
}

func runFakeConsoleCodex() {
	write := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}
	reply := func(id json.RawMessage, v any) { write(map[string]any{"id": id, "result": v}) }
	event := func(method string, p any) { write(map[string]any{"method": method, "params": p}) }
	cwd, _ := os.Getwd()
	scan := bufio.NewScanner(os.Stdin)
	turn := 0
	threadID := "codex-thr-console-1"
	for scan.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			continue
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{})
		case "thread/start", "thread/resume":
			reply(m.ID, map[string]any{"thread": map[string]any{"id": threadID}, "model": "gpt-5.2-codex"})
		case "account/rateLimits/read":
			reply(m.ID, map[string]any{})
		case "turn/start":
			turn++
			var p struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			}
			_ = json.Unmarshal(m.Params, &p)
			prompt := ""
			if len(p.Input) > 0 {
				prompt = strings.TrimSpace(p.Input[0].Text)
			}
			tid := fmt.Sprint(turn)
			reply(m.ID, map[string]any{"turn": map[string]any{"id": tid}})
			text := fmt.Sprintf("codex:%s cwd=%s turn=%d", prompt, cwd, turn)
			event("item/agentMessage/delta", map[string]any{"threadId": threadID, "turnId": tid, "delta": text})
			event("turn/completed", map[string]any{"threadId": threadID, "turn": map[string]any{"id": tid, "status": "completed"}})
		}
	}
}

func installFakeConsoleCoderCommand(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}
	binDir := t.TempDir()
	for _, backend := range []string{"claude", "codex"} {
		wrapper := filepath.Join(binDir, backend)
		script := fmt.Sprintf("#!/bin/sh\nMM_CONSOLE_CODER_HELPER=1 exec %q -test.run=^TestHelperConsoleCoderCLI$ -- %s \"$@\"\n", exe, backend)
		if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
			t.Fatalf("write wrapper %s: %v", backend, err)
		}
	}
	prev := resolveConsoleCoderCommand
	resolveConsoleCoderCommand = func(_ *viper.Viper, backend string) (string, []string, error) {
		path := filepath.Join(binDir, backend)
		if _, err := os.Stat(path); err != nil {
			return "", nil, fmt.Errorf("coder %s not installed", backend)
		}
		return path, os.Environ(), nil
	}
	t.Cleanup(func() {
		resolveConsoleCoderCommand = prev
	})
}

func waitConsoleTaskTerminal(t *testing.T, client sharedTopicsHTTPClient, taskID string) daemonruntime.TaskInfo {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var task daemonruntime.TaskInfo
		client.ok("GET", "/tasks/"+taskID, nil, &task)
		switch task.Status {
		case daemonruntime.TaskDone, daemonruntime.TaskFailed, daemonruntime.TaskCanceled:
			return task
		}
		time.Sleep(15 * time.Millisecond)
	}
	var last daemonruntime.TaskInfo
	client.ok("GET", "/tasks/"+taskID, nil, &last)
	t.Fatalf("task %s did not finish: %+v", taskID, last)
	return last
}

func evalSymlinksOrClean(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func TestDirectCoderTopicLifecycleStreamingQuestionsAndZeroOuterLLM(t *testing.T) {
	installFakeConsoleCoderCommand(t)

	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	globalWS := t.TempDir()
	explicitWS := t.TempDir()

	h := startSoloHarness(t, stateDir, cacheDir, globalWS, nil)

	// 1. Create a direct-coder topic with explicit workspace; verify zero outer LLM calls,
	// live streaming (thinking + tool call + plan + output), and fixed workspace protection.
	var created daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:         "stream-all",
		Coder:        "claude",
		WorkspaceDir: explicitWS,
		Trigger:      &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &created)
	if created.TopicID == "" {
		t.Fatalf("expected new topic_id, got %+v", created)
	}

	done1 := waitConsoleTaskTerminal(t, h.client, created.ID)
	if done1.Status != daemonruntime.TaskDone {
		t.Fatalf("turn 1 status = %s, error = %q", done1.Status, done1.Error)
	}
	out1 := chathistory.TaskResultOutput(done1.Result)
	if !strings.Contains(out1, "cwd="+evalSymlinksOrClean(explicitWS)) || !strings.Contains(out1, "turn=1") {
		t.Fatalf("turn 1 output = %q, want cwd=%s turn=1", out1, explicitWS)
	}
	resultMap, _ := done1.Result.(map[string]any)
	if gotReasoning := fmt.Sprint(resultMap["reasoning"]); !strings.Contains(gotReasoning, "checking repo") {
		t.Fatalf("turn 1 reasoning = %q, want 'checking repo'", gotReasoning)
	}
	if resultMap["plan"] == nil {
		t.Fatalf("turn 1 plan missing from result: %+v", resultMap)
	}
	if resultMap["activity"] == nil {
		t.Fatalf("turn 1 activity missing from result: %+v", resultMap)
	}

	var topicInfo daemonruntime.TopicInfo
	h.client.ok("GET", "/topics/"+created.TopicID, nil, &topicInfo)
	if topicInfo.Coder == nil || topicInfo.Coder.Backend != "claude" || topicInfo.Coder.SessionID == "" {
		t.Fatalf("topic.Coder = %+v, want claude with persisted session_id", topicInfo.Coder)
	}
	persistedSessionID := topicInfo.Coder.SessionID

	// Workspace endpoint reports source="coder" and refuses mid-session workspace change/detach.
	var wsRes daemonruntime.WorkspaceResolution
	h.client.ok("GET", "/workspace?topic_id="+created.TopicID, nil, &wsRes)
	if wsRes.Source != consoleWorkspaceSourceCoder || wsRes.WorkspaceDir != evalSymlinksOrClean(explicitWS) {
		t.Fatalf("GET /workspace = %+v, want source=coder dir=%s", wsRes, explicitWS)
	}
	if status := h.client.request("PUT", "/workspace?topic_id="+created.TopicID, map[string]any{"workspace_dir": globalWS}, nil); status != http.StatusBadRequest {
		t.Fatalf("PUT /workspace on coder topic = %d, want 400", status)
	}
	if status := h.client.request("DELETE", "/workspace?topic_id="+created.TopicID, nil, nil); status != http.StatusBadRequest {
		t.Fatalf("DELETE /workspace on coder topic = %d, want 400", status)
	}

	// 2. Interactive question card round-trip in the warm session.
	var askSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: created.TopicID,
		Task:    "ask",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &askSubmit)

	var questionID string
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		var live struct {
			AwaitingAnswer bool `json:"awaiting_answer"`
			Result         struct {
				Questions []consoleQuestion `json:"questions"`
			} `json:"result"`
		}
		h.client.ok("GET", "/tasks/"+askSubmit.ID, nil, &live)
		if live.AwaitingAnswer && len(live.Result.Questions) > 0 && live.Result.Questions[0].Status == consoleQuestionOpen {
			questionID = live.Result.Questions[0].ID
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if questionID == "" {
		t.Fatalf("did not observe open question on task %s", askSubmit.ID)
	}
	var ansResp daemonruntime.AnswerQuestionResponse
	h.client.ok("POST", fmt.Sprintf("/tasks/%s/answer", askSubmit.ID), map[string]any{
		"question_id": questionID,
		"option":      1,
	}, &ansResp)
	if !ansResp.Answered {
		t.Fatalf("AnswerQuestionResponse = %+v, want answered=true", ansResp)
	}
	doneAsk := waitConsoleTaskTerminal(t, h.client, askSubmit.ID)
	if got := chathistory.TaskResultOutput(doneAsk.Result); got != "target=prod" {
		t.Fatalf("ask output = %q, want 'target=prod'", got)
	}

	// 3. Restart runtime on same stateDir: session_id resumes cleanly via --resume.
	h.rt.Close()
	h2 := startSoloHarness(t, stateDir, cacheDir, globalWS, nil)

	var resumedSubmit daemonruntime.SubmitTaskResponse
	h2.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: created.TopicID,
		Task:    "after-restart",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &resumedSubmit)
	doneResumed := waitConsoleTaskTerminal(t, h2.client, resumedSubmit.ID)
	outResumed := chathistory.TaskResultOutput(doneResumed.Result)
	if !strings.Contains(outResumed, "resumed=true") {
		t.Fatalf("resumed turn output = %q, want resumed=true", outResumed)
	}
	h2.client.ok("GET", "/topics/"+created.TopicID, nil, &topicInfo)
	if topicInfo.Coder == nil || topicInfo.Coder.SessionID != persistedSessionID {
		t.Fatalf("session_id after restart = %+v, want %q", topicInfo.Coder, persistedSessionID)
	}

	// 4. PUT /topics/{id}/coder toggles bypass_approvals and resets session; /clear also resets.
	bypass := true
	topicInfo = daemonruntime.TopicInfo{}
	h2.client.ok("PUT", "/topics/"+created.TopicID+"/coder", daemonruntime.UpdateTopicCoderRequest{
		BypassApprovals: &bypass,
		ResetSession:    true,
	}, &topicInfo)
	if topicInfo.Coder == nil || !topicInfo.Coder.BypassApprovals || topicInfo.Coder.SessionID != "" {
		t.Fatalf("after PUT /topics/{id}/coder: %+v", topicInfo.Coder)
	}

	var clearSubmit daemonruntime.SubmitTaskResponse
	h2.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: created.TopicID,
		Task:    "/clear",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &clearSubmit)
	doneClear := waitConsoleTaskTerminal(t, h2.client, clearSubmit.ID)
	if got := chathistory.TaskResultOutput(doneClear.Result); got != "Session reset." {
		t.Fatalf("/clear output = %q, want 'Session reset.'", got)
	}

	// Verify ZERO outer LLM calls occurred across the entire direct-coder lifecycle!
	if calls := h.provider.snapshot(); len(calls) != 0 {
		t.Fatalf("outer LLM calls on runtime 1 = %d, want 0", len(calls))
	}
	if calls := h2.provider.snapshot(); len(calls) != 0 {
		t.Fatalf("outer LLM calls on runtime 2 = %d, want 0", len(calls))
	}
}

func TestDirectCoderWorkspaceFallbackAndSoloIntegration(t *testing.T) {
	installFakeConsoleCoderCommand(t)

	// Case A: global workspace_dir is empty -> falls back to file_state_dir.
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	h := startSoloHarness(t, stateDir, cacheDir, "", func(v *viper.Viper) {
		v.Set("workspace_dir", "")
	})

	var fallbackSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:    "hello-state-fallback",
		Coder:   "codex",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &fallbackSubmit)
	doneFallback := waitConsoleTaskTerminal(t, h.client, fallbackSubmit.ID)
	if out := chathistory.TaskResultOutput(doneFallback.Result); !strings.Contains(out, "cwd="+evalSymlinksOrClean(stateDir)) {
		t.Fatalf("fallback output = %q, want cwd=%s", out, stateDir)
	}

	// Case B: Solo itself ("_solo") rejects direct coder, while Solo work threads (manual started_from="_solo"
	// and programmatic startSoloThread with Coder) succeed and post completion summaries to Solo!
	if status := h.client.request("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: daemonruntime.ConsoleSoloTopicID,
		Task:    "hi",
		Coder:   "claude",
	}, nil); status != http.StatusBadRequest {
		t.Fatalf("POST /tasks with topic_id=_solo & coder=claude status = %d, want 400", status)
	}

	var manualSoloThread daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:        "fix-ui-bug",
		Coder:       "claude",
		StartedFrom: daemonruntime.ConsoleSoloTopicID,
		Trigger:     &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &manualSoloThread)
	doneManualThread := waitConsoleTaskTerminal(t, h.client, manualSoloThread.ID)
	if doneManualThread.Status != daemonruntime.TaskDone {
		t.Fatalf("manual Solo coder thread failed: %+v", doneManualThread)
	}
	recManual := h.waitRecord(t, daemonruntime.SoloThreadCardID(manualSoloThread.ID), daemonruntime.SoloThreadDone)
	if recManual.TopicID != manualSoloThread.TopicID {
		t.Fatalf("SoloThread card topic = %q, want %q", recManual.TopicID, manualSoloThread.TopicID)
	}

	started, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		Title: "Codex refactor",
		Task:  "refactor-pkg",
		Coder: "codex",
	})
	if err != nil {
		t.Fatalf("startSoloThread(Coder=codex) error = %v", err)
	}
	doneToolThread := waitConsoleTaskTerminal(t, h.client, started.TaskID)
	if doneToolThread.Status != daemonruntime.TaskDone {
		t.Fatalf("tool Solo coder thread failed: %+v", doneToolThread)
	}
	recTool := h.waitRecord(t, daemonruntime.SoloThreadCardID(started.TaskID), daemonruntime.SoloThreadDone)
	if !strings.Contains(recTool.Summary, "codex:refactor-pkg") {
		t.Fatalf("SoloThread summary = %q, want codex:refactor-pkg", recTool.Summary)
	}
	if calls := h.provider.snapshot(); len(calls) != 0 {
		t.Fatalf("outer LLM calls = %d, want 0", len(calls))
	}
}
