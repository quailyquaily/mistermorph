---
title: Plugins
description: Install plugins that add skills, hooks, MCP servers, memory backends, roles, scheduled jobs, settings, Console pages, and JavaScript channels.
---

# Plugins

A plugin is a folder that extends an agent with skills, lifecycle hooks, MCP servers, memory backends, helper roles, scheduled jobs, Console pages, or messaging channels. Mister Morph reads both its native `.morph-plugin/plugin.json` manifest and the Claude Code plugin format (`.claude-plugin/plugin.json`), so a plugin published for Claude Code can be installed as it is.

A standalone skill only adds instructions. A plugin can also act on its own, and can bring more:

| Part | What it adds |
| --- | --- |
| Skills | Listed with the agent's other skills as `<plugin>:<skill>` |
| Hooks | Shell commands or calls to the plugin's own MCP tools at session start, user messages, around tool calls, before finishing, and after a turn ends |
| MCP servers | `stdio` and `http` MCP servers whose tools join the loop as `mcp_<server>__<tool>` |
| Memory | An embedded JavaScript (`moejs`) module that replaces the built-in memory store for selected audiences |
| Roles | The plugin's agent files, as one role set (`plugin:<name>`) for the agent's helpers |
| Jobs | Scheduled jobs the plugin offers; the owner adds the ones they want |
| Settings | Fields the owner fills in under **Settings › Plugins** or `morph plugins config` |
| A page | One sandboxed HTML Canvas page shown in the Console beside a chat |
| Channel | An embedded JavaScript (`moejs`) messaging channel adapter run via `morph plugins channel` or Console |

::: warning
A plugin's command hooks, Canvas action `command` scripts, and `stdio` MCP servers run with your OS user's permissions, outside the guard and outside the `bash` tool's deny lists, and `PreToolUse` hooks can rewrite tool arguments before execution. Install only plugins you trust, as you would any program.
:::

## Install

```bash
morph plugins install https://github.com/owner/repo      # a git URL
morph plugins install https://example.com/my-plugin.zip  # a .zip archive
morph plugins install https://example.com/my-plugin/     # an HTTP(S) manifest directory URL
morph plugins install ./my-plugin                        # a local folder (linked, not copied)
morph plugins list
morph plugins update <name>
morph plugins disable <name>
morph plugins enable <name>
morph plugins config <name> [set <key>=<value>...]
morph plugins jobs [<name>]
morph plugins validate [<folder>]
morph plugins remove <name>
```

`install` fetches the plugin into staging and shows what it brings before anything is installed: its skills, every shell command or `mcp_tool` call its hooks run, every MCP server's command or URL, what it sets in the environment, its Canvas page and declared media origins, any JavaScript memory or channel module, and the jobs it offers. It installs only when you answer `y` (`--yes` skips the question; `--replace` replaces an existing plugin of the same name while keeping its data directory).

Hook scripts can inspect JSON event fields on stdin with `"$MISTERMORPH_BIN" plugins field <name>` and post asynchronous notices back to a Console conversation with `"$MISTERMORPH_BIN" plugins notify`.

### Official Plugins in This Repository

A plugin kept in a subfolder of a repository is installed using the GitHub tree URL for that folder:

```bash
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/showcase
```

Ready-to-install plugins under [`plugins/`](https://github.com/quailyquaily/mistermorph/tree/master/plugins):

| Plugin | What it brings |
| --- | --- |
| `showcase` | Developer playground and reference template demonstrating every native plugin capability in one folder: `$showcase:tour` skill, all 7 lifecycle hooks (including `TurnEnd`, `mcp_tool`, opt-in `PreToolUse` `updatedInput`, and `Stop` continuation), on-demand `stdio` MCP server (`$mcp_showcase`), all 7 `config` field types + keyring secret redaction, `plugin:showcase` helper roles (`inspector`, `scribe`), offered cron jobs (`daily-pulse`, `channel-digest`), an interactive Console Canvas (`voice`, `workspace`, `canvas.media`, sync/confirm/task actions, session watching, `morph plugins notify`), an embedded `moejs` memory module, and an embedded `moejs` loopback channel (`showcase`). |
| `achievements` | Tracks conversation milestones and unlocks 64 paper badges, with an optional `announce` setting and a read-only Console Canvas page. |
| `mem0` | Memory plugin backed by [Mem0](https://mem0.ai)'s hosted API, isolating each audience as a Mem0 user ID. |
| `graphiti` | Memory plugin backed by a self-hosted [Graphiti](https://github.com/getzep/graphiti) MCP server over HTTP, isolating each audience as a Graphiti group. |
| `zep` | Memory plugin backed by [Zep](https://www.getzep.com)'s hosted user-graph API. |
| `nowledge-mem` | Owner-only (`"audiences": ["owner"]`) memory plugin backed by a local [Nowledge Mem](https://mem.nowledge.co) HTTP API; contacts and groups keep the built-in memory store. |
| `lead` | One brain, many hands: a conversation becomes a Lead that coordinates and cannot change files (a `PreToolUse` gate refuses its file-writing tools and every shell command that is not read-only), and hands the work to worker conversations in worktrees of their own, engineers and reviewers on different backends. A zero-token background service batches the workers' stops into one report per 8 seconds, lists what only the owner can answer (Needs you), stops the workers over a USD budget, and sends failed pull request checks back to their worker three times at most; the Console page scans the project into areas by 30 days of Git churn and runs the debrief by test exit codes. |

### In the Console

**Settings › Plugins** lists the plugins of the selected agent with a switch each, and `+` opens **Add Plugin**:

- **Plugin URL**: a git repository, a GitHub folder link, a `.zip` URL, or a plugin manifest URL.
- **Upload ZIP file**: a `.zip` archive from your device (up to 32 MiB).
- **Load from folder**: a folder on the agent's machine.
- **Drag and drop**: drop a `.zip` file or a plugin's folder on the Plugins section. A ZIP file works in the browser and in the desktop app; a folder works only in the desktop app with its own local agent.

Each way opens the same preview card. Nothing is installed before **Install** is pressed.

In a Console chat, the agent can also install a plugin from an `https://` URL via `$plugin_install_preview` and `$plugin_install`: it stages and pins the preview first, and installation always requires your explicit approval card.

## The Manifest & Contracts

A plugin made for Mister Morph has `.morph-plugin/plugin.json`. When it is there, `.claude-plugin/plugin.json` is not read.

```json
{
  "$schema": "https://raw.githubusercontent.com/quailyquaily/mistermorph/master/assets/schema/morph-plugin.schema.json",
  "name": "showcase",
  "id": "com.mistermorph.showcase",
  "title": "Plugin Showcase",
  "version": "1.1.0",
  "logo": "logo.png",
  "capabilities": ["voice", "workspace"],
  "hooks": "./hooks/hooks.json",
  "mcp_servers": {
    "showcase": {
      "type": "stdio",
      "command": "bash",
      "args": ["${MORPH_PLUGIN_ROOT}/mcp/server.sh"],
      "env": { "SHOWCASE_MCP_TAG": "${config:badge_label}" },
      "on_demand": true
    }
  },
  "memory": {
    "entry": "memory/memory.js",
    "audiences": ["owner", "contact", "conversation"]
  },
  "env": { "SHOWCASE_DATA_DIR": "${MORPH_PLUGIN_DATA}" },
  "config": [
    { "key": "badge_label", "type": "string", "label": "Context Tag", "default": "SHOWCASE" },
    { "key": "api_secret", "type": "secret", "label": "Demo Secret Key" }
  ],
  "canvas": { "entry": "canvas/index.html", "actions": [] },
  "jobs": []
}
```

- `${MORPH_PLUGIN_ROOT}` is the plugin's folder and `${MORPH_PLUGIN_DATA}` its persistent data folder (`file_state_dir/plugins/.data/<name>`), preserved across updates and replacements.
- `id` is an optional lowercase reverse-domain identifier (`com.mistermorph.showcase`); an already-installed `id` cannot be installed a second time under a different `name`.
- `logo` is an optional relative POSIX path inside the plugin folder to a static square PNG, WebP, or JPEG image (256×256 to 2048×2048 pixels, at most 2 MiB; no SVG or animated images), served via `GET /plugins/logo` and shown in Console plugin lists, detail views, install previews, and Canvas headers.
- `files` is an optional explicit list of relative POSIX file paths in the plugin root (required for HTTP(S) manifest-directory installs without Git or `.zip`).
- `capabilities` lists host bridges requested from the Console: `"voice"` for the Canvas voice bridge, `"workspace"` to pass the adjacent chat's workspace metadata to the Canvas page and action commands.

All plugin schemas and module interfaces live under [`assets/schema/`](https://github.com/quailyquaily/mistermorph/tree/master/assets/schema) with starter `*.example.*` templates beside them:

- `morph-plugin.schema.json` (`morph-plugin.example.json`): full `.morph-plugin/plugin.json` JSON Schema.
- `morph-plugin-hook-input.schema.json` & `morph-plugin-hook-output.schema.json`: JSON Schemas for hook stdin payloads and stdout responses.
- `morph-plugin-hooks.d.ts`, `morph-plugin-tools.d.ts`, `morph-plugin-service.d.ts`, `morph-plugin-memory.d.ts`, `morph-plugin-channel.d.ts`, and `morph-plugin-host.d.ts`: TypeScript declarations (with `*.example.js` starter modules) for `moejs` hooks/Canvas actions, custom tools, background services, memory modules, channel modules, and their `host` runtime API.

Check a folder locally without installing it:

```bash
morph plugins validate ./plugins/showcase
```

`validate` prints everything the plugin brings and reports errors that runtime loading would skip quietly: invalid manifests, schemas, or logos, missing `files` entries or hook scripts, unreadable `canvas` / `config` / `jobs` blocks, or skipped agent files.

## Hooks

Hooks use Claude Code's `hooks.json` format (in `hooks/hooks.json`, or a path or inline object under manifest `hooks`). Each handler is either a shell command (`"type": "command"`, default) or an MCP tool call on one of the plugin's own MCP servers (`"type": "mcp_tool"`).

| Event | When |
| --- | --- |
| `SessionStart` | First run of a conversation (`source`: `"startup"`, `"cron"`, or `"poke"`); output appends to the system prompt |
| `UserPromptSubmit` | Each human chat message, including mid-run steer messages (`steer: true`); output prepends a note |
| `PreToolUse` | Before each tool call; can block the call or replace arguments via `hookSpecificOutput.updatedInput` |
| `PostToolUse`, `PostToolUseFailure` | After each tool call completes or fails; output appends context to the tool result |
| `Stop` | When a run is about to finish with a reply; blocking continues the run up to 3 times |
| `TurnEnd` | Once in the background after an interactive `chat` turn's final reply is sent (`prompt`, `steers`, `last_assistant_message`) |

- **Audience isolation**: Interactive `chat` hook payloads include `audience` (`kind`: `"owner"`, `"contact"`, or `"conversation"`, plus `id`, `speaker`, and `speaker_is_owner` when applicable), resolved by the runtime so plugins never leak owner or private contact data into group conversations.
- **MCP tool hooks (`"type": "mcp_tool"`)**: Call a tool of one of the plugin's own MCP servers (`server`, `tool`, `input`) without spawning a shell script. String values in `input` interpolate hook payload fields such as `${prompt}`, `${tool_input.path}`, and `${audience.kind}`.
- **Sub-agent coverage**: `PreToolUse`, `PostToolUse`, and `PostToolUseFailure` also wrap tool calls made by `spawn` sub-agents (adding `agent_id` and `agent_type`), so hook policies cannot be bypassed by delegating to a sub-agent.
- A hook with `"async": true` is started in the background without waiting.
- Scheduled jobs (`cron`) and `/poke` runs fire every event except `UserPromptSubmit` and `TurnEnd`; `heartbeat` runs execute no hooks.

## MCP Servers

A plugin can ship MCP servers in `.mcp.json` or under `mcp_servers` (`mcpServers` in Claude Code manifests). Both `stdio` (`command`, `args`, `env`) and `http` (`url`, `headers`) transports are supported:

```json
"mcp_servers": {
  "showcase": {
    "type": "stdio",
    "command": "bash",
    "args": ["${MORPH_PLUGIN_ROOT}/mcp/server.sh"],
    "env": { "SHOWCASE_MCP_TAG": "${config:badge_label}" },
    "description": "Demo MCP server exposing echo_fact and record_audit.",
    "on_demand": true,
    "allowed_tools": ["echo_fact", "record_audit"]
  }
}
```

- Tools register as `mcp_<server>__<tool>` (hidden behind `tool_search` by default when `tools.tool_search.enabled` is on; `on_demand: true` servers connect when a task names `$mcp_<server>` or discovers them via `tool_search`). See [MCP](/guide/mcp).
- `command`, `args`, `env`, `url`, and `headers` expand `${MORPH_PLUGIN_ROOT}`, `${MORPH_PLUGIN_DATA}`, and `${config:<key>}`. Secrets injected via `${config:<key>}` reach only the MCP server—not the model's shell tools. A server referencing an unset `required` config field is not started until configured.
- Connected sessions are shared across runs while the plugin stays enabled and automatically reconnect on the next call if a `stdio` child process or remote `http` session drops.

## Memory Plugins

Declaring `"memory"` replaces the built-in SQLite memory store (`memory.db`) with an ES module running inside the embedded `moejs` (QuickJS) runtime—no external Node.js required:

```json
"memory": {
  "entry": "memory/memory.js",
  "audiences": ["owner", "contact", "conversation"]
}
```

The module receives `host` (`host.config`, `host.fetch`, `host.storage`, `host.crypto`, `host.sleep`) and exports:

- `search(host, { scope, query, limit })` *(required)*: recalls `[{ id, text }]` before a run and powers `memory_search`.
- `add(host, { scope, text })` *(optional)*: powers `memory_save`.
- `ingest(host, { scope, session, messages })` *(optional)*: receives finished turns in the background so external memory services can extract facts automatically.
- `forget(host, { scope, id })` *(optional)*: powers `memory_forget`.

Key guarantees:

- **Runtime-enforced scope**: `scope` (`"owner"`, `"contact-<id>"`, or `"group-<key>"`) is set by the runtime from the conversation's audience—never chosen by the model. Plugins backed by a single-user store declare `"audiences": ["owner"]` so contacts and groups continue using built-in memories.
- **Drop-in tool replacement**: The model keeps using `memory_search`, `memory_save`, and `memory_forget` (and `journal_search` / `journal_read` remain on local `journal.db`).
- **Standard settings**: If the plugin declares boolean `recall` or `capture` settings or numeric `top_k` (default `5`), the runtime honors them automatically.

See `plugins/showcase`, `plugins/mem0`, `plugins/graphiti`, `plugins/zep`, and `plugins/nowledge-mem` for working implementations.

## Roles

A plugin's agent files (`agents/<name>.md`, Markdown with YAML frontmatter) become helper roles. All of a plugin's agents together form one read-only role set with the ID `plugin:<plugin name>`. Pick it on the Console's **Persona** page, or in `config.yaml`:

```yaml
tools:
  agent_role_set: "plugin:showcase"
```

A role's `tools` field restricts which tools a helper with that role may call (translating Claude Code tool names automatically), and `model_profile` selects its model profile or external `coder:<backend>`. See [Subagents](/guide/subagents).

## Jobs

A manifest can offer up to 20 scheduled job templates under `jobs`. Installing a plugin never schedules jobs automatically—the owner opts into the ones they want:

```bash
morph plugins jobs                            # list every offer and whether it was added
morph plugins jobs add showcase daily-pulse   # add an offered job
```

An added job belongs to the owner's job store (`plugin-<plugin>-<name>`): it can be edited, disabled, or deleted like any other job, and updating or removing the plugin leaves it untouched.

## Settings

The `config` list declares up to 32 user-editable fields shown under **Settings › Plugins** and `morph plugins config`. Supported types: `string`, `text`, `path`, `number`, `boolean`, `select`, and `secret`.

```bash
morph plugins config showcase
morph plugins config showcase set badge_label=DEMO
```

- Every hook and Canvas action `command` of the plugin receives each field as `MORPH_PLUGIN_CONFIG_<UPPER_KEY>`, and JS `channel` / `memory` modules read `host.config.<key>`.
- A field that also declares `"env": "VAR_NAME"` exports that variable in the conversation's shell tools (`bash`) as well.
- `secret` values are stored in the OS keyring when available (`internal/secref`) and are redacted from tool/module error messages and API responses.

## A Page in the Console

`canvas` claims one single-file HTML document (up to 1 MB) as the plugin's UI page, shown beside a chat (or expanded over the conversation column when `"start_expanded": true`) or previewed from **Settings › Plugins**.

- **Strict sandbox**: The page runs in an isolated web view with no session token and a strict `Content-Security-Policy`—scripts, styles, images (`data:` / `blob:`), and fonts (`data:`) stay inline, and the page cannot `fetch`, open WebSockets, or navigate away. The Console container already clears mobile safe-area insets and strips `viewport-fit=cover` so status-bar and home-indicator padding are never doubled.
- **Live state (`state.json`)**: The Console sends `<MORPH_PLUGIN_DATA>/state.json` (falling back to a seed `state.json` beside `entry`) on open and pushes updates whenever hooks, action commands, or tasks write the file.
- **Actions**: Buttons trigger declared `actions` (with user confirmation by default unless `confirm: false`, plus JSON Schema validation). An action with a `command` executes immediately and returns the new state; one without starts a chat task guided by `canvas.instructions`.
- **Workspace & session tracking**: With `"workspace"` in root `capabilities`, the page receives `{ workspace }` (directory and local Git `host`/`repo`/`branch`) on `init` and `context_changed` as you switch topics. Pages can also `watch` `MISTERMORPH_SESSION_ID` keys for live `"running"` / `"waiting"` badges and jump to a conversation with `open_session`.

### Audio and video from elsewhere

The page may play `<audio>` and `<video>` from up to 8 origins declared in `canvas.media`: a static origin, or `{"config": "<key>"}` for an origin read from a `string` setting.

```json
"canvas": {
  "entry": "canvas/index.html",
  "media": ["https://media.example.com", { "config": "media_origin" }]
}
```

`https://` is permitted to any host; plain `http://` is permitted only to `localhost` / loopback on the viewing device. The install preview lists all media sources.

### Voice

With `"voice"` in `capabilities` and a chat beside it, the page can drive push-to-talk turns through the Console (`voice_start`, `voice_stop`, `voice_cancel`, `voice_speak`, `voice_shush`) without receiving raw audio or API tokens.

- `voice_start` with `"meter": true` runs listen-only: the page receives live loudness `level` and fundamental `pitch`, nothing is transcribed, and no task starts.
- Where supported (`init.voice.can_pitch`—browser and desktop app), recording `voice` events report `pitch` in Hz (60–800 Hz), or `0` during silence and unvoiced sound.

## JavaScript Channel Plugins

A `.morph-plugin/plugin.json` manifest can declare `"channel"` pointing to an embedded QuickJS (`moejs`) channel script (with its own icon, config fields, streaming/approval capabilities, and optional `"posts"` capability for owner `channel_post` timelines). Discord (`channel-discord`, ID `discord`) and X (`channel-x`, ID `x`) ship built-in; `plugins/showcase` also includes an offline loopback channel (`showcase`). Run any channel plugin standalone or inside Console:

```bash
morph plugins channel discord
morph plugins channel x
morph plugins channel showcase
morph plugins channel ./my-channel-plugin
```

In Console (**Settings › Channels**), built-in and installed channel plugins appear alongside Go channels and can be supervised via `console.managed_runtimes: ["plugin:<channel_id>"]`.

## Config

```yaml
plugins:
  enabled: true   # false turns all plugins off
```

## Reference

This page is an overview. The complete wire-level specification—covering every size limit, message payload, hook stdin/stdout schema, `host` method, and security rule—is [`docs/plugins.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/plugins.md).
