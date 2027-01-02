// Mixin Messenger as a channel: the Blaze WebSocket for what comes in, the HTTP API for what goes
// out.
//
// A chat is a conversation's UUID and a sender their user UUID: with the "mixin:" prefix they are
// the contact IDs the Go runtime used, so contacts saved before Mixin was a plugin still name the
// same people and conversations.
//
// Every request is signed: an EdDSA JWT over the method, the path and the body, made with the
// bot's session key. Blaze frames are gzipped JSON in binary WebSocket frames. An ENCRYPTED_*
// message is sealed for each device session of its recipient (see "The session envelope").

const DEFAULT_API_BASE = "https://api.mixin.one";
const DEFAULT_BLAZE_URL = "wss://blaze.mixin.one/";
const BLAZE_PROTOCOL = "Mixin-Blaze-1";
const TOKEN_TTL_SEC = 300;
const KEEPALIVE_MS = 25000;
const USER_CACHE_MS = 7 * 24 * 60 * 60 * 1000;
const USER_MISS_MS = 10 * 60 * 1000;
const RETRY_MAX_MS = 30000;
const SEND_ATTEMPTS = 4;
const SENT_KEPT = 300;
const BATCH_MESSAGES = 100;
const BATCH_BYTES = 120000;
const IMAGE_MAX_BYTES = 5 * 1024 * 1024;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const NIL_UUID = "00000000-0000-0000-0000-000000000000";
// The X25519 base point: a private key's public key is the "shared key" of it and this point.
const X25519_BASEPOINT = "CQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=";

// Who the bot is, from GET /me.
const bot = { userId: "", appId: "", identityNumber: "", name: "", avatarUrl: "" };
// The keystore in use, parsed once for each value of the setting.
const keystore = { raw: null, value: null };
// Profiles of senders, by user UUID, and user UUIDs by Mixin ID.
const users = new Map();
const identities = new Map();
// Conversations, by UUID: { category, name, recipients }. Dropped when Mixin says one changed.
const conversations = new Map();
const conversationGenerations = new Map();
// Device sessions of recipients, by user UUID.
const sessions = new Map();
// Who each direct conversation is with, learnt from the messages that came in it: who to write
// to when Mixin cannot be asked about the conversation.
const directWith = new Map();
// The IDs of messages this bot sent: a quote of one answers the bot. Kept in host.storage too.
let sent = [];
let sentLoaded = false;
// Messages taken from Blaze and not acknowledged yet, by message_id.
const inFlight = new Set();
// One queue of deliveries per conversation, so its messages reach the runtime in order.
const queues = new Map();
// The conversation each open approval was asked in.
const approvalChats = new Map();
// The connection in use; acknowledgements go to it.
let connection = null;

// ---------------------------------------------------------------------------------------------
// Bytes
// ---------------------------------------------------------------------------------------------

const B64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

function toBase64(bytes) {
  let out = "";
  for (let i = 0; i < bytes.length; i += 3) {
    const a = bytes[i];
    const b = i + 1 < bytes.length ? bytes[i + 1] : 0;
    const c = i + 2 < bytes.length ? bytes[i + 2] : 0;
    out += B64[a >> 2] + B64[((a & 3) << 4) | (b >> 4)];
    out += i + 1 < bytes.length ? B64[((b & 15) << 2) | (c >> 6)] : "=";
    out += i + 2 < bytes.length ? B64[c & 63] : "=";
  }
  return out;
}

// Base64 as Mixin writes it: URL-safe, without padding.
function toBase64URL(bytes) {
  return toBase64(bytes).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

// Reads standard or URL-safe base64, padded or not.
function fromBase64(text) {
  const clean = String(text || "").replace(/-/g, "+").replace(/_/g, "/").replace(/[^A-Za-z0-9+/]/g, "");
  const out = new Uint8Array(Math.floor((clean.length * 3) / 4));
  let n = 0;
  for (let i = 0; i < clean.length; i += 4) {
    const a = B64.indexOf(clean[i]);
    const b = i + 1 < clean.length ? B64.indexOf(clean[i + 1]) : 0;
    const c = i + 2 < clean.length ? B64.indexOf(clean[i + 2]) : -1;
    const d = i + 3 < clean.length ? B64.indexOf(clean[i + 3]) : -1;
    out[n++] = (a << 2) | (b >> 4);
    if (c >= 0) out[n++] = ((b & 15) << 4) | (c >> 2);
    if (d >= 0) out[n++] = ((c & 3) << 6) | d;
  }
  return out.subarray(0, n);
}

function fromHex(hex) {
  const out = new Uint8Array(hex.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(hex.substr(i * 2, 2), 16);
  return out;
}

function toHex(bytes) {
  let out = "";
  for (let i = 0; i < bytes.length; i++) out += (bytes[i] < 16 ? "0" : "") + bytes[i].toString(16);
  return out;
}

function utf8Encode(text) {
  const str = String(text);
  const out = [];
  for (let i = 0; i < str.length; i++) {
    let code = str.charCodeAt(i);
    if (code >= 0xd800 && code <= 0xdbff && i + 1 < str.length) {
      const low = str.charCodeAt(i + 1);
      if (low >= 0xdc00 && low <= 0xdfff) {
        code = 0x10000 + ((code - 0xd800) << 10) + (low - 0xdc00);
        i++;
      }
    }
    if (code >= 0xd800 && code <= 0xdfff) code = 0xfffd;
    if (code < 0x80) out.push(code);
    else if (code < 0x800) out.push(0xc0 | (code >> 6), 0x80 | (code & 63));
    else if (code < 0x10000) out.push(0xe0 | (code >> 12), 0x80 | ((code >> 6) & 63), 0x80 | (code & 63));
    else out.push(0xf0 | (code >> 18), 0x80 | ((code >> 12) & 63), 0x80 | ((code >> 6) & 63), 0x80 | (code & 63));
  }
  return Uint8Array.from(out);
}

function utf8Decode(bytes) {
  const chunks = [];
  let units = [];
  for (let i = 0; i < bytes.length; ) {
    const a = bytes[i++];
    let code = 0xfffd;
    if (a < 0x80) code = a;
    else if (a >= 0xc2 && a < 0xe0 && i < bytes.length) code = ((a & 31) << 6) | (bytes[i++] & 63);
    else if (a >= 0xe0 && a < 0xf0 && i + 1 < bytes.length) {
      code = ((a & 15) << 12) | ((bytes[i] & 63) << 6) | (bytes[i + 1] & 63);
      i += 2;
    } else if (a >= 0xf0 && a < 0xf5 && i + 2 < bytes.length) {
      code = ((a & 7) << 18) | ((bytes[i] & 63) << 12) | ((bytes[i + 1] & 63) << 6) | (bytes[i + 2] & 63);
      i += 3;
    }
    if (code >= 0x10000) {
      code -= 0x10000;
      units.push(0xd800 + (code >> 10), 0xdc00 + (code & 0x3ff));
    } else {
      units.push(code);
    }
    if (units.length >= 4096) {
      chunks.push(String.fromCharCode.apply(null, units));
      units = [];
    }
  }
  if (units.length > 0) chunks.push(String.fromCharCode.apply(null, units));
  return chunks.join("");
}

function concat(parts) {
  let size = 0;
  for (const part of parts) size += part.length;
  const out = new Uint8Array(size);
  let at = 0;
  for (const part of parts) {
    out.set(part, at);
    at += part.length;
  }
  return out;
}

// ---------------------------------------------------------------------------------------------
// UUIDs
// ---------------------------------------------------------------------------------------------

// A UUID in its usual form, or "" for anything else and for the nil UUID.
function uuidOf(value) {
  const text = String(value === undefined || value === null ? "" : value).trim().toLowerCase();
  return UUID.test(text) && text !== NIL_UUID ? text : "";
}

function hexToUUID(hex) {
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20, 32)}`;
}

function uuidBytes(id) {
  return fromHex(id.replace(/-/g, ""));
}

function randomUUID(host) {
  const bytes = fromHex(host.crypto.randomHex(16));
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  return hexToUUID(toHex(bytes));
}

// A UUID made of the MD5 of a text, the way Mixin derives one ID from others.
function md5UUID(host, text) {
  const bytes = fromHex(host.crypto.md5Hex(text));
  bytes[6] = (bytes[6] & 0x0f) | 0x30;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  return hexToUUID(toHex(bytes));
}

// The conversation of two users: the same for both, whoever asks. Mixin clients compute it so,
// and so does internal/mixinapi (UniqueConversationID).
function uniqueConversationId(host, userId, recipientId) {
  const [left, right] = userId < recipientId ? [userId, recipientId] : [recipientId, userId];
  return md5UUID(host, left + right);
}

// The ID of the copy of a message one recipient gets.
function recipientMessageId(host, messageId, recipientId) {
  return md5UUID(host, messageId + recipientId);
}

// ---------------------------------------------------------------------------------------------
// Settings, the keystore and signed requests
// ---------------------------------------------------------------------------------------------

function configText(host, key) {
  const value = host.config[key];
  return value === undefined || value === null ? "" : String(value).trim();
}

function parseList(raw) {
  const out = [];
  for (const part of String(raw || "").split(/[\s,]+/)) {
    const item = part.trim();
    if (item && !out.includes(item)) out.push(item);
  }
  return out;
}

function apiBase(host) {
  return (configText(host, "api_base_url") || DEFAULT_API_BASE).replace(/\/+$/, "");
}

function retryBaseMs(host) {
  const ms = Number(host.config.delivery_retry_ms);
  return ms > 0 ? ms : 1000;
}

function parseJSON(text) {
  try {
    return text ? JSON.parse(text) : null;
  } catch (_) {
    return null;
  }
}

function errorText(err) {
  return err && err.message ? err.message : String(err);
}

// An Ed25519 seed or private key, written in hex or in any base64, as standard base64.
function privateKeyBase64(value) {
  const text = String(value || "").trim();
  if (!text) throw new Error("mixin keystore has no private_key");
  const candidates = [];
  if (/^[0-9a-fA-F]+$/.test(text) && text.length % 2 === 0) candidates.push(fromHex(text));
  if (/^[A-Za-z0-9+/_-]+=*$/.test(text)) candidates.push(fromBase64(text));
  for (const bytes of candidates) {
    if (bytes.length === 32 || bytes.length === 64) return toBase64(bytes);
  }
  throw new Error("mixin keystore private_key must be an Ed25519 seed or private key in Base64URL, Base64 or hexadecimal");
}

// What is wrong with a keystore that credentials() refused, as text that is safe to show: the
// keystore and each of its values are taken out of it, should an error of the host quote one.
function keystoreProblem(host, err) {
  let text = errorText(err).replace(/\.+$/, "");
  const raw = configText(host, "keystore_json");
  const file = parseJSON(raw);
  const values = file && typeof file === "object" ? Object.values(file) : [];
  for (const value of [raw, ...values]) {
    const secret = typeof value === "string" ? value.trim() : "";
    if (secret.length >= 8) text = text.split(secret).join("[redacted]");
  }
  return text;
}

// The bot's keystore: who it is (app_id or client_id), its session and the session's key.
function credentials(host) {
  const raw = configText(host, "keystore_json");
  if (keystore.raw === raw && keystore.value) return keystore.value;
  if (!raw) throw new Error("mixin keystore_json is required");
  const file = parseJSON(raw);
  if (!file || typeof file !== "object" || Array.isArray(file)) throw new Error("mixin keystore_json is not a JSON object");
  const clientId = uuidOf(String(file.app_id || "").trim() ? file.app_id : file.client_id);
  if (!clientId) throw new Error("mixin keystore client_id (app_id) must be a non-zero UUID");
  const sessionId = uuidOf(file.session_id);
  if (!sessionId) throw new Error("mixin keystore session_id must be a non-zero UUID");
  const privateKey = privateKeyBase64(String(file.session_private_key || "").trim() ? file.session_private_key : file.private_key);
  // Signing once shows the key is one the runtime can use, before anything is sent with it.
  host.crypto.ed25519SignBase64({ privateKeyBase64: privateKey, data: "mixin" });
  const curvePrivate = host.crypto.ed25519PrivateToX25519Base64(privateKey);
  const curvePublic = host.crypto.x25519SharedKeyBase64({ privateKeyBase64: curvePrivate, publicKeyBase64: X25519_BASEPOINT });
  keystore.raw = raw;
  keystore.value = { clientId, sessionId, privateKey, curvePrivate, curvePublic };
  return keystore.value;
}

// The token of one request: an EdDSA JWT whose `sig` is the SHA-256 of the method, the path with
// its query, and the body.
function signToken(host, method, uri, body) {
  const creds = credentials(host);
  const now = Math.floor(Date.now() / 1000);
  const header = toBase64URL(utf8Encode(JSON.stringify({ alg: "EdDSA", typ: "JWT" })));
  const claims = toBase64URL(
    utf8Encode(
      JSON.stringify({
        uid: creds.clientId,
        sid: creds.sessionId,
        iat: now,
        exp: now + TOKEN_TTL_SEC,
        jti: randomUUID(host),
        sig: host.crypto.sha256Hex(method + uri + (body || "")),
        scp: "FULL",
      })
    )
  );
  const unsigned = `${header}.${claims}`;
  return `${unsigned}.${host.crypto.ed25519SignBase64({ privateKeyBase64: creds.privateKey, data: unsigned, urlSafe: true })}`;
}

function apiError(what, status, parsed) {
  const info = (parsed && parsed.error) || {};
  const code = Number(info.code) || 0;
  const reason = info.description ? String(info.description) : `HTTP ${status}`;
  const err = new Error(`mixin ${what} failed: ${code ? `code ${code}: ` : ""}${reason}`);
  err.status = Number(info.status) || status;
  err.httpStatus = status;
  err.mixinCode = code;
  err.unauthorized = status === 401 || err.status === 401 || code === 401;
  err.notFound = status === 404 || err.status === 404 || code === 404;
  return err;
}

// Calls the API and returns the answer's `data`.
async function mixinApi(host, method, path, body) {
  const text = body === undefined ? "" : JSON.stringify(body);
  const init = { method, headers: { Authorization: `Bearer ${signToken(host, method, path, text)}`, Accept: "application/json" } };
  if (body !== undefined) {
    init.headers["Content-Type"] = "application/json";
    init.body = text;
  }
  const res = await host.fetch(`${apiBase(host)}${path}`, init);
  const parsed = parseJSON(res.text);
  if (!res.ok || !parsed || parsed.error) {
    const err = apiError(`${method} ${path.split("?")[0]}`, res.status, parsed);
    const after = Number(res.headers && res.headers["retry-after"]);
    if (after > 0) err.retryAfterMs = after * 1000;
    throw err;
  }
  return parsed.data;
}

// A request that sends messages, tried again when Mixin is busy or cannot be reached: not when
// it refuses the request.
async function mixinSend(host, path, body) {
  for (let attempt = 0; ; attempt++) {
    try {
      return await mixinApi(host, "POST", path, body);
    } catch (err) {
      const status = err && err.httpStatus ? err.httpStatus : 0;
      const refused = err && (err.unauthorized || (status >= 400 && status < 500 && status !== 408 && status !== 429));
      if (refused || attempt + 1 >= SEND_ATTEMPTS) throw err;
      await host.sleep(err && err.retryAfterMs ? err.retryAfterMs : Math.min(retryBaseMs(host) * 2 ** attempt, RETRY_MAX_MS));
    }
  }
}

// ---------------------------------------------------------------------------------------------
// The session envelope
//
// An ENCRYPTED_* message's data, as bytes:
//
//   1 byte    version, 1
//   2 bytes   the number of sessions, little-endian
//   32 bytes  the sender's X25519 public key (its Ed25519 session key, converted)
//   64 bytes  for each session: its UUID (16), an IV (16), and the message key (16) padded to
//             32 bytes with PKCS#7 and encrypted with AES-256-CBC under the X25519 secret the
//             sender shares with that session
//   12 bytes  the nonce of the body
//   the rest  the body, encrypted with AES-128-GCM under the message key, tag last
//
// It is what internal/mixinapi (encryptMessageData, decryptMessageData) writes and reads; the
// tests of the plugin check each against the other.
// ---------------------------------------------------------------------------------------------

function sealForSessions(host, dataBase64, recipientSessions) {
  if (recipientSessions.length === 0 || recipientSessions.length > 0xffff) throw new Error("mixin recipient sessions count is invalid");
  const creds = credentials(host);
  const key = host.crypto.randomHex(16);
  const nonce = host.crypto.randomHex(12);
  const body = host.crypto.aesEncryptBase64({
    algorithm: "aes-128-gcm",
    keyBase64: toBase64(fromHex(key)),
    ivBase64: toBase64(fromHex(nonce)),
    data: { base64: toBase64(fromBase64(dataBase64)) },
  });
  const parts = [Uint8Array.from([1, recipientSessions.length & 0xff, recipientSessions.length >> 8]), fromBase64(creds.curvePublic)];
  for (const session of recipientSessions) {
    const sessionId = uuidOf(session.session_id);
    const publicKey = fromBase64(session.public_key);
    if (!sessionId || publicKey.length !== 32) throw new Error("mixin session is invalid");
    const shared = host.crypto.x25519SharedKeyBase64({ privateKeyBase64: creds.curvePrivate, publicKeyBase64: toBase64(publicKey) });
    const iv = host.crypto.randomHex(16);
    const wrapped = host.crypto.aesEncryptBase64({
      algorithm: "aes-256-cbc",
      keyBase64: shared,
      ivBase64: toBase64(fromHex(iv)),
      data: { base64: toBase64(fromHex(key)) },
    });
    parts.push(uuidBytes(sessionId), fromHex(iv), fromBase64(wrapped));
  }
  parts.push(fromHex(nonce), fromBase64(body));
  return toBase64URL(concat(parts));
}

// Opens an envelope sealed for this bot's session and returns the message's data in base64.
function openEnvelope(host, dataBase64) {
  const creds = credentials(host);
  const data = fromBase64(dataBase64);
  if (data.length < 35 + 12 + 16 || data[0] !== 1) throw new Error("encrypted mixin message format is invalid");
  const count = data[1] | (data[2] << 8);
  const prefix = 35 + count * 64;
  if (count === 0 || prefix + 12 + 16 > data.length) throw new Error("encrypted mixin message sessions are invalid");
  const wanted = creds.sessionId.replace(/-/g, "");
  let key = "";
  for (let offset = 35; offset < prefix; offset += 64) {
    if (toHex(data.subarray(offset, offset + 16)) !== wanted) continue;
    const shared = host.crypto.x25519SharedKeyBase64({ privateKeyBase64: creds.curvePrivate, publicKeyBase64: toBase64(data.subarray(3, 35)) });
    key = host.crypto.aesDecryptBase64({
      algorithm: "aes-256-cbc",
      keyBase64: shared,
      ivBase64: toBase64(data.subarray(offset + 16, offset + 32)),
      data: { base64: toBase64(data.subarray(offset + 32, offset + 64)) },
    });
    break;
  }
  if (!key || fromBase64(key).length !== 16) throw new Error("encrypted mixin message does not contain the current session");
  return host.crypto.aesDecryptBase64({
    algorithm: "aes-128-gcm",
    keyBase64: key,
    ivBase64: toBase64(data.subarray(prefix, prefix + 12)),
    data: { base64: toBase64(data.subarray(prefix + 12)) },
  });
}

// The checksum Mixin compares with its own list of a recipient's sessions: the MD5 of their IDs,
// in the order they are sent.
function sessionChecksum(host, recipientSessions) {
  return host.crypto.md5Hex(recipientSessions.map((session) => session.session_id).join(""));
}

function keepSessions(list, onlyUser) {
  const byUser = new Map();
  for (const session of Array.isArray(list) ? list : []) {
    const userId = uuidOf(session && session.user_id) || onlyUser || "";
    const sessionId = uuidOf(session && session.session_id);
    const publicKey = session && session.public_key ? String(session.public_key).trim() : "";
    if (!userId || !sessionId || !/^[A-Za-z0-9+/_-]+=*$/.test(publicKey) || fromBase64(publicKey).length !== 32) continue;
    if (!byUser.has(userId)) byUser.set(userId, []);
    byUser.get(userId).push({ session_id: sessionId, public_key: publicKey });
  }
  for (const [userId, items] of byUser) {
    items.sort((a, b) => (a.session_id < b.session_id ? -1 : a.session_id > b.session_id ? 1 : 0));
    sessions.set(userId, items);
  }
}

// The device sessions of each recipient, asked for once and kept until Mixin says they changed.
async function recipientSessions(host, recipientIds) {
  const missing = recipientIds.filter((id) => !(sessions.get(id) || []).length);
  if (missing.length > 0) {
    keepSessions(await mixinApi(host, "POST", "/sessions/fetch", missing), missing.length === 1 ? missing[0] : "");
  }
  const out = new Map();
  for (const id of recipientIds) out.set(id, sessions.get(id) || []);
  return out;
}

// ---------------------------------------------------------------------------------------------
// People and conversations
// ---------------------------------------------------------------------------------------------

function readUser(data) {
  const user = data || {};
  const nestedAppId = user.app && user.app.app_id !== undefined && user.app.app_id !== null ? String(user.app.app_id).trim() : "";
  const topAppId = user.app_id !== undefined && user.app_id !== null ? String(user.app_id).trim() : "";
  const appId = nestedAppId || topAppId;
  return {
    userId: uuidOf(user.user_id),
    identityNumber: user.identity_number ? String(user.identity_number).trim() : "",
    name: user.full_name ? String(user.full_name).trim() : "",
    avatarUrl: user.avatar_url ? String(user.avatar_url).trim() : "",
    appId,
    // Another bot has an app.
    isBot: Boolean(appId),
  };
}

// A sender's profile. When it cannot be read the message is answered all the same, under the
// sender's ID, and the profile is not asked for again for a while.
async function userProfile(host, userId) {
  const cached = users.get(userId);
  if (cached && cached.expires > Date.now()) return cached.user;
  let entry;
  try {
    const user = readUser(await mixinApi(host, "GET", `/users/${userId}`));
    entry = { user: { ...user, userId }, expires: Date.now() + USER_CACHE_MS };
    if (user.identityNumber) identities.set(user.identityNumber, userId);
  } catch (err) {
    console.warn(`mixin profile of ${userId} could not be read:`, errorText(err));
    entry = { user: (cached && cached.user) || { userId, identityNumber: "", name: "", isBot: false }, expires: Date.now() + USER_MISS_MS };
  }
  users.set(userId, entry);
  return entry.user;
}

// The user UUID of a Mixin ID (the number on a profile).
async function userByIdentity(host, identityNumber) {
  const known = identities.get(identityNumber);
  if (known) return known;
  const user = readUser(await mixinApi(host, "GET", `/search/${encodeURIComponent(identityNumber)}`));
  if (!user.userId) throw new Error(`mixin user ${identityNumber} was not found`);
  identities.set(identityNumber, user.userId);
  return user.userId;
}

function readConversation(data) {
  const conversation = data || {};
  const recipients = [];
  for (const participant of Array.isArray(conversation.participants) ? conversation.participants : []) {
    const userId = uuidOf(participant && participant.user_id);
    if (userId && userId !== bot.userId && !recipients.includes(userId)) recipients.push(userId);
  }
  recipients.sort();
  return {
    category: String(conversation.category || "").toUpperCase() === "CONTACT" ? "CONTACT" : "GROUP",
    name: conversation.name ? String(conversation.name).trim() : "",
    recipients,
  };
}

function forgetConversation(conversationId) {
  conversations.delete(conversationId);
  conversationGenerations.set(conversationId, (conversationGenerations.get(conversationId) || 0) + 1);
}

// A conversation as Mixin describes it, kept until one of its system messages says it changed.
// A read that was under way when such a message came is not kept.
async function conversationInfo(host, conversationId) {
  const cached = conversations.get(conversationId);
  if (cached) return cached;
  const generation = conversationGenerations.get(conversationId) || 0;
  const info = readConversation(await mixinApi(host, "GET", `/conversations/${conversationId}`));
  if ((conversationGenerations.get(conversationId) || 0) === generation) conversations.set(conversationId, info);
  return info;
}

// What kind of conversation a message came in. Without an answer from the API it is guessed for
// this message only: the conversation of two people has an ID made of theirs.
async function conversationOf(host, conversationId, senderId) {
  try {
    return await conversationInfo(host, conversationId);
  } catch (err) {
    console.warn(`mixin conversation ${conversationId} could not be read:`, errorText(err));
    const direct = uniqueConversationId(host, bot.userId, senderId) === conversationId;
    return { category: direct ? "CONTACT" : "GROUP", name: "", recipients: direct ? [senderId] : [] };
  }
}

function conversationAllowed(host, conversationId) {
  const allowed = parseList(host.config.allowed_conversation_ids).map((id) => id.toLowerCase());
  return allowed.length === 0 || allowed.includes(conversationId);
}

function isOwner(host, user) {
  const owners = parseList(host.config.owner_user_ids).map((id) => id.replace(/^mixin:/i, "").replace(/^@/, "").toLowerCase());
  return owners.includes(user.userId) || Boolean(user.identityNumber && owners.includes(user.identityNumber));
}

// ---------------------------------------------------------------------------------------------
// Sending
// ---------------------------------------------------------------------------------------------

async function loadSent(host) {
  if (sentLoaded) return;
  sentLoaded = true;
  try {
    const stored = await host.storage.get("sent");
    if (Array.isArray(stored)) sent = stored.map(String).concat(sent).slice(-SENT_KEPT);
  } catch (_) {}
}

// Awaited by the send, so no write is left behind it when the channel stops.
async function rememberSent(host, id) {
  if (!id || sent.includes(id)) return;
  sent.push(id);
  if (sent.length > SENT_KEPT) sent.splice(0, sent.length - SENT_KEPT);
  try {
    await host.storage.set("sent", sent);
  } catch (_) {}
}

// True when a quoted message is one this bot sent: by its ID, or by the ID of the copy the person
// who quotes it was sent.
function sentByBot(host, quoteId, senderId) {
  if (!quoteId) return false;
  return sent.includes(quoteId) || sent.some((id) => recipientMessageId(host, id, senderId) === quoteId);
}

// Where a message goes: the conversation, and the people in it who are sent a copy each when it
// is encrypted. `raw` is a conversation's UUID (what a reply is sent to), or a target of a send
// that answers nothing:
//
//   mixin:<uuid>               a conversation when Mixin knows one by that ID, else a user
//   mixin:user:<uuid>          a user: the direct conversation with them, opened when there is none
//   mixin:conversation:<uuid>  a conversation
//   mixin:@<mixin id>          a user, by the number on their profile
async function destination(host, raw) {
  let value = String(raw || "").trim().replace(/^mixin:/i, "").trim();
  let kind = "";
  const named = /^(user|conversation):(.*)$/i.exec(value);
  if (named) {
    kind = named[1].toLowerCase();
    value = named[2].trim();
  }
  let userId = "";
  if (/^@\d+$/.test(value)) {
    userId = await userByIdentity(host, value.slice(1));
  } else {
    const id = uuidOf(value);
    if (!id) throw new Error(`invalid mixin target: ${String(raw || "").trim() || "(empty)"}`);
    if (kind === "user") userId = id;
    if (!userId) {
      try {
        const info = await conversationInfo(host, id);
        return { conversationId: id, recipients: info.recipients.length > 0 ? info.recipients : directRecipients(id) };
      } catch (err) {
        if (kind === "conversation" || !(err && err.notFound)) {
          // A conversation that cannot be read just now is still written to, when it is known
          // who is in it.
          const known = directRecipients(id);
          if (known.length > 0) return { conversationId: id, recipients: known };
          throw err;
        }
        userId = id;
      }
    }
  }
  if (userId === bot.userId) throw new Error("mixin target is the bot itself");
  const conversationId = uniqueConversationId(host, bot.userId, userId);
  if (!conversations.has(conversationId)) {
    // Creating a conversation that exists returns it.
    const created = await mixinApi(host, "POST", "/conversations", {
      conversation_id: conversationId,
      category: "CONTACT",
      participants: [{ user_id: userId }],
    });
    const info = readConversation(created);
    conversations.set(conversationId, { category: "CONTACT", name: info.name, recipients: [userId] });
  }
  return { conversationId, recipients: [userId] };
}

function directRecipients(conversationId) {
  const userId = directWith.get(conversationId);
  return userId ? [userId] : [];
}

function batches(items) {
  const out = [];
  let current = [];
  for (const item of items) {
    const next = current.concat([item]);
    if (current.length > 0 && (next.length > BATCH_MESSAGES || JSON.stringify(next).length > BATCH_BYTES)) {
      out.push(current);
      current = [item];
    } else {
      current = next;
    }
  }
  if (current.length > 0) out.push(current);
  return out;
}

async function postPlain(host, messages) {
  for (const batch of batches(messages)) await mixinSend(host, "/messages", batch);
}

// Sends messages that each name their recipient, sealed for the recipient's sessions. Mixin
// answers FAILED for a message whose sessions are not the recipient's any more, with the ones
// they have now: those are sealed again, once.
async function postEncrypted(host, messages) {
  let pending = messages;
  for (let attempt = 0; pending.length > 0; attempt++) {
    const recipients = [];
    for (const message of pending) if (!recipients.includes(message.recipient_id)) recipients.push(message.recipient_id);
    const byUser = await recipientSessions(host, recipients);
    const sealed = [];
    for (const message of pending) {
      const list = byUser.get(message.recipient_id) || [];
      if (list.length === 0) {
        throw new Error(`no mixin sessions found for recipient ${message.recipient_id}`);
      }
      sealed.push({
        ...message,
        data_base64: sealForSessions(host, message.data_base64, list),
        checksum: sessionChecksum(host, list),
        recipient_sessions: list.map((session) => ({ session_id: session.session_id })),
      });
    }
    const failed = [];
    for (const batch of batches(sealed)) {
      const responses = await mixinSend(host, "/encrypted_messages", batch);
      const byId = new Map();
      for (const response of Array.isArray(responses) ? responses : []) byId.set(String(response.message_id || ""), response);
      for (const message of batch) {
        const response = byId.get(message.message_id);
        if (!response) throw new Error(`encrypted mixin message response missing for ${message.message_id}`);
        if (response.state === "SUCCESS") continue;
        if (response.state !== "FAILED") throw new Error(`encrypted mixin message ${message.message_id} returned state "${response.state}"`);
        sessions.delete(message.recipient_id);
        keepSessions(response.sessions, message.recipient_id);
        failed.push(message.message_id);
      }
    }
    if (failed.length > 0 && attempt >= 1) {
      throw new Error(`encrypted mixin messages failed after refreshing sessions: ${failed.join(", ")}`);
    }
    pending = pending.filter((message) => failed.includes(message.message_id));
  }
}

// Sends one message to a conversation: encrypted, a copy for each of the others in it, unless the
// category is one Mixin never encrypts (APP_*). `data` is the message's content as bytes. Returns
// the message's ID.
async function sendMessage(host, dest, kind, data, quoteId) {
  const messageId = randomUUID(host);
  const base = {
    conversation_id: dest.conversationId,
    message_id: messageId,
    category: kind,
    data_base64: toBase64URL(data),
  };
  if (quoteId) base.quote_message_id = quoteId;
  if (kind.startsWith("APP_")) {
    if (dest.recipients.length === 1) base.recipient_id = dest.recipients[0];
    await postPlain(host, [base]);
  } else {
    if (dest.recipients.length === 0) {
      throw new Error(`no mixin recipients found for conversation ${dest.conversationId}`);
    }
    await postEncrypted(
      host,
      dest.recipients.map((recipientId) => ({
        ...base,
        category: `ENCRYPTED_${kind}`,
        recipient_id: recipientId,
        message_id: dest.recipients.length === 1 ? messageId : recipientMessageId(host, messageId, recipientId),
      }))
    );
  }
  await rememberSent(host, messageId);
  return { messageId };
}

function sendTextTo(host, dest, text, quoteId) {
  return sendMessage(host, dest, "TEXT", utf8Encode(String(text || "")), uuidOf(quoteId));
}

function truncateCodePoints(text, max) {
  const chars = Array.from(String(text || "").trim());
  return chars.length <= max ? chars.join("") : chars.slice(0, max).join("");
}

function splitText(text, limit) {
  const chars = Array.from(String(text || ""));
  if (!(limit > 0) || chars.length <= limit) return chars.length > 0 ? [chars.join("")] : [];
  const out = [];
  for (let i = 0; i < chars.length; i += limit) out.push(chars.slice(i, i + limit).join(""));
  return out;
}

function mimeOf(name, fallback) {
  const ext = /\.([A-Za-z0-9]+)$/.exec(String(name || ""));
  const known = {
    png: "image/png",
    jpg: "image/jpeg",
    jpeg: "image/jpeg",
    gif: "image/gif",
    webp: "image/webp",
    ogg: "audio/ogg",
    oga: "audio/ogg",
    opus: "audio/ogg",
    mp3: "audio/mpeg",
    m4a: "audio/mp4",
    aac: "audio/aac",
    wav: "audio/wav",
    mp4: "video/mp4",
    pdf: "application/pdf",
    txt: "text/plain",
    json: "application/json",
    zip: "application/zip",
  };
  return (ext && known[ext[1].toLowerCase()]) || fallback;
}

// ---------------------------------------------------------------------------------------------
// Receiving
// ---------------------------------------------------------------------------------------------

function mentionIndex(text, identityNumber) {
  if (!identityNumber) return -1;
  const mention = `@${identityNumber}`;
  for (let from = 0; ; ) {
    const index = text.indexOf(mention, from);
    if (index < 0) return -1;
    const after = index + mention.length;
    // "@7000123" is not a mention of 7000 12.
    if (after === text.length || text[after] < "0" || text[after] > "9") return index;
    from = after;
  }
}

function stripMentions(text, identityNumber) {
  let out = text;
  for (;;) {
    const index = mentionIndex(out, identityNumber);
    if (index < 0) return out.trim();
    out = out.slice(0, index) + out.slice(index + identityNumber.length + 1);
  }
}

function attachmentName(payload, fallback, mimeType) {
  let name = String(payload.name || "").trim().replace(/[\\/]/g, "_") || fallback;
  if (!/\.[A-Za-z0-9]+$/.test(name)) {
    const ext = { "image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "audio/ogg": ".ogg", "audio/mpeg": ".mp3", "video/mp4": ".mp4" }[mimeType];
    if (ext) name += ext;
  }
  return name;
}

// What a message says and carries, by its category without ENCRYPTED_. `data` is its
// content as bytes. A kind that cannot be read is `unsupported`.
function readContent(kind, data) {
  if (kind === "TEXT" || kind === "POST") return { text: utf8Decode(data).trim(), media: [] };
  // A sticker is a picture. Mixin names it by `sticker_id`, and its picture is asked for when
  // the message is read (fetchMedia); one that comes as an attachment is read as an image is.
  const mediaKinds = { IMAGE: "image", STICKER: "image", AUDIO: "voice", DATA: "file", VIDEO: "file" };
  if (!mediaKinds[kind]) return { text: "", media: [], unsupported: true };
  const payload = parseJSON(utf8Decode(data)) || {};
  const attachmentId = uuidOf(payload.attachment_id);
  if (!attachmentId) {
    const stickerId = kind === "STICKER" ? uuidOf(payload.sticker_id) : "";
    if (!stickerId) return { text: "", media: [], unsupported: true };
    return { text: "", media: [{ id: stickerId, kind: "image", name: "mixin_sticker", meta: { sticker: true } }] };
  }
  const mimeType = String(payload.mime_type || "").trim() || (kind === "STICKER" ? "image/png" : "");
  const fallback = { IMAGE: "mixin_image", STICKER: "mixin_sticker", AUDIO: "mixin_voice", DATA: "mixin_file", VIDEO: "mixin_video" }[kind];
  // A voice message is Opus in an Ogg file; it is kept under a name a transcriber knows.
  const name = attachmentName(payload, fallback, mimeType || (kind === "AUDIO" ? "audio/ogg" : ""));
  const item = { id: attachmentId, kind: mediaKinds[kind], name, mimeType };
  if (Number(payload.size) > 0) item.size = Number(payload.size);
  return { text: "", media: [item] };
}

function approvalCommand(text) {
  const match = /^\/(approve|deny)\s+(\S+)$/i.exec(String(text || "").trim());
  return match ? { approved: match[1].toLowerCase() === "approve", id: match[2] } : null;
}

// Hands the runtime a message until it takes it. A message is acknowledged to Mixin only once it
// was taken, so one that is still waiting here when the channel stops comes again when it starts.
async function deliverUntilTaken(host, event) {
  let wait = retryBaseMs(host);
  for (let attempt = 1; ; attempt++) {
    try {
      await host.deliver(event);
      return;
    } catch (err) {
      console.warn(`mixin message ${event.messageId} in ${event.chatId} was not taken (attempt ${attempt}), retrying in ${wait}ms:`, errorText(err));
      await host.sleep(wait);
      wait = Math.min(wait * 2, RETRY_MAX_MS);
    }
  }
}

function enqueue(chatId, job) {
  const previous = queues.get(chatId) || Promise.resolve();
  const next = previous.then(job).catch((err) => {
    console.error("mixin inbound error:", err && err.stack ? err.stack : err);
  });
  queues.set(chatId, next);
  next.then(() => {
    if (queues.get(chatId) === next) queues.delete(chatId);
  });
}

function blazeFrame(host, envelope) {
  return host.crypto.gzipBase64(JSON.stringify(envelope));
}

// Tells Mixin a message was read, on the connection that is open now: the one it came on may be
// gone. A message that is not acknowledged is listed again when a connection opens.
async function acknowledge(host, messageId) {
  inFlight.delete(messageId);
  const conn = connection;
  if (!conn || conn.closed) return;
  try {
    await conn.ws.sendBinary(blazeFrame(host, { id: randomUUID(host), action: "ACKNOWLEDGE_MESSAGE_RECEIPT", params: { message_id: messageId, status: "READ" } }));
  } catch (err) {
    console.warn(`mixin message ${messageId} could not be acknowledged:`, errorText(err));
  }
}

// Guides a human PLAIN_* sender with an APP_CARD that opens the bot to initialize an encrypted
// session, without reading the message's body, conversation or attachments. Throws when the
// sender's profile cannot be verified or the card cannot be sent, so Blaze leaves the message
// unacknowledged and redelivers it.
async function handlePlainMessage(host, view, category, conversationId, senderId, messageId) {
  if (!category.startsWith("PLAIN_")) return false;
  const cleanMessageId = uuidOf(messageId);
  if (
    !conversationId ||
    !senderId ||
    !cleanMessageId ||
    senderId === bot.userId ||
    String(view.source || "").trim() === "ACKNOWLEDGE_MESSAGE_RECEIPT"
  ) {
    return true;
  }
  // Never use userProfile()'s fallback cache: a transient error must not turn a bot into a human.
  const sender = readUser(await mixinApi(host, "GET", `/users/${senderId}`));
  if (sender.userId !== senderId) {
    throw new Error("mixin sender profile does not match sender");
  }
  if (sender.isBot) return true;
  const appId = bot.appId || bot.userId;
  const title = truncateCodePoints(bot.name, 36) || "Morph";
  const card = {
    app_id: appId,
    title,
    icon_url: bot.avatarUrl || "",
    description: "Open this bot and send your message again.",
    action: `mixin://apps/${appId}`,
  };
  const replyId = md5UUID(host, `mixin:plain-app-card:${bot.userId}:${cleanMessageId}`);
  await postPlain(host, [
    {
      conversation_id: conversationId,
      recipient_id: senderId,
      message_id: replyId,
      category: "APP_CARD",
      data_base64: toBase64URL(utf8Encode(JSON.stringify(card))),
    },
  ]);
  return true;
}

// One message of a conversation, in its turn.
async function handleMessage(host, view) {
  const conversationId = uuidOf(view.conversation_id);
  const senderId = uuidOf(view.user_id);
  const messageId = String(view.message_id || "").trim();
  const category = String(view.category || "").trim().toUpperCase();

  if (category === "SYSTEM_CONVERSATION") {
    // Somebody joined or left, or the conversation was renamed.
    if (conversationId) forgetConversation(conversationId);
    return;
  }
  if (await handlePlainMessage(host, view, category, conversationId, senderId, messageId)) return;
  if (!conversationId || !senderId || senderId === bot.userId) return;
  if (!category.startsWith("ENCRYPTED_")) return;

  let data;
  try {
    data = fromBase64(openEnvelope(host, view.data_base64 || view.data));
  } catch (err) {
    console.warn(`mixin message ${messageId} in ${conversationId} could not be decrypted:`, errorText(err));
    return;
  }
  const kind = category.slice("ENCRYPTED_".length);
  const content = readContent(kind, data);

  // /id says what a conversation's ID is, so that it can be allowed: it is answered anywhere.
  const isIdCommand = /^\/id(@\S+)?$/i.test(stripMentions(content.text, bot.identityNumber));
  if (!conversationAllowed(host, conversationId) && !isIdCommand) return;

  if (uniqueConversationId(host, bot.userId, senderId) === conversationId) directWith.set(conversationId, senderId);

  const user = await userProfile(host, senderId);
  // Something a bot sent that cannot be read is left alone: telling it so starts a loop.
  if (content.unsupported && user.isBot) return;
  const conversation = await conversationOf(host, conversationId, senderId);
  const direct = conversation.category === "CONTACT";

  const mentionedSelf = mentionIndex(content.text, bot.identityNumber) >= 0;
  const text = mentionedSelf ? stripMentions(content.text, bot.identityNumber) : content.text;

  // A press of an approval's button sends "/approve <id>" or "/deny <id>" in the presser's name.
  // The runtime takes it only from the person whose task asks, in the conversation it was asked
  // in; anybody else is told so here and the request stays open.
  const command = approvalCommand(text);
  if (command && approvalChats.has(command.id)) {
    const here = { conversationId, recipients: direct ? [senderId] : conversation.recipients };
    if (approvalChats.get(command.id) !== conversationId) {
      await sendTextTo(host, here, "This request was asked in another conversation.", messageId);
      return;
    }
    try {
      await host.deliverApproval({ approvalId: command.id, userId: senderId, chatId: conversationId, approved: command.approved });
    } catch (err) {
      await sendTextTo(host, here, `Approval failed: ${errorText(err)}`, messageId);
    }
    return;
  }

  // A bare mention of the bot says nothing and is still a message for it.
  if (!content.unsupported && !text && content.media.length === 0 && !mentionedSelf) return;

  await loadSent(host);
  const quoteId = uuidOf(view.quote_message_id);
  await deliverUntilTaken(host, {
    mode: "chat",
    chatId: conversationId,
    chatType: direct ? "dm" : "group",
    messageId,
    replyTo: quoteId,
    senderId,
    senderName: user.name,
    senderUsername: user.identityNumber,
    senderIsBot: user.isBot,
    senderIsOwner: isOwner(host, user),
    text,
    mentionedSelf,
    repliedToSelf: sentByBot(host, quoteId, senderId),
    sentAt: view.created_at ? String(view.created_at) : "",
    unsupported: Boolean(content.unsupported),
    media: content.media,
  });
}

// One Blaze frame, as JSON.
function dispatch(host, envelope) {
  if (envelope.error) throw apiError("blaze", 0, envelope);
  if (envelope.action !== "CREATE_MESSAGE" || !envelope.data) return;
  const view = envelope.data;
  const messageId = String(view.message_id || "").trim();
  if (!messageId) return;
  // A message that is still being handled was listed again by a new connection.
  if (inFlight.has(messageId)) return;
  inFlight.add(messageId);
  const conn = connection;
  enqueue(uuidOf(view.conversation_id) || messageId, async () => {
    if (conn && conn.closed) {
      inFlight.delete(messageId);
      return;
    }
    try {
      await handleMessage(host, view);
    } catch (err) {
      inFlight.delete(messageId);
      console.warn(`mixin message ${messageId} failed; reconnecting without acknowledging:`, errorText(err));
      if (conn && !conn.closed) {
        conn.closed = true;
        if (connection === conn) connection = null;
        await conn.ws.close(1000, "reconnect").catch(() => {});
      }
      return;
    }
    await acknowledge(host, messageId);
  });
}

// ---------------------------------------------------------------------------------------------
// Blaze
// ---------------------------------------------------------------------------------------------

// Asks for the pending messages again every so often, for as long as the connection is open.
// Blaze answers every request, so a connection that stays silent for three of them is gone and
// is closed: the host has no WebSocket ping to tell with.
async function keepAlive(host, conn) {
  const every = Number(host.config.keepalive_ms) > 0 ? Number(host.config.keepalive_ms) : KEEPALIVE_MS;
  while (!conn.closed) {
    for (const since = Date.now(); !conn.closed && Date.now() - since < every; ) {
      await host.sleep(Math.min(every, 1000));
    }
    if (conn.closed) return;
    if (Date.now() - conn.lastSeen > every * 3 + 5000) {
      console.warn("mixin blaze connection is silent; reconnecting");
      break;
    }
    try {
      await conn.ws.sendBinary(blazeFrame(host, { id: randomUUID(host), action: "LIST_PENDING_MESSAGES" }));
    } catch (err) {
      if (!conn.closed) console.warn("mixin blaze keepalive failed:", errorText(err));
      break;
    }
  }
  if (!conn.closed) {
    conn.closed = true;
    await conn.ws.close(1000, "reconnect").catch(() => {});
  }
}

// A sticker's picture, from the address Mixin gives for the sticker. An animation that is not a
// picture (Lottie, as JSON) is not fetched: the agent is told of a sticker it cannot see.
async function fetchSticker(host, stickerId) {
  if (!stickerId) throw new Error("mixin sticker has no sticker_id");
  const sticker = (await mixinApi(host, "GET", `/stickers/${stickerId}`)) || {};
  const url = String(sticker.asset_url || "").trim();
  if (!/^https?:\/\/[^/@]+(\/|$)/i.test(url)) throw new Error("mixin sticker has no usable asset_url");
  const type = String(sticker.asset_type || "").trim().toLowerCase() || "png";
  const ext = { png: ".png", gif: ".gif", webp: ".webp", jpg: ".jpg", jpeg: ".jpg" }[type];
  if (!ext) throw new Error(`mixin sticker is a ${type} animation, not a picture`);
  return host.downloadToCache(url, { fileName: `mixin_sticker${ext}`, maxBytes: Math.min(host.channel.maxFileBytes, IMAGE_MAX_BYTES) });
}

const channel = {
  async run(host) {
    host.setStatus({ state: "connecting" });
    // Without a keystore there is nothing to run yet: the channel waits for one.
    if (!configText(host, "keystore_json")) {
      host.setStatus({ state: "not_configured", detail: "Mixin needs a bot keystore: mixin keystore_json is required." });
      return { retryAfterMs: 60000 };
    }
    // A keystore that cannot be used is an error, and it stays one until the keystore changes.
    // What is said of it names the field that is wrong and never a value of the keystore.
    let creds;
    try {
      creds = credentials(host);
    } catch (err) {
      const detail = `Mixin keystore is invalid: ${keystoreProblem(host, err)}.`;
      host.setStatus({ state: "offline", detail });
      throw new Error(detail);
    }

    let me;
    try {
      me = readUser(await mixinApi(host, "GET", "/me"));
    } catch (err) {
      if (err && err.unauthorized) host.setStatus({ state: "offline", detail: `Mixin refused the keystore: ${err.message}.` });
      throw err;
    }
    bot.userId = me.userId || creds.clientId;
    bot.appId = me.appId || creds.clientId || bot.userId;
    bot.identityNumber = me.identityNumber;
    bot.name = me.name;
    bot.avatarUrl = me.avatarUrl || "";
    await loadSent(host);

    const blazeUrl = configText(host, "blaze_url") || DEFAULT_BLAZE_URL;
    const ws = await host.openWebSocket(blazeUrl, {
      protocols: [BLAZE_PROTOCOL],
      headers: { Authorization: `Bearer ${signToken(host, "GET", "/", "")}` },
      binaryFrames: "object",
    });
    const conn = { ws, lastSeen: Date.now(), closed: false };
    connection = conn;
    host.setStatus({ state: "online", account: bot.identityNumber ? `${bot.name || "Mixin bot"} (${bot.identityNumber})` : bot.name || bot.userId });
    let refused = null;
    try {
      await ws.sendBinary(blazeFrame(host, { id: randomUUID(host), action: "LIST_PENDING_MESSAGES" }));
      keepAlive(host, conn).catch((err) => console.error("mixin blaze keepalive error:", err && err.stack ? err.stack : err));
      for await (const frame of ws) {
        conn.lastSeen = Date.now();
        if (typeof frame === "string" || !frame || !frame.dataBase64) continue;
        let envelope;
        try {
          envelope = JSON.parse(host.crypto.gunzipText(frame.dataBase64));
        } catch (err) {
          console.warn("mixin blaze frame could not be read:", errorText(err));
          continue;
        }
        try {
          dispatch(host, envelope || {});
        } catch (err) {
          refused = err;
          break;
        }
      }
    } finally {
      conn.closed = true;
      if (connection === conn) connection = null;
      await ws.close(1000, "done").catch(() => {});
    }
    if (refused) {
      if (refused.unauthorized) host.setStatus({ state: "offline", detail: `Mixin refused the keystore: ${refused.message}.` });
      throw refused;
    }
    // The connection is gone; the runtime calls run again, which opens a new one.
    return { retryAfterMs: 1000 };
  },

  async sendText(host, req) {
    return sendTextTo(host, await destination(host, req.chatId), req.text, req.replyTo);
  },

  async fetchMedia(host, item) {
    if (item && item.meta && item.meta.sticker) return fetchSticker(host, uuidOf(item.id));
    const attachmentId = uuidOf(item && item.id);
    if (!attachmentId) throw new Error("mixin attachment has no attachment_id");
    const attachment = (await mixinApi(host, "GET", `/attachments/${attachmentId}`)) || {};
    const url = String(attachment.view_url || "").trim();
    if (!/^https?:\/\/[^/@]+(\/|$)/i.test(url)) throw new Error("mixin attachment has no usable view_url");
    const limit = host.channel.maxFileBytes;
    return host.downloadToCache(url, {
      fileName: item.name || "mixin_file",
      maxBytes: item.kind === "image" ? Math.min(limit, IMAGE_MAX_BYTES) : limit,
    });
  },

  // A file is uploaded to the address Mixin gives for it, and then sent as a message that names
  // the upload: a picture shown in the chat, a voice message, or a file. Mixin has no caption: it
  // follows as a message of its own, quoting the file.
  async sendFile(host, req) {
    const dest = await destination(host, req.target || req.chatId);
    const name = String(req.name || "attachment").trim() || "attachment";
    let mimeType = String(req.mimeType || "").trim() || mimeOf(name, "application/octet-stream");
    let kind = "DATA";
    if (req.as === "photo" && mimeType.startsWith("image/") && Number(req.width) > 0 && Number(req.height) > 0) kind = "IMAGE";
    else if (req.as === "voice" && mimeType.startsWith("audio/")) kind = "AUDIO";

    const attachment = (await mixinApi(host, "POST", "/attachments")) || {};
    const attachmentId = uuidOf(attachment.attachment_id);
    const uploadUrl = String(attachment.upload_url || "").trim();
    if (!attachmentId || !/^https?:\/\/[^/@]+(\/|$)/i.test(uploadUrl)) throw new Error("mixin gave no usable upload address");
    const headers = {};
    for (const key of Object.keys(attachment.headers || {})) {
      if (key.trim()) headers[key.trim()] = String(attachment.headers[key]).trim();
    }
    const uploaded = await host.uploadFile(uploadUrl, { method: "PUT", headers, filePath: req.path, contentType: mimeType });
    if (!uploaded.ok) throw new Error(`mixin attachment upload failed: HTTP ${uploaded.status}`);

    const payload = { attachment_id: attachmentId, mime_type: mimeType, size: Number(req.size) || 0 };
    if (kind === "IMAGE") {
      payload.width = Number(req.width);
      payload.height = Number(req.height);
    } else if (kind === "AUDIO") {
      payload.waveform = "";
      payload.duration = 0;
      payload.created_at = new Date().toISOString();
    } else {
      payload.name = name;
    }
    const result = await sendMessage(host, dest, kind, utf8Encode(JSON.stringify(payload)), uuidOf(req.replyTo));
    const caption = String(req.caption || "").trim();
    if (caption) await sendTextTo(host, dest, caption, dest.recipients.length === 1 ? result.messageId : "");
    return result;
  },

  async sendProactive(host, req) {
    const target = req.target || req.peerId;
    if (req.filePath) {
      await channel.sendFile(host, { chatId: target, target, path: req.filePath, name: req.fileName || "attachment", caption: req.caption || req.text || "" });
      return;
    }
    const dest = await destination(host, target);
    for (const part of splitText(req.text, host.channel.maxTextLength)) {
      await sendTextTo(host, dest, part, "");
    }
  },

  // Heartbeat notifications go to the owners; without owners, to the allowed conversations.
  notifyTargets(host) {
    const owners = parseList(host.config.owner_user_ids).map((id) => id.replace(/^mixin:/i, "").replace(/^@/, ""));
    const targets = [];
    for (const owner of owners) {
      if (uuidOf(owner)) targets.push(`mixin:user:${uuidOf(owner)}`);
      else if (/^\d+$/.test(owner)) targets.push(`mixin:@${owner}`);
    }
    if (targets.length > 0) return targets;
    return parseList(host.config.allowed_conversation_ids)
      .map(uuidOf)
      .filter(Boolean)
      .map((id) => `mixin:conversation:${id}`);
  },

  // The request as text, and under it a group of two buttons. A button types "/approve <id>" or
  // "/deny <id>" for whoever presses it; that message comes back over Blaze (handleMessage).
  async sendApproval(host, req) {
    const dest = await destination(host, req.chatId);
    approvalChats.set(req.approvalId, dest.conversationId);
    if (approvalChats.size > 500) approvalChats.delete(approvalChats.keys().next().value);
    const result = await sendTextTo(host, dest, req.text || "Approval required.", req.replyTo);
    const buttons = [
      { label: "Approve", color: "#2E8B57", action: `input:/approve ${req.approvalId}` },
      { label: "Deny", color: "#C0392B", action: `input:/deny ${req.approvalId}` },
    ];
    await sendMessage(host, dest, "APP_BUTTON_GROUP", utf8Encode(JSON.stringify(buttons)), "");
    return result;
  },

  // A Mixin message cannot be edited: the outcome is a message of its own.
  async updateApproval(host, req) {
    approvalChats.delete(req.approvalId);
    const dest = await destination(host, req.chatId);
    await sendTextTo(host, dest, req.outcome || (req.approved ? "Approved." : "Denied."), "");
  },
};

export default channel;
