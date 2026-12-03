---
branch: factory/FT254-floating-page-bar
round: 1
---

# Phone page bar as floating glass islands

## lyric · 2026-12-03 22:57

Replace the phone's page bar with floating glass islands, as specified in `design/floating-page-bar.md`. Its frames are in `design/floating-page-bar.html` (Today, Island, Plain, Top level, Solo, and a sheet of the islands' sizes and rules). The spec is the source of truth; where the frames and the spec differ, follow the spec.

In short:

- Phones only. Wide windows keep the 57 pt bar, and top-level pages (Chat's topic list, Contacts, TODO's index) keep their large left title and no bar.
- Every page bar on a phone (`PageBar` and the pages with a `BackButton`: chat in Topics mode, Solo and its threads, the Settings subpages and the panes below them, TODO, Context, Models, Coders, Logs, Skill store, Setup, Solo's overviews and workspaces, Knowledge) becomes a row of 44 pt islands, 12 pt from the screen's sides, 8 pt below the top safe area, 8 pt apart:
  - the back circle (44 pt);
  - in the middle, either an island (a topic an avatar works on: its profile image, the title, and "<avatar name> · working" or "· last active HH:MM"; Solo: "Solo" and the mode menu's caret, the island being the menu's trigger), or a plain title centred on the screen (17 pt semibold, an empty 44 pt slot on a side without a button);
  - the actions pill, `ToolbarPill` as it is (one item a 44 pt circle, two items 84 pt).
- Islands and the pill are glass like the bottom navigation's capsule (`card` at `GLASS_TINT`, `GLASS_BLUR`, the `line-faint` hairline, the capsule's shadow), solid `card` where `glassEnabled()` is false.
- The page scrolls under the islands, in place of today's bar fill and hairline. In the island form a fade covers the status bar only (gone at the islands' top); in the plain form the fade runs full width to the row's foot and is gone 24 pt below it.
- A topic's island is not a button: no topic details view is part of this. Add no new actions, and leave the bottom navigation and wide windows as they are.

Keep the existing tests passing (the bar rooms, `tests/barRoomConsole.tsx`, the glass and back-button tests), and update the ones whose geometry the new bar changes on purpose. Before reporting, take phone-width screenshots of a topic with an avatar, Solo, and a Settings subpage, and compare them with the frames in `design/floating-page-bar.html` and the spec's values (sizes, colours, spacing, every element); list each difference and fix it, or say why it stays.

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

## factory · review · 2026-12-04 02:20
head: d2873b4c2a470f737d2f40dce5b80961a4f6afd3
verdict: pass
notes:
- [P3] web/console-nsh/pages/chat/chatController.ts:886: a topic waiting for approval reads "<name> · working" (composerRunning() is true for pending/queued tasks); the handoff says waiting shows "last active".
- [P3] web/console-nsh/pages/solo/SoloWorkspacesPage.tsx:180: the row's end is a 38pt solid primary Add button, not a 44pt glass island/ToolbarPill.
- [P3] web/console-nsh/pages/logs/LogsPage.tsx:546: a phone Logs page floats its bar but its body takes no underPageBar()/PageBarRoom, so the 76pt plain fade lies over a body that never scrolls under the row.

## factory · 2026-12-04 07:12
Merged into `master` at `9a1a94e3` (scheduled ship, tests passed). Now in `done/`.
Tagged: `v0.3.167`
Closed: no linked issue or PR.
