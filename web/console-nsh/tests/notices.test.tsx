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
/** A window the stack is at the bottom of, and a phone's, where it hangs under the top bar. */
const WIDE = 1000;
const PHONE = 390;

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

test("with reduced motion a notice goes at once", async () => {
  const { log, heights } = await run("stack", true);
  expect(heights).toEqual([heightOf(4), heightOf(3), heightOf(1)]);
  expectAt(log[1].at, 1000);
  expectAt(log[2].at, 1100);
});

/** One glide to 0 from `from`: on its way at every frame, never back, and there in MOTION_NORMAL. */
function expectGlide(glide: Glide, from: number, start: number) {
  const distance = glide.map(({ shift }) => shift / from);
  expect(distance.length).toBeGreaterThanOrEqual(8);
  expect(distance[0]).toBeLessThanOrEqual(1);
  // It is seen setting out, not only arriving.
  expect(distance[0]).toBeGreaterThan(0.5);
  for (let i = 1; i < distance.length; i++) expect(distance[i]).toBeLessThanOrEqual(distance[i - 1]);
  expect(glide.at(-1)!.shift).toBe(0);
  expectAt(glide.at(-1)!.at, start + MOTION_NORMAL);
}

test("when a notice is gone, those on the far side of it glide into its room, and the others stay", async () => {
  // At the bottom of the window the one above comes down; under a phone's bar the one below goes up.
  for (const [width, text, from] of [[WIDE, "Above", -(LINE + GAP)], [PHONE, "Below", LINE + GAP]] as const) {
    const { log, heights, glides } = await run("between", false, width);
    expect(heights).toEqual([heightOf(3), heightOf(2)]);
    expect([...new Set(glides.map((line) => line.text))]).toEqual([text]);
    expectGlide(glides, from, log[1].at);
  }
});

test("a notice that comes in pushes the others up smoothly at the bottom of the window, and none on a phone", async () => {
  const { heights, glides } = await run("joins");
  expect(heights).toEqual([heightOf(1), heightOf(2)]);
  // The new one is in its place from the start: only its own fade and travel move it.
  expect([...new Set(glides.map((line) => line.text))]).toEqual(["First"]);
  // In the frame it comes in, the other is still drawn where it was.
  expect(glides[0].shift).toBe(LINE + GAP);
  expectGlide(glides, LINE + GAP, 1000);
  expect((await run("joins", false, PHONE)).glides).toEqual([]);
});

test("a glide that is overtaken by another goes on from where the line is drawn", async () => {
  const { log, heights, glides } = await run("twice");
  expect(heights).toEqual([heightOf(3), heightOf(2), heightOf(1)]);
  const stays = glides.filter((line) => line.text === "Stays");
  const second = stays.findIndex((line) => line.at >= log[2].at);
  expect(second).toBeGreaterThan(1);
  // What was left of the first one's way, and the second one's on top of it.
  const left = stays[second - 1].shift;
  expect(Math.abs(left)).toBeGreaterThan(1);
  const turned = stays[second].shift;
  expect(turned).toBeLessThan(-(LINE + GAP));
  expect(turned).toBeGreaterThanOrEqual(left - (LINE + GAP));
  expectGlide(stays.slice(second), left - (LINE + GAP), log[2].at);
});

test("with reduced motion the others are in their new places at once", async () => {
  for (const width of [WIDE, PHONE]) {
    for (const what of ["between", "joins", "twice"] as const) {
      const { log, heights, glides } = await run(what, true, width);
      expect(glides).toEqual([]);
      expect(heights).toEqual({ between: [heightOf(3), heightOf(2)], joins: [heightOf(1), heightOf(2)], twice: [heightOf(3), heightOf(2), heightOf(1)] }[what]);
      expectAt(log[1].at, 1000);
    }
  }
});

test("the stack stands on the composer, and comes down only once a notice that leaves with it has faded out", async () => {
  // At 1000 ms the composer, 120pt tall, goes and the error with it: the error fades where it was.
  const { heights, places } = await run("closed");
  expect(heights).toEqual([LINE, 0]);
  expect(places.map(({ up }) => up)).toEqual([120 + 16, 16]);
  expectAt(places[1].at, 1000 + MOTION_NORMAL);
  // On a phone it hangs under the top bar, whatever the composer does.
  expect((await run("closed", false, PHONE)).places).toHaveLength(1);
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
