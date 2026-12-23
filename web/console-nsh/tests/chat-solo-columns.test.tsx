// Solo mode on a wide window (FT255): Solo's dashboard is the page's one column. It stands at the
// right of Solo's own conversation, and a topic opened from it has that same dashboard at its left,
// as the reader left it: the groups they opened, where they had scrolled. There it does what a
// page's list does: the open topic's row is the selected one, wherever its work moves it; Solo's own
// row, the first, is the way back and the selected one at Solo; and the toolbar pill's toggle shows
// and hides the dashboard in either place. (pages/chat/ChatPage.tsx, pages/solo/SoloDashboard.tsx.)
import { expect, test } from "nsh/test";
import { asking, idle, jobTopic, lastURL, openGroups, openSoloWork, poll, run, running, settle, thread, topic, world, type World } from "./soloWorkStub";

type App = Awaited<ReturnType<typeof openSoloWork>>["app"];
const DASHBOARD = "id:chat-solo-dashboard";
const TOGGLE = "id:chat-solo-dashboard-toggle";
const HOME = "id:solo-home";
const row = (id: string) => `id:solo-thread-${id}`;
const pin = (id: string) => `id:solo-pinned-${id}`;
const job = (id: string) => `id:solo-job-${id}`;
const panel = (id: string) => `id:solo-group-${id}-panel`;
const GROUPS = ["waiting", "working", "other"];
const open = (app: App) => GROUPS.filter((id) => app.count(panel(id)) === 1);
const selected = (app: App, part: string) => app.accessibility(part)?.selected === true;
const fill = (app: App, part: string) => app.viewStyle(part)?.backgroundColor ?? "";
/** Which of the rows given are the selected ones. */
const selectedOf = (app: App, parts: string[]) => parts.filter((part) => app.count(part) === 1 && selected(app, part));
const x = (app: App, part: string) => Math.round(app.layout(part)!.x);
const y = (app: App, part: string) => Math.round(app.layout(part)!.y);
/** Which side of the conversation the dashboard stands at. */
const side = (app: App) => (x(app, DASHBOARD) < x(app, "id:chat-composer") ? "left" : "right");
const dashboardKept = (app: App) =>
  app.host
    .calls()
    .filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === "mistermorph.chat.soloDashboard")
    .map((call) => String((call.data as any)?.value));

function work(): World {
  return world({
    topics: [
      thread("ask", "Which city", 2),
      thread("run", "Build report", 3),
      thread("idle", "Old notes", 4),
      thread("rest", "Later work", 5),
      topic("plain", "Trip plans", 6, { tags: ["pinned"] }),
      jobTopic("backup", "Nightly backup", 7),
    ],
    activity: [asking("ask"), running("run"), running("_cron_backup", { cron_running: 1 })],
    runs: [run("backup", "run_1")],
  });
}

test("a thread opened from the dashboard has that dashboard at its left: the groups the reader opened, and where they had scrolled", async () => {
  // A short window, so the dashboard scrolls.
  const { app } = await openSoloWork(work(), { width: 1280, height: 420 });
  await app.waitFor(DASHBOARD);
  await openGroups(app, ["other"]);
  expect(open(app)).toEqual(["waiting", "other"]);
  expect(side(app)).toBe("right");
  expect(app.count("id:chat-topic-sidebar")).toBe(0);
  const unscrolled = y(app, row("idle"));
  const head = y(app, "id:chat-solo-dashboard-head");
  await app.scroll("id:chat-solo-dashboard-scroll", 140);
  await settle(app);
  const scrolled = y(app, row("idle"));
  expect(unscrolled - scrolled).toBeGreaterThan(100);
  // The head (Solo's row, once a thread is open) stays while the rows scroll, so the way back is always there.
  expect([y(app, "id:chat-solo-dashboard-head"), app.layout("id:chat-solo-dashboard-head")!.clipped]).toEqual([head, false]);
  const before = { width: app.layout(DASHBOARD)!.width, rest: y(app, row("rest")) };
  await app.press(row("idle"));
  await app.waitFor("text:Conversation of idle.");
  await settle(app, 1500);
  expect(lastURL(app)).toBe("/e/default/chat/idle");
  // One column, on the other side: no topic list in its place, and no second dashboard.
  expect(side(app)).toBe("left");
  expect(x(app, DASHBOARD)).toBe(x(app, "id:chat-columns"));
  expect(app.count(DASHBOARD)).toBe(1);
  expect(app.count("id:chat-topic-sidebar")).toBe(0);
  expect(app.layout(DASHBOARD)!.width).toBe(before.width);
  // As it was: the same groups open, the rows where they were in the scroller.
  expect(open(app)).toEqual(["waiting", "other"]);
  expect([y(app, row("idle")), y(app, row("rest"))]).toEqual([scrolled, before.rest]);
  // From thread to thread there, and to a job's topic, by the same rows; "see all" is there too.
  await app.press(row("rest"));
  await app.waitFor("text:Conversation of rest.");
  await settle(app, 1500);
  expect(side(app)).toBe("left");
  expect([open(app), y(app, row("idle"))]).toEqual([["waiting", "other"], scrolled]);
  expect(app.count("id:solo-threads-see-all") + app.count("id:solo-jobs-see-all")).toBe(2);
  // And back at Solo it is at the right again, still as it was.
  await app.press(HOME);
  await app.waitFor("text:Solo answers here.");
  await settle(app, 1500);
  expect(side(app)).toBe("right");
  expect([open(app), y(app, row("idle"))]).toEqual([["waiting", "other"], scrolled]);
});

test("the open topic's row is the selected one, in each section that lists it, and only it", async () => {
  const { app } = await openSoloWork(work());
  await app.waitFor(DASHBOARD);
  await openGroups(app);
  const rows = [HOME, pin("plain"), row("ask"), row("run"), row("idle"), row("rest"), job("backup")];
  // At Solo nothing is selected, and Solo's own row is not there.
  expect(app.count(HOME)).toBe(0);
  expect(selectedOf(app, rows.slice(1))).toEqual([]);
  const quiet = fill(app, row("run"));
  await app.press(row("run"));
  await app.waitFor("text:Conversation of run.");
  await settle(app, 1500);
  expect(selectedOf(app, rows)).toEqual([row("run")]);
  // The topic list's selection: a soft fill, and nothing on the others, Solo's row included.
  expect(fill(app, row("run"))).not.toBe(quiet);
  expect([fill(app, HOME), fill(app, row("ask"))]).toEqual([quiet, quiet]);
  // A pinned topic and a job's are topics opened from it too.
  await app.press(pin("plain"));
  await app.waitFor("text:Conversation of plain.");
  await settle(app, 1500);
  expect(selectedOf(app, rows)).toEqual([pin("plain")]);
  await app.press(job("backup"));
  await app.waitFor("text:Conversation of _cron_backup.");
  await settle(app, 1500);
  expect(selectedOf(app, rows)).toEqual([job("backup")]);
  // Opened by its address, it is the selected one as well.
  const direct = await openSoloWork(work(), { location: "/e/default/chat/ask" });
  await direct.app.waitFor("text:Conversation of ask.");
  await direct.app.waitFor(row("ask"));
  expect(selectedOf(direct.app, rows)).toEqual([row("ask")]);
  expect(side(direct.app)).toBe("left");
});

test("the open thread's row moves with its work from group to group, and stays the selected one", async () => {
  const w = work();
  const { app } = await openSoloWork(w);
  await app.waitFor(DASHBOARD);
  await openGroups(app);
  await app.press(row("run"));
  await app.waitFor("text:Conversation of run.");
  await settle(app, 1500);
  const where = () => GROUPS.filter((id) => app.count(`${panel(id)} >> ${row("run")}`) === 1);
  expect([where(), selected(app, row("run"))]).toEqual([["working"], true]);
  // It asks the reader something: it waits for them now.
  w.activity = [asking("ask"), asking("run")];
  await poll(app);
  expect([where(), selected(app, row("run"))]).toEqual([["waiting"], true]);
  expect(selectedOf(app, [HOME, row("ask"), row("run"), row("idle"), row("rest")])).toEqual([row("run")]);
  // Answered and done: it is one of the other threads (the reader is looking at it, so nothing waits).
  w.activity = [asking("ask"), idle("run", "t9", 0)];
  await poll(app);
  expect([where(), selected(app, row("run"))]).toEqual([["other"], true]);
  // At work again.
  w.activity = [asking("ask"), running("run")];
  await poll(app);
  expect([where(), selected(app, row("run"))]).toEqual([["working"], true]);
  expect(app.shows("text:Conversation of run.")).toBe(true);
});

test("Solo's row is the way back from a thread, at the dashboard's head; at Solo itself it is not there", async () => {
  const { app } = await openSoloWork(work());
  await app.waitFor(DASHBOARD);
  // At Solo there is nowhere to go back to: no row, and the head keeps its place over the sections.
  expect(app.count(HOME)).toBe(0);
  // Solo offers no "new thread" button, there or beside a thread.
  const noNewThread = (a: typeof app) => [a.count("id:solo-threads-new"), a.count("id:solo-threads-new-mobile"), a.count("label:New thread")];
  expect(noNewThread(app)).toEqual([0, 0, 0]);
  const head = y(app, "id:solo-pinned-section");
  await app.press(row("ask"));
  await app.waitFor("text:Conversation of ask.");
  await settle(app, 1500);
  expect(app.count(`${DASHBOARD} >> ${HOME}`)).toBe(1);
  expect(app.accessibility(HOME)).toMatchObject({ role: "button", label: "Back to Solo" });
  // Over the sections, which stand where they stood.
  expect(y(app, HOME)).toBeLessThan(y(app, "id:solo-pinned-section"));
  expect(y(app, "id:solo-pinned-section")).toBe(head);
  // No other way back takes room there: the row is it.
  expect(app.count("id:chat-solo-back")).toBe(0);
  expect(noNewThread(app)).toEqual([0, 0, 0]);
  await app.press(HOME);
  await app.waitFor("text:Solo answers here.");
  await settle(app, 1500);
  expect(lastURL(app)).toBe("/e/default/chat/_solo");
  expect(app.count(HOME)).toBe(0);
  expect(side(app)).toBe("right");
  // With no thread at all there is none either.
  const none = await openSoloWork(world());
  await none.app.waitFor(DASHBOARD);
  expect(none.app.count(HOME)).toBe(0);
  expect(none.app.count("id:solo-pinned-empty")).toBe(1);
  // A phone's sheet lies over Solo's conversation: it has no row for it.
  const phone = await openSoloWork(work(), { width: 390, height: 844 });
  // Its toolbar pill has the dashboard's entry, and no "new thread" beside it.
  await phone.app.waitFor("id:chat-toolbar >> id:chat-solo-threads-button");
  expect(noNewThread(phone.app)).toEqual([0, 0, 0]);
  await phone.app.press("id:chat-solo-threads-button");
  await settle(phone.app);
  await phone.app.waitFor("id:chat-solo-threads >> id:solo-pinned-section");
  expect(phone.app.count(HOME)).toBe(0);
  expect(noNewThread(phone.app)).toEqual([0, 0, 0]);
});

test("a topic opened from an overview has the way back there over the dashboard, and Solo's row still goes to Solo", async () => {
  const { app } = await openSoloWork(work());
  await app.waitFor(DASHBOARD);
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await app.press(row("idle"));
  await settle(app, 2000);
  await app.waitFor("text:Conversation of idle.");
  expect(side(app)).toBe("left");
  expect(app.count(`${DASHBOARD} >> id:chat-solo-back`)).toBe(1);
  expect(app.count("label:Back to Solo threads")).toBeGreaterThan(0);
  await app.press(HOME);
  await app.waitFor("text:Solo answers here.");
  await settle(app, 1500);
  expect(lastURL(app)).toBe("/e/default/chat/_solo");
  expect(app.count("id:chat-solo-back")).toBe(0);
});

test("the toolbar pill's toggle hides and shows the dashboard beside Solo; beside a thread the dashboard always stands and has no toggle", async () => {
  const { app } = await openSoloWork(work());
  await app.waitFor(DASHBOARD);
  await openGroups(app, ["other"]);
  const toggle = () => [app.count(`id:chat-toolbar >> ${TOGGLE}`), app.accessibility(TOGGLE)?.label];
  expect(toggle()).toEqual([1, "Hide Solo dashboard"]);
  // Beside a thread the dashboard is the page's list, with the way back: no toggle for it.
  await app.press(row("idle"));
  await app.waitFor("text:Conversation of idle.");
  await settle(app, 1500);
  expect([side(app), app.count(DASHBOARD), app.count(TOGGLE)]).toEqual(["left", 1, 0]);
  // Back at Solo the toggle is there again, and hides the dashboard at the right.
  await app.press(HOME);
  await app.waitFor("text:Solo answers here.");
  await settle(app, 1500);
  expect(toggle()).toEqual([1, "Hide Solo dashboard"]);
  await app.press(TOGGLE);
  await app.waitFor(DASHBOARD, { state: "gone" });
  await settle(app, 1500);
  expect(dashboardKept(app)).toEqual(["false"]);
  expect(toggle()).toEqual([1, "Show Solo dashboard"]);
  expect(app.count("id:chat-topic-sidebar")).toBe(0);
  // Shown again at Solo, at the right.
  await app.press(TOGGLE);
  await app.waitFor(DASHBOARD);
  await settle(app, 1500);
  expect([side(app), dashboardKept(app)]).toEqual(["right", ["false", "true"]]);
});
