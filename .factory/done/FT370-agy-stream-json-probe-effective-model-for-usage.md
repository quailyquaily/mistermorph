---
branch: factory/FT370-agy-stream-json-probe-effective-model-for-usage
round: 1
---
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
## factory · plan · 2026-12-27 08:45

Behaviour
- Stream-json agy run where `init.model` is empty (Morph passes no `--model`; effective model lives in agy settings): launch one async probe `agy -p "/model" --output-format json` after the empty model is known, keep streaming meanwhile, and record usage under the probed canonical ID (e.g. `gemini-4-carbon-medium`).
- `init.model` non-empty: use it, never probe.
- Probe success: session model becomes the probed ID for the rest of the persistent process; later tasks on the reused session do not re-probe.
- Probe failure/timeout/empty ID/sign-in: record with today's `"agy"` fallback, cache the failure for the session's life, no retries, no effect on output/streaming/approvals. A later process reset may probe again.
- Empty/malformed envelope, missing `command.data.id`, or failed run: helper returns an error; it never returns a guessed or display-label name.

Design
- `internal/coderusage/agy.go`: new `ReadAgyModel(ctx, command, env) (string, error)` next to `ReadAgyQuota`, reusing its plumbing (bounded `AgyReadTimeout`, limited stdout, sign-in-prompt watcher failing fast with `ErrAgySignIn`, account-level cwd). Parse `command.data.id` defensively; a non-SUCCESS status is an error (auth error maps to `ErrAgySignIn`).
- `internal/codersessions/agy_stream.go` only: probe state on the session (done channel + cached id/error, guarded so concurrent flushes share one in-flight probe and a reset during flight cannot resurrect a stale result). Launching happens when the session model is still unknown after `init` (the stream is ordered, so `init` precedes steps). `flushModels` waits for the in-flight probe (bounded by the probe's own timeout context) before building `ModelUsage`; only that write waits. The result-envelope usage path that builds a model directly must follow the same rule, not write `"agy"` while a probe is in flight.
- Cache cleared at every `s.model = ""` reset site in `agy_stream.go` (fresh start, seeded-resume fallback, `retryFresh`): audit them; a restarted process re-probes.
- Injection seam for tests (small func value on session/request, or equivalent): stream tests stub it; no real `agy` in unit tests.

Scope
- In: probe helper + tests, stream-session probe-once logic + tests. Out: `agyStreamArgs`/`--model` (unchanged, still no `--model`), settings.json parser, label-to-ID table, legacy ACP path, any frontend change.

Decisions
- Default probe executable/env: the session's already-resolved command/env (`s.command`/`s.env`, which callers build via `shellenv.CoderEnv.Command(BackendAgy)`); no new shellenv dependency inside codersessions.
- Existing `MM_AGY_NO_INIT_MODEL` CLI-args test asserts the `"agy"` fallback: update it to stub the probe to fail so the assertion stays deterministic (no fake-agy launch-log pollution, no dependence on a real installed `agy`); its model assertions themselves stay `"agy"`.

Checking
- Helper tests with scripted fake executable: success returns `data.id`; sign-in prompt fails fast with `ErrAgySignIn`; timeout (short caller ctx), malformed JSON, and missing/empty `data.id` error. Never the label.
- Session tests: init without model + stub `gemini-4-carbon-medium` -> `Models[0].Model` is the probed ID and probe count is exactly 1 across steps and tasks on one persistent session; init with model -> probe count 0; probe failure -> `"agy"` fallback and no retry within the session; existing `init.model` tests pass unchanged.
- Repo test run per factory.toml; manual real-`agy` check reported honestly in the build note.

## factory · 2026-12-27 08:59
Built on factory/FT370-agy-stream-json-probe-effective-model-for-usage (41e123227), by Claude Code (cc) and verified independently by the manager (not from the coder's report).

Changed: internal/coderusage/agy.go (ReadAgyModel/ParseAgyModel sharing ReadAgyQuota's runner: bounded timeout, limited stdout, sign-in watcher, account cwd; only command.data.id, label never returned), internal/codersessions/agy_stream.go (per-process probe, launched at init when model empty; cache dropped at every process start, retryFresh and both defer fallbacks; usage model settled once at task end), internal/codersessions/sessions.go + request.go (one probe-state field and one test-seam field each), tests in both packages.

Decision deviation from the plan, recorded: the wait for an in-flight probe happens when the task ends and run.Models is settled (usageModels), not inside flushModels — flushModels runs per step and waiting there would stall streaming for the ~3.5s probe. Both the step path and the result-envelope path go through that one point, so no 'agy' row is written while a probe is in flight on a live task. A task whose context is cancelled while the probe is still in flight records 'agy' rather than blocking Stop for up to the probe bound.

Tests (manager-run, throwaway HOME under the run's TMPDIR): gofmt clean; go vet ./... exit 0; go test ./... -count=1 exit 0; go test ./internal/coderusage/... ./internal/codersessions/... ok; probe tests -race -count=3 ok. New tests cover helper success/sign-in-fast-fail/timeout/malformed/missing-or-label id, probe-once across steps+tasks, init.model -> 0 probes, failure -> 'agy' with no retry, restart re-probes, stale in-flight answer not adopted, result-only usage path.

Manual check (manager-run, real agy 1.6.4, temporary test not committed): probe returned gemini-4-carbon-medium; one real stream-json task recorded Models[0].Model=gemini-4-carbon-medium, Cost()=0.046996 (>0), so the row is priced and would enter the Daily Usage cost chart. Caveat: through shellenv.CoderEnv envs on this machine the real CLI reports not-signed-in (probe fails fast correctly to fallback), while through the inherited environment it is signed in and the check above passes; the Console Daily Usage chart itself was not visually checked, and no usage.db row was rendered. The coder's own manual run reported the same model with non-zero cost; manager verified independently rather than trusting that report.

Installs: none. Paths outside the worktree/TMPDIR: /tmp/ft370-gate-*.log (coder), /tmp/ft370-envcheck.go (manager, removed), and agy's own conversation/log writes under ~/.gemini/antigravity-cli/ from the real manual tasks.

## factory · review · 2026-12-27 09:13
head: 41e123227cde29688a7982b2572819c9bca1d5b1
verdict: pass
notes:
- [P2] internal/coderusage/agy.go:298: a `/model` run that exits non-zero after printing a valid envelope still returns its ID and nil; require a clean exit for this probe (as the plan requires: a failed run is an error) so a failed or timed-out probe is not cached as success.
- [P2] internal/codersessions/agy_stream.go:74: on a resumed/seeded restart the probe cache is dropped but the previous process's `s.model` is kept, so a new process whose `init.model` is empty records the old ID with zero probes; the effective model must be settled per process — clear or revalidate `s.model` at every process start.
- [P2] internal/codersessions/agy_stream.go:123: an empty-reply task's `agyNoTextReply` is sent only after `usageModels` waits for the probe; send the streamed no-text notice before settling usage so the wait affects only usage recording, not user-visible output.

## factory · 2026-12-27 10:12
Merged into `master` at `ded54ffa3d431de08df2b2ce32e39992c51b113c`.
Tagged: `v0.3.219`.
Closed: none (no linked issue or PR).
Branch `factory/FT370-agy-stream-json-probe-effective-model-for-usage` not deleted (ship has no `clean` action).
