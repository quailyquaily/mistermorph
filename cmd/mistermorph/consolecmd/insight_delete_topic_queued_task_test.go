package consolecmd

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

// Deleting a topic stops all of its work (docs/runtime-api.md): the running task, and the tasks
// that wait in the topic's queue behind it, which end canceled without running. Here the waiting
// task is /init, which asks the model for a project guide and writes AGENTS.md into the topic's
// workspace, so a run after the deletion would be visible on disk.
func TestInsight_DeleteTopicCancelsQueuedTask(t *testing.T) {
	h := newConcurrencyHarness(t, nil)
	workspace := t.TempDir()

	running := h.client.submit("", "conc-block-delete waits on a slow tool", workspace)
	h.provider.WaitEntered(t, "conc-block-delete")
	h.client.wait(running.ID, daemonruntime.TaskRunning)

	// /init never steers the run in progress: it is queued behind it as a task of its own.
	queued := h.client.submit(running.TopicID, "/init", "")
	if queued.ID == running.ID || queued.Status != daemonruntime.TaskQueued {
		t.Fatalf("second task = %+v, want a queued task of its own", queued)
	}
	if status := h.status(queued.ID); status != daemonruntime.TaskQueued {
		t.Fatalf("second task status = %s before the delete, want queued", status)
	}

	if status := h.client.request("DELETE", "/topics/"+running.TopicID, nil, nil); status != http.StatusNoContent {
		t.Fatalf("DELETE /topics/%s: HTTP %d, want 204", running.TopicID, status)
	}

	// The running task is stopped by the delete; the queued one must end without running.
	deadline := time.Now().Add(8 * time.Second)
	var last daemonruntime.TaskStatus
	for time.Now().Before(deadline) {
		task, ok := h.rt.store.Get(queued.ID)
		if !ok || task == nil {
			t.Fatal("the queued task is gone from the store, want it kept as canceled")
		}
		last = task.Status
		if last == daemonruntime.TaskDone || last == daemonruntime.TaskFailed || last == daemonruntime.TaskCanceled {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	guide, guideErr := os.ReadFile(filepath.Join(workspace, "AGENTS.md"))
	if last == daemonruntime.TaskDone || guideErr == nil {
		t.Fatalf("task queued in the deleted topic ran after the delete: status=%s, AGENTS.md written=%v (%q), model requests after delete=%d",
			last, guideErr == nil, string(guide), len(h.provider.Requests("")))
	}
	if last != daemonruntime.TaskCanceled {
		t.Fatalf("task queued in the deleted topic is %s, want canceled", last)
	}
	if task, _ := h.rt.store.Get(queued.ID); task == nil || task.Error != consoleTopicDeletedTaskError {
		t.Fatalf("canceled task = %+v, want the error %q", task, consoleTopicDeletedTaskError)
	}
}
