// The Console's side of a skill's canvas (components/skills/SkillCanvasView.tsx): a page of the
// skill, shown in a sandboxed web view beside the chat it works in. The page is not trusted. It gets no session and reaches
// nothing but this module, through the web view's messages:
//
//   page → Console, as JSON through `window.nsh.postMessage`:
//     {"type":"ready"}                        the page is up; answered with "init"
//     {"type":"refresh"}                      read the skill's state again; answered with "state"
//     {"type":"ui_state","value":…}           keep this for the page's next opening (this device)
//     {"action":"<name>","args":{…}}          ask for one of the skill's declared actions
//   Console → page, as JSON in a `message` event on `window`:
//     {"type":"init","skill":{id,name},"actions":[names],"state":…,"ui_state":…}
//     {"type":"state","state":…}
//     {"type":"action","action":"<name>","ok":true,"task_id":…}
//     {"type":"action","action":"<name>","ok":false,"code":…,"error":…}
//
// An action is taken only when the skill's canvas declares it; the agent checks it again, and its
// arguments against the action's schema, before it starts the action's task in the chat. One
// action is in flight at a time, and a person confirms it first unless the canvas says
// `confirm: false`.
//
// A reply opens a canvas with a block of its own, as it shows an artifact with one:
//
//   ```canvas
//   skill=<skill id>
//   ```

import { signal } from "nsh";

export const CANVAS_MESSAGE_MAX = 64 * 1024;
export const CANVAS_UI_STATE_MAX = 16 * 1024;
/** The host every canvas page's address is under: `.invalid` names no host, the page is the text it is given. */
export const CANVAS_HOST = "skill-canvas.invalid";

function hash32(text: string, seed: number) {
  let h = seed >>> 0;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h.toString(16).padStart(8, "0");
}

/**
 * The address a skill's page is given: a host of its own under CANVAS_HOST, so where web views
 * share their storage (Android) one skill's page is never of the same origin as another's.
 */
export function canvasBase(endpointRef: string, skillId: string) {
  const name = `${endpointRef}\n${skillId}`;
  return `https://c${hash32(name, 2166136261)}${hash32(name, 3339675911)}.${CANVAS_HOST}/`;
}

export interface CanvasAction {
  name: string;
  confirm: boolean;
}

export interface CanvasState {
  state: unknown;
  revision: string;
  problem: string;
}

export interface Canvas extends CanvasState {
  id: string;
  name: string;
  entry: string;
  /** "skill" for a canvas the skill ships, "overlay" for one made for it. */
  source: string;
  html: string;
  actions: CanvasAction[];
}

export type CanvasMessage =
  | { type: "ready" }
  | { type: "refresh" }
  | { type: "ui_state"; value: unknown }
  | { type: "action"; action: string; args: Record<string, unknown> }
  | { type: "refused"; action: string; code: "unknown_action" | "invalid_args" };

function text(value: unknown) {
  return typeof value === "string" ? value.trim() : "";
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function normalizeCanvasState(data: any): CanvasState {
  return { state: data?.state ?? null, revision: text(data?.state_revision), problem: text(data?.state_problem) };
}

export function normalizeCanvas(data: any): Canvas {
  const actions: CanvasAction[] = [];
  for (const item of Array.isArray(data?.actions) ? data.actions : []) {
    const name = text(item?.name);
    if (name) actions.push({ name, confirm: item?.confirm !== false });
  }
  return {
    id: text(data?.id),
    name: text(data?.name) || text(data?.id),
    entry: text(data?.entry),
    source: text(data?.source) || "skill",
    html: typeof data?.html === "string" ? data.html : "",
    actions,
    ...normalizeCanvasState(data),
  };
}

/** What the page said, or null for anything that is not one of its messages. */
export function readCanvasMessage(data: unknown, actions: CanvasAction[]): CanvasMessage | null {
  if (typeof data !== "string" || !data || data.length > CANVAS_MESSAGE_MAX) return null;
  let message: unknown;
  try {
    message = JSON.parse(data);
  } catch {
    return null;
  }
  if (!isObject(message)) return null;
  if (typeof message.action === "string") {
    const name = message.action;
    // By its exact name: a declared action is never guessed from one that looks like it.
    if (!actions.some((action) => action.name === name)) return { type: "refused", action: name.slice(0, 64), code: "unknown_action" };
    const args = message.args ?? {};
    if (!isObject(args)) return { type: "refused", action: name, code: "invalid_args" };
    return { type: "action", action: name, args };
  }
  switch (message.type) {
    case "ready":
      return { type: "ready" };
    case "refresh":
      return { type: "refresh" };
    case "ui_state":
      return { type: "ui_state", value: message.value ?? null };
    default:
      return null;
  }
}

export interface CanvasSessionOptions {
  canvas: Canvas;
  /** Asks the agent to start the action's task; rejects with an Error whose message says why not. */
  sendAction: (action: string, args: Record<string, unknown>) => Promise<{ taskId: string }>;
  readState: () => Promise<CanvasState>;
  /** Asks the person; false leaves the action unsent. */
  confirm: (action: CanvasAction, args: Record<string, unknown>) => Promise<boolean>;
  /** What the page kept for itself on this device (`ui_state`). */
  uiState?: { read: () => unknown; write: (value: unknown) => void };
  /** After an action: how often the state is read again, and for how long. */
  pollMs?: number;
  pollForMs?: number;
}

/** One opening of a canvas, from its page's first message to its closing. */
export function openCanvasSession(options: CanvasSessionOptions) {
  const { canvas } = options;
  const pollMs = options.pollMs ?? 3000;
  const pollForMs = options.pollForMs ?? 5 * 60 * 1000;
  let post: ((message: string) => void) | null = null;
  let closed = false;
  let busy = false;
  let revision = canvas.revision;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let pollUntil = 0;

  const send = (message: Record<string, unknown>) => {
    if (!closed) post?.(JSON.stringify(message));
  };

  async function refresh(always: boolean) {
    try {
      const next = await options.readState();
      if (closed || (!always && next.revision === revision)) return;
      revision = next.revision;
      send({ type: "state", state: next.state });
    } catch {
      // The state shown stays; the next read may reach the agent.
    }
  }

  function poll() {
    if (timer) clearTimeout(timer);
    timer = null;
    if (closed || Date.now() >= pollUntil) return;
    timer = setTimeout(() => {
      timer = null;
      void refresh(false).then(poll);
    }, pollMs);
  }

  async function act(name: string, args: Record<string, unknown>) {
    const refuse = (code: string, error = "") => send({ type: "action", action: name, ok: false, code, ...(error ? { error } : {}) });
    const action = canvas.actions.find((item) => item.name === name);
    if (!action) return refuse("unknown_action");
    if (busy) return refuse("busy");
    busy = true;
    try {
      if (action.confirm && !(await options.confirm(action, args))) return refuse("cancelled");
      if (closed) return;
      const started = await options.sendAction(name, args);
      send({ type: "action", action: name, ok: true, task_id: started.taskId });
      // The task writes the state when it gets there: watch for it for a while.
      pollUntil = Date.now() + pollForMs;
      poll();
    } catch (error) {
      refuse("failed", (error as Error)?.message || "");
    } finally {
      busy = false;
    }
  }

  return {
    /** The web view is there: `post` sends one message to its page. */
    attach(next: (message: string) => void) {
      post = next;
    },
    /** One message from the page (`onMessage`). */
    receive(data: unknown) {
      if (closed) return;
      const message = readCanvasMessage(data, canvas.actions);
      if (!message) return;
      switch (message.type) {
        case "ready":
          send({
            type: "init",
            skill: { id: canvas.id, name: canvas.name },
            actions: canvas.actions.map((action) => action.name),
            state: canvas.state,
            ui_state: options.uiState?.read() ?? null,
          });
          return;
        case "refresh":
          void refresh(true);
          return;
        case "ui_state":
          options.uiState?.write(message.value);
          return;
        case "refused":
          send({ type: "action", action: message.action, ok: false, code: message.code });
          return;
        case "action":
          void act(message.action, message.args);
      }
    },
    close() {
      closed = true;
      post = null;
      if (timer) clearTimeout(timer);
      timer = null;
    },
  };
}

export type CanvasSession = ReturnType<typeof openCanvasSession>;

/** The page's own state on this device, kept as JSON under one key per agent and skill. */
export function canvasUIStateStore(store: { getItem: (key: string) => string | null; setItem: (key: string, value: string) => void; removeItem?: (key: string) => void }, endpointRef: string, skillId: string) {
  const key = `skillCanvasUI:${endpointRef}:${skillId}`;
  return {
    read(): unknown {
      try {
        const raw = store.getItem(key);
        return raw ? JSON.parse(raw) : null;
      } catch {
        return null;
      }
    },
    write(value: unknown) {
      let raw: string;
      try {
        raw = JSON.stringify(value ?? null);
      } catch {
        return;
      }
      // Too large to keep: what was kept before stays.
      if (raw.length > CANVAS_UI_STATE_MAX) return;
      store.setItem(key, raw);
    },
  };
}

/* ---------- the canvas block of a reply ---------- */

const CANVAS_BLOCK = /(^|\n)(`{3,}|~{3,})[ \t]*canvas[^\n]*\n([\s\S]*?)\n\2[ \t]*(?=\n|$)/gu;
const SKILL_ID = /^[A-Za-z0-9_][A-Za-z0-9_.\/-]{0,127}$/u;

/** The skill a canvas block's body names (`skill=<id>`), "" when it names none. */
export function canvasBlockSkill(body: string) {
  for (const line of String(body || "").split(/\r?\n/u)) {
    const match = /^\s*skill\s*=\s*(.+?)\s*$/u.exec(line);
    if (!match) continue;
    const id = match[1].replace(/^["']|["']$/gu, "");
    return SKILL_ID.test(id) && !id.includes("..") ? id : "";
  }
  return "";
}

/** The skills whose canvas a text's blocks open, in order. */
export function canvasBlockSkills(source: string) {
  const out: string[] = [];
  for (const match of String(source || "").matchAll(CANVAS_BLOCK)) {
    const id = canvasBlockSkill(match[3]);
    if (id) out.push(id);
  }
  return out;
}

/** The `$name` references of a text (internal/caprefs), lower-cased. */
export function skillReferences(source: string) {
  const out: string[] = [];
  for (const match of String(source || "").matchAll(/(^|[^A-Za-z0-9_])\$([A-Za-z_][A-Za-z0-9_.-]*)/gu)) {
    out.push(match[2].replace(/[.-]+$/u, "").toLowerCase());
  }
  return out;
}

/* ---------- from another page to the chat ---------- */

/**
 * What the chat page does when it next shows a conversation of `endpointRef`: opens the canvas of
 * `skillId`, or puts `draft` in the composer (the Skills page's "Open in chat" and "Add a canvas").
 */
export const canvasIntent = signal<{ endpointRef: string; skillId?: string; draft?: string } | null>(null);

/* ---------- the message of an action's task ---------- */

/**
 * What a canvas action's task says, as the agent writes it (agentsettings.CheckSkillCanvasAction):
 * "Canvas action `name` of $skill", a blank line, then the arguments as a fenced JSON object.
 * null for any other text.
 */
export function parseCanvasActionMessage(source: unknown): { action: string; skill: string; args: Record<string, unknown> } | null {
  const match = /^Canvas action `([a-z][a-z0-9_]{0,63})` of \$(\S+)\n\n(`{3,})json\n([\s\S]*)\n\3$/u.exec(String(source ?? "").trim());
  if (!match) return null;
  try {
    const args = JSON.parse(match[4]);
    return isObject(args) ? { action: match[1], skill: match[2], args } : null;
  } catch {
    return null;
  }
}

/** An action's arguments as parameter rows, by name: text as it is, anything else as JSON. */
export function canvasActionArgs(args: Record<string, unknown>) {
  return Object.keys(args)
    .sort()
    .map((key) => ({ name: key, value: typeof args[key] === "string" ? (args[key] as string) : JSON.stringify(args[key]) }));
}
