package daemonruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
)

func registerRuntimeAgentSettingsRoutes(
	mux *http.ServeMux,
	authToken string,
	owner agentsettings.Owner,
	reader agentsettings.Reader,
	submit SubmitFunc,
) {
	if owner == nil {
		owner = agentsettings.NewReadOnlyOwner(reader, "runtime settings are read-only: settings writer is unavailable")
	}
	handler := agentsettings.NewHandler(agentsettings.HandlerOptions{
		Owner: owner,
		SkillCanvasRun: func(ctx context.Context, run agentsettings.SkillCanvasRun) (agentsettings.SkillCanvasRunResult, error) {
			return StartSkillCanvasTask(ctx, submit, run)
		},
	})
	register := func(path string, serve func(http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !checkAuth(r, authToken) {
				writeRuntimeAuthError(w)
				return
			}
			serve(w, r)
		})
	}
	register("/settings/agent", handler.Settings)
	register("/settings/agent/models", handler.Models)
	register("/settings/agent/test", handler.Test)
	register("/settings/agent/skills", handler.Skills)
	register("/settings/agent/skills/detail", handler.SkillDetail)
	register("/settings/agent/skills/dir", handler.SkillDir)
	register("/settings/agent/skills/file", handler.SkillFile)
	register("/settings/agent/skills/store", handler.SkillStore)
	register("/settings/agent/skills/remove", handler.RemoveSkillRoute)
	register("/settings/agent/skills/update", handler.UpdateSkillRoute)
	register("/settings/agent/skills/canvas", handler.SkillCanvas)
	register("/settings/agent/skills/canvas/state", handler.SkillCanvasState)
	register("/settings/agent/skills/canvas/action", handler.SkillCanvasAction)
}

// StartSkillCanvasTask starts the task of a checked canvas action in the chat the canvas is open
// in. The task's trigger says a canvas sent it: the runtime then gives the run the canvas's
// instructions and treats the arguments as data (agentsettings.SkillCanvasTaskPrompt), and adds
// it to no run in progress.
func StartSkillCanvasTask(ctx context.Context, submit SubmitFunc, run agentsettings.SkillCanvasRun) (agentsettings.SkillCanvasRunResult, error) {
	if submit == nil {
		return agentsettings.SkillCanvasRunResult{}, &agentsettings.SkillCanvasError{Status: http.StatusServiceUnavailable, Code: "no_runner", Message: "this runtime cannot start tasks"}
	}
	resp, err := submit(ctx, SubmitTaskRequest{
		Task:    run.Task,
		TopicID: run.TopicID,
		Trigger: &TaskTrigger{Source: agentsettings.SkillCanvasTriggerSource, Event: agentsettings.SkillCanvasTriggerEvent, Ref: run.TriggerRef},
	})
	if err != nil {
		if message, ok := badRequestMessage(err); ok {
			return agentsettings.SkillCanvasRunResult{}, &agentsettings.SkillCanvasError{Status: http.StatusBadRequest, Code: "task_refused", Message: message}
		}
		return agentsettings.SkillCanvasRunResult{}, &agentsettings.SkillCanvasError{Status: http.StatusServiceUnavailable, Code: "task_start", Message: strings.TrimSpace(err.Error())}
	}
	topicID := strings.TrimSpace(resp.TopicID)
	if topicID == "" {
		topicID = run.TopicID
	}
	return agentsettings.SkillCanvasRunResult{TaskID: strings.TrimSpace(resp.ID), TopicID: topicID}, nil
}

func writeRuntimeAuthError(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("Vary", "Authorization")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": "unauthorized"})
}
