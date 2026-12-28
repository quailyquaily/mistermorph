---
branch: factory/FT383-chat-mode-capsule-trigger-hover-keeps-fill
round: 1
---
# Console chat mode switcher: the capsule trigger keeps its fill on hover, press and while open

## lyric · 2026-12-28 14:58

Owner, in their words:

> 「Morph Solo mode 的切换器，hover 上去会变成透明，不符合胶囊设计的行为吧？」
>
> 「加到 new/」

## Current behaviour (read on `origin/master` `5064aa0a0`, not reproduced in a browser)

The switcher is the chat mode menu's trigger, `ModeCapsuleTrigger` in
`web/console-nsh/components/chat/ChatModeMenu.tsx` (lines 195-220): a 44pt
icon-only capsule (the mode's icon and a rotating caret) that opens the two
mode cards. It is mounted in three places:

- `pages/chat/ChatPage.tsx:1000`: Solo's conversation on a wide window, an
  island at the page's top left, over the scrolling conversation.
- `pages/chat/TopicSidebar.tsx:615`: the topic sidebar's title.
- `pages/chat/ChatPage.tsx:733`: the phone's glass bar (`glass`).

Its box is `capsuleClass()` (`components/capsuleLook.ts:35-37`):
`rounded-full border border-line-faint` with `bg-card` (or the glass fill
`bg-card/78` on a phone). The trigger then puts the hover fill on that same
box (`ChatModeMenu.tsx:199-201`):

```
${capsuleClass(props.glass)} transition-colors duration-[180ms] hover:bg-hover active:bg-press ${props.open() ? "bg-hover" : ""}
```

`hover` and `press` are translucent overlay colours meant to lie over a
surface (`theme.json`: `hover` `#39587b12` light / `#ffffff0f` dark, `press`
`#0000000d` / `#ffffff14`), while `card` is opaque (`#fcfcff` / `#151c27`).
As a `background-color` on the capsule itself they replace the fill, so the
capsule goes about 93% transparent:

- on hover,
- while pressed,
- and for as long as the menu is open (`props.open()` keeps `bg-hover`).

On the wide Solo page the conversation shows through the island. On a phone
the glass capsule loses its `bg-card/78` tint while pressed and while the
sheet is open.

This came in with `30855c53f` (2026-12-25, "feat(console): unify capsule
controls, focus halo, and showcase plugin UI"), which replaced the bare
`MenuIconTrigger` with the new capsule and kept a bare button's hover
classes (`circleButtonClass`'s plain look, `components/ui.tsx:705-706`). The
comment at `ChatPage.tsx:994-996` says the island matches the toolbar pill
(`bg-card`, no shadow), so the transparency is not intended.

## How the other capsules do it

The capsule's own fill never changes; the hover colour lies on something
inside it:

- `ToolbarPill`, `HeadTabs`, `CapsuleBar`: the container is `capsuleClass`
  with no hover rule; the 38pt round buttons inside take `hover:bg-hover
  active:bg-press` (`shared/ToolbarPill.tsx:31,60,87`,
  `shared/HeadTabs.tsx:136`, `shared/CapsuleBar.tsx:432`).
- `JumpToLatest`, the closest case (one pressable capsule): the face keeps
  `capsuleClass(true)` (`chat/JumpToLatest.tsx:42`), and a separate
  absolutely placed layer takes `group-hover:bg-hover group-active:bg-press
  group-focus-visible:border-blue` (`:76`).

## Required behaviour

- The trigger's capsule keeps its fill (`bg-card`, or the glass fill and blur
  on a phone) in every state: at rest, hovered, pressed, and while its menu
  or sheet is open.
- Hover, press and open still show: the capsule gets slightly deeper, as the
  overlay colour over the unchanged fill. Open reads as the hover look, as
  today's intent.
- The trigger shows keyboard focus (today it has no `focus-visible` look at
  all), in the way `JumpToLatest` does.
- Nothing else about the trigger changes: its size, hairline, icons, caret
  rotation, tooltip, test ids, and the popover and sheet it opens.

Concretely, in `ModeCapsuleTrigger` only, following `JumpToLatest.tsx:71-76`:
take `hover:bg-hover active:bg-press` and the open-state `bg-hover` off the
capsule's class, make the capsule `group relative`, and add inside it one
`absolute inset-0 rounded-full` layer with `pointerEvents: "none"` and the
colour transition, carrying `group-hover:bg-hover group-active:bg-press`,
`bg-hover` while open, and the focus ring. No new theme token, and no change
to `capsuleClass`.

Out of scope: `components/chat/ChatWorkerRoster.tsx:105` has the same shape
(`bg-card ... hover:bg-hover` on one box) and likely the same fault; leave it
unless the fix is the identical one-line pattern, and say so in the build
note either way.

## Acceptance

- Wide Solo page, conversation scrolled under the island, light and dark
  themes: hovering the trigger does not let the conversation show through;
  the capsule is the card's colour, slightly deeper.
- Pressed, and with the popover open: the same; after closing, the capsule
  returns to its resting look.
- Keyboard: tabbing to the trigger shows a visible focus look; Enter/Space
  still opens the menu, and Up/Down/Enter in it work as today.
- Phone glass bar: while pressed and while the sheet is open the capsule
  keeps its glass tint and blur; no hover look is left behind after a touch.
- Topic sidebar title and the mode cards (popover, sheet, Settings, Setup)
  look as they did.
- A test pins it: the capsule's class always holds its fill (`bg-card`, or
  the glass fill when `glass`) and never `hover:bg-hover`, `active:bg-press`
  or a bare `bg-hover`, at rest and while open; the overlay layer holds the
  hover, press and open classes. Existing `tests/chat-solo-list.test.tsx` and
  `tests/chat-solo-mode.test.tsx` pass unchanged (they assert only the
  trigger's presence and icon today).
- `nsh check` and `web/console-nsh/scripts/test.sh` pass. No server, config
  or Go change. The look itself needs a person's eyes in a running Console;
  the build note should say whether anybody looked.

## factory · plan · 2026-12-28 18:20

Behaviour: ModeCapsuleTrigger capsule keeps bg-card (or glass bg-card/78 + blur) at rest, hover, press, open. Hover/press/open show as translucent overlay over unchanged fill. Keyboard focus-visible shows. Size/hairline/icons/caret/tooltip/testids/popover/sheet unchanged. Err/empty: glass and non-glass both keep fill.

Design: Only ModeCapsuleTrigger in web/console-nsh/components/chat/ChatModeMenu.tsx changes, following JumpToLatest.tsx:71-76. Take hover:bg-hover active:bg-press and open bg-hover off capsule box; make capsule `group relative`; insert one absolute inset-0 rounded-full pointerEvents:none overlay layer with colour transition, group-hover:bg-hover group-active:bg-press, bg-hover while open, and focus ring (group-focus-visible... pattern from JumpToLatest). Capsule fill from capsuleClass(props.glass) unchanged. No new theme token, no capsuleClass change. Overlay must not intercept presses; icons stay above? Ensure overlay is behind icons (render first) or pointerEvents none suffices and visual stacking correct.

Scope: ChatModeMenu.tsx only, plus a pinning test. Out of scope: ChatWorkerRoster.tsx:105 same shape — leave unless identical one-line pattern, and say so in build note. No server/config/Go changes.

Decisions: Focus look follows JumpToLatest (border-blue via group-focus-visible) — verify exact classes used in codebase for a capsule trigger that is itself the button. Note parent is the pressable; ModeCapsuleTrigger is inner View, so group must be on a container that is inside/around the button so group-hover/focus-visible trigger. Check how ChatModeMenu mounts trigger.

Checking: New test pins capsule class always holds fill and never hover:bg-hover/active:bg-press/bare bg-hover at rest and open; overlay holds hover/press/open classes. Existing tests/chat-solo-list.test.tsx and chat-solo-mode.test.tsx pass. nsh check, web/console-nsh/scripts/test.sh, and go test command from factory.toml. UI look not checked in browser — say so.

## factory · 2026-12-28 18:27
Built on `factory/FT383-chat-mode-capsule-trigger-hover-keeps-fill` (78cf63811), pushed.

Changed: `ModeCapsuleTrigger` in `web/console-nsh/components/chat/ChatModeMenu.tsx` — the capsule box now always carries `capsuleClass(glass)` (`bg-card`, or the glass fill) with `relative`, and one `absolute inset-0 rounded-full` wash layer under the icons (`pointerEvents: "none"`, `accessibilityElementsHidden`, testID `<id>-wash.rest|open`) carries `group-hover:bg-hover group-active:bg-press`, `bg-hover` while open, and `group-focus-visible:border-blue` with `border-2 border-transparent`. The two trigger views (popover and sheet) carry `group` (`MODE_TRIGGER_CLASS`), so the wash answers to the view that is hovered, pressed and focused, as in `JumpToLatest`. `modeCapsuleLook(glass, open)` returns `{box, wash}` so the test can pin it headlessly. No new theme token, no `capsuleClass` change; size, hairline, icons, caret, tooltip, test ids and the popover/sheet it opens are unchanged.

Decisions: focus look follows `JumpToLatest` (`border-2 border-transparent group-focus-visible:border-blue` inside the pill) — the capsule had no focus-visible look before. Out-of-scope `ChatWorkerRoster.tsx:105` left unchanged (not the identical pattern: it has no open state or focus requirement here); noted per the item.

Tests: new `web/console-nsh/tests/chat-mode-capsule.test.tsx` (3 tests) pins the box fill and the wash classes at rest/open, glass and not, and that the wash renders under the icons and flips to open on press, desktop and phone width. `nsh check` clean; `web/console-nsh/scripts/test.sh` 275 files, 0 failed; factory test `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed. Existing solo tests pass unchanged (in the full run).

Not checked: nobody looked at the UI in a running Console — hover/press/open/focus appearance in light and dark still needs a person's eyes.

## factory · review · 2026-12-28 18:33
head: 78cf63811439d36074a5f4efaca514d6b444a388
verdict: pass
notes:
- [P3] web/console-nsh/tests/chat-mode-capsule.test.tsx:52: the test pins the MODE_TRIGGER_CLASS constant rather than the rendered trigger views; if a future change drops the constant from a mounted trigger view, the test could still pass while group-hover/group-press/group-focus-visible stop responding. The three mount sites must keep the actual interactive view carrying `group`.

## factory · 2026-12-28 22:45
Merged FT383 into master as 9dcee8b2983ab168ffedbab58edbc21fece783f9, tagged v0.3.224, and verified the push to origin (master head 9dcee8b2983ab168ffedbab58edbc21fece783f9). No linked issues or pull requests to close. The feature branch was retained.

The merge was clean. nsh check passed and scripts/test.sh passed the 8 test files that touch the chat mode menu, including tests/chat-mode-capsule.test.tsx.

On the merged tree with all six items of this ship, gofmt was clean, go vet passed and go test ./... passed (186 packages). Console nsh check passed and scripts/test.sh passed all 275 files (tests/local-cache.test.tsx on its second run by itself).
