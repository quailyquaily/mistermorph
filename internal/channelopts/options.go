package channelopts

import (
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	mixinruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/mixin"
	"github.com/quailyquaily/mistermorph/internal/codersessions"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/spf13/viper"
)

type ConfigReader interface {
	Get(string) any
	GetStringSlice(string) []string
	GetString(string) string
	GetFloat64(string) float64
	GetDuration(string) time.Duration
	GetInt(string) int
	GetInt64(string) int64
	GetBool(string) bool
}

func RelayOptionsFromReader(r ConfigReader) daemonruntime.RelayOptions {
	if r == nil {
		return daemonruntime.RelayOptions{}
	}
	return daemonruntime.RelayOptions{
		Enabled:    r.GetBool("server.relay.enabled"),
		URL:        strings.TrimSpace(r.GetString("server.relay.url")),
		Token:      strings.TrimSpace(r.GetString("server.relay.token")),
		EndpointID: strings.TrimSpace(r.GetString("server.relay.endpoint_id")),
	}
}

func agentLimitsFromReader(r ConfigReader) agent.Limits {
	if r == nil {
		return agent.Limits{}
	}
	return agent.Limits{
		MaxSteps:        r.GetInt("max_steps"),
		ParseRetries:    r.GetInt("parse_retries"),
		MaxTokenBudget:  r.GetInt("max_token_budget"),
		ToolRepeatLimit: r.GetInt("tool_repeat_limit"),
		ContextCompaction: agent.NewContextCompactionConfig(
			r.GetBool("context_compaction.enabled"),
			r.GetFloat64("context_compaction.trigger_ratio"),
		).WithMaxTriggerTokens(r.GetInt("context_compaction.max_trigger_tokens")),
	}
}

func engineToolsConfigFromReader(r ConfigReader) agent.EngineToolsConfig {
	return agent.EngineToolsConfig{
		SpawnEnabled:          r.GetBool("tools.spawn.enabled"),
		CoderEnabled:          r.GetBool("tools.coder.enabled"),
		CoderEnv:              shellenv.CoderEnvFromConfig(r),
		CoderIdleSleepTimeout: codersessions.IdleSleepTimeoutFromReader(r),
		WorkerNameSet:         agent.NormalizeWorkerNameSet(r.GetString("tools.agent_name_set")),
		WorkerRoles:           rolesets.WorkerRoles(r),
		AgentMaxConcurrency:   agent.NormalizeAgentMaxConcurrency(r.GetInt("tools.agent_max_concurrency")),
	}
}

type HeartbeatConfig struct {
	Enabled  bool
	Interval time.Duration
}

func HeartbeatConfigFromReader(r ConfigReader) HeartbeatConfig {
	if r == nil {
		return HeartbeatConfig{}
	}
	return HeartbeatConfig{
		Enabled:  r.GetBool("heartbeat.enabled"),
		Interval: r.GetDuration("heartbeat.interval"),
	}
}

func HeartbeatConfigFromViper() HeartbeatConfig {
	return HeartbeatConfigFromReader(viper.GetViper())
}

type CronConfig struct {
	Enabled bool
	// MaxConcurrency is how many TODO items may run at once.
	MaxConcurrency int
}

func CronConfigFromReader(r ConfigReader) CronConfig {
	if r == nil {
		return CronConfig{}
	}
	return CronConfig{
		Enabled:        r.GetBool("cron.enabled"),
		MaxConcurrency: r.GetInt("cron.max_concurrency"),
	}
}

func CronConfigFromViper() CronConfig {
	return CronConfigFromReader(viper.GetViper())
}

type MixinConfig struct {
	AllowedConversationIDs []string
	TaskTimeout            time.Duration
	GlobalTaskTimeout      time.Duration
	MaxConcurrency         int
	FileCacheDir           string
	ServerListen           string
	ServerAuthToken        string
	ServerMaxQueue         int
	ServerRelay            daemonruntime.RelayOptions
	BusMaxInFlight         int
	AgentLimits            agent.Limits
	EngineToolsConfig      agent.EngineToolsConfig
}

type MixinInput struct {
	KeystoreFile           string
	AllowedConversationIDs []string
	TaskTimeout            time.Duration
	MaxConcurrency         int
	InspectPrompt          bool
	InspectRequest         bool
}

func MixinConfigFromReader(r ConfigReader) MixinConfig {
	if r == nil {
		return MixinConfig{}
	}
	return MixinConfig{
		AllowedConversationIDs: append([]string(nil), r.GetStringSlice("mixin.allowed_conversation_ids")...),
		TaskTimeout:            r.GetDuration("mixin.task_timeout"),
		GlobalTaskTimeout:      r.GetDuration("timeout"),
		MaxConcurrency:         r.GetInt("mixin.max_concurrency"),
		FileCacheDir:           strings.TrimSpace(r.GetString("file_cache_dir")),
		ServerListen:           strings.TrimSpace(r.GetString("mixin.serve_listen")),
		ServerAuthToken:        strings.TrimSpace(r.GetString("server.auth_token")),
		ServerMaxQueue:         r.GetInt("server.max_queue"),
		ServerRelay:            RelayOptionsFromReader(r),
		BusMaxInFlight:         r.GetInt("bus.max_inflight"),
		AgentLimits:            agentLimitsFromReader(r),
		EngineToolsConfig:      engineToolsConfigFromReader(r),
	}
}

func MixinConfigFromViper() MixinConfig {
	return MixinConfigFromReader(viper.GetViper())
}

func BuildMixinRunOptions(cfg MixinConfig, in MixinInput) mixinruntime.RunOptions {
	allowedConversationIDs := normalizeTrimmedUniqueStrings(in.AllowedConversationIDs)
	if len(allowedConversationIDs) == 0 {
		allowedConversationIDs = normalizeTrimmedUniqueStrings(cfg.AllowedConversationIDs)
	}
	taskTimeout := in.TaskTimeout
	if taskTimeout <= 0 {
		taskTimeout = cfg.TaskTimeout
	}
	if taskTimeout <= 0 {
		taskTimeout = cfg.GlobalTaskTimeout
	}
	maxConcurrency := in.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = cfg.MaxConcurrency
	}

	return mixinruntime.RunOptions{
		KeystoreFile:           strings.TrimSpace(in.KeystoreFile),
		AllowedConversationIDs: allowedConversationIDs,
		TaskTimeout:            taskTimeout,
		MaxConcurrency:         maxConcurrency,
		FileCacheDir:           strings.TrimSpace(cfg.FileCacheDir),
		ServerListen:           strings.TrimSpace(cfg.ServerListen),
		ServerAuthToken:        cfg.ServerAuthToken,
		ServerMaxQueue:         cfg.ServerMaxQueue,
		ServerRelay:            cfg.ServerRelay,
		BusMaxInFlight:         cfg.BusMaxInFlight,
		AgentLimits:            cfg.AgentLimits,
		EngineToolsConfig:      cfg.EngineToolsConfig,
		InspectPrompt:          in.InspectPrompt,
		InspectRequest:         in.InspectRequest,
	}
}

func normalizeTrimmedUniqueStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
