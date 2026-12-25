// Solo (FT186): the owner's one conversation, which the mode menu opens; the cards of the work
// threads it starts, which follow the threads' state and open them; the summaries a thread sends
// when it ends; the chips under a reply naming what its run used; on phones too, and in Chinese
// and Japanese.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { SOLO_THREAD_SUMMARY_LINE_HEIGHT, SOLO_THREAD_SUMMARY_MAX_LINES } from "../components/chat/ChatSoloThread";
import { chooseChatMode, openConsole, type ApiHandler, type ApiRequest } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const T1 = new Date(Date.now() - 50_000).toISOString();
const T2 = new Date(Date.now() - 10_000).toISOString();

function topic(id: string, title: string, extra: Record<string, unknown> = {}) {
  return { id, title, created_at: T0, updated_at: T0, ...extra };
}

const TOPICS = [
  topic("topic-1", "Trip plans", { tags: ["pinned"] }),
  topic("thread-1", "Build report", { started_from: "_solo" }),
  topic("_solo", "Solo"),
  topic("topic-2", "Recipes", { tags: ["food"] }),
];

/** Solo's history: a reply that started a thread (with its chips), the thread's card, and, once the
 * thread has ended, its summary. */
function soloTasks(state: string) {
  const items: any[] = [
    {
      id: "s1",
      task: "Build the report in ~/proj",
      topic_id: "_solo",
      status: "done",
      created_at: T0,
      started_at: T0,
      finished_at: T0,
      result: {
        final: { output: "I started a thread for the report." },
        solo_sources: [
          { kind: "thread", id: "thread-1", label: "Build report" },
          { kind: "workspace", id: "/home/u/proj", label: "~/proj" },
          { kind: "topic", id: "topic-2", label: "Recipes" },
          { kind: "memory" },
          { kind: "journal" },
        ],
      },
    },
    {
      id: "solothread_tt1",
      task: "",
      topic_id: "_solo",
      status: "done",
      created_at: T1,
      started_at: T1,
      finished_at: T1,
      result: {
        final: { output: 'Started work thread "Build report" (topic thread-1, workspace ~/proj).' },
        solo_thread: { kind: "card", topic_id: "thread-1", task_id: "tt1", title: "Build report", workspace: "~/proj", state },
      },
    },
  ];
  if (state === "done") {
    items.push({
      id: "solosummary_tt1",
      task: "",
      topic_id: "_solo",
      status: "done",
      created_at: T2,
      started_at: T2,
      finished_at: T2,
      result: {
        final: { output: 'Work thread "Build report" is done (topic thread-1, workspace ~/proj).\n\nReport ready: 42 pages' },
        solo_thread: { kind: "summary", topic_id: "thread-1", task_id: "tt1", title: "Build report", workspace: "~/proj", state: "done", summary: "Report ready: **42 pages**" },
      },
    });
  }
  return items;
}

function done(id: string, task: string, output: string, topicID: string) {
  return { id, task, topic_id: topicID, status: "done", created_at: T0, started_at: T0, finished_at: T0, result: { final: { output } } };
}

function runtime(state: () => string): Record<string, ApiHandler> {
  return {
    "GET /proxy:/topics": { body: { items: TOPICS } },
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const uri = request.uri || "";
      if (uri.includes("topic_id=_solo")) return { body: { items: soloTasks(state()) } };
      if (uri.includes("topic_id=thread-1")) return { body: { items: [done("tt1", "thread work", "Working on the report in the thread.", "thread-1")] } };
      if (uri.includes("topic_id=topic-2")) return { body: { items: [done("t2", "Soup ideas", "Make a miso soup.", "topic-2")] } };
      return { body: { items: [done("t1", "Where to go?", "Try Lisbon.", "topic-1")] } };
    },
    "GET /proxy:/todo/tasks": { body: { tasks: [] } },
  };
}

/** The index of the first visible text that is `text`, or -1. */
function at(app: App, text: string) {
  return app.texts().indexOf(text);
}

test("Solo has no row in the date and tag views, and the threads it started are marked", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", api: runtime(() => "running") });
  await app.waitFor("PINNED");
  expect(app.count("id:chat-topic-row-_solo")).toBe(0);
  expect(at(app, "PINNED")).toBeLessThan(at(app, "Recipes"));
  // A thread Solo started carries its mark; an ordinary topic does not.
  await app.waitFor("id:chat-topic-from-solo-thread-1");
  expect(app.shows("id:chat-topic-from-solo-topic-2")).toBe(false);
  await app.press("id:chat-topics-view-tags");
  await app.waitFor("food");
  expect(app.count("id:chat-topic-row-_solo")).toBe(0);
  await app.waitFor("id:chat-topic-from-solo-thread-1");
});

test("a runtime without Solo lists no Solo", async () => {
  const api = runtime(() => "running");
  api["GET /proxy:/topics"] = { body: { items: TOPICS.filter((item) => item.id !== "_solo") } };
  const { app } = await openConsole({ location: "/e/default/chat", api });
  await app.waitFor("Recipes");
  expect(app.count("id:chat-topic-_solo")).toBe(0);
  expect(app.count("id:chat-mode-menu-trigger")).toBe(0);
});

test("a thread's card follows the thread live, its summary comes in when it ends, and both open it", async () => {
  let state = "running";
  const { app, calls } = await openConsole({ location: "/e/default/chat/_solo", clock: true, api: runtime(() => state) });
  await app.waitFor("text:I started a thread for the report.");
  await app.waitFor("id:chat-solo-thread.card.running");
  expect(app.shows("id:chat-solo-thread.card.running >> text:Build report")).toBe(true);
  expect(app.shows("id:chat-solo-thread.card.running >> text:~/proj")).toBe(true);
  expect(app.count("id:chat-solo-thread-model-profile")).toBe(0);
  expect(app.shows("id:chat-solo-thread.card.running >> text:Work thread started")).toBe(true);
  // Running is the beam around the card, with no mark or words; the card's link still says so.
  expect(app.shows("id:chat-solo-thread.card.running >> id:chat-solo-thread-beam")).toBe(true);
  expect(app.count("id:chat-solo-thread-state.running")).toBe(0);
  expect(app.shows("id:chat-solo-thread.card.running >> text:Running")).toBe(false);
  expect(app.shows("id:chat-solo-thread.card.running >> role:link[Open thread: Build report, Running]")).toBe(true);
  // The card's own line of text for the agent is not shown: the card stands in for it.
  expect(app.shows("text:/Started work thread/")).toBe(false);

  // The thread waits for the person: the card says so.
  state = "waiting";
  await app.clock!.runFor(3000);
  await app.waitFor("id:chat-solo-thread.card.waiting");
  // The state is an icon (the heading says what happened in words); its words are its label.
  expect(app.count("id:chat-solo-thread.card.waiting >> id:chat-solo-thread-state.waiting")).toBe(1);
  expect(app.shows("id:chat-solo-thread.card.waiting >> text:Waiting for you")).toBe(false);
  expect(app.count("role:link[Open thread: Build report, Waiting for you]")).toBe(1);
  expect(app.count("id:chat-solo-thread-beam")).toBe(0);

  // It ends: the card says done and the summary arrives, the thread's reply in it.
  state = "done";
  await app.clock!.runFor(3000);
  await app.waitFor("id:chat-solo-thread.card.done");
  await app.waitFor("id:chat-solo-thread.summary.done");
  expect(app.shows("id:chat-solo-thread.summary.done >> text:Work thread done")).toBe(true);
  await app.waitFor("text:/Report ready/");
  // With every thread ended, Solo stops asking again.
  const asked = calls.filter((call) => call.uri?.includes("topic_id=_solo")).length;
  await app.clock!.runFor(9000);
  expect(calls.filter((call) => call.uri?.includes("topic_id=_solo")).length).toBe(asked);

  // The summary's text opens the thread's own conversation, as the rest of the card does.
  expect(app.count("id:chat-solo-thread-beam")).toBe(0);
  expect(app.count("text:Open thread")).toBe(0);
  await app.press("text:/Report ready/");
  await app.waitFor("text:Working on the report in the thread.");
  expect(calls.some((call) => call.uri?.includes("topic_id=thread-1"))).toBe(true);
});

test("a reply's chips name what its run used, and its thread and topic chips open them", async () => {
  const { app, calls } = await openConsole({ location: "/e/default/chat/_solo", api: runtime(() => "done") });
  await app.waitFor("id:chat-solo-sources");
  for (const kind of ["thread", "workspace", "topic", "memory", "journal"]) {
    await app.waitFor(`id:chat-solo-source-${kind}`);
  }
  await app.waitFor("label:Thread: Build report");
  await app.waitFor("label:Workspace: ~/proj");
  await app.waitFor("label:Topic: Recipes");
  expect(app.shows("id:chat-solo-source-memory >> text:Memory")).toBe(true);
  expect(app.shows("id:chat-solo-source-journal >> text:Journal")).toBe(true);
  // Only the card and the summary are cards; the chips are under the reply alone.
  expect(app.count("id:chat-solo-sources")).toBe(1);
  await app.press("id:chat-solo-source-topic");
  await app.waitFor("text:Make a miso soup.");
  expect(calls.some((call) => call.uri?.includes("topic_id=topic-2"))).toBe(true);
  await chooseChatMode(app, "solo");
  await app.waitFor("id:chat-solo-source-thread");
  await app.press("id:chat-solo-source-thread");
  await app.waitFor("text:Working on the report in the thread.");
});

test("on a phone the mode menu opens Solo from the topic list, and its card opens the thread", async () => {
  const { app } = await openConsole({ location: "/e/default/chat", width: 390, height: 844, api: runtime(() => "running") });
  await app.waitFor("id:chat-topic-row-topic-2");
  expect(app.count("id:chat-topic-row-_solo")).toBe(0);
  await chooseChatMode(app, "solo");
  await app.waitFor("id:chat-solo-thread.card.running");
  await app.waitFor("id:chat-solo-sources");
  await app.press("id:chat-solo-thread.card.running >> id:chat-solo-thread-workspace");
  await app.waitFor("text:Working on the report in the thread.");
});

const WORDS: Record<string, { started: string; running: string; ended: string; open: string; workspace: string; memory: string; from: string }> = {
  zh: { started: "已开始工作线程", running: "进行中", ended: "工作线程已完成", open: "打开线程", workspace: "工作区：~/proj", memory: "记忆", from: "从 Solo 开始" },
  ja: { started: "作業スレッドを開始", running: "実行中", ended: "作業スレッド完了", open: "スレッドを開く", workspace: "ワークスペース：~/proj", memory: "メモリー", from: "Solo から開始" },
};

for (const lang of ["zh", "ja"]) {
  test(`${lang}: the cards, their states and the chips are in the Console's language`, async () => {
    const words = WORDS[lang];
    let state = "running";
    const { app } = await openConsole({ location: "/e/default/chat/_solo", clock: true, kv: { "quail-language": lang }, api: runtime(() => state) });
    await app.waitFor("id:chat-solo-thread.card.running");
    expect(app.shows(`id:chat-solo-thread.card.running >> text:${words.started}`)).toBe(true);
    expect(app.shows(`id:chat-solo-thread.card.running >> text:${words.running}`)).toBe(false);
    expect(app.shows(`id:chat-solo-thread.card.running >> role:link[${words.open}: Build report, ${words.running}]`)).toBe(true);
    await app.waitFor(`label:${words.workspace}`);
    expect(app.shows(`id:chat-solo-source-memory >> text:${words.memory}`)).toBe(true);
    await app.waitFor(`label:${words.from}`);
    state = "done";
    await app.clock!.runFor(3000);
    await app.waitFor("id:chat-solo-thread.summary.done");
    expect(app.shows(`id:chat-solo-thread.summary.done >> text:${words.ended}`)).toBe(true);
  });
}

test("a card recorded before cards kept their thread's avatar shows the avatar of the thread's topic", async () => {
  const api = runtime(() => "running");
  api["GET /proxy:/topics"] = {
    body: { items: TOPICS.map((item) => (item.id === "thread-1" ? { ...item, avatar: { prefix: "frost", core: "fox", profile_image_index: 2 } } : item)) },
  };
  const { app } = await openConsole({ location: "/e/default/chat/_solo", clock: true, api });
  await app.waitFor("id:chat-solo-thread.card.running");
  await app.waitFor("id:chat-solo-thread.card.running >> text:Frost Fox started");
  expect(app.count("id:chat-solo-thread.card.running >> id:chat-solo-thread-avatar")).toBe(1);
  expect(app.count("id:chat-solo-thread.card.running >> text:Work thread started")).toBe(0);
});

/** The runtime with thread-1's topic given an avatar. */
function withThreadAvatar() {
  const api = runtime(() => "done");
  api["GET /proxy:/topics"] = {
    body: { items: TOPICS.map((item) => (item.id === "thread-1" ? { ...item, avatar: { prefix: "frost", core: "fox", profile_image_index: 2 } } : item)) },
  };
  return api;
}

test("the agent's own reply says nothing of who wrote it, and its time sits on Copy's row, to its left", async () => {
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", api: withThreadAvatar() });
  await app.waitFor("text:Try Lisbon.");
  expect(app.count("id:chat-reply-author")).toBe(0);
  // Under it: the time, then Copy, in one row.
  expect(app.count("id:chat-reply-footer >> id:chat-copy")).toBe(1);
  // A sent message's time is on its Edit and Copy row too.
  expect(app.count("id:chat-message-actions >> id:chat-copy")).toBe(1);
});

test("in Solo mode a thread's replies are its avatar's; Solo's own, and the same thread in Topics mode, are the agent's", async () => {
  const solo = await openConsole({ location: "/e/default/chat/thread-1", kv: { "mistermorph.chatMode": "solo" }, api: withThreadAvatar() });
  await solo.app.waitFor("text:Working on the report in the thread.");
  await solo.app.waitFor("id:chat-reply-author >> text:Frost Fox");
  expect(solo.app.count("id:chat-reply-author >> id:chat-reply-author-logo")).toBe(1);

  const soloOwn = await openConsole({ location: "/e/default/chat/_solo", kv: { "mistermorph.chatMode": "solo" }, api: withThreadAvatar() });
  await soloOwn.app.waitFor("text:I started a thread for the report.");
  expect(soloOwn.app.count("id:chat-reply-author")).toBe(0);

  const topics = await openConsole({ location: "/e/default/chat/thread-1", api: withThreadAvatar() });
  await topics.app.waitFor("text:Working on the report in the thread.");
  expect(topics.app.count("id:chat-reply-author")).toBe(0);
});

test("a thread card with a model profile shows it on both card and summary", async () => {
  const api = runtime(() => "done");
  api["GET /proxy:/tasks"] = (request: ApiRequest) => {
    const uri = request.uri || "";
    if (uri.includes("topic_id=_solo")) {
      const items = soloTasks("done").map((item: any) =>
        item.result?.solo_thread
          ? { ...item, result: { ...item.result, solo_thread: { ...item.result.solo_thread, model_profile: "cheap" } } }
          : item,
      );
      return { body: { items } };
    }
    return { body: { items: [done("tt1", "thread work", "Working on the report in the thread.", "thread-1")] } };
  };
  const { app } = await openConsole({ location: "/e/default/chat/_solo", api });
  await app.waitFor("id:chat-solo-thread.card.done");
  await app.waitFor("id:chat-solo-thread.summary.done");
  expect(app.count("id:chat-solo-thread.card.done >> id:chat-solo-thread-model-profile")).toBe(1);
  expect(app.shows("id:chat-solo-thread.card.done >> text:cheap")).toBe(true);
  expect(app.count("id:chat-solo-thread.summary.done >> id:chat-solo-thread-model-profile")).toBe(1);
  expect(app.shows("id:chat-solo-thread.summary.done >> text:cheap")).toBe(true);
});

test("a work thread started from an ordinary topic carries the sidebar mark, and its origin topic follows its live card and summary", async () => {
  let state = "running";
  const topics = [
    ...TOPICS,
    topic("thread-from-topic", "Fix parser", { started_from: "topic-2" }),
  ];
  const originTasks = () => {
    const items: any[] = [
      done("t2", "Fix the parser in ~/proj", "Started a work thread for the parser.", "topic-2"),
      {
        id: "solothread_tt2",
        task: "",
        topic_id: "topic-2",
        status: "done",
        created_at: T1,
        started_at: T1,
        finished_at: T1,
        result: {
          final: { output: 'Started work thread "Fix parser" (topic thread-from-topic, workspace ~/proj).' },
          solo_thread: { kind: "card", topic_id: "thread-from-topic", task_id: "tt2", origin_topic_id: "topic-2", title: "Fix parser", workspace: "~/proj", state },
        },
      },
    ];
    if (state === "done") {
      items.push({
        id: "solosummary_tt2",
        task: "",
        topic_id: "topic-2",
        status: "done",
        created_at: T2,
        started_at: T2,
        finished_at: T2,
        result: {
          final: { output: 'Work thread "Fix parser" is done (topic thread-from-topic, workspace ~/proj).\n\nParser fixed.' },
          solo_thread: { kind: "summary", topic_id: "thread-from-topic", task_id: "tt2", origin_topic_id: "topic-2", title: "Fix parser", workspace: "~/proj", state: "done", summary: "Parser fixed." },
        },
      });
    }
    return items;
  };
  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": { body: { items: topics } },
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const uri = request.uri || "";
      if (uri.includes("topic_id=topic-2")) return { body: { items: originTasks() } };
      if (uri.includes("topic_id=thread-from-topic")) return { body: { items: [done("tt2", "fix parser", "Parser fixed.", "thread-from-topic")] } };
      return { body: { items: [] } };
    },
    "GET /proxy:/todo/tasks": { body: { tasks: [] } },
  };
  const { app } = await openConsole({ location: "/e/default/chat/topic-2", clock: true, api });
  // The work thread started from an ordinary topic carries the sidebar mark.
  await app.waitFor("id:chat-topic-from-solo-thread-from-topic");
  expect(app.shows("id:chat-topic-from-solo-topic-2")).toBe(false);
  // The ordinary origin topic shows the live card and updates to done + summary when it ends.
  await app.waitFor("id:chat-solo-thread.card.running");
  expect(app.shows("id:chat-solo-thread.card.running >> text:Fix parser")).toBe(true);
  state = "done";
  await app.clock!.runFor(3000);
  await app.waitFor("id:chat-solo-thread.card.done");
  await app.waitFor("id:chat-solo-thread.summary.done");
  await app.waitFor("text:/Parser fixed/");
});

test("in Solo history, a long done summary uses the card title font size, clamps to 6 lines, and opens the full thread", async () => {
  const longSummary = [
    "Paragraph one of the finished thread summary.",
    "Paragraph two with verification notes.",
    "Paragraph three with diff details.",
    "Paragraph four with test metrics.",
    "Paragraph five with release notes.",
    "Paragraph six with follow-up items.",
    "Paragraph seven past the six-line clamp.",
    "Paragraph eight at the tail of the report.",
  ].join("\n\n");
  const api = runtime(() => "done");
  api["GET /proxy:/tasks"] = (request: ApiRequest) => {
    const uri = request.uri || "";
    if (uri.includes("topic_id=_solo")) {
      const items = soloTasks("done").map((item: any) =>
        item.result?.solo_thread?.kind === "summary"
          ? { ...item, result: { ...item.result, solo_thread: { ...item.result.solo_thread, summary: longSummary } } }
          : item,
      );
      return { body: { items } };
    }
    return { body: { items: [done("tt1", "thread work", longSummary, "thread-1")] } };
  };
  const { app } = await openConsole({ location: "/e/default/chat/_solo", api });
  const summary = "id:chat-solo-thread.summary.done";
  const clamped = `${summary} >> id:chat-solo-thread-summary-body.clamped`;
  await app.waitFor(clamped);
  const round2 = (n: number) => Math.round(n * 100) / 100;
  const titleSize = round2(app.spanStyle(`${summary} >> id:chat-solo-thread-title >> text:Build report`).fontSize);
  const bodySize = round2(app.spanStyle(`${summary} >> text:/Paragraph one of the finished/`).fontSize);
  expect(bodySize).toBe(titleSize);
  expect(Math.round(app.layout(clamped)?.height ?? 0)).toBe(SOLO_THREAD_SUMMARY_LINE_HEIGHT * SOLO_THREAD_SUMMARY_MAX_LINES);
  expect(app.shows(`${summary} >> text:/Paragraph eight at the tail/`)).toBe(false);
  // Clicking the summary card still opens the thread where the full reply is shown.
  await app.press(`${summary} >> text:/Paragraph one of the finished/`);
  await app.waitFor("text:/Paragraph eight at the tail/");
});
