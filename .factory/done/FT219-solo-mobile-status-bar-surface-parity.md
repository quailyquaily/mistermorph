---
branch: factory/FT219-solo-mobile-status-bar-surface-parity
round: 1
---
# Mobile Solo dashboard: match right-sidebar system status-bar treatment

## factory · 2026-11-30 16:59
Recorded by the manager from the owner’s request. This is requirements intake only: add to new/; do not implement, build, review, ship or deploy in this intake. Owner wording and manager-derived acceptance are separated below; no owner signature is impersonated.

### Owner request (translated)
Opening Solo dashboard in the mobile app leaves the system status-bar region white. It seems different from opening the right sidebar using its toggle. These should be consistent.

### Verified current entry points / investigation boundary
- In pages/chat/ChatPage.tsx, the phone Solo dashboard and mobile workspace/right-sidebar panel both render through pages/chat/WorkspacePanel.tsx WorkspaceSheet. The dashboard body uses bg-sidebar; the shared sheet popup uses bg-card, with rightSheetPopupStyle() padding from lib/shell.ts and lib/systemInsets.ts. This suggests inspecting surface ownership across the safe-area padding, not assuming that Solo lacks the shared sheet or safe-area support.
- Compare the actual two toggle/open paths, sheet/backdrop/root surfaces and platform status-bar foreground handling. FT165 already delivered right-sheet inset support; preserve it. Source inspection alone does not establish whether this defect is native window chrome, theme, popup paint, PWA metadata or another cause. Confirm the smallest responsible layer before implementation; no hard-coded platform diagnosis or status-bar height.

### Derived acceptance / implementation guidance
- At the same theme and mobile environment, opening Solo dashboard and the existing right sidebar produces consistent intended coverage/color in the top system status-bar region, with readable system icons/text. Dark appearance must not show an unintended white strip. Light appearance remains readable and consistent as well; do not force everything dark.
- Cover opening, fully open, closing/cancelled dismissal and return to the conversation. On close/navigation/unmount restore the appropriate conversation/system-bar appearance; no stale override leaking to other pages or dialogs. Switching theme while open updates background and foreground together, with no persistent flash/strip left behind.
- Preserve edge-to-edge backgrounds and one safe-area owner for content. Headers and controls remain below system bars/cutouts without double padding; use existing dynamic insets, including orientation changes, not magic heights. Preserve sheet scrolling, keyboard behavior, Back/Escape/backdrop dismissal, toggle exclusivity and See all/topic navigation.
- Prefer a scoped shared-surface fix if the difference is in the common sheet; avoid unrelated modal or platform redesign. Do not regress workspace/sidebar, SidePane, Skill Store, desktop columns or mobile web. Native/PWA adjustments are in scope only if the traced defect requires them.
- Add regression coverage at the responsible surface/lifecycle layer with zero/nonzero safe areas, light/dark/live theme change, open/close/route transitions and both comparison paths. Reproduce and compare actual mobile-app screenshots/device or emulator behavior when available; CSS token assertions/headless tests alone are not proof of native status-bar parity.
- Check portrait/landscape, cutouts/system-navigation modes, keyboard open/closed and desktop/mobile-web regressions as supported. Run configured Go gates, nsh check and scripts/test.sh when implemented. State which Android/iOS/browser/device checks were actually performed and which remain unavailable.

### Intake evidence and verification limits
Read current remote factory_board `93d01242d4087e60d0d6a8796b6d379ef7c70432`, configuration and all numbered-item filenames across board states; checked related FT201/FT215/FT165 and current master `f170616ebf73c0766a1fd04d0a515dc3d273c700` source entry points above. No equivalent new/review/ready item exists at intake. Recheck the base and related shared components before implementation. Source inspection only: no product code changed, no builds/tests or browser/native checks performed in this intake.


## factory · plan · 2026-11-30 19:19
Behaviour: Trace both mobile toggle paths and sheet/native paint. Both sheets paint intended themed surface through system insets with readable icons; dismissal/navigation restores conversation appearance. Live themes and dynamic insets must work without double padding.
Scope: Smallest responsible sheet/Solo surface fix and regression tests. Preserve existing inset owner, scrolling, keyboard, toggle exclusivity, Back/Escape, topic and See all navigation. No general modal redesign.
Decisions: Both paths use WorkspaceSheet with bg-card/rightSheetPopupStyle while Solo body uses sidebar. Investigate safe-area surface mismatch versus native layer; no guessed diagnosis, hardcoded color or height. Native proof unavailable must be reported honestly.
Checking: Responsible-layer regressions for both paths, zero/nonzero/changing insets, light/dark/live themes and lifecycle. Configured Go gates, nsh check and scripts/test.sh. Device/screenshots if available; list unavailable checks.

## factory · 2026-11-30 19:19
Built commit 50d38a76. Solo's phone-sheet dashboard now inherits the common sheet's card surface; wide columns retain sidebar. Browser pixel comparisons across four themes with emulated insets confirm the previous card/sidebar mismatch and uniform fixed paint. Added app-wide statusBar.foreground=auto for Android theme-based status icons, based on nsh source inspection. Existing inset/dismissal/navigation ownership unchanged. Added 11 regression tests and test-console theme switching; PORTING notes document platform limits.

Checks: manager independently reran configured gofmt/vet/test gate, pass. Coder ran nsh check (0.6.0), pass; required parallel scripts/test.sh: 204 files, zero failures after built-in retry; transient settings-integrations-channels also passed standalone (8/8). New tests 11/11; ten fail on base. Existing drawer/workspace tests also pass. No installs or dependency version/lock changes.

Not checked: Android/iOS device/emulator or APK/IPA; native system paint/icon parity remains unverified. Chrome screenshots use emulated insets, not native proof. No real keyboard, runtime changing insets, closing-animation frame inspection, physical mobile browser/PWA or desktop Rust tests. Known upstream nsh 0.6.0 limitation: Android rotation can reset icons to system mode until theme changes/restart; navigation icons still follow system. Review must assess this against acceptance and app-wide foreground scope.

Outside-dir writes reported: Claude harness temporary output and project tool-results/memory notes; shared module cache used. No unmanaged installs. Temporary factory test homes and artifacts removed at run end.


## factory · review · 2026-11-30 19:30
head: 50d38a761a3c20ca2c9fb37a73f4acabb6fc152f
verdict: pass
notes:
- [P3] web/console-nsh/PORTING.md:535-536: Recovery after Android configuration changes requires a light/dark scheme change, not any theme change. nsh 0.6.0 Core::set_appearance returns early for an unchanged scheme. Example traced in runtime source: system dark, Aojashin light, rotate, then select S.P.Q.R. light: white icons remain; switching to Midnight/Bunko or restarting reapplies them. Clarify the documented recovery.

Claude Code reviewed all six changed files against the request/plan and origin/master...HEAD, base/merge-base f170616ebf73c0766a1fd04d0a515dc3d273c700. No P0/P1/P2 findings. Merge-tree confirms clean integration. Sheet-only background change preserves wide-column surfaces and existing inset/lifecycle ownership. App-wide foreground=auto follows app appearance; configuration-change reset is an upstream limitation, not introduced here: base already used system-mode icons.

Validation: configured gofmt/vet/go test gate passed (172 packages); nsh check 0.6.0 passed. Required scripts/test.sh ran 204 files: headless checks passed after runner retry; six Chrome files initially failed due to TMPDIR socket-path length (script exit 1), then all six passed standalone with a shorter relative TMPDIR referring to the same scratch directory, 25/25 tests. Thus no persistent test failure; do not interpret the initial suite command as exit 0. New tests passed 11/11; on a base copy ten fail and the wide-column check passes. Manager inspected validation logs and clean tracked worktree/head. No installs or commits by reviewer.

Residual risks: no Android/iOS device, emulator, APK/IPA, native screenshots, physical mobile web/PWA, real keyboard, live changing insets, closing animation frames or desktop Rust tests. Native parity remains unverified; platform assessment is source-based. Harness tool-results and a harness cwd marker were reported outside dir and recorded locally for owner-confirmed clean only. No outside-dir deletion.

## factory · 2026-12-01 00:03
Shipped on the owner's word ("ship the ready/ items").
- Merge commit bc1518d4 on master; tag v0.3.155, pushed with master (head 1a2bffe5).
- Merged cleanly. Its new tests/right-sheet-ground.test.tsx failed on the merged master in one test: it pressed `id:solo-filter-all`, the filter FT218 (merged just before) replaced with accordion groups. Fixed on master in 9112dcd6, a test-only commit: the test waits for the thread's row in the open group and presses it. The file then passed (11 tests).
- On the merged master with all six items (FT217, FT218, FT219, FT220, FT221, FT223): gofmt, go vet ./... and go test ./... passed (172 packages); nsh check passed; the Console's scripts/test.sh passed, Chrome included (214 files, 0 failed, 500s).
- Linked issues and PRs: none, so nothing to close. Branch kept (clean is not in ship). No installs.
- The review's P3 note stays open (PORTING.md: recovery after an Android configuration change needs a light/dark scheme change).
- Moved ready/ → done/.
