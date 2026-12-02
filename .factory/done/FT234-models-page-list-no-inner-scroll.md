---
branch: factory/FT234-models-page-list-no-inner-scroll
round: 1
---

# Models page: the list scrolls with the page, not in its own area

## lyric · 2026-12-02 00:06
new ui fix for morph:
3. 下面的 models list 自己不要开 scroll area 了，否则这个页面会出现双重滚动条，直接往下展示即可。
加到 factory new/

(Point 3 only; points 1 and 2 are FT233.)

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- The models list at the bottom of the Usage → Models page (`web/console-nsh/pages/models/ModelsPage.tsx`, the `models-list` section) must **not** have its own scroll area. Remove the inner scroll so the rows simply lay out and the page's own scroll carries them: "直接往下展示即可". The goal is no double scrollbar — with an inner scroll area the page shows two.
- Every row renders; nothing is clipped to `LIST_ROWS`.

### Current behaviour (for the coder)
- The list body is an `EdgeScroll` (`components/motion/ScrollEdges`) with `style={{ maxHeight: LIST_ROWS * (wide() ? ROW_HEIGHT : ROW_HEIGHT_NARROW) + 8 }}`, so it scrolls inside the section once the rows pass ten.
- `LIST_ROWS` / `ROW_HEIGHT` / `ROW_HEIGHT_NARROW` and the `pinnedShown()` helper (which keeps the selected model in sight when it would fall past the inner scroll or is filtered out) exist only to serve that inner scroll. With the inner scroll gone, reconsider both: the pinned row (`models-pinned-*`) and the "at >= LIST_ROWS" test no longer mean the same thing. The coder decides whether to keep the pinned row for a different reason or drop it, and notes the decision.
- The page already scrolls as a whole through `useScrollMemory` (`Page` / `memory`), so the section should ride the page scroll.

### Scope
- The `models-list` section's scroll behaviour and the constants/pinned logic that exist for it.
- Not the map, not the controls above the chart (FT233), not the pricing logic, not the sort or the legend row.

### Checks
1. With many models, the Models page shows one scrollbar (the page's); no second scrollbar inside the list; scrolling moves the whole page.
2. All rows are reachable by scrolling the page; none is cut off at ten.
3. The empty state (`models-none`) and the count label (`models-shown`) still read correctly; any pinned-row behaviour is either kept with a clear reason or removed.
4. `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass; update tests that rely on the inner scroll area (`maxHeight`, `models-rows`, pinned logic).

Intake only: no product code changed, nothing built or run.

## factory · plan · 2026-12-02 02:00
Behaviour: the `models-list` section lays its rows out in normal flow: no inner `EdgeScroll` and no
`maxHeight`, so the page's own body scroll (`useScrollMemory` on `Page`) carries them and the page
shows one scrollbar. Every row renders. The pinned row stays only for the case where the filter
leaves the model looked at out of the rows (a real reason); the scroll-threshold pin is dropped,
since with no inner scroll nothing hides the row. Scope: the `models-list` section in
`web/console-nsh/pages/models/ModelsPage.tsx` and `tests/models-page.test.tsx`; not the map, the
controls above the chart (FT233), pricing, sort or the legend row. Decisions: drop `LIST_ROWS`
(it existed only for `maxHeight` and the old pin test); keep `ROW_HEIGHT`/`ROW_HEIGHT_NARROW` as the
row `minHeight`; keep the `models-rows` testID on the plain container that holds the rows. Checking:
`nsh check` in `web/console-nsh`; the Console tests via `web/console-nsh/scripts/test.sh`, updating
`models-page.test.tsx` where it relies on the inner scroll area or the old long-list pin.

## factory · 2026-12-02 02:00
Built on `factory/FT234-models-page-list-no-inner-scroll` at `1c8a7a7e`. The `models-list` rows now sit
in a plain container (testID `models-rows`) that rides the page's own scroll: the inner `EdgeScroll`,
its `maxHeight` and `LIST_ROWS` are gone, so the page shows one scrollbar and nothing is clipped.
Decisions: the pinned row is kept only when the filter leaves the model looked at out of the rows;
`ROW_HEIGHT`/`ROW_HEIGHT_NARROW` stay as the row `minHeight`; `docs/console/models.md` updated to
describe the page scroll and the filter-only pin. No installs.
Test result: `gofmt`/`go vet`/`go test ./...` pass; `nsh check` passes; `models-page.test.tsx` 9/9
(new desktop and phone tests assert every row is laid out and a scroll over the list moves the page).
The full Console suite is 220 files, 2 failing: `tests/todo-calendar.test.tsx` (time-zone sensitive)
and one case in `tests/web/chat-composer-rows.test.tsx`; both fail the same way on untouched
`origin/master`, so they are not from this item.
Not checked: native Android/desktop builds and real-device layout — the phone and desktop layouts were
checked only in the headless tests.

## factory · review · 2026-12-02 02:38
head: 1c8a7a7e68b7504b06bb6b271774f3cf059b8ba1
verdict: pass
notes:
- Reviewed `origin/master...1c8a7a7e` (base `17aa643b`). Headless Chrome: one scroller (the page), 60/60 rows in the DOM, the looked-at row pinned only when the filter leaves it out. New tests fail on base (the old long-list pin and both scroll tests), so they catch the old behaviour.
- Pre-existing, not from this item: `tests/todo-calendar.test.tsx` (time-zone sensitive) and one case in `tests/web/chat-composer-rows.test.tsx` fail the same way on untouched `origin/master`.

## factory · 2026-12-02 07:05
not shipped: conflicts with `master` (head `17aa643b`) in `docs/console/models.md` and `web/console-nsh/tests/models-page.test.tsx`. Back in `review/`; the next review merges `master` and fixes it.

## factory · review · 2026-12-02 07:51
head: 3fdf240ebaf3b06220bd69ed8769ff96c9016ede
verdict: pass
notes:
- Reviewed `origin/master...3fdf240e` (base `02780e44`). The merge resolved master's conflict in
  `docs/console/models.md` and `tests/models-page.test.tsx`: the docs sentence keeps both FT233's
  dropdowns (and *Custom*) and FT234's "list in the page's scroll"; the long-list test keeps FT234's
  version (no long-list pin), with master's `choose(...)` helper for the scope dropdown. No conflict
  markers; `git diff --check` clean.
- Independence caveat: the merge was made earlier in this same coder session, so the review is not a
  second pair of eyes on the conflict resolution. Re-runs and mutation checks stand in: the head
  tests fail on master's page (3), with rows clipped to `maxHeight` (3), and with the pin never
  shown (1) — so they catch the old behaviour.
- `gofmt`/`go vet`/`go test ./...` pass; `nsh check` passes; `models-page.test.tsx` 11/11.
- Pre-existing, not from this item (fail the same way on untouched `origin/master`):
  `tests/todo-calendar.test.tsx`, one case in `tests/web/chat-composer-rows.test.tsx`, and
  `tests/i18n-languages.test.tsx` (master's zh-tw/es/ko/fr tables lack FT233's
  `models_preset_custom`) — the last needs its own item.
- Not checked: real-browser layout; the models-page tests run only in the headless engine
  (`host.handlers` is unsupported in Chrome).

## factory · 2026-12-02 21:52
Shipped in v0.3.162: merged into master as 9b77e408.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check; the Console suite, its 10 Chrome files included, fails only `todo-calendar.test.tsx`, as master did before this ship.
