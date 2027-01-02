// FT199: Send stays Send while a reply runs. A message sent then goes to the runtime as any other
// (POST /tasks), which steers the running task with it or, once that task has ended, starts the
// next one; the composer never turns Send into Stop and never asks the runtime to stop a task.
// The composer waits for one message's request only (busy Send, a refused draft kept), not for
// the reply that follows it.
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } };
const CHAT = "/e/default/chat/topic-1";
const SEND = "id:chat-composer-send";
const INPUT = "id:chat-composer-input";
const SEND_LABEL = "label:Send Task (Enter)";

function task(id: string, text: string, extra: Record<string, unknown>) {
  return { id, task: text, topic_id: "topic-1", created_at: NOW, started_at: NOW, ...extra };
}

function done(id: string, text: string, output: string, extra: Record<string, unknown> = {}) {
  return task(id, text, { status: "done", finished_at: NOW, result: { final: { output } }, ...extra });
}

function topicList(items: () => unknown[]) {
  return (request: ApiRequest) => (request.uri?.includes("topic_id=topic-1") ? { body: { items: items() } } : { body: { items: [] } });
}

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const stops = (calls: ApiRequest[]) => calls.filter((call) => /\/stop$/.test(call.uri?.split("?")[0] ?? "")).length;

/** Send's look, from its glyph's testID: "empty", "ready" or "busy". */
function sendLook(app: App) {
  for (const look of ["empty", "ready", "busy"]) {
    if (app.count(`id:chat-composer-send-icon.PhPaperPlaneTilt.${look}`) === 1) return look;
  }
  return "";
}

/** Send as it always is with a draft: named Send, ready, enabled, and no Stop anywhere in the composer. */
function expectReadySend(app: App) {
  expect(app.count(SEND_LABEL)).toBe(1);
  expect(app.count("label:Stop Task")).toBe(0);
  expect(app.enabled(SEND)).toBe(true);
  expect(sendLook(app)).toBe("ready");
}

for (const outcome of ["done", "failed"] as const) {
  test(`Send keeps its look, name and action from idle through a running reply to its end (${outcome})`, async () => {
    let finished = false;
    const posts: string[] = [];
    const end =
      outcome === "done"
        ? done("t1", "Clean the disk", "Disk cleaned.")
        : task("t1", "Clean the disk", { status: "failed", finished_at: NOW, error: "Disk unreachable." });
    const { app, calls } = await openConsole({
      location: CHAT,
      api: {
        "GET /proxy:/topics": TOPICS,
        "GET /proxy:/tasks": topicList(() => (posts.length ? [finished ? end : task("t1", "Clean the disk", { status: "running" })] : [])),
        "POST /proxy:/tasks": (request: ApiRequest) => {
          posts.push(request.json.task);
          return { body: { id: "t1", status: "queued", topic_id: "topic-1" } };
        },
        "GET /proxy:/tasks/t1": () => ({ body: finished ? end : task("t1", "Clean the disk", { status: "running" }) }),
      },
    });
    await app.waitFor(INPUT);
    // Idle: nothing to send, the outlined Send, named Send and disabled.
    expect(app.count(SEND_LABEL)).toBe(1);
    expect(app.enabled(SEND)).toBe(false);
    expect(sendLook(app)).toBe("empty");
    await app.type(INPUT, "Clean the disk");
    expectReadySend(app);
    // Enter sends, as on every desktop.
    await app.submit(INPUT);
    await app.waitFor("id:chat-awaiting");
    await app.waitUntil(() => app.value(INPUT) === "");

    // Running: the frame's beam travels; an empty draft is still nothing to send, not Stop.
    await app.waitFor("id:chat-composer-beam");
    await app.waitUntil(() => sendLook(app) === "empty");
    expect(app.enabled(SEND)).toBe(false);
    expect(app.count("label:Stop Task")).toBe(0);
    await app.type(INPUT, "Also the logs");
    expectReadySend(app);
    await app.clear(INPUT);

    // Ended: the beam goes, Send is as it was.
    finished = true;
    await app.waitFor(outcome === "done" ? "text:Disk cleaned." : "text:Disk unreachable.", { timeout: 6000 });
    await app.waitFor("id:chat-composer-beam", { state: "gone" });
    // The cursor that stood in for the reply's text goes with it.
    expect(app.count("id:chat-awaiting")).toBe(0);
    await app.type(INPUT, "Thanks");
    expectReadySend(app);
    expect(posts).toEqual(["Clean the disk"]);
    expect(stops(calls)).toBe(0);
  });
}

test("messages sent while a reply runs each reach the runtime once, in order, and nothing stops the task", async () => {
  const posts: string[] = [];
  const running = task("t1", "Write a report", { status: "running" });
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": topicList(() => [running]),
      "GET /proxy:/tasks/t1": { body: running },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        posts.push(request.json.task);
        return { body: { id: `s${posts.length}`, status: "running", topic_id: "topic-1", steer_target_task_id: "t1" } };
      },
      // Each steered message's own task answers slowly: following it never holds the composer.
      "GET /proxy:/tasks/s1": { delay: 8000, body: task("s1", "one", { status: "running", steer_target_task_id: "t1" }) },
      "GET /proxy:/tasks/s2": { delay: 8000, body: task("s2", "two", { status: "running", steer_target_task_id: "t1" }) },
      "GET /proxy:/tasks/s3": { delay: 8000, body: task("s3", "three", { status: "running", steer_target_task_id: "t1" }) },
    },
  });
  await app.waitFor("Write a report");
  await app.waitFor("id:chat-composer-beam");

  // Enter, then Send, then Enter again, each as soon as the runtime has taken the one before.
  await app.type(INPUT, "one");
  await app.submit(INPUT);
  await app.waitUntil(() => posts.length === 1 && app.value(INPUT) === "");
  await app.type(INPUT, "two");
  await app.waitUntil(() => app.enabled(SEND), { timeout: 2000 });
  expectReadySend(app);
  await app.press(SEND);
  await app.waitUntil(() => posts.length === 2 && app.value(INPUT) === "");
  await app.type(INPUT, "three");
  await app.waitUntil(() => app.value(INPUT) === "three" && app.enabled(SEND), { timeout: 2000 });
  await app.submit(INPUT);
  await app.waitUntil(() => posts.length === 3 && app.value(INPUT) === "");

  expect(posts).toEqual(["one", "two", "three"]);
  for (const text of ["one", "two", "three"]) await app.waitFor(`text:${text}`);
  // Each request went once, and none asked the runtime to stop anything.
  expect(calls.filter((call) => call.method === "POST" && call.uri === "/tasks").length).toBe(3);
  expect(stops(calls)).toBe(0);
  // The running task's reply is still running, and Send is still Send.
  await app.waitFor("id:chat-composer-beam");
  await app.type(INPUT, "four");
  expectReadySend(app);
});

test("a message being sent keeps Send busy until the runtime answers; a refused one keeps its draft for another try", async () => {
  const posts: string[] = [];
  let refuse = true;
  const running = task("t1", "Write a report", { status: "running" });
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": topicList(() => [running]),
      "GET /proxy:/tasks/t1": { body: running },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        posts.push(request.json.task);
        // Slow answers (a step waits a while for the app to be quiet, then goes on).
        if (refuse) return { status: 503, delay: 6000, body: { error: "runtime busy" } };
        return { delay: 6000, body: { id: "s1", status: "running", topic_id: "topic-1", steer_target_task_id: "t1" } };
      },
      "GET /proxy:/tasks/s1": { body: task("s1", "keep it short", { status: "running", steer_target_task_id: "t1" }) },
    },
  });
  await app.waitFor("Write a report");
  await app.type(INPUT, "keep it short");
  await app.press(SEND);
  // Under way: a busy Send, which takes no second press, and a field that takes no Enter either.
  await app.waitUntil(() => sendLook(app) === "busy");
  expect(app.enabled(SEND)).toBe(false);
  expect(app.count(SEND_LABEL)).toBe(1);
  let refused = "";
  await app.submit(INPUT).catch((error: Error) => {
    refused = String(error?.message ?? error);
  });
  expect(refused).toContain("not editable");
  expect(posts).toEqual(["keep it short"]);
  // Refused: the draft is back, with why, and Send is ready again.
  await app.waitFor("runtime busy", { timeout: 10000 });
  await app.waitUntil(() => app.value(INPUT) === "keep it short");
  await app.waitUntil(() => app.enabled(SEND));
  expectReadySend(app);

  refuse = false;
  await app.press(SEND);
  await app.waitUntil(() => sendLook(app) === "busy");
  await app.waitUntil(() => app.value(INPUT) === "" && sendLook(app) === "empty", { timeout: 10000 });
  expect(posts).toEqual(["keep it short", "keep it short"]);
  expect(stops(calls)).toBe(0);
});

test("with only files in the draft Send stays as it is without a running task: shown, not Stop, blocked until ready, then sending", async () => {
  const posts: any[] = [];
  let failUpload = true;
  const running = task("t1", "Write a report", { status: "running" });
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": topicList(() => [running]),
      "GET /proxy:/tasks/t1": { body: running },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        posts.push(request.json);
        return { body: { id: "s1", status: "queued", topic_id: "topic-1" } };
      },
      "GET /proxy:/tasks/s1": {
        body: task("s1", "", {
          status: "queued",
          file_references: [{ dir_name: "workspace_dir", path: "notes.txt" }],
        }),
      },
    },
    host: {
      "morph.file.pick": () => [{ id: "p1", name: "notes.txt", size: 10, type: "text/plain", preview: "" }],
      "morph.file.upload": () => {
        if (failUpload) {
          failUpload = false;
          return { ok: false, status: 500, statusText: "Internal Server Error", body: JSON.stringify({ error: "disk full" }) };
        }
        return {
          ok: true,
          status: 200,
          statusText: "OK",
          body: JSON.stringify({ files: [{ name: "notes.txt", dir_name: "workspace_dir", path: "notes.txt" }] }),
        };
      },
      "morph.file.release": null,
    },
  });
  await app.waitFor("Write a report");
  await app.waitFor("id:chat-composer-beam");
  await app.press("id:chat-composer-add");
  await app.press("Upload Files");
  await app.waitUntil(() => app.texts().some((text) => text.startsWith("disk full")));
  // A failed upload holds Send back (never Stop), and Enter sends nothing.
  expect(app.count(SEND_LABEL)).toBe(1);
  expect(app.count("label:Stop Task")).toBe(0);
  expect(app.enabled(SEND)).toBe(false);
  expect(sendLook(app)).toBe("empty");
  await app.submit(INPUT);
  expect(posts.length).toBe(0);
  // Once the file is ready, it sends on its own without words and without stopping the running task.
  await app.press("role:button[Retry upload]");
  await app.waitUntil(() => !app.texts().some((text) => text.startsWith("disk full")) && app.enabled(SEND));
  expect(app.count("label:Stop Task")).toBe(0);
  expect(sendLook(app)).toBe("ready");
  await app.press(SEND);
  await app.waitUntil(() => posts.length === 1);
  expect(posts[0].task).toBe("");
  expect(JSON.stringify(posts[0])).toContain("notes.txt");
  expect(stops(calls)).toBe(0);
});

// The task ends as the next message is sent. The runtime decides where the message goes: into the
// task while it still runs (a steered reply), or to a task of its own once it has ended. Either
// way the message and its reply stay on screen, also when a history refresh asked for as the task
// ended (before the message was sent) answers after it.
for (const placement of ["steered", "next"] as const) {
  test(`a message sent as the running task ends stays with its reply (${placement})`, async () => {
    let finished = false;
    let posted = false;
    const posts: string[] = [];
    const running = task("t1", "Clean the disk", { status: "running" });
    const ended = done("t1", "Clean the disk", "Disk cleaned.");
    const reply =
      placement === "steered"
        ? done("s1", "and the logs", "Noted, the logs too.", { steer_target_task_id: "t1", result: { final: { output: "Noted, the logs too." }, steer_reply_status: "replied" } })
        : done("s1", "and the logs", "Logs cleaned as well.");
    const { app, calls } = await openConsole({
      location: CHAT,
      api: {
        "GET /proxy:/topics": TOPICS,
        "GET /proxy:/tasks": (request: ApiRequest) => {
          if (!request.uri?.includes("topic_id=topic-1")) return { body: { items: [] } };
          if (!finished) return { body: { items: [running] } };
          // What the runtime held when the refresh was asked for: before the message, it answers late.
          if (!posted) return { delay: 2500, body: { items: [ended] } };
          return { body: { items: [ended, reply] } };
        },
        "GET /proxy:/tasks/t1": () => ({ body: finished ? ended : running }),
        "POST /proxy:/tasks": (request: ApiRequest) => {
          posts.push(request.json.task);
          posted = true;
          // Steered: the runtime took it into the task, which then ended at once.
          if (placement === "steered") {
            finished = true;
            return { body: { id: "s1", status: "running", topic_id: "topic-1", steer_target_task_id: "t1" } };
          }
          return { body: { id: "s1", status: "queued", topic_id: "topic-1" } };
        },
        "GET /proxy:/tasks/s1": { body: reply },
      },
    });
    await app.waitFor("Clean the disk");
    await app.waitFor("id:chat-composer-beam");
    if (placement === "next") {
      // The task ends; its refresh is under way as the message goes.
      finished = true;
      await app.waitFor("text:Disk cleaned.", { timeout: 6000 });
    }
    await app.type(INPUT, "and the logs");
    expectReadySend(app);
    await app.press(SEND);
    await app.waitUntil(() => posts.length === 1 && app.value(INPUT) === "");
    await app.waitFor(placement === "steered" ? "text:Noted, the logs too." : "text:Logs cleaned as well.", { timeout: 6000 });
    await app.waitFor("text:Disk cleaned.", { timeout: 6000 });
    // Past the late refresh: the message and its reply are still there.
    await sleep(3000);
    expect(app.shows("and the logs")).toBe(true);
    expect(app.shows(placement === "steered" ? "text:Noted, the logs too." : "text:Logs cleaned as well.")).toBe(true);
    expect(app.shows("text:Disk cleaned.")).toBe(true);
    expect(posts).toEqual(["and the logs"]);
    expect(stops(calls)).toBe(0);
    await app.waitFor("id:chat-composer-beam", { state: "gone" });
    await app.type(INPUT, "Thanks");
    expectReadySend(app);
  });
}
