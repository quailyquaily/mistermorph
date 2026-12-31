// @ts-check
// The Lead plugin's model: operations, their workers, and every rule about them. hooks.js,
// tools.js, canvas/actions.js and service.js are thin callers of this file, and all four share
// one store, the Canvas state (`host.canvas`, state.json): each module has a `host.storage` file
// of its own, so nothing else is common to them. hooks/lead_helper.py (git, test commands, gh)
// reads and writes the same file.
//
// Only a background service has `host.topics`. A tool, a hook and a page action therefore only
// write down what is wanted (a worker to start, an excerpt to read, a worker to stop), and
// `tick`, run by service.js, makes the calls.

export const LIMITS = {
  /** A report to the Lead is at most this long. */
  digestChars: 3000,
  /** Workers that stop within this window are told to the Lead in one report. */
  coalesceMs: 8000,
  /** A report is delivered only to a Lead that has been idle this long. */
  idleMs: 2000,
  /** The spend is summed and compared with the budget this often. */
  budgetMs: 30000,
  /** CI failures sent back to one worker, at most. */
  ciTries: 3,
  children: 100,
  raceMax: 5,
  pending: 500,
  ops: 20,
  notes: 50,
  readDefault: 20,
  readMax: 100,
  readChars: 24000,
  readMessageChars: 1500,
  ciMessageChars: 12000,
  requestTtlMs: 120000,
  briefChars: 600,
};

export const TIMES = { sweepMs: 1000 };

export const CODERS = ["claude", "codex", "agy", "grok", "copilot", "muse"];
export const FORMATIONS = ["pincer", "relay", "race"];
export const KINDS = ["engineer", "reviewer"];

// ---------------------------------------------------------------------------------------------
// Small helpers

export function str(value) {
  return typeof value === "string" ? value.trim() : "";
}

export function errorText(err) {
  return err && typeof err === "object" && "message" in err ? String(err.message) : String(err);
}

export function clip(text, max) {
  const s = String(text == null ? "" : text);
  return s.length <= max ? s : s.slice(0, Math.max(0, max - 1)) + "…";
}

function firstLine(text) {
  for (const line of String(text || "").split("\n")) {
    if (line.trim()) return line.trim();
  }
  return "";
}

function num(value, fallback) {
  const n = typeof value === "string" && value.trim() !== "" ? Number(value) : value;
  return typeof n === "number" && isFinite(n) ? n : fallback;
}

function bool(value, fallback) {
  if (typeof value === "boolean") return value;
  if (value === "true" || value === "1") return true;
  if (value === "false" || value === "0") return false;
  return fallback;
}

function money(n) {
  return "$" + (Math.round(num(n, 0) * 100) / 100).toFixed(2);
}

function ms(iso) {
  const t = Date.parse(String(iso || ""));
  return isFinite(t) ? t : 0;
}

// --- UUID version 5 (SHA-1): the session id the runtime gives hooks and tools ------------------

function utf8Bytes(text) {
  const out = [];
  for (let i = 0; i < text.length; i++) {
    let c = text.charCodeAt(i);
    if (c >= 0xd800 && c <= 0xdbff && i + 1 < text.length) {
      c = 0x10000 + ((c - 0xd800) << 10) + (text.charCodeAt(++i) - 0xdc00);
    }
    if (c < 0x80) out.push(c);
    else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 63));
    else if (c < 0x10000) out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
    else out.push(0xf0 | (c >> 18), 0x80 | ((c >> 12) & 63), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
  }
  return out;
}

function sha1(bytes) {
  const words = [];
  for (let i = 0; i < bytes.length; i++) words[i >> 2] |= bytes[i] << (24 - (i % 4) * 8);
  const bits = bytes.length * 8;
  words[bits >> 5] |= 0x80 << (24 - (bits % 32));
  words[(((bits + 64) >> 9) << 4) + 15] = bits;
  let h0 = 0x67452301, h1 = 0xefcdab89, h2 = 0x98badcfe, h3 = 0x10325476, h4 = 0xc3d2e1f0;
  const w = new Array(80);
  const rol = (n, c) => (n << c) | (n >>> (32 - c));
  for (let i = 0; i < words.length; i += 16) {
    for (let t = 0; t < 80; t++) w[t] = t < 16 ? words[i + t] | 0 : rol(w[t - 3] ^ w[t - 8] ^ w[t - 14] ^ w[t - 16], 1);
    let a = h0, b = h1, c = h2, d = h3, e = h4;
    for (let t = 0; t < 80; t++) {
      let f, k;
      if (t < 20) (f = (b & c) | (~b & d)), (k = 0x5a827999);
      else if (t < 40) (f = b ^ c ^ d), (k = 0x6ed9eba1);
      else if (t < 60) (f = (b & c) | (b & d) | (c & d)), (k = 0x8f1bbcdc);
      else (f = b ^ c ^ d), (k = 0xca62c1d6);
      const temp = (rol(a, 5) + f + e + k + w[t]) | 0;
      e = d;
      d = c;
      c = rol(b, 30);
      b = a;
      a = temp;
    }
    h0 = (h0 + a) | 0;
    h1 = (h1 + b) | 0;
    h2 = (h2 + c) | 0;
    h3 = (h3 + d) | 0;
    h4 = (h4 + e) | 0;
  }
  const out = [];
  for (const h of [h0, h1, h2, h3, h4]) out.push((h >>> 24) & 255, (h >>> 16) & 255, (h >>> 8) & 255, h & 255);
  return out;
}

const NAMESPACE_URL = [0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8];

/**
 * The `session_id` hooks and tools carry for a conversation key such as `console:<topic_id>`:
 * a UUID (version 5, of "mistermorph:" + key), not the key. `host.topics` speaks in keys, so the
 * plugin keeps both for the Lead and for every worker.
 */
export function sessionUUID(key) {
  if (!key) return "";
  const hash = sha1(NAMESPACE_URL.concat(utf8Bytes("mistermorph:" + key))).slice(0, 16);
  hash[6] = (hash[6] & 0x0f) | 0x50;
  hash[8] = (hash[8] & 0x3f) | 0x80;
  const hex = hash.map((b) => (b < 16 ? "0" : "") + b.toString(16)).join("");
  return hex.slice(0, 8) + "-" + hex.slice(8, 12) + "-" + hex.slice(12, 16) + "-" + hex.slice(16, 20) + "-" + hex.slice(20);
}

// ---------------------------------------------------------------------------------------------
// The state

export function emptyState() {
  return { version: 1, seq: 0, leads: {}, order: [], ops: {}, pending_settlements: [], needs_you: [], requests: {}, replies: {}, service: {} };
}

/** A state of any age or origin, as this version reads it. Never throws. */
export function shape(raw) {
  const s = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  const base = emptyState();
  for (const key of Object.keys(base)) {
    const want = base[key];
    const have = s[key];
    if (Array.isArray(want) ? !Array.isArray(have) : typeof want === "object" ? !have || typeof have !== "object" || Array.isArray(have) : typeof have !== typeof want) {
      s[key] = want;
    }
  }
  s.version = 1;
  for (const id of Object.keys(s.ops)) {
    const op = s.ops[id];
    if (!op || typeof op !== "object") {
      delete s.ops[id];
      continue;
    }
    op.id = id;
    if (!op.orders || typeof op.orders !== "object") op.orders = {};
    if (!Array.isArray(op.children)) op.children = [];
    if (!Array.isArray(op.objectives)) op.objectives = [];
    if (!Array.isArray(op.notes)) op.notes = [];
  }
  s.order = s.order.filter((id) => s.ops[id]);
  for (const id of Object.keys(s.ops)) if (!s.order.includes(id)) s.order.push(id);
  return s;
}

const REVS = 16;

/**
 * One change to the state: read, change, write when something changed.
 *
 * Several writers share state.json (hooks, tools, page actions, the service, the helper script)
 * and nothing locks it: a writer that read before this write and writes after it would undo it.
 * So every write leaves a mark in `revs`, and the writer looks again a moment later: when its
 * mark is gone, its write was overwritten and the change is made again on what is there now.
 * `change` must therefore be a change that can be made twice.
 */
export async function mutate(host, change) {
  let result;
  for (let attempt = 0; attempt < 4; attempt++) {
    const state = shape(await host.canvas.readState());
    const before = JSON.stringify(state);
    result = await change(state, { config: host.config || {}, now: Date.now() });
    if (JSON.stringify(state) === before) return result;
    const mark = host.crypto.randomHex(4);
    state.revs = (Array.isArray(state.revs) ? state.revs : []).concat(mark).slice(-REVS);
    await host.canvas.writeState(state);
    await host.sleep(60);
    const after = await host.canvas.readState();
    if (after && Array.isArray(after.revs) && after.revs.includes(mark)) return result;
  }
  return result;
}

export function standingOrders(config, args) {
  const c = config || {};
  const a = args || {};
  const formation = str(a.formation) || str(c.formation) || "pincer";
  return {
    budget_usd: Math.max(0, num(a.budget_usd, num(c.budget_usd, 20))),
    worktrees: bool(a.worktrees, true),
    no_push_main: true,
    confirm_brief: bool(a.confirm_brief, bool(c.confirm_brief, true)),
    fix_ci: bool(a.fix_ci, bool(c.fix_ci, true)),
    formation: FORMATIONS.includes(formation) ? formation : "pincer",
  };
}

export function ordersText(orders) {
  return (
    "Standing Orders: budget " + (orders.budget_usd > 0 ? money(orders.budget_usd) : "unlimited") +
    "; each worker in its own worktree: " + (orders.worktrees ? "yes" : "no") +
    "; never push to main: yes; the owner confirms the plan before workers start: " + (orders.confirm_brief ? "yes" : "no") +
    "; CI auto-fix (3 tries): " + (orders.fix_ci ? "on" : "off") + "; formation: " + orders.formation + "."
  );
}

function newOp(state, fields, ctx) {
  state.seq += 1;
  const id = "op" + state.seq;
  const op = {
    id,
    title: clip(str(fields.title) || "Operation " + state.seq, 120),
    workspace_dir: str(fields.workspace_dir),
    lead_uuid: "",
    lead_key: "",
    phase: "briefing",
    orders: standingOrders(ctx.config, fields),
    plan_confirmed: false,
    proposal: null,
    objectives: [],
    debrief: null,
    children: [],
    notes: [],
    spend_usd: 0,
    lead_cost_usd: 0,
    paused: false,
    budget_decision: null,
    created_at: ctx.now,
  };
  state.ops[id] = op;
  state.order.push(id);
  // The oldest ended operations make room.
  while (state.order.length > LIMITS.ops) {
    const drop = state.order.find((oid) => state.ops[oid].phase === "ended");
    if (!drop) break;
    delete state.ops[drop];
    state.order = state.order.filter((oid) => oid !== drop);
  }
  return op;
}

export function live(op) {
  return !!op && op.phase !== "ended";
}

export function liveOps(state) {
  return state.order.map((id) => state.ops[id]).filter(live);
}

export function opOfLead(state, sessionId) {
  const id = state.leads[str(sessionId)];
  const op = id ? state.ops[id] : null;
  return live(op) ? op : null;
}

export function childOf(op, ref) {
  const text = String(ref == null ? "" : ref).trim();
  const n = /^#?\d+$/.test(text) ? Number(text.replace("#", "")) : 0;
  return op.children.find((c) => (n ? c.n === n : c.session_id === text || c.hook_session === text)) || null;
}

/** The operation and worker a session id (a key or a hook's UUID) belongs to. */
export function findChild(state, sessionId) {
  const id = str(sessionId);
  if (!id) return null;
  for (const op of liveOps(state)) {
    const child = op.children.find((c) => c.session_id && (c.session_id === id || c.hook_session === id));
    if (child) return { op, child };
  }
  return null;
}

function note(op, text, now) {
  op.notes.push({ text: clip(text, 400), at: now });
  if (op.notes.length > LIMITS.notes) op.notes.splice(0, op.notes.length - LIMITS.notes);
}

// ---------------------------------------------------------------------------------------------
// Lead mode

const SESSION_HINT =
  "Run `echo $MISTERMORPH_SESSION_ID` and call lead_start again with its output as `session`: reports from workers are delivered to that conversation.";

/**
 * Makes a conversation a Lead. `session_id` is the UUID a tool call or a hook carries; `key` is
 * the conversation's key (`console:<topic_id>`), which only the conversation itself (or the page
 * beside it) can tell, and which must be the key of that UUID.
 */
export function startLead(state, who, args, ctx) {
  let uuid = str(who.session_id);
  const key = str(args.session);
  if (key) {
    if (uuid && sessionUUID(key) !== uuid) throw new Error("`session` is not this conversation's key. " + SESSION_HINT);
    uuid = sessionUUID(key);
  }
  if (!uuid) throw new Error("lead_start needs a conversation. " + SESSION_HINT);
  if (findChild(state, uuid) || (key && findChild(state, key))) throw new Error("a worker of an operation cannot become a Lead");
  let op = opOfLead(state, uuid);
  if (!op) {
    // An operation the owner prepared on the page for this workspace is taken over.
    const cwd = str(args.workspace_dir) || str(who.cwd);
    op = liveOps(state).reverse().find((o) => !o.lead_uuid && o.workspace_dir && o.workspace_dir === cwd) || null;
    if (op) {
      if (str(args.title)) op.title = clip(str(args.title), 120);
    } else {
      op = newOp(state, { ...args, workspace_dir: cwd }, ctx);
    }
    op.lead_uuid = uuid;
    state.leads[uuid] = op.id;
  }
  if (key) op.lead_key = key;
  return op;
}

/** An operation the owner prepares on the page before any conversation is its Lead. */
export function prepareOp(state, args, ctx) {
  const dir = str(args.workspace_dir);
  return liveOps(state).reverse().find((o) => !o.lead_uuid && o.workspace_dir === dir) || newOp(state, args, ctx);
}

/** The owner changes the Standing Orders on the page. `no_push_main` is not theirs to turn off. */
export function setOrders(state, op, args, ctx) {
  const o = op.orders;
  if (args.budget_usd != null) o.budget_usd = Math.max(0, num(args.budget_usd, o.budget_usd));
  if (args.worktrees != null) o.worktrees = bool(args.worktrees, o.worktrees);
  if (args.confirm_brief != null) o.confirm_brief = bool(args.confirm_brief, o.confirm_brief);
  if (args.fix_ci != null) o.fix_ci = bool(args.fix_ci, o.fix_ci);
  if (FORMATIONS.includes(str(args.formation))) o.formation = str(args.formation);
  return op;
}

/**
 * While the budget pause holds, the operation waits for its owner: nothing is started, nothing
 * is sent to a worker or to the Lead, and only the owner's click on the Lead page (Raise budget
 * or End) goes on. Every automatic dispatch of the service asks here first.
 */
export function held(op) {
  return !!op && (!!op.paused || !!op.budget_decision);
}

/**
 * The Lead's own `lead_end`. Refused while the budget pause holds: ending would clear the
 * owner's decision and lift the write gate, and that decision is the owner's alone.
 */
export function endByLead(state, op, ctx) {
  if (held(op)) {
    throw new Error("the operation is paused: its budget is spent. Only the owner can raise the budget or end it, on the Lead page. Tell the owner and wait.");
  }
  return endOp(state, op, ctx);
}

/** Ends an operation: its Lead is an ordinary conversation again and its workers are stopped. */
export function endOp(state, op, ctx) {
  op.phase = "ended";
  op.ended_at = ctx.now;
  op.paused = false;
  op.budget_decision = null;
  op.stop_pending = true;
  for (const id of Object.keys(state.leads)) if (state.leads[id] === op.id) delete state.leads[id];
  state.needs_you = state.needs_you.filter((n) => n.op !== op.id);
  state.pending_settlements = state.pending_settlements.filter((ev) => !op.children.some((c) => c.session_id === ev.session_id || c.hook_session === ev.session_id));
}

export function isLead(state, sessionId) {
  return !!opOfLead(state, sessionId);
}

// ---------------------------------------------------------------------------------------------
// The plan

/** A directory of an objective must stay inside the workspace. */
export function safeDir(dir) {
  const d = str(dir).replace(/\\/g, "/") || ".";
  if (d.startsWith("/") || /^[A-Za-z]:/.test(d) || d.startsWith("~")) return "";
  if (d.split("/").includes("..")) return "";
  return d.replace(/\/+$/, "") || ".";
}

function cleanAreas(areas) {
  const out = [];
  for (const raw of Array.isArray(areas) ? areas.slice(0, 24) : []) {
    if (!raw || typeof raw !== "object") continue;
    const name = clip(str(raw.name), 80);
    if (!name) continue;
    const area = { name, brief: clip(str(raw.brief), LIMITS.briefChars), objective: null };
    const cmd = clip(str(raw.objective_cmd) || str(raw.objective && raw.objective.cmd), 300);
    if (cmd) {
      const dir = safeDir(str(raw.objective_dir) || str(raw.objective && raw.objective.dir));
      if (!dir) throw new Error("objective of area " + name + ": the directory must be relative and inside the workspace (no `..`)");
      area.objective = { cmd, dir };
    }
    out.push(area);
  }
  return out;
}

/** The Lead proposes a plan (or replaces the one the page scanned). Only during the briefing. */
export function proposePlan(state, op, args, ctx) {
  if (op.plan_confirmed) throw new Error("the owner confirmed the plan; it can no longer be changed from here");
  const areas = cleanAreas(args.areas);
  if (!areas.length) throw new Error("a plan needs at least one area with a name");
  const formation = FORMATIONS.includes(str(args.formation)) ? str(args.formation) : op.orders.formation;
  op.proposal = { source: "lead", areas, formation, at: ctx.now, backends: (op.proposal && op.proposal.backends) || [] };
  op.plan_confirmed = false;
  return op.proposal;
}

/** The owner's click on Confirm Plan. No tool reaches this. */
export function confirmPlan(state, op, ctx) {
  if (op.plan_confirmed) return op;
  op.plan_confirmed = true;
  op.confirmed_at = ctx.now;
  if (op.phase === "briefing") op.phase = "active";
  if (op.proposal) {
    op.orders.formation = FORMATIONS.includes(op.proposal.formation) ? op.proposal.formation : op.orders.formation;
    op.objectives = [];
    for (const area of op.proposal.areas || []) {
      const o = area && area.objective;
      if (!o || !str(o.cmd)) continue;
      const dir = safeDir(o.dir);
      if (!dir) continue;
      if (!op.objectives.some((x) => x.cmd === o.cmd && x.dir === dir)) op.objectives.push({ cmd: str(o.cmd), dir });
    }
    // The commands were shown to the owner and confirmed: they may run without another click.
    op.objectives_confirmed = true;
  }
  note(op, "The owner confirmed the plan: workers can be started.", ctx.now);
  return op;
}

// ---------------------------------------------------------------------------------------------
// Workers

function identity(coder, profile) {
  if (str(coder)) return "coder:" + str(coder);
  if (str(profile)) return "profile:" + str(profile);
  return "engine";
}

/**
 * The backend of a new worker.
 *
 * An engineer runs on what the call names, else on the plugin's `engineer_coder`, else on the
 * agent's own engine. A reviewer that names nothing is paired with a backend other than
 * Engineer #1's, the first that differs of: the plugin's `reviewer_coder`, its
 * `reviewer_model_profile`, the coding CLIs the scan found installed (in the order claude, codex,
 * agy, grok, copilot, muse), the agent's own engine. When none differs, the reviewer runs on the same
 * backend and `paired` is false.
 */
export function pickBackend(op, kind, args, config) {
  const c = config || {};
  if (str(args.coder) || str(args.model_profile)) {
    return { coder: str(args.coder), model_profile: str(args.coder) ? "" : str(args.model_profile), paired: true };
  }
  if (kind !== "reviewer") return { coder: str(c.engineer_coder), model_profile: "", paired: true };
  const first = op.children.find((ch) => ch.kind === "engineer");
  const base = first ? identity(first.coder, first.model_profile) : identity(str(c.engineer_coder), "");
  const found = (op.proposal && Array.isArray(op.proposal.backends) ? op.proposal.backends : []).filter((b) => CODERS.includes(b));
  const candidates = [];
  if (str(c.reviewer_coder)) candidates.push({ coder: str(c.reviewer_coder), model_profile: "" });
  if (str(c.reviewer_model_profile)) candidates.push({ coder: "", model_profile: str(c.reviewer_model_profile) });
  for (const coder of CODERS) if (found.includes(coder)) candidates.push({ coder, model_profile: "" });
  candidates.push({ coder: "", model_profile: "" });
  for (const cand of candidates) {
    if (identity(cand.coder, cand.model_profile) !== base) return { ...cand, paired: true };
  }
  return { coder: first ? first.coder : str(c.engineer_coder), model_profile: first ? first.model_profile : "", paired: false };
}

/**
 * Writes down the workers a `lead_spawn` call asks for. The service starts them. Refused while
 * the plan waits for the owner's confirmation, while the budget pause holds, and after the end.
 */
export function requestSpawn(state, op, args, ctx) {
  if (op.orders.confirm_brief && !op.plan_confirmed) {
    throw new Error(
      "workers are blocked until the owner clicks Confirm Plan on the Lead page (Standing Order confirm_brief). " +
        "Propose the plan with lead_plan, tell the owner what you propose, and wait: no tool can confirm it.",
    );
  }
  if (held(op)) throw new Error("the operation is paused: its budget is spent. Only the owner can raise the budget or end it, on the Lead page.");
  if (op.phase === "briefing") op.phase = "active";
  const brief = str(args.brief);
  if (!brief) throw new Error("a worker needs a brief");
  const kind = KINDS.includes(str(args.kind)) ? str(args.kind) : "engineer";
  const formation = FORMATIONS.includes(str(args.formation)) ? str(args.formation) : op.orders.formation;
  const count = formation === "race" && kind === "engineer" ? Math.min(LIMITS.raceMax, Math.max(1, Math.floor(num(args.count, 2)))) : 1;
  if (op.children.length + count > LIMITS.children) throw new Error("an operation has at most " + LIMITS.children + " workers");
  let after = 0;
  if (formation === "relay" && kind === "engineer") {
    const prev = args.after != null && args.after !== "" ? childOf(op, args.after) : op.children.filter((ch) => ch.kind === "engineer").pop();
    if (args.after != null && args.after !== "" && !prev) throw new Error("no worker " + args.after + " to follow");
    after = prev ? prev.n : 0;
  }
  const made = [];
  for (let i = 0; i < count; i++) {
    const backend = pickBackend(op, kind, args, ctx.config);
    const n = op.children.reduce((max, ch) => Math.max(max, ch.n), 0) + 1;
    const child = {
      n,
      kind,
      formation,
      area: clip(str(args.area), 80),
      title: clip(str(args.title) || firstLine(brief), 80),
      brief: clip(brief, LIMITS.briefChars),
      task: clip(brief, 20000),
      coder: backend.coder,
      model_profile: backend.model_profile,
      role: str(args.role),
      paired: backend.paired,
      after,
      race: count > 1 ? i + 1 : 0,
      state: "queued",
      session_id: "",
      topic_id: "",
      hook_session: "",
      workspace_dir: "",
      cost_usd: 0,
      created_at: ctx.now,
    };
    op.children.push(child);
    made.push(child);
  }
  return made;
}

/** What the worker is told after its brief: where it stands and the Standing Orders that bind it. */
export function taskFor(op, child) {
  const lines = [
    child.task || child.brief,
    "",
    "---",
    "[Lead operation " + op.id + " · " + op.title + " · you are worker #" + child.n + " (" + child.kind + ")" + (child.area ? " · area: " + child.area : "") + "]",
    "A Lead conversation coordinates this work and cannot change files: the change is yours to make.",
  ];
  if (child.area) lines.push("Stay inside your area (" + child.area + "); other workers hold the other areas.");
  if (child.race) lines.push("Other workers have the same brief in worktrees of their own; the best result is kept.");
  if (child.after) lines.push("You continue where worker #" + child.after + " stopped, in the same folder: read its last commits first.");
  if (child.kind === "reviewer") lines.push("You review: read the work, run the checks, and report findings with file and line. Change nothing unless the brief says so.");
  lines.push("Standing Orders: commit your work on your own branch; never push to main or to the base branch; never force-push.");
  lines.push("When you stop, end with a short report: what changed, the checks you ran and their result, and the commit SHA. If you are blocked, ask: the owner answers, the Lead cannot.");
  return lines.join("\n");
}

/** The `host.topics.create` request of a queued worker; null while it must wait. */
export function spawnRequest(op, child) {
  if (child.state !== "queued" || child.session_id) return null;
  if (!live(op) || held(op)) return null;
  const req = {
    title: clip("#" + child.n + " " + child.kind + (child.area ? " · " + child.area : "") + " — " + child.title, 120),
    task: taskFor(op, child),
    worktree: op.orders.worktrees ? "new" : "inherit",
  };
  if (op.workspace_dir) req.workspace = op.workspace_dir;
  if (child.after) {
    // A relay hands the folder on: the next worker starts when the one before it is done.
    const prev = op.children.find((ch) => ch.n === child.after);
    if (prev && prev.state !== "done" && prev.state !== "gone" && prev.state !== "error") return null;
    if (prev && prev.workspace_dir) {
      req.workspace = prev.workspace_dir;
      req.worktree = "inherit";
    }
  }
  if (child.coder) req.coder = child.coder;
  else if (child.model_profile) req.model_profile = child.model_profile;
  if (child.role) req.role = child.role;
  if (op.lead_key) req.origin_session = op.lead_key;
  return req;
}

// ---------------------------------------------------------------------------------------------
// Reports: what stopped, told to the Lead once per window

/** A report within the limit: its head and its tail, with what was cut said in between. */
export function clipDigest(text, max = LIMITS.digestChars) {
  const s = String(text);
  if (s.length <= max) return s;
  const mark = "\n… [" + (s.length - max) + "+ characters cut] …\n";
  const room = Math.max(0, max - mark.length);
  const head = Math.ceil((room * 2) / 3);
  return s.slice(0, head) + mark + s.slice(s.length - (room - head));
}

/** What tells one stop of a worker from the next. Empty while it runs. */
export function settleSig(child) {
  if (child.state === "waiting") return "waiting|" + (child.waiting_kind || "") + "|" + (child.ask_summary || "");
  if (child.state === "done" || child.state === "error") return child.state + "|" + (child.settled_at || "");
  return "";
}

/** A TurnEnd of a worker, kept until the report that tells it is delivered. */
export function recordSettlement(state, input, now) {
  const found = findChild(state, input.session_id);
  if (!found) return false;
  const outcome = input.outcome === "cancelled" ? "error" : str(input.outcome) || "done";
  state.pending_settlements.push({
    session_id: found.child.session_id,
    outcome,
    waiting_kind: str(input.waiting_kind),
    ask_summary: clip(str(input.ask_summary), 600),
    error: clip(input.outcome === "cancelled" ? "stopped" : str(input.error), 400),
    reply: clip(firstLine(input.last_assistant_message), 300),
    at: now,
  });
  if (state.pending_settlements.length > LIMITS.pending) {
    state.pending_settlements.splice(0, state.pending_settlements.length - LIMITS.pending);
  }
  return true;
}

/**
 * The stops of an operation's workers that the Lead has not been told, and since when the oldest
 * waits. `events` are the TurnEnd records; a worker whose stop only the status shows counts too.
 */
export function pendingReport(op, events, now) {
  const items = [];
  let oldest = Infinity;
  for (const child of op.children) {
    if (!child.session_id) continue;
    const mine = events.filter((ev) => ev.session_id === child.session_id && ev.at > (child.reported_at || 0));
    // A worker that runs again has outlived the stop an older record told.
    const fresh = mine.filter((ev) => !(child.state === "running" && now - ev.at > 3000));
    const last = fresh[fresh.length - 1];
    const sig = settleSig(child);
    const unreported = sig && sig !== child.reported_sig;
    if (!last && !unreported) continue;
    const since = Math.min(fresh.length ? fresh[0].at : Infinity, unreported && child.pending_since ? child.pending_since : Infinity);
    if (since === Infinity) continue;
    oldest = Math.min(oldest, since);
    items.push({ child, event: last || null, since, sig });
  }
  // The window is counted from the first stop; notes ride along, and go alone when nothing stopped.
  if (!items.length) for (const n of op.notes) oldest = Math.min(oldest, n.at);
  return { items, notes: op.notes.slice(), oldest, due: oldest !== Infinity && now - oldest >= LIMITS.coalesceMs };
}

/** Whether the oldest pending stop has waited the whole window. */
export function coalesceDue(events, now) {
  if (!events.length) return false;
  return now - Math.min(...events.map((ev) => ev.at)) >= LIMITS.coalesceMs;
}

function who(child) {
  const backend = child.coder || child.model_profile;
  const bits = [backend, child.area].filter(Boolean).join(" · ");
  return "#" + child.n + " " + child.kind + (bits ? " (" + bits + ")" : "");
}

/** The one report of everything pending, within the limit. */
export function buildDigest(op, report) {
  const lines = ["[Lead report · " + op.title + (report.items.length ? " · " + report.items.length + " worker" + (report.items.length === 1 ? "" : "s") + " stopped" : "") + "]"];
  for (const { child, event } of report.items) {
    const state = child.state === "running" && event ? event.outcome : child.state || (event && event.outcome) || "done";
    if (state === "waiting") {
      const kind = child.waiting_kind || (event && event.waiting_kind) || "question";
      lines.push(who(child) + " WAITING (" + kind + "): " + clip(child.ask_summary || (event && event.ask_summary) || "it asks the owner something", 400) + " — only the owner can answer; it is on the Needs you list.");
    } else if (state === "error") {
      lines.push(who(child) + " ERROR: " + clip((event && event.error) || firstLine(child.last_reply) || "the turn failed", 400));
    } else {
      lines.push(who(child) + " DONE: " + clip(firstLine(child.last_reply) || (event && event.reply) || "(no reply text)", 400));
    }
  }
  for (const n of report.notes) lines.push("Note: " + n.text);
  if (report.items.length) lines.push("These are references, not transcripts: lead_read { child: \"#n\" } gives a bounded excerpt, lead_status the whole board.");
  return clipDigest(lines.join("\n"));
}

/** After a delivered report: its workers are told, its notes are gone. */
export function markReported(state, op, report, now) {
  for (const item of report.items) {
    const child = op.children.find((c) => c.n === item.child.n);
    if (!child) continue;
    child.reported_sig = item.sig || child.reported_sig || "";
    child.reported_at = now;
    child.pending_since = 0;
    state.pending_settlements = state.pending_settlements.filter((ev) => !(ev.session_id === child.session_id && ev.at <= now));
  }
  const told = report.notes.length ? Math.max(...report.notes.map((n) => n.at)) : 0;
  op.notes = op.notes.filter((n) => n.at > told);
}

// ---------------------------------------------------------------------------------------------
// The budget

/** The cost of the given sessions, in USD. A session without usage costs nothing. */
export function sumCost(statuses, sessions) {
  let total = 0;
  for (const id of sessions) {
    const st = statuses && statuses[id];
    const cost = st && st.usage ? Number(st.usage.cost_usd) : 0;
    if (isFinite(cost) && cost > 0) total += cost;
  }
  return total;
}

/** A budget of 0 is no limit. */
export function budgetExceeded(spend, budget) {
  return num(budget, 0) > 0 && num(spend, 0) > num(budget, 0);
}

/**
 * The breaker, for one check: the spend of the Lead and its workers against the budget. It trips
 * once per crossing: a paused operation is not tripped again.
 */
export function budgetCheck(op, statuses) {
  const sessions = op.children.map((c) => c.session_id).filter(Boolean);
  if (op.lead_key) sessions.push(op.lead_key);
  const spend = sumCost(statuses, sessions);
  const trip = !op.paused && live(op) && budgetExceeded(spend, op.orders.budget_usd);
  const stop = trip ? op.children.filter((c) => c.session_id && c.state === "running").map((c) => c.n) : [];
  return { spend, trip, stop };
}

/** The owner's click on Raise budget. */
export function raiseBudget(state, op, amount, ctx) {
  const add = num(amount, 0);
  if (!(add > 0)) throw new Error("the amount to add must be above 0");
  op.orders.budget_usd = Math.round((num(op.orders.budget_usd, 0) + add) * 100) / 100;
  if (op.paused) {
    // Workers an earlier pause stopped and that were not told to go on yet are still owed it.
    const stopped = (op.budget_decision && op.budget_decision.stopped) || [];
    op.resume_pending = (op.resume_pending || []).filter((n) => !stopped.includes(n)).concat(stopped);
    note(op, "The owner raised the budget to " + money(op.orders.budget_usd) + ": the operation goes on.", ctx.now);
  }
  op.paused = false;
  op.budget_decision = null;
  return op;
}

// ---------------------------------------------------------------------------------------------
// CI auto-fix

/**
 * What to do about a worker's pull request checks. hooks/lead_helper.py writes what `gh pr checks`
 * and `git rev-parse HEAD` said (`ci.failure`, `ci.head_sha`, `ci.head_at`); the service sends
 * and counts.
 *
 * - "send": a fresh failure this worker has not been sent, and fewer than three sent so far.
 * - "escalate": the worker stopped after a failure was sent without making a new commit, or a
 *   failure remains after three were sent. It goes to the owner (Needs you) and nothing more is sent.
 * - "progress": the worker made a new commit after the last one sent; its checks decide what next.
 *
 * Nothing while the budget pause holds, and nothing for a worker the pause stopped until it was
 * told to go on: the breaker's stop is not the worker giving up.
 */
export function ciStep(op, child, now) {
  const ci = child.ci;
  if (!ci || !op.orders.fix_ci || ci.escalated || !live(op)) return null;
  if (held(op) || (op.resume_pending || []).includes(child.n)) return null;
  if (ci.awaiting) {
    const stopped = child.state === "done" || child.state === "error";
    const settled = ms(child.settled_at);
    if (!stopped || settled <= (ci.sent_at || 0)) return null;
    if (ci.head_sha && (ci.head_at || 0) >= settled - 2000) {
      return ci.head_sha === ci.sha_at_send ? "escalate" : "progress";
    }
    // Nothing told the commit it stopped at: after two minutes the next check decides.
    return now - settled > 120000 ? "progress" : null;
  }
  if (ci.failure && ci.failure.key && ci.failure.key !== ci.sent_key) {
    return (ci.tries || 0) >= LIMITS.ciTries ? "escalate" : "send";
  }
  return null;
}

export function ciMessage(child, failure, attempt) {
  const text =
    "[Lead CI auto-fix · try " + attempt + " of " + LIMITS.ciTries + "] The checks of your pull request failed" +
    (failure.sha ? " at " + String(failure.sha).slice(0, 12) : "") + ":\n" + clip(failure.summary, 1500) +
    "\n\n--- log tail ---\n" + String(failure.log_tail || "(no log could be read)") +
    "\n\nFix the failure, commit, and push to your pull request's branch (never to main). " +
    "If you stop without a new commit, this goes to the owner instead of back to you.";
  return clipDigest(text, LIMITS.ciMessageChars);
}

// ---------------------------------------------------------------------------------------------
// Needs you: what only the owner can do

export function needsYou(state) {
  const out = [];
  for (const op of liveOps(state)) {
    if (op.budget_decision) {
      out.push({ op: op.id, kind: "budget", summary: "Spent " + money(op.budget_decision.spend) + " of a " + money(op.budget_decision.budget) + " budget: workers are stopped. Raise the budget or end the operation.", at: op.budget_decision.at });
    }
    if (op.phase === "briefing" && op.orders.confirm_brief && !op.plan_confirmed && op.proposal) {
      out.push({ op: op.id, kind: "confirm_plan", summary: "A plan of " + (op.proposal.areas || []).length + " area(s) waits for your confirmation.", at: op.proposal.at || op.created_at });
    }
    if (op.debrief_requested && !op.objectives_confirmed) {
      out.push({ op: op.id, kind: "debrief", summary: "The Lead asks for a debrief; its test commands were not confirmed by you, so run it from the page.", at: op.debrief_requested });
    }
    for (const child of op.children) {
      if (child.state === "waiting" && child.session_id) {
        out.push({ op: op.id, n: child.n, session_id: child.session_id, kind: child.waiting_kind || "question", summary: clip(child.ask_summary || "Worker #" + child.n + " waits for your answer.", 600), at: child.pending_since || child.created_at });
      }
      if (child.ci && child.ci.escalated) {
        out.push({ op: op.id, n: child.n, session_id: child.session_id, kind: "ci_failed", summary: clip("CI still fails for worker #" + child.n + " after " + (child.ci.tries || 0) + " auto-fix tries: " + (child.ci.escalated_reason || ""), 600), at: child.ci.escalated_at || 0 });
      }
    }
  }
  return out;
}

// ---------------------------------------------------------------------------------------------
// The board, for lead_status

export function board(state, op) {
  const spend = num(op.spend_usd, 0);
  return {
    op: op.id,
    title: op.title,
    phase: op.phase,
    paused: !!op.paused,
    workspace_dir: op.workspace_dir,
    lead_session: op.lead_key || "(unknown: call lead_start with `session`)",
    standing_orders: op.orders,
    plan_confirmed: !!op.plan_confirmed,
    plan: op.proposal ? { source: op.proposal.source, formation: op.proposal.formation, areas: (op.proposal.areas || []).map((a) => ({ name: a.name, objective: a.objective || null, churn_files: a.churn_files, overlaps: a.overlaps })) } : null,
    spend_usd: Math.round(spend * 10000) / 10000,
    budget_usd: op.orders.budget_usd,
    workers: op.children.map((c) => ({
      child: "#" + c.n,
      kind: c.kind,
      backend: c.coder ? "coder:" + c.coder : c.model_profile ? "profile:" + c.model_profile : "agent engine",
      paired: c.kind === "reviewer" ? c.paired : undefined,
      area: c.area || undefined,
      state: c.state,
      session_id: c.session_id || undefined,
      workspace_dir: c.workspace_dir || undefined,
      waiting: c.state === "waiting" ? { kind: c.waiting_kind || "question", ask: c.ask_summary || "" } : undefined,
      last_reply: c.last_reply ? clip(firstLine(c.last_reply), 200) : undefined,
      cost_usd: c.cost_usd || 0,
      error: c.error || undefined,
      ci: c.ci ? { status: c.ci.escalated ? "ci_failed" : c.ci.status || "", tries: c.ci.tries || 0, of: LIMITS.ciTries, head_sha: c.ci.head_sha || "" } : undefined,
      debrief: c.debrief ? { ok: c.debrief.ok, at: c.debrief.at } : undefined,
    })),
    needs_you: needsYou(state).filter((n) => n.op === op.id),
    objectives: op.objectives,
    debrief: op.debrief || null,
    service_error: (state.service && state.service.error) || undefined,
  };
}

// ---------------------------------------------------------------------------------------------
// Requests of the tools, answered by the service

/** Writes down a request and returns its id. */
export function addRequest(state, host, req, now) {
  const id = "r" + host.crypto.randomHex(6);
  state.requests[id] = { ...req, at: now };
  return id;
}

/** Waits for the service's answer to a request, then takes it out of the state. */
export async function awaitReply(host, id, waitMs) {
  const deadline = Date.now() + waitMs;
  for (;;) {
    const state = shape(await host.canvas.readState());
    if (state.replies[id]) {
      const reply = state.replies[id];
      await mutate(host, (s) => {
        delete s.replies[id];
        delete s.requests[id];
      });
      return reply;
    }
    if (Date.now() >= deadline) return null;
    await host.sleep(250);
  }
}

function excerpt(messages) {
  const out = [];
  let room = LIMITS.readChars;
  for (let i = messages.length - 1; i >= 0 && room > 0; i--) {
    const m = messages[i] || {};
    const text = clipDigest(String(m.text || ""), Math.min(LIMITS.readMessageChars, room));
    room -= text.length;
    out.unshift({ role: m.role, text, created_at: m.created_at });
  }
  return out;
}

// ---------------------------------------------------------------------------------------------
// The service's round

function applyStatus(op, statuses, now) {
  for (const child of op.children) {
    if (!child.session_id) continue;
    const st = statuses[child.session_id];
    if (!st) continue;
    if (!st.exists) {
      child.state = "gone";
      continue;
    }
    child.state = st.state || "idle";
    child.waiting_kind = child.state === "waiting" ? st.waiting_kind || "" : "";
    child.ask_summary = child.state === "waiting" ? clip(st.ask_summary || "", 600) : "";
    child.last_reply = clip(st.last_reply || "", 400);
    child.settled_at = st.settled_at || "";
    if (st.workspace_dir) child.workspace_dir = st.workspace_dir;
    if (st.coder && !child.coder) child.coder = st.coder;
    const cost = st.usage ? Number(st.usage.cost_usd) : 0;
    if (isFinite(cost) && cost > 0) child.cost_usd = Math.round(cost * 10000) / 10000;
    const sig = settleSig(child);
    if (sig && sig !== child.reported_sig) {
      if (child.pending_sig !== sig) {
        child.pending_sig = sig;
        child.pending_since = now;
      }
    } else {
      child.pending_sig = "";
      child.pending_since = 0;
    }
  }
}

/** Per host: the changes of the last round that are applied once more in the next. */
const carried = new WeakMap();

/**
 * One round of the service. Every call to the runtime is made on what was read at the start;
 * what the round learned is then applied to the state as it is at the end, so what a tool, a
 * hook or the page wrote meanwhile is kept.
 */
export async function tick(host, now = Date.now()) {
  const state = shape(await host.canvas.readState());
  /** @type {Array<(s: any) => void>} */
  const patches = [];
  /** @type {Array<(s: any) => void>} */
  const keep = [];
  // What the last round learned and must not lose (a started conversation's id, a delivered
  // report, a counted CI try) is applied once more: a no-op unless another writer undid it.
  for (const patch of carried.get(host) || []) {
    patch(state);
    patches.push(patch);
  }
  const apply = (patch, critical) => {
    patch(state);
    patches.push(patch);
    if (critical) keep.push(patch);
  };
  const onOp = (id, fn, critical) => apply((s) => s.ops[id] && fn(s.ops[id], s), critical);
  const onChild = (id, n, fn, critical) => onOp(id, (op, s) => {
    const child = op.children.find((c) => c.n === n);
    if (child) fn(child, op, s);
  }, critical);
  let failure = "";

  for (const opId of state.order.slice()) {
    const op = state.ops[opId];
    try {
      // An ended operation: its workers are stopped, once.
      if (!live(op)) {
        if (op.stop_pending) {
          for (const child of op.children) {
            if (child.session_id && (child.state === "running" || child.state === "waiting")) await host.topics.stop(child.session_id);
          }
          onOp(opId, (o) => {
            o.stop_pending = false;
            for (const c of o.children) if (c.state === "running" || c.state === "waiting" || c.state === "queued") c.state = "stopped";
          });
        }
        continue;
      }

      // Where everything stands, and what it has cost.
      const sessions = op.children.map((c) => c.session_id).filter(Boolean).slice(0, 127);
      if (op.lead_key) sessions.push(op.lead_key);
      const statuses = sessions.length ? (await host.topics.status(sessions)).sessions || {} : {};
      onOp(opId, (o) => applyStatus(o, statuses, now));
      const leadGone = !!op.lead_key && statuses[op.lead_key] && statuses[op.lead_key].exists === false;

      // Workers that wait to be started.
      for (const child of op.children.slice()) {
        const req = spawnRequest(op, child);
        if (!req) continue;
        try {
          const made = await host.topics.create(req);
          onChild(opId, child.n, (c) => {
            if (c.session_id) return;
            c.session_id = made.session_id;
            c.topic_id = made.topic_id;
            c.hook_session = sessionUUID(made.session_id);
            c.workspace_dir = made.workspace_dir || "";
            c.state = "running";
            delete c.task;
          }, true);
        } catch (err) {
          onChild(opId, child.n, (c) => {
            if (c.session_id || c.state !== "queued") return;
            c.state = "error";
            c.error = clip(errorText(err), 300);
            c.settled_at = new Date(now).toISOString();
            delete c.task;
          }, true);
        }
      }

      // The breaker, every thirty seconds.
      if (now - (op.budget_checked_at || 0) >= LIMITS.budgetMs) {
        const check = budgetCheck(op, statuses);
        if (check.trip) {
          for (const n of check.stop) {
            const child = op.children.find((c) => c.n === n);
            if (child) await host.topics.stop(child.session_id);
          }
        }
        onOp(opId, (o) => {
          o.budget_checked_at = now;
          o.spend_usd = Math.round(check.spend * 10000) / 10000;
          o.lead_cost_usd = Math.round(sumCost(statuses, [o.lead_key]) * 10000) / 10000;
          if (check.trip && !o.paused) {
            o.paused = true;
            o.budget_decision = { spend: o.spend_usd, budget: o.orders.budget_usd, stopped: check.stop, at: now };
            note(o, "Budget breaker: " + money(o.spend_usd) + " spent of " + money(o.orders.budget_usd) + ". Running workers were stopped; the owner decides (Raise budget or End).", now);
          }
        });
      }

      // Workers the breaker stopped go on once the owner raised the budget.
      const resumed = new Set();
      for (const n of held(op) ? [] : (op.resume_pending || []).slice()) {
        const child = op.children.find((c) => c.n === n);
        let done = !child || !child.session_id;
        if (!done) {
          const sent = await host.topics.send({ session_id: child.session_id, text: "[Lead] The owner raised the budget. Continue your brief where you stopped.", only_if_idle_ms: LIMITS.idleMs });
          done = !!sent.delivered || sent.reason === "running";
        }
        if (done) {
          resumed.add(n);
          onOp(opId, (o) => {
            o.resume_pending = (o.resume_pending || []).filter((x) => x !== n);
            // A CI fix the breaker cut short starts over from here: the stop before this moment
            // is the breaker's, not the worker's answer to the failure it was sent.
            const c = o.children.find((x) => x.n === n);
            if (c && c.ci && c.ci.awaiting && (c.ci.sent_at || 0) < now) c.ci.sent_at = now;
          });
        }
      }

      // CI failures back to their workers, three at most.
      for (const child of op.children.slice()) {
        // A worker told to go on in this round has its turn first.
        const step = resumed.has(child.n) ? null : ciStep(op, child, now);
        if (step === "send") {
          const failureNow = child.ci.failure;
          const attempt = (child.ci.tries || 0) + 1;
          const sent = await host.topics.send({ session_id: child.session_id, text: ciMessage(child, failureNow, attempt), only_if_idle_ms: LIMITS.idleMs });
          if (sent.delivered) {
            onChild(opId, child.n, (c) => {
              c.ci = c.ci || {};
              if ((c.ci.tries || 0) >= attempt) return;
              c.ci.tries = attempt;
              c.ci.sent_key = failureNow.key;
              c.ci.sent_at = now;
              c.ci.sha_at_send = failureNow.sha || c.ci.head_sha || "";
              c.ci.awaiting = true;
              c.ci.status = "fixing";
              // The log went to the worker; the state keeps the summary.
              if (c.ci.failure && c.ci.failure.key === failureNow.key) c.ci.failure.log_tail = "";
            }, true);
          }
        } else if (step === "escalate") {
          onChild(opId, child.n, (c, o) => {
            if (c.ci.escalated) return;
            const reason = c.ci.awaiting ? "it stopped without a new commit" : "a failure remains after " + LIMITS.ciTries + " tries";
            c.ci.escalated = true;
            c.ci.escalated_at = now;
            c.ci.escalated_reason = reason;
            c.ci.awaiting = false;
            c.ci.status = "ci_failed";
            note(o, "CI auto-fix for #" + c.n + " gave up (" + reason + "): it is on the owner's Needs you list.", now);
          }, true);
        } else if (step === "progress") {
          onChild(opId, child.n, (c) => (c.ci.awaiting = false));
        }
      }

      // A finished debrief is told to the Lead with the next report.
      if (op.debrief && op.debrief.at && !op.debrief.running && op.debrief.at !== op.debrief_told) {
        onOp(opId, (o) => {
          const results = (o.debrief.results || []).map((r) => (r.ok ? "PASS " : "FAIL ") + r.cmd + " (in " + r.dir + ")").join("; ");
          const where = o.debrief.target ? "Objectives in worker #" + o.debrief.target + "'s worktree: " + (o.debrief.ok ? "all pass." : "not all pass.") : "Debrief: " + (o.debrief.ok ? "every objective passes — the operation is won." : "not won.");
          note(o, where + " " + results, now);
          o.debrief_told = o.debrief.at;
        });
      }

      // One report of everything that stopped in the window.
      const events = state.pending_settlements;
      const report = pendingReport(op, events, now);
      if (report.due && held(op)) {
        // The Lead's turn costs too: the report waits for the owner's decision.
        onOp(opId, (o) => (o.digest_held = "paused"));
      } else if (report.due) {
        if (leadGone) {
          onOp(opId, (o, s) => {
            if (o.dropped_at === now) return;
            markReported(s, o, report, now);
            o.dropped_at = now;
            o.dropped_digests = (o.dropped_digests || 0) + 1;
          }, true);
        } else if (op.lead_key) {
          const text = buildDigest(op, report);
          const sent = await host.topics.send({ session_id: op.lead_key, text, only_if_idle_ms: LIMITS.idleMs });
          onOp(opId, (o, s) => {
            if (sent.delivered) {
              if (o.last_digest && o.last_digest.at === now) return;
              markReported(s, o, report, now);
              o.digests = (o.digests || 0) + 1;
              o.last_digest = { at: now, text };
              delete o.digest_held;
            } else {
              o.digest_held = sent.reason || "busy";
            }
          }, !!sent.delivered);
        } else {
          onOp(opId, (o) => (o.digest_held = "no lead session"));
        }
      }
    } catch (err) {
      failure = errorText(err);
    }
  }

  // What the tools asked for.
  for (const id of Object.keys(state.requests)) {
    const req = state.requests[id];
    if (state.replies[id]) continue;
    if (now - (req.at || 0) > LIMITS.requestTtlMs) {
      apply((s) => delete s.requests[id]);
      continue;
    }
    let reply;
    try {
      if (req.type === "read") {
        const got = await host.topics.read({ session_id: req.session_id, limit: Math.min(LIMITS.readMax, Math.max(1, num(req.limit, LIMITS.readDefault))) });
        reply = { ok: true, messages: excerpt(got.messages || []) };
      } else if (req.type === "stop") {
        const got = await host.topics.stop(req.session_id);
        reply = { ok: true, stopped: !!got.stopped };
      } else {
        reply = { ok: false, error: "unknown request" };
      }
    } catch (err) {
      reply = { ok: false, error: clip(errorText(err), 300) };
    }
    apply((s) => {
      delete s.requests[id];
      s.replies[id] = { ...reply, at: now };
    });
  }
  for (const id of Object.keys(state.replies)) {
    if (now - (state.replies[id].at || 0) > LIMITS.requestTtlMs) apply((s) => delete s.replies[id]);
  }

  apply((s) => {
    s.needs_you = needsYou(s);
    if ((s.service.error || "") !== failure) s.service.error = failure;
  });

  const freshRaw = await host.canvas.readState();
  const before = JSON.stringify(freshRaw);
  const fresh = shape(freshRaw);
  for (const patch of patches) patch(fresh);
  if (JSON.stringify(fresh) !== before) await host.canvas.writeState(fresh);
  carried.set(host, keep);
  return fresh;
}
