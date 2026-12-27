# Plugins: unified TurnEnd outcomes across direct coder topics, subagent lifecycle hooks, usage fields, and SessionStart disabledTools

## lyric · 2026-12-28 01:05

Code facts below were read at `origin/master@cec035697` (2026-12-28).

### Problem

We want multi-agent orchestration (Kanban boards, Lead/Legion coordinators, Doorbell Swarm, Sprint contracts) and zero-privacy diagnostic ledgers (Rearview) to live entirely in `.morph-plugin` plugins without baking orchestration state machines into `agent.Engine`. Today three lifecycle gaps block plugins from observing and governing runs uniformly:

1. **Direct coder topics and non-done / background turns never fire `TurnEnd`.**
   In `internal/channelruntime/taskruntime/plugins.go:105-124`, `turnEnd` fires `EventTurnEnd` (`"TurnEnd"`) **only** when a native `agent.Engine` run succeeds (`err == nil && final != nil`) with a non-empty non-pending reply, and `cmd/mistermorph/consolecmd/coder_topic.go` never invokes plugin `TurnEnd` hooks at all when a direct coding-CLI topic (`codex`, `claude`, `agy`, `grok`, `copilot`) finishes a turn, fails, is cancelled, or pauses on an interactive approval/question (`waiting`). Plugins also receive no token or USD cost summary on `TurnEnd`, preventing budget circuit-breakers.
2. **In-process subagents (`spawn`) emit no start/end hook boundaries.**
   Subagent tool calls pass through the parent run's `PreToolUse` / `PostToolUse` hooks with `agent_id` and `agent_type` (`internal/channelruntime/taskruntime/plugins.go:88-96`), but plugins have no `SubagentStart` or `SubagentEnd` hook events to open/close independent execution chains or audit subagent outcomes and usage.
3. **`SessionStart` hooks cannot hide disallowed tools from a session's tool schema.**
   A Lead-mode plugin can block `write_file` in `PreToolUse`, but the model still sees `write_file` in its tool definitions and wastes turns attempting forbidden calls because `SessionStart` hook output (`assets/schema/morph-plugin-hook-output.schema.json`) only appends prompt text.

### Required behaviour

#### 1. Enriched `TurnEnd` across native runs and Direct Coder topics (`internal/plugins`, `taskruntime`, `consolecmd`)

- Extend the `TurnEnd` input payload (`internal/plugins/runtime.go:623-645` and `assets/schema/morph-plugin-hook-input.schema.json` `$defs.TurnEnd`) while keeping existing required fields (`prompt`, `steers`, `last_assistant_message`) backward-compatible:
  - `outcome`: `"done" | "waiting" | "error" | "cancelled"` (`"done"` when a final reply settles; `"waiting"` when the turn suspends awaiting user approval or `ask_user` / coder permission or question; `"error"` when the run fails; `"cancelled"` when aborted/stopped).
  - `run_source`: `"chat" | "cron" | "poke"`.
  - `engine`: `"morph" | "coder"`.
  - `coder` (optional string): `"codex" | "claude" | "agy" | "grok" | "copilot"` when `engine == "coder"`.
  - `waiting_kind` (optional string): `"approval" | "question"` when `outcome == "waiting"`, plus optional `ask_summary` (truncated to 600 runes, plain single-line summary of what awaits the user, with secrets redacted).
  - `error` (optional string): redacted error summary (truncated to 2,000 characters) when `outcome == "error"`.
  - `usage` (optional object): `{ "input_tokens": int, "output_tokens": int, "total_tokens": int, "cost_usd": float64 }` populated from the turn's recorded `llmstats` / `coderusage` delta when available.
- **Where `TurnEnd` fires**:
  - Native `taskruntime` runs (`chat`, `cron`, `poke`): fire `TurnEnd` in the background (`context.WithoutCancel`) not only on final `"done"` replies, but also when a run suspends on `PendingOutput` (`outcome: "waiting"`), fails (`outcome: "error"`), or is cancelled (`outcome: "cancelled"`). **Important invariant**: keep `pluginMemory.ingest(...)` (`internal/channelruntime/taskruntime/plugins.go:120`) strictly gated on `outcome == "done" && reply != ""` for interactive runs with an audience, so failed/waiting/cron/poke runs never pollute user memories.
  - Console Direct Coder topics (`cmd/mistermorph/consolecmd/coder_topic.go`): fire `TurnEnd` (with `session_id` = `console:<topicID>`, `cwd` = resolved coder workspace dir, `audience` = `{ "kind": "owner" }`, `engine` = `"coder"`, `coder` = backend) when a direct-coder turn transitions to `waiting` (inside `Ask` callback before blocking on user answer, deduplicated per ask) and when the turn finishes (`done`, `error`, or `cancelled`).

#### 2. `SubagentStart` and `SubagentEnd` hook events (`internal/plugins`, `agent`, `taskruntime`)

- Add `EventSubagentStart = "SubagentStart"` and `EventSubagentEnd = "SubagentEnd"` to `supportedEvents` in `internal/plugins/plugin.go:28-48`.
- Define their schemas in `assets/schema/morph-plugin-hook-input.schema.json`:
  - `SubagentStart`: `{ "agent_id": string, "agent_type"?: string, "task": string }` (where `task` is truncated at 20,000 characters; hook output is not read, runs with parent `session_id` and `cwd`).
  - `SubagentEnd`: `{ "agent_id": string, "agent_type"?: string, "outcome": "done" | "error" | "cancelled", "last_assistant_message"?: string, "error"?: string, "usage"?: { "input_tokens": int, "output_tokens": int, "total_tokens": int, "cost_usd": float64 } }`.
- Wire lightweight optional subagent lifecycle callbacks on `agent.Engine` (e.g. `agent.WithSubagentHooks(...)`, keeping `agent/` completely unaware of plugins) and connect them in `taskruntime.pluginEngineOptions` (`internal/channelruntime/taskruntime/plugins.go:51-60`) when any active plugin listens to `SubagentStart` or `SubagentEnd`.

#### 3. `SessionStart` `disabledTools` (`internal/plugins`, `taskruntime`, `assets/schema`)

- Extend `assets/schema/morph-plugin-hook-output.schema.json` (both top-level `disabledTools` and `hookSpecificOutput.disabledTools`: array of strings) so a `SessionStart` hook can hide specific tools from the model's tool registry for that run.
- Normalize both native tool names (`write_file`, `bash`, `spawn`, ...) and Claude Code aliases (`Write`, `Edit`, `Bash`, `Task`, ...) using `internal/plugins/hooks.go`'s existing tool-alias mapping.
- Union `disabledTools` across all `SessionStart` hooks that ran for the session and filter matching tools out of the run's active tool registry before constructing the system prompt and tool schemas in `taskruntime` (never allowing `disabledTools` to disable mandatory approval/security guards, and keeping `PreToolUse` enforcement active).

#### 4. Schema, docs, and tests

- Update `assets/schema/morph-plugin-hook-input.schema.json`, `assets/schema/morph-plugin-hook-output.schema.json`, `internal/plugins/hook_schema_test.go`, `internal/plugins/schema_test.go`, and `docs/plugins.md` (in English) so all contract tests pass.
- Add unit and integration tests covering:
  - Native `TurnEnd` on `"done"`, `"waiting"` (approval/question), `"error"`, `"cancelled"`, and `cron`/`poke` runs (verifying memory `ingest` still only runs on `"done"` chat replies), including `usage` fields.
  - Direct Coder topic `TurnEnd` firing on `"waiting"`, `"done"`, and `"error"` in `cmd/mistermorph/consolecmd/`.
  - `SubagentStart` / `SubagentEnd` payloads with `agent_id` and `agent_type`.
  - `SessionStart` `disabledTools` hiding tools (by native name and Claude Code alias) from the model's offered tool schemas.
