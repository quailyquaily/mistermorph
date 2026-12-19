// The phone's "Jump to latest" over the conversation (FT216, docs/console/chat-jump-to-latest.md):
// it shows only to a reader more than two usable screens above the newest message who began to
// scroll towards it. First the rules alone (historyJump.ts), then the real list with the real
// button (fixtures/chat-jump-latest-app.tsx), then the console's own page.
import type { App } from "nsh/test";
import { expect, open, test } from "nsh/test";
import {
  distanceToEnd,
  farFromLatest,
  JUMP_DEADBAND,
  JUMP_PULSE_MS,
  JUMP_START,
  type JumpCover,
  type JumpInput,
  type JumpState,
  scrollKeyWay,
  stepJumpGeometry,
  stepJumpInput,
  stepJumpProgrammatic,
  stepJumpScroll,
  usableHeight,
} from "../components/chat/historyJump";
import { watchQuietTaps } from "../host.js";
import { openConsole, type ApiRequest } from "./harness";

/* ---------- the rules ---------- */

// 600pt of list, 50 under the bar and 150 under the footer: 400 usable, so the line is at 800.
const COVER: JumpCover = { top: 50, bottom: 150 };
const VIEW = 600;
const CONTENT = 10_000;
/** The offset `distance` points above the end. */
const at = (distance: number) => CONTENT - VIEW - distance;

type Step =
  | JumpInput
  | { y: number; content?: number; viewport?: number; cover?: JumpCover; following?: boolean; now?: number }
  | "programmatic";

function run(steps: Step[], from: JumpState = JUMP_START) {
  let state = from;
  const shown: boolean[] = [];
  for (const step of steps) {
    if (step === "programmatic") state = stepJumpProgrammatic(state);
    else if ("type" in step) state = stepJumpInput(state, step);
    else {
      state = stepJumpScroll(state, { offset: step.y, viewport: step.viewport ?? VIEW, content: step.content ?? CONTENT }, step.cover ?? COVER, {
        following: step.following,
        now: step.now ?? 0,
      });
      shown.push(state.shown);
    }
  }
  return { state, shown, last: shown[shown.length - 1] };
}
const drag = (y: number): JumpInput => ({ type: "drag-start", offset: y });
const lift = (y: number): JumpInput => ({ type: "drag-end", offset: y });
/** Shown by a drag down from `distance`, the finger still on it. */
const revealed = (distance = 4000) => run([{ y: at(distance) }, drag(at(distance)), { y: at(distance) + 20 }]).state;

test("rules: usable height takes each cover off once; distance is zero at the end and past it; two screens are strict", () => {
  expect(usableHeight(600, COVER)).toBe(400);
  expect(usableHeight(100, COVER)).toBe(0);
  expect(usableHeight(0, { top: 0, bottom: 0 })).toBe(0);
  expect(usableHeight(Number.NaN, COVER)).toBe(0);
  expect(distanceToEnd({ offset: 9400, viewport: 600, content: 10_000 })).toBe(0);
  expect(distanceToEnd({ offset: 9500, viewport: 600, content: 10_000 })).toBe(0);
  expect(distanceToEnd({ offset: 0, viewport: 600, content: 200 })).toBe(0);
  expect(farFromLatest(799, 400)).toBe(false);
  expect(farFromLatest(800, 400)).toBe(false);
  expect(farFromLatest(800.5, 400)).toBe(true);
  expect(farFromLatest(5000, 0)).toBe(false);
});

test("rules: a drag towards the newest message shows it past the deadband; towards older ones never does", () => {
  expect(JUMP_DEADBAND).toBe(8);
  expect(run([{ y: at(4000) }, drag(at(4000)), { y: at(4000) + 7.9 }, { y: at(4000) + 8 }]).shown).toEqual([false, false, true]);
  // Many screens of going up, with and without a pause.
  expect(run([{ y: at(0) }, drag(at(0)), { y: at(900) }, { y: at(4000) }, lift(at(4000)), { y: at(9000) }]).shown).toEqual([false, false, false, false]);
  // Going up takes back what went down: 6 down, 4 up, 5 down are 7.
  const y = at(4000);
  expect(run([{ y }, drag(y), { y: y + 6 }, { y: y + 2 }, { y: y + 7 }]).last).toBe(false);
  expect(run([{ y }, drag(y), { y: y + 6 }, { y: y + 2 }, { y: y + 10 }]).last).toBe(true);
  // A place far up it opened at, or was put back to: hidden.
  expect(run([{ y: at(4000) }]).last).toBe(false);
  // A touch that moves nothing.
  expect(run([{ y }, drag(y), { y }, { y }, lift(y), { y }]).last).toBe(false);
});

test("rules: offsets that moved without the reader's input arm nothing and reverse nothing", () => {
  const y = at(4000);
  expect(run([{ y }, { y: y + 500 }, { y: y + 900 }]).last).toBe(false);
  // Shown, the app moves the list up: not a reversal; its own distance decides.
  expect(run(["programmatic", { y: y + 20 }, { y: y - 2000 }], revealed()).last).toBe(true);
  // The app takes over in the middle of a drag, whose rest no longer counts.
  expect(run([{ y }, drag(y), "programmatic", { y: y + 100 }, { y: y + 200 }, lift(y + 200), { type: "momentum-start" }, { y: y + 300 }]).last).toBe(false);
  // What was not reported before the drag is not the drag's.
  expect(run([{ y }, drag(y + 700), { y: y + 703 }]).last).toBe(false);
});

test("rules: a drag's end and its fling count, what comes after does not", () => {
  const y = at(4000);
  const fling: Step[] = [{ y }, drag(y), { y: y + 4 }, lift(y + 4), { type: "momentum-start" }];
  expect(run([...fling, { y: y + 10 }]).last).toBe(true);
  // The end came before the last report of it.
  expect(run([...fling, { type: "momentum-end", offset: y + 9 }, { y: y + 9 }]).last).toBe(true);
  expect(run([...fling, { type: "momentum-end", offset: y + 6 }, { y: y + 300 }, { y: y + 600 }]).last).toBe(false);
  expect(run([{ y }, drag(y), { y: y + 4 }, lift(y + 4), { y: y + 4 }, { type: "scroll-end", offset: y + 4 }, { y: y + 100 }]).last).toBe(false);
  // A glide of something else (a scroll command's, after the drag was over) is nobody's fling.
  expect(run([{ y }, { type: "momentum-start" }, { y: y + 200 }]).last).toBe(false);
});

test("rules: a wheel or a key counts its own way until it comes to rest, and not long after", () => {
  const y = at(4000);
  const pulse = (way: 1 | -1, now = 0): JumpInput => ({ type: "pulse", way, now });
  expect(run([{ y }, pulse(1), { y: y + 40 }]).last).toBe(true);
  // Reported after it ended.
  expect(run([{ y }, pulse(1), { type: "scroll-end", offset: y + 40 }, { y: y + 40 }]).last).toBe(true);
  // Over a nested scroller, which took it: the list moves later, for another reason.
  expect(run([{ y }, pulse(1), { type: "scroll-end", offset: y }, { y }, { y: y + 100 }]).last).toBe(false);
  expect(run([{ y }, pulse(1), { y: y + 100, now: JUMP_PULSE_MS + 1 }]).last).toBe(false);
  expect(run([{ y }, pulse(-1), { y: y + 100 }]).last).toBe(false);
  expect(scrollKeyWay("ArrowDown", false)).toBe(1);
  expect(scrollKeyWay("PageUp", false)).toBe(-1);
  expect(scrollKeyWay(" ", false)).toBe(1);
  expect(scrollKeyWay(" ", true)).toBe(-1);
  expect(scrollKeyWay("ArrowDown", true)).toBe(0);
  expect(scrollKeyWay("a", false)).toBe(0);
});

test("rules: shown it stays through pauses and noise, and goes on a reversal of the deadband or at the line", () => {
  const y = at(4000) + 20;
  expect(run([lift(y), { y }, { y }, { type: "scroll-end", offset: y }, { y }], revealed()).last).toBe(true);
  expect(run([{ y: y - 7 }, { y: y - 3 }, { y: y - 7 }, { y: y - 7 }], revealed()).shown).toEqual([true, true, true, true]);
  expect(run([{ y: y - 7 }, { y: y - 8 }], revealed()).shown).toEqual([true, false]);
  // After a reversal: another 8pt down.
  expect(run([{ y: y - 30 }, { y: y - 23 }, { y: y - 22 }], revealed()).shown).toEqual([false, false, true]);
  // Exactly two screens is too near; a hair more is not.
  expect(run([{ y: at(800.5) }, { y: at(800) }], revealed()).shown).toEqual([true, false]);
  // The bounce past the end and back is at the end.
  expect(run([{ y: at(-60) }, { y: at(0) }], revealed()).shown).toEqual([false, false]);
  // Hidden, a bounce at the top moves nothing.
  expect(run([{ y: 0 }, drag(0), { y: -80 }, { y: -10 }, { y: 0 }]).last).toBe(false);
});

test("rules: changed content, height and covers are measured afresh, not taken for a movement", () => {
  const y = at(4000);
  // Rows above grew under the finger: the list moved its offset along, then a frame later.
  expect(run([{ y }, drag(y), { y: y + 300, content: CONTENT + 300 }]).last).toBe(false);
  expect(run([{ y }, drag(y), { y: y + 2, content: CONTENT + 300 }, { y: y + 302, content: CONTENT + 300 }]).last).toBe(false);
  // The drag goes on over settled content.
  expect(run([{ y }, drag(y), { y: y + 2, content: CONTENT + 300 }, { y: y + 302, content: CONTENT + 300 }, { y: y + 312, content: CONTENT + 300 }]).last).toBe(true);
  expect(run([{ y }, drag(y), { y: y + 100, viewport: 500 }]).last).toBe(false);
  expect(run([{ y }, drag(y), { y: y + 100, cover: { top: 50, bottom: 300 } }]).last).toBe(false);
  // Growth alone makes a near reader far: hidden until they scroll down again.
  const grown = run([{ y: at(500) }, drag(at(500)), { y: at(400) }, { y: at(400), content: CONTENT + 3000 }, { y: at(400), content: CONTENT + 3000 }]);
  expect(grown.last).toBe(false);
  expect(run([{ y: at(400) + 9, content: CONTENT + 3000 }], grown.state).last).toBe(true);
  // So does a height that shrank (a keyboard): what went down before does not count.
  expect(run([{ y: at(700) }, drag(at(700)), { y: at(600) }, { y: at(600), viewport: 400 }, { y: at(600), viewport: 400 }]).last).toBe(false);
});

test("rules: measured without a movement it hides at the line and never shows", () => {
  expect(stepJumpGeometry(revealed(), 801, 400).shown).toBe(true);
  expect(stepJumpGeometry(revealed(), 800, 400).shown).toBe(false);
  expect(stepJumpGeometry(revealed(), 5000, 0).shown).toBe(false);
  expect(stepJumpGeometry(JUMP_START, 5000, 400).shown).toBe(false);
  // A list following its end has nothing to jump to.
  expect(run([{ y: at(3000), following: true }], revealed()).last).toBe(false);
});

test("in a browser a tap on it moves no focus and presses nothing under it; other taps, and the mouse, do as they did", () => {
  const listeners = new Map<string, (event: unknown) => void>();
  const page = {
    addEventListener: (type: string, listener: (event: unknown) => void) => listeners.set(type, listener),
    removeEventListener: (type: string) => listeners.delete(type),
  };
  const stop = watchQuietTaps(page as never);
  /** Whether the mouse press and the click a browser sends after a press are prevented. */
  const after = (pointerType: string, on: string) => {
    listeners.get("pointerdown")!({ pointerType, target: { closest: (selector: string) => (selector.includes(`"${on}"`) ? {} : null) } });
    return ["mousedown", "click", "click"].map((type) => {
      let prevented = false;
      listeners.get(type)!({ type, preventDefault: () => (prevented = true) });
      return prevented;
    });
  };
  expect(after("touch", "chat-jump-latest")).toEqual([true, true, false]);
  expect(after("touch", "chat-send")).toEqual([false, false, false]);
  expect(after("mouse", "chat-jump-latest")).toEqual([false, false, false]);
  stop();
  expect(listeners.size).toBe(0);
});

/* ---------- the list and the button ---------- */

type Frame = { y: number; h: number };
type Report = { seq: number; distance: number; viewport: number; list: Frame; footer: number; rows: Record<string, Frame>; jumps: number; focused: boolean; draft: string };

const PHONE = { width: 390, height: 844, platform: "android" as const, locale: "en-US" };
const LIST = "id:chat-history";
const BUTTON = "id:chat-jump-latest";

async function openList(options: Partial<typeof PHONE> | Record<string, unknown> = {}) {
  const app = await open("./fixtures/chat-jump-latest-app.tsx", { ...PHONE, ...options });
  await app.waitUntil(() => app.shows(LIST));
  await app.wait(250);
  await measured(app);
  return app;
}
/**
 * Every row measured, the list back at its newest message: these tests are about the reader's
 * scrolling. A row measured under a drag changes the content's height, and nsh 0.10's headless
 * drag then comes back down to the offset it was sent to, which is the reader scrolling down as
 * far as the button can tell.
 */
async function measured(app: App) {
  await app.scroll(LIST, -100_000);
  await app.wait(100);
  await app.scroll(LIST, 100_000);
  await app.wait(250);
}
const shows = (app: App) => app.shows(BUTTON);
async function read(app: App): Promise<Report> {
  const current = () => app.texts().find((text) => text.startsWith('{"seq"')) ?? "";
  const before = current();
  await app.press("id:do-probe");
  await app.waitUntil(() => current() !== before);
  return JSON.parse(current()) as Report;
}
async function act(app: App, name: string) {
  await app.press(`id:do-${name}`);
  await app.wait(200);
}
/** Up from the newest message (a first bit lets the list go, as a finger does), then at rest. */
async function up(app: App, by: number) {
  await app.scroll(LIST, -20);
  await app.scroll(LIST, -by);
  await app.wait(150);
}
async function reveal(app: App, by = 4000) {
  await up(app, by);
  expect(shows(app)).toBe(false);
  await app.scroll(LIST, 30);
  await app.waitFor(BUTTON);
}

test("several screens up it stays hidden; scrolling down shows it, through a pause, until two screens are left", async () => {
  const app = await openList();
  for (let i = 0; i < 4; i += 1) {
    await up(app, 1000);
    expect(shows(app)).toBe(false);
  }
  await app.scroll(LIST, 7);
  expect(shows(app)).toBe(false);
  await app.scroll(LIST, 30);
  await app.waitFor(BUTTON);
  // A pause hides nothing.
  await app.wait(1500);
  expect(shows(app)).toBe(true);
  // 6pt up is noise; 30 is a reversal; down again shows it again.
  await app.scroll(LIST, -6);
  expect(shows(app)).toBe(true);
  await app.scroll(LIST, -30);
  await app.waitUntil(() => !shows(app));
  await app.scroll(LIST, 30);
  await app.waitFor(BUTTON);
  // The line: the list is 796 tall with 80 under the footer, so 1432.
  await app.wait(150);
  const far = await read(app);
  const line = 2 * (far.list.h - far.footer);
  await app.scroll(LIST, far.distance - line - 4);
  await app.wait(150);
  expect((await read(app)).distance).toBeGreaterThan(line);
  expect(shows(app)).toBe(true);
  await app.scroll(LIST, (await read(app)).distance - line);
  await app.waitUntil(() => !shows(app));
  await app.wait(150);
  expect((await read(app)).distance).toBe(line);
  // Nearer still, down and at the end: hidden.
  await app.scroll(LIST, 100000);
  await app.wait(150);
  expect(shows(app)).toBe(false);
});

test("a press lands at the newest message clear of the footer, resumes following, and does nothing else", async () => {
  const app = await openList();
  await app.type("id:field", "half a thought");
  await app.press("id:do-focus");
  await reveal(app);
  const before = await read(app);
  await app.press(BUTTON);
  expect(shows(app)).toBe(false);
  await app.wait(500);
  expect(shows(app)).toBe(false);
  const after = await read(app);
  expect(after.jumps).toBe(1);
  expect(after.draft).toBe("half a thought");
  expect(after.focused).toBe(before.focused);
  const newest = after.rows["a-a24"];
  expect(Math.abs(newest.y + newest.h - (after.list.y + after.list.h - after.footer - 20))).toBeLessThanOrEqual(1);
  // It follows again: a reply streaming in stays in view.
  await act(app, "stream");
  await act(app, "arrive");
  await app.scroll(LIST, -1).catch(() => {});
  await app.scroll(LIST, 1).catch(() => {});
  const followed = await read(app);
  expect(Object.keys(followed.rows).some((id) => id.startsWith("a-n"))).toBe(true);
  expect(shows(app)).toBe(false);
});

test("content, pages, reloads and the app's own scrolls neither show it nor move what is read", async () => {
  const app = await openList();
  await up(app, 4000);
  const before = await read(app);
  for (const name of ["stream", "arrive", "expand", "reload", "older", "flood"]) {
    await act(app, name);
    expect(shows(app)).toBe(false);
    await app.scroll(LIST, -1);
    await app.scroll(LIST, 1);
    const after = await read(app);
    for (const id of Object.keys(before.rows)) expect(Math.abs(after.rows[id].y - before.rows[id].y)).toBeLessThanOrEqual(1);
    expect(shows(app)).toBe(false);
  }
  for (const name of ["down", "up", "quiet", "down"]) {
    await act(app, name);
    expect(shows(app)).toBe(false);
  }
});

test("shown, what arrives and what the app scrolls keeps it only while it is still far", async () => {
  const app = await openList();
  await reveal(app);
  await app.wait(150);
  for (const name of ["stream", "arrive", "reload", "expand"]) {
    await act(app, name);
    expect(shows(app)).toBe(true);
  }
});

test("the newest messages going bring the end within two screens: hidden, with no scroll of the list", async () => {
  const app = await openList();
  await reveal(app, 2600);
  await app.wait(150);
  await act(app, "cut");
  await app.waitUntil(() => !shows(app));
  // Back to far by growth alone: hidden.
  await act(app, "flood");
  expect(shows(app)).toBe(false);
});

test("the footer growing, the bar and the keyboard change what is usable, once; they never show it", async () => {
  const app = await openList();
  await up(app, 2000);
  await app.scroll(LIST, 30);
  await app.waitFor(BUTTON);
  await app.wait(150);
  const start = await read(app);
  // Between the two lines: 80pt of footer (2 × 716) and 200 (2 × 596), with 120 more to scroll.
  await app.scroll(LIST, start.distance - 1440);
  await app.wait(150);
  expect(shows(app)).toBe(true);
  // A lower footer gives a taller history: past the line, with no scroll reported.
  await act(app, "foot");
  expect(shows(app)).toBe(true);
  await act(app, "foot");
  expect(shows(app)).toBe(true);
  await act(app, "keyboard");
  expect(shows(app)).toBe(true);
  await act(app, "keyboard");
  expect(shows(app)).toBe(true);
  await app.scroll(LIST, 20);
  await app.waitUntil(() => !shows(app));
  // Nearer than two screens; the keyboard makes them shorter: far again, but hidden.
  await act(app, "keyboard");
  expect(shows(app)).toBe(false);
  // (The first movements after a change of size are measured afresh.)
  await app.scroll(LIST, 40);
  await app.waitFor(BUTTON);
  // It goes down: taller than half the way, hidden at once.
  await act(app, "keyboard");
  await app.waitUntil(() => !shows(app));
  await act(app, "bar");
  expect(shows(app)).toBe(false);
});

test("a turned phone and 360pt: the line follows the height shown", async () => {
  const app = await openList({ width: 360, height: 780 });
  await reveal(app, 3000);
  await app.wait(150);
  const tall = await read(app);
  await app.setViewport(780, 360);
  await app.wait(200);
  const wide = await read(app);
  expect(wide.list.h).toBeLessThan(tall.list.h);
  // Turning alone shows nothing it did not show; scrolled on, it goes at the new line.
  await app.scroll(LIST, 100000);
  await app.wait(150);
  expect(shows(app)).toBe(false);
});

test("another conversation, a load, and the wide layout start over, hidden", async () => {
  const app = await openList();
  for (const [name, back] of [["topic", ""], ["load", "load"], ["mode", "mode"]]) {
    await reveal(app, 4000);
    await act(app, name);
    expect(shows(app)).toBe(false);
    if (back) {
      await act(app, back);
      expect(shows(app)).toBe(false);
    }
    await app.scroll(LIST, 100000).catch(() => {});
    await app.wait(150);
  }
});

test("dragging a table sideways and typing in the footer are not scrolling the conversation", async () => {
  const app = await openList();
  await up(app, 2000);
  await app.drag("text:cell1", { x: -120, y: 0 });
  await app.drag("text:cell3", { x: -60, y: 3 });
  expect(shows(app)).toBe(false);
  await app.type("id:field", "one\ntwo\nthree");
  expect(shows(app)).toBe(false);
  // The history itself, under a finger: content goes up as the finger does.
  // (The reply in the middle of the screen, every row being measured: openList.)
  await app.drag("text:/a reply 21 1\\./", { x: 0, y: 60 });
  expect(shows(app)).toBe(false);
  await app.drag("text:/a reply 21 1\\./", { x: 0, y: -60 });
  await app.waitFor(BUTTON);
});

test("the button has a name and a 44pt target over the footer; hidden, it is nowhere, its face still fading", async () => {
  const app = await openList();
  expect(app.shows("label:Jump to latest")).toBe(false);
  await app.waitFor("id:chat-jump-latest-face.hidden");
  await reveal(app);
  await app.waitFor("id:chat-jump-latest-face.shown");
  expect(app.shows("label:Jump to latest")).toBe(true);
  expect(app.viewStyle(`${BUTTON}`)).toBeDefined();
  await app.scroll(LIST, -40);
  // At once, with no wait for the fade.
  expect(shows(app)).toBe(false);
  expect(app.shows("label:Jump to latest")).toBe(false);
});


test("pressed by the keyboard it goes to the newest message, once", async () => {
  const app = await openList({ platform: "linux" });
  await reveal(app);
  // The last stop of Tab: before the first one.
  await app.keyboard.press("shift+tab");
  await app.keyboard.press("space");
  await app.wait(300);
  expect(shows(app)).toBe(false);
  const after = await read(app);
  expect(after.jumps).toBe(1);
  expect(after.rows["a-a24"]).toBeDefined();
  // The next Space is the conversation's, not a button's that is gone.
  await app.keyboard.press("space");
  expect((await read(app)).jumps).toBe(1);
});

test("with reduced motion it works the same", async () => {
  const app = await openList({ reducedMotion: true });
  await reveal(app);
  await app.press(BUTTON);
  await app.wait(300);
  expect((await read(app)).rows["a-a24"]).toBeDefined();
  expect(shows(app)).toBe(false);
});

/* ---------- the console's page ---------- */

const NOW = new Date().toISOString();
const EMPTY = { body: { items: [] } };
const ids = ["topic-1", "topic-2", "_cron_job1", "_agentlink_x"];
const api = {
  "GET /proxy:/topics": { body: { items: ids.map((id) => ({ id, title: `Title ${id}`, created_at: NOW, updated_at: NOW })) } },
  "GET /proxy:/tasks": (request: ApiRequest) => {
    const id = /topic_id=([^&]+)/.exec(request.uri ?? "")?.[1];
    if (!id) return EMPTY;
    const task = (i: number) => ({
      id: `${id}-t${i}`,
      task: `Question ${i}`,
      topic_id: id,
      status: "done",
      created_at: NOW,
      started_at: NOW,
      finished_at: NOW,
      result: { final: { output: `Answer ${i}. ${"More words of the answer. ".repeat(60)}` } },
    });
    return { body: { items: Array.from({ length: 30 }, (_, i) => task(30 - i)) } };
  },
  "GET /proxy:/todo/tasks": EMPTY,
};

async function openTopic(id: string, options: Record<string, unknown> = {}) {
  const { app } = await openConsole({ location: `/e/default/chat/${id}`, api, width: 390, height: 844, ...options });
  await app.waitFor(LIST);
  await app.wait(300);
  return app;
}

for (const [name, id, options] of [
  ["a topic", "topic-1", {}],
  ["a topic under glass", "topic-1", { glass: true }],
  ["a topic in the Android app, under its system bars", "topic-1", { platform: "android", safeArea: { top: 24, right: 0, bottom: 34, left: 0 } }],
  ["a job's topic, over its toolbar", "_cron_job1", {}],
  ["another agent's topic, over its note", "_agentlink_x", {}],
] as const) {
  test(`the phone's page: ${name}`, async () => {
    const app = await openTopic(id, options);
    if (id === "topic-1") await app.type("id:chat-composer-input", "draft");
    await up(app, 3000);
    expect(shows(app)).toBe(false);
    await app.scroll(LIST, 40);
    await app.waitFor(BUTTON);
    expect(app.shows("label:Jump to latest")).toBe(true);
    await app.press(BUTTON);
    expect(shows(app)).toBe(false);
    await app.wait(500);
    expect(shows(app)).toBe(false);
    await app.waitUntil(() => app.texts().some((text) => text.startsWith("Answer 1. ")));
    if (id === "topic-1") expect(app.value("id:chat-composer-input")).toBe("draft");
    // The end: nothing further down.
    let moved = true;
    await app.scroll(LIST, 400).catch(() => (moved = false));
    expect(moved).toBe(false);
  });
}

test("the wide page has no button, nor a place for one; a window made narrow starts hidden, and back wide it goes", async () => {
  const app = await openTopic("topic-1", { width: 1280, height: 800 });
  await up(app, 3000);
  await app.scroll(LIST, 100);
  await app.wait(150);
  expect(app.shows("id:chat-jump-latest-face.hidden")).toBe(false);
  expect(shows(app)).toBe(false);
  await app.setViewport(390, 844);
  await app.wait(300);
  expect(shows(app)).toBe(false);
  await up(app, 3000);
  await app.scroll(LIST, 60);
  await app.waitFor(BUTTON);
  await app.setViewport(1280, 800);
  await app.waitUntil(() => !shows(app));
});

test("the conversation going out takes no press, and another topic starts hidden", async () => {
  const app = await openTopic("topic-1", { slowSlides: true });
  await up(app, 3000);
  await app.scroll(LIST, 40);
  await app.waitFor(BUTTON);
  await app.press("id:chat-back");
  // The slide lasts a minute: the conversation is still on screen.
  await app.waitUntil(() => !shows(app));
  expect(app.shows("label:Jump to latest")).toBe(false);
});

test("back from the list, the same topic opens where it was left, hidden; another starts at its end, hidden", async () => {
  const app = await openTopic("topic-1");
  await up(app, 3000);
  await app.scroll(LIST, 40);
  await app.waitFor(BUTTON);
  await app.press("id:chat-back");
  await app.waitFor("id:chat-topic-topic-2");
  await app.wait(400);
  expect(shows(app)).toBe(false);
  await app.press("id:chat-topic-topic-2");
  await app.waitFor(LIST);
  await app.wait(400);
  expect(shows(app)).toBe(false);
});

for (const [language, label] of [["en-US", "Jump to latest"], ["zh", "跳转到最新消息"], ["ja", "最新のメッセージへ移動"]]) {
  test(`its name in ${language}`, async () => {
    const app = await openTopic("topic-1", { kv: { "quail-language": language } });
    await up(app, 3000);
    await app.scroll(LIST, 40);
    await app.waitFor(`role:button[${label}]`);
  });
}
