package integration

import (
	"errors"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"log/slog"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/channelopts"
	"github.com/quailyquaily/mistermorph/internal/chatinfo"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/jobconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/logutil"
	"github.com/quailyquaily/mistermorph/internal/mcphost"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/spf13/viper"
)

func loadRuntimeSnapshot(cfg Config) runtimeSnapshot {
	v := viper.New()
	ApplyViperDefaults(v)
	var rawCoderEnv any
	hasRawCoderEnv := false
	for k, value := range cfg.Overrides {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if key == "tools.coder.env" {
			rawCoderEnv = value
			hasRawCoderEnv = true
		}
		v.Set(key, value)
	}
	snap := loadRuntimeSnapshotFromReader(v)
	if hasRawCoderEnv {
		snap.Registry.ToolsCoderExtraEnv = parseCoderExtraEnv(rawCoderEnv)
	}
	return snap
}

func loadRuntimeSnapshotFromReader(v *viper.Viper) runtimeSnapshot {
	if v == nil {
		v = viper.New()
		ApplyViperDefaults(v)
	}

	paths := runtimepaths.FromReader(v)

	logger, loggerErr := logutil.LoggerFromConfig(logutil.LoggerConfigFromReader(v))
	if loggerErr != nil {
		logger = slog.Default()
	}
	logOpts := cloneLogOptions(logutil.LogOptionsFromConfig(logutil.LogOptionsConfigFromReader(v)))
	llmValues, llmErr := llmutil.RuntimeValuesFromReader(v)
	staticRegistry, registryErr := toolsutil.StaticRegistryConfigFromReader(v)
	runtimeTools := toolsutil.LoadRuntimeToolsRegisterConfigFromReader(v)
	guardConfig, guardErr := guard.SnapshotFromReader(v)
	defaultWorkspaceDir, workspaceErr := workspace.ValidateDefaultDir(v.GetString("workspace_dir"))

	return runtimeSnapshot{
		Logger:            logger,
		InitErr:           errors.Join(loggerErr, llmErr, registryErr, guardErr, workspaceErr),
		LogOptions:        logOpts,
		LLMValues:         llmValues,
		LLMRequestTimeout: v.GetDuration("llm.request_timeout"),
		AgentLimits: agent.Limits{
			MaxSteps:        v.GetInt("max_steps"),
			ParseRetries:    v.GetInt("parse_retries"),
			MaxTokenBudget:  v.GetInt("max_token_budget"),
			ToolRepeatLimit: v.GetInt("tool_repeat_limit"),
			ContextCompaction: agent.NewContextCompactionConfig(
				v.GetBool("context_compaction.enabled"),
				v.GetFloat64("context_compaction.trigger_ratio"),
			).WithMaxTriggerTokens(v.GetInt("context_compaction.max_trigger_tokens")),
		},
		SkillsConfig:   cloneSkillsConfig(skillsutil.SkillsConfigFromReader(v)),
		StaticRegistry: staticRegistry,
		Registry: registrySnapshot{
			ToolsSpawnEnabled:          v.GetBool("tools.spawn.enabled"),
			ToolsCoderEnabled:          v.GetBool("tools.coder.enabled"),
			ToolsCoderEnv:              shellenv.CoderEnvFromConfig(v),
			ToolsCoderExtraEnv:         parseCoderExtraEnv(v.Get("tools.coder.env")),
			ToolsCoderIdleSleepTimeout: codersessions.IdleSleepTimeoutFromReader(v),
			ToolsAgentNameSet:          agent.NormalizeWorkerNameSet(v.GetString("tools.agent_name_set")),
			ToolsAgentRoles:            rolesets.WorkerRoles(v),
			ToolsAgentMaxConcurrency:   agent.NormalizeAgentMaxConcurrency(v.GetInt("tools.agent_max_concurrency")),
			ToolsPlanCreateEnabled:     v.GetBool("tools.plan_create.enabled"),
			ToolsPlanCreateMaxSteps:    v.GetInt("tools.plan_create.max_steps"),
			ToolsJobManageEnabled:      jobconfig.ToolEnabled(v),
			ToolsImageGenerateEnabled:  v.GetBool("tools.image_generate.enabled"),
			ToolsImageEditEnabled:      v.GetBool("tools.image_edit.enabled"),
			TaskPersistenceTargets:     append([]string(nil), v.GetStringSlice("tasks.persistence_targets")...),
			ToolSearch:                 runtimeTools.ToolSearch,
			CodeMode:                   runtimeTools.CodeMode,
		},
		Guard: guardConfig,
		Telegram: telegramSnapshot{
			Base:   channelopts.PluginChannelConfigFromReader(v),
			Run:    telegramlegacy.RunSettingsFromReader(v),
			Config: telegramlegacy.LegacyConfig(v),
		},
		Slack:               slacklegacy.SettingsFrom(v),
		PluginChannel:       channelopts.PluginChannelConfigFromReader(v),
		Mixin:               mixinlegacy.SettingsFrom(v),
		WeChat:              channelopts.WeChatConfigFromReader(v),
		WhatsApp:            channelopts.WhatsAppConfigFromReader(v),
		MCPServers:          mcphost.MCPConfigFromReader(v),
		Paths:               paths,
		DefaultWorkspaceDir: defaultWorkspaceDir,
		AgentSettings:       agentsettings.NewReaderSnapshot(v),
		TaskTimeout:         v.GetDuration("timeout"),
		Server: serverSnapshot{
			Listen:    strings.TrimSpace(v.GetString("server.listen")),
			AuthToken: strings.TrimSpace(v.GetString("server.auth_token")),
			MaxQueue:  v.GetInt("server.max_queue"),
		},
		Heartbeat: channelopts.HeartbeatConfigFromReader(v),
		Cron:      channelopts.CronConfigFromReader(v),
		ChatInfo:  chatinfo.FetcherOptionsFromReader(v),
	}
}
