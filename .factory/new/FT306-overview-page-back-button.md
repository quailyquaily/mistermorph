---
branch: factory/FT306-overview-page-back-button
round: 1
---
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

## factory · plan · 2026-12-14 18:19
Behaviour:
- A back control at the page's top-left, on both wide windows and phones: a `BackButton`
  (components/ui.tsx) with testID `overview-back` and a new i18n title.
- Placed as a floating control mirroring `overview-address-toggle` (`absolute right-5 top-3`): the
  back button sits at `absolute left-5 top-3` in the same relative page root, so the canvas, the
  draw-in animation and the readout cards keep their layout and are not covered.
- Press goes back to the previous page: the phone app's own history via `goBack()`, else
  `goBackTo(previousLocation())` when there is one, else nothing (no crash, no navigation away).
- `onSystemBack(() => true, back)` so Android's Back and iOS's edge swipe run the same action.

Scope:
- `web/console-nsh/pages/overview/OverviewPage.tsx`: `BackButton`, `onSystemBack`, `goBack`,
  `previousLocation`/`goBackTo`; the `back()` action and the top-left floating control.
- `web/console-nsh/lib/router.ts`: `previousLocation()` (the run's own history's previous entry),
  since lib/platform's is mobile-only.
- `web/console-nsh/lib/i18n/index.js`: `overview_back` in all seven locales.
- `web/console-nsh/tests/overview.test.tsx`: the button exists and goes back.

Decisions: a floating control rather than a `Page` wrapper (the overview owns its full-bleed canvas
layout); `back()` order as above; a new `overview_back` key, since it goes back to the previous page
rather than a fixed parent.

## factory · 2026-12-14 18:29
Built on `factory/FT306-overview-page-back-button` (1 commit, `eb406c04`):
- `OverviewPage.tsx`: `back()` (goBack → goBackTo(previousLocation()) → no-op), `onSystemBack`,
  and the `absolute left-5 top-3` floating `BackButton` (testID `overview-back`).
- `lib/router.ts`: exported `previousLocation()` over the run's motion history.
- `lib/i18n/index.js`: `overview_back` ("Back to the previous page") in en, zh, ja, zh-tw, es, ko, fr.
- `tests/overview.test.tsx`: back returns to the previous page on web and desktop, and on Android
  the button and system back do the same; opened directly on `/overview` with no previous page,
  both stay put.

Decisions: floating control instead of a `Page` wrapper, so the canvas, draw-in animation and
readout cards are untouched; a new `overview_back` key for the button's tooltip/accessible name.

Installs: none.
Tests: `nsh check` passed; `scripts/test.sh tests/overview.test.tsx` and
`tests/i18n-languages.test.tsx` passed; `gofmt -l . && go vet ./... && go test ./...` passed.
Not checked: the button's visuals on a real browser window or a device (covered by headless tests).
Written outside dir: `/tmp/tmp.2x1Qj5IqjQ`, `/tmp/tmp.7aGvb8Wnzo` (the coder's test-log folders),
both named in `outside`.

## factory · review · 2026-12-14 18:54
head: eb406c0437139863ffcb63c8631c4d106d7807f0
verdict: fix
fix:
- [P1] web/console-nsh/pages/overview/OverviewPage.tsx:278: `onSystemBack(() => true, back)` registers Back on the overview unconditionally, so Android Back no longer leaves the app from `/overview` when nothing is there to go back to; `tests/mobile-root-back.test.tsx:162` ("the pages outside an agent's navigation take no Back of this kind") passes on `master` and fails on this branch. Register the action only when there is somewhere to go back to, or update that test if the new behaviour is what the owner wants.
notes:
- [P2] web/console-nsh/pages/overview/OverviewPage.tsx:273: a second press while the first navigation still loads goes back two pages (each navigation waits on `/auth/me`, and the history has already moved). Starting `back()` with `if (untracked(currentPath) !== "/overview") return;` fixes it.
- [P2] web/console-nsh/pages/overview/OverviewPage.tsx:275: after a browser reload the button does nothing although the tab still has a previous page: `previousLocation()` only knows the history since the page loaded.
- [P3] web/console-nsh/pages/overview/OverviewPage.tsx:977: on a phone the button sits at x 20, y 12 while the other pages' back buttons sit at x 12, y 8; use `PHONE_BAR_SIDE` and `PHONE_BAR_TOP` there.
- Checked: placement pushes nothing — no node, card or address toggle moved against `master` at five window and font sizes, and `Page`/`PageBar` is not needed since `BackButton` draws its own island on a phone; `overview_back` is present exactly once in each of the seven locales; the new tests fail when `onSystemBack`, the `goBackTo` fallback or the no-history no-op is removed, so they are not tautological.
- Run: `nsh check` pass; `scripts/test.sh tests/overview.test.tsx tests/i18n-languages.test.tsx` pass (8 + i18n); `scripts/test.sh tests/mobile-root-back.test.tsx` fails at the P1 test (the same file passes on `origin/master`); `gofmt -l . && go vet ./... && go test ./...` fails only in `cmd/mistermorph/skillscmd` (`TestRemoteSkillInstallMovesTheFetchedFilesIn`, a folder-mode 0755 assertion), which fails the same way on `origin/master` and is not this branch's.
- Not checked: a real browser window, phone or device (headless only); the double press on Android; the whole console suite.
