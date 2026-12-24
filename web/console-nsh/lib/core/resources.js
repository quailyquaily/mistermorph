import { cacheClear, cacheDrop, cacheEpoch, cachePeek, cacheRead, cacheWrite } from "./resource-cache.js";

const resourceCache = new Map();
const resourceInflight = new Map();
const resourceVersions = new Map();

function resourceKey(...parts) {
  return parts.map((part) => encodeURIComponent(String(part ?? ""))).join(":");
}

function normalizeResourceKey(value) {
  return String(value || "").trim();
}

function resourceVersion(key) {
  return resourceVersions.get(key) || 0;
}

function bumpResourceVersion(key) {
  resourceVersions.set(key, resourceVersion(key) + 1);
}

async function loadResource(key, loader, options = {}) {
  const normalizedKey = normalizeResourceKey(key);
  if (!normalizedKey) {
    throw new Error("missing resource key");
  }
  if (typeof loader !== "function") {
    throw new Error("missing resource loader");
  }

  const force = options.force === true;
  const cache = options.cache === true;
  if (force) {
    bumpResourceVersion(normalizedKey);
    resourceCache.delete(normalizedKey);
    resourceInflight.delete(normalizedKey);
  }
  if (!force && cache && resourceCache.has(normalizedKey)) {
    return resourceCache.get(normalizedKey);
  }

  const inflight = resourceInflight.get(normalizedKey);
  if (inflight) {
    return inflight;
  }

  const version = resourceVersion(normalizedKey);
  const promise = Promise.resolve()
    .then(loader)
    .then((value) => {
      if (cache && version === resourceVersion(normalizedKey)) {
        resourceCache.set(normalizedKey, value);
      }
      return value;
    })
    .finally(() => {
      if (resourceInflight.get(normalizedKey) === promise) {
        resourceInflight.delete(normalizedKey);
      }
    });

  resourceInflight.set(normalizedKey, promise);
  return promise;
}

/* ---------- the last answer, shown while the request runs again ---------- */

// What a page shows at once when it opens: the answer its request gave last time, from memory or
// (in the phone apps) from disk. The page still asks; the answer it gets replaces this one
// (lib/core/resource-cache.js).

/** The key's last answer if memory has it, without a request; undefined otherwise. */
function peekResource(key) {
  return cachePeek(normalizeResourceKey(key))?.value;
}

/** The key's last answer from memory, else from disk; undefined when there is none. */
async function readResource(key) {
  return (await cacheRead(normalizeResourceKey(key)))?.value;
}

/**
 * Keeps `value` (or what `value(previous)` returns) as the key's last answer: after a request,
 * or when a change the user made is known without one. Options are `cacheWrite`'s: `group`,
 * `eager`, `persist`.
 */
function writeResource(key, value, options = {}) {
  const normalizedKey = normalizeResourceKey(key);
  if (!normalizedKey) return;
  const next = typeof value === "function" ? value(cachePeek(normalizedKey)?.value) : value;
  if (next === undefined) return;
  cacheWrite(normalizedKey, next, options);
}

/** Changes when every last answer was forgotten (a logout, another account or server). */
function resourceEpoch() {
  return cacheEpoch();
}

function invalidateResource(keyOrPrefix = "") {
  const value = normalizeResourceKey(keyOrPrefix);
  if (!value) {
    for (const key of new Set([...resourceCache.keys(), ...resourceInflight.keys()])) {
      bumpResourceVersion(key);
    }
    resourceCache.clear();
    resourceInflight.clear();
    cacheClear();
    return;
  }
  cacheDrop(value);
  for (const key of new Set([...resourceCache.keys(), ...resourceInflight.keys()])) {
    if (key === value || key.startsWith(`${value}:`)) {
      bumpResourceVersion(key);
      resourceCache.delete(key);
      resourceInflight.delete(key);
    }
  }
}

export {
  invalidateResource,
  loadResource,
  peekResource,
  readResource,
  resourceEpoch,
  resourceKey,
  writeResource,
};
