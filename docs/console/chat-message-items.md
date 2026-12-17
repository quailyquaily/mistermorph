# Chat Message Items

This document is the reference for every row and sub-block rendered in a Console conversation (`web/console-nsh/components/chat/ChatHistoryList.tsx` and `web/console-nsh/components/chat/ChatHistoryItem.tsx`), including how persisted tasks and live WebSocket frames are normalized into `HistoryItem` records (`web/console-nsh/lib/core/chat-task-history.js`).

---

## 1. Pipeline & List Structure

Each persisted or running Console task produces up to two normalized `HistoryItem` rows in `taskHistoryItems`:

1. `<task_id>:user` (`role: "user"`) — when `task.task` is non-empty.
2. `<task_id>:agent` (`role: "agent"`) — omitted only for legacy steered tasks that ended without a dedicated steer reply (`steerTaskHasReply`).

Before reaching `ChatHistoryList`:

- **Steered-turn ordering** (`web/console-nsh/lib/core/chat-history-steering.js`, `placeSteeredAgentsAfterUsers`): places each steered user message and its reply in chronological turn order relative to the parent task.
- **Live stream preservation** (`keepLiveTaskState`, `keepHistoryItemIDs`): preserves streamed text, `insights`, `questions`, `elevations`, `plan`, `activity`, and `reasoning` across paginated `/tasks` reloads, and keeps optimistic client row IDs stable once the server task ID arrives so virtualized cells update in place without re-mounting.
- **Quiet TODO run folding** (`web/console-nsh/lib/core/chat-quiet-runs.js`, `foldQuietRuns`): collapses consecutive scheduled TODO runs whose `result.outcome` is `"nothing"` into a single synthetic `role: "quiet_runs"` row.

### List-Level Chrome (`ChatHistoryList.tsx`)

Outside `ChatHistoryItem` rows, `ChatHistoryList` renders two list-level states:

| Element | Component / `testID` | When Shown |
| --- | --- | --- |
| Topic loading placeholder | `Skeleton` (`chat-history-skeleton`) | Delayed 160 ms fade-in while switching topics (`loading === true`) so fast loads do not flash. |
| Older history boundary | `OlderBoundary` (`chat-history-older`, button `chat-history-load-older`) | Above the oldest loaded message while `hasOlder` is true; keeps constant row height (`44pt` on mobile, `38pt` on wide screens) while loading. |

---

## 2. Top-Level Row Types (`ChatHistoryItem.tsx`)

Every conversation row is rendered by `ChatHistoryItem` inside a recycling virtualized `List` cell (`max-w-[832px]`). Rows dispatch into five top-level layouts:

| Row Type | Discriminator | Alignment | Root / Inner `testID` | Component | Purpose |
| --- | --- | --- | --- | --- | --- |
| **User message** | `role === "user"` | Right-indented (`clamp(48pt, 10vw, 144pt)` left room) | `chat-item-user` → `chat-user-bubble` | `Bubble` (`ChatHistoryItem.tsx`) | User prompt text, plugin canvas action payload, attached file pills, agent emoji reaction, and time / Edit / Copy actions. |
| **Agent reply** | `role === "agent"` (`presentation !== "context-compact"`) | Left-aligned (`clamp(10pt, 2vw, 36pt)` right room, `max-w-[736px]`) | `chat-item-agent` | `agentBody()` (`ChatHistoryItem.tsx`) | Assistant turn: author line, worker chips, step notes, received files, interactive cards, rich reply / Solo thread / approval card, and status footer. |
| **System message** | `role === "system"` (or fallback non-user/agent) | Centered (`max-w-[612px]`) | `chat-item-system` | `Bubble system` (`ChatHistoryItem.tsx`) | Centered dashed-border system note bubble. |
| **Context compaction notice** | `presentation === "context-compact"` | Inline status row | `chat-context-notice` | `ChatNoticeLine.tsx` | Single-line status indicator for `/compact` context checkpoint tasks (`running` / `on` / `error`). |
| **Folded quiet TODO runs** | `role === "quiet_runs"` | Centered expandable row | `ChatQuietRuns` | `ChatQuietRuns.tsx` | Folds consecutive scheduled TODO runs with `outcome === "nothing"` (`"N runs, nothing to do"`), expanding on demand to one summary line per run and full `ChatHistoryItem` rows below. |

### Cross-Row Modifiers

- **Retry banners** (`ChatSystemMessage.tsx`): if `item.activity` contains entries with `kind === "retry"`, each retry summary and timestamp renders above the row body regardless of row layout.
- **Edit-replacement dimming**: while the user edits an earlier sent message, every row that will be dropped on submit (`ctx.replacedByEdit(item)`) dims to `opacity: 0.45` with testID suffix `.replaced` (`chat-item-user.replaced`, `chat-item-agent.replaced`).
- **Arrival motion**: newly arriving rows (`arriving(id)`) play a one-shot entrance once per item ID (`14pt` rise for `user`, `4pt` settle for `agent`).

---

## 3. User Message Row (`role === "user"`)

A `user` row wraps its content in `Bubble` (white paper card with hairline border and a `2pt` top-right tail corner; blue ring `chat-user-bubble.editing` while being edited in the composer):

1. **Body block** (omitted when `text === ""` and `files.length > 0`, so file-only messages show no blank slab above the file pills):
   - **Standard text** (`chat-message-text`): plain selectable user text.
   - **Plugin Canvas Action** (`chat-canvas-action`): when `parseCanvasActionMessage(item.text)` matches a task launched by a plugin canvas (`lib/pluginCanvas.ts`), renders a structured header (`PhAppWindow` icon + `<plugin> · <action>`) followed by aligned `name` / `value` parameter rows (`chat-canvas-action-arg`).
2. **Attached file pills** (`chat-user-files` → `chat-user-file`): normalized `file_references` (`workspace_dir` or `file_cache_dir`), each rendered with a file-type icon (`filePill.ts`) and monospace filename; pressing opens the shared file preview dialog across all files on that message.
3. **Agent emoji reaction** (`chat-message-reaction`): when `item.reaction` (`task.user_reaction` from `message_react`) is present, hangs an out-of-flow emoji badge on the bubble's bottom-left corner without shifting neighboring row heights (see [Message reactions](../console.md#message-reactions)).
4. **Action row** (`chat-message-actions`): right-aligned below the bubble:
   - **Timestamp** (`ChatStatusMark`): sent time (`HH:MM` today, `Mon D HH:MM` on earlier days).
   - **Edit** (`chat-edit` / `chat-edit.editing`): shown on hover (always on touch screens) in idle user-owned topics for non-command text messages (and `/think`); loads the message into the composer for `POST /tasks/{task_id}/replace`.
   - **Copy** (`chat-copy`, animated stroke check `chat-copy-check`): copies `item.text`.

---

## 4. Agent Reply Row (`role === "agent"`)

An `agent` row (`agentBody()`) is an unboxed vertical stack (`max-w-[736px]`, `7pt` gap). Unlike collapsible chat UIs, execution internals (tool calls, plans, reasoning, live OS processes, and worker transcripts) **never unfold inline inside the conversation**—the row exposes compact triggers that open the dark terminal Workbench (`pages/chat/ActivityDetailPanel.tsx`) docked below the page.

From top to bottom, an `agent` row renders the following slots whenever their data is present:

```text
┌─ [0] Retry notices (ChatSystemMessage, if activity has kind="retry")
├─ [1] ReplyAuthorLine (Solo sub-topic avatar logo + name)
├─ [2] ChatWorkerRoster (subagent & coder chips → opens Worker in Workbench)
├─ [3] Step messages (insights[], then completed plan.steps[].note)
├─ [4] ReceivedFile[] (attachments sent via send_file)
├─ [5] ChatQuestionCard[] (ask_user prompts) + WaitingForAnswer indicator
├─ [6] ChatElevationCard[] (elevated command / password prompts)
├─ [7] ChatAgentLinkExchange (foldable Agent Link peer messages & files)
├─ [8] ChatSoloThread (Solo delegated work-thread card or summary)
├─ [9] Main reply body: BlinkCursor (awaiting) OR ChatRichContent (Markdown / ```artifact / ```canvas)
├─ [10] ChatSoloSources (Solo workspace / memory / journal / thread chips, once terminal)
├─ [11] Approval card (chat-approval: tool params, Skill preview, or Plugin preview)
└─ [12] Reply footer (chat-reply-footer: duration/time, DETAILS → Workbench, Copy)
```

### Slot Details

#### [1] Reply Author Header (`ReplyAuthorLine`, `testID="chat-reply-author"`)
- **Shown when**: `ctx.replyAuthor()` returns a non-null `{ name, profileImageStyle }` (Solo mode sub-topics where an avatar identity works the thread; omitted for the main agent and outside Solo mode).
- **Renders**: `16pt` `WorkerProfileImage` colourway mark + muted `12pt` display name.

#### [2] Worker Roster (`ChatWorkerRoster.tsx`)
- **Data**: `item.activity.workers` (normalized by `lib/core/chat-workers.js` and `worker-identity.js`).
- **Renders**: horizontal wrap of compact chips for every spawned subagent (`spawn`) and direct coding CLI (`coder`: Claude Code, Codex, Cursor, Gemini CLI, Grok Build, Antigravity, etc.), showing each worker's avatar/logo, assigned display name, role/kind, and live status (`running`, `done`, `failed`, `canceled`).
- **Interaction**: pressing a chip opens `kind: "worker"` in `ActivityDetailPanel` (Workbench), showing the worker's terminal output and—for running `spawn` subagents—`WorkerMessageComposer` at the foot to steer that subagent directly (`POST /tasks` with `steer_target_child_id`; see [Messages to running subagents](../console.md#messages-to-running-subagents)).

#### [3] Step Messages (`insightMessages` + `planStepMessages`)
- **Data**: `item.insights` (`insight:<index>`) followed by completed `item.plan.steps` that carry a `note` (`step:<index>`).
- **Renders**: each entry as its own `ChatRichContent` block above the final reply, streaming into the conversation as intermediate findings and completed step notes arrive.

#### [4] Sent Attachments (`ReceivedFile.tsx`)
- **Data**: `item.attachments` created by the `send_file` tool (see [Received files in Console Web](received-files.md)).
- **Renders**: inline raster image preview cards (PNG, JPEG, GIF, WebP verified by server content sniffing) or file download cards with filename, size, and authenticated download/preview actions. Never executes HTML/SVG in an iframe.

#### [5] Interactive Questions (`ChatQuestionCard.tsx`) & `WaitingForAnswer`
- **Data**: `item.questions` (`ask_user` tool requests) and `taskWaitingForAnswer(item)` (`item.awaitingAnswer`).
- **Renders**:
  - One `ChatQuestionCard` per question (single-choice, multi-select, or free-text option input; live submit while `status === "open"`, settled read-only choice once answered or closed).
  - `WaitingForAnswer` (`testID="chat-waiting-answer"`): orange pending `StatusMark` + uppercase mono `11pt` label while the run is paused waiting for the user's answer. While an open question awaits an answer and `item.awaiting` is true, the main reply polling hint / cursor is suppressed so the question stands as the active prompt.

#### [6] Elevation / Password Requests (`ChatElevationCard.tsx`)
- **Data**: `item.elevations` (elevated command approval / secret input requests).
- **Renders**: prompt card describing the command/reason, credential/approval controls while `status === "open"` and the task is live, and the settled decision state afterwards.

#### [7] Agent Link Exchanges (`ChatAgentLinkExchange.tsx`)
- **Data**: `agentLinkMessages` extracted from `item.activity` (`agent_send` / peer exchanges and transferred files).
- **Renders**: foldable card summarizing messages and files exchanged with remote Agent Link peers during the turn, preserving per-item fold state in `ctx.folds`.

#### [8] Solo Work-Thread Card (`ChatSoloThread.tsx`)
- **Data**: `item.soloThread` (`soloThreadOf(task)` in `lib/core/solo.js`), present in Solo mode when Solo delegates work to a dedicated thread.
- **Renders**: interactive thread card (with topic avatar, participant roster, live status, and—when `kind === "summary"`—a rendered `ChatRichContent` summary inside the pressable card using `inPressable` so links, buttons, and artifact cards keep their own presses while tapping text opens the delegated topic).
- **Exclusivity**: when `soloThread` is present, `bubbleVisible()` is false, so the card stands in place of plain reply text (and suppresses the raw `Copy` button).

#### [9] Main Reply Body (`BlinkCursor` or `ChatRichContent.tsx`)
Shown when `!approvalVisible() && !soloThread() && item.text !== ""`:

- **Awaiting first output** (`awaitingReply()`): renders `BlinkCursor` (`testID="chat-awaiting"`) with the localized polling hint label instead of placeholder text. When the first streamed tokens replace the awaiting state, `replyReveal` eases the text in (`opacity 0→1`, `translateY 3→0`).
- **Rich reply** (`ChatRichContent.tsx`): splits `item.text` via `splitArtifactSegments` into ordered segments:
  1. **`markdown` (`ChatMarkdown.tsx`)**: streaming-safe GFM Markdown, syntax-highlighted fenced code blocks with copy actions, tables, math, and external/file links.
  2. **```` ```artifact ```` (`ArtifactPreviewCard.tsx`)**: fenced `artifact` blocks declaring `path=` and `dir_name=` render as interactive artifact cards (expandable inline preview, fullscreen cover on mobile, download, and automatic preview expansion on the newest reply via `autoPreviewItemID`).
  3. **```` ```canvas ```` (`chat-canvas-open`)**: fenced `canvas` blocks declaring `plugin=<name>` render an outlined button (`PhAppWindow`) that opens that plugin's sandboxed canvas in the right panel / mobile sheet (`ctx.onOpenCanvas`); if the context cannot open canvases (e.g. a peer transcript), falls back to a plain fenced block.

#### [10] Solo Source Chips (`ChatSoloSources.tsx`)
- **Shown when**: `item.sources.length > 0` and the task has reached a terminal status (`done`, `failed`, `canceled`).
- **Renders**: compact trailing chips for workspaces, memories, journal slices, or threads consulted by a Solo turn; pressing a thread chip navigates to that topic, while pressing workspace/memory/journal chips opens `ChatSoloSourceDialog`.

#### [11] Tool & Install Approval Card (`testID="chat-approval"`)
- **Shown when**: `item.approval.approvalRequestID` is non-empty (Guard `require_approval` pause). Suppresses the normal `bubbleVisible()` reply body while active.
- **Variants**:
  - **Standard tool approval**: shield header (`border-warn` while `pending`, `border-line-faint` once `denied` or `expired`), tool name badge, bullet reasons (`approvalReasons`), and formatted monospace parameter entries (`approvalParameterEntries`, multiline/command values in `bg-paper` blocks).
  - **Skill install approval** (`skillInstallApproval` → `ChatSkillInstallPreview.tsx`): structured preview of the skill's metadata, files, and foldable content in place of raw tool parameters (`canApprove` gates the Approve button).
  - **Plugin install / update approval** (`pluginInstallApproval` → `ChatPluginInstallPreview.tsx`): structured preview of the plugin manifest, permissions, hooks, skills, and canvas before installation or upgrade.
- **Controls**: inline error alert (`item.approvalError`) and **Deny** / **Approve** buttons while `status === "pending"`.

#### [12] Reply Footer (`testID="chat-reply-footer"`)
Rendered at the bottom of an `agent` row when any status metric, Workbench detail section, or `Copy` action is available:

- **Duration / Timestamp (`ChatStatusMark.tsx`)**: shows elapsed thought duration (`"45s"`, `"2m23s"`, accessible `"Thought for …"`) when toggled or finished with duration visible, otherwise completion/start time. Pressing an interactive `ChatStatusMark` opens `RawJsonDialog` (`chat-raw-json`) with the task's raw JSON payload.
- **Workbench detail entry (`ChatStatusCard.tsx` → `ActivityDetailPanel.tsx`)**:
  - Exposes a single compact `DETAILS` trigger (`testID="chat-status-details"`) whenever the reply has at least one of:
    1. **Progress** (`activity`: non-retry tool calls and subtasks)
    2. **Reasoning** (`reasoning`: plain monospace model reasoning stream)
    3. **Processes** (`processes`: live background OS child processes tracked by `GET /tasks/{id}/processes` via `taskProcesses.ts`, shown only while at least one process is running)
    4. **Plan** (`plan`: structured checklist steps with `done/total` count)
  - Pressing `DETAILS` opens the docked dark-terminal Workbench (`ActivityDetailPanel`) on the first available tab in `Progress → Reasoning → Processes → Plan` order (or closes it when already open on that reply), with dynamic dark header tabs in the Workbench for switching among whichever sections exist.
- **Copy (`CopyButton`, `testID="chat-copy"`)**: shown on hover (always on touch devices) when plain reply text is visible and settled (`!contextCompact && !approvalVisible && !soloThread && !awaitingReply`).

---

## 5. Design & State Invariants

1. **No per-cell local state in `ChatHistoryItem`**: `ChatHistoryList` recycles row views across items as the user scrolls. Every property inside `ChatHistoryItem` must read `props.item` reactively, and transient UI state (expanded folds, artifact preview open state, pending question/elevation drafts, copied checkmarks) must live in `ChatRowContext` keyed by item ID (`rowState.ts`).
2. **Conversation stays scannable**: multi-line logs, shell outputs, reasoning traces, process trees, plans, and worker transcripts always open in `ActivityDetailPanel` (Workbench) rather than expanding inline and destabilizing scroll anchoring (see [Chat scroll position while a task runs](chat-scroll-anchoring.md)).
3. **Sandboxed untrusted content**: received files (`ReceivedFile`), artifact previews (`ArtifactPreviewCard`), and plugin canvases (`PluginCanvasView`) each run under dedicated origin/CSP boundaries and never inject unsandboxed HTML into `ChatHistoryItem`.
