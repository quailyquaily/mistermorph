---
branch: factory/FT304-todo-default-llm-route-awareness
round: 2
---
# Console TODO: the default model it shows is the main loop's, not the one jobs run

## lyric · 2026-12-14 07:15

> "这个 bug 的修复工作加到 new/"

Found while investigating how a scheduled job picks its LLM profile when it names none (`internal/channelruntime/awareness/run.go:525-596`, checked against `origin/master` @ `a96ba116`).

### Current behavior

- **A job that names no profile runs the `awareness` route.** `runAwarenessTask` (join point `awareness/run.go:118`, per-task chain `:539-575`) resolves, in order: the job's own `llm_profile` (`ResolveLLMRouteWithProfile`, purpose `awareness`, or `think` when the content starts with `/think`); then `RoutePurposeThink` for a `/think` job; then `RoutePurposeAwareness`; and `routeTargetForPurpose` (`internal/llmutil/routes.go:446-456`) falls from `awareness` to `heartbeat` and, when both are unset, to the built-in `default` (`RouteProfileDefault`, the top-level `llm.*` fields). Jobs never resolve `main_loop`; a session `/models set` override applies only to `purpose == "main_loop"` (`internal/channelruntime/local_runtime.go:356-364`), so it never reaches a job.
- **On this machine that is a different model from the main loop's.** `/opt/morph/config/config.nest.yaml`: `llm.routes.main_loop.profile: privacy` -> `qwen4-35b-a3b-ultra`, while `llm.routes.awareness.profile: ds` -> `deepseek-ai/DeepSeek-V4.1-Flash`. A job that names no profile runs on `ds`, and nothing on the TODO page says so.
- **`GET /todo/tasks` answers the main loop's route as the default.** `runtimeLLMProfiles` (`internal/daemonruntime/server.go:1499-1525`) sets `catalog.Default` from `values.InferenceProvider` / `values.Model` and then overwrites both from `ResolveRoute(values, llmutil.RoutePurposeMainLoop)` (`:1513`). `handleTodoTasks` (`:1586-1623`, and the same body on PUT at `:1672-1705`) answers it as `llm_default_route`. So the Console's "None" row shows the model of the route jobs never take.
- **The Console then says it in three places, all from that field.** The editor's profile picker's "None" row subtitles it (`web/console-nsh/components/todo/todo-state.ts:361-362` -> `todo-model.js:1939-1944 llmProfileMenuItems`); the picker's vendor icon for that row comes from it (`modelVendorMeta(modelName)`, `lib/core/model-vendor.js:69`); and every TODO topic's model row in the chat sidebar does, because `cronTopicModels` (`lib/core/chat-cron-topics.js:62-81`) falls back to `data.llm_default_route` for a job whose `llm_profile` is empty or names a profile that is no longer configured - which is exactly what the runtime falls back to, so this one cannot simply be dropped: it has to keep answering *a* default, just the right one.
- **The per-topic record is right.** `recordCronTopicRun` -> `ConsoleFileStore.SetCronTopicRunModel` (`cmd/mistermorph/consolecmd/local_runtime_topic_title.go:105-111`, `internal/daemonruntime/console_store.go:1048-1072`) stores what the run actually used (`TopicRun.Provider`/`Model`, filled at `awareness/run.go:602-614` from the resolved route), so after the first run `llm_provider`/`llm_model` on the topic are correct and only the pre-run fallback is wrong - the same field the job-references feature and the topic row rest on.
- The system row `__heartbeat__` (`internal/cron/heartbeat.go:9-16`, filled by `todoSystemTasks`, `server.go:1469-1481`) carries no `llm_profile` either, so the Heartbeat editor's "None" row shows the same wrong model.

### Required changes

1. **`internal/daemonruntime/server.go` - `runtimeLLMProfiles` (`:1499-1525`):** stop describing `catalog.Default` as the main loop's route; keep `catalog.Default` derived from the built-in default profile (top-level `llm.*`, name `llmutil.RouteProfileDefault`, as `llmutil.ResolveProfile`/`RouteProfileDefault` mean it) and resolve the default **awareness** route (`llmutil.RoutePurposeAwareness`) for the model jobs actually run. Carry it both ways: a new field on `runtimeLLMProfileCatalog` (e.g. `jobs_default_route`) so one flat, already-byte-compatible field is not silently misread, and keep the meaning of a job's default documented where the two differ. A `privacy` route already has its own key (`catalog.Privacy`, `:1525-1533`) - treat a job's default the same way, and leave `llm_default_route` in the payload as the built-in default profile so the empty-profile row is honest either way. `runtimeLLMProfiles` is also used by the settings/LLM page (`server_routes_system.go:137`); check that page does not depend on `Default` being the main loop's.
2. **`internal/daemonruntime/server.go` - `handleTodoTasks` (`:1598-1623` GET, `:1676-1705` PUT):** answer the new field beside `llm_default_route`. Keep the two payloads (GET and PUT) in step; the test below pins both.
3. **`web/console-nsh/components/todo/todo-state.ts` (`:249`, `:361-362`, `:889`)** and **`components/todo/todo-model.js` (`:1939-1960 llmProfileMenuItems`)**: read the new field for the "None" row's subtitle and vendor icon, and keep `llmDefaultRouteModel` only if it still has a reader - if the None row is its only user, rename it (`llmJobsDefaultRouteModel`) rather than keep a second name for one value. The row's i18n keys (`todo_llm_profile_none` and any editor hint that names the model) need the same review: they say the item runs {model}, which must name the job default.
4. **`web/console-nsh/lib/core/chat-cron-topics.js` (`:62-81 cronTopicModels`)**: fall back to the new field (a job's default), not the main loop's route, so a TODO topic shown before its first run names the right model in the sidebar (`cronTopicModelText`, `:88-95`). A topic that has run keeps its recorded pair, higher priority than the fallback.
5. **Docs:** `docs/runtime-api.full.openapi.yaml` (`:6251` `llm_default_route`) and the TODO feature doc under `docs/` describe the field; add the new one with its meaning and the awareness -> heartbeat -> default fallback. English only.

### Acceptance criteria

- With the live shape `main_loop.profile: privacy`, `awareness.profile: ds` and a job that names no profile, `GET /todo/tasks` names `ds`'s model (and provider) in the jobs' default field, and the Console's "None" row in the TODO editor subtitles and draws the vendor icon of that model - not `privacy`'s.
- A job that names a profile keeps that profile's model in the editor; a job that names one no longer configured shows the default, which is the same value the runtime falls back to (`cronTopicModels`' contract).
- A TODO topic with no run yet, shown in the chat sidebar, names the model a job with no profile would run (`ds`), not the main loop's.
- After a run, the topic's model row still comes from the run's own record (`SetCronTopicRunModel`), unchanged.
- Heartbeat's editor shows the same job default.
- `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes, including `internal/daemonruntime/server_todo_tasks_test.go` (its `llm_default_route` expectation at `:136-140` moves under the new field with `llm.routes.awareness.profile` set in the fixture, proving the two routes are told apart), and `nsh check` plus `web/console-nsh/scripts/test.sh` for `todo`, `chat-topics`, `chat-cron-topics.test.mjs` and the sidebar suite.

### Notes

- Reading the chain: `llmutil.ResolveRoute` (`internal/llmutil/routes.go:175-235`) resolves an empty route policy's profile to `RouteProfileDefault` - the top-level `llm.*` fields, not an entry in `llm.profiles`; a profile name that is not configured is not an error to the runtime, it logs `cron_llm_profile_invalid` (`awareness/run.go:556-566`) and falls through to the routes. Whatever the Console shows as the default must match exactly that fallback, `awareness` -> `heartbeat` -> built-in default, or the next layer (the job-references output, the sidebar row) will disagree with the runtime.

## factory · plan · 2026-12-14 08:48
**Behaviour.** `runtimeLLMProfiles` keeps `catalog.Default` as the main loop's route (so `GET /llm/profiles` and the chat composer are unchanged) and adds `catalog.BuiltinDefault` (the built-in default profile, top-level `llm.*`, `json:"-"`) plus an optional `jobs_default_route` option resolved from `RoutePurposeAwareness`, which itself falls awareness → heartbeat → built-in default. `handleTodoTasks` (GET and PUT) answers `llm_default_route` from `catalog.BuiltinDefault` and `jobs_default_route` from the awareness route when it is configured. The Console subtitle/icon for the "None" row and the chat sidebar's pre-run topic row read `jobs_default_route`, falling back to `llm_default_route`; a topic that has run keeps its recorded pair.

**Scope.** `internal/daemonruntime/server.go` (catalog struct, `runtimeLLMProfiles`, `handleTodoTasks` GET+PUT), its test file, `web/console-nsh/components/todo/todo-state.ts`, `components/todo/todo-model.js`, `lib/core/chat-cron-topics.js` and their tests, and the docs (`docs/runtime-api.full.openapi.yaml`, `docs/runtime-api.md`, `docs/console.md`). Left out on purpose: the runtime's own route resolution (`internal/llmutil`, `internal/channelruntime/awareness`) — already right; `catalog.Privacy`, `llm_default_route`'s meaning on `GET /llm/profiles`, and `SetCronTopicRunModel` are untouched.

**Decisions.** Keep `llm_default_route` (top-level `llm.*`) rather than redefine it: renaming breaks byte compatibility and blurs the meaning. Add the awareness route as a separate optional field, the way `privacy` already has its own. Read the fallback on the Console side so an older runtime still renders.

**Checking.** `internal/daemonruntime/server_todo_tasks_test.go` gets a fixture whose `main_loop` and `awareness` profiles differ, asserting `llm_default_route` is the built-in default and `jobs_default_route` the awareness profile on both PUT and GET, plus a heartbeat-fallback and an omitted-when-unset case. `nsh check` and `web/console-nsh/scripts/test.sh` for the todo, profile, cron-topic and sidebar suites. `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-14 08:49
Built on `factory/FT304-todo-default-llm-route-awareness` from `origin/master` @ a96ba116; branch pushed. Commit ca786ca0 "fix(console): show the awareness route as the default model for TODO jobs".

What changed:
- `internal/daemonruntime/server.go`: `runtimeLLMProfileCatalog` gains `BuiltinDefault` (`json:"-"`, the top-level `llm.*` default profile) and an optional `JobsDefaultRoute *runtimeLLMProfileOption` (`json:"jobs_default_route,omitempty"`), with a helper shared with `Privacy`. `runtimeLLMProfiles` keeps `Default` as `RoutePurposeMainLoop` (so `GET /llm/profiles` and the chat composer are unchanged) and fills `JobsDefaultRoute` from `RoutePurposeAwareness` when that route is configured. `handleTodoTasks` GET and PUT answer `llm_default_route` = `BuiltinDefault` and, when set, `jobs_default_route`.
- `internal/daemonruntime/server_todo_tasks_test.go`: the round-trip fixture now sets distinct `main_loop`/`awareness` profiles and asserts `llm_default_route` is the built-in default and `jobs_default_route` the awareness profile on PUT and GET; added the heartbeat-fallback and the omitted-when-unset cases.
- `web/console-nsh/components/todo/todo-state.ts` + `todo-model.js`: `llmDefaultRouteModel` renamed to `llmJobsDefaultRouteModel`, filled from `jobs_default_route?.model` with fallback to `llm_default_route?.model`, driving the "None" row's subtitle and vendor icon.
- `web/console-nsh/lib/core/chat-cron-topics.js`: `cronTopicModels` prefers `jobs_default_route` over `llm_default_route`; a configured profile and a run's recorded pair keep their priority.
- Tests: `chat-cron-topics.test.mjs`, `tests/todo.test.tsx`, `tests/chat-topics.test.tsx`.
- Docs: `docs/runtime-api.full.openapi.yaml`, `docs/runtime-api.md`, `docs/console.md`.

Decisions: keep `llm_default_route` as the built-in default and add `jobs_default_route` rather than redefine it; verify the settings/LLM page (`server_routes_system.go`) still expects `Default` = `main_loop` (it does — `server_llm_profiles_test.go` asserts it), so the chat composer is not regressed.

Installs: none.

Test result: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (run with umask 0022; under the environment's default umask 0077 an unrelated `cmd/mistermorph/skillscmd` mode assertion fails, and it is not from this change). `nsh check` passes; `chat-cron-topics.test.mjs` (4/4) and 16 Console test files via `scripts/test.sh` pass.

Not checked: the full Console test suite and the headless-web tests; only the TODO, profile, cron-topic and sidebar suites were run. The UI change was not looked at in a browser.

Nothing written outside the worktree and its TMPDIR, other than shared build caches.

## factory · review · 2026-12-14 09:05
head: ca786ca015fbcbd4003cb4ca38739bc5a16f3b34
verdict: fix
fix:
- [P1] docs/runtime-api.full.openapi.yaml:6271: the new `jobs_default_route` description is an unquoted plain scalar containing "configured): resolved"; the colon+space makes the whole OpenAPI file fail to parse. Quote the description (or use `>-`, or replace the colon with a comma).
notes:
- [P3] internal/daemonruntime/server_todo_tasks_test.go:186 and :239: both new subtests give the main_loop profile `inference_provider: "ollama"`, which the resolver rejects, so main_loop never resolves and the main loop's default silently equals the built-in one; the `llm_default_route` assertions there cannot tell the two apart. Use a valid provider such as `xai`. (TestTodoTasksRouteRoundTrip does catch the bug on PUT, so this is weak coverage, not a gap.)

## factory · 2026-12-14 09:26
Fix round 2 on `factory/FT304-todo-default-llm-route-awareness`; branch pushed, head 48bfa158.

Fixes the review's P1 and P3.
- P1 `docs/runtime-api.full.openapi.yaml`: quoted the `jobs_default_route` description (single quotes), so the plain scalar no longer contains a bare `: ` after folding. Verified the file parses: `python3 -c "import yaml; yaml.safe_load(open('docs/runtime-api.full.openapi.yaml'))"` — it parses now, and the pre-fix revision fails with `ScannerError: mapping values are not allowed here` at line 6271.
- P3 `internal/daemonruntime/server_todo_tasks_test.go` (~:186, ~:239): the `privacy` (main_loop) profile's `inference_provider` changed `ollama` → `xai`, so main_loop resolves and the `llm_default_route` assertions can tell it apart from the built-in default.

Commits: `1b69672e fix(docs): quote jobs_default_route description in OpenAPI spec`, `48bfa158 test(daemonruntime): use valid provider for main_loop in todo route tests`.

Installs: none. Test result: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (umask 0022; ~2m38s first run, then cached), plus a focused `go test -count=1 -run TestTodoTasksRoute ./internal/daemonruntime` pass.

Not checked: no Console sources changed this round, so `nsh check` / `scripts/test.sh` were not re-run (they passed in round 1). The UI change was not looked at in a browser.

Nothing written outside the worktree and its TMPDIR, other than shared build caches.

## factory · review · 2026-12-14 09:57
head: 48bfa158bb76caba392851dbe98e8fa3078552b6
verdict: pass
notes:
- [P3] internal/daemonruntime/server.go: `jobs_default_route` is omitted when the awareness route names a profile that is not configured, so the Console falls back to the built-in default; the runtime errors on that job instead of falling back. Pre-existing shape, same as `privacy`, and not part of this request.
- [P3] a `/think` job with no profile runs the `think` route, but the Console still shows the awareness default before its first run. Outside the item's acceptance criteria.

Checked: `origin/master...HEAD` (base a96ba116, head 48bfa158), all 11 changed files and both rounds. The round-1 P1 (OpenAPI file did not parse at ca786ca0, parses at HEAD) and P3 (test fixture's main_loop profile now resolves, so the two defaults are told apart) are fixed — reverting the vendor or the route makes the round-trip test and both new subtests fail. `test` (gofmt, vet, `go test ./...`) passes on a fresh run; `nsh check` passes and `scripts/test.sh` on 13 affected Console test files has 0 failures; `chat-cron-topics.test.mjs` 4/4 when run directly. Six resolving route shapes all gave `jobs_default_route` the same profile and model as the runtime's awareness route. Nothing written outside the worktree and its TMPDIR; the worktree is clean. No installs.

## factory · 2026-12-14 10:06
Shipped in v0.3.188: merged into `master` as `e9ccf87cb` (`--no-ff`), tag `v0.3.188` pushed with it.
- Tests on the merged `master`: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (178 packages, 0 failures, umask 0022); `nsh check` passed; the affected Console files (`mobile-bottom-nav`, `mobile-nav-morph`, `todo-job-bar`, `todo`, `chat-topics`) and `chat-cron-topics.test.mjs` passed.
- Linked issues/PRs: none. Branch kept: `ship` lists no `clean` action, so merged `factory/` branches are not deleted.
