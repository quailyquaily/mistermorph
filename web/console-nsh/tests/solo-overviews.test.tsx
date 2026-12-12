// Solo's two overview pages (pages/solo/SoloOverviewPages.tsx, FT215, FT218): every thread in the
// dashboard's groups, the jobs' topics, and the way between them, their topics and Solo.
import { expect, test } from "nsh/test";
import { nextTopicOrigin } from "../lib/topicOrigin";
import { classifyPageMotion } from "../lib/navMotion";
import { isNavPathActive } from "../lib/shell";
import { LOCAL_REF, localEndpoint, MOBILE_LOCATION_KEY, scrollProbe } from "./harness";
import { asking, approving, historyOf, idle, jobTopic, lastURL, openGroups, openSoloWork, poll, queued, run, running, settle, tabHistory, thread, topic, world, type World } from "./soloWorkStub";

type App = Awaited<ReturnType<typeof openSoloWork>>["app"];
const PHONE = { width: 390, height: 844 };
const THREADS = "/e/default/solo/threads";
const JOBS = "/e/default/solo/jobs";
const row = (id: string) => `id:solo-thread-${id}`;
const job = (id: string) => `id:solo-job-${id}`;
const says = (app: App, part: string, text: string) => app.count(`${part} >> text:${text}`) > 0;
const section = (page: "threads" | "jobs", id: string) => `id:solo-${page}-page-${id}`;
/** Which of the threads (or jobs) each section lists; none is listed twice. */
const threadsIn = (app: App, ids: string[]) =>
  ["waiting", "working", "other"].map((group) => ids.filter((id) => app.count(`${section("threads", group)} >> ${row(id)}`) === 1 && app.count(row(id)) === 1));
const JOB_IDS = ["live", "queue", "over", "deleted", "never"];
const jobsIn = (app: App, ids = JOB_IDS) =>
  ["working", "other"].map((group) => ids.filter((id) => app.count(`${section("jobs", group)} >> ${job(id)}`) === 1 && app.count(job(id)) === 1));
const heads = (app: App, words: string[]) => app.texts().filter((text) => words.includes(text));
const noTabs = (app: App) => expect(app.count("role:tab") + app.count("role:tablist")).toBe(0);

function mixed(): World {
  return world({
    topics: [
      topic("plain", "Trip plans", 1),
      thread("ask", "Which city", 2),
      thread("run", "Build report", 3),
      thread("idle", "Old notes", 4),
      jobTopic("live", "Nightly backup", 5),
      jobTopic("queue", "Report", 6),
      jobTopic("over", "Cleanup", 7),
      jobTopic("deleted", "A one-time job", 8),
    ],
    activity: [asking("ask"), running("run"), running("_cron_live", { cron_running: 1 }), queued("_cron_queue")],
    tasks: [
      { id: "live", title: "Nightly backup", enabled: true, cron: "0 1 * * *" },
      { id: "never", title: "Never ran", enabled: true, cron: "0 2 * * *" },
    ],
    runs: [run("live", "run_1"), run("queue", "run_2", { state: "queued" })],
    finished: [{ id: "over", run_id: "run_0", status: "failed" }],
  });
}

test("See all opens every thread in its section, with headings, counts and no tabs; Back goes to Solo", async () => {
  const { app } = await openSoloWork(mixed());
  await app.waitFor("id:solo-group-working");
  // What is shut in the dashboard is there on the page all the same.
  expect(app.count("id:solo-group-working-panel")).toBe(0);
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await settle(app);
  expect(lastURL(app)).toBe(THREADS);
  noTabs(app);
  expect(heads(app, ["Wait for you", "Working", "Other threads"])).toEqual(["Wait for you", "Working", "Other threads"]);
  for (const name of ["Wait for you, 1", "Working, 1", "Other threads, 1"]) expect([name, app.count(`role:header[${name}]`)]).toEqual([name, 1]);
  expect(threadsIn(app, ["ask", "run", "idle"])).toEqual([["ask"], ["run"], ["idle"]]);
  expect(app.count(row("plain")) + app.count(row("_solo")) + app.count(row("_cron_live"))).toBe(0);
  expect(historyOf(app).slice(-1).map(({ op }) => op)).toEqual(["push"]);
  await app.press("id:solo-overview-back");
  await app.waitFor("text:Solo answers here.");
  expect(lastURL(app)).toBe("/e/default/chat/_solo");
  await app.waitFor("id:chat-solo-dashboard");
});

test("live changes move a thread once between the sections; only the thread itself being viewed acknowledges it", async () => {
  const ids = ["ask", "run", "idle"];
  const w = mixed();
  const { app } = await openSoloWork(w, { location: THREADS });
  await app.waitFor(row("ask"));
  expect(threadsIn(app, ids)).toEqual([["ask"], ["run"], ["idle"]]);
  w.activity = [running("ask"), queued("run"), approving("idle")];
  await poll(app);
  expect(threadsIn(app, ids)).toEqual([["idle"], ["ask"], ["run"]]);
  expect(says(app, row("run"), "Queued")).toBe(true);
  w.activity = [idle("ask", "t1", 0), idle("run"), idle("idle")];
  await poll(app);
  // Failed or canceled work is no completion; a completion waits until it is viewed, over the page's polls.
  expect(threadsIn(app, ids)).toEqual([["ask"], [], ["run", "idle"]]);
  expect(says(app, section("threads", "working"), "No thread is working.")).toBe(true);
  await poll(app);
  expect(threadsIn(app, ids)).toEqual([["ask"], [], ["run", "idle"]]);
  await app.press(row("ask"));
  await app.waitFor("text:Conversation of ask.");
  await poll(app);
  await app.press("id:chat-solo-back");
  await app.waitFor("id:solo-threads-page");
  await settle(app);
  expect(threadsIn(app, ids)).toEqual([[], [], ["ask", "run", "idle"]]);
  expect(says(app, section("threads", "waiting"), "Nothing waits for you.")).toBe(true);
});

test("the jobs' page: Working is the preview, the others every other job topic, queued and ended told from running, gone jobs kept, jobs that never ran not listed", async () => {
  const w = mixed();
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(job("live"));
  await app.press("id:solo-jobs-see-all");
  await app.waitFor("id:solo-jobs-page");
  await settle(app);
  expect(lastURL(app)).toBe(JOBS);
  noTabs(app);
  for (const name of ["Working, 1", "Other job topics, 3"]) expect([name, app.count(`role:header[${name}]`)]).toEqual([name, 1]);
  expect(jobsIn(app)).toEqual([["live"], ["queue", "over", "deleted"]]);
  expect(says(app, job("live"), "Running")).toBe(true);
  expect(says(app, job("queue"), "Queued")).toBe(true);
  expect(says(app, job("over"), "/^Failed/")).toBe(true);
  expect(app.count("id:solo-job-queue-running") + app.count("id:solo-job-over-running")).toBe(0);
  // A run ends while the page is open: its topic is another one now; a canceled run says so.
  w.runs = [];
  w.activity = [];
  w.finished = [
    { id: "live", run_id: "run_1", status: "done" },
    { id: "deleted", run_id: "run_4", status: "canceled" },
  ];
  await poll(app);
  expect(jobsIn(app)).toEqual([[], ["live", "queue", "over", "deleted"]]);
  expect(says(app, job("live"), "/^Done/")).toBe(true);
  expect(says(app, job("deleted"), "/^Stopped/")).toBe(true);
  expect(says(app, section("jobs", "working"), "No job is running.")).toBe(true);
  expect(calls.filter((call) => call.uri && call.method.toUpperCase() !== "GET").length).toBe(0);
});

test("a link from before the sections begins at the one it names, once: not over the reader's scroll, and not over a place come back to", async () => {
  // With the old one, a whole first page: none of it waits to be loaded.
  const waiting = Array.from({ length: 27 }, (_, n) => thread(`w${n}`, `Waits ${n}`, n + 1));
  const work = Array.from({ length: 22 }, (_, n) => thread(`r${n}`, `Runs ${n}`, n + 1));
  const w = world({ topics: [...waiting, ...work, thread("old", "Old notes", 900)], activity: [...waiting.map((item) => asking(item.id)), ...work.map((item) => running(item.id))] });
  const key = (page: string) => `${page}|${LOCAL_REF}|2|sections`;
  const at = async (location: string, options = {}) => {
    const opened = await openSoloWork(w, { location, scrollProbe: true, ...options });
    await opened.app.waitFor(row("w0"));
    await settle(opened.app, 5000);
    return { ...opened, place: () => scrollProbe(opened.app).live(key("soloThreads")) ?? 0 };
  };
  const working = await at(`${THREADS}?show=working`);
  // Every section is there: the link hides none.
  for (const id of ["w0", "r0", "old"]) expect(working.app.count(row(id))).toBe(1);
  noTabs(working.app);
  expect(working.place()).toBeGreaterThan(1200);
  const start = working.place();
  // It stays as the lists are refreshed; the reader goes elsewhere, opens a topic and comes back there.
  await poll(working.app);
  expect(working.place()).toBe(start);
  await working.app.scroll("id:solo-threads-page-list", -start);
  await settle(working.app);
  expect(working.place()).toBe(0);
  await working.app.press(row("w0"));
  await working.app.waitFor("text:Conversation of w0.");
  await working.app.press("id:chat-solo-back");
  await settle(working.app, 5000);
  expect(lastURL(working.app)).toBe(`${THREADS}?show=working`);
  await working.app.waitFor(row("w0"));
  expect(working.place()).toBe(0);
  // The first section, All, none and one that does not exist: the page from its top.
  for (const show of ["waiting", "all", "nonsense"]) {
    const { place } = await at(`${THREADS}?show=${show}`);
    expect([show, place()]).toEqual([show, 0]);
  }
  const phone = await at(`${THREADS}?show=working`, PHONE);
  expect(phone.place()).toBeGreaterThan(1200);
});

test("a thread opened from the page is that thread; Back returns to the same place, then to Solo", async () => {
  const many = Array.from({ length: 40 }, (_, n) => thread(`t${n}`, `Thread ${n}`, n + 1));
  const { app } = await openSoloWork(world({ topics: many }), { location: `${THREADS}?show=all`, scrollProbe: true });
  await app.waitFor(row("t0"));
  const probe = scrollProbe(app);
  const key = `soloThreads|${LOCAL_REF}|2|sections`;
  await app.scroll("id:solo-threads-page-list", 900);
  await settle(app);
  expect(probe.live(key)).toBeGreaterThan(600);
  const place = probe.live(key)!;
  await app.press(row("t20"));
  await settle(app, 2000);
  await app.waitFor("text:Conversation of t20.");
  expect(lastURL(app)).toBe("/e/default/chat/t20");
  expect(app.count("label:Back to Solo threads")).toBeGreaterThan(0);
  probe.mark();
  await app.press("id:chat-solo-back");
  await settle(app, 4000);
  expect(lastURL(app)).toBe(`${THREADS}?show=all`);
  expect(probe.live(key)).toBe(place);
  expect(app.count(row("t20"))).toBe(1);
  await app.press("id:solo-overview-back");
  await app.waitFor("text:Solo answers here.");
  // A thread opened from the dashboard then goes back to Solo, as it did.
  await settle(app);
  await openGroups(app, ["other"]);
  await app.press(row("t0"));
  await app.waitFor("text:Conversation of t0.");
  await app.press("id:solo-home");
  await app.waitFor("text:Solo answers here.");
  expect(lastURL(app)).toBe("/e/default/chat/_solo");
});

test("a job's topic opened from the page in Solo mode is its conversation, not Solo, and Back returns to the jobs", async () => {
  const { app } = await openSoloWork(mixed(), { location: `${JOBS}?show=all` });
  await app.waitFor(job("deleted"));
  await app.press(job("deleted"));
  await settle(app, 2000);
  await app.waitFor("text:Conversation of _cron_deleted.");
  await poll(app);
  expect(lastURL(app)).toBe("/e/default/chat/_cron_deleted");
  // Its context page and back is still within the topic; the way back holds.
  await app.press("id:chat-solo-back");
  await settle(app, 1000);
  expect(lastURL(app)).toBe(`${JOBS}?show=all`);
  await app.waitFor(job("deleted"));
});

test("a phone: the pages slide over Solo without the bottom navigation, Android's Back steps back through them, the history has no extra entries", async () => {
  const { app } = await openSoloWork(mixed(), { ...PHONE, platform: "android" });
  await app.waitFor("id:chat-solo-threads-button");
  await app.press("id:chat-solo-threads-button");
  await settle(app);
  await app.press("id:solo-threads-see-all");
  await settle(app, 2000);
  expect(app.count("role:dialog")).toBe(0);
  await app.waitFor("id:solo-threads-page");
  expect(app.count("id:mobile-nav-chat")).toBe(0);
  // Each step in slides in, and each step back out, though Solo's address and a topic's are equally deep.
  const came = (how: string) => expect([how, app.count(`id:page-layer.in.${how}`)]).toEqual([how, 1]);
  came("push");
  await app.press(row("ask"));
  await settle(app, 2000);
  await app.waitFor("text:Conversation of ask.");
  came("push");
  await app.back();
  await settle(app, 2000);
  await app.waitFor("id:solo-threads-page");
  came("pop");
  expect(app.count(row("ask"))).toBe(1);
  await app.back();
  await settle(app, 2000);
  await app.waitFor("text:Solo answers here.");
  came("pop");
  expect(app.count("id:solo-threads-page")).toBe(0);
  // The bar's arrow, the same.
  await app.press("id:chat-solo-threads-button");
  await settle(app);
  await app.press("id:solo-jobs-see-all");
  await settle(app, 2000);
  await app.press(job("live"));
  await settle(app, 2000);
  await app.waitFor("text:Conversation of _cron_live.");
  await app.press("id:chat-back");
  await settle(app, 2000);
  await app.waitFor("id:solo-jobs-page");
  await app.press("id:solo-overview-back");
  await settle(app, 2000);
  await app.waitFor("text:Solo answers here.");
});

test("an address opens its page, whatever it was to show; the browser's back and forward go between Solo, the page and its topic", async () => {
  const w = mixed();
  const { app } = await openSoloWork(w, { location: `${THREADS}?show=working` });
  await app.waitFor("id:solo-threads-page");
  expect([app.count(row("run")), app.count(row("ask")), app.count(row("idle"))]).toEqual([1, 1, 1]);
  await app.press(row("run"));
  await settle(app, 1500);
  await app.waitFor("text:Conversation of run.");
  // The browser stepped back, then forward: the way back from the topic is the page again.
  await app.host.send("morph.pop", { location: `${THREADS}?show=working` });
  await settle(app, 1500);
  await app.waitFor(row("run"));
  await app.host.send("morph.pop", { location: "/e/default/chat/run" });
  await settle(app, 1500);
  await app.waitFor("text:Conversation of run.");
  await app.press("id:chat-solo-back");
  await settle(app, 1500);
  expect(lastURL(app)).toBe(`${THREADS}?show=working`);
  // What does not exist is the page; a topic opened by its own address goes back to Solo.
  const odd = await openSoloWork(w, { location: `${THREADS}?show=nonsense` });
  await odd.app.waitFor(row("ask"));
  expect(odd.app.count(row("run"))).toBe(1);
  const direct = await openSoloWork(w, { location: "/e/default/chat/run" });
  await direct.app.waitFor("text:Conversation of run.");
  await direct.app.press("id:solo-home");
  await direct.app.waitFor("text:Solo answers here.");
  // Without the endpoint in it, as the other pages' addresses.
  const short = await openSoloWork(w, { location: "/solo/jobs?show=all" });
  await short.app.waitFor(job("over"));
  // In Topics mode the pages are the same, and so is the way back from a topic.
  const topics = await openSoloWork(w, { location: `${THREADS}?show=all`, kv: { "mistermorph.chatMode": "topics" } });
  await topics.app.waitFor(row("idle"));
  await topics.app.press(row("idle"));
  await settle(topics.app, 1500);
  await topics.app.waitFor("text:Conversation of idle.");
  expect(topics.app.count("id:chat-topics-title")).toBe(1);
  await topics.app.press("id:chat-solo-back");
  await settle(topics.app, 1500);
  await topics.app.waitFor("id:solo-threads-page");
});

/** A browser's tab with the console in it. */
async function openTab(w: World, location: string, options: Parameters<typeof openSoloWork>[1] = {}) {
  const tab = tabHistory(location);
  const opened = await openSoloWork(w, { location, ...options, host: { ...tab.host, ...(options.host || {}) } });
  tab.attach(opened.app);
  const on = async (url: string, part: string) => {
    await settle(opened.app, 1500);
    await opened.app.waitFor(part);
    expect(tab.here()).toBe(url);
  };
  /** Presses a way back that the page steps its history for, and waits for the step. */
  const stepBack = async (part: string) => {
    const before = tab.steps();
    await opened.app.press(part);
    await opened.app.waitUntil(() => tab.steps() > before);
    await tab.idle();
    expect(tab.steps()).toBe(before + 1);
  };
  return { ...opened, tab, on, stepBack };
}
const CONVERSATION = (id: string) => `text:Conversation of ${id}.`;
const SOLO_AT = "/e/default/chat/_solo";
const SOLO_SAYS = "text:Solo answers here.";

for (const [name, size, back] of [
  ["a wide window", {}, "id:chat-solo-back"],
  ["a phone's browser", PHONE, "id:chat-back"],
] as const) {
  test(`${name}: Back from a topic is the history's own step: the page is in it once, the browser's Back goes on to Solo and its Forward to the topic`, async () => {
    const { app, tab, on, stepBack } = await openTab(mixed(), SOLO_AT, size);
    if ("width" in size) {
      await app.press("id:chat-solo-threads-button");
      await settle(app);
    }
    // The browser's own step over an open sheet's entry, which nsh takes as the sheet closes.
    await app.press("id:solo-threads-see-all");
    await on(THREADS, "id:solo-threads-page");
    await app.press(row("ask"));
    await on("/e/default/chat/ask", CONVERSATION("ask"));
    const written = tab.entries();
    expect(written).toEqual([SOLO_AT, THREADS, "/e/default/chat/ask"]);
    // Pressed twice: one step.
    const first = stepBack(back);
    const second = app.press(back).catch(() => {});
    await first;
    await second;
    expect(tab.steps()).toBe(1);
    await on(THREADS, "id:solo-threads-page");
    expect(tab.entries()).toEqual(written);
    // The browser's Back: Solo, not the page again.
    await tab.back();
    await on(SOLO_AT, SOLO_SAYS);
    expect(app.count("id:solo-threads-page")).toBe(0);
    await tab.forward();
    await on(THREADS, "id:solo-threads-page");
    await tab.forward();
    await on("/e/default/chat/ask", CONVERSATION("ask"));
    // In by the history too, the way back is the same.
    await stepBack(back);
    await on(THREADS, "id:solo-threads-page");
    // And the page's own Back to Solo is a step as well.
    await stepBack("id:solo-overview-back");
    await on(SOLO_AT, SOLO_SAYS);
    expect(tab.entries()).toEqual(written);
    expect(await tab.back()).toBe(false);
  });
}

test("a job's topic from the jobs' page: the history goes back to the page, then to Solo", async () => {
  const { app, tab, on, stepBack } = await openTab(mixed(), SOLO_AT);
  await app.press("id:solo-jobs-see-all");
  await on(JOBS, "id:solo-jobs-page");
  await app.press(job("over"));
  await on("/e/default/chat/_cron_over", CONVERSATION("_cron_over"));
  await stepBack("id:chat-solo-back");
  await on(JOBS, job("over"));
  expect(tab.entries()).toEqual([SOLO_AT, JOBS, "/e/default/chat/_cron_over"]);
  await tab.back();
  await on(SOLO_AT, SOLO_SAYS);
});

test("opened by its address there is no entry to step back to: Solo takes the place of the page, or of the topic", async () => {
  const page = await openTab(mixed(), `${THREADS}?show=all`);
  await page.app.waitFor(row("idle"));
  await page.app.press(row("idle"));
  await page.on("/e/default/chat/idle", CONVERSATION("idle"));
  await page.stepBack("id:chat-solo-back");
  await page.on(`${THREADS}?show=all`, row("idle"));
  expect(page.tab.entries()).toEqual([`${THREADS}?show=all`, "/e/default/chat/idle"]);
  await page.app.press("id:solo-overview-back");
  await page.on(SOLO_AT, SOLO_SAYS);
  expect(page.tab.entries()).toEqual([SOLO_AT, "/e/default/chat/idle"]);
  expect(await page.tab.back()).toBe(false);
  const topic = await openTab(mixed(), "/e/default/chat/idle");
  await topic.app.waitFor(CONVERSATION("idle"));
  await topic.app.press("id:solo-home");
  await topic.on(SOLO_AT, SOLO_SAYS);
  expect(topic.tab.entries()).toEqual([SOLO_AT]);
});

test("a step the browser does not take (or takes elsewhere) ends in the page all the same, and the desktop app has none", async () => {
  // The tab's step is a frame's own: no address comes of it.
  const stuck = await openTab(mixed(), SOLO_AT, { host: { "morph.history.back": null } });
  await stuck.app.press("id:solo-threads-see-all");
  await stuck.on(THREADS, "id:solo-threads-page");
  await stuck.app.press(row("ask"));
  await stuck.on("/e/default/chat/ask", CONVERSATION("ask"));
  await stuck.app.press("id:chat-solo-back");
  await stuck.on(THREADS, "id:solo-threads-page");
  // Another page gone to while the step is waited for: the wait brings nothing back.
  await stuck.app.press(row("ask"));
  await stuck.on("/e/default/chat/ask", CONVERSATION("ask"));
  await stuck.app.press("id:chat-solo-back");
  await stuck.app.press("id:nav-contacts");
  await settle(stuck.app, 4000);
  expect(stuck.tab.here()).toBe("/e/default/contacts");

  const asked: string[] = [];
  const desktop = await openTab(mixed(), SOLO_AT, { runtime: "desktop", host: { "morph.history.back": () => (asked.push("back"), null) } });
  await desktop.app.press("id:solo-threads-see-all");
  await desktop.on(THREADS, "id:solo-threads-page");
  await desktop.app.press(row("ask"));
  await desktop.on("/e/default/chat/ask", CONVERSATION("ask"));
  await desktop.app.press("id:chat-solo-back");
  await desktop.on(THREADS, "id:solo-threads-page");
  await desktop.app.press("id:solo-overview-back");
  await desktop.on(SOLO_AT, SOLO_SAYS);
  expect(asked).toEqual([]);
});

for (const platform of ["android", "ios"] as const) {
  test(`${platform}: the app's own history steps back with each way back, then Back leaves no page to come to again`, async () => {
    const { app } = await openSoloWork(mixed(), { ...PHONE, platform });
    const at = () => String(app.storage()[MOBILE_LOCATION_KEY] || "");
    await app.press("id:chat-solo-threads-button");
    await settle(app);
    await app.press("id:solo-threads-see-all");
    await settle(app, 2000);
    await app.press(row("ask"));
    await settle(app, 2000);
    expect(at()).toBe("/e/default/chat/ask");
    if (platform === "android") await app.back();
    else await app.press("id:chat-back");
    await settle(app, 2000);
    expect(at()).toBe(THREADS);
    if (platform === "android") await app.back();
    else await app.press("id:solo-overview-back");
    await settle(app, 2000);
    expect(at()).toBe(SOLO_AT);
    expect(app.count("id:solo-threads-page")).toBe(0);
    // Opened on the page's address (the app came back to it): Back goes to Solo, a topic's Back to the page.
    const direct = await openSoloWork(mixed(), { ...PHONE, platform, location: `${JOBS}?show=all` });
    await direct.app.waitFor(job("over"));
    await direct.app.press(job("over"));
    await settle(direct.app, 2000);
    await direct.app.press("id:chat-back");
    await settle(direct.app, 2000);
    await direct.app.waitFor(job("over"));
    await direct.app.press("id:solo-overview-back");
    await settle(direct.app, 2000);
    await direct.app.waitFor(SOLO_SAYS);
  });
}

test("a late /todo/runs answer does not bring an ended run back, nor does a late failure say the runs are unknown", async () => {
  const w = world({ topics: [jobTopic("a", "Job A", 1), jobTopic("b", "Job B", 2)], runs: [run("a", "run_1")] });
  const { app, calls } = await openSoloWork(w, { location: JOBS });
  await app.waitFor(job("a"));
  const asked = () => calls.filter((call) => call.uri === "/todo/runs").length;
  // The next look's answer says run_1 and comes after the look after it, which says run_2.
  w.slow.set("/todo/runs", 8000);
  const before = asked();
  await app.clock!.runFor(5500);
  expect(w.slow.size).toBe(0);
  w.runs = [run("b", "run_2")];
  w.finished = [{ id: "a", run_id: "run_1", status: "done" }];
  await app.clock!.runFor(5500);
  expect(asked() - before).toBe(2);
  expect(jobsIn(app, ["a", "b"])).toEqual([["b"], ["a"]]);
  // At each moment until well after the late one came.
  for (let i = 0; i < 10; i += 1) {
    await app.clock!.runFor(500);
    expect(jobsIn(app, ["a", "b"])).toEqual([["b"], ["a"]]);
  }
  // A late failure over a newer success.
  w.slow.set("/todo/runs", 8000);
  w.fail.add("/todo/runs");
  await app.clock!.runFor(5500);
  w.fail.clear();
  await app.clock!.runFor(8500);
  expect(app.count("id:solo-jobs-page-error")).toBe(0);
  expect(jobsIn(app, ["a", "b"])).toEqual([["b"], ["a"]]);
});

test("a late /topics answer brings no deleted thread and no old title back, and leaves a newer thread listed", async () => {
  const w = world({ topics: [thread("a", "Alpha", 3), thread("b", "Beta", 2)], activity: [asking("a"), asking("b")] });
  // The chat page and the dashboard both read the first page: one's answer is late, the other's is not.
  const { app, calls } = await openSoloWork(w, { location: "/e/default/chat/_solo" });
  await app.waitFor(row("a"));
  const pages = () => calls.filter((call) => call.uri === "/topics?limit=50").length;
  w.slow.set("/topics", 14_000);
  for (let i = 0; i < 24 && w.slow.size > 0; i += 1) await app.clock!.runFor(250);
  expect(w.slow.size).toBe(0);
  // Since then: a is deleted, b renamed, c made.
  const before = pages();
  w.topics = [thread("b", "Beta renamed", 1), thread("c", "Gamma", 0)];
  w.activity = [asking("b"), asking("c")];
  const now = () => [app.count(row("a")), app.count(`${row("b")} >> text:Beta renamed`), app.count(row("c"))];
  for (let i = 0; i < 24 && now().join() !== "0,1,1"; i += 1) await app.clock!.runFor(500);
  expect(now()).toEqual([0, 1, 1]);
  expect(pages()).toBeGreaterThan(before);
  // The late one lands in this time: at no moment is anything of it there.
  for (let i = 0; i < 24; i += 1) {
    await app.clock!.runFor(500);
    expect(now()).toEqual([0, 1, 1]);
  }
});

test("a late answer about one topic does not list it after a newer list left it out", async () => {
  const w = world({ topics: [thread("a", "Alpha", 3)], activity: [asking("a")] });
  const { app, calls } = await openSoloWork(w, { location: `${THREADS}?show=all` });
  await app.waitFor(row("a"));
  // One that no list has yet is asked for by its ID, and answered late.
  w.byID = [thread("n", "New", 0)];
  w.slow.set("/topics/n", 9000);
  w.activity = [asking("a"), asking("n")];
  await app.clock!.runFor(5500);
  expect(calls.filter((call) => call.uri === "/topics/n").length).toBe(1);
  expect(w.slow.size).toBe(0);
  // Deleted before the late answer comes: the newer lists do not have it.
  w.byID = [];
  w.activity = [asking("a")];
  for (let i = 0; i < 24; i += 1) {
    await app.clock!.runFor(500);
    expect([app.count(row("a")), app.count(row("n"))]).toEqual([1, 0]);
  }
});

test("late answers of the agent that was left land nowhere, and none of them comes with it when it is chosen again", async () => {
  const other = world({ topics: [thread("theirs", "Their thread", 1), jobTopic("tj", "Their job", 2)], activity: [asking("theirs")], runs: [run("tj", "run_9")] });
  const w = world({ topics: [thread("mine", "My thread", 1), jobTopic("mj", "My job", 2)], activity: [asking("mine")], runs: [run("mj", "run_1")], others: { ep_other: other } });
  const { app } = await openSoloWork(w, {
    location: THREADS,
    endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
  });
  await app.waitFor(row("mine"));
  for (const path of ["/topics", "/topics/activity", "/todo/runs"]) w.slow.set(path, 4000);
  for (let i = 0; i < 30 && w.slow.size > 0; i += 1) await app.clock!.runFor(250);
  expect(w.slow.size).toBe(0);
  await app.host.send("morph.pop", { location: "/e/ep_other/solo/threads?show=all" });
  // While the other's answers come, and while the first one's late ones would.
  for (let i = 0; i < 16; i += 1) {
    await app.clock!.runFor(500);
    expect(app.count(row("mine"))).toBe(0);
  }
  expect(app.count(row("theirs"))).toBe(1);
  await app.host.send("morph.pop", { location: "/e/ep_other/solo/jobs" });
  await settle(app, 1500);
  expect([app.count(job("tj")), app.count(job("mj"))]).toEqual([1, 0]);
  await app.host.send("morph.pop", { location: "/e/default/solo/jobs" });
  await settle(app, 1500);
  expect([app.count(job("tj")), app.count(job("mj"))]).toEqual([0, 1]);
});

test("a short first page has no row for older topics; a full one has it until its older page was read", async () => {
  const threads = (count: number) => Array.from({ length: count }, (_, n) => thread(`t${n}`, `Thread ${n}`, n + 1));
  // The runtime has no page after it: nothing to load, now or after the polls.
  const short = await openSoloWork(world({ topics: threads(49) }), { location: THREADS });
  await short.app.waitFor(row("t48"));
  await poll(short.app);
  expect(short.app.count("id:solo-load-older")).toBe(0);
  expect(short.app.count("role:header[Other threads, 49]")).toBe(1);
  // One topic more than a page: there is an older one, and the row to ask for it.
  const full = await openSoloWork(world({ topics: threads(51) }), { location: THREADS });
  await full.app.waitFor(row("t49"));
  await poll(full.app);
  expect([full.app.count(row("t50")), full.app.count("id:solo-load-older")]).toEqual([0, 1]);
  await full.app.press("id:solo-load-older");
  await full.app.waitFor(row("t50"));
  await poll(full.app);
  expect(full.app.count("id:solo-load-older")).toBe(0);
  expect(full.app.count("role:header[Other threads, 51]")).toBe(1);
});

test("every reader of the topic list asks for pages of the same size, so none of them moves where the list ends", async () => {
  // More topics than a page, fewer than two: a reader of larger pages would say there are no older ones.
  const topics = Array.from({ length: 70 }, (_, n) => thread(`t${n}`, `Thread ${n}`, n + 1));
  const { app, calls } = await openSoloWork(world({ topics }), { location: "/e/default/chat/_solo" });
  // The chat's own list and its poll, and the dashboard beside it.
  await app.waitFor("id:chat-solo-dashboard");
  await poll(app);
  await poll(app);
  const sizes = calls.filter((call) => call.uri?.startsWith("/topics?")).map((call) => new URLSearchParams(call.uri!.split("?")[1]).get("limit"));
  expect(sizes.length).toBeGreaterThan(2);
  expect([...new Set(sizes)]).toEqual(["50"]);
});

test("older pages are read on request, past pages with no thread; Wait for you and Working are whole without", async () => {
  // Pages of ten: threads between many other topics.
  const topics: any[] = [];
  for (let n = 0; n < 240; n += 1) topics.push(n % 5 === 4 ? thread(`t${n}`, `Thread ${n}`, n + 1) : topic(`p${n}`, `Plain ${n}`, n + 1));
  topics.push(thread("last", "The oldest", 5000));
  const w = world({ topics, pageSize: 10, activity: [asking("last"), approving("t234"), running("t229")] });
  const { app } = await openSoloWork(w, { location: THREADS });
  await app.waitFor(row("last"));
  await settle(app, 4000);
  const ids = topics.map((item) => item.id);
  // Whole, and there once, whatever page they are on.
  const apart = () => threadsIn(app, ids).slice(0, 2);
  expect(apart()).toEqual([["t234", "last"], ["t229"]]);
  const count = () => topics.filter((item) => app.count(row(item.id)) === 1).length;
  const first = count();
  expect(first).toBeGreaterThanOrEqual(20);
  expect(first).toBeLessThan(40);
  // The others are as many as were read: there may be more.
  expect(says(app, section("threads", "other"), `${first - 3}+`)).toBe(true);
  expect(app.count(`role:header[Other threads, ${first - 3} or more]`)).toBe(1);
  // A page that fails says so and is tried again by a press.
  w.fail.add("/topics");
  await app.press("id:solo-load-older");
  await settle(app, 500);
  expect(says(app, "id:solo-load-older", "Couldn't load. Try again")).toBe(true);
  expect(count()).toBe(first);
  w.fail.clear();
  for (let i = 0; i < 6 && app.count("id:solo-load-older") > 0; i += 1) {
    await app.press("id:solo-load-older");
    await settle(app, 4000);
  }
  expect(app.count("id:solo-load-older")).toBe(0);
  expect(count()).toBe(49);
  expect(app.count("role:header[Other threads, 46]")).toBe(1);
  expect(apart()).toEqual([["t234", "last"], ["t229"]]);
  // All of them stay over the polls, each once.
  await poll(app);
  expect(count()).toBe(49);
});

test("a topic deleted meanwhile leaves the lists, also one past the first page, and its address shows nothing else's", async () => {
  const newer = Array.from({ length: 8 }, (_, n) => topic(`p${n}`, `Plain ${n}`, n + 1));
  const w = world({ topics: [...newer, thread("far", "Far away", 500), thread("near", "Near", 0.5)], pageSize: 4, activity: [asking("far"), asking("near")] });
  const { app } = await openSoloWork(w, { location: THREADS });
  await app.waitFor(row("far"));
  w.topics = w.topics.filter((item) => item.id !== "near");
  await poll(app);
  expect([app.count(row("near")), app.count(row("far"))]).toEqual([0, 1]);
  w.topics = w.topics.filter((item) => item.id !== "far");
  for (let i = 0; i < 7; i += 1) await poll(app);
  expect(app.count(row("far"))).toBe(0);
  expect(says(app, "id:solo-threads-page", "Nothing waits for you.")).toBe(true);
});

test("a failed refresh keeps the sections as they were, and says so", async () => {
  const w = mixed();
  const { app } = await openSoloWork(w, { location: JOBS });
  await app.waitFor(job("live"));
  const before = jobsIn(app);
  for (const path of ["/topics", "/topics/activity", "/todo/runs"]) w.fail.add(path);
  await poll(app);
  await app.waitFor("id:solo-jobs-page-error");
  expect(jobsIn(app)).toEqual(before);
  expect(app.count("role:header[Other job topics, 3]")).toBe(1);
  w.fail.clear();
  await poll(app);
  expect(app.count("id:solo-jobs-page-error")).toBe(0);
  expect(jobsIn(app)).toEqual(before);
});

test("loading, failed and empty pages are told apart; another agent's page is its own", async () => {
  const other = world({ topics: [thread("theirs", "Their thread", 1)], activity: [asking("theirs")] });
  const w = world({ fail: new Set(["/topics"]), others: { ep_other: other } });
  const { app } = await openSoloWork(w, {
    location: THREADS,
    endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
  });
  await app.waitFor("id:solo-threads-page-error");
  for (const id of ["waiting", "working", "other"]) {
    expect([id, app.count(`${section("threads", id)}-empty`), says(app, section("threads", id), "0")]).toEqual([id, 0, false]);
    expect(says(app, section("threads", id), "Not known yet.")).toBe(true);
  }
  w.fail.clear();
  await poll(app);
  await app.waitFor("id:solo-threads-page-waiting-empty");
  // Nothing at all: each section says so, with its zero.
  expect(heads(app, ["Nothing waits for you.", "No thread is working.", "No threads yet."])).toEqual(["Nothing waits for you.", "No thread is working.", "No threads yet."]);
  expect(["Wait for you, 0", "Working, 0", "Other threads, 0"].map((name) => app.count(`role:header[${name}]`))).toEqual([1, 1, 1]);
  await app.host.send("morph.pop", { location: "/e/ep_other/solo/threads" });
  await settle(app, 1500);
  await app.waitFor(row("theirs"));
  await app.host.send("morph.pop", { location: "/e/default/solo/threads" });
  await settle(app, 1500);
  await app.waitFor("id:solo-threads-page-waiting-empty");
  expect(app.count(row("theirs"))).toBe(0);
  const jobs = await openSoloWork(world(), { location: `${JOBS}?show=all` });
  await jobs.app.waitFor("id:solo-jobs-page-other-empty");
  expect(says(jobs.app, "id:solo-jobs-page", "No job has run yet.")).toBe(true);
});

test("logged out and in again: the lists and the unread marks are the new session's own", async () => {
  const w = world({ topics: [thread("a", "Alpha", 1)], activity: [idle("a", "t1", 9)] });
  const { app } = await openSoloWork(w, { location: THREADS, password: true });
  const logIn = async () => {
    await app.waitFor("id:login-password");
    await app.type("id:login-password", "secret");
    await app.press("role:button[Log in]");
    await settle(app, 1500);
  };
  await logIn();
  await app.waitFor("id:solo-threads-page-waiting-empty");
  w.activity = [idle("a", "t2", 1)];
  await poll(app);
  expect(threadsIn(app, ["a"])).toEqual([["a"], [], []]);
  await app.press("id:nav-settings");
  await app.waitFor("id:settings-section-general");
  await app.press("id:settings-section-general");
  await app.waitFor("id:settings-logout");
  await app.press("id:settings-logout");
  await settle(app, 1500);
  await logIn();
  await app.press("id:nav-chat");
  await settle(app, 1500);
  await app.host.send("morph.pop", { location: THREADS });
  await settle(app, 1500);
  await app.waitFor("id:solo-threads-page-waiting-empty");
});

for (const [lang, title, jobsTitle] of [
  ["en", "Solo threads", "Job topics"],
  ["zh", "Solo 线程", "任务话题"],
  ["ja", "Solo スレッド", "ジョブのトピック"],
] as const) {
  test(`${lang}: the pages' words, wide and on phones`, async () => {
    for (const size of [{}, PHONE, { width: 360, height: 780 }]) {
      for (const [path, words] of [[THREADS, title], [JOBS, jobsTitle]] as const) {
        const { app } = await openSoloWork(world(), { ...size, location: path, kv: { "quail-language": lang, "mistermorph.fontSize": "5" } });
        await app.waitFor("id:solo-overview-back");
        expect(app.texts().includes(words)).toBe(true);
        expect(app.texts().filter((text) => text.startsWith("solo_"))).toEqual([]);
      }
    }
  });
}

test("where a topic was opened from: kept within the topic, gone with any other way there", () => {
  const route = (page: string, path: string, params: Record<string, string> = {}) => ({ page, fullPath: `/e/default${path}`, params: { endpoint_ref: "default", ...params } });
  const page = route("soloThreads", "/solo/threads?show=all");
  const chat = (id: string) => route("chat", `/chat/${id}`, { topic_id: id });
  const context = route("context", "/chat/a/context", { topic_id: "a" });
  const origin = nextTopicOrigin(null, page, chat("a"))!;
  expect([origin.topicID, origin.location, origin.page]).toEqual(["a", "/e/default/solo/threads?show=all", "soloThreads"]);
  expect(nextTopicOrigin(origin, chat("a"), context)).toBe(origin);
  expect(nextTopicOrigin(origin, context, chat("a"))).toBe(origin);
  expect(nextTopicOrigin(origin, chat("a"), chat("b"))).toBe(null);
  expect(nextTopicOrigin(origin, chat("a"), page)).toBe(null);
  expect(nextTopicOrigin(null, page, chat("_solo"))).toBe(null);
  expect(nextTopicOrigin(null, null, chat("a"))).toBe(null);
  expect(nextTopicOrigin(null, { ...page, params: { endpoint_ref: "ep_x" } }, chat("a"))).toBe(null);
});

test("the pages are Chat's in the navigation, a step in from the topic list", () => {
  expect(isNavPathActive({ id: "/e/default/chat" }, "/e/default/solo/threads")).toBe(true);
  expect(isNavPathActive({ id: "/e/default/todo" }, "/e/default/solo/jobs")).toBe(false);
  expect(isNavPathActive({ id: "/e/default/chat" }, "/e/default/solos")).toBe(false);
  expect(classifyPageMotion("/e/default/chat", "/e/default/solo/threads")).toBe("forward");
  expect(classifyPageMotion("/e/default/solo/jobs", "/e/default/chat")).toBe("back");
});
