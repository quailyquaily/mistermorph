# Plugins: embedded `moejs` in-process hooks, tools, and managed background `service` modules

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
