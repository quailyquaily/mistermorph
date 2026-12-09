package consolecmd

import (
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

// GET /notifications/events reports `active`, the chat tasks still queued or running, and a
// background watcher keeps asking while it is above zero. A message steered into a running task is
// recorded as a task of its own and counted when it is accepted; it leaves the count when it
// becomes a steer message, so the count is zero once every task has ended.
func TestInsight_SteerTaskLeavesActiveCount(t *testing.T) {
	h := newConcurrencyHarness(t, nil)
	workspace := t.TempDir()

	running := h.client.submit("", "conc-block-steer waits on a slow tool", workspace)
	h.provider.WaitEntered(t, "conc-block-steer")
	h.client.wait(running.ID, daemonruntime.TaskRunning)

	// The topic has a run in progress, so this message steers it instead of starting a task.
	steer := h.client.submit(running.TopicID, "please also check the second file", "")
	if steer.SteerTargetTaskID != running.ID {
		t.Fatalf("steer target = %q, want the running task %q (response %+v)", steer.SteerTargetTaskID, running.ID, steer)
	}
	h.client.wait(steer.ID, daemonruntime.TaskDone)

	h.provider.Release("conc-block-steer")
	h.client.wait(running.ID, daemonruntime.TaskDone)

	// Both tasks have ended; nothing in the person's topics is queued or running any more.
	deadline := time.Now().Add(3 * time.Second)
	var active int
	for {
		page, _ := h.rt.notificationHub.completions.read(taskCompletionQuery{after: -1})
		active = page.Active
		if active == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if active != 0 {
		h.rt.notificationHub.completions.mu.Lock()
		_, steerCounted := h.rt.notificationHub.completions.active[steer.ID]
		_, runCounted := h.rt.notificationHub.completions.active[running.ID]
		h.rt.notificationHub.completions.mu.Unlock()
		t.Fatalf("active = %d after every task ended, want 0 (steer task still counted: %v, steered task still counted: %v)", active, steerCounted, runCounted)
	}
}
