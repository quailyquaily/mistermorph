# Runtime API

External processes can control a running MisterMorph daemon over HTTP and JSON. Two standalone OpenAPI 3.0.3 specifications describe the surface:

| Specification | Scope |
| --- | --- |
| [Control](runtime-api.control.openapi.yaml) | **12 paths, 15 operations:** health check, topic creation, task submission, authoritative task status/results (`GET /tasks/{task_id}`), topic history, cancellation, approval queries/decisions (`GET /approvals`, `GET /approvals/{approval_id}`, `POST /approvals/{approval_id}/approve`, `/deny`), and the Console task WebSocket. Recommended starting point for external clients. |
| [Full](runtime-api.full.openapi.yaml) | Every Control operation plus workspace management, file upload/download/preview, contacts, scheduled jobs, observability, settings, OAuth login flows, and setup repair endpoints under the `/runtime` base URL. |

- **Exact subset:** Control is a strict subset of Full (identical schemas and operation definitions), sharing the same listener and Bearer token. Neither file covers browser-only `/api` session routes.
- **Authoritative HTTP state:** WebSocket streaming is optional; always use `GET /tasks/{task_id}` for authoritative status and final results.
- **Compatibility:** Reference revision `2026-10-02` (documentation date, not a negotiated protocol version). Routes carry no `/v1` prefix; JSON objects may gain new fields, so clients must ignore unrecognized properties.

## Address and authentication

- **Console runtime URL:** Set `server.auth_token` (preferably via `MISTER_MORPH_SERVER_AUTH_TOKEN`) before starting `morph console`. Console mounts the API at `<console.base_path>/runtime` (default `http://127.0.0.1:9080/runtime`). When `server.auth_token` is empty, Console disables external `/runtime` access.
- **Bearer authentication:** Send `Authorization: Bearer <server.auth_token>` on protected requests. This token is distinct from Console browser `/api` session tokens—external clients call `/runtime` directly without `/api/proxy`, Console login, or stream tickets. Use HTTPS for remote connections.
- **Channel daemons vs. one-shot CLI:** Channel daemons with an API listener expose the shared handler at `<base>/runtime` (retaining legacy unprefixed aliases that Console does not expose; new clients should always target `/runtime`). One-shot `morph run` starts no HTTP server.
- **Capability discovery:** `GET /health` and `HEAD /health` are public when registered and report `mode` and `submit_enabled`, but do not list every optional capability. Unconfigured optional handlers typically return `503`, disabled task submission returns `405`, unregistered routes return `404`, and the task WebSocket is Console-only.

All endpoint paths below are relative to the `/runtime` base URL.

## Submit, inspect and continue a task

### Submitting and polling a task

The examples below use `curl`, `jq`, and `MISTER_MORPH_SERVER_AUTH_TOKEN`:

```bash
MORPH_RUNTIME_URL='http://127.0.0.1:9080/runtime'

curl --fail-with-body -sS "$MORPH_RUNTIME_URL/health"

MORPH_SUBMISSION=$(curl --fail-with-body -sS "$MORPH_RUNTIME_URL/tasks" \
  -H "Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"task":"Summarize the project structure.","timeout":"2m"}')

MORPH_TASK_ID=$(printf '%s' "$MORPH_SUBMISSION" | jq -er '.id')
MORPH_TOPIC_ID=$(printf '%s' "$MORPH_SUBMISSION" | jq -er '.topic_id')

curl --fail-with-body -sS "$MORPH_RUNTIME_URL/tasks/$MORPH_TASK_ID" \
  -H "Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN"
```

`POST /tasks` returns HTTP `200`:

```json
{"id":"task-example","status":"queued","topic_id":"topic-example"}
```

Poll `GET /tasks/{task_id}` for completion. Execution failures still return HTTP `200` with `status: "failed"` and `error`:

| Task `status` | Recommended client behavior |
| --- | --- |
| `queued` | Wait for execution to start. |
| `running` | Continue polling; optionally render WebSocket stream previews. |
| `pending` | Blocked on Guard approval; inspect `approval_request_id`. |
| `done` | Read `result`. |
| `failed` | Read `error` and any partial `result`. |
| `canceled` | Stopped via cancellation; partial `result` may be present. |

`TaskInfo.result` is runtime-specific JSON. Console typically populates `result.final.output` (which itself may be structured JSON rather than a string) alongside optional `trace`, `plan`, and `activity` fields.

### Topics, steering, slash commands, and message replacement

- **Creating & continuing topics:** Omitting `topic_id` on `POST /tasks` creates a new topic (auto-titled from its first message); passing an existing `topic_id` continues that conversation (unknown IDs are rejected). To reserve a `topic_id` upfront (for example, to attach a workspace before the first prompt), call `POST /topics` (optionally with `{"title": "..."}`), which returns HTTP `201` with `TopicInfo` (preserving any custom title):
  ```bash
  jq -n --arg topic "$MORPH_TOPIC_ID" \
    '{topic_id:$topic,task:"Explain the main execution path."}' |
    curl --fail-with-body -sS "$MORPH_RUNTIME_URL/tasks" \
      -H "Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN" \
      -H 'Content-Type: application/json' --data-binary @-
  ```
- **In-flight steering (Console):** Submitting plain text (without file attachments or slash commands) to a topic that already has an active run routes the text as steering input to that run—there is no separate steer endpoint. `POST /tasks` returns a separate task record that stays `running` while the model drafts an acknowledgment from the active task's context and progress, then completes `done` with that reply (or an explanation if the run was already finishing/stopping or the steer queue was full). When `steer_target_task_id` is present, continue tracking that target task for the primary outcome.
- **Slash commands** remain available in `task`. `GET /commands` lists suggestions for the composer. The Console also accepts the structured operations below.
- **Thinking** uses `POST /tasks` with `{"topic_id":"…","task":"Compare the two designs","think":true}`. This queues a separate task with the same routing and reasoning effort as `/think`. The prompt is literal, even if it begins with a slash. Omit `steer_target_child_id` when using this option.
- **Editing an earlier message (`POST /tasks/{task_id}/replace`, Console):** Body `{"task": "...", "topic_id": "..."}` permanently deletes the target message and all subsequent tasks in that topic (preserving any file references attached to the replaced message) and starts a fresh task from prior history. Returns standard submission fields plus `replaced_task_id` and `removed_task_ids`. Refusals leave history untouched: `409` if any task in the topic is `queued`, `running`, or `pending`; `404` if the message is absent (or on runtimes without message editing); `400` for slash commands or reserved topics.
- **Retry & disconnect semantics:** Submissions do not support idempotency keys—if a network drop occurs mid-`POST`, inspect `GET /topics` and `GET /tasks` before retrying. Closing an HTTP connection or WebSocket never cancels accepted tasks.

### Console task operations

The POST routes below use the same topic queue as chat commands. HTTP 200 returns a task ID. Poll `GET /tasks/{task_id}` for the outcome. An empty request body is valid. Optional JSON fields are `model`, `llm_profile`, `timeout` and `trigger`.

| Method and path | Behavior |
|---|---|
| `POST /topics/{topic_id}/clear` | **Deletes finished messages** in the topic, resets the session and clears its checkpoint. Keeps the topic and workspace. |
| `POST /topics/{topic_id}/compact` | Summarizes earlier turns into a checkpoint. Direct coding CLI topics manage their own compaction. |
| `POST /workspace/init` | Accepts `topic_id`, `workspace_dir` and `force`. Reads the existing AGENTS.md or generates it if missing. With `force: true` it regenerates and overwrites the file. Paths refer to the server. Omitting the topic ID starts a topic. |
| `GET /tasks/{task_id}/agents` | Lists child runs in spawn order as `items`. `omitted` counts discarded trace entries. |
| `GET /tasks/{task_id}/agents/{agent_id}` | Returns one child and its retained `entries`. Use the exact `id` from the list. Unknown tasks and children return 404. |

Agent inspection uses the live trace during a run and the saved trace afterwards. The trace is bounded. A task with no retained children returns an empty list.


## Pagination, cancellation and approval

### Cursor pagination

- `GET /tasks` (newest first; default `limit` `20`, range `1–200`; filterable by `topic_id` and `status`) and `GET /topics` (ordered by latest update; default `limit` `100`, range `1–200`) return `items`, `limit`, `has_next`, and optional `next_cursor`. Pass `next_cursor` back verbatim with identical filters (cursors are opaque, endpoint-specific, and reflect live state rather than a point-in-time snapshot).
- `GET /approvals` (default `limit` `20`, range `1–200`, supports `status=pending` only) returns a bounded unpaginated list without cursors.

### Cancellation and topic management

```bash
curl --fail-with-body -sS -X POST \
  "$MORPH_RUNTIME_URL/tasks/$MORPH_TASK_ID/stop" \
  -H "Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN"
```

- **Stopping tasks/topics:** Cancellation is asynchronous. When active work is found, Console returns HTTP `200` with `{"status": "stopping", "found": true}` (poll `GET /tasks/{task_id}` for terminal state); otherwise it returns HTTP `200` with `{"status": "not_found", "found": false}`. `POST /topics/{topic_id}/stop` cancels active work across an entire topic.
- **Guard approvals:** Inspect `GET /approvals/{approval_id}` and submit `POST /approvals/{approval_id}/approve` or `/deny` with optional `{"actor": "...", "note": "..."}` (the URL path ID overrides any body ID). Always check `status`, `resumed`, and `error` in the JSON response and keep polling `GET /tasks/{task_id}`—HTTP `200` alone does not guarantee resumption.
- **Topic tags, titles, layout, and deletion (Console):**
  - `PUT /topics/{topic_id}/tags` (`{"tags": [...]}`) replaces tags (`"pinned"` pins the topic to the top of the list).
  - `PUT /topics/{topic_id}/title` (`{"title": "..."}`, trimmed, max 72 chars; `400` on reserved/TODO topics) sets a custom title that auto-naming will not overwrite. `POST /topics/{topic_id}/title-suggestion` drafts a title and icon without saving.
  - `GET /topics/layout` and `PUT /topics/layout` read/write tag-view ordering (`tag_order` and per-group `topic_order` keyed by `pinned` and lowercase `tag:<tag>`).
  - `DELETE /topics/{topic_id}` returns `204` (no body), stops any running task, marks queued tasks `canceled` with error `"topic deleted"`, and removes topic context.

## Workspaces and files

All filesystem paths resolve on the **runtime server**:

- **Workspace attachment & context inspection:**
  - `PUT /workspace` attaches an existing server directory to a topic; `DELETE /workspace?topic_id=...` detaches it (reverting to the server's default `workspace_dir` without disabling workspace access).
  - `GET /topic/{topic_id}/metadata` (note singular `topic`) reports resolved workspace and context usage.
  - `GET /topic/{topic_id}/context` (Console) breaks down the topic's last main LLM request (system prompt sections, skills, tool schemas, history, current message, run steps) with token counts summing to the reported total (counted via provider tokenizer on first view when available, otherwise locally estimated).
- **Multipart uploads (`POST /files/upload`):**
  - Repeat form field `files` per file. Destination precedence: explicit `workspace_dir` -> topic workspace -> server default `workspace_dir` -> Console subdirectory under `file_cache_dir`. Duplicate filenames are auto-renamed rather than overwritten. Pass returned `dir_name` and `path` values in `file_references` on your next `POST /tasks` call (uploading alone does not start a task).
  - **Built-in size & timeout budgets** (enforced by both `/runtime` and Console `/api/proxy`, replacing the older 64 MiB limit; non-configurable):
    - Per-file limit: **128 MiB** (`134,217,728` bytes)
    - Total multipart request limit: **129 MiB** (`135,266,304` bytes; 1 MiB headroom for multipart framing/fields)
    - Exceeding either returns HTTP `413` with JSON `{ "error": "...", "code": "upload_file_too_large" | "upload_request_too_large", "limit_bytes": ... }` (oversized `Content-Length` is rejected before reading the body).
    - Parts exceeding **8 MiB** spill to temporary files during parsing and are deleted when the request finishes; uploads have a **5-minute** arrival timeout.
  - **Console proxy streaming (`/api/proxy?uri=/files/upload`):** Streams bodies end-to-end without buffering the full upload in memory, allowing up to **4 concurrent upload streams** per Console process (a 5th returns `503` with `code: "upload_busy"` and `Retry-After: 5`) and a **5-minute** upstream timeout (vs. 20 seconds for ordinary proxied calls). Fronting reverse proxies/ingresses must permit `129 MiB` bodies and `5m` timeouts.
- **Download, preview, and desktop open:**
  - Downloads and previews require `dir_name` and `path` (plus `topic_id` when `dir_name` is `workspace_dir`), jailed to the selected root.
  - Downloads return raw attachment bytes; previews enforce a sandbox CSP and allow only the HTML/CSS/JS, JSON, image, and font extensions listed in OpenAPI (PDF preview is not supported).
  - `/workspace/open` opens a path on the **server's** local desktop environment when available, never on a remote client.

## WebSocket snapshots

Console streams live task snapshots over WebSocket:

```text
ws://127.0.0.1:9080/runtime/stream/ws?task_id=task-example
Authorization: Bearer <server.auth_token>
```

- **Handshake & auth:** Use `wss://` when the base URL uses `https://`. `Origin` may be omitted, or must match the request `Host` if sent. Upgrade requests require the `Authorization` header (browsers cannot set custom WebSocket headers directly and use Console's `/api` ticket routes instead).
- **Subscription & frame format:** One socket subscribes to one `task_id` via query string (client messages are ignored). The server pushes `StreamFrame` JSON messages:
  ```json
  {
    "task_id": "task-example",
    "seq": 12,
    "status": "running",
    "text": "I have inspected the entry points.",
    "preview": true
  }
  ```

| `StreamFrame` field | Semantics |
| --- | --- |
| `task_id`, `seq` | Task ID and in-memory hub sequence number (`seq` is hub-global; gaps per task are expected). |
| `status` | Non-authoritative stream status hint. |
| `text`, `reasoning` | **Accumulated full snapshots**—replace displayed text rather than appending deltas. |
| `plan` | Current plan steps, statuses, and notes. |
| `activity` | Active step and bounded recent activity list. |
| `trace` | Bounded trace entries with per-entry sequence numbers and omitted-entry count. |
| `preview` | Indicates `text` is an intermediate preview. |
| `done`, `error` | Stream completion/error hints—always confirm final state via `GET /tasks/{task_id}`. |

- **Delivery & keepalive:** Connecting sends only the latest retained snapshot (no historical replay; slow consumers drop intermediate frames; finished tasks or unknown IDs may still complete the handshake). The server never auto-closes after `done`—close from the client once HTTP confirms a terminal state, and reconnect with backoff if dropped (no resume cursor exists). The server sends a ping every **25 seconds** with a **90-second** read deadline renewed by client pong frames.

## Errors, limits and scheduled jobs

### HTTP errors and payload limits

- **Error encoding:** Shared runtime handlers return `application/json` on success and `text/plain; charset=utf-8` on errors (file downloads return raw bytes). Console-specific extensions and pre-upgrade stream errors may return JSON `{ "error": "...", "ok": false }`. Always inspect both HTTP status and `Content-Type` (`503` often indicates an unconfigured optional capability rather than a transient outage).
- **Request body limits:**

| Endpoint group | Body limit | Behavior on overflow |
| --- | --- | --- |
| Task submission, workspace mutations, approval decisions | `1 MiB` | JSON decoder cap (truncated JSON typically returns `400`, not `413`). |
| Text-file writes, schedule replacement (`PUT /todo/tasks`) | `4 MiB` | JSON/body decoder cap (typically `400` on truncation). |
| Multipart file upload (`POST /files/upload`) | `128 MiB` / file, `129 MiB` / request | Enforced `413` with JSON `code` and `limit_bytes`. |
| Persona profile image writes | `2 MiB` | Enforced size cap. |
| `POST /poke`, `POST /poke/{job_id}` | `10 KiB` | Enforced `413`. |

### Poke, triggers, schedules, and job dependencies

- **`POST /poke` vs. `POST /poke/{job_id}`:** `POST /poke` requires nonblank plain text (<= `10 KiB`) and returns `202` without a task ID. `POST /poke/{job_id}` queues a job configured with a `poke` trigger and returns `202` with `run_id`; its optional `<= 10 KiB` body is passed as an isolated untrusted data block naming the job and poke trigger (never as instructions). `GET /todo/runs/history` lists recorded runs and causes (filterable by `job_id`, `from`, `to`, `limit`), carrying `task_id` once execution starts.
- **Chat `message` triggers (`channel`, `chat_id`):** Supported on Telegram (`tg:<chat id>` or forum topic `tg:<chat id>_<thread id>`), Slack (`slack:<team id>:<channel id>`), and Agent Link (`mm:<instance id>`); other channels store the trigger without firing it. Fires with cause `message` and `trigger_id` at most **once per minute per trigger** (recording a `skipped` run if the job is already running).
- **Job `warnings` and one-time retries (`GET, PUT /todo/tasks`):** Computed dynamically on read (never stored, ignored on write) when a stored job cannot fire—such as an unreachable `join: all` diamond or a one-time schedule that exhausted all 5 attempts. Failed one-time schedules retry after **1, 5, 15, and 60 minutes**, recording each retry delay in the history row's cause `note`.
- **Default route reporting (`GET, PUT /todo/tasks`):** Responses include `llm_default_route` (top-level `llm.*` default) and, when `llm.routes.awareness` or `llm.routes.heartbeat` is configured, `jobs_default_route` (resolved via `awareness` -> `heartbeat` -> `default`; omitted when neither route is set so clients fall back to `llm_default_route`).
- **Job dependencies (`uses` and `join`):** `uses` (`[{job_id}]`) starts the dependent job with cause `job` when upstream jobs finish `done`, passing upstream definitions and outputs as read-only source data (using the triggering run's output, or latest finished output if started another way). With multiple `uses`, `join` defaults to `all` (waits for every input in the same chain) or `any`; non-`done` upstream runs record the dependent as `skipped`. To read another job without triggering on it, use `[label](job:<id>)` in job text instead of `uses`.

## Scope and management extensions

Full includes all shared `/runtime` operations, root `/` liveness (Control uses `/health`), extensible stats/event payloads, and the authenticated management extensions below:

| Methods and paths | Availability and implementation |
| --- | --- |
| `GET, PUT /settings/agent` | Settings-enabled runtimes and Console; [agent settings](../internal/agentsettings/handler.go). |
| `POST /settings/agent/models`, `POST /settings/agent/test` | Model catalog lookup and connection test via the same settings handler. |
| `GET /settings/agent/skills`, `/settings/agent/skills/detail`, `/settings/agent/skills/store`; `POST /settings/agent/skills/remove` | Settings-enabled runtimes; [Skill management](../internal/agentsettings/skills_catalog.go). |
| `GET /plugins/logo`; `GET /settings/plugins`, `/settings/plugins/canvas`, `/settings/plugins/canvas/state`, `/settings/plugins/canvas/context`; `POST /settings/plugins/preview`, `/settings/plugins/preview-archive`, `/settings/plugins/install`, `/settings/plugins/update`, `/settings/plugins/remove`, `/settings/plugins/enable`, `/settings/plugins/config`, `/settings/plugins/canvas/action` | Plugin-enabled runtimes and Console; [plugin HTTP handlers](../internal/plugins/http.go) and [Plugins](plugins.md). |
| `GET /auth/codex/status`; `POST /auth/codex/refresh`, `/auth/codex/login/start`, `/auth/codex/login/poll`, `/auth/codex/logout` | Settings-enabled runtimes and Console; [auth handler](../internal/codexauth/http_handler.go). |
| `GET /auth/xai/status`; `POST /auth/xai/login/start`, `/auth/xai/login/poll`, `/auth/xai/logout` | Console only; [xAI login](../cmd/mistermorph/consolecmd/xai_auth.go). |
| `GET, PUT /settings/console` | Console only; [channel and Console settings](../cmd/mistermorph/consolecmd/console_settings.go). |
| `GET, PUT /settings/system` | Console only; [system settings](../cmd/mistermorph/consolecmd/system_settings.go). |
| `GET /settings/tools/schemas` | Console only; [tool schemas](../cmd/mistermorph/consolecmd/tool_schemas.go). |
| `POST /system/restart` | Console only; [process restart](../cmd/mistermorph/consolecmd/system_restart.go). |
| `GET, PUT /settings/auto-update`; `POST /settings/auto-update/check` | Console only; [update settings](../cmd/mistermorph/consolecmd/auto_update_settings.go). |
| `GET /setup/integrity`; `GET, PUT /setup/file`; `PUT, DELETE /setup/secret` | Console only; [setup repair](../cmd/mistermorph/consolecmd/setup_repair.go). |

Browser login sessions, endpoint switching, `/api/proxy`, push notifications, and artifact tickets live under `/api` and are documented in [Console](console.md).

## Maintaining this reference

When changing `/runtime` routes, update Full and this document together—and whenever an operation belongs to Control, keep its operation definition and referenced schemas byte-for-byte aligned across both YAML specs (omitting unused components from Control). Primary Go sources:

- [route registration](../internal/daemonruntime/server_routes.go) and sibling `server_routes_*.go` handlers
- [request/response types](../internal/daemonruntime/types.go) and [task and topic types](../internal/taskdomain/domain.go)
- [Console submission](../cmd/mistermorph/consolecmd/local_runtime.go) and [Console streaming](../cmd/mistermorph/consolecmd/streaming.go)
- `x-source` annotations inside the OpenAPI YAML specs

After editing, validate both specs against OpenAPI 3.0.3, verify all local `$ref` pointers, operation IDs, and path parameters, confirm Control remains a strict subset of Full, and cross-check status codes and runtime capability guards against the Go handlers.
