# Font size: five levels

The Console's text has five sizes on a device, chosen in **Settings › General › Font size** or in
Setup's appearance step (`/e/<agent>/setup/appearance`):

| Level | Name | Multiple |
| --- | --- | --- |
| 1 | Small | 0.90 |
| 2 | Standard (default) | 1.00 |
| 3 | Large | 1.15 |
| 4 | Extra large | 1.30 |
| 5 | Largest | 1.50 |

A level multiplies every text size and line height as the Console draws them at level 2, to a
hundredth of a point. The hierarchy and the differences between phones and desktops stay. Icons,
images, controls and touch targets keep their sizes; a control whose height follows its text grows
with it and does not get smaller than at level 2.

## How it works

- `theme.json` holds every size (`text-*`), line height (`leading-*`) and the width of a column that
  holds text (`col-*`) as a theme token. Classes name them: `text-sm text-(--text-sm)` (the named
  class gives its line height, a multiple of the size), `text-(--text-13)`,
  `leading-(--leading-17-4)`, `w-(--col-88)`.
- `lib/core/typography.js` defines the five levels, and `sizeTokens(level)` computes the token map
  for a given level. `nshTheme(theme, level)` (`lib/core/themes.js`) merges those tokens into the
  theme, and `lib/stores/appearance.js` applies both theme and font level together via nsh's
  `setTheme`. Because it updates the app's live nsh theme, it behaves identically across web,
  desktop, Android, and iOS—updating in place without remounting the page.
- What a class cannot say takes `textPoints(points)` or `textScale()` (`lib/stores`): the composer's
  line, the Markdown editor's font, a table's row height. `textEnlarged()` says that text is larger
  than standard, where a head cut to one row wraps instead (`components/shared/headRow.ts`).
- nsh's `TextView` draws the parts it is given no class for at sizes of its own:
  `components/shared/markdownSizes.ts` gives those parts the tokens. Typeset formulas are drawn by
  nsh at one size and do not follow the level.

`node scripts/type-scale.mjs` lists classes that say a size of their own, `--write` turns them into
tokens (after merging work from before them). `scripts/type-scale.test.mjs` fails on any, and runs
with `scripts/test.sh`.

## What is kept

The level is this device's, under `mistermorph.fontSize` ("1" to "5") in the platform's local store,
read before the first page is drawn. No value, or any other value, is level 2; nothing is written
until a level is chosen. The theme (`mistermorph.theme`) is separate, and neither changes the other.
No server setting is involved, and an agent's readiness does not depend on either. Where the system
or the browser enlarges text or zooms, that is on top of the level.

## The slider

`components/settings/FontSize.tsx` is one control: an adjustable named "Font size" with the values 1
to 5 and a text ("2 of 5 — Standard (default)"), which nsh/base's `Slider` cannot say (it reads out a
bare number). Arrow keys (and Page Up and Page Down) move one level, Home and End go to the ends; a
press takes the stop of the column it is in, a drag every stop on its way. The bar fills to the level
and reads the level's name out inside itself.

In Settings › General the fader is at the row's right, in the Language row's columns (under the title
on phones). Under it is the sample: a sent message in the chat's bubble and a reply's text, at the
sizes the chat shows them. Setup's appearance step has the fader over the same sample.

## Setup

The appearance is a step of its own after the user's name and before the model: the font size and
the themes, shown and kept as they are chosen. Next saves nothing. A Setup with nothing of the
agent set up starts there once on each device (`mistermorph.setupAppearance`), and Next from the step
before it goes past it once that is done; a finished one is never sent back for it, and links to the
other steps open them.
