# Usage page: quieter daily chart head, two more chart colours, no "Today, so far", skeleton while the figures load

## lyric · 2026-12-02 00:15
some ui fix for morph:
1. usage 页面，chart 的 panel 头部，整个 Daily Asia/Tokyo 都可以去掉。quieter 一些。
2. charts color 应该新增两种。
3. 去掉"Today So far" 这个多余表述
4. 最上面显示数字，加载时使用skeleton，有数据以后，用 rolling numbers.
加到 factory new/

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- **Point 1 — drop the chart panel head.** On the Usage page (`web/console-nsh/pages/stats/StatsPage.tsx` renders `<DailyUsagePanel>` in `components/observe/DailyUsagePanel.tsx`), the daily chart's `ObserveSection` head shows the section title `stats_daily_title` ("Daily") and a right-hand meta `Text` that prints the resolved time zone (e.g. `Asia/Tokyo`), with the token `stats_daily_zone`. The owner wants the whole head gone — no title, no time-zone meta — so the section is quieter. Remove the `title` and the `meta` (and the `stats_daily_zone` usage); the plot keeps its own axis labels and hover readout, so nothing the reader needs is lost. The `accessibilityLabel` around line 594 that references `stats_daily_title` should be replaced by a label that does not depend on the removed title.
- **Point 2 — two more chart colours.** Today the palette has four model slots (`chart-1..4`, `MODEL_SLOTS = 4` in `web/console-nsh/lib/core/daily-usage.js`); every model past the fourth falls into an "Other" bucket. The owner wants **two more**, i.e. **six model slots** (`chart-1..6`):
  - define `chart-5` and `chart-6` in **every** theme in `web/console-nsh/theme.json` (both light and dark; `chart-1..4` sit in each block) and in the palettes in `web/console-nsh/lib/core/themes.js` (`charts: [...]`, one array per theme). `chart-5` already exists in the generated token types (`web/console-nsh/.nsh/types/nsh/tokens.d.ts`) but nothing defines it; `chart-6` must be added there too (regenerate, do not hand-edit).
  - raise `MODEL_SLOTS` to `6` and add the matching series in `DailyUsagePanel.tsx` (`SERIES` currently `s0..s3`, `STACK_FIELDS` `s0..s3`), each with the same fill/swatch/tone shape as the existing four.
  - colours must stay distinguishable in both themes and against the "Other" grey; the owner's intent ("应该新增两种") is two new distinguishable hues, not a re-hue of the existing four.
- **Point 3 — remove the "Today, so far" suffix.** The readout for the current day appends `stats_daily_in_progress` ("Today, so far" / "今日，截至目前" / "今日（現時点）"): `components/observe/DailyUsagePanel.tsx` around line 523 `{day().isToday ? ` · ${t("stats_daily_in_progress")}` : ""}`. Remove that suffix so the current day reads like any other day. The i18n key may stay (other surfaces may reuse it) but this readout must not use it; if nothing else uses it, the coder may remove it and notes the decision.
- **Point 4 — skeleton while loading, rolling numbers once data is present.** On the Usage page these top figures should show a **skeleton** while the data loads and a **rolling number** once it is there:
  - the summary hero number, `testID="stats-total-cost"` (already a `RollingNumber` inside `pages/stats/StatsPage.tsx`), and the `hero().secondary` figures under the rule;
  - the daily chart figures row, `testID="stats-daily-figures"` in `DailyUsagePanel.tsx` (the range's figures as a datasheet row).
  Today the page shows only one `ProgressBar` for the whole page (`<If when={loading()}><ProgressBar indeterminate .../></If>`); while loading, the hero reads zeros instead of a placeholder. Add a skeleton (the ui's `Skeleton`, `components/ui.tsx`, or a figure-shaped plain placeholder) for the figures while their data is loading, and render the `RollingNumber` only once data is present, so the number rolls in rather than being read as `0` first. The `stats-total-cost` and `stats-daily-figures` testIDs must stay, and tests that read them are updated where the loading state now differs.

### Current behaviour (for the coder)
- `DailyUsagePanel.tsx` head: `<ObserveSection ... title={t("stats_daily_title")} ... meta={<Text class="font-mono ...">{timeZone}</Text>} ...>` (around lines 477-485). `timeZone` is computed by `browserTimeZone()` and still needed for the request query (`tz` param, line ~421) — only its display in the head goes.
- Colours: `web/console-nsh/theme.json` (`chart-1..4` in each theme block) → generated to `web/console-nsh/.nsh/types/nsh/tokens.d.ts`; `web/console-nsh/lib/core/themes.js` maps `chart-1..4` from `p.charts[0..3]` and defines the `charts` arrays per theme.
- `web/console-nsh/lib/core/daily-usage.js`: `export const MODEL_SLOTS = 4;` and `assignModelSlots(previous, models, slots = MODEL_SLOTS)`.
- `DailyUsagePanel.tsx`: `SERIES` (`s0..s3`, `other`, cache parts) and `STACK_FIELDS = ["s0","s1","s2","s3","other",...]`.
- `stats_daily_in_progress` in `web/console-nsh/lib/i18n/index.js` (en line ~361, zh ~2925, ja ~5488) and used at `DailyUsagePanel.tsx` ~523.
- Stats hero: `pages/stats/StatsPage.tsx`, rolling at `stats-total-cost` (~line 147); the daily figures at `DailyUsagePanel.tsx` ~715 (`stats-daily-figures`). `Skeleton` is exported from `components/ui.tsx`; `RollingNumber` from `components/shared/RollingNumber.tsx`.

### Scope
- The Usage page's daily-chart section head, its colours/slots, the current-day readout suffix, and the loading treatment of the top figures.
- Not the Models page (FT233/FT234), not the usage math, not the coder quotas, not the API-host / by-model bands.

### Checks
1. The daily chart section no longer shows a "Daily" title nor the time-zone meta; the plot, legend and readout still work; the section's accessibility label no longer depends on the removed title.
2. `chart-5` and `chart-6` are defined in every theme (light and dark) in `theme.json` and `themes.js`; `MODEL_SLOTS` is 6 and `s4`/`s5` render; five and six models get distinct colours, the seventh falls into "Other"; all six are distinguishable in light and dark.
3. The current day's readout shows no "Today, so far" (and none of its zh/ja forms); the value beside it is unchanged.
4. While loading, the hero and the daily figures show a skeleton; once data is present they show a rolling number; no `0` is shown for data that has not arrived. `stats-total-cost` / `stats-daily-figures` testIDs still exist.
5. `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass; update tests that target the removed title/zone, the removed in-progress suffix, four slots, and the loading state.

Intake only: no product code changed, nothing built or run.
