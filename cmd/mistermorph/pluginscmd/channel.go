package pluginscmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/blueskylegacy"
	"github.com/quailyquaily/mistermorph/internal/channelopts"
	awarenessruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/awareness"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
	"github.com/quailyquaily/mistermorph/internal/chatinfo"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// ChannelDependencies carries the shared agent runtime dependencies needed by `plugins channel`.
type ChannelDependencies struct {
	Dependencies       depsutil.CommonDependencies
	HandleModelCommand pluginchannel.HandleModelCommandFunc
	HandleSkillCommand pluginchannel.HandleSkillCommandFunc
}

// ChannelRunOptions are what `plugins channel` takes from its flags.
type ChannelRunOptions struct {
	// Set overrides the plugin's settings for this run: key=value.
	Set               []string
	GroupTriggerMode  string
	RecordUntriggered bool
	// TaskTimeout is the per-message agent timeout; 0 uses the global one.
	TaskTimeout    time.Duration
	MaxConcurrency int
	ServerListen   string
	WebhookListen  string
	InspectPrompt  bool
	InspectRequest bool
}

func newChannelCmd(d ChannelDependencies) *cobra.Command {
	var opts ChannelRunOptions

	cmd := &cobra.Command{
		Use:   "channel <plugin-name | channel-id | folder>",
		Short: "Run a JavaScript channel plugin",
		Long: "Start a JavaScript channel plugin (installed plugin name, channel ID, or local plugin directory)\n" +
			"inside the embedded moejs runtime, connecting inbound messages, streaming replies, approvals,\n" +
			"and proactive contacts_send delivery.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return ChannelRun(cmd.Context(), d, args[0], opts)
		},
	}

	cmd.Flags().StringArrayVar(&opts.Set, "set", nil, "Override plugin config key=value for this run (repeatable).")
	cmd.Flags().StringVar(&opts.GroupTriggerMode, "group-trigger-mode", "", "Group trigger mode override: strict|smart|talkative.")
	cmd.Flags().BoolVar(&opts.RecordUntriggered, "record-untriggered", false, "Record untriggered group messages in conversation history.")
	cmd.Flags().DurationVar(&opts.TaskTimeout, "task-timeout", 0, "Per-message agent timeout (0 uses global timeout).")
	cmd.Flags().IntVar(&opts.MaxConcurrency, "max-concurrency", configdefaults.DefaultChannelMaxConcurrency, "Max conversations processed concurrently.")
	cmd.Flags().StringVar(&opts.ServerListen, "server-listen", "", "Optional /runtime daemon HTTP listen address (e.g. 127.0.0.1:8787).")
	cmd.Flags().StringVar(&opts.WebhookListen, "webhook-listen", "", "Optional HTTP listen address for the channel's webhook, served at /webhooks/channel/<id> (e.g. 127.0.0.1:8788).")
	cmd.Flags().BoolVar(&opts.InspectPrompt, "inspect-prompt", false, "Dump prompts (messages) to ./dump/.")
	cmd.Flags().BoolVar(&opts.InspectRequest, "inspect-request", false, "Dump LLM request/response payloads to ./dump/.")
	return cmd
}

// ChannelRun runs a channel plugin until ctx ends: what `plugins channel <target>` does.
func ChannelRun(ctx context.Context, d ChannelDependencies, target string, opts ChannelRunOptions) error {
	if d.Dependencies.ResolveLLMRoute == nil {
		return errors.New("channel runtime dependencies are unavailable")
	}
	store := plugins.NewStore(stateDir())
	plugin, err := loadChannelTarget(store, target)
	if err != nil {
		return err
	}
	return runChannel(ctx, d, store, plugin, opts)
}

// BuiltinChannelRun runs the built-in channel plugin of that name until ctx ends: the commands
// that are a built-in channel plugin under another name (`morph bluesky`). It is bound to the
// plugin the program carries. A target is not looked up, so neither a folder in the working
// directory nor an installed plugin can take the command, and with it the channel's legacy
// credentials.
func BuiltinChannelRun(ctx context.Context, d ChannelDependencies, pluginName string, opts ChannelRunOptions) error {
	if d.Dependencies.ResolveLLMRoute == nil {
		return errors.New("channel runtime dependencies are unavailable")
	}
	store := plugins.NewStore(stateDir())
	plugin, err := store.LoadBuiltin(pluginName)
	if err != nil {
		return err
	}
	return runChannel(ctx, d, store, plugin, opts)
}

func runChannel(ctx context.Context, d ChannelDependencies, store *plugins.Store, plugin *plugins.Plugin, opts ChannelRunOptions) error {
	values, secrets, err := resolveChannelRunConfig(ctx, store, plugin, opts.Set)
	if err != nil {
		return err
	}
	baseCfg := channelopts.PluginChannelConfigFromViper()
	hbCfg := channelopts.HeartbeatConfigFromViper()
	cronCfg := channelopts.CronConfigFromViper()
	runtimeToolsConfig := toolsutil.LoadRuntimeToolsRegisterConfigFromViper()

	deps := pluginchannel.Dependencies{
		CommonDependencies: depsutil.ApplyRuntimeConfig(d.Dependencies, runtimeToolsConfig, viper.GetViper()),
		HandleModelCommand: d.HandleModelCommand,
		HandleSkillCommand: d.HandleSkillCommand,
	}

	effTimeout := opts.TaskTimeout
	if effTimeout <= 0 {
		effTimeout = baseCfg.GlobalTaskTimeout
	}
	effMode := strings.TrimSpace(opts.GroupTriggerMode)
	if effMode == "" {
		if s, ok := values["group_trigger_mode"].(string); ok && strings.TrimSpace(s) != "" {
			effMode = strings.TrimSpace(s)
		}
	}

	runOpts := pluginchannel.RunOptions{
		Plugin:                        plugin,
		Config:                        values,
		RedactSecrets:                 secrets,
		GroupTriggerMode:              effMode,
		RecordUntriggered:             opts.RecordUntriggered,
		AddressingConfidenceThreshold: baseCfg.DefaultAddressingConfidenceThreshold,
		AddressingInterjectThreshold:  baseCfg.DefaultAddressingInterjectThreshold,
		TaskTimeout:                   effTimeout,
		MaxConcurrency:                opts.MaxConcurrency,
		FileCacheDir:                  baseCfg.FileCacheDir,
		ServerListen:                  strings.TrimSpace(opts.ServerListen),
		ServerAuthToken:               baseCfg.ServerAuthToken,
		ServerMaxQueue:                baseCfg.ServerMaxQueue,
		BusMaxInFlight:                baseCfg.BusMaxInFlight,
		AgentLimits:                   baseCfg.AgentLimits,
		EngineToolsConfig:             baseCfg.EngineToolsConfig,
		InspectPrompt:                 opts.InspectPrompt,
		InspectRequest:                opts.InspectRequest,
	}

	if addr := strings.TrimSpace(opts.WebhookListen); addr != "" {
		stopWebhooks, err := serveChannelWebhooks(addr)
		if err != nil {
			return err
		}
		defer stopWebhooks()
	}

	awarenessEnabled := (hbCfg.Enabled && hbCfg.Interval > 0) || cronCfg.Enabled
	if !awarenessEnabled {
		return pluginchannel.Run(ctx, deps, runOpts)
	}

	channelID := plugin.Channel.ID
	taskStore, err := daemonruntime.NewTaskViewForTarget(channelID, runOpts.ServerMaxQueue, daemonruntime.TaskViewConfig{
		PersistenceTargets: deps.TaskPersistenceTargets,
		TasksDir:           deps.RuntimePaths.TasksDir,
		JournalDir:         deps.RuntimePaths.JournalDir,
	})
	if err != nil {
		return err
	}
	runOpts.TaskStore = taskStore

	awarenessDeps := d.Dependencies
	awarenessDeps.RuntimeToolsConfig = runtimeToolsConfig
	awarenessDeps.RuntimePaths = deps.RuntimePaths
	awarenessDeps.DefaultWorkspaceDir = deps.DefaultWorkspaceDir
	awarenessOpts := awarenessruntime.RunOptions{
		Interval:           hbCfg.Interval,
		TaskTimeout:        runOpts.TaskTimeout,
		RequestTimeout:     baseCfg.RequestTimeout,
		AgentLimits:        baseCfg.AgentLimits,
		EngineToolsConfig:  baseCfg.EngineToolsConfig,
		Source:             channelID,
		ChecklistPath:      deps.RuntimePaths.HeartbeatPath,
		DisableHeartbeat:   !hbCfg.Enabled || hbCfg.Interval <= 0,
		InspectPrompt:      runOpts.InspectPrompt,
		InspectRequest:     runOpts.InspectRequest,
		Notifier:           pluginLiveNotifier{channelID: channelID},
		CronEnabled:        cronCfg.Enabled,
		CronMaxConcurrency: cronCfg.MaxConcurrency,
		CronPath:           deps.RuntimePaths.CronPath,
		ChatInfoRefresher:  chatinfo.NewFetcher(chatinfo.FetcherOptionsFromReader(viper.GetViper())),
		TaskStore:          taskStore,
	}
	triggers := awarenessruntime.AttachTriggers(&awarenessOpts)
	runOpts.Poke = triggers.Poke
	runOpts.CronRun = triggers.CronRun

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 2)
	go func() { errCh <- pluginchannel.Run(runCtx, deps, runOpts) }()
	go func() { errCh <- awarenessruntime.Run(runCtx, awarenessDeps, awarenessOpts) }()
	var firstErr error
	for i := 0; i < 2; i++ {
		rErr := <-errCh
		if rErr != nil && !errors.Is(rErr, context.Canceled) && firstErr == nil {
			firstErr = rErr
		}
		cancel()
	}
	return firstErr
}

// resolveChannelRunConfig gives the settings a channel plugin runs with: the ones saved for it,
// the legacy config keys of a channel that had a Go runtime, and the --set overrides on top. It
// fails when a required setting has no value.
func resolveChannelRunConfig(ctx context.Context, store *plugins.Store, plugin *plugins.Plugin, overrides []string) (map[string]any, []string, error) {
	if plugin.ChannelProblem != "" {
		return nil, nil, fmt.Errorf("plugin %q has an invalid channel specification: %s", plugin.Name, plugin.ChannelProblem)
	}
	if plugin.Channel == nil {
		return nil, nil, fmt.Errorf("plugin %q does not define a channel", plugin.Name)
	}

	values, secrets, _, err := store.ResolveRuntimeConfig(ctx, plugin)
	if err != nil {
		return nil, nil, err
	}
	if plugin.Channel.ID == blueskylegacy.ChannelID {
		secrets, _ = blueskylegacy.Apply(viper.GetViper(), values, secrets, nil, store.OwnConfigKeys(plugin))
	}
	if err := applyCLIConfigOverrides(plugin, values, &secrets, overrides); err != nil {
		return nil, nil, err
	}
	var missing []string
	for _, field := range plugin.Config {
		if !field.Required {
			continue
		}
		v, ok := values[field.Key]
		if !ok || v == nil || strings.TrimSpace(fmt.Sprint(v)) == "" {
			hint := field.Key
			if field.Env != "" {
				hint += " (or $" + field.Env + ")"
			}
			missing = append(missing, hint)
		}
	}
	if len(missing) > 0 {
		return nil, nil, fmt.Errorf("plugin %q is missing required configuration: %s", plugin.Name, strings.Join(missing, ", "))
	}
	return values, secrets, nil
}

// serveChannelWebhooks serves /webhooks/channel/<id> on addr for the channel this process runs:
// requests reach the plugin's onWebhook once the channel is up, and are answered 404 before.
// The returned function stops the server.
func serveChannelWebhooks(addr string) (stop func(), err error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("--webhook-listen %s: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           pluginchannel.WebhookHTTPHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	go func() { _ = srv.Serve(ln) }()
	slog.Default().Info("plugin_channel_webhook_listen", "addr", ln.Addr().String(), "path", pluginchannel.WebhookPathPrefix)
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			_ = srv.Close()
		}
	}, nil
}

type pluginLiveNotifier struct {
	channelID string
}

func (n pluginLiveNotifier) Notify(ctx context.Context, text string) error {
	err := livesend.Notify(ctx, n.channelID, text)
	if errors.Is(err, livesend.ErrNotRunning) {
		return nil
	}
	return err
}

func loadChannelTarget(store *plugins.Store, target string) (*plugins.Plugin, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return nil, errors.New("plugin name or folder is required")
	}
	if info, err := os.Stat(trimmed); err == nil && info.IsDir() {
		absRoot, err := filepath.Abs(trimmed)
		if err != nil {
			return nil, err
		}
		report := plugins.Validate(absRoot)
		if !report.OK() {
			return nil, fmt.Errorf("invalid plugin at %s: %s", absRoot, strings.Join(report.Problems, "; "))
		}
		name := filepath.Base(absRoot)
		if report.Plugin != nil && report.Plugin.Name != "" {
			name = report.Plugin.Name
		}
		p, err := plugins.Load(absRoot, plugins.LoadOptions{
			Name:     name,
			DataDir:  store.DataDir(name),
			StateDir: stateDir(),
		})
		if err != nil {
			return nil, err
		}
		// A folder is no way around what the store refuses: a channel of a built-in plugin.
		if err := plugins.CheckBuiltinChannelClaim(p); err != nil {
			return nil, err
		}
		return p, nil
	}

	records, err := store.List()
	if err != nil {
		return nil, err
	}
	for _, rec := range records {
		if strings.EqualFold(rec.Name, trimmed) {
			if !rec.Enabled {
				return nil, fmt.Errorf("plugin %q is disabled (enable it with `plugins enable %s`)", rec.Name, rec.Name)
			}
			return store.Load(rec)
		}
	}
	for _, rec := range records {
		if !rec.Enabled {
			continue
		}
		p, loadErr := store.Load(rec)
		if loadErr == nil && p.Channel != nil && strings.EqualFold(p.Channel.ID, trimmed) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("no installed plugin or local folder matches %q", trimmed)
}

func applyCLIConfigOverrides(p *plugins.Plugin, values map[string]any, secrets *[]string, overrides []string) error {
	fields := make(map[string]plugins.ConfigField, len(p.Config))
	for _, f := range p.Config {
		fields[f.Key] = f
	}
	for _, item := range overrides {
		k, rawVal, ok := strings.Cut(item, "=")
		if !ok {
			return fmt.Errorf("invalid --set %q: expected key=value", item)
		}
		k = strings.TrimSpace(k)
		f, known := fields[k]
		if !known {
			values[k] = rawVal
			continue
		}
		switch f.Type {
		case plugins.ConfigTypeBoolean:
			switch strings.ToLower(strings.TrimSpace(rawVal)) {
			case "true", "1", "yes", "on":
				values[k] = true
			case "false", "0", "no", "off":
				values[k] = false
			default:
				return fmt.Errorf("--set %s: invalid boolean %q", k, rawVal)
			}
		case plugins.ConfigTypeNumber:
			num, err := strconv.ParseFloat(strings.TrimSpace(rawVal), 64)
			if err != nil {
				return fmt.Errorf("--set %s: invalid number %q", k, rawVal)
			}
			values[k] = num
		case plugins.ConfigTypeSecret:
			values[k] = rawVal
			if len(rawVal) >= 4 {
				*secrets = append(*secrets, rawVal)
			}
		default:
			values[k] = rawVal
		}
	}
	return nil
}
