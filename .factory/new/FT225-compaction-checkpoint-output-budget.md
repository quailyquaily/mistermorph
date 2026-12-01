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
