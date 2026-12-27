package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func TestRunawayStreamDetector_PeriodBoundariesAndIntervals(t *testing.T) {
	t.Run("does not trigger below 16384 bytes", func(t *testing.T) {
		d := NewRunawayStreamDetector()
		err := d.Observe(llm.StreamEvent{
			ToolCallDelta: &llm.StreamToolCallDelta{
				Index:     0,
				Name:      "write_file",
				ArgsChunk: strings.Repeat("a", RunawayWindowBytes-1),
			},
		})
		if err != nil {
			t.Fatalf("unexpected error at 16383 bytes: %v", err)
		}
	})

	for _, period := range []int{1, 2, 17, 64, 255, 256} {
		t.Run(fmt.Sprintf("detects exact period %d", period), func(t *testing.T) {
			unit := make([]byte, period)
			for i := range unit {
				unit[i] = byte('a' + (i % 23))
			}
			// Make sure unit is not periodic with a smaller divisor by marking last byte uniquely.
			unit[period-1] = 'Z'

			d := NewRunawayStreamDetector()
			// Stream a 500-byte non-periodic prefix so the first check at ~16384 still includes the prefix,
			// verifying that the detector re-checks after +1024 new bytes (>= 17408).
			prefix := `{"path":"out.txt","header":"` + strings.Repeat("0123456789ABCDEF_", 28) + `","content":"`
			if err := d.Observe(llm.StreamEvent{
				ToolCallDelta: &llm.StreamToolCallDelta{
					Index:     0,
					Name:      "write_file",
					ArgsChunk: prefix,
				},
			}); err != nil {
				t.Fatalf("prefix chunk error: %v", err)
			}

			var detected *RunawayStreamError
			repeats := (RunawayWindowBytes+2*RunawayCheckIntervalBytes)/period + 4
			payload := strings.Repeat(string(unit), repeats)
			for off := 0; off < len(payload); off += 257 {
				end := min(len(payload), off+257)
				err := d.Observe(llm.StreamEvent{
					ToolCallDelta: &llm.StreamToolCallDelta{
						Index:     0,
						ArgsChunk: payload[off:end],
					},
				})
				if err != nil {
					if !errors.As(err, &detected) {
						t.Fatalf("error = %T (%v), want *RunawayStreamError", err, err)
					}
					break
				}
			}
			if detected == nil {
				t.Fatalf("failed to detect runaway stream with period %d", period)
			}
			if detected.Period != period {
				t.Fatalf("Period = %d, want %d", detected.Period, period)
			}
			if detected.ToolName != "write_file" {
				t.Fatalf("ToolName = %q, want write_file", detected.ToolName)
			}
			// Prefix is 29 bytes: first check at 16384 sees prefix, second check at 16384+1024=17408 sees pure period!
			if detected.Bytes < RunawayWindowBytes+RunawayCheckIntervalBytes {
				t.Fatalf("Bytes = %d, expected detection on +1024 interval checkpoint >= %d", detected.Bytes, RunawayWindowBytes+RunawayCheckIntervalBytes)
			}
		})
	}

	t.Run("ignores period > 256 and non-periodic large tool payloads", func(t *testing.T) {
		unit257 := make([]byte, 257)
		for i := range unit257 {
			unit257[i] = byte('a' + (i % 25))
		}
		unit257[256] = '!'
		d := NewRunawayStreamDetector()
		err := d.Observe(llm.StreamEvent{
			ToolCallDelta: &llm.StreamToolCallDelta{
				Index:     0,
				Name:      "write_file",
				ArgsChunk: strings.Repeat(string(unit257), 100),
			},
		})
		if err != nil {
			t.Fatalf("period 257 should not be flagged (max period 256), got: %v", err)
		}

		// Non-periodic 32 KiB payload.
		var sb strings.Builder
		for i := range 4000 {
			fmt.Fprintf(&sb, "line-%05d-content\n", i)
		}
		if err := d.Observe(llm.StreamEvent{
			ToolCallDelta: &llm.StreamToolCallDelta{
				Index:     1,
				Name:      "write_file",
				ArgsChunk: sb.String(),
			},
		}); err != nil {
			t.Fatalf("non-periodic payload falsely flagged: %v", err)
		}
	})

	t.Run("single delta spanning multiple 1024-byte checkpoints catches early 16KiB periodic window", func(t *testing.T) {
		d := NewRunawayStreamDetector()
		prefix := `{"path":"big.txt","content":"` + strings.Repeat("header-non-periodic-", 15) // 329 bytes
		periodic := strings.Repeat("ABCD", 4500)                                               // 18000 bytes (> 16384, crosses 17408 checkpoint)
		nonPeriodicTail := strings.Repeat("tail-xyz-", 300) + `"}`
		// Send the entire ~21 KiB buffer in ONE delta: the end of the delta is non-periodic,
		// so only checking crossed checkpoints (17408) catches the runaway window!
		err := d.Observe(llm.StreamEvent{
			ToolCallDelta: &llm.StreamToolCallDelta{
				Index:     0,
				Name:      "write_file",
				ArgsChunk: prefix + periodic + nonPeriodicTail,
			},
		})
		var detected *RunawayStreamError
		if !errors.As(err, &detected) {
			t.Fatalf("Observe() error = %v, want *RunawayStreamError on intermediate checkpoint", err)
		}
		if detected.Period != 4 {
			t.Fatalf("Period = %d, want 4", detected.Period)
		}
		if detected.Bytes != RunawayWindowBytes+RunawayCheckIntervalBytes {
			t.Fatalf("Bytes = %d, want checkpoint %d", detected.Bytes, RunawayWindowBytes+RunawayCheckIntervalBytes)
		}
	})

	t.Run("Done resets buffered state", func(t *testing.T) {
		d := NewRunawayStreamDetector()
		_ = d.Observe(llm.StreamEvent{
			ToolCallDelta: &llm.StreamToolCallDelta{
				Index:     0,
				Name:      "bash",
				ArgsChunk: strings.Repeat("x", 10000),
			},
		})
		if err := d.Observe(llm.StreamEvent{Done: true}); err != nil {
			t.Fatalf("Done error: %v", err)
		}
		if err := d.Observe(llm.StreamEvent{
			ToolCallDelta: &llm.StreamToolCallDelta{
				Index:     0,
				Name:      "bash",
				ArgsChunk: strings.Repeat("x", 10000),
			},
		}); err != nil {
			t.Fatalf("buffer was not reset on Done: %v", err)
		}
	})
}

type funcLLMClient func(ctx context.Context, req llm.Request) (llm.Result, error)

func (f funcLLMClient) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	return f(ctx, req)
}

func TestEngineRunawayStreamCancelsSingleAttemptAndRecoversViaParseRetries(t *testing.T) {
	writeTool := &schemaRecordingTool{
		name:   "write_file",
		schema: `{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`,
	}
	reg := tools.NewRegistry()
	_ = reg.Register(writeTool)

	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()

	var attempts atomic.Int32
	var attempt1CtxCanceled atomic.Bool
	var retryPromptSeen atomic.Bool

	client := funcLLMClient(func(ctx context.Context, req llm.Request) (llm.Result, error) {
		n := attempts.Add(1)
		switch n {
		case 1:
			if req.OnStream == nil {
				t.Fatal("expected req.OnStream to be wired")
			}
			// Stream runaway chunks until attemptCtx is canceled or OnStream errors.
			chunk := strings.Repeat("repeat-token-", 64) // 13-byte period, 832 bytes per chunk
			for range 100 {
				err := req.OnStream(llm.StreamEvent{
					ToolCallDelta: &llm.StreamToolCallDelta{
						Index:     0,
						ID:        "tc_runaway",
						Name:      "write_file",
						ArgsChunk: chunk,
					},
				})
				if ctx.Err() != nil {
					attempt1CtxCanceled.Store(true)
				}
				if err != nil || ctx.Err() != nil {
					return llm.Result{}, ctx.Err()
				}
			}
			t.Fatal("runaway stream was not canceled")
			return llm.Result{}, nil
		case 2:
			for _, m := range req.Messages {
				if m.Role == "user" && strings.Contains(m.Content, "Runaway Tool Arguments") && strings.Contains(m.Content, "write_file") {
					retryPromptSeen.Store(true)
				}
			}
			if len(req.Tools) == 0 {
				t.Fatal("tools must remain enabled on runaway retry so model can reissue concisely")
			}
			return llm.Result{
				ToolCalls: []llm.ToolCall{{
					ID:        "tc_concise",
					Name:      "write_file",
					Arguments: map[string]any{"path": "hello.txt", "content": "concise"},
				}},
			}, nil
		default:
			return finalResponse("written concisely"), nil
		}
	})

	var doneEvents int
	engine := New(client, reg, Config{MaxSteps: 5, ParseRetries: 1}, DefaultPromptSpec())
	final, agentCtx, err := engine.Run(parentCtx, "write hello.txt", RunOptions{
		OnStream: func(ev llm.StreamEvent) error {
			if ev.Done {
				doneEvents++
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if parentCtx.Err() != nil {
		t.Fatal("parent task context was canceled")
	}
	if !attempt1CtxCanceled.Load() {
		t.Fatal("single runaway stream attempt context was not canceled")
	}
	if !retryPromptSeen.Load() {
		t.Fatal("retry prompt suggesting concise reissue was not sent to model")
	}
	if doneEvents < 1 {
		t.Fatal("stream Done reset was not sent when runaway stream was canceled")
	}
	if agentCtx.Metrics.ParseRetries != 1 {
		t.Fatalf("Metrics.ParseRetries = %d, want 1", agentCtx.Metrics.ParseRetries)
	}
	if len(writeTool.calls) != 1 || writeTool.calls[0]["content"] != "concise" {
		t.Fatalf("writeTool.calls = %#v", writeTool.calls)
	}
	if final == nil || final.Output != "written concisely" {
		t.Fatalf("final = %#v", final)
	}
}

func TestEngineRunawayStreamExhaustsParseRetriesIntoForceConclusion(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&schemaRecordingTool{name: "write_file", schema: `{}`})

	var attempts atomic.Int32
	client := funcLLMClient(func(ctx context.Context, req llm.Request) (llm.Result, error) {
		n := attempts.Add(1)
		if n == 1 {
			chunk := strings.Repeat("Z", 4096)
			for range 10 {
				if err := req.OnStream(llm.StreamEvent{
					ToolCallDelta: &llm.StreamToolCallDelta{Index: 0, Name: "write_file", ArgsChunk: chunk},
				}); err != nil {
					return llm.Result{}, err
				}
			}
		}
		// Force conclusion call (ParseRetries == 0 exhausted on first runaway).
		return finalResponse("wrapped up after runaway"), nil
	})

	engine := New(client, reg, Config{MaxSteps: 5, ParseRetries: 0}, DefaultPromptSpec())
	final, agentCtx, err := engine.Run(context.Background(), "task", RunOptions{
		OnStream: func(llm.StreamEvent) error { return nil },
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if agentCtx.Metrics.ParseRetries != 1 {
		t.Fatalf("Metrics.ParseRetries = %d, want 1", agentCtx.Metrics.ParseRetries)
	}
	if final == nil || final.Output != "wrapped up after runaway" {
		t.Fatalf("final = %#v", final)
	}
}

func TestEngineRunawayStreamCancelsAttemptWithoutCallerOnStream(t *testing.T) {
	writeTool := &schemaRecordingTool{
		name:   "write_file",
		schema: `{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`,
	}
	reg := tools.NewRegistry()
	_ = reg.Register(writeTool)

	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()

	var attempts atomic.Int32
	var attempt1CanceledEarly atomic.Bool
	var retryPromptSeen atomic.Bool

	client := funcLLMClient(func(ctx context.Context, req llm.Request) (llm.Result, error) {
		n := attempts.Add(1)
		switch n {
		case 1:
			if req.OnStream == nil {
				t.Fatal("expected engine to install runaway detector OnStream even when RunOptions.OnStream is nil")
			}
			// Simulate a provider (e.g. codex/uniai under `morph run` with no caller OnStream)
			// that streams degenerate periodic tool-argument deltas and blocks until ctx cancel.
			chunk := strings.Repeat("loop-arg-", 128) // 9-byte period, 1152 bytes per chunk
			for range 20 {
				_ = req.OnStream(llm.StreamEvent{
					ToolCallDelta: &llm.StreamToolCallDelta{
						Index:     0,
						ID:        "tc_runaway_nil_stream",
						Name:      "write_file",
						ArgsChunk: chunk,
					},
				})
				if ctx.Err() != nil {
					break
				}
			}
			select {
			case <-ctx.Done():
				attempt1CanceledEarly.Store(true)
				return llm.Result{}, ctx.Err()
			case <-time.After(2 * time.Second):
				t.Fatal("runaway stream attempt with nil caller OnStream blocked instead of canceling early")
				return llm.Result{}, nil
			}
		case 2:
			for _, m := range req.Messages {
				if m.Role == "user" && strings.Contains(m.Content, "Runaway Tool Arguments") && strings.Contains(m.Content, "write_file") {
					retryPromptSeen.Store(true)
				}
			}
			return llm.Result{
				ToolCalls: []llm.ToolCall{{
					ID:        "tc_recovered",
					Name:      "write_file",
					Arguments: map[string]any{"path": "headless.txt", "content": "ok"},
				}},
			}, nil
		default:
			return finalResponse("headless recovered"), nil
		}
	})

	engine := New(client, reg, Config{MaxSteps: 5, ParseRetries: 1}, DefaultPromptSpec())
	// RunOptions.OnStream is intentionally nil (`morph run` path).
	final, agentCtx, err := engine.Run(parentCtx, "write headless.txt", RunOptions{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if parentCtx.Err() != nil {
		t.Fatal("parent task context was canceled")
	}
	if !attempt1CanceledEarly.Load() {
		t.Fatal("attempt 1 was not canceled early via attemptCtx")
	}
	if !retryPromptSeen.Load() {
		t.Fatal("runaway retry prompt was not injected on retry attempt")
	}
	if agentCtx.Metrics.ParseRetries != 1 {
		t.Fatalf("Metrics.ParseRetries = %d, want 1", agentCtx.Metrics.ParseRetries)
	}
	if len(writeTool.calls) != 1 || writeTool.calls[0]["path"] != "headless.txt" || writeTool.calls[0]["content"] != "ok" {
		t.Fatalf("writeTool.calls = %#v", writeTool.calls)
	}
	if final == nil || final.Output != "headless recovered" {
		t.Fatalf("final = %#v", final)
	}
}
