---
branch: factory/FT225-compaction-checkpoint-output-budget
round: 1
---
# Raise the context-compaction checkpoint output budget and decouple it from the timeout

## lyric · 2026-12-01 09:41
按照 cc 的建议，add to factory new/

## factory · plan · 2026-12-01 09:50

### Request

Context compaction (the "checkpoint" step) keeps failing with
`openai responses incomplete: max_output_tokens`, and the failure also took down
an `awareness.cron` run (5/5 retries exhausted, `llm call failed at step 39`).
The checkpoint request's output budget is too small, and raising it alone would
just trade the truncation for a timeout. Fix the budget, decouple it from the
input estimate, and widen the timeout for this call. Based on cc's analysis
(cc recommended `min(16000, OutputReserve)`, conservative `min(8192, OutputReserve)`).

### Current state (verified on master 88e34339)

- The checkpoint request sets `parameters["max_tokens"] = checkpointMaxOutputTokens(decision.OutputReserve)`
  (`agent/context_compaction_engine.go:333-338`, with a `<=0` fallback of 4096).
- `checkpointMaxOutputTokens` (`agent/context_compaction_config.go:104-111`) is
  **hard-capped at 4096**: `if outputReserve > 4096 { return 4096 }`.
- `defaultContextOutputReserve` (`agent/context_compaction_config.go:91-102`)
  clamps the reserve to `[4096, 32768]`, then to `window/2`.
- `InputLimit = window - OutputReserve` (`agent/context_compaction_config.go:60`);
  a checkpoint output `<= OutputReserve` does not add window pressure.
- The compaction-call timeout is the provider's default
  `llm.request_timeout = 90s` (`internal/configdefaults/defaults.go:15`), and the
  checkpoint call is **not** streamed (`agent/context_compaction_engine.go` uses
  `e.client.Chat`, no streaming), so the 90s wall applies to the whole response.
- `agent/context_compaction_engine.go:482` computes
  `target = estimatedInput - desiredInput + checkpointMaxOutputTokens(decision.OutputReserve)`.
  The `+ checkpointMaxOutputTokens(...)` term estimates the **retained JSON** and
  does not include reasoning tokens.
- `agent/context_compaction_engine.go:93` and `:335` fall back to 4096 when the
  window (hence `OutputReserve`) is unknown.
- Validation limits the checkpoint to 64 KiB total / 16 KiB per string
  (`agent/context_compaction_checkpoint.go:14-15`), far above what 4096 output
  tokens allows; the checkpoint arrays are unbounded and image paths must be
  preserved verbatim (`:163`).
- Observed: local checkpoints max 10,991 B (~2.7-3.7K tokens); 116 successful
  compactions in usage.db show p50=1726, p95=3737 (survivor bias: failures are
  not recorded). Compaction inherits the run's reasoning effort
  (`agent/context_compaction_engine.go`, message build around `message.go:121`),
  and on the Responses API reasoning and output share the `max_tokens` budget.

### Required behavior

1. **Raise the checkpoint output cap.** Replace the hard 4096 ceiling in
   `checkpointMaxOutputTokens` with `min(target, OutputReserve)` where `target`
   is the chosen value. Default `target = 8192` (conservative; ~1.4x the largest
   observed checkpoint). Make it configurable so it can be set to 16000 when the
   runtime can afford the extra reserve. The result must still never exceed
   `OutputReserve`.
2. **Widen the timeout for the checkpoint call.** Raise the effective
   `request_timeout` for this call (for example 150-180s), or give the
   compaction scene its own timeout. Without this, a higher cap turns
   `max_output_tokens` truncation into a timeout, which retries the same way. The
   timeout change must not alter `llm.request_timeout` for normal chat requests.
3. **Decouple the retained-JSON estimate from the output cap.** The
   `+ checkpointMaxOutputTokens(...)` term at `context_compaction_engine.go:482`
   should estimate the **retained JSON only** (excluding reasoning) and must not
   grow just because the output cap was raised; otherwise the input side would be
   compacted ~4K-12K tokens more than needed. Introduce a separate constant or
   helper for the retained estimate and use it there.
4. **Unify the unknown-window fallbacks.** The 4096 fallbacks at
   `context_compaction_engine.go:93` and `:335` must use the same chosen default
   so behavior is consistent when the window is unknown.
5. **Prefer reducing reasoning effort when reasoning dominates.** Before fixing
   the number, capture the reasoning/output token split of a failing checkpoint
   request; if reasoning is the majority, lowering the compaction effort is the
   correct fix and the cap stays modest. Add that split to the compaction failure
   log so the decision is evidence-based. (If the split cannot be obtained, the
   default in item 1 stands.)

### Acceptance

- A checkpoint whose JSON needs more than 4096 output tokens no longer returns
  `incomplete: max_output_tokens`; it either completes or, if it truly exceeds
  the new cap, reports a distinctly logged reason.
- No retry storm: an `awareness.cron` run under the same compaction load does not
  exhaust all retries with `max_output_tokens`.
- `target` in `context_compaction_engine.go:482` does not change when only the
  output cap changes (verified by a unit test comparing `target` before/after).
- The checkpoint call's timeout is longer than the normal chat timeout, and normal
  chat still uses `llm.request_timeout`.
- `gofmt -l .` clean, `go vet ./...`, `go test ./...` pass.
- Regression test: a checkpoint input near the observed p95 grows to a size that
  previously exceeded 4096 and now succeeds under the raised cap.

### Out of scope

- Renaming or restructuring the compaction scene (see FT224 for the `/clear`
  rename; unrelated).
- Changing normal chat `max_tokens` or the default output reserve bounds.
- Adding a new model-catalog field for `max_output_tokens` (only 18 of 115
  catalog entries are Anthropic and expose it; OpenAI/DeepSeek do not).

## factory · plan · 2026-12-01 09:55

This section replaces the 09:50 plan where they differ. Source was checked at
88e34339 (read only; no product code changed and no tests were run).
Usage figures come from a local instance's usage.db and logs, read on 2026-12-01.

### Decision

- **Checkpoint cap: `min(16000, OutputReserve)`.** When the reserve is unknown,
  use 16000. This replaces the 8192 default. It is a constant, not a config key.
- **Timeout: yes, widen it.** Each checkpoint attempt gets
  `max(profile request_timeout, 300s)`. An unset timeout stays unset, and a
  longer profile timeout is kept. Normal chat is unchanged.
- **At most 3 attempts (2 retries) per profile for the checkpoint call**, instead
  of 6. With 300s, 6 attempts could take 30 minutes of the 60-minute task;
  3 take at most 15 minutes plus backoff.

Why 16000:

- The draft's "8192 is ~1.4x the largest" uses the 5,817-token maximum, not the
  10,991-byte checkpoint it lists. Of 116 recorded checkpoints, 105 used
  `openai_codex`, which is not sent `max_tokens`. They show demand without the
  cap: only 1 of 105 exceeded 4096, and the maximum was 5,817.
- The failing requests are on `openai_resp`, where the cap does apply. Only 3
  successes are recorded there, so the tail that fails is unmeasured. 8192 is
  therefore not shown to be enough.
- One failed checkpoint was followed by three retries at about 30s intervals.
  The next recorded success had 1,832 output tokens and 5,998 input tokens. Its
  timing fits a fourth attempt at the same request (inferred: the usage row has
  no request ID). If so, JSON size was not the cause; variable reasoning is the
  likely one, and needs headroom.
- 16000 is already the unstreamed main-call budget
  (`nonStreamingMainMaxOutputTokens`, `agent/output_budget.go:13`). It is a
  ceiling, not a cost: a response that ends early costs the same. The cost is
  a runaway response, which the attempt limit bounds.
- `OutputReserve` limits the cap on small windows: 12,800 at 128,000 and 6,553
  at 65,536 (the smallest in the catalog) when the default reserve applies.

Why 300s: five of 116 successes took over 90s (maximum 121s), so a default
installation would already time out on them. The largest checkpoint (5,817) at
the slowest observed rate (22.8 tokens/s) takes 255s; 300s rounds that up. The
draft's 150-180s is too short for it. Covering all 16000 tokens at that rate
would take 702s; that is a runaway, and is meant to time out.

### Corrections to the 09:50 plan

1. **The awareness.cron failure was not a checkpoint failure.** Its retries have
   scene `awareness.cron`; a checkpoint would be `awareness.cron.context_compact`.
   The main call's last successes reached 1,048,308 input tokens, against what
   appears to be a 1,048,576 window, so almost no output room was left. FT225
   does not fix that. No proactive compaction took place. The model is not in the
   catalog, so without a configured window its window was unknown; the setting at
   the time is not known (the config file was edited at 09:53 today). Also, passive
   compaction requires `IsContextLengthError`, which this error does not match.
   A failed proactive checkpoint alone only logs a warning.
2. The fallback the draft missed is `context_compaction_engine.go:247` (manual).
   It sets the reserve to 4096, as `:93` does. All three sites must change:
   `:93` and `:247` run before `:335`, which is only a backstop.
3. The default reserve `[4096, 32768]` applies only if the main request has no
   `max_tokens`. Otherwise the reserve is that value (Anthropic catalog models:
   64000 streamed, 16000 unstreamed).
4. 90s is the default, not a fixed value; a profile can override it.
   `uniai/client.go:159` and `xaioauth/client.go:63` enforce it for each attempt.
   The Codex client forces streaming but has the same total deadline.
5. `openai_codex` never receives `max_tokens` (uniai v0.1.77,
   `openai_resp.go:230`), so the cap change cannot affect it.
6. `:482` adds the cap itself. It is not a retained-JSON estimate today;
   excluding reasoning is the intent, not the current behavior.
7. The catalog already has `MaxOutputTokens`, and `mainMaxOutputTokens` uses it.
   The 18-of-115, Anthropic-only count is right.
8. Reasoning effort is a client setting (`providers/uniai/message.go:121`),
   not a per-request one. `llm.Usage` has no reasoning count, and an incomplete
   Responses result returns an error without usage. The draft's item 5 is not
   possible in this repository alone, so it must not gate this change.
9. Percentiles: median 1,714 (draft 1,726), p95 3,737, maximum 5,817. "Survivor
   bias" holds for failures, but the cap did not truncate the 105 Codex rows.
   The 10,991-byte figure was not checked.
10. Lines: `checkpointMaxOutputTokens` is 105-113, `defaultContextOutputReserve`
    87-103, and `InputLimit` 62. The required-file check is checkpoint.go:163-170;
    it covers required image references only.

Confirmed: the 4096 ceiling, `:333-338`, `:93`, `:335`, `:482`, the 64 KiB and
16 KiB limits, 90s at defaults.go:15, and no `OnStream` on the checkpoint call.

### Required behavior (authoritative)

1. Use `min(16000, OutputReserve)`, and set the reserve at `:93` and `:247` and
   the fallback at `:335` from the same 16000 constant.
2. Keep `:482` as it is numerically: a separate helper
   `min(4096, OutputReserve)`, and 0 for a non-positive reserve.
3. If the checkpoint call fails with `IsContextLengthError` and its cap was
   over 4096, retry it once with 4096. A larger output reservation must not turn
   a checkpoint that fits today into a failure. This second call has the same
   attempt limit.
4. Add a per-request minimum timeout and a retry limit to `llm.Request`; the
   providers and `chatWithRetry` apply them. Zero values keep today's behavior.
   Fallback profiles get the same values.
5. On failure, log the cap, reserve, window, and elapsed time (no content).
6. No reasoning-effort change and no new config key.

### Acceptance (authoritative)

- Tests cover the cap for reserves 0, 4096, 6553, 12800, 16000 and 64000, and
  passive and manual compaction with an unknown window (16000).
- The release target is the same as before for equal decisions, including
  reserves 0, 4096, and 64000. A manual run (`CompactFullPrefix`) is unaffected.
- A mocked checkpoint returning `incomplete: max_output_tokens` makes exactly 3
  attempts; a normal chat makes 6. A 4096 retry happens only on a context-length
  error, and once.
- With `request_timeout` 90s the checkpoint deadline is 300s and normal chat's
  is 90s; with 900s it is 900s for both; unset stays without a deadline.
  Both provider clients and Codex are covered.
- A mocked response needing 5,000 output tokens fails at a 4096 cap and passes
  at 16000.
- `gofmt -l .` is clean; `go vet ./...` and `go test ./...` pass.

The draft's awareness.cron criterion is dropped, because of correction 1.

### Risks and follow-ups

- Some models may reject a 16000 `max_tokens` because their own output limit is
  lower; the catalog records that limit only for Anthropic (at least 64000).
  A lower run `max_tokens` lowers the reserve and so the cap.
- Fallback profiles use the cap computed from the main model's reserve.
- Separate items: treat an almost-full window as a compaction trigger, add the
  missing model window, and match "input exceeds the context window", which
  `IsContextLengthError` misses; and expose reasoning tokens in uniai usage.

## factory · 2026-12-01 10:15
Built on `factory/FT225-compaction-checkpoint-output-budget` (commit `e7779ae9`).

**Changes** (15 files, +492/-27):
- `agent/context_compaction_config.go`: added constant `checkpointMaxOutputCap = 16000`, rewrote `checkpointMaxOutputTokens` to `min(16000, outputReserve)`, added `checkpointRetainedEstimate` helper (`min(4096, outputReserve)`) to keep the release target unchanged.
- `agent/context_compaction_engine.go`: unified all three unknown-window fallbacks (proactive, manual, and compactContext) to 16000; used `checkpointRetainedEstimate` in `contextCompactionReleaseTarget`; retry once with 4096 on context-length error when cap > 4096; set `MinRequestTimeout: 300s, MaxRetries: 3` on the checkpoint request; added failure logging with cap, reserve, window, and elapsed time.
- `llm/llm.go`: added `MinRequestTimeout` and `MaxRetries` fields to `Request`.
- `providers/uniai/client.go`, `providers/xaioauth/client.go`, `providers/codex/client.go`: apply `MinRequestTimeout` per request.
- `internal/llmutil/request_retry.go`: respect `req.MaxRetries`.
- Tests: `TestCheckpointMaxOutputTokens`, `TestCheckpointRetainedEstimate`, passive/manual compaction with unknown window, release target unchanged, 4096 retry on context length error, default retry count unchanged, MinRequestTimeout flows, MaxRetries limits retries.

**Decisions**:
- Cap is a constant (16000), not a config key, per plan.
- `checkpointRetainedEstimate` keeps the release target at max 4096, decoupled from the output cap.
- 4096 retry on context-length error is a single retry, not a separate attempt sequence.
- xaioauth client clears its inner client's timeout to avoid double-enforcing the minimum.

**Installs**: none (pure Go refactor).

**Test result**: `gofmt -l .` clean, `go vet ./...` and `go test ./...` all pass.

**Not checked**: UI impact (no UI changes); real compaction under load with a failing checkpoint (requires running instance with the affected model).

## factory · review · 2026-12-01 10:27
head: e7779ae90afd7ff06baf03a3cdfbd543dfff95e2
verdict: pass

## factory · 2026-12-01 15:01
Shipped in v0.3.159: merged into master as ce08d65b.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check. The Console suite fails only `todo-calendar.test.tsx` (6 of 10), which fails the same way on master before this ship.
