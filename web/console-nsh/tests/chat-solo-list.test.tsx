// Topics mode's list has no row for Solo (FT206): the mode menu beside the list's title is the
// way from Topics to Solo. Back to Topics it is the menu in Solo's bar on a phone; a wide window in
// Solo mode has no mode menu, and the mode is changed in Settings › General (`chooseChatMode` takes
// whichever way there is). Only the reserved topic `_solo` is left out, by its ID: a topic of
// the user's titled "Solo" is a topic as any other, and so are the threads Solo started. Solo itself
// stays known to the page, so the menu is there with no other topic in the list.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { THEMES } from "../lib/core/themes.js";
import { chooseChatMode, LOCAL_REF, localEndpoint, MOBILE_LOCATION_KEY, openConsole, type ApiHandler, type ApiRequest } from "./harness";

const NOW = Date.now();
const at = (minutesAgo: number) => new Date(NOW - minutesAgo * 60_000).toISOString();
function topic(id: string, title: string, minutesAgo: number, extra: Record<string, unknown> = {}) {
  return { id, title, created_at: at(minutesAgo), updated_at: at(minutesAgo), ...extra };
}
const SOLO = topic("_solo", "Solo", 1);
// Solo first, as the runtime puts it (consoleSoloTopics).
const TOPICS = [
  SOLO,
  topic("titled-solo", "Solo", 2),
  topic("thread-1", "Build report", 3, { started_from: "_solo" }),
  topic("pinned-1", "Trip plans", 4, { tags: ["pinned"] }),
  topic("tagged-1", "Solo recipes", 5, { tags: ["food"] }),
  topic("plain-1", "Garden", 6),
];
const ORDINARY = ["pinned-1", "titled-solo", "thread-1", "tagged-1", "plain-1"];
const done = (id: string, topicID: string, output: string) => ({
  id,
  task: `ask ${id}`,
  topic_id: topicID,
  status: "done",
  created_at: at(5),
  started_at: at(5),
  finished_at: at(5),
  result: { final: { output } },
});
const ANSWERS: Record<string, string> = { _solo: "Solo answers here.", "titled-solo": "An ordinary topic.", "thread-1": "Working in the thread.", "plain-1": "Plant in May." };
const tasks = (request: ApiRequest) => {
  const id = (request.uri || "").match(/topic_id=([^&]*)/)?.[1] || "";
  return { body: { items: ANSWERS[id] ? [done(`t-${id}`, id, ANSWERS[id])] : [] } };
};
const api = (topics: unknown[] | ApiHandler = TOPICS): Record<string, ApiHandler> => ({
  "GET /proxy:/topics": typeof topics === "function" ? topics : { body: { items: topics } },
  "GET /proxy:/tasks": tasks,
});

/** Solo's page has its mode menu on a phone (in its bar), and none on a wide window. */
function expectSoloMenu(app: App, phone: boolean) {
  expect(app.count("id:chat-mode-menu-trigger")).toBe(phone ? 1 : 0);
}

/** The list has these topics' rows, each once, and neither another of the tests' topics' nor Solo's. */
function expectRows(app: App, ids: string[]) {
  for (const id of [...ORDINARY, "older-1", "older-2", "_solo"]) {
    expect([id, app.count(`id:chat-topic-row-${id}`)]).toEqual([id, ids.includes(id) ? 1 : 0]);
  }
}
const location = (app: App) => String(app.storage()[MOBILE_LOCATION_KEY] || "");
const lastURL = (app: App) => String((app.host.calls().filter((call) => call.name === "morph.history").at(-1)?.data as any)?.url || "");

const SCREENS = [
  { name: "a 360-wide phone", width: 360, height: 780 },
  { name: "a 390-wide phone", width: 390, height: 844 },
  { name: "a wide desktop", width: 1440, height: 900 },
];

for (const { name, width, height } of SCREENS) {
  test(`${name}: the date and tag views list every topic but Solo, in their order`, async () => {
    const { app } = await openConsole({ width, height, location: "/e/default/chat", api: api() });
    await app.waitFor("id:chat-topic-row-plain-1");
    expectRows(app, ORDINARY);
    // The pinned group first, then the others newest first. ("Solo" is the title of one of them.)
    const order = ["PINNED", "Trip plans", "Build report", "Solo recipes", "Garden"];
    expect(app.texts().filter((text) => order.includes(text))).toEqual(order);
    expect(app.count("id:chat-topic-sidebar >> text:/^Solo$/")).toBe(1);
    expect(app.shows("id:chat-topic-row-titled-solo >> text:Solo")).toBe(true);
    await app.waitFor("id:chat-topic-from-solo-thread-1");

    await app.press("id:chat-topics-view-tags");
    await app.waitFor("id:chat-topic-group-tag:food");
    expectRows(app, ORDINARY);
    // The TODO items' list has none either.
    await app.press("id:chat-topics-view-cron");
    await app.waitFor("id:chat-topic-row-plain-1", { state: "gone" });
    expectRows(app, []);
    expect(app.count("id:chat-mode-menu-trigger")).toBe(1);
    await app.press("id:chat-topics-view-cron");
    await app.waitFor("id:chat-topic-row-plain-1");

    // The topic titled Solo opens as a topic, beside (or over) the list, in Topics mode.
    await app.press("id:chat-topic-titled-solo");
    await app.waitFor("text:An ordinary topic.");
    await app.waitUntil(() => lastURL(app) === "/e/default/chat/titled-solo");
  });
}

test("the agents' list has no row for Solo", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat",
    api: api([...TOPICS, topic("_agentlink_mm:other", "Other agent", 7)]),
  });
  await app.waitFor("id:chat-topics-view-agents");
  await app.press("id:chat-topics-view-agents");
  await app.waitFor("id:chat-topic-row-_agentlink_mm:other");
  expectRows(app, []);
});

test("a search finds topics by their titles, the one titled Solo among them, and never Solo itself", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", api: api() });
  await app.waitFor("id:chat-topic-row-plain-1");
  for (const view of ["date", "tags"]) {
    if (view === "tags") await app.press("id:chat-topics-view-tags");
    await app.type("id:chat-topics-search", "solo");
    await app.waitFor("id:chat-topic-row-plain-1", { state: "gone" });
    expectRows(app, ["titled-solo", "tagged-1"]);
    await app.press("id:chat-topics-search-clear");
    await app.waitFor("id:chat-topic-row-plain-1");
    expectRows(app, ORDINARY);
  }
});

test("older pages join the list once each, with Solo only on the first page or on the next one too", async () => {
  for (const again of [[], [SOLO]]) {
    const pages = (request: ApiRequest) => {
      if (request.uri?.includes("cursor=c2")) return { body: { items: [...again, topic("older-1", "Old notes", 3000)], next_cursor: "c3" } };
      if (request.uri?.includes("cursor=c3")) return { body: { items: [topic("older-2", "Older solo notes", 6000, { tags: ["food"] })], next_cursor: "" } };
      return { body: { items: TOPICS, next_cursor: "c2" } };
    };
    const { app } = await openConsole({ height: 1200, location: "/e/default/chat", api: api(pages) });
    await app.waitFor("id:chat-topics-load-older");
    expectRows(app, ORDINARY);
    await app.press("id:chat-topics-load-older");
    await app.waitFor("id:chat-topic-row-older-1");
    expectRows(app, [...ORDINARY, "older-1"]);
    await app.press("id:chat-topics-load-older");
    await app.waitFor("id:chat-topic-row-older-2");
    expectRows(app, [...ORDINARY, "older-1", "older-2"]);
    await app.waitFor("id:chat-topics-load-older", { state: "gone" });
    await app.press("id:chat-topics-view-tags");
    await app.waitFor("id:chat-topic-group-tag:food");
    expectRows(app, [...ORDINARY, "older-1", "older-2"]);
    // Solo is still the page's to open.
    await chooseChatMode(app, "solo");
    await app.waitFor("text:Solo answers here.");
  }
});

test("last time's list and the refreshed one have no row for Solo, and the mode menu is there with both", async () => {
  let shown: App | null = null;
  let asked = 0;
  const seen: { solo: number; menu: number; garden: boolean }[] = [];
  const answer: ApiHandler = async () => {
    asked += 1;
    if (!shown) return { body: { items: TOPICS } };
    // The screen while the runtime has not answered: the kept list.
    await new Promise((resolve) => setTimeout(resolve, 150));
    seen.push({ solo: shown.count("id:chat-topic-row-_solo"), menu: shown.count("id:chat-mode-menu-trigger"), garden: shown.texts().includes("Garden") });
    return { body: { items: [...TOPICS.slice(0, -1), topic("older-1", "New since", 0)] } };
  };
  const { app } = await openConsole({ platform: "android", location: "/e/default/chat", api: api(answer) });
  await app.waitFor("id:chat-topic-row-plain-1");
  expectRows(app, ORDINARY);
  expect(asked).toBe(1);
  await app.press("id:mobile-nav-todo");
  await app.waitFor("id:todo-heartbeat-item");
  await app.waitFor("id:chat-topic-row-plain-1", { state: "gone" });
  shown = app;
  await app.press("id:mobile-nav-chat");
  await app.waitFor("id:chat-topic-row-older-1");
  expect(seen).toEqual([{ solo: 0, menu: 1, garden: true }]);
  expectRows(app, [...ORDINARY.filter((id) => id !== "plain-1"), "older-1"]);
  // Kept with the list: Solo's conversation opens from here.
  await chooseChatMode(app, "solo");
  await app.waitFor("text:Solo answers here.");
});

test("the list of a closed app opens again without a row for Solo, and with the way to it", async () => {
  const first = await openConsole({ platform: "android", cacheFiles: true, location: "/e/default/chat", api: api() });
  await first.app.waitFor("id:chat-topic-row-plain-1");
  const files = () => Object.keys(first.app.storage()).filter((key) => key.startsWith("cachefs:") && !key.endsWith("index.json"));
  // The store takes the list a moment after it came.
  await first.app.waitUntil(() => files().some((key) => String(first.app.storage()[key]).includes("Build report")), { timeout: 10000 });
  const kept = Object.fromEntries(Object.entries(first.app.storage()).filter(([key]) => key.startsWith("cachefs:")));
  expect(JSON.stringify(kept).includes("_solo")).toBe(true);
  // The runtime does not answer: what shows is the kept list.
  const { app } = await openConsole({
    platform: "android",
    cacheFiles: true,
    kv: kept,
    location: "/e/default/chat",
    api: api(() => ({ status: 502, body: { error: "offline" } })),
  });
  await app.waitFor("id:chat-topic-row-plain-1");
  expectRows(app, ORDINARY);
  await chooseChatMode(app, "solo");
  await app.waitUntil(() => location(app) === "/e/default/chat/_solo");
});

for (const { name, width, height } of SCREENS) {
  const phone = width < 500;
  test(`${name}, Solo the only topic: the list is empty with the mode menu, which goes to Solo and back, again and again`, async () => {
    const { app } = await openConsole({ width, height, location: "/e/default/chat", api: api([SOLO]) });
    await app.waitFor("id:chat-topic-sidebar");
    await app.waitFor("id:chat-mode-menu-trigger");
    expectRows(app, []);
    for (let round = 0; round < 2; round += 1) {
      await chooseChatMode(app, "solo");
      await app.waitFor("text:Solo answers here.");
      await app.waitUntil(() => lastURL(app) === "/e/default/chat/_solo");
      expectSoloMenu(app, phone);
      await chooseChatMode(app, "topics");
      // On a phone Solo's conversation stays open over the list; a desktop comes back from Settings.
      if (phone) {
        await app.press("id:chat-back");
        await app.waitFor("id:chat-back", { state: "gone" });
      }
      await app.waitFor("id:chat-topics-title >> text:Topics");
      expectRows(app, []);
    }
    // A new topic is made from the empty list as from any.
    await app.press(phone ? "id:chat-topic-new-fab" : "id:chat-topic-new");
    await app.waitFor("text:New Topic");
  });

  test(`${name}: the mode menu goes between Solo and the topics, again and again, with the list as it was`, async () => {
    const { app } = await openConsole({ width, height, location: "/e/default/chat", api: api() });
    await app.waitFor("id:chat-topic-row-plain-1");
    for (let round = 0; round < 2; round += 1) {
      await chooseChatMode(app, "solo");
      await app.waitFor("text:Solo answers here.");
      expectSoloMenu(app, phone);
      await chooseChatMode(app, "topics");
      if (phone) {
        await app.press("id:chat-back");
        await app.waitFor("id:chat-back", { state: "gone" });
      }
      await app.waitFor("id:chat-topic-row-plain-1");
      expectRows(app, ORDINARY);
      expect(app.count("id:chat-mode-menu-trigger")).toBe(1);
      await app.press("id:chat-topic-plain-1");
      await app.waitFor("text:Plant in May.");
      if (phone) {
        await app.press("id:chat-back");
        await app.waitFor("id:chat-back", { state: "gone" });
      }
    }
  });
}

test("each saved mode opens as it was left: the topics without Solo, or Solo, on phones and desktops", async () => {
  for (const { width, height } of SCREENS) {
    const topics = await openConsole({ width, height, kv: { "mistermorph.chatMode": "topics" }, location: "/e/default/chat", api: api() });
    await topics.app.waitFor("id:chat-topic-row-plain-1");
    expectRows(topics.app, ORDINARY);
    const solo = await openConsole({ width, height, kv: { "mistermorph.chatMode": "solo" }, location: "/e/default/chat", api: api() });
    await solo.app.waitFor("text:Solo answers here.");
    expect(solo.app.count("id:chat-topic-row-_solo")).toBe(0);
    expectSoloMenu(solo.app, width < 500);
    // The page opened in Solo mode with no topic named: its list is what Topics mode shows.
    await chooseChatMode(solo.app, "topics");
    await solo.app.waitFor("id:chat-topic-row-plain-1");
    expectRows(solo.app, ORDINARY);
  }
});

const WORDS = [
  { lang: "en", topics: "Topics" },
  { lang: "zh", topics: "话题" },
  { lang: "ja", topics: "トピック" },
];
// One light theme and one dark.
const themes = THEMES as { id: string; scheme: string }[];
const SCHEMES = ["light", "dark"].map((scheme) => themes.find((theme) => theme.scheme === scheme)!.id);

for (const { lang, topics } of WORDS) {
  test(`${lang}: the mode menu's words, in a light and a dark theme, on a phone and a desktop`, async () => {
    for (const theme of SCHEMES) {
      for (const { width, height } of [SCREENS[0], SCREENS[2]]) {
        const { app } = await openConsole({ width, height, kv: { "quail-language": lang, "mistermorph.theme": theme }, location: "/e/default/chat", api: api([SOLO]) });
        await app.waitFor(`id:chat-topics-title >> text:${topics}`);
        expectRows(app, []);
        await chooseChatMode(app, "solo");
        await app.waitFor("text:Solo answers here.");
        expectSoloMenu(app, width < 500);
        // The same word names the choice in the phone's menu and in Settings.
        await chooseChatMode(app, "topics", topics);
        if (width < 500) await app.press("id:chat-back");
        await app.waitFor(`id:chat-topics-title >> text:${topics}`);
      }
    }
  });
}

test("another agent without Solo lists its own topics with no mode menu, and the first agent's list comes back", async () => {
  const REMOTE = "ep_remote";
  const remote = [topic("remote-1", "Remote notes", 2)];
  for (const mode of ["topics", "solo"]) {
    const { app } = await openConsole({
      kv: { "mistermorph.chatMode": mode },
      location: "/e/default/chat",
      api: api((request) => ({ body: { items: request.endpoint === REMOTE ? remote : TOPICS } })),
      endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: REMOTE, name: "Remote", agent_name: "Remote", url: "https://remote.example", instance_id: "remote" })],
    });
    const choose = async (ref: string) => {
      await app.press("id:agent-switcher-trigger");
      await app.waitFor("id:agent-switcher-list");
      await app.press(`id:agent-switcher-option-${ref}`);
      await app.waitFor("id:agent-switcher-list", { state: "gone" });
    };
    if (mode === "solo") await app.waitFor("text:Solo answers here.");
    else await app.waitFor("id:chat-topic-row-plain-1");
    await choose(REMOTE);
    await app.waitFor("id:chat-topic-row-remote-1");
    expectRows(app, []);
    expect(app.count("id:chat-mode-menu-trigger")).toBe(0);
    expect(app.shows("text:Solo answers here.")).toBe(false);
    await choose(LOCAL_REF);
    await app.waitFor("id:chat-topic-row-remote-1", { state: "gone" });
    if (mode === "solo") {
      await app.waitFor("text:Solo answers here.");
      // A wide window in Solo mode: no menu, the mode is changed in Settings.
      expectSoloMenu(app, false);
      await chooseChatMode(app, "topics");
    }
    await app.waitFor("id:chat-topic-row-plain-1");
    expectRows(app, ORDINARY);
    expect(app.count("id:chat-mode-menu-trigger")).toBe(1);
  }
});
