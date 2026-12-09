package agent

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/tools"
)

// insightBlockingTool returns only once its context ends, as a tool that honors cancellation does.
type insightBlockingTool struct {
	started chan struct{}
	done    atomic.Int32
}

func (t *insightBlockingTool) Name() string            { return "wait_for_it" }
func (t *insightBlockingTool) Description() string     { return "Blocks until cancelled." }
func (t *insightBlockingTool) ParameterSchema() string { return `{"type":"object"}` }
func (t *insightBlockingTool) Execute(ctx context.Context, _ map[string]any) (string, error) {
	close(t.started)
	<-ctx.Done()
	t.done.Add(1)
	return "", ctx.Err()
}

// Only one goroutine at a time works on a run's loop state. When a run is stopped (its context
// cancelled) while a codemode script waits on a tool call, the loop waits for the script, whose
// host is still finishing that call on the run's state (engineLoopState.toolRunCounts), before
// it finishes the step.
//
// Run with -race: a race detector report is the failure.
func TestInsight_CodeModeCancelRacesLoopState(t *testing.T) {
	tool := &insightBlockingTool{started: make(chan struct{})}
	reg := tools.NewRegistry()
	if err := reg.Register(tool); err != nil {
		t.Fatal(err)
	}
	client := newMockClient(
		codeCall(`return await tools["wait_for_it"]({})`),
		finalResponse("unreachable"),
	)
	// A logger that writes nothing takes no lock, so the two goroutines share no synchronization
	// by accident.
	quiet := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.Level(100)}))
	var toolCallsDone atomic.Int32
	e := New(client, reg, Config{MaxSteps: 4}, DefaultPromptSpec(),
		WithLogger(quiet),
		WithCodeMode(CodeModeOptions{}),
		WithOnToolCallDone(func(*Context, ToolCall, string, error) { toolCallsDone.Add(1) }),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-tool.started
		cancel() // the user stops the task
	}()

	_, _, err := e.Run(ctx, "run a script", RunOptions{})
	if err == nil {
		t.Fatal("Run() error = nil, want the cancellation")
	}
	// Run has returned. Give the abandoned codemode invocation time to finish its nested call:
	// the engine must not have left it running with the run's state in hand.
	deadline := time.Now().Add(3 * time.Second)
	for toolCallsDone.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	t.Logf("tool-call-done callbacks seen: %d (codemode itself, and its nested call from the abandoned invocation)", toolCallsDone.Load())
}
