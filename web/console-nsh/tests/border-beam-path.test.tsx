// The loading beam's path (components/motion/BorderBeam.tsx). On a box with continuous corners
// (a thread card at 12pt, a button at 8pt) the beam must ride the curve the renderer draws, not a
// quarter circle: the web's `superellipse(1.7)` at 1.528 times the radius, nsh-core's smoothed
// corner on GTK and Android, and circular corners where the renderer draws those (the desktop
// app's GPUI windows, a browser without `corner-shape`, a box with no room for the curve).
// Headless tests draw no canvas: the path is checked as data and through the calls it makes on a
// recording path, so a return to `roundRect` for these boxes fails here.
import { expect, test } from "nsh/test";
import { CONTINUOUS_REACH, RADIUS } from "../components/corners";
import { beamOutline, type BeamOutline, type BeamPath, continuousCurve, SUPERELLIPSE_EXPONENT, traceBeam } from "../components/motion/BorderBeam";

type Point = [number, number];

/** Points along one corner of an outline, in the corner's frame, from (-reach, 0) to (0, reach). */
const STEPS = 60;
function cornerPoints(outline: BeamOutline, steps = STEPS): Point[] {
  const points: Point[] = [];
  let from: Point = [-outline.reach, 0];
  for (const cubic of outline.corner) {
    for (let i = 0; i <= steps; i++) {
      const t = i / steps;
      const u = 1 - t;
      const at = (k: 0 | 1) => u * u * u * from[k] + 3 * u * u * t * cubic.c1[k] + 3 * u * t * t * cubic.c2[k] + t * t * t * cubic.to[k];
      points.push([at(0), at(1)]);
    }
    from = cubic.to;
  }
  return points;
}

/** The web's corner itself: `superellipse(1.7)` with semi-axes of the reach, centred at (-reach, reach). */
function superellipse(radius: number, steps = 1000): Point[] {
  const a = radius * CONTINUOUS_REACH;
  return Array.from({ length: steps + 1 }, (_, i): Point => {
    const t = ((i / steps) * Math.PI) / 2;
    return [-a + a * Math.sin(t) ** (2 / SUPERELLIPSE_EXPONENT), a - a * Math.cos(t) ** (2 / SUPERELLIPSE_EXPONENT)];
  });
}

/** A quarter circle of `radius` in the corner's frame, with the straight edges it leaves up to `reach`. */
function quarterCircle(radius: number, reach: number, steps = 300): Point[] {
  const points: Point[] = [];
  for (let i = 0; i <= 60; i++) points.push([-reach + ((reach - radius) * i) / 60, 0]);
  for (let i = 0; i <= steps; i++) {
    const phi = -Math.PI / 2 + ((i / steps) * Math.PI) / 2;
    points.push([-radius + radius * Math.cos(phi), radius + radius * Math.sin(phi)]);
  }
  for (let i = 0; i <= 60; i++) points.push([0, radius + ((reach - radius) * i) / 60]);
  return points;
}

/** The farthest any of `points` lies from the polyline `curve`. */
function farthest(points: Point[], curve: Point[]): number {
  let worst = 0;
  for (const [x, y] of points) {
    let nearest = Infinity;
    for (const [cx, cy] of curve) nearest = Math.min(nearest, Math.hypot(x - cx, y - cy));
    worst = Math.max(worst, nearest);
  }
  return worst;
}

const polylineLength = (points: Point[]) => points.slice(1).reduce((sum, p, i) => sum + Math.hypot(p[0] - points[i][0], p[1] - points[i][1]), 0);
const circularPerimeter = (w: number, h: number, r: number) => 2 * (w + h) - 8 * r + 2 * Math.PI * r;

/** A path that records the calls made on it. */
function recorder() {
  const calls: { name: string; args: number[] }[] = [];
  const record =
    (name: string) =>
    (...args: number[]) =>
      void calls.push({ name, args });
  const path: BeamPath = { moveTo: record("moveTo"), lineTo: record("lineTo"), bezierCurveTo: record("bezierCurveTo"), closePath: record("closePath"), roundRect: record("roundRect") };
  return { path, calls, names: () => calls.map((call) => call.name) };
}

// The path is the middle of the box's 1pt hairline: the box's curve at the radius less half a point.
const middle = (radius: number) => radius - 0.5;

// A thread card and a button, as the beam sees them: the box less half a point on each side.
const BOXES = [
  { name: "thread card", radius: RADIUS.card, w: 319, h: 95 },
  { name: "button", radius: RADIUS.control, w: 119, h: 43 },
  { name: "xxs button", radius: 7, w: 63, h: 23 },
];

test("which curve a renderer draws for continuous corners", () => {
  expect(continuousCurve("web", true)).toBe("superellipse");
  // A browser without `corner-shape` (Safari, Firefox) draws circular corners.
  expect(continuousCurve("web", false)).toBe("circular");
  // The desktop app's GPUI windows (macOS, Windows) draw circular corners.
  expect(continuousCurve("macos", true)).toBe("circular");
  expect(continuousCurve("windows", false)).toBe("circular");
  // GTK (the desktop app on Linux), Android and iOS draw the curve.
  for (const os of ["linux", "android", "ios"]) expect(continuousCurve(os, false)).toBe("smoothed");
});

test("on the web the beam follows the superellipse of a card and of a button, not a quarter circle", () => {
  for (const { radius, w, h } of BOXES) {
    const outline = beamOutline(w, h, radius, "superellipse");
    expect(outline.curve).toBe("superellipse");
    expect(outline.radius).toBe(radius);
    // The corner runs 1.528 radii along each edge.
    expect(Math.abs(outline.reach - middle(radius) * CONTINUOUS_REACH)).toBeLessThan(1e-9);
    const points = cornerPoints(outline);
    expect(points[0]).toEqual([-outline.reach, 0]);
    expect(points[points.length - 1]).toEqual([0, outline.reach]);
    // On the border's own curve, well within a tenth of a point...
    const off = farthest(points, superellipse(middle(radius)));
    expect(off).toBeLessThan(0.08);
    // ...where a quarter circle of the radius leaves it by more (what `roundRect` drew).
    const circle = farthest(quarterCircle(middle(radius), outline.reach), superellipse(middle(radius)));
    expect(circle).toBeGreaterThan(0.14);
    expect(circle).toBeGreaterThan(off * 2);
    // The lap is the drawn path's real length (the straight runs and four corners), which is the
    // border's own to a tenth of a point.
    const lap = (corner: Point[]) => 2 * (w + h) - 8 * outline.reach + 4 * polylineLength(corner);
    expect(Math.abs(outline.perimeter - lap(cornerPoints(outline, 400)))).toBeLessThan(0.01);
    expect(Math.abs(outline.perimeter - lap(superellipse(middle(radius))))).toBeLessThan(0.1);
    expect(outline.perimeter).not.toBe(circularPerimeter(w, h, radius));
  }
});

test("natively the beam follows nsh-core's smoothed corner", () => {
  for (const { radius, w, h } of BOXES.slice(0, 2)) {
    const outline = beamOutline(w, h, radius, "smoothed");
    expect(outline.curve).toBe("smoothed");
    // Smoothing 0.6: a transition, the arc, the transition mirrored, over 1.6 radii of each edge.
    expect(outline.corner.length).toBe(3);
    expect(Math.abs(outline.reach - middle(radius) * 1.6)).toBeLessThan(1e-9);
    const points = cornerPoints(outline);
    expect(points[0]).toEqual([-outline.reach, 0]);
    expect(points[points.length - 1]).toEqual([0, outline.reach]);
    // The middle cubic is the arc of the radius about the corner's centre, (-r, r).
    const r = middle(radius);
    for (const [x, y] of points.slice(STEPS + 1, 2 * STEPS + 2)) expect(Math.abs(Math.hypot(x + r, y - r) - r)).toBeLessThan(0.01);
    // Mirrored in the corner's diagonal, inside the box, and never outside a quarter circle's edge lines.
    for (const [i, [x, y]] of points.entries()) {
      const [mx, my] = points[points.length - 1 - i];
      expect(Math.abs(x + my) + Math.abs(y + mx)).toBeLessThan(1e-9);
      expect(x).toBeLessThanOrEqual(1e-9);
      expect(y).toBeGreaterThanOrEqual(-1e-9);
    }
    // The same corner as the web's, to a quarter point, and its own length round the lap.
    expect(farthest(points, [...quarterCircle(0, radius * 2, 1), ...superellipse(r)])).toBeLessThan(0.25);
    expect(Math.abs(outline.perimeter - (2 * (w + h) - 8 * outline.reach + 4 * polylineLength(cornerPoints(outline, 400))))).toBeLessThan(0.01);
    expect(outline.perimeter).not.toBe(circularPerimeter(w, h, radius));
  }
  // With less room than the whole curve it smooths less, as nsh-core does: a 31pt box leaves a
  // 12pt corner 15.5pt of each edge, so the curve runs 15.5/12 radii.
  const tight = beamOutline(100, 30, 12, "smoothed");
  expect(tight.curve).toBe("smoothed");
  expect(Math.abs(tight.reach - (15.5 / 12) * 11.5)).toBeLessThan(1e-9);
  expect(tight.reach).toBeLessThanOrEqual(15);
});

test("circular corners keep the rounded rect exactly", () => {
  // The composer's frame, its round buttons, a pill, the gallery's boxes.
  for (const [w, h, radius] of [
    [599, 53, 27],
    [37, 37, 19],
    [119, 43, 22],
    [127, 37, 2],
    [127, 37, 24],
  ]) {
    const r = Math.min(radius, w / 2, h / 2);
    for (const outline of [beamOutline(w, h, radius), beamOutline(w, h, radius, "circular")]) {
      expect(outline).toEqual({ curve: "circular", radius: r, reach: r, corner: [], perimeter: circularPerimeter(w, h, r) });
      const { path, calls } = recorder();
      traceBeam(path, 0.5, 0.5, w, h, outline);
      expect(calls).toEqual([{ name: "roundRect", args: [0.5, 0.5, w, h, r] }]);
    }
  }
});

test("a continuous corner without room for its curve is circular, as the renderers draw it", () => {
  // A pill and a circle: every backend draws them round.
  for (const curve of ["superellipse", "smoothed"] as const) {
    for (const [w, h, radius] of [
      [119, 43, 22],
      [37, 37, 19],
    ]) {
      const outline = beamOutline(w, h, radius, curve);
      const r = Math.min(radius, w / 2, h / 2);
      expect(outline.curve).toBe("circular");
      expect(outline.corner).toEqual([]);
      expect(outline.perimeter).toBe(circularPerimeter(w, h, r));
    }
  }
  // A 38pt box with corners of 18.5pt is no circle: the web has no room for its curve, and nsh-core
  // smooths what little edge is left.
  expect(beamOutline(37, 37, 18.5, "superellipse").curve).toBe("circular");
  expect(beamOutline(37, 37, 18.5, "smoothed").curve).toBe("smoothed");
  // The web: 1.528 radii must fit half the box's shorter side (the path's, and half a point).
  // (Natively the same 24pt box smooths its 8pt corners less; only a box with no edge left is round.)
  expect(beamOutline(63, 23, 8, "superellipse").curve).toBe("circular"); // a 24pt box: 12.2 > 12
  expect(beamOutline(63, 23, 7, "superellipse").curve).toBe("superellipse"); // 10.7 <= 12
  expect(beamOutline(63, 24, 8, "superellipse").curve).toBe("superellipse"); // a 25pt box: 12.2 <= 12.5
  // ...and the curve never passes the middle of the side it was fitted to.
  expect(beamOutline(63, 24, 8, "superellipse").reach).toBeLessThanOrEqual(12);
});

test("a continuous path is traced with curves, clockwise from the top edge, and closed", () => {
  for (const curve of ["superellipse", "smoothed"] as const) {
    for (const { radius, w, h } of BOXES) {
      const outline = beamOutline(w, h, radius, curve);
      const { path, calls, names } = recorder();
      traceBeam(path, 0.5, 0.5, w, h, outline);
      const cubics = outline.corner.length;
      expect(names()).not.toContain("roundRect");
      expect(names().filter((name) => name === "bezierCurveTo").length).toBe(4 * cubics);
      expect(names()).toEqual(["moveTo", ...Array.from({ length: 4 }, () => ["lineTo", ...Array.from({ length: cubics }, () => "bezierCurveTo")]).flat(), "closePath"]);
      // It starts where `roundRect` does, past the top-left corner, so a dash offset is the same place.
      expect(calls[0].args).toEqual([0.5 + outline.reach, 0.5]);
      // Each corner begins on its edge and ends on the next: top right, bottom right, bottom left, top left.
      const lines = calls.filter((call) => call.name === "lineTo").map((call) => call.args);
      const ends = calls.filter((_, i) => calls[i + 1]?.name !== "bezierCurveTo" && calls[i].name === "bezierCurveTo").map((call) => call.args.slice(4));
      const near = (got: number[], want: number[]) => expect(Math.abs(got[0] - want[0]) + Math.abs(got[1] - want[1])).toBeLessThan(1e-9);
      const [x0, y0, x1, y1, p] = [0.5, 0.5, 0.5 + w, 0.5 + h, outline.reach];
      [
        [x1 - p, y0],
        [x1, y1 - p],
        [x0 + p, y1],
        [x0, y0 + p],
      ].forEach((want, i) => near(lines[i], want));
      [
        [x1, y0 + p],
        [x1 - p, y1],
        [x0, y1 - p],
        [x0 + p, y0],
      ].forEach((want, i) => near(ends[i], want));
      // Every point drawn stays in the box.
      for (const { args } of calls) {
        for (let i = 0; i < args.length; i += 2) {
          expect(args[i]).toBeGreaterThanOrEqual(x0 - 1e-9);
          expect(args[i]).toBeLessThanOrEqual(x1 + 1e-9);
          expect(args[i + 1]).toBeGreaterThanOrEqual(y0 - 1e-9);
          expect(args[i + 1]).toBeLessThanOrEqual(y1 + 1e-9);
        }
      }
    }
  }
});
