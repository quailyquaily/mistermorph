package daemonruntime

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/pluginservice"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
)

func resolveRuntimePluginPaths(opts RoutesOptions) runtimepaths.Paths {
	if opts.RuntimePaths != (runtimepaths.Paths{}) {
		return opts.RuntimePaths
	}
	return runtimepaths.FromReader(agentsettings.NewReaderSnapshot(opts.AgentSettingsReader))
}

func syncRuntimePluginServices(ctx context.Context, logger *slog.Logger, paths runtimepaths.Paths) {
	stateDir := strings.TrimSpace(paths.StateDir)
	if stateDir == "" {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(paths.PluginsDir) == "" {
		pluginservice.For(stateDir).Close()
		plugintools.For(stateDir).Close()
		return
	}
	pluginservice.For(stateDir).Reconcile(ctx, logger)
}

func acquireRuntimePluginServices(ctx context.Context, logger *slog.Logger, opts RoutesOptions) func() {
	paths := resolveRuntimePluginPaths(opts)
	stateDir := strings.TrimSpace(paths.StateDir)
	if stateDir == "" {
		return func() {}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return pluginservice.For(stateDir).Acquire(ctx, strings.TrimSpace(paths.PluginsDir) != "", logger, func() {
		plugintools.For(stateDir).Close()
	})
}

// registerRuntimePluginRoutes serves the Console's Plugins page: the plugins installed in this
// runtime's state folder.
func registerRuntimePluginRoutes(mux *http.ServeMux, authToken string, paths runtimepaths.Paths, liveReader agentsettings.Reader, hasExplicitPaths bool, submit SubmitFunc, workspaceGet WorkspaceGetFunc) {
	currentPaths := func() runtimepaths.Paths {
		if !hasExplicitPaths && liveReader != nil {
			if live := runtimepaths.FromReader(agentsettings.NewReaderSnapshot(liveReader)); strings.TrimSpace(live.StateDir) != "" {
				return live
			}
		}
		return paths
	}
	handler := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir:  paths.StateDir,
		Active:    func() bool { return strings.TrimSpace(currentPaths().PluginsDir) != "" },
		Workspace: PluginCanvasWorkspace(workspaceGet),
		LegacyConfigKeys: func(p *plugins.Plugin) []string {
			var reader slacklegacy.TokenReader
			if liveReader != nil {
				reader = agentsettings.NewReaderSnapshot(liveReader)
			}
			if whatsapplegacy.IsBuiltin(p) {
				return whatsapplegacy.FallbackKeys(reader, p)
			}
			if larklegacy.IsBuiltin(p) {
				return larklegacy.FallbackKeys(larkLegacyReader(liveReader), plugins.NewStore(currentPaths().StateDir), p)
			}
			return slacklegacy.FallbackKeys(reader, plugins.NewStore(currentPaths().StateDir), p)
		},
		// Lark's allowlist, group mode and API address may still be where the Go runtime read them:
		// the page shows, and saves over, the values the channel runs with.
		ConfigFallback: func(_ context.Context, store *plugins.Store, p *plugins.Plugin) map[string]any {
			if !larklegacy.IsBuiltin(p) {
				return nil
			}
			return larklegacy.ConfigFallback(store, p, larkLegacyReader(liveReader))
		},
		StartTask: func(ctx context.Context, task plugins.CanvasTask) (plugins.CanvasTaskResult, error) {
			return StartPluginCanvasTask(ctx, submit, task)
		},
		OnChange: func() {
			syncRuntimePluginServices(context.Background(), slog.Default(), currentPaths())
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
// page is open beside. The task's trigger says a canvas sent it: the runtime then gives the run
// the canvas's instructions and treats the arguments as data (plugins.CanvasTaskPrompt), and adds
// it to no run in progress.
func StartPluginCanvasTask(ctx context.Context, submit SubmitFunc, task plugins.CanvasTask) (plugins.CanvasTaskResult, error) {
	if submit == nil {
		return plugins.CanvasTaskResult{}, plugins.NewCanvasError(http.StatusServiceUnavailable, "no_runner", "this runtime cannot start tasks")
	}
	topicID := strings.TrimSpace(task.TopicID)
	resp, err := submit(ctx, SubmitTaskRequest{
		Task:    task.Task,
		TopicID: topicID,
		Trigger: &TaskTrigger{Source: plugins.CanvasTriggerSource, Event: plugins.CanvasTriggerEvent, Ref: task.TriggerRef},
	})
	if err != nil {
		if message, ok := badRequestMessage(err); ok {
			return plugins.CanvasTaskResult{}, plugins.NewCanvasError(http.StatusBadRequest, "task_refused", message)
		}
		return plugins.CanvasTaskResult{}, plugins.NewCanvasError(http.StatusServiceUnavailable, "task_start", strings.TrimSpace(err.Error()))
	}
	if started := strings.TrimSpace(resp.TopicID); started != "" {
		topicID = started
	}
	return plugins.CanvasTaskResult{TaskID: strings.TrimSpace(resp.ID), TopicID: topicID}, nil
}

// PluginCanvasWorkspace is a runtime's workspace lookup as the plugin routes take it, for the
// plugins that declare the "workspace" capability. A lookup that fails stays a failure: a chat
// whose workspace is not known is not a chat without one. nil where chats have no workspaces.
func PluginCanvasWorkspace(get WorkspaceGetFunc) plugins.CanvasWorkspaceFunc {
	if get == nil {
		return nil
	}
	return func(ctx context.Context, topicID string) (string, string, error) {
		resolution, err := get(ctx, topicID)
		if err != nil {
			return "", "", err
		}
		return resolution.WorkspaceDir, resolution.Source, nil
	}
}

// larkLegacySettings are the runtime's settings as the legacy lark.* keys are read from them: a
// snapshot for the values, and the settings themselves for whether a key was written in the
// config, which a snapshot (every key of it is one somebody merged in) cannot tell.
type larkLegacySettings struct {
	*agentsettings.ReaderSnapshot
	live agentsettings.Reader
}

// InConfig reports whether key is in the runtime's config, not merely a default.
func (s larkLegacySettings) InConfig(key string) bool {
	in, ok := s.live.(interface{ InConfig(string) bool })
	return ok && in.InConfig(key)
}

// larkLegacyReader is the runtime's settings for the legacy lark.* keys; nil when the runtime has
// none.
func larkLegacyReader(liveReader agentsettings.Reader) larklegacy.ConfigReader {
	if liveReader == nil {
		return nil
	}
	return larkLegacySettings{ReaderSnapshot: agentsettings.NewReaderSnapshot(liveReader), live: liveReader}
}
