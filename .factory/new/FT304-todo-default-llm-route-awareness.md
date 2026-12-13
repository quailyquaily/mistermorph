---
branch: factory/FT304-todo-default-llm-route-awareness
round: 0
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
