package integration

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/llm"
)

// A task that waits behind another task of its topic is "queued". The rule: stopping it ends it
// "canceled" at once and gives its place in server.max_queue back, while the task before it
// goes on running.
func TestInsight_StoppedQueuedTaskStaysQueued(t *testing.T) {
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	chat := func(ctx context.Context, _ llm.Request) (llm.Result, error) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return llm.Result{}, ctx.Err()
		}
		return llm.Result{Text: `{"type":"final","output":"ok"}`}, nil
	}
	api, srv := newRuntimeAPITestServer(t, runtimeAPITestConfig(t), chat)
	defer close(release)

	first := submitRuntimeAPITask(t, srv, daemonruntime.SubmitTaskRequest{Task: "long work"})
	<-started
	second := submitRuntimeAPITask(t, srv, daemonruntime.SubmitTaskRequest{Task: "follow-up", TopicID: first.TopicID})

	status, raw := runtimeAPIRequest(t, srv, http.MethodPost, "/tasks/"+second.ID+"/stop", daemonruntime.StopTaskRequest{TaskID: second.ID})
	if status != http.StatusOK {
		t.Fatalf("stop status = %d, body = %s", status, raw)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		api.mu.Lock()
		_, holdsPlace := api.tasks[second.ID]
		api.mu.Unlock()
		if info, ok := api.store.Get(second.ID); ok && info != nil && info.Status == daemonruntime.TaskCanceled && !holdsPlace {
			if running, _ := api.store.Get(first.ID); running == nil || running.Status != daemonruntime.TaskRunning {
				t.Fatalf("the task before the stopped one is %+v, want it still running", running)
			}
			// The topic still takes messages, in order, after the stopped one left.
			third := submitRuntimeAPITask(t, srv, daemonruntime.SubmitTaskRequest{Task: "after the stop", TopicID: first.TopicID})
			release <- struct{}{}
			waitRuntimeAPITask(t, api, first.ID, daemonruntime.TaskDone)
			<-started
			release <- struct{}{}
			waitRuntimeAPITask(t, api, third.ID, daemonruntime.TaskDone)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	info, _ := api.store.Get(second.ID)
	running, _ := api.store.Get(first.ID)
	api.mu.Lock()
	_, holdsPlace := api.tasks[second.ID]
	api.mu.Unlock()
	t.Fatalf("2s after its stop was accepted (%s) the queued task is still %q and holds a queue place: %v; the task before it is %q",
		raw, info.Status, holdsPlace, running.Status)
}

// The rule: a topic's turn entry is kept only while a task holds or waits for it, so the map does
// not grow with the number of chats.
func TestInsight_TopicLocksNeverReleased(t *testing.T) {
	chat := func(context.Context, llm.Request) (llm.Result, error) {
		return llm.Result{Text: `{"type":"final","output":"ok"}`}, nil
	}
	api, srv := newRuntimeAPITestServer(t, runtimeAPITestConfig(t), chat)
	const chats = 5
	for i := 0; i < chats; i++ {
		resp := submitRuntimeAPITask(t, srv, daemonruntime.SubmitTaskRequest{Task: "hello"})
		waitRuntimeAPITask(t, api, resp.ID, daemonruntime.TaskDone)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		api.mu.Lock()
		tasks, topics := len(api.tasks), len(api.topics)
		api.mu.Unlock()
		if tasks == 0 && topics == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("all %d chats are finished (tasks in flight: %d), yet %d topic locks are still held in memory; want 0", chats, tasks, topics)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
