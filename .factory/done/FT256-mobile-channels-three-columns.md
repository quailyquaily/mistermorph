---
branch: factory/FT256-mobile-channels-three-columns
round: 1
---
# Settings › Channels on mobile: at least three columns, not two

## lyric · 2026-12-04 07:17

On a phone the Channels section's tiles show two per row, and I want at least three; only a
genuinely narrow screen should fall back to two.

### Current state (verified against `origin/master` at `1219f9bc`)

The tiles are not on a grid: they are fixed-size squares laid out with flexbox wrapping, so how
many fit per row follows the tile's own width, not a column count.

- `web/console-nsh/pages/settings/sections/ChannelsSection.tsx:179` — the row that lays the tiles
  out: `<View class="flex-row flex-wrap gap-3">`. The "grid" is only flex-wrap.
- `web/console-nsh/pages/settings/sections/ChannelsSection.tsx:145` — each tile (`ChannelTile`'s
  `BaseButton`) is a fixed square: `class="size-36 ..."`, i.e. 144×144 pt, with `gap-3` (12 pt)
  between them. There is no `grid-cols-*` and no per-breakpoint column count anywhere in this
  file.
- So the number of columns is the tile's `size-36` (144 pt) plus `gap-3` (12 pt) against the
  content width: a 360 pt viewport (minus the mobile content padding `px-3` = 24 pt in
  `SettingsPage.tsx:533`) fits exactly two 144 pt tiles (144+12+144 = 300, a third would need
  +156) and not a third. Hence two columns on phones.
- `size-36` = `9rem` = 144 pt at the default 16 px root (the Tailwind scale; `size-*` sets width
  and height together). The tile's logo is a fixed 44×44 (`ChannelsSection.tsx:153`).

Contrast for the fix: `web/console-nsh/components/settings/ThemePicker.tsx:103-105` already does
exactly this responsive count — `gridColumns()` returns `grid-cols-3` off-mobile, and on mobile
`grid-cols-1`/`grid-cols-2` by a `NARROW_PHONE` × `textScale()` test — over a real
`grid gap-3 ${gridColumns()}` (`ThemePicker.tsx:129`). The breakpoint helper is `isMobile()`
(`lib/shell.ts`, from `lib/layout.ts`, `MOBILE_BREAKPOINT = 980`).

### Expected

- On a phone in portrait (the phone layout, `isMobile()` true), the Channels tiles show at least
  three per row within the section's content width, with no horizontal page overflow.
- Only a genuinely narrow phone falls back to two columns. Reuse the existing mechanism rather
  than inventing one: a `grid-cols-*` count like `ThemePicker.gridColumns()`, with the same
  `NARROW_PHONE` × `textScale()` narrow-phone test — three columns normally, two when the viewport
  is too narrow for three (and one only when enlarged text makes even two unreadable, if that
  applies here).
- The more columns, the smaller each tile: shrink the tile's fixed square, its logo and its label
  together so three stay readable and a long channel name still fits (wrapping or truncation, not
  overflowing the card).
- Desktop (`!isMobile()`) keeps its current presentation (the natural three-plus per row from the
  144 pt squares); do not regress it.
- Preserve everything the tile carries: selection/open-pane behavior, the running dot, the unsaved
  dot, the accessible label, the `settings-channel-<id>` test IDs and the group headings
  (`configured` / `unconfigured`).

### Acceptance criteria

- Phone portrait widths 320, 360, 390 and 430 CSS px: at least three tiles per row at 360/390/430,
  and a readable layout at 320 (three if they fit, two if they honestly do not) — measured on the
  real page, not by eye.
- No horizontal page overflow at any of those widths; tile text stays within its card; the running
  and unsaved dots stay inside the tile corners.
- Both groups (`configured`, `unconfigured`) follow the same column count.
- Desktop unchanged.

### Regression / visual tests

- Add a test asserting the computed column count of the Channels tile grid at the widths above and
  in both schemes (three on mobile at or above the narrow threshold, two below it), the way the
  ThemePicker grid is covered.
- Keep the existing Channels tests green: `web/console-nsh/tests/settings-integrations-channels.test.tsx` (open/close pane, drafts, triggers) and any tile-count or tile-size expectation it
  carries; update the ones this changes on purpose.
- Before reporting, take phone-width screenshots of Settings › Channels (portrait and a narrow
  width) and check them against this item: a screenshot, not only a measured column count, is the
  proof asked for.
- Run the Console's required test run `web/console-nsh/scripts/test.sh` and `nsh check`, plus the
  repo `test` gate.

## factory · plan · 2026-12-04 08:02

### Behaviour
- Settings › Channels keeps its two groups (`configured`, `unconfigured`) and its tiles; only the tile row's layout changes.
- Desktop (`!isMobile()`, width > 980pt): unchanged. Tiles stay the fixed 144pt (`size-36`) squares in the current `flex-row flex-wrap` row, so a wide pane still fits three or more per row exactly as today.
- Mobile (`isMobile()` true): tiles lie in a real grid of a fixed column count, not by the tile's own width. Three normally; two only on a genuinely narrow phone, reusing the existing narrow-phone test (`windowSize().width < NARROW_PHONE * textScale()`), the way `ThemePicker.gridColumns()` does.
- The more columns, the smaller the tile: the square, its logo and its label shrink together so three read cleanly and a long name wraps or truncates inside the card instead of overflowing it.
- Everything a tile carries is preserved: open-pane on press, the running dot (top right), the unsaved dot (top left), the accessible label, the `settings-channel-<id>` and `-running`/`-dirty` test IDs, the grayscale-until-configured logo, the group headings.
- An empty group is already filtered out by `channelGroups()`; the grid adds no empty row or stray column.

### Scope
- Changed: `web/console-nsh/pages/settings/sections/ChannelsSection.tsx` (the tile row in `ChannelsSection`; the tile's sizing in `ChannelTile`), `web/console-nsh/lib/layout.ts` (the shared `NARROW_PHONE`), `web/console-nsh/components/settings/ThemePicker.tsx` (import the shared constant; behaviour unchanged), and a new Console test.
- Left out on purpose: the channel pane and its fields, `SettingsPage.tsx`'s mobile content padding, and the desktop presentation.

### Decisions
- Use a CSS grid (`grid gap-3 grid-cols-<n>`) on mobile, mirroring `ThemePicker`'s `grid gap-3 ${gridColumns()}`, instead of a flex-wrap of fixed squares. The request's premise is a column count, and the codebase already has this mechanism.
- Keep desktop on the existing flex layout with the 144pt square (the request says desktop must keep its natural three-plus per row).
- The tile's square becomes the cell's width on mobile (`w-full` + `aspectRatio: 1`, logo sized relative to it) while the desktop tile keeps `size-36`. Same component, sizing by `isMobile()`.
- Narrow fallback reuses `NARROW_PHONE = 300` with `textScale()`, the test `ThemePicker` already uses; the constant moves to `lib/layout.ts` so both grids share one.

### Checking
- New `web/console-nsh/tests/settings-channels-grid.test.tsx` measures tile frames on the real page at 320/360/390/430 (three at 360/390/430, two under the narrow bar), both groups, a light and a dark theme, enlarged text, the threshold, and desktop.
- `web/console-nsh/scripts/test.sh`, `nsh check`, and the repo test gate.
- Phone-width screenshots of Settings › Channels.

## factory · 2026-12-04 08:02
Built on `factory/FT256-mobile-channels-three-columns` (commit `8d6dd00d`).
- `ChannelsSection.tsx`: on a phone the tiles sit in a real grid of equal square columns (three, or two under the narrow bar); desktop keeps the wrapping row of 144pt squares. The phone square is its column's width (104pt at 360); the logo scales with it, capped at 44pt; padding and corner dots tighten; a long name wraps and is cut after two lines.
- `lib/layout.ts`: `NARROW_PHONE = 300` moved here from `ThemePicker.tsx`, so both grids share one constant; ThemePicker's behaviour is unchanged.
- New test `tests/settings-channels-grid.test.tsx`: 22 cases measuring tile frames on the real Settings page (both groups; light and dark; the four widths; enlarged text; the 299→300 threshold; the unsaved dot; desktop at 981 and 1280).
- Preserved: open-pane, both dots, the accessible label, the `settings-channel-<id>` test IDs, the group headings.

Decisions:
- Two columns when the window is under `NARROW_PHONE` (300) × the text scale. At standard text 320/360/390/430 all get three; at "large" text (1.15×) 320 drops to two; at "largest" (1.5×) all four get two.
- New test-only IDs `settings-channels-<group>`, `settings-channel-<id>-logo` and `-name`, so the test can measure the row and its parts.
- Did not touch `pages/chat/chatController.ts:889` (`attentionWorks` / `topicAttention` used without an import): off topic for this item; it is a one-line import fix.

Test result:
- New grid test: 22/22 pass.
- `web/console-nsh/scripts/test.sh`: 224 of 226 files pass, including `settings-integrations-channels`, `settings-page-sections` and `theme-picker-grid`, none edited. Two fail, and fail identically on untouched `origin/master`:
  - `phone-page-bar.test.tsx` (3 tests): "attentionWorks is not defined" — the master import bug above.
  - `todo-calendar.test.tsx` (6 tests): displayed times 9h off on this JST machine; under `TZ=UTC` 9 of 10 pass.
- `nsh check`: fails with only the two pre-existing `chatController.ts` errors, same as master.
- `test` gate (`gofmt`, `go vet ./...`, `go test ./...`): pass.

Not checked:
- No real device or browser render; the measurements are from the headless runner.
- "Both schemes" tested as one light theme (aojashin) and one dark theme (bunko).
- No channel has a name long enough to hit the two-line cut, so truncation itself is untested; only "name stays inside the tile" is asserted, including at the largest text size.
- The item asked for phone-width screenshots; none were taken (headless runner only). The measured column count is the proof we have.

Installs: none at user level. `nsh` built its own runner inside a throwaway HOME. Shared caches used: the existing `~/.rustup`, `~/.cargo` and Go module cache. Nothing written outside the worktree and `$TMPDIR`. `/tmp` filled twice mid-run (a 3.4 GB runner per throwaway HOME); the coder removed only folders it had made.

## factory · review · 2026-12-04 08:21
head: 8d6dd00d0da2e14962d9597ee0872c9ca18b2919
verdict: pass
notes:
- [P2] web/console-nsh/pages/settings/sections/ChannelsSection.tsx:209: `isMobile()` is true up to 980pt, so mid-width windows (phone landscape, tablet portrait, narrow desktop) now get three large tiles instead of the four to six 144pt squares they had; the owner's "at least three" is met but those widths regressed in density. Measure on the real page: 844pt wide was 5 tiles/row, now 3 at 265pt; 768pt was 4, now 3 at 240pt. Consider capping the phone tile near 144pt (e.g. columns = max(3, floor((width+12)/156))) or keeping the wrapping 144pt row once three fit. The new test stops at 430pt and does not see this band; not a blocker for the request as written.

## factory · 2026-12-04 21:22
Shipped: merged into master as 97d917e7, tagged v0.3.168. No linked issue or PR. Branch kept.
