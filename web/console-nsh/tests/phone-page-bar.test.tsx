// The phone's page bar as floating islands (components/frame/phoneBar.tsx,
// design/floating-page-bar.md), on the real pages: a topic an avatar works on has an island with
// its picture, its title and what the avatar does; a topic without one, and a Settings subpage,
// have their title plain; Solo's island is the mode menu's trigger. The island form's fade covers
// the row's top gap only; the plain form's runs the full width to the row's foot and is gone 24pt
// below it. The row's room (its 8pt top gap
// and its 44pt islands) starts the page's scroller with glass and without, since the islands float
// either way; a wide window keeps the 57pt bar, and a phone's top-level pages their own heads.
// Headless nsh reads no styles: the glass is told by the islands' test ids, the sizes by the
// module's numbers and the back circle's frame (tests/mobile-back-button.test.tsx); the look is
// checked in Chrome.
import { expect, test } from "nsh/test";
import { barRooms, openConsole, type ApiHandler, type ApiRequest } from "./harness";
import { ISLAND_IMAGE, ISLAND_IMAGE_INSET, islandClass, islandStyle, PHONE_BAR_GAP, PHONE_BAR_ISLAND, PHONE_BAR_PLAIN_FADE, PHONE_BAR_SIDE, PHONE_BAR_TOP } from "../components/frame/phoneBar";
import { toolbarPillWidth, TOOLBAR_PILL_HEIGHT } from "../components/shared/ToolbarPill";
import { GLASS_BLUR, GLASS_TINT, glassFill } from "../lib/glassPolicy";

const PHONE = { width: 390, height: 844 };
const ROOM = PHONE_BAR_TOP + PHONE_BAR_ISLAND;
// Today at 21:36, local time: the island says the time on a 24-hour clock.
const at = (hours: number, minutes: number) => {
  const date = new Date();
  date.setHours(hours, minutes, 0, 0);
  return date.toISOString();
};
const EARLY = at(0, 1);
const AVATAR = { name_set: "scientists", name_index: 0, profile_image_index: 2 };
const TOPICS = [
  { id: "topic-avatar", title: "Quarterly report", created_at: EARLY, updated_at: at(0, 7), avatar: AVATAR },
  { id: "topic-plain", title: "Trip plans", created_at: EARLY, updated_at: EARLY },
  { id: "thread-1", title: "Build report", created_at: EARLY, updated_at: EARLY, started_from: "_solo", avatar: { ...AVATAR, name_index: 3 } },
  { id: "_solo", title: "Solo", created_at: EARLY, updated_at: EARLY },
];
const done = (id: string, topicID: string) => ({
  id,
  task: `ask ${id}`,
  topic_id: topicID,
  status: "done",
  created_at: EARLY,
  started_at: EARLY,
  finished_at: EARLY,
  result: { final: { output: `Answer in ${topicID}.` } },
});
function runtime(activity: unknown[] = []): Record<string, ApiHandler> {
  return {
    "GET /proxy:/topics": { body: { items: TOPICS } },
    "GET /proxy:/topics/activity": { body: { topics: activity } },
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const topic = /topic_id=([^&]+)/.exec(request.uri || "")?.[1] || "topic-plain";
      return { body: { items: [done(`t-${topic}`, topic)] } };
    },
  };
}
const SOLO = { "mistermorph.chatMode": "solo" };

test("the row's numbers are the design's", () => {
  expect([PHONE_BAR_ISLAND, PHONE_BAR_SIDE, PHONE_BAR_TOP, PHONE_BAR_GAP]).toEqual([44, 12, 8, 8]);
  // The plain form's fade is gone 24pt below the row's foot: 76pt from the row's top.
  expect(PHONE_BAR_PLAIN_FADE).toBe(24);
  expect(ROOM + PHONE_BAR_PLAIN_FADE).toBe(76);
  expect([ISLAND_IMAGE, ISLAND_IMAGE_INSET]).toEqual([36, 3]);
  // The picture is concentric with the island's end.
  expect(ISLAND_IMAGE + 2 * ISLAND_IMAGE_INSET + 2).toBe(PHONE_BAR_ISLAND);
  // The pill is an island as it is: 44pt tall, a circle for one item, 84pt for two.
  expect(TOOLBAR_PILL_HEIGHT).toBe(PHONE_BAR_ISLAND);
  expect([toolbarPillWidth(1), toolbarPillWidth(2)]).toEqual([44, 84]);
  // The islands' glass is the bottom navigation's capsule's: card at 78% over a 20pt blur, solid card without.
  expect([GLASS_TINT, GLASS_BLUR]).toEqual([78, 20]);
  expect(glassFill("nav", true)).toBe("bg-card/78");
  expect(glassFill("nav", false)).toBe("bg-card");
  // A wide window's flat pill (`glass={false}`, used for Solo's top-left mode pill and the toolbar pill):
  // solid card, no glass and no drop shadow.
  expect(islandClass(false)).toBe("rounded-full border border-line-faint bg-card");
  expect(islandStyle(false)).toEqual({});
});

test("a topic an avatar works on: an island with its picture, its title and when the avatar was last active", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/topic-avatar", api: runtime() });
  await app.waitFor("id:chat-bar-island");
  expect(app.shows("id:chat-bar >> id:chat-back")).toBe(true);
  expect(app.shows("id:chat-bar-island >> text:Quarterly report")).toBe(true);
  // The avatar's name (the first of its set) and its state, on a 24-hour clock.
  expect(app.shows("id:chat-bar-island >> text:Einstein · last active 00:07")).toBe(true);
  expect(app.count("id:chat-bar-island >> id:chat-bar-island-image")).toBe(1);
  expect(app.count("id:chat-bar-island-image >> id:chat-bar-avatar.paper")).toBe(1);
  // No plain title beside the island, and no slot at its end: the workspace's toggle is the pill.
  expect(app.count("id:phone-bar-title")).toBe(0);
  expect(app.count("id:chat-bar-pill >> id:chat-workspace-toggle")).toBe(1);
  // The island form's fade covers the row's top gap only, gone at the islands' top: the glass has the page to blur.
  expect(app.count(`id:chat-bar >> id:phone-bar-fade.island-${PHONE_BAR_TOP}`)).toBe(1);
  expect(app.count(`id:chat-bar >> id:phone-bar-fade.plain-${ROOM + PHONE_BAR_PLAIN_FADE}`)).toBe(0);
  // The island is not a button: pressing it opens nothing and leaves the topic open.
  expect(app.count("id:chat-bar-island >> role:button")).toBe(0);
  // The history starts under the row's room; no 57pt bar is left.
  expect(app.count("id:bar-room-57")).toBe(0);
  // Back goes to the topic list, which keeps its head: the large title at the left and no row.
  await app.press("id:chat-back");
  await app.waitFor("id:chat-topics-title");
  await app.waitUntil(() => app.count("id:chat-bar") === 0);
  expect(app.count("id:phone-bar-row")).toBe(0);
});

test("while the topic runs the island says its avatar is working", async () => {
  const { app } = await openConsole({
    ...PHONE,
    location: "/e/default/chat/topic-avatar",
    api: runtime([{ id: "topic-avatar", status: "running", running: 1 }]),
  });
  await app.waitFor("id:chat-bar-island");
  await app.waitFor("id:chat-bar-island >> text:Einstein · working");
});

test("a topic without an avatar: its title plain and centred, between the back circle and the pill", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/topic-plain", api: runtime() });
  await app.waitFor("id:chat-bar >> id:phone-bar-title");
  expect(app.shows("id:chat-bar >> text:Trip plans")).toBe(true);
  expect(app.count("id:chat-bar-island")).toBe(0);
  expect(app.shows("id:chat-bar >> id:chat-back")).toBe(true);
  // The plain form's fade: the full width, down to the row's foot and gone 24pt below it (the
  // title has the page's colour behind its line, and no fade of its own).
  expect(app.count(`id:chat-bar >> id:phone-bar-fade.plain-${ROOM + PHONE_BAR_PLAIN_FADE}`)).toBe(1);
  expect(app.count("id:chat-bar >> id:phone-bar-fade.island-8")).toBe(0);
});

test("Solo: its icon in an island that opens the mode menu, and the pill with its two toggles", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("id:chat-mode-menu-trigger");
  expect(app.shows("id:chat-mode-menu-trigger >> id:chat-mode-menu-icon.PhUserCircle")).toBe(true);
  expect(app.count("id:chat-mode-menu-trigger >> text:/./")).toBe(0);
  // Solo is the page itself: no way back, and no empty slot before its island.
  expect(app.count("id:chat-back")).toBe(0);
  expect(app.count("id:chat-bar >> id:phone-bar-slot-start")).toBe(0);
  expect(app.count("id:phone-bar-title")).toBe(0);
  expect(app.count(`id:chat-bar >> id:phone-bar-fade.island-${PHONE_BAR_TOP}`)).toBe(1);
  for (const id of ["chat-solo-threads-button", "chat-workspace-toggle"]) expect(app.count(`id:chat-toolbar >> id:${id}`)).toBe(1);
  // The island is the menu's trigger.
  await app.press("id:chat-mode-menu-trigger");
  await app.waitFor("text:Topics");
  await app.press("text:Topics");
  await app.waitFor("id:chat-topics-title");
  expect(app.count("id:chat-bar")).toBe(0);
});

test("a thread of Solo's: the back circle to Solo and its avatar's island", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/thread-1", kv: SOLO, api: runtime() });
  await app.waitFor("id:chat-bar-island");
  expect(app.shows("id:chat-bar-island >> text:Build report")).toBe(true);
  expect(app.count("label:Back to Solo")).toBe(1);
  expect(app.count("id:chat-mode-menu-trigger")).toBe(0);
});

for (const glass of [false, true]) {
  test(`a Settings subpage (${glass ? "glass" : "no glass"}): the back circle and the title, and the section starts under the row's room`, async () => {
    const { app } = await openConsole({ ...PHONE, glass, barRooms: true, location: "/e/default/settings/general" });
    const rooms = barRooms(app);
    await app.waitFor("id:settings-back");
    await app.waitFor("id:phone-bar-title");
    expect(app.count("label:Settings")).toBeGreaterThanOrEqual(1);
    // The row's room, whether or not the window draws glass: the islands float either way.
    await app.waitUntil(() => rooms.all().some((frame) => frame.room === ROOM));
    const room = rooms.all().filter((frame) => frame.room === ROOM).at(-1)!;
    expect(Math.abs(room.h - ROOM)).toBeLessThan(0.5);
    expect(app.count(`id:bar-room-${ROOM}`)).toBe(1);
    expect(app.count("id:bar-room-57")).toBe(0);
    // The back circle lies on an island's ground: glass where the window draws it, else solid.
    expect(app.count("id:settings-back-island.glass")).toBe(glass ? 1 : 0);
    expect(app.count("id:settings-back-island")).toBe(glass ? 0 : 1);
    // The plain form's fade, to 24pt below the row's foot.
    expect(app.count(`id:phone-bar-fade.plain-${ROOM + PHONE_BAR_PLAIN_FADE}`)).toBe(1);
    // A side without a button keeps an empty slot, so the title does not move between levels.
    expect(app.count("id:phone-bar-slot-end")).toBe(1);
    // Back: the Settings list, a top-level page, with its own head and no row.
    await app.press("id:settings-back");
    await app.waitFor("id:settings-search");
    await app.waitUntil(() => app.count("id:phone-bar-row") === 0);
  });
}

test("a wide window keeps the 57pt bar: no islands, no row", async () => {
  const { app } = await openConsole({ width: 1280, height: 800, glass: true, location: "/e/default/chat/topic-avatar", api: runtime() });
  await app.waitFor("id:chat-topic-topic-avatar");
  await app.waitFor("id:chat-composer-input");
  for (const id of ["phone-bar", "chat-bar", "phone-bar-row", "chat-bar-island", "phone-bar-title", `bar-room-${ROOM}`]) expect(app.count(`id:${id}`)).toBe(0);
  // The Topics column's list still runs on under its 57pt head.
  expect(app.count("id:bar-room-57")).toBe(1);
});
