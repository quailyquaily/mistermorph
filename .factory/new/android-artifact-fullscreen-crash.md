# Android: the app crashes when a web artifact goes full screen

## lyric · 2026-12-05 16:40

On the Android app, pressing the full screen button of a web artifact's preview in the chat crashes the app, every time. Fix it.

Written up from a debugging session on master (`3139e237`); the cause below is likely, not confirmed.

### What was seen

- Phone: Pixel 8a, Android 17 (`google/akita/akita:17/CP3A.261005.005`), app `com.mistermorph.console` 0.3.169, Vulkan renderer.
- The process dies about 120 ms after the full screen dialog opens (`ModalHost` sets its back callback at 16:36:17.829, crashpad starts at 16:36:17.956), with `Fatal signal 5 (SIGTRAP), code 1 (TRAP_BRKPT)` on `RenderThread`.
- Backtrace: `libwebviewchromium.so` (4 frames, no symbols) ← `libwebviewchromium_plat_support.so drawVk` ← `libhwui.so WebViewFunctor::drawVk` ← `VkFunctorDrawHandler::draw` ← `GrVkOpsRenderPass::onExecuteDrawable` ← `SkiaVulkanPipeline::draw` ← `CanvasContext::draw`. A check inside the system WebView's own drawing aborts; the log has no message saying which.
- No Java exception, nothing from the app's own code in the log.

### Where it is in the code

`web/console-nsh/components/chat/ArtifactPreviewCard.tsx`: `setFullscreen(key, true)` unmounts the inline frame (`frame(false)`, shown only while `!state().fullscreen`) and at once mounts a second `WebView` in the `Modal` (`frame(true)`, `size="full"`, `flush`). The `Modal` is `DialogLayer` in `components/ui.tsx`, whose panel comes in with opacity 0 → 1 and a scale (`createMotion({ initial: { opacity: 0 } })`).

### Likely cause

The dialog's WebView draws its first frames while its parent panel is partly transparent, so Android draws it through an off-screen layer; the WebView aborts when drawn that way on this renderer. The crash falls inside the opening animation.

Ruled out: nsh's shader transition (`NavTransition` / `Pictures`, which draws views with a second `HardwareRenderer` and does not protect WebViews as `Backdrop` does). The Console sets no `transitionShader`, so this dialog does not go through it.

Not ruled out: the inline WebView being destroyed in the same frame as the dialog opens.

A test that would tell the two apart, not yet run: with the phone's "Remove animations" on (Settings → Accessibility → Color and motion), press full screen again. No crash means the animation is the cause.

### What to build

- In the full screen dialog, mount the page only once the dialog has finished opening (the panel is fully opaque), showing the card's ground until then; and take the page out before the dialog starts to close, since the closing fade would draw it the same way.
- Check the other places a `WebView` sits inside something that fades or scales, and treat them the same where they do: the skill canvas on a phone (`pages/chat/WorkspacePanel.tsx`, in a `WorkspaceSheet`), and the QR scanner (`pages/login/QrScanner.tsx`, in the server dialog).
- Keep the web and desktop behavior as it is, where this does not crash; a short delay before the page shows is fine on all platforms if one code path is simpler.
- Tests: that the dialog's `WebView` is not mounted while the panel is still coming in or going out, and is once it has settled.
- If the cause turns out to be in nsh or the system WebView and not avoidable from the Console, say so in the report and add it to `docs/trace-upstream.md`.

### Cannot be checked by the factory

The crash needs a real Android device; the factory has none. The owner will test the build on the phone. Say in the report exactly what to try.
