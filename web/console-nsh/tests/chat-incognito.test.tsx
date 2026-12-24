// FT281, FT282. `/clear` empties the conversation as well as the model's memory of it: the runtime
// drops the topic's messages, and the view keeps only the command and its answer. Incognito: the
// button at the page's top right turns the mode on for a new topic; its first message asks the
// runtime for an incognito topic; in that topic the same button leaves it, which erases it (asked
// first, in the dialog a topic is deleted with). The model picker's first entry is the `privacy`
// route's model while the mode shows.
import { expect, test } from "nsh/test";
import { openConsole, type ApiRequest } from "./harness";

const T0 = Date.parse("2026-12-10T09:00:00Z");
const at = (minutes: number) => new Date(T0 + minutes * 60_000).toISOString();
const done = (id: string, topic: string, minute: number, question: string, answer: string) => ({
  id,
  task: question,
  topic_id: topic,
  status: "done",
  created_at: at(minute),
  started_at: at(minute),
  finished_at: at(minute + 0.5),
  result: { final: { output: answer } },
});
const PROFILES = {
  body: {
    default: { name: "default", inference_provider: "openai", model: "gpt-5.2" },
    privacy: { name: "local", inference_provider: "openai_chat_compatible", model: "qwen-local" },
    items: [{ name: "local", inference_provider: "openai_chat_compatible", model: "qwen-local" }],
  },
};

/** A runtime that holds topics and tasks as the Go runtime does for `/clear` and incognito. */
function runtime() {
  let topics: any[] = [{ id: "topic-1", title: "Foxes", created_at: at(0), updated_at: at(10) }];
  let tasks: any[] = [done("t1", "topic-1", 1, "What is a fox?", "A small wild canid."), done("t2", "topic-1", 2, "Where do foxes live?", "Almost everywhere.")];
  const sent: any[] = [];
  const deleted: string[] = [];
  let seq = 0;
  const api: Record<string, any> = {
    "GET /proxy:/topics": () => ({ body: { items: topics } }),
    "GET /proxy:/llm/profiles": PROFILES,
    "GET /proxy:/todo/tasks": { body: { items: [] } },
    "GET /proxy:/tasks": (request: ApiRequest) => {
      const topic = /topic_id=([^&]+)/.exec(request.uri || "")?.[1] || "";
      return { body: { items: tasks.filter((task) => task.topic_id === decodeURIComponent(topic)).reverse() } };
    },
    "POST /proxy:/tasks": (request: ApiRequest) => {
      sent.push(request.json);
      const text = String(request.json.task);
      let topic = String(request.json.topic_id || "");
      if (!topic) {
        topic = "inc-1";
        topics = [{ id: topic, title: "Incognito", incognito: request.json.incognito === true, created_at: at(20), updated_at: at(20) }, ...topics];
      }
      const id = `n${++seq}`;
      if (/^\/clear\b/.test(text)) {
        tasks = [...tasks.filter((task) => task.topic_id !== topic), done(id, topic, 30 + seq, text, "Session reset.")];
      } else {
        tasks = [...tasks, done(id, topic, 30 + seq, text, "Kept between us.")];
      }
      return { body: { id, status: "queued", topic_id: topic } };
    },
    "DELETE /proxy:/topics/inc-1": () => {
      deleted.push("inc-1");
      topics = topics.filter((topic) => topic.id !== "inc-1");
      tasks = tasks.filter((task) => task.topic_id !== "inc-1");
      return { body: {} };
    },
  };
  for (const id of ["n1", "n2", "n3"]) api[`GET /proxy:/tasks/${id}`] = () => ({ body: tasks.find((task) => task.id === id) });
  return { api, sent, deleted };
}

test("/clear empties the conversation on screen, keeping the command and its answer", async () => {
  const r = runtime();
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", width: 1200, height: 800, api: r.api });
  await app.waitFor("Almost everywhere.");
  await app.type("id:chat-composer-input", "/clear");
  await app.keyboard.press("escape");
  await app.press("id:chat-composer-send");
  await app.waitFor("Session reset.", { timeout: 8000 });
  await app.waitFor("text:Almost everywhere.", { state: "gone" });
  expect(app.shows("text:What is a fox?")).toBe(false);
  expect(app.shows("text:A small wild canid.")).toBe(false);
  expect(app.shows("text:Where do foxes live?")).toBe(false);
  expect(app.shows("text:/clear")).toBe(true);
  // The topic is still the one open, and takes the next message.
  await app.type("id:chat-composer-input", "Start again");
  await app.press("id:chat-composer-send");
  await app.waitFor("Kept between us.", { timeout: 8000 });
  expect(r.sent.map((json) => json.topic_id)).toEqual(["topic-1", "topic-1"]);
});

test("the incognito button starts an incognito topic, and leaves it again", async () => {
  const r = runtime();
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", width: 1200, height: 800, api: r.api });
  await app.waitFor("Almost everywhere.");
  // An ordinary topic has no such button.
  expect(app.shows("id:chat-incognito-toggle")).toBe(false);

  await app.press("id:chat-topic-new");
  await app.waitFor("id:chat-placeholder");
  await app.waitFor("id:chat-incognito-toggle");
  expect(app.shows("label:Incognito")).toBe(true);
  expect(app.shows("id:chat-incognito-note")).toBe(false);
  await app.press("id:chat-incognito-toggle");
  await app.waitFor("id:chat-incognito-note");
  // The mark of the mode is a bar across the window's top, on any theme.
  expect(app.shows("id:chat-incognito-bar")).toBe(true);
  // The unencrypted-connection bar (the test page is on plain HTTP) is under it: its top corners
  // are rounded into the incognito bar's ink, so that bar keeps its arcs with both showing.
  expect(app.count("id:insecure-banner-ground.ink")).toBe(1);
  expect(app.layout("id:insecure-banner")!.y).toBe(app.layout("id:chat-incognito-bar")!.height);
  // Off again, and on: the button is a toggle while the topic is not started.
  await app.press("id:chat-incognito-toggle");
  await app.waitFor("id:chat-incognito-note", { state: "gone" });
  await app.press("id:chat-incognito-toggle");
  await app.waitFor("id:chat-incognito-note");

  await app.type("id:chat-composer-input", "Between us");
  await app.press("id:chat-composer-send");
  await app.waitFor("Kept between us.", { timeout: 8000 });
  expect(r.sent.length).toBe(1);
  expect(r.sent[0].incognito).toBe(true);
  expect(r.sent[0].topic_id || "").toBe("");
  // No profile was picked: the runtime puts the topic on the `privacy` route.
  expect(r.sent[0].llm_profile || "").toBe("");

  // In the topic the button is on, and leaves it.
  await app.waitFor("label:Leave incognito");
  await app.type("id:chat-composer-input", "And this");
  await app.press("id:chat-composer-send");
  await app.waitUntil(() => r.sent.length === 2);
  expect(r.sent[1].topic_id).toBe("inc-1");
  expect(r.sent[1].incognito).toBe(undefined);

  await app.press("id:chat-incognito-toggle");
  await app.waitFor("id:chat-topic-delete-dialog");
  expect(app.shows("text:This conversation and its history are erased.")).toBe(true);
  expect(r.deleted).toEqual([]);
  await app.press("id:chat-topic-delete-dialog >> text:Leave");
  await app.waitUntil(() => r.deleted.length === 1);
  await app.waitFor("text:Kept between us.", { state: "gone" });
  expect(app.shows("label:Leave incognito")).toBe(false);
});

test("a new topic started without the button is an ordinary one", async () => {
  const r = runtime();
  const { app } = await openConsole({ location: "/e/default/chat/topic-1", width: 1200, height: 800, api: r.api });
  await app.waitFor("Almost everywhere.");
  await app.press("id:chat-topic-new");
  await app.waitFor("id:chat-placeholder");
  // Turned on and left: the next new topic starts with it off.
  await app.press("id:chat-incognito-toggle");
  await app.waitFor("id:chat-incognito-note");
  await app.press("id:chat-topic-new");
  await app.waitFor("id:chat-incognito-note", { state: "gone" });
  await app.type("id:chat-composer-input", "In the open");
  await app.press("id:chat-composer-send");
  await app.waitFor("Kept between us.", { timeout: 8000 });
  expect(r.sent[0].incognito).toBe(undefined);
  expect(app.shows("id:chat-incognito-toggle")).toBe(false);
});
