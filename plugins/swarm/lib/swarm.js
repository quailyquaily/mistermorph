// @ts-check
// The swarm's model: every rule of the blackboard, in one module that the background service
// (service.js), the model's tools (tools.js) and the Console page's actions (canvas/actions.js)
// import. None of them keeps a copy of a swarm: the one store is the plugin's Canvas state
// (host.canvas, <MORPH_PLUGIN_DATA>/state.json), which is the only one all three modules share.
//
//   state.swarms[id]  what swarms/<id>/swarm.json would hold
//   state.posts[id]   what swarms/<id>/board.jsonl would hold, one post per element, append-only
//   state.plans[id]   what swarms/<id>/plan.json would hold
//
// The tools and the page only change that state. Whatever needs the runtime (starting a worker's
// conversation, ringing a doorbell, stopping a conversation) is done by the service, which is the
// one module that has host.topics.

export const PLUGIN = "swarm";

export const LIMITS = {
  /** Posts kept per swarm; the oldest go first. */
  posts: 20000,
  /** Characters of one post. */
  text: 16000,
  /** Bytes of the whole state as JSON: under the 1 MiB a Canvas state may be. Binds before `posts`. */
  stateBytes: 960 * 1024,
  swarms: 16,
  members: 64,
  shards: 16,
  channels: 32,
  title: 120,
  plan: 16000,
  /** Posts one doorbell carries, and the characters of each it shows. */
  doorbellPosts: 8,
  doorbellText: 4000,
  /** Code points of a conversation message the runtime hands out (host.topics.read cuts there). */
  replyText: 4000,
  error: 400,
};

export const TIMES = {
  sweepMs: 3000,
  /** A doorbell rings only in a conversation that has been idle this long. */
  idleMs: 4000,
  stallMs: 3 * 60 * 1000,
  stallCooldownMs: 10 * 60 * 1000,
  maxStalls: 3,
};

export const RESERVED = ["coordinator", "you", "monitor", "all", "everyone"];
export const KINDS = ["brief", "done", "stall", "nudge", "post"];

const NAME = /^[a-z][a-z0-9_-]{0,31}$/;

// ---------------------------------------------------------------------------------------------
// Small things

export function errorText(err) {
  if (err && typeof err === "object" && typeof err.message === "string") return err.message;
  return String(err);
}

function str(value, max) {
  const text = typeof value === "string" ? value : value == null ? "" : String(value);
  return max && text.length > max ? text.slice(0, max) : text;
}

function clip(text, max) {
  return text.length > max ? text.slice(0, max) + "…" : text;
}

function int(value, fallback) {
  const n = Number(value);
  return Number.isFinite(n) ? Math.trunc(n) : fallback;
}

function iso(ms) {
  return new Date(ms).toISOString();
}

/** Milliseconds of an RFC 3339 time with any number of fraction digits; 0 when it does not read. */
export function parseTime(text) {
  const m = /^(\d{4})-(\d{2})-(\d{2})[Tt ](\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|z|[+-]\d{2}:?\d{2})?$/.exec(str(text).trim());
  if (!m) return 0;
  const ms = m[7] ? Math.floor(Number("0." + m[7]) * 1000) : 0;
  let at = Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6], ms);
  const zone = m[8];
  if (zone && zone !== "Z" && zone !== "z") {
    const sign = zone[0] === "-" ? -1 : 1;
    const digits = zone.slice(1).replace(":", "");
    at -= sign * (Number(digits.slice(0, 2)) * 60 + Number(digits.slice(2))) * 60000;
  }
  return at;
}

/** Bytes of a text as UTF-8. */
export function utf8Length(text) {
  let n = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c < 0x80) n += 1;
    else if (c < 0x800) n += 2;
    else if (c >= 0xd800 && c <= 0xdbff && i + 1 < text.length) {
      n += 4;
      i++;
    } else n += 3;
  }
  return n;
}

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
 * The `session_id` a tool call carries for a conversation key such as `console:<topic_id>`: the
 * runtime gives tools a UUID (version 5, of "mistermorph:" + key), not the key. The service knows
 * the keys of the conversations it started, so this is how a worker's tool call is told from
 * another's.
 */
export function toolSessionFor(key) {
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
  return { version: 1, swarms: {}, order: [], posts: {}, plans: {}, service: { error: "" } };
}

function newMonitor() {
  return { idle_since: 0, last_stall_at: 0, stalls: 0 };
}

function isObject(value) {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

/** A state that every rule below can work on, whatever was read. */
export function normalize(raw) {
  const state = emptyState();
  if (!isObject(raw)) return state;
  if (isObject(raw.swarms)) state.swarms = raw.swarms;
  if (isObject(raw.posts)) state.posts = raw.posts;
  if (isObject(raw.plans)) state.plans = raw.plans;
  if (isObject(raw.service)) state.service = { error: str(raw.service.error) };
  const order = Array.isArray(raw.order) ? raw.order.filter((id) => typeof id === "string" && isObject(state.swarms[id])) : [];
  for (const id of Object.keys(state.swarms)) {
    const swarm = state.swarms[id];
    if (!isObject(swarm)) {
      delete state.swarms[id];
      continue;
    }
    if (!order.includes(id)) order.push(id);
    swarm.id = id;
    if (!Array.isArray(swarm.members)) swarm.members = [];
    if (!isObject(swarm.channels)) swarm.channels = {};
    if (!isObject(swarm.monitor)) swarm.monitor = newMonitor();
    if (!(swarm.next_seq >= 1)) swarm.next_seq = 1;
    if (!Array.isArray(state.posts[id])) state.posts[id] = [];
  }
  state.order = order;
  for (const id of Object.keys(state.posts)) if (!state.swarms[id]) delete state.posts[id];
  for (const id of Object.keys(state.plans)) if (!state.swarms[id]) delete state.plans[id];
  return state;
}

export async function load(host) {
  return normalize(await host.canvas.readState());
}

/**
 * Keeps the state under its byte budget by dropping the oldest posts: first those of settled
 * swarms, then those of the swarm with the most. Returns the JSON that fits.
 */
export function fit(state, budget) {
  const max = budget || LIMITS.stateBytes;
  let json = JSON.stringify(state);
  for (;;) {
    // Three bytes a UTF-16 unit is the most JSON text can take.
    if (json.length * 3 <= max || utf8Length(json) <= max) return json;
    let pick = "";
    for (const id of state.order) {
      if (!state.posts[id].length) continue;
      if (!pick) {
        pick = id;
      } else if (!!state.swarms[id].done !== !!state.swarms[pick].done) {
        if (state.swarms[id].done) pick = id;
      } else if (state.posts[id].length > state.posts[pick].length) {
        pick = id;
      }
    }
    if (!pick) throw new Error("the swarm state does not fit in " + max + " bytes");
    const posts = state.posts[pick];
    const drop = Math.max(1, Math.ceil(posts.length / 10));
    posts.splice(0, drop);
    state.swarms[pick].trimmed = (state.swarms[pick].trimmed || 0) + drop;
    json = JSON.stringify(state);
  }
}

export async function save(host, state) {
  fit(state);
  await host.canvas.writeState(state);
}

function contextFor(host, clock) {
  return {
    now: clock && clock.now ? clock.now : () => Date.now(),
    id: () => "sw-" + host.crypto.randomHex(3),
  };
}

/** One change: reads the state, applies `change(state, ctx)`, writes it when it changed. */
export async function mutate(host, change, clock) {
  const ctx = contextFor(host, clock);
  const state = await load(host);
  const before = JSON.stringify(state);
  const result = change(state, ctx);
  if (JSON.stringify(state) !== before) await save(host, state);
  return result;
}

// ---------------------------------------------------------------------------------------------
// Members

export function findMember(swarm, name) {
  return swarm.members.find((m) => m.name === name) || null;
}

function coordinatorOf(swarm) {
  return swarm.members.find((m) => m.role === "coordinator") || null;
}

function groupMembers(swarm, group) {
  return swarm.members.filter((m) => m.group === group);
}

function isLive(member) {
  return !member.killed && !member.missing && member.spawn !== "failed" && member.spawn !== "cancelled";
}

function workers(swarm) {
  return swarm.members.filter((m) => m.role === "worker" && isLive(m));
}

function checkName(name, what) {
  if (!NAME.test(name)) {
    throw new Error(what + " " + JSON.stringify(name) + " is not a name: a lowercase letter, then up to 31 of a-z, 0-9, _ and -");
  }
  if (RESERVED.includes(name)) throw new Error(JSON.stringify(name) + " is a reserved name (" + RESERVED.join(", ") + ")");
}

// ---------------------------------------------------------------------------------------------
// Posts and mentions

/** True for a post that starts with [done]. */
export function isDonePost(text) {
  return /^\s*\[done\]/i.test(str(text));
}

const MENTION = /(^|[^A-Za-z0-9_@#.\/-])@(#?)([A-Za-z0-9][A-Za-z0-9_-]*)/g;
const REF = /(^|[^A-Za-z0-9_@#&\/])#(\d{1,9})(?![A-Za-z0-9_])/g;

/**
 * Who a text is for. `@name` is a member, `@web` every member of the numbered group web-1, web-2…,
 * `@#channel` the members subscribed to a channel, `@all` and `@everyone` everyone, `@coordinator`
 * and `@you` the coordinator and the owner. `#12` refers to post 12. The author is never in `to`.
 */
export function parseMentions(text, swarm, author) {
  const to = [];
  const channels = [];
  const refs = [];
  const unknown = [];
  let all = false;
  const add = (name) => {
    if (name !== author && !to.includes(name)) to.push(name);
  };
  const source = str(text);
  MENTION.lastIndex = 0;
  for (let m = MENTION.exec(source); m; m = MENTION.exec(source)) {
    const name = m[3].toLowerCase().replace(/-+$/, "");
    if (!name) continue;
    if (m[2]) {
      const subscribed = swarm.channels[name];
      if (!subscribed) {
        if (!unknown.includes("#" + name)) unknown.push("#" + name);
        continue;
      }
      if (!channels.includes(name)) channels.push(name);
      subscribed.forEach(add);
      continue;
    }
    if (name === "all" || name === "everyone") {
      all = true;
    } else if (name === "you" || findMember(swarm, name)) {
      add(name);
    } else if (groupMembers(swarm, name).length) {
      groupMembers(swarm, name).forEach((member) => add(member.name));
    } else if (!unknown.includes(name)) {
      unknown.push(name);
    }
  }
  REF.lastIndex = 0;
  for (let m = REF.exec(source); m; m = REF.exec(source)) {
    const seq = Number(m[2]);
    if (seq >= 1 && seq < swarm.next_seq && !refs.includes(seq)) refs.push(seq);
  }
  return { to, all, channels, refs, unknown };
}

function reopen(swarm) {
  swarm.done = false;
  swarm.done_at = 0;
  swarm.monitor = newMonitor();
}

/**
 * Appends one post to a swarm's board and applies what it means: a worker's [done] marks the
 * worker done; the coordinator's (or the owner's) [done] settles the swarm; a later post of the
 * owner or the coordinator opens a settled swarm again; any post but the monitor's resets the
 * stall counters.
 */
export function appendPost(state, swarm, input, ctx) {
  const raw = str(input.text).trim();
  if (!raw) throw new Error("a post needs a text");
  const text = raw.length > LIMITS.text ? raw.slice(0, LIMITS.text - 1) + "…" : raw;
  const agent = input.agent;
  const kind = KINDS.includes(input.kind) ? input.kind : "post";
  const channel = str(input.channel).trim().toLowerCase().replace(/^#/, "");
  if (channel && !swarm.channels[channel]) {
    throw new Error("no channel #" + channel + " in swarm " + swarm.id + ": make it with swarm_channel");
  }
  const parsed = parseMentions(text, swarm, agent);
  const to = Array.isArray(input.to) ? input.to.filter((name) => name !== agent) : parsed.to;
  if (channel && !Array.isArray(input.to)) {
    for (const name of swarm.channels[channel]) if (name !== agent && !to.includes(name)) to.push(name);
  }
  const done = kind === "post" && isDonePost(text);
  const author = findMember(swarm, agent);
  // A worker's [done], or a coding CLI's relayed reply, that names nobody goes to its parent.
  if (author && author.role === "worker" && (done || input.relayed) && !to.length && !parsed.all) {
    to.push(findMember(swarm, author.parent) ? author.parent : "coordinator");
  }
  const post = {
    seq: swarm.next_seq++,
    agent,
    text,
    time: iso(ctx.now()),
    to,
    all: Array.isArray(input.to) ? false : parsed.all,
    channel: channel || parsed.channels[0] || "",
    kind: done ? "done" : kind,
  };
  if (parsed.refs.length) post.refs = parsed.refs;
  if (input.relayed) post.relayed = true;
  if (input.cut) post.cut = true;
  const posts = state.posts[swarm.id];
  posts.push(post);
  if (posts.length > LIMITS.posts) {
    const drop = posts.length - LIMITS.posts;
    posts.splice(0, drop);
    swarm.trimmed = (swarm.trimmed || 0) + drop;
  }

  if (agent !== "monitor") {
    swarm.monitor.stalls = 0;
    swarm.monitor.idle_since = 0;
    const member = author;
    if (member) member.last_post_seq = post.seq;
    const leads = agent === "you" || (member && member.role === "coordinator");
    if (leads) {
      if (done) {
        swarm.done = true;
        swarm.done_at = ctx.now();
      } else if (swarm.done) {
        reopen(swarm);
      }
    } else if (member && done) {
      member.done = true;
    }
  }
  return { post, unknown: parsed.unknown, truncated: raw.length > LIMITS.text };
}

/** The posts a member has not been shown and that are for it, oldest first. */
export function unreadFor(state, swarm, member) {
  const posts = state.posts[swarm.id];
  const since = member.last_read_seq || 0;
  const out = [];
  for (let i = posts.length - 1; i >= 0; i--) {
    const post = posts[i];
    if (post.seq <= since) break;
    if (post.agent === member.name || post.kind === "nudge") continue;
    if (post.all || post.to.includes(member.name)) out.push(post);
  }
  return out.reverse();
}

function canRing(member) {
  return !!member.session_id && isLive(member) && !member.stop_pending;
}

// ---------------------------------------------------------------------------------------------
// What the tools and the page do

/** The member a tool call comes from: the one whose conversation carries that session id. */
export function callerIn(swarm, sessionId) {
  const id = str(sessionId);
  return swarm.members.find((m) => (m.tool_session || "") === id && (id !== "" || m.role === "coordinator")) || null;
}

function swarmsNewestFirst(state) {
  return state.order.map((id) => state.swarms[id]).reverse();
}

/**
 * The swarm a tool call is about and who calls: the swarm named, else the caller's newest
 * unsettled swarm, else its newest. Throws when there is none, or the caller is not in it.
 */
export function resolve(state, swarmId, sessionId) {
  const wanted = str(swarmId).trim();
  if (wanted) {
    const swarm = state.swarms[wanted];
    if (!swarm) throw new Error("no swarm " + JSON.stringify(wanted) + (state.order.length ? ": there is " + state.order.join(", ") : ": there is no swarm yet"));
    const member = callerIn(swarm, sessionId);
    if (!member) throw new Error("this conversation is not a member of swarm " + wanted);
    return { swarm, member };
  }
  let found = null;
  for (const swarm of swarmsNewestFirst(state)) {
    const member = callerIn(swarm, sessionId);
    if (!member) continue;
    if (!swarm.done) return { swarm, member };
    if (!found) found = { swarm, member };
  }
  if (found) return found;
  throw new Error(state.order.length ? "this conversation is in no swarm: start one with swarm_add" : "there is no swarm yet: start one with swarm_add");
}

function titleFrom(text) {
  const line = str(text).trim().split("\n")[0].trim();
  return clip(line, 60) || "Swarm";
}

function createSwarm(state, args, req, ctx) {
  const coordinatorSession = str(args.coordinator_session).trim();
  checkCoordinatorSession(coordinatorSession, req.session_id);
  let id = ctx.id();
  while (state.swarms[id]) id = ctx.id();
  const swarm = {
    id,
    title: clip(str(args.title).trim() || titleFrom(args.task), LIMITS.title),
    workspace_dir: str(args.workspace_dir).trim() || str(req.cwd).trim(),
    channels: {},
    members: [
      {
        name: "coordinator",
        role: "coordinator",
        session_id: coordinatorSession,
        tool_session: str(req.session_id),
        parent: "",
        group: "",
        last_read_seq: 0,
        done: false,
        killed: false,
      },
    ],
    monitor: newMonitor(),
    done: false,
    next_seq: 1,
    created_at: ctx.now(),
  };
  state.swarms[id] = swarm;
  state.posts[id] = [];
  state.order.push(id);
  // Settled swarms make room for new ones, the oldest first.
  while (state.order.length > LIMITS.swarms) {
    const old = state.order.find((key) => state.swarms[key].done);
    if (!old) {
      delete state.swarms[id];
      delete state.posts[id];
      state.order.pop();
      throw new Error("there are already " + LIMITS.swarms + " unsettled swarms: settle one with a [done] post, or kill it");
    }
    forget(state, old);
  }
  return swarm;
}

function checkCoordinatorSession(key, sessionId) {
  if (!key) return;
  if (!/^console:[^\s/]+$/.test(key)) {
    throw new Error("coordinator_session " + JSON.stringify(key) + " is not a Console session: pass the output of `echo $MISTERMORPH_SESSION_ID` (console:<topic_id>)");
  }
  if (str(sessionId) && toolSessionFor(key) !== str(sessionId)) {
    throw new Error("coordinator_session " + JSON.stringify(key) + " is not this conversation: pass the output of `echo $MISTERMORPH_SESSION_ID` run here");
  }
}

function forget(state, id) {
  delete state.swarms[id];
  delete state.posts[id];
  delete state.plans[id];
  state.order = state.order.filter((key) => key !== id);
}

function ensureChannel(swarm, raw) {
  const name = str(raw).trim().toLowerCase().replace(/^#/, "");
  checkName(name, "channel");
  if (findMember(swarm, name) || groupMembers(swarm, name).length) {
    throw new Error("#" + name + " is the name of a member: name the channel otherwise");
  }
  if (!swarm.channels[name]) {
    if (Object.keys(swarm.channels).length >= LIMITS.channels) throw new Error("a swarm has at most " + LIMITS.channels + " channels");
    swarm.channels[name] = [];
  }
  return name;
}

/**
 * swarm_add: adds one worker, or `count` of them named name-1 … name-k, to the caller's swarm,
 * making the swarm when the caller has none. The workers' conversations are started by the
 * service at its next sweep.
 */
export function addWorkers(state, args, req, ctx) {
  const name = str(args.name).trim().toLowerCase();
  checkName(name, "worker");
  const task = str(args.task).trim();
  if (!task) throw new Error("a worker needs a task");
  if (task.length > LIMITS.text) throw new Error("the task is longer than " + LIMITS.text + " characters");
  const count = args.count == null ? 1 : int(args.count, 0);
  if (count < 1 || count > LIMITS.shards) throw new Error("count is 1 to " + LIMITS.shards);
  const worktree = str(args.worktree).trim() || "inherit";
  if (worktree !== "inherit" && worktree !== "new") throw new Error('worktree is "inherit" or "new"');
  const coder = str(args.coder).trim();
  const modelProfile = str(args.model_profile).trim();
  if (coder && modelProfile) throw new Error("give coder or model_profile, not both");

  let swarm, caller;
  let created = false;
  const wanted = str(args.swarm).trim();
  if (wanted) {
    ({ swarm, member: caller } = resolve(state, wanted, req.session_id));
    if (swarm.done && caller.role !== "coordinator") throw new Error("swarm " + swarm.id + " is settled: only its coordinator opens it again");
  } else {
    const mine = swarmsNewestFirst(state).find((s) => !s.done && callerIn(s, req.session_id));
    if (mine) {
      swarm = mine;
      caller = callerIn(mine, req.session_id);
    } else {
      swarm = createSwarm(state, args, req, ctx);
      caller = swarm.members[0];
      created = true;
    }
  }
  try {
    if (!created) {
      const key = str(args.coordinator_session).trim();
      if (key) {
        if (caller.role !== "coordinator") throw new Error("only the coordinator's conversation sets coordinator_session");
        checkCoordinatorSession(key, req.session_id);
        caller.session_id = key;
      }
    }
    const names = count === 1 ? [name] : Array.from({ length: count }, (_, i) => name + "-" + (i + 1));
    for (const n of names.concat(count > 1 ? [name] : [])) {
      if (findMember(swarm, n) || groupMembers(swarm, n).length) throw new Error("swarm " + swarm.id + " already has a member or a group named " + n);
      if (swarm.channels[n]) throw new Error("swarm " + swarm.id + " has a channel named #" + n + ": name the worker otherwise");
    }
    if (swarm.members.length + names.length > LIMITS.members) throw new Error("a swarm has at most " + LIMITS.members + " members");
    const parent = str(args.parent).trim().toLowerCase() || caller.name;
    if (!findMember(swarm, parent)) throw new Error("no member " + JSON.stringify(parent) + " in swarm " + swarm.id + " to be the parent");
    const channels = (Array.isArray(args.channels) ? args.channels : []).map((c) => ensureChannel(swarm, c));

    const brief = appendPost(state, swarm, { agent: caller.name, text: task, kind: "brief", to: names }, ctx).post;
    for (const n of names) {
      swarm.members.push({
        name: n,
        role: "worker",
        session_id: "",
        tool_session: "",
        coder,
        model_profile: modelProfile,
        agent_role: str(args.role).trim(),
        parent,
        group: count > 1 ? name : "",
        worktree,
        worktree_dir: "",
        brief_seq: brief.seq,
        last_read_seq: brief.seq,
        last_post_seq: 0,
        woke_at: 0,
        woke_seq: 0,
        nudged_at: 0,
        done: false,
        killed: false,
        spawn: "pending",
      });
      for (const channel of channels) swarm.channels[channel].push(n);
    }
    const coordinator = coordinatorOf(swarm);
    const out = { swarm: swarm.id, title: swarm.title, created, members: names, brief_seq: brief.seq, you: caller.name };
    out.note = "Their conversations start within a few seconds. End your turn when you have nothing else to do: you are woken when a post mentions you.";
    if (coordinator && !coordinator.session_id) {
      out.note =
        "Their conversations start within a few seconds. The coordinator has no wake session, so @coordinator posts cannot wake this conversation: run `echo $MISTERMORPH_SESSION_ID` and pass its output as coordinator_session to swarm_add, or read the board with swarm_read.";
    }
    return out;
  } catch (err) {
    if (created) forget(state, swarm.id);
    throw err;
  }
}

/** swarm_post, and the page's composer (as `you`). */
export function post(state, args, who, ctx) {
  const { swarm, agent } = who;
  const result = appendPost(state, swarm, { agent, text: args.text, channel: args.channel, kind: "post" }, ctx);
  const out = { swarm: swarm.id, seq: result.post.seq, to: result.post.to, all: result.post.all };
  if (result.post.channel) out.channel = result.post.channel;
  if (result.post.kind === "done") out.done = true;
  if (result.truncated) out.truncated = true;
  if (result.unknown.length) out.unknown_mentions = result.unknown;
  if (swarm.done) out.swarm_done = true;
  return out;
}

function postView(p) {
  const view = { seq: p.seq, agent: p.agent, kind: p.kind, time: p.time, text: p.text };
  if (p.to.length) view.to = p.to;
  if (p.all) view.all = true;
  if (p.channel) view.channel = p.channel;
  if (p.cut) view.cut = true;
  return view;
}

/**
 * swarm_read: the board after `since` (oldest first), or its newest posts. Marks read what it
 * returns and nothing else: the caller's cursor moves to the last post returned, and only when no
 * unread post for the caller lies before the first one returned.
 */
export function read(state, args, who) {
  const { swarm, member } = who;
  const all = state.posts[swarm.id];
  const channel = str(args.channel).trim().toLowerCase().replace(/^#/, "");
  const limit = Math.min(200, Math.max(1, int(args.limit, 30)));
  const hasSince = args.since != null && args.since !== "";
  const since = hasSince ? Math.max(0, int(args.since, 0)) : 0;
  let posts = all.filter((p) => p.seq > since && (!channel || p.channel === channel));
  let more = false;
  if (posts.length > limit) {
    more = hasSince;
    posts = hasSince ? posts.slice(0, limit) : posts.slice(posts.length - limit);
  }
  const latest = swarm.next_seq - 1;
  const last = posts.length ? posts[posts.length - 1].seq : Math.min(since, latest);
  if (member && !channel && posts.length && last > (member.last_read_seq || 0)) {
    const first = posts[0].seq;
    if (!unreadFor(state, swarm, member).some((p) => p.seq < first)) member.last_read_seq = last;
  }
  const out = { swarm: swarm.id, posts: posts.map(postView), next_since: last, latest_seq: latest };
  if (more) out.more = true;
  if (swarm.trimmed) out.oldest_dropped = swarm.trimmed;
  return out;
}

function memberView(state, swarm, m) {
  const view = { name: m.name, role: m.role };
  if (m.parent) view.parent = m.parent;
  if (m.group) view.group = m.group;
  if (m.session_id) view.session_id = m.session_id;
  if (m.coder) view.coder = m.coder;
  if (m.model_profile) view.model_profile = m.model_profile;
  if (m.worktree_dir) view.worktree_dir = m.worktree_dir;
  if (m.role === "worker") view.state = m.killed ? "killed" : m.spawn === "pending" ? "starting" : m.spawn === "failed" ? "failed" : m.missing ? "missing" : m.state || "idle";
  else if (m.state) view.state = m.state;
  if (m.waiting_kind) view.waiting_on_you = m.ask_summary || m.waiting_kind;
  if (m.done) view.done = true;
  const unread = unreadFor(state, swarm, m).length;
  if (unread) view.unread = unread;
  if (m.error) view.error = m.error;
  return view;
}

export function swarmView(state, swarm, full) {
  const view = {
    id: swarm.id,
    title: swarm.title,
    done: !!swarm.done,
    workspace_dir: swarm.workspace_dir,
    posts: state.posts[swarm.id].length,
    latest_seq: swarm.next_seq - 1,
    workers: swarm.members.filter((m) => m.role === "worker").length,
  };
  if (full) {
    view.channels = swarm.channels;
    view.stalls = swarm.monitor.stalls;
    view.members = swarm.members.map((m) => memberView(state, swarm, m));
    const plan = state.plans[swarm.id];
    if (plan && plan.overview) view.plan = clip(plan.overview, 600);
  }
  return view;
}

/** swarm_status. */
export function status(state, args, sessionId) {
  if (!state.order.length) return { swarms: [], note: "There is no swarm yet: start one with swarm_add." };
  if (args.all) return { swarms: swarmsNewestFirst(state).map((s) => swarmView(state, s, false)) };
  let who;
  try {
    who = resolve(state, args.swarm, sessionId);
  } catch (err) {
    if (str(args.swarm).trim()) throw err;
    return { swarms: swarmsNewestFirst(state).map((s) => swarmView(state, s, false)), note: "This conversation is in no swarm." };
  }
  return { you: who.member.name, swarm: swarmView(state, who.swarm, true) };
}

/**
 * swarm_plan: reads the swarm's overview, or writes it when `overview` is given. Every member
 * reads it; the coordinator and the owner write it.
 */
export function plan(state, args, who, ctx) {
  const { swarm, member } = who;
  if (args.overview != null) {
    if (member && member.role !== "coordinator") throw new Error("only the coordinator writes the plan: read it without overview, and post what you would change to @coordinator");
    const overview = str(args.overview).trim();
    if (overview.length > LIMITS.plan) throw new Error("the overview is longer than " + LIMITS.plan + " characters");
    state.plans[swarm.id] = { overview, updated_at: iso(ctx.now()), by: member ? member.name : "you" };
  }
  const current = state.plans[swarm.id] || { overview: "", updated_at: "", by: "" };
  return { swarm: swarm.id, title: swarm.title, overview: current.overview, updated_at: current.updated_at, by: current.by };
}

/** swarm_channel: lists the channels, or subscribes members to one or takes them out of it. */
export function channel(state, args, who) {
  const { swarm, member } = who;
  const action = str(args.action).trim() || "list";
  if (action === "list") return { swarm: swarm.id, channels: swarm.channels };
  if (action !== "join" && action !== "leave") throw new Error('action is "list", "join" or "leave"');
  const raw = str(args.channel).trim().toLowerCase().replace(/^#/, "");
  const targets = [];
  for (const item of Array.isArray(args.members) && args.members.length ? args.members : [member.name]) {
    const name = str(item).trim().toLowerCase().replace(/^@/, "");
    const group = groupMembers(swarm, name);
    if (findMember(swarm, name)) targets.push(name);
    else if (group.length) group.forEach((m) => targets.push(m.name));
    else throw new Error((RESERVED.includes(name) ? JSON.stringify(name) + " cannot subscribe to a channel" : "no member " + JSON.stringify(name)) + " in swarm " + swarm.id);
  }
  if (member.role !== "coordinator" && targets.some((name) => name !== member.name)) {
    throw new Error("only the coordinator subscribes other members");
  }
  if (action === "leave") {
    if (!swarm.channels[raw]) throw new Error("no channel #" + raw + " in swarm " + swarm.id);
    swarm.channels[raw] = swarm.channels[raw].filter((name) => !targets.includes(name));
    return { swarm: swarm.id, channel: raw, members: swarm.channels[raw] };
  }
  const name = ensureChannel(swarm, raw);
  for (const target of targets) if (!swarm.channels[name].includes(target)) swarm.channels[name].push(target);
  return { swarm: swarm.id, channel: name, members: swarm.channels[name] };
}

/**
 * swarm_kill and the page's kill: marks a worker (or a numbered group, or with `all` every
 * worker) killed. The service stops their conversations. A swarm left with no live worker is
 * settled, whichever way its last one was killed.
 */
export function kill(state, args, who, ctx) {
  const { swarm, member } = who;
  if (member && member.role !== "coordinator") throw new Error("only the coordinator kills a worker");
  const name = str(args.member).trim().toLowerCase().replace(/^@/, "");
  let targets;
  if (args.all || !name) {
    if (!args.all) throw new Error("name a member, or pass all to kill every worker");
    targets = swarm.members.filter((m) => m.role === "worker");
  } else if (RESERVED.includes(name)) {
    throw new Error(JSON.stringify(name) + " cannot be killed");
  } else {
    const one = findMember(swarm, name);
    targets = one ? [one] : groupMembers(swarm, name);
    if (!targets.length) throw new Error("no member " + JSON.stringify(name) + " in swarm " + swarm.id);
  }
  const killed = [];
  for (const target of targets) {
    if (target.killed) continue;
    target.killed = true;
    target.killed_at = ctx.now();
    if (target.spawn === "pending") target.spawn = "cancelled";
    if (target.session_id) target.stop_pending = true;
    killed.push(target.name);
  }
  if (!swarm.done && !workers(swarm).length) {
    swarm.done = true;
    swarm.done_at = ctx.now();
  }
  return { swarm: swarm.id, killed, swarm_done: !!swarm.done };
}

/** The page's forget: takes a settled swarm out of the state. */
export function forgetSwarm(state, args) {
  const id = str(args.swarm).trim();
  const swarm = state.swarms[id];
  if (!swarm) throw new Error("no swarm " + JSON.stringify(id));
  if (!swarm.done) throw new Error("swarm " + id + " is not settled: post [done] or kill its workers first");
  if (swarm.members.some((m) => m.stop_pending)) throw new Error("swarm " + id + " still has conversations to stop: try again in a few seconds");
  forget(state, id);
  return { forgotten: id };
}

/** The swarm a page action is about; the owner is `you`. */
export function ownerIn(state, swarmId) {
  const id = str(swarmId).trim();
  const swarm = state.swarms[id];
  if (!swarm) throw new Error(state.order.length ? "no swarm " + JSON.stringify(id) : "there is no swarm yet");
  return { swarm, member: null, agent: "you" };
}

// ---------------------------------------------------------------------------------------------
// What the service sends

function toolRef(name) {
  return "$plugin_" + PLUGIN + "__" + name;
}

function howToAnswer(swarm, member) {
  if (member.coder) {
    return (
      "Your final reply of each turn is posted to the board as @" + member.name + ": address it with @mentions (@coordinator, @name, @all), " +
      "and start it with [done] when your work is finished. Then end your turn: you are woken when a post mentions you. Do not wait or poll."
    );
  }
  return (
    "Answer on the board with " + toolRef("swarm_post") + " (swarm " + swarm.id + "): address posts with @mentions (@coordinator, @name, @all), " +
    "and start a post with [done] when your work is finished. Then end your turn: you are woken when a post mentions you. Do not wait, sleep or poll."
  );
}

/** The first message of a worker's conversation. */
export function briefText(state, swarm, member) {
  const brief = state.posts[swarm.id].find((p) => p.seq === member.brief_seq);
  const others = swarm.members.filter((m) => m.name !== member.name && isLive(m)).map((m) => "@" + m.name);
  const lines = [
    "You are @" + member.name + ", a worker of the swarm " + JSON.stringify(swarm.title) + " (" + swarm.id + ").",
    "Your brief, from @" + (brief ? brief.agent : member.parent || "coordinator") + " (board post #" + member.brief_seq + "):",
    "",
    brief ? brief.text : "(the brief is no longer on the board: ask @coordinator)",
    "",
    "---",
    "[Swarm]",
    "Members: " + others.join(", ") + ".",
  ];
  if (member.group) lines.push("You are one of the group @" + member.group + ": a post to @" + member.group + " reaches every one of you. Split the work with the others on the board before you start.");
  if (member.worktree_dir) lines.push("You work in a Git worktree of your own: " + member.worktree_dir);
  const plan = state.plans[swarm.id];
  if (plan && plan.overview) lines.push("The plan: " + clip(plan.overview, 2000));
  lines.push(howToAnswer(swarm, member));
  if (!member.coder) lines.push("Read more of the board with " + toolRef("swarm_read") + "; " + toolRef("swarm_status") + " shows who is in the swarm.");
  return lines.join("\n");
}

/** One wake for up to the newest eight posts a member has not seen. */
export function doorbellText(swarm, member, unread) {
  const shown = unread.slice(-LIMITS.doorbellPosts);
  const lines = ["[Swarm " + JSON.stringify(swarm.title) + " (" + swarm.id + ") · doorbell for @" + member.name + "] " + shown.length + (shown.length === 1 ? " new post is" : " new posts are") + " for you:", ""];
  for (const p of shown) {
    const head = "#" + p.seq + " @" + p.agent + (p.channel ? " in #" + p.channel : "") + (p.kind !== "post" ? " [" + p.kind + "]" : "") + ":";
    const body = p.text.length > LIMITS.doorbellText ? p.text.slice(0, LIMITS.doorbellText) + "… (cut: " + toolRef("swarm_read") + " since=" + (p.seq - 1) + " limit=1 has all of it)" : p.text;
    lines.push(head + " " + body, "");
  }
  if (unread.length > shown.length) {
    lines.push((unread.length - shown.length) + " older unread post(s) for you are not shown: " + toolRef("swarm_read") + " since=" + (unread[0].seq - 1) + " reads them.", "");
  }
  lines.push(member.role === "coordinator" ? "You coordinate this swarm: answer on the board with " + toolRef("swarm_post") + ", and post [done] when the whole swarm is finished. Then end your turn." : howToAnswer(swarm, member));
  return lines.join("\n");
}

export function nudgeText(swarm, member) {
  if (member.coder) {
    return (
      "[Swarm " + JSON.stringify(swarm.title) + " (" + swarm.id + ") · nudge for @" + member.name + "] Your turn ended without a reply, so nobody in the swarm knows where you are. " +
      "Reply now: start with [done] if your work is finished, or say what you wait for and @mention who can help. This is the only reminder."
    );
  }
  return (
    "[Swarm " + JSON.stringify(swarm.title) + " (" + swarm.id + ") · nudge for @" + member.name + "] Your turn ended without a post on the board, so nobody in the swarm knows where you are. " +
    "Post now with " + toolRef("swarm_post") + ": start the post with [done] if your work is finished, or say what you wait for and @mention who can help. This is the only reminder."
  );
}

function stallText(swarm) {
  const open = workers(swarm).filter((m) => !m.done);
  const head = "@coordinator The swarm has stalled: nobody has been running for " + Math.round(TIMES.stallMs / 60000) + " minutes and no doorbell is waiting.";
  if (!open.length) return head + " Every worker is done: post [done] to settle the swarm, or give out more work.";
  return head + " Unfinished: " + open.map((m) => m.name + " (" + (m.state === "error" ? "its last turn failed" : "idle") + ")").join(", ") + ". Ask them where they are, give out the work again, or post [done] to settle the swarm.";
}

// ---------------------------------------------------------------------------------------------
// The service's round

function settledSince(status, since) {
  if (!status || status.exists === false) return false;
  const state = status.state || "idle";
  if (state !== "done" && state !== "error" && state !== "idle") return false;
  const at = parseTime(status.settled_at);
  return !at || at >= since;
}

function applyStatus(member, status) {
  if (!status) return;
  if (status.exists === false) {
    member.missing = true;
    member.state = "";
    member.waiting_kind = "";
    member.ask_summary = "";
    return;
  }
  member.missing = false;
  member.state = status.state || "idle";
  member.waiting_kind = member.state === "waiting" ? str(status.waiting_kind) : "";
  member.ask_summary = member.state === "waiting" ? clip(str(status.ask_summary), 300) : "";
  if (status.usage && typeof status.usage.total_tokens === "number") member.tokens = status.usage.total_tokens;
}

/**
 * True for a worker whose turn is over and left nothing on the board since it was woken. A wake
 * is a delivered brief, doorbell or nudge: `woke_at` is its time (0 once its turn has been
 * looked at and there is nothing more to do about it), `woke_seq` the board's top at the brief or
 * doorbell, and `nudged_at` whether this wake has had its one reminder.
 */
function silentTurn(member, statuses) {
  if (member.role !== "worker" || !canRing(member) || member.done || !member.woke_at) return false;
  if ((member.last_post_seq || 0) > (member.woke_seq || 0)) return false;
  return settledSince(statuses[member.session_id], member.woke_at);
}

/**
 * The coding CLI workers whose reply the round needs: a coding CLI has no swarm tools, so the
 * reply that ends its turn is its post.
 */
export function repliesToAsk(state, statuses) {
  const out = [];
  for (const id of state.order) {
    const swarm = state.swarms[id];
    if (swarm.done) continue;
    for (const m of swarm.members) if (m.coder && silentTurn(m, statuses) && !out.includes(m.session_id)) out.push(m.session_id);
  }
  return out;
}

/**
 * The reply of a member's current turn among the newest messages of its conversation (oldest
 * first), or null. It is the message the conversation ends with, when that is the assistant's:
 * a turn that said nothing ends with the message that woke it. A reply that was relayed before,
 * or that is older than the wake, is not this turn's.
 */
export function turnReply(member, messages) {
  const last = Array.isArray(messages) && messages.length ? messages[messages.length - 1] : null;
  if (!last || last.role !== "assistant") return null;
  const text = str(last.text).trim();
  const createdAt = str(last.created_at);
  if (!text || (createdAt && createdAt === member.relayed_at)) return null;
  const at = parseTime(createdAt);
  if (at && at < member.woke_at) return null;
  return { text, created_at: createdAt };
}

const CUT_NOTE = "\n… (cut: the runtime hands out the first " + LIMITS.replyText + " characters of a reply; the rest is in this member's conversation)";

function relayReply(state, swarm, member, reply, ctx) {
  // The runtime cuts a message without a mark, so a reply of exactly the cap counts as cut.
  const cut = Array.from(reply.text).length >= LIMITS.replyText;
  appendPost(state, swarm, { agent: member.name, text: cut ? reply.text + CUT_NOTE : reply.text, kind: "post", relayed: true, cut }, ctx);
  member.relayed_at = reply.created_at;
  member.error = "";
}

/**
 * The part of a round that only changes the state: writes down what the runtime says about the
 * members' conversations, relays a coding CLI's reply (`replies`: by session, the newest messages
 * of the conversations `repliesToAsk` named, or the error of reading them), posts a stall, and
 * returns what is to be asked of the runtime (`spawns`, `stops`, `doorbells`, `nudges`).
 */
export function settle(state, statuses, statusOk, ctx, replies) {
  const todo = { spawns: [], stops: [], doorbells: [], nudges: [] };
  const now = ctx.now();
  const read = replies || {};
  for (const id of state.order) {
    const swarm = state.swarms[id];
    for (const m of swarm.members) {
      if (m.session_id && statusOk) applyStatus(m, statuses[m.session_id]);
      // A conversation that is gone has nothing left to stop.
      if (m.stop_pending && m.missing) m.stop_pending = false;
      if (m.stop_pending && m.session_id) todo.stops.push({ swarm: id, member: m.name, session_id: m.session_id });
      if (m.spawn === "pending") todo.spawns.push({ swarm: id, member: m.name });
    }
    if (swarm.done) continue;

    // A worker whose turn ended without a post since it was woken.
    if (statusOk) {
      for (const m of swarm.members) {
        if (!silentTurn(m, statuses)) continue;
        if (m.coder) {
          const got = read[m.session_id];
          if (!got) continue; // Not read this round: the next one asks.
          if (got.error) {
            m.error = clip("reply: " + got.error, LIMITS.error);
            continue;
          }
          const reply = turnReply(m, got.messages);
          if (reply) {
            relayReply(state, swarm, m, reply, ctx);
            continue;
          }
        }
        if (m.nudged_at) {
          // Reminded once and silent again: this wake is over. The stall monitor takes it from here.
          m.woke_at = 0;
        } else if (!unreadFor(state, swarm, m).length) {
          // (Unread posts wake it anyway, and that wake starts anew.)
          todo.nudges.push({ swarm: id, member: m.name, session_id: m.session_id, text: nudgeText(swarm, m) });
        }
      }
    }

    const ringing = () => swarm.members.some((m) => canRing(m) && unreadFor(state, swarm, m).length > 0);
    if (statusOk && workers(swarm).length) {
      const busy =
        swarm.members.some((m) => m.spawn === "pending" || (isLive(m) && (m.state === "running" || m.state === "waiting"))) || ringing();
      const monitor = swarm.monitor;
      if (busy) {
        monitor.idle_since = 0;
      } else {
        if (!monitor.idle_since) monitor.idle_since = now;
        const cooled = !monitor.last_stall_at || now - monitor.last_stall_at >= TIMES.stallCooldownMs;
        if (now - monitor.idle_since >= TIMES.stallMs && monitor.stalls < TIMES.maxStalls && cooled) {
          appendPost(state, swarm, { agent: "monitor", text: stallText(swarm), kind: "stall", to: ["coordinator"] }, ctx);
          monitor.stalls += 1;
          monitor.last_stall_at = now;
        }
      }
    } else if (!workers(swarm).length) {
      swarm.monitor.idle_since = 0;
    }

    for (const m of swarm.members) {
      if (!canRing(m)) continue;
      const unread = unreadFor(state, swarm, m);
      if (!unread.length) continue;
      todo.doorbells.push({ swarm: id, member: m.name, session_id: m.session_id, top: unread[unread.length - 1].seq, text: doorbellText(swarm, m, unread) });
    }
  }
  return todo;
}

function memberOf(state, item) {
  const swarm = state.swarms[item.swarm];
  const member = swarm ? findMember(swarm, item.member) : null;
  return { swarm, member };
}

function createRequest(state, swarm, member) {
  const coordinator = coordinatorOf(swarm);
  const parent = findMember(swarm, member.parent);
  const req = {
    title: clip(swarm.title + " · " + member.name, LIMITS.title),
    task: briefText(state, swarm, member),
    worktree: member.worktree === "new" ? "new" : "inherit",
    attach_plugins: [PLUGIN],
  };
  if (swarm.workspace_dir) req.workspace = swarm.workspace_dir;
  if (member.coder) req.coder = member.coder;
  if (member.model_profile) req.model_profile = member.model_profile;
  if (member.agent_role) req.role = member.agent_role;
  const origin = (parent && parent.session_id) || (coordinator && coordinator.session_id) || "";
  if (origin) req.origin_session = origin;
  return req;
}

export function applySpawn(state, item, result, error, ctx) {
  const { swarm, member } = memberOf(state, item);
  if (!member || member.spawn !== "pending") return;
  if (error || !result || !result.session_id) {
    member.spawn = "failed";
    member.error = clip(error || "the runtime returned no session", LIMITS.error);
    appendPost(state, swarm, { agent: "monitor", text: "@coordinator Could not start the conversation of " + member.name + ": " + member.error, kind: "post", to: ["coordinator"] }, ctx);
    return;
  }
  member.spawn = "done";
  member.error = "";
  member.session_id = str(result.session_id);
  member.topic_id = str(result.topic_id);
  member.tool_session = toolSessionFor(member.session_id);
  member.worktree_dir = member.worktree === "new" ? str(result.workspace_dir) : "";
  member.state = "running";
  member.woke_at = ctx.now();
  member.woke_seq = Math.max(member.brief_seq || 0, member.last_post_seq || 0);
  member.nudged_at = 0;
}

export function applyDoorbell(state, item, result, error, ctx) {
  const { swarm, member } = memberOf(state, item);
  if (!member) return;
  if (error) {
    member.error = clip("doorbell: " + error, LIMITS.error);
    return;
  }
  // Not delivered (running, waiting, or settled less than four seconds ago): nothing is read.
  if (!result || result.delivered !== true) return;
  member.error = "";
  if (item.top > (member.last_read_seq || 0)) member.last_read_seq = item.top;
  member.woke_at = ctx.now();
  member.woke_seq = swarm.next_seq - 1;
  member.nudged_at = 0;
  member.state = "running";
  if (member.role === "worker") member.done = false;
}

export function applyNudge(state, item, result, error, ctx) {
  const { swarm, member } = memberOf(state, item);
  if (!member || member.nudged_at) return;
  if (error) {
    member.error = clip("nudge: " + error, LIMITS.error);
    return;
  }
  if (!result || result.delivered !== true) return;
  // The reminder starts a turn of its own, whose post (or a coding CLI's reply) counts like any
  // other; `nudged_at` only says that this wake has had its reminder.
  member.nudged_at = ctx.now();
  member.woke_at = member.nudged_at;
  member.error = "";
  member.state = "running";
  appendPost(state, swarm, { agent: "monitor", text: "@" + member.name + " ended a turn without a post and was reminded to post.", kind: "nudge", to: [member.name] }, ctx);
}

export function applyStop(state, item, result, error) {
  const { member } = memberOf(state, item);
  if (!member) return;
  // A stop that failed stays to be done: the next round tries again.
  if (error) {
    member.error = clip("stop: " + error, LIMITS.error);
    return;
  }
  member.stop_pending = false;
  if (/^stop: /.test(member.error || "")) member.error = "";
}

function sessionsToAsk(state) {
  const out = [];
  for (const id of state.order) {
    const swarm = state.swarms[id];
    // A settled swarm is asked about only until its last conversation has come to rest.
    if (swarm.done && !swarm.members.some((m) => !m.killed && (m.state === "running" || m.state === "waiting"))) continue;
    for (const m of swarm.members) if (m.session_id && !m.killed && !out.includes(m.session_id)) out.push(m.session_id);
  }
  // A killed member's conversation is asked about while it is still to be stopped.
  for (const id of state.order) {
    for (const m of state.swarms[id].members) if (m.session_id && m.stop_pending && !out.includes(m.session_id)) out.push(m.session_id);
  }
  return out;
}

/**
 * One round of the service. Asks the runtime about the members' conversations, then starts the
 * workers that wait for a conversation, stops the killed ones, rings each member that has unread
 * posts for it (one message, only in a conversation idle for four seconds; a doorbell that is not
 * delivered leaves the posts unread for the next round), relays the reply that ended a coding
 * CLI's turn, and reminds a worker that went silent.
 * A call that fails is written on the member and the round goes on.
 */
export async function tick(host, clock) {
  const asked = sessionsToAsk(await load(host));
  const statuses = {};
  let statusError = "";
  for (let i = 0; i < asked.length; i += 128) {
    try {
      const res = await host.topics.status({ sessions: asked.slice(i, i + 128) });
      Object.assign(statuses, (res && res.sessions) || {});
    } catch (err) {
      statusError = errorText(err);
      break;
    }
  }
  const replies = {};
  if (!statusError) {
    for (const session of repliesToAsk(await load(host), statuses)) {
      try {
        const res = await host.topics.read({ session_id: session, limit: 2 });
        replies[session] = { messages: (res && res.messages) || [] };
      } catch (err) {
        replies[session] = { error: errorText(err) };
      }
    }
  }
  // Read after the questions: a tool or the page may have written while they were asked.
  const todo = await mutate(host, (state, ctx) => {
    state.service.error = statusError ? clip("The swarm could not ask about its conversations: " + statusError, LIMITS.error) : "";
    return settle(state, statuses, !statusError, ctx, replies);
  }, clock);

  for (const item of todo.stops) {
    let result = null, error = "";
    try {
      result = await host.topics.stop({ session_id: item.session_id });
    } catch (err) {
      error = errorText(err);
    }
    await mutate(host, (state) => applyStop(state, item, result, error), clock);
  }
  for (const item of todo.spawns) {
    let result = null, error = "";
    const fresh = await load(host);
    const { swarm, member } = memberOf(fresh, item);
    if (!member || member.spawn !== "pending") continue;
    const req = createRequest(fresh, swarm, member);
    try {
      result = await host.topics.create(req);
    } catch (err) {
      error = errorText(err);
      // A conversation that cannot be a thread of its parent's is started on its own.
      if (req.origin_session && !/unavailable|capability/i.test(error)) {
        delete req.origin_session;
        try {
          result = await host.topics.create(req);
          error = "";
        } catch (again) {
          error = errorText(again);
        }
      }
    }
    await mutate(host, (state, ctx) => applySpawn(state, item, result, error, ctx), clock);
  }
  for (const item of todo.doorbells) {
    let result = null, error = "";
    try {
      result = await host.topics.send({ session_id: item.session_id, text: item.text, only_if_idle_ms: TIMES.idleMs });
    } catch (err) {
      error = errorText(err);
    }
    await mutate(host, (state, ctx) => applyDoorbell(state, item, result, error, ctx), clock);
  }
  for (const item of todo.nudges) {
    let result = null, error = "";
    try {
      result = await host.topics.send({ session_id: item.session_id, text: item.text, only_if_idle_ms: TIMES.idleMs });
    } catch (err) {
      error = errorText(err);
    }
    await mutate(host, (state, ctx) => applyNudge(state, item, result, error, ctx), clock);
  }
  return { asked: asked.length, spawns: todo.spawns.length, stops: todo.stops.length, doorbells: todo.doorbells.length, nudges: todo.nudges.length };
}
