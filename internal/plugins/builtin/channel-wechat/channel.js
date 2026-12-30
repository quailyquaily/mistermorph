// WeChat over Tencent's iLink Bot protocol: private chats only, polled over HTTP, signed in by
// scanning a QR code. It follows the client behaviour of Tencent's openclaw-weixin plugin
// (docs/protocol_zh_CN.md at 24de5c9). See docs/channels/wechat.md.

// Where a QR sign-in starts; a confirmed sign-in names the API host the bot then uses.
const DEFAULT_BASE_URL = "https://ilinkai.weixin.qq.com";
// The CDN that holds message media; files there are AES-128-ECB encrypted.
const DEFAULT_CDN_BASE_URL = "https://novac2c.cdn.weixin.qq.com/c2c";
// The openclaw-weixin revision whose client behaviour this module follows. It is sent as
// channel_version and, packed into a number, as iLink-App-ClientVersion.
const PROTOCOL_VERSION = "2.4.8";
const APP_ID = "bot";
const BOT_TYPE = "3";
const BOT_AGENT = "Mistermorph";

const LONG_POLL_MS = 35 * 1000;
const API_TIMEOUT_MS = 15 * 1000;
const LIGHT_TIMEOUT_MS = 10 * 1000;
const MEDIA_TIMEOUT_MS = 2 * 60 * 1000;
// A sign-in poll answers within fifteen seconds, so that it also works through a Console that
// reaches another agent; the server holds the request longer, and a poll cut short reads as "wait".
const LOGIN_POLL_MS = 14 * 1000;

const SESSION_EXPIRED = -14;
const RETRY_MS = 2 * 1000;
const BACKOFF_MS = 30 * 1000;
const FAILURES_TO_BACKOFF = 3;
const REAUTH_RETRY_MS = 2 * 60 * 1000;
const UPLOAD_ATTEMPTS = 3;
const MAX_KNOWN_PEERS = 50;
const AES_BLOCK = 16;

const MESSAGE_TYPE_USER = 1;
const MESSAGE_TYPE_BOT = 2;
const MESSAGE_STATE_FINISH = 2;
const ITEM_TEXT = 1;
const ITEM_IMAGE = 2;
const ITEM_VOICE = 3;
const ITEM_FILE = 4;
const ITEM_VIDEO = 5;
const UPLOAD_IMAGE = 1;
const UPLOAD_VIDEO = 2;
const UPLOAD_FILE = 3;

const IMAGE_EXTENSIONS = { jpg: "image/jpeg", jpeg: "image/jpeg", png: "image/png", gif: "image/gif", webp: "image/webp", bmp: "image/bmp" };
const VIDEO_EXTENSIONS = { mp4: "video/mp4", mov: "video/quicktime", m4v: "video/x-m4v", webm: "video/webm" };

// The module's state lives as long as the process: run is called again after it returns.
// contexts holds each user's latest context_token, which a reply must carry, and tickets the
// ticket the typing sign needs. Both live only in memory: after a restart, the user's next message
// brings a new token.
const contexts = new Map();
const tickets = new Map();
let peers = null;
let lastState = "";
let lastAccount = "";
// The fingerprint of the token whose session WeChat ended; "" while none did.
let endedSession = "";
let sendChain = Promise.resolve();

// ---------------------------------------------------------------------------------------------
// Bytes
// ---------------------------------------------------------------------------------------------

const BASE64_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

function bytesToBase64(bytes) {
  let out = "";
  for (let i = 0; i < bytes.length; i += 3) {
    const a = bytes[i];
    const b = i + 1 < bytes.length ? bytes[i + 1] : 0;
    const c = i + 2 < bytes.length ? bytes[i + 2] : 0;
    out += BASE64_CHARS[a >> 2] + BASE64_CHARS[((a & 3) << 4) | (b >> 4)];
    out += i + 1 < bytes.length ? BASE64_CHARS[((b & 15) << 2) | (c >> 6)] : "=";
    out += i + 2 < bytes.length ? BASE64_CHARS[c & 63] : "=";
  }
  return out;
}

/** The bytes standard or URL-safe base64 encodes, or null when it is not base64. */
function base64ToBytes(text) {
  const clean = String(text || "").trim().replace(/-/g, "+").replace(/_/g, "/").replace(/=+$/, "");
  if (!clean || clean.length % 4 === 1) return null;
  const bytes = [];
  let acc = 0;
  let bits = 0;
  for (const ch of clean) {
    const index = BASE64_CHARS.indexOf(ch);
    if (index < 0) return null;
    acc = ((acc << 6) | index) & 0xffffff;
    bits += 6;
    if (bits >= 8) {
      bits -= 8;
      bytes.push((acc >> bits) & 0xff);
    }
  }
  return bytes;
}

function hexToBytes(hex) {
  const value = String(hex || "").trim();
  if (value.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(value)) return null;
  const bytes = [];
  for (let i = 0; i < value.length; i += 2) bytes.push(parseInt(value.slice(i, i + 2), 16));
  return bytes;
}

function asciiBytes(text) {
  const bytes = [];
  for (let i = 0; i < text.length; i++) bytes.push(text.charCodeAt(i) & 0xff);
  return bytes;
}

// ---------------------------------------------------------------------------------------------
// Settings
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

function baseUrlOf(raw, fallback, what) {
  const base = String(raw || "").trim().replace(/\/+$/, "") || fallback;
  if (!parseHttpUrl(base)) throw new Error(`wechat ${what} is invalid: ${JSON.stringify(String(raw || ""))}`);
  return base;
}

function apiBase(host) {
  return baseUrlOf(host.config.base_url, DEFAULT_BASE_URL, "api base url");
}

function cdnBase(host) {
  return baseUrlOf(host.config.cdn_base_url, DEFAULT_CDN_BASE_URL, "cdn base url");
}

function botToken(host) {
  return String(host.config.bot_token || "").trim();
}

/** The bound bot's ID; a token without a recorded bot ID is identified by its hash. */
function accountId(host) {
  const id = String(host.config.bot_id || "").trim();
  if (id && !/[:\s]/.test(id)) return id;
  const token = botToken(host);
  return token ? `token-${host.crypto.sha256Hex(token).slice(0, 12)}` : "";
}

/** The bare user id of a chat id or target: "wechat:<id>", "wechat_user:<id>" or "<id>". */
function peerOf(raw) {
  let value = String(raw || "").trim();
  const prefixed = /^(wechat_user|wechat):/i.exec(value);
  if (prefixed) value = value.slice(prefixed[0].length).trim();
  return value && !/[:\s]/.test(value) ? value : "";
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
// The API
// ---------------------------------------------------------------------------------------------

function baseInfo() {
  return { channel_version: PROTOCOL_VERSION, bot_agent: BOT_AGENT };
}

/** PROTOCOL_VERSION as iLink-App-ClientVersion wants it: one byte per part, as a decimal. */
function clientVersion() {
  const parts = PROTOCOL_VERSION.split(".");
  let value = 0;
  for (let i = 0; i < 3; i++) value = value * 256 + ((Number(parts[i]) || 0) & 0xff);
  return String(value);
}

/** X-WECHAT-UIN: a random uint32, as a decimal string, base64 encoded. */
function randomUin(host) {
  return bytesToBase64(asciiBytes(String(parseInt(host.crypto.randomHex(4), 16))));
}

function commonHeaders() {
  return { "iLink-App-Id": APP_ID, "iLink-App-ClientVersion": clientVersion() };
}

/** True for a request that got no answer in its time, as against one that failed. */
function isTimeout(err) {
  return /deadline exceeded|timeout|timed out/i.test(String((err && err.message) || err || ""));
}

function apiError(op, fields) {
  const err = new Error(fields.text);
  err.op = op;
  err.status = fields.status || 0;
  err.ret = fields.ret || 0;
  err.errcode = fields.errcode || 0;
  return err;
}

/**
 * The body of a response as JSON. Message ids, sequence numbers and times are 64-bit numbers,
 * which a JavaScript number would round: they are read as strings.
 */
function parseBody(op, text) {
  const raw = String(text || "").trim();
  if (!raw) return {};
  try {
    const kept = raw.replace(/"(message_id|seq|create_time_ms)"\s*:\s*(-?\d+)/g, '"$1":"$2"');
    const body = JSON.parse(kept);
    return body && typeof body === "object" ? body : {};
  } catch (_) {
    throw new Error(`wechat ${op}: invalid response`);
  }
}

/** The business error of a successful response (ret or errcode not 0), or null. */
function resultError(op, body) {
  const ret = Number(body.ret || 0) || 0;
  const errcode = Number(body.errcode || 0) || 0;
  if (ret === 0 && errcode === 0) return null;
  const msg = String(body.errmsg || "").trim();
  return apiError(op, { ret, errcode, status: 200, text: `wechat ${op}: ret=${ret} errcode=${errcode}${msg ? " " + msg : ""}` });
}

/** The bot's session is no longer valid: the user has to scan a QR code again. */
function isSessionExpired(err) {
  return !!err && (err.ret === SESSION_EXPIRED || err.errcode === SESSION_EXPIRED);
}

/** A JSON POST with the bot's token. A response that carries a business error throws it. */
async function post(host, op, path, body, timeoutMs) {
  const token = botToken(host);
  if (!token) throw new Error(`wechat ${op}: bot token is required`);
  const res = await host.fetch(apiBase(host) + path, {
    method: "POST",
    headers: {
      ...commonHeaders(),
      "Content-Type": "application/json",
      AuthorizationType: "ilink_bot_token",
      "X-WECHAT-UIN": randomUin(host),
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(body),
    timeoutMs,
  });
  if (!res.ok) throw apiError(op, { status: res.status, text: `wechat ${op}: HTTP ${res.status}` });
  const parsed = parseBody(op, res.text);
  const err = resultError(op, parsed);
  if (err) throw err;
  return parsed;
}

// ---------------------------------------------------------------------------------------------
// Status and what is remembered
// ---------------------------------------------------------------------------------------------

function report(host, state, detail) {
  const account = accountId(host);
  if (state === lastState && account === lastAccount && !detail) return;
  lastState = state;
  lastAccount = account;
  const status = { state };
  if (account) status.account = account;
  if (detail) status.detail = detail;
  host.setStatus(status);
}

function tokenFingerprint(host) {
  return host.crypto.sha256Base64URL(botToken(host));
}

function needsReauth(host, err) {
  // Remembered by the token: run does not poll with it again (sessionEnded).
  endedSession = tokenFingerprint(host);
  report(host, "reauth_needed", "The WeChat session ended. Scan a new QR code in Settings > Channels > WeChat, or run `morph wechat login`.");
  return err;
}

/**
 * Whether WeChat ended the session of the token in use. Such a token is not polled with again,
 * by this run or one after a restart: only a sign-in, which saves another token, starts polling.
 */
async function sessionEnded(host) {
  const fingerprint = tokenFingerprint(host);
  if (endedSession === fingerprint) return true;
  return (await host.storage.get("ended_session")) === fingerprint;
}

async function loadPeers(host) {
  if (peers !== null) return;
  const stored = await host.storage.get("peers");
  peers = Array.isArray(stored) ? stored.map((id) => peerOf(id)).filter(Boolean) : [];
}

/** Only one person uses the bot, the one who scanned the code: whoever writes is who it may write to. */
async function rememberPeer(host, id) {
  if (!id || peers[peers.length - 1] === id) return;
  peers = peers.filter((known) => known !== id);
  peers.push(id);
  if (peers.length > MAX_KNOWN_PEERS) peers = peers.slice(peers.length - MAX_KNOWN_PEERS);
  await host.storage.set("peers", peers);
}

/**
 * The cursor to poll from. It belongs to the bot the token names: with another token the stored
 * cursor and the users known are another bot's, and are dropped.
 */
async function loadCursor(host) {
  const fingerprint = tokenFingerprint(host);
  const stored = await host.storage.get("token_fingerprint");
  if (stored !== fingerprint) {
    peers = [];
    contexts.clear();
    tickets.clear();
    await host.storage.set("get_updates_buf", "");
    await host.storage.set("peers", peers);
    await host.storage.set("token_fingerprint", fingerprint);
    await host.storage.set("ended_session", "");
    return "";
  }
  return String((await host.storage.get("get_updates_buf")) || "");
}

// ---------------------------------------------------------------------------------------------
// Messages that come in
// ---------------------------------------------------------------------------------------------

function items(msg) {
  return Array.isArray(msg.item_list) ? msg.item_list.filter((item) => item && typeof item === "object") : [];
}

/** The message's id as a string: message_id, or seq when there is none. */
function messageId(msg) {
  const id = String(msg.message_id === undefined || msg.message_id === null ? "" : msg.message_id).trim();
  if (id && id !== "0") return id;
  return String(msg.seq === undefined || msg.seq === null ? "" : msg.seq).trim();
}

/** The message's words: its text items, and the transcript WeChat made of a voice message. */
function messageText(msg) {
  const parts = [];
  for (const item of items(msg)) {
    let text = "";
    if (Number(item.type) === ITEM_TEXT) text = String((item.text_item && item.text_item.text) || "").trim();
    else if (Number(item.type) === ITEM_VOICE) text = String((item.voice_item && item.voice_item.text) || "").trim();
    if (text) parts.push(text);
  }
  return parts.join("\n");
}

/** The text of the message this one quotes, when it quotes one. */
function quotedText(msg) {
  for (const item of items(msg)) {
    const ref = item.ref_msg;
    if (!ref || typeof ref !== "object") continue;
    const quoted = String((ref.message_item && ref.message_item.text_item && ref.message_item.text_item.text) || "").trim();
    if (quoted) return quoted;
    const title = String(ref.title || "").trim();
    if (title) return title;
  }
  return "";
}

function hasLocation(media) {
  return !!media && typeof media === "object" && (!!String(media.encrypt_query_param || "").trim() || !!String(media.full_url || "").trim());
}

/** One CDN file as the runtime wants it: fetched and decrypted only when the message is answered. */
function mediaItem(kind, name, mimeType, media, more) {
  const item = { kind, name, meta: { ...(more || {}) } };
  if (mimeType) item.mimeType = mimeType;
  const full = String(media.full_url || "").trim();
  const param = String(media.encrypt_query_param || "").trim();
  if (full) item.meta.url = full;
  if (param) item.meta.param = param;
  const key = String(media.aes_key || "").trim();
  if (key) item.meta.aesKey = key;
  return item;
}

/**
 * The message's downloadable media, and whether it carries any at all (one that cannot be
 * located too). A voice message with a transcript is read as text and is not media.
 */
function messageMedia(msg) {
  const media = [];
  let any = false;
  for (const item of items(msg)) {
    switch (Number(item.type)) {
      case ITEM_IMAGE: {
        any = true;
        const image = item.image_item || {};
        if (hasLocation(image.media)) {
          // image_item.aeskey, when set, is the key in hex and comes before media.aes_key.
          const hexKey = String(image.aeskey || "").trim();
          media.push(mediaItem("image", "image.jpg", "image/jpeg", image.media, hexKey ? { hexKey } : null));
        }
        break;
      }
      case ITEM_VOICE: {
        const voice = item.voice_item || {};
        if (String(voice.text || "").trim()) break;
        any = true;
        // A voice message without a transcript is SILK audio, which few tools read.
        if (hasLocation(voice.media)) media.push(mediaItem("audio", "voice.silk", "audio/silk", voice.media));
        break;
      }
      case ITEM_FILE: {
        any = true;
        const file = item.file_item || {};
        if (hasLocation(file.media)) {
          const entry = mediaItem("file", String(file.file_name || "").trim() || "file", "", file.media);
          const size = Number(String(file.len || "").trim());
          if (Number.isFinite(size) && size > 0) entry.size = size;
          media.push(entry);
        }
        break;
      }
      case ITEM_VIDEO: {
        any = true;
        const video = item.video_item || {};
        if (hasLocation(video.media)) media.push(mediaItem("file", "video.mp4", "video/mp4", video.media));
        break;
      }
      default:
        break;
    }
  }
  return { media, any };
}

function inboundEvent(msg) {
  const from = String(msg.from_user_id || "").trim();
  if (Number(msg.message_type) !== MESSAGE_TYPE_USER || !from || /[:\s]/.test(from)) return null;
  // Group chats are not handled: the bot answers the user who bound it.
  if (String(msg.group_id || "").trim()) return null;
  const token = String(msg.context_token || "").trim();
  if (token) contexts.set(from, token);
  const id = messageId(msg);
  if (!id) {
    console.warn(`wechat: a message from ${from} has no id`);
    return null;
  }
  let text = messageText(msg);
  const quoted = quotedText(msg);
  if (quoted && text) text = `> ${quoted.replace(/\n/g, "\n> ")}\n\n${text}`;
  const event = { chatId: from, chatType: "dm", messageId: id, senderId: from, text };
  const sentAt = Number(msg.create_time_ms);
  if (Number.isFinite(sentAt) && sentAt > 0) event.sentAt = new Date(sentAt).toISOString().replace(/\.\d{3}Z$/, "Z");
  const found = messageMedia(msg);
  if (found.media.length > 0) event.media = found.media.map((item, index) => ({ ...item, id: `${id}:${index}` }));
  if (!text.trim() && found.media.length === 0) {
    if (!found.any) return null;
    event.unsupported = true;
  }
  return event;
}

async function notify(host, op) {
  await post(host, op, `/ilink/bot/msg/${op}`, { base_info: baseInfo() }, LIGHT_TIMEOUT_MS);
}

/**
 * One long poll for the messages after cursor. A poll that ends without messages, by the server
 * or by this side's timeout, is an empty result and not an error.
 */
async function getUpdates(host, cursor, pollMs) {
  try {
    return await post(host, "getupdates", "/ilink/bot/getupdates", { get_updates_buf: cursor, base_info: baseInfo() }, pollMs + 5000);
  } catch (err) {
    if (isTimeout(err) && !err.status) return {};
    throw err;
  }
}

async function run(host) {
  if (!botToken(host)) {
    report(host, "reauth_needed", "No WeChat bot is connected. Scan the QR code in Settings > Channels > WeChat, or run `morph wechat login`.");
    return { retryAfterMs: REAUTH_RETRY_MS };
  }
  if (await sessionEnded(host)) {
    // WeChat ended this token's session: no call is made with it until a sign-in saves another.
    needsReauth(host);
    return { retryAfterMs: REAUTH_RETRY_MS };
  }
  apiBase(host);
  cdnBase(host);
  await loadPeers(host);
  let cursor = await loadCursor(host);
  if (lastState !== "reauth_needed") report(host, "connecting");
  try {
    await notify(host, "notifystart");
  } catch (err) {
    console.warn("wechat: notifystart failed:", (err && err.message) || err);
  }

  let pollMs = LONG_POLL_MS;
  let failures = 0;
  for (;;) {
    let updates;
    try {
      updates = await getUpdates(host, cursor, pollMs);
    } catch (err) {
      if (isSessionExpired(err)) {
        // Polling again cannot help until the user scans a new code: the token is marked, and
        // the runs the host starts after this one make no call with it (sessionEnded).
        needsReauth(host, err);
        await host.storage.set("ended_session", endedSession);
        return { retryAfterMs: REAUTH_RETRY_MS };
      }
      failures++;
      let delay = RETRY_MS;
      if (failures >= FAILURES_TO_BACKOFF) {
        delay = BACKOFF_MS;
        failures = 0;
      }
      report(host, "disconnected", `getupdates failed: ${(err && err.message) || err}`);
      await host.sleep(delay);
      continue;
    }
    failures = 0;
    report(host, "online");
    const timeout = Number(updates.longpolling_timeout_ms);
    if (Number.isFinite(timeout) && timeout > 0) pollMs = Math.min(timeout, 10 * 60 * 1000);
    for (const msg of Array.isArray(updates.msgs) ? updates.msgs : []) {
      if (!msg || typeof msg !== "object") continue;
      const event = inboundEvent(msg);
      if (!event) continue;
      await rememberPeer(host, event.senderId);
      try {
        await host.deliver(event);
      } catch (err) {
        console.warn(`wechat: message ${event.messageId} was not delivered:`, (err && err.message) || err);
      }
    }
    // An empty cursor means: keep the one there is.
    const next = String(updates.get_updates_buf || "");
    if (next && next !== cursor) {
      cursor = next;
      await host.storage.set("get_updates_buf", cursor);
    }
  }
}

// ---------------------------------------------------------------------------------------------
// Media that comes in
// ---------------------------------------------------------------------------------------------

/**
 * True when url is on the CDN this channel is set up with, or is an https URL of a WeChat host:
 * a message cannot point a download or an upload anywhere else.
 */
function allowedMediaUrl(host, raw) {
  const url = parseHttpUrl(raw);
  if (!url) return false;
  const cdn = parseHttpUrl(cdnBase(host));
  if (cdn && url.scheme === cdn.scheme && url.host === cdn.host) return true;
  return url.scheme === "https" && (url.hostname === "qq.com" || url.hostname.endsWith(".qq.com"));
}

function mediaUrl(host, meta) {
  const full = String(meta.url || "").trim();
  if (full) {
    if (!allowedMediaUrl(host, full)) throw new Error("wechat media url is not on a WeChat host");
    return full;
  }
  const param = String(meta.param || "").trim();
  if (!param) throw new Error("wechat media has no location");
  return `${cdnBase(host)}/download?encrypted_query_param=${encodeURIComponent(param)}`;
}

/**
 * The 16-byte key of a media item, as base64; "" when the item has none (an image may come
 * unencrypted). image_item.aeskey is the key in hex. media.aes_key is base64 of either the 16 key
 * bytes or their 32-character hex form: both are seen.
 */
function mediaKeyBase64(meta) {
  const hexKey = String(meta.hexKey || "").trim();
  if (hexKey) {
    const bytes = hexToBytes(hexKey);
    if (!bytes || bytes.length !== AES_BLOCK) throw new Error("wechat media key: image key is not 16 bytes of hex");
    return bytesToBase64(bytes);
  }
  const encoded = String(meta.aesKey || "").trim();
  if (!encoded) return "";
  const decoded = base64ToBytes(encoded);
  if (decoded && decoded.length === AES_BLOCK) return bytesToBase64(decoded);
  if (decoded && decoded.length === 2 * AES_BLOCK) {
    const bytes = hexToBytes(String.fromCharCode(...decoded));
    if (bytes && bytes.length === AES_BLOCK) return bytesToBase64(bytes);
  }
  throw new Error(`wechat media key: aes_key decodes to ${decoded ? decoded.length : 0} bytes, not a 16-byte key`);
}

async function fetchMedia(host, item) {
  const meta = (item && item.meta) || {};
  const url = mediaUrl(host, meta);
  const keyBase64 = mediaKeyBase64(meta);
  const name = String((item && item.name) || "").trim() || "file";
  const mimeType = String((item && item.mimeType) || "").trim();
  if (!keyBase64) {
    const plain = await host.downloadToCache(url, { fileName: name });
    return mimeType ? { ...plain, mimeType } : plain;
  }
  // The ciphertext goes to a file and is decrypted there: its bytes never enter this module.
  const sealed = await host.downloadToCache(url, { fileName: `${name}.enc` });
  const opened = await host.crypto.aesDecryptCacheFile({
    algorithm: "aes-128-ecb",
    keyBase64,
    inputPath: sealed.path,
    fileName: name,
  });
  const file = { path: opened.path, fileName: opened.fileName, size: opened.size, md5: opened.md5Hex, sha256: opened.sha256Hex };
  if (mimeType) file.mimeType = mimeType;
  return file;
}

// ---------------------------------------------------------------------------------------------
// Messages that go out
// ---------------------------------------------------------------------------------------------

/** Sends one at a time, in the order asked. */
function inOrder(fn) {
  const next = sendChain.then(fn, fn);
  sendChain = next.then(
    () => undefined,
    () => undefined,
  );
  return next;
}

function contextFor(peer) {
  const token = contexts.get(peer) || "";
  if (!token) {
    throw new Error(`wechat sendmessage: no conversation context for ${peer}; WeChat replies need a recent message from the user`);
  }
  return token;
}

/** Sends one finished item; WeChat takes one item per message. Returns the id the send was given. */
async function sendItem(host, peer, item) {
  if (!peer) throw new Error("wechat sendmessage: recipient is required");
  const contextToken = contextFor(peer);
  const clientId = `morph-${host.crypto.randomHex(16)}`;
  const msg = {
    from_user_id: "",
    to_user_id: peer,
    client_id: clientId,
    message_type: MESSAGE_TYPE_BOT,
    message_state: MESSAGE_STATE_FINISH,
    context_token: contextToken,
    item_list: [item],
  };
  try {
    await post(host, "sendmessage", "/ilink/bot/sendmessage", { msg, base_info: baseInfo() }, API_TIMEOUT_MS);
  } catch (err) {
    throw isSessionExpired(err) ? needsReauth(host, err) : err;
  }
  return clientId;
}

async function sendTextTo(host, peer, text) {
  const body = String(text || "").trim();
  if (!body) throw new Error("wechat sendmessage: text is required");
  return sendItem(host, peer, { type: ITEM_TEXT, text_item: { text: body } });
}

function sendText(host, req) {
  const peer = peerOf(req.chatId);
  return inOrder(async () => ({ messageId: await sendTextTo(host, peer, req.text) }));
}

/** The ticket the typing sign needs for a user; "" when WeChat gives none. */
async function typingTicket(host, peer) {
  if (tickets.has(peer)) return tickets.get(peer);
  const body = { ilink_user_id: peer, base_info: baseInfo() };
  const contextToken = contexts.get(peer) || "";
  if (contextToken) body.context_token = contextToken;
  const res = await post(host, "getconfig", "/ilink/bot/getconfig", body, LIGHT_TIMEOUT_MS);
  const ticket = String(res.typing_ticket || "").trim();
  if (ticket) tickets.set(peer, ticket);
  return ticket;
}

/** Shows "typing"; the runtime calls it again every few seconds, which renews the sign. */
async function sendTyping(host, req) {
  const peer = peerOf(req.chatId);
  if (!peer) return;
  const ticket = await typingTicket(host, peer);
  if (!ticket) return;
  await post(host, "sendtyping", "/ilink/bot/sendtyping", { ilink_user_id: peer, typing_ticket: ticket, status: 1, base_info: baseInfo() }, LIGHT_TIMEOUT_MS);
}

function baseName(path) {
  return String(path || "").replace(/\\/g, "/").split("/").pop() || "";
}

function mimeForFile(req, name) {
  const given = String(req.mimeType || "").split(";")[0].trim().toLowerCase();
  if (given) return given;
  const dot = name.lastIndexOf(".");
  const ext = dot >= 0 ? name.slice(dot + 1).toLowerCase() : "";
  return IMAGE_EXTENSIONS[ext] || VIDEO_EXTENSIONS[ext] || "";
}

/**
 * How a file goes: a photo (send_photo) as an image shown in the chat, a video as a video, and
 * anything else as a file. A picture sent to a contact, which has no way to say how, goes as an
 * image too.
 */
function uploadKindFor(req, mimeType) {
  const isImage = mimeType.startsWith("image/") && mimeType !== "image/svg+xml";
  if (isImage && (req.as === "photo" || String(req.target || "").trim())) return UPLOAD_IMAGE;
  if (mimeType.startsWith("video/") && req.as !== "photo") return UPLOAD_VIDEO;
  return UPLOAD_FILE;
}

/**
 * Puts the ciphertext on the CDN, which answers with the download parameter in a header. A
 * server error is tried again twice; an error of the request (4xx) is not.
 */
async function postCiphertext(host, target, path) {
  let last = null;
  for (let attempt = 1; attempt <= UPLOAD_ATTEMPTS; attempt++) {
    let res;
    try {
      res = await host.uploadFile(target, { filePath: path, contentType: "application/octet-stream", timeoutMs: MEDIA_TIMEOUT_MS });
    } catch (err) {
      last = err;
      continue;
    }
    if (res.status >= 400 && res.status < 500) throw apiError("cdn upload", { status: res.status, text: `wechat cdn upload: HTTP ${res.status}` });
    if (res.status !== 200) {
      last = apiError("cdn upload", { status: res.status, text: `wechat cdn upload: HTTP ${res.status}` });
      continue;
    }
    const param = String((res.headers && res.headers["x-encrypted-param"]) || "").trim();
    if (param) return param;
    last = new Error("wechat cdn upload: no x-encrypted-param in the response");
  }
  throw last;
}

/**
 * Encrypts the file with a new key and uploads it for peer. Returns what a message needs to name
 * it. The file is encrypted on disk, a block at a time: its bytes never enter this module.
 */
async function uploadMedia(host, peer, kind, path, name) {
  const keyHex = host.crypto.randomHex(AES_BLOCK);
  const keyBase64 = bytesToBase64(hexToBytes(keyHex));
  const fileKey = host.crypto.randomHex(16);
  const sealed = await host.crypto.aesEncryptCacheFile({ algorithm: "aes-128-ecb", keyBase64, inputPath: path, fileName: `${name}.enc` });
  // WeChat asks for the plain file's size and MD5 before the upload. Decrypting what was just
  // written gives both, and checks the ciphertext on the way.
  const plain = await host.crypto.aesDecryptCacheFile({ algorithm: "aes-128-ecb", keyBase64, inputPath: sealed.path, fileName: `${name}.check` });
  if (plain.size <= 0) throw new Error("wechat upload: file is empty");

  let res;
  try {
    res = await post(
      host,
      "getuploadurl",
      "/ilink/bot/getuploadurl",
      {
        filekey: fileKey,
        media_type: kind,
        to_user_id: peer,
        rawsize: plain.size,
        rawfilemd5: plain.md5Hex,
        filesize: sealed.size,
        no_need_thumb: true,
        aeskey: keyHex,
        base_info: baseInfo(),
      },
      API_TIMEOUT_MS,
    );
  } catch (err) {
    throw isSessionExpired(err) ? needsReauth(host, err) : err;
  }
  let target = String(res.upload_full_url || "").trim();
  const uploadParam = String(res.upload_param || "").trim();
  if (target) {
    if (!allowedMediaUrl(host, target)) throw new Error("wechat upload url is not on a WeChat host");
  } else if (uploadParam) {
    target = `${cdnBase(host)}/upload?encrypted_query_param=${encodeURIComponent(uploadParam)}&filekey=${fileKey}`;
  } else {
    throw new Error("wechat getuploadurl returned no upload url");
  }
  const downloadParam = await postCiphertext(host, target, sealed.path);
  return {
    // A message carries the key's hex form, base64 encoded.
    media: { encrypt_query_param: downloadParam, aes_key: bytesToBase64(asciiBytes(keyHex)), encrypt_type: 1 },
    size: plain.size,
    ciphertextSize: sealed.size,
  };
}

async function sendFileTo(host, peer, req) {
  if (!peer) throw new Error("wechat sendmessage: recipient is required");
  // Without a conversation to reply in nothing can be sent: say so before the upload.
  contextFor(peer);
  const name = (baseName(req.name) || baseName(req.path) || "file").replace(/["\r\n]/g, "");
  const kind = uploadKindFor(req, mimeForFile(req, name));
  const caption = String(req.caption || "").trim();
  if (caption) await sendTextTo(host, peer, caption);
  const uploaded = await uploadMedia(host, peer, kind, req.path, name);
  let item;
  if (kind === UPLOAD_IMAGE) item = { type: ITEM_IMAGE, image_item: { media: uploaded.media, mid_size: uploaded.ciphertextSize } };
  else if (kind === UPLOAD_VIDEO) item = { type: ITEM_VIDEO, video_item: { media: uploaded.media, video_size: uploaded.ciphertextSize } };
  else item = { type: ITEM_FILE, file_item: { media: uploaded.media, file_name: name, len: String(uploaded.size) } };
  await sendItem(host, peer, item);
}

function sendFile(host, req) {
  const peer = peerOf(req.peerId) || peerOf(req.target) || peerOf(req.chatId);
  return inOrder(() => sendFileTo(host, peer, req));
}

function sendProactive(host, req) {
  const peer = peerOf(req.peerId) || peerOf(req.target);
  if (!peer) throw new Error(`wechat: ${JSON.stringify(String(req.target || ""))} is not a WeChat user`);
  return inOrder(async () => {
    if (String(req.filePath || "").trim()) {
      await sendFileTo(host, peer, { target: req.target, path: req.filePath, name: req.fileName, caption: req.caption || req.text });
      return;
    }
    await sendTextTo(host, peer, req.text);
  });
}

/** The configured owners, else whoever has written to the bot: the user who bound it. */
async function notifyTargets(host) {
  const owners = ownerIds(host);
  if (owners.length > 0) return owners.map((id) => `wechat_user:${id}`);
  await loadPeers(host);
  return peers.map((id) => `wechat_user:${id}`);
}

// ---------------------------------------------------------------------------------------------
// Signing in
// ---------------------------------------------------------------------------------------------

/**
 * The API URL of a redirect host. Only a bare host name is taken, so that a redirect cannot point
 * the sign-in at a path, a user name, a port or another scheme.
 */
function redirectBaseUrl(raw) {
  const name = String(raw === undefined || raw === null ? "" : raw).trim();
  if (!name || name.length > 253 || !/^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$/.test(name) || name.includes("..")) {
    throw new Error("wechat redirect host is invalid");
  }
  return `https://${name.toLowerCase()}`;
}

/** The host a sign-in is polled at: the one a redirect named, checked again, else where it started. */
function loginBase(state) {
  const base = String((state && state.base) || "").trim();
  if (!base) return DEFAULT_BASE_URL;
  if (!base.startsWith("https://")) throw new Error("wechat redirect host is invalid");
  return redirectBaseUrl(base.slice("https://".length));
}

async function loginStart(host) {
  const res = await host.fetch(`${DEFAULT_BASE_URL}/ilink/bot/get_bot_qrcode?bot_type=${BOT_TYPE}`, {
    method: "POST",
    headers: { ...commonHeaders(), "Content-Type": "application/json", AuthorizationType: "ilink_bot_token", "X-WECHAT-UIN": randomUin(host) },
    body: JSON.stringify({ local_token_list: [] }),
    timeoutMs: API_TIMEOUT_MS,
  });
  if (!res.ok) throw new Error(`wechat get_bot_qrcode: HTTP ${res.status}`);
  const body = parseBody("get_bot_qrcode", res.text);
  const qrcode = String(body.qrcode || "").trim();
  if (!qrcode) throw new Error("wechat get_bot_qrcode: no qrcode in the response");
  // What to scan is the link WeChat gives; a server that gives none is scanned by the code itself.
  const qrText = String(body.qrcode_img_content || "").trim() || qrcode;
  return { state: { qrcode }, qrText, message: "Scan the QR code with WeChat." };
}

async function loginPoll(host, req) {
  const state = (req && req.state) || {};
  const qrcode = String(state.qrcode || "").trim();
  if (!qrcode) return { status: "error", message: "The sign-in was not started; start again." };
  const base = loginBase(state);
  let query = `qrcode=${encodeURIComponent(qrcode)}`;
  const verifyCode = String((req && req.verifyCode) || "").trim();
  if (verifyCode) query += `&verify_code=${encodeURIComponent(verifyCode)}`;

  let body;
  try {
    // This call carries the app headers but no bot credentials.
    const res = await host.fetch(`${base}/ilink/bot/get_qrcode_status?${query}`, { headers: commonHeaders(), timeoutMs: LOGIN_POLL_MS });
    if (!res.ok) throw new Error(`wechat get_qrcode_status: HTTP ${res.status}`);
    body = parseBody("get_qrcode_status", res.text);
  } catch (err) {
    // The server holds the request until the status changes: one cut short is still waiting.
    if (isTimeout(err)) return { status: "wait", state, message: "Waiting for the QR code to be scanned." };
    throw err;
  }

  switch (String(body.status || "wait")) {
    case "wait":
      return { status: "wait", state, message: "Waiting for the QR code to be scanned." };
    case "scaned":
      return { status: "scanned", state, message: "Scanned; confirm the login on the phone." };
    case "need_verifycode":
      return { status: "need_code", state, message: "Enter the verification code shown on the phone." };
    case "scaned_but_redirect":
      // The rest of the sign-in is polled at the host WeChat names.
      return { status: "scanned", state: { qrcode, base: redirectBaseUrl(body.redirect_host) }, message: "Scanned; confirm the login on the phone." };
    case "expired":
      return { status: "expired", message: "The QR code expired; start again for a new one." };
    case "verify_code_blocked":
      return { status: "error", message: "Too many wrong verification codes; start again." };
    case "binded_redirect":
      return { status: "error", message: "This WeChat bot is already connected to this agent." };
    case "confirmed": {
      const token = String(body.bot_token || "").trim();
      const botId = String(body.ilink_bot_id || "").trim();
      if (!token || !botId) throw new Error("wechat login confirmed without a bot token or bot id");
      const named = String(body.baseurl || "").trim().replace(/\/+$/, "");
      if (named && !parseHttpUrl(named)) throw new Error("wechat login confirmed with an invalid api host");
      return {
        status: "confirmed",
        account: botId,
        message: "Connected.",
        secrets: { bot_token: token },
        values: { bot_id: botId, base_url: named || base },
      };
    }
    default:
      return { status: "wait", state, message: "Waiting." };
  }
}

export default { run, sendText, sendTyping, sendFile, fetchMedia, sendProactive, notifyTargets, loginStart, loginPoll };
