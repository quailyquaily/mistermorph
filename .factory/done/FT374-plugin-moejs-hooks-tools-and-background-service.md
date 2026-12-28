# Plugins: embedded `moejs` in-process hooks, tools, and managed background `service` modules
---
source: 
branch: factory/FT374-plugin-moejs-hooks-tools-and-background-service
round: 2
---

## lyric · 2026-12-28 01:05

Code facts below were read at `origin/master@cec035697` (2026-12-28).

### Problem

`mistermorph` already embeds QuickJS (`moejs`) in `internal/pluginjs` for `channel` (`internal/channelruntime/pluginchannel`) and `memory` (`internal/pluginmemory`) plugins, giving zero-dependency cross-platform execution on Linux, macOS, Windows, Android, and iOS. However:

1. **Plugin hooks and tools still require external OS subprocesses.**
   `hooks` (`internal/plugins/hooks.go`) only supports `"type": "command"` (`bash -c`, spawning a child process on every tool call and failing on native Windows machines without Bash) and `"type": "mcp_tool"`. Providing custom tools requires spawning an external `stdio` or remote `http` MCP server (`internal/plugins/mcp.go`).
2. **Non-channel plugins have no zero-token managed background worker.**
   Plugin `jobs` (`internal/plugins/jobs.go`) trigger full LLM turns on a cron schedule (burning tokens on every tick), while `keep_running: true` shell commands lose state across restarts and leak orphan processes. Orchestration and monitoring plugins (such as Kanban slot schedulers, Doorbell Swarm 4s settle/3m stall monitors, and PR CI watchers) need a managed, zero-token `moejs` background coroutine tied to the plugin's enabled lifecycle—just like `channel.js`'s `run(host)` loop—plus atomic helpers to read and push Canvas `state.json`.

### Required behaviour

#### 1. Manifest & JSON Schema (`internal/plugins`, `assets/schema`)

Extend native `.morph-plugin/plugin.json` (`internal/plugins/plugin.go`, `validate.go`, `preview.go`, `assets/schema/morph-plugin.schema.json`, `assets/schema/morph-plugin.example.json`) with three optional `moejs` capabilities:

1. **In-process JS Hook Handlers (`"type": "js"`)**:
   - In `hooks` handler items (`$defs.hookGroups`), support `"type": "js"` with `"entry"` (clean relative `.js`/`.mjs` path inside plugin root) and optional `"export"` (function name, defaulting to `"onHook"`), alongside `"timeout"` and `"async"`.
   - When `files` is declared in the manifest, validate that every `"type": "js"` `entry` is listed in `files` and exists inside `p.Root` (`morph plugins validate` and install preview must list JS hook entries alongside command/MCP hooks).
   - Execute JS hooks inside a managed per-plugin `moejs` runtime (`internal/pluginjs`), passing `(host, input)` where `input` matches `morph-plugin-hook-input.schema.json` and the return value (object, JSON string, plain string, or `null`/`undefined`) is interpreted identically to `morph-plugin-hook-output.schema.json` (throwing an Error or returning `{ decision: "block", reason }` blocks on `PreToolUse` / `Stop`).
2. **In-process JS Tools (`"tools"` manifest block)**:
   - Support optional top-level `"tools": { "entry": "tools.js", "on_demand"?: boolean, "description"?: string }` in `.morph-plugin/plugin.json` (recording invalid blocks in `p.ToolsProblem` without breaking the rest of the plugin, matching `CanvasProblem` / `MemoryProblem` conventions).
   - Module contract (`assets/schema/morph-plugin-tools.d.ts` & `morph-plugin-tools.example.js`):
     - Exports `tools` array (`Array<{ name: string; description: string; schema?: Record<string, unknown> }>`, up to 32 tools per plugin, tool names matching `^[a-z][a-z0-9_]{0,63}$`) and `execute(host, req: { name: string; args: Record<string, unknown>; session_id: string; cwd: string; audience?: HookAudience }): Promise<string | Record<string, unknown>>`.
     - Registered into runs under `mcp_<plugin>__<tool>` or `plugin_<plugin>__<tool>` (choose `plugin_<plugin>__<tool>` consistently, supporting `$plugin_<plugin>` and `tool_search` discovery when `on_demand: true` or `tools.tool_search.enabled: true`), passing through normal `PreToolUse` / `PostToolUse` hooks, parameter schema validation, and secret redaction on errors.
3. **Managed Background JS Service (`"service"` manifest block)**:
   - Support optional top-level `"service": { "entry": "service.js" }` in `.morph-plugin/plugin.json` (`p.Service` / `p.ServiceProblem`, shown on install preview cards and **Settings › Plugins**).
   - Module contract (`assets/schema/morph-plugin-service.d.ts` & `morph-plugin-service.example.js`):
     - Exports `run(host, signal?: { aborted: boolean }): Promise<void | { retryAfterMs?: number }>`.
     - Managed supervisor in runtime layers (`consolecmd` and `daemonruntime`): automatically starts `run(host)` for each enabled plugin declaring `service`, restarts with bounded exponential backoff on unexpected crash (or `retryAfterMs`), and immediately cancels timers/fetches and stops the module when the plugin is disabled, updated, reconfigured, removed, or the server shuts down.

#### 2. `host.canvas` State Bridge on `moejs` `Host` (`internal/pluginjs`, `assets/schema/morph-plugin-host.d.ts`)

- Extend the shared `moejs` `host` object (`internal/pluginjs/host.go` and `assets/schema/morph-plugin-host.d.ts`) with `host.canvas`:
  - `host.canvas.readState(): Promise<unknown>` — reads `<MORPH_PLUGIN_DATA>/state.json` (falling back to seed `state.json` beside `canvas.entry`, or `null`).
  - `host.canvas.writeState(value: unknown): Promise<{ revision: string }>` — validates size against the plugin Canvas state byte limit, writes `<MORPH_PLUGIN_DATA>/state.json` atomically (`tmp` + `rename`), and triggers live Canvas state notification watchers so any open Console Canvas page receives the new state immediately.
- Also support optional `"entry"` + `"export"` (JS handler) on `canvas.actions[]` (`CanvasAction`) as a zero-bash alternative to `"command"`, receiving `(host, { plugin, action, args, workspace })` in `moejs`!

#### 3. Schema contract tests & documentation

- Keep `internal/plugins/schema_test.go` (`TestManifestSchemaMatchesTheLoader` and example validation) and `internal/pluginjs` `.d.ts` / `.example.js` contract tests 100% green.
- Add `assets/schema/morph-plugin-hooks.d.ts` (`+.example.js`), `assets/schema/morph-plugin-tools.d.ts` (`+.example.js`), `assets/schema/morph-plugin-service.d.ts` (`+.example.js`), and update `assets/schema/morph-plugin-host.d.ts`, `morph-plugin.schema.json`, `morph-plugin.example.json`, and `docs/plugins.md`.
- Write thorough unit and integration tests using hermetic temporary `HOME`/state directories verifying:
  - `moejs` `PreToolUse` (`updatedInput` and block), `Stop`, and `TurnEnd` hooks without spawning `bash`.
  - `moejs` `tools.js` registration, `on_demand` / `tool_search` visibility, execution, and secret redaction.
  - `moejs` `service.js` start, config-change reload, disable/remove teardown, and `host.canvas.writeState` atomic updates.

## factory · plan · 2026-12-28 02:00

**Behaviour** (step by step):
1. JS hook handlers: manifest hooks handler {"type":"js","entry":"hooks.js","export":…,"timeout","async"}; entry is a clean relative .js/.mjs inside the plugin root; called fn(host,input) with the same input map a command hook gets on stdin; return interpreted like hook output (object | JSON string | plain string | null); thrown Error / {decision:"block"} blocks on PreToolUse/Stop, logged elsewhere; async = fire-and-forget.
2. JS tools: manifest "tools":{"entry","on_demand","description"} (malformed -> ToolsProblem only); module exports tools[] (<=32, name ^[a-z][a-z0-9_]{0,63}$) + execute(host,{name,args,session_id,cwd,audience?}); registered plugin_<plugin>__<tool>, schema-validated, secret-redacted, Deferred when on_demand or tools.tool_search.enabled; attached in taskruntime before the engine run so PreToolUse/PostToolUse hooks wrap them normally.
3. JS service: manifest "service":{"entry"} (-> p.Service/p.ServiceProblem, shown in preview/Settings); run(host,signal) supervised per plugin with bounded exponential backoff (1s..60s, retryAfterMs clamped 100ms..1h, reset after 5m uptime); torn down on disable/update/remove/shutdown; reconciled at console generation apply and at run start.
4. host.canvas: readState() (DataDir state.json else seed beside canvas.entry else null), writeState(value) (256KB cap, atomic tmp+rename, returns {revision}); Console polling of state_revision makes writes visible — no invented watcher. Canvas actions gain entry+export as zero-bash alternative; both command and entry = CanvasProblem.
5. files-list cross-check for every JS entry (hooks/tools/service/canvas actions); preview/validate/http mirror Canvas/Memory fields.

**Design**: internal/plugins owns manifest parsing + hook dispatch (Handler gains Type/Entry/Export; runHandler gains a JS branch fed through the same parseHookOutput interpretation). internal/pluginjs owns VM hosts (short-lived per JS hook / canvas action call, storage persisted via StateFile; long-lived for tools/service via managers mirroring pluginmemory). Invariants: JS errors never break a run except explicit block paths and are secret-redacted; old hosts closed on signature change; canvas writes atomic; service restarts bounded; tool calls honour ctx.

**Scope**: IN: manifest+schema+example, JS hooks/tools/service, host.canvas + JS canvas actions, preview/validate/http mirrors, hooks/tools/service .d.ts+.example.js, host.d.ts, docs/plugins.md, hermetic tests. OUT: service hot-reload without restart, streaming tool results, push watcher beyond existing polling, new Console UI.

**Decisions**: tool prefix plugin_<plugin>__ consistently; throw blocks only on PreToolUse/Stop; short-lived hosts for hooks/canvas actions (module state does not persist across calls — documented), long-lived supervised hosts for tools/service; Deferred = on_demand || tools.tool_search.enabled; signal.aborted via a native getter if feasible, else Close-only teardown documented.

**Checking**: hermetic tests for JS PreToolUse (updatedInput+block), Stop, TurnEnd, tools registration/execute/redaction/Deferred, service start/teardown/retryAfterMs, host.canvas atomic write+seed+oversize, JS canvas action without bash; schema contract tests green; gofmt+vet+go test ./...

## factory · 2026-12-28 02:42
Built on factory/FT374-plugin-moejs-hooks-tools-and-background-service (df4970e6c, from origin/master cec035697), pushed. Tests pass: test -z "$(gofmt -l .)" && go vet ./... && go test ./... (manager re-ran go test ./... — all packages pass); CLI `plugins validate ./plugins/showcase` passes in a throwaway HOME.

What was built: JS hook handlers (type:"js", entry+export, same input/output contract as command hooks); JS tools (tools block -> ToolsSpec/ToolsProblem, plugintools Manager/Provider, plugin_<plugin>__<tool> names, schema validation, redaction, Deferred/on_demand/tool_search, attached in taskruntime before the engine run and wired into tool_search visibility); background services (service block -> ServiceSpec/ServiceProblem, pluginservice supervisor with bounded backoff and retryAfterMs clamping, reconciled at console generation apply, daemon plugin OnChange, and run start); host.canvas readState/writeState (256KB cap, atomic rename, SHA-256 revision matching the Console's pull-by-revision polling — verified in web/console-nsh/lib/pluginCanvas.ts, no watcher invented); JS canvas actions (entry+export, mutual exclusion with command). Cycle-free core extracted to internal/pluginjs/jsvm with internal/pluginjs kept as the *plugins.Plugin-aware facade, so internal/plugins can run JS hooks/actions without import cycles. Real native-backed signal.aborted (N.serviceAborted) with AbortService waking sleeps and cancelling waits. Schema/example/.d.ts/example.js for hooks, tools, service, host updated; preview/validate/http/list surfaces mirror the new fields; docs/plugins.md + vitepress guide updated.

Decisions taken (deviations from plan noted): default JS canvas action export is "onAction" with fallback to the action name; per-plugin signature isolation (fastSig/fullSig split) so changing one plugin does not restart others' tool/service VMs; short-lived vs long-lived benchmark: short-lived Start+CallHook+Close ~0.84ms/op vs warm CallHook ~5.4µs/op — hooks/actions stay short-lived per plan. Installs: none.

Not checked: live browser/desktop WebView interaction with the Console (web/console-nsh sources untouched).

## factory · review · 2026-12-28 02:49
head: df4970e6cb52fd47443fe6e558eb3862346039ed
verdict: fix
fix:
- [P1] internal/daemonruntime/server_plugins.go:25: on standalone daemon startup, enabled services wait for the first task or plugin change before running, and server shutdown never calls the service manager's Close; background services must start and stop with the server, without waiting for a model task.
- [P1] web/console-nsh/lib/core/chat-approvals.js:266: the install preview drops the service field, and Settings (web/console-nsh/components/settings/PluginsPanel.tsx:499) does not show it either, so a user approving an install cannot see the plugin will run background code automatically, nor inspect the service declaration afterwards; the install card and Settings page must show the service entry and its declaration error.
- [P1] internal/pluginjs/jsvm/host.go:854: cancelling a task or timing out during tool execution only ends the Go caller's wait; a long-running VM keeps executing, e.g. after a sleep it can still write Canvas state or send HTTP requests; tool calls must honour their context so cancellation stops subsequent operations of that call.
- [P1] internal/pluginjs/jsvm/host.go:407: module initialisation waits on readyCh unconditionally, so a top-level infinite loop in a JS file cannot be interrupted by the hook timeout, and service initialisation can block Console startup; module loading must be bounded by timeout and cancellation, and a broken plugin must not block the whole runtime.
- [P1] internal/plugins/hooks.go:627: when a Stop hook returns a systemMessage containing a configured secret, readHookOutcome writes the raw text to the log at line 793 before redaction runs; JS hook output must be secret-redacted before it enters any log.
notes:
- [P2] internal/plugins/tools_spec.go:86: with the global tools.tool_search.enabled on, a tool that only declares entry is still directly visible; the implementation additionally requires the plugin to declare its own tool_search.enabled, and an integration test pins that behaviour; the deferred-discovery condition should match the item definition.
- [P2] internal/plugintools/plugintools.go:212: editing a helper JS file imported by a symlinked plugin, with entry and config unchanged, leaves the tool VM running old code; internal/pluginservice/pluginservice.go:282 uses the same signature policy; update detection should cover the files actually loaded while keeping per-plugin isolation.
- [P2] internal/pluginservice/pluginservice.go:154: a service that runs over five minutes and then errors does not reset its accumulated backoff; per plan, backoff reset should follow uptime.
- [P3] assets/schema/morph-plugin.schema.json:594: a Canvas action declaring export without entry passes the schema but the loader rejects it; schema and loader constraints on the field dependency should agree.

## factory · 2026-12-28 05:54
Fix round 2 built on factory/FT374-plugin-moejs-hooks-tools-and-background-service (ec31668a3, from cec035697), pushed. Tests pass: gofmt clean, go vet ./..., go test ./... (manager re-ran go vet and go test ./... with GOTOOLCHAIN=auto — all pass); Console nsh check and web/console-nsh/scripts/test.sh pass per coder (274 files, 0 failed).

Fixed the round-1 review P1 list:
- Daemon lifecycle: pluginservice gained reference-counted Acquire leases; daemonruntime StartServer reconciles enabled services at startup (no waiting for a model task) and tears down pluginservice/plugintools on shutdown; matching leases wired in channelruntime generation and consolecmd local_runtime so managed channels share ownership without premature close.
- Per-call cancellation: jsvm host binds CallHook/CallHookRaw to a callScope with a call-scoped host; synchronous loops run under RunContext and ClearInterrupt after, cancelled calls reject subsequent host operations (canvas/storage/fetch/sleep/websocket) with no side effects, in-flight HTTP/timers/sockets of that call are stopped, normally-completed calls detach so channel sendApproval timers are unaffected.
- Bounded init: InitContext/InitTimeout (default 5s) via moejs CompileWith/RunContext in jsvm and pluginjs facade; pluginservice Start moved into the supervised worker goroutine so a broken plugin cannot block Console/daemon startup and lands in cooldown failed state on init failure.
- Redaction: Stop systemMessage, PreToolUse malformed diagnostics, stderr, startup errors and outcome fields are secret-redacted before any log line (hooks.go readHookOutcomeWithRedact/runJSHandler, canvas.go).
- Console: install preview (chat-approvals.js, ChatPluginInstallPreview.tsx) and Settings (PluginsPanel.tsx, settings_plugins_service in all 7 locales) now show service/tools declarations and service_problem/tools_problem alerts.
Also fixed in-scope P2/P3: imported helper files tracked in VM signature (LoadedFiles/WatchedFiles/FilesStamp in plugintools/pluginservice/pluginmemory), service backoff reset after 5m uptime even on error exit, schema/loader agreement for Canvas export without entry. Left the P2 deferred-discovery note unchanged: a test pins the current on_demand||tool_search.enabled behaviour and the item text is ambiguous there.

Decisions: DefaultInitTimeout 5s (shorter caller deadlines win); P2 tools_spec deferred condition left as-is for the reason above. Installs: none.

Not checked: native desktop/mobile app builds (desktop/nsh, Android, iOS) were not built; shared Console TSX passed nsh check and the full Console test suite, and Go race tests on modified packages passed per coder. Live browser interaction was not manually inspected.

## factory · review · 2026-12-28 06:01
head: ec31668a3ef8cd4c2001bc0eb17956e5658f6c6c
verdict: pass
notes:
- [P2] internal/plugins/tools_spec.go:86: with the global tools.tool_search.enabled on, a tool that only declares entry is still directly visible; a test pins that behaviour, and the deferred-discovery condition should match the item definition.
- [P2] internal/pluginjs/jsvm/host.go:1126: on normal call completion only the AfterFunc is stopped and the child context created at line 1106 is not released; a long-lived VM retains those contexts until Host close. Normal completion should release call resources while keeping timers that may continue.
- [P2] internal/pluginservice/pluginservice.go:426: when a config update coincides with first-init failure, Reconcile may hold m.mu while waiting for old.stop(), while the old worker waits for the same lock to record failure at line 288, deadlocking both sides. Waiting for a worker to exit must not hold a lock its exit path needs.
- [P2] internal/pluginjs/jsvm/host.go:1821: Canvas writes and storage operations at line 2277 ignore the passed context; a write already submitted and waiting for a lock may run after cancellation. Cancellation should prevent writes that have not yet started.
- [P3] internal/pluginservice/pluginservice_test.go:365: the backoff-reset test only requires a fourth run within three seconds, so it passes even without backoff reset; the test should distinguish reset from no-reset behaviour.

## factory · 2026-12-28 12:51
Ship aborted the merge into master at ccc936755dcb21e0cc7c37068e71e08855ca36ca due to conflicts in internal/channelruntime/taskruntime/plugins.go, internal/channelruntime/taskruntime/runtime.go. Merge the updated master into the branch, resolve the conflicts and review again.

## factory · review · 2026-12-28 13:03
head: c2b3ac38fe949257d41e2dbb0a2e386cb431a338
verdict: pass
notes:
- Merged master 1e731902c into the branch and preserved the disabled-tool filter after adding plugin references. No P0/P1 findings. Go 1.27.5 formatting, vet and full tests passed (186 packages). Console nsh check and scripts/test.sh passed (274 files).
- [P2] assets/schema/morph-plugin-hooks.d.ts:29 omits SubagentStart, SubagentEnd, TurnEnd outcome/usage/engine and disabledTools outputs. Runtime supports them but TypeScript rejects valid hook code. Prior nonblocking notes still apply.

## factory · 2026-12-28 13:22
Merged into master at e6e2243e97b34681764416168dae138c5b6d36f8 and tagged v0.3.223. Console type checks and all 274 test files passed. Affected package tests and full Go checks passed. No linked issues or PRs. Branch retained (clean disabled).
