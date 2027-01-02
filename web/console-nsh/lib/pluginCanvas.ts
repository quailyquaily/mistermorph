// The Console's side of a plugin's canvas (components/plugins/PluginCanvasView.tsx): the one page
// the plugin's manifest claims (docs/plugins.md), shown in a sandboxed web view beside a chat or on
// its own. The page is not trusted. It gets no session and reaches nothing but this module,
// through the web view's messages:
//
//   page → Console, as JSON through `window.nsh.postMessage`:
//     {"type":"ready"}                        the page is up; answered with "init"
//     {"type":"refresh"}                      read the plugin's state again; answered with "state"
//                                             (and, with the "workspace" capability, the context:
//                                             "context_changed" or "context_error" when it differs)
//     {"type":"ui_state","value":…}           keep this for the page's next opening (this device)
//     {"type":"watch","sessions":[keys]}      follow these sessions (up to 128)
//     {"type":"open_session","session":"…"}   open this session in the Console
//     {"action":"<name>","args":{…},"req_id"?:…} ask for one of the declared actions
//   Console → page, as JSON in a `message` event on `window`:
//     {"type":"init","actions":[names],"state":…,"ui_state":…,"chat":true,"can_open_session":true,"appearance"?:{…}}
//                                             ("chat" is false for a page open on its own, where
//                                             an action that runs as a task is refused)
//     {"type":"appearance","appearance":{id,scheme,fontLevel,fontScale,bottomInset,cssVars}}
//     {"type":"state","state":…}
//     {"type":"sessions","sessions":{key:"running"|"waiting"|"done"|"error"|"idle"}}
//     {"type":"action","action":"<name>","ok":true,"task_id":…,"session":…,"req_id"?:…}
//     {"type":"action","action":"<name>","ok":false,"code":…,"error":…,"req_id"?:…}
//   and, only for a plugin whose manifest declares the "workspace" capability:
//     "context":{"workspace":…} in "init"     the workspace of the chat beside the page (null
//                                             when it has none), or "context_error":{code,error}
//                                             when it could not be read: never a null then
//     {"type":"context_changed","context":…}  the chat, or its workspace, changed
//     {"type":"context_error","code":…,"error":…}
//   The context such a page was told, the chat its action runs in and the answer it gets are of
//   one chat: an action asked before the page heard of the chat it is beside now, or still on its
//   way when the chat (or its workspace) changes, is answered `ok:false, code:"context_changed"`.
//
// An action is taken only when the manifest declares it; the agent checks it again, and its
// arguments against the action's schema. One that has a command is run by the agent at once and
// answers with the state it left; one without starts a task in the chat. Task-backed actions and
// `confirm: true` actions are exclusive (one in flight at a time); `confirm: false` command
// actions allow up to 8 concurrent flights.
//
// A reply opens a canvas with a block of its own, as it shows an artifact with one:
//
//   ```canvas
//   plugin=<plugin name>
//   ```

export const CANVAS_MESSAGE_MAX = 64 * 1024;
export const CANVAS_UI_STATE_MAX = 16 * 1024;
export const CANVAS_WATCH_SESSIONS_MAX = 128;
export const CANVAS_CONCURRENT_COMMAND_ACTIONS_MAX = 8;
export const CANVAS_SESSION_MAX = 160;
export const CANVAS_SPEAK_MAX = 600;
export const CANVAS_CAPABILITY_VOICE = "voice";
export const CANVAS_CAPABILITY_WORKSPACE = "workspace";
/** The code of a context that could not be read. */
export const CANVAS_WORKSPACE_UNAVAILABLE = "workspace_unavailable";
/** The host every canvas page's address is under: `.invalid` names no host, the page is the text it is given. */
export const CANVAS_HOST = "plugin-canvas.invalid";
/** WebView `onError` code emitted when the web content process crashes or is reclaimed. */
export const CANVAS_WEBVIEW_TERMINATED = "ERR_NSH_WEBVIEW_TERMINATED";
/** WebView `onError` code emitted when `allowNavigation` or capabilities block a navigation. */
export const CANVAS_WEBVIEW_ACCESS_DENIED = "ERR_ACCESS_DENIED";

export interface CanvasWebError {
  message: string;
  code?: string;
  url?: string;
}

/**
 * True when a WebView `onError` only reflects `allowNavigation` refusing a navigation inside an
 * already-loaded canvas page (an external link such as `https://github.com/…`, or a same-origin
 * reload / relative link under `baseUrl` once `navigationLocked` has closed `allowNavigation` to
 * `[]` so `.invalid` is never resolved over the network), rather than a failure to load or keep
 * the canvas page itself.
 */
export function isIgnoredCanvasWebError(
  event: CanvasWebError | null | undefined,
  baseUrl: string,
  navigationLocked = false,
): boolean {
  if (!event || event.code !== CANVAS_WEBVIEW_ACCESS_DENIED) return false;
  const blocked = typeof event.url === "string" ? event.url.trim().toLowerCase() : "";
  if (!blocked) return false;
  if (navigationLocked) return true;
  const base = String(baseUrl || "").trim().toLowerCase();
  return !base || !blocked.startsWith(base);
}

function hash32(text: string, seed: number) {
  let h = seed >>> 0;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h.toString(16).padStart(8, "0");
}

/**
 * The address a plugin's page is given: a host of its own under CANVAS_HOST, so where web views
 * share their storage (Android) one plugin's page is never of the same origin as another's.
 */
export function canvasBase(endpointRef: string, plugin: string) {
  const name = `${endpointRef}\n${plugin}`;
  return `https://c${hash32(name, 2166136261)}${hash32(name, 3339675911)}.${CANVAS_HOST}/`;
}

export type CanvasSurface = "topic" | "nav" | "both";
export type CanvasReqId = string | number;

export interface CanvasAction {
  name: string;
  confirm: boolean;
  has_command: boolean;
  /** A JS `entry` action: like a command, the backend carries it out without a chat. */
  has_entry: boolean;
}

/** An action with neither a command nor a JS entry starts a task, which needs a chat. */
export function canvasActionNeedsChat(action: CanvasAction) {
  return !action.has_command && !action.has_entry;
}

export interface CanvasState {
  state: unknown;
  revision: string;
  problem: string;
}

/** The local Git identity of a workspace: `branch` is "" on a detached HEAD. */
export interface CanvasGit {
  host: string;
  repo: string;
  branch: string;
}

export interface CanvasWorkspace {
  name: string;
  dir: string;
  source: string;
  /** null when the folder is in no checkout or has no unique hosted origin remote. */
  git: CanvasGit | null;
}

/** What a plugin with the "workspace" capability is told: `workspace` is null when the chat has none. */
export interface CanvasContext {
  workspace: CanvasWorkspace | null;
}

export interface CanvasContextError {
  code: string;
  error: string;
}

/** A context as it was read, or why it could not be: a failure is never a context without a workspace. */
export type CanvasContextRead = { context: CanvasContext } | { failed: CanvasContextError };

export interface Canvas extends CanvasState {
  /** The plugin's name. */
  id: string;
  /** The page's title. */
  name: string;
  entry: string;
  type: string;
  surface: CanvasSurface;
  html: string;
  mediaOrigins?: string[];
  capabilities: string[];
  actions: CanvasAction[];
}

export type CanvasSessionStatus = "running" | "waiting" | "done" | "error" | "idle";

export type CanvasVoiceState = "idle" | "recording" | "transcribing" | "thinking" | "speaking";

export interface CanvasVoiceSnapshot {
  available: boolean;
  can_record: boolean;
  can_speak: boolean;
  /** The host can listen without a turn (`voice_start` with `meter`): it has a level meter. */
  can_meter: boolean;
  /** The host tells the pitch of the voice while it records. */
  can_pitch: boolean;
  state: CanvasVoiceState;
}

export interface CanvasVoiceEvent {
  state: CanvasVoiceState;
  level: number;
  /** While recording, on a host that tells it: the pitch of the voice in Hz, 0 where there is none. */
  pitch?: number;
  /** The recording is a listen-only one (`voice_start` with `meter`): nothing is transcribed or sent. */
  meter?: boolean;
  turn?: number;
  user_text?: string;
  agent_text?: string;
  task_id?: string;
  empty?: boolean;
  can_record?: boolean;
  can_speak?: boolean;
  can_meter?: boolean;
  can_pitch?: boolean;
}

export type CanvasVoiceErrorCode =
  | "capability_not_declared"
  | "no_topic"
  | "busy"
  | "unsupported"
  | "permission"
  | "transcribe_failed"
  | "send_failed"
  | "speech_failed";

export interface CanvasVoiceError {
  code: CanvasVoiceErrorCode;
  error?: string;
}

/** Optional host adapter that proxies button-driven voice turns for a `"voice"`-capable canvas. */
export interface CanvasVoiceHost {
  snapshot: () => CanvasVoiceSnapshot;
  subscribe?: (onVoice: (event: CanvasVoiceEvent) => void, onError: (err: CanvasVoiceError) => void) => () => void;
  /** `meter`: listen only, for the level and the pitch; the recording is thrown away. */
  start: (meter?: boolean) => void;
  stop: (send: boolean) => void;
  cancel: () => void;
  speak: (text: string) => void;
  shush: () => void;
}

/** Optional host adapter that maps opaque `MISTERMORPH_SESSION_ID` keys to live UI activity. */
export interface CanvasSessionHost {
  status: (session: string) => CanvasSessionStatus | "";
  sessionOf?: (topicId: string) => string;
  onWatch?: (sessions: string[]) => void;
  subscribe?: (notify: () => void) => () => void;
  open?: (session: string) => void;
}

interface CanvasMedia {
  kind: "audio" | "video";
  src: string;
}

function mediaOrigin(value: unknown): string {
  if (typeof value !== "string" || !/^https?:\/\/(?:[a-z0-9._-]+|\[[:a-f0-9]+\])(?::\d+)?$/i.test(value)) return "";
  try {
    const url = new URL(value);
    if (url.protocol === "http:" && !["localhost", "127.0.0.1", "[::1]"].includes(url.hostname)) return "";
    return url.origin;
  } catch {
    return "";
  }
}

// Only the host constructs the player document. Redirects must also pass media-src.
function canvasPlayer(media: CanvasMedia, origins: string[]): string {
  const { kind, src } = media;
  if (kind !== "audio" && kind !== "video") return "";
  if (!/^data:(audio|video)\/[a-z0-9.+-]+;base64,[a-z0-9+/]+=*$/i.test(src)) {
    if (!/^https?:\/\//i.test(src) || /[\\\x00-\x1f]/.test(src)) return "";
    try {
      const url = new URL(src);
      if (url.username || url.password || !origins.includes(url.origin)) return "";
    } catch {
      return "";
    }
  }
  const safe = src.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; media-src data: ${origins.join(" ")}; base-uri 'none'; form-action 'none'">
<meta name="referrer" content="no-referrer"><style>body{margin:0}audio,video{display:block;width:100%;height:100vh}</style>
<${kind} controls autoplay playsinline src="${safe}"></${kind}>`;
}

export type CanvasMessage =
  | ({ type: "media_play"; offset: number; more: boolean } & CanvasMedia)
  | { type: "media_stop" }
  | { type: "ready" }
  | { type: "refresh" }
  | { type: "ui_state"; value: unknown }
  | { type: "watch"; sessions: string[] }
  | { type: "open_session"; session: string }
  | { type: "action"; action: string; args: Record<string, unknown>; req_id?: CanvasReqId }
  | { type: "refused"; action: string; code: "unknown_action" | "invalid_args"; req_id?: CanvasReqId }
  | { type: "voice_start"; meter: boolean }
  | { type: "voice_stop"; send: boolean }
  | { type: "voice_cancel" }
  | { type: "voice_speak"; text: string }
  | { type: "voice_shush" };

function text(value: unknown) {
  return typeof value === "string" ? value.trim() : "";
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function normalizeCanvasState(data: any): CanvasState {
  return { state: data?.state ?? null, revision: text(data?.state_revision), problem: text(data?.state_problem) };
}

/**
 * The context in an agent's answer. An answer that is not one throws: a context that does not
 * read is a failure, not a chat without a workspace.
 */
export function normalizeCanvasContext(data: any): CanvasContext {
  if (!isObject(data) || !("workspace" in data)) throw new Error("the agent sent no workspace context");
  const raw = data.workspace;
  if (raw === null) return { workspace: null };
  if (!isObject(raw) || !text(raw.dir)) throw new Error("the agent sent no workspace context");
  const git = isObject(raw.git) ? { host: text(raw.git.host), repo: text(raw.git.repo), branch: text(raw.git.branch) } : null;
  return { workspace: { name: text(raw.name), dir: text(raw.dir), source: text(raw.source), git } };
}

/** Why a context could not be read, from what was thrown (an agent's refusal has its `code`). */
export function canvasContextFailure(error: any): { failed: CanvasContextError } {
  return { failed: { code: text(error?.code) || CANVAS_WORKSPACE_UNAVAILABLE, error: text(error?.message) } };
}

/** Reads a context with `read`: what it gave, or why it could not. */
export async function readCanvasContext(read: () => Promise<CanvasContext>): Promise<CanvasContextRead> {
  try {
    return { context: await read() };
  } catch (error) {
    return canvasContextFailure(error);
  }
}

// A plugin's page is shown inside a container that already keeps clear of the status bar, the
// cutout and the home indicator (the chat's sheet, a dialog, the app's frame). Android still hands
// the window's insets to a web view that is nowhere near them, and a page that asks for
// `viewport-fit=cover` then reads them in `env(safe-area-inset-*)`: the room is taken a second
// time, inside the page. So a canvas never has that directive: the agent gives the page without it
// (internal/plugins/canvas_viewport.go), `normalizeCanvas` takes it out of what an older agent
// gives, and `canvasViewportGuardScript` (lib/pluginCanvasGuard.js) out of a viewport meta the
// page's own script makes.

function isViewportSeparator(c: string) {
  return c === " " || c === "\t" || c === "\n" || c === "\r" || c === "=" || c === "," || c === ";";
}

/**
 * A viewport meta's content without its `viewport-fit=cover` pairs, the rest as written. Read as
 * the agent reads it (`stripViewportFitCover` in internal/plugins/canvas_viewport.go, which says
 * how), and as the guard script does (lib/pluginCanvasGuard.js).
 */
export function stripViewportFitCover(content: string): string {
  const n = content.length;
  let out = "";
  let kept = 0;
  let i = 0;
  let cut = false;
  while (i < n) {
    while (i < n && isViewportSeparator(content[i])) i++;
    const keyFrom = i;
    while (i < n && !isViewportSeparator(content[i])) i++;
    const key = content.slice(keyFrom, i);
    // To the key's `=`, never past a comma.
    while (i < n && content[i] !== "=" && content[i] !== ",") i++;
    while (i < n && isViewportSeparator(content[i]) && content[i] !== ",") i++;
    const valueFrom = i;
    while (i < n && !isViewportSeparator(content[i])) i++;
    if (key.toLowerCase() !== "viewport-fit" || content.slice(valueFrom, i).toLowerCase() !== "cover") continue;
    out += content.slice(kept, keyFrom);
    while (i < n && isViewportSeparator(content[i]) && content[i] !== "=") i++;
    kept = i;
    cut = true;
  }
  if (!cut) return content;
  return kept === n ? out.replace(/[ \t\n\r,;]+$/, "") : out + content.slice(kept);
}

export { canvasViewportGuardScript } from "./pluginCanvasGuard.js";

function isTagSpace(c: string) {
  return c === " " || c === "\t" || c === "\n" || c === "\f" || c === "\r";
}

function isTagLetter(c: string | undefined) {
  return c !== undefined && ((c >= "a" && c <= "z") || (c >= "A" && c <= "Z"));
}

interface TagAttribute {
  name: string;
  /** Where the value is in the text, with its quotes when it has them; none for a bare name. */
  from: number;
  to: number;
  quoted: boolean;
}

/** A tag's name and attributes as an HTML parser reads them, from its name at `at`; null when the text ends inside it. */
function scanTag(html: string, at: number): { name: string; attributes: TagAttribute[]; end: number } | null {
  const n = html.length;
  let i = at;
  while (i < n && !isTagSpace(html[i]) && html[i] !== "/" && html[i] !== ">") i++;
  const name = html.slice(at, i).toLowerCase();
  const attributes: TagAttribute[] = [];
  for (;;) {
    while (i < n && (isTagSpace(html[i]) || html[i] === "/")) i++;
    if (i >= n) return null;
    if (html[i] === ">") return { name, attributes, end: i + 1 };
    const nameFrom = i;
    // An equals sign where a name starts is part of the name.
    i++;
    while (i < n && !isTagSpace(html[i]) && html[i] !== "/" && html[i] !== ">" && html[i] !== "=") i++;
    const attribute: TagAttribute = { name: html.slice(nameFrom, i).toLowerCase(), from: -1, to: -1, quoted: false };
    attributes.push(attribute);
    while (i < n && isTagSpace(html[i])) i++;
    if (html[i] !== "=") continue;
    i++;
    while (i < n && isTagSpace(html[i])) i++;
    if (i >= n) return null;
    attribute.from = i;
    if (html[i] === '"' || html[i] === "'") {
      const close = html.indexOf(html[i], i + 1);
      if (close < 0) return null;
      i = close + 1;
      attribute.quoted = true;
    } else {
      while (i < n && !isTagSpace(html[i]) && html[i] !== ">") i++;
    }
    attribute.to = i;
  }
}

const REFERENCE_NAMES: Record<string, string> = {
  amp: "&",
  quot: '"',
  apos: "'",
  lt: "<",
  gt: ">",
  equals: "=",
  comma: ",",
  semi: ";",
  hyphen: "-",
  dash: "-",
  Tab: "\t",
  NewLine: "\n",
};

/** An attribute's value with its character references read: the numbered ones, and the named ones a viewport's content could be written with. */
function readReferences(value: string): string {
  return value.replace(/&(?:#[xX]([0-9a-fA-F]+)|#([0-9]+)|([A-Za-z]+));?/g, (whole, hex, decimal, name) => {
    if (name) return REFERENCE_NAMES[name] ?? whole;
    const code = hex ? parseInt(hex, 16) : parseInt(decimal, 10);
    return code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : whole;
  });
}

/** What a parser reads as text up to its end tag; the tags inside are not tags. */
const TEXT_ELEMENTS = new Set(["script", "style", "textarea", "title", "xmp", "iframe", "noembed", "noframes", "noscript"]);

/**
 * A page without `viewport-fit=cover` in the content of any <meta name=viewport>. Only such a
 * value's text changes. A comment and the text of a script, a style, a textarea or a title are
 * passed over: a tag written there is not one.
 */
export function withoutViewportFitCover(html: string): string {
  const n = html.length;
  let out = "";
  let kept = 0;
  let i = 0;
  while (i < n) {
    const lt = html.indexOf("<", i);
    if (lt < 0) break;
    if (html.startsWith("<!--", lt)) {
      const at = lt + 4;
      if (html.startsWith(">", at)) i = at + 1;
      else if (html.startsWith("->", at)) i = at + 2;
      else {
        const ends = /--!?>/g;
        ends.lastIndex = at;
        i = ends.exec(html) ? ends.lastIndex : n;
      }
      continue;
    }
    const next = html[lt + 1];
    if (next === "!" || next === "?") {
      // A doctype, or what a parser takes for a comment: to the next `>`.
      const end = html.indexOf(">", lt);
      if (end < 0) break;
      i = end + 1;
      continue;
    }
    const closing = next === "/";
    if (!isTagLetter(html[lt + (closing ? 2 : 1)])) {
      i = lt + 1;
      continue;
    }
    const tag = scanTag(html, lt + (closing ? 2 : 1));
    if (!tag) break;
    i = tag.end;
    if (closing) continue;
    if (tag.name === "plaintext") break;
    if (TEXT_ELEMENTS.has(tag.name)) {
      const ends = new RegExp(`</${tag.name}(?=[ \\t\\n\\f\\r/>])`, "gi");
      ends.lastIndex = i;
      const end = ends.exec(html);
      if (!end) break;
      i = end.index;
      continue;
    }
    if (tag.name !== "meta") continue;
    // A repeated attribute counts once, the first time, as in a browser.
    const named = tag.attributes.find((attribute) => attribute.name === "name");
    const content = tag.attributes.find((attribute) => attribute.name === "content");
    if (!named || named.from < 0 || !content || content.from < 0) continue;
    const valueOf = (attribute: TagAttribute) =>
      attribute.quoted ? html.slice(attribute.from + 1, attribute.to - 1) : html.slice(attribute.from, attribute.to);
    if (readReferences(valueOf(named)).toLowerCase() !== "viewport") continue;
    const written = valueOf(content);
    const value = readReferences(written);
    const stripped = stripViewportFitCover(value);
    if (stripped === value) continue;
    let replacement: string;
    // Written with character references: the value they spell is stripped, and written whole again.
    if (value !== written) replacement = `"${stripped.replace(/&/g, "&amp;").replace(/"/g, "&quot;")}"`;
    else if (content.quoted) replacement = html[content.from] + stripped + html[content.from];
    // `content=` with nothing after it would take the next attribute as its value.
    else replacement = stripped || '""';
    out += html.slice(kept, content.from) + replacement;
    kept = content.to;
  }
  return kept ? out + html.slice(kept) : html;
}

export function normalizeCanvasSurface(raw: unknown): CanvasSurface {
  const value = text(raw);
  return value === "nav" || value === "both" ? value : "topic";
}

export function normalizeCanvas(data: any): Canvas {
  const actions: CanvasAction[] = [];
  for (const item of Array.isArray(data?.actions) ? data.actions : []) {
    const name = text(item?.name);
    if (name) {
      const has_command = typeof item?.has_command === "boolean" ? item.has_command : Boolean(text(item?.command));
      const has_entry = typeof item?.has_entry === "boolean" ? item.has_entry : Boolean(text(item?.entry));
      actions.push({ name, confirm: item?.confirm !== false, has_command, has_entry });
    }
  }
  const capabilities: string[] = [];
  for (const item of Array.isArray(data?.capabilities) ? data.capabilities : []) {
    const cap = text(item);
    if (cap && !capabilities.includes(cap)) capabilities.push(cap);
  }
  return {
    id: text(data?.id),
    name: text(data?.name) || text(data?.id),
    entry: text(data?.entry),
    type: data?.type === undefined ? "html" : text(data.type),
    ...(data?.type === "native" && Array.isArray(data.media_origins)
      ? { mediaOrigins: data.media_origins.slice(0, 8).map(mediaOrigin).filter(Boolean) } : {}),
    surface: normalizeCanvasSurface(data?.surface),
    html: typeof data?.html === "string" ? withoutViewportFitCover(data.html) : "",
    capabilities,
    actions,
    ...normalizeCanvasState(data),
  };
}

/** Extracts the Console topic ID from a `console:<topic_id>` session key, or `""` when invalid. */
export function topicFromCanvasSession(session: string): string {
  if (typeof session !== "string" || !session.startsWith("console:")) return "";
  const id = session.slice("console:".length).trim();
  return id && !id.includes("/") ? id : "";
}

function cleanReqId(raw: unknown): CanvasReqId | undefined {
  if (typeof raw === "string") return raw;
  if (typeof raw === "number" && Number.isFinite(raw)) return raw;
  return undefined;
}

function cleanSessionKey(raw: unknown): string | null {
  if (typeof raw !== "string") return null;
  const key = raw.trim();
  if (!key || key.length > CANVAS_SESSION_MAX || /[\s\x00-\x1f\x7f]/u.test(key)) return null;
  return key;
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
    const req_id = cleanReqId(message.req_id);
    const reqField = req_id !== undefined ? { req_id } : {};
    // By its exact name: a declared action is never guessed from one that looks like it.
    if (!actions.some((action) => action.name === name)) {
      return { type: "refused", action: name.slice(0, 64), code: "unknown_action", ...reqField };
    }
    const args = message.args ?? {};
    if (!isObject(args)) return { type: "refused", action: name, code: "invalid_args", ...reqField };
    return { type: "action", action: name, args, ...reqField };
  }
  switch (message.type) {
    case "media_play":
      return (message.kind === "audio" || message.kind === "video") && typeof message.src === "string"
        ? { type: "media_play", kind: message.kind, src: message.src,
            offset: typeof message.offset === "number" ? message.offset : 0, more: message.more === true } : null;
    case "media_stop":
      return { type: "media_stop" };
    case "ready":
      return { type: "ready" };
    case "refresh":
      return { type: "refresh" };
    case "ui_state":
      return { type: "ui_state", value: message.value ?? null };
    case "watch": {
      if (!Array.isArray(message.sessions) || message.sessions.length > CANVAS_WATCH_SESSIONS_MAX) return null;
      const sessions: string[] = [];
      for (const item of message.sessions) {
        const key = cleanSessionKey(item);
        if (!key) return null;
        if (!sessions.includes(key)) sessions.push(key);
      }
      return { type: "watch", sessions };
    }
    case "open_session": {
      const session = cleanSessionKey(message.session);
      return session ? { type: "open_session", session } : null;
    }
    case "voice_start":
      return { type: "voice_start", meter: message.meter === true };
    case "voice_stop": {
      if (message.send !== undefined && typeof message.send !== "boolean") return null;
      return { type: "voice_stop", send: message.send !== false };
    }
    case "voice_cancel":
      return { type: "voice_cancel" };
    case "voice_speak": {
      if (typeof message.text !== "string") return null;
      const line = message.text.trim();
      if (!line || line.length > CANVAS_SPEAK_MAX) return null;
      return { type: "voice_speak", text: line };
    }
    case "voice_shush":
      return { type: "voice_shush" };
    default:
      return null;
  }
}

export interface CanvasAppearance {
  id: string;
  scheme: "light" | "dark";
  fontLevel: number;
  fontScale: number;
  bottomInset: number;
  cssVars: import("nsh").Theme["cssVars"];
}

export interface CanvasPlayer { html: string; kind: "audio" | "video" }

export interface CanvasSessionOptions {
  onMedia?: (player: CanvasPlayer | null) => void;
  canvas: Canvas;
  /**
   * Asks the agent to carry the action out; rejects with an Error whose message says why not.
   * `state` is there when the action ran at once (it has a command): the state it left.
   *
   * `topic` is there only for a plugin with the "workspace" capability: the chat the action is
   * bound to, the one whose context the page was told. It runs there and nowhere else, whatever
   * chat is shown by the time it is sent. Any other plugin's action runs where it always did.
   */
  sendAction: (action: string, args: Record<string, unknown>, topic?: string) => Promise<{ taskId: string; session?: string; state?: CanvasState }>;
  readState: () => Promise<CanvasState>;
  /**
   * Reads the context of the chat `topic`, for a plugin with the "workspace" capability; rejects
   * when it could not be read. Without it the context never changes.
   */
  readContext?: (topic: string) => Promise<CanvasContext>;
  /** The chat the page opens beside ("" for a draft, or none), as `chatChanged` names the later ones. */
  topic?: string;
  /** The context of that chat (`topic`) as it was read, or could not be, before the page opened. */
  context?: CanvasContextRead;
  /** Asks the person; false leaves the action unsent. */
  confirm: (action: CanvasAction, args: Record<string, unknown>) => Promise<boolean>;
  /** What the page kept for itself on this device (`ui_state`). */
  uiState?: { read: () => unknown; write: (value: unknown) => void };
  /** Optional host adapter for watching and opening opaque conversation sessions. */
  sessions?: CanvasSessionHost;
  /** Optional host adapter for proxying button-driven voice turns when `"voice"` is declared. */
  voice?: CanvasVoiceHost;
  /** How often the state is read again while the page is open. */
  pollMs?: number;
  /** Whether the page is beside a chat (default true): its actions' tasks run there. */
  chat?: boolean;
}

let canvasSessionWatcher: ((session: CanvasSession) => void) | null = null;

/** For tests: told of every canvas session as it opens (to speak as its page would). null stops it. */
export function watchCanvasSessions(watcher: ((session: CanvasSession) => void) | null) {
  canvasSessionWatcher = watcher;
}

/** One opening of a canvas, from its page's first message to its closing. */
export function openCanvasSession(options: CanvasSessionOptions) {
  const { canvas } = options;
  const pollMs = options.pollMs ?? 3000;
  const hasVoice = canvas.capabilities.includes(CANVAS_CAPABILITY_VOICE);
  let post: ((message: string) => void) | null = null;
  let closed = false;
  let revision = canvas.revision;
  // Only a plugin that declares the capability is ever told anything about the chat's workspace.
  const hasWorkspace = canvas.capabilities.includes(CANVAS_CAPABILITY_WORKSPACE);
  const noWorkspace: CanvasContextRead = { context: { workspace: null } };
  let context: CanvasContextRead =
    options.chat === false ? noWorkspace : (options.context ?? canvasContextFailure(new Error("the workspace context was not read")));
  // What the page is beside is one binding: a chat (`topic`) and the count of the changes that led
  // to it (`generation`: a chat come back to is not the chat it was, A→B→A is three). Everything
  // that takes time is tied to the binding it started under, and dropped when that is no longer
  // the one: a context read, a page's opening, a question to the person, an action on its way.
  let generation = 0;
  let topic = options.chat === false ? "" : (options.topic ?? "");
  // The binding `context` was read for, and the one whose context the page has been told (-1 until
  // `init` sends the opening context). A "workspace" page acts only when all three are one.
  let contextGeneration = 0;
  let toldGeneration = -1;
  interface ActionFlight {
    /** null while awaiting confirm(); set to the binding generation once sent to the agent. */
    generation: number | null;
    exclusive: boolean;
  }
  const flights = new Set<ActionFlight>();
  const hasExclusiveFlight = () => {
    for (const item of flights) if (item.exclusive) return true;
    return false;
  };
  let contextSeq = 0;
  let ready = false;
  let embeddedMedia = "";
  let appearance: CanvasAppearance | undefined;
  let appearanceJSON = "";
  // The page said `ready` while the context of the chat it is beside was still being read: its
  // `init` waits for that read, so it never opens with the context of the chat before.
  let initWaiting = false;
  // The chat changed and the page was not yet told the context of the new one.
  let announce = false;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let watchedSessions: string[] = [];
  let lastSessionsJSON = "";
  let unsubscribeVoice: (() => void) | undefined;
  let webErrorHandler: ((event: CanvasWebError) => void) | null = null;

  const send = (message: Record<string, unknown>) => {
    if (!closed) post?.(JSON.stringify(message));
  };

  function routeVoice(run: (voice: CanvasVoiceHost) => void) {
    if (!hasVoice) {
      send({ type: "voice_error", code: "capability_not_declared" });
      return;
    }
    if (options.chat === false || !options.voice) {
      send({ type: "voice_error", code: "no_topic" });
      return;
    }
    run(options.voice);
  }

  const VALID_SESSION_STATUSES = new Set<CanvasSessionStatus>(["running", "waiting", "done", "error", "idle"]);

  function pushSessions(always: boolean) {
    if (closed || (!always && !watchedSessions.length)) return;
    const sessions: Record<string, CanvasSessionStatus> = {};
    for (const key of watchedSessions) {
      const status = options.sessions?.status(key);
      if (status && VALID_SESSION_STATUSES.has(status)) sessions[key] = status;
    }
    const next = JSON.stringify(sessions);
    if (!always && next === lastSessionsJSON) return;
    lastSessionsJSON = next;
    send({ type: "sessions", sessions });
  }
  const unsubscribeSessions = options.sessions?.subscribe?.(() => pushSessions(false));

  function showState(next: CanvasState) {
    revision = next.revision;
    send({ type: "state", state: next.state });
  }

  async function refresh(always: boolean) {
    try {
      const next = await options.readState();
      if (closed || (!always && next.revision === revision)) return;
      showState(next);
    } catch {
      // The state shown stays; the next read may reach the agent.
    }
  }

  /**
   * Reads the context again. The page is told when it differs from what it has (`always`: in any
   * case, the chat itself changed). A read that failed is told as that, and tried again with the
   * state: the page is never given a null workspace for it.
   */
  async function loadContext(always: boolean) {
    if (!hasWorkspace || closed) return;
    if (always) announce = true;
    const seq = ++contextSeq;
    // The read is of this binding's chat, and its answer is this binding's alone.
    const bound = generation;
    const read = options.readContext;
    const at = topic;
    let next: CanvasContextRead;
    if (options.chat === false) next = noWorkspace;
    else if (!read) next = context;
    else next = await readCanvasContext(() => read(at));
    // A later read was started, or the page is beside something else: that answer is the one that counts.
    if (closed || seq !== contextSeq || bound !== generation) return;
    const changed = JSON.stringify(next) !== JSON.stringify(context);
    context = next;
    contextGeneration = bound;
    // Before its `ready` the page hears nothing: `init` brings what was read by then, and one
    // that waited for this read goes now.
    if (!ready) {
      if (initWaiting) init();
      return;
    }
    toldGeneration = bound;
    if (!announce && !changed) return;
    announce = false;
    if ("context" in next) send({ type: "context_changed", context: next.context });
    else send({ type: "context_error", ...next.failed });
  }

  function poll() {
    if (timer) clearTimeout(timer);
    timer = null;
    if (closed) return;
    timer = setTimeout(() => {
      timer = null;
      if (hasWorkspace && "failed" in context && contextGeneration === generation) void loadContext(false);
      void refresh(false).then(poll);
    }, pollMs);
  }

  async function act(name: string, args: Record<string, unknown>, reqId?: CanvasReqId) {
    const reqField = reqId !== undefined ? { req_id: reqId } : {};
    const refuse = (code: string, error = "") =>
      send({ type: "action", action: name, ok: false, code, ...(error ? { error } : {}), ...reqField });
    const action = canvas.actions.find((item) => item.name === name);
    if (!action) return refuse("unknown_action");
    const task = canvasActionNeedsChat(action);
    if (options.chat === false && task) return refuse("no_topic");
    const exclusive = action.confirm || task;
    if (exclusive ? flights.size > 0 : hasExclusiveFlight() || flights.size >= CANVAS_CONCURRENT_COMMAND_ACTIONS_MAX) {
      return refuse("busy");
    }
    // A "workspace" page asks on the strength of the context it was told. It has not yet heard of
    // the chat (or workspace) it is beside now: what it asks is about the one before.
    if (hasWorkspace && toldGeneration !== generation) return refuse("context_changed");
    const record: ActionFlight = { generation: null, exclusive };
    flights.add(record);
    const flightMoved = () => hasWorkspace && record.generation !== null && record.generation !== generation;
    try {
      const asked = generation;
      const at = topic;
      if (action.confirm && !(await options.confirm(action, args))) return refuse("cancelled");
      if (closed) return;
      // The person said yes beside another chat (or, for a "workspace" plugin, another workspace)
      // than the one the action would now run in.
      if (asked !== generation) return refuse("context_changed");
      record.generation = asked;
      // A "workspace" plugin's action goes to the chat it was asked beside, by name.
      const started = await (hasWorkspace ? options.sendAction(name, args, at) : options.sendAction(name, args));
      if (closed) return;
      // It ran, in the chat it was bound to, and the page is beside another now: neither its
      // success nor the state it left is that page's to hear as its own. The state comes with the
      // next read, as any change of it does.
      if (flightMoved()) return refuse("context_changed");
      send({
        type: "action",
        action: name,
        ok: true,
        task_id: started.taskId,
        ...(started.session ? { session: started.session } : {}),
        ...reqField,
      });
      if (started.state) {
        // It ran already: this is what it left.
        if (started.state.revision !== revision) showState(started.state);
      }
    } catch (error) {
      if (closed) return;
      if (flightMoved()) refuse("context_changed");
      else {
        const code = text((error as { code?: unknown })?.code);
        refuse(
          code === CANVAS_WORKSPACE_UNAVAILABLE || code === "no_topic" ? code : "failed",
          (error as Error)?.message || "",
        );
      }
    } finally {
      flights.delete(record);
    }
  }

  function init() {
    initWaiting = false;
    send({
      type: "init",
      ...(canvas.type === "native" ? { media_origins: canvas.mediaOrigins ?? [] } : {}),
      ...(appearance ? { appearance } : {}),
      actions: canvas.actions.map((action) => action.name),
      ...(canvas.capabilities.length ? { capabilities: canvas.capabilities } : {}),
      state: canvas.state,
      ui_state: options.uiState?.read() ?? null,
      chat: options.chat !== false,
      can_open_session: typeof options.sessions?.open === "function",
      ...(hasWorkspace ? ("context" in context ? { context: context.context } : { context_error: context.failed }) : {}),
      ...(hasVoice
        ? {
            voice:
              options.chat !== false && options.voice
                ? options.voice.snapshot()
                : { available: false, can_record: false, can_speak: false, can_meter: false, can_pitch: false, state: "idle" },
          }
        : {}),
    });
    if (hasVoice && options.chat !== false && options.voice?.subscribe) {
      unsubscribeVoice?.();
      unsubscribeVoice = options.voice.subscribe(
        (event) => send({ type: "voice", ...event }),
        (err) => send({ type: "voice_error", ...err }),
      );
    }
    ready = true;
    announce = false;
    toldGeneration = contextGeneration;
    // The plugin's hooks, and its actions' tasks, write the state when they get there: it
    // is read again for as long as the page is open.
    poll();
  }

  const session = {
    setAppearance(next: CanvasAppearance) {
      if (closed) return;
      const encoded = JSON.stringify(next);
      if (encoded === appearanceJSON) return;
      appearanceJSON = encoded;
      appearance = next;
      if (ready) send({ type: "appearance", appearance });
    },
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
        case "media_stop":
          embeddedMedia = "";
          if (canvas.type === "native" && ready) options.onMedia?.(null);
          return;
        case "media_play": {
          if (canvas.type !== "native" || !ready) return;
          if (message.offset === 0) embeddedMedia = "";
          if (message.offset !== embeddedMedia.length || embeddedMedia.length + message.src.length > 8 * 1024 * 1024 + 128) {
            embeddedMedia = "";
            send({ type: "media_error", code: "media_denied" });
            return;
          }
          if (message.more) {
            embeddedMedia += message.src;
            return;
          }
          const src = embeddedMedia + message.src;
          embeddedMedia = "";
          const html = canvasPlayer({ kind: message.kind, src }, canvas.mediaOrigins ?? []);
          if (!html || !options.onMedia) send({ type: "media_error", code: html ? "media_unavailable" : "media_denied" });
          else options.onMedia({ kind: message.kind, html });
          return;
        }
        case "ready":
          // The chat changed and its context is still being read (a "workspace" plugin's only):
          // `init` goes when it is, with that chat's context and no other's.
          if (hasWorkspace && contextGeneration !== generation) {
            ready = false;
            initWaiting = true;
            return;
          }
          init();
          return;
        case "refresh":
          void refresh(true);
          void loadContext(false);
          return;
        case "ui_state":
          options.uiState?.write(message.value);
          return;
        case "watch":
          watchedSessions = message.sessions;
          pushSessions(true);
          options.sessions?.onWatch?.(watchedSessions);
          return;
        case "open_session":
          options.sessions?.open?.(message.session);
          return;
        case "refused":
          send({
            type: "action",
            action: message.action,
            ok: false,
            code: message.code,
            ...(message.req_id !== undefined ? { req_id: message.req_id } : {}),
          });
          return;
        case "action":
          void act(message.action, message.args, message.req_id);
          return;
        case "voice_start":
          routeVoice((voice) => voice.start(message.meter));
          return;
        case "voice_stop":
          routeVoice((voice) => voice.stop(message.send));
          return;
        case "voice_cancel":
          routeVoice((voice) => voice.cancel());
          return;
        case "voice_speak":
          routeVoice((voice) => voice.speak(message.text));
          return;
        case "voice_shush":
          routeVoice((voice) => voice.shush());
          return;
      }
    },
    notifySessions() {
      pushSessions(false);
    },
    /**
     * The page is beside another chat now: `next`. An action still being asked about is not sent
     * (any plugin's); a "workspace" plugin's page is told the new chat's context, hears nothing
     * more of an action sent beside the chat before, and no other page is told anything.
     *
     * `continues`: the chat is the draft the page was beside, made a topic by the task of the
     * action now on its way. That action's answer is still this page's.
     */
    chatChanged(next = "", continues = false) {
      if (closed) return;
      const before = generation;
      generation += 1;
      topic = options.chat === false ? "" : next;
      if (continues) {
        for (const item of flights) {
          if (item.generation === before) item.generation = generation;
        }
      }
      void loadContext(true);
    },
    /** The chat's workspace may have changed. Nothing to a plugin without the "workspace" capability. */
    workspaceChanged() {
      if (closed || !hasWorkspace) return;
      generation += 1;
      void loadContext(false);
    },
    /** Registers the host view's `<WebView onError>` handler so test probes can drive it too. */
    onWebError(next: ((event: CanvasWebError) => void) | null) {
      webErrorHandler = next;
    },
    /** Forwards a `<WebView onError>` event to the registered host view handler. */
    reportWebError(event: CanvasWebError) {
      if (!closed) webErrorHandler?.(event);
    },
    close() {
      closed = true;
      embeddedMedia = "";
      options.onMedia?.(null);
      post = null;
      webErrorHandler = null;
      watchedSessions = [];
      flights.clear();
      unsubscribeSessions?.();
      unsubscribeVoice?.();
      unsubscribeVoice = undefined;
      if (hasVoice && options.voice) {
        options.voice.cancel();
        options.voice.shush();
      }
      if (timer) clearTimeout(timer);
      timer = null;
    },
  };
  canvasSessionWatcher?.(session);
  return session;
}

export type CanvasSession = ReturnType<typeof openCanvasSession>;

/** The page's own state on this device, kept as JSON under one key per agent and plugin. */
export function canvasUIStateStore(store: { getItem: (key: string) => string | null; setItem: (key: string, value: string) => void; removeItem?: (key: string) => void }, endpointRef: string, plugin: string) {
  const key = `pluginCanvasUI:${endpointRef}:${plugin}`;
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
const PLUGIN_NAME = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/u;

/** The plugin a block's body names (`plugin=<name>`), "" when it names none. */
export function canvasBlockPlugin(body: string) {
  for (const line of String(body || "").split(/\r?\n/u)) {
    const match = /^\s*plugin\s*=\s*(.+?)\s*$/u.exec(line);
    if (!match) continue;
    const name = match[1].replace(/^["']|["']$/gu, "");
    return PLUGIN_NAME.test(name) && !name.includes("..") ? name : "";
  }
  return "";
}

/** The plugins whose canvas a text's blocks open, in order. */
export function canvasBlockPlugins(source: string) {
  const out: string[] = [];
  for (const match of String(source || "").matchAll(CANVAS_BLOCK)) {
    const name = canvasBlockPlugin(match[3]);
    if (name) out.push(name);
  }
  return out;
}

/** The plugins whose skills a text names (`$plugin:skill`, internal/caprefs), lower-cased. */
export function pluginReferences(source: string) {
  const out: string[] = [];
  for (const match of String(source || "").matchAll(/(^|[^A-Za-z0-9_])\$([A-Za-z0-9][A-Za-z0-9_.-]*):[A-Za-z0-9_]/gu)) {
    out.push(match[2].toLowerCase());
  }
  return out;
}

/* ---------- the message of an action's task ---------- */

/**
 * What a canvas action's task says, as the agent writes it (plugins.CanvasAction): "Canvas action
 * `name` of plugin `name`", a blank line, then the arguments as a fenced JSON object. null for any
 * other text.
 */
export function parseCanvasActionMessage(source: unknown): { action: string; plugin: string; args: Record<string, unknown> } | null {
  const match = /^Canvas action `([a-z][a-z0-9_]{0,63})` of plugin `([A-Za-z0-9][A-Za-z0-9_.-]{0,63})`\n\n(`{3,})json\n([\s\S]*)\n\3$/u.exec(String(source ?? "").trim());
  if (!match) return null;
  try {
    const args = JSON.parse(match[4]);
    return isObject(args) ? { action: match[1], plugin: match[2], args } : null;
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
