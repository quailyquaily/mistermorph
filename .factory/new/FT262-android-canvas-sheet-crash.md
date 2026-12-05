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
