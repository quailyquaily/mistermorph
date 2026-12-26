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
