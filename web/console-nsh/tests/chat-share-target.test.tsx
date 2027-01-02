// Files other apps shared to the phone app (lib/incomingShares.ts, chatController `receiveShare`):
// the share that waits in the host goes to a composer, a new topic's in Topics mode and Solo's own
// in Solo mode, whatever conversation is open; its files upload as picked ones do and nothing is
// sent before Send. A share is attached once however often the app is told of it; files the device
// could not keep say why; a share's words (a link, text alone, a caption, a page's title) go into
// the draft, filling an empty one and following what is there, and words alone make no topic and
// are let go once they are in the draft; a share of nothing says so; a share meant for another
// server, or for a Solo this agent does not have, asks first. A share's files stay in the host until they are sent,
// removed or discarded (an upload alone lets none go); the share that waits behind another is taken
// once that one is in its composer or answered; Solo is judged missing only on a loaded topic list.
// A share the host was given while the app was away, and told the app nothing of, is taken when the
// app comes back to the front (shown and focused), once; a host that is no share target is never asked.
import { expect, test } from "nsh/test";
import { type ApiHandler, type ApiRequest, MOBILE_SERVER_KEY, openConsole } from "./harness";

const T0 = new Date(Date.now() - 60_000).toISOString();
const TOPICS = [
  { id: "topic-1", title: "Trip plans", created_at: T0, updated_at: T0 },
  { id: "thread-1", title: "Build report", created_at: T0, updated_at: T0, started_from: "_solo" },
  { id: "_solo", title: "Solo", created_at: T0, updated_at: T0 },
];
const SOLO = { "mistermorph.chatMode": "solo" };
const FEATURES = ["pickFile", "saveFile", "shareTarget"];
const file = (id: string, name: string, type = "application/pdf", size = 10, refused = "") => ({ id, name, type, size, preview: "", ...(refused ? { refused } : {}) });
const SHARE_2 = { id: "share-2", files: [file("share-2/1", "report.pdf")] };
const SHARE = { id: "share-1", files: [file("share-1/1", "report.pdf"), file("share-1/2", "notes.txt", "text/plain")] };

interface Opened {
  topics?: unknown[];
  location?: string;
  kv?: Record<string, string>;
  shares?: unknown[];
  fail?: Set<string>;
  /** How many of the first loads of the topic list fail. */
  topicsFail?: number;
  /** What the host offers, when not a share target's. */
  features?: string[];
}

async function open(options: Opened = {}) {
  let waiting = options.shares ?? [SHARE];
  const tasks: any[] = [];
  const released: string[] = [];
  const uploads: any[] = [];
  let topicsToFail = options.topicsFail ?? 0;
  let topicLoads = 0;
  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": () => {
      topicLoads += 1;
      if (topicsToFail > 0) {
        topicsToFail -= 1;
        return { status: 502, body: { error: "agent unreachable" } };
      }
      return { body: { items: options.topics ?? TOPICS } };
    },
    "GET /proxy:/tasks": { body: { items: [] } },
    "GET /proxy:/todo/tasks": { body: { tasks: [] } },
    "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "x", status: "running", topic_id: "topic-new", created_at: T0 } },
    "POST /proxy:/tasks": (request: ApiRequest) => {
      tasks.push(request.json);
      return { body: { id: "task-1", status: "queued", topic_id: (request.json as any).topic_id || "topic-new" } };
    },
  };
  const opened = await openConsole({
    location: options.location ?? "/e/default/chat/topic-1",
    kv: options.kv,
    features: options.features ?? FEATURES,
    api,
    host: {
      "morph.share.pending": () => waiting,
      "morph.share.release": (data: any) => {
        released.push(data.id);
        waiting = waiting.filter((share: any) => share.id !== data.id);
        return null;
      },
      "morph.file.upload": (data: any) => {
        uploads.push(data);
        if (options.fail?.has(data.id)) {
          options.fail.delete(data.id);
          return { ok: false, status: 500, statusText: "Internal Server Error", body: JSON.stringify({ error: "disk full" }) };
        }
        const name = String(data.id).endsWith("/1") ? "report.pdf" : "notes.txt";
        return { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ files: [{ name, dir_name: "file_cache_dir", path: `shared/${name}` }] }) };
      },
      "morph.file.release": (data: any) => {
        released.push(data.id);
        return null;
      },
    },
  });
  return {
    ...opened,
    tasks,
    released,
    uploads,
    topicLoads: () => topicLoads,
    share: (next: unknown[]) => ((waiting = next), opened.app.host.send("morph.share.arrived", {})),
    /** The host is given a share and tells the app nothing: the app was away, and no activity brought it back. */
    stage: (next: unknown[]) => void (waiting = next),
    /** How often the host was asked what waits. */
    asked: () => opened.app.host.calls().filter((call) => call.name === "morph.share.pending").length,
  };
}

type Console = Awaited<ReturnType<typeof openConsole>>["app"];
/** The app leaves the front, as when the user goes to another app. */
const leave = (app: Console) => app.host.send("morph.visibility", { visible: false, focused: false });
/** The user comes back to the app: it is shown and takes input again. */
const comeBack = (app: Console) => app.host.send("morph.visibility", { visible: true, focused: true });

const lastLocation = (app: Awaited<ReturnType<typeof openConsole>>["app"]) => {
  const writes = app.host.calls().filter((call) => call.name === "morph.history");
  return String((writes.at(-1)?.data as any)?.url || "");
};

test("in Topics mode a share goes to a new topic, whatever topic is open, and is sent as one message", async () => {
  const { app, tasks, released, uploads } = await open();
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  // The new topic's composer, not the open topic's.
  expect(lastLocation(app)).toBe("/e/default/chat");
  // A file-only share leaves the draft empty, ready to send as files alone.
  expect(app.value("id:chat-composer-input")).toBe("");
  expect(app.texts().includes("report.pdf") && app.texts().includes("notes.txt")).toBe(true);
  // Uploaded into no topic: there is none yet.
  expect(uploads.map((upload) => [upload.id, upload.fields])).toEqual([
    ["share-1/1", {}],
    ["share-1/2", {}],
  ]);
  // Nothing was sent by the share itself.
  expect(tasks).toHaveLength(0);
  // Uploaded is not sent: the host still keeps both, for a restart of the app before Send.
  await app.wait(200);
  expect(released).toEqual([]);

  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].topic_id).toBeUndefined();
  expect(tasks[0].task).toBe("");
  expect(tasks[0].file_references).toEqual([
    { dir_name: "file_cache_dir", path: "shared/report.pdf" },
    { dir_name: "file_cache_dir", path: "shared/notes.txt" },
  ]);
  // Sent: each file went back to the host, which deletes it.
  await app.waitUntil(() => released.length === 2);
  expect(released.sort()).toEqual(["share-1/1", "share-1/2"]);
});

test("in Solo mode a share goes to Solo's own conversation, also from a work thread, and starts no thread", async () => {
  const { app, tasks, uploads } = await open({ kv: SOLO, location: "/e/default/chat/thread-1" });
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(lastLocation(app)).toBe("/e/default/chat/_solo");
  expect(app.value("id:chat-composer-input")).toBe("");
  expect(uploads.map((upload) => upload.fields)).toEqual([{ topic_id: "_solo" }, { topic_id: "_solo" }]);
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].topic_id).toBe("_solo");
  expect(tasks[0].task).toBe("");
  expect(tasks[0].started_from).toBeUndefined();
  expect(tasks[0].file_references).toHaveLength(2);
});

test("a share is attached once, however often the app is told of it", async () => {
  const { app, uploads, share } = await open();
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => uploads.length === 2);
  // The host still lists it (its files are not sent yet) and tells of it again: an activity made anew.
  await share([SHARE]);
  await share([SHARE]);
  await app.wait(400);
  expect(uploads).toHaveLength(2);
  expect(app.count("role:button[Remove from task: report.pdf]")).toBe(1);
});

test("a second share of the same file is its own share", async () => {
  const { app, tasks, uploads, share } = await open();
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  await share([{ id: "share-2", files: [file("share-2/1", "report.pdf")] }]);
  await app.waitUntil(() => uploads.length === 3);
  expect(uploads[2].id).toBe("share-2/1");
  // A new topic again, not the one just made.
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 2);
  expect(tasks[1].topic_id).toBeUndefined();
});

test("a new topic's unsent words are kept, and the shared files join them", async () => {
  const { app, share, uploads } = await open({ shares: [], location: "/e/default/chat" });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "my own words");
  await share([SHARE]);
  await app.waitUntil(() => uploads.length === 2);
  expect(app.value("id:chat-composer-input")).toBe("my own words");
});

test("files the device could not keep say why, and hold Send until they are removed", async () => {
  const shares = [
    {
      id: "share-1",
      files: [file("share-1/1", "report.pdf"), file("share-1/2", "movie.mov", "video/quicktime", 300 * 1024 * 1024, "too_large"), file("share-1/3", "gone.pdf", "application/pdf", 0, "unreadable")],
    },
  ];
  const { app, uploads, released } = await open({ shares });
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("Not uploaded: larger than")));
  expect(app.texts().some((text) => text.startsWith("This file could not be read"))).toBe(true);
  // Only the kept file is uploaded; the others are never tried, and cannot be retried.
  await app.waitUntil(() => uploads.length === 1);
  expect(uploads[0].id).toBe("share-1/1");
  expect(app.count("role:button[Retry upload]")).toBe(0);
  expect(app.enabled("id:chat-composer-send")).toBe(false);
  await app.press("role:button[Remove from task: movie.mov]");
  await app.press("role:button[Remove from task: gone.pdf]");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  // The removed ones went back to the host. The uploaded one stays there until it is sent or removed.
  await app.wait(200);
  expect(released.sort()).toEqual(["share-1/2", "share-1/3"]);
  await app.press("role:button[Remove from task: report.pdf]");
  await app.waitUntil(() => released.length === 3);
  expect(released.sort()).toEqual(["share-1/1", "share-1/2", "share-1/3"]);
});

test("a failed upload of a shared file can be tried again", async () => {
  const { app, uploads } = await open({ fail: new Set(["share-1/1"]) });
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("disk full")));
  expect(app.enabled("id:chat-composer-send")).toBe(false);
  await app.press("role:button[Retry upload]");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(uploads.map((upload) => upload.id).sort()).toEqual(["share-1/1", "share-1/1", "share-1/2"]);
});

test("removing every shared file sends nothing and makes no topic", async () => {
  const { app, tasks, released } = await open();
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(app.value("id:chat-composer-input")).toBe("");
  expect(released).toEqual([]);
  await app.press("role:button[Remove from task: report.pdf]");
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual(["share-1/1"]);
  await app.press("role:button[Remove from task: notes.txt]");
  await app.waitUntil(() => released.length === 2);
  expect(app.enabled("id:chat-composer-send")).toBe(false);
  expect(tasks).toHaveLength(0);
});

test("a share that came while another was received is taken after it, with nothing more from the user", async () => {
  const { app, uploads, tasks } = await open({ shares: [SHARE, SHARE_2] });
  await app.waitFor("id:chat-composer-files");
  // Both, one after the other, in the same new topic's composer.
  await app.waitUntil(() => uploads.length === 3);
  expect(uploads.map((upload) => upload.id)).toEqual(["share-1/1", "share-1/2", "share-2/1"]);
  expect(app.count("role:button[Remove from task: report.pdf]")).toBe(2);
  expect(lastLocation(app)).toBe("/e/default/chat");
  expect(tasks).toHaveLength(0);
  // Each once.
  await app.wait(400);
  expect(uploads).toHaveLength(3);
});

test("a share that came while another was asked about is taken once that one is attached", async () => {
  const noSolo = TOPICS.filter((topic) => topic.id !== "_solo" && topic.id !== "thread-1");
  const { app, uploads, released } = await open({ kv: SOLO, topics: noSolo, shares: [SHARE, SHARE_2] });
  await app.waitFor("id:chat-share-question");
  // The second one waits behind the question: nothing of either is uploaded.
  await app.wait(400);
  expect(uploads).toHaveLength(0);
  await app.press("Attach");
  await app.waitUntil(() => uploads.length === 2);
  expect(uploads.map((upload) => upload.id)).toEqual(["share-1/1", "share-1/2"]);
  // The second share is taken by itself: no message, no other page. It has the same question to
  // ask (Solo is as missing for it), and goes on from its own answer.
  await app.waitFor("id:chat-share-question");
  expect(uploads).toHaveLength(2);
  await app.press("Attach");
  await app.waitUntil(() => uploads.length === 3);
  expect(uploads[2].id).toBe("share-2/1");
  expect(released).toEqual([]);
});

test("a share that came while another was asked about is taken once that one is discarded", async () => {
  const noSolo = TOPICS.filter((topic) => topic.id !== "_solo" && topic.id !== "thread-1");
  const { app, uploads, released } = await open({ kv: SOLO, topics: noSolo, shares: [SHARE, SHARE_2] });
  await app.waitFor("id:chat-share-question");
  await app.press("Discard");
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual(["share-1"]);
  // The question again, for the second share.
  await app.wait(300);
  await app.waitFor("id:chat-share-question");
  await app.press("Attach");
  await app.waitUntil(() => uploads.length === 1);
  expect(uploads[0].id).toBe("share-2/1");
  expect(released).toEqual(["share-1"]);
});

test("a share behind an empty one is taken after the empty one is declined", async () => {
  const { app, uploads, released } = await open({ shares: [{ id: "share-9", files: [] }, SHARE_2] });
  // (The notice of the declined share is not looked for: the next share's upload clears the notices.)
  await app.waitUntil(() => uploads.length === 1);
  expect(uploads[0].id).toBe("share-2/1");
  expect(released).toEqual(["share-9"]);
  expect(app.count("role:button[Remove from task: report.pdf]")).toBe(1);
});

test("a topic list that failed to load does not say the agent has no Solo: the share waits for the list", async () => {
  const { app, uploads, topicLoads } = await open({ kv: SOLO, location: "/e/default/chat", topicsFail: 1 });
  // The first load failed: whether there is a Solo is not known, and nothing is asked or attached.
  await app.waitUntil(() => topicLoads() >= 1);
  await app.wait(500);
  expect(app.count("id:chat-share-question")).toBe(0);
  expect(uploads).toHaveLength(0);
  // The page tries again by itself; with the list there, the share goes to Solo.
  await app.waitUntil(() => uploads.length === 2, { timeout: 15000 });
  expect(app.count("id:chat-share-question")).toBe(0);
  expect(uploads.map((upload) => upload.fields)).toEqual([{ topic_id: "_solo" }, { topic_id: "_solo" }]);
});

test("a share of neither files nor words makes no topic: the app says so", async () => {
  // Words of white space only are none.
  const { app, tasks, released, uploads } = await open({ shares: [{ id: "share-9", files: [], text: " \n", subject: "  " }] });
  await app.waitUntil(() => app.texts().includes("Morph takes shared files only, not text or links."));
  expect(released).toEqual(["share-9"]);
  expect(uploads).toHaveLength(0);
  expect(tasks).toHaveLength(0);
  expect(app.count("id:chat-composer-files")).toBe(0);
  // The open topic stays, and its composer is as it was.
  expect(lastLocation(app)).toBe("/e/default/chat/topic-1");
  expect(app.value("id:chat-composer-input")).toBe("");
});

/* ---------- words: a link, text alone, a caption ---------- */

const PAGE = { id: "share-7", files: [], text: "https://example.com/page?a=1", subject: "Example page" };

test("a shared page goes to a new topic's draft as its title and its address, and nothing is sent or fetched", async () => {
  const { app, tasks, released, uploads, calls } = await open({ shares: [PAGE] });
  await app.waitUntil(() => app.value("id:chat-composer-input") === "Example page\nhttps://example.com/page?a=1");
  // The new topic's composer, not the open topic's; no topic is made by the share.
  expect(lastLocation(app)).toBe("/e/default/chat");
  expect(app.count("id:chat-composer-files")).toBe(0);
  // In the draft, the words are let go by the host: the share is not offered again.
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual(["share-7"]);
  await app.wait(300);
  expect(app.value("id:chat-composer-input")).toBe("Example page\nhttps://example.com/page?a=1");
  expect(uploads).toHaveLength(0);
  expect(tasks).toHaveLength(0);
  // The address is text: nothing asked for it.
  expect(calls.filter((call) => `${call.url} ${call.uri}`.includes("example.com"))).toEqual([]);
  // Sent by the user, it is the message, into a new topic.
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].task).toBe("Example page\nhttps://example.com/page?a=1");
  expect(tasks[0].topic_id).toBeUndefined();
  expect(tasks[0].file_references ?? []).toEqual([]);
});

test("in Solo mode shared text goes to Solo's own draft, also from a work thread", async () => {
  const { app, tasks, released } = await open({ kv: SOLO, location: "/e/default/chat/thread-1", shares: [{ id: "share-7", files: [], text: "remember the milk" }] });
  await app.waitUntil(() => app.value("id:chat-composer-input") === "remember the milk");
  expect(lastLocation(app)).toBe("/e/default/chat/_solo");
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual(["share-7"]);
  expect(tasks).toHaveLength(0);
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].topic_id).toBe("_solo");
  expect(tasks[0].task).toBe("remember the milk");
});

test("a file with a caption: the caption is the draft's words, and the files attach", async () => {
  const { app, tasks, released, uploads } = await open({ shares: [{ ...SHARE, text: "look at this" }] });
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  expect(app.value("id:chat-composer-input")).toBe("look at this");
  expect(uploads.map((upload) => upload.id)).toEqual(["share-1/1", "share-1/2"]);
  // The host keeps the share, caption and files, until the files are sent or removed.
  await app.wait(200);
  expect(released).toEqual([]);
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].task).toBe("look at this");
  expect(tasks[0].file_references).toHaveLength(2);
});

test("a draft that has words keeps them: shared words follow on a line of their own", async () => {
  const { app, share, released, tasks } = await open({ shares: [], location: "/e/default/chat" });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "my own words");
  await share([PAGE]);
  await app.waitUntil(() => released.length === 1);
  expect(app.value("id:chat-composer-input")).toBe("my own words\nExample page\nhttps://example.com/page?a=1");
  // A second share follows the first; a draft that ends a line gets no empty one.
  await app.type("id:chat-composer-input", "\n");
  await share([{ id: "share-8", files: [], text: "and this" }]);
  await app.waitUntil(() => released.length === 2);
  expect(app.value("id:chat-composer-input")).toBe("my own words\nExample page\nhttps://example.com/page?a=1\nand this");
  expect(tasks).toHaveLength(0);
});

test("a subject the text already says is not written twice, and a subject alone is the words", async () => {
  const { app, share, released } = await open({ shares: [{ id: "share-7", files: [], text: "Example page - https://example.com/page", subject: " Example page " }] });
  await app.waitUntil(() => released.length === 1);
  expect(app.value("id:chat-composer-input")).toBe("Example page - https://example.com/page");
  await share([{ id: "share-8", files: [], subject: " Only a title " }]);
  await app.waitUntil(() => released.length === 2);
  expect(app.value("id:chat-composer-input")).toBe("Example page - https://example.com/page\nOnly a title");
});

test("shared text of any length is bounded, and never cut through a character", async () => {
  const long = `${"a".repeat(64 * 1024 - 1)}\u{1F600}${"b".repeat(5000)}`;
  const { app, released } = await open({ shares: [{ id: "share-7", files: [], text: long }] });
  await app.waitUntil(() => released.length === 1);
  expect(app.value("id:chat-composer-input")).toBe("a".repeat(64 * 1024 - 1));
});

test("shared words meant for a Solo this agent does not have ask first, as files do", async () => {
  const noSolo = TOPICS.filter((topic) => topic.id !== "_solo" && topic.id !== "thread-1");
  const { app, released, tasks } = await open({ kv: SOLO, topics: noSolo, shares: [PAGE] });
  await app.waitFor("id:chat-share-question");
  // Nothing is written or let go before the answer.
  expect(app.value("id:chat-composer-input")).toBe("");
  expect(released).toEqual([]);
  await app.press("Attach");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "Example page\nhttps://example.com/page?a=1");
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual(["share-7"]);
  expect(tasks).toHaveLength(0);
});

test("Solo chosen on this device, and an agent without Solo: the share asks before it goes to a new topic", async () => {
  const noSolo = TOPICS.filter((topic) => topic.id !== "_solo" && topic.id !== "thread-1");
  const { app, uploads, tasks } = await open({ kv: SOLO, topics: noSolo });
  await app.waitFor("id:chat-share-question");
  expect(app.shows("text:Solo is not available on this agent. Put the files in a new topic?")).toBe(true);
  expect(uploads).toHaveLength(0);
  await app.press("Attach");
  await app.waitUntil(() => uploads.length === 2);
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].topic_id).toBeUndefined();
});

test("a share that is discarded when asked leaves nothing", async () => {
  const noSolo = TOPICS.filter((topic) => topic.id !== "_solo" && topic.id !== "thread-1");
  const { app, uploads, released } = await open({ kv: SOLO, topics: noSolo });
  await app.waitFor("id:chat-share-question");
  await app.press("Discard");
  await app.waitFor("id:chat-share-question", { state: "gone" });
  expect(released).toEqual(["share-1"]);
  expect(uploads).toHaveLength(0);
  expect(app.count("id:chat-composer-files")).toBe(0);
});

test("a share that waits brings the chat page forward from another page", async () => {
  const { app, uploads } = await open({ location: "/e/default/settings/general" });
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => uploads.length === 2);
  expect(lastLocation(app)).toBe("/e/default/chat");
});

/* ---------- back in front: a share the running app was told nothing of ---------- */

test("a share made while the app was away is taken when the app comes back to the front, with no restart and once", async () => {
  const { app, tasks, released, uploads, stage, asked } = await open({ shares: [] });
  await app.waitFor("id:chat-composer-input");
  await app.waitUntil(() => asked() >= 1);
  await leave(app);
  stage([PAGE]);
  await app.wait(300);
  // Away, and told nothing: the app has not asked again, and nothing changed.
  const before = asked();
  expect(app.value("id:chat-composer-input")).toBe("");
  expect(released).toEqual([]);
  // Shown but not taking input (a system question over the app) is not back yet.
  await app.host.send("morph.visibility", { visible: true, focused: false });
  await app.wait(300);
  expect(asked()).toBe(before);
  expect(released).toEqual([]);

  await comeBack(app);
  await app.waitUntil(() => app.value("id:chat-composer-input") === "Example page\nhttps://example.com/page?a=1");
  // A new topic's draft, as a share the app was told of.
  expect(lastLocation(app)).toBe("/e/default/chat");
  await app.waitUntil(() => released.length === 1);
  expect(released).toEqual(["share-7"]);

  // Coming back again, and again, adds nothing.
  await leave(app);
  await comeBack(app);
  await leave(app);
  await comeBack(app);
  await app.wait(400);
  expect(app.value("id:chat-composer-input")).toBe("Example page\nhttps://example.com/page?a=1");
  expect(released).toEqual(["share-7"]);
  expect(uploads).toHaveLength(0);
  expect(tasks).toHaveLength(0);
});

test("in Solo mode a share made while the app was away goes to Solo's own draft when the app comes back", async () => {
  const { app, tasks, released, stage } = await open({ kv: SOLO, location: "/e/default/chat/thread-1", shares: [] });
  await app.waitFor("id:chat-composer-input");
  await leave(app);
  stage([{ id: "share-7", files: [], text: "remember the milk" }]);
  await comeBack(app);
  await app.waitUntil(() => app.value("id:chat-composer-input") === "remember the milk");
  expect(lastLocation(app)).toBe("/e/default/chat/_solo");
  await app.waitUntil(() => released.length === 1);
  await leave(app);
  await comeBack(app);
  await app.wait(300);
  expect(app.value("id:chat-composer-input")).toBe("remember the milk");
  expect(tasks).toHaveLength(0);
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].topic_id).toBe("_solo");
  expect(tasks[0].started_from).toBeUndefined();
  expect(tasks[0].task).toBe("remember the milk");
});

test("a draft that has words keeps them when the app comes back to a share: its words follow", async () => {
  const { app, tasks, released, stage } = await open({ shares: [], location: "/e/default/chat" });
  await app.waitFor("id:chat-composer-input");
  await app.type("id:chat-composer-input", "my own words");
  await leave(app);
  stage([PAGE]);
  await comeBack(app);
  await app.waitUntil(() => released.length === 1);
  expect(app.value("id:chat-composer-input")).toBe("my own words\nExample page\nhttps://example.com/page?a=1");
  await leave(app);
  await comeBack(app);
  await app.wait(300);
  expect(app.value("id:chat-composer-input")).toBe("my own words\nExample page\nhttps://example.com/page?a=1");
  expect(tasks).toHaveLength(0);
});

test("files with a caption that the host still keeps are attached once, however often the app comes back", async () => {
  const { app, tasks, released, uploads, stage } = await open({ shares: [] });
  await app.waitFor("id:chat-composer-input");
  await leave(app);
  stage([{ ...SHARE, text: "look at this" }]);
  await comeBack(app);
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => uploads.length === 2);
  expect(app.value("id:chat-composer-input")).toBe("look at this");
  // The host lists the share until its files are sent: each return finds it again, and takes it no second time.
  await leave(app);
  await comeBack(app);
  await comeBack(app);
  await app.wait(400);
  expect(uploads.map((upload) => upload.id)).toEqual(["share-1/1", "share-1/2"]);
  expect(app.count("role:button[Remove from task: report.pdf]")).toBe(1);
  expect(app.value("id:chat-composer-input")).toBe("look at this");
  expect(released).toEqual([]);
  expect(tasks).toHaveLength(0);
});

test("a share that is asked about when the app comes back is asked about once, and is not lost", async () => {
  // Solo chosen, an agent without Solo: the share is taken and waits for the answer.
  const { app, uploads, stage } = await open({ kv: SOLO, topics: [TOPICS[0]], shares: [] });
  await app.waitFor("id:chat-composer-input");
  await leave(app);
  stage([SHARE]);
  await comeBack(app);
  await app.waitFor("id:chat-share-question");
  await leave(app);
  await comeBack(app);
  await app.wait(300);
  expect(app.count("id:chat-share-question")).toBe(1);
  expect(uploads).toHaveLength(0);
  await app.press("Attach");
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => uploads.length === 2);
  await leave(app);
  await comeBack(app);
  await app.wait(300);
  expect(uploads).toHaveLength(2);
  expect(app.count("id:chat-share-question")).toBe(0);
});

test("a host that is no share target is never asked, at the start or when the app comes back", async () => {
  const { app, tasks, released, uploads, asked } = await open({ shares: [PAGE], features: ["pickFile", "saveFile"] });
  await app.waitFor("id:chat-composer-input");
  await leave(app);
  await comeBack(app);
  await app.host.send("morph.visibility", { visible: true, focused: false });
  await comeBack(app);
  await app.wait(400);
  expect(asked()).toBe(0);
  expect(app.value("id:chat-composer-input")).toBe("");
  expect(app.count("id:chat-share-question")).toBe(0);
  expect(app.count("id:chat-composer-files")).toBe(0);
  // Still the topic that was open: nothing was brought forward.
  expect(lastLocation(app)).not.toBe("/e/default/chat");
  expect(app.texts().some((text) => /shared|share/i.test(text))).toBe(false);
  expect(released).toEqual([]);
  expect(uploads).toHaveLength(0);
  expect(tasks).toHaveLength(0);
});

/* ---------- the phone app: its own host, and the native part's answers ---------- */

const SERVER = "http://nest.tail5e263.ts.net:10060";
const NATIVE_PAGE = [{ id: "0002a2b3c4d5e6f7", files: [], text: "https://example.com/page", subject: "Example page" }];
const NATIVE_SHARE = [
  {
    id: "0001a2b3c4d5e6f7",
    files: [
      { id: "0001a2b3c4d5e6f7/1", name: "report.pdf", type: "application/pdf", size: 10 },
      { id: "0001a2b3c4d5e6f7/2", name: "big.mov", type: "video/quicktime", size: 300 * 1024 * 1024, error: "too_large" },
    ],
  },
];

async function openPhone(options: { kv?: Record<string, string>; loggedOut?: boolean; shares?: unknown[] } = {}) {
  const tasks: any[] = [];
  const opened = await openConsole({
    platform: "android",
    password: options.loggedOut ? true : undefined,
    location: options.loggedOut ? "/login" : "/e/default/chat/topic-1",
    kv: { [MOBILE_SERVER_KEY]: SERVER, ...options.kv },
    api: {
      "GET /proxy:/topics": { body: { items: TOPICS } },
      "GET /proxy:/tasks": { body: { items: [] } },
      "GET /proxy:/todo/tasks": { body: { tasks: [] } },
      "GET /proxy:/tasks/task-1": { body: { id: "task-1", task: "x", status: "running", topic_id: "topic-new", created_at: T0 } },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        tasks.push(request.json);
        return { body: { id: "task-1", status: "queued", topic_id: "topic-new" } };
      },
    },
    host: {
      "morph.share.pending": options.shares ?? NATIVE_SHARE,
      "morph.share.upload": { ok: true, status: 200, statusText: "OK", body: JSON.stringify({ files: [{ name: "report.pdf", dir_name: "file_cache_dir", path: "shared/report.pdf" }] }) },
      "morph.share.release": null,
    },
  });
  const native = (name: string) => opened.app.host.calls().filter((call) => call.name === name).map((call) => call.data as any);
  return { ...opened, tasks, native };
}

test("the phone app uploads a shared file from the native part's store and lets it go once sent", async () => {
  const { app, tasks, native } = await openPhone();
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => native("morph.share.upload").length === 1);
  // The native part sends the bytes itself: where, as what, with the session.
  const upload = native("morph.share.upload")[0];
  expect(upload.id).toBe("0001a2b3c4d5e6f7/1");
  expect(upload.url).toBe(`${SERVER}/api/proxy?endpoint=ep_console_local&uri=%2Ffiles%2Fupload`);
  expect(upload.field).toBe("files");
  expect(String(upload.headers.Authorization)).toMatch(/^Bearer /);
  // The one that was too large is told, not uploaded.
  expect(app.texts().some((text) => text.startsWith("Not uploaded: larger than"))).toBe(true);
  await app.press("role:button[Remove from task: big.mov]");
  await app.waitUntil(() => app.enabled("id:chat-composer-send"));
  // The removed one is deleted; the uploaded one stays in the native part's store until it is sent.
  await app.waitUntil(() => native("morph.share.release").length === 1);
  await app.wait(200);
  expect(native("morph.share.release").map((call) => call.id)).toEqual(["0001a2b3c4d5e6f7/2"]);
  expect(app.value("id:chat-composer-input")).toBe("");
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => tasks.length === 1);
  expect(tasks[0].task).toBe("");
  expect(tasks[0].file_references).toEqual([{ dir_name: "file_cache_dir", path: "shared/report.pdf" }]);
  expect(tasks[0].topic_id).toBeUndefined();
  await app.waitUntil(() => native("morph.share.release").length === 2);
  expect(native("morph.share.release").map((call) => call.id).sort()).toEqual(["0001a2b3c4d5e6f7/1", "0001a2b3c4d5e6f7/2"]);
});

test("a share waits behind the login page, and goes on after the login", async () => {
  const { app, native } = await openPhone({ loggedOut: true });
  await app.waitFor("id:login-password");
  await app.wait(300);
  expect(native("morph.share.upload")).toHaveLength(0);
  await app.type("id:login-password", "secret");
  await app.press("id:login-submit");
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => native("morph.share.upload").length === 1);
});

test("a share that came while the app talked to another server asks before it goes to this one", async () => {
  const { app, native } = await openPhone({ kv: { "morph-console-share-origins": JSON.stringify({ "0001a2b3c4d5e6f7": "http://old.example:9080" }) } });
  await app.waitFor("id:chat-share-question");
  expect(app.shows("text:These files were shared while Morph was connected to http://old.example:9080. Attach them here instead?")).toBe(true);
  expect(native("morph.share.upload")).toHaveLength(0);
  await app.press("Discard");
  await app.waitUntil(() => native("morph.share.release").length === 1);
  expect(native("morph.share.release")[0].id).toBe("0001a2b3c4d5e6f7");
  expect(native("morph.share.upload")).toHaveLength(0);
});

test("the phone app puts a shared page's title and address in the draft and lets the native part's copy go", async () => {
  const { app, tasks, native } = await openPhone({ shares: NATIVE_PAGE });
  await app.waitUntil(() => app.value("id:chat-composer-input") === "Example page\nhttps://example.com/page");
  await app.waitUntil(() => native("morph.share.release").length === 1);
  expect(native("morph.share.release")[0].id).toBe("0002a2b3c4d5e6f7");
  expect(native("morph.share.upload")).toHaveLength(0);
  expect(tasks).toHaveLength(0);
});

test("the phone app takes a caption with a file, and what is no text from the native part is no words", async () => {
  const shares = [{ ...NATIVE_SHARE[0], files: [NATIVE_SHARE[0].files[0]], text: "look at this", subject: 7 }];
  const { app, native } = await openPhone({ shares });
  await app.waitFor("id:chat-composer-files");
  await app.waitUntil(() => native("morph.share.upload").length === 1);
  expect(app.value("id:chat-composer-input")).toBe("look at this");
  await app.wait(200);
  expect(native("morph.share.release")).toHaveLength(0);
});
