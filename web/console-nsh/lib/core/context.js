import { currentLocale, localeState, translate } from "../i18n";
import { formatShortTimestamp } from "./time-format.js";
import { authState, authValid, endpointState } from "../stores";
import { CONSOLE_LOCAL_ENDPOINT_REF } from "./endpoints";
import { loadResource, resourceKey } from "./resources";
import { cacheClear } from "./resource-cache.js";
import { basePath as hostBasePath, deviceIdentity, isVisible, onUserActivity, origin as hostOrigin } from "../platform";
import { consoleFetch, openConsoleWebSocket } from "../e2eTransport";
import { ApiError, httpFailure, networkFailure } from "./request-error.js";
import { createSessionActivityTracker } from "./session-activity.js";

// Live bindings: configureApiBase() sets them from the host's boot data before the app mounts.
// API_BASE is absolute, since the app's frame has no origin of its own to resolve a path against.
let BASE_PATH = "/";
let API_BASE = "/api";
let WS_BASE = "";
// The console server's origin (`http://127.0.0.1:9080`), "" when the host gave none.
let ORIGIN = "";
const ENDPOINT_HEALTH_RETRY_MS = 500;
let endpointHealthRetry = 0;

function configureApiBase() {
  BASE_PATH = normalizeBasePath(hostBasePath());
  const origin = String(hostOrigin() || "").replace(/\/+$/, "");
  API_BASE = `${origin}${joinBasePath(BASE_PATH, "/api")}`;
  ORIGIN = origin;
  WS_BASE = origin.replace(/^http(s?):/i, "ws$1:");
}

const TASK_STATUS_META = [
  { titleKey: "status_all", value: "" },
  { titleKey: "status_queued", value: "queued" },
  { titleKey: "status_running", value: "running" },
  { titleKey: "status_pending", value: "pending" },
  { titleKey: "status_done", value: "done" },
  { titleKey: "status_failed", value: "failed" },
  { titleKey: "status_canceled", value: "canceled" },
];

function normalizeBasePath(raw) {
  let value = String(raw || "").trim();
  if (!value) {
    return "/";
  }
  if (!value.startsWith("/")) {
    value = `/${value}`;
  }
  value = value.replace(/\/+/g, "/").replace(/\/+$/, "");
  return value || "/";
}

function joinBasePath(basePath, suffix) {
  const base = normalizeBasePath(basePath);
  const tail = String(suffix || "").trim();
  if (!tail) {
    return base;
  }
  if (base === "/") {
    return tail.startsWith("/") ? tail : `/${tail}`;
  }
  return tail.startsWith("/") ? `${base}${tail}` : `${base}/${tail}`;
}

// Called when the console rejects the session token (401), so the app can send the user to log
// in. /auth/me is left to the router's guard, which checks the session on every navigation.
let authExpiredHandler = null;

function onAuthExpired(handler) {
  authExpiredHandler = typeof handler === "function" ? handler : null;
}

// `sentToken`: the session token the rejected request carried.
function handleUnauthorized(pathname, sentToken) {
  // A request of a session before this one (the person has logged in again since): its rejection
  // says nothing about the session there is now.
  if (sentToken !== authState.token) return;
  authState.clear();
  sessionActivity.markBaseline("");
  // The console no longer takes this session: what it answered before goes with it.
  cacheClear();
  if (pathname !== "/auth/me") {
    authExpiredHandler?.();
  }
}

const sessionActivity = createSessionActivityTracker({
  getAuth: () => authState,
  isVisible,
  applyExpiry: (token, expiresAt) => authState.applyExpiry(token, expiresAt),
  renew: () => apiFetch("/auth/renew", { method: "POST", body: {} }),
});

let sessionActivityStarted = false;

function startSessionActivity() {
  if (sessionActivityStarted) return;
  sessionActivityStarted = true;
  onUserActivity(() => sessionActivity.noteActivity());
}

function noteUserActivity() {
  return sessionActivity.noteActivity();
}

function markSessionBaseline(token) {
  sessionActivity.markBaseline(token);
}

function beginSessionLogout() {
  sessionActivity.beginLogout();
}

function endSessionLogout() {
  sessionActivity.endLogout();
}

async function apiFetch(pathname, options = {}) {
  const method = options.method || "GET";
  const headers = { ...(options.headers || {}) };
  const sentToken = authState.token;
  if (!options.noAuth && sentToken) {
    headers.Authorization = `Bearer ${sentToken}`;
  }
  let body = options.body;
  if (body !== undefined && body !== null && typeof body !== "string" && !isRawFetchBody(body)) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(body);
  }

  // What fails here is typed (./request-error.js): no answer at all is `kind: "network"`, an answer
  // that is not a success `kind: "http"` with its `status`.
  let resp;
  let raw;
  try {
    resp = await consoleFetch(`${API_BASE}${pathname}`, {
      method,
      headers,
      body,
      cache: "no-store",
    });
    raw = await resp.text();
  } catch (cause) {
    throw networkFailure(cause);
  }
  const parsed = raw ? safeJSON(raw, { error: raw }) : {};
  if (!resp.ok) {
    if (resp.status === 401 && !options.noAuth && resp.headers.get("X-MisterMorph-Proxy-Upstream") !== "1") {
      handleUnauthorized(pathname, sentToken);
    }
    throw httpFailure(resp.status, parsed);
  }
  return parsed;
}

/** The whole address of a console route (`/auth/config`), as `apiFetch` asks it. */
function apiURL(pathname) {
  return `${API_BASE}${pathname}`;
}

function isRawFetchBody(body) {
  return (
    body instanceof Blob ||
    body instanceof FormData ||
    body instanceof ArrayBuffer ||
    ArrayBuffer.isView(body) ||
    body instanceof URLSearchParams
  );
}

async function apiFetchBlob(pathname, options = {}) {
  const method = options.method || "GET";
  const headers = { ...(options.headers || {}) };
  const sentToken = authState.token;
  if (!options.noAuth && sentToken) {
    headers.Authorization = `Bearer ${sentToken}`;
  }

  const resp = await consoleFetch(`${API_BASE}${pathname}`, {
    method,
    headers,
    cache: options.cache || "no-store",
  });
  if (!resp.ok) {
    const raw = await resp.text();
    const parsed = raw ? safeJSON(raw, { error: raw }) : {};
    if (resp.status === 401 && !options.noAuth && resp.headers.get("X-MisterMorph-Proxy-Upstream") !== "1") {
      handleUnauthorized(pathname, sentToken);
    }
    const err = new Error(parsed.error || `HTTP ${resp.status}`);
    err.status = resp.status;
    throw err;
  }
  return resp.blob();
}

/**
 * What the console says of its own login (`GET /auth/config`): `password_required` is false for a
 * console without a password. The one source of that: the automatic login below and the login
 * page's password field both go by it.
 */
async function fetchConsoleAuthConfig() {
  return apiFetch("/auth/config", { noAuth: true });
}

/**
 * A session: the one held, or, from a console without a password, a new one. `manual` is a press of
 * Log in; without it (the router, the login page opening) a user who logged out by hand stays
 * logged out (`authState.loggedOut()`).
 */
async function ensureConsoleSession({ manual = false } = {}) {
  if (authValid.value) {
    return true;
  }
  if (!manual && authState.loggedOut()) {
    return false;
  }
  const authConfig = await fetchConsoleAuthConfig();
  if (authConfig?.password_required !== false) {
    return false;
  }
  const body = await apiFetch("/auth/login", {
    method: "POST",
    body: { device: deviceIdentity() },
    noAuth: true,
  });
  authState.token = typeof body.access_token === "string" ? body.access_token : "";
  authState.expiresAt = typeof body.expires_at === "string" ? body.expires_at : "";
  authState.account = typeof body.account === "string" ? body.account : "console";
  authState.save();
  sessionActivity.markBaseline(authState.token);
  return Boolean(authState.token);
}

async function fetchEndpoints() {
  const data = await apiFetch("/endpoints");
  const items = Array.isArray(data.items)
    ? data.items.map((item) => ({
        endpoint_ref: item && typeof item.endpoint_ref === "string" ? item.endpoint_ref : "",
        name: item && typeof item.name === "string" ? item.name : "",
        url: item && typeof item.url === "string" ? item.url : "",
        connected: toBool(item && item.connected, false),
        agent_name: item && typeof item.agent_name === "string" ? item.agent_name : "",
        mode: item && typeof item.mode === "string" ? item.mode : "",
        can_submit: toBool(item && item.can_submit, false),
        health_pending: toBool(item && item.health_pending, false),
        submit_endpoint_ref:
          item && typeof item.submit_endpoint_ref === "string" ? item.submit_endpoint_ref : "",
        profile_image_url: item && typeof item.profile_image_url === "string" ? item.profile_image_url : "",
        instance_id: item && typeof item.instance_id === "string" ? item.instance_id : "",
      }))
    : [];
  endpointState.items = items.filter((item) => item.endpoint_ref);
  const localReady = endpointState.items.some(
    (item) => item.endpoint_ref === CONSOLE_LOCAL_ENDPOINT_REF && item.connected && !item.health_pending,
  );
  if (!endpointState.items.some((item) => item.health_pending) || (!endpointState.selectedRef.trim() && localReady)) {
    endpointState.ensureEndpointSelection();
  }
  scheduleEndpointHealthReload(endpointState.items);
  return endpointState.items;
}

function scheduleEndpointHealthReload(items) {
  const pending = Array.isArray(items)
    ? items.some((item) => item?.health_pending === true)
    : false;
  if (!pending || endpointHealthRetry) {
    return;
  }
  endpointHealthRetry = setTimeout(() => {
    endpointHealthRetry = 0;
    if (authValid.value) {
      void loadEndpoints().catch(() => {});
    }
  }, ENDPOINT_HEALTH_RETRY_MS);
}

async function loadEndpoints(options = {}) {
  return loadResource(resourceKey("console", "endpoints"), fetchEndpoints, {
    force: options.force !== false,
  });
}

async function ensureEndpointsLoaded() {
  if (endpointState.items.length > 0) {
    endpointState.ensureEndpointSelection();
    return endpointState.items;
  }
  return loadEndpoints();
}

function runtimeEndpointByRef(endpointRef) {
  const ref = typeof endpointRef === "string" ? endpointRef.trim() : "";
  if (!ref) {
    return null;
  }
  return endpointState.items.find((item) => item && item.endpoint_ref === ref) || null;
}

function supportsConsoleTaskStream(endpointRef) {
  const endpoint = runtimeEndpointByRef(endpointRef);
  if (!endpoint) {
    return false;
  }
  return (
    String(endpoint?.url || "").trim() === "in-process://console-local" ||
    String(endpoint?.mode || "").trim().toLowerCase() === "console"
  );
}

function pushUniqueEndpointRef(list, value) {
  const ref = typeof value === "string" ? value.trim() : "";
  if (!ref || list.includes(ref)) {
    return;
  }
  list.push(ref);
}

function taskEndpointRefsForSelection(endpointRef = endpointState.selectedRef) {
  const refs = [];
  const selected = runtimeEndpointByRef(endpointRef);
  if (!selected) {
    pushUniqueEndpointRef(refs, endpointRef);
    return refs;
  }
  pushUniqueEndpointRef(refs, selected.endpoint_ref);
  pushUniqueEndpointRef(refs, selected.submit_endpoint_ref);
  return refs;
}

async function runtimeApiFetchForEndpoint(endpointRef, pathname, options = {}) {
  endpointRef = String(endpointRef || "").trim();
  if (!endpointRef) {
    const err = new Error(translate("msg_select_endpoint"));
    err.status = 400;
    throw err;
  }
  const uri = String(pathname || "").trim();
  if (!uri) {
    const err = new Error("missing uri");
    err.status = 400;
    throw err;
  }
  const normalizedURI = uri.startsWith("/") ? uri : `/${uri}`;
  const q = new URLSearchParams();
  q.set("endpoint", endpointRef);
  q.set("uri", normalizedURI);
  return apiFetch(`/proxy?${q.toString()}`, options);
}

function endpointApiFetch(endpointRef, pathname, options = {}) {
  const ref = String(endpointRef || "").trim();
  if (ref === CONSOLE_LOCAL_ENDPOINT_REF) {
    return apiFetch(pathname, options);
  }
  return runtimeApiFetchForEndpoint(ref, pathname, options);
}

async function runtimeApiDownloadForEndpoint(endpointRef, pathname, options = {}) {
  endpointRef = String(endpointRef || "").trim();
  if (!endpointRef) {
    const err = new Error(translate("msg_select_endpoint"));
    err.status = 400;
    throw err;
  }
  const uri = String(pathname || "").trim();
  if (!uri) {
    const err = new Error("missing uri");
    err.status = 400;
    throw err;
  }
  const normalizedURI = uri.startsWith("/") ? uri : `/${uri}`;
  const q = new URLSearchParams();
  q.set("endpoint", endpointRef);
  q.set("uri", normalizedURI);
  return apiFetchBlob(`/proxy/download?${q.toString()}`, options);
}

/**
 * A URL the console server answered with as a path (an artifact preview's `entry_url`,
 * `/api/artifacts/preview/<ticket>/index.html`), made absolute on the server's origin. The app's
 * frame has no origin to resolve a path against, and nsh refuses a web view's or an image's URL
 * that names no host (ERR_ACCESS_DENIED), so a path shows nothing: in the phone app, which reaches
 * a server elsewhere, and in the browser too. A URL with a scheme stays as it is.
 */
function resolveConsoleURL(origin, raw) {
  const text = String(raw ?? "").trim();
  if (!text || /^[a-z][a-z0-9+.-]*:/i.test(text)) return text;
  const base = String(origin || "").trim().replace(/\/+$/, "");
  if (!base) return text;
  try {
    return new URL(text, `${base}/`).href;
  } catch {
    return text;
  }
}

/** `resolveConsoleURL` on the console server the app talks to. */
function consoleURL(raw) {
  return resolveConsoleURL(ORIGIN, raw);
}

async function createArtifactPreviewTicket(payload) {
  return apiFetch("/artifacts/preview-ticket", {
    method: "POST",
    body: payload || {},
  });
}

async function renewArtifactPreviewTicket(ticket) {
  return apiFetch("/artifacts/preview-ticket/renew", {
    method: "POST",
    body: { ticket: String(ticket || "").trim() },
  });
}

async function runtimeApiFetch(pathname, options = {}) {
  return runtimeApiFetchForEndpoint(endpointState.selectedRef.trim(), pathname, options);
}

async function createConsoleStreamTicket() {
  return apiFetch("/stream/ticket", {
    method: "POST",
    body: {},
  });
}

function buildConsoleStreamURL(ticket, taskID, endpointRef = "") {
  const streamTicket = String(ticket || "").trim();
  const streamTaskID = String(taskID || "").trim();
  const streamEndpointRef = String(endpointRef || "").trim();
  if (!streamTicket || !streamTaskID) {
    return "";
  }
  const query = new URLSearchParams();
  query.set("ticket", streamTicket);
  query.set("task_id", streamTaskID);
  if (streamEndpointRef) {
    query.set("endpoint", streamEndpointRef);
  }
  return `${WS_BASE}${joinBasePath(BASE_PATH, "/api")}/stream/ws?${query.toString()}`;
}

function buildConsoleNotificationURL(ticket) {
  const streamTicket = String(ticket || "").trim();
  if (!streamTicket) {
    return "";
  }
  const query = new URLSearchParams();
  query.set("ticket", streamTicket);
  return `${WS_BASE}${joinBasePath(BASE_PATH, "/api")}/notifications/ws?${query.toString()}`;
}

async function runtimeApiFetchFirstForEndpoints(endpointRefs, pathname, options = {}) {
  const refs = Array.isArray(endpointRefs)
    ? endpointRefs.map((value) => String(value || "").trim()).filter(Boolean)
    : [];
  if (refs.length === 0) {
    const err = new Error(translate("msg_select_endpoint"));
    err.status = 400;
    throw err;
  }
  let lastErr = null;
  for (const endpointRef of refs) {
    try {
      return await runtimeApiFetchForEndpoint(endpointRef, pathname, options);
    } catch (err) {
      lastErr = err;
      if (err?.status !== 404) {
        throw err;
      }
    }
  }
  throw lastErr || new Error(`HTTP 404`);
}

function safeJSON(raw, fallback) {
  try {
    return JSON.parse(raw);
  } catch {
    return fallback;
  }
}

function formatTime(ts) {
  if (!ts) {
    return "-";
  }
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) {
    return ts;
  }
  return d.toLocaleString(currentLocale());
}

function formatShortTime(ts) {
  return formatShortTimestamp(ts, currentLocale());
}

function toInt(value, fallback = 0) {
  const n = Number(value);
  if (!Number.isFinite(n)) {
    return fallback;
  }
  return Math.trunc(n);
}

function toBool(value, fallback = false) {
  if (typeof value === "boolean") {
    return value;
  }
  if (typeof value === "number") {
    return value !== 0;
  }
  if (typeof value === "string") {
    const v = value.trim().toLowerCase();
    if (v === "true" || v === "1" || v === "yes" || v === "on") {
      return true;
    }
    if (v === "false" || v === "0" || v === "no" || v === "off") {
      return false;
    }
  }
  return fallback;
}

function formatBytes(value) {
  const n = Number(value);
  if (!Number.isFinite(n) || n < 0) {
    return "-";
  }
  if (n < 1024) {
    return `${Math.trunc(n)} B`;
  }
  const units = ["KiB", "MiB", "GiB", "TiB"];
  let v = n;
  let idx = -1;
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024;
    idx += 1;
  }
  const digits = v >= 100 ? 0 : v >= 10 ? 1 : 2;
  return `${v.toFixed(digits)} ${units[idx]}`;
}

export {
  API_BASE,
  BASE_PATH,
  configureApiBase,
  localeState,
  translate,
  currentLocale,
  TASK_STATUS_META,
  authState,
  authValid,
  endpointState,
  ApiError,
  apiFetch,
  apiFetchBlob,
  apiURL,
  onAuthExpired,
  startSessionActivity,
  noteUserActivity,
  markSessionBaseline,
  beginSessionLogout,
  endSessionLogout,
  ensureConsoleSession,
  fetchConsoleAuthConfig,
  loadEndpoints,
  ensureEndpointsLoaded,
  runtimeApiFetch,
  runtimeApiFetchForEndpoint,
  endpointApiFetch,
  runtimeApiDownloadForEndpoint,
  resolveConsoleURL,
  consoleURL,
  createArtifactPreviewTicket,
  renewArtifactPreviewTicket,
  runtimeApiFetchFirstForEndpoints,
  createConsoleStreamTicket,
  buildConsoleStreamURL,
  buildConsoleNotificationURL,
  openConsoleWebSocket,
  runtimeEndpointByRef,
  supportsConsoleTaskStream,
  taskEndpointRefsForSelection,
  safeJSON,
  formatTime,
  formatShortTime,
  toInt,
  toBool,
  formatBytes,
};
