// The page Fab (components/ui.tsx): a round button with two registration marks
// (components/fabMark.ts), arcs round its top left and bottom right, each ONE stroke on a decorative
// canvas, so no two separately painted pieces can part (FT157). Headless tests draw no canvas: an
// arc is checked as data and through the calls it makes on a recording context, and where it lies
// round the button through the frames the canvases lay out at (tests/fixtures/fab-app.tsx). The
// button's own shape is checked in Chrome (tests/web/fab-circle.test.tsx).
import { expect, open, test } from "nsh/test";
import { drawFabMark, FAB_MARK, FAB_MARK_SIZE, fabMarkArc, type MarkContext } from "../components/fabMark";

const CORNERS = ["start", "end"] as const;
const close = (a: number, b: number, eps = 1e-9) => Math.abs(a - b) <= eps;

/** Points along a mark's centre line, in its canvas. */
function samples(corner: "start" | "end", steps = 64) {
  const arc = fabMarkArc(corner);
  return Array.from({ length: steps + 1 }, (_, i) => {
    const angle = arc.from + ((arc.to - arc.from) * i) / steps;
    return { x: arc.x + arc.radius * Math.cos(angle), y: arc.y + arc.radius * Math.sin(angle) };
  });
}

test("each mark lies inside its canvas, ends apart, as long on one side of the diagonal as on the other", () => {
  for (const corner of CORNERS) {
    const points = samples(corner);
    for (const { x, y } of points) {
      for (const v of [x, y]) {
        expect(v).toBeGreaterThanOrEqual(FAB_MARK.stroke / 2 - 1e-9);
        expect(v).toBeLessThanOrEqual(FAB_MARK_SIZE - FAB_MARK.stroke / 2 + 1e-9);
      }
    }
    // Mirrored in the diagonal: the first end is the last one with x and y exchanged.
    const first = points[0];
    const last = points[points.length - 1];
    expect(close(first.x, last.y) && close(first.y, last.x)).toBe(true);
    // Still as long as the marks round the square button were (38pt or so), and open.
    const arc = fabMarkArc(corner);
    expect(Math.round(arc.radius * (arc.to - arc.from))).toBe(38);
  }
});

/** A context that records the calls a mark makes on it. */
function recordingContext() {
  const calls: string[] = [];
  const cx: MarkContext & Record<string, unknown> = {
    lineWidth: 0,
    lineCap: "",
    strokeStyle: "",
    beginPath: () => calls.push("beginPath"),
    arc: (...args) => calls.push(`arc ${args.length}`),
    stroke: () => calls.push("stroke"),
  };
  for (const name of ["moveTo", "lineTo", "bezierCurveTo", "fill", "fillRect", "strokeRect", "rect", "roundRect", "closePath", "arcTo", "clip", "setLineDash"]) {
    cx[name] = () => calls.push(name);
  }
  return { cx, calls };
}

test("a mark draws one single stroke in the given ink, clockwise, and fills nothing", () => {
  for (const corner of CORNERS) {
    const { cx, calls } = recordingContext();
    drawFabMark(cx, corner, "#5f7894");
    // Five arguments: no counterclockwise, which would draw the rest of the ring instead.
    expect(calls).toEqual(["beginPath", "arc 5", "stroke"]);
    expect([cx.lineWidth, cx.lineCap, cx.strokeStyle]).toEqual([1, "butt", "#5f7894"]);
  }
});

type Frame = [number, number, number, number];

function partsOf(app: { texts(): string[] }): Record<string, Frame> {
  const line = app.texts().find((text) => text.startsWith("parts="));
  return JSON.parse(line?.slice("parts=".length) ?? "{}");
}

const FABS = ["plain", "disabled", "icon"];

async function openFabs(options: { platform: "linux" | "android"; width: number; reducedMotion?: boolean }) {
  const app = await open("./fixtures/fab-app.tsx", { width: options.width, height: 640, platform: options.platform, locale: "en-US", reducedMotion: options.reducedMotion });
  await app.waitFor("id:parts");
  await app.waitUntil(() => FABS.every((name) => ["fab", "fab-mark-start", "fab-mark-end"].every((part) => !!partsOf(app)[`${name}/${part}`])));
  // The entry motion moves the whole Fab, marks with it: wait for it to rest.
  await app.wait(600);
  return app;
}

for (const [platform, width, reducedMotion] of [
  ["linux", 1100, false],
  ["android", 390, false],
  ["linux", 1100, true],
] as const) {
  test(`the marks keep an even 4pt gap round the top left and the bottom right of the 52pt circle (${platform}, ${width}pt${reducedMotion ? ", reduced motion" : ""})`, async () => {
    const app = await openFabs({ platform, width, reducedMotion });
    await app.waitUntil(() => {
      const p = partsOf(app);
      return FABS.every((name) => p[`${name}/fab-mark-start`][1] === p[`${name}/fab`][1] - FAB_MARK.gap);
    });
    const p = partsOf(app);
    for (const name of FABS) {
      const [x, y, w, h] = p[`${name}/fab`];
      expect([w, h]).toEqual([52, 52]);
      const centre = { x: x + w / 2, y: y + h / 2 };
      for (const corner of CORNERS) {
        const [left, top, width, height] = p[`${name}/fab-mark-${corner}`];
        expect([width, height]).toEqual([FAB_MARK_SIZE, FAB_MARK_SIZE]);
        for (const point of samples(corner)) {
          const dx = left + point.x - centre.x;
          const dy = top + point.y - centre.y;
          // From the circle's edge to the stroke's inner edge, the same all along the mark.
          expect(close(Math.hypot(dx, dy) - w / 2 - FAB_MARK.stroke / 2, 4)).toBe(true);
          // The whole mark on its own side: up and to the left, or down and to the right.
          expect(corner === "start" ? dx < 0 && dy < 0 : dx > 0 && dy > 0).toBe(true);
        }
      }
    }
    // The decorations add no names or texts: one label per button, as before.
    expect(app.count("label:Add")).toBe(1);
    expect(app.count("label:Add disabled")).toBe(1);
    expect(app.count("label:New note")).toBe(1);
  });
}

test("the button still presses, names itself, and stays shut while disabled", async () => {
  const app = await openFabs({ platform: "linux", width: 1100 });
  expect(app.shows("label:Add")).toBe(true);
  expect(app.shows("label:New note")).toBe(true);
  expect(app.enabled("label:Add disabled")).toBe(false);
  await app.press("label:Add");
  await app.waitFor("text:presses=1");
  expect(app.enabled("label:Add")).toBe(true);
  await app.press("label:New note");
  expect(app.texts()).toContain("presses=1");
});
