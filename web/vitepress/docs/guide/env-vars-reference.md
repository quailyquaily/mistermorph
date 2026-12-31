---
title: Environment Variables
description: Complete env var model, mapping rule, and compatibility variables.
---

# Environment Variables

## Precedence

Effective precedence is:

1. CLI flags
2. `MISTER_MORPH_*` env vars
3. Active config store (`<file_state_dir>/agent.db` by default, or the `--config` file)
4. Built-in defaults

## Complete Support Rule

All config keys are env-overridable through one rule:

- Prefix with `MISTER_MORPH_`
- Convert to upper case
- Replace `.` and `-` with `_`

Examples:

- `llm.api_key` -> `MISTER_MORPH_LLM_API_KEY`
- `tools.bash.enabled` -> `MISTER_MORPH_TOOLS_BASH_ENABLED`
- `tools.powershell.enabled` -> `MISTER_MORPH_TOOLS_POWERSHELL_ENABLED`
- `tools.spawn.enabled` -> `MISTER_MORPH_TOOLS_SPAWN_ENABLED`
- `tools.coder.enabled` -> `MISTER_MORPH_TOOLS_CODER_ENABLED`
- `tools.coder.path_extra` -> `MISTER_MORPH_TOOLS_CODER_PATH_EXTRA`
- `tools.coder.bypass_approvals.codex` -> `MISTER_MORPH_TOOLS_CODER_BYPASS_APPROVALS_CODEX`
- `tools.coder.bypass_approvals.claude` -> `MISTER_MORPH_TOOLS_CODER_BYPASS_APPROVALS_CLAUDE`
- `mcp.servers` -> `MISTER_MORPH_MCP_SERVERS`

So all fields listed in [Config Fields](/guide/config-reference) are supported as env vars.

## High-Frequency Variables

- `MISTER_MORPH_CONFIG`
- `MISTER_MORPH_FILE_STATE_DIR`
- `MISTER_MORPH_FILE_CACHE_DIR`
- `MISTER_MORPH_WORKSPACE_DIR`
- `MISTER_MORPH_LLM_INFERENCE_PROVIDER`
- `MISTER_MORPH_LLM_PROVIDER`
- `MISTER_MORPH_LLM_ENDPOINT`
- `MISTER_MORPH_LLM_MODEL`
- `MISTER_MORPH_LLM_API_KEY`
- `MISTER_MORPH_SERVER_AUTH_TOKEN`
- `MISTER_MORPH_SERVER_RELAY_TOKEN`
- `MISTER_MORPH_RELAY_TOKEN`
- `MISTER_MORPH_CONSOLE_PASSWORD`
- `MISTER_MORPH_CONSOLE_PASSWORD_HASH`
- `MISTER_MORPH_TELEGRAM_BOT_TOKEN` (also `TELEGRAM_BOT_TOKEN`, the name the `channel-telegram` plugin reads)
- `MISTER_MORPH_SLACK_BOT_TOKEN` (legacy fallback when `channel-slack` `bot_token` / `SLACK_BOT_TOKEN` is unset)
- `MISTER_MORPH_SLACK_APP_TOKEN` (legacy fallback when `channel-slack` `app_token` / `SLACK_APP_TOKEN` is unset)
- `MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN` (legacy fallback when `channel-line` `channel_access_token` / `LINE_CHANNEL_ACCESS_TOKEN` is unset)
- `MISTER_MORPH_LINE_CHANNEL_SECRET` (legacy fallback when `channel-line` `channel_secret` / `LINE_CHANNEL_SECRET` is unset)
- `MISTER_MORPH_LARK_APP_ID` (legacy fallback when `channel-lark` `app_id` / `LARK_APP_ID` is unset)
- `MISTER_MORPH_LARK_APP_SECRET` (legacy fallback when `channel-lark` `app_secret` / `LARK_APP_SECRET` is unset)
- `MIXIN_KEYSTORE_JSON` (the `channel-mixin` plugin's keystore, as JSON; a plugin variable may not start with `MISTER_MORPH_`)
- `MISTER_MORPH_MIXIN_KEYSTORE_FILE`, `MISTER_MORPH_MIXIN_KEYSTORE_JSON` (legacy names of the Go runtime, read when the plugin has no keystore of its own)
- `MISTER_MORPH_WECHAT_BOT_TOKEN` (used by the built-in `channel-wechat` plugin when it has no bot token of its own)
- `MISTER_MORPH_WECOM_BOT_ID`
- `MISTER_MORPH_WECOM_BOT_SECRET`
- `MISTER_MORPH_WHATSAPP_API_TOKEN` (used by the built-in `channel-whatsapp` plugin when it has no API key of its own)
- `MISTER_MORPH_BLUESKY_APP_PASSWORD` (legacy; used when the `channel-bluesky` plugin has no app password of its own)

Built-in JavaScript channel plugins (`channel-bluesky`, `channel-discord`, `channel-lark`, `channel-line`, `channel-slack`, `channel-telegram`, `channel-wechat`, `channel-whatsapp` and `channel-x`) read their own declared environment variables when plugin config fields are left empty:

- `BLUESKY_IDENTIFIER`
- `BLUESKY_APP_PASSWORD`
- `BLUESKY_OWNER_USER_IDS`
- `DISCORD_BOT_TOKEN`
- `LARK_APP_ID`
- `LARK_APP_SECRET`
- `LINE_CHANNEL_ACCESS_TOKEN`
- `LINE_CHANNEL_SECRET`
- `SLACK_BOT_TOKEN`
- `SLACK_APP_TOKEN`
- `WECHAT_BOT_TOKEN`
- `WHATSAPP_API_TOKEN`
- `X_CLIENT_ID`
- `X_CLIENT_SECRET`
- `X_REFRESH_TOKEN`
- `X_OWNER_USER_IDS`

## `${ENV_VAR}` Expansion Inside Config

YAML scalar values in config support `${ENV_VAR}` expansion. Comments and mapping keys are not expanded.

Expansion happens on parsed config values before they are passed to Viper. It may normalize the in-memory YAML formatting, but it does not write back to the config file.

```yaml
llm:
  api_key: "${OPENAI_API_KEY}"
mcp:
  servers:
    - name: remote
      headers:
        Authorization: "Bearer ${MCP_REMOTE_TOKEN}"
```

Notes:

- only `${NAME}` form is expanded (bare `$NAME` is not expanded)
- missing environment variables expand to empty string with a warning
- secret scalar fields also support **OS keyring references** (`${secret:<opaque-id>}`, written automatically by interactive setup and Console Settings) and **AWS Secrets Manager references** (`${aws-sm:<secret-id>}` or `${aws-sm:<secret-id>#<json-field>}`)

## Runtime & Special Environment Variables

- `MISTERMORPH_RUNTIME_TOKEN`: Bearer token read by `morph chat --runtime-url <url>` when connecting to an explicit remote Console `/runtime` API (note: no underscore between `MISTER` and `MORPH`).
- `MISTER_MORPH_DISABLE_KEYRING=1`: Disables OS keyring reads/writes completely (stores submitted secrets in the `0600` config store instead; existing `${secret:...}` references fail to load).
- `NO_COLOR` and `TERM=dumb`: Disable ANSI color output in the CLI.

## Practical Pattern

For secrets, keep config value as `${ENV_VAR}` and set the secret in runtime environment.
