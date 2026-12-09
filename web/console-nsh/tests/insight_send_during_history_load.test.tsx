// A message sent while the conversation's history is still on its way stays on screen when that
// history arrives. An answer asked for before a send cannot have the new task, so loadHistory
// (pages/chat/chatController.ts) puts the rows sent since after what the answer lists (`sentRows`,
// against `historyAskedAt`); the task's reply then arrives in those same rows.
import { expect, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const NOW = new Date().toISOString();
const EARLIER = new Date(Date.now() - 60_000).toISOString();
const TOPICS = { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } };
const CHAT = "/e/default/chat/topic-1";
const INPUT = "id:chat-composer-input";

test("a message sent while the history loads is still on screen once the history has come", async () => {
  const posts: string[] = [];
  let historyRequests = 0;
  const old = {
    id: "t0",
    task: "Earlier question",
    topic_id: "topic-1",
    status: "done",
    created_at: EARLIER,
    started_at: EARLIER,
    finished_at: EARLIER,
    result: { final: { output: "Earlier answer." } },
  };
  const running = { id: "t9", task: "Ship it now", topic_id: "topic-1", status: "running", created_at: NOW, started_at: NOW };
  const done = { ...running, status: "done", finished_at: NOW, result: { final: { output: "Shipped." } } };
  let finished = false;
  const { app, calls } = await openConsole({
    location: CHAT,
    api: {
      "GET /proxy:/topics": TOPICS,
      "GET /proxy:/tasks": (request: ApiRequest) => {
        if (!request.uri?.includes("topic_id=topic-1")) return { body: { items: [] } };
        historyRequests += 1;
        // The conversation as the runtime had it when it was asked: the first request went out
        // before the send and is slow (a phone's network); later ones have the new task.
        if (posts.length === 0) return { delay: 3000, body: { items: [old] } };
        return { body: { items: [old, finished ? done : running] } };
      },
      "POST /proxy:/tasks": (request: ApiRequest) => {
        posts.push(request.json.task);
        return { body: { id: "t9", status: "queued", topic_id: "topic-1" } };
      },
      // The reply runs on until the test ends it.
      "GET /proxy:/tasks/t9": (_request: ApiRequest) => ({ body: finished ? done : running }),
    },
  });
  await app.waitFor(INPUT);
  await app.type(INPUT, "Ship it now");
  await app.submit(INPUT);
  await app.waitUntil(() => posts.length === 1);
  // Sent: the message is on screen at once, with the reply's placeholder.
  await app.waitFor("text:Ship it now");
  expect(historyRequests).toBe(1);

  // The history asked for before the send arrives now (it has the earlier exchange only).
  await app.waitFor("text:Earlier answer.", { timeout: 8000 });
  await app.wait(500);
  expect(posts).toEqual(["Ship it now"]);
  // The task still runs (so nothing has reloaded the conversation since), and the message the
  // person sent is still there.
  expect(calls.filter((call) => call.uri === "/tasks/t9").length).toBeGreaterThan(0);
  expect(app.count("text:Ship it now")).toBe(1);

  // The rows kept are the task's own: its reply arrives in them, and the message is there once.
  finished = true;
  await app.waitFor("text:Shipped.", { timeout: 8000 });
  await app.wait(500);
  expect(app.count("text:Ship it now")).toBe(1);
  expect(app.count("text:Shipped.")).toBe(1);
  expect(app.count("text:Earlier answer.")).toBe(1);
});
