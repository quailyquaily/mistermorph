// A TODO topic's toolbar as drawn (components/chat/TodoJobBar.tsx): two icon buttons in the bottom
// navigation's slots, no text on them, each named (accessible name and tooltip) for what it does.
// Start is the primary button (a white Play on the solid primary fill); Stop is as solid, but red: a
// red Stop square on an opaque pale-red fill, legible in either theme (red on the primary blue would
// not be); View Job is the navigation's quiet glyph. The capsule's padding is the same above, below,
// beside and between the buttons. Headless nsh has no image or style query, so each glyph's test id
// names what it draws: `<button>-icon.<glyph>.<look>.<tint token>`. The fixture
// (tests/fixtures/todo-job-bar-app.tsx) mounts the real bar in each of the chat's states;
// tests/chat-todo-job.test.tsx drives the same bar through the real page and the runtime's answers.
import { expect, open, test } from "nsh/test";
import {
  TODO_JOB_BUTTON_GAP,
  TODO_JOB_BUTTON_HEIGHT,
  TODO_JOB_BUTTON_WIDTH,
  TODO_JOB_FOCUS_RING,
  TODO_JOB_ICON_SIZE,
  TODO_JOB_STOP_TINT,
  todoJobButtonLook,
} from "../components/chat/TodoJobBar";
import { BAR_INSET, MOBILE_NAV_HEIGHT, mobileNavSlots, NAV_SLOT_MAX } from "../components/frame/mobileBar";
import { DISABLED_OPACITY } from "../components/ui";

type Frame = { x: number; y: number; w: number; h: number };
type Report = {
  state: string;
  presses: { start: number; stop: number; view: number };
  frames: Record<string, Frame>;
};

const TOGGLE = "chat-todo-job-toggle-icon";
const VIEW = "chat-todo-job-view-icon";
const GLYPHS = {
  start: `id:${TOGGLE}.PhPlay.primary.primary-foreground`,
  starting: `id:${TOGGLE}.PhPlay.busy.ink`,
  startOff: `id:${TOGGLE}.PhPlay.disabled.primary-foreground`,
  stop: `id:${TOGGLE}.PhStop.stop.danger`,
  stopping: `id:${TOGGLE}.PhStop.busy.danger`,
  view: `id:${VIEW}.PhListChecks.quiet.muted-foreground`,
  viewOff: `id:${VIEW}.PhListChecks.disabled.muted-foreground`,
};
const TOGGLE_GLYPHS = [GLYPHS.start, GLYPHS.starting, GLYPHS.startOff, GLYPHS.stop, GLYPHS.stopping];

const classes = (value: string | undefined) => (value ?? "").split(/\s+/).filter(Boolean);

test("Start is the primary button, Stop a solid red one, View Job the navigation's quiet glyph", () => {
  const start = todoJobButtonLook("start");
  expect(start).toMatchObject({ look: "primary", glyph: "PhPlay", filled: true, icon: "primary-foreground" });
  for (const c of ["bg-primary", "border-[0.5px]", "border-primary-line"]) expect(classes(start.box)).toContain(c);
  for (const c of classes(start.box)) expect(/danger|destructive|transparent/.test(c)).toBe(false);

  const stop = todoJobButtonLook("stop");
  expect(stop).toMatchObject({ look: "stop", glyph: "PhStop", filled: true, icon: "danger" });
  // Opaque: the card under a red tint, with a red hairline; never the primary blue.
  expect(classes(stop.box)).toContain("bg-card");
  expect(classes(stop.box)).toContain("border-danger/35");
  expect(classes(stop.tint)).toContain(`bg-danger/${Math.round(TODO_JOB_STOP_TINT * 100)}`);
  for (const c of [...classes(stop.box), ...classes(stop.tint)]) expect(/primary|ink|transparent/.test(c)).toBe(false);

  const view = todoJobButtonLook("view");
  expect(view).toMatchObject({ look: "quiet", glyph: "PhListChecks", filled: false, icon: "muted-foreground" });
  expect(view.tint).toBeUndefined();
  for (const c of classes(view.box)) expect(/^bg-(?!transparent)/.test(c)).toBe(false);
  // Three colours apart.
  expect(new Set([start.icon, stop.icon, view.icon]).size).toBe(3);
  // A keyboard focus shows on each: a ring inside the pill (seen in Chrome on Tab), and a fill.
  expect(TODO_JOB_FOCUS_RING).toMatch(/^group-focus-visible:border-/);
  expect(classes(start.box)).toContain("focus:bg-primary-hover");
  expect(classes(stop.tint)).toContain("group-focus:bg-danger/18");
  expect(classes(view.box)).toContain("focus:bg-hover");
});

test("busy and disabled looks: the beam's soft fill while starting, Stop kept red while stopping, faded when they cannot act", () => {
  expect(todoJobButtonLook("start", { busy: true })).toMatchObject({ look: "busy", glyph: "PhPlay", icon: "ink", beam: "primary" });
  expect(todoJobButtonLook("start", { disabled: true })).toMatchObject({ look: "disabled", icon: "primary-foreground" });
  expect(classes(todoJobButtonLook("start", { disabled: true }).box)).toContain("bg-primary");
  expect(classes(todoJobButtonLook("start", { disabled: true }).box)).toContain(DISABLED_OPACITY);
  // Busy wins over disabled (a run on its way is disabled too).
  expect(todoJobButtonLook("start", { busy: true, disabled: true }).look).toBe("busy");
  const stopping = todoJobButtonLook("stop", { busy: true, disabled: true });
  expect(stopping).toMatchObject({ look: "busy", glyph: "PhStop", icon: "danger", beam: "danger" });
  expect(classes(stopping.box)).toContain("bg-card");
  expect(classes(stopping.tint)).toContain("bg-danger/12");
  // No hover or focus deepening while it cannot act.
  expect(classes(stopping.tint).some((c) => c.includes(":"))).toBe(false);
  expect(todoJobButtonLook("stop", { disabled: true })).toMatchObject({ look: "disabled", icon: "danger" });
  expect(classes(todoJobButtonLook("stop", { disabled: true }).box)).toContain(DISABLED_OPACITY);
  expect(classes(todoJobButtonLook("stop", { busy: true, disabled: true }).box)).not.toContain(DISABLED_OPACITY);
  expect(todoJobButtonLook("view", { disabled: true })).toMatchObject({ look: "disabled", icon: "muted-foreground" });
  expect(classes(todoJobButtonLook("view", { disabled: true }).box)).toContain(DISABLED_OPACITY);
});

test("the buttons are the navigation's slots: as tall and wide, with its 24pt glyphs", () => {
  expect(TODO_JOB_BUTTON_HEIGHT).toBe(MOBILE_NAV_HEIGHT - BAR_INSET * 2);
  expect(TODO_JOB_BUTTON_WIDTH).toBe(NAV_SLOT_MAX);
  // The navigation's slot on a phone has the same width (five slots on a 390pt phone).
  expect(mobileNavSlots(390, 5).slot).toBe(TODO_JOB_BUTTON_WIDTH);
  expect(TODO_JOB_ICON_SIZE).toBe(24);
  expect(TODO_JOB_BUTTON_GAP).toBe(BAR_INSET);
});

async function openBar(options: { width: number; platform?: "linux" | "android" }) {
  const app = await open("./fixtures/todo-job-bar-app.tsx", { height: 600, locale: "en-US", ...options });
  const report = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Report;
  await app.waitUntil(() => ["capsule", "row", "toggle", "view", "toggle-icon", "view-icon"].every((name) => report().frames?.[name]));
  return { app, report };
}

/** The one glyph the toggle draws now, and no other. */
function expectToggle(app: { count(selector: string): number }, glyph: string) {
  for (const other of TOGGLE_GLYPHS) expect(app.count(other)).toBe(other === glyph ? 1 : 0);
}

/** No text on the bar's buttons: their names are read out and shown on hover only. */
function expectNoLabels(app: { count(selector: string): number }) {
  expect(app.count("id:chat-todo-job-bar >> text:/Start|Stop|View Job/")).toBe(0);
}

test("idle, running, starting, stopping, loading, failed and gone: the right glyph, name, busy beam and press", async () => {
  const { app, report } = await openBar({ width: 390, platform: "android" });
  const bar = "id:chat-todo-job-bar";
  // Idle: Start acts once per press; View Job opens the item.
  expect(app.count(`${bar} >> role:button`)).toBe(2);
  expect(app.count("label:Start")).toBe(1);
  expect(app.count("label:View Job")).toBe(1);
  expect(app.enabled("id:chat-todo-job-toggle")).toBe(true);
  expect(app.count("id:chat-todo-job-toggle-loading")).toBe(0);
  expect(app.count("id:chat-todo-job-toggle-focus-ring")).toBe(1);
  expect(app.count("id:chat-todo-job-view-focus-ring")).toBe(1);
  await app.press("id:chat-todo-job-toggle");
  await app.press("id:chat-todo-job-view");
  expect(report().presses).toEqual({ start: 1, stop: 0, view: 1 });

  // Running: Stop, red, and it stops (not Start).
  await app.press("id:set-running");
  expectToggle(app, GLYPHS.stop);
  expect(app.count("label:Stop")).toBe(1);
  expect(app.count("label:Start")).toBe(0);
  await app.press("id:chat-todo-job-toggle");
  expect(report().presses).toEqual({ start: 1, stop: 1, view: 1 });

  // Starting: the busy primary button, the beam running, no press taken.
  await app.press("id:set-starting");
  expectToggle(app, GLYPHS.starting);
  expect(app.count("label:Start")).toBe(1);
  expect(app.enabled("id:chat-todo-job-toggle")).toBe(false);
  expect(app.count("id:chat-todo-job-toggle-loading")).toBe(1);
  expect(app.enabled("id:chat-todo-job-view")).toBe(true);

  // Stopping: still Stop and still red, busy, no press taken.
  await app.press("id:set-stopping");
  expectToggle(app, GLYPHS.stopping);
  expect(app.count("label:Stop")).toBe(1);
  expect(app.enabled("id:chat-todo-job-toggle")).toBe(false);
  expect(app.count("id:chat-todo-job-toggle-loading")).toBe(1);

  // Loading the item: Start shown, disabled, no beam.
  await app.press("id:set-loading");
  expectToggle(app, GLYPHS.startOff);
  expect(app.enabled("id:chat-todo-job-toggle")).toBe(false);
  expect(app.count("id:chat-todo-job-toggle-loading")).toBe(0);
  expect(app.count(GLYPHS.view)).toBe(1);

  // Failed: said above the capsule, never in it; Start disabled, the item's page still open.
  await app.press("id:set-failed");
  await app.waitFor("id:chat-todo-job-error");
  expect(app.count(`${bar} >> text:/Could not load/`)).toBe(0);
  expectToggle(app, GLYPHS.startOff);
  expect(app.enabled("id:chat-todo-job-view")).toBe(true);

  // Gone: both buttons stay, disabled, pale.
  await app.press("id:set-gone");
  await app.waitFor("id:chat-todo-job-note");
  expectToggle(app, GLYPHS.startOff);
  expect(app.count(GLYPHS.viewOff)).toBe(1);
  expect(app.enabled("id:chat-todo-job-toggle")).toBe(false);
  expect(app.enabled("id:chat-todo-job-view")).toBe(false);
  expect(app.count(`${bar} >> role:button`)).toBe(2);
  expectNoLabels(app);
  // None of the disabled or busy states took a press.
  expect(report().presses).toEqual({ start: 1, stop: 1, view: 1 });
});

test("each button's name shows as its tooltip under the pointer", async () => {
  const { app } = await openBar({ width: 1400, platform: "linux" });
  expect(app.texts().includes("Start")).toBe(false);
  await app.hover("id:chat-todo-job-toggle");
  await app.waitUntil(() => app.texts().includes("Start"));
  await app.hover("id:chat-todo-job-view");
  await app.waitUntil(() => app.texts().includes("View Job"));
  await app.press("id:set-running");
  await app.hover("id:chat-todo-job-toggle");
  await app.waitUntil(() => app.texts().includes("Stop"));
});
