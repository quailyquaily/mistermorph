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
