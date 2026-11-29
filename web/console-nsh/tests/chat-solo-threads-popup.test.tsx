// FT207: on a phone in Solo mode, one press of Threads opens its list once: one layer, one scrim and
// one slide, for as long as it stays open. The list's `open` reads the topic list too, which is
// taken in again every few seconds (lib/core/topic-metadata.js): each time, the paper went below
// the window and slid in again. Every move of the paper is counted (tests/popupProbeConsole.tsx),
// not only where it ends.
import { expect, test } from "nsh/test";
import { localEndpoint, openConsole, popupMoves, type ApiHandler, type ApiRequest, type ConsoleOptions } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const topic = (id: string, title: string, more: object = {}) => ({ id, title, created_at: T0, updated_at: T0, ...more });
const thread = (n: number) => topic(`thread-${n}`, `Build report ${n}`, { started_from: "_solo" });
const TOPICS = [topic("topic-1", "Trip plans"), thread(1), thread(2), topic("_solo", "Solo")];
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
function runtime(topics: () => unknown[] = () => TOPICS): Record<string, ApiHandler> {
  return {
    "GET /proxy:/topics": () => ({ body: { items: topics() } }),
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const id = /topic_id=([^&]+)/.exec(request.uri || "")?.[1] || "topic-1";
      return { body: { items: [done(`t-${id}`, id, id === "_solo" ? "Solo answers here." : `Working in ${id}.`)] } };
    },
  };
}
const SOLO = { "mistermorph.chatMode": "solo" };
const POPUP = "chat-solo-threads";
const BUTTON = "id:chat-solo-threads-button";
type App = Awaited<ReturnType<typeof openConsole>>["app"];

async function openSolo(options: ConsoleOptions = {}) {
  const opened = await openConsole({
    width: 390,
    height: 844,
    location: "/e/default/chat/_solo",
    api: runtime(),
    popupProbe: true,
    clock: true,
    ...options,
    kv: { ...SOLO, ...(options.kv || {}) },
  });
  await settle(opened.app);
  await opened.app.waitFor(BUTTON);
  return opened;
}
const settle = (app: App, ms = 600) => app.clock!.runFor(ms);
/** The layers on screen: the popup's, its scrim's and its list's. */
const layers = (app: App) => [app.count(`id:${POPUP}`), app.count(`id:${POPUP}-scrim`), app.count(`id:${POPUP}-list`)];
const moves = (app: App) => popupMoves(app, POPUP);
async function pressThreads(app: App) {
  await app.press(BUTTON);
  await settle(app);
}
const historyOf = (app: App) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.history")
    .map((call) => call.data as { op: string; url: string });

const PHONES: [string, ConsoleOptions][] = [
  ["a 390-wide browser", {}],
  ["a 360-wide browser", { width: 360, height: 780 }],
  ["Android", { platform: "android" }],
  ["iOS", { platform: "ios" }],
  ["the dark theme, in Chinese", { kv: { "mistermorph.theme": "midnight", "quail-language": "zh" } }],
];
for (const [name, options] of PHONES) {
  test(`${name}: one press opens the list once, and it stays as it is while the topics are polled`, async () => {
    const { app, calls } = await openSolo(options);
    const polled = () => calls.filter((call) => call.uri?.startsWith("/topics?limit=100")).length;
    await app.press(BUTTON);
    await app.clock!.runFor(50);
    expect(layers(app)).toEqual([1, 1, 1]);
    const before = polled();
    // Through the slide and over three polls: never another layer, never another move.
    for (let i = 0; i < 34; i++) {
      await app.clock!.runFor(500);
      expect(layers(app)).toEqual([1, 1, 1]);
    }
    expect(polled() - before).toBeGreaterThan(2);
    expect(moves(app)).toEqual(["below", "in"]);
    // Another press of the trigger, under the list now, opens nothing.
    await app.press(BUTTON).catch(() => {});
    await settle(app);
    expect(Math.max(...layers(app))).toBeLessThanOrEqual(1);
    expect(moves(app).filter((move) => move === "in").length).toBe(1);
  });
}

test("threads that come, go or are renamed while the list is open change its rows in place", async () => {
  let topics: unknown[] = TOPICS;
  const { app } = await openSolo({ api: runtime(() => topics) });
  await pressThreads(app);
  topics = [topic("topic-1", "Trip plans"), thread(1), { ...thread(2), title: "Renamed" }, topic("_solo", "Solo")];
  await app.clock!.runFor(6000);
  await app.waitFor(`id:${POPUP}-option-thread-2 >> text:Renamed`);
  expect(moves(app)).toEqual(["below", "in"]);
  expect(layers(app)).toEqual([1, 1, 1]);
});

test("the row the keys are on stays so over the polls, and Enter opens it once", async () => {
  const { app } = await openSolo();
  await pressThreads(app);
  await app.keyboard.press("down");
  await app.keyboard.press("down");
  await app.waitFor(`id:${POPUP}-highlighted-thread-1`);
  await app.clock!.runFor(6000);
  expect(app.count(`id:${POPUP}-highlighted-thread-1`)).toBe(1);
  await app.keyboard.press("enter");
  await settle(app, 2000);
  await app.waitFor("text:Working in thread-1.");
  expect(moves(app)).toEqual(["below", "in", "out"]);
});

test("the window turned while the list is open moves it, and opens it no second time", async () => {
  const { app } = await openSolo({ platform: "android" });
  await pressThreads(app);
  await app.setViewport(844, 390);
  await settle(app);
  expect(layers(app)).toEqual([1, 1, 1]);
  await app.setViewport(390, 844);
  await settle(app);
  expect(moves(app)).toEqual(["below", "in"]);
});

test("the scrim closes it once, and the next press opens it at once, again and again", async () => {
  const { app } = await openSolo();
  // It starts below the window; the next times it is there already, where it went out.
  const want: string[] = ["below"];
  for (let i = 0; i < 4; i++) {
    await app.press(BUTTON);
    await app.clock!.runFor(400);
    expect(layers(app)).toEqual([1, 1, 1]);
    await app.press(`id:${POPUP}-scrim`);
    await app.clock!.runFor(300);
    expect(layers(app)).toEqual([0, 0, 0]);
    want.push("in", "out");
    expect(moves(app)).toEqual(want);
  }
  // Nothing opens on its own later, and nothing was opened behind it.
  await app.clock!.runFor(11_000);
  expect(moves(app)).toEqual(want);
  expect(app.shows("text:Solo answers here.")).toBe(true);
});

test("Android's Back closes it alone; the next press opens it again", async () => {
  const { app } = await openSolo({ platform: "android" });
  await pressThreads(app);
  await app.back();
  await settle(app);
  expect(layers(app)).toEqual([0, 0, 0]);
  expect(app.shows("text:Solo answers here.")).toBe(true);
  await pressThreads(app);
  expect(layers(app)).toEqual([1, 1, 1]);
  expect(moves(app)).toEqual(["below", "in", "out", "in"]);
});

test("a thread chosen closes the list and opens once, also when its row is pressed twice; Back returns to Solo", async () => {
  const { app, calls } = await openSolo();
  await pressThreads(app);
  const before = historyOf(app).length;
  await app.host.send("morph.fixture.slowExits", {});
  await app.press(`id:${POPUP}-option-thread-2`);
  // The list is still going out: the next press is not another choice.
  expect(layers(app)).toEqual([1, 1, 1]);
  await app.press(`id:${POPUP}-option-thread-1`);
  await settle(app, 61_000);
  await app.waitFor("text:Working in thread-2.");
  expect(layers(app)).toEqual([0, 0, 0]);
  expect(moves(app)).toEqual(["below", "in", "out"]);
  expect(historyOf(app).slice(before).map(({ op, url }) => `${op} ${url.split("/chat/")[1]}`)).toEqual(["push thread-2"]);
  expect(calls.filter((call) => call.uri?.includes("topic_id=thread-1")).length).toBe(0);
  await app.press("id:chat-back");
  await settle(app);
  await app.waitFor("text:Solo answers here.");
  expect(layers(app)).toEqual([0, 0, 0]);
  await pressThreads(app);
  expect(layers(app)).toEqual([1, 1, 1]);
});

test("a thread chosen just before leaving the page is not opened over where the user went", async () => {
  const { app } = await openSolo();
  await pressThreads(app);
  await app.press(`id:${POPUP}-option-thread-2`);
  await app.host.send("morph.pop", { location: "/e/default/contacts" });
  await settle(app, 2000);
  expect(historyOf(app).some(({ url }) => url.includes("thread-2"))).toBe(false);
  expect(layers(app)).toEqual([0, 0, 0]);
});

const LEAVES: [string, (app: App) => Promise<unknown>, (app: App) => Promise<unknown>][] = [
  ["a wide window", (app) => app.setViewport(1280, 844), (app) => app.setViewport(390, 844)],
  [
    "Topics mode",
    (app) => app.host.send("morph.fixture.mode", { mode: "topics" }),
    (app) => app.host.send("morph.fixture.mode", { mode: "solo" }),
  ],
  [
    "another agent",
    (app) => app.host.send("morph.pop", { location: "/e/ep_other/chat/_solo" }),
    (app) => app.host.send("morph.pop", { location: "/e/ep_console_local/chat/_solo" }),
  ],
  [
    "another page",
    (app) => app.host.send("morph.pop", { location: "/e/default/contacts" }),
    (app) => app.host.send("morph.pop", { location: "/e/default/chat/_solo" }),
  ],
];
for (const [name, leave, comeBack] of LEAVES) {
  test(`open, then ${name}: the list is gone, does not come back with Solo, and one press opens it`, async () => {
    const { app } = await openSolo({
      endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
    });
    await pressThreads(app);
    expect(layers(app)).toEqual([1, 1, 1]);
    await leave(app);
    await settle(app, 1500);
    expect(layers(app)).toEqual([0, 0, 0]);
    await comeBack(app);
    await settle(app, 6000);
    await app.waitFor(BUTTON);
    expect(layers(app)).toEqual([0, 0, 0]);
    const opened = moves(app).filter((move) => move === "in").length;
    expect(opened).toBe(1);
    await pressThreads(app);
    expect(layers(app)).toEqual([1, 1, 1]);
    expect(moves(app).filter((move) => move === "in").length).toBe(2);
  });
}

test("without threads there is nothing to open, and a wide window has no trigger and no list", async () => {
  const none = await openConsole({
    width: 390,
    height: 844,
    location: "/e/default/chat/_solo",
    kv: SOLO,
    api: runtime(() => [topic("topic-1", "Trip plans"), topic("_solo", "Solo")]),
  });
  await none.app.waitFor("text:Solo answers here.");
  expect(none.app.count(BUTTON)).toBe(0);
  const wide = await openConsole({ location: "/e/default/chat/_solo", kv: SOLO, api: runtime() });
  await wide.app.waitFor("text:Solo answers here.");
  expect(wide.app.count(BUTTON)).toBe(0);
  expect(layers(wide.app)).toEqual([0, 0, 0]);
  await wide.app.press("id:chat-topic-sidebar >> text:Build report 1");
  await wide.app.waitFor("text:Working in thread-1.");
});
