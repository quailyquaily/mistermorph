---
branch: factory/FT303-narrow-bottom-nav
round: 1
---
# Phone bottom navigation: narrow the expanded capsule for four items

## lyric · 2026-12-14 06:59

> "The bottom nav has only 4 items now; in the default expanded state with labels it doesn't need to be that wide — reduce the width." (When asked how narrow: left to the agent to decide.)

Paths are under `web/console-nsh/` (except `docs/`); lines are from `origin/master` @ `a96ba116`.

### Current behavior

- **Four slots** (`components/frame/MobileBottomNav.tsx:88, 421, 446-455`): after FT294 moved Contacts into More, the bar holds 4 slots — `/chat` (`Topics` / `Solo`), `/todo` (`Jobs`), `More` (shows `More` or the active More page title: Contacts, Memories, Usage, Settings), and `Agent` (28pt portrait, no label).
- **Slot geometry** (`components/frame/mobileBar.tsx:56-58, 72-96`): `BAR_SIDE = 16`, `BAR_INSET = 4`, `BAR_BORDER = 0.5` (`edge = NAV_EDGE = 9pt`), so available slot room is `room = width - 41`.
  - **Compact** (`expanded = false`): whole-point slots capped at `NAV_SLOT_MAX = 60` (`4 × 60 = 240pt` row, `249pt` capsule on every phone).
  - **Expanded** (`expanded = true`, default on open): spreads across `min(room, NAV_EXPANDED_MAX_WIDTH - edge)` where `NAV_EXPANDED_MAX_WIDTH = 832 - 2 * BAR_SIDE = 800pt`, divided by `count` in tenths of a point. `NAV_SLOT_EXPANDED_MAX = 76` (`:74`) is only used as a fallback when `count === 0`.
  - With 4 slots, this makes the expanded capsule stretch edge-to-edge on every portrait phone (`327.8pt` at 360pt, `357.8pt` at 390pt, `397.8pt` at 430pt) and balloon to `607.8–799.8pt` (`149.7–197.7pt` per slot) in landscape and on tablets/narrow desktop windows (`<= 980pt`).
- **Propagation** (`components/shared/CapsuleBar.tsx:127-134, 159, 193, 200-202, 223`; `components/frame/MobileBottomNav.tsx:488-496`; `components/frame/mobileBar.tsx:137-149`): capsule width, row width, slot widths/offsets, active pill width/`translateX`, and `navPanelFrame` (which starts at `min(full, rowWidth + NAV_EDGE)` centered and grows smoothly to `full = width - 2 * BAR_SIDE` while sinking) all derive from `mobileNavSlots`.
- **Label rendering** (`components/shared/CapsuleBar.tsx:174-183`): 11pt medium single-line text (`text-(--text-11) font-medium leading-(--leading-14)`), `px-1` (8pt total horizontal padding; `px-0.5` = 4pt plus `adjustsFontSizeToFit` with floor `1 / textScale()` when text is enlarged), inside a 56pt-tall `rounded-full` slot (`R = 28pt`).

### Width decision

Cap expanded slots **per slot** at **`NAV_SLOT_EXPANDED_MAX = 72`** (whole points), unifying expanded with compact's per-slot formula and dropping `NAV_EXPANDED_MAX_WIDTH`.

- **Label fit across all 7 locales** (`lib/i18n/index.js`, 11pt medium):
  - Shortest/typical: EN `Topics`/`Jobs`/`More` (~25–34pt), `Settings`/`Contacts` (~44–47pt); `zh-CN` 2–3 CJK (~22–33pt); `zh-TW`/`ja`/`ko` up to 4 CJK/kana (`排程任務`, `トピック`, `メモリー`, `예약 작업`, ~43–44pt).
  - Longest (active More page titles): EN `Memories` (~51pt), FR `Mémoires` (~51pt), ES `Contactos` (~53pt), FR `Utilisation` (~53pt).
  - Inside a `72pt` slot, `px-1` leaves `64pt` of text width (`68pt` with `px-0.5` when enlarged), clearing every locale's longest label by `>= 11pt`. At the label's baseline inside the 56pt stadium pill (`R = 28pt`, `dy ≈ 17pt`), the rounded corner insets `~5.8pt` per side (`~60.5pt` chord), so even 53pt labels stay ~3.8pt clear of the pill curve on both sides.
- **Per-slot cap vs row cap**: a per-slot cap (`72pt`) mirrors `NAV_SLOT_MAX = 60`, simplifies `mobileNavSlots` to one formula with exact whole-point widths (eliminating sub-point rounding snap), guarantees `expanded.slot >= compact.slot` for any `(width, count)`, and degrades cleanly if a 5th slot is ever added (`5 × 72 = 360pt` instead of cramping 5 slots into a 4-slot row cap).
- **Resulting 4-slot geometry** (`edge = 9pt`, `BAR_SIDE = 16pt`, `room = width - 41`; cap bites at `width >= 329pt`):

| Device class | Window | Compact (slot / row / capsule) | Old expanded | New expanded (slot / row / capsule) | Change |
| --- | --- | --- | --- | --- | --- |
| 360pt @ 125% zoom | 288pt | 60 / 240 / 249pt | 61.7 / 246.8 / 255.8pt | 61 / 244 / 253pt (room-limited) | -2.8pt |
| Compact phone | 320pt | 60 / 240 / 249pt | 69.7 / 278.8 / 287.8pt | 69 / 276 / 285pt (room-limited) | -2.8pt |
| Standard Android | 360pt | 60 / 240 / 249pt | 79.7 / 318.8 / 327.8pt | **72 / 288 / 297pt** | -30.8pt (-9%) |
| Standard iPhone | 390pt | 60 / 240 / 249pt | 87.2 / 348.8 / 357.8pt | **72 / 288 / 297pt** | -60.8pt (-17%) |
| Large phone | 412–430pt | 60 / 240 / 249pt | 92.7–97.2 / 370.8–388.8 / 379.8–397.8pt | **72 / 288 / 297pt** | -82.8 to -100.8pt (-22–25%) |
| Phone landscape | 640–780pt | 60 / 240 / 249pt | 149.7–184.7 / 598.8–738.8 / 607.8–747.8pt | **72 / 288 / 297pt** | -310.8 to -450.8pt (-51–60%) |
| Tablet / narrow desktop | 844–980pt | 60 / 240 / 249pt | 197.7 / 790.8 / 799.8pt | **72 / 288 / 297pt** | -502.8pt (-63%) |

Compact (`249pt`) to expanded (`297pt`) is a balanced +48pt (+24pt per side) breath with matching slot proportions (`60×50` vs `72×56`).

### Required changes

1. **`components/frame/mobileBar.tsx`**:
   - Change `NAV_SLOT_EXPANDED_MAX` (`:74`) from `76` to `72` and update its doc comment (`/** A slot's width where the window has room for it (the expanded capsule, with labels). */`).
   - Remove `NAV_EXPANDED_MAX_WIDTH` (`:75-76`) — unused elsewhere once `mobileNavSlots` uses `NAV_SLOT_EXPANDED_MAX`.
   - Simplify `mobileNavSlots` (`:84-96`) so both states share the whole-point per-slot cap:
     ```ts
     const cap = expanded ? NAV_SLOT_EXPANDED_MAX : NAV_SLOT_MAX;
     const slot = count > 0 ? Math.max(0, Math.min(cap, Math.floor(room / count))) : cap;
     return { slot, rowWidth: slot * Math.max(0, count), left: (index: number) => slot * index };
     ```
   - Update comments on `BAR_SIDE` (`:53-55`) and `mobileNavSlots` (`:78-83`) so they no longer say the expanded capsule matches the composer's width edge-on-edge (`BAR_SIDE = 16` stays unchanged for narrow-phone margins and the sunk panel).
   - Leave `NAV_SLOT_MAX` (`60`), vertical heights (`MOBILE_NAV_HEIGHT`, `MOBILE_NAV_EXPANDED_HEIGHT`), `navPanelFrame`, and `mobileSheetFrame` unchanged.

2. **Docs (`docs/console/mobile-bottom-nav.md:49-52`)**:
   - Update expanded slot cap from `76pt` to `72pt` (4 slots = `288pt` row / `297pt` capsule where the window has room).

3. **Tests**:
   - `tests/mobile-bottom-nav.test.tsx`:
     - Remove `NAV_EXPANDED_MAX_WIDTH` import (`:8`).
     - Update `expectSeparateSlots` (`:58-59, 65, 72-74`) to assert expanded slot width is `<= NAV_SLOT_EXPANDED_MAX` and matches `mobileNavSlots(width, SLOTS.length, true).slot` on whole points (no composer-width assertion).
     - Update the `mobileNavSlots` unit assertions (`:108-131`): integer slots, `<= NAV_SLOT_EXPANDED_MAX` (`72`), `>= compact.slot`, `>= MIN_TARGET`; verify concrete 4-slot (`288 -> 61`, `320 -> 69`, `360/390/640/844/980 -> 72`), 5-slot (`320 -> 55`, `360 -> 63`, `390 -> 69`, `430/844 -> 72`), and 0-slot (`{ slot: 72, rowWidth: 0 }`) cases.
     - Update the rotation test (`:192-219`): at 640pt expanded slot is `72` (`NAV_SLOT_EXPANDED_MAX`, not `149.7`), and rotating `320 -> 640 -> 320` refits between `69` and `72`.
   - `tests/mobile-nav-morph.test.tsx`:
     - Update `CASES` (`:68-74`) and `:112-114` (where `CASES[0]` previously assumed `mobileNavSlots(320, 5, true).rowWidth + 9 === 288`): reflect the 4-slot expanded geometry and verify an expanded 390pt capsule starts centered at `width = 297, left = 46.5` and grows smoothly to `[16, 358]` when sunk (keep `:116` clamping check).
   - `tests/todo-job-bar.test.tsx` (`:124-131`): compact-only, no code changes expected; verify it stays green.

4. **No changes needed** in `CapsuleBar.tsx` or `MobileBottomNav.tsx` (both already derive all widths, offsets, active pill, and sunk-panel morph from `mobileNavSlots`; `MobileBottomNav.tsx:440` already names `NAV_SLOT_EXPANDED_MAX`).

### Acceptance criteria

- On viewports `>= 329pt` (360pt/390pt/430pt phones, landscape, tablets, narrow desktop `<= 980pt`), the 4-slot expanded capsule has `72pt` slots, `288pt` row width, and `297pt` outer capsule width, centered horizontally.
- On narrow viewports (`288pt`, `320pt`), expanded slots fit inside `BAR_SIDE = 16` margins on whole points (`61pt` and `69pt`) with `>= 44pt` touch targets and no overlap.
- Compact mode is unchanged (`60pt` slots, `240pt` row, `249pt` capsule on all phones).
- Scroll expand/compact glide, active pill alignment, and Solo sink-to-full-width panel morph (`297pt -> width - 32pt`) run smoothly with no jump or clipping.
- Localized labels fit cleanly inside `72pt` expanded slots without truncation on standard text size across EN, CJK, ES, and FR (including `Memories`, `Contactos`, `Utilisation`, `排程任務`, `トピック`).
- `nsh check` and `web/console-nsh/scripts/test.sh` pass (including `mobile-bottom-nav`, `mobile-nav-morph`, `mobile-nav-scroll`, `mobile-nav-sink`, `todo-job-bar`), along with `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · plan · 2026-12-14 07:58
Build the item exactly as its width decision and "Required changes" state. Behaviour: expanded slots become whole-point and capped per slot at 72pt, the same shape as compact's 60pt cap; `mobileNavSlots(width, count, expanded)` returns one formula for both states (`cap = expanded ? 72 : 60`, `slot = count > 0 ? max(0, min(cap, floor(room / count))) : cap`). Scope: `web/console-nsh/components/frame/mobileBar.tsx`, `docs/console/mobile-bottom-nav.md`, `tests/mobile-bottom-nav.test.tsx`, `tests/mobile-nav-morph.test.tsx`; leave `CapsuleBar.tsx`, `MobileBottomNav.tsx`, `mobileSheetFrame`, `navPanelFrame`, vertical heights and `NAV_SLOT_MAX` unchanged. Decisions: per-slot cap (not a row cap); drop `NAV_EXPANDED_MAX_WIDTH`; whole-point slots in both states (removes sub-point rounding). Checking: `nsh check`, `web/console-nsh/scripts/test.sh`, and `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`.

## factory · 2026-12-14 08:02
Built on `factory/FT303-narrow-bottom-nav` (commit 36ef71c5).

What changed:
- `web/console-nsh/components/frame/mobileBar.tsx`: `NAV_SLOT_EXPANDED_MAX` 76 -> 72 (doc comment updated); removed `NAV_EXPANDED_MAX_WIDTH`; `mobileNavSlots` unified to one whole-point per-slot cap for both states; `BAR_SIDE`/`mobileNavSlots` comments no longer claim the expanded capsule matches the composer width edge-on-edge. `NAV_SLOT_MAX`, the vertical heights, `navPanelFrame` and `mobileSheetFrame` unchanged.
- `docs/console/mobile-bottom-nav.md`: expanded slot cap 76pt -> 72pt.
- `tests/mobile-bottom-nav.test.tsx`, `tests/mobile-nav-morph.test.tsx`: updated to the new geometry (4-slot 288/320/360/390/640/844/980 -> 61/69/72/72/72/72/72; 5-slot and 0-slot cases; rotation 320 -> 640 -> 320 between 69 and 72). `tests/todo-job-bar.test.tsx` verified green unchanged.

Decisions: per-slot cap of 72pt (not a row cap), dropping `NAV_EXPANDED_MAX_WIDTH`; whole-point slots in both states, which removes the previous sub-point rounding in expanded.

Installs: none.

Test result:
- `nsh check`: pass.
- `web/console-nsh/scripts/test.sh` (full Console suite): pass (256 files, 0 failed).
- `gofmt` and `go vet ./...`: pass; `go test ./...` passes except `cmd/mistermorph/skillscmd`, which fails only under this shell's `umask 0077` (it asserts folder mode 0755). Confirmed pre-existing on `origin/master` @ a96ba116 under `umask 0077`, unrelated to this change; passes under `umask 0022`.

Not checked: on-device visual inspection (iOS/Android) and real-device localized text rendering across the 7 locales; covered by the headless nsh and Chrome web tests only. This item changes UI width, so it has not been looked at on a real screen.

## factory · review · 2026-12-14 08:12
head: 36ef71c54cfd9363dc61c709983d20a80dc5a50b
verdict: pass
notes:
- [P3] web/console-nsh/tests/mobile-bottom-nav.test.tsx: the new tests do not cover 329pt, where the 72pt cap begins; measured correct in headless Chrome.

## factory · 2026-12-14 10:06
Shipped in v0.3.188: merged into `master` as `4faa97771` (`--no-ff`), tag `v0.3.188` pushed with it.
- Tests on the merged `master`: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (178 packages, 0 failures, umask 0022); `nsh check` passed; the affected Console files (`mobile-bottom-nav`, `mobile-nav-morph`, `todo-job-bar`, `todo`, `chat-topics`) and `chat-cron-topics.test.mjs` passed.
- Linked issues/PRs: none. Branch kept: `ship` lists no `clean` action, so merged `factory/` branches are not deleted.
