// Solo mode (lib/stores/chatModeStore.js): the chat page is Solo's conversation and the work threads
// it started, and Topics mode is the topic list as it always was; one or the other, chosen on this
// device. In Solo mode the navigation's item is named Solo, the page opens on Solo, the list holds
// only Solo's threads (at the conversation's right, then at its left once one is open), and on a
// phone Solo is the page itself, with its threads in a list over it.
import { expect, test } from "nsh/test";
import { openConsole, type ApiHandler, type ApiRequest } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const TOPICS = [
  { id: "topic-1", title: "Trip plans", created_at: T0, updated_at: T0 },
  { id: "thread-1", title: "Build report", created_at: T0, updated_at: T0, started_from: "_solo" },
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T0 },
];
const done = (id: string, topicID: string, output: string) => ({
  id,
  task: `ask ${id}`,
  topic_id: topicID,
  status: "done",
  created_at: T0,
  started_at: T0,
  finished_at: T0,
  result: { final: { output } },
});
function runtime(topics: unknown[] = TOPICS): Record<string, ApiHandler> {
  return {
    "GET /proxy:/topics": { body: { items: topics } },
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const uri = request.uri || "";
      if (uri.includes("topic_id=_solo")) return { body: { items: [done("s1", "_solo", "Solo answers here.")] } };
      if (uri.includes("topic_id=thread-1")) return { body: { items: [done("t1", "thread-1", "Working in the thread.")] } };
      return { body: { items: [done("p1", "topic-1", "Try Lisbon.")] } };
    },
    "GET /proxy:/todo/tasks": { body: { tasks: [] } },
  };
}
const SOLO = { "mistermorph.chatMode": "solo" };
const PHONE = { width: 390, height: 844 };
type App = Awaited<ReturnType<typeof openConsole>>["app"];
/** What the app kept as this device's chat mode, in order. */
const kept = (app: App) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.chatMode")
    .map((call) => String((call.data as any)?.value));
const lastLocation = (app: App) => {
  const writes = app.host.calls().filter((call) => call.name === "morph.history");
  return String((writes.at(-1)?.data as any)?.url || "");
};

test("Topics mode is the default: the list of topics, without a row for Solo", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", api: runtime() });
  await app.waitFor("id:chat-topic-sidebar");
  expect(app.shows("id:chat-topics-title >> text:Topics")).toBe(true);
  expect(app.shows("id:chat-topic-sidebar >> text:Trip plans")).toBe(true);
  expect(app.shows("id:chat-topic-sidebar >> text:Build report")).toBe(true);
  expect(app.count("id:chat-topic-row-_solo")).toBe(0);
  expect(app.shows("id:nav-chat >> text:Topics")).toBe(true);
});

test("Solo mode on a desktop: the page opens on Solo, the navigation says Solo, and the list holds its threads only", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("text:Solo answers here.");
  expect(lastLocation(app).endsWith("/chat/_solo")).toBe(true);
  expect(app.shows("id:nav-chat >> text:Solo")).toBe(true);
  expect(app.shows("id:chat-topics-title >> text:Work threads")).toBe(true);
  expect(app.shows("id:chat-topic-sidebar >> text:Build report")).toBe(true);
  // Nothing else of the topic list: not the other topics, not Solo as a row.
  expect(app.shows("id:chat-topic-sidebar >> text:Trip plans")).toBe(false);
  expect(app.count("id:chat-topic-row-_solo")).toBe(0);
  // On Solo itself there is nowhere to go back to.
  expect(app.count("id:chat-solo-back")).toBe(0);
});

test("a thread opened from the list shows with the way back to Solo beside the list's title", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("text:Solo answers here.");
  await app.press("id:chat-topic-sidebar >> text:Build report");
  await app.waitFor("text:Working in the thread.");
  expect(lastLocation(app).endsWith("/chat/thread-1")).toBe(true);
  await app.waitFor("id:chat-solo-back");
  // The list stays, with the same threads.
  expect(app.shows("id:chat-topic-sidebar >> text:Build report")).toBe(true);
  await app.press("id:chat-solo-back");
  await app.waitFor("text:Solo answers here.");
  await app.waitFor("id:chat-solo-back", { state: "gone" });
});

test("a topic outside Solo's threads is not on the Solo page: its address opens Solo", async () => {
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", kv: SOLO, api: runtime() });
  await app.waitFor("text:Solo answers here.");
  expect(lastLocation(app).endsWith("/chat/_solo")).toBe(true);
});

test("a runtime without Solo stays on topics, whatever this device chose", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime(TOPICS.filter((topic) => topic.id !== "_solo")) });
  await app.waitFor("id:chat-topic-sidebar");
  expect(app.shows("id:chat-topics-title >> text:Topics")).toBe(true);
  expect(app.shows("id:chat-topic-sidebar >> text:Trip plans")).toBe(true);
  expect(app.count("id:chat-mode-menu-trigger")).toBe(0);
});

test("Solo mode on a phone: Solo is the page, with no way back, the navigation sunk under it, and its threads one press away", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("text:Solo answers here.");
  expect(app.count("id:chat-back")).toBe(0);
  expect(app.count("id:chat-topic-sidebar")).toBe(0);
  await app.waitFor("id:mobile-nav-peek-button");
  await app.waitFor("id:chat-solo-threads-button");
  expect(app.shows("id:chat-solo-threads-button >> text:Threads · 1")).toBe(true);
  await app.press("id:chat-solo-threads-button");
  await app.waitFor("id:chat-solo-threads-option-thread-1");
  await app.press("id:chat-solo-threads-option-thread-1");
  await app.waitFor("text:Working in the thread.");
  // A thread is a conversation over Solo: Back returns there, and the navigation is away.
  await app.waitFor("id:chat-back");
  expect(app.count("id:chat-solo-threads-button")).toBe(0);
  await app.press("id:chat-back");
  await app.waitFor("text:Solo answers here.");
  await app.waitFor("id:chat-back", { state: "gone" });
});

test("the mode is chosen in Settings and beside the list's title, and kept on the device", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/general", api: runtime() });
  await app.waitFor("id:settings-chat-mode");
  expect(app.shows("id:settings-chat-mode >> text:Topics")).toBe(true);
  await app.press("label:Chat mode");
  await app.waitFor("text:/^Solo$/");
  await app.press("text:/^Solo$/");
  await app.waitFor("id:nav-chat >> text:Solo");
  expect(kept(app)).toEqual(["solo"]);
  // And back, from the menu beside the list's title on the Solo page.
  const chat = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await chat.app.waitFor("id:chat-mode-menu-trigger");
  await chat.app.press("id:chat-mode-menu-trigger");
  await chat.app.press("role:menuitemcheckbox[Topics]");
  await chat.app.waitUntil(() => kept(chat.app).at(-1) === "topics");
  await chat.app.waitFor("id:chat-topics-title >> text:Topics");
  expect(chat.app.shows("id:chat-topic-sidebar >> text:Trip plans")).toBe(true);
});
