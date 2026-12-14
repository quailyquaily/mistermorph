package codersessions

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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

	// Settled cancel keeps warm RPC process alive for codex, agy, and grok.
	for _, backend := range []string{"codex", "agy", "grok"} {
		t.Run(backend+"/settled-keeps-warm", func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			task := "wait-settle"
			if backend == "grok" {
				task = "wait"
			}
			req := fakeRequest(t, backend, task)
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
	for _, backend := range []string{"codex", "agy", "grok"} {
		t.Run(backend+"/unsettled-reaps", func(t *testing.T) {
			var sessions Sessions
			defer sessions.Close()
			req := fakeRequest(t, backend, "wait")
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
			_, err := sessions.Run(ctx, "topic-claude", req)
			done <- err
		}()
		firstPID := <-started
		time.Sleep(40 * time.Millisecond)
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
