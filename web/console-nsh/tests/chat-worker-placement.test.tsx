// Where a reply's workers stand in the conversation: the roster of subagent and coder capsules
// comes under all the reply said and right above its status row (DETAILS and Copy), once per
// reply, while the task runs and after it, on a wide window and on a phone. A reply without
// workers has no roster and no room left for one. A capsule opens its worker and DETAILS opens the
// reply's details, each on its own.
import { expect, test, type App } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } };
const CHAT = "/e/default/chat/topic-1";
const NO_WORKSPACE = { body: { workspace: { workspace_dir: "", source: "none" } } };
/** The gap between the parts of a reply (ChatHistoryItem's `gap-[7px]`). */
const GAP = 7;

function task(id: string, extra: Record<string, unknown>) {
  return { id, task: "Clean the disk", topic_id: "topic-1", created_at: NOW, started_at: NOW, ...extra };
}

function listOf(...items: unknown[]) {
  return (request: ApiRequest) => (request.uri?.includes("topic_id=topic-1") ? { body: { items } } : { body: { items: [] } });
}

const HISTORY = [{ id: "a1", kind: "tool", name: "bash", status: "done", args: { cmd: "du -sh" } }];
const WORKERS = [
  { id: "w1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "coder", status: "done", output: "compiled 3 files" },
  { id: "w2", name: "Noether", name_index: 4, profile_image_index: 1, kind: "subagent", status: "done", result: "found 2 caches" },
];

const WITH_WORKERS = task("t1", {
  status: "done",
  finished_at: NOW,
  result: { final: { output: "Disk cleaned." }, activity: { history: HISTORY, workers: WORKERS } },
});
const WITHOUT_WORKERS = task("t2", {
  status: "done",
  finished_at: NOW,
  result: { final: { output: "Nothing to clean." }, activity: { history: HISTORY } },
});

function api(...items: unknown[]) {
  return {
    "GET /proxy:/topics": TOPICS,
    "GET /proxy:/tasks": listOf(...items),
    "GET /proxy:/topic/topic-1/metadata": NO_WORKSPACE,
  };
}

function box(app: App, selector: string) {
  const layout = app.layout(selector);
  if (!layout) throw new Error(`no layout for ${selector}`);
  return { ...layout, bottom: layout.y + layout.height };
}

/** The reply text, then the roster, then the status row, each right under the one before. */
function expectStacked(app: App, reply: string, roster = "id:chat-worker-roster", footer = "id:chat-reply-footer") {
  const text = box(app, reply);
  const workers = box(app, roster);
  const status = box(app, footer);
  expect(workers.height).toBeGreaterThan(0);
  expect(workers.y).toBeGreaterThanOrEqual(text.bottom);
  expect(status.y).toBeGreaterThanOrEqual(workers.bottom);
  // Nothing stands between the roster and the status row but the reply's own gap.
  expect(Math.abs(status.y - workers.bottom - GAP)).toBeLessThan(1);
  // DETAILS is in that row.
  const details = box(app, "id:chat-status-details");
  expect(details.y).toBeGreaterThanOrEqual(workers.bottom);
}

test("a finished reply's workers stand under its text and above DETAILS, once, in their order", async () => {
  const { app } = await openConsole({ location: CHAT, api: api(WITH_WORKERS) });
  await app.waitFor("id:chat-status-card");
  await app.waitFor("text:Disk cleaned.");
  expect(app.count("id:chat-worker-roster")).toBe(1);
  expect(app.count("id:chat-worker-chip")).toBe(2);
  expectStacked(app, "text:Disk cleaned.");
  // The workers keep their order: the coder first, then the subagent.
  const curie = box(app, "label:Curie · Coder · Done");
  const noether = box(app, "label:Noether · Subagent · Done");
  expect(curie.x).toBeLessThan(noether.x);
  expect(Math.abs(curie.y - noether.y)).toBeLessThan(1);

  // A capsule opens its worker; DETAILS opens the reply's details; neither is the other's.
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-detail-worker");
  expect(app.shows("id:chat-detail-panel >> text:compiled 3 files")).toBe(true);
  expect(app.shows("id:chat-detail-tabs")).toBe(false);
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-activity");
  expect(app.shows("id:chat-detail-worker")).toBe(false);
  expect(app.shows("id:chat-detail-panel >> text:du -sh")).toBe(true);
  await app.press("label:Noether · Subagent · Done");
  await app.waitFor("id:chat-detail-worker");
  expect(app.shows("id:chat-detail-panel >> text:found 2 caches")).toBe(true);
  expect(app.shows("id:chat-detail-activity")).toBe(false);
  expect(app.count("id:chat-detail-panel")).toBe(1);
  // Opening them moved and repeated nothing.
  expect(app.count("id:chat-worker-roster")).toBe(1);
  expect(app.count("id:chat-worker-chip")).toBe(2);
  expectStacked(app, "text:Disk cleaned.");
});

test("a reply without workers has no roster, and its status row comes right under its text", async () => {
  const { app } = await openConsole({ location: CHAT, api: api(WITHOUT_WORKERS, WITH_WORKERS) });
  await app.waitFor("text:Nothing to clean.");
  await app.waitFor("text:Disk cleaned.");
  // Two replies, one of them with workers: one roster.
  expect(app.count("id:chat-reply-footer")).toBe(2);
  expect(app.count("id:chat-worker-roster")).toBe(1);
  expect(app.count("id:chat-worker-chip")).toBe(2);
  const plainFirst = box(app, "text:Nothing to clean.").y < box(app, "text:Disk cleaned.").y;
  const plain = plainFirst ? 0 : 1;
  const text = box(app, "text:Nothing to clean.");
  const footer = box(app, `id:chat-reply-footer >> nth=${plain}`);
  const roster = box(app, "id:chat-worker-roster");
  // The roster is the other reply's: not between this reply's text and its status row.
  expect(roster.y >= text.bottom && roster.bottom <= footer.y).toBe(false);
  // With workers, the text and the status row are apart by the roster and one more gap; without,
  // by the same room less exactly that.
  const withText = box(app, "text:Disk cleaned.");
  const withFooter = box(app, `id:chat-reply-footer >> nth=${1 - plain}`);
  const room = footer.y - text.bottom;
  expect(room).toBeGreaterThanOrEqual(0);
  expect(Math.abs(withFooter.y - withText.bottom - room - roster.height - GAP)).toBeLessThan(1);
  // Its DETAILS still opens its own details.
  await app.press(`id:chat-status-details >> nth=${plain}`);
  await app.waitFor("id:chat-detail-activity");
  expect(app.shows("id:chat-detail-worker")).toBe(false);
});

test("a running reply's workers stand under what it has said so far and above DETAILS", async () => {
  const RUNNING = task("t1", {
    status: "running",
    result: {
      activity: {
        history: [{ id: "a1", kind: "tool", name: "bash", status: "running", args: { cmd: "du -sh" } }],
        workers: [
          { id: "w1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "coder", status: "running", output: "compiling" },
          { id: "w2", name: "Noether", name_index: 4, profile_image_index: 1, kind: "subagent", status: "done", result: "found 2 caches" },
        ],
      },
    },
  });
  const { app } = await openConsole({
    location: CHAT,
    api: { ...api(RUNNING), "GET /proxy:/tasks/t1": () => ({ body: RUNNING }) },
  });
  await app.waitFor("id:chat-status-card");
  await app.waitFor("id:chat-worker-roster");
  expect(app.count("id:chat-worker-roster")).toBe(1);
  expect(app.count("id:chat-worker-chip")).toBe(2);
  expectStacked(app, "id:chat-awaiting");
  expect(box(app, "label:Curie · Coder · Running").x).toBeLessThan(box(app, "label:Noether · Subagent · Done").x);

  await app.press("label:Curie · Coder · Running");
  await app.waitFor("id:chat-detail-worker");
  expect(app.shows("id:chat-detail-panel >> text:compiling")).toBe(true);
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-activity");
  expect(app.shows("id:chat-detail-worker")).toBe(false);
  expect(app.count("id:chat-worker-roster")).toBe(1);
});

test("on a phone the workers stand under the reply and above DETAILS too", async () => {
  const { app } = await openConsole({ platform: "android", location: CHAT, api: api(WITH_WORKERS) });
  await app.waitFor("id:chat-status-card");
  await app.waitFor("text:Disk cleaned.");
  expect(app.count("id:chat-worker-roster")).toBe(1);
  expect(app.count("id:chat-worker-chip")).toBe(2);
  expectStacked(app, "text:Disk cleaned.");

  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:workbench >> id:chat-detail-worker");
  expect(app.shows("id:chat-detail-panel >> text:compiled 3 files")).toBe(true);
  await app.back();
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  await app.press("id:chat-status-details");
  await app.waitFor("id:workbench >> id:chat-detail-activity");
  expect(app.shows("id:chat-detail-worker")).toBe(false);
});
