// Back's last resort in the phone apps (FT204, lib/systemBack.ts `setRootBack`, lib/shell.ts): from
// a navigation page's own list that is not the chat page's, Back opens the chat page of the same
// agent (the topic list, or Solo's conversation in Solo mode) instead of leaving the app; on the
// chat page it is the system's, as before. A page's own Back (an open item, a section, a sheet)
// goes first, and the browser and the desktop have none of this.
import { expect, test } from "nsh/test";
import { LOCAL_REF, localEndpoint, MOBILE_LOCATION_KEY, openConsole, type ApiHandler, type ApiRequest } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const TOPICS = [
  { id: "topic-1", title: "Trip plans", created_at: T0, updated_at: T0 },
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T0 },
];
const EMPTY = { body: { items: [] } };
function api(topics: unknown[] = TOPICS, extra: Record<string, ApiHandler> = {}): Record<string, ApiHandler> {
  return {
    "GET /proxy:/topics": { body: { items: topics } },
    "GET /proxy:/tasks": EMPTY,
    "GET /proxy:/todo/tasks": EMPTY,
    ...extra,
  };
}
type App = Awaited<ReturnType<typeof openConsole>>["app"];
const location = (app: App) => String(app.storage()[MOBILE_LOCATION_KEY] || "");
/** Back with nothing in the app to take it: the system's own back, which leaves the app. */
async function expectSystemBack(app: App) {
  await expect(app.back()).rejects.toMatchObject({ code: "ERR_NSH_TEST_NO_BACK" });
}

const ROOTS = ["contacts", "todo", "memories", "skills", "stats", "settings"];

for (const root of ROOTS) {
  test(`Android, opened on ${root}: Back opens the chat page's topic list, and the next Back is the system's`, async () => {
    const { app } = await openConsole({ platform: "android", location: `/e/default/${root}`, api: api() });
    await app.waitFor("id:mobile-bottom-nav");
    await app.waitUntil(() => location(app) === `/e/default/${root}`);
    await app.back();
    await app.waitUntil(() => location(app) === "/e/default/chat");
    await app.waitFor("id:chat-topic-sidebar");
    // The list, not a topic: nothing was opened for the reader.
    expect(app.count("id:chat-back")).toBe(0);
    await expectSystemBack(app);
    expect(location(app)).toBe("/e/default/chat");
  });
}

test("Android, opened on Audit's old address: the Audit section of Settings; Back goes to its files, the sections, then the chat page", async () => {
  const { app } = await openConsole({
    platform: "android",
    location: "/e/default/audit",
    api: api(TOPICS, {
      "GET /proxy:/audit/files": { body: { default_file: "guard_audit.jsonl", items: [{ name: "guard_audit.jsonl" }] } },
      "GET /proxy:/audit/logs": { body: { exists: true, items: [] } },
    }),
  });
  await app.waitFor("id:audit-index");
  expect(location(app)).toBe("/e/default/settings/audit");
  // A section of Settings: its bar's Back, and no head of the index's own under it.
  expect(app.shows("id:settings-back")).toBe(true);
  expect(app.count("id:audit-index-head")).toBe(0);
  await app.press("id:audit-file-guard_audit.jsonl");
  await app.waitFor("id:audit-ledger-back");
  await app.back();
  await app.waitFor("id:audit-ledger-back", { state: "gone" });
  expect(app.shows("id:audit-index")).toBe(true);
  await app.back();
  await app.waitFor("id:settings-index");
  await app.waitFor("id:audit-index", { state: "gone" });
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/chat");
  await expectSystemBack(app);
});

test("Android, a wide window: the same from a navigation page that is not the chat page", async () => {
  const { app } = await openConsole({ platform: "android", width: 1280, height: 800, location: "/e/default/contacts", api: api() });
  await app.waitUntil(() => location(app) === "/e/default/contacts");
  await app.back();
  await app.waitUntil(() => location(app).startsWith("/e/default/chat"));
  await expectSystemBack(app);
});

test("Back does not walk back through the pages visited, and a topic read before is not where it goes", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/chat/topic-1", api: api() });
  await app.waitFor("id:chat-back");
  await app.back();
  await app.waitFor("id:chat-topic-sidebar");
  await app.press("id:mobile-nav-contacts");
  await app.waitUntil(() => location(app) === "/e/default/contacts");
  await app.press("id:mobile-nav-todo");
  await app.waitUntil(() => location(app) === "/e/default/todo");
  // One Back: the chat page's list, not Contacts, and not the topic remembered for this agent.
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/chat");
  await app.waitFor("id:chat-topic-sidebar");
  expect(app.count("id:chat-back")).toBe(0);
  await expectSystemBack(app);
});

test("pressed twice quickly, Back opens the chat page once and then is not the app's", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/memories", slowSlides: true, api: api() });
  await app.waitUntil(() => location(app) === "/e/default/memories");
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/chat");
  // Memories is still sliding out: Back is already the chat page's, which has none.
  await expectSystemBack(app);
  expect(location(app)).toBe("/e/default/chat");
});

test("in Solo mode Back opens Solo's conversation; on an agent without Solo, the topic list", async () => {
  const solo = await openConsole({ platform: "android", location: "/e/default/contacts", kv: { "mistermorph.chatMode": "solo" }, api: api() });
  await solo.app.waitUntil(() => location(solo.app) === "/e/default/contacts");
  await solo.app.back();
  await solo.app.waitUntil(() => location(solo.app) === "/e/default/chat/_solo");
  // Solo is the page itself in Solo mode: Back from it is the system's.
  await expectSystemBack(solo.app);
  expect(location(solo.app)).toBe("/e/default/chat/_solo");

  const without = await openConsole({
    platform: "android",
    location: "/e/default/contacts",
    kv: { "mistermorph.chatMode": "solo" },
    api: api(TOPICS.filter((topic) => topic.id !== "_solo")),
  });
  await without.app.waitUntil(() => location(without.app) === "/e/default/contacts");
  await without.app.back();
  await without.app.waitUntil(() => location(without.app) === "/e/default/chat");
  await without.app.waitFor("id:chat-topic-sidebar");
  await expectSystemBack(without.app);
});

test("Back stays with the agent the page is of", async () => {
  const REMOTE = "ep_remote";
  const { app } = await openConsole({
    platform: "android",
    location: `/e/${REMOTE}/contacts`,
    api: api(TOPICS, {
      "GET /endpoints": {
        body: { items: [localEndpoint(), localEndpoint({ endpoint_ref: REMOTE, name: "Remote", agent_name: "Remote", url: "https://remote.example", instance_id: "remote" })] },
      },
    }),
  });
  await app.waitUntil(() => location(app) === `/e/${REMOTE}/contacts`);
  await app.back();
  await app.waitUntil(() => location(app) === `/e/${REMOTE}/chat`);
  expect(LOCAL_REF).not.toBe(REMOTE);
  await expectSystemBack(app);
});

test("a page's own Back goes first: the skill store to Skills, then Skills to the chat page", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/skills/store", api: api() });
  await app.waitFor("id:store-back");
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/skills");
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/chat");
  await expectSystemBack(app);
});

test("an open sheet closes first, and the page under it stays", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/contacts", api: api() });
  await app.waitFor("id:mobile-bottom-nav");
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more");
  await app.back();
  await app.waitFor("id:mobile-more", { state: "gone" });
  expect(location(app)).toBe("/e/default/contacts");
  await app.back();
  await app.waitUntil(() => location(app) === "/e/default/chat");
});

test("the pages outside an agent's navigation take no Back of this kind", async () => {
  const { app } = await openConsole({ platform: "android", location: "/overview", api: api() });
  await app.waitUntil(() => location(app) === "/overview");
  await expectSystemBack(app);
  expect(location(app)).toBe("/overview");
});

test("in a browser, also a narrow one, nothing listens to Back on a navigation page", async () => {
  for (const width of [390, 1280]) {
    const { app } = await openConsole({ width, height: 844, location: "/e/default/contacts", api: api() });
    await app.waitUntil(() => app.host.calls().some((call) => call.name === "morph.history" && String((call.data as any)?.url || "").endsWith("/contacts")));
    await expectSystemBack(app);
  }
});

test("on the iPhone a drag that is not the edge swipe leaves a navigation page where it is", async () => {
  const { app } = await openConsole({ platform: "ios", location: "/e/default/contacts", api: api() });
  await app.waitFor("id:mobile-bottom-nav");
  await app.drag("id:mobile-bottom-nav", { x: 160 });
  await app.wait(400);
  expect(location(app)).toBe("/e/default/contacts");
});
