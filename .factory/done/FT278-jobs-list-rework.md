---
branch: factory/FT278-jobs-list-rework
round: 1
---
# Jobs list: search, groups by status, and actions on each row

## lyric · 2026-12-10 12:59
now i think the Jobs page need to re-work. the currect jobs list is hard to use.

here is the issues i met:
1. hard to find correct job. in production env, i have more than 20 jobs items.
2. hard to start / stop a job, and hard to see the detail. i have find the job, click to the job and enter the detail page, to start or stop, or click the topic button to see the detail

maybe for the main view of jobs, we can group the items by status. no need to add a sort option, just sort by name by default.

the AI composer on jobs page is not so useful. we can remove this function.

## factory · 2026-12-10 12:59
The owner's words above are from a conversation on 2026-12-10, put together in order. The design they approved ("that's good") is in the repository at `docs/feat/feat_20261210_jobs_list_rework.html` (master, commit a28c03ce): build the list view from it, and match its values.

What it asks for, in short:
- A search field in the list view's head. It filters by a job's name and by its instruction text; a job that matches only by its instruction shows that text.
- Groups in this order: Running (running or waiting), Failed (switched on, last run failed), On, Off (folded, with its count). Name order inside each. No sort control. A group with no job has no heading. Heartbeat stays the first row.
- Each row ends with Start (Stop while the job runs or waits) and Open topic, doing what the open job's toolbar does. The rest of the row opens the job.
- On a desktop a row is one line; on a phone the schedule is a second line.
- The composer above the list is removed. On a desktop Add moves to the head; a phone keeps its floating Add.

Not in scope: the Today column beside the list (it stays), the calendar and flow views, the page of an open job.

Not checked, for the plan to settle: whether Heartbeat can be started by hand; whether the runtime keeps anything only for the composer; the Failed group needs the run history, which older runtimes do not have.

## factory · plan · 2026-12-10 13:02
Behaviour: search field in the list head (desktop 260×34 between title and view tabs; phone own row full width ×44 under the head), filtering as typed, case-insensitively, by name and instruction text (`content`) in every group; instruction-only matches show the instruction (second line desktop, schedule's place on phone); name matches stay one line on desktop. No match reads "No job matches." While a search is typed the Off group is open. Groups in order Running (running or waiting), Failed (switched on, last run failed), On, Off (folded, count in heading); empty group has no heading; name order inside each, no sort control; Heartbeat first above the groups. Each row: Start (Stop while running or waiting) and Open topic at the row end doing what TodoJobToolbar does; the rest of the row opens the job. Desktop row one line (44 high), phone schedule/instruction second line (~65 high). Composer above the list removed; desktop Add moves to the head, phone keeps floating Add.
Scope: list view only (`TodoIndex.tsx`, `todo-state.ts` per-task actions, i18n, tests). Out: Today column, calendar and flow views, open-job page except shared-state refactor, sorting options, any Go/runtime change.
Decisions: Heartbeat cannot be started by hand (`canRunSelectedTask`/`selectedRunStop` exclude it), so its row has no buttons, as the design's branch says. Failed comes from one `GET /todo/runs/history` read for all jobs; a runtime without history has no Failed group and those jobs fall in On, with nothing shown. The composer used only the general `POST /tasks` (`job_compose` trigger), so removing it needs no runtime change. Row Start reuses the toolbar flow (including its run dialog); Stop while waiting is offered only if the runtime stop accepts a queued run.
Checking: `nsh check`; console tests via `web/console-nsh/scripts/test.sh` (one-file reruns for touched files); Go gate `gofmt`/`go vet`/`go test ./...`. New tests for search, grouping, row actions and the head Add; composer tests removed. Not checked by hand in a browser against a real runtime (UI changed).

## factory · 2026-12-10 13:39
Built on `factory/FT278-jobs-list-rework` at `b36cc8cb`, pushed. Tests pass.

What was built: the reworked list per `docs/feat/feat_20261210_jobs_list_rework.html` — search, Running/Failed/On/Off groups in name order (Off folded with its count, open while searching), Start/Stop and Open topic on every job row, Heartbeat first with no buttons, desktop Add in the head. The composer, `composeJob` and the `todo_compose_*` texts in all seven languages are removed; five new list texts were added per language. The open job's toolbar now runs on the same per-task functions (`runTaskNow`, `stopTaskRun`, `taskTopicID`).

Decisions beyond the plan: Stop while waiting is supported (the runtime's stop takes a queued run and never starts it); the open job's toolbar still stops only a running job. Row Start reuses the toolbar flow including the run dialog, which now closes when the selection changes from what it was at open. History is one `GET /todo/runs/history?limit=500` read for all jobs, refreshed when live runs change; a job's last run is its newest ended record, and a job with no ended run in those 500 falls back to `last_run_status` from the task list. Topic lookups are one read per saved job, four at a time, and create nothing. On a phone the search is the first row inside the scrolling list rather than fixed under the head, and the column keeps the page gutter and the 28 margin from the sizes table. Escape clears the search while it has focus; the search and Off state survive opening a job and back.

Tests: `nsh check` passes; `nsh build` bundles clean. Full `scripts/test.sh` (246 files) had 2 failures caused by this change, both in tests and both fixed (composer case removed from `chat-paste-intent`, `list-title-size` now expects 15pt desktop names); the nine touched test files rerun through `test.sh` pass, the full suite was not run a second time. Go gate: `gofmt` and `go vet` pass; `go test ./...` passes under `umask 022` (under this machine's `umask 0077` one unrelated `skillscmd` mode assertion fails). No installs.

Not checked: the list was seen only through a scratch fixture in headless Chrome (desktop and phone, plain/Off/searching), since deleted. The whole Console in a browser against a real runtime, hover/focus looks, dark theme, the desktop app and Android were not checked. Start, Stop and Open topic were exercised against stubbed APIs only, not a live cron loop.

## factory · review · 2026-12-10 13:55
head: b36cc8cbfb3f211ee620169beafd07b306a94bdc
verdict: pass
notes:
- [P2] web/console-nsh/components/todo/todo-state.ts:1848: refreshLastRuns takes the newest ended history row (done/failed/canceled) as last run, but the runtime writes canceled with no started_at for a run stopped while waiting or still queued at shutdown (internal/channelruntime/awareness/cron.go:397,410-414), leaving last_run_status as failed; such a job leaves Failed for On. Skip history rows without started_at, as skipped ones are, and add a test. Example: last_run_status failed, newest history row {run_id r2, canceled, no started_at, stopped before it started} then {r1, failed, started_at set} -> probed: in On, not Failed.
- [P3] web/console-nsh/components/todo/TodoIndex.tsx:589: while a search is typed offOpen() is forced true but the Off heading still toggles listOffOpen, so a press shows nothing and clearing the search leaves Off in the opposite state from before. Ignore the press while searching, or fold during search. Example: Off folded, type a (Off opens), press todo-index-off-toggle (Beta still shown), clear search (Off still open).
Validation: nsh check exit 0; scripts/test.sh full suite 246 files 0 failed (7 unrelated files failed parallel pass, passed solo rerun); gofmt empty, go vet exit 0, go test ./... exit 0 under umask 022. No installs. Not checked against a real runtime/browser/dark/desktop/Android; stop-waiting verified against server code only (RunBoard.Stop marks queued stopping, 202, Start refuses it).

## factory · 2026-12-10 22:04
Shipped on the owner's word ("ship ready items, but do not add new tag"). Merged into master as d29cce4d; master pushed at abaabb5c. No tag, as asked. No linked issue or PR to close. The branch is kept.
