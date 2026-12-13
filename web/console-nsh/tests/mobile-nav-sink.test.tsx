// On a phone, Solo's conversation keeps the bottom navigation but sinks it: the navigation's one panel
// goes down until its slots are out of the window and grows a top that stays at the foot of the page,
// with a handle. A press on it brings the navigation back, with a handle above it that sends it down
// again. Any other open topic hides the navigation as before. No line under the composer, nor one in
// the panel, says the agent can make mistakes, and the room it took is the page's (FT293). How it
// moves (after the page switch, as one panel, turned round part-way): tests/mobile-nav-morph.test.tsx.
import { expect, test } from "nsh/test";
import { openConsole, type ApiHandler, type ApiRequest } from "./harness";
import { MOBILE_NAV_HANDLE_HEIGHT, MOBILE_NAV_PEEK_HEIGHT, MOBILE_NAV_SINK_TRAVEL } from "../components/frame/mobileBar";

const T0 = new Date(Date.now() - 60_000).toISOString();
const TOPICS = [
  { id: "topic-1", title: "Trip plans", created_at: T0, updated_at: T0 },
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T0 },
];
const done = (id: string, topicID: string) => ({
  id,
  task: `ask ${id}`,
  topic_id: topicID,
  status: "done",
  created_at: T0,
  started_at: T0,
  finished_at: T0,
  result: { final: { output: `Answer ${id}.` } },
});
const API: Record<string, ApiHandler> = {
  "GET /proxy:/topics": { body: { items: TOPICS } },
  "GET /proxy:/tasks": (request: ApiRequest) => ({ body: { items: [done("t1", (request.uri || "").includes("topic_id=_solo") ? "_solo" : "topic-1")] } }),
};
const PHONE = { width: 390, height: 844, api: API };
const NOTE = "can make mistakes";
type App = Awaited<ReturnType<typeof openConsole>>["app"];
const noteShown = (app: App) => app.texts().some((text) => text.includes(NOTE));
/** How far the composer's frame (glass on an iPhone) ends above the window's foot. */
const composerAbove = (app: App, height: number) => {
  const at = app.layout(app.count("id:chat-composer-frame.glass") > 0 ? "id:chat-composer-frame.glass" : "id:chat-composer-frame")!;
  return height - at.y - at.height;
};
/** The composer's own padding under its frame. */
const UNDER_FRAME = 10;

test("the room at the foot of the page is the sunk panel's while the navigation is sunk", () => {
  expect(MOBILE_NAV_PEEK_HEIGHT).toBe(24);
  // The navigation's own room (64 + 8 + 12) and its handle, less the strip.
  expect(MOBILE_NAV_SINK_TRAVEL).toBe(64 + 8 + 12 + MOBILE_NAV_HANDLE_HEIGHT - MOBILE_NAV_PEEK_HEIGHT);
});

test("Solo opened on a phone: the navigation is there but sunk, and its panel shows its handle alone", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/_solo" });
  await app.waitFor("id:mobile-nav-peek-button");
  expect(app.count("id:mobile-bottom-nav")).toBe(1);
  expect(app.shows("id:mobile-nav-peek-handle")).toBe(true);
  expect(app.enabled("id:mobile-nav-peek-button")).toBe(true);
  // Sunk, its handle takes no presses: only the panel does.
  expect(app.enabled("id:mobile-nav-handle")).toBe(false);
  await app.waitFor("text:Answer t1.");
  expect(noteShown(app)).toBe(false);
  // The composer keeps clear of the panel, and of nothing more.
  expect(composerAbove(app, PHONE.height)).toBe(MOBILE_NAV_PEEK_HEIGHT + UNDER_FRAME);
  // All of the panel in the window takes the press, its handle in the middle.
  const button = app.layout("id:mobile-nav-peek-button")!;
  const handle = app.layout("id:mobile-nav-peek-handle")!;
  expect(button.height).toBe(MOBILE_NAV_PEEK_HEIGHT);
  expect(Math.abs(button.y + button.height - PHONE.height)).toBeLessThanOrEqual(1);
  expect(handle.y + handle.height / 2).toBe(button.y + button.height / 2);
});

test("the sunk panel has no text to grow with the font: at the largest size it takes the same room", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/_solo", kv: { "mistermorph.fontSize": "5" } });
  await app.waitFor("id:mobile-nav-peek-button");
  await app.waitFor("text:Answer t1.");
  expect(app.layout("id:mobile-nav-peek-button")!.height).toBe(MOBILE_NAV_PEEK_HEIGHT);
  expect(composerAbove(app, PHONE.height)).toBe(MOBILE_NAV_PEEK_HEIGHT + UNDER_FRAME);
});

test("a press on the panel brings the navigation back, and its handle sends it down again", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/_solo" });
  await app.waitFor("id:mobile-nav-peek-button");
  await app.press("id:mobile-nav-peek-button");
  await app.waitUntil(() => app.enabled("id:mobile-nav-handle"));
  expect(app.shows("id:mobile-nav-peek-button")).toBe(false);
  // Up, it is the navigation as on every page: its tabs take presses.
  expect(app.shows("id:mobile-nav-todo")).toBe(true);
  await app.press("id:mobile-nav-handle");
  await app.waitUntil(() => app.enabled("id:mobile-nav-peek-button"));
  expect(app.enabled("id:mobile-nav-handle")).toBe(false);
});

test("brought back up, the navigation goes to another page, which has it as always", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/_solo" });
  await app.waitFor("id:mobile-nav-peek-button");
  await app.press("id:mobile-nav-peek-button");
  await app.waitUntil(() => app.enabled("id:mobile-nav-handle"));
  await app.press("id:mobile-nav-more");
  await app.press("id:mobile-more-contacts");
  await app.waitFor("id:mobile-nav-handle", { state: "gone" });
  expect(app.count("id:mobile-bottom-nav")).toBe(1);
  expect(app.shows("id:mobile-nav-peek-button")).toBe(false);
});

test("another open topic hides the navigation as before, and has no note under its composer", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/topic-1" });
  await app.waitFor("text:Answer t1.");
  expect(app.count("id:mobile-bottom-nav")).toBe(0);
  expect(app.count("id:mobile-nav-peek")).toBe(0);
  expect(noteShown(app)).toBe(false);
  expect(composerAbove(app, PHONE.height)).toBe(UNDER_FRAME);
});

// The home indicator lies over the foot of the page (an iPhone, a phone's browser with the page on
// its whole screen): the composer ends above it, whatever stands at the foot. On Android the page's
// column ends above the system's bar (tests/chat-new-topic-nav.test.tsx).
for (const [name, platform] of [["an iPhone", "ios"], ["a phone's browser", undefined]] as const) {
  test(`over the home indicator of ${name} the composer keeps clear of it, in Solo, in an open topic and at a first send that failed`, async () => {
    const BOTTOM = 34;
    const open = (location: string) =>
      openConsole({
        ...PHONE,
        api: { ...API, "POST /proxy:/tasks": { status: 500, body: { error: "queue full" } } },
        platform,
        safeArea: { top: 47, right: 0, bottom: BOTTOM, left: 0 },
        location,
      });
    const solo = (await open("/e/default/chat/_solo")).app;
    await solo.waitFor("text:Answer t1.");
    await solo.waitFor("id:mobile-nav-peek-button");
    expect(composerAbove(solo, PHONE.height)).toBe(BOTTOM + MOBILE_NAV_PEEK_HEIGHT + UNDER_FRAME);
    // The panel's tap area reaches through the indicator's room.
    expect(solo.layout("id:mobile-nav-peek-button")!.height).toBe(BOTTOM + MOBILE_NAV_PEEK_HEIGHT);
    const topic = (await open("/e/default/chat/topic-1")).app;
    await topic.waitFor("text:Answer t1.");
    expect(topic.count("id:mobile-bottom-nav")).toBe(0);
    expect(composerAbove(topic, PHONE.height)).toBe(BOTTOM + UNDER_FRAME);
    // A new topic is no topic yet when its first message fails: its composer is at the foot too.
    const first = (await open("/e/default/chat")).app;
    await first.waitFor("id:chat-topic-new-fab");
    await first.press("id:chat-topic-new-fab");
    await first.waitFor("id:chat-placeholder");
    await first.type("id:chat-composer-input", "Plan a trip");
    await first.press("id:chat-composer-send");
    await first.waitFor("text:queue full >> nth=0");
    expect(first.count("id:mobile-bottom-nav")).toBe(0);
    await first.waitUntil(() => composerAbove(first, PHONE.height) === BOTTOM + UNDER_FRAME);
  });
}

test("on a desktop Solo has no panel, and no note under its composer", async () => {
  const { app } = await openConsole({ api: API, location: "/e/default/chat/_solo" });
  await app.waitFor("text:Answer t1.");
  expect(app.count("id:mobile-nav-peek")).toBe(0);
  expect(noteShown(app)).toBe(false);
});
