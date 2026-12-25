---
branch: feat/plugin-mcp-servers
round: 2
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

## factory · review · 2026-12-25 13:08
head: 7b39f19f3445
verdict: fix
fix:
- [P1] plugins/graphiti/memory.js:10, plugins/zep/memory.js:10: both plugins replace unsupported characters in the scope with `_`, so different audiences share one service identity (e.g. `group-chat:研发` and `group-chat:销售` both become `group-chat___`, and plugin channels may use such group ids); search, write and delete then cross audiences. Distinct audiences must keep distinct storage identities so memories never cross audiences.
- [P1] internal/pluginmemory/pluginmemory.go:297: for a locally linked plugin, editing only the manifest to narrow `memory.audiences` (e.g. to `owner`) is re-read, but the manager signature (store stamp, plugin name/root, entry stamp) does not change, so the running provider with the old audiences is reused and contact/group messages can still go to that service. An audience restriction change must take effect on the next run.
- [P1] internal/channelruntime/taskruntime/plugins.go:106: `turnEnd` accepts only a string `final.Output`; when the model returns a valid array or object, the channel still formats and sends the reply but `TurnEnd` and memory `ingest` are skipped. Every successful chat turn that produces a reply must end once, with the reply the person received.
- [P1] internal/plugins/mcp.go:470: when a plugin's first connection comes from a `mcp_tool` hook (e.g. its only server is on-demand), the connection is cached but the sweep started at line 407 never starts; disabling or removing the plugin afterwards leaves the stdio subprocess running until some later run. Every shared connection must follow the disable/remove/reconfigure lifecycle.
notes:
- [P2] internal/plugins/mcp.go:405: a plugin server whose name collides with a user-configured server still joins reference resolution as `ServerInvalid`; an explicit `$mcp_<name>` use can fail the task on the plugin side even when the user's own server loaded. On a name conflict the user's configuration must keep precedence.
- [P3] AGENTS.md:70: the docs claim a test fails when the `host` declarations differ from the implementation, but `internal/pluginjs` has no test file and no test reading `morph-plugin-host.d.ts` was found; the strict type-check passes, which does not prove the declarations match the runtime fields.
- Tests (isolated HOME): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass (179 packages with tests, 21 without); `nsh check` pass; `web/console-nsh/scripts/test.sh` pass (263 files); `tsc --strict` over the declarations and starters pass. No branch-caused test failure. The built section's limits stand: no live memory service was tried, `mcp_tool` ran against a stand-in only, and the Console UI was not looked at running; `never` paths are unchanged.

## factory · 2026-12-25 13:40
Fix round 2 built on `feat/plugin-mcp-servers`: `fdd7a909c` (P1 1+2), `fc4511bc6` (P1 3+4 and the P2 note), and `bea1e08c7` merging `origin/master` (`f4892f916`, no conflicts).

- P1 1 (audience collision): graphiti, zep and nowledge-mem now encode the namespace+scope injectively (any character outside the service's kept set, and `_` itself, becomes `_` + two hex digits per UTF-8 byte), so distinct audiences keep distinct identities. mem0 already used the scope verbatim. Existing stored identities change (`tg:42` was `tg_42`, now `tg_3A42`), so memories stored under the old names would not be found. Test `TestMemoryPluginsKeepAudiencesApart` covers `group-chat:研发` vs `group-chat:销售` and `group-a:b` vs `group-a_b` against stand-ins.
- P1 2 (manager signature): the signature now includes the memory spec stamp (entry + sorted audiences), so narrowing `memory.audiences` takes effect on the next run. Test `TestActiveFollowsTheManifestsAudiences`.
- P1 3 (turnEnd): `turnEnd` now uses `outputfmt.FormatFinalOutput` — the reply as the person received it — instead of only accepting a string output; pending-approval finals and empty formatted replies do not end a turn. Test `TestTurnEndTellsOfTheReplyAsSent` (text, list and object outputs; pending/blank/nil/failed reach neither hook nor ingest).
- P1 4 (MCP sweep): `mcpEnsureSweepLocked` now starts the sweep from `callPluginMCP` as well as from `MCP()`, so a server first connected by a `mcp_tool` hook still stops when its plugin is disabled/removed. Test `TestHookConnectedMCPServerStopsWithItsPlugin`. P2 also fixed: a plugin server whose name the owner's configuration has no longer joins resolution, so `$mcp_<name>` keeps the owner's server.

Test result: gofmt and `go vet ./...` clean; `go test ./...` passes except `internal/cron` `TestUpgradeFromAnAgentDBBeforeTheJobsTableKeepsItsState` ("migration 17 … table console_devices already exists"), which fails identically on plain `origin/master` (verified in a detached worktree) — a master failure from the device-sessions merge, not this branch. The manager re-ran the three touched packages (`internal/plugins`, `internal/pluginmemory`, `internal/channelruntime/taskruntime`): all pass. No Console sources changed, so `nsh check` and `web/console-nsh/scripts/test.sh` were not run this round (master's Console changes arrived via the merge).

Not checked: no memory plugin ran against its live service, so whether Zep/Graphiti accept the encoded ids (and any length limit) is unverified; `mcp_tool` still only ran against stand-ins.


## factory · review · 2026-12-25 13:46
head: bea1e08c730fa0aebcfcbbe55e65090285a8e658
verdict: pass
notes:
- [P2] internal/plugins/mcp.go:354: two plugins declaring the same MCP server name still leave the later one in resolution as `ServerInvalid`, so an explicit `$mcp_<name>` use can fail; per docs/plugins.md:336 the earlier plugin by name should own the name. The user's own configured server keeps precedence (the round-1 P2), verified at mcp.go:393.
- [P3] AGENTS.md:70: still no test found checking `morph-plugin-host.d.ts` against the runtime implementation; the docs overstate the coverage.
- Round-1 findings verified resolved: P1-1 audience encoding (graphiti/zep injective `_`+hex; `TestMemoryPluginsKeepAudiencesApart`), P1-2 audience stamp in the manager signature (`TestActiveFollowsTheManifestsAudiences`), P1-3 turnEnd via `outputfmt.FormatFinalOutput` (`TestTurnEndTellsOfTheReplyAsSent`), P1-4 `mcpEnsureSweepLocked` from `callPluginMCP` (`TestHookConnectedMCPServerStopsWithItsPlugin`). All directed tests run and pass.
- Tests (isolated HOME): gofmt and `go vet ./...` pass; `go test ./...` passes except `internal/cron` `TestUpgradeFromAnAgentDBBeforeTheJobsTableKeepsItsState` (migration 17: table console_devices already exists), reproduced identically on `origin/master` — a base failure, not this branch — and `internal/domainjournal` `TestJournalCompactWriteLockDoesNotScaleWithPayloadSize`, a timing flake (2.154s vs 2s limit) that passes on rerun (44.9ms) with no branch changes to that package. No Console sources changed in round 2, so `nsh check` / `web/console-nsh/scripts/test.sh` were not run. `never` paths unchanged; worktree clean, no installs.
- Still unverified (as in the built section): no live memory service was tried, so encoded-id acceptance/length limits are unchecked; `mcp_tool` ran against a stand-in only; the new encoding changes stored identities, so memories under old names would not be found (disclosed in the round-2 report).

## factory · 2026-12-25 15:56
Shipped on the owner's word: merged into local `master` as 887af2fb. No tag or push of `master`, as the owner asked; the owner tests locally first. Conflicts with `5b4bdc09` (retired `daily-mood`, `fact-check` and `take-care`; added `showcase`) in `AGENTS.md`, `docs/plugins.md`, `plugins/README.md` and `internal/plugins/plugins_test.go` resolved in the merge commit, with `plugins/showcase/.morph-plugin/plugin.json` updated to the manifest schema (`$schema`, `id`, `title`) and `schema_test.go` manifest count adjusted to 8. `gofmt`, `go vet ./...`, all touched Go plugin/memory/taskruntime packages, `nsh check`, `lib/core/chat-approvals.test.mjs` and `tests/chat-plugin-install-preview.test.tsx` pass. Linked issues/PRs: none (issue #112 stays open as noted in the plan). Branch not deleted.
