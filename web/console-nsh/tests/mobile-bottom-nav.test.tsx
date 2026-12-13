// The phone's bottom navigation: its four slots (Chat, TODO, More, the agent) sit side by side,
// none reaching under another, each wide enough to press, on the narrowest phones, in landscape and
// with larger text, expanded (icons over labels) and compact (icons only); the active pill covers
// its own slot and no other; and More and the agent open the same sheet: as wide as the window less
// the bar's margins, above the bar, and no taller than its rows, which scroll in it where they do
// not fit (a short phone on its side). When it expands and compacts: tests/mobile-nav-scroll.test.tsx.
import { expect, open, test } from "nsh/test";
import { BAR_SIDE, MOBILE_NAV_EXPANDED_HEIGHT, MOBILE_NAV_HEIGHT, mobileNavSlots, mobileSheetFrame, NAV_EXPANDED_MAX_WIDTH, NAV_SLOT_EXPANDED_MAX, NAV_SLOT_MAX } from "../components/frame/mobileBar";
import { POPUP_TITLE_HEIGHT } from "../components/ui";
import { POPUP_GAP, POPUP_MAX_WIDTH } from "../lib/mobilePopup";
import { openConsole } from "./harness";

type Frame = { x: number; y: number; w: number; h: number; from?: number };

const SLOTS = ["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-more", "mobile-nav-agent"];
/** The smallest press target the platforms ask for. */
const MIN_TARGET = 44;

async function openNav(width: number, height: number, extra: Record<string, unknown> = {}) {
  const app = await open("./fixtures/mobile-bottom-nav-app.tsx", { width, height, platform: "android", locale: "en-US", ...extra });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  await app.waitFor("id:mobile-bottom-nav");
  await app.waitUntil(() => SLOTS.every((slot) => frames()[slot]));
  /** A sheet's sampled progress (0 out of sight, 1 in its place) after it was told to open or close. */
  const motion = () =>
    JSON.parse((app.texts().find((text) => text.startsWith("motion:")) ?? "motion:{}").slice(7)) as Record<string, { t: number; p: number }[]>;
  const sampled = async (label: string) => {
    await app.waitUntil(() => motion()[label] !== undefined);
    return motion()[label];
  };
  /** The resizes the strip made, in order: `["compact", ms]`, `["expanded", ms]`. */
  const resizes = () =>
    JSON.parse((app.texts().find((text) => text.startsWith("resize:")) ?? "resize:[]").slice(7)) as [string, number][];
  /** Scrolls the stand-in page down (compact) or back to its top (expanded), and waits for the slots. */
  const setCompact = async (compact: boolean) => {
    await app.press(compact ? "id:nav-compact" : "id:nav-expand");
    await app.waitFor(`id:mobile-nav-row.${compact ? "compact" : "expanded"}`);
    const height = (compact ? MOBILE_NAV_HEIGHT : MOBILE_NAV_EXPANDED_HEIGHT) - 8;
    await app.waitUntil(() => SLOTS.every((slot) => frames()[slot]?.h === height));
  };
  return { app, frames, sampled, resizes, setCompact };
}

/** The capsule's padding and hairline round its slots, both sides. */
const EDGE = 2 * (4 + 0.5);
/** The room the slots have in a window `width` wide: inside the capsule's 16pt sides, padding and hairline. */
const slotRoom = (width: number) => width - 2 * BAR_SIDE - EDGE;
/** The spread-out capsule's slot: tenths of a point, which the headless layout draws on whole points (55.8 as 55 or 56). */
const SNAP = 1;

/** The slots' frames side by side: each its own stretch of the row, as wide as a press needs. */
function expectSeparateSlots(frames: Record<string, Frame>, width: number, compact = false) {
  const row = SLOTS.map((slot) => frames[slot]);
  const { slot } = mobileNavSlots(width, SLOTS.length, !compact);
  for (const frame of row) {
    expect(frame).toBeDefined();
    expect(frame.w).toBeGreaterThanOrEqual(MIN_TARGET);
    if (compact) expect(frame.w).toBeLessThanOrEqual(NAV_SLOT_MAX);
    expect(Math.abs(frame.w - slot)).toBeLessThanOrEqual(compact ? 0 : SNAP);
    expect(frame.h).toBeGreaterThanOrEqual(MIN_TARGET);
  }
  for (let i = 1; i < row.length; i++) {
    // No overlap and no gap: each slot starts where the one before it ends.
    expect(Math.abs(row[i].x - (row[i - 1].x + row[i - 1].w))).toBeLessThan(0.5);
    expect(Math.abs(row[i].w - row[0].w)).toBeLessThanOrEqual(compact ? 0 : SNAP);
  }
  expect(row[0].x).toBeGreaterThanOrEqual(0);
  // The whole row fits the window, inside the capsule's margins.
  const last = row[row.length - 1];
  const span = last.x + last.w - row[0].x;
  expect(span).toBeLessThanOrEqual(slotRoom(width));
  // Spread out, the slots share all of that room: the capsule is as wide as the composer over it
  // (the window less its 16pt gutters, the chat column's width at most).
  if (!compact) expect(Math.abs(span + EDGE - Math.min(width - 2 * BAR_SIDE, NAV_EXPANDED_MAX_WIDTH))).toBeLessThanOrEqual(SNAP);
}

/** The active pill lies exactly on slot `name`. */
function expectHighlightOn(frames: Record<string, Frame>, name: string) {
  const pill = frames.highlight;
  const slot = frames[name];
  expect(pill).toBeDefined();
  expect(Math.abs(pill.x - slot.x)).toBeLessThan(0.5);
  expect(Math.abs(pill.w - slot.w)).toBeLessThan(0.5);
}

test("the slots' geometry fits the strip without overlapping", () => {
  // 320 and 360pt phones, a 360pt phone at 125% page zoom or display size (288pt), landscape.
  for (const width of [288, 320, 360, 390, 740, 980]) {
    for (const count of [SLOTS.length, 5]) {
      const { slot, rowWidth, left } = mobileNavSlots(width, count);
      expect(slot).toBeGreaterThanOrEqual(MIN_TARGET);
      expect(slot).toBeLessThanOrEqual(NAV_SLOT_MAX);
      expect(Number.isInteger(slot)).toBe(true);
      expect(rowWidth).toBe(slot * count);
      // The row and the capsule's padding (4pt), hairline and side margins (16pt, the chat gutter) fit the window.
      expect(BAR_SIDE).toBe(16);
      expect(rowWidth + 2 * (BAR_SIDE + 4 + 0.5)).toBeLessThanOrEqual(width);
      for (let i = 1; i < count; i++) expect(left(i) - left(i - 1)).toBe(slot);
    }
    // The navigation's four have their whole width on every phone.
    expect(mobileNavSlots(width, SLOTS.length).slot).toBe(NAV_SLOT_MAX);
  }
  // A fifth would have to share the narrowest phones' room.
  expect(mobileNavSlots(288, 5).slot).toBe(49);
  expect(mobileNavSlots(320, 5).slot).toBe(55);
  expect(mobileNavSlots(360, 5).slot).toBe(NAV_SLOT_MAX);
  expect(mobileNavSlots(844, 5).slot).toBe(NAV_SLOT_MAX);
  // Expanded, the slots share the composer's width: the window less its 16pt gutters, the chat
  // column's (832pt) less them at most. In tenths of a point, so the capsule is that wide to within
  // half a point and never wider.
  for (const width of [288, 320, 360, 390, 620, 740, 844, 864, 980]) {
    for (const count of [4, 5]) {
      const { slot, rowWidth, left } = mobileNavSlots(width, count, true);
      const capsule = Math.min(width - 2 * BAR_SIDE, NAV_EXPANDED_MAX_WIDTH);
      expect(slot).toBeGreaterThanOrEqual(mobileNavSlots(width, count).slot);
      expect(slot).toBeGreaterThanOrEqual(MIN_TARGET);
      expect(Math.abs(slot * 10 - Math.round(slot * 10))).toBeLessThan(1e-6);
      expect(rowWidth + EDGE).toBeLessThanOrEqual(capsule + 1e-9);
      expect(capsule - (rowWidth + EDGE)).toBeLessThan(0.5);
      expect(Math.abs(left(count - 1) - slot * (count - 1))).toBeLessThan(1e-9);
    }
  }
  expect(mobileNavSlots(320, 5, true).slot).toBe(55.8);
  expect(mobileNavSlots(360, 5, true).slot).toBe(63.8);
  expect(mobileNavSlots(390, 5, true).slot).toBe(69.8);
  // No 76pt cap any more: past the chat column the capsule stays 800pt wide.
  expect(NAV_EXPANDED_MAX_WIDTH).toBe(800);
  expect(mobileNavSlots(844, 5, true).slot).toBe(158.2);
  expect(mobileNavSlots(980, 5, true).slot).toBe(158.2);
  // Before the capsule knows its slots: none, and the first guess of a slot.
  expect(mobileNavSlots(390, 0, true)).toMatchObject({ slot: NAV_SLOT_EXPANDED_MAX, rowWidth: 0 });
});

for (const [label, width, height] of [
  ["a 320pt phone", 320, 640],
  ["a 360pt phone", 360, 780],
  ["a 360pt phone with larger display size", 288, 624],
  ["a phone in landscape", 780, 360],
] as const) {
  test(`on ${label} the slots sit side by side, and the pill covers only the active one`, async () => {
    const { app, frames, setCompact } = await openNav(width, height);
    // Expanded first: each label under its icon; the agent's portrait has none.
    expectSeparateSlots(frames(), width);
    expect(frames()["mobile-nav-chat"].h).toBe(MOBILE_NAV_EXPANDED_HEIGHT - 8);
    for (const slot of ["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-more"]) {
      expect(app.shows(`id:${slot}-label.shown`)).toBe(true);
    }
    expect(app.count("id:mobile-nav-agent-label.shown") + app.count("id:mobile-nav-agent-label.folded")).toBe(0);
    // Compact: the same slots, icons alone, as before the labels came.
    await setCompact(true);
    expectSeparateSlots(frames(), width, true);
    expect(frames()["mobile-nav-chat"].w).toBe(NAV_SLOT_MAX);
    expect(app.shows("id:mobile-nav-chat-label.folded")).toBe(false);
    expect(app.count("id:mobile-nav-chat-label.shown")).toBe(0);

    // Every destination takes its press: More and the agent open their sheets, and the pill moves
    // onto the slot that is now active.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more");
    await app.waitUntil(() => Boolean(frames().highlight));
    expectHighlightOn(frames(), "mobile-nav-more");

    await app.press("id:mobile-nav-agent");
    await app.waitFor("id:mobile-agents-list");
    await app.waitFor("id:mobile-more", { state: "gone" });
    await app.waitUntil(() => Math.abs(frames().highlight.x - frames()["mobile-nav-agent"].x) < 0.5);
    expectHighlightOn(frames(), "mobile-nav-agent");
    await app.keyboard.press("escape");
    await app.waitFor("id:mobile-agents-list", { state: "gone" });

    // Expanded again, the pill follows its slot to the wider row.
    await expectPillOnExpandedMore(app, frames, setCompact);
    // (The primary pages' slots navigate: tests/shell.test.tsx presses them in the console at 320pt.)
  });
}

/** More open in the expanded capsule: the pill lies on More's wider slot; closed again. */
async function expectPillOnExpandedMore(
  app: Awaited<ReturnType<typeof openNav>>["app"],
  frames: () => Record<string, Frame>,
  setCompact: (compact: boolean) => Promise<void>,
) {
  await setCompact(false);
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more");
  await app.waitUntil(() => Math.abs(frames().highlight.x - frames()["mobile-nav-more"].x) < 0.5);
  expectHighlightOn(frames(), "mobile-nav-more");
  await app.keyboard.press("escape");
  await app.waitFor("id:mobile-more", { state: "gone" });
}

test("rotating the phone refits the slots", async () => {
  const { app, frames, setCompact } = await openNav(320, 640);
  const spread = (width: number) => mobileNavSlots(width, SLOTS.length, true).slot;
  expectSeparateSlots(frames(), 320);
  await app.setViewport(640, 320);
  // Spread out over the wider window: 149.7pt slots, far past the old 76pt.
  await app.waitUntil(() => Math.abs(frames()["mobile-nav-chat"].w - spread(640)) <= SNAP);
  expect(spread(640)).toBe(149.7);
  expectSeparateSlots(frames(), 640);
  await setCompact(true);
  await app.waitUntil(() => frames()["mobile-nav-chat"].w === NAV_SLOT_MAX);
  expectSeparateSlots(frames(), 640, true);
  // Back: the compact slots fit the narrow window at their whole width; spread out, they refit to it.
  await app.setViewport(320, 640);
  // Compact, the slots' frames in their row are the same in both windows and do not tell that the
  // rotation has come: the row's place in the window does (its middle is the window's), and the
  // frames read out are then the ones laid out there.
  await app.waitUntil(() => {
    const row = SLOTS.map((slot) => app.layout(`id:${slot}`)!);
    const last = row[row.length - 1];
    const middle = (row[0].x + last.x + last.width) / 2;
    return Math.abs(middle - 320 / 2) <= SNAP && SLOTS.every((slot, i) => Math.abs(frames()[slot].w - row[i].width) < 0.5);
  });
  expectSeparateSlots(frames(), 320, true);
  await setCompact(false);
  await app.waitUntil(() => Math.abs(frames()["mobile-nav-chat"].w - spread(320)) <= SNAP);
  expectSeparateSlots(frames(), 320);
});

test("the capsule resizes in a short motion, and at once with reduced motion", async () => {
  const moving = await openNav(390, 844);
  await moving.setCompact(true);
  await moving.setCompact(false);
  expect(moving.resizes()).toEqual([
    ["compact", 160],
    ["expanded", 160],
  ]);
  const still = await openNav(390, 844, { reducedMotion: true });
  await still.setCompact(true);
  await still.setCompact(false);
  expect(still.resizes()).toEqual([
    ["compact", 0],
    ["expanded", 0],
  ]);
  // The same frames either way, once settled.
  expect(still.frames()["mobile-nav-todo"]).toEqual(moving.frames()["mobile-nav-todo"]);
  await moving.app.dispose();
  await still.app.dispose();
});

test("a resize restyles the captioned slots it has and makes none of them again", async () => {
  // Each frame of the glide hands the capsule its new openness. The faces (icon, caption, text)
  // must be the ones it made at first: made again on every frame, the glide did a page's worth of
  // work per frame and stuttered on a phone.
  const { app, setCompact } = await openNav(390, 844);
  const faces = () => JSON.parse((app.texts().find((text) => text.startsWith("faces:")) ?? "faces:{}").slice(6)) as Record<string, number>;
  const captioned = ["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-more"];
  await app.waitUntil(() => captioned.every((slot) => faces()[slot] === 1));
  await setCompact(true);
  await setCompact(false);
  await setCompact(true);
  expect(faces()).toEqual(Object.fromEntries(captioned.map((slot) => [slot, 1])));
  await app.dispose();
});

test("a sheet floats above the bar, inset as the bar is, and leaves room above it", () => {
  // A 780pt page whose bar takes 90pt (58 + 8 below + 12 clear + 12 of system bar): the same gap
  // at the sides as above the bar (the room ends with it), 62% of the page at most.
  expect(mobileSheetFrame(360, 780, 90)).toEqual({ top: 12, right: 12, bottom: 90, left: 12, maxHeight: Math.floor(780 * 0.62), maxWidth: 336 });
  // In landscape the room between the top gap and the bar holds it: 360 - 12 - 90, capped at 62%.
  expect(mobileSheetFrame(780, 360, 90).maxHeight).toBe(Math.floor(360 * 0.62));
  // Never wider than the popups' widest.
  expect(mobileSheetFrame(780, 360, 90).maxWidth).toBe(POPUP_MAX_WIDTH);
  // Without the bar it keeps the gap from the foot too, above the bottom inset.
  expect(mobileSheetFrame(360, 780, 0).bottom).toBe(12);
  expect(mobileSheetFrame(360, 780, 0, { bottom: 34 }).bottom).toBe(46);
  // The insets the page lies under (a phone browser on its side): the gap inside each.
  expect(mobileSheetFrame(780, 360, 90, { left: 44, right: 48 })).toMatchObject({ left: 56, right: 60 });
  // The keyboard over the page's foot (the agents' filter): above it, when it reaches higher than the bar.
  expect(mobileSheetFrame(360, 780, 90, {}, 300).bottom).toBe(312);
  // Never shorter than a few rows.
  expect(mobileSheetFrame(360, 200, 90).maxHeight).toBe(120);
});

/** A sheet's frame: the page's width less the popups' gap at each side (12pt, the bar's margins),
 * up to the popups' widest and centred; its foot the same gap off the page's, above the bottom
 * inset `area` leaves (the fixture has no route, so no bar room); and it comes in from below. */
function expectFloatingSheet(
  frames: Record<string, Frame>,
  name: string,
  width: number,
  height: number,
  area: { left: number; right: number; bottom: number; top?: number } = { left: 0, right: 0, bottom: 0 },
) {
  const sheet = frames[name];
  expect(sheet).toBeDefined();
  const room = width - area.left - area.right - 2 * POPUP_GAP;
  const wide = Math.min(room, POPUP_MAX_WIDTH);
  expect(Math.abs(sheet.w - wide)).toBeLessThan(0.5);
  expect(Math.abs(sheet.x - (area.left + POPUP_GAP + (room - wide) / 2))).toBeLessThan(0.5);
  expect(sheet.y).toBeGreaterThanOrEqual(POPUP_GAP);
  // The gap under it shows above the inset: the sheet's own bottom edge ends there.
  expect(Math.abs(sheet.y + sheet.h - (height - area.bottom - POPUP_GAP))).toBeLessThan(0.5);
  // It slides up from below the page's bottom edge: out of sight there (its top past the foot),
  // never from above.
  expect(sheet.from).toBeGreaterThan(0);
  expect(sheet.y + (sheet.from as number)).toBeGreaterThan(height);
}

for (const [label, width, height] of [
  ["a 360pt phone", 360, 780],
  ["a phone in landscape", 780, 360],
] as const) {
  test(`on ${label} More and the agents open the same floating sheet`, async () => {
    const { app, frames } = await openNav(width, height, { host: { params: { agents: 3 } } });
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more-sheet");
    await app.waitUntil(() => Boolean(frames()["mobile-more"]));
    expectFloatingSheet(frames(), "mobile-more", width, height);

    await app.press("id:mobile-nav-agent");
    await app.waitFor("id:mobile-agents-list");
    await app.waitFor("id:mobile-more", { state: "gone" });
    await app.waitUntil(() => Boolean(frames()["mobile-agents"]));
    expectFloatingSheet(frames(), "mobile-agents", width, height);
    expect(app.count("role:option")).toBe(4);
    await app.keyboard.press("escape");
    await app.waitFor("id:mobile-agents", { state: "gone" });
  });
}

test("in a phone browser More and the agents keep the gap inside the notch, the side bar and the home indicator", async () => {
  // An iPhone's browser: the frame takes no inset there, so the sheets' layer does.
  for (const [width, height, area] of [
    [390, 844, { top: 47, right: 0, bottom: 34, left: 0 }],
    [844, 390, { top: 0, right: 48, bottom: 21, left: 44 }],
  ] as const) {
    const { app, frames } = await openNav(width, height, { platform: "ios", safeArea: area, host: { params: { agents: 3 } } });
    await app.press("id:mobile-nav-more");
    await app.waitUntil(() => Boolean(frames()["mobile-more"]));
    expectFloatingSheet(frames(), "mobile-more", width, height, area);
    expect(frames()["mobile-more"].y).toBeGreaterThanOrEqual(area.top + POPUP_GAP);
    await app.press("id:mobile-nav-agent");
    await app.waitUntil(() => Boolean(frames()["mobile-agents"]));
    expectFloatingSheet(frames(), "mobile-agents", width, height, area);
    await app.dispose();
  }
});

test("More and the agents slide up from below the page's bottom edge, and back down out of sight", async () => {
  const height = 780;
  const { app, frames, sampled } = await openNav(360, height, { host: { params: { agents: 3 } } });
  for (const [slot, name, part] of [
    ["mobile-nav-more", "mobile-more", "mobile-more-sheet"],
    ["mobile-nav-agent", "mobile-agents", "mobile-agents-list"],
  ] as const) {
    for (const turn of [1, 2]) {
      await app.press(`id:${slot}`);
      await app.waitFor(`id:${part}`);
      const sheet = frames()[name];
      const from = sheet.from as number;
      // Out of sight is below: a positive translation that puts the sheet's top past the page's foot.
      expect(from).toBeGreaterThan(0);
      expect(sheet.y + from).toBeGreaterThan(height);
      // The sheet is `from * (1 - progress)` below its place: coming in, that only shrinks, from
      // the whole way down to none.
      const coming = (await sampled(`${name}.in${turn}`)).map((s) => from * (1 - s.p));
      expect(sheet.y + coming[0]).toBeGreaterThan(height - 40);
      for (let i = 1; i < coming.length; i++) expect(coming[i]).toBeLessThanOrEqual(coming[i - 1]);
      expect(coming.filter((y) => y > 0 && y < from).length).toBeGreaterThan(2);
      for (const y of coming) expect(y).toBeGreaterThanOrEqual(0);
      expect(coming[coming.length - 1]).toBe(0);

      // Closed (the same slot again), it only sinks, to out of sight, and is unmounted there.
      await app.press(`id:${slot}`);
      const going = (await sampled(`${name}.out${turn}`)).map((s) => from * (1 - s.p));
      expect(going[0]).toBeLessThan(from * 0.5);
      for (let i = 1; i < going.length; i++) expect(going[i]).toBeGreaterThanOrEqual(going[i - 1]);
      expect(going.filter((y) => y > 0 && y < from).length).toBeGreaterThan(2);
      expect(going[going.length - 1]).toBe(from);
      await app.waitFor(`id:${name}`, { state: "gone" });
      expect(app.count(`id:${part}`)).toBe(0);
    }
  }
  await app.dispose();
});

test("More opened again while it goes out turns back from where it is", async () => {
  const { app, frames, sampled } = await openNav(360, 780, { host: { params: { agents: 3 } } });
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more-sheet");
  await sampled("mobile-more.in1");
  const from = frames()["mobile-more"].from as number;
  await app.press("id:bounce-more");
  const back = (await sampled("mobile-more.in2")).map((s) => from * (1 - s.p));
  // Part way down when it turned (the lowest point; values read a frame late): it never went out
  // of sight nor jumped there, and from that point it only comes up, to its place.
  const lowest = back.reduce((at, y, i) => (y > back[at] ? i : at), 0);
  expect(back[lowest]).toBeGreaterThan(0);
  expect(back[lowest]).toBeLessThan(from * 0.95);
  for (let i = lowest + 1; i < back.length; i++) expect(back[i]).toBeLessThanOrEqual(back[i - 1]);
  expect(back[back.length - 1]).toBe(0);
  // It was never taken down: the sheet is there, open, and takes presses.
  expect(app.count("id:mobile-more-sheet")).toBe(1);
  await app.keyboard.press("escape");
  await app.waitFor("id:mobile-more", { state: "gone" });
  await app.dispose();
});

test("with reduced motion More and the agents are in place at once, in the same place", async () => {
  const moving = await openNav(360, 780, { host: { params: { agents: 3 } } });
  const still = await openNav(360, 780, { reducedMotion: true, host: { params: { agents: 3 } } });
  for (const [slot, name, part] of [
    ["mobile-nav-more", "mobile-more", "mobile-more-sheet"],
    ["mobile-nav-agent", "mobile-agents", "mobile-agents-list"],
  ] as const) {
    for (const run of [moving, still]) {
      await run.app.press(`id:${slot}`);
      await run.app.waitFor(`id:${part}`);
      await run.app.waitUntil(() => Boolean(run.frames()[name]));
    }
    const { from: _moving, ...rest } = moving.frames()[name];
    const { from: _still, ...same } = still.frames()[name];
    expect(same).toEqual(rest);
    // Closed, it is gone at once (no slide to wait for).
    await still.app.press(`id:${slot}`);
    expect(still.app.count(`id:${part}`)).toBe(0);
    await moving.app.press(`id:${slot}`);
    await moving.app.waitFor(`id:${name}`, { state: "gone" });
  }
  await moving.app.dispose();
  await still.app.dispose();
});

test("More's sheet is as tall as its rows where they fit, with nothing to scroll", async () => {
  const { app, frames } = await openNav(390, 844);
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more-settings");
  await app.waitUntil(() => Boolean(frames()["mobile-more"]));
  const contacts = app.layout("id:mobile-more-contacts")!;
  const settings = app.layout("id:mobile-more-settings")!;
  expect(settings).toMatchObject({ hidden: false, clipped: false });
  // The title, the four rows with 4pt over and under them, and the hairlines.
  const rows = settings.y + settings.height - contacts.y;
  expect(rows).toBe(4 * contacts.height);
  expect(Math.abs(frames()["mobile-more"].h - (POPUP_TITLE_HEIGHT + rows + 2 * 4 + 2))).toBeLessThanOrEqual(1);
  await expect(app.scroll("id:mobile-more-scroll", 100)).rejects.toThrow("cannot scroll");
  await app.dispose();
});

test("on a short phone on its side More's rows scroll in the sheet, and Settings takes its press", async () => {
  // The whole console: the sheet stands above the bar, and a press on a row opens its page.
  const { app } = await openConsole({
    location: "/e/default/todo",
    width: 640,
    height: 320,
    api: { "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:mobile-bottom-nav");
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more-contacts");
  const box = () => app.layout("id:mobile-more-scroll")!;
  const settings = () => app.layout("id:mobile-more-settings")!;
  // The four rows do not fit: the last one starts past the foot of the sheet's box.
  await app.waitUntil(() => box().height > 0 && settings().height > 0);
  expect(settings().y).toBeGreaterThanOrEqual(box().y + box().height);
  expect(settings().clipped).toBe(true);
  // Scrolled to the end it is whole, 4pt over the box's foot, with no empty stretch under it; the
  // box is all inside the sheet.
  await app.scroll("id:mobile-more-scroll", 400);
  await app.waitUntil(() => !settings().clipped);
  expect(settings().y).toBeGreaterThanOrEqual(box().y);
  expect(settings().y + settings().height + 4).toBe(box().y + box().height);
  const sheet = app.layout("id:mobile-more-sheet")!;
  expect(box().y + box().height).toBeLessThanOrEqual(sheet.y + sheet.height);

  await app.press("id:mobile-more-settings");
  await app.waitFor("id:mobile-more", { state: "gone" });
  await app.waitFor("id:settings-section-agent");
  const opened = () => app.host.calls().filter((call) => call.name === "morph.history").at(-1)?.data as { url?: string } | undefined;
  await app.waitUntil(() => opened()?.url === "/e/default/settings");
  await app.dispose();
});

test("the agents' sheet is as tall as its rows, with no empty stretch to scroll", async () => {
  const heights: number[] = [];
  for (const agents of [1, 3]) {
    const { app, frames } = await openNav(390, 844, { host: { params: { agents } } });
    await app.press("id:mobile-nav-agent");
    await app.waitFor("id:mobile-agents-list");
    await app.waitUntil(() => Boolean(frames()["mobile-agents"]));
    await app.wait(400);
    heights.push(frames()["mobile-agents"].h);
    await app.dispose();
  }
  // Two more rows, two rows taller (44pt a row and the gap between rows): the list follows its rows.
  const perRow = (heights[1] - heights[0]) / 2;
  expect(perRow).toBeGreaterThan(40);
  expect(perRow).toBeLessThan(50);
  // One agent: the title, one row, the overview row and the padding, nothing else.
  expect(heights[0]).toBeLessThan(39 + 2 * 50 + 30);
});

test("a long list of agents is held under the window's top, and scrolls", async () => {
  const { app, frames } = await openNav(360, 640, { host: { params: { agents: 30 } } });
  await app.press("id:mobile-nav-agent");
  await app.waitFor("id:mobile-agents-list");
  await app.waitUntil(() => Boolean(frames()["mobile-agents"]));
  const sheet = frames()["mobile-agents"];
  expect(sheet.h).toBeLessThanOrEqual(640 * 0.62 + 0.5);
  expect(sheet.y).toBeGreaterThan(0);
  // More than eight agents: the filter heads the list.
  expect(app.shows("id:mobile-agents-filter")).toBe(true);
  await app.press("id:mobile-agent-option-ep_29");
  await app.waitFor("id:mobile-agents", { state: "gone" });
});
