package configdefaults

import (
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/platformutil"
	"github.com/quailyquaily/mistermorph/internal/updatecheck"
	"github.com/spf13/viper"
)

const (
	DefaultHeartbeatInterval  = 30 * time.Minute
	DefaultCronMaxConcurrency = 8
	DefaultLLMRequestTimeout  = 90 * time.Second
	DefaultMaxSteps           = agent.DefaultMaxSteps
	DefaultParseRetries       = agent.DefaultParseRetries
	DefaultMaxTokenBudget     = 0
	// DefaultContextCompactionMaxTriggerTokens is the input size, in tokens, a conversation is
	// compacted at on a model whose window would let it grow far past it.
	DefaultContextCompactionMaxTriggerTokens = 320000
	DefaultToolRepeatLimit                   = agent.DefaultToolRepeatLimit
	DefaultAgentMaxConcurrency               = agent.DefaultAgentMaxConcurrency
	DefaultCoderIdleSleepTimeout             = "30m"
	DefaultTaskTimeout                       = time.Hour
	DefaultFileCacheDir                      = "~/.cache/morph"
	DefaultFileCacheMaxAge                   = 7 * 24 * time.Hour
	DefaultFileCacheMaxFiles                 = 1000
	DefaultFileCacheMaxTotalBytes            = int64(512 * 1024 * 1024)
	DefaultChannelMaxConcurrency             = 8
	DefaultBusMaxInFlight                    = 1024
	DefaultServerMaxQueue                    = 100
	DefaultGroupTriggerMode                  = "talkative"
	DefaultAddressingThreshold               = 0.6
	DefaultTelegramPollTimeout               = 30 * time.Second
	DefaultSlackBaseURL                      = "https://slack.com/api"
	DefaultLineBaseURL                       = "https://api.line.me"
	DefaultLineWebhookListen                 = "127.0.0.1:18080"
	DefaultLineWebhookPath                   = "/line/webhook"
	DefaultLarkBaseURL                       = "https://open.feishu.cn/open-apis"
	DefaultAgentSendCooldown                 = 30 * time.Second
	DefaultAgentLinkMaxHops                  = 6
	DefaultAgentLinkQueueTTL                 = 24 * time.Hour
	DefaultAgentLinkInactiveAfter            = 24 * time.Hour
	DefaultAgentLinkReplyTimeout             = 2 * time.Minute
	DefaultConsolePairingLANPort             = 23019
	DefaultConsoleAwayRecapEnabled           = true
	DefaultConsoleAwayRecapQuietMinutes      = 5
	MinConsoleAwayRecapQuietMinutes          = 1
	MaxConsoleAwayRecapQuietMinutes          = 1440
	DefaultSkillsAutoExtractMinToolCalls     = 5
	MinSkillsAutoExtractMinToolCalls         = 2
	MaxSkillsAutoExtractMinToolCalls         = 100
)

// ClampConsoleAwayRecapQuietMinutes clamps quietMinutes into [1, 1440].
func ClampConsoleAwayRecapQuietMinutes(quietMinutes int) int {
	if quietMinutes < MinConsoleAwayRecapQuietMinutes {
		return MinConsoleAwayRecapQuietMinutes
	}
	if quietMinutes > MaxConsoleAwayRecapQuietMinutes {
		return MaxConsoleAwayRecapQuietMinutes
	}
	return quietMinutes
}

// ClampSkillsAutoExtractMinToolCalls clamps skills.auto_extract.min_tool_calls to [2, 100].
func ClampSkillsAutoExtractMinToolCalls(n int) int {
	if n < MinSkillsAutoExtractMinToolCalls {
		return MinSkillsAutoExtractMinToolCalls
	}
	if n > MaxSkillsAutoExtractMinToolCalls {
		return MaxSkillsAutoExtractMinToolCalls
	}
	return n
}

// Apply sets all shared defaults used by CLI and desktop console mode.
func Apply(v *viper.Viper) {
	if v == nil {
		return
	}

	v.SetDefault("llm.provider", "openai_resp")
	v.SetDefault("llm.inference_provider", "")
	v.SetDefault("llm.endpoint", "")
	v.SetDefault("llm.model", "")
	v.SetDefault("llm.api_key", "")
	v.SetDefault("llm.cache_ttl", "short")
	v.SetDefault("llm.cache_key_prefix", "")
	v.SetDefault("llm.request_timeout", DefaultLLMRequestTimeout)
	v.SetDefault("llm.tools_emulation_mode", "off")
	v.SetDefault("llm.cloudflare.account_id", "")
	v.SetDefault("llm.cloudflare.api_token", "")
	v.SetDefault("llm.image.request_timeout", 180*time.Second)
	v.SetDefault("llm.image.options.openai", map[string]any{})
	v.SetDefault("llm.image.options.gemini", map[string]any{})
	v.SetDefault("llm.image.options.cloudflare", map[string]any{})
	v.SetDefault("llm.transcription.request_timeout", 60*time.Second)
	v.SetDefault("llm.speech.request_timeout", 60*time.Second)

	v.SetDefault("max_steps", DefaultMaxSteps)
	v.SetDefault("parse_retries", DefaultParseRetries)
	v.SetDefault("max_token_budget", DefaultMaxTokenBudget)
	v.SetDefault("tool_repeat_limit", DefaultToolRepeatLimit)
	v.SetDefault("context_compaction.enabled", true)
	v.SetDefault("context_compaction.trigger_ratio", 0.80)
	v.SetDefault("context_compaction.max_trigger_tokens", DefaultContextCompactionMaxTriggerTokens)
	v.SetDefault("timeout", DefaultTaskTimeout)
	v.SetDefault("tools.plan_create.enabled", false)
	v.SetDefault("tools.plan_create.max_steps", 6)
	v.SetDefault("tools.image_generate.enabled", true)
	v.SetDefault("tools.image_edit.enabled", true)

	v.SetDefault("file_state_dir", "~/.morph")
	v.SetDefault("file_cache_dir", DefaultFileCacheDir)
	v.SetDefault("workspace_dir", "")
	v.SetDefault("file_cache.max_age", DefaultFileCacheMaxAge)
	v.SetDefault("file_cache.max_files", DefaultFileCacheMaxFiles)
	v.SetDefault("file_cache.max_total_bytes", DefaultFileCacheMaxTotalBytes)
	v.SetDefault("user_agent", "mistermorph/1.0 (+https://github.com/quailyquaily)")
	v.SetDefault("auto_update.enabled", false)
	v.SetDefault("auto_update.channel", updatecheck.BuildChannel())
	v.SetDefault("logging.file.dir", "")
	v.SetDefault("logging.file.max_age", 7*24*time.Hour)

	v.SetDefault("skills.enabled", true)
	v.SetDefault("skills.auto_extract.enabled", false)
	v.SetDefault("skills.auto_extract.min_tool_calls", DefaultSkillsAutoExtractMinToolCalls)
	v.SetDefault("plugins.enabled", true)
	v.SetDefault("skills.dir_name", "skills")
	v.SetDefault("skills.store.index_url", "https://raw.githubusercontent.com/quailyquaily/morph-skill-store/master/index.json")

	v.SetDefault("tasks.dir_name", "tasks")
	v.SetDefault("tasks.persistence_targets", []string{"console"})

	v.SetDefault("bus.max_inflight", DefaultBusMaxInFlight)

	v.SetDefault("contacts.dir_name", "contacts")
	v.SetDefault("contacts.proactive.failure_cooldown", 72*time.Hour)
	v.SetDefault("contacts.agent_send.cooldown", DefaultAgentSendCooldown)
	v.SetDefault("contacts.agent_link.enabled", true)
	v.SetDefault("contacts.agent_link.max_hops", DefaultAgentLinkMaxHops)
	v.SetDefault("contacts.agent_link.queue_ttl", DefaultAgentLinkQueueTTL)
	v.SetDefault("contacts.agent_link.inactive_after", DefaultAgentLinkInactiveAfter)
	v.SetDefault("contacts.agent_link.reply_timeout", DefaultAgentLinkReplyTimeout)

	v.SetDefault("server.auth_token", "")
	v.SetDefault("server.listen", "")
	v.SetDefault("server.max_queue", DefaultServerMaxQueue)
	v.SetDefault("server.relay.enabled", false)
	v.SetDefault("server.relay.url", "")
	v.SetDefault("server.relay.token", "")
	v.SetDefault("server.relay.endpoint_id", "")

	v.SetDefault("relay.listen", "127.0.0.1:9090")
	v.SetDefault("relay.token", "")

	v.SetDefault("console.listen", "127.0.0.1:9080")
	v.SetDefault("console.base_path", "/")
	v.SetDefault("console.static_dir", "")
	v.SetDefault("console.password", "")
	v.SetDefault("console.password_hash", "")
	v.SetDefault("console.session_ttl", 7*24*time.Hour)
	v.SetDefault("console.endpoints", []map[string]any{})
	v.SetDefault("console.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("console.user_name", "")
	v.SetDefault("console.pairing.enabled", false)
	v.SetDefault("console.pairing.lan_direct", true)
	v.SetDefault("console.pairing.lan_port", DefaultConsolePairingLANPort)
	v.SetDefault("console.away_recap.enabled", DefaultConsoleAwayRecapEnabled)
	v.SetDefault("console.away_recap.quiet_minutes", DefaultConsoleAwayRecapQuietMinutes)

	// Telegram is the channel-telegram plugin. The telegram.* keys are read for what the plugin's
	// own settings leave out (internal/telegramlegacy): group_trigger_mode and poll_timeout have
	// no default here, so that an unset key leaves the plugin's default alone.
	v.SetDefault("telegram.record_untriggered", true)
	v.SetDefault("telegram.addressing_confidence_threshold", DefaultAddressingThreshold)
	v.SetDefault("telegram.addressing_interject_threshold", DefaultAddressingThreshold)
	v.SetDefault("telegram.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("telegram.serve_listen", "")

	v.SetDefault("slack.base_url", DefaultSlackBaseURL)
	v.SetDefault("slack.bot_token", "")
	v.SetDefault("slack.app_token", "")
	v.SetDefault("slack.allowed_team_ids", []string{})
	v.SetDefault("slack.allowed_channel_ids", []string{})
	v.SetDefault("slack.task_timeout", 0*time.Second)
	v.SetDefault("slack.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("slack.group_trigger_mode", DefaultGroupTriggerMode)
	v.SetDefault("slack.record_untriggered", true)
	v.SetDefault("slack.addressing_confidence_threshold", DefaultAddressingThreshold)
	v.SetDefault("slack.addressing_interject_threshold", DefaultAddressingThreshold)
	v.SetDefault("slack.serve_listen", "")

	v.SetDefault("discord.record_untriggered", false)
	v.SetDefault("discord.addressing_confidence_threshold", DefaultAddressingThreshold)
	v.SetDefault("discord.addressing_interject_threshold", DefaultAddressingThreshold)

	v.SetDefault("line.base_url", DefaultLineBaseURL)
	v.SetDefault("line.channel_access_token", "")
	v.SetDefault("line.channel_secret", "")
	v.SetDefault("line.webhook_listen", DefaultLineWebhookListen)
	v.SetDefault("line.webhook_path", DefaultLineWebhookPath)
	v.SetDefault("line.allowed_group_ids", []string{})
	v.SetDefault("line.task_timeout", 0*time.Second)
	v.SetDefault("line.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("line.group_trigger_mode", DefaultGroupTriggerMode)
	v.SetDefault("line.record_untriggered", true)
	v.SetDefault("line.addressing_confidence_threshold", DefaultAddressingThreshold)
	v.SetDefault("line.addressing_interject_threshold", DefaultAddressingThreshold)
	v.SetDefault("line.serve_listen", "")

	v.SetDefault("lark.base_url", DefaultLarkBaseURL)
	v.SetDefault("lark.app_id", "")
	v.SetDefault("lark.app_secret", "")
	v.SetDefault("lark.allowed_chat_ids", []string{})
	v.SetDefault("lark.task_timeout", 0*time.Second)
	v.SetDefault("lark.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("lark.group_trigger_mode", DefaultGroupTriggerMode)
	v.SetDefault("lark.record_untriggered", true)
	v.SetDefault("lark.addressing_confidence_threshold", DefaultAddressingThreshold)
	v.SetDefault("lark.addressing_interject_threshold", DefaultAddressingThreshold)
	v.SetDefault("lark.serve_listen", "")

	v.SetDefault("mixin.keystore_file", "")
	v.SetDefault("mixin.allowed_conversation_ids", []string{})
	v.SetDefault("mixin.task_timeout", 0*time.Second)
	v.SetDefault("mixin.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("mixin.serve_listen", "")

	v.SetDefault("wecom.bot_id", "")
	v.SetDefault("wecom.bot_secret", "")
	v.SetDefault("wecom.confirmed_chat", false)
	v.SetDefault("wechat.bot_token", "")
	v.SetDefault("wechat.bot_id", "")
	v.SetDefault("wechat.base_url", "")
	v.SetDefault("wechat.task_timeout", 0*time.Second)
	v.SetDefault("wechat.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("wechat.serve_listen", "")

	v.SetDefault("whatsapp.api_token", "")
	v.SetDefault("whatsapp.task_timeout", 0*time.Second)
	v.SetDefault("whatsapp.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("whatsapp.serve_listen", "")

	v.SetDefault("bluesky.service_url", "https://bsky.social")
	v.SetDefault("bluesky.identifier", "")
	v.SetDefault("bluesky.app_password", "")
	v.SetDefault("bluesky.owners", []string{})
	v.SetDefault("bluesky.dm.enabled", true)
	v.SetDefault("bluesky.dm.poll_interval", 10*time.Second)
	v.SetDefault("bluesky.dm.allowed_user_ids", []string{})
	v.SetDefault("bluesky.mentions.enabled", true)
	v.SetDefault("bluesky.mentions.poll_interval", 30*time.Second)
	v.SetDefault("bluesky.mentions.allowed_user_ids", []string{})
	v.SetDefault("bluesky.mentions.blocked_user_ids", []string{})
	v.SetDefault("bluesky.mentions.thread_context_depth", 6)
	v.SetDefault("bluesky.mentions.max_reply_posts", 3)
	v.SetDefault("bluesky.task_timeout", 0*time.Second)
	v.SetDefault("bluesky.max_concurrency", DefaultChannelMaxConcurrency)
	v.SetDefault("bluesky.serve_listen", "")

	v.SetDefault("heartbeat.enabled", true)
	v.SetDefault("heartbeat.interval", DefaultHeartbeatInterval)
	v.SetDefault("cron.enabled", true)
	v.SetDefault("cron.max_concurrency", DefaultCronMaxConcurrency)

	v.SetDefault("secrets.allow_profiles", []string{})
	v.SetDefault("auth_profiles", map[string]any{})

	v.SetDefault("mcp.servers", []map[string]any{})

	v.SetDefault("guard.enabled", true)
	v.SetDefault("guard.network.url_fetch.allowed_url_prefixes", []string{"https://"})
	v.SetDefault("guard.network.url_fetch.deny_private_ips", true)
	v.SetDefault("guard.network.url_fetch.follow_redirects", false)
	v.SetDefault("guard.network.url_fetch.allow_proxy", true)
	v.SetDefault("guard.redaction.enabled", true)
	v.SetDefault("guard.redaction.patterns", []map[string]any{})
	v.SetDefault("guard.dir_name", "guard")
	v.SetDefault("guard.audit.jsonl_path", "")
	v.SetDefault("guard.audit.rotate_max_bytes", int64(100*1024*1024))
	v.SetDefault("guard.approvals.enabled", false)

	v.SetDefault("logging.level", "")
	v.SetDefault("logging.format", "text")
	v.SetDefault("logging.add_source", false)
	v.SetDefault("logging.include_thoughts", true)
	v.SetDefault("logging.include_tool_params", true)
	v.SetDefault("logging.include_skill_contents", false)
	v.SetDefault("logging.max_thought_chars", 2000)
	v.SetDefault("logging.max_json_bytes", 32*1024)
	v.SetDefault("logging.max_string_value_chars", 2000)
	v.SetDefault("logging.max_skill_content_chars", 8000)

	v.SetDefault("tools.read_file.max_bytes", 256*1024)
	v.SetDefault("tools.read_file.deny_paths", []string{"config.yaml", "config.yaml.imported", "agent.db"})

	v.SetDefault("tools.write_file.enabled", true)
	v.SetDefault("tools.write_file.max_bytes", 512*1024)
	v.SetDefault("tools.edit_file.enabled", true)
	v.SetDefault("tools.edit_file.max_bytes", 512*1024)
	v.SetDefault("tools.spawn.enabled", true)
	v.SetDefault("tools.coder.enabled", false)
	v.SetDefault("tools.coder.path_extra", []string{})
	v.SetDefault("tools.coder.idle_sleep_timeout", DefaultCoderIdleSleepTimeout)
	v.SetDefault("tools.coder.grok_quota_share.pool", "")
	v.SetDefault("tools.coder.grok_quota_share.source", false)
	v.SetDefault("tools.coder.bypass_approvals.codex", false)
	v.SetDefault("tools.coder.bypass_approvals.claude", false)
	v.SetDefault("tools.coder.bypass_approvals.agy", false)
	v.SetDefault("tools.coder.bypass_approvals.grok", false)
	v.SetDefault("tools.coder.bypass_approvals.copilot", false)
	v.SetDefault("tools.coder.bypass_approvals.muse", false)
	v.SetDefault("tools.agent_name_set", "scientists")
	v.SetDefault("tools.agent_max_concurrency", DefaultAgentMaxConcurrency)
	v.SetDefault("avatars.name_set", "rare")
	// A role set (internal/rolesets) in place of the name set, per kind; empty means names.
	v.SetDefault("tools.agent_role_set", "")
	v.SetDefault("avatars.role_set", "")

	// Platform-specific shell tool defaults:
	// - Windows: PowerShell enabled, Bash disabled
	// - Unix-like (Linux/macOS): Bash enabled, PowerShell disabled
	if platformutil.IsWindows() {
		v.SetDefault("tools.bash.enabled", false)
		v.SetDefault("tools.powershell.enabled", true)
	} else {
		v.SetDefault("tools.bash.enabled", true)
		v.SetDefault("tools.powershell.enabled", false)
	}
	v.SetDefault("tools.bash.timeout", time.Minute)
	v.SetDefault("tools.bash.max_output_bytes", 30000)
	v.SetDefault("tools.bash.deny_paths", []string{"config.yaml", "config.yaml.imported", "agent.db"})
	v.SetDefault("tools.bash.path_extra", []string{})
	v.SetDefault("tools.bash.injected_env_vars", []string{})

	// A bash command may run as root after the user approves it in a system dialog
	// (docs/tools.md); Linux and macOS.
	v.SetDefault("tools.bash.elevation.enabled", true)
	v.SetDefault("tools.bash.elevation.approval_timeout", 2*time.Minute)
	v.SetDefault("tools.bash.elevation.dialog", "")
	v.SetDefault("tools.bash.elevation.askpass", "")
	v.SetDefault("tools.bash.elevation.approver", "auto")

	v.SetDefault("tools.powershell.timeout", time.Minute)
	v.SetDefault("tools.powershell.max_output_bytes", 30000)
	v.SetDefault("tools.powershell.deny_paths", []string{"config.yaml", "config.yaml.imported", "agent.db"})
	v.SetDefault("tools.powershell.injected_env_vars", []string{})
	// A powershell command may run as administrator after the user approves the UAC prompt; Windows.
	v.SetDefault("tools.powershell.elevation.enabled", true)
	v.SetDefault("tools.powershell.elevation.approval_timeout", 2*time.Minute)

	v.SetDefault("tools.url_fetch.enabled", true)
	v.SetDefault("tools.url_fetch.timeout", 30*time.Second)
	v.SetDefault("tools.url_fetch.max_bytes", int64(512*1024))
	v.SetDefault("tools.url_fetch.max_bytes_download", int64(100*1024*1024))

	v.SetDefault("tools.web_search.enabled", true)
	v.SetDefault("tools.web_search.timeout", time.Minute)
	v.SetDefault("tools.web_search.max_results", 5)

	v.SetDefault("tools.contacts_send.enabled", true)
	// job_manage is on by default. Its switch, tools.job_manage.enabled, has no default here: while
	// a config does not set it, the earlier tools.todo_update.enabled applies (jobconfig.ToolEnabled).
	v.SetDefault("tools.todo_update.enabled", true)
	// On: MCP tools stay hidden until the model finds them. Without MCP tools to hide, tool_search
	// is not offered, so nothing changes.
	v.SetDefault("tools.tool_search.enabled", true)
	// The agent's own config tools, found with tool_search (internal/configtools).
	v.SetDefault("tools.config_get.enabled", true)
	v.SetDefault("tools.config_set.enabled", true)
	v.SetDefault("tools.codemode.enabled", true)
	v.SetDefault("tools.codemode.timeout", 120*time.Second)
	v.SetDefault("tools.codemode.max_tool_calls", 256)
	v.SetDefault("tools.codemode.max_parallel_calls", 4)
	v.SetDefault("tools.codemode.max_memory_bytes", int64(64*1024*1024))

	// Memories the agent saves on purpose, scoped to who may hear them (docs/memories.md).
	v.SetDefault("memories.enabled", true)

	// LLM usage rows in usage.db older than this many days are deleted daily; 0 keeps them all.
	v.SetDefault("stats.llm_usage.retention_days", 0)

}
