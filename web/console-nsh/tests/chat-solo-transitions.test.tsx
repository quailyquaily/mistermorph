// Solo ↔ the topics opened from it, on a phone (FT208): the topic slides in from the right over
// Solo and back out to the right, as every page further in does, once per navigation that happened.
// The chat page has two places for a conversation (pages/chat/ChatPage.tsx) and the one going out
// keeps what it showed. In the whole console with its slides stretched to a minute
// (tests/slowSlidesConsole.tsx), which also tells what was played: each step acts part-way through,
// until a resize ends the slide (as a rotation would).
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { PANE_ARRIVAL_MS } from "../components/motion/PaneStack";
import { MOBILE_LOCATION_KEY, openConsole, type ApiHandler, type ApiRequest, type ConsoleOptions } from "./harness";
import { heldView } from "../pages/chat/heldView";
import { openGroups } from "./soloWorkStub";

const T0 = new Date(Date.now() - 60_000).toISOString();
const T1 = new Date(Date.now() - 50_000).toISOString();
const TOPICS = [
  { id: "topic-1", title: "Trip plans", created_at: T0, updated_at: T0 },
  { id: "thread-1", title: "Build report", created_at: T0, updated_at: T0, started_from: "_solo" },
  { id: "thread-2", title: "Weekly notes", created_at: T0, updated_at: T0, started_from: "_solo" },
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T0 },
  { id: "topic-2", title: "Recipes", created_at: T0, updated_at: T0 },
];
const done = (id: string, topicID: string, output: string, extra: Record<string, unknown> = {}) => ({
  id,
  task: `ask ${id}`,
  topic_id: topicID,
  status: "done",
  created_at: T0,
  started_at: T0,
  finished_at: T0,
  result: { final: { output }, ...extra },
});
const card = (id: string, kind: "card" | "summary", topicID: string, title: string, state: string) => ({
  ...done(id, "_solo", kind === "card" ? `Started work thread "${title}".` : `**${title}** is done.`, {
    solo_thread: { kind, topic_id: topicID, task_id: `t-${topicID}`, title, state },
  }),
  task: "",
  created_at: T1,
});
const SOLO_TASKS = [
  done("s1", "_solo", "Solo answers here.", {
    solo_sources: [
      { kind: "thread", id: "thread-1", label: "Build report", uses: [] },
      { kind: "topic", id: "topic-2", label: "Recipes", uses: [] },
    ],
  }),
  card("solothread_t1", "card", "thread-1", "Build report", "running"),
  card("solosummary_t2", "summary", "thread-2", "Weekly notes", "done"),
];
const THREAD = "Working in the thread.";
const SOLO = "Solo answers here.";

function runtime(extra: Record<string, ApiHandler> = {}): Record<string, ApiHandler> {
  return {
    "GET /proxy:/topics": { body: { items: TOPICS } },
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const uri = request.uri || "";
      if (uri.includes("topic_id=_solo")) return { body: { items: SOLO_TASKS } };
      if (uri.includes("topic_id=thread-1")) return { body: { items: [done("t1", "thread-1", THREAD)] } };
      if (uri.includes("topic_id=thread-2")) return { body: { items: [done("t2", "thread-2", "Notes in the second thread.")] } };
      if (uri.includes("topic_id=topic-2")) return { body: { items: [done("t3", "topic-2", "Make a miso soup.")] } };
      return { body: { items: [done("p1", "topic-1", "Try Lisbon.")] } };
    },
    "GET /proxy:/todo/tasks": { body: { tasks: [] } },
    ...extra,
  };
}

const SOLO_MODE = { "mistermorph.chatMode": "solo" };
const PANE = "id:chat-conversation-pane.paper";
const OUT = "id:chat-conversation-pane-out.paper";
const PUSH = ["390>0", "0>-117"];
const POP = ["-117>0", "0>390"];
const slides = (app: App) =>
  app.host
    .posts()
    .filter((post) => post.name === "morph.fixture.slide")
    .map((post) => `${(post.data as any).from}>${(post.data as any).to}`);
const lastWrite = (app: App) => (app.host.calls().filter((call) => call.name === "morph.history").at(-1)?.data || {}) as { url?: string; op?: string };

/** A phone browser on Solo (Solo mode), past the page's arrival. */
async function openSolo(options: ConsoleOptions = {}) {
  const { app, calls } = await openConsole({ width: 390, height: 844, location: "/e/default/chat", kv: SOLO_MODE, api: runtime(), slowSlides: true, ...options });
  await app.waitFor(`text:${SOLO}`);
  await app.wait(PANE_ARRIVAL_MS + 100);
  expect(slides(app)).toEqual([]);
  return { app, calls };
}
async function slidesAre(app: App, want: string[]) {
  await app.waitUntil(() => slides(app).length >= want.length);
  expect(slides(app)).toEqual(want);
}
/** Ends the running slide: one conversation is left. */
let tall = 840;
async function endSlide(app: App) {
  tall -= 1;
  await app.setViewport(390, tall);
  await app.waitFor(OUT, { state: "gone" });
  expect(app.count(PANE)).toBe(1);
  expect(app.count("id:chat-composer")).toBe(1);
}
/** The browser's own back or forward button: the history stepped, the page is told. */
const step = (app: App, location: string) => app.host.send("morph.pop", { location });
/** Part-way into a thread: it is the page, Solo is under it and whole. */
async function goingIn(app: App, text = THREAD) {
  await slidesAre(app, PUSH);
  await app.waitFor(`text:${text}`);
  expect(app.count(PANE)).toBe(1);
  expect(app.count(OUT)).toBe(1);
  expect(app.shows(`${PANE} >> text:${text}`)).toBe(true);
  expect(app.shows(`${OUT} >> text:${SOLO}`)).toBe(true);
  expect(app.count(`${OUT} >> text:${text}`)).toBe(0);
  expect(app.count(`${PANE} >> text:${SOLO}`)).toBe(0);
  expect(app.count(`${PANE} >> id:chat-back`)).toBe(1);
}
/** Part-way back to Solo: it is the page, the thread is over it and whole. */
async function goingBack(app: App, text = THREAD) {
  await slidesAre(app, [...PUSH, ...POP]);
  await app.waitFor(`${PANE} >> text:${SOLO}`);
  expect(app.count(PANE)).toBe(1);
  expect(app.count(OUT)).toBe(1);
  expect(app.shows(`${OUT} >> text:${text}`)).toBe(true);
  expect(app.count(`${OUT} >> text:${SOLO}`)).toBe(0);
  expect(app.count(`${OUT} >> id:chat-back`)).toBe(1);
}

const viaCard = (app: App) => app.press("id:chat-solo-thread.card.running >> text:Build report");
const viaChip = (app: App) => app.press("id:chat-solo-source-thread");
async function viaSheet(app: App) {
  await app.press("id:chat-solo-threads-button");
  await app.waitFor("id:chat-solo-threads >> id:solo-group-other");
  // The other threads are shut at first (and as they were left, the next time).
  await openGroups(app, ["other"]);
  await app.waitFor("id:chat-solo-threads >> id:solo-thread-thread-1");
  await app.press("id:chat-solo-threads >> id:solo-thread-thread-1");
  await app.waitFor("id:chat-solo-threads", { state: "gone" });
  // In a browser the sheet steps back over its history entry first.
  await step(app, "/e/default/chat/_solo");
}
const ENTRIES: [string, (app: App) => Promise<unknown>, string][] = [
  ["a running thread's card", viaCard, THREAD],
  ["a thread chip", viaChip, THREAD],
  ["the threads sheet", viaSheet, THREAD],
  ["a topic chip", (app) => app.press("id:chat-solo-source-topic"), "Make a miso soup."],
];

for (const [name, enter, text] of ENTRIES) {
  // A topic that is not Solo's thread opens from Solo only in Topics mode (Solo mode's page has none).
  const kv: Record<string, string> = text === THREAD ? SOLO_MODE : {};
  test(`${name}: slides in over Solo once, Back slides it out again, and each conversation keeps its own content`, async () => {
    const { app } = await openSolo({ kv, location: "/e/default/chat/_solo" });
    await enter(app);
    await goingIn(app, text);
    await endSlide(app);
    expect(app.shows(`text:${SOLO}`)).toBe(false);
    await app.press("id:chat-back");
    await goingBack(app, text);
    await endSlide(app);
    expect(app.shows(`text:${text}`)).toBe(false);
    expect(lastWrite(app).url?.endsWith("/chat/_solo")).toBe(true);
    expect(slides(app)).toEqual([...PUSH, ...POP]);
  });
}

test("a finished thread's summary opens it the same way", async () => {
  const { app } = await openSolo();
  await app.press("id:chat-solo-thread.summary.done >> text:Weekly notes");
  await goingIn(app, "Notes in the second thread.");
});

test("the browser's Back slides the thread out, its Forward slides it in again", async () => {
  const { app } = await openSolo();
  await viaCard(app);
  await goingIn(app);
  await endSlide(app);
  await step(app, "/e/default/chat/_solo");
  await goingBack(app);
  await endSlide(app);
  await step(app, "/e/default/chat/thread-1");
  await slidesAre(app, [...PUSH, ...POP, ...PUSH]);
  await app.waitFor(`${PANE} >> text:${THREAD}`);
  expect(app.shows(`${OUT} >> text:${SOLO}`)).toBe(true);
  await endSlide(app);
  expect(app.shows(`text:${THREAD}`)).toBe(true);
});

test("in Topics mode the browser's Back and Forward move the same, and a topic come to by Forward leads back to the list", async () => {
  const { app } = await openSolo({ kv: {}, location: "/e/default/chat/_solo" });
  await viaChip(app);
  await goingIn(app);
  await endSlide(app);
  await step(app, "/e/default/chat/_solo");
  await goingBack(app);
  await endSlide(app);
  await step(app, "/e/default/chat/thread-1");
  await slidesAre(app, [...PUSH, ...POP, ...PUSH]);
  await endSlide(app);
  expect(app.count("label:Topics")).toBeGreaterThan(0);
  await app.press("id:chat-back");
  await slidesAre(app, [...PUSH, ...POP, ...PUSH, ...POP]);
  expect(app.count("id:chat-topic-sidebar")).toBe(1);
});

test("the thread is there at once: while its messages load, and when it is empty", async () => {
  const answers = runtime();
  const tasks = answers["GET /proxy:/tasks"] as (request: ApiRequest) => any;
  const { app } = await openSolo({
    api: {
      ...answers,
      "GET /proxy:/tasks": (request: ApiRequest) => {
        const uri = request.uri || "";
        if (uri.includes("topic_id=thread-1")) return { ...tasks(request), delay: 2500 };
        if (uri.includes("topic_id=thread-2")) return { body: { items: [] } };
        return tasks(request);
      },
    },
  });
  // Loading: the placeholder thread, under the thread's own bar; never Solo's messages.
  await viaCard(app);
  await slidesAre(app, PUSH);
  expect(app.count(`${PANE} >> text:${SOLO}`)).toBe(0);
  expect(app.shows(`${PANE} >> text:Build report`)).toBe(true);
  expect(app.count(`${PANE} >> id:chat-back`)).toBe(1);
  expect(app.shows(`${OUT} >> text:${SOLO}`)).toBe(true);
  expect(app.shows(`text:${THREAD}`)).toBe(false);
  await app.waitFor(`${PANE} >> text:${THREAD}`);
  await endSlide(app);
  await app.press("id:chat-back");
  await endSlide(app);
  // Empty.
  await app.press("id:chat-solo-thread.summary.done >> text:Weekly notes");
  await slidesAre(app, [...PUSH, ...POP, ...PUSH]);
  expect(app.count(`${PANE} >> text:${SOLO}`)).toBe(0);
  await endSlide(app);
  expect(app.shows("text:Weekly notes")).toBe(true);
  expect(app.shows(`text:${SOLO}`)).toBe(false);
});

test("a thread whose messages fail to load says so in its own pane", async () => {
  const answers = runtime();
  const tasks = answers["GET /proxy:/tasks"] as (request: ApiRequest) => any;
  const { app } = await openSolo({
    api: {
      ...answers,
      "GET /proxy:/tasks": (request: ApiRequest) =>
        (request.uri || "").includes("topic_id=thread-1") ? { status: 400, body: { error: "no history" } } : tasks(request),
    },
  });
  await viaCard(app);
  await slidesAre(app, PUSH);
  await app.waitFor(`${PANE} >> id:chat-load-error`);
  expect(app.count(`${OUT} >> id:chat-load-error`)).toBe(0);
  expect(app.shows(`${OUT} >> text:${SOLO}`)).toBe(true);
});

test("Back while the thread still slides in turns it round; opened again, it turns again and one conversation is left", async () => {
  const { app } = await openSolo();
  await viaCard(app);
  await goingIn(app);
  await app.press(`${PANE} >> id:chat-back`);
  await app.waitUntil(() => slides(app).length === 4);
  expect(app.shows(`${OUT} >> text:${THREAD}`)).toBe(true);
  expect(app.shows(`${PANE} >> text:${SOLO}`)).toBe(true);
  // Into another thread, from the Solo coming back: the place going out takes it.
  await app.press("id:chat-solo-thread.summary.done >> text:Weekly notes");
  await app.waitUntil(() => slides(app).length === 6);
  await app.waitFor(`${PANE} >> text:Notes in the second thread.`);
  expect(app.count(`text:${THREAD}`)).toBe(0);
  expect(app.shows(`${OUT} >> text:${SOLO}`)).toBe(true);
  await endSlide(app);
  expect(app.shows("text:Notes in the second thread.")).toBe(true);
});

test("drafts stay with their conversation, also part-way", async () => {
  const { app } = await openSolo();
  await app.type("id:chat-composer-input", "for Solo");
  await viaCard(app);
  await goingIn(app);
  expect(app.value(`${OUT} >> id:chat-composer-input`)).toBe("for Solo");
  expect(app.value(`${PANE} >> id:chat-composer-input`)).toBe("");
  await endSlide(app);
  await app.type("id:chat-composer-input", "for the thread");
  await app.press("id:chat-back");
  // (With the field focused the first press only lowers a touch keyboard.)
  if (app.count("id:chat-conversation-pane-out.paper") === 0) await app.press("id:chat-back");
  await goingBack(app);
  expect(app.value(`${PANE} >> id:chat-composer-input`)).toBe("for Solo");
  expect(app.value(`${OUT} >> id:chat-composer-input`)).toBe("for the thread");
});

test("a direct entry does not slide; Back from it in Solo mode slides it out to Solo", async () => {
  const { app } = await openConsole({ width: 390, height: 844, location: "/e/default/chat/thread-1", kv: SOLO_MODE, api: runtime(), slowSlides: true });
  await app.waitFor(`text:${THREAD}`);
  await app.wait(PANE_ARRIVAL_MS + 100);
  expect(slides(app)).toEqual([]);
  await app.press("id:chat-back");
  await slidesAre(app, POP);
  await app.waitFor(`${PANE} >> text:${SOLO}`);
  expect(app.shows(`${OUT} >> text:${THREAD}`)).toBe(true);
});

test("a direct entry left for the topic list goes out as the conversation it is; Solo opened after it slides as ever", async () => {
  const { app } = await openConsole({ width: 390, height: 844, location: "/e/default/chat/topic-1", api: runtime(), slowSlides: true });
  await app.waitFor("text:Try Lisbon.");
  await app.wait(PANE_ARRIVAL_MS + 100);
  await app.press("id:chat-back");
  await slidesAre(app, POP);
  expect(app.count(PANE)).toBe(1);
  expect(app.count(OUT)).toBe(0);
  expect(app.shows("text:Try Lisbon.")).toBe(true);
  await app.setViewport(390, 842);
  await app.waitFor(PANE, { state: "gone" });
  await step(app, "/e/default/chat/_solo");
  await app.waitFor(`${PANE} >> text:${SOLO}`);
  await app.setViewport(390, 841);
  await viaChip(app);
  await app.waitFor(`${PANE} >> text:${THREAD}`);
  await slidesAre(app, [...POP, ...PUSH, ...PUSH]);
  expect(app.shows(`${OUT} >> text:${SOLO}`)).toBe(true);
});

test("Topics' own list and topics slide as they did; another topic opened in place moves nothing", async () => {
  const { app } = await openConsole({ width: 390, height: 844, location: "/e/default/chat", api: runtime(), slowSlides: true });
  await app.waitFor("id:chat-topic-sidebar >> text:Trip plans");
  await app.wait(PANE_ARRIVAL_MS + 100);
  await app.press("id:chat-topic-sidebar >> text:Trip plans");
  await slidesAre(app, PUSH);
  expect(app.count(PANE)).toBe(1);
  expect(app.count(OUT)).toBe(0);
  await app.setViewport(390, 840);
  await app.waitFor("id:chat-topic-sidebar", { state: "gone" });
  // A history step between two topics that are not Solo.
  await step(app, "/e/default/chat/thread-1");
  await app.waitFor(`text:${THREAD}`);
  expect(slides(app)).toEqual(PUSH);
});

test("the mode changed after a return keeps nothing of it: a topic from the list leads back to the list", async () => {
  const { app } = await openSolo();
  await viaCard(app);
  await goingIn(app);
  await endSlide(app);
  await app.press("id:chat-back");
  await goingBack(app);
  await endSlide(app);
  await app.press("id:chat-mode-menu-trigger");
  await app.waitFor("text:/^Topics$/");
  await app.press("text:/^Topics$/");
  // Solo stays open, now over the list; changing the mode moved nothing.
  await app.waitFor("id:chat-back");
  expect(slides(app)).toEqual([...PUSH, ...POP]);
  await app.press("id:chat-back");
  await app.waitFor("id:chat-topic-sidebar >> text:Trip plans");
  await app.setViewport(390, 810);
  await app.waitFor(PANE, { state: "gone" });
  const before = slides(app).length;
  await app.press("id:chat-topic-sidebar >> text:Build report");
  await app.waitFor(`${PANE} >> text:${THREAD}`);
  await app.waitUntil(() => slides(app).length === before + 2);
  expect(app.count(OUT)).toBe(0);
  await app.setViewport(390, 809);
  await app.waitFor("id:chat-topic-sidebar", { state: "gone" });
  await app.press("id:chat-back");
  await app.waitFor("id:chat-topic-sidebar >> text:Trip plans");
  expect(slides(app).slice(before)).toEqual([...PUSH, ...POP]);
});

test("reduced motion: the conversations switch at once, the same way", async () => {
  const { app } = await openSolo({ reducedMotion: true });
  await viaCard(app);
  await app.waitFor(`text:${THREAD}`);
  expect(app.count(OUT)).toBe(0);
  expect(app.count(PANE)).toBe(1);
  await app.press("id:chat-back");
  await app.waitFor(`text:${SOLO}`);
  expect(app.count(OUT)).toBe(0);
  expect(slides(app)).toEqual([]);
});

test("a window turned wide part-way ends the slide on the conversation opened; wide windows play none", async () => {
  const { app } = await openSolo();
  await viaCard(app);
  await goingIn(app);
  await app.setViewport(1280, 800);
  await app.waitFor("id:chat-solo-back");
  expect(app.count(OUT)).toBe(0);
  expect(app.shows(`text:${THREAD}`)).toBe(true);
  expect(app.count("id:chat-composer")).toBe(1);
  await app.press("id:chat-solo-back");
  await app.waitFor(`text:${SOLO}`);
  expect(slides(app)).toEqual(PUSH);
  // And narrow again: nothing is left to slide.
  await app.setViewport(390, 844);
  await app.waitFor(`${PANE} >> text:${SOLO}`);
  expect(app.count(OUT)).toBe(0);
  expect(slides(app)).toEqual(PUSH);
});

for (const platform of ["android", "ios"] as const) {
  test(`on ${platform}: the thread slides in, and the way back there slides it out once`, async () => {
    const { app } = await openSolo({ platform });
    const at = () => String(app.storage()[MOBILE_LOCATION_KEY] || "");
    await viaCard(app);
    await goingIn(app);
    await app.waitUntil(() => at() === "/e/default/chat/thread-1");
    await endSlide(app);
    if (platform === "android") {
      await app.back();
    } else {
      // A drag that is not from the edge starts nothing.
      await app.drag("id:chat-composer-input", { x: 160 });
      expect(slides(app)).toEqual(PUSH);
      await app.press("id:chat-back");
    }
    await goingBack(app);
    await app.waitUntil(() => at() === "/e/default/chat/_solo");
    if (platform === "android") {
      // The thread going out takes no Back: Solo is the first screen, and Back is the system's.
      await expect(app.back()).rejects.toMatchObject({ code: "ERR_NSH_TEST_NO_BACK" });
      expect(at()).toBe("/e/default/chat/_solo");
      expect(slides(app)).toEqual([...PUSH, ...POP]);
    }
    await endSlide(app);
  });
}

test("Back that closes something of the thread's does not start a slide", async () => {
  const { app } = await openSolo({ platform: "android" });
  await viaCard(app);
  await goingIn(app);
  await endSlide(app);
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("text:Pinned");
  await app.back();
  await app.waitFor("text:Pinned", { state: "gone" });
  expect(slides(app)).toEqual(PUSH);
  expect(app.shows(`text:${THREAD}`)).toBe(true);
  await app.back();
  await goingBack(app);
});

test("a held view reads what it last read, per thing asked about, and does nothing", () => {
  let live = true;
  let value = 1;
  const done: string[] = [];
  const a = { name: "a" };
  const source = { read: () => value, about: (item: object) => `${(item as any).name}${value}`, act: (what: string) => done.push(what), part: { go: () => done.push("go"), n: () => value }, plain: 7 };
  const view = heldView(source, () => live, { actions: ["act"], parts: { part: { actions: ["go"] } } });
  expect([view.read(), view.about(a), view.part.n(), view.plain]).toEqual([1, "a1", 1, 7]);
  view.act("x");
  live = false;
  value = 2;
  view.act("y");
  view.part.go();
  expect([view.read(), view.about(a), view.part.n()]).toEqual([1, "a1", 1]);
  expect(done).toEqual(["x"]);
  live = true;
  expect([view.read(), view.about(a), view.part.n()]).toEqual([2, "a2", 2]);
});
