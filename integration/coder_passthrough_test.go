package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

// TestHelperCoderCLI acts as a fast local fake coding CLI (codex, claude, agy, grok) when
// invoked by the wrapper scripts created in installFakeCoderCLIs.
func TestHelperCoderCLI(t *testing.T) {
	if os.Getenv("MM_INTEGRATION_CODER_HELPER") != "1" {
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
		runFakeIntegrationClaude(cliArgs)
	case "codex":
		runFakeIntegrationCodex()
	case "agy":
		runFakeIntegrationAgy(cliArgs)
	case "grok":
		runFakeIntegrationGrok()
	case "copilot":
		runFakeIntegrationCopilot(cliArgs)
	case "muse":
		runFakeIntegrationMuse(cliArgs)
	default:
		os.Exit(3)
	}
	os.Exit(0)
}

func runFakeIntegrationClaude(args []string) {
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	session := "claude-sess-1"
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--session-id" || args[i] == "--resume" {
			session = args[i+1]
		}
	}
	usage := map[string]any{
		"claude-opus-5-5": map[string]any{
			"inputTokens":              60,
			"outputTokens":             15,
			"cacheReadInputTokens":     30,
			"cacheCreationInputTokens": 10,
			"costUSD":                  0.12,
		},
	}
	sendResult := func(text string) {
		write(map[string]any{
			"type": "rate_limit_event",
			"rate_limit_info": map[string]any{
				"status":        "allowed",
				"rateLimitType": "five_hour",
				"unifiedWindows": map[string]any{
					"five_hour": map[string]any{
						"utilization": 0.25,
						"resetsAt":    4102444800,
						"status":      "allowed",
					},
				},
			},
		})
		write(map[string]any{
			"type":                          "result",
			"subtype":                       "success",
			"is_error":                      false,
			"result":                        text,
			"num_turns":                     1,
			"session_id":                    session,
			"model_usage_since_last_result": usage,
		})
	}
	scan := bufio.NewScanner(os.Stdin)
	pending := ""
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
			resp := line.Response.Response
			if pending == "ask" {
				sendResult("answered:" + resp.UpdatedInput.Answers["Target?"])
			} else {
				sendResult("perm:" + resp.Behavior)
			}
			pending = ""
			continue
		}
		if line.Type != "user" {
			continue
		}
		task := line.Message.Content
		write(map[string]any{"type": "system", "subtype": "init", "session_id": session})
		switch task {
		case "approve":
			pending = "approve"
			if os.Getenv("MM_CLAUDE_SAY_BEFORE_PERM") == "1" {
				write(map[string]any{
					"type":               "assistant",
					"session_id":         session,
					"parent_tool_use_id": nil,
					"message": map[string]any{
						"role":    "assistant",
						"content": []any{map[string]any{"type": "text", "text": "I will run it."}},
					},
				})
			}
			write(map[string]any{
				"type":       "control_request",
				"request_id": "req-perm",
				"request": map[string]any{
					"subtype":     "can_use_tool",
					"tool_name":   "Bash",
					"description": "Run tests",
					"input":       map[string]any{"command": "go test ./..."},
				},
			})
		case "ask":
			pending = "ask"
			write(map[string]any{
				"type":       "control_request",
				"request_id": "req-ask",
				"request": map[string]any{
					"subtype":   "can_use_tool",
					"tool_name": "AskUserQuestion",
					"input": map[string]any{
						"questions": []any{
							map[string]any{
								"question": "Target?",
								"options":  []any{map[string]any{"label": "staging"}, map[string]any{"label": "prod"}},
							},
						},
					},
				},
			})
		case "gate-stream":
			write(map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": map[string]any{"type": "content_block_start", "content_block": map[string]any{"type": "text"}}})
			write(map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": "live-chunk"}}})
			waitForGateFile(os.Getenv("MM_STREAM_GATE_FILE"))
			write(map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": "-finished"}}})
			sendResult("live-chunk-finished")
		case "env":
			text := "cfg=" + os.Getenv("CFG_VAR") + ";ovr=" + os.Getenv("OVR_VAR")
			write(map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": text}}})
			sendResult(text)
		case "wait":
			// Stay open until cancelled.
		case "quota-wait":
			write(map[string]any{
				"type": "rate_limit_event",
				"rate_limit_info": map[string]any{
					"status":        "allowed",
					"rateLimitType": "five_hour",
					"unifiedWindows": map[string]any{
						"five_hour": map[string]any{"utilization": 0.51, "resetsAt": 4102444800, "status": "allowed"},
					},
				},
			})
		default:
			text := "claude:" + task
			write(map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": text}}})
			sendResult(text)
		}
	}
}

func runFakeIntegrationCodex() {
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"id": id, "result": v}) }
	event := func(method string, p any) { write(map[string]any{"method": method, "params": p}) }
	scan := bufio.NewScanner(os.Stdin)
	turn := 0
	pendingMode := ""
	threadID := "codex-thread-1"
	completeTurn := func(text string) {
		tid := fmt.Sprint(turn)
		event("item/agentMessage/delta", map[string]any{"threadId": threadID, "turnId": tid, "delta": text})
		event("thread/tokenUsage/updated", map[string]any{
			"threadId": threadID,
			"turnId":   tid,
			"tokenUsage": map[string]any{
				"total": map[string]any{"totalTokens": turn * 120},
				"last":  map[string]any{"inputTokens": 100, "outputTokens": 20, "cachedInputTokens": 25},
			},
		})
		event("turn/completed", map[string]any{"threadId": threadID, "turn": map[string]any{"id": tid, "status": "completed"}})
	}
	for scan.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" && len(m.ID) > 0 {
			var res map[string]any
			_ = json.Unmarshal(m.Result, &res)
			if pendingMode == "ask" {
				answers, _ := res["answers"].(map[string]any)
				q1, _ := answers["q1"].(map[string]any)
				list, _ := q1["answers"].([]any)
				ans := ""
				if len(list) > 0 {
					ans = fmt.Sprint(list[0])
				}
				completeTurn("codex-ask:" + ans)
			} else {
				completeTurn("codex-perm:" + fmt.Sprint(res["decision"]))
			}
			pendingMode = ""
			continue
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{})
		case "thread/start", "thread/resume":
			reply(m.ID, map[string]any{"thread": map[string]any{"id": threadID}, "model": "gpt-6.1-sol"})
		case "account/rateLimits/read":
			reply(m.ID, map[string]any{"rateLimits": map[string]any{"planType": "pro", "primary": map[string]any{"usedPercent": 15, "windowDurationMins": 300, "resetsAt": 1900000000}}})
		case "turn/interrupt":
			reply(m.ID, map[string]any{})
			event("turn/completed", map[string]any{"threadId": threadID, "turn": map[string]any{"id": fmt.Sprint(turn), "status": "interrupted"}})
		case "turn/start":
			turn++
			var p struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			}
			_ = json.Unmarshal(m.Params, &p)
			task := ""
			if len(p.Input) > 0 {
				task = p.Input[0].Text
			}
			reply(m.ID, map[string]any{"turn": map[string]any{"id": fmt.Sprint(turn)}})
			switch task {
			case "approve":
				pendingMode = "approve"
				write(map[string]any{"id": "srv-1", "method": "item/commandExecution/requestApproval", "params": map[string]any{"command": "echo hi"}})
			case "ask":
				pendingMode = "ask"
				write(map[string]any{"id": "srv-2", "method": "item/tool/requestUserInput", "params": map[string]any{"questions": []any{map[string]any{"id": "q1", "question": "Pick branch?", "options": []any{map[string]any{"label": "main"}, map[string]any{"label": "dev"}}}}}})
			case "env":
				completeTurn("cfg=" + os.Getenv("CFG_VAR") + ";ovr=" + os.Getenv("OVR_VAR"))
			case "pwd":
				wd, _ := os.Getwd()
				completeTurn(wd)
			case "wait":
			default:
				completeTurn(fmt.Sprintf("codex:%d:%s", turn, task))
			}
		}
	}
}

func runFakeIntegrationAgy(args []string) {
	if slices.Contains(args, "/usage") {
		if logPath := os.Getenv("MM_AGY_QUOTA_LOG"); logPath != "" {
			_ = os.WriteFile(logPath, []byte("called\n"), 0o600)
		}
		if os.Getenv("MM_AGY_AUTH") == "missing" {
			fmt.Fprintln(os.Stderr, "Authentication required. Please visit the URL to log in:")
			os.Exit(1)
		}
		b, _ := json.Marshal(map[string]any{
			"status": "SUCCESS",
			"command": map[string]any{
				"name": "/usage",
				"data": map[string]any{
					"groups": []any{
						map[string]any{
							"name":        "Gemini",
							"description": "Models within this group: Gemini 3.8 Flash, Gemini 3.8 Pro.",
							"buckets": []any{
								map[string]any{
									"id":                 "gemini_weekly",
									"name":               "Weekly",
									"window":             "weekly",
									"remaining_fraction": 0.7,
									"reset_time":         "2026-12-20T00:00:00Z",
								},
							},
						},
					},
				},
			},
		})
		fmt.Println(string(b))
		return
	}
	if slices.Contains(args, "--input-format") {
		if os.Getenv("MM_AGY_AUTH") == "missing" {
			fmt.Fprintln(os.Stderr, "Authentication required. Please visit the URL to log in:")
			os.Exit(1)
		}
		write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
		sessionID := "agy-sess-1"
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "--conversation" {
				sessionID = args[i+1]
			}
		}
		bypass := slices.Contains(args, "--dangerously-skip-permissions")
		turn := 0
		scan := bufio.NewScanner(os.Stdin)
		for scan.Scan() {
			var line struct {
				Event   string `json:"event"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal(scan.Bytes(), &line) != nil || line.Event != "user" {
				continue
			}
			turn++
			if turn == 1 {
				write(map[string]any{
					"event":           "init",
					"conversation_id": sessionID,
					"init": map[string]any{
						"conversation_id": sessionID,
						"model":           "gemini-3.8-flash-high",
					},
				})
			}
			task := line.Message.Content
			if task == "approve" && !bypass {
				write(map[string]any{
					"event": "result",
					"result": map[string]any{
						"conversation_id": sessionID,
						"status":          "SUCCESS",
						"response":        "",
						"num_turns":       turn,
						"denied_actions":  []any{map[string]any{"action": "command", "display_name": "Bash"}},
					},
				})
				continue
			}
			text := "agy:" + task
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      turn*2 - 1,
					"state":           "ACTIVE",
					"step_type":       "agent_response",
					"text_delta":      text,
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      turn*2 - 1,
					"state":           "DONE",
					"step_type":       "agent_response",
					"usage":           map[string]any{"input_tokens": 50, "output_tokens": 12},
				},
			})
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "SUCCESS",
					"response":        text,
					"num_turns":       turn,
					"usage":           map[string]any{"input_tokens": 50 * turn, "output_tokens": 12 * turn},
				},
			})
		}
		return
	}
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"id": id, "result": v}) }
	event := func(method string, p any) { write(map[string]any{"method": method, "params": p}) }
	scan := bufio.NewScanner(os.Stdin)
	var pendingPrompt json.RawMessage
	sessionID := "agy-sess-1"
	finish := func(id json.RawMessage, text string) {
		event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}})
		reply(id, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 50, "outputTokens": 12}})
	}
	for scan.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" && len(m.ID) > 0 {
			var res struct {
				Outcome struct {
					OptionID string `json:"optionId"`
				} `json:"outcome"`
			}
			_ = json.Unmarshal(m.Result, &res)
			finish(pendingPrompt, "agy-perm:"+res.Outcome.OptionID)
			pendingPrompt = nil
			continue
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}}})
		case "session/new", "session/resume":
			if os.Getenv("MM_AGY_AUTH") == "missing" {
				write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
			reply(m.ID, map[string]any{"sessionId": sessionID, "models": map[string]any{"currentModelId": "gemini-3.8-flash-high"}})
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
			if task == "approve" {
				pendingPrompt = m.ID
				write(map[string]any{
					"id":     "perm-1",
					"method": "session/request_permission",
					"params": map[string]any{
						"toolCall": map[string]any{"title": "Run rm -f tmp"},
						"options": []any{
							map[string]any{"optionId": "allow_once", "name": "Allow", "kind": "allow_once"},
							map[string]any{"optionId": "reject_once", "name": "Deny", "kind": "reject_once"},
						},
					},
				})
				continue
			}
			finish(m.ID, "agy:"+task)
		}
	}
}

func runFakeIntegrationGrok() {
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"jsonrpc": "2.0", "id": id, "result": v}) }
	event := func(method string, p any) { write(map[string]any{"jsonrpc": "2.0", "method": method, "params": p}) }
	scan := bufio.NewScanner(os.Stdin)
	var pendingPrompt json.RawMessage
	pendingKind := ""
	sessionID := "grok-sess-1"
	finish := func(id json.RawMessage, text string) {
		event("session/update", map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}})
		reply(id, map[string]any{
			"stopReason": "end_turn",
			"_meta": map[string]any{
				"sessionId": sessionID,
				"modelId":   "grok-test-build",
				"usage": map[string]any{
					"modelUsage": map[string]any{
						"grok-test-build": map[string]any{"inputTokens": 80, "outputTokens": 15},
					},
				},
			},
		})
	}
	for scan.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "" && len(m.ID) > 0 {
			var res map[string]any
			_ = json.Unmarshal(m.Result, &res)
			switch pendingKind {
			case "approve":
				outcome, _ := res["outcome"].(map[string]any)
				finish(pendingPrompt, "grok-perm:"+fmt.Sprint(outcome["optionId"]))
			case "ask":
				answers, _ := res["answers"].(map[string]any)
				list, _ := answers["Which env?"].([]any)
				ans := ""
				if len(list) > 0 {
					ans = fmt.Sprint(list[0])
				}
				finish(pendingPrompt, "grok-ask:"+ans)
			case "plan":
				finish(pendingPrompt, "grok-plan:"+fmt.Sprint(res["outcome"]))
			}
			pendingPrompt = nil
			pendingKind = ""
			continue
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": map[string]any{"resume": map[string]any{}}}})
		case "session/new", "session/resume":
			reply(m.ID, map[string]any{"sessionId": sessionID, "models": map[string]any{"currentModelId": "grok-test-build"}})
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
			case "approve":
				pendingPrompt, pendingKind = m.ID, "approve"
				write(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "session/request_permission", "params": map[string]any{
					"toolCall": map[string]any{"title": "Execute `make`"},
					"options": []any{
						map[string]any{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
						map[string]any{"optionId": "reject-once", "name": "Deny", "kind": "reject_once"},
					},
				}})
			case "ask":
				pendingPrompt, pendingKind = m.ID, "ask"
				write(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "_x.ai/ask_user_question", "params": map[string]any{
					"questions": []any{
						map[string]any{"question": "Which env?", "options": []any{map[string]any{"label": "dev"}, map[string]any{"label": "prod"}}},
					},
				}})
			case "plan":
				pendingPrompt, pendingKind = m.ID, "plan"
				write(map[string]any{"jsonrpc": "2.0", "id": 3, "method": "_x.ai/exit_plan_mode", "params": map[string]any{
					"planContent": "1. Edit file\n2. Run tests",
				}})
			case "pwd":
				wd, _ := os.Getwd()
				finish(m.ID, wd)
			default:
				finish(m.ID, "grok:"+task)
			}
		}
	}
	if marker := os.Getenv("MM_GROK_EOF_MARKER"); marker != "" {
		_ = os.WriteFile(marker, []byte("eof"), 0o600)
	}
	waitForGateFile(os.Getenv("MM_GROK_EOF_GATE"))
}

func waitForGateFile(path string) {
	if path == "" {
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func installFakeCoderCLIs(t *testing.T) (binDir string, homeEnv map[string]string) {
	t.Helper()
	binDir = t.TempDir()
	homeDir := t.TempDir()
	testBin := os.Args[0]
	for _, backend := range []string{"codex", "claude", "agy", "grok", "copilot", "muse"} {
		script := fmt.Sprintf("#!/bin/sh\nexec %q -test.run='^TestHelperCoderCLI$' -- %s \"$@\"\n", testBin, backend)
		path := filepath.Join(binDir, backend)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", path, err)
		}
	}
	homeEnv = map[string]string{
		"MM_INTEGRATION_CODER_HELPER": "1",
		"HOME":                        homeDir,
		"XDG_CACHE_HOME":              filepath.Join(homeDir, "xdg-cache"),
		"XDG_CONFIG_HOME":             filepath.Join(homeDir, "xdg-config"),
		"XDG_DATA_HOME":               filepath.Join(homeDir, "xdg-data"),
		"XDG_STATE_HOME":              filepath.Join(homeDir, "xdg-state"),
		"CODEX_HOME":                  filepath.Join(homeDir, "codex"),
	}
	return binDir, homeEnv
}

func newCoderPassthroughTestRuntime(t *testing.T, extraCfg func(*Config, map[string]string), llmCalls *atomic.Int32) (*Runtime, string, string) {
	t.Helper()
	binDir, baseEnv := installFakeCoderCLIs(t)
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	workspaceDir := t.TempDir()

	cfg := DefaultConfig()
	cfg.Features.Skills = false
	cfg.Features.Guard = false
	cfg.Features.PlanTool = false
	cfg.Set("file_state_dir", stateDir)
	cfg.Set("file_cache_dir", cacheDir)
	cfg.Set("workspace_dir", workspaceDir)
	cfg.Set("tools.coder.enabled", true)
	cfg.Set("tools.coder.path_extra", []string{binDir})
	cfg.Set("tools.coder.env", baseEnv)
	cfg.Set("llm.provider", "openai")
	cfg.Set("llm.model", "gpt-5.2")
	if extraCfg != nil {
		extraCfg(&cfg, baseEnv)
	}
	rt := newRuntime(cfg, runtimeBuildDependencies{
		buildClient: func(llmconfig.ClientConfig, llmutil.RuntimeValues) (llm.Client, error) {
			if llmCalls != nil {
				llmCalls.Add(1)
			}
			return nil, errors.New("outer LLM client must not be created for direct passthrough turns")
		},
	})
	if err := rt.Err(); err != nil {
		t.Fatalf("runtime Err() = %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	return rt, stateDir, workspaceDir
}

func TestRunCoderTurnWarmSessionReuseAndZeroOuterLLMCalls(t *testing.T) {
	var llmCalls atomic.Int32
	rt, _, workspaceDir := newCoderPassthroughTestRuntime(t, func(cfg *Config, baseEnv map[string]string) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["CFG_VAR"] = "from-config"
		env["OVR_VAR"] = "from-config"
		cfg.Set("tools.coder.env", env)
	}, &llmCalls)

	var pids []int
	onProc := func(pid int) { pids = append(pids, pid) }

	// Turn 1: cold start on topic-1.
	res1, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "hello",
		TopicID:         "topic-1",
		BypassApprovals: true,
		OnProcess:       onProc,
	})
	if err != nil {
		t.Fatalf("turn 1 error = %v", err)
	}
	if res1.Output != "codex:1:hello" || res1.BackendSessionID != "codex-thread-1" || res1.TopicID != "topic-1" || res1.TaskID == "" {
		t.Fatalf("res1 = %+v", res1)
	}

	// Turn 2: same topic + backend reuses the warm process (same PID).
	res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "again",
		TopicID:         "topic-1",
		BypassApprovals: true,
		OnProcess:       onProc,
	})
	if err != nil {
		t.Fatalf("turn 2 error = %v", err)
	}
	if res2.Output != "codex:2:again" {
		t.Fatalf("res2.Output = %q", res2.Output)
	}
	if len(pids) != 2 || pids[0] != pids[1] {
		t.Fatalf("pids = %v, want warm process reuse", pids)
	}

	// Changing BypassApprovals restarts the backend process.
	_, err = rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "restarted",
		TopicID:         "topic-1",
		BypassApprovals: false,
		OnProcess:       onProc,
	})
	if err != nil {
		t.Fatalf("turn 3 error = %v", err)
	}
	if len(pids) != 3 || pids[2] == pids[1] {
		t.Fatalf("pids = %v, want restart on BypassApprovals change", pids)
	}

	// Changing CWD (valid subdir inside workspace) restarts the session and picks up merged env.
	subDir := filepath.Join(workspaceDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	res4, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "env",
		TopicID:         "topic-1",
		CWD:             subDir,
		BypassApprovals: false,
		Env:             map[string]string{"OVR_VAR": "from-request"},
		OnProcess:       onProc,
	})
	if err != nil {
		t.Fatalf("turn 4 error = %v", err)
	}
	if res4.Output != "cfg=from-config;ovr=from-request" {
		t.Fatalf("merged env output = %q, want cfg=from-config;ovr=from-request", res4.Output)
	}
	if len(pids) != 4 || pids[3] == pids[2] {
		t.Fatalf("pids = %v, want restart on CWD change", pids)
	}

	// CWD outside configured PathRoots is rejected.
	outsideDir := t.TempDir()
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "hello",
		TopicID:         "topic-1",
		CWD:             outsideDir,
		BypassApprovals: true,
	}); err == nil || !strings.Contains(err.Error(), "outside configured path roots") {
		t.Fatalf("outside CWD err = %v, want path roots rejection", err)
	}

	if llmCalls.Load() != 0 {
		t.Fatalf("outer LLM calls = %d, want 0", llmCalls.Load())
	}
}

func TestRunCoderTurnInteractiveAskApprovalsAndQuestions(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	tests := []struct {
		name      string
		backend   string
		prompt    string
		answer    CoderAnswer
		wantOut   string
		wantInTxt string
	}{
		{
			name:      "claude permission",
			backend:   "claude",
			prompt:    "approve",
			answer:    CoderAnswer{Option: 0},
			wantOut:   "perm:allow",
			wantInTxt: "Bash",
		},
		{
			name:      "claude AskUserQuestion",
			backend:   "claude",
			prompt:    "ask",
			answer:    CoderAnswer{Option: 1},
			wantOut:   "answered:prod",
			wantInTxt: "Target?",
		},
		{
			name:      "codex permission",
			backend:   "codex",
			prompt:    "approve",
			answer:    CoderAnswer{Option: 0},
			wantOut:   "codex-perm:accept",
			wantInTxt: "requestApproval",
		},
		{
			name:      "codex requestUserInput",
			backend:   "codex",
			prompt:    "ask",
			answer:    CoderAnswer{Option: 1},
			wantOut:   "codex-ask:dev",
			wantInTxt: "Pick branch?",
		},
		{
			name:      "grok session/request_permission",
			backend:   "grok",
			prompt:    "approve",
			answer:    CoderAnswer{Option: 0},
			wantOut:   "grok-perm:allow-once",
			wantInTxt: "Execute `make`",
		},
		{
			name:      "grok x.ai/ask_user_question",
			backend:   "grok",
			prompt:    "ask",
			answer:    CoderAnswer{Option: 1},
			wantOut:   "grok-ask:prod",
			wantInTxt: "Which env?",
		},
		{
			name:      "grok x.ai/exit_plan_mode",
			backend:   "grok",
			prompt:    "plan",
			answer:    CoderAnswer{Option: 0},
			wantOut:   "grok-plan:approved",
			wantInTxt: "1. Edit file",
		},
	}

	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var asked []CoderQuestion
			res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
				Backend:         tc.backend,
				Prompt:          tc.prompt,
				TopicID:         fmt.Sprintf("topic-ask-%d", i),
				BypassApprovals: false,
				Ask: func(_ context.Context, q CoderQuestion) (CoderAnswer, error) {
					asked = append(asked, q)
					return tc.answer, nil
				},
			})
			if err != nil {
				t.Fatalf("RunCoderTurn() error = %v", err)
			}
			if res.Output != tc.wantOut {
				t.Fatalf("output = %q, want %q", res.Output, tc.wantOut)
			}
			if len(asked) != 1 || !strings.Contains(asked[0].Text, tc.wantInTxt) {
				t.Fatalf("asked = %+v, want text containing %q", asked, tc.wantInTxt)
			}
		})
	}

	t.Run("agy headless denied_actions vs bypass", func(t *testing.T) {
		asked := 0
		_, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "agy",
			Prompt:          "approve",
			TopicID:         "topic-ask-agy-denied",
			BypassApprovals: false,
			Ask: func(context.Context, CoderQuestion) (CoderAnswer, error) {
				asked++
				return CoderAnswer{Option: 0}, nil
			},
		})
		if err == nil || !strings.Contains(err.Error(), "Bash (command)") {
			t.Fatalf("agy non-bypassed approve err = %v, want denied_actions error", err)
		}
		if asked != 0 {
			t.Fatalf("asked = %d, want 0 in headless stream-json mode", asked)
		}

		res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "agy",
			Prompt:          "approve",
			TopicID:         "topic-ask-agy-denied",
			BypassApprovals: true,
		})
		if err != nil || res.Output != "agy:approve" {
			t.Fatalf("agy bypassed approve: res=%+v err=%v", res, err)
		}
	})
}

func TestRunCoderTurnLiveOnEventBeforeCompletion(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
	gateFile := filepath.Join(t.TempDir(), "release.gate")

	var mu sync.Mutex
	var events []CoderEvent
	turnFinished := atomic.Bool{}
	sawLiveBeforeDone := atomic.Bool{}

	res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "claude",
		Prompt:          "gate-stream",
		TopicID:         "topic-stream",
		BypassApprovals: true,
		Env:             map[string]string{"MM_STREAM_GATE_FILE": gateFile},
		OnEvent: func(ev CoderEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.Kind == CoderEventTextDelta && ev.Text == "live-chunk" && !turnFinished.Load() {
				sawLiveBeforeDone.Store(true)
				// Unblock the fake CLI so the turn can finish only after we observed live streaming.
				_ = os.WriteFile(gateFile, []byte("go"), 0o600)
			}
		},
	})
	turnFinished.Store(true)
	if err != nil {
		t.Fatalf("RunCoderTurn() error = %v", err)
	}
	if !sawLiveBeforeDone.Load() {
		t.Fatal("did not receive live OnEvent text_delta before turn completion")
	}
	if res.Output != "live-chunk-finished" {
		t.Fatalf("output = %q, want live-chunk-finished", res.Output)
	}
	var concat strings.Builder
	for _, ev := range events {
		if ev.Kind == CoderEventTextDelta {
			concat.WriteString(ev.Text)
		}
	}
	if concat.String() != res.Output {
		t.Fatalf("streamed concat = %q, want %q", concat.String(), res.Output)
	}
}

func TestRunCoderTurnPersistTaskJournalAndUsageDB(t *testing.T) {
	rt, stateDir, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "claude",
		Prompt:          "persist me",
		TopicID:         "topic-persist",
		TaskID:          "task-coder-1",
		TraceID:         "trace-coder-1",
		BypassApprovals: true,
		PersistTask:     true,
	})
	if err != nil {
		t.Fatalf("RunCoderTurn() error = %v", err)
	}
	if res.Output != "claude:persist me" || res.BackendSessionID == "" {
		t.Fatalf("res = %+v", res)
	}
	if res.Usage.Backend != "claude" || len(res.Usage.Models) != 1 || res.Usage.Models[0].InputTokens != 100 || res.Usage.Models[0].OutputTokens != 15 {
		t.Fatalf("res.Usage = %+v", res.Usage)
	}
	if res.Quota == nil || res.Quota.Backend != "claude" || len(res.Quota.Windows) != 1 || *res.Quota.Windows[0].UsedPercent != 25 {
		t.Fatalf("res.Quota = %+v", res.Quota)
	}

	// Verify journal.db events: queued -> running -> done with coder metadata.
	events := replayIntegrationTaskEvents(t, filepath.Join(stateDir, "journal"))
	if len(events) != 3 {
		t.Fatalf("len(journal events) = %d, want 3", len(events))
	}
	if events[0].Event.Type != taskdomain.JournalTypeTaskUpsert || events[1].Event.Type != taskdomain.JournalTypeTaskUpdate || events[2].Event.Type != taskdomain.JournalTypeTaskUpdate {
		t.Fatalf("event types = %q, %q, %q", events[0].Event.Type, events[1].Event.Type, events[2].Event.Type)
	}
	p0 := decodeTaskJournalPayload(t, events[0].Event.Payload)
	p1 := decodeTaskJournalPayload(t, events[1].Event.Payload)
	p2 := decodeTaskJournalPayload(t, events[2].Event.Payload)
	if p0.Task.Status != taskdomain.TaskQueued || p1.Task.Status != taskdomain.TaskRunning || p2.Task.Status != taskdomain.TaskDone {
		t.Fatalf("statuses = %s -> %s -> %s", p0.Task.Status, p1.Task.Status, p2.Task.Status)
	}
	if p2.Task.ID != "task-coder-1" || p2.Task.TopicID != "topic-persist" || p2.Task.Task != "persist me" {
		t.Fatalf("terminal task = %+v", p2.Task)
	}
	resMap, ok := p2.Task.Result.(map[string]any)
	if !ok {
		t.Fatalf("result = %#v, want map", p2.Task.Result)
	}
	if got := fmt.Sprint(resMap["coder_backend"]); got != "claude" {
		t.Fatalf("coder_backend = %q, want claude", got)
	}
	if got := fmt.Sprint(resMap["coder_session_id"]); got != res.BackendSessionID {
		t.Fatalf("coder_session_id = %q, want %q", got, res.BackendSessionID)
	}
	finalMap, _ := resMap["final"].(map[string]any)
	if got := fmt.Sprint(finalMap["output"]); got != "claude:persist me" {
		t.Fatalf("final.output = %q, want claude:persist me", got)
	}

	// Verify usage.db recorded both coder run usage and subscription quota.
	usageDBPath := rt.snapshot().Paths.UsageDBPath
	records, err := llmstats.ReadUsageRecords(context.Background(), usageDBPath)
	if err != nil {
		t.Fatalf("ReadUsageRecords() error = %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("len(usage records) = %d, want 1", len(records))
	}
	if records[0].Operation != llmstats.OperationCoder || records[0].RunID != "task-coder-1" || records[0].Model != "claude-opus-5-5" || records[0].InputTokens != 100 || records[0].OutputTokens != 15 {
		t.Fatalf("usage record = %+v", records[0])
	}

	store, err := llmstats.OpenUsageStore(context.Background(), usageDBPath, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore() error = %v", err)
	}
	defer store.Close()
	quotas, err := coderusage.LoadQuotas(context.Background(), store)
	if err != nil {
		t.Fatalf("LoadQuotas() error = %v", err)
	}
	if len(quotas) != 1 || quotas[0].Backend != "claude" || len(quotas[0].Windows) != 1 || *quotas[0].Windows[0].UsedPercent != 25 {
		t.Fatalf("saved quotas = %+v", quotas)
	}

	// Verify canceled turn records canceled status in journal.db.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	_, err = rt.RunCoderTurn(cancelCtx, CoderTurnRequest{
		Backend:         "claude",
		Prompt:          "wait",
		TopicID:         "topic-cancel",
		TaskID:          "task-coder-cancel",
		BypassApprovals: true,
		PersistTask:     true,
	})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	allEvents := replayIntegrationTaskEvents(t, filepath.Join(stateDir, "journal"))
	last := decodeTaskJournalPayload(t, allEvents[len(allEvents)-1].Event.Payload)
	if last.Task.ID != "task-coder-cancel" || last.Task.Status != taskdomain.TaskCanceled {
		t.Fatalf("last task = %+v, want task-coder-cancel canceled", last.Task)
	}
}

func TestResetCoderSessionAndRuntimeCloseCleanup(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	var pidA, pidB, pidA2 int
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "one",
		TopicID:         "topic-a",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidA = pid },
	}); err != nil {
		t.Fatalf("topic-a error = %v", err)
	}
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "one",
		TopicID:         "topic-b",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidB = pid },
	}); err != nil {
		t.Fatalf("topic-b error = %v", err)
	}
	if pidA == 0 || pidB == 0 || pidA == pidB {
		t.Fatalf("pids = (%d, %d), want distinct non-zero pids", pidA, pidB)
	}

	// Reset topic-a: reaps pidA while keeping topic-b warm.
	rt.ResetCoderSession("topic-a")
	assertIntegrationProcessReaped(t, pidA)

	var pidB2 int
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "two",
		TopicID:         "topic-b",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidB2 = pid },
	}); err != nil {
		t.Fatalf("topic-b second turn error = %v", err)
	}
	if pidB2 != pidB {
		t.Fatalf("topic-b pid = %d, want warm %d", pidB2, pidB)
	}

	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "after-reset",
		TopicID:         "topic-a",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidA2 = pid },
	}); err != nil {
		t.Fatalf("topic-a after reset error = %v", err)
	}
	if pidA2 == pidA {
		t.Fatalf("topic-a pid after reset = %d, want fresh pid", pidA2)
	}

	// Runtime.Close is idempotent and reaps all remaining warm processes.
	if err := rt.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	assertIntegrationProcessReaped(t, pidB)
	assertIntegrationProcessReaped(t, pidA2)

	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "after-close",
		TopicID:         "topic-b",
		BypassApprovals: true,
	}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("RunCoderTurn after Close err = %v, want closed error", err)
	}
}

func TestRunTaskWithOptionsSharesWarmCoderSessionByTopic(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	binDir, baseEnv := installFakeCoderCLIs(t)
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	workspaceDir := t.TempDir()
	viper.Set("file_state_dir", stateDir)

	// Ensure injected env vars reach the coder tool invoked via RunTaskWithOptions.
	var injected []map[string]any
	for k, v := range baseEnv {
		injected = append(injected, map[string]any{"name": k, "value": v})
	}

	cfg := DefaultConfig()
	cfg.Features.Skills = false
	cfg.Features.Guard = false
	cfg.Features.PlanTool = false
	cfg.Set("file_state_dir", stateDir)
	cfg.Set("file_cache_dir", cacheDir)
	cfg.Set("workspace_dir", workspaceDir)
	cfg.Set("tools.coder.enabled", true)
	cfg.Set("tools.coder.path_extra", []string{binDir})
	cfg.Set("tools.bash.injected_env_vars", injected)
	cfg.Set("llm.provider", "openai")
	cfg.Set("llm.model", "gpt-5.2")

	var step atomic.Int32
	chat := func(_ context.Context, req llm.Request) (llm.Result, error) {
		n := step.Add(1)
		if n%2 == 1 {
			return llm.Result{
				ToolCalls: []llm.ToolCall{{
					ID:   fmt.Sprintf("call_%d", n),
					Name: "coder",
					Arguments: map[string]any{
						"coder": "codex",
						"task":  fmt.Sprintf("turn-%d", (n+1)/2),
						"cwd":   workspaceDir,
					},
				}},
			}, nil
		}
		// Return the coder tool output directly as final output so we can assert turn counter.
		lastMsg := req.Messages[len(req.Messages)-1]
		return llm.Result{Text: `{"type":"final","output":` + strconv.Quote(lastMsg.Content) + `}`}, nil
	}

	rt := newRuntimeWithStubIntegrationClient(cfg, chat)
	t.Cleanup(func() { _ = rt.Close() })

	res1, err := rt.RunTaskWithOptions(context.Background(), "first task", RunTaskOptions{TopicID: "shared-topic"})
	if err != nil {
		t.Fatalf("RunTaskWithOptions(1) error = %v", err)
	}
	res2, err := rt.RunTaskWithOptions(context.Background(), "second task", RunTaskOptions{TopicID: "shared-topic"})
	if err != nil {
		t.Fatalf("RunTaskWithOptions(2) error = %v", err)
	}
	out1 := fmt.Sprint(res1.Final.Output)
	out2 := fmt.Sprint(res2.Final.Output)
	// Fake codex increments turn counter (1, then 2) only when the same warm process is reused!
	if !strings.Contains(out1, "codex:1:turn-1") {
		t.Fatalf("first run output = %q, want codex:1:turn-1", out1)
	}
	if !strings.Contains(out2, "codex:2:turn-2") {
		t.Fatalf("second run output = %q, want codex:2:turn-2 (same warm coder session)", out2)
	}
}

func assertIntegrationProcessReaped(t *testing.T, pid int) {
	t.Helper()
	if runtime.GOOS != "linux" || pid <= 0 {
		return
	}
	deadline := time.Now().Add(3 * time.Second)
	path := "/proc/" + strconv.Itoa(pid) + "/stat"
	for {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
		if time.Now().After(deadline) {
			data, _ := os.ReadFile(path)
			t.Fatalf("process %d still exists after deadline: %s", pid, strings.TrimSpace(string(data)))
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestRunCoderTurnEphemeralDoesNotCollideWithRunPrefixTopic(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	var pidTopic1, pidTopic2, pidEphemeral, pidTopic3 int
	res1, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "one",
		TopicID:         "run:x",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidTopic1 = pid },
	})
	if err != nil || res1.Output != "codex:1:one" {
		t.Fatalf("topic turn 1: res=%+v err=%v", res1, err)
	}
	res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "two",
		TopicID:         "run:x",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidTopic2 = pid },
	})
	if err != nil || res2.Output != "codex:2:two" || pidTopic2 != pidTopic1 {
		t.Fatalf("topic turn 2: res=%+v pid=%d (want %d) err=%v", res2, pidTopic2, pidTopic1, err)
	}

	// Ephemeral turn with TaskID="x" must NOT join topic "run:x" or wipe its session on exit.
	resEph, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "ephemeral",
		TaskID:          "x",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidEphemeral = pid },
	})
	if err != nil || resEph.Output != "codex:1:ephemeral" {
		t.Fatalf("ephemeral turn: res=%+v err=%v", resEph, err)
	}
	if pidEphemeral == 0 || pidEphemeral == pidTopic1 {
		t.Fatalf("ephemeral pid = %d, must differ from topic pid %d", pidEphemeral, pidTopic1)
	}
	assertIntegrationProcessReaped(t, pidEphemeral)

	// Next turn on topic "run:x" continues on the same warm process at turn 3.
	res3, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "three",
		TopicID:         "run:x",
		BypassApprovals: true,
		OnProcess:       func(pid int) { pidTopic3 = pid },
	})
	if err != nil || res3.Output != "codex:3:three" || pidTopic3 != pidTopic1 {
		t.Fatalf("topic turn 3: res=%+v pid=%d (want %d) err=%v", res3, pidTopic3, pidTopic1, err)
	}

	rt.ResetCoderSession("run:x")
	assertIntegrationProcessReaped(t, pidTopic1)
}

func TestRunCoderTurnConcurrentSameTopicNoRace(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	for i := 0; i < 3; i++ {
		topic := fmt.Sprintf("topic-race-%d", i)
		gateFile := filepath.Join(t.TempDir(), fmt.Sprintf("gate-%d", i))
		started := make(chan struct{})
		var startOnce sync.Once

		firstDone := make(chan error, 1)
		var firstRes CoderTurnResult
		go func() {
			defer startOnce.Do(func() { close(started) })
			var err error
			firstRes, err = rt.RunCoderTurn(context.Background(), CoderTurnRequest{
				Backend:         "claude",
				Prompt:          "gate-stream",
				TopicID:         topic,
				BypassApprovals: true,
				Env:             map[string]string{"MM_STREAM_GATE_FILE": gateFile},
				OnProcess: func(int) {
					startOnce.Do(func() { close(started) })
				},
			})
			firstDone <- err
		}()

		// Wait until the first turn has acquired the scope and spawned Claude (just before
		// system/init writes s.id), then fire concurrent turns on the same topic.
		<-started
		var wg sync.WaitGroup
		var busyCount atomic.Int32
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
					Backend:         "claude",
					Prompt:          "hello",
					TopicID:         topic,
					BypassApprovals: true,
				})
				if err != nil && strings.Contains(err.Error(), "already handling a task") {
					busyCount.Add(1)
					if res.BackendSessionID != "" {
						t.Errorf("busy failed turn unexpectedly returned BackendSessionID=%q", res.BackendSessionID)
					}
				}
			}()
		}

		wg.Wait()
		_ = os.WriteFile(gateFile, []byte("go"), 0o600)

		if err := <-firstDone; err != nil {
			t.Fatalf("iter %d: first turn error = %v", i, err)
		}
		if firstRes.Output != "live-chunk-finished" {
			t.Fatalf("iter %d: first output = %q", i, firstRes.Output)
		}
		if busyCount.Load() != 4 {
			t.Fatalf("iter %d: busyCount = %d, want 4", i, busyCount.Load())
		}
	}
}

func TestRunCoderTurnDefaultCWDValidatedAgainstPathRoots(t *testing.T) {
	rt, stateDir, _ := newCoderPassthroughTestRuntime(t, func(cfg *Config, _ map[string]string) {
		cfg.Set("workspace_dir", "")
	}, nil)

	// Default CWD falls back to "." (the test package dir), which is outside configured PathRoots
	// (stateDir, cacheDir) and must be rejected just like an explicit outside CWD.
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "hello",
		TopicID:         "topic-default-cwd",
		BypassApprovals: true,
	}); err == nil || !strings.Contains(err.Error(), "outside configured path roots") {
		t.Fatalf("default outside CWD err = %v, want outside configured path roots", err)
	}

	// Passing the same directory explicitly produces the same rejection.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "hello",
		TopicID:         "topic-explicit-cwd",
		CWD:             wd,
		BypassApprovals: true,
	}); err == nil || !strings.Contains(err.Error(), "outside configured path roots") {
		t.Fatalf("explicit outside CWD err = %v, want outside configured path roots", err)
	}

	// Passing an allowed root (stateDir) succeeds.
	res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "hello",
		TopicID:         "topic-allowed-cwd",
		CWD:             stateDir,
		BypassApprovals: true,
	})
	if err != nil || res.Output != "codex:1:hello" {
		t.Fatalf("allowed CWD turn: res=%+v err=%v", res, err)
	}
}

func TestRunCoderTurnEnvOnlyChangeRestartsSession(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, func(cfg *Config, baseEnv map[string]string) {
		env := map[string]string{}
		for k, v := range baseEnv {
			env[k] = v
		}
		env["CFG_VAR"] = "from-config"
		cfg.Set("tools.coder.env", env)
	}, nil)

	var pids []int
	onProc := func(pid int) { pids = append(pids, pid) }

	res1, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "env",
		TopicID:         "topic-env-only",
		BypassApprovals: true,
		Env:             map[string]string{"OVR_VAR": "one"},
		OnProcess:       onProc,
	})
	if err != nil || res1.Output != "cfg=from-config;ovr=one" {
		t.Fatalf("turn 1: res=%+v err=%v", res1, err)
	}

	// Change only Env (same CWD, Backend, TopicID, BypassApprovals).
	res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "env",
		TopicID:         "topic-env-only",
		BypassApprovals: true,
		Env:             map[string]string{"OVR_VAR": "two"},
		OnProcess:       onProc,
	})
	if err != nil || res2.Output != "cfg=from-config;ovr=two" {
		t.Fatalf("turn 2: res=%+v err=%v", res2, err)
	}
	if len(pids) != 2 || pids[1] == pids[0] {
		t.Fatalf("pids = %v, want restart when Env changes alone", pids)
	}

	// Unchanged Env reuses the warm process.
	res3, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "env",
		TopicID:         "topic-env-only",
		BypassApprovals: true,
		Env:             map[string]string{"OVR_VAR": "two"},
		OnProcess:       onProc,
	})
	if err != nil || res3.Output != "cfg=from-config;ovr=two" {
		t.Fatalf("turn 3: res=%+v err=%v", res3, err)
	}
	if len(pids) != 3 || pids[2] != pids[1] {
		t.Fatalf("pids = %v, want warm reuse when Env is unchanged", pids)
	}
}

func TestRunCoderTurnClaudePermissionStreamsResult(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	t.Run("result-only after approval", func(t *testing.T) {
		var deltas strings.Builder
		res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "claude",
			Prompt:          "approve",
			TopicID:         "topic-claude-perm-only",
			BypassApprovals: false,
			Ask: func(context.Context, CoderQuestion) (CoderAnswer, error) {
				return CoderAnswer{Option: 0}, nil
			},
			OnEvent: func(ev CoderEvent) {
				if ev.Kind == CoderEventTextDelta {
					deltas.WriteString(ev.Text)
				}
			},
		})
		if err != nil {
			t.Fatalf("RunCoderTurn() error = %v", err)
		}
		if res.Output != "perm:allow" || deltas.String() != "perm:allow" {
			t.Fatalf("output=%q deltas=%q, want both perm:allow", res.Output, deltas.String())
		}
	})

	t.Run("pre-approval text plus approval result", func(t *testing.T) {
		var deltas strings.Builder
		res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "claude",
			Prompt:          "approve",
			TopicID:         "topic-claude-perm-text",
			BypassApprovals: false,
			Env:             map[string]string{"MM_CLAUDE_SAY_BEFORE_PERM": "1"},
			Ask: func(context.Context, CoderQuestion) (CoderAnswer, error) {
				return CoderAnswer{Option: 0}, nil
			},
			OnEvent: func(ev CoderEvent) {
				if ev.Kind == CoderEventTextDelta {
					deltas.WriteString(ev.Text)
				}
			},
		})
		if err != nil {
			t.Fatalf("RunCoderTurn() error = %v", err)
		}
		const want = "I will run it.\n\nperm:allow"
		if res.Output != want || deltas.String() != want {
			t.Fatalf("output=%q deltas=%q, want both %q", res.Output, deltas.String(), want)
		}
	})
}

func TestRunCoderTurnSymlinkedCWDRestartsOnRepointAndValidatesRealpath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink CWD test uses unix symlinks")
	}
	rt, _, workspaceDir := newCoderPassthroughTestRuntime(t, nil, nil)

	realA := filepath.Join(workspaceDir, "real-a")
	realB := filepath.Join(workspaceDir, "real-b")
	if err := os.MkdirAll(realA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(realB, 0o755); err != nil {
		t.Fatal(err)
	}
	wantRealA, err := filepath.EvalSymlinks(realA)
	if err != nil {
		t.Fatal(err)
	}
	wantRealB, err := filepath.EvalSymlinks(realB)
	if err != nil {
		t.Fatal(err)
	}

	linked := filepath.Join(workspaceDir, "linked")
	if err := os.Symlink(realA, linked); err != nil {
		t.Fatalf("Symlink(real-a) error = %v", err)
	}

	var pid1, pid2, pid3 int
	res1, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "pwd",
		TopicID:         "topic-symlink-cwd",
		CWD:             linked,
		BypassApprovals: true,
		OnProcess:       func(pid int) { pid1 = pid },
	})
	if err != nil {
		t.Fatalf("turn 1 error = %v", err)
	}
	if res1.Output != wantRealA {
		t.Fatalf("turn 1 pwd = %q, want %q", res1.Output, wantRealA)
	}

	// Unchanged symlink target reuses the warm process.
	res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "pwd",
		TopicID:         "topic-symlink-cwd",
		CWD:             linked,
		BypassApprovals: true,
		OnProcess:       func(pid int) { pid2 = pid },
	})
	if err != nil {
		t.Fatalf("turn 2 error = %v", err)
	}
	if pid2 != pid1 || res2.Output != wantRealA {
		t.Fatalf("turn 2: pid=%d (want %d) pwd=%q (want %q)", pid2, pid1, res2.Output, wantRealA)
	}

	// Re-point the symlink to real-b: must restart on a new process in real-b and reap pid1.
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realB, linked); err != nil {
		t.Fatalf("Symlink(real-b) error = %v", err)
	}
	res3, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "pwd",
		TopicID:         "topic-symlink-cwd",
		CWD:             linked,
		BypassApprovals: true,
		OnProcess:       func(pid int) { pid3 = pid },
	})
	if err != nil {
		t.Fatalf("turn 3 error = %v", err)
	}
	if pid3 == 0 || pid3 == pid1 {
		t.Fatalf("turn 3 pid = %d, want fresh pid != %d after symlink re-point", pid3, pid1)
	}
	if res3.Output != wantRealB {
		t.Fatalf("turn 3 pwd = %q, want %q", res3.Output, wantRealB)
	}
	assertIntegrationProcessReaped(t, pid1)

	// Re-point the symlink outside configured PathRoots: must reject and keep/not leak.
	outsideDir := t.TempDir()
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, linked); err != nil {
		t.Fatalf("Symlink(outsideDir) error = %v", err)
	}
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "pwd",
		TopicID:         "topic-symlink-cwd",
		CWD:             linked,
		BypassApprovals: true,
	}); err == nil || !strings.Contains(err.Error(), "outside configured path roots") {
		t.Fatalf("re-pointed outside symlink err = %v, want outside configured path roots", err)
	}
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "pwd",
		TopicID:         "topic-symlink-cwd",
		CWD:             "workspace_dir/linked",
		BypassApprovals: true,
	}); err == nil {
		t.Fatal("expected aliased outside symlink to be rejected")
	}
}

func TestRunCoderTurnCallbackReentrancyDoesNotDeadlock(t *testing.T) {
	t.Run("ResetCoderSession inside OnEvent text_delta", func(t *testing.T) {
		rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
		gateFile := filepath.Join(t.TempDir(), "gate")
		var pid1, pid2 int
		resetCalled := atomic.Bool{}

		done := make(chan error, 1)
		go func() {
			_, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
				Backend:         "claude",
				Prompt:          "gate-stream",
				TopicID:         "probe-topic",
				BypassApprovals: true,
				Env:             map[string]string{"MM_STREAM_GATE_FILE": gateFile},
				OnProcess:       func(pid int) { pid1 = pid },
				OnEvent: func(ev CoderEvent) {
					if ev.Kind == CoderEventTextDelta && resetCalled.CompareAndSwap(false, true) {
						rt.ResetCoderSession("probe-topic")
					}
				},
			})
			done <- err
		}()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ResetCoderSession inside OnEvent deadlocked")
		}
		if !resetCalled.Load() {
			t.Fatal("OnEvent did not run ResetCoderSession")
		}
		assertIntegrationProcessReaped(t, pid1)

		res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "claude",
			Prompt:          "after-on-event-reset",
			TopicID:         "probe-topic",
			BypassApprovals: true,
			OnProcess:       func(pid int) { pid2 = pid },
		})
		if err != nil || res2.Output != "claude:after-on-event-reset" {
			t.Fatalf("subsequent turn: res=%+v err=%v", res2, err)
		}
		if pid2 == 0 || pid2 == pid1 {
			t.Fatalf("pid2 = %d, want fresh pid != %d", pid2, pid1)
		}
	})

	t.Run("ResetCoderSession inside OnProcess", func(t *testing.T) {
		rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
		var pid1, pid2 int

		done := make(chan error, 1)
		go func() {
			_, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
				Backend:         "codex",
				Prompt:          "hello",
				TopicID:         "probe-topic-proc",
				BypassApprovals: true,
				OnProcess: func(pid int) {
					pid1 = pid
					rt.ResetCoderSession("probe-topic-proc")
				},
			})
			done <- err
		}()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ResetCoderSession inside OnProcess deadlocked")
		}
		assertIntegrationProcessReaped(t, pid1)

		res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "codex",
			Prompt:          "after-on-process-reset",
			TopicID:         "probe-topic-proc",
			BypassApprovals: true,
			OnProcess:       func(pid int) { pid2 = pid },
		})
		if err != nil || res2.Output != "codex:1:after-on-process-reset" {
			t.Fatalf("subsequent turn: res=%+v err=%v", res2, err)
		}
		if pid2 == 0 || pid2 == pid1 {
			t.Fatalf("pid2 = %d, want fresh pid != %d", pid2, pid1)
		}
	})

	t.Run("ResetCoderSession inside Ask", func(t *testing.T) {
		rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
		var pid1, pid2 int

		done := make(chan error, 1)
		go func() {
			_, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
				Backend:         "codex",
				Prompt:          "ask",
				TopicID:         "probe-topic-ask",
				BypassApprovals: false,
				OnProcess:       func(pid int) { pid1 = pid },
				Ask: func(context.Context, CoderQuestion) (CoderAnswer, error) {
					rt.ResetCoderSession("probe-topic-ask")
					return CoderAnswer{Option: 0}, nil
				},
			})
			done <- err
		}()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("ResetCoderSession inside Ask deadlocked")
		}
		assertIntegrationProcessReaped(t, pid1)

		res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "codex",
			Prompt:          "after-ask-reset",
			TopicID:         "probe-topic-ask",
			BypassApprovals: true,
			OnProcess:       func(pid int) { pid2 = pid },
		})
		if err != nil || res2.Output != "codex:1:after-ask-reset" {
			t.Fatalf("subsequent turn: res=%+v err=%v", res2, err)
		}
		if pid2 == 0 || pid2 == pid1 {
			t.Fatalf("pid2 = %d, want fresh pid != %d", pid2, pid1)
		}
	})

	t.Run("Runtime.Close inside OnEvent", func(t *testing.T) {
		rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
		gateFile := filepath.Join(t.TempDir(), "gate")
		var pid1 int

		done := make(chan error, 1)
		go func() {
			_, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
				Backend:         "claude",
				Prompt:          "gate-stream",
				TopicID:         "probe-topic-close",
				BypassApprovals: true,
				Env:             map[string]string{"MM_STREAM_GATE_FILE": gateFile},
				OnProcess:       func(pid int) { pid1 = pid },
				OnEvent: func(ev CoderEvent) {
					if ev.Kind == CoderEventTextDelta {
						_ = rt.Close()
					}
				},
			})
			done <- err
		}()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Runtime.Close inside OnEvent deadlocked")
		}
		assertIntegrationProcessReaped(t, pid1)
	})
}

func TestRuntimeCloseConcurrentWithCallbackCloseDoesNotDeadlock(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
	inAsk := make(chan struct{})
	var pid int

	turnDone := make(chan error, 1)
	go func() {
		_, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "codex",
			Prompt:          "ask",
			TopicID:         "topic-concurrent-close",
			BypassApprovals: false,
			OnProcess:       func(p int) { pid = p },
			Ask: func(askCtx context.Context, _ CoderQuestion) (CoderAnswer, error) {
				close(inAsk)
				<-askCtx.Done()
				_ = rt.Close()
				return CoderAnswer{}, askCtx.Err()
			},
		})
		turnDone <- err
	}()

	select {
	case <-inAsk:
	case err := <-turnDone:
		t.Fatalf("turn finished before Ask: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Ask callback")
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- rt.Close()
	}()

	select {
	case err := <-turnDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("turn err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunCoderTurn deadlocked when Ask called Runtime.Close concurrently with external Runtime.Close")
	}

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("external Runtime.Close deadlocked waiting for busy turn")
	}
	assertIntegrationProcessReaped(t, pid)
}

func TestRunCoderTurnRejectsCWDSymlinkSwapBetweenValidationAndStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink swap test uses unix symlinks")
	}
	rt, _, workspaceDir := newCoderPassthroughTestRuntime(t, nil, nil)

	dirA := filepath.Join(workspaceDir, "dir-a")
	dirB := filepath.Join(workspaceDir, "dir-b")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()

	marker := filepath.Join(t.TempDir(), "grok-eof")
	gate := filepath.Join(t.TempDir(), "grok-exit-gate")
	defer func() { _ = os.WriteFile(gate, []byte("go"), 0o600) }()

	// Turn 1 starts a warm grok process in dirA; when turn 2 closes it on CWD change,
	// it writes marker on stdin EOF and pauses until gate appears.
	if _, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "grok",
		Prompt:          "pwd",
		TopicID:         "topic-cwd-swap",
		CWD:             dirA,
		BypassApprovals: true,
		Env: map[string]string{
			"MM_GROK_EOF_MARKER": marker,
			"MM_GROK_EOF_GATE":   gate,
		},
	}); err != nil {
		t.Fatalf("turn 1 error = %v", err)
	}

	type turnResult struct {
		res CoderTurnResult
		err error
	}
	turn2Done := make(chan turnResult, 1)
	go func() {
		res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "grok",
			Prompt:          "pwd",
			TopicID:         "topic-cwd-swap",
			CWD:             dirB,
			BypassApprovals: true,
		})
		turn2Done <- turnResult{res: res, err: err}
	}()

	// Wait until turn 2 has validated dirB and begun closing turn 1's warm process.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for old session EOF marker")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Swap validated dirB to a symlink pointing outside PathRoots before turn 2 starts its child.
	if err := os.Remove(dirB); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, dirB); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gate, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-turn2Done:
		if got.err == nil {
			t.Fatalf("turn 2 unexpectedly succeeded after dirB was swapped to outside symlink (output=%q, outsideDir=%q)", got.res.Output, outsideDir)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 2")
	}
}

func TestRunCoderTurnRestartsWarmSessionWhenCWDMovedAndRecreated(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("rename of in-use directory differs on windows")
	}
	rt, _, workspaceDir := newCoderPassthroughTestRuntime(t, nil, nil)

	projDir := filepath.Join(workspaceDir, "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wantProjReal, err := filepath.EvalSymlinks(projDir)
	if err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()

	var pid1, pid2 int
	res1, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "pwd",
		TopicID:         "topic-moved-cwd",
		CWD:             projDir,
		BypassApprovals: true,
		OnProcess:       func(pid int) { pid1 = pid },
	})
	if err != nil {
		t.Fatalf("turn 1 error = %v", err)
	}
	if res1.Output != wantProjReal {
		t.Fatalf("turn 1 pwd = %q, want %q", res1.Output, wantProjReal)
	}

	// Move projDir outside PathRoots and recreate a new directory at the same path.
	movedPath := filepath.Join(outsideDir, "moved-proj")
	if err := os.Rename(projDir, movedPath); err != nil {
		t.Fatalf("Rename() error = %v", err)
	}
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	res2, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "codex",
		Prompt:          "pwd",
		TopicID:         "topic-moved-cwd",
		CWD:             projDir,
		BypassApprovals: true,
		OnProcess:       func(pid int) { pid2 = pid },
	})
	if err != nil {
		t.Fatalf("turn 2 error = %v", err)
	}
	if pid2 == 0 || pid2 == pid1 {
		t.Fatalf("turn 2 reused warm pid=%d (moved cwd) instead of restarting in recreated dir (output=%q)", pid2, res2.Output)
	}
	if res2.Output != wantProjReal {
		t.Fatalf("turn 2 pwd = %q, want %q", res2.Output, wantProjReal)
	}
	assertIntegrationProcessReaped(t, pid1)
}

func TestRunCoderTurnAgyReadsAndPersistsQuota(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "agy",
		Prompt:          "hello",
		TopicID:         "topic-agy-quota",
		BypassApprovals: true,
	})
	if err != nil {
		t.Fatalf("RunCoderTurn(agy) error = %v", err)
	}
	if res.Output != "agy:hello" {
		t.Fatalf("output = %q, want agy:hello", res.Output)
	}
	if res.Quota == nil {
		t.Fatal("res.Quota = nil, want agy subscription quota read from /usage")
	}
	if res.Quota.Backend != coderusage.BackendAgy || res.Quota.Source != coderusage.SourceRead {
		t.Fatalf("res.Quota = %+v, want backend=agy source=read", res.Quota)
	}
	if len(res.Quota.Windows) != 1 || res.Quota.Windows[0].UsedPercent == nil || *res.Quota.Windows[0].UsedPercent != 30 {
		t.Fatalf("res.Quota.Windows = %+v, want 1 window with 30%% used", res.Quota.Windows)
	}
	if len(res.Quota.Groups) != 1 || res.Quota.Groups[0].Name != "Gemini" {
		t.Fatalf("res.Quota.Groups = %+v, want Gemini group", res.Quota.Groups)
	}

	// Verify quota was also saved to usage.db.
	usageDBPath := rt.snapshot().Paths.UsageDBPath
	store, err := llmstats.OpenUsageStore(context.Background(), usageDBPath, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore() error = %v", err)
	}
	defer store.Close()
	quotas, err := coderusage.LoadQuotas(context.Background(), store)
	if err != nil {
		t.Fatalf("LoadQuotas() error = %v", err)
	}
	if len(quotas) != 1 || quotas[0].Backend != coderusage.BackendAgy || len(quotas[0].Windows) != 1 || *quotas[0].Windows[0].UsedPercent != 30 {
		t.Fatalf("saved quotas = %+v, want agy 30%% used", quotas)
	}

	// When agy is not signed in, skip reading /usage quota.
	quotaLog := filepath.Join(t.TempDir(), "quota.log")
	unauthRes, unauthErr := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "agy",
		Prompt:          "hello",
		TopicID:         "topic-agy-unauth",
		BypassApprovals: true,
		Env: map[string]string{
			"MM_AGY_AUTH":      "missing",
			"MM_AGY_QUOTA_LOG": quotaLog,
		},
	})
	if unauthErr == nil || !unauthRes.Usage.NotSignedIn {
		t.Fatalf("unauth turn: res=%+v err=%v, want NotSignedIn error", unauthRes, unauthErr)
	}
	if unauthRes.Quota != nil {
		t.Fatalf("unauth res.Quota = %+v, want nil", unauthRes.Quota)
	}
	if _, statErr := os.Stat(quotaLog); !os.IsNotExist(statErr) {
		t.Fatalf("agy /usage was unexpectedly invoked for NotSignedIn run (statErr=%v)", statErr)
	}

	// After Runtime.Close(), a refused turn must not invoke ReadAgyQuota either.
	closedQuotaLog := filepath.Join(t.TempDir(), "closed-quota.log")
	if err := rt.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	closedRes, closedErr := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "agy",
		Prompt:          "hello",
		TopicID:         "topic-agy-after-close",
		BypassApprovals: true,
		Env:             map[string]string{"MM_AGY_QUOTA_LOG": closedQuotaLog},
	})
	if closedErr == nil {
		t.Fatal("expected error from RunCoderTurn after Runtime.Close()")
	}
	if closedRes.Quota != nil {
		t.Fatalf("closed res.Quota = %+v, want nil", closedRes.Quota)
	}
	if _, statErr := os.Stat(closedQuotaLog); !os.IsNotExist(statErr) {
		t.Fatalf("agy /usage was unexpectedly invoked after Runtime.Close() (statErr=%v)", statErr)
	}
}

func runFakeIntegrationCopilot(args []string) {
	if slices.Contains(args, "--headless") {
		if logPath := os.Getenv("MM_COPILOT_QUOTA_LOG"); logPath != "" {
			_ = os.WriteFile(logPath, []byte("called\n"), 0o600)
		}
		body := `{"jsonrpc":"2.0","id":1,"result":{"quotaSnapshots":{"premium_interactions":{"isUnlimitedEntitlement":false,"remainingPercentage":65,"resetDate":"2027-01-01T00:00:00.000Z","hasQuota":true}}}}`
		fmt.Printf("Content-Length: %d\r\n\r\n%s", len(body), body)
		return
	}
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"jsonrpc": "2.0", "id": id, "result": v}) }
	notify := func(method string, p any) { write(map[string]any{"jsonrpc": "2.0", "method": method, "params": p}) }
	sessionID := "copilot-sess-1"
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
			if os.Getenv("MM_COPILOT_AUTH") == "missing" {
				write(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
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
				"sessionId":       sessionID,
				"type":            "assistant.usage",
				"model":           "gpt-5.2",
				"inputTokens":     150,
				"outputTokens":    25,
				"cacheReadTokens": 40,
			})
			reply(m.ID, map[string]any{"stopReason": "end_turn"})
		}
	}
}

func TestRunCoderTurnCopilotReadsAndPersistsQuota(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)

	res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "copilot",
		Prompt:          "hello",
		TopicID:         "topic-copilot-quota",
		BypassApprovals: true,
	})
	if err != nil {
		t.Fatalf("RunCoderTurn(copilot) error = %v", err)
	}
	if res.Output != "copilot:hello" || res.BackendSessionID != "copilot-sess-1" {
		t.Fatalf("res = %+v", res)
	}
	if res.Usage.Backend != coderusage.BackendCopilot || len(res.Usage.Models) != 1 || res.Usage.Models[0].InputTokens != 150 {
		t.Fatalf("res.Usage = %+v", res.Usage)
	}
	if res.Quota == nil || res.Quota.Backend != coderusage.BackendCopilot || res.Quota.Source != coderusage.SourceRead {
		t.Fatalf("res.Quota = %+v, want copilot read quota", res.Quota)
	}
	if len(res.Quota.Windows) != 1 || res.Quota.Windows[0].Kind != "monthly" || res.Quota.Windows[0].UsedPercent == nil || *res.Quota.Windows[0].UsedPercent != 35 {
		t.Fatalf("res.Quota.Windows = %+v, want 1 monthly window with 35%% used", res.Quota.Windows)
	}

	usageDBPath := rt.snapshot().Paths.UsageDBPath
	store, err := llmstats.OpenUsageStore(context.Background(), usageDBPath, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore() error = %v", err)
	}
	defer store.Close()
	quotas, err := coderusage.LoadQuotas(context.Background(), store)
	if err != nil {
		t.Fatalf("LoadQuotas() error = %v", err)
	}
	if len(quotas) != 1 || quotas[0].Backend != coderusage.BackendCopilot || *quotas[0].Windows[0].UsedPercent != 35 {
		t.Fatalf("saved quotas = %+v, want copilot 35%% used", quotas)
	}

	// Unauthenticated copilot skips post-run quota read.
	quotaLog := filepath.Join(t.TempDir(), "copilot-quota.log")
	unauthRes, unauthErr := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "copilot",
		Prompt:          "hello",
		TopicID:         "topic-copilot-unauth",
		BypassApprovals: true,
		Env: map[string]string{
			"MM_COPILOT_AUTH":      "missing",
			"MM_COPILOT_QUOTA_LOG": quotaLog,
		},
	})
	if unauthErr == nil || !unauthRes.Usage.NotSignedIn {
		t.Fatalf("unauth turn: res=%+v err=%v, want NotSignedIn error", unauthRes, unauthErr)
	}
	if unauthRes.Quota != nil {
		t.Fatalf("unauth res.Quota = %+v, want nil", unauthRes.Quota)
	}
	if _, statErr := os.Stat(quotaLog); !os.IsNotExist(statErr) {
		t.Fatalf("copilot quota was unexpectedly invoked for NotSignedIn run (statErr=%v)", statErr)
	}
}

func TestResolveCoderCommandEnvCaseSensitivity(t *testing.T) {
	realDir := t.TempDir()
	shadowDir := t.TempDir()
	realBin := filepath.Join(realDir, "codex")
	shadowBin := filepath.Join(shadowDir, "codex")
	if err := os.WriteFile(realBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shadowBin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// On Unix, lower-case "path" must not override "PATH" when resolving the command.
	gotUnix, err := resolveCoderCommandForOS("codex", []string{"PATH=" + realDir, "path=" + shadowDir}, "linux")
	if err != nil {
		t.Fatalf("resolveCoderCommandForOS(linux) error = %v", err)
	}
	if gotUnix != realBin {
		t.Fatalf("resolveCoderCommandForOS(linux) = %q, want %q (lower-case path must be ignored on Unix)", gotUnix, realBin)
	}

	// On Windows, PATH and PATHEXT matching is case-insensitive.
	winDir := t.TempDir()
	winBin := filepath.Join(winDir, "codex.CMD")
	if err := os.WriteFile(winBin, []byte("@echo off\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotWin, err := resolveCoderCommandForOS("codex", []string{"Path=" + winDir, "pathext=.CMD"}, "windows")
	if err != nil {
		t.Fatalf("resolveCoderCommandForOS(windows) error = %v", err)
	}
	if gotWin != winBin {
		t.Fatalf("resolveCoderCommandForOS(windows) = %q, want %q", gotWin, winBin)
	}

	if runtime.GOOS != "windows" {
		// End-to-end: passing lower-case "path" in RunCoderTurn.Env on Unix must not hijack PATH resolution.
		rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
		res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
			Backend:         "codex",
			Prompt:          "hello",
			TopicID:         "topic-unix-path-case",
			BypassApprovals: true,
			Env:             map[string]string{"path": shadowDir},
		})
		if err != nil {
			t.Fatalf("RunCoderTurn() with lowercase path env error = %v", err)
		}
		if res.Output != "codex:1:hello" {
			t.Fatalf("output = %q, want codex:1:hello", res.Output)
		}
	}
}

func TestRunCoderTurnClaudeMidTurnQuotaMergedIntoUsageDB(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
	usageDBPath := rt.snapshot().Paths.UsageDBPath
	store, err := llmstats.OpenUsageStore(context.Background(), usageDBPath, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore() error = %v", err)
	}
	defer store.Close()

	pct := func(v float64) *float64 { return &v }
	if err := coderusage.StoreQuota(context.Background(), store, coderusage.Quota{
		Backend:    coderusage.BackendClaude,
		Plan:       "max",
		Status:     coderusage.StatusAllowed,
		ObservedAt: "2026-11-13T09:00:00Z",
		Source:     coderusage.SourceRead,
		Windows: []coderusage.Window{
			{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pct(10), ResetsAt: "2099-12-31T00:00:00Z", Status: coderusage.StatusAllowed},
			{Kind: "seven_day_opus", WindowMinutes: 10080, UsedPercent: pct(60), ResetsAt: "2099-12-31T00:00:00Z", Status: coderusage.StatusAllowed},
		},
	}); err != nil {
		t.Fatalf("StoreQuota() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := rt.RunCoderTurn(ctx, CoderTurnRequest{
			Backend:         "claude",
			Prompt:          "quota-wait",
			TopicID:         "topic-claude-midturn-quota",
			BypassApprovals: true,
		})
		done <- err
	}()

	deadline := time.Now().Add(5 * time.Second)
	var mid coderusage.Quota
	for time.Now().Before(deadline) {
		quotas, err := coderusage.LoadQuotas(context.Background(), store)
		if err == nil && len(quotas) == 1 && len(quotas[0].Windows) == 2 && *quotas[0].Windows[0].UsedPercent == 51 {
			mid = quotas[0]
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mid.Backend != coderusage.BackendClaude || mid.Plan != "max" || len(mid.Windows) != 2 || mid.Windows[1].Kind != "seven_day_opus" {
		t.Fatalf("mid-turn usage.db quota = %+v", mid)
	}

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for canceled RunCoderTurn")
	}

	quotas, err := coderusage.LoadQuotas(context.Background(), store)
	if err != nil || len(quotas) != 1 || quotas[0].Plan != "max" || *quotas[0].Windows[0].UsedPercent != 51 || quotas[0].Windows[1].Kind != "seven_day_opus" {
		t.Fatalf("post-cancel saved quotas = %+v, %v", quotas, err)
	}
}

// runFakeIntegrationMuse stands in for `muse`: `muse acp -c ...` as an ACP agent and
// `muse usage --json` for post-run quota reads; any other invocation is logged and fails.
func runFakeIntegrationMuse(args []string) {
	if len(args) == 2 && args[0] == "usage" && args[1] == "--json" {
		if logPath := os.Getenv("MM_MUSE_USAGE_LOG"); logPath != "" {
			_ = os.WriteFile(logPath, []byte(strings.Join(args, " ")+"\n"+os.Getenv("MUSE_NO_AUTO_UPDATE")+os.Getenv("TBH_DISABLE_TELEMETRY")+os.Getenv("MUSE_EXPERIMENTAL_CUA")+"\n"), 0o600)
		}
		fmt.Println(`{"schemaVersion":1,"allowance":{"tier":"Muse Code Everyday Usage","window":{"usedPercent":6,"resetsAtMs":1798909186000},"weekly":{"usedPercent":2,"resetsAtMs":1799020800000},"asOfMs":1798891308161,"source":"mint"},"reason":null,"hint":null}`)
		os.Exit(0)
	}
	if len(args) == 0 || args[0] != "acp" {
		if logPath := os.Getenv("MM_MUSE_OTHER_LOG"); logPath != "" {
			_ = os.WriteFile(logPath, []byte(strings.Join(args, " ")+"\n"), 0o600)
		}
		fmt.Fprintln(os.Stderr, "muse usage: not logged in: run `muse login` first")
		os.Exit(1)
	}
	if logPath := os.Getenv("MM_MUSE_LAUNCH_LOG"); logPath != "" {
		_ = os.WriteFile(logPath, []byte(strings.Join(args, " ")+"\n"+os.Getenv("MUSE_NO_AUTO_UPDATE")+os.Getenv("TBH_DISABLE_TELEMETRY")+os.Getenv("MUSE_EXPERIMENTAL_CUA")+"\n"), 0o600)
	}
	write := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	reply := func(id json.RawMessage, v any) { write(map[string]any{"jsonrpc": "2.0", "id": id, "result": v}) }
	sessionID := "muse-sess-1"
	mode := "onRequest"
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
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
				"loadSession":         true,
				"promptCapabilities":  map[string]any{"image": true},
				"sessionCapabilities": map[string]any{"resume": map[string]any{}},
			}})
		case "session/new", "session/load", "session/resume":
			if os.Getenv("MM_MUSE_AUTH") == "missing" {
				write(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32000, "message": "log in to Muse before opening a session"}})
				continue
			}
			reply(m.ID, map[string]any{"sessionId": sessionID, "modes": map[string]any{"currentModeId": mode}})
		case "session/set_mode":
			var p struct {
				ModeID string `json:"modeId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			mode = p.ModeID
			reply(m.ID, map[string]any{})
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
			write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": sessionID,
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "muse[" + mode + "]:" + task},
				},
			}})
			result := map[string]any{"stopReason": "end_turn"}
			if task == "with usage" {
				result["usage"] = map[string]any{"inputTokens": 150, "outputTokens": 25, "cachedReadTokens": 40}
			}
			reply(m.ID, result)
		}
	}
}

// A Muse Code turn runs over `muse acp`, records the tokens the turn reports under Muse's own
// usage host, and refreshes subscription allowance post-turn via `muse usage --json` under MuseEnv
// (skipping the quota read when the session is not signed in).
func TestRunCoderTurnMuse(t *testing.T) {
	rt, _, _ := newCoderPassthroughTestRuntime(t, nil, nil)
	logDir := t.TempDir()
	otherLog := filepath.Join(logDir, "other.log")
	launchLog := filepath.Join(logDir, "launch.log")
	usageLog := filepath.Join(logDir, "usage.log")
	unauthUsageLog := filepath.Join(logDir, "unauth-usage.log")
	env := map[string]string{"MM_MUSE_OTHER_LOG": otherLog, "MM_MUSE_LAUNCH_LOG": launchLog, "MM_MUSE_USAGE_LOG": usageLog}

	res, err := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend:         "muse",
		Prompt:          "with usage",
		TopicID:         "topic-muse",
		BypassApprovals: true,
		Env:             env,
	})
	if err != nil {
		t.Fatalf("RunCoderTurn(muse) error = %v", err)
	}
	if res.Output != "muse[allowAll]:with usage" || res.BackendSessionID != "muse-sess-1" {
		t.Fatalf("res = %+v", res)
	}
	if res.Usage.Backend != coderusage.BackendMuse || len(res.Usage.Models) != 1 || res.Usage.Models[0].InputTokens != 150 || res.Usage.Models[0].OutputTokens != 25 {
		t.Fatalf("res.Usage = %+v", res.Usage)
	}
	if res.Quota == nil || res.Quota.Backend != coderusage.BackendMuse || res.Quota.Plan != "Muse Code Everyday Usage" || len(res.Quota.Windows) != 2 {
		t.Fatalf("res.Quota = %+v, want Muse quota", res.Quota)
	}
	launch, err := os.ReadFile(launchLog)
	wantLaunch := "acp -c feature_config.enabled=false -c local_session_messaging.enabled=false -c tools.cua.enabled=false -c telemetry.enabled=false -c tui.feedback_enabled=false -c tui.diagnostic_upload_enabled=false\n110\n"
	if err != nil || string(launch) != wantLaunch {
		t.Fatalf("launch = %q, %v, want %q", launch, err, wantLaunch)
	}
	usageCall, err := os.ReadFile(usageLog)
	if err != nil || string(usageCall) != "usage --json\n110\n" {
		t.Fatalf("usageCall = %q, %v, want \"usage --json\\n110\\n\"", usageCall, err)
	}

	store, err := llmstats.OpenUsageStore(context.Background(), rt.snapshot().Paths.UsageDBPath, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatalf("OpenUsageStore() error = %v", err)
	}
	defer store.Close()
	if quotas, err := coderusage.LoadQuotas(context.Background(), store); err != nil || len(quotas) != 1 || quotas[0].Backend != coderusage.BackendMuse || len(quotas[0].Windows) != 2 {
		t.Fatalf("saved quotas = %+v, %v, want persisted muse quota", quotas, err)
	}

	// Asking mode, and a turn that reports no tokens: no token usage is made up, while post-turn quota still reads cleanly.
	res, err = rt.RunCoderTurn(context.Background(), CoderTurnRequest{Backend: "muse", Prompt: "hello", TopicID: "topic-muse-ask", Env: env})
	if err != nil || res.Output != "muse[onRequest]:hello" {
		t.Fatalf("asking turn: res=%+v err=%v", res, err)
	}
	if len(res.Usage.Models) != 0 || res.Quota == nil || res.Quota.Backend != coderusage.BackendMuse {
		t.Fatalf("asking turn usage = %+v quota = %+v", res.Usage, res.Quota)
	}

	unauthRes, unauthErr := rt.RunCoderTurn(context.Background(), CoderTurnRequest{
		Backend: "muse", Prompt: "hello", TopicID: "topic-muse-unauth", BypassApprovals: true,
		Env: map[string]string{"MM_MUSE_AUTH": "missing", "MM_MUSE_OTHER_LOG": otherLog, "MM_MUSE_USAGE_LOG": unauthUsageLog},
	})
	if unauthErr == nil || !unauthRes.Usage.NotSignedIn || !strings.Contains(unauthErr.Error(), "muse login") {
		t.Fatalf("unauth turn: res=%+v err=%v, want NotSignedIn", unauthRes, unauthErr)
	}
	if _, statErr := os.Stat(unauthUsageLog); !os.IsNotExist(statErr) {
		raw, _ := os.ReadFile(unauthUsageLog)
		t.Fatalf("unauth turn should not run muse usage: %q", raw)
	}
	if _, statErr := os.Stat(otherLog); !os.IsNotExist(statErr) {
		raw, _ := os.ReadFile(otherLog)
		t.Fatalf("a turn started muse with unexpected args: %q", raw)
	}
}

func TestResolveCoderCommandMissingMuseNamesTheInstaller(t *testing.T) {
	_, err := resolveCoderCommandForOS("muse", []string{"PATH=" + t.TempDir()}, "linux")
	if err == nil || !strings.Contains(err.Error(), "muse executable not found in PATH") || !strings.Contains(err.Error(), "https://dev.meta.ai/install.sh") {
		t.Fatalf("err = %v, want the installer named", err)
	}
	if _, err := resolveCoderCommandForOS("codex", []string{"PATH=" + t.TempDir()}, "linux"); err == nil || err.Error() != "codex executable not found in PATH" {
		t.Fatalf("err = %v", err)
	}
}
