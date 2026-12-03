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
