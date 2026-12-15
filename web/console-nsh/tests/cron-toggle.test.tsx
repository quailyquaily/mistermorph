// The topic head's Job runs toggle while Job runs are running (pages/chat/TopicSidebar.tsx): the
// hands of its alarm clock turn (components/motion/AdjustingClock.tsx) in place of a button's
// loading look, in all four running and selected states; the toggle stays a working toggle (one
// press, one switch) while it runs, and an unmounted clock leaves nothing running.
import { expect, open, test } from "nsh/test";

async function openToggle(options: { clock?: boolean } = {}) {
  return open("./fixtures/cron-toggle-app.tsx", {
    width: 390,
    height: 500,
    platform: "linux",
    locale: "en-US",
    clock: options.clock ? {} : undefined,
  });
}

const read = (app: { texts(): string[] }, name: string) => app.texts().find((text) => text.startsWith(`${name}=`));

type Hands = { minute: number; hour: number; phase: string };

async function hands(app: Awaited<ReturnType<typeof openToggle>>): Promise<Hands> {
  await app.press("id:read-hands");
  const [minute, hour, phase] = (read(app, "hands") ?? "").replace(/^hands=/, "").split(",");
  return { minute: Number(minute), hour: Number(hour), phase };
}

const TAU = Math.PI * 2;
/** How far a hand went clockwise from `from` to `to` (within one lap). */
const turned = (from: number, to: number) => (((to - from) % TAU) + TAU) % TAU;
const near = (value: number, target: number, within = 0.01) => Math.abs(value - target) <= within;
/** Three o'clock (the icon's own hands). */
const REST = { minute: 0, hour: TAU / 4 };

function expectAt(at: Hands, pose: { minute: number; hour: number }, phase: string) {
  expect(at.phase).toBe(phase);
  expect(near(turned(pose.minute, at.minute), 0) || near(turned(pose.minute, at.minute), TAU)).toBe(true);
  expect(near(at.hour, pose.hour)).toBe(true);
}

test("each running and selected combination: the turning follows running alone", async () => {
  const app = await openToggle();
  // idle, unselected
  expect(app.count("id:chat-cron-running")).toBe(0);
  // running, unselected
  await app.press("id:flip-running");
  expect(app.shows("id:chat-cron-running")).toBe(true);
  expect(app.shows("label:Job runs — 2 running")).toBe(true);
  // running, selected
  await app.press("id:flip-active");
  expect(app.shows("id:chat-cron-running")).toBe(true);
  // idle, selected
  await app.press("id:flip-running");
  expect(app.count("id:chat-cron-running")).toBe(0);
  expect(app.shows("label:Job runs")).toBe(true);
});

test("while running, the toggle is not busy: every press switches once and none is blocked", async () => {
  const app = await openToggle();
  await app.press("id:flip-running");
  expect(app.enabled("id:toggle")).toBe(true);
  await app.press("id:toggle");
  expect(read(app, "presses")).toBe("presses=1");
  await app.press("id:toggle");
  expect(read(app, "presses")).toBe("presses=2");
  expect(app.shows("id:chat-cron-running")).toBe(true);
  // The runs end: the hands stop and the toggle is as it was.
  await app.press("id:flip-running");
  expect(app.count("id:chat-cron-running")).toBe(0);
  await app.press("id:toggle");
  expect(read(app, "presses")).toBe("presses=3");
});

test("unmounted while turning, the clock leaves nothing running, and comes back at rest", async () => {
  const app = await openToggle({ clock: true });
  await app.press("id:flip-running");
  await app.clock!.runFor(500);
  await app.press("id:flip-mounted");
  expect(app.count("id:chat-cron-clock")).toBe(0);
  await app.clock!.runFor(2000);
  await app.press("id:flip-running");
  await app.press("id:flip-mounted");
  expect(app.count("id:chat-cron-clock")).toBe(1);
  expectAt(await hands(app), REST, "rest");
  // Mounted while running: it turns from the first frame.
  await app.press("id:flip-mounted");
  await app.press("id:flip-running");
  await app.press("id:flip-mounted");
  expect((await hands(app)).phase).toBe("turning");
  expect(app.shows("id:chat-cron-running")).toBe(true);
});
