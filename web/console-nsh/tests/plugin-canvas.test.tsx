// A plugin's canvas: what of its page's messages is heard (lib/pluginCanvas.ts), one opening of
// it from the page's first message to an action, and the chat's panel that shows it.
import { expect, test } from "nsh/test";
import { canvasPosts, openConsole } from "./harness";
import {
  CANVAS_CONCURRENT_COMMAND_ACTIONS_MAX,
  CANVAS_MESSAGE_MAX,
  CANVAS_SESSION_MAX,
  CANVAS_SPEAK_MAX,
  CANVAS_UI_STATE_MAX,
  CANVAS_WATCH_SESSIONS_MAX,
  CANVAS_WEBVIEW_ACCESS_DENIED,
  CANVAS_WEBVIEW_TERMINATED,
  canvasActionArgs,
  canvasBase,
  canvasBlockPlugin,
  canvasBlockPlugins,
  canvasUIStateStore,
  canvasViewportGuardScript,
  isIgnoredCanvasWebError,
  normalizeCanvas,
  canvasContextFailure,
  normalizeCanvasContext,
  openCanvasSession,
  parseCanvasActionMessage,
  pluginReferences,
  readCanvasMessage,
  stripViewportFitCover,
  type CanvasAction,
  type CanvasContext,
  type CanvasContextRead,
  type CanvasSessionStatus,
} from "../lib/pluginCanvas";
import { createCanvasVoiceController } from "../lib/canvasVoice";
import type { ConversationReply } from "../components/chat/voiceConversation";
import { canvasArgRows } from "../components/plugins/PluginCanvasView";
import { splitArtifactSegments } from "../components/chat/ChatRichContent";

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

// A canvas sits inside a container that already keeps clear of the system's bars, so its page
// never has `viewport-fit=cover`: Android would give it the window's insets a second time.
const VIEWPORT_CONTENTS: [string, string][] = [
  ["width=device-width, initial-scale=1, viewport-fit=cover", "width=device-width, initial-scale=1"],
  ["viewport-fit=cover, width=device-width", "width=device-width"],
  ["width=device-width, viewport-fit=cover, initial-scale=1", "width=device-width, initial-scale=1"],
  ["viewport-fit=cover", ""],
  ["width=device-width,VIEWPORT-FIT = COVER", "width=device-width"],
  ["width=device-width,\n\tViewport-Fit\t=\ncover ,initial-scale=1", "width=device-width,\n\tinitial-scale=1"],
  ["width=device-width viewport-fit=cover initial-scale=1", "width=device-width initial-scale=1"],
  ["width=device-width; viewport-fit=cover; initial-scale=1", "width=device-width; initial-scale=1"],
  ["viewport-fit=cover, width=1, viewport-fit=cover", "width=1"],
  ["width=device-width, viewport-fit=contain", "width=device-width, viewport-fit=contain"],
  ["width=device-width, my-viewport-fit=cover", "width=device-width, my-viewport-fit=cover"],
  ["viewport-fit=covers", "viewport-fit=covers"],
  ["viewport-fit, cover", "viewport-fit, cover"],
  ["width=device-width, initial-scale=1", "width=device-width, initial-scale=1"],
  ["", ""],
];

test("a viewport's content loses viewport-fit=cover and nothing else", () => {
  for (const [content, want] of VIEWPORT_CONTENTS) {
    expect(stripViewportFitCover(content)).toBe(want);
    expect(stripViewportFitCover(want)).toBe(want);
  }
});

test("a canvas page is taken without viewport-fit=cover in its viewport metas, the rest of it as written", () => {
  const policy = `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'">\n`;
  const pages: [string, string][] = [
    [
      `<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover"><p>x</p>`,
      `<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><p>x</p>`,
    ],
    [`<meta name='viewport' content='viewport-fit=cover, width=device-width'>`, `<meta name='viewport' content='width=device-width'>`],
    [`<meta name=viewport content=width=device-width,viewport-fit=cover>`, `<meta name=viewport content=width=device-width>`],
    // Nothing left of an unquoted value: the next attribute must not become it.
    [`<meta content=viewport-fit=cover name=viewport>`, `<meta content="" name=viewport>`],
    [
      `<META CONTENT="width=device-width, viewport-fit=cover" NAME="Viewport" />`,
      `<META CONTENT="width=device-width" NAME="Viewport" />`,
    ],
    [
      `<Meta\n  Name = "VIEWPORT"\n  Content = "width=device-width,  VIEWPORT-FIT = COVER , initial-scale=1">`,
      `<Meta\n  Name = "VIEWPORT"\n  Content = "width=device-width,  initial-scale=1">`,
    ],
    [
      `<meta charset="utf-8"><meta name="viewport" content="viewport-fit=cover"><meta name="theme-color" content="viewport-fit=cover"><meta name=viewport content="initial-scale=1,viewport-fit=cover">`,
      `<meta charset="utf-8"><meta name="viewport" content=""><meta name="theme-color" content="viewport-fit=cover"><meta name=viewport content="initial-scale=1">`,
    ],
    [
      `<meta data-note='say "a>b"' name="viewport" content="width=device-width, viewport-fit=cover">`,
      `<meta data-note='say "a>b"' name="viewport" content="width=device-width">`,
    ],
    // The first of a repeated attribute counts.
    [
      `<meta name="viewport" content="viewport-fit=cover, width=1" content="viewport-fit=cover"><meta name="x" name="viewport" content="viewport-fit=cover">`,
      `<meta name="viewport" content="width=1" content="viewport-fit=cover"><meta name="x" name="viewport" content="viewport-fit=cover">`,
    ],
    [
      `<meta name="viewport" content="width=device-width, viewport-fit&#61;cover, a=&quot;b&quot;">`,
      `<meta name="viewport" content="width=device-width, a=&quot;b&quot;">`,
    ],
    // Not tags: a comment, and the text of a title, a script, a style and a textarea.
    ...[
      `<!-- <meta name="viewport" content="viewport-fit=cover"> -->`,
      `<!--> <meta name="viewport" content="viewport-fit=cover"> -->`,
      `<title><meta name="viewport" content="viewport-fit=cover"></title>`,
      `<script>var m = '<meta name="viewport" content="viewport-fit=cover">';</script>`,
      `<SCRIPT type="module">var m = '<meta name="viewport" content="viewport-fit=cover">';</SCRIPT >`,
      `<style>/* <meta name="viewport" content="viewport-fit=cover"> */ @viewport { viewport-fit: cover }</style>`,
      `<textarea><meta name="viewport" content="viewport-fit=cover"></textarea>`,
    ].map((kept, index): [string, string] => [
      // `<!-->` is a whole comment: the meta after it is one.
      `${kept}<meta name="viewport" content="width=device-width, viewport-fit=cover"><p>viewport-fit=cover</p>`,
      `${index === 1 ? `<!--> <meta name="viewport" content=""> -->` : kept}<meta name="viewport" content="width=device-width"><p>viewport-fit=cover</p>`,
    ]),
    [`<p>x</p><meta name="viewport" content="viewport-fit=cover`, `<p>x</p><meta name="viewport" content="viewport-fit=cover`],
    [`<script>var m = '<meta name="viewport" content="viewport-fit=cover">';`, `<script>var m = '<meta name="viewport" content="viewport-fit=cover">';`],
    ["", ""],
  ];
  const untouched = `<!DOCTYPE html>\r\n<html><head><meta name="viewport" content="width=device-width,  initial-scale=1 "><meta name=viewport content=viewport-fit=contain>\r\n</head><body a='1' b="2"><p>café &amp; <b>x</p><script>if (a < b) {}</script></body></html>\n`;
  pages.push([untouched, untouched]);
  for (const [page, want] of pages) {
    expect(normalizeCanvas({ ...CANVAS, html: policy + page }).html).toBe(policy + want);
    expect(normalizeCanvas({ ...CANVAS, html: policy + want }).html).toBe(policy + want);
  }
});

// What the guard does is checked against a document of fakes (lib/pluginCanvasGuard.test.mjs) and
// in a browser (tests/web/plugin-canvas.test.tsx); `nsh test` runs no code from strings.
test("the canvas's web view gets a guard script that can be written into a page", () => {
  expect(canvasViewportGuardScript.startsWith("(function () {")).toBe(true);
  expect(canvasViewportGuardScript.includes("viewport-fit")).toBe(true);
  // nsh's web runtime writes it into a <script> of the page: it must not end one.
  expect(/<\/script/i.test(canvasViewportGuardScript)).toBe(false);
});

test("only the page's own messages are heard, and an action only by its declared name", () => {
  expect(readCanvasMessage('{"type":"ready"}', ACTIONS)).toEqual({ type: "ready" });
  expect(readCanvasMessage('{"type":"refresh"}', ACTIONS)).toEqual({ type: "refresh" });
  expect(readCanvasMessage('{"type":"ui_state","value":{"open":"FT1"}}', ACTIONS)).toEqual({ type: "ui_state", value: { open: "FT1" } });
  expect(readCanvasMessage('{"type":"watch","sessions":["console:t1"," console:_cron_build ","console:t1"]}', ACTIONS)).toEqual({
    type: "watch",
    sessions: ["console:t1", "console:_cron_build"],
  });
  expect(readCanvasMessage('{"type":"watch","sessions":[]}', ACTIONS)).toEqual({ type: "watch", sessions: [] });
  expect(readCanvasMessage('{"type":"open_session","session":" console:_cron_build "}', ACTIONS)).toEqual({
    type: "open_session",
    session: "console:_cron_build",
  });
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
  for (const bad of [
    '{"type":"watch"}',
    '{"type":"watch","sessions":"console:t1"}',
    '{"type":"watch","sessions":[""]}',
    '{"type":"watch","sessions":[7]}',
    '{"type":"watch","sessions":["a b"]}',
    JSON.stringify({ type: "watch", sessions: ["x".repeat(CANVAS_SESSION_MAX + 1)] }),
    JSON.stringify({ type: "watch", sessions: Array.from({ length: CANVAS_WATCH_SESSIONS_MAX + 1 }, (_, i) => `console:t${i}`) }),
    '{"type":"open_session"}',
    '{"type":"open_session","session":""}',
    '{"type":"open_session","session":"a\\nb"}',
  ]) {
    expect({ bad, heard: readCanvasMessage(bad, ACTIONS) }).toEqual({ bad, heard: null });
  }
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
    ...overrides,
  });
  live.attach((message) => posted.push(JSON.parse(message)));
  return { live, posted, sent, asked, kept, setState: (next: typeof state) => void (state = next) };
}
const tick = (ms = 0) => new Promise((resolve) => setTimeout(resolve, ms));

test("native media uses only exact approved origins or embedded media and stops on close", () => {
  const players: any[] = [];
  const { live, posted } = session({
    canvas: normalizeCanvas({ ...CANVAS, type: "native", media_origins: ["https://cdn.example", "http://bad.example", "*"] }),
    onMedia: (player: unknown) => players.push(player),
  });
  const play = (src: string) => live.receive(JSON.stringify({ type: "media_play", kind: "video", src }));
  play("https://cdn.example/demo");
  live.receive('{"type":"ready"}');
  expect(posted[0].media_origins).toEqual(["https://cdn.example"]);
  for (const src of ["https://cdn.example.evil", "https://cdn.example:8080", "https://user@cdn.example", "data:text/html;base64,QQ==", "http://bad.example"]) {
    play(src);
    expect(posted[posted.length - 1].code).toBe("media_denied");
  }
  expect(players.length).toBe(0);
  play('https://cdn.example/demo"><script>');
  expect(players[0].html.includes("media-src data: https://cdn.example;")).toBe(true);
  expect(players[0].html.includes("<script>")).toBe(false);
  live.receive('{"type":"media_stop"}');
  expect(players[1]).toBe(null);
  const prefix = "data:video/mp4;base64,";
  live.receive(JSON.stringify({ type: "media_play", kind: "video", src: prefix, more: true }));
  expect(players.length).toBe(2);
  live.receive(JSON.stringify({ type: "media_play", kind: "video", src: "QQ==", offset: prefix.length }));
  expect(players[2].html.includes(prefix + "QQ==")).toBe(true);
  expect(players[2].kind).toBe("video");
  live.close();
  play("https://cdn.example/demo");
  expect(players[3]).toBe(null);
  expect(players.length).toBe(4);
});

test("Native and HTML WebView Canvas sessions send appearance on ready, deduplicate identical updates, and stream changes without restarting", () => {
  for (const type of ["native", "html"] as const) {
    const { live, posted } = session({ canvas: normalizeCanvas({ ...CANVAS, type }) });
    const light = { id: "aojashin", scheme: "light" as const, fontLevel: 2, fontScale: 1, bottomInset: 0, cssVars: {} };
    const dark = { ...light, id: "midnight", scheme: "dark" as const, fontLevel: 5, fontScale: 1.5 };
    const insetted = { ...dark, bottomInset: 84 };
    live.setAppearance(light);
    expect(posted.length).toBe(0);
    live.receive('{"type":"ready"}');
    expect(posted[0].appearance).toEqual(light);
    // Identical appearance does not emit a redundant message.
    live.setAppearance({ ...light });
    expect(posted.length).toBe(1);
    live.setAppearance(dark);
    expect(posted[1]).toEqual({ type: "appearance", appearance: dark });
    live.setAppearance(insetted);
    expect(posted[2]).toEqual({ type: "appearance", appearance: insetted });
    live.setAppearance({ ...insetted });
    expect(posted.length).toBe(3);
    live.close();
    live.setAppearance(light);
    expect(posted.length).toBe(3);
  }
});

// A plugin that declares the "workspace" capability, and the contexts an agent reads for it.
const WORKSPACE_CANVAS = { ...CANVAS, capabilities: ["workspace"] };
const ALPHA = { workspace: { name: "alpha", dir: "/work/alpha", source: "attachment", git: { host: "github.com", repo: "Group/Alpha", branch: "main" } } };
const BETA = { workspace: { name: "beta", dir: "/work/beta", source: "default", git: { host: "github.com", repo: "Group/Beta", branch: "" } } };
const NONE = { workspace: null };
const unavailable = (message = "the workspace could not be read: the store is locked") => Object.assign(new Error(message), { code: "workspace_unavailable" });

/** A session of a "workspace" plugin whose context reads are answered from `answers`, in order. */
function workspaceSession(first: CanvasContextRead | undefined, overrides: Record<string, unknown> = {}) {
  const answers: (unknown | Error | Promise<unknown>)[] = [];
  let reads = 0;
  const s = session({
    canvas: normalizeCanvas(WORKSPACE_CANVAS),
    context: first,
    readContext: async () => {
      reads += 1;
      const next = await answers.shift();
      if (next === undefined) throw new Error("no answer was set for this read");
      if (next instanceof Error) throw next;
      return normalizeCanvasContext(next);
    },
    pollMs: 10_000,
    ...overrides,
  });
  return { ...s, answers, reads: () => reads, after: (n: number) => s.posted.slice(n) };
}

test("a workspace plugin's page opens with the chat's context, and is told when the chat or its workspace changes", async () => {
  const s = workspaceSession({ context: ALPHA as CanvasContext });
  s.live.receive('{"type":"ready"}');
  expect(s.posted[0].type).toBe("init");
  expect(s.posted[0].capabilities).toEqual(["workspace"]);
  expect(s.posted[0].context).toEqual(ALPHA);
  expect("context_error" in s.posted[0]).toBe(false);
  expect(s.reads()).toBe(0);

  // Another chat: its context, a detached checkout that is still the repository it is.
  s.answers.push(BETA);
  s.live.chatChanged();
  await tick();
  expect(s.after(1)).toEqual([{ type: "context_changed", context: BETA }]);
  // Another chat with the very same workspace is still said: the chat changed.
  s.answers.push(BETA);
  s.live.chatChanged();
  await tick();
  expect(s.after(2)).toEqual([{ type: "context_changed", context: BETA }]);
  // The workspace was read again and is as it was: nothing to say.
  s.answers.push(BETA);
  s.live.workspaceChanged();
  await tick();
  expect(s.after(3)).toEqual([]);
  // It was taken off the chat: a null that was read, so a null it is.
  s.answers.push(NONE);
  s.live.workspaceChanged();
  await tick();
  expect(s.after(3)).toEqual([{ type: "context_changed", context: NONE }]);
  // The page's own refresh reads it again too.
  s.answers.push(ALPHA);
  s.live.receive('{"type":"refresh"}');
  await tick();
  expect(s.after(4).filter((m) => m.type !== "state")).toEqual([{ type: "context_changed", context: ALPHA }]);
  // A page that says ready again gets what is true now.
  s.live.receive('{"type":"ready"}');
  expect(s.posted.at(-1).context).toEqual(ALPHA);
  s.live.close();
});

test("a late answer about the chat before does not replace the context of the chat now", async () => {
  const s = workspaceSession({ context: NONE });
  s.live.receive('{"type":"ready"}');
  let answerFirst: (value: unknown) => void = () => {};
  s.answers.push(new Promise((resolve) => (answerFirst = resolve)));
  s.live.chatChanged();
  await tick();
  s.answers.push(BETA);
  s.live.chatChanged();
  await tick();
  answerFirst(ALPHA);
  await tick();
  expect(s.after(1)).toEqual([{ type: "context_changed", context: BETA }]);
  s.live.receive('{"type":"ready"}');
  expect(s.posted.at(-1).context).toEqual(BETA);
  s.live.close();
});

test("a workspace that could not be read is said to be that, never a chat without one, and is read again", async () => {
  // The agent could not read it with the page.
  const s = workspaceSession(canvasContextFailure(unavailable()), { pollMs: 10 });
  s.live.receive('{"type":"ready"}');
  expect("context" in s.posted[0]).toBe(false);
  expect(s.posted[0].context_error).toEqual({ code: "workspace_unavailable", error: "the workspace could not be read: the store is locked" });
  // Still not, then it is: the page is told once it is known, with no one asking.
  s.answers.push(unavailable(), ALPHA);
  await tick(80);
  expect(s.after(1)).toEqual([{ type: "context_changed", context: ALPHA }]);
  expect(s.reads()).toBe(2);
  // Read, it is not read again by itself.
  await tick(40);
  expect(s.reads()).toBe(2);

  // A failure after a chat change: an error, with nothing of the chat before left standing.
  s.answers.push(unavailable("the workspace could not be read: timeout"));
  s.live.chatChanged();
  await tick();
  expect(s.after(2)).toEqual([{ type: "context_error", code: "workspace_unavailable", error: "the workspace could not be read: timeout" }]);
  s.live.receive('{"type":"ready"}');
  expect("context" in s.posted.at(-1)).toBe(false);
  expect(s.posted.at(-1).context_error.code).toBe("workspace_unavailable");
  // An answer that is not a context is a failure as well, and so is an agent that sent none.
  s.answers.push({ dir: "/work/alpha" });
  s.live.chatChanged();
  await tick();
  expect(s.posted.at(-1).type).toBe("context_error");
  s.live.close();
  for (const posted of s.posted) expect(JSON.stringify(posted)).not.toContain('"workspace":null');

  const silent = workspaceSession(undefined);
  silent.live.receive('{"type":"ready"}');
  expect("context" in silent.posted[0]).toBe(false);
  expect(silent.posted[0].context_error.code).toBe("workspace_unavailable");
  silent.live.close();
});

test("a context reads as the agent wrote it: a detached checkout keeps its repository, and anything else is no context", () => {
  expect(normalizeCanvasContext(BETA)).toEqual(BETA);
  expect(normalizeCanvasContext({ workspace: { dir: "/w", git: { host: "github.com", repo: "g/r" } } })).toEqual({
    workspace: { name: "", dir: "/w", source: "", git: { host: "github.com", repo: "g/r", branch: "" } },
  });
  expect(normalizeCanvasContext({ workspace: { name: "w", dir: "/w", source: "default", git: null } })).toEqual({
    workspace: { name: "w", dir: "/w", source: "default", git: null },
  });
  expect(normalizeCanvasContext(NONE)).toEqual(NONE);
  for (const bad of [null, undefined, {}, "x", [], { workspace: "x" }, { workspace: {} }, { workspace: { dir: "" } }]) {
    expect(() => normalizeCanvasContext(bad)).toThrow();
  }
  expect(canvasContextFailure(unavailable("no"))).toEqual({ failed: { code: "workspace_unavailable", error: "no" } });
  expect(canvasContextFailure(new Error("offline"))).toEqual({ failed: { code: "workspace_unavailable", error: "offline" } });
});

test("a plugin that did not ask for the workspace is told nothing of it, whatever changes beside its page", async () => {
  let release: (value: { taskId: string }) => void = () => {};
  let reads = 0;
  // Even were one read for it.
  const s = session({
    context: { context: ALPHA },
    readContext: async () => {
      reads += 1;
      return ALPHA;
    },
    sendAction: () => new Promise((resolve) => (release = resolve)),
  });
  s.live.receive('{"type":"ready"}');
  expect("context" in s.posted[0]).toBe(false);
  expect("context_error" in s.posted[0]).toBe(false);
  expect("capabilities" in s.posted[0]).toBe(false);

  s.live.chatChanged();
  s.live.workspaceChanged();
  s.live.receive('{"type":"refresh"}');
  await tick();
  // An action in flight while the chat changes (its own task made the draft a topic): its answer, and no more.
  s.live.receive('{"action":"refresh","args":{}}');
  await tick();
  s.live.chatChanged();
  s.live.workspaceChanged();
  release({ taskId: "task_9" });
  await tick(40);
  expect(s.posted.slice(1).filter((m) => m.type !== "state")).toEqual([{ type: "action", action: "refresh", ok: true, task_id: "task_9" }]);
  expect(reads).toBe(0);
  s.live.close();

  // Open on its own, a workspace plugin's page has no chat and so no workspace: nothing is read.
  const alone = workspaceSession(undefined, { chat: false });
  alone.live.receive('{"type":"ready"}');
  expect(alone.posted[0].context).toEqual(NONE);
  alone.live.chatChanged();
  await tick();
  expect(alone.reads()).toBe(0);
  alone.live.close();
});

test("an action the person agreed to beside one chat is not sent beside another, for any plugin", async () => {
  for (const workspace of [false, true]) {
    let agree: (yes: boolean) => void = () => {};
    const options = { confirm: () => new Promise<boolean>((resolve) => (agree = resolve)) };
    const s = workspace ? workspaceSession({ context: ALPHA as CanvasContext }, options) : { ...session(options), answers: [] as unknown[] };
    s.live.receive('{"type":"ready"}');
    const answers = () => s.posted.filter((m) => m.type === "action");

    s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
    await tick();
    s.answers.push(BETA);
    s.live.chatChanged();
    agree(true);
    await tick();
    expect(answers()).toEqual([{ type: "action", action: "move_item", ok: false, code: "context_changed" }]);
    expect(s.sent).toEqual([]);

    // The workspace changing under the question stops a workspace plugin's action, and no other's.
    s.live.receive('{"action":"move_item","args":{"id":"FT2"}}');
    await tick();
    s.answers.push(ALPHA);
    s.live.workspaceChanged();
    agree(true);
    await tick();
    if (workspace) {
      expect(answers().at(-1)).toEqual({ type: "action", action: "move_item", ok: false, code: "context_changed" });
      expect(s.sent).toEqual([]);
    } else {
      expect(answers().at(-1)).toEqual({ type: "action", action: "move_item", ok: true, task_id: "task_1" });
      expect(s.sent).toEqual([{ action: "move_item", args: { id: "FT2" } }]);
    }

    // With nothing changed it goes as ever.
    s.live.receive('{"action":"move_item","args":{"id":"FT3"}}');
    await tick();
    agree(true);
    await tick();
    expect(answers().at(-1)).toEqual({ type: "action", action: "move_item", ok: true, task_id: "task_1" });
    expect(s.sent.at(-1)).toEqual({ action: "move_item", args: { id: "FT3" } });
    s.live.close();
  }
});

/** Holds every action of a session at the agent until `answer` (or `fail`); `went` is where each was sent. */
function heldActions() {
  const went: { action: string; topic: string | undefined; named: boolean }[] = [];
  let settle: { resolve: (value: any) => void; reject: (error: Error) => void } | null = null;
  return {
    went,
    // `named`: the session named the chat (a third argument), as it does for a "workspace" plugin only.
    sendAction: (...sent: [string, Record<string, unknown>, string?]) => {
      went.push({ action: sent[0], topic: sent[2], named: sent.length > 2 });
      return new Promise((resolve, reject) => (settle = { resolve, reject }));
    },
    answer: (value: unknown = { taskId: "task_7" }) => settle?.resolve(value),
    fail: (message: string) => settle?.reject(new Error(message)),
  };
}
const actionAnswers = (s: { posted: any[] }) => s.posted.filter((m) => m.type === "action");
const LEFT = { state: { items: ["FT1", "FT2"] }, revision: "s2", problem: "" };

test("a workspace plugin's action that ends after the chat changed is not answered as the new chat's, and its state is not shown as its own", async () => {
  // The chat changes while the action is with the agent; so does the workspace; and so does the
  // chat when it comes back to the one it was (A→B→A is not A).
  const changes: [string, (s: ReturnType<typeof workspaceSession>) => void][] = [
    ["another chat", (s) => (s.answers.push(BETA), s.live.chatChanged("topic-2"))],
    ["another workspace", (s) => (s.answers.push(BETA), s.live.workspaceChanged())],
    ["there and back", (s) => (s.answers.push(BETA, ALPHA), s.live.chatChanged("topic-2"), s.live.chatChanged("topic-1"))],
  ];
  for (const [name, change] of changes) {
    for (const ending of ["answer", "fail"] as const) {
      const held = heldActions();
      const s = workspaceSession({ context: ALPHA as CanvasContext }, { topic: "topic-1", sendAction: held.sendAction });
      s.live.receive('{"type":"ready"}');
      s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
      await tick();
      // It went to the chat it was asked beside, by name.
      expect({ name, went: held.went }).toEqual({ name, went: [{ action: "move_item", topic: "topic-1", named: true }] });
      change(s);
      await tick();
      if (ending === "answer") held.answer({ taskId: "", state: LEFT });
      else held.fail("the command failed");
      await tick();
      expect({ name, ending, answers: actionAnswers(s) }).toEqual({ name, ending, answers: [{ type: "action", action: "move_item", ok: false, code: "context_changed" }] });
      // The state the old action left is not said as the answer to it.
      expect(s.posted.filter((m) => m.type === "state")).toEqual([]);
      // The next action is the new binding's, and goes where the page is now.
      s.live.receive('{"action":"move_item","args":{"id":"FT2"}}');
      await tick();
      expect(held.went[1]).toEqual({ action: "move_item", topic: name === "another chat" ? "topic-2" : "topic-1", named: true });
      held.answer({ taskId: "", state: LEFT });
      await tick();
      expect(actionAnswers(s).at(-1)).toEqual({ type: "action", action: "move_item", ok: true, task_id: "" });
      expect(s.posted.filter((m) => m.type === "state")).toEqual([{ type: "state", state: LEFT.state }]);
      s.live.close();
    }
  }
});

test("a plugin without the workspace capability gets its action's answer and state as ever when the chat changes under it", async () => {
  for (const ending of ["answer", "fail"] as const) {
    const held = heldActions();
    const s = session({ topic: "topic-1", sendAction: held.sendAction });
    s.live.receive('{"type":"ready"}');
    s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
    await tick();
    // No chat is named for it: it runs where the page's host says, as before.
    expect(held.went).toEqual([{ action: "move_item", topic: undefined, named: false }]);
    s.live.chatChanged("topic-2");
    s.live.workspaceChanged();
    s.live.chatChanged("topic-1");
    // Asked at once after a change, it is busy and nothing else: no context is waited for.
    s.live.receive('{"action":"refresh","args":{}}');
    await tick();
    expect(actionAnswers(s)).toEqual([{ type: "action", action: "refresh", ok: false, code: "busy" }]);
    if (ending === "answer") held.answer({ taskId: "", state: LEFT });
    else held.fail("the command failed");
    await tick();
    expect(actionAnswers(s).at(-1)).toEqual(
      ending === "answer" ? { type: "action", action: "move_item", ok: true, task_id: "" } : { type: "action", action: "move_item", ok: false, code: "failed", error: "the command failed" },
    );
    expect(s.posted.filter((m) => m.type === "state")).toEqual(ending === "answer" ? [{ type: "state", state: LEFT.state }] : []);
    // And right after a change its next action goes, with no chat named.
    s.live.chatChanged("topic-3");
    s.live.receive('{"action":"refresh","args":{}}');
    await tick();
    expect(held.went.at(-1)).toEqual({ action: "refresh", topic: undefined, named: false });
    // Its `ready` is answered at once, whatever just changed.
    s.live.chatChanged("topic-4");
    s.live.receive('{"type":"ready"}');
    expect(s.posted.at(-1).type).toBe("init");
    s.live.close();
  }
});

test("a workspace plugin's page that has not heard of the chat it is beside cannot act in it", async () => {
  const held = heldActions();
  const s = workspaceSession({ context: ALPHA as CanvasContext }, { topic: "topic-1", sendAction: held.sendAction });
  s.live.receive('{"type":"ready"}');
  let answerRead: (value: unknown) => void = () => {};
  s.answers.push(new Promise((resolve) => (answerRead = resolve)));
  s.live.chatChanged("topic-2");
  // The page still has topic-1's context: what it asks now is about that chat, and is not sent to topic-2.
  s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
  await tick();
  expect(actionAnswers(s)).toEqual([{ type: "action", action: "move_item", ok: false, code: "context_changed" }]);
  expect(s.asked).toEqual([]);
  expect(held.went).toEqual([]);
  answerRead(BETA);
  await tick();
  expect(s.posted.at(-1)).toEqual({ type: "context_changed", context: BETA });
  s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
  await tick();
  expect(held.went).toEqual([{ action: "move_item", topic: "topic-2", named: true }]);
  held.answer();
  await tick();
  expect(actionAnswers(s).at(-1)).toEqual({ type: "action", action: "move_item", ok: true, task_id: "task_7" });

  // The same when the read found the workspace as it was (nothing is said) or failed (an error is):
  // the page is up to date either way, and may act.
  s.answers.push(BETA);
  s.live.workspaceChanged();
  await tick();
  s.live.receive('{"action":"move_item","args":{"id":"FT2"}}');
  await tick();
  expect(held.went).toHaveLength(2);
  held.answer();
  await tick();
  s.answers.push(unavailable());
  s.live.chatChanged("topic-3");
  await tick();
  expect(s.posted.at(-1).type).toBe("context_error");
  s.live.receive('{"action":"move_item","args":{"id":"FT3"}}');
  await tick();
  expect(held.went.at(-1)).toEqual({ action: "move_item", topic: "topic-3", named: true });
  s.live.close();
});

test("a workspace plugin's page that opens while the chat changes is given the context of the chat its actions run in", async () => {
  // The context was read for topic-1; by the page's `ready` the chat is topic-2, then topic-1 again.
  const held = heldActions();
  const reads: string[] = [];
  const answers: ((value: unknown) => void)[] = [];
  const t = workspaceSession(
    { context: ALPHA as CanvasContext },
    {
      topic: "topic-1",
      sendAction: held.sendAction,
      readContext: (topic: string) => {
        reads.push(topic);
        return new Promise((resolve) => answers.push(resolve));
      },
    },
  );
  t.live.chatChanged("topic-2");
  t.live.receive('{"type":"ready"}');
  // No `init` with topic-1's context while topic-2's is on its way.
  expect(t.posted).toEqual([]);
  t.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
  expect(actionAnswers(t)).toEqual([{ type: "action", action: "move_item", ok: false, code: "context_changed" }]);
  t.live.chatChanged("topic-1");
  // The answer about topic-2 comes late, after the chat is topic-1 again: it is no one's.
  answers[0](BETA);
  await tick();
  expect(t.posted.filter((m) => m.type !== "action")).toEqual([]);
  expect(reads).toEqual(["topic-2", "topic-1"]);
  answers[1](NONE);
  await tick();
  // One `init`, with what topic-1 has now (not what it had when the page was fetched), and no
  // `context_changed` after it.
  const rest = t.posted.filter((m) => m.type !== "action");
  expect(rest).toHaveLength(1);
  expect(rest[0].type).toBe("init");
  expect(rest[0].context).toEqual(NONE);
  t.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
  await tick();
  expect(held.went).toEqual([{ action: "move_item", topic: "topic-1", named: true }]);
  t.live.close();

  // A read that fails is an `init` with the error: the page still opens.
  const f = workspaceSession({ context: ALPHA as CanvasContext }, { topic: "topic-1" });
  f.answers.push(unavailable());
  f.live.chatChanged("topic-2");
  f.live.receive('{"type":"ready"}');
  expect(f.posted).toEqual([]);
  await tick();
  expect(f.posted).toHaveLength(1);
  expect("context" in f.posted[0]).toBe(false);
  expect(f.posted[0].context_error.code).toBe("workspace_unavailable");
  f.live.close();
});

test("a workspace plugin's page cannot act before init, and receives workspace_unavailable on workspace lookup failures", async () => {
  const held = heldActions();
  const s = workspaceSession({ context: ALPHA as CanvasContext }, { topic: "topic-1", sendAction: held.sendAction });
  // Before `ready` / `init`, the page has not been told any context yet.
  s.live.receive('{"action":"move_item","args":{"id":"FT0"}}');
  await tick();
  expect(actionAnswers(s)).toEqual([{ type: "action", action: "move_item", ok: false, code: "context_changed" }]);
  expect(held.went).toEqual([]);

  s.live.receive('{"type":"ready"}');
  s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
  await tick();
  expect(held.went).toEqual([{ action: "move_item", topic: "topic-1", named: true }]);
  const err = unavailable("the workspace could not be read: store locked");
  // Reject with a structured workspace_unavailable error: code is preserved.
  const s2 = workspaceSession(
    { context: ALPHA as CanvasContext },
    {
      topic: "topic-1",
      sendAction: async () => {
        throw err;
      },
    },
  );
  s2.live.receive('{"type":"ready"}');
  s2.live.receive('{"action":"refresh","args":{}}');
  await tick();
  expect(actionAnswers(s2)).toEqual([
    { type: "action", action: "refresh", ok: false, code: "workspace_unavailable", error: "the workspace could not be read: store locked" },
  ]);
  s2.live.close();

  // Arbitrary runtime error codes (such as network errors) stay "failed".
  const s3 = workspaceSession(
    { context: ALPHA as CanvasContext },
    {
      topic: "topic-1",
      sendAction: async () => {
        throw Object.assign(new Error("connection refused"), { code: "ECONNREFUSED" });
      },
    },
  );
  s3.live.receive('{"type":"ready"}');
  s3.live.receive('{"action":"refresh","args":{}}');
  await tick();
  expect(actionAnswers(s3)).toEqual([{ type: "action", action: "refresh", ok: false, code: "failed", error: "connection refused" }]);
  s3.live.close();
  s.live.close();
});

test("a draft that an action's own task made a topic is still the chat the action was sent beside", async () => {
  for (const continues of [true, false]) {
    const held = heldActions();
    const s = workspaceSession({ context: NONE }, { topic: "", sendAction: held.sendAction });
    s.live.receive('{"type":"ready"}');
    s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
    await tick();
    expect(held.went).toEqual([{ action: "move_item", topic: "", named: true }]);
    s.answers.push(ALPHA);
    s.live.chatChanged("topic-9", continues);
    held.answer({ taskId: "task_9" });
    await tick();
    // Any other change from the draft is a change under the action.
    expect(actionAnswers(s)).toEqual([
      continues ? { type: "action", action: "move_item", ok: true, task_id: "task_9" } : { type: "action", action: "move_item", ok: false, code: "context_changed" },
    ]);
    // The topic's context is told all the same.
    expect(s.posted.at(-1)).toEqual({ type: "context_changed", context: ALPHA });
    s.live.close();
  }
  // A chat changing again after the draft became a topic is a change under it.
  const held = heldActions();
  const s = workspaceSession({ context: NONE }, { topic: "", sendAction: held.sendAction });
  s.live.receive('{"type":"ready"}');
  s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
  await tick();
  s.answers.push(ALPHA, BETA);
  s.live.chatChanged("topic-9", true);
  s.live.chatChanged("topic-2");
  held.answer({ taskId: "task_9" });
  await tick();
  expect(actionAnswers(s)).toEqual([{ type: "action", action: "move_item", ok: false, code: "context_changed" }]);
  s.live.close();
});

test("a canvas is given its state, and a confirmed action starts its task and brings the new state", async () => {
  const s = session();
  s.live.receive('{"type":"ready"}');
  expect(s.posted).toEqual([{ type: "init", actions: ["move_item", "refresh"], state: { items: ["FT1"] }, ui_state: null, chat: true, can_open_session: false }]);

  s.live.receive('{"type":"ui_state","value":{"open":"FT1"}}');
  s.live.receive(JSON.stringify({ type: "ui_state", value: "x".repeat(CANVAS_UI_STATE_MAX) }));
  expect(Object.values(s.kept)).toEqual(['{"open":"FT1"}']);

  s.live.receive('{"action":"move_item","args":{"id":"FT1","to":"stop"}}');
  await tick();
  expect(s.asked).toEqual(["move_item"]);
  expect(s.sent).toEqual([{ action: "move_item", args: { id: "FT1", to: "stop" } }]);
  expect(s.posted[1]).toEqual({ type: "action", action: "move_item", ok: true, task_id: "task_1" });

  // The task's run writes the state later; the page is told once it changed, and only then.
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

test("a page without actions still follows its state: it is read again for as long as the page is open", async () => {
  const s = session({ canvas: normalizeCanvas({ ...CANVAS, id: "achievements", actions: [] }) });
  // Nothing is read before the page is up.
  s.setState({ state: { badges: 1 }, revision: "s2", problem: "" });
  await tick(40);
  expect(s.posted).toHaveLength(0);
  s.live.receive('{"type":"ready"}');
  await tick(40);
  expect(s.posted.slice(1)).toEqual([{ type: "state", state: { badges: 1 } }]);
  // Much later, a change still reaches the page.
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

test("an action that ran at once brings the state it left", async () => {
  const s = session({
    canvas: normalizeCanvas({ ...CANVAS, actions: [{ name: "set_goal", confirm: false, has_command: true }] }),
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
  // What it left is not sent twice: the next read finds the same revision.
  s.setState({ state: { goal: "century" }, revision: "s2", problem: "" });
  await tick(60);
  expect(s.posted).toHaveLength(3);
  s.live.close();
});

test("watched sessions report live and terminal states for existing keys, omit unknown keys, and open_session delegates silently", async () => {
  const activity = new Map<string, CanvasSessionStatus | "">([
    ["console:t_build", "running"],
    ["console:t_other_secret", "running"],
  ]);
  const opened: string[] = [];
  const watched: string[][] = [];
  let notifyHost = () => {};
  let unsubscribed = false;
  const s = session({
    sessions: {
      status: (key: string) => activity.get(key) || "",
      onWatch: (keys: string[]) => watched.push(keys),
      subscribe: (fn: () => void) => {
        notifyHost = fn;
        return () => {
          unsubscribed = true;
          notifyHost = () => {};
        };
      },
      open: (key: string) => opened.push(key),
    },
    sendAction: async () => ({ taskId: "task_9", session: "console:t_build" }),
  });

  s.live.receive('{"type":"ready"}');
  expect(s.posted[0].can_open_session).toBe(true);
  // Unknown session keys yield nothing: no existence oracle, and t_other_secret is not leaked.
  s.live.receive('{"type":"watch","sessions":["console:t_build","console:t_unknown"]}');
  expect(watched).toEqual([["console:t_build", "console:t_unknown"]]);
  expect(s.posted[1]).toEqual({ type: "sessions", sessions: { "console:t_build": "running" } });

  // Unchanged notifications send nothing.
  notifyHost();
  expect(s.posted).toHaveLength(2);

  // Transition through waiting, done, error, idle, then removed (omitted).
  activity.set("console:t_build", "waiting");
  notifyHost();
  expect(s.posted[2]).toEqual({ type: "sessions", sessions: { "console:t_build": "waiting" } });

  activity.set("console:t_build", "done");
  notifyHost();
  expect(s.posted[3]).toEqual({ type: "sessions", sessions: { "console:t_build": "done" } });

  activity.set("console:t_build", "error");
  notifyHost();
  expect(s.posted[4]).toEqual({ type: "sessions", sessions: { "console:t_build": "error" } });

  activity.set("console:t_build", "idle");
  notifyHost();
  expect(s.posted[5]).toEqual({ type: "sessions", sessions: { "console:t_build": "idle" } });

  activity.delete("console:t_build");
  notifyHost();
  expect(s.posted[6]).toEqual({ type: "sessions", sessions: {} });

  // Started task echoes its opaque session key when given; open_session sends no oracle answer back to the frame.
  s.live.receive('{"action":"move_item","args":{"id":"FT1"}}');
  await tick();
  expect(s.posted[7]).toEqual({ type: "action", action: "move_item", ok: true, task_id: "task_9", session: "console:t_build" });

  s.live.receive('{"type":"open_session","session":"console:t_build"}');
  expect(opened).toEqual(["console:t_build"]);
  expect(s.posted).toHaveLength(8);

  s.live.close();
  expect(unsubscribed).toBe(true);
  s.live.receive('{"type":"open_session","session":"console:t_build"}');
  expect(opened).toEqual(["console:t_build"]);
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

  // `confirm: false` in the manifest: sent without the question.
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

test("each plugin's page has an address of its own, on a host that names nothing", () => {
  const board = canvasBase("default", "board");
  expect(board).toMatch(/^https:\/\/c[0-9a-f]{16}\.plugin-canvas\.invalid\/$/);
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

const NOW = new Date().toISOString();
const plugin = (name: string, title: string, overrides: Record<string, unknown> = {}) => ({ name, enabled: true, canvas: { entry: "canvas/index.html", title }, ...overrides });
const plugins = (...items: unknown[]) => ({ body: { ok: true, active: true, items } });
const CHAT_API = {
  "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW }] } },
  "GET /proxy:/topic/topic-1/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
  "GET /settings/plugins/canvas/state": { body: { state: CANVAS.state, state_revision: CANVAS.state_revision } },
};
function chatTasks(...items: unknown[]) {
  return (request: any) => (request.uri?.includes("topic_id=topic-1") ? { body: { items } } : { body: { items: [] } });
}
function reply(id: string, task: string, output: string) {
  return { id, task, topic_id: "topic-1", created_at: NOW, started_at: NOW, finished_at: NOW, status: "done", result: { final: { output } } };
}
const page = (calls: { path: string; query: URLSearchParams }[], name: string) => calls.some((call) => call.path === "/settings/plugins/canvas" && call.query.get("name") === name);

/** A console with two topics that both used `name`, whose canvas is `canvas`; contexts are read from `contexts(topic)`. */
async function openWorkspaceConsole(name: string, canvas: Record<string, unknown>, contexts: (topic: string) => any, api: Record<string, unknown> = {}) {
  const topics = ["topic-1", "topic-2"].map((id) => ({ id, title: id, created_at: NOW, updated_at: NOW, plugins: [name] }));
  const opened = await openConsole({
    location: "/e/default/chat/topic-1",
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": { body: { items: topics } },
      "GET /proxy:/topic/topic-2/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      "GET /proxy:/tasks": chatTasks(),
      "GET /settings/plugins": plugins(plugin(name, "Board", { capabilities: canvas.capabilities ?? [] })),
      "GET /settings/plugins/canvas": { body: { ...canvas, id: name } },
      "GET /settings/plugins/canvas/context": (request: any) => contexts(request.query.get("topic_id") || ""),
      ...api,
    },
  });
  const { app, calls } = opened;
  const requests = (path: string) => calls.filter((call) => call.path === path).map((call) => `${call.query.get("name")}@${call.query.get("topic_id") ?? ""}`);
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  // The page's own request never names the chat: only a context read does.
  return { ...opened, pages: () => requests("/settings/plugins/canvas"), contexts: () => requests("/settings/plugins/canvas/context") };
}
const told = (app: any) => canvasPosts(app).filter((m) => m.type === "context_changed" || m.type === "context_error");

test("switching topics tells a workspace plugin's page the new chat's context without opening the page again", async () => {
  const byTopic: Record<string, unknown> = { "topic-1": ALPHA, "topic-2": BETA };
  const { app, pages, contexts } = await openWorkspaceConsole("board", WORKSPACE_CANVAS, (topic) => ({ body: { ok: true, context: byTopic[topic] ?? NONE } }));
  expect(pages()).toEqual(["board@"]);
  expect(canvasPosts(app)[0].context).toEqual(ALPHA);
  expect(contexts()).toEqual(["board@topic-1"]);

  await app.press("id:chat-topic-topic-2");
  await app.waitUntil(() => told(app).length === 1);
  expect(told(app)).toEqual([{ type: "context_changed", context: BETA }]);
  expect(contexts()).toEqual(["board@topic-1", "board@topic-2"]);
  await app.press("id:chat-topic-topic-1");
  await app.waitUntil(() => told(app).length === 2);
  expect(told(app)[1]).toEqual({ type: "context_changed", context: ALPHA });
  // The page itself was fetched once: it stayed where it was.
  expect(pages()).toEqual(["board@"]);
  expect(canvasPosts(app).filter((m) => m.type === "init")).toHaveLength(1);
});

test("a workspace the agent could not read reaches the page as an error, on opening and on a topic switch", async () => {
  let broken = true;
  const failure = { status: 503, body: { ok: false, code: "workspace_unavailable", error: "the workspace could not be read: the store is locked" } };
  const { app } = await openWorkspaceConsole("board", WORKSPACE_CANVAS, (topic) => (broken ? failure : { body: { ok: true, context: topic === "topic-2" ? BETA : NONE } }));
  // The page still opens: with the reason, and with no workspace of any kind.
  const init = canvasPosts(app)[0];
  expect(init.type).toBe("init");
  expect("context" in init).toBe(false);
  expect(init.context_error).toEqual({ code: "workspace_unavailable", error: "the workspace could not be read: the store is locked" });

  await app.press("id:chat-topic-topic-2");
  await app.waitUntil(() => told(app).length === 1);
  expect(told(app)[0]).toEqual({ type: "context_error", code: "workspace_unavailable", error: "the workspace could not be read: the store is locked" });
  for (const posted of canvasPosts(app)) expect(JSON.stringify(posted)).not.toContain('"workspace":null');

  // Once the agent can read it, the page is told without being asked (with the state's next read).
  broken = false;
  await app.waitUntil(() => told(app).length === 2, { timeout: 8000 });
  expect(told(app)[1]).toEqual({ type: "context_changed", context: BETA });
  // A chat that has none is a null that was read.
  await app.press("id:chat-topic-topic-1");
  await app.waitUntil(() => told(app).length === 3);
  expect(told(app)[2]).toEqual({ type: "context_changed", context: NONE });
});

// WorkspacePanel's part (CanvasPanel): it gives the page's view the chat's workspace as the chat
// page knows it, and whether a change of it is under way.
test("the canvas panel has the context read again when the chat page learns the topic's workspace is another", async () => {
  const byTopic: Record<string, unknown> = { "topic-1": NONE, "topic-2": BETA };
  const { app, contexts } = await openWorkspaceConsole(
    "board",
    WORKSPACE_CANVAS,
    (topic) => ({ body: { ok: true, context: byTopic[topic] } }),
    // The chat page learns topic-2's workspace a moment after the topic is shown.
    { "GET /proxy:/topic/topic-2/metadata": { delay: 400, body: { workspace: { workspace_dir: "/work/beta", source: "default" } } } },
  );
  expect(contexts()).toEqual(["board@topic-1"]);
  await app.press("id:chat-topic-topic-2");
  // Once for the topic, and once more for the workspace the chat page then shows.
  await app.waitUntil(() => contexts().length === 3, { timeout: 5000 });
  expect(contexts()).toEqual(["board@topic-1", "board@topic-2", "board@topic-2"]);
  // The page heard of the new chat's context once: the second read found it as it was.
  expect(told(app)).toEqual([{ type: "context_changed", context: BETA }]);
});

test("the canvas panel waits out a change of the workspace, then has the context read again even when the change failed", async () => {
  let detached = false;
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW, plugins: ["board"] }] } },
      "GET /proxy:/topic/topic-1/metadata": { body: { workspace: { workspace_dir: "/work/alpha", source: "attachment" } } },
      "GET /proxy:/workspace/tree": { body: { items: [] } },
      "GET /proxy:/tasks": chatTasks(),
      "GET /settings/plugins": plugins(plugin("board", "Board", { capabilities: ["workspace"] })),
      "GET /settings/plugins/canvas": { body: WORKSPACE_CANVAS },
      "GET /settings/plugins/canvas/context": () => ({ body: { ok: true, context: detached ? NONE : ALPHA } }),
      // The agent takes the workspace off, and its answer is lost on the way back.
      "DELETE /proxy:/workspace": () => {
        detached = true;
        return { delay: 1500, status: 502, body: { error: "bad gateway" } };
      },
    },
  });
  const contexts = () => calls.filter((call) => call.path === "/settings/plugins/canvas/context").length;
  await app.waitFor("id:chat-workspace-toggle");
  await app.press("id:chat-workspace-toggle");
  await app.waitFor("id:chat-workspace-panel");
  await app.press("id:chat-workspace-tab-workspace");
  await app.waitFor("id:chat-workspace-detach");
  await app.press("id:chat-workspace-detach");
  // The canvas is opened while the change is still under way.
  detached = false;
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  expect(canvasPosts(app)[0].context).toEqual(ALPHA);
  expect(contexts()).toBe(1);
  detached = true;
  await app.wait(500);
  expect(calls.some((call) => call.method === "DELETE")).toBe(true);
  expect(contexts()).toBe(1);
  // The change is over. The chat page still shows the workspace (it was told the change failed),
  // and the page is told what the agent says is so.
  await app.waitUntil(() => contexts() === 2, { timeout: 5000 });
  await app.waitUntil(() => told(app).length === 1);
  expect(told(app)).toEqual([{ type: "context_changed", context: NONE }]);
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
});

const QUIET_CANVAS = { ...CANVAS, actions: [{ name: "move_item", confirm: false }] };
const acted = (app: any) => canvasPosts(app).filter((m) => m.type === "action");

for (const workspace of [true, false]) {
  test(`an action sent beside one topic and answered beside another: ${workspace ? "a workspace plugin's page is told the chat changed" : "a plugin without the capability gets its answer as ever"}`, async () => {
    const ran: any[] = [];
    const byTopic: Record<string, unknown> = { "topic-1": ALPHA, "topic-2": BETA };
    const { app } = await openWorkspaceConsole("board", { ...QUIET_CANVAS, capabilities: workspace ? ["workspace"] : [] }, (topic) => ({ body: { ok: true, context: byTopic[topic] ?? NONE } }), {
      // A command that takes its time, and leaves a state of its own.
      "POST /settings/plugins/canvas/action": (request: any) => {
        ran.push(request.json);
        return { delay: 700, body: { ran: true, canvas_state: { state: { items: ["LEFT"] }, state_revision: "s9" } } };
      },
    });
    await app.host.send("morph.fixture.canvas.say", { message: { action: "move_item", args: { id: "FT1" } } });
    await app.waitUntil(() => ran.length === 1);
    await app.press("id:chat-topic-topic-2");
    if (workspace) await app.waitUntil(() => told(app).length === 1);
    await app.waitUntil(() => acted(app).length === 1, { timeout: 5000 });
    // It ran in the topic it was sent beside.
    expect(ran).toEqual([{ name: "board", action: "move_item", args: { id: "FT1" }, topic_id: "topic-1" }]);
    if (workspace) {
      expect(told(app)).toEqual([{ type: "context_changed", context: BETA }]);
      expect(acted(app)).toEqual([{ type: "action", action: "move_item", ok: false, code: "context_changed" }]);
      expect(canvasPosts(app).some((m) => m.type === "state" && JSON.stringify(m.state).includes("LEFT"))).toBe(false);
      // The page, told of topic-2, acts there.
      await app.host.send("morph.fixture.canvas.say", { message: { action: "move_item", args: { id: "FT2" } } });
      await app.waitUntil(() => acted(app).length === 2, { timeout: 5000 });
      expect(ran[1].topic_id).toBe("topic-2");
      expect(acted(app)[1]).toEqual({ type: "action", action: "move_item", ok: true, task_id: "" });
    } else {
      expect(acted(app)).toEqual([{ type: "action", action: "move_item", ok: true, task_id: "" }]);
      expect(canvasPosts(app).some((m) => m.type === "state" && JSON.stringify(m.state).includes("LEFT"))).toBe(true);
    }
  });
}

test("a workspace plugin's page opened while the topic changes starts with the context of the topic its actions run in", async () => {
  const ran: any[] = [];
  const byTopic: Record<string, unknown> = { "topic-1": ALPHA, "topic-2": BETA };
  const topics = ["topic-1", "topic-2"].map((id) => ({ id, title: id, created_at: NOW, updated_at: NOW, plugins: ["board"] }));
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": { body: { items: topics } },
      "GET /proxy:/topic/topic-2/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      "GET /proxy:/tasks": chatTasks(),
      "GET /settings/plugins": plugins(plugin("board", "Board", { capabilities: ["workspace"] })),
      "GET /settings/plugins/canvas": { body: { ...QUIET_CANVAS, capabilities: ["workspace"], id: "board" } },
      // Every read of a context takes a while: the topic changes under the first.
      "GET /settings/plugins/canvas/context": (request: any) => ({ delay: 600, body: { ok: true, context: byTopic[request.query.get("topic_id") || ""] ?? NONE } }),
      "POST /settings/plugins/canvas/action": (request: any) => {
        ran.push(request.json);
        return { body: { ran: true, canvas_state: { state: CANVAS.state, state_revision: CANVAS.state_revision } } };
      },
    },
  });
  const contexts = () => calls.filter((call) => call.path === "/settings/plugins/canvas/context").map((call) => call.query.get("topic_id"));
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => contexts().length === 1);
  await app.press("id:chat-topic-topic-2");
  await app.waitFor("id:plugin-canvas-web");
  // The page is up before topic-2's context is known.
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await app.host.send("morph.fixture.canvas.say", { message: { action: "move_item", args: { id: "FT1" } } });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "init"), { timeout: 5000 });
  expect(contexts()).toEqual(["topic-1", "topic-2"]);
  // What it was sent: a refusal for the action it asked knowing no context, then one `init`, topic-2's.
  const sent = canvasPosts(app).filter((m) => m.type !== "state");
  expect(sent.map((m) => m.type)).toEqual(["action", "init"]);
  expect(sent[0]).toEqual({ type: "action", action: "move_item", ok: false, code: "context_changed" });
  expect(sent[1].context).toEqual(BETA);
  expect(ran).toEqual([]);
  await app.host.send("morph.fixture.canvas.say", { message: { action: "move_item", args: { id: "FT1" } } });
  await app.waitUntil(() => ran.length === 1);
  expect(ran[0].topic_id).toBe("topic-2");
  expect(told(app)).toEqual([]);
});

test("a workspace plugin's action whose task makes the draft a topic is answered: the topic is its own doing", async () => {
  const ran: any[] = [];
  const { app, calls } = await openConsole({
    location: "/e/default/chat",
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topic/topic-new/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      "GET /proxy:/tasks": chatTasks(),
      "GET /settings/plugins": plugins(plugin("board", "Board", { capabilities: ["workspace"], version: "1.0.0", description: "A board", source: "github:me/board", skills: [], hooks: [] })),
      "GET /settings/plugins/canvas": { body: { ...QUIET_CANVAS, capabilities: ["workspace"] } },
      "GET /settings/plugins/canvas/context": (request: any) => ({ body: { ok: true, context: request.query.get("topic_id") === "topic-new" ? ALPHA : NONE } }),
      "POST /settings/plugins/canvas/action": (request: any) => {
        ran.push(request.json);
        return { delay: 300, body: { task_id: "task_new", topic_id: "topic-new" } };
      },
    },
  });
  const contexts = () => calls.filter((call) => call.path === "/settings/plugins/canvas/context").map((call) => call.query.get("topic_id"));
  await app.waitFor("id:chat-composer-add");
  await app.press("id:chat-composer-add");
  await app.press("Plugins");
  await app.waitFor("id:chat-topic-plugin-switch-board");
  await app.press("id:chat-topic-plugin-switch-board");
  await app.press("id:chat-topic-plugins-close");
  await app.waitFor("id:chat-canvas-panel >> id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  // A draft has no topic, so no workspace the agent knows of: nothing is asked of it.
  expect(canvasPosts(app)[0].context).toEqual(NONE);
  expect(contexts()).toEqual([]);
  await app.host.send("morph.fixture.canvas.say", { message: { action: "move_item", args: { id: "FT1" } } });
  await app.waitUntil(() => acted(app).length === 1, { timeout: 5000 });
  expect(ran).toEqual([{ name: "board", action: "move_item", args: { id: "FT1" }, topic_id: "" }]);
  expect(acted(app)[0].ok).toBe(true);
  expect(acted(app)[0].task_id).toBe("task_new");
  // And the page is told the context of the topic the draft became.
  await app.waitUntil(() => told(app).length === 1);
  expect(told(app)).toEqual([{ type: "context_changed", context: ALPHA }]);
  expect(contexts()).toEqual(["topic-new"]);
});

test("a workspace plugin's action that fails with workspace_unavailable reports that code to the page", async () => {
  const { app } = await openWorkspaceConsole(
    "board",
    { ...QUIET_CANVAS, capabilities: ["workspace"] },
    () => ({ body: { ok: true, context: ALPHA } }),
    {
      "POST /settings/plugins/canvas/action": {
        status: 503,
        body: { ok: false, code: "workspace_unavailable", error: "the workspace could not be read: the store is locked" },
      },
    },
  );
  await app.host.send("morph.fixture.canvas.say", { message: { action: "move_item", args: { id: "FT1" } } });
  await app.waitUntil(() => acted(app).length === 1, { timeout: 5000 });
  expect(acted(app)).toEqual([
    { type: "action", action: "move_item", ok: false, code: "workspace_unavailable", error: "the workspace could not be read: the store is locked" },
  ]);
});

test("a workspace plugin's page opened across an A→B→A switch re-reads fresh context before init", async () => {
  let reads = 0;
  const topics = ["topic-1", "topic-2"].map((id) => ({ id, title: id, created_at: NOW, updated_at: NOW, plugins: ["board"] }));
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": { body: { items: topics } },
      "GET /proxy:/topic/topic-2/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      "GET /proxy:/tasks": chatTasks(),
      "GET /settings/plugins": plugins(plugin("board", "Board", { capabilities: ["workspace"] })),
      "GET /settings/plugins/canvas": { body: { ...QUIET_CANVAS, capabilities: ["workspace"], id: "board" } },
      "GET /settings/plugins/canvas/context": (request: any) => {
        reads += 1;
        const topic = request.query.get("topic_id") || "";
        // First read of topic-1 is slow and stale (ALPHA); after A→B→A, topic-1 has NONE.
        return { delay: reads === 1 ? 1500 : 50, body: { ok: true, context: topic === "topic-1" ? (reads === 1 ? ALPHA : NONE) : BETA } };
      },
    },
  });
  const contexts = () => calls.filter((call) => call.path === "/settings/plugins/canvas/context").map((call) => call.query.get("topic_id"));
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => contexts().length === 1);
  // Switch A→B→A while the opening context read for topic-1 is still in flight.
  await app.press("id:chat-topic-topic-2");
  await app.press("id:chat-topic-topic-1");
  await app.waitFor("id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "init"), { timeout: 5000 });
  const inits = canvasPosts(app).filter((m) => m.type === "init");
  expect(inits).toHaveLength(1);
  expect(inits[0].context).toEqual(NONE);
  expect(contexts()).toEqual(["topic-1", "topic-1"]);
});

test("a plugin without the workspace capability asks for no context and hears of none when topics switch", async () => {
  const { app, pages, contexts } = await openWorkspaceConsole("board", CANVAS, () => ({ body: { ok: true, context: ALPHA } }));
  expect("context" in canvasPosts(app)[0]).toBe(false);
  await app.press("id:chat-topic-topic-2");
  await app.waitFor("id:chat-topic-topic-2");
  await app.wait(300);
  await app.press("id:chat-topic-topic-1");
  await app.wait(300);
  expect(told(app)).toEqual([]);
  expect(contexts()).toEqual([]);
  expect(pages()).toEqual(["board@"]);
});

test("a conversation that used a plugin with a page shows it in a sidebar of its own, by the reply's block or the toolbar", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(
        reply("t1", "Show my board", "Here it is.\n\n```canvas\nplugin=board\n```"),
        reply("t2", "And my notes", "Here.\n\n```canvas\nplugin=notes\n```"),
      ),
      "GET /settings/plugins": plugins(plugin("board", "Board"), plugin("notes", "Notes")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  // The reply's block is a way to the canvas; a reply read from the history opens nothing itself.
  await app.waitFor("id:chat-canvas-toggle");
  expect(app.shows("id:chat-canvas-panel")).toBe(false);
  expect(calls.some((call) => call.path === "/settings/plugins/canvas")).toBe(false);
  // The button names the plugin.
  expect(app.shows("Open the board canvas")).toBe(true);

  await app.press("id:chat-canvas-open >> nth=0");
  await app.waitFor("id:plugin-canvas-web");
  expect(page(calls, "board")).toBe(true);
  expect(calls.find((call) => call.path === "/settings/plugins/canvas")?.query.has("topic_id")).toBe(false);
  // A sidebar of its own, not a tab of the workspace panel; its tabs are the conversation's
  // canvases, each under the title the plugin gave its page.
  expect(app.shows("id:chat-canvas-panel") && !app.shows("id:chat-workspace-panel")).toBe(true);
  expect(app.shows("id:chat-canvas-panel >> text:Board")).toBe(true);
  await app.press("id:chat-canvas-tab-notes");
  await app.waitFor("id:chat-canvas-panel >> text:Notes");
  await app.waitUntil(() => page(calls, "notes"));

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
      "GET /proxy:/tasks": chatTasks(reply("t1", 'Canvas action `set_done` of plugin `todo-list`\n\n```json\n{\n  "done": true,\n  "id": "t6"\n}\n```', "Ticked t6.")),
      "GET /settings/plugins": plugins(),
    },
  });
  await app.waitFor("id:chat-canvas-action");
  for (const text of ["todo-list · set_done", "done", "true", "id", "t6"]) expect(app.shows(`id:chat-canvas-action >> text:${text}`)).toBe(true);
  expect(app.texts().some((text) => text.includes("Canvas action") || text.includes("```") || text.includes("{") || text === "CANVAS")).toBe(false);
});

test("an action's message is read only in the agent's own form", () => {
  expect(parseCanvasActionMessage('Canvas action `add_todo` of plugin `todo-list`\n\n````json\n{\n  "text": "Buy ``` milk"\n}\n````')).toEqual({
    action: "add_todo",
    plugin: "todo-list",
    args: { text: "Buy ``` milk" },
  });
  for (const text of [
    "Canvas action `add_todo` of plugin `todo-list`",
    'Please run Canvas action `x` of plugin `y`\n\n```json\n{}\n```',
    'Canvas action `x` of plugin `y`\n\n```json\n[1]\n```',
    'Canvas action `x` of plugin y\n\n```json\n{}\n```',
    // A skill's canvas, which is no more: its message is plain text.
    'Canvas action `x` of $y\n\n```json\n{}\n```',
  ]) {
    expect({ text, read: parseCanvasActionMessage(text) }).toEqual({ text, read: null });
  }
  expect(canvasActionArgs({ id: "t6", done: true, tags: ["a"] })).toEqual([
    { name: "done", value: "true" },
    { name: "id", value: "t6" },
    { name: "tags", value: '["a"]' },
  ]);
});

test("a conversation that names a plugin's skill has its canvas; one that used none has no way in", async () => {
  const named = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Add milk with $Board:add", "Added.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await named.app.waitFor("id:chat-canvas-toggle");
  await named.app.press("id:chat-canvas-toggle");
  await named.app.waitFor("id:plugin-canvas-web");

  // A plugin without a page, one that is switched off, and a skill that only shares a plugin's name.
  const plain = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Use $notes:add, $off:add and $board", "Added.")),
      "GET /settings/plugins": plugins(plugin("board", "Board"), { name: "notes", enabled: true }, plugin("off", "Off", { enabled: false })),
    },
  });
  await plain.app.waitFor("id:chat-workspace-toggle");
  await plain.app.waitFor("text:Added.");
  expect(plain.app.shows("id:chat-canvas-toggle")).toBe(false);
});

test("the plugins loaded in a topic are kept with it: the composer's Plugins entry loads and unloads them, and the canvas's edge is dragged", async () => {
  const saved: unknown[] = [];
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    // Wide enough for the conversation to be wider than the panel's least.
    width: 1800,
    api: {
      ...CHAT_API,
      // The topic has Notes loaded; nothing in its messages names a plugin.
      "GET /proxy:/topics": { body: { items: [{ id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW, plugins: ["notes"] }] } },
      "GET /proxy:/tasks": chatTasks(reply("t1", "Hello", "Hi.")),
      "GET /settings/plugins": plugins(plugin("board", "Board"), plugin("notes", "Notes"), { name: "plain", enabled: true }),
      "GET /settings/plugins/canvas": { body: CANVAS },
      "PUT /proxy:/topics/topic-1/plugins": (request: any) => {
        saved.push(request.json?.plugins);
        return { body: { id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW, plugins: request.json?.plugins } };
      },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  expect(app.shows("id:chat-canvas-panel")).toBe(false);

  // The entry lists the plugins that have a page, with what the topic has loaded switched on.
  await app.press("id:chat-composer-add");
  await app.press("Plugins");
  await app.waitFor("id:chat-topic-plugin-switch-board");
  expect(app.shows("id:chat-topic-plugin-switch-plain")).toBe(false);
  await app.press("id:chat-topic-plugin-switch-board");
  await app.waitUntil(() => saved.length === 1);
  expect(saved[0]).toEqual(["notes", "board"]);
  // Loaded, its page is beside the conversation, with a tab for each.
  await app.waitFor("id:chat-canvas-tab-board-selected");
  expect(app.shows("id:chat-canvas-tab-notes-idle")).toBe(true);
  await app.press("id:chat-topic-plugin-switch-notes");
  await app.waitUntil(() => saved.length === 2);
  expect(saved[1]).toEqual(["board"]);
  await app.waitUntil(() => !app.shows("id:chat-canvas-tab-notes-idle"));
  await app.press("id:chat-topic-plugins-close");

  // The panel starts at its least width and is dragged up to the conversation's own, no further.
  const width = () => app.layout("id:chat-right-panel")!.width;
  const before = width();
  expect(Math.abs(before - 440)).toBeLessThan(1.5);
  await app.drag("id:chat-canvas-edge", { x: -100, y: 0 });
  await app.waitUntil(() => Math.abs(width() - 540) < 1.5);
  await app.drag("id:chat-canvas-edge", { x: -4000, y: 0 });
  const most = width();
  expect(most).toBeGreaterThan(540);
  // The conversation (the columns less the topic list) is then as wide as the panel.
  expect(Math.abs(app.layout("id:chat-columns")!.width - 314 - most)).toBeLessThan(2);
  await app.drag("id:chat-canvas-edge", { x: 4000, y: 0 });
  await app.waitUntil(() => Math.abs(width() - 440) < 1.5);
});

test("a canvas the agent cannot give says why, with a retry", async () => {
  let fail = true;
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Show $board:show", "Here.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": () => (fail ? { status: 422, body: { error: "this plugin's canvas does not read" } } : { body: CANVAS }),
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-error");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);
  fail = false;
  await app.press("id:plugin-canvas-retry");
  await app.waitFor("id:plugin-canvas-web");
});

test("the composer's Plugins entry opens a canvas beside a brand-new draft conversation", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/chat",
    api: {
      ...CHAT_API,
      "GET /settings/plugins": plugins(plugin("board", "Board", { version: "1.0.0", description: "A board", source: "github:me/board", skills: [], hooks: [] })),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:chat-composer-add");
  await app.press("id:chat-composer-add");
  await app.press("Plugins");
  await app.waitFor("id:chat-topic-plugin-switch-board");
  await app.press("id:chat-topic-plugin-switch-board");
  await app.press("id:chat-topic-plugins-close");
  await app.waitFor("id:chat-canvas-panel >> id:plugin-canvas-web");
  expect(page(calls, "board")).toBe(true);
});

test("a reply's canvas block names the plugin whose canvas it opens", () => {
  expect(canvasBlockPlugins("Done.\n\n```canvas\nplugin=todo-list\n```\n")).toEqual(["todo-list"]);
  expect(canvasBlockPlugins('~~~canvas\nplugin = "board"\n~~~\nand\n```canvas\nplugin=notes\n```')).toEqual(["board", "notes"]);
  // Not a canvas block, no plugin, or a name that is no plugin's.
  for (const text of ["```js\nplugin=todo-list\n```", "```canvas\npath=x.html\n```", "```canvas\nplugin=../../etc\n```", "```canvas\nskill=todo-list\n```"]) {
    expect({ text, plugins: canvasBlockPlugins(text) }).toEqual({ text, plugins: [] });
  }
  for (const body of ["plugin=a b", "plugin=a/b", "plugin=..", "plugin=a..b", "skill=board"]) {
    expect({ body, plugin: canvasBlockPlugin(body) }).toEqual({ body, plugin: "" });
  }

  expect(splitArtifactSegments("Here.\n\n```canvas\nplugin=todo-list\n```\n\nBye.").map((segment) => [segment.kind, segment.plugin ?? segment.source?.trim()])).toEqual([
    ["markdown", "Here."],
    ["canvas", "todo-list"],
    ["markdown", "Bye."],
  ]);
  // A canvas block without a plugin, or one written for a skill's canvas, stays as it was written.
  expect(splitArtifactSegments("```canvas\nnope\n```")[0].kind).toBe("markdown");
  expect(splitArtifactSegments("```canvas\nskill=board\n```")[0].kind).toBe("markdown");
});

test("a message names a plugin by one of its skills", () => {
  expect(pluginReferences("show $achievements:show and $Daily-Mood:log.")).toEqual(["achievements", "daily-mood"]);
  // A name alone is a skill's, not a plugin's.
  expect(pluginReferences("use $board. and $notes-, not a$b:c or $x: y")).toEqual([]);
});

function makeWavBase64(samples: number[], rate = 8000): string {
  const dataBytes = samples.length * 2;
  const buf = new Uint8Array(44 + dataBytes);
  const view = new DataView(buf.buffer);
  const put = (at: number, tag: string) => {
    for (let i = 0; i < tag.length; i++) buf[at + i] = tag.charCodeAt(i);
  };
  put(0, "RIFF");
  view.setUint32(4, 36 + dataBytes, true);
  put(8, "WAVE");
  put(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, rate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  put(36, "data");
  view.setUint32(40, dataBytes, true);
  for (let i = 0; i < samples.length; i++) view.setInt16(44 + i * 2, samples[i], true);
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
  let out = "";
  for (let i = 0; i < buf.length; i += 3) {
    const a = buf[i];
    const b = i + 1 < buf.length ? buf[i + 1] : 0;
    const c = i + 2 < buf.length ? buf[i + 2] : 0;
    out += alphabet[a >> 2];
    out += alphabet[((a & 3) << 4) | (b >> 4)];
    out += i + 1 < buf.length ? alphabet[((b & 15) << 2) | (c >> 6)] : "=";
    out += i + 2 < buf.length ? alphabet[c & 63] : "=";
  }
  return out;
}

test("voice messages validate strictly and require the voice capability beside a chat", () => {
  expect(readCanvasMessage('{"type":"voice_start"}', ACTIONS)).toEqual({ type: "voice_start", meter: false });
  expect(readCanvasMessage('{"type":"voice_start","meter":true}', ACTIONS)).toEqual({ type: "voice_start", meter: true });
  expect(readCanvasMessage('{"type":"voice_start","meter":"yes"}', ACTIONS)).toEqual({ type: "voice_start", meter: false });
  expect(readCanvasMessage('{"type":"voice_stop"}', ACTIONS)).toEqual({ type: "voice_stop", send: true });
  expect(readCanvasMessage('{"type":"voice_stop","send":false}', ACTIONS)).toEqual({ type: "voice_stop", send: false });
  expect(readCanvasMessage('{"type":"voice_cancel"}', ACTIONS)).toEqual({ type: "voice_cancel" });
  expect(readCanvasMessage('{"type":"voice_shush"}', ACTIONS)).toEqual({ type: "voice_shush" });
  expect(readCanvasMessage('{"type":"voice_speak","text":" Hey there. "}', ACTIONS)).toEqual({
    type: "voice_speak",
    text: "Hey there.",
  });
  for (const bad of [
    '{"type":"voice_stop","send":"yes"}',
    '{"type":"voice_speak"}',
    '{"type":"voice_speak","text":"   "}',
    JSON.stringify({ type: "voice_speak", text: "x".repeat(CANVAS_SPEAK_MAX + 1) }),
  ]) {
    expect({ bad, heard: readCanvasMessage(bad, ACTIONS) }).toEqual({ bad, heard: null });
  }

  // Without `capabilities: ["voice"]`, voice bridge calls are refused.
  const plain = session();
  plain.live.receive('{"type":"ready"}');
  plain.posted.length = 0;
  plain.live.receive('{"type":"voice_start"}');
  expect(plain.posted).toEqual([{ type: "voice_error", code: "capability_not_declared" }]);
  plain.live.close();

  // With `capabilities: ["voice"]` but no chat (`chat: false`), voice bridge calls answer `no_topic`.
  const standalone = session({
    canvas: normalizeCanvas({ ...CANVAS, capabilities: ["voice"] }),
    chat: false,
  });
  standalone.live.receive('{"type":"ready"}');
  expect(standalone.posted[0].capabilities).toEqual(["voice"]);
  expect(standalone.posted[0].voice).toEqual({ available: false, can_record: false, can_speak: false, can_meter: false, can_pitch: false, state: "idle" });
  standalone.posted.length = 0;
  standalone.live.receive('{"type":"voice_start"}');
  expect(standalone.posted).toEqual([{ type: "voice_error", code: "no_topic" }]);
  standalone.live.close();
});

test("a voice-capable canvas runs a button-driven turn with mic levels, cues and lip-sync levels", async () => {
  let onMicLevel = null as ((level: number) => void) | null;
  const spokenTexts: string[] = [];
  const submitted: string[] = [];
  let liveReply: ConversationReply | null = null;
  let resolvePlay = null as ((res: { ok: boolean }) => void) | null;
  const wav = makeWavBase64(new Array(800).fill(16384), 8000);

  const controller = createCanvasVoiceController({
    endpointRef: () => "default",
    canTranscribe: async () => true,
    canSpeak: async () => true,
    transcribe: async () => "Je voudrais un café",
    speak: async (_ref, text) => {
      spokenTexts.push(text);
      return { data: wav, type: "audio/wav" };
    },
    send: async (text) => {
      submitted.push(text);
      return "task_call_1";
    },
    reply: (taskId) => (taskId === "task_call_1" ? liveReply : null),
    recorder: {
      available: () => true,
      support: async () => "",
      levels: () => true,
      start: async () => ({ ok: true }),
      stop: async () => ({ id: "f1", name: "turn.webm", size: 120, type: "audio/webm", preview: "" }),
      cancel: () => {},
      onLevel: (fn) => {
        onMicLevel = fn;
        return () => {
          onMicLevel = null;
        };
      },
      onEnded: () => () => {},
    },
    player: {
      available: () => true,
      play: () =>
        new Promise((resolve) => {
          resolvePlay = resolve;
        }),
      stop: () => {
        resolvePlay?.({ ok: false });
        resolvePlay = null;
      },
    },
    stepMs: 20,
  });

  const s = session({
    canvas: normalizeCanvas({ ...CANVAS, capabilities: ["voice"] }),
    voice: controller,
  });
  s.live.receive('{"type":"ready"}');
  await tick(10);
  expect(s.posted.some((msg) => msg.type === "voice" && msg.can_record === true && msg.can_speak === true)).toBe(true);
  s.posted.length = 0;

  // Person taps to start speaking.
  s.live.receive('{"type":"voice_start"}');
  await tick(10);
  onMicLevel?.(0.62);
  expect(s.posted).toEqual([
    { type: "voice", state: "recording", level: 0 },
    { type: "voice", state: "recording", level: 0.62 },
  ]);
  s.posted.length = 0;

  // Person taps to finish turn and let the character respond.
  s.live.receive('{"type":"voice_stop"}');
  await tick(10);
  expect(submitted).toEqual(["Je voudrais un café"]);
  expect(s.posted.map((m) => m.state)).toEqual(["transcribing", "thinking", "thinking"]);
  expect(s.posted.at(-1)?.task_id).toBe("task_call_1");
  s.posted.length = 0;

  // Streaming reply arrives cleanly with markdown emphasis.
  liveReply = { text: "Un café, *encore*?", done: true, failed: false };
  controller.notifyReply();
  await tick(30);
  expect(spokenTexts).toEqual(["Un café, encore?"]);
  const speakingMsg = s.posted.find((m) => m.type === "voice" && m.state === "speaking");
  expect(speakingMsg?.level).toBeGreaterThan(0.4);

  resolvePlay?.({ ok: true });
  await tick(15);
  expect(s.posted.at(-1)).toEqual({
    type: "voice",
    state: "idle",
    level: 0,
    turn: 1,
    agent_text: "Un café, encore?",
  });

  s.live.close();
  controller.dispose();
});

test("a listen-only recording tells the level and the pitch, transcribes nothing, and needs no transcription route", async () => {
  let onMic = null as ((level: number, pitch?: number) => void) | null;
  const started: unknown[] = [];
  let cancelled = 0;
  let stopped = 0;
  let transcribed = 0;
  const make = (pitches: boolean) =>
    createCanvasVoiceController({
      endpointRef: () => "default",
      // No transcription and no speech route: a turn cannot be recorded, a listen-only one can.
      canTranscribe: async () => false,
      canSpeak: async () => false,
      transcribe: async () => {
        transcribed += 1;
        return "";
      },
      speak: async () => ({ data: "", type: "audio/wav" }),
      send: async () => "",
      reply: () => null,
      recorder: {
        available: () => true,
        support: async () => "",
        levels: () => true,
        pitches: () => pitches,
        start: async (options) => {
          started.push(options);
          return { ok: true };
        },
        stop: async () => {
          stopped += 1;
          return null;
        },
        cancel: () => {
          cancelled += 1;
        },
        onLevel: (fn) => {
          onMic = fn;
          return () => {
            onMic = null;
          };
        },
        onEnded: () => () => {},
      },
      player: { available: () => false, play: async () => ({ ok: false }), stop: () => {} },
    });

  const controller = make(true);
  const s = session({ canvas: normalizeCanvas({ ...CANVAS, capabilities: ["voice"] }), voice: controller });
  s.live.receive('{"type":"ready"}');
  await tick(10);
  expect(s.posted.filter((msg) => msg.type === "voice").at(-1)).toEqual({
    type: "voice",
    state: "idle",
    level: 0,
    can_record: false,
    can_speak: false,
    can_meter: true,
    can_pitch: true,
  });
  s.posted.length = 0;

  // A turn is refused (nothing transcribes it); listening is not.
  s.live.receive('{"type":"voice_start"}');
  await tick(10);
  expect(s.posted).toEqual([{ type: "voice_error", code: "unsupported" }]);
  expect(started).toEqual([]);
  s.posted.length = 0;

  s.live.receive('{"type":"voice_start","meter":true}');
  await tick(10);
  expect(started).toEqual([{ preview: false, lang: "en-US", level: true, levelOnly: true, pitch: true }]);
  onMic?.(0.4, 196.04);
  onMic?.(0.02, 0);
  onMic?.(0.5);
  expect(s.posted).toEqual([
    { type: "voice", state: "recording", level: 0, meter: true },
    { type: "voice", state: "recording", level: 0.4, pitch: 196, meter: true },
    { type: "voice", state: "recording", level: 0.02, pitch: 0, meter: true },
    { type: "voice", state: "recording", level: 0.5, meter: true },
  ]);
  s.posted.length = 0;

  // Stopping it lets go of the recording: nothing is transcribed, with or without `send`.
  s.live.receive('{"type":"voice_stop"}');
  await tick(10);
  expect(s.posted).toEqual([{ type: "voice", state: "idle", level: 0 }]);
  expect({ cancelled, stopped, transcribed }).toEqual({ cancelled: 1, stopped: 0, transcribed: 0 });
  onMic?.(0.9, 220);
  expect(s.posted.length).toBe(1);
  s.live.close();
  controller.dispose();

  // A host that tells no pitch: the levels come without one, and it is not asked for.
  started.length = 0;
  const plain = make(false);
  const p = session({ canvas: normalizeCanvas({ ...CANVAS, capabilities: ["voice"] }), voice: plain });
  p.live.receive('{"type":"ready"}');
  await tick(10);
  expect(p.posted.filter((msg) => msg.type === "voice").at(-1)?.can_pitch).toBe(false);
  p.posted.length = 0;
  p.live.receive('{"type":"voice_start","meter":true}');
  await tick(10);
  onMic?.(0.3, 150);
  expect(started).toEqual([{ preview: false, lang: "en-US", level: true, levelOnly: true }]);
  expect(p.posted.at(-1)).toEqual({ type: "voice", state: "recording", level: 0.3, meter: true });
  p.live.receive('{"type":"voice_cancel"}');
  p.live.close();
  plain.dispose();
});

test("the desktop canvas panel expands over the conversation and restores without unmounting", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    height: 800,
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:chat-canvas-maximize");
  await app.waitFor("id:plugin-canvas-web");

  // Expand button sits on the exact same 28pt centre line and 38pt circle height as the toolbar pill toggles.
  const expandBox = app.layout("id:chat-canvas-maximize")!;
  const toggleBox = app.layout("id:chat-canvas-toggle")!;
  expect(expandBox.height).toBe(toggleBox.height);
  expect(Math.abs(expandBox.y + expandBox.height / 2 - (toggleBox.y + toggleBox.height / 2))).toBeLessThan(0.5);
  expect(app.shows("id:chat-canvas-close")).toBe(false);

  // Beside the conversation, the right panel keeps the 4pt resizer gutter and the canvas sits in its 12pt framed inset.
  const rightBefore = app.layout("id:chat-right-panel")!;
  const panelBefore = app.layout("id:chat-canvas-panel")!;
  const frameBefore = app.layout("id:plugin-canvas-frame")!;
  expect(Math.abs(rightBefore.width - 440)).toBeLessThan(2);
  expect(Math.abs(panelBefore.x - rightBefore.x - 4)).toBeLessThan(0.5);
  expect(Math.abs(frameBefore.x - panelBefore.x - 12)).toBeLessThan(0.5);
  expect(Math.abs(panelBefore.width - frameBefore.width - 24)).toBeLessThan(0.5);
  expect(app.shows("id:chat-canvas-edge")).toBe(true);

  await app.press("id:chat-canvas-maximize");
  await app.waitUntil(() => app.layout("id:chat-right-panel")!.width > 800);
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
  expect(app.shows("id:chat-canvas-edge")).toBe(false);
  expect(app.shows("id:chat-canvas-close")).toBe(false);

  // Expanded, both the resizer gutter and the outer card margin are gone so the canvas runs flush.
  const rightExpanded = app.layout("id:chat-right-panel")!;
  const panelExpanded = app.layout("id:chat-canvas-panel")!;
  const frameExpanded = app.layout("id:plugin-canvas-frame")!;
  const webExpanded = app.layout("id:plugin-canvas-web")!;
  expect(Math.abs(panelExpanded.x - rightExpanded.x)).toBeLessThan(0.5);
  expect(Math.abs(panelExpanded.width - rightExpanded.width)).toBeLessThan(0.5);
  expect(Math.abs(frameExpanded.x - panelExpanded.x)).toBeLessThan(0.5);
  expect(Math.abs(frameExpanded.width - panelExpanded.width)).toBeLessThan(0.5);
  expect(Math.abs(webExpanded.x - rightExpanded.x)).toBeLessThan(0.5);
  expect(Math.abs(webExpanded.width - rightExpanded.width)).toBeLessThan(0.5);

  await app.press("id:chat-canvas-maximize");
  await app.waitUntil(() => Math.abs(app.layout("id:chat-right-panel")!.width - 440) < 2);
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
  expect(app.shows("id:chat-canvas-edge")).toBe(true);
  const rightRestored = app.layout("id:chat-right-panel")!;
  const panelRestored = app.layout("id:chat-canvas-panel")!;
  const frameRestored = app.layout("id:plugin-canvas-frame")!;
  expect(Math.abs(panelRestored.x - rightRestored.x - 4)).toBeLessThan(0.5);
  expect(Math.abs(frameRestored.x - panelRestored.x - 12)).toBeLessThan(0.5);
  expect(Math.abs(panelRestored.width - frameRestored.width - 24)).toBeLessThan(0.5);
});

/* ---------- `canvas.start_expanded` ---------- */

const expandedPlugin = (name: string, title: string) => plugin(name, title, { canvas: { entry: "canvas/index.html", title, start_expanded: true } });
/** The topic list with the plugins each topic has loaded. */
const loadedTopics = (loaded: Record<string, string[]>) => ({
  body: { items: Object.entries(loaded).map(([id, names]) => ({ id, title: id, created_at: NOW, updated_at: NOW, plugins: names })) },
});
type ConsoleApp = Awaited<ReturnType<typeof openConsole>>["app"];
/** Beside the conversation the panel has its edge to drag; expanded it has none. */
const beside = (app: ConsoleApp) => app.shows("id:chat-canvas-panel") && app.shows("id:chat-canvas-edge");
const expanded = (app: ConsoleApp) => app.shows("id:chat-canvas-panel") && !app.shows("id:chat-canvas-edge") && app.layout("id:chat-right-panel")!.width > 800;

test("start_expanded: the toolbar opens the page expanded, a restored page stays restored through tabs, and a new opening expands again", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": loadedTopics({ "topic-1": ["notes", "board"] }),
      "GET /proxy:/tasks": chatTasks(reply("t1", "Show my board", "Here it is.\n\n```canvas\nplugin=board\n```")),
      "GET /settings/plugins": plugins(expandedPlugin("board", "Board"), plugin("notes", "Notes")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.waitFor("id:chat-canvas-open");
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => expanded(app));
  expect(app.shows("id:chat-canvas-open")).toBe(false);

  // Restored by the person: the reply's button for the page that is there, and the tabs, leave it so.
  await app.press("id:chat-canvas-maximize");
  await app.waitUntil(() => beside(app));
  await app.press("id:chat-canvas-open");
  await app.wait(400);
  expect(beside(app)).toBe(true);
  await app.press("id:chat-canvas-tab-notes");
  await app.press("id:chat-canvas-tab-board");
  await app.wait(400);
  expect(beside(app)).toBe(true);

  // From another plugin's page the button changes the page: it opens as its manifest asks.
  await app.press("id:chat-canvas-tab-notes");
  await app.press("id:chat-canvas-open");
  await app.waitUntil(() => expanded(app));

  // Shut and opened again is a new opening; one whose page does not ask stays beside.
  await app.press("id:chat-canvas-maximize");
  await app.waitUntil(() => beside(app));
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => !app.shows("id:chat-canvas-panel"));
  await app.press("id:chat-canvas-open");
  await app.waitUntil(() => expanded(app));
  await app.press("id:chat-canvas-tab-notes");
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => !app.shows("id:chat-canvas-panel"));
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => beside(app));
});

test("start_expanded: a reply that ends with the plugin's block, and the Plugins switch, open the page expanded", async () => {
  let done = false;
  const running = { id: "t1", task: "Show my board", topic_id: "topic-1", created_at: NOW, started_at: NOW, status: "running" };
  const ended = reply("t1", "Show my board", "Here it is.\n\n```canvas\nplugin=board\n```");
  const api = {
    ...CHAT_API,
    "GET /settings/plugins": plugins(expandedPlugin("board", "Board")),
    "GET /settings/plugins/canvas": { body: CANVAS },
  };
  const replied = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    api: {
      ...api,
      "GET /proxy:/tasks": (request: any) => chatTasks(done ? ended : running)(request),
      "GET /proxy:/tasks/t1": () => ({ body: done ? ended : running }),
    },
  });
  await replied.app.waitFor("text:Show my board");
  expect(replied.app.shows("id:chat-canvas-panel")).toBe(false);
  done = true;
  await replied.app.waitFor("id:plugin-canvas-web", { timeout: 15000 });
  await replied.app.waitUntil(() => expanded(replied.app));

  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    api: { ...api, "GET /proxy:/tasks": chatTasks(reply("t1", "Hello", "Hi.")) },
  });
  await app.waitFor("text:Hi.");
  await app.press("id:chat-composer-add");
  await app.press("Plugins");
  await app.waitFor("id:chat-topic-plugin-switch-board");
  await app.press("id:chat-topic-plugin-switch-board");
  await app.press("id:chat-topic-plugins-close");
  await app.waitUntil(() => expanded(app));
});

test("start_expanded is not followed at the phone layout's width, and is one point above it", async () => {
  for (const width of [390, 980, 981]) {
    const { app } = await openConsole({
      location: "/e/default/chat/topic-1",
      width,
      height: 844,
      api: {
        ...CHAT_API,
        "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
        "GET /settings/plugins": plugins(expandedPlugin("board", "Board")),
        "GET /settings/plugins/canvas": { body: CANVAS },
      },
    });
    await app.waitFor("id:chat-canvas-toggle");
    await app.press("id:chat-canvas-toggle");
    await app.waitFor("id:plugin-canvas-web");
    if (width <= 980) {
      // The full-width sheet, as without the field.
      await app.waitUntil(() => Math.abs(app.layout("id:chat-canvas-panel")!.width - width) < 1);
      expect(app.shows("id:chat-canvas-close")).toBe(true);
      expect(app.shows("id:chat-right-panel")).toBe(false);
    } else {
      expect(app.shows("id:chat-right-panel")).toBe(true);
      expect(app.shows("id:chat-canvas-edge")).toBe(false);
    }
  }
});

test("start_expanded is followed in the Linux desktop app as in a browser and on macOS: the page is inline everywhere", async () => {
  const api = {
    ...CHAT_API,
    "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
    "GET /settings/plugins": plugins(expandedPlugin("board", "Board")),
    "GET /settings/plugins/canvas": { body: CANVAS },
  };
  for (const options of [
    { runtime: "desktop", os: "linux", features: ["pickFile", "saveFile"] },
    { os: "linux" },
    { runtime: "desktop", os: "macos", features: ["pickFile", "saveFile"] },
  ]) {
    const { app } = await openConsole({ location: "/e/default/chat/topic-1", width: 1800, api, ...options } as any);
    await app.waitFor("id:chat-canvas-toggle");
    await app.press("id:chat-canvas-toggle");
    await app.waitUntil(() => expanded(app));
    await app.waitFor("id:plugin-canvas-web");
  }
});

test("the Linux desktop app without WebKitGTK says what to install, and Retry asks again", async () => {
  let available = false;
  let reads = 0;
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    runtime: "desktop",
    os: "linux",
    features: ["pickFile", "saveFile"],
    modules: { nsh: { "WebView.available": () => available } },
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": () => {
        reads += 1;
        return { body: CANVAS };
      },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-missing-webkit");
  expect(app.shows("text:WebKitGTK 6.0 is required")).toBe(true);
  expect(app.texts().some((text) => text.includes("libwebkitgtk-6.0-4"))).toBe(true);
  expect(app.shows("id:plugin-canvas-web")).toBe(false);
  // Installed meanwhile: Retry reads the canvas again and the page shows.
  const before = reads;
  available = true;
  await app.press("id:plugin-canvas-missing-webkit-retry");
  await app.waitFor("id:plugin-canvas-web");
  expect(reads).toBe(before + 1);
  expect(app.shows("id:plugin-canvas-missing-webkit")).toBe(false);
});

// Elsewhere a web view that is not there is nsh's own to say (its placeholder): no hint.
test("no WebKitGTK hint outside the Linux desktop app", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    runtime: "desktop",
    os: "macos",
    features: ["pickFile", "saveFile"],
    modules: { nsh: { "WebView.available": () => false } },
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-missing-webkit")).toBe(false);
});

test("start_expanded: opening an unavailable plugin does not re-expand a restored canvas", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": loadedTopics({ "topic-1": ["board"] }),
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open missing", "Try this.\n\n```canvas\nplugin=missing\n```")),
      "GET /settings/plugins": plugins(expandedPlugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => expanded(app));
  await app.press("id:chat-canvas-maximize");
  await app.waitUntil(() => beside(app));
  await app.press("id:chat-canvas-open");
  await app.wait(400);
  expect(beside(app)).toBe(true);
});

test("start_expanded: a page that opens another conversation is beside it, not over it", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": loadedTopics({ "topic-1": ["board"], "topic-2": [] }),
      "GET /proxy:/tasks": (request: any) =>
        request.uri?.includes("topic_id=topic-2")
          ? { body: { items: [{ ...reply("t2", "Build it", "Built."), topic_id: "topic-2" }] } }
          : chatTasks(reply("t1", "Hello", "Hi."))(request),
      "GET /settings/plugins": plugins(expandedPlugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitUntil(() => expanded(app));
  await app.host.send("morph.fixture.canvas.say", { message: { type: "open_session", session: "console:topic-2" } });
  await app.waitFor("text:Built.");
  await app.waitUntil(() => beside(app));
});

test("at mobile width the canvas sheet has an aligned close button, renders flush edge-to-edge, and closes on press", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 390,
    height: 844,
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:chat-canvas-close");
  await app.waitFor("id:plugin-canvas-web");

  expect(app.shows("id:chat-canvas-maximize")).toBe(false);
  expect(app.shows("id:chat-canvas-edge")).toBe(false);

  const panel = app.layout("id:chat-canvas-panel")!;
  const tab = app.layout("id:chat-canvas-tab-board")!;
  const title = app.layout("id:chat-canvas-title")!;
  const close = app.layout("id:chat-canvas-close")!;
  const frame = app.layout("id:plugin-canvas-frame")!;
  const web = app.layout("id:plugin-canvas-web")!;

  // Close button and leading tab are both 38pt circles inside symmetric 44pt pills (16pt from each
  // sheet edge, so each inner button is 19pt in), sharing the title's centre line.
  expect(Math.abs(close.height - 38)).toBeLessThan(0.5);
  expect(Math.abs(close.width - 38)).toBeLessThan(0.5);
  const closeCenterY = close.y + close.height / 2;
  const tabCenterY = tab.y + tab.height / 2;
  const titleCenterY = title.y + title.height / 2;
  expect(Math.abs(closeCenterY - tabCenterY)).toBeLessThan(0.5);
  expect(Math.abs(closeCenterY - titleCenterY)).toBeLessThan(0.5);

  const tabLeftInset = tab.x - panel.x;
  const closeRightInset = panel.x + panel.width - (close.x + close.width);
  expect(Math.abs(tabLeftInset - 19)).toBeLessThan(0.5);
  expect(Math.abs(closeRightInset - 19)).toBeLessThan(0.5);
  expect(Math.abs(closeRightInset - tabLeftInset)).toBeLessThan(0.5);

  // Canvas view runs flush edge-to-edge with no 12pt outer margin.
  expect(Math.abs(frame.x - panel.x)).toBeLessThan(0.5);
  expect(Math.abs(frame.width - panel.width)).toBeLessThan(0.5);
  expect(Math.abs(web.x - panel.x)).toBeLessThan(0.5);
  expect(Math.abs(web.width - panel.width)).toBeLessThan(0.5);

  await app.press("id:chat-canvas-close");
  await app.waitUntil(() => !app.shows("id:chat-canvas-panel"));
  expect(app.shows("id:chat-canvas-close")).toBe(false);
});

test("inline WebView hides while an action confirmation modal is open and restores immediately when it resolves", async () => {
  const ran: unknown[] = [];
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    runtime: "desktop",
    os: "macos",
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
      "POST /settings/plugins/canvas/action": (request: any) => {
        ran.push(request.json);
        return { body: { task_id: "task_confirm_1", topic_id: "topic-1" } };
      },
    },
  });

  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);

  // Trigger a confirmed action from the inline canvas page: <WebView> must hide so the GPUI modal
  // is not occluded by the native WKWebView/WebView2 child view.
  await app.host.send("morph.fixture.canvas.say", {
    message: { action: "move_item", args: { id: "FT1", to: "done" } },
  });
  await app.waitFor("text:Run “move_item”?");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);

  // Confirming resolves the modal and immediately restores <WebView> visibility.
  await app.press("text:Run");
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
  expect(ran).toEqual([{ name: "board", action: "move_item", args: { id: "FT1", to: "done" }, topic_id: "topic-1" }]);

  // Cancelling also restores visibility.
  await app.host.send("morph.fixture.canvas.say", {
    message: { action: "move_item", args: { id: "FT2", to: "stop" } },
  });
  await app.waitFor("text:Run “move_item”?");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);
  await app.press("text:Cancel");
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
});

// Hidden, a WebKitGTK page is made 0x0 and never paints again; GTK draws the dialogs over it.
test("on the Linux desktop the WebView stays shown beneath a confirmation and an app modal", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    runtime: "desktop",
    os: "linux",
    reducedMotion: true,
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });

  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-web");

  await app.host.send("morph.fixture.canvas.say", {
    message: { action: "move_item", args: { id: "FT1", to: "done" } },
  });
  await app.waitFor("text:Run “move_item”?");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
  await app.press("text:Cancel");
  await app.waitFor("text:Run “move_item”?", { state: "gone" });
  expect(app.shows("id:plugin-canvas-web")).toBe(true);

  await app.press("id:chat-composer-add");
  await app.press("Plugins");
  await app.waitFor("id:chat-topic-plugins-close");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
});

test("inline WebView hides beneath full-screen overlays (VoiceMode) and app modals, and stays visible inside its own Settings modal", async () => {
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    runtime: "desktop",
    os: "macos",
    reducedMotion: true,
    features: ["pickFile", "saveFile", "voiceRecord", "voiceLevel", "audioPlay"],
    host: {
      "morph.voice.support": "",
      "morph.voice.start": { ok: true, echoCancelled: true },
      "morph.voice.stop": { id: "rec-1", name: "voice.webm", size: 1200, type: "audio/webm", preview: "" },
      "morph.voice.cancel": null,
      "morph.audio.play": { ok: true },
      "morph.audio.stop": null,
    },
    api: {
      ...CHAT_API,
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /proxy:/voice/transcribe": { body: { available: true, profile: "ears", model: "hears" } },
      "GET /proxy:/voice/speech": { body: { available: true, profile: "voice", model: "speaks" } },
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": { body: CANVAS },
    },
  });

  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);

  // Starting a full-screen voice conversation hides the native inline <WebView>, and ending it
  // restores <WebView> visibility.
  await app.waitFor("id:chat-composer-talk");
  await app.press("id:chat-composer-talk");
  await app.waitFor("id:voice-mode");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);

  await app.press("id:voice-mode-end");
  await app.waitFor("id:voice-mode", { state: "gone" });
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);

  // Opening an unrelated app modal over the chat workspace (e.g. TopicPluginsDialog) also hides
  // the inline <WebView>, and closing the modal restores it.
  await app.press("id:chat-composer-add");
  await app.press("Plugins");
  await app.waitFor("id:chat-topic-plugins-close");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);

  await app.press("id:chat-topic-plugins-close");
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
});

test("inline WebView inside Settings plugin canvas Modal stays visible until another modal opens above it", async () => {
  const { app } = await openConsole({
    location: "/e/default/settings/plugins",
    runtime: "desktop",
    os: "macos",
    reducedMotion: true,
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /settings/plugins": plugins(
        plugin("board", "Board", { version: "1.0.0", description: "A board", source: "github:me/board", skills: [], hooks: [] }),
      ),
      "GET /settings/plugins/canvas": {
        body: { ...CANVAS, actions: [{ name: "move_item", confirm: true, has_command: true, schema: { type: "object" } }] },
      },
    },
  });

  await app.waitFor("label:board");
  await app.press("label:board");
  await app.waitFor("id:plugins-canvas-open");
  await app.press("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-dialog");
  await app.waitFor("id:plugin-canvas-web");
  // Mounted inside its own enclosing Modal: must stay visible.
  expect(app.shows("id:plugin-canvas-web")).toBe(true);

  // Opening confirm() on top of the canvas Modal must hide the <WebView> until dismissed.
  await app.host.send("morph.fixture.canvas.say", {
    message: { action: "move_item", args: { id: "FT1", to: "done" } },
  });
  await app.waitFor("text:Run “move_item”?");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);

  await app.press("text:Cancel");
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
});

test("isIgnoredCanvasWebError ignores blocked external links inside a canvas without swallowing load or termination errors", () => {
  const base = canvasBase("default", "board");
  expect(
    isIgnoredCanvasWebError(
      {
        code: CANVAS_WEBVIEW_ACCESS_DENIED,
        url: "https://github.com/org/repo/pull/42",
        message: "navigation to https://github.com/org/repo/pull/42 is not granted",
      },
      base,
    ),
  ).toBe(true);
  expect(
    isIgnoredCanvasWebError(
      {
        code: CANVAS_WEBVIEW_ACCESS_DENIED,
        url: `${base}index.html`,
        message: "navigation is not granted",
      },
      base,
    ),
  ).toBe(false);
  // Once `navigationLocked` closes `allowNavigation` to `[]` after the initial `load_html` starts,
  // blocked same-origin reloads or relative navigations under `*.plugin-canvas.invalid` are ignored
  // so the live canvas stays mounted instead of hitting DNS resolution for `.invalid`.
  expect(
    isIgnoredCanvasWebError(
      {
        code: CANVAS_WEBVIEW_ACCESS_DENIED,
        url: base,
        message: `navigation to ${base} is not granted`,
      },
      base,
      true,
    ),
  ).toBe(true);
  expect(
    isIgnoredCanvasWebError(
      {
        code: CANVAS_WEBVIEW_ACCESS_DENIED,
        url: `${base}index.html`,
        message: "navigation is not granted",
      },
      base,
      true,
    ),
  ).toBe(true);
  expect(
    isIgnoredCanvasWebError(
      {
        code: CANVAS_WEBVIEW_ACCESS_DENIED,
        message: "html requires webview capability",
      },
      base,
      true,
    ),
  ).toBe(false);
  expect(
    isIgnoredCanvasWebError(
      {
        code: CANVAS_WEBVIEW_TERMINATED,
        message: "WebView web content process terminated",
      },
      base,
    ),
  ).toBe(false);
  expect(isIgnoredCanvasWebError({ message: "load failed" }, base)).toBe(false);
});

test("WebView process termination auto-reloads once, falls back to Retry on repeat crash, ignores blocked external links, and tab menu Reload canvas refreshes in place", async () => {
  let reads = 0;
  let savedPlugins: unknown[] = [];
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    runtime: "desktop",
    os: "linux",
    reducedMotion: true,
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": loadedTopics({ "topic-1": ["board"] }),
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(plugin("board", "Board")),
      "GET /settings/plugins/canvas": () => {
        reads += 1;
        return { body: { ...CANVAS, state_revision: `s${reads}` } };
      },
      "PUT /proxy:/topics/topic-1/plugins": (request: any) => {
        savedPlugins.push(request.json?.plugins);
        return { body: { id: "topic-1", title: "topic-1", created_at: NOW, updated_at: NOW, plugins: request.json?.plugins } };
      },
    },
  });

  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:plugin-canvas-web");
  expect(reads).toBe(1);

  // Clicking an external link inside the canvas emits ERR_ACCESS_DENIED for that external URL;
  // the live canvas WebView must stay mounted without reloading or showing an error.
  await app.host.send("morph.fixture.canvas.error", {
    code: CANVAS_WEBVIEW_ACCESS_DENIED,
    url: "https://github.com/org/repo",
    message: "navigation to https://github.com/org/repo is not granted by webview allowNavigation",
  });
  await app.wait(60);
  expect(reads).toBe(1);
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
  expect(app.shows("id:plugin-canvas-error")).toBe(false);

  // Once the page is live (`ready`), a blocked same-origin reload/navigation under
  // `*.plugin-canvas.invalid` (locked out by `allowNavigation={[]}`) also keeps the canvas mounted.
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  const base = canvasBase("default", "board");
  await app.host.send("morph.fixture.canvas.error", {
    code: CANVAS_WEBVIEW_ACCESS_DENIED,
    url: base,
    message: `navigation to ${base} is not granted`,
  });
  await app.wait(60);
  expect(reads).toBe(1);
  expect(app.shows("id:plugin-canvas-web")).toBe(true);
  expect(app.shows("id:plugin-canvas-error")).toBe(false);

  // First ERR_NSH_WEBVIEW_TERMINATED automatically reloads the canvas once in place.
  await app.host.send("morph.fixture.canvas.error", {
    code: CANVAS_WEBVIEW_TERMINATED,
    message: "WebView web content process terminated",
  });
  await app.waitUntil(() => reads === 2);
  await app.waitFor("id:plugin-canvas-web");
  expect(app.shows("id:plugin-canvas-error")).toBe(false);

  // An immediate second crash stops auto-reloading, unmounts the dead blank WebView, and reveals Retry.
  await app.host.send("morph.fixture.canvas.error", {
    code: CANVAS_WEBVIEW_TERMINATED,
    message: "WebView web content process terminated",
  });
  await app.waitFor("id:plugin-canvas-error");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);
  expect(app.shows("id:plugin-canvas-retry")).toBe(true);
  expect(reads).toBe(2);

  // Pressing Retry resets the budget and brings the WebView back.
  await app.press("id:plugin-canvas-retry");
  await app.waitFor("id:plugin-canvas-web");
  expect(reads).toBe(3);
  expect(app.shows("id:plugin-canvas-error")).toBe(false);

  // A non-terminated WebView error also unmounts the WebView so the error + Retry view is visible.
  await app.host.send("morph.fixture.canvas.error", {
    message: "WebKit failed to render main frame",
  });
  await app.waitFor("id:plugin-canvas-error");
  expect(app.shows("id:plugin-canvas-web")).toBe(false);
  await app.press("id:plugin-canvas-retry");
  await app.waitFor("id:plugin-canvas-web");
  expect(reads).toBe(4);

  // Right-clicking the canvas tab exposes "Reload canvas" without unloading the plugin from the topic.
  await app.rightClick("id:chat-canvas-tab-board-selected");
  await app.waitFor("text:Reload canvas");
  await app.press("text:Reload canvas");
  await app.waitUntil(() => reads === 5);
  await app.waitFor("id:plugin-canvas-web");
  expect(savedPlugins).toEqual([]);
});

test("plugin logos render in TopicPluginsDialog and Canvas tabs with fallback, and logout clears the plugin logo cache", async () => {
  const expiresAt = new Date(Date.now() + 86400000).toISOString();
  const logoRequests: string[] = [];
  const boardWithLogo = {
    ...plugin("board", "Board"),
    logo: "logo.png",
    logo_hash: "aabbccddeeff0011",
  };
  const notesNoLogo = plugin("notes", "Notes");
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1800,
    password: true,
    reducedMotion: true,
    kv: { mistermorph_console_auth_v1: JSON.stringify({ token: "token-1", expiresAt, account: "console" }) },
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": loadedTopics({ "topic-1": ["board", "notes"] }),
      "GET /proxy:/tasks": chatTasks(reply("t1", "Open $board:show", "Ready.")),
      "GET /settings/plugins": plugins(boardWithLogo, notesNoLogo),
      "GET /settings/plugins/canvas": { body: CANVAS },
      "GET /proxy/download:/plugins/logo": (req: any) => {
        logoRequests.push(String(req.uri || ""));
        return { status: 200, headers: { "content-type": "image/png" }, body: "logo-png-bytes" };
      },
    },
  });

  // Open the Canvas sidebar: both tabs render 34pt round PluginLogo plates, each filling its 38pt tab's
  // circle inside the 2pt ring (centred in it); the tab and its circle stay 38pt.
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:chat-canvas-tab-logo-board");
  await app.waitFor("id:chat-canvas-tab-logo-notes");
  for (const name of ["board", "notes"]) {
    const logo = app.layout(`id:chat-canvas-tab-logo-${name}`)!;
    const tab = app.layout(`id:chat-canvas-tab-${name}`)!;
    expect([name, logo.width, logo.height]).toEqual([name, 34, 34]);
    expect([name, tab.width, tab.height]).toEqual([name, 38, 38]);
    expect([name, logo.x - tab.x, logo.y - tab.y]).toEqual([name, 2, 2]);
  }
  expect(app.shows("id:chat-canvas-tab-notes-selected")).toBe(true);
  expect(app.shows("id:chat-canvas-tab-board-idle")).toBe(true);
  // The logo tells the selected tab: full strength, the other faded (and gray), glyph or image.
  const logoOpacity = (name: string) => Math.round((app.viewStyle(`id:chat-canvas-tab-logo-${name}`)?.opacity ?? -1) * 100) / 100;
  expect([logoOpacity("notes"), logoOpacity("board")]).toEqual([1, 0.6]);
  await app.waitUntil(() => logoRequests.length === 1);
  expect(logoRequests).toEqual(["/plugins/logo?name=board&v=aabbccddeeff0011"]);
  await app.waitFor("id:chat-canvas-tab-logo-board-image");
  const tabPlate = app.layout("id:chat-canvas-tab-logo-board")!;
  const tabImage = app.layout("id:chat-canvas-tab-logo-board-image")!;
  expect({ x: tabImage.x, y: tabImage.y, width: tabImage.width, height: tabImage.height }).toEqual({
    x: tabPlate.x,
    y: tabPlate.y,
    width: 34,
    height: 34,
  });
  // Choosing the other tab swaps them, and back.
  await app.press("id:chat-canvas-tab-board");
  await app.waitFor("id:chat-canvas-tab-board-selected");
  expect([logoOpacity("notes"), logoOpacity("board")]).toEqual([0.6, 1]);
  await app.press("id:chat-canvas-tab-notes");
  await app.waitFor("id:chat-canvas-tab-notes-selected");
  expect([logoOpacity("notes"), logoOpacity("board")]).toEqual([1, 0.6]);

  // Open TopicPluginsDialog: both plugins show 32pt leading PluginLogo plates (board hits cache).
  await app.waitFor("id:chat-composer-add");
  await app.press("id:chat-composer-add");
  await app.press("Plugins");
  await app.waitFor("id:chat-topic-plugin-logo-board");
  await app.waitFor("id:chat-topic-plugin-logo-notes");
  expect(app.layout("id:chat-topic-plugin-logo-board")?.width).toBe(32);
  expect(app.layout("id:chat-topic-plugin-logo-board")?.height).toBe(32);
  expect(logoRequests.length).toBe(1);
  await app.press("id:chat-topic-plugins-close");
  await app.waitFor("id:chat-topic-plugins", { state: "gone" });

  // Logout clears the module plugin logo cache so the next session fetches /plugins/logo again.
  await app.host.send("morph.pop", { location: "/e/default/settings/general" });
  await app.waitFor("id:settings-logout");
  await app.press("id:settings-logout");
  await app.waitFor("id:login-password");
  await app.type("id:login-password", "secret");
  await app.press("role:button[Log in]");
  await app.waitFor("text:topic-1");
  await app.press("text:topic-1");
  await app.waitFor("id:chat-canvas-toggle");
  await app.press("id:chat-canvas-toggle");
  await app.waitFor("id:chat-canvas-tab-logo-board");
  await app.waitUntil(() => logoRequests.length === 2);
  expect(logoRequests).toEqual([
    "/plugins/logo?name=board&v=aabbccddeeff0011",
    "/plugins/logo?name=board&v=aabbccddeeff0011",
  ]);
});

/* ---------- FT377: concurrent command actions, 128-session watch, and workbench surface ---------- */

test("up to 8 confirm:false command actions run concurrently with echoed req_id while task-backed and confirm:true actions stay single-flight busy", async () => {
  expect(CANVAS_CONCURRENT_COMMAND_ACTIONS_MAX).toBe(8);
  const normalized = normalizeCanvas({
    ...CANVAS,
    surface: "both",
    actions: [
      { name: "fast_cmd", confirm: false, has_command: true },
      { name: "legacy_cmd", confirm: false, command: "echo ok" },
      { name: "confirmed_cmd", confirm: true, has_command: true },
      { name: "chat_task", confirm: false, has_command: false },
    ],
  });
  expect(normalized.surface).toBe("both");
  expect(normalized.actions).toEqual([
    { name: "fast_cmd", confirm: false, has_command: true, has_entry: false },
    { name: "legacy_cmd", confirm: false, has_command: true, has_entry: false },
    { name: "confirmed_cmd", confirm: true, has_command: true, has_entry: false },
    { name: "chat_task", confirm: false, has_command: false, has_entry: false },
  ]);
  expect(normalizeCanvas({ ...CANVAS, surface: "invalid" }).surface).toBe("topic");

  const pending = new Map<string, { resolve: (v: any) => void; reject: (e: Error) => void }>();
  const s = session({
    canvas: normalized,
    sendAction: (action: string, args: Record<string, unknown>) =>
      new Promise((resolve, reject) => {
        pending.set(String(args.slot || action), { resolve, reject });
      }),
  });
  s.live.receive('{"type":"ready"}');

  // req_id is echoed on immediate refusals (unknown_action, invalid_args), and non-string/number req_id is omitted.
  s.live.receive('{"action":"nope","args":{},"req_id":"r-unknown"}');
  s.live.receive('{"action":"fast_cmd","args":[1],"req_id":0}');
  s.live.receive('{"action":"nope","args":{},"req_id":{"bad":1}}');
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "nope", ok: false, code: "unknown_action", req_id: "r-unknown" },
    { type: "action", action: "fast_cmd", ok: false, code: "invalid_args", req_id: 0 },
    { type: "action", action: "nope", ok: false, code: "unknown_action" },
  ]);
  s.posted.length = 0;

  // Dispatch 8 concurrent confirm:false command actions.
  for (let i = 1; i <= 8; i++) {
    const req_id = i % 2 === 0 ? i : `cmd-${i}`;
    s.live.receive(JSON.stringify({ action: i === 8 ? "legacy_cmd" : "fast_cmd", args: { slot: `s${i}` }, req_id }));
  }
  await tick();
  expect(pending.size).toBe(8);

  // A 9th command action, a task-backed action, and a confirm:true command action are all refused as busy with their req_id.
  s.live.receive('{"action":"fast_cmd","args":{"slot":"s9"},"req_id":"cmd-9"}');
  s.live.receive('{"action":"chat_task","args":{"slot":"task-overlap"},"req_id":"task-1"}');
  s.live.receive('{"action":"confirmed_cmd","args":{"slot":"confirm-overlap"},"req_id":99}');
  await tick();
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "fast_cmd", ok: false, code: "busy", req_id: "cmd-9" },
    { type: "action", action: "chat_task", ok: false, code: "busy", req_id: "task-1" },
    { type: "action", action: "confirmed_cmd", ok: false, code: "busy", req_id: 99 },
  ]);
  s.posted.length = 0;

  // Complete out of order (slot 5 fails, slot 2 succeeds, then remaining succeed).
  pending.get("s5")!.reject(new Error("boom-5"));
  pending.get("s2")!.resolve({ taskId: "", state: { state: { rev: 2 }, revision: "s2", problem: "" } });
  await tick();
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "fast_cmd", ok: false, code: "failed", error: "boom-5", req_id: "cmd-5" },
    { type: "action", action: "fast_cmd", ok: true, task_id: "", req_id: 2 },
  ]);
  s.posted.length = 0;

  for (const i of [1, 3, 4, 6, 7, 8]) {
    pending.get(`s${i}`)!.resolve({ taskId: "" });
  }
  await tick();
  expect(actionAnswers(s)).toHaveLength(6);
  s.posted.length = 0;

  // Once command flights drain, a task-backed action runs exclusively and blocks both task and command actions while busy.
  s.live.receive('{"action":"chat_task","args":{"slot":"t1"},"req_id":"task-live"}');
  await tick();
  expect(pending.has("t1")).toBe(true);
  s.live.receive('{"action":"fast_cmd","args":{"slot":"blocked-cmd"},"req_id":"cmd-during-task"}');
  s.live.receive('{"action":"chat_task","args":{"slot":"t2"}}');
  await tick();
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "fast_cmd", ok: false, code: "busy", req_id: "cmd-during-task" },
    { type: "action", action: "chat_task", ok: false, code: "busy" },
  ]);
  pending.get("t1")!.resolve({ taskId: "task_42", session: "console:topic-1" });
  await tick();
  expect(actionAnswers(s).at(-1)).toEqual({
    type: "action",
    action: "chat_task",
    ok: true,
    task_id: "task_42",
    session: "console:topic-1",
    req_id: "task-live",
  });
  s.live.close();
});

test("workbench surface nav|both appears in the sidebar's plugin rows and the phone's Plugins sheet, watches 128 sessions with done/error/idle states, and navigates via open_session", async () => {
  expect(CANVAS_WATCH_SESSIONS_MAX).toBe(128);
  const keys128 = Array.from({ length: 128 }, (_, i) => `console:t_${i}`);
  expect(readCanvasMessage(JSON.stringify({ type: "watch", sessions: keys128 }), ACTIONS)).toEqual({
    type: "watch",
    sessions: keys128,
  });
  expect(
    readCanvasMessage(JSON.stringify({ type: "watch", sessions: [...keys128, "console:t_128"] }), ACTIONS),
  ).toBeNull();

  const navOnly = plugin("workbench", "Workbench", {
    title: "Workbench",
    logo: "logo.png",
    logo_hash: "1122334455667788",
    skills: [],
    hooks: [],
    canvas: {
      entry: "canvas/index.html",
      title: "Ops Workbench",
      surface: "nav",
      actions: [{ name: "ping", confirm: false, has_command: true }],
    },
  });
  const bothSurface = plugin("hybrid", "Hybrid", {
    canvas: { entry: "canvas/index.html", title: "Hybrid Board", surface: "both" },
  });
  const topicOnly = plugin("notes", "Notes", {
    canvas: { entry: "canvas/index.html", title: "Topic Notes", surface: "topic" },
  });
  const disabledNav = plugin("disabled_wb", "Disabled", {
    enabled: false,
    canvas: { entry: "canvas/index.html", title: "Disabled WB", surface: "nav" },
  });

  const activityRows = keys128.map((key, i) => {
    const id = key.slice("console:".length);
    if (i === 0) return { id, status: "running", running: 1 };
    if (i === 1) return { id, status: "waiting", running: 1, waiting: 1 };
    if (i === 2) return { id, status: "", latest_done_task_id: "d2", latest_done_at: NOW, latest_outcome: "done" };
    if (i === 3) return { id, status: "", latest_outcome: "error" };
    return { id, status: "" };
  });

  const actionCalls: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/chat/topic-1",
    width: 1400,
    height: 800,
    reducedMotion: true,
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": {
        body: {
          items: [
            { id: "topic-1", title: "Ops", created_at: NOW, updated_at: NOW },
            { id: "topic-target", title: "Target Thread", created_at: NOW, updated_at: NOW },
          ],
        },
      },
      "GET /proxy:/topic/topic-target/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      "GET /proxy:/topics/activity": { body: { now: NOW, topics: activityRows } },
      "GET /proxy:/tasks": (request: any) =>
        request.uri?.includes("topic_id=topic-target")
          ? { body: { items: [{ ...reply("tt1", "Deploy", "Deployed cleanly."), topic_id: "topic-target" }] } }
          : chatTasks(reply("t1", "Hello", "Hi."))(request),
      "GET /settings/plugins": plugins(navOnly, bothSurface, topicOnly, disabledNav),
      "GET /proxy/download:/plugins/logo": { status: 200, headers: { "content-type": "image/png" }, body: "png-bytes" },
      "GET /settings/plugins/canvas": (req: any) => {
        const name = req.query.get("name");
        if (name === "workbench") {
          return {
            body: {
              ...CANVAS,
              id: "workbench",
              name: "Ops Workbench",
              surface: "nav",
              actions: [{ name: "ping", confirm: false, has_command: true }],
            },
          };
        }
        if (name === "hybrid") {
          return { body: { ...CANVAS, id: "hybrid", name: "Hybrid Board", surface: "both" } };
        }
        return { status: 404, body: { ok: false, error: `plugin ${name} is not installed` } };
      },
      "POST /settings/plugins/canvas/action": (req: any) => {
        actionCalls.push(req.json);
        return { body: { ok: true, ran: true, canvas_state: { state: { pong: true }, state_revision: "s_pong" } } };
      },
    },
  });

  // Desktop sidebar lists enabled nav and both plugins, and omits topic-only and disabled plugins.
  await app.waitFor("id:nav-plugin-workbench");
  await app.waitFor("id:nav-plugin-hybrid");
  // Rows of their own (FT389): under Memories and their line, over the line above Usage.
  const navTop = (id: string) => app.layout(`id:${id}`)!.y;
  expect(navTop("nav-plugins-separator")).toBeGreaterThan(navTop("nav-memories"));
  expect(navTop("nav-plugin-hybrid")).toBeGreaterThan(navTop("nav-plugins-separator"));
  expect(navTop("nav-plugin-workbench")).toBeLessThan(navTop("nav-separator"));
  expect(navTop("nav-settings")).toBeGreaterThan(navTop("nav-plugin-workbench"));
  expect(app.shows("id:nav-plugin-notes")).toBe(false);
  expect(app.shows("id:nav-plugin-disabled_wb")).toBe(false);
  expect(app.shows("id:nav-plugin-workbench >> text:Ops Workbench")).toBe(true);

  // Per-topic composer Plugins dialog includes topic and both, and excludes nav-only.
  await app.waitFor("id:chat-composer-add");
  await app.press("id:chat-composer-add");
  // By its text, exactly: other controls have "Plugins" in their names.
  await app.press("text:/^Plugins$/");
  await app.waitFor("id:chat-topic-plugin-switch-notes");
  expect(app.shows("id:chat-topic-plugin-switch-hybrid")).toBe(true);
  expect(app.shows("id:chat-topic-plugin-switch-workbench")).toBe(false);
  await app.press("id:chat-topic-plugins-close");
  await app.waitFor("id:chat-topic-plugins", { state: "gone" });

  // The phone's bottom navigation lists nav|both plugins on its Plugins sheet (FT386), not in More.
  await app.setViewport(390, 844);
  await app.host.send("morph.pop", { location: "/e/default/contacts" });
  await app.waitFor("id:mobile-nav-plugins");
  await app.press("id:mobile-nav-plugins");
  await app.waitFor("id:mobile-plugins-plugin-workbench");
  expect(app.shows("id:mobile-plugins-plugin-hybrid")).toBe(true);
  expect(app.shows("id:mobile-plugins-plugin-notes")).toBe(false);
  await app.press("id:mobile-nav-more");
  await app.waitFor("id:mobile-more-settings");
  expect(app.count("id:mobile-more-plugin-workbench")).toBe(0);
  expect(app.count("id:mobile-more-plugin-hybrid")).toBe(0);
  await app.press("id:mobile-nav-more");
  await app.setViewport(1400, 800);

  // Navigate to the standalone workbench route via the sidebar entry.
  await app.waitFor("id:nav-plugin-workbench");
  await app.press("id:nav-plugin-workbench");
  await app.waitFor("id:plugin-canvas-page");
  await app.waitFor("id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "init"));
  const initMsg = canvasPosts(app).find((m) => m.type === "init");
  expect(initMsg.chat).toBe(false);
  expect(initMsg.can_open_session).toBe(true);

  // Watch 127 activity keys + 1 listed zero-task topic; verify 128 keys reported with running/waiting/done/error/idle, and nonexistent omitted.
  const watchList = [...keys128.slice(0, 127), "console:topic-target"];
  await app.host.send("morph.fixture.canvas.say", { message: { type: "watch", sessions: watchList } });
  await app.waitUntil(() =>
    canvasPosts(app).some((m) => m.type === "sessions" && Object.keys(m.sessions || {}).length === 128),
  );
  const sessionsMsg = canvasPosts(app).filter((m) => m.type === "sessions").at(-1)!;
  expect(sessionsMsg.sessions["console:t_0"]).toBe("running");
  expect(sessionsMsg.sessions["console:t_1"]).toBe("waiting");
  expect(sessionsMsg.sessions["console:t_2"]).toBe("done");
  expect(sessionsMsg.sessions["console:t_3"]).toBe("error");
  expect(sessionsMsg.sessions["console:t_4"]).toBe("idle");
  expect(sessionsMsg.sessions["console:topic-target"]).toBe("idle");

  // Nonexistent keys are omitted.
  await app.host.send("morph.fixture.canvas.say", {
    message: { type: "watch", sessions: ["console:t_2", "console:t_3", "console:does-not-exist"] },
  });
  await app.waitUntil(() =>
    canvasPosts(app).some((m) => m.type === "sessions" && Object.keys(m.sessions || {}).length === 2),
  );
  expect(canvasPosts(app).filter((m) => m.type === "sessions").at(-1)!.sessions).toEqual({
    "console:t_2": "done",
    "console:t_3": "error",
  });

  // Command action works on standalone workbench page with echoed req_id.
  await app.host.send("morph.fixture.canvas.say", {
    message: { action: "ping", args: { n: 1 }, req_id: "wb-1" },
  });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "action" && m.req_id === "wb-1"));
  expect(actionCalls).toEqual([{ name: "workbench", action: "ping", args: { n: 1 }, topic_id: "" }]);

  // open_session from workbench navigates to /e/default/chat/topic-target.
  await app.host.send("morph.fixture.canvas.say", {
    message: { type: "open_session", session: "console:topic-target" },
  });
  await app.waitFor("text:Deployed cleanly.");

  // Unknown plugin on workbench route shows PluginCanvasView load error cleanly without crashing.
  await app.host.send("morph.pop", { location: "/e/default/plugins/missing_plugin" });
  await app.waitFor("id:plugin-canvas-error");
  expect(app.shows("id:plugin-canvas-retry")).toBe(true);

  // Settings > Plugins > Open preview dialog also supports open_session and closes the modal on navigation.
  await app.host.send("morph.pop", { location: "/e/default/settings/plugins" });
  await app.waitFor("label:workbench");
  await app.press("label:workbench");
  await app.waitFor("id:plugins-canvas-open");
  await app.press("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-dialog");
  await app.waitFor("id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", {
    message: { type: "open_session", session: "console:topic-target" },
  });
  await app.waitFor("id:plugins-canvas-dialog", { state: "gone" });
  await app.waitFor("text:Deployed cleanly.");
});

test("standalone canvas refuses task-backed actions client-side with no_topic without confirm while command actions run", async () => {
  const sentCalls: { action: string; args: unknown }[] = [];
  const s = session({
    chat: false,
    canvas: normalizeCanvas({
      ...CANVAS,
      actions: [
        { name: "confirm_task", confirm: true, has_command: false },
        { name: "silent_task", confirm: false, has_command: false },
        { name: "confirm_cmd", confirm: true, has_command: true },
        { name: "fast_cmd", confirm: false, has_command: true },
      ],
    }),
    sendAction: async (action: string, args: unknown) => {
      sentCalls.push({ action, args });
      return { taskId: "", state: { state: { ok: true }, revision: "s_cmd", problem: "" } };
    },
  });
  s.live.receive('{"type":"ready"}');

  s.live.receive('{"action":"confirm_task","args":{"x":1},"req_id":"r-confirm-task"}');
  s.live.receive('{"action":"silent_task","args":{},"req_id":7}');
  s.live.receive('{"action":"confirm_task","args":{}}');
  await tick();
  expect(s.asked).toEqual([]);
  expect(sentCalls).toEqual([]);
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "confirm_task", ok: false, code: "no_topic", req_id: "r-confirm-task" },
    { type: "action", action: "silent_task", ok: false, code: "no_topic", req_id: 7 },
    { type: "action", action: "confirm_task", ok: false, code: "no_topic" },
  ]);
  s.posted.length = 0;

  // Command actions (both confirm: false and confirm: true) remain unaffected when chat is false.
  s.live.receive('{"action":"fast_cmd","args":{"a":1},"req_id":"r-fast"}');
  await tick();
  s.live.receive('{"action":"confirm_cmd","args":{"b":2},"req_id":"r-confirmed"}');
  await tick();
  expect(s.asked).toEqual(["confirm_cmd"]);
  expect(sentCalls).toEqual([
    { action: "fast_cmd", args: { a: 1 } },
    { action: "confirm_cmd", args: { b: 2 } },
  ]);
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "fast_cmd", ok: true, task_id: "", req_id: "r-fast" },
    { type: "action", action: "confirm_cmd", ok: true, task_id: "", req_id: "r-confirmed" },
  ]);
  s.live.close();
});

test("workbench and Settings preview paginate zero-task topics beyond page 1, stream live activity in preview, and refuse standalone task actions", async () => {
  const wbPlugin = plugin("workbench", "Workbench", {
    title: "Workbench",
    skills: [],
    hooks: [],
    canvas: {
      entry: "canvas/index.html",
      title: "Ops Workbench",
      surface: "nav",
      actions: [
        { name: "ping", confirm: false, has_command: true },
        { name: "ask_agent", confirm: true, has_command: false },
      ],
    },
  });

  let liveStatus: "running" | "" = "running";
  let liveOutcome: "done" | undefined;
  let activityRequests = 0;
  const topicCursorsRequested: string[] = [];
  const actionCalls: any[] = [];

  // Open directly at Settings > Plugins with no prior Chat or Workbench visit so topicActivity has zero subscribers initially.
  const { app } = await openConsole({
    location: "/e/default/settings/plugins",
    width: 1400,
    height: 800,
    clock: true,
    reducedMotion: true,
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /proxy:/topics": (req: any) => {
        const uri = String(req.uri || "");
        const params = new URLSearchParams(uri.split("?")[1] || "");
        const cursor = params.get("cursor") || "";
        topicCursorsRequested.push(cursor);
        if (!cursor) {
          return {
            body: {
              items: [{ id: "topic-page1", title: "Page 1 Zero Task", created_at: NOW, updated_at: NOW }],
              next_cursor: "c2",
            },
          };
        }
        if (cursor === "c2") {
          return {
            body: {
              items: [{ id: "topic-page2", title: "Page 2 Zero Task", created_at: NOW, updated_at: NOW }],
              next_cursor: "c3",
            },
          };
        }
        if (cursor === "c3") {
          return {
            body: {
              items: [{ id: "topic-page3", title: "Page 3 Zero Task", created_at: NOW, updated_at: NOW }],
              next_cursor: "c4",
            },
          };
        }
        return {
          body: {
            items: [{ id: "topic-page4", title: "Page 4 Zero Task", created_at: NOW, updated_at: NOW }],
            next_cursor: "",
          },
        };
      },
      "GET /proxy:/topic/topic-page2/metadata": { body: { workspace: { workspace_dir: "", source: "none" } } },
      "GET /proxy:/tasks": (request: any) =>
        request.uri?.includes("topic_id=topic-page2")
          ? { body: { items: [{ ...reply("tp2", "Check", "Page 2 thread."), topic_id: "topic-page2" }] } }
          : chatTasks()(request),
      "GET /proxy:/topics/activity": () => {
        activityRequests += 1;
        return {
          body: {
            now: NOW,
            topics: [
              {
                id: "t_live",
                status: liveStatus,
                running: liveStatus === "running" ? 1 : 0,
                ...(liveOutcome ? { latest_done_task_id: "d_live", latest_done_at: NOW, latest_outcome: liveOutcome } : {}),
              },
            ],
          },
        };
      },
      "GET /settings/plugins": plugins(wbPlugin),
      "GET /settings/plugins/canvas": {
        body: {
          ...CANVAS,
          id: "workbench",
          name: "Ops Workbench",
          surface: "nav",
          actions: [
            { name: "ping", confirm: false, has_command: true },
            { name: "ask_agent", confirm: true, has_command: false },
          ],
        },
      },
      "POST /settings/plugins/canvas/action": (req: any) => {
        actionCalls.push(req.json);
        return { body: { ok: true, ran: true, canvas_state: { state: { pong: true }, state_revision: "s_pong" } } };
      },
    },
  });

  await app.waitFor("label:workbench");
  // While the Settings preview dialog is closed, neither /topics/activity nor /topics is polled.
  expect(activityRequests).toBe(0);
  expect(topicCursorsRequested).toEqual([]);

  await app.press("label:workbench");
  await app.waitFor("id:plugins-canvas-open");
  await app.press("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-dialog");
  await app.waitFor("id:plugin-canvas-web");

  // Opening the preview subscribes to /topics/activity and loads page 1 of /topics without eagerly draining older pages.
  await app.waitUntil(() => activityRequests >= 1 && topicCursorsRequested.includes(""));
  expect(topicCursorsRequested).toEqual([""]);

  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "init"));

  // Watch a live topic + a zero-task topic on page 2; cursor pagination advances only until topic-page2 is found (stops at c2, skipping c3/c4).
  await app.host.send("morph.fixture.canvas.say", {
    message: { type: "watch", sessions: ["console:t_live", "console:topic-page1", "console:topic-page2"] },
  });
  await app.waitUntil(() =>
    canvasPosts(app).some(
      (m) =>
        m.type === "sessions" &&
        m.sessions?.["console:t_live"] === "running" &&
        m.sessions?.["console:topic-page1"] === "idle" &&
        m.sessions?.["console:topic-page2"] === "idle",
    ),
  );
  expect(topicCursorsRequested).toEqual(["", "c2"]);

  // Live activity polling pushes updates into the open Settings preview when t_live transitions running -> done.
  liveStatus = "";
  liveOutcome = "done";
  await app.clock!.runFor(5100);
  await app.waitUntil(() =>
    canvasPosts(app).some((m) => m.type === "sessions" && m.sessions?.["console:t_live"] === "done"),
  );

  // Task-backed confirm:true action in standalone preview fails immediately with no_topic (no confirm dialog, no backend POST).
  await app.host.send("morph.fixture.canvas.say", {
    message: { action: "ask_agent", args: { q: "help" }, req_id: "preview-task-1" },
  });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "action" && m.req_id === "preview-task-1"));
  expect(app.shows("text:Run “ask_agent”?")).toBe(false);
  expect(actionCalls).toEqual([]);
  expect(canvasPosts(app).find((m) => m.type === "action" && m.req_id === "preview-task-1")).toEqual({
    type: "action",
    action: "ask_agent",
    ok: false,
    code: "no_topic",
    req_id: "preview-task-1",
  });

  // Closing the preview unsubscribes from /topics/activity polling.
  await app.press("id:plugins-canvas-dialog-close");
  await app.clock!.runFor(300);
  await app.waitFor("id:plugins-canvas-dialog", { state: "gone" });
  const activityAfterClose = activityRequests;
  await app.clock!.runFor(10_500);
  expect(activityRequests).toBe(activityAfterClose);

  // Workbench page also paginates beyond page 1 to resolve deeper zero-task topics (page 3) and stops before page 4.
  topicCursorsRequested.length = 0;
  await app.host.send("morph.pop", { location: "/e/default/plugins/workbench" });
  await app.waitFor("id:plugin-canvas-page");
  await app.waitFor("id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await app.waitUntil(() => canvasPosts(app).filter((m) => m.type === "init").length >= 2);
  await app.host.send("morph.fixture.canvas.say", {
    message: { type: "watch", sessions: ["console:topic-page3"] },
  });
  await app.waitUntil(() =>
    canvasPosts(app).some((m) => m.type === "sessions" && m.sessions?.["console:topic-page3"] === "idle"),
  );
  expect(topicCursorsRequested).toEqual(["", "c2", "c3"]);
});

test("standalone canvas runs JS entry actions without a chat: only actions with neither command nor entry are refused no_topic", async () => {
  // What the agent serves for `"entry": "canvas/pin.js"`: has_command is false, the entry is named.
  const normalized = normalizeCanvas({
    ...CANVAS,
    actions: [
      { name: "pin", confirm: false, has_command: false, entry: "canvas/pin.js", has_entry: true },
      { name: "legacy_pin", confirm: false, has_command: false, entry: "canvas/pin.js" },
      { name: "confirm_pin", confirm: true, has_command: false, has_entry: true },
      { name: "chat_task", confirm: false, has_command: false, has_entry: false },
    ],
  });
  expect(normalized.actions).toEqual([
    { name: "pin", confirm: false, has_command: false, has_entry: true },
    { name: "legacy_pin", confirm: false, has_command: false, has_entry: true },
    { name: "confirm_pin", confirm: true, has_command: false, has_entry: true },
    { name: "chat_task", confirm: false, has_command: false, has_entry: false },
  ]);

  const pending: { action: string; resolve: (v: any) => void }[] = [];
  const s = session({
    chat: false,
    canvas: normalized,
    sendAction: (action: string) => new Promise((resolve) => pending.push({ action, resolve })),
  });
  s.live.receive('{"type":"ready"}');

  // Like commands, confirm:false entry actions are not single-flight: both are with the backend at once.
  s.live.receive('{"action":"pin","args":{"id":1},"req_id":"p1"}');
  s.live.receive('{"action":"legacy_pin","args":{"id":2},"req_id":"p2"}');
  await tick();
  expect(pending.map((item) => item.action)).toEqual(["pin", "legacy_pin"]);
  expect(s.asked).toEqual([]);
  // A true task still needs a chat, and a confirm:true entry action is still exclusive.
  s.live.receive('{"action":"chat_task","args":{},"req_id":"t1"}');
  s.live.receive('{"action":"confirm_pin","args":{},"req_id":"c1"}');
  await tick();
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "chat_task", ok: false, code: "no_topic", req_id: "t1" },
    { type: "action", action: "confirm_pin", ok: false, code: "busy", req_id: "c1" },
  ]);
  s.posted.length = 0;
  for (const item of pending) item.resolve({ taskId: "", state: { state: { pinned: true }, revision: "s_pin", problem: "" } });
  await tick();
  expect(actionAnswers(s)).toEqual([
    { type: "action", action: "pin", ok: true, task_id: "", req_id: "p1" },
    { type: "action", action: "legacy_pin", ok: true, task_id: "", req_id: "p2" },
  ]);
  s.posted.length = 0;

  s.live.receive('{"action":"confirm_pin","args":{"id":3},"req_id":"c2"}');
  await tick();
  expect(s.asked).toEqual(["confirm_pin"]);
  expect(pending.map((item) => item.action)).toEqual(["pin", "legacy_pin", "confirm_pin"]);
  pending[2].resolve({ taskId: "" });
  await tick();
  expect(actionAnswers(s)).toEqual([{ type: "action", action: "confirm_pin", ok: true, task_id: "", req_id: "c2" }]);
  s.live.close();
});

test("a JS entry action posts to the agent from the Settings preview and from the workbench page", async () => {
  // The manifest's action is `{"name":"pin","confirm":false,"entry":"canvas/pin.js"}`: no command.
  const actions = [
    { name: "pin", confirm: false, has_command: false, entry: "canvas/pin.js", has_entry: true },
    { name: "ask_agent", confirm: false, has_command: false, has_entry: false },
  ];
  const wbPlugin = plugin("workbench", "Workbench", {
    title: "Workbench",
    skills: [],
    hooks: [],
    canvas: { entry: "canvas/index.html", title: "Ops Workbench", surface: "nav", actions },
  });
  const actionCalls: any[] = [];
  const { app } = await openConsole({
    location: "/e/default/settings/plugins",
    width: 1400,
    height: 800,
    clock: true,
    reducedMotion: true,
    canvasProbe: true,
    api: {
      ...CHAT_API,
      "GET /settings/plugins": plugins(wbPlugin),
      "GET /settings/plugins/canvas": {
        body: { ...CANVAS, id: "workbench", name: "Ops Workbench", surface: "nav", actions },
      },
      "POST /settings/plugins/canvas/action": (req: any) => {
        actionCalls.push(req.json);
        return { body: { ok: true, ran: true, canvas_state: { state: { pinned: true }, state_revision: "s_pin" } } };
      },
    },
  });
  const answer = (reqId: string) => canvasPosts(app).find((m) => m.type === "action" && m.req_id === reqId);
  const say = (message: unknown) => app.host.send("morph.fixture.canvas.say", { message });

  await app.waitFor("label:workbench");
  await app.press("label:workbench");
  await app.waitFor("id:plugins-canvas-open");
  await app.press("id:plugins-canvas-open");
  await app.waitFor("id:plugins-canvas-dialog");
  await app.waitFor("id:plugin-canvas-web");
  await say({ type: "ready" });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "init"));
  expect(canvasPosts(app).find((m) => m.type === "init")?.chat).toBe(false);

  await say({ action: "pin", args: { card: "FT1" }, req_id: "preview-pin" });
  await app.waitUntil(() => Boolean(answer("preview-pin")));
  expect(answer("preview-pin")).toEqual({ type: "action", action: "pin", ok: true, task_id: "", req_id: "preview-pin" });
  expect(actionCalls.length).toBe(1);
  expect(actionCalls[0].action).toBe("pin");
  expect(actionCalls[0].args).toEqual({ card: "FT1" });

  await app.press("id:plugins-canvas-dialog-close");
  await app.clock!.runFor(300);
  await app.waitFor("id:plugins-canvas-dialog", { state: "gone" });

  await app.host.send("morph.pop", { location: "/e/default/plugins/workbench" });
  await app.waitFor("id:plugin-canvas-page");
  await app.waitFor("id:plugin-canvas-web");
  await say({ type: "ready" });
  await app.waitUntil(() => canvasPosts(app).filter((m) => m.type === "init").length >= 2);

  await say({ action: "pin", args: { card: "FT2" }, req_id: "workbench-pin" });
  await app.waitUntil(() => Boolean(answer("workbench-pin")));
  expect(answer("workbench-pin")).toEqual({ type: "action", action: "pin", ok: true, task_id: "", req_id: "workbench-pin" });
  expect(actionCalls.length).toBe(2);
  expect(actionCalls[1].args).toEqual({ card: "FT2" });

  // An action with neither a command nor an entry is still a chat task: refused here, never posted.
  await say({ action: "ask_agent", args: {}, req_id: "workbench-task" });
  await app.waitUntil(() => Boolean(answer("workbench-task")));
  expect(answer("workbench-task")).toEqual({ type: "action", action: "ask_agent", ok: false, code: "no_topic", req_id: "workbench-task" });
  expect(actionCalls.length).toBe(2);
});

test("HTML WebView Canvas receives the active Console theme and light/dark scheme on init and live theme changes without reloading", async () => {
  const { app, calls } = await openConsole({
    location: "/e/default/plugins/workbench",
    canvasProbe: true,
    api: {
      "GET /settings/plugins": plugins(plugin("workbench", "Workbench", { canvas: { entry: "canvas/index.html", title: "Workbench", surface: "both" } })),
      "GET /settings/plugins/canvas": { body: { ...CANVAS, id: "workbench", name: "Workbench", surface: "both" } },
      "GET /settings/plugins/canvas/state": { body: { state: CANVAS.state, state_revision: CANVAS.state_revision } },
    },
  });
  await app.waitFor("id:plugin-canvas-web");
  await app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "init"));
  const initMsg = canvasPosts(app).find((m) => m.type === "init")!;
  expect(initMsg.appearance?.scheme).toBe("light");
  expect(typeof initMsg.appearance?.id).toBe("string");
  expect(typeof initMsg.appearance?.cssVars?.light?.background).toBe("string");

  const loadsBefore = calls.filter((c) => c.path === "/settings/plugins/canvas").length;
  await app.host.send("morph.fixture.theme", { theme: "midnight" });
  await app.waitUntil(() => canvasPosts(app).some((m) => m.type === "appearance" && m.appearance?.id === "midnight"));
  const changed = canvasPosts(app).find((m) => m.type === "appearance" && m.appearance?.id === "midnight")!;
  expect(changed.appearance.scheme).toBe("dark");
  expect(typeof changed.appearance.cssVars?.dark?.background).toBe("string");
  expect(calls.filter((c) => c.path === "/settings/plugins/canvas").length).toBe(loadsBefore);
});

test("mobile standalone PluginCanvasPage spans full height behind floating bottom nav and streams live bottomInset; desktop standalone and chat panels keep 0", async () => {
  const wbApi = (native = false) => ({
    ...CHAT_API,
    "GET /proxy:/tasks": chatTasks(reply("t1", "Open $workbench:show", "Ready.")),
    "GET /settings/plugins": plugins(
      plugin("workbench", "Workbench", {
        canvas: { entry: native ? "canvas/Page.tsx" : "canvas/index.html", type: native ? "native" : "html", title: "Workbench", surface: "both" },
      }),
    ),
    "GET /settings/plugins/canvas": {
      body: native
        ? { id: "workbench", name: "Workbench", type: "native", entry: "canvas/Page.tsx", surface: "both", runtime: "0.10.1", module: "example", actions: [], state: {}, state_revision: "s1" }
        : { ...CANVAS, id: "workbench", name: "Workbench", surface: "both" },
    },
    "GET /settings/plugins/canvas/state": { body: { state: CANVAS.state, state_revision: CANVAS.state_revision } },
  });

  // 1. Mobile 390×844 standalone HTML WebView + safeArea.bottom: full-height frame behind MobileBottomNav and live bottomInset.
  const mobileHtml = await openConsole({
    location: "/e/default/plugins/workbench",
    width: 390,
    height: 844,
    safeArea: { top: 0, right: 0, bottom: 34, left: 0 },
    reducedMotion: true,
    canvasProbe: true,
    api: wbApi(false),
  });
  await mobileHtml.app.waitFor("id:plugin-canvas-web");
  await mobileHtml.app.waitFor("id:mobile-bottom-nav");
  const htmlPageBox = mobileHtml.app.layout("id:plugin-canvas-page")!;
  const htmlFrameBox = mobileHtml.app.layout("id:plugin-canvas-frame")!;
  const htmlWebBox = mobileHtml.app.layout("id:plugin-canvas-web")!;
  const navBox = mobileHtml.app.layout("id:mobile-bottom-nav")!;
  expect([htmlPageBox.x, htmlPageBox.width, htmlPageBox.y + htmlPageBox.height]).toEqual([0, 390, 844]);
  expect([htmlFrameBox.x, htmlFrameBox.y, htmlFrameBox.width, htmlFrameBox.height]).toEqual([
    htmlPageBox.x,
    htmlPageBox.y,
    htmlPageBox.width,
    htmlPageBox.height,
  ]);
  expect([htmlWebBox.x, htmlWebBox.y, htmlWebBox.width, htmlWebBox.height]).toEqual([
    htmlFrameBox.x,
    htmlFrameBox.y,
    htmlFrameBox.width,
    htmlFrameBox.height,
  ]);
  expect(navBox.y).toBeLessThan(htmlFrameBox.y + htmlFrameBox.height);
  expect(navBox.y + navBox.height).toBeLessThanOrEqual(844);

  await mobileHtml.app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await mobileHtml.app.waitUntil(() => canvasPosts(mobileHtml.app).some((m) => m.type === "init"));
  const mobileInit = canvasPosts(mobileHtml.app).find((m) => m.type === "init")!;
  // Expanded capsule 64 + BAR_BELOW 8 + BAR_CLEARANCE 12 + safeArea.bottom 34 = 118.
  // Real-browser end-of-scroll HTML control geometry against this 844 - 118 = 726 ceiling runs in
  // tests/web/plugin-canvas.test.tsx (a headless nsh run loads no HTML inside <WebView>).
  expect(mobileInit.appearance?.bottomInset).toBe(118);
  expect(mobileInit.appearance?.cssVars?.theme?.["bottom-inset"]).toBe("118px");
  const capsuleBox = mobileHtml.app.layout("id:mobile-nav-capsule")!;
  expect(htmlWebBox.y + htmlWebBox.height - mobileInit.appearance.bottomInset).toBeLessThan(capsuleBox.y);

  // Increasing font size grows mobileBarRoom() and pushes appearance live without reloading the canvas.
  const loadsBefore = mobileHtml.calls.filter((c) => c.path === "/settings/plugins/canvas").length;
  await mobileHtml.app.host.send("morph.fixture.fontSize", { level: 5 });
  await mobileHtml.app.waitUntil(() =>
    canvasPosts(mobileHtml.app).some((m) => m.type === "appearance" && m.appearance?.bottomInset > 118),
  );
  const grown = canvasPosts(mobileHtml.app).filter((m) => m.type === "appearance").at(-1)!;
  expect(grown.appearance.cssVars?.theme?.["bottom-inset"]).toBe(`${grown.appearance.bottomInset}px`);

  // Resizing to desktop clears bottomInset to 0 live; resizing back restores mobileBarRoom() without reload.
  await mobileHtml.app.setViewport(1400, 844);
  await mobileHtml.app.waitUntil(() =>
    canvasPosts(mobileHtml.app).filter((m) => m.type === "appearance").at(-1)?.appearance?.bottomInset === 0,
  );
  expect(canvasPosts(mobileHtml.app).filter((m) => m.type === "appearance").at(-1)?.appearance?.cssVars?.theme?.["bottom-inset"]).toBe("0px");
  await mobileHtml.app.setViewport(390, 844);
  await mobileHtml.app.waitUntil(() =>
    canvasPosts(mobileHtml.app).filter((m) => m.type === "appearance").at(-1)?.appearance?.bottomInset === grown.appearance.bottomInset,
  );
  expect(mobileHtml.calls.filter((c) => c.path === "/settings/plugins/canvas").length).toBe(loadsBefore);

  // 2. Mobile 390×844 standalone Native TSX Canvas: full-height NativeCanvas behind MobileBottomNav and bottomInset = 84.
  const mobileNative = await openConsole({
    runtime: "desktop",
    features: ["nativeCanvas"],
    location: "/e/default/plugins/workbench",
    width: 390,
    height: 844,
    reducedMotion: true,
    canvasProbe: true,
    api: wbApi(true),
  });
  await mobileNative.app.waitFor("id:plugin-canvas-native");
  await mobileNative.app.waitFor("id:mobile-bottom-nav");
  const nativePageBox = mobileNative.app.layout("id:plugin-canvas-page")!;
  const nativeFrameBox = mobileNative.app.layout("id:plugin-canvas-frame")!;
  const nativeViewBox = mobileNative.app.layout("id:plugin-canvas-native")!;
  expect([nativePageBox.x, nativePageBox.width, nativePageBox.y + nativePageBox.height]).toEqual([0, 390, 844]);
  expect([nativeFrameBox.x, nativeFrameBox.y, nativeFrameBox.width, nativeFrameBox.height]).toEqual([
    nativePageBox.x,
    nativePageBox.y,
    nativePageBox.width,
    nativePageBox.height,
  ]);
  expect([nativeViewBox.x, nativeViewBox.y, nativeViewBox.width, nativeViewBox.height]).toEqual([
    nativeFrameBox.x,
    nativeFrameBox.y,
    nativeFrameBox.width,
    nativeFrameBox.height,
  ]);
  await mobileNative.app.nativeEvent("id:plugin-canvas-native", "message", '{"type":"ready"}');
  await mobileNative.app.waitUntil(() => canvasPosts(mobileNative.app).some((m) => m.type === "init"));
  const nativeInit = canvasPosts(mobileNative.app).find((m) => m.type === "init")!;
  expect(nativeInit.appearance?.bottomInset).toBe(84);
  expect(nativeInit.appearance?.cssVars?.theme?.["bottom-inset"]).toBe("84px");

  // 3. Desktop 1400×844 standalone: bottomInset = 0.
  const desktopStandalone = await openConsole({
    location: "/e/default/plugins/workbench",
    width: 1400,
    height: 844,
    reducedMotion: true,
    canvasProbe: true,
    api: wbApi(false),
  });
  await desktopStandalone.app.waitFor("id:plugin-canvas-web");
  await desktopStandalone.app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
  await desktopStandalone.app.waitUntil(() => canvasPosts(desktopStandalone.app).some((m) => m.type === "init"));
  const desktopInit = canvasPosts(desktopStandalone.app).find((m) => m.type === "init")!;
  expect(desktopInit.appearance?.bottomInset).toBe(0);
  expect(desktopInit.appearance?.cssVars?.theme?.["bottom-inset"]).toBe("0px");

  // 4. Chat panel (both desktop sidebar and mobile 390×844 sheet): bottomInset = 0.
  for (const [width, height] of [
    [1400, 800],
    [390, 844],
  ] as const) {
    const chatConsole = await openConsole({
      location: "/e/default/chat/topic-1",
      width,
      height,
      reducedMotion: true,
      canvasProbe: true,
      api: wbApi(false),
    });
    await chatConsole.app.waitFor("id:chat-canvas-toggle");
    await chatConsole.app.press("id:chat-canvas-toggle");
    await chatConsole.app.waitFor("id:plugin-canvas-web");
    await chatConsole.app.host.send("morph.fixture.canvas.say", { message: { type: "ready" } });
    await chatConsole.app.waitUntil(() => canvasPosts(chatConsole.app).some((m) => m.type === "init"));
    const chatInit = canvasPosts(chatConsole.app).find((m) => m.type === "init")!;
    expect(chatInit.appearance?.bottomInset).toBe(0);
    expect(chatInit.appearance?.cssVars?.theme?.["bottom-inset"]).toBe("0px");
  }
});
