package pluginscmd

import (
	"context"
	"errors"
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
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
	"github.com/quailyquaily/mistermorph/internal/jobtriggers"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/quailyquaily/mistermorph/internal/livesend"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// ChannelDependencies carries the shared agent runtime dependencies needed by `plugins channel`.
type ChannelDependencies struct {
	Dependencies       depsutil.CommonDependencies
	HandleModelCommand pluginchannel.HandleModelCommandFunc
	HandleSkillCommand pluginchannel.HandleSkillCommandFunc
	// ConfigPath is the config file `plugins login --logout` clears what an older version saved
	// from (WeChat's wechat.bot_token); nil takes the one the run read.
	ConfigPath func() (string, error)
}

// ErrChannelNotConfigured is the error of a channel that cannot start because a setting it
// requires, such as a bot's token, is not set.
var ErrChannelNotConfigured = errors.New("missing required configuration")

// ChannelRun says which channel plugin to run and how: what the flags of `plugins channel` say.
type ChannelRun struct {
	// Target is an installed plugin's name, a channel ID, or a local plugin folder.
	Target string
	// Builtin, when set, is the built-in plugin to run in place of Target: the one this program
	// carries, whatever folder or installed plugin has its name.
	Builtin string
	// Set overrides the plugin's settings for this run, as key=value.
	Set               []string
	GroupTriggerMode  string
	RecordUntriggered bool
	recordFlagSet     bool
	// TaskTimeout is the limit of one message's run; 0 uses the global timeout.
	TaskTimeout    time.Duration
	MaxConcurrency int
	ServerListen   string
	WebhookListen  string
	// WebhookAliases are further paths the webhook address serves, each handed to the webhook of
	// the channel it names as /webhooks/channel/<id> is: the path a service was told of before
	// the channel was a plugin. A path is absolute; it and the paths below it are the alias.
	WebhookAliases map[string]string
	InspectPrompt  bool
	InspectRequest bool
	// The addressing thresholds of a group's "smart" and "talkative" modes; 0 uses the default.
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
}

func newChannelCmd(d ChannelDependencies) *cobra.Command {
	var in ChannelRun

	cmd := &cobra.Command{
		Use:   "channel <plugin-name | channel-id | folder>",
		Short: "Run a JavaScript channel plugin",
		Long: "Start a JavaScript channel plugin (installed plugin name, channel ID, or local plugin directory)\n" +
			"inside the embedded moejs runtime, connecting inbound messages, streaming replies, approvals,\n" +
			"and proactive contacts_send delivery.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in.Target = args[0]
			in.recordFlagSet = cmd.Flags().Changed("record-untriggered")
			return RunChannel(cmd.Context(), d, in)
		},
	}

	cmd.Flags().StringArrayVar(&in.Set, "set", nil, "Override plugin config key=value for this run (repeatable).")
	cmd.Flags().StringVar(&in.GroupTriggerMode, "group-trigger-mode", "", "Group trigger mode override: strict|smart|talkative.")
	cmd.Flags().BoolVar(&in.RecordUntriggered, "record-untriggered", false, "Record untriggered group messages in conversation history.")
	cmd.Flags().DurationVar(&in.TaskTimeout, "task-timeout", 0, "Per-message agent timeout (0 uses global timeout).")
	cmd.Flags().IntVar(&in.MaxConcurrency, "max-concurrency", configdefaults.DefaultChannelMaxConcurrency, "Max conversations processed concurrently.")
	cmd.Flags().StringVar(&in.ServerListen, "server-listen", "", "Optional /runtime daemon HTTP listen address (e.g. 127.0.0.1:8787).")
	cmd.Flags().StringVar(&in.WebhookListen, "webhook-listen", "", "Optional HTTP listen address for the channel's webhook, served at /webhooks/channel/<id> (e.g. 127.0.0.1:8788).")
	cmd.Flags().BoolVar(&in.InspectPrompt, "inspect-prompt", false, "Dump prompts (messages) to ./dump/.")
	cmd.Flags().BoolVar(&in.InspectRequest, "inspect-request", false, "Dump LLM request/response payloads to ./dump/.")
	return cmd
}

// RunChannel runs a channel plugin until ctx ends, with the heartbeat and scheduled jobs beside it
// when they are on. It is `plugins channel`, and what a channel's own command (`morph telegram`)
// runs.
func RunChannel(ctx context.Context, d ChannelDependencies, in ChannelRun) error {
	if d.Dependencies.ResolveLLMRoute == nil {
		return errors.New("channel runtime dependencies are unavailable")
	}
	store := plugins.NewStore(stateDir())

	plugin, err := loadChannelPlugin(store, in)
	if err != nil {
		return err
	}
	values, secrets, err := resolveChannelRunConfig(ctx, store, plugin, in.Set)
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

	effTimeout := in.TaskTimeout
	if effTimeout <= 0 {
		effTimeout = baseCfg.GlobalTaskTimeout
	}
	effMode := strings.TrimSpace(in.GroupTriggerMode)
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
		AddressingConfidenceThreshold: baseCfg.DefaultAddressingConfidenceThreshold,
		AddressingInterjectThreshold:  baseCfg.DefaultAddressingInterjectThreshold,
		TaskTimeout:                   effTimeout,
		MaxConcurrency:                in.MaxConcurrency,
		FileCacheDir:                  baseCfg.FileCacheDir,
		ServerListen:                  strings.TrimSpace(in.ServerListen),
		ServerAuthToken:               baseCfg.ServerAuthToken,
		ServerRelay:                   baseCfg.ServerRelay,
		FailFastOffline:               true,
		ServerMaxQueue:                baseCfg.ServerMaxQueue,
		BusMaxInFlight:                baseCfg.BusMaxInFlight,
		AgentLimits:                   baseCfg.AgentLimits,
		EngineToolsConfig:             baseCfg.EngineToolsConfig,
		InspectPrompt:                 in.InspectPrompt,
		InspectRequest:                in.InspectRequest,
	}

	channelopts.ApplyGroupTriggerSettings(&runOpts, viper.GetViper())
	if in.recordFlagSet || in.RecordUntriggered || in.Builtin != "" {
		runOpts.RecordUntriggered = in.RecordUntriggered
	}
	if in.AddressingConfidenceThreshold > 0 {
		runOpts.AddressingConfidenceThreshold = in.AddressingConfidenceThreshold
	}
	if in.AddressingInterjectThreshold > 0 {
		runOpts.AddressingInterjectThreshold = in.AddressingInterjectThreshold
	}

	if addr := strings.TrimSpace(in.WebhookListen); addr != "" {
		stopWebhooks, err := serveChannelWebhooks(addr, in.WebhookAliases)
		if err != nil {
			return err
		}
		defer stopWebhooks()
	}

	awarenessEnabled := (hbCfg.Enabled && hbCfg.Interval > 0) || cronCfg.Enabled
	if !awarenessEnabled {
		if in.Builtin == slacklegacy.PluginName && runOpts.ServerListen == "" && !runOpts.ServerRelay.Enabled {
			runOpts.ServerListen = "127.0.0.1:8788"
		}
		return runPluginChannel(ctx, deps, runOpts)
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
	chatInfoOptions := chatinfo.FetcherOptionsFromReader(viper.GetViper())
	if slacklegacy.IsBuiltin(plugin) {
		// Chat names are read with the token the channel runs with.
		chatInfoOptions.SlackBotToken = configString(values, slacklegacy.BotTokenField)
		chatInfoOptions.SlackStateDir = ""
		if baseURL := configString(values, "base_url"); baseURL != "" {
			chatInfoOptions.SlackBaseURL = baseURL
		}
	}
	if linelegacy.IsBuiltin(plugin) {
		// Group names are read with the token the channel runs with (a flag's, too).
		chatInfoOptions.LineChannelToken = configString(values, linelegacy.AccessTokenField)
		chatInfoOptions.LineStateDir = ""
		if baseURL := configString(values, "base_url"); baseURL != "" {
			chatInfoOptions.LineBaseURL = baseURL
		}
	}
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
		ChatInfoRefresher:  chatinfo.NewFetcher(chatInfoOptions),
		TaskStore:          taskStore,
	}
	triggers := awarenessruntime.AttachTriggers(&awarenessOpts)
	runOpts.Poke = triggers.Poke
	runOpts.CronRun = triggers.CronRun
	if triggers.CronRun != nil {
		// The jobs whose message triggers watch a chat of this channel start through the same loop.
		runOpts.JobTriggers = jobtriggers.New(awarenessOpts.CronPath, triggers.CronRun, slog.Default())
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 2)
	go func() { errCh <- runPluginChannel(runCtx, deps, runOpts) }()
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

// runPluginChannel runs the channel; a test puts its own in to see what a command asks for.
var runPluginChannel = pluginchannel.Run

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
	if plugin.Channel.HostManaged {
		return nil, nil, fmt.Errorf("channel %q is run by its own host: turn it on in Settings > Channels of the Console", plugin.Channel.ID)
	}

	values, secrets, _, err := telegramlegacy.ResolveRuntimeConfig(ctx, store, plugin, viper.GetViper())
	if err != nil {
		return nil, nil, err
	}
	if plugin.Channel.ID == blueskylegacy.ChannelID {
		secrets, _ = blueskylegacy.Apply(viper.GetViper(), values, secrets, nil, store.OwnConfigKeys(plugin))
	}
	secrets, _ = whatsapplegacy.Apply(viper.GetViper(), plugin, values, secrets, nil)
	secrets, _ = slacklegacy.Apply(viper.GetViper(), store, plugin, values, secrets, nil)
	secrets, _ = larklegacy.Apply(viper.GetViper(), store, plugin, values, secrets, nil)
	secrets, _ = linelegacy.Apply(viper.GetViper(), store, plugin, values, secrets, nil)
	secrets, _ = wechatlegacy.Apply(viper.GetViper(), store, plugin, values, secrets, nil)
	secrets, _ = mixinlegacy.Apply(viper.GetViper(), store, plugin, values, secrets, nil)
	if err := applyCLIConfigOverrides(plugin, values, &secrets, overrides); err != nil {
		return nil, nil, err
	}
	if mixinlegacy.IsBuiltin(plugin) {
		// A keystore given with --set holds private keys that are secrets of their own.
		secrets = append(secrets, mixinlegacy.RedactSecrets(configString(values, mixinlegacy.KeystoreField))...)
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
		return nil, nil, fmt.Errorf("plugin %q is %w: %s", plugin.Name, ErrChannelNotConfigured, strings.Join(missing, ", "))
	}
	return values, secrets, nil
}

// webhookHandler serves /webhooks/channel/<id> for the channel this process runs, and each alias
// path as the webhook of the channel it names: a request to an alias reaches onWebhook as one to
// /webhooks/channel/<id> does, with what follows the alias as its path.
func webhookHandler(aliases map[string]string) http.Handler {
	webhooks := pluginchannel.WebhookHTTPHandler()
	type alias struct{ path, channelID string }
	var list []alias
	for path, channelID := range aliases {
		path = "/" + strings.Trim(strings.TrimSpace(path), "/")
		channelID = strings.TrimSpace(channelID)
		if path == "/" || channelID == "" || strings.HasPrefix(path+"/", pluginchannel.WebhookPathPrefix) {
			continue
		}
		list = append(list, alias{path: path, channelID: channelID})
	}
	if len(list) == 0 {
		return webhooks
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, a := range list {
			rest, ok := strings.CutPrefix(r.URL.Path, a.path)
			if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
				continue
			}
			aliased := r.Clone(r.Context())
			aliased.URL.Path = pluginchannel.WebhookPathPrefix + a.channelID + strings.TrimRight(rest, "/")
			aliased.URL.RawPath = ""
			webhooks.ServeHTTP(w, aliased)
			return
		}
		webhooks.ServeHTTP(w, r)
	})
}

// serveChannelWebhooks serves /webhooks/channel/<id>, and the alias paths, on addr for the channel
// this process runs: requests reach the plugin's onWebhook once the channel is up, and are
// answered 404 before. The returned function stops the server.
func serveChannelWebhooks(addr string, aliases map[string]string) (stop func(), err error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("--webhook-listen %s: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           webhookHandler(aliases),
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

// loadChannelPlugin loads the plugin a run asks for: the built-in plugin it names, from the store
// and nowhere else, or else its target.
func loadChannelPlugin(store *plugins.Store, in ChannelRun) (*plugins.Plugin, error) {
	if in.Builtin != "" {
		return store.LoadBuiltin(in.Builtin)
	}
	return loadChannelTarget(store, in.Target)
}

// loadChannelTarget loads the plugin a `plugins channel` argument names. A bare name is an
// installed (or built-in) plugin's name or a channel ID first, and a folder of the current
// directory only when the store has neither: a folder that happens to be called as an installed
// plugin does not run in its place, with its settings. A folder is named with a path
// (./name, or any path with a separator).
func loadChannelTarget(store *plugins.Store, target string) (*plugins.Plugin, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return nil, errors.New("plugin name or folder is required")
	}
	bare := trimmed != "." && trimmed != ".." && !strings.ContainsAny(trimmed, `/\`)
	if bare {
		p, found, err := loadInstalledChannel(store, trimmed)
		if found || err != nil {
			return p, err
		}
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
		return store.LoadDir(absRoot, name)
	}
	if !bare {
		p, found, err := loadInstalledChannel(store, trimmed)
		if found || err != nil {
			return p, err
		}
	}
	return nil, fmt.Errorf("no installed plugin or local folder matches %q", trimmed)
}

// loadInstalledChannel loads the store's plugin of that name, else its enabled plugin that serves
// the channel of that ID. found is false when the store has neither.
func loadInstalledChannel(store *plugins.Store, name string) (p *plugins.Plugin, found bool, err error) {
	records, err := store.List()
	if err != nil {
		return nil, false, err
	}
	for _, rec := range records {
		if strings.EqualFold(rec.Name, name) {
			if !rec.Enabled {
				return nil, true, fmt.Errorf("plugin %q is disabled (enable it with `plugins enable %s`)", rec.Name, rec.Name)
			}
			p, err := store.Load(rec)
			return p, true, err
		}
	}
	for _, rec := range records {
		if !rec.Enabled {
			continue
		}
		p, loadErr := store.Load(rec)
		if loadErr == nil && p.Channel != nil && strings.EqualFold(p.Channel.ID, name) {
			return p, true, nil
		}
	}
	return nil, false, nil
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

func configString(values map[string]any, key string) string {
	v, ok := values[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
