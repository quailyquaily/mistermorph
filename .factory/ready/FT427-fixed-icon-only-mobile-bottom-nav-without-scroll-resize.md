---
branch: factory/FT427-fixed-icon-only-mobile-bottom-nav-without-scroll-resize
round: 1
---
# Simplify MobileBottomNav to fixed icon-only capsule and remove scroll-driven resize animation

## factory · 2027-01-02 20:24

On mobile viewports, `MobileBottomNav` (`web/console-nsh/components/frame/MobileBottomNav.tsx` + `components/shared/CapsuleBar.tsx` + `components/frame/mobileBar.tsx`) currently starts in an expanded icon-plus-label state (`64pt` + font-scale growth tall, `72pt` max slot width) and animates (`160ms` `LayoutAnimation` + width/height/caption transitions) into a compact icon-only state (`58pt` tall, `60pt` max slot width) whenever any page scroller reports downward scroll via `useScrollMemory` -> `noteNavScroll` (`web/console-nsh/lib/navScroll.ts`).

This expanded caption mode and scroll-driven resize should be removed in favor of a permanent, fixed **icon-only** bottom navigation capsule (while keeping full labels inside the floating popup sheets opened by `Plugins`, `More`, and `Agent`, and keeping Solo's sink-to-handle behavior intact):

### Required Changes

1. **Make `MobileBottomNav` and `CapsuleNav` permanently icon-only (`MOBILE_NAV_HEIGHT = 58`, `NAV_SLOT_MAX = 60`)**:
   - **`web/console-nsh/components/frame/MobileBottomNav.tsx`**:
     - Remove slot captions (`caption` on primary slots, Plugins slot, and More slot) and remove all scroll-expansion state (`expanded`, `openness`, `resizing`, `glideTo`, `NAV_RESIZE_MS`, `onResize`, `LayoutAnimation` resize calls, and `navCompact` / `resetNavScroll` effects).
     - Keep every slot's full `label` (`accessibilityLabel` and `<Tip>` tooltip) and visual glyphs unchanged: `24pt` icons for primary pages and `More` (showing the active More page's icon when a More destination is active), `22pt` `PluginNavLogo` inside its `24pt` box when a workbench plugin is active (or `PhPuzzlePiece` otherwise), and `28pt` `AgentProfileImage` avatar for the agent slot.
     - Keep the popup sheets (`MobileBottomMenus`: `mobile-more`, `mobile-plugins`, `mobile-agents`) completely unchanged — popup rows continue showing their icons/logos and text labels.
     - Keep Solo's sink-and-grow single-panel motion (`FT210`: `progress` `0..1`, `navPanelFrame`, `MOBILE_NAV_PEEK_HEIGHT = 24`, `MOBILE_NAV_HANDLE_HEIGHT = 22`, `PanResponder` pull up/down, `mobile-nav-peek-button`, and `mobile-nav-handle`), now computed directly against the fixed icon-only `rowWidth` (`mobileNavSlots(width, slots().length).rowWidth`) and fixed `rowHeight` (`MOBILE_NAV_HEIGHT - 2 * BAR_INSET`, i.e. `50pt`).
   - **`web/console-nsh/components/shared/CapsuleBar.tsx`**:
     - Simplify `CapsuleNav` to fixed icon-only geometry (`MOBILE_NAV_HEIGHT`, `mobileNavSlots(props.width, count)`): remove `caption` from `CapsuleNavSlot` (while still supporting `glyph` both for centered `24pt` plugin logo slots with press feedback and for the bare `28pt` agent portrait slot), and remove `CapsuleNavExpansion`, `expansion` prop, caption `<Text>` rendering, and `probeCapsuleFaces`. Keep `rowTestID` (if needed as plain `"mobile-nav-row"`) clean and deterministic.
   - **`web/console-nsh/components/frame/mobileBar.tsx`**:
     - Compute `mobileNavUpRoom`, `MOBILE_NAV_SINK_TRAVEL`, `mobileBarRoom()`, and `stripHeight` from the fixed `MOBILE_NAV_HEIGHT` (`58pt`) rather than `64pt + font growth` (`MOBILE_NAV_SINK_TRAVEL = MOBILE_NAV_HEIGHT + BAR_BELOW + BAR_CLEARANCE + MOBILE_NAV_HANDLE_HEIGHT - MOBILE_NAV_PEEK_HEIGHT`), reclaiming `6pt+` of vertical page clearance across phone lists, composers, FABs, and sheets.
     - Remove obsolete expanded-only exports/helpers (`MOBILE_NAV_EXPANDED_HEIGHT`, `mobileNavExpandedHeight`, `NAV_LABEL_LINE`, `NAV_SLOT_EXPANDED_MAX`, and the `expanded` parameter on `mobileNavSlots`).

2. **Remove scroll-to-nav coupling (`navScroll.ts`)**:
   - **`web/console-nsh/lib/scrollMemory.ts`**: Remove `noteNavScroll` calls and import so page scrolling only tracks/restores scroll offsets without driving bottom-bar layout updates.
   - Delete **`web/console-nsh/lib/navScroll.ts`** and **`web/console-nsh/tests/mobile-nav-scroll.test.tsx`** (verify no remaining imports across `web/console-nsh`).

3. **Update Documentation & Tests**:
   - Update **`docs/console/mobile-bottom-nav.md`** to document the fixed `58pt` icon-only capsule (`60pt` max slot width, 4 or 5 slots), accessible names/tooltips, popup sheets (`More`, `Plugins`, `Agent`), and Solo's sink-to-handle behavior without the obsolete expanded/compact scroll rules.
   - Update affected test suites and fixtures:
     - `web/console-nsh/tests/fixtures/mobile-bottom-nav-app.tsx` & `web/console-nsh/tests/mobile-bottom-nav.test.tsx` (verify fixed `58pt` capsule / `50pt` slot height, `NAV_SLOT_MAX = 60` slot geometry across 4 and 5 slots from `288pt` to landscape, active pill highlight, and popup sheets across standard and enlarged font scales).
     - `web/console-nsh/tests/plugin-nav.test.tsx` (verify the 5-slot icon-only capsule, active plugin logo/monogram + accessible label `"<title> · Plugins"`, and full labels inside the `mobile-plugins` and `mobile-more` popup sheets instead of `mobile-nav-*-label.shown`).
     - `web/console-nsh/tests/mobile-nav-morph.test.tsx` & `web/console-nsh/tests/mobile-nav-sink.test.tsx` (update `CASES` and `MOBILE_NAV_SINK_TRAVEL` expectations to the fixed `58pt` capsule / `50pt` row height / `249pt` 4-slot capsule width at `390pt`, and remove any scroll-compacted Solo transition subcase that relied on `navScroll`).

### Acceptance

- `MobileBottomNav` renders icons/logos/avatar only (no text labels under bar icons) at a fixed `58pt` capsule height, with zero resize or layout animation when scrolling page content.
- `Plugins`, `More`, and `Agent` popup sheets still display full item titles/labels, and every bar slot retains its accessible label and tooltip.
- Solo's sink-to-handle and pull/tap restore work smoothly with the fixed `58pt` capsule metrics.
- `nsh check`, `web/console-nsh/scripts/test.sh`, and `factory.toml` `test` all pass.

## factory · plan · 2027-01-02 23:45
Behaviour: always fixed 58pt icon-only capsule (60pt max slot, 50pt row). No text under bar icons. Scrolling never resizes/animates the bar. Plugins/More/Agent popup sheets keep full labels; every slot keeps accessibilityLabel + Tip. Solo sink-to-handle (FT210) from fixed metrics (peek 24, handle 22). 0 slots rowWidth 0; enlarged fonts must not grow capsule.
Design: mobileBar.tsx owns geometry (MOBILE_NAV_HEIGHT=58, mobileNavSlots(width,n) no expanded arg, NAV_SLOT_MAX=60). CapsuleBar.CapsuleNav fixed geometry, no caption/expansion. MobileBottomNav no navScroll subscription. scrollMemory offsets only. Solo travel = MOBILE_NAV_HEIGHT+BAR_BELOW+BAR_CLEARANCE+HANDLE-PEEK. No navScroll/noteNavScroll/expanded imports remain.
Scope: MobileBottomNav.tsx, CapsuleBar.tsx, mobileBar.tsx, scrollMemory.ts, delete lib/navScroll.ts + tests/mobile-nav-scroll.test.tsx, docs/console/mobile-bottom-nav.md, affected tests/fixtures incl. ui-components demo frame.tsx. Out: popup contents, solo gesture logic, desktop layouts, Go code.
Decisions: remove caption field entirely; keep glyph semantics via explicit bare flag for agent avatar vs press-feedback plugin logo; rowTestID plain "mobile-nav-row".
Checking: grep removed symbols = 0; nsh check; web/console-nsh/scripts/test.sh; factory test (gofmt, go vet, go test ./...).

## factory · 2027-01-02 23:58
Built on factory/FT427-fixed-icon-only-mobile-bottom-nav-without-scroll-resize (efd69ace7, plus 2294b8223 test stub alignment). Simplified mobileBar/CapsuleBar/MobileBottomNav to permanent fixed 58pt icon-only capsule: removed MOBILE_NAV_EXPANDED_HEIGHT/mobileNavExpandedHeight/NAV_LABEL_LINE/NAV_SLOT_EXPANDED_MAX and mobileNavSlots expanded param (SINK_TRAVEL 76pt, upRoom 78pt from fixed 58pt), removed caption/CapsuleNavExpansion/probeCapsuleFaces (added bare flag to preserve agent avatar vs plugin logo press feedback, rowTestID "mobile-nav-row"), removed scroll-expansion/LayoutAnimation/navCompact state from MobileBottomNav keeping a11y labels/Tips, popup sheets, and Solo sink from fixed 50pt row. Removed noteNavScroll from scrollMemory, deleted lib/navScroll.ts and tests/mobile-nav-scroll.test.tsx, updated docs/console/mobile-bottom-nav.md, frame.tsx demo, and mobile tests/fixtures (mobile-bottom-nav, plugin-nav, mobile-nav-morph, mobile-nav-sink, session-renewal). Second commit aligns two pre-existing stale slash-command stubs in chat-detail-panel/chat-escape-stop tests.
Decisions: caption removed entirely; bare?:boolean on CapsuleNavSlot; pre-existing stub fixes isolated in separate commit.
Installs: none.
Tests: nsh check passed; web/console-nsh/scripts/test.sh passed (277 files, 0 failed); factory test gofmt+go vet+go test ./... passed (coder run 3m8s; manager re-verified gofmt+go vet). Removed-symbol grep = 0 hits.
Not checked: live visual inspection on physical phone / keyboard resize on device / live screen reader; verified via headless nsh + Chrome suites. UI changed and was not looked at on a device.

## factory · review · 2027-01-03 00:24
head: 2294b8223c0c4b0e2715f7815e1a1f5e1464ddc2
verdict: pass
notes:
- [P3] web/console-nsh/components/frame/mobileBar.tsx:114: capsule nominal height is 58pt but outer frame is 59pt with 0.5pt borders top/bottom; matches baseline compact mode and tests assert 59pt, docs could distinguish the two sizes.
- Second commit only fixes stale slash-command test stubs against base /compact and /commands interfaces; no production behaviour change. Old scroll-resize symbols have no remaining hits; never paths unchanged.
- Tests in review: factory test (gofmt + go vet + go test ./...) passed (with GOTOOLCHAIN=auto selecting Go 1.27.5); nsh check passed; web/console-nsh/scripts/test.sh passed 277 files, 0 failed (208s; 6 files that failed first pass passed on rerun in-script); git diff --check passed. Worktree clean, HEAD unchanged.
- Not checked: live visual inspection on a physical phone (same as build).
