# The phone's "Jump to latest"

On a phone-sized Console a topic's conversation has one floating round button, at the right over its
footer, which goes back to the newest message (FT216). `web/console-nsh/components/chat/historyJump.ts`
decides when it shows, `JumpToLatest.tsx` draws it, `ChatHistoryList.tsx` tells it what the reader
does, and `pages/chat/ChatPage.tsx` (`ChatMain`) wires them. Wide windows have none of it.

## When it shows

Both, always:

1. **Far:** the distance left to the end, `D`, is more than two usable screens (`D > 2 * H`,
   strictly), with `H > 0`.
2. **On the way back:** the reader scrolled towards newer messages, 8 points net
   (`JUMP_DEADBAND`), while far.

It stays visible across pauses and hides as soon as the reader scrolls 8 points net upward or reaches `D <= 2 * H`; once hidden, only another 8-point downward scroll while far brings it back. Scrolling up, opening a conversation, restoring a scroll position, switching topics or agents, loading, returning to the topic list, sliding a pane out, or widening to the desktop layout all start with the button hidden.

## Geometry

In the list's own logical points, as its `onScroll` reports them:

| | Is | Not taken off again |
| --- | --- | --- |
| list height | `event.size.height`, the `List`'s box | the keyboard, the safe areas, the bottom navigation's room and the window's bars are outside the box already (the frame's insets, `MobileBarSpacer`) |
| top cover | `barInset()`: the glass bar the history runs on under (57), 0 where the bar is solid | the list's top padding (`topInset`) is content, not a cover |
| foot cover | `composerRoom()`: the measured float over the foot (composer, job toolbar or read-only note, its 24pt fade, an error strip) | |
| `H` | list height - top cover - foot cover | |
| `D` | `max(0, contentSize.height - offset.y - size.height)` | the content ends with the foot cover (`endInset`) and 20pt, so `D` is 0 where the newest message rests clear of the footer; past the end (a bounce) it is 0 |

`onScroll` reports only scroll offsets. Geometry changes that do not fire `onScroll` are tracked separately—and can only hide the button:
- the list's `onLayout` (keyboard, rotation, browser bars, safe areas);
- the covers' own signals (composer growth, attachments, font size);
- while the button is visible, row or message updates, measuring the list's end from its zero-height `footer` marker (the 20pt gap before it replaces the former end padding so total content height stays unchanged).

The button's box is 44pt square with its bottom edge on the float's measured top, in the composer's
column; its 38pt face ends on the column's gutter, at the composer's right edge. It is laid out
over the list and the float, outside both, so it moves neither.

## Whose scrolling it is

An offset that moved proves nothing: the list keeps its place as rows are measured, follows its end,
and is scrolled by the page. nsh says whose input scrolls a scroll view, and only that counts:

| Input | From nsh | Counts until |
| --- | --- | --- |
| finger, pen, scroll bar thumb | `onScrollDragStart` of this list | `onScrollDragEnd` |
| the fling after it | `onMomentumStart`, after a drag that counted | `onMomentumEnd` / `onScrollEnd` |
| wheel, touchpad | `onWheel` (observed; the list still scrolls), up or down only | `onScrollEnd`, a second at most; its own way only |
| keys | `onKeyDown` from the focus in the list: arrows, Page Up/Down, Space, Home, End | as a wheel |

- A nested scroller (a wide table, code, a terminal) reports its own drags; typing, the page and the
  side panels are not the list's events. A wheel a nested scroller takes moves no list, and counts
  for nothing.
- The event that ends an input names the offset it ended at: the throttled `onScroll` that comes
  after counts up to there.
- The page's own scrolls (`stickToBottom`, a restore, following) first end what is under way:
  nothing counts again before a new input.
- Content, height or a cover changed since the last report: that report only moves the base the next
  one is measured from, and so does one within 100 ms after it, where the list's correction of the
  offset may come on its own. A bounce counts as its end.

With the button possible the list reports every frame (it must hide at the line, and a streaming
reply leaves frames between its updates to measure). What the list did with its reports before
(following, the remembered place, `setHistoryScroll`) still runs at most every 100 ms and at rest.

## Press

It hides first, then the list follows its end and the page goes there by its own path
(`chatController` `scrollHistoryToBottom`: a glide within 1.5 screens, a jump from farther, always a
jump with reduced motion). Nothing is sent or fetched, and the draft, the selection, the focus and
the keyboard stay. Pressed while it has the keyboard's focus, the focus goes to the list, which is a
stop of Tab only while it holds it. In a browser the mouse press and click that follow a tap are stopped
(`host.js` `watchQuietTaps`): the button is gone by then, and they would reach what is under it and
take the focus from the message field.

## Look and access

The face fades in 150 ms (at once with reduced motion) and takes no press, focus or screen reader
ever. The press target, a button named "Jump to latest" (zh, ja), exists only while it shows: from
the moment it hides there is nothing to press, focus or read, though the face still fades.

## Checked

- `tests/chat-jump-latest.test.tsx`: the rules; the real list and button
  (`fixtures/chat-jump-latest-app.tsx`); the real page, over each footer. `chat-scroll-anchor`,
  `scroll-memory-pages` and `chat-history-older` hold what must not change.
- Chrome, the built web Console at 320 to 844 points, light and dark: touch drags and a fling,
  wheel, Tab/Enter and scrolling keys, the line at `2 * H`, the fade frame by frame, hits through
  the fading face, a focused field through a tap, a lower window in place of the keyboard, the
  composer growing, font size 5.
- Not seen on a device: Android's and iOS's own keyboard, safe areas, fling and screen readers. Chrome's
  safe-area emulation did not reach the page; the phone app's insets are in the headless run only.

Limits: Android and iOS deliver no wheel to a view (a mouse's wheel there does not arm it). A key
that scrolls the list by the pointer over it, with the focus elsewhere, is not reported to it and
does not count, nor does the part of a nested scroller's drag a browser passes on to the list.
