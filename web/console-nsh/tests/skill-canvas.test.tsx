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
import { canvasArgRows } from "../components/skills/SkillCanvasView";
import { splitArtifactSegments } from "../components/chat/ChatRichContent";
import { canvasActionArgs, canvasBlockLine, canvasBlockSkill, canvasBlockSkills, canvasLabel, canvasPlugin, parseCanvasActionMessage, skillReferences } from "../lib/skillCanvas";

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
  expect(s.posted).toEqual([{ type: "init", skill: { id: "board", name: "Board" }, actions: ["move_item", "refresh"], state: { items: ["FT1"] }, ui_state: null, chat: true }]);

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

test("a plugin's canvas has no actions: its state is read again for as long as the page is open", async () => {
  const s = session({ canvas: normalizeCanvas({ ...CANVAS, id: "achievements", actions: [] }), watch: true });
  // Nothing is read before the page is up.
  s.setState({ state: { badges: 1 }, revision: "s2", problem: "" });
  await tick(40);
  expect(s.posted).toHaveLength(0);
  s.live.receive('{"type":"ready"}');
  await tick(40);
  expect(s.posted.slice(1)).toEqual([{ type: "state", state: { badges: 1 } }]);
  // Long past the time an action's watch lasts (200 ms here), a change still reaches the page.
  await tick(300);
  s.setState({ state: { badges: 2 }, revision: "s3", problem: "" });
  await tick(60);
  expect(s.posted.slice(2)).toEqual([{ type: "state", state: { badges: 2 } }]);
  s.live.receive('{"action":"refresh"}');
  await tick();
  expect(s.sent).toHaveLength(0);
  s.live.close();
  s.setState({ state: { badges: 3 }, revision: "s4", problem: "" });
  await tick(40);
  expect(s.posted.filter((message) => message.type === "state")).toHaveLength(2);
});

test("an action a plugin ran at once brings the state it left, and starts no watch of its own", async () => {
  const s = session({
    canvas: normalizeCanvas({ ...CANVAS, actions: [{ name: "set_goal", confirm: false }] }),
    chat: false,
    sendAction: async () => ({ taskId: "", state: { state: { goal: "century" }, revision: "s2", problem: "" } }),
  });
  s.live.receive('{"type":"ready"}');
  expect(s.posted[0].chat).toBe(false);
  s.live.receive('{"action":"set_goal","args":{"id":"century"}}');
  await tick();
  expect(s.asked).toEqual([]);
  expect(s.posted.slice(1)).toEqual([
    { type: "action", action: "set_goal", ok: true, task_id: "" },
    { type: "state", state: { goal: "century" } },
  ]);
  // Nothing is read again: the answer was the state.
  s.setState({ state: { goal: "" }, revision: "s3", problem: "" });
  await tick(60);
  expect(s.posted).toHaveLength(3);
  s.live.close();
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

test("the question shows each argument as a row, in the page's order, its value by its kind", () => {
  expect(canvasArgRows({})).toEqual([]);
  expect(
    canvasArgRows({
      repo: "legiod/legiod",
      base_branch: "\"master\"",
      count: 3,
      ratio: 0.5,
      tag: true,
      push: false,
      none: null,
      items: ["FT265", "FT266"],
      sizes: [1, 2.5, "x"],
      empty: [],
      options: { tag: true, depth: [1, { at: "a" }] },
      pairs: [["a", 1]],
      nothing: {},
    }),
  ).toEqual([
    { name: "repo", value: "legiod/legiod" },
    { name: "base_branch", value: '"master"' },
    { name: "count", value: "3" },
    { name: "ratio", value: "0.5" },
    { name: "tag", value: "true" },
    { name: "push", value: "false" },
    { name: "none", value: "null" },
    { name: "items", value: "FT265, FT266" },
    { name: "sizes", value: "1, 2.5, x" },
    { name: "empty", value: "[]" },
    { name: "options", value: '{\n  "tag": true,\n  "depth": [\n    1,\n    {\n      "at": "a"\n    }\n  ]\n}', json: true },
    { name: "pairs", value: '[\n  [\n    "a",\n    1\n  ]\n]', json: true },
    { name: "nothing", value: "{}" },
  ]);
  // The order the page wrote, names as written.
  expect(canvasArgRows({ zeta: "1", Alpha: "2", "with space": "3" }).map((row) => row.name)).toEqual(["zeta", "Alpha", "with space"]);
});

test("the question cuts each value at 600 characters, with an ellipsis", () => {
  const [long, short] = canvasArgRows({ note: "x".repeat(2000), id: "FT1" });
  expect(long.value).toBe(`${"x".repeat(600)}…`);
  expect(short.value).toBe("FT1");
  expect(canvasArgRows({ note: "y".repeat(600) })[0].value).toBe("y".repeat(600));
  const nested = canvasArgRows({ deep: { text: "z".repeat(1000) } })[0];
  expect(nested.value.length).toBe(601);
  expect(nested.value.endsWith("z…")).toBe(true);
  expect(nested.json).toBe(true);
  // Not between the halves of an emoji.
  expect(canvasArgRows({ face: `${"a".repeat(599)}😀😀` })[0].value).toBe(`${"a".repeat(599)}…`);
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

test("a plugin's page is a canvas of the conversation: opened by the reply's block, read from the plugin's routes", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Show my achievements", "Two so far.\n\n```canvas\nplugin=achievements\n```")),
      "GET /settings/agent/skills": { body: catalog([]) },
      "GET /settings/plugins": {
        body: { ok: true, active: true, items: [{ name: "achievements", enabled: true, canvas: { entry: "canvas/index.html", title: "Achievements" } }] },
      },
      "GET /settings/plugins/canvas": { body: { ...CANVAS, id: "achievements", name: "Achievements", source: "plugin", actions: [] } },
      "GET /settings/plugins/canvas/state": { body: { state: CANVAS.state, state_revision: CANVAS.state_revision } },
    },
  });
  await app.waitFor("id:chat-canvas-open");
  // The button names the plugin, not the id it goes by here.
  expect(app.shows("Open the achievements canvas")).toBe(true);
  await app.press("id:chat-canvas-open");
  await app.waitFor("id:skill-canvas-web");
  expect(calls.some((call) => call.path === "/settings/plugins/canvas" && call.query.get("name") === "achievements")).toBe(true);
  expect(calls.some((call) => call.path === "/settings/agent/skills/canvas")).toBe(false);
  // Its tab has the title the plugin gave its page.
  expect(app.shows("id:chat-canvas-panel >> text:Achievements")).toBe(true);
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

test("a skill's pane in Settings leads to the chat: to its canvas, or to asking for one", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/skills?skill=board",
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
  // The pane is a drawer over the list: it is shut before another row is pressed.
  await app.press("id:skills-pane-close");
  await app.press("id:skill-row:bad");
  await app.waitFor("text:canvas.entry must be an .html file");
  expect(app.shows("id:skill-canvas-open") || app.shows("id:skill-canvas-add")).toBe(false);
  await app.press("id:skills-pane-close");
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
  // A plugin's page: an id no skill has.
  expect(canvasBlockSkills("```canvas\nplugin=achievements\n```")).toEqual(["plugin:achievements"]);
  expect(canvasBlockSkill("plugin=a/b")).toBe("");
  expect(canvasBlockSkill("plugin=..")).toBe("");
  expect(canvasBlockSkill("skill=plugin:achievements")).toBe("");
  expect([canvasPlugin("plugin:achievements"), canvasPlugin("todo-list")]).toEqual(["achievements", ""]);
  expect([canvasLabel("plugin:achievements"), canvasLabel("team/board")]).toEqual(["achievements", "team/board"]);
  expect([canvasBlockLine("plugin:achievements"), canvasBlockLine("team/board")]).toEqual(["plugin=achievements", "skill=team/board"]);

  expect(splitArtifactSegments("Here.\n\n```canvas\nskill=todo-list\n```\n\nBye.").map((segment) => [segment.kind, segment.skill ?? segment.source?.trim()])).toEqual([
    ["markdown", "Here."],
    ["canvas", "todo-list"],
    ["markdown", "Bye."],
  ]);
  // A canvas block without a skill stays as it was written.
  expect(splitArtifactSegments("```canvas\nnope\n```")[0].kind).toBe("markdown");
});

test("the message of a plugin page's action is read as a skill's is", () => {
  expect(parseCanvasActionMessage('Canvas action `ask` of plugin `achievements`\n\n```json\n{\n  "id": "century"\n}\n```')).toEqual({
    action: "ask",
    skill: "achievements",
    args: { id: "century" },
  });
  expect(parseCanvasActionMessage('Canvas action `ask` of plugin achievements\n\n```json\n{}\n```')).toBe(null);
});

test("a message's $name references are read as the agent reads them", () => {
  expect(skillReferences("Canvas action `add_todo` of $todo-list\n\n{}")).toEqual(["todo-list"]);
  expect(skillReferences("use $Board. and $notes-, not a$b or $1x")).toEqual(["board", "notes"]);
});
