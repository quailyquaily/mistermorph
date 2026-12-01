---
branch: factory/FT233-models-page-controls-layout
round: 1
---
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

## factory · plan · 2026-12-02 01:30
Behaviour: On Usage → Models, the request-workload control (`models-presets`) and the scope control
(`models-scope`) stop being `Tabs` strips and become dropdowns that keep their options, counts,
current choice and `onChange` effect. Above the chart the provider filter (`models-provider`) always
takes its own full-width row; the workload dropdown, the scope dropdown and the search field are
re-laid out so nothing crowds; the three request faders and the sort control are unchanged. Narrow
and wide windows stay usable. Scope: the control/layout region of
`web/console-nsh/pages/models/ModelsPage.tsx` (the workload and scope controls, search field,
provider filter and their arrangement) and the layout paragraph of `docs/console/models.md`; not the
sort control, map, readout, list body (FT234) or pricing. Decisions: use `SelectField` (the page
already imports Tabs/TextField from components/ui; SelectField lives there too); keep each control's
`testID` on the field so tests still find it, and the dropdown popup opens from the field as any
SelectField does. Checking: `nsh check` in `web/console-nsh`; the Console tests via
`web/console-nsh/scripts/test.sh`, updating `models-page.test.tsx` where it presses the old Tabs
(e.g. `models-scope >> text:Every generation`, `models-presets >> text:A chat turn`) to open the
dropdown and choose the option instead.

## factory · 2026-12-02 02:00
Built on `factory/FT233-models-page-controls-layout` at `8c8dda53`. The workload (`models-presets`)
and the generations (`models-scope`) are `SelectField` dropdowns keeping their options, counts,
choice and effect; the provider filter (`models-provider`, a testID added) gets its own full-width
row under the generations and the search. Decisions: a request the faders made that matches no
workload reads *Custom* (new `models_preset_custom` key, en/zh/ja); `SelectField` gained an optional
`accessibilityLabel` (existing uses unaffected); controls are 38 tall on desktop, 44 on a phone; the
faders need 640 width to stay beside the workload, else they drop below. The old `Tabs` presses in
`models-page.test.tsx` now open the dropdown; new tests cover *Custom*, the provider row and the
phone popups. `docs/console/models.md` updated.
Test result: `gofmt`/`go vet`/`go test ./...` pass; `nsh check` passes; `models-page.test.tsx` 9/9.
The full Console suite (`scripts/test.sh`) is 220 files, 2 failing: `tests/todo-calendar.test.tsx`
(6 time-sensitive tests) and one case in `tests/web/chat-composer-rows.test.tsx` — both fail the same
way on an untouched `origin/master` worktree, so they are not from this item.
Not checked: the Chrome layout measurement used the board alone (no sidebar, real data or icons);
native Android/desktop builds and the CJK dropdowns were not exercised.

## factory · review · 2026-12-02 02:08
head: 8c8dda5350605a77e58538d959a63a6e48eb006b
verdict: pass
notes:
- [P3] web/console-nsh/pages/models/ModelsPage.tsx:100 (used :598): the fixed 220pt control column clips the generations count at the larger interface font sizes (count is now the tail of the label); on base the Tabs drew label and count in full. Let the column grow with the text, or draw the count where it can't be clipped.
- [P3] web/console-nsh/pages/models/ModelsPage.tsx:229 (effect :543-555): `controlSize()` uses `isMobile()` (true to 980) while the layout uses `wide()` (above 900), so between 901 and 980 the 44pt dropdown sits beside the 38pt faders and the row's bottom alignment puts its label ~6px off. Size the dropdown 44 only when it is not beside the faders (e.g. `wide() ? "sm" : "md"`).
- [P3] web/console-nsh/pages/models/ModelsPage.tsx:548: the *Custom* request state is drawn but has no accessible value (passed as placeholder with a null value; `SelectField` sets `accessibilityValue` from the chosen item only at components/ui.tsx:1149), so `aria-valuetext` is absent only in that state. Pass *Custom* as a real displayed value, or let `SelectField` use a caller-supplied value text when nothing is chosen.

Reviewed `origin/master` (17aa643b) → `8c8dda53`, all 5 changed files. Point 1: both first tabs are dropdowns keeping their choice, effect and testIDs. Point 2: `models-provider` takes its own full-width row at every width checked (390–1440), chips wrap within it, nothing overflows. Sort, map, readout, list body and pricing untouched; docs updated. No security group triggered.

Validation (run by the reviewer): `gofmt -l .` empty; `go vet ./...`, `go test ./...` (173 pkgs), `nsh check` pass; `tests/models-page.test.tsx` 9/9 plus ok in the suite. `scripts/test.sh` whole suite 220 files, 2 failed — `tests/todo-calendar.test.tsx` (6 of 10) and one case in `tests/web/chat-composer-rows.test.tsx` — both fail the same way on untouched `origin/master`, so not from this item. No P0/P1: verdict pass, no fix list. Not checked: desktop/Android/iOS apps; native screen-reader announcement of the third note.

## factory · 2026-12-02 07:05
merged into `master` at `efe2206d` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
