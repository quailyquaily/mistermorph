// @ts-check
// Rearview: a zero-privacy diagnostic ledger. Every turn and every sub-agent run leaves one line,
//
//   2026-12-28T01:05Z  rv_a1b2c3d4  turn>read>bash!  !
//
// made only of words from the closed vocabulary below, a mark per word, a random id and a time to
// the minute. Nothing else of an event is read into anything that is kept: no prompt, reply, path,
// tool input or output, error text, role name, user or contact id.
//
// Where things are kept (the runtime gives a module no file access, only these two stores):
// - host.storage (js_hooks_state.json): the chains still open, and the last few closed entries.
// - host.canvas (state.json): the ledger, which the page and the page's actions read.
// There is no network call anywhere in this file.

/** @typedef {import("../../assets/schema/morph-plugin-hooks").Host} Host */
/** @typedef {import("../../assets/schema/morph-plugin-hooks").HookInput} HookInput */
/** @typedef {import("../../assets/schema/morph-plugin-hooks").CanvasActionInput} CanvasActionInput */

// ---- Vocabulary -------------------------------------------------------------------------------

/** The only words a chain can hold. */
const WAYPOINTS = Object.freeze([
  "turn", "agent", "coder", "provider", "reference",
  "bash", "powershell", "read", "edit", "write", "glob", "grep", "task", "skill",
  "websearch", "webfetch", "url_fetch", "codemode", "image", "todo", "contacts", "job",
  "mcp", "plugin_tool", "tool",
]);
const WAYPOINT_SET = new Set(WAYPOINTS);

/** Tool names (lower case), under both the names hooks are given and the tools' own. */
const TOOL_WAYPOINTS = new Map([
  ["bash", "bash"],
  ["powershell", "powershell"],
  ["read", "read"], ["read_file", "read"],
  ["edit", "edit"], ["edit_file", "edit"], ["multiedit", "edit"], ["notebookedit", "edit"],
  ["write", "write"], ["write_file", "write"],
  ["glob", "glob"],
  ["grep", "grep"],
  ["task", "task"], ["spawn", "task"],
  ["skill", "skill"],
  ["websearch", "websearch"], ["web_search", "websearch"],
  ["webfetch", "webfetch"], ["web_fetch", "webfetch"],
  ["url_fetch", "url_fetch"],
  ["codemode", "codemode"], ["code_mode", "codemode"],
  ["image", "image"],
  ["todo", "todo"], ["todowrite", "todo"], ["todoread", "todo"],
  ["contacts", "contacts"],
  ["job", "job"],
  // Built-in tools with no word of their own.
  ["plan_create", "tool"], ["channel_post", "tool"], ["agent_send", "tool"],
  ["message_react", "tool"], ["send_file", "tool"], ["send_photo", "tool"],
  ["send_voice", "tool"], ["tool_search", "tool"], ["workspace_use", "tool"],
  ["workspace_list", "tool"], ["memory_search", "tool"], ["memory_save", "tool"],
  ["memory_forget", "tool"],
]);

/** Families: any name with the prefix is the family's word, whatever follows. */
const TOOL_FAMILIES = Object.freeze([
  ["mcp_", "mcp"],
  ["plugin_", "plugin_tool"],
  ["skill_", "skill"],
  ["image_", "image"],
  ["todo_", "todo"],
  ["contacts_", "contacts"],
  ["job_", "job"],
]);

/**
 * The word for a tool name, or null: a name that is not known is dropped, never kept.
 * @param {unknown} name
 * @returns {string | null}
 */
export function mapWaypoint(name) {
  if (typeof name !== "string" || name.length === 0 || name.length > 128) return null;
  const key = name.toLowerCase();
  const exact = TOOL_WAYPOINTS.get(key);
  if (exact !== undefined) return exact;
  for (const [prefix, word] of TOOL_FAMILIES) {
    if (key.length > prefix.length && key.startsWith(prefix)) return word;
  }
  return null;
}

// ---- Marks ------------------------------------------------------------------------------------

const PENDING = -1; // seen, no result yet: becomes "?" when the chain closes
const OK = 0;
const UNSURE = 1;
const FAIL = 2;
const MARKS = Object.freeze(["\u2713", "?", "!"]);
const MARK_NAMES = Object.freeze(["ok", "unconfirmed", "failed"]);

const STALE_MS = 60 * 60 * 1000;
const MAX_WAYPOINTS = WAYPOINTS.length;
const MAX_OPEN = 256;
const MAX_RECENT = 16;
const CAP_DEFAULT = 10000;
const CAP_MIN = 100;
const CAP_MAX = 10000;
/** state.json may hold 1 MiB; the ledger stays under this. */
const STATE_BUDGET = 1000000;

const ROW_RE = /^\d{4}-\d\d-\d\dT\d\d:\d\dZ  rv_[0-9a-f]{8}  [a-z_]+[?!]?(?:>[a-z_]+[?!]?){0,24}  [\u2713?!]$/;
const ID_RE = /^rv_[0-9a-f]{8}$/;
const SESSION_RE = /^console:[A-Za-z0-9_.-]{1,96}$/;

/**
 * A chain: {i: id, s: start in ms (never leaves the open store), w: [[word, rank, in flight]],
 * x: a Console session to open, when the event named one}.
 * @param {string} id @param {string} root @param {number} now @param {string} [session]
 */
export function newChain(id, root, now, session) {
  const chain = { i: id, s: now, w: [[WAYPOINT_SET.has(root) ? root : "turn", PENDING, 0]] };
  if (session) chain.x = session;
  return chain;
}

/**
 * Visits a word of the chain with a mark. A word already there only gets worse: a mark never
 * improves. Returns whether the chain changed.
 * @param {{w: any[]}} chain @param {string | null} word @param {number} rank
 */
export function visitChain(chain, word, rank) {
  if (!word || !WAYPOINT_SET.has(word)) return false;
  for (const step of chain.w) {
    if (step[0] === word) {
      if (rank > step[1]) {
        step[1] = rank;
        return true;
      }
      return false;
    }
  }
  if (chain.w.length >= MAX_WAYPOINTS) return false;
  chain.w.push([word, rank, 0]);
  return true;
}

/** A call of the word began (delta 1) or ended (delta -1). */
function flight(chain, word, delta) {
  for (const step of chain.w) {
    if (step[0] === word) {
      step[2] = Math.max(0, (Number(step[2]) || 0) + delta);
      return;
    }
  }
}

/**
 * Settles a chain as it closes. how: "done", "error", "waiting", "cancelled" or "stale".
 * @param {{w: any[]}} chain @param {string} how
 */
export function settleChain(chain, how) {
  const root = chain.w[0];
  if (how === "error") {
    visitChain(chain, "provider", FAIL);
    if (root[1] < OK) root[1] = OK;
  } else if (how === "done") {
    // A run that used nothing has nothing confirmed.
    if (root[1] < OK) root[1] = chain.w.length > 1 ? OK : UNSURE;
  } else if (root[1] < UNSURE) {
    root[1] = UNSURE;
  }
  for (const step of chain.w) {
    // No result came, or a call was still in flight: unconfirmed.
    if (step[1] < UNSURE && (step[1] === PENDING || step[2] > 0)) step[1] = UNSURE;
  }
}

/** "turn>read>bash!" */
export function chainText(chain) {
  return chain.w.map((step) => step[0] + (step[1] === FAIL ? "!" : step[1] === OK ? "" : "?")).join(">");
}

/** The worst mark of a chain. */
export function chainMark(chain) {
  let worst = OK;
  for (const step of chain.w) {
    // A word with no result yet counts as unconfirmed.
    const rank = step[1] === FAIL ? FAIL : step[1] === OK ? OK : UNSURE;
    if (rank > worst) worst = rank;
  }
  return MARKS[worst];
}

/** "2026-12-28T01:05Z": to the minute, UTC. */
export function formatMinute(ms) {
  return new Date(ms).toISOString().slice(0, 16) + "Z";
}

/**
 * The ledger entry of a closed chain: {i, t, c, m} and x.session when there is one.
 * @param {any} chain @param {number} now
 */
export function entryOf(chain, now) {
  const entry = { i: chain.i, t: formatMinute(now), c: chainText(chain), m: chainMark(chain) };
  if (typeof chain.x === "string" && SESSION_RE.test(chain.x)) entry.x = { session: chain.x };
  return entry;
}

/** The public line of an entry: its four columns and nothing else. */
export function rowOf(entry) {
  return entry.t + "  " + entry.i + "  " + entry.c + "  " + entry.m;
}

// ---- The open store (host.storage) ------------------------------------------------------------

const STORE_KEY = "rearview";

function isObject(v) {
  return v !== null && typeof v === "object" && !Array.isArray(v);
}

/** Reads what the store holds, keeping only what is in the shapes above. */
export function readStore(raw) {
  const store = { v: 1, salt: "", open: Object.create(null), recent: [] };
  if (!isObject(raw)) return store;
  if (typeof raw.salt === "string" && /^[0-9a-f]{8,64}$/.test(raw.salt)) store.salt = raw.salt;
  if (isObject(raw.open)) {
    for (const key of Object.keys(raw.open)) {
      const c = raw.open[key];
      if (!/^[ma]_[A-Za-z0-9_-]{8,64}$/.test(key) || !isObject(c)) continue;
      if (typeof c.i !== "string" || !ID_RE.test(c.i) || !Number.isFinite(c.s) || !Array.isArray(c.w)) continue;
      const steps = [];
      for (const step of c.w) {
        if (!Array.isArray(step) || !WAYPOINT_SET.has(step[0]) || steps.length >= MAX_WAYPOINTS) continue;
        const rank = Number(step[1]);
        steps.push([step[0], rank >= PENDING && rank <= FAIL ? Math.trunc(rank) : UNSURE, Math.max(0, Math.trunc(Number(step[2]) || 0))]);
      }
      if (steps.length === 0) continue;
      const chain = { i: c.i, s: c.s, w: steps };
      if (typeof c.x === "string" && SESSION_RE.test(c.x)) chain.x = c.x;
      store.open[key] = chain;
    }
  }
  if (Array.isArray(raw.recent)) {
    for (const item of raw.recent) {
      if (!isObject(item) || !Number.isFinite(item.at) || !isObject(item.e)) continue;
      const e = item.e;
      if (typeof e.i !== "string" || typeof e.t !== "string" || typeof e.c !== "string" || typeof e.m !== "string") continue;
      const entry = { i: e.i, t: e.t, c: e.c, m: e.m };
      if (!ROW_RE.test(rowOf(entry))) continue;
      if (isObject(e.x) && typeof e.x.session === "string" && SESSION_RE.test(e.x.session)) entry.x = { session: e.x.session };
      store.recent.push({ at: item.at, s: Number.isFinite(item.s) ? item.s : item.at, e: entry });
    }
    store.recent = store.recent.slice(-MAX_RECENT);
  }
  return store;
}

/**
 * Closes every chain open for more than an hour, with "?" (a "!" it has stays). Returns the
 * closed records.
 * @param {ReturnType<typeof readStore>} store @param {number} now
 */
export function sweepStale(store, now) {
  const closed = [];
  for (const key of Object.keys(store.open)) {
    const chain = store.open[key];
    if (now - chain.s > STALE_MS || chain.s > now + STALE_MS) closed.push(closeChain(store, key, "stale", now));
  }
  // Too many open at once: the oldest go the same way.
  const keys = Object.keys(store.open);
  if (keys.length > MAX_OPEN) {
    keys.sort((a, b) => store.open[a].s - store.open[b].s);
    for (const key of keys.slice(0, keys.length - MAX_OPEN)) closed.push(closeChain(store, key, "stale", now));
  }
  return closed;
}

function closeChain(store, key, how, now) {
  const chain = store.open[key];
  delete store.open[key];
  settleChain(chain, how);
  const record = { at: now, s: chain.s, e: entryOf(chain, now) };
  store.recent.push(record);
  if (store.recent.length > MAX_RECENT) store.recent = store.recent.slice(-MAX_RECENT);
  return record;
}

// ---- The ledger (host.canvas) -----------------------------------------------------------------

/**
 * The ledger as state.json holds it: rows are the public lines, oldest first; sx[n] is the index
 * in sessions of row n's Console session (0: none).
 */
export function readLedger(raw) {
  const state = { v: 1, rows: [], sx: [], sessions: [""], cap: CAP_DEFAULT, cleared_at: 0 };
  if (!isObject(raw)) return state;
  if (Array.isArray(raw.rows)) state.rows = raw.rows.filter((r) => typeof r === "string");
  if (Array.isArray(raw.sessions)) {
    const table = raw.sessions.filter((s, n) => n > 0 && typeof s === "string" && SESSION_RE.test(s));
    if (table.length === raw.sessions.length - 1) state.sessions = [""].concat(table);
  }
  if (Array.isArray(raw.sx) && raw.sx.length === state.rows.length && raw.rows.length === state.rows.length) {
    state.sx = raw.sx.map((n) => (Number.isInteger(n) && n > 0 && n < state.sessions.length ? n : 0));
  } else {
    state.sx = state.rows.map(() => 0);
  }
  if (Number.isFinite(raw.cleared_at) && raw.cleared_at > 0) state.cleared_at = raw.cleared_at;
  if (isObject(raw.ack) && Number.isInteger(raw.ack.count) && raw.ack.count > 0 && typeof raw.ack.at === "string") {
    state.ack = { count: raw.ack.count, at: raw.ack.at.slice(0, 17), total: Math.max(0, Math.trunc(Number(raw.ack.total) || 0)) };
  }
  if (isObject(raw.view)) {
    const view = cleanView(raw.view);
    if (view) state.view = view;
  }
  if (isObject(raw.frozen) && typeof raw.frozen.text === "string" && typeof raw.frozen.name === "string") {
    state.frozen = {
      name: raw.frozen.name.slice(0, 40),
      at: String(raw.frozen.at || "").slice(0, 17),
      count: Math.max(0, Math.trunc(Number(raw.frozen.count) || 0)),
      total: Math.max(0, Math.trunc(Number(raw.frozen.total) || 0)),
      partial: raw.frozen.partial === true,
      text: raw.frozen.text,
    };
  }
  return state;
}

/** A filter of the page: a mark, a word of the vocabulary, both or neither. Else null. */
function cleanView(args) {
  const view = {};
  const mark = typeof args.mark === "string" ? args.mark : "";
  const at = MARK_NAMES.indexOf(mark) >= 0 ? MARK_NAMES.indexOf(mark) : MARKS.indexOf(mark);
  if (at >= 0) view.mark = MARKS[at];
  if (typeof args.waypoint === "string" && WAYPOINT_SET.has(args.waypoint)) view.waypoint = args.waypoint;
  return view.mark || view.waypoint ? view : null;
}

/** Whether a public line passes a filter. */
export function rowMatches(row, view) {
  if (!view) return true;
  const cols = row.split("  ");
  if (cols.length !== 4) return false;
  if (view.mark && cols[3] !== view.mark) return false;
  if (view.waypoint) {
    const words = cols[2].split(">").map((w) => w.replace(/[?!]$/, ""));
    if (words.indexOf(view.waypoint) < 0) return false;
  }
  return true;
}

function utf8Length(text) {
  // Everything kept is ASCII but the check mark, three bytes in UTF-8.
  return text.length + 2 * (text.split(MARKS[OK]).length - 1);
}

function ledgerCap(host) {
  const n = Number(host && host.config ? host.config.ledger_cap : NaN);
  if (!Number.isFinite(n)) return CAP_DEFAULT;
  return Math.min(CAP_MAX, Math.max(CAP_MIN, Math.trunc(n)));
}

function dropOldest(state, count) {
  if (count <= 0) return;
  state.rows = state.rows.slice(count);
  state.sx = state.sx.slice(count);
}

function compactSessions(state) {
  const used = new Map();
  const table = [""];
  state.sx = state.sx.map((n) => {
    if (!n) return 0;
    let at = used.get(n);
    if (at === undefined) {
      at = table.length;
      table.push(state.sessions[n]);
      used.set(n, at);
    }
    return at;
  });
  state.sessions = table;
}

/**
 * Makes the ledger ready to write as state.json: within its entry cap and the byte budget, with
 * the counts the page shows. The oldest entries go first; a frozen text goes before any entry
 * does. Returns the size it will have, in bytes.
 */
export function fitLedger(state, cap, budget) {
  const limit = budget || STATE_BUDGET;
  state.cap = cap;
  dropOldest(state, state.rows.length - cap);
  for (;;) {
    if (state.sessions.length > 64) compactSessions(state);
    const by = { ok: 0, unconfirmed: 0, failed: 0 };
    for (const row of state.rows) {
      const m = row.charAt(row.length - 1);
      if (m === "!") by.failed++;
      else if (m === "?") by.unconfirmed++;
      else by.ok++;
    }
    state.total = state.rows.length;
    state.by_mark = by;
    if (state.view) {
      let matched = 0;
      for (const row of state.rows) if (rowMatches(row, state.view)) matched++;
      state.view.matched = matched;
    }
    const size = utf8Length(JSON.stringify(state));
    if (size <= limit || (state.rows.length === 0 && !state.frozen)) return size;
    if (state.frozen) {
      delete state.frozen;
      continue;
    }
    dropOldest(state, Math.max(1, Math.ceil(state.rows.length / 10)));
  }
}

/** Adds closed records to the ledger, skipping any it already has and any from before a clear. */
export function appendRecords(state, records) {
  let added = 0;
  const tail = state.rows.slice(-4 * MAX_RECENT).join("\n");
  for (const record of records) {
    if (record.s < state.cleared_at) continue;
    const entry = record.e;
    if (tail.indexOf("  " + entry.i + "  ") >= 0) continue;
    let at = 0;
    if (entry.x) {
      at = state.sessions.indexOf(entry.x.session);
      if (at < 1) {
        at = state.sessions.length;
        state.sessions.push(entry.x.session);
      }
    }
    state.rows.push(rowOf(entry));
    state.sx.push(at);
    added++;
  }
  return added;
}

/**
 * The frozen text: one public line per entry, each ended by a newline. Lines that are not in the
 * public shape are left out, so nothing else can pass even from a state file changed by hand.
 */
export function freezeText(rows) {
  const lines = rows.filter((row) => typeof row === "string" && ROW_RE.test(row));
  return lines.length ? lines.join("\n") + "\n" : "";
}

/** "rearview-20261228-0105.txt" */
export function freezeName(ms) {
  const t = formatMinute(ms);
  return "rearview-" + t.slice(0, 4) + t.slice(5, 7) + t.slice(8, 10) + "-" + t.slice(11, 13) + t.slice(14, 16) + ".txt";
}

// ---- Hooks ------------------------------------------------------------------------------------

function sessionOf(input) {
  return typeof input.session_id === "string" && SESSION_RE.test(input.session_id) ? input.session_id : undefined;
}

function chainKey(host, store, input, agent) {
  // Ids are kept only as salted hashes, and only while the chain is open.
  const text = store.salt + "\n" + String(input.session_id || "") + (agent ? "\n" + String(input.agent_id || "") : "");
  return (agent ? "a_" : "m_") + host.crypto.sha256Base64URL(text).slice(0, 22);
}

function newId(host) {
  const hex = String(host.crypto.randomHex(4)).toLowerCase();
  return "rv_" + (/^[0-9a-f]{8}$/.test(hex) ? hex : ("00000000" + Math.floor(Math.random() * 0xffffffff).toString(16)).slice(-8));
}

/**
 * Applies one event to the open store. Returns the records of the chains it closed, and whether
 * the store changed. Reads from the event only its name, session and agent ids (to tell chains
 * apart), tool name (mapped to a word or dropped), outcome, engine and steer flag.
 */
export function applyEvent(host, store, input, now) {
  const closed = sweepStale(store, now);
  let changed = closed.length > 0;
  if (!store.salt) {
    store.salt = String(host.crypto.randomHex(16));
    changed = true;
  }
  const event = input.hook_event_name;
  const hasAgent = typeof input.agent_id === "string" && input.agent_id !== "";
  const open = (key, root) => {
    store.open[key] = newChain(newId(host), root, now, sessionOf(input));
    changed = true;
    return store.open[key];
  };
  const close = (key, how) => {
    closed.push(closeChain(store, key, how, now));
    changed = true;
  };

  if (event === "UserPromptSubmit") {
    const key = chainKey(host, store, input, false);
    if (input.steer === true && store.open[key]) return { closed, changed };
    // A turn that never ended is closed as it stands.
    if (store.open[key]) close(key, "stale");
    open(key, "turn");
  } else if (event === "PreToolUse" || event === "PostToolUse" || event === "PostToolUseFailure") {
    const word = mapWaypoint(input.tool_name);
    if (!word) return { closed, changed };
    const key = chainKey(host, store, input, hasAgent);
    const chain = store.open[key] || open(key, hasAgent ? "agent" : "turn");
    if (event === "PreToolUse") {
      visitChain(chain, word, PENDING);
      flight(chain, word, 1);
    } else {
      visitChain(chain, word, event === "PostToolUse" ? OK : FAIL);
      flight(chain, word, -1);
    }
    changed = true;
  } else if (event === "SubagentStart") {
    if (!hasAgent) return { closed, changed };
    const key = chainKey(host, store, input, true);
    if (!store.open[key]) open(key, "agent");
  } else if (event === "SubagentEnd") {
    if (!hasAgent) return { closed, changed };
    const key = chainKey(host, store, input, true);
    if (!store.open[key]) open(key, "agent");
    close(key, input.outcome === "error" ? "error" : input.outcome === "cancelled" ? "cancelled" : "done");
  } else if (event === "TurnEnd") {
    const key = chainKey(host, store, input, false);
    const root = input.engine === "coder" ? "coder" : "turn";
    const chain = store.open[key] || open(key, root);
    chain.w[0][0] = root;
    const outcome = input.outcome;
    close(key, outcome === "error" || outcome === "waiting" || outcome === "cancelled" ? outcome : "done");
  }
  return { closed, changed };
}

/**
 * Every hook of the plugin. It never throws (a throw would refuse the person's tool call) and
 * always answers null: nothing is ever added to what the agent reads.
 * @param {Host} host
 * @param {HookInput} input
 * @returns {Promise<null>}
 */
export async function onHook(host, input) {
  try {
    if (!isObject(input)) return null;
    const now = Date.now();
    const store = readStore(await host.storage.get(STORE_KEY));
    const { closed, changed } = applyEvent(host, store, input, now);
    if (changed) await host.storage.set(STORE_KEY, store);
    if (closed.length > 0) {
      const state = readLedger(await host.canvas.readState());
      // The last few closed entries are offered again each time, so one that a concurrent write
      // lost is put back by the next.
      if (appendRecords(state, store.recent) > 0 || state.cap !== ledgerCap(host)) {
        fitLedger(state, ledgerCap(host));
        await host.canvas.writeState(state);
      }
    }
  } catch (_) {
    // A diagnostic must not get in the way of what it watches.
  }
  return null;
}

// ---- Page actions -----------------------------------------------------------------------------

/**
 * The page's actions: filter, freeze, ack_milestone and clear. Each rewrites state.json, which is
 * what the page gets back.
 * @param {Host} host
 * @param {CanvasActionInput} input
 */
export async function onAction(host, input) {
  const action = isObject(input) ? input.action : "";
  const args = isObject(input) && isObject(input.args) ? input.args : {};
  const now = Date.now();
  const cap = ledgerCap(host);
  let state = readLedger(await host.canvas.readState());

  if (action === "filter") {
    const view = cleanView(args);
    if (view) state.view = view;
    else delete state.view;
  } else if (action === "freeze") {
    delete state.frozen;
    const base = fitLedger(state, cap);
    // The newest lines that fit beside the ledger in state.json; all of them, when they fit.
    let rows = state.rows;
    let text = freezeText(rows);
    const room = STATE_BUDGET - base - 256;
    while (rows.length > 0 && utf8Length(JSON.stringify(text)) > room) {
      rows = rows.slice(Math.max(1, Math.ceil(rows.length / 10)));
      text = freezeText(rows);
    }
    const count = text === "" ? 0 : text.split("\n").length - 1;
    state.frozen = { name: freezeName(now), at: formatMinute(now), count, total: state.rows.length, partial: count < state.rows.length, text };
  } else if (action === "ack_milestone") {
    // A note that the person has looked. It changes no entry and no mark.
    const count = (state.ack ? state.ack.count : 0) + 1;
    state.ack = { count, at: formatMinute(now), total: state.rows.length };
  } else if (action === "clear") {
    // Chains still open were started before now: they are dropped when they close.
    state = readLedger(null);
    state.cleared_at = now;
  } else {
    throw new Error("unknown action");
  }
  fitLedger(state, cap);
  await host.canvas.writeState(state);
  return null;
}

/** What the unit tests call. */
export const __test__ = Object.freeze({
  WAYPOINTS, MARKS, STALE_MS, STATE_BUDGET, ROW_RE,
});
