# Mister Morph design

The brand identity and the console's design. [`DESIGN.md`](DESIGN.md) is the specification: the idea, how the
mark is built, and the rules for colour, type, motion and the UI. Every board and the exploration rounds are in
[`boards/`](boards/) as PNGs, and the UI designs are plain HTML files here, to open in a browser.

![Brand · Identity](boards/01-brand-identity.png)

## What's here

| Path | Contents |
|---|---|
| `DESIGN.md` | The design language and its rules |
| `mobile-popups.md` | The shared mobile popup: all four corners round, gaps at the left, right and bottom, the entrance from the top, safe areas, and the inventory of popups that follow it (FT123) |
| `floating-page-bar.md` | The phone's page bar as floating glass islands: the back circle, a middle island or a plain centred title, and the actions pill; sizes, glass, and what lies behind the bar |
| `floating-page-bar.html` | Its frames (Today, Island, Plain, Top level, Solo, the islands' sizes), built with the console's values; open it in a browser from the repository |
| `brand/icons/<colourway>/icon-<size>.{svg,png}` | The app icon in seven colourways, each drawn separately at six optical sizes |
| `brand/icons/<colourway>/icon-circle-<size>.{svg,png}` | The circle alternative: a round panel, no field texture, the ghost at one proportion for every size |
| `brand/marks/` | The mark without a background: `mark.svg` (five lines, `currentColor`), `mark-16.svg` (three lines), `mark-suimen.svg` (cyan and magenta split) |
| `brand/motion/` | `ugoki.svg`, the ghost drifting through the lines (splash, hero); `kangae.svg`, the icon breathing (the working state). Both animate with SVG SMIL |
| `brand/tokens.json` | Colourway palettes, optical-size notes, typefaces |
| `brand/generator/` | The Python that draws all of the above, and `render.mjs` for the PNGs |
| `boards/` | Every canvas board as a PNG: the brand sheet (`01`, `02`), the Aojashin colourway (`03`) and the exploration rounds (`10`–`13`) |
| `ui-refresh.html` | The approved console UI refresh (2026-11-09): view-toggle sag, sidebar edge, message bubbles and meta line, the phone tab bar, the border-beam loading state for the composer and buttons, and the Running mark's morph. Live demos with the values to build from; open it in a browser |
| `toast-redesign.html` | The console's floating notices after `DESIGN.md` §7: each type alone, the stack, long messages, the phone, and the values they are built from; open it in a browser |

## Regenerating

```sh
python3 design/brand/generator/generate.py      # SVGs, tokens.json, and the PNG job list
node design/brand/generator/render.mjs          # PNGs; needs playwright-core, and CHROMIUM_PATH if Chromium isn't found
```

The generator is deterministic: running it again reproduces these files exactly.

The app icon for each platform comes from `platforms.py`, which writes straight into the product:

```sh
python3 design/brand/generator/platforms.py                                          # SVG sources and job list
node design/brand/generator/render.mjs design/brand/generator/platform-jobs.json .   # PNGs, from the repo root
python3 design/brand/generator/platforms.py --pack                                   # the .ico files, and copies
```

## In the product

Every icon in the product but the boot splash uses the circle drawing. The console's logos and favicons use Aojashin for
the light theme and Suimen for the dark theme. The login and default profile image are Aojashin, since the console has only a
light theme so far; the Vue console's boot splash (removed with it) was the Aojashin 64 drawing with the ghost drifting
through it, the drift quickened to a 2.4 s figure of eight; `favicon.svg` carries both and
follows the browser's colour scheme. The console's SVG logos all use the 64 drawing, because they are shown below 64 CSS
px on screens that are mostly retina. Worker profile images in the chat roster
(`web/console-nsh/assets/worker-profile-images/`) are the 64 circle drawing in each of the seven colourways; each task
allocates them at random, as it does worker names.

The app icons can't follow a theme, so they are the Aojashin circle. Each platform gets its own spec, and every bitmap
uses the drawing made for its size (16 below 24 px, then 32, 64 from 48, 128 from 96, 256 from 192, 1024 from 512):

| Platform | Files | Spec |
|---|---|---|
| macOS | `desktop/nsh/packaging/icons/macos/`, the iconset `package-darwin.sh` turns into the `.icns`; `packaging/appicon.png` is its 1024 | Big Sur's grid: the tile is 824/1024 of the canvas, centred over a soft shadow |
| Windows | `desktop/nsh/packaging/icons/windows/appicon.ico`: 16, 20, 24, 32, 40, 48, 64, 96, 256 | The tile fills the canvas, margin 1/32 |
| Linux | `desktop/nsh/packaging/icons/linux/hicolor/`: 16 to 512 and `scalable/`, installed as the icon theme by the `.deb` and the AppImage | As Windows |
| Window icon | The 256 Linux icon (`desktop/nsh/src/shell.rs`); macOS shows the bundle's `.icns`, and Windows embeds `appicon.ico` in `MrMorph.exe` (`desktop/nsh/build.rs`) | |
| Web | `web/console-nsh/assets/`: `favicon.ico` (16, 32, 48), and `apple-touch-icon.png`, a full-bleed square for the platform to mask (also the app icon in `nsh.json`); `assets/images/`: `android-chrome-*` and `safari-pinned-tab.svg`, the 16 drawing's lines in one colour | The circle, scaled to 0.9, keeps the ghost inside the safe zone |

Not done yet:

- The docs site and the project site (`web/vitepress`, `theme/`) keep their previous logo and favicons.

- Suimen, in the dark favicon, is the only cyber colourway in the product so far.
- The console still has one light theme; the other UI themes are specified in `DESIGN.md` §7.
- Every card in the console is now a section (`DESIGN.md` §7, `Section` in `web/console-nsh/components/ui.tsx`). The console's `/__components` page shows every form of a section and a notice.
