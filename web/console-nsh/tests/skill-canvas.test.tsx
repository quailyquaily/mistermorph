// A skill's canvas: what of its page's messages is heard (lib/skillCanvas.ts), one opening of it
// from the page's first message to an action's task, the chat's panel that shows it and the
// Skills page's ways there.
import { expect, test } from "nsh/test";
import { openConsole } from "./harness";
import {
  CANVAS_MESSAGE_MAX,
  CANVAS_UI_STATE_MAX,
  canvasBase,
  canvasUIStateStore,
  normalizeCanvas,
  openCanvasSession,
  readCanvasMessage,
  type CanvasAction,
} from "../lib/skillCanvas";
import { canvasArgsText } from "../components/skills/SkillCanvasView";
import { splitArtifactSegments } from "../components/chat/ChatRichContent";
import { canvasActionArgs, canvasBlockSkill, canvasBlockSkills, parseCanvasActionMessage, skillReferences } from "../lib/skillCanvas";

const CANVAS = {
  id: "board",
  name: "Board",
  entry: "canvas/index.html",
  html: "<!doctype html><meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'\">\n<p>Board</p>",
  actions: [
    { name: "move_item", confirm: true, schema: { type: "object" } },
    { name: "refresh", confirm: false },
  ],
  state: { items: ["FT1"] },
  state_revision: "s1",
};
const ACTIONS: CanvasAction[] = normalizeCanvas(CANVAS).actions;

test("only the page's own messages are heard, and an action only by its declared name", () => {
  expect(readCanvasMessage('{"type":"ready"}', ACTIONS)).toEqual({ type: "ready" });
  expect(readCanvasMessage('{"type":"refresh"}', ACTIONS)).toEqual({ type: "refresh" });
  expect(readCanvasMessage('{"type":"ui_state","value":{"open":"FT1"}}', ACTIONS)).toEqual({ type: "ui_state", value: { open: "FT1" } });
  expect(readCanvasMessage('{"action":"move_item","args":{"id":"FT1","to":"stop"}}', ACTIONS)).toEqual({
    type: "action",
    action: "move_item",
    args: { id: "FT1", to: "stop" },
  });
  expect(readCanvasMessage('{"action":"refresh"}', ACTIONS)).toEqual({ type: "action", action: "refresh", args: {} });
  // Not declared, or only alike: refused, and said so to the page.
  for (const name of ["delete_all", "Move_Item", "move_item ", "__proto__", "constructor"]) {
    expect(readCanvasMessage(JSON.stringify({ action: name, args: {} }), ACTIONS)).toEqual({ type: "refused", action: name, code: "unknown_action" });
  }
  for (const args of ['"x"', "[1]", "7"]) {
    expect(readCanvasMessage(`{"action":"move_item","args":${args}}`, ACTIONS)).toEqual({ type: "refused", action: "move_item", code: "invalid_args" });
  }
  for (const data of ["", "ready", "{", "null", "[]", '"ready"', '{"type":"init"}', '{"type":"fetch","url":"/api/proxy"}', '{"action":7}', 7, null, undefined, { type: "ready" }]) {
    expect({ data, heard: readCanvasMessage(data, ACTIONS) }).toEqual({ data, heard: null });
  }
  expect(readCanvasMessage(JSON.stringify({ action: "refresh", args: { pad: "x".repeat(CANVAS_MESSAGE_MAX) } }), ACTIONS)).toBeNull();
});

function session(overrides: Record<string, unknown> = {}) {
  const posted: any[] = [];
  const sent: { action: string; args: unknown }[] = [];
  const asked: string[] = [];
  const kept: Record<string, string> = {};
  let state = { state: { items: ["FT1"] } as unknown, revision: "s1", problem: "" };
  const live = openCanvasSession({
    canvas: normalizeCanvas(CANVAS),
    uiState: canvasUIStateStore({ getItem: (key) => kept[key] ?? null, setItem: (key, value) => void (kept[key] = value) }, "default", "board"),
    confirm: async (action) => {
      asked.push(action.name);
      return true;
    },
    readState: async () => state,
    sendAction: async (action, args) => {
      sent.push({ action, args });
      return { taskId: "task_1" };
    },
    pollMs: 10,
    pollForMs: 200,
    ...overrides,
  });
  live.attach((message) => posted.push(JSON.parse(message)));
  return { live, posted, sent, asked, kept, setState: (next: typeof state) => void (state = next) };
}
const tick = (ms = 0) => new Promise((resolve) => setTimeout(resolve, ms));

test("a canvas is given its state, and a confirmed action starts its job and brings the new state", async () => {
  const s = session();
  s.live.receive('{"type":"ready"}');
  expect(s.posted).toEqual([{ type: "init", skill: { id: "board", name: "Board" }, actions: ["move_item", "refresh"], state: { items: ["FT1"] }, ui_state: null }]);

  s.live.receive('{"type":"ui_state","value":{"open":"FT1"}}');
  s.live.receive(JSON.stringify({ type: "ui_state", value: "x".repeat(CANVAS_UI_STATE_MAX) }));
  expect(Object.values(s.kept)).toEqual(['{"open":"FT1"}']);

  s.live.receive('{"action":"move_item","args":{"id":"FT1","to":"stop"}}');
  await tick();
  expect(s.asked).toEqual(["move_item"]);
  expect(s.sent).toEqual([{ action: "move_item", args: { id: "FT1", to: "stop" } }]);
  expect(s.posted[1]).toEqual({ type: "action", action: "move_item", ok: true, task_id: "task_1" });

  // The job's run writes the state later; the page is told once it changed, and only then.
  await tick(40);
  expect(s.posted).toHaveLength(2);
  s.setState({ state: { items: [] }, revision: "s2", problem: "" });
  await tick(60);
  expect(s.posted.slice(2)).toEqual([{ type: "state", state: { items: [] } }]);

  s.live.receive('{"type":"refresh"}');
  await tick();
  expect(s.posted[3]).toEqual({ type: "state", state: { items: [] } });

  // Closed: nothing more is heard or said.
  s.live.close();
  s.live.receive('{"action":"refresh"}');
  await tick(30);
  expect(s.sent).toHaveLength(1);
  expect(s.posted).toHaveLength(4);
});

test("an action that is undeclared, declined, refused by the agent or sent during another starts nothing more", async () => {
  const undeclared = session();
  undeclared.live.receive('{"action":"delete_all","args":{}}');
  await tick();
  expect(undeclared.sent).toEqual([]);
  expect(undeclared.asked).toEqual([]);
  expect(undeclared.posted).toEqual([{ type: "action", action: "delete_all", ok: false, code: "unknown_action" }]);

  const declined = session({ confirm: async () => false });
  declined.live.receive('{"action":"move_item","args":{"id":"FT1","to":"stop"}}');
  await tick();
  expect(declined.sent).toEqual([]);
  expect(declined.posted).toEqual([{ type: "action", action: "move_item", ok: false, code: "cancelled" }]);

  // `confirm: false` in the frontmatter: sent without the question.
  const quiet = session({
    sendAction: async () => {
      throw new Error("job board-refresh is already queued or running");
    },
  });
  quiet.live.receive('{"action":"refresh"}');
  await tick();
  expect(quiet.asked).toEqual([]);
  expect(quiet.posted).toEqual([{ type: "action", action: "refresh", ok: false, code: "failed", error: "job board-refresh is already queued or running" }]);

  let answer: (ok: boolean) => void = () => {};
  const busy = session({ confirm: () => new Promise<boolean>((resolve) => (answer = resolve)) });
  busy.live.receive('{"action":"move_item","args":{"id":"FT1","to":"stop"}}');
  busy.live.receive('{"action":"refresh"}');
  await tick();
  expect(busy.posted).toEqual([{ type: "action", action: "refresh", ok: false, code: "busy" }]);
  answer(true);
  await tick();
  expect(busy.sent).toEqual([{ action: "move_item", args: { id: "FT1", to: "stop" } }]);
});

test("each skill's page has an address of its own, on a host that names nothing", () => {
  const board = canvasBase("default", "board");
  expect(board).toMatch(/^https:\/\/c[0-9a-f]{16}\.skill-canvas\.invalid\/$/);
  expect(canvasBase("default", "board")).toBe(board);
  expect(new Set([board, canvasBase("default", "notes"), canvasBase("other", "board"), canvasBase("defaul", "tboard")]).size).toBe(4);
});

test("the question shows the action's arguments as quoted text, cut when long", () => {
  expect(canvasArgsText({})).toBe("");
  expect(canvasArgsText({ id: "FT1", to: "stop" })).toBe('{\n  "id": "FT1",\n  "to": "stop"\n}');
  expect(canvasArgsText({ note: "x".repeat(2000) }).length).toBe(601);
});

const SKILL_MD = "---\nname: Board\ndescription: A board\n---\n# Board skill\n";
function skill(overrides: Record<string, unknown> = {}) {
  return { id: "board", name: "Board", description: "A board", dir: "/home/me/.morph/skills/board", loaded: true, files: [{ path: "SKILL.md", size: 80 }], ...overrides };
}
const API = {
  "GET /settings/agent/skills/store": { status: 404, body: { error: "not found" } },
  "GET /settings/agent/skills/detail": { body: { content: SKILL_MD, revision: "doc-1" } },
};
const catalog = (skills: unknown[]) => ({ enabled: true, load: [], roots: ["/home/me/.morph/skills"], config_revision: "rev-1", skills });

const NOW = new Date().toISOString();
const CHAT_API = {
  ...API,
  "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/topic/topic-1/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
};
function chatTasks(...items: unknown[]) {
  return (request: any) => (request.uri?.includes("topic_id=topic-1") ? { body: { items } } : { body: { items: [] } });
}
function reply(id: string, task: string, output: string) {
  return { id, task, topic_id: "topic-1", created_at: NOW, started_at: NOW, finished_at: NOW, status: "done", result: { final: { output } } };
}

test("a conversation that used a skill with a canvas shows it in a sidebar of its own, by the reply's block or the toolbar", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(
        reply("t1", "Show my board", "Here it is.\n\n```canvas\nskill=board\n```"),
        reply("t2", "And my $Notes", "Here.\n\n```canvas\nskill=notes\n```"),
      ),
      "GET /settings/agent/skills": { body: catalog([skill({ canvas: true }), skill({ id: "notes", name: "Notes", canvas: true })]) },
      "GET /settings/agent/skills/canvas": { body: CANVAS },
    },
  });
  // The reply's block is a way to the canvas; a reply read from the history opens nothing itself.
  await app.waitFor("id:chat-canvas-toggle");
  expect(app.shows("id:chat-canvas-panel")).toBe(false);
  expect(calls.some((call) => call.path === "/settings/agent/skills/canvas")).toBe(false);

  await app.press("id:chat-canvas-open >> nth=0");
  await app.waitFor("id:skill-canvas-web");
  expect(calls.some((call) => call.path === "/settings/agent/skills/canvas" && call.query.get("id") === "board")).toBe(true);
  // A sidebar of its own, not a tab of the workspace panel; its tabs are the conversation's canvases.
  expect(app.shows("id:chat-canvas-panel") && !app.shows("id:chat-workspace-panel")).toBe(true);
  expect(app.shows("id:chat-canvas-panel >> text:Board")).toBe(true);
  await app.press("id:chat-canvas-tab-notes");
  await app.waitFor("id:chat-canvas-panel >> text:Notes");
  await app.waitUntil(() => calls.some((call) => call.path === "/settings/agent/skills/canvas" && call.query.get("id") === "notes"));

  // The toolbar's toggle shuts the sidebar and brings it back; the panel toggle takes its place.
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => !app.shows("id:chat-canvas-panel"));
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:chat-canvas-panel");
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  expect(app.shows("id:chat-canvas-panel")).toBe(false);
});

test("a canvas action's message is drawn as the action, not as its raw text", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", 'Canvas action `set_done` of $todo-list\n\n```json\n{\n  "done": true,\n  "id": "t6"\n}\n```', "Ticked t6.")),
      "GET /settings/agent/skills": { body: catalog([]) },
    },
  });
  await app.waitFor("id:chat-canvas-action");
  for (const text of ["todo-list · set_done", "done", "true", "id", "t6"]) expect(app.shows(`id:chat-canvas-action >> text:${text}`)).toBe(true);
  expect(app.texts().some((text) => text.includes("Canvas action") || text.includes("```") || text.includes("{") || text === "CANVAS")).toBe(false);
});

test("an action's message is read only in the agent's own form", () => {
  expect(parseCanvasActionMessage('Canvas action `add_todo` of $todo-list\n\n````json\n{\n  "text": "Buy ``` milk"\n}\n````')).toEqual({
    action: "add_todo",
    skill: "todo-list",
    args: { text: "Buy ``` milk" },
  });
  expect(parseCanvasActionMessage("Canvas action `add_todo` of $todo-list")).toBe(null);
  expect(parseCanvasActionMessage('Please run Canvas action `x` of $y\n\n```json\n{}\n```')).toBe(null);
  expect(parseCanvasActionMessage('Canvas action `x` of $y\n\n```json\n[1]\n```')).toBe(null);
  expect(canvasActionArgs({ id: "t6", done: true, tags: ["a"] })).toEqual([
    { name: "done", value: "true" },
    { name: "id", value: "t6" },
    { name: "tags", value: '["a"]' },
  ]);
});

test("a conversation that names a canvas skill has its canvas; one that used none has no way in", async () => {
  const named = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Add milk to $Board", "Added.")),
      "GET /settings/agent/skills": { body: catalog([skill({ canvas: true })]) },
      "GET /settings/agent/skills/canvas": { body: CANVAS },
    },
  });
  await named.app.waitFor("id:chat-canvas-toggle");
  await named.app.press("id:chat-canvas-toggle");
  await named.app.waitFor("id:skill-canvas-web");

  const plain = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Add milk to $Notes", "Added.")),
      "GET /settings/agent/skills": { body: catalog([skill({ canvas: true }), skill({ id: "notes", name: "Notes" })]) },
    },
  });
  await plain.app.waitFor("id:chat-workspace-toggle");
  await plain.app.waitFor("text:Added.");
  expect(plain.app.shows("id:chat-canvas-toggle")).toBe(false);
});

test("a canvas the agent cannot give says why, with a retry", async () => {
  let fail = true;
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Show $Board", "Here.")),
      "GET /settings/agent/skills": { body: catalog([skill({ canvas: true })]) },
      "GET /settings/agent/skills/canvas": () => (fail ? { status: 409, body: { error: "this skill's canvas does not read" } } : { body: CANVAS }),
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:skill-canvas-error");
  expect(app.shows("id:skill-canvas-web")).toBe(false);
  fail = false;
  await app.press("id:skill-canvas-retry");
  await app.waitFor("id:skill-canvas-web");
});

test("the Skills page leads to the chat: to a skill's canvas, or to asking for one", async () => {
  const { app } = await openConsole({
    location: "/e/default/skills?skill=board",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(),
      "GET /settings/agent/skills": {
        body: catalog([skill({ canvas: true }), skill({ id: "notes", name: "Notes" }), skill({ id: "bad", name: "Bad", canvas_problem: "canvas.entry must be an .html file" })]),
      },
      "GET /settings/agent/skills/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:skill-canvas-open");
  expect(app.shows("id:skill-canvas-add")).toBe(false);
  await app.press("id:skill-row:bad");
  await app.waitFor("text:canvas.entry must be an .html file");
  expect(app.shows("id:skill-canvas-open") || app.shows("id:skill-canvas-add")).toBe(false);
  await app.press("id:skill-row:notes");
  await app.waitFor("id:skill-canvas-add");
  await app.press("id:skill-canvas-add");
  await app.waitFor("id:chat-page");
  await app.waitUntil(() => String(app.value("id:chat-composer-input") || "").trim() === "Make a canvas for $notes.");
});

test("a reply's canvas block names the skill whose canvas it opens", () => {
  expect(canvasBlockSkills("Done.\n\n```canvas\nskill=todo-list\n```\n")).toEqual(["todo-list"]);
  expect(canvasBlockSkills("~~~canvas\nskill = \"team/board\"\n~~~\nand\n```canvas\nskill=notes\n```")).toEqual(["team/board", "notes"]);
  // Not a canvas block, no skill, or a name that is no skill's.
  expect(canvasBlockSkills("```js\nskill=todo-list\n```")).toEqual([]);
  expect(canvasBlockSkills("```canvas\npath=x.html\n```")).toEqual([]);
  expect(canvasBlockSkills("```canvas\nskill=../../etc\n```")).toEqual([]);
  expect(canvasBlockSkill("skill=a b")).toBe("");

  expect(splitArtifactSegments("Here.\n\n```canvas\nskill=todo-list\n```\n\nBye.").map((segment) => [segment.kind, segment.skill ?? segment.source?.trim()])).toEqual([
    ["markdown", "Here."],
    ["canvas", "todo-list"],
    ["markdown", "Bye."],
  ]);
  // A canvas block without a skill stays as it was written.
  expect(splitArtifactSegments("```canvas\nnope\n```")[0].kind).toBe("markdown");
});

test("a message's $name references are read as the agent reads them", () => {
  expect(skillReferences("Canvas action `add_todo` of $todo-list\n\n{}")).toEqual(["todo-list"]);
  expect(skillReferences("use $Board. and $notes-, not a$b or $1x")).toEqual(["board", "notes"]);
});

// On a phone the canvas is a sheet from the right, which Android shows in a dialog's window: the
// system WebView dies there in its draw (FT261, FT262). So on Android the canvas covers the window
// itself instead, with a close button in its tab row, and Back leaves it. The crash needs a phone;
// what is checked here is that no sheet holds the canvas there, and that the cover can be left.
const PHONE_AREA = { top: 24, right: 0, bottom: 48, left: 0 };
function openPhoneCanvas(platform: "android" | "ios", replies: unknown[] = [reply("t1", "Show my board", "Here it is.\n\n```canvas\nskill=board\n```")]) {
  return openConsole({
    location: "/e/default/chat/topic-1",
    platform,
    safeArea: PHONE_AREA,
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(...replies),
      "GET /settings/agent/skills": { body: catalog([skill({ canvas: true }), skill({ id: "notes", name: "Notes", canvas: true })]) },
      "GET /settings/agent/skills/canvas": { body: CANVAS },
    },
  });
}
function box(app: any, selector: string): { x: number; y: number; w: number; h: number } {
  const { x, y, width, height } = app.layout(selector);
  return { x, y, w: width, h: height };
}

test("on an Android phone the canvas covers the window itself, in no sheet, and its close button leaves it", async () => {
  const { app } = await openPhoneCanvas("android");
  await app.waitFor("id:chat-canvas-open");
  expect(app.count("id:chat-canvas-cover")).toBe(0);
  await app.press("id:chat-canvas-open >> nth=0");
  await app.waitFor("id:chat-canvas-cover >> id:skill-canvas-web");

  // The cover is the window, its paper under the system bars; the panel is inside their insets,
  // from side to side (a sheet's is 88% of the width, at the right).
  expect(box(app, "id:chat-canvas-cover")).toEqual({ x: 0, y: 0, w: 390, h: 844 });
  expect(box(app, "id:chat-canvas-panel")).toEqual({ x: 0, y: PHONE_AREA.top, w: 390, h: 844 - PHONE_AREA.top - PHONE_AREA.bottom });
  expect(app.count("id:skill-canvas-web")).toBe(1);
  const web = box(app, "id:skill-canvas-web");
  expect(app.layout("id:skill-canvas-web")).toMatchObject({ hidden: false, clipped: false });
  expect(web.y + web.h).toBeLessThanOrEqual(844 - PHONE_AREA.bottom);

  // The close button: at the end of the tab row, inside it, a 32pt circle 16pt from the edge.
  const row = box(app, "id:chat-canvas-panel >> id:chat-workspace-tabs");
  const close = box(app, "id:chat-canvas-cover-close");
  expect(close.w).toBe(32);
  expect(close.x + close.w).toBe(390 - 16);
  // In the row's middle (a 57pt row: within half a point).
  expect(Math.abs(close.y + close.h / 2 - (row.y + row.h / 2))).toBeLessThanOrEqual(0.5);
  // One canvas: its tab, then its name, which ends before the button.
  const title = box(app, "id:chat-canvas-title");
  expect(title.x + title.w).toBeLessThanOrEqual(close.x);

  await app.press("id:chat-canvas-cover-close");
  await app.waitUntil(() => app.count("id:chat-canvas-cover") === 0);
  expect(app.count("id:skill-canvas-web")).toBe(0);
  // And it opens again.
  await app.press("id:chat-canvas-open >> nth=0");
  await app.waitFor("id:chat-canvas-cover >> id:skill-canvas-web");
});

test("on an Android phone the close button keeps its place beside several canvases' tabs", async () => {
  const { app } = await openPhoneCanvas("android", [
    reply("t1", "Show my board", "Here it is.\n\n```canvas\nskill=board\n```"),
    reply("t2", "And my $Notes", "Here.\n\n```canvas\nskill=notes\n```"),
  ]);
  await app.waitFor("id:chat-canvas-open");
  await app.press("id:chat-canvas-open >> nth=0");
  await app.waitFor("id:chat-canvas-cover >> id:skill-canvas-web");
  const close = box(app, "id:chat-canvas-cover-close");
  expect(close.x + close.w).toBe(390 - 16);
  const last = box(app, "id:chat-canvas-tab-notes");
  const title = box(app, "id:chat-canvas-title");
  expect(last.x + last.w).toBeLessThanOrEqual(title.x);
  expect(title.x + title.w).toBeLessThanOrEqual(close.x);
  // The tabs work in the cover, and it stays.
  await app.press("id:chat-canvas-tab-notes");
  await app.waitFor("id:chat-canvas-panel >> text:Notes");
  expect(box(app, "id:chat-canvas-cover-close")).toEqual(close);
  expect(app.count("id:chat-canvas-cover")).toBe(1);
});

test("on an Android phone Back leaves the canvas, and then is no longer the canvas's", async () => {
  const { app } = await openPhoneCanvas("android");
  await app.waitFor("id:chat-canvas-open");
  await app.press("id:chat-canvas-open >> nth=0");
  await app.waitFor("id:chat-canvas-cover >> id:skill-canvas-web");
  await app.back();
  await app.waitUntil(() => app.count("id:chat-canvas-cover") === 0);
  // The conversation is still the one shown: Back closed the cover only.
  expect(app.shows("id:chat-canvas-open")).toBe(true);
  expect(app.count("id:skill-canvas-web")).toBe(0);
});

test("on an iPhone the canvas is in the sheet as before, with no cover", async () => {
  const { app } = await openPhoneCanvas("ios");
  await app.waitFor("id:chat-canvas-open");
  await app.press("id:chat-canvas-open >> nth=0");
  await app.waitFor("id:chat-canvas-panel >> id:skill-canvas-web");
  expect(app.count("id:chat-canvas-cover")).toBe(0);
  expect(app.count("id:chat-canvas-cover-close")).toBe(0);
  // The sheet: 88% of the width, at the right edge.
  const panel = box(app, "id:chat-canvas-panel");
  expect(panel.w).toBeLessThan(390);
  expect(panel.x + panel.w).toBe(390);
});
