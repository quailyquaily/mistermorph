// The phone's bottom navigation: a permanent, fixed 58pt icon-only capsule (50pt row inset 4pt,
// NAV_SLOT_MAX = 60 across 4 or 5 slots from 288pt through landscape). Its slots sit side by side
// without overlapping, never draw visible text captions, and never resize on page scroll or when
// text is enlarged; the active pill covers its own slot and no other; every slot keeps its
// accessible name and hover tooltip; and More and the agent open the shared floating popup sheet
// with full text labels above the bar.
import { expect, open, test } from "nsh/test";
import { BAR_INSET, BAR_SIDE, MOBILE_NAV_HEIGHT, mobileNavSlots, mobileSheetFrame, NAV_SLOT_MAX } from "../components/frame/mobileBar";
import { POPUP_MAX_WIDTH } from "../lib/mobilePopup";
import { openConsole } from "./harness";

type Frame = { x: number; y: number; w: number; h: number; from?: number };

const SLOTS = ["mobile-nav-chat", "mobile-nav-todo", "mobile-nav-more", "mobile-nav-agent"];
/** The smallest press target the platforms ask for. */
const MIN_TARGET = 44;
const ROW_HEIGHT = MOBILE_NAV_HEIGHT - 2 * BAR_INSET;

async function openNav(width: number, height: number, extra: Record<string, unknown> = {}) {
  const app = await open("./fixtures/mobile-bottom-nav-app.tsx", { width, height, platform: "android", locale: "en-US", ...extra });
  const frames = () => JSON.parse(app.texts().find((text) => text.startsWith("{")) ?? "{}") as Record<string, Frame>;
  await app.waitFor("id:mobile-bottom-nav");
  await app.waitFor("id:mobile-nav-row");
  await app.waitUntil(() => SLOTS.every((slot) => frames()[slot]?.h === ROW_HEIGHT));
  return { app, frames };
}

/** The capsule's padding and hairline round its slots, both sides. */
const EDGE = 2 * (BAR_INSET + 0.5);

test("the slots' fixed icon-only geometry fits 4 and 5 slots from 288pt to landscape without overlapping", () => {
  expect(MOBILE_NAV_HEIGHT).toBe(58);
  expect(ROW_HEIGHT).toBe(50);
  expect(NAV_SLOT_MAX).toBe(60);
  expect(BAR_SIDE).toBe(16);

  // 288pt (360pt at 125% display zoom), 320pt and 360pt phones, 390/430pt, tablets and landscape.
  for (const width of [288, 320, 360, 390, 430, 640, 740, 844, 980]) {
    for (const count of [SLOTS.length, 5]) {
      const { slot, rowWidth, left } = mobileNavSlots(width, count);
      expect(slot).toBeGreaterThanOrEqual(MIN_TARGET);
      expect(slot).toBeLessThanOrEqual(NAV_SLOT_MAX);
      expect(Number.isInteger(slot)).toBe(true);
      expect(rowWidth).toBe(slot * count);
      expect(rowWidth + EDGE).toBeLessThanOrEqual(width - 2 * BAR_SIDE);
      for (let i = 1; i < count; i++) expect(left(i) - left(i - 1)).toBe(slot);
    }
    // Four slots take their full 60pt width (240pt row) on every phone from 288pt up.
    expect(mobileNavSlots(width, SLOTS.length)).toMatchObject({ slot: NAV_SLOT_MAX, rowWidth: 240 });
  }
  // Five slots share the narrowest phones' room on whole points and reach 60pt from 360pt up.
  expect(mobileNavSlots(288, 5)).toMatchObject({ slot: 49, rowWidth: 245 });
  expect(mobileNavSlots(320, 5)).toMatchObject({ slot: 55, rowWidth: 275 });
  for (const width of [360, 390, 430, 844, 980]) {
    expect(mobileNavSlots(width, 5)).toMatchObject({ slot: NAV_SLOT_MAX, rowWidth: 300 });
  }
  // Zero slots: zero row width.
  expect(mobileNavSlots(390, 0)).toMatchObject({ slot: NAV_SLOT_MAX, rowWidth: 0 });
});

test("the capsule stays a fixed 58pt / 50pt icon-only row across narrow, landscape, and enlarged-font viewports, with active pill on the selected slot", async () => {
  for (const [width, height] of [
    [288, 640],
    [320, 640],
    [390, 844],
    [844, 390],
  ]) {
    const { app, frames } = await openNav(width, height, { host: { params: { agents: 2 } } });
    const row = () => app.layout("id:mobile-nav-row")!;
    expect([row().width, row().height]).toEqual([240, 50]);
    expect(app.count("id:mobile-nav-row.expanded") + app.count("id:mobile-nav-row.compact")).toBe(0);
    for (let i = 0; i < SLOTS.length; i++) {
      expect(frames()[SLOTS[i]]).toEqual({ x: i * 60, y: 0, w: 60, h: 50 });
      expect(app.count(`id:${SLOTS[i]}-label.shown`) + app.count(`id:${SLOTS[i]}-label.folded`)).toBe(0);
    }
    // No visible caption text inside the navigation strip.
    for (const label of ["Topics", "Jobs", "More", "Agent 0"]) {
      expect(app.count(`id:mobile-bottom-nav >> text:${label}`)).toBe(0);
    }
    // Enlarging text to level 5 must not grow the row or any slot.
    await app.press("id:font-largest");
    await app.wait(50);
    expect([row().width, row().height]).toEqual([240, 50]);
    for (let i = 0; i < SLOTS.length; i++) {
      expect(frames()[SLOTS[i]]).toEqual({ x: i * 60, y: 0, w: 60, h: 50 });
    }

    // Pressing More highlights the 3rd slot (x = 120) and opens the More sheet with full text labels;
    // pressing Agent moves the highlight to the 4th slot (x = 180) and opens the Agent sheet.
    await app.press("id:mobile-nav-more");
    await app.waitFor("id:mobile-more-sheet");
    await app.waitUntil(() => frames().highlight?.x === 120);
    expect(frames().highlight).toEqual({ x: 120, y: 0, w: 60, h: 50 });
    for (const text of ["Contacts", "Memories", "Usage", "Settings"]) {
      expect(app.shows(`id:mobile-more-sheet >> text:${text}`)).toBe(true);
    }

    await app.press("id:mobile-nav-agent");
    await app.waitFor("id:mobile-agents-sheet");
    await app.waitFor("id:mobile-more-sheet", { state: "gone" });
    await app.waitUntil(() => frames().highlight?.x === 180);
    expect(frames().highlight).toEqual({ x: 180, y: 0, w: 60, h: 50 });
    expect(app.shows("id:mobile-agents-sheet >> text:Agent 0")).toBe(true);
    expect(app.shows("id:mobile-agents-sheet >> text:Agent 1")).toBe(true);
    await app.dispose();
  }
});

test("slots keep accessible labels and tooltips while page scrolling leaves the capsule at 58pt / 50pt in standard and enlarged fonts", async () => {
  const now = new Date().toISOString();
  const topics = Array.from({ length: 40 }, (_, i) => ({ id: `topic-${i + 1}`, title: `Topic ${i + 1}`, created_at: now, updated_at: now }));
  for (const fontSize of ["2", "5"]) {
    const { app } = await openConsole({
      location: "/e/default/chat",
      width: 390,
      height: 844,
      kv: { "mistermorph.fontSize": fontSize },
      api: {
        "GET /proxy:/topics": { body: { items: topics } },
        "GET /proxy:/tasks": { body: { items: [] } },
        "GET /proxy:/todo/tasks": { body: { items: [] } },
      },
    });
    await app.waitFor("id:chat-topic-topic-1");
    await app.waitFor("id:mobile-nav-row");

    // Accessible labels on every slot, and no drawn caption text inside the strip.
    expect(app.accessibility("id:mobile-nav-chat")).toMatchObject({ role: "button", label: "Topics", selected: true });
    expect(app.accessibility("id:mobile-nav-todo")).toMatchObject({ role: "button", label: "Jobs", selected: false });
    expect(app.accessibility("id:mobile-nav-more")).toMatchObject({ role: "button", label: "More", selected: false });
    expect(app.accessibility("id:mobile-nav-agent")?.label).toMatch(/^Agent: /);
    for (const label of ["Topics", "Jobs", "More"]) {
      expect(app.count(`id:mobile-bottom-nav >> text:${label}`)).toBe(0);
    }

    const capsuleId = app.count("id:mobile-nav-capsule.glass") > 0 ? "id:mobile-nav-capsule.glass" : "id:mobile-nav-capsule";
    const beforeRow = app.layout("id:mobile-nav-row")!;
    const beforeCapsule = app.layout(capsuleId)!;
    expect([beforeRow.width, beforeRow.height]).toEqual([240, 50]);
    expect(Math.round(beforeCapsule.height)).toBe(59);

    // Scrolling down and back up never changes the row or capsule dimensions.
    await app.scroll("id:chat-topic-list", 320);
    await app.wait(80);
    expect(app.layout("id:mobile-nav-row")).toMatchObject({ width: 240, height: 50 });
    expect(app.layout(capsuleId)).toMatchObject({ width: beforeCapsule.width, height: beforeCapsule.height });
    await app.scroll("id:chat-topic-list", -320);
    await app.wait(80);
    expect(app.layout("id:mobile-nav-row")).toMatchObject({ width: 240, height: 50 });

    // Hovering a slot reveals its tooltip label.
    await app.hover("id:mobile-nav-todo");
    await app.waitFor("text:Jobs");
    await app.dispose();
  }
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
  await app.dispose();
});
