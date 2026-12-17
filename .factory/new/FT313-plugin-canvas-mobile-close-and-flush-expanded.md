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
