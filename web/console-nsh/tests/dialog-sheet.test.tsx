// Dialogs on phones (components/ui.tsx DialogLayer, under Modal, MessageDialog and SettingDialog):
// the floating paper of More and the agent switcher (design/mobile-popups.md, lib/mobilePopup.ts).
// It keeps a small gap from the window's sides and from the bottom, above the room the system
// takes there (the navigation bar, gesture handle or home indicator; the keyboard instead while it
// is up), which the layer takes once: the paper is no taller for it. Exactly two footer actions
// share the row's width while other counts, and every desktop dialog, keep their own; the paper
// slides up from below the window's bottom edge and back down out there, its contents mounted until it is
// out, and lands at once with reduced motion. Frames and motion come from
// tests/fixtures/dialog-sheet-app.tsx; the other popups are in tests/mobile-popup.test.tsx.
import type { Platform, SafeArea } from "nsh/test";
import { expect, open, test } from "nsh/test";
import { mobilePopupEntrance } from "../lib/mobilePopup";

type Frame = { y: number; h: number; w: number };
type Sample = { t: number; y: number; s: number; o: number; alive: boolean };

const HEIGHT = 844;
/** A phone with gesture navigation: a 16pt gesture handle. */
const GESTURE = { top: 24, right: 0, bottom: 16, left: 0 };

async function openFixture(options: { platform?: Platform; width?: number; safeArea?: SafeArea | null; reducedMotion?: boolean } = {}) {
  const app = await open("./fixtures/dialog-sheet-app.tsx", {
    width: options.width ?? 390,
    height: HEIGHT,
    locale: "en-US",
    platform: options.platform ?? "android",
    safeArea: options.safeArea ?? null,
    reducedMotion: options.reducedMotion ?? false,
  });
  const report = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, unknown>;
  const frame = (key: string) => report()[key] as Frame;
  const samples = (key: string) => report()[key] as Sample[];
  await app.waitFor("id:open-two");
  /** Opens a dialog and waits until its entrance has been sampled. */
  const show = async (kind: string, opening = 1) => {
    await app.press(`id:open-${kind}`);
    await app.waitUntil(() => report()[`${kind}.in${opening}`] !== undefined);
    return samples(`${kind}.in${opening}`);
  };
  /** Waits until the closing of a dialog has been sampled. */
  const closed = async (kind: string, opening = 1) => {
    await app.waitUntil(() => report()[`${kind}.out${opening}`] !== undefined);
    return samples(`${kind}.out${opening}`);
  };
  /** Closes the open dialog: Back on Android (the system's dismissal), its owner elsewhere. */
  const dismiss = async () => {
    if ((options.platform ?? "android") === "android") await app.back();
    else await app.press("id:close-all");
  };
  return { app, report, frame, samples, show, closed, dismiss };
}

/** How far down a paper is out of sight (lib/mobilePopup.ts): what it slides by, a positive translation. */
const away = (panel: Frame) => mobilePopupEntrance(panel.y, panel.h, HEIGHT);

/** The samples from the first one in which the panel can be seen. */
const drawn = (samples: Sample[]) => samples.slice(Math.max(0, samples.findIndex((s) => s.o > 0)));

function expectSlideIn(samples: Sample[], panel: Frame) {
  const shown = drawn(samples);
  const out = away(panel);
  // Its top at the window's bottom edge is out of sight: a positive translation, never above its place.
  expect(out).toBeGreaterThan(0);
  expect(panel.y + out).toBeGreaterThanOrEqual(HEIGHT);
  // Until its first layout it waits further down, out of sight; then it starts just out of sight
  // below the window's bottom edge: the frame before the first in sight is still out there, and
  // the first in sight is near it, not part way up. Samples come every 16ms or so, about 4% of the
  // way; a busy machine skips a frame now and then (some 23% in two), so near is the lower half.
  // From there it only rises, and it is never above its place.
  // The sampler reads the motion's values a frame at a time, each read answered later: beside
  // other test files on a busy machine its first answer can come after the slide has begun, so the
  // frame out of sight was never read. Then the first read is that near one.
  const first = shown.findIndex((s) => s.y < out);
  expect(first).toBeGreaterThanOrEqual(0);
  if (first > 0) expect(shown[first - 1].y).toBeGreaterThanOrEqual(out);
  expect(shown[first].y).toBeGreaterThan(out * 0.5);
  expect(shown.some((s) => s.y > 0 && s.y < out)).toBe(true);
  for (let i = 1; i < shown.length; i++) expect(shown[i].y).toBeLessThanOrEqual(shown[i - 1].y);
  for (const s of shown) expect(s.y).toBeGreaterThanOrEqual(0);
  expect(shown[shown.length - 1].y).toBe(0);
  // Sliding, not fading or growing.
  for (const s of shown) {
    expect(s.o).toBe(1);
    expect(s.s).toBe(1);
  }
}

function expectSlideOut(samples: Sample[], panel: Frame, body = true) {
  const out = away(panel);
  // It only sinks, never rising above its place.
  for (const s of samples) expect(s.y).toBeGreaterThanOrEqual(0);
  for (let i = 1; i < samples.length; i++) expect(samples[i].y).toBeGreaterThanOrEqual(samples[i - 1].y);
  // On the way down its contents stay mounted, and they go once it is out of sight, below the
  // window's bottom edge.
  expect(panel.y + out).toBeGreaterThanOrEqual(HEIGHT);
  const moving = samples.filter((s) => s.y > 0 && s.y < out);
  expect(moving.length).toBeGreaterThan(2);
  for (const s of moving) {
    if (body) expect(s.alive).toBe(true);
    expect(s.o).toBe(1);
  }
  expect(samples[samples.length - 1].y).toBe(out);
  expect(samples[samples.length - 1].alive).toBe(false);
}

test("a dialog that lost its body and footer still opens, slides and closes (close button and back)", async () => {
  const { app, frame, show, closed } = await openFixture({ safeArea: GESTURE });
  expectSlideIn(await show("bare"), frame("bare.panel"));
  await app.press("id:dialog-bare-close");
  expectSlideOut(await closed("bare"), frame("bare.panel"), false);
  await show("bare", 2);
  await app.back();
  await closed("bare", 2);
  expect(app.count("id:dialog-bare-close")).toBe(0);
  app.dispose();
});
