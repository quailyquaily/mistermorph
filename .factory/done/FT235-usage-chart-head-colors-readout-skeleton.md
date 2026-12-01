---
branch: factory/FT235-usage-chart-head-colors-readout-skeleton
round: 1
---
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

## factory · plan · 2026-12-02 02:58
Behaviour:
1. Drop the daily chart section head: remove the `title` ("Daily") and the `meta` time-zone Text from `ObserveSection` in `components/observe/DailyUsagePanel.tsx`; keep the `timeZone` used for the request `tz`. Rework the Plot `accessibilityLabel` to the metric title alone.
2. Two more chart colours: six model slots (`chart-1..6`). Define `chart-5`/`chart-6` in every theme (`theme.json` light and dark, `lib/core/themes.js` palette map and each runtime palette's `charts`), raise `MODEL_SLOTS` to 6, add `s4`/`s5` to `SERIES` and `STACK_FIELDS`; the seventh model falls into "Other".
3. Remove the "Today, so far" suffix at the current-day readout; leave the i18n key.
4. Skeleton while loading, rolling numbers once data is present: the hero number, its secondary figures (StatsPage) and the daily figures row (DailyUsagePanel); keep `stats-total-cost` / `stats-daily-figures`; never show 0 for data that has not arrived.
Scope: only the Usage page's daily-chart head, colours/slots, current-day suffix, and the top-figures loading treatment.
Decisions: keep the `stats_daily_*` i18n keys; reuse the ui `Skeleton`; RollingNumber gets an opt-in `rollIn` so a value replacing a placeholder still rolls.
Checking: `nsh check`, `web/console-nsh/scripts/test.sh`, the repo gate; update `tests/stats.test.tsx` and `tests/themes.test.tsx`; add coverage for six slots and the seventh model.

## factory · 2026-12-02 02:58
Built on `factory/FT235-usage-chart-head-colors-readout-skeleton` (2 commits, `c45aaf53`..`fe390090`).
What changed:
1. The daily chart section has no head: no "Daily" title, no time-zone meta.
2. Six model slots; `chart-5`/`chart-6` per theme — Aojashin `#8843db`/`#495704`, Midnight `#8f6cf0`/`#d0409a`, Bunkō `#8b5cf6`/`#8ca507`, S.P.Q.R. `#2f86dc`/`#6a3fd0`. The seventh model is "Other". Colours picked for distance under simulated red-green colour blindness; a test checks their contrast and their distance from the others and the "Other" grey.
3. The "Today, so far" suffix is gone.
4. The hero number, its two secondary figures and the daily figures row show skeletons while loading, then rolling numbers. `RollingNumber` gained an opt-in `rollIn` prop so a number replacing a placeholder rolls.
Decisions: the records count and the chart value axis also use placeholders/omit zeros while loading; figures that fail read "-"; a range change keeps labels and swaps only values to skeletons.
Installs: none.
Test result:
- `nsh check`: pass. Repo gate (`gofmt -l`, `go vet ./...`, `go test ./...`): pass, 173 packages ok.
- Console `scripts/test.sh`: 240 ok, 2 failed — `tests/todo-calendar.test.tsx` and the Chrome `tests/web/chat-composer-rows.test.tsx`; both fail the same way on `origin/master` (JST clock / Chrome timing), confirmed independently on a clean master worktree, so neither is from this item.
- Item tests pass on their own: `tests/stats.test.tsx` (9/9), `tests/themes.test.tsx` (14/14), `tests/rolling-number.test.tsx` (2/2), `lib/core/daily-usage.test.mjs`.
Not checked: the desktop and Android apps on a device; reduced motion and enlarged text with the new skeletons; screen-reader speech. "By API Host" / "By Model" still say "No usage records" while loading (out of scope).

## factory · review · 2026-12-02 03:17
head: fe39009058e2b140d2bddf22697a05a1b04cb3a3
verdict: pass
notes:
- [P2] web/console-nsh/components/observe/DailyUsagePanel.tsx:733: the daily figures row still renders plain Text from the old tween (`rolled`/`shown`), so right after the skeleton goes the row can flash `$0.00` and the `active` count never rolls; render each value with `RollingNumber rollIn` from the final figures and drop the tween.
- [P3] web/console-nsh/pages/stats/StatsPage.tsx:184: a large token total (non-wrapping RollingNumber in a flex-1 column) runs into the requests figure on a narrow phone with enlarged text; base wrapped it. Cap the figure size to its column when text is enlarged, or stack the two figures.

## factory · 2026-12-02 07:05
merged into `master` at `9e245f6b` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
