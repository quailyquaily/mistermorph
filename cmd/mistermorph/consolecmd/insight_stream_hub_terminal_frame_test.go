package consolecmd

import (
	"context"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

// The stream hub keeps a task's latest frame only while the task is live or a subscriber is still
// attached (TestConsoleStreamHubEvictsDoneFrame*). A task that ended must leave nothing behind
// once nobody listens; otherwise consoleStreamHub.latest grows by one frame (reply text, trace,
// activity, reasoning) per such task for as long as the Console runs.
func TestInsight_StreamHubDropsFrameOfEndedTask(t *testing.T) {
	t.Run("task stopped by the user, nobody subscribed", func(t *testing.T) {
		h := newConcurrencyHarness(t, nil)
		task := h.client.submit("", "conc-block-hubstop waits on a slow tool", t.TempDir())
		h.provider.WaitEntered(t, "conc-block-hubstop")
		h.client.wait(task.ID, daemonruntime.TaskRunning)

		var stop daemonruntime.StopTaskResponse
		h.client.ok("POST", "/tasks/"+task.ID+"/stop", nil, &stop)
		if !stop.Found {
			t.Fatalf("stop = %+v, want the running task found", stop)
		}
		h.client.wait(task.ID, daemonruntime.TaskCanceled)
		assertNoHubFrame(t, h.rt.streamHub, task.ID)
	})

	t.Run("task stopped by the user, subscriber left afterwards", func(t *testing.T) {
		h := newConcurrencyHarness(t, nil)
		task := h.client.submit("", "conc-block-hubsub waits on a slow tool", t.TempDir())
		h.provider.WaitEntered(t, "conc-block-hubsub")
		h.client.wait(task.ID, daemonruntime.TaskRunning)

		frames, unsubscribe := h.rt.streamHub.Subscribe(task.ID)
		go func() {
			for range frames {
			}
		}()
		var stop daemonruntime.StopTaskResponse
		h.client.ok("POST", "/tasks/"+task.ID+"/stop", nil, &stop)
		h.client.wait(task.ID, daemonruntime.TaskCanceled)
		// The worker publishes its last frames right after the store write the wait saw.
		time.Sleep(100 * time.Millisecond)
		unsubscribe()
		assertNoHubFrame(t, h.rt.streamHub, task.ID)
	})

	t.Run("approval denied, nobody subscribed", func(t *testing.T) {
		rt, approvalID, taskID := newConsoleApprovalTestRuntime(t)
		job := consoleLocalTaskJob{
			TaskID:          taskID,
			ConversationKey: buildConsoleConversationKey("topic_a"),
			TopicID:         "topic_a",
			Generation:      rt.generation,
		}
		if err := rt.registerPendingApproval(approvalID, job); err != nil {
			t.Fatalf("registerPendingApproval() error = %v", err)
		}
		resp, err := rt.denyApproval(context.Background(), daemonruntime.ApprovalDecisionRequest{ApprovalRequestID: approvalID})
		if err != nil {
			t.Fatalf("denyApproval() error = %v", err)
		}
		task, ok := rt.store.Get(resp.TaskID)
		if !ok || task.Status != daemonruntime.TaskCanceled {
			t.Fatalf("task after deny = %+v, want canceled", task)
		}
		assertNoHubFrame(t, rt.streamHub, taskID)
	})
}

func assertNoHubFrame(t *testing.T, hub *consoleStreamHub, taskID string) {
	t.Helper()
	// The frames of an ending task are published by its worker just after the store write.
	deadline := time.Now().Add(time.Second)
	var frame consoleStreamFrame
	var kept bool
	for {
		frame, kept = hub.Latest(taskID)
		if !kept || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if kept {
		hub.mu.RLock()
		entries, subscribers := len(hub.latest), len(hub.subs[taskID])
		hub.mu.RUnlock()
		t.Fatalf("hub still holds a frame for the ended task with %d subscribers: status=%q done=%v text=%q (latest entries: %d)",
			subscribers, frame.Status, frame.Done, frame.Text, entries)
	}
}

// A terminal frame may follow another (a stopped task's abort, then its canceled status), and
// subscribers get both; a frame that is not terminal does not follow one.
func TestStreamHubTakesOnlyTerminalFramesAfterATerminalOne(t *testing.T) {
	hub := newConsoleStreamHub()
	frames, unsubscribe := hub.Subscribe("task")
	hub.PublishSnapshot("task", "partial")
	hub.PublishAbort("task", "stopped by user")
	hub.PublishStatus("task", string(daemonruntime.TaskCanceled))
	hub.PublishSnapshot("task", "late")
	hub.PublishStatus("task", string(daemonruntime.TaskRunning))

	latest, ok := hub.Latest("task")
	if !ok || latest.Status != string(daemonruntime.TaskCanceled) || latest.Text != "stopped by user" {
		t.Fatalf("latest = %+v (ok=%v), want the canceled frame", latest, ok)
	}
	var got []string
	for len(frames) > 0 {
		got = append(got, (<-frames).Status)
	}
	if len(got) != 3 || got[0] != "running" || got[1] != "failed" || got[2] != "canceled" {
		t.Fatalf("subscriber got %v, want running, failed, canceled", got)
	}
	unsubscribe()
	assertNoHubFrame(t, hub, "task")

	// A task that waits for an approval has not ended: its frame stays, and it may run again.
	hub.PublishStatus("pending", string(daemonruntime.TaskPending))
	hub.PublishStatus("pending", string(daemonruntime.TaskRunning))
	if latest, ok := hub.Latest("pending"); !ok || latest.Status != string(daemonruntime.TaskRunning) {
		t.Fatalf("latest of a resumed task = %+v (ok=%v), want running", latest, ok)
	}
}
