---
source: issue #104
branch: factory/FT315-scheduled-jobs-plugin-hooks-and-run-source
round: 1
---
# Plugins & awareness: run SessionStart, tool, and Stop hooks for scheduled jobs and /poke runs with MISTERMORPH_RUN_SOURCE

## lyric · 2026-12-17 23:54
GitHub issue #104. Closes #104.

Scheduled jobs (`BehaviorCron`) and `/poke` runs (`BehaviorPoke`) currently load enabled plugins' skills (`$<plugin>:<skill>`) and `ToolEnv` in `internal/channelruntime/awareness/run.go`, yet skip all plugin hooks indiscriminately. That breaks deterministic state observation & lock cleanup (`PostToolUse` / `Stop`, e.g. `factory` binding `$MISTERMORPH_SESSION_ID` to run locks and refreshing lock status on exit) and bypasses `PreToolUse` tool guardrails during scheduled jobs.

Enable `SessionStart`, `PreToolUse`, `PostToolUse` / `PostToolUseFailure`, and `Stop` hooks for scheduled jobs and `/poke` runs while keeping `BehaviorHeartbeat` completely hook-free, skipping `UserPromptSubmit` on non-chat runs, distinguishing `SessionStart` `source`, and exposing `MISTERMORPH_RUN_SOURCE` so human-chat-only plugins opt out cleanly.

### 1. Run source & `SessionStart` source in `internal/plugins` (`hooks.go`, `runtime.go`)

- Define `EnvRunSource = "MISTERMORPH_RUN_SOURCE"` and canonical source constants:
  - `RunSourceChat = "chat"` (default interactive conversation runs in `taskruntime`)
  - `RunSourceCron = "cron"` (`awarenessutil.BehaviorCron`)
  - `RunSourcePoke = "poke"` (`awarenessutil.BehaviorPoke`)
- Carry the run source on `Session` / `Run`:
  - Keep `Runtime.Begin(log, key, projectDir)` defaulting to `RunSourceChat`.
  - Add `Runtime.BeginWithSource(log, key, projectDir, runSource string) *Run` (normalizing empty `runSource` to `RunSourceChat`).
  - Set `MISTERMORPH_RUN_SOURCE=<runSource>` in both hook subprocess environments (`Plugin.env(session)`) and shell tool environments (`Run.Env()`, plus `Runtime.ToolEnv` / `ToolEnvWithSource` when used without a `Run`, e.g. `"heartbeat"` for `BehaviorHeartbeat`).
- Distinguish `SessionStart` `source` and `matcher` values inside `Run.PromptBlock(ctx)`:
  - When `runSource == RunSourceChat` (or empty), preserve `sessionStartSource = "startup"` (`matchValues: []string{"startup"}`, `payload: map[string]any{"source": "startup"}`) so `"matcher": "startup"` hooks (such as `plugins/daily-mood`) continue firing only on interactive chat sessions.
  - When `runSource` is `"cron"` or `"poke"`, pass `matchValues: []string{runSource}` and `payload: map[string]any{"source": runSource}` so un-matchered `SessionStart` bootstrap hooks run once per `_cron_<job_id>` / poke session while `"matcher": "startup"` hooks are skipped.

### 2. Wire plugin hooks for `BehaviorCron` and `BehaviorPoke` in `internal/channelruntime/awareness/run.go`

- **`BehaviorHeartbeat`**:
  - Keep `BehaviorHeartbeat` completely hook-free (continue loading plugin skills via `SkillsPrompt` and `ToolEnv` with `MISTERMORPH_RUN_SOURCE=heartbeat`, running zero hook subprocesses).
- **`BehaviorCron` and `BehaviorPoke`**:
  - When `d.RuntimePaths.StateDir` and `d.RuntimePaths.PluginsDir` are configured, begin a `plugins.Run` via `plugins.For(stateDir).BeginWithSource(opts.Logger, opts.ContextScope.ConversationKey, workspaceDir, runSource)` (`"cron"` for `BehaviorCron`, `"poke"` for `BehaviorPoke`).
  - Populate `promptSpec.Skills` from `pluginRun.Skills()` (case-insensitively deduplicated against existing skills, matching `appendAwarenessPluginSkills`) and append `pluginRun.PromptBlock(runCtx)` to `promptSpec.Blocks` when non-empty.
  - Merge `pluginRun.Env()` with `opts.ToolEnv(opts.ContextScope)` (`opts.ToolEnv` keys overriding if both set, matching existing precedence) and pass `agent.WithToolEnv(env)`.
  - Attach `agent.WithToolHooks` (`Before`: `pluginRun.BeforeTool`, `After`: `pluginRun.AfterTool`) and `agent.WithStopHook(pluginRun.Stop)`.
  - Do **not** attach `pluginRun.PromptContext` (`UserPromptSubmit`), since neither a scheduled cron prompt nor a `/poke` wake payload is a human user chat message.

### 3. Opt human-chat-only sample plugins out of non-`chat` runs (`plugins/achievements`, `plugins/fact-check`)

- `plugins/achievements/hooks/achievements.sh`:
  - For hook event actions (`message`, `lookup`, `file`), exit early (`[ "${MISTERMORPH_RUN_SOURCE:-chat}" = "chat" ] || exit 0`) so background scheduled jobs searching the web or writing files do not inflate personal conversation achievement counts, while keeping `show` and `state` working regardless of environment.
- `plugins/fact-check/hooks/fact-check.sh`:
  - Exit early at the top when `[ "${MISTERMORPH_RUN_SOURCE:-chat}" != "chat" ]` so skipping `UserPromptSubmit` (`start`) on scheduled runs never leaves stale `$dir/looked` or missing `$dir/prompt` across `_cron_<job_id>` runs.

### 4. Documentation & tests

- Update `docs/plugins.md` to document:
  - `BehaviorHeartbeat` gets enabled plugins' skills and `env` without running hooks;
  - Scheduled jobs (`BehaviorCron`) and `/poke` runs (`BehaviorPoke`) run `SessionStart` (`source: "cron"` / `"poke"`), `PreToolUse`, `PostToolUse` / `PostToolUseFailure`, and `Stop` while skipping `UserPromptSubmit`;
  - `MISTERMORPH_RUN_SOURCE` (`chat`, `cron`, `poke`, `heartbeat`) in hook and shell tool environments.
- Update and expand tests in `internal/channelruntime/awareness/plugins_test.go` and `internal/plugins/plugins_test.go`:
  - `BehaviorHeartbeat` loads plugin skills and `ToolEnv` (`MISTERMORPH_RUN_SOURCE=heartbeat`) and runs zero hooks (`SessionStart`, `UserPromptSubmit`, `PreToolUse`, `PostToolUse`, `Stop`).
  - `BehaviorCron` and `BehaviorPoke` run un-matchered `SessionStart` with `source: "cron"` / `"poke"`, skip `"matcher": "startup"` `SessionStart` hooks, skip `UserPromptSubmit`, enforce `PreToolUse` blocks, execute `PostToolUse` / `PostToolUseFailure` with `MISTERMORPH_SESSION_ID` and `MISTERMORPH_RUN_SOURCE`, and execute `Stop` (including stop-hook continuation when blocked).
  - `plugins/achievements/hooks/achievements.sh` (`lookup` / `file`) and `plugins/fact-check/hooks/fact-check.sh` (`looked` / `stop`) exit `0` without mutating state when `MISTERMORPH_RUN_SOURCE=cron`.
- Run `gofmt`, `go vet ./...`, and `go test ./...`.

## factory · plan · 2026-12-18 00:31
**Behaviour.** Chat runs are unchanged: `plugins.For(stateDir).Begin` still sources `chat`, and `SessionStart` still fires with `source: "startup"` under matcher `startup`. Heartbeat runs stay hook-free and keep their plugin skills and tool env, now with `MISTERMORPH_RUN_SOURCE=heartbeat`. Cron runs begin a `plugins.Run` with source `cron`: `SessionStart` fires un-matchered with `source: "cron"` (so `matcher: "startup"` hooks such as daily-mood are skipped), `PreToolUse` can block a call, `PostToolUse`/`PostToolUseFailure` run with `MISTERMORPH_SESSION_ID` (the conversation key) and `MISTERMORPH_RUN_SOURCE=cron`, `Stop` runs, and `UserPromptSubmit` is not run. Poke runs are the same with source `poke`. With no state dir, no plugins dir, or no enabled plugins, no `plugins.Run` is created and behaviour is exactly as before.

**Design.** The run source lives on `plugins.Session`; `Runtime.BeginWithSource` threads it into `Run`, and both the hook subprocess env (`Plugin.env`) and the shell-tool env (`Run.Env` / `toolEnv`) read the same field, so the two can never disagree. `Begin` and `ToolEnv` stay the chat-default entry points; `ToolEnvWithSource` serves the heartbeat path without a `Run`. `Run.PromptBlock` picks the `SessionStart` matcher/source from the run source (`startup` for chat, the source otherwise), keeping the per-key "once per conversation" guard. In awareness, the source is derived from `Behavior`; the cron/poke path begins a `Run`, dedups skills case-insensitively, appends the plugin prompt block, merges env (`opts.ToolEnv` last), and attaches the tool and stop hooks — but not `PromptContext`.

**Scope.** `internal/plugins/hooks.go`, `internal/plugins/runtime.go`, `internal/channelruntime/awareness/run.go`, `plugins/achievements/hooks/achievements.sh`, `plugins/fact-check/hooks/fact-check.sh`, `docs/plugins.md`, and the two named test files. Left out: taskruntime chat wiring, subtask exclusion, other plugins, and hook timeout/parsing semantics.

**Decisions.** (1) Derive the run source from `Behavior` rather than adding a new `RunOptions` field. (2) Keep `Runtime.ToolEnv` chat-default for existing callers and add `ToolEnvWithSource` for heartbeat. (3) Reuse `plugins.Run`'s hook methods exactly as `taskruntime` does, merging `opts.ToolEnv` last, and force `MISTERMORPH_RUN_SOURCE` back to the awareness source when a chat-default `opts.ToolEnv` callback would otherwise downgrade it. (4) Sample hooks exit before creating any data directory so a non-chat run mutates nothing.

**Checking.** Rewrote the awareness plugins test for heartbeat zero-hooks + run source, and cron/poke `SessionStart` source, startup-matcher skip, `UserPromptSubmit` skip, `PreToolUse` block, `PostToolUse`/`PostToolUseFailure` with session id + run source, and `Stop` continuation; added `BeginWithSource`/`ToolEnvWithSource`/`PromptBlock` tests in `internal/plugins`; added sample-plugin opt-out tests. `gofmt`, `go vet ./...`, `go test ./...`.

## factory · 2026-12-18 00:34
Built on `factory/FT315-scheduled-jobs-plugin-hooks-and-run-source` (commit 9a63e424), pushed; now in `review/`.

What was built:
- `internal/plugins/hooks.go`: `EnvRunSource = MISTERMORPH_RUN_SOURCE`, `RunSourceChat/Cron/Poke/Heartbeat`, `Session.RunSource`, and the variable set in `Plugin.env`.
- `internal/plugins/runtime.go`: `Runtime.BeginWithSource` (`Begin` delegates with `chat`), `Runtime.ToolEnvWithSource` (`ToolEnv` delegates with `chat`), run source threaded through `toolEnv`/`Run.Env()`, and `PromptBlock` choosing the `SessionStart` matcher/source (`startup` for chat, else the run source).
- `internal/channelruntime/awareness/run.go`: run source derived from `Behavior`; heartbeat keeps `SkillsPrompt` + `ToolEnvWithSource(heartbeat)` and runs no hooks; cron/poke begin a `plugins.Run`, dedup plugin skills, append the prompt block, merge env (`opts.ToolEnv` last, run source preserved), and attach `agent.WithToolHooks` + `agent.WithStopHook` (no `PromptContext`).
- `plugins/achievements/hooks/achievements.sh` and `plugins/fact-check/hooks/fact-check.sh`: exit `0` without touching plugin data when `MISTERMORPH_RUN_SOURCE` is not `chat`.
- `docs/plugins.md`: documents `MISTERMORPH_RUN_SOURCE` and the per-run-kind hook behaviour.

Decisions: as the plan. Installs: none. Test result: `gofmt` clean, `go vet ./...` and `go test ./...` pass (verified by the manager on the pushed commit). Not checked: Windows-only paths (the hook tests skip there) and Console UI (no Console sources touched). No files written outside the worktree and `$TMPDIR`.

## factory · review · 2026-12-18 00:33
head: 9a63e4240a882aa6b53f3348dff65421bde7fa39
verdict: pass
notes:
- [P2] internal/channelruntime/awareness/run.go:850: run entry points without a `TopicContextScope` (Telegram, Slack, …) pass an empty conversation key, so each run of the same scheduled job mints a fresh `run:<UUID>` and repeats `SessionStart`; "once per job topic" only holds for entries that supply a stable conversation key.
- [P3] internal/plugins/runtime.go:196: with no enabled plugins but a conversation key present, `ToolEnvWithSource` still adds `MISTERMORPH_RUN_SOURCE`; this differs from the plan's "behaviour exactly as before" wording for the no-enabled-plugins case. Session vars are otherwise unchanged and no hooks run.
- [P3] docs/plugins.md:242: the docs describe every scheduled job as running plugin hooks, but a job that specifies `coder` goes straight into `runDirectCoderAwarenessTask` and skips them; the exception should be noted.


## factory · 2026-12-18 10:06
Merged into `master` at `82812df986a309b5989dc6e04377a760e6cc138d`. Tagged `v0.3.199`. issue #104 already closed Branch retained (clean not configured).
