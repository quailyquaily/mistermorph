---
branch: factory/FT260-console-usage-settings-ui-fixes
round: 2
---
# Console UI fixes: Usage page toolbar, Audit and Usage under Settings, unfolded Web console and Logging panels

## lyric · 2026-12-04 22:01

Some UI fixes for the Console (web/console-nsh):

1. The Usage page's top right has two buttons: they need to use the pilled toolbar design (the toolbar pill the chat page has at its top right).
2. Move the Audit entry to the Settings: Settings -> Audit.
3. On the desktop view, move the Settings entry below Usage in the main navigation, and let the two be a group: Settings just replaces the current Audit entry there.
4. Route "settings/runtime": rename it to "settings/usage". Remove the text "The JavaScript heap of this browser tab, not the agent: what the browser says it holds against its limit. The browser may round the figures or renew…" (the whole note). Move "App JS VM" below "Runtime Metrics".
5. Move the content of the advanced Console settings out: no need to fold them. Then move the content of the Web console sign-in row to the "Web console" panel, as its first row.
6. Settings -> System: move the System -> Logs row to the Logging panel, as its first row; then remove the "System" panel.

## factory · plan · 2026-12-05 00:49
Behaviour
- Usage (page key `stats`, `/stats`) shows its two top-right actions as one toolbar pill (`ToolbarPill`), the pill the chat page has: two round icon buttons, "Model prices" (Models, `/models`) and "Coding agents" (coders, `/coders`), no drawn labels, the names as accessible names/tooltips. Without the coders route/CLIs the pill holds Models alone.
- Settings has an Audit section (`/settings/audit`): Settings > Audit. The old `/audit` address redirects to `/settings/audit` for the same agent. Audit mounts in the section's place, outside Settings' scroller, with its own index/ledger/side pane; on phones the section's bar names it and goes back to the sections.
- The desktop main navigation puts Usage (Stats) and Settings in one group; Settings follows Usage, at the entry where Audit was. Audit is no longer a page of the navigation.
- Settings > Status moved from `/settings/runtime` to `/settings/usage` (the old address aliases to it; `/runtime` and `/dashboard` redirect there too). The "browser tab's heap" note is gone in every language; the desktop app's App JS VM card keeps its hint, a browser tab's card has none. The card sits below Runtime Metrics, with the technical details under it.
- The Advanced Console settings are unfolded (the deployment config groups are shown directly), and the "Web Console sign-in" password row is the first row of the Web Console panel.
- Settings > System: the Logs row is the first row of the Logging panel; the System card is removed.

Scope
- Only `web/console-nsh`. Left out: the Go side and the never paths.

Decisions
- Stats keeps its page key `stats`; only its Settings sibling section id changes (`runtime` -> `usage`).
- The Audit section keeps `nav_audit` as its title.

Checking
- `nsh check` in web/console-nsh; `web/console-nsh/scripts/test.sh`; the repo test.
- Not checked: the UI was not opened.

## factory · 2026-12-05 00:49
Built. Commit `24e665e9` on `factory/FT260-console-usage-settings-ui-fixes` (a stopped run of this build left the work uncommitted; it was finished and committed here).
- (1) `StatsPage.tsx` wraps the two actions in `ToolbarPill`; `CoderQuotaButton` uses the new `ToolbarPillButton`. `ToolbarPill.tsx` gains `ToolbarPillButton` (a plain round icon button, its `label` the accessible name and tooltip).
- (2)+(3) Audit is a Settings section (`/settings/audit`, `AuditPage` mounted by `SettingsPage` in the section's place); `navOrder.ts` drops the Audit nav item and puts Settings after Stats; `router.ts` redirects `/audit` to `/settings/audit` (an agent's own address stays with that agent); the `nav.audit` shortcut opens the section.
- (4) Section id `runtime` -> `usage` (`constants.ts`, `store.ts`, `SettingsPage.tsx`; `/runtime` and `/dashboard` redirect, `runtime` alias kept); the `runtime_vm_hint_browser` key removed in all languages; `RuntimePanel.tsx` moves the App JS VM card below Runtime Metrics with the technical details under it.
- (5) `ConsoleSection.tsx` drops the `Fold`; `ConfigSettingsPanel` gained a `lead` row, and the Web Console sign-in row (`ConsolePasswordPanel`, now a `SettingRow`) is that panel's lead.
- (6) `SystemSection.tsx` moves the Logs row into the Logging group as its lead and drops the System card.

Test result
- `nsh check` (web/console-nsh): pass.
- `web/console-nsh/scripts/test.sh`: 227 files, 1 failed — `scripts/color-steps.test.mjs` on `components/chat/ChatModeMenu.tsx:124 bg-background`, a file this item does not touch; it fails the same on `origin/master` (pre-existing). Every file this item touches passes (audit, keyboard-shortcuts, mobile-*, nav-motion, settings-page-*, stats-coder-quota).
- Repo test (`gofmt -l` + `go vet ./...` + `go test ./...`): pass.
- Not checked: no UI was opened.
- Installs: none. Written outside the worktree and `$TMPDIR`: scratch `/tmp` entries left by tools (recorded in the run's `outside`).

## factory · review · 2026-12-05 01:03
head: 24e665e98c1acb0cc7fcbf24f6c1263581e03cb0
verdict: fix
fix:
- [P1] web/console-nsh/pages/settings/SettingsPage.tsx:570 (with pages/audit/AuditPage.tsx:972): Audit is mounted whole beside Settings' own 310pt section list, so its ledger loses 310pt at every desktop width; with an event open (384pt side pane) the ledger is about 68pt at a 1280 window and 2pt at the desktop app's 1000 minimum (378/98 on base). Make Audit fit the section's width — e.g. fold its file index into the ledger's head below a container width, or open the event pane as an overlay/sheet when the ledger would fall under a usable minimum — and add a test at 1000 and 1280 that asserts a minimum ledger width with the pane open; the new test in tests/settings-page-sections.test.tsx only checks the column order.
notes:
- [P3] web/console-nsh/components/shared/ToolbarPill.tsx:76: ToolbarPillButton always attaches a tooltip while ToolbarPillToggle has `plain` for phones; Usage's pill also shows in the phone bar — consider the same switch.

## factory · 2026-12-05 01:49
Fixed the review's P1. Commit `fe0c4bdb` on `factory/FT260-console-usage-settings-ui-fixes`.
- `AuditPage.tsx` measures the page's own width (`audit-page` `onLayout`), the width Settings leaves it beside the 310pt section list. The file index stays beside the ledger only where the index, the ledger (>=360pt) and an open event pane (384pt) all fit; otherwise it folds into the ledger's head as a `SelectField` of the logs and Tasks (`audit-index-select`) and the ledger takes the full width (a 1280 or 1000 window; `pageWidth - 310 - 8 < 360 + 384`).
- The event `SidePane` is a column while the ledger keeps its 360pt beside it, and a drawer over the page where it would not (a 1000 window: `ledgerRoom - 384 < 360`). At 1280 the ledger keeps 370pt with the pane open as a column, so an event no longer collapses it.
- Tests: `settings-page-sections.test.tsx` asserts the ledger's width with an event open at 1000, 1280 and 1800 and the index folded/kept; `audit.test.tsx` and `chat-waiting-answer.test.tsx` (which press the index's rows) run in a window with room for the index.
Test result
- `nsh check` (web/console-nsh): pass.
- `WEB_TESTS=0 web/console-nsh/scripts/test.sh tests/audit.test.tsx tests/settings-page-sections.test.tsx tests/chat-waiting-answer.test.tsx`: 3 files, pass (`chat-waiting-answer` failed beside the others and passed on its own, the script's flake retry).
- Repo test (`gofmt -l` + `go vet ./...` + `go test ./...`): pass.
- Not checked: no UI was opened. Installs: none.

## factory · review · 2026-12-05 02:04
head: fe0c4bdbd1ee21fc3a672c2cb31fb3728132144f
verdict: pass
notes:
- Reviewed `origin/master...HEAD` (32 files, `web/console-nsh`) with the review-code skill. All six requests met; the round-2 P1 (Audit's ledger squeezed beside Settings' section list) is fixed — a probe across 981–1700pt windows showed the ledger never falls under 360pt with an event open (index folds to a select below ~1572, event pane a drawer below ~1280), and the changed tests pass.
- One suite test fails, `scripts/color-steps.test.mjs` on `components/chat/ChatModeMenu.tsx:124 bg-background`; it fails identically on `origin/master` and is not caused by this change (came in with cbcca276). Not a finding here.
- Not checked: no real browser / desktop app; the folded index select's look and the sign-in row inside the Web Console card are unverified visually. Installs: none.

## factory · 2026-12-05 07:05
Shipped. Merged into `master` at `a63ed508`, tagged `v0.3.169`. Moved to `done/`.
- No linked issue or PR; nothing closed.
