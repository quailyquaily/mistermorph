// The heads of the Topics list, Contacts, Settings and Usage as glass (components/frame/glassBar.tsx),
// on the real pages, on a phone and a desktop: where the window draws glass each page's scroller is
// pulled up under its head by exactly the head's height and its content starts with that much room,
// so the list runs on behind the head and its first row lies where it lay without glass. Where the
// window draws none (no `backdrop-filter`, "reduce transparency", Android before 12, the desktop
// app: tests/glass-surfaces.test.tsx has the policy) the scroller starts at the head's foot, as it
// always did. Headless nsh has no frame or style query: each scroller's content start is reported
// by its `BarRoom` (tests/barRoomConsole.tsx, `barRooms(app)`), with glass the room itself, without
// a mark of no height in its place. The look of the glass (tint, blur) is tests/glass-surfaces.test.tsx.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = { body: { items: Array.from({ length: 40 }, (_, i) => ({ id: `topic-${i + 1}`, title: `Topic ${i + 1}`, tags: ["food"], created_at: NOW, updated_at: NOW })) } };
const CONTACTS = {
  body: {
    items: Array.from({ length: 40 }, (_, i) => ({ contact_id: `tg:${1000 + i}`, nickname: `Person ${i + 1}`, kind: "human", channel: "telegram", tg_username: `person${i + 1}`, status: "active" })),
  },
};
const USAGE = { body: { summary: { requests: 3, input_tokens: 2000, total_cost: 2, cost_currency: "USD" }, models: [], days: [] } };
const API = { "GET /proxy:/topics": TOPICS, "GET /proxy:/contacts/list": CONTACTS, "GET /proxy:/stats/llm/usage": USAGE };
const DESKTOP = { width: 1280, height: 800 };
type Form = "phone" | "desktop";
const PAGES = ["topics", "contacts", "settings", "stats"] as const;
type PageName = (typeof PAGES)[number];
/** What shows once each page's list is there. */
const READY: Record<PageName, string> = { topics: "id:chat-topic-topic-40", contacts: "Person 1", settings: "id:settings-search", stats: "id:stats-hero" };

async function goTo(app: App, form: Form, page: PageName, ready: string = READY[page]) {
  if (page !== "topics") {
    if (form === "desktop") await app.press(`id:nav-${page}`);
    else {
      await app.press("id:mobile-nav-more");
      await app.press(`id:mobile-more-${page}`);
    }
  }
  await app.waitFor(ready);
}

test("desktop, glass: the heads' controls work over a scrolled list", async () => {
  const { app } = await openConsole({ ...DESKTOP, glass: true, barRooms: true, location: "/e/default/chat", api: API });
  // Topics: scrolled, the rows pass under the head; its view toggle and New still take presses.
  await app.waitFor(READY.topics);
  await app.scroll("id:chat-topic-list", 400);
  await app.press("id:chat-topics-view-tags");
  await app.waitFor("id:chat-topic-group-tag:food");
  await app.press("id:chat-topics-view-tags");
  expect(app.shows("id:chat-topic-new")).toBe(true);
  // Contacts: the kind tabs in the head.
  await goTo(app, "desktop", "contacts");
  await app.scroll("id:contacts-list", 400);
  await app.press("id:contacts-tab-agent");
  await app.waitFor("id:contacts-tab-agent-selected");
  await app.waitFor("id:contacts-empty");
  await app.press("id:contacts-tab-human");
  await app.waitFor("Person 1");
  // Settings: the search under the head is part of the bar, and still takes text.
  await goTo(app, "desktop", "settings");
  await app.scroll("id:settings-index", 200);
  await app.type("id:settings-search", "zzzz-nothing");
  expect(app.value("id:settings-search")).toBe("zzzz-nothing");
  expect(app.count("id:bar-room-57")).toBe(0);
  // Usage: the page's bar keeps its title over the scrolled body.
  await goTo(app, "desktop", "stats");
  await app.scroll("id:stats-hero", 300);
  expect(app.shows("id:stats-page")).toBe(true);
  expect(app.count("id:bar-room-57")).toBe(1);
});
