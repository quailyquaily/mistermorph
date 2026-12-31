package daemonruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chattrace"
)

func TestQueuedOperationRoutes(t *testing.T) {
	mux := http.NewServeMux()
	var submitted []SubmitTaskRequest
	RegisterRoutes(mux, RoutesOptions{Mode: "console", AuthToken: "secret", TaskTopic: TaskTopicRoutes{
		Submit: func(_ context.Context, req SubmitTaskRequest) (SubmitTaskResponse, error) {
			submitted = append(submitted, req)
			return SubmitTaskResponse{ID: "queued", TopicID: req.TopicID, Status: TaskQueued}, nil
		},
	}})
	for _, tc := range []struct {
		path, body string
		kind       chatcommands.OperationKind
		code       int
	}{
		{"/topics/t/clear", "", chatcommands.Clear, 200},
		{"/topics/t/compact", `{"llm_profile":"fast"}`, chatcommands.Compact, 200},
		{"/workspace/init", `{"topic_id":"t","force":true}`, chatcommands.ForceInit, 200},
		{"/workspace/init", `{"topic_id":"t"}`, chatcommands.Init, 200},
		{"/tasks", `{"topic_id":"t","task":"/clear","think":true}`, chatcommands.Prompt, 200},
		{"/topics/t/clear", `{"topic_id":"other"}`, 0, 400},
		{"/workspace/init", `{"force":"false"}`, 0, 400},
		{"/topics/t/compact", `{}{}`, 0, 400},
		{"/topics/t/clear", "", 0, 401},
	} {
		n := len(submitted)
		req := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		if tc.code != 401 {
			req.Header.Set("Authorization", "Bearer secret")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body)
		}
		if tc.code != 200 {
			if n != len(submitted) {
				t.Fatal("invalid request submitted")
			}
			continue
		}
		if len(submitted) != n+1 {
			t.Fatal("expected a single task")
		}
		got := submitted[n]
		if got.TopicID != "t" || got.Operation.Kind != tc.kind {
			t.Fatalf("%s: %+v", tc.path, got)
		}
		if tc.path == "/tasks" {
			if !got.Think || got.Task != "/clear" {
				t.Fatal("lost the literal think prompt")
			}
		} else if got.Task != "" {
			t.Fatal("operation was converted to task text")
		}
		if tc.kind == chatcommands.Compact && got.LLMProfile != "fast" {
			t.Fatal("lost the model profile")
		}

	}
}

type inspectionReader struct{ task TaskInfo }

func (r inspectionReader) Get(id string) (*TaskInfo, bool) { return &r.task, id == r.task.ID }
func (r inspectionReader) List(TaskListOptions) []TaskInfo { return nil }

func TestTaskAgentRoutes(t *testing.T) {
	trace := chattrace.Snapshot{Omitted: 2, Entries: []chattrace.Entry{
		{Event: agent.Event{Kind: agent.EventKindSubtaskStart, TaskID: "a", RunID: "root", Text: "first"}},
		{Event: agent.Event{Kind: agent.EventKindSubtaskStart, TaskID: "b", RunID: "root", Text: "second"}},
		{Event: agent.Event{Kind: agent.EventKindToolDone, RunID: "b", Text: "other output"}},
		{Event: agent.Event{Kind: agent.EventKindSubtaskDone, TaskID: "a", RunID: "root", Status: "done"}},
	}}
	for _, status := range []TaskStatus{TaskRunning, TaskDone} {
		task := TaskInfo{ID: "root", Status: status}
		if status == TaskDone {
			raw, _ := json.Marshal(map[string]any{"trace": trace})
			if err := json.Unmarshal(raw, &task.Result); err != nil {
				t.Fatal(err)
			}
		}
		mux := http.NewServeMux()
		RegisterRoutes(mux, RoutesOptions{Mode: "console", AuthToken: "secret", TaskTopic: TaskTopicRoutes{
			TaskReader: inspectionReader{task}, LiveTrace: func(id string) *chattrace.Snapshot {
				if status != TaskRunning || id != "root" {
					t.Fatal(id)
				}
				return &trace
			},
		}})
		for _, path := range []string{"", "/a", "/missing"} {
			req := httptest.NewRequest("GET", "/tasks/root/agents"+path, nil)
			req.Header.Set("Authorization", "Bearer secret")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			body := w.Body.String()
			if path == "/missing" {
				if w.Code != 404 {
					t.Fatal(w.Code)
				}
				continue
			}
			if w.Code != 200 || strings.Contains(body, "other output") || !strings.Contains(body, `"status":"done"`) {
				t.Fatal(body)
			}
			if path == "" && (!strings.Contains(body, "second") || strings.Contains(body, "entries")) || path == "/a" && (strings.Contains(body, "second") || !strings.Contains(body, "entries")) {
				t.Fatal(body)
			}
		}
	}
}
