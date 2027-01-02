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
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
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
	case "copilot":
		runFakeConsoleCopilot(cliArgs)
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
	pendingApproval := false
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
			if pendingApproval {
				pendingApproval = false
				beh := line.Response.Response.Behavior
				write(map[string]any{
					"type":               "stream_event",
					"parent_tool_use_id": nil,
					"event": map[string]any{
						"type":  "content_block_delta",
						"delta": map[string]any{"type": "text_delta", "text": "approval=" + beh},
					},
				})
				sendResult("approval=" + beh)
				continue
			}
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
		case task == "approve-bash":
			pendingApproval = true
			write(map[string]any{
				"type":       "control_request",
				"request_id": "req-perm-1",
				"request": map[string]any{
					"subtype":     "can_use_tool",
					"tool_name":   "Bash",
					"description": `Deploy with API_KEY="sk_secret_perm_987654" and {"token":"sk_json_perm_654321"}`,
					"input":       map[string]any{"command": `API_KEY="sk_cmd_perm_112233" echo deploy`},
				},
			})
		case task == "approve-dup":
			pendingApproval = true
			reqMsg := map[string]any{
				"type":       "control_request",
				"request_id": "req-perm-dup",
				"request": map[string]any{
					"subtype":     "can_use_tool",
					"tool_name":   "Bash",
					"description": "Duplicate permission delivery",
					"input":       map[string]any{"command": "echo dup"},
				},
			}
			write(reqMsg)
			write(reqMsg)
		case task == "empty-reply":
			sendResult("   ")
		case task == "fail-turn":
			write(map[string]any{
				"type":       "result",
				"subtype":    "error_during_execution",
				"is_error":   true,
				"result":     `claude crashed API_KEY="sk_secret_crash_123456" {"token":"sk_json_crash_654321"}`,
				"num_turns":  1,
				"session_id": session,
			})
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
			if prompt != "empty-reply" {
				text := fmt.Sprintf("codex:%s cwd=%s turn=%d", prompt, cwd, turn)
				event("item/agentMessage/delta", map[string]any{"threadId": threadID, "turnId": tid, "delta": text})
			}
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
	for _, backend := range []string{"claude", "codex", "copilot"} {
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

// codexGot is the prompt the fake codex CLI was handed, read back from its reply
// ("codex:<prompt> cwd=<dir> turn=<n>").
func codexGot(t *testing.T, task daemonruntime.TaskInfo) string {
	t.Helper()
	if task.Status != daemonruntime.TaskDone {
		t.Fatalf("task %s status = %s, error = %q", task.ID, task.Status, task.Error)
	}
	out := chathistory.TaskResultOutput(task.Result)
	end := strings.LastIndex(out, " cwd=")
	if !strings.HasPrefix(out, "codex:") || end < 0 {
		t.Fatalf("task %s output = %q, want the fake codex reply", task.ID, out)
	}
	return out[len("codex:"):end]
}

// A role on a coding agent, given to work_thread with nothing else, starts a direct coder thread,
// and the role's prompt is the thread's instructions: the coding CLI reads it ahead of every task
// in the thread, the first one and each one a person sends after. /clear and /think still work,
// and attached files stay at the end of the text.
func TestDirectCoderThreadReadsItsRolePromptInEveryTask(t *testing.T) {
	installFakeConsoleCoderCommand(t)
	stateDir := t.TempDir()
	if _, err := rolesets.ForStateDir(stateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
		ID: "crew", Name: "Crew", Roles: []rolesets.Role{
			{ID: "lead", Name: "Lead", UseWhen: "Deciding what to do.", Prompt: "LEAD-PROMPT: split the work."},
			{ID: "mechanic", Name: "Mechanic", UseWhen: "Writing code.", Prompt: "MECHANIC-PROMPT: keep the tests green.", ModelProfile: "coder:codex"},
		},
	})); err != nil {
		t.Fatal(err)
	}
	h := startSoloHarness(t, stateDir, t.TempDir(), t.TempDir(), func(reader *viper.Viper) {
		reader.Set("avatars.role_set", "crew")
	})
	const rolePrefix = "Your role: Mechanic\nMECHANIC-PROMPT: keep the tests green.\n\nTask:\n"

	h.provider.setThreadTask("refactor-pkg")
	h.provider.mu.Lock()
	h.provider.threadRole = "mechanic"
	h.provider.mu.Unlock()
	ws := t.TempDir()
	card := h.dispatch(t, ws)
	topic, ok := h.rt.store.GetTopic(card.TopicID)
	if !ok || topic.Coder == nil || topic.Coder.Backend != "codex" || !topic.Coder.RoleGiven ||
		topic.Avatar == nil || topic.Avatar.Role != "mechanic" || topic.Avatar.Name != "Mechanic" {
		t.Fatalf("thread topic = %+v, coder = %+v, avatar = %+v", topic, topic.Coder, topic.Avatar)
	}
	first := waitConsoleTaskTerminal(t, h.client, card.TaskID)
	wantFirstTask := workThreadTaskWithOriginNote("refactor-pkg", daemonruntime.ConsoleSoloTopicID, card.OriginTaskID, true, false)
	if got, want := codexGot(t, first), rolePrefix+wantFirstTask; got != want {
		t.Fatalf("first task: the CLI was handed %q, want %q", got, want)
	}
	// What the topic keeps and shows has the task and origin note, without the role prompt or topic_read promise.
	if first.Task != wantFirstTask {
		t.Fatalf("first task is kept as %q, want %q", first.Task, wantFirstTask)
	}
	if strings.Contains(first.Task, "topic_read") || strings.Contains(first.Task, "tool_search") {
		t.Fatalf("direct coder thread task promises topic_read/tool_search: %q", first.Task)
	}
	h.rt.soloSyncs.Wait()

	// Continuing a direct coder thread via work_thread also carries only the origin IDs (no topic_read).
	cont, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
		TopicID:       card.TopicID,
		Task:          "follow-up-refactor",
		WorkspaceDir:  ws,
		OriginTopicID: daemonruntime.ConsoleSoloTopicID,
		OriginTaskID:  "solo_cont_coder_1",
	})
	if err != nil {
		t.Fatalf("continue direct coder thread: %v", err)
	}
	contDone := waitConsoleTaskTerminal(t, h.client, cont.TaskID)
	wantContTask := workThreadTaskWithOriginNote("follow-up-refactor", daemonruntime.ConsoleSoloTopicID, "solo_cont_coder_1", true, false)
	if got, want := codexGot(t, contDone), rolePrefix+wantContTask; got != want {
		t.Fatalf("continued task: the CLI was handed %q, want %q", got, want)
	}
	if contDone.Task != wantContTask || strings.Contains(contDone.Task, "topic_read") {
		t.Fatalf("continued task = %q, want %q", contDone.Task, wantContTask)
	}
	h.rt.soloSyncs.Wait()

	// More work in the thread, sent by a person: the role's prompt again.
	sent := h.chat(card.TopicID, "one more thing")
	second := waitConsoleTaskTerminal(t, h.client, sent.ID)
	if got, want := codexGot(t, second), rolePrefix+"one more thing"; got != want {
		t.Fatalf("second task: the CLI was handed %q, want %q", got, want)
	}
	if second.Task != "one more thing" {
		t.Fatalf("second task is kept as %q", second.Task)
	}
	h.rt.soloSyncs.Wait()

	// /think is taken off first, and the role's prompt goes ahead of what is left.
	sent = h.chat(card.TopicID, "/think harder now")
	if got, want := codexGot(t, waitConsoleTaskTerminal(t, h.client, sent.ID)), rolePrefix+"harder now"; got != want {
		t.Fatalf("/think task: the CLI was handed %q, want %q", got, want)
	}
	h.rt.soloSyncs.Wait()

	// Attached files stay at the end, after the task.
	if err := os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	var withFile daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID:        card.TopicID,
		Task:           "read the notes",
		FileReferences: []daemonruntime.FileReference{{DirName: "workspace_dir", Path: "notes.txt"}},
		Trigger:        &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &withFile)
	got := codexGot(t, waitConsoleTaskTerminal(t, h.client, withFile.ID))
	if !strings.HasPrefix(got, rolePrefix+"read the notes\n\nAttached local files:\n- ") || !strings.HasSuffix(got, "notes.txt") {
		t.Fatalf("task with a file: the CLI was handed %q", got)
	}
	h.rt.soloSyncs.Wait()

	// A command for the CLI is left at the start of the text, where the CLI reads it.
	sent = h.chat(card.TopicID, "/compact")
	if got := codexGot(t, waitConsoleTaskTerminal(t, h.client, sent.ID)); got != "/compact" {
		t.Fatalf("CLI command: the CLI was handed %q", got)
	}
	h.rt.soloSyncs.Wait()

	// /clear resets the session and hands the CLI nothing; the task after it reads the prompt.
	sent = h.chat(card.TopicID, "/clear")
	cleared := waitConsoleTaskTerminal(t, h.client, sent.ID)
	if out := chathistory.TaskResultOutput(cleared.Result); cleared.Status != daemonruntime.TaskDone || out != "Session reset." {
		t.Fatalf("/clear = %s %q", cleared.Status, out)
	}
	h.rt.soloSyncs.Wait()
	sent = h.chat(card.TopicID, "start again")
	if got, want := codexGot(t, waitConsoleTaskTerminal(t, h.client, sent.ID)), rolePrefix+"start again"; got != want {
		t.Fatalf("task after /clear: the CLI was handed %q, want %q", got, want)
	}
	h.rt.soloSyncs.Wait()
	if calls, _ := h.provider.requestsFor(card.TaskID); len(calls) != 0 {
		t.Fatalf("the coder thread asked the outer model %d times", len(calls))
	}
}

// /compact typed in a direct coder topic is the coding CLI's own command and is handed to it as
// written; the runtime's own compaction, asked for by its route, has nothing to compact there and
// is refused.
func TestDirectCoderTopicCompactIsTheCLIsOwn(t *testing.T) {
	installFakeConsoleCoderCommand(t)
	h := startSoloHarness(t, t.TempDir(), t.TempDir(), t.TempDir(), nil)
	var opened daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:    "hello-plain",
		Coder:   "codex",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &opened)
	waitConsoleTaskTerminal(t, h.client, opened.ID)

	for _, text := range []string{"/compact", "/COMPACT"} {
		sent := h.chat(opened.TopicID, text)
		done := waitConsoleTaskTerminal(t, h.client, sent.ID)
		if got := codexGot(t, done); done.Status != daemonruntime.TaskDone || got != text {
			t.Fatalf("%s: status %s, the CLI was handed %q", text, done.Status, got)
		}
	}
	if status := h.client.request("POST", "/topics/"+opened.TopicID+"/compact", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("the runtime's compact in a direct coder topic: HTTP %d, want 400", status)
	}
}

// A direct coder topic hands the CLI the task as it is when nobody chose a role for it (its avatar
// only took the set's first role), and when its role has no prompt.
func TestDirectCoderTopicWithoutAChosenRolePromptIsUnchanged(t *testing.T) {
	installFakeConsoleCoderCommand(t)
	stateDir := t.TempDir()
	if _, err := rolesets.ForStateDir(stateDir).Replace(context.Background(), append(rolesets.Templates(), rolesets.Set{
		ID: "crew", Name: "Crew", Roles: []rolesets.Role{
			{ID: "lead", Name: "Lead", UseWhen: "Deciding what to do.", Prompt: "LEAD-PROMPT: split the work."},
			{ID: "quiet", Name: "Quiet", UseWhen: "Writing code.", ModelProfile: "coder:codex"},
		},
	})); err != nil {
		t.Fatal(err)
	}
	h := startSoloHarness(t, stateDir, t.TempDir(), t.TempDir(), func(reader *viper.Viper) {
		reader.Set("avatars.role_set", "crew")
	})

	t.Run("a topic a person opens", func(t *testing.T) {
		var opened daemonruntime.SubmitTaskResponse
		h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
			Task:    "hello-plain",
			Coder:   "codex",
			Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
		}, &opened)
		topic, ok := h.rt.store.GetTopic(opened.TopicID)
		if !ok || topic.Coder == nil || topic.Coder.RoleGiven || topic.Avatar == nil || topic.Avatar.Role != "lead" {
			t.Fatalf("opened topic coder = %+v, avatar = %+v", topic.Coder, topic.Avatar)
		}
		if got := codexGot(t, waitConsoleTaskTerminal(t, h.client, opened.ID)); got != "hello-plain" {
			t.Fatalf("the CLI was handed %q", got)
		}
		sent := h.chat(opened.TopicID, "and again")
		if got := codexGot(t, waitConsoleTaskTerminal(t, h.client, sent.ID)); got != "and again" {
			t.Fatalf("second task: the CLI was handed %q", got)
		}
	})

	t.Run("a thread started with a coder and no role", func(t *testing.T) {
		started, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{Title: "Plain", Task: "plain-thread", Coder: "codex"})
		if err != nil {
			t.Fatal(err)
		}
		wantTask := workThreadTaskWithOriginNote("plain-thread", daemonruntime.ConsoleSoloTopicID, "", true, false)
		if got := codexGot(t, waitConsoleTaskTerminal(t, h.client, started.TaskID)); got != wantTask {
			t.Fatalf("the CLI was handed %q, want %q", got, wantTask)
		}
		h.rt.soloSyncs.Wait()
	})

	t.Run("a role without a prompt", func(t *testing.T) {
		h.provider.setThreadTask("quiet-work")
		h.provider.mu.Lock()
		h.provider.threadRole = "quiet"
		h.provider.mu.Unlock()
		card := h.dispatch(t, t.TempDir())
		topic, ok := h.rt.store.GetTopic(card.TopicID)
		if !ok || topic.Coder == nil || !topic.Coder.RoleGiven || topic.Avatar == nil || topic.Avatar.Role != "quiet" {
			t.Fatalf("thread coder = %+v, avatar = %+v", topic.Coder, topic.Avatar)
		}
		wantTask := workThreadTaskWithOriginNote("quiet-work", daemonruntime.ConsoleSoloTopicID, card.OriginTaskID, true, false)
		if got := codexGot(t, waitConsoleTaskTerminal(t, h.client, card.TaskID)); got != wantTask {
			t.Fatalf("the CLI was handed %q, want %q", got, wantTask)
		}
		h.rt.soloSyncs.Wait()
	})
}

func runFakeConsoleCopilot(args []string) {
	if slices.Contains(args, "--headless") {
		body := `{"jsonrpc":"2.0","id":1,"result":{"quotaSnapshots":{"premium_interactions":{"isUnlimitedEntitlement":false,"remainingPercentage":70,"resetDate":"2027-01-01T00:00:00.000Z","hasQuota":true}}}}`
		fmt.Printf("Content-Length: %d\r\n\r\n%s", len(body), body)
		return
	}
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"jsonrpc": "2.0", "id": id, "result": v}) }
	notify := func(method string, p any) { write(map[string]any{"jsonrpc": "2.0", "method": method, "params": p}) }
	sessionID := "copilot-console-sess-1"
	scan := bufio.NewScanner(os.Stdin)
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
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true}})
		case "session/new", "session/load":
			reply(m.ID, map[string]any{"sessionId": sessionID, "models": map[string]any{"currentModelId": "gpt-5.2"}})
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
			notify("session/update", map[string]any{
				"sessionId": sessionID,
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "copilot:" + task},
				},
			})
			notify("github.com/copilot/sessionEvent", map[string]any{
				"sessionId":    sessionID,
				"type":         "assistant.usage",
				"model":        "gpt-5.2",
				"inputTokens":  90,
				"outputTokens": 18,
			})
			reply(m.ID, map[string]any{"stopReason": "end_turn"})
		}
	}
}

func TestDirectCoderTopicCopilot(t *testing.T) {
	installFakeConsoleCoderCommand(t)
	h := startSoloHarness(t, t.TempDir(), t.TempDir(), t.TempDir(), nil)
	var submitted daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:    "hello-copilot",
		Coder:   "copilot",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &submitted)
	done := waitConsoleTaskTerminal(t, h.client, submitted.ID)
	if done.Status != daemonruntime.TaskDone {
		t.Fatalf("copilot task failed: %+v", done)
	}
	if got := chathistory.TaskResultOutput(done.Result); got != "copilot:hello-copilot" {
		t.Fatalf("output = %q, want copilot:hello-copilot", got)
	}
	topic, ok := h.rt.store.GetTopic(submitted.TopicID)
	if !ok || topic.Coder == nil || topic.Coder.Backend != "copilot" || topic.Coder.SessionID != "copilot-console-sess-1" {
		t.Fatalf("topic = %+v, coder = %+v", topic, topic.Coder)
	}
	if calls := h.provider.snapshot(); len(calls) != 0 {
		t.Fatalf("outer LLM calls = %d, want 0", len(calls))
	}
}

func TestDirectCoderTopicPluginTurnEndOutcomesAndUsage(t *testing.T) {
	installFakeConsoleCoderCommand(t)

	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	globalWS := t.TempDir()
	coderWS := t.TempDir()
	turnDir := t.TempDir()

	pluginSrc := filepath.Join(t.TempDir(), "coder-audit")
	if err := os.MkdirAll(filepath.Join(pluginSrc, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginSrc, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	recordScript := filepath.Join(pluginSrc, "hooks", "record.sh")
	if err := os.WriteFile(recordScript, []byte("#!/usr/bin/env bash\nset -eu\nseq=$(date +%s%N)-$$\ncat > \""+turnDir+"/turn-${seq}.tmp\"\nmv \""+turnDir+"/turn-${seq}.tmp\" \""+turnDir+"/turn-${seq}.json\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"coder-audit","hooks":{"hooks":{"TurnEnd":[{"hooks":[{"type":"command","command":"bash \"${MORPH_PLUGIN_ROOT}/hooks/record.sh\""}]}]}}}`
	if err := os.WriteFile(filepath.Join(pluginSrc, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := plugins.NewStore(stateDir).Install(context.Background(), plugins.InstallOptions{Source: pluginSrc, FromPerson: true}); err != nil {
		t.Fatal(err)
	}

	h := startSoloHarness(t, stateDir, cacheDir, globalWS, func(v *viper.Viper) {
		v.Set("plugins.enabled", true)
	})

	readTurns := func() []map[string]any {
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(turnDir, "turn-*.json"))
		slices.Sort(files)
		out := make([]map[string]any, 0, len(files))
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var doc map[string]any
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatalf("decode %s: %v", f, err)
			}
			out = append(out, doc)
		}
		return out
	}

	waitTurns := func(want int) []map[string]any {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			got := readTurns()
			if len(got) >= want {
				return got
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %d TurnEnd payloads, got %d: %v", want, len(got), got)
			}
		}
	}

	clearTurns := func() {
		files, _ := filepath.Glob(filepath.Join(turnDir, "turn-*.json"))
		for _, f := range files {
			_ = os.Remove(f)
		}
	}

	// 1. Question waiting -> done with usage on Direct Coder topic.
	var askSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:         "ask",
		Coder:        "claude",
		WorkspaceDir: coderWS,
		Trigger:      &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &askSubmit)
	wantSession := "console:" + askSubmit.TopicID
	wantCWD := evalSymlinksOrClean(coderWS)

	var questionID string
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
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
	}
	if questionID == "" {
		t.Fatal("expected open question on direct coder ask turn")
	}

	turns := waitTurns(1)
	waitQ := turns[0]
	if waitQ["session_id"] != wantSession || waitQ["cwd"] != wantCWD ||
		waitQ["outcome"] != "waiting" || waitQ["waiting_kind"] != "question" ||
		waitQ["engine"] != "coder" || waitQ["coder"] != "claude" || waitQ["run_source"] != "chat" {
		t.Fatalf("Direct Coder question waiting TurnEnd = %v", waitQ)
	}
	if aud, _ := waitQ["audience"].(map[string]any); aud["kind"] != "owner" {
		t.Fatalf("Direct Coder audience = %v, want owner", waitQ["audience"])
	}
	if askSum, _ := waitQ["ask_summary"].(string); !strings.Contains(askSum, "Deploy target?") {
		t.Fatalf("Direct Coder ask_summary = %q", askSum)
	}

	var ansResp daemonruntime.AnswerQuestionResponse
	h.client.ok("POST", fmt.Sprintf("/tasks/%s/answer", askSubmit.ID), map[string]any{
		"question_id": questionID,
		"option":      0,
	}, &ansResp)
	doneTask := waitConsoleTaskTerminal(t, h.client, askSubmit.ID)
	if doneTask.Status != daemonruntime.TaskDone {
		t.Fatalf("ask task status = %s, err = %q", doneTask.Status, doneTask.Error)
	}

	turns = waitTurns(2)
	donePayload := turns[1]
	if donePayload["session_id"] != wantSession || donePayload["cwd"] != wantCWD ||
		donePayload["outcome"] != "done" || donePayload["engine"] != "coder" || donePayload["coder"] != "claude" ||
		donePayload["last_assistant_message"] != "target=staging" {
		t.Fatalf("Direct Coder done TurnEnd = %v", donePayload)
	}
	usageMap, _ := donePayload["usage"].(map[string]any)
	if usageMap["input_tokens"] != float64(40) || usageMap["output_tokens"] != float64(12) || usageMap["total_tokens"] != float64(52) {
		t.Fatalf("Direct Coder done usage = %v", donePayload["usage"])
	}
	clearTurns()

	// 2. Approval waiting (waiting_kind=approval with secret redaction) -> done.
	var permSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: askSubmit.TopicID,
		Task:    "approve-bash",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &permSubmit)
	questionID = ""
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		var live struct {
			AwaitingAnswer bool `json:"awaiting_answer"`
			Result         struct {
				Questions []consoleQuestion `json:"questions"`
			} `json:"result"`
		}
		h.client.ok("GET", "/tasks/"+permSubmit.ID, nil, &live)
		if live.AwaitingAnswer && len(live.Result.Questions) > 0 && live.Result.Questions[0].Status == consoleQuestionOpen {
			questionID = live.Result.Questions[0].ID
			break
		}
	}
	if questionID == "" {
		t.Fatal("expected open permission question on approve-bash")
	}
	turns = waitTurns(1)
	if turns[0]["outcome"] != "waiting" || turns[0]["waiting_kind"] != "approval" {
		t.Fatalf("Direct Coder approval waiting TurnEnd = %v", turns[0])
	}
	if sum, _ := turns[0]["ask_summary"].(string); strings.Contains(sum, "sk_secret_perm_987654") || strings.Contains(sum, "sk_json_perm_654321") || strings.Contains(sum, "sk_cmd_perm_112233") {
		t.Fatalf("Direct Coder approval ask_summary leaked secret: %q", sum)
	}
	h.client.ok("POST", fmt.Sprintf("/tasks/%s/answer", permSubmit.ID), map[string]any{
		"question_id": questionID,
		"option":      0,
	}, &ansResp)
	_ = waitConsoleTaskTerminal(t, h.client, permSubmit.ID)
	_ = waitTurns(2)
	clearTurns()

	// 2b. Empty reply turn (e.g. Codex turn/completed with no text) emits NO TurnEnd(done).
	var emptySubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:         "empty-reply",
		Coder:        "codex",
		WorkspaceDir: coderWS,
		Trigger:      &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &emptySubmit)
	emptyDone := waitConsoleTaskTerminal(t, h.client, emptySubmit.ID)
	if emptyDone.Status != daemonruntime.TaskDone {
		t.Fatalf("empty-reply status = %s, err = %q", emptyDone.Status, emptyDone.Error)
	}
	time.Sleep(250 * time.Millisecond)
	if got := readTurns(); len(got) != 0 {
		t.Fatalf("empty direct-coder reply unexpectedly fired TurnEnd: %v", got)
	}

	// 2c. Duplicate ask callback for the same request_id emits only ONE waiting TurnEnd.
	var dupSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: askSubmit.TopicID,
		Task:    "approve-dup",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &dupSubmit)
	for {
		var live struct {
			AwaitingAnswer bool `json:"awaiting_answer"`
			Result         struct {
				Questions []consoleQuestion `json:"questions"`
			} `json:"result"`
		}
		h.client.ok("GET", "/tasks/"+dupSubmit.ID, nil, &live)
		openAnswered := 0
		for _, q := range live.Result.Questions {
			if q.Status == consoleQuestionOpen {
				h.client.ok("POST", fmt.Sprintf("/tasks/%s/answer", dupSubmit.ID), map[string]any{
					"question_id": q.ID,
					"option":      0,
				}, &ansResp)
				openAnswered++
			}
		}
		var info daemonruntime.TaskInfo
		h.client.ok("GET", "/tasks/"+dupSubmit.ID, nil, &info)
		if info.Status == daemonruntime.TaskDone || info.Status == daemonruntime.TaskFailed || info.Status == daemonruntime.TaskCanceled {
			break
		}
		if openAnswered == 0 {
			time.Sleep(15 * time.Millisecond)
		}
	}
	_ = waitTurns(2) // 1 waiting + 1 done (not 2 waiting)
	time.Sleep(200 * time.Millisecond)
	dupTurns := readTurns()
	waitingCount := 0
	for _, item := range dupTurns {
		if item["outcome"] == "waiting" {
			waitingCount++
		}
	}
	if waitingCount != 1 || len(dupTurns) != 2 {
		t.Fatalf("approve-dup emitted %d waiting / %d total TurnEnds, want 1 waiting / 2 total: %v", waitingCount, len(dupTurns), dupTurns)
	}
	clearTurns()

	// 3. Error outcome with quoted and JSON secret redaction.
	var failSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: askSubmit.TopicID,
		Task:    "fail-turn",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &failSubmit)
	failedTask := waitConsoleTaskTerminal(t, h.client, failSubmit.ID)
	if failedTask.Status != daemonruntime.TaskFailed {
		t.Fatalf("fail-turn status = %s, want failed", failedTask.Status)
	}
	turns = waitTurns(1)
	errPayload := turns[0]
	if errPayload["outcome"] != "error" || errPayload["engine"] != "coder" || errPayload["coder"] != "claude" || errPayload["session_id"] != wantSession {
		t.Fatalf("Direct Coder error TurnEnd = %v", errPayload)
	}
	errSum, _ := errPayload["error"].(string)
	if errSum == "" || strings.Contains(errSum, "sk_secret_crash_123456") || strings.Contains(errSum, "sk_json_crash_654321") {
		t.Fatalf("Direct Coder error summary = %q (expected non-empty and redacted)", errSum)
	}
	clearTurns()

	// 4. Cancelled outcome when user stops an active/waiting Direct Coder turn.
	var cancelSubmit daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID: askSubmit.TopicID,
		Task:    "ask",
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &cancelSubmit)
	_ = waitTurns(1) // waiting TurnEnd
	var stopResp map[string]any
	h.client.ok("POST", "/tasks/"+cancelSubmit.ID+"/stop", nil, &stopResp)
	canceledTask := waitConsoleTaskTerminal(t, h.client, cancelSubmit.ID)
	if canceledTask.Status != daemonruntime.TaskCanceled {
		t.Fatalf("cancelSubmit status = %s, want canceled", canceledTask.Status)
	}
	turns = waitTurns(2)
	cancelPayload := turns[1]
	if cancelPayload["outcome"] != "cancelled" || cancelPayload["engine"] != "coder" || cancelPayload["coder"] != "claude" || cancelPayload["session_id"] != wantSession {
		t.Fatalf("Direct Coder cancelled TurnEnd = %v", cancelPayload)
	}
}

func TestDirectCoderTopicAttachmentOnlySend(t *testing.T) {
	installFakeConsoleCoderCommand(t)

	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "notes.txt"), []byte("important notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := startSoloHarness(t, t.TempDir(), t.TempDir(), ws, nil)

	var created daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:           "",
		Coder:          "codex",
		WorkspaceDir:   ws,
		FileReferences: []daemonruntime.FileReference{{DirName: "workspace_dir", Path: "notes.txt"}},
		Trigger:        &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &created)
	if created.TopicID == "" {
		t.Fatalf("expected new topic_id, got %+v", created)
	}

	done := waitConsoleTaskTerminal(t, h.client, created.ID)
	if done.Status != daemonruntime.TaskDone {
		t.Fatalf("status = %s, error = %q", done.Status, done.Error)
	}
	if done.Task != "" {
		t.Fatalf("stored TaskInfo.Task = %q, want empty", done.Task)
	}
	got := codexGot(t, done)
	if !strings.HasPrefix(got, "Attached local files:\n- ") || !strings.HasSuffix(got, "notes.txt") {
		t.Fatalf("direct coder prompt = %q, want Attached local files block", got)
	}

	var topic daemonruntime.TopicInfo
	h.client.ok("GET", "/topics/"+created.TopicID, nil, &topic)
	if topic.Title != "notes" {
		t.Fatalf("topic.Title = %q, want file-seeded %q", topic.Title, "notes")
	}
}
