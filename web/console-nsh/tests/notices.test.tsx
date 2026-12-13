// How the floating notices come and go (NoticeHost in components/ui.tsx): each fades in, and stays
// drawn until it has faded out again. The fixture notes when the stack's height changes, on the app's
// clock; the fade itself cannot be read headless. What a notice looks like is in
// tests/ui-components.test.tsx.
import { expect, open, test } from "nsh/test";
import { MOTION_NORMAL } from "../components/motion/tokens";

const LINE = 38;
const GAP = 8;
const heightOf = (lines: number) => lines * LINE + (lines - 1) * GAP;

async function run(what: "stack" | "page-error", reducedMotion = false) {
  const app = await open("./fixtures/notices-app.tsx", { width: 1000, height: 600, locale: "en-US", clock: {}, reducedMotion });
  await app.press(`id:${what}`);
  await app.clock!.runFor(1500);
  const log = JSON.parse(app.texts().find((text) => text.startsWith("["))!) as { at: number; height: number }[];
  return { app, log, heights: log.map(({ height }) => height) };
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
