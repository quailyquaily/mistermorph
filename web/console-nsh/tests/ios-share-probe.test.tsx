// The iPhone app's side of the FT352 share probe (docs/release/ios-share-extension-spike): the
// packaged iOS app has no host channel to answer `morph.share.*` on, so the probe build links a
// reader as a native module (`ShareProbe` of "morph-share-probe") and the app's own host
// (lib/mobileHost.ts) asks it where the host channel does not answer. Here the test plays the
// reader (tests/shareProbeConsole.tsx): what the share extension staged is `staged`.
//
// With a reader, a shared page or text goes the way an Android share's words go (lib/incomingShares.ts,
// tests/chat-share-target.test.tsx): into a new topic's draft, or Solo's own in Solo mode, once,
// let go once it is there, and never sent by itself. Without one (every build but the probe's) the
// app is no share target, as before. A host channel that answers is asked instead of the reader.
import { expect, test } from "nsh/test";
import { type ApiRequest, MOBILE_SERVER_KEY, openConsole } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const TOPICS = [
  { id: "topic-1", title: "Trip plans", created_at: T0, updated_at: T0 },
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T0 },
];
const SERVER = "http://nest.tail5e263.ts.net:10060";
const SOLO = { "mistermorph.chatMode": "solo" };
// As the reader answers a staged page: an id of the time and random digits, no files.
const PAGE = { id: "0190a2b3c4d5e6f70011223344556677", files: [], text: "https://example.com/page?a=1", subject: "Example page" };
const NOTE = { id: "0190a2b3c4d5e6f70011223344556688", files: [], text: "remember the milk" };

interface Opened {
  platform?: "ios" | "android";
  /** Whether the build has the reader (the probe's) or the stand-in (every other). */
  reader?: boolean;
  staged?: unknown[];
  kv?: Record<string, string>;
  location?: string;
  /** What the host channel answers, as Android's native part does. */
  native?: Record<string, unknown>;
}

async function open(options: Opened = {}) {
  let staged = options.staged ?? [];
  const tasks: any[] = [];
  const released: string[] = [];
  let asked = 0;
  const opened = await openConsole({
    platform: options.platform ?? "ios",
    shareProbe: options.reader ?? true,
    location: options.location ?? "/e/default/chat/topic-1",
    kv: { [MOBILE_SERVER_KEY]: SERVER, ...options.kv },
    api: {
      "GET /proxy:/topics": { body: { items: TOPICS } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/todo/tasks": { body: { tasks: [] } },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "x", status: "running", topic_id: "topic-new", created_at: T0 } },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        tasks.push(request.json);
        return { body: { id: "task-1", status: "queued", topic_id: (request.json as any).topic_id || "topic-new" } };
      },
    },
    host: {
      // The reader, as the directory it reads: asking takes nothing, a release deletes one share.
      "morph.fixture.share.pending": () => {
        asked += 1;
        return staged;
      },
      "morph.fixture.share.release": (data: any) => {
        released.push(data.id);
        const had = staged.some((share: any) => share.id === data.id);
        staged = staged.filter((share: any) => share.id !== data.id);
        return had;
      },
      ...(options.native || {}),
    },
  });
  return {
    ...opened,
    tasks,
    released,
    asked: () => asked,
    /** The extension stages a share while the app is away: the app is told nothing. */
    stage: (next: unknown[]) => void (staged = next),
    waiting: () => staged,
  };
}

type Console = Awaited<ReturnType<typeof openConsole>>["app"];
/** The user goes to another app (Safari's share sheet) and switches back. */
async function awayAndBack(app: Console, between: () => void = () => {}) {
  await app.setLifecycle("background");
  between();
  await app.setLifecycle("active");
}

test("a page staged before the app started fills a new topic's draft, unsent, and is let go once", async () => {
  const { app, calls, tasks, released, waiting } = await open({ staged: [PAGE] });
  await app.waitUntil(() => app.value("id:chat-composer-input") === "Example page\nhttps://example.com/page?a=1");
  // The share was taken out of the reader's store only after its words were in the draft.
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual([PAGE.id]);
  expect(waiting()).toEqual([]);
  // Text only: no files, nothing sent, and the address is words (nothing asked for it).
  expect(app.count("id:chat-composer-files")).toBe(0);
  expect(tasks).toHaveLength(0);
  expect(calls.some((call) => JSON.stringify(call).includes("example.com"))).toBe(false);

  // Switching away and back, twice: nothing is added and nothing more is let go.
  await awayAndBack(app);
  await awayAndBack(app);
  await app.wait(400);
  expect(app.value("id:chat-composer-input")).toBe("Example page\nhttps://example.com/page?a=1");
  expect(released).toEqual([PAGE.id]);
  expect(tasks).toHaveLength(0);

  // Send is the user's: one message, in a new topic.
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].task).toBe("Example page\nhttps://example.com/page?a=1");
  expect(tasks[0].topic_id).toBeUndefined();
});

test("a share staged while the app was away is taken when the user switches back, once, after the words that were there", async () => {
  const { app, tasks, released, stage, asked } = await open({ staged: [NOTE] });
  await app.waitUntil(() => app.value("id:chat-composer-input") === "remember the milk");
  await app.waitUntil(() => released.length === 1);
  const before = asked();
  await app.setLifecycle("background");
  stage([PAGE]);
  await app.wait(300);
  // Away, and told nothing: the app has not asked again.
  expect(asked()).toBe(before);
  await app.setLifecycle("active");
  await app.waitUntil(() => released.length === 2);
  // The draft had words: the share's follow them.
  expect(app.value("id:chat-composer-input")).toBe("remember the milk\nExample page\nhttps://example.com/page?a=1");
  expect(released).toEqual([NOTE.id, PAGE.id]);
  await awayAndBack(app);
  await awayAndBack(app);
  await app.wait(400);
  expect(app.value("id:chat-composer-input")).toBe("remember the milk\nExample page\nhttps://example.com/page?a=1");
  expect(released).toEqual([NOTE.id, PAGE.id]);
  expect(tasks).toHaveLength(0);
});

test("a share the reader still offers after it was taken is not put in the draft twice", async () => {
  // The delete failed (or has not happened yet): asking again answers the same share.
  const { app, tasks, released } = await open({
    staged: [NOTE],
    native: {
      "morph.fixture.share.release": (data: any) => {
        void data;
        return false;
      },
    },
  });
  void released;
  await app.waitUntil(() => app.value("id:chat-composer-input") === "remember the milk");
  await awayAndBack(app);
  await awayAndBack(app);
  await app.wait(400);
  expect(app.value("id:chat-composer-input")).toBe("remember the milk");
  expect(tasks).toHaveLength(0);
});

test("in Solo mode shared text goes to Solo's own draft, unsent", async () => {
  const { app, tasks, released, stage } = await open({ kv: SOLO, location: "/e/default/chat/topic-1" });
  await app.waitFor("id:chat-composer-input");
  await awayAndBack(app, () => stage([NOTE]));
  await app.waitUntil(() => app.value("id:chat-composer-input") === "remember the milk");
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual([NOTE.id]);
  await app.wait(300);
  expect(tasks).toHaveLength(0);
  // Sent by the user, it is Solo's.
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].topic_id).toBe("_solo");
  expect(tasks[0].task).toBe("remember the milk");
});

test("two staged shares are taken oldest first, each once", async () => {
  const { app, released } = await open({ staged: [NOTE, PAGE] });
  await app.waitUntil(() => released.length === 2);
  expect(released).toEqual([NOTE.id, PAGE.id]);
  expect(app.value("id:chat-composer-input")).toBe("remember the milk\nExample page\nhttps://example.com/page?a=1");
});

test("a build without the reader is no share target: nothing is asked and nothing changes", async () => {
  const { app, tasks, released, asked } = await open({ reader: false, staged: [PAGE] });
  await app.waitFor("id:chat-composer-input");
  await awayAndBack(app);
  await awayAndBack(app);
  await app.wait(400);
  expect(asked()).toBe(0);
  expect(released).toEqual([]);
  expect(app.value("id:chat-composer-input")).toBe("");
  expect(app.count("id:chat-share-question")).toBe(0);
  // Still the topic that was open.
  expect(app.texts().includes("No tasks in this topic yet.")).toBe(true);
  expect(tasks).toHaveLength(0);
});

test("a host channel that answers is asked, not the reader", async () => {
  const nativeReleased: string[] = [];
  let nativeWaiting: unknown[] = [NOTE];
  const { app, released, asked } = await open({
    platform: "android",
    staged: [PAGE],
    native: {
      "morph.share.pending": () => nativeWaiting,
      "morph.share.release": (data: any) => {
        nativeReleased.push(data.id);
        nativeWaiting = [];
        return null;
      },
    },
  });
  await app.waitUntil(() => app.value("id:chat-composer-input") === "remember the milk");
  await app.waitUntil(() => nativeReleased.length === 1);
  await awayAndBack(app);
  await app.wait(300);
  expect(nativeReleased).toEqual([NOTE.id]);
  expect(asked()).toBe(0);
  expect(released).toEqual([]);
  expect(app.value("id:chat-composer-input")).toBe("remember the milk");
});
