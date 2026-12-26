package codersessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
)

func TestParagraphSeparatorCases(t *testing.T) {
	tests := []struct {
		name string
		prev string
		next string
		want string
	}{
		{"empty prev", "", "next", ""},
		{"empty next", "prev", "", ""},
		{"no newline", "First part.", "Second part.", "\n\n"},
		{"prev ends single nl", "First part.\n", "Second part.", "\n"},
		{"next starts single nl", "First part.", "\nSecond part.", "\n"},
		{"both single nl", "First part.\n", "\nSecond part.", ""},
		{"prev ends double nl", "First part.\n\n", "Second part.", ""},
		{"next starts double nl", "First part.", "\n\nSecond part.", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := paragraphSeparator(tc.prev, tc.next); got != tc.want {
				t.Fatalf("paragraphSeparator(%q, %q) = %q, want %q", tc.prev, tc.next, got, tc.want)
			}
		})
	}
}

func TestStreamEventsAndParagraphParityAllBackends(t *testing.T) {
	for _, backend := range []string{"claude", "codex", "agy", "grok"} {
		t.Run(backend, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()

			req := fakeRequest(t, backend, "stream-rich")
			var events []Event
			var sessionID string
			req.Stream = func(ev Event) {
				events = append(events, ev)
			}
			req.Session = func(id string) {
				sessionID = id
			}

			out, err := sessions.Run(context.Background(), "topic-1", req)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			const wantOutput = "First part.\n\nSecond part."
			if out != wantOutput {
				t.Fatalf("output = %q, want %q", out, wantOutput)
			}
			if sessionID == "" {
				t.Fatal("expected active session ID to be surfaced")
			}

			var topText strings.Builder
			var thinking strings.Builder
			var toolCalls, toolResults, plans []Event
			var subagentEvents []Event
			for _, ev := range events {
				if ev.Subagent {
					subagentEvents = append(subagentEvents, ev)
					continue
				}
				switch ev.Kind {
				case EventTextDelta:
					topText.WriteString(ev.Text)
				case EventThinkingDelta:
					thinking.WriteString(ev.Text)
				case EventToolCall:
					toolCalls = append(toolCalls, ev)
				case EventToolResult:
					toolResults = append(toolResults, ev)
				case EventPlan:
					plans = append(plans, ev)
				}
			}

			if topText.String() != out {
				t.Fatalf("concatenated top-level text_delta = %q, want output %q", topText.String(), out)
			}
			if thinking.String() != "Checking repo" {
				t.Fatalf("thinking_delta = %q, want %q", thinking.String(), "Checking repo")
			}
			if len(toolCalls) == 0 {
				t.Fatal("expected at least one tool_call event")
			}
			if len(toolResults) == 0 {
				t.Fatal("expected at least one tool_result event")
			}
			if backend != "claude" {
				if len(plans) == 0 || len(plans[0].Plan) == 0 || plans[0].Plan[0].Step != "Inspect files" {
					t.Fatalf("plan events = %+v, want Inspect files step", plans)
				}
			}
			if backend == "claude" {
				if strings.Contains(topText.String(), "SUBAGENT_SECRET") || strings.Contains(out, "SUBAGENT_SECRET") {
					t.Fatalf("sub-agent text leaked into top-level reply: top=%q out=%q", topText.String(), out)
				}
				var sawSubText, sawSubThinking bool
				for _, ev := range subagentEvents {
					if ev.ParentToolUseID != "toolu_sub" || !ev.Subagent {
						t.Fatalf("unexpected sub-agent event metadata: %+v", ev)
					}
					if ev.Kind == EventTextDelta && ev.Text == "SUBAGENT_SECRET" {
						sawSubText = true
					}
					if ev.Kind == EventThinkingDelta && ev.Text == "sub thought" {
						sawSubThinking = true
					}
				}
				if !sawSubText || !sawSubThinking {
					t.Fatalf("missing tagged sub-agent events: %+v", subagentEvents)
				}
				var sawErrorResult bool
				for _, ev := range toolResults {
					if ev.ID == "toolu_sub" && ev.IsError && ev.Output == "sub failed" {
						sawErrorResult = true
					}
				}
				if !sawErrorResult {
					t.Fatalf("missing failed tool_result for toolu_sub: %+v", toolResults)
				}
			}
		})
	}
}

func TestStreamNilPreservesCompactClaudeReply(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "claude", "stream-rich")
		var notes []string
		req.Note = func(text string) { notes = append(notes, text) }
		// Stream == nil keeps the compact last-message reply semantics.
		out, err := sessions.Run(context.Background(), "run", req)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "Second part." {
			t.Fatalf("output = %q, want %q", out, "Second part.")
		}
		if len(notes) == 0 || notes[0] != "First part." {
			t.Fatalf("notes = %q, want First part. note", notes)
		}
	})

	t.Run("agy preserves non-streaming AB join", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "agy", "stream-rich")
		var notes []string
		req.Note = func(text string) { notes = append(notes, text) }
		out, err := sessions.Run(context.Background(), "run-agy", req)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "First part.Second part." {
			t.Fatalf("output = %q, want %q", out, "First part.Second part.")
		}
		if len(notes) == 0 || notes[0] != "First part." {
			t.Fatalf("notes = %q, want First part. note", notes)
		}
	})

	t.Run("grok preserves non-streaming gap join", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req := fakeRequest(t, "grok", "newline-gap")
		out, err := sessions.Run(context.Background(), "run-grok", req)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "First\n\n\nSecond" {
			t.Fatalf("non-streaming output = %q, want %q", out, "First\n\n\nSecond")
		}

		var deltas strings.Builder
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				deltas.WriteString(ev.Text)
			}
		}
		streamOut, err := sessions.Run(context.Background(), "run-grok-stream", req)
		if err != nil {
			t.Fatalf("streaming Run() error = %v", err)
		}
		if streamOut != "First\n\nSecond" || deltas.String() != streamOut {
			t.Fatalf("streaming output=%q deltas=%q, want First\\n\\nSecond", streamOut, deltas.String())
		}
	})
}

func TestColdStartSessionIDResumeAndFallback(t *testing.T) {
	for _, backend := range []string{"claude", "codex", "agy", "grok"} {
		t.Run(backend+"/resume", func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "ok")
			req.SessionID = "saved-session-42"
			logPath := filepath.Join(t.TempDir(), "claude.jsonl")
			if backend == "claude" {
				req.Env = append(slices.Clone(req.Env), "MM_CLAUDE_LOG="+logPath)
			}
			var gotID string
			req.Session = func(id string) { gotID = id }
			out, err := sessions.Run(context.Background(), "topic-resume", req)
			if err != nil || out != "done" {
				t.Fatalf("out=%q err=%v", out, err)
			}
			if gotID != "saved-session-42" {
				t.Fatalf("surfaced session id = %q, want saved-session-42", gotID)
			}
			if stored := sessions.SessionID("topic-resume", backend); stored != "saved-session-42" {
				t.Fatalf("SessionID() = %q, want saved-session-42", stored)
			}
			if backend == "claude" {
				starts := claudeStarts(t, logPath)
				if len(starts) != 1 || flagValue(starts[0], "--resume") != "saved-session-42" {
					t.Fatalf("claude starts = %v, want --resume saved-session-42", starts)
				}
			}
		})

		t.Run(backend+"/missing-fallback", func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "ok")
			req.SessionID = "gone-session-99"
			logPath := filepath.Join(t.TempDir(), "claude.jsonl")
			req.Env = append(slices.Clone(req.Env),
				"MM_CODER_SESSION=missing",
				"MM_CODER_FRESH_ID=fresh-session-1",
				"MM_CLAUDE_SESSION=missing",
				"MM_CLAUDE_LOG="+logPath,
			)
			var gotID string
			req.Session = func(id string) { gotID = id }
			out, err := sessions.Run(context.Background(), "topic-fallback", req)
			if err != nil || out != "done" {
				t.Fatalf("out=%q err=%v", out, err)
			}
			if gotID == "" || gotID == "gone-session-99" {
				t.Fatalf("surfaced session id = %q, want fresh non-empty session id", gotID)
			}
			if backend != "claude" && gotID != "fresh-session-1" {
				t.Fatalf("surfaced session id = %q, want fresh-session-1", gotID)
			}
			if backend == "claude" {
				starts := claudeStarts(t, logPath)
				if len(starts) != 2 || flagValue(starts[0], "--resume") != "gone-session-99" || flagValue(starts[1], "--session-id") != gotID {
					t.Fatalf("claude starts = %v, gotID=%q", starts, gotID)
				}
			}
		})
	}
}

func TestGracefulMidTurnInterrupt(t *testing.T) {
	origGrace := cancelGraceWindow
	cancelGraceWindow = 250 * time.Millisecond
	t.Cleanup(func() { cancelGraceWindow = origGrace })

	// Settled cancel keeps warm RPC process alive for codex, retained agy-acp, and grok.
	for _, name := range []string{"codex", "agy-acp", "grok"} {
		t.Run(name+"/settled-keeps-warm", func(t *testing.T) {
			backend := name
			useAgyACP := false
			if name == "agy-acp" {
				backend = "agy"
				useAgyACP = true
			}
			var sessions Sessions
			defer sessions.Close()
			task := "wait-settle"
			if backend == "grok" {
				task = "wait"
			}
			req := fakeRequest(t, backend, task)
			req.agyACP = useAgyACP
			started := make(chan int, 1)
			req.Process = func(pid int) {
				select {
				case started <- pid:
				default:
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := sessions.Run(ctx, "topic-warm", req)
				done <- err
			}()
			firstPID := <-started
			time.Sleep(40 * time.Millisecond)
			cancel()
			select {
			case err := <-done:
				if err != context.Canceled {
					t.Fatalf("err = %v, want context.Canceled", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancelled turn did not return")
			}

			var secondPID int
			req.Task = "ok"
			req.Process = func(pid int) { secondPID = pid }
			out, err := sessions.Run(context.Background(), "topic-warm", req)
			if err != nil || out != "done" {
				t.Fatalf("second turn: out=%q err=%v", out, err)
			}
			if secondPID != firstPID {
				t.Fatalf("secondPID = %d, want warm firstPID = %d", secondPID, firstPID)
			}
			sessions.Close()
			assertProcessReaped(t, firstPID)
		})
	}

	// Unsettled cancel reaps hung process and starts a fresh process on next turn.
	for _, name := range []string{"codex", "agy", "agy-acp", "grok"} {
		t.Run(name+"/unsettled-reaps", func(t *testing.T) {
			backend := name
			useAgyACP := false
			if name == "agy-acp" {
				backend = "agy"
				useAgyACP = true
			}
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "wait")
			req.agyACP = useAgyACP
			if backend == "grok" {
				req.Env = append(slices.Clone(req.Env), "MM_GROK_IGNORE_CANCEL=1")
			}
			started := make(chan int, 1)
			req.Process = func(pid int) {
				select {
				case started <- pid:
				default:
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := sessions.Run(ctx, "topic-reap", req)
				done <- err
			}()
			firstPID := <-started
			time.Sleep(40 * time.Millisecond)
			cancel()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("expected cancellation error")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("unsettled cancelled turn did not return")
			}
			assertProcessReaped(t, firstPID)

			var secondPID int
			req.Task = "ok"
			req.Process = func(pid int) { secondPID = pid }
			out, err := sessions.Run(context.Background(), "topic-reap", req)
			if err != nil || out != "done" {
				t.Fatalf("next turn after reap: out=%q err=%v", out, err)
			}
			if secondPID == firstPID {
				t.Fatalf("expected fresh process after reap, still got %d", secondPID)
			}
			sessions.Close()
			assertProcessReaped(t, secondPID)
		})
	}

	// Claude closes on cancel and reopens with --resume on the next turn.
	t.Run("claude/cancel-reopens-resume", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req, logPath := claudeRequest(t, "wait")
		var firstPID int
		ready := make(chan struct{}, 1)
		req.Process = func(pid int) { firstPID = pid }
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := sessions.Run(ctx, "topic-claude", req)
			done <- err
		}()
		<-ready
		cancel()
		if err := <-done; err != context.Canceled {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		assertProcessReaped(t, firstPID)

		var secondPID int
		req.Task = "ok"
		req.Process = func(pid int) { secondPID = pid }
		out, err := sessions.Run(context.Background(), "topic-claude", req)
		if err != nil || out != "done" {
			t.Fatalf("next turn: out=%q err=%v", out, err)
		}
		if secondPID == firstPID {
			t.Fatalf("expected new claude process after cancel, got %d", secondPID)
		}
		starts := claudeStarts(t, logPath)
		if len(starts) != 2 || flagValue(starts[1], "--resume") != flagValue(starts[0], "--session-id") {
			t.Fatalf("starts = %v", starts)
		}
		sessions.Close()
		assertProcessReaped(t, secondPID)
	})

	// Antigravity stream-json closes on cancel and reopens with --conversation on the next turn.
	t.Run("agy/cancel-reopens-conversation", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		logPath := filepath.Join(t.TempDir(), "agy-cancel.jsonl")
		req := fakeRequest(t, "agy", "wait")
		req.Env = append(slices.Clone(req.Env), "MM_AGY_LOG="+logPath, "MM_AGY_WAIT_DELTA=1")
		var firstPID int
		ready := make(chan struct{}, 1)
		req.Process = func(pid int) { firstPID = pid }
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := sessions.Run(ctx, "topic-agy-cancel", req)
			done <- err
		}()
		<-ready
		cancel()
		if err := <-done; err != context.Canceled {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		assertProcessReaped(t, firstPID)

		var secondPID int
		req.Task = "ok"
		req.Stream = nil
		req.Process = func(pid int) { secondPID = pid }
		out, err := sessions.Run(context.Background(), "topic-agy-cancel", req)
		if err != nil || out != "done" {
			t.Fatalf("next turn: out=%q err=%v", out, err)
		}
		if secondPID == firstPID {
			t.Fatalf("expected new agy process after cancel, got %d", secondPID)
		}
		starts := agyStarts(t, logPath)
		if len(starts) != 2 || flagValue(starts[1], "--conversation") != "s1" {
			t.Fatalf("starts = %v, want second launch with --conversation s1", starts)
		}
		sessions.Close()
		assertProcessReaped(t, secondPID)
	})
}

func assertProcessReaped(t *testing.T, pid int) {
	t.Helper()
	if runtime.GOOS != "linux" {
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

func TestTextStreamReconcile(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(*textStream, Request)
		finalText  string
		wantBuf    string
		wantDeltas []string
	}{
		{
			name:       "result-only emits text_delta",
			finalText:  "perm:allow",
			wantBuf:    "perm:allow",
			wantDeltas: []string{"perm:allow"},
		},
		{
			name: "exact match does not duplicate",
			setup: func(ts *textStream, req Request) {
				ts.write(req, "Hello world.")
			},
			finalText:  "Hello world.",
			wantBuf:    "Hello world.",
			wantDeltas: []string{"Hello world."},
		},
		{
			name: "multi-turn last block does not duplicate",
			setup: func(ts *textStream, req Request) {
				ts.write(req, "First part.")
				ts.onTool()
				ts.write(req, "Second part.")
			},
			finalText:  "Second part.",
			wantBuf:    "First part.\n\nSecond part.",
			wantDeltas: []string{"First part.", "\n\n", "Second part."},
		},
		{
			name: "partial delta extended by result emits suffix only",
			setup: func(ts *textStream, req Request) {
				ts.write(req, "Hello ")
			},
			finalText:  "Hello world.",
			wantBuf:    "Hello world.",
			wantDeltas: []string{"Hello ", "world."},
		},
		{
			name: "multi-turn partial delta extended by result emits suffix only",
			setup: func(ts *textStream, req Request) {
				ts.write(req, "First part.")
				ts.onTool()
				ts.write(req, "Hello ")
			},
			finalText:  "Hello world.",
			wantBuf:    "First part.\n\nHello world.",
			wantDeltas: []string{"First part.", "\n\n", "Hello ", "world."},
		},
		{
			name: "pre-approval text plus distinct result emits paragraph break and result",
			setup: func(ts *textStream, req Request) {
				ts.write(req, "I will run it.")
				ts.onTool()
			},
			finalText:  "perm:allow",
			wantBuf:    "I will run it.\n\nperm:allow",
			wantDeltas: []string{"I will run it.", "\n\n", "perm:allow"},
		},
		{
			name: "short trailing substring is not falsely treated as already streamed",
			setup: func(ts *textStream, req Request) {
				ts.write(req, "I will run it.")
			},
			finalText:  "it.",
			wantBuf:    "I will run it.\n\nit.",
			wantDeltas: []string{"I will run it.", "\n\n", "it."},
		},
		{
			name: "post-tool result sharing prefix with pre-tool text preserves paragraph boundary",
			setup: func(ts *textStream, req Request) {
				ts.write(req, "Checking")
				ts.onTool()
			},
			finalText:  "Checking complete.",
			wantBuf:    "Checking\n\nChecking complete.",
			wantDeltas: []string{"Checking", "\n\n", "Checking complete."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var deltas []string
			req := Request{
				Stream: func(ev Event) {
					if ev.Kind == EventTextDelta {
						deltas = append(deltas, ev.Text)
					}
				},
			}
			var ts textStream
			if tc.setup != nil {
				tc.setup(&ts, req)
			}
			ts.reconcile(req, tc.finalText)
			if got := ts.buf.String(); got != tc.wantBuf {
				t.Fatalf("buf = %q, want %q", got, tc.wantBuf)
			}
			if !slices.Equal(deltas, tc.wantDeltas) {
				t.Fatalf("deltas = %q, want %q", deltas, tc.wantDeltas)
			}
		})
	}
}

func TestClaudeStreamReconcilesResult(t *testing.T) {
	t.Run("result-only emits text_delta", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req, _ := claudeRequest(t, "result-only")
		var deltas strings.Builder
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				deltas.WriteString(ev.Text)
			}
		}
		out, err := sessions.Run(context.Background(), "claude-result-only", req)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if out != "only-from-result" {
			t.Fatalf("output = %q, want %q", out, "only-from-result")
		}
		if deltas.String() != out {
			t.Fatalf("streamed text_delta = %q, want %q", deltas.String(), out)
		}
	})

	t.Run("pre-approval text plus approval result reconciles without discarding result", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req, _ := claudeRequest(t, "permission")
		req.CanAsk = true
		req.BypassApprovals = false
		req.Ask = func(context.Context, Question) (Answer, error) {
			return Answer{Option: 0}, nil
		}
		var deltas strings.Builder
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				deltas.WriteString(ev.Text)
			}
		}
		out, err := sessions.Run(context.Background(), "claude-perm-stream", req)
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		const want = "I will run it.\n\nran echo test"
		if out != want {
			t.Fatalf("output = %q, want %q", out, want)
		}
		if deltas.String() != want {
			t.Fatalf("streamed text_delta = %q, want %q", deltas.String(), want)
		}
	})

	t.Run("failed result does not emit error text as text_delta or output", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()
		req, _ := claudeRequest(t, "fail")
		var deltas strings.Builder
		req.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				deltas.WriteString(ev.Text)
			}
		}
		out, err := sessions.Run(context.Background(), "claude-fail-stream", req)
		if err == nil || !strings.Contains(err.Error(), "API Error: overloaded") {
			t.Fatalf("err = %v, want claude failure", err)
		}
		if deltas.Len() != 0 {
			t.Fatalf("unexpected text_delta on error: %q", deltas.String())
		}
		if out != "" {
			t.Fatalf("output on failed turn = %q, want empty string matching streamed deltas", out)
		}

		// Non-streaming failed turn also must not return error text as Output.
		nonStreamReq, _ := claudeRequest(t, "fail")
		nonStreamOut, nonStreamErr := sessions.Run(context.Background(), "claude-fail-nostream", nonStreamReq)
		if nonStreamErr == nil || !strings.Contains(nonStreamErr.Error(), "API Error: overloaded") {
			t.Fatalf("non-stream err = %v, want claude failure", nonStreamErr)
		}
		if nonStreamOut != "" {
			t.Fatalf("non-stream output on failed turn = %q, want empty", nonStreamOut)
		}

		// Assistant text emitted before a failed result stays in output/deltas, without appending error text.
		afterReq, _ := claudeRequest(t, "fail-after-text")
		var afterDeltas strings.Builder
		afterReq.Stream = func(ev Event) {
			if ev.Kind == EventTextDelta {
				afterDeltas.WriteString(ev.Text)
			}
		}
		afterOut, afterErr := sessions.Run(context.Background(), "claude-fail-after-text", afterReq)
		if afterErr == nil || !strings.Contains(afterErr.Error(), "API Error: overloaded") {
			t.Fatalf("after-text err = %v, want claude failure", afterErr)
		}
		if afterOut != "Partial progress." || afterDeltas.String() != "Partial progress." {
			t.Fatalf("after-text out=%q deltas=%q, want both %q", afterOut, afterDeltas.String(), "Partial progress.")
		}
	})

	for _, task := range []string{"partial-stream-full-assistant", "partial-delta-full-assistant"} {
		t.Run(task, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req, _ := claudeRequest(t, task)
			var deltas strings.Builder
			req.Stream = func(ev Event) {
				if ev.Kind == EventTextDelta {
					deltas.WriteString(ev.Text)
				}
			}
			out, err := sessions.Run(context.Background(), "claude-"+task, req)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if out != "Hello world." || deltas.String() != "Hello world." {
				t.Fatalf("out=%q deltas=%q, want Hello world.", out, deltas.String())
			}
		})
	}

	t.Run("no-text fallback streams matching text_delta for claude and grok", func(t *testing.T) {
		for _, tc := range []struct {
			backend string
			want    string
		}{
			{"claude", claudeNoTextReply},
			{"grok", grokNoTextReply},
		} {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, tc.backend, "empty")
			var deltas strings.Builder
			req.Stream = func(ev Event) {
				if ev.Kind == EventTextDelta {
					deltas.WriteString(ev.Text)
				}
			}
			out, err := sessions.Run(context.Background(), "empty-"+tc.backend, req)
			if err != nil {
				t.Fatalf("%s Run() error = %v", tc.backend, err)
			}
			if out != tc.want || deltas.String() != tc.want {
				t.Fatalf("%s out=%q deltas=%q, want %q", tc.backend, out, deltas.String(), tc.want)
			}
		}
	})
}

func TestCodexResumeFailureFallbackResetsUsageState(t *testing.T) {
	t.Run("protocol fallback usage not dropped against dead thread total", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()

		req := fakeRequest(t, "codex", "ok")
		var reports []coderusage.Run
		var sessionID string
		req.Report = func(r coderusage.Run, _ *coderusage.Quota) {
			reports = append(reports, r)
		}
		req.Session = func(id string) {
			sessionID = id
		}

		// Two turns on the first thread advance s.tokenTotal to 220 and set s.protocolUsage=true.
		for i := 0; i < 2; i++ {
			if out, err := sessions.Run(context.Background(), "codex-fallback", req); err != nil || out != "done" {
				t.Fatalf("turn %d: out=%q err=%v", i+1, out, err)
			}
		}
		if len(reports) != 2 || len(reports[1].Models) != 1 || reports[1].Models[0].InputTokens != 100 {
			t.Fatalf("initial reports = %+v", reports)
		}

		// Trigger a restart where thread/resume fails and Codex falls back to a fresh thread whose
		// turn 1 totalTokens (110) is smaller than the dead thread's s.tokenTotal (220).
		nextReq := req
		nextReq.Env = append(slices.Clone(req.Env),
			"MM_CODER_SESSION=missing",
			"MM_CODER_FRESH_ID=fresh-thread-2",
		)
		if out, err := sessions.Run(context.Background(), "codex-fallback", nextReq); err != nil || out != "done" {
			t.Fatalf("fallback turn: out=%q err=%v", out, err)
		}
		if sessionID != "fresh-thread-2" {
			t.Fatalf("sessionID = %q, want fresh-thread-2", sessionID)
		}
		if len(reports) != 3 || len(reports[2].Models) != 1 || reports[2].Models[0].InputTokens != 100 || reports[2].Models[0].OutputTokens != 10 {
			t.Fatalf("fallback report = %+v, want fresh thread usage (input=100, output=10)", reports[2])
		}
	})

	t.Run("rollout usage reader resets to fresh thread rollout", func(t *testing.T) {
		var sessions Sessions
		defer sessions.Close()

		codexHome := t.TempDir()
		sessionsDir := filepath.Join(codexHome, "sessions", "2026", "01", "01")
		if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		oldRollout := filepath.Join(sessionsDir, "rollout-2026-01-01T00-00-00-s1.jsonl")
		oldLines := `{"type":"turn_context","payload":{"model":"gpt-old"}}` + "\n" +
			`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":500,"output_tokens":50},"last_token_usage":{"input_tokens":500,"output_tokens":50}}}}` + "\n"
		if err := os.WriteFile(oldRollout, []byte(oldLines), 0o600); err != nil {
			t.Fatal(err)
		}

		req := Request{
			Backend:         "codex",
			Command:         os.Args[0],
			Env:             append(os.Environ(), "MM_CODER_TEST_SERVER=1", "CODEX_HOME="+codexHome),
			CWD:             t.TempDir(),
			Task:            "ok",
			BypassApprovals: true,
		}
		var reports []coderusage.Run
		req.Report = func(r coderusage.Run, _ *coderusage.Quota) {
			reports = append(reports, r)
		}
		if out, err := sessions.Run(context.Background(), "codex-rollout-fallback", req); err != nil || out != "done" {
			t.Fatalf("turn 1: out=%q err=%v", out, err)
		}
		if len(reports) != 1 || len(reports[0].Models) != 1 || reports[0].Models[0].Model != "gpt-old" || reports[0].Models[0].InputTokens != 500 {
			t.Fatalf("turn 1 report = %+v", reports)
		}

		// Write rollout for the fresh thread that fallback will create.
		freshRollout := filepath.Join(sessionsDir, "rollout-2026-01-01T00-00-01-fresh-rollout-id.jsonl")
		freshLines := `{"type":"turn_context","payload":{"model":"gpt-fresh"}}` + "\n" +
			`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":333,"output_tokens":44},"last_token_usage":{"input_tokens":333,"output_tokens":44}}}}` + "\n"
		if err := os.WriteFile(freshRollout, []byte(freshLines), 0o600); err != nil {
			t.Fatal(err)
		}

		nextReq := req
		nextReq.Env = append(slices.Clone(req.Env),
			"MM_CODER_SESSION=missing",
			"MM_CODER_FRESH_ID=fresh-rollout-id",
		)
		if out, err := sessions.Run(context.Background(), "codex-rollout-fallback", nextReq); err != nil || out != "done" {
			t.Fatalf("turn 2: out=%q err=%v", out, err)
		}
		if len(reports) != 2 || len(reports[1].Models) != 1 || reports[1].Models[0].Model != "gpt-fresh" || reports[1].Models[0].InputTokens != 333 || reports[1].Models[0].OutputTokens != 44 {
			t.Fatalf("turn 2 report = %+v, want gpt-fresh (input=333, output=44)", reports[1])
		}
	})
}

func TestWarmSessionRestartsOnEnvOrCommandChange(t *testing.T) {
	for _, backend := range []string{"codex", "claude", "agy", "grok"} {
		t.Run(backend+"/env-only", func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()

			baseReq := fakeRequest(t, backend, "echo-env")
			logPath := filepath.Join(t.TempDir(), "claude.jsonl")
			if backend == "claude" {
				baseReq.Env = append(slices.Clone(baseReq.Env), "MM_CLAUDE_LOG="+logPath)
			}

			var pids []int
			var ids []string
			runTurn := func(env []string) string {
				req := baseReq
				req.Env = env
				req.Process = func(pid int) { pids = append(pids, pid) }
				var sid string
				req.Session = func(id string) { sid = id }
				out, err := sessions.Run(context.Background(), "topic-env", req)
				if err != nil {
					t.Fatalf("Run() error = %v", err)
				}
				ids = append(ids, sid)
				return out
			}

			// Turn 1: OVR_VAR=one.
			env1 := append(slices.Clone(baseReq.Env), "OVR_VAR=one", proctrack.EnvRun+"=run-1")
			if out := runTurn(env1); out != "ovr=one" {
				t.Fatalf("turn 1 out = %q, want ovr=one", out)
			}

			// Turn 2: same effective env (only proctrack tag and order differ) must stay warm.
			env2 := append([]string{"OVR_VAR=one", proctrack.EnvRun + "=run-2"}, slices.Clone(baseReq.Env)...)
			if out := runTurn(env2); out != "ovr=one" {
				t.Fatalf("turn 2 out = %q, want ovr=one", out)
			}
			if pids[1] != pids[0] {
				t.Fatalf("pids = %v, want warm reuse when effective env is unchanged", pids)
			}

			// Turn 3: change OVR_VAR alone (same CWD, Command, BypassApprovals) must restart and resume.
			env3 := append(slices.Clone(baseReq.Env), "OVR_VAR=two")
			if out := runTurn(env3); out != "ovr=two" {
				t.Fatalf("turn 3 out = %q, want ovr=two", out)
			}
			if pids[2] == pids[1] {
				t.Fatalf("pids = %v, want restart when env changes alone", pids)
			}
			if ids[2] == "" || ids[2] != ids[0] {
				t.Fatalf("session ids = %v, want resumed session %q", ids, ids[0])
			}
			if backend == "claude" {
				starts := claudeStarts(t, logPath)
				if len(starts) != 2 || flagValue(starts[1], "--resume") != ids[0] {
					t.Fatalf("claude starts = %v, want --resume %s", starts, ids[0])
				}
			}
		})

		t.Run(backend+"/command-only", func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("symlink command test uses unix symlinks")
			}
			var sessions Sessions
			defer sessions.Close()

			altBin := filepath.Join(t.TempDir(), "alt-coder")
			if err := os.Symlink(os.Args[0], altBin); err != nil {
				t.Fatalf("Symlink() error = %v", err)
			}

			req := fakeRequest(t, backend, "ok")
			var pids []int
			var ids []string
			req.Process = func(pid int) { pids = append(pids, pid) }
			var lastID string
			req.Session = func(id string) { lastID = id }

			if out, err := sessions.Run(context.Background(), "topic-cmd", req); err != nil || out != "done" {
				t.Fatalf("turn 1: out=%q err=%v", out, err)
			}
			ids = append(ids, lastID)

			req.Command = altBin
			if out, err := sessions.Run(context.Background(), "topic-cmd", req); err != nil || out != "done" {
				t.Fatalf("turn 2: out=%q err=%v", out, err)
			}
			ids = append(ids, lastID)

			if len(pids) != 2 || pids[1] == pids[0] {
				t.Fatalf("pids = %v, want restart when Command changes alone", pids)
			}
			if ids[1] == "" || ids[1] != ids[0] {
				t.Fatalf("session ids = %v, want resumed session %q", ids, ids[0])
			}
		})
	}
}

func TestConcurrentRunAndSessionIDNoRace(t *testing.T) {
	for _, backend := range []string{"claude", "codex"} {
		t.Run(backend, func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()

			req := fakeRequest(t, backend, "wait")
			started := make(chan struct{})
			var once sync.Once
			req.Process = func(int) {
				once.Do(func() { close(started) })
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			// Continuously read SessionID concurrently across startup, init, and active turn.
			stopRead := make(chan struct{})
			readDone := make(chan struct{})
			go func() {
				defer close(readDone)
				for {
					select {
					case <-stopRead:
						return
					default:
						_ = sessions.SessionID("race-scope", backend)
					}
				}
			}()

			done := make(chan error, 1)
			go func() {
				defer once.Do(func() { close(started) })
				_, err := sessions.Run(ctx, "race-scope", req)
				done <- err
			}()

			<-started
			probeReq := req
			probeReq.Task = "ok"
			probeReq.Process = nil
			_, busyErr := sessions.Run(context.Background(), "race-scope", probeReq)
			if !errors.Is(busyErr, ErrScopeBusy) {
				t.Fatalf("concurrent Run err = %v, want ErrScopeBusy", busyErr)
			}
			cancel()
			<-done
			close(stopRead)
			<-readDone
		})
	}
}
