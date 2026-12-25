// Solo mode (lib/stores/chatModeStore.js): the chat page is Solo's conversation and the work threads
// it started, and Topics mode is the topic list as it always was; one or the other, chosen on this
// device. In Solo mode the navigation's item is named Solo, the page opens on Solo with its dashboard at
// the conversation's right (tests/chat-solo-dashboard.test.tsx), the same dashboard is the list at the
// left of an open thread (tests/chat-solo-columns.test.tsx), and on a phone Solo is the page itself,
// with its dashboard in a sheet.
import { expect, test } from "nsh/test";
import { openConsole, type ApiHandler, type ApiRequest } from "./harness";
import { openGroups } from "./soloWorkStub";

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
/** The dashboard is there, with its groups, and the other threads (shut at first) opened. */
async function dashboardShown(app: App, part = "id:chat-solo-dashboard") {
  await app.waitFor(`${part} >> id:solo-group-other`);
  await openGroups(app, ["other"]);
}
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
  expect(app.shows("id:chat-topics-title >> id:chat-mode-menu-icon.PhChats")).toBe(true);
  expect(app.count("id:chat-mode-menu-trigger >> text:/./")).toBe(0);
  expect(app.shows("id:chat-topic-sidebar >> text:Trip plans")).toBe(true);
  expect(app.shows("id:chat-topic-sidebar >> text:Build report")).toBe(true);
  expect(app.count("id:chat-topic-row-_solo")).toBe(0);
  expect(app.shows("id:nav-chat >> text:Topics")).toBe(true);
});

test("Solo mode on a desktop: the island at the top left opens the mode menu, and Topics goes to the list", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("text:Solo answers here.");
  await app.press("id:chat-mode-menu-trigger");
  await app.waitFor("id:chat-mode-menu-option-topics");
  expect(app.shows("id:chat-mode-menu-tail")).toBe(true);
  await app.press("id:chat-mode-menu-option-topics");
  await app.waitFor("id:chat-topic-sidebar >> text:Trip plans");
  expect(kept(app).at(-1)).toBe("topics");
  // The list's own head has the menu from there on: no island over a topic.
  expect(app.count("id:chat-mode-island")).toBe(0);
});

test("Solo mode on a desktop: the page opens on Solo, the navigation says Solo, and the list holds its threads only", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("text:Solo answers here.");
  expect(lastLocation(app).endsWith("/chat/_solo")).toBe(true);
  expect(app.shows("id:nav-chat >> text:Solo")).toBe(true);
  await dashboardShown(app);
  await app.waitFor("id:chat-solo-dashboard >> text:Build report");
  expect(app.count("id:chat-topic-sidebar")).toBe(0);
  // Solo's dashboard is not the topic list: no title, view toggle or New.
  expect(app.count("id:chat-topics-title")).toBe(0);
  // The mode menu is an icon capsule at the page's top left corner, as in the phone's
  // bar: opposite the toolbar pill, as tall, and clear of it.
  expect(app.shows("id:chat-mode-menu-trigger >> id:chat-mode-menu-icon.PhUserCircle")).toBe(true);
  expect(app.count("id:chat-mode-menu-trigger >> text:/./")).toBe(0);
  const island = app.layout("id:chat-mode-menu-trigger")!;
  const page = app.layout("id:chat-page")!;
  const pill = app.layout("id:chat-toolbar")!;
  expect([island.x - page.x, island.y, island.height]).toEqual([12, pill.y, pill.height]);
  expect(island.x + island.width).toBeLessThan(pill.x);
  expect(app.count("id:chat-topics-view-agents")).toBe(0);
  expect(app.count("id:chat-topic-new")).toBe(0);
  // Nothing else of the topic list: not the other topics, not Solo as a row.
  expect(app.count("text:Trip plans")).toBe(0);
  expect(app.count("id:chat-topic-row-_solo") + app.count("id:solo-thread-_solo")).toBe(0);
  // On Solo itself there is nowhere to go back to: no back button, and Solo's own row is not shown.
  expect(app.count("id:chat-solo-back")).toBe(0);
  expect(app.count("id:solo-home")).toBe(0);
});

test("a thread opened from the dashboard has the dashboard at its left, with Solo's row as the way back", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("text:Solo answers here.");
  await dashboardShown(app);
  await app.waitFor("id:solo-thread-thread-1");
  await app.press("id:solo-thread-thread-1");
  await app.waitFor("text:Working in the thread.");
  expect(lastLocation(app).endsWith("/chat/thread-1")).toBe(true);
  // The dashboard stays, with the same threads; no topic list takes its place, and nothing of one.
  expect(app.shows("id:chat-solo-dashboard >> text:Build report")).toBe(true);
  expect(app.count("id:chat-topic-sidebar")).toBe(0);
  expect(app.count("id:chat-topics-title")).toBe(0);
  expect(app.count("id:chat-mode-menu-trigger")).toBe(0);
  expect(app.count("id:chat-topics-view-agents")).toBe(0);
  expect(app.count("id:chat-topic-new")).toBe(0);
  expect(app.count("id:chat-solo-back")).toBe(0);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  expect(lastLocation(app).endsWith("/chat/_solo")).toBe(true);
  expect(app.shows("id:chat-solo-dashboard >> text:Build report")).toBe(true);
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
  // A round toggle in the bar's pill, named for what it opens.
  expect(app.shows("id:chat-toolbar")).toBe(true);
  expect(app.count("label:Solo dashboard")).toBe(1);
  expect(app.count("id:chat-solo-threads-button >> text:/./")).toBe(0);
  // It opens Solo's dashboard as a sheet: both sections, and the threads' rows with their second line.
  await app.press("id:chat-solo-threads-button");
  await dashboardShown(app, "id:chat-solo-threads");
  await app.waitFor("id:chat-solo-threads >> id:solo-thread-thread-1");
  expect(app.count("role:dialog")).toBe(1);
  expect(app.count("id:chat-solo-threads >> id:solo-threads-section")).toBe(1);
  expect(app.count("id:chat-solo-threads >> id:solo-jobs-section")).toBe(1);
  expect(app.count("id:chat-solo-threads >> id:solo-thread-thread-1-note")).toBe(1);
  expect(app.shows("id:chat-solo-threads >> id:solo-thread-thread-1 >> text:Build report")).toBe(true);
  await app.press("id:chat-solo-threads >> id:solo-thread-thread-1");
  await app.waitFor("id:chat-solo-threads", { state: "gone" });
  await app.waitFor("text:Working in the thread.");
  // A thread is a conversation over Solo: Back returns there, and the navigation is away.
  await app.waitFor("id:chat-back");
  // (Solo, with its button, slides out from under it.)
  await app.waitFor("id:chat-solo-threads-button", { state: "gone" });
  await app.press("id:chat-back");
  await app.waitFor("text:Solo answers here.");
  await app.waitFor("id:chat-back", { state: "gone" });
});

const PANEL_KEY = "mistermorph_console_workspace_sidebar_open_v1";
/** What the app kept of the workspace panel, in order (`morph.kv.set`; the Android app's own storage has none). */
const panelKept = (app: App) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === PANEL_KEY)
    .map((call) => String((call.data as any)?.value));
const sheetShown = (app: App) => app.count("id:chat-workspace-panel") > 0;

test("a phone comes back from a thread to Solo with the workspace sheet shut, by the bar's arrow", async () => {
  // A thread's address, with the panel kept open: the sheet is over the thread.
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/thread-1", kv: { ...SOLO, [PANEL_KEY]: "true" }, api: runtime() });
  await app.waitFor("text:Working in the thread.");
  await app.waitFor("id:chat-workspace-panel");
  expect(panelKept(app)).toEqual([]);
  // The sheet's scrim covers the bar: Back shuts the sheet, then the arrow goes to Solo.
  await app.back();
  await app.waitFor("id:chat-workspace-panel", { state: "gone" });
  expect(app.shows("text:Working in the thread.")).toBe(true);
  expect(panelKept(app)).toEqual(["false"]);
  await app.press("id:chat-back");
  await app.waitFor("text:Solo answers here.");
  expect(sheetShown(app)).toBe(false);
  expect(panelKept(app)).toEqual(["false"]);
  // The sheet still opens over Solo, and stays until it is closed.
  await app.waitFor("id:chat-back", { state: "gone" });
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  await app.wait(400);
  expect(sheetShown(app)).toBe(true);
  expect(panelKept(app)).toEqual(["false", "true"]);
});

test("a phone coming back to Solo keeps the panel as shut also when it was not open", async () => {
  const { app } = await openConsole({ ...PHONE, location: "/e/default/chat/thread-1", kv: SOLO, api: runtime() });
  await app.waitFor("text:Working in the thread.");
  expect(panelKept(app)).toEqual([]);
  await app.press("id:chat-back");
  await app.waitFor("text:Solo answers here.");
  expect(panelKept(app)).toEqual(["false"]);
});

test("Android's Back from a thread clears the panel too", async () => {
  const { app } = await openConsole({ platform: "android", location: "/e/default/chat/thread-1", kv: SOLO, api: runtime() });
  await app.waitFor("text:Working in the thread.");
  await app.waitFor("id:chat-back");
  expect(app.storage()[PANEL_KEY]).toBe(undefined);
  await app.back();
  await app.waitFor("text:Solo answers here.");
  expect(sheetShown(app)).toBe(false);
  expect(app.storage()[PANEL_KEY]).toBe("false");
});

test("Solo opened on a phone has the workspace sheet shut, whatever was kept, in both modes", async () => {
  for (const [location, kv] of [
    ["/e/default/chat", SOLO],
    ["/e/default/chat/_solo", SOLO],
    ["/e/default/chat/_solo", {}],
  ] as const) {
    const { app } = await openConsole({ ...PHONE, location, kv: { ...kv, [PANEL_KEY]: "true" }, api: runtime() });
    await app.waitFor("text:Solo answers here.");
    await app.wait(400);
    expect(sheetShown(app)).toBe(false);
    expect(panelKept(app).at(-1)).toBe("false");
  }
});

test("the panel kept open stays so on a wide window: on Solo, back from a thread, and as the window narrows", async () => {
  const { app } = await openConsole({ location: "/e/default/chat/thread-1", kv: { ...SOLO, [PANEL_KEY]: "true" }, api: runtime() });
  await app.waitFor("text:Working in the thread.");
  await app.waitFor("id:chat-right-panel");
  // Beside the thread both stand: the dashboard at its left, the panel at its right.
  expect(app.count("id:chat-solo-dashboard")).toBe(1);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await app.wait(400);
  expect(app.count("id:chat-right-panel")).toBe(1);
  // At Solo's right one column stands at a time: the panel, kept open, is the one.
  expect(app.count("id:chat-solo-dashboard")).toBe(0);
  await app.setViewport(PHONE.width, PHONE.height);
  await app.waitFor("id:chat-solo-threads-button");
  expect(panelKept(app)).toEqual([]);
});

test("the mode is chosen in Settings and in the phone's bar, and kept on the device", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/general", api: runtime() });
  // A row as the theme's: the current mode, and a dialog with the mode menu's two cards.
  await app.waitFor("id:settings-chat-mode-row");
  expect(app.shows("id:settings-chat-mode >> text:Topics")).toBe(true);
  expect(app.count("id:settings-chat-mode-option-solo")).toBe(0);
  await app.press("id:settings-chat-mode-row");
  await app.waitFor("id:settings-chat-mode-option-solo");
  expect(app.shows("id:settings-chat-mode-option-topics >> text:Topics")).toBe(true);
  await app.press("id:settings-chat-mode-option-solo >> text:Solo");
  await app.press("id:settings-chat-modes >> label:Close");
  await app.waitFor("id:settings-chat-modes", { state: "gone" });
  expect(app.shows("id:settings-chat-mode >> text:Solo")).toBe(true);
  await app.waitFor("id:nav-chat >> text:Solo");
  expect(kept(app)).toEqual(["solo"]);
  // And back, from the menu beside Solo's name in the phone's bar.
  const chat = await openConsole({ ...PHONE, location: "/e/default/chat", kv: SOLO, api: runtime() });
  await chat.app.waitFor("id:chat-mode-menu-trigger");
  await chat.app.press("id:chat-mode-menu-trigger");
  await chat.app.waitFor("text:/^Topics$/");
  await chat.app.press("text:/^Topics$/");
  await chat.app.waitUntil(() => kept(chat.app).at(-1) === "topics");
  await chat.app.waitFor("id:chat-topic-sidebar >> text:Trip plans");
});

test("the list beside an open thread is the dashboard: its groups, each thread once with its second line", async () => {
  const older = new Date(Date.now() - 3 * 86_400_000).toISOString();
  const topics = [
    ...TOPICS,
    { id: "thread-2", title: "Weekly summary", created_at: T0, updated_at: T0, started_from: "_solo" },
    { id: "thread-3", title: "Backup check", created_at: T0, updated_at: T0, started_from: "_solo" },
    { id: "thread-4", title: "Old notes", created_at: older, updated_at: older, started_from: "_solo" },
  ];
  const { app } = await openConsole({
    location: "/e/default/chat/thread-1",
    kv: SOLO,
    api: {
      ...runtime(topics),
      "GET /proxy:/topics/activity": {
        body: {
          topics: [
            { id: "thread-2", status: "running", running: 1 },
            { id: "thread-3", status: "waiting", running: 1, waiting: 1 },
          ],
        },
      },
    },
  });
  await app.waitFor("text:Working in the thread.");
  await app.waitFor("id:chat-solo-dashboard >> id:solo-thread-thread-3");
  await openGroups(app, ["working", "other"]);
  const texts = app.texts();
  const at = (text: string) => texts.indexOf(text);
  // The dashboard's groups, not a flat list: what waits, what works, then the others.
  expect(app.count("id:chat-topic-sidebar")).toBe(0);
  expect(at("Wait for you")).toBeGreaterThan(-1);
  expect(at("Wait for you")).toBeLessThan(at("Backup check"));
  expect(at("Backup check")).toBeLessThan(at("Working"));
  expect(at("Working")).toBeLessThan(at("Weekly summary"));
  expect(at("Weekly summary")).toBeLessThan(at("Build report"));
  expect(at("Build report")).toBeLessThan(at("Old notes"));
  expect(texts.filter((text) => text === "Backup check").length).toBe(1);
  // The second line: the state while it waits or runs, else when the thread last changed.
  expect(texts[at("Backup check") + 1]).toBe("Waiting for your answer");
  expect(texts[at("Weekly summary") + 1]).toBe("Running");
  expect(app.count("id:solo-thread-thread-1-note")).toBe(1);
  expect(app.count("id:solo-thread-thread-4-note")).toBe(1);
  // Every row here is one of Solo's threads: none is marked as such.
  expect(app.count("id:chat-topic-from-solo-thread-1")).toBe(0);
});

test("the dashboard toggle beside the panel toggle hides and shows Solo's dashboard, kept on the device", async () => {
  const dashboardKept = (app: App) =>
    app.host
      .calls()
      .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.chat.soloDashboard")
      .map((call) => String((call.data as any)?.value));
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("id:chat-solo-dashboard");
  await app.press("id:chat-solo-dashboard-toggle");
  await app.waitFor("id:chat-solo-dashboard", { state: "gone" });
  expect(dashboardKept(app)).toEqual(["false"]);
  // The conversation stays, and so does the toggle.
  expect(app.shows("text:Solo answers here.")).toBe(true);
  await app.press("id:chat-solo-dashboard-toggle");
  await app.waitFor("id:chat-solo-dashboard");
  expect(dashboardKept(app)).toEqual(["false", "true"]);

  // Shut on this device: it opens shut beside Solo, with its toggle. Beside a thread it stands
  // all the same (the page's list, with the way back), and has no toggle.
  const shut = await openConsole({ location: "/e/default/chat", kv: { ...SOLO, "mistermorph.chat.soloDashboard": "false" }, api: runtime() });
  await shut.app.waitFor("text:Solo answers here.");
  expect(shut.app.count("id:chat-solo-dashboard")).toBe(0);
  expect(shut.app.count("id:chat-solo-dashboard-toggle")).toBe(1);
  const thread = await openConsole({ location: "/e/default/chat/thread-1", kv: { ...SOLO, "mistermorph.chat.soloDashboard": "false" }, api: runtime() });
  await thread.app.waitFor("text:Working in the thread.");
  await thread.app.waitFor("id:chat-solo-dashboard");
  expect(thread.app.count("id:chat-topic-sidebar")).toBe(0);
  expect(thread.app.count("id:solo-home")).toBe(1);
  expect(thread.app.count("id:chat-solo-dashboard-toggle")).toBe(0);
  // The toggle is the dashboard's: not in Topics mode, not on a phone.
  const topicsMode = await openConsole({ location: "/e/default/chat/_solo", api: runtime() });
  await topicsMode.app.waitFor("text:Solo answers here.");
  expect(topicsMode.app.count("id:chat-solo-dashboard-toggle")).toBe(0);
  const phone = await openConsole({ ...PHONE, location: "/e/default/chat", kv: SOLO, api: runtime() });
  await phone.app.waitFor("text:Solo answers here.");
  expect(phone.app.count("id:chat-solo-dashboard-toggle")).toBe(0);
});

test("the two toggles are one toolbar pill; one column at a time, and opening one closes the other", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", kv: SOLO, api: runtime() });
  await app.waitFor("id:chat-solo-dashboard");
  await app.waitFor("id:chat-workspace-toggle");
  const inPill = () => [app.count("id:chat-toolbar >> id:chat-solo-dashboard-toggle"), app.count("id:chat-toolbar >> id:chat-workspace-toggle")];
  const all = () => [app.count("id:chat-toolbar"), app.count("id:chat-solo-dashboard-toggle"), app.count("id:chat-workspace-toggle")];
  const columns = () => [app.count("id:chat-solo-dashboard"), app.count("id:chat-right-panel")];
  const keptAs = (key: string) =>
    app.host
      .calls()
      .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === key)
      .map((call) => String((call.data as any)?.value))
      .at(-1);
  expect(inPill()).toEqual([1, 1]);
  expect(all()).toEqual([1, 1, 1]);
  expect(columns()).toEqual([1, 0]);
  // The workspace panel takes the dashboard's place, and the dashboard is shut, not waiting under it.
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-right-panel");
  await app.waitFor("id:chat-solo-dashboard", { state: "gone" });
  expect(keptAs("mistermorph.chat.soloDashboard")).toBe("false");
  // The open panel has no toggle of its own in its tab row: the pill's is the one.
  expect(inPill()).toEqual([1, 1]);
  expect(all()).toEqual([1, 1, 1]);
  // And the dashboard takes the panel's.
  await app.press("id:chat-solo-dashboard-toggle");
  await app.waitFor("id:chat-solo-dashboard");
  await app.waitFor("id:chat-right-panel", { state: "gone" });
  expect(keptAs("mistermorph_console_workspace_sidebar_open_v1")).toBe("false");
  expect(keptAs("mistermorph.chat.soloDashboard")).toBe("true");
  // Shut, neither stands.
  await app.press("id:chat-solo-dashboard-toggle");
  await app.waitFor("id:chat-solo-dashboard", { state: "gone" });
  expect(columns()).toEqual([0, 0]);
  expect(all()).toEqual([1, 1, 1]);

  // Both kept open from before: the workspace panel is the one shown.
  const both = await openConsole({
    location: "/e/default/chat",
    kv: { ...SOLO, mistermorph_console_workspace_sidebar_open_v1: "true" },
    api: runtime(),
  });
  await both.app.waitFor("id:chat-right-panel");
  expect(both.app.count("id:chat-solo-dashboard")).toBe(0);

  // Beside a thread the pill holds the panel's toggle alone, and there the two stand together:
  // the dashboard is at the thread's left, the panel at its right.
  const thread = await openConsole({ location: "/e/default/chat/thread-1", kv: SOLO, api: runtime() });
  await thread.app.waitFor("text:Working in the thread.");
  await thread.app.waitFor("id:chat-workspace-toggle");
  expect(thread.app.count("id:chat-toolbar >> id:chat-workspace-toggle")).toBe(1);
  expect(thread.app.count("id:chat-solo-dashboard-toggle")).toBe(0);
  await thread.app.press("id:chat-workspace-toggle");
  await thread.app.waitFor("id:chat-right-panel");
  expect(thread.app.count("id:chat-solo-dashboard")).toBe(1);
  expect(thread.app.count("id:chat-right-panel")).toBe(1);
});
