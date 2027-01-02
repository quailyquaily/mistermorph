package daemonruntime

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/pluginimage"
	"github.com/quailyquaily/mistermorph/internal/pluginreader"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/pluginservice"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/internal/pricingutil"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
	"github.com/quailyquaily/mistermorph/llm"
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
		if mgr := pluginreader.For(stateDir); mgr != nil {
			mgr.Close()
		}
		return
	}
	if mgr := pluginreader.For(stateDir); mgr != nil {
		mgr.Close()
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
		if mgr := pluginreader.For(stateDir); mgr != nil {
			mgr.Close()
		}
	})
}

// newPluginSecretStore is the system keyring a sign-out deletes a config file's ${secret:...} token
// from; a test puts its own in.
var newPluginSecretStore = func() secref.OSStore { return secref.NewOSStore() }

// runtimeConfigPath is the config file the runtime was started with: the one --config named, else
// the one that was read. "" when the runtime has none.
func runtimeConfigPath(reader agentsettings.Reader) string {
	if reader == nil {
		return ""
	}
	if path := strings.TrimSpace(reader.GetString("config")); path != "" {
		return pathutil.ExpandHomePath(path)
	}
	return strings.TrimSpace(reader.ConfigFileUsed())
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
			if linelegacy.IsBuiltin(p) {
				return linelegacy.FallbackKeys(reader, plugins.NewStore(currentPaths().StateDir), p)
			}
			return slacklegacy.FallbackKeys(reader, plugins.NewStore(currentPaths().StateDir), p)
		},
		ConfigFallback: func(_ context.Context, store *plugins.Store, p *plugins.Plugin) map[string]any {
			// Lark's allowlist, group mode and API address may still be where the Go runtime read
			// them: the page shows, and saves over, the values the channel runs with.
			if larklegacy.IsBuiltin(p) {
				return larklegacy.ConfigFallback(store, p, larkLegacyReader(liveReader))
			}
			// WeChat's bot may still be where the Go runtime's QR login saved it (wechat.*).
			if liveReader != nil && wechatlegacy.IsBuiltin(p) {
				return wechatlegacy.ConfigFallback(agentsettings.NewReaderSnapshot(liveReader), store, p)
			}
			// The mixin.* keys of the Go runtime the built-in Mixin plugin replaced: shown as that
			// plugin's settings until its owner saves others.
			if mixinlegacy.IsBuiltin(p) {
				var reader mixinlegacy.Reader
				if liveReader != nil {
					reader = agentsettings.NewReaderSnapshot(liveReader)
				}
				return mixinlegacy.ConfigFallback(store, p, reader)
			}
			return nil
		},
		// A sign-out of WeChat removes that bot from the config file too: it would be the plugin's
		// again at the next start. Any other plugin's sign-out is as it was.
		AfterLogout: func(ctx context.Context, p *plugins.Plugin) error {
			if !wechatlegacy.IsBuiltin(p) {
				return nil
			}
			var reader wechatlegacy.Reader
			if liveReader != nil {
				reader = agentsettings.NewReaderSnapshot(liveReader)
			}
			_, err := wechatlegacy.SignOutOverHTTP(ctx, p, reader, runtimeConfigPath(liveReader), newPluginSecretStore())
			return err
		},
		StartTask: func(ctx context.Context, task plugins.CanvasTask) (plugins.CanvasTaskResult, error) {
			return StartPluginCanvasTask(ctx, submit, task)
		},
		ModelsCatalog: func(_ context.Context) (any, error) {
			pricingFile := ""
			if liveReader != nil {
				pricingFile = liveReader.GetString("llm.pricing_file")
			}
			catalog, _, err := pricingutil.LoadCatalog(pricingFile, runtimeConfigPath(liveReader))
			if err != nil {
				return nil, err
			}
			return llm.BuildPricedCatalog(catalog), nil
		},
		ImageOp: pluginimage.CanvasImageOp(func(_ *plugins.Plugin) pluginimage.RouteStatus {
			if liveReader == nil {
				return pluginimage.RouteStatus{}
			}
			snap := agentsettings.NewReaderSnapshot(liveReader)
			imgCfg := toolsutil.LoadImageToolsRegisterConfigFromReader(snap)
			return pluginimage.RouteStatus{
				Configured: imgCfg.Configured && strings.TrimSpace(imgCfg.Model) != "",
				Profile:    imgCfg.Profile,
				Provider:   imgCfg.Provider,
				Model:      imgCfg.Model,
			}
		}),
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

// larkLegacyReader is the runtime's settings for the legacy lark.* keys; nil when the runtime has
// none. The snapshot keeps which keys the runtime's config holds, and their values there, so the
// page reads them as the run did (agentsettings.ReaderSnapshot).
func larkLegacyReader(liveReader agentsettings.Reader) larklegacy.ConfigReader {
	if liveReader == nil {
		return nil
	}
	return agentsettings.NewReaderSnapshot(liveReader)
}
