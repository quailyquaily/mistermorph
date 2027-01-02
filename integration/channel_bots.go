package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelopts"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
	refid "github.com/quailyquaily/mistermorph/internal/entryutil/refid"
	"github.com/quailyquaily/mistermorph/internal/llmselect"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/mixinapi"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/pluginimage"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// BotRunner controls a long-running channel bot lifecycle.
type BotRunner interface {
	Run(ctx context.Context) error
	Close() error
}

// TelegramOptions runs a Telegram bot. The bot is the built-in channel-telegram plugin: a field
// left zero takes the runtime's telegram.* config key, then the plugin's default.
type TelegramOptions struct {
	BotToken                      string
	AllowedChatIDs                []int64
	PollTimeout                   time.Duration
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	GroupTriggerMode              string
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	// Deprecated: Hooks are not called. They observed the Go Telegram runtime, which the
	// channel-telegram plugin replaced.
	Hooks TelegramHooks
}

// SlackOptions runs a Slack bot over Socket Mode. Slack is the built-in channel-slack plugin: the
// bot runs it with these settings, and with the slack.* config keys for what is left empty.
type SlackOptions struct {
	BotToken                      string
	AppToken                      string
	AllowedTeamIDs                []string
	AllowedChannelIDs             []string
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	GroupTriggerMode              string
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	Hooks                         SlackHooks
}

type MixinOptions struct {
	ClientID               string
	SessionID              string
	PrivateKey             string
	AllowedConversationIDs []string
	TaskTimeout            time.Duration
	MaxConcurrency         int
}

// WeChatOptions runs a WeChat bot (private chats, over Tencent's iLink protocol) with the built-in
// channel-wechat plugin. BotToken, BotID and BaseURL are what a QR sign-in gives (`morph wechat
// login`); an empty BaseURL uses the default host.
type WeChatOptions struct {
	BotToken       string
	BotID          string
	BaseURL        string
	TaskTimeout    time.Duration
	MaxConcurrency int
}

// WhatsAppOptions runs a WhatsApp agent (Agent Platform v1) with the built-in channel-whatsapp
// plugin; APIToken is the agent's API key.
type WhatsAppOptions struct {
	APIToken       string
	TaskTimeout    time.Duration
	MaxConcurrency int
}

// TelegramHooks observed the Go Telegram runtime.
//
// Deprecated: the hooks are not called; see TelegramOptions.Hooks.
type TelegramHooks struct {
	OnInbound  func(TelegramInboundEvent)
	OnOutbound func(TelegramOutboundEvent)
	OnError    func(TelegramErrorEvent)
}

// Deprecated: see TelegramHooks.
type TelegramInboundEvent struct {
	ChatID          int64
	MessageThreadID int64
	MessageID       int64
	ChatType        string
	FromUserID      int64
	Text            string
	MentionUsers    []string
}

// Deprecated: see TelegramHooks.
type TelegramOutboundEvent struct {
	ChatID           int64
	MessageThreadID  int64
	ReplyToMessageID int64
	Text             string
	CorrelationID    string
	Kind             string
}

// Deprecated: see TelegramHooks.
type TelegramErrorEvent struct {
	Stage     string
	ChatID    int64
	MessageID int64
	Err       error
}

type SlackHooks struct {
	OnInbound  func(SlackInboundEvent)
	OnOutbound func(SlackOutboundEvent)
	OnError    func(SlackErrorEvent)
}

// SlackInboundEvent is a message the Slack bot was handed: every message of an allowed chat
// that is not somebody else's, before anything decides whether it is answered.
type SlackInboundEvent struct {
	// ConversationKey is "slack:<team>:<channel>", with "/<thread_ts>" for a thread of a channel.
	ConversationKey string
	TeamID          string
	ChannelID       string
	// ChatType is "im", "channel" or "private_channel".
	ChatType  string
	MessageTS string
	ThreadTS  string
	UserID    string
	Username  string
	// DisplayName is the sender's name as Slack shows it.
	DisplayName string
	Text        string
	// MentionUsers is unsupported and always nil/empty: inbound events from the JavaScript
	// channel-slack plugin bridge do not expose a parsed mention user list.
	MentionUsers []string
}

// SlackOutboundEvent is an answer the Slack bot sent.
type SlackOutboundEvent struct {
	ConversationKey string
	TeamID          string
	ChannelID       string
	ThreadTS        string
	Text            string
	// CorrelationID is the ID of the task that wrote the answer.
	CorrelationID string
	// Kind is "message".
	Kind string
}

// SlackErrorStage says where a SlackErrorEvent happened.
type SlackErrorStage string

const (
	// SlackErrorStageRunTask is a message's task that failed.
	SlackErrorStageRunTask SlackErrorStage = "run_task"
	// SlackErrorStagePublishOutbound is an answer that could not be sent.
	SlackErrorStagePublishOutbound SlackErrorStage = "publish_outbound"
	// SlackErrorStageSocketConnect is the Socket Mode connection: it could not be opened, or it
	// broke. The bot connects again by itself.
	SlackErrorStageSocketConnect SlackErrorStage = "socket_connect"
)

// SlackErrorEvent is a failure of the Slack bot.
type SlackErrorEvent struct {
	Stage           SlackErrorStage
	ConversationKey string
	TeamID          string
	ChannelID       string
	MessageTS       string
	Err             error
}

func (rt *Runtime) NewTelegramBot(opts TelegramOptions) (BotRunner, error) {
	if rt == nil {
		return nil, fmt.Errorf("runtime is nil")
	}
	if err := rt.snapshot().InitErr; err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.BotToken) == "" {
		return nil, fmt.Errorf("telegram bot token is required")
	}
	return &telegramBotRunner{rt: rt, opts: opts}, nil
}

func (rt *Runtime) NewSlackBot(opts SlackOptions) (BotRunner, error) {
	if rt == nil {
		return nil, fmt.Errorf("runtime is nil")
	}
	if err := rt.snapshot().InitErr; err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.BotToken) == "" {
		return nil, fmt.Errorf("slack bot token is required")
	}
	if strings.TrimSpace(opts.AppToken) == "" {
		return nil, fmt.Errorf("slack app token is required")
	}
	return &slackBotRunner{rt: rt, opts: opts}, nil
}

func (rt *Runtime) NewMixinBot(opts MixinOptions) (BotRunner, error) {
	if rt == nil {
		return nil, fmt.Errorf("runtime is nil")
	}
	if err := rt.snapshot().InitErr; err != nil {
		return nil, err
	}
	if _, err := mixinapi.ParseCredentials(opts.ClientID, opts.SessionID, opts.PrivateKey); err != nil {
		return nil, fmt.Errorf("mixin credentials: %w", err)
	}
	keystore, err := json.Marshal(map[string]string{
		"app_id":              strings.TrimSpace(opts.ClientID),
		"session_id":          strings.TrimSpace(opts.SessionID),
		"session_private_key": strings.TrimSpace(opts.PrivateKey),
	})
	if err != nil {
		return nil, fmt.Errorf("mixin credentials: %w", err)
	}
	return &mixinBotRunner{rt: rt, opts: opts, keystore: string(keystore)}, nil
}

func (rt *Runtime) NewWeChatBot(opts WeChatOptions) (BotRunner, error) {
	if rt == nil {
		return nil, fmt.Errorf("runtime is nil")
	}
	if err := rt.snapshot().InitErr; err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.BotToken) == "" {
		return nil, fmt.Errorf("wechat bot token is required (run `morph wechat login`)")
	}
	return &wechatBotRunner{rt: rt, opts: opts}, nil
}

func (rt *Runtime) NewWhatsAppBot(opts WhatsAppOptions) (BotRunner, error) {
	if rt == nil {
		return nil, fmt.Errorf("runtime is nil")
	}
	if err := rt.snapshot().InitErr; err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.APIToken) == "" {
		return nil, fmt.Errorf("whatsapp api token is required")
	}
	return &whatsappBotRunner{rt: rt, opts: opts}, nil
}

type telegramBotRunner struct {
	rt    *Runtime
	opts  TelegramOptions
	state runState
}

func (r *telegramBotRunner) Run(ctx context.Context) error {
	if r == nil {
		return fmt.Errorf("telegram runner is nil")
	}
	return runChannelLoop(ctx, &r.state, "telegram", r.rt, func(runCtx context.Context, snap runtimeSnapshot, jobs jobHooks) (runErr error) {
		common, cleanup, err := r.rt.prepareChannelDependencies(runCtx, snap)
		if err != nil {
			return err
		}
		defer func() {
			runErr = errors.Join(runErr, cleanup())
		}()
		if h := r.opts.Hooks; h.OnInbound != nil || h.OnOutbound != nil || h.OnError != nil {
			logger := snap.Logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Warn("telegram_hooks_not_called", "reason", "Telegram runs as the channel-telegram plugin")
		}
		runOpts := r.runOptions(snap)
		runOpts.EngineToolsConfig.SpawnEnabled = runOpts.EngineToolsConfig.SpawnEnabled && r.rt.isBuiltinToolSelected(toolsutil.BuiltinSpawn)
		runOpts.EngineToolsConfig.CoderEnabled = runOpts.EngineToolsConfig.CoderEnabled && r.rt.isBuiltinToolSelected(toolsutil.BuiltinCoder)
		runOpts.Poke, runOpts.CronRun, runOpts.JobTriggers = jobs.Poke, jobs.CronRun, jobs.Triggers
		deps := r.rt.telegramDependencies(snap)
		deps.CommonDependencies = common
		return r.rt.buildDeps.channels.telegram(runCtx, deps, runOpts)
	})
}

// runOptions are the plugin channel's run options: the plugin's settings from the options, then
// from the runtime's telegram.* keys.
func (r *telegramBotRunner) runOptions(snap runtimeSnapshot) pluginchannel.RunOptions {
	cfg := snap.Telegram
	values := map[string]any{}
	for key, value := range cfg.Config {
		values[key] = value
	}
	token := strings.TrimSpace(r.opts.BotToken)
	values["bot_token"] = token
	if len(r.opts.AllowedChatIDs) > 0 {
		ids := make([]string, 0, len(r.opts.AllowedChatIDs))
		for _, id := range r.opts.AllowedChatIDs {
			ids = append(ids, fmt.Sprint(id))
		}
		values["allowed_chat_ids"] = strings.Join(ids, ",")
	}
	if mode := strings.ToLower(strings.TrimSpace(r.opts.GroupTriggerMode)); mode != "" {
		values["group_trigger_mode"] = mode
	}
	if seconds := int(r.opts.PollTimeout / time.Second); seconds > 0 {
		values["poll_timeout_seconds"] = min(max(seconds, 1), 60)
	}
	mode, _ := values["group_trigger_mode"].(string)

	first := func(candidates ...float64) float64 {
		for _, v := range candidates {
			if v > 0 {
				return v
			}
		}
		return 0
	}
	taskTimeout := r.opts.TaskTimeout
	if taskTimeout <= 0 {
		taskTimeout = cfg.Run.TaskTimeout
	}
	if taskTimeout <= 0 {
		taskTimeout = cfg.Base.GlobalTaskTimeout
	}
	maxConcurrency := r.opts.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = cfg.Run.MaxConcurrency
	}
	if maxConcurrency <= 0 {
		maxConcurrency = cfg.Base.MaxConcurrency
	}
	return pluginchannel.RunOptions{
		Config:                        values,
		RedactSecrets:                 []string{token},
		GroupTriggerMode:              mode,
		RecordUntriggered:             cfg.Run.RecordUntriggered,
		AddressingConfidenceThreshold: first(r.opts.AddressingConfidenceThreshold, cfg.Run.AddressingConfidenceThreshold, cfg.Base.DefaultAddressingConfidenceThreshold),
		AddressingInterjectThreshold:  first(r.opts.AddressingInterjectThreshold, cfg.Run.AddressingInterjectThreshold, cfg.Base.DefaultAddressingInterjectThreshold),
		TaskTimeout:                   taskTimeout,
		MaxConcurrency:                maxConcurrency,
		FileCacheDir:                  cfg.Base.FileCacheDir,
		ServerListen:                  cfg.Run.ServerListen,
		ServerAuthToken:               cfg.Base.ServerAuthToken,
		ServerMaxQueue:                cfg.Base.ServerMaxQueue,
		BusMaxInFlight:                cfg.Base.BusMaxInFlight,
		AgentLimits:                   cfg.Base.AgentLimits,
		EngineToolsConfig:             cfg.Base.EngineToolsConfig,
		InspectPrompt:                 r.rt.inspect.Prompt,
		InspectRequest:                r.rt.inspect.Request,
	}
}

// runTelegramPlugin runs the Telegram channel plugin of the runtime's state folder.
func runTelegramPlugin(ctx context.Context, deps pluginchannel.Dependencies, opts pluginchannel.RunOptions) error {
	plugin, err := telegramlegacy.LoadPlugin(plugins.NewStore(deps.RuntimePaths.StateDir))
	if err != nil {
		return err
	}
	opts.Plugin = plugin
	return pluginchannel.Run(ctx, deps, opts)
}

func (r *telegramBotRunner) Close() error {
	if r == nil {
		return nil
	}
	return r.state.close()
}

type slackBotRunner struct {
	rt    *Runtime
	opts  SlackOptions
	state runState
}

func (r *slackBotRunner) Run(ctx context.Context) error {
	if r == nil {
		return fmt.Errorf("slack runner is nil")
	}
	return runChannelLoop(ctx, &r.state, "slack", r.rt, func(runCtx context.Context, snap runtimeSnapshot, jobs jobHooks) (runErr error) {
		common, cleanup, err := r.rt.prepareChannelDependencies(runCtx, snap)
		if err != nil {
			return err
		}
		defer func() {
			runErr = errors.Join(runErr, cleanup())
		}()
		// The program's own plugin, whatever else the state folder has installed.
		plugin, err := plugins.NewStore(snap.Paths.StateDir).LoadBuiltin(slacklegacy.PluginName)
		if err != nil {
			return fmt.Errorf("slack: %w", err)
		}
		if !slacklegacy.IsBuiltin(plugin) || plugin.ChannelProblem != "" {
			return fmt.Errorf("slack: the built-in %s plugin has no usable channel", slacklegacy.PluginName)
		}
		runOpts := r.runOptions(snap, plugin)
		runOpts.Poke, runOpts.CronRun, runOpts.JobTriggers = jobs.Poke, jobs.CronRun, jobs.Triggers
		deps := r.rt.slackDependencies(snap)
		deps.CommonDependencies = common
		return r.rt.buildDeps.channels.slack(runCtx, deps, runOpts)
	})
}

// runOptions are the plugin's run: the bot's options, and the slack.* config keys for what they
// leave empty. The settings saved for the plugin in the state folder are not read; a program that
// embeds the runtime says what its bot runs with.
func (r *slackBotRunner) runOptions(snap runtimeSnapshot, plugin *plugins.Plugin) pluginchannel.RunOptions {
	botToken, appToken := strings.TrimSpace(r.opts.BotToken), strings.TrimSpace(r.opts.AppToken)
	values := map[string]any{}
	for key, value := range snap.Slack.Values {
		values[key] = value
	}
	values[slacklegacy.BotTokenField], values[slacklegacy.AppTokenField] = botToken, appToken
	list := func(key string, items []string) {
		var kept []string
		for _, item := range items {
			if item = strings.TrimSpace(item); item != "" {
				kept = append(kept, item)
			}
		}
		if len(kept) > 0 {
			values[key] = strings.Join(kept, ",")
		}
	}
	list("allowed_team_ids", r.opts.AllowedTeamIDs)
	list("allowed_channel_ids", r.opts.AllowedChannelIDs)
	groupTriggerMode := strings.TrimSpace(r.opts.GroupTriggerMode)
	if groupTriggerMode == "" {
		groupTriggerMode, _ = values["group_trigger_mode"].(string)
	}
	if groupTriggerMode != "" {
		values["group_trigger_mode"] = groupTriggerMode
	}

	cfg, legacy := snap.PluginChannel, snap.Slack.Run
	firstPositive := func(candidates ...float64) float64 {
		for _, candidate := range candidates {
			if candidate > 0 {
				return candidate
			}
		}
		return 0
	}
	taskTimeout := r.opts.TaskTimeout
	if taskTimeout <= 0 {
		taskTimeout = legacy.TaskTimeout
	}
	if taskTimeout <= 0 {
		taskTimeout = cfg.GlobalTaskTimeout
	}
	maxConcurrency := r.opts.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = legacy.MaxConcurrency
	}
	if maxConcurrency <= 0 {
		maxConcurrency = cfg.MaxConcurrency
	}
	engineTools := cfg.EngineToolsConfig
	engineTools.SpawnEnabled = engineTools.SpawnEnabled && r.rt.isBuiltinToolSelected(toolsutil.BuiltinSpawn)
	engineTools.CoderEnabled = engineTools.CoderEnabled && r.rt.isBuiltinToolSelected(toolsutil.BuiltinCoder)
	return pluginchannel.RunOptions{
		Plugin:                        plugin,
		Config:                        values,
		RedactSecrets:                 []string{botToken, appToken},
		GroupTriggerMode:              groupTriggerMode,
		RecordUntriggered:             legacy.RecordUntriggered,
		AddressingConfidenceThreshold: firstPositive(r.opts.AddressingConfidenceThreshold, legacy.AddressingConfidenceThreshold, cfg.DefaultAddressingConfidenceThreshold),
		AddressingInterjectThreshold:  firstPositive(r.opts.AddressingInterjectThreshold, legacy.AddressingInterjectThreshold, cfg.DefaultAddressingInterjectThreshold),
		TaskTimeout:                   taskTimeout,
		MaxConcurrency:                maxConcurrency,
		FileCacheDir:                  cfg.FileCacheDir,
		ServerListen:                  legacy.ServerListen,
		ServerAuthToken:               cfg.ServerAuthToken,
		ServerMaxQueue:                cfg.ServerMaxQueue,
		ServerRelay:                   cfg.ServerRelay,
		BusMaxInFlight:                cfg.BusMaxInFlight,
		AgentLimits:                   cfg.AgentLimits,
		EngineToolsConfig:             engineTools,
		InspectPrompt:                 r.rt.inspect.Prompt,
		InspectRequest:                r.rt.inspect.Request,
		Observer:                      r.observer(),
	}
}

// runChannelLoop runs one channel bot. With jobs on, the bot is an owner of the runtime's job
// loop while it runs: it gets the loop's triggers, stops if the loop fails, and returns only once
// the loop has stopped when it was the last owner.
func runChannelLoop(ctx context.Context, state *runState, name string, rt *Runtime, run func(context.Context, runtimeSnapshot, jobHooks) error) error {
	name = strings.TrimSpace(name)
	if rt == nil {
		return fmt.Errorf("%s runner is nil", name)
	}
	runCtx, cancel, err := state.begin(ctx, name)
	if err != nil {
		return err
	}
	defer state.end(cancel)
	snap := rt.snapshot()
	lease, err := rt.acquireJobs(snap)
	if err != nil {
		return err
	}
	defer lease.release()
	stopWatching := lease.cancelOnFailure(cancel)
	runErr := run(runCtx, snap, lease.hooks())
	stopWatching()
	if jobsErr := lease.failure(); jobsErr != nil {
		if runErr == nil || errors.Is(runErr, context.Canceled) {
			return jobsErr
		}
		return errors.Join(runErr, jobsErr)
	}
	return runErr
}

// channelRunners start the channel runtimes; tests replace them with fakes.
type channelRunners struct {
	telegram func(context.Context, pluginchannel.Dependencies, pluginchannel.RunOptions) error
	slack    func(context.Context, pluginchannel.Dependencies, pluginchannel.RunOptions) error
	mixin    func(context.Context, pluginchannel.Dependencies, pluginchannel.RunOptions) error
	wechat   func(context.Context, pluginchannel.Dependencies, pluginchannel.RunOptions) error
	whatsapp func(context.Context, pluginchannel.Dependencies, pluginchannel.RunOptions) error
}

func normalizeChannelRunners(in channelRunners) channelRunners {
	if in.telegram == nil {
		in.telegram = runTelegramPlugin
	}
	if in.slack == nil {
		in.slack = pluginchannel.Run
	}
	if in.mixin == nil {
		in.mixin = pluginchannel.Run
	}
	if in.wechat == nil {
		in.wechat = runWeChatPlugin
	}
	if in.whatsapp == nil {
		in.whatsapp = runWhatsAppPlugin
	}
	return in
}

func (r *slackBotRunner) Close() error {
	if r == nil {
		return nil
	}
	return r.state.close()
}

// mixinBotRunner runs the built-in channel-mixin plugin with the bot's credentials.
type mixinBotRunner struct {
	rt   *Runtime
	opts MixinOptions
	// keystore is the bot's credentials as the plugin reads them: a keystore, as JSON.
	keystore string
	state    runState
}

func (r *mixinBotRunner) Run(ctx context.Context) error {
	if r == nil {
		return fmt.Errorf("mixin runner is nil")
	}
	return runChannelLoop(ctx, &r.state, "mixin", r.rt, func(runCtx context.Context, snap runtimeSnapshot, jobs jobHooks) (runErr error) {
		common, cleanup, err := r.rt.prepareChannelDependencies(runCtx, snap)
		if err != nil {
			return err
		}
		defer func() { runErr = errors.Join(runErr, cleanup()) }()
		// The program's own plugin, whatever else the state folder has installed.
		plugin, err := plugins.NewStore(snap.Paths.StateDir).LoadBuiltin(mixinlegacy.PluginName)
		if err != nil {
			return fmt.Errorf("mixin: %w", err)
		}
		if !mixinlegacy.IsBuiltin(plugin) || plugin.ChannelProblem != "" {
			return fmt.Errorf("mixin: the built-in %s plugin has no usable channel", mixinlegacy.PluginName)
		}
		runOpts := r.runOptions(snap, plugin)
		runOpts.Poke, runOpts.CronRun, runOpts.JobTriggers = jobs.Poke, jobs.CronRun, jobs.Triggers
		deps := r.rt.mixinDependencies(snap)
		deps.CommonDependencies = common
		return r.rt.buildDeps.channels.mixin(runCtx, deps, runOpts)
	})
}

// runOptions are the plugin's run: the bot's options, and the mixin.* config keys for what they
// leave empty. The settings saved for the plugin in the state folder are not read; a program that
// embeds the runtime says what its bot runs with.
func (r *mixinBotRunner) runOptions(snap runtimeSnapshot, plugin *plugins.Plugin) pluginchannel.RunOptions {
	values := map[string]any{}
	for key, value := range snap.Mixin.Values {
		values[key] = value
	}
	values[mixinlegacy.KeystoreField] = r.keystore
	var allowed []string
	for _, id := range r.opts.AllowedConversationIDs {
		if id = strings.TrimSpace(id); id != "" {
			allowed = append(allowed, id)
		}
	}
	if len(allowed) > 0 {
		values[mixinlegacy.AllowedConversationsField] = strings.Join(allowed, ",")
	}
	groupTriggerMode, _ := values["group_trigger_mode"].(string)

	cfg, legacy := snap.PluginChannel, snap.Mixin.Run
	taskTimeout := r.opts.TaskTimeout
	if taskTimeout <= 0 {
		taskTimeout = legacy.TaskTimeout
	}
	if taskTimeout <= 0 {
		taskTimeout = cfg.GlobalTaskTimeout
	}
	maxConcurrency := r.opts.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = legacy.MaxConcurrency
	}
	if maxConcurrency <= 0 {
		maxConcurrency = cfg.MaxConcurrency
	}
	engineTools := cfg.EngineToolsConfig
	engineTools.SpawnEnabled = engineTools.SpawnEnabled && r.rt.isBuiltinToolSelected(toolsutil.BuiltinSpawn)
	engineTools.CoderEnabled = engineTools.CoderEnabled && r.rt.isBuiltinToolSelected(toolsutil.BuiltinCoder)
	return pluginchannel.RunOptions{
		Plugin:                        plugin,
		Config:                        values,
		RedactSecrets:                 mixinlegacy.RedactSecrets(r.keystore),
		GroupTriggerMode:              groupTriggerMode,
		AddressingConfidenceThreshold: cfg.DefaultAddressingConfidenceThreshold,
		AddressingInterjectThreshold:  cfg.DefaultAddressingInterjectThreshold,
		TaskTimeout:                   taskTimeout,
		MaxConcurrency:                maxConcurrency,
		FileCacheDir:                  cfg.FileCacheDir,
		ServerListen:                  legacy.ServerListen,
		ServerAuthToken:               cfg.ServerAuthToken,
		ServerMaxQueue:                cfg.ServerMaxQueue,
		ServerRelay:                   cfg.ServerRelay,
		BusMaxInFlight:                cfg.BusMaxInFlight,
		AgentLimits:                   cfg.AgentLimits,
		EngineToolsConfig:             engineTools,
		InspectPrompt:                 r.rt.inspect.Prompt,
		InspectRequest:                r.rt.inspect.Request,
	}
}

func (r *mixinBotRunner) Close() error {
	if r == nil {
		return nil
	}
	return r.state.close()
}

type wechatBotRunner struct {
	rt    *Runtime
	opts  WeChatOptions
	state runState
}

func (r *wechatBotRunner) Run(ctx context.Context) error {
	if r == nil {
		return fmt.Errorf("wechat runner is nil")
	}
	return runChannelLoop(ctx, &r.state, "wechat", r.rt, func(runCtx context.Context, snap runtimeSnapshot, jobs jobHooks) (runErr error) {
		common, cleanup, err := r.rt.prepareChannelDependencies(runCtx, snap)
		if err != nil {
			return err
		}
		defer func() { runErr = errors.Join(runErr, cleanup()) }()
		cfg := snap.WeChat
		applyAccountDMLimits(&cfg.AccountDMConfig, r.opts.TaskTimeout, r.opts.MaxConcurrency)
		runOpts := channelopts.BuildWeChatRunOptions(cfg, r.rt.inspect.Prompt, r.rt.inspect.Request)
		// The embedder's bot as a whole: its ID and API host are never those of a bot the plugin
		// was signed in to.
		token := strings.TrimSpace(r.opts.BotToken)
		baseURL := strings.TrimSpace(r.opts.BaseURL)
		if baseURL == "" {
			baseURL = wechatlegacy.DefaultBaseURL
		}
		runOpts.Config = map[string]any{
			wechatlegacy.TokenField:   token,
			wechatlegacy.BotIDField:   strings.TrimSpace(r.opts.BotID),
			wechatlegacy.BaseURLField: baseURL,
		}
		runOpts.RedactSecrets = []string{token}
		r.rt.gateEngineTools(&runOpts.EngineToolsConfig)
		runOpts.Poke, runOpts.CronRun = jobs.Poke, jobs.CronRun
		return r.rt.buildDeps.channels.wechat(runCtx, r.rt.pluginChannelDependencies(snap, common), runOpts)
	})
}

// runWeChatPlugin runs the built-in channel-wechat plugin of the runtime's state folder. The
// settings opts.Config brings (the embedder's bot) go over the plugin's saved ones.
func runWeChatPlugin(ctx context.Context, d pluginchannel.Dependencies, opts pluginchannel.RunOptions) error {
	store := plugins.NewStore(d.RuntimePaths.StateDir)
	plugin, err := wechatlegacy.LoadPlugin(store)
	if err != nil {
		return err
	}
	values, secrets, _, err := store.ResolveRuntimeConfig(ctx, plugin)
	if err != nil {
		return err
	}
	for key, value := range opts.Config {
		values[key] = value
	}
	opts.Plugin, opts.Config = plugin, values
	opts.RedactSecrets = append(secrets, opts.RedactSecrets...)
	return pluginchannel.Run(ctx, d, opts)
}

func (r *wechatBotRunner) Close() error {
	if r == nil {
		return nil
	}
	return r.state.close()
}

type whatsappBotRunner struct {
	rt    *Runtime
	opts  WhatsAppOptions
	state runState
}

func (r *whatsappBotRunner) Run(ctx context.Context) error {
	if r == nil {
		return fmt.Errorf("whatsapp runner is nil")
	}
	return runChannelLoop(ctx, &r.state, "whatsapp", r.rt, func(runCtx context.Context, snap runtimeSnapshot, jobs jobHooks) (runErr error) {
		common, cleanup, err := r.rt.prepareChannelDependencies(runCtx, snap)
		if err != nil {
			return err
		}
		defer func() { runErr = errors.Join(runErr, cleanup()) }()
		cfg := snap.WhatsApp
		applyAccountDMLimits(&cfg.AccountDMConfig, r.opts.TaskTimeout, r.opts.MaxConcurrency)
		runOpts := channelopts.BuildWhatsAppRunOptions(cfg, r.rt.inspect.Prompt, r.rt.inspect.Request)
		token := strings.TrimSpace(r.opts.APIToken)
		runOpts.Config = map[string]any{whatsapplegacy.TokenField: token}
		runOpts.RedactSecrets = []string{token}
		r.rt.gateEngineTools(&runOpts.EngineToolsConfig)
		runOpts.Poke, runOpts.CronRun = jobs.Poke, jobs.CronRun
		return r.rt.buildDeps.channels.whatsapp(runCtx, r.rt.pluginChannelDependencies(snap, common), runOpts)
	})
}

// runWhatsAppPlugin runs the built-in channel-whatsapp plugin of the runtime's state folder. The
// settings opts.Config brings (the embedder's API key) go over the plugin's saved ones.
func runWhatsAppPlugin(ctx context.Context, d pluginchannel.Dependencies, opts pluginchannel.RunOptions) error {
	store := plugins.NewStore(d.RuntimePaths.StateDir)
	plugin, err := whatsapplegacy.LoadPlugin(store)
	if err != nil {
		return err
	}
	values, secrets, _, err := store.ResolveRuntimeConfig(ctx, plugin)
	if err != nil {
		return err
	}
	for key, value := range opts.Config {
		values[key] = value
	}
	opts.Plugin, opts.Config = plugin, values
	opts.RedactSecrets = append(secrets, opts.RedactSecrets...)
	return pluginchannel.Run(ctx, d, opts)
}

func (r *whatsappBotRunner) Close() error {
	if r == nil {
		return nil
	}
	return r.state.close()
}

func applyAccountDMLimits(cfg *channelopts.AccountDMConfig, taskTimeout time.Duration, maxConcurrency int) {
	if taskTimeout > 0 {
		cfg.TaskTimeout = taskTimeout
	}
	if maxConcurrency > 0 {
		cfg.MaxConcurrency = maxConcurrency
	}
}

// gateEngineTools turns off the engine tools the embedding runtime did not select.
func (rt *Runtime) gateEngineTools(cfg *agent.EngineToolsConfig) {
	cfg.SpawnEnabled = cfg.SpawnEnabled && rt.isBuiltinToolSelected(toolsutil.BuiltinSpawn)
	cfg.CoderEnabled = cfg.CoderEnabled && rt.isBuiltinToolSelected(toolsutil.BuiltinCoder)
}

// pluginChannelDependencies are what a built-in channel plugin's run takes of the runtime.
func (rt *Runtime) pluginChannelDependencies(snap runtimeSnapshot, common depsutil.CommonDependencies) pluginchannel.Dependencies {
	return pluginchannel.Dependencies{
		CommonDependencies: common,
		HandleModelCommand: func(text string) (string, bool, error) {
			return llmselect.ExecuteCommandText(snap.LLMValues, rt.selection, text)
		},
		HandleSkillCommand: func(currentLoaded []string) (string, error) {
			return skillsutil.RenderSkillStatus(snap.SkillsConfig, currentLoaded)
		},
	}
}

type runState struct {
	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
}

func (s *runState) begin(ctx context.Context, name string) (context.Context, context.CancelFunc, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		cancel()
		return nil, nil, fmt.Errorf("%s runner already running", strings.TrimSpace(name))
	}
	s.running = true
	s.cancel = cancel
	return runCtx, cancel, nil
}

func (s *runState) end(cancel context.CancelFunc) {
	s.mu.Lock()
	s.cancel = nil
	s.running = false
	s.mu.Unlock()
	cancel()
}

func (s *runState) close() error {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// observer turns what the plugin channel reports into the bot's Slack hooks.
func (r *slackBotRunner) observer() pluginchannel.Observer {
	h := r.opts.Hooks
	var out pluginchannel.Observer
	if h.OnInbound != nil {
		out.OnInbound = func(_ context.Context, ev pluginchannel.InboundEvent) {
			chat := parseSlackChat(ev.ChatID)
			_, userID, _ := strings.Cut(strings.TrimSpace(ev.SenderID), ":")
			h.OnInbound(SlackInboundEvent{
				ConversationKey: chat.conversationKey,
				TeamID:          chat.teamID,
				ChannelID:       chat.channelID,
				ChatType:        chat.chatType,
				MessageTS:       strings.TrimSpace(ev.MessageID),
				ThreadTS:        chat.threadTS,
				UserID:          userID,
				Username:        strings.TrimSpace(ev.SenderUsername),
				DisplayName:     strings.TrimSpace(ev.SenderName),
				Text:            ev.Text,
			})
		}
	}
	if h.OnOutbound != nil {
		out.OnReply = func(_ context.Context, ev pluginchannel.ReplyEvent) {
			chat := parseSlackChat(ev.ChatID)
			h.OnOutbound(SlackOutboundEvent{
				ConversationKey: chat.conversationKey,
				TeamID:          chat.teamID,
				ChannelID:       chat.channelID,
				ThreadTS:        chat.threadTS,
				Text:            ev.Text,
				CorrelationID:   ev.TaskID,
				Kind:            "message",
			})
		}
	}
	if h.OnError != nil {
		out.OnError = func(_ context.Context, ev pluginchannel.ErrorEvent) {
			stage := SlackErrorStageRunTask
			switch ev.Stage {
			case pluginchannel.ErrorStageSendReply:
				stage = SlackErrorStagePublishOutbound
			case pluginchannel.ErrorStageConnect:
				stage = SlackErrorStageSocketConnect
			}
			chat := parseSlackChat(ev.ChatID)
			h.OnError(SlackErrorEvent{
				Stage:           stage,
				ConversationKey: chat.conversationKey,
				TeamID:          chat.teamID,
				ChannelID:       chat.channelID,
				MessageTS:       strings.TrimSpace(ev.MessageID),
				Err:             ev.Err,
			})
		}
	}
	return out
}

type slackChat struct {
	conversationKey, teamID, channelID, threadTS, chatType string
}

// parseSlackChat reads a chat of the Slack plugin: "<team>:<channel>", with "/<thread_ts>" for a
// thread. A chat that is not one (the "" of a connection error) gives the zero value.
func parseSlackChat(chatID string) slackChat {
	chatID = strings.TrimSpace(chatID)
	teamID, channelID, threadTS, ok, err := refid.ParseSlackChatID("slack:" + chatID)
	if chatID == "" || !ok || err != nil {
		return slackChat{}
	}
	chatType := "channel"
	switch {
	case strings.HasPrefix(channelID, "D"):
		chatType = "im"
	case strings.HasPrefix(channelID, "G"):
		chatType = "private_channel"
	}
	return slackChat{conversationKey: "slack:" + chatID, teamID: teamID, channelID: channelID, threadTS: threadTS, chatType: chatType}
}

func (rt *Runtime) prepareChannelDependencies(ctx context.Context, snap runtimeSnapshot) (depsutil.CommonDependencies, func() error, error) {
	if snap.InitErr != nil {
		return depsutil.CommonDependencies{}, nil, snap.InitErr
	}
	if ctx == nil {
		ctx = context.Background()
	}
	logger := snap.Logger
	if logger == nil {
		logger = slog.Default()
	}
	baseRegistry := rt.buildRegistry(snap.StaticRegistry, logger)
	awarenessRegistry := rt.buildAwarenessRegistry(snap.StaticRegistry, logger)
	registration, err := rt.buildDeps.connectMCP(ctx, snap.MCPServers, logger)
	if err != nil {
		if registration.close != nil {
			err = errors.Join(err, registration.close())
		}
		return depsutil.CommonDependencies{}, nil, fmt.Errorf("connect MCP servers: %w", err)
	}
	var cleanupOnce sync.Once
	var cleanupErr error
	cleanup := func() error {
		cleanupOnce.Do(func() {
			if registration.close != nil {
				cleanupErr = registration.close()
			}
		})
		return cleanupErr
	}
	if err := registerIntegrationMCPTools(baseRegistry, registration.tools); err != nil {
		return depsutil.CommonDependencies{}, nil, errors.Join(fmt.Errorf("register MCP tools: %w", err), cleanup())
	}
	if err := registerIntegrationMCPTools(awarenessRegistry, registration.tools); err != nil {
		return depsutil.CommonDependencies{}, nil, errors.Join(fmt.Errorf("register awareness MCP tools: %w", err), cleanup())
	}

	common := rt.sharedDependencies(snap)
	common.Registry = func() *tools.Registry { return baseRegistry.Clone() }
	common.LoadReferencedMCP = rt.mcpLoader(registration.servers, snap, logger)
	common.MCPServers = registration.servers
	common.AwarenessRegistry = func() *tools.Registry { return awarenessRegistry.Clone() }
	return common, cleanup, nil
}

func (rt *Runtime) sharedDependencies(snap runtimeSnapshot) depsutil.CommonDependencies {
	planEnabled := rt.features.PlanTool && snap.Registry.ToolsPlanCreateEnabled && rt.isBuiltinToolSelected(toolsutil.BuiltinPlanCreate)
	todoEnabled := snap.Registry.ToolsJobManageEnabled && rt.isBuiltinToolSelected(toolsutil.BuiltinJobManage)
	studio := pluginimage.ResolveStudioSettings(snap.Paths.StateDir)
	imageGenerateEnabled := studio.PluginEnabled && studio.GenerateEnabled && rt.isBuiltinToolSelected(toolsutil.BuiltinImageGenerate)
	imageEditEnabled := studio.PluginEnabled && studio.EditEnabled && rt.isBuiltinToolSelected(toolsutil.BuiltinImageEdit)
	usageClientWrap := integrationUsageClientWrap(snap.Paths, snap.Logger)
	return depsutil.CommonDependencies{
		Logger: func() (*slog.Logger, error) {
			if snap.Logger != nil {
				return snap.Logger, nil
			}
			return slog.Default(), nil
		},
		LogOptions: func() agent.LogOptions { return cloneLogOptions(snap.LogOptions) },
		ResolveLLMRoute: func(purpose string) (llmutil.ResolvedRoute, error) {
			if strings.TrimSpace(purpose) == llmutil.RoutePurposeMainLoop {
				return llmselect.ResolveMainRoute(snap.LLMValues, rt.currentSelection())
			}
			return llmutil.ResolveRoute(snap.LLMValues, purpose)
		},
		ResolveLLMRouteWithProfile: func(purpose, profile string) (llmutil.ResolvedRoute, error) {
			return llmutil.ResolveRouteWithProfileOverride(snap.LLMValues, purpose, profile)
		},
		LLMValues: func() (llmutil.RuntimeValues, error) { return snap.LLMValues, nil },
		CreateLLMClient: func(route llmutil.ResolvedRoute) (llm.Client, error) {
			return rt.buildLLMClient(route, snap.Logger, usageClientWrap)
		},
		CreateImageClient: func() (llm.ImageClient, error) {
			imageValues, err := llmutil.ImageRouteValuesWithProfile(snap.LLMValues, snap.LLMValues, studio.Profile)
			if err != nil {
				return nil, err
			}
			client, err := rt.buildDeps.buildImageClient(imageValues, snap.Logger)
			if err != nil {
				return client, err
			}
			meta := llmutil.ResolveImageClientMetadata(imageValues)
			return llmstats.WrapImageClient(client, llmstats.ClientOptions{
				Provider:     meta.Provider,
				APIBase:      meta.Endpoint,
				DefaultModel: meta.Model,
				UsageDBPath:  snap.Paths.UsageDBPath,
				Logger:       snap.Logger,
			}), nil
		},
		Registry:          func() *tools.Registry { return rt.buildRegistry(snap.StaticRegistry, snap.Logger) },
		AwarenessRegistry: func() *tools.Registry { return rt.buildAwarenessRegistry(snap.StaticRegistry, snap.Logger) },
		ToolTriggers: func(task string) map[string]bool {
			refs := toolsutil.BuiltinToolTriggers(task, skillsutil.ResolveTaskSkillRefs(task, snap.SkillsConfig))
			for name := range refs {
				if !rt.isBuiltinToolSelected(name) {
					delete(refs, name)
				}
			}
			if !rt.features.PlanTool {
				delete(refs, toolsutil.BuiltinPlanCreate)
			}
			return refs
		},
		RegisterTriggeredStaticTools: func(reg *tools.Registry, triggers map[string]bool) {
			rt.registerStaticTools(reg, snap.StaticRegistry, snap.Logger, false, triggers)
		},
		RuntimeToolsConfig: toolsutil.RuntimeToolsRegisterConfig{
			PlanCreate: toolsutil.BuildPlanCreateRegisterConfig(planEnabled, snap.Registry.ToolsPlanCreateMaxSteps),
			JobManage: toolsutil.JobManageRegisterConfig{
				Enabled:     todoEnabled,
				CronPath:    snap.Paths.CronPath,
				StateDir:    snap.Paths.StateDir,
				ContactsDir: snap.Paths.ContactsDir,
			},
			Image:      imageToolsRegisterConfigFromSnapshot(snap, snap.LLMValues, studio.Profile, imageGenerateEnabled, imageEditEnabled),
			ToolSearch: snap.Registry.ToolSearch,
			CodeMode:   snap.Registry.CodeMode,
		},
		RuntimePaths:           snap.Paths,
		DefaultWorkspaceDir:    snap.DefaultWorkspaceDir,
		AgentSettingsReader:    snap.AgentSettings,
		TaskPersistenceTargets: append([]string(nil), snap.Registry.TaskPersistenceTargets...),
		Guard:                  func(logger *slog.Logger) (*guard.Guard, error) { return rt.buildGuard(snap.Guard, logger) },
		PromptSpec: func(ctx context.Context, logger *slog.Logger, logOpts agent.LogOptions, task string, client llm.Client, model string, stickySkills []string) (agent.PromptSpec, []string, error) {
			return rt.promptSpecWithSkillsFromConfig(ctx, logger, logOpts, task, client, model, snap.SkillsConfig, stickySkills)
		},
		PromptAugment: func(spec *agent.PromptSpec, reg *tools.Registry) {
			_ = reg
			rt.appendPromptBlocks(spec)
		},
	}
}

func (rt *Runtime) telegramDependencies(snap runtimeSnapshot) pluginchannel.Dependencies {
	base := rt.sharedDependencies(snap)
	return pluginchannel.Dependencies{
		CommonDependencies: base,
		HandleModelCommand: func(text string) (string, bool, error) {
			return llmselect.ExecuteCommandText(snap.LLMValues, rt.selection, text)
		},
	}
}

func (rt *Runtime) slackDependencies(snap runtimeSnapshot) pluginchannel.Dependencies {
	base := rt.sharedDependencies(snap)
	return pluginchannel.Dependencies{
		CommonDependencies: base,
		HandleModelCommand: func(text string) (string, bool, error) {
			return llmselect.ExecuteCommandText(snap.LLMValues, rt.selection, text)
		},
	}
}

func (rt *Runtime) mixinDependencies(snap runtimeSnapshot) pluginchannel.Dependencies {
	base := rt.sharedDependencies(snap)
	return pluginchannel.Dependencies{
		CommonDependencies: base,
		HandleModelCommand: func(text string) (string, bool, error) {
			return llmselect.ExecuteCommandText(snap.LLMValues, rt.selection, text)
		},
	}
}

func (rt *Runtime) promptSpecWithSkillsFromConfig(ctx context.Context, logger *slog.Logger, logOpts agent.LogOptions, task string, client llm.Client, model string, base skillsutil.SkillsConfig, stickySkills []string) (agent.PromptSpec, []string, error) {
	if rt == nil {
		return agent.PromptSpec{}, nil, fmt.Errorf("runtime is nil")
	}
	if !rt.features.Skills {
		return agent.DefaultPromptSpec(), nil, nil
	}
	cfg := cloneSkillsConfig(base)
	if len(stickySkills) > 0 {
		cfg.Requested = append(cfg.Requested, stickySkills...)
	}
	return skillsutil.PromptSpecWithSkills(ctx, logger, logOpts, task, client, model, cfg)
}

// mcpLoader loads the $mcp_<name> servers a task references; a skill of the same reference wins.
func (rt *Runtime) mcpLoader(servers []mcphost.ServerStatus, snap runtimeSnapshot, logger *slog.Logger) func(context.Context, string, *tools.Registry) (func() error, error) {
	return depsutil.MCPLoaderFromServers(servers, func(task string) map[string]bool {
		return skillsutil.ResolveTaskSkillRefs(task, snap.SkillsConfig)
	}, logger)
}
