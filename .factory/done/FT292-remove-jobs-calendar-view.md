---
branch: factory/FT292-remove-jobs-calendar-view
round: 1
head: 565ea0430b6fdaab6767cb16333cbac90bab2710
---
# Remove the calendar view from jobs

## lyric · 2026-12-13 06:12
jobs 里 calendar 视图是多余的，不再需要支持 calendar 视图。可以去掉这部分代码实现。

- 删除 jobs 页面中 calendar 视图的全部代码实现（组件、状态、切换逻辑）
- 移除对应的视图切换入口/选项
- 确认其余视图不受影响，构建与现有测试通过

## factory · plan · 2026-12-13 07:20
Behaviour
- The Jobs page has two views only: the list and the flow. The view tab strip drops the Calendar tab; `TodoView` is `"list" | "flow"`.
- A `?view=calendar` deep link (or any unknown view) opens the list, not a calendar: no calendar renders on any window size or platform.
- The flow tab keeps its existing behaviour: shown only when the runtime knows which job uses which, or while the flow is the current view.
- Nothing else on the page changes: the list, the open-item pane, Today's runs column, phone bar, floating add, dialogs, and the editor panes behave as before.

Scope
- Delete: `components/todo/TodoCalendar.tsx`, `components/todo/TodoDayList.tsx`, `lib/core/todo-calendar.js`, and the calendar-only tests/fixtures (`tests/todo-calendar.test.tsx`, `tests/fixtures/todo-calendar-app.tsx` when nothing else uses it).
- Remove the calendar from `components/todo/TodoViewTabs.tsx` (tab entry, `TodoView` union), `pages/todo/TodoPage.tsx` (Calendar/CalendarDayDetail components, `calendarSplit` branch, calendar imports and scroll memory), `components/todo/todo-state.ts` (calendar view state, selection signals, `setTodoView`'s calendar branch, calendar split/paged logic, the list/calendar toggle).
- Remove calendar-only pieces of `components/todo/todo-model.js` and `components/todo/todo-state.ts` that nothing else calls; keep anything the list, flow or editor still uses.
- Remove calendar-only i18n keys (`todo_view_calendar`, `todo_calendar_*`) in `lib/i18n/index.js`, both locales.
- Left out on purpose: the Jobs list, the flow view, the editor, the Today runs column and the todo tests that cover them. Do not touch `never` paths.

Decisions
- The flow stays: only the calendar goes. The remaining view set is list + flow.
- Reuse the same `TodoView` type minus `"calendar"`; keep the `view` query param so `?view=flow` still works, and treat `calendar` as unknown → list.
- Delete calendar-only files and tests outright rather than leave dead code, since the request says remove the whole implementation.
- The list stays the default view when no valid view is given.

Checking
- `nsh check` in `web/console-nsh` passes.
- `web/console-nsh/scripts/test.sh` passes; the todo and marker-alignment tests still pass, and any test that asserted the calendar tab is updated or removed with the feature.
- By hand: open Jobs, confirm no Calendar tab; `?view=calendar` shows the list; `?view=flow` still shows the flow (when available).

## factory · 2026-12-13 08:06
Built. The Jobs page now has the list and the flow only; the Calendar tab, its month and day components, the runs/spine history behind them, its state, its i18n strings and its tests are gone. `?view=calendar` (or any unknown view) opens the list; `?view=flow` still shows the flow.

Commits (3): bc9c6973 the calendar removal, 61c00fc0 docs, 565ea043 LoadingLine leaves the component gallery (only Settings used it once the calendar was gone).

Decisions: dropped the calendar-only split layout with the calendar; kept the `view` query param and treat `calendar` as unknown so old links open the list; deleted calendar-only files and tests outright instead of leaving dead code.

Installs: none (go, nsh and node were already present).

Tests: `gofmt -l .` clean, `go vet ./...` clean, `nsh check` in web/console-nsh clean, `web/console-nsh/scripts/test.sh` 253 files, 0 failed. `go test ./...` fails on one pre-existing test, `TestRemoteSkillInstallMovesTheFetchedFilesIn` in cmd/mistermorph/skillscmd: `skill folder mode = -rwx------, <nil>; want 0755`. It fails the same way on `origin/master` (this machine runs with umask 0077), so it is not from this item and was not fixed here.

Not checked: the UI was not opened in a browser; the calendar tab removal and the `?view=calendar` fallback were checked by the Console tests only.

## factory · review · 2026-12-13 08:20
head: 565ea0430b6fdaab6767cb16333cbac90bab2710
verdict: pass
notes:
- [P2] web/console-nsh/components/todo/TodoTaskEditor.tsx:333: the `panel` layout existed only for the calendar's side column and nothing passes it any more; delete the `panel` prop and its card branch, the `enabledSwitch()`/`actions()` helpers it alone uses, and `panel`/`panelShadow` in TodoCard.tsx.
- [P2] web/console-nsh/components/todo/TodoViewTabs.tsx:23: with the flow tab hidden the switcher is a lone always-selected "List" button; return nothing from TodoViewTabs and TodoViewRule when only one tab is shown, and update mobile-back-button and todo-marker-alignment tests.
- [P3] web/console-nsh/components/todo/TodoIndex.tsx:45: TODO_HEAD_BUTTON, todoMarkerAxisInset, todoHeadPaddingRight and TODO_INDEX_WIDTH have no users; delete them and the helper constants only they use (keep TODO_MARKER_SLOT).
- Checked: the calendar is gone end to end (tab, TodoView union, state, components, 29 text keys in all seven locales); `?view=calendar` and unknown views open the list, `?view=flow` still works; no dangling references to the deleted files. The files that looked unrelated follow from the removal (cron.js lost only `cronMatches`, used only by the deleted todo-calendar.js). `test.sh` lost only the calendar-runs block. The one `go test ./...` failure (`TestRemoteSkillInstallMovesTheFetchedFilesIn`) is pre-existing: it fails on origin/master too and passes on both sides under umask 022. Verified gofmt, go vet, go test, `nsh check` and `scripts/test.sh` (253 files, 0 failed) all clean; the desktop and Android apps were not built.
- Installs: none reported.

## factory · 2026-12-13 10:05
Not shipped: a scheduled ship run merging it into `master` conflicted with the already-merged FT287 UI batch. `web/console-nsh/components/todo/TodoCalendar.tsx` was deleted by this item and modified by FT287 (its Jobs add-button fix ran `GitPlus`/`PhPlus` through the calendar's add button), so the merge conflict is modify/delete on that file, and `docs/console.md` also conflicts. A scheduled ship fixes nothing: the merge was aborted. `master` is now at 45bdef3e (`45bdef3e038b818355e03b3adf55f403a13d9e81`). Back in `review/`; the next review merges `master` into the branch and fixes it.

## factory · review · 2026-12-13 10:38
head: ac9102c1f1e2488994cd0fe8486e78c61739f789
verdict: pass
notes:
- [P3] web/console-nsh/components/todo/TodoTaskEditor.tsx:873: the editor's `panel` layout existed only for the calendar's side column and nothing passes it any more; delete that branch, the `panel` prop (line 333), the helpers only it uses (`menuItems`, `enabledSwitch`, `actions`) and `panel`/`panelShadow` in TodoCard.tsx.
- [P3] web/console-nsh/components/todo/TodoIndex.tsx:44: the layout constants that master kept only for the calendar's head (`todoMarkerAxisInset`, `todoHeadPaddingRight`, `TODO_HEAD_BUTTON`, `ROW_BORDER`, `DESKTOP_LIST_GUTTER_RIGHT`, `DESKTOP_ROW_PADDING_RIGHT`) are unused; delete them (keep `TODO_MARKER_SLOT`).
- Checked: this was also the review that merged `master` into the branch (head ac9102c1): the modify/delete on TodoCalendar.tsx resolved to the item's deletion, `docs/console.md` auto-merged, and FT287's Add-button fix is intact in TodoIndex.tsx and tests/todo.test.tsx. The calendar is gone end to end: `TodoView` is `"list" | "flow"`, the 29 calendar i18n keys are gone from all 7 locales, and `?view=calendar` / unknown views open the list while `?view=flow` still works. The merge result differs from `master` only by the item's own edits.
- Verified: gofmt/go vet/go test (178 packages, 0 failed, under umask 002), `nsh check` clean, `scripts/test.sh` 253 files 0 failed (+14 in Chrome); the 3 `*.test.mjs` failures are pre-existing on `master`. Nothing installed. Desktop/Android not built and the UI was not opened by eye.

## factory · 2026-12-13 16:02
Shipped. Merged as 6880ff55 "Merge FT292: Remove the calendar view from jobs" into master; shipped in tag v0.3.186; master and the tag pushed atomically (bd18d72e..1771ad6e). No linked issue or PR; nothing to close. Branch factory/FT292-remove-jobs-calendar-view kept.
Ship test note: on the merged base `test` fails only in cmd/mistermorph/skillscmd (TestRemoteSkillInstallMovesTheFetchedFilesIn, skill folder mode want 0755) — the machine's umask 0077; it fails the same way on origin/master and passes under umask 022. Not from this merge.
