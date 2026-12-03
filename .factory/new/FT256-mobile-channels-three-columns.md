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
- Keep the existing Channels tests green: `web/console-nsh/tests/settings-integrations-channels.
  test.tsx` (open/close pane, drafts, triggers) and any tile-count or tile-size expectation it
  carries; update the ones this changes on purpose.
- Before reporting, take phone-width screenshots of Settings › Channels (portrait and a narrow
  width) and check them against this item: a screenshot, not only a measured column count, is the
  proof asked for.
- Run the Console's required test run `web/console-nsh/scripts/test.sh` and `nsh check`, plus the
  repo `test` gate.
