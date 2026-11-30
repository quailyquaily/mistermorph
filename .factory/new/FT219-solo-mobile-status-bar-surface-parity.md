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
