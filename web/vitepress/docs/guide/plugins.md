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
| A page | One native TSX (`morph/ui` + `nsh/base`) or sandboxed HTML Canvas page shown beside a chat (`"topic"`), as a standalone top-level Console workbench (`"nav"`), or `"both"` |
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
| `showcase` | Developer playground and reference template demonstrating native plugin capabilities in one folder: `$showcase:tour` skill, all 7 lifecycle hooks (including `TurnEnd`, `mcp_tool`, opt-in `PreToolUse` `updatedInput`, and `Stop` continuation), on-demand `stdio` MCP server (`$mcp_showcase`), all 7 `config` field types + keyring secret redaction, `plugin:showcase` helper roles (`inspector`, `scribe`), offered cron jobs (`daily-pulse`, `channel-digest`), a native TSX Console Canvas (`morph/ui` + `nsh/base`, checklist, `voice`, `workspace`, `canvas.media`, JS/command/task actions, session watching, `morph plugins notify`), an embedded `moejs` memory module, and an embedded `moejs` loopback channel (`showcase`). |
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

## Config

```yaml
plugins:
  enabled: true   # false turns all plugins off
```

<span id="reference"></span>

## Develop a plugin

[Write a first plugin](/developers/plugins/start) or browse the [Host API](/developers/plugins/host) and [schemas](/developers/schemas).

- <span id="the-manifest-contracts"></span>[The Manifest & Contracts](/developers/plugins/reference/manifest)
- <span id="hooks"></span>[Hooks](/developers/plugins/reference/hooks)
- <span id="javascript-tools-background-services"></span>[JavaScript Tools & Background Services](/developers/plugins/reference/tools)
- <span id="mcp-servers"></span>[MCP Servers](/developers/plugins/reference/mcp)
- <span id="memory-plugins"></span>[Memory Plugins](/developers/plugins/reference/memory)
- <span id="roles"></span>[Roles](/developers/plugins/reference/roles)
- <span id="multi-topic-orchestration"></span>[Multi-Topic Orchestration](/developers/plugins/reference/orchestration)
- <span id="jobs"></span>[Jobs](/developers/plugins/reference/roles)
- <span id="settings"></span>[Settings](/developers/plugins/reference/manifest)
- <span id="audio-and-video-from-elsewhere"></span><span id="voice"></span><span id="a-page-in-the-console"></span>[A Page in the Console](/developers/plugins/reference/canvas)
- <span id="inbound-webhooks"></span><span id="interactive-sign-in"></span><span id="javascript-channel-plugins"></span>[JavaScript Channel Plugins](/developers/plugins/reference/channels)
- [Background services](/developers/plugins/reference/services)
