# Floating page bar

The phone's page bar becomes floating glass islands over the page: a back circle, a middle island or
a plain centred title, and the actions pill. The page scrolls on under them, as it does under the
bottom navigation's capsule, so the phone has a floating capsule at either end and no bars.

The frames are in [`floating-page-bar.html`](floating-page-bar.html): Today (the bar as it was),
Island, Plain, Top level, Solo, and a sheet of the islands' sizes. Open it from the repository, so
the profile image loads.

## Scope

Phones only, where a page bar shows today (`PageBar` and its users in `web/console-nsh`): a
conversation in Topics mode, Solo's conversation and its threads, the Settings subpages and the
panes below them, and every other page one level down with a `BackButton` (TODO, Context, Models,
Coders, Logs, Skill store, Setup, Solo's overviews and workspaces, Knowledge).

Unchanged:

- Wide windows keep the 57 pt bar: it lines up with the sidebar's head, and floating islands would
  break that line. (Solo's pill at the top right corner already floats there.)
- Top-level pages (Chat's topic list, Contacts, TODO's index) keep their large left title and no
  bar: the bottom navigation says where the reader is.

## Two forms

| Form | Middle | When |
|---|---|---|
| Island | An island holding a picture and the title, with a second line when it has something to say | What has a picture (a topic an avatar works on), or a middle that is pressed (Solo's name, which opens the mode menu) |
| Plain | The title centred on the screen, no island | Everything else: a Settings subpage, a TODO item, a topic without an avatar |

A capsule around plain text that nothing presses is decoration: the plain form has none.

## Anatomy

A row 12 pt in from the screen's sides, its top 8 pt below the top safe area. Every island is
44 pt tall, so the row reads as one bar; islands are 8 pt apart.

- **Back circle.** 44 pt round, the 16 pt arrow (`BAR_ICON_SIZE`) in `subtle`. Its accessible name
  is where it goes back to, as `BackButton`'s is today.
- **Middle island.** Takes the room between the sides. The picture is 36 pt, 3 pt in from the
  island's left end (concentric with it), 10 pt before the text; 16 pt after the text. The title is
  15 pt semibold; it fades at its end when it is too long (`FadeText`), never an ellipsis. The
  second line is 12 pt in `muted-foreground`.
  - A topic an avatar works on: its profile image, the topic's title, and the avatar's name with
    its state: "Lovelace · working" while it runs, "Lovelace · last active 21:36" when idle.
  - Solo: "Solo" at 17 pt semibold and the mode menu's caret, no picture; the island is the menu's
    trigger. It hugs its content at the left; the space between it and the pill stays empty.
  - The island is a button only where pressing it opens something that exists (Solo's mode menu).
    A topic's island is not a button until a topic details view exists; that view is not part of
    this design.
- **Plain title.** 17 pt semibold, one line, centred on the screen, not in the room the sides
  leave. Its width is the screen less twice the wider side, so it fades before that side. A side
  without a button keeps an empty 44 pt slot, so the title does not move between levels.
- **Actions pill.** `ToolbarPill` as it is: 38 pt buttons (`CircleButton` `md`), 2 pt in and 2 pt
  apart, 44 pt tall with its hairline. One item is a 44 pt circle like the back button; two are
  84 pt wide (Solo's dashboard and workspace toggles). A toggle that is on is its blue icon on
  `CIRCLE_BUTTON_ON_FILL` (blue at 12%). Nothing in the console has more than two today; a page
  that needs more raises it as a design question first (a growing pill or a ⋮ menu).

## Glass

Every island and the pill are glass, as the bottom navigation's capsule is: `card` at 78%
(`GLASS_TINT`) with a 20 pt backdrop blur (`GLASS_BLUR`), a `line-faint` hairline, and the
capsule's soft shadow (they float). Where the window draws no glass (`glassEnabled()` false:
reduced transparency, an Android without blur), they are solid `card` with the same hairline and
shadow.

## What lies behind the bar

- The page scrolls under the islands from its first row: the content starts below the row (room
  as `BarRoom` gives today, the row's height plus its top gap), and scrolled, it passes behind the
  islands, blurred.
- Island form: a fade covers the status bar only: the page's colour (`paper`), solid to 34 pt,
  gone at the islands' top. It replaces today's bar fill and its hairline. It does not reach over
  the islands, or the glass would have nothing to blur.
- Plain form: the title has no island of its own, and text passing under a bare title collides
  with it. So the fade runs full width down to the row's foot, solid there, and is gone 24 pt
  below it. The back circle is still glass, over the fade.

## Not part of this

- New actions in the pill, a topic details view, the bottom navigation, and wide windows.
