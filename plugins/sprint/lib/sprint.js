// @ts-check
// The sprint harness: a Planner writes a specification and a sprint plan, each sprint's criteria
// are locked in a contract, and a Generator builds while a fresh, blind Evaluator grades, round
// after round, until every criterion reaches its threshold or the rounds or the money run out.
//
// This file is the whole model. service.js, tools.js and canvas/actions.js import it, and all
// three work on one store: the plugin's Canvas state (host.canvas, state.json, up to 1 MB), the
// only store every module of a plugin sees. The tools and the page only write what is wanted
// (start, pause, resume, confirm, an artifact); the service is the only one that starts
// conversations, one at a time for a mission, and it decides what comes next.

export const PLUGIN = "sprint";

export const LIMITS = {
  missions: 20,
  sprints: 12,
  criteria: 16,
  goal: 8000,
  title: 120,
  description: 600,
  spec: 40000,
  specInBrief: 16000,
  evidence: 1500,
  feedback: 4000,
  summary: 600,
  error: 400,
  log: 40,
  stateBytes: 1000000,
  createAttempts: 5,
  evaluatorAttempts: 2,
  maxIterations: 50,
};

export const TIMES = {
  sweepMs: 2000,
  // A conversation the runtime calls idle is taken as ended only this long after it was started.
  idleGraceMs: 30000,
  retryBaseMs: 5000,
  retryMaxMs: 60000,
};

export const DEFAULTS = { threshold: 70, weight: 1, maxIterations: 5 };

export const ROLES = ["planner", "generator", "evaluator"];
export const KINDS = ["spec", "sprints", "evaluation"];
export const WRITE_TOOL = "$plugin_" + PLUGIN + "__sprint_write_artifact";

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

function num(value, fallback) {
  if (typeof value === "string" && value.trim() === "") return fallback;
  const n = Number(value);
  return Number.isFinite(n) ? n : fallback;
}

function clamp(n, lo, hi) {
  return n < lo ? lo : n > hi ? hi : n;
}

function iso(ms) {
  return new Date(ms).toISOString();
}

function isObject(value) {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

function money(n) {
  return "$" + (Math.round(n * 100) / 100).toFixed(2);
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
 * the keys of the conversations it started, so this is how the Evaluator's call is told from the
 * Generator's.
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
// JSON as a model writes it

/** The text with comments and trailing commas outside strings taken out, and typographic quotes straightened. */
function tidyJSON(text) {
  let out = "";
  let inString = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (inString) {
      out += c;
      if (c === "\\" && i + 1 < text.length) out += text[++i];
      else if (c === '"') inString = false;
      else if (c === "\n") out = out.slice(0, -1) + "\\n";
      continue;
    }
    if (c === '"' || c === "\u201c" || c === "\u201d") {
      inString = true;
      out += '"';
      // A string opened by a typographic quote is closed by one.
      if (c !== '"') {
        let j = i + 1;
        while (j < text.length && text[j] !== "\u201d" && text[j] !== "\u201c" && text[j] !== '"' && text[j] !== "\n") j++;
        out += text.slice(i + 1, j).replace(/\\/g, "\\\\") + '"';
        i = j;
        inString = false;
      }
      continue;
    }
    if (c === "/" && text[i + 1] === "/") {
      while (i < text.length && text[i] !== "\n") i++;
      continue;
    }
    if (c === "/" && text[i + 1] === "*") {
      const end = text.indexOf("*/", i + 2);
      i = end < 0 ? text.length : end + 1;
      continue;
    }
    if (c === ",") {
      let j = i + 1;
      while (j < text.length && /\s/.test(text[j])) j++;
      if (j >= text.length || text[j] === "}" || text[j] === "]") continue;
    }
    if (/[A-Za-z_]/.test(c)) {
      // A bare word: an unquoted key, or Python's True, False and None.
      let j = i + 1;
      while (j < text.length && /[A-Za-z0-9_]/.test(text[j])) j++;
      const word = text.slice(i, j);
      let k = j;
      while (k < text.length && /\s/.test(text[k])) k++;
      const last = out.trimEnd().slice(-1);
      if (text[k] === ":" && (last === "{" || last === ",")) out += '"' + word + '"';
      else if (word === "True") out += "true";
      else if (word === "False") out += "false";
      else if (word === "None") out += "null";
      else out += word;
      i = j - 1;
      continue;
    }
    out += c;
  }
  return out;
}

/** The brackets a cut-off JSON text still owes, appended. */
function closeJSON(text) {
  const stack = [];
  let inString = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (inString) {
      if (c === "\\") i++;
      else if (c === '"') inString = false;
      continue;
    }
    if (c === '"') inString = true;
    else if (c === "{") stack.push("}");
    else if (c === "[") stack.push("]");
    else if (c === "}" || c === "]") stack.pop();
  }
  let out = text;
  if (inString) out += '"';
  out = out.replace(/[,:]\s*$/, (m) => (m.trim() === ":" ? ": null" : ""));
  while (stack.length) out += stack.pop();
  return out;
}

function parseRepaired(text) {
  try {
    return { value: JSON.parse(text), repaired: false };
  } catch (_) {
    // fall through to the repairs
  }
  const tidy = tidyJSON(text);
  try {
    return { value: JSON.parse(tidy), repaired: true };
  } catch (_) {
    // fall through
  }
  try {
    return { value: JSON.parse(tidyJSON(closeJSON(tidy))), repaired: true };
  } catch (_) {
    return null;
  }
}

/** The balanced `{…}` or `[…]` that starts at `from`; to the end of the text when it never closes. */
function balancedFrom(text, from) {
  let depth = 0;
  let inString = false;
  for (let i = from; i < text.length; i++) {
    const c = text[i];
    if (inString) {
      if (c === "\\") i++;
      else if (c === '"') inString = false;
      continue;
    }
    if (c === '"') inString = true;
    else if (c === "{" || c === "[") depth++;
    else if (c === "}" || c === "]") {
      depth--;
      if (depth === 0) return text.slice(from, i + 1);
    }
  }
  return text.slice(from);
}

/**
 * Reads the JSON a model wrote: bare, in a code fence, or in the middle of prose; with trailing
 * commas, comments, unquoted keys, typographic quotes, Python's True/False/None, or cut off before
 * its last brackets. With `wantKey`, an object that has that key is preferred over one that does
 * not. Returns `{ value, repaired }`, or throws when nothing in the text reads as JSON.
 */
export function parseLenient(input, wantKey) {
  if (input && typeof input === "object") return { value: input, repaired: false };
  const text = str(input).replace(/^\uFEFF/, "").trim();
  if (!text) throw new Error("there is no JSON: the text is empty");
  const candidates = [text];
  const fence = /```[ \t]*([A-Za-z0-9_+-]*)[ \t]*\r?\n?([\s\S]*?)(?:```|$)/g;
  let m;
  while ((m = fence.exec(text))) {
    if (m[2].trim()) candidates.push(m[2].trim());
    if (m.index === fence.lastIndex) fence.lastIndex++;
  }
  // Every place an object or an array may start, outside the ones already taken whole.
  let scanned = 0;
  for (let i = 0; i < text.length && scanned < 24; i++) {
    if (text[i] !== "{" && text[i] !== "[") continue;
    const piece = balancedFrom(text, i);
    candidates.push(piece);
    scanned++;
    i += piece.length - 1;
  }
  let first = null;
  for (const candidate of candidates) {
    const c = candidate.trim();
    if (!c || (c[0] !== "{" && c[0] !== "[")) continue;
    const parsed = parseRepaired(c);
    if (!parsed || parsed.value === null || typeof parsed.value !== "object") continue;
    if (!wantKey || (isObject(parsed.value) && wantKey in parsed.value)) return parsed;
    if (!first) first = parsed;
  }
  if (first) return first;
  throw new Error("no JSON object could be read from the text");
}

// ---------------------------------------------------------------------------------------------
// Criteria, sprints and grades

function slug(text) {
  return str(text).toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40);
}

/**
 * Criteria as the contract keeps them: `{ id, description, threshold, weight, source }` with a
 * threshold of 70 and a weight of 1 unless given, and ids that are unique in the list. A criterion
 * may be given as a plain sentence.
 */
export function normalizeCriteria(raw, source, prefix) {
  const list = Array.isArray(raw) ? raw : raw == null ? [] : [raw];
  const out = [];
  const seen = {};
  for (const item of list) {
    if (out.length >= LIMITS.criteria) break;
    const c = typeof item === "string" ? { description: item } : item;
    if (!isObject(c)) continue;
    const description = str(c.description || c.text || c.criterion || c.name || c.title).trim();
    let id = slug(c.id || c.criterion_id || "");
    if (!description && !id) continue;
    if (!id || seen[id]) {
      let n = out.length + 1;
      while (seen[(prefix || "c") + n]) n++;
      id = (prefix || "c") + n;
    }
    seen[id] = true;
    const weight = num(c.weight, DEFAULTS.weight);
    out.push({
      id,
      description: clip(description || id, LIMITS.description),
      threshold: clamp(Math.round(num(c.threshold, DEFAULTS.threshold)), 0, 100),
      weight: weight > 0 ? Math.min(weight, 100) : DEFAULTS.weight,
      source: source || (str(c.source).toLowerCase() === "user" ? "user" : "planner"),
    });
  }
  return out;
}

/**
 * A sprint plan as it was written: `{ sprints: [...] }`, a bare list, or one sprint. `source`
 * fixes where every criterion comes from; without it a criterion keeps its own claim.
 */
export function normalizeSprints(raw, source) {
  let list = raw;
  if (isObject(raw)) list = Array.isArray(raw.sprints) ? raw.sprints : raw.criteria || raw.title ? [raw] : [];
  if (!Array.isArray(list)) return [];
  const out = [];
  for (const item of list) {
    if (out.length >= LIMITS.sprints) break;
    const s = typeof item === "string" ? { title: item } : item;
    if (!isObject(s)) continue;
    const title = clip(str(s.title || s.name || s.goal).trim() || "Sprint " + (out.length + 1), LIMITS.title);
    const description = clip(str(s.description || s.scope || (s.title ? s.goal : "")).trim(), LIMITS.description);
    const criteria = normalizeCriteria(s.criteria || s.acceptance_criteria, source, source === "user" ? "s" + (out.length + 1) + "u" : "c");
    out.push({ title, description, criteria });
  }
  return out;
}

function newSprint(n, plan) {
  return {
    n,
    title: plan.title,
    description: plan.description,
    criteria: plan.criteria,
    status: "pending",
    contract_status: "draft",
    contract_agreed_at: "",
    contract_agreed_by: "",
    current_iteration: 0,
    passed_iteration: 0,
    evaluator_attempts: 0,
    evaluations: {},
  };
}

/** `id` with `suffix`, no longer than an id may be (a grade is matched to its criterion by that form). */
function suffixed(id, suffix) {
  return id.slice(0, Math.max(1, 40 - suffix.length)).replace(/-+$/, "") + suffix;
}

/** An id for an owner's criterion that no criterion of its sprint has yet: `id`, else `id` with `suffix`, else numbered. */
function freeId(taken, id, suffix) {
  if (!taken.has(id)) return id;
  let next = suffixed(id, suffix);
  for (let n = 2; taken.has(next); n++) next = suffixed(id, suffix + "-" + n);
  return next;
}

/**
 * The sprints of a mission, from a plan. The owner's criteria (the mission's own, and those of the
 * sprints the owner proposed) stand as the owner wrote them, whatever the plan made of them: a
 * plan cannot lower their bar, a criterion that only claims to be the owner's is the Planner's,
 * and one the plan left out is put back (in the sprint the owner gave it, else in the last one).
 *
 * An owner's criterion is known by its id and by where the owner put it: the mission's own
 * criteria are one scope, and each proposed sprint's criteria are a scope of their own, so two
 * proposed sprints may use one id for two different requirements and both are kept. A criterion
 * of the plan is the owner's only when the owner has one of that id for that very sprint, or one
 * of the mission's own that is not placed yet. Ids stay unique in a sprint: of two owner criteria
 * that meet in one sprint under one id, the later one gets a suffix and keeps everything else.
 * A sprint with no criterion gets one: that it is done as described.
 */
export function buildSprints(plans, userCriteria, callerSprints) {
  const last = plans.length - 1;
  const owners = [];
  for (const c of userCriteria || []) owners.push({ criterion: c, home: -1, suffix: "-u", placed: false });
  (callerSprints || []).forEach((sprint, i) => {
    // A proposed sprint the plan does not have: its criteria go to the last sprint.
    for (const c of sprint.criteria) owners.push({ criterion: c, home: Math.min(i, last), suffix: "-s" + (i + 1), placed: false });
  });
  const ownerIds = new Set(owners.map((o) => o.criterion.id));
  const ownerFor = (id, i) => owners.find((o) => !o.placed && o.home === i && o.criterion.id === id) || owners.find((o) => !o.placed && o.home === -1 && o.criterion.id === id) || null;
  const sprints = plans.map((plan, i) => {
    const seen = new Set();
    const criteria = [];
    for (const c of plan.criteria) {
      const owner = ownerFor(c.id, i);
      let next;
      if (owner) {
        owner.placed = true;
        next = { ...owner.criterion, source: "user" };
        next.id = freeId(seen, next.id, owner.suffix);
      } else {
        next = { ...c, source: "planner" };
        // The id of an owner's criterion that this one is not: it must not pass for it.
        if (ownerIds.has(next.id)) next.id = suffixed(next.id, "-s" + (i + 1));
        if (seen.has(next.id)) continue;
      }
      seen.add(next.id);
      criteria.push(next);
    }
    return newSprint(i + 1, { title: plan.title, description: plan.description, criteria });
  });
  if (!sprints.length) return sprints;
  for (const owner of owners) {
    if (owner.placed) continue;
    owner.placed = true;
    const home = sprints[owner.home] || sprints[last];
    const taken = new Set(home.criteria.map((c) => c.id));
    home.criteria.push({ ...owner.criterion, source: "user", id: freeId(taken, owner.criterion.id, owner.suffix) });
  }
  for (const sprint of sprints) {
    if (!sprint.criteria.length) {
      sprint.criteria.push({
        id: "c1",
        description: clip("The sprint is done as described and verified by running it: " + (sprint.description || sprint.title), LIMITS.description),
        threshold: DEFAULTS.threshold,
        weight: DEFAULTS.weight,
        source: "planner",
      });
    }
  }
  return sprints;
}

/**
 * An evaluation as it is kept, graded against the contract's criteria and not against what the
 * Evaluator concluded: a criterion passes when its score reaches its threshold, a criterion with
 * no grade scores 0, grades for criteria the contract does not have are dropped, and the sprint
 * passes only when every criterion does. The weighted score is for showing.
 */
export function normalizeEvaluation(raw, criteria) {
  const value = isObject(raw) ? raw : {};
  const given = Array.isArray(value.grades) ? value.grades : Array.isArray(value.criteria) ? value.criteria : Array.isArray(raw) ? raw : [];
  const byId = {};
  for (const g of given) {
    if (!isObject(g)) continue;
    const id = slug(g.criterion_id || g.id || g.criterion);
    if (id && !(id in byId)) byId[id] = g;
  }
  const grades = [];
  let weightSum = 0;
  let scoreSum = 0;
  let all = criteria.length > 0;
  let graded = 0;
  for (const c of criteria) {
    const g = byId[c.id];
    let score = 0;
    let evidence = "The Evaluator gave no grade for this criterion.";
    if (g) {
      graded++;
      score = clamp(num(g.score, 0), 0, 100);
      score = Math.round(score * 10) / 10;
      evidence = clip(str(g.evidence || g.reason || g.notes).trim(), LIMITS.evidence) || "No evidence was given.";
    }
    const passed = !!g && score >= c.threshold;
    if (!passed) all = false;
    weightSum += c.weight;
    scoreSum += score * c.weight;
    grades.push({ criterion_id: c.id, score, threshold: c.threshold, weight: c.weight, passed, evidence });
  }
  return {
    grades,
    graded,
    overall_passed: all,
    claimed_passed: typeof value.overall_passed === "boolean" ? value.overall_passed : null,
    weighted_score: weightSum > 0 ? Math.round((scoreSum / weightSum) * 10) / 10 : 0,
    feedback_summary: clip(str(value.feedback_summary || value.feedback || value.summary).trim(), LIMITS.feedback),
  };
}

/** Whether a stored evaluation is evidence that the sprint passed: every criterion graded at or over its threshold. */
export function evaluationProvesPass(evaluation, criteria) {
  if (!isObject(evaluation) || evaluation.overall_passed !== true || !Array.isArray(evaluation.grades) || !criteria.length) return false;
  for (const c of criteria) {
    const g = evaluation.grades.find((x) => isObject(x) && x.criterion_id === c.id);
    if (!g || typeof g.score !== "number" || g.score < c.threshold) return false;
  }
  return true;
}

// ---------------------------------------------------------------------------------------------
// The state

export function emptyState() {
  return { version: 1, missions: {}, order: [], newest: "", service: { error: "" } };
}

/** A state that every rule below can work on, whatever was read. `order` is oldest first. */
export function normalize(raw) {
  const state = emptyState();
  if (!isObject(raw)) return state;
  if (isObject(raw.missions)) state.missions = raw.missions;
  if (isObject(raw.service)) state.service = { error: str(raw.service.error) };
  const order = Array.isArray(raw.order) ? raw.order.filter((id, i, all) => typeof id === "string" && isObject(state.missions[id]) && all.indexOf(id) === i) : [];
  for (const id of Object.keys(state.missions)) {
    const m = state.missions[id];
    if (!isObject(m)) {
      delete state.missions[id];
      continue;
    }
    if (!order.includes(id)) order.push(id);
    m.id = id;
    if (!Array.isArray(m.sprints)) m.sprints = [];
    m.sprints = m.sprints.filter(isObject);
    m.sprints.forEach((s, i) => {
      s.n = i + 1;
      if (!Array.isArray(s.criteria)) s.criteria = [];
      if (!isObject(s.evaluations)) s.evaluations = {};
    });
    if (!Array.isArray(m.sessions)) m.sessions = [];
    if (!Array.isArray(m.log)) m.log = [];
    if (!Array.isArray(m.user_criteria)) m.user_criteria = [];
    if (!Array.isArray(m.caller_sprints)) m.caller_sprints = [];
    if (!isObject(m.roles)) m.roles = {};
    m.sessions = m.sessions.filter(isObject);
    if (!isObject(m.inflight)) m.inflight = null;
    m.title = str(m.title) || id;
    m.goal = str(m.goal);
    m.spec = str(m.spec);
    m.workspace_dir = str(m.workspace_dir);
    m.work_dir = str(m.work_dir);
    m.phase = str(m.phase) || "planning";
    m.status = str(m.status) || "paused";
    m.reason = str(m.reason);
    m.error = str(m.error);
    m.current_sprint = clamp(Math.trunc(num(m.current_sprint, 0)), 0, Math.max(0, m.sprints.length - 1));
    m.iteration = Math.max(0, Math.trunc(num(m.iteration, 0)));
    m.max_iterations = clamp(Math.trunc(num(m.max_iterations, DEFAULTS.maxIterations)), 1, LIMITS.maxIterations);
    m.budget_usd = Math.max(0, num(m.budget_usd, 0));
    m.cumulative_cost_usd = Math.max(0, num(m.cumulative_cost_usd, 0));
  }
  state.order = order;
  state.newest = order.length ? order[order.length - 1] : "";
  return state;
}

export async function load(host) {
  return normalize(await host.canvas.readState());
}

function isOver(state, mission) {
  return mission.status === "done" || mission.status === "failed";
}

function forget(state, id) {
  delete state.missions[id];
  state.order = state.order.filter((x) => x !== id);
  state.newest = state.order.length ? state.order[state.order.length - 1] : "";
}

/**
 * Keeps the state under its byte budget: the oldest finished missions go first, then the
 * specifications and the evidence of what is left are shortened.
 */
export function fit(state, budget) {
  const max = budget || LIMITS.stateBytes;
  const size = () => {
    const json = JSON.stringify(state);
    // Three bytes a UTF-16 unit is the most JSON text can take.
    return json.length * 3 <= max ? 0 : utf8Length(json);
  };
  let cut = LIMITS.evidence;
  for (;;) {
    if (size() <= max) return;
    const old = state.order.find((id) => id !== state.newest && isOver(state, state.missions[id]));
    if (old) {
      forget(state, old);
      continue;
    }
    if (cut < 40) throw new Error("the sprint state does not fit in " + max + " bytes");
    cut = Math.floor(cut / 2);
    for (const id of state.order) {
      const m = state.missions[id];
      if (m.spec && m.spec.length > cut * 8) m.spec = clip(m.spec, cut * 8);
      for (const s of m.sprints) {
        for (const key of Object.keys(s.evaluations)) {
          const e = s.evaluations[key];
          if (!isObject(e) || !Array.isArray(e.grades)) continue;
          for (const g of e.grades) if (isObject(g) && typeof g.evidence === "string" && g.evidence.length > cut) g.evidence = clip(g.evidence, cut);
          if (typeof e.feedback_summary === "string" && e.feedback_summary.length > cut * 2) e.feedback_summary = clip(e.feedback_summary, cut * 2);
        }
      }
    }
  }
}

export async function save(host, state) {
  fit(state);
  await host.canvas.writeState(state);
}

function contextFor(host, clock) {
  return {
    now: clock && clock.now ? clock.now : () => Date.now(),
    id: () => host.crypto.randomHex(4),
    config: configOf(host),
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

/** The plugin's settings, as the harness reads them. */
export function configOf(host) {
  const c = (host && host.config) || {};
  const role = (name) => ({ coder: str(c[name + "_coder"]).trim(), model_profile: str(c[name + "_model_profile"]).trim() });
  return {
    max_iterations: clamp(Math.trunc(num(c.max_iterations, DEFAULTS.maxIterations)), 1, LIMITS.maxIterations),
    budget_usd: Math.max(0, num(c.budget_usd, 0)),
    confirm_contract: c.confirm_contract === true || c.confirm_contract === "true",
    worktree_new: !(c.worktree_new === false || c.worktree_new === "false"),
    roles: { planner: role("planner"), generator: role("generator"), evaluator: role("evaluator") },
  };
}

function note(mission, text, ctx) {
  mission.log.push({ at: iso(ctx.now()), text: clip(text, 300) });
  if (mission.log.length > LIMITS.log) mission.log.splice(0, mission.log.length - LIMITS.log);
  mission.updated_at = iso(ctx.now());
}

function sprintOf(mission) {
  return mission.sprints[mission.current_sprint] || null;
}

function pause(mission, reason, error, ctx) {
  mission.status = "paused";
  mission.reason = reason;
  if (error) mission.error = clip(error, LIMITS.error);
  note(mission, "Paused (" + reason + ")" + (error ? ": " + error.replace(/\.$/, "") : "") + ".", ctx);
}

// ---------------------------------------------------------------------------------------------
// Who is calling

/**
 * Whether a tool call is the owner's: one made for the owner, or one with no audience at all (a
 * scheduled job, the Console's own run). A contact's conversation and a group conversation are
 * not, whoever speaks in them.
 */
export function isOwnerCall(req) {
  const audience = req && req.audience;
  if (!audience || typeof audience !== "object") return true;
  return audience.kind === "owner";
}

/** The conversation of the mission that a tool call comes from, by the call's session. */
export function sessionOfCaller(mission, toolSession) {
  if (!toolSession) return null;
  for (let i = mission.sessions.length - 1; i >= 0; i--) {
    if (mission.sessions[i].tool_session === toolSession) return mission.sessions[i];
  }
  return null;
}

function missionOfCaller(state, toolSession) {
  if (!toolSession) return null;
  for (let i = state.order.length - 1; i >= 0; i--) {
    const m = state.missions[state.order[i]];
    if (sessionOfCaller(m, toolSession)) return m;
  }
  return null;
}

/** The mission a call is about: the one it names, else the one its conversation works for, else the newest. */
export function resolveMission(state, id, toolSession) {
  const wanted = str(id).trim();
  if (wanted) {
    const m = state.missions[wanted];
    if (!m) throw new Error('there is no sprint mission "' + wanted + '"');
    return m;
  }
  const own = missionOfCaller(state, toolSession);
  if (own) return own;
  if (!state.newest) throw new Error("there is no sprint mission yet: start one with sprint_start");
  return state.missions[state.newest];
}

function ownerOnly(req, what) {
  if (!isOwnerCall(req)) throw new Error("only the owner can " + what + ": this conversation is not the owner's");
}

// ---------------------------------------------------------------------------------------------
// What the tools and the page ask for

function titleFrom(text) {
  const line = str(text).trim().split(/\r?\n/)[0].trim();
  return clip(line, 80) || "Sprint mission";
}

function roleChoice(args, name, fallback) {
  const coder = str(args[name + "_coder"]).trim();
  const profile = str(args[name + "_model_profile"]).trim();
  if (coder || profile) return { coder, model_profile: coder ? "" : profile };
  return { coder: fallback.coder, model_profile: fallback.coder ? "" : fallback.model_profile };
}

/** sprint_start: writes a new mission down. The service starts its Planner. */
export function start(state, args, req, ctx) {
  ownerOnly(req, "start a sprint mission");
  const goal = str(args.goal).trim();
  if (!goal) throw new Error("goal is required: say what is to be built");
  if (goal.length > LIMITS.goal) throw new Error("goal is longer than " + LIMITS.goal + " characters: put the detail in a file of the workspace and name it");
  const cfg = ctx.config;
  while (state.order.length >= LIMITS.missions) {
    const old = state.order.find((id) => isOver(state, state.missions[id]));
    if (!old) throw new Error("there are " + LIMITS.missions + " open sprint missions: let one finish first");
    forget(state, old);
  }
  let id = "m-" + ctx.id();
  while (state.missions[id]) id = "m-" + ctx.id();
  const now = iso(ctx.now());
  const worktree = args.worktree === "new" || args.worktree === "inherit" ? args.worktree : cfg.worktree_new ? "new" : "inherit";
  const userCriteria = normalizeCriteria(args.criteria, "user", "u");
  const callerSprints = normalizeSprints(args.sprints, "user");
  const mission = {
    id,
    title: clip(str(args.title).trim(), LIMITS.title) || titleFrom(goal),
    goal,
    workspace_dir: str(args.workspace_dir).trim() || str(req && req.cwd).trim(),
    work_dir: "",
    worktree,
    worktree_note: "",
    created_at: now,
    updated_at: now,
    phase: "planning",
    status: "running",
    reason: "",
    error: "",
    current_sprint: 0,
    iteration: 0,
    max_iterations: clamp(Math.trunc(num(args.max_iterations, cfg.max_iterations)), 1, LIMITS.maxIterations),
    budget_usd: Math.max(0, num(args.budget_usd, cfg.budget_usd)),
    cumulative_cost_usd: 0,
    confirm_contract: typeof args.confirm_contract === "boolean" ? args.confirm_contract : cfg.confirm_contract,
    roles: {
      planner: roleChoice(args, "planner", cfg.roles.planner),
      generator: roleChoice(args, "generator", cfg.roles.generator),
      evaluator: roleChoice(args, "evaluator", cfg.roles.evaluator),
    },
    owner_session: str(req && req.session_id),
    user_criteria: userCriteria,
    caller_sprints: callerSprints,
    spec: "",
    plan: null,
    plan_source: "",
    plan_error: "",
    sprints: [],
    sessions: [],
    inflight: null,
    stop_pending: false,
    attempts: 0,
    retry_at: 0,
    log: [],
  };
  state.missions[id] = mission;
  state.order.push(id);
  state.newest = id;
  note(mission, "Mission started.", ctx);
  return {
    mission: id,
    title: mission.title,
    phase: mission.phase,
    status: mission.status,
    workspace_dir: mission.workspace_dir,
    worktree: mission.worktree,
    max_iterations: mission.max_iterations,
    budget_usd: mission.budget_usd,
    confirm_contract: mission.confirm_contract,
    note: "The mission is written down. The plugin's background service starts the Planner, then runs the sprints: see sprint_status or the Sprint page.",
  };
}

/** sprint_pause, and the page's Pause: nothing new is started; with `stop`, the running conversation is stopped too. */
export function pauseMission(state, args, req, ctx) {
  ownerOnly(req, "pause a sprint mission");
  const mission = resolveMission(state, args.mission, req && req.session_id);
  if (isOver(state, mission)) throw new Error("mission " + mission.id + " is " + mission.status + ": there is nothing to pause");
  if (mission.status !== "paused") {
    mission.status = "paused";
    mission.reason = "user";
    note(mission, "Paused by the owner.", ctx);
  }
  if (args.stop === true && mission.inflight && mission.inflight.session_id) mission.stop_pending = true;
  return { mission: mission.id, status: mission.status, reason: mission.reason, phase: mission.phase, stopping: mission.stop_pending === true };
}

function agree(mission, sprint, by, ctx) {
  sprint.contract_status = "agreed";
  sprint.contract_agreed_at = iso(ctx.now());
  sprint.contract_agreed_by = by;
  sprint.status = "active";
  sprint.current_iteration = 1;
  sprint.evaluator_attempts = 0;
  mission.phase = "generating";
  mission.iteration = 1;
  note(mission, "Sprint " + sprint.n + " contract agreed (" + by + "): " + sprint.criteria.length + (sprint.criteria.length === 1 ? " criterion." : " criteria."), ctx);
}

function overBudget(mission) {
  return mission.budget_usd > 0 && mission.cumulative_cost_usd >= mission.budget_usd;
}

/**
 * sprint_resume, and the page's Resume and Confirm: a paused mission goes on, a mission that
 * waits for its contract to be confirmed gets it agreed, and a mission that ran out of rounds
 * goes on when it is given more. A budget that is spent has to be raised first. A role's coding
 * CLI or model profile can be changed on the way.
 */
export function resume(state, args, req, ctx) {
  ownerOnly(req, "resume a sprint mission");
  const mission = resolveMission(state, args.mission, req && req.session_id);
  if (mission.status === "done") throw new Error("mission " + mission.id + " is done: there is nothing to resume");
  if (args.budget_usd !== undefined) mission.budget_usd = Math.max(0, num(args.budget_usd, mission.budget_usd));
  if (args.max_iterations !== undefined) mission.max_iterations = clamp(Math.trunc(num(args.max_iterations, mission.max_iterations)), 1, LIMITS.maxIterations);
  // A role can be moved to another coding CLI or profile: the next conversation of it uses that.
  for (const role of ROLES) mission.roles[role] = roleChoice(args, role, mission.roles[role] || { coder: "", model_profile: "" });
  verifyEvidence(mission, ctx);
  if (mission.status === "running") return { mission: mission.id, status: "running", phase: mission.phase, note: "The mission is already running." };
  if (overBudget(mission)) {
    throw new Error("mission " + mission.id + " has spent " + money(mission.cumulative_cost_usd) + " of its " + money(mission.budget_usd) + " budget: pass a higher budget_usd (0 for no limit) to go on");
  }
  const sprint = sprintOf(mission);
  if (mission.status === "failed") {
    if (mission.reason !== "max_iterations" || !sprint) throw new Error("mission " + mission.id + " failed (" + mission.reason + "): it cannot be resumed");
    if (mission.max_iterations <= mission.iteration) {
      throw new Error("mission " + mission.id + " used its " + mission.max_iterations + " rounds on sprint " + sprint.n + ": pass a higher max_iterations to go on");
    }
    sprint.status = "active";
    mission.phase = "generating";
    mission.iteration += 1;
    sprint.current_iteration = mission.iteration;
    sprint.evaluator_attempts = 0;
  }
  const confirming = mission.status === "waiting_user" && mission.reason === "contract";
  mission.status = "running";
  mission.reason = "";
  mission.error = "";
  mission.attempts = 0;
  mission.retry_at = 0;
  mission.stop_pending = false;
  if (confirming && sprint && mission.phase === "contract") agree(mission, sprint, "user", ctx);
  else note(mission, "Resumed by the owner.", ctx);
  return { mission: mission.id, status: mission.status, phase: mission.phase, sprint: sprint ? sprint.n : 0, iteration: mission.iteration, confirmed_contract: confirming };
}

/** The page's Confirm: agrees the contract a mission waits on, and nothing else. */
export function confirm(state, args, req, ctx) {
  ownerOnly(req, "confirm a sprint contract");
  const mission = resolveMission(state, args.mission, req && req.session_id);
  if (mission.status !== "waiting_user" || mission.reason !== "contract") throw new Error("mission " + mission.id + " does not wait for a contract to be confirmed");
  return resume(state, { mission: mission.id }, req, ctx);
}

/** The page's Forget: takes a mission that is over, or paused, out of the state. */
export function forgetMission(state, args, req) {
  ownerOnly(req, "forget a sprint mission");
  const mission = resolveMission(state, args.mission, "");
  if (mission.status === "running" || mission.inflight) throw new Error("mission " + mission.id + " is still at work: pause it and let its conversation end first");
  forget(state, mission.id);
  return { forgotten: mission.id };
}

/**
 * sprint_write_artifact: the Planner's specification and sprint plan, and the Evaluator's grades.
 * An evaluation is taken only from the Evaluator of the round that is being graded, for that
 * sprint and that round: the Generator cannot grade itself, and a late Evaluator of an earlier
 * round cannot overwrite this one's.
 */
export function writeArtifact(state, args, req, ctx) {
  const toolSession = str(req && req.session_id);
  const kind = str(args.kind).trim().toLowerCase();
  if (!KINDS.includes(kind)) throw new Error('kind must be one of "spec", "sprints" or "evaluation"');
  const named = str(args.mission).trim();
  const mission = named ? state.missions[named] : missionOfCaller(state, toolSession) || (isOwnerCall(req) && state.newest ? state.missions[state.newest] : null);
  // A caller that is neither the owner nor one of a mission's own conversations learns nothing,
  // not even whether a mission exists.
  const caller = mission ? sessionOfCaller(mission, toolSession) : null;
  if (!caller && !isOwnerCall(req)) throw new Error("only the owner or a conversation of the mission can write a sprint artifact");
  if (!mission) throw new Error(named ? 'there is no sprint mission "' + named + '"' : "there is no sprint mission yet");
  if (args.content === undefined || args.content === null || args.content === "") throw new Error("content is required");

  if (kind === "spec") {
    if (caller && caller.role !== "planner") throw new Error("the specification is the Planner's: the " + caller.role + " cannot rewrite it");
    const text = typeof args.content === "string" ? args.content : JSON.stringify(args.content, null, 2);
    if (!text.trim()) throw new Error("content is empty");
    mission.spec = clip(text.trim(), LIMITS.spec);
    mission.updated_at = iso(ctx.now());
    return { ok: true, mission: mission.id, kind, characters: mission.spec.length, clipped: text.trim().length > LIMITS.spec };
  }

  if (kind === "sprints") {
    if (caller && caller.role !== "planner") throw new Error("the sprint plan is the Planner's: the " + caller.role + " cannot rewrite it");
    if (mission.phase !== "planning") throw new Error("mission " + mission.id + " is past planning: its sprint contract is locked");
    const parsed = parseLenient(args.content, "sprints");
    const plans = normalizeSprints(parsed.value, "");
    if (!plans.length) throw new Error('the sprint plan has no sprint: write {"sprints":[{"title":…,"description":…,"criteria":[{"id":…,"description":…,"threshold":70,"weight":1}]}]}');
    mission.plan = plans;
    mission.plan_source = caller ? "planner" : "owner";
    if (isObject(parsed.value) && typeof parsed.value.spec === "string" && parsed.value.spec.trim() && !mission.spec) mission.spec = clip(parsed.value.spec.trim(), LIMITS.spec);
    mission.updated_at = iso(ctx.now());
    return { ok: true, mission: mission.id, kind, sprints: plans.length, criteria: plans.reduce((n, p) => n + p.criteria.length, 0), repaired: parsed.repaired };
  }

  // An evaluation.
  const inflight = mission.inflight;
  if (!caller || caller.role !== "evaluator" || !inflight || inflight.role !== "evaluator" || inflight.session_id !== caller.session_id) {
    throw new Error("an evaluation is taken only from the Evaluator of the round that is being graded" + (caller ? ", not from the " + caller.role + " of sprint " + caller.sprint + " round " + caller.iteration : ""));
  }
  const sprint = mission.sprints[inflight.sprint - 1];
  const sprintN = args.sprint === undefined ? inflight.sprint : Math.trunc(num(args.sprint, 0));
  const iteration = args.iteration === undefined ? inflight.iteration : Math.trunc(num(args.iteration, 0));
  if (!sprint || sprintN !== inflight.sprint || iteration !== inflight.iteration) {
    throw new Error("this Evaluator grades sprint " + inflight.sprint + " round " + inflight.iteration + ", not sprint " + sprintN + " round " + iteration);
  }
  const parsed = parseLenient(args.content, "grades");
  const evaluation = normalizeEvaluation(parsed.value, sprint.criteria);
  if (!evaluation.graded) throw new Error("the evaluation grades none of the contract's criteria: grade " + sprint.criteria.map((c) => c.id).join(", "));
  sprint.evaluations[String(iteration)] = { ...evaluation, iteration, source: "tool", session_id: caller.session_id, written_at: iso(ctx.now()) };
  mission.updated_at = iso(ctx.now());
  const missing = sprint.criteria.filter((c) => !isObject(parsed.value) || !normalizeEvaluationHas(parsed.value, c.id)).map((c) => c.id);
  return {
    ok: true,
    mission: mission.id,
    kind,
    sprint: sprint.n,
    iteration,
    overall_passed: evaluation.overall_passed,
    weighted_score: evaluation.weighted_score,
    ungraded: missing,
    note: missing.length ? "Criteria without a grade count as 0: write the evaluation again with every criterion." : "Recorded. End your turn now.",
  };
}

function normalizeEvaluationHas(value, id) {
  const given = Array.isArray(value.grades) ? value.grades : Array.isArray(value.criteria) ? value.criteria : [];
  return given.some((g) => isObject(g) && slug(g.criterion_id || g.id || g.criterion) === id);
}

// ---------------------------------------------------------------------------------------------
// What the tools answer

function sessionView(s) {
  return { role: s.role, sprint: s.sprint, iteration: s.iteration, session_id: s.session_id, state: s.state || "", cost_usd: s.cost_usd || 0 };
}

function sprintView(sprint, full) {
  const rounds = Object.keys(sprint.evaluations).map(Number).sort((a, b) => a - b);
  const last = rounds.length ? sprint.evaluations[String(rounds[rounds.length - 1])] : null;
  const view = {
    n: sprint.n,
    title: sprint.title,
    status: sprint.status,
    contract_status: sprint.contract_status,
    iteration: sprint.current_iteration,
    criteria: sprint.criteria.length,
    last_evaluation: last ? { iteration: last.iteration, overall_passed: last.overall_passed, weighted_score: last.weighted_score } : null,
  };
  if (full) {
    view.description = sprint.description;
    view.criteria = sprint.criteria;
    view.evaluations = rounds.map((n) => sprint.evaluations[String(n)]);
  }
  return view;
}

export function missionView(mission, full) {
  const view = {
    mission: mission.id,
    title: mission.title,
    phase: mission.phase,
    status: mission.status,
    reason: mission.reason,
    error: mission.error,
    sprint: mission.sprints.length ? mission.current_sprint + 1 : 0,
    sprints_total: mission.sprints.length,
    iteration: mission.iteration,
    max_iterations: mission.max_iterations,
    cumulative_cost_usd: mission.cumulative_cost_usd,
    budget_usd: mission.budget_usd,
  };
  if (full) {
    view.goal = clip(mission.goal, 1000);
    view.workspace_dir = mission.workspace_dir;
    view.work_dir = mission.work_dir;
    view.confirm_contract = mission.confirm_contract;
    view.plan_error = mission.plan_error;
    view.running = mission.inflight ? { role: mission.inflight.role, sprint: mission.inflight.sprint, iteration: mission.inflight.iteration, session_id: mission.inflight.session_id } : null;
    view.sprints = mission.sprints.map((s) => sprintView(s, true));
    view.sessions = mission.sessions.map(sessionView);
    view.spec_characters = mission.spec.length;
  } else {
    view.sprints = mission.sprints.map((s) => sprintView(s, false));
  }
  return view;
}

/** sprint_status: the mission asked for (or the newest) in full, and the others in a line each. */
export function status(state, args, req) {
  ownerOnly(req, "read sprint missions");
  if (!state.order.length) return { missions: [], note: "There is no sprint mission yet. Start one with sprint_start." };
  const mission = resolveMission(state, args.mission, req && req.session_id);
  const out = { mission: missionView(mission, true), missions: [] };
  if (args.spec === true) out.spec = mission.spec;
  for (let i = state.order.length - 1; i >= 0; i--) {
    const m = state.missions[state.order[i]];
    out.missions.push({ mission: m.id, title: m.title, phase: m.phase, status: m.status, reason: m.reason, cumulative_cost_usd: m.cumulative_cost_usd });
  }
  if (state.service.error) out.service_error = state.service.error;
  return out;
}

// ---------------------------------------------------------------------------------------------
// What each conversation is told

function contractJSON(sprint) {
  return JSON.stringify(
    { sprint: sprint.n, title: sprint.title, description: sprint.description, status: sprint.contract_status, criteria: sprint.criteria },
    null,
    2,
  );
}

function specFor(mission) {
  const spec = mission.spec.trim();
  if (!spec) return "(The Planner wrote no specification. The goal is the specification.)\n\n" + mission.goal;
  return spec.length > LIMITS.specInBrief ? spec.slice(0, LIMITS.specInBrief) + "\n…(the specification is cut here)" : spec;
}

/**
 * How a Planner or an Evaluator hands its work in. On the agent's engine it has the plugin's tool.
 * In a coding CLI (`viaReply`) it has not: what it found is read from the end of its final reply.
 */
function handIn(viaReply, what) {
  return viaReply
    ? "This conversation runs in a coding CLI, which does not have that tool: do not look for it. End your final reply with " + what + "."
    : "If you do not have that tool, end your final reply with " + what + ".";
}

/**
 * Where a Generator builds. Before the mission has a place of its own and a new worktree is asked
 * for, the place does not exist yet: the runtime makes it for the conversation, so the brief names
 * the conversation's own workspace and not the folder the worktree is made from.
 */
function buildPlace(mission) {
  if (mission.work_dir) return "Workspace: " + mission.work_dir + ". Build here; the work of earlier sprints and rounds is in it.";
  if (mission.worktree === "new") {
    const from = mission.workspace_dir ? "of " + mission.workspace_dir : "of the mission's workspace";
    return (
      "Workspace: the workspace of this conversation, a fresh Git worktree " +
      from +
      " that the host made for this mission. It is your working directory (a [Worktree: …] note names it when there is one). Build there, and only there" +
      (mission.workspace_dir ? ": " + mission.workspace_dir + " itself is the original and must stay as it is." : ".")
    );
  }
  return "Workspace: " + (mission.workspace_dir || "(this conversation's workspace)") + ". Build here; the work of earlier sprints and rounds is in it.";
}

export function plannerBrief(mission, viaReply) {
  const lines = [
    'You are the Planner of the sprint mission "' + mission.title + '" (' + mission.id + ").",
    "Workspace: " + (mission.workspace_dir || "(this conversation's workspace)") + ". Read it; change nothing in it.",
    "",
    "The goal:",
    mission.goal,
    "",
  ];
  if (mission.user_criteria.length) {
    lines.push("The owner's acceptance criteria. Keep every one, with its id, in the sprint it belongs to, as \"source\": \"user\", and do not lower its threshold:");
    for (const c of mission.user_criteria) lines.push("- " + c.id + " (threshold " + c.threshold + ", weight " + c.weight + "): " + c.description);
    lines.push("");
  }
  if (mission.caller_sprints.length) {
    lines.push("The owner proposed these sprints. Keep their order and their criteria; you may sharpen them and add criteria of your own:");
    lines.push(JSON.stringify({ sprints: mission.caller_sprints }, null, 2));
    lines.push("");
  }
  lines.push(
    "Do two things, then end your turn.",
    "",
    "1. Write the specification: what is to be built, for whom, the behaviour in the ordinary case and in the edge cases, what is out of scope, and how the result is checked. Give it with " +
      WRITE_TOOL +
      ' { "mission": "' +
      mission.id +
      '", "kind": "spec", "content": "<markdown>" }.',
    "2. Write the sprint plan: at most " +
      LIMITS.sprints +
      " sprints in the order they are built, each small enough to finish and verify on its own, each with at most " +
      LIMITS.criteria +
      " acceptance criteria that a stranger can check by running commands. Give it with " +
      WRITE_TOOL +
      ' { "mission": "' +
      mission.id +
      '", "kind": "sprints", "content": "<JSON as text>" } where the JSON is:',
    '{"sprints":[{"title":"…","description":"…","criteria":[{"id":"short-id","description":"what must be true, and how it is checked","threshold":70,"weight":1,"source":"planner"}]}]}',
    "",
    "A criterion's threshold is the score from 0 to 100 it must reach to pass (70 unless it should be stricter); its weight only orders what matters more.",
    handIn(viaReply, "the specification, then the sprint plan as one ```json block"),
  );
  return lines.join("\n");
}

function failedFeedback(sprint, evaluation) {
  const lines = ["The Evaluator's verdict on round " + evaluation.iteration + " (failed, weighted score " + evaluation.weighted_score + "):"];
  for (const g of evaluation.grades) {
    const c = sprint.criteria.find((x) => x.id === g.criterion_id);
    lines.push("- " + g.criterion_id + ": " + g.score + "/" + g.threshold + (g.passed ? " passed" : " FAILED") + (c ? " — " + c.description : ""));
    if (!g.passed) lines.push("  Evidence: " + g.evidence);
  }
  if (evaluation.feedback_summary) lines.push("", "Feedback: " + evaluation.feedback_summary);
  return lines.join("\n");
}

export function generatorBrief(mission, sprint, iteration) {
  const lines = [
    'You are the Generator of the sprint mission "' + mission.title + '" (' + mission.id + "): sprint " + sprint.n + " of " + mission.sprints.length + ", round " + iteration + " of at most " + mission.max_iterations + ".",
    buildPlace(mission),
    "",
    "Build what this sprint's contract asks, and test it by running it. A separate Evaluator, who sees neither this conversation nor your reasoning, will then run its own checks in the workspace and grade every criterion from 0 to 100: only what is really there and really works counts.",
    "",
    "The specification:",
    specFor(mission),
    "",
    "The sprint contract (agreed; its criteria do not change):",
    contractJSON(sprint),
    "",
  ];
  const before = sprint.evaluations[String(iteration - 1)];
  if (iteration > 1 && isObject(before) && Array.isArray(before.grades)) {
    lines.push(failedFeedback(sprint, before), "", "Fix what failed without breaking what passed.", "");
  } else if (iteration > 1) {
    lines.push("The round before this one did not pass. Its evaluation is not at hand: check every criterion yourself.", "");
  }
  lines.push("Do not push, deploy, or change anything outside the workspace. End with a short account of what you changed and how to run it.");
  return lines.join("\n");
}

export function evaluatorBrief(mission, sprint, iteration, viaReply) {
  const ids = sprint.criteria.map((c) => c.id);
  return [
    'You are the Evaluator of the sprint mission "' + mission.title + '" (' + mission.id + "): sprint " + sprint.n + " of " + mission.sprints.length + ", round " + iteration + ".",
    "Workspace: " + (mission.work_dir || mission.workspace_dir || "(this conversation's workspace)") + ".",
    "",
    "Someone else built this sprint. You do not see how, and you take nothing on trust: verify each criterion of the contract yourself, by reading the code and by running real commands (the build, the tests, the program itself) in the workspace. Do not fix anything and do not change the work; a file you need for a check goes outside the workspace or is removed again.",
    "",
    "The specification:",
    specFor(mission),
    "",
    "The sprint contract:",
    contractJSON(sprint),
    "",
    "Grade every criterion (" + ids.join(", ") + ") with a score from 0 to 100 and the evidence for it: the command you ran and what it printed, or the file and line. A criterion you could not verify scores low, not average. A criterion passes when its score reaches its threshold; the sprint passes only when every criterion does.",
    "",
    "Then record the evaluation with " +
      WRITE_TOOL +
      ' { "mission": "' +
      mission.id +
      '", "kind": "evaluation", "sprint": ' +
      sprint.n +
      ', "iteration": ' +
      iteration +
      ', "content": "<JSON as text>" } where the JSON is:',
    '{"grades":[{"criterion_id":"' + (ids[0] || "id") + '","score":0,"passed":false,"evidence":"…"}],"overall_passed":false,"feedback_summary":"what must change for the criteria that failed"}',
    "",
    handIn(viaReply, "that JSON as one ```json block") + " Then end your turn.",
  ].join("\n");
}

const ROLE_TITLE = { planner: "Planner", generator: "Generator", evaluator: "Evaluator" };

/**
 * The role a conversation is started in. The Planner and the Evaluator are tool-limited roles, and
 * the runtime refuses a tool-limited role for a coding CLI, whose own tools it cannot limit. So
 * with a coding CLI they take the `-cli` variant of their role: the same instructions, no tool
 * list. The Generator's role limits no tool and is the same on every backend.
 */
export function roleFor(mission, role) {
  const choice = (mission.roles && mission.roles[role]) || {};
  return "plugin:" + PLUGIN + "/" + role + (choice.coder && role !== "generator" ? "-cli" : "");
}

/** Whether a failed start says that the workspace is no Git repository, and nothing else: the one failure a mission answers by building in the workspace itself. */
export function isNotGitRepository(error) {
  const text = str(error);
  if (/worktree add failed/i.test(text)) return false;
  return /workspace\s+".*"\s+is not a git repository/i.test(text) || /worktree=new needs a git workspace/i.test(text);
}

/** The request that starts the conversation a mission needs next. */
export function createRequest(mission, item) {
  const sprint = mission.sprints[item.sprint - 1];
  const choice = mission.roles[item.role] || {};
  const viaReply = !!choice.coder;
  const req = {
    title: clip(mission.title, 60) + " · " + (item.role === "planner" ? "Planner" : "S" + item.sprint + " R" + item.iteration + " " + ROLE_TITLE[item.role]),
    role: roleFor(mission, item.role),
    worktree: "inherit",
    attach_plugins: [PLUGIN],
  };
  const workspace = item.role === "planner" ? mission.workspace_dir : mission.work_dir || mission.workspace_dir;
  if (workspace) req.workspace = workspace;
  if (item.role === "generator" && !mission.work_dir && mission.worktree === "new") req.worktree = "new";
  if (choice.coder) req.coder = choice.coder;
  else if (choice.model_profile) req.model_profile = choice.model_profile;
  if (item.role === "planner") req.task = plannerBrief(mission, viaReply);
  else if (item.role === "generator") req.task = generatorBrief(mission, sprint, item.iteration);
  else req.task = evaluatorBrief(mission, sprint, item.iteration, viaReply);
  return req;
}

// ---------------------------------------------------------------------------------------------
// The state machine

/**
 * A sprint counts as passed only on evidence: a stored evaluation of it that says it passed and
 * grades every criterion at or over its threshold. A sprint marked passed without one is put back
 * to pending and the mission goes back to it; a mission that had been called done is paused, so
 * that nothing is spent before the owner has seen it. Returns the sprints it put back.
 */
export function verifyEvidence(mission, ctx) {
  const reset = [];
  for (const sprint of mission.sprints) {
    if (sprint.status !== "passed") continue;
    const proof = Object.keys(sprint.evaluations).some((key) => evaluationProvesPass(sprint.evaluations[key], sprint.criteria));
    if (proof) continue;
    sprint.status = "pending";
    sprint.passed_iteration = 0;
    sprint.current_iteration = 0;
    sprint.evaluator_attempts = 0;
    reset.push(sprint.n);
  }
  if (!reset.length) return reset;
  const first = reset[0] - 1;
  const wasDone = mission.status === "done";
  if (mission.current_sprint > first || wasDone || mission.phase === "done") {
    mission.current_sprint = first;
    mission.iteration = 0;
    mission.phase = "contract";
    // What runs for a later sprint is no longer what the mission is at.
    if (mission.inflight && mission.inflight.sprint !== first + 1) mission.inflight = null;
  }
  note(mission, "Sprint " + reset.join(", ") + " was marked passed without an evaluation that proves it: put back to pending.", ctx);
  if (wasDone) {
    mission.status = "paused";
    mission.reason = "evidence";
  }
  return reset;
}

function recordSession(mission, key) {
  return mission.sessions.find((s) => s.session_id === key) || null;
}

function isSettled(status, startedAt, now) {
  if (!status || status.exists === false) return false;
  const state = status.state || "idle";
  if (state === "done" || state === "error") return true;
  return state === "idle" && now - startedAt >= TIMES.idleGraceMs;
}

/** The conversations the service asks the runtime about: those of missions that are not over, and whatever still runs. */
export function sessionsToAsk(state) {
  const out = [];
  for (const id of state.order) {
    const m = state.missions[id];
    const over = isOver(state, m);
    for (const s of m.sessions) {
      if (!s.session_id || out.includes(s.session_id)) continue;
      if (!over || s.state === "running" || s.state === "waiting" || (m.inflight && m.inflight.session_id === s.session_id)) out.push(s.session_id);
    }
  }
  return out;
}

/** The conversations that have just ended and whose last reply may hold what a tool call did not write. */
export function repliesToRead(state, statuses, now) {
  const out = [];
  for (const id of state.order) {
    const m = state.missions[id];
    const f = m.inflight;
    if (!f || !f.session_id || f.role === "generator") continue;
    if (isSettled(statuses[f.session_id], f.started_at || 0, now)) out.push(f.session_id);
  }
  return out;
}

function applyUsage(mission, statuses) {
  let total = num(mission.archived_cost_usd, 0);
  for (const s of mission.sessions) {
    const st = statuses[s.session_id];
    if (st) {
      if (st.exists === false) {
        s.state = "missing";
      } else {
        s.state = st.state || "idle";
        s.waiting = s.state === "waiting" ? clip(str(st.ask_summary) || str(st.waiting_kind), 200) : "";
        if (st.usage && typeof st.usage.cost_usd === "number" && st.usage.cost_usd >= 0) s.cost_usd = st.usage.cost_usd;
        if (st.usage && typeof st.usage.total_tokens === "number") s.tokens = st.usage.total_tokens;
      }
    }
    total += num(s.cost_usd, 0);
  }
  mission.cumulative_cost_usd = Math.round(total * 1e6) / 1e6;
}

function defaultPlan(mission) {
  return [{ title: titleFrom(mission.goal), description: clip(mission.goal, LIMITS.description), criteria: [] }];
}

/** The Planner's conversation has ended: the plan becomes sprints, from the best source there is. Never leaves the mission without a sprint. */
function applyPlan(mission, status, reply, ctx) {
  let plans = Array.isArray(mission.plan) && mission.plan.length ? mission.plan : null;
  let source = plans ? mission.plan_source || "planner" : "";
  let problem = "";
  if (!plans) {
    if (status && status.state === "error") problem = "The Planner's conversation ended in an error.";
    if (reply.trim()) {
      try {
        const parsed = parseLenient(reply, "sprints");
        const read = normalizeSprints(parsed.value, "");
        if (read.length) {
          plans = read;
          source = "planner reply";
          problem = "";
          if (!mission.spec && isObject(parsed.value) && typeof parsed.value.spec === "string") mission.spec = clip(parsed.value.spec.trim(), LIMITS.spec);
        } else {
          problem = "The Planner's reply had JSON, but no sprint in it.";
        }
      } catch (err) {
        if (!problem) problem = "The Planner's sprint plan could not be read: " + errorText(err) + ".";
      }
    } else if (!problem) {
      problem = "The Planner wrote no sprint plan.";
    }
  }
  if (!plans && mission.caller_sprints.length) {
    plans = mission.caller_sprints;
    source = "owner";
  }
  if (!plans) {
    plans = defaultPlan(mission);
    source = "default";
  }
  if (!mission.spec.trim() && reply.trim() && source === "planner reply") {
    // What the Planner said before its plan is the specification it did not record.
    const cut = reply.search(/```|\{\s*"sprints"/);
    const prose = (cut > 0 ? reply.slice(0, cut) : "").trim();
    if (prose.length > 80) mission.spec = clip(prose, LIMITS.spec);
  }
  mission.plan_error = problem ? clip(problem + (source === "owner" ? " The owner's sprints are used." : source === "default" ? " One sprint was made from the goal." : ""), LIMITS.error) : "";
  mission.plan_source = source;
  mission.plan = null;
  mission.sprints = buildSprints(plans, mission.user_criteria, mission.caller_sprints);
  mission.current_sprint = 0;
  mission.iteration = 0;
  mission.phase = "contract";
  note(mission, "Planned " + mission.sprints.length + " sprint" + (mission.sprints.length === 1 ? "" : "s") + " (from: " + source + ")." + (problem ? " " + problem : ""), ctx);
}

function applyEvaluation(mission, sprint, inflight, status, reply, ctx) {
  const key = String(inflight.iteration);
  let evaluation = sprint.evaluations[key];
  // Only what this round's Evaluator wrote, after it was started, is read.
  if (!isObject(evaluation) || evaluation.session_id !== inflight.session_id) {
    evaluation = null;
    delete sprint.evaluations[key];
    if (reply.trim()) {
      try {
        const parsed = parseLenient(reply, "grades");
        const read = normalizeEvaluation(parsed.value, sprint.criteria);
        if (read.graded) evaluation = { ...read, iteration: inflight.iteration, source: "reply", session_id: inflight.session_id, written_at: iso(ctx.now()) };
      } catch (_) {
        // no evaluation in the reply
      }
    }
  }
  if (!evaluation) {
    sprint.evaluator_attempts = (sprint.evaluator_attempts || 0) + 1;
    const why = status && status.state === "error" ? "The Evaluator's conversation ended in an error" : "The Evaluator ended without a readable evaluation";
    if (sprint.evaluator_attempts >= LIMITS.evaluatorAttempts) {
      sprint.evaluator_attempts = 0;
      pause(mission, "evaluator", why + " " + LIMITS.evaluatorAttempts + " times for sprint " + sprint.n + " round " + inflight.iteration + ". Resume to try again.", ctx);
    } else {
      note(mission, why + ": a fresh Evaluator grades round " + inflight.iteration + " again.", ctx);
    }
    return;
  }
  sprint.evaluations[key] = evaluation;
  sprint.evaluator_attempts = 0;
  if (evaluation.overall_passed) {
    sprint.status = "passed";
    sprint.passed_iteration = inflight.iteration;
    note(mission, "Sprint " + sprint.n + " passed in round " + inflight.iteration + " (weighted score " + evaluation.weighted_score + ").", ctx);
    if (mission.current_sprint + 1 < mission.sprints.length) {
      mission.current_sprint += 1;
      mission.iteration = 0;
      mission.phase = "contract";
    } else {
      mission.phase = "done";
      mission.status = "done";
      mission.reason = "";
      note(mission, "Every sprint passed: the mission is done.", ctx);
    }
    return;
  }
  const failed = evaluation.grades.filter((g) => !g.passed).map((g) => g.criterion_id);
  note(mission, "Sprint " + sprint.n + " round " + inflight.iteration + " failed: " + failed.join(", ") + ".", ctx);
  if (inflight.iteration >= mission.max_iterations) {
    sprint.status = "failed";
    mission.phase = "failed";
    mission.status = "failed";
    mission.reason = "max_iterations";
    note(mission, "Sprint " + sprint.n + " did not pass in " + mission.max_iterations + " rounds.", ctx);
    return;
  }
  mission.iteration = inflight.iteration + 1;
  sprint.current_iteration = mission.iteration;
  mission.phase = "generating";
}

function applySettle(mission, status, reply, ctx) {
  const inflight = mission.inflight;
  mission.inflight = null;
  mission.stop_pending = false;
  const rec = recordSession(mission, inflight.session_id);
  if (rec) {
    rec.settled_at = iso(ctx.now());
    rec.summary = clip(str(status && status.last_reply).trim(), LIMITS.summary);
  }
  if (inflight.role === "planner") {
    if (mission.phase === "planning") applyPlan(mission, status, reply, ctx);
    return;
  }
  const sprint = mission.sprints[inflight.sprint - 1];
  // A conversation of a sprint or a round the mission has left changes nothing.
  if (!sprint || inflight.sprint !== mission.current_sprint + 1 || inflight.iteration !== mission.iteration) return;
  if (inflight.role === "generator") {
    if (mission.phase !== "generating") return;
    if (status && status.state === "error") {
      pause(mission, "generator", "The Generator's conversation ended in an error (sprint " + sprint.n + " round " + inflight.iteration + "). Resume to run the round again.", ctx);
      return;
    }
    mission.phase = "evaluating";
    note(mission, "Sprint " + sprint.n + " round " + inflight.iteration + " built: to the Evaluator.", ctx);
    return;
  }
  if (mission.phase === "evaluating") applyEvaluation(mission, sprint, inflight, status, reply, ctx);
}

/** What a mission needs started next, or null. Changes the mission where a step needs no conversation. */
function nextStep(mission, ctx) {
  if (mission.phase === "contract") {
    const sprint = sprintOf(mission);
    if (!sprint) {
      mission.sprints = buildSprints(defaultPlan(mission), mission.user_criteria, mission.caller_sprints);
      return nextStep(mission, ctx);
    }
    if (sprint.status === "passed") {
      // Already proven: on to the next one.
      if (mission.current_sprint + 1 < mission.sprints.length) {
        mission.current_sprint += 1;
        return nextStep(mission, ctx);
      }
      mission.phase = "done";
      mission.status = "done";
      mission.reason = "";
      note(mission, "Every sprint passed: the mission is done.", ctx);
      return null;
    }
    if (sprint.contract_status !== "agreed" && mission.confirm_contract) {
      mission.status = "waiting_user";
      mission.reason = "contract";
      note(mission, "Sprint " + sprint.n + " contract waits for the owner's confirmation.", ctx);
      return null;
    }
    agree(mission, sprint, sprint.contract_status === "agreed" ? "kept" : "auto", ctx);
  }
  if (mission.phase === "planning") return { role: "planner", sprint: 0, iteration: 0 };
  const sprint = sprintOf(mission);
  if (!sprint) return null;
  if (mission.phase === "generating") return { role: "generator", sprint: sprint.n, iteration: mission.iteration };
  if (mission.phase === "evaluating") return { role: "evaluator", sprint: sprint.n, iteration: mission.iteration };
  return null;
}

/**
 * The part of a round that only changes the state. Writes down what the runtime says about the
 * missions' conversations and what they cost, moves every mission whose conversation has ended,
 * pauses the ones that have spent their budget, and returns what is to be asked of the runtime:
 * `spawns` (at most one for a mission, and none while one of its conversations is in flight) and
 * `stops`.
 */
export function advance(state, statuses, replies, statusOk, ctx) {
  const todo = { spawns: [], stops: [] };
  const now = ctx.now();
  for (const id of state.order) {
    const mission = state.missions[id];
    verifyEvidence(mission, ctx);
    if (statusOk) applyUsage(mission, statuses);

    let inflight = mission.inflight;
    if (inflight && !inflight.session_id) {
      // A start that was never answered (the service was stopped in the middle of it).
      mission.inflight = inflight = null;
    }
    if (inflight && statusOk) {
      const st = statuses[inflight.session_id];
      if (st && st.exists === false) {
        mission.inflight = null;
        mission.stop_pending = false;
        if (!isOver(state, mission)) pause(mission, "conversation_missing", "The " + ROLE_TITLE[inflight.role] + "'s conversation no longer exists. Resume to start a new one.", ctx);
      } else if (isSettled(st, inflight.started_at || 0, now)) {
        const reply = str(replies[inflight.session_id]) || str(st.last_reply);
        applySettle(mission, st, reply, ctx);
      } else if (mission.stop_pending) {
        todo.stops.push({ mission: id, session_id: inflight.session_id });
      }
    }
    if (mission.status !== "running") continue;
    if (overBudget(mission)) {
      pause(mission, "budget", "The mission has spent " + money(mission.cumulative_cost_usd) + " of its " + money(mission.budget_usd) + " budget.", ctx);
      continue;
    }
    if (mission.inflight) continue;
    if (mission.retry_at && now < mission.retry_at) continue;
    const step = nextStep(mission, ctx);
    if (!step || mission.status !== "running") continue;
    if (step.role === "evaluator") {
      // The round's evaluation is written by the Evaluator that is started now, or not at all.
      const sprint = mission.sprints[step.sprint - 1];
      delete sprint.evaluations[String(step.iteration)];
    }
    mission.inflight = { ...step, token: ctx.id(), session_id: "", requested_at: now, started_at: 0 };
    todo.spawns.push({ mission: id, token: mission.inflight.token });
  }
  return todo;
}

/** Writes down the answer to a start: the conversation, or the failure and when to try again. */
export function applySpawn(state, item, result, error, ctx) {
  const mission = state.missions[item.mission];
  if (!mission || !mission.inflight || mission.inflight.token !== item.token) return;
  const inflight = mission.inflight;
  const now = ctx.now();
  if (error || !result || !result.session_id) {
    mission.inflight = null;
    mission.attempts = (mission.attempts || 0) + 1;
    const message = "The " + ROLE_TITLE[inflight.role] + "'s conversation could not be started: " + (error || "the runtime gave no session");
    if (mission.attempts >= LIMITS.createAttempts) {
      mission.attempts = 0;
      mission.retry_at = 0;
      pause(mission, "error", message + ". Resume to try again.", ctx);
    } else {
      mission.error = clip(message, LIMITS.error);
      mission.retry_at = now + Math.min(TIMES.retryMaxMs, TIMES.retryBaseMs * Math.pow(2, mission.attempts - 1));
      mission.updated_at = iso(now);
    }
    return;
  }
  inflight.session_id = result.session_id;
  inflight.started_at = now;
  mission.attempts = 0;
  mission.retry_at = 0;
  mission.error = "";
  if (item.note) mission.worktree_note = clip(item.note, LIMITS.error);
  if (inflight.role === "generator" && !mission.work_dir) {
    mission.work_dir = str(result.workspace_dir) || mission.workspace_dir;
    if (item.note) mission.worktree = "inherit";
  }
  mission.sessions.push({
    role: inflight.role,
    sprint: inflight.sprint,
    iteration: inflight.iteration,
    session_id: result.session_id,
    topic_id: str(result.topic_id),
    tool_session: toolSessionFor(result.session_id),
    state: "running",
    cost_usd: 0,
    started_at: iso(now),
  });
  if (mission.sessions.length > 120) mission.sessions.splice(0, mission.sessions.length - 120).forEach((old) => (mission.archived_cost_usd = num(mission.archived_cost_usd, 0) + num(old.cost_usd, 0)));
  note(mission, ROLE_TITLE[inflight.role] + " started" + (inflight.sprint ? " for sprint " + inflight.sprint + " round " + inflight.iteration : "") + ".", ctx);
}

export function applyStop(state, item, error, ctx) {
  const mission = state.missions[item.mission];
  if (!mission) return;
  mission.stop_pending = false;
  if (error) mission.error = clip("The running conversation could not be stopped: " + error, LIMITS.error);
  else note(mission, "The running conversation was stopped.", ctx);
}

function lastAssistantText(read) {
  const messages = read && Array.isArray(read.messages) ? read.messages : [];
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i] && messages[i].role === "assistant" && str(messages[i].text).trim()) return str(messages[i].text);
  }
  return "";
}

/**
 * One round of the service: asks the runtime about the missions' conversations, moves every
 * mission on, and starts or stops what that asks for. A call that fails is written on the mission
 * and tried again later, with a growing wait; nothing is started twice for one step.
 */
export async function tick(host, clock) {
  const now = clock && clock.now ? clock.now : () => Date.now();
  const before = await load(host);
  const asked = sessionsToAsk(before);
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
    for (const key of repliesToRead(before, statuses, now())) {
      try {
        replies[key] = lastAssistantText(await host.topics.read({ session_id: key, limit: 6 }));
      } catch (_) {
        // The status's last reply is used instead.
      }
    }
  }
  // Read again after the questions: a tool or the page may have written while they were asked.
  const todo = await mutate(
    host,
    (state, ctx) => {
      state.service.error = statusError ? clip("The sprint service could not ask about its conversations: " + statusError, LIMITS.error) : "";
      return advance(state, statuses, replies, !statusError, ctx);
    },
    clock,
  );

  for (const item of todo.stops) {
    let error = "";
    try {
      await host.topics.stop({ session_id: item.session_id });
    } catch (err) {
      error = errorText(err);
    }
    await mutate(host, (state, ctx) => applyStop(state, item, error, ctx), clock);
  }
  for (const item of todo.spawns) {
    const fresh = await load(host);
    const mission = fresh.missions[item.mission];
    if (!mission || !mission.inflight || mission.inflight.token !== item.token) continue;
    const req = createRequest(mission, mission.inflight);
    let result = null, error = "";
    try {
      result = await host.topics.create(req);
    } catch (err) {
      error = errorText(err);
      // A workspace that is no Git repository has no worktree to give: the Generator works in it,
      // and is told so. Any other failure (a worktree that could not be added to a repository,
      // Git missing, …) keeps the mission isolated: it is tried again and then paused, never
      // answered by building in the original.
      if (req.worktree === "new" && isNotGitRepository(error)) {
        try {
          result = await host.topics.create(createRequest({ ...mission, worktree: "inherit" }, mission.inflight));
          item.note = "A new worktree could not be made (" + error + "): the Generator works in the mission's workspace.";
          error = "";
        } catch (again) {
          error = errorText(again);
        }
      }
    }
    await mutate(host, (state, ctx) => applySpawn(state, item, result, error, ctx), clock);
  }
  return { asked: asked.length, spawns: todo.spawns.length, stops: todo.stops.length };
}
