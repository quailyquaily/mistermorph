package consolecmd

import (
	"context"
	"errors"
	"fmt"
	"github.com/quailyquaily/mistermorph/internal/jobtriggers"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/channelopts"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/accountdm"
	blueskyruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/bluesky"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	discordruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/discord"
	larkruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/lark"
	mixinruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/mixin"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
	slackruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/slack"
	telegramruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/telegram"
	wechatruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/wechat"
	whatsappruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/whatsapp"
	xruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/xchannel"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmselect"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/logutil"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/quailyquaily/mistermorph/internal/startupprofile"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/internal/xlogin"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

const (
	managedRuntimeTelegram     = "telegram"
	managedRuntimeSlack        = "slack"
	managedRuntimeLark         = "lark"
	managedRuntimeMixin        = "mixin"
	managedRuntimeDiscord      = "discord"
	managedRuntimeWeChat       = "wechat"
	managedRuntimeWhatsApp     = "whatsapp"
	managedRuntimeBluesky      = "bluesky"
	managedRuntimeX            = "x"
	managedRuntimePluginPrefix = "plugin:"
)

func parsePluginManagedRuntimeKind(kind string) (string, bool) {
	channelID, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(kind)), managedRuntimePluginPrefix)
	if !ok || !plugins.ValidChannelID(channelID) {
		return "", false
	}
	return channelID, true
}

type managedRuntimeSupervisor struct {
	transitionMu    sync.Mutex
	wecom           *wecom.Runtime
	mu              sync.Mutex
	kinds           []string
	configReader    *viper.Viper
	pendingPrepared *managedRuntimePrepared
	inspectPrompt   bool
	inspectRequest  bool
	localRuntime    *consoleLocalRuntime
	parentCtx       context.Context
	active          *managedRuntimeExecution
	onFatal         func(error)
	generation      uint64
}

type managedRuntimeExecution struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

type managedRuntimePrepared struct {
	reader   *viper.Viper
	kinds    []string
	children []managedPreparedRuntime
}

type managedPreparedRuntime struct {
	kind    string
	run     func(context.Context) error
	cleanup func()
	// tasks is the channel's task store, which the Console's overview counts running tasks in.
	tasks daemonruntime.TaskReader
}

func normalizeManagedRuntimeKinds(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		kind := strings.ToLower(strings.TrimSpace(item))
		if kind == "" {
			continue
		}
		switch kind {
		case managedRuntimeTelegram, managedRuntimeSlack, managedRuntimeLark, managedRuntimeMixin, managedRuntimeDiscord, managedRuntimeWeChat, managedRuntimeWhatsApp, managedRuntimeBluesky, managedRuntimeX, "wecom":
		default:
			if _, ok := parsePluginManagedRuntimeKind(kind); !ok {
				return nil, fmt.Errorf("unsupported console.managed_runtimes entry %q", item)
			}
		}
		if seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
	}
	return out, nil
}

func newManagedRuntimeSupervisor(localRuntime *consoleLocalRuntime, inspectPrompt bool, inspectRequest bool) *managedRuntimeSupervisor {
	return &managedRuntimeSupervisor{
		inspectPrompt:  inspectPrompt,
		inspectRequest: inspectRequest,
		localRuntime:   localRuntime,
	}
}

func (s *managedRuntimeSupervisor) Start(ctx context.Context, onFatal func(error)) error {
	if s == nil {
		return nil
	}
	s.transitionMu.Lock()
	defer s.transitionMu.Unlock()
	s.mu.Lock()
	if ctx == nil {
		ctx = context.Background()
	}
	s.parentCtx = ctx
	s.onFatal = onFatal
	if s.pendingPrepared == nil && s.configReader != nil {
		var sharedMCP *consoleSharedMCPHost
		if s.localRuntime != nil {
			sharedMCP = s.localRuntime.currentSharedMCP()
		}
		prepared, err := s.prepareReloadLocked(ctx, s.configReader, sharedMCP)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		s.pendingPrepared = prepared
	}
	prepared := s.pendingPrepared
	s.mu.Unlock()
	return s.applyPrepared(prepared)
}

func (s *managedRuntimeSupervisor) ReloadConfig(reader *viper.Viper) error {
	return s.ReloadConfigWithContext(context.Background(), reader)
}

func (s *managedRuntimeSupervisor) ReloadConfigWithContext(ctx context.Context, reader *viper.Viper) error {
	var sharedMCP *consoleSharedMCPHost
	if s != nil && s.localRuntime != nil {
		sharedMCP = s.localRuntime.currentSharedMCP()
	}
	return s.ReloadConfigWithMCP(ctx, reader, sharedMCP)
}

func (s *managedRuntimeSupervisor) ReloadConfigWithMCP(ctx context.Context, reader *viper.Viper, sharedMCP *consoleSharedMCPHost) error {
	if s == nil {
		return nil
	}
	prepared, err := s.PrepareReloadWithMCP(ctx, reader, sharedMCP)
	if err != nil {
		return err
	}
	return s.ApplyPrepared(prepared)
}

func (s *managedRuntimeSupervisor) PrepareReload(reader *viper.Viper) (*managedRuntimePrepared, error) {
	return s.PrepareReloadWithContext(context.Background(), reader)
}

func (s *managedRuntimeSupervisor) PrepareReloadWithContext(ctx context.Context, reader *viper.Viper) (*managedRuntimePrepared, error) {
	return s.PrepareReloadWithMCP(ctx, reader, nil)
}

func (s *managedRuntimeSupervisor) PrepareReloadWithMCP(ctx context.Context, reader *viper.Viper, sharedMCP *consoleSharedMCPHost) (*managedRuntimePrepared, error) {
	if s == nil {
		return &managedRuntimePrepared{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prepareReloadLocked(ctx, reader, sharedMCP)
}

func (s *managedRuntimeSupervisor) prepareReloadLocked(ctx context.Context, reader *viper.Viper, sharedMCP *consoleSharedMCPHost) (*managedRuntimePrepared, error) {
	if reader == nil {
		return nil, fmt.Errorf("managed runtime config reader is required")
	}
	kinds, err := managedRuntimeKindsFromReader(reader)
	if err != nil {
		return nil, err
	}
	prepared := &managedRuntimePrepared{
		reader: reader,
	}
	var batchOwnedMCP *consoleSharedMCPHost
	defer func() {
		if batchOwnedMCP != nil {
			_ = batchOwnedMCP.release()
		}
	}()
	for _, kind := range kinds {
		if kind == "wecom" {
			prepared.kinds = append(prepared.kinds, kind)
			continue
		}
		if field, hint, missing := managedRuntimeMissingCredential(kind, reader); missing {
			s.logger().Warn("managed_runtime_channel_disabled", "channel", kind, "missing", field, "hint", hint)
			continue
		}
		chSpan := startupprofile.StartContext(ctx, "managed_runtime.build", startupprofile.KV("channel", kind))
		run, cleanup, tasks, usedMCP, err := s.buildRuntime(ctx, kind, reader, sharedMCP)
		chSpan.End(startupprofile.KV("ok", err == nil))
		if err != nil {
			prepared.cleanup()
			return nil, err
		}
		if sharedMCP == nil && usedMCP != nil {
			if batchOwnedMCP = usedMCP.acquire(); batchOwnedMCP != nil {
				sharedMCP = batchOwnedMCP
			}
		}
		if run == nil {
			if cleanup != nil {
				cleanup()
			}
			continue
		}
		prepared.kinds = append(prepared.kinds, kind)
		prepared.children = append(prepared.children, managedPreparedRuntime{
			kind:    kind,
			run:     run,
			cleanup: cleanup,
			tasks:   tasks,
		})
	}
	return prepared, nil
}

func (p *managedRuntimePrepared) cleanup() {
	if p == nil {
		return
	}
	for _, child := range p.children {
		if child.cleanup != nil {
			child.cleanup()
		}
	}
}

func (s *managedRuntimeSupervisor) ApplyPrepared(prepared *managedRuntimePrepared) error {
	if s == nil {
		if prepared != nil {
			prepared.cleanup()
		}
		return nil
	}
	s.transitionMu.Lock()
	defer s.transitionMu.Unlock()
	return s.applyPrepared(prepared)
}

func (s *managedRuntimeSupervisor) applyPrepared(prepared *managedRuntimePrepared) error {
	if prepared == nil {
		prepared = &managedRuntimePrepared{reader: viper.New()}
	}
	s.mu.Lock()
	var replacedPending *managedRuntimePrepared
	if s.pendingPrepared != nil && s.pendingPrepared != prepared {
		replacedPending = s.pendingPrepared
	}
	s.pendingPrepared = nil
	if s.parentCtx == nil {
		s.configReader = prepared.reader
		s.kinds = append([]string(nil), prepared.kinds...)
		s.pendingPrepared = prepared
		s.mu.Unlock()
		if replacedPending != nil {
			replacedPending.cleanup()
		}
		return nil
	}
	active, oldKinds := s.detachActiveLocked()
	parentCtx := s.parentCtx
	localRuntime := s.localRuntime
	s.mu.Unlock()

	if replacedPending != nil {
		replacedPending.cleanup()
	}
	if localRuntime != nil {
		localRuntime.wecomRuntime.Store(nil)
	}
	stopManagedRuntimeExecution(active, localRuntime, oldKinds)

	s.mu.Lock()
	s.configReader = prepared.reader
	s.kinds = append([]string(nil), prepared.kinds...)
	wecomEnabled := slices.Contains(prepared.kinds, "wecom")
	s.wecom = prepareWeCom(prepared.reader, wecomEnabled)
	children := append([]managedPreparedRuntime(nil), prepared.children...)
	if channel := s.wecom; channel != nil && wecomEnabled {
		if localRuntime != nil {
			localRuntime.wecomRuntime.Store(channel)
		}
		children = append(children, managedPreparedRuntime{kind: "wecom", run: channel.Run})
	}
	if len(children) == 0 {
		s.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(parentCtx)
	active = &managedRuntimeExecution{cancel: cancel}
	active.wg.Add(len(children))
	s.active = active
	s.generation++
	generation := s.generation
	s.mu.Unlock()
	for _, child := range children {
		if localRuntime != nil {
			localRuntime.SetManagedRuntimeTasks(child.kind, child.tasks)
			localRuntime.SetManagedRuntimeRunning(child.kind, true)
		}
		go func(child managedPreparedRuntime) {
			defer active.wg.Done()
			s.runManagedRuntime(runCtx, generation, child.kind, child.run, child.cleanup)
		}(child)
	}
	return nil
}

func (s *managedRuntimeSupervisor) Close() {
	if s == nil {
		return
	}
	s.transitionMu.Lock()
	defer s.transitionMu.Unlock()
	s.mu.Lock()
	active, oldKinds := s.detachActiveLocked()
	pendingPrepared := s.pendingPrepared
	s.pendingPrepared = nil
	s.parentCtx = nil
	s.onFatal = nil
	localRuntime := s.localRuntime
	s.mu.Unlock()

	stopManagedRuntimeExecution(active, localRuntime, oldKinds)
	if pendingPrepared != nil {
		pendingPrepared.cleanup()
	}
}

func (s *managedRuntimeSupervisor) detachActiveLocked() (*managedRuntimeExecution, []string) {
	active := s.active
	s.active = nil
	oldKinds := append([]string(nil), s.kinds...)
	if active != nil {
		// Make the departing children stale before cancellation. They can then
		// finish without racing a replacement generation's state callbacks.
		s.generation++
	}
	return active, oldKinds
}

func stopManagedRuntimeExecution(active *managedRuntimeExecution, localRuntime *consoleLocalRuntime, kinds []string) {
	if active != nil {
		active.cancel()
		active.wg.Wait()
	}
	if localRuntime != nil {
		for _, kind := range kinds {
			localRuntime.SetManagedRuntimeRunning(kind, false)
			switch kind {
			case managedRuntimeMixin:
				localRuntime.mixinConnected.Store(false)
			case managedRuntimeDiscord:
				localRuntime.discordConnected.Store(false)
			case managedRuntimeWeChat, managedRuntimeWhatsApp, managedRuntimeBluesky, managedRuntimeX:
				localRuntime.SetAccountDMStatus(kind, "")
			default:
				if channelID, ok := parsePluginManagedRuntimeKind(kind); ok {
					localRuntime.SetAccountDMStatus(channelID, "")
				}
			}
		}
	}
}

// jobTriggers gives a managed channel runtime the Console's cron loop to start jobs through: the
// Console runs the only loop of the process. Nil without a Console runtime.
func (s *managedRuntimeSupervisor) jobTriggers(deps depsutil.CommonDependencies) *jobtriggers.Dispatcher {
	if s == nil || s.localRuntime == nil {
		return nil
	}
	return jobtriggers.New(deps.RuntimeToolsConfig.JobManage.CronPath, s.localRuntime.runCron, s.logger())
}

func (s *managedRuntimeSupervisor) buildRuntime(ctx context.Context, kind string, reader *viper.Viper, sharedMCP *consoleSharedMCPHost) (func(context.Context) error, func(), daemonruntime.TaskReader, *consoleSharedMCPHost, error) {
	if reader == nil {
		return nil, nil, nil, nil, fmt.Errorf("managed runtime config reader is required")
	}
	runtimeValues, err := llmutil.RuntimeValuesFromReader(reader)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	switch kind {
	case managedRuntimeTelegram:
		botToken := strings.TrimSpace(reader.GetString("telegram.bot_token"))
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		cfg := channelopts.TelegramConfigFromReader(reader)
		runOpts, err := channelopts.BuildTelegramRunOptions(cfg, channelopts.TelegramInput{
			BotToken:       botToken,
			InspectPrompt:  s.inspectPrompt,
			InspectRequest: s.inspectRequest,
		})
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runOpts.Server.Listen = ""
		runOpts.Server.AuthToken = ""
		runOpts.Server.Relay = daemonruntime.RelayOptions{}
		runOpts.Server.Poke = nil
		runOpts.JobTriggers = s.jobTriggers(deps)
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.Server.MaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := telegramruntime.Dependencies{
			CommonDependencies: deps,
			HandleModelCommand: func(text string) (string, bool, error) {
				return llmselect.ExecuteCommandText(runtimeValues, llmselect.ProcessStore(), text)
			},
			HandleSkillCommand: func(currentLoaded []string) (string, error) {
				return skillsutil.RenderSkillStatus(skillsutil.SkillsConfigFromReader(reader), currentLoaded)
			},
		}
		return func(ctx context.Context) error {
			return telegramruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeSlack:
		botToken := strings.TrimSpace(reader.GetString("slack.bot_token"))
		appToken := strings.TrimSpace(reader.GetString("slack.app_token"))
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		cfg := channelopts.SlackConfigFromReader(reader)
		runOpts := channelopts.BuildSlackRunOptions(cfg, channelopts.SlackInput{
			BotToken:       botToken,
			AppToken:       appToken,
			InspectPrompt:  s.inspectPrompt,
			InspectRequest: s.inspectRequest,
		})
		runOpts.Server.Listen = ""
		runOpts.Server.AuthToken = ""
		runOpts.Server.Relay = daemonruntime.RelayOptions{}
		runOpts.Server.Poke = nil
		runOpts.JobTriggers = s.jobTriggers(deps)
		taskStore, err := newManagedRuntimeTaskStore(kind, runOpts.Server.MaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runOpts.TaskStore = taskStore
		runtimeDeps := slackruntime.Dependencies{
			CommonDependencies: deps,
			HandleModelCommand: func(text string) (string, bool, error) {
				return llmselect.ExecuteCommandText(runtimeValues, llmselect.ProcessStore(), text)
			},
			HandleSkillCommand: func(currentLoaded []string) (string, error) {
				return skillsutil.RenderSkillStatus(skillsutil.SkillsConfigFromReader(reader), currentLoaded)
			},
		}
		return func(ctx context.Context) error {
			return slackruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeLark:
		appID := strings.TrimSpace(reader.GetString("lark.app_id"))
		appSecret := strings.TrimSpace(reader.GetString("lark.app_secret"))
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		cfg := channelopts.LarkConfigFromReader(reader)
		runOpts := channelopts.BuildLarkRunOptions(cfg, channelopts.LarkInput{
			AppID:          appID,
			AppSecret:      appSecret,
			InspectPrompt:  s.inspectPrompt,
			InspectRequest: s.inspectRequest,
		})
		runOpts.ServerListen = ""
		runOpts.ServerAuthToken = ""
		runOpts.ServerRelay = daemonruntime.RelayOptions{}
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.ServerMaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := larkruntime.Dependencies{
			CommonDependencies: deps,
			HandleModelCommand: func(text string) (string, bool, error) {
				return llmselect.ExecuteCommandText(runtimeValues, llmselect.ProcessStore(), text)
			},
			HandleSkillCommand: func(currentLoaded []string) (string, error) {
				return skillsutil.RenderSkillStatus(skillsutil.SkillsConfigFromReader(reader), currentLoaded)
			},
		}
		return func(ctx context.Context) error {
			return larkruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeMixin:
		keystoreFile := pathutil.ResolveConfigRelativePath(reader.GetString("mixin.keystore_file"), reader.GetString("config"))
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		cfg := channelopts.MixinConfigFromReader(reader)
		runOpts := channelopts.BuildMixinRunOptions(cfg, channelopts.MixinInput{
			KeystoreFile:  keystoreFile,
			InspectPrompt: s.inspectPrompt, InspectRequest: s.inspectRequest,
		})
		runOpts.ServerListen = ""
		runOpts.ServerAuthToken = ""
		runOpts.ServerRelay = daemonruntime.RelayOptions{}
		runOpts.OnConnectionChange = func(connected bool) {
			if s.localRuntime != nil {
				s.localRuntime.mixinConnected.Store(connected)
			}
		}
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.ServerMaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := mixinruntime.Dependencies{
			CommonDependencies: deps,
			HandleModelCommand: func(text string) (string, bool, error) {
				return llmselect.ExecuteCommandText(runtimeValues, llmselect.ProcessStore(), text)
			},
			HandleSkillCommand: func(currentLoaded []string) (string, error) {
				return skillsutil.RenderSkillStatus(skillsutil.SkillsConfigFromReader(reader), currentLoaded)
			},
		}
		return func(ctx context.Context) error {
			return mixinruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeDiscord:
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		cfg := channelopts.DiscordConfigFromReader(reader)
		runOpts := channelopts.BuildDiscordRunOptions(cfg, channelopts.DiscordInput{
			BotToken:      strings.TrimSpace(reader.GetString("discord.bot_token")),
			InspectPrompt: s.inspectPrompt, InspectRequest: s.inspectRequest,
		})
		runOpts.ServerListen = ""
		runOpts.ServerAuthToken = ""
		runOpts.ServerRelay = daemonruntime.RelayOptions{}
		runOpts.OnConnectionChange = func(connected bool) {
			if s.localRuntime != nil {
				s.localRuntime.discordConnected.Store(connected)
			}
		}
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.ServerMaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := discordruntime.Dependencies{
			CommonDependencies: deps,
			HandleModelCommand: func(text string) (string, bool, error) {
				return llmselect.ExecuteCommandText(runtimeValues, llmselect.ProcessStore(), text)
			},
			HandleSkillCommand: func(currentLoaded []string) (string, error) {
				return skillsutil.RenderSkillStatus(skillsutil.SkillsConfigFromReader(reader), currentLoaded)
			},
		}
		return func(ctx context.Context) error {
			return discordruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeWeChat:
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		runOpts := channelopts.BuildWeChatRunOptions(channelopts.WeChatConfigFromReader(reader), "console", s.inspectPrompt, s.inspectRequest)
		runOpts.ServerListen = ""
		runOpts.ServerAuthToken = ""
		runOpts.ServerRelay = daemonruntime.RelayOptions{}
		runOpts.OnStatusChange = s.accountDMStatusFunc(kind)
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.ServerMaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := s.accountDMDependencies(deps, runtimeValues, reader)
		return func(ctx context.Context) error {
			s.accountDMStatusFunc(kind)(wechatruntime.StatusConnecting)
			return wechatruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeWhatsApp:
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		runOpts := channelopts.BuildWhatsAppRunOptions(channelopts.WhatsAppConfigFromReader(reader), "console", s.inspectPrompt, s.inspectRequest)
		runOpts.ServerListen = ""
		runOpts.ServerAuthToken = ""
		runOpts.ServerRelay = daemonruntime.RelayOptions{}
		runOpts.OnStatusChange = s.accountDMStatusFunc(kind)
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.ServerMaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := s.accountDMDependencies(deps, runtimeValues, reader)
		return func(ctx context.Context) error {
			s.accountDMStatusFunc(kind)(whatsappruntime.StatusConnecting)
			return whatsappruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeBluesky:
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		runOpts := channelopts.BuildBlueskyRunOptions(channelopts.BlueskyConfigFromReader(reader), "console", s.inspectPrompt, s.inspectRequest)
		runOpts.ServerListen = ""
		runOpts.ServerAuthToken = ""
		runOpts.ServerRelay = daemonruntime.RelayOptions{}
		runOpts.OnStatusChange = s.accountDMStatusFunc(kind)
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.ServerMaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := s.accountDMDependencies(deps, runtimeValues, reader)
		return func(ctx context.Context) error {
			s.accountDMStatusFunc(kind)(blueskyruntime.StatusConnecting)
			return blueskyruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	case managedRuntimeX:
		deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		runOpts := channelopts.BuildXRunOptions(channelopts.XConfigFromReader(reader), "console", s.inspectPrompt, s.inspectRequest)
		runOpts.ServerListen = ""
		runOpts.ServerAuthToken = ""
		runOpts.ServerRelay = daemonruntime.RelayOptions{}
		runOpts.OnStatusChange = s.accountDMStatusFunc(kind)
		runOpts.TaskStore, err = newManagedRuntimeTaskStore(kind, runOpts.ServerMaxQueue, deps)
		if err != nil {
			cleanup()
			return nil, nil, nil, nil, err
		}
		runtimeDeps := s.accountDMDependencies(deps, runtimeValues, reader)
		return func(ctx context.Context) error {
			s.accountDMStatusFunc(kind)(xruntime.StatusConnecting)
			return xruntime.Run(ctx, runtimeDeps, runOpts)
		}, cleanup, runOpts.TaskStore, usedMCP, nil
	default:
		if channelID, ok := parsePluginManagedRuntimeKind(kind); ok {
			return s.buildPluginChannelRuntime(ctx, kind, channelID, runtimeValues, reader, sharedMCP)
		}
		return nil, nil, nil, nil, fmt.Errorf("unsupported managed runtime %q", kind)
	}
}

func resolveManagedPluginChannel(stateDir, channelID string) (*plugins.Plugin, map[string]any, []string, string, string, error) {
	store := plugins.NewStore(pathutil.ResolveStateDir(stateDir))
	records, err := store.List()
	if err != nil {
		return nil, nil, nil, "plugin store", err.Error(), err
	}
	for _, rec := range records {
		p, loadErr := store.Load(rec)
		if loadErr != nil || p.Channel == nil || p.Channel.ID != channelID {
			continue
		}
		if !rec.Enabled {
			return nil, nil, nil, "plugin disabled", fmt.Sprintf("enable plugin %q in Settings > Plugins", rec.Name), nil
		}
		values, secrets, missing, cfgErr := store.ResolveRuntimeConfig(context.Background(), p)
		if cfgErr != nil {
			return nil, nil, nil, "plugin config", cfgErr.Error(), cfgErr
		}
		if len(missing) > 0 {
			return nil, nil, nil, strings.Join(missing, ","), fmt.Sprintf("configure %s in Settings > Channels", strings.Join(missing, ", ")), nil
		}
		return p, values, secrets, "", "", nil
	}
	return nil, nil, nil, "plugin:" + channelID, fmt.Sprintf("install a channel plugin providing %q", channelID), nil
}

func (s *managedRuntimeSupervisor) buildPluginChannelRuntime(ctx context.Context, kind, channelID string, runtimeValues llmutil.RuntimeValues, reader *viper.Viper, sharedMCP *consoleSharedMCPHost) (func(context.Context) error, func(), daemonruntime.TaskReader, *consoleSharedMCPHost, error) {
	plugin, values, secrets, missingField, _, err := resolveManagedPluginChannel(reader.GetString("file_state_dir"), channelID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if plugin == nil || missingField != "" {
		return nil, nil, nil, nil, nil
	}
	deps, cleanup, usedMCP, err := buildManagedRuntimeDepsWithSharedMCP(ctx, s.logger(), reader, sharedMCP)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	baseCfg := channelopts.DiscordConfigFromReader(reader)
	effMode := ""
	if mode, ok := values["group_trigger_mode"].(string); ok {
		effMode = strings.TrimSpace(mode)
	}
	taskStore, err := newManagedRuntimeTaskStore(kind, baseCfg.ServerMaxQueue, deps)
	if err != nil {
		cleanup()
		return nil, nil, nil, nil, err
	}
	statusFn := s.accountDMStatusFunc(channelID)
	runOpts := pluginchannel.RunOptions{
		Plugin:                        plugin,
		Config:                        values,
		RedactSecrets:                 secrets,
		GroupTriggerMode:              effMode,
		AddressingConfidenceThreshold: baseCfg.DefaultAddressingConfidenceThreshold,
		AddressingInterjectThreshold:  baseCfg.DefaultAddressingInterjectThreshold,
		TaskTimeout:                   baseCfg.GlobalTaskTimeout,
		MaxConcurrency:                baseCfg.MaxConcurrency,
		FileCacheDir:                  baseCfg.FileCacheDir,
		BusMaxInFlight:                baseCfg.BusMaxInFlight,
		AgentLimits:                   baseCfg.AgentLimits,
		EngineToolsConfig:             baseCfg.EngineToolsConfig,
		InspectPrompt:                 s.inspectPrompt,
		InspectRequest:                s.inspectRequest,
		TaskStore:                     taskStore,
		OnStatusChange: func(st pluginchannel.StatusReport) {
			statusFn(st.State)
		},
	}
	runtimeDeps := pluginchannel.Dependencies{
		CommonDependencies: deps,
		HandleModelCommand: func(text string) (string, bool, error) {
			return llmselect.ExecuteCommandText(runtimeValues, llmselect.ProcessStore(), text)
		},
		HandleSkillCommand: func(currentLoaded []string) (string, error) {
			return skillsutil.RenderSkillStatus(skillsutil.SkillsConfigFromReader(reader), currentLoaded)
		},
	}
	return func(ctx context.Context) error {
		statusFn("connecting")
		return pluginchannel.Run(ctx, runtimeDeps, runOpts)
	}, cleanup, taskStore, usedMCP, nil
}

func managedRuntimeMissingCredential(kind string, reader *viper.Viper) (string, string, bool) {
	if reader == nil {
		return "runtime config", "runtime config reader is required", true
	}
	switch kind {
	case managedRuntimeTelegram:
		if strings.TrimSpace(reader.GetString("telegram.bot_token")) == "" {
			return "telegram.bot_token", "set MISTER_MORPH_TELEGRAM_BOT_TOKEN or telegram.bot_token", true
		}
	case managedRuntimeSlack:
		if strings.TrimSpace(reader.GetString("slack.bot_token")) == "" {
			return "slack.bot_token", "set MISTER_MORPH_SLACK_BOT_TOKEN or slack.bot_token", true
		}
		if strings.TrimSpace(reader.GetString("slack.app_token")) == "" {
			return "slack.app_token", "set MISTER_MORPH_SLACK_APP_TOKEN or slack.app_token", true
		}
	case managedRuntimeLark:
		if strings.TrimSpace(reader.GetString("lark.app_id")) == "" {
			return "lark.app_id", "set MISTER_MORPH_LARK_APP_ID or lark.app_id", true
		}
		if strings.TrimSpace(reader.GetString("lark.app_secret")) == "" {
			return "lark.app_secret", "set MISTER_MORPH_LARK_APP_SECRET or lark.app_secret", true
		}
	case managedRuntimeMixin:
		if strings.TrimSpace(reader.GetString("mixin.keystore_file")) == "" {
			return "mixin.keystore_file", "set MISTER_MORPH_MIXIN_KEYSTORE_FILE or mixin.keystore_file", true
		}
	case managedRuntimeDiscord:
		if strings.TrimSpace(reader.GetString("discord.bot_token")) == "" {
			return "discord.bot_token", "set MISTER_MORPH_DISCORD_BOT_TOKEN or discord.bot_token", true
		}
	case managedRuntimeWeChat:
		if strings.TrimSpace(reader.GetString("wechat.bot_token")) == "" {
			return "wechat.bot_token", "log in to WeChat from Settings > Channels, run `morph wechat login`, or set MISTER_MORPH_WECHAT_BOT_TOKEN", true
		}
	case managedRuntimeWhatsApp:
		if strings.TrimSpace(reader.GetString("whatsapp.api_token")) == "" {
			return "whatsapp.api_token", "set MISTER_MORPH_WHATSAPP_API_TOKEN or whatsapp.api_token", true
		}
	case managedRuntimeBluesky:
		if strings.TrimSpace(reader.GetString("bluesky.identifier")) == "" {
			return "bluesky.identifier", "set bluesky.identifier to the agent account's handle", true
		}
		if strings.TrimSpace(reader.GetString("bluesky.app_password")) == "" {
			return "bluesky.app_password", "set MISTER_MORPH_BLUESKY_APP_PASSWORD or bluesky.app_password", true
		}
	case managedRuntimeX:
		if strings.TrimSpace(reader.GetString("x.client_id")) == "" {
			return "x.client_id", "set x.client_id to the X app's OAuth 2.0 client ID", true
		}
		if !xlogin.Configured(reader.GetString("file_state_dir"), reader.GetString("x.refresh_token")) {
			return "x login", "log in from Settings > Channels > X, or run `morph x login`", true
		}
	default:
		if channelID, ok := parsePluginManagedRuntimeKind(kind); ok {
			plugin, _, _, field, hint, err := resolveManagedPluginChannel(reader.GetString("file_state_dir"), channelID)
			if err != nil || plugin == nil || field != "" {
				if field == "" {
					field = kind
				}
				return field, hint, true
			}
		}
	}
	return "", "", false
}

// accountDMStatusFunc records an account channel runtime's connection status for the overview.
func (s *managedRuntimeSupervisor) accountDMStatusFunc(kind string) func(string) {
	return func(status string) {
		if s.localRuntime != nil {
			s.localRuntime.SetAccountDMStatus(kind, status)
		}
	}
}

func (s *managedRuntimeSupervisor) accountDMDependencies(deps depsutil.CommonDependencies, runtimeValues llmutil.RuntimeValues, reader *viper.Viper) accountdm.Dependencies {
	return accountdm.Dependencies{
		CommonDependencies: deps,
		HandleModelCommand: func(text string) (string, bool, error) {
			return llmselect.ExecuteCommandText(runtimeValues, llmselect.ProcessStore(), text)
		},
		HandleSkillCommand: func(currentLoaded []string) (string, error) {
			return skillsutil.RenderSkillStatus(skillsutil.SkillsConfigFromReader(reader), currentLoaded)
		},
	}
}

func (s *managedRuntimeSupervisor) logger() *slog.Logger {
	if s != nil && s.localRuntime != nil {
		return s.localRuntime.currentLogger()
	}
	return slog.Default()
}

func managedRuntimeKindsFromReader(r interface {
	GetStringSlice(string) []string
}) ([]string, error) {
	if r == nil {
		return nil, nil
	}
	return normalizeManagedRuntimeKinds(r.GetStringSlice("console.managed_runtimes"))
}

func newManagedRuntimeTaskStore(kind string, maxItems int, deps depsutil.CommonDependencies) (daemonruntime.TaskView, error) {
	switch kind {
	case managedRuntimeTelegram, managedRuntimeSlack, managedRuntimeLark, managedRuntimeMixin, managedRuntimeDiscord, managedRuntimeWeChat, managedRuntimeWhatsApp, managedRuntimeBluesky, managedRuntimeX:
		return daemonruntime.NewTaskViewForTarget(kind, maxItems, daemonruntime.TaskViewConfig{
			PersistenceTargets: deps.TaskPersistenceTargets,
			TasksDir:           deps.RuntimePaths.TasksDir,
			JournalDir:         deps.RuntimePaths.JournalDir,
		})
	default:
		if channelID, ok := parsePluginManagedRuntimeKind(kind); ok {
			return daemonruntime.NewTaskViewForTarget(channelID, maxItems, daemonruntime.TaskViewConfig{
				PersistenceTargets: deps.TaskPersistenceTargets,
				TasksDir:           deps.RuntimePaths.TasksDir,
				JournalDir:         deps.RuntimePaths.JournalDir,
			})
		}
		return nil, fmt.Errorf("unsupported managed runtime %q", kind)
	}
}

func (s *managedRuntimeSupervisor) runManagedRuntime(ctx context.Context, generation uint64, kind string, run func(context.Context) error, cleanup func()) {
	defer func() {
		if cleanup != nil {
			cleanup()
		}
	}()
	err := run(ctx)
	localRuntime, onFatal, current := s.currentGenerationCallbacks(generation)
	if !current {
		return
	}
	if localRuntime != nil {
		localRuntime.SetManagedRuntimeRunning(kind, false)
	}
	if err == nil || errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return
	}
	if onFatal != nil {
		onFatal(fmt.Errorf("managed runtime %s failed: %w", kind, err))
	}
}

func (s *managedRuntimeSupervisor) currentGenerationCallbacks(generation uint64) (*consoleLocalRuntime, func(error), bool) {
	if s == nil {
		return nil, nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localRuntime, s.onFatal, s.generation == generation
}

func buildManagedRuntimeDepsFromReader(logger *slog.Logger, reader *viper.Viper) (depsutil.CommonDependencies, func(), error) {
	return buildManagedRuntimeDepsWithContext(context.Background(), logger, reader)
}

func buildManagedRuntimeDepsWithContext(ctx context.Context, logger *slog.Logger, reader *viper.Viper) (depsutil.CommonDependencies, func(), error) {
	deps, cleanup, _, err := buildManagedRuntimeDepsWithSharedMCP(ctx, logger, reader, nil)
	return deps, cleanup, err
}

func buildManagedRuntimeDepsWithSharedMCP(
	ctx context.Context,
	logger *slog.Logger,
	reader *viper.Viper,
	sharedMCP *consoleSharedMCPHost,
) (depsutil.CommonDependencies, func(), *consoleSharedMCPHost, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if reader == nil {
		return depsutil.CommonDependencies{}, nil, nil, fmt.Errorf("managed runtime config reader is required")
	}
	runtimeValues, err := llmutil.RuntimeValuesFromReader(reader)
	if err != nil {
		return depsutil.CommonDependencies{}, nil, nil, err
	}
	staticRegistryConfig, err := toolsutil.StaticRegistryConfigFromReader(reader)
	if err != nil {
		return depsutil.CommonDependencies{}, nil, nil, err
	}
	logOpts := logutil.LogOptionsFromConfig(logutil.LogOptionsConfigFromReader(reader))
	baseRegistry, awarenessRegistry, ownedMCP, err := buildConsoleRegistriesWithSharedMCP(ctx, logger, reader, sharedMCP)
	if err != nil {
		return depsutil.CommonDependencies{}, nil, nil, err
	}
	mcpHost := ownedMCP.rawHost()
	guardSnapshot, err := guard.SnapshotFromReader(reader)
	if err != nil {
		_ = ownedMCP.release()
		return depsutil.CommonDependencies{}, nil, nil, err
	}
	paths := runtimepaths.FromReader(reader)
	deps := depsutil.CommonDependencies{
		DefaultWorkspaceDir: strings.TrimSpace(reader.GetString("workspace_dir")),
		Logger: func() (*slog.Logger, error) {
			return logger, nil
		},
		LogOptions: func() agent.LogOptions {
			return logOpts
		},
		ResolveLLMRoute: func(purpose string) (llmutil.ResolvedRoute, error) {
			if strings.TrimSpace(purpose) == llmutil.RoutePurposeMainLoop {
				return llmselect.ResolveMainRoute(runtimeValues, llmselect.ProcessStore().Get())
			}
			return llmutil.ResolveRoute(runtimeValues, purpose)
		},
		ResolveLLMRouteWithProfile: func(purpose, profile string) (llmutil.ResolvedRoute, error) {
			return llmutil.ResolveRouteWithProfileOverride(runtimeValues, purpose, profile)
		},
		LLMValues: func() (llmutil.RuntimeValues, error) { return runtimeValues, nil },
		CreateLLMClient: func(route llmutil.ResolvedRoute) (llm.Client, error) {
			return llmutil.BuildRouteClient(
				route,
				nil,
				llmutil.ClientFromConfigWithValues,
				func(client llm.Client, cfg llmconfig.ClientConfig, _ string) llm.Client {
					return llmstats.WrapClient(client, llmstats.ClientOptions{
						Provider:            cfg.Provider,
						APIBase:             cfg.Endpoint,
						DefaultModel:        cfg.Model,
						ContextWindowTokens: cfg.ContextWindowTokens,
						UsageDBPath:         paths.UsageDBPath,
						TopicContextStore:   topiccontext.NewStore(paths.TopicContextPath),
						Logger:              logger,
					})
				},
				logger,
			)
		},
		CreateImageClient: func() (llm.ImageClient, error) {
			imageValues, err := llmutil.ImageRouteValues(runtimeValues, runtimeValues)
			if err != nil {
				return nil, err
			}
			client, err := llmutil.ImageClientFromValues(imageValues)
			if err != nil {
				return nil, err
			}
			meta := llmutil.ResolveImageClientMetadata(imageValues)
			return llmstats.WrapImageClient(client, llmstats.ClientOptions{
				Provider:     meta.Provider,
				APIBase:      meta.Endpoint,
				DefaultModel: meta.Model,
				UsageDBPath:  paths.UsageDBPath,
				Logger:       logger,
			}), nil
		},
		RuntimeToolsConfig:     toolsutil.LoadRuntimeToolsRegisterConfigFromReader(reader),
		RuntimePaths:           paths,
		AgentSettingsReader:    agentsettings.NewReaderSnapshot(reader),
		TaskPersistenceTargets: append([]string(nil), reader.GetStringSlice("tasks.persistence_targets")...),
		ToolTriggers: func(task string) map[string]bool {
			cfg := skillsutil.SkillsConfigFromReader(reader)
			refs := toolsutil.BuiltinToolTriggers(task, skillsutil.ResolveTaskSkillRefs(task, cfg))
			return refs
		},
		MCPServers: mcpHost.Servers(),
		LoadReferencedMCP: depsutil.MCPLoader(mcpHost, func(task string) map[string]bool {
			return skillsutil.ResolveTaskSkillRefs(task, skillsutil.SkillsConfigFromReader(reader))
		}, logger),
		RegisterTriggeredStaticTools: func(reg *tools.Registry, triggers map[string]bool) {
			toolsutil.RegisterStaticTools(reg, staticRegistryConfig, nil, triggers)
		},
		Registry: func() *tools.Registry {
			return baseRegistry
		},
		AwarenessRegistry: func() *tools.Registry {
			return awarenessRegistry
		},
		Guard: func(guardLogger *slog.Logger) (*guard.Guard, error) {
			if guardLogger == nil {
				guardLogger = logger
			}
			return guard.NewChecked(guardSnapshot, guardLogger)
		},
		PromptSpec: func(ctx context.Context, logger *slog.Logger, logOpts agent.LogOptions, task string, client llm.Client, model string, stickySkills []string) (agent.PromptSpec, []string, error) {
			cfg := skillsutil.SkillsConfigFromReader(reader)
			if len(stickySkills) > 0 {
				cfg.Requested = append(cfg.Requested, stickySkills...)
			}
			return skillsutil.PromptSpecWithSkills(ctx, logger, logOpts, task, client, model, cfg)
		},
	}
	return deps, func() {
		_ = ownedMCP.release()
	}, ownedMCP, nil
}
