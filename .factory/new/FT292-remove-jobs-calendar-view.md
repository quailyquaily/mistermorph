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
