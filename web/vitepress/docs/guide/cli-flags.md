---
title: CLI Flags
description: Supported subcommands and command-line flags for the morph CLI.
---

# CLI Flags

This page lists user-facing commands and flags from `morph --help` and `<subcommand> --help`.

Running bare `morph` with no subcommand starts interactive terminal chat (equivalent to `morph chat` and accepting all `chat` flags).

## Global Flags

Inherited by most subcommands:

- `--state-dir`: State directory path (default `~/.morph`; resolved before reading `agent.db`).
- `--config`: Optional config file path (when omitted, config is stored in `<state-dir>/agent.db`).
- `--log-level`: Logging level, `debug|info|warn|error`.
- `--log-format`: Logging format, `text|json`.
- `--log-add-source`: Include source `file:line` in logs.
- `--log-include-thoughts`: Include model reasoning/thoughts in logs.
- `--log-include-tool-params`: Include tool call params in logs.
- `--log-include-skill-contents`: Include loaded `SKILL.md` contents in logs.
- `--log-max-thought-chars`: Max characters of thought to log.
- `--log-max-json-bytes`: Max bytes of JSON params to log.
- `--log-max-string-value-chars`: Max characters per logged string value.
- `--log-max-skill-content-chars`: Max `SKILL.md` characters to log.
- `--log-redact-key`: Extra parameter keys to redact in logs (repeatable).

## `chat` (and bare `morph`)

- `--runtime-url`: Connect to an explicit Console `/runtime` URL instead of running locally (reads `MISTERMORPH_RUNTIME_TOKEN`).
- `--topic`: Open an existing topic ID on startup.
- `--workspace`: Attach a workspace directory for this chat session.
- `--no-workspace`: Start chat without a workspace attachment.
- `--profile`: Named LLM profile override.
- `--provider`: Provider override.
- `--endpoint`: Provider base URL override.
- `--model`: Model override.
- `--api-key`: API key override.
- `--llm-request-timeout`: Per-LLM HTTP request timeout.
- `--skill`: Skill name or ID to load (repeatable).
- `--skills-dir`: Skills root directory (repeatable).
- `--skills-enabled`: Enable configured skills loading.
- `--max-steps`: Max tool-call steps.
- `--parse-retries`: Max JSON parse retries.
- `--max-token-budget`: Max cumulative token budget.
- `--tool-repeat-limit`: Force final when the same successful tool call repeats this many times.
- `--timeout`: Overall task timeout.
- `--verbose`: Show info-level logs during chat.

## `run [task...]`

Accepts positional task text (`morph run "Hello"`) or `--task` (or stdin when neither is given).

- `--task`: Task to run (mutually exclusive with positional task arguments).
- `--workspace`: Attach a workspace directory for this run.
- `--no-workspace`: Run without a workspace directory.
- `--heartbeat`: Run a single heartbeat check and ignore task/stdin.
- `--interactive`: Allow `Ctrl+C` pause and interactive context injection.
- `--provider`, `--endpoint`, `--model`, `--api-key`, `--llm-request-timeout`
- `--skill` (repeatable), `--skills-dir` (repeatable), `--skills-enabled`
- `--max-steps`, `--parse-retries`, `--max-token-budget`, `--tool-repeat-limit`, `--timeout`
- `--inspect-prompt`: Dump prompt messages into `./dump`.
- `--inspect-request`: Dump LLM request/response payloads into `./dump`.

## `console` (`console serve`, `console stop`)

Running `morph console` starts the server directly (same flags as `morph console serve`). `morph console stop` stops a local Console process.

- `--console-listen`: Console server listen address (default `127.0.0.1:9080`).
- `--console-base-path`: Console base URL path (default `/`).
- `--console-session-ttl`: Inactivity TTL for Console sign-in sessions (default `168h`).
- `--console-static-dir`: Override embedded SPA static directory.
- `--profile-startup`: Log startup phase timings.
- `--inspect-prompt`, `--inspect-request`

## `config`

Inspect and modify configuration in `<state-dir>/agent.db` (or the `--config` file):

- `morph config where`: Print active config store location.
- `morph config get <path>`: Read a config key or section.
- `morph config set <path> [value]` (`--unset` to delete): Update a key (YAML value parsing).
- `morph config export <file>`: Export full config as ordered YAML.
- `morph config import <file>`: Atomically replace stored config from YAML.
- `morph config edit`: Edit config in `$EDITOR` and re-import.

## `state`

Backup, compact, and transfer SQLite state (`agent.db`, `memory.db`, `usage.db`, `journal/journal.db`):

- `morph state snapshot <dir>` (`--skip usage`): Create a live-consistent backup via SQLite `VACUUM INTO`.
- `morph state compact`: Reclaim space across state databases (`--untriggered-retention`, `--cold-snapshot-days`, `--bus-retention-days`, `--vacuum-min-free-ratio`, `--force-vacuum`).
- `morph state export <dir>` / `morph state import <dir>`: Export/import config, persona, contacts, heartbeat, and jobs as editable files.

## `plugins`

Manage Claude Code and `.morph-plugin` extensions:

- `morph plugins list`
- `morph plugins install <folder|.zip|URL>` (`-y/--yes`, `--replace`)
- `morph plugins update <name>`
- `morph plugins remove <name>` (alias: `uninstall`)
- `morph plugins enable <name>` / `disable <name>`
- `morph plugins config <name> [set k=v...]` (`--unset`)
- `morph plugins validate [folder]` (`--json`)
- `morph plugins jobs [plugin]` (`--json`) / `jobs add <plugin> <job>` (`--chat-id`, `--tz`, `--cron`, `--workspace`, `--disabled`)
- `morph plugins channel <plugin-name|channel-id|folder>` (`--set`, `--group-trigger-mode`, `--task-timeout`, `--max-concurrency`, `--serve-listen`, `--webhook-listen`, `--record-untriggered`, `--inspect-prompt`, `--inspect-request`)
- `morph plugins login <plugin-name|channel-id>` (`--logout`)
- `morph plugins field <name>` / `notify [text]` (helpers for hook scripts)

## `skills`

- `morph skills list` (`--skills-dir`, repeatable)
- `morph skills install [remote-skill-md-url]` (`--clean`, `--dest`, `--dry-run`, `--max-bytes`, `--skip-existing`, `--timeout`, `-y/--yes`)

## `auth`

Manage subscription OAuth sign-ins:

- `morph auth codex login` (`--set-default`), `status`, `logout`
- `morph auth xai login` (`--set-default`), `status`, `logout`

## `relay serve`

Run the Remote Control tunnel relay server:

- `--listen`: Relay listen address (default `127.0.0.1:9090`).
- `--token`: Shared relay authentication token (prefer `MISTER_MORPH_RELAY_TOKEN`).

## Channel Commands

All channel commands support `--inspect-prompt` and `--inspect-request`:

- **`telegram`**: `--telegram-bot-token`, `--telegram-allowed-chat-id` (repeatable), `--telegram-group-trigger-mode`, `--telegram-addressing-confidence-threshold`, `--telegram-addressing-interject-threshold`, `--telegram-poll-timeout`, `--telegram-task-timeout`, `--telegram-max-concurrency`.
- **`slack`**: `--slack-bot-token`, `--slack-app-token`, `--slack-allowed-team-id` (repeatable), `--slack-allowed-channel-id` (repeatable), `--slack-group-trigger-mode`, `--slack-addressing-confidence-threshold`, `--slack-addressing-interject-threshold`, `--slack-task-timeout`, `--slack-max-concurrency`.
- **`line`**: `--line-channel-access-token`, `--line-channel-secret`, `--line-base-url`, `--line-webhook-listen`, `--line-webhook-path`, `--line-allowed-group-id` (repeatable), `--line-group-trigger-mode`, `--line-addressing-confidence-threshold`, `--line-addressing-interject-threshold`, `--line-task-timeout`, `--line-max-concurrency`.
- **`lark`**: `--lark-app-id`, `--lark-app-secret`, `--lark-base-url`, `--lark-allowed-chat-id` (repeatable), `--lark-group-trigger-mode`, `--lark-addressing-confidence-threshold`, `--lark-addressing-interject-threshold`, `--lark-task-timeout`, `--lark-max-concurrency`.
- **`mixin`**: `--mixin-keystore-file`, `--mixin-allowed-conversation-id` (repeatable), `--mixin-task-timeout`, `--mixin-max-concurrency`.
- **`wechat`**: runs the built-in `channel-wechat` plugin; `--wechat-bot-token`, `--wechat-task-timeout`, `--wechat-max-concurrency`; subcommands `wechat login` and `wechat logout` (the plugin's QR sign-in and sign-out).
- **`whatsapp`**: runs the built-in `channel-whatsapp` plugin; `--whatsapp-api-token`, `--whatsapp-task-timeout`, `--whatsapp-max-concurrency`.
- **`bluesky`** (runs the built-in `channel-bluesky` plugin, like `plugins channel bluesky`): `--bluesky-identifier`, `--bluesky-app-password`, `--bluesky-task-timeout`, `--bluesky-max-concurrency`.
- **`plugins channel <name|id|folder>`**: runs built-in (`bluesky`, `discord`, `telegram`, `wechat`, `whatsapp`, `x`) and installed JavaScript channel plugins (`--set key=value`, `--task-timeout`, `--max-concurrency`, `--serve-listen`, `--webhook-listen`).

## Utility Commands

- `morph install [dir]` (`-y/--yes`): Initialize state and run first-time setup wizard.
- `morph benchmark [profile-name]` (`--json`, `--timeout`): Benchmark configured LLM profiles.
- `morph doctor`: Check channel credentials and local runtime health.
- `morph tools`: Print registered core and extra tools.
- `morph credits`: Print contributors, co-contributors, and open-source licenses.
- `morph version`: Print build version.
