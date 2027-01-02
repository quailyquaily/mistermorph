// FT214: Escape in the conversation's message field stops its one running task, through the
// runtime's own stop (POST /tasks/{id}/stop), and nothing else does: not another field, page,
// conversation or agent, not a key something else has (a dialog, menu, list, suggestion, edit,
// panel, recorder, input method), never twice for one execution and never its successor. Send, the
// draft, its files and a voice recording are untouched. The keys follow lib/shortcuts.ts (changed,
// removed, restored) and lib/shortcutPolicy.ts (where shortcuts are on).
//
// Headless `keyboard.press` is one press of a hardware keyboard, matched against the app's keymap as
// the platforms do; a held key's repeats are nsh's (a binding fires once per press), which no
// headless step stages, so "held" here is presses in a row. The input method is `app.compose`.
// What a browser page's own events do (a prevented default, Safari's composition end) is
// host.js `watchTakenKeys`, tested on events made by hand. No real keyboard was involved.
import { effect, signal, untracked } from "nsh";
import type { App } from "nsh/test";
import { expect, test } from "nsh/test";
import { provideComposerStop } from "../components/chat/composerStop";
import { holdEscape, trackPopup } from "../components/ui";
import { watchTakenKeys } from "../host.js";
import { shortcutProvider, STOP_TASK } from "../lib/shortcuts";
import { claimStop, releaseStop, taskStopKey, todoStopKey } from "../lib/stopRequests";
import { LOCAL_REF, localEndpoint, openConsole, type ApiHandler, type ApiRequest, type ConsoleOptions } from "./harness";

const NOW = new Date().toISOString();
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const CHAT = "/e/default/chat/topic-1";
const INPUT = "id:chat-composer-input";
const WEB_KEY = "mistermorph.shortcuts.web";

const task = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  task: `ask ${id}`,
  topic_id: "topic-1",
  created_at: NOW,
  started_at: NOW,
  status: "running",
  ...extra,
});
const ended = (id: string, status: "done" | "failed" | "canceled", extra: Record<string, unknown> = {}) =>
  task(id, { status, finished_at: NOW, ...(status === "done" ? { result: { final: { output: `answer ${id}` } } } : { error: `ended ${id}` }), ...extra });

/** A runtime with topics and their tasks; a stop ends the task (`answer` says otherwise). */
function runtime(initial: Record<string, any[]>, answer?: (id: string, request: ApiRequest) => any) {
  const tasks: Record<string, any[]> = initial;
  const stops: string[] = [];
  const find = (id: string) => Object.values(tasks).flat().find((item) => item.id === id);
  const set = (id: string, patch: Record<string, unknown>) => Object.assign(find(id), patch);
  const api: Record<string, ApiHandler> = {
    "GET /proxy:/topics": {
      body: { items: Object.keys(tasks).map((id) => ({ id, title: `Topic ${id}`, created_at: NOW, updated_at: NOW, ...(id.startsWith("thread") ? { started_from: "_solo" } : {}) })) },
    },
    "GET /proxy:/tasks": (request) => {
      const id = new URLSearchParams(String(request.uri).split("?")[1]).get("topic_id") || "";
      return { body: { items: [...(tasks[id] || [])].reverse() } };
    },
  };
  for (const id of ["t1", "t2", "t3", "s1", "o1", "n1"]) {
    api[`GET /proxy:/tasks/${id}`] = () => ({ body: find(id) });
    api[`POST /proxy:/tasks/${id}/stop`] = (request) => {
      stops.push(request.endpoint === LOCAL_REF ? id : `${request.endpoint}:${id}`);
      const own = answer?.(id, request);
      if (own) return own;
      set(id, { status: "canceled", finished_at: NOW, error: "Stopped." });
      return { body: { status: "stopping", found: true, task_id: id } };
    };
  }
  return { api, stops, tasks, set };
}

async function openChat(rt: ReturnType<typeof runtime>, options: ConsoleOptions = {}) {
  const { api, ...rest } = options;
  const opened = await openConsole({ location: CHAT, ...rest, api: { ...rt.api, ...api } });
  await opened.app.waitFor(INPUT);
  return opened;
}

/** The message field has the focus, as a press on it gives it. */
const focus = (app: App) => app.press(INPUT);
const escape = (app: App) => app.keyboard.press("escape");
const stopCalls = (calls: ApiRequest[]) => calls.filter((call) => /\/stop$/.test(call.uri?.split("?")[0] ?? "")).map((call) => `${call.method} ${call.uri}`);

/** A conversation with t1 running, its field focused. */
async function openRunning(options: ConsoleOptions = {}, answer?: Parameters<typeof runtime>[1]) {
  const rt = runtime({ "topic-1": [ended("t0", "done"), task("t1")], "topic-2": [task("t2", { topic_id: "topic-2" })] }, answer);
  const opened = await openChat(rt, options);
  await opened.app.waitFor("id:chat-composer-beam");
  await focus(opened.app);
  return { ...opened, rt };
}

/* ---------- one request, for the right task ---------- */

test("Escape in the focused field asks once for this conversation's task; the task's end then shows", async () => {
  const { app, calls, rt } = await openRunning();
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(stopCalls(calls)).toEqual(["POST /tasks/t1/stop"]);
  expect(calls.find((call) => call.uri === "/tasks/t1/stop")?.endpoint).toBe(LOCAL_REF);
  await app.waitFor("id:chat-composer-beam", { state: "gone" });
  await app.waitFor("text:Stopped.");
  // Ended: nothing to stop any more.
  await focus(app);
  await escape(app);
  expect(rt.stops).toEqual(["t1"]);
});

test("the draft, its selection and Send are as they were; Enter still sends and steers", async () => {
  const posts: string[] = [];
  const { app, rt } = await openRunning(
    {
      api: {
        "POST /proxy:/tasks": (request) => {
          posts.push(request.json.task);
          return { body: { id: "s1", status: "running", topic_id: "topic-1", steer_target_task_id: "t1" } };
        },
        "GET /proxy:/tasks/s1": { body: task("s1", { steer_target_task_id: "t1" }) },
      },
    },
    () => ({ body: { status: "not_found", found: false } }),
  );
  await app.type(INPUT, "half a thought");
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(app.value(INPUT)).toBe("half a thought");
  expect(app.count("label:Send Task (Enter)")).toBe(1);
  expect(app.count("id:chat-composer-send-icon.PhPaperPlaneTilt.ready")).toBe(1);
  expect(app.count("label:Stop Task")).toBe(0);
  // Typing goes on where it was, and Enter sends.
  await app.keyboard.press("s");
  expect(app.value(INPUT)).toBe("half a thoughts");
  await app.submit(INPUT);
  await app.waitUntil(() => posts.length === 1);
  expect(posts).toEqual(["half a thoughts"]);
  // The steered message's own reply is part of the running task: still one target, t1.
  await app.waitFor("text:half a thoughts");
  await app.waitUntil(() => app.count("id:chat-composer-send >> id:chat-composer-send-icon.PhPaperPlaneTilt.empty") === 1 && app.value(INPUT) === "");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 2);
  expect(rt.stops).toEqual(["t1", "t1"]);
});

test("a steered message's task loaded with the conversation is not a target of its own", async () => {
  const rt = runtime({ "topic-1": [task("t1"), task("s1", { steer_target_task_id: "t1" })] });
  const { app } = await openChat(rt);
  await app.waitFor("id:chat-composer-beam");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(rt.stops).toEqual(["t1"]);
});

test("a task sent from this page is stopped by its own ID once the runtime runs it", async () => {
  const rt = runtime({ "topic-1": [ended("t0", "done")] });
  const { app } = await openChat(rt, {
    api: {
      "POST /proxy:/tasks": () => {
        rt.tasks["topic-1"].push(task("n1"));
        return { body: { id: "n1", status: "queued", topic_id: "topic-1" } };
      },
    },
  });
  await app.type(INPUT, "go");
  await app.submit(INPUT);
  await app.waitFor("id:chat-composer-beam");
  await app.waitUntil(() => app.value(INPUT) === "");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(rt.stops).toEqual(["n1"]);
});

test("attachments stay with the draft", async () => {
  const FILE = { id: "pick-1", name: "notes.txt", size: 5, type: "text/plain", preview: "" };
  const { app, rt } = await openRunning({
    host: {
      "morph.file.pick": [FILE],
      "morph.file.upload": { status: 200, statusText: "OK", body: JSON.stringify({ name: "notes.txt", size: 5, dir_name: "file_cache_dir", path: "up/notes.txt" }) },
      "morph.file.release": null,
    },
  });
  await app.press("id:chat-composer-add");
  await app.waitFor("id:chat-composer-add-option-chat-composer-upload-files");
  await app.press("id:chat-composer-add-option-chat-composer-upload-files");
  await app.waitFor("text:notes.txt");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(app.shows("text:notes.txt")).toBe(true);
});

test("a voice recording goes on; Escape stops the task, not the recording", async () => {
  const { app, rt } = await openRunning({
    features: ["pickFile", "saveFile", "voiceRecord", "voicePreview"],
    host: { "morph.voice.support": "", "morph.voice.start": { ok: true }, "morph.voice.stop": { id: "r", name: "v.webm", size: 1, type: "audio/webm", preview: "" }, "morph.voice.cancel": null },
    api: { "GET /proxy:/voice/transcribe": { body: { available: true } } },
  });
  await app.waitFor("id:chat-composer-voice");
  await app.press("id:chat-composer-voice");
  await app.waitFor("id:chat-composer-voice-strip");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(app.shows("id:chat-composer-voice-strip")).toBe(true);
  expect(app.host.calls().filter((call) => call.name === "morph.voice.stop" || call.name === "morph.voice.cancel").length).toBe(0);
});

/* ---------- nothing to stop ---------- */

for (const [name, tasks] of [
  ["idle", []],
  ["done", [ended("t1", "done")]],
  ["failed", [ended("t1", "failed")]],
  ["canceled", [ended("t1", "canceled")]],
  ["queued", [task("t1", { status: "queued" })]],
  ["waiting on an approval", [task("t1", { status: "pending", result: { approval_request_id: "ap1" } })]],
  ["two running", [task("t1"), task("t2")]],
] as [string, any[]][]) {
  test(`no stop: ${name}`, async () => {
    const rt = runtime({ "topic-1": tasks });
    const { app, calls } = await openChat(rt);
    await focus(app);
    await escape(app);
    await app.wait(150);
    expect(stopCalls(calls)).toEqual([]);
  });
}

test("a queued task behind the running one is not stopped, nor does it hide it", async () => {
  const rt = runtime({ "topic-1": [task("t1"), task("t2", { status: "queued" })] });
  const { app } = await openChat(rt);
  await app.waitFor("id:chat-composer-beam");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(rt.stops).toEqual(["t1"]);
});

for (const [name, endpoint] of [
  ["an agent that is away", localEndpoint({ connected: false })],
  ["an agent whose health is not known yet", localEndpoint({ connected: false, health_pending: true })],
  ["an agent that takes no messages here", localEndpoint({ can_submit: false })],
  ["a runtime without topics", localEndpoint({ mode: "serve" })],
] as const) {
  test(`no stop: ${name}`, async () => {
    const rt = runtime({ "topic-1": [task("t1")] });
    const { app, calls } = await openConsole({ location: CHAT, api: rt.api, endpoints: [endpoint] });
    await app.wait(300);
    if (app.count(INPUT)) await focus(app);
    await escape(app);
    await app.wait(150);
    expect(stopCalls(calls)).toEqual([]);
  });
}

test("a conversation that could not be reloaded has no target", async () => {
  const rt = runtime({ "topic-1": [task("t1")] });
  const { app, calls } = await openConsole({ location: CHAT, api: { ...rt.api, "GET /proxy:/tasks": { status: 500, body: { error: "down" } } } });
  await app.waitFor("id:chat-load-error");
  if (app.count(INPUT)) await focus(app);
  await escape(app);
  await app.wait(150);
  expect(stopCalls(calls)).toEqual([]);
});

/* ---------- which conversation ---------- */

test("only the conversation shown is stopped, and another topic's running task never is", async () => {
  const { app, rt } = await openRunning();
  await app.press("text:Topic topic-2");
  await app.waitFor("text:ask t2");
  await app.waitFor("id:chat-composer-beam");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(rt.stops).toEqual(["t2"]);
});

test("the agent shown is the one asked, though another has a task of the same ID", async () => {
  const rt = runtime({ "topic-1": [task("t1")] });
  const { app } = await openChat(rt, {
    endpoints: [localEndpoint(), localEndpoint({ endpoint_ref: "ep_two", name: "Two", agent_name: "Atlas", url: "https://two.example.com", instance_id: "two" })],
  });
  await app.waitFor("id:chat-composer-beam");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("label:Atlas");
  await app.press("label:Atlas");
  await app.waitFor("text:Tell Atlas anything");
  if (!app.shows("text:ask t1")) await app.press("text:Topic topic-1");
  await app.waitFor("id:chat-composer-beam");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(rt.stops).toEqual(["ep_two:t1"]);
});

test("Solo: its own running task, not the work threads'", async () => {
  const rt = runtime({ _solo: [task("t1", { topic_id: "_solo" })], "thread-1": [task("t2", { topic_id: "thread-1" })] });
  const { app } = await openChat(rt, { location: "/e/default/chat/_solo", kv: { mistermorph_console_chat_mode_v1: "solo" } });
  await app.waitFor("id:chat-composer-beam");
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(rt.stops).toEqual(["t1"]);
});

test("a TODO item's topic has no message field, and Escape there asks for nothing", async () => {
  const rt = runtime({ "topic-1": [], _cron_job1: [task("t1", { topic_id: "_cron_job1" })] });
  const { app, calls } = await openConsole({ location: "/e/default/chat/_cron_job1", api: rt.api });
  await app.waitFor("text:ask t1");
  expect(app.count(INPUT)).toBe(0);
  await escape(app);
  await app.wait(150);
  expect(stopCalls(calls)).toEqual([]);
});

/* ---------- where the focus is ---------- */

test("the focus elsewhere: the topic search, the worker's message field, the page itself", async () => {
  const worker = {
    activity: {
      history: [{ id: "spawn-1", kind: "tool", name: "spawn", status: "running", args: { task: "look" } }],
      workers: [{ id: "worker-1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "subagent", status: "running", activity_id: "spawn-1" }],
    },
  };
  const rt = runtime({ "topic-1": [task("t1", { result: worker })] });
  const { app, calls } = await openChat(rt);
  await app.waitFor("id:chat-composer-beam");
  await app.keyboard.press("ctrl+k");
  await escape(app);
  await escape(app);
  await app.press("label:Curie · Subagent · Running");
  await app.waitFor("id:chat-worker-message-input");
  await app.type("id:chat-worker-message-input", "note");
  await escape(app);
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  await app.wait(150);
  expect(stopCalls(calls)).toEqual([]);
});

test("another page: the field is gone with the chat", async () => {
  const { app, calls } = await openRunning();
  await app.press("label:Contacts");
  await app.waitFor("id:contacts-page");
  await escape(app);
  await app.wait(150);
  expect(stopCalls(calls)).toEqual([]);
});

/* ---------- what Escape is for first ---------- */

test("suggestions: Escape closes them, the next one stops", async () => {
  const { app, rt } = await openRunning({
    api: { "GET /commands": { body: { items: [{ value: "/help", title: "/help", description: "Show available runtime commands." }] } } },
  });
  await app.type(INPUT, "/");
  await app.waitFor("id:chat-composer-suggestions");
  await escape(app);
  await app.waitFor("id:chat-composer-suggestions", { state: "gone" });
  expect(rt.stops).toEqual([]);
  expect(app.value(INPUT)).toBe("/");
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  expect(app.value(INPUT)).toBe("/");
});

test("the add menu: Escape closes it, and the focus back in the field, a fresh one stops", async () => {
  const { app, rt } = await openRunning();
  await app.press("id:chat-composer-add");
  await app.waitFor("id:chat-composer-add-list");
  await app.keyboard.press("ctrl+i");
  await app.wait(50);
  await escape(app);
  await app.waitFor("id:chat-composer-add-list", { state: "gone" });
  await app.wait(100);
  expect(rt.stops).toEqual([]);
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

test("the model picker: Escape closes it, a fresh one stops", async () => {
  const { app, rt } = await openRunning({
    api: {
      "GET /proxy:/llm/profiles": {
        body: { default: { model: "gpt-5.2" }, items: [{ name: "fast", provider: "openai", model: "gpt-5.2-mini" }] },
      },
    },
  });
  await app.waitFor("id:chat-composer-profile");
  await app.press("id:chat-composer-profile");
  await app.waitFor("id:chat-composer-profile-list");
  await escape(app);
  await app.waitFor("id:chat-composer-profile-list", { state: "gone" });
  await app.wait(100);
  expect(rt.stops).toEqual([]);
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

test("a panel beside the conversation: Escape closes it from the field, the next one stops", async () => {
  const worker = { activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "running", args: { cmd: "du -sh" } }], workers: [] } };
  const rt = runtime({ "topic-1": [task("t1", { result: worker })] });
  const { app } = await openChat(rt);
  await app.waitFor("id:chat-status-details");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await focus(app);
  await escape(app);
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  expect(rt.stops).toEqual([]);
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

test("a panel on a phone layout has no Escape of its own, and Escape still does not stop under it", async () => {
  const worker = { activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "running", args: { cmd: "du -sh" } }], workers: [] } };
  const rt = runtime({ "topic-1": [task("t1", { result: worker })] });
  const { app } = await openChat(rt, { runtime: "desktop", width: 520, height: 900 });
  await app.waitFor("id:chat-status-details");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await focus(app);
  await escape(app);
  await app.wait(150);
  expect(rt.stops).toEqual([]);
});

test("a dialog over the conversation: Escape is the dialog's, also as the focus comes back", async () => {
  const { app, rt } = await openRunning();
  await app.press("id:chat-composer-add");
  await app.waitFor("id:chat-composer-add-option-chat-composer-add-workspace");
  await app.press("id:chat-composer-add-option-chat-composer-add-workspace");
  await app.waitFor("id:workspace-dir-picker");
  await escape(app);
  await app.wait(300);
  expect(rt.stops).toEqual([]);
});

test("a dragged topic: Escape drops it and stops nothing", async () => {
  const { app, rt } = await openRunning({ kv: { "mistermorph.chat.topicSidebarView": "tags" } });
  await app.dragAndHold("id:chat-topic-row-topic-2", { x: 0, y: 80 });
  await app.keyboard.press("ctrl+i");
  await app.wait(50);
  await escape(app);
  await app.wait(100);
  expect(rt.stops).toEqual([]);
});

test("the workspace sheet of a narrow window: Escape is the sheet's", async () => {
  const { app, rt } = await openRunning({ runtime: "desktop", width: 520, height: 900 });
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  // The focus put back in the field under the sheet.
  await app.keyboard.press("ctrl+i");
  await app.wait(50);
  await escape(app);
  await app.wait(400);
  expect(rt.stops).toEqual([]);
});

test("editing a sent message: Escape leaves the edit (started elsewhere, a task may run)", async () => {
  const rt = runtime({ "topic-1": [ended("t0", "done")] });
  const { app } = await openChat(rt);
  await app.waitFor("text:answer t0");
  await app.press("id:chat-edit");
  await app.waitFor("id:chat-composer-edit-quote");
  // Another device starts a task: the history's refresh has it.
  rt.tasks["topic-1"].push(task("t1"));
  await app.host.send("morph.visibility", { visible: false, focused: false });
  await app.host.send("morph.visibility", { visible: true, focused: true });
  await app.waitFor("id:chat-composer-beam", { timeout: 8000 });
  await focus(app);
  await escape(app);
  await app.waitFor("id:chat-composer-edit-quote", { state: "gone" });
  expect(rt.stops).toEqual([]);
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

test("the press that ends what had Escape finds no stop, however the state and the focus change within it", async () => {
  const [focused, held, popup, editing] = [signal(true), signal(false), signal(false), signal(false)];
  const on = signal<{ endpointRef: string; taskID: string } | null>({ endpointRef: "e", taskID: "t1" });
  const ran: string[] = [];
  const stop = { target: () => on(), run: (target: { taskID: string }) => void ran.push(target.taskID) };
  const press = () => untracked(() => shortcutProvider(STOP_TASK))?.run();
  const go = signal(true);
  effect(() => {
    if (!go()) return;
    untracked(() => {
      holdEscape(() => held());
      trackPopup(() => popup());
    });
    provideComposerStop({ stop: () => stop, free: () => focused(), editing: () => editing() });
  });
  await sleep(20);
  press();
  expect(ran).toEqual(["t1"]);
  for (const [name, take, give] of [
    ["a layer", () => held.set(true), () => held.set(false)],
    ["a popup", () => popup.set(true), () => popup.set(false)],
    ["an edit", () => editing.set(true), () => editing.set(false)],
    ["the focus elsewhere", () => focused.set(false), () => focused.set(true)],
  ] as const) {
    take();
    press();
    // Ended, and the focus back, within the press: still nothing of it.
    give();
    press();
    expect([name, ...ran]).toEqual([name, "t1"]);
    await sleep(20);
    press();
    expect([name, ...ran]).toEqual([name, "t1", "t1"]);
    ran.pop();
  }
  // A press matched for one task never stops the next.
  const matched = untracked(() => shortcutProvider(STOP_TASK))!;
  on.set({ endpointRef: "e", taskID: "t2" });
  matched.run();
  expect(ran).toEqual(["t1"]);
  on.set(null);
  expect(untracked(() => shortcutProvider(STOP_TASK))).toBe(null);
  go.set(false);
});

/* ---------- which presses ---------- */

test("an input method composing has Escape; the draft stays; a fresh Escape then stops", async () => {
  const { app, rt } = await openRunning();
  await app.type(INPUT, "x");
  await app.compose(INPUT, "ni");
  await escape(app);
  await app.wait(50);
  expect(rt.stops).toEqual([]);
  await app.compose(INPUT, "nihao");
  await escape(app);
  await app.wait(50);
  expect(rt.stops).toEqual([]);
  await app.compose(INPUT, "");
  expect(app.value(INPUT)).toBe("x");
  await app.wait(50);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

test("modifiers with Escape stop nothing", async () => {
  const { app, rt } = await openRunning();
  await app.type(INPUT, "x");
  for (const keys of ["shift+escape", "ctrl+escape", "alt+escape", "meta+escape", "ctrl+shift+escape"]) await app.keyboard.press(keys);
  await app.wait(100);
  expect(rt.stops).toEqual([]);
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

test("a key that is already someone else's does nothing; the next press does", async () => {
  const { app, rt } = await openRunning({ clock: true });
  await app.clock!.runFor(100);
  await app.host.send("morph.key.taken", {});
  await escape(app);
  await app.clock!.runFor(100);
  expect(rt.stops).toEqual([]);
  await escape(app);
  await app.clock!.runFor(100);
  expect(rt.stops).toEqual(["t1"]);
});

test("host.js tells of a prevented key and one an input method took, and of no other", () => {
  const events: string[] = [];
  const listeners: Record<string, (event: any) => void> = {};
  const stop = watchTakenKeys({ hostEvent: (name: string) => void events.push(name) } as any, {
    addEventListener: (type: string, listener: any) => void (listeners[type] = listener),
    removeEventListener: (type: string) => void delete listeners[type],
  } as any);
  listeners.keydown({ key: "Escape", keyCode: 27, defaultPrevented: false });
  listeners.keydown({ key: "a", keyCode: 65, defaultPrevented: false });
  expect(events).toEqual([]);
  listeners.keydown({ key: "Escape", keyCode: 27, defaultPrevented: true });
  listeners.keydown({ key: "Escape", keyCode: 229, defaultPrevented: false });
  expect(events).toEqual(["morph.key.taken", "morph.key.taken"]);
  stop();
  expect(Object.keys(listeners)).toEqual([]);
});

/* ---------- one request at a time ---------- */

test("presses in a row ask once while the request is unresolved, and no more while the task winds down", async () => {
  const { app, rt } = await openRunning({}, () => ({ delay: 7000, body: { status: "stopping", found: true } }));
  for (let i = 0; i < 4; i += 1) await escape(app);
  expect(rt.stops).toEqual(["t1"]);
  // Left and come back to: still under way.
  await app.press("text:Topic topic-2");
  await app.waitFor("text:ask t2");
  await app.press("text:Topic topic-1");
  await app.waitFor("text:ask t1");
  await focus(app);
  await escape(app);
  expect(rt.stops).toEqual(["t1"]);
  await app.wait(7500);
  // Taken by the runtime and still running: it is stopping.
  await focus(app);
  await escape(app);
  expect(rt.stops).toEqual(["t1"]);
});

test("another control's stop of the same task is not asked again", async () => {
  expect(claimStop(taskStopKey("e", "t"))).toBe(true);
  expect(claimStop(taskStopKey("e", "t"))).toBe(false);
  expect(claimStop(taskStopKey("e2", "t"))).toBe(true);
  expect(claimStop(todoStopKey("e", "t", "r1"))).toBe(true);
  expect(claimStop(todoStopKey("e", "t", "r1"))).toBe(false);
  expect(claimStop(todoStopKey("e", "t", "r2"))).toBe(true);
  releaseStop(taskStopKey("e", "t"));
  expect(claimStop(taskStopKey("e", "t"))).toBe(true);
});

test("a failed stop says so, changes nothing, and can be asked again", async () => {
  let fail = true;
  const { app, rt } = await openRunning({}, () => (fail ? { status: 503, body: { error: "stop is unavailable" } } : null));
  await app.type(INPUT, "kept");
  await escape(app);
  await app.waitFor("text:/stop is unavailable/");
  expect(rt.stops).toEqual(["t1"]);
  expect(app.value(INPUT)).toBe("kept");
  expect(app.shows("id:chat-composer-beam")).toBe(true);
  fail = false;
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 2);
  await app.waitFor("id:chat-composer-beam", { state: "gone" });
});

test("a task that ended just before: the runtime finds no run, its successor is not stopped by that press", async () => {
  const rt = runtime({ "topic-1": [task("t1")] }, (id) => {
    if (id !== "t1") return null;
    // It ended as the key was pressed, and another task is running now.
    rt.set("t1", { status: "done", finished_at: NOW, result: { final: { output: "just done" } } });
    rt.tasks["topic-1"].push(task("t2"));
    return { delay: 1500, body: { status: "not_found", found: false } };
  });
  const { app } = await openChat(rt);
  await app.waitFor("id:chat-composer-beam");
  await focus(app);
  await escape(app);
  await app.waitFor("text:just done", { timeout: 8000 });
  await app.waitFor("text:ask t2", { timeout: 8000 });
  expect(rt.stops).toEqual(["t1"]);
  // A fresh press is for the one that runs now.
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 2);
  expect(rt.stops).toEqual(["t1", "t2"]);
});

test("leaving during the request retargets nothing, and its failure is not told elsewhere", async () => {
  const { app, rt } = await openRunning({}, (id) => (id === "t1" ? { delay: 2500, status: 503, body: { error: "stop is unavailable" } } : null));
  await escape(app);
  await app.press("text:Topic topic-2");
  await app.waitFor("text:ask t2");
  await app.wait(3000);
  expect(rt.stops).toEqual(["t1"]);
  expect(app.shows("text:/stop is unavailable/")).toBe(false);
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 2);
  expect(rt.stops).toEqual(["t1", "t2"]);
});

/* ---------- where shortcuts are on ---------- */

test("a browser's phone layout: off; wide again: on, without a reload", async () => {
  const { app, rt } = await openRunning({ width: 1200 });
  await app.setViewport(700, 800);
  await app.waitFor(INPUT);
  await focus(app);
  await escape(app);
  await app.wait(100);
  expect(rt.stops).toEqual([]);
  await app.setViewport(1200, 800);
  await app.waitFor(INPUT);
  await focus(app);
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

test("the desktop app: on in a narrow window too", async () => {
  const { app, rt } = await openRunning({ runtime: "desktop", width: 520, height: 900 });
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
});

for (const keyboard of ["disconnected", "unknown"] as const) {
  test(`the Android app, keyboard ${keyboard}: off, and on once one is connected`, async () => {
    const { app, rt } = await openRunning({ platform: "android", keyboard, width: 400, height: 800 });
    await escape(app);
    await app.wait(100);
    expect(rt.stops).toEqual([]);
    await app.host.send("morph.keyboard.changed", { physical: "connected" });
    await app.waitFor(INPUT);
    await focus(app);
    await escape(app);
    await app.waitUntil(() => rt.stops.length === 1);
  });
}

test("the Android app with a keyboard: on, and off as it is taken away", async () => {
  const { app, rt } = await openRunning({ platform: "android", keyboard: "connected", width: 400, height: 800 }, () => ({ body: { found: false } }));
  await escape(app);
  await app.waitUntil(() => rt.stops.length === 1);
  await app.host.send("morph.keyboard.changed", { physical: "disconnected" });
  await focus(app);
  await escape(app);
  await app.wait(100);
  expect(rt.stops.length).toBe(1);
});

/* ---------- the user's keys ---------- */

test("changed keys stop instead of Escape, also while a panel is open", async () => {
  const worker = { activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "running", args: { cmd: "du -sh" } }], workers: [] } };
  const rt = runtime({ "topic-1": [task("t1", { result: worker })] });
  const { app } = await openChat(rt, { kv: { [WEB_KEY]: JSON.stringify({ version: 1, bindings: { "chat.stopTask": "ctrl+." } }) } });
  await app.waitFor("id:chat-status-details");
  await focus(app);
  await escape(app);
  await app.wait(100);
  expect(rt.stops).toEqual([]);
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await focus(app);
  await app.keyboard.press("ctrl+.");
  await app.waitUntil(() => rt.stops.length === 1);
  expect(app.shows("id:chat-detail-panel")).toBe(true);
});

test("removed keys: nothing stops; another action's changed keys still act", async () => {
  const { app, rt } = await openRunning({ kv: { [WEB_KEY]: JSON.stringify({ version: 1, bindings: { "chat.stopTask": "", "chat.newTopic": "ctrl+shift+u" } }) } });
  await escape(app);
  await app.wait(100);
  expect(rt.stops).toEqual([]);
  await app.keyboard.press("ctrl+shift+u");
  await app.waitFor("id:chat-placeholder");
});

test("Settings lists it, records and refuses keys for it, and Escape there cancels the recording", async () => {
  const { app } = await openConsole({ location: "/e/default/settings/shortcuts" });
  await app.waitFor("id:settings-shortcuts");
  const keys = (text: string) => app.shows(`id:shortcut-keys-chat-stopTask >> text:${text}`);
  expect(app.shows("id:shortcut-row-chat-stopTask >> text:Stop the running task")).toBe(true);
  expect(keys("Esc") || keys("Escape")).toBe(true);
  expect(app.shows("id:shortcut-row-chat-stopTask >> text:Default")).toBe(true);
  expect(app.shows("id:shortcut-note-chat-stopTask")).toBe(true);
  // Recording: Escape cancels, it is not recorded.
  await app.press("id:shortcut-change-chat-stopTask");
  await app.waitFor("id:shortcut-recording-chat-stopTask");
  await escape(app);
  await app.waitFor("id:shortcut-recording-chat-stopTask", { state: "gone" });
  expect(app.shows("id:shortcut-row-chat-stopTask >> text:Default")).toBe(true);
  // Keys the field types or edits with are refused; another action's are asked about.
  await app.press("id:shortcut-change-chat-stopTask");
  for (const refused of ["x", "alt+x", "ctrl+backspace"]) {
    await app.keyboard.press(refused);
    await app.waitFor("id:shortcut-row-chat-stopTask >> text:/the message field uses it/");
  }
  await app.keyboard.press("ctrl+k");
  await app.waitFor("id:shortcut-conflict-chat-stopTask");
  await app.press("id:shortcut-reassign-chat-stopTask");
  await app.waitUntil(() => keys("Ctrl+K"));
  expect(app.shows("id:shortcut-row-chat-searchTopics >> text:No shortcut")).toBe(true);
  // Its own default back, and the other's.
  await app.press("id:shortcut-reset-chat-stopTask");
  await app.waitUntil(() => app.shows("id:shortcut-row-chat-stopTask >> text:Default"));
  await app.press("id:shortcut-reset-chat-searchTopics");
  await app.waitUntil(() => app.shows("id:shortcut-keys-chat-searchTopics >> text:Ctrl+K"));
  // Removed, and restored with everything.
  await app.press("id:shortcut-clear-chat-stopTask");
  await app.waitUntil(() => app.shows("id:shortcut-row-chat-stopTask >> text:No shortcut"));
  await app.press("id:shortcut-reset-chat-stopTask");
  await app.waitUntil(() => app.shows("id:shortcut-row-chat-stopTask >> text:Default"));
  // Escape stays refused for everything else.
  await app.press("id:shortcut-change-chat-newTopic");
  await app.waitFor("id:shortcut-recording-chat-newTopic");
  await escape(app);
  await app.waitFor("id:shortcut-recording-chat-newTopic", { state: "gone" });
});
