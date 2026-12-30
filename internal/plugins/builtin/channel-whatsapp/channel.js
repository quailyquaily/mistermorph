// WhatsApp Agent Platform v1: a private chat with the agent's creator, polled over HTTP.
// See docs/channels/whatsapp.md.

const DEFAULT_BASE_URL = "https://api.whatsapp.com/agent/v1";

const POLL_LIMIT = 100;
// The longest the server holds a poll open, in seconds.
const POLL_TIMEOUT_SEC = 25;
const POLL_FETCH_TIMEOUT_MS = (POLL_TIMEOUT_SEC + 15) * 1000;
const REQUEST_TIMEOUT_MS = 60 * 1000;
// How far back the history read at start is acted on; older messages only advance the offset.
const REPLAY_WINDOW_MS = 24 * 60 * 60 * 1000;

// Per-method limits, over a rolling minute and per agent. Each media method has its own.
const MINUTE_MS = 60 * 1000;
const BUDGETS = { updates: 15, sends: 12, mediaGets: 12, mediaUploads: 12 };

const MAX_TEXT_LENGTH = 4096;
const MAX_CAPTION_LENGTH = 1024;
const MAX_IMAGE_BYTES = 5 << 20;
const MAX_STICKER_BYTES = 500 << 10;
const MAX_MEDIA_BYTES = 16 << 20;

// Error codes the module acts on.
const CODE_POLL_REPLACED = 1752041;
const CODE_NOT_ACCEPTED_DELIVERY = 131016;

const SEND_ATTEMPTS = 3;
const SEND_RETRY_FIRST_MS = 2000;
const POLL_REPLACED_RETRY_MS = 60 * 1000;
const REAUTH_RETRY_MS = 2 * 60 * 1000;
const MAX_KNOWN_PEERS = 50;
const MAX_KNOWN_PROFILES = 200;

// The hosts WhatsApp serves media from, besides the API's own. The agent's token is sent to no
// other host.
const OFFICIAL_MEDIA_DOMAINS = ["whatsapp.com", "whatsapp.net", "fbsbx.com"];

const IMAGE_MIME = new Set(["image/jpeg", "image/png"]);
const AUDIO_MIME = new Set(["audio/aac", "audio/mp4", "audio/mpeg", "audio/amr", "audio/ogg", "audio/opus"]);
const DOCUMENT_MIME = new Set([
  "application/pdf",
  "text/plain",
  "application/msword",
  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  "application/vnd.ms-excel",
  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  "application/vnd.ms-powerpoint",
  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  "application/octet-stream",
]);

const MIME_BY_EXTENSION = {
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  png: "image/png",
  webp: "image/webp",
  mp4: "video/mp4",
  "3gp": "video/3gpp",
  aac: "audio/aac",
  m4a: "audio/mp4",
  mp3: "audio/mpeg",
  amr: "audio/amr",
  ogg: "audio/ogg",
  oga: "audio/ogg",
  opus: "audio/opus",
  pdf: "application/pdf",
  txt: "text/plain",
  doc: "application/msword",
  docx: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  xls: "application/vnd.ms-excel",
  xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  ppt: "application/vnd.ms-powerpoint",
  pptx: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
};

const EXTENSION_BY_MIME = {
  "image/jpeg": ".jpg",
  "image/png": ".png",
  "image/webp": ".webp",
  "video/mp4": ".mp4",
  "video/3gpp": ".3gp",
  "audio/aac": ".aac",
  "audio/mp4": ".m4a",
  "audio/mpeg": ".mp3",
  "audio/amr": ".amr",
  "audio/ogg": ".ogg",
  "audio/opus": ".opus",
  "application/pdf": ".pdf",
  "text/plain": ".txt",
};

// The module's state lives as long as the process: run is called again after it returns.
let startedAt = 0;
let agentId = "";
let lastState = "";
let lastAccount = "";
let profiles = null;
let peers = null;
let sendChain = Promise.resolve();
const callStarts = { updates: [], sends: [], mediaGets: [], mediaUploads: [] };

// ---------------------------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------------------------

function apiBase(host) {
  const base = String(host.config.base_url || "").trim().replace(/\/+$/, "");
  return base || DEFAULT_BASE_URL;
}

function apiToken(host) {
  return String(host.config.api_token || "").trim();
}

function authHeaders(host, more) {
  return { Authorization: `Bearer ${apiToken(host)}`, ...(more || {}) };
}

function ownerIds(host) {
  const ids = [];
  for (const part of String(host.config.owner_user_ids || "").split(/[\s,]+/)) {
    const id = peerOf(part);
    if (id && !ids.includes(id)) ids.push(id);
  }
  return ids;
}

// ---------------------------------------------------------------------------------------------
// IDs
// ---------------------------------------------------------------------------------------------

/** The bare id of a participant the API names as "user:<id>"; "" when it is not a user. */
function userId(participant) {
  const value = String(participant || "").trim();
  if (!value.startsWith("user:")) return "";
  const id = value.slice("user:".length).trim();
  return id && !/[:\s]/.test(id) ? id : "";
}

/** The bare user id of a chat id or target: "whatsapp:<id>", "whatsapp_user:<id>", "user:<id>" or "<id>". */
function peerOf(raw) {
  let value = String(raw || "").trim();
  const prefixed = /^(whatsapp_user|whatsapp):/i.exec(value);
  if (prefixed) value = value.slice(prefixed[0].length).trim();
  if (value.startsWith("user:")) value = value.slice("user:".length).trim();
  return value && !/[:\s]/.test(value) ? value : "";
}

// ---------------------------------------------------------------------------------------------
// Limits and status
// ---------------------------------------------------------------------------------------------

/**
 * Waits until a call of the method may start, then counts it. The server counts per method over
 * a rolling minute, so waiting for a 429 would already be too late.
 */
async function take(host, method) {
  const starts = callStarts[method];
  const max = BUDGETS[method];
  for (;;) {
    const now = Date.now();
    while (starts.length > 0 && now - starts[0] >= MINUTE_MS) starts.shift();
    if (starts.length < max) {
      starts.push(now);
      return;
    }
    await host.sleep(Math.max(50, MINUTE_MS - (now - starts[0])));
  }
}

function report(host, state, detail) {
  const account = agentId || "";
  if (state === lastState && account === lastAccount && !detail) return;
  lastState = state;
  lastAccount = account;
  const status = { state };
  if (account) status.account = account;
  if (detail) status.detail = detail;
  host.setStatus(status);
}

/** An error response: the HTTP status and the error object's code. */
function apiError(res) {
  let error = {};
  try {
    error = (JSON.parse(res.text || "{}") || {}).error || {};
  } catch (_) {
    error = {};
  }
  const code = Number(error.code || 0) || 0;
  const message = String(error.message || "").trim();
  const details = String((error.error_data && error.error_data.details) || "").trim();
  let text = `whatsapp: HTTP ${res.status}`;
  if (code) text += ` code ${code}`;
  if (details || message) text += `: ${details || message}`;
  const err = new Error(text);
  err.status = Number(res.status || 0);
  err.code = code;
  err.apiMessage = `${message} ${details}`.toLowerCase();
  return err;
}

/** A missing, malformed or invalid token: retrying does not help. */
function isUnauthorized(err) {
  if (!err || !err.status) return false;
  if (err.status === 401 || err.status === 403) return true;
  return err.status === 400 && err.code === 100 && String(err.apiMessage || "").includes("token");
}

/** Worth trying again after a wait: too many requests, or a send the server said it did not take. */
function isRetryable(err) {
  return !!err && (err.status === 429 || err.code === CODE_NOT_ACCEPTED_DELIVERY);
}

function needsReauth(host, err) {
  report(host, "reauth_needed", "WhatsApp rejected the API key. Copy a new one from the agent's Chat info in WhatsApp.");
  return err;
}

// ---------------------------------------------------------------------------------------------
// What is remembered
// ---------------------------------------------------------------------------------------------

async function loadMemory(host) {
  if (profiles === null) {
    const stored = await host.storage.get("profiles");
    profiles = stored && typeof stored === "object" && !Array.isArray(stored) ? { ...stored } : {};
  }
  if (peers === null) {
    const stored = await host.storage.get("peers");
    peers = Array.isArray(stored) ? stored.map((id) => peerOf(id)).filter(Boolean) : [];
  }
}

async function rememberProfile(host, id, name) {
  if (!id || !name || profiles[id] === name) return;
  delete profiles[id];
  profiles[id] = name;
  const ids = Object.keys(profiles);
  for (const old of ids.slice(0, Math.max(0, ids.length - MAX_KNOWN_PROFILES))) delete profiles[old];
  await host.storage.set("profiles", profiles);
}

/** Whoever writes to the agent is the one it may write to: its creator. */
async function rememberPeer(host, id) {
  if (!id || peers[peers.length - 1] === id) return;
  peers = peers.filter((known) => known !== id);
  peers.push(id);
  if (peers.length > MAX_KNOWN_PEERS) peers = peers.slice(peers.length - MAX_KNOWN_PEERS);
  await host.storage.set("peers", peers);
}

/**
 * The offset to poll from. It belongs to the agent the API key names: with another key the stored
 * offset, account and peers are another agent's, and are dropped.
 */
async function loadOffset(host) {
  const fingerprint = host.crypto.sha256Base64URL(apiToken(host));
  const stored = await host.storage.get("token_fingerprint");
  if (stored !== fingerprint) {
    agentId = "";
    peers = [];
    await host.storage.set("updates_offset", 0);
    await host.storage.set("agent_id", "");
    await host.storage.set("peers", peers);
    await host.storage.set("token_fingerprint", fingerprint);
    return 0;
  }
  if (!agentId) agentId = String((await host.storage.get("agent_id")) || "").trim();
  const offset = Number((await host.storage.get("updates_offset")) || 0);
  return Number.isFinite(offset) && offset > 0 ? Math.floor(offset) : 0;
}

// ---------------------------------------------------------------------------------------------
// Messages that come in
// ---------------------------------------------------------------------------------------------

function sentAtOf(msg) {
  const seconds = Number(String(msg.timestamp || "").trim());
  return Number.isFinite(seconds) && seconds > 0 ? seconds * 1000 : 0;
}

function mimeOf(raw) {
  return String(raw || "").split(";")[0].trim().toLowerCase();
}

function mediaName(type, media) {
  const name = String(media.filename || "").trim();
  if (name) return name;
  const ext = EXTENSION_BY_MIME[mimeOf(media.mime_type)] || "";
  if (type === "audio") return (media.voice ? "voice" : "audio") + (ext || ".ogg");
  if (type === "sticker") return "sticker" + (ext || ".webp");
  if (type === "image") return "image" + (ext || ".jpg");
  if (type === "video") return "video" + (ext || ".mp4");
  return "document" + ext;
}

/** One media object as the runtime wants it: fetched only when the message is answered. */
function mediaItem(type, media) {
  let kind = "file";
  if (type === "image" || type === "sticker") kind = "image";
  else if (type === "audio") kind = media.voice ? "voice" : "audio";
  const item = {
    id: String(media.id).trim(),
    kind,
    name: mediaName(type, media),
    meta: { type },
  };
  const mimeType = String(media.mime_type || "").trim();
  if (mimeType) item.mimeType = mimeType;
  const sha256 = String(media.sha256 || "").trim();
  if (sha256) item.meta.sha256 = sha256;
  return item;
}

function inboundEvent(msg) {
  const sender = userId(msg.from);
  const messageId = String(msg.id || "").trim();
  if (!sender || !messageId) return null;
  const event = {
    chatId: sender,
    chatType: "dm",
    messageId,
    senderId: sender,
    text: "",
  };
  const name = profiles[sender];
  if (name) event.senderName = name;
  const replyTo = String((msg.context && msg.context.id) || "").trim();
  if (replyTo) event.replyTo = replyTo;
  const sentAt = sentAtOf(msg);
  if (sentAt) event.sentAt = new Date(sentAt).toISOString().replace(/\.\d{3}Z$/, "Z");

  switch (msg.type) {
    case "text": {
      const body = String((msg.text && msg.text.body) || "");
      if (!body.trim()) return null;
      event.text = body;
      return event;
    }
    case "reaction":
      // A reaction only records that the user reacted; it is never an approval decision.
      return null;
    case "image":
    case "audio":
    case "video":
    case "document":
    case "sticker": {
      const media = msg[msg.type];
      if (!media || !String(media.id || "").trim()) {
        event.unsupported = true;
        return event;
      }
      event.text = String(media.caption || "");
      event.media = [mediaItem(msg.type, media)];
      return event;
    }
    default:
      event.unsupported = true;
      return event;
  }
}

async function handleUpdates(host, body) {
  const messages = [];
  for (const entry of Array.isArray(body.entry) ? body.entry : []) {
    const id = String((entry && entry.id) || "").trim();
    if (id && id !== agentId) {
      agentId = id;
      await host.storage.set("agent_id", agentId);
    }
    for (const change of Array.isArray(entry && entry.changes) ? entry.changes : []) {
      const value = (change && change.value) || {};
      for (const contact of Array.isArray(value.contacts) ? value.contacts : []) {
        const name = String((contact && contact.profile && contact.profile.name) || "").trim();
        await rememberProfile(host, peerOf(contact && contact.wa_id), name);
      }
      for (const msg of Array.isArray(value.messages) ? value.messages : []) {
        if (msg && typeof msg === "object") messages.push(msg);
      }
    }
  }
  report(host, "online");
  for (const msg of messages) {
    const sentAt = sentAtOf(msg);
    // History nobody acknowledged while the agent was away: it only advances the offset.
    if (sentAt && startedAt - sentAt > REPLAY_WINDOW_MS) continue;
    const event = inboundEvent(msg);
    if (!event) continue;
    await rememberPeer(host, event.senderId);
    try {
      await host.deliver(event);
    } catch (err) {
      console.warn(`whatsapp: message ${event.messageId} was not delivered:`, (err && err.message) || err);
    }
  }
}

async function run(host) {
  if (!startedAt) startedAt = Date.now();
  if (!apiToken(host)) {
    report(host, "reauth_needed", "The WhatsApp API key is not set.");
    return { retryAfterMs: REAUTH_RETRY_MS };
  }
  await loadMemory(host);
  let offset = await loadOffset(host);
  if (lastState !== "reauth_needed" && lastState !== "disconnected") report(host, "connecting");

  for (;;) {
    await take(host, "updates");
    const url = `${apiBase(host)}/updates?offset=${offset}&limit=${POLL_LIMIT}&timeout=${POLL_TIMEOUT_SEC}`;
    const res = await host.fetch(url, { headers: authHeaders(host), timeoutMs: POLL_FETCH_TIMEOUT_MS });
    if (!res.ok) {
      const err = apiError(res);
      if (res.status === 409 || err.code === CODE_POLL_REPLACED) {
        // A newer poll for the same agent replaced this one: another process polls this agent.
        report(host, "disconnected", "Another poll for this agent replaced this one; run one poller per agent.");
        return { retryAfterMs: POLL_REPLACED_RETRY_MS };
      }
      if (isUnauthorized(err)) {
        needsReauth(host, err);
        return { retryAfterMs: REAUTH_RETRY_MS };
      }
      if (res.status === 429) {
        const seconds = Number(res.headers["retry-after"] || 0);
        return { retryAfterMs: seconds > 0 ? Math.min(seconds * 1000, 10 * MINUTE_MS) : MINUTE_MS };
      }
      throw err;
    }
    // 204: nothing arrived, and the offset stays as it was.
    if (res.status === 204 || !String(res.text || "").trim()) {
      report(host, "online");
      continue;
    }
    const body = res.json() || {};
    await handleUpdates(host, body);
    const next = Number(body.next_offset);
    if (body.next_offset !== null && body.next_offset !== undefined && Number.isFinite(next) && next !== offset) {
      offset = next;
      await host.storage.set("updates_offset", offset);
    }
  }
}

// ---------------------------------------------------------------------------------------------
// Media that comes in
// ---------------------------------------------------------------------------------------------

/** The scheme, host (with port) and host name of an http(s) URL, or null. moejs has no URL. */
function parseHttpUrl(raw) {
  const value = String(raw || "").trim();
  if (!value || /[\s\\\u0000-\u001f\u007f]/.test(value)) return null;
  const match = /^(https?):\/\/([^/?#]*)/i.exec(value);
  if (!match) return null;
  const authority = match[2].toLowerCase();
  // A user name before the host is how a URL dresses one host up as another.
  if (!authority || authority.includes("@")) return null;
  let hostname = authority;
  if (hostname.startsWith("[")) {
    const end = hostname.indexOf("]");
    if (end < 0) return null;
    hostname = hostname.slice(1, end);
  } else {
    hostname = hostname.replace(/:\d*$/, "");
  }
  if (!hostname || /[^a-z0-9.\-:]/.test(hostname)) return null;
  return { scheme: match[1].toLowerCase(), host: authority, hostname };
}

/** True when the token may be sent to url: the API's own host, or one of WhatsApp's media hosts. */
function allowedMediaUrl(host, raw) {
  const url = parseHttpUrl(raw);
  if (!url) return false;
  const base = parseHttpUrl(apiBase(host));
  if (base && url.scheme === base.scheme && url.host === base.host) return true;
  if (url.scheme !== "https") return false;
  return OFFICIAL_MEDIA_DOMAINS.some((domain) => url.hostname === domain || url.hostname.endsWith(`.${domain}`));
}

function maxBytesFor(type) {
  if (type === "image") return MAX_IMAGE_BYTES;
  if (type === "sticker") return MAX_STICKER_BYTES;
  return MAX_MEDIA_BYTES;
}

const BASE64_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

/** A SHA-256 as lower-case hex, from hex or from the Base64 an inbound media object carries; "" when it is neither. */
function sha256Hex(raw) {
  const value = String(raw || "").trim();
  if (/^[0-9a-fA-F]{64}$/.test(value)) return value.toLowerCase();
  const clean = value.replace(/-/g, "+").replace(/_/g, "/").replace(/=+$/, "");
  if (clean.length !== 43) return "";
  let bits = 0;
  let acc = 0;
  let hex = "";
  for (const ch of clean) {
    const index = BASE64_CHARS.indexOf(ch);
    if (index < 0) return "";
    acc = (acc << 6) | index;
    bits += 6;
    if (bits >= 8) {
      bits -= 8;
      hex += ((acc >> bits) & 0xff).toString(16).padStart(2, "0");
    }
  }
  return hex.length === 64 ? hex : "";
}

async function fetchMedia(host, item) {
  const id = String((item && item.id) || "").trim();
  if (!id || /[/?#]/.test(id)) throw new Error("whatsapp media id is invalid");
  const type = String((item.meta && item.meta.type) || "");
  const maxBytes = maxBytesFor(type);

  await take(host, "mediaGets");
  const res = await host.fetch(`${apiBase(host)}/media/${encodeURIComponent(id)}`, {
    headers: authHeaders(host),
    timeoutMs: REQUEST_TIMEOUT_MS,
  });
  if (!res.ok) {
    const err = apiError(res);
    throw isUnauthorized(err) ? needsReauth(host, err) : err;
  }
  const info = res.json() || {};
  const size = Number(info.file_size || 0);
  if (size > maxBytes) throw new Error(`whatsapp media is ${size} bytes, over ${maxBytes}`);
  if (!allowedMediaUrl(host, info.url)) throw new Error("whatsapp media url is not on a WhatsApp host");

  // The digest the API states for the bytes, and the one the message carried: both must hold.
  const stated = String(info.sha256 || "").trim();
  const carried = String((item.meta && item.meta.sha256) || "").trim();
  const statedHex = sha256Hex(stated);
  const carriedHex = sha256Hex(carried);
  if ((stated && !statedHex) || (carried && !carriedHex)) throw new Error("whatsapp media digest is not a SHA-256");
  if (statedHex && carriedHex && statedHex !== carriedHex) throw new Error("whatsapp media digest does not match");

  const init = {
    headers: authHeaders(host),
    fileName: String(item.name || "").trim() || mediaName(type, { mime_type: info.mime_type }),
    maxBytes,
  };
  const expected = statedHex || carriedHex;
  if (expected) init.expectedSha256 = expected;
  const file = await host.downloadToCache(String(info.url).trim(), init);
  const mimeType = String(info.mime_type || item.mimeType || file.mimeType || "").trim();
  return mimeType ? { ...file, mimeType } : file;
}

// ---------------------------------------------------------------------------------------------
// Messages that go out
// ---------------------------------------------------------------------------------------------

/** Sends one at a time: the server does not order concurrent sends. */
function inOrder(fn) {
  const next = sendChain.then(fn, fn);
  sendChain = next.then(
    () => undefined,
    () => undefined,
  );
  return next;
}

/**
 * Posts one message. Only a send the server says it did not take (429, or code 131016) is tried
 * again. A send whose outcome is unknown (a 5xx, a reset or a timeout) is not: it could arrive
 * twice.
 */
async function postMessage(host, peer, fields, replyTo) {
  if (!peer) throw new Error("whatsapp send: recipient is required");
  const body = { messaging_product: "whatsapp", to: `user:${peer}`, ...fields };
  const quoted = String(replyTo || "").trim();
  if (quoted) body.context = { message_id: quoted };
  let delay = SEND_RETRY_FIRST_MS;
  for (let attempt = 1; ; attempt++) {
    await take(host, "sends");
    let res;
    try {
      res = await host.fetch(`${apiBase(host)}/messages`, {
        method: "POST",
        headers: authHeaders(host, { "Content-Type": "application/json" }),
        body: JSON.stringify(body),
        timeoutMs: REQUEST_TIMEOUT_MS,
      });
    } catch (err) {
      throw new Error(`whatsapp: it is unknown whether the message was sent: ${(err && err.message) || err}`);
    }
    if (res.ok) {
      let sent = {};
      try {
        sent = res.json() || {};
      } catch (_) {
        sent = {};
      }
      const first = Array.isArray(sent.messages) ? sent.messages[0] : null;
      return String((first && first.id) || "");
    }
    const err = apiError(res);
    if (isUnauthorized(err)) throw needsReauth(host, err);
    if (!isRetryable(err)) {
      if (err.status >= 500) throw new Error(`whatsapp: it is unknown whether the message was sent: ${err.message}`);
      throw err;
    }
    if (attempt >= SEND_ATTEMPTS) {
      if (err.code === CODE_NOT_ACCEPTED_DELIVERY) {
        throw new Error(`whatsapp did not accept the message for delivery (code ${CODE_NOT_ACCEPTED_DELIVERY}) after ${attempt} attempts: ${err.message}`);
      }
      throw err;
    }
    await host.sleep(delay);
    delay *= 2;
  }
}

/** Cuts text into messages of at most max characters, at a line or a word where one is near. */
function splitText(text, max) {
  const chars = Array.from(String(text || "").trim());
  const parts = [];
  let start = 0;
  while (chars.length - start > max) {
    let end = start + max;
    for (let i = end; i > start + Math.floor(max / 2); i--) {
      if (chars[i] === "\n" || chars[i] === " ") {
        end = i;
        break;
      }
    }
    const part = chars.slice(start, end).join("").trim();
    if (part) parts.push(part);
    start = end;
  }
  const rest = chars.slice(start).join("").trim();
  if (rest) parts.push(rest);
  return parts;
}

async function sendTextTo(host, peer, text, replyTo) {
  const parts = splitText(text, MAX_TEXT_LENGTH);
  if (parts.length === 0) throw new Error("whatsapp send: text is required");
  let firstId = "";
  for (let i = 0; i < parts.length; i++) {
    const id = await postMessage(host, peer, { type: "text", text: { body: parts[i] } }, i === 0 ? replyTo : "");
    if (i === 0) firstId = id;
  }
  return firstId;
}

function sendText(host, req) {
  const peer = peerOf(req.chatId);
  return inOrder(async () => {
    const messageId = await sendTextTo(host, peer, req.text, req.replyTo);
    return messageId ? { messageId } : {};
  });
}

function baseName(path) {
  return String(path || "").replace(/\\/g, "/").split("/").pop() || "";
}

function mimeForFile(req) {
  const given = mimeOf(req.mimeType);
  if (given) return given;
  const name = String(req.name || baseName(req.path)).toLowerCase();
  const dot = name.lastIndexOf(".");
  return (dot >= 0 && MIME_BY_EXTENSION[name.slice(dot + 1)]) || "";
}

/**
 * The message type a file goes as: a photo as an image, a voice message as audio, anything else
 * as a document. A photo or voice message in a format WhatsApp does not show as one goes as a
 * document too.
 */
function messageTypeFor(as, mimeType) {
  if (as === "photo" && IMAGE_MIME.has(mimeType)) return "image";
  if (as === "voice" && AUDIO_MIME.has(mimeType)) return "audio";
  return "document";
}

async function sendFileTo(host, peer, req) {
  if (!peer) throw new Error("whatsapp send: recipient is required");
  const mimeType = mimeForFile(req);
  const messageType = messageTypeFor(req.as, mimeType);
  // A MIME type the platform does not take for a document is sent as application/octet-stream.
  const uploadType = messageType !== "document" || DOCUMENT_MIME.has(mimeType) ? mimeType : "application/octet-stream";
  const name = (baseName(req.name) || baseName(req.path) || "file").replace(/["\r\n]/g, "");

  // Audio takes no caption, and a caption holds 1024 characters: a longer one goes first, as text.
  let caption = String(req.caption || "").trim();
  if (caption && (messageType === "audio" || Array.from(caption).length > MAX_CAPTION_LENGTH)) {
    await sendTextTo(host, peer, caption, req.replyTo);
    caption = "";
  }

  await take(host, "mediaUploads");
  const uploaded = await host.uploadMultipart(`${apiBase(host)}/media`, {
    headers: authHeaders(host),
    fileField: "file",
    filePath: req.path,
    fileName: name,
    mimeType: uploadType,
    fields: { messaging_product: "whatsapp", type: uploadType },
  });
  if (!uploaded.ok) {
    const err = apiError(uploaded);
    throw isUnauthorized(err) ? needsReauth(host, err) : err;
  }
  let mediaId = "";
  try {
    mediaId = String((uploaded.json() || {}).id || "").trim();
  } catch (_) {
    mediaId = "";
  }
  if (!mediaId) throw new Error("whatsapp upload: no media id in the response");

  const object = { id: mediaId };
  if (caption && messageType !== "audio") {
    const chars = Array.from(caption);
    object.caption = chars.length > MAX_CAPTION_LENGTH ? `${chars.slice(0, MAX_CAPTION_LENGTH - 1).join("")}…` : caption;
  }
  if (messageType === "document") object.filename = name;
  await postMessage(host, peer, { type: messageType, [messageType]: object }, req.replyTo);
}

function sendFile(host, req) {
  const peer = peerOf(req.peerId) || peerOf(req.target) || peerOf(req.chatId);
  return inOrder(() => sendFileTo(host, peer, req));
}

function sendProactive(host, req) {
  const peer = peerOf(req.peerId) || peerOf(req.target);
  if (!peer) throw new Error(`whatsapp: ${JSON.stringify(String(req.target || ""))} is not a WhatsApp user`);
  return inOrder(async () => {
    if (String(req.filePath || "").trim()) {
      await sendFileTo(host, peer, { path: req.filePath, name: req.fileName, caption: req.caption || req.text });
      return;
    }
    await sendTextTo(host, peer, req.text, "");
  });
}

/** The configured owners, else whoever has written to the agent: its creator. */
async function notifyTargets(host) {
  const owners = ownerIds(host);
  if (owners.length > 0) return owners.map((id) => `whatsapp_user:${id}`);
  await loadMemory(host);
  return peers.map((id) => `whatsapp_user:${id}`);
}

export default { run, sendText, sendFile, fetchMedia, sendProactive, notifyTargets };
