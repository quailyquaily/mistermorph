# Plugins

A plugin is a folder that extends an agent with skills, command hooks at fixed lifecycle points, helper [roles](#roles-from-agent-files), [scheduled jobs](#jobs-a-plugin-offers), a [Console Canvas page](#a-page-in-the-console), or an embedded [JavaScript channel adapter](#javascript-channel-plugins).

`mistermorph` reads both its native `.morph-plugin/plugin.json` manifest and the Claude Code plugin format (`.claude-plugin/plugin.json`), so plugins published for Claude Code—such as [Artideck](#artideck)—can be installed directly.

Unlike a standalone skill, which only adds instructions to the prompt, a plugin can act on its own: its hooks execute when a session starts, when a user submits a message, before and after every tool call, and when a reply finishes.

> [!WARNING]
> Plugin hooks and Canvas action commands run as shell commands with your OS user's permissions, outside the guard and outside the `bash` tool's deny lists. In addition, `PreToolUse` hooks can rewrite tool call inputs before they are validated and executed. Install only plugins from sources you trust.

## Installing

```bash
morph plugins install https://github.com/Innei/artideck   # Git URL
morph plugins install https://example.com/my-plugin.zip   # remote .zip archive
morph plugins install https://example.com/my-plugin/      # HTTP(S) manifest directory URL
morph plugins install ./my-plugin.zip                     # local .zip archive
morph plugins install ./my-plugin                         # local folder (linked in place)
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/showcase
morph plugins list
morph plugins update <name>
morph plugins disable <name>                   # keep installed, stop loading
morph plugins enable <name>
morph plugins config <name>                    # view or edit plugin settings
morph plugins jobs [<name>]                    # list scheduled jobs offered by plugins
morph plugins jobs add <name> <job>            # add an offered job to the job store
morph plugins validate [<folder>]              # validate a plugin folder without installing
morph plugins login <name|channel-id>          # sign a channel plugin in (QR code or verification code); --logout signs out
morph plugins remove <name>
```

### Supported sources

- **Git URLs and GitHub folders**: Cloned into `file_state_dir/plugins/<name>` (default `~/.morph/plugins`).
  - Git sources always track the latest commit on the repository's default branch; there is no flag to pin a tag, branch, or commit. To stay on a fixed revision, check it out locally and install that folder (`update` leaves linked folders untouched).
  - `update` advances a Git plugin to the latest commit on its upstream source.
  - A plugin inside a repository subdirectory is addressed via its GitHub tree URL (`https://github.com/<owner>/<repo>/tree/<branch>/<folder>`). The repository is cloned and the plugin is read from that subdirectory.
  - If `git` is not in `PATH` and the source is an HTTPS `github.com/<owner>/<repo>` or `github.com/<owner>/<repo>/tree/<ref>/<folder>` link, `mistermorph` falls back to downloading GitHub's HTTPS `.zip` archive for `<ref>` (or `HEAD`) and extracting the target folder directly.
  - Claude Code marketplace catalogs (`.claude-plugin/marketplace.json`) are not read; install plugins directly by URL, archive, or path rather than by catalog name.
- **`.zip` archives**: Accepted from local paths, `file://` URLs, HTTP(S) URLs ending in `.zip`, or HTTP(S) responses serving `Content-Type: application/zip`, `application/x-zip-compressed`, or `PK\x03\x04` magic bytes.
  - Extracted in pure Go into `file_state_dir/plugins/<name>` (`linked: false`).
  - If all archive entries sit inside a single top-level wrapper directory and the archive root has no manifest, skills, or hooks, the wrapper directory is unwrapped automatically.
  - Safety limits reject path traversal (`..`), absolute paths, symlinks, special device files, archives over **32 MiB**, total extracted output over **64 MiB**, and archives exceeding **500 entries**.
  - `.sh` files and entries with owner-executable bits are extracted with mode `0700`; all other files use `0600`.
  - `update` re-fetches the remote or local `.zip` source and replaces installed files in place.
- **HTTP(S) manifest and directory URLs**: Work without `git` or `.zip` packaging. Pass either a direct URL to `.../.morph-plugin/plugin.json` or a base directory URL `<base>` where `<base>/.morph-plugin/plugin.json` returns HTTP 200 with a valid JSON manifest.
  - The manifest must declare a non-empty `"files"` list of relative POSIX paths. `mistermorph` downloads the manifest and each listed file relative to `<base>`, enforcing the 64 MiB / 500-file limits and `0700` mode on `.sh` files.
  - `update` re-fetches from the stored base URL.
- **Local folders**: Linked in place (`linked: true`), not copied. Edits apply immediately, and `update` and `remove` leave the directory untouched. Accepts absolute paths, relative paths, home-relative paths (`~/...`), and `file://` URLs.

A repository, archive, or folder with no manifest, no skills, and no hooks is rejected.

### Preview, approval, and store behavior

- **Mandatory install preview**: `install` fetches the plugin into staging, reads its manifest (`.morph-plugin/plugin.json`, falling back to `.claude-plugin/plugin.json`), and prints its name, version, description, source, skills, every hook shell command, every MCP server's command or URL, and environment variables. For non-Git sources (`.zip`, HTTP manifest, uploaded archive), the preview pins a deterministic `sha256:<hex>` digest over the staged files so approval installs those exact bytes. Installation proceeds only when you answer `y` (`--yes` skips the prompt; without an interactive terminal, `install` refuses unless `--yes` is given).
- **In-place replacement**: Installing a plugin whose name is already installed offers to replace it in place while preserving its data directory (`file_state_dir/plugins/.data/<name>`), even when switching between a local folder, archive, HTTP manifest, and Git URL. Pass `--yes` or `--replace` to skip the prompt. Built-in plugins cannot be replaced.
- **Registry and live reload**: Installed plugins are recorded in `file_state_dir/plugins/plugins.json`. A running agent reloads this registry automatically when it changes—active conversations pick up newly installed or updated plugins on their next message—and re-reads linked local folders whenever their manifest, hooks file, or skills change.
- **Concurrent mutation lock**: All registry updates (`install`, `update`, `enable`, `disable`, `remove` across CLI, Console, and chat tools) acquire an adjacent lock file so concurrent changes are serialized safely. Network fetches during `update` run outside the lock.
- **Reserved names and global toggle**: A plugin name cannot be `plugins.json` or start with `.`. Setting `plugins.enabled: false` in the agent configuration disables all plugins.

### Built-in plugins

Folders embedded under `internal/plugins/builtin/` unpack automatically to `file_state_dir/plugins/.builtin/` and appear with `built in` as their source:

| Plugin | Channel ID | Description |
| --- | --- | --- |
| `channel-bluesky` | `bluesky` | Embedded JavaScript (`moejs`) channel plugin implementing Bluesky (AT Protocol) direct messages, public mentions, and owner `channel_post`. |
| `channel-discord` | `discord` | Embedded JavaScript (`moejs`) channel plugin implementing Discord Gateway v10 and REST API v10. |
| `channel-lark` | `lark` | Embedded JavaScript (`moejs`) channel plugin implementing the Lark / Feishu long connection (binary Protobuf frames over WebSocket) and IM Open API. |
| `channel-line` | `line` | Embedded JavaScript (`moejs`) channel plugin implementing the LINE Messaging API: a signed webhook (`onWebhook`), replies by reply token with a push fallback, and postback buttons for approvals and questions. |
| `channel-mixin` | `mixin` | Embedded JavaScript (`moejs`) channel plugin implementing a Mixin Messenger bot over the Blaze WebSocket, with end-to-end encrypted messages. |
| `channel-slack` | `slack` | Embedded JavaScript (`moejs`) channel plugin implementing Slack Socket Mode and Web API. |
| `channel-telegram` | `telegram` | Embedded JavaScript (`moejs`) channel plugin implementing the Telegram Bot API by long polling (private chats, groups, forum topics). |
| `channel-wechat` | `wechat` | Embedded JavaScript (`moejs`) channel plugin implementing WeChat's iLink bot protocol: QR sign-in, long-polled private chats, and AES-128-ECB encrypted CDN media in both directions. |
| `channel-wecom` | `wecom` | Embedded JavaScript (`moejs`) transport of the WeCom Intelligent Robot channel: the outbound WebSocket and its wire protocol only. It is host-managed: the Go host (`internal/wecom`) keeps the owner binding, authorization and delivery, the plugin has no settings (`wecom.*` stays the channel's configuration), and it is run from **Settings › Channels › WeCom**, not by `morph plugins channel` or `plugin:wecom`. See [`docs/channels/wecom.md`](channels/wecom.md). |
| `channel-whatsapp` | `whatsapp` | Embedded JavaScript (`moejs`) channel plugin implementing the WhatsApp Agent Platform v1: long-polled updates, verified media downloads, and file, photo, and voice uploads. |
| `channel-x` | `x` | Embedded JavaScript (`moejs`) channel plugin implementing X API v2 direct messages, public mentions, and owner `channel_post`. |

Built-in plugins can be configured and enabled/disabled in **Settings › Channels** or **Settings › Plugins**, or run standalone via `morph plugins channel <id>`, but cannot be updated, replaced, or removed. A built-in channel's ID and contact prefixes are its own: an installed plugin that declares one of them (for example channel ID `bluesky` or the prefix `discord_user`) is refused.

### Plugins in this repository

The repository's `plugins/` directory provides optional installable plugins meant to be installed on demand or adapted:

```bash
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/achievements
```

| Plugin | Description |
| --- | --- |
| `showcase` | Developer playground and reference template demonstrating native plugin capabilities in one folder: `$showcase:tour` skill, 7 lifecycle hooks (including `TurnEnd`, `mcp_tool` hook, opt-in `PreToolUse` `updatedInput`, and `Stop` continuation), on-demand `stdio` MCP server (`$mcp_showcase`), all 7 `config` field types + `secref` secret redaction, `plugin:showcase` helper roles (`inspector`, `scribe`), offered cron jobs (`daily-pulse`, `channel-digest`), a native TSX Console Canvas (`morph/ui` + `nsh/base`, checklist, `voice`, `workspace`, `canvas.media`, JS/command/task actions, session watching, `morph plugins notify`), an embedded zero-token `moejs` memory module (`memory/memory.js`), and an embedded zero-token `moejs` loopback channel (`showcase`). |
| `achievements` | Tracks conversation milestones and unlocks 64 badges (first message, late-night session, seven-day streak, etc.). One unearned badge is secret—hidden even from the agent. Disable its `announce` setting in **Settings › Plugins** to collect badges silently, or ask the agent to list your achievements. Includes a read-only [Console page](#a-page-in-the-console) displaying draggable, rotatable paper medals (outlines for unearned ones; declares no actions). Counters live as plain text files in `file_state_dir/plugins/.data/achievements`. |
| `rearview` | A local diagnostic ledger with nothing private in it. Each turn and each sub-agent run leaves one line such as `2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!  !`: a time to the minute, a random id, a chain of words from a fixed list of 25 (MCP tools are all `mcp`, plugin tools `plugin_tool`, unknown names are dropped) and the worst mark (`✓` verified, `?` unconfirmed, `!` failed; a mark only gets worse). No prompt, reply, path, tool input or output, error text, name or id is kept, and nothing is sent anywhere. Its hooks and its page's actions (`filter`, `freeze`, `ack_milestone`, `clear`) are one in-process `moejs` module; the ledger is the page's `state.json`, and the [Console page](#a-page-in-the-console) shows it, filters it and freezes it to plain text to copy. `ledger_cap` sets how many entries are kept (default 10000). |
| `board` | A four-column Kanban board (To do, Doing, Review, Done) whose cards are worked on by Console conversations of their own. A background `service` starts a topic for each card that enters Doing (optionally in a new Git worktree, `worktree: "new"`), keeps up to `parallel` cards at work outside the board's pause hours, flags a card whose conversation waits for you, and moves a card to Review once its conversation has stayed finished for four seconds. Tools (`plugin_board__board_list`, `board_show`, `board_add_card`, `board_move_card`, `board_send_followup`), a workbench [Console page](#a-page-in-the-console) (`surface: "both"`, `start_expanded`), cards shared through `<workspace>/.mistermorph/boards.json`, and issues imported and closed with the local `gh` or `tea` CLI. None of it spends model tokens except the cards' own conversations. Needs the Console runtime. |
| `mem0` | Keeps the agent's [memories](#a-plugin-that-keeps-the-memories) in [Mem0](https://mem0.ai) through its hosted API. Each audience is a Mem0 user ID. Set the API key in **Settings › Plugins**; `recall`, `capture`, `instructions`, `top_k`, `namespace` and `base_url` are optional. Not yet run against the live service. |
| `graphiti` | Keeps the agent's [memories](#a-plugin-that-keeps-the-memories) in a [Graphiti](https://github.com/getzep/graphiti) knowledge graph you run yourself, through the tools of Graphiti's MCP server called at its HTTP address. Each audience is a Graphiti group. Set `url` to the server's address; the server has no sign-in, so keep it on a network you trust. Not yet run against a live server. |
| `zep` | Keeps the agent's [memories](#a-plugin-that-keeps-the-memories) in [Zep](https://www.getzep.com) through its hosted API. Each audience is a Zep user with a graph of its own. Set the API key in **Settings › Plugins**. Not yet run against the live service. |
| `nowledge-mem` | Keeps the owner's [memories](#a-plugin-that-keeps-the-memories) in their [Nowledge Mem](https://mem.nowledge.co), through Mem's local HTTP API. Mem is one person's memory, so the plugin serves the owner's conversations only; contacts and groups keep the built-in memories. Not yet run against a live Mem. |
| `swarm` | Flat multi-agent collaboration over an append-only blackboard, with no polling. A coordinator conversation adds workers with `plugin_swarm__swarm_add` (one, or `count` of them as `name-1` … `name-k`; `worktree: "new"` for a Git worktree each; a `coder` CLI or a `model_profile`); each worker is a Console conversation of its own that parks idle. A post (`swarm_post`) wakes whom it `@mentions`: `@name`, a numbered group (`@web`), a channel's subscribers (`@#channel`), `@all`; a leading `[done]` marks a worker done, and from the coordinator settles the swarm. A background `service` rings the doorbells (one message with up to the 8 newest unread posts, sent with `only_if_idle_ms: 4000`), reminds a worker once when its turn ends without a post, and posts a stall to `@coordinator` when nobody has run for 3 minutes (10-minute cooldown, at most 3 in a row). Also `swarm_read`, `swarm_status`, `swarm_plan`, `swarm_channel`, `swarm_kill`, the `$swarm:swarm` skill, and a [Console page](#a-page-in-the-console) (`surface: "both"`) with a status strip, the plan, the board with a composer that posts as `@you`, the member tree and a mention graph. The swarm is kept in the plugin's Canvas state (at most 1 MB, oldest posts dropped first). The tools are the owner's: a run whose [`audience`](#hook-events-and-json-payloads) is a contact or a group is refused. None of it spends model tokens except the members' own conversations. Needs the Console runtime. |
| `sprint` | An adversarial build harness in the manner of a GAN: a **Planner** conversation writes a specification and splits a goal into sprints with acceptance criteria (`{ id, description, threshold, weight, source }`, threshold 70 unless set), each sprint's criteria are locked in a **contract** (optionally confirmed by the owner), and a **Generator** builds while a fresh, blind **Evaluator** runs real commands and grades every criterion from 0 to 100, for at most `max_iterations` rounds (default 5); a failed round's evidence goes back to the Generator. The harness, not the models, decides: a sprint passes only when every criterion reaches its threshold, only the round's own Evaluator may write its evaluation, a sprint marked passed without an evaluation that proves it is rebuilt, and a mission is paused once its conversations have cost `budget_usd`. A zero-token background `service` starts each conversation through `host.topics` with the roles `plugin:sprint/{planner,generator,evaluator}` (a different coding CLI or model profile for each), `plugin_sprint__sprint_{start,status,pause,resume,write_artifact}` tools, and a Console page with the phase timeline, sprint cards, the score matrix with evidence, the cost, and links to every conversation. |
| `lead` | One brain, many hands: a conversation becomes a **Lead** that plans and coordinates and is physically unable to change files. A `SessionStart` hook takes `write_file` and `edit_file` from it and a `PreToolUse` gate refuses its file-writing tools and every `bash`/`powershell` command that is not provably read-only (an allowlist that fails closed: no redirection into a file, `sed -i`, command substitution, subshell or script block; only inspection commands and `morph plugins topic status\|read`). `plugin_lead__lead_spawn` hands work to worker conversations `#1`, `#2`, … (`worktree: "new"`, native roles or `coder: claude\|codex\|agy\|grok\|copilot\|muse`, a reviewer on another backend than Engineer #1's; formations `pincer`, `relay`, `race`) and keeps references, not transcripts (`lead_read` gives a bounded excerpt). A zero-token `service` starts them through `host.topics`, gathers the workers that stop within 8 s into one report of at most 3000 characters delivered with `only_if_idle_ms: 2000`, lists what only the owner can answer (**Needs you**; there is deliberately no tool that answers a worker), sums the cost every 30 s and stops the running workers over `budget_usd` (default 20) until the owner raises the budget or ends, and sends a worker the failed checks of its pull request (read with the local `gh`) 3 times at most. The Console page scans the project (packages, test commands, 30 days of Git churn) into areas with objectives, holds the Standing Orders and the plan the owner confirms, and runs the objective debrief by exit codes. Needs the Console runtime; `python3`, `git` and `gh` for the scan, the debrief and CI. |

### In the Console

**Settings › Plugins** manages plugins for the selected agent: each plugin has an enable toggle, `+` installs a new plugin (or upgrades an existing one in place while keeping its data), and opening an entry reveals its skills, hooks, configuration, unused sections, **Update**, **Remove**, and—if the plugin claims a [Console page](#a-page-in-the-console)—an **Open** preview button. Changes apply immediately. Connecting to an older agent that predates this UI returns an error on the page.

The **Add Plugin** drawer separates remote URLs from local sources:

- **Plugin URL**: Accepts a Git repository URL, GitHub folder link, `.zip` archive URL, or HTTP(S) manifest/directory URL. Pressing Enter or **Preview** fetches the plugin and displays its preview card (including all hook and action commands) prior to installation.
- **Upload ZIP file**: Uploads a local `.zip` archive (up to 32 MiB) to `POST /settings/plugins/preview-archive` and opens the preview card. Uploaded archives are recorded with `kind: "archive"` and omit **Update** because they have no remote source URL.
- **Load from folder**: Opens a directory picker on the agent's host machine and previews the folder for linked installation.
- **Drag and drop**: Dropping a single `.zip` file or plugin directory onto the Plugins section (or open drawer) opens the preview card; nothing installs until **Install** is clicked. `.zip` drops work in both browsers and the desktop app. Directory drops work only in the desktop app connected to its local agent (browsers do not expose host paths, and a remote agent cannot read a local path).

Clicking **Update** on an installed Git, remote `.zip`, or HTTP manifest plugin previews the new version and its hooks before replacing it.

#### Settings HTTP endpoints

Available on both the Console API and each runtime API:

| Endpoint | Purpose |
| --- | --- |
| `GET /plugins/logo` | Serve a plugin's validated square logo (`?name=<plugin>[&v=<hash>]` for installed plugins regardless of enabled state, or `?preview_id=<id>[&v=<hash>]` for an active install preview). |
| `GET /settings/plugins` | List installed plugins, states, metadata, and non-secret config status. |
| `POST /settings/plugins/preview` | Stage and preview a remote/local `source`, or pass `name` to preview an update for an installed updatable plugin. |
| `POST /settings/plugins/preview-archive` | Stage and preview an uploaded `.zip` (`multipart/form-data` field `"file"` or raw `application/zip` body up to 32 MiB); responds `{"ok": true, "preview": ...}`. |
| `POST /settings/plugins/install` | Install a staged preview given `preview_id`, `name`, `source`, and `commit` (plus optional `replace` and `keep_enabled`); never installs from `source` alone. |
| `POST /settings/plugins/update` | Apply a previewed plugin update. |
| `POST /settings/plugins/remove` | Uninstall a plugin. |
| `POST /settings/plugins/enable` | Enable or disable an installed plugin. |
| `POST /settings/plugins/config` | Update plugin settings: `{"name", "values"?, "secrets"?, "unset"?}`. |
| `GET /settings/plugins/canvas` | Return Canvas `type` (`"html"` or `"native"`), `entry`, `surface`, `actions`, and `state`. HTML pages include `html` and `csp`; native pages include `media_origins` and, when `?native=<runtime>` matches the client runtime, `runtime` and the compiled JS `module`. |
| `GET /settings/plugins/canvas/state` | Read a plugin's current Canvas `state.json`. |
| `GET /settings/plugins/canvas/context` | Read workspace context for a `"workspace"`-capable plugin (`?name=<plugin>&topic_id=<topic>`). |
| `POST /settings/plugins/canvas/action` | Execute a declared Canvas action (`command`, JS `entry`, or chat task). |

### In a conversation

In Console chat, the agent can install a plugin from an `https://` URL with mandatory user approval using two Console-only tools:

- **`plugin_install_preview`**: Accepts `source` (an `https://` Git URL, GitHub repository or folder URL, `https://` `.zip` URL, or `https://` manifest/directory URL). Local paths and plain `http://` URLs are rejected, and private, loopback, link-local, CGNAT, and internal addresses are blocked on every connection and redirect hop. Stages the plugin under `<state>/plugins/.staging`, pins the commit (or `sha256:<hex>` digest for non-Git sources), and returns the name, version, skills, hook commands, environment variables, claimed Canvas page and capabilities, and ignored sections without installing anything.
- **`plugin_install`**: Accepts `preview_id`, `name`, `source`, and `commit` from the preview, plus optional `replace: true` to upgrade an existing plugin while keeping its data. Always forces an interactive approval card regardless of guard settings. Approving installs the exact staged files without a second fetch and enables the plugin. Mismatched parameters, previews older than **30 minutes**, built-in plugin names, or already-installed names without `replace: true` are rejected with a non-approvable card.

Naming both tools explicitly in a message isolates the run to **only** those two tools, preventing the agent from bypassing approval via shell or other tools:

```text
Install the plugin at https://github.com/owner/repo with $plugin_install_preview and $plugin_install.
```

```mermaid
sequenceDiagram
    autonumber
    participant U as Person
    participant C as Console
    participant A as Agent
    participant S as Plugin store<br/>(file_state_dir/plugins)
    participant G as HTTPS source

    U->>C: message naming $plugin_install_preview and $plugin_install
    C->>A: task (restricted to the two install tools)
    A->>S: plugin_install_preview {source}
    S->>G: fetch into .staging, pin commit or sha256
    S-->>A: preview: name, commit, skills, hook commands, env
    A->>A: plugin_install {preview_id, name, source, commit} (approval forced)
    A-->>C: approval request with preview payload
    C-->>U: approval card: source, skills, every hook command
    U->>C: Approve
    C->>A: approved
    A->>S: install staged files (no second fetch)
    S-->>A: installed and enabled
    A-->>U: outcome
```

When `tools.tool_search.enabled` is active, normal conversations can also discover both tools via `tool_search`. Previews live in process memory; after an agent restart, run `plugin_install_preview` again.

> [!NOTE]
> Unlike `morph skills install`, plugin previews are **not** reviewed by an LLM: the approval card displays hook commands verbatim without inspecting the scripts they invoke. Approve only trusted sources.

## What is read from a plugin

| Component | Location | Behavior in Mister Morph |
| --- | --- | --- |
| Manifest | `.morph-plugin/plugin.json`, else `.claude-plugin/plugin.json` | Optional (defaults to folder name). Both support `name`, `version`, `description`, `hooks` and MCP servers. Native `.morph-plugin/plugin.json` adds `schema_version`, `id`, `title`, `logo`, `files`, `capabilities`, `env`, `config`, `canvas`, `jobs`, `channel`, `memory`, `tools`, and `service`. Claude Code's manifest also has `skills` and `agents` paths, which are read from it only. |
| Configuration | `config` in `.morph-plugin/plugin.json` | User settings in **Settings › Plugins** and `morph plugins config`. See [Plugin configuration](#plugin-configuration). |
| Skills | `skills/<skill>/SKILL.md` (plus the `skills` paths of a Claude Code manifest) | Registered alongside user skills as `<plugin>:<skill>`. |
| Hooks | `hooks/hooks.json`, or manifest `hooks` | Shell commands, calls of the plugin's own MCP tools, and embedded JavaScript (`moejs`) functions at lifecycle events. See [Hooks](#hooks). |
| Canvas page | `canvas` in `.morph-plugin/plugin.json` | Native TSX (`nsh`, `nsh/base`, `morph/ui`) or sandboxed HTML WebView page shown beside chat, as a top-level workbench, or in a dialog, with command, embedded JS (`moejs`), or chat-task actions. See [A page in the Console](#a-page-in-the-console). |
| Agents | `agents/<name>.md` (plus the `agents` paths of a Claude Code manifest) | Exposed as role set `plugin:<name>`. See [Roles from agent files](#roles-from-agent-files). |
| Jobs | `jobs` in `.morph-plugin/plugin.json` | Opt-in scheduled job templates. See [Jobs a plugin offers](#jobs-a-plugin-offers). |
| Channel | `channel` in `.morph-plugin/plugin.json` | Embedded JavaScript (`moejs`) messaging adapter. See [JavaScript channel plugins](#javascript-channel-plugins). |
| MCP servers | `.mcp.json`, or manifest `mcp_servers` | Connected while the plugin is enabled; their tools reach the model as `mcp_<server>__<tool>`, and a hook of the plugin can call one. See [MCP servers](#mcp-servers). |
| Memory | `memory` in `.morph-plugin/plugin.json` | An embedded JavaScript (`moejs`) module that keeps the agent's memories in place of the built-in store. See [A plugin that keeps the memories](#a-plugin-that-keeps-the-memories). |
| Tools | `tools` in `.morph-plugin/plugin.json` | An embedded JavaScript (`moejs`) module exporting custom tools registered as `plugin_<plugin>__<tool>`. See [JavaScript tools](#javascript-tools). |
| Background service | `service` in `.morph-plugin/plugin.json` | A zero-token supervised background JavaScript (`moejs`) worker running while the plugin is enabled. See [Background JavaScript service](#background-javascript-service). |
| Unsupported | Commands, monitors, LSP servers, output styles | Ignored at runtime; listed as unused in `morph plugins list` and install previews. |

### A manifest for morph

A multi-agent plugin can ship `.morph-plugin/plugin.json` alongside `.claude-plugin/plugin.json`. When `.morph-plugin/plugin.json` exists, `mistermorph` reads it exclusively and ignores the Claude Code manifest:

```json
{
  "name": "demo",
  "id": "com.example.demo",
  "title": "Demo",
  "version": "1.0.0",
  "logo": "logo.png",
  "files": [
    "logo.png",
    "hooks/hooks-morph.json",
    "hooks/run.sh",
    "skills/greet/SKILL.md",
    "canvas/index.html"
  ],
  "capabilities": ["voice"],
  "hooks": "./hooks/hooks-morph.json",
  "env": { "DEMO_CONFIG": "${MORPH_PLUGIN_ROOT}/config.json" },
  "canvas": { "entry": "canvas/index.html", "actions": [] }
}
```

The top-level `schema_version` selects the manifest format. Omission means version 1.
Version 2 adds native Canvas entries. Existing HTML plugins can stay on version 1.
The loader rejects unsupported manifest versions. The plugin's own release number
stays in `version`.

Every field is described in the manifest's JSON Schema, [`assets/schema/morph-plugin.schema.json`](../assets/schema/morph-plugin.schema.json). Name it in a manifest for completion and checking in an editor; the runtime ignores the line:

```json
{ "$schema": "https://raw.githubusercontent.com/quailyquaily/mistermorph/master/assets/schema/morph-plugin.schema.json" }
```

[`assets/schema/morph-plugin.example.json`](../assets/schema/morph-plugin.example.json) is a manifest that uses every field once, with every type of setting: a reference to copy from, not a plugin to install. A real plugin uses a handful of them.

The schema checks the shape of a manifest. `morph plugins validate` also checks what only the files can tell: that paths exist, that hooks' commands are there, that a job's prompt reads.

- **`id`**: Optional identifier the developer picks and keeps: a reversed domain name the developer owns, in lower case (`com.example.demo`; at most 128 characters). `name` is still what the plugin is installed, configured and listed under; `id` says which plugin it *is*. A plugin whose `id` an installed plugin already has is not installed under another name, so one plugin cannot be installed twice, and a store can tell two plugins of the same name apart. A plugin without an `id` is never refused for it.
- **`title`**: Optional name people are shown: for the plugin, for its Console page, and for its channel. One line of at most 64 characters; without it `name` is shown.
- **`logo`**: Optional square logo image shown in the Console (plugin list, detail drawer, install previews, and Canvas headers). Must be a relative POSIX path inside the plugin folder (no URLs, no symlinks) pointing to a static `.png`, `.webp`, `.jpg`, or `.jpeg` file (SVG and animated PNG/WebP are rejected), strictly square between **256×256** and **2048×2048** pixels, and at most **2 MiB**. A Canvas tab crops the logo to a circle, so what matters should lie inside the centred circle whose diameter is the image's side. When `files` is also declared, list the logo path there too (`morph plugins validate` reports an error if it is missing). An invalid declared logo degrades cleanly: the plugin still loads without a logo, reports `logo_problem` in metadata and Console detail, and fails `morph plugins validate`.
- **`files`**: Optional array of relative POSIX file paths within the plugin root. Entries cannot be empty, start with `/`, contain `\`, `.` or `..` segments, control characters, duplicates, or `.git/...` paths. When present, `mistermorph` verifies at load time that every listed path exists as a regular file inside the plugin root. Required (non-empty) for HTTP(S) manifest-directory installs.
- **`capabilities`**: Optional array of host bridges and context permissions requested at the plugin root. Granted capabilities appear in the install preview and **Settings › Plugins**:
  - `"orchestration"`: Grants access to the multi-topic conversation orchestration API (`morph plugins topic` CLI and `moejs` `host.topics`) to create, message (including atomic idle-doorbell delivery), inspect, read secret-redacted transcript excerpts from, and stop Console conversations (see [Multi-topic orchestration](#multi-topic-orchestration)). Calls from missing, disabled, or undeclared plugins fail closed with `403` (`capability_not_declared`).
  - `"voice"`: Proxies button-driven voice turns (host microphone recording, `/voice/transcribe`, task submission, and streaming `/voice/speech` playback with real-time level and pitch events) over the Canvas message bridge without exposing tokens or network access to the page.
  - `"workspace"`: Supplies the active conversation's workspace metadata to the Canvas page and Canvas action commands (see [Workspace context](#workspace-context)). Without this capability, no workspace metadata is exposed.
- **`hooks`**: Path to a hooks JSON file (same schema as Claude Code) or an inline hooks object. When set, `hooks/hooks.json` is not read, letting each host agent use its own hooks file.
- **`mcp_servers`**: The plugin's MCP servers by name, or the path of a file that has them; see [MCP servers](#mcp-servers). Claude Code's spelling, `mcpServers`, is read when `mcp_servers` is absent.
- **`env`**: Key-value map injected into the plugin's hooks, Canvas action commands, and agent shell tools (`bash`). Expands `${MORPH_PLUGIN_ROOT}` and `${MORPH_PLUGIN_DATA}`. Cannot override `PATH`, `HOME`, `LD_*`, `MISTERMORPH_*`, `MORPH_PLUGIN_*`, `MORPH_CANVAS_*`, or `CLAUDE_*`.
- **`config`**: User-editable settings schema (up to **32 fields**); see [Plugin configuration](#plugin-configuration).
- **`canvas`**: Claims a sandboxed UI page in the Console; see [A page in the Console](#a-page-in-the-console).
- **`jobs`**: Opt-in scheduled job templates; see [Jobs a plugin offers](#jobs-a-plugin-offers).
- **`channel`**: Embedded JavaScript messaging channel declaration; see [JavaScript channel plugins](#javascript-channel-plugins).
- **`memory`**: A module that keeps the agent's memories; see [A plugin that keeps the memories](#a-plugin-that-keeps-the-memories).
- **`tools`**: An embedded JavaScript tools module; see [JavaScript tools](#javascript-tools).
- **`service`**: A supervised background JavaScript service module; see [Background JavaScript service](#background-javascript-service).

Skills and agent files have no field: a native plugin keeps them in `skills/` and `agents/`.

Some fields were read once and are not any more. A manifest that still has one loads, the field does nothing, and `morph plugins validate`, the install preview and **Settings › Plugins** name it under what is not read:

| Field | Write now |
| --- | --- |
| `skills`, `agents` | Nothing: keep the files in `skills/` and `agents/`. |
| `canvas.title`, `channel.title` | `title` at the root. |
| `canvas.capabilities` | `capabilities` at the root. |
| `channel.contact_protocols` | `channel.contact_prefixes`. |
| `config[].help` | `description`. |
- **Prompt note behavior**: Plugins with `.morph-plugin/plugin.json` are expected to use native `mistermorph` tool names; the system-prompt note mapping Claude Code tool names is injected only for plugins using `.claude-plugin/plugin.json`.

### Plugin configuration

A native manifest can declare up to 32 user-configurable fields under `config`, editable in **Settings › Plugins** or via `morph plugins config <name> set <key>=<value>`:

```json
"config": [
  {
    "key": "target_language",
    "type": "select",
    "label": "Target language",
    "default": "ja",
    "required": true,
    "options": [{ "value": "ja", "label": "Japanese" }, { "value": "en", "label": "English" }],
    "env": "LINGO_TARGET_LANG"
  },
  { "key": "max_seconds", "type": "number", "default": 180, "min": 60, "max": 600, "integer": true },
  { "key": "strict_mode", "type": "boolean", "default": false },
  { "key": "vocab_dir", "type": "path", "default": "~/vocab", "placeholder": "~/vocab" },
  {
    "key": "api_key",
    "type": "secret",
    "label": "Dictionary API Key",
    "placeholder": "Paste your API key",
    "description": "Stored in the OS keyring when available.",
    "required": true,
    "env": "LINGO_API_KEY"
  }
]
```

Common field attributes: `key` (required, `[a-z][a-z0-9_]{0,63}`), `type` (required), `label`, `description`, `placeholder`, `default`, `required`, and `env`.

#### Field types

| Type | Options and behavior |
| --- | --- |
| `string` | Single-line text; optional `default` and `placeholder`. |
| `text` | Multi-line text; optional `default` and `placeholder`. |
| `path` | Directory path on the agent's machine (`~` expanded at runtime; folder picker in the Console; optional `default` and `placeholder`). |
| `number` | Numeric value; optional `min`, `max`, `integer`, `default`, and `placeholder`. |
| `boolean` | Boolean switch; `default`: `true` or `false`. |
| `select` | Dropdown; requires non-empty `options: [{"value", "label"}]`, optional `default` and `placeholder`. |
| `secret` | Sensitive credential; optional `placeholder`; **cannot** declare a `default`. |

#### Storage and secret handling

- Values live in `file_state_dir/plugins/.config/<plugin>.json` (mode `0600`), isolated from `MORPH_PLUGIN_DATA` so Canvas `state.json` and plugin data files cannot overwrite them. Configuration persists across plugin updates and in-place replacements, and is deleted when the plugin is removed.
- `secret` fields use `internal/secref`: when an OS keyring (macOS Keychain, Windows Credential Manager, Linux Secret Service) is available, the secret is stored there and `.config/<plugin>.json` stores only an opaque `${secret:...}` reference (cleaned up automatically when replaced, cleared, or uninstalled). `${ENV_VAR}` and `${aws-sm:...}` references resolve dynamically, and headless hosts without a keyring fall back to the `0600` JSON file.
- `GET /settings/plugins` and Canvas pages never receive plaintext secrets—only `{ "configured": true, "source": "os" | "env" | "aws-sm" | "file" }`.

#### Environment injection

- Every hook and Canvas action `command` of the plugin receives `MORPH_PLUGIN_CONFIG_<UPPER_KEY>=<value>` for each configured field (or its `default`).
- Any field declaring `"env": "<VAR_NAME>"` (subject to the same reserved-variable restrictions as top-level `env`) exports `<VAR_NAME>` both in the plugin's hooks/Canvas commands and in the conversation's shell tools (`bash`), allowing skill helper scripts to read credentials without placing secrets in prompts.
- Saving plugin configuration bumps the plugin runtime stamp so active conversations re-run `SessionStart` hooks with the updated values on their next turn.

#### Availability by run kind (`MISTERMORPH_RUN_SOURCE`)

| Run kind | `MISTERMORPH_RUN_SOURCE` | Skills & `env` | Hooks executed |
| --- | --- | --- | --- |
| Interactive chat | `chat` | Enabled plugin skills (`$<plugin>:<skill>`) and tool `env` | All events: `SessionStart` (`source: "startup"`, including `disabledTools`), `UserPromptSubmit`, `PreToolUse`, `PostToolUse` / `PostToolUseFailure`, `SubagentStart`, `SubagentEnd`, `Stop`, and `TurnEnd` (`done`, `waiting`, `error`, `cancelled`). Console Direct Coder topics (`engine: "coder"`) fire `TurnEnd` on `waiting` and turn finish (`done`, `error`, `cancelled`) with `session_id: "console:<topic_id>"`, `cwd` set to the coder workspace, and `audience: {"kind": "owner"}`. |
| Scheduled jobs & `/poke` | `cron` or `poke` | Enabled plugin skills and tool `env` | `SessionStart` (`source: "cron"` or `"poke"`, including `disabledTools`; un-matchered bootstrap hooks run once per job topic or poke session, while `"matcher": "startup"` hooks are skipped), `PreToolUse`, `PostToolUse` / `PostToolUseFailure`, `SubagentStart`, `SubagentEnd`, `Stop`, and `TurnEnd` (`run_source: "cron"` or `"poke"`). `UserPromptSubmit` is skipped because prompts are not human chat turns. |
| Heartbeat | `heartbeat` | Enabled plugin skills, `MISTERMORPH_STATE_DIR`, and plugin `env` | **None** (zero hook subprocesses). |
| Sub-agents (`spawn`) | inherited from parent | No plugin skills | No `SessionStart`, `UserPromptSubmit`, `Stop`, or `TurnEnd` of their own. Starting and finishing a `spawn` sub-agent fires `SubagentStart` and `SubagentEnd` on the parent run (with the parent's `session_id` and `cwd`, `agent_id`, and optional `agent_type`), and sub-agent tool calls pass through the parent run's `PreToolUse`, `PostToolUse`, and `PostToolUseFailure` hooks with `agent_id` and `agent_type`. External CLIs started via the `coder` tool run as separate programs and do not trigger hooks here. |

### MCP servers

A plugin can bring MCP servers, which work like the ones under `mcp.servers` in the [agent configuration](./configuration.md). They are read from `.mcp.json` at the plugin root (Claude Code's file) and from `mcp_servers` in the manifest (`mcpServers`, as Claude Code spells it, in `.claude-plugin/plugin.json`, and in a native manifest that has no `mcp_servers`), which is either the servers by name or the path of a JSON file that holds them. In a native `.morph-plugin/plugin.json`, `mcp_servers` replaces `.mcp.json`, as `hooks` replaces `hooks/hooks.json`. A folder with a `.mcp.json` and no manifest, skill or hook is not taken for a plugin: many repositories keep that file for their own use.

```json
{
  "name": "notes",
  "config": [{ "key": "api_key", "type": "secret", "required": true }],
  "mcp_servers": {
    "notes": {
      "type": "stdio",
      "command": "uvx",
      "args": ["notes-mcp-server"],
      "env": { "NOTES_API_KEY": "${config:api_key}" }
    },
    "notes-cloud": {
      "type": "http",
      "url": "https://mcp.example.com/v1",
      "headers": { "Authorization": "Bearer ${config:api_key}" },
      "on_demand": true,
      "description": "Shared team notes."
    }
  }
}
```

- **Transports**: `stdio` (a `command` with `args` and `env`) and `http` (a `url` with `headers`). With no `type`, a server with a `command` is `stdio` and one with only a `url` is `http`. `sse` servers are left out.
- **Tools**: A server's tools reach the model as `mcp_<server>__<tool>`, like those of a server under `mcp.servers` in the agent configuration, and are hidden behind `tool_search` in the same way when `tools.tool_search.enabled` is on. `allowed_tools`, `on_demand` and `description` mean what they mean there; a task reaches an on-demand server with `$mcp_<server>` or through `tool_search`.
- **Steer runs**: The short run that replies to a message sent while a task works may read, and save a memory, and nothing else: it calls none of a plugin's MCP tools.
- **Names**: The server's name is its key. A server of `mcp.servers` keeps a name a plugin's server also has, and of two plugins the first by name keeps it; the other server is not connected, and the agent log says so. `$mcp_<name>` then means the server of `mcp.servers`: the plugin's server of that name is not offered to the task at all.
- **Values filled in**: `${MORPH_PLUGIN_ROOT}`, `${MORPH_PLUGIN_DATA}` (and the `CLAUDE_PLUGIN_*` names for them) and `${config:<key>}`, the value of one of the plugin's [settings](#plugin-configuration), in `command`, `args`, `env`, `url` and `headers`. A secret given this way reaches only the server: it is not in the environment of the model's shell commands. A server that names a `required` setting with no value is not started. Other `${VAR}` forms are passed as they are written; the runtime's own environment is not read.
- **Lifetime**: A server is connected by the first run after its plugin is enabled, and shared by every run until the plugin is disabled, removed or set up differently; it is then stopped within a few seconds. A server that does not connect (30 seconds at most) costs the plugin's tools, not the run, and is tried again a minute later. One that has stopped answering is connected again at the next run.
- **What a stdio server runs with**: The user's rights, like a hook, and outside the guard. Its environment is the one a hook of the plugin gets (the shell tools' variables, the plugin's `env` and `MORPH_PLUGIN_CONFIG_*` settings), not the agent's own; it starts in the user's home folder. The install preview and the approval card list each server's command or URL beside the hook commands.

**Keeping people apart.** A server that takes a user ID as a tool argument lets the model set it to anything, so a group conversation could read what was saved in a private one. A `PreToolUse` hook of the same plugin, with a matcher such as `mcp_notes__.*`, can overwrite that argument from the hook's [`audience`](#hook-events-and-json-payloads) with [`updatedInput`](#pretooluse-updatedinput-and-differences-from-claude-code). For the agent's memories, declare a [`memory` module](#a-plugin-that-keeps-the-memories) instead: the runtime then says whose memories a call is for.

### A plugin that keeps the memories

A native manifest can say the plugin keeps the agent's memories. It names an ES module, run in the embedded `moejs` runtime like a [channel plugin's](#javascript-channel-plugins), that talks to the service the memories are kept in. The runtime does the rest: it gives the model the memory tools, says whose memories each call is for, recalls before a run, and sends the finished exchange.

```json
{
  "memory": { "entry": "memory.js", "audiences": ["owner"] }
}
```

- **`entry`**: The module, a `.js` or `.mjs` file in the plugin's folder.
- **`audiences`**: The kinds of audience the plugin keeps memories for: `owner`, `contact` and `conversation` (a group). Leave it out for all of them. A run for another audience keeps the built-in [memories](./memories.md).

The module exports these functions. Each is called with the `host` object of a channel plugin (`host.config`, `host.fetch`, `host.storage`, `host.crypto`, `host.sleep`; the channel's own functions for media and delivery do not work here) and one request:

| Function | Request | Returns | The runtime calls it |
| --- | --- | --- | --- |
| `search` (required) | `{scope, query, limit}` | `[{id, text}]`, best first | Before a run, with the message, and for the model's `memory_search`. |
| `add` | `{scope, text}` | `{id}`, or nothing | For the model's `memory_save`: one fact to keep as it is written. |
| `ingest` | `{scope, session, messages}` | | After an interactive `chat` run's reply is final (`outcome == "done"` and non-empty reply; never on `waiting`, `error`, `cancelled`, `cron`, or `poke`), in the background, with the exchange (`messages` of `{role, content}`: the message, what was sent while the run worked with the reply each got, and the final reply) for the service to pick from. `session` names the conversation. |
| `forget` | `{scope, id}` | | For the model's `memory_forget`. |

A function that throws fails the call; the model sees the error's message, with the plugin's secret settings taken out. Without `add` or `forget` the model has no tool for it.

- **Whose memories**: `scope` is `owner`, `contact-<contact id>` or `group-<conversation key>`, set by the runtime from the run's [audience](#hook-events-and-json-payloads). The model never writes it and no tool takes it as an argument. A module that keeps every call under its `scope` keeps people apart; one that ignores `scope` (a store that is one person's) declares `"audiences": ["owner"]`. A run that answers no one has no memories.
- **The model's tools**: `memory_search`, `memory_save` and `memory_forget`, the names of the built-in memory tools, which they replace in a run the plugin serves. The rules of a steer run are the same for both: it may search and save, not forget. `journal_search` and `journal_read` stay.
- **In place of the built-in memories**: In a run the plugin serves, the built-in store is neither read nor written, whatever `memories.enabled` says; nothing in it is deleted.
- **One at a time**: The first enabled plugin, by name, that declares `memory` keeps the memories. When it cannot start (a required setting has no value, or the module does not load), runs keep the built-in memories and the agent log says why; it is tried again a minute later.
- **Settings the runtime reads**: When the plugin declares them, the boolean settings `recall` (recall before a run) and `capture` (send the exchange) switch those two off, and the number setting `top_k` is how many memories are recalled (5 without it).
- **Lifetime**: The module is started by the first run after the plugin is enabled and kept until the plugin is disabled, removed, set up differently, or its file changes. `host.storage` is kept in `<MORPH_PLUGIN_DATA>/memory_state.json`.
- **Which runs**: Every run that has an audience, as a chat always has. A subtask has no memories of its own, and the awareness jobs do not use the plugin.

The interface is written down as a TypeScript declaration file, [`assets/schema/morph-plugin-memory.d.ts`](../assets/schema/morph-plugin-memory.d.ts): the four functions with their requests and results, each with what it is for. The `host` object is declared in [`morph-plugin-host.d.ts`](../assets/schema/morph-plugin-host.d.ts), which channel modules share. [`assets/schema/morph-plugin-memory.example.js`](../assets/schema/morph-plugin-memory.example.js) beside it is a module to start from, with every function, against a made-up HTTP service; it shows how a module names the declaration file so that an editor checks it.

`plugins/mem0`, `plugins/zep`, `plugins/graphiti` and `plugins/nowledge-mem` are complete examples.

### JavaScript tools

A native manifest can expose up to **32** custom tools from an embedded `moejs` ES module under `tools`, without spawning an external `stdio` or `http` MCP server:

```json
{
  "tools": {
    "entry": "tools.js",
    "description": "Local note lookup and tagging tools.",
    "on_demand": true,
    "tool_search": { "enabled": true }
  }
}
```

- **`entry`**: Relative `.js` or `.mjs` module inside the plugin folder (at most **1 MiB**; must also be listed in `files` when `files` is declared). A malformed `tools` block sets `tools_problem` while the rest of the plugin loads normally.
- **Module contract** ([`assets/schema/morph-plugin-tools.d.ts`](../assets/schema/morph-plugin-tools.d.ts) and [`morph-plugin-tools.example.js`](../assets/schema/morph-plugin-tools.example.js)):
  - `export const tools`: Array of up to **32** `{ name, description, schema? }` tool definitions (`name` must match `^[a-z][a-z0-9_]{0,63}$`). Modules exporting more than 32 tools are rejected and logged; duplicate or invalid individual entries within a module are skipped and logged.
  - `export async function execute(host, req)`: Called with `host` ([`morph-plugin-host.d.ts`](../assets/schema/morph-plugin-host.d.ts)) and `req = { name, args, session_id, cwd, audience? }`. Returning a string passes that text to the model; returning an object or array serializes it as JSON; `null` or `undefined` produces empty text.
- **Registration & hooks**: Each tool registers as `plugin_<plugin>__<tool>` (with non-`[A-Za-z0-9_-]` characters in `<plugin>`, such as `.`, normalized to `_`). Arguments are validated against the tool's JSON `schema` before `execute` runs, calls pass through normal `PreToolUse` and `PostToolUse` / `PostToolUseFailure` hooks, configured `secret` values are redacted from both results and thrown errors, and calls respect context cancellation (default **60 s** timeout).
- **Visibility & lifetime**: Setting `"on_demand": true` or `"tool_search": { "enabled": true }` marks the plugin's tools as deferred—when global `tools.tool_search.enabled` is active, they stay hidden until discovered via `tool_search` or referenced explicitly in the prompt as `$plugin_<plugin>` or `$plugin_<plugin>__<tool>`. Each enabled plugin with `tools` runs a long-lived `moejs` VM actor (serializing calls across its 256-slot VM queue, persisting `host.storage` to `<MORPH_PLUGIN_DATA>/tools_state.json`, and restarting automatically when plugin config or `entry` changes).

### Background JavaScript service

A native manifest can declare a zero-token supervised background worker under `service`:

```json
{
  "service": { "entry": "service.js" }
}
```

- **Module contract** ([`assets/schema/morph-plugin-service.d.ts`](../assets/schema/morph-plugin-service.d.ts) and [`morph-plugin-service.example.js`](../assets/schema/morph-plugin-service.example.js)):
  - `export async function run(host, signal)`: Receives `host` (`host.config`, `host.fetch`, `host.openWebSocket`, `host.storage` persisted in `<MORPH_PLUGIN_DATA>/service_state.json`, `host.canvas`, `host.crypto`, `host.sleep`, and, for a plugin with the `"orchestration"` capability under the Console runtime, `host.topics`) and `signal` (`{ readonly aborted: boolean }`).
- **Supervision & restart backoff**: Reconciled automatically on Console runtime generation apply, plugin install/enable/update/config/remove actions, and at the start of agent/awareness runs (`morph run`, `morph chat`, daemon/channel tasks). If `run` returns `{ retryAfterMs }`, the supervisor waits that duration (clamped to **100 ms – 1 hour**) before restarting; otherwise (or when `run` throws), it applies bounded exponential backoff (**1 s** doubling to **60 s** cap, resetting after **5 minutes** of clean uptime). Plugins with missing `required` config settings or broken modules do not hot-loop (retried on config change or after 1 minute).
- **Graceful teardown**: Disabling, reconfiguring, updating, or removing the plugin (or shutting down the runtime) cancels pending restart timers, flips `signal.aborted` to `true`, wakes in-flight `host.sleep` and `host.fetch` operations so `finally` blocks can flush state, and closes the `moejs` VM with all timers and WebSockets.

### Roles from agent files

A plugin's agent Markdown files define helper roles (see [Roles](arch/agents.md#roles)), using the same frontmatter format as Claude Code plugins, under `agents/` (a Claude Code manifest can list more paths in `agents`):

```markdown
---
name: auditor
description: "Reviews a finished diff before it merges. Read-only."
tools: Read, Bash
model_profile: fast
---
You review. Change nothing. Report P0 and P1 findings only.
```

| Agent file field | Role mapping |
| --- | --- |
| `name` (defaults to filename) | Role name and ID (lowercased; other characters normalized to `-`). |
| `description` | "Use when" summary used by the agent to pick a role (at most **300 characters**). |
| Markdown body | Role system prompt (at most **20,000 characters**). |
| `tools` | Allowlist of tools the helper may call (comma-separated string or YAML list). Claude Code names translate automatically: `Read` → `read_file`, `Write` → `write_file`, `Edit` / `MultiEdit` → `write_file` and `edit_file`, `Bash` → `bash`, `WebFetch` → `url_fetch`, `WebSearch` → `web_search`, `Task` / `Agent` → `spawn`. Scoped patterns like `Bash(git *)` map to the base tool (`bash`); the argument pattern is ignored. Unknown tool names (`Grep`, `Glob`) remain in the allowlist and match nothing. Omitting `tools` imposes no tool restriction. |
| `model_profile` | Target profile from `llm.profiles`, or an external coding CLI via `coder:<backend>` (e.g. `coder:claude`); see [Assigning a role](arch/agents.md#assigning-a-role). |
| `model`, `disallowedTools`, other keys | Ignored. |

All agent files in a plugin form a single read-only role set with ID `plugin:<plugin name>`, listed on the Console's **Persona** page while the plugin is installed and enabled. Select it there for avatars, sub-agents, and coders, or in `config.yaml`:

```yaml
tools:
  agent_role_set: "plugin:showcase"
```

- **Qualified cross-role-set references (`plugin:<plugin>/<role>`)**: Topic creation (`morph plugins topic create --role plugin:showcase/inspector`, `host.topics.create({ role: "plugin:showcase/inspector", ... })`, `POST /topics`, `POST /tasks`, and `work_thread`) accepts a qualified `<set_id>/<role_id>` role reference regardless of what `avatars.role_set` or `tools.agent_role_set` is globally set to. The topic's avatar takes that role's system prompt, `tools` allowlist, and `model_profile` (including `coder:<backend>` direct-coder profiles). Unknown, malformed, or disabled-plugin role references fail with `400` and never silently fall back to the global role set.
- **Read-only lifecycle**: Loaded directly from the plugin directory on demand; cannot be edited or deleted in the Persona UI (edit the plugin or copy its roles into a custom set). Disabling or removing the plugin removes the set, reverting selections that referenced it back to the default name set.
- **Limits**: Up to **50 agent files** of at most **64 KB** each. Files with invalid YAML frontmatter or duplicate role names are skipped (`morph plugins validate` and install previews report them).
- **Trust**: Role prompts act as system instructions for helpers—review them before activating a plugin's role set, just as you review hooks before installing.

### Jobs a plugin offers

A native manifest can offer up to **20** scheduled job templates under `jobs`:

```json
{
  "jobs": [
    {
      "name": "sweep",
      "title": "Ledger sweep",
      "description": "Looks at the task ledger and tells you what waits for you.",
      "cron": "*/30 * * * *",
      "tz": "Asia/Tokyo",
      "file": "references/sweep-cron.md",
      "enabled": true
    }
  ]
}
```

| Field | Description |
| --- | --- |
| `name` | **Required.** Lowercase letters, digits, `-`, and `_`. Added jobs receive ID `plugin-<plugin>-<name>`. |
| `cron` | **Required.** Standard 5-field cron schedule (minute, hour, day, month, weekday). |
| `content` or `file` | **Required (one of).** Inline prompt string, or relative path inside the plugin to a prompt file (at most **32 KB**). |
| `title`, `description` | Display metadata shown to the owner (`title` defaults to `name`). |
| `tz` | IANA time zone for the schedule (defaults to the host machine's local time zone). |
| `enabled` | Set `false` to add the job disabled by default (useful when the owner must customize the prompt first). |

**Installing a plugin never schedules jobs automatically.** Install previews list offered jobs, and the owner opts in explicitly:

```bash
morph plugins jobs                                                      # list all offered jobs and whether each is added
morph plugins jobs add showcase daily-pulse                             # add an offered job
morph plugins jobs add showcase daily-pulse --chat-id tg:-100123 --cron "0 * * * *" --disabled
```

- **Overrides**: `--chat-id` sets delivery destination (defaults to Console); `--cron`, `--tz`, and `--workspace` override the template's schedule, time zone, or working directory.
- **Agent-assisted setup**: A plugin skill may run `"$MISTERMORPH_BIN" plugins jobs add <plugin> <job>` after obtaining user consent; the shell call goes through normal guard and approval checks.
- **Ownership**: Once added, a job belongs to the owner's job store—plugin updates and plugin removal leave it intact, and adding the same offer twice fails.
- **Validation**: Up to **20** offers per plugin. An invalid `jobs` block is skipped as a whole while the rest of the plugin loads; `morph plugins validate` reports the exact error.

### JavaScript channel plugins

A native manifest can declare a `channel` adapter backed by an ES module executing inside `mistermorph`'s embedded `moejs` (QuickJS) runtime, with no external Node.js dependency:

```json
{
  "channel": {
    "id": "discord",
    "entry": "channel.js",
    "icon": "icon.svg",
    "contact_prefixes": ["discord:", "discord_user:"],
    "max_text_length": 2000,
    "max_file_bytes": 10485760,
    "stream_min_interval_ms": 500,
    "group_trigger_default": "strict",
    "capabilities": ["dm", "group", "files", "typing", "edit", "delete", "stream", "reactions", "approvals"]
  }
}
```

#### Manifest properties

- **`id` and `contact_prefixes`**: Lowercase channel ID and `<protocol>:` contact/chat prefixes (must not collide with built-in channel IDs or contact protocols). Automatically registered with `contacts` and `livesend` while running so `contacts_send`, cron jobs, and heartbeats route through the plugin. The `id` and prefixes of a built-in channel plugin (Bluesky, Discord, X) are refused, for an installed plugin and for a folder given to `plugins channel` alike. A `contacts_send` `chat_id` that names a user (`<id>_user:`) must name the contact it is sent for; on a channel without the `group` capability, where a chat is the conversation with one user, every `chat_id` must.
- **Name**: The channel is shown under the manifest's root `title` (else its `id`).
- **`icon`**: Optional relative path inside the plugin root to an `.svg`, `.png`, or `.webp` icon (at most **64 KiB**; active SVG tags and event attributes are rejected). Shown on the **Settings › Channels** tile (falling back to the puzzle icon). Installed channel plugins appear directly in **Settings › Channels** with an auto-generated configuration drawer and a **Run in Console** toggle (`plugin:<id>` in `console.managed_runtimes`).
- **`max_text_length`**, **`max_file_bytes`**, **`stream_min_interval_ms`**, **`group_trigger_default`**: Channel transport limits, streaming throttle, and default group trigger policy.
- **`capabilities`**: Subset of `dm`, `group`, `files`, `photos`, `voice`, `typing`, `edit`, `delete`, `stream`, `reactions`, `approvals`, `questions`, `mentions`, `posts`, and `webhook`:
  - Declaring `stream` + `edit` enables kernel-side live reply streaming (`FinalOutputStreamer` drives `sendText`, throttled `editText`, and `deleteMessage` retraction on tool calls without passing raw token deltas into JS).
  - Declaring `posts` and exporting `createPost(host, req)` exposes the `channel_post` tool and `<prefix>:timeline` virtual delivery target exclusively to owner conversations and scheduled cron/heartbeat runs.
  - Declaring `files`, `photos`, or `voice` and exporting `sendFile(host, req)` gives the agent the `send_file`, `send_photo`, or `send_voice` tool (each needs `max_file_bytes` and takes files under `file_cache_dir` only). All three call `sendFile`; `req.as` is `"file"`, `"photo"`, or `"voice"` (a module that reads no `as` sends a document). With `as: "photo"`, `req.width` and `req.height` give the picture's size in pixels when the runtime could read it (a PNG, JPEG, or GIF); they are absent otherwise.
  - Declaring `questions` and exporting `sendQuestion(host, req)` gives the agent the `ask_user` tool in direct messages with a person (never in groups, public mentions, or for a bot sender). See [Questions](#questions).
  - Declaring `webhook` and exporting `onWebhook(host, req)` gives the channel an HTTP address the messaging service can call, and makes `run(host)` optional (see [Inbound webhooks](#inbound-webhooks)).
- **`login`**: Optional interactive sign-in for services whose credentials are not typed but obtained by scanning a QR code or entering a code (see [Interactive sign-in](#interactive-sign-in-channellogin)).

#### Inbound events

`host.deliver(event)` hands over one message. Besides the chat, message, and sender IDs:

- **`senderUsername`**: The sender's username on the service, with or without `@`. The sender is recorded as the contact `<user prefix>:<senderId>`. A contact the owner wrote beforehand as `<user prefix>:@<username>` (lower case) is taken for the sender the first time they write, provided no contact has their ID yet: it records the ID (`plugin_user_id`) and keeps its kind, nickname, and owner mark. From then on only that ID matches it, so a username that changes hands does not reach another person's contact. A contact with the sender's ID always wins over one with their username.
- **`senderIsBot`**: Records the sender as an agent contact instead of a human one, and keeps `ask_user` away from it.
- **`senderIsOwner`**: Marks a direct message as the owner's. The runtime already does so when `senderId` is listed in the plugin's `owner_user_ids` setting; a channel sets this when its owners are written in another form than `senderId` (Bluesky handles, which the module resolves to DIDs). It is ignored in groups and public mentions.
- **`media[].kind`**: `"image"` attachments (and any download with an `image/*` type, such as a `.webp` sticker) are given to the model as pictures. `"voice"` and `"audio"` attachments are saved as files and, when `llm.routes.transcription` is configured, transcribed: the transcript is added to the message, so a voice message with no text is answered too. Without that route a warning is logged once and the message carries the attached file alone. `"file"` (the default) is saved and its path given to the agent.

A text message that arrives while a run of the same conversation is working steers that run. A message with attachments is queued as a turn of its own, so the attachments are not lost.

#### Questions

With the `questions` capability and `sendQuestion`, an `ask_user` call reaches the module as `sendQuestion(host, { chatId, replyTo, questionId, text, choicesOnly, options: [{ index, label, description }] })`: send the text with a button per option, and return `{ messageId }`.

- **A button press**: call `await host.deliverQuestion({ questionId, optionIndex, userId, chatId })`. It resolves to `{ answered }`: `false` when the question is closed (answered, expired, or its run ended), has no such option, or was asked in another chat than `chatId`. Show "This question is closed." for a stale button.
- **A typed answer**: a message in the same direct message answers an open question, unless `choicesOnly` is set.
- **Settling**: when the question closes, `updateQuestion(host, { chatId, messageId, questionId, answered, selectedIndex, answerText, outcome })` is called, if exported: take the buttons away and show `outcome` ("Answer: ..." or "No answer."). Without it, a channel with `edit` gets `editText` with the question's text followed by the outcome.

#### `host` runtime API

Every exported hook `(host, req)` receives `host`:

| Surface | Provided APIs |
| --- | --- |
| Config & runtime | `host.config` (resolved plugin config with decrypted `secret` fields and `env` fallbacks), `host.channel`, `host.sleep(ms)`, `setTimeout` / `setInterval`, and secret-redacted `console.*`. |
| HTTP, media & WebSockets | `host.fetch(url, init)` (`{ ok, status, headers, text, json() }`), `host.downloadToCache(url, init)` (streams remote media directly into `file_cache_dir` and returns its `sha256` and `md5` in lowercase hex), `host.uploadMultipart(url, init)` (streams cached local files as multipart uploads), `host.uploadFile(url, init)` (streams one cached local file as the raw request body), and `host.openWebSocket(url, init)` (`protocol`, `send`, `sendBinary`, `close`, `nextFrame`, and `for await (const frame of ws)`). |
| State & crypto | `host.storage` (`get`, `set`, `delete`, `all` persisted atomically in `<MORPH_PLUGIN_DATA>/channel_state.json`), `host.canvas` (`readState()`, `writeState(value)` atomic bridge to `<MORPH_PLUGIN_DATA>/state.json` up to **1 MB**), and `host.crypto` (digests, HMAC, gzip, AES, Ed25519, and X25519; see [`host.crypto`](#hostcrypto)). |
| Lifecycle & inbound delivery | `host.setStatus({ state, account, detail, extra })`, `host.deliver(inboundEvent)`, `host.deliverApproval({ approvalId, userId, chatId, approved })`, and `host.deliverQuestion({ questionId, optionIndex, userId, chatId })` (resolves to `{ answered }`). |

An approval is decided only by the sender of the message its task came from: `host.deliverApproval` rejects, and leaves the approval open, when `userId` is not that sender's `senderId` (or is missing), or when `chatId` names another chat. The same holds for a typed `/approve <id>` or `/deny <id>`.

Transport details:

- **WebSocket close and end**: `await ws.close(code, reason)` settles when the close handshake is over and the connection is gone, also when the server never answered it; await it before opening the next connection when a service allows one at a time. Frames that arrived before a connection ended are still returned by `ws.nextFrame()`, in order, and `{ done: true }` follows the last of them.
- **WebSocket subprotocols**: `host.openWebSocket(url, { headers, protocols: ["Mixin-Blaze-1"] })` offers the listed subprotocols in `Sec-WebSocket-Protocol`; `ws.protocol` is the one the server chose (`""` when none).
- **Binary frames**: Binary frames are never converted to text. `await ws.nextFrame()` returns `{ done: false, binary: false, data }` for a text frame, `{ done: false, binary: true, dataBase64 }` for a binary frame, and `{ done: true }` once the connection is closed. `for await (const frame of ws)` still yields a `string` for a text frame and yields `{ binary: true, dataBase64 }` for a binary frame. `dataBase64` is standard padded base64. `init.binaryFrames: "object"` names this shape; it is also the default, and the only one.
- **Sending binary**: `await ws.sendBinary(dataBase64)` writes one binary frame from standard or URL-safe base64 (padded or not) and rejects on anything else; `ws.send(data)` still writes a text frame (strings as-is, other values as JSON).
- **Raw uploads**: `host.uploadFile(url, { method, headers, filePath, contentType, timeoutMs })` sends the file as the whole request body (no `multipart/form-data`), streamed from disk with `Content-Length` set to the file size. `method` defaults to `POST` (pass `"PUT"` for pre-signed S3 or Slack upload URLs); `Content-Type` is `contentType`, else a `Content-Type` in `headers`, else `application/octet-stream`. `filePath` follows the same rules as `uploadMultipart`: a regular file inside `file_cache_dir` (symlinks are resolved first) within the channel's `max_file_bytes`. It resolves to `{ ok, status, headers, text, json() }` like `host.fetch`; a response body over 8 MiB rejects.
- **Download integrity**: `host.downloadToCache(url, { expectedSha256, expectedMd5 })` compares the given hex digests (either case) with the downloaded bytes; on a mismatch the file is deleted and the call rejects with a `sha256 mismatch` / `md5 mismatch` error. A value that is not 64 (SHA-256) or 32 (MD5) hex characters rejects before anything is fetched, and so does one that is given but empty, blank, or `null`: only a field left out (or `undefined`) asks for no check.

#### `host.crypto`

Every embedded module gets `host.crypto`. Its methods return at once and throw an `Error` on input they cannot use (a key of the wrong size, text that is not base64, a failed check); none returns a partial result. Bytes go in as a `CryptoInput`: a string stands for its UTF-8 bytes, and `{ base64: "..." }` for the bytes it encodes. Base64 arguments may be standard or URL-safe, with correct padding or with none (wrong padding, such as `QQ=`, is rejected); results are standard base64 with padding unless noted.

| Methods | What they do |
| --- | --- |
| `sha256Base64URL(text)`, `randomHex(bytes?)` | SHA-256 of a text as unpadded base64url; random bytes as hex (16 by default). |
| `sha256Hex(data)`, `md5Hex(data)` | Digests as lower-case hex. |
| `hmacSha256Hex(key, data)`, `hmacSha256Base64(key, data)` | HMAC-SHA256 as hex, or as padded standard base64 (the form of webhook headers such as `X-Line-Signature`). |
| `gzipBase64(data)`, `gunzipBase64(base64, maxBytes?)`, `gunzipText(base64, maxBytes?)` | Gzip up to **8 MB**; gunzip to base64 or to UTF-8 text. Decompression throws when the output passes `maxBytes` (default and ceiling **8 MB**), so a small frame cannot exhaust memory. |
| `aesEncryptBase64(req)`, `aesDecryptBase64(req)` | AES over up to **8 MB** in memory; decryption also throws when the plaintext passes **8 MB**. `req` is `{ algorithm, keyBase64, ivBase64?, aadBase64?, data }` with `algorithm` one of `aes-128-ecb`, `aes-256-ecb`, `aes-128-cbc`, `aes-256-cbc`, `aes-128-gcm`, `aes-256-gcm`. |
| `aesEncryptCacheFile(req)`, `aesDecryptCacheFile(req)` | Channel modules only: AES from one `file_cache_dir` file into a new one, streamed. `req` is `{ algorithm, keyBase64, ivBase64?, aadBase64?, inputPath, fileName? }`; resolves to `{ path, fileName, size, md5Hex, sha256Hex }`. |
| `ed25519SignBase64({ privateKeyBase64, data, urlSafe? })` | Ed25519 signature from a 32-byte seed or 64-byte private key; `urlSafe: true` returns unpadded base64url, ready for an EdDSA JWT. |
| `ed25519PrivateToX25519Base64(privateKeyBase64)`, `ed25519PublicToX25519Base64(publicKeyBase64)`, `x25519SharedKeyBase64({ privateKeyBase64, publicKeyBase64 })` | Ed25519-to-X25519 key conversion (a point off the curve or of low order throws) and the 32-byte X25519 shared secret. |

AES rules:

- ECB and CBC pad with PKCS#7. ECB takes no `ivBase64`; `aadBase64` is for GCM only. A GCM result ends with its 16-byte tag.
- Only GCM detects a wrong key or changed data. ECB and CBC decryption fails only on a length that is not whole blocks or on bad padding, so it can return wrong bytes without an error.
- Buffers: when `ivBase64` is left out, CBC and GCM make a random IV and put it **before** the ciphertext (16 bytes for CBC, 12 for GCM), and decryption reads it from there. When `ivBase64` is given, the result is the ciphertext alone and decryption needs the same IV.
- Cache files: the methods return promises and need `file_cache_dir`. `inputPath` must resolve, symlinks included, to a file inside `file_cache_dir` no larger than the channel's `max_file_bytes`. The output is a new `0600` file in `<file_cache_dir>/<channel_id>/` named with a random hex prefix and the sanitized `fileName` (the input's name by default), and `path` is absolute even when `file_cache_dir` is relative. A `<channel_id>` folder that is a symlink out of `file_cache_dir` is refused. `size` and the digests are of that file. A failed call leaves no file.
- ECB and CBC cache files hold the same bytes `aesEncryptBase64` would return. GCM cache files use a chunked format of their own, read only by `aesDecryptCacheFile`: the 12-byte nonce, then records of a 4-byte big-endian length and the ciphertext with tag for up to 64 KiB of plaintext each. Each record is sealed with its number and a last-record flag, so a changed, reordered, or cut-short file is rejected.

```js
// Verify a webhook signature, then decrypt a downloaded attachment without loading it into JS.
const ok = host.crypto.hmacSha256Base64(host.config.channel_secret, rawBody) === signatureHeader;
const media = await host.downloadToCache(url, { fileName: "photo.jpg" });
const plain = await host.crypto.aesDecryptCacheFile({
  algorithm: "aes-128-ecb",
  keyBase64: aesKey,
  inputPath: media.path,
});
```

#### Exported ES module hooks

- **Required**:
  - `run(host)`: Main receive loop; may return `{ retryAfterMs }` for custom reconnect backoff. A channel that declares `webhook` and exports `onWebhook` may leave it out.
  - `sendText(host, req)`: Outbound text sender (required unless `mentions`-only with `replyMention`).
- **Optional**: `editText`, `deleteMessage`, `sendFile`, `sendTyping`, `addReaction`, `fetchMedia`, `replyMention`, `sendProactive`, `notifyTargets`, `sendApproval`, `updateApproval`, `sendQuestion`, `updateQuestion`, `createPost`, and `onWebhook`.
- **Optional, for an interactive sign-in**: `loginStart`, `loginPoll`, and `loginLogout` (see below).

#### Inbound webhooks

A service that delivers messages by calling an HTTP address (rather than over a connection the module opens) reaches a channel that declares the `webhook` capability and exports `onWebhook(host, req)`:

- **Address**: `/webhooks/channel/<channel id>` and every path below it (`/webhooks/channel/<channel id>/events`), with any HTTP method. Two servers answer it:
  - The Console, for a channel it runs (**Run in Console**), under the Console's base path. The route takes no Console session or password: the sender is the messaging service.
  - `morph plugins channel <plugin> --webhook-listen 127.0.0.1:8788`, for a channel run on its own. The `--server-listen` `/runtime` server does not serve webhooks.
- **Request** (`req`): `method`; `path` (what follows the channel id: `""` or `"/events"`); `query` (the raw query string, without `?`); `headers` (lower-case names; a header sent more than once has its values joined with `", "`; `host` is included); `body` (the body as UTF-8 text); `bodyBase64` (the body's exact bytes in standard base64).
- **Response**: `onWebhook` returns `{ status?, headers?, body? }` or nothing.
  - `status` defaults to `200` and must be between `200` and `599`.
  - `body` is a string. Left out, it is `{}` for a `2xx` status and empty for any other; `204` and `304` never send one.
  - Without a `content-type` in `headers`, a body that parses as JSON is sent as `application/json` and any other as `text/plain; charset=utf-8`. `content-length`, `transfer-encoding`, and `connection` in `headers` are ignored.
- **Limits and errors**:
  - `404`: no running channel has that id, or the channel does not declare `webhook` or does not export `onWebhook`. The address exists only while the channel runs.
  - `413`: the request body is larger than **1 MiB**; `onWebhook` is not called.
  - `500` (plain text, without the error's message, which is logged): `onWebhook` threw, returned something that is not a response, or took longer than **30 seconds**.
- **Verifying the sender is the module's job.** Anyone who can reach the address can call it, so `onWebhook` must check the service's signature (usually an HMAC or a public-key signature over the raw body: use `bodyBase64`, not `body`) before it believes the request, and answer `401` otherwise. `host.crypto` offers HMAC-SHA256 (`hmacSha256Hex`, `hmacSha256Base64`) and digests (see [`host.crypto`](#hostcrypto)); any other primitive, such as verifying a public-key signature, is the module's own JavaScript.
- **Delivering**: `onWebhook` calls `host.deliver(event)` for a message the request carries, exactly as `run` would; an `interactionToken` on the event comes back in `sendText`'s request.
- **Webhook-only channels**: without an exported `run`, the runtime reports the channel `online` once the module is loaded and keeps it up until it is stopped. With `run`, both work side by side and `run` is supervised as usual.

```js
export async function onWebhook(host, req) {
  if (!signatureIsValid(host.config.signing_secret, req.headers["x-signature"], req.bodyBase64)) {
    return { status: 401, body: "bad signature" };
  }
  const event = JSON.parse(req.body);
  await host.deliver({ chatId: event.chat, messageId: event.id, senderId: event.from, text: event.text });
  // Returning nothing answers 200 with {}.
}
```

#### Interactive sign-in (`channel.login`)

A channel whose service hands out its token after a QR scan, a verification code, or a device-code page declares a `login` object and exports up to three more functions. Settings and the CLI then run the sign-in for it: no per-channel endpoint or Console panel is needed.

```json
{
  "channel": {
    "id": "qr_chat",
    "entry": "channel.js",
    "login": {
      "mode": "qr",
      "secret_key": "bot_token",
      "account_key": "account",
      "title": "Sign in to QR Chat",
      "description": "Scan the code with the QR Chat app."
    }
  },
  "config": [
    { "key": "bot_token", "type": "secret" },
    { "key": "account", "type": "string" }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `mode` | Required. `"qr"` draws a QR code from the `qrText` that `loginStart` returns (from its `authUrl` when there is no `qrText`); `"code"` shows its `authUrl` and `userCode`. |
| `secret_key` | Optional. The key of a `secret` field in `config`. The channel counts as signed in while it is set; a confirmed sign-in must return it, and sign-out clears it. |
| `account_key` | Optional. The key of a `string` field in `config`. Shown as the bound account, filled from the `account` a confirmed sign-in returns (unless the sign-in sets it in `values`), and unset on sign-out. |
| `title`, `description` | Optional guidance shown above the sign-in (at most 80 and 400 characters). |

An invalid `login` (missing or unknown `mode`, a key that is not a `config` field of the right type, text that is too long) is a channel problem: the channel does not load, and `morph plugins validate` says why.

The module exports:

- **`loginStart(host)`** returns `{ state?, qrText?, authUrl?, userCode?, message?, expiresInSec? }`. `qr` mode needs `qrText` or `authUrl`; `code` mode needs `authUrl` or `userCode`. `authUrl` must be an `http(s)` address. `expiresInSec` defaults to, and is capped at, **600** (ten minutes).
- **`loginPoll(host, { state, verifyCode? })`** returns `{ status, state?, message?, account?, values?, secrets? }` with `status` one of `wait`, `scanned`, `need_code`, `confirmed`, `expired`, `error`. It is called about every two seconds until it returns `confirmed`, `expired`, or `error`, and may itself wait on the service (a long poll): a call is stopped after 60 seconds, and should answer within about 15 seconds so that it also works when the Console forwards it to another agent (forwarded calls time out after 20 seconds). After `need_code` the next call carries the code the person typed as `verifyCode`. A returned `state` (a JSON object, at most 64 KiB) replaces the one kept so far. Any other status ends the sign-in as an error. A login function that throws (or whose `host.fetch` fails) fails the call with the error's message; before that message reaches the browser or the terminal, the plugin's secret settings, every string of the `state` the call was given, and the verification code are replaced by `[REDACTED]`, also where they stand URL-encoded inside an address. The same holds for the reason a confirmed sign-in is refused, and for what the functions return to be shown: the `message` and `account` of a `loginPoll` at every status (a module that catches a failed call and returns its words as the `message` of an `error` shows no more than one that throws), and the `message`, `qrText`, `authUrl` and `userCode` of a `loginStart`, which is given no state, so that only the plugin's secret settings are taken out of them. The secrets a `confirmed` result hands over are taken out of its `message` and `account` as well. Numbers in `state` are not replaced: keep a ticket that must stay private as a string, and keep what the person is meant to read (the account's name) out of `state`, since a string held there is replaced wherever it is shown.
- **`loginLogout(host)`** (optional) signs out at the service before the credentials are cleared; `host.config` still holds them. Its failure is logged and the credentials are cleared all the same.

Each call runs in a short-lived host of its own, not on the running channel, with the plugin's saved settings in `host.config`, plus `host.fetch`, `host.crypto`, and a `host.storage` that is the login's own (`<MORPH_PLUGIN_DATA>/channel_login_state.json`), separate from the running channel's `channel_state.json`. Nothing survives between calls except `state`.

When `loginPoll` returns `confirmed`:

- Every key in `values` must be a declared `config` field that is not a secret, and every key in `secrets` a declared `secret` field; with `secret_key` declared, `secrets` must hold a non-empty value for it. A secret that is a reference (`${...}`) is refused. Any violation refuses the whole sign-in: nothing is saved and the sign-in ends (the service-side confirmation is lost, so the person starts again).
- `values` and `secrets` are saved in one change, exactly as **Settings** saves a plugin's configuration: secrets go to the system keyring (falling back to the `0600` config file where there is none).
- Supervised runtimes are reloaded, so a channel that runs in Console restarts with the new credentials.

The sign-in is offered in three places:

- **Console**: a sign-in panel appears above the plugin's settings in **Settings › Channels** (the channel's drawer) and **Settings › Plugins** (the plugin's pane). Signed out it shows **Scan QR code** / **Sign in**; during a sign-in the QR code or the link and code, the live status, and a verification-code field when the service asks for one; signed in the bound account with **Rebind** and **Sign out**.
- **HTTP** (authenticated like the other plugin routes, and proxied to other agents the same way):
  - `POST /settings/plugins/login/start` `{ "name" }` → `{ "ok", "session_id", "mode", "qr_text"?, "auth_url"?, "user_code"?, "message"?, "expires_in_sec" }`
  - `POST /settings/plugins/login/poll` `{ "name", "session_id", "verify_code"? }` → `{ "ok", "status", "done", "connected", "account"?, "message"? }`
  - `POST /settings/plugins/login/logout` `{ "name" }` → `{ "ok": true }`

  The login's `state` is kept in the server's memory under `session_id` and is never sent; a confirmed sign-in's `values` and `secrets` are saved by the server and are not in the answer. A session lasts as long as `expires_in_sec`, a plugin has one at a time (a new start replaces it), at most 64 are kept (the oldest makes room), and a restart ends them. Polling a session that is gone answers `410`. `GET /settings/plugins` lists the declaration as `channel.login` (`mode`, `account_key`, `secret_key`, `title`, `description`).
- **CLI**: `morph plugins login <plugin-name | channel-id>` prints the link, the code, or the QR code's text, polls until the sign-in ends, asks for the verification code on standard input when the service wants one, and saves the credentials. The sign-in ends when `expiresInSec` has passed: no `loginPoll` is made after it, and a code typed after it is not sent. It exits with `1` when the sign-in expires or fails. `--logout` runs `loginLogout` and clears the credentials. With `plugins.enabled: false` a sign-in is refused, as in the Console, while `--logout` still clears the credentials. The plugin must be installed (a sign-in saves settings).

#### Running and testing a channel plugin

```bash
# Run a built-in channel plugin by channel ID or plugin name:
DISCORD_BOT_TOKEN="..." morph plugins channel discord
morph plugins channel x

# Validate and test a local channel plugin folder during development:
morph plugins validate ./my-channel-plugin
morph plugins channel ./my-channel-plugin --set bot_token="..."

# Serve the channel's webhook at http://127.0.0.1:8788/webhooks/channel/<channel id>:
morph plugins channel ./my-channel-plugin --webhook-listen 127.0.0.1:8788
```

The interface is written down as a TypeScript declaration file, [`assets/schema/morph-plugin-channel.d.ts`](../assets/schema/morph-plugin-channel.d.ts): every function the runtime calls with its request and result, the events a module hands to `host.deliver`, and the channel's `host`, each with what it is for. [`assets/schema/morph-plugin-channel.example.js`](../assets/schema/morph-plugin-channel.example.js) beside it is a module to start from, against a made-up HTTP service; it shows how a module names the declaration file so that an editor checks it.

Complete reference implementations live in `internal/plugins/builtin/channel-bluesky` (`bluesky`), `internal/plugins/builtin/channel-discord` (`discord`), `internal/plugins/builtin/channel-mixin` (`mixin`), `internal/plugins/builtin/channel-line` (`line`, a webhook channel), `internal/plugins/builtin/channel-lark` (`lark`), `internal/plugins/builtin/channel-slack` (`slack`), `internal/plugins/builtin/channel-telegram` (`telegram`), `internal/plugins/builtin/channel-wechat` (`wechat`, with a QR `channel.login`), `internal/plugins/builtin/channel-whatsapp` (`whatsapp`), and `internal/plugins/builtin/channel-x` (`x`). `internal/plugins/builtin/channel-wecom` (`wecom`) is not one of them: it is a transport for its own Go host and uses none of the message path described here, and its channel id and contact prefixes (`wecom:`, `wecom_user:`) are reserved for it.

### Checking a plugin

```bash
morph plugins validate ./my-plugin        # exits 1 when any problem is found
morph plugins validate ./my-plugin --json
```

`validate` parses a directory using the installer's rules, prints what the plugin provides, and neither installs nor runs anything.

- **Problems** (exit code `1`—items an install would fail on or skip silently):
  - Unreadable or invalid manifest, `files` list, or hooks file.
  - Invalid `canvas`, `config`, `jobs`, or `memory` block, or a job template the job store would reject.
  - An MCP server that is left out (bad name, unsupported transport, no command or URL), or one that names a `${config:<key>}` setting `config` does not declare.
  - Skipped agent files, or a `SKILL.md` with invalid YAML frontmatter (which would otherwise load without a description—quote values containing `: `).
  - A hook `matcher` that is not a valid regular expression (whose commands would never fire).
  - A hook command referencing a path under `${MORPH_PLUGIN_ROOT}` that does not exist.
- **Notes** (exit code `0`): Skills or agents missing a description, unmapped tool names in an agent's `tools` list, and Claude Code sections this runtime ignores.

### A page in the Console

A native manifest (`.morph-plugin/plugin.json`) can claim one native or HTML page under `canvas`, rendered beside a Console conversation, as a top-level workbench page in the Console navigation, or in a standalone preview dialog. Plugins with only `.claude-plugin/plugin.json` cannot claim a page, and plugin folders are never auto-scanned without a `canvas` declaration.

```json
"canvas": {
  "entry": "canvas/index.html",
  "surface": "both",
  "instructions": "ask {id}: tell the person in two sentences what the article with that id is about.",
  "actions": [
    {
      "name": "mark_read",
      "confirm": false,
      "command": "bash \"${MORPH_PLUGIN_ROOT}/hooks/list.sh\" read",
      "schema": { "type": "object", "required": ["id"], "properties": { "id": { "type": "string" } } }
    },
    { "name": "ask", "confirm": false, "schema": { "type": "object", "required": ["id"] } }
  ]
}
```

#### Native pages and WebView

[`showcase`](../plugins/showcase) uses a native page. A minimal declaration looks like this.

```json
{
  "schema_version": 2,
  "name": "showcase",
  "canvas": {
    "type": "native",
    "entry": "canvas/Page.tsx",
    "surface": "both"
  }
}
```

Ship the TSX entry in the plugin's `files` list when present. A native page is a
standalone module that calls `mount`. It can import `nsh`, `nsh/base` and `morph/ui`. Relative
imports, dynamic imports and plugin build scripts are unsupported. The page
does not depend on the Console source tree or a per-plugin client registration.

```tsx
import { host, mount, signal, Text } from "nsh";
import { Card } from "morph/ui";

const title = signal("");
host.on("canvas.message", (raw) => {
  if (typeof raw !== "string") return;
  const message = JSON.parse(raw);
  if (message.type === "init" || message.type === "state") {
    title.set(message.state?.title ?? "Hello");
  }
});
mount(() => (
  <Card class="p-4">
    <Text class="text-foreground text-(--text-lg)">{title()}</Text>
  </Card>
));
host.post("canvas.message", JSON.stringify({ type: "ready" }));
```

##### Components and appearance

A native TSX page can adopt as much or as little of the Console's UI kit and theme as it wants:

1. **Pure `nsh` / `nsh/base` (custom look, no Morph theme)**: Omit `morph/ui` completely. The compiler links no theme helper, so the child `nsh` runtime starts clean and you control every style or call `setTheme(...)` / `setColorScheme(...)` yourself.
2. **Morph theme and font scale on your own `nsh` / `nsh/base` controls**: Write `import "morph/ui";` for its side effects (or `import { theme, token } from "morph/ui";`) and post `{"type":"ready"}`. The module applies the active Console palette, light/dark scheme, and font-size level (1–5) from `init` and updates live on `appearance` messages while you build controls directly from `nsh` and `nsh/base` (`Switch`, `Slider`, `ToggleGroup`, `Collapsible`, `TextView`, etc.).
3. **Themed `morph/ui` controls (freely mixed with `nsh` / `nsh/base`)**: Use named imports from `morph/ui` alongside any `nsh` or `nsh/base` primitives. The compiler links the module into the page; the controls run inside the plugin view and need no extra permissions.

See the [type declarations](../assets/schema/morph-plugin-ui.d.ts), the [starter module](../assets/schema/morph-plugin-ui.example.tsx), and the [full Showcase playground](../plugins/showcase/canvas/Page.tsx).

| Export | Main props |
| --- | --- |
| `Button` | `label`, `onPress`, `disabled`, `variant` (primary, outlined, plain or danger) |
| `Input` | `value`, `placeholder`, `onChange={({ value }) => …}`, `onSubmit`, `readonly`, `maxLength` |
| `Card` | `children` and optional layout classes |
| `Tabs` | `items` with `id` and `label`, selected `value`, `onChange(id)` |
| `Checkbox` | `label`, `checked`, `disabled`, `onChange(checked)` |
| `Progress` | `value` from 0 to 1 |
| `Empty` | `title` |

All controls accept `class` and `testID`. Each client supplies its own active
theme and font-size settings; older hosts without appearance support omit
`appearance`.

When `morph/ui` is imported, use semantic colors like `bg-card`, `text-foreground`,
`text-muted-foreground`, `border-line` and `bg-primary`, and `text-(--text-sm)` or
`text-(--text-xl)` for text that follows the selected font size. See the
[token names](../web/console-nsh/theme.json) for sizes, line heights, radii
and colors. For computed styles, the reactive `token("primary")` reads the
current palette and `token("text-sm")` returns a scaled size such as `"14px"`.
`theme()` returns `{ id, scheme, fontLevel, fontScale, bottomInset, cssVars }`
(`bottomInset` is the non-negative pixel clearance needed at the bottom of
scrollable content when floating mobile navigation overlays the page, `0`
otherwise; `token("bottom-inset")` and `--morph-bottom-inset` expose `<N>px`).
Read these functions in a reactive expression; before `init`, `theme()` returns
`null` and `token()` returns `undefined`.

##### HTML WebView appearance and theme

HTML Canvas pages (`"type": "html"`, the default) receive the same `appearance`
payload on `init` (after posting `{"type":"ready"}`) and live `{"type":"appearance","appearance":{…}}`
events whenever the user switches the Console theme or font size, without
reloading the WebView.

In addition, the host pre-load script mirrors the active appearance onto `:root`
(`<html>`) automatically:

- **Attributes and native form scheme**: `data-scheme="light|dark"`, `data-theme="<id>"`, `data-font-level="<1..5>"`, and `style.colorScheme = "light" | "dark"` (so scrollbars, inputs, and `<select>` controls match the Console's light or dark theme even when the OS or browser differs).
- **Scoped CSS custom properties**: `--morph-font-scale`, `--morph-bottom-inset` (`<N>px` bottom scroll clearance for floating mobile navigation, `0px` when none), and `--morph-<token>` for every active token in [`theme.json`](../web/console-nsh/theme.json) (for example `--morph-background`, `--morph-foreground`, `--morph-card`, `--morph-primary`, `--morph-muted`, `--morph-line`, `--morph-text-sm`). Because every variable is prefixed with `--morph-`, a plugin's own `--bg`, `--card`, or `--line` variables are never overwritten.

An HTML page can either keep its own palette while honoring the Console's light/dark mode:

```css
:root { --bg: #f5f4f1; --ink: #1f1e1c; }
@media (prefers-color-scheme: dark) {
  :root:not([data-scheme="light"]) { --bg: #1b1b1d; --ink: #ececec; }
}
:root[data-scheme="dark"] { --bg: #1b1b1d; --ink: #ececec; }
```

or adopt Morph's live theme tokens directly with fallback defaults:

```css
body {
  background: var(--morph-background, #f3f7fb);
  color: var(--morph-foreground, #17182b);
  font-size: var(--morph-text-sm, 14px);
}
```

Standalone-capable HTML Canvas pages (`"surface": "nav"` or `"both"`) extend full height behind the floating mobile bottom navigation capsule; add `calc(<padding> + var(--morph-bottom-inset, 0px))` to the bottom padding of your scrollable container (and any bottom-pinned bar or modal) so the last controls scroll completely clear of the capsule while desktop and chat-docked layouts (`0px`) stay unchanged.

##### Compiler and runtime

The desktop build includes the compiler beside the backend. For a
standalone server, download the compiler for the same release as `morph`.
Each archive has a matching `.sha256` file.

| Server | Compiler archive |
| --- | --- |
| Linux | `morph-plugin-compiler_<version>_linux_<arch>.tar.gz` (amd64 or arm64) |
| macOS | `morph-plugin-compiler_<version>_darwin_arm64.tar.gz` |
| Windows | `morph-plugin-compiler_<version>_windows_<arch>.zip` (amd64 or arm64) |

Use the version without the leading `v`. Windows archives appear after the
manual Windows signing workflow runs. Verify the archive checksum, extract it
and place the executable next to `morph`, or set `MISTER_MORPH_PLUGIN_COMPILER`
to its absolute path. To build it locally, run `cargo build --release --locked`
in `cmd/morph-plugin-compiler`.

When the compiler is present, installation compiles the single entry from
stdin. The server keeps one cached JS module per plugin. Opening the page
checks the source digest, runtime version and compiler file metadata. Editing
a linked plugin and reopening it recompiles the page. A server without the
compiler can still install the plugin and use its other features.

A supporting client requests `GET /settings/plugins/canvas?name=showcase&native=0.10.1`.
For a matching target, the response includes `runtime` and `module` (JS source).
No plugin bytecode is loaded. Each page gets a separate child view and engine.
The host grants only `canvas.message`. Both directions use the same JSON strings
as HTML Canvas, with the same action checks and confirmations. The client
expects the page to send `ready` within ten seconds.

The same entry runs on Linux (GTK), macOS and Windows (GPUI), Android
(NshView), iOS (Surface) and the web. The browser runs the compiled module
in a separate player inside an iframe with only `allow-scripts`. The Console
passes its packaged runtime and the module through a private MessageChannel.
The frame gets no Console host object. This isolates the page from the parent
DOM and storage but does not impose a separate CPU or memory quota.

Build the web site with `web/console-nsh/scripts/build-web.sh` to include the
runtime asset list. Web and mobile clients use the compiler on the connected
server. Clients without a matching runtime report the page as unsupported.
Native pages have no HTML fallback.

#### Manifest `canvas` fields

- **`entry`** is the required path to one page inside the plugin folder, at most 1 MB.
- **`type`** selects `html` (default, sandboxed WebView, `.html` or `.htm`) or `native` (requires `schema_version: 2` and a `.tsx` entry).
- **Title**: The tab, navigation item, and dialog are titled with the manifest's root `title` (else the plugin's name).
- **`surface`**: `"topic"` (default), `"nav"`, or `"both"`. Controls where the Console offers the page:
  - `"topic"`: Per-conversation Canvas sidebar tab and composer `+` › **Plugins** picker only.
  - `"nav"`: Standalone top-level navigation page at `/e/:endpoint/plugins/<plugin>`, listed in the Console navigation's **Plugins** group (see [Where a workbench plugin shows in the navigation](#where-a-workbench-plugin-shows-in-the-navigation)) with the plugin's logo (or its monogram) and display title; excluded from per-topic Canvas tabs.
  - `"both"`: Offered both as a top-level navigation page and as a per-conversation Canvas tab.
- **`start_expanded`**: Boolean (default `false`). Opens the page expanded over the full conversation column rather than in the side pane. Applies only on initial open (not when switching tabs, re-requesting an already-open page, or jumping conversations via `open_session`), and the tab-bar button restores the sidebar. On narrow windows (**980 points or less**) and phones, pages always open as a full-width sheet. While expanded, the chat composer is hidden—reserve this for immersive views.
- **`media`**: Up to **8** external origins permitted for `<audio>` and `<video>` playback; see [Audio and video from elsewhere](#audio-and-video-from-elsewhere). Without it, only embedded `data:`/`blob:` media can play.
- **`actions`**: Up to **32** named operations the page may invoke. Read-only pages omit `actions` (e.g., `plugins/achievements` declares only `entry`). Each action accepts:
  - `name`: Lowercase identifier (`[a-z][a-z0-9_]*`).
  - `schema`: Optional JSON Schema validating `args` (if omitted, any JSON object is accepted).
  - `confirm`: Boolean (default `true`—prompts the user before running).
  - `command`: Optional shell command executed directly without starting an LLM turn (mutually exclusive with `entry`).
  - `entry` and `export`: Optional relative `.js`/`.mjs` module and exported function name (default `"onAction"`, falling back to the action's `name`) executed in-process via `moejs` without `bash` or an LLM turn (mutually exclusive with `command`; declaring both sets `canvas_problem`).
  - `timeout`: Command or JS module timeout in seconds (default **30**, maximum **120**).
- **`instructions`**: Prompt guidance (at most **8 KB**) telling the agent how to handle task-backed actions (actions with neither a `command` nor an `entry`).
- **Root `capabilities`**: Host bridges such as `"voice"` and `"workspace"` belong at the manifest root under `"capabilities"`.

If a `canvas` block is invalid (path outside plugin root, missing file or wrong extension, unknown capability, malformed action), the rest of the plugin still loads without a page and **Settings › Plugins** displays the reason.

#### State synchronization (`state.json`)

The page's data model lives in `<MORPH_PLUGIN_DATA>/state.json` (at most **1 MB (`1024 KB`)**). The Console sends its contents on initial load and pushes live updates whenever the file changes while the page stays open. Three writers can update `state.json`:

1. **Plugin hooks** automatically during conversation events (no LLM call required).
2. **Action `command` scripts** synchronously when triggered from the page.
3. **Action chat tasks** when the agent writes findings back for the UI.

Before `<MORPH_PLUGIN_DATA>/state.json` exists, the Console serves an optional seed `state.json` located beside `entry` (e.g. `canvas/state.json`). Always write `state.json` atomically (write to a temporary file in the same directory, then rename) so readers never observe partial JSON. Inside any embedded `moejs` module (`hooks`, `tools`, `service`, `channel`, `memory`, or Canvas JS actions), use `await host.canvas.readState()` (which falls back to the seed `state.json` or `null`) and `await host.canvas.writeState(value)` (which enforces the **1 MB** limit, writes atomically, and returns `{ revision }`); the Console's open Canvas session polls `state_revision` and updates the page automatically when the revision changes.

#### Actions

When the page triggers a declared action with `args` (and an optional string or number `req_id`), the Console validates the action name, prompts for confirmation unless `confirm: false`, and forwards the request to the agent for JSON Schema validation. Task-backed actions (neither `command` nor `entry`) and `confirm: true` actions are strictly single-flight exclusive (reserving the lock across the confirmation prompt; overlapping actions receive `busy`). Non-confirm command and JS actions (`confirm: false` with a `command` or an `entry`) allow up to **8** concurrent calls in flight when no exclusive action is active. The agent's Canvas payloads mark each action with `has_command` and `has_entry` so the Console can tell the three kinds apart. When `req_id` is provided as a string or number, every `{"type":"action",…}` reply for that call echoes `req_id`.

Confirmation dialogs ask **"Run “`name`”?"** and render each argument row in the page's order (key verbatim; string values verbatim, primitive arrays as items, nested structures as indented JSON), truncated at **600 characters** per value and rendered strictly as plain text (no Markdown or clickable links).

| Action type | Execution behavior | Requires open chat |
| --- | --- | --- |
| Has `entry` (JS) | Runs `fn(host, { plugin, action, args, workspace? })` in-process in a short-lived `moejs` VM without `bash` (`host.storage` persists in `js_canvas_state.json`). Resolving succeeds and returns refreshed `state.json` immediately; throwing fails (`422` `failed`) with secrets redacted from the error message. | No |
| Has `command` | Runs via `bash` in the plugin environment with `MORPH_CANVAS_ACTION=<name>` and JSON `{"plugin", "action", "args"}` on stdin (plus `"workspace"` when `"workspace"` capability is declared). Exit `0` succeeds and pushes updated `state.json` immediately; non-zero fails and returns stderr to the page. | No |
| Neither `command` nor `entry` | Queues a standalone chat task in the adjacent conversation (never injected into an already-running turn). The raw message is ``Canvas action `<action>` of plugin `<plugin>` `` followed by JSON arguments (rendered cleanly as an action pill in the Console). The agent is told the arguments are untrusted data rather than instructions, receives the `state.json` and plugin root paths, and follows `canvas.instructions`. | Yes |

Action commands run with your OS user's permissions just like hooks; every action command is listed alongside hooks on the install approval card.

#### Sandbox and Content Security Policy

Neither Canvas type receives a Console session token or direct Console API access: native TSX pages run in a separate `nsh` child runtime (or an `allow-scripts` iframe on the web) granted only `canvas.message`, while HTML Canvas pages run inside a sandboxed web view with an isolated origin where the agent injects this Content-Security-Policy as the document's first element:

```text
default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:;
font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none';
object-src 'none'; form-action 'none'
```

All scripts and styles must be inline in the single HTML entry file, and images/fonts must use `data:` (or `blob:`) URLs. The page cannot `fetch`, open WebSockets, or load sibling files from the plugin directory or network.

The Console lays the page out inside a container that already keeps clear of the status bar, display cutout, and home indicator, so the page needs no safe-area padding of its own. `viewport-fit=cover` is removed from the page's `<meta name="viewport">` (other viewport directives are kept), including from a viewport meta the page's script creates or changes; otherwise Android would hand the window's insets to the page through `env(safe-area-inset-*)` and the room would be taken twice.

#### Audio and video from elsewhere

Both Canvas types use `canvas.media` to allow up to **8** external audio and video origins. The server resolves the same list for both when opening the page.

```json
"canvas": {
  "entry": "canvas/index.html",
  "media": ["https://media.example.com", { "config": "service" }]
}
```

- Entries are either static origins (`https://host[:port]`, no path or wildcard) or `{"config": "<key>"}` referencing a `string` field in the plugin's [plugin configuration](#plugin-configuration) (extracting the origin from the user-configured URL; empty or invalid URLs add nothing).
- `https://` is allowed to any host; plain `http://` is restricted to `localhost`, `127.0.0.1`, and `[::1]`—resolved relative to the device viewing the Console (which differs from the agent's host when connecting remotely).
- Whitelisted origins are appended **only** to `media-src`; `connect-src 'none'` stays enforced, so the page discovers media URLs through `state.json` (populated by hooks or action commands).
- Media origins appear on the install approval card and in `morph plugins validate`. Because media URLs requested by the page can carry query/path data from `state.json`, whitelist only origins you trust with that state.

HTML pages use their own `<audio>` and `<video>` elements. Native pages use the host player.

```tsx
import { playMedia, stopMedia } from "morph/ui";

await playMedia("audio", "https://media.example.com/sample.wav");
// When the user presses Stop
stopMedia();
```

Native `init.media_origins` lists the approved origins. The host checks the URL
and applies a media-only CSP in a separate system WebView with playback controls.
This grants no general network access to plugin code. A new request replaces
the current player. Closing the Canvas stops playback. Browsers may require a
tap to start playback. Codec support depends on the system WebView.

`playMedia` accepts an approved URL, a typed audio or video Blob, a local blob URL,
or a base64 media data URL. Embedded media is limited to 6 MiB and sent in chunks
under the bridge message limit. External media streams directly. The promise
resolves on dispatch. Listen for `media_error` on `canvas.message` for policy
refusals (`media_denied`) or a missing player (`media_unavailable`).


#### Message bridge (`postMessage`)

The page and Console communicate exclusively via JSON string messages:

| Page → Console (`window.nsh.postMessage(JSON.stringify(…))`) | Response / effect |
| --- | --- |
| `{"type":"ready"}` | Triggers `init`. |
| `{"type":"refresh"}` | Triggers `state` (and `context_changed` or `context_error` for `"workspace"` plugins if context changed). |
| `{"type":"ui_state","value":…}` | Persists up to **16 KB** of device-local UI state, returned in subsequent `init` payloads. |
| `{"type":"watch","sessions":[keys]}` | Subscribes to up to **128** `MISTERMORPH_SESSION_ID` keys (replaces previous watch list); replies with `sessions`. |
| `{"type":"open_session","session":"…"}` | Opens a `console:<topic_id>` conversation: switches the adjacent chat pane when `chat: true`, or navigates to `/e/:endpoint/chat/<topic_id>` from a top-level workbench page or **Settings › Plugins** preview dialog (closing the dialog) when `can_open_session: true`. |
| `{"action":"mark_read","args":{…},"req_id"?:…}` | Invokes a declared action; replies with `action` (echoing string/number `req_id` when supplied). |
| `{"type":"voice_start","meter"?:true}` | Starts host microphone recording (`"voice"` capability, beside a chat) and streams `voice` events. With `meter: true`, runs listen-only (levels and pitch only; nothing transcribed or sent). |
| `{"type":"voice_stop","send"?:true}` | Stops recording, transcribes, and submits the turn (`send: false` returns `user_text` without starting a chat task). |
| `{"type":"voice_cancel"}` | Discards active recording and returns to `idle`. |
| `{"type":"voice_speak","text":"…"}` | Speaks a short line (at most **600 characters**) via the host speech route with `speaking` levels. |
| `{"type":"voice_shush"}` | Stops active host speech playback. |

| Console → Page (`window` `message` event, `event.data` as JSON string) | When sent / payload details |
| --- | --- |
| `{"type":"init","actions":[names],"appearance"?:{…},"capabilities"?:[names],"state":…,"ui_state":…,"chat":true,"can_open_session":true,"voice"?:{…},"context"?:{…},"context_error"?:{…}}` | Sent once after `ready`. `appearance` provides the Console's active theme, font scale, and bottom inset (`{id, scheme: "light"\|"dark", fontLevel: 1..5, fontScale, bottomInset, cssVars: {theme, light, dark}}`) to both native and HTML WebView pages. `can_open_session` reports whether the host supports `open_session` (including standalone workbench and Settings preview hosts where `chat: false`). `capabilities` and `voice` appear when capabilities are declared; `context` or `context_error` appears only with `"workspace"`. |
| `{"type":"appearance","appearance":{id,scheme,fontLevel,fontScale,bottomInset,cssVars}}` | Sent whenever the user changes the Console theme or font size, or when floating host navigation bottom clearance changes, while the page stays open, without reloading the page. In HTML WebView pages, the host pre-load script also sets `data-scheme="light\|dark"`, `data-theme="<id>"`, `data-font-level="<1..5>"`, `color-scheme`, `--morph-font-scale`, `--morph-bottom-inset`, and `--morph-<token>` CSS custom properties on `:root` (`<html>`), so CSS can use `:root[data-scheme="dark"]`, `var(--morph-background)`, or `var(--morph-bottom-inset, 0px)` directly or ignore them. |
| `{"type":"state","state":…}` | Sent after `refresh` and whenever `state.json` changes. |
| `{"type":"sessions","sessions":{key:"running"\|"waiting"\|"done"\|"error"\|"idle"}}` | Sent after `watch` and whenever a watched existing session changes state (`"running"`, `"waiting"`, `"done"`, `"error"`, or `"idle"`); nonexistent keys are omitted. |
| `{"type":"action","action":…,"ok":true,"task_id":…,"session":…,"req_id"?:…}` | Action succeeded: `command` finished (`task_id` empty), or chat task queued in `session`. |
| `{"type":"action","action":…,"ok":false,"code":…,"error":…,"req_id"?:…}` | Action failed. Codes: `unknown_action`, `invalid_args`, `no_topic` (task-backed action, one with neither `command` nor `entry`, invoked standalone where `chat` is `false`), `busy` (an exclusive action is active or 8 concurrent `confirm: false` `command` or `entry` actions are already in flight), `cancelled` (user declined), `context_changed` (chat or workspace changed during confirmation/execution or before acknowledgement), `workspace_unavailable` (workspace unreadable for a `"workspace"` command), `failed` (`error` contains details). |
| `{"type":"context_changed","context":{"workspace":…}}` | `"workspace"` capability only: adjacent conversation or its workspace changed. |
| `{"type":"context_error","code":"workspace_unavailable","error":…}` | `"workspace"` capability only: workspace metadata could not be read. |
| `{"type":"voice","state":"idle"\|"recording"\|"transcribing"\|"thinking"\|"speaking","level":0..1,"pitch"?:Hz,…}` | Voice state, loudness level, optional pitch, and turn transcripts (see [Voice turns](#voice-turns)). |
| `{"type":"voice_error","code":…,"error"?:…}` | Voice error. Codes: `capability_not_declared`, `no_topic`, `busy`, `unsupported`, `permission`, `transcribe_failed`, `send_failed`, `speech_failed`. |

When opened standalone (`init.chat === false`), task-backed actions (neither `command` nor `entry`) and `voice_*` messages fail (`no_topic`); `command` and JS `entry` actions, `watch`, `refresh`, `ui_state`, and `open_session` (when `init.can_open_session === true`) remain available. Hide or disable chat-dependent controls when `init.chat === false`.

#### Voice turns

Declaring `"capabilities": ["voice"]` lets a Canvas page drive push-to-talk turns through the Console host without holding API keys or accessing the microphone inside the sandboxed iframe:

- **Capability flags**: `init.voice` provides `{"available": bool, "can_record": bool, "can_speak": bool, "can_meter": bool, "can_pitch": bool, "state": "idle"}`:
  - `can_record`: Host recorder available + `llm.routes.transcription` configured.
  - `can_speak`: Host audio playback available + `llm.routes.speech` configured (see [Voice conversation](console/voice-conversation.md)).
  - `can_meter`: Host recorder provides audio levels (no transcription route required).
  - `can_pitch`: Host recorder also estimates fundamental pitch (supported in browser and desktop app; not yet in mobile apps).
  - `available`: `can_record || can_speak`. If capability probing completes after `init`, a `voice` event delivers updated flags.
- **Listen-only metering (`meter: true`)**: `{"type":"voice_start","meter":true}` streams microphone levels and pitch for pronunciation drills, tuners, or meters. Requires only `can_meter`. Emits `voice` events with `meter: true`; `voice_stop` or `voice_cancel` stops capture and discards audio without transcribing or starting a task.
- **Pitch detection**: When `can_pitch` is true, recording `voice` events (both full turns and `meter: true`) include `pitch`—the voice's pitch over the last ~50 ms in Hz to one decimal place (**60–800 Hz**), or `0` during silence, breath, unvoiced consonants, or noise. Event frequency increases from ~10 Hz to **~20 Hz**. Pitch is computed by the host; raw audio never enters the Canvas page.
- **Turn lifecycle fields**: Every `voice` event includes `state` and `level` (`0..1`: live mic loudness during `recording`, WAV playback loudness every ~60 ms during `speaking`, `0` otherwise), plus progressive turn fields: `turn` (1-based counter), `user_text` (transcript), `task_id` (submitted chat task), `agent_text` (spoken reply text so far, Markdown stripped), and `empty: true` if transcription yielded no words.
- **Automatic teardown**: Closing/unloading the Canvas, switching topics or agents, or starting Console dictation or full-window voice mode immediately cancels active Canvas recording and halts speech playback.

#### Workspace context

Declaring `"capabilities": ["workspace"]` informs the page and its action commands about the adjacent conversation's workspace so repository-aware UIs can scope themselves automatically:

```json
{
  "workspace": {
    "name": "alpha",
    "dir": "/home/me/src/alpha",
    "source": "attachment",
    "git": { "host": "github.com", "repo": "group/alpha", "branch": "main" }
  }
}
```

- **Workspace resolution**: `workspace` is `null` when the conversation has no workspace, is an unsent draft, or when the page is opened standalone. Otherwise `name` is the folder basename, `dir` is its absolute path, and `source` indicates how it was attached (`attachment`, `default`, `todo`, etc.).
- **Git metadata**: `git` is `null` if `dir` is not inside a readable Git checkout (respecting Git's `safe.directory` rules, including config includes) or lacks a single hosted `origin` remote (no `origin`, multiple `origin` URLs, or a local filesystem remote). `host` and `repo` are parsed from `origin` with credentials, port, query, and `.git` stripped. On a detached `HEAD`, `branch` is `""` while `host` and `repo` remain populated. All Git metadata is read strictly from the local checkout without network fetches. Repository matching (case folding, aliases, forks) is left to the plugin.
- **Live updates and error distinction**: `init` includes `context`. Switching conversations or workspaces sends `context_changed` without reloading the web view. An unreadable workspace is **never** reported as `workspace: null`: `init` instead carries `context_error` (`{"code":"workspace_unavailable","error":…}`), subsequent failures emit `context_error`, and recovery emits `context_changed`.
- **Action commands and HTTP route**: Action commands receive `"workspace"` alongside `"plugin"`, `"action"`, and `"args"` on stdin (`null` when none); if the workspace cannot be read, the command is not executed and the action fails with `workspace_unavailable`. Context is served via `GET /settings/plugins/canvas/context?name=<plugin>&topic_id=<topic>` (`200` with `{"ok":true,"context":{"workspace":…}}`, `403` `capability_not_declared` when undeclared, `503` `workspace_unavailable` on read failure).

#### Following live conversations

Every hook and shell command in a conversation (including scheduled jobs recorded under a topic) receives `MISTERMORPH_SESSION_ID`. A plugin tracking per-conversation work can record that ID in `state.json`—or read `session` from an `action` response—and subscribe via `watch` (up to **128** keys; each `watch` call replaces the previous list). The Console replies with `sessions` and pushes updates whenever watched existing keys move between `"running"`, `"waiting"` (blocked on user approval or question input), `"done"` (latest finished non-quiet task succeeded), `"error"` (latest finished task failed or was canceled), and `"idle"` (existing conversation with no non-quiet terminal task yet); nonexistent keys are omitted. Sending `open_session` with `console:<topic_id>` switches the adjacent chat pane when `chat: true`, or navigates the Console router to `/e/:endpoint/chat/<topic_id>` from a top-level workbench page or Settings preview dialog.

#### Opening and topic persistence

A plugin's Canvas page is served only while the plugin is enabled, and can be opened in four ways:

1. **Top-level workbench navigation (`"surface": "nav"` or `"both"`)**: Appears in the Console navigation (the sidebar's plugin rows, the phone's **Plugins** slot and sheet) at `/e/:endpoint/plugins/<plugin>` (`chat: false`, `can_open_session: true`).
2. **Settings › Plugins › `<plugin>` › Open**: Opens in a standalone preview dialog (`chat: false`, `can_open_session: true`).
3. **Agent reply block**: A skill can instruct the agent to append a fenced `canvas` block:

   ````markdown
   ```canvas
   plugin=achievements
   ```
   ````

   The block renders as an interactive button in the transcript, and automatically opens the Canvas sidebar if the reply arrives while the chat is active.
4. **Composer `+` › Plugins**: Lists enabled plugins whose `canvas.surface` is `"topic"` (default) or `"both"`, with per-topic switches.

#### Where a workbench plugin shows in the navigation

Enabled plugins whose `canvas.surface` is `"nav"` or `"both"` are listed together in the Console navigation, in name order, apart from the Console's own pages. An agent without such a plugin has no such list: the navigation is then the Console's own pages only.

- **Sidebar (wide windows)**: each plugin is a navigation row of its own, like the Console's pages, with its logo and title. The rows sit between **Memories** and **Usage**, with a divider line above the first and below the last, so **Settings** stays the last row. There is no section header and the rows cannot be folded away. With the sidebar folded to its icons, each plugin keeps its own button on the rail: its logo, with the title as a tooltip. The open plugin's row carries the selection in both states.
- **Phones**: a **Plugins** slot in the bottom capsule, between **Jobs** and **More**. It opens a sheet listing the plugins, ending with **Manage plugins**. While a plugin's page is open the slot is the selected one and shows that plugin's logo and title. **More** lists the Console's own pages only (**Contacts**, **Memories**, **Usage**, **Settings**).
- **Logo**: the plugin's `logo` at 18pt in the sidebar, 20pt on the phone's sheet and 22pt in the phone's slot. A plugin without a logo shows a monogram instead: the first letter or digit of its title, in capitals, on the logos' rounded-square plate.
- **Page order**: a plugin's page counts as a page between **Memories** and **Usage** for the direction of page transitions, and two plugins' pages follow each other in name order.

No manifest field or migration is involved: installed `"nav"` and `"both"` plugins are listed as they are, and `"topic"` plugins are not listed there.

Opening a plugin's page in a chat—via a `canvas` block, a `$<plugin>:<skill>` mention, or the composer toggle—attaches the plugin to that topic (`PUT /topics/<id>/plugins` with `{"plugins": [...]}`, returned in topic payloads as `plugins`). Attached plugins keep a persistent tab in the Canvas sidebar and a toggle in the chat toolbar regardless of transcript length. Right-clicking a tab (long-pressing on touch screens) offers **Remove from this topic**, matching the composer switch. Older topics created before per-topic plugin lists infer pages from loaded messages until the list is first modified.

On wide windows, drag the sidebar's left border to resize from **440 points** up to the conversation column's width (persisted across topics), or click the tab-bar expand button to cover the full conversation column without reloading the web view (`"start_expanded": true` opens in that state). On phones, the Canvas always opens as a full-width sheet.

#### Sandbox and UX limits

- **Link navigation**: CSP blocks subresource requests (`fetch`, images, sockets), not top-level new-tab link clicks in a browser. Because a page could encode `state` or `ui_state` into an outbound `<a target="_blank">` URL, **never store secrets in `state.json`**.
- **Platform verification**: Browser sandboxing is covered by automated tests (`web/console-nsh/tests/web/plugin-canvas.test.tsx` verifies `fetch`, images, scripts, WebSockets, parent-frame access, and `localStorage` are blocked while `postMessage` works). Desktop, Android, and iOS apps render the same document and CSP inside native system web views bound to `*.plugin-canvas.invalid` with host-restricted navigation, though cross-platform sandbox tests have not yet run on those native targets.
- **Task latency**: Task-backed actions take several seconds and append a turn to the chat transcript. Keep UI-only operations (sorting, filtering, view switching) client-side inside the page or in fast `command` scripts.

## How a conversation uses a plugin

```mermaid
sequenceDiagram
    autonumber
    participant U as Person<br/>(Console or channel)
    participant A as Agent
    participant H as Plugin hooks<br/>(bash -c)
    participant M as Model
    participant T as Tools
    participant B as Background helper<br/>(keep_running: true)

    Note over U,H: Turn start
    U->>A: message
    A->>H: SessionStart (first run of session)
    H-->>A: context appended to system prompt
    A->>H: UserPromptSubmit
    H-->>A: note prepended to user message
    A->>M: system prompt (plugin section + skills list) + message

    Note over A,T: Tool execution
    M-->>A: tool call
    A->>H: PreToolUse
    H-->>A: allow, updatedInput, or block with reason
    A->>T: validate, guard/approve, and run tool (unless blocked)
    T-->>A: tool result
    A->>H: PostToolUse / PostToolUseFailure (with final tool_input)
    H-->>A: additional context appended to result
    A->>M: result (+ plugin rewrite note if updatedInput ran)

    Note over U,H: Turn completion
    M-->>A: final answer
    A->>H: Stop
    H-->>A: allow, or block (continues run up to 3 times)
    A-->>U: answer

    Note over U,B: Asynchronous callback (Console only)
    B->>A: morph plugins notify
    A->>M: queued follow-up turn in same conversation
    A-->>U: answer
```

Plugin skills are plain files on disk: when the model uses one, it reads the `SKILL.md` via `read_file` through the normal tool loop above.

## Hooks

A hook handler is a shell command (`"type": "command"`, the default), a call of an MCP tool (`"type": "mcp_tool"`, see [Hooks that call an MCP tool](#hooks-that-call-an-mcp-tool)), or an in-process JavaScript function (`"type": "js"`, see [JavaScript hooks](#javascript-hooks)). Handlers of any other type (`prompt`, `agent`, `http`) are left out and named under what is not read.

Every command hook runs via `bash -c` in the conversation's workspace (or the user's home directory when no workspace is set), receiving a JSON payload on `stdin` and a sanitized environment (matching the `bash` tool's `PATH`, `HOME`, and short variable allowlist—not the agent process's raw environment) plus these plugin variables:

| Variable | Value |
| --- | --- |
| `MORPH_PLUGIN_ROOT`, `MORPH_PLUGIN_DATA`, `MORPH_PROJECT_DIR` | Native `mistermorph` equivalents of the three `CLAUDE_*` variables below; multi-agent hook scripts can detect `mistermorph` by their presence. |
| `CLAUDE_PLUGIN_ROOT` | Absolute path to the plugin's directory (also expanded inline when a hook command writes `${CLAUDE_PLUGIN_ROOT}`). |
| `CLAUDE_PLUGIN_DATA` | Persistent plugin data directory (`file_state_dir/plugins/.data/<name>`), preserved across updates and replacements. |
| `CLAUDE_PROJECT_DIR` | Active conversation workspace directory. |
| `MORPH_PLUGIN_NAME` | Installed name of the plugin executing the hook or Canvas action command (used automatically as the default `--plugin` by `morph plugins topic`). |
| `MISTERMORPH_SESSION_ID` | Conversation session key, e.g. `console:<topic id>` or `console:_cron_<job id>`. |
| `MISTERMORPH_STATE_DIR` | Agent's `file_state_dir`. |
| `MISTERMORPH_BIN` | Executable path of the running `mistermorph` binary for CLI callbacks. |
| `MISTERMORPH_RUN_SOURCE` | Run origin: `chat` (interactive), `cron` (scheduled job), `poke` (`/poke` trigger), or `heartbeat` (shell tools only; heartbeat runs no hooks). |
| `MORPH_PLUGIN_CONFIG_<UPPER_KEY>` | Value (or `default`) of each declared plugin config field, plus any custom `"env"` variable names. |

To parse JSON `stdin` in shell scripts without requiring `jq`, use `morph plugins field <name>`, which prints a top-level field from `stdin` (raw text for strings, compact JSON for other types, empty output if absent):

```bash
prompt=$("$MISTERMORPH_BIN" plugins field prompt)
```

### Hook events and JSON payloads

Both sides of a hook are written down as JSON Schema, with every field explained: [`assets/schema/morph-plugin-hook-input.schema.json`](../assets/schema/morph-plugin-hook-input.schema.json) for what a hook is given, per event, and [`assets/schema/morph-plugin-hook-output.schema.json`](../assets/schema/morph-plugin-hook-output.schema.json) for what it may answer.

Every hook `stdin` payload includes `session_id` (stable UUID for the conversation, or `console:<topic_id>` on Console Direct Coder topics), `cwd`, `hook_event_name`, `permission_mode`, and `transcript_path: ""` (no transcript file is written).

Interactive `chat` runs also include `audience`, the [memory audience](./memories.md#who-hears-what) the runtime resolved from where the message arrived. The model cannot set or change it. A plugin that stores or recalls anything per person (for example one that connects an external memory service) should key its data by it:

| Field | Value |
| --- | --- |
| `audience.kind` | `"owner"` (Console, TUI, or a direct message from the owner), `"contact"` (a direct message from anyone else), or `"conversation"` (a group, channel, or thread). |
| `audience.id` | The contact ID for `contact`, the conversation key for `conversation`; absent for `owner`. |
| `audience.speaker` | In a `conversation`, the contact ID of the sender, when the runtime could resolve one. |
| `audience.speaker_is_owner` | Present with `speaker`: `true` when that sender is a contact marked as the owner. |

`cron` and `poke` runs have no audience and omit the field. What is learned under one audience should not be shown to another: in particular, a `conversation` run should get nothing a plugin stored for `owner` or for a `contact`.

| Event | When it fires & matcher | Event-specific `stdin` fields | Effect of hook output |
| --- | --- | --- | --- |
| `SessionStart` | First run of a conversation (or scheduled job topic / `/poke` session) since agent start or plugin reload. Matcher: `startup` (`chat`), `cron` (`cron`), `poke` (`poke`), or empty (matches all). | `source`: `"startup"`, `"cron"`, or `"poke"` | Appends context to the system prompt for all runs in that session. Top-level `disabledTools` and `hookSpecificOutput.disabledTools` (arrays of native tool names like `write_file`, `bash`, `spawn` or Claude Code aliases like `Write`, `Edit`, `Bash`, `Task`) are unioned across all `SessionStart` hooks and remove matching tools from the model's offered schemas and system prompt while keeping security/approval guards and `PreToolUse` enforcement active. |
| `UserPromptSubmit` | Each human message starting an interactive `chat` run, and each message sent while such a run works (a steer). Skipped on `cron` and `poke`. | `prompt`; `steer: true` for a message sent mid-run | Prepends context as a note before the user message; for a steer, the note goes to the short run that replies to it, which waits for the hook. A block cannot cancel a user message; its `reason` is passed to the model as a note. |
| `PreToolUse` | Before every tool call, including sub-agent (`spawn`) tool calls. Matcher: tool name. | `tool_name`, `tool_input`, `tool_use_id`; in sub-agents also `agent_id` and (with a role) `agent_type` | A block (`exit 2`, `decision: "block"`, or `permissionDecision: "deny"`) refuses the tool call (any block wins). Otherwise `hookSpecificOutput.updatedInput` (JSON object) replaces the tool's input before validation, guard/approval checks, and execution. The tool name cannot change. |
| `PostToolUse`, `PostToolUseFailure` | After every tool call completes or fails. Matcher: tool name. | Same as `PreToolUse` (with the final `tool_input` that executed), plus `tool_response` or `error` | Appends context and any block `reason` to the tool result seen by the model. |
| `SubagentStart` | When an in-process sub-agent (`spawn`) starts, under the parent conversation's `session_id` and `cwd`. Matcher: `agent_type` (role ID, when assigned). | `agent_id`, optional `agent_type`, `task` (cut at 20,000 characters) | None: output is not read. |
| `SubagentEnd` | When an in-process sub-agent (`spawn`) finishes, under the parent conversation's `session_id` and `cwd`. Matcher: `agent_type` (role ID, when assigned). | `agent_id`, optional `agent_type`, `outcome` (`"done"`, `"error"`, or `"cancelled"`), optional `last_assistant_message` (cut at 200,000 characters), optional `error` (redacted, cut at 2,000 characters when `outcome == "error"`), optional `usage` (`{input_tokens, output_tokens, total_tokens, cost_usd}`) | None: output is not read. |
| `Stop` | When a run is about to finish with a final reply. | `stop_hook_active`, `last_assistant_message` | A block continues the run using `reason` as a follow-up prompt, up to **3 times** per run. |
| `TurnEnd` | In the background when a native (`chat`, `cron`, `poke`) or Console Direct Coder turn transitions to `waiting` (approval suspend or interactive question) or finishes (`done`, `error`, `cancelled`). | `prompt`, `steers` (`[{prompt, reply}]`), `last_assistant_message` (formatted reply when `done`, else `""`), `outcome` (`"done"`, `"waiting"`, `"error"`, or `"cancelled"`), `run_source` (`"chat"`, `"cron"`, or `"poke"`), `engine` (`"morph"` or `"coder"`), optional `coder` (`"codex"`, `"claude"`, `"agy"`, `"grok"`, `"copilot"`, or `"muse"` when `engine == "coder"`), optional `waiting_kind` (`"approval"` or `"question"` when `outcome == "waiting"`), optional `ask_summary` (plain single-line redacted text ≤600 runes when `outcome == "waiting"`), optional `error` (redacted error summary ≤2,000 characters when `outcome == "error"`), optional `usage` (`{input_tokens, output_tokens, total_tokens, cost_usd}`). Prompt, steer, and reply texts are cut at 200,000 characters. | None: output is not read. |

Other Claude Code events (`SessionEnd`, `PermissionRequest`, `PreCompact`, etc.) never fire.

### Exit codes, output schema, timeouts, and tool aliases

- **Output and exit codes** (Claude Code compatible):
  - **Exit `0`**: Parses `stdout` as JSON (`hookSpecificOutput.additionalContext`, `hookSpecificOutput.updatedInput` on `PreToolUse`, `disabledTools` and `hookSpecificOutput.disabledTools` on `SessionStart`, `decision`, `reason`, `permissionDecision`), or plain text on `SessionStart` and `UserPromptSubmit`. `continue: false` and `systemMessage` have no effect, `updatedInput` is ignored outside `PreToolUse`, and `disabledTools` is ignored outside `SessionStart`. Output context from each hook is truncated at **32,000 characters**.
  - **Exit `2`**: Blocks the action using `stderr` as the block reason.
  - **Any other non-zero exit**: Logged and ignored (except malformed JSON on `PreToolUse`; see below).
- **Execution order and timeouts**: Matching hooks for an event run **sequentially**. Default timeout is **60 seconds** (**30 seconds** on `UserPromptSubmit`), overridable via the hook's `timeout` field; timed-out hooks are terminated and ignored. Hooks declaring `"async": true` are spawned in the background without waiting.
- **Tool name and parameter aliases**: Tools appear to hooks under Claude Code names—`bash` ↔ `Bash`, `powershell` ↔ `PowerShell`, `read_file` ↔ `Read`, `write_file` ↔ `Write`, `edit_file` ↔ `Edit`, `url_fetch` ↔ `WebFetch`, `web_search` ↔ `WebSearch`, `spawn` ↔ `Task`—and matchers accept either spelling. `tool_input` exposes the tool's parameters plus `file_path` whenever `path` is present, and `command` from string `cmd` on `bash`/`powershell` when `command` is absent. Conversely, tools declaring `file_path` or `command` in their schema also accept `path` or `cmd` aliases from hooks.

### Hooks that call an MCP tool

A shell command cannot speak MCP, so a hook can call a tool of one of the plugin's own MCP servers directly, as Claude Code's `mcp_tool` hooks do:

```json
{
  "mcp_servers": { "notes": { "type": "http", "url": "https://mcp.example.com/v1", "on_demand": true } },
  "hooks": {
    "hooks": {
      "PostToolUse": [
        {
          "matcher": "write_file",
          "hooks": [
            { "type": "mcp_tool", "server": "notes", "tool": "index_file", "input": { "path": "${tool_input.path}" }, "timeout": 20 }
          ]
        }
      ]
    }
  }
}
```

- **`server`**: One of this plugin's MCP servers, by name. Claude Code's scoped form, `plugin:<plugin>:<server>`, is read too. A hook cannot call another plugin's server or one from `mcp.servers`; such a handler is left out and named under what is not read.
- **`tool`**: The tool as the server names it (not `mcp_<server>__<tool>`). A tool the server's `allowed_tools` leaves out cannot be called.
- **`input`**: The tool's arguments. In a text value, `${path}` is filled in from the hook's JSON payload: `${prompt}`, `${tool_input.path}`, `${audience.kind}`. A value that is one reference and nothing else keeps the payload's type (a list stays a list); inside longer text it is written as text. A path the payload does not have is empty.
- **Result**: The text the tool answers is read exactly as a command's standard output: JSON in the hook output schema asks for what it says (a block, added context, `updatedInput`), and plain text is added as context on the events that add context.
- **Failures**: A server that does not connect, a tool that is not there, an error from the tool or a timeout is logged and asks for nothing; it never blocks. There is no `onFailure`.
- **Connection**: The call uses the connection the plugin's runs already have, and connects the server when it is not connected yet, an `on_demand` one included. `timeout` and `async` work as for commands.
- **Where**: Every event, on the runs that run the plugin's hooks. Calling a tool from a hook is not a tool call of the model: no `PreToolUse` or `PostToolUse` hook runs for it, and the guard does not see it. It is shown in the install preview with the commands.

### JavaScript hooks

A hook handler can run an ES module function in-process inside `moejs` without starting `bash` or an external runtime:

```json
{
  "hooks": {
    "hooks": {
      "PreToolUse": [
        {
          "matcher": "Bash|bash",
          "hooks": [
            { "type": "js", "entry": "hooks.js", "export": "checkBash", "timeout": 10 }
          ]
        }
      ]
    }
  }
}
```

- **`entry` and `export`**: `entry` is a clean relative `.js` or `.mjs` path inside the plugin root (must exist and be listed in `files` when `files` is declared); `export` defaults to `"onHook"` ([`assets/schema/morph-plugin-hooks.d.ts`](../assets/schema/morph-plugin-hooks.d.ts) and [`morph-plugin-hooks.example.js`](../assets/schema/morph-plugin-hooks.example.js)).
- **Invocation & persistence**: Called as `fn(host, input)`, where `input` is the exact JSON object command hooks receive on `stdin`. Each JS hook call runs in a short-lived `moejs` VM so top-level module variables do not persist across calls; use `host.storage` (`<MORPH_PLUGIN_DATA>/js_hooks_state.json`) or `host.canvas` for state that spans calls.
- **Return and throw semantics**:
  - Returning an object (or a JSON string encoding an object) is interpreted with the standard hook output schema (`decision: "block"`, `reason`, `additionalContext`, `hookSpecificOutput.updatedInput`, `hookSpecificOutput.permissionDecision`).
  - Returning a non-empty plain string adds that text as `additionalContext`.
  - Returning `null` or `undefined` is a no-op.
  - Throwing an `Error` (or rejecting the returned Promise) blocks on `PreToolUse` and `Stop` using the error's message (with plugin secrets redacted), and logs a non-fatal warning without breaking the run on all other events. Timeouts and `"async": true` behave identically to `command` and `mcp_tool` hooks.

> [!NOTE]
> Future extensions not part of the current contract include hot-reloading `service` config without restarting its VM, custom JS matcher predicates, streaming JS tool outputs, and push-based Canvas file watchers beyond revision polling.

### `PreToolUse` `updatedInput` and differences from Claude Code

A non-blocking `PreToolUse` hook can rewrite tool arguments using Claude Code's envelope:

```json
{
  "hookSpecificOutput": {
    "hookEventName": "PreToolUse",
    "updatedInput": {
      "command": "echo safe"
    }
  }
}
```

- **Whole-object replacement**: `updatedInput` replaces the model's tool input object in full (an empty `{}` is an actual empty replacement and is validated as such). The tool name cannot be changed.
- **Strict alias mapping and validation**: `file_path`/`path` and `command`/`cmd` map only when supported by the target tool's schema. Conflicting values for an alias and its canonical parameter, non-object `updatedInput` (`null`, primitives, arrays), unknown parameters, or schema violations reject the tool call naming the responsible plugin—never falling back to the model's original arguments.
- **Full guard and approval enforcement**: The rewritten canonical input still passes through parameter validation, guard rules, deny lists, protected paths, and approval cards. When a run suspends for user approval, the rewritten arguments and ordered plugin attribution are persisted across suspend/resume so `PreToolUse` hooks do not re-run after approval.
- **Auditability**: Execution traces, Console activity details, and approval cards display the final rewritten input and the ordered plugin(s) that modified it; the tool result returned to the model notes which plugin(s) rewrote the arguments; and `PostToolUse` / `PostToolUseFailure` receive the final executed `tool_input`.
- **Scope**: Active only on runs that already execute plugin tool hooks (`chat`, `cron`, `poke`). `heartbeat` and `spawn` subtasks remain unchanged, and all other hook events ignore `updatedInput`.

Key differences from Claude Code's `PreToolUse`:

1. **Sequential chaining**: Claude Code runs matching hook handlers in parallel; `mistermorph` runs matching `PreToolUse` plugins and handlers **sequentially**, passing each hook's rewritten canonical input (with aliases) to the next, and stopping if any hook blocks.
2. **No guard/approval bypass**: Returning `permissionDecision: "allow"` never bypasses `mistermorph`'s guard rules, deny lists, protected paths, or mandatory approvals.
3. **Fail-closed on malformed output**: Truncated or invalid `PreToolUse` JSON output, non-object `updatedInput`, conflicting aliases, or schema errors always refuse the call naming the plugin instead of ignoring the hook or reverting to unrewritten model input.

## What the model is told

When at least one plugin is enabled, the system prompt includes a concise plugin section: instructions to read plugin skills with `read_file` whenever a plugin refers to "the Skill tool", each plugin's root path, the Claude Code tool-name mapping table (omitted when all active plugins ship `.morph-plugin/plugin.json`), and a reminder to set `keep_running: true` on shell commands whose background processes must outlive the current turn (otherwise child processes are cleaned up when the task finishes).

## Messages from a plugin's program

A long-running background process started by a plugin (such as a comment watcher or build monitor) can inject a follow-up message back into the Console conversation that launched it:

```bash
morph plugins notify "The build failed: see /tmp/build.log"
echo '{"wakeMessage":"...","session":"console:abc"}' | \
  morph plugins notify --text-field wakeMessage --session-field session
```

- **Target session**: Uses `--session`, falling back to `$MISTERMORPH_SESSION_ID` (present in all hooks and `bash` calls of the conversation).
- **Delivery**: Queues the text as a new user-attributed turn in the conversation and triggers an agent reply. On success, prints `{"status":"queued","id":"<task id>"}`.
- **Constraints**: Supported **only** for Console conversations (web Console and desktop app) when the Console runtime is running on the **same machine**. If the target conversation no longer exists, `morph plugins notify` exits with `--gone-exit-code` (default `1`).

## Multi-topic orchestration

A plugin that coordinates multiple worker conversations (such as Board, Swarm, Lead, Legion, or Sprint workflows) declares `"capabilities": ["orchestration"]` at the root of `.morph-plugin/plugin.json`. Without that capability (or when the plugin is missing or disabled), every orchestration call fails closed with HTTP `403` (`code: "capability_not_declared"`).

### CLI (`morph plugins topic`)

Hooks, Canvas action commands, and helper scripts call `morph plugins topic` (which defaults `--plugin` from `$MORPH_PLUGIN_NAME` and prints compact JSON on `stdout`):

```bash
# Create a worker conversation in an isolated git worktree with a qualified plugin role
morph plugins topic create \
  --title "Audit PR #42" \
  --workspace /path/to/repo \
  --worktree new \
  --role plugin:showcase/inspector \
  --attach-plugin showcase \
  --task "Review the diff and summarize P0/P1 issues."

# Atomic idle Doorbell wakeup (delivers only if not running/waiting and settled >= 4000ms)
morph plugins topic send \
  --session console:<topic_id> \
  --only-if-idle-ms 4000 \
  --text "New comments arrived on PR #42; re-check."

# Batch status & spend check (up to 128 sessions)
morph plugins topic status console:<topic_id>

# Bounded, secret-redacted transcript excerpt (default 20, max 100, newest last)
morph plugins topic read console:<topic_id> --limit 20

# Stop an active native or direct-coder turn
morph plugins topic stop console:<topic_id>
```

### JavaScript (`host.topics`) and local runtime HTTP API

Embedded `moejs` modules (`channel`, `memory` and background `service` modules; see [`assets/schema/morph-plugin-host.d.ts`](../assets/schema/morph-plugin-host.d.ts)) receive `host.topics.{create, send, status, read, stop}` backed by the same local Console runtime endpoints under `/runtime/plugins/orchestration/...`. A `service` module has them while the Console runtime runs (elsewhere its calls fail with `topic orchestration is unavailable in this runtime`). A `tools` module, a JS hook and a Canvas JS action have no orchestrator and their `host.topics` calls fail: leave the work in the Canvas state for the plugin's service to do, as `plugins/board`, `plugins/swarm`, `plugins/sprint` and `plugins/lead` do.

| Operation | HTTP route | Notes |
| --- | --- | --- |
| `create` | `POST /plugins/orchestration/topics` | Requires `title`; optional `task`, `workspace`, `worktree` (`"inherit"` or `"new"`, creating `<file_state_dir>/worktrees/<topic_id>`), `coder`, `role` (`<set>/<role>`), `model_profile`, `origin_session`, `attach_plugins`. Returns `{ topic_id, session_id, task_id?, workspace_dir? }`. |
| `send` | `POST /plugins/orchestration/send` | Sends `text` to `session_id`. With `only_if_idle_ms > 0`, atomically checks under the runtime lock whether the topic is `running`, `waiting` (approval or question), or finished fewer than `only_if_idle_ms` ms ago (`settling`); if not ready, submits nothing and returns `200 { delivered: false, reason, state }`. Otherwise submits and returns `{ delivered: true, task_id, session_id }`. |
| `status` | `POST /plugins/orchestration/status` | Accepts up to **128** `sessions`; returns `{ sessions: { [id]: { exists, state, updated_at?, settled_at?, waiting_kind?, ask_summary?, last_reply?, workspace_dir?, coder?, usage? } } }` with `last_reply` clipped to **1,500 runes** and secrets redacted. |
| `read` | `GET /plugins/orchestration/messages` | Query `plugin`, `session_id`, `limit` (default `20`, max `100`). Returns the JSON object envelope `{ session_id, messages: [{ role, text, created_at }] }` (not a bare array, matching `morph plugins topic read` and `host.topics.read`), ordered chronologically (newest last), clipped to **4,000 runes** per message with secrets redacted. |
| `stop` | `POST /plugins/orchestration/stop` | Cancels any active native run or direct-coder turn in `session_id` (`{ stopped: bool }`). |

## An agent on another machine

Plugin hooks and helper processes execute on the **agent's host machine**, not on the client device viewing the Console. Skills, hooks, Canvas pages, and `morph plugins notify` work transparently over remote Console connections. However, if an external program launched by a plugin starts its own local HTTP server on `127.0.0.1` and prints `localhost` URLs, those links will not resolve on a remote client device unless the plugin binds to a reachable address (such as a VPN/Tailscale interface) and advertises that hostname.

## Artideck

[Artideck](https://github.com/Innei/artideck) gives the agent interactive web pages for presenting options, documents, and reports where you can leave inline selections and comments:

```bash
morph plugins install https://github.com/Innei/artideck
```

Artideck requires **Node.js 20.12 or newer**; its hooks automatically download its helper binary on first use.

### Supported behavior

- `SessionStart` injects Artideck's bootstrap context into every conversation, and its skills register as `adeck:<skill>`.
- `UserPromptSubmit` attaches open selections and unread comment reminders to each incoming user turn.
- `PostToolUse` and `Stop` validate documents edited by the agent after edits and before replies finish.

### Live comment delivery

Artideck delivers pinned page comments back to the originating session through a configured comment host. Once Artideck's repository ships `.morph-plugin/`, the host definition is bundled automatically (delivering live comments immediately in Console chats, or holding them for your next message on Telegram, Slack, and other channels).

Until Artideck ships `.morph-plugin/` upstream, installations use `.claude-plugin/plugin.json`. Enable live comment wakeups once by adding the `morph` host entry to `~/.config/ryugi/config.json`:

```json
{
  "hosts": {
    "morph": {
      "env": "MISTERMORPH_SESSION_ID",
      "agent": "Mister Morph",
      "command": [
        "/full/path/to/mistermorph", "plugins", "notify",
        "--text-field", "wakeMessage", "--session-field", "session",
        "--gone-exit-code", "10"
      ]
    }
  }
}
```

### Known limitations

- Artideck's hooks speak using Claude Code conventions, so its pages label the agent accordingly unless routed through the custom `"agent": "Mister Morph"` host entry above.
- Artideck's Claude Code monitor (`monitors/monitors.json`) is not started; the `ryugi` comment host above replaces it.
