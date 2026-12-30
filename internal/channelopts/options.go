package channelopts

import (
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	larkruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/lark"
	lineruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/line"
	mixinruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/mixin"
	slackruntime "github.com/quailyquaily/mistermorph/internal/channelruntime/slack"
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

type SlackConfig struct {
	AllowedTeamIDs                       []string
	AllowedChannelIDs                    []string
	DefaultGroupTriggerMode              string
	RecordUntriggered                    bool
	DefaultAddressingConfidenceThreshold float64
	DefaultAddressingInterjectThreshold  float64
	TaskTimeout                          time.Duration
	GlobalTaskTimeout                    time.Duration
	MaxConcurrency                       int
	FileCacheDir                         string
	ServerListen                         string
	ServerAuthToken                      string
	ServerMaxQueue                       int
	ServerRelay                          daemonruntime.RelayOptions
	BaseURL                              string
	BusMaxInFlight                       int
	RequestTimeout                       time.Duration
	AgentLimits                          agent.Limits
	EngineToolsConfig                    agent.EngineToolsConfig
}

type SlackInput struct {
	BotToken                      string
	AppToken                      string
	AllowedTeamIDs                []string
	AllowedChannelIDs             []string
	GroupTriggerMode              string
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	BaseURL                       string
	Hooks                         slackruntime.Hooks
	InspectPrompt                 bool
	InspectRequest                bool
}

func SlackConfigFromReader(r ConfigReader) SlackConfig {
	if r == nil {
		return SlackConfig{}
	}
	return SlackConfig{
		AllowedTeamIDs:                       append([]string(nil), r.GetStringSlice("slack.allowed_team_ids")...),
		AllowedChannelIDs:                    append([]string(nil), r.GetStringSlice("slack.allowed_channel_ids")...),
		DefaultGroupTriggerMode:              strings.TrimSpace(r.GetString("slack.group_trigger_mode")),
		RecordUntriggered:                    r.GetBool("slack.record_untriggered"),
		DefaultAddressingConfidenceThreshold: r.GetFloat64("slack.addressing_confidence_threshold"),
		DefaultAddressingInterjectThreshold:  r.GetFloat64("slack.addressing_interject_threshold"),
		TaskTimeout:                          r.GetDuration("slack.task_timeout"),
		GlobalTaskTimeout:                    r.GetDuration("timeout"),
		MaxConcurrency:                       r.GetInt("slack.max_concurrency"),
		FileCacheDir:                         strings.TrimSpace(r.GetString("file_cache_dir")),
		ServerListen:                         strings.TrimSpace(r.GetString("slack.serve_listen")),
		ServerAuthToken:                      strings.TrimSpace(r.GetString("server.auth_token")),
		ServerMaxQueue:                       r.GetInt("server.max_queue"),
		ServerRelay:                          RelayOptionsFromReader(r),
		BaseURL:                              strings.TrimSpace(r.GetString("slack.base_url")),
		BusMaxInFlight:                       r.GetInt("bus.max_inflight"),
		RequestTimeout:                       r.GetDuration("llm.request_timeout"),
		AgentLimits:                          agentLimitsFromReader(r),
		EngineToolsConfig:                    engineToolsConfigFromReader(r),
	}
}

func SlackConfigFromViper() SlackConfig {
	return SlackConfigFromReader(viper.GetViper())
}

func BuildSlackRunOptions(cfg SlackConfig, in SlackInput) slackruntime.RunOptions {
	allowedTeamIDs := append([]string(nil), in.AllowedTeamIDs...)
	if len(allowedTeamIDs) == 0 {
		allowedTeamIDs = append([]string(nil), cfg.AllowedTeamIDs...)
	}
	allowedChannelIDs := append([]string(nil), in.AllowedChannelIDs...)
	if len(allowedChannelIDs) == 0 {
		allowedChannelIDs = append([]string(nil), cfg.AllowedChannelIDs...)
	}

	groupTriggerMode := strings.TrimSpace(in.GroupTriggerMode)
	if groupTriggerMode == "" {
		groupTriggerMode = strings.TrimSpace(cfg.DefaultGroupTriggerMode)
	}
	addressingConfidenceThreshold := in.AddressingConfidenceThreshold
	if addressingConfidenceThreshold <= 0 {
		addressingConfidenceThreshold = cfg.DefaultAddressingConfidenceThreshold
	}
	addressingInterjectThreshold := in.AddressingInterjectThreshold
	if addressingInterjectThreshold <= 0 {
		addressingInterjectThreshold = cfg.DefaultAddressingInterjectThreshold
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
	fileCacheDir := strings.TrimSpace(cfg.FileCacheDir)
	serverListen := strings.TrimSpace(cfg.ServerListen)
	baseURL := strings.TrimSpace(in.BaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(cfg.BaseURL)
	}

	return slackruntime.RunOptions{
		BotToken:                      strings.TrimSpace(in.BotToken),
		AppToken:                      strings.TrimSpace(in.AppToken),
		AllowedTeamIDs:                allowedTeamIDs,
		AllowedChannelIDs:             allowedChannelIDs,
		GroupTriggerMode:              groupTriggerMode,
		RecordUntriggered:             cfg.RecordUntriggered,
		AddressingConfidenceThreshold: addressingConfidenceThreshold,
		AddressingInterjectThreshold:  addressingInterjectThreshold,
		TaskTimeout:                   taskTimeout,
		MaxConcurrency:                maxConcurrency,
		FileCacheDir:                  fileCacheDir,
		Server: slackruntime.ServerOptions{
			Listen:    serverListen,
			AuthToken: cfg.ServerAuthToken,
			MaxQueue:  cfg.ServerMaxQueue,
			Relay:     cfg.ServerRelay,
		},
		BaseURL:           baseURL,
		BusMaxInFlight:    cfg.BusMaxInFlight,
		RequestTimeout:    cfg.RequestTimeout,
		AgentLimits:       cfg.AgentLimits,
		EngineToolsConfig: cfg.EngineToolsConfig,
		Hooks:             in.Hooks,
		InspectPrompt:     in.InspectPrompt,
		InspectRequest:    in.InspectRequest,
	}
}

type LineConfig struct {
	AllowedGroupIDsRaw                   []string
	DefaultGroupTriggerMode              string
	RecordUntriggered                    bool
	DefaultAddressingConfidenceThreshold float64
	DefaultAddressingInterjectThreshold  float64
	TaskTimeout                          time.Duration
	GlobalTaskTimeout                    time.Duration
	MaxConcurrency                       int
	FileCacheDir                         string
	ServerListen                         string
	ServerAuthToken                      string
	ServerMaxQueue                       int
	ServerRelay                          daemonruntime.RelayOptions
	BaseURL                              string
	WebhookListen                        string
	WebhookPath                          string
	BusMaxInFlight                       int
	RequestTimeout                       time.Duration
	AgentLimits                          agent.Limits
	EngineToolsConfig                    agent.EngineToolsConfig
}

type LineInput struct {
	ChannelAccessToken            string
	ChannelSecret                 string
	AllowedGroupIDs               []string
	GroupTriggerMode              string
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	BaseURL                       string
	WebhookListen                 string
	WebhookPath                   string
	InspectPrompt                 bool
	InspectRequest                bool
}

type LarkConfig struct {
	AllowedChatIDs                       []string
	DefaultGroupTriggerMode              string
	RecordUntriggered                    bool
	DefaultAddressingConfidenceThreshold float64
	DefaultAddressingInterjectThreshold  float64
	TaskTimeout                          time.Duration
	GlobalTaskTimeout                    time.Duration
	MaxConcurrency                       int
	FileCacheDir                         string
	ServerListen                         string
	ServerAuthToken                      string
	ServerMaxQueue                       int
	ServerRelay                          daemonruntime.RelayOptions
	BaseURL                              string
	BusMaxInFlight                       int
	RequestTimeout                       time.Duration
	AgentLimits                          agent.Limits
	EngineToolsConfig                    agent.EngineToolsConfig
}

type LarkInput struct {
	AppID                         string
	AppSecret                     string
	AllowedChatIDs                []string
	GroupTriggerMode              string
	AddressingConfidenceThreshold float64
	AddressingInterjectThreshold  float64
	TaskTimeout                   time.Duration
	MaxConcurrency                int
	BaseURL                       string
	InspectPrompt                 bool
	InspectRequest                bool
}

func LineConfigFromReader(r ConfigReader) LineConfig {
	if r == nil {
		return LineConfig{}
	}
	return LineConfig{
		AllowedGroupIDsRaw:                   append([]string(nil), r.GetStringSlice("line.allowed_group_ids")...),
		DefaultGroupTriggerMode:              strings.TrimSpace(r.GetString("line.group_trigger_mode")),
		RecordUntriggered:                    r.GetBool("line.record_untriggered"),
		DefaultAddressingConfidenceThreshold: r.GetFloat64("line.addressing_confidence_threshold"),
		DefaultAddressingInterjectThreshold:  r.GetFloat64("line.addressing_interject_threshold"),
		TaskTimeout:                          r.GetDuration("line.task_timeout"),
		GlobalTaskTimeout:                    r.GetDuration("timeout"),
		MaxConcurrency:                       r.GetInt("line.max_concurrency"),
		FileCacheDir:                         strings.TrimSpace(r.GetString("file_cache_dir")),
		ServerListen:                         strings.TrimSpace(r.GetString("line.serve_listen")),
		ServerAuthToken:                      strings.TrimSpace(r.GetString("server.auth_token")),
		ServerMaxQueue:                       r.GetInt("server.max_queue"),
		ServerRelay:                          RelayOptionsFromReader(r),
		BaseURL:                              strings.TrimSpace(r.GetString("line.base_url")),
		WebhookListen:                        strings.TrimSpace(r.GetString("line.webhook_listen")),
		WebhookPath:                          strings.TrimSpace(r.GetString("line.webhook_path")),
		BusMaxInFlight:                       r.GetInt("bus.max_inflight"),
		RequestTimeout:                       r.GetDuration("llm.request_timeout"),
		AgentLimits:                          agentLimitsFromReader(r),
		EngineToolsConfig:                    engineToolsConfigFromReader(r),
	}
}

func LineConfigFromViper() LineConfig {
	return LineConfigFromReader(viper.GetViper())
}

func LarkConfigFromReader(r ConfigReader) LarkConfig {
	if r == nil {
		return LarkConfig{}
	}
	return LarkConfig{
		AllowedChatIDs:                       append([]string(nil), r.GetStringSlice("lark.allowed_chat_ids")...),
		DefaultGroupTriggerMode:              strings.TrimSpace(r.GetString("lark.group_trigger_mode")),
		RecordUntriggered:                    r.GetBool("lark.record_untriggered"),
		DefaultAddressingConfidenceThreshold: r.GetFloat64("lark.addressing_confidence_threshold"),
		DefaultAddressingInterjectThreshold:  r.GetFloat64("lark.addressing_interject_threshold"),
		TaskTimeout:                          r.GetDuration("lark.task_timeout"),
		GlobalTaskTimeout:                    r.GetDuration("timeout"),
		MaxConcurrency:                       r.GetInt("lark.max_concurrency"),
		FileCacheDir:                         strings.TrimSpace(r.GetString("file_cache_dir")),
		ServerListen:                         strings.TrimSpace(r.GetString("lark.serve_listen")),
		ServerAuthToken:                      strings.TrimSpace(r.GetString("server.auth_token")),
		ServerMaxQueue:                       r.GetInt("server.max_queue"),
		ServerRelay:                          RelayOptionsFromReader(r),
		BaseURL:                              strings.TrimSpace(r.GetString("lark.base_url")),
		BusMaxInFlight:                       r.GetInt("bus.max_inflight"),
		RequestTimeout:                       r.GetDuration("llm.request_timeout"),
		AgentLimits:                          agentLimitsFromReader(r),
		EngineToolsConfig:                    engineToolsConfigFromReader(r),
	}
}

func LarkConfigFromViper() LarkConfig {
	return LarkConfigFromReader(viper.GetViper())
}

func BuildLineRunOptions(cfg LineConfig, in LineInput) lineruntime.RunOptions {
	allowedGroupIDs := normalizeTrimmedUniqueStrings(in.AllowedGroupIDs)
	if len(allowedGroupIDs) == 0 {
		allowedGroupIDs = normalizeTrimmedUniqueStrings(cfg.AllowedGroupIDsRaw)
	}

	groupTriggerMode := strings.TrimSpace(in.GroupTriggerMode)
	if groupTriggerMode == "" {
		groupTriggerMode = strings.TrimSpace(cfg.DefaultGroupTriggerMode)
	}
	addressingConfidenceThreshold := in.AddressingConfidenceThreshold
	if addressingConfidenceThreshold <= 0 {
		addressingConfidenceThreshold = cfg.DefaultAddressingConfidenceThreshold
	}
	addressingInterjectThreshold := in.AddressingInterjectThreshold
	if addressingInterjectThreshold <= 0 {
		addressingInterjectThreshold = cfg.DefaultAddressingInterjectThreshold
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
	fileCacheDir := strings.TrimSpace(cfg.FileCacheDir)
	serverListen := strings.TrimSpace(cfg.ServerListen)
	baseURL := strings.TrimSpace(in.BaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(cfg.BaseURL)
	}
	webhookListen := strings.TrimSpace(in.WebhookListen)
	if webhookListen == "" {
		webhookListen = strings.TrimSpace(cfg.WebhookListen)
	}
	webhookPath := strings.TrimSpace(in.WebhookPath)
	if webhookPath == "" {
		webhookPath = strings.TrimSpace(cfg.WebhookPath)
	}

	return lineruntime.RunOptions{
		ChannelAccessToken:            strings.TrimSpace(in.ChannelAccessToken),
		ChannelSecret:                 strings.TrimSpace(in.ChannelSecret),
		AllowedGroupIDs:               allowedGroupIDs,
		GroupTriggerMode:              groupTriggerMode,
		RecordUntriggered:             cfg.RecordUntriggered,
		AddressingConfidenceThreshold: addressingConfidenceThreshold,
		AddressingInterjectThreshold:  addressingInterjectThreshold,
		TaskTimeout:                   taskTimeout,
		MaxConcurrency:                maxConcurrency,
		FileCacheDir:                  fileCacheDir,
		ServerListen:                  serverListen,
		ServerAuthToken:               cfg.ServerAuthToken,
		ServerMaxQueue:                cfg.ServerMaxQueue,
		ServerRelay:                   cfg.ServerRelay,
		BaseURL:                       baseURL,
		WebhookListen:                 webhookListen,
		WebhookPath:                   webhookPath,
		BusMaxInFlight:                cfg.BusMaxInFlight,
		RequestTimeout:                cfg.RequestTimeout,
		AgentLimits:                   cfg.AgentLimits,
		EngineToolsConfig:             cfg.EngineToolsConfig,
		InspectPrompt:                 in.InspectPrompt,
		InspectRequest:                in.InspectRequest,
	}
}

func BuildLarkRunOptions(cfg LarkConfig, in LarkInput) larkruntime.RunOptions {
	allowedChatIDs := normalizeTrimmedUniqueStrings(in.AllowedChatIDs)
	if len(allowedChatIDs) == 0 {
		allowedChatIDs = normalizeTrimmedUniqueStrings(cfg.AllowedChatIDs)
	}

	groupTriggerMode := strings.TrimSpace(in.GroupTriggerMode)
	if groupTriggerMode == "" {
		groupTriggerMode = strings.TrimSpace(cfg.DefaultGroupTriggerMode)
	}
	addressingConfidenceThreshold := in.AddressingConfidenceThreshold
	if addressingConfidenceThreshold <= 0 {
		addressingConfidenceThreshold = cfg.DefaultAddressingConfidenceThreshold
	}
	addressingInterjectThreshold := in.AddressingInterjectThreshold
	if addressingInterjectThreshold <= 0 {
		addressingInterjectThreshold = cfg.DefaultAddressingInterjectThreshold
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
	fileCacheDir := strings.TrimSpace(cfg.FileCacheDir)
	serverListen := strings.TrimSpace(cfg.ServerListen)
	baseURL := strings.TrimSpace(in.BaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(cfg.BaseURL)
	}

	return larkruntime.RunOptions{
		AppID:                         strings.TrimSpace(in.AppID),
		AppSecret:                     strings.TrimSpace(in.AppSecret),
		AllowedChatIDs:                allowedChatIDs,
		GroupTriggerMode:              groupTriggerMode,
		RecordUntriggered:             cfg.RecordUntriggered,
		AddressingConfidenceThreshold: addressingConfidenceThreshold,
		AddressingInterjectThreshold:  addressingInterjectThreshold,
		TaskTimeout:                   taskTimeout,
		MaxConcurrency:                maxConcurrency,
		FileCacheDir:                  fileCacheDir,
		ServerListen:                  serverListen,
		ServerAuthToken:               cfg.ServerAuthToken,
		ServerMaxQueue:                cfg.ServerMaxQueue,
		ServerRelay:                   cfg.ServerRelay,
		BaseURL:                       baseURL,
		BusMaxInFlight:                cfg.BusMaxInFlight,
		RequestTimeout:                cfg.RequestTimeout,
		AgentLimits:                   cfg.AgentLimits,
		EngineToolsConfig:             cfg.EngineToolsConfig,
		InspectPrompt:                 in.InspectPrompt,
		InspectRequest:                in.InspectRequest,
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
