package consolecmd

import (
	"context"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
)

// lateConsoleObserver answers after the task has ended: its model call had already completed when
// the sink was closed, so the cancellation no longer reaches it.
type lateConsoleObserver struct {
	entered  chan struct{}
	release  chan struct{}
	returned chan struct{}
}

// Summarize returns its summary when released or when the sink is closed, whichever is first: a
// summary that is ready just as the task ends.
func (o *lateConsoleObserver) Summarize(ctx context.Context, _ consoleObserveRequest) (string, error) {
	close(o.entered)
	select {
	case <-o.release:
	case <-ctx.Done():
	}
	defer close(o.returned)
	return "Fetched the page and found the article list.", nil
}

// Once a task's final frame (done) is published, it is the last word on the stream: a subscriber
// that joins afterwards is told the task is done, with its reply. Closing the preview sink waits
// for its observer worker, and a summary that arrives as the task ends is not published.
func TestInsight_StreamFinalFrameIsNotOverwrittenByLateObserverPreview(t *testing.T) {
	hub := newConsoleStreamHub()
	const taskID = "task-late-observer"
	observer := &lateConsoleObserver{entered: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{})}
	sink := newConsoleEventPreviewSink(hub, taskID, nil, nil)
	sink.observer = observer
	reply := newConsoleReplySink(hub, taskID, nil, nil)

	// The Console is watching the task.
	frames, unsubscribe := hub.Subscribe(taskID)
	defer unsubscribe()
	go func() {
		for range frames {
		}
	}()

	sink.HandleEvent(context.Background(), agent.Event{
		Kind: agent.EventKindSubtaskStart, TaskID: "sub_web", Mode: "agent",
		Profile: string(agent.ObserveProfileWebExtract), Status: "running",
	})
	sink.HandleEvent(context.Background(), agent.Event{
		Kind: agent.EventKindToolOutput, ToolName: "url_fetch", Stream: "stdout", Text: "<html>noise</html>",
	})
	sink.HandleEvent(context.Background(), agent.Event{
		Kind: agent.EventKindToolDone, ToolName: "url_fetch", Status: "done",
	})
	select {
	case <-observer.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("observer was not asked for a summary")
	}

	// The task ends the way handleTaskJob ends it: close the preview sink, then publish the final.
	sink.Close()
	if err := reply.Finalize(context.Background(), "the final answer"); err != nil {
		t.Fatalf("Finalize() error = %v", err)
	}
	select {
	case <-observer.returned:
	default:
		t.Fatal("Close() returned while the observer worker was still at work")
	}
	final, ok := hub.Latest(taskID)
	if !ok || !final.Done || final.Text != "the final answer" {
		t.Fatalf("latest after Finalize = %+v (ok=%v), want the done frame", final, ok)
	}

	// A writer that is slower still (it does not go through the sink) is refused by the hub.
	hub.PublishPreview(taskID, "late preview")
	hub.PublishStatus(taskID, "running")
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		latest, ok := hub.Latest(taskID)
		if !ok {
			t.Fatal("latest frame missing while a subscriber is attached")
		}
		if latest.Seq != final.Seq {
			t.Fatalf("a frame was published after the task's final frame and replaced it: status=%q done=%v preview=%v text=%q; want the final frame (status=%q done=true text=%q) to stay the latest",
				latest.Status, latest.Done, latest.Preview, latest.Text, final.Status, final.Text)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
