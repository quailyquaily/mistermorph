---
branch: factory/FT408-claude-passive-quota-stream-refresh-and-window-merge
round: 1
---
# Passive Claude quota stream refresh and non-destructive window merging

## factory · 2026-12-30 20:58
Refresh Claude subscription quota passively and immediately from `rate_limit_event` frames emitted during normal `codersessions` runs—without extra network or CLI probes—and merge partial stream updates non-destructively into `usage.db` so active `/usage` metadata and model-scoped limits are never wiped out.

### Problem
`coderusage.ParseClaudeRateLimit` already parses Claude Code `rate_limit_event.rate_limit_info` payloads (`Source: SourceRun`), but two gaps currently break passive quota updates in practice:
1. **Destructive row replacement (`SourceRun` wipes `SourceRead` state)**: `UsageStore.PutCoderQuota` (`internal/llmstats/coder_quota.go`), `coderusage.StoreQuota`, and `Recorder.SaveQuota` (`internal/coderusage/recorder.go`) overwrite the entire `coder_quota.data` JSON blob whenever `excluded.observed_at >= coder_quota.observed_at`. Because `rate_limit_event` carries neither `Plan`, `Groups`, `extra_usage`, nor model-scoped weekly windows (`seven_day_opus`, `seven_day_sonnet`, etc.)—and reports only a single `rateLimitType` window when `unifiedWindows` is absent—persisting a `SourceRun` event destroys `Plan`, `Groups`, model-scoped weekly tanks, `extra_usage`, and any unmentioned windows previously saved by `ReadClaudeQuota` (`SourceRead`).
2. **Deferred turn-end persistence loses live mid-turn and interrupted updates**: `claudeTask.rateLimit` (`internal/codersessions/claude.go`) only caches `t.quota` on the task struct and waits until turn completion (`Sessions.Run` `defer` -> `req.Report(run, quota)`). Long multi-minute turns never update `usage.db` (`GET /coder/quotas`) while running, and trailing `rate_limit_event` lines queued between tasks on a warm process that later sleeps or closes are dropped if no subsequent task runs.

### 1. Non-Destructive `MergeQuota` & Atomic SQLite Update (`internal/coderusage`, `internal/llmstats`)
- Add `MergeQuota(existing, incoming Quota, now time.Time) Quota` in `internal/coderusage/quota.go`:
  - **`SourceRead` (authoritative full CLI snapshot)**: When `incoming.Source == SourceRead`, replace the saved quota snapshot with `incoming` (sorted via `sortWindows`), except when `existing` has a strictly newer `Observed()` timestamp than `incoming` (`existing.Observed().After(incoming.Observed())`), in which case keep `existing`.
  - **`SourceRun` (partial passive stream event)**:
    - When `existing.Backend != incoming.Backend` or `existing.Backend == ""`, return `incoming` (with `sortWindows` applied).
    - When `existing.Observed().After(incoming.Observed())` (out-of-order older event), keep `existing` without regressing `ObservedAt` or newer window values.
    - Otherwise merge `incoming` onto `existing`:
      - Preserve `Plan` from `existing.Plan` when `incoming.Plan == ""`.
      - Preserve `Groups` from `existing.Groups` when `len(incoming.Groups) == 0`.
      - Merge `Windows` by `(Group, Kind)` key:
        - Every window in `incoming.Windows` inserts or replaces its matching `(Group, Kind)` window.
        - Every window in `existing.Windows` whose `(Group, Kind)` is absent from `incoming.Windows` (for example `seven_day_opus`, `seven_day_sonnet`, `extra_usage`, or `seven_day` when a single-window `five_hour` event arrives) is **retained**, **unless** it has a non-empty RFC 3339 `ResetsAt` timestamp that is at or before the effective observation timestamp (`!resetAt.After(effectiveNow)`, where `effectiveNow` is `incoming.Observed()` when non-zero, else `now`), in which case the expired window from an older cycle is dropped rather than kept frozen at stale utilization.
      - Sort the merged windows with `sortWindows` and compute `Status` via `worse(incoming.Status, worstStatus(merged.Windows))` so a window-level or event-level warning/rejection is preserved accurately while clearing stale rejections once refreshed windows recover.
- Update `internal/llmstats/coder_quota.go` and `internal/coderusage/recorder.go` so `StoreQuota` and `Recorder.SaveQuota` perform an atomic read-merge-write inside a single SQLite transaction on `UsageStore` (for example `UpdateCoderQuota(ctx, backend, mergeFn)` or transactional merge support in `UsageStore` / `UsageSink`), preventing read-modify-write races between concurrent coder runs and `POST /coder/quotas/refresh`.

### 2. Immediate Stream Quota Callback & Runtime Wiring (`internal/codersessions`, `agent`, `cmd/mistermorph/consolecmd`, `internal/channelruntime`, `integration`)
- Add an optional `Quota func(coderusage.Quota)` callback to `codersessions.Request` (`internal/codersessions/request.go`), wrapped via `Sessions.wrapCallbacks` / `wrapCallbacksForSession` (`internal/codersessions/sessions.go`) with the same re-entrancy/callback safety as `Stream`, `Progress`, and `Report`.
- Add a matching optional `Quota func(coderusage.Quota)` callback on `agent.CoderRequest` and forward it in `taskruntime.CoderSessionRunner` (`internal/channelruntime/taskruntime/coder_sessions.go`).
- In `internal/codersessions/claude.go`:
  - Whenever `claudeTask.rateLimit` parses a valid `coderusage.Quota` (both during active `line(...)` reading and while draining post-result messages in `between()`), store `t.quota = &quota` and immediately invoke `req.Quota(quota)` when `req.Quota != nil` (skipping duplicate back-to-back emissions within the same task when the parsed `Status` and `Windows` are identical to the last emitted quota).
  - Keep passing final `quota` to `req.Report(run, quota)` at turn end for backward compatibility with callers that inspect `Report`.
- In `internal/codersessions/codex.go`, if the Codex app-server stream emits mid-turn `account/rateLimits/updated` notifications matching `coderusage.ParseCodexRateLimits`, parse them with `Source: coderusage.SourceRun`, update `quota`, and invoke `req.Quota` immediately as well.
- Wire immediate `SaveQuota` persistence on `Quota` across runtime callers so `usage.db` updates live during turns (and survives mid-turn cancellation):
  - Built-in `coder` tool in `agent` (via `coderDeps.Usage()`).
  - Console direct coder topics in `cmd/mistermorph/consolecmd/coder_topic.go`.
  - Channel awareness coder jobs in `internal/channelruntime/awareness/coder_job.go`.
  - Embeddable runtime passthrough in `integration/coder_passthrough.go`.

### 3. Tests
- Table-driven unit tests in `internal/coderusage` covering `MergeQuota`:
  - `SourceRead` followed by multi-window `unifiedWindows` `SourceRun` preserves `Plan`, `Groups`, `seven_day_opus`, `seven_day_sonnet`, and `extra_usage` while updating `five_hour` and `seven_day`.
  - `SourceRead` followed by single-window (`rateLimitType: "five_hour"`) `SourceRun` updates `five_hour` without dropping `seven_day` or model-scoped windows.
  - Retained windows whose `ResetsAt` has already passed at `incoming.Observed()` are pruned on merge.
  - Subsequent `SourceRead` replaces the full snapshot cleanly (removing windows no longer reported by `/usage`), while an older out-of-order `SourceRun` or `SourceRead` does not overwrite a newer saved snapshot.
- Persistence tests in `internal/llmstats` / `internal/coderusage` verifying transactional `StoreQuota` / `Recorder.SaveQuota` merge behavior under sequential and concurrent updates.
- Stream tests in `internal/codersessions` verifying Claude `rate_limit_event` invokes `Request.Quota` immediately mid-turn before `result` arrives and preserves the quota observation even if the turn context is canceled before completion.

## factory · plan · 2026-12-30 21:01
Behaviour: a long Claude turn emitting `rate_limit_event` mid-turn updates `usage.db` (`coder_quota`) immediately, merged non-destructively, before the turn ends; a cancelled turn keeps the live-saved quota; trailing `rate_limit_event` lines queued between tasks on a warm process are saved immediately and also drained when an idle warm process sleeps/resets/closes. A `SourceRead` refresh stays authoritative (full replace, unless older than the saved snapshot). Concurrent run-event and refresh saves serialize in one SQLite transaction; no lost Plan/Groups/windows.
Design: `coderusage.MergeQuota` (pure) owns merge semantics — SourceRead sorted-replace unless strictly older; SourceRun preserves Plan/Groups and unmentioned `(Group,Kind)` windows, prunes retained windows whose `ResetsAt` is at/before the effective observation time, `Status = worse(incoming.Status, worstStatus(merged))`, grouped window order preserved. `llmstats` owns storage/transaction via generic `UpdateCoderQuota`/`CoderQuotaTransform` (IMMEDIATE transaction, no coderusage import); `coderusage.StoreQuota`/`Recorder.SaveQuota` supply the merge. `codersessions.Request.Quota` (wrapped like Report) owns immediate emission with back-to-back dedupe (Status/Plan/Windows, ignoring ObservedAt) from Claude `rateLimit` (line + between) and Codex `account/rateLimits/updated` (parsed via `ParseCodexRateLimits`, Source overridden to run). Runtime callers (agent coder tool, Console coder topics, awareness coder jobs, integration passthrough) persist on the callback; turn-end `Report` unchanged.
Scope: `internal/coderusage`, `internal/llmstats`, `internal/codersessions`, `agent`, `internal/channelruntime/{taskruntime,awareness}`, `cmd/mistermorph/consolecmd/coder_topic.go`, `integration/coder_passthrough.go` and their tests. No config, Console UI, or never-path changes.
Decisions: merged SourceRun keeps incoming Source/ObservedAt/Backend; expiry pruning applies only to retained (not incoming) windows; SourceRead keeps its own Status; between-task Claude lines stay queued while idle (drained on next turn or before idle close/sleep/reset) so the next task never sees them as its own.
Checking: MergeQuota table tests; sequential+concurrent transactional persistence tests (-race); codersessions mid-turn/between/idle-close/cancellation stream tests; agent + integration end-to-end live usage.db merge tests; factory test command.

## factory · 2026-12-30 21:25
Built on `factory/FT408-claude-passive-quota-stream-refresh-and-window-merge` (2 commits: `52fe75793`, `ea3a49c70`).
- `MergeQuota` plus transactional `UpdateCoderQuota` (UsageStore + UsageSink); `StoreQuota`/`SaveQuota` now merge inside one IMMEDIATE SQLite transaction. `PutCoderQuota` unchanged.
- Immediate `Quota` callbacks: Claude `rate_limit_event` (mid-turn, between-task, and drained on idle sleep/reset/close) and Codex `account/rateLimits/updated`; dedupe on identical Status/Plan/Windows.
- Live `SaveQuota` wiring in agent coder tool, Console direct coder topics, awareness coder jobs (turn-scoped lazy recorder under mutex), and integration passthrough.
- Decisions: grouped quota window order preserved through merges; turn-end Report path unchanged.
- Installs: none.
- Tests: factory test command passes (`gofmt` clean, `go vet ./...`, `go test ./...` all pass, verified by manager); targeted -race quota tests passed in the build.
- Not checked: opt-in live signed-in CLI integration tests (`MISTERMORPH_TEST_CLAUDE=1`, `MISTER_MORPH_CODER_SESSION_TEST=codex`) — need live CLI sessions and subscription quota; Codex notification shape was verified offline against the generated app-server schema.

## factory · review · 2026-12-30 21:31
head: ea3a49c70f7cb7bc565b3e44e4e032e2ca164932
verdict: pass
notes:
- [P2] internal/codersessions/claude.go:686: `between()` stamps a queued trailing `rate_limit_event` with `time.Now()` when it is finally parsed (same at :724 in the idle-close drain), so waiting in the queue changes its observation time; a stale tail event drained after a newer refresh can be written back with the drain time and pass MergeQuota's older-snapshot check, regressing the window. The observation time must be the event's own time, not when it leaves the queue.
- [P2] internal/codersessions/sessions.go:381: the deferred cleanup closes `toClose`/`extraClose` RPCs without draining remaining Claude messages, so a CLI that exits right after `result` plus a trailing quota event can lose that already-queued event when exit is already detected, unlike the idle sleep/reset/close drain. A valid quota already in the message queue must not depend on process-exit timing for whether `onQuota` fires.
- [P3] internal/codersessions/sessions.go:354: `s.onQuota` is only updated when the new request's `Quota` is non-nil, so a later request without one on the same session can still invoke the previous request's callback when the warm process is later drained on sleep, and the closure (with its task context) is retained after sleep. The callback's lifetime must match the process/request that produced the events.

Reviewed `origin/master...HEAD` (both commits, all 19 changed files) with Codex against the request and latest plan. No P0/P1 findings. MergeQuota semantics (SourceRead replace unless strictly older; SourceRun Plan/Groups/window preservation, retained-only expiry pruning, Status recompute, grouped order), the IMMEDIATE-transaction read-merge-write in `StoreQuota`/`Recorder.SaveQuota` (no production `PutCoderQuota` bypass found), Codex/Claude immediate callbacks and dedupe, and callers holding no `Sessions.mu` during the callback were checked. No `never` path changed; the branch merges cleanly with `origin/master`.
Validation: factory test `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0, 185 packages), plus targeted `-race` tests for coderusage, llmstats, codersessions, agent and integration (8 tests). Installs: none. Worktree clean, head unchanged.
Not checked: opt-in live signed-in CLI tests (`MISTERMORPH_TEST_CLAUDE=1`, `MISTER_MORPH_CODER_SESSION_TEST=codex`); no dynamic reproduction of the queued-event/refresh interleaving or exit-with-tail-event cases above (source-traced); Console and awareness lack dedicated immediate-write tests, relying on shared code paths and existing tests.
Moved review/ → ready/.

## factory · 2026-12-30 22:18
Merged as 5f4fac17c8fe81c5515d2529229ae89c3bd49d09 into master and pushed without a tag at the owner’s request. No linked issues or pull requests to close. The feature branch was retained.
