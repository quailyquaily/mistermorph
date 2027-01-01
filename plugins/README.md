# Plugins

Installable plugins for Mister Morph, kept here so they can be installed directly or used as templates. [docs/plugins.md](../docs/plugins.md) describes the full plugin system.

| Plugin | What it does | Surface |
| --- | --- | --- |
| [`showcase`](showcase) | Developer playground and reference plugin demonstrating every plugin capability in one folder (`$showcase:tour`, all 7 hooks including `TurnEnd` & `mcp_tool`, `stdio` MCP server, all 7 config types, helper roles, offered cron jobs, interactive Canvas + voice/workspace/media/notify, `moejs` memory module, and a zero-token `moejs` loopback channel). | All surfaces |
| [`showcase-v2`](showcase-v2) | A native checklist using manifest v2 and Canvas actions. Uses the same TSX entry on desktop, mobile and web. | Sidebar and chat |
| [`achievements`](achievements) | Unlocks 64 paper-medal badges for what happens in your conversations, with a Console canvas page and `announce` config switch. | Hooks (`UserPromptSubmit`, `PostToolUse`) + Canvas |
| [`rearview`](rearview) | A local diagnostic ledger with nothing private in it: each turn and sub-agent run leaves one line of fixed words, a mark and a time to the minute (`turn>read>bash!`), with a Console page to filter, freeze and copy it. In-process `moejs` hooks, no shell, no network. | Hooks (JS) + Canvas + config |
| [`board`](board) | A four-column Kanban board whose cards run as Console conversations of their own: auto-run slots with pause hours, a new Git worktree per card, Needs-you flags, automatic move to Review when a card's work settles, cards shared through `.mistermorph/boards.json`, and GitHub/Gitea issues imported and closed with `gh`/`tea`. Zero model tokens outside the cards' conversations. | Service + tools + Canvas (workbench) + `TurnEnd` hook |
| [`mem0`](mem0) | Keeps the agent's memories in [Mem0](https://mem0.ai), apart per person and per group: recalls before each answer, sends each exchange after it, and backs the agent's memory tools. Needs a Mem0 API key. | Memory module + config |
| [`graphiti`](graphiti) | Keeps the agent's memories in a [Graphiti](https://github.com/getzep/graphiti) knowledge graph you run yourself, apart per person and per group. Needs a running Graphiti MCP server. | Memory module + config |
| [`zep`](zep) | Keeps the agent's memories in [Zep](https://www.getzep.com), apart per person and per group. Needs a Zep API key. | Memory module + config |
| [`nowledge-mem`](nowledge-mem) | Keeps the owner's memories in their [Nowledge Mem](https://mem.nowledge.co); contacts and groups keep the built-in memories. Needs Mem running. | Memory module + config |
| [`swarm`](swarm) | Flat multi-agent collaboration over an append-only blackboard, with no polling: workers are Console conversations of their own that park idle and are woken by a doorbell when a post `@mentions` them (members, numbered groups, `@#channels`, `@all`); a silent turn is reminded once, and a 3-minute stall is posted to the coordinator. Zero model tokens outside the members' conversations. | Service + tools + skill + Canvas (workbench) |
| [`sprint`](sprint) | An adversarial build harness: a Planner writes a specification and sprints with acceptance criteria, each sprint's criteria are locked in a contract, and a Generator builds while a fresh, blind Evaluator runs real checks and grades every criterion against its threshold, round after round, with a limit of rounds and a budget in USD. Each role is a Console conversation of its own (`plugin:sprint/{planner,generator,evaluator}`), started by a zero-token background service. | Service + JS tools (`plugin_sprint__sprint_*`) + roles + Canvas (`nav` and topic) + config; needs the Console runtime |
| [`lead`](lead) | One brain, many hands: a conversation becomes a write-blocked Lead that hands the work to squads of worker conversations, each in a Git worktree of its own, on the agent's engine or on different coding CLIs. Workers' stops reach the Lead as one batched report; what a worker asks is the owner's to answer (Needs you). A scan of packages, test commands and 30 days of Git churn proposes the areas; Standing Orders hold a USD budget with a circuit-breaker, a plan the owner confirms and a debrief by test exit codes; failed pull request checks go back to their worker three times at most. | Hooks (JS write gate) + service + JS tools (`plugin_lead__lead_*`) + skill + Canvas (`nav` and topic) + config; needs the Console runtime |

> The Bluesky (`channel-bluesky`), Discord (`channel-discord`) and X (`channel-x`) JavaScript channel plugins ship built-in under [`internal/plugins/builtin/`](../internal/plugins/builtin) and appear automatically in Console **Settings › Channels** and `morph plugins list`.

Install one:

```bash
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/showcase
```

or, from a checkout of this repository (the folder is linked in place, so edits apply immediately):

```bash
morph plugins install ./plugins/showcase
```

Either way the plugin is shown first, with every command its hooks run, and installed when you confirm.

In the Console: **Settings › Plugins › +**, with the link or local path to the plugin's folder as the source.

## Writing your own

Copy one of these folders. A hook plugin needs:

- `.morph-plugin/plugin.json`: its name, version, description, and component paths (`hooks`, `canvas`, `channel`, etc.).
- `hooks/hooks.json`: which command runs on which event.
- The script. It receives the event as a JSON object on standard input; read a field with `"$MISTERMORPH_BIN" plugins field <name>`. `$MORPH_PLUGIN_DATA` is a writable directory for persistent plugin data.

What a `SessionStart` or `UserPromptSubmit` hook prints is added as a note for the agent. A `Stop` hook that exits with code `2` sends the answer back for another turn, using standard error as the reason.

Add new repository plugins to the table above and to [docs/plugins.md](../docs/plugins.md).
