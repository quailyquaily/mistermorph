---
branch: factory/FT376-plugin-orchestration-capability-and-topic-host-api
round: 1
---
# Plugins: `"orchestration"` capability, multi-topic host API (`morph plugins topic` & `host.topics`), idle doorbell delivery, and qualified plugin roles

## lyric · 2026-12-28 01:05

Code facts below were read at `origin/master@cec035697` (2026-12-28).

### Problem

To keep multi-agent orchestration (Board, Swarm, Lead, Legion, Sprint) 100% inside `.morph-plugin` plugins rather than in `agent.Engine`, an explicitly authorized orchestration plugin needs a sanctioned host interface to create worker conversations, check their state and spend, read bounded transcript excerpts, stop runaway workers, and ring idle workers ("Doorbell" delivery) without barging into active turns.

Today:
1. `morph plugins notify` (`cmd/mistermorph/pluginscmd/plugins.go:647-737`) can only `POST /tasks` into an existing `console:<topic_id>` via `localconsole`, with **no idle-settle guard** (sending while a worker is `running` or `waiting` immediately steers or queues instead of holding for a 4-second idle settle window), **no topic creation**, **no status/transcript/stop commands**, and no root capability gating.
2. Plugin helper roles (`agents/*.md`, `internal/plugins/agents.go`) form `plugin:<plugin>` role sets, but `internal/rolesets/resolve.go` only reads the single globally configured `avatars.role_set` / `tools.agent_role_set`. An orchestration plugin cannot spawn a worker assigned to `plugin:legion/reviewer` when the user has a different global role set selected.

### Required behaviour

#### 1. `"orchestration"` root plugin capability (`internal/plugins`, `assets/schema`, Console preview)

- Add `CapabilityOrchestration = "orchestration"` alongside `CapabilityVoice` and `CapabilityWorkspace` (`internal/plugins/plugin.go`, `canvas_claim.go`, `schema_test.go`, `assets/schema/morph-plugin.schema.json`, `assets/schema/morph-plugin.example.json`).
- Surface `"orchestration"` clearly in CLI/Console install previews (`internal/plugins/preview.go` & `web/console-nsh` plugin capability labels/i18n) so the owner sees before approving that the plugin can create, message, read, and stop conversations.
- Any call to the plugin orchestration host APIs from a plugin that is missing, disabled, or does not declare `"capabilities": ["orchestration"]` MUST fail closed with `403` (`code: "capability_not_declared"`).

#### 2. Qualified cross-role-set lookup (`plugin:<plugin>/<role>`) (`internal/rolesets`, `consolecmd`)

- Add `ResolveQualifiedRole(ctx, stateDir, pluginsEnabled, ref string) (*Role, bool, error)` in `internal/rolesets/resolve.go`:
  - Accepts `<set_id>/<role_id>` (such as `plugin:showcase/inspector` or `<custom_set_id>/auditor`), verifying that `plugins.enabled` is not `false` and that `<plugin>` is currently installed and enabled when `<set_id>` starts with `plugin:`.
- Allow topic/work-thread creation (`consolecmd` task/topic creation and the orchestration API below) to accept a qualified `role` (`plugin:<plugin>/<role>`) regardless of what `avatars.role_set` or `tools.agent_role_set` is globally set to, applying that role's system prompt, `tools` allowlist, and `model_profile` (including `coder:<backend>` profiles!).

#### 3. Sanctioned plugin orchestration API (`daemonruntime`, `consolecmd`, `pluginjs`, `morph plugins topic`)

Expose a unified, capability-checked orchestration surface at `/plugins/orchestration/...` on the local runtime (`consolecmd` / `daemonruntime`, authenticated by the runtime token and verifying `--plugin <name>` / caller plugin identity has `"orchestration"` enabled):

1. **`create`** (`POST /plugins/orchestration/topics`):
   - Request: `{ "plugin": string, "title": string, "task"?: string, "workspace"?: string, "worktree"?: "inherit" | "new", "coder"?: string, "role"?: string, "model_profile"?: string, "origin_session"?: string, "attach_plugins"?: string[] }`.
   - Creates a new Console topic (attaching `workspace`—or provisioning an isolated git worktree under `<file_state_dir>/worktrees/` when `worktree == "new"`—binding direct `coder`, qualified `role`, `model_profile`, and `attach_plugins`, and submitting the initial `task` when non-empty).
   - Response: `{ "topic_id": string, "session_id": "console:<topic_id>", "task_id"?: string, "workspace_dir"?: string }`.
2. **`send` with atomic idle Doorbell check** (`POST /plugins/orchestration/send`):
   - Request: `{ "plugin": string, "session_id": string, "text": string, "only_if_idle_ms"?: int }`.
   - Under the runtime's topic task lock: if `only_if_idle_ms > 0` (e.g. `4000` for Swarm/Board doorbell wakeup), check whether the target topic currently has any queued/running task, is `waiting` on an approval or user question, or finished its most recent task fewer than `only_if_idle_ms` milliseconds ago.
   - If not ready, **do NOT submit or steer**; atomically return HTTP `200` with `{ "delivered": false, "reason": "running" | "waiting" | "settling", "state": string }`!
   - Otherwise submit the turn and return `{ "delivered": true, "task_id": string, "session_id": string }`.
3. **`status`** (`POST /plugins/orchestration/status`):
   - Request: `{ "plugin": string, "sessions": string[] }` (up to 128 session keys).
   - Response per session: `{ "exists": bool, "state": "idle" | "running" | "waiting" | "done" | "error", "updated_at"?: string, "settled_at"?: string, "waiting_kind"?: "approval" | "question", "ask_summary"?: string, "last_reply"?: string (clipped to 1500 runes), "workspace_dir"?: string, "coder"?: string, "usage"?: { "input_tokens": int, "output_tokens": int, "total_tokens": int, "cost_usd": float64 } }`.
4. **`read`** (`GET /plugins/orchestration/messages?plugin=<p>&session_id=<s>&limit=<n>`):
   - Returns up to `limit` (default `20`, max `100`) recent user/assistant messages (`[{ "role", "text" (clipped to 4000 runes), "created_at" }]`), newest last, with any secrets redacted.
5. **`stop`** (`POST /plugins/orchestration/stop`):
   - Request: `{ "plugin": string, "session_id": string }` → cancels any active run / direct-coder turn in that topic cleanly (`{ "stopped": bool }`).

#### 4. Wire into `morph plugins topic` CLI & `moejs` `host.topics`

- **CLI (`cmd/mistermorph/pluginscmd/topic.go`)**:
  - `morph plugins topic create|send|status|read|stop --plugin <name> ...` (defaulting `--plugin` from `$MORPH_PLUGIN_NAME` when exported to plugin hooks/commands, and outputting clean JSON for scripts).
  - Automatically export `MORPH_PLUGIN_NAME=<plugin>` in `internal/plugins/hooks.go` & `canvas.go` environment maps!
- **`moejs` (`internal/pluginjs/host.go` & `assets/schema/morph-plugin-host.d.ts`)**:
  - Provide `host.topics` (`create`, `send`, `status`, `read`, `stop`) on `Host` (resolving only when the calling plugin declares `"orchestration"`, rejecting with `capability_not_declared` otherwise).

#### 5. Tests & docs

- Update `assets/schema/morph-plugin.schema.json`, `morph-plugin.example.json`, `morph-plugin-host.d.ts`, `internal/plugins/schema_test.go`, and `docs/plugins.md`.
- Add integration tests verifying:
  - `403 capability_not_declared` when a plugin without `"orchestration"` calls `/plugins/orchestration/*` or `host.topics.*`.
  - Qualified role creation (`plugin:showcase/inspector`) working even when `avatars.role_set` is unset or set to another role set.
  - Atomic `only_if_idle_ms` doorbell behavior (`running` -> `delivered: false, reason: "running"`; `waiting` -> `reason: "waiting"`; within 4s window -> `reason: "settling"`; after 4s idle -> `delivered: true`).
  - `status`, `read`, and `stop` across both native Morph topics and Direct Coder topics.

## factory · plan · 2026-12-28 03:18
Behaviour: (1) Capability: manifest accepts "orchestration" alongside voice/workspace; capability_not_declared (403) when the calling plugin is missing, disabled, or lacks it. Install previews (CLI preview.go and Console labels) name it as create/message/read/stop conversations. (2) Qualified roles: ResolveQualifiedRole(ctx,stateDir,pluginsEnabled,ref) accepts <set>/<role> incl. plugin:<plugin>/<role>; topic creation (native and direct-coder) accepts role=plugin:<plugin>/<role> regardless of avatars.role_set/tools.agent_role_set, applying prompt, tools allowlist and model_profile (incl. coder:<backend> profiles) from that role; unknown/disabled-plugin/bad refs fail with a clear 400, never silently fall back to the global set. (3) Orchestration API on the local runtime (/plugins/orchestration/... under the stripped runtime prefix): create/send/status/read/stop exactly per the lyric section's request/response shapes; send with only_if_idle_ms does check-and-submit atomically under one lock: running/waiting/settling -> 200 {delivered:false,reason,...} with nothing submitted; idle past the window (or only_if_idle_ms absent/0) -> submitted {delivered:true,task_id,session_id}. status per session: exists, state idle|running|waiting|done|error, updated_at/settled_at, waiting_kind+ask_summary (redacted, clipped), last_reply clipped 1500 runes, workspace_dir, coder, usage when the existing stores have it. read: limit default 20 max 100, role/text (4000 runes)/created_at, newest last, secrets redacted. Empty cases: unknown session -> exists:false / 404-ish read error per existing runtime style; create requires title (task may be empty = create only); >128 sessions in status -> 400. (4) CLI morph plugins topic create|send|status|read|stop --plugin <name> (default $MORPH_PLUGIN_NAME), clean JSON out; MORPH_PLUGIN_NAME exported in hook and canvas-action env. (5) moejs host.topics.{create,send,status,read,stop} resolves only with the capability, else rejects capability_not_declared.
Design: internal/plugins owns the capability constant + a fail-closed check. internal/rolesets owns ResolveQualifiedRole (store lookup, plugins.enabled gate, plugin:<p> existence/enabled gate via the plugins store it already imports). daemonruntime owns the HTTP routes + request/response types behind a new RoutesOptions.Orchestration interface (mirroring TaskTopicRoutes); non-error outcomes ride 200 bodies. cmd/mistermorph/consolecmd's consoleLocalRuntime implements it reusing submitTaskWithGeneration/submitTaskViaBus, stopTask, approvals guard, topic store/journal readers and coder usage stores — no parallel topic machinery. pluginjs Host gains host.topics delegating to an Options callback (OrchestrationFunc) supplied by whoever starts the host, because pluginjs must not import consolecmd; hosts started by consolecmd-adjacent code pass a callback that calls the same local runtime implementation in-process. Invariants: capability check runs before any topic mutation in CLI route, HTTP route and host.topics alike; doorbell check+submit is atomic for orchestration callers (one mutex in consoleLocalRuntime covering state read + submit); read/status text fields are clipped and secret-redacted before leaving the runtime; qualified-role failure never falls back to the global role set.
Scope: IN: capability+schema+example, rolesets qualified resolve + topic-creation wiring, orchestration HTTP routes + console implementation, pluginscmd topic.go CLI, MORPH_PLUGIN_NAME env, pluginjs host.topics (+host.d.ts), Console capability label/i18n only if a label table already exists there, docs/plugins.md, tests. OUT: changes to the existing notify command's semantics, new topic storage/schema beyond reusing existing metadata fields, the orchestration plugins themselves (Board/Swarm stay separate items), Console navigation changes.
Decisions: submit uses existing SubmitTaskRequest (Coder field for direct-coder topics, LLMProfile for model_profile, StartedFrom=origin_session when given); qualified role prompt/tools applied the same way direct-coder role tasks already apply a role (prompt prefix + tools restriction at run construction), its model_profile mapped onto the topic's LLM profile when the role declares one and no explicit model_profile was passed. worktree:"new" runs git worktree add under <file_state_dir>/worktrees/<topic_id> from the resolved workspace repo (400 if not a git repo); "inherit"/absent attaches the given/default workspace. attach_plugins reuses the existing per-topic plugin attachment storage if one exists; if none exists on master, store the list in topic metadata via the existing topic-meta path rather than inventing a new table, and say so in the report. usage: fill from existing per-topic/run usage stores (coderusage for direct-coder, llmstats session query if present); omit the field when unavailable instead of fabricating zeros. settled_at: last finished-task time for the topic from the runtime's task/topic records, kept in-memory in consoleLocalRuntime and seeded where cheap; document the source in code.
Checking: unit tests — capability parse/403 gate (missing, disabled, undeclared) at HTTP and host.topics level; ResolveQualifiedRole table tests (plugin set enabled/disabled, custom set, bad refs, plugins.enabled=false); doorbell integration test with a latch-controlled run proving running->delivered:false/running, waiting->waiting, inside window->settling, after window->delivered:true, and that non-delivered calls submit nothing; create with qualified role + coder backend + worktree:new in a temp git repo; status/read/stop over native and direct-coder topics (hermetic fake CLI harness as in coder_topic_test.go); CLI topic commands against a localconsole test server asserting JSON + capability refusal passthrough. Full test: test -z "$(gofmt -l .)" && go vet ./... && go test ./... ; if web/console-nsh sources change, also nsh check there and web/console-nsh/scripts/test.sh (never a whole-suite nsh test loop).

## factory · 2026-12-28 04:07
Built on factory/FT376-plugin-orchestration-capability-and-topic-host-api at 70c0ca6dc (3 commits on origin/master cec035697), pushed. Tests pass: test -z "$(gofmt -l .)" && go vet ./... && go test ./... (manager re-ran the full command — all 184 packages pass). web/console-nsh untouched, so no nsh check was needed.

What was built: the "orchestration" capability (manifest/schema/example, install-preview text, fail-closed 403 capability_not_declared gate) and MORPH_PLUGIN_NAME exported to hooks and Canvas actions; qualified role refs (plugin:<plugin>/<role> and <set>/<role>) resolved independently of the global role sets, with the role's prompt, model_profile (incl. coder:<backend>) and tools allowlist applied on topic creation; the /plugins/orchestration API (create with worktree:new provisioning under </var/lib/morph_nest>/worktrees/<topic_id>, atomic idle-doorbell send under one lock, batch status up to 128 with waiting_kind/ask_summary/last_reply redacted and clipped and usage from llmstats usage.db, read with limit default 20/max 100, stop) implemented in consoleLocalRuntime over the existing submit/stop machinery; morph plugins topic create|send|status|read|stop CLI with clean JSON; moejs host.topics wired in-process through an Options callback. Decisions: attach_plugins reuses the existing per-topic Plugins list (verified installed+enabled, 400 otherwise; no new table); usage omitted rather than fabricated when usage.db has no rows; settled_at tracked in-memory via task-update observation and seeded from persisted FinishedAt; secret redaction always-on for status/read text even when the output guard is disabled; Console has no capability label table (raw names render), so web/console-nsh was left untouched per plan. Installs: none.

Not checked: live end-to-end runs against real external coding CLIs/providers (direct-coder flows verified with the hermetic fake-CLI harness); no paths written outside the worktree/TMPDIR other than shared caches (four /tmp/ft148-* paths appeared during the run from a parallel run and were recorded in outside).
