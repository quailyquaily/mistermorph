// How the floating notices come and go (NoticeHost in components/ui.tsx): each fades in, and stays
// drawn until it has faded out again; the others glide to their new places. The fixture notes when
// the stack's height changes, on the app's clock, and how far a line is from its place at every frame
// it glides; the fade itself cannot be read headless. What a notice looks like is in
// tests/ui-components.test.tsx.
import { expect, open, test } from "nsh/test";
import { stackShifts } from "../components/motion/stackGlide";
import { MOTION_NORMAL } from "../components/motion/tokens";

const LINE = 38;
const GAP = 8;
const heightOf = (lines: number) => lines * LINE + (lines - 1) * GAP;

type Scene = "stack" | "page-error" | "between" | "joins" | "twice" | "closed";
type Glide = { at: number; text: string; shift: number }[];
/** A window the stack is at the bottom of. */
const WIDE = 1000;

async function run(what: Scene, reducedMotion = false, width = WIDE) {
  const app = await open("./fixtures/notices-app.tsx", { width, height: 600, locale: "en-US", clock: {}, reducedMotion });
  await app.press(`id:${what}`);
  await app.clock!.runFor(1500);
  const log = JSON.parse(app.texts().find((text) => text.startsWith("["))!) as { at: number; height: number }[];
  const glides = JSON.parse(app.texts().find((text) => text.startsWith("glides "))!.slice(7)) as Glide;
  const places = JSON.parse(app.texts().find((text) => text.startsWith("places "))!.slice(7)) as { at: number; up: number }[];
  return { app, log, heights: log.map(({ height }) => height), glides, places };
}

/** Within three display frames: a timer, the start of an animation and its end each wait for the next. */
function expectAt(at: number, time: number) {
  expect(at).toBeGreaterThanOrEqual(time);
  expect(at).toBeLessThan(time + 51);
}

test("a notice whose time is up goes once it has faded out, and those that leave together each on their own time", async () => {
  const { app, log, heights } = await run("stack");
  // One leaves at 1000 ms, two at 1100 ms: before the first is out of sight, and not putting it off.
  expect(heights).toEqual([heightOf(4), heightOf(3), heightOf(1)]);
  expectAt(log[1].at, 1000 + MOTION_NORMAL);
  expectAt(log[2].at, 1100 + MOTION_NORMAL);
  expect(app.count("role:alert")).toBe(1);
  expect(app.shows("id:notice-success >> text:Stays")).toBe(true);
});

test("a page's error that is back before it has faded out turns back in its place", async () => {
  const { app, heights } = await run("page-error");
  expect(heights).toEqual([LINE]);
  expect(app.count("id:notice-error")).toBe(1);
  expect(app.shows("id:notice-error >> text:The second failure")).toBe(true);
});

test("a line's way is worked out from the heights of the lines between it and the stack's anchor", () => {
  const line = (id: string, height: number) => ({ id, height });
  const [a, b, c, d] = [line("a", 38), line("b", 58), line("c", 38), line("d", 78)];
  const shifts = (before: typeof a[], after: typeof a[], atEnd: boolean) => Object.fromEntries(stackShifts(before, after, 8, atEnd));
  // A two-line notice gone: its own height and one gap.
  expect(shifts([a, b, c], [a, c], true)).toEqual({ a: -66 });
  expect(shifts([a, b, c], [a, c], false)).toEqual({ c: 66 });
  // One comes in as another goes.
  expect(shifts([a, b, c], [a, c, d], true)).toEqual({ a: 20, c: 86 });
  expect(shifts([a, b, c], [a, c, d], false)).toEqual({ c: 66 });
  // The first and the last of a stack, at its anchor and away from it.
  expect(shifts([a, b], [b], true)).toEqual({});
  expect(shifts([a, b], [a], true)).toEqual({ a: -66 });
  expect(shifts([], [a, b], true)).toEqual({});
});
