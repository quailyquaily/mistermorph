---
branch: factory/FT200-theme-picker-grid-and-quiet-settings-row
round: 1
---
# Theme picker: responsive grid and a quieter Settings row

## factory · 2026-11-29 02:41
Recorded from the owner's corrected Morph UI/UX request. Target: quailyquaily/mistermorph only. Queue requirements in new/; no implementation or shipping in this intake.

### Requirements
- The theme picker dialog displays two theme choices per row on mobile and three per row on desktop. Use Morph's existing responsive policy, not a new arbitrary breakpoint. Keep the last partial row natural and all choices reachable without horizontal overflow.
- Make the Settings theme row quieter: do not display light/dark text or a separate Change Theme button. Clicking/tapping the whole theme row opens the picker.
- Preserve a clear Theme label, existing selection feedback inside the picker, current theme selection/persistence behavior, dialog dismissal, focus return and keyboard/accessibility support. Expose the row as one accessible activation target; do not create nested competing controls.
- Preserve supported theme choices. This is not a request to remove light/dark themes, change automatic appearance behavior, introduce a theme system or redesign unrelated Settings rows.

### Related requirements and precedence
- FT163's Settings cleanup is related but does not specify this theme row; retain its unrelated Settings/configuration and metrics behavior.
- No existing numbered Morph item found in the latest board explicitly specifies this theme-picker grid or row. These requirements take precedence over any existing theme-row light/dark label, separate Change Theme action, or conflicting grid layout. Do not rewrite historical done/ items.
- Determine the actual picker/row integration in the current implementation before building; the owner's report defines the desired behavior, not a verified reproduction in this intake.

### Acceptance and regression coverage
- At representative narrow mobile widths there are exactly two columns; at desktop widths exactly three. Test resizing across the existing breakpoint, long theme names, many choices and a final partial row; no clipped cards or horizontal overflow.
- Settings has no light/dark text or separate Change Theme button in the theme row. Activate its label, empty area and trailing area to open the same picker exactly once; Enter/Space and accessible naming work.
- Select a theme, close/reopen the picker and reload: existing persistence and selected-state behavior remain correct. Check dialog focus/dismissal and both light/dark appearances on mobile and desktop.
- Add focused Console tests and run repository-required checks when implemented. No code, test, browser or device validation in this intake.

## factory · plan · 2026-11-29 04:00
Behaviour: Make the whole Settings Theme row one accessible activation target, retaining an explicit Theme label and current-theme information but no scheme badge or separate Change Theme action. Keep the dialog outside the button; preserve dismissal, keyboard operation, selected feedback and persistence. Show two equal-width columns on mobile and three on desktop, reacting to the existing isMobile breakpoint; partial rows stay left-aligned and content remains scrollable.
Scope: Theme picker/row and focused Console regression tests; no unrelated Settings, theme inventory, appearance-policy or configuration changes.
Decisions: Retain light/dark group labels in the dialog, use existing BaseButton/Modal conventions and responsive policy, and replace fixed card preview widths with proportional previews. Long names wrap and empty groups are omitted.
Checking: Add coverage for narrow/mobile/desktop layouts, breakpoint changes, partial rows, long names/many choices, one accessible row, selection and persistence. Run nsh check, the required parallel Console test script and the repository Go gate. Inspect headless browser layout and keyboard/mouse operation; record native/device gaps.

## factory · 2026-11-29 04:00
Built and pushed commit 913c136f on factory/FT200-theme-picker-grid-and-quiet-settings-row; new/ → review/, round 1.
Implemented the responsive 2/3-column grid, proportional previews, one quiet Theme row with explicit label/current theme/description/preview/caret, and a sibling dialog. Removed unused Change Theme translations. Added 16 focused tests and updated existing theme tests. Existing theme choices, selection and persistence remain unchanged.
Installs: none; no manifests or lockfiles changed.
Manager verification: gofmt gate, go vet ./... and go test ./... passed; nsh check passed; scripts/test.sh passed all 183 files, including Chrome image-paste tests (0 failed).
The coder's initial full Console run failed because the absolute TMPDIR exceeded Chrome's socket-path limit. The manager reran the full required script successfully with an equivalent worktree-relative TMPDIR under the same run directory. No test failure remains.
Headless browser inspection reported at widths 320, 390, 980, 981 and 1280, without horizontal overflow; screenshots checked at 320/390/1280 and light/dark at 390/1280. Row edge/label/middle/trailing clicks and Enter/Space opened one dialog; reload retained the selected theme. Long names and many choices checked headless only.
Known unchanged base behaviour: keyboard dismissal restores focus to the row; mouse dismissal leaves focus on the body. Opening Settings at desktop width then narrowing may close the dialog when Settings switches to its section list; opened at phone width the dialog remains open across resizes.
Not checked: physical phones, Android/native desktop/iOS and screen readers.
Process notes: coder reported initial commands before setting TMPDIR and initial nsh checks using the real HOME; a root-level write attempt was denied. A coder-runtime temporary path outside the run directory was recorded for owner-confirmed cleanup, not deleted. No additional top-level /tmp paths were observed by manager snapshots. These paths are operational notes, not committed source paths.

## factory · review · 2026-11-29 04:08
head: 913c136fbcf913968167fc4b70e3867901cc5804
verdict: pass
notes:
- Claude Code reviewed origin/master (324b6c5a)...HEAD, all five changed files, against the request and plan. No qualifying findings; no source edits or commits.
- Required gofmt gate, go vet ./... and go test ./... passed. nsh check passed. scripts/test.sh passed all 183 files, including Chrome image-paste; chat-attachments and dialog-sheet needed the runner's isolated retry and passed. No installs.
- Chrome probes verified 2 columns at 500/980 and 3 at 981/1280, long names and partial rows. Narrow-width tests passed at 320/390/430. Actual Settings row checked at 320 in English, Chinese and Japanese. Selection, persistence/reload and keyboard activation/focus tests passed.
- Head/base comparison confirmed mouse-dismiss focus and desktop-to-mobile Settings resize behaviour are pre-existing, not introduced here.
- Not checked: physical devices, native apps, screen readers, dark-theme visual inspection, backdrop dismissal and runtime search highlighting. No base full-suite run; the two isolated retries are not changed tests.
- Process notes: coder acknowledged initial read-only inspection without TMPDIR and tool help/version commands with real HOME. All checks/tests/probes used throwaway HOME and run-local TMPDIR. Runtime temporary state outside the run directory was recorded for owner-confirmed cleanup, not deleted. Manager snapshots found no new top-level temporary paths. Review worktree remained clean.
- review/ → ready/; nothing merged or shipped.

## factory · 2026-11-29 07:14
Shipped ready/ → done/. Merge commit: cf8949468fff6ffa16f05374046d695c353ff653. Tag: v0.3.148. Atomically pushed master and tag.
Checks: each merge passed nsh check and affected Console tests; final merged base passed Go formatting, go vet ./... and go test ./..., plus the full Console runner (186 files, zero failures, including Chrome). Initial Go launch used a relative TMPDIR incompatible with cgo; rerun with an absolute run-local TMPDIR passed. No code fixes or coder calls were needed in this scheduled ship.
Linked issues/PRs: none. Branch retained (ship configuration does not include clean). Installs: none. Manual/native UI and real-model steering checks were not performed by ship; prior review limitations and advisory notes remain.
