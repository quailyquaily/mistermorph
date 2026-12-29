# Console Canvas tabs: a plugin's logo fills the tab's circle

## lyric · 2026-12-29 11:00

Owner, in their words:

> 「canvas 上插件的 icon 我期望它填满整个 circle 而不是内接矩形。让 cc 设计一下。」
>
> 「我想要方案 A 但是保留现在的留白。你放到 new/」
>
> 「设计稿不用提交，描述清楚即可」

"方案 A" is the design below: a 34pt round logo inside the tab's existing 2pt
ring. "保留现在的留白" is read as: the capsule, the tab circle and the gaps
keep today's sizes, and only the logo inside the tab changes. No mockup is
committed; this item is the whole spec.

## Current behaviour (read on `origin/master` `9dcee8b29`, not run)

The Canvas panel's tab strip (`CanvasPanel`,
`web/console-nsh/pages/chat/WorkspacePanel.tsx:649-672`) is the shared
`HeadTabs` capsule:

- capsule: 44pt high, 2pt padding, 2pt between tabs, `bg-card` with a
  hairline (`components/capsuleLook.ts:14-19,35-37`);
- tab: a 38pt circle, `rounded-full border-2 border-transparent`, the plain
  button's `hover:bg-hover active:bg-press`, `bg-blue/12` while selected and
  `border-blue` on keyboard focus (`components/shared/HeadTabs.tsx:49-54`).

Each Canvas tab renders `<PluginLogo size={20} fallback={<16pt PhPuzzlePiece>} />`
(`WorkspacePanel.tsx:655-669`). `PluginLogo`
(`components/plugins/PluginLogo.tsx:114-115`) always draws a rounded square:
`cornersClass(fittingRadius(RADIUS.control, size))` (6pt at 20pt) with
`bg-logo overflow-hidden` and a 1px `border-line` hairline over it. The image
is already `objectFit: "cover"` at the plate's full size (`:172`, `:189`).

So the picture is not letterboxed. It looks inscribed because the plate is a
20pt rounded square centred in a 38pt circle: smaller than the circle's
inscribed square (26.9pt), about 35% of the circle's area, 9pt of empty tab
on every side.

Logos are validated as strictly square, 256-2048px, static PNG, WebP or JPEG
(`internal/plugins/logo.go:26-27,85-87,119`). SVG and non-square images never
reach the Console, so a round crop only ever takes the four corners of a
square (21.5% of its area).

## What to build

Only the Canvas tab strip changes.

| | today | after |
|---|---|---|
| capsule height / padding / tab gap | 44 / 2 / 2pt | unchanged |
| tab circle | 38pt, 2pt border | unchanged |
| logo | 20pt rounded square | 34pt circle |
| logo edge to capsule edge | 11pt | 4pt (ring 2 + padding 2) |
| between neighbouring logos | 20pt | 6pt (ring 2 + gap 2 + ring 2) |

1. `PluginLogo` gets `shape?: "square" | "circle"`, default `"square"`
   (`LogoMark` already has the same pair, `components/shared/LogoMark.tsx:10`).
   With `"circle"` the plate and its hairline are `rounded-full` (no
   `corner-squircle`: `components/corners.ts` keeps circles circular), still
   `bg-logo overflow-hidden`, the image still `cover`, centred, at the full
   side. Update the comment at `PluginLogo.tsx:24-26`.
2. The Canvas tab passes `shape="circle"` and `size={34}`: the logo fills the
   tab's content box, exactly inside its 2pt border.
3. A plugin without a logo, and any logo until its image has decoded, shows
   the same 34pt round `bg-logo` plate with a 16pt `PhPuzzlePiece` in
   `logo-foreground`, so every tab of the strip is the same disc and nothing
   changes shape when the image arrives. (Today's bare glyph goes.)
4. The logo covers the tab's fill, so on these tabs the 2pt ring carries the
   state instead of the fill:
   - at rest: transparent (the capsule's card shows, as today);
   - hover and press: `line`;
   - selected: `blue`;
   - keyboard focus: `foreground`, so that focus is told apart from
     selected (both sit on this one border; a tab list's focus is always on
     the selected tab).
   Make this an opt-in of a `HeadTab` (for example a flag beside
   `renderIcon`), not the look of every head tab: Contacts, Jobs and the
   workspace panel's own tabs keep the blue tint. The dip in the hairline
   under the current tab (`HeadTabsRule`) stays as it is.
5. Transparent logos need nothing new: transparent pixels show the `logo`
   plate, which is light in dark themes too (`docs/console/logo-marks.md`).

Docs:

- `docs/plugins.md` (the `logo` entry, line 224) and
  `web/vitepress/docs/guide/plugins.md:129`: say the Canvas tab crops the
  logo to a circle, so what matters should lie inside the centred circle
  whose diameter is the image's side.
- `docs/console/logo-marks.md`: a plugin's logo is round in a Canvas tab and
  a rounded square elsewhere.

Out of scope, unchanged: the logo everywhere else (sidebar nav 14/16pt,
Canvas dialog title 20pt, plugin list and topic plugins dialog 32pt, install
preview 36pt, detail 44pt), the capsule's geometry, logo validation, the
manifest and its schema, and any Go code. No per-plugin option to opt out of
the crop.

## Known trade-offs (accepted with the design)

- A logo with content in its corners (a corner badge, a full-width wordmark)
  loses it. Of the repository's own plugin logos, `plugins/board`'s inner
  card has its four corners clipped and still reads; the others are
  unaffected.
- A selected Canvas tab is a blue ring; other head tabs are a blue tint.
- In dark themes a tab without a logo is a light disc (the `logo` token),
  more visible than today's bare glyph.

## Acceptance

- Canvas strip with a logo plugin and a no-logo plugin: both tabs lay out a
  34 × 34pt logo container centred in the 38pt tab, and the loaded image's
  frame equals the container's (update
  `tests/plugin-canvas.test.tsx:2574-2589`, which pins 20 today).
- The capsule is still 44pt high and the tabs' frames (`tab-<id>`,
  `tab-<id>-box`) are where they are today; a test that already pins them
  passes unchanged.
- A test pins the shapes: the Canvas tab's plate is `rounded-full`; the
  plugin list's, the detail's and the Canvas dialog title's are still the
  rounded square.
- A test pins the ring: transparent at rest, `blue` on the selected tab,
  and no `bg-blue/12` on a Canvas tab; a head tab without the opt-in keeps
  today's classes.
- Selecting, the tab's menu (right click, long press), tooltips, keyboard
  (Left/Right/Home/End, the focus look) and the logo cache and its logout
  clearing work as today.
- `nsh check` and `web/console-nsh/scripts/test.sh` pass.
- The look needs a person's eyes in a running Console, light and dark, with
  a full-bleed logo, a transparent one and a plugin without a logo; and one
  look on the desktop app and Android that the round clip holds there. The
  build note should say whether anybody looked.
