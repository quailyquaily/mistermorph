---
title: Config Fields
description: Complete field map for config.yaml.
---

# Config Fields

Source of truth: `assets/config/config.example.yaml`.

All keys can be overridden by env vars (`MISTER_MORPH_...`). See [Environment Variables](/guide/env-vars-reference).

## Web Settings

Console Settings covers every supported public field on this page. It submits only changed fields and rejects stale file revisions instead of overwriting external edits. Secret values are redacted and can only be replaced or cleared. Environment- and command-line-managed fields are read-only. Each field reports whether it applies immediately, to new tasks, after a runtime restart, or after a process restart. Remote endpoint edits are executed by the selected Morph instance.

## Global

- `user_agent`: outbound HTTP user-agent for tools.

## LLM

- `llm.inference_provider` (human-facing provider; derives protocol provider and API Base)
- `llm.provider` (protocol provider; usually derived, kept for older configs and advanced overrides)
- `llm.model`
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
- `llm.profiles.<profile>.*` (named profile overrides, including `inference_provider`)
- `llm.profiles.<profile>.supports_image_parts`
- `llm.profiles.<profile>.headers.<name>` (optional profile-scoped headers)
- `llm.routes.<purpose>` (`main_loop|addressing|awareness|heartbeat|think|plan_create|image`)
- `llm.routes.<purpose>.profile`
- `llm.routes.<purpose>.candidates[].profile`
- `llm.routes.<purpose>.candidates[].weight`
- `llm.routes.<purpose>.fallback_profiles[]`
- `llm.routes.image` (the profile used by `image_generate` and `image_edit`; one profile only, no candidates or fallbacks)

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
- `tools.spawn.enabled`
- `tools.coder.enabled`
- `tools.coder.path_extra`
- `tools.coder.bypass_approvals.codex`
- `tools.coder.bypass_approvals.claude`
- `tools.coder.bypass_approvals.agy`
- `tools.coder.bypass_approvals.grok`
- `tools.contacts_send.enabled`
- `tools.job_manage.enabled`
- `tools.todo_update.enabled` (the earlier switch of `job_manage`; it applies while `tools.job_manage.enabled` is not set)
- `tools.plan_create.enabled`
- `tools.plan_create.max_steps`
- `tools.image_generate.enabled`
- `tools.image_edit.enabled`
- `tools.url_fetch.enabled`
- `tools.url_fetch.timeout`
- `tools.url_fetch.max_bytes`
- `tools.url_fetch.max_bytes_download`
- `tools.web_search.enabled`
- `tools.web_search.base_url`
- `tools.web_search.timeout`
- `tools.web_search.max_results`
- `tools.bash.enabled`
- `tools.bash.timeout`
- `tools.bash.max_output_bytes`
- `tools.bash.deny_paths` (`agent.db`, `jobs.db`, `config.yaml.imported` and the SQLite `-wal`, `-shm` and `-journal` files of those and of every listed entry are always denied, even by a list that leaves them out)
- `tools.bash.injected_env_vars` (string name or `{name, value}` object; string names are resolved from the parent environment at config load time)
- `tools.powershell.enabled`
- `tools.powershell.timeout`
- `tools.powershell.max_output_bytes`
- `tools.powershell.deny_paths` (`agent.db`, `jobs.db`, `config.yaml.imported` and the SQLite `-wal`, `-shm` and `-journal` files of those and of every listed entry are always denied, even by a list that leaves them out)
- `tools.powershell.injected_env_vars` (same format as `tools.bash.injected_env_vars`)

## MCP

- `mcp.servers[].name`
- `mcp.servers[].enable`
- `mcp.servers[].type` (`stdio|http`)
- `mcp.servers[].command`
- `mcp.servers[].args`
- `mcp.servers[].env`
- `mcp.servers[].url`
- `mcp.servers[].headers`
- `mcp.servers[].allowed_tools`

## Bus, Contacts, Tasks, Skills

- `bus.max_inflight`
- `contacts.dir_name`
- `contacts.proactive.failure_cooldown`
- `tasks.dir_name`
- `tasks.persistence_targets`
- `memories.enabled`
- `skills.dir_name`
- `skills.enabled`
- `skills.load`

`tasks.persistence_targets` only controls which runtime task projections are saved and restored across process restarts. Accepted task and topic changes from every runtime are still written to the unified journal.

## Server and Console

- `server.auth_token`
- `server.listen`
- `server.max_queue`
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

- `telegram.bot_token`
- `telegram.allowed_chat_ids`
- `telegram.group_trigger_mode`
- `telegram.addressing_confidence_threshold`
- `telegram.addressing_interject_threshold`
- `telegram.poll_timeout`
- `telegram.task_timeout`
- `telegram.max_concurrency`
- `telegram.serve_listen`

## Slack

- `slack.base_url`
- `slack.bot_token`
- `slack.app_token`
- `slack.allowed_team_ids`
- `slack.allowed_channel_ids`
- `slack.group_trigger_mode`
- `slack.addressing_confidence_threshold`
- `slack.addressing_interject_threshold`
- `slack.task_timeout`
- `slack.max_concurrency`
- `slack.serve_listen`

## LINE

- `line.base_url`
- `line.channel_access_token`
- `line.channel_secret`
- `line.webhook_listen`
- `line.webhook_path`
- `line.allowed_group_ids`
- `line.group_trigger_mode`
- `line.addressing_confidence_threshold`
- `line.addressing_interject_threshold`
- `line.task_timeout`
- `line.max_concurrency`
- `line.serve_listen`

## Lark

- `lark.base_url`
- `lark.app_id`
- `lark.app_secret`
- `lark.allowed_chat_ids`
- `lark.group_trigger_mode`
- `lark.addressing_confidence_threshold`
- `lark.addressing_interject_threshold`
- `lark.task_timeout`
- `lark.max_concurrency`
- `lark.serve_listen`

## Mixin Messenger

- `mixin.keystore_file`
- `mixin.allowed_conversation_ids`
- `mixin.task_timeout`
- `mixin.max_concurrency`
- `mixin.serve_listen`

## Discord

- `discord.base_url`
- `discord.bot_token`
- `discord.allowed_guild_ids`
- `discord.allowed_channel_ids`
- `discord.allowed_user_ids`
- `discord.group_trigger_mode`
- `discord.record_untriggered`
- `discord.addressing_confidence_threshold`
- `discord.addressing_interject_threshold`
- `discord.task_timeout`
- `discord.max_concurrency`
- `discord.serve_listen`

## WeChat

- `wechat.bot_token`
- `wechat.bot_id`
- `wechat.base_url`
- `wechat.task_timeout`
- `wechat.max_concurrency`
- `wechat.serve_listen`

## WhatsApp

- `whatsapp.api_token`
- `whatsapp.task_timeout`
- `whatsapp.max_concurrency`
- `whatsapp.serve_listen`

## Bluesky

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

## X

- `x.client_id`
- `x.client_secret`
- `x.refresh_token`
- `x.base_url`
- `x.owners`
- `x.dm.enabled`
- `x.dm.poll_interval`
- `x.dm.allowed_user_ids`
- `x.mentions.enabled`
- `x.mentions.poll_interval`
- `x.mentions.allowed_user_ids`
- `x.mentions.blocked_user_ids`
- `x.mentions.thread_context_depth`
- `x.mentions.max_reply_posts`
- `x.mentions.max_posts_per_day`
- `x.mentions.allow_links_in_posts`
- `x.task_timeout`
- `x.max_concurrency`
- `x.serve_listen`

## Heartbeat

- `heartbeat.enabled`
- `heartbeat.interval`

Heartbeat is scheduled by the cron service. Set `cron.enabled: true`; otherwise Heartbeat does not run.

## Loop Limits and File Storage

For how runtime-provided `workspace_dir` relates to `file_cache_dir` and `file_state_dir`, see [Filesystem Roots](/guide/filesystem-roots).

- `max_steps`
- `parse_retries`
- `max_token_budget`
- `tool_repeat_limit`
- `timeout`
- `file_state_dir`
- `file_cache_dir`
- `file_cache.max_age`
- `file_cache.max_files`
- `file_cache.max_total_bytes`
