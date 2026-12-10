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
