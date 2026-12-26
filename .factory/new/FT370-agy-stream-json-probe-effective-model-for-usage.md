# agy stream-json: probe the effective model once when `init.model` is empty so usage rows carry the real model ID

## lyric · 2026-12-27 08:02

Owner, in their words:

> 「恩 stream json 协议可以加这个逻辑补上，加到 new/」

Context: the owner asked why coding-agent usage charts no longer show the model selected in agy
settings (Carbon) after the stream-json path became the default. Prior investigation (agy,
read-only, on `origin/master@9c02ea241`) established the chain below; this item implements the fix
in the stream-json protocol handling.

## Problem (verified on `origin/master@9c02ea241`)

1. Morph deliberately does **not** pass `--model` to agy (`internal/codersessions/agy_stream.go`,
   `agyStreamArgs`): model and permission settings come from
   `~/.gemini/antigravity-cli/settings.json`, so the effective model is whatever the user selected
   there (locally: `Gemini Carbon (Medium)`).
2. agy 1.6.4's stream-json protocol does **not** report that effective model back: `init.model`
   only echoes a `--model` command-line argument, and is omitted (`omitempty`) when Morph passes
   none. `step_update` / `result` carry no model field either. (`line()` in `agy_stream.go` only
   sets `s.model` from `env.Init.Model` when non-empty.)
3. `flushModels` (`agy_stream.go:287-303`) therefore falls back to the literal backend name:
   `model = coderusage.BackendAgy` (`"agy"`), and every stream-json coder row is recorded with
   `model='agy'`.
4. The pricing catalog has no price for `'agy'`, so those rows land with `total_cost = 0`). The
   Daily Usage panel defaults to the cost metric and filters out zero-value segments
   (`web/console-nsh/lib/core/daily-usage.js`), so Carbon runs are invisible in the default chart
   and appear only as an unpriced `agy` series in the Tokens view. The real model ID in the user's
   settings never appears anywhere.

Measured locally (2026-12-26): `agy -p "/model" --output-format json` returns the effective model
in ~3.5 s with all-zero usage (no tokens consumed):

```json
{"command":{"name":"model","data":{"id":"gemini-4-carbon-medium","label":"Gemini Carbon (Medium)","effort":"medium","is_default":false}}}
```

## Required behaviour

### 1. Model probe helper (`internal/coderusage`, new)

- Add a `ReadAgyModel`-style helper next to `ReadAgyQuota` in `internal/coderusage/agy.go`: run
  `<agy> -p "/model" --output-format json` and return `command.data.id` (the canonical model ID,
  e.g. `gemini-4-carbon-medium`).
- Reuse the quota read's plumbing rather than inventing new: same executable/env resolution
  (`shellenv.CoderEnv.Command(BackendAgy)` at the call site), same bounded timeout discipline
  (`AgyReadTimeout`), same limited-stdout and sign-in-prompt watcher (a not-signed-in CLI must
  fail fast with the existing sign-in error, not hang), same account-level working directory
  (home, else temp dir — the read is about the account/settings, not the task folder).
- Parse defensively: missing/empty `command.data.id`, malformed JSON, or a failed run is an error
  for the helper to return — never a guessed or display-label model name. (Never feed the display
  label, e.g. `"Gemini Carbon (Medium)"`, back in as a model: `init.model` would echo it verbatim
  and pricing would not match it.)

### 2. Probe once per persistent stream-json session, off the critical path

- Trigger: in the stream-json session (`internal/codersessions/agy_stream.go`) only, when the
  session's model is still unknown after process start / `init` (i.e. `init.model` empty and
  `s.model == ""`). If `init.model` is ever non-empty, use it and **never probe**.
- Launch the probe **asynchronously** as soon as the empty model is known, so user-visible output
  and step streaming are never delayed by the ~seconds a probe takes. Concurrent flushes/tasks on
  the same session must share one in-flight probe (singleflight / done-channel on the session),
  not spawn one per step.
- Cache the probe outcome **on the session** (success ID or failure) for the life of the
  persistent agy process: at most one probe per process start. The cached outcome must be cleared
  at every existing site that resets `s.model = ""` (fresh start, seeded-resume fallback,
  `retryFresh` path in `agyStream`), so a restarted process re-probes and picks up a settings
  change. Audit all `s.model = ""` sites when implementing; do not leave a stale cached ID/model
  pair after a reset.
- Persistence across tasks: a reused session that already resolved a model (from `init.model` or
  the probe) must not re-probe on later tasks.

### 3. Usage recording

- `flushModels` must not write the `'agy'` fallback while a probe is in flight without waiting
  for it: wait for the probe's result (bounded by the probe's own timeout context) before
  building `ModelUsage`. Only that usage write waits; streaming/step output must continue
  meanwhile.
- On probe success: set the session model to the probed canonical ID (as if `init.model` had
  carried it) so all rows for the session record e.g. `gemini-4-carbon-medium`. The pricing
  catalog already prices that ID, so cost becomes non-zero and the Daily Usage cost chart includes
  the runs again — **no frontend change expected**; do not add a frontend workaround for
  `model='agy'` rows.
- On probe failure/timeout/empty ID: keep today's fallback (`coderusage.BackendAgy`, `"agy"`) and
  keep the failure cached for the session's life (no per-step retries spawning CLI processes);
  the next process restart may probe again.
- Scope guard: stream-json path only. Do not change `agyStreamArgs` (still no `--model`), do not
  add a settings.json parser or a display-label→ID mapping table in Morph, and do not change the
  legacy ACP path in this item.

### 4. Tests

- Unit tests for the probe helper following the existing `agy_test.go` quota-read fakes (scripted
  fake executable): success envelope returns `data.id`; sign-in prompt fails fast; timeout,
  malformed output, and missing `command.data.id` return errors. No real `agy` invocation in unit
  tests — the build must add a small injection seam for the probe (session/task field or func
  value) so stream tests can stub it.
- Stream-json session tests:
  - `init` without `model` + probe stub returning `gemini-4-carbon-medium` → the run's
    `Models[0].Model` is the probed ID, and the probe ran **exactly once** across multiple steps
    and multiple tasks on the same persistent session.
  - `init` with `model` set → probe count is **0**, session model is the init value.
  - Probe failure → model falls back to `"agy"` and the probe is not retried within the session.
  - Existing stream-json tests that stub `init.model` keep passing unchanged.

## Acceptance

- [ ] A coder run on the stream-json path with no `--model` (settings-selected model) records
      usage rows under the canonical model ID (e.g. `gemini-4-carbon-medium`), not `'agy'`.
- [ ] The probe runs at most once per persistent agy process, never when `init.model` is present,
      and is re-run after the session/process is reset.
- [ ] Probe failure degrades to today's `'agy'` fallback with no retry spam and no effect on task
      output, streaming, or approvals.
- [ ] New unit/session tests above pass; `go test ./internal/coderusage/... ./internal/codersessions/...`
      and the repo's required test run pass.
- [ ] Manual check (report in the build note): run one agy coder task, then confirm the new usage
      row carries the settings-selected model ID with non-zero priced cost, so it appears in the
      Daily Usage cost chart.
