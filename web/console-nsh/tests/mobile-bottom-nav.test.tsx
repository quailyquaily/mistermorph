// The phone's bottom navigation: its four slots (Chat, TODO, More, the agent) sit side by side,
// none reaching under another, each wide enough to press, on the narrowest phones, in landscape and
// with larger text, expanded (icons over labels) and compact (icons only); the active pill covers
// its own slot and no other; and More and the agent open the same sheet: as wide as the window less
// the bar's margins, above the bar, and no taller than its rows, which scroll in it where they do
// not fit (a short phone on its side). When it expands and compacts: tests/mobile-nav-scroll.test.tsx.
import { expect, open, test } from "nsh/test";
import { BAR_SIDE, MOBILE_NAV_EXPANDED_HEIGHT, MOBILE_NAV_HEIGHT, mobileNavSlots, mobileSheetFrame, NAV_SLOT_EXPANDED_MAX, NAV_SLOT_MAX } from "../components/frame/mobileBar";
import { POPUP_MAX_WIDTH } from "../lib/mobilePopup";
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
  /** Scrolls the stand-in page down (compact) or back to its top (expanded), and waits for the slots. */
  const setCompact = async (compact: boolean) => {
    await app.press(compact ? "id:nav-compact" : "id:nav-expand");
    await app.waitFor(`id:mobile-nav-row.${compact ? "compact" : "expanded"}`);
    const height = (compact ? MOBILE_NAV_HEIGHT : MOBILE_NAV_EXPANDED_HEIGHT) - 8;
    await app.waitUntil(() => SLOTS.every((slot) => frames()[slot]?.h === height));
  };
  return { app, frames, setCompact };
}

/** The capsule's padding and hairline round its slots, both sides. */
const EDGE = 2 * (4 + 0.5);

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
  // Expanded, each slot is whole-point and capped at NAV_SLOT_EXPANDED_MAX (72pt), sharing the
  // window's room when narrower.
  expect(NAV_SLOT_EXPANDED_MAX).toBe(72);
  for (const width of [288, 320, 360, 390, 430, 640, 740, 844, 980]) {
    for (const count of [4, 5]) {
      const { slot, rowWidth, left } = mobileNavSlots(width, count, true);
      expect(Number.isInteger(slot)).toBe(true);
      expect(slot).toBeLessThanOrEqual(NAV_SLOT_EXPANDED_MAX);
      expect(slot).toBeGreaterThanOrEqual(mobileNavSlots(width, count).slot);
      expect(slot).toBeGreaterThanOrEqual(MIN_TARGET);
      expect(rowWidth).toBe(slot * count);
      expect(rowWidth + EDGE).toBeLessThanOrEqual(width - 2 * BAR_SIDE);
      for (let i = 1; i < count; i++) expect(left(i) - left(i - 1)).toBe(slot);
    }
  }
  // 4-slot expanded geometry: room-limited on narrow phones, capped at 72pt from 360pt up.
  expect(mobileNavSlots(288, 4, true).slot).toBe(61);
  expect(mobileNavSlots(320, 4, true).slot).toBe(69);
  for (const width of [360, 390, 640, 844, 980]) {
    expect(mobileNavSlots(width, 4, true)).toMatchObject({ slot: NAV_SLOT_EXPANDED_MAX, rowWidth: 288 });
  }
  // 5-slot expanded geometry degrades cleanly with the same per-slot cap.
  expect(mobileNavSlots(320, 5, true).slot).toBe(55);
  expect(mobileNavSlots(360, 5, true).slot).toBe(63);
  expect(mobileNavSlots(390, 5, true).slot).toBe(69);
  expect(mobileNavSlots(430, 5, true).slot).toBe(NAV_SLOT_EXPANDED_MAX);
  expect(mobileNavSlots(844, 5, true).slot).toBe(NAV_SLOT_EXPANDED_MAX);
  // Before the capsule knows its slots: none, and the expanded slot cap.
  expect(mobileNavSlots(390, 0, true)).toMatchObject({ slot: NAV_SLOT_EXPANDED_MAX, rowWidth: 0 });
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
