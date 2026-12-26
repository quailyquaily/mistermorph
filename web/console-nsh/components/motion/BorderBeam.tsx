// The loading state (design/ui-refresh.html §5–6): a short gradient segment riding a box's own
// 1pt border clockwise, one lap per 2.3s at a constant speed round the corners, with a faint
// blurred copy under it. Put it last inside a `relative` box that has the border: it reaches out
// by the border's width to lie on it (so the box must not clip) and takes no presses. The segment
// is a run of dashes on the rounded-rect path, each a step of the gradient (clear tail → the tone
// at 72% → its light head), their offsets driven by one animated value, so the beam moves natively
// without redrawing. Reduced motion: it rests at the top left, 12% along the border.
//
// The path is the border's: quarter circles by default, and with `continuous` (a box with the
// console's continuous corners, components/corners.ts) the curve this window's renderer draws for
// them (`continuousCurve`), so the beam, its halo and its track stay on the border round the turn.
import { Canvas, cleanup, computed, createAnimatedValue, Easing, Path2D, platform, untracked, reduceMotion, token } from "nsh";
import { CONTINUOUS_REACH } from "../corners";
import { mix, withAlpha } from "./color";

export type BeamTone = "blue" | "red" | "amber";

const LAP_MS = 2300;
const SLICES = 14;
const REST = 0.12;

const BEAM_TONE_COLORS: Record<BeamTone, () => [string, string]> = {
  red: computed((): [string, string] => [String(token("danger")), "#e9b3bf"]),
  amber: computed((): [string, string] => [String(token("warn-dark")), "#efc88c"]),
  blue: computed((): [string, string] => [String(token("blue")), String(token("blue-lighter"))]),
};

/** Each tone's body (at 72%) and head colours, from the theme. */
function toneColors(tone: BeamTone): [string, string] {
  return BEAM_TONE_COLORS[tone]();
}

/** The gradient at `t` (0 tail .. 1 head): transparent → body at 0.72 → head. */
function beamColor(body: string, head: string, t: number) {
  return t <= 0.72 ? withAlpha(body, t / 0.72) : mix(body, head, (t - 0.72) / 0.28);
}

/* ---------- the path ---------- */

/**
 * How a renderer draws a corner: a quarter circle; the web's CSS `corner-shape: superellipse(1.7)`
 * with its radius scaled to the continuous reach (nsh.js `placeCorners`); or nsh-core's smoothed
 * corner (`shape.rs`: a circular arc between two cubic transitions, Figma's corner smoothing at
 * 0.6), which GTK and Android draw and Core Animation's continuous curve is taken for.
 */
export type BeamCurve = "circular" | "superellipse" | "smoothed";

/**
 * The curve the renderer of `os` (`platform.os`) draws for `borderCurve: "continuous"`. `platform.os`
 * is the signal for the desktop app's GPUI windows: the Console's only nsh backend on macOS and on
 * Windows is nsh-platform-gpui (desktop/nsh/Cargo.toml), which draws continuous corners circular
 * (its decor.rs), while its Linux windows are GTK (nsh-platform-linux), which draws nsh-core's
 * curve, as Android does; iOS draws Core Animation's. A Console built for nsh's native macOS
 * backend would report "macos" too and could not be told from GPUI here: there is none. On the web
 * the curve needs CSS `corner-shape` (`cornerShape`; Chromium), else the corners are circular.
 */
export function continuousCurve(os: string, cornerShape: boolean): BeamCurve {
  if (os === "web") return cornerShape ? "superellipse" : "circular";
  if (os === "macos" || os === "windows") return "circular";
  return "smoothed";
}

/** nsh.js's own test for `corner-shape` (its `CORNER_SHAPE`). */
function cornerShapeDrawn(): boolean {
  const css = (globalThis as { CSS?: { supports?: (property: string, value: string) => boolean } }).CSS;
  try {
    return css?.supports?.("corner-shape", "squircle") === true;
  } catch {
    return false;
  }
}

/** The continuous corners' curve in this window. */
const WINDOW_CURVE = continuousCurve(platform.os, platform.os === "web" && cornerShapeDrawn());

/** The exponent of CSS `superellipse(1.7)`: |x|^n + |y|^n = 1. */
export const SUPERELLIPSE_EXPONENT = 2 ** 1.7;
/** nsh-core's corner smoothing (`shape.rs` `SMOOTHING`). */
const SMOOTHING = 0.6;
// Half a superellipse corner as one cubic, for a reach of 1: the handle along the edge, and the
// one back along the diagonal's tangent. Fitted to the curve: within 0.0023 of the reach (0.04pt
// at the cards' 12pt radius).
const SUPERELLIPSE_EDGE_HANDLE = 0.45;
const SUPERELLIPSE_DIAGONAL_HANDLE = 0.225;

/**
 * A cubic of a corner, in the corner's own frame: `a` runs along the edge the path arrives by and
 * `b` along the edge it leaves by, both 0 at the box's corner point. A corner starts at
 * (-reach, 0) and ends at (0, reach); each cubic starts where the one before it ended.
 */
export type CornerCubic = { c1: [number, number]; c2: [number, number]; to: [number, number] };

/** The path a beam rides round a box. */
export interface BeamOutline {
  /** The curve of its corners: "circular" too where a continuous corner has no room for its curve. */
  curve: BeamCurve;
  /** The box's radius, fitted to it. */
  radius: number;
  /** How far a corner runs along each edge of the path: the radius for circular corners. */
  reach: number;
  /** One corner's cubics; none for circular corners, which are drawn by `roundRect`. */
  corner: CornerCubic[];
  /** The whole path's length. */
  perimeter: number;
}

/** A cubic's length from `from`: Simpson's rule on its speed (exact to well under 0.001pt here). */
function cubicLength(from: [number, number], cubic: CornerCubic): number {
  const speed = (t: number) => {
    const u = 1 - t;
    const d = (i: 0 | 1) => 3 * u * u * (cubic.c1[i] - from[i]) + 6 * u * t * (cubic.c2[i] - cubic.c1[i]) + 3 * t * t * (cubic.to[i] - cubic.c2[i]);
    return Math.hypot(d(0), d(1));
  };
  const steps = 32;
  let sum = speed(0) + speed(1);
  for (let i = 1; i < steps; i++) sum += speed(i / steps) * (i % 2 ? 4 : 2);
  return sum / (3 * steps);
}

/** The web's corner of `radius`: two cubics, mirrored in the corner's diagonal. */
function superellipseCorner(radius: number): { reach: number; corner: CornerCubic[] } {
  const reach = radius * CONTINUOUS_REACH;
  // Where the curve crosses the diagonal (where a circle of the radius does, within 0.01pt), and
  // the handle back from there, along the tangent.
  const m = reach * (1 - 2 ** (-1 / SUPERELLIPSE_EXPONENT));
  const edge = reach * SUPERELLIPSE_EDGE_HANDLE;
  const back = (reach * SUPERELLIPSE_DIAGONAL_HANDLE) / Math.SQRT2;
  return {
    reach,
    corner: [
      { c1: [-reach + edge, 0], c2: [-m - back, m - back], to: [-m, m] },
      { c1: [-m + back, m + back], c2: [0, reach - edge], to: [0, reach] },
    ],
  };
}

/**
 * nsh-core's corner of `radius` (`shape.rs` `rounded_rect` and `params`, for equal radii) at
 * `smoothing` (0.6 with room, less without): a transition, the arc, the transition mirrored.
 * Without any smoothing it is a quarter circle (no cubics).
 */
function smoothedCorner(radius: number, smoothing: number): { reach: number; corner: CornerCubic[] } {
  const r = radius;
  const p = (1 + smoothing) * r;
  const arc = (Math.PI / 2) * (1 - smoothing);
  const arcLength = Math.sin(arc / 2) * r * Math.SQRT2;
  const beta = (Math.PI / 4) * smoothing;
  const c = r * Math.tan((Math.PI / 2 - arc) / 4) * Math.cos(beta);
  const d = c * Math.tan(beta);
  const b = Math.max(0, (p - arcLength - c - d) / 3);
  const a = 2 * b;
  if (a + b + c <= 1e-9 * r) return { reach: r, corner: [] };
  // The arc, on the circle centred at (-r, r), as one cubic.
  const k = (4 / 3) * Math.tan(arc / 4) * r;
  const on = (phi: number): [number, number] => [-r + r * Math.cos(phi), r + r * Math.sin(phi)];
  const start = -Math.PI / 4 - arc / 2;
  const end = -Math.PI / 4 + arc / 2;
  const [p0, p3] = [on(start), on(end)];
  return {
    reach: p,
    corner: [
      { c1: [-p + a, 0], c2: [-p + a + b, 0], to: [-p + a + b + c, d] },
      { c1: [p0[0] - k * Math.sin(start), p0[1] + k * Math.cos(start)], c2: [p3[0] + k * Math.sin(end), p3[1] - k * Math.cos(end)], to: p3 },
      { c1: [0, p - a - b], c2: [0, p - a], to: [0, p] },
    ],
  };
}

/** Half the 1pt hairline the beam lies on: the path runs this far inside the box. */
const HAIRLINE_MIDDLE = 0.5;

/**
 * The path round a box's hairline: `w` by `h` is the hairline's middle (the box less half a point
 * on each side), `radius` the box's own, its corners drawn as `curve`.
 *
 * Circular corners are the rounded rect of the radius, as the beam always was. A continuous curve
 * is the middle of the hairline that the renderer draws: the box's curve half a point in, which is
 * the same curve at the radius less half a point (measured on Chrome's `corner-shape` border, the
 * path lies within 0.05pt of it; the curve at the whole radius is as far off it as a circle is).
 * Like the renderers, a continuous corner without room for its curve is circular: on the web where
 * 1.528 times the radius does not fit half the box's shorter side, natively where nothing of the
 * edge is left to smooth over (between, nsh-core smooths less).
 */
export function beamOutline(w: number, h: number, radius: number, curve: BeamCurve = "circular"): BeamOutline {
  const half = Math.min(w, h) / 2;
  const r = Math.max(0, Math.min(radius, half));
  let shaped: { reach: number; corner: CornerCubic[] } = { reach: r, corner: [] };
  // The renderers' rules are on the box itself, whose half side and radius are these.
  const room = half + HAIRLINE_MIDDLE;
  const boxRadius = Math.max(0, Math.min(radius, room));
  const middle = boxRadius - HAIRLINE_MIDDLE;
  if (middle > 0) {
    if (curve === "superellipse" && boxRadius * CONTINUOUS_REACH <= room) shaped = superellipseCorner(middle);
    else if (curve === "smoothed") shaped = smoothedCorner(middle, Math.max(0, Math.min(SMOOTHING, room / boxRadius - 1)));
  }
  if (!shaped.corner.length) {
    return { curve: "circular", radius: r, reach: r, corner: [], perimeter: 2 * (w + h) - 8 * r + 2 * Math.PI * r };
  }
  let turn = 0;
  let from: [number, number] = [-shaped.reach, 0];
  for (const cubic of shaped.corner) {
    turn += cubicLength(from, cubic);
    from = cubic.to;
  }
  return { curve, radius: r, reach: shaped.reach, corner: shaped.corner, perimeter: 2 * (w + h) - 8 * shaped.reach + 4 * turn };
}

/** The path calls an outline makes (`Path2D`'s, as a test can record them). */
export type BeamPath = {
  moveTo(x: number, y: number): void;
  lineTo(x: number, y: number): void;
  bezierCurveTo(c1x: number, c1y: number, c2x: number, c2y: number, x: number, y: number): void;
  closePath(): void;
  roundRect(x: number, y: number, w: number, h: number, radius: number): void;
};

/**
 * Adds `outline` round the box at (`x`, `y`), `w` by `h`, to `path`: clockwise from the left end
 * of the top edge, where `roundRect` starts too, so a dash offset means the same place on both.
 */
export function traceBeam(path: BeamPath, x: number, y: number, w: number, h: number, outline: BeamOutline) {
  if (!outline.corner.length) {
    path.roundRect(x, y, w, h, outline.radius);
    return;
  }
  // Each corner point, the direction the path arrives along and the one it leaves along.
  const corners: [number, number, number, number, number, number][] = [
    [x + w, y, 1, 0, 0, 1],
    [x + w, y + h, 0, 1, -1, 0],
    [x, y + h, -1, 0, 0, -1],
    [x, y, 0, -1, 1, 0],
  ];
  path.moveTo(x + outline.reach, y);
  for (const [cx, cy, ux, uy, vx, vy] of corners) {
    const at = ([a, b]: [number, number]): [number, number] => [cx + ux * a + vx * b, cy + uy * a + vy * b];
    path.lineTo(...at([-outline.reach, 0]));
    for (const cubic of outline.corner) path.bezierCurveTo(...at(cubic.c1), ...at(cubic.c2), ...at(cubic.to));
  }
  path.closePath();
}

/* ---------- the beam ---------- */

export function BorderBeam(props: {
  /** The segment's length in points: 96 on the composer, 64 on md/sm buttons, 40 on xs/xxs. */
  length: number;
  tone?: BeamTone;
  /** The box's corner radius (default 2, the console's `--radius`). */
  radius?: number;
  /**
   * The box has continuous corners (`corner-squircle`, components/corners.ts): the beam follows
   * the curve this window draws for them. Leave it out for a pill, a circle or any circular corner.
   */
  continuous?: boolean;
  /** A hairline drawn round the box under the beam, for a box without a border of its own. */
  track?: string;
  /** The box's border width (default 1): the beam lies on the border's outer edge. */
  border?: number;
  testID?: string;
}) {
  const phase = createAnimatedValue(REST);
  const still = untracked(reduceMotion);
  if (!still) {
    phase.set(0);
    void phase.keyframes([0, 1], { duration: LAP_MS, easing: Easing.linear, iterations: "infinite" });
  }
  cleanup(() => void phase.stop());

  return (
    <Canvas
      accessibilityElementsHidden
      testID={props.testID}
      class="absolute"
      style={{ left: -(props.border ?? 1), top: -(props.border ?? 1), right: -(props.border ?? 1), bottom: -(props.border ?? 1), pointerEvents: "none" }}
      draw={(cx, size) => {
        const [body, head] = toneColors(props.tone ?? "blue");
        const w = size.width - 1;
        const h = size.height - 1;
        if (w <= 2 || h <= 2) return;
        const outline = beamOutline(w, h, props.radius ?? 2, props.continuous ? WINDOW_CURVE : "circular");
        // The path's length; the dash pattern repeats once per lap.
        const perimeter = outline.perimeter;
        const length = Math.min(props.length, perimeter * 0.45);
        const slice = length / SLICES;
        const border = new Path2D();
        traceBeam(border, 0.5, 0.5, w, h, outline);
        const colors = Array.from({ length: SLICES }, (_, k) => beamColor(body, head, (k + 0.5) / SLICES));
        const dash: [number, number] = [slice + 0.15, perimeter - slice - 0.15];
        const offsets = Array.from({ length: SLICES }, (_, k) => {
          const at = k * slice;
          return phase.interpolate({ inputRange: [0, 1], outputRange: [-at, -at - perimeter] });
        });
        const pass = (lineWidth: number, alpha: number) => {
          cx.lineWidth = lineWidth;
          cx.globalAlpha = alpha;
          cx.lineCap = "butt";
          // Slightly long slices so neighbours overlap and leave no seams.
          cx.setLineDash(dash);
          for (let k = 0; k < SLICES; k++) {
            cx.strokeStyle = colors[k];
            cx.lineDashOffset = offsets[k];
            cx.stroke(border);
          }
        };
        if (props.track) {
          cx.lineWidth = 1;
          cx.strokeStyle = props.track;
          cx.stroke(border);
        }
        // Layered halo strokes approximate a 3pt Gaussian glow without per-slice software shadowBlur masks.
        pass(4.5, 0.09);
        pass(2.5, 0.18);
        pass(1, 1);
      }}
    />
  );
}
