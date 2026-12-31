---
title: Plugins
description: Install plugins that add skills, hooks, custom tools, background services, MCP servers, memory backends, roles, scheduled jobs, Console workbench pages, multi-topic orchestration, and JavaScript channels.
---

# Plugins

A plugin is a folder that extends an agent with skills, lifecycle hooks, custom tools, background services, MCP servers, memory backends, helper roles, scheduled jobs, Console pages, multi-topic orchestration, or messaging channels. Mister Morph reads both its native `.morph-plugin/plugin.json` manifest and the Claude Code plugin format (`.claude-plugin/plugin.json`), so a plugin published for Claude Code can be installed as it is.

A standalone skill only adds instructions. A plugin can also act on its own, and can bring more:

| Part | What it adds |
| --- | --- |
| Skills | Listed with the agent's other skills as `<plugin>:<skill>` |
| Hooks | Shell commands (`command`), calls to the plugin's own MCP tools (`mcp_tool`), or in-process `moejs` JavaScript (`js`) across session, prompt, tool, sub-agent, stop, and turn-end events |
| JS tools | Up to 32 custom tools (`plugin_<plugin>__<tool>`) implemented in an embedded `moejs` ES module without running an external MCP server |
| Background service | A zero-token supervised `moejs` worker (`service.entry`) that watches events, polls APIs, or coordinates topics with automatic restart backoff |
| MCP servers | `stdio` and `http` MCP servers whose tools join the loop as `mcp_<server>__<tool>` |
| Memory | An embedded JavaScript (`moejs`) module that replaces the built-in memory store for selected audiences |
| Roles | The plugin's agent files, as a role set (`plugin:<name>`) selectable globally or referenced directly via qualified `<set>/<role>` |
| Jobs | Scheduled jobs the plugin offers; the owner adds the ones they want |
| Settings | Fields the owner fills in under **Settings › Plugins** or `morph plugins config` |
| A page | One sandboxed HTML Canvas page shown beside a chat (`"topic"`), as a standalone top-level Console workbench (`"nav"`), or `"both"` |
| Orchestration | Opt-in `"orchestration"` capability granting `morph plugins topic` and `host.topics` to create, wake, inspect, read, and stop Console conversations |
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
morph plugins topic create|send|status|read|stop ...
morph plugins validate [<folder>]
morph plugins login <name|channel-id> [--logout]
morph plugins remove <name>
```

`install` fetches the plugin into staging and shows what it brings before anything is installed: its skills, every shell command, `mcp_tool` call, or JS module its hooks run, every MCP server's command or URL, what it sets in the environment, its Canvas page (`surface`, actions, and declared media origins), any JavaScript tools, background service, memory, or channel module, requested host capabilities (including `"orchestration"`), and the jobs it offers. It installs only when you answer `y` (`--yes` skips the question; `--replace` replaces an existing plugin of the same name while keeping its data directory).

Hook scripts can inspect JSON event fields on stdin with `"$MISTERMORPH_BIN" plugins field <name>`, post asynchronous notices back to a Console conversation with `"$MISTERMORPH_BIN" plugins notify`, and—when the plugin declares `"capabilities": ["orchestration"]`—manage worker conversations with `"$MISTERMORPH_BIN" plugins topic`.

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
| `rearview` | Local diagnostic ledger with nothing private in it: one line per turn and sub-agent run, made of words from a fixed list, a mark and a time to the minute (`turn>read>bash!`). In-process JavaScript hooks and a Console Canvas page to filter, freeze and copy it. |
| `board` | A four-column Kanban board (To do, Doing, Review, Done) whose cards run as Console conversations of their own, started and settled by a zero-token background service: auto-run slots with pause hours, a new Git worktree per card, cards shared through `.mistermorph/boards.json`, and GitHub/Gitea issues imported and closed with `gh`/`tea`. |
| `mem0` | Memory plugin backed by [Mem0](https://mem0.ai)'s hosted API, isolating each audience as a Mem0 user ID. |
| `graphiti` | Memory plugin backed by a self-hosted [Graphiti](https://github.com/getzep/graphiti) MCP server over HTTP, isolating each audience as a Graphiti group. |
| `zep` | Memory plugin backed by [Zep](https://www.getzep.com)'s hosted user-graph API. |
| `nowledge-mem` | Owner-only (`"audiences": ["owner"]`) memory plugin backed by a local [Nowledge Mem](https://mem.nowledge.co) HTTP API; contacts and groups keep the built-in memory store. |
| `swarm` | Flat multi-agent collaboration over an append-only blackboard, with no polling: a coordinator adds workers that run as Console conversations of their own, park idle, and are woken by a doorbell when a post `@mentions` them. A zero-token background service rings the doorbells, reminds a worker whose turn ended without a post, and posts a stall when nobody has moved for 3 minutes. Tools, the `$swarm:swarm` skill, and a Console page with the board, the members and a mention graph. |
| `sprint` | An adversarial build harness: a Planner conversation writes a specification and splits a goal into sprints with acceptance criteria, each sprint's criteria are locked in a contract, and a Generator builds while a fresh, blind Evaluator runs real checks and grades every criterion against its threshold, round after round. A zero-token background service starts each conversation (`plugin:sprint/{planner,generator,evaluator}` roles, a different coding CLI or model profile for each), stops at `max_iterations` rounds or a `budget_usd` ceiling, and a Console page shows the phases, the score matrix with evidence, and the cost. |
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
- `logo` is an optional relative POSIX path inside the plugin folder to a static square PNG, WebP, or JPEG image (256×256 to 2048×2048 pixels, at most 2 MiB; no SVG or animated images), served via `GET /plugins/logo` and shown in Console plugin lists, detail views, install previews, and Canvas headers. A Canvas tab crops the logo to a circle, so what matters should lie inside the centred circle whose diameter is the image's side.
- `files` is an optional explicit list of relative POSIX file paths in the plugin root (required for HTTP(S) manifest-directory installs without Git or `.zip`).
- `capabilities` lists host bridges requested from the Console: `"voice"` for the Canvas voice bridge, `"workspace"` to pass the adjacent chat's workspace metadata to the Canvas page and action commands, and `"orchestration"` to allow creating, messaging, inspecting, reading, and stopping Console conversations via `morph plugins topic` and `host.topics`.
- Optional embedded `moejs` runtime modules: `"tools"` (up to 32 custom tools), `"service"` (a supervised zero-token background worker), `"memory"` (audience-scoped memory replacement), and `"channel"` (messaging adapter).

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

Hooks use Claude Code's `hooks.json` format (in `hooks/hooks.json`, or a path or inline object under manifest `hooks`). Each handler is a shell command (`"type": "command"`, default), an MCP tool call on one of the plugin's own MCP servers (`"type": "mcp_tool"`), or an in-process `moejs` JavaScript function (`"type": "js"`, with `entry` and optional `export`).

| Event | When |
| --- | --- |
| `SessionStart` | First run of a conversation (`source`: `"startup"`, `"cron"`, or `"poke"`); output appends to the system prompt and may return `disabledTools` (top-level or under `hookSpecificOutput`) to hide tools from the model's schemas |
| `UserPromptSubmit` | Each human chat message, including mid-run steer messages (`steer: true`); output prepends a note |
| `PreToolUse` | Before each tool call; can block the call or replace arguments via `hookSpecificOutput.updatedInput` |
| `PostToolUse`, `PostToolUseFailure` | After each tool call completes or fails; output appends context to the tool result |
| `SubagentStart`, `SubagentEnd` | When an in-process `spawn` sub-agent starts or finishes (matcher: `agent_type`), carrying `agent_id`, `agent_type`, `task` / `outcome`, redacted `error`, and `usage` |
| `Stop` | When a run is about to finish with a reply; blocking continues the run up to 3 times |
| `TurnEnd` | In the background when a native (`chat`, `cron`, `poke`) or Console Direct Coder turn enters `waiting` (approval or question) or finishes (`done`, `error`, `cancelled`), carrying `outcome`, `run_source`, `engine`, optional `coder`, `waiting_kind`, redacted `ask_summary`/`error`, and `usage` |

- **Audience isolation**: Interactive `chat` hook payloads include `audience` (`kind`: `"owner"`, `"contact"`, or `"conversation"`, plus `id`, `speaker`, and `speaker_is_owner` when applicable), resolved by the runtime so plugins never leak owner or private contact data into group conversations.
- **Session-level tool hiding (`disabledTools`)**: `SessionStart` hooks can return `disabledTools` using native tool names (`write_file`, `bash`, `spawn`) or Claude Code aliases (`Write`, `Edit`, `Bash`, `Task`). Matching tools are unioned across the session and stripped from the model's offered schemas and system prompt while keeping guards and `PreToolUse` active.
- **In-process JavaScript hooks (`"type": "js"`)**: Execute an exported ES module function `fn(host, payload)` inside `moejs` with zero shell overhead, receiving `host.config`, `host.fetch`, `host.storage`, `host.canvas`, `host.crypto`, `host.topics` (when `"orchestration"` is declared), and `host.sleep`.
- **MCP tool hooks (`"type": "mcp_tool"`)**: Call a tool of one of the plugin's own MCP servers (`server`, `tool`, `input`) without spawning a shell script. String values in `input` interpolate hook payload fields such as `${prompt}`, `${tool_input.path}`, and `${audience.kind}`.
- **Sub-agent & Direct Coder coverage**: `PreToolUse`, `PostToolUse`, and `PostToolUseFailure` wrap `spawn` sub-agent tool calls (adding `agent_id` and `agent_type`), `SubagentStart`/`SubagentEnd` mark each sub-agent's lifecycle, and `TurnEnd` covers both native `agent.Engine` runs (including `cron` and `poke`) and Console Direct Coder topics (`codex`, `claude`, `agy`, `grok`, `copilot`, `muse`). Memory plugin `ingest` remains strictly gated on finished interactive `chat` turns with a non-empty reply.
- A hook with `"async": true` is started in the background without waiting. `heartbeat` runs execute no hooks.

## JavaScript Tools & Background Services

Besides `memory` and `channel` adapters, a native manifest can declare in-process `moejs` custom tools and a supervised background service—no external Node.js process or `stdio` MCP server required:

```json
{
  "tools": {
    "entry": "tools.js",
    "description": "Local note lookup and tagging tools.",
    "on_demand": true
  },
  "service": {
    "entry": "service.js"
  }
}
```

- **Custom tools (`tools`)**: Export `tools` (up to **32** `{ name, description, schema? }` entries) and `async function execute(host, req)`. Tools register as `plugin_<plugin>__<tool>`, validate arguments against `schema`, pass through `PreToolUse`/`PostToolUse` hooks, redact plugin `secret` values, and stay hidden behind `tool_search` when `"on_demand": true` or `"tool_search": { "enabled": true }` (reachable via `$plugin_<plugin>` or `$plugin_<plugin>__<tool>`).
- **Background service (`service`)**: Export `async function run(host, signal)` for zero-token watchers, schedulers, or topic coordinators. The runtime reconciles services automatically on start, config changes, and enable/disable, restarts them with custom `{ retryAfterMs }` or exponential backoff (1 s → 60 s, resetting after 5 minutes of uptime), and flips `signal.aborted` while waking `host.sleep`/`host.fetch` on graceful teardown.
- **Shared `host` bridge**: Embedded modules receive `host.config`, `host.fetch`, `host.storage`, `host.canvas` (`readState()` / `writeState(value)` atomic bridge to `<MORPH_PLUGIN_DATA>/state.json` up to **1 MB**), `host.crypto`, `host.sleep`, and `host.topics` (when `"orchestration"` is declared); `service` and `channel` modules also get `host.openWebSocket`.
- **`host.crypto`**: Synchronous `sha256Hex`, `md5Hex`, `hmacSha256Hex`, and `hmacSha256Base64` (padded standard base64, as in `X-Line-Signature`); `gzipBase64`, `gunzipBase64`, and `gunzipText` (output capped at **8 MB**); `aesEncryptBase64` / `aesDecryptBase64` for `aes-128`/`aes-256` in `ecb`, `cbc`, and `gcm` over buffers up to **8 MB**; `ed25519SignBase64`, `ed25519PrivateToX25519Base64`, `ed25519PublicToX25519Base64`, and `x25519SharedKeyBase64`; plus the existing `sha256Base64URL` and `randomHex`. Byte inputs are a string (UTF-8) or `{ base64 }`. Channel modules also get `aesEncryptCacheFile` / `aesDecryptCacheFile`, which stream a `file_cache_dir` file into a new `0600` file in `<file_cache_dir>/<channel_id>/` and resolve to `{ path, fileName, size, md5Hex, sha256Hex }`, so large media never enters the JavaScript heap. Without `ivBase64`, CBC and GCM buffers carry a random IV before the ciphertext; GCM cache files use a chunked format read only by `aesDecryptCacheFile`. Invalid keys, padding, tags, or paths outside `file_cache_dir` throw and leave no partial output.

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

A role's `tools` field restricts which tools a helper or explicitly assigned topic with that role may call (translating Claude Code tool names automatically; roles that restrict `tools` cannot be assigned to a direct coding CLI), and `model_profile` selects its model profile or external `coder:<backend>`.

- **Qualified cross-role-set references (`plugin:<plugin>/<role>`)**: Topic creation (`morph plugins topic create --role`, `host.topics.create`, `POST /topics`, `POST /tasks`, and `work_thread`) accepts a qualified `<set_id>/<role_id>` reference regardless of what `avatars.role_set` or `tools.agent_role_set` is globally set to. Unknown or disabled-plugin references fail with `400` and never fall back to the global set. See [Subagents](/guide/subagents).

## Multi-Topic Orchestration

A plugin that coordinates multiple worker conversations (Kanban boards, Swarm blackboards, Sprint harnesses, or Lead coordinators) declares `"capabilities": ["orchestration"]` at the root of `.morph-plugin/plugin.json`. Any call from a plugin that is missing, disabled, or lacks `"orchestration"` fails closed with HTTP `403` (`capability_not_declared`).

Both the CLI (`morph plugins topic`, defaulting `--plugin` from `$MORPH_PLUGIN_NAME` exported to hooks and Canvas action commands) and embedded `moejs` modules (`host.topics`) expose the same five local Console runtime operations:

```bash
# Create a worker topic in a fresh isolated Git worktree with a qualified plugin role
morph plugins topic create \
  --title "Audit PR #42" \
  --workspace /path/to/repo \
  --worktree new \
  --role plugin:showcase/inspector \
  --task "Review the diff and summarize P0/P1 findings."

# Atomic idle Doorbell wakeup (delivers only if not running/waiting and settled >= 4000ms)
morph plugins topic send --session console:<topic_id> --only-if-idle-ms 4000 --text "Re-check comments."

# Batch state, waiting prompts, last reply, workspace, and token spend (up to 128 sessions)
morph plugins topic status console:<topic_id>

# Bounded, secret-redacted transcript excerpt ({ session_id, messages }, default 20, max 100)
morph plugins topic read console:<topic_id> --limit 20

# Cancel an active native or direct-coder turn
morph plugins topic stop console:<topic_id>
```

- **Atomic idle Doorbell (`only_if_idle_ms`)**: Checks state and submits under one runtime lock—if the topic is `running`, `waiting` on an approval/question, or settled fewer than `only_if_idle_ms` ms ago (`settling`), nothing is queued and the call returns `{ delivered: false, reason, state }`.
- **Isolated worktrees (`worktree: "new"`)**: Provisions a managed Git worktree under `<file_state_dir>/worktrees/` with `.worktreeinclude` CoW materialization so parallel workers never step on each other's files. See [Filesystem Roots](/guide/filesystem-roots#managed-git-worktrees).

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

`canvas` claims one single-file HTML document (up to 1 MB) as the plugin's UI page, shown beside a chat (`"surface": "topic"`, default, or expanded over the conversation column when `"start_expanded": true`), as a standalone top-level workbench page in the Console navigation at `/e/:endpoint/plugins/<plugin>` (`"surface": "nav"`), in `"both"` places, or previewed from **Settings › Plugins**.

Workbench pages (`"nav"` and `"both"`) are listed together in the navigation, in name order. On wide windows each is a row of the sidebar, like the Console's own pages, between **Memories** and **Usage**, with a divider line above the first and below the last; with the sidebar folded to its icons, each plugin keeps its own button, its logo with the title as a tooltip. On phones a **Plugins** slot appears in the bottom bar between **Jobs** and **More** and opens a sheet with the plugins, which ends with **Manage plugins** (it opens **Settings › Plugins**); **More** keeps the Console's own pages. A plugin without a logo is shown by a monogram, the first letter or digit of its title. With no workbench plugin enabled, the rows, their divider and the slot are not shown.

- **Strict sandbox**: The page runs in an isolated web view with no session token and a strict `Content-Security-Policy`—scripts, styles, images (`data:` / `blob:`), and fonts (`data:`) stay inline, and the page cannot `fetch`, open WebSockets, or navigate away. The Console container already clears mobile safe-area insets and strips `viewport-fit=cover` so status-bar and home-indicator padding are never doubled.
- **Live state (`state.json`, up to 1 MB)**: The Console sends `<MORPH_PLUGIN_DATA>/state.json` (falling back to a seed `state.json` beside `entry`) on open and pushes updates whenever hooks, action scripts, tasks, or embedded `moejs` modules (`host.canvas.writeState(...)`) write the file.
- **Actions (`command`, JS `entry`, or chat task)**: Buttons trigger declared `actions` (with user confirmation by default unless `confirm: false`, plus JSON Schema validation and optional `req_id` correlation). An action with a `command` (shell) or an in-process `moejs` `entry` executes immediately without an LLM turn—allowing up to **8** concurrent `confirm: false` calls in flight—and returns refreshed `state.json`; an action with neither starts a chat task guided by `canvas.instructions`.
- **Workspace & 128-session tracking**: With `"workspace"` in root `capabilities`, the page receives `{ workspace }` (directory and local Git `host`/`repo`/`branch`) on `init` and `context_changed` as you switch topics. Pages can `watch` up to **128** `MISTERMORPH_SESSION_ID` keys for live `"running"` / `"waiting"` / `"done"` / `"error"` / `"idle"` states and jump to any conversation with `open_session` (both beside a chat and from standalone `"nav"` workbench pages or Settings previews when `init.can_open_session` is `true`).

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

A `.morph-plugin/plugin.json` manifest can declare `"channel"` pointing to an embedded QuickJS (`moejs`) channel script (with its own icon, config fields, streaming/approval capabilities, and optional `"posts"` capability for owner `channel_post` timelines). Bluesky (`channel-bluesky`, ID `bluesky`), Discord (`channel-discord`, ID `discord`), Lark / Feishu (`channel-lark`, ID `lark`), LINE (`channel-line`, ID `line`), Slack (`channel-slack`, ID `slack`), Telegram (`channel-telegram`, ID `telegram`), WhatsApp (`channel-whatsapp`, ID `whatsapp`) and X (`channel-x`, ID `x`) ship built-in; `plugins/showcase` also includes an offline loopback channel (`showcase`). Run any channel plugin standalone or inside Console:

```bash
morph plugins channel discord
morph plugins channel lark
morph plugins channel slack
morph plugins channel x
morph plugins channel showcase
morph plugins channel ./my-channel-plugin
```

In Console (**Settings › Channels**), built-in and installed channel plugins appear alongside Go channels and can be supervised via `console.managed_runtimes: ["plugin:<channel_id>"]`.

A channel declares what it can do in `channel.capabilities`. Beyond text, typing, editing, streaming, reactions, and approvals:

| Capability | Module export | What the agent gets |
| --- | --- | --- |
| `files`, `photos`, `voice` | `sendFile(host, req)` | The `send_file`, `send_photo`, and `send_voice` tools. `req.as` is `"file"` (the default), `"photo"`, or `"voice"`. |
| `questions` | `sendQuestion(host, req)`, optional `updateQuestion(host, req)` | The `ask_user` tool in direct messages with a person. The module reports a button press with `host.deliverQuestion({ questionId, optionIndex, userId, chatId })`, which resolves to `{ answered }` (`false` for a closed question). A typed reply answers too. |

Inbound events given to `host.deliver`:

- `media[].kind` is `"image"`, `"voice"`, `"audio"`, or `"file"`. Voice messages and audio files are transcribed when `llm.routes.transcription` is configured, so a voice message without text still gets an answer; otherwise they reach the agent as attached files.
- `senderUsername` is the sender's username on the service. A contact written beforehand as `<prefix>:@<username>` is taken for that sender the first time they write and is bound to their ID from then on, so a username that changes hands does not reach someone else's contact.

Beyond the shared `host` bridge, a channel module gets transport helpers for media and realtime APIs:

- **`host.openWebSocket(url, { headers, protocols })`**: Offers WebSocket subprotocols and reports the negotiated one as `ws.protocol`. Text frames arrive as strings in `for await (const frame of ws)`; binary frames arrive intact as `{ binary: true, dataBase64 }` (and as `{ done: false, binary: true, dataBase64 }` from `ws.nextFrame()`). `ws.sendBinary(dataBase64)` writes a binary frame from standard or URL-safe base64.
- **`host.uploadFile(url, { method, headers, filePath, contentType, timeoutMs })`**: Streams one file from `file_cache_dir` as the raw request body with its `Content-Length` (default `POST`; use `"PUT"` for pre-signed upload URLs) and resolves to `{ ok, status, headers, text, json() }`. `host.uploadMultipart` remains the multipart form variant.
- **`host.downloadToCache(url, { expectedSha256, expectedMd5 })`**: Streams media into `file_cache_dir` and returns its `sha256` and `md5` (lowercase hex). When an expected digest is given and does not match, the file is deleted and the call rejects. An expected digest that is given but is not 64 (SHA-256) or 32 (MD5) hex characters, an empty or blank string and `null` included, rejects before anything is fetched; leave the field out to ask for no check.

### Inbound webhooks

A channel whose service calls an HTTP address declares the `"webhook"` capability and exports `onWebhook(host, req)`. While the channel runs, requests to `/webhooks/channel/<channel_id>` (and any path below it, with any method) reach that function:

- **Where**: on the Console's address (under its base path, without a Console session) for a channel run in Console, or on `morph plugins channel <plugin> --webhook-listen 127.0.0.1:8788` for a channel run on its own.
- **Request**: `req` has `method`, `path` (what follows the channel id), `query`, `headers` (lower-case names), `body` (text), and `bodyBase64` (the exact bytes).
- **Response**: return `{ status?, headers?, body? }`. Returning nothing answers `200` with `{}`; a JSON body is sent as `application/json`, any other as plain text.
- **Limits**: a body over 1 MiB is answered `413`; a channel that is not running, does not declare `"webhook"`, or does not export `onWebhook` is answered `404`; an `onWebhook` that throws or takes more than 30 seconds is answered `500`.
- **Signatures**: nobody checks who sent the request. `onWebhook` must verify the service's signature over `bodyBase64` itself and answer `401` when it does not match.
- **Webhook-only channels**: such a channel may leave `run(host)` out; it is then `online` for as long as it runs.

### Interactive sign-in

A channel whose service gives out its token after a QR scan, a verification code, or a device-code page declares `channel.login` and exports `loginStart` and `loginPoll` (and optionally `loginLogout`):

```json
{
  "channel": {
    "id": "qr_chat",
    "entry": "channel.js",
    "login": { "mode": "qr", "secret_key": "bot_token", "account_key": "account" }
  },
  "config": [
    { "key": "bot_token", "type": "secret" },
    { "key": "account", "type": "string" }
  ]
}
```

- `mode` is `"qr"` (a QR code drawn from the `qrText` that `loginStart` returns) or `"code"` (its `authUrl` and `userCode`).
- `loginPoll` is called until it returns `confirmed`, `expired`, or `error`; `need_code` asks the person for a verification code. With `confirmed` it returns `values` and `secrets`, which are checked against the plugin's `config` fields and saved like settings typed in the Console: secrets go to the system keyring and never reach the browser. The `state` a sign-in carries between calls stays on the server too: when a login function fails, its strings and the plugin's secrets are taken out of the error that is shown.
- Console shows the sign-in above the plugin's settings in **Settings › Channels** and **Settings › Plugins**, with **Rebind** and **Sign out** once signed in.
- In a terminal: `morph plugins login <plugin-name | channel-id>` (and `--logout`). The sign-in ends when it expires: nothing is polled or saved after that, and the prompt for a verification code ends with it. With `plugins.enabled: false` a sign-in is refused; `--logout` still works.

## Config

```yaml
plugins:
  enabled: true   # false turns all plugins off
```

## Reference

This page is an overview. The complete wire-level specification—covering every size limit, message payload, hook stdin/stdout schema, `host` method, and security rule—is [`docs/plugins.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/plugins.md).
