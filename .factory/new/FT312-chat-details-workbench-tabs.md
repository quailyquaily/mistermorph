# Consolidate chat reply details entry into one DETAILS trigger with dark Workbench header tabs

## lyric · 2026-12-17 12:35
Consolidate the four separate reply-footer columns (`PLAN`, `PROGRESS`, `PROCESSES`, `REASONING`) under agent replies in the Console (`web/console-nsh`) into a single `DETAILS` entry point, and move switching between `Progress`, `Reasoning`, `Processes`, and `Plan` into dynamic tabs in the Workbench (`ActivityDetailPanel`) header adapted for the dark terminal surface.

### 1. Single `DETAILS` entry under chat replies (`ChatStatusCard.tsx`, `ChatHistoryItem.tsx`, `activityDetail.ts`, `lib/i18n/index.js`)

- Add `chat_details_title` across all seven locales in `web/console-nsh/lib/i18n/index.js` (`"Details"`, `"详情"`, `"詳細"`, `"詳情"`, `"Detalles"`, `"상세"`, `"Détails"`).
- Replace the separate `chat-status-plan`, `chat-status-activity`, `chat-status-processes`, and `chat-status-reasoning` columns in `web/console-nsh/components/chat/ChatStatusCard.tsx` with a single `Column` labeled `t("chat_details_title")` (rendered uppercase mono `11pt` on `16pt` line as `DETAILS`, with no trailing step count on the reply footer), `testID="chat-status-details"` (keeping `summaryPrefix` before it in `testID="chat-status-card"`).
- Show `ChatStatusCard` / `DETAILS` whenever at least one of the four reply detail sections exists, sharing one canonical helper for available reply detail kinds in fixed priority order:
  1. `activity` (`Progress`) — present when the reply has non-retry activity entries (matching `taskActivity()` / `entries().length > 0`)
  2. `reasoning` (`Reasoning`) — present when reasoning is non-empty and allowed by `showReasoning` (`reasoningVisible()`)
  3. `processes` (`Processes`) — present while `watchTaskProcesses` reports `live === true` (`processesLive()`)
  4. `plan` (`Plan`) — present when `plan.steps` is non-empty
- Pressing `DETAILS`:
  - If the Workbench is currently open on **any** of the four reply detail kinds (`activity`, `reasoning`, `processes`, `plan`) for this reply, close the Workbench.
  - Otherwise (closed, open on another reply, or open on a `worker` of this reply), open the Workbench on the **first available** kind in the priority order `activity → reasoning → processes → plan`.
- `DETAILS` reflects `selected={true}` whenever the Workbench is open on any of the four reply detail kinds for this reply, and receives keyboard focus back (`focusReturn`) when the Workbench closes from any of those four kinds (unless the composer has focus).
- Per-worker chips in `ChatWorkerRoster.tsx` (`kind: "worker"`) remain independent entry points in the reply body.

### 2. Dark-surface support in `Tabs` (`components/ui.tsx`, `pages/ui-components/demos/controls.tsx`)

- The Workbench (`ActivityDetailPanel` with `dark={true}`) always renders on the dark terminal surface (`TERMINAL_BG` = `bg-[#1b1f3b]`, regardless of light or dark app theme), where default `Tabs` light-surface tokens (`text-ink`, `text-muted-foreground`, `focus-visible:bg-hover`, `token("line-soft")`) lack contrast.
- Extend `Tabs` in `web/console-nsh/components/ui.tsx` with `dark?: boolean` (and widen `TabItem.count?: number | string` so `Plan` can display `"2/4"` in the existing mono count slot):
  - Keep normal UI sans font for tab labels (never monospace for tab titles), with mono `xs` only for `item.count`.
  - When `dark` is true:
    - Selected label: light terminal foreground (`text-[#e8eef5]`); unselected label: quiet muted terminal ink (`text-[#d5e0ec8c] group-hover:text-[#e8eef5]`);
    - Count (`item.count`): `text-[#d5e0ecb2]`;
    - Optional tab icon: light terminal tint/ink rather than dark `ink`;
    - Keyboard focus fill: `focus-visible:bg-white/10` instead of `focus-visible:bg-hover`;
    - `SagRule` hairline color: subtle light rule suitable for `#1b1f3b` (e.g. `"rgba(232, 238, 245, 0.16)"`) instead of `token("line-soft")`.
  - Preserve horizontal overflow scrolling, edge-fade mask, mouse drag, and `probeTabStrips` instrumentation unchanged.
- Add a dark-surface `<Tabs dark ... />` example inside a `bg-[#1b1f3b]` container in `TabsDemo` (`web/console-nsh/pages/ui-components/demos/controls.tsx`).

### 3. Dynamic single-row header tabs & lifecycle in `ActivityDetailPanel.tsx` and `chatController.ts`

- Keep the `ActivityDetailPanel` header a single `46pt` bar (`CORNER * 2 + cornerClose(props.phone)`, preserving `paddingRight` for the top-right `CloseButton` when `props.dark` is true) — do not stack a second tab row under a title row:
  - For `kind !== "worker"`:
    - Left: shared `<StatusMark state={markState()} />` for the reply.
    - Middle (`min-w-0 flex-1`): compute available tabs live (subscribing to `watchTaskProcesses` for the reply's `(endpointRef, taskID)` inside `ActivityDetailPanel` as well so `Processes` tab presence stays live even if the message row is scrolled off-screen), ordered **`Progress` → `Reasoning` → `Processes` → `Plan`** (with `count: planProgress(item()?.plan)` on `Plan`), omitting any tab that has no data:
      - When **2 or more** tabs are available: render `<Tabs dark={props.dark} narrow={props.phone} items={tabs()} value={kind()} onChange={(next) => ...} testID="chat-detail-tabs" />`, giving each tab `testID="chat-detail-tab-${id}"` (`chat-detail-tab-activity`, `chat-detail-tab-reasoning`, `chat-detail-tab-processes`, `chat-detail-tab-plan`).
      - When **only 1** tab is available (e.g. a normal turn with only `Progress`): omit the tab underline chrome and render the clean single title (`testID="chat-detail-title"`, plus `testID="chat-detail-figure"` when that sole item is `plan`); if a second section appears during streaming, upgrade smoothly in-place within the same `46pt` header height.
    - Omit `showContext` (`chat-detail-context`) for all four reply tabs (`activity`, `reasoning`, `processes`, `plan`) so switching tabs never shifts the terminal body vertically; keep `showContext` only for non-coder `worker` panels.
  - For `kind === "worker"`: keep the existing `[WorkerProfileImage] [Worker name]` header, context line, and `WorkerMessageComposer` footer unchanged.
- **Smooth tab switching without remounting the Workbench header**:
  - Update `detailSheetKey` (`chatController.ts`) so switching between `activity`, `reasoning`, `processes`, and `plan` on the **same reply** keeps the same Workbench content key (while changing replies or opening a `worker` still changes the key), so the header and `SagRule` glide smoothly instead of replaying `Workbench`'s `Entrance` on the whole panel. Keep `PinnedScroll`'s `resetKey={activityDetailKey(props.detail)}` per tab so each tab keeps its own scroll pinning behavior (`Progress` and streaming `Reasoning`/`Plan` start pinned; finished `Plan` starts at step 1).
- **`Processes` tab lifecycle (`closeEndedProcesses` / fallback)**:
  - When live processes for the open reply end while the user is viewing the `processes` tab (`onProcessesEnded` / `processes().live` turning false):
    - If the reply still has at least one other available tab (`activity`, `reasoning`, or `plan`), switch `activityDetail` automatically to the first available remaining tab in `activity → reasoning → plan` order (keeping the Workbench open; if `byStop` is true and the composer is not focused, move focus cleanly rather than stranding it on the unmounted Stop button).
    - Close the Workbench only when `processes` was the sole available tab for that reply.

### 4. Tests & verification

- Update existing Console tests for the consolidated `chat-status-details` trigger and Workbench tabs (`tests/chat-detail-panel.test.tsx`, `tests/chat-cards.test.tsx`, `tests/chat-status-line.test.tsx`, `tests/chat-processes.test.tsx`, `tests/terminal-text.test.tsx`, `tests/workbench-safe-area.test.tsx`, and any other references), and add coverage for:
  - `DETAILS` opening the first available tab in `Progress → Reasoning → Processes → Plan` order and toggling closed when pressed again while any of those tabs is active;
  - Dynamic tab visibility and ordering (missing sections omitted, single available section rendered quietly without tab chrome, 2+ sections rendered as dark `Tabs` with `Plan` showing its `done/total` count, switching tabs updating the terminal body without re-mounting the Workbench sheet);
  - Live `Processes` ending while viewing `Processes`: falling back to the first remaining tab when `Progress` / `Reasoning` / `Plan` exists, and closing the panel when no other tab exists.
- Follow `web/console-nsh/PORTING.md`, run `nsh check`, and pass `web/console-nsh/scripts/test.sh` as well as Go tests (`go test ./...`).
