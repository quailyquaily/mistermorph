package daemonruntime

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// A checked action of a plugin's page starts a task in the chat the page is open beside, marked
// as a canvas's.
func TestStartPluginCanvasTask(t *testing.T) {
	task := plugins.CanvasTask{Plugin: "board", Action: "move_item", TopicID: "t1", Task: "Canvas action `move_item` of plugin `board`", TriggerRef: "plugin:board#move_item"}
	var got []SubmitTaskRequest
	submit := func(_ context.Context, req SubmitTaskRequest) (SubmitTaskResponse, error) {
		got = append(got, req)
		if req.TopicID == "gone" {
			return SubmitTaskResponse{}, BadRequest("topic not found")
		}
		return SubmitTaskResponse{ID: "task_1", TopicID: req.TopicID}, nil
	}

	result, err := StartPluginCanvasTask(t.Context(), submit, task)
	if err != nil || result.TaskID != "task_1" || result.TopicID != "t1" || len(got) != 1 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	req := got[0]
	if req.Task != task.Task || req.TopicID != "t1" || req.Trigger == nil || req.Trigger.Source != "canvas" || req.Trigger.Event != "canvas_action" || req.Trigger.Ref != "plugin:board#move_item" {
		t.Fatalf("request = %+v (%+v)", req, req.Trigger)
	}

	refusals := []struct {
		name   string
		topic  string
		submit SubmitFunc
		status int
	}{
		{"the chat is gone", "gone", submit, http.StatusBadRequest},
		{"no runner", "t1", nil, http.StatusServiceUnavailable},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			task.TopicID = tc.topic
			_, err := StartPluginCanvasTask(t.Context(), tc.submit, task)
			var withStatus interface{ HTTPStatus() int }
			if !errors.As(err, &withStatus) || withStatus.HTTPStatus() != tc.status {
				t.Fatalf("err = %v, want status %d", err, tc.status)
			}
		})
	}
}
