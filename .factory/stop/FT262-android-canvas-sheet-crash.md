---
branch: factory/FT262-android-canvas-sheet-crash
round: 1
---
# Android: the app crashes when a skill canvas opens on a phone

## lyric · 2026-12-05 20:10

On the Android app, opening a skill's canvas in a chat crashes the app. Fix it, the way FT261 fixed the web artifact's full screen.

### Cause

Not measured this time (the phone was not on USB), but it is the case FT261 left open. On a phone the canvas is shown in `WorkspaceSheet` (`web/console-nsh/pages/chat/ChatPage.tsx`, `c.mobileCanvasSidebarVisible()`), an nsh `Sheet`, which Android shows as a dialog window. FT261 found that the system WebView (157, Android 17, Pixel 8a) aborts in its Vulkan draw when it is drawn inside nsh's dialog window, and that keeping the web view in the main window stops the crash; the owner confirmed that on the device with v0.3.170.

### What to build

On Android, show the phone's canvas in the window itself, not in the sheet: a `fixed inset-0` cover over the chat, inside the system insets (`dialogLayerInsets(safeArea(), keyboardFrame().height, 0)`), holding `CanvasPanel` with a close button in its tab row; Android's Back closes it (`onSystemBack`). Other platforms keep the sheet. The canvas's confirm dialog may stay a dialog: it holds no web view.

A draft of this is below (type-checks on master `497e2c04`, the 13 tests of `tests/skill-canvas.test.tsx` pass, none covers the cover, never run on a device). Use it or not.

- Check on the way: the close button's place in the phone tab row, with one tab and with several; the cover's insets; whether the cover should slide in as the sheet does.
- Add tests for the cover (shown on Android in place of the sheet, closes by the button and by Back), and a line in `web/console-nsh/PORTING.md` beside FT261's.
- Then look for the other web views shown in a dialog or sheet on Android (the PDF preview, the QR scanner, any other `WebView` under `Modal`/`Sheet`) and say in the report which exist; fix those that are the same case, or list them for a follow-up.

### Draft

```diff
diff --git a/web/console-nsh/pages/chat/ChatPage.tsx b/web/console-nsh/pages/chat/ChatPage.tsx
index 00cc95c7..defbea9c 100644
--- a/web/console-nsh/pages/chat/ChatPage.tsx
+++ b/web/console-nsh/pages/chat/ChatPage.tsx
@@ -40,7 +40,7 @@ import { TopicSidebar } from "./TopicSidebar";
 import { SoloDashboard } from "../solo/SoloDashboard";
 import { createPaneStack, type PaneStack } from "../../components/motion/PaneStack";
 import { ActivityDetailPanel } from "./ActivityDetailPanel";
-import { CanvasPanel, WorkspacePanel, WorkspaceSheet } from "./WorkspacePanel";
+import { CANVAS_IN_WINDOW, CanvasCover, CanvasPanel, WorkspacePanel, WorkspaceSheet } from "./WorkspacePanel";
 import { useWorkbench } from "../../components/frame/Workbench";
 import { CARD_CORNERS } from "../../components/corners";
 
@@ -919,9 +919,16 @@ export function ChatPage() {
         <WorkspaceSheet open={c.mobileWorkspaceSidebarVisible()} onClose={() => c.closeMobileWorkspaceSidebar()}>
           <WorkspacePanel c={c} class="flex-1" phone />
         </WorkspaceSheet>
-        <WorkspaceSheet open={c.mobileCanvasSidebarVisible()} onClose={() => c.shutCanvasSidebar()}>
-          <CanvasPanel c={c} class="flex-1" phone />
-        </WorkspaceSheet>
+        <If
+          when={CANVAS_IN_WINDOW}
+          else={
+            <WorkspaceSheet open={c.mobileCanvasSidebarVisible()} onClose={() => c.shutCanvasSidebar()}>
+              <CanvasPanel c={c} class="flex-1" phone />
+            </WorkspaceSheet>
+          }
+        >
+          <CanvasCover c={c} open={c.mobileCanvasSidebarVisible()} onClose={() => c.shutCanvasSidebar()} />
+        </If>
         <WorkspaceDirPickerDialog
           open={c.workspaceBrowserOpen()}
           endpointRef={c.submitEndpointRef()}
diff --git a/web/console-nsh/pages/chat/WorkspacePanel.tsx b/web/console-nsh/pages/chat/WorkspacePanel.tsx
index b1090d7d..81911b13 100644
--- a/web/console-nsh/pages/chat/WorkspacePanel.tsx
+++ b/web/console-nsh/pages/chat/WorkspacePanel.tsx
@@ -6,9 +6,9 @@
 // start on; properties as rows of a 12pt label in an 88pt column beside a value on one 20pt line;
 // names at 15pt, values at 14pt, figures (dates, sizes, the window share) in mono at 12pt; icon
 // actions as 32pt squares.
-import { Image, List, Scroll, Text, token, View } from "nsh";
+import { Image, keyboardFrame, List, platform, safeArea, Scroll, Text, token, View } from "nsh";
 import { Sheet } from "nsh/base";
-import { Button, holdEscape, Icon, type IconName, Kicker, Tip, TipButton, Toggle } from "../../components/ui";
+import { Button, CircleButton, holdEscape, Icon, type IconName, Kicker, Tip, TipButton, Toggle } from "../../components/ui";
 import { CARD_CORNERS } from "../../components/corners";
 import { SkillCanvasView } from "../../components/skills/SkillCanvasView";
 import { HEAD_TAB_SIZE, HEAD_TAB_TOUCH, HeadTabs, HeadTabsRule } from "../../components/shared/HeadTabs";
@@ -20,6 +20,8 @@ import { t } from "../../components/chat/i18n";
 import { formatBytes } from "../../lib/core/context.js";
 import { workspaceTreeIcon } from "../../lib/core/workspace-icons.js";
 import { rightSheetPopupStyle } from "../../lib/shell";
+import { dialogLayerInsets } from "../../lib/systemInsets";
+import { onSystemBack } from "../../lib/systemBack";
 import type { ChatController } from "./chatController";
 import { TOPIC_TAB_ID, WORKSPACE_TAB_ID } from "./chatController";
 
@@ -534,3 +536,30 @@ export function CanvasPanel(props: { c: ChatController; trailing?: any; phone?:
     </View>
   );
 }
+
+/** Android draws a web view wrongly inside a dialog window, and the app dies (FT261). */
+export const CANVAS_IN_WINDOW = platform.os === "android";
+
+/**
+ * Android, on a phone: the canvas covers the window in place of the sheet, so its web view stays
+ * in the window's own view tree. The close button and Back leave it.
+ */
+export function CanvasCover(props: { c: ChatController; open: boolean; onClose: () => void }) {
+  onSystemBack(() => props.open, () => props.onClose());
+  const style = () => {
+    const { top, right, bottom, left } = dialogLayerInsets(safeArea(), keyboardFrame().height, 0);
+    return { paddingTop: top, paddingRight: right, paddingBottom: bottom, paddingLeft: left };
+  };
+  return (
+    <If when={props.open}>
+      <View class="fixed inset-0 bg-card" style={style()} testID="chat-canvas-cover">
+        <CanvasPanel
+          c={props.c}
+          class="flex-1"
+          phone
+          trailing={<CircleButton title={t("chat_canvas_close", { name: props.c.canvas.skillName() })} icon="PhX" iconColor="danger" size="sm" variant="close" onPress={() => props.onClose()} testID="chat-canvas-cover-close" />}
+        />
+      </View>
+    </If>
+  );
+}
```

## factory · plan · 2026-12-05 20:20
**Behaviour**
1. On Android (`platform.os === "android"`) on a phone, opening a skill's canvas (`c.mobileCanvasSidebarVisible()`) shows it as a cover over the chat in the window itself, not in the `WorkspaceSheet`, so its one `WebView` stays in the window's own view tree.
2. The cover fills the window (`fixed inset-0`), its paper under the system bars, its content inside `dialogLayerInsets(safeArea(), keyboardFrame().height, 0)` — the insets FT261's artifact cover uses.
3. A close button (`CircleButton`, `PhX`, `variant="close"`, titled `chat_canvas_close`) sits at the end of the canvas tab row; it and Android's Back (`onSystemBack`) close the canvas.
4. Every other platform keeps the `WorkspaceSheet` unchanged.
5. First-run/empty: the cover shows only while `mobileCanvasSidebarVisible()` gates it, as the sheet's `open` did; no new error path (`SkillCanvasView` keeps its own).

**Scope**
- Change `web/console-nsh/pages/chat/WorkspacePanel.tsx` (`CANVAS_IN_WINDOW`, `CanvasCover`) and `web/console-nsh/pages/chat/ChatPage.tsx` (cover on Android, sheet elsewhere); tests in `tests/skill-canvas.test.tsx`; a `PORTING.md` line beside FT261's.
- Report on the other Android web views under `Modal`/`Sheet` (PDF preview, QR scanner); fix only the same case.

**Decisions**
- Detection is `platform.os === "android"`, matching FT261's `IN_WINDOW` in `ArtifactPreviewCard.tsx`.
- The cover is a plain `fixed inset-0` `View` holding `CanvasPanel` (phone); it does not slide in (a `fixed` cover cannot take the `Sheet`'s motion).
- Back is `onSystemBack(() => props.open, () => props.onClose())`, as the artifact cover does.

**Checking**
- `nsh check`; `scripts/test.sh tests/skill-canvas.test.tsx`; new tests: Android shows the cover (not a sheet), the close button and Back close it, the iPhone keeps the sheet.
- `test` from `factory.toml`: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-05 20:27
Built on `factory/FT262-android-canvas-sheet-crash`, commit `ba7f73de` from master `497e2c04`.

Changed: `WorkspacePanel.tsx` (`CANVAS_IN_WINDOW`, `CanvasCover`), `ChatPage.tsx` (cover on Android, sheet elsewhere), `tests/skill-canvas.test.tsx` (4 new tests), `PORTING.md` (an FT262 line beside FT261's).

Decisions: Android is detected by `platform.os === "android"`; the cover comes and goes at once (no slide, which belongs to nsh's `Sheet`); the close button is a 32pt circle at the end of the tab row, and Back is registered like the artifact cover's. The web check became an iPhone one, since a sheet only appears on a phone layout.

Other Android web views under a dialog: two remain, neither changed nor reported to crash — the PDF preview (`FilePreviewDialog.tsx`, a `WebView` in a `Modal`) and the QR scanner (`QrScanner.tsx`, in `ServerDialog`'s `Modal`). Structurally the same case; left for a follow-up (FT261 never isolated the cause, and there is no device to confirm a redesign). The workspace panel's sheet and the Solo dashboard sheet hold no web view.

Installs: none.

Test: `nsh check` passes; `tests/skill-canvas.test.tsx` 17 tests pass (13 existing, 4 new); factory `test` (`gofmt`/`go vet`/`go test ./...`) passes.

Not checked: the cover's look on a real screen (and with the keyboard up); that nothing blurred is drawn over the page while the canvas's confirm dialog is open; the crash itself (needs a phone).

## factory · review · 2026-12-05 20:40
head: ba7f73de0a1b0abdbb4a0ef7fc49ffeaa36352ec
verdict: pass
notes:
- Headless review (review-code method) of `origin/master...HEAD` (497e2c04..ba7f73de): no P0/P1/P2/P3 findings. The cover on Android mounts no sheet or dialog, `onSystemBack(() => props.open, ...)` registers once and is removed with the component, the desktop and iPhone call sites are unchanged, and the tests fail if the canvas were still in a sheet (the cover is asserted at 0,0 390x844 with a full-width panel inside the insets, against the iPhone's 88% sheet).
- Not checkable without a phone: the crash itself, that nsh mounts a `fixed` view in the window's root view rather than a dialog, rests on FT261's precedent. The PDF preview and QR scanner keep a `WebView` under a dialog on Android, unchanged, listed for a follow-up; PORTING.md's line that neither was seen to crash is the builder's observation.

## lyric · 2026-12-05 20:45

Stopped: the cause in my first section is wrong, so this fix is not the one to ship. Do not merge the branch.

Found with a debug build on the phone and a twenty-line nsh app: the crash is not the dialog window. A `WebView` anywhere inside a box with `overflow-hidden` and `corner-squircle` kills the app as it draws (`SIGTRAP` in `WebViewFunctor::drawVk`), in the main window too. nsh 0.8.0 clips such a box by path or through corner layers (`Box.drawChildren`, `drawInCorners`), and the system WebView's Vulkan draw aborts under it. The canvas's frame (`CARD_CORNERS`) was such a box; with circular corners on it the canvas opens in the sheet as before, checked on the Pixel.

The fix is being made by hand on master: circular corners on Android for every clipping box that holds a web view (the canvas frame, the artifact frame, the QR scanner's frame, the dialog panel). The sheet stays. The bug goes to nsh.
