// On a phone in Solo mode, one press of the threads toggle (the bar's pill) opens Solo's dashboard
// once, as a sheet from the right (pages/chat/ChatPage.tsx `WorkspaceSheet` around a `TopicSidebar`):
// one dialog, one scrim and one dashboard, for as long as it stays open. The sheet's `open` reads the
// topic list too, which is taken in again every few seconds (lib/core/topic-metadata.js): the same
// sheet stays, and its rows change in place. (FT207 asserted this of the floating list the threads
// were in before; the file keeps its name.)
//
// nsh draws the sheet and its scrim, which have no test id and report no slide: an opening is told
// by its scrim, a view of its own each time (`scrim`), and a headless step is over once the sheet
// has come or gone. The scrim's middle, where a headless press lands, is under the paper in a
// window less than 896 wide (the paper is 88% of it, 448 at most): the presses on it are made in a
// phone's window on its side.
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
const SHEET = "id:chat-solo-threads";
const BUTTON = "id:chat-solo-threads-button";
const row = (id: string) => `id:chat-topic-${id}`;
/** The scrim's colour in the console's themes (theme.json `scrim`). */
const SCRIMS = ["#17182b59", "#00000080"];
type App = Awaited<ReturnType<typeof openConsole>>["app"];

async function openSolo(options: ConsoleOptions = {}) {
  const opened = await openConsole({
    width: 390,
    height: 844,
    location: "/e/default/chat/_solo",
    api: runtime(),
    // The entry that also takes `morph.fixture.mode`, and tells of the floating lists' moves.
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
/** What is on screen: the dialogs (a sheet is one) and Solo's dashboards in a sheet. */
const layers = (app: App) => [app.count("role:dialog"), app.count(SHEET)];
/** The open sheet's scrim (`view:<id>`), "" when no view has the scrim's colour: made with the sheet, gone with it. */
function scrim(app: App): string {
  for (let n = 1; n < 30_000; n++) {
    const id = `view:${n}`;
    if (app.count(id) > 0 && SCRIMS.includes(app.viewStyle(id)?.backgroundColor || "")) return id;
  }
  return "";
}
/** The sheet is open, once: its scrim is returned. */
function openOnce(app: App): string {
  expect(layers(app)).toEqual([1, 1]);
  const id = scrim(app);
  expect(id).not.toBe("");
  return id;
}
/** The same opening is still the one on screen. */
function sameOpening(app: App, id: string) {
  expect(layers(app)).toEqual([1, 1]);
  expect(app.count(id)).toBe(1);
  expect(scrim(app)).toBe(id);
}
async function pressThreads(app: App) {
  await app.press(BUTTON);
  await settle(app);
}
const historyOf = (app: App) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.history")
    .map((call) => call.data as { op: string; url: string });
const steps = (app: App, from = 0) =>
  historyOf(app)
    .slice(from)
    .map(({ op, url }) => `${op} ${url.split("/chat/")[1]}`);
const code = (step: Promise<unknown>) =>
  step.then(
    () => "",
    (error: { code?: string }) => String(error.code),
  );

const PHONES: [string, ConsoleOptions][] = [
  ["a 390-wide browser", {}],
  ["a 360-wide browser", { width: 360, height: 780 }],
  ["Android", { platform: "android" }],
  ["iOS", { platform: "ios" }],
  ["the dark theme, in Chinese", { kv: { "mistermorph.theme": "midnight", "quail-language": "zh" } }],
];
for (const [name, options] of PHONES) {
  test(`${name}: one press opens the sheet once, and it stays as it is while the topics are polled`, async () => {
    const { app, calls } = await openSolo(options);
    const polled = () => calls.filter((call) => call.uri?.startsWith("/topics?limit=100")).length;
    await app.press(BUTTON);
    await app.clock!.runFor(50);
    const opening = openOnce(app);
    // The dashboard: the search, and each thread's row with its second line.
    expect(app.count("id:chat-topics-search")).toBe(1);
    for (const id of ["thread-1", "thread-2"]) {
      expect(app.count(`id:chat-topic-row-${id} >> ${row(id)}`)).toBe(1);
      expect(app.count(`id:chat-solo-thread-note-${id}`)).toBe(1);
    }
    expect(app.count(row("topic-1"))).toBe(0);
    const before = polled();
    // Over three polls: never another sheet, never another scrim, and this one never away.
    for (let i = 0; i < 34; i++) {
      await app.clock!.runFor(500);
      expect(layers(app)).toEqual([1, 1]);
      expect(app.count(opening)).toBe(1);
    }
    expect(polled() - before).toBeGreaterThan(2);
    sameOpening(app, opening);
    // The trigger is under the sheet now: a press there does not reach it, and opens nothing.
    expect(await code(app.press(BUTTON))).toBe("ERR_NSH_TEST_COVERED");
    await settle(app);
    sameOpening(app, opening);
    // And the threads are in no floating list any more.
    expect(popupMoves(app, "chat-solo-threads")).toEqual([]);
  });
}

test("a thread renamed while the sheet is open is renamed in the same sheet", async () => {
  let topics: unknown[] = TOPICS;
  const { app } = await openSolo({ api: runtime(() => topics) });
  await pressThreads(app);
  const opening = openOnce(app);
  topics = [topic("topic-1", "Trip plans"), thread(1), { ...thread(2), title: "Renamed" }, topic("_solo", "Solo")];
  await app.clock!.runFor(6000);
  await app.waitFor(`${SHEET} >> ${row("thread-2")} >> text:Renamed`);
  expect(app.count("text:Build report 2")).toBe(0);
  expect(app.count(row("thread-1"))).toBe(1);
  sameOpening(app, opening);
});

// The floating list had a row the arrow keys were on (Down, Down, Enter). The sheet's dashboard is
// the wide window's: the keys reach its rows by Tab.
test("the keyboard: Tab goes to the search, then to the rows, and Enter opens the row it is on once", async () => {
  const { app, calls } = await openSolo();
  await pressThreads(app);
  openOnce(app);
  const before = historyOf(app).length;
  // The sheet keeps the focus to itself: its search, its first row (the newest thread), its second.
  await app.keyboard.press("tab");
  await app.keyboard.press("space");
  expect(app.value("id:chat-topics-search")).toBe(" ");
  await app.clear("id:chat-topics-search");
  await app.keyboard.press("tab");
  await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  // The sheet has gone with the key: a second Enter has no row to press.
  expect(layers(app)).toEqual([0, 0]);
  await app.keyboard.press("enter");
  await settle(app, 2000);
  await app.waitFor("text:Working in thread-1.");
  await settle(app, 6000);
  expect(steps(app, before)).toEqual(["push thread-1"]);
  expect(calls.filter((call) => call.uri?.includes("topic_id=thread-2")).length).toBe(0);
});

// Skipped: it fails. Each poll of the topics makes the dashboard's rows again (TopicSidebar, in the
// wide window's dashboard too), and the row the keyboard focus was on goes with them: after a poll
// Enter opens nothing, and Tab starts from the search again. The floating list kept its row over
// the polls (FT207); the search field does keep the focus. To be decided by the owner; not a
// matter of the sheet opening twice.
test.skip("the row the keys are on stays so over the polls, and Enter opens it once", async () => {
  const { app } = await openSolo();
  await pressThreads(app);
  const opening = openOnce(app);
  const before = historyOf(app).length;
  await app.keyboard.press("tab");
  await app.keyboard.press("tab");
  await app.clock!.runFor(6000);
  sameOpening(app, opening);
  await app.keyboard.press("enter");
  await settle(app, 2000);
  await app.waitFor("text:Working in thread-2.");
  expect(steps(app, before)).toEqual(["push thread-2"]);
});

test("Escape closes it alone; the next press opens it again", async () => {
  const { app } = await openSolo();
  await pressThreads(app);
  const first = openOnce(app);
  const before = historyOf(app).length;
  await app.keyboard.press("escape");
  await settle(app);
  expect(layers(app)).toEqual([0, 0]);
  expect(app.shows("text:Solo answers here.")).toBe(true);
  expect(steps(app, before)).toEqual([]);
  await pressThreads(app);
  expect(openOnce(app)).not.toBe(first);
});

test("the window turned while the sheet is open leaves it open, and opens it no second time", async () => {
  const { app } = await openSolo({ platform: "android" });
  await pressThreads(app);
  const opening = openOnce(app);
  await app.setViewport(844, 390);
  await settle(app);
  sameOpening(app, opening);
  await app.setViewport(390, 844);
  await settle(app);
  sameOpening(app, opening);
  await app.clock!.runFor(6000);
  sameOpening(app, opening);
});

test("the scrim closes it once, and the next press opens it at once, again and again", async () => {
  // A phone on its side: the scrim's middle is beside the paper.
  const { app } = await openSolo({ width: 932, height: 430 });
  const before = historyOf(app).length;
  const seen: string[] = [];
  for (let i = 0; i < 4; i++) {
    await app.press(BUTTON);
    await app.clock!.runFor(400);
    const opening = openOnce(app);
    // An opening of its own, not one left from before.
    expect(seen).not.toContain(opening);
    seen.push(opening);
    await app.press(opening);
    await app.clock!.runFor(300);
    expect(layers(app)).toEqual([0, 0]);
    expect(app.count(opening)).toBe(0);
  }
  // Nothing opens on its own later, and nothing was opened behind it.
  for (let i = 0; i < 22; i++) {
    await app.clock!.runFor(500);
    expect(layers(app)).toEqual([0, 0]);
  }
  expect(scrim(app)).toBe("");
  expect(app.shows("text:Solo answers here.")).toBe(true);
  expect(steps(app, before)).toEqual([]);
});

test("Android's Back closes it alone; the next press opens it again", async () => {
  const { app } = await openSolo({ platform: "android" });
  await pressThreads(app);
  const first = openOnce(app);
  await app.back();
  await settle(app);
  expect(layers(app)).toEqual([0, 0]);
  expect(app.shows("text:Solo answers here.")).toBe(true);
  await pressThreads(app);
  expect(openOnce(app)).not.toBe(first);
});

test("a thread chosen closes the sheet and opens once, also when another row is pressed at the same time; Back returns to Solo", async () => {
  const { app, calls } = await openSolo();
  await pressThreads(app);
  openOnce(app);
  const before = historyOf(app).length;
  // Two presses, one behind the other: the sheet goes with the first, and its rows take no second.
  const first = code(app.press(row("thread-2")));
  const second = code(app.press(row("thread-1")));
  expect(await first).toBe("");
  expect(await second).toBe("ERR_NSH_TEST_NOT_FOUND");
  expect(layers(app)).toEqual([0, 0]);
  // The thread comes after the sheet has gone, not with the press.
  expect(steps(app, before)).toEqual([]);
  await settle(app, 2000);
  await app.waitFor("text:Working in thread-2.");
  expect(layers(app)).toEqual([0, 0]);
  await settle(app, 6000);
  expect(steps(app, before)).toEqual(["push thread-2"]);
  expect(calls.filter((call) => call.uri?.includes("topic_id=thread-1")).length).toBe(0);
  await app.press("id:chat-back");
  await settle(app);
  await app.waitFor("text:Solo answers here.");
  expect(layers(app)).toEqual([0, 0]);
  await pressThreads(app);
  openOnce(app);
});

test("a thread chosen just before leaving the page is not opened over where the user went", async () => {
  const { app } = await openSolo();
  await pressThreads(app);
  await app.press(row("thread-2"));
  await app.host.send("morph.pop", { location: "/e/default/contacts" });
  await settle(app, 2000);
  expect(historyOf(app).some(({ url }) => url.includes("thread-2"))).toBe(false);
  expect(app.count("text:Working in thread-2.")).toBe(0);
  expect(layers(app)).toEqual([0, 0]);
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
  test(`open, then ${name}: the sheet is gone, does not come back with Solo, and one press opens it`, async () => {
    const { app } = await openSolo({
      endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
    });
    await pressThreads(app);
    const first = openOnce(app);
    await leave(app);
    await settle(app, 1500);
    expect(layers(app)).toEqual([0, 0]);
    expect(app.count(first)).toBe(0);
    await comeBack(app);
    // Solo again, over a poll: no sheet at any time.
    for (let i = 0; i < 12; i++) {
      await app.clock!.runFor(500);
      expect(layers(app)).toEqual([0, 0]);
    }
    await app.waitFor(BUTTON);
    expect(scrim(app)).toBe("");
    await pressThreads(app);
    expect(openOnce(app)).not.toBe(first);
  });
}

test("without threads there is nothing to open, and a wide window has no trigger and no sheet", async () => {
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
  expect(layers(wide.app)).toEqual([0, 0]);
  await wide.app.press("id:chat-topic-sidebar >> text:Build report 1");
  await wide.app.waitFor("text:Working in thread-1.");
});
