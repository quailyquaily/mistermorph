// Solo's dashboard (pages/solo/SoloDashboard.tsx, FT215, FT218): the current threads in three groups
// that fold each on its own, and the jobs at work, in the column beside Solo's conversation and in the phone's sheet.
import { expect, test } from "nsh/test";
import { localEndpoint } from "./harness";
import {
  approving,
  asking,
  at,
  historyOf,
  idle,
  jobTopic,
  lastURL,
  openGroups,
  openSoloWork,
  poll,
  queued,
  run,
  running,
  settle,
  thread,
  topic,
  world,
  type World,
} from "./soloWorkStub";

type App = Awaited<ReturnType<typeof openSoloWork>>["app"];
const PHONE = { width: 390, height: 844 };
const SHEET = "id:chat-solo-threads";
const BUTTON = "id:chat-solo-threads-button";
const row = (id: string) => `id:solo-thread-${id}`;
const job = (id: string) => `id:solo-job-${id}`;
const IDS = ["ask", "approve", "done", "run", "queue", "idle", "failed"];
/** Which of the tests' threads are listed, in their order on screen. */
function listed(app: App, ids = IDS) {
  const shown = ids.filter((id) => app.count(row(id)) === 1);
  for (const id of ids) expect(app.count(row(id))).toBeLessThanOrEqual(1);
  return shown;
}
/** A part's words are there. */
const says = (app: App, part: string, text: string) => app.count(`${part} >> text:${text}`) > 0;
const noteIs = (app: App, id: string, text: string) => expect([id, text, says(app, row(id), text)]).toEqual([id, text, true]);
const GROUPS = ["waiting", "working", "other"];
const heading = (id: string) => `id:solo-group-${id}`;
const panel = (id: string) => `id:solo-group-${id}-panel`;
/** A group's threads, in their order by IDs given. */
const inGroup = (app: App, group: string, ids = IDS) => ids.filter((id) => app.count(`${panel(group)} >> ${row(id)}`) === 1);
/** What each group lists. */
const grouped = (app: App, ids = IDS) => GROUPS.map((group) => inGroup(app, group, ids));
const open = (app: App) => GROUPS.filter((id) => app.count(panel(id)) === 1);
/** The number beside a group's title ("" without one). */
const countOf = (app: App, id: string) => {
  const texts = app.texts();
  const next = texts[texts.indexOf(TITLES[GROUPS.indexOf(id)]) + 1] || "";
  return /^\d+\+?$/.test(next) ? next : "";
};
const fold = async (app: App, id: string) => {
  await app.press(heading(id));
  await settle(app, 300);
};
const TITLES = ["Wait for you", "Working", "Other threads"];
const titles = (app: App, words: readonly string[] = TITLES) => app.texts().filter((text) => words.includes(text));
const noTabs = (app: App) => expect(app.count("role:tab") + app.count("role:tablist")).toBe(0);

function mixed(): World {
  return world({
    topics: [
      topic("plain", "Trip plans", 1),
      thread("ask", "Which city", 2),
      thread("approve", "Deploy it", 3),
      thread("done", "Weekly notes", 4),
      thread("run", "Build report", 5),
      thread("queue", "Later work", 6),
      thread("idle", "Old notes", 7),
      thread("failed", "Broken build", 8),
      jobTopic("backup", "Nightly backup", 9),
    ],
    activity: [
      running("plain"),
      asking("ask"),
      approving("approve"),
      idle("done", "d1", 60),
      running("run"),
      queued("queue"),
      idle("failed"),
      idle("backup"),
    ],
  });
}

test("three groups in this order, the ones that wait and work open and the other shut, no tabs; every thread is in one of them, with its own state", async () => {
  const w = mixed();
  const { app } = await openSoloWork(w);
  await app.waitFor("id:chat-solo-dashboard");
  noTabs(app);
  expect(titles(app)).toEqual(TITLES);
  expect(open(app)).toEqual(["waiting", "working"]);
  expect(grouped(app)).toEqual([["ask", "approve"], ["run"], []]);
  // Shut or open, they say how many they have.
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["2", "1", "4"]);
  await openGroups(app);
  // What had ended before the first look is no completion to view.
  expect(grouped(app)).toEqual([["ask", "approve"], ["run"], ["done", "queue", "idle", "failed"]]);
  listed(app);
  noteIs(app, "ask", "Waiting for your answer");
  noteIs(app, "approve", "Waiting for your approval");
  noteIs(app, "run", "Running");
  noteIs(app, "queue", "Queued");
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["2", "1", "4"]);
  expect(GROUPS.map((id, n) => app.count(`role:button[${TITLES[n]}, ${[2, 1, 4][n]}]`))).toEqual([1, 1, 1]);
  // A completion comes in: the thread moves by itself.
  w.activity = w.activity.map((item) => (item.id === "done" ? idle("done", "d2", 1) : item));
  await poll(app);
  expect(grouped(app)).toEqual([["ask", "approve", "done"], ["run"], ["queue", "idle", "failed"]]);
  listed(app);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["3", "1", "3"]);
  noteIs(app, "done", "Completed, not viewed yet");
  // Nothing but Solo's threads; queued work has neither mark.
  for (const id of ["plain", "_solo", "_cron_backup"]) expect(app.count(row(id))).toBe(0);
  expect(app.count("id:solo-thread-queue-running") + app.count("id:solo-thread-queue-waiting")).toBe(0);
});

test("what waits opens the group and the last of it gone shuts it; the other threads stay shut whatever is in them", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [running("a"), running("b")] });
  const { app } = await openSoloWork(w);
  await app.waitFor(heading("waiting"));
  // Working is open by itself too, with what works in it (FT371).
  expect(open(app)).toEqual(["working"]);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["0", "2", "0"]);
  w.activity = [asking("a"), running("b")];
  await poll(app);
  expect(open(app)).toEqual(["waiting", "working"]);
  expect(grouped(app, ["a", "b"])).toEqual([["a"], ["b"], []]);
  w.activity = [running("a"), queued("b")];
  await poll(app);
  expect(open(app)).toEqual(["working"]);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["0", "1", "1"]);
  // Another group's press is no choice about this one: it still opens and shuts by itself.
  w.activity = [asking("a"), running("b")];
  await poll(app);
  await fold(app, "other");
  expect(open(app)).toEqual(GROUPS);
  w.activity = [running("a"), running("b")];
  await poll(app);
  expect(open(app)).toEqual(["working", "other"]);
  // Opened by the reader with nothing in it, it stays open, with a thread in it and without one again.
  await fold(app, "waiting");
  expect(open(app)).toEqual(GROUPS);
  expect(says(app, panel("waiting"), "Nothing waits for you.")).toBe(true);
  for (const item of [asking("a"), running("a")]) {
    w.activity = [item, running("b")];
    await poll(app);
    expect(open(app)).toEqual(GROUPS);
  }
  // Shut by the reader, it stays shut as more of them wait; Working, with no choice about it, shuts as
  // its last thread leaves.
  await fold(app, "waiting");
  w.activity = [asking("a"), asking("b")];
  await poll(app);
  expect(open(app)).toEqual(["other"]);
  expect(countOf(app, "waiting")).toBe("2");
});

test("what works opens its group as what waits does, and other threads never theirs; shut by the reader it stays shut until another visit", async () => {
  const ids = ["a", "b", "c"];
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2), thread("c", "Gamma", 3)], activity: [running("a"), queued("b"), idle("c")] });
  const { app } = await openSoloWork(w);
  // The first showing, no press: the running thread's row is there.
  await app.waitFor(row("a"));
  expect(open(app)).toEqual(["working"]);
  expect(grouped(app, ids)).toEqual([[], ["a"], []]);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["0", "1", "2"]);
  noteIs(app, "a", "Running");
  // With threads in both, both are open.
  w.activity = [running("a"), asking("b"), idle("c")];
  await poll(app);
  expect(open(app)).toEqual(["waiting", "working"]);
  expect(grouped(app, ids)).toEqual([["b"], ["a"], []]);
  // Its last thread gone it shuts by itself, and opens again with the next one.
  w.activity = [queued("a"), queued("b"), idle("c")];
  await poll(app);
  expect(open(app)).toEqual([]);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["0", "0", "3"]);
  w.activity = [queued("a"), running("b"), idle("c")];
  await poll(app);
  expect(open(app)).toEqual(["working"]);
  expect(grouped(app, ids)).toEqual([[], ["b"], []]);
  // Shut by the reader, it stays shut: over a refresh, as more of them work, and as threads move
  // between the groups.
  await fold(app, "working");
  expect(open(app)).toEqual([]);
  await poll(app);
  expect(open(app)).toEqual([]);
  w.activity = [running("a"), running("b"), idle("c")];
  await poll(app);
  expect(open(app)).toEqual([]);
  expect(countOf(app, "working")).toBe("2");
  expect(app.count(row("a")) + app.count(row("b"))).toBe(0);
  for (const activity of [
    [asking("a"), running("b"), idle("c")],
    [running("a"), asking("b"), idle("c")],
  ]) {
    w.activity = activity;
    await poll(app);
    expect(open(app)).toEqual(["waiting"]);
    expect(countOf(app, "working")).toBe("1");
  }
  // A fresh visit of Solo begins without the choice: open again, by itself.
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await app.press("id:solo-overview-back");
  await app.waitFor(heading("waiting"));
  await settle(app);
  expect(open(app)).toEqual(["waiting", "working"]);
  expect(grouped(app, ids)).toEqual([["b"], ["a"], []]);
  // With nothing at work it is shut, and opened by hand it says so and stays open.
  w.activity = [idle("c")];
  await poll(app);
  expect(open(app)).toEqual([]);
  await fold(app, "working");
  expect(open(app)).toEqual(["working"]);
  expect(says(app, panel("working"), "No thread is working.")).toBe(true);
  w.activity = [running("a"), idle("c")];
  await poll(app);
  expect(open(app)).toEqual(["working"]);
  expect(grouped(app, ids)).toEqual([[], ["a"], []]);
});

test("a group folds on its own, by a press, with the others open; a refresh does not undo the reader's choice", async () => {
  const w = mixed();
  const { app } = await openSoloWork(w);
  await app.waitFor(heading("waiting"));
  await openGroups(app);
  // Working, open by itself, is shut and opened again by hand: now it is the reader's choice.
  await fold(app, "working");
  await fold(app, "working");
  expect(open(app)).toEqual(GROUPS);
  await fold(app, "waiting");
  expect(open(app)).toEqual(["working", "other"]);
  expect(grouped(app)).toEqual([[], ["run"], ["done", "queue", "idle", "failed"]]);
  // Its count stays; its rows are out, for the keyboard too.
  expect(countOf(app, "waiting")).toBe("2");
  expect(app.count(row("ask"))).toBe(0);
  await fold(app, "other");
  expect(open(app)).toEqual(["working"]);
  // A press takes no focus: what is typed goes on into the composer.
  await app.keyboard.press("x");
  expect(app.value("id:chat-composer-input")).toBe("x");
  // Everything changes place and the last one leaves Working: the choice stays.
  w.activity = [running("ask"), asking("run"), idle("done", "d2", 1)];
  await poll(app);
  expect(open(app)).toEqual(["working"]);
  expect(grouped(app)).toEqual([[], ["ask"], []]);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["2", "1", "4"]);
  w.activity = [];
  await poll(app);
  expect(open(app)).toEqual(["working"]);
  expect(says(app, panel("working"), "No thread is working.")).toBe(true);
  // A failed look and its recovery neither.
  for (const path of ["/topics", "/topics/activity", "/todo/runs"]) w.fail.add(path);
  await poll(app);
  expect(open(app)).toEqual(["working"]);
  expect(app.count("id:solo-threads-error")).toBe(1);
  w.fail.clear();
  await poll(app);
  expect(open(app)).toEqual(["working"]);
  await fold(app, "working");
  expect(open(app)).toEqual([]);
  expect(app.count("id:solo-threads-see-all") + app.count("id:solo-jobs-see-all")).toBe(2);
  await fold(app, "other");
  expect(open(app)).toEqual(["other"]);
  // A fresh visit of Solo begins without it: with what waits (a completion not viewed) open.
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await app.press("id:solo-overview-back");
  await app.waitFor(heading("waiting"));
  await settle(app);
  expect([countOf(app, "waiting"), open(app)]).toEqual(["1", ["waiting"]]);
  // A thread opened from it and the way back are the same visit on a wide window: the dashboard
  // is beside the thread meanwhile, as the reader left it (tests/chat-solo-columns.test.tsx).
  await fold(app, "other");
  await app.press(row("ask"));
  await app.waitFor("text:Conversation of ask.");
  expect(open(app)).toEqual(["waiting", "other"]);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(open(app)).toEqual(["waiting", "other"]);
  const phone = await openSoloWork(mixed(), PHONE);
  await phone.app.press(BUTTON);
  await settle(phone.app);
  await openGroups(phone.app, ["other"]);
  expect(open(phone.app)).toEqual(GROUPS);
  // On a phone a thread opened from the sheet and Back is one too, as it was.
  await phone.app.press(`${SHEET} >> ${row("idle")}`);
  await settle(phone.app, 2000);
  await phone.app.waitFor("text:Conversation of idle.");
  await phone.app.press("id:chat-back");
  await settle(phone.app, 2000);
  await phone.app.waitFor("text:Solo answers here.");
  await phone.app.press(BUTTON);
  await settle(phone.app);
  await phone.app.waitFor(`${SHEET} >> ${heading("waiting")}`);
  expect(open(phone.app)).toEqual(["waiting", "working"]);
});

test("a question answered, an approval decided and a run that ends move a thread once between the groups by themselves", async () => {
  const both = ["a", "b"];
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [{ ...asking("a"), running: 3 }, approving("b")] });
  const { app } = await openSoloWork(w);
  await app.waitFor(row("a"));
  await openGroups(app);
  const are = (want: string[][]) => {
    expect(grouped(app, both)).toEqual(want);
    listed(app, both);
  };
  are([["a", "b"], [], []]);
  expect(says(app, "id:solo-threads-section", "No thread is working.")).toBe(true);
  expect(says(app, "id:solo-threads-section", "No other threads.")).toBe(true);
  // Answered, and approved: both go on.
  w.activity = [running("a"), running("b")];
  await poll(app);
  are([[], ["a", "b"], []]);
  // One completes; the other fails, which is no completion. (Its work was seen with nothing completed
  // before it: this one is new.)
  w.activity = [idle("a", "t1", 0), idle("b")];
  await poll(app);
  are([["a"], [], ["b"]]);
  // It runs again: working, no stale completion over it.
  w.activity = [running("a", { latest_done_task_id: "t1", latest_done_at: at(0) }), queued("b")];
  await poll(app);
  are([[], ["a"], ["b"]]);
  noteIs(app, "b", "Queued");
  expect(app.count("id:solo-thread-a-done")).toBe(0);
  // Deleted: gone from all of them.
  w.topics = w.topics.filter((item) => item.id !== "a");
  w.activity = [idle("b")];
  await poll(app);
  are([[], [], ["b"]]);
});

test("only the topic itself being viewed acknowledges its completion: not the dashboard, an overview, or a window in the background", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [idle("a", "t1", 30), idle("b", "u1", 30)] });
  const { app } = await openSoloWork(w);
  await app.waitFor("id:solo-group-waiting");
  expect(inGroup(app, "waiting", ["a", "b"])).toEqual([]);
  w.activity = [idle("a", "t2", 1), { ...asking("b"), latest_done_task_id: "u2", latest_done_at: at(1) }];
  await poll(app);
  expect(inGroup(app, "waiting", ["a", "b"])).toEqual(["a", "b"]);
  // The overview, and back: still not viewed.
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await poll(app);
  expect(app.count(`id:solo-threads-page-waiting >> ${row("a")}`)).toBe(1);
  noteIs(app, "a", "Completed, not viewed yet");
  await app.press("id:solo-overview-back");
  await app.waitFor("id:chat-solo-dashboard");
  await settle(app);
  expect(inGroup(app, "waiting", ["a", "b"])).toEqual(["a", "b"]);
  // Viewed, in the topic: acknowledged, and remembered over other pages and their polls.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await poll(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(inGroup(app, "waiting", ["a", "b"])).toEqual(["b"]);
  // The one that asks was opened too: its question is not answered by that.
  await app.press(row("b"));
  await app.waitFor("text:Conversation of b.");
  await poll(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(inGroup(app, "waiting", ["a", "b"])).toEqual(["b"]);
  await app.press("id:nav-todo");
  await settle(app);
  await app.press("id:nav-chat");
  await settle(app, 2000);
  // An older completion that shows again after a deletion is not a new one.
  w.activity = [idle("a", "t1", 30), asking("b")];
  await poll(app);
  await openGroups(app);
  expect(grouped(app, ["a", "b"])).toEqual([["b"], [], ["a"]]);
});

test("a topic open in a window nobody looks at is not viewed: its completion waits until the window has the focus again", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1)], activity: [running("a")] });
  const { app } = await openSoloWork(w, { location: "/e/default/chat/a" });
  await app.waitFor("text:Conversation of a.");
  await poll(app);
  await app.host.send("morph.visibility", { visible: true, focused: false });
  w.activity = [idle("a", "t1", 0)];
  await poll(app);
  // To Solo with the window still behind another: not acknowledged on the way either.
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await poll(app);
  expect(inGroup(app, "waiting", ["a"])).toEqual(["a"]);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await poll(app);
  expect(inGroup(app, "waiting", ["a"])).toEqual(["a"]);
  // Looked at, in the topic.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(inGroup(app, "waiting", ["a"])).toEqual([]);
});

test("desktop Solo home follows both phases when the last window event said hidden", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1)], activity: [idle("a", "t1", 60)] });
  let attention: { visible: boolean; focused: boolean } | null = { visible: true, focused: true };
  const { app } = await openSoloWork(w, {
    location: "/e/default/chat/a",
    runtime: "desktop",
    os: "macos",
    features: ["windowAttention"],
    host: { "morph.visibility.get": () => attention },
  });
  await app.waitFor("text:Conversation of a.");
  await app.host.send("morph.visibility", { visible: false, focused: false });
  // The native read can also be momentarily unavailable on activation. Neither reading should
  // prevent the dashboard from learning about work. Only clearing unread needs a focus check.
  attention = null;
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await openGroups(app, ["working"]);
  // Include a live thread beyond the loaded page: activity and its topic record both matter.
  w.byID = [thread("b", "Beta", 0)];
  w.activity = [running("a", { latest_done_task_id: "t1", latest_done_at: at(60) }), running("b")];
  await poll(app);
  expect(inGroup(app, "working", ["a", "b"])).toEqual(["a", "b"]);

  w.activity = [idle("a", "t2", 0)];
  await poll(app);
  expect(inGroup(app, "waiting", ["a"])).toEqual(["a"]);
  expect(inGroup(app, "working", ["a"])).toEqual([]);
  expect(app.count("id:solo-thread-a-done")).toBe(1);

  attention = { visible: true, focused: true };
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await poll(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  expect(inGroup(app, "waiting", ["a"])).toEqual([]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);
});

test("desktop acknowledges a new reply in the open thread when live focus disagrees with the last event", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [running("a"), running("b")] });
  const { app } = await openSoloWork(w, {
    location: "/e/default/chat/a",
    runtime: "desktop",
    os: "macos",
    features: ["windowAttention"],
    host: { "morph.visibility.get": { visible: true, focused: true } },
  });
  await app.waitFor("text:Conversation of a.");
  await poll(app);
  await app.host.send("morph.visibility", { visible: true, focused: false });
  w.activity = [idle("a", "t1", 0), idle("b", "u1", 0)];
  await poll(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  expect(inGroup(app, "waiting", ["a", "b"])).toEqual(["b"]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);
});

test("desktop pressing an unread Solo row moves it to Other threads without waiting for native attention", async () => {
  const ids = ["a", "b", "c", "d"];
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2), thread("c", "Gamma", 3), thread("d", "Delta", 4)], activity: [running("a"), running("b"), asking("c"), approving("d")] });
  const { app } = await openSoloWork(w, {
    runtime: "desktop",
    os: "macos",
    features: ["windowAttention"],
    host: { "morph.visibility.get": { visible: false, focused: false } },
  });
  await app.host.send("morph.visibility", { visible: false, focused: false });
  w.activity = [idle("a", "t1", 0), idle("b", "u1", 0), asking("c"), approving("d")];
  await poll(app);
  await openGroups(app, ["other"]);
  expect(inGroup(app, "waiting", ids)).toEqual(ids);
  expect(app.count("id:solo-thread-a-done")).toBe(1);

  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  expect(grouped(app, ids)).toEqual([["b", "c", "d"], [], ["a"]]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);

  for (const id of ["c", "d"]) {
    await app.press(row(id));
    await app.waitFor(`text:Conversation of ${id}.`);
    await app.press("id:solo-home");
    await app.waitFor("text:Solo answers here.");
  }
  await poll(app);
  expect(grouped(app, ids)).toEqual([["b", "c", "d"], [], ["a"]]);

  // Coming back to Solo did not acknowledge this thread’s next reply.
  w.activity[0] = idle("a", "t2", 0);
  await poll(app);
  expect(grouped(app, ids)).toEqual([ids, [], []]);
});

test("desktop a stale focused event cannot mark a background reply as viewed", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1)], activity: [running("a")] });
  const { app } = await openSoloWork(w, {
    location: "/e/default/chat/a",
    runtime: "desktop",
    os: "macos",
    features: ["windowAttention"],
    host: { "morph.visibility.get": { visible: true, focused: false } },
  });
  await app.waitFor("text:Conversation of a.");
  await poll(app);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  w.activity = [idle("a", "t1", 0)];
  await poll(app);
  expect(inGroup(app, "waiting", ["a"])).toEqual(["a"]);
});

test("opening one completed unread thread clears only that marker, and an open thread's completion follows focus", async () => {
  const ids = ["a", "b"];
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [idle("a", "t1", 30), idle("b", "u1", 30)] });
  const { app } = await openSoloWork(w);
  await app.waitFor(heading("waiting"));
  w.activity = [idle("a", "t2", 1), idle("b", "u2", 1)];
  await poll(app);
  await openGroups(app);
  expect(inGroup(app, "waiting", ids)).toEqual(ids);
  noteIs(app, "a", "Completed, not viewed yet");
  noteIs(app, "b", "Completed, not viewed yet");
  expect(app.count("id:solo-thread-a-done") + app.count("id:solo-thread-b-done")).toBe(2);

  // Opening one thread, with the window focused, clears only that marker.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await poll(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(inGroup(app, "waiting", ids)).toEqual(["b"]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);
  expect(app.count("id:solo-thread-b-done")).toBe(1);
  noteIs(app, "b", "Completed, not viewed yet");

  // Leave, reopen, and a list refresh: it stays cleared, and the other thread stays unread.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await poll(app);
  await app.press("id:nav-todo");
  await settle(app);
  await app.press("id:nav-chat");
  await settle(app, 2000);
  await openGroups(app);
  expect(inGroup(app, "waiting", ids)).toEqual(["b"]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);
  noteIs(app, "b", "Completed, not viewed yet");

  // Already open and focused: the completion is acknowledged now.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await app.host.send("morph.visibility", { visible: true, focused: true });
  w.activity = [idle("a", "t3", 0), idle("b", "u2", 1)];
  await poll(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(inGroup(app, "waiting", ids)).toEqual(["b"]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);

  // Already open and unfocused: it stays unread. Focus on the dashboard does not view it.
  // Opening it again while focused does.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await app.host.send("morph.visibility", { visible: true, focused: false });
  w.activity = [idle("a", "t4", 0), idle("b", "u2", 1)];
  await poll(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await poll(app);
  expect(inGroup(app, "waiting", ids)).toEqual(ids);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await poll(app);
  expect(inGroup(app, "waiting", ids)).toEqual(ids);
  noteIs(app, "a", "Completed, not viewed yet");
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(inGroup(app, "waiting", ids)).toEqual(["b"]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);

  // The other return: focus comes back while that thread is still open, so it is viewed then.
  await app.press(row("b"));
  await app.waitFor("text:Conversation of b.");
  await app.host.send("morph.visibility", { visible: true, focused: false });
  w.activity = [idle("a", "t4", 0), idle("b", "u3", 0)];
  await poll(app);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await settle(app);
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await poll(app);
  expect(inGroup(app, "waiting", ids)).toEqual([]);
  expect(app.count("id:solo-thread-a-done") + app.count("id:solo-thread-b-done")).toBe(0);
});

test("a fresh thread that only shows up after finishing goes straight to Wait for you", async () => {
  const w = world({ topics: [thread("old", "Old notes", 50)], activity: [idle("old", "archive", 50)] });
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(heading("waiting"));
  await poll(app);
  expect(calls.some((call) => call.uri === "/topics/activity")).toBe(true);
  expect(inGroup(app, "waiting", ["old", "fast"])).toEqual([]);

  // The agent's first report of this thread has a completion, not a running row.
  w.byID = [thread("fast", "Quick reply", 0)];
  w.activity.push({ ...idle("fast", "finished"), latest_done_at: new Date().toISOString() });
  await poll(app);
  await app.waitFor(row("fast"));
  expect(inGroup(app, "waiting", ["old", "fast"])).toEqual(["fast"]);
  noteIs(app, "fast", "Completed, not viewed yet");
  await app.press(row("fast"));
  await app.waitFor("text:Conversation of fast.");
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  await poll(app);
  expect(inGroup(app, "waiting", ["old", "fast"])).toEqual([]);
});

test("a new session starts from its own baseline: the archive is not unread", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [idle("a", "t9", 1), idle("b", "u9", 1)] });
  const { app } = await openSoloWork(w);
  await openGroups(app);
  expect(says(app, "id:solo-threads-section", "Nothing waits for you.")).toBe(true);
  await poll(app);
  expect(inGroup(app, "waiting", ["a", "b"])).toEqual([]);
});

test("the agent's clock decides what is new, ahead of this device's or behind it", async () => {
  const ids = ["before", "meanwhile", "after"];
  for (const ahead of [5, -5]) {
    /** So many seconds after the agent answered the first time, by its clock. */
    const there = (seconds: number) => at(-ahead - seconds / 60);
    const finished = (id: string, seconds: number) => ({ ...idle(id, `task-${id}`), latest_done_at: there(seconds) });
    const w = world({
      topics: ids.map((id, n) => thread(id, `Thread ${id}`, n + 1)),
      // One finished before the page opened, the other while the first answer was on its way.
      activity: [finished("before", -60), finished("meanwhile", -1)],
      now: there(0),
      slow: new Map([["/topics/activity", 3000]]),
    });
    const { app } = await openSoloWork(w);
    await openGroups(app);
    await settle(app, 3000);
    expect([ahead, inGroup(app, "waiting", ids)]).toEqual([ahead, ["meanwhile"]]);
    w.activity.push(finished("after", 4));
    w.now = there(5);
    await poll(app);
    expect([ahead, inGroup(app, "waiting", ids)]).toEqual([ahead, ["meanwhile", "after"]]);
  }
});

test("five rows at most in a group, the newest first; See all is there with none too", async () => {
  const long = (n: number) => `A thread with a rather long title that does not fit in the column, number ${n}`;
  const work = Array.from({ length: 9 }, (_, n) => thread(`t${n}`, long(n), 10 + n));
  const rest = Array.from({ length: 7 }, (_, n) => thread(`r${n}`, long(n), 50 + n));
  const jobs = Array.from({ length: 8 }, (_, n) => jobTopic(`j${n}`, `Job ${n}`, 30 + n));
  const w = world({
    topics: [...work, ...rest, ...jobs],
    activity: work.map((item) => running(item.id)),
    runs: jobs.map((item, n) => run(`j${n}`, `run_${n}`)),
  });
  const { app } = await openSoloWork(w);
  await openGroups(app);
  expect(inGroup(app, "working", work.map((item) => item.id))).toEqual(["t0", "t1", "t2", "t3", "t4"]);
  expect(inGroup(app, "other", rest.map((item) => item.id))).toEqual(["r0", "r1", "r2", "r3", "r4"]);
  expect(jobs.filter((_, n) => app.count(job(`j${n}`)) > 0).length).toBe(5);
  // The count is the group's, not the preview's.
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["0", "9", "7"]);
  // The whole title is the row's name and its tooltip.
  expect(app.count(`label:${work[0].title}, Running`)).toBeGreaterThan(0);

  const none = await openSoloWork(world());
  await none.app.waitFor("id:chat-solo-dashboard");
  expect(open(none.app)).toEqual([]);
  expect(GROUPS.map((id) => countOf(none.app, id))).toEqual(["0", "0", "0"]);
  await openGroups(none.app);
  expect(says(none.app, panel("waiting"), "Nothing waits for you.")).toBe(true);
  expect(says(none.app, panel("working"), "No thread is working.")).toBe(true);
  expect(says(none.app, panel("other"), "No threads yet.")).toBe(true);
  expect(says(none.app, "id:solo-jobs-section", "No job is running.")).toBe(true);
  expect(none.app.count("id:solo-threads-see-all") + none.app.count("id:solo-jobs-see-all")).toBe(2);
  // And the toggle is the dashboard's way with nothing in it.
  await none.app.press("id:chat-solo-dashboard-toggle");
  await none.app.waitFor("id:chat-solo-dashboard", { state: "gone" });
  await none.app.press("id:chat-solo-dashboard-toggle");
  await none.app.waitFor("id:chat-solo-dashboard");
});

test("jobs at work are live runs: started by a schedule or by hand, on or off, gone or one-time; not queued ones, schedules or the awareness conversation", async () => {
  const w = world({
    topics: [
      jobTopic("sched", "Nightly backup", 5),
      jobTopic("hand", "Cleanup", 6),
      jobTopic("wait", "Report", 7),
      jobTopic("off", "Idle job", 8),
      topic("_cron_legacy", "Old agent's job", 9),
      topic("_awareness", "Awareness", 1),
    ],
    activity: [running("_cron_sched", { cron_running: 1 }), running("_cron_legacy", { cron_running: 1 }), running("_awareness"), idle("_cron_off", "x", 3)],
    // "hand" is off, "sched" is not defined any more: what runs, runs.
    tasks: [
      { id: "hand", title: "Cleanup", enabled: false, cron: "0 1 * * *" },
      { id: "off", title: "Idle job", enabled: true, cron: "0 1 * * *" },
      { id: "wait", title: "Report", enabled: true, cron: "0 1 * * *" },
    ],
    runs: [run("sched", "run_1"), run("hand", "run_2", { manual: true }), run("wait", "run_3", { state: "queued" })],
  });
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(job("sched"));
  const jobs = () => ["sched", "hand", "wait", "off", "legacy", "awareness", "_awareness"].filter((id) => app.count(job(id)) > 0);
  expect(jobs()).toEqual(["sched", "hand", "legacy"]);
  expect(app.count("text:Awareness")).toBe(0);
  // A stop that was taken is work until the run is gone; a question shows as it does elsewhere.
  w.runs = [run("sched", "run_1", { stopping: true }), run("hand", "run_2"), run("wait", "run_3")];
  w.activity = [running("_cron_sched", { cron_running: 1 }), { ...asking("_cron_hand"), cron_running: 1 }];
  await poll(app);
  expect(jobs()).toEqual(["sched", "hand", "wait"]);
  expect(says(app, job("sched"), "Stopping")).toBe(true);
  expect(says(app, job("hand"), "Waiting for your answer")).toBe(true);
  expect(app.count("id:solo-job-hand-waiting")).toBe(1);
  // Ended: done, failed or stopped, it leaves.
  w.runs = [run("wait", "run_3")];
  w.finished = [
    { id: "sched", run_id: "run_1", status: "canceled", stopping: true },
    { id: "hand", run_id: "run_2", status: "done" },
  ];
  w.activity = [running("_cron_wait", { cron_running: 1 })];
  await poll(app);
  expect(jobs()).toEqual(["wait"]);
  // The next run of the same job is another run on the same row.
  w.runs = [run("wait", "run_3"), run("sched", "run_9")];
  await poll(app);
  expect(jobs()).toEqual(["sched", "wait"]);
  // All of it was looked at only: nothing started, stopped or made.
  expect(calls.filter((call) => call.uri && call.method.toUpperCase() !== "GET").map((call) => `${call.method} ${call.uri}`)).toEqual([]);
});

test("a live run whose topic is not there yet is a row that opens nothing, and a link once the topic is", async () => {
  const w = world({ runs: [run("fresh", "run_1")], tasks: [{ id: "fresh", title: "First run", enabled: true, at: "2030-01-01 00:00" }] });
  const { app } = await openSoloWork(w);
  await app.waitFor(job("fresh"));
  expect([says(app, job("fresh"), "First run"), says(app, job("fresh"), "Running · topic not available yet")]).toEqual([true, true]);
  expect(app.count(`role:button[First run, Running · topic not available yet]`)).toBe(0);
  const before = historyOf(app).length;
  await app.press(job("fresh")).catch(() => {});
  expect(historyOf(app).length).toBe(before);
  w.topics = [jobTopic("fresh", "First run", 0)];
  w.hidden = new Set();
  await poll(app);
  expect([says(app, job("fresh"), "First run"), says(app, job("fresh"), "Running")]).toEqual([true, true]);
  await app.press(job("fresh"));
  await app.waitFor("text:Conversation of _cron_fresh.");
  expect(lastURL(app)).toBe("/e/default/chat/_cron_fresh");
});

test("an older thread that waits and a job at work past the first page are listed, with the same counts as their overviews", async () => {
  const newer = Array.from({ length: 8 }, (_, n) => topic(`plain-${n}`, `Plain ${n}`, n + 1));
  const w = world({
    pageSize: 4,
    topics: [...newer, thread("far", "Far away", 500), jobTopic("deep", "Deep job", 600), thread("farther", "Farther", 700)],
    activity: [asking("far"), running("farther"), running("_cron_deep", { cron_running: 1 })],
    runs: [run("deep", "run_1")],
  });
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(row("far"));
  await openGroups(app);
  await settle(app);
  expect([says(app, job("deep"), "Deep job"), says(app, job("deep"), "Running")]).toEqual([true, true]);
  expect(grouped(app, ["far", "farther"])).toEqual([["far"], ["farther"], []]);
  // Asked for once, not at each look. (The other threads read on until a few are there or no more are.)
  await poll(app);
  expect(calls.filter((call) => call.uri === "/topics/far").length).toBe(1);
  expect(grouped(app, ["far", "farther"])).toEqual([["far"], ["farther"], []]);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["1", "1", "0"]);
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await settle(app);
  expect(["far", "farther"].filter((id) => app.count(row(id)) === 1)).toEqual(["far", "farther"]);
});

test("what is not known is not zero: counts and words while older topics are unread, on their way, or failed", async () => {
  // Enough threads wait for the previews: nobody asks for the older pages.
  const busy = Array.from({ length: 6 }, (_, n) => thread(`b${n}`, `Busy ${n}`, n + 1));
  const old = Array.from({ length: 12 }, (_, n) => thread(`o${n}`, `Old ${n}`, 100 + n));
  const w = world({ pageSize: 6, topics: [...busy, ...old], activity: busy.map((item) => asking(item.id)) });
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(row("b0"));
  await openGroups(app);
  await poll(app);
  expect(GROUPS.map((id) => countOf(app, id))).toEqual(["6", "0", ""]);
  expect(app.count(`role:button[Other threads]`)).toBe(1);
  expect(says(app, panel("other"), "None among the topics read so far.")).toBe(true);
  expect(calls.filter((call) => call.uri?.includes("cursor=")).length).toBe(0);
  // Fewer wait: the other threads are read as far as a few rows need, and say there may be more.
  w.activity = [asking("b0")];
  w.topics = [thread("b0", "Busy 0", 1), ...Array.from({ length: 5 }, (_, n) => topic(`p${n}`, `Plain ${n}`, 2 + n)), ...old];
  for (let i = 0; i < 7; i += 1) await poll(app);
  expect(inGroup(app, "other", old.map((item) => item.id))).toEqual(["o0", "o1", "o2", "o3", "o4"]);
  expect(countOf(app, "other")).toBe("6+");
  expect(app.count("role:button[Other threads, 6 or more]")).toBe(1);


  const failed = await openSoloWork(world({ topics: busy, fail: new Set(["/topics/activity"]) }));
  await failed.app.waitFor("id:solo-threads-error");
  await openGroups(failed.app);
  // Not known, for every group alike: no count, no "nothing waits".
  expect(GROUPS.map((id) => countOf(failed.app, id))).toEqual(["", "", ""]);
  for (const id of ["waiting", "working"]) expect([id, says(failed.app, panel(id), "Not known yet.")]).toEqual([id, true]);
  // The threads are there to open all the same.
  expect(failed.app.count(`${panel("other")} >> ${row("b0")}`)).toBe(1);
});

test("a thread is under Other only once what it does is known: while that is on its way it is not there yet", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [asking("a")], slow: new Map([["/topics/activity", 3000]]) });
  const { app } = await openSoloWork(w);
  await openGroups(app);
  for (let i = 0; i < 3; i += 1) {
    await app.clock!.runFor(300);
    expect(inGroup(app, "other", ["a", "b"])).toEqual([]);
    expect(GROUPS.map((id) => countOf(app, id))).toEqual(["", "", ""]);
    expect(says(app, panel("other"), "Loading...")).toBe(true);
  }
  await settle(app, 3000);
  expect(grouped(app, ["a", "b"])).toEqual([["a"], [], ["b"]]);
});

test("other threads, shut as they are at first, ask for no older topics, and do once they are opened", async () => {
  const busy = Array.from({ length: 6 }, (_, n) => thread(`b${n}`, `Busy ${n}`, n + 1));
  const old = Array.from({ length: 12 }, (_, n) => thread(`o${n}`, `Old ${n}`, 100 + n));
  const w = world({ pageSize: 6, topics: [...busy, ...old], activity: busy.map((item) => asking(item.id)) });
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(row("b0"));
  expect(open(app)).toEqual(["waiting"]);
  w.activity = [asking("b0")];
  w.topics = [busy[0], ...Array.from({ length: 5 }, (_, n) => topic(`p${n}`, `Plain ${n}`, 2 + n)), ...old];
  for (let i = 0; i < 3; i += 1) await poll(app);
  const older = () => calls.filter((call) => call.uri?.includes("cursor=")).length;
  expect(older()).toBe(0);
  expect(countOf(app, "other")).toBe("1+");
  await fold(app, "other");
  await settle(app, 1000);
  expect(older()).toBe(1);
  expect(inGroup(app, "other", ["b5", ...old.map((item) => item.id)])).toEqual(["b5", "o0", "o1", "o2", "o3"]);
});

test("loading, failed and empty are told apart, known rows stay over a failure, and it recovers by itself", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1)], activity: [asking("a")], runs: [], fail: new Set(["/topics/activity", "/todo/runs"]) });
  const { app } = await openSoloWork(w);
  await app.waitFor("id:solo-threads-error");
  await openGroups(app);
  // Not "nothing waits".
  expect(GROUPS.map((id) => app.count(`id:solo-threads-${id}-empty`)).join() + app.count("id:solo-jobs-empty")).toBe("0,0,00");
  await app.waitFor("id:solo-jobs-error");
  w.fail.clear();
  await poll(app);
  expect(listed(app, ["a"])).toEqual(["a"]);
  expect(app.count("id:solo-threads-error") + app.count("id:solo-jobs-error")).toBe(0);
  expect(app.count("id:solo-jobs-empty")).toBe(1);
  // Down again: what is known stays, and says it may be old.
  for (const path of ["/topics", "/topics/activity", "/todo/runs"]) w.fail.add(path);
  await poll(app);
  expect(listed(app, ["a"])).toEqual(["a"]);
  expect(app.count("id:solo-threads-error")).toBe(1);
  expect(app.count("id:solo-jobs-empty")).toBe(0);
  w.fail.clear();
  await poll(app);
  expect(app.count("id:solo-threads-error")).toBe(0);
});

test("a runtime from before /todo/runs and the new counts: what its activity says is what runs, and no failure", async () => {
  const w = world({
    topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2), jobTopic("old", "Old job", 3)],
    activity: [
      { id: "a", status: "pending", running: 0, pending: 1 },
      { id: "b", status: "running", running: 1, pending: 0 },
      { id: "_cron_old", status: "running", running: 1, pending: 0, cron_running: 1 },
    ],
  });
  const { app } = await openSoloWork(w, { api: { "GET /proxy:/todo/runs": { status: 404, body: { error: "not found" } } } });
  await app.waitFor(row("a"));
  await openGroups(app);
  expect(app.count(job("old"))).toBe(1);
  expect(app.count("id:solo-jobs-error")).toBe(0);
  expect(grouped(app, ["a", "b"])).toEqual([["a"], ["b"], []]);
});

test("another agent's work is never mixed in, and answers of the one left do not land", async () => {
  const other = world({ topics: [thread("theirs", "Their thread", 1)], activity: [asking("theirs")], runs: [run("their-job", "run_9")] });
  const w = world({ topics: [thread("mine", "My thread", 1)], activity: [asking("mine")], runs: [run("my-job", "run_1")], others: { ep_other: other } });
  const { app } = await openSoloWork(w, {
    endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
  });
  await app.waitFor(row("mine"));
  await fold(app, "other");
  await app.host.send("morph.pop", { location: "/e/ep_other/chat/_solo" });
  await settle(app, 2000);
  await app.waitFor(row("theirs"));
  expect(app.count(row("mine")) + app.count(job("my-job"))).toBe(0);
  expect(app.count(job("their-job"))).toBe(1);
  // A fresh visit of that agent's dashboard: not the group opened on the other's.
  expect(open(app)).toEqual(["waiting"]);
  expect(app.count("id:solo-thread-theirs-note")).toBe(1);
  await app.host.send("morph.pop", { location: "/e/ep_console_local/chat/_solo" });
  await settle(app, 2000);
  await app.waitFor(row("mine"));
  expect(app.count(row("theirs")) + app.count(job("their-job"))).toBe(0);
});

test("a job's topic opens from the dashboard in Solo mode, and Back goes to Solo; an ordinary topic's address still opens Solo", async () => {
  const w = world({ topics: [topic("plain", "Trip plans", 1), jobTopic("backup", "Nightly backup", 2)], activity: [running("_cron_backup", { cron_running: 1 })], runs: [run("backup", "run_1")] });
  const { app } = await openSoloWork(w);
  await app.waitFor(job("backup"));
  await app.press(job("backup"));
  await app.waitFor("text:Conversation of _cron_backup.");
  await poll(app);
  expect(lastURL(app)).toBe("/e/default/chat/_cron_backup");
  expect(app.shows("text:Conversation of _cron_backup.")).toBe(true);
  // The dashboard is the list at its left now: Solo's row is the way back.
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  expect(lastURL(app)).toBe("/e/default/chat/_solo");
  // Its address too.
  const direct = await openSoloWork(w, { location: "/e/default/chat/_cron_backup" });
  await direct.app.waitFor("text:Conversation of _cron_backup.");
  await poll(direct.app);
  expect(direct.app.shows("text:Conversation of _cron_backup.")).toBe(true);
  const plain = await openSoloWork(w, { location: "/e/default/chat/plain" });
  await plain.app.waitFor("text:Solo answers here.");
});

test("a phone: the one entry opens both sections, also with no thread, and what is chosen there closes it once", async () => {
  const w = world({ topics: [jobTopic("backup", "Nightly backup", 2)], activity: [running("_cron_backup", { cron_running: 1 })], runs: [run("backup", "run_1")] });
  const { app } = await openSoloWork(w, PHONE);
  await app.waitFor(BUTTON);
  expect(app.count("label:Solo dashboard")).toBe(1);
  expect(app.count("id:chat-solo-dashboard")).toBe(0);
  await app.press(BUTTON);
  await settle(app);
  expect(app.count("role:dialog")).toBe(1);
  for (const id of ["solo-group-waiting", "solo-group-working", "solo-group-other", "solo-threads-see-all", "solo-jobs-see-all", "solo-job-backup"]) {
    expect([id, app.count(`${SHEET} >> id:${id}`)]).toEqual([id, 1]);
  }
  noTabs(app);
  // A group opened there is open the next time, and after the window was turned.
  expect(open(app)).toEqual([]);
  await fold(app, "other");
  await app.keyboard.press("escape");
  await settle(app);
  expect(app.count("role:dialog")).toBe(0);
  await app.setViewport(1280, 844);
  await settle(app);
  expect(open(app)).toEqual(["other"]);
  await app.setViewport(390, 844);
  await settle(app);
  await app.press(BUTTON);
  await settle(app);
  expect(open(app)).toEqual(["other"]);
  const before = historyOf(app).length;
  await app.press(`${SHEET} >> ${job("backup")}`);
  await settle(app, 2000);
  expect(app.count("role:dialog")).toBe(0);
  await app.waitFor("text:Conversation of _cron_backup.");
  expect(historyOf(app).slice(before).map(({ op, url }) => `${op} ${url}`)).toEqual(["push /e/default/chat/_cron_backup"]);
  await app.press("id:chat-back");
  await settle(app);
  await app.waitFor("text:Solo answers here.");
  // See all from there: the sheet goes, once, and the page comes.
  await app.press(BUTTON);
  await settle(app);
  await app.press("id:solo-jobs-see-all");
  await settle(app, 2000);
  expect(app.count("role:dialog")).toBe(0);
  await app.waitFor("id:solo-jobs-page");
  expect(lastURL(app)).toBe("/e/default/solo/jobs");
});

test("the keyboard: a row that has the focus keeps it as the list is refreshed, and Enter opens it", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [asking("a"), asking("b")] });
  const { app } = await openSoloWork(w, PHONE);
  await app.press(BUTTON);
  await settle(app);
  // The sheet opens with the focus on its first control, See all (nsh 0.10: an opening sheet takes
  // the focus); then the first heading, the first row.
  for (let i = 0; i < 2; i += 1) await app.keyboard.press("tab");
  w.topics = [thread("a", "Alpha again", 1), thread("b", "Beta", 2)];
  await poll(app);
  await app.waitFor(`${row("a")} >> text:Alpha again`);
  await app.keyboard.press("enter");
  await settle(app, 2000);
  await app.waitFor("text:Conversation of a.");
});

test("the keyboard: a shut group's rows are no stops, an open one's are in the order of the page", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [asking("a"), running("b")] });
  const { app } = await openSoloWork(w, PHONE);
  await app.press(BUTTON);
  await settle(app);
  // From See all, which has the focus as the sheet opens, to Wait for you: shut by its key.
  await app.keyboard.press("tab");
  await app.keyboard.press("space");
  await settle(app, 300);
  expect(open(app)).toEqual(["working"]);
  // Enter opens it again and Space shuts it: the focus stays on its heading, over a refresh too.
  await app.keyboard.press("enter");
  await settle(app, 300);
  expect(open(app)).toEqual(["waiting", "working"]);
  await poll(app);
  await app.keyboard.press("space");
  await settle(app, 300);
  expect(open(app)).toEqual(["working"]);
  // Working, open by itself: the next stop is its heading, not a row of the shut group. Shut and
  // opened again by its key, and its row.
  await app.keyboard.press("tab");
  await app.keyboard.press("space");
  await settle(app, 300);
  expect(open(app)).toEqual([]);
  await app.keyboard.press("enter");
  await settle(app, 300);
  expect(open(app)).toEqual(["working"]);
  await app.keyboard.press("tab");
  await app.keyboard.press("enter");
  await settle(app, 2000);
  await app.waitFor("text:Conversation of b.");
});

for (const [lang, words, empty] of [
  ["en", ["Wait for you", "Working", "Other threads"], "Nothing waits for you."],
  ["zh", ["等你处理", "进行中", "其他线程"], "没有等你处理的线程。"],
  ["ja", ["あなた待ち", "実行中", "その他のスレッド"], "あなた待ちのスレッドはありません。"],
] as const) {
  test(`${lang}: the dashboard's words, light and dark, wide and on a phone, with the text at its largest`, async () => {
    for (const theme of ["", "midnight"]) {
      for (const size of [{}, PHONE, { width: 360, height: 780 }]) {
        const { app } = await openSoloWork(world(), {
          ...size,
          kv: { "quail-language": lang, "mistermorph.fontSize": "5", ...(theme ? { "mistermorph.theme": theme } : {}) },
        });
        if ("width" in size) {
          await app.press(BUTTON);
          await settle(app);
        }
        await app.waitFor("id:chat-solo-dashboard");
        expect(titles(app, words)).toEqual([...words]);
        noTabs(app);
        await openGroups(app);
        expect(says(app, "id:solo-threads-section", empty)).toBe(true);
        // Nothing is left in another language or as its key.
        expect(app.texts().filter((text) => text.startsWith("solo_"))).toEqual([]);
      }
    }
  });
}

test("a thread's row leads with its avatar: the logo in place of the topic's icon, the name opening the note, in the Console's language", async () => {
  const w = world({
    topics: [
      thread("ask", "Which city", 2, { avatar: { prefix: "frost", core: "fox", profile_image_index: 2 } }),
      thread("approve", "Deploy it", 3),
    ],
    activity: [asking("ask"), approving("approve")],
  });
  const { app } = await openSoloWork(w);
  await app.waitFor(row("ask"));
  expect(app.count("id:solo-thread-ask-avatar")).toBe(1);
  noteIs(app, "ask", "Frost Fox · Waiting for your answer");
  expect(app.count("role:button[Which city, Frost Fox · Waiting for your answer]")).toBe(1);
  // Without one (a record this Console cannot read), the row is as it was.
  expect(app.count("id:solo-thread-approve-avatar")).toBe(0);
  noteIs(app, "approve", "Waiting for your approval");
});

test("an avatar's name is in the Console's language, in that language's order", async () => {
  const w = world({ topics: [thread("ask", "Which city", 2, { avatar: { prefix: "frost", core: "fox", profile_image_index: 2 } })], activity: [asking("ask")] });
  const { app } = await openSoloWork(w, { kv: { "quail-language": "ja" } });
  await app.waitFor(row("ask"));
  noteIs(app, "ask", "霜の狐 · 回答待ち");
});
