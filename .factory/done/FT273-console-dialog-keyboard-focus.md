---
branch: factory/FT273-console-dialog-keyboard-focus
round: 2
---
# Console: dialog with an input does not follow the keyboard on focus

## Dr. Lyric · 2026-12-08 00:34

morph 现在对于有输入框的对话框，对话框获得焦点以后，键盘弹出来了但是对话框的位置不对，没有跟着键盘和焦点移动到正确的地方

## factory · 2026-12-08 00:34

Analysis (read-only code review of quailyquaily/mistermorph at origin/master a63ed508; NOT reproduced on a device).

Root cause: keyboard insets are effectively not handled; it is not one CSS bug.

1) Primary — the wide layout ignores the keyboard entirely. All dialogs go through `DialogLayer` in `web/console-nsh/components/ui.tsx`. In the centered layout (ui.tsx:2530-2539): `if (!ANDROID_LAYER) return undefined;` (web + iOS do nothing) and Android passes inset 0. The panel is centered with max-height 90% of the window (ui.tsx:2519-2520, 2504). In the browser nsh draws the layer as `position: fixed; inset: 0` (nsh.js:432), sized to the layout viewport, which the keyboard does not shrink. So the keyboard covers the lower half of the dialog, input box and footer buttons included. Layout selection: `lib/layout.ts:27-29`, `width < 720`, or non-desktop `width <= 980` — landscape iPad and portrait iPad Pro hit this.

2) Secondary — the phone layout mis-measures the keyboard height. `popupFrame()` (ui.tsx:2282-2291) does pass `keyboardFrame().height`, but nsh measures it (nsh.js:2442-2446) as `Math.max(0, Math.round(root.getBoundingClientRect().bottom - (vv.offsetTop + vv.height)))`. On iOS Safari the keyboard does not shift the layout viewport, it shifts the visual viewport up (`vv.offsetTop > 0`); that offset gets subtracted as if it were keyboard height, so it measures too small. The fixed layer stays pinned to the layout viewport, so the panel is half covered, half pushed off-screen, and jumps once the viewport settles. The page viewport meta also lacks `interactive-widget=resizes-content`, so Android Chrome does not shrink the layout either.

3) Common — the focused input is never re-scrolled into view. `Modal`'s body is a plain `EdgeScroll` (ui.tsx ~2705); the input's `onFocus` (ui.tsx:887) and `Modal` never call scrollIntoView; only `pages/skills/SkillsPage.tsx:358` does. The browser scrolls once before the keyboard opens, then the body shrinks with the keyboard and nothing scrolls a second time, so lower fields fall under the footer/keyboard.

Fix direction (decide one before changing code): either a `visualViewport`-driven keyboard inset, or change the viewport meta to `interactive-widget=resizes-content`.

## factory · plan · 2026-12-08 02:57

Behaviour
- With a software keyboard up and a text field focused inside a dialog, the panel stays entirely above the keyboard's top on every platform.
- Centered (desktop-presentation) dialogs on web and iOS: the layer's bottom margin stands on the keyboard instead of the bottom inset, and the panel is no taller than the room left, so its footer and the focused field are not covered. (Before: the centered layer passed keyboard 0 and ignored it entirely.)
- Phone paper (`popupFrame`): ends a gap above the keyboard, as design/mobile-popups.md already says; the keyboard height it uses is now right on iOS too (nsh's `keyboardFrame()` under-measured there).
- A browser's pan (iOS Safari scrolls the layout up so its fixed layer shows the focused field) is counted as room taken at the layer's top, so a panel laid out in the rest is not pushed above the screen.
- The focused field is scrolled back into view while the keyboard moves, so it is not left under the panel's footer.
- Keyboard hidden: frames are exactly as now. Android app: the layer is already above the keyboard (nsh's own window); do not add the keyboard again. Reduced motion: same final frame.

Scope
- Changes under web/console-nsh/ only: components/ui.tsx, lib/softKeyboard.ts, and tests. No nsh runtime, no Go, no native shells, no never paths. Desktops unchanged.

Decisions
- One keyboard source of truth: `keyboardCover()` in lib/softKeyboard.ts. In a browser it reads `visualViewport` (`innerHeight - (offsetTop + height)` = keyboard; `offsetTop` = pan) rather than nsh's `keyboardFrame()`, which subtracts the iOS pan as if it were keyboard and under-measures. Android uses `keyboardFrame()` with `layerAboveKeyboard`; iOS uses `keyboardFrame()`. Reactive via a signal + `visualViewport` resize/scroll listeners.
- The centered layer takes the keyboard height in place of the bottom inset (never both), and caps the panel's height to the room left, reusing `POPUP_MIN_HEIGHT` for the floor. `standInKeyboard` moved to lib/softKeyboard.ts and takes an optional pan, re-exported from ui.tsx for the existing fixtures.
- No viewport-meta change (`interactive-widget`): it would only touch Android Chrome and would leave the iOS/web path and the panel's centering unfixed; the layer inset fixes all three.

Checking
- tests/dialog-keyboard.test.tsx (new fixture tests/fixtures/dialog-keyboard-app.tsx): centered and phone layouts on iOS, web and Android, a browser pan, the field/footer in view, frames unchanged with the keyboard down, and reduced motion. Existing tests/mobile-popup.test.tsx, tests/dialog-sheet.test.tsx must stay green.
- `nsh check` and web/console-nsh/scripts/test.sh; repository `test` (gofmt/vet/go test).

## factory · 2026-12-08 02:57

Built on `factory/FT273-console-dialog-keyboard-focus` (commit ad19e430).

What changed
- `lib/softKeyboard.ts`: new `keyboardCover()` (one answer for every dialog layer) and `browserKeyboardCover()`; `standInKeyboard(height, pan)` moved here. A browser's cover is read from `visualViewport` (keyboard over the layer's foot, and the iOS pan as room at the top); Android keeps its layer-above-keyboard rule via `keyboardFrame()`; iOS uses `keyboardFrame()`.
- `components/ui.tsx`: the centered `DialogLayer` layer now pads its bottom with the keyboard height (never the bottom inset too) and caps the panel to the room left (`centeredLayerFrame`), via a new `raisedPanel()`; `popupFrame()` uses `keyboardCover()` and adds a browser pan to the layer's top; `TextField` reveals itself again while the keyboard moves with a focused field (`revealWhileKeyboardMoves`).
- Tests: `tests/dialog-keyboard.test.tsx` + `tests/fixtures/dialog-keyboard-app.tsx` (11 tests: iPad, wide browser, Android tablet, phone paper on iOS/web/Android, a browser pan, keyboard down unchanged, reduced motion).

Decisions
- The nsh `keyboardFrame()` under-measures on iOS Safari because it subtracts `visualViewport.offsetTop`; the console reads `visualViewport` itself in a browser instead of fixing nsh.
- No `interactive-widget=resizes-content` viewport-meta change: it fixes only Android Chrome and leaves the iOS/web path and centering unfixed.

Test result
- `nsh check`: pass. `web/console-nsh/scripts/test.sh`: 234 files, 0 failed (610s), the new file 11/11 passing.
- `test` (gofmt -l, go vet, go test ./...): pass, exit 0 (no Go files changed).

Not checked
- No device/repro on a real phone: the fix is proven by headless fixtures (visualViewport values stood in), not on hardware. The UI look was not viewed.
- The Android/iOS native shells were not rebuilt.

Now in `review/`.
## factory · review · 2026-12-08 03:21
head: ad19e4307fee52438a0ed8308b93a3fa8ecad98e
verdict: fix
fix:
- [P1] web/console-nsh/lib/softKeyboard.ts:105: on the web `keyboardCover()` always reports no keyboard. nsh's web runtime runs the app's code inside a hidden iframe (`nsh-platform-web-0.8.0/web/browser/runtime.js:111-120`: `frame = document.createElement("iframe"); frame.hidden = true; realm = frame.contentWindow`), so `globalThis` here is that iframe's window; its `innerHeight` and `visualViewport.height` are 0, and its viewport never resizes. `browserKeyboardCover` then returns `{keyboard:0,pan:0}` (line 96/135), so the width case of the phone paper no longer stands above the keyboard on the mobile web, the centered layer never lifts, and `revealWhileKeyboardMoves` never runs there — the item's bug is not fixed on the very platform it names. Read the page's window instead, e.g. `const browser = ((globalThis as any).frameElement?.ownerDocument?.defaultView ?? globalThis)`, and use it for `visualViewport`, `innerHeight` and the listeners (falling back to `globalThis` when nsh runs the app in the page itself, an opaque origin). `keyboardFrame()` (nsh's own, which runs in the page realm) still measures the page, so it can serve as the corrected source.
notes:
- [P2] web/console-nsh/components/ui.tsx:2591-2602 (`centeredLayerFrame`): above the keyboard the wide layer's safe area is zeroed on every platform but Android, so its top inset is just `16` (+pan). On an iOS app layer that covers the status bar, a capped panel could sit a few points under the status bar in landscape. Only reachable on iOS; the phone-paper path is unaffected.
- [P3] web/console-nsh/components/ui.tsx:857-895 (`revealWhileKeyboardMoves`): the reveal now runs for every `TextField`, in dialogs or not; only checked through the headless stand-in keyboard.
- Not verified on a real device: the pan arithmetic and both platforms rely on `visualViewport` values the headless fixtures stand in; no iOS Safari, iPad or Android keyboard was exercised.

## factory · 2026-12-08 04:11

Fix round 2 built on `factory/FT273-console-dialog-keyboard-focus` (commit 4c8b482e).

What changed
- `lib/softKeyboard.ts`: `pageWindow()` returns the page's window via `globalThis.frameElement?.ownerDocument?.defaultView`, falling back to `globalThis` when there is no frame (nsh's opaque-origin path). `watchBrowserKeyboard()` reads the page's `visualViewport` and listens there, used only on web and only when the page has one. This fixes the P1: nsh's web runtime runs the app in a hidden iframe, so the old module-level `globalThis` had no viewport and `keyboardCover()` reported no keyboard on every browser. Android, iOS and the stand-in keyboard paths are unchanged.
- `components/ui.tsx` `centeredLayerFrame`: on iOS the raised wide layer keeps the real safe-area top (P2), so a capped panel stays below the status bar.
- Tests: `tests/dialog-keyboard.test.tsx` (15 tests) covers `pageWindow`/`watchBrowserKeyboard` with a fake frame inside a page and adds "framed" runs where the fixture plays the hidden frame (`tests/fixtures/framedPage.ts`); the iPad case now expects the status-bar inset. New `tests/web/page-keyboard.test.tsx` checks it in Chrome against nsh's real web runtime via `tests/fixtures/page-keyboard-app.tsx`. `PORTING.md` notes the trap.

Decisions
- P2 scoped to `platform.os === "ios"`: web keeps top 0 plus the pan, because the page scroll already accounts for the top there.
- P3 (reveal runs for every TextField) left as is; it is a note, and the behaviour is correct.

Installs
- None. nsh built its pinned `nsh-extra` 0.8.0 into a throwaway HOME.

Test result
- `nsh check`: pass. `nsh test tests/dialog-keyboard.test.tsx`: 15/15. `nsh test --target web tests/web/page-keyboard.test.tsx`: 1/1.
- `web/console-nsh/scripts/test.sh`: 234 files, 0 failed (536s); Chrome tests pass. Nine unrelated files failed under parallel load and passed on a re-run alone, which the script counts as passing.
- `test` (gofmt -l, go vet, go test ./...): pass with a clean HOME (exit 0). With the machine's real HOME, `cmd/mistermorph/consolecmd` fails on a stale local database whose schema version (13) is newer than this build knows (12), a pre-existing environment mismatch unrelated to this console-only change; the same packages pass with a throwaway HOME.

Not checked
- No real phone: no iOS Safari, iPad or Android keyboard was exercised; the browser path is covered by the fake and by a viewport-shrink test in headless Chrome. P2 is checked headlessly on the iPad layout only.
- No native shell rebuild.

Now in `review/`.

## factory · review · 2026-12-08 04:49
head: 4c8b482e024fc206b03ea1cbb55ca05ea5336c62
verdict: pass
notes:
- [P3] web/console-nsh/components/ui.tsx:868: the field is scrolled back into view only for `TextField`; dialog fields built on a raw `Input` (e.g. `components/shared/MarkdownEditor.tsx:244`, `components/settings/SettingFields.tsx` in a dialog) get the raised, shorter panel but are not revealed if the shorter body leaves them under the footer. Move/re-export the helper next to `Input` if one of those dialogs shows the problem.
- [P3] web/console-nsh/lib/softKeyboard.ts:144: the page `visualViewport`/window listeners are never removed; one app per page makes this dev/test-only. Keep the remove handles and call them on nsh dispose if it offers one.
- [P3] web/console-nsh/components/ui.tsx:2341: the plan's premise is off — `keyboardCover()`'s browser formula is arithmetically the same as nsh's `keyboardFrame()`; the real gains are the pan at the layer's top and reading the page (not the hidden frame). Behaviour is right; the code comment and PORTING note overstate an "nsh under-measure" that is really the hidden-frame/pan issue.

## factory · 2026-12-08 07:10
Merged into `master` at `aa596001`. Tag `v0.3.175`.
Closed: none (no linked issue or PR)
Branch `factory/FT273-console-dialog-keyboard-focus` not deleted (ship has no `clean` action).
