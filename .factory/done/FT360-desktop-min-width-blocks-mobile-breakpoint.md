---
branch: factory/FT360-desktop-min-width-blocks-mobile-breakpoint
round: 1
---
# Console desktop: lower the window minimum size so narrow windows (incl. tiling WMs) reach the phone layout instead of being clipped

## lyric · 2026-12-26 22:37

Owner, in their words:

> 问个问题，为啥 linux 版本客户端没有做响应式设计，是刻意为之还是有障碍啥的，问问 cc？

Owner 后续确认：用的就是平铺窗口管理器（tiling WM），所以窗口被强行压窄时内容被裁切、没有重排。Owner 确认结论：「嗯 加到 new/」

Code facts below were read at `origin/master@9c02ea241` (2026-12-26). Line numbers are of that commit; check them again on the branch's base. Local branch at filing time: `factory_board@58aa50ee7` (fast-forwarded to `origin/factory_board` before writing). Max existing number on the board at filing: FT359, so this item is FT360.

### What happens

The Console front end is fully responsive, but on the **desktop** app a narrow window does not switch to the phone layout -- and under a tiling window manager, which ignores the app's minimum size and forces the window narrower anyway, the content is **clipped** rather than reflowed. The owner sees this on Linux + a tiling WM: the window gets squeezed and the UI is cut off instead of collapsing to the mobile layout.

### Why (verified against origin/master code)

1. **Front end already responsive, breakpoint 980pt.** `web/console-nsh/lib/layout.ts:8-9`:
   ```ts
   export const MOBILE_BREAKPOINT = 980;
   export const isMobile = computed(() => windowSize().width <= MOBILE_BREAKPOINT);
   ```
   The header comment states the intent explicitly: "a narrow desktop window has the phone layout". ~88 files branch on `isMobile()`, and tests include a Linux narrow-window case. There is one front end for browser / all three desktop shells / phones.

2. **Desktop shell minimum width 1000pt > 980pt breakpoint.** `desktop/nsh/src/window_state.rs:9-10`:
   ```rust
   pub const MIN_WIDTH: i32 = 1000;
   pub const MIN_HEIGHT: i32 = 680;
   ```
   Default 1360x860. This is the same pair on all three shells: Linux applies it via GTK `set_size_request` (`desktop/nsh/src/shell/gtk.rs:181` and the surrounding size/min computation), macOS/Windows via GPUI `window_min_size`. The window can never get to 980pt, so the <=980 phone layout is unreachable on desktop by dragging. This is **not Linux-specific** and there is no record (code, docs, or commit message) of a deliberate "no responsive on desktop" decision or a GTK limitation: `MIN_WIDTH = 1000` dates from the Wails era (2026-05-15) and was carried unchanged through the GPUI port and the GTK-backend switch; the file header notes the constants exist to stay compatible with the old Wails `main-window.json`. It looks like nobody revisited it after the breakpoint was set at 980.

3. **Tiling WM makes it worse than "just won't shrink".** A stacking WM honours `set_size_request`/GPUI min size, so the floor is 1000pt and the desktop layout simply stays. A tiling WM (owner's case) ignores the minimum and forces the window below it. The front-end layout is driven by `windowSize()`; if GTK does not re-report the forced-below-minimum size (or reports it late / clamps to the size request), `isMobile()` never flips and content is drawn clipped at the requested width instead of reflowing. This third point is a **hypothesis to verify on the build branch**, not yet established: check what size GTK/GPUI actually report under sway/i3 when the window is forced below the minimum, on both X11 and Wayland.

### Fix direction (constraints; build decides exact values after real-machine checks)

1. **Lower the desktop minimum size below the breakpoint** so the existing responsive layout can engage by dragging on all three shells. Suggested starting point from the investigation: `MIN_WIDTH` in the 360-480pt range, `MIN_HEIGHT` in the 480-560pt range, in `desktop/nsh/src/window_state.rs` (single source; GTK and GPUI both read it -- verify there is no second hard-coded minimum elsewhere, e.g. in the macOS/Windows window setup or the restored-state clamp in `window_state::normalize`/`clamp`, which must not re-raise a saved narrow size back to 1000).
2. **Do not move `MOBILE_BREAKPOINT` (980) to work around this.** The breakpoint is shared with real phones; shrinking the shell minimum is the small, local change.
3. **Verify the tiling-WM path explicitly** (the owner's actual environment): under sway/i3, forced to ~979 / 720 / 400pt wide, confirm `windowSize()` follows the real size and the layout reflows (bottom nav, single column) instead of clipping. If GTK clamps the reported size to the size-request minimum (item 3 of "Why"), lowering `MIN_WIDTH` alone fixes X11/Wayland stacking but the tiling case needs the clamp addressed too -- report what was found either way.
4. Real-machine pass (Linux Wayland + X11 first; macOS/Windows still at risk): drag through 979 / 720 / 400pt across chat, settings, and a plugin canvas (native web view positioning at narrow widths), plus the macOS traffic-light inset at narrow widths. Front-end changes should not be needed; if any surface breaks below 980, fix that surface rather than raising the minimum back.

Scope guard: do not redesign layouts, do not change the breakpoint, do not touch phone/tablet behaviour. If the macOS/Windows narrow-window pass reveals blockers that cannot be fixed inside this item, ship the constant + Linux verification and file the rest as follow-ups explicitly.

### Acceptance

- [ ] `MIN_WIDTH`/`MIN_HEIGHT` lowered below the 980pt breakpoint (single source; no other hard-coded 1000pt desktop minimum remains -- grep for it), and a saved narrow window size restores narrow instead of being clamped back up.
- [ ] Dragging a desktop window (Linux stacking WM) to <=980pt switches to the phone layout without any front-end change; dragging back restores the desktop layout.
- [ ] Under a tiling WM forced to ~979 / 720 / 400pt, the layout reflows to the phone presentation (no clipped content); report what `windowSize()` reports in that state and whether finding (3) above was real.
- [ ] Linux Wayland and X11 both walked at 979 / 720 / 400pt across chat, settings, and a plugin canvas; macOS/Windows narrow behaviour either verified or explicitly listed as follow-ups with the blocking reason.
- [ ] Existing window-state tests updated/pass (`window_state` unit tests in `desktop/nsh/src/window_state.rs`); `cargo test` for the touched crate passes; web tests unaffected.

## factory · plan · 2026-12-26 22:54
Behaviour: a desktop window (Linux GTK, macOS/Windows GPUI) can be dragged down to the new minimum size; at <=980pt wide the existing front-end phone layout engages (bottom nav, single column) with no front-end change, and dragging back above 980pt restores the desktop layout. A saved narrow window size (down to the new minimum) restores narrow on next launch instead of being clamped back to 1000x680. Under a tiling WM that forces the window below the minimum, the reported window size must follow the real forced size so the layout reflows rather than clipping; what was found there is reported either way. Empty/error cases: no saved state still opens at 1360x860; a saved size below the new minimum clamps up to the new minimum, a non-positive size is still treated as no size; oversized sizes still clamp to the maxima and constrain() to the display area is unchanged.
Design: single source of truth is desktop/nsh/src/window_state.rs (MIN_WIDTH/MIN_HEIGHT). Both shells already read it and already do min(MIN, saved size) for the live window minimum (gtk.rs set_size_request, gpui.rs window_min_size), so no shell change is expected unless audit finds a second hard-coded minimum. normalize() clamping through the same constants keeps invariants across save/load/retry: restore, clamp, constrain and live minimum all agree, so there is no path that re-raises a narrow size to 1000. DEFAULT_WIDTH/DEFAULT_HEIGHT and MAX_* unchanged.
Scope: change MIN_WIDTH/MIN_HEIGHT in window_state.rs, update/extend its unit tests, and audit for other hard-coded desktop minima (grep). Fix a surface only if it demonstrably breaks below 980pt and the fix is inside this item (candidates to check: the 620pt notice column width_request in gtk.rs when the Starting/error view is shown narrow). Out of scope: MOBILE_BREAKPOINT (980) and all front-end layout, phone/tablet behaviour, layout redesigns.
Decisions: MIN_WIDTH=360, MIN_HEIGHT=480 (item's suggested ranges). 360 is the narrowest phone width in the existing tests (below the 400pt acceptance width, above the 300pt NARROW_PHONE floor), so dragging to any tested phone width works; 480 keeps a usable phone-like height without forcing tall tiled splits open. Existing saved states at 1000x680 or larger are >= the new minima, so they restore exactly as before.
Checking: window_state unit tests (new minimum values; normalize preserves 979/720/400-wide sizes, clamps below-minimum up to the new minimum, still rejects non-positive); cargo test for the desktop crate (mistermorph-desktop) if the toolchain/deps allow, otherwise cargo check plus the targeted tests, reporting what could not run; factory test command (gofmt/vet/go test) still passes; grep audit for any remaining hard-coded 1000pt desktop minimum. Real-machine drag/tiling-WM walks (sway/i3 at 979/720/400, Wayland and X11, chat/settings/plugin canvas, macOS traffic-light inset) are manual and are reported as not checked if this environment cannot do them — never claim them without doing them.

## factory · 2026-12-26 23:09
Built on `factory/FT360-desktop-min-width-blocks-mobile-breakpoint` at `a0e713ab8` (commit: fix(desktop): lower window minimum size to 360x480 so narrow windows reach phone layout).

What was built: `MIN_WIDTH`/`MIN_HEIGHT` lowered from 1000x680 to 360x480 in `desktop/nsh/src/window_state.rs` (the single source both shells and `normalize()` read; `DEFAULT_*` and `MAX_*` unchanged). Audit also found a second, GTK-specific floor: the Starting/error/blocked notice views used `column.set_width_request(620)` plus a non-wrapping button row, which propagated up to `GtkApplicationWindow` and would force a saved 400pt window open to 620pt while a notice is shown. Fixed on both shells: GTK notice column is now a fluid max-620pt layout (custom `NoticeLayout` + wrapping button rows + word-char label wrapping, non-homogeneous stack); GPUI notice containers changed from fixed `.w(px(620.))` to `.w_full().max_w(px(620.))` with 24pt padding. Front end untouched: `MOBILE_BREAKPOINT` stays 980 and `isMobile` already branches on `windowSize()`.

Decisions: 360x480 per plan (narrowest phone width in existing tests / usable phone height; existing saved states >=1000x680 restore unchanged). GTK notice fix kept to GTK 4.14-compatible APIs per desktop/nsh/README. No installs.

Tiling-WM finding: no sway/i3 or X11/Wayland session in this environment, so no real-machine pass was done. From code/GTK tracing plus live GTK widget measurement under broadwayd: before, `set_size_request(1000,680)` made GTK allocate the widget tree at >=1000pt even when a WM forced 720pt, so `NshView::size_allocate` reported 1000 to `windowSize()` and `isMobile()` stayed false while the WM clipped — finding (3) is real. After lowering to 360x480 (and removing the 620pt notice floor), forced sizes down to 360x480 are reported at their real size and the phone layout engages at <=980pt; below 360x480 GTK still clamps allocation to 360x480 (phone layout stays active, the <360pt sliver clips).

Tests: `cargo test` in desktop/nsh passed (168 passed, 6 ignored, plus integration tests; targeted window_state/gtk tests also passed live under gtk4-broadwayd). Factory Go check passed: gofmt -l empty, go vet clean, go test ./... ok. Grep audit: no remaining hard-coded 1000pt desktop minimum in desktop/nsh/src.

Not checked: interactive drag-resize on a live display; real sway (Wayland) and i3 (X11) runs including below 360x480; macOS/Windows builds and the traffic-light inset at narrow widths (gpui.rs is cfg'd out on Linux). The UI change (notice views) was verified by unit/widget-tree measurement, not by eye on a live display.

## factory · review · 2026-12-26 23:16
head: a0e713ab88d168c88708a3be46ab88d9dfd00287
verdict: pass
notes:
- [P2] desktop/nsh/src/shell/gtk.rs:375: The build report's account of the tiling-WM clipping cause is weakly evidenced: under GTK 4.22.4 Broadway simulation, even with a 1000pt minimum, a 720pt resize gave child widgets 720pt. A real WM forcing the size should make windowSize() reflect the actual available width; behaviour below 360x480 is also unconfirmed.
- [P2] desktop/nsh/src/shell/gpui.rs:438: In a 360x480 window, proxy-start failure details and switch-confirmation warnings may wrap past the available height with no vertical scroll in the outer container; confirm/cancel buttons must stay reachable at narrow sizes.
Tests: factory test (`gofmt -l` empty, `go vet ./...`, `go test ./...`) passed in the review worktree; `cargo test` in desktop/nsh passed (168 passed, 6 ignored, plus 2 integration tests); GTK shell tests under gtk4-broadwayd passed (3). No installs. Not checked: no real X11/Wayland/sway/i3 session, so interactive drag and 979/720/400pt reflow in chat/settings/plugin canvas are unverified; GPUI is cfg'd out on Linux, so macOS/Windows builds and the macOS traffic-light inset at narrow widths are unverified.

## factory · 2026-12-27 10:12
Merged into `master` at `24f1ba174a989a596e799bef35fd29d7731702ec`.
Tagged: `v0.3.219`.
Closed: none (no linked issue or PR).
Branch `factory/FT360-desktop-min-width-blocks-mobile-breakpoint` not deleted (ship has no `clean` action).
