# Mistermorph Console SPA

This document describes the Console application under `web/console-nsh`, launched with:

```bash
morph console
```

`morph console serve` remains supported as an alias with identical flags and behavior.

### Stack

- **Single-source TSX application** built on [nsh](https://nsh.dev) `0.10.1` powering the web Console, desktop app (`desktop/nsh`: GTK 4 on Linux, GPUI on macOS and Windows), Android app, and iOS app.
- **Static web bundle** built via `web/console-nsh/scripts/build-web.sh` (requires `nsh` and Node.js) and embedded into the `morph` binary.
- **Platform notes**: `web/console-nsh/PORTING.md` documents known `nsh` platform quirks and porting traps.

---

## Runtime Notes

For external process integration, see the [Runtime API guide](runtime-api.md), the [Control OpenAPI specification](runtime-api.control.openapi.yaml), and the [Full specification](runtime-api.full.openapi.yaml) (which also covers runtime data and management operations).

- Console host APIs are served under `<console.base_path>/api` (default: `/api`).
- Runtime-scoped views (`Chat`, `Runtime`, `Tasks`, `Stats`, `Audit`, `Files`, `Contacts`) query whichever endpoint is selected in the top bar.

### Local Runtime (`Console Local`)

`morph console` always exposes a built-in in-process endpoint named `Console Local`:

- **Execution & topics**: executes tasks in its own loop via the shared runtime core, exposes topic-aware APIs (`GET /topics`, `DELETE /topics/{topic_id}`), and runs awareness through the shared direct awareness runtime. Periodic heartbeat is optional; `POST /poke` remains available when heartbeat is disabled.
- **Journal & persistence**: records task and topic mutations in `<file_state_dir>/journal/journal.db` (SQLite). When `tasks.persistence_targets` includes `console`, the task projection is saved and restored across process restarts.
- **Loopback service control**: an explicitly started Console publishes a private loopback control endpoint with generated credentials for local service management. Standalone `morph chat` executes in its own process.

### Concurrency (`console.max_concurrency`)

- **Per-topic ordering, cross-topic parallelism**: tasks within a single topic execute sequentially in submission order. Independent topics run concurrently up to `console.max_concurrency` (default `8`, matching the shared channel default); additional topics queue in order for a free slot. Set `1` to serialize all topics; values below `1` fall back to `8`.
- **Slot lifecycle**: a running task holds its slot while waiting on slow tools, external coding agents, or user questions, and releases it when finished, failed, or stopped. A task paused for a tool approval releases its slot immediately and re-queues once approved.
- **Scope & live reload**: `console.max_concurrency` governs only the Console's local runtime—managed channel runtimes (`<channel>.max_concurrency`) and TODO runs (`cron.max_concurrency`) maintain independent limits with no process-wide cap. Changes apply on config reload or restart without dropping queued or active tasks; lowering the limit lets active tasks finish and starts no new topics until active runs drop below the new threshold.

### Runtime API Exposure and Relay

`Console Local` uses the shared `daemonruntime` HTTP handler:

- **When `server.auth_token` is set**: the runtime API is exposed externally at `<console.base_path>/runtime` on the web listener and can dial outbound to a `morph relay serve` server via `server.relay.*` (**Settings → Remote Control**), publishing `https://<relay>/e/<endpoint_id>/runtime` across NAT without opening an inbound port.
- **When `server.auth_token` is unset**: the local runtime generates an internal in-process token, rejects external `<console.base_path>/runtime` requests, and keeps any configured relay tunnel disconnected.

### Remote Runtime Endpoints

- Additional endpoints are configured under `console.endpoints` in `config.yaml`, where each `url` is the full runtime API base URL (built-in runtime servers use `/runtime`).
- Remote endpoints share the standard runtime API contract, though topic endpoints are available only when the target runtime injects `TopicReader` and `TopicDeleter` (returning `503` otherwise).
- **Remote Console management**: a remote endpoint whose `/health` payload reports `mode: console` exposes the same target-owned settings as `Console Local`; the SPA sends those requests through `/api/proxy` to the remote Console's `/runtime` API.
- **WebSocket relay**: task WebSocket frames from a remote Console are relayed by the host Console so the browser never receives the remote runtime token. HTTP task polling remains active as a fallback.

### Grok Build Quota Cards and Sharing

Grok Build quota cards show the signed-in Grok Build subscription allowance rather than Morph's per-agent usage or xAI API-key billing. Because `grok usage --json` and its `/usage` fallback expose no verifiable entitlement or pool identifier—and matching plans, numbers, reset times, or provider names do not prove a shared pool—each runtime displays a separate reading by default.

When an operator has independently verified that multiple runtimes in the same Console share one Grok Build allowance, they can link them:

1. Set `tools.coder.grok_quota_share.pool` to the same non-secret, Console-private alias on every participating runtime (use distinct aliases for separate pools, and remove the alias before changing sign-in, CLI home, or entitlement). This alias is an operator attestation, not provider verification.
2. Set `tools.coder.grok_quota_share.source: true` on **exactly one** participating runtime.

Shared-pool behavior:

- **Authorization & coalescing**: the Console queries the source using its normal runtime credentials. Concurrent refreshes coalesce into one Grok read, and switching agents reuses a successful reading for up to **15 seconds** (never past a quota reset).
- **In-memory preview**: after one successful read, participating cards can show the cached reading and timestamp while a refresh runs. The preview lives only in Console memory for up to **30 minutes** (never past a known reset), clears immediately if a source refresh fails, and re-verifies pool membership before display or refresh.
- **Isolation & fallback**: non-Grok coding CLIs still refresh independently on the selected runtime so slow checks never block the Grok card. Any member lacking a reachable, authorized, unambiguous source falls back to its own local reading. The **Shared subscription quota** label appears only on verified shared readings; the Console never writes source quota data onto another runtime or combines limits. Only endpoints configured in the active Console participate—opening another Console directly does not inherit the pool.

---

## Architecture

```text
            +------------------------------+
            | Browser (Console SPA)        |
            | Chat / Tasks / Runtime views |
            +---------------+--------------+
                            |
                            v
            +---------------+--------------+
            | Console Backend              |
            | <base_path>/api + /runtime   |
            | auth / endpoints / proxy     |
            +---------------+--------------+
                            |
         +------------------+-------------------+
         |                                      |
 +-------v--------+                    +--------v---------+
 | Console Local  |                    | Remote Runtime   |
 | in-process     |                    | endpoint(s)      |
 | runtime API    |                    | (from config)    |
 +-------+--------+                    +--------+---------+
         |                                      |
         v                                      v
 +-------+--------------------------------------+--------+
 | daemonruntime handlers                                |
 | /health /overview /tasks /tasks/{id} /topics?        |
 | /state/* /audit/* /contacts/*                        |
 +-------+--------------------------------------+--------+
         |                                      |
         |                                      +--> remote TaskView
         |                                           (MemoryStore or FileTaskStore)
         v
 +-------+-----------------------------------------------+
 | consoleLocalRuntime                                   |
 | per-topic ConversationRunner + direct awareness loop  |
 | + submit/topic orchestration                          |
 +-------+-------------------------------+---------------+
         |                               |
         v                               v
 +-------+--------+            +---------+---------+
 | ConsoleFileStore|            | agent.Engine     |
 | TaskView+Topic  |            | shared runtime   |
 | in-memory view  |            | execution        |
 +-------+--------+            +-------------------+
         |
         v
 +-------+-----------------------------------------------+
 | file_state_dir/journal/journal.db                     |
 | task/topic facts for ConsoleFileStore replay          |
 +-------------------------------------------------------+
```

---

## Features

### Overview and Setup

- **Overview**: lists configured endpoints and auto-refreshes every **60 seconds**. Clicking an endpoint card selects it and opens `Chat`.
- **Setup (`/setup`)**: minimal configuration flow shown when `Console Local` is online but local chat cannot yet submit tasks. Walks through user name (see [The user's name](#the-users-name)), appearance, provider/model/API key, and agent persona, then refreshes runtime status.

### Chat (Topics)

Labeled **Topics** in navigation and its page header while keeping the `/chat` route. Renders a topic-scoped `ChatHistoryItems` transcript (see [Chat message items](console/chat-message-items.md)) and streams live task updates over WebSocket for both local and remote Console endpoints, with `/tasks/{id}` HTTP polling as fallback.

#### Composer, Steering, and Stopping

- **Continuous Send**: while a task runs, the composer frame displays an animated border beam, **Send** keeps its normal label, appearance, and `Enter` binding, and no Stop button replaces it in the composer.
- **Stopping**: pressing `Escape` inside the focused message field stops the conversation's active task (`POST /tasks/{id}/stop`; see [Keyboard shortcuts](console/keyboard-shortcuts.md#stopping-the-running-task)). TODO item topics retain a dedicated **Stop** button in their bottom toolbar, and terminal chat retains `/stop`.
- **Steering & queueing**: submitting a message during an active run posts to `POST /tasks` sequentially—steering the running task, or starting a new task if the previous run finished meanwhile. **Send** shows busy only while its own HTTP request is in flight (preserving the draft on error); streaming the assistant's reply never blocks the composer.
- **Steer replies**: a message steered into a running task is recorded as a task of its own whose output is the reply to it. The reply is written by a short *steer run* beside the task, on the task's own cached prefix (same model, scene, tool schemas, system prompt, checkpoint and history; usage counts with the task), so it knows the persona, `AGENTS.md`, the memory rules, skills and conversation. After `mister_morph_meta` it reads, ahead of its own steer notes, a `[[ Saved Memories ]]` block computed for the steered message (ranked with that message and the two history messages before it—not a copy of the block the task got; the reminder to save memories is not sent), the task's job references, and the task's own after-history notes unchanged: the topic's attached workspace, artifact preview, task file references, the Solo block and the avatar role block. So a steer run in a workspace-attached topic or in Solo knows the workspace path `work_thread` needs, and the topic's role, without calling `workspace_list` first. This holds in ordinary topics, Solo and work threads alike, and in every channel runtime; see [Prompt → Request Layout and Prompt Caching](arch/prompt.md#request-layout-and-prompt-caching).
  - **What a steer run may do**: answer from context, and call `tool_search`, `read_file`, `web_search`, `url_fetch` (`GET`/`HEAD` only, without a body or `download_path`; an empty or null `method` is `GET`, an empty or null `body` counts as none), `workspace_list`, `topic_search`, `topic_read`, `job_list` (`todo_list`), `contacts_list`, `list_model_profiles`, the read-only lookups `memory_search`, `journal_search` and `journal_read` (also in runs whose memories are read-only), `memory_save` (where memories are writable; `memory_forget` stays refused) and `work_thread` (where the task has it: Solo and ordinary owner topics, not work threads). A work thread started from a steer reply is started from the steered task: its card names that task as its origin, a folder named in the steered message counts as one the user named, and it inherits the topic's cached prefix like a thread the task started itself. Tools the steer run finds with `tool_search` are its own and are not saved to the conversation's `found_tools.json`.
  - **What it may not do**: every other tool is refused before it runs—`bash`, `powershell`, `write_file`, `spawn`, `codemode`, `plan_create`, `ask_user`, `workspace_use`, `job_manage`, `contacts_send`, `channel_post`, `send_file`/`send_photo`/`send_voice`/`message_react`, every `mcp_*` tool—as is any call that would need the user's approval. The check runs twice: before any plugin `PreToolUse` hook, and again on the input those hooks leave the call, so a plugin's `updatedInput` cannot turn an allowed `GET` into a `POST` or add a body or `download_path`. A refusal is an observation, not an error: the steer run is told to leave the work to the running task (or a separate `work_thread`). A steer run takes at most 5 steps and 45 seconds, within the 60-second reply timeout.
  - **Handing over to the task**: the steer run starts its reply with `[MAIN_TASK:CONTINUE]` (it answered or dispatched the message in full) or `[MAIN_TASK:APPLY]` (the task must act on it); the header is removed before the reply is shown or stored. The running task waits at its next checkpoint—before its next model request, or on its final answer—until the reply being written is delivered and settled, then reads the message together with what the steer run did and said. A message handled in full is marked *already handled*: the task does not answer it again or repeat its actions, and a task that had just given its final answer ends with that answer, without another model request. Otherwise the task applies the message, consistent with what the steer run looked at and promised. A reply that failed, timed out, left the header out or tried a refused tool leaves the message to the task (`APPLY`). So does a reply that could not be delivered (the channel refused the post, the Console could not store it): the task is told what the steer run did and that no answer reached the user, and answers the message itself.
  - **When the task stops or ends**: stopping the task ends the wait at once and the message is reported as not applied; a message that arrives when the task is already finishing or stopping is refused as before. A message answering the task's open question goes straight to the question; its acknowledgement is still written by a steer run. Before a task has sent its first model request, for tasks resumed after an approval and for direct coder topics, the reply is a plain one-call reply without tools and the task takes the message in as it came. Messages nothing replies to (an Agent Link peer's answer) are taken in at the next checkpoint without waiting.

#### Topic Sidebar, Automatic Naming, and Icons

- **Sidebar controls**: provides **New Topic**, topic switching, current-topic deletion, and a hidden system-topic toggle revealed by clicking the sidebar title **5 times**. Visible topic lists refresh metadata every **5 seconds** without resetting selection, drafts, or pagination.
- **Background naming**: a new topic's title is seeded from the first prompt. As soon as that task enters the queue, an asynchronous LLM call generates a title and selects a theme icon from a fixed Phosphor catalog without waiting for the assistant reply.
  - Reads only the first user message, preserves its language, avoids inventing subjects for greetings, and follows the configured LLM route's timeouts, retries, and fallback.
  - Saves title and icon atomically. Failures keep the seed title; subsequent turns do not auto-rename the topic, and late background completions never overwrite a user-customized title or revive a deleted topic.
- **Theme icons**: regular-weight MIT-licensed Phosphor SVGs in `web/console-nsh/assets/topic-icons/` mapped via `internal/taskdomain/topic_icons.json` and tinted with the current text color (falling back to a default chat icon for legacy/unknown IDs). Greetings use a waving-hand icon, alongside dedicated themes for pets, babies, home and family, food, fitness, music, and travel.

#### Renaming and Regenerating Titles

- **Rename dialog**: clicking **Rename** (pencil icon next to Delete Topic on desktop and mobile) opens a modal (bottom sheet on narrow screens) pre-filled with the current title (empty if untitled), **Regenerate**, **Save**, and **Cancel**. The input auto-focuses; `Enter` saves; `Escape`, Android Back, the close button, scrim click, or **Cancel** dismisses without saving.
- **Interactive suggestion (`POST /topics/{topic_id}/title-suggestion`)**: **Regenerate** in the dialog populates the text field with a suggested title without saving or altering the topic icon. It samples the first user message plus the latest **6 conversation turns** (preferring recent substantive turns when topics shift) and is disabled on empty topics. Late responses arriving after user typing, dialog close/reopen, or topic/runtime switches are discarded.
- **Manual save (`PUT /topics/{topic_id}/title`)**: trims outer whitespace, collapses internal whitespace runs, and enforces a **72-character** limit (blank titles disable **Save**, with `Enter` explaining why). Saving marks the title as customized and increments `title_revision` so pending initial naming or earlier regenerations cannot overwrite it, while preserving the topic's icon. Errors display inline without losing typed input; duplicate presses while busy are ignored, and an in-flight save holds the dialog open until completion.
- **One-step regeneration (`POST /topics/{topic_id}/regenerate-title`)**: regenerates and persists both title and icon in one request (used for TODO topic icons and remote terminal chat's `/topic title regenerate`). Preserves existing metadata until success, rejects concurrent requests (`409`), increments `title_revision`, invalidates pending initial naming, and rejects empty or system topics (`400`).
- **Prompt sanitation & caps**: all title-generation prompts strip slash commands, reasoning blocks, tool logs, and incomplete replies, capping each user message at **600 characters**, each completed assistant reply at **400 characters**, and total input at **8,000 characters**.

#### Reply Author and Footer

- **Author header**: in Solo mode, replies inside an opened topic display a quiet header line above the message with the topic avatar's logo and name (for example, `Frost Fox`). Direct replies in Solo itself and all replies outside Solo mode omit this header. Nothing renders above user messages.
- **Footer metadata**: below each reply, to the left of **Copy** (shown on hover), a persistent line displays elapsed duration or a summary of plan, activity, reasoning, and processes that opens the detail panel when clicked. User message timestamps sit on the same footer row as **Edit** and **Copy**.

#### Editing Sent Messages

- **Availability**: each text-bearing user message in an owner topic displays an **Edit** button (24pt pencil icon left of **Copy**, visible on hover/focus on desktop and always on touch screens). Slash commands other than `/think` cannot be edited, and Agent Link and TODO topics omit Edit. While any task in the topic is running or waiting on an approval or question, Edit controls are hidden, open edits cannot submit, and the runtime rejects replacement requests—active runs are never implicitly stopped.
- **Edit mode UI**: clicking **Edit** loads the message text into the composer, outlines the target bubble in blue, fades all subsequent rows slated for replacement, shows a single-line quote banner above the input (pencil icon, `EDITING`, ellipsized preview, **Cancel**), and relabels Send to **Send edited message**. File attachment is disabled during editing: any pre-existing draft text and staged files stay parked, while the edited message's original attachments carry forward automatically.
- **Cancel vs. submit (`POST /tasks/{task_id}/replace`)**:
  - **Cancel**, `Escape`, or leaving the topic exits edit mode without a network request and restores the parked draft. Blank edits cannot be sent.
  - **Submitting** keeps the current transcript visible until the runtime accepts the replacement. Once accepted, the target turn and all later turns are purged from stored history and future prompts, any context checkpoint summarizing removed turns is dropped on the next run, the topic's coder sessions reset, the edited turn and its new reply run, and the parked draft returns to the composer. Rejected edits display the error inline for retry; if a reloaded conversation no longer contains the target message (edited elsewhere, or accepted without starting a run), edit mode closes.

#### Agent Link Topics

- Inbound messages received from peer agents over Agent Link are stored in one read-only topic per peer (`_agentlink_<instance_id>`, titled after the peer agent).
- Once at least one peer topic exists, an **Agents** toggle appears in the topic sidebar header listing peer topics with profile images, newest first (excluded from standard date and tag views).
- Agent Link topics replace the composer with a read-only banner and cannot be renamed, tagged, or deleted.

#### TODO (Cron) Topics

- **Per-job topics (`_cron_<task_id>`)**: each TODO (cron) job records its executions in a dedicated read-only topic named after the item (synced when saved in TODO or on its next run). Heartbeat runs stay in Awareness (legacy TODO runs recorded in Awareness before per-job topics remain there).
- **Sidebar TODO view**: clicking the always-visible alarm-clock toggle in the topic sidebar (shown even if no user topics exist) lists TODO topics ordered by latest run and updates live; clicking again returns to the date list (date and tag views exclude TODO topics; an empty state explains when no job has run yet).
  - Each row shows a secondary `Provider · Model` line (for example, `OpenAI · gpt-5.2`) resolved from `/todo/tasks`: the job's configured LLM profile, or `jobs_default_route` (`awareness` → `heartbeat` → built-in `default`, falling back to `llm_default_route` when omitted) when unset or unconfigured. Completed one-time jobs or deleted jobs show the model recorded on their last run, or `No longer scheduled` if none was recorded.
- **Read-only rules & capsule toolbar**: `POST /tasks`, renaming, tagging, deletion, and workspace mutations (`PUT`/`DELETE /workspace` return `400`) are rejected. In place of the composer, a centered bottom capsule toolbar (matching the bottom navigation's glass/opaque surface, hairline, shadow, and spacing) provides two buttons:
  - **Start / Stop**: **Start** triggers an immediate run (`POST /todo/tasks/{id}/run`) without altering the schedule and stays busy until listed by the runtime. While active, it switches to **Stop**, halting only that execution (`POST /todo/tasks/{id}/stop` with `run_id`).
  - **View Job**: opens `/todo?task=<id>`, selecting the item once loaded and clearing the query parameter (or noting if the item is gone).
  - **State syncing**: queries `/todo/tasks` on open and on topic activity changes, and polls `/todo/runs` (and checks for new runs) every **5 seconds** while open, dropping stale responses from closed topics or switched agents. While loading, on load failure (reported above the capsule), or when the job no longer exists (noted above the capsule), **Start** is disabled and **Stop** never appears; **View Job** stays enabled unless the job is gone. Failed Start/Stop calls report the error above the capsule and reflect runtime state.
- **Icon, context, and workspace**: uses an alarm-clock icon until the first run generates a theme icon from the task prompt; the right panel's regenerate button updates only the icon (no rename or delete buttons). Runs record context usage under the topic for the **Window Used** row and inspector. The right panel's **Workspace** tab displays the effective workspace read-only (`workspace_dir` with source `todo`, else default workspace, or the latest run's workspace if the job is gone) and hides when none exists.
- **Folding quiet (`nothing`) scheduled runs**:
  - When a scheduled run ends `done` and `llm.routes.decision` uses a profile distinct from the main loop, the runtime evaluates `todo.run_outcome` (`result`, `nothing`, or `problem`) on the task prompt and final output, saving `result.outcome` alongside `result.final`. If `llm.routes.decision` shares the main profile, or if evaluation fails, exceeds **30 seconds**, or returns anything else, `result.outcome` is omitted and the run renders in full (evaluation never fails a run). Manual, failed, stopped, heartbeat, and legacy runs are skipped.
  - One or more consecutive `nothing` runs collapse into a single centered summary row (hollow marker, e.g. `8 runs, nothing to do`, time span, caret); any non-`nothing` run closes the group and renders in full. Expanding the summary shows one compact line per run (timestamp and single-line reply preview without repeating the task text), and clicking a row expands the full run inline without deleting data.
  - Quiet `nothing` runs do not bump the topic in the TODO list, mark it unread, fire notifications, or advance `latest_done_task_id` in `/topics/activity` (scheduled runs bump their topic on completion unless `nothing`; manual runs bump on start).

### Tasks, Files, TODO Editor, Contacts, and Audit

- **Tasks**: read-only task list and detail inspector.
- **Files**: compatibility editor rendering `cron.yaml`, `identity.yaml`, `soul.md`, and `HEARTBEAT.md` from `agent.db` rows and parsing saves back into SQLite.
- **TODO editor Stop & Heartbeat**:
  - **Stopping a run in TODO**: while a saved job is executing, its editor header displays **Stop** (desktop and mobile), canceling that specific `run_id` via `POST /todo/tasks/{id}/stop` without modifying the job, schedule, future runs, or completed side effects (idle, waiting, unsaved items, and Heartbeat show no Stop). Once clicked—or if another client is stopping the run—the button shows `Stopping…` and ignores duplicate presses while polling `/todo/runs` every **1 second**, reporting `Stopped "…"` when canceled or `"…" finished before it could stop` (or `failed`) if it ended naturally first, and updating the last-run indicator (`· Stopped`). Request failures display the error and re-enable **Stop**; untracked runs report they are no longer running. Later runs receive a fresh Stop button.
  - **Heartbeat workflows**: inside TODO, renders each heartbeat workflow as a card with title, enable/disable toggle (disabled workflows are saved without running), and Markdown instructions, supporting add, move up/down, delete, and full-list save.
- **Contacts**: dedicated sidebar view backed by the `contacts` table in `agent.db`, with status filtering (`all | active | inactive`) and circular cached profile avatars (with deterministic initial fallback) loaded through the selected endpoint's authenticated proxy route.
- **Audit**: cursor-paginated viewer (`limit` + opaque `cursor`) for Guard JSONL audit logs, ordered newest-first and grouped by `run_id`. `OutputPublish` events set `body_omitted_from_audit: true` in raw JSONL when final response bodies are intentionally omitted. Guard writes `guard_audit.jsonl` as the canonical ledger alongside optional per-decision mirrors (`guard_audit.allow_with_redaction.jsonl`, `guard_audit.require_approval.jsonl`, `guard_audit.deny.jsonl`).

### Settings, Keyboard Shortcuts, and Localization

- **Settings** (top-right header, beside the endpoint switcher):
  - **Endpoint-targeted**: Agent, Tools, Skills, Persona, Channels, Managed Runtimes, Guard, update checks, and provider account actions apply to the selected Console endpoint. Agent tool switches mirror `config.yaml` under `tools.<name>.enabled` (including `tools.spawn.enabled`).
  - **Browser-host local**: UI language selection and the danger-styled **Logout** button apply strictly to the local browser/app host.
- **Keyboard shortcuts**: customizable bindings for new topic, topic search, focusing the composer, stopping the active task, switching pages, and toggling the sidebar, with separate browser vs. desktop-app defaults stored per environment (**Settings → Keyboard shortcuts**). Active in desktop browser layouts, the desktop app, and the Android app with a hardware keyboard attached; disabled (along with shortcut hints and the Settings panel) on phone layouts without a hardware keyboard. See [Keyboard shortcuts](console/keyboard-shortcuts.md).
- **Localization (i18n)**: supports English, Chinese, and Japanese. The language selector appears on **Login** and **Settings** (not in the top navigation bar).

---

## Solo

Solo is the owner's single continuous conversation with an agent, backed by the reserved topic `_solo`.

- **Modes & reserved topic**: the Chat page switches between **Solo** and **Topics** modes via the menu beside the page title or **Settings → General** (persisted per device). Topics mode lists ordinary topics and work threads; `_solo` itself has no row in the topic list, cannot be deleted, renamed, or tagged, and is created lazily on the first request for `_solo` or the topic list. `GET /topics` places `_solo` first on page 1 regardless of newer topics and omits it from subsequent pages. Against older runtimes that return no `_solo`, the Console hides the mode selector and stays in Topics mode.
- **Audience & terminal access**: Solo belongs solely to the Console owner (channel bots maintain their own audiences). In `morph chat`, `/solo` (or `/topic switch _solo`) opens `_solo`. When connected via `--runtime-url`, work threads behave identically to the Web UI; in standalone local `morph chat`, `work_thread` is unavailable (background threads would terminate when the CLI exits), so Solo reads recent threads, handles short tasks in the local workspace, directs longer work to the Console, and still records source chips.

### Work Threads and Workspaces

Owner chat runs in Solo, ordinary topics, and work threads all list `work_thread` directly with one unified schema alongside `workspace_list` and `topic_search` in [Other topics and workspaces](#other-topics-and-workspaces) (`workspace_use` and `topic_read` stay deferred via `tool_search`), keeping the cached tool prefix byte-identical across turns without requiring a `tool_search` hop to dispatch a thread. Calling `work_thread` from inside a work thread is refused at execution time.

- **Routing**: per message, the agent answers inline, recalls from memory/journal/topics (`topic_search`, `topic_read`), performs quick checks in the current topic via `workspace_use`, or delegates background work to a **work thread** via `work_thread` (in Solo mode, Solo's prompt also routes any task or single timed/slow command expected to wait more than ~15 seconds of wall-clock time into a work thread so Solo stays responsive).
- **Work threads**: ordinary topics titled for the delegated job, marked with the originating topic ID in `started_from` (`_solo` for Solo), badged in the topic list, and optionally bound to a target workspace (omitted for folderless commands, network checks, research, or writing; required for new direct coding-CLI threads). Thread tasks run asynchronously through the standard task queue so the caller stays responsive. `work_thread` can also dispatch follow-up work to an existing thread or ordinary topic (`workspace` may be omitted when continuing `topic_id`). The caller cannot target its own topic.
- **Workspace authorization**: when `workspace` is passed (required for new direct coding-CLI threads; optional for model-backed threads and continuations, though ambiguous project-folder work still asks the user instead of guessing), the path is validated by the same rules as `workspace_use` (a known workspace or an absolute/`~/` path named in the user's message; never denied paths or state directories). Starting the thread with a workspace authorizes that workspace as the thread's own attachment—writes, shell commands, and subsequent `workspace_use` calls inside the thread require no workspace-switch approval (preventing background threads from stalling or expiring on workspace prompts). Guard policies, forced-approval tools, elevated commands, and coding-agent permissions still prompt normally.
- **Managed parallel Git worktrees (`worktree: "new"`)**: passing `worktree: "new"` to `work_thread` (or to `POST /plugins/orchestration/topics` / `morph plugins topic create --worktree new`) provisions an isolated Git worktree under `<file_state_dir>/worktrees/<id>` on a fresh `morph/<suffix>` branch so parallel work threads and direct coding-CLI sessions can edit the same repository without colliding.
  - *Metadata & monorepo paths*: each worktree is recorded in `agent.db` with its resolved main repository root (`repo_root`, so inspection and cleanup remain valid even when created from another linked worktree), `worktree_dir`, `workspace_dir` (preserving `rel_subdir` when started from a subdirectory), `branch`, `base_ref`, and `base_sha`.
  - *`.worktreeinclude` & pure-Go Copy-on-Write*: untracked/gitignored entries listed in the repository's `.worktreeinclude` (such as `.env`, `node_modules`, or build caches) are materialized into the new worktree using pure-Go Copy-on-Write where supported (`Clonefile` on macOS APFS, `FICLONE` ioctl on Linux Btrfs/XFS) with a bounded plain-copy fallback (`2 GiB` non-CoW byte budget and `50,000` shared entry limit; CoW entries charge `0` bytes while still counting toward entries, and symlinks outside the repository root are never followed).
  - *Runtime API & fail-closed cleanup*: `GET /workspace/worktrees` lists managed worktrees with live Git inspection (`dirty_files`, `unpushed_commits`, `behind_base_count`, `git_locked`, `blockers`), `POST /workspace/worktrees` creates one explicitly, and `DELETE /workspace/worktrees/{id}[?force=true]` removes one. Without `force=true`, removal fails closed with HTTP `409 Conflict` whenever any blocker is present (`not_managed`, `git_locked`, `active_session`, `dirty`, `unpushed_commits`, `git_unknown`); `not_managed` (primary checkouts or paths outside `<file_state_dir>/worktrees/`) is always refused even when `force=true`.

### Cards, Summaries, and Source Chips

- **Live thread cards (`solothread_<task_id>`)**: The calling topic records a card for each dispatched thread task (`result.solo_thread`, including `origin_topic_id`), showing avatar heading, title, workspace, participants, and live state (`running`, `waiting for you`, `done`, `failed`, `stopped`). Clicking anywhere on the card opens the thread (each card is a single accessible `Tab` stop named after the thread and state). Active runs animate a border beam around the card (static under reduced motion) with no status icon; other states display a colored icon (question mark, check mark, cross, or stop square) with accessible label and tooltip.
- **Completion summaries (`solosummary_<task_id>`)**: written once when the thread task terminates—even if it ended while the runtime was down, however old the thread—quoting the start of the thread's reply or its failure/stop reason. Inline links and buttons inside the summary keep their own click actions while clicking the card opens the thread. The calling topic receives the summary in its history. An active run continues uninterrupted and the next turn can read the summary. Editing or clearing history in the calling topic preserves `solothread_*` and `solosummary_*` cards, as threads continue independently.
- **Source chips (`result.solo_sources`)**: rendered beneath each Solo reply from successful tool calls in that turn: workspace (shell tools, `workspace_use`, and symlink-resolved `read_file`/`write_file` inside it), started threads, read topics (both open on click; topics with a nonempty `started_from` render as thread chips rather than ordinary topic chips), memory, and journal.
- **Chip usage details**: clicking a workspace, memory, or journal chip opens a dialog breaking down successful tool-call counts from `result.solo_sources[].uses` (`{action, count}`: workspace selected, files read/written, shell commands run, coding-agent use; memory searched/saved/removed; journal searched/read). No arguments, outputs, commands, file paths, file contents, or search queries are stored (legacy replies without `uses` note that details were not recorded).

### Avatars and Participants

- **Topic avatars (`topic.avatar`)**: every topic records an agent avatar ([Agents](arch/agents.md)) pairing a Morph logo colorway with either a generated name or an assigned role:
  - *Name sets*: defaults to **Rare names** (two-part prefix + core names in the style of Diablo II rare items) unless changed on the Persona page's **Names and roles** panel, never sharing the subagents' active name set. Stored by set ID, index, and parts so names localize cleanly (`"Frost Fox"`, `霜狐`, `霜の狐`); unused names are drawn first, and pre-avatar topics derive a deterministic rare name from their ID.
  - *Role sets*: when `avatars.role_set` is configured ([Agents](arch/agents.md#roles)), new topics assign a role instead, storing `role_set`, `role`, and `name` (e.g., `"Builder-2"` when another active topic holds the role), displayed verbatim across all languages.
  - *Placement*: Solo dashboard and overview rows lead with the avatar logo and open their subtitle with its name; thread cards and summaries use it in headings (`"Frost Fox started"`, `"Frost Fox is done"`).
- **Thread participants**: thread cards and summaries show subagents and coders spawned by the thread's task (nested workers included)—profile image, name, and state for the **3 newest**, plus `+N` for the rest (clicking opens the thread).
  - Stored on `result.solo_thread` as `participants` (newest **32** entries: `id`, `name`, `name_set` + `name_index` or `role_set` + `role`, `profile_image_index`, `kind`, `status`) and `participants_omitted`, omitting prompts, outputs, results, and processes. Updated on worker start and status transitions (not output chunks) and preserved across pauses, completion, and restarts (workers still marked running at parent completion inherit the task's terminal status; failed workers remain failed). Tasks without workers and legacy cards omit the row.
  - Under a Solo reply that started a task (`task_id` on the chip source), the corresponding thread chip displays the same worker avatars, `+N`, and tooltip/accessible summary whenever that task's card is loaded in history (read-only thread chips, multi-run thread chips without a single `task_id`, unloaded cards, and other chip types are unchanged).

### Dashboard, Overviews, and Navigation

- **Back to Solo (mobile)**: on phone layouts, Back navigation (top-bar arrow, Android Back, iOS edge swipe) from any topic opened via Solo (thread card, thread chip, or topic chip) returns to Solo; topics opened any other way return to the topic list. Desktop layouts omit this Back arrow.
- **Solo Dashboard**: ~314 pt side column on wide windows (shown even with zero threads or jobs) or a top-bar toggleable sheet on phones:
  - *Positioning*: on wide windows, sits to the **right** of Solo's conversation (yielded to the workspace panel when open), and crosses to the **left** of any topic opened from Solo—preserving expanded groups and scroll position as the navigation list alongside an optional right-hand workspace panel. The toolbar's dashboard toggle hides/shows it in both places (persisted per device).
  - *Sticky header*: keeps **Solo** pinned at the top to return to `_solo` (highlighted while `_solo` is active), highlights the active topic row across group transitions, and includes an overview back-link when a topic was opened from an overview page.
  - *Current threads* (`started_from: "_solo"`, up to **5 rows** per collapsible group ordered by latest update, with live counts or `N+` while older pages remain unloaded, and blank before initial load or on error):
    1. **Wait for you** (expanded by default when non-empty): open question, pending approval, or unviewed completion (completions newer than the topic's first observation in this session stay unviewed until the topic itself is opened in an active window; viewing Solo, the dashboard, or overviews does not clear them, and questions/approvals stay until answered).
    2. **Working** (collapsed by default): active execution with nothing waiting on the user.
    3. **Other threads** (collapsed by default; reads no older topic pages while shut): queued tasks, non-approval pending tasks, failed, canceled, and historical threads.
    - Manual group expand/collapse states persist across topics opened from the dashboard until leaving Solo mode or switching agents (on phones, until leaving Solo's conversation).
  - *Jobs at work*: up to **5 rows** for TODO jobs with an active execution (`GET /todo/runs` or `cron_running`, scheduled or manual, regardless of enabled/disabled/one-time/deleted state; stopping runs count until terminated; excludes queued runs, idle schedules, and Awareness). Joined to topics via `job_id` (or legacy `_cron_<job_id>`); live runs whose topic is not yet created show an inert row until ready.
- **Overviews (`See all`)**: read-only full-page views at `/e/<agent>/solo/threads` (all three thread groups) and `/e/<agent>/solo/jobs` (**Working** and **Other job topics** for queued/ended runs and orphaned job topics). All sections render expanded with counts; **Wait for you** and **Working** load completely regardless of topic pagination, while the final section paginates older topics. Legacy `?show=<section>` URLs (e.g., `?show=working`) scroll to that section on initial load only. Topics opened from an overview return to the same scroll position on back-navigation, and job topics open as conversations inside Solo mode.

### Context Isolation and Untrusted Replies

- **Context & inheritance**: a new model-backed work thread started from Solo or an ordinary (non-incognito) owner topic on the same resolved LLM route inherits the origin's context prefix once at creation (origin checkpoint, rendered origin history, and the calling turn's user message) so its first request shares the cached prefix with the calling run ([Prompt Inventory](arch/prompt.md#request-layout-and-prompt-caching)). The inherited prefix is kept separately as context rather than thread messages—the Console thread page, `topic_read`, and `topic_search` show only the thread's own messages—and stays prepended until thread compaction folds it. Threads on another model profile, direct coder threads, incognito origins, and continuations do not inherit context and receive a trailing origin note instead. Solo itself retains only summaries and links, injecting its Solo block (including recent threads) and other per-run notes after history so Solo's system prompt stays stable as threads start and finish.
- **Untrusted thread output**: because thread replies may echo external untrusted content (web pages, files), both the Solo prompt's thread table and history summaries wrap thread text inside explicit data-only markers instructing the model never to interpret it as instructions.

---

## Other topics and workspaces

Owner chat runs—submitted from Console chat or `morph chat` inside one of the owner's topics—execute in their topic's workspace and receive four cross-topic tools (`workspace_list` and `topic_search` are always visible; `workspace_use` and `topic_read` are deferred via `tool_search` when enabled, keeping the initial visible tool set identical across Solo, ordinary topics, and work threads):

- **`workspace_list`**: lists known workspaces—those attached to owner topics (with topic titles), the default `workspace_dir`, and the latest **100** recently used workspaces (`workspace_uses` in `agent.db`), ordered most-recently-used first with path, existence check, and last-used timestamp (recorded whenever an owner chat task starts in or switches to a workspace).
- **`workspace_use`**: switches the active task's workspace for the remainder of that run without modifying the topic's saved workspace attachment, logging `Using <path>` in task activity. Updates `read_file`, `write_file`, the working directory of `bash` / `powershell`, `coder`, `spawn`, and `send_file`'s `workspace_dir` / `workspace_dir/` resolution.
  - *Path rules*: target must be a known workspace (or folder inside one) or an absolute / `~/` folder explicitly named in the user's message. `tools.read_file.deny_paths`, protected state files, and the agent's state directory are always rejected (including via symlinks).
  - *Approvals*: switching requires no dedicated workspace approval—reads, writes, and commands (`write_file`, `bash`, `powershell`, `coder`, `spawn`, `image_generate`, `image_edit`, including calls later in the same step or inside codemode scripts) execute just as they would in the topic's attached workspace. Guard policies, forced-approval tools (`skill_install`, `plugin_install`, `config_set`), elevated commands, and coding-agent permission settings still prompt normally and resume in the switched workspace. Legacy approvals with reason `workspace_switch_requires_approval: <path>` retained across an upgrade remain honored (pending ones wait for decision or expiry, denied ones abort, and approved ones resume in the switched workspace).
- **`topic_search`**: searches owner topics by title, tags, and user/assistant message text, ordered by most recent activity, returning topic ID, title, last activity, workspace, and a brief excerpt.
- **`topic_read`**: reads an owner topic's conversation newest-first with cursor pagination, returning per-turn user messages (capped at **2,000 characters**), assistant replies (capped at **4,000 characters**), attachment filenames, and topic workspace.

**Scope**: excluded from TODO runs, Awareness, Agent Link, other Console system tasks, channel runtimes, and subtasks (subtasks inherit their parent's active workspace at launch); every invocation verifies it originates from its bound owner run. Listed under the Console column in **Settings → Tools** (no configuration keys). See [Tools](./tools.md#other-topics-and-workspaces-console).

---

## Message reactions

In Console chat, `message_react({"emoji":"👍"})` attaches a single emoji reaction to the user message that initiated the calling task:

- **Target binding**: always targets the originating user message—never selecting the newest message, accepting no target ID arguments, and remaining unaffected by subsequent or steered messages. Validates the originating task's topic and conversation before writing; missing, nonexistent, or unauthorized targets return an error rather than falling back to a text reply.
- **Emoji semantics**: messages start without a reaction. Repeating the same emoji is idempotent; sending a new emoji replaces the previous one. Accepts a single Unicode emoji (including flags, skin tones, and joined sequences). Applying a reaction creates no assistant message, while any final text reply still renders normally.
- **Storage & transport**: stored in the optional `user_reaction` field on task details and task lists (separate from `result`), persisted via Console's journal and persistence settings across reloads. Delivered live via task WebSocket frames (`user_reaction` + `task_id`), HTTP task polling, and remote Console WebSocket relays. Other channel reaction tools keep their native behavior; no configuration keys are required.

---

## Messages to running subagents

Messages sent from the main chat composer during an active task steer the main agent. Subagents launched via `spawn` can also be messaged directly at any nesting depth while running:

- **Worker panel composer**: opening a running `spawn` subagent's panel from its chip in the task's worker roster reveals a message input at the bottom (at the foot of the bottom sheet on phones). Sending queues the message exclusively for that worker under `YOU > <worker>`, displaying `queued` until the worker's next step (never interrupting an active model request or running tool) and then `applied` with the 1-based step number. The worker receives it as a direct instruction from the user rather than its parent agent, and its return metadata notifies the parent agent that the user redirected it.
- **Boundaries & fallbacks**:
  - Finished workers omit the input field.
  - External coding CLIs (`coder`) cannot accept mid-run messages; their panel omits the field and explains why.
  - If a worker finishes before send completes, the request is refused, the draft remains in the field, and the panel offers **Send to the main agent** (sent only on explicit click). Messages still queued when a worker exits display as unapplied (`dropped`) with the same **Send to the main agent** button.
  - Agent Link (`agent_send`) conversations do not support subagent steering.
- **Persistence**: recorded in both `result.activity.workers[].messages` and `result.child_messages` on the task so records survive reopening the topic, and included in subsequent topic history as user turns noting which subagent received the message and whether it was applied.

### API

`POST /tasks` (through `/api/proxy`) with `steer_target_child_id` targets a specific running subagent by roster worker ID (e.g., `worker-2`) or subtask ID (`sub_…`). `task` carries the literal message text (a leading `/` is not treated as a command) and `topic_id` names the active topic. File attachments and job references are rejected with `400`. Omitting `steer_target_child_id` steers the main task.

- **Queued (`200`)**: returns `{"id","status":"running","topic_id","steer_target_task_id","steer_target_child_id","steer_target_child_task_id","steer_target_child_name","steer_status":"queued"}`, where `id` and `steer_target_task_id` identify the running parent task; no new task row is created.
- **Refused (`409`)**: nothing is queued; returns `{"error","code","task_id","child_id","child_name"}` with `code` set to:
  - `no_active_run` — the topic has no running task
  - `child_not_found` — unknown worker/subtask ID
  - `child_finished` — the worker has already returned
  - `child_unsupported` — external `coder` or non-steerable process
  - `stopping` — the parent task is stopping
  - `full` — the worker's steer queue is full
  - `empty` — blank message text

  The Console offers **Send to the main agent** on `child_finished`, `no_active_run`, and `child_not_found`.

### Live events

On the task's live WebSocket (`/api/stream/ws`, authenticated with a `/api/stream/ticket`), `activity` frames expose `activity.workers[].messages` as an array of `{"text","status","step","at","applied_at"}`, where `status` progresses from `queued` to `applied` (with 1-based `step` indicating the first model request that saw the message) or `dropped` (if the worker returned or the task stopped first).

At the runtime trace level, `steer_queued`, `steer_applied` (including `step`), and `steer_dropped` events record `worker.id`, `run_id` (subtask ID), and `args` (`target: "child"`, `child_id`, `child_task_id`, `parent_run_id`), persisted in the task trace read by terminal chat's `/agents` inspector.

---

## Names and roles

The **Names and roles** panel on the **Persona** page configures how topic avatars and spawned helpers are named ([Agents](arch/agents.md#roles)), saving together with persona edits via the page's Save bar:

- **Selectors**: two dropdowns—**Avatars** and **Subagents and coders**—each list the built-in name sets (**Great scientists**, **musicians**, **artists**, **Rare names**) followed by non-empty role sets (with role counts). A name set chosen in one selector is disabled in the other; role sets can be assigned to both simultaneously, and role sets with zero roles cannot be selected.
- **Role sets list & editor**: lists each role set (name, role count, and assigned target kinds) plus a dashed button to add a set. Selecting a row opens a side pane (bottom sheet on phones) containing:
  - Set **Name** and a **Roles** section (`+` adds a role; roles fold accordion-style, one open at a time).
  - Per-role fields: **Name**, **Use when** (selection hint for the agent), **Prompt** (pencil opens a modal editor; opening lines preview inline), **Model profile** (Default, any Models-page profile, or detected local **Coding agents** as `coder:<backend>`; removed profiles/coders remain visible until changed), and **Remove role**, plus **Delete role set** in the pane footer. Closing the pane preserves unsaved edits until Save.
- **Constraints & templates**: an assigned role set cannot have its last role deleted; deleting an assigned role set reverts its target kind to its default name set (or the first free name set if the other selector uses it). Built-in templates (**Engineering Team**, **Research Team**, **Writing Team**) appear in English across all UI locales and can be edited or deleted; editing saves a user-owned set under the same name.
- **API (`GET` / `PUT /settings/agent`)**:
  - `GET` returns `tools.agent_role_set` and `avatars.role_set` (empty when using a name set or referencing a nonexistent ID) plus `role_sets[]` (`id`, `name`, `template`, `builtin`, and `roles[]` with `id`, `name`, `use_when`, `prompt`, `model_profile` — profile name or `coder:<backend>`, see [Agents](arch/agents.md#assigning-a-role)). Runtimes without `role_sets` display name-set selectors only.
  - `PUT` accepts both picks and the complete `role_sets` list (generating missing `id` values from names) and rejects picks referencing missing/empty sets or lists that delete/empty an active set.
- **Display**: helpers and avatars assigned a role render their exact recorded role name across every UI language (worker panels, thread cards/participants, and topic reply headers).

---

## The user's name

Each Console instance addresses one human owner stored in `console.user_name` on the server—shared across every browser, app, and session connected to that Console, and completely separate from any agent's persona (name, profile image, or soul) locally or on remote endpoints.

- **Setup step (`/e/<agent>/setup/user`)**: first step of Setup ("What should we call you?"), preceding appearance (theme and font size; see [font-size.md](console/font-size.md)), model, agent name, and soul.
  - Clicking **Continue** sends `PUT /settings/console` with `{"config_changes":{"console.user_name":"…"}}` alone and advances only after the server confirms the save (errors keep the page and typed input intact; leaving without Continue saves nothing; revisiting via Back or "Your name" on the summary page shows the saved name).
  - Unfinished Setup always starts here while no name is saved (including on direct links to later Setup steps) and resumes at the first unfinished step once saved. Consoles configured before this step existed are never forced into Setup and default to `"Console User"`.
  - Re-opening `/setup` or `/e/<agent>/setup` on a finished Console starts here with the saved name pre-filled; Troubleshooting flows returning to Setup open `/setup?resume=1` to land on the final summary page, while single-step repairs (`?repair=<key>`) open their targeted step.
- **Validation (`internal/consoleuser`)**: single line of **1 to 80 Unicode code points** after trimming surrounding whitespace. Blank values, strings over 80 code points, line breaks, and control characters are rejected without truncation by both UI and server. Internal spaces, CJK characters, and emoji are valid. Rendered strictly as plain text (never HTML or Markdown).
- **Runtime usage & immutability**:
  - Recorded on each new Console task's `console:user` participant (ordinary topics, Solo messages, and work threads/cards), passed as the inbound sender's display name (updating the Console contact and visible to the agent as sender nickname in current and historical prompts), and displayed in UI targets such as TODO Console destinations.
  - Internal identifiers (`console:user`, `console`), login `account` (`GET /auth/me`), approval actors, contact IDs, routing, and historical tasks never change—older messages retain the name recorded when sent (or `"Console User"`).
- **API, environment, and CLI**:
  - `GET /auth/me` returns `user_name` (`""` when unset) and `display_name`; changes apply to the next submitted message without restart or re-login.
  - `MISTER_MORPH_CONSOLE_USER_NAME` overrides from the environment and makes the Setup field read-only.
  - `morph config set console.user_name <name>` saves the trimmed name or rejects invalid input (`--unset` clears it); `morph config import` and `morph config edit` reject invalid non-empty names (empty clears); the agent's `config_set` tool cannot touch `console.*`; invalid hand-edited config file values are ignored in favor of `"Console User"` until replaced.

---

## Restart

Saving settings flagged as `process_restart` or `runtime_restart` displays a **Restart now** banner that invokes `POST /api/system/restart`:

- **Active-task guard**: returns `409` while Console tasks are queued or running unless `{"force": true}` is sent (the banner asks for confirmation before forcing).
- **Graceful shutdown & re-exec**: shuts down identically to `SIGTERM`—stopping HTTP listeners and managed runtimes, and closing SQLite stores and MCP servers—before re-launching the binary with the exact same arguments, environment, and working directory:
  - **Linux & macOS**: replaces the image in-place via `execve`, preserving the PID so `systemd`, `launchd`, Docker, and the desktop app continue tracking it without stop, failure, or start-limit events (picking up any updated binary on disk).
  - **Windows**: spawns a new process and exits the current one (under a Windows service manager, restart the service instead).
- **Client reconnect**: the Console is unreachable for ~1 second; the SPA polls until the server responds and reloads automatically.

---

## API Surface

All Console host endpoints below are mounted under `<console.base_path>/api` (default `/api`).

### Authentication and Session Endpoints

A login belongs to a device. A client that sends the same `device.id` at each login stays one device (the Console app does); a login that names none is a device of its own. A device is forgotten once it has no session left. **Settings → Remote Control → Devices** lists them and logs them out.

A **trusted device** logs in again without the password: it holds a key the Console has the public half of, and signs a challenge with it. Trusting a device asks for the password. The trust lasts 90 days, and ends sooner when the device is logged out from the list, logs out itself, or the password changes. A Console without a password trusts no device, and one that cannot read its saved password takes no trusted login either.

The Android app offers **Trust this device** on its login page, on Android 11 or later with a screen lock. The phone's key is made in the Android Keystore and never leaves it, and every login with it asks for the screen lock (a fingerprint, a face, or the PIN, pattern or password) in the system's own prompt. That rule belongs to the key itself, so the app cannot log in unasked. When the prompt is dismissed, or the Console no longer trusts the phone, the password field is there as before. Removing the screen lock destroys the key. The web Console, the desktop app and the iOS app do not offer it.

A new Console password ends every session made under the old one: at once for every device but the one that changed it in Settings, and at the next start however else it was changed (`morph config`, the config file, the environment).

| Method & Path | Description |
| --- | --- |
| `GET /auth/config` | Returns authentication requirements (`password_required`, and `config_unavailable: true` while the saved password cannot be read: the Console then takes no login, `POST /auth/login` answers `503` with `code: "config_unavailable"`). |
| `POST /auth/login` | Authenticates and issues a Console session bearer token. The body may carry `device: {id, name, platform}`, what the client says of itself for the list of devices: `id` is an id the client made once and keeps (16 to 128 characters), `platform` is `web`, `desktop`, `android` or `ios`. |
| `POST /auth/logout` | Revokes the current session token. |
| `GET /auth/me` | Returns fixed `account`, `expires_at`, saved `user_name` (or `""`), and `display_name`. |
| `GET /auth/devices` | Lists the devices that are logged in: `{managed, items}`, each item with `id`, `name`, `platform`, `browser`, `system`, `last_ip`, `created_at`, `last_seen_at`, `expires_at` and `current` (the caller's own). `managed` is `false` on a Console without a password, which has none to manage. |
| `POST /auth/devices/revoke` | Logs a device out: `{"id": "..."}` ends that device's sessions, `{"others": true}` those of every device but the caller's. |
| `POST /auth/devices/trust` | Makes the caller's own device a trusted one: `{"password", "public_key"}` (the Console password again, and the device's ECDSA P-256 public key as base64 of its DER SubjectPublicKeyInfo); answers `server_id` and `trust_expires_at`. `{"trusted": false, "id"}` ends a device's trust (the caller's own without `id`). |
| `POST /auth/trust/challenge` | No session needed. `{"device_id"}` → `{challenge, server_id, expires_in}`: a challenge for that device to sign, good once and for two minutes. |
| `POST /auth/trust/login` | No session needed. `{"device": {id, ...}, "challenge", "signature"}` logs a trusted device in: `signature` is base64 of its ASN.1 ECDSA signature (SHA-256) of the four lines `mistermorph-console-device-trust-v1`, `server_id`, the device's `id`, and the challenge, joined by line feeds. A refusal is `401` with `code: "trust_rejected"`. |
| `POST /auth/renew` | Extends a live session by `console.session_ttl` (keeping the same bearer token) and returns `{"ok", "authenticated", "expires_at"}`. `agent.db` writes are monotonic and throttled (`min(10m, ttl/5)`, floor `1s`); expired, invalid, or logged-out tokens fail with `401` and are never revived. |
| `/auth/codex/*`, `/auth/xai/*` | Provider OAuth sign-in and account management routes. |

### Console Settings and System Endpoints

- `GET /settings/agent`, `PUT /settings/agent` — reads/updates agent configuration (the `tools` payload mirrors `config.yaml`, e.g. `tools.spawn.enabled` and `tools.bash.enabled`, alongside `tools.agent_role_set`, `avatars.role_set`, and `role_sets`).
- `POST /settings/agent/models` — lists available models for the configured provider/credentials.
- `POST /settings/agent/test` — tests agent LLM connectivity.
- `GET /settings/console`, `PUT /settings/console` — reads/updates Console host configuration.
- `GET /settings/tools/schemas` — returns built-in tool descriptions and parameter schemas (plus channel tools per channel) for the **Tools** page.
- `GET /settings/auto-update`, `PUT /settings/auto-update` — reads/updates auto-update preferences.
- `POST /settings/auto-update/check` — compares the release channel's latest version against the running server:
  - Query parameters: `channel` (unsaved channel override; empty uses the build channel), `download_os` (`android`, `ios`, `darwin`/`macos`, `linux`, `windows`; empty if unknown), and optional `download_arch` (`GOARCH`).
  - Client `download` object (included when `download_os` is requested, targeting the **client** device rather than the server): `status` is `available` (`url`, `name`, `size`, `checksum`, `platform`), `choose` (OS known, architecture unknown: per-arch entries in `options`), or `unavailable` (`reason`: `unknown_platform`, `not_published`, or `unreachable`). Android resolves `MrMorph-android.apk` from `release.json` (universal `arm64-v8a` + `armeabi-v7a` APK); desktop OSes read the update manifest; mismatched platform assets are never offered. Top-level `platform`, `asset_url`, and `checksum` always describe the server itself (left empty rather than failing when `download` was requested and the server platform is absent from the manifest).
  - **Settings → System → Updates** calls this with `channel=community` for **Server version**, and on Android also with `download_os=android` for **Shell version** (comparing `latest_version` against the installed app rather than server `update_available` / `current_version`; see [the app notes](app.md#shell-and-server-versions)).
- `POST /system/restart` (`{"force": false}`) — restarts the Console process; see [Restart](#restart).

### Notifications and Stream Tickets

- `POST /stream/ticket` & `GET /stream/ws` — issues short-lived tickets and streams live per-task execution frames over WebSocket.
- `GET /notifications/ws?ticket=…` — live WebSocket delivering opt-in TODO notifications and topic task completions to web and desktop clients.
- `GET /notifications/events` — authenticated catch-up endpoint returning topic task completions from the last **24 hours** (up to **256** events) for intermittently connected clients (Android background watcher):
  - Query parameters: `epoch` and `after` (cursor from an earlier response of the current server start), or `since_ms` (elapsed offline milliseconds by client clock), plus optional `wait` (long-poll up to **50 seconds** when no events match immediately).
  - Response: `{"epoch","cursor","active","events":[{"id","type","topic_id","status"}]}`, where `active` counts currently queued or running chat tasks. Emits the exact same chat task completions as `/notifications/ws` (excluding TODO runs, Awareness, Agent Link, and steers; identifiers and status only).

### Endpoints and Runtime Proxy (`/endpoints`, `/proxy`)

- `GET /endpoints` — lists `Console Local` and configured remote endpoints with health status.
- `/proxy?endpoint=<ref>&uri=<runtime-path>` — forwards authenticated requests to the selected runtime. Paginated runtime list endpoints return `items`, `limit`, `has_next`, and optional `next_cursor`.

#### Tasks and Topics (via `/proxy`)

Topic APIs are always available on `Console Local`; remote runtimes without `TopicReader` / `TopicDeleter` return `503`.

- `GET /tasks?limit=<n>[&cursor=<opaque>]` & `GET /tasks/{id}` — paginated task list and single-task detail.
- `POST /tasks` — submits a task or steers an active run; with `steer_target_child_id`, steers a running subagent (see [Messages to running subagents](#messages-to-running-subagents)).
- `POST /tasks/{id}/stop` & `POST /tasks/{task_id}/replace` — stops an active task or replaces an earlier user turn.
- `GET /topics?limit=<n>[&cursor=<opaque>]` & `DELETE /topics/{topic_id}` — lists or deletes topics.
- `PUT /topics/{topic_id}/title` (`{"title"}`) — renames a topic and returns the updated topic (`400` for blank, >72-character, system, or TODO topics; `404` if missing).
- `POST /topics/{topic_id}/title-suggestion` — returns `{"title","icon"}` without saving (`400` for empty, system, or TODO topics; `404` if missing; `503` on LLM failure). Uses configured LLM timeouts rather than the 20-second proxy timeout.
- `POST /topics/{topic_id}/regenerate-title` — regenerates, saves, and returns the updated topic (`title`, `icon`, `title_revision`). Returns `400` for empty or system topics, `404` if missing, `409` for duplicate in-flight requests or concurrent title edits, and `503` on generation failure or unsupported runtime. Uses configured LLM timeout, retries, and fallback (not the 20-second proxy timeout) and cancels on client disconnect.
- `GET /topics/activity` — returns active/unfinished topic states:
  ```json
  {"now":"2026-01-01T00:00:00Z","topics":[{"id":"...","status":"running","running":1,"queued":0,"pending":0,"approvals":0,"waiting":1,"cron_running":1}]}
  ```
  - Fields: `status` prioritizes `pending` (awaiting approval) → `waiting` (awaiting user question answer) → `running`. `running` counts queued + running tasks; `queued` counts those not yet started; `approvals` counts pending tasks awaiting an approval decision; `waiting` (omitted when `0`) counts running tasks awaiting an answer; `cron_running` (omitted when `0`) counts currently executing TODO runs (scheduled or manual `Run now`, excluding queued runs); `latest_done_task_id` omits quiet `nothing` scheduled runs.
  - UI polling & unread marks: polled every **5 seconds** while Chat is visible to render square status badges (breathing hollow/filled blue for running, solid orange for pending, solid blue for unviewed completions). `now` is server UTC time (RFC 3339): a completion observed by Chat counts as unviewed only if later than `first_response.now - first_response_duration` (avoiding client clock skew; against older runtimes without `now`, it must exceed the newest completion in the first response). Whenever any topic reports `cron_running > 0`, the sidebar's TODO alarm-clock button displays the running mark and count in its tooltip/accessible label (e.g., `"TODO runs — 2 running"`), retaining the last count on transient poll errors and clearing on runtime switch.

#### Settings, Persona, Heartbeat, Contacts, Files, and Audit (via `/proxy`)

- **Target Console settings (`mode: console`)**: `GET|PUT /settings/agent`, `POST /settings/agent/models`, `POST /settings/agent/test`, `GET|PUT /settings/console`, `GET|PUT /settings/auto-update`, `POST /settings/auto-update/check`, `/auth/codex/*`, `/auth/xai/*`.
- **Overview**: `GET /overview`.
- **Persona & Heartbeat**:
  - `GET /persona/identity` (`{exists, identity}` including `soul` and `extra`) and `PUT|PATCH /persona/identity` (`name`, `name_alts`, `creature`, `vibe`, `emoji`, `soul`, `extra`).
  - `GET|PUT|DELETE /persona/profile_image`.
  - `GET /heartbeat/workflows` (`{items, task, task_empty}` in order, with effective tick prompt), `PUT /heartbeat/workflows` (`{"items": [...]}` replacing list in order while preserving rows with an `id`), `POST /heartbeat/workflows` (optional `position`), and `GET|PATCH|DELETE /heartbeat/workflows/{id}` (`title`, `instructions`, `enabled`, `position`).
- **Legacy file projections** (rendered from and parsed back into `agent.db`):
  - `GET /state/files` and `GET|PUT /state/files/{name}` (`cron.yaml | identity.yaml | soul.md | HEARTBEAT.md`).
  - `GET /persona/files` and `GET|PUT /persona/files/{name}` (`identity.yaml | soul.md`).
  - `GET|PUT /todo/files/cron.yaml` (TODO list rendered as `cron.yaml` text).
- **Contacts** (whole-file `/contacts/files/*` routes are removed; `/contacts/item` edits a single contact's YAML):
  - `GET /contacts/list?status=all|active|inactive` — may include a derived, endpoint-relative `profile_image_url` when a cached image exists (never persisted to Contact YAML; fetched through the selected endpoint so remote images never read from the local runtime).
  - `GET /contacts/profile_image?contact_id=<contact_id>`.
- **Audit**: `GET /audit/files` and `GET /audit/logs?file=<name>&limit=<n>[&cursor=<opaque>]`.

---

## Security and Caching Notes

- **Password configuration**: `console.password` or `console.password_hash` is optional—leave both empty only on loopback bindings. Even without a password, Console clients automatically acquire and renew a session token unless the user explicitly logs out.
- **Bearer authentication & hardening**: protected APIs require `Authorization: Bearer <token>` headers (tokens are never placed in URLs or logs) when a password is set. Backend anti-bruteforce rate limiting is enabled.
- **No-store caching**: JSON API responses emit `no-store` cache headers, and all SPA `fetch` requests specify `cache: "no-store"`.

### Sliding Session Expiration (`console.session_ttl`)

- **Persistence**: `console.session_ttl` (default `168h` / 7 days) operates as a sliding inactivity window. Sessions are persisted as SHA-256 token hashes in `agent.db` (`console_sessions`), surviving Console restarts.
- **Qualifying user activity**: interactive client events—pointer/touch presses, key presses, browser wheel scrolling, user-initiated route navigations, and chat submissions—trigger a throttled `POST /api/auth/renew` (`clamp(remaining/4, 1s, 15m)` client-side; `clamp(ttl/5, 1s, 10m)` server-side DB write threshold). The bearer token stays unchanged to prevent concurrent replacement races, and expiry updates are strictly monotonic.
- **Multi-tab sync**: browser tabs synchronize renewed expiry timestamps and logouts via `localStorage` (`mistermorph_console_auth_v1`), keeping background tabs alive without duplicate renewals and signing out all tabs together on logout.
- **Non-renewing traffic**: background polling (`GET /api/auth/me`, `GET /api/endpoints`, periodic `/api/proxy` refreshes, Android's `GET /api/notifications/events`, desktop update checks, preview-ticket renewals), cursor-only `mousemove`, passive reading, typing in native desktop/mobile text inputs without tapping/non-input key presses/navigation/send, and open WebSockets (`POST /api/stream/ticket`, `/api/stream/ws`, `/api/notifications/ws`) never extend `console.session_ttl`.
- **Expiry & revocation**: on session expiry or logout, clients immediately close `/api/notifications/ws` and subsequent API or `/api/stream/ticket` requests fail with `401` (an already-open `/api/stream/ws` task socket runs until closed/disconnected, after which reconnecting requires a valid session). Expired, unknown, or logged-out tokens are permanently rejected with `401` by `POST /api/auth/renew` (even when password auth is disabled if a revoked/expired bearer token is presented).

---

## Setup Wizard

When no readable `config.yaml` exists, `morph install` launches an interactive setup wizard that collects Console settings:

- `console.listen`, `console.base_path`, and `console.password`
- Initial `console.endpoints[]` entry (`name`, `url`, and `auth_token` environment variable name)

Upon completion, the wizard outputs a generated `config.yaml` snippet, suggested environment variables, and a live `GET <endpoint>/health` probe result. For loopback endpoint URLs (`localhost`, `127.0.0.1`, `::1`), the wizard auto-generates a runtime auth token wired to `MISTER_MORPH_SERVER_AUTH_TOKEN`.

---

## Build and Development

### Production Static Build

1. Build the Console SPA and stage its static bundle for Go embedding (`./scripts/build-backend.sh` runs both steps and compiles `morph`):

   ```bash
   web/console-nsh/scripts/build-web.sh
   ./scripts/stage-console-assets.sh
   ```

2. Start the Console backend and static host:

   ```bash
   MISTER_MORPH_SERVER_AUTH_TOKEN=dev-token \
   MISTER_MORPH_ENDPOINT_TELEGRAM_TOKEN=dev-token \
   MISTER_MORPH_CONSOLE_PASSWORD=secret \
   go run ./cmd/mistermorph console
   ```

   Example `config.yaml` (`console.endpoints` is optional):

   ```yaml
   server:
     auth_token: "${MISTER_MORPH_SERVER_AUTH_TOKEN}"

   console:
     endpoints:
       - name: "Telegram"
         url: "http://127.0.0.1:8787/runtime"
         auth_token: "${MISTER_MORPH_ENDPOINT_TELEGRAM_TOKEN}"
   ```

3. Open `http://127.0.0.1:9080/`.

### Local Development and Hot Reload

1. **Static directory reload**: build into an external directory and serve it via `--console-static-dir` so subsequent `build-web.sh` runs appear on browser reload:

   ```bash
   web/console-nsh/scripts/build-web.sh /tmp/morph-console
   ./scripts/stage-console-assets.sh /tmp/morph-console
   MISTER_MORPH_CONSOLE_PASSWORD=secret \
   MISTER_MORPH_SERVER_AUTH_TOKEN=dev-token \
   go run ./cmd/mistermorph console --console-static-dir /tmp/morph-console
   ```

2. **Live hot reload**: with a Console running (`morph console` on `127.0.0.1:9080`), run `./scripts/dev-console.sh` and open `http://127.0.0.1:9082/`. Saved edits apply immediately via `nsh`'s dev server and a same-origin `/api` proxy (`Ctrl+C` stops both; override target/ports via `API`, `DEV_PORT`, and `NSH_PORT`).

3. **Type-check and test**:

   ```bash
   cd web/console-nsh
   nsh check
   nsh test --web-host tests/noHost.js
   ```

**Notes**:
- Omitting `--console-static-dir` falls back to embedded SPA assets.
- `./scripts/stage-console-assets.sh` is required before `go run ./cmd/mistermorph ...` because the CLI validates embedded Console assets at startup.
- Optional external endpoints should target running channel processes such as `morph telegram`, `morph slack`, `morph line`, or `morph lark`.

---

## Shared topics in the terminal

### Local Shared History and Process Locking

`morph chat` (or `morph`) executes locally without starting the Console server, binding `console.listen`, or requiring a runtime token (start `morph console` separately for the Web UI).

- **Shared persistence**: terminal chat and Web Console share topic IDs, tasks, replies, workspace attachments, and context checkpoints whenever they share `file_state_dir` and `tasks.dir_name` with `console` included in `tasks.persistence_targets` (disabling persistence disables cross-process history sharing; `morph chat` never alters this setting). `<file_state_dir>/stats/topics_projection.json` is only a derived list cache—local chat reads the shared task store directly.
- **Topic selection & history**: the first message creates a topic. `/topics` opens the workspace-filtered topic picker; `/topic switch <id>` or `morph chat --topic <id>` opens any existing topic (including outside the current workspace); `/solo` opens [Solo](#solo) (`_solo`, created on first use). `/topic history` displays recent saved turns, `/topic history more` loads older pages, and each new local turn refreshes shared history (including turns added from the Web UI).
- **Locks & lifecycle**: the task store replays journal updates under a process-shared file lock before reads and writes. Local chat skips Console's restart recovery and holds a separate session ownership lock so starting `morph console` cannot cancel active terminal tasks; if chat exits unexpectedly, the next store access marks its unfinished tasks canceled. Separate topics execute concurrently, while an active topic in chat prevents other executors from starting a turn or deleting it (stop and approve local tasks in their owning terminal).
- **Flags & exit**: supports local flags such as `--model` and `--workspace` (`--standalone` is a hidden compatibility alias). Local `/exit` and `/quit` cancel the active local task and save its outcome without stopping a running Console; local topic switches and context-changing commands wait for active tasks or approvals to complete.

### Connecting to a Remote Runtime (`--runtime-url`)

To connect `morph chat` directly to a running Console runtime:

1. Enable the target Console's public runtime API by configuring `server.auth_token`.
2. Export `MISTERMORPH_RUNTIME_TOKEN` in your shell or secret manager matching `server.auth_token` (explicit `--runtime-url` connections never inherit auto-generated local credentials or local config tokens; never pass tokens in URLs or CLI flags).

```bash
morph chat
morph chat --topic <topic-id>
morph chat --runtime-url http://127.0.0.1:9080/runtime
morph chat --runtime-url https://morph.example.com/morph/runtime --topic <topic-id>
```

- **Connection rules**: pass the complete `/runtime` base URL (including any reverse-proxy prefix); non-loopback addresses require HTTPS. Connects directly to `/runtime` rather than browser `/api` endpoints, and connection failures never fall back to a local agent. Local provider/model/skills/execution flags and `--workspace` / `--no-workspace` cannot be combined with `--runtime-url` (use `/workspace` in-session to manage the server workspace).
- **Remote `/topics` picker**: lists topics in the **server-resolved current workspace** (never client `cwd`). Arrow keys move selection; `Enter` opens a topic or triggers New topic / Load more; `Esc` returns to the prior conversation and draft; typing filters loaded titles/IDs; `Ctrl+L` loads more; `Ctrl+R` refreshes the workspace view; `Ctrl+S` prints full endpoint/workspace/status; `Ctrl+N` starts a local draft (the server topic is created on first message, as no empty-topic API exists). Topics outside the picker's workspace remain accessible via `/topic switch <id>`.

### Remote Slash Commands

| Command | Explicit `--runtime-url` behavior |
| --- | --- |
| `/topic new` | Resumes the single new-topic draft, or starts one without creating server state |
| `/topic switch <id>` | Validates and loads an existing server topic; failure preserves the current view |
| `/topic history [more]` | Redisplays loaded history or loads the next older page |
| `/workspace` | Reads server workspace (for drafts, shows pending path or default intent) |
| `/workspace attach <path>` | Binds an existing topic on the server, or stages a path for the draft's first send |
| `/workspace detach` | Removes topic attachment and resolves server default (does **not** disable workspace) |
| `/status` | Displays full endpoint, topic, workspace, and server context metadata |
| `/stop` | Stops tasks in the selected topic only (same as `Esc` or `Ctrl+C` while running) |
| `/models`, `/skills`, `/think`, `/ctx` | Executes the Console runtime command in the current topic (`/ctx` requires an existing topic) |
| `/clear` | Clears model context and its checkpoint while retaining shared chat history (alias `/reset` still works) |
| `/init`, `/update` | Creates/reads or regenerates `AGENTS.md` in the server workspace |
| `/approve`, `/deny` | Resolves a pending approval through Console (`y`/`n` also works in the approval panel) |
| `/agents`, `/agent`, `/subagents` | Inspects retained child execution records (`Ctrl+G` opens the same view) |
| `/steer <child-id> <message>` | Sends a message to a running subagent of the topic's active task ([Messages to running subagents](#messages-to-running-subagents)) |
| `/topic title regenerate` | Requests a server-generated title and icon (not manual rename) |
| `/topic delete` | Confirms with `y`; server deletion stops active tasks and cleans up context |
| `/exit`, `/quit` | Disconnects without stopping server tasks |

- **Server semantics, approvals, and drafts**: all paths resolve on the **server**. Per-topic drafts stay in client memory until exit. Switching topics or losing connectivity never stops server tasks. Ambiguous submission outcomes are never auto-retried—inspect `/topics` and history before resending, especially on initial topic creation (an unresolved creation blocks the draft to prevent duplicate topics). Pending tasks display the shared approval panel; approving or denying in either terminal or Web resolves the same server task.

### Live Streaming, Polling, and History Projection

- **Authoritative polling + WebSocket previews**: HTTP polling (`3s` normal interval, backing off up to `30s` on error) is authoritative and detects other clients' tasks, title/workspace edits, and deletions (even after all tasks finish). WebSocket snapshots add multiline text/reasoning previews, plan steps, recent activity, and current activity for up to **4 active tasks** in the selected topic (additional tasks remain HTTP-tracked; stream errors retry with backoff without interrupting polling; switching views or exiting closes subscriptions cleanly). Final HTTP results replace previews without duplicate printing, and progress is clipped to terminal dimensions to keep the composer visible.
- **Execution traces**: tool parameters/outputs, plan steps, file diffs, retries, and child-agent events append to the transcript with sequence-number deduplication across reconnects (retention is bounded; see [terminal chat](chat.md#inspect-subagents)). Older tasks lacking execution traces restore saved plans and tool activities alongside replies; unstored details cannot be recovered.
- **Presentation & menus**: loaded history renders `❯` for user prompts and Markdown for replies (omitting task IDs and routine completion statuses; errors and approvals appear separately; `/topic history` outputs the canonical projection including steering instructions). `/` command and `$` skill menus use the common chat UI backed by Console skills; multiline input recall saves locally; `/status` and the startup banner show provider and model. Keep the Console server updated alongside the CLI for full command and trace support. Remote chat never reads local topic files or imports local terminal input history, while honoring server persistence settings.

---

## State Storage

Agent state lives in SQLite alongside the journal and memory files:

- **`<file_state_dir>/agent.db`**: runtime configuration (unless `--config` specifies a file), persona (`identity` and `soul`), heartbeat workflows, contacts (indexed across every channel identifier), contacts bus (`inbox` and `outbox`), TODO list, Console login sessions (`console_sessions`), Agent Link peers, per-conversation context usage, latest request snapshots, topic workspace attachments, and recently used workspaces (`workspace_uses`).
- **`<file_state_dir>/usage.db`**: per-call LLM usage records (bounded by `stats.llm_usage.retention_days`), `coder` tool runs, and cached coding-CLI subscription quotas (`coder_quota`: Codex, Claude Code, Antigravity CLI, Grok Build).

Each mutation commits in a single SQLite transaction without external lock files (the TODO scheduler retains `locks/cron.scheduler.lck`).

### Legacy File Import (`*.imported`)

On the first database open after configuration loads (honoring custom `contacts.dir_name`), legacy state files—default `config.yaml`, `persona/identity.yaml`, `persona/soul.md`, `HEARTBEAT.md`, `contacts/ACTIVE.md`, `INACTIVE.md`, `bus_inbox.json`, `bus_outbox.json`, `cron.yaml`, `console/sessions.json`, `agentlink/peers.json`, `topics/*/context*.json`, `topics/*/workspace.json`, and `stats/llm_usage/*.jsonl`—are imported once and renamed to `*.imported`. Any unparseable record is skipped and recorded in the `meta` table under `import_rejects:<store>`.

### State and Config CLI

**Settings → System** reports where active configuration is stored. To inspect, edit, or back up SQLite state from the CLI:

- `morph state export <dir>` / `morph state import <dir>` — exports or imports state as plain files. `morph state import` updates only stores whose corresponding files exist in `<dir>` (for example, providing `contacts/ACTIVE.md` without `INACTIVE.md` replaces active contacts while preserving inactive ones, and vice versa).
- `morph config export | import | edit` — exports, imports, or interactively edits configuration alone.
- `morph state snapshot <dir>` — creates a consistent backup snapshot.
