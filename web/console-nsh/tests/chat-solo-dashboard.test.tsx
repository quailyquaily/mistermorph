// Solo's dashboard (pages/solo/SoloDashboard.tsx, FT215): the current threads in three selections and
// the jobs at work, in the column beside Solo's conversation and in the phone's sheet.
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
const select = async (app: App, id: string) => {
  await app.press(`id:solo-filter-${id}`);
  await settle(app, 300);
};
const TABS = ["Wait for you", "Working", "All"];
const tabs = (app: App, words: readonly string[] = TABS) => app.texts().filter((text) => words.includes(text));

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

test("three selections in this order, Wait for you first; All holds every thread once, and a choice stays as updates arrive", async () => {
  const w = mixed();
  const { app } = await openSoloWork(w);
  await app.waitFor("id:chat-solo-dashboard");
  expect(tabs(app)).toEqual(["Wait for you", "Working", "All"]);
  expect(app.count("role:tab")).toBe(3);
  // A fresh visit waits for you. What had ended before is no completion to view.
  expect(listed(app)).toEqual(["ask", "approve"]);
  noteIs(app, "ask", "Waiting for your answer");
  noteIs(app, "approve", "Waiting for your approval");
  await select(app, "working");
  expect(listed(app)).toEqual(["run"]);
  noteIs(app, "run", "Running");
  // A completion comes in: the selection stays, its count says it.
  w.activity = w.activity.map((item) => (item.id === "done" ? idle("done", "d2", 1) : item));
  await poll(app);
  expect(listed(app)).toEqual(["run"]);
  expect(says(app, "id:solo-filter-waiting", "3")).toBe(true);
  expect(says(app, "id:solo-filter-working", "1")).toBe(true);
  await select(app, "waiting");
  expect(listed(app)).toEqual(["ask", "approve", "done"]);
  noteIs(app, "done", "Completed, not viewed yet");
  // All is a list of its own, bounded; every state is in it, nothing but Solo's threads.
  await select(app, "all");
  expect(listed(app)).toEqual(["ask", "approve", "done", "run", "queue"]);
  noteIs(app, "queue", "Queued");
  for (const id of ["plain", "_solo", "_cron_backup"]) expect(app.count(row(id))).toBe(0);
  // Queued work has neither mark.
  expect(app.count("id:solo-thread-queue-running") + app.count("id:solo-thread-queue-waiting")).toBe(0);
});

test("a mixed topic, a question answered, an approval decided and a run that ends move between the selections by themselves", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [{ ...asking("a"), running: 3 }, approving("b")] });
  const { app } = await openSoloWork(w);
  await app.waitFor(row("a"));
  expect(listed(app, ["a", "b"])).toEqual(["a", "b"]);
  await select(app, "working");
  expect(listed(app, ["a", "b"])).toEqual([]);
  expect(says(app, "id:solo-threads-section", "No thread is working.")).toBe(true);
  // Answered, and approved: both go on.
  w.activity = [running("a"), running("b")];
  await poll(app);
  expect(listed(app, ["a", "b"])).toEqual(["a", "b"]);
  // One completes; the other fails, which is no completion.
  w.activity = [idle("a", "t1", 0), idle("b")];
  await poll(app);
  expect(listed(app, ["a", "b"])).toEqual([]);
  await select(app, "waiting");
  // (Its work was seen with nothing completed before it: this one is new.)
  expect(listed(app, ["a", "b"])).toEqual(["a"]);
  // It runs again: working, no stale completion over it.
  w.activity = [running("a", { latest_done_task_id: "t1", latest_done_at: at(0) }), idle("b")];
  await poll(app);
  expect(listed(app, ["a", "b"])).toEqual([]);
  await select(app, "working");
  expect(listed(app, ["a", "b"])).toEqual(["a"]);
  expect(app.count("id:solo-thread-a-done")).toBe(0);
  // Deleted: gone from every selection.
  w.topics = w.topics.filter((item) => item.id !== "a");
  w.activity = [idle("b")];
  await poll(app);
  await select(app, "all");
  expect(listed(app, ["a", "b"])).toEqual(["b"]);
});

test("only the topic itself being viewed acknowledges its completion: not the dashboard, an overview, or a window in the background", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [idle("a", "t1", 30), idle("b", "u1", 30)] });
  const { app } = await openSoloWork(w);
  await app.waitFor("id:solo-threads-empty");
  w.activity = [idle("a", "t2", 1), { ...asking("b"), latest_done_task_id: "u2", latest_done_at: at(1) }];
  await poll(app);
  expect(listed(app, ["a", "b"])).toEqual(["a", "b"]);
  // The overview, and back: still not viewed.
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await poll(app);
  expect(app.count(row("a"))).toBe(1);
  noteIs(app, "a", "Completed, not viewed yet");
  await app.press("id:solo-overview-back");
  await app.waitFor("id:chat-solo-dashboard");
  await settle(app);
  expect(listed(app, ["a", "b"])).toEqual(["a", "b"]);
  // Viewed, in the topic: acknowledged, and remembered over other pages and their polls.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await poll(app);
  await app.press("id:chat-solo-back");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(listed(app, ["a", "b"])).toEqual(["b"]);
  // The one that asks was opened too: its question is not answered by that.
  await app.press(row("b"));
  await app.waitFor("text:Conversation of b.");
  await poll(app);
  await app.press("id:chat-solo-back");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(listed(app, ["a", "b"])).toEqual(["b"]);
  await app.press("id:nav-todo");
  await settle(app);
  await app.press("id:nav-chat");
  await settle(app, 2000);
  // An older completion that shows again after a deletion is not a new one.
  w.activity = [idle("a", "t1", 30), asking("b")];
  await poll(app);
  expect(app.count(row("a"))).toBe(0);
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
  await app.press("id:chat-solo-back");
  await app.waitFor("text:Solo answers here.");
  await poll(app);
  expect(listed(app, ["a"])).toEqual(["a"]);
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await poll(app);
  expect(listed(app, ["a"])).toEqual(["a"]);
  // Looked at, in the topic.
  await app.press(row("a"));
  await app.waitFor("text:Conversation of a.");
  await app.press("id:chat-solo-back");
  await app.waitFor("text:Solo answers here.");
  await settle(app);
  expect(listed(app, ["a"])).toEqual([]);
});

test("a new session starts from its own baseline: the archive is not unread", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1), thread("b", "Beta", 2)], activity: [idle("a", "t9", 1), idle("b", "u9", 1)] });
  const { app } = await openSoloWork(w);
  await app.waitFor("id:solo-threads-empty");
  expect(says(app, "id:solo-threads-section", "Nothing waits for you.")).toBe(true);
  await poll(app);
  expect(listed(app, ["a", "b"])).toEqual([]);
});

test("five rows at most in a section, the newest first; See all is there with none too", async () => {
  const many = Array.from({ length: 9 }, (_, n) => thread(`t${n}`, `A thread with a rather long title that does not fit in the column, number ${n}`, 10 + n));
  const jobs = Array.from({ length: 8 }, (_, n) => jobTopic(`j${n}`, `Job ${n}`, 30 + n));
  const w = world({
    topics: [...many, ...jobs],
    activity: many.map((item) => running(item.id)),
    runs: jobs.map((item, n) => run(`j${n}`, `run_${n}`)),
  });
  const { app } = await openSoloWork(w);
  await select(app, "working");
  expect(many.filter((item) => app.count(row(item.id)) > 0).map((item) => item.id)).toEqual(["t0", "t1", "t2", "t3", "t4"]);
  expect(jobs.filter((_, n) => app.count(job(`j${n}`)) > 0).length).toBe(5);
  expect(says(app, "id:solo-filter-working", "9")).toBe(true);
  // The whole title is the row's name and its tooltip.
  expect(app.count(`label:${many[0].title}, Running`)).toBeGreaterThan(0);

  const none = await openSoloWork(world());
  await none.app.waitFor("id:chat-solo-dashboard");
  expect(says(none.app, "id:solo-threads-section", "Nothing waits for you.")).toBe(true);
  expect(says(none.app, "id:solo-jobs-section", "No job is running.")).toBe(true);
  await select(none.app, "all");
  expect(says(none.app, "id:solo-threads-section", "No threads yet.")).toBe(true);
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
  expect([says(app, job("deep"), "Deep job"), says(app, job("deep"), "Running")]).toEqual([true, true]);
  await select(app, "working");
  expect(app.count(row("farther"))).toBe(1);
  // Asked for once, not at each look.
  await poll(app);
  expect(calls.filter((call) => call.uri === "/topics/far").length).toBe(1);
  // All reads on until it has its rows or there are no more.
  await select(app, "all");
  await settle(app, 2000);
  expect(["far", "farther"].filter((id) => app.count(row(id)) === 1)).toEqual(["far", "farther"]);
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await settle(app);
  expect(["far", "farther"].filter((id) => app.count(row(id)) === 1)).toEqual(["far", "farther"]);
});

test("loading, failed and empty are told apart, known rows stay over a failure, and it recovers by itself", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1)], activity: [asking("a")], runs: [], fail: new Set(["/topics/activity", "/todo/runs"]) });
  const { app } = await openSoloWork(w);
  await app.waitFor("id:solo-threads-error");
  // Not "nothing waits".
  expect(app.count("id:solo-threads-empty") + app.count("id:solo-jobs-empty")).toBe(0);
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
  expect(app.count(job("old"))).toBe(1);
  expect(app.count("id:solo-jobs-error")).toBe(0);
  await select(app, "working");
  expect(listed(app, ["a", "b"])).toEqual(["b"]);
});

test("another agent's work is never mixed in, and answers of the one left do not land", async () => {
  const other = world({ topics: [thread("theirs", "Their thread", 1)], activity: [asking("theirs")], runs: [run("their-job", "run_9")] });
  const w = world({ topics: [thread("mine", "My thread", 1)], activity: [asking("mine")], runs: [run("my-job", "run_1")], others: { ep_other: other } });
  const { app } = await openSoloWork(w, {
    endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
  });
  await app.waitFor(row("mine"));
  await select(app, "all");
  await app.host.send("morph.pop", { location: "/e/ep_other/chat/_solo" });
  await settle(app, 2000);
  await app.waitFor(row("theirs"));
  expect(app.count(row("mine")) + app.count(job("my-job"))).toBe(0);
  expect(app.count(job("their-job"))).toBe(1);
  // A fresh visit of that agent's dashboard.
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
  // No threads: the list at the left is there for the way back.
  await app.press("id:chat-solo-back");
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
  for (const id of ["solo-filter-waiting", "solo-filter-working", "solo-filter-all", "solo-threads-see-all", "solo-jobs-see-all", "solo-job-backup"]) {
    expect([id, app.count(`${SHEET} >> id:${id}`)]).toEqual([id, 1]);
  }
  // A selection made there is there the next time, and after the window was turned.
  await select(app, "all");
  await app.keyboard.press("escape");
  await settle(app);
  expect(app.count("role:dialog")).toBe(0);
  await app.setViewport(1280, 844);
  await settle(app);
  expect(says(app, "id:chat-solo-dashboard", "No threads yet.")).toBe(true);
  await app.setViewport(390, 844);
  await settle(app);
  await app.press(BUTTON);
  await settle(app);
  expect(says(app, SHEET, "No threads yet.")).toBe(true);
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
  // See all, the three selections, the first row.
  for (let i = 0; i < 5; i += 1) await app.keyboard.press("tab");
  w.topics = [thread("a", "Alpha again", 1), thread("b", "Beta", 2)];
  await poll(app);
  await app.waitFor(`${row("a")} >> text:Alpha again`);
  await app.keyboard.press("enter");
  await settle(app, 2000);
  await app.waitFor("text:Conversation of a.");
});

for (const [lang, words, empty] of [
  ["en", ["Wait for you", "Working", "All"], "Nothing waits for you."],
  ["zh", ["等你处理", "进行中", "全部"], "没有等你处理的线程。"],
  ["ja", ["あなた待ち", "実行中", "すべて"], "あなた待ちのスレッドはありません。"],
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
        expect(tabs(app, words)).toEqual([...words]);
        expect(says(app, "id:solo-threads-section", empty)).toBe(true);
        // Nothing is left in another language or as its key.
        expect(app.texts().filter((text) => text.startsWith("solo_"))).toEqual([]);
      }
    }
  });
}
