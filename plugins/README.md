# Plugins

Installable plugins for Mister Morph, kept here so they can be installed directly or used as templates. [docs/plugins.md](../docs/plugins.md) describes the full plugin system.

| Plugin | What it does | Surface |
| --- | --- | --- |
| [`achievements`](achievements) | Unlocks 64 paper-medal badges for what happens in your conversations, with a Console canvas page and `announce` config switch. | Hooks (`UserPromptSubmit`, `PostToolUse`) + Canvas |
| [`fact-check`](fact-check) | Sends an answer back once when it states figures the agent never looked up. | Hooks (`UserPromptSubmit`, `PostToolUse`, `Stop`) |
| [`daily-mood`](daily-mood) | Gives the agent a slightly different mood each day. | Hook (`SessionStart`) |
| [`take-care`](take-care) | Lets the agent know when it is very late or you have been at it for hours. | Hook (`UserPromptSubmit`) |
| [`mem0`](mem0) | Keeps the agent's memories in [Mem0](https://mem0.ai), apart per person and per group: recalls before each answer, sends each exchange after it, and backs the agent's memory tools. Needs a Mem0 API key. | Memory module + config |
| [`graphiti`](graphiti) | Keeps the agent's memories in a [Graphiti](https://github.com/getzep/graphiti) knowledge graph you run yourself, apart per person and per group. Needs a running Graphiti MCP server. | Memory module + config |
| [`zep`](zep) | Keeps the agent's memories in [Zep](https://www.getzep.com), apart per person and per group. Needs a Zep API key. | Memory module + config |
| [`nowledge-mem`](nowledge-mem) | Keeps the owner's memories in their [Nowledge Mem](https://mem.nowledge.co); contacts and groups keep the built-in memories. Needs Mem running. | Memory module + config |

> The Discord (`channel-discord`) and X (`channel-x`) JavaScript channel plugins ship built-in under [`internal/plugins/builtin/`](../internal/plugins/builtin) and appear automatically in Console **Settings › Channels** and `morph plugins list`.

Install one:

```bash
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/fact-check
```

or, from a checkout of this repository (the folder is linked in place, so edits apply immediately):

```bash
morph plugins install ./plugins/fact-check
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
