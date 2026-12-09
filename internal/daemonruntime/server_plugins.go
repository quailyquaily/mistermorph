package daemonruntime

import (
	"context"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
)

// registerRuntimePluginRoutes serves the Console's Plugins page: the plugins installed in this
// runtime's state folder.
func registerRuntimePluginRoutes(mux *http.ServeMux, authToken string, paths runtimepaths.Paths, submit SubmitFunc) {
	handler := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir: paths.StateDir,
		Active:   func() bool { return paths.PluginsDir != "" },
		StartTask: func(ctx context.Context, task plugins.CanvasTask) (plugins.CanvasTaskResult, error) {
			return StartPluginCanvasTask(ctx, submit, task)
		},
	})
	for path, serve := range handler.Routes() {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !checkAuth(r, authToken) {
				writeRuntimeAuthError(w)
				return
			}
			serve(w, r)
		})
	}
}

// StartPluginCanvasTask starts the task of a checked action of a plugin's page in the chat the
// page is open beside. Its trigger is a canvas's, as a skill's canvas action has: the runtime
// gives the run the canvas's instructions (plugins.CanvasTaskPrompt) and adds it to no run in
// progress.
func StartPluginCanvasTask(ctx context.Context, submit SubmitFunc, task plugins.CanvasTask) (plugins.CanvasTaskResult, error) {
	started, err := StartSkillCanvasTask(ctx, submit, agentsettings.SkillCanvasRun{
		SkillID:    plugins.CanvasRefPrefix + task.Plugin,
		Action:     task.Action,
		TopicID:    strings.TrimSpace(task.TopicID),
		Task:       task.Task,
		TriggerRef: task.TriggerRef,
	})
	return plugins.CanvasTaskResult{TaskID: started.TaskID, TopicID: started.TopicID}, err
}
