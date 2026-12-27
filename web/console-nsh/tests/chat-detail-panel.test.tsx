// The temporary detail panel, in the frame's workbench (docked under the window) on wide windows: a
// reply's plan, progress, reasoning and workers open there (never inside the conversation), one at a
// time, beside the topic and workspace panel; the workbench opens at half its room and its edge
// resizes it; on phones the right sheet. Close, Escape and Back dismiss it; another conversation
// closes it; and what still streams keeps growing in it. Progress and a coder's output never repeat
// the message the reply answers at their top; the conversation keeps it.
import { batch, effect, signal, untracked } from "nsh";
import { expect, open, test, type App } from "nsh/test";
import {
  activityDetailSheetKey,
  availableReplyDetailKinds,
  createFocusReturn,
  firstReplyDetailKind,
} from "../components/chat/activityDetail";
import { compactionSpans } from "../components/chat/ChatCompactionDetail";
import { localEndpoint, openConsole, type ApiRequest } from "./harness";
import { clampWorkbenchShare, workbenchHeight } from "../components/frame/Workbench";

const NOW = new Date().toISOString();
const TOPICS = {
  body: {
    items: [
      { id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW },
      { id: "topic-2", title: "Docs", created_at: NOW, updated_at: NOW },
    ],
  },
};
const CHAT = "/e/default/chat/topic-1";
const PANEL_OPEN = { mistermorph_console_workspace_sidebar_open_v1: "true" };
const NO_WORKSPACE = { body: { workspace: { workspace_dir: "", source: "none" } } };

function task(id: string, extra: Record<string, unknown>) {
  return { id, task: "Clean the disk", topic_id: "topic-1", created_at: NOW, started_at: NOW, ...extra };
}

function listOf(...items: unknown[]) {
  return (request: ApiRequest) => (request.uri?.includes("topic_id=topic-1") ? { body: { items } } : { body: { items: [] } });
}

const DONE = task("t1", {
  status: "done",
  finished_at: NOW,
  result: {
    final: { output: "All **done**." },
    reasoning: "First I looked at the biggest folders.",
    plan: { steps: [{ step: "Look around", status: "completed" }, { step: "Clean up", status: "completed" }] },
    activity: {
      history: [{ id: "a1", kind: "tool", name: "bash", status: "done", args: { cmd: "du -sh" } }],
      workers: [
        { id: "w1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "coder", status: "done", output: "compiled 3 files" },
        { id: "w2", name: "Noether", name_index: 4, profile_image_index: 1, kind: "subagent", status: "done", result: "found 2 caches" },
      ],
    },
  },
});

const API = {
  "GET /proxy:/topics": TOPICS,
  "GET /proxy:/tasks": listOf(DONE),
  "GET /proxy:/topic/topic-1/metadata": NO_WORKSPACE,
  "GET /proxy:/topic/topic-2/metadata": NO_WORKSPACE,
};

/** What the detail panel shows, inside the panel (not the conversation). */
function inPanel(app: App, text: string) {
  return app.shows(`id:chat-detail-panel >> text:${text}`);
}

function inConversation(app: App, text: string) {
  return app.shows(`id:chat-item-agent >> text:${text}`);
}

/** The panel's head names the message the reply answers. */
function hasContext(app: App) {
  return app.shows("id:chat-detail-context");
}

/** The user's message is still in the conversation. */
function userMessageShown(app: App) {
  return app.shows("id:chat-item-user >> text:Clean the disk");
}

async function openChat(options: { kv?: Record<string, string>; api?: Record<string, unknown> } = {}) {
  const { app, calls } = await openConsole({ location: CHAT, kv: options.kv, api: { ...API, ...(options.api || {}) } });
  await app.waitFor("id:chat-status-card");
  return { app, calls };
}

test("DETAILS opens progress, reasoning and plan via header tabs, and workers open independently", async () => {
  const { app } = await openChat();
  expect(app.shows("id:chat-detail-panel")).toBe(false);
  // Only the consolidated DETAILS trigger shows on the reply footer; the four old columns are gone.
  expect(app.shows("id:chat-status-details")).toBe(true);
  expect(app.shows("id:chat-status-plan")).toBe(false);
  expect(app.shows("id:chat-status-activity")).toBe(false);
  expect(app.shows("id:chat-status-processes")).toBe(false);
  expect(app.shows("id:chat-status-reasoning")).toBe(false);
  // No trailing step count on the reply footer.
  expect(app.shows("id:chat-status-details >> text:2/2")).toBe(false);

  // DETAILS opens on the first available section in priority order (Progress → Reasoning → Processes → Plan).
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-activity");
  expect(app.count("id:chat-detail-panel")).toBe(1);
  expect(app.shows("id:chat-detail-tabs")).toBe(true);
  expect(app.shows("id:chat-detail-tab-activity")).toBe(true);
  expect(app.shows("id:chat-detail-tab-reasoning")).toBe(true);
  expect(app.shows("id:chat-detail-tab-plan")).toBe(true);
  // No live processes for this reply: Processes tab is omitted.
  expect(app.shows("id:chat-detail-tab-processes")).toBe(false);
  // Plan tab carries its done/total count.
  expect(app.shows("id:chat-detail-tab-plan >> text:2/2")).toBe(true);
  expect(inPanel(app, "du -sh")).toBe(true);
  expect(inConversation(app, "du -sh")).toBe(false);
  expect(app.shows("id:chat-detail-panel >> id:chat-detail-close")).toBe(true);
  expect(hasContext(app)).toBe(false);
  expect(inPanel(app, "Clean the disk")).toBe(false);
  expect(userMessageShown(app)).toBe(true);

  // Switch to Reasoning tab in the Workbench header.
  await app.press("id:chat-detail-tab-reasoning");
  await app.waitFor("id:chat-detail-reasoning");
  expect(inPanel(app, "First I looked at the biggest folders.")).toBe(true);
  expect(inConversation(app, "First I looked at the biggest folders.")).toBe(false);
  expect(hasContext(app)).toBe(false);
  expect(inPanel(app, "Clean the disk")).toBe(false);

  // Switch to Plan tab: no context line above reply detail tabs so switching never shifts vertically.
  await app.press("id:chat-detail-tab-plan");
  await app.waitFor("id:chat-detail-plan");
  expect(app.count("id:chat-detail-panel")).toBe(1);
  expect(inPanel(app, "Look around")).toBe(true);
  expect(inConversation(app, "Look around")).toBe(false);
  expect(inPanel(app, "Plan")).toBe(true);
  expect(inPanel(app, "2/2")).toBe(true);
  expect(hasContext(app)).toBe(false);
  expect(inPanel(app, "Clean the disk")).toBe(false);

  // A coder's output: its name, profile image, output and close, without tabs or context.
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-detail-worker");
  expect(app.shows("id:chat-detail-tabs")).toBe(false);
  expect(inPanel(app, "Curie")).toBe(true);
  expect(inPanel(app, "compiled 3 files")).toBe(true);
  expect(inConversation(app, "compiled 3 files")).toBe(false);
  expect(app.shows("id:chat-detail-panel >> id:chat-detail-close")).toBe(true);
  expect(hasContext(app)).toBe(false);
  expect(inPanel(app, "Clean the disk")).toBe(false);
  expect(userMessageShown(app)).toBe(true);

  // Pressing DETAILS while a worker of the same reply is open opens the first reply detail tab.
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-activity");
  expect(app.shows("id:chat-detail-tabs")).toBe(true);

  // A subagent keeps its context line.
  await app.press("label:Noether · Subagent · Done");
  await app.waitUntil(() => inPanel(app, "Noether"));
  expect(app.shows("id:chat-detail-tabs")).toBe(false);
  expect(inPanel(app, "found 2 caches")).toBe(true);
  expect(inPanel(app, "compiled 3 files")).toBe(false);
  expect(hasContext(app)).toBe(true);
  expect(inPanel(app, "Clean the disk")).toBe(true);
  // Switching never adds a panel.
  expect(app.count("id:chat-detail-panel")).toBe(1);
  // The reply keeps its own actions.
  await app.press("id:chat-item-agent >> label:Copy");
  expect(app.clipboard()).toBe("All **done**.");
});

test("DETAILS toggles closed from any active reply detail tab, and close button / Escape dismiss", async () => {
  const { app } = await openChat();
  // Open on Progress (first available), switch to Plan, then press DETAILS again -> closes.
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-activity");
  await app.press("id:chat-detail-tab-plan");
  await app.waitFor("id:chat-detail-plan");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });

  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await app.press("id:chat-detail-close");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });

  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-detail-panel");
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  // The conversation is still there, its reply and DETAILS trigger untouched.
  expect(app.shows("text:All done.")).toBe(true);
  expect(app.shows("id:chat-status-details")).toBe(true);
});

test("while a dialog is over the page, Escape is not the panel's", async () => {
  const { app } = await openChat();
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  for (let i = 0; i < 5; i += 1) await app.press("id:chat-history-status");
  await app.waitFor("RAW JSON");
  // Escape is the dialog's: it closes, and the panel stays. (Headless, Escape reaches nsh's
  // dialog since nsh 0.5.1.)
  await app.keyboard.press("escape");
  await app.waitFor("RAW JSON", { state: "gone" });
  expect(app.shows("id:chat-detail-panel")).toBe(true);
  // The dialog closed, Escape closes the panel again.
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
});

// Escape is the topmost popup's: a menu or dialog opened over the page, or the composer's
// suggestions, take it before the panel beside the conversation, whichever opened first.
test("Escape closes the agent bubble opened over the panel before the panel", async () => {
  const { app } = await openChat();
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("label:Overview");
  await app.keyboard.press("escape");
  await app.waitFor("id:agent-switcher-list", { state: "gone" });
  expect(app.shows("id:chat-detail-panel")).toBe(true);
});

test("Escape is the agent bubble's (with its filter), opened over the panel from outside the chat page", async () => {
  const agents = Array.from({ length: 8 }, (_, index) => ({
    endpoint_ref: `ep_${index}`,
    name: `Remote ${index}`,
    url: `https://agent-${index}.example.com`,
    connected: true,
    agent_name: `Agent ${index}`,
    mode: "console",
    can_submit: true,
    profile_image_url: "",
  }));
  const { app } = await openConsole({ location: CHAT, endpoints: [localEndpoint(), ...agents], api: API });
  await app.waitFor("id:chat-status-card");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await app.press("id:agent-switcher-trigger");
  await app.waitFor("id:agent-switcher-filter");
  await app.keyboard.press("escape");
  await app.waitFor("id:agent-switcher-list", { state: "gone" });
  expect(app.shows("id:chat-detail-panel")).toBe(true);
});

test("Escape closes the composer's suggestions shown before the panel opened, then the panel", async () => {
  const { app } = await openChat({
    api: { "GET /commands": { body: { items: [{ value: "/alpha", title: "/alpha", description: "First" }] } } },
  });
  await app.type("id:chat-composer-input", "/");
  await app.waitFor("id:chat-composer-suggestions");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  expect(app.shows("id:chat-composer-suggestions")).toBe(true);
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-composer-suggestions", { state: "gone" });
  expect(app.shows("id:chat-detail-panel")).toBe(true);
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  expect(app.value("id:chat-composer-input")).toBe("/");
});

test("a path in the composer shows no suggestions, so the first Escape closes the panel", async () => {
  const { app } = await openChat({
    api: { "GET /commands": { body: { items: [{ value: "/alpha", title: "/alpha", description: "First" }] } } },
  });
  await app.type("id:chat-composer-input", "/home/x/y");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  expect(app.shows("id:chat-composer-suggestions")).toBe(false);
  await app.press("id:chat-composer-input");
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  expect(app.value("id:chat-composer-input")).toBe("/home/x/y");
});

// The entry that opened the panel takes the keyboard focus back as it closes (its `focus` effect,
// ChatStatusCard's Column, ChatWorkerRoster's chip). Headless steps cannot tell which view has the
// keyboard focus, nor press a focused button from the keyboard: the request is checked as those
// effects see it, in the same batch as the panel's close, as a key press runs.
test("the focus-return request is seen by the entries as the panel closes, then cleared", async () => {
  const focusReturn = createFocusReturn();
  const panelOpen = signal(true);
  const seen: string[] = [];
  effect(() => {
    const key = focusReturn.key();
    if (key) untracked(() => seen.push(key));
  });
  batch(() => {
    panelOpen.set(false);
    focusReturn.request("item-1\u0000plan");
  });
  expect(seen).toEqual(["item-1\u0000plan"]);
  expect(untracked(focusReturn.key)).toBe("item-1\u0000plan");
  await new Promise((resolve) => setTimeout(resolve, 10));
  // Cleared once settled: an entry drawn later does not take the focus.
  expect(untracked(focusReturn.key)).toBe("");

  // A second close soon after takes the request over; the first one's clearing leaves it alone.
  focusReturn.request("item-1\u0000plan");
  focusReturn.request("item-1\u0000worker\u0000w1");
  expect(seen.at(-1)).toBe("item-1\u0000worker\u0000w1");
  await new Promise((resolve) => setTimeout(resolve, 10));
  expect(untracked(focusReturn.key)).toBe("");
  focusReturn.dispose();
});

test("closing the panel leaves the focus in the composer that had it", async () => {
  const { app } = await openChat();
  await app.type("id:chat-composer-input", "half");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await app.keyboard.press("escape");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  // Typing goes on in the field, after its text.
  await app.keyboard.press("shift+1");
  await app.waitUntil(() => app.value("id:chat-composer-input") === "half!");
});

test("on a wide window the details open in the frame's workbench, beside the workspace panel", async () => {
  const { app } = await openChat({ kv: PANEL_OPEN });
  await app.waitFor("id:chat-workspace-panel");
  // The workbench is the frame's, docked under the window (not inside the chat page); the
  // workspace panel stays at the right.
  await app.press("id:chat-status-details");
  await app.waitFor("id:workbench >> id:chat-detail-panel");
  expect(app.shows("id:chat-page >> id:workbench")).toBe(false);
  expect(app.shows("id:chat-workspace-panel")).toBe(true);
  expect(app.shows("id:chat-right-panel >> id:chat-detail-panel")).toBe(false);
  // The workspace toggle closes the workspace panel only; the sheet stays.
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel", { state: "gone" });
  expect(app.shows("id:workbench")).toBe(true);
  // A worker takes the sheet over; the toggle brings the workspace panel back beside it.
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-detail-panel >> text:compiled 3 files");
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  expect(app.count("id:chat-detail-panel")).toBe(1);
  // Closing the details leaves the workspace panel as it was.
  await app.press("id:chat-detail-close");
  await app.waitFor("id:workbench", { state: "gone" });
  expect(app.shows("id:chat-workspace-panel")).toBe(true);
});

test("the workbench's edge resizes it by drag, within its room, and the height is kept for next time", async () => {
  const KEY = "mistermorph_console_workbench_height_v1";
  // What has been kept: the last height written to the app's storage, as a share of the room.
  const kept = (app: App) => {
    const writes = app.host.calls().filter((call) => call.name === "morph.kv.set" && (call.data as any)?.key === KEY);
    return writes.length ? Number((writes.at(-1)!.data as any).value) : null;
  };
  const { app } = await openChat();
  await app.press("id:chat-status-details");
  await app.waitFor("id:workbench");
  expect(kept(app)).toBe(null);
  // Dragged up, it grows from half, and is kept once the drag ends.
  await app.drag("id:workbench-edge", { x: 0, y: -80 });
  await app.waitUntil(() => (kept(app) ?? 0) > 0.5);
  const grown = kept(app)!;
  // Dragged far down, it stops at its least; far up, short of the top.
  await app.drag("id:workbench-edge", { x: 0, y: 2000 });
  await app.waitUntil(() => (kept(app) ?? 1) < grown);
  expect(kept(app)!).toBeGreaterThanOrEqual(0.2);
  await app.drag("id:workbench-edge", { x: 0, y: -4000 });
  await app.waitUntil(() => (kept(app) ?? 0) > grown);
  expect(kept(app)!).toBeLessThanOrEqual(0.8);
});

test("the workbench's height: its share of the room, at least its head and a few lines, leaving the composer room", () => {
  expect(workbenchHeight(800, 0.5)).toBe(400);
  expect(workbenchHeight(800, 0.05)).toBe(140);
  expect(workbenchHeight(800, 0.95)).toBe(600);
  expect(workbenchHeight(500, 0.9)).toBe(300);
  // A short room keeps the sheet's least over the room above.
  expect(workbenchHeight(300, 0.5)).toBe(140);
  // On a phone the system's bottom inset inside the sheet adds to its least, never to its share.
  expect(workbenchHeight(800, 0.5, 34)).toBe(400);
  expect(workbenchHeight(800, 0.05, 34)).toBe(174);
  expect(workbenchHeight(300, 0.5, 48)).toBe(188);
  // What is kept stays between a fifth and four fifths; anything unreadable is half.
  expect(clampWorkbenchShare(0.05)).toBe(0.2);
  expect(clampWorkbenchShare(0.95)).toBe(0.8);
  expect(clampWorkbenchShare(Number("x"))).toBe(0.5);
});

test("reasoning is plain mono text as written, not rendered markdown", async () => {
  const MARKED = task("t1", { status: "done", finished_at: NOW, result: { final: { output: "ok" }, reasoning: "**Check** the `du` output first." } });
  const { app } = await openChat({ api: { "GET /proxy:/tasks": listOf(MARKED) } });
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-reasoning-text");
  // Single available section renders quietly without tab chrome.
  expect(app.shows("id:chat-detail-tabs")).toBe(false);
  expect(app.shows("id:chat-detail-title")).toBe(true);
  expect(inPanel(app, "Reasoning")).toBe(true);
  expect(app.texts()).toContain("**Check** the `du` output first.");
  expect(app.shows("id:chat-detail-panel >> id:chat-code-block")).toBe(false);
});

test("a worker's panel is its conversation: what the agent asked, the calls it made, what it answered", async () => {
  const TASK = "Find the two biggest cache folders under /var/cache and report their sizes.";
  const SPAWNED = task("t1", {
    status: "done",
    finished_at: NOW,
    result: {
      final: { output: "ok" },
      activity: {
        history: [
          {
            id: "a2",
            kind: "tool",
            name: "spawn",
            status: "done",
            args: { task: TASK, tools: ["bash", "read_file"], model_profile: "fast" },
            children: [{ id: "a2.1", kind: "tool", name: "bash", status: "done", args: { cmd: "du -sh /var/cache/*" } }],
          },
        ],
        workers: [{ id: "w2", name: "Noether", name_index: 4, profile_image_index: 1, kind: "subagent", status: "done", activity_id: "a2", result: "apt 1.2G, pip 800M" }],
      },
    },
  });
  const { app } = await openChat({ api: { "GET /proxy:/tasks": listOf(SPAWNED) } });
  await app.press("label:Noether · Subagent · Done");
  await app.waitFor("id:chat-worker-ask");
  // What the agent asked, whole, and the call's settings.
  expect(app.shows("id:chat-worker-ask >> text:/^Morph > Noether$/i")).toBe(true);
  expect(app.texts()).toContain(TASK);
  expect(app.shows("id:chat-worker-ask >> text:bash, read_file")).toBe(true);
  expect(app.shows("id:chat-worker-ask >> text:fast")).toBe(true);
  // The calls it made on its own: each one text, the call and its first value.
  expect(app.shows("id:chat-worker-calls >> text:bash du -sh /var/cache/*")).toBe(true);
  // What it answered.
  expect(app.shows("id:chat-worker-answer >> text:apt 1.2G, pip 800M")).toBe(true);
});

// Past the activity's old 240- and 8000-character caps, with the lines, Unicode and the whitespace
// around it as the agent sent them, and a last line no cut would keep.
const LONG_SPAWN_TASK = "\n  Собери отчёт 📊 по логам.\n" + "Проверь каждую строку — 每一行 ✓ ".repeat(320) + "\n  END-SPAWN-✅ \n";
const LONG_CODER_TASK = "\t修复解析器 🦀\n" + "Keep the tests green — Grün ✓ ".repeat(320) + "\nEND-CODER-🧪\n\n";

/** The worker panel shows `task` whole and exact: one text, every character. */
function showsTask(app: App, task: string) {
  return app.shows("id:chat-worker-task") && app.texts().includes(task);
}

test("a worker's panel shows the whole task the agent sent, exactly, live and restored", async () => {
  expect(LONG_SPAWN_TASK.length > 8000 && LONG_CODER_TASK.length > 8000).toBe(true);
  let status = "running";
  const workers = () => [
    { id: "w1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "coder", status, activity_id: "c1", task: LONG_CODER_TASK, output: "working" },
    { id: "w2", name: "Noether", name_index: 4, profile_image_index: 1, kind: "subagent", status, activity_id: "s1", task: LONG_SPAWN_TASK },
  ];
  const current = () =>
    task("t1", {
      status,
      ...(status === "done" ? { finished_at: NOW } : {}),
      result: {
        ...(status === "done" ? { final: { output: "ok" } } : {}),
        activity: {
          history: [
            { id: "c1", kind: "tool", name: "coder", status, args: { task: LONG_CODER_TASK, coder: "codex" } },
            // The spawn call scrolled out of the history once the task was done: its worker keeps the task.
            ...(status === "done" ? [] : [{ id: "s1", kind: "tool", name: "spawn", status, args: { task: LONG_SPAWN_TASK, tools: ["bash"] } }]),
          ],
          workers: workers(),
        },
      },
    });
  const { app } = await openChat({
    api: {
      "GET /proxy:/tasks": (request: ApiRequest) => listOf(current())(request),
      "GET /proxy:/tasks/t1": () => ({ body: current() }),
    },
  });
  // Live, while the workers run.
  await app.press("label:Curie · Coder · Running");
  await app.waitFor("id:chat-worker-task");
  expect(showsTask(app, LONG_CODER_TASK)).toBe(true);
  expect(app.shows("id:chat-worker-ask >> text:codex")).toBe(true);
  await app.press("label:Noether · Subagent · Running");
  await app.waitUntil(() => showsTask(app, LONG_SPAWN_TASK), { timeout: 8000 });
  expect(app.shows("id:chat-worker-ask >> text:bash")).toBe(true);
  await app.press("id:chat-detail-close");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  app.dispose();

  // Restored from the stored task, the spawn call gone from the history.
  status = "done";
  const restored = await openChat({ api: { "GET /proxy:/tasks": listOf(current()) } });
  await restored.app.press("label:Noether · Subagent · Done");
  await restored.app.waitFor("id:chat-worker-task");
  expect(showsTask(restored.app, LONG_SPAWN_TASK)).toBe(true);
  await restored.app.press("label:Curie · Coder · Done");
  await restored.app.waitUntil(() => showsTask(restored.app, LONG_CODER_TASK), { timeout: 8000 });
});

test("on a phone a worker's panel shows the whole task too", async () => {
  const DONE_CODER = task("t1", {
    status: "done",
    finished_at: NOW,
    result: {
      final: { output: "ok" },
      activity: {
        history: [{ id: "c1", kind: "tool", name: "coder", status: "done", args: { task: LONG_CODER_TASK, coder: "claude" } }],
        workers: [{ id: "w1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "coder", status: "done", activity_id: "c1", task: LONG_CODER_TASK, output: "done" }],
      },
    },
  });
  const { app } = await openConsole({ platform: "android", location: CHAT, api: { ...API, "GET /proxy:/tasks": listOf(DONE_CODER) } });
  await app.waitFor("id:chat-status-card");
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:workbench >> id:chat-worker-task");
  expect(showsTask(app, LONG_CODER_TASK)).toBe(true);
});

test("a worker asked nothing shows no task", async () => {
  const BLANK = task("t1", {
    status: "done",
    finished_at: NOW,
    result: {
      final: { output: "ok" },
      activity: {
        history: [{ id: "c1", kind: "tool", name: "coder", status: "done", args: { task: " \n\t ", coder: "codex" } }],
        workers: [
          { id: "w1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "coder", status: "done", activity_id: "c1", task: " \n\t ", output: "done" },
          { id: "w2", name: "Noether", name_index: 4, profile_image_index: 1, kind: "subagent", status: "done", activity_id: "gone", result: "found" },
        ],
      },
    },
  });
  const { app } = await openChat({ api: { "GET /proxy:/tasks": listOf(BLANK) } });
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-worker-ask");
  expect(app.shows("id:chat-worker-task")).toBe(false);
  expect(app.shows("id:chat-worker-ask >> text:codex")).toBe(true);
  // Its call gone and no task kept: no ask at all, the answer still shows.
  await app.press("label:Noether · Subagent · Done");
  await app.waitFor("id:chat-worker-answer >> text:found");
  expect(app.shows("id:chat-worker-ask")).toBe(false);
});

test("another topic or a new chat closes the panel", async () => {
  const { app } = await openChat();
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await app.press("id:chat-topic-topic-2");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("id:chat-status-card");
  // Nothing stays selected for the topic left before.
  expect(app.shows("id:chat-detail-panel")).toBe(false);

  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  await app.press("id:chat-topic-new");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
});

test("opening and closing the panel keeps the draft", async () => {
  const { app } = await openChat();
  await app.type("id:chat-composer-input", "half a thought");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  expect(app.value("id:chat-composer-input")).toBe("half a thought");
  await app.press("id:chat-detail-close");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  expect(app.value("id:chat-composer-input")).toBe("half a thought");
});

test("a running task's progress and a worker's output keep growing in the open panel", async () => {
  let polls = 0;
  const running = () => {
    polls += 1;
    const step = Math.min(polls, 4);
    const history = Array.from({ length: step }, (_, index) => ({ id: `a${index + 1}`, kind: "tool", name: "bash", status: index + 1 < step ? "done" : "running", args: { cmd: `step-${index + 1}` } }));
    return task("t1", {
      status: "running",
      result: {
        activity: {
          history,
          workers: [{ id: "w1", name: "Curie", name_index: 1, profile_image_index: 0, kind: "coder", status: "running", output: Array.from({ length: step }, (_, i) => `line ${i + 1}`).join("\n") }],
        },
      },
    });
  };
  const { app } = await openChat({
    api: {
      "GET /proxy:/tasks": (request: ApiRequest) => listOf(running())(request),
      "GET /proxy:/tasks/t1": () => ({ body: running() }),
    },
  });
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-activity");
  const before = polls;
  await app.waitUntil(() => polls > before + 1 && inPanel(app, `step-${Math.min(polls, 4)}`), { timeout: 8000 });
  await app.waitFor("id:chat-detail-panel >> text:step-4", { timeout: 8000 });
  // While it streams, nothing above the progress either.
  expect(hasContext(app)).toBe(false);

  await app.press("label:Curie · Coder · Running");
  await app.waitFor("id:chat-detail-worker");
  await app.waitUntil(() => app.texts().some((text) => text.includes("line 4")), { timeout: 8000 });
  expect(app.count("id:chat-detail-panel")).toBe(1);
  expect(hasContext(app)).toBe(false);
  expect(userMessageShown(app)).toBe(true);
});

test("on a phone the details slide up in the workbench at the bottom, and Back closes it to the conversation", async () => {
  const { app } = await openConsole({ platform: "android", location: CHAT, api: API });
  await app.waitFor("id:chat-status-card");
  await app.press("id:chat-status-details");
  await app.waitFor("id:workbench >> id:chat-detail-panel");
  // Its grab strip shows it can change height.
  expect(app.shows("id:workbench >> id:workbench-handle")).toBe(true);
  expect(app.shows("id:chat-detail-tabs")).toBe(true);
  expect(inPanel(app, "du -sh")).toBe(true);
  expect(hasContext(app)).toBe(false);
  expect(app.shows("id:chat-workspace-panel")).toBe(false);
  // Switch to Plan in the phone workbench tabs: still no context line.
  await app.press("id:chat-detail-tab-plan");
  await app.waitFor("id:chat-detail-plan");
  expect(inPanel(app, "Look around")).toBe(true);
  expect(hasContext(app)).toBe(false);
  expect(inPanel(app, "Clean the disk")).toBe(false);
  await app.press("id:chat-detail-close");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-detail-worker");
  expect(inPanel(app, "compiled 3 files")).toBe(true);
  expect(app.shows("id:chat-detail-panel >> id:chat-detail-close")).toBe(true);
  expect(hasContext(app)).toBe(false);
  expect(inPanel(app, "Clean the disk")).toBe(false);
  expect(userMessageShown(app)).toBe(true);
  await app.press("id:chat-detail-close");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  // Back closes the workbench, not the topic.
  await app.back();
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  expect(app.shows("id:chat-back")).toBe(true);
  // The close in its head does too.
  await app.press("label:Curie · Coder · Done");
  await app.waitFor("id:chat-detail-panel");
  await app.press("id:chat-detail-close");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
  // The workspace panel is still the right sheet, from the bar.
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  expect(app.shows("id:chat-detail-panel")).toBe(false);
});

// The workbench goes out with what it showed (chatController's workbenchDetail), and closing the
// details never brings up the workspace panel. Headless runs do not draw the slide, so this checks
// only that the workspace panel never shows on the way out; the exit's look is not checked here.
test("on a phone the closing workbench keeps the details, never showing the workspace panel", async () => {
  const { app } = await openConsole({ platform: "android", location: CHAT, api: API });
  await app.waitFor("id:chat-status-card");
  await app.press("id:chat-status-details");
  await app.waitFor("id:chat-detail-panel");
  let workspaceShown = false;
  const watch = setInterval(() => {
    if (app.shows("id:chat-workspace-panel")) workspaceShown = true;
  }, 5);
  try {
    await app.press("id:chat-detail-close");
    expect(app.shows("id:chat-workspace-panel")).toBe(false);
    await app.waitFor("id:chat-detail-panel", { state: "gone" });
    await app.wait(400);
  } finally {
    clearInterval(watch);
  }
  expect(workspaceShown).toBe(false);
  expect(app.shows("id:chat-workspace-panel")).toBe(false);
  // The workspace sheet still opens alone afterwards.
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  expect(app.shows("id:chat-detail-panel")).toBe(false);
});

/* ---------- the panel alone ---------- */

test("the open plan follows the reply as it changes, and says when there is nothing to show", async () => {
  // A desktop layout's width: the panel's Escape is an application shortcut (lib/shortcutPolicy.ts).
  const app = await open("./fixtures/activity-detail-app.tsx", { width: 1000, height: 700, platform: "linux", locale: "en-US" });
  await app.waitFor("id:chat-detail-plan");
  expect(inPanel(app, "Look around")).toBe(true);
  expect(inPanel(app, "0/1")).toBe(true);
  // A step added while it is open shows at once, with the count.
  await app.press("id:add-step");
  await app.waitFor("id:chat-detail-panel >> text:Step 2");
  expect(inPanel(app, "1/2")).toBe(true);
  // A selection with nothing behind it: a reply without reasoning, a worker it does not have.
  await app.press("id:show-reasoning");
  await app.waitFor("id:chat-detail-panel >> text:Nothing to show yet.");
  expect(inPanel(app, "Reasoning")).toBe(true);
  await app.press("id:show-missing-worker");
  await app.waitFor("id:chat-detail-panel >> text:No output yet.");
  // Progress with nothing yet: the empty note under the head, no message above it.
  await app.press("id:show-activity");
  await app.waitFor("id:chat-detail-empty");
  expect(inPanel(app, "Progress")).toBe(true);
  expect(hasContext(app)).toBe(false);
  // A coder that wrote nothing yet: likewise, and a subagent keeps the message.
  await app.press("id:show-coder");
  await app.waitFor("id:chat-detail-worker");
  expect(inPanel(app, "Curie")).toBe(true);
  expect(inPanel(app, "Running…")).toBe(true);
  expect(hasContext(app)).toBe(false);
  await app.press("id:show-subagent");
  await app.waitUntil(() => inPanel(app, "Noether"));
  expect(inPanel(app, "Clean the disk")).toBe(true);
  // A failed reply: still none for progress or the coder.
  await app.press("id:fail");
  await app.press("id:show-coder");
  await app.waitUntil(() => inPanel(app, "Curie") && !hasContext(app));
  await app.press("id:show-activity");
  await app.waitUntil(() => inPanel(app, "Progress"));
  expect(app.shows("id:chat-detail-empty")).toBe(true);
  expect(hasContext(app)).toBe(false);
  // The reply gone from the history: the panel stays, empty, and its close still works.
  await app.press("id:drop-reply");
  await app.waitFor("id:chat-detail-panel >> text:Nothing to show yet.");
  await app.press("id:chat-detail-close");
  await app.waitFor("text:closed 1");
  // Escape closes it beside the conversation.
  await app.keyboard.press("escape");
  await app.waitFor("text:closed 2");
});

test("availableReplyDetailKinds, firstReplyDetailKind and activityDetailSheetKey follow the contract", () => {
  const retryOnly = { activity: { history: [{ id: "r", kind: "retry", name: "retry" }] } };
  expect(availableReplyDetailKinds(null)).toEqual([]);
  expect(availableReplyDetailKinds({})).toEqual([]);
  expect(availableReplyDetailKinds(retryOnly)).toEqual([]);
  expect(availableReplyDetailKinds({ plan: { steps: [] }, reasoning: "   " })).toEqual([]);
  expect(firstReplyDetailKind({})).toBe(null);

  const all = {
    plan: { steps: [{ step: "One", status: "pending" }] },
    reasoning: "Thinking",
    activity: { history: [{ id: "a1", kind: "tool", name: "bash", status: "done" }] },
  };
  expect(availableReplyDetailKinds(all, { processesLive: true })).toEqual(["activity", "reasoning", "processes", "plan"]);
  expect(availableReplyDetailKinds(all, { processesLive: false })).toEqual(["activity", "reasoning", "plan"]);
  expect(availableReplyDetailKinds(all, { processesLive: true, showReasoning: false })).toEqual(["activity", "processes", "plan"]);
  expect(firstReplyDetailKind({ plan: all.plan, reasoning: all.reasoning }, { processesLive: true })).toBe("reasoning");
  expect(firstReplyDetailKind({ plan: all.plan }, { processesLive: true })).toBe("processes");
  expect(firstReplyDetailKind({ plan: all.plan })).toBe("plan");

  // All four reply detail kinds on the same reply share one sheet key; another reply or worker differs.
  const kActivity = activityDetailSheetKey({ itemID: "r1", kind: "activity" });
  expect(activityDetailSheetKey({ itemID: "r1", kind: "reasoning" })).toBe(kActivity);
  expect(activityDetailSheetKey({ itemID: "r1", kind: "processes" })).toBe(kActivity);
  expect(activityDetailSheetKey({ itemID: "r1", kind: "plan" })).toBe(kActivity);
  expect(activityDetailSheetKey({ itemID: "r2", kind: "activity" })).not.toBe(kActivity);
  expect(activityDetailSheetKey({ itemID: "r1", kind: "worker", workerID: "w1" })).not.toBe(kActivity);
  expect(activityDetailSheetKey({ itemID: "r1", kind: "worker", workerID: "w1" })).not.toBe(
    activityDetailSheetKey({ itemID: "r1", kind: "worker", workerID: "w2" }),
  );
  expect(activityDetailSheetKey(null)).toBe("");
});

test("DETAILS opens first available tab in priority order, and hides when reply has no detail sections", async () => {
  const planOnly = task("t1", {
    status: "done",
    finished_at: NOW,
    result: { final: { output: "Plan only." }, plan: { steps: [{ step: "First step", status: "completed" }, { step: "Second", status: "pending" }] } },
  });
  const reasonAndPlan = task("t2", {
    status: "done",
    finished_at: NOW,
    result: {
      final: { output: "Reason and plan." },
      reasoning: "Why we did this.",
      plan: { steps: [{ step: "Step A", status: "completed" }] },
    },
  });
  const emptyReply = task("t3", {
    status: "done",
    finished_at: NOW,
    result: { final: { output: "Plain reply." } },
  });
  const { app } = await openConsole({
    location: CHAT,
    api: { ...API, "GET /proxy:/tasks": listOf(planOnly, reasonAndPlan, emptyReply) },
  });
  await app.waitFor("text:Plain reply.");
  // Only the two replies with detail sections render chat-status-card / chat-status-details.
  expect(app.count("id:chat-status-card")).toBe(2);
  expect(app.count("id:chat-status-details")).toBe(2);

  // Plan-only reply: opens Plan directly as a single quiet title + figure (no tabs chrome).
  await app.press("id:chat-status-details >> nth=0");
  await app.waitFor("id:chat-detail-plan");
  expect(app.shows("id:chat-detail-tabs")).toBe(false);
  expect(app.shows("id:chat-detail-title")).toBe(true);
  expect(app.shows("id:chat-detail-figure")).toBe(true);
  expect(inPanel(app, "Plan")).toBe(true);
  expect(inPanel(app, "1/2")).toBe(true);

  // Reasoning + Plan reply: opens Reasoning first (priority: activity → reasoning → processes → plan), with 2 tabs.
  await app.press("id:chat-status-details >> nth=1");
  await app.waitFor("id:chat-detail-reasoning");
  expect(app.shows("id:chat-detail-tabs")).toBe(true);
  expect(app.shows("id:chat-detail-tab-reasoning")).toBe(true);
  expect(app.shows("id:chat-detail-tab-plan")).toBe(true);
  expect(app.shows("id:chat-detail-tab-plan >> text:1/1")).toBe(true);
  expect(app.shows("id:chat-detail-tab-activity")).toBe(false);
  expect(app.shows("id:chat-detail-tab-processes")).toBe(false);
});

test("single-section header upgrades smoothly to tabs in place, and tab switches do not remount the Workbench sheet", async () => {
  const app = await open("./fixtures/activity-detail-app.tsx", { width: 1000, height: 700, platform: "linux", locale: "en-US" });
  await app.press("id:toggle-workbench");
  await app.waitFor("id:workbench >> id:chat-detail-plan");
  // Initially only Plan exists: clean single title + figure, no tab chrome, mounted once.
  expect(app.shows("id:chat-detail-tabs")).toBe(false);
  expect(app.shows("id:chat-detail-title")).toBe(true);
  expect(app.shows("id:chat-detail-figure")).toBe(true);
  expect(inPanel(app, "Plan")).toBe(true);
  expect(inPanel(app, "0/1")).toBe(true);
  expect(app.shows("text:mounts:1")).toBe(true);

  // A second section (activity) arrives while open: upgrades in-place to tabs without remounting.
  await app.press("id:add-activity");
  await app.waitFor("id:chat-detail-tabs");
  expect(app.shows("id:chat-detail-title")).toBe(false);
  expect(app.shows("id:chat-detail-tab-activity")).toBe(true);
  expect(app.shows("id:chat-detail-tab-plan")).toBe(true);
  expect(app.shows("text:mounts:1")).toBe(true);

  // A third section (reasoning) arrives too; switching across tabs keeps the same sheet mount and Tabs strip.
  await app.press("id:add-reasoning");
  await app.waitFor("id:chat-detail-tab-reasoning");
  const initialStrip = app.texts().find((text) => text.startsWith("strip:")) ?? "";
  expect(initialStrip).not.toBe("strip:0");

  await app.press("id:chat-detail-tab-activity");
  await app.waitFor("id:chat-detail-activity");
  expect(app.shows("text:ls -la")).toBe(true);
  expect(app.shows("text:mounts:1")).toBe(true);
  expect(app.texts()).toContain(initialStrip);

  await app.press("id:chat-detail-tab-reasoning");
  await app.waitFor("id:chat-detail-reasoning");
  expect(app.shows("text:Thinking through the steps.")).toBe(true);
  expect(app.shows("text:mounts:1")).toBe(true);
  expect(app.texts()).toContain(initialStrip);

  await app.press("id:chat-detail-tab-plan");
  await app.waitFor("id:chat-detail-plan");
  expect(app.shows("text:mounts:1")).toBe(true);
  expect(app.texts()).toContain(initialStrip);

  // Switching to a worker or another reply changes the sheet key and remounts the Workbench content.
  await app.press("id:show-coder");
  await app.waitFor("id:chat-detail-worker");
  expect(app.shows("text:mounts:2")).toBe(true);

  await app.press("id:show-reply-2");
  await app.waitFor("id:chat-detail-activity");
  expect(app.shows("text:mounts:3")).toBe(true);
});

test("pressing a Context compacted notice opens its checkpoint Markdown in the detail panel and toggles it closed", async () => {
  expect(
    compactionSpans("Checked `read_file` on agent/engine.go at 89ce6c8c and https://docs.example.com/spec.")
      .filter((s) => s.kind !== "plain")
      .map((s) => `${s.kind}:${s.copyValue}`),
  ).toEqual(["code:read_file", "path:agent/engine.go", "id:89ce6c8c", "url:https://docs.example.com/spec"]);

  const compactWithCheckpoint = task("t_compact_1", {
    task: "/ctx compact",
    status: "done",
    finished_at: NOW,
    result: {
      final: { output: "Context compacted." },
      context_compaction: { messages_before: 18, messages_after: 4, revision: 2 },
      context_checkpoint: [
        "## Summary",
        "Folded 14 messages covering shell truncation in `agent/engine.go` at 89ce6c8c.",
        "",
        "## Constraints",
        "- Never commit docs/alma-research-report.md",
        "",
        "## Progress",
        "### Completed",
        "- Shipped compaction archives",
        "### In Progress",
        "- Polish detail panel",
        "",
        "## Compaction Archives",
        "Full verbatim pre-compaction transcripts are archived at:",
        "- workspace_dir/.mistermorph/compaction-archives/topic-1/0001-20261227T130000Z.md",
      ].join("\n"),
    },
  });
  const compactLegacy = task("t_compact_old", {
    task: "/ctx compact",
    status: "done",
    finished_at: NOW,
    result: { final: { output: "Context compacted." } },
  });
  const { app } = await openConsole({
    location: CHAT,
    api: { ...API, "GET /proxy:/tasks": listOf(compactLegacy, compactWithCheckpoint) },
  });
  await app.waitFor("id:chat-context-notice >> nth=1");
  expect(app.shows("id:chat-detail-panel")).toBe(false);

  // Legacy compaction row without context_checkpoint stays a plain non-pressable notice line; only the checkpoint-backed row is a button.
  expect(app.count("id:chat-context-notice")).toBe(2);
  expect(app.count("role:button[Context compacted.]")).toBe(1);

  // New compaction row opens the detail panel with IN CONTEXT vs ON DISK zones, stats, progress tags, and archive file row.
  await app.press("id:chat-context-notice >> nth=1");
  await app.waitFor("id:chat-detail-compaction");
  expect(app.shows("id:chat-detail-tabs")).toBe(false);
  expect(app.shows("id:chat-compaction-badge-in-context")).toBe(true);
  expect(app.shows("id:chat-compaction-badge-on-disk")).toBe(true);
  expect(app.shows("id:chat-compaction-archive-0")).toBe(true);
  expect(inPanel(app, "Compaction")).toBe(true);
  expect(inPanel(app, "18 → 4")).toBe(true);
  expect(inPanel(app, "18 → 4 msgs · rev #2")).toBe(true);
  expect(inPanel(app, "IN CONTEXT")).toBe(true);
  expect(inPanel(app, "ON DISK")).toBe(true);
  expect(inPanel(app, "workspace_dir/.mistermorph/compaction-archives/topic-1/0001-20261227T130000Z.md")).toBe(true);

  // Pressing the same notice line again closes the detail panel.
  await app.press("id:chat-context-notice >> nth=1");
  await app.waitFor("id:chat-detail-panel", { state: "gone" });
});
