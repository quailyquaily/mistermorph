---
branch: feat/plugin-mcp-servers
round: 1
---
# Plugins: a plugin can keep the agent's memories, MCP servers and hooks that call them, and a written-down manifest and interfaces

## factory · plan · 2026-12-25 12:55
Added to `review/` at the owner's word. The branch was built in a conversation with the owner, not by a build run, so it is `feat/plugin-mcp-servers` and not a `factory/` branch.

The request, from GitHub issue 112 ("plugins: let a plugin provide the agent's memory") and the owner's decisions in that conversation. The issue is not finished by this branch and must stay open: it is named here for context, not as a link.

**Behaviour**
- Hooks are told who the run answers: an `audience` object (`kind` owner, contact or conversation; `id`; `speaker`; `speaker_is_owner`) in every hook's input on a chat run. Scheduled runs have none.
- A plugin brings MCP servers (`.mcp.json`, or `mcp_servers` in the manifest). They are connected while the plugin is on, their tools reach the model as `mcp_<server>__<tool>`, `${config:<key>}` fills in the owner's settings, and `allowed_tools` and `on_demand` work as for the owner's servers. A steer run calls none of them.
- `journal_search` and `journal_read` stay when memories are off.
- A `TurnEnd` hook event fires once, in the background, after a chat run's reply is final. Prompt hooks also run for a message sent while a run works (`steer: true`).
- A plugin can keep the agent's memories: `"memory": {"entry": "memory.js", "audiences": [...]}` names an ES module run in the embedded JavaScript runtime that exports `search` (required), `add`, `ingest` and `forget`. The runtime gives the model `memory_search`, `memory_save` and `memory_forget` under the built-in names, sets `scope` (`owner`, `contact-<id>`, `group-<key>`) from the audience so that the model never writes it, recalls before a run, and sends the finished exchange after it. In a run the plugin serves, the built-in memories are neither read nor written. One provider at a time: the first enabled plugin by name. A plugin that cannot start leaves the built-in memories in place and is tried again a minute later.
- Four memory plugins: `plugins/mem0`, `plugins/zep`, `plugins/graphiti`, `plugins/nowledge-mem` (the last for the owner only).
- Manifest: `id` (a reversed domain name; a plugin whose id an installed plugin has is refused at install, also as a replacement of another plugin), `title` (shown for the plugin, its page and its channel), `mcp_servers` as the spelling with `mcpServers` read when it is absent.
- A hook handler of type `mcp_tool` calls a tool of the plugin's own MCP server; `${path}` in its `input` is filled from the hook's input; the tool's answer is read as a command's output; a failure asks for nothing and never blocks.
- In a native manifest these are not read any more, and a plugin that has one names it under what is not read: `skills`, `agents`, `canvas.title`, `canvas.capabilities`, `channel.title`, `channel.contact_protocols`, `config[].help`. A Claude Code manifest keeps `skills` and `agents`. Hook handlers of other types (`prompt`, `agent`, `http`) are named there too.

**Design**
- The JavaScript host moved from `internal/channelruntime/pluginchannel` to `internal/pluginjs`, so that the task runtime can use it without an import cycle; `pluginchannel` keeps aliases.
- `internal/pluginmemory` owns the memory module: one `Manager` per state folder, restarted when the plugin store's stamp, the plugin or its entry file changes. The task runtime decides per run whether the plugin serves the audience, and then switches the built-in memories off for that run.
- The audience comes from the runtime, never from the model or a tool argument; this is what keeps people's memories apart.
- Plugin MCP connections are held by `plugins.Runtime`, shared by runs and hooks, and dropped when the plugin is switched off, removed or set up differently.
- `steer_tools` on MCP servers was removed: the memory interface replaced its only use.

**Scope**
- Left out on purpose: a `ContactDeleted` event, a `requirements` manifest field, tools run as shell commands or binaries, awareness jobs using the memory plugin, a `memories.provider` setting (a switched-on memory plugin replaces the built-in memories without one), and stopping the memory module and plugin MCP servers at agent shutdown.

**Decisions**
- Removed manifest fields are ignored and reported, not errors, so an older plugin still loads.
- The repository's ten plugins got ids under `com.mistermorph.` and titles.
- The contracts are written down in `assets/schema/`: the manifest (JSON Schema, full example), the memory and channel modules and their `host` (TypeScript declarations, a module to start from each), a hook's input and output (JSON Schema).

**Checking**
- Each file in `assets/schema/` has a test beside the code it describes that fails when the two differ; the hook input schema is checked against what hooks of all seven events really receive.
- The four memory plugins and the two starter modules run against stand-in servers in tests.

## factory · 2026-12-25 12:55
What was built, on `feat/plugin-mcp-servers` at `7b39f19f`, five commits on top of `master` as it was (`master` is four commits ahead now; the branch merges without conflicts):

- `e18234e1` hooks are told the run's audience
- `3468c34f` a plugin's MCP servers give the model their tools
- `5ea11f30` `journal_search` and `journal_read` stay when memories are off
- `965f8f5a` a `TurnEnd` event, and prompt hooks and MCP tools for steer runs
- `7b39f19f` memory plugins, the manifest changes, hooks that call MCP tools, and `assets/schema/`

Test result: `test -z "$(gofmt -l .)"` and `go vet ./...` clean; `go test ./...` passes, 180 packages, run with an empty `HOME`. With the owner's real `HOME`, four packages (`cmd/mistermorph/consolecmd`, `internal/agentsettings`, `internal/channelruntime/slack`, `internal/daemonruntime`) fail to open `~/.morph/agent.db` because a newer build upgraded its schema; that is the machine, not the branch. Console: `nsh check` clean, `lib/core/chat-approvals.test.mjs`, `chat-plugin-install-preview` and `settings-plugins` pass; `web/console-nsh/scripts/test.sh` was not run in full.

Not checked:
- None of the four memory plugins ran against its live service (no Mem0 or Zep key, no Graphiti server, the Nowledge Mem app was not running).
- The `mcp_tool` hook ran against a stand-in MCP server only.
- The Console changes (a plugin's title in the list, the detail pane and the install preview; a Memory row) were not looked at in a running Console.
- The TypeScript declarations and starter modules type-checked once with `tsc --strict`; no test in the repository reruns that.
- The fields of each request in `morph-plugin-channel.d.ts` were copied from the Go types by hand; the test covers the function names.
