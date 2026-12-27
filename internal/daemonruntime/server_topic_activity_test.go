package daemonruntime

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTopicActivityRouteListsUnfinishedTasksAndSuccessfulCompletions(t *testing.T) {
	store := NewMemoryStore(100)
	now := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	for _, task := range []TaskInfo{
		{ID: "a1", TopicID: "alpha", Status: TaskRunning},
		{ID: "a2", TopicID: "alpha", Status: TaskQueued},
		{ID: "b1", TopicID: "beta", Status: TaskRunning},
		{ID: "b2", TopicID: "beta", Status: TaskPending},
		{ID: "c1", TopicID: "gamma", Status: TaskDone},
		{ID: "c2", TopicID: "gamma", Status: TaskFailed},
		{ID: "d1", TopicID: "delta", Status: TaskCanceled},
		{ID: "x1", Status: TaskRunning},
	} {
		task.CreatedAt = now
		if err := store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{AuthToken: "token", TaskTopic: TaskTopicRoutes{TaskReader: store}})

	req := httptest.NewRequest(http.MethodGet, "/topics/activity", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	asked := time.Now()
	mux.ServeHTTP(rec, req)
	answered := time.Now()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Now    string          `json:"now"`
		Topics []TopicActivity `json:"topics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	// The runtime's time, in UTC: what a client compares the completion times with.
	serverNow, err := time.Parse(time.RFC3339Nano, payload.Now)
	if err != nil || !strings.HasSuffix(payload.Now, "Z") || serverNow.Before(asked) || serverNow.After(answered) {
		t.Fatalf("now = %q (%v), want a UTC time from %v to %v", payload.Now, err, asked, answered)
	}
	want := []TopicActivity{
		{ID: "alpha", Status: "running", Running: 2, Queued: 1},
		{ID: "beta", Status: "pending", Running: 1, Pending: 1},
		{ID: "delta", LatestOutcome: "error"},
		{ID: "gamma", LatestDoneTaskID: "c1", LatestDoneAt: &now, LatestOutcome: "error"},
	}
	if !reflect.DeepEqual(payload.Topics, want) {
		t.Fatalf("topics = %+v", payload.Topics)
	}

	for _, tc := range []struct {
		method, auth string
		code         int
	}{
		{http.MethodGet, "", http.StatusUnauthorized},
		{http.MethodPost, "Bearer token", http.StatusMethodNotAllowed},
	} {
		req := httptest.NewRequest(tc.method, "/topics/activity", nil)
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("%s %q: status %d, want %d", tc.method, tc.auth, rec.Code, tc.code)
		}
	}
	// With no tasks, the list is empty, not null.
	mux = http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{AuthToken: "token", TaskTopic: TaskTopicRoutes{TaskReader: NewMemoryStore(10)}})
	req = httptest.NewRequest(http.MethodGet, "/topics/activity", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var empty map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if len(empty) != 2 || string(empty["topics"]) != "[]" || len(empty["now"]) == 0 {
		t.Fatalf("empty body = %q", rec.Body.String())
	}
}

// The runtime's own topics (Awareness, Agent Link agents') count too, though a plain task list
// leaves them out.
func TestTopicActivityIncludesTheRuntimesOwnTopics(t *testing.T) {
	store, err := NewConsoleFileStore(ConsoleFileStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	agentTopic := AgentLinkTopicID("inst_0123456789abcdef0123456789abcdef")
	for _, task := range []TaskInfo{
		{ID: "hb", TopicID: ConsoleAwarenessTopicID, Status: TaskRunning},
		{ID: "al", TopicID: agentTopic, Status: TaskPending},
		{ID: "chat", TopicID: "t1", Status: TaskRunning},
	} {
		task.CreatedAt, task.Task = now, "x"
		if err := store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}
	got := topicActivity(store, nil)
	want := []TopicActivity{
		{ID: agentTopic, Status: "pending", Pending: 1},
		{ID: ConsoleAwarenessTopicID, Status: "running", Running: 1},
		{ID: "t1", Status: "running", Running: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("activity = %+v", got)
	}
	if plain := store.List(TaskListOptions{Status: TaskRunning, Limit: 10}); len(plain) != 1 || plain[0].ID != "chat" {
		t.Fatalf("plain list = %+v", plain)
	}
}

func TestTopicActivityCompletionAndTaskHistory(t *testing.T) {
	for _, status := range []TaskStatus{TaskDone, TaskFailed, TaskCanceled} {
		t.Run(string(status), func(t *testing.T) {
			store := NewMemoryStore(10)
			now := time.Now().UTC()
			task := TaskInfo{ID: "task", TopicID: "topic", CreatedAt: now, Status: TaskRunning}
			if err := store.Upsert(task); err != nil {
				t.Fatal(err)
			}
			if got := topicActivity(store, nil); len(got) != 1 || got[0].Status != "running" {
				t.Fatalf("running: %+v", got)
			}
			if err := store.Update(task.ID, func(info *TaskInfo) { info.Status = status; info.FinishedAt = &now }); err != nil {
				t.Fatal(err)
			}
			got := topicActivity(store, nil)
			if len(got) != 1 || got[0].Status != "" {
				t.Fatalf("terminal: %+v", got)
			}
			if (got[0].LatestDoneTaskID == task.ID) != (status == TaskDone) {
				t.Fatalf("completion: %+v", got)
			}
			persisted, ok := store.Get(task.ID)
			if !ok || persisted.Status != status || persisted.FinishedAt == nil {
				t.Fatalf("history changed: %+v", persisted)
			}
		})
	}
}

func TestTopicActivityPagesHistoryAndUsesCompletionOrder(t *testing.T) {
	store := NewMemoryStore(1000)
	start := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	// The oldest created task finishes last, beyond the first page of task history.
	finished := start.Add(time.Hour)
	for i := 0; i < 250; i++ {
		task := TaskInfo{ID: fmt.Sprintf("task-%03d", i), TopicID: "topic", CreatedAt: start.Add(time.Duration(i) * time.Second), Status: TaskDone}
		if i == 0 {
			task.FinishedAt = &finished
		}
		if err := store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Upsert(TaskInfo{ID: "queued", TopicID: "topic", CreatedAt: start, Status: TaskQueued}); err != nil {
		t.Fatal(err)
	}
	got := topicActivity(store, nil)
	if len(got) != 1 || got[0].LatestDoneTaskID != "task-000" || !got[0].LatestDoneAt.Equal(finished) || got[0].Status != "running" || got[0].Running != 1 {
		t.Fatalf("activity = %+v", got)
	}
}

// Running TODO runs count, whether their schedule or Run now started them: not queued or finished
// ones, not other tasks, and not by the topic ID alone.
func TestTopicActivityCountsRunningTodoRuns(t *testing.T) {
	scheduled := TaskTrigger{Source: "console", Event: CronRunTriggerEvent, Ref: CronRunTriggerRefSchedule}
	manual := TaskTrigger{Source: "console", Event: CronRunTriggerEvent, Ref: CronRunTriggerRefManual}
	chat := TaskTrigger{Source: "ui", Event: "chat_submit"}
	heartbeat := TaskTrigger{Source: "console", Event: "awareness_heartbeat"}
	type task struct {
		id, topic string
		status    TaskStatus
		trigger   TaskTrigger
	}
	cron := func(name string) string { return CronTopicID(name) }
	for _, tc := range []struct {
		name  string
		tasks []task
		want  map[string]int
	}{
		{"none", []task{
			{"q", cron("a"), TaskQueued, scheduled},
			{"p", cron("a"), TaskPending, scheduled},
			{"d", cron("a"), TaskDone, scheduled},
			{"f", cron("a"), TaskFailed, scheduled},
			{"c", cron("a"), TaskCanceled, scheduled},
			{"mq", cron("a"), TaskQueued, manual},
			{"chat", "t1", TaskRunning, chat},
			{"hb", ConsoleAwarenessTopicID, TaskRunning, heartbeat},
			{"untriggered", cron("b"), TaskRunning, TaskTrigger{}},
		}, map[string]int{}},
		{"one", []task{
			{"s", cron("a"), TaskRunning, scheduled},
			{"q", cron("a"), TaskQueued, scheduled},
		}, map[string]int{cron("a"): 1}},
		{"run now", []task{
			{"m", cron("a"), TaskRunning, manual},
		}, map[string]int{cron("a"): 1}},
		{"several topics and a mixed one", []task{
			{"s1", cron("a"), TaskRunning, scheduled},
			{"m1", cron("a"), TaskRunning, manual},
			{"s2", cron("b"), TaskRunning, scheduled},
			{"s3", cron("b"), TaskRunning, scheduled},
			{"chat", "t1", TaskRunning, chat},
		}, map[string]int{cron("a"): 2, cron("b"): 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stores := map[string]interface {
				TaskReader
				RecordTaskUpsert(TaskInfo, TaskTrigger) error
			}{}
			console, err := NewConsoleFileStore(ConsoleFileStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			file, err := NewFileTaskStore(FileTaskStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			stores["console"], stores["file"] = console, file
			for name, store := range stores {
				now := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
				for _, item := range tc.tasks {
					info := TaskInfo{ID: item.id, TopicID: item.topic, Status: item.status, Task: "x", CreatedAt: now}
					if err := store.RecordTaskUpsert(info, item.trigger); err != nil {
						t.Fatal(err)
					}
				}
				got := map[string]int{}
				for _, item := range topicActivity(store, nil) {
					if item.CronRunning > 0 {
						got[item.ID] = item.CronRunning
					}
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("%s: cron running = %v, want %v", name, got, tc.want)
				}
			}
		})
	}
}

// The old status and counts stay as they were, and finishing the last running TODO run clears the
// count, whatever the run ended as.
func TestTopicActivityCronRunningKeepsStatusAndClearsWhenRunsEnd(t *testing.T) {
	for _, status := range []TaskStatus{TaskDone, TaskFailed, TaskCanceled} {
		t.Run(string(status), func(t *testing.T) {
			store, err := NewConsoleFileStore(ConsoleFileStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
			trigger := TaskTrigger{Source: "console", Event: CronRunTriggerEvent, Ref: CronRunTriggerRefSchedule}
			topic := CronTopicID("a")
			for _, id := range []string{"s1", "s2"} {
				if err := store.RecordTaskUpsert(TaskInfo{ID: id, TopicID: topic, Status: TaskRunning, Task: "x", CreatedAt: now}, trigger); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.RecordTaskUpsert(TaskInfo{ID: "q", TopicID: topic, Status: TaskQueued, Task: "x", CreatedAt: now}, trigger); err != nil {
				t.Fatal(err)
			}
			want := []TopicActivity{{ID: topic, Status: "running", Running: 3, Queued: 1, CronRunning: 2}}
			if got := topicActivity(store, nil); !reflect.DeepEqual(got, want) {
				t.Fatalf("running = %+v", got)
			}
			finish := func(id string) {
				t.Helper()
				if err := store.RecordTaskUpdate(id, TaskTrigger{}, func(info *TaskInfo) { info.Status = status; info.FinishedAt = &now }); err != nil {
					t.Fatal(err)
				}
			}
			finish("s1")
			if got := topicActivity(store, nil); len(got) != 1 || got[0].CronRunning != 1 || got[0].Running != 2 {
				t.Fatalf("one of two finished: %+v", got)
			}
			finish("s2")
			if got := topicActivity(store, nil); len(got) != 1 || got[0].CronRunning != 0 || got[0].Running != 1 || got[0].Status != "running" {
				t.Fatalf("last finished: %+v", got)
			}
			// The queued run starting counts once it runs.
			if err := store.RecordTaskUpdate("q", TaskTrigger{}, func(info *TaskInfo) { info.Status = TaskRunning }); err != nil {
				t.Fatal(err)
			}
			if got := topicActivity(store, nil); len(got) != 1 || got[0].CronRunning != 1 {
				t.Fatalf("queued started: %+v", got)
			}
		})
	}
}

// Running runs beyond the first page of task history still count, and a reader that keeps no
// triggers reports none.
func TestTopicActivityCronRunningPagesHistory(t *testing.T) {
	store, err := NewFileTaskStore(FileTaskStoreOptions{MaxItems: 1000})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
	trigger := TaskTrigger{Source: "console", Event: CronRunTriggerEvent, Ref: CronRunTriggerRefSchedule}
	if err := store.RecordTaskUpsert(TaskInfo{ID: "oldest", TopicID: CronTopicID("old"), Status: TaskRunning, Task: "x", CreatedAt: start}, trigger); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 250; i++ {
		info := TaskInfo{ID: fmt.Sprintf("task-%03d", i), TopicID: "topic", Status: TaskDone, Task: "x", CreatedAt: start.Add(time.Duration(i) * time.Second)}
		if err := store.RecordTaskUpsert(info, TaskTrigger{Source: "ui", Event: "chat_submit"}); err != nil {
			t.Fatal(err)
		}
	}
	var got int
	for _, item := range topicActivity(store, nil) {
		got += item.CronRunning
	}
	if got != 1 {
		t.Fatalf("cron running = %d", got)
	}

	memory := NewMemoryStore(10)
	if err := memory.Upsert(TaskInfo{ID: "s", TopicID: CronTopicID("a"), Status: TaskRunning, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	if activity := topicActivity(memory, nil); len(activity) != 1 || activity[0].CronRunning != 0 || activity[0].Running != 1 {
		t.Fatalf("memory = %+v", activity)
	}
}

// A running task whose run waits on the answer to its question is waiting, on the topic and on
// the task itself; queued, pending and finished tasks never are, whatever the run says.
func TestTopicActivityAndTasksShowAWaitingAnswer(t *testing.T) {
	store := NewMemoryStore(100)
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	for i, task := range []TaskInfo{
		{ID: "ask", TopicID: "alpha", Status: TaskRunning},
		{ID: "work", TopicID: "alpha", Status: TaskRunning},
		{ID: "queued", TopicID: "beta", Status: TaskQueued},
		{ID: "ask2", TopicID: "gamma", Status: TaskRunning},
		{ID: "approve", TopicID: "gamma", Status: TaskPending},
		{ID: "done", TopicID: "delta", Status: TaskDone},
		{ID: "failed", TopicID: "delta", Status: TaskFailed},
		{ID: "canceled", TopicID: "delta", Status: TaskCanceled},
	} {
		task.CreatedAt = now.Add(time.Duration(i) * time.Second)
		if err := store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}
	// What the run control says: these runs wait on an answer (the stale ones are not running).
	waiting := map[string]bool{"ask": true, "ask2": true, "queued": true, "approve": true, "done": true, "failed": true, "canceled": true}
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{AuthToken: "token", TaskTopic: TaskTopicRoutes{
		TaskReader:     store,
		AwaitingAnswer: func(taskID string) bool { return waiting[taskID] },
	}})
	get := func(t *testing.T, path string, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d: %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}

	var activity struct {
		Topics []TopicActivity `json:"topics"`
	}
	get(t, "/topics/activity", &activity)
	want := []TopicActivity{
		{ID: "alpha", Status: "waiting", Running: 2, Waiting: 1},
		{ID: "beta", Status: "running", Running: 1, Queued: 1},
		{ID: "delta", LatestOutcome: "error"},
		{ID: "gamma", Status: "pending", Running: 1, Pending: 1, Waiting: 1},
	}
	// delta's latest completion is the done task.
	want[2].LatestDoneTaskID = "done"
	doneAt := now.Add(5 * time.Second)
	want[2].LatestDoneAt = &doneAt
	if !reflect.DeepEqual(activity.Topics, want) {
		t.Fatalf("topics = %+v", activity.Topics)
	}

	var list struct {
		Items []TaskInfo `json:"items"`
	}
	get(t, "/tasks?limit=50", &list)
	if len(list.Items) != 8 {
		t.Fatalf("tasks = %+v", list.Items)
	}
	for _, task := range list.Items {
		if want := task.ID == "ask" || task.ID == "ask2"; task.AwaitingAnswer != want {
			t.Fatalf("task %s (%s) awaiting_answer = %v, want %v", task.ID, task.Status, task.AwaitingAnswer, want)
		}
	}
	for id, want := range map[string]bool{"ask": true, "work": false, "queued": false, "approve": false, "done": false} {
		var task TaskInfo
		get(t, "/tasks/"+id, &task)
		if task.AwaitingAnswer != want {
			t.Fatalf("GET /tasks/%s awaiting_answer = %v, want %v", id, task.AwaitingAnswer, want)
		}
	}
	// The answer came: the task runs on, and nothing of the wait was stored.
	waiting["ask"] = false
	var task TaskInfo
	get(t, "/tasks/ask", &task)
	if task.AwaitingAnswer || task.Status != TaskRunning {
		t.Fatalf("answered task = %+v", task)
	}
	if stored, _ := store.Get("ask2"); stored.AwaitingAnswer {
		t.Fatal("the store kept awaiting_answer")
	}
	activity.Topics = nil
	get(t, "/topics/activity", &activity)
	if got := activity.Topics[0]; got.ID != "alpha" || got.Status != "running" || got.Waiting != 0 {
		t.Fatalf("alpha after the answer = %+v", got)
	}

	// Without the runtime's run control, nothing waits.
	plain := http.NewServeMux()
	RegisterRoutes(plain, RoutesOptions{AuthToken: "token", TaskTopic: TaskTopicRoutes{TaskReader: store}})
	req := httptest.NewRequest(http.MethodGet, "/tasks/ask2", nil)
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	plain.ServeHTTP(rec, req)
	if body := rec.Body.String(); strings.Contains(body, "awaiting_answer") {
		t.Fatalf("plain body = %s", body)
	}
}

// A running task's questions and approval cards, which its record holds only once it ends, come
// with GET /tasks/{id}, so a client that polls can answer them; what the record holds wins, and a
// task that is not running gets nothing.
func TestTaskDetailAddsTheRunningTasksLiveResult(t *testing.T) {
	store := NewMemoryStore(100)
	now := time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)
	for _, task := range []TaskInfo{
		{ID: "ask", Status: TaskRunning, CreatedAt: now},
		{ID: "kept", Status: TaskRunning, CreatedAt: now, Result: map[string]any{"questions": "record", "final": "x"}},
		{ID: "done", Status: TaskDone, CreatedAt: now},
	} {
		if err := store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}
	live := map[string]any{"questions": []any{map[string]any{"id": "q1", "status": "open"}}, "elevations": []any{"e1"}}
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{AuthToken: "token", TaskTopic: TaskTopicRoutes{
		TaskReader: store,
		LiveResult: func(string) map[string]any { return live },
	}})
	get := func(id string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/tasks/"+id, nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /tasks/%s: status %d", id, rec.Code)
		}
		var task struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
			t.Fatal(err)
		}
		return task.Result
	}
	if result := get("ask"); len(result) != 2 || result["elevations"] == nil {
		t.Fatalf("running task result = %+v", result)
	} else if questions, _ := result["questions"].([]any); len(questions) != 1 {
		t.Fatalf("running task questions = %+v", result["questions"])
	}
	if result := get("kept"); result["questions"] != "record" || result["final"] != "x" || result["elevations"] == nil {
		t.Fatalf("record's result = %+v", result)
	}
	if result := get("done"); result != nil {
		t.Fatalf("done task result = %+v", result)
	}
	// The record itself is unchanged.
	if info, _ := store.Get("ask"); info.Result != nil {
		t.Fatalf("stored result = %+v", info.Result)
	}
}

// A run that found nothing to do is not the topic's latest completion, so the topic is not marked
// unread for it; the completion before it stays the latest one.
func TestTopicActivitySkipsQuietRuns(t *testing.T) {
	store := NewMemoryStore(10)
	topic := CronTopicID("todo")
	at := func(minute int) *time.Time {
		value := time.Date(2026, 11, 16, 9, minute, 0, 0, time.UTC)
		return &value
	}
	add := func(id string, minute int, status TaskStatus, outcome string) {
		t.Helper()
		result := map[string]any{"final": map[string]any{"output": "ok"}}
		if outcome != "" {
			result[TaskResultOutcomeKey] = outcome
		}
		if err := store.Upsert(TaskInfo{ID: id, TopicID: topic, Status: status, CreatedAt: *at(minute), FinishedAt: at(minute), Result: result}); err != nil {
			t.Fatal(err)
		}
	}
	latest := func() string {
		t.Helper()
		got := topicActivity(store, nil)
		if len(got) != 1 {
			t.Fatalf("activity = %+v", got)
		}
		return got[0].LatestDoneTaskID
	}
	add("quiet-1", 0, TaskDone, TaskOutcomeNothing)
	if got := latest(); got != "" {
		t.Fatalf("latest with only a quiet run = %q", got)
	}
	add("built", 1, TaskDone, TaskOutcomeResult)
	add("quiet-2", 2, TaskDone, TaskOutcomeNothing)
	add("quiet-3", 3, TaskDone, TaskOutcomeNothing)
	if got := latest(); got != "built" {
		t.Fatalf("latest after quiet runs = %q, want built", got)
	}
	add("problem", 4, TaskDone, TaskOutcomeProblem)
	if got := latest(); got != "problem" {
		t.Fatalf("latest after a problem run = %q", got)
	}
	add("unchecked", 5, TaskDone, "")
	if got := latest(); got != "unchecked" {
		t.Fatalf("latest after an unchecked run = %q", got)
	}
}

// What a topic waits for is told apart from work that only waits its turn: queued tasks are counted
// beside the running ones, and a pending task counts as an approval only while it names one.
func TestTopicActivityTellsQueuedTasksAndApprovalsApart(t *testing.T) {
	store := NewMemoryStore(100)
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	for _, task := range []TaskInfo{
		{ID: "a1", TopicID: "approval", Status: TaskPending, ApprovalRequestID: "apr_1"},
		{ID: "a2", TopicID: "approval", Status: TaskPending, ApprovalRequestID: " "},
		{ID: "b1", TopicID: "pending", Status: TaskPending},
		{ID: "c1", TopicID: "queued", Status: TaskQueued},
		{ID: "d1", TopicID: "mixed", Status: TaskRunning},
		{ID: "d2", TopicID: "mixed", Status: TaskQueued},
		{ID: "d3", TopicID: "mixed", Status: TaskQueued},
		// An ended task's approval is no longer one to decide.
		{ID: "e1", TopicID: "ended", Status: TaskCanceled, ApprovalRequestID: "apr_2"},
	} {
		task.CreatedAt = now
		if err := store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}
	want := []TopicActivity{
		{ID: "approval", Status: "pending", Pending: 2, Approvals: 1},
		{ID: "ended", LatestOutcome: "error"},
		{ID: "mixed", Status: "running", Running: 3, Queued: 2},
		{ID: "pending", Status: "pending", Pending: 1},
		{ID: "queued", Status: "running", Running: 1, Queued: 1},
	}
	got := topicActivity(store, nil)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("activity = %+v", got)
	}
	// Both counts are always there: an earlier runtime is one that sends neither.
	raw, err := json.Marshal(got[1])
	if err != nil {
		t.Fatal(err)
	}
	if body := string(raw); !strings.Contains(body, `"queued":0`) || !strings.Contains(body, `"approvals":0`) {
		t.Fatalf("body = %s", body)
	}
}

func TestTopicActivityLatestOutcome(t *testing.T) {
	store := NewMemoryStore(100)
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(sec int) *time.Time {
		v := base.Add(time.Duration(sec) * time.Second)
		return &v
	}
	quiet := map[string]any{"final": map[string]any{"output": "ok"}, TaskResultOutcomeKey: TaskOutcomeNothing}

	for _, task := range []TaskInfo{
		// done_then_error: LatestDone* stays on d1, LatestOutcome reflects newer failure f2.
		{ID: "d1", TopicID: "done_then_error", Status: TaskDone, CreatedAt: *at(1), FinishedAt: at(10)},
		{ID: "f2", TopicID: "done_then_error", Status: TaskFailed, CreatedAt: *at(2), FinishedAt: at(20)},
		{ID: "q3", TopicID: "done_then_error", Status: TaskDone, CreatedAt: *at(3), FinishedAt: at(30), Result: quiet},

		// error_then_done: older failure superseded by newer non-quiet done.
		{ID: "c1", TopicID: "error_then_done", Status: TaskCanceled, CreatedAt: *at(1), FinishedAt: at(15)},
		{ID: "d2", TopicID: "error_then_done", Status: TaskDone, CreatedAt: *at(2), FinishedAt: at(25)},
		{ID: "q3b", TopicID: "error_then_done", Status: TaskDone, CreatedAt: *at(3), FinishedAt: at(35), Result: quiet},

		// tie_break: same FinishedAt timestamp uses lexicographic task ID tie-break.
		{ID: "t_a", TopicID: "tie_break", Status: TaskFailed, CreatedAt: *at(5), FinishedAt: at(10)},
		{ID: "t_b", TopicID: "tie_break", Status: TaskDone, CreatedAt: *at(1), FinishedAt: at(10)},

		// quiet_only: quiet completions leave both LatestDoneTaskID and LatestOutcome empty.
		{ID: "q_only", TopicID: "quiet_only", Status: TaskDone, CreatedAt: *at(1), FinishedAt: at(5), Result: quiet},
	} {
		if err := store.Upsert(task); err != nil {
			t.Fatal(err)
		}
	}

	got := map[string]TopicActivity{}
	for _, item := range topicActivity(store, nil) {
		got[item.ID] = item
	}

	if item := got["done_then_error"]; item.LatestDoneTaskID != "d1" || item.LatestOutcome != "error" {
		t.Fatalf("done_then_error = %+v", item)
	}
	if item := got["error_then_done"]; item.LatestDoneTaskID != "d2" || item.LatestOutcome != "done" {
		t.Fatalf("error_then_done = %+v", item)
	}
	if item := got["tie_break"]; item.LatestDoneTaskID != "t_b" || item.LatestOutcome != "done" {
		t.Fatalf("tie_break = %+v", item)
	}
	if item := got["quiet_only"]; item.LatestDoneTaskID != "" || item.LatestOutcome != "" {
		t.Fatalf("quiet_only = %+v", item)
	}
}
