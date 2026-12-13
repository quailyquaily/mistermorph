// On a phone, Solo's conversation keeps the bottom navigation but sinks it: the navigation's one panel
// goes down until its slots are out of the window and grows a top that stays at the foot of the page,
// with a handle and the note the composer otherwise shows. A press on it brings the navigation back,
// with a handle above it that sends it down again. Any other open topic hides the navigation as
// before. How it moves (after the page switch, as one panel, turned round part-way):
// tests/mobile-nav-morph.test.tsx.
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
const NOTE = "can make mistakes. Check important info.";
type App = Awaited<ReturnType<typeof openConsole>>["app"];
const noteShown = (app: App) => app.shows("id:mobile-nav-peek-note") && app.texts().some((text) => text.includes(NOTE));

test("the room at the foot of the page is the sunk panel's while the navigation is sunk", () => {
  expect(MOBILE_NAV_PEEK_HEIGHT).toBe(40);
  // The navigation's own room (64 + 8 + 12) and its handle, less the strip.
  expect(MOBILE_NAV_SINK_TRAVEL).toBe(64 + 8 + 12 + MOBILE_NAV_HANDLE_HEIGHT - MOBILE_NAV_PEEK_HEIGHT);
});

test("Solo opened on a phone: the navigation is there but sunk, and its panel carries the composer's note", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/_solo" });
  await app.waitFor("id:mobile-nav-peek-button");
  expect(app.count("id:mobile-bottom-nav")).toBe(1);
  await app.waitUntil(() => noteShown(app));
  expect(app.enabled("id:mobile-nav-peek-button")).toBe(true);
  // Sunk, its handle takes no presses: only the panel does.
  expect(app.enabled("id:mobile-nav-handle")).toBe(false);
  // The note is said once: the composer leaves its own line out.
  expect(app.texts().filter((text) => text.includes(NOTE))).toHaveLength(1);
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

test("another open topic hides the navigation as before, and keeps the composer's own note", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/topic-1" });
  await app.waitFor("text:Answer t1.");
  expect(app.count("id:mobile-bottom-nav")).toBe(0);
  expect(app.count("id:mobile-nav-peek")).toBe(0);
  expect(app.texts().filter((text) => text.includes(NOTE))).toHaveLength(1);
});

test("on a desktop Solo has no panel, and the composer keeps its note", async () => {
  const { app } = await openConsole({ api: API, location: "/e/default/chat/_solo" });
  await app.waitFor("text:Answer t1.");
  expect(app.count("id:mobile-nav-peek")).toBe(0);
  expect(app.texts().filter((text) => text.includes(NOTE))).toHaveLength(1);
});
