// The pages' last answers (lib/core/resource-cache.js): a page that was seen
// before opens with what it showed, while it asks the runtime again; in the phone app also after
// the app was closed, from its store on disk.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { openConsole, type ApiHandler, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();

function topic(id: string, title: string) {
  return { id, title, created_at: NOW, updated_at: NOW };
}
function doneTask(id: string, task: string, output: string, topicID: string, at = NOW) {
  return { id, task, topic_id: topicID, status: "done", created_at: at, started_at: at, finished_at: at, result: { final: { output } } };
}
function runningTask(id: string, task: string, topicID: string) {
  return { id, task, topic_id: topicID, status: "running", created_at: NOW, started_at: NOW };
}
function todoBody(titles: string[]) {
  return {
    tasks: titles.map((title, i) => ({ id: `task-${i}`, title, content: "Check it", cron: "15 9 * * 1", tz: "UTC" })),
    system_tasks: [{ id: "__heartbeat__", cron: "*/30 * * * *" }],
    chat_options: [],
    llm_profiles: [],
    heartbeat_enabled: true,
    runs: [],
  };
}

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * A route that answers `body`, slowly, and notes what the app shows while it waits: a test's
 * steps wait for the app's requests, so the screen during one is read from inside it.
 */
function watched(body: unknown) {
  let app: App | null = null;
  const seen: { texts: string[]; spinner: boolean; awaiting: boolean }[] = [];
  const handler: ApiHandler = async () => {
    const answer = body;
    if (app) {
      await sleep(150);
      seen.push({ texts: app.texts(), spinner: app.shows("id:chat-topics-loading"), awaiting: app.shows("id:chat-awaiting") });
    }
    return { body: answer };
  };
  return {
    handler,
    /** What the route answers from now on. */
    answer(nextBody: unknown) {
      body = nextBody;
    },
    /** From now on the route notes the screen of `next`, and answers `body`. */
    watch(next: App, nextBody: unknown = body) {
      app = next;
      body = nextBody;
    },
    /** What the app showed while the last request waited. */
    last: () => seen[seen.length - 1],
    asked: () => seen.length,
  };
}

const gone = (app: App, selector: string) => app.waitFor(selector, { state: "gone" });

test("the topic list opens again with the topics it had, and takes the runtime's answer when it comes", async () => {
  const topics = watched({ items: [topic("topic-1", "Trip plans"), topic("topic-2", "Recipes")] });
  const { app } = await openConsole({
    platform: "android",
    location: "/e/default/chat",
    api: { "GET /proxy:/topics": topics.handler, "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("Trip plans");
  await app.press("id:mobile-nav-todo");
  await app.waitFor("id:todo-heartbeat-item");
  await gone(app, "Trip plans");

  topics.watch(app, { items: [topic("topic-1", "Trip plans"), topic("topic-3", "Garden")] });
  await app.press("id:mobile-nav-chat");
  await app.waitFor("Garden");
  // While the runtime had not answered, the list was last time's, with no spinner.
  expect(topics.asked()).toBe(1);
  expect(topics.last().texts).toContain("Trip plans");
  expect(topics.last().texts).toContain("Recipes");
  expect(topics.last().texts).not.toContain("Garden");
  expect(topics.last().spinner).toBe(false);
  expect(app.shows("Recipes")).toBe(false);
});

test("the first visit has nothing to show: the spinner, as before", async () => {
  const topics = watched({ items: [topic("topic-1", "Trip plans")] });
  const { app } = await openConsole({
    platform: "android",
    location: "/e/default/todo",
    api: { "GET /proxy:/topics": topics.handler, "GET /proxy:/tasks": { body: { items: [] } } },
  });
  await app.waitFor("id:todo-heartbeat-item");
  topics.watch(app);
  await app.press("id:mobile-nav-chat");
  await app.waitFor("Trip plans");
  expect(topics.last().texts).not.toContain("Trip plans");
  expect(topics.last().spinner).toBe(true);
});

test("the to-do list opens again with its items", async () => {
  const tasks = watched(todoBody(["Water the plants", "Call the bank"]));
  const { app } = await openConsole({
    platform: "android",
    location: "/e/default/todo",
    api: { "GET /proxy:/todo/tasks": tasks.handler },
  });
  await app.waitFor("Water the plants");
  await app.press("id:mobile-nav-chat");
  await gone(app, "Water the plants");

  tasks.watch(app, todoBody(["Water the plants", "Call the bank today"]));
  await app.press("id:mobile-nav-todo");
  await app.waitFor("Call the bank today");
  expect(tasks.last().texts).toContain("Water the plants");
  expect(tasks.last().texts).toContain("Call the bank");
  expect(app.shows("Call the bank")).toBe(false);
  expect(app.count("id:todo-item-task-1")).toBe(1);
});

test("a conversation opens again with its finished runs; a run under way comes with the answer, and is kept from then on", async () => {
  const history = watched({ items: [doneTask("t1", "Where to go?", "Try Lisbon.", "topic-1")] });
  const { app } = await openConsole({
    platform: "android",
    location: "/e/default/chat",
    api: {
      "GET /proxy:/topics": { body: { items: [topic("topic-1", "Trip plans"), topic("topic-2", "Recipes")] } },
      "GET /proxy:/tasks": (request: ApiRequest) =>
        (request.uri || "").includes("topic_id=topic-1") ? (history.handler as (request: ApiRequest) => Promise<{ body: unknown }>)(request) : { body: { items: [] } },
      "GET /proxy:/tasks/t2": { body: runningTask("t2", "And where to stay?", "topic-1") },
    },
  });
  await app.waitFor("Trip plans");
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("id:chat-back");
  await app.waitFor("text:Try Lisbon.");
  await app.back();
  await app.waitFor("id:chat-back", { state: "gone" });
  await app.press("id:chat-topic-topic-2");
  await app.waitFor("id:chat-back");
  await gone(app, "text:Try Lisbon.");
  await app.back();
  await app.waitFor("id:chat-back", { state: "gone" });

  // Another device asked meanwhile, and that run is under way.
  history.watch(app, { items: [runningTask("t2", "And where to stay?", "topic-1"), doneTask("t1", "Where to go?", "Try Lisbon.", "topic-1")] });
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("text:And where to stay?");
  await app.waitFor("text:Try Lisbon.");
  expect(history.last().texts).toContain("Try Lisbon.");
  expect(history.last().texts).not.toContain("And where to stay?");

  // This page has shown the run under way now: the next opening in this session has it in its
  // first frame, after the finished one (and still asks).
  await app.back();
  await app.waitFor("id:chat-back", { state: "gone" });
  await app.press("id:chat-topic-topic-2");
  await app.waitFor("id:chat-back");
  await app.back();
  await app.waitFor("id:chat-back", { state: "gone" });
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("text:And where to stay?");
  expect(history.asked()).toBe(2);
  expect(history.last().texts).toContain("Try Lisbon.");
  expect(history.last().texts).toContain("And where to stay?");
  expect(history.last().texts.filter((text) => text === "And where to stay?").length).toBe(1);
});

test("the phone app, closed and opened again, shows its last topics and to-do items before the runtime answers", async () => {
  const api = (topics: ApiHandler, tasks: ApiHandler) => ({
    "GET /proxy:/topics": topics,
    "GET /proxy:/tasks": { body: { items: [] } },
    "GET /proxy:/todo/tasks": tasks,
  });
  const first = await openConsole({
    platform: "android",
    cacheFiles: true,
    location: "/e/default/chat",
    api: api({ body: { items: [topic("topic-1", "Trip plans")] } }, { body: todoBody(["Water the plants"]) }),
  });
  await first.app.waitFor("Trip plans");
  await first.app.press("id:mobile-nav-todo");
  await first.app.waitFor("Water the plants");
  // The store takes the answers a moment after they came.
  const files = () => Object.keys(first.app.storage()).filter((key) => key.startsWith("cachefs:") && !key.endsWith("index.json"));
  await first.app.waitUntil(() => files().length >= 3, { timeout: 10000 });
  const kept = Object.fromEntries(Object.entries(first.app.storage()).filter(([key]) => key.startsWith("cachefs:")));

  // The app opens on another page, so the two pages are first opened while it is watched.
  const topics = watched({ items: [topic("topic-1", "Trip plans"), topic("topic-9", "New topic since")] });
  const tasks = watched(todoBody(["Water the plants", "New item since"]));
  const second = await openConsole({
    platform: "android",
    cacheFiles: true,
    location: "/e/default/contacts",
    kv: kept,
    api: api(topics.handler, tasks.handler),
  });
  await second.app.waitFor("id:mobile-nav-chat");
  topics.watch(second.app);
  tasks.watch(second.app);
  await second.app.press("id:mobile-nav-chat");
  await second.app.waitFor("New topic since");
  expect(topics.last().texts).toContain("Trip plans");
  expect(topics.last().texts).not.toContain("New topic since");
  expect(topics.last().spinner).toBe(false);
  await second.app.press("id:mobile-nav-todo");
  await second.app.waitFor("New item since");
  expect(tasks.last().texts).toContain("Water the plants");
  expect(tasks.last().texts).not.toContain("New item since");
});

test("a session the console rejects takes the kept answers with it, on the device too", async () => {
  let rejected = false;
  const expires = new Date(Date.now() + 86400000).toISOString();
  const { app } = await openConsole({
    platform: "android",
    cacheFiles: true,
    password: true,
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt: expires, account: "console" }) },
    location: "/e/default/chat",
    api: {
      "GET /auth/me": () => (rejected ? { status: 401, body: { error: "unauthorized" } } : { body: { account: "console", expires_at: expires } }),
      "GET /proxy:/topics": { body: { items: [topic("topic-1", "Trip plans")] } },
      "GET /proxy:/tasks": { body: { items: [] } },
    },
  });
  await app.waitFor("Trip plans");
  const entries = () => Object.keys(app.storage()).filter((key) => key.startsWith("cachefs:") && !key.endsWith("index.json"));
  await app.waitUntil(() => entries().length >= 1, { timeout: 10000 });
  rejected = true;
  await app.press("id:mobile-nav-todo");
  await app.waitFor("id:login-password");
  await app.waitUntil(() => entries().length === 0, { timeout: 10000 });
});

/* ---------- the runs under way, kept in memory while the conversation is away (FT342) ---------- */

const QUESTION = "And where to stay?";
const INSIGHT = "Found the hotel list.";
const STEP_NOTE = "Three hotels fit.";

/**
 * A runtime with two topics. Topic 1 has a finished run; a message sent there starts `t2`, which
 * runs until `finish()`. As the Go runtime does, the task list has a running task's message and
 * status only: its insights and plan are in the task's own answer (in the app: its stream).
 */
function liveWorld(options: { started?: boolean } = {}) {
  let started = options.started === true;
  let finished = false;
  let insights = [INSIGHT];
  let topics = [topic("topic-1", "Trip plans"), topic("topic-2", "Recipes")];
  const sent: any[] = [];
  const ended = () => doneTask("t2", QUESTION, "Stay in Alfama.", "topic-1");
  const EARLIER = new Date(Date.now() - 60000).toISOString();
  const listed = () => [...(started ? [finished ? ended() : runningTask("t2", QUESTION, "topic-1")] : []), doneTask("t1", "Where to go?", "Try Lisbon.", "topic-1", EARLIER)];
  const history = watched(null);
  let polls = 0;
  let listsAnswered = 0;
  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": () => ({ body: { items: topics } }),
    "GET /proxy:/tasks": (request: ApiRequest) => {
      if (!(request.uri || "").includes("topic_id=topic-1")) return { body: { items: [] } };
      history.answer({ items: listed() });
      return (history.handler as (request: ApiRequest) => Promise<{ body: unknown }>)(request).finally(() => (listsAnswered += 1));
    },
    "POST /proxy:/tasks": (request: ApiRequest) => {
      sent.push(request.json);
      started = true;
      return { body: { id: "t2", status: "queued", topic_id: "topic-1" } };
    },
    "GET /proxy:/tasks/t2": () => {
      polls += 1;
      return {
        body: finished
          ? ended()
          : {
              ...runningTask("t2", QUESTION, "topic-1"),
              result: { insights, plan: { steps: [{ step: "Search hotels", status: "completed", note: STEP_NOTE }, { step: "Compare them", status: "in_progress" }] } },
            },
      };
    },
    "DELETE /proxy:/topics/topic-1": () => {
      topics = topics.filter((item) => item.id !== "topic-1");
      started = false;
      return { body: {} };
    },
  };
  return {
    api,
    sent,
    history,
    /** How often the task's own answer was asked for, and how many task lists were answered. */
    polls: () => polls,
    listsAnswered: () => listsAnswered,
    finish: () => (finished = true),
    say: (next: string[]) => (insights = next),
    /** Another device made the topic again, with nothing running. */
    restoreTopic: () => (topics = [topic("topic-1", "Trip plans"), topic("topic-2", "Recipes")]),
  };
}

/** The phone's topic list → topic 1's conversation. */
async function openTrip(app: App) {
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("id:chat-back");
}
/** The conversation → the phone's topic list. */
async function leaveTopic(app: App) {
  await app.back();
  await app.waitFor("id:chat-back", { state: "gone" });
}

test("a run under way is there in the first frame when its conversation is opened again: the message, what the agent said so far, and that it runs", async () => {
  const world = liveWorld();
  const { app } = await openConsole({ platform: "android", location: "/e/default/chat", api: world.api });
  await app.waitFor("Trip plans");
  await openTrip(app);
  await app.waitFor("text:Try Lisbon.");
  await app.type("id:chat-composer-input", QUESTION);
  await app.press("id:chat-composer-send");
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  await app.waitFor(`text:${STEP_NOTE}`);
  expect(world.sent.length).toBe(1);

  // Back to the topic list, and into another topic: none of it is shown there.
  await leaveTopic(app);
  await app.press("id:chat-topic-topic-2");
  await app.waitFor("id:chat-back");
  await gone(app, "text:Try Lisbon.");
  expect(app.shows(`text:${QUESTION}`)).toBe(false);
  expect(app.shows(`text:${INSIGHT}`)).toBe(false);
  expect(app.shows("id:chat-awaiting")).toBe(false);
  await leaveTopic(app);

  // Back at once. While the runtime has not answered: the message, the insight, the finished
  // step's note, and the reply still awaited, after the finished run.
  world.history.watch(app);
  world.say([INSIGHT, "Two of them are near the river."]);
  const pollsBefore = world.polls();
  const listsBefore = world.listsAnswered();
  await openTrip(app);
  await app.waitUntil(() => world.history.asked() === 1);
  const first = world.history.last();
  expect(first.texts).toContain("Try Lisbon.");
  expect(first.texts).toContain(QUESTION);
  expect(first.texts).toContain(INSIGHT);
  expect(first.texts).toContain(STEP_NOTE);
  expect(first.texts).not.toContain("Two of them are near the river.");
  expect(first.awaiting).toBe(true);
  expect(first.texts.filter((text) => text === QUESTION).length).toBe(1);
  expect(first.texts.indexOf("Try Lisbon.")).toBeLessThan(first.texts.indexOf(QUESTION));

  // The runtime's list has come (the message and the status, no more), the task's own answer has
  // not: what the agent said so far stays. Then that answer brings what it said meanwhile.
  await app.waitUntil(() => world.listsAnswered() > listsBefore);
  await app.wait(300);
  expect(world.polls()).toBe(pollsBefore);
  const second = app.texts();
  expect(second).toContain(QUESTION);
  expect(second).toContain(INSIGHT);
  expect(second).toContain(STEP_NOTE);
  expect(second).not.toContain("Two of them are near the river.");
  expect(second.filter((text) => text === QUESTION).length).toBe(1);
  expect(app.shows("id:chat-awaiting")).toBe(true);
  await app.waitFor("text:Two of them are near the river.", { timeout: 8000 });
  expect(app.count(`text:${QUESTION}`)).toBe(1);

  // To another page, so the chat page is gone, and back: the same, with what came meanwhile.
  await leaveTopic(app);
  await app.press("id:mobile-nav-todo");
  await app.waitFor("id:todo-heartbeat-item");
  await app.press("id:mobile-nav-chat");
  await app.waitFor("Trip plans");
  const askedBefore = world.history.asked();
  await openTrip(app);
  await app.waitUntil(() => world.history.asked() === askedBefore + 1);
  expect(world.history.last().texts).toContain(QUESTION);
  expect(world.history.last().texts).toContain("Two of them are near the river.");
  expect(world.history.last().texts).toContain(STEP_NOTE);
  expect(world.history.last().awaiting).toBe(true);

  // The run ends: its reply, and nothing of it is kept as under way.
  world.finish();
  await app.waitFor("text:Stay in Alfama.", { timeout: 8000 });
  await app.waitFor("id:chat-awaiting", { state: "gone" });
  await leaveTopic(app);
  const askedAtEnd = world.history.asked();
  await openTrip(app);
  await app.waitUntil(() => world.history.asked() === askedAtEnd + 1);
  const settled = world.history.last();
  expect(settled.texts).toContain("Stay in Alfama.");
  expect(settled.texts.filter((text) => text === QUESTION).length).toBe(1);
  expect(settled.texts).not.toContain(INSIGHT);
  expect(settled.awaiting).toBe(false);
});

test("a run that ended while its conversation was away shows as it was, then as the runtime has it", async () => {
  const world = liveWorld({ started: true });
  const { app } = await openConsole({ platform: "android", location: "/e/default/chat", api: world.api });
  await app.waitFor("Trip plans");
  await openTrip(app);
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  await leaveTopic(app);

  world.finish();
  world.history.watch(app);
  await openTrip(app);
  await app.waitFor("text:Stay in Alfama.");
  // The first frame was the snapshot; the runtime's answer replaced it, and it is kept no longer.
  expect(world.history.last().texts).toContain(INSIGHT);
  expect(world.history.last().awaiting).toBe(true);
  expect(app.shows(`text:${INSIGHT}`)).toBe(false);
  expect(app.shows("id:chat-awaiting")).toBe(false);
  await leaveTopic(app);
  await openTrip(app);
  await app.waitUntil(() => world.history.asked() === 2);
  expect(world.history.last().texts).toContain("Stay in Alfama.");
  expect(world.history.last().texts).not.toContain(INSIGHT);
  expect(world.history.last().awaiting).toBe(false);
});

test("on a desktop, a run under way is there at once after another page, and after another topic", async () => {
  const world = liveWorld({ started: true });
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: world.api });
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  await app.waitFor(`text:${STEP_NOTE}`);

  // Another page: the chat page goes, and comes back with the address's topic.
  await app.press("id:nav-todo");
  await gone(app, `text:${INSIGHT}`);
  world.history.watch(app);
  await app.press("id:nav-chat");
  await app.waitUntil(() => world.history.asked() === 1);
  expect(world.history.last().texts).toContain(QUESTION);
  expect(world.history.last().texts).toContain(INSIGHT);
  expect(world.history.last().texts).toContain(STEP_NOTE);
  expect(world.history.last().awaiting).toBe(true);
  await app.waitFor(`text:${INSIGHT}`);

  // Another topic, on the same page: nothing of the run there; back, all of it at once.
  await app.press("id:chat-topic-topic-2");
  await gone(app, `text:${QUESTION}`);
  expect(app.shows(`text:${INSIGHT}`)).toBe(false);
  expect(app.shows("id:chat-awaiting")).toBe(false);
  await app.press("id:chat-topic-topic-1");
  await app.waitUntil(() => world.history.asked() === 2);
  expect(world.history.last().texts).toContain(QUESTION);
  expect(world.history.last().texts).toContain(INSIGHT);
  expect(world.history.last().texts).toContain(STEP_NOTE);
  expect(world.history.last().awaiting).toBe(true);
  expect(world.history.last().texts.filter((text) => text === QUESTION).length).toBe(1);
});

test("the phone app, closed and opened again, shows the finished runs only: a run under way was never on disk", async () => {
  const world = liveWorld({ started: true });
  const first = await openConsole({ platform: "android", cacheFiles: true, location: "/e/default/chat", api: world.api });
  await first.app.waitFor("Trip plans");
  await openTrip(first.app);
  await first.app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  // Left, with the run under way: this session would show it again at once.
  await leaveTopic(first.app);
  const files = () => Object.entries(first.app.storage()).filter(([key]) => key.startsWith("cachefs:"));
  await first.app.waitUntil(() => files().some(([, text]) => String(text).includes("Try Lisbon.")), { timeout: 10000 });
  // The store's writes are gathered for a moment: all of them are in by now.
  await first.app.wait(600);
  const kept = Object.fromEntries(files());
  for (const text of Object.values(kept)) {
    expect(String(text)).not.toContain(INSIGHT);
    expect(String(text)).not.toContain(QUESTION);
    expect(String(text)).not.toContain("live-history");
  }

  const again = liveWorld({ started: true });
  const second = await openConsole({ platform: "android", cacheFiles: true, location: "/e/default/chat", kv: kept, api: again.api });
  await second.app.waitFor("Trip plans");
  again.history.watch(second.app);
  await openTrip(second.app);
  await second.app.waitFor(`text:${QUESTION}`);
  // Before the runtime answered: last time's finished run, and nothing running.
  expect(again.history.last().texts).toContain("Try Lisbon.");
  expect(again.history.last().texts).not.toContain(QUESTION);
  expect(again.history.last().texts).not.toContain(INSIGHT);
  expect(again.history.last().awaiting).toBe(false);
});

test("a deleted topic takes its run under way with it", async () => {
  const world = liveWorld({ started: true });
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    kv: { mistermorph_console_workspace_sidebar_open_v1: "true" },
    api: world.api,
  });
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  await app.waitFor("id:chat-topic-delete");
  await app.press("id:chat-topic-delete");
  await app.waitFor("id:dialog-action-delete");
  await app.press("id:dialog-action-delete");
  await app.waitFor("id:chat-topic-topic-1", { state: "gone" });

  // The topic is there again (made by another device), with its finished run alone.
  world.restoreTopic();
  await app.press("id:nav-todo");
  await gone(app, "id:chat-topic-topic-2");
  await app.press("id:nav-chat");
  await app.waitFor("id:chat-topic-topic-1");
  world.history.watch(app);
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("text:Try Lisbon.");
  expect(world.history.asked()).toBe(1);
  expect(world.history.last().texts).not.toContain(QUESTION);
  expect(world.history.last().texts).not.toContain(INSIGHT);
  expect(world.history.last().awaiting).toBe(false);
});

test("a session the console rejects takes the runs under way with it", async () => {
  let rejected = false;
  const expires = new Date(Date.now() + 86400000).toISOString();
  const world = liveWorld({ started: true });
  const { app } = await openConsole({
    platform: "android",
    password: true,
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt: expires, account: "console" }) },
    location: "/e/default/chat",
    api: {
      ...world.api,
      "GET /auth/me": () => (rejected ? { status: 401, body: { error: "unauthorized" } } : { body: { account: "console", expires_at: expires } }),
    },
  });
  await app.waitFor("Trip plans");
  await openTrip(app);
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  await leaveTopic(app);
  rejected = true;
  await app.press("id:mobile-nav-todo");
  await app.waitFor("id:login-password");

  // Logged in again: the conversation opens with nothing of the session that ended.
  rejected = false;
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("id:mobile-nav-chat");
  await app.press("id:mobile-nav-chat");
  await app.waitFor("Trip plans");
  world.history.watch(app);
  await openTrip(app);
  await app.waitFor(`text:${QUESTION}`);
  expect(world.history.asked()).toBe(1);
  expect(world.history.last().texts).not.toContain(QUESTION);
  expect(world.history.last().texts).not.toContain(INSIGHT);
  expect(world.history.last().texts).not.toContain("Try Lisbon.");
  expect(world.history.last().awaiting).toBe(false);
});

/* ---------- a snapshot is one conversation's rows, and follows what the runtime has ---------- */

const QUESTION_A = "Question for topic one";
const QUESTION_B = "Question for topic two";

/**
 * A runtime with three topics. Topic 1 has a run under way (`ta`); a message sent to topic 2
 * starts `tb` there. A topic's task list answers what `lists[topic]` says when it is asked,
 * after `delays[topic]` ms (a stub's delay: the test's steps do not wait for it).
 */
function topicsWorld() {
  const lists: Record<string, any[]> = { "topic-1": [runningTask("ta", QUESTION_A, "topic-1")], "topic-2": [], "topic-3": [] };
  const delays: Record<string, number> = {};
  const askedAt: Record<string, number> = {};
  const state = { insights: [INSIGHT] as string[], sent: [] as any[] };
  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": () => ({ body: { items: [topic("topic-1", "Trip plans"), topic("topic-2", "Recipes"), topic("topic-3", "Books")] } }),
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const id = /topic_id=([^&]*)/.exec(request.uri || "")?.[1] ?? "";
      askedAt[id] = Date.now();
      return { delay: delays[id] ?? 0, body: { items: [...(lists[id] ?? [])] } };
    },
    "POST /proxy:/tasks": (request: ApiRequest) => {
      state.sent.push(request.json);
      return { body: { id: "tb", status: "queued", topic_id: "topic-2" } };
    },
    "GET /proxy:/tasks/ta": () => ({ body: { ...runningTask("ta", QUESTION_A, "topic-1"), result: { insights: state.insights } } }),
    "GET /proxy:/tasks/tb": () => ({ body: runningTask("tb", QUESTION_B, "topic-2") }),
  };
  return { api, lists, delays, askedAt, state };
}

test("a message sent to a topic that has not loaded yet: its snapshot holds its own rows only, and the topic before it keeps its run", async () => {
  const world = topicsWorld();
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: world.api });
  await app.waitFor(`text:${QUESTION_A}`);
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  // From here on the task's own answer has no insight: one on screen later is the snapshot's.
  world.state.insights = [];

  // Topic 2, whose conversation takes long to come: a message is sent there before it does.
  const DELAY = 4000;
  world.delays["topic-2"] = DELAY;
  await app.press("id:chat-topic-topic-2");
  const asked = world.askedAt["topic-2"];
  await app.type("id:chat-composer-input", QUESTION_B);
  await app.press("id:chat-composer-send");
  await app.waitFor(`text:${QUESTION_B}`);
  await app.waitUntil(() => world.state.sent.length === 1);
  expect(world.state.sent[0].topic_id).toBe("topic-2");

  // Away, and back while the runtime still has not answered: the first frame is topic 2's own
  // exchange, without the run of the topic that was on screen before it.
  await app.press("id:chat-topic-topic-3");
  await gone(app, `text:${QUESTION_B}`);
  expect(app.shows(`text:${QUESTION_A}`)).toBe(false);
  await app.press("id:chat-topic-topic-2");
  await app.waitFor(`text:${QUESTION_B}`);
  expect(app.shows(`text:${QUESTION_A}`)).toBe(false);
  expect(app.shows(`text:${INSIGHT}`)).toBe(false);
  expect(app.count(`text:${QUESTION_B}`)).toBe(1);
  expect(world.askedAt["topic-2"]).toBe(asked);
  expect(Date.now() - asked).toBeLessThan(DELAY);

  // Away again while that answer lands. It was asked for before the message was sent, and has no
  // task: the message sent since stays in the snapshot.
  await app.press("id:chat-topic-topic-3");
  await gone(app, `text:${QUESTION_B}`);
  await app.wait(Math.max(0, asked + DELAY + 600 - Date.now()));
  world.lists["topic-2"] = [runningTask("tb", QUESTION_B, "topic-2")];
  await app.press("id:chat-topic-topic-2");
  await app.waitFor(`text:${QUESTION_B}`);
  expect(world.askedAt["topic-2"]).toBeGreaterThan(asked);
  expect(Date.now() - world.askedAt["topic-2"]).toBeLessThan(DELAY);
  expect(app.shows(`text:${QUESTION_A}`)).toBe(false);
  expect(app.count(`text:${QUESTION_B}`)).toBe(1);

  // Topic 1 has its run as it was left, and nothing of topic 2's.
  world.delays["topic-1"] = DELAY;
  await app.press("id:chat-topic-topic-1");
  await app.waitFor(`text:${QUESTION_A}`);
  expect(Date.now() - world.askedAt["topic-1"]).toBeLessThan(DELAY);
  expect(app.shows(`text:${INSIGHT}`)).toBe(true);
  expect(app.shows("id:chat-awaiting")).toBe(true);
  expect(app.shows(`text:${QUESTION_B}`)).toBe(false);
  expect(app.count(`text:${QUESTION_A}`)).toBe(1);
});

test("a run the runtime no longer lists leaves the snapshot, also when its conversation is off screen by the time the answer comes", async () => {
  const world = topicsWorld();
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: world.api });
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });
  await app.press("id:chat-topic-topic-3");
  await gone(app, `text:${QUESTION_A}`);

  // The runtime lost the run (it lists no task for the topic), and answers slowly. The topic
  // opened: the run as it was left, for the moment; left again before the answer comes.
  const DELAY = 1500;
  world.lists["topic-1"] = [];
  world.delays["topic-1"] = DELAY;
  await app.press("id:chat-topic-topic-1");
  await app.waitFor(`text:${QUESTION_A}`);
  const asked = world.askedAt["topic-1"];
  expect(Date.now() - asked).toBeLessThan(DELAY);
  await app.press("id:chat-topic-topic-3");
  await gone(app, `text:${QUESTION_A}`);
  await app.wait(Math.max(0, asked + DELAY + 600 - Date.now()));

  // The answer came while the topic was away: the run is not shown under way again.
  await app.press("id:chat-topic-topic-1");
  await app.wait(300);
  expect(world.askedAt["topic-1"]).toBeGreaterThan(asked);
  expect(Date.now() - world.askedAt["topic-1"]).toBeLessThan(DELAY);
  expect(app.shows(`text:${QUESTION_A}`)).toBe(false);
  expect(app.shows(`text:${INSIGHT}`)).toBe(false);
  expect(app.shows("id:chat-awaiting")).toBe(false);
});

test("a refresh answered with no task at all takes the conversation's runs out of its snapshot", async () => {
  const world = topicsWorld();
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: world.api });
  await app.waitFor(`text:${INSIGHT}`, { timeout: 8000 });

  // The window comes back to the front: the conversation is asked for again, in place. The
  // runtime answers slowly, with no task; the topic is left before it does.
  const DELAY = 1500;
  world.lists["topic-1"] = [];
  world.delays["topic-1"] = DELAY;
  const before = world.askedAt["topic-1"];
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitUntil(() => world.askedAt["topic-1"] > before);
  const asked = world.askedAt["topic-1"];
  expect(app.shows(`text:${QUESTION_A}`)).toBe(true);
  await app.press("id:chat-topic-topic-3");
  await gone(app, `text:${QUESTION_A}`);
  expect(Date.now() - asked).toBeLessThan(DELAY);
  await app.wait(Math.max(0, asked + DELAY + 600 - Date.now()));

  // Opened again: nothing of the run in the first frame.
  await app.press("id:chat-topic-topic-1");
  await app.wait(300);
  expect(world.askedAt["topic-1"]).toBeGreaterThan(asked);
  expect(Date.now() - world.askedAt["topic-1"]).toBeLessThan(DELAY);
  expect(app.shows(`text:${QUESTION_A}`)).toBe(false);
  expect(app.shows(`text:${INSIGHT}`)).toBe(false);
});

/* ---------- a topic named by the address: its conversation loads beside the topic list ---------- */

test("an address that changes to another topic asks for its conversation at once, not after the topic list; a topic that is not there falls back", async () => {
  let slowTopics = false;
  // The topic list's answer takes this long (a stub's delay: the test's steps do not wait for it).
  const TOPICS_DELAY = 2500;
  let topicsAskedAt = 0;
  const order: string[] = [];
  const { app } = await openConsole({
    location: "/e/default/chat/topic-2",
    api: {
      "GET /proxy:/topics": () => {
        order.push("topics asked");
        if (slowTopics) topicsAskedAt = Date.now();
        return { delay: slowTopics ? TOPICS_DELAY : 0, body: { items: [topic("topic-1", "Trip plans"), topic("topic-2", "Recipes")] } };
      },
      "GET /proxy:/topics/topic-9": { status: 404, body: { error: "not found" } },
      "GET /proxy:/tasks": (request: ApiRequest) => {
        const uri = request.uri || "";
        order.push(`tasks asked ${/topic_id=([^&]*)/.exec(uri)?.[1] ?? ""}`);
        if (uri.includes("topic_id=topic-1")) return { body: { items: [doneTask("t1", "Where to go?", "Try Lisbon.", "topic-1")] } };
        if (uri.includes("topic_id=topic-2")) return { body: { items: [doneTask("t5", "What to cook?", "Try soup.", "topic-2")] } };
        return { body: { items: [] } };
      },
    },
  });
  await app.waitFor("text:Try soup.");

  // The browser's Back to an address with topic 1, while the topic list is slow.
  slowTopics = true;
  order.length = 0;
  await app.host.send("morph.pop", { location: "/e/default/chat/topic-1" });
  await app.waitFor("text:Try Lisbon.");
  // The conversation was asked for, and shown, while the list was still on its way.
  expect(topicsAskedAt).toBeGreaterThan(0);
  expect(Date.now() - topicsAskedAt).toBeLessThan(TOPICS_DELAY);
  expect(order).toEqual(["topics asked", "tasks asked topic-1"]);
  expect(app.shows("text:Try soup.")).toBe(false);
  // The list comes and confirms the topic: its conversation was asked for once.
  await app.wait(TOPICS_DELAY + 500);
  expect(order.filter((entry) => entry === "tasks asked topic-1").length).toBe(1);
  expect(app.shows("text:Try Lisbon.")).toBe(true);
  expect(app.shows("text:Try soup.")).toBe(false);

  // An address with a topic the agent does not have: no conversation stays on screen for it.
  slowTopics = false;
  await app.host.send("morph.pop", { location: "/e/default/chat/topic-9" });
  await gone(app, "text:Try Lisbon.");
  await app.waitFor("id:chat-placeholder");
  expect(app.shows("text:Try soup.")).toBe(false);
});
