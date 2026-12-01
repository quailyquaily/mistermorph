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
