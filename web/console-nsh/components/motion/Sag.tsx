// The soft sag (design/ui-refresh.html §1–2): a hairline that dips beside what is selected, as
// `offset = d · (1 − u²)²` with `u` the distance from the dip's centre over its half-span `h`, so
// it leaves and rejoins the straight line with no kink. The dip is sized to what it marks: 3pt
// deep, its half-span 0.7 of the item's length, so it stays close to that item.
//
// The dip is drawn around 0 with the straight line running far past both ends and moved along the
// line by a translation; its place, its span and its depth are animated values, so a change of
// selection runs natively, without redrawing: the dip glides to the next item (320 ms, a long
// settle), taking that item's span on the way, and eases a little shallower while it travels,
// sinking back in as it lands. It sinks in and flattens out the same way when something is
// selected after nothing, or nothing after something. Over the straight line the dip's own stroke
// fades from the line's colour to blue at its deepest point and back. The sidebar's highlight
// (BandEdge) glides the same way, on an edge that stays straight beside it.
import { Canvas, cleanup, createAnimatedValue, effect, Easing, token, untracked, View } from "nsh";
import type { CanvasRenderingContext2D, JSX } from "nsh";
import { withAlpha } from "./color";
import { motionMs } from "./tokens";

const GLIDE_MS = 320;
const GLIDE_EASE = Easing.bezier(0.3, 0.7, 0.2, 1);
/** How shallow the dip gets mid-glide, as a share of its depth. */
const TRAVEL_DEPTH = 0.55;
/** The dip's depth, and its half-span over the selected item's size (a 38pt toggle: 27pt). */
const DEPTH = 3;
const SPAN = 0.7;
const STEPS = 48;

/** The half-span of a dip beside an item `size` points long (never under 16). */
export function sagHalf(size: number) {
  return Math.max(16, size * SPAN);
}

/** The dip's place along the line, its half-span and its depth (0 when nothing is selected), animated. */
function createSag(center: () => number | null, half: () => number, depth: number) {
  const at = createAnimatedValue(0);
  const span = createAnimatedValue(untracked(half));
  const deep = createAnimatedValue(0);
  // 1 while something is selected: what marks the selection besides the dip shows with it.
  const on = createAnimatedValue(0);
  let shown = false;
  effect(() => {
    const c = center();
    const h = half();
    untracked(() => {
      const duration = motionMs(GLIDE_MS);
      if (c === null) {
        if (shown) {
          void deep.timing(0, { duration, easing: GLIDE_EASE });
          void on.timing(0, { duration, easing: GLIDE_EASE });
        }
        shown = false;
        return;
      }
      if (!shown) {
        // A selection after none: the dip sinks in where the item is.
        at.set(c);
        span.set(h);
        void deep.timing(depth, { duration, easing: GLIDE_EASE });
        void on.timing(1, { duration, easing: GLIDE_EASE });
        shown = true;
        return;
      }
      void at.timing(c, { duration, easing: GLIDE_EASE });
      void span.timing(h, { duration, easing: GLIDE_EASE });
      if (duration > 0) {
        void deep.keyframes(
          [
            { offset: 0, value: depth },
            { offset: 0.4, value: depth * TRAVEL_DEPTH, easing: "easeOut" },
            { offset: 1, value: depth, easing: "easeInOut" },
          ],
          { duration },
        );
      }
    });
  });
  cleanup(() => {
    for (const value of [at, span, deep, on]) void value.stop();
  });
  return { at, span, deep, on };
}

/** The sag's profile over `u` from -1 to 1, as (u, across) pairs: `across` is the dip's depth there over `depth`. */
const PROFILE: [number, number][] = Array.from({ length: STEPS + 1 }, (_, k) => {
  const u = -1 + (2 * k) / STEPS;
  return [u, (1 - u * u) ** 2];
});

/** A blue that fades out at both ends of the dip, laid along the axis from -half to half. */
function dipGradient(cx: CanvasRenderingContext2D, half: number) {
  const blue = String(token("blue"));
  const gradient = cx.createLinearGradient(-half, 0, half, 0);
  gradient.addColorStop(0, withAlpha(blue, 0));
  gradient.addColorStop(0.5, withAlpha(blue));
  gradient.addColorStop(1, withAlpha(blue, 0));
  return gradient;
}

/**
 * A horizontal hairline along the bottom of a head that sags under the selected control.
 * `center` is the x of that control's centre in the canvas (null: none, a straight line);
 * `color` is the straight line's colour (it may be transparent). Place it absolutely, its top on
 * the line: it draws the 1pt line with its middle `line` points down (0.7 unless given) and the
 * dip below it. At 0.5 the line fills the canvas's first point exactly.
 */
export function SagRule(props: { center: () => number | null; half: number; color: string; depth?: number; line?: number; class?: string }) {
  const depth = untracked(() => props.depth ?? DEPTH);
  const y = untracked(() => props.line ?? 0.7);
  const sag = createSag(props.center, () => props.half, depth);
  return (
    <Canvas
      accessibilityElementsHidden
      class={props.class}
      style={{ pointerEvents: "none" }}
      draw={(cx, size) => {
        const far = size.width + 64;
        const point = (u: number, across: number) => [sag.span.mul(u), sag.deep.mul(across).add(y)] as const;
        cx.beginPath();
        cx.rect(0, 0, size.width, size.height);
        cx.clip();
        cx.translate(sag.at, 0);
        cx.lineCap = "round";
        cx.lineJoin = "round";
        cx.lineWidth = 1;
        cx.strokeStyle = props.color;
        cx.beginPath();
        cx.moveTo(-far, y);
        for (const [u, across] of PROFILE) cx.lineTo(...point(u, across));
        cx.lineTo(far * 2, y);
        cx.stroke();
        cx.lineWidth = 1.4;
        cx.globalAlpha = sag.deep.div(depth);
        cx.strokeStyle = dipGradient(cx, props.half);
        cx.beginPath();
        PROFILE.forEach(([u, across], index) => {
          if (index === 0) cx.moveTo(...point(u, across));
          else cx.lineTo(...point(u, across));
        });
        cx.stroke();
      }}
    />
  );
}

/** One step of a line's path: move, line, quadratic curve (control, end), or an arc drawn anticlockwise (centre, radius, from, to). */
export type PathStep =
  | ["M", number, number]
  | ["L", number, number]
  | ["Q", number, number, number, number]
  | ["A", number, number, number, number, number];

/**
 * A column's edge in a canvas `overhang` wider than the column: the edge's x (the middle of its
 * 1pt line, which fills the column's last point), and the radius of the corners it bends around
 * at the canvas's top and bottom: `corner`, less in a canvas too low for two of them or with less
 * overhang than a corner is wide.
 */
export function edgeGeometry(size: { width: number; height: number }, overhang = 0, corner = 0) {
  const x = size.width - overhang - 0.5;
  const radius = Math.max(0, Math.min(corner, overhang, Math.floor(size.height / 2)));
  return { x, radius };
}

/**
 * The edge's line from the canvas's top to its bottom, as one path. With a `radius` it bends to
 * the right at both ends, around what lies beside the column with corners of that radius: the
 * line runs outside those corners (its middle half a point further out), so it leaves the canvas
 * along its top and bottom, thinning to nothing where the corner ends, with no blunt end.
 */
export function edgePath(height: number, x: number, radius: number): PathStep[] {
  if (radius <= 0) return [["M", x, 0], ["L", x, height]];
  const r = radius + 0.5;
  return [
    ["M", x + r, -0.5],
    ["A", x + r, radius, r, -Math.PI / 2, Math.PI],
    ["L", x, height - radius],
    ["A", x + r, height - radius, r, Math.PI, Math.PI / 2],
  ];
}

/**
 * The end of a hairline across a column, where it bends up into the column's edge in an arc of
 * `radius`: in a square canvas of `size` (the radius and the edge's own point) whose right side
 * is the column's and whose last row is the hairline's. The edge's line is drawn apart from it
 * (BandEdge), so the bend is drawn only inside `clip` (x, y, width, height), which ends where the
 * edge's line starts: where the two run together the line is painted once, and stays one even
 * tone in a translucent colour.
 */
export function ruleBend(radius: number): { size: number; steps: PathStep[]; clip: [number, number, number, number] } {
  const size = radius + 1;
  const x = size - 0.5;
  const y = size - 0.5;
  return {
    size,
    steps: [
      ["M", 0, y],
      ["L", x - radius, y],
      ["Q", x, y, x, y - radius],
    ],
    clip: [0, 0, size - 1, size],
  };
}

function trace(cx: CanvasRenderingContext2D, steps: PathStep[], more = false) {
  for (const step of steps) {
    if (step[0] === "M") {
      if (more) cx.lineTo(step[1], step[2]);
      else cx.moveTo(step[1], step[2]);
    } else if (step[0] === "L") cx.lineTo(step[1], step[2]);
    else if (step[0] === "Q") cx.quadraticCurveTo(step[1], step[2], step[3], step[4]);
    else cx.arc(step[1], step[2], step[3], step[4], step[5], true);
  }
}

/**
 * A column's fill, its right edge, and the selected item's highlight: a band `size` tall across
 * the column, its right side on the edge, its top and bottom flaring into the edge in an arc of
 * `radius` each, so the band and the edge read as one line. `center` is that item's centre (y) in
 * the canvas, or null. Put it first in the column, absolutely over the whole of it, in place of
 * the column's own background, border and row highlight. The band glides to the next item as a
 * tab rule's dip does; a nav is not a set of tabs, so the edge itself stays straight beside it.
 *
 * With `corner` (and an `overhang` to draw it in: the canvas then reaches that far past the
 * column's right side, over what lies beside it, taking no presses), the edge bends to the right
 * into the canvas's top and bottom, and the column's fill fills what is left outside each bend:
 * what lies beside the column reads as a sheet with rounded corners.
 *
 * `span`: the column's greatest width. With it the drawing places itself over the column (no
 * `class` needed) in a canvas that wide (and the overhang) whatever the column's width is, held
 * by a 1pt anchor on the column's right side. A column whose width eases (`LayoutAnimation`) then
 * only moves the anchor, and never resizes the canvas. A resized canvas is drawn once, at its new
 * size, and shown stretched to its box until the easing ends (the web animates the box, not the
 * drawing): a straight edge survives that, but the corners would stretch sideways and the
 * overhang with them, pulling the edge off the column's side. The anchor's place is the one
 * figure that eases, and it eases as the column's width does, a whole number of points from it:
 * the two are rounded to the same pixel in every frame. What of the canvas is left of the column
 * lies outside the window.
 */
export function BandEdge(props: {
  center: () => number | null;
  fill: string;
  line: string;
  band: { size: number; color: string; radius?: number };
  overhang?: number;
  corner?: number;
  span?: number;
  class?: string;
  testID?: string;
}) {
  const sag = createSag(props.center, () => props.band.size, 0);
  const overhang = untracked(() => props.overhang ?? 0);
  const span = untracked(() => props.span);
  const anchored = (canvas: JSX.Element) =>
    span === undefined ? (
      canvas
    ) : (
      <View class="absolute bottom-0 right-0 top-0 w-px" style={{ pointerEvents: "none" }}>
        {canvas}
      </View>
    );
  return anchored(
    <Canvas
      accessibilityElementsHidden
      class={span === undefined ? props.class : "absolute bottom-0 top-0"}
      testID={props.testID}
      style={{ pointerEvents: "none", ...(span !== undefined ? { left: 1 - span, width: span + overhang } : overhang > 0 ? { right: -overhang } : {}) }}
      draw={(cx, size) => {
        const { x, radius } = edgeGeometry(size, overhang, props.corner);
        const edge = edgePath(size.height, x, radius);
        cx.beginPath();
        cx.rect(0, 0, size.width, size.height);
        cx.clip();
        cx.fillStyle = props.fill;
        if (radius > 0) {
          cx.beginPath();
          cx.moveTo(0, -0.5);
          trace(cx, edge, true);
          cx.lineTo(x + radius + 0.5, size.height + 0.5);
          cx.lineTo(0, size.height + 0.5);
          cx.closePath();
          cx.fill();
        } else {
          cx.fillRect(0, 0, x, size.height);
        }
        cx.save();
        cx.translate(0, sag.at);
        const top = -props.band.size / 2;
        const bottom = props.band.size / 2;
        const r = Math.min(props.band.radius ?? 6, props.band.size / 2);
        cx.globalAlpha = sag.on;
        cx.fillStyle = props.band.color;
        cx.beginPath();
        cx.moveTo(0, top);
        cx.lineTo(x - r, top);
        cx.quadraticCurveTo(x, top, x, top - r);
        cx.lineTo(x, bottom + r);
        cx.quadraticCurveTo(x, bottom, x - r, bottom);
        cx.lineTo(0, bottom);
        cx.closePath();
        cx.fill();
        cx.restore();
        cx.lineWidth = 1;
        cx.strokeStyle = props.line;
        cx.beginPath();
        trace(cx, edge);
        cx.stroke();
      }}
    />,
  );
}

/**
 * Where a hairline across a column ends: its bend up into the column's edge, in the band's arc.
 * Put it in the hairline's own 1pt row, absolutely, after a straight line that ends `size` points
 * (ruleBend) before the row's right side, which is the column's: the canvas keeps its size and its
 * place on that side, so it moves with the row (a list that scrolls, a column whose width eases)
 * and is never stretched. The row must span the column from its left side (an inset is the
 * straight line's own): the bend's place is then the row's width less its size, and eases with
 * the column's width to the same pixel as the edge (BandEdge `span`).
 */
export function EdgeBend(props: { color: string; radius?: number; testID?: string }) {
  const bend = ruleBend(untracked(() => props.radius ?? 6));
  return (
    <Canvas
      accessibilityElementsHidden
      class="absolute bottom-0 right-0"
      style={{ pointerEvents: "none", width: bend.size, height: bend.size }}
      testID={props.testID}
      draw={(cx) => {
        cx.beginPath();
        cx.rect(...bend.clip);
        cx.clip();
        cx.lineWidth = 1;
        cx.strokeStyle = props.color;
        cx.beginPath();
        trace(cx, bend.steps);
        cx.stroke();
      }}
    />
  );
}
