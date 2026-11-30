// The pinned topics on Solo's dashboard (pages/solo/SoloDashboard.tsx, FT222): over its other sections
// in its one scroller, Solo's threads and the ordinary topics alike, in the topic list's order.
import { expect, test } from "nsh/test";
import { chooseChatMode, localEndpoint } from "./harness";
import { asking, historyOf, idle, jobTopic, lastURL, openSoloWork, poll, run, running, settle, thread, topic, world, type World } from "./soloWorkStub";

type App = Awaited<ReturnType<typeof openSoloWork>>["app"];
const PHONE = { width: 390, height: 844 };
const BUTTON = "id:chat-solo-threads-button";
const SECTION = "id:solo-pinned-section";
const OLDER = "id:solo-pinned-load-older";
const PINNED = { tags: ["pinned"] };
const pin = (id: string) => `id:solo-pinned-${id}`;
const shown = (app: App, ids: string[]) => ids.filter((id) => app.count(pin(id)) === 1);
/** The titles of these in their order on screen. */
const order = (app: App, titles: string[]) => app.texts().filter((text) => titles.includes(text));
const says = (app: App, part: string, text: string) => app.count(`${part} >> text:${text}`) > 0;
const header = (app: App, name: string) => app.count(`role:header[${name}]`);
const inGroup = (app: App, group: string, ids: string[]) => ids.filter((id) => app.count(`id:solo-group-${group}-panel >> id:solo-thread-${id}`) === 1);
const layout = (ids: string[]) => ({ "GET /proxy:/topics/layout": { body: { tag_order: [], topic_order: { pinned: ids } } } });

function mixed(): World {
  return world({
    topics: [
      topic("loose", "Loose notes", 1),
      topic("plain", "Trip plans", 2, PINNED),
      thread("ask", "Which city", 3, { tags: ["work", "pinned"] }),
      thread("run", "Build report", 4),
      thread("rest", "Old notes", 5, PINNED),
      jobTopic("backup", "Nightly backup", 6, PINNED),
      topic("_agentlink_x", "Another agent", 7, PINNED),
      topic("_awareness", "Awareness", 8, PINNED),
      topic("default", "Default", 9, PINNED),
    ],
    activity: [running("plain"), asking("ask"), running("run"), running("_cron_backup", { cron_running: 1 })],
    runs: [run("backup", "run_1")],
  });
}
const EVERY = ["loose", "plain", "ask", "run", "rest", "_cron_backup", "backup", "_agentlink_x", "_awareness", "default", "_solo"];

test("pinned threads and ordinary topics are over the other sections, each once; those have what they had", async () => {
  const { app, calls } = await openSoloWork(mixed());
  await app.waitFor(pin("plain"));
  expect(shown(app, EVERY)).toEqual(["plain", "ask", "rest"]);
  for (const id of EVERY) expect(app.count(pin(id))).toBeLessThanOrEqual(1);
  expect(order(app, ["Pinned", "Current threads", "Jobs at work"])).toEqual(["Pinned", "Current threads", "Jobs at work"]);
  expect(header(app, "Pinned, 3")).toBe(1);
  // What it does now, as the threads say it; a pin is no condition for a group, and none leaves one.
  expect([says(app, pin("plain"), "Running"), says(app, pin("ask"), "Waiting for your answer")]).toEqual([true, true]);
  expect([app.count("id:solo-pinned-plain-running"), app.count("id:solo-pinned-ask-waiting"), app.count("id:solo-pinned-rest-done")]).toEqual([1, 1, 0]);
  expect(["waiting", "working", "other"].map((group) => inGroup(app, group, EVERY))).toEqual([["ask"], ["run"], ["rest"]]);
  expect(["waiting", "working", "other"].map((group) => app.count(`role:button[${{ waiting: "Wait for you", working: "Working", other: "Other threads" }[group]}, 1]`))).toEqual([1, 1, 1]);
  expect(app.count("id:solo-job-backup")).toBe(1);
  expect(app.count("id:solo-threads-see-all") + app.count("id:solo-jobs-see-all")).toBe(2);
  // All in the one scroller, the pins with it.
  for (const part of ["solo-pinned-section", "solo-threads-section", "solo-jobs-section"]) {
    expect([part, app.count(`id:chat-solo-dashboard-scroll >> id:${part}`)]).toEqual([part, 1]);
  }
  await poll(app);
  expect(calls.filter((call) => call.uri && call.method.toUpperCase() !== "GET").map((call) => `${call.method} ${call.uri}`)).toEqual([]);
});

test("the order is the topic list's for its pinned group, with what that does not have first; the newest first without one", async () => {
  const titles = ["Trip plans", "Old notes", "Fresh"];
  const w = world({ topics: [topic("fresh", "Fresh", 1, PINNED), topic("plain", "Trip plans", 2, PINNED), thread("rest", "Old notes", 5, PINNED)] });
  const none = await openSoloWork(w);
  await none.app.waitFor(pin("plain"));
  const section = (app: App) => order(app, ["Pinned", ...titles, "Current threads"]).slice(0, 5);
  expect(section(none.app)).toEqual(["Pinned", "Fresh", "Trip plans", "Old notes", "Current threads"]);
  const before = none.calls.filter((call) => call.uri === "/topics/layout").length;
  await poll(none.app);
  // An agent without one is not asked at each look.
  expect(none.calls.filter((call) => call.uri === "/topics/layout").length).toBe(before);

  const arranged = await openSoloWork(w, { api: layout(["gone", "rest", "plain"]) });
  await arranged.app.waitFor(pin("plain"));
  expect(section(arranged.app)).toEqual(["Pinned", "Fresh", "Old notes", "Trip plans", "Current threads"]);
  const asked = arranged.calls.filter((call) => call.uri === "/topics/layout").length;
  await poll(arranged.app);
  expect(arranged.calls.filter((call) => call.uri === "/topics/layout").length).toBe(asked);

  // One that fails is tried again at the next look, and says nothing over the pins.
  let down = true;
  const late = await openSoloWork(w, {
    api: { "GET /proxy:/topics/layout": () => (down ? { status: 502, body: { error: "agent is down" } } : { body: { tag_order: [], topic_order: { pinned: ["rest", "plain", "fresh"] } } }) },
  });
  await late.app.waitFor(pin("plain"));
  expect(section(late.app)).toEqual(["Pinned", "Fresh", "Trip plans", "Old notes", "Current threads"]);
  expect(late.app.count("id:solo-pinned-error")).toBe(0);
  down = false;
  await poll(late.app);
  expect(section(late.app)).toEqual(["Pinned", "Old notes", "Trip plans", "Fresh", "Current threads"]);
});

test("a topic pinned, unpinned, renamed or deleted elsewhere is so here by the next look", async () => {
  const ids = ["a", "b", "c"];
  const w = world({ topics: [topic("a", "Alpha", 1, PINNED), thread("b", "Beta", 2), topic("c", "Gamma", 3, PINNED)] });
  const { app } = await openSoloWork(w);
  await app.waitFor(pin("a"));
  expect(shown(app, ids)).toEqual(["a", "c"]);
  // (The tags alone: pinning is no update of the topic.)
  w.topics = [topic("a", "Alpha", 1, { tags: [] }), thread("b", "Beta", 2, PINNED), topic("c", "Gamma two", 3, PINNED)];
  await poll(app);
  expect(shown(app, ids)).toEqual(["b", "c"]);
  expect(says(app, pin("c"), "Gamma two")).toBe(true);
  expect(inGroup(app, "other", ids)).toEqual(["b"]);
  w.topics = w.topics.filter((item) => item.id !== "c");
  await poll(app);
  expect(shown(app, ids)).toEqual(["b"]);
  expect(header(app, "Pinned, 1")).toBe(1);
  // The last one.
  w.topics = [topic("a", "Alpha", 1), thread("b", "Beta", 2)];
  await poll(app);
  expect(shown(app, ids)).toEqual([]);
  expect(says(app, SECTION, "Nothing is pinned.")).toBe(true);
  expect(header(app, "Pinned, 0")).toBe(1);
});

test("loading, none and failed are told apart, and a failed look keeps what is known", async () => {
  const slow = await openSoloWork(world({ topics: [topic("a", "Alpha", 1, PINNED)], slow: new Map([["/topics/activity", 3000]]) }));
  await slow.app.waitFor(SECTION);
  expect(header(slow.app, "Pinned, 0")).toBe(0);
  expect(slow.app.count("id:solo-pinned-empty")).toBe(0);

  const late = await openSoloWork(world({ slow: new Map([["/topics/activity", 3000]]) }));
  expect([late.app.count("id:solo-pinned-loading"), late.app.count("id:solo-pinned-empty"), late.app.count("id:solo-pinned-count")]).toEqual([1, 0, 0]);
  await settle(late.app, 3000);
  expect([late.app.count("id:solo-pinned-loading"), late.app.count("id:solo-pinned-empty"), header(late.app, "Pinned, 0")]).toEqual([0, 1, 1]);

  const first = world({ fail: new Set(["/topics/activity"]) });
  const failed = await openSoloWork(first);
  await failed.app.waitFor("id:solo-pinned-error");
  expect([failed.app.count("id:solo-pinned-empty"), failed.app.count("id:solo-pinned-loading"), failed.app.count("id:solo-pinned-count")]).toEqual([0, 0, 0]);
  first.fail.clear();
  await poll(failed.app);
  expect([failed.app.count("id:solo-pinned-empty"), failed.app.count("id:solo-pinned-error")]).toEqual([1, 0]);

  const w = world({ topics: [topic("a", "Alpha", 1, PINNED)] });
  const { app } = await openSoloWork(w);
  await app.waitFor(pin("a"));
  w.fail.add("/topics");
  await poll(app);
  expect(shown(app, ["a"])).toEqual(["a"]);
  expect(app.count("id:solo-pinned-error")).toBe(1);
  expect(app.count("id:solo-pinned-empty")).toBe(0);
  w.fail.clear();
  await poll(app);
  expect([shown(app, ["a"]).length, app.count("id:solo-pinned-error")]).toEqual([1, 0]);
});

test("older topics: not none while there may be more, a page at a press, and the number once all were read", async () => {
  // Enough other threads for their preview: nobody else asks for older pages.
  const busy = Array.from({ length: 6 }, (_, n) => thread(`b${n}`, `Busy ${n}`, n + 1));
  const old = Array.from({ length: 12 }, (_, n) => topic(`o${n}`, `Old ${n}`, 100 + n, n === 8 || n === 9 ? PINNED : {}));
  const w = world({ pageSize: 6, topics: [...busy, ...old] });
  const { app, calls } = await openSoloWork(w);
  await app.waitFor(OLDER);
  const pages = () => calls.filter((call) => call.uri?.includes("cursor=")).length;
  expect(pages()).toBe(0);
  expect(app.count("id:solo-pinned-count") + app.count("id:solo-pinned-empty")).toBe(0);
  expect(says(app, SECTION, "None among the topics read so far.")).toBe(true);
  await poll(app);
  expect(pages()).toBe(0);
  // Nothing pinned on it: one page all the same, not the rest.
  await app.press(OLDER);
  await settle(app);
  expect(pages()).toBe(1);
  expect(says(app, SECTION, "None among the topics read so far.")).toBe(true);
  // One that fails says so in its row and is tried again there.
  w.fail.add("/topics");
  await app.press(OLDER);
  await settle(app);
  expect(app.count(`${OLDER} >> text:Couldn't load. Try again`)).toBe(1);
  w.fail.clear();
  await app.press(OLDER);
  await settle(app);
  expect(shown(app, ["o8", "o9"])).toEqual(["o8", "o9"]);
  expect(app.count(OLDER)).toBe(0);
  expect(header(app, "Pinned, 2")).toBe(1);

  const part = await openSoloWork(world({ pageSize: 6, topics: [...busy.slice(0, 5), topic("p", "Pin", 6, PINNED), ...old] }));
  await part.app.waitFor(pin("p"));
  expect(header(part.app, "Pinned, 1 or more")).toBe(1);
  expect(part.app.count("id:solo-pinned-count >> text:1+") + part.app.count("text:1+")).toBeGreaterThan(0);
  // Every one that was read shows, not the first few.
  const many = Array.from({ length: 14 }, (_, n) => topic(`m${n}`, `Many ${n}`, n + 1, PINNED));
  const all = await openSoloWork(world({ topics: many }));
  await all.app.waitFor(pin("m0"));
  expect(many.filter((item) => all.app.count(pin(item.id)) === 1).length).toBe(14);
});

test("a pinned topic past the pages read that is unpinned or deleted leaves too", async () => {
  const newer = Array.from({ length: 6 }, (_, n) => thread(`b${n}`, `Busy ${n}`, n + 1));
  const w = world({ pageSize: 6, topics: [...newer, topic("far", "Far", 500, PINNED), topic("deep", "Deep", 600, PINNED)], activity: [asking("far"), asking("deep")] });
  const { app } = await openSoloWork(w);
  await app.waitFor(pin("far"));
  expect(shown(app, ["far", "deep"])).toEqual(["far", "deep"]);
  w.activity = [];
  w.topics = [...newer, topic("far", "Far", 500)];
  for (let i = 0; i < 6; i += 1) await poll(app);
  expect(shown(app, ["far", "deep"])).toEqual([]);
});

for (const size of [{}, PHONE] as { width?: number; height?: number }[]) {
  const phone = "width" in size;
  test(`${phone ? "a phone" : "a wide window"}: a pinned row opens its own topic, an ordinary one too, and Back goes to Solo`, async () => {
    const w = mixed();
    const { app, calls } = await openSoloWork(w, size);
    const dashboard = async () => {
      if (phone) {
        await app.press(BUTTON);
        await settle(app);
      }
      await app.waitFor(pin("plain"));
    };
    for (const id of ["plain", "rest"]) {
      await dashboard();
      const before = historyOf(app).length;
      await app.press(pin(id));
      await settle(app, 2000);
      await app.waitFor(`text:Conversation of ${id}.`);
      // Looked at for a while, it is not turned into Solo.
      await poll(app);
      expect(app.shows(`text:Conversation of ${id}.`)).toBe(true);
      expect(historyOf(app).slice(before).map(({ url }) => url)).toEqual([`/e/default/chat/${id}`]);
      if (id === "plain") {
        // Unpinned while it is open: it stays open.
        w.topics = w.topics.map((item) => (item.id === "plain" ? { ...item, tags: [] } : item));
        await poll(app);
        await poll(app);
        expect(app.shows("text:Conversation of plain.")).toBe(true);
        expect(lastURL(app)).toBe("/e/default/chat/plain");
        w.topics = w.topics.map((item) => (item.id === "plain" ? { ...item, ...PINNED } : item));
      }
      await app.press(phone ? "id:chat-back" : "id:chat-solo-back");
      await settle(app, 2000);
      await app.waitFor("text:Solo answers here.");
      expect(lastURL(app)).toBe("/e/default/chat/_solo");
    }
    expect(calls.filter((call) => call.uri && call.method.toUpperCase() !== "GET").map((call) => `${call.method} ${call.uri}`)).toEqual([]);
  });
}

test("a topic pinned since the topic list was read opens from its row at once, and stays open", async () => {
  const w = world({ topics: [topic("plain", "Trip plans", 2)] });
  const { app, calls } = await openSoloWork(w);
  await app.waitFor("id:solo-pinned-empty");
  await poll(app);
  // The dashboard looks as it comes; the list's own next look is later.
  await app.press("id:chat-solo-dashboard-toggle");
  await settle(app);
  w.topics = [topic("plain", "Trip plans", 2, PINNED)];
  await app.press("id:chat-solo-dashboard-toggle");
  await app.waitFor(pin("plain"));
  const before = historyOf(app).length;
  const asked = calls.length;
  await app.press(pin("plain"));
  await app.waitFor("text:Conversation of plain.");
  await poll(app);
  expect(app.shows("text:Conversation of plain.")).toBe(true);
  expect(calls.slice(asked).filter((call) => call.uri?.includes("topic_id=_solo")).length).toBe(0);
  // Straight there: not to Solo and on.
  expect(historyOf(app).slice(before).map(({ url }) => url)).toEqual(["/e/default/chat/plain"]);
});

test("a pinned topic's address opens it in Solo mode; choosing Solo mode from it goes to Solo, and an ordinary topic's address does", async () => {
  const w = mixed();
  const { app } = await openSoloWork(w, { location: "/e/default/chat/plain" });
  await app.waitFor("text:Conversation of plain.");
  await poll(app);
  expect(app.shows("text:Conversation of plain.")).toBe(true);
  // In Topics mode, then Solo chosen over it: Solo, as for any other topic.
  const topics = await openSoloWork(w, { location: "/e/default/chat/plain", kv: { "mistermorph.chatMode": "topics" } });
  await topics.app.waitFor("text:Conversation of plain.");
  await chooseChatMode(topics.app, "solo");
  await topics.app.waitFor("text:Solo answers here.");
  expect(lastURL(topics.app)).toBe("/e/default/chat/_solo");
  const loose = await openSoloWork(w, { location: "/e/default/chat/loose" });
  await loose.app.waitFor("text:Solo answers here.");
  // Another agent's conversation is none of these, whatever its tags.
  const link = await openSoloWork(w, { location: "/e/default/chat/_agentlink_x" });
  await link.app.waitFor("text:Solo answers here.");
});

test("a row that has the focus keeps it as the list is refreshed, and Enter opens it", async () => {
  const w = world({ topics: [topic("a", "Alpha", 1, PINNED), topic("b", "Beta", 2, PINNED)] });
  const { app } = await openSoloWork(w, PHONE);
  await app.press(BUTTON);
  await settle(app);
  for (let i = 0; i < 2; i += 1) await app.keyboard.press("tab");
  w.topics = [topic("a", "Alpha", 1, PINNED), topic("b", "Beta again", 2, PINNED)];
  await poll(app);
  await app.waitFor(`${pin("b")} >> text:Beta again`);
  await app.keyboard.press("enter");
  await settle(app, 2000);
  await app.waitFor("text:Conversation of b.");
});

test("another agent's pins are never mixed in, and a late answer of the one left does not land", async () => {
  const other = world({ topics: [topic("theirs", "Their topic", 1, PINNED)] });
  const w = world({ topics: [topic("mine", "My topic", 1, PINNED)], others: { ep_other: other } });
  const { app } = await openSoloWork(w, {
    endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_other", name: "Other", agent_name: "Other", instance_id: "other" })],
  });
  await app.waitFor(pin("mine"));
  w.slow.set("/topics", 9000);
  w.topics = [...w.topics, topic("late", "Late topic", 0, PINNED)];
  await app.clock!.runFor(5200);
  await app.host.send("morph.pop", { location: "/e/ep_other/chat/_solo" });
  await settle(app, 2000);
  await app.waitFor(pin("theirs"));
  for (let i = 0; i < 2; i += 1) {
    expect(shown(app, ["mine", "late", "theirs"])).toEqual(["theirs"]);
    await settle(app, 9000);
  }
});

for (const [lang, title, empty] of [
  ["en", "Pinned", "Nothing is pinned."],
  ["zh", "置顶", "没有置顶的话题。"],
  ["ja", "ピン留め", "ピン留めしたトピックはありません。"],
] as const) {
  test(`${lang}: the section's words, light and dark, wide and on a phone, with the text at its largest`, async () => {
    for (const theme of ["", "midnight"]) {
      for (const size of [{}, PHONE]) {
        const { app } = await openSoloWork(world(), { ...size, kv: { "quail-language": lang, "mistermorph.fontSize": "5", ...(theme ? { "mistermorph.theme": theme } : {}) } });
        if ("width" in size) {
          await app.press(BUTTON);
          await settle(app);
        }
        await app.waitFor(SECTION);
        expect(header(app, `${title}, 0`)).toBe(1);
        expect(says(app, SECTION, empty)).toBe(true);
        expect(app.texts().filter((text) => text.startsWith("solo_"))).toEqual([]);
      }
    }
  });
}
