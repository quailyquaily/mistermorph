// Solo's two overview pages (pages/solo/SoloOverviewPages.tsx, FT215): every thread in the dashboard's
// selections, the jobs' topics, and the way between them, their topics and Solo.
import { expect, test } from "nsh/test";
import { nextTopicOrigin } from "../lib/topicOrigin";
import { classifyPageMotion } from "../lib/navMotion";
import { isNavPathActive } from "../lib/shell";
import { LOCAL_REF, localEndpoint, scrollProbe } from "./harness";
import { asking, approving, historyOf, idle, jobTopic, lastURL, openSoloWork, poll, queued, run, running, settle, thread, topic, world, type World } from "./soloWorkStub";

type App = Awaited<ReturnType<typeof openSoloWork>>["app"];
const PHONE = { width: 390, height: 844 };
const THREADS = "/e/default/solo/threads";
const JOBS = "/e/default/solo/jobs";
const row = (id: string) => `id:solo-thread-${id}`;
const job = (id: string) => `id:solo-job-${id}`;
const says = (app: App, part: string, text: string) => app.count(`${part} >> text:${text}`) > 0;
const choose = async (app: App, page: "threads" | "jobs", id: string) => {
  await app.press(`id:solo-${page}-page-filter-${id}`);
  await settle(app, 400);
};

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

test("See all carries the dashboard's selection; all three are on the page, and Back goes to Solo", async () => {
  const { app } = await openSoloWork(mixed());
  await app.waitFor("id:solo-filter-working");
  await app.press("id:solo-filter-working");
  await settle(app);
  await app.press("id:solo-threads-see-all");
  await app.waitFor("id:solo-threads-page");
  await settle(app);
  expect(lastURL(app)).toBe(`${THREADS}?show=working`);
  expect(app.count("role:tab")).toBe(3);
  expect(app.texts().filter((text) => ["Wait for you", "Working", "All"].includes(text))).toEqual(["Wait for you", "Working", "All"]);
  expect([app.count(row("run")), app.count(row("ask"))]).toEqual([1, 0]);
  await choose(app, "threads", "all");
  expect(["ask", "run", "idle"].map((id) => app.count(row(id)))).toEqual([1, 1, 1]);
  expect(app.count(row("plain")) + app.count(row("_solo")) + app.count(row("_cron_live"))).toBe(0);
  expect(lastURL(app)).toBe(`${THREADS}?show=all`);
  // The choice takes the address's place: one page in the history.
  expect(historyOf(app).slice(-2).map(({ op }) => op)).toEqual(["push", "replace"]);
  await app.press("id:solo-overview-back");
  await app.waitFor("text:Solo answers here.");
  expect(lastURL(app)).toBe("/e/default/chat/_solo");
  await app.waitFor("id:chat-solo-dashboard");
});

test("the jobs' page: Working is the preview, All every job topic, queued and ended told from running, gone jobs kept, jobs that never ran not listed", async () => {
  const w = mixed();
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(job("live"));
  await app.press("id:solo-jobs-see-all");
  await app.waitFor("id:solo-jobs-page");
  await settle(app);
  expect(lastURL(app)).toBe(JOBS);
  const jobs = () => ["live", "queue", "over", "deleted", "never"].filter((id) => app.count(job(id)) === 1);
  expect(jobs()).toEqual(["live"]);
  expect(app.count("role:tab")).toBe(2);
  await choose(app, "jobs", "all");
  expect(jobs()).toEqual(["live", "queue", "over", "deleted"]);
  expect(says(app, job("live"), "Running")).toBe(true);
  expect(says(app, job("queue"), "Queued")).toBe(true);
  expect(says(app, job("over"), "/^Failed/")).toBe(true);
  expect(app.count("id:solo-job-queue-running") + app.count("id:solo-job-over-running")).toBe(0);
  // A run ends while the page is open: its topic stays in All, and is at work no more.
  w.runs = [];
  w.activity = [];
  w.finished = [{ id: "live", run_id: "run_1", status: "done" }];
  await poll(app);
  expect(jobs()).toEqual(["live", "queue", "over", "deleted"]);
  expect(says(app, job("live"), "/^Done/")).toBe(true);
  await choose(app, "jobs", "working");
  expect(jobs()).toEqual([]);
  expect(says(app, "id:solo-jobs-page", "No job is running.")).toBe(true);
  expect(calls.filter((call) => call.uri && call.method.toUpperCase() !== "GET").length).toBe(0);
});

test("a thread opened from the page is that thread; Back returns to the same selection and place, then to Solo", async () => {
  const many = Array.from({ length: 40 }, (_, n) => thread(`t${n}`, `Thread ${n}`, n + 1));
  const { app } = await openSoloWork(world({ topics: many }), { location: `${THREADS}?show=all`, scrollProbe: true });
  await app.waitFor(row("t0"));
  const probe = scrollProbe(app);
  const key = `soloThreads|${LOCAL_REF}|2|solo-all`;
  await app.scroll("id:solo-list-all", 900);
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
  await app.press("id:solo-filter-all");
  await settle(app);
  await app.press(row("t0"));
  await app.waitFor("text:Conversation of t0.");
  await app.press("id:chat-solo-back");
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

test("an address opens its page and selection; the browser's back and forward go between Solo, the page and its topic", async () => {
  const w = mixed();
  const { app } = await openSoloWork(w, { location: `${THREADS}?show=working` });
  await app.waitFor("id:solo-threads-page");
  expect([app.count(row("run")), app.count(row("ask"))]).toEqual([1, 0]);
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
  // A selection that does not exist is the first; a topic opened by its own address goes back to Solo.
  const odd = await openSoloWork(w, { location: `${THREADS}?show=other` });
  await odd.app.waitFor(row("ask"));
  expect(odd.app.count(row("run"))).toBe(0);
  const direct = await openSoloWork(w, { location: "/e/default/chat/run" });
  await direct.app.waitFor("text:Conversation of run.");
  await direct.app.press("id:chat-solo-back");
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

test("All reads the older pages on request, past pages with no thread; Wait for you and Working are whole without", async () => {
  // Pages of ten: threads between many other topics.
  const topics: any[] = [];
  for (let n = 0; n < 240; n += 1) topics.push(n % 5 === 4 ? thread(`t${n}`, `Thread ${n}`, n + 1) : topic(`p${n}`, `Plain ${n}`, n + 1));
  topics.push(thread("last", "The oldest", 5000));
  const w = world({ topics, pageSize: 10, activity: [asking("last"), approving("t234")] });
  const { app } = await openSoloWork(w, { location: THREADS });
  await app.waitFor(row("last"));
  expect(app.count(row("t234"))).toBe(1);
  expect(app.count("id:solo-load-older")).toBe(0);
  await choose(app, "threads", "all");
  await settle(app, 4000);
  const count = () => topics.filter((item) => app.count(row(item.id)) === 1).length;
  const first = count();
  expect(first).toBeGreaterThanOrEqual(20);
  expect(first).toBeLessThan(40);
  // Waiting ones are in All whatever page they are on.
  expect([app.count(row("last")), app.count(row("t234"))]).toEqual([1, 1]);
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

test("loading, failed and empty pages are told apart; another agent's page is its own", async () => {
  const other = world({ topics: [thread("theirs", "Their thread", 1)], activity: [asking("theirs")] });
  const w = world({ fail: new Set(["/topics"]), others: { ep_other: other } });
  const { app } = await openSoloWork(w, {
    location: THREADS,
    endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
  });
  await app.waitFor("id:solo-threads-page-error");
  expect(app.count("id:solo-threads-page-empty")).toBe(0);
  w.fail.clear();
  await poll(app);
  await app.waitFor("id:solo-threads-page-empty");
  await app.host.send("morph.pop", { location: "/e/ep_other/solo/threads" });
  await settle(app, 1500);
  await app.waitFor(row("theirs"));
  await app.host.send("morph.pop", { location: "/e/default/solo/threads" });
  await settle(app, 1500);
  await app.waitFor("id:solo-threads-page-empty");
  expect(app.count(row("theirs"))).toBe(0);
  const jobs = await openSoloWork(world(), { location: `${JOBS}?show=all` });
  await jobs.app.waitFor("id:solo-jobs-page-empty");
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
  await app.waitFor("id:solo-threads-page-empty");
  w.activity = [idle("a", "t2", 1)];
  await poll(app);
  expect(app.count(row("a"))).toBe(1);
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
  await app.waitFor("id:solo-threads-page-empty");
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
