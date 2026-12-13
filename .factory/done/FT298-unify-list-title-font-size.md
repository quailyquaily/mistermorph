---
branch: factory/FT298-unify-list-title-font-size
round: 1
---
# Unify list title font sizes: desktop 14px, mobile 16px

## lyric · 2026-12-13 08:34
The three list screens (topics, settings, jobs) currently disagree on
title font sizes: desktop 14/14/15, mobile 15/14/16. Unify them.

## scope
- `listTitleSize` in `web/console-nsh/components/frame/metrics.ts` becomes
  the single source: desktop 14px, mobile 16px.
- Topics list: switch from the current values to the new spec.
- Settings list (`SettingsPage.tsx:151`, hardcoded 14px): use `listTitleSize`.
- Jobs list: desktop 15px → 14px; keep mobile 16px; update the tests that
  pin these sizes.
- Update the TODO comment in `metrics.ts` and any design doc that states the
  old sizes (e.g. the jobs-list design notes), so docs match code.

## acceptance
- All three lists render titles at 14px on desktop and 16px on mobile,
  verified by reading the rendered styles, not just the source.
- `listTitleSize` is the only place the sizes are defined; no screen
  hardcodes a title size.
- Tests and docs no longer reference the old 14/15/16 split.

## factory · plan · plan · 2026-12-13 10:18
Behaviour: `listTitleSize(mobile)` becomes desktop 14pt / mobile 16pt (`text-sm text-(--text-sm)` / `text-(--text-16)`); the theme needs a `text-16` var or an existing token that reads 16px. Every second-column list row (Topics, Settings, Memories, Contacts cards, Skills) and the Jobs list take their title size from it; no screen hardcodes a title size. Meta lines, group labels and schedules keep their sizes. On a phone a Jobs row keeps two lines and the 24pt leading; on a desktop one line at 14/20 as the other index rows.

Scope: `metrics.ts` (`listTitleSize` + its TODO comment + `text-16` token if missing in `theme.json`), `TopicSidebar.tsx` (`topicTitleClass` comment/sizes), `SettingsPage.tsx:151` (hardcoded `text-sm` → `listTitleSize(true/false)`), `TodoIndex.tsx` (name 15 → 14 desktop, 16 mobile), the jobs design doc `docs/feat/feat_20261210_jobs_list_rework.html` (Sizes table) and any other doc naming the old 14/15/16 split, `tests/list-title-size.test.tsx` (pins) and the topic-title comment in `TopicSidebar.tsx`.

Decisions: (1) A phone's Jobs row title is already 16pt, so only the desktop name changes 15 → 14. (2) The Contacts cards are not list rows: their 15pt desktop name over a 10pt kind stays, as `listTitleSize` already leaves them out; the request names three screens (topics, settings, jobs). (3) `listTitleSize` takes `mobile` and stays a pure class-string function, so no new abstraction. (4) Meta, group labels, schedules and empty-state notes are untouched.

Checking: `nsh check` in `web/console-nsh`; `web/console-nsh/scripts/test.sh tests/list-title-size.test.tsx` and the pages the change touches; the repository `test` (`gofmt`, `go vet`, `go test`) as a whole unchanged.

## factory · 2026-12-13 10:18

## factory · 2026-12-13 10:44
Built. Commit 05d7722c on `factory/FT298-unify-list-title-font-size` (based on origin/master 45bdef3e, no conflicts).

Size: `listTitleSize(mobile)` is now 14pt desktop / 16pt mobile, built from the theme's existing `text-base` (16px), so `theme.json` is unchanged. Settings' section rows (`SettingsPage.tsx:152`) and its search results (`:444`) now use `listTitleSize` instead of hardcoding 14pt; the Jobs name (`TodoIndex.tsx:208`) does too, so desktop goes 15 → 14 and mobile stays 16. Topics and Memories already used it, so only their comments changed. Doc `docs/feat/feat_20261210_jobs_list_rework.html`: sizes table 15/22 → 14/22, mock-up `.name` 15px → 14px, plus a line naming the shared source.

Decisions: (1) the phone's Jobs name was already 16, so only its desktop size moved. (2) Contacts is a card library, not a list row: its 15pt desktop name stays; the request names topics, settings and jobs. (3) The mobile line heights of the index rows and Settings' rows grow with the 16pt text (leading-17-3 / leading-20-8), since the old ones were set for 14–15pt. (4) A job's name keeps its 22pt desktop line, so its row stays one line and 44pt high.

Installs: none.

Tests: `nsh check` passes. Repo `test` (`gofmt`, `go vet`, `go test ./...`) passes. Note: `cmd/mistermorph/skillscmd`'s `TestRemoteSkillInstallMovesTheFetchedFilesIn` fails under the runner's umask 0077 alone (it wants 0755 folders); it fails the same way on a pristine `origin/master` checkout and passes with umask 022, so it is not from this change. Console: `tests/list-title-size.test.tsx` and `tests/font-size.test.tsx` (the latter also pinned the old mobile 15) pass; `settings-page`, `settings-page-sections`, `chat-topics` (one flaky parallel run, clean when rerun alone), `chat-todo-job` and `memories` pass. The new Settings cases read `spanStyle(...).fontSize`, so the sizes are taken from the rendered styles.

Not checked: the Android, iOS and desktop apps; the Settings search results were only read in the headless tests, not in Chrome. The coder also wrote a note under the Claude memory folder (`~/.claude/projects/…/memory/ft298-list-title-size.md`), outside the factory's folders but not in `/tmp`.

## factory · review · 2026-12-13 12:28
head: 05d7722c50bd68c8915a75770c08394e6eddbd37
verdict: pass
notes:
- [P3] web/console-nsh/pages/solo/SoloRows.tsx:365: Solo's "load older" row still hardcodes 14pt at every width while the topic rows beside it now use topicTitleClass (14 desktop / 16 phone); Topics' own older row (TopicSidebar.tsx:455) already uses listTitleSize.
- [P3] web/console-nsh/pages/audit/AuditPage.tsx:600: the Audit page's file list is a second-column list, a screen of its own on a phone, and still hardcodes 14pt, while the new comment at metrics.ts:30 says the size is set there and nowhere else.
- [P3] web/console-nsh/components/todo/TodoFlow.tsx:352: a job's name reads 15pt in the flow view but 14 in the list; the flow cards are not list rows and the request names the jobs list, so this is a nit, not a miss.
notes:
- Request's three screens hold: Topics, Settings (sections and search results), Jobs and Memories all take their title size from listTitleSize; no title size is hardcoded there. The rendered styles were read (Chrome, 1280/981/980/390 wide): topics, settings, memories and jobs are 14px desktop and 16px phone, jobs desktop 15 to 14, phone untouched at 16.
- Line heights match the new sizes (leading-17-3 / leading-20-8 where 16pt text took the 14pt leading); --text-base is 16px in theme.json; the jobs design note no longer states the old split.
- Tests pin the change: this branch's list-title-size and font-size files against master's sources fail on the old sizes (desktop jobs 15, expected 14).
- Contacts cards (15pt desktop name) stay out on purpose: a card library, not a list row, and the request names three screens.

## factory · 2026-12-13 16:02
Shipped. Merged as 94b95d02 "Merge FT298: Unify list title font sizes" into master; tag v0.3.186; pushed atomically. Clean merge. No linked issue or PR; nothing to close. Branch factory/FT298-unify-list-title-font-size kept.
