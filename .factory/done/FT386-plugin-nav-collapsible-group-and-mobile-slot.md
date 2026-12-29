---
branch: factory/FT386-plugin-nav-collapsible-group-and-mobile-slot
round: 1
---
# Console plugin navigation: collapsible Plugins group in the sidebar and dedicated Plugins slot on phones

## lyric · 2026-12-29 11:04

Owner, in their words:

> 「nav 的位置不咋好，移动和桌面的位置都不咋好。」
>
> 「提交到 new/」
>
> 「设计稿不用提，描述清楚即可」

This specifies Option A from the navigation redesign: enabled `canvas.surface` `"nav"` and `"both"` plugins move out of the tail below `Settings` into a collapsible middle `Plugins` group in the desktop sidebar (collapsing to a single rail trigger with a `PopoverPicker` when the sidebar is folded to `52pt`), and into an on-demand `Plugins` slot + `BottomSheet` in the phone's bottom capsule so `More` returns to its four built-in pages. No mockup is committed; this item is the full spec.

## Current behaviour (read on `origin/master` `9dcee8b29`)

Built-in navigation order lives in `web/console-nsh/lib/navOrder.ts:5-17`:

- primary workspace pages: `/chat` (`Topics` / `Solo`), `/todo` (`Jobs`), `/contacts` (`Contacts`), `/memories` (`Memories`);
- one separator `{ id: "__sep_primary", separator: true }`;
- system group: `/stats` (`Usage`) and `/settings` (`Settings`, `// Usage and Settings are one group`).

`extractNavPlugins` (`web/console-nsh/lib/shell.ts:341-353`) reads `/settings/plugins` (returned alphabetically by `name` from `internal/plugins/store.go:157`) and keeps items with `enabled === true && canvas && (surface === "nav" || surface === "both")`. `navItems` (`lib/shell.ts:379-408`) then `.push(...)`es every matching plugin onto the end of `base` after `/settings`, with no separator or group header and `icon: "PhPuzzlePiece"`. Five shipped plugins (`board`, `lead`, `rearview`, `sprint`, `swarm`) declare `"surface": "both"`.

On desktop (`web/console-nsh/components/frame/Sidebar.tsx:46-191,248-338`):

1. **Inverted hierarchy**: plugin workbenches render inside the `Usage + Settings` group below `Settings`, breaking `Settings` as the bottom anchor of the sidebar.
2. **Unbounded top-level growth**: every plugin takes a full `42pt` top-level row (`NAV_ROW = 42`, `:73,249`). With the five shipped `"both"` plugins enabled, plugin rows already outnumber the four primary workspace pages and push the sidebar into `EdgeScroll` on shorter windows, with no way to collapse plugins while keeping the sidebar unfolded.
3. **14pt logos and identical folded-rail fallbacks**: `NavLink` renders `PluginLogo` at `size={14}` (`:91-105`), and any plugin without `logo_hash` (`plugins/lead` ships no `logo.png`) falls back to a bare `PhPuzzlePiece`. Folded to `SIDEBAR_COLLAPSED_WIDTH = 52` (`lib/shell.ts:29`), multiple no-logo plugins become a stack of identical puzzle icons distinguishable only via hover tooltips.
4. **Inconsistent page motion**: `/plugins/:plugin` is not in `NAV_TAB_PATHS` (`lib/navOrder.ts:16`), so `navPosition` (`lib/navMotion.ts:58-72`) returns `tab: -1` and `classifyPageMotion` (`:82-101`) falls back to `"forward"` push motion even when `goTo` passes `{ tab: true }`.

On phones (`web/console-nsh/components/frame/MobileBottomNav.tsx:95-134,296-314,533-590`):

1. **Buried at the bottom of `More`**: `PRIMARY_PAGE_PATHS` fixes `["/chat", "/todo"]` (`:95`), and `moreItems` (`:123-125`) strips separators (`!item.separator`) and flattens `Contacts`, `Memories`, `Usage`, `Settings`, and all `nav|both` plugins into one ungrouped list inside the `62%`-max-height `More` sheet (`SHEET_MAX_SHARE = 0.62`, `mobileBar.tsx:156`). Plugins sit at rows 5–9+ below `Settings`, requiring `More → scroll → tap`.
2. **Degraded active capsule slot**: when a plugin page is open (`/e/:endpoint_ref/plugins/:plugin` has `mobileBottomNav: true`, `lib/router.ts:169`), `moreIcon()` (`MobileBottomNav.tsx:541`) reads `moreCurrentItem()?.icon` (`"PhPuzzlePiece"`), replacing `More`'s `PhSquaresFour` with a generic puzzle glyph rather than the plugin's logo while overloading the `More` slot with plugin state.

## What to build

### 1. Split built-in and plugin nav lists + collapse/sheet state (`web/console-nsh/lib/shell.ts`)

- Stop pushing dynamic plugin entries after `/settings` in `navItems`. Keep `navItems` for the built-in `NAV_ITEMS_META` entries (`Topics`/`Solo`, `Jobs`, `Contacts`, `Memories`, `__sep_primary`, `Usage`, `Settings`), and export `pluginNavItems = computed<NavItem[]>(...)` for the current endpoint's enabled `surface: "nav" | "both"` plugins (same `/settings/plugins` source, alphabetical order, `/plugins/${encodeURIComponent(entry.name)}` `pagePath`, `plugin: entry.name`, `logoHash: entry.logoHash`).
- Split or slice built-in items cleanly for the desktop sidebar into primary rows (before `__sep_primary`) and system rows (after `__sep_primary`: `Usage`, `Settings`), while `MobileBottomNav`'s `moreItems` continues to derive the four built-in secondary pages (`Contacts`, `Memories`, `Usage`, `Settings`, `!item.separator`).
- Add persistent desktop Plugins group collapse state:
  - storage key: `"mistermorph.sidebarPluginsCollapsed"` (`"1"` collapsed, `"0"` / absent expanded; default `false`);
  - export `sidebarPluginsCollapsed()`, `setSidebarPluginsCollapsed(next: boolean)` (configuring a `180–200ms` `LayoutAnimation` ease when `!reduceMotion()`, matching `setSidebarCollapsed`), and load it in `startShell()`.
- Add phone Plugins sheet state symmetrical with `mobileMoreOpen`:
  - export `mobilePluginsOpen()`, `setMobilePluginsOpen(open: boolean)`, `closeMobilePlugins()`;
  - close it in `goTo`, `switchEndpoint`, `goOverview`, on route change in `startShell()`, and whenever `!isMobile()` or `pluginNavItems().length === 0`. Opening `More`, `Agents`, or `Plugins` closes the other two sheets.

### 2. Desktop sidebar: middle `Plugins` group and 52pt rail `PopoverPicker` (`web/console-nsh/components/frame/Sidebar.tsx`)

- **Zero enabled `nav|both` plugins (`pluginNavItems().length === 0`)**:
  - Render the sidebar identically to today: primary rows → `nav-separator` → system rows (`Usage`, `BeforeRuntime`, `Settings`). No `Plugins` header, rail icon, or extra separator appears, preserving exact resting coordinates (such as `id:nav-separator` at `[14, 245, 185, 1]` in `tests/sidebar-edge-arcs.test.tsx:96,222`).
- **One or more enabled `nav|both` plugins (`pluginNavItems().length > 0`)**:
  - Place the plugins section **between `Memories` and `nav-separator` (`Usage` / `Settings`)**, preceded by its own hairline (`testID="nav-plugins-separator"`, same `h-px bg-mainnav-line my-3 mr-px ${collapsed ? "ml-2.5" : "ml-3.5"}` geometry as `nav-separator`). `nav-separator` stays the single hairline immediately above `Usage`, and `Settings` always anchors the bottom of the list.
  - **Unfolded sidebar (`!sidebarShowsCollapsed()`, `200pt`)**:
    - Render a disclosure header row `testID="nav-plugins-group"` (`role="button"`, `accessibilityLabel={t("settings_plugins_title")}`, `accessibilityState={{ expanded: !sidebarPluginsCollapsed() }}`, `onPress={() => setSidebarPluginsCollapsed(!sidebarPluginsCollapsed())}`):
      - Left: `font-mono text-(--text-11) font-medium uppercase tracking-[0.11em]` label `t("settings_plugins_title")`, plus a compact mono count pill (`pluginNavItems().length`).
      - Right: `PhCaretDown` (`12–14pt`), rotated `-90deg` while collapsed.
      - **When expanded (`!sidebarPluginsCollapsed()`)**: header is `min-h-8 px-3.5` (`hover:bg-mainnav-hover`, `text-mainnav-muted`), followed by the plugin `NavLink` rows (`min-h-[42px]`, `testID="nav-plugin-<name>"`). An active plugin row reports its centre `y` to `Sidebar`'s `rowCenter` (`BandEdge`) just as built-in rows do.
      - **When collapsed (`sidebarPluginsCollapsed()`)**: plugin rows are not rendered. If a plugin route is currently active (`activePlugin = pluginNavItems().find(isNavItemActive)`), `nav-plugins-group` expands to `min-h-[42px]` (`NAV_ROW`), uses `text-mainnav-foreground` (`hover:bg-transparent focus:bg-transparent`), displays `activePlugin`'s `14pt` logo/monogram and `activePlugin.title` (`numberOfLines: 1`) inline before the caret, and **tracks its own centre `y` for `BandEdge`** so the sidebar's active selection band settles on the collapsed `Plugins` header rather than disappearing.
  - **Folded sidebar (`sidebarShowsCollapsed()`, `52pt`)**:
    - Instead of stacking N plugin icons in the `52pt` rail, render a single `min-h-[42px]` centered rail button `testID="nav-plugins-rail"` between `nav-plugins-separator` and `nav-separator`.
    - When a plugin route is active, `nav-plugins-rail` is selected, tracks its centre `y` for `BandEdge`, shows `activePlugin`'s `18pt` logo/monogram, and sets its tooltip to `${activePlugin.title} · ${t("settings_plugins_title")}`. Otherwise it shows a `14pt` `PhPuzzlePiece` in `mainnav-muted` with tooltip `t("settings_plugins_title")` (suppressed while its popover is open).
    - Pressing `nav-plugins-rail` opens `PopoverPicker` (`components/shared/PopoverPicker.tsx`, matching `AgentSwitcher.tsx` so GPUI/GTK/Web scroll and keyboard handling work identically, `testID="nav-plugins-popover"`, `preferred="bottom"`, `align="start"`):
      - `sectionLabel={t("settings_plugins_title")}`;
      - `items`: one `PickerItem` per `pluginNavItems()` entry (`value: item.id`, `label: item.title`, `icon` rendering the `18pt` plugin logo/monogram, `testID: "nav-plugins-option-" + item.plugin`);
      - `value`: active plugin item `id` (or `""`);
      - `filterPlaceholder`: enabled when `pluginNavItems().length > 8`;
      - `footer`: one action item (`value: " manage"`, `label: t("nav_manage_plugins")`, `PhGearSix` icon, `testID: "nav-plugins-manage"`) that navigates to `endpointRoutePath(selectedRef, "/settings/plugins")`.

### 3. Nav plugin logo sizing and monogram plate fallback (conflict-free with `FT385`)

- Size `PluginLogo` in navigation surfaces so artwork is legible while staying proportional to row text:
  - desktop sidebar `NavLink` & folded rail popover rows & active rail icon: **`18pt`** (was `14pt`); collapsed group header inline active chip: **`14pt`**;
  - phone `Plugins` sheet `NavLink` rows: **`20pt`** (was `16pt`);
  - phone bottom capsule active `Plugins` slot glyph: **`22pt`** inside a `24×24pt` icon box.
- **No-logo monogram fallback**: for a plugin without `logoHash` (or before its image decodes), pass a caller-supplied `fallback` element to `<PluginLogo ... fallback={...} />` (`components/plugins/PluginLogo.tsx:28,155-176`) that draws a rounded-square plate (`cornersClass(fittingRadius(RADIUS.control, size))`, `bg-logo border border-line`) with the uppercase first letter/grapheme of `item.title` in `font-mono font-semibold text-logo-foreground` (`10pt` at `14–18pt`, `11pt` at `20–22pt`; fall back to a `PhPuzzlePiece` on the same `bg-logo` plate only when `title` has no letter or digit). Using `PluginLogo`'s existing `fallback` prop avoids modifying `PluginLogo.tsx` and stays conflict-free with `FT385`.

### 4. Phone bottom navigation: dedicated `Plugins` slot and `BottomSheet` (`MobileBottomNav.tsx` & `CapsuleBar.tsx`)

- **Captioned custom glyphs in `CapsuleNav` (`web/console-nsh/components/shared/CapsuleBar.tsx:157-188,227-230`)**:
  - Today line 227 renders `slot().glyph!()` directly and bypasses `face()`, because `AGENT_SLOT` has `caption: undefined`. Update `face(slot, selected)` and line 227 so that when `captioned() && slot().caption !== undefined`, `face()` renders `slot.glyph ? slot.glyph() : icon(slot, selected)` above the animated caption `<Text>`, while a glyph slot without `caption` (`AGENT_SLOT`) still renders `slot().glyph!()` alone. All `probeCapsuleFaces` notifications and `AGENT_SLOT` portrait metrics remain unchanged.
- **`MobileBottomNav` capsule slots (`web/console-nsh/components/frame/MobileBottomNav.tsx:533-590`)**:
  - When `pluginNavItems().length === 0`: keep the exact 4 slots (`mobile-nav-chat`, `mobile-nav-todo`, `mobile-nav-more`, `mobile-nav-agent`).
  - When `pluginNavItems().length > 0`: insert `PLUGINS_SLOT` (`id = "plugins"`, `testID = slotTestID("mobile-nav-plugins")`) between `Jobs` (`/todo`) and `More`, forming 5 slots (`Topics`/`Solo`, `Jobs`, `Plugins`, `More`, `Agent`). `mobileNavSlots` (`mobileBar.tsx:78-84`) already divides width across `slots().length` (`69pt` expanded / `60pt` compact on `390pt`; `63pt` / `60pt` on `360pt`; `55pt` on `320pt`).
  - `activeSlot()` selects `PLUGINS_SLOT` when `mobilePluginsOpen()` is true or when `activePluginItem` (`pluginNavItems().find(isActive)`) is non-null (unless `agentMenuOpen()` or `mobileMoreOpen()` is open over it).
  - `PLUGINS_SLOT` appearance:
    - when `activePluginItem` is non-null: `caption` is `activePluginItem.title`, `label` is `${activePluginItem.title} · ${t("settings_plugins_title")}`, and `glyph` renders a `24×24pt` centered view holding the `22pt` `PluginLogo` (with monogram fallback);
    - otherwise: `icon: "PhPuzzlePiece"`, `caption: t("settings_plugins_title")`, `label: t("settings_plugins_title")`.
  - `moreItems` excludes `plugin` items (`!item.separator && !item.plugin && !PRIMARY_PAGE_PATHS.includes(item.pagePath)`), restoring `More` strictly to `Contacts`, `Memories`, `Usage`, `Settings`. `More` never shows a plugin title or `PhPuzzlePiece`.
- **`Plugins` `BottomSheet` (`MobileBottomMenus`, `MobileBottomNav.tsx:287-344`)**:
  - Mount a `BottomSheet` with `open={mobilePluginsOpen() && pluginNavItems().length > 0}`, `label={t("settings_plugins_title")}`, `onClose={closeMobilePlugins}`, `testID="mobile-plugins"`, reporting `onSheetLayout?.("mobile-plugins", frame)` and `onSheetProgress?.("mobile-plugins", progress, open)`.
  - Inside `<Scroll class="shrink" style={{ maxHeight: contentMax }} testID="mobile-plugins-scroll">`:
    - `<NavList items={pluginNavItems()} mobile onNavigate={navigateTo} testPrefix="mobile-plugins" />` (producing `testID="mobile-plugins-plugin-<name>"` with `20pt` logo/monogram and sliding selection highlight);
    - a `border-t border-line-soft` footer row with a `min-h-11 px-4` button (`testID="mobile-plugins-manage"`, `PhGearSix` `16pt` + `t("nav_manage_plugins")`) that closes the sheet and navigates to `endpointRoutePath(endpointState.selectedRef, "/settings/plugins")`.

### 5. Page transition ordering (`web/console-nsh/lib/navMotion.ts`)

- Keep `NAV_TAB_PATHS` indices `0..5` unchanged (`/chat`: `0`, `/todo`: `1`, `/contacts`: `2`, `/memories`: `3`, `/stats`: `4`, `/settings`: `5`).
- In `navPosition(path)` (`lib/navMotion.ts:58-72`), match `/plugins/:plugin` (`parts[0] === "plugins" && parts.length >= 2`) and return `{ tab: 3.5, depth: Math.max(0, parts.length - 2), frame }`, placing plugins between `Memories` (`3`) and `Usage` (`4`).
- In `classifyPageMotion` (`:82-101`), when `a.tab === 3.5 && b.tab === 3.5 && a.depth === 0 && b.depth === 0` for two distinct plugin paths, return `pagePathOf(to) > pagePathOf(from) ? "tab-forward" : "tab-back"` so switching between two plugin workbenches animates as a peer tab transition.

### 6. Strings and documentation

- `web/console-nsh/lib/i18n/index.js`: add `nav_manage_plugins` in all 7 locales (`en`: `"Manage plugins"`, `zh`: `"管理插件"`, `ja`: `"プラグインを管理"`, `zh-TW`: `"管理外掛"`, `es`: `"Gestionar complementos"`, `ko`: `"플러그인 관리"`, `fr`: `"Gérer les extensions"`).
- Update `docs/plugins.md`, `web/vitepress/docs/guide/plugins.md`, and `docs/console/mobile-bottom-nav.md` to describe the desktop `Plugins` sidebar section and the phone's on-demand 5th `Plugins` capsule slot.

Out of scope, unchanged: Topic Canvas (`pages/chat/topicCanvas.ts`, `TopicPluginsDialog.tsx`, `WorkspacePanel.tsx`), `/e/:endpoint_ref/plugins/:plugin` (`PluginCanvasPage.tsx`, `router.ts:169` `mobileBottomNav: true`, Android/iOS root-back to `/chat`), plugin manifest schema, and all Go backend code. Installed `topic`, `nav`, and `both` plugins need no migration.

## Known trade-offs (accepted with the design)

- With ≥1 enabled `nav|both` plugin on a `320pt`-wide phone, each expanded capsule slot narrows from `69pt` (4 slots) to `55pt` (5 slots) — still above the `44pt` minimum press target, while long plugin captions truncate to one line or fit via `adjustsFontSizeToFit`.
- Collapsing the desktop `Plugins` group hides individual plugin rows behind one disclosure click until expanded again, trading immediate 1-click visibility for bounded sidebar height when many plugins are installed.

## Acceptance

- **Desktop order & grouping**: with `nav` and `both` plugins enabled, `nav-plugin-*` rows render below `nav-memories` and above `nav-separator` / `nav-stats` / `nav-settings`; `topic`-only and disabled plugins do not appear. With zero `nav|both` plugins enabled, `nav-plugins-group`, `nav-plugins-separator`, and `nav-plugins-rail` are absent, and `tests/sidebar-edge-arcs.test.tsx` passes unchanged.
- **Desktop group collapse & `BandEdge` active tracking**: pressing `nav-plugins-group` collapses the plugin rows and persists `"1"` to `mistermorph.sidebarPluginsCollapsed`; when collapsed while `/e/<ref>/plugins/<name>` is active, `nav-plugins-group` displays the active plugin's title/chip and `BandEdge` receives a non-null active centre aligned with `nav-plugins-group`'s vertical midpoint.
- **Desktop folded `52pt` sidebar**: when folded, individual `nav-plugin-*` rows are replaced by the single `nav-plugins-rail` button; pressing it opens `nav-plugins-popover`, selecting `nav-plugins-option-<name>` navigates to `/e/<ref>/plugins/<name>`, and `nav-plugins-manage` opens `/e/<ref>/settings/plugins`.
- **Logo sizing & monogram fallback**: a `nav|both` plugin with `logo_hash` lays out an `18 × 18pt` logo in desktop `NavLink` (`20 × 20pt` in mobile `Plugins` sheet, `22 × 22pt` in the active mobile capsule slot); a plugin without `logo_hash` renders its uppercase initial monogram on the `bg-logo` rounded-square plate instead of a bare `PhPuzzlePiece`.
- **Phone capsule & `Plugins` sheet**: with `nav|both` plugins enabled on a phone viewport (`390×844` and `320×640`), the capsule renders `["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-plugins", "mobile-nav-more", "mobile-nav-agent"]` in `x` order; pressing `mobile-nav-plugins` opens `mobile-plugins-sheet` listing `mobile-plugins-plugin-*` and `mobile-plugins-manage`, while `mobile-more-sheet` lists only `Contacts`, `Memories`, `Usage`, `Settings` (no plugins). While `/e/<ref>/plugins/<name>` is active, `mobile-nav-plugins` carries the active highlight and plugin caption/logo, and `mobile-nav-more` stays `"More"`. With zero `nav|both` plugins enabled, `mobile-nav-plugins` is absent (4 slots).
- **Page motion**: `navPosition("/e/default/plugins/board")` returns `tab: 3.5, depth: 0, frame: "shell"`, existing `tests/nav-motion.test.tsx` indices `0..5` remain unchanged, and `classifyPageMotion` produces `tab-forward` / `tab-back` between built-in tabs and `/plugins/:plugin` as well as between two distinct `/plugins/:a` and `/plugins/:b` pages.
- **Topic Canvas untouched**: `TopicPluginsDialog` and `WorkspacePanel` continue to offer `topic` and `both` plugins and exclude `nav`-only plugins (`tests/plugin-canvas.test.tsx` FT377 suite updated for the new nav placement and passing).
- `nsh check` and `web/console-nsh/scripts/test.sh` pass.

## factory · plan · 2026-12-29 12:01

Built from `origin/master` `9dcee8b29` on `factory/FT386-plugin-nav-collapsible-group-and-mobile-slot`. The item is the full spec (no mockup); this plan follows it section by section.

**Behaviour**
- Desktop sidebar: built-in rows keep today's order and resting coordinates with zero enabled `nav|both` plugins (no Plugins header, rail button or extra separator). With plugins, a collapsible middle `Plugins` group sits between `Memories` and the `Usage`/`Settings` separator; `Settings` stays the bottom anchor. Collapsing the group hides plugin rows but, while a plugin page is active, the header shows that plugin's logo/monogram and title and carries the selection band. Folded to the 52pt rail, the group becomes one `nav-plugins-rail` button opening a `PopoverPicker` (options navigate to the plugin page; the footer action opens Settings → Plugins).
- Phone: with plugins, the bottom capsule gains a dedicated 5th `Plugins` slot between Jobs and More opening a `Plugins` BottomSheet; More returns to Contacts/Memories/Usage/Settings only. With zero plugins the capsule keeps the exact 4 slots. While a plugin page is open, the Plugins slot carries the plugin's caption/logo and More stays "More".
- No-logo plugins show an uppercase initial monogram plate (via `PluginLogo`'s existing `fallback` prop) instead of a bare puzzle icon. Plugin pages sit at nav tab 3.5 between Memories and Usage for page-motion ordering.
- Empty/error/first-run: no enabled plugins → identical to today on both form factors; group collapse persists under `mistermorph.sidebarPluginsCollapsed` (default expanded).

**Design** — `shell.ts` owns the split: `navItems` stays built-in-only, new `pluginNavItems` carries the enabled `nav|both` plugins for the current endpoint; `Sidebar.tsx` consumes primary/system slices plus the Plugins group/rail; `MobileBottomNav.tsx` consumes `pluginNavItems` for the slot/sheet and excludes plugins from `moreItems`. `CapsuleBar.face()` renders a captioned glyph slot's glyph above its caption (the uncaptained agent portrait is unchanged). Invariants: zero-plugin layouts byte-identical coordinates; opening More/Agents/Plugins closes the other two; the Plugins sheet closes on navigation, endpoint switch, overview, non-mobile, or zero plugins; `NAV_TAB_PATHS` indices 0–5 unchanged.

**Scope** — in: `lib/shell.ts`, `components/frame/Sidebar.tsx`, `components/frame/MobileBottomNav.tsx`, `components/shared/CapsuleBar.tsx`, new `components/plugins/PluginNavLogo.tsx`, `lib/navMotion.ts`, `lib/i18n/index.js` (`nav_manage_plugins`, 7 locales), docs (`docs/plugins.md`, `web/vitepress/docs/guide/plugins.md`, `docs/console/mobile-bottom-nav.md`), tests. Out: Topic Canvas, plugin routing/`mobileBottomNav`, manifest schema, all Go code, `PluginLogo.tsx` itself.

**Decisions** — where the spec's prop/test-id names differ from the real components, the coder maps to the real API (`placement`/`label`/`PickerItem.title`; popover test ids are `nav-plugins-popover-*` because `PopoverPicker` puts its testID on the trigger) and notes each mapping in the report below. Plugins are also name-sorted client-side so order does not depend on the server.

**Checking** — `nsh check` in `web/console-nsh`; Console suite only via `web/console-nsh/scripts/test.sh`; Go gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`. New `tests/plugin-nav.test.tsx` covers the acceptance list; `tests/nav-motion.test.tsx` gains the plugin-tab case; the FT377 suite in `tests/plugin-canvas.test.tsx` is updated for the new placement; `tests/sidebar-edge-arcs.test.tsx` must pass unchanged.

## factory · 2026-12-29 12:01

Built and pushed `factory/FT386-plugin-nav-collapsible-group-and-mobile-slot` (`f5fb0764c` code+tests, `fbba9fa00` docs) on `origin/master` `9dcee8b29`. No `never` path changed; `PluginLogo.tsx` untouched (monogram plate is the new `PluginNavLogo.tsx` passed as `fallback`).

Decisions taken where the spec left openings: rail trigger carries `nav-plugins-rail` and popover parts are `nav-plugins-popover-*` (the picker puts its testID on the trigger, so there is no bare `nav-plugins-popover` element); rail "selected" is the inner `nav-plugins-rail-face.current`/`.idle`; spec props `preferred`/`sectionLabel` map to the picker's `placement`/`label`, `PickerItem.label` is `title`; a 1pt invisible `sidebar-band-center` marker was added so tests can read the band position; the 18pt sidebar logo gets a −2pt side margin so plugin titles align with built-in titles; a captioned glyph slot keeps the press fill (only the bare portrait has none); plugins are name-sorted client-side too; the rail filter above eight plugins reuses existing filter/empty strings; both "Manage plugins" rows navigate with `{ tab: true }`; the group header uses `focus-visible` so it does not stay lit after a mouse press. Kept as specified even though, with an active plugin, `Rearview Mirror` truncates at 200pt width (label + count pill + logo + caret leave ~55pt for the title) — dropping the count pill in that state would free ~26pt; owner may want to look.
Side effect for test authors: the header is a pressable labelled "Plugins", so `app.press("Plugins")` is ambiguous when nav plugins exist; the one affected test now presses `text:/^Plugins$/`.

Installs: none beyond what the repo pins (`nsh check` fetched TypeScript 7.0.2 into a throwaway HOME).

Tests: `nsh check` pass; `JOBS=12 web/console-nsh/scripts/test.sh` pass (276 files, 0 failed); Go gate pass (186 packages) — coder run, and manager re-run of gofmt+vet+`go test ./...` passes (one unreproduced `FAIL` line on the first combined run, gone on two clean re-runs; no failing package named). Manager's own `nsh check` could not run (throwaway HOME has no Rust toolchain for `nsh-extra`); the coder's pass on the committed tree stands.

Not checked: real logo artwork (fixture and headless runs serve no decodable image; sizes verified by layout only — screenshots at 390/320pt were looked at), native GTK/GPUI/Android/iOS runtimes, hover/focus/tooltip behaviour, the 200ms fold animation, and whether a slide between two plugin pages is visible (motion classification returns the specified tab motion, but the page host keys both plugin pages as one instance). UI was looked at in Chrome screenshots, not in the native apps.
Paths written outside the worktree/TMPDIR: coder session notes under `~/.claude/projects/…/memory/ft386-plugin-nav.md` (+ one `MEMORY.md` line); `tests/test.sh`'s own short `/tmp/nsh.XXXXXX` symlink (created and removed by the script). No new `/tmp` paths from the manager's verify run.
## factory · review · 2026-12-29 12:12
head: fbba9fa00015705e3655deaa33cb7c2911345a32
verdict: pass
notes:
- [P2] web/console-nsh/lib/navMotion.ts:100: the classifier correctly returns tab-forward between two plugin pages on the same endpoint, but lib/router.ts:526 keys both plugin pages as one page instance and components/frame/PageStack.tsx:114 returns early, so no slide plays between them. The acceptance motion classification holds; the visible slide is limited by the pre-existing page-host keying.
- [P3] web/console-nsh/components/frame/Sidebar.tsx:266: the active-plugin selected state is set on the inner View while the focusable button is created by PopoverPicker.tsx:368. Visual selection is correct; whether a screen reader gets the selected state from the button was not verified.
- [P3] web/console-nsh/tests/plugin-nav.test.tsx:272: More/Plugins mutual close and navigation close are covered; Agents/Plugins mutual close, endpoint switch, and sheet close when the last plugin is removed were checked in code only, with no direct integration assertion.
- [P3] web/console-nsh/tests/plugin-nav.test.tsx:33: image responses use png-bytes, so only layout and fallback were verified, not real logo decoding; native GTK/GPUI/Android/iOS runtimes, the fold animation, and hover/focus behaviour were not verified.

Review (Codex, round 1): no P0/P1. Acceptance holds — zero-plugin desktop/mobile layouts unchanged, desktop collapsible Plugins group with persisted collapse and BandEdge tracking, folded 52pt rail PopoverPicker, 18/20/22pt logos with monogram fallback (PluginLogo.tsx untouched), phone 5th Plugins slot + BottomSheet with More restored to built-ins, CapsuleBar captioned glyph with agent portrait unchanged, navMotion tab 3.5 with indices 0-5 unchanged, 7-locale nav_manage_plugins, Topic Canvas untouched. Build-report mappings (nav-plugins-popover-* test ids, placement/label/title props, sidebar-band-center marker, -2pt logo margin, captioned-glyph press fill, client-side name sort, reused filter strings, { tab: true } manage navigation, focus-visible header, Rearview Mirror truncation at 200pt) all checked acceptable. Installs: none beyond repo-pinned (Go 1.27.5, nsh-extra 0.10.1, TypeScript 7.0.2 fetched into throwaway HOME). Tests: Go gate pass (186 packages, 0 failed); nsh check pass; JOBS=12 web/console-nsh/scripts/test.sh pass (276 files, 0 failed; plugin-nav 10/10, nav-motion 10/10, plugin-canvas 70/70, sidebar-edge-arcs 13/13, mobile-bottom-nav 5/5); git diff --check pass; worktree clean. Paths outside worktree/TMPDIR: the test script's own /tmp/nsh symlink, created and removed by the script; no other known writes.


## factory · 2026-12-29 12:26
Shipped in v0.3.225. Merge commit 9c95dcb63e23a2b39ae458dc89607c9551e5f534 (into master, pushed). No linked issue/PR to close: no source header and no owner Closes/Fixes/Resolves link. Branch factory/FT386-plugin-nav-collapsible-group-and-mobile-slot kept: factory.toml has no ship clean action.
Tests on merged base: factory test pass (gofmt clean, go vet ./..., go test ./... with GOTOOLCHAIN=go1.27.5); nsh check pass; console scripts/test.sh pass (277 files, 0 failed).
Review leftovers (P2/P3, not blocking): [P2] no visible slide between two plugin pages due to pre-existing page-host keying; [P3] rail selected state on inner View not verified for screen readers; [P3] Agents/Plugins mutual close, endpoint switch and last-plugin-removed sheet close checked in code only; [P3] real logo decoding and native GTK/GPUI/Android/iOS runtimes not verified.
Moved to done/.
