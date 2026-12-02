---
branch: factory/FT245-console-detail-id-workspace-usage-mobile-filter-focus
round: 1
---
# Console: the co-contributor's id on their page, no topic list on a workspace, and no filter focus on a phone

## lyric · 2026-12-02 16:46

New ui fix to morph:

> 第一个问题是co contributor里面的详情页,进入点击人的卡片进入以后,反而没有人的ID了,需要补上。
> 第二个问题是,manage workspace那边每一个workspace不需要显示被哪些topics使用。
> 第三个问题是,所有的带filter的popup的list,在移动端有带filter的popup list,不要默认让filter获得焦点。

## Where

`web/console-nsh` (nsh 0.5.0). Checked against `origin/master` at `02780e44`.

1. **Co-contributor page.** `components/settings/CoContributors.tsx`:
   - `CoContributorPanel` and `CoContributorBody` (around L470-606) — the person's page/panel.
   - The wall's tile press is `pressCoPerson(id)`; the address carries the id
     (`/settings/credits/co-contributors/<id>`), so the id is in hand the whole time.
   - `CoContributor` (L53-57): `id`, `name`, `link`, `requests`. The id comes from the API
     (`GET .../credits`, `internal/credits/credits.go`, `CoContributorEntry.ID`); in the shipped data
     it is the person's handle (`assets/credits/data.json`, e.g. `"id": "linhui0813-byte"`).
2. **Manage workspaces.** `pages/solo/SoloWorkspacesPage.tsx`:
   - `topicsOf(item)` (L32-37) builds the "used by these topics" line from `item.topics` /
     `item.topicsMore`; a workspace row draws it at L88-91 (`testID="solo-workspace-topics-<path>"`).
   - The list itself is `knownWorkspaces` (`pages/solo/knownWorkspaces.ts`).
3. **Filter focus on a phone.** `components/shared/PickerList.tsx`:
   - `filterAutoFocus?: boolean` (L83-84), applied as `autoFocus={props.filterAutoFocus !== false}`
     (L211) — so a picker's filter **takes the focus by default**.
   - `components/shared/PopoverPicker.tsx` forwards `filterAutoFocus` (L178, L373). On its phone
     sheet path (`sheetPicker()`, L296-323) it uses the shared `PopupList`, which **already forces
     `filterAutoFocus={false}`** (`components/ui.tsx` L1546). So the popup-sheet path is fine.
   - The ones that still grab focus on a phone are the dialogs that carry their own filter field and
     `autoFocus` it unconditionally: `components/settings/SetupPickerDialog.tsx` (the filter
     `TextField`, L215) — the LLM API-base and model pickers in Setup and Settings — and the link
     picker in `components/shared/MarkdownEditor.tsx` (L504). `ui.tsx`'s searchable `Select` uses
     `PopupList` on a phone too (L1131), so it is already covered.

## Requested behaviour

1. **The person's id on their page.** On the co-contributor's open page/panel, show the person's
   **id** (`CoContributor.id`) — it is not shown anywhere today, only the name and the profile-link
   button are. Put it with the name in the header the body draws (`CoContributorBody`: the round
   image, the name, the profile-link and close buttons), in the same header row, without pushing the
   buttons off. Keep it selectable/legible in both the wide panel and the phone page. Match the
   design system's quiet, secondary text treatment (the name stays the header); do not add it to the
   wall tiles — only the open person's page. If the id and the name are the same string (as in the
   shipped data), do not print it twice: show the id line only when it differs from the name, or
   label it so the repetition reads as intended.
2. **A workspace's row: no topics.** In `SoloWorkspacesPage`, every workspace row **stops showing
   the topics it is attached to**. Remove the `topicsOf` line (and its `testID`). A row keeps what
   it is about a folder: the path, whether the folder still exists, and the Folders/Recent use
   status it already has. Drop `topicsOf`, the `solo_workspaces_topics` / `solo_workspaces_topics_more`
   strings if nothing else uses them (check every catalog), and the `topics` / `topicsMore` fields
   only if nothing else reads them (`knownWorkspaces.ts` may still need them for other callers —
   leave the data, remove the display).
3. **A filter never takes the focus on a phone.** On a touch screen (a phone width, or any touch
   screen in the phone layout — the same test the shared popups already use, `mobilePopups()` /
   `popupSheets()` / `!platform.desktop`, and the `touchScreen()` the composer's picker uses), a
   list or dialog that opens with a filter must **not focus that filter**: the software keyboard
   comes up only after the reader taps it. On the desktops' popovers the filter keeps taking the
   focus as it does today. Do it once, in the shared place, so every caller obeys it: give
   `PickerList`'s default a phone-aware value (focus unless a touch/phone screen; an explicit
   `filterAutoFocus` still wins), and route the dialogs that carry their own filter
   (`SetupPickerDialog`, the `MarkdownEditor` link picker) through the same rule instead of a bare
   `autoFocus`. Audit every filter-bearing popup/list/dialog the app opens and say which ones were
   fixed — `git grep` for `filterAutoFocus`, `filterPlaceholder`, and `autoFocus` on a filter field
   is the list to start from.

## Scope

- `components/settings/CoContributors.tsx` (the page/panel header; strings for the id label).
- `pages/solo/SoloWorkspacesPage.tsx` and its strings/catalogs.
- `components/shared/PickerList.tsx`; `components/settings/SetupPickerDialog.tsx`;
  `components/shared/MarkdownEditor.tsx`; any other filter popup the audit turns up.
- `lib/i18n/catalogs/` for any new or removed string.

## Acceptance

- Opening a co-contributor by pressing their tile shows that person's **id** on their page, wide
  and phone, beside the name; a name-and-id that are the same string still read once and clearly.
- No workspace row in Manage workspaces shows topics; the path, existence and use status stay.
- On a phone width / touch screen, opening a popup or dialog that has a filter leaves the filter
  **unfocused** (no keyboard) until it is tapped; on a desktop window the popover's filter still
  takes the focus on open. A test proves both sides (`nsh test` per file).
- `nsh check` in `web/console-nsh`, then its tests with `web/console-nsh/scripts/test.sh` (the
  required run; not a whole-suite `nsh test`). Record which browser checks were run and at which
  widths, light and dark.

## factory · plan · 2026-12-02 17:21
Behaviour: (1) the co-contributor's page header also shows the person's `id` as quiet mono text, only
when it differs from the name (case and outer spaces aside; the shipped credits use the name as id),
in both the wide panel and the phone page. (2) A Manage workspaces row stops showing the topics it is
attached to; the path, whether the folder exists and the sources word stay. (3) A filter over a list
or in a dialog takes no focus when the phone's popups are in use (`mobilePopups`: a phone upright or
on its side, a narrow window), so the keyboard comes up only on a press; desktop windows keep
focusing it.
Scope: `components/settings/CoContributors.tsx`, `pages/solo/SoloWorkspacesPage.tsx`,
`lib/i18n/index.js`, and one shared focus rule: `lib/layout.ts` (`DIALOG_SHEET_WIDTH`, `mobilePopups`,
`popupSheets`, `dialogIsSheet` moved there, `filtersTakeFocus()` added; re-exported from
`components/ui.tsx`), `components/shared/PickerList.tsx`, `components/settings/SetupPickerDialog.tsx`,
`components/shared/MarkdownEditor.tsx`.
Decisions: the id shows only when it says more than the name; one phone-popup predicate in
`lib/layout.ts` so `PickerList` can read it without importing `components/ui.tsx`; the two now-unused
`solo_workspaces_topics(_more)` keys leave every language table.
Checking: `nsh check`; `web/console-nsh/scripts/test.sh` on the touched files (a new
`tests/filter-focus.test.tsx`, plus the credits wall, solo workspaces, i18n, picker-popups and
popover-picker suites).

## factory · 2026-12-02 17:21
Built on `factory/FT245-console-detail-id-workspace-usage-mobile-filter-focus`, pushed.
Decisions: the id is shown under the name in the header block, mono and muted, one line, when
`idDiffers(person)` (id not empty and not equal to the name, case aside); the phone-popup predicates
moved to `lib/layout.ts` with `filtersTakeFocus() = !mobilePopups()`, so `PickerList`'s filter
default is `props.filterAutoFocus ?? filtersTakeFocus()` and `SetupPickerDialog` and the
`MarkdownEditor` picker dialogs use the same rule; the owner's unrelated i18n parity gaps on master
(`models_preset_custom` missing from zh-tw/es/ko/fr; unused `setup_reentry_note` and
`solo_workspaces_note` left in those four tables) were fixed so `i18n-languages` passes.
Installs: none.
Tests: `nsh check` exit 0; `scripts/test.sh` on filter-focus, settings-credits-wall, solo-workspaces,
i18n-languages, picker-popups, popover-picker: 6 files, 0 failed; `gofmt -l .` clean, `go vet ./...`
clean, `go test ./...` ok. The whole Console suite has pre-existing failures unrelated to this item:
`todo-calendar` (depends on the host time zone) and a Chrome `chat-composer-rows` case fail the same
way on plain `origin/master` (verified in a clean master worktree).
Not checked: look at the id line and the workspace rows by hand in a browser, and the software
keyboard itself on a real phone (headless runs draw none; the tests check that a typed key reaches
the filter only after a press).

## factory · review · 2026-12-02 17:42
head: e89669588e866fd757aaeb22b6e36220cdce35f7
verdict: pass
notes:
- [P2] web/console-nsh/lib/layout.ts:45: `filtersTakeFocus()` returns `!mobilePopups()`, which reads the window width, so a touch screen wider than the sheet width (an Android tablet or iPad in landscape, ~1280pt) still focuses the filter and raises the software keyboard. `ChatComposer` already treats any `!platform.desktop` screen as touch; `platform.desktop && !mobilePopups()` would match. Only the wide-touch case; the phone case the owner asked for is met.
- Tests: `nsh check` exit 0; Console `scripts/test.sh` 222 files — the changed/new files (filter-focus, settings-credits-wall, solo-workspaces, i18n-languages) pass; `todo-calendar` (6/10) and Chrome `chat-composer-rows` test 1 fail the same on plain `origin/master` (02780e44); `chat-voice` and `mobile-popup` fail only in the parallel pass (a 30s per-case limit) and pass 15/15 and 88/88 alone on both head and master. Go gate (`gofmt`/`go vet`/`go test ./...`) exit 0.
- Not checked: the software keyboard on a real device, the id line by eye, Android JVM tests (no JDK here).

## factory · 2026-12-02 21:52
Shipped in v0.3.162: merged into master as 4842d94d.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check; the Console suite, its 10 Chrome files included, fails only `todo-calendar.test.tsx`, as master did before this ship.
