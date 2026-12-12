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
