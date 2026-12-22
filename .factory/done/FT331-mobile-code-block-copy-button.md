---
branch: factory/FT331-mobile-code-block-copy-button
round: 1
---
# Always show the code block copy button on mobile

## lyric · 2026-12-22
In the Console chat view, code block copy buttons currently depend on hover and are hard to discover or unavailable on mobile. Make the copy button **always visible in mobile layouts and on mobile/touch devices**, without requiring hover or keyboard focus. Preserve the existing desktop hover/focus behavior where appropriate.

Keep the button usable and accessible, with the existing copy behavior and feedback intact. Make sure it does not obscure code or prevent scrolling, including narrow layouts. Cover mobile viewport and touch/no-hover conditions with relevant tests, and run the applicable Console checks.

## factory · plan · 2026-12-22 09:08
Behaviour: CodeBlock copy button (testID chat-code-copy, web/console-nsh/components/chat/ChatMarkdown.tsx, was opacity-0 group-hover:opacity-100 focus:opacity-100) is always visible without hover/focus in mobile layout and on touch/no-hover platforms; on desktop hover-capable wide layouts it keeps today's hover/focus reveal. Copy behaviour, copied check feedback (1400ms), accessibilityLabel and testID unchanged. Button stays absolute top-right size-7 in the reserved code padding (paddingRight 46.9 / paddingTop 38.9), so it obscures no code and does not block horizontal scroll, including narrow layouts.
Design: ChatHistoryItem.tsx already solves the analogous message CopyButton with `platform.desktop` (touch has no hover, so there it always shows). lib/layout.ts `isMobile` is a reactive computed (width <= 980). CodeBlock visibility: hover-only only when `platform.desktop && !isMobile()` (reactive, follows resize across the breakpoint); otherwise opacity-100. No new lib helper. Invariant: exactly the desktop-wide hover case hides the button; every other platform/layout shows it at load.
Scope: ChatMarkdown.tsx CodeBlock copy button only, plus tests and one testID on the copied check icon. Out of scope: message CopyButton/EditButton (already always-visible on touch), inline-code copy, panel padding/highlighting, other hover-reveal controls, backend/Go.
Decisions: Condition `platform.desktop && !isMobile()` for hover-only, per plan. Touch/mobile opacity 100 (not the message button's 70) — glyph is muted on a dark panel. Caveat: a native desktop app in a wide window on a touch-screen laptop stays hover-only (browsers report platform.desktop=false under no-hover/coarse-pointer emulation, verified by probe).
Checking: nsh check; new tests/chat-code-copy.test.tsx (18 headless) + tests/web/chat-code-copy.test.tsx (Chrome) + fixture; full Console suite via scripts/test.sh; Go test command (no Go changed).

## factory · 2026-12-22 09:08
Built on factory/FT331-mobile-code-block-copy-button at 8738c8404: ChatMarkdown.tsx CodeBlock copy button is now conditional on `platform.desktop && !isMobile()` (new codeCopyOnHover helper, reactive via lib/layout isMobile) — opacity-100 always on touch/mobile layouts, hover/focus reveal only on wide desktop. Copied check icon gained testID chat-code-copied so tests can observe feedback. New tests/chat-code-copy.test.tsx, tests/web/chat-code-copy.test.tsx and tests/fixtures/code-copy-app.tsx. Decisions: as in the plan; opacity-100 on touch/mobile; wide touch-screen laptop in the native desktop app remains hover-only (noted caveat). Installs: none.
Tests: gofmt clean; go vet ./... pass; go test ./... pass (manager rerun); nsh check pass (manager rerun); new headless tests 18/18 pass (manager rerun), Chrome tests pass per coder. Full Console suite (coder, scripts/test.sh): 256 files, 1 failed file — tests/chat-solo-mode.test.tsx 13 passed, 2 failed, identical with ChatMarkdown.tsx reverted to base, so a pre-existing base failure, not caused by this branch; not fixed here. Tests still failing on this branch: none of its own.
Not checked: the UI was not visually looked at on a real device (headless + Chrome/emulated probes only; no real Android/iOS, no native desktop app run). Written outside dir: /tmp/tmp.6SvYBtt48v, /tmp/tmp.Cq7JCTDyj0 (listed in outside).

## factory · review · 2026-12-22 09:18
head: 8738c84048c78af62d0bc0ee5c9b254f6d8420d4
verdict: pass
notes:
- [P2] web/console-nsh/tests/chat-solo-mode.test.tsx:196: 手机从会话返回 Solo 后，面板关闭状态未按预期保存；第 207 行 Android 返回操作同样。origin/master 独立复测一致（2 个用例失败），与本分支无关，不进 fix:。
Tests: gofmt clean; go vet ./... pass; go test ./... pass; nsh check pass; new headless chat-code-copy 18/18 pass; Chrome web/chat-code-copy 4/4 pass; full Console suite scripts/test.sh 256 files, 1 failed file (chat-solo-mode, pre-existing on master as above). Installs: nsh auto-installed nsh-extra 0.10.1, TypeScript 7.0.2 downloaded; no system installs. Checked: full diff, platform.desktop && !isMobile() invariant, 980px breakpoint both directions, desktop hover/focus preserved, copy content, 1400ms feedback, accessibility label, narrow-layout occlusion/scroll. Not checked: real phones/tablets, touch-screen laptop native desktop app in wide window (plan caveat: stays hover-only). Written outside dir: /tmp/ft331-x5NDFgzT.

## factory · 2026-12-22 10:04
Shipped: merged into `master` at `07b164cd7`, tagged `v0.3.208` and pushed. No linked issue/PR to close. Branch not deleted (`clean` not in ship actions).
