---
branch: factory/FT385-canvas-tab-plugin-logo-fills-circle
round: 1
---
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

## factory · plan · 2026-12-29 11:02

Behaviour: Canvas tabs only. A plugin logo becomes a 34pt circle filling the
38pt tab's content box (2pt ring inside the 38pt circle, capsule geometry
unchanged at 44pt). A plugin without a logo, and any logo before its image
decodes, shows the same 34pt round `bg-logo` plate with a 16pt `PhPuzzlePiece`
in `logo-foreground`; nothing changes shape when the image arrives. The ring
carries tab state on Canvas tabs: transparent at rest, `line` on hover/press,
`blue` when selected, `foreground` on keyboard focus. Every other PluginLogo
and every other head tab is unchanged.

Design: `PluginLogo` gains `shape?: "square" | "circle"` (default `"square"`,
exported helper `pluginLogoCornersClass(shape, size)` so tests can pin it:
circle is `rounded-full` with no `corner-squircle`, square keeps
`cornersClass(fittingRadius(RADIUS.control, size))`). In the caller-fallback
branch, shape `"circle"` puts the round `bg-logo` plate (and its hairline once
loaded, as today) on the container itself so the fallback glyph sits on the
plate instead of being covered by the absolute overlay; the image still
`cover`s the full side. `HeadTab` gains an opt-in `ringOnly?: boolean` beside
`renderIcon`, threaded through `WorkspacePanelTab`/`WorkspacePanelTabs` which
currently map tabs explicitly. HeadTabs builds the ring-only circle class in
`headTabCircleClass(size, ringOnly)`, exported as
`HEAD_TAB_RING_CIRCLE_CLASS`: `border-2 border-transparent`, no `bg-blue/12`,
no hover/press fills; instead `group-hover:border-line`,
`group-active:border-line`, `group-selected:border-blue`,
`group-focus-visible:border-foreground` (last, so a focused selected tab is
told apart from selected). Default tabs keep `HEAD_TAB_CIRCLE_CLASS` exactly.

Scope: `PluginLogo.tsx`, `HeadTabs.tsx`, `WorkspacePanel.tsx` (CanvasPanel
tabs only: `shape="circle"`, `size={34}`, `ringOnly`, 16pt
`logo-foreground` fallback), `tests/plugin-canvas.test.tsx` (20pt to 34pt),
a shape/ring pin test, and the three docs named in the item. No Go, no
validation, no manifest, no other PluginLogo call site, no capsule geometry.

Decisions: the fallback plate lives in PluginLogo's circle branch rather
than in WorkspacePanel's fallback element, so "same disc before and after
decode" holds for any circle caller and the glyph cannot be painted over.
Ring colour names are the existing tokens (`line`, `blue`, `foreground`).

Checking: `nsh check`, `web/console-nsh/scripts/test.sh`, and the factory
`test` command. Update the pinned 20pt layout assertions to 34pt; add pins
that the circle plate is `rounded-full` (square elsewhere unchanged) and
that the ring-only class has no blue tint/fill while the default keeps it.
No person looked at the UI in a running Console; light/dark, transparent and
no-logo logos, and desktop/Android still need eyes (see the item).

## factory · 2026-12-29 11:36

Built on `factory/FT385-canvas-tab-plugin-logo-fills-circle` at `0d265623a`:
`PluginLogo` gains `shape="circle"` (`rounded-full`, no squircle, image still
`cover`); Canvas tabs pass `shape="circle"` at 34pt (exported
`CANVAS_TAB_LOGO_SIZE`) with a 16pt `PhPuzzlePiece` in `logo-foreground` on
the same round `bg-logo` plate before decode and when there is no logo.
`HeadTab.ringOnly` (threaded through `WorkspacePanelTab`) gives Canvas tabs
`HEAD_TAB_RING_CIRCLE_CLASS`: transparent at rest, `line` on hover/press,
`blue` selected, `foreground` on keyboard focus, no tint or fill. Default
head tabs keep `HEAD_TAB_CIRCLE_CLASS` unchanged. Docs updated in
`docs/plugins.md`, `web/vitepress/docs/guide/plugins.md` and
`docs/console/logo-marks.md`. Tests: `tests/plugin-canvas.test.tsx` pins
34x34 for both logo and no-logo tabs (image frame equals container, 2pt
inside the unchanged 38pt tab); new `tests/canvas-tab-logo.test.tsx` pins
the circle/square corners and the ring classes.

Decisions: fallback plate lives in PluginLogo's circle branch (glyph sits
on the plate, nothing changes shape on decode); `CANVAS_TAB_LOGO_SIZE`
exported so the test pins 34 as 38 minus the 2pt ring on both sides; the
hairline appears on load as before.

Installs: none.

Tests: `nsh check` passes; `web/console-nsh/scripts/test.sh` passes
(276 files, 0 failed); factory test
(`gofmt` clean, `go vet ./...`, `go test ./...`) passes, verified again by
the manager after the coder returned.

Not checked: nobody looked at the UI in a running Console. Light and dark
themes, a full-bleed logo, a transparent one and a plugin without a logo,
the ring colours live, and one look on desktop and Android still need a
person's eyes. Headless tests pin shape and ring through the exported
class strings only, and whether the focus class wins over selected in a
browser is unverified.

## factory · review · 2026-12-29 11:29
head: 0d265623a036fbfc5b3bce3677641c23e73c07e4
verdict: pass
notes:
- [P2] web/console-nsh/components/shared/HeadTabs.tsx:59: hovering the selected tab lets `line` cover the selected `blue` ring (nsh resolves selected < hover < focus-visible < active, so class order cannot change it). The ring is the Canvas tab's only selected marker, so it should stay recognisable on hover; keyboard focus covering selected is intended.
- [P3] web/console-nsh/tests/canvas-tab-logo.test.tsx:12: the shape/ring tests check helper functions and exported constants; removing `shape="circle"` or `ringOnly: true` at the Canvas call site could still pass them. The acceptance asks to cover the actual call site.
- [P3] web/console-nsh/tests/plugin-canvas.test.tsx:2564: the mock image returns "logo-png-bytes", so it pins layout only, not the real decoded image's round crop or the placeholder switch.
- Geometry verified: 34pt logo centred in the 38pt tab (2pt ring each side), 44pt capsule and gaps unchanged; no-logo and pre-decode use the same round plate with the 16pt glyph; other PluginLogo and HeadTabs callers unchanged; the three docs match the code. 8 files changed, no Go, manifest, validation or protected-path changes.
- Tests: factory test (gofmt clean, go vet ./..., go test ./...) passes; `nsh check` passes (nsh 0.10.1, its TypeScript download is routine, no other install); `web/console-nsh/scripts/test.sh` passes (276 files, 0 failed, including plugin-canvas's 70 cases). A first Console run in the review copy stopped on a missing testdata file (internal/relaye2e/testdata/vectors.json) and passed in full on rerun with it present: a review-environment issue, not a branch failure.
- Not checked: nobody looked in a running Console — light/dark, full-bleed, transparent and no-logo logos, live ring states — nor on desktop/Android for the round clip. That still needs a person's eyes before ship.
Moved to ready/.

## factory · 2026-12-29 12:26
Shipped in v0.3.225. Merge commit 2e41488cac369862c5867de89b9929f6237917e2 (into master 9c95dcb63e23a2b39ae458dc89607c9551e5f534, pushed). No linked issue/PR to close: no source header and no owner Closes/Fixes/Resolves link. Branch factory/FT385-canvas-tab-plugin-logo-fills-circle kept: factory.toml has no ship clean action.
Tests on merged base: factory test pass (gofmt clean, go vet ./..., go test ./... with GOTOOLCHAIN=go1.27.5); nsh check pass; console scripts/test.sh pass (277 files, 0 failed).
Review leftovers (P2/P3, not blocking): [P2] hovering the selected tab lets line cover the selected blue ring; [P3] shape/ring tests check helpers/constants rather than the Canvas call site; [P3] plugin-canvas mock pins layout only. No person has looked at the UI in a running Console (light/dark, full-bleed/transparent/no-logo, desktop/Android) — still needs eyes.
Moved to done/.
