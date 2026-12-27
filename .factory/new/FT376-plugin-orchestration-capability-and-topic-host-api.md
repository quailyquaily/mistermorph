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
