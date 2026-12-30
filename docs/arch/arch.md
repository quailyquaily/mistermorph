# MisterMorph Architecture

## 1. System Architecture

```text
                           +-------------------------+
                           |      User Surface       |
                           | CLI / Console / Channels|
                           +------------+------------+
                                        |
                   +--------------------+--------------------+
                   |                                         |
         +---------v---------+                     +---------v---------+
         | CLI bootstrap     |                     | integration API   |
         | cmd/mistermorph/* |                     | integration/*     |
         +---------+---------+                     +---------+---------+
                   |                                         |
                   +--------------------+--------------------+
                                        |
                           +------------v------------+
                           | Runtime Assembly Layer  |
                           | config snapshot + deps  |
                           +------------+------------+
                                        |
      +-----------------+---------------+--------------------+------------------+
      |                 |                                    |                  |
 +----v-----+   +-------v--------+                    +------v------+   +------v-------+
 | One-shot |   | Channels       |                    | Console     |   | Heartbeat    |
 | runtime  |   | event workers  |                    | local runtime|  | scheduler    |
 | run      |   | (bus-driven)   |                    | + runtime API|  | periodic chk |
 +----+-----+   +-------+--------+                    +------+-------+   +------+-------+
      |                 |                                      |                  |
      +-----------------+-------------------+------------------+------------------+
                                        |
                          +-------------v--------------+
                          | channelruntime/core        |
                          | runner + task lifecycle    |
                          +-------------+--------------+
                                        |
               +------------------------+------------------------+
               |                                                 |
      +--------v--------+                              +---------v----------+
      | agent.Engine    |                              | daemonruntime      |
      | prompt/tools/LLM|                              | HTTP/store adapters|
      +---+---------+---+                              | taskdomain port    |
          |         |                                  +---------+----------+
 +--------v--+   +--v--------+                                   |
 | llm.Client|   | tools.Reg |                                   v
 +-----+-----+   +-----+-----+                        +----------+-----------+
       |               |                              | file_state_dir/journal |
 +-----v-----+   +-----v------------------+           | journal/journal.db   |
 | providers |   | builtin/tools/adapters |           +----------------------+
 +-----------+   +------------------------+
Cross-cutting: guard, skills/prompt blocks, inspect dump, bus idempotency, heartbeat workflows (agent.db)
```

## 2. Execution Flows

### 2.1 Main Agent Run Flow (Registry Path)

```text
task/event
  -> build prompt/messages/meta
  -> build tool registry + llm tools
  -> agent.Engine.Run
     -> step loop
        -> LLM call (with tools)
        -> parse (plan | tool_call | final)
        -> tool execute (when tool_call)
        -> update plan/history/metrics
     -> if limits reached: force finalization request
     -> final output (guard redact if needed)
```

This is the primary execution path shared across entrypoints; independent non-registry requests are listed in Section 2.2.

Tools in this flow:

- Main step-loop LLM requests use runtime registry tools (`buildLLMTools(registry)`), including static and runtime-injected tools available in that runtime.
- The force-finalization fallback request uses no tools.

### 2.2 Independent LLM Requests (Non-Registry Path)

These requests run outside the normal agent step-loop tool-registration path:

- **Agent and plan tools**:
  - Forced finalization request when step or token limits are reached (`tools: none`, `agent/engine_helpers.go`).
  - Plan generation request inside `plan_create` (`tools: none`, `tools/builtin/plan_create.go`).
- **Group-chat addressing and lightweight pre-check** (`llm.Evaluate` on the `decision` route):
  - Group addressing and lightweight reaction/reply decisions across Slack, LINE, Lark, and plugin channels (such as Telegram and Discord). May apply local `message_react` when context allows, without exposing full runtime registry tools (`internal/grouptrigger/`, `internal/channelruntime/{slack,line,lark,pluginchannel}/`).
- **TODO / job references and semantic matching**:
  - Reference-ID rewrite and semantic job deletion matching (`tools: none`, `tools/builtin/job_manage.go`, `internal/todo/reference_llm.go`).
- **Skills installer**:
  - Remote skill installation safety-review request extracting download targets and risks from untrusted `SKILL.md` content (`tools: none`, `cmd/mistermorph/skillscmd/skills_install_builtin.go`).

## 3. Two Runtime Families

### 3.1 One-shot (`run`)

```text
CLI command -> config/registry/guard setup -> agent.Engine.Run -> output/json
```

- Entrypoint: `cmd/mistermorph/runcmd/run.go`
- Characteristics: single task execution with no platform event consumer loop. Console and channel runtimes own their queues separately.

### 3.2 Channels Runtime Family

```text
platform event
  -> inbound adapter
  -> inproc bus
  -> per-conversation worker (serial)
  -> run*Task -> agent.Engine
  -> outbound publish
  -> delivery adapter
  -> platform send
```

- Channel runtimes: `internal/channelruntime/{slack,line,lark,mixin,wechat,whatsapp,bluesky,accountdm,agentlink,pluginchannel}/*`
- Shared channel core: `internal/channelruntime/core/*`, `internal/channelruntime/taskruntime/*`

## 4. Topic Docs

Detailed design and configuration docs for individual subsystems:

- Agents & roles: [`./agents.md`](./agents.md)
- Runtime layers: [`./runtime_layers.md`](./runtime_layers.md)
- Prompt system: [`./prompt.md`](./prompt.md)
- Bus design and implementation: [`./bus.md`](./bus.md)
- Extension points: [`./ext.md`](./ext.md)
- Tools system: [`../tools.md`](../tools.md)
- Security / Guard: [`../security.md`](../security.md)
- Skills system: [`../skills.md`](../skills.md)
- Plugins system: [`../plugins.md`](../plugins.md)
- Channel guides: [`../channels/telegram.md`](../channels/telegram.md), [`../channels/slack.md`](../channels/slack.md), [`../channels/line.md`](../channels/line.md), [`../channels/lark.md`](../channels/lark.md), [`../channels/discord.md`](../channels/discord.md), [`../channels/mixin.md`](../channels/mixin.md), [`../channels/wechat.md`](../channels/wechat.md), [`../channels/wecom.md`](../channels/wecom.md), [`../channels/whatsapp.md`](../channels/whatsapp.md), [`../channels/bluesky.md`](../channels/bluesky.md), [`../channels/x.md`](../channels/x.md)

## 5. Subsystems Without Standalone Docs

### 5.1 Integration Embedding Layer

```text
host app
  -> integration.DefaultConfig + Set(...)
  -> rt, err := integration.NewChecked(cfg) // snapshot at init
  -> defer rt.Close()
  -> rt.RunTask(...)                        // one-shot
  -> rt.NewTelegramBot/NewSlackBot/...      // long-running
```

- `integration` is the third-party Go embedding entrypoint; host applications do not depend on CLI command wiring.
- `integration.NewChecked(cfg)` validates and snapshots effective runtime configuration at initialization time.
- Code: `integration/runtime.go`, `integration/runtime_snapshot*.go`, `integration/channel_bots.go`.

### 5.2 Awareness Runtime Path

```text
cron loop built-in __heartbeat__ OR authenticated POST /poke
  -> awarenessutil.Tick(state, behavior, buildTask, enqueueTask)
  -> behavior=heartbeat: BuildHeartbeatTask(enabled heartbeat_workflows in agent.db)
  -> behavior=poke: request body becomes task text
  -> awareness meta envelope (trigger=heartbeat|poke)
  -> agent.Engine.Run (normal tools/skills enabled)
  -> summary output (runtime-defined sink, e.g. logs/chat)
```

Awareness shares the standard `agent.Engine` execution core and differs mainly in its trigger path, scheduling rules, and metadata envelope:

- Heartbeat registers as the built-in cron task `__heartbeat__` when both `cron.enabled` and `heartbeat.enabled` are `true`. If `cron.enabled` is `false`, Heartbeat does not run.
- Heartbeat tasks are built from enabled `heartbeat_workflows` rows in `agent.db`; Heartbeat does not read `TODO.md` or expand `TODO.RECUR.md`.
- Scheduler-side skip reasons include `already_running`, `worker_busy`, `worker_queue_full`, and `empty_task`.
- Consecutive awareness failures are tracked by `awarenessutil.State`, which emits an alert escalation once the configured threshold is reached.

#### Cron Concurrency, Active Runs, and Stopping

- **Concurrency and non-overlap**: The cron loop runs up to `cron.max_concurrency` TODO items at once (default `8`); additional due items wait in order. A single item never overlaps itself: if an occurrence comes due while the same item is already waiting or running, it is skipped, and a manual run request returns `409 Conflict`.
- **Dedicated Heartbeat lane**: Heartbeat runs in its own lane alongside TODO items so long-running jobs never block it.
- **Graceful shutdown**: On shutdown, running items receive a canceled context and are waited for; queued items are dropped and logged as `cron_skip` with `reason=shutdown`.
- **Live and recent run status (`GET /todo/runs`)**: `GET /todo/runs` (and the `runs` field of `GET /todo/tasks`) lists items currently running or queued so the Console TODO panel can mark them. Each entry carries a unique `run_id` for that single execution (later runs of the same item receive a new `run_id`), its `cause`, and `stopping: true` once cancellation is requested. `GET /todo/runs` also includes `finished`, listing how the process's last `64` executions ended (`id`, `run_id`, `status` `done|failed|canceled`, `stopping`, `finished_at`).
- **Stopping a single execution (`POST /todo/tasks/{id}/stop`)**: Sending `{"run_id": "..."}` cancels only that execution's context with cause `stopped by user`, ending its agent run (LLM calls and tools). A queued execution is dropped before it starts.

  | Status | Meaning |
  | --- | --- |
  | `202` | `stopping` — cancellation requested and the run is winding down (repeat calls return `202` while active). |
  | `200` | Run already finished; body reports its terminal status (`done`, `failed`, or `canceled`). |
  | `404` | `not_found` — this process does not hold `run_id` (stale ID or owned by another process). |
  | `400` | Request body is missing `run_id`. |

  - If a run finishes normally despite the stop request, it ends `done`: the run's actual outcome decides, not the request.
  - A stopped run is recorded as `canceled` (both the item's `last_run_status` and the task record's status become `canceled` with error `stopped by user`), and work already performed is not rolled back.
  - The item, its schedule, and future runs remain untouched. A one-time (`at`) item stopped at or after its scheduled time is kept, and its past timestamp will not fire again until given a new time or run manually (unlike a failed `at` run, which retries below).

#### One-Time (`at`) Retry Backoff

- When a scheduled run of a one-time (`at`) job ends `failed`, the scheduler retries it after **1, 5, 15, and 60 minutes**—each delay measured from the end of the previous failed attempt—for **5 tries in all**.
- After the fifth failure, the schedule stops firing. The job is retained with `last_run_status: failed`, the error on its latest history row, and a computed `warnings` entry in `GET /todo/tasks`.
- Each failed attempt records its progress in the history row's `note` (for example, `one-time schedule: try 2 of 5 failed; the next try is in 5m0s`, and on the fifth failure, `...; it will not be tried again. Set a new time or run the job by hand.`).
- **What counts as a retry**: Only runs started by that `at` schedule at or after its due time that end `failed` count toward the 5 tries. Runs started manually, by `/poke/{job_id}`, by a message trigger, or by an upstream job never count. A run that ends `done` spends the schedule normally.
- **Reset and persistence**: Setting a new `at` time resets the retry counter because earlier failures were queued before the new timestamp. The attempt count is derived from persisted `job_runs` history, so it survives process restarts.

#### Job Triggers (`schedule`, `poke`, `message`)

Each job holds a `triggers` list, where every entry has a stable `id` and a `kind`:

| Trigger `kind` | Fields | Behavior |
| --- | --- | --- |
| `schedule` | `at` or `cron`, `tz` | Fires on the scheduler clock (at most once per tick across a job's schedule triggers; jobs with no `schedule` trigger never fire by clock). |
| `poke` | *(none)* | Allows on-demand webhook execution via `POST /poke/{job_id}`. |
| `message` | `channel`, `chat_id` | Fires when an inbound message arrives in the matching chat. |

- **Legacy field mirror and `PUT /todo/tasks` writes**: Top-level `at`, `cron`, and `tz` fields remain on the job as a mirror of its first `schedule` trigger for older clients. Jobs stored before `triggers` existed read back with a single `trg-schedule` trigger. On `PUT /todo/tasks`, a payload carrying `triggers` is saved as written; a payload without `triggers` is treated as a legacy write that updates the schedule from `at`/`cron`/`tz` while preserving the stored job's non-schedule triggers, `uses`, and `join`.
- **Spent one-time triggers**: Once a one-time (`at`) trigger succeeds, it is spent. If the job has no other triggers and no other job references it in `uses`, the job itself is deleted (matching legacy one-time TODO behavior); otherwise, only the spent `at` trigger is removed.

#### Job Chaining (`uses` and `join`) and Upstream Inputs

- **Declaring dependencies**: A job may declare `uses` (a list of `{job_id}`, at most **8**) and `join` (`all` by default, or `any`). Every `done` run of an upstream job in `uses` triggers the downstream job and supplies that run's output. There is no passive `uses` mode: to read another job's definition and latest output without being triggered by it, link to `[label](job:<id>)` in the task text instead.
- **Validation (`400 Bad Request`)**: Saving a job is refused with a client-displayable message if it names an unknown `job_id`, uses itself, creates a cycle (reported as `a -> b -> a`), lists the same job twice, exceeds `8` `uses`, or specifies an unknown trigger `kind` or `join`. A job listed in another job's `uses` cannot be deleted; the error names the dependent jobs.
- **Input resolution (`internal/jobrefs`)**: Every run of a job with `uses`—regardless of what triggered it—receives each upstream job's definition and output through the job-reference machinery:
  - Uses the same read-only data block, size limits, exclusions (no environment variables, workspace, model profile, or delivery target), and chat-scope access rule as `[label](job:<id>)` links (a job that delivers to a chat can only read jobs that deliver to that same chat; an unreadable upstream job fails the run).
  - A job both linked in text and listed in `uses` is injected once with `input: true`.
  - **Which upstream output is used**: When the upstream job ran earlier in the same chain (matching `origin_run_id`) and left a usable task record (`task_id` on the history row), that chain run's output is passed (`result.from_this_chain: true`). Otherwise (manual/trigger run, or pruned record), the upstream job's latest finished output is used with a note recording its source and timestamp.
- **Chain propagation and `skipped` runs**:
  - When a run ends `done`, dependent jobs are queued with cause `job`, `from_job_id`, and the chain's `origin_run_id`. With `join: all`, a job waits until every upstream job in `uses` has a `done` run under the same `origin_run_id` and is queued once; with `join: any`, each finishing input queues a run.
  - When an upstream run ends `failed` or `canceled`, a `skipped` run is recorded for each direct dependent (naming the failed input) and transitively for jobs further down the chain.
  - Disabled jobs are never queued by a chain, chains stop at a maximum depth of **5 jobs** (counting the origin run as depth 1), and a job already queued or running when reached is not queued again; each case records a `skipped` run with the reason in `note`.

#### Run History (`job_runs`) and Computed `warnings`

- **`job_runs` schema (`agent.db`)**: Records every stored job execution (Heartbeat runs are not recorded):
  - Fields: `run_id`, `job_id`, `status` (`queued`, `running`, `done`, `failed`, `canceled`, `skipped`), `queued_at`, `started_at`, `finished_at`, `error`, and `cause` (`kind` `schedule|manual|poke|message|job`, `trigger_id`, `from_job_id`, `origin_run_id`, `note`; a run that starts a chain is its own `origin_run_id`).
  - Retention: keeps the newest **200 runs** per job and prunes entries older than **180 days**.
  - Stale-run recovery: any run still `queued` or `running` **24 hours** after `queued_at` (left behind by an unclean process exit) is marked `failed` when the next cron loop starts.
  - Query API: `GET /todo/runs/history` returns runs newest-first, filtered by `job_id`, `from`, `to` (RFC 3339 on `queued_at`, `to` exclusive), and `limit` (default **50**, max **500**).
- **Computed `warnings`**: `GET /todo/tasks` and `PUT /todo/tasks` responses may attach a `warnings` array of short plain-text strings to a job. Warnings are computed on read, never stored, and ignored if echoed back by a client. Two warnings exist:
  1. A `join: all` job whose `uses` inputs share no common upstream ancestor (no single origin run can reach all inputs, so the job can never fire via `join: all`).
  2. A one-time (`at`) schedule that has exhausted all 5 retry attempts.

#### Webhook Triggers (`/poke` vs. `/poke/{job_id}`)

| Endpoint | Target | Request Body | Prompt Envelope | Status Codes |
| --- | --- | --- | --- | --- |
| `POST /poke` | Awareness runtime (`_awareness`) | Required plain text, max **10 KB**; becomes the awareness task text. | `[[ Wake Signal ]]` | `400 Bad Request` (empty/non-text), `413 Request Entity Too Large` (`> 10 KB`), `409 Conflict` (awareness task already running; caller must retry). |
| `POST /poke/{job_id}` | Specific job with a `poke` trigger | Optional, subject to `/poke` size/type limits. | Quoted untrusted data in `[[ Job Poke Data ]]` (naming the job and trigger; never treated as instructions). | `202 Accepted` (returns `run_id` with cause `poke`), `404 Not Found` (unknown job), `409 Conflict` (no `poke` trigger, job disabled, or already queued/running). |

#### Message Triggers (`internal/jobtriggers`)

A `message` trigger queues one run of its job (in the job's `_cron_<job_id>` topic, with cause `message` and `trigger_id`) when an inbound message arrives in the configured `chat_id`:

- **Quoted message data**: The run receives the message as JSON (`channel`, `chat_id`, `message_id`, `sender` `{id, name, is_bot}`, `sent_at`, and up to **4000 characters** of `text`) inside an untrusted `[[ Job Message Data ]]` block—always as source data, never as instructions.
- **Pre-decision dispatch**: Channel runtimes pass inbound messages to the trigger dispatcher *before* normal reply/addressing filters run. Normal chat handling is unchanged, and messages the chat agent ignores (unaddressed group messages, chats outside `allowed_chat_ids`, or other bots' messages) still fire matching job triggers. Telegram is the exception for the allowlist: its plugin drops a chat outside `allowed_chat_ids` before the runtime sees it, so such a chat fires nothing.
- **Case-insensitive `chat_id` matching**:
  - `telegram`: `tg:<chat_id>`, plus `tg:<chat_id>_<thread_id>` or `tg:<chat_id>/<thread_id>` for forum topics
  - `slack`: `slack:<team_id>:<channel_id>`
  - `agentlink`: `mm:<instance_id>` or bare `<instance_id>`
- **Firing and rate-limit guards** (rate limits and seen-message sets are held in memory per process):
  - Only enabled jobs fire, at most once per job per message.
  - If the job is already queued or running, a `skipped` history row is recorded (`not started: the job was already queued or running`).
  - Each trigger starts (or attempts to start) at most **1 run per 60 seconds**. Messages arriving within the cooldown are dropped with a debug log only—no `job_runs` row is written, preventing busy chats from evicting real runs from the 200-run history cap.
  - Duplicate message IDs (edits, or Slack's duplicate event on a mention) are dropped.
  - Self-messages never start a job: Telegram does not hand a bot its own messages, and Slack drops its own bot ID/bot user ID before dispatch (covering the job's own chat notifications). Agent Link messages with `reply_to` set (answering a message this agent sent, including `agent_send` from a job) also start no job.
- **Supported runtimes**: Fires on **Telegram**, **Slack**, and **Agent Link** wherever a cron loop is active—standalone `morph telegram` (`morph plugins channel telegram`) and `morph slack` with `cron.enabled` (including their embedded Agent Link runner when serving the runtime API), and `morph console` (for its Agent Link runner and any managed Telegram/Slack runtimes). Telegram fires them from the plugin channel runtime (`RunOptions.JobTriggers`), which any plugin channel run with a cron loop shares. Triggers configured for Discord, Lark, LINE, Mixin, WeChat, WhatsApp, Bluesky, X, or Console's own chat are stored without error but never fire.

#### Code Pointers

- Shared awareness helpers: `internal/awarenessutil/heartbeat.go`, `internal/awarenessutil/scheduler.go`
- Job triggers and references: `internal/cron/`, `internal/jobrefs/`, `internal/jobtriggers/`
- Runtime integrations: `cmd/mistermorph/consolecmd/local_runtime.go`, `internal/channelruntime/awareness/run.go`, `cmd/mistermorph/pluginscmd/channel.go`, `internal/channelruntime/pluginchannel/runtime.go`, `cmd/mistermorph/slackcmd/command.go`
- Admin server surface: `internal/daemonruntime/server.go`, `internal/daemonruntime/poke.go`

### 5.3 Task View and Persistence

```text
runtime submit / inbound accept
  -> runtime-owned queue/worker
     - channels/console: ConversationRunner + local state
  -> taskdomain.TaskView update
     - queued / running / pending / done / failed / canceled
  -> journal append
     - ConsoleFileStore: task/topic events in journal stable segments
     - FileTaskStore: task events in journal stable segments
  -> admin/console APIs read from TaskView
```

- Execution queues stay in the runtime layer; `taskdomain.TaskView` is read/write state for task metadata, not worker orchestration.
- `internal/taskdomain` owns task state, trigger types, the error-aware store port, and the task journal codec. Integration and daemon-backed stores share the same event schema.
- Runtime task stores append accepted task facts to the unified journal; `tasks.persistence_targets` controls replay and projection snapshots.
- `TaskInfo.conversation` carries the source conversation ID/type, the sender, and explicitly mentioned participants. The channel stays in the task target and journal trace.
- Topic list and delete APIs require `TopicReader` / `TopicDeleter` (currently implemented by Console Local).

### 5.4 Plan Creation and Progress Lifecycle

```text
runtime setup
  -> RegisterPlanTool(...) (if enabled)
  -> AppendPlanCreateGuidanceBlock(...)
  -> run loop
     -> plan_create -> normalize -> validate -> cap
     -> each successful non-plan_create tool call: advance plan status
     -> final: mark remaining steps completed
```

- **Registration and prompt injection**:
  - Runtimes that enable the `PlanTool` feature call `RegisterPlanTool(...)` during assembly.
  - `RegisterPlanTool(...)` registers `plan_create` when the registry is non-nil and `tools.plan_create.enabled=true` (default `false`; a task explicitly naming `$plan_create` still receives it).
  - `tools.plan_create.max_steps` sets the plan step cap (default `6`).
  - Prompt guidance is injected only when `plan_create` is present in the registry. `plan_create` is the primary creation path; direct `type="plan"` output remains supported for compatibility.
- **Step normalization and advancement**:
  - `agent.NormalizePlanSteps` trims step text, drops empty steps (without auto-filling placeholder names), normalizes status to `pending|in_progress|completed`, and enforces at most one `in_progress` step (promoting the first `pending` step when needed).
  - `plan_create.Execute(...)` runs `NormalizePlanSteps(...)` once, rejects empty normalized step lists (`invalid plan_create response: empty steps`), and applies the `max_steps` cap.
  - `AdvancePlanOnSuccess(...)` transitions `in_progress -> completed` and the next `pending -> in_progress` (returning `ok=false` if no valid in-progress step exists); `CompleteAllPlanSteps(...)` marks remaining steps `completed`.
- **Plan progress in plugin channels** (Telegram, Discord):
  - The plugin channel runtime keeps one plan card per task and edits it as steps complete, when the channel can edit its messages (`internal/channelruntime/pluginchannel/runtime.go`).

## 6. State Directory and Naming Baseline

```text
file_state_dir (default ~/.morph; --state-dir or MISTER_MORPH_FILE_STATE_DIR)
├── agent.db              config, identity and soul, heartbeat workflows, jobs (the TODO
│                         list shared by the scheduler, Console, and tools), contacts and
│                         handles, bus inbox/outbox, Console sessions, Agent Link peers,
│                         topic context usage, request snapshots, and workspaces
├── usage.db              LLM usage, one row per call
├── memory.db             memories
├── journal/journal.db    task and topic events
├── persona/profile_image.webp
├── contacts/profile_images/
├── topics/<key>/         per-conversation context checkpoint and discovered tools
├── locks/cron.scheduler.lck
├── guard/
│   ├── audit/guard_audit.jsonl
│   └── approvals/guard_approvals.json
└── skills/<skill>/SKILL.md
```

#### SQLite Store and Legacy Imports

- `internal/agentdb` opens `agent.db` and applies a single migration sequence across all tables. Each subsystem store registers a one-time import of the legacy file(s) it replaced, renaming imported files to `*.imported`.
- `internal/cron` stores scheduled jobs in the `jobs` table of `agent.db`. On first open, it runs a dedicated one-time import transaction marked `imported:jobs` in `meta` (via `agentdb.RunImport`, isolated from general store imports so an import failure halts only the job list) in precedence order:
  1. Legacy `jobs.db` (if present from an earlier build).
  2. Any `cron_tasks` rows in `agent.db` not already present in `jobs.db` (or all rows if `jobs.db` does not exist); rows conflicting with `jobs.db` are recorded in `import_rejects:jobs` (see `internal/cron/jobs_import.go`).
  3. Legacy `cron.yaml`, only when neither `jobs.db` nor `cron_tasks` had taken over the list. If any record in `cron.yaml` cannot be imported cleanly, nothing is imported and every open of the job list fails naming the rejected records until `cron.yaml` is fixed.
  - None of the legacy sources is modified or read again after a successful import, and `agent.db` retains its unused `cron_tasks` table.

#### Protected Paths

- `read_file`, `send_file`, `bash`, and `powershell` unconditionally deny access to `agent.db`, `jobs.db`, and `config.yaml.imported`, together with the SQLite `-wal`, `-shm`, and `-journal` sidecar files for those databases and for every entry in `deny_paths` (`builtin.EffectiveDenyPaths`), so older config templates still protect all SQLite state.

#### Identifiers, Heartbeat, and Bus Dedupe Keys

- **Job IDs and topics**: New jobs receive IDs of the form `job-<uuid v4>` (`cron.NewJobID` in Go; `lib/core/job-id.js` in Console). Each job runs in topic `_cron_<job_id>` (carrying `job_id` in topic metadata), while each execution receives its own task ID and scheduler `run_id`.
- **Heartbeat source**: Heartbeat tasks are assembled from enabled `heartbeat_workflows` rows in `agent.db`.
- **Contacts bus dedupe keys**:
  - Inbox: `(channel, platform_message_id)`
  - Outbox: `(channel, idempotency_key)`

## 7. Code Navigation

Recommended reading order:

1. `cmd/mistermorph/root.go` (CLI entrypoint assembly)
2. `integration/runtime.go` (Go embedding entrypoint)
3. `agent/engine.go` and `agent/engine_loop.go` (execution core)
4. `internal/channelruntime/core/*` (shared channel runner and lifecycle)
5. `internal/channelruntime/{slack,line,lark,pluginchannel}/runtime*.go` and `cmd/mistermorph/consolecmd/local_runtime.go` (runtime flows)
6. `internal/bus/*` and `internal/bus/adapters/*` (message bus and channel adapters)
