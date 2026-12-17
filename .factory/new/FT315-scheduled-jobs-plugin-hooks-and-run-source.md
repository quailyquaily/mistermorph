---
source: issue #104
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
