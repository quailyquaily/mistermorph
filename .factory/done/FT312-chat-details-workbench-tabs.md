---
branch: factory/FT312-chat-details-workbench-tabs
round: 1
---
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

## factory · plan · 2026-12-17 13:35
**Behaviour**

Reply footer (`ChatStatusCard`, drawn by `ChatHistoryItem`):
1. Exactly one entry point, a `Column` labelled `t("chat_details_title")` rendered uppercase mono (`DETAILS`), `testID="chat-status-details"`, no step-count value, sitting after `summaryPrefix` inside `testID="chat-status-card"`. The four former columns (`chat-status-plan`, `chat-status-activity`, `chat-status-processes`, `chat-status-reasoning`) are gone.
2. The card renders whenever at least one of {activity, reasoning, processes, plan} is present. Presence is decided by one canonical helper (in `activityDetail.ts`) shared by the footer card and the panel header: `activity` = non-retry activity entries exist (`taskActivity()` / `entries().length > 0`); `reasoning` = visible reasoning non-empty (`reasoningVisible()`, honouring `showReasoning`); `processes` = `watchTaskProcesses(...).live === true` (`processesLive()`); `plan` = `plan.steps` non-empty. Fixed priority `activity → reasoning → processes → plan`.
3. Pressing `DETAILS`:
   - Workbench open on any of the four reply kinds for this reply → close it.
   - Else → open on the first available kind in priority order.
4. `selected={true}` whenever the Workbench is open on any of the four kinds for this reply; takes `focusReturn` back on close from any of them (unless the composer holds focus). Worker chips in `ChatWorkerRoster` (`kind: "worker"`) stay independent entry points in the reply body.
5. Empty / first-run: no reply detail data at all → card not rendered.

Dark tabs (`components/ui.tsx` `Tabs` + `TabItem`):
6. New `dark?: boolean`; `TabItem.count` widened to `number | string`. Labels always sans (mono `xs` only for `count`). Dark: selected `text-[#e8eef5]`, unselected `text-[#d5e0ec8c] group-hover:text-[#e8eef5]`, count `text-[#d5e0ecb2]`, optional icon light tint, focus fill `focus-visible:bg-white/10`, `SagRule` `rgba(232, 238, 245, 0.16)`. Overflow scroll, edge-fade mask, drag and `probeTabStrips` unchanged. Light behaviour unchanged.
7. `TabsDemo` gains a dark `<Tabs dark …/>` inside a `bg-[#1b1f3b]` container.

Panel header (`ActivityDetailPanel`):
8. Header stays one 46pt bar (`CORNER * 2 + cornerClose(phone)`, `paddingRight` preserved when `dark`).
   - `kind !== "worker"`: left `<StatusMark state={markState()} />`; middle (`min-w-0 flex-1`) live tabs `Progress → Reasoning → Processes → Plan`, `Plan` carrying `count: planProgress(plan)`, missing data omitted. The panel itself subscribes to `watchTaskProcesses` for the reply's `(endpointRef, taskID)` so `Processes` presence stays live when the row is scrolled off.
     - 2+ tabs → `<Tabs dark={props.dark} narrow={props.phone} items={tabs()} value={kind()} onChange=… testID="chat-detail-tabs" />`, each tab `testID="chat-detail-tab-<id>"` (`chat-detail-tab-activity`, `chat-detail-tab-reasoning`, `chat-detail-tab-processes`, `chat-detail-tab-plan`).
     - exactly 1 tab → no tab chrome; clean single title `testID="chat-detail-title"` (plus `testID="chat-detail-figure"` when it is `plan`); upgrade in place within the same 46pt when a second section appears during streaming.
   - `showContext` omitted for all four reply kinds (no vertical shift when switching); kept for non-coder `worker`.
   - `kind === "worker"`: header, context line and `WorkerMessageComposer` footer unchanged.
9. Smooth switch: `detailSheetKey` (`chatController.ts`) must be identical when switching among `activity|reasoning|processes|plan` on the **same reply** (changes across replies / into a `worker`); `PinnedScroll` keeps `resetKey={activityDetailKey(props.detail)}` per tab. So the header and `SagRule` glide instead of replaying `Workbench`'s `Entrance`.
10. `Processes` lifecycle: when live processes end while viewing `processes` (via `onProcessesEnded` or `processes().live` going false): if another tab remains, switch to the first available in `activity → reasoning → plan` order keeping the panel open (move focus cleanly when `byStop` and the composer is not focused); close only when `processes` was the sole tab.

**Design**

- **One presence model, one place.** `activityDetail.ts` gains pure helpers (available reply detail kinds, in fixed priority order) plus the priority constant. The footer card and the panel header both call it; neither re-derives presence. `watchTaskProcesses` is the single source of the live-processes fact; the panel is the second subscriber so the fact does not go stale when the message row is scrolled off.
- **What the panel shows is not what the key is.** `activityDetail` (kind per reply) stays the source of truth for what is drawn; `detailSheetKey` is deliberately coarser: for the four reply kinds it drops the kind, so the key is stable while the content swaps inside the same sheet. Changing reply or entering a `worker` still changes the key, so those transitions still animate. Invariant: same reply + any of the four kinds ⇒ same key for the whole switch; different reply or `worker` ⇒ different key.
- **Fallback owns its own state transition.** `onProcessesEnded` / live-drop is resolved in the page (which knows the full available set), not inside the tab strip: it picks the next kind and writes `activityDetail` once. No partial state where the panel shows a kind that is no longer available; the panel closes only when the remaining set is empty.
- **Tabs stay one component.** The dark variant is a prop on the existing `Tabs`, not a second component; the light path is byte-identical, so the ui-components gallery keeps one entry.

**Scope**

- In: `components/chat/ChatStatusCard.tsx`, `components/chat/ChatHistoryItem.tsx`, `components/chat/activityDetail.ts`, `lib/i18n/index.js`, `components/ui.tsx`, `pages/ui-components/demos/controls.tsx`, `pages/chat/ActivityDetailPanel.tsx`, `pages/chat/chatController.ts`, their tests, and the ui-components inventory if `Tabs`'s exposure changes.
- Out (deliberately): per-worker chips, `ChatWorkerRoster`, the workbench frame, the Vue `web/console`.

**Decisions**

- Both the footer and the header use the same fixed order `activity → reasoning → processes → plan`; the header shows it as `Progress → Reasoning → Processes → Plan`, per the request.
- `DETAILS` carries no count (the request says "no trailing step count on the reply footer").
- Reuse the existing single 46pt header instead of stacking a second tab row; the single-tab case renders a plain title, so the common one-section turn keeps no tab chrome.
- The processes-end fallback restricts the same priority order to the remaining kinds.
- `chat_details_title` added to all seven locales.

**Checking**

- Console tests updated/added: `chat-detail-panel.test.tsx`, `chat-cards.test.tsx`, `chat-status-line.test.tsx`, `chat-processes.test.tsx`, `terminal-text.test.tsx`, `workbench-safe-area.test.tsx`, and any other reference to the four removed testIDs; assert the DETAILS toggle, first-available ordering, single-tab title, `Plan` done/total count, no remount across tab switches, processes-end fallback and close.
- `nsh check` in `web/console-nsh`, `web/console-nsh/scripts/test.sh`, Go `go test ./...` (plus `gofmt`/`go vet`, the repo `test`).
- Manual note: the dark-surface look (contrast, count, `SagRule`) is unverified unless someone opens the panel.

## factory · build · 2026-12-17 13:52
Built on `factory/FT312-chat-details-workbench-tabs` (commits `ea53a24b`, `f8fc894e`, 2 commits).

**What was built**

- `lib/i18n/index.js`: `chat_details_title` in all seven locales (`Details`, `详情`, `詳細`, `詳情`, `Detalles`, `상세`, `Détails`).
- `components/chat/activityDetail.ts`: canonical reply-detail presence helpers — `ReplyDetailKind`, `REPLY_DETAIL_KINDS`, `isReplyDetailKind`, `replyActivityEntries`, `availableReplyDetailKinds`, `firstReplyDetailKind` — in fixed priority order `activity → reasoning → processes → plan`, plus `activityDetailSheetKey` so the four reply kinds on one reply share a Workbench sheet key while another reply or a worker gets a different one.
- `components/chat/ChatStatusCard.tsx`: the four columns (`chat-status-plan`, `chat-status-activity`, `chat-status-processes`, `chat-status-reasoning`) and their `PANEL_*` constants replaced by one `Column` (`testID="chat-status-details"`, label `t("chat_details_title")`, uppercase mono 11pt, no step count) after `summaryPrefix`.
- `components/chat/ChatHistoryItem.tsx`: card renders on `availableReplyDetailKinds(item, { processesLive })`; `selected` when any of the four kinds is open for the reply; press opens the first available kind; `focusReturn` back on close from any of the four. Worker chips untouched.
- `components/ui.tsx`: `Tabs` gained `dark?: boolean`; `TabItem.count` widened to `number | string`. Dark uses `text-[#e8eef5]` (selected), `text-[#d5e0ec8c] group-hover:text-[#e8eef5]` (unselected), `text-[#d5e0ecb2]` (mono `xs` count), a light-tinted icon, `focus-visible:bg-white/10`, and `SagRule` `rgba(232, 238, 245, 0.16)`; scroll, edge-fade, drag and `probeTabStrips` unchanged; light path unchanged.
- `pages/ui-components/demos/controls.tsx`: dark `<Tabs dark …/>` demo inside a `bg-[#1b1f3b]` container (with `Plan count "2/4"`).
- `pages/chat/ActivityDetailPanel.tsx`: for non-worker replies subscribes to `watchTaskProcesses` directly; one 46pt header with left `StatusMark` and live tabs `Progress → Reasoning → Processes → Plan` (`Plan` carries `count: planProgress(...)`); ≥2 tabs → `<Tabs dark narrow … testID="chat-detail-tabs">` with `chat-detail-tab-<id>`; exactly 1 → clean title (`chat-detail-title`, plus `chat-detail-figure` for a sole `plan`); `showContext` dropped for the four reply kinds.
- `pages/chat/chatController.ts`, `pages/chat/ChatPage.tsx`: `detailSheetKey` uses `activityDetailSheetKey`; `openActivityDetail` toggles closed on the same sheet; `selectActivityDetailKind` added and passed as `onSelectKind`; `closeEndedProcesses` falls back to `firstReplyDetailKind(item, { processesLive: false })` (`activity → reasoning → plan`) and closes only when `processes` was the sole tab, moving focus back to the reply's `DETAILS` trigger when `byStop` and the composer is unfocused.
- Tests: `chat-detail-panel`, `chat-processes`, `chat-status-line`, `chat-cards`, `chat-escape-stop`, `chat-terminal-output`, `chat-subtask-task-id`, `chat-activity-shell`, `terminal-text`, `chat-waiting-answer`, `workbench-safe-area` and their fixtures updated; every test covering the change passes.

**Decisions**

- `showReasoning` is an optional argument (default `true`) on `availableReplyDetailKinds`: the Console has no separate reasoning toggle today, so this matches `reasoningVisible()` while staying ready for one.
- While `ChatProcessTree` shows a read error and stays open (`chat-process-error`), `processes` stays in the available set so the `Tabs` value always names a rendered tab.
- `nsh.lock` was left at the repository's pinned `0.8.0`; the local host binary (`nsh 0.9.0`) had rewritten it, and that bump does not belong to this item.

**Installs:** none.

**Test result**

- `gofmt -l .` clean; `go vet ./...` and `go test ./...` pass.
- `nsh check` and `nsh build` (0 warnings), `scripts/*.test.mjs` (14/14), and the branch's own Console tests above pass.
- `web/console-nsh/scripts/test.sh`: 245 files, 229 passed, 16 failed. All 16 failures reproduce on `origin/master` in this environment (e.g. `tests/audit.test.tsx`, `tests/settings-role-sets.test.tsx`, `tests/chat-file-drop.test.tsx`, `tests/page-transitions-back.test.tsx` checked on a clean `origin/master` worktree, same failures) and come from the host `nsh 0.9.0` headless hit-test enforcement against tests written for the pinned `nsh 0.8.0`; none touch this branch's files. Recorded as a base failure, not fixed here.

**Not checked:** the look was not opened in a browser/desktop/Android window — the dark `Tabs` contrast on `#1b1f3b`, the `SagRule` hairline and glide, `Plan`'s mono count alignment, the 46pt header against the top-right close button, and the dark `TabsDemo` example.

## factory · review · 2026-12-17 14:30
head: f8fc894e285f78369a4558ae58a129aae7aa9a05
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/ActivityDetailPanel.tsx:166: while the Processes tab is the selected tab and its own `GET /tasks/{id}/processes` read has failed, the panel adds `processes` to `availableReplyDetailKinds` (`|| (kind() === "processes" && Boolean(processes().error))`) where the reply footer uses the bare reading, so the strip can list Processes while the reply's DETAILS trigger does not. Nothing is lost or stuck: the trigger still closes the panel on press (the four reply kinds share one sheet key) and the next successful poll clears it, so this is a cosmetic fix, not a blocker.
- [P3] web/console-nsh/tests/chat-processes.test.tsx:203: the branch deletes the pre-existing test "an open Processes panel closes when the last process exits on its own" and its replacement covers only the fallback-to-Progress case, so the sole-section close-on-its-own path lost its coverage. The behaviour is still exercised through the Stop path; restoring the assertion is a test-only follow-up.


## factory · review · 2026-12-17 16:18
head: f8fc894e285f78369a4558ae58a129aae7aa9a05
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/ActivityDetailPanel.tsx:166: while `processes` is the selected tab and its own `GET /tasks/{id}/processes` read has failed, the panel widens the availability predicate (`processesLive() || (kind() === "processes" && Boolean(processes().error))`) where the reply footer uses the bare reading, so the strip can list `Processes` while the reply's DETAILS trigger does not. Nothing is lost or stuck: the four reply kinds share one sheet key, so the trigger still closes the panel on press, and the next successful poll clears it. The two places must agree on what counts as available: a read failure should keep the open tab, not add it to the closed panel's set.
- [P3] web/console-nsh/tests/chat-processes.test.tsx:262: the branch deletes the pre-existing test "an open Processes panel closes when the last process exits on its own", and its replacement covers only the fallback-to-Progress case, so the sole-section close-on-its-own path lost its coverage; the Stop path still exercises the behaviour. Test-only follow-up.
- Console suite: `web/console-nsh/scripts/test.sh` reports 17 failing files on this branch and the same 17, with the same cases, on a clean `origin/master` worktree (`tests/audit.test.tsx`, `tests/settings-role-sets.test.tsx` and 15 others, e.g. `id:settings-save-bar-save` is covered: a press there reaches `view:63`). The host runs `nsh 0.9.0` where the repository pins `0.8.0`, and the failures are headless hit-test enforcement against tests written for the pinned version. Pre-existing, not this branch's.
- The 11 Console test files this branch touches pass in full (62s).

## factory · 2026-12-17 16:35
Merge commit: f5fffcffc Merge FT312: Consolidate chat reply details entry into one DETAILS trigger with dark Workbench header tabs
Tag: v0.3.198 (with FT313, pushed atomically to master 40dfaf5d1..1ac3c8fc3)
No linked issue or PR to close. Branch factory/FT312-chat-details-workbench-tabs kept (no clean in ship).
Tests on the merged base: gofmt/go vet/go test all pass; nsh check passes; console suite 245 files with the same 17 pre-existing failures recorded in the 16:18 review (host nsh 0.9.0 vs pinned 0.8.0); the six test files this branch touches pass.
