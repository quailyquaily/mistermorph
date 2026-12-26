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

func isFakeAgyStream(args []string) bool {
	return slices.Contains(args, "--input-format") && !slices.Contains(args, "-p")
}

// fakeAgyStream stands in for `agy --input-format stream-json --output-format stream-json`,
// reproducing the JSON envelopes verified against `agy` 1.6.4: `init` on the first turn of a
// process, `step_update` frames with per-step `usage` on `DONE` steps, and a `result` envelope
// carrying cumulative `usage`, `num_turns`, and optional `denied_actions`.
func fakeAgyStream() {
	args := os.Args[1:]
	if path := os.Getenv("MM_AGY_LOG"); path != "" {
		line, _ := json.Marshal(args)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	if slices.Contains(args, "-p") {
		fmt.Fprintln(os.Stderr, "error: -p must not be combined with --input-format stream-json")
		os.Exit(2)
	}
	flag := func(name string) string {
		if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	bypass := slices.Contains(args, "--dangerously-skip-permissions")
	convArg := flag("--conversation")
	sessionID := "s1"
	if os.Getenv("MM_CODER_FRESH_ID") != "" {
		sessionID = os.Getenv("MM_CODER_FRESH_ID")
	}
	priorTurns := 0
	if convArg != "" {
		sessionID = convArg
		priorTurns = 2
	}

	write := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Println(string(b))
	}

	if os.Getenv("MM_CODER_AUTH") == "prompt" {
		// Real `agy` without stored credentials prints a browser sign-in prompt to stderr and waits
		// 60s before reading or replying on stdout.
		fmt.Fprintln(os.Stderr, "Authentication required. Please visit the URL below to sign in:")
		fmt.Fprintln(os.Stderr, "Waiting for authentication...")
		time.Sleep(30 * time.Second)
		os.Exit(1)
	}

	if os.Getenv("MM_AGY_MODE") == "crash17" {
		var buf [4096]byte
		_, _ = os.Stdin.Read(buf[:])
		os.Exit(17)
	}
	if os.Getenv("MM_AGY_MODE") == "garbage" {
		var buf [4096]byte
		_, _ = os.Stdin.Read(buf[:])
		os.Stdout.WriteString("not-json-at-all\n")
		os.Exit(1)
	}

	processTurns := 0
	stepSeq := 0
	nextStep := func() int {
		stepSeq++
		return stepSeq
	}

	stepUsage := func() map[string]any {
		return map[string]any{
			"input_tokens":      80,
			"cache_read_tokens": 20,
			"output_tokens":     10,
			"thinking_tokens":   3,
		}
	}
	cumulativeUsage := func(totalTurns int) map[string]any {
		return map[string]any{
			"input_tokens":      80 * totalTurns,
			"cache_read_tokens": 20 * totalTurns,
			"output_tokens":     10 * totalTurns,
			"thinking_tokens":   3 * totalTurns,
		}
	}

	emitInit := func() {
		if processTurns > 1 {
			return
		}
		initObj := map[string]any{
			"conversation_id": sessionID,
		}
		if os.Getenv("MM_AGY_NO_INIT_MODEL") != "1" {
			initObj["model"] = "gemini-3.8-flash-high"
		}
		write(map[string]any{
			"event":           "init",
			"conversation_id": sessionID,
			"init":            initObj,
		})
	}

	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var in struct {
			Event   string `json:"event"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(scan.Bytes(), &in) != nil {
			os.Exit(3)
		}
		if in.Event != "user" {
			continue
		}
		task := in.Message.Content
		appendPromptLog(task)

		if convArg != "" && os.Getenv("MM_CODER_SESSION") == "missing" {
			msg := fmt.Sprintf("conversation %q not found", convArg)
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": convArg,
					"status":          "ERROR",
					"response":        "",
					"error":           msg,
					"num_turns":       0,
					"finished_reason": "error",
				},
			})
			fmt.Fprintln(os.Stderr, "error: "+msg)
			os.Exit(1)
		}
		if os.Getenv("MM_CODER_AUTH") == "missing" {
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "ERROR",
					"response":        "",
					"error":           "authentication required",
					"num_turns":       0,
					"finished_reason": "error",
				},
			})
			fmt.Fprintln(os.Stderr, "error: authentication required")
			os.Exit(1)
		}

		processTurns++
		totalTurns := priorTurns + processTurns
		emitInit()

		userIdx := nextStep()
		write(map[string]any{
			"event": "step_update",
			"step_update": map[string]any{
				"conversation_id": sessionID,
				"step_index":      userIdx,
				"state":           "DONE",
				"step_type":       "user_input",
			},
		})

		switch task {
		case "wait":
			if os.Getenv("MM_AGY_WAIT_DELTA") == "1" {
				respIdx := nextStep()
				write(map[string]any{
					"event": "step_update",
					"step_update": map[string]any{
						"conversation_id": sessionID,
						"step_index":      respIdx,
						"state":           "ACTIVE",
						"step_type":       "agent_response",
						"text_delta":      "working",
					},
				})
			}
			for scan.Scan() {
			}
			return

		case "fail":
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "ERROR",
					"response":        "",
					"error":           "test failure",
					"num_turns":       totalTurns,
				},
			})

		case "interrupt":
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "INTERRUPTED",
					"response":        "",
					"error":           "interrupted",
					"num_turns":       totalTurns,
				},
			})

		case "question":
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "ERROR",
					"response":        "",
					"error":           "Which folder?",
					"num_turns":       totalTurns,
				},
			})

		case "approve":
			toolIdx := nextStep()
			if !bypass {
				write(map[string]any{
					"event": "step_update",
					"step_update": map[string]any{
						"conversation_id": sessionID,
						"step_index":      toolIdx,
						"state":           "ERROR",
						"step_type":       "tool",
						"tool_name":       "run_command",
						"tool_info": map[string]any{
							"name":       "run_command",
							"parameters": map[string]any{"CommandLine": "echo test"},
							"error": map[string]any{
								"type":    "PERMISSION_DENIED",
								"message": "Tool execution denied in headless mode",
							},
						},
					},
				})
				deniedPayload := []any{
					map[string]any{"action": "command", "display_name": "Bash"},
				}
				if os.Getenv("MM_AGY_DENIED_STRINGS") == "1" {
					deniedPayload = []any{"run_command"}
				}
				write(map[string]any{
					"event": "result",
					"result": map[string]any{
						"conversation_id": sessionID,
						"status":          "SUCCESS",
						"response":        "",
						"num_turns":       totalTurns,
						"denied_actions":  deniedPayload,
						"usage":           cumulativeUsage(totalTurns),
					},
				})
				continue
			}
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      toolIdx,
					"state":           "DONE",
					"step_type":       "tool",
					"tool_name":       "run_command",
					"tool_info": map[string]any{
						"name":       "run_command",
						"parameters": map[string]any{"CommandLine": "echo test"},
						"output":     "test\n",
					},
				},
			})
			respIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      respIdx,
					"state":           "ACTIVE",
					"step_type":       "agent_response",
					"text_delta":      "done",
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      respIdx,
					"state":           "DONE",
					"step_type":       "agent_response",
					"usage":           stepUsage(),
				},
			})
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "SUCCESS",
					"response":        "done",
					"num_turns":       totalTurns,
					"usage":           cumulativeUsage(totalTurns),
				},
			})

		case "empty":
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "SUCCESS",
					"response":        "",
					"num_turns":       totalTurns,
					"usage":           cumulativeUsage(totalTurns),
				},
			})

		case "echo-env":
			val := "ovr=" + os.Getenv("OVR_VAR")
			respIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      respIdx,
					"state":           "ACTIVE",
					"step_type":       "agent_response",
					"text_delta":      val,
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      respIdx,
					"state":           "DONE",
					"step_type":       "agent_response",
					"usage":           stepUsage(),
				},
			})
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "SUCCESS",
					"response":        val,
					"num_turns":       totalTurns,
					"usage":           cumulativeUsage(totalTurns),
				},
			})

		case "stream-rich":
			thinkIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      thinkIdx,
					"state":           "ACTIVE",
					"step_type":       "thinking",
					"thinking_delta":  "Checking repo",
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      thinkIdx,
					"state":           "DONE",
					"step_type":       "thinking",
				},
			})

			msg1Idx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      msg1Idx,
					"state":           "ACTIVE",
					"step_type":       "agent_response",
					"text_delta":      "First part.",
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      msg1Idx,
					"state":           "DONE",
					"step_type":       "agent_response",
					"usage":           map[string]any{"input_tokens": 40, "cache_read_tokens": 10, "output_tokens": 5},
				},
			})

			planToolIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      planToolIdx,
					"state":           "DONE",
					"step_type":       "tool",
					"tool_name":       "update_steps",
					"tool_info": map[string]any{
						"name": "update_steps",
						"parameters": map[string]any{
							"steps": []any{
								map[string]any{"title": "Inspect files", "status": "in_progress"},
							},
						},
					},
				},
			})

			cmdIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      cmdIdx,
					"state":           "ACTIVE",
					"step_type":       "tool",
					"tool_name":       "run_command",
					"tool_info": map[string]any{
						"name":       "run_command",
						"parameters": map[string]any{"CommandLine": "ls -la"},
					},
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      cmdIdx,
					"state":           "DONE",
					"step_type":       "tool",
					"tool_name":       "run_command",
					"tool_info": map[string]any{
						"name":       "run_command",
						"parameters": map[string]any{"CommandLine": "ls -la"},
						"output":     "main.go",
					},
				},
			})

			// Sub-agent step_update carrying its own conversation_id and text must neither hijack
			// the parent session ID nor leak into top-level text output.
			subIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": "subagent-conv-99",
					"step_index":      subIdx,
					"state":           "ACTIVE",
					"step_type":       "agent_response",
					"text_delta":      "SUBAGENT_SECRET",
					"subagent_info":   map[string]any{"conversation_id": "subagent-conv-99"},
				},
			})

			msg2Idx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      msg2Idx,
					"state":           "ACTIVE",
					"step_type":       "agent_response",
					"text_delta":      "Second part.",
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      msg2Idx,
					"state":           "DONE",
					"step_type":       "agent_response",
					"usage":           map[string]any{"input_tokens": 40, "cache_read_tokens": 10, "output_tokens": 5},
				},
			})

			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "SUCCESS",
					"response":        "Second part.",
					"num_turns":       totalTurns,
					"usage":           cumulativeUsage(totalTurns),
				},
			})

		default:
			cmdIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      cmdIdx,
					"state":           "ACTIVE",
					"step_type":       "tool",
					"tool_name":       "run_command",
					"tool_info": map[string]any{
						"name":       "run_command",
						"parameters": map[string]any{"CommandLine": "ls -la"},
					},
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      cmdIdx,
					"state":           "DONE",
					"step_type":       "tool",
					"tool_name":       "run_command",
					"tool_info": map[string]any{
						"name":       "run_command",
						"parameters": map[string]any{"CommandLine": "ls -la"},
						"output":     "total 0",
					},
				},
			})
			respIdx := nextStep()
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      respIdx,
					"state":           "ACTIVE",
					"step_type":       "agent_response",
					"text_delta":      "done",
				},
			})
			write(map[string]any{
				"event": "step_update",
				"step_update": map[string]any{
					"conversation_id": sessionID,
					"step_index":      respIdx,
					"state":           "DONE",
					"step_type":       "agent_response",
					"usage":           stepUsage(),
				},
			})
			write(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": sessionID,
					"status":          "SUCCESS",
					"response":        "done",
					"num_turns":       totalTurns,
					"usage":           cumulativeUsage(totalTurns),
				},
			})
		}
	}
}

func agyStarts(t *testing.T, logPath string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", logPath, err)
	}
	var out [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatalf("Unmarshal(%q): %v", line, err)
		}
		out = append(out, args)
	}
	return out
}

func TestAgyStreamCLIArgsAndResumeUsage(t *testing.T) {
	var sessions Sessions
	defer sessions.Close()

	logPath := filepath.Join(t.TempDir(), "agy-args.jsonl")
	req := fakeRequest(t, "agy", "ok")
	req.BypassApprovals = false
	req.Env = append(slices.Clone(req.Env), "MM_AGY_LOG="+logPath, "MM_AGY_NO_INIT_MODEL=1")

	var runs []coderusage.Run
	req.Report = func(r coderusage.Run, _ *coderusage.Quota) {
		runs = append(runs, r)
	}

	// Turn 1: non-bypassed stream-json omits -p, --model, --settings, and --dangerously-skip-permissions.
	out, err := sessions.Run(context.Background(), "agy-args", req)
	if err != nil || out != "done" {
		t.Fatalf("turn 1: out=%q err=%v", out, err)
	}

	// Turn 2: toggling BypassApprovals restarts with --conversation s1 and --dangerously-skip-permissions,
	// and usage comes from per-step DONE step_update frames (100) rather than cumulative result.usage (300).
	req.BypassApprovals = true
	out, err = sessions.Run(context.Background(), "agy-args", req)
	if err != nil || out != "done" {
		t.Fatalf("turn 2: out=%q err=%v", out, err)
	}

	starts := agyStarts(t, logPath)
	if len(starts) != 2 {
		t.Fatalf("starts = %v, want 2 launches", starts)
	}
	wantFirst := []string{"--input-format", "stream-json", "--output-format", "stream-json"}
	if !slices.Equal(starts[0], wantFirst) {
		t.Fatalf("first launch args = %v, want %v", starts[0], wantFirst)
	}
	wantSecond := []string{"--input-format", "stream-json", "--output-format", "stream-json", "--conversation", "s1", "--dangerously-skip-permissions"}
	if !slices.Equal(starts[1], wantSecond) {
		t.Fatalf("second launch args = %v, want %v", starts[1], wantSecond)
	}
	for i, args := range starts {
		for _, forbidden := range []string{"-p", "--model", "--settings"} {
			if slices.Contains(args, forbidden) {
				t.Fatalf("launch %d unexpectedly passed %s: %v", i, forbidden, args)
			}
		}
	}

	if len(runs) != 2 {
		t.Fatalf("runs = %+v, want 2", runs)
	}
	for i, r := range runs {
		if len(r.Models) != 1 {
			t.Fatalf("run %d models = %+v, want 1 model", i, r.Models)
		}
		if r.Models[0].Model != "agy" {
			t.Fatalf("run %d model = %q, want default %q when init.model is omitted", i, r.Models[0].Model, "agy")
		}
		if r.Models[0].InputTokens != 100 || r.Models[0].CachedInputTokens != 20 || r.Models[0].OutputTokens != 10 || r.Models[0].ReasoningTokens != 3 {
			t.Fatalf("run %d usage = %+v, want per-turn step usage (100/20/10/3)", i, r.Models[0])
		}
	}
}

func TestAgyStreamDeniedActionsAndAuthPrompt(t *testing.T) {
	t.Run("denied_actions objects surface clear headless error", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "approve")
		req.BypassApprovals = false
		_, err := sessions.Run(context.Background(), "agy-denied-obj", req)
		if err == nil || !strings.Contains(err.Error(), "Bash (command)") || !strings.Contains(err.Error(), "tools.coder.bypass_approvals.agy") {
			t.Fatalf("err = %v, want actionable denied_actions error", err)
		}
	})

	t.Run("denied_actions plain strings surface clear headless error", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "approve")
		req.BypassApprovals = false
		req.Env = append(slices.Clone(req.Env), "MM_AGY_DENIED_STRINGS=1")
		_, err := sessions.Run(context.Background(), "agy-denied-str", req)
		if err == nil || !strings.Contains(err.Error(), "run_command") || !strings.Contains(err.Error(), "settings.json") {
			t.Fatalf("err = %v, want actionable denied_actions error", err)
		}
	})

	t.Run("blocking stderr OAuth prompt aborts immediately without waiting 30s", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "ok")
		req.SessionID = "unconfirmed-oauth-seed"
		req.Env = append(slices.Clone(req.Env), "MM_CODER_AUTH=prompt")
		var run coderusage.Run
		var reported []string
		req.Report = func(r coderusage.Run, _ *coderusage.Quota) { run = r }
		req.Session = func(id string) { reported = append(reported, id) }

		start := time.Now()
		_, err := sessions.Run(context.Background(), "agy-auth-prompt", req)
		elapsed := time.Since(start)
		if err == nil || err.Error() != agySignIn || !run.NotSignedIn {
			t.Fatalf("err=%v run=%+v, want %q and NotSignedIn=true", err, run, agySignIn)
		}
		if elapsed > 3*time.Second {
			t.Fatalf("stderr auth prompt took %v, want immediate abort", elapsed)
		}
		if len(reported) != 0 || sessions.SessionID("agy-auth-prompt", "agy") != "" {
			t.Fatalf("unconfirmed seed leaked on auth prompt: reported=%v stored=%q", reported, sessions.SessionID("agy-auth-prompt", "agy"))
		}
	})
}

func TestAgyStreamEdgeCasesAndRetainedACP(t *testing.T) {
	t.Run("cold-start abnormal crash does not resubmit task or confirm seed", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		logPath := filepath.Join(t.TempDir(), "agy-crash.jsonl")
		req := fakeRequest(t, "agy", "ok")
		req.SessionID = "seed-crash-17"
		req.Env = append(slices.Clone(req.Env), "MM_AGY_LOG="+logPath, "MM_AGY_MODE=crash17")
		var reported []string
		req.Session = func(id string) { reported = append(reported, id) }
		if _, err := sessions.Run(context.Background(), "agy-crash", req); err == nil {
			t.Fatal("expected error from exit 17")
		}
		starts := agyStarts(t, logPath)
		if len(starts) != 1 {
			t.Fatalf("process launched %d times (%v), want 1", len(starts), starts)
		}
		if len(reported) != 0 || sessions.SessionID("agy-crash", "agy") != "" {
			t.Fatalf("crash confirmed seed: reported=%v stored=%q", reported, sessions.SessionID("agy-crash", "agy"))
		}
	})

	t.Run("garbage stdout does not confirm candidate SessionID", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "ok")
		req.SessionID = "garbage-seed"
		req.Env = append(slices.Clone(req.Env), "MM_AGY_MODE=garbage")
		var reported []string
		req.Session = func(id string) { reported = append(reported, id) }
		if _, err := sessions.Run(context.Background(), "agy-garbage", req); err == nil {
			t.Fatal("expected error from garbage output")
		}
		if len(reported) != 0 || sessions.SessionID("agy-garbage", "agy") != "" {
			t.Fatalf("garbage output confirmed seed: reported=%v stored=%q", reported, sessions.SessionID("agy-garbage", "agy"))
		}
	})

	t.Run("subagent step_update neither hijacks session ID nor leaks text", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "stream-rich")
		var topText, subText strings.Builder
		var reported []string
		req.Session = func(id string) { reported = append(reported, id) }
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				if ev.Subagent {
					subText.WriteString(ev.Text)
				} else {
					topText.WriteString(ev.Text)
				}
			}
		}
		out, err := sessions.Run(context.Background(), "agy-sub-isolation", req)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if strings.Contains(out, "SUBAGENT_SECRET") || strings.Contains(topText.String(), "SUBAGENT_SECRET") {
			t.Fatalf("subagent text leaked into top-level output=%q deltas=%q", out, topText.String())
		}
		if subText.String() != "SUBAGENT_SECRET" {
			t.Fatalf("subagent text_delta = %q, want SUBAGENT_SECRET", subText.String())
		}
		for _, id := range reported {
			if id != "s1" {
				t.Fatalf("reported session ID %q != s1 (all=%v)", id, reported)
			}
		}
		if stored := sessions.SessionID("agy-sub-isolation", "agy"); stored != "s1" {
			t.Fatalf("SessionID() = %q, want s1", stored)
		}
	})

	t.Run("no-text reply returns and streams agyNoTextReply", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "empty")
		var deltas strings.Builder
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				deltas.WriteString(ev.Text)
			}
		}
		out, err := sessions.Run(context.Background(), "agy-empty", req)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != agyNoTextReply || deltas.String() != agyNoTextReply {
			t.Fatalf("out=%q deltas=%q, want %q", out, deltas.String(), agyNoTextReply)
		}
	})

	t.Run("retained agyACP path runs ACP and restarts cleanly when toggled", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()

		var pids []int
		req := fakeRequest(t, "agy", "ok")
		req.Process = func(pid int) { pids = append(pids, pid) }
		out, err := sessions.Run(context.Background(), "agy-toggle", req)
		if err != nil || out != "done" {
			t.Fatalf("stream turn: out=%q err=%v", out, err)
		}

		// Switch to retained ACP path on the same scope: must restart process and ask via ACP.
		acpReq := req
		acpReq.agyACP = true
		acpReq.Task = "approve"
		acpReq.BypassApprovals = false
		acpReq.CanAsk = true
		asked := 0
		acpReq.Ask = func(context.Context, Question) (Answer, error) {
			asked++
			return Answer{Option: 0}, nil
		}
		out, err = sessions.Run(context.Background(), "agy-toggle", acpReq)
		if err != nil || out != "done" {
			t.Fatalf("acp turn: out=%q err=%v", out, err)
		}
		if asked != 1 {
			t.Fatalf("asked = %d, want 1 via ACP session/request_permission", asked)
		}
		if len(pids) != 2 || pids[0] == pids[1] {
			t.Fatalf("pids = %v, want 2 distinct processes across stream -> ACP toggle", pids)
		}

		// Ensure cancelled context still unwinds cleanly.
		cancelCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := sessions.Run(cancelCtx, "agy-toggle", acpReq); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled ACP err = %v, want context.Canceled", err)
		}
	})
}
