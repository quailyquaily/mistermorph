package core

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/pluginservice"
	"github.com/quailyquaily/mistermorph/internal/plugintools"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
)

func acquireChannelPluginServices(ctx context.Context, paths runtimepaths.Paths, logger *slog.Logger) func() {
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

func syncChannelPluginServices(ctx context.Context, paths runtimepaths.Paths, logger *slog.Logger) {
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

func BootstrapRuntimeGenerationManager(ctx context.Context, dependencies depsutil.CommonDependencies, opts ChannelBootstrapOptions) (*RuntimeGenerationManager, error) {
	source := dependencies.RuntimeConfigSource
	if source == nil {
		bundle, err := BootstrapChannelRuntime(ctx, dependencies, opts)
		if err != nil {
			return nil, err
		}
		releasePlugins := acquireChannelPluginServices(ctx, dependencies.RuntimePaths, opts.Logger)
		mgr := NewStaticRuntimeGenerationManager(bundle, dependencies.AgentSettingsReader)
		mgr.onClose = releasePlugins
		return mgr, nil
	}
	var releasePlugins func()
	var acquireOnce sync.Once
	build := func(buildCtx context.Context, reader agentsettings.Reader) (ChannelRuntimeBundle, error) {
		generationDependencies, cleanupDependencies, err := depsutil.BuildGenerationDependencies(buildCtx, dependencies, reader)
		if err != nil {
			return ChannelRuntimeBundle{}, err
		}
		generationOptions := opts
		engineTools := engineToolsConfigFromReader(reader, opts.EngineToolsConfig)
		generationOptions.EngineToolsConfig = &engineTools
		bundle, err := BootstrapChannelRuntime(buildCtx, generationDependencies, generationOptions)
		if err != nil {
			cleanupDependencies()
			return ChannelRuntimeBundle{}, err
		}
		placed := false
		acquireOnce.Do(func() {
			releasePlugins = acquireChannelPluginServices(buildCtx, generationDependencies.RuntimePaths, opts.Logger)
			placed = true
		})
		if !placed {
			syncChannelPluginServices(buildCtx, generationDependencies.RuntimePaths, opts.Logger)
		}
		cleanupBundle := bundle.Cleanup
		var cleanupOnce sync.Once
		bundle.Cleanup = func() {
			cleanupOnce.Do(func() {
				if cleanupBundle != nil {
					cleanupBundle()
				}
				cleanupDependencies()
			})
		}
		return bundle, nil
	}
	mgr, err := NewRuntimeGenerationManager(ctx, RuntimeGenerationManagerOptions{
		Source: source,
		Build:  build,
		Logger: opts.Logger,
	})
	if err != nil {
		if releasePlugins != nil {
			releasePlugins()
		}
		return nil, err
	}
	mgr.onClose = releasePlugins
	return mgr, nil
}

func engineToolsConfigFromReader(reader agentsettings.Reader, fallback *agent.EngineToolsConfig) agent.EngineToolsConfig {
	config := agent.DefaultEngineToolsConfig()
	if fallback != nil {
		config = *fallback
	}
	if reader == nil {
		return config
	}
	config.SpawnEnabled = reader.GetBool("tools.spawn.enabled")
	config.CoderEnabled = reader.GetBool("tools.coder.enabled")
	config.CoderEnv = shellenv.CoderEnvFromConfig(reader)
	config.CoderIdleSleepTimeout = codersessions.IdleSleepTimeoutFromReader(reader)
	config.WorkerNameSet = agent.NormalizeWorkerNameSet(reader.GetString("tools.agent_name_set"))
	config.WorkerRoles = rolesets.WorkerRoles(reader)
	config.AgentMaxConcurrency = agent.NormalizeAgentMaxConcurrency(reader.GetInt("tools.agent_max_concurrency"))
	return config
}
