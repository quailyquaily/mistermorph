---
branch: factory/FT240-solo-mobile-clear-right-sidebar-on-enter
round: 1
---
# Mobile Solo: entering Solo from a thread clears the right sidebar's open state

## lyric · 2026-12-02 00:30
New ux fix for morph:
On mobile view, when go back from thread and enter the solo, always clear the right sidebar open status. I mean close it.
Add to factory new/

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- On a phone (`mobileMode()`), coming back from a thread into Solo must **always** leave the right sidebar (the workspace panel) **closed** — the remembered open state is cleared, so Solo never opens with that sheet already out.
- The owner says "always clear": not "only when the panel was open", not "only when it would overlap". Entering Solo, the workspace sidebar's open state is set to closed unconditionally.

### Where this lives (for the coder)
- The open state is `rightPanel` in `web/console-nsh/pages/chat/chatController.ts` (~L552), remembered on the device via `localStore` key `mistermorph_console_workspace_sidebar_open_v1` (`WORKSPACE_SIDEBAR_OPEN_STORAGE_KEY`, ~L210) through `rememberWorkspaceSidebarOpen` (~L2296). `workspaceSidebarOpen()` is `rightPanel().kind === "workspace"`.
- On a phone that panel is the right sheet: `WorkspaceSheet` (`web/console-nsh/pages/chat/WorkspacePanel.tsx`), shown from `ChatPage.tsx` (~L856) as `open={c.mobileWorkspaceSidebarVisible()} onClose={() => c.closeMobileWorkspaceSidebar()}`. There is already `closeMobileWorkspaceSidebar()` (~L2311) that sets the panel none and remembers closed.
- Back from a thread to Solo goes through `leaveConversation()` (~L1509) with the `soloMode()` / `mobileReturnsToSolo` branch, called by the bar's back arrow and Android Back via `mobileBack()` (~L1550). Today that branch only changes the topic; it does not touch `rightPanel`, so a panel left open is restored when Solo comes back.
- So the fix is in the mobile entry to Solo: on returning to Solo (and, when the mode is entered on a phone), set the workspace sidebar closed — reusing `closeMobileWorkspaceSidebar()` / `setRightPanel(RIGHT_PANEL_NONE)` + `rememberWorkspaceSidebarOpen(false)` rather than inventing a new state.

### Scope
- Only the mobile behaviour described: entering/returning to Solo clears the workspace sidebar to closed.
- Not a change to the desktop column behaviour (the panel's remembered state there is expected and is covered by `chat-solo-mode.test.tsx`'s "both kept open from before" case), not to the Solo dashboard toggle, not to the thread↔Solo slide (`conversationTurn`), not to `mobileTopicSplitEnabled`.
- Whatever mechanism is used, it must not fight the wide-window logic: on desktop the two toggles keep their current one-at-a-time swap. The clear applies where the panel is the phone's sheet.

### Checks
1. On a phone, with the workspace sidebar open beside Solo, going into a thread and Back (bar arrow and Android Back) returns to Solo with the sidebar **closed**, and `localStore` `mistermorph_console_workspace_sidebar_open_v1` reads `"false"`.
2. Opening Solo directly on a phone also shows it closed.
3. Desktop (wide window) keeps its behaviour: a panel/dashboard kept open from before still shows as it does today; the two toggles still close each other.
4. Nothing else regresses: the thread↔Solo transitions, the dashboard sheet, topic navigation, and the composer/draft handling are unchanged.
5. `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass; add or extend a test (the mobile cases live near `tests/chat-solo-mode.test.tsx` / `tests/chat-workspace-sheet.test.tsx`) that covers return-to-Solo clearing the sidebar.

Intake only: no product code changed, nothing built or run.

## factory · plan · 2026-12-02 06:11
**Behaviour**
- On a phone (`mobileMode()`), each time Solo's own conversation becomes the one shown (Back from a thread by the bar's arrow or Android Back, the history, its address, the mode, an overview page), the workspace panel (`rightPanel`) is set to closed and the remembered `mistermorph_console_workspace_sidebar_open_v1` is written `"false"`. Unconditional, open or not.
- Entering Solo on a phone directly, with a stale remembered `"true"`, still shows the workspace sheet closed.
- The phone's sheet still opens over Solo from its button, and stays until closed.
- A wide window is unchanged: `rightPanel` still restores from `localStore`, and the workspace/dashboard toggles still close each other; a window becoming narrow over Solo is not a way in.

**Scope**
- Only `web/console-nsh/pages/chat/chatController.ts` and its test. No desktop column logic, no dashboard toggle, no thread↔Solo slide, no `mobileTopicSplitEnabled` change.
- Reuses existing helpers; no parallel state invented.

**Decisions**
- Done in one `effect` on "Solo's conversation is the shown one" rather than a line in `leaveConversation()`, so every way into Solo on a phone is covered. Guarded by `mobileMode()`.
- The clear is a plain write, not `closeMobileWorkspaceSidebar()`'s early return; `shutWorkspaceSidebar()` holds the two writes and both callers use it.
- A window narrowing over Solo is not treated as entering it, so the desktop panel's remembered state is kept.

**Checking**
- New tests in `tests/chat-solo-mode.test.tsx`: bar-arrow Back, Android Back, no-sheet case, Solo opened directly with a stale `"true"` in both modes, and the wide-window panel kept. Four fail without the fix; the wide-window one guards existing behaviour.
- `nsh check` in `web/console-nsh`; `web/console-nsh/scripts/test.sh`; `gofmt -l`, `go vet`, `go test ./...`.

## factory · 2026-12-02 06:12
Built and pushed `factory/FT240-solo-mobile-clear-right-sidebar-on-enter` (commit `8e3da7f3`), now in `review/`.

What changed:
- `pages/chat/chatController.ts`: one `effect` shuts the workspace sidebar each time Solo's conversation is shown on a phone; `shutWorkspaceSidebar()` holds the two writes and both `closeMobileWorkspaceSidebar()` and the new effect use it.
- `tests/chat-solo-mode.test.tsx`: five tests (bar-arrow Back, Android Back, panel-not-open, Solo opened directly with a stale flag in both modes, and the wide-window panel kept).

Decisions: see the plan (effect-on-entry rather than a line in `leaveConversation()`; unconditional write; narrowing a wide window is not an entry).

Installs: none. Go module/build caches went to a throwaway HOME.

Test result: `nsh check` passes; the new `chat-solo-mode.test.tsx` passes (15/15); four new phone tests fail without the fix, so they cover it. `gofmt -l`, `go vet ./...` and `go test ./...` pass.

Two Console test files fail, both also at base `17aa643b` and unrelated to this change:
- `tests/todo-calendar.test.tsx` — 6 of 10 fail; time-zone dependent (this machine is JST, a "NOW 09:02 AM" vs "NOW 06:02 PM" mismatch).
- `tests/web/chat-composer-rows.test.tsx` (Chrome) — 1 of 2 fails on a composer height (`heights=[56,95]`, expected > 95); fails the same way at base.

Not checked: a real phone or browser by eye, the iOS edge swipe (same Back action), returning to Solo through browser history / an overview page / a Topics-mode thread (the same effect handles them but no new test covers them), and an open sheet while leaving a thread on Android (the Android test covers the remembered value, not an open sheet).

## factory · review · 2026-12-02 06:23
head: 8e3da7f3ddb54ff47d5acbd404d56d46f7b1a441
verdict: pass
notes:
- No P0 or P1 findings.

## factory · 2026-12-02 07:05
merged into `master` at `f8d02573` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
