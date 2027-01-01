---
title: Config Fields
description: Complete configuration field map (stored in agent.db by default, or in a --config YAML file).
---

# Config Fields

Source of truth: [`assets/config/config.example.yaml`](https://github.com/quailyquaily/mistermorph/blob/master/assets/config/config.example.yaml).

Without `--config`, configuration is stored in `<file_state_dir>/agent.db` and edited via Console Settings or `morph config`. All keys can also be overridden by env vars (`MISTER_MORPH_...`). See [Environment Variables](/guide/env-vars-reference).

## Web Settings

Console Settings covers every supported public field on this page. It submits only changed fields and rejects stale file revisions instead of overwriting external edits. Secret values are redacted and can only be replaced or cleared. Environment- and command-line-managed fields are read-only. Each field reports whether it applies immediately, to new tasks, after a runtime restart, or after a process restart. Remote endpoint edits are executed by the selected Morph instance.

## Global

- `user_agent`: outbound HTTP user-agent for tools.
- `auto_update.enabled`: enable update checks for desktop/CLI/Console.
- `auto_update.channel`: update release channel (`community`, etc.).

## LLM

- `llm.inference_provider` (human-facing provider; derives protocol provider and API Base)
- `llm.provider` (protocol provider; usually derived, kept for older configs and advanced overrides)
- `llm.model`
- `llm.description` (optional note on what the default profile is good for, surfaced by `list_model_profiles`)
- `llm.abilities` (`text`, `decision`, `image`, `transcription`, `speech`; empty means `text`)
- `llm.context_window_tokens` (optional override when a custom/local model is absent from the built-in catalog)
- `llm.supports_image_parts` (optional `true|false`; overrides model-name detection of image input for the default profile)
- `llm.endpoint` (API Base; required only for `*_compatible` inference providers)
- `llm.api_key`
- `llm.headers.<name>` (optional custom HTTP headers)
- `llm.cache_ttl`
- `llm.cache_key_prefix`
- `llm.request_timeout`
- `llm.temperature` (optional)
- `llm.reasoning_effort`
- `llm.reasoning_budget_tokens` (optional; ignored with a warning for `openai_resp`)
- `llm.pricing_file`
- `llm.tools_emulation_mode` (`off|fallback|force`)
- `llm.azure.deployment`
- `llm.bedrock.aws_key`
- `llm.bedrock.aws_secret`
- `llm.bedrock.aws_session_token`
- `llm.bedrock.aws_profile`
- `llm.bedrock.region`
- `llm.bedrock.model_arn`
- `llm.cloudflare.account_id`
- `llm.cloudflare.api_token`
- `llm.image.request_timeout`
- `llm.image.options.openai`
- `llm.image.options.gemini`
- `llm.image.options.cloudflare`
- `llm.transcription.request_timeout`
- `llm.speech.request_timeout`
- `llm.speech.voice`
- `llm.speech.instructions`
- `llm.profiles.<profile>.*` (independent named profile definitions — blank fields do **not** inherit from top-level `llm.*`; supports `inference_provider`, `description`, `abilities`, `context_window_tokens`, etc.)
- `llm.profiles.<profile>.supports_image_parts`
- `llm.profiles.<profile>.headers.<name>` (optional profile-scoped headers)
- `llm.routes.<purpose>` (`main_loop|decision|awareness|think|plan_create|privacy|image|transcription|speech`; legacy aliases `addressing` and `heartbeat` remain accepted)
- `llm.routes.<purpose>.profile`
- `llm.routes.<purpose>.candidates[].profile`
- `llm.routes.<purpose>.candidates[].weight`
- `llm.routes.<purpose>.fallback_profiles[]`
- `llm.routes.image` / `llm.routes.transcription` / `llm.routes.speech` (single profile only; no candidates or fallbacks)

## Logging

- `logging.level`
- `logging.format`
- `logging.add_source`
- `logging.file.dir`
- `logging.file.max_age`
- `logging.include_thoughts`
- `logging.include_tool_params`
- `logging.include_skill_contents`
- `logging.max_thought_chars`
- `logging.max_json_bytes`
- `logging.max_string_value_chars`
- `logging.max_skill_content_chars`
- `logging.redact_keys`

## Secrets and Auth Profiles

- `secrets.allow_profiles`
- `secrets.aws_secrets_manager.region`
- `secrets.aws_secrets_manager.profile`
- `auth_profiles.<id>.credential.kind`
- `auth_profiles.<id>.credential.secret`
- `auth_profiles.<id>.allow.url_prefixes`
- `auth_profiles.<id>.allow.methods`
- `auth_profiles.<id>.allow.follow_redirects`
- `auth_profiles.<id>.allow.allow_proxy`
- `auth_profiles.<id>.allow.deny_private_ips`
- `auth_profiles.<id>.bindings.url_fetch.inject.location`
- `auth_profiles.<id>.bindings.url_fetch.inject.name`
- `auth_profiles.<id>.bindings.url_fetch.inject.format`
- `auth_profiles.<id>.bindings.url_fetch.allow_user_headers`
- `auth_profiles.<id>.bindings.url_fetch.user_header_allowlist`

## Guard

- `guard.enabled`
- `guard.dir_name`
- `guard.network.url_fetch.allowed_url_prefixes`
- `guard.network.url_fetch.deny_private_ips`
- `guard.network.url_fetch.follow_redirects`
- `guard.network.url_fetch.allow_proxy`
- `guard.redaction.enabled`
- `guard.redaction.patterns`
- `guard.audit.jsonl_path`
- `guard.audit.rotate_max_bytes`
- `guard.approvals.enabled`

## Tools

The Console Setup / Settings UI and `/api/settings/agent` reuse the same nested shape under `tools.<name>.enabled`.

Shell defaults are platform-specific:

- Linux/macOS: `tools.bash.enabled=true`, `tools.powershell.enabled=false`
- Windows: `tools.bash.enabled=false`, `tools.powershell.enabled=true`
- You can still override either value explicitly.

- `tools.read_file.max_bytes`
- `tools.read_file.deny_paths` (also applies to `send_file`) (`agent.db`, `jobs.db`, `config.yaml.imported` and the SQLite `-wal`, `-shm` and `-journal` files of those and of every listed entry are always denied, even by a list that leaves them out)
- `tools.write_file.enabled`
- `tools.write_file.max_bytes`
- `tools.edit_file.enabled`
- `tools.edit_file.max_bytes` (largest file `edit_file` edits, and largest result it writes)
- `tools.spawn.enabled`
- `tools.coder.enabled`
- `tools.coder.path_extra`
- `tools.coder.bypass_approvals.codex`
- `tools.coder.bypass_approvals.claude`
- `tools.coder.bypass_approvals.agy`
- `tools.coder.bypass_approvals.grok`
- `tools.coder.bypass_approvals.copilot`
- `tools.coder.bypass_approvals.muse`
- `tools.coder.grok_quota_share.pool`
- `tools.coder.grok_quota_share.source`
- `tools.agent_name_set` (`scientists|musicians|artists|rare`)
- `tools.agent_role_set` (role set ID or `plugin:<name>`)
- `tools.agent_max_concurrency` (default `4`)
- `tools.contacts_send.enabled`
- `tools.job_manage.enabled`
- `tools.todo_update.enabled` (the earlier switch of `job_manage`; it applies while `tools.job_manage.enabled` is not set)
- `tools.tool_search.enabled`
- `tools.config_get.enabled`
- `tools.config_set.enabled`
- `tools.codemode.enabled`
- `tools.codemode.timeout`
- `tools.codemode.max_tool_calls`
- `tools.codemode.max_parallel_calls`
- `tools.codemode.max_memory_bytes`
- `tools.plan_create.enabled`
- `tools.plan_create.max_steps`
- `tools.image_generate.enabled`
- `tools.image_edit.enabled`
- `tools.url_fetch.enabled`
- `tools.url_fetch.timeout`
- `tools.url_fetch.max_bytes`
- `tools.url_fetch.max_bytes_download`
- `tools.web_search.enabled`
- `tools.web_search.timeout`
- `tools.web_search.max_results`
- `tools.bash.enabled`
- `tools.bash.timeout`
- `tools.bash.max_output_bytes`
- `tools.bash.deny_paths` (`agent.db`, `jobs.db`, `config.yaml.imported` and the SQLite `-wal`, `-shm` and `-journal` files of those and of every listed entry are always denied, even by a list that leaves them out)
- `tools.bash.path_extra`
- `tools.bash.injected_env_vars` (string name or `{name, value}` object; string names are resolved from the parent environment at config load time)
- `tools.bash.elevation.enabled`
- `tools.bash.elevation.approval_timeout`
- `tools.bash.elevation.dialog`
- `tools.bash.elevation.askpass`
- `tools.bash.elevation.approver` (`auto|client|dialog`)
- `tools.powershell.enabled`
- `tools.powershell.timeout`
- `tools.powershell.max_output_bytes`
- `tools.powershell.deny_paths` (`agent.db`, `jobs.db`, `config.yaml.imported` and the SQLite `-wal`, `-shm` and `-journal` files of those and of every listed entry are always denied, even by a list that leaves them out)
- `tools.powershell.injected_env_vars` (same format as `tools.bash.injected_env_vars`)
- `tools.powershell.elevation.enabled`
- `tools.powershell.elevation.approval_timeout`

## MCP

- `mcp.servers[].name`
- `mcp.servers[].enable`
- `mcp.servers[].on_demand`
- `mcp.servers[].description`
- `mcp.servers[].type` (`stdio|http`)
- `mcp.servers[].command`
- `mcp.servers[].args`
- `mcp.servers[].env`
- `mcp.servers[].url`
- `mcp.servers[].headers`
- `mcp.servers[].allowed_tools`

## Bus, Contacts, Avatars, Tasks, Memories, Stats, Skills, Plugins

- `bus.max_inflight`
- `contacts.dir_name`
- `contacts.proactive.failure_cooldown`
- `contacts.agent_send.cooldown`
- `contacts.agent_link.enabled`
- `contacts.agent_link.max_hops`
- `contacts.agent_link.queue_ttl`
- `contacts.agent_link.inactive_after`
- `contacts.agent_link.reply_timeout`
- `avatars.name_set`
- `avatars.role_set`
- `tasks.dir_name`
- `tasks.persistence_targets`
- `memories.enabled`
- `stats.llm_usage.retention_days`
- `skills.dir_name`
- `skills.enabled`
- `skills.load`
- `skills.store.index_url`
- `plugins.enabled`

`tasks.persistence_targets` only controls which runtime task projections are saved and restored across process restarts. Accepted task and topic changes from every runtime are still written to the unified journal.

## Server, Relay, and Console

- `server.auth_token`
- `server.listen`
- `server.max_queue`
- `server.relay.enabled`
- `server.relay.url`
- `server.relay.token`
- `server.relay.endpoint_id`
- `relay.listen`
- `relay.token`
- `console.listen`
- `console.base_path`
- `console.static_dir`
- `console.password`
- `console.password_hash`
- `console.session_ttl`
- `console.managed_runtimes`
- `console.max_concurrency`
- `console.user_name`
- `console.endpoints[].name`
- `console.endpoints[].url`
- `console.endpoints[].auth_token`

`console.session_ttl` (default `168h`, 7 days) is the inactivity window for Console sign-in sessions. Genuine user activity in the Console renews a live session (keeping the same bearer token) via `POST /api/auth/renew`, with throttled, monotonic writes persisted to `agent.db`. Passive background polling and long-lived WebSockets alone do not extend the session; expired or logged-out tokens are never revived. Changing it requires a Console restart.

`console.max_concurrency` (default 8) is how many Console topics run a task at once. Tasks in one topic always run one after another; further topics wait in order for a free slot. The limit is local to the Console's own runtime: each channel has its own `<channel>.max_concurrency` (default 8, one slot per chat or conversation), the TODO scheduler has `cron.max_concurrency` (default 8), and there is no process-wide total. Set `1` to run one topic at a time; values below 1 fall back to the default.

`console.user_name` is how the Console's user is addressed, asked on the first page of Setup: one line of 1 to 80 characters, with the white space around it dropped. New Console tasks record it as the name of their sender; the identifiers `console:user` and `console` stay as they are, and tasks already recorded keep the name they had. Empty (the default) means "Console User". It is read again for every new task, so a change needs no restart.

## Telegram

Telegram is run by the built-in `channel-telegram` plugin, configured in Console **Settings › Channels › Telegram** or with `morph plugins config channel-telegram` (`bot_token`, `group_trigger_mode`, `allowed_chat_ids`, `owner_user_ids`, `poll_timeout_seconds`, `base_url`). The keys below are those of the Go runtime it replaced. They are still read: the first five as a fallback for a setting the plugin does not have saved, the rest as how the channel is run.

- `telegram.bot_token`
- `telegram.allowed_chat_ids`
- `telegram.group_trigger_mode` (unset means the plugin's default, `strict`)
- `telegram.record_untriggered`
- `telegram.addressing_confidence_threshold`
- `telegram.addressing_interject_threshold`
- `telegram.poll_timeout`
- `telegram.base_url`
- `telegram.task_timeout`
- `telegram.max_concurrency`
- `telegram.serve_listen`

## Slack (Legacy Fallback & Runtime Settings)

Slack runs as the built-in `channel-slack` JavaScript channel plugin (configured in Console **Settings › Channels › Slack**, `morph plugins config channel-slack`, or `SLACK_BOT_TOKEN` / `SLACK_APP_TOKEN`). The `slack.*` keys below remain supported as legacy fallbacks when plugin fields are unset and for runtime concurrency/timeout tuning:

- `slack.base_url`
- `slack.bot_token`
- `slack.app_token`
- `slack.allowed_team_ids`
- `slack.allowed_channel_ids`
- `slack.group_trigger_mode`
- `slack.record_untriggered`
- `slack.addressing_confidence_threshold`
- `slack.addressing_interject_threshold`
- `slack.task_timeout`
- `slack.max_concurrency`
- `slack.serve_listen`

## LINE (Legacy Fallback & Runtime Settings)

LINE runs as the built-in `channel-line` JavaScript channel plugin (configured in Console **Settings › Channels › LINE**, `morph plugins config channel-line`, or `LINE_CHANNEL_ACCESS_TOKEN` / `LINE_CHANNEL_SECRET`). LINE sends its webhook requests to `/webhooks/channel/line`. The `line.*` keys below remain supported as legacy fallbacks when plugin fields are unset and for runtime tuning; `line.webhook_listen` and `line.webhook_path` apply to `morph line`:

- `line.base_url`
- `line.channel_access_token`
- `line.channel_secret`
- `line.webhook_listen`
- `line.webhook_path`
- `line.allowed_group_ids`
- `line.group_trigger_mode`
- `line.record_untriggered`
- `line.addressing_confidence_threshold`
- `line.addressing_interject_threshold`
- `line.task_timeout`
- `line.max_concurrency`
- `line.serve_listen`

## Lark (Legacy Fallback & Runtime Settings)

Lark / Feishu runs as the built-in `channel-lark` JavaScript channel plugin (configured in Console **Settings › Channels › Lark / Feishu**, `morph plugins config channel-lark`, or `LARK_APP_ID` / `LARK_APP_SECRET`). The `lark.*` keys below remain supported as legacy fallbacks when plugin fields are unset and for runtime concurrency/timeout tuning:

- `lark.base_url`
- `lark.app_id`
- `lark.app_secret`
- `lark.allowed_chat_ids`
- `lark.group_trigger_mode`
- `lark.record_untriggered`
- `lark.addressing_confidence_threshold`
- `lark.addressing_interject_threshold`
- `lark.task_timeout`
- `lark.max_concurrency`
- `lark.serve_listen`

## Mixin Messenger

Mixin runs as the built-in `channel-mixin` plugin, configured in Console (**Settings › Channels › Mixin**), with `morph plugins config channel-mixin`, or with `MIXIN_KEYSTORE_JSON`. The keys below are those of the earlier Go runtime: `keystore_file` and `allowed_conversation_ids` are read for each plugin setting that has no value of its own, and the rest configure `morph mixin` and Console's `plugin:mixin` runner.

- `mixin.keystore_file`
- `mixin.allowed_conversation_ids`
- `mixin.task_timeout`
- `mixin.max_concurrency`
- `mixin.serve_listen`

## WeChat

WeChat is the built-in `channel-wechat` plugin; its bot is plugin config (`bot_token`, `bot_id`, `base_url`, written by the QR sign-in). These keys from the Go runtime it replaced are still read (`wechat.bot_token`, `wechat.bot_id` and `wechat.base_url` only while the plugin has no bot token of its own):

- `wechat.bot_token`
- `wechat.bot_id`
- `wechat.base_url`
- `wechat.task_timeout`
- `wechat.max_concurrency`
- `wechat.serve_listen`

## WeCom

- `wecom.bot_id`
- `wecom.bot_secret`
- `wecom.confirmed_chat`

The built-in `channel-wecom` plugin that holds the socket has no settings of its own.

## WhatsApp

WhatsApp is the built-in `channel-whatsapp` plugin; its API key is plugin config (`api_token`). These keys from the Go runtime it replaced are still read (`whatsapp.api_token` only when the plugin has no key of its own):

- `whatsapp.api_token`
- `whatsapp.task_timeout`
- `whatsapp.max_concurrency`
- `whatsapp.serve_listen`

## Bluesky (legacy)

Bluesky is the built-in `channel-bluesky` plugin. These keys of the retired Go runtime fill plugin settings that have no value of their own; a value saved for the plugin always wins. See [`docs/channels/bluesky.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/bluesky.md).

- `bluesky.service_url`
- `bluesky.identifier`
- `bluesky.app_password`
- `bluesky.owners`
- `bluesky.dm.enabled`
- `bluesky.dm.poll_interval`
- `bluesky.dm.allowed_user_ids`
- `bluesky.mentions.enabled`
- `bluesky.mentions.poll_interval`
- `bluesky.mentions.allowed_user_ids`
- `bluesky.mentions.blocked_user_ids`
- `bluesky.mentions.thread_context_depth`
- `bluesky.mentions.max_reply_posts`
- `bluesky.task_timeout`
- `bluesky.max_concurrency`
- `bluesky.serve_listen`

> Bluesky (`channel-bluesky`), Discord (`channel-discord`), LINE (`channel-line`), Lark / Feishu (`channel-lark`), Slack (`channel-slack`), Telegram (`channel-telegram`), WeChat (`channel-wechat`), WhatsApp (`channel-whatsapp`) and X (`channel-x`) are configured as built-in JavaScript channel plugins via Console **Settings › Channels** or `morph plugins config`.

## Cron & Heartbeat

- `cron.enabled`
- `cron.max_concurrency`
- `heartbeat.enabled`
- `heartbeat.interval`

Heartbeat is scheduled by the cron service. Set `cron.enabled: true`; otherwise Heartbeat does not run.

## Compaction, Loop Limits, and File Storage

For how `workspace_dir` relates to `file_cache_dir` and `file_state_dir`, see [Filesystem Roots](/guide/filesystem-roots).

- `context_compaction.enabled`
- `context_compaction.trigger_ratio`
- `context_compaction.max_trigger_tokens`: compacts at this many input tokens at the latest (default `320000`), so a model with a very large window does not carry `trigger_ratio` of it; `0` uses `trigger_ratio` alone. A value near the size of the tools and system prompt compacts rarely: there is little left to fold
- `max_steps`
- `parse_retries`
- `max_token_budget`
- `tool_repeat_limit`
- `timeout`
- `workspace_dir`
- `file_state_dir`
- `file_cache_dir`
- `file_cache.max_age`
- `file_cache.max_files`
- `file_cache.max_total_bytes`
