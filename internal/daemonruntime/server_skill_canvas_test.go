package daemonruntime

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
)

// A checked canvas action starts a task in the chat its canvas is open in, marked as a canvas's.
func TestStartSkillCanvasTask(t *testing.T) {
	run := agentsettings.SkillCanvasRun{SkillID: "board", Action: "move_item", TopicID: "t1", Task: "Canvas action `move_item` of $board", TriggerRef: "board#move_item"}
	var got []SubmitTaskRequest
	submit := func(_ context.Context, req SubmitTaskRequest) (SubmitTaskResponse, error) {
		got = append(got, req)
		if req.TopicID == "gone" {
			return SubmitTaskResponse{}, BadRequest("topic not found")
		}
		return SubmitTaskResponse{ID: "task_1", TopicID: req.TopicID}, nil
	}

	result, err := StartSkillCanvasTask(t.Context(), submit, run)
	if err != nil || result.TaskID != "task_1" || result.TopicID != "t1" || len(got) != 1 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	req := got[0]
	if req.Task != run.Task || req.TopicID != "t1" || req.Trigger == nil || req.Trigger.Source != "canvas" || req.Trigger.Event != "canvas_action" || req.Trigger.Ref != "board#move_item" {
		t.Fatalf("request = %+v (%+v)", req, req.Trigger)
	}

	run.TopicID = "gone"
	_, err = StartSkillCanvasTask(t.Context(), submit, run)
	var canvasErr *agentsettings.SkillCanvasError
	if !errors.As(err, &canvasErr) || canvasErr.Status != http.StatusBadRequest || canvasErr.Code != "task_refused" {
		t.Fatalf("refused: %v", err)
	}
	_, err = StartSkillCanvasTask(t.Context(), nil, run)
	if !errors.As(err, &canvasErr) || canvasErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("no runner: %v", err)
	}
}
