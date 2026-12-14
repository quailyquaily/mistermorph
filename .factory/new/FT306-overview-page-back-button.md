# Back button at the top-left of the overview page

## lyric · 2026-12-14 18:07
The overview page (`/overview`, the agent map) has no page header at all: a bare
`<View testID="overview-page">` with a Scroll inside. Add a back button at its
top-left so the reader can go back to where they came from.

## scope
- web/console-nsh/pages/overview/OverviewPage.tsx — add a back control at the
  top-left of the page, reusing the shared `BackButton` (components/ui.tsx) the
  way the other pages do it (see ContextPage.tsx:449-461: phone -> the bar's
  `back` slot, desktop -> `leading`). The overview's canvas, draw-in animation
  and readout cards must not shift or overlap because of it.
- Behaviour: press goes back to the previous page — the same back semantics as
  the other pages (`goBack`/`previousLocation`/`goBackTo` from lib/platform),
  and wire `onSystemBack` like CodersPage/ModelsPage do. When there is no
  previous page, the press does nothing (no crash, no navigation away).
- web/console-nsh/lib/i18n/index.js — add a key for the button's tooltip and
  accessible name (where it goes back to), in all seven locales (en, zh, ja,
  zh-tw, es, ko, fr).

## acceptance
- A back button is visible at the top-left of the overview page on both desktop
  and phone, styled like the BackButton on the other pages.
- Pressing it goes back to the previous page; with no previous page it stays on
  the overview. Android back / iOS swipe do the same (onSystemBack).
- The overview layout, the draw-in animation and the readout cards render as
  before, with the button not covering them.
- The button has a stable testID and a test covers: it exists on the overview,
  and pressing it navigates back.
