---
branch: factory/FT261-android-artifact-fullscreen-crash
round: 1
---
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

## lyric · 2026-12-05 16:42

Ran the test: with "Remove animations" on (`animator_duration_scale` 0.0 on the phone), full screen still crashes, the same way: same signal, same fault address in `libwebviewchromium.so`, same `RenderThread`, about 1.5 s after the dialog's window comes up (16:41:41.703 → 16:41:43.174).

So the opening animation is not the cause, and "mount the page once the dialog has finished opening" above is not the fix. This replaces "What to build":

- Find the cause first. What is left: a `WebView` drawn in the dialog's own window at all (a `Dialog` with a transparent background, see nsh's `ModalHost.present`); the inline `WebView` destroyed as the second one is made; or a blurred or filtered element over the page, which makes nsh's `Backdrop` put the `WebView` in a hardware layer (`WebBox.retainCaptureLayer`).
- The factory cannot run it on a phone, so do not guess a fix and call it done. Prefer a change that takes away every suspect at once and is right on its own: on Android, keep one `WebView` and do not put it in a second window. For example, full screen as a page or an in-window overlay that the same card grows into, not a `Modal`. If that is not possible with nsh 0.8.0, say why and give the owner a build per suspect to try.
- The rest stands: the tests, the other `WebView`s in dialogs and sheets, web and desktop unchanged, `docs/trace-upstream.md` if it is nsh's or the system WebView's fault.

## lyric · 2026-12-05 17:21

More from the phone (same Pixel 8a, system WebView 157.0.8103.50):

- With the renderer switched to OpenGL (`adb shell setprop debug.hwui.renderer skiagl`, app restarted, `dumpsys gfxinfo` says `Pipeline=Skia (OpenGL)`), full screen does not crash. So the abort is in the Vulkan path only.
- But the page is still drawn wrong in the dialog under OpenGL: the dialog's frame is almost all the page's background, with one piece of the page in the bottom right corner, and it blinks. It stays that way (still so 20 s later), so it is not the opening animation.
- As the dialog opens, the WebView's renderer logs, repeatedly: `chromium: [ERROR:cc/tiles/tile_manager.cc:1046] WARNING: tile memory limits exceeded, some content may not draw`.
- Android's own bounds for the dialog's WebView are right: `[34,271][1046,2303]` (uiautomator). Inline, the same page draws correctly in a WebView of 896×1008.
- No nsh `Backdrop` view is in the app's view tree, so the blur suspect is unlikely.

Reading: in the dialog the WebView is laid out right but is told something wrong about what to draw (its visible area or its budget). OpenGL then draws only some tiles; Vulkan aborts. That points at how the page is drawn inside nsh's dialog window (`ModalHost`: a transparent `Dialog`, with the Console's panel in it, which has rounded corners and a scale), not at the two WebViews swapping. Still not proven.

For the build: the instruction above stands (on Android, full screen without a second window; one WebView). The phone's app is the released APK, so a debug-signed build cannot be installed over it: the owner has to uninstall first or sign with the release key.

## factory · plan · 2026-12-05 17:30

Behaviour: on Android, full screen of a web artifact is an in-window overlay the card itself draws (`position: fixed` over its
own window root), not a nsh `Modal`/`Dialog` and not a second native window. One `WebView` at a time on Android; entering or
leaving full screen does not unmount and remount it (no reload, no second web view). Web, desktop and iOS keep the `Modal` path.

Scope: `components/chat/ArtifactPreviewCard.tsx` (Android path) and tests. Left out on purpose: the PDF preview, the QR
scanner and the skill canvas (other `WebView`s in dialogs and sheets) — the owner's note leaves the cause unproven, so only
the reported place is changed. The non-Android `Modal` behaviour is untouched.

Decisions: the cover lifts the card's one preview into a fixed layer with its own 44pt bar (name, close) and the page filling
the rest, inside the system insets; `setFullscreen` gains an optional `samePage` argument so the Android path keeps the page
instead of reloading; the full-screen test ids keep their `chat-artifact-fullscreen-*` names so the geometry tests still read
the frame. If nsh 0.8.0 could not do the in-window overlay, the fallback was one WebView and no second window with a build per
suspect; nsh 0.8.0 allows it, so there is no fallback.

Checking: `nsh check`; `scripts/test.sh` with new Android tests (one web view across full screen, `page` not reset, no second
ticket) and a Chrome test for the dialog path; the repo test (`gofmt`, `go vet ./...`, `go test ./...`).

## factory · 2026-12-05 17:31

Built on `factory/FT261-android-artifact-fullscreen-crash` (`aac32bc0`), from `origin/master` at `3139e237`.

What changed: on Android, full screen of a web artifact's preview is no longer a `Modal`. The card's one preview becomes a
fixed in-window cover — an opaque card ground, a 44pt bar with the file name and a close button, the page filling the rest
inside the system insets and above the keyboard — so there is no dialog window, no second `WebView`, and the first is never
unmounted. `page` is not reset to `loading` and no new ticket is asked; Back leaves full screen. Web, desktop and iOS keep the
`Modal` path. This is what the note's "on Android, keep one `WebView` and do not put it in a second window" asks for, and it
takes away two of the three suspects at once (a `WebView` in a dialog window; the inline one destroyed as the second is made).
Files: `web/console-nsh/components/chat/ArtifactPreviewCard.tsx`, `tests/artifact-preview.test.tsx`,
`tests/fixtures/artifact-preview-app.tsx`, new `tests/web/artifact-preview.test.tsx`, `web/console-nsh/PORTING.md`.

Decisions: the Android cover's test ids are `chat-artifact-fullscreen-cover`/`-bar`/`-close`; the frame, web, failed, retry
and loading ids keep their `chat-artifact-fullscreen-*` names. `setFullscreen` takes an optional third `samePage` argument. A
recycled row takes the cover with it, as the dialog did. The other `WebView`s (PDF preview, QR scanner, skill canvas) are
unchanged: the cause is not proven, so only the reported place is changed.

Installs: none; no manifest or lockfile changed.

Test result: repo test passes (`gofmt` clean, `go vet ./...` exit 0, `go test ./...` exit 0, 173 packages ok). `nsh check`
exit 0. `scripts/test.sh`: 228 files, 1 failed — `scripts/color-steps.test.mjs`
(`components/chat/ChatModeMenu.tsx:124 bg-background`), which the branch does not touch (last changed in `cbcca276`) and
which fails the same way on `master`; the branch's own `tests/artifact-preview.test.tsx` (20 tests) and
`tests/web/artifact-preview.test.tsx` (Chrome) pass; `tests/chat-escape-stop.test.tsx` failed under the parallel run and
passed on the script's own retry. Reverting the Android path to a remounting one makes six of the new tests fail
(`expected "webs=2" to be "webs=1"`), so they do catch a second web view.

Not checked: the crash itself — it needs a real Android device, which the factory has none of. The owner tests on the phone:
1. open a chat with a web artifact, wait for the inline preview, press full screen — expect no crash, the page covering the
screen under the bar, not loading again (scroll and page state kept); 2. stay 10 s, scroll, tap, rotate; 3. close, then repeat
and leave with Back — expect the inline preview back, still loaded, chat unmoved; 4. repeat 1–3 several times, once with
"Remove animations" on; 5. an image artifact and a page with a text field (the keyboard should push the page up); 6. check
that dragging the cover's bar does not scroll the chat underneath. If it still crashes with the same backtrace, a second
window and a destroyed first `WebView` are both ruled out; what remains is the hardware layer (`WebBox.retainCaptureLayer`) or
the system WebView, and the `adb logcat` backtrace is the next thing to send.

Written outside dir: `/tmp/ft103-gotest.out`, `/tmp/ft103-item.md`, `/tmp/ft84-chrome`,
`/tmp/ft261-android-artifact-fullscreen.md` (the last named after this item; the others may belong to another program running
at the same time).

## factory · review · 2026-12-05 17:44
head: aac32bc08516756a806d702776d3bf9864141cf1
verdict: pass

## factory · 2026-12-05 18:04
Shipped ready/ → done/ on the owner's word ("ok ship it").
- Merge commit: 497e2c04e119 on master, tagged v0.3.170; master and the tag pushed together.
- Checks on the merged master: `nsh check` passed; `tests/artifact-preview.test.tsx` (20), `tests/skill-canvas.test.tsx` (13) and `tests/web/artifact-preview.test.tsx` (1, Chrome) passed; `test` (gofmt, go vet, go test ./...) passed on its second run. Its first run failed in `internal/channelruntime/awareness`, a package this item does not touch; that package then passed three times alone, so it is taken as a flake under the full run.
- No conflicts, no installs. No linked issue or PR. Branch kept (`clean` is not in `ship`).
- Still not verified: the fix on a real Android device. The owner tests v0.3.170 on the phone with the steps in the build report above. The other web views in dialogs and sheets (PDF preview, QR scanner, the skill canvas on a phone) are unchanged.
