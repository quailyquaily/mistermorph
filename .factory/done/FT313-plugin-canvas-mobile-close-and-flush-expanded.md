---
branch: factory/FT313-plugin-canvas-mobile-close-and-flush-expanded
round: 1
---
# Plugin canvas: aligned close button at mobile breakpoint and flush full-bleed frame when expanded

## lyric · 2026-12-17 13:40
Polish `CanvasPanel` (`web/console-nsh/pages/chat/WorkspacePanel.tsx`) and `ChatPage` (`web/console-nsh/pages/chat/ChatPage.tsx`) when the plugin canvas covers the conversation at the mobile breakpoint (`<= 980px`) or when manually expanded (`desktopCanvasMaximized`).

### 1. Explicit, aligned top-right close button at the mobile breakpoint (`<= 980px`)

- At `<= 980px` (`c.mobileMode()` / `props.phone === true`), `ChatPage` renders `CanvasPanel` inside `<WorkspaceSheet wide>` (`h-full w-full bg-card`), which leaves no backdrop scrim beside the sheet to tap and hides the desktop top-right `ToolbarPill`, so pointer/touch users currently have no visible button to exit the canvas.
- In `CanvasPanel` (`web/console-nsh/pages/chat/WorkspacePanel.tsx`), render a top-right close button in `WorkspacePanelTabs`'s `trailing` slot when `props.phone` is true:
  - **Style (match `HeadTabs` / `CanvasPanel` bar controls, not dialog red `variant="close"` or square `Button`):** use `<CircleButton variant="plain" size="lg" icon="PhX" iconSize={BAR_ICON_SIZE} iconColor="subtle" title={t("chat_canvas_close", { name: c.canvas.title() })} onPress={() => c.shutCanvasSidebar()} testID="chat-canvas-close" />`.
  - **Alignment invariants:**
    - In `phone` mode, `WorkspacePanelTabs` (`testID="chat-workspace-tabs"`) is a `CHROME_BAR_HEIGHT` (`57pt`) `flex-row items-center` container with `paddingLeft: 16` (`PANEL_TABS_LEFT.phone`) and `pr-4` (`16pt`), whose leading `HeadTabs` circles are `44×44` (`HEAD_TAB_SIZE = 44`, matching `CircleButton` `size="lg"`) with `BAR_ICON_SIZE` (`16pt`) icons centered on `y = 28.5pt`.
    - Do not add extra right padding inside `trailing` on `phone` (the bar already provides `pr-4` = `16pt`), so `chat-canvas-close`:
      1. Has the exact same `44×44` box height and vertical center line (`|closeCenterY - tabCenterY| < 0.5pt` and `|closeCenterY - titleCenterY| < 0.5pt`) as the leading plugin tab circle and `chat-canvas-title`;
      2. Sits `16pt` inset from the sheet's right edge, mirroring the first tab circle's `16pt` inset from the sheet's left edge.
  - Keep desktop (`!props.phone`) `trailing` unchanged (`chat-canvas-maximize` `CircleButton` `size="md"` with `pr-1.5` before the `ToolbarPill` spacer).

### 2. Flush edge-to-edge `PluginCanvasView` when mobile or expanded

- When side-by-side beside the chat conversation (`!props.phone && !c.desktopCanvasMaximized()`), keep the existing inset card frame on `PluginCanvasView` in `CanvasPanel`:
  `m-3 flex-1 overflow-hidden ${WEB_SAFE_CARD_CORNERS} border border-line-soft`
- When the chat conversation is hidden — either at the mobile breakpoint (`props.phone === true`) **or** when manually expanded on desktop (`c.desktopCanvasMaximized() === true`) — drop the outer `m-3` margin, rounded corners, and `border border-line-soft` so `PluginCanvasView` renders flush (`class="flex-1 overflow-hidden"`) directly beneath `HeadTabsRule` and against the panel edges.
- In `ChatPage.tsx` (`testID="chat-right-panel"`), apply `pl-1` (the `4pt` gutter reserved for `CanvasPaneResizer`) only when `!c.desktopCanvasMaximized()`, using `class={\`relative \${c.desktopCanvasMaximized() ? "flex-1" : "pl-1"}\`}` so the expanded desktop canvas sits flush on the left edge as well.

### 3. Tests & verification

- In `web/console-nsh/tests/plugin-canvas.test.tsx`, add layout and interaction tests verifying:
  - At mobile width (`<= 980px`), opening the plugin canvas renders `id:chat-canvas-close`, its `height` (`44`) and vertical center line match `id:chat-canvas-tab-<plugin>` and `id:chat-canvas-title` within `0.5pt`, its right inset matches the leading tab's `16pt` left inset, and pressing `id:chat-canvas-close` closes the canvas sheet;
  - At mobile width (`<= 980px`) and in desktop maximized mode (`id:chat-canvas-maximize`), `PluginCanvasView` spans the full panel width (`canvasView.width === panel.width`, `canvasView.x === panel.x`) with no `12pt` (`m-3`) outer margin, and restoring from desktop maximized mode brings back the `12pt` framed inset (`panel.width - canvasView.width` ~ `24pt`) and `id:chat-canvas-edge`.
- Run `nsh check` and `web/console-nsh/scripts/test.sh` (plus `go test ./...`).
## factory · plan · 2026-12-17 14:18
Behaviour

1. Mobile close button (`props.phone === true`, i.e. `<= 980px`). `CanvasPanel` renders, in `WorkspacePanelTabs`'s `trailing` slot, a `CircleButton variant="plain" size="lg" icon="PhX" iconSize={BAR_ICON_SIZE} iconColor="subtle"` with `title={t("chat_canvas_close", { name: c.canvas.title() })}`, `onPress={() => c.shutCanvasSidebar()}`, `testID="chat-canvas-close"`, but only when `props.phone`. On desktop (`!props.phone`) the trailing keeps exactly its current content: the `chat-canvas-maximize` `CircleButton` (`size="md"`, `pr-1.5`) then the toolbar-pill spacer. The close renders before the maximize/space block inside the same `flex-row items-center` trailing; on phone the maximize is not drawn.
   - The trailing wrapper keeps `style={props.phone ? undefined : { height: HEAD_TAB_SIZE }}` so on phone it takes the bar's own centred line. No extra right padding is added: `WorkspacePanelTabs` already provides `pr-4` on the phone row, so the 44pt close box sits 16pt inset from the sheet's right edge, mirroring the first tab circle's 16pt (`PANEL_TABS_LEFT.phone`) left inset.
   - Alignment: with no local height on phone, the close box is a 44pt `CircleButton` (`size="lg"` = `size-11` = 44pt) centred by the bar's `items-center` in the same 57pt (`CHROME_BAR_HEIGHT`) row as the leading `HeadTabs` circles (44pt, `HEAD_TAB_SIZE`) and `chat-canvas-title` (44pt box, `justify-center`), so their vertical centres coincide within 0.5pt; its centre is 16pt + 22pt = 38pt from the left edge of the first tab's circle span mirrored at the right (right edge - 16 - 22).
2. Flush `PluginCanvasView`. In `CanvasPanel`, choose the canvas view class: framed (`m-3 flex-1 overflow-hidden ${WEB_SAFE_CARD_CORNERS} border border-line-soft`) only when `!props.phone && !c.desktopCanvasMaximized()`; otherwise flush (`flex-1 overflow-hidden`). So mobile (`props.phone === true`) and desktop-expanded (`c.desktopCanvasMaximized() === true`) both render flush under `HeadTabsRule`, against the panel edges. In `ChatPage.tsx` the `chat-right-panel` wrapper gets class `relative ${c.desktopCanvasMaximized() ? "flex-1" : "pl-1"}` (dropping `pl-1`, the 4pt `CanvasPaneResizer` gutter, when expanded), keeping the existing `style` branch.
3. Tests in `web/console-nsh/tests/plugin-canvas.test.tsx`: a mobile-width console open; a desktop console expanded then restored.

Design
- Ownership unchanged: `ChatController` owns `canvasSidebarOpen`, `canvasMaximized`/`desktopCanvasMaximized()` (`desktopCanvasSidebarVisible() && canvasMaximized()`), and `shutCanvasSidebar()`; `CanvasPanel` stays a pure view over `props.c` and `props.phone`. No new state.
- One predicate decides "framed vs flush": `framed = !props.phone && !c.desktopCanvasMaximized()`. Both the canvas view frame and (via the existing `desktopCanvasMaximized()` branch) the ChatPage gutter follow the same boolean, so the two can never disagree.
- The close button is a view over one controller call (`shutCanvasSidebar()`), which already sets the right panel to none when the canvas was wanted; no new invariant. On phone the sheet's `onOpenChange` calls the same `shutCanvasSidebar()`, so button and system-back converge on one path.
- Invariants that must hold: (a) phone close box height 44 and vertical centre within 0.5pt of the leading tab circle and of `chat-canvas-title`; (b) its right inset 16pt (bar `pr-4`) matching the leading circle's 16pt left inset; (c) framed canvas view has a 24pt total horizontal inset (12pt `m-3` each side) and a visible `chat-canvas-edge`; flush canvas view spans the panel exactly (`canvasView.x === panel.x`, `canvasView.width === panel.width`) with no `chat-canvas-edge`; (d) desktop `!phone` trailing is byte-for-byte the current content.
- Failure/edge cases: `props.phone` is a static prop per mount (the sheet is mounted only in the mobile branch), so no dynamic toggling to guard; `desktopCanvasMaximized()` returns false when the canvas is not `desktopCanvasSidebarVisible()` (its guard), so expanded-styling cannot leak to a non-canvas panel.

Scope
- Change: `web/console-nsh/pages/chat/WorkspacePanel.tsx` (`CanvasPanel`), `web/console-nsh/pages/chat/ChatPage.tsx` (`chat-right-panel` class), `web/console-nsh/tests/plugin-canvas.test.tsx`.
- Left out on purpose: the `WorkspacePanel`/`WorkspaceSheet` widths, the `CANVAS` fixture, i18n (all needed keys — `chat_canvas_close`, `chat_canvas_maximize`, `chat_canvas_restore` — already exist), the desktop resizer behaviour.

Decisions
- Close button uses the existing `chat_canvas_close` string ("Hide the {name} canvas") rather than a new key, and `CircleButton variant="plain" size="lg"` to match `HeadTabs`, not the dialog red `variant="close"` or a square `Button` — as the request states; the request's exact JSX is taken verbatim.
- No extra wrapper padding on phone: the row's `pr-4` already places the box at the 16pt right inset the request requires; adding padding would break invariant (b).
- Framed/flush chosen by the single `!phone && !maximized` predicate rather than two independent conditions, so the frame and the ChatPage gutter stay consistent.
- The expanded `chat-right-panel` keeps its `style` branch as-is (expanded -> `undefined`), only the class changes, so the transition/ease code is untouched.

Checking
- New tests in `plugin-canvas.test.tsx`:
  - Mobile (`width: 390`): open the canvas; assert `id:chat-canvas-close` shows; its box height 44; `|closeCenterY - tabCenterY| < 0.5` (vs `id:chat-canvas-tab-<plugin>` part box) and `|closeCenterY - titleCenterY| < 0.5` (vs `id:chat-canvas-title`); right inset = first tab's left inset (16); press it closes the sheet. Assert `id:plugin-canvas-web` flush: `x === panel.x` and `width === panel.width`, and `id:chat-canvas-edge` not shown.
  - Desktop (`width: 1800`): beside conversation, canvas framed -> `panel.width - canvasView.width ~= 24`, `id:chat-canvas-edge` shown; expand (`id:chat-canvas-maximize`) -> canvas view `x === panel.x`, `width === panel.width`, no `chat-canvas-edge`; restore -> 24pt inset and `chat-canvas-edge` back.
- By hand: run `nsh check` and `web/console-nsh/scripts/test.sh`; also `go test ./...`.

## factory · 2026-12-17 14:36
Built on `factory/FT313-plugin-canvas-mobile-close-and-flush-expanded` at `9704b5a3`.

- `CanvasPanel` (`web/console-nsh/pages/chat/WorkspacePanel.tsx`): added `framed = () => !props.phone && !c.desktopCanvasMaximized()`; the `trailing` slot now branches `<If when={props.phone}>` rendering the spec'd `CircleButton` (`chat-canvas-close`) and `else` keeping the desktop `chat-canvas-maximize` button and `pr-1.5` untouched; the `PluginCanvasView` class follows `framed()`.
- `ChatPage.tsx` (`chat-right-panel`): class is now `relative ${c.desktopCanvasMaximized() ? "flex-1" : "pl-1"}`, so the 4pt resizer gutter goes with the flush expanded frame.
- Tests (`tests/plugin-canvas.test.tsx`): the desktop expand/restore test now asserts the 4pt gutter + 12pt (`24pt` horizontal) framed inset beside the conversation, full-bleed flush alignment (`panel`/`plugin-canvas-frame`/`plugin-canvas-web` against `chat-right-panel`, no `chat-canvas-edge`, no `chat-canvas-close`) when expanded, and the restore; a new mobile (`width: 390`) test asserts `chat-canvas-close` at `44x44`, sharing the tab and title vertical centre within 0.5pt, mirroring the leading tab's 16pt left inset at the right edge, the flush frame, and that pressing it closes the sheet.

Decisions: the single `framed` predicate keeps the canvas frame and the ChatPage gutter in step; the existing `chat_canvas_close` key is reused (no new i18n); the expanded wrapper keeps its `style` branch so the transition/ease code is untouched.

Installs: none.

Test result: `gofmt`/`go vet ./...`/`go test ./...` pass; `nsh check` passes (0 errors, 0 unknown-class warnings); `nsh test --web-host tests/noHost.js tests/plugin-canvas.test.tsx` -> 29/29 passed. The full `web/console-nsh/scripts/test.sh` was run under the host's `nsh 0.9.0` (the repo pins `0.8.0`): 228/245 files passed; the 17 failures are nsh-0.9.0 headless-runtime behaviour changes unrelated to this item (press hit-test coverage in 14 files, stricter scroll bounds in 2, a URL-drop toast timeout in 1), and none of them is a canvas, workspace or chat-core test.

Not checked: the full Console suite under `nsh 0.8.0` (only `0.9.0` is installed here); a live browser/desktop/Android look at the new button and flush frame.

Not named after the item, written outside `dir` (owned by another run): `/tmp/ft312_review_section.md`.

## factory · review · 2026-12-17 14:52
head: 9704b5a3120058e47413d098263b64cc1ccc48ff
verdict: pass
notes:
- [P3] `web/console-nsh/pages/chat/WorkspacePanel.tsx:654`: on phone the trailing wrapper drops `HEAD_TAB_SIZE`, so the close box is centred only by the bar's `items-center`; correct today (one child, no wrapping) but a second trailing child on phone would lose the shared centre line. No change needed for this item.
- The reviewer could not resolve `nsh-extra` in its sandbox, so `nsh check` and the full Console suite (network) and 40 `go test` packages (loopback listen) fail: the same failures reproduce on `origin/master`, so they are pre-existing, not this branch's. Run on a throwaway copy of the tree, the canvas tests pass 29/29.
- `git diff --check`, `gofmt`, `go vet ./...` clean; worktree left clean, no commits by the reviewer.
- Not checked by the reviewer: `nsh 0.8.0` (only 0.9.0 on this host) and a live visual look at the button and flush frame.

## factory · 2026-12-17 16:35
Merge commit: 1ac3c8fc3 Merge FT313: Plugin canvas aligned close button at mobile breakpoint and flush full-bleed frame when expanded
Tag: v0.3.198 (with FT312, pushed atomically to master 40dfaf5d1..1ac3c8fc3)
No linked issue or PR to close. Branch factory/FT313-plugin-canvas-mobile-close-and-flush-expanded kept (no clean in ship).
Tests on the merged base: gofmt/go vet/go test all pass; nsh check passes; console suite 245 files with the same 17 pre-existing failures recorded in the reviews (host nsh 0.9.0 vs pinned 0.8.0); the test files this branch touches pass (plugin-canvas 33.8s).
