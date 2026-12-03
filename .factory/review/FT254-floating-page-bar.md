---
branch: factory/FT254-floating-page-bar
round: 1
---

## factory · plan · 2026-12-03 23:05
Behaviour: on phones where a page bar shows today, `PageBar` (and the pages with a `BackButton` in a
57pt bar) becomes a floating row of glass islands over the scrolling page: a 44pt back circle, a
middle island or a plain centred title, and the actions pill (`ToolbarPill` unchanged). Islands 44pt
tall, 12pt from the screen's sides, 8pt below the top safe area, 8pt apart. Glass = the bottom nav
capsule's look (`card` at `GLASS_TINT`, `GLASS_BLUR`, the `line-faint` hairline, the capsule's
shadow), solid `card` where `glassEnabled()` is false. The page scrolls under the row. Island form:
the fade covers the status bar only (gone at the islands' top). Plain form: the fade runs full width
to the row's foot and is gone 24pt below it. Wide windows keep the 57pt bar; top-level pages (Chat's
topic list, Contacts, TODO's index) keep the large left title and no bar.

Scope: `web/console-nsh/components/ui.tsx` (`PageBar`, `BackButton` in a bar), a new module
`web/console-nsh/components/frame/phoneBar.tsx`, the room helpers, and the pages with a phone page
bar (Chat, Settings, TODO, Context, Models, Coders, Logs, Skill store, Setup, Solo's overviews and
workspaces, Skills, Memories, Contacts' open item). Out on purpose: new pill actions, a topic details
view, the bottom navigation, wide windows.

Decisions: the island/row/glass looks live in one module the pages share; the room helpers keep the
page's room for the row; the middle island's second line and avatar come from the controllers/signals
already present; where no avatar exists the plain form is used; Solo's island is the mode menu
trigger, reusing `ChatModeMenu`. Checking: `nsh check`; `scripts/test.sh`; keep the bar-room, glass
and back-button tests passing and update the ones whose geometry changed on purpose.

## factory · 2026-12-03 23:55
Built on `factory/FT254-floating-page-bar`, commits 24d28886 then d2873b4c. Pushed.

What was built:
- `web/console-nsh/components/frame/phoneBar.tsx` (new): the row, the middle island, the glass look,
  the two fades, and the room helpers the pages share.
- `PageBar`/`Page` take `back`, `island` and `phoneActions`; a phone bar with a way back or an island
  is drawn as the row; wide windows keep the 57pt bar. `BackButton` is the 44pt back circle on glass
  on phones; `ToolbarPill` takes `glass`.
- Chat: a topic an avatar works on gets the island (36pt picture, title, "<name> · working" / "·
  last active HH:MM"); a topic without one gets the plain centred title; Solo's island ("Solo" + the
  caret) is the mode menu's trigger via `ChatModeMenu`.
- The row on Settings subpages and the Credits panes, TODO, Context, Models, Coders, Logs, the skill
  store, Setup, Solo's overviews and workspaces, and the open item in Skills, Memories and Contacts.
- The plain form's own fade: `paper` solid to the row's foot, gone 24pt below (the owner's amended
  wording, commit d2873b4c). The island form's fade stays the 8pt above the islands.
- Two new strings in all seven language tables.
- Tests: new `tests/phone-page-bar.test.tsx`; `mobile-back-button` (and its fixture), `glass-surfaces`
  (and its fixture) and `ui-components` updated on purpose.

Decisions taken:
- A phone bar floats only when it has a way back or an island; a top-level page that uses `PageBar`
  without one keeps the 57pt bar with its left title; a conversation's bar always floats.
- "Working" means a task is running in the topic; waiting for an answer or approval shows "last active".
- A TODO job shows no title in the bar (its title is right below); the job's enabled switch sits in a
  glass capsule at the row's end. In Topics mode the workspace toggle is now a one-item glass pill.
- Islands use a 1pt `line-faint` border, as `ToolbarPill` does, so every island is exactly 44pt.
- Every bar without a middle island counts as the plain form, including ones with an empty title (a
  TODO job, Setup's re-entry bar).

Installs: none.

Test result: `nsh check` clean; `gofmt`, `go vet ./...`, `go test ./...` pass. `scripts/test.sh`:
224 files, 1 failed — `tests/todo-calendar.test.tsx` (6 of 10). It fails the same way on `origin/master`
on this host (a time-zone dependent failure), so it is not from this item; recorded here.

Not checked: Android and iOS devices (the islands' blur on Android and the look under a real status
bar are unverified); the desktop app at phone width, the dark theme and font size level 5 at 320pt;
and Setup's re-entry bar, TODO, Logs, Context, Models, Coders, the skill store and the Solo overviews
and Knowledge pages were covered by the suite only, not by screenshots.

One remaining difference from `design/floating-page-bar.md`: the island form's status-bar fade is the
8pt from the page's top to the islands' top, not "solid to 34pt" (the app frame keeps every page below
the status bar and clips there; the owner's amended wording keeps this form's fade as the status bar
only). Phone-width screenshots (390×844, headless Chrome) otherwise matched the spec's sizes, colours
and spacing.
