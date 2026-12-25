// @ts-check
// Embedded JavaScript (`moejs` / QuickJS) zero-token memory module for `plugins/showcase`.
//
// Implements the full `assets/schema/morph-plugin-memory.d.ts` contract:
//   - `search(host, { scope, query, limit })`   (required: pre-turn recall + `memory_search` tool)
//   - `add(host, { scope, text })`              (optional: exposes `memory_save` tool)
//   - `ingest(host, { scope, session, messages })` (optional: async post-turn exchange capture)
//   - `forget(host, { scope, id })`             (optional: exposes `memory_forget` tool)
//
// All memories are strictly partitioned by `req.scope` ("owner", "contact-<id>", "group-<key>")
// inside `host.storage` (`<MORPH_PLUGIN_DATA>/memory_state.json`), and a sanitized summary is kept
// under `view` so `hooks/showcase.sh` can project live memory telemetry into the Canvas Playground.

/** @typedef {import("../../../assets/schema/morph-plugin-memory").Host} Host */
/** @typedef {import("../../../assets/schema/morph-plugin-memory").SearchRequest} SearchRequest */
/** @typedef {import("../../../assets/schema/morph-plugin-memory").AddRequest} AddRequest */
/** @typedef {import("../../../assets/schema/morph-plugin-memory").IngestRequest} IngestRequest */
/** @typedef {import("../../../assets/schema/morph-plugin-memory").ForgetRequest} ForgetRequest */

import { extractRememberFacts, scoreMemory } from "./scoring.js";

const MAX_PER_SCOPE = 100;
const MAX_VIEW_ITEMS = 30;
const MAX_INGEST_LOG = 15;

/**
 * @param {Host} host
 */
async function loadBuckets(host) {
  const raw = await host.storage.get("scopes");
  return raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
}

/**
 * @param {Host} host
 */
async function loadStats(host) {
  const raw = await host.storage.get("stats");
  const base = { searches: 0, adds: 0, forgets: 0, ingests: 0, last_scope: "", last_query: "" };
  return raw && typeof raw === "object" ? { ...base, ...raw } : base;
}

/**
 * Rebuilds the Canvas-friendly summary object in `memory_state.json` (`view` key).
 * @param {Host} host
 * @param {Record<string, Array<{id: string, text: string, ts: string, via: string}>>} buckets
 * @param {{searches: number, adds: number, forgets: number, ingests: number, last_scope: string, last_query: string}} stats
 * @param {Array<any>} [ingestedOverride]
 */
async function persistView(host, buckets, stats, ingestedOverride) {
  const ingested =
    ingestedOverride !== undefined
      ? ingestedOverride
      : (await host.storage.get("ingested")) || [];
  /** @type {Array<{id: string, scope: string, text: string, ts: string, via: string}>} */
  const flat = [];
  let total = 0;
  for (const scope of Object.keys(buckets).sort()) {
    const list = Array.isArray(buckets[scope]) ? buckets[scope] : [];
    total += list.length;
    for (const item of list) {
      flat.push({
        id: item.id,
        scope,
        text: item.text,
        ts: item.ts || "",
        via: item.via || "memory_save",
      });
    }
  }
  flat.sort((a, b) => String(b.ts).localeCompare(String(a.ts)));

  await host.storage.set("scopes", buckets);
  await host.storage.set("stats", stats);
  await host.storage.set("view", {
    updated_at: new Date().toISOString(),
    total_items: total,
    scope_count: Object.keys(buckets).filter((k) => Array.isArray(buckets[k]) && buckets[k].length > 0).length,
    searches: stats.searches,
    adds: stats.adds,
    forgets: stats.forgets,
    ingests: stats.ingests,
    last_scope: stats.last_scope,
    last_query: stats.last_query,
    items: flat.slice(0, MAX_VIEW_ITEMS),
    ingested: Array.isArray(ingested) ? ingested.slice(0, MAX_INGEST_LOG) : [],
  });
}

/**
 * Searches memories strictly within `req.scope`, ordered by relevance then recency.
 * @param {Host} host
 * @param {SearchRequest} req
 */
export async function search(host, req) {
  const scope = String(req.scope || "").trim();
  const query = String(req.query || "").trim();
  const limit = Math.max(1, Math.min(50, Number(req.limit) || 5));

  const buckets = await loadBuckets(host);
  const stats = await loadStats(host);
  stats.searches += 1;
  stats.last_scope = scope;
  stats.last_query = query.slice(0, 120);

  const list = Array.isArray(buckets[scope]) ? buckets[scope] : [];
  const scored = list
    .map((item, idx) => ({
      item,
      score: scoreMemory(item.text, query),
      idx,
    }))
    .filter((entry) => entry.score > 0)
    .sort((a, b) => (b.score !== a.score ? b.score - a.score : a.idx - b.idx))
    .slice(0, limit)
    .map((entry) => ({ id: String(entry.item.id), text: String(entry.item.text) }));

  await persistView(host, buckets, stats);
  return scored;
}

/**
 * Stores one explicit fact under `req.scope` (backing the `memory_save` tool).
 * @param {Host} host
 * @param {AddRequest} req
 */
export async function add(host, req) {
  const scope = String(req.scope || "").trim();
  const text = String(req.text || "").trim();
  if (!text) {
    throw new Error("memory text cannot be empty");
  }

  const buckets = await loadBuckets(host);
  const stats = await loadStats(host);
  const list = Array.isArray(buckets[scope]) ? [...buckets[scope]] : [];

  const existing = list.find((m) => m.text === text);
  if (existing) {
    stats.last_scope = scope;
    await persistView(host, buckets, stats);
    return { id: existing.id };
  }

  const id = "mem_" + host.crypto.randomHex(4);
  list.unshift({
    id,
    text,
    ts: new Date().toISOString(),
    via: "memory_save",
  });
  buckets[scope] = list.slice(0, MAX_PER_SCOPE);
  stats.adds += 1;
  stats.last_scope = scope;

  await persistView(host, buckets, stats);
  return { id };
}

/**
 * Receives a finished exchange in the background after the final reply is sent.
 * Records exchange telemetry and auto-distills explicit `Remember: ...` / `记住：...` lines.
 * @param {Host} host
 * @param {IngestRequest} req
 */
export async function ingest(host, req) {
  const scope = String(req.scope || "").trim();
  const session = String(req.session || "").trim();
  const messages = Array.isArray(req.messages) ? req.messages : [];

  const buckets = await loadBuckets(host);
  const stats = await loadStats(host);
  const list = Array.isArray(buckets[scope]) ? [...buckets[scope]] : [];
  const facts = extractRememberFacts(messages);

  for (const fact of facts) {
    if (!list.some((m) => m.text === fact)) {
      list.unshift({
        id: "mem_" + host.crypto.randomHex(4),
        text: fact,
        ts: new Date().toISOString(),
        via: "ingest",
      });
    }
  }
  if (facts.length > 0) {
    buckets[scope] = list.slice(0, MAX_PER_SCOPE);
  }

  const firstUser = messages.find((m) => m && m.role === "user");
  const preview = firstUser ? String(firstUser.content || "").trim().slice(0, 140) : "";
  const prevIngested = (await host.storage.get("ingested")) || [];
  const nextIngested = [
    {
      ts: new Date().toISOString(),
      scope,
      session,
      turns: messages.length,
      distilled: facts.length,
      preview,
    },
    ...(Array.isArray(prevIngested) ? prevIngested : []),
  ].slice(0, MAX_INGEST_LOG);

  await host.storage.set("ingested", nextIngested);
  stats.ingests += 1;
  stats.last_scope = scope;
  await persistView(host, buckets, stats, nextIngested);
}

/**
 * Deletes a memory by `req.id` strictly within `req.scope` (backing the `memory_forget` tool).
 * @param {Host} host
 * @param {ForgetRequest} req
 */
export async function forget(host, req) {
  const scope = String(req.scope || "").trim();
  const id = String(req.id || "").trim();
  const buckets = await loadBuckets(host);
  const stats = await loadStats(host);
  const list = Array.isArray(buckets[scope]) ? buckets[scope] : [];

  const next = list.filter((m) => m.id !== id);
  if (next.length === list.length) {
    throw new Error(`no memory with id "${id}" in scope "${scope}"`);
  }
  buckets[scope] = next;
  stats.forgets += 1;
  stats.last_scope = scope;
  await persistView(host, buckets, stats);
}
