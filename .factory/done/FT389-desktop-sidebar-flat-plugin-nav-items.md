---
branch: factory/FT389-desktop-sidebar-flat-plugin-nav-items
round: 1
---
# Console desktop sidebar: render plugin nav items flat without a Plugins header or collapse

## factory · 2026-12-29 23:54

Requested by the owner after trying `FT386`:

- On the **desktop sidebar**, the dedicated `PLUGINS` group title, count badge, collapse caret (`PluginsGroupHeader`), and folded-rail single-button `PopoverPicker` (`PluginsRail`) are unnecessary and overly complex.
- Instead, render enabled `"nav"` and `"both"` plugin pages directly as **flat navigation items** in the middle section between the primary workspace pages (`Topics`/`Solo`, `Jobs`, `Contacts`, `Memories`) and the system pages (`Usage`, `Settings`), separated by the top and bottom hairline dividers, with no section header and no group folding — both when the desktop sidebar is expanded and when it is folded to the `52pt` icon rail.
- Leave the **phone** navigation (`MobileBottomNav.tsx`'s dedicated `Plugins` bottom-capsule slot and `BottomSheet`) untouched.

### Current behaviour on `origin/master` (`19f4f9bc1`)

1. `web/console-nsh/components/frame/Sidebar.tsx`:
   - `PluginsGroupHeader` (`:151-219`) renders a `PLUGINS` header row (`nav-plugins-group`) with `nav-plugins-count`, an active-plugin summary chip when folded, and a rotating `PhCaretDown` (`nav-plugins-caret.{folded|open}`) toggling `sidebarPluginsCollapsed`.
   - `PluginsRail` (`:225-305`) collapses all workbench plugins into a single `nav-plugins-rail` `PopoverPicker` trigger whenever the sidebar itself is folded to its `52pt` icon rail (`props.collapsed === true`).
   - `NavList` (`:313-416`) builds `[...primary, plugins-separator, plugins-group | plugins-rail, ...(collapsed || sidebarPluginsCollapsed ? [] : plugins), ...separator, ...system]` and routes `activeId` to `PLUGINS_RAIL_ROW` or `PLUGINS_GROUP_ROW` whenever the plugin rows are hidden.
   - Meanwhile, `NavLink` (`:58-140`) already renders `PluginNavLogo` (`18pt` logo or monogram) cleanly in both expanded mode (`-mx-0.5` aligned with page icons + title) and collapsed `52pt` icon-rail mode (`justify-center px-0` + right-side `<Tip text={props.item.title} placement="right" />`).
2. `web/console-nsh/lib/shell.ts:66-86,598`:
   - Persists `mistermorph.sidebarPluginsCollapsed` (`sidebarPluginsCollapsed`, `setSidebarPluginsCollapsed`, `loadSidebarPluginsCollapsed`), which is only used by `PluginsGroupHeader` in `Sidebar.tsx`.
3. `docs/plugins.md` and `web/vitepress/docs/guide/plugins.md`:
   - Describe the wide-window sidebar as having a collapsible `Plugins` header and a single-button popover when folded to icons.

### What to build

1. **Flatten plugin rows in `web/console-nsh/components/frame/Sidebar.tsx`**:
   - Remove `PluginsGroupHeader`, `PluginsRail`, `NAV_PLUGIN_CHIP`, `PLUGINS_GROUP_ROW`, `PLUGINS_RAIL_ROW`, `MANAGE_PLUGINS_VALUE`, and unused `PopoverPicker` / `trackPopup` / `navigate` imports from `Sidebar.tsx`.
   - In `NavList`:
     - When `plugins().length === 0`: render `props.items` unchanged (`primary`, `nav-separator`, `system`).
     - When `plugins().length > 0`: render `[...primary, plugins-separator, ...plugins(), ...separator, ...system]` as flat `NavLink` rows in **both** expanded (`props.collapsed === false`) and folded-rail (`props.collapsed === true`) sidebar states.
     - Simplify `activeId` to match the active row directly (`plugins().find(isNavItemActive)?.id ?? props.items.find((item) => !item.separator && isNavItemActive(item))?.id ?? null`) so the gliding highlight and `BandEdge` track the active plugin's own row in both expanded and `52pt` rail modes.
   - Keep `PluginNavLogo` (`18pt` logo or title monogram), alphabetical plugin ordering, `splitNavItems`, and `navMotion.ts` page transition ordering unchanged.

2. **Clean up unused collapse state in `web/console-nsh/lib/shell.ts` (keep phone `MobileBottomNav` intact)**:
   - Remove `SIDEBAR_PLUGINS_COLLAPSED_STORAGE_KEY`, `sidebarPluginsCollapsed`, `setSidebarPluginsCollapsed`, and `loadSidebarPluginsCollapsed` from `lib/shell.ts` if nothing else references them.
   - Keep `nav_manage_plugins` in `web/console-nsh/lib/i18n/index.js` because `MobileBottomNav.tsx` still uses it in the phone's `Plugins` sheet.
   - Do **not** change `MobileBottomNav.tsx`.

3. **Update tests and documentation**:
   - Update `web/console-nsh/tests/plugin-nav.test.tsx` to assert the flat desktop sidebar layout:
     - With enabled `"nav"` / `"both"` plugins: flat `nav-plugin-<name>` rows appear in alphabetical order between `nav-plugins-separator` (below `Memories`) and `nav-separator` (above `Usage` and `Settings`), with no `nav-plugins-group` header, count badge, or caret.
     - With the desktop sidebar folded (`setSidebarCollapsed(true)`): each plugin row remains directly clickable on the `52pt` icon rail (`nav-plugin-<name>`) with its `PluginNavLogo` and tooltip rather than a `nav-plugins-rail` popover.
     - With zero `"nav"` / `"both"` plugins: `nav-plugins-separator` is absent.
     - Phone `Plugins` bottom-bar slot and sheet tests continue to pass unchanged.
   - Update the wide-window sidebar description in `docs/plugins.md` and `web/vitepress/docs/guide/plugins.md` to reflect flat plugin rows between two dividers in the sidebar (while keeping the phone `Plugins` slot + sheet description).
   - Run `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`, plus the repository's `test` command.

## factory · plan · 2026-12-30 00:18
Behaviour: desktop sidebar (expanded and 52pt folded rail) renders enabled nav/both plugin pages as flat NavLink rows between primary pages and system pages, separated by nav-plugins-separator below Memories and nav-separator above Usage/Settings; no PLUGINS header, count, caret, popover rail, or group folding. Zero nav/both plugins: nav-plugins-separator absent and items unchanged. Phone MobileBottomNav untouched.
Design: NavList owns ordering; activeId matches the active row directly (plugin row or non-separator item) so highlight/BandEdge track it in both collapsed states. Keep PluginNavLogo, alphabetical ordering, splitNavItems, navMotion ordering. Dead sidebarPluginsCollapsed state removed from lib/shell.ts; nav_manage_plugins kept for the phone.
Scope: Sidebar.tsx, shell.ts dead code, plugin-nav/plugin-canvas tests, docs/plugins.md, vitepress plugins guide (plus comment-only wording updates in PluginNavLogo.tsx and mobile-bottom-nav docs). MobileBottomNav.tsx excluded on purpose.
Decisions: followed the item spec verbatim for testids and layout; adapted activeId only to existing helpers with the same semantics.
Checking: update plugin-nav tests for flat expanded/folded/empty layouts and gone header/rail ids; run nsh check, console test.sh, and the repo test command.

## factory · 2026-12-30 00:18
Built on `factory/FT389-desktop-sidebar-flat-plugin-nav-items` (02dbea8a1, d148d5e08 from origin/master 19f4f9bc1):
- Sidebar.tsx: removed PluginsGroupHeader, PluginsRail, NAV_PLUGIN_CHIP, PLUGINS_GROUP_ROW, PLUGINS_RAIL_ROW, MANAGE_PLUGINS_VALUE and unused PopoverPicker/trackPopup/navigate imports; NavList renders [...primary, plugins-separator, ...plugins(), ...separator, ...system] when plugins exist in both expanded and folded states, props.items unchanged when none; activeId simplified to the active row directly.
- lib/shell.ts: removed SIDEBAR_PLUGINS_COLLAPSED_STORAGE_KEY, sidebarPluginsCollapsed, setSidebarPluginsCollapsed, loadSidebarPluginsCollapsed and its startShell call; nav_manage_plugins kept for MobileBottomNav (unchanged).
- Tests/docs: plugin-nav.test.tsx asserts flat rows between the two separators, folded-rail rows directly clickable, no separator with zero plugins, and gone header/caret/count/popover ids even with a stale mistermorph.sidebarPluginsCollapsed=1 kv; plugin-canvas.test.tsx ordering assertion updated to the separator; docs/plugins.md, vitepress guide, and comment wording in PluginNavLogo.tsx / mobile-bottom-nav.md updated.
Decisions: as in the plan; comment-only cleanups beyond the named docs files.
Installs: none reported by the coder.
Tests: coder ran web/console-nsh/scripts/test.sh - 277 files, 0 failed (279s), incl. plugin-nav and plugin-canvas; manager re-ran `nsh check` (no type errors) and the repo test command `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` - pass.
Not checked: UI was not looked at visually (tests assert layout, ids, order and tooltips); no /tmp paths outside the run tmp were found by the manager snapshot.

## factory · review · 2026-12-30 00:29
head: d148d5e084c89ef77d2175556f71a6bd32d77a26
verdict: pass
notes:
- [P3] Go test first run: TestChannelExampleModule and TestJournalCompactWriteLockDoesNotScaleWithPayloadSize failed once, passed on rerun of the full repo test command; no causal link to this diff.
- [P3] First console run in a throwaway HOME failed to find the Rust default toolchain; with the existing toolchain, nsh check and scripts/test.sh passed (277 files, 0 failed). Manager verified worktree clean, MobileBottomNav.tsx and never paths untouched, diff limited to the 8 planned files, branch merges cleanly with origin/master.


## factory · 2026-12-30 08:46
Shipped: merged into master as b184330a1 (merge commit), tagged v0.3.226, pushed to origin. No linked issue or PR to close. Branch left on origin (ship has no clean step).
