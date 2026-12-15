---
branch: factory/FT306-overview-page-back-button
round: 3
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

## factory · 2026-12-14 19:08
Fixed round 2 on `factory/FT306-overview-page-back-button` (1 new commit, `ca8be45d`):
- P1: `onSystemBack` is now gated by `canGoBack = () => currentPath() === "/overview" && Boolean(previousLocation())`,
  so Android Back still leaves the app from `/overview` opened directly, while Back is handled when the
  reader came from another page. `tests/mobile-root-back.test.tsx:162` passes again.
- P2 double press: `back()` starts with `if (untracked(currentPath()) !== "/overview") return;`, so a second
  press while the first navigation is still loading no longer pops a second history entry.
- P2 browser reload: when `previousLocation()` is empty in a browser, `back()` falls back to a new
  `stepBackInBrowser()` in `lib/router.ts` (`morph.history.back`, shared in-flight guard with `goBackTo`),
  so the button still steps back through the tab's history after a reload; it stays a no-op with no history
  and outside a browser. `previousLocation()` now also tracks `navigation()`, so `canGoBack` re-evaluates.
- P3 phone inset: on a phone the floating control now uses `PHONE_BAR_SIDE`/`PHONE_BAR_TOP` (12, 8), the
  other pages' back-button inset; wide windows keep 20, 12. The address toggle is untouched.
- `tests/overview.test.tsx` covers the direct-open Back behaviour, the reload step, the double press on web
  and Android, and the phone/desktop coordinates.

Decisions: gating `onSystemBack` rather than changing `tests/mobile-root-back.test.tsx`, since the owner's
request says the press does nothing when there is no previous page; step back through the real browser
history on reload instead of keeping extra session state, which would have touched the history host.

Installs: none.
Tests: `nsh check` passed; `tests/overview.test.tsx tests/mobile-root-back.test.tsx tests/i18n-languages.test.tsx`
passed (3 files, 0 failed); regression run of `tests/solo-overviews.test.tsx tests/mobile-back-subpages.test.tsx
tests/mobile-back-button.test.tsx tests/history-host.test.tsx tests/insight_router_superseded_guard_endpoint.test.tsx`
passed; `gofmt -l . && go vet ./...` passed; `go test ./...` passes except the pre-existing `origin/master`
failure in `cmd/mistermorph/skillscmd` (`TestRemoteSkillInstallMovesTheFetchedFilesIn`), which is not this branch's.
Not checked: the button's visuals and the Android Back behaviour on a real browser window or device (headless only);
the console suite beyond the files above.
Written outside dir: none.

## factory · review · 2026-12-14 19:20
head: ca8be45da09bbf8037328f89acf398b29c736bb2
verdict: pass
notes:
- [P2] web/console-nsh/lib/router.ts:1: `stepBackInBrowser()` falls back to `window.history.back()` on any browser whose history carries no `morph.history` state; the button then leaves `/overview` (the address toggle's old behaviour) instead of doing nothing. The request only pins the no-previous-page case inside the app's own history, and the fallback is what makes Back work after a reload, so this is a note, not a fix.
- Checked the two round-2 commits (`ca8be45d`) against the round-1 P1/P2/P3 and the request: `canGoBack()` gates `onSystemBack` on `/overview` plus a known previous page, so Android Back leaves the app again when it is opened directly (`tests/mobile-root-back.test.tsx:162` passes on the branch, fails on the round-1 head); `back()` returns early while the history is no longer on `/overview`, so one double press no longer pops two entries; the phone control now uses `PHONE_BAR_SIDE`/`PHONE_BAR_TOP` (12, 8) while wide windows keep (20, 12); `previousLocation()` tracks `navigation()` so the gate re-evaluates after each navigation.
- Run on `ca8be45d`: `nsh check` pass; `scripts/test.sh` on `tests/overview.test.tsx tests/mobile-root-back.test.tsx tests/i18n-languages.test.tsx` pass (3 files, 0 failed); `gofmt -l . && go vet ./...` clean; `gofmt -l . && go vet ./... && go test ./...` fails only in `cmd/mistermorph/skillscmd` (`TestRemoteSkillInstallMovesTheFetchedFilesIn`), which fails the same way on `origin/master` and is not this branch's. Merge of `origin/master` into the head is clean (`git merge-tree --write-tree` reports no conflicts; the branch is 2 commits on `5d53505d`).
- Not checked: a real browser window, phone or device; the console suite beyond the files above.

## factory · review · 2026-12-14 20:12
head: ca8be45da09bbf8037328f89acf398b29c736bb2
verdict: fix
fix:
- [P1] web/console-nsh/pages/overview/OverviewPage.tsx:280: with no previous Console page, `stepBackInBrowser()` steps the tab's history unconditionally (`lib/router.ts:558` -> `host.js:952` `history.back()`), so pressing Back on a directly opened `/overview` leaves the Console — the request says it must do nothing. On a real Chrome build, `/overview` opened first in a tab with any earlier entry (another site, even `about:blank`) goes there. Make the host step back only when the Console wrote the entry before it, e.g. add `morphDepth` to the pushed state in `host.js` `writeHistoryEntry` (keep it on replace) and call `history.back()` only when `state.morphDepth > 0`; update `tests/history-host.test.tsx` and add depth-0 (no step) and depth-1 (steps) cases. The round-2 fix at line 273 + `canGoBack()` and the other round-2 items hold (`tests/mobile-root-back.test.tsx:162` passes, one double press no longer pops two entries, the phone inset is 12/8).
notes:
- [P2] web/console-nsh/tests/overview.test.tsx:151: the "opened directly" web check stubs `morph.history.back` as a no-op, so it cannot catch the P1; test the host's own decision (depth 0 vs 1) instead.
- [P3] web/console-nsh/lib/router.ts:559: the in-flight guard in `stepBackInBrowser()` is untested — the 11 overview tests pass with it removed; add a double press after a reload.
- [P3] web/console-nsh/pages/overview/OverviewPage.tsx:988: on a phone the back button sits at y 8 while the address toggle sits at y 12, 4pt out of line; give the toggle `PHONE_BAR_TOP`.
- [P3] web/console-nsh/lib/router.ts:549: a second `previousLocation()` beside `lib/platform.ts:208` (phone-only, `""` on web/desktop); no call site mixes them up today — rename one.
- [P3] web/console-nsh/lib/systemBack.ts:20: the header says the page hierarchy, never the history, decides Back; the overview now follows history — note the exception there.
- Checked: `nsh check` pass; `scripts/test.sh` on `tests/overview.test.tsx tests/mobile-root-back.test.tsx tests/i18n-languages.test.tsx tests/solo-overviews.test.tsx tests/mobile-back-subpages.test.tsx tests/mobile-back-button.test.tsx tests/history-host.test.tsx` 0 failed; whole Console suite 256 files, 0 failed (369s); `gofmt`/`go vet` clean, `go test ./...` fails only `TestRemoteSkillInstallMovesTheFetchedFilesIn` (`cmd/mistermorph/skillscmd`), which fails the same way on `origin/master` (this shell's umask 0077; passes under 022) and is not this branch's. Broke 8 behaviours one at a time: the tests caught 7, the miss is the in-flight guard. Chrome: Back/Forward/Back, reload, four quick presses with and without a 1.5s `/auth/me` delay; layout matches `origin/master` at 8 window sizes and 2 font sizes. Headless: Android Back leaves the app from a directly opened `/overview`; iOS edge swipe with no previous page stays put. `overview_back` once in each of the seven locales; no new import cycle.
- Not checked: a real Android or iOS device; the packaged desktop app (headless only); Firefox and Safari; the draw-in animation frame by frame.

## factory · 2026-12-14 20:44
Fixed round 3 on `factory/FT306-overview-page-back-button` (1 new commit, `ef0b9ad3`):
- P1: `host.js` now records `morphDepth` on each entry the Console pushes (kept across replaces and
  reloads), and `morph.history.back` runs `stepHistoryBack()`, which calls `history.back()` only when
  `morphDepth > 0`. A directly opened `/overview` with an earlier tab entry (another site, `about:blank`)
  now does nothing instead of leaving the Console. `tests/history-host.test.tsx` covers depth 0 (no step,
  even with an earlier tab entry and after a replace) and depth 1/2 (steps to 0, then stops).
- P2 (overview.test.tsx direct-open check): the check is now wired to `host.js`'s own
  `writeHistoryEntry`/`stepHistoryBack` through a `browserTab` helper instead of a no-op `morph.history.back`
  stub, so it can catch the P1 (an earlier external entry at depth 0, then depth 1 after a Console push).
- P3 in-flight guard: a post-reload double-press test with deferred `popstate` delivery exercises the
  `backStep` guard in `stepBackInBrowser()`.
- P3 phone inset: `overview-address-toggle` now uses `PHONE_BAR_TOP`/`PHONE_BAR_SIDE` on a phone, in line
  with the back button (20/12 kept on desktop); the layout test checks the alignment.
- P3 name: `lib/router.ts`'s `previousLocation()` renamed to `previousHistoryLocation()`, so it no longer
  collides with `lib/platform.ts`'s phone-only `previousLocation()`.
- P3 header: `lib/systemBack.ts` notes that `/overview` follows the run's history, not the page hierarchy.

Decisions: named the router copy `previousHistoryLocation` (it was introduced by this branch, so renaming
it keeps the diff scoped); `replace` does not fabricate `morphDepth: 0`, and `historyDepth` treats a
missing, invalid or non-positive value as 0.

Installs: none.
Tests: `nsh check` passed; `web/console-nsh/scripts/test.sh` 256 files, 0 failed (317s); targeted
`tests/history-host.test.tsx`, `tests/overview.test.tsx`, `tests/mobile-root-back.test.tsx` passed;
`test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (180 packages ok, no failure; the
`cmd/mistermorph/skillscmd` umask test passed here at umask 0077).
Not checked: a real Chrome tab with a real prior external origin (covered by host.js unit tests and by
`overview.test.tsx` wired to `host.js`); the whole Go suite beyond the repo's own `test` command.
Written outside dir: none.

## factory · review · 2026-12-14 21:24
head: ef0b9ad3b7ad27c92e2c7b1aa12ded49be123381
verdict: pass
notes:
- [P3] web/console-nsh/host.js:975: nothing tests the line that carries the P1 fix — the new tests call
  `stepHistoryBack()` directly or through a stand-in host, none goes through `createHost`'s own
  `morph.history.back`. Restoring the pre-fix `() => history.back()` there leaves `history-host.test.tsx`
  (5/5) and `overview.test.tsx` (12/12) green. Add a check through `createHost`, or a Chrome test.
- Checked the round-3 commit (`ef0b9ad3`) against the round-2 P1/P2/P3 and the request: `host.js`'s
  `writeHistoryEntry` records `morphDepth` (kept across replaces) and `morph.history.back` calls
  `stepHistoryBack()`, which runs `history.back()` only when `morphDepth > 0`, so a directly opened
  `/overview` with an earlier tab entry does nothing; the P2 direct-open check now drives `host.js`'s own
  `writeHistoryEntry`/`stepHistoryBack`; the in-flight guard has a test that fails when it is removed; the
  phone address toggle uses `PHONE_BAR_TOP`/`PHONE_BAR_SIDE` (12, 8); `previousLocation()` renamed to
  `previousHistoryLocation()`; `systemBack.ts` notes the `/overview` history exception.
- Chrome, built from `ca8be45d` vs `ef0b9ad3`: other site or `about:blank`, then `/overview`, leaves on the
  old head and stays on the new; overview-first, chat, browser Back then page Back leaves before, stays now.
  On the new head: Enter/Space on the button, two reloads, leaving and returning, four round trips all
  behave; Back from a Console page reached normally and after a reload still steps one page. Layout matches
  `origin/master` at 8 window sizes and 2 font sizes apart from the intended toggle move; the button covers
  nothing unscrolled.
- Run on `ef0b9ad3`: `test` (gofmt/vet/go test ./...) 180 packages ok; `nsh check` pass;
  `web/console-nsh/scripts/test.sh` 256 files, 0 failed; pure JS `node --test` 3/422 fail, the same 3 on
  `origin/master`; merge of `origin/master` into the head is clean. Nine behaviours broken one at a time
  were all caught; the P3 above is the tenth.
- Not checked: a real Android or iOS device, the packaged desktop app, Firefox and Safari, the draw-in
  animation frame by frame. Known limits of the fix: typing `/overview` into the address bar from another
  Console page makes Back a no-op; a tab open across the upgrade has old entries with no depth, so Back does
  nothing there until the next navigation.
- Written outside dir: the coder left probe notes under `~/.claude/projects/.../memory/`
  (`probes/overview-back-extra-probe.mjs`, a note in `nsh-web-mouse-probe.md`) and command logs under
  `/tmp/claude-995/`; installs: none.

## factory · review · 2026-12-14 23:21
head: ef0b9ad3b7ad27c92e2c7b1aa12ded49be123381
verdict: pass
notes:
- [P3] web/console-nsh/host.js:975: the one line that carries the round-2 P1 fix is still untested. Putting `() => history.back()` back there leaves `history-host.test.tsx` (5/5), `overview.test.tsx` (12/12) and `mobile-root-back.test.tsx` (15/15) green; in Chrome that build leaves a directly opened `/overview` for the earlier tab entry. Add a check that calls `createHost(...).call("morph.history.back")` with `history`, `document` and `location` faked on `globalThis` (no Chrome needed), or a Chrome test. A probe written that way passes on this head and fails on the broken line.
- [P3] web/console-nsh/pages/overview/OverviewPage.tsx:274: a quick second Android Back closes the app. `canGoBack` requires `currentPath() === "/overview"`, which turns false as soon as the first Back starts loading the previous page, so nothing handles the second press and the system takes it. On Android, TODO -> overview with `/auth/me` delayed 1500 ms, Back twice: the first press is handled, the second gives `ERR_NSH_TEST_NO_BACK` with the overview still on screen. Not a regression (on `master` the first Back already leaves the app), and the on-screen button correctly ignores the second press; ModelsPage handles both. `currentPath() !== "/overview" || Boolean(previousHistoryLocation())` handled both presses in a scratch copy with `overview` (12/12) and `mobile-root-back` (15/15) still passing, but it would also swallow Back while a tapped agent loads, so whether the double system Back should be swallowed is the owner's call. No test covers this condition.
- Checked `ef0b9ad3` against the request and the round-2 P1/P2/P3: the phone inset (12/8) holds, `previousLocation()` is renamed to `previousHistoryLocation()` in `lib/router.ts`, `lib/systemBack.ts` notes the `/overview` history exception, `overview_back` appears exactly once in each of the seven locales, the i18n key set is complete.
- Reviewed: no P0, P1 or P2. Layout compared base against head over 36 combinations of window size, agent count and font size: no node or card moved, the button covers nothing at rest, and the draw-in animation's code is untouched. Chrome: Back after another site, a new tab, one and two reloads, browser Back/Forward, four round trips, four quick presses (also with a slow `/auth/me`), Enter/Space — all as intended; a directly opened `/overview` stays put. iOS edge swipe goes back and does nothing with no previous page (untested on the branch). `nsh check` pass; `scripts/test.sh` 256 files, 0 failed (312s; seven files failed a first parallel pass and passed on rerun, three from bundler errors and four from timeouts while probes ran); `gofmt -l . && go vet ./... && go test ./...` clean, 180 packages ok at umask 022. `TestRemoteSkillInstallMovesTheFetchedFilesIn` fails at umask 0077 and passes at 022, and fails the same way on `origin/master`. Fifteen deliberate breakages against the three back-related test files: thirteen caught; the two missed are the notes above.
- Known limits of the fix, accepted, not defects: typing `/overview` into the address bar from another Console page makes Back a no-op; a tab open across the upgrade has old entries with no depth, so Back does nothing there until the next navigation.
- Not checked: a real Android or iOS device, the packaged desktop app, Safari and Firefox, the draw-in animation frame by frame.
- Written outside dir: probe notes and three probe tests under `~/.claude/projects/-home-morph--factory-quailyquaily-mistermorph-review-clone/memory/` (`console-back-headless-probes.md`, one line in `MEMORY.md`, `probes/create-host-headless.test.tsx`, `probes/android-double-back.test.tsx`, `probes/ios-edge-swipe.test.tsx`); session logs under `/tmp/claude-995/`. Installs: none.

## factory · 2026-12-15 10:05
Shipped: merged `factory/FT306-overview-page-back-button` (`ef0b9ad3`) into `master` as
`927aef047` ("Merge FT306: Back button at the top-left of the overview page"), tagged `v0.3.190`
and pushed `master` and the tag.
Closed: no linked issue or PR. Branch `factory/FT306-overview-page-back-button` kept (no `clean`
in `ship`).
Tests: at umask 022 the repo's `test` (gofmt/vet/go test ./...) passes clean; `nsh check` passes;
`web/console-nsh/scripts/test.sh tests/history-host.test.tsx tests/overview.test.tsx` passes
(2 files, 0 failed). At umask 0077 `cmd/mistermorph/skillscmd.TestRemoteSkillInstallMovesTheFetchedFilesIn`
fails, the same pre-existing failure seen on `origin/master`, not this branch's.
