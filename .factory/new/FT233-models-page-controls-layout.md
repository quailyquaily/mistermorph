# Models page: dropdowns for the workload and scope, and a cleaner filter row

## lyric · 2026-12-02 00:06
new ui fix for morph:
1. usage -> models 页面，前两个的 tabs 都可以换成 dropdown 更好。
2. chart 上方那一大堆元素应该重新设计布局。按照厂商的 filter 总应该单独占一行。
加到 factory new/

(Points 1 and 2 only; point 3, the list scroll, is FT234.)

Derived acceptance below; the owner's words are the request.

### Requested behaviour
- **Point 1 — the first two tab rows become dropdowns.** On the Usage → Models page (`web/console-nsh/pages/models/ModelsPage.tsx`), the first two `Tabs` controls give way to a dropdown (a `SelectField`, or `DropdownMenu` where a field is not the right shape):
  - the **request workload** currently under `testID="models-presets"` (`REQUEST_PRESETS`, labels `models_preset_*`);
  - the **scope** (`latest` / `all`, with their counts) currently under `testID="models-scope"`.
  Both keep their current choice, their counts where they show one, and their `onChange`. The testIDs stay, so the existing tests keep pointing at the same control.
- **Point 2 — redesign the block above the chart.** The row that now holds the scope tabs, the search field and the provider pills (`testID="models-filter"`) reads as one crowded wrap. Redesign it so it reads in clear rows:
  - the **provider filter** ("按照厂商的 filter", the pill group now `testID="models-provider"`, options `all` + `PROVIDER_GROUPS` + `OTHER_GROUP`, each with a dot and a count) **always takes its own row**, full width, not sharing a row with the scope control or the search field.
  - the rest of that area (the workload dropdown from point 1, the scope dropdown, the search field, the three request faders under `models-request`) is laid out so nothing crowds: the owner's words are "那一大堆元素应该重新设计布局". The coder decides the concrete arrangement and notes it.
  - everything stays reachable on a narrow (mobile) window as well as a wide one; `wide()` (`windowSize().width > 900`) still drives where it helps.

### Current behaviour (for the coder)
- `ModelsPage.tsx`: `models-presets` and `models-scope` are `Tabs` (from `components/ui.tsx`). `models-filter` is `flex-row flex-wrap items-center` holding the scope `Tabs`, a `TextField` (`models-search`) and a `role="tablist"` group of `TipButton` pills (`models-provider`). The request block `models-request` holds the presets `Tabs` and three `RequestFader`s.
- A dropdown already exists: `SelectField` in `components/ui.tsx` (items, value, onChange, size `md|sm|xs`, optional `searchable`), and `DropdownMenu` for a menu that is not a field. `Tabs` stays for the sort control (`models-sort`), which this request does not touch.
- The page is documented in `docs/console/models.md`; update it where the layout description changes.

### Scope
- The control/layout region above the chart on the Models page: the workload and scope controls, the search field, the provider filter, and their arrangement.
- Not the sort control (`models-sort`), not the map, not the selected-model readout, not the list body (FT234), not the pricing logic.

### Checks
1. Workload and scope are dropdowns with the same options, counts and effect as before; choosing one re-prices as it did.
2. The provider filter sits on its own full-width row; selecting a provider still filters the map, the list and the counts.
3. Narrow and wide windows: nothing overflows or overlaps; every control stays usable.
4. The existing tests that target `models-presets` / `models-scope` / `models-provider` are updated where they assume a `Tabs` shape, and still pass; `nsh check` in `web/console-nsh` and the Console tests (`web/console-nsh/scripts/test.sh`) pass.

Intake only: no product code changed, nothing built or run.
