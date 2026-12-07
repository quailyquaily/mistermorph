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
