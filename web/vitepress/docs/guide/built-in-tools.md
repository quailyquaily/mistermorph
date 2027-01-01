---
title: Built-in Tools
description: Static tools, engine-scoped tools, runtime-injected tools, and channel-specific tools.
---

# Built-in Tools

Mister Morph registers tools in four layers according to the runtime environment:

1. **Static tools**: constructed from configuration, filesystem roots, and contacts/state DB.
2. **Engine tools**: registered when an `agent.Engine` is assembled for a run (`spawn`, `coder`, `codemode`, `tool_search`, `list_model_profiles`).
3. **Runtime tools**: injected when an active LLM client/model or audience/Console scope is present (`job_manage`, `plan_create`, `image_*`, memory/journal tools, Console owner & Solo tools).
4. **Channel tools**: injected inside concrete messaging or Console runtimes (`send_file`, `send_photo`, `send_voice`, `message_react`, `ask_user`, `channel_post`).

With `tools.tool_search.enabled: true` (the default), tool visibility follows three tiers:

- **Always visible (Core + orchestration & lightweight interaction)**: `read_file`, `write_file`, `edit_file`, `bash` / `powershell`, `url_fetch`, `web_search`, `contacts_list`, `job_list`, `memory_save`, `tool_search`, `codemode`, `spawn`, `coder`, `list_model_profiles`, plus context-specific direct tools (`ask_user`, `message_react`, `workspace_list`, `topic_search`, and `work_thread` in Console owner chats, and `channel_post` on post-capable channels).
- **Progressive disclosure (`tool_search`)**: MCP tools, `job_manage`, `plan_create`, `agent_send`, `contacts_send` (in ordinary chats), `send_file` / `send_photo` / `send_voice`, `memory_search` / `memory_forget` / `journal_search` / `journal_read`, `config_get` / `config_set`, `workspace_use` / `topic_read` in Console owner chats, and Console install tools (`skill_install*`, `plugin_install*`). Naming `$tool_name` in task text exposes an enabled or disabled built-in tool immediately for that turn.
- **Intent-triggered**: `image_generate` and `image_edit` attach dynamically when a turn carries image intent (or `$image_generate` / `$image_edit`) or retains active image session state.

## Tool Groups at a Glance

| Group | Tools |
|---|---|
| Static tools | `read_file`, `write_file`, `edit_file`, `bash`, `powershell`, `url_fetch`, `web_search`, `contacts_list`, `contacts_send`, `agent_send`, `job_list`, `config_get`, `config_set` |
| Engine tools | `spawn`, `coder`, `codemode`, `tool_search`, `list_model_profiles` |
| Runtime & audience tools | `job_manage`, `plan_create`, `image_generate`, `image_edit`, `memory_save`, `memory_search`, `memory_forget`, `journal_search`, `journal_read` |
| Console owner & Solo tools | `workspace_list`, `workspace_use`, `topic_search`, `topic_read`, `work_thread`, `skill_install_preview`, `skill_install`, `plugin_install_preview`, `plugin_install` |
| Channel & interactive tools | `send_file`, `send_photo`, `send_voice`, `message_react`, `ask_user`, `channel_post` |

## Static Tools

For how `workspace_dir`, `file_cache_dir`, and `file_state_dir` fit together, see [Filesystem Roots](/guide/filesystem-roots).

Shell defaults are platform-specific:
- Linux/macOS: `bash` enabled by default, `powershell` disabled by default.
- Windows: `powershell` enabled by default, `bash` disabled by default.
- Override either explicitly via `tools.<name>.enabled`.

### `read_file`

Reads local text files (workspace source files, `SKILL.md`, cached downloads, logs).
- Subject to `deny_paths` (`agent.db`, `jobs.db`, `config.yaml.imported`, and their SQLite sidecars are always blocked); supports `workspace_dir/...`, `file_cache_dir/...`, and `file_state_dir/...` aliases.

### `write_file`

Writes local files in overwrite or append mode.
- Writes are allowed under `workspace_dir`, `file_cache_dir`, or `file_state_dir`. Relative paths resolve under `workspace_dir` when a workspace is attached (otherwise `file_cache_dir`); size is capped by `tools.write_file.max_bytes`.

### `edit_file`

Changes an existing file by exact string replacement and returns a line-numbered diff.
- Takes `file_path` and `edits`, a list of `{"old": "...", "new": "...", "replace_all": false}`. `old` must match the file's text exactly and exactly once, unless `replace_all` is true. Edits apply in order, and the file is written only if all of them succeed.
- LF and CRLF match interchangeably. New lines follow the file’s first line ending. Other whitespace must match exactly. On a failed match the error may suggest a similar line, but the tool never applies that suggestion automatically.
- The tool rejects edits that leave the file unchanged, including batches that cancel themselves out. It writes a temporary file in the same directory and renames it over the target, preserving permission bits.
- Never creates a file. Paths resolve as for `write_file`; the files `read_file` denies are refused; file and result size are capped by `tools.edit_file.max_bytes`.

### `bash` & `powershell`

Execute local shell commands (`bash` on Linux/macOS, `powershell` on Windows).
- Restricted by `deny_paths` and internal deny-token rules; child processes receive only a minimal environment allowlist plus `tools.bash.injected_env_vars` (`tools.powershell.injected_env_vars` on Windows).
- **Isolated execution (`bash`)**: `run_in_subtask: true` runs a single noisy shell command inside an isolated subtask envelope (`subtask.bash.result.v1`).
- **Background processes (`bash`)**: processes left running are cleaned up when the task finishes unless `keep_running: true` is passed.
- **Administrator elevation (`elevated: true`)**: when `tools.bash.elevation.enabled` / `tools.powershell.elevation.enabled` is on, prompts the user for per-command approval (in Console/chat or via native OS `pinentry` / `osascript` / UAC dialog) before running under `sudo -k -A` or Windows RunAs.

### `url_fetch`

Makes HTTP(S) requests (`GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`), returns truncated text, or saves binary downloads via `download_path`. Supports `auth_profile` for server-side credential injection without exposing secrets to the model.
- Plain unauthenticated `GET` requests for allowlisted public social posts, shared chats, articles, and video URLs try Defuddle, then Jina Reader, then direct fetch.

### `web_search`

Returns titles, URLs and snippets. The `engine` field identifies the service that supplied the results.

Morph rotates the first request among Exa, Parallel, Firecrawl and Keenable. No API key is required. On errors or empty results, Morph sends the same query to the next service, trying Yahoo! JAPAN last. It stops at the first usable response. All attempts share one timeout.

### `contacts_list`, `contacts_send`, and `agent_send`

- `contacts_list`: reads known contacts from `<file_state_dir>/agent.db`.
- `contacts_send`: sends an outbound message (or file attachment) to a contact across Telegram, Slack, LINE, Lark, Mixin, Discord, WeChat, WeCom, WhatsApp, Bluesky, X, or JS channel plugins. Visible in awareness runs; deferred behind `tool_search` in ordinary chat runs.
- `agent_send`: registered when at least one active contact has `kind: agent` (including automatic `mm:<instance_id>` Agent Link peers connected to the same Console); deferred behind `tool_search` when `tools.tool_search.enabled` is on. Sends messages or files up to 64 MiB and waits up to `contacts.agent_link.reply_timeout` for the peer agent's reply.

### `job_list`

Read-only static tool (formerly `todo_list`; legacy alias `todo_list` remains accepted) that lists every scheduled job in `<file_state_dir>/agent.db` (`id`, `title`, `content`, schedule, `enabled`, and `bash_env_names` without exposing secret values). Always visible in the core static set, even when `job_manage` is disabled.

### `config_get` and `config_set`

Deferred tools (found via `tool_search`) that inspect or update the agent's own configuration:
- `config_get`: returns config sections, values (with all secrets masked as `"********"`), defaults, and apply modes.
- `config_set`: available **only** to the owner in a private conversation; every call forces an explicit user approval card showing old and new values, and security-critical keys (`guard`, `secrets`, `auth_profiles`, `mcp`, `owners`, `deny_paths`, `workspace_dir`, etc.) remain user-only.

## Engine Tools

### `spawn`

Delegates a multi-step subtask to an isolated child agent with an explicit `tools` whitelist, optional `model_profile`, and (when `tools.agent_role_set` is active) a required `role`. Multiple `spawn` / `coder` calls in one turn fan out concurrently up to `tools.agent_max_concurrency` (default `4`). See [Subagents](/guide/subagents).

### `coder`

Delegates coding work to a local external coding CLI over persistent stdio/ACP sessions:
- Supported backends: **`codex`** (`codex app-server`), **`claude`** (`claude -p` stream-json), **`agy`** (`agy` stream-json), **`grok`** (`grok agent stdio`), **`copilot`** (`copilot --acp --disable-builtin-mcps`), and **`muse`** (`muse acp`).
- Disabled by default (`tools.coder.enabled: false`), or enabled per-turn with `$coder`.
- In Console topics, coder sessions persist per `(coder, cwd)` across turns and route permission requests and questions to interactive Console cards (unless `tools.coder.bypass_approvals.<backend>` is `true`). Outside Console, sessions last one run with approvals bypassed.
- Records token/cost usage and remaining subscription quota in `<file_state_dir>/usage.db`. See [Subagents](/guide/subagents).

### `codemode`

Enabled by default (`tools.codemode.enabled: true`). Lets the model write a small sandboxed JavaScript program (`moejs`) that chains and filters multiple tool calls in a single step without dumping intermediate payloads into the conversation context. Shell tools, `plan_create`, `message_react`, `tool_search`, and approval-gated tools are excluded from scripts.

### `tool_search` & `list_model_profiles`

- `tool_search`: searches deferred built-in and MCP tools (including connecting `on_demand` MCP servers when matched) and makes discovered tools visible for the remainder of the conversation.
- `list_model_profiles`: registered alongside `spawn` or `work_thread` whenever multiple text-capable `llm.profiles` are configured, returning profile names and descriptions.

## Runtime & Audience Tools

### `job_manage`

Deferred runtime tool (found via `tool_search`, or exposed directly via `$job_manage`; legacy alias `todo_update` remains accepted) that creates, reads, updates, and deletes scheduled jobs in `<file_state_dir>/agent.db`:
- Actions: `add_once` (`at`), `add_recurring` (`cron`), `get` (`id`), `update` (`id` + partial fields), and `delete` (`id` or semantic `content` match).
- Supports `title`, `content`, `at`, `cron`, `tz`, `enabled`, `chat_id`, `workspace_dir`, `bash_env`, multi-trigger edits (`add_triggers`, `remove_trigger_ids` for `schedule`, `poke`, `message`), and job dependency chains (`uses`, `join: "all" | "any"`).
- Never echoes `bash_env` secret values in results or logs (returns `bash_env_names` only). See [TODO and Heartbeat](/guide/todo-and-heartbeat).

### `plan_create`

Deferred runtime tool (found via `tool_search`, or exposed directly via `$plan_create`) that generates a structured step plan (off by default via `tools.plan_create.enabled: false`; `$plan_create` enables it for one task; capped by `tools.plan_create.max_steps`).

### `image_generate` & `image_edit`

Registered dynamically when image configuration (`llm.routes.image` or an image-capable OpenAI/Gemini/Cloudflare profile) is usable and the task has image intent (or `$image_generate` / `$image_edit`). Reads and writes PNG/JPEG files under `workspace_dir` or `file_cache_dir`.

### Memory & Journal Tools

Registered when `memories.enabled: true` (default)—or when an enabled [memory plugin](/guide/plugins#memory-plugins) serves the run's audience—and the run has an audience:
- `memory_save` (always visible): creates or updates an audience-scoped memory in `memory.db` (or via the active memory plugin's `add` function when declared).
- `memory_search`, `memory_forget` (deferred via `tool_search`): search or delete memories within the run's audience boundary in `memory.db` or the active memory plugin.
- `journal_search`, `journal_read` (deferred via `tool_search`): search or read conversation events in `journal/journal.db` within the run's audience boundary.

### Console Owner & Solo Tools

- `workspace_list`, `topic_search` (always visible in Console owner chats) and `workspace_use`, `topic_read` (deferred via `tool_search`): available exclusively in the Console owner's chat runs (Solo, ordinary topics, and work threads) to inspect or temporarily switch workspaces and search or read other Console topics while keeping the initial tool set identical across origin topics and work threads.
- `work_thread` (always visible in Console owner chats; refused at execution time inside a work thread so origin topics and work threads share one cached tool prefix): launches or continues background work threads from **Solo** and **ordinary owner topics** in dedicated topics, optionally bound to a `workspace` (omitted for folderless commands, network checks, or research; required for new direct `coder` threads), `role`, `model_profile`, or direct `coder`. A new thread that names no `model_profile` runs on its role's, else on the calling run's (such as the profile picked in the composer for that turn), else on the default route. New model-backed threads on the same LLM route inherit the origin topic's conversation prefix on a shared prompt cache; threads on another profile, direct coder threads, and continuations receive a trailing origin note instead.
- `skill_install_preview` / `skill_install` and `plugin_install_preview` / `plugin_install`: Console-only preview and approval-gated installation tools.

## Channel & Interactive Tools

- `send_file`: deferred tool (found via `tool_search`) that sends a local file to the current conversation in Console (up to 64 MiB from `workspace_dir` or `file_cache_dir`), Telegram, Slack, Lark, Discord, Mixin, WeChat, and WhatsApp.
- `send_photo` & `send_voice`: deferred tools (found via `tool_search`) that send inline photos or voice/audio messages in Telegram, Lark, Mixin, and WhatsApp; WeChat has `send_photo` only.
- `message_react`: attaches an emoji reaction to the triggering message in Console, Telegram, Slack, Lark, and Discord.
- `ask_user`: presents structured single/multi-choice question cards in Console and interactive chat sessions.
- `channel_post`: publishes a post or thread on channels with proactive posting capability (such as the built-in `x` channel plugin) during owner or scheduled runs.

## Tool Selection in Go Embedding

Whitelist built-in tools via `integration.Config.BuiltinToolNames` (an empty slice enables all configured built-ins):

```go
cfg.BuiltinToolNames = []string{"read_file", "url_fetch", "job_manage"}
```

For full parameter tables of every tool, see [`docs/tools.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/tools.md) and [Config Fields](/guide/config-reference).

[Tool schemas](/developers/schemas#tool-parameters)
