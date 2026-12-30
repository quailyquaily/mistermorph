// Lark / Feishu as a channel: the long-connection WebSocket for what comes in, the Open API for
// what goes out.
//
// A chat is its chat_id ("oc_...") and a sender their open_id ("ou_..."): with the "lark:" and
// "lark_user:" prefixes they are the contact IDs the Go runtime used, so contacts saved before
// Lark was a plugin still name the same chats and people.
//
// The long connection speaks pbbp2.Frame, a Protobuf message, in binary WebSocket frames. The
// codec below reads and writes that one message by hand; there is no Protobuf library here.

const DEFAULT_BASE_URL = "https://open.feishu.cn/open-apis";
const DEFAULT_PING_MS = 120000;
const FRAGMENT_TTL_MS = 10000;
const NAME_CACHE_MS = 6 * 60 * 60 * 1000;
const RETRY_MAX_MS = 30000;
const SENT_KEPT = 300;
const FRAME_CONTROL = 0;
const FRAME_DATA = 1;
// Codes the Open API answers with when a tenant_access_token is no longer good.
const TOKEN_REJECTED = [99991661, 99991663, 99991664, 99991668];
// Codes of POST /callback/ws/endpoint that no retry will cure: forbidden, and a refused app.
const ENDPOINT_REFUSED = [403, 514];

// Who the bot is, from /bot/v3/info. Without an open_id any mention counts as one of the bot.
const bot = { openId: "", name: "" };
// The tenant_access_token in use, and the request that is fetching the next one.
const token = { value: "", expires: 0, key: "", pending: null };
// Names of senders, by open_id.
const names = new Map();
// The IDs of messages this bot sent: a reply to one answers the bot. Kept in host.storage too.
let sent = [];
let sentLoaded = false;
// How each message this bot sent was sent ("card" or "text"), so that an edit uses the same.
const messageKinds = new Map();
// Events taken from the connection, by event_id: Lark sends one again when its answer is late.
const taken = new Map();
// The parts of events that came in several frames, by message_id.
const fragments = new Map();
// One queue of deliveries per chat, so a chat's messages reach the runtime in order.
const queues = new Map();
// The chat each open approval and question was asked in, and a question's text.
const approvalChats = new Map();
const questions = new Map();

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

// ---------------------------------------------------------------------------------------------
// pbbp2.Frame
//
//   message Header { required string key = 1; required string value = 2; }
//   message Frame {
//     required uint64 SeqID = 1;  required uint64 LogID = 2;
//     required int32 service = 3; required int32 method = 4;   // 0 control, 1 data
//     repeated Header headers = 5;
//     optional string payload_encoding = 6; optional string payload_type = 7;
//     optional bytes payload = 8; optional string LogIDNew = 9;
//   }
// ---------------------------------------------------------------------------------------------

function readVarint(bytes, pos) {
  let value = 0;
  let scale = 1;
  for (let i = 0; i < 10; i++) {
    if (pos >= bytes.length) throw new Error("frame is cut short");
    const b = bytes[pos++];
    value += (b & 0x7f) * scale;
    scale *= 128;
    if (b < 0x80) return [value, pos];
  }
  throw new Error("frame has a varint that does not end");
}

function writeVarint(out, value) {
  let rest = Math.max(0, Math.floor(Number(value) || 0));
  while (rest >= 128) {
    out.push((rest % 128) | 0x80);
    rest = Math.floor(rest / 128);
  }
  out.push(rest);
}

function writeBytesField(out, field, bytes) {
  writeVarint(out, field * 8 + 2);
  writeVarint(out, bytes.length);
  for (let i = 0; i < bytes.length; i++) out.push(bytes[i]);
}

function decodeHeader(bytes) {
  const header = { key: "", value: "" };
  let pos = 0;
  while (pos < bytes.length) {
    let tag;
    [tag, pos] = readVarint(bytes, pos);
    if (tag % 8 !== 2) throw new Error("frame header has a field that is not text");
    let size;
    [size, pos] = readVarint(bytes, pos);
    if (pos + size > bytes.length) throw new Error("frame header is cut short");
    const text = utf8Decode(bytes.subarray(pos, pos + size));
    pos += size;
    if (Math.floor(tag / 8) === 1) header.key = text;
    else if (Math.floor(tag / 8) === 2) header.value = text;
  }
  return header;
}

// Reads a Frame. `fields` keeps every field as it came, so that the answer to a frame can carry
// its SeqID and LogID back without reading them as numbers (they do not fit a double).
function decodeFrame(bytes) {
  const frame = { service: 0, method: 0, headers: {}, payload: new Uint8Array(0), fields: [] };
  let pos = 0;
  while (pos < bytes.length) {
    const start = pos;
    let tag;
    [tag, pos] = readVarint(bytes, pos);
    const field = Math.floor(tag / 8);
    const wire = tag % 8;
    if (wire === 0) {
      let value;
      [value, pos] = readVarint(bytes, pos);
      if (field === 3) frame.service = value;
      else if (field === 4) frame.method = value;
    } else if (wire === 2) {
      let size;
      [size, pos] = readVarint(bytes, pos);
      if (pos + size > bytes.length) throw new Error("frame is cut short");
      const chunk = bytes.subarray(pos, pos + size);
      pos += size;
      if (field === 5) {
        const header = decodeHeader(chunk);
        frame.headers[header.key] = header.value;
      } else if (field === 8) {
        frame.payload = chunk;
      }
    } else if (wire === 1) {
      pos += 8;
    } else if (wire === 5) {
      pos += 4;
    } else {
      throw new Error(`frame has an unknown wire type ${wire}`);
    }
    if (pos > bytes.length) throw new Error("frame is cut short");
    frame.fields.push({ field, raw: bytes.subarray(start, pos) });
  }
  return frame;
}

// Writes a Frame. With `answers`, a frame that was read, the new one is that frame with more
// headers and another payload. Without it, the four required fields are written, zero or not.
function encodeFrame(frame) {
  const out = [];
  if (frame.answers) {
    for (const part of frame.answers.fields) {
      if (part.field === 8) continue;
      for (let i = 0; i < part.raw.length; i++) out.push(part.raw[i]);
    }
  } else {
    for (const [field, value] of [[1, 0], [2, 0], [3, frame.service], [4, frame.method]]) {
      writeVarint(out, field * 8);
      writeVarint(out, value);
    }
  }
  for (const [key, value] of frame.headers || []) {
    const header = [];
    writeBytesField(header, 1, utf8Encode(key));
    writeBytesField(header, 2, utf8Encode(value));
    writeBytesField(out, 5, header);
  }
  if (frame.payload) writeBytesField(out, 8, frame.payload);
  return Uint8Array.from(out);
}

// Puts an event that came in several frames back together: null until every part is here.
function reassemble(messageId, sum, seq, payload) {
  const now = Date.now();
  for (const [id, entry] of fragments) {
    if (now - entry.at > FRAGMENT_TTL_MS) fragments.delete(id);
  }
  if (!messageId || !(seq >= 0 && seq < sum)) return null;
  let entry = fragments.get(messageId);
  if (!entry || entry.parts.length !== sum) {
    entry = { parts: new Array(sum).fill(null), at: now };
    fragments.set(messageId, entry);
  }
  entry.parts[seq] = payload;
  if (entry.parts.some((part) => part === null)) return null;
  fragments.delete(messageId);
  let size = 0;
  for (const part of entry.parts) size += part.length;
  const whole = new Uint8Array(size);
  let at = 0;
  for (const part of entry.parts) {
    whole.set(part, at);
    at += part.length;
  }
  return whole;
}

// ---------------------------------------------------------------------------------------------
// Settings and the Open API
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
  return (configText(host, "base_url") || DEFAULT_BASE_URL).replace(/\/+$/, "");
}

// The long connection's endpoint is asked for at the host itself, not under /open-apis.
function apiOrigin(host) {
  const base = apiBase(host);
  const match = /^(https?:\/\/[^/]+)/i.exec(base);
  return match ? match[1] : base.replace(/\/open-apis$/, "");
}

function credentials(host) {
  const appId = configText(host, "app_id");
  const appSecret = configText(host, "app_secret");
  if (!appId || !appSecret) throw new Error("lark app_id and app_secret are required");
  return { appId, appSecret };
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

function apiError(what, status, parsed) {
  const code = parsed && typeof parsed.code === "number" ? parsed.code : 0;
  const reason = parsed && parsed.msg ? String(parsed.msg) : `HTTP ${status}`;
  const err = new Error(`lark ${what} failed: ${code ? `code ${code}: ` : ""}${reason}`);
  err.larkCode = code;
  err.status = status;
  return err;
}

// The tenant_access_token, asked for once and again shortly before it runs out.
async function tenantToken(host, force) {
  const { appId, appSecret } = credentials(host);
  const key = `${appId}\n${apiBase(host)}`;
  if (!force && token.value && token.key === key && Date.now() < token.expires) return token.value;
  if (token.pending) return token.pending;
  token.pending = (async () => {
    try {
      const res = await host.fetch(`${apiBase(host)}/auth/v3/tenant_access_token/internal`, {
        method: "POST",
        headers: { "Content-Type": "application/json; charset=utf-8" },
        body: JSON.stringify({ app_id: appId, app_secret: appSecret }),
      });
      const parsed = parseJSON(res.text);
      if (!res.ok || !parsed || parsed.code !== 0 || !parsed.tenant_access_token) {
        const err = apiError("tenant_access_token", res.status, parsed);
        // An answer with a code is Lark refusing the app; anything else is a failed request.
        err.refused = Boolean(parsed && parsed.code);
        throw err;
      }
      const lifetime = Math.max(Number(parsed.expire) || 0, 1);
      token.value = String(parsed.tenant_access_token);
      token.key = key;
      token.expires = Date.now() + (lifetime - Math.min(300, lifetime / 2)) * 1000;
      return token.value;
    } finally {
      token.pending = null;
    }
  })();
  return token.pending;
}

function tokenRejected(status, parsed) {
  return status === 401 || Boolean(parsed && TOKEN_REJECTED.includes(parsed.code));
}

// Calls the Open API and returns the answer's `data`. A token Lark no longer takes is replaced
// and the call made once more.
async function larkApi(host, method, path, body) {
  for (let attempt = 0; ; attempt++) {
    const bearer = await tenantToken(host, attempt > 0);
    const init = { method, headers: { Authorization: `Bearer ${bearer}` } };
    if (body !== undefined) {
      init.headers["Content-Type"] = "application/json; charset=utf-8";
      init.body = JSON.stringify(body);
    }
    const res = await host.fetch(`${apiBase(host)}${path}`, init);
    const parsed = parseJSON(res.text);
    if (attempt === 0 && tokenRejected(res.status, parsed)) continue;
    if (res.status === 429 && attempt < 2) {
      await host.sleep(1000);
      continue;
    }
    if (!res.ok || !parsed || parsed.code !== 0) throw apiError(`${method} ${path.split("?")[0]}`, res.status, parsed);
    return parsed.data || {};
  }
}

async function larkUpload(host, path, init) {
  for (let attempt = 0; ; attempt++) {
    const bearer = await tenantToken(host, attempt > 0);
    const res = await host.uploadMultipart(`${apiBase(host)}${path}`, { ...init, headers: { Authorization: `Bearer ${bearer}` } });
    const parsed = parseJSON(res.text);
    if (attempt === 0 && tokenRejected(res.status, parsed)) continue;
    if (!res.ok || !parsed || parsed.code !== 0) throw apiError(`upload ${path}`, res.status, parsed);
    return parsed.data || {};
  }
}

async function loadBot(host) {
  try {
    const bearer = await tenantToken(host, false);
    const res = await host.fetch(`${apiBase(host)}/bot/v3/info`, { headers: { Authorization: `Bearer ${bearer}` } });
    const parsed = parseJSON(res.text);
    const info = parsed && parsed.code === 0 ? parsed.bot || {} : {};
    bot.openId = info.open_id ? String(info.open_id) : "";
    bot.name = info.app_name ? String(info.app_name) : "";
    if (!bot.openId) console.warn("lark /bot/v3/info gave no open_id; every mention in a group counts as a mention of the bot");
  } catch (err) {
    console.warn("lark /bot/v3/info failed:", err && err.message ? err.message : err);
  }
}

async function loadSent(host) {
  if (sentLoaded) return;
  sentLoaded = true;
  try {
    const stored = await host.storage.get("sent");
    if (Array.isArray(stored)) sent = stored.map(String).concat(sent).slice(-SENT_KEPT);
  } catch (_) {}
}

// Awaited by the send, so no write is left behind it when the channel stops.
async function rememberSent(host, id, kind) {
  if (!id) return;
  if (kind) {
    messageKinds.set(id, kind);
    if (messageKinds.size > 2000) messageKinds.delete(messageKinds.keys().next().value);
  }
  if (sent.includes(id)) return;
  sent.push(id);
  if (sent.length > SENT_KEPT) sent.splice(0, sent.length - SENT_KEPT);
  try {
    await host.storage.set("sent", sent);
  } catch (_) {}
}

// ---------------------------------------------------------------------------------------------
// Targets, cards and sending
// ---------------------------------------------------------------------------------------------

// Reads "oc_...", "ou_...", each with or without its "lark:" or "lark_user:" prefix. Every
// function that sends reads its chat with this, so that they all agree where a chat is.
function destination(raw, protocol) {
  let value = String(raw || "").trim();
  let proto = String(protocol || "").toLowerCase();
  const prefixed = /^(lark_user|lark):(.*)$/i.exec(value);
  if (prefixed) {
    proto = prefixed[1].toLowerCase();
    value = prefixed[2].trim();
  }
  if (!value || /[\s/?#]/.test(value)) throw new Error(`invalid lark target: ${String(raw || "").trim() || "(empty)"}`);
  let type = proto === "lark_user" ? "open_id" : "chat_id";
  if (value.startsWith("ou_")) type = "open_id";
  else if (value.startsWith("oc_")) type = "chat_id";
  else if (value.startsWith("on_")) type = "union_id";
  return { type, id: value };
}

// The Markdown the agent writes, as a card's markdown element takes it: a heading has no form
// there and becomes a bold line. Code is left as it is.
function toCardMarkdown(markdown) {
  const text = String(markdown || "").replace(/\r\n/g, "\n");
  const pattern = /```[\s\S]*?```|`[^`\n]+`/g;
  // A card's Markdown has no headings, and writes a mention as <at id=...></at> where a text
  // message (and contacts_send) writes <at user_id="...">name</at>.
  const plain = (part) => part
    .replace(/^(\s*)#{1,6}\s+(.+?)\s*#*\s*$/gm, (_, indent, title) => `${indent}**${title.replace(/\*\*|__/g, "")}**`)
    .replace(/<at\s+user_id\s*=\s*"([^"<>\s]+)"\s*>[^<]*<\/at>/g, (_, id) => `<at id=${id}></at>`);
  let out = "";
  let last = 0;
  let match;
  while ((match = pattern.exec(text)) !== null) {
    out += plain(text.slice(last, match.index)) + match[0];
    last = match.index + match[0].length;
  }
  return out + plain(text.slice(last));
}

function button(label, type, value) {
  return { tag: "button", text: { tag: "plain_text", content: String(label) }, type, value };
}

function card(markdown, buttons, note) {
  const elements = [{ tag: "markdown", content: toCardMarkdown(markdown) || " " }];
  if (buttons && buttons.length > 0) elements.push({ tag: "action", actions: buttons });
  if (note) elements.push({ tag: "note", elements: [{ tag: "plain_text", content: String(note) }] });
  return { config: { wide_screen_mode: true, update_multi: true }, elements };
}

// Sends one message: as a reply to `replyTo` when there is one, to the chat itself when there is
// none or the reply is refused (the message it answers may be gone).
async function sendMessage(host, target, msgType, content, replyTo, kind) {
  const message = { msg_type: msgType, content: JSON.stringify(content) };
  let data = null;
  if (replyTo) {
    try {
      data = await larkApi(host, "POST", `/im/v1/messages/${encodeURIComponent(String(replyTo))}/reply`, {
        ...message,
        uuid: host.crypto.randomHex(16),
      });
    } catch (err) {
      console.warn(`lark reply to ${replyTo} failed, sending to the chat:`, err && err.message ? err.message : err);
    }
  }
  if (!data) {
    const dest = destination(target);
    data = await larkApi(host, "POST", `/im/v1/messages?receive_id_type=${dest.type}`, {
      receive_id: dest.id,
      ...message,
      uuid: host.crypto.randomHex(16),
    });
  }
  const messageId = data.message_id ? String(data.message_id) : "";
  await rememberSent(host, messageId, kind || "");
  return { messageId };
}

// Sends Markdown as an interactive card, which shows it formatted and can be edited as a reply
// is written. A card Lark refuses is sent as plain text instead.
async function sendMarkdown(host, target, text, replyTo, buttons, note) {
  try {
    return await sendMessage(host, target, "interactive", card(text, buttons, note), replyTo, "card");
  } catch (err) {
    if (!err || !err.larkCode) throw err;
    console.warn("lark card was refused, sending plain text:", err.message);
    return sendMessage(host, target, "text", { text: String(text || " ") }, "", "text");
  }
}

async function updateMessage(host, messageId, text, buttons, note) {
  const id = encodeURIComponent(String(messageId));
  const asText = () => larkApi(host, "PUT", `/im/v1/messages/${id}`, { msg_type: "text", content: JSON.stringify({ text: String(text || " ") }) });
  if (messageKinds.get(String(messageId)) === "text") return asText();
  try {
    await larkApi(host, "PATCH", `/im/v1/messages/${id}`, { content: JSON.stringify(card(text, buttons, note)) });
  } catch (err) {
    if (!err || !err.larkCode || messageKinds.get(String(messageId)) === "card") throw err;
    await asText();
  }
}

function splitText(text, limit) {
  const str = String(text || "");
  const max = limit > 0 ? limit : 4000;
  if (str.length <= max) return [str];
  const parts = [];
  let rest = str;
  while (rest.length > max) {
    let cut = rest.lastIndexOf("\n", max);
    if (cut <= 0) cut = rest.lastIndexOf(" ", max);
    if (cut <= 0) cut = max;
    parts.push(rest.slice(0, cut));
    rest = rest.slice(cut).replace(/^\s+/, "");
  }
  if (rest) parts.push(rest);
  return parts;
}

// The file_type /im/v1/files asks for, from a file's name.
function fileTypeOf(name) {
  const ext = (/\.([A-Za-z0-9]+)$/.exec(String(name || "")) || ["", ""])[1].toLowerCase();
  if (ext === "mp4" || ext === "pdf") return ext;
  if (ext === "opus") return "opus";
  if (ext === "doc" || ext === "docx") return "doc";
  if (ext === "xls" || ext === "xlsx") return "xls";
  if (ext === "ppt" || ext === "pptx") return "ppt";
  return "stream";
}

// ---------------------------------------------------------------------------------------------
// Reactions
// ---------------------------------------------------------------------------------------------

const EMOJI_TYPES = {
  "👍": "THUMBSUP",
  "👎": "ThumbsDown",
  "😊": "SMILE",
  "🙂": "SMILE",
  "😄": "LAUGH",
  "😂": "LOL",
  "👌": "OK",
  "❤": "HEART",
  "💗": "LOVE",
  "💔": "HEARTBROKEN",
  "🙏": "THANKS",
  "🎉": "PARTY",
  "👏": "CLAP",
  "😢": "CRY",
  "😭": "CRY",
  "😡": "ANGRY",
  "😳": "BLUSH",
  "😱": "TERROR",
  "😮": "WOW",
  "🤦": "FACEPALM",
  "😅": "SWEAT",
  "🤔": "THINKING",
  "👀": "GLANCE",
  "👋": "WAVE",
  "🤗": "HUG",
  "😘": "KISS",
  "😉": "WINK",
  "😛": "TONGUE",
  "😴": "SLEEP",
  "💪": "MUSCLE",
  "🤝": "SHAKE",
  "🫡": "SALUTE",
  "🔥": "FIRE",
  "💯": "Hundred",
  "✅": "DONE",
  "✔": "CheckMark",
  "❌": "CrossMark",
  "🍺": "BEER",
  "☕": "Coffee",
  "🎂": "CAKE",
  "🎁": "GIFT",
  "🌹": "ROSE",
  "🎆": "FIREWORKS",
};

// A reaction's emoji_type: a Unicode emoji by its Lark type, a type ("THUMBSUP", ":OK:") as it
// is. Skin tones and variation selectors are dropped.
function emojiType(raw) {
  let value = String(raw || "").trim();
  if (!value) throw new Error("lark reaction emoji is required");
  const wrapped = /^:([^:\s]+):$/.exec(value);
  if (wrapped) value = wrapped[1];
  if (/^[A-Za-z0-9_]+$/.test(value)) return value === value.toLowerCase() ? value.toUpperCase() : value;
  const bare = value.replace(/[\uFE0E\uFE0F\u200D]|\uD83C[\uDFFB-\uDFFF]/g, "");
  if (EMOJI_TYPES[bare]) return EMOJI_TYPES[bare];
  throw new Error(`lark has no reaction type for ${value}; use a Lark emoji type such as "THUMBSUP"`);
}

// ---------------------------------------------------------------------------------------------
// Messages that come in
// ---------------------------------------------------------------------------------------------

function openIdOf(id) {
  if (!id) return "";
  return String(id.open_id || id.user_id || id.union_id || "").trim();
}

function chatAllowed(host, chatId) {
  const allowed = parseList(host.config.allowed_chat_ids);
  return allowed.length === 0 || allowed.includes(chatId);
}

function isOwner(host, user) {
  return parseList(host.config.owner_user_ids).includes(user);
}

async function senderName(host, openId) {
  const cached = names.get(openId);
  if (cached && cached.expires > Date.now()) return cached.name;
  const entry = { name: "", expires: Date.now() + NAME_CACHE_MS };
  try {
    const data = await larkApi(host, "GET", `/contact/v3/users/${encodeURIComponent(openId)}?user_id_type=open_id`);
    entry.name = data.user && data.user.name ? String(data.user.name) : "";
  } catch (err) {
    // The app may not be allowed to read contacts: the message is answered all the same, under
    // the sender's ID, and the name is not asked for again for a while.
    entry.expires = Date.now() + 10 * 60 * 1000;
  }
  names.set(openId, entry);
  return entry.name;
}

// The people a message names, by the key that stands for each in its text ("@_user_1").
function mentionsOf(message) {
  const byKey = {};
  let self = false;
  let any = false;
  for (const item of Array.isArray(message.mentions) ? message.mentions : []) {
    if (!item || !item.key) continue;
    const openId = openIdOf(item.id);
    const isSelf = bot.openId ? openId === bot.openId : false;
    byKey[String(item.key)] = { name: String(item.name || ""), self: isSelf };
    any = true;
    if (isSelf) self = true;
  }
  return { byKey, mentionedSelf: bot.openId ? self : any };
}

function replaceMentions(text, byKey) {
  let out = String(text || "");
  for (const key of Object.keys(byKey).sort((a, b) => b.length - a.length)) {
    const who = byKey[key];
    out = out.split(key).join(who.self ? " " : who.name ? `@${who.name}` : "");
  }
  return out.replace(/[ \t]+/g, " ").trim();
}

function mediaItem(messageId, key, kind, type, name, mimeType) {
  return { id: key, kind, name, mimeType: mimeType || "", meta: { messageId, type } };
}

// The text and attachments of a rich text ("post") message.
function readPost(messageId, content, byKey) {
  let post = content || {};
  if (!Array.isArray(post.content)) {
    // As it is sent, a post is wrapped by language: { zh_cn: { title, content } }.
    const inner = Object.keys(post)
      .map((lang) => post[lang])
      .find((value) => value && Array.isArray(value.content));
    post = inner || {};
  }
  const lines = [];
  const media = [];
  if (post.title) lines.push(String(post.title));
  for (const paragraph of Array.isArray(post.content) ? post.content : []) {
    let line = "";
    for (const el of Array.isArray(paragraph) ? paragraph : []) {
      if (!el) continue;
      switch (el.tag) {
        case "text":
        case "md":
          line += String(el.text || "");
          break;
        case "a":
          line += el.href ? `[${String(el.text || el.href)}](${el.href})` : String(el.text || "");
          break;
        case "at": {
          const who = byKey[String(el.user_id || "")];
          if (who) line += who.self ? "" : who.name ? `@${who.name}` : "";
          else if (el.user_name) line += `@${el.user_name}`;
          break;
        }
        case "img":
          if (el.image_key) media.push(mediaItem(messageId, String(el.image_key), "image", "image", "lark_image.jpg", ""));
          break;
        case "media":
          if (el.file_key) media.push(mediaItem(messageId, String(el.file_key), "file", "file", "lark_video.mp4", "video/mp4"));
          break;
        case "emotion":
          if (el.emoji_type) line += `:${el.emoji_type}:`;
          break;
        case "code_block":
          line += "```" + String(el.language || "").toLowerCase() + "\n" + String(el.text || "").replace(/\n$/, "") + "\n```";
          break;
        case "hr":
          line += "---";
          break;
        default:
          break;
      }
    }
    lines.push(line);
  }
  return { text: lines.join("\n").replace(/[ \t]+\n/g, "\n").trim(), media };
}

// What a message says and carries, by its kind. A kind that cannot be read is `unsupported`.
function readContent(message, byKey) {
  const messageId = String(message.message_id || "");
  const content = parseJSON(String(message.content || "")) || {};
  switch (String(message.message_type || "").toLowerCase()) {
    case "text":
      return { text: replaceMentions(content.text, byKey), media: [] };
    case "post":
      return readPost(messageId, content, byKey);
    case "image":
      if (!content.image_key) return { text: "", media: [] };
      return { text: "", media: [mediaItem(messageId, String(content.image_key), "image", "image", "lark_image.jpg", "")] };
    case "file":
      if (!content.file_key) return { text: "", media: [] };
      return { text: "", media: [mediaItem(messageId, String(content.file_key), "file", "file", String(content.file_name || "lark_file"), "")] };
    case "audio":
      if (!content.file_key) return { text: "", media: [] };
      // A voice message is Opus in an Ogg file; it is kept under a name a transcriber knows.
      return { text: "", media: [mediaItem(messageId, String(content.file_key), "voice", "file", "lark_voice.ogg", "audio/ogg")] };
    case "media":
      if (!content.file_key) return { text: "", media: [] };
      return { text: "", media: [mediaItem(messageId, String(content.file_key), "file", "file", String(content.file_name || "lark_video.mp4"), "video/mp4")] };
    default:
      return { text: "", media: [], unsupported: true };
  }
}

// Hands the runtime a message until it takes it. The event was answered when it came, so Lark
// will not send it again: a delivery that fails is tried again here, with a wait that grows to
// half a minute, for as long as the plugin runs.
async function deliverUntilTaken(host, event) {
  let wait = retryBaseMs(host);
  for (let attempt = 1; ; attempt++) {
    try {
      await host.deliver(event);
      return;
    } catch (err) {
      console.warn(
        `lark message ${event.messageId} in ${event.chatId} was not taken (attempt ${attempt}), retrying in ${wait}ms:`,
        err && err.message ? err.message : err
      );
      await host.sleep(wait);
      wait = Math.min(wait * 2, RETRY_MAX_MS);
    }
  }
}

function enqueue(chatId, job) {
  const previous = queues.get(chatId) || Promise.resolve();
  const next = previous.then(job).catch((err) => {
    console.error("lark inbound error:", err && err.stack ? err.stack : err);
  });
  queues.set(chatId, next);
  next.then(() => {
    if (queues.get(chatId) === next) queues.delete(chatId);
  });
}

// True the first time an event is seen. Lark sends an event again when its answer was late.
function takeEvent(eventId) {
  if (!eventId) return true;
  if (taken.has(eventId)) return false;
  taken.set(eventId, Date.now());
  if (taken.size > 4096) {
    const cutoff = Date.now() - 60 * 60 * 1000;
    for (const [key, at] of taken) {
      if (at < cutoff) taken.delete(key);
    }
  }
  return true;
}

// im.message.receive_v1
function handleMessage(host, body) {
  const ev = body.event || {};
  const sender = ev.sender || {};
  const message = ev.message || {};
  if (String(sender.sender_type || "").toLowerCase() !== "user") return;
  const chatId = String(message.chat_id || "").trim();
  const messageId = String(message.message_id || "").trim();
  const senderId = openIdOf(sender.sender_id);
  if (!chatId || !messageId || !senderId) return;
  if (bot.openId && senderId === bot.openId) return;
  if (!chatAllowed(host, chatId)) return;

  const chatType = String(message.chat_type || "").toLowerCase();
  const direct = chatType === "p2p" || chatType === "private";
  if (!direct && chatType !== "group" && chatType !== "topic_group") return;

  const mentions = mentionsOf(message);
  const content = readContent(message, mentions.byKey);
  // A bare mention of the bot says nothing and is still a message for it.
  if (!content.unsupported && !content.text && content.media.length === 0 && !mentions.mentionedSelf) return;

  const parentId = String(message.parent_id || "").trim();
  const rootId = String(message.root_id || "").trim();
  const created = Number(message.create_time);
  enqueue(chatId, async () => {
    await loadSent(host);
    await deliverUntilTaken(host, {
      mode: "chat",
      chatId,
      chatType: direct ? "dm" : "group",
      guildId: sender.tenant_key ? String(sender.tenant_key) : "",
      messageId,
      replyTo: parentId,
      senderId,
      senderName: await senderName(host, senderId),
      senderIsBot: false,
      senderIsOwner: isOwner(host, senderId),
      text: content.text,
      mentionedSelf: mentions.mentionedSelf,
      repliedToSelf: Boolean((parentId && sent.includes(parentId)) || (rootId && sent.includes(rootId))),
      sentAt: created > 0 ? new Date(created).toISOString().replace(/\.\d{3}Z$/, "Z") : "",
      unsupported: Boolean(content.unsupported),
      media: content.media,
    });
  });
}

function toast(text) {
  return { toast: { type: "info", content: text } };
}

// card.action.trigger: a press of a button, an approval's Approve or Deny or a question's choice.
// What it returns is shown to whoever pressed. The press itself is handed to the runtime after
// the answer has gone out: Lark waits three seconds for it and no longer.
function handleCardAction(host, body) {
  const ev = body.event || {};
  let value = ev.action ? ev.action.value : null;
  if (typeof value === "string") value = parseJSON(value);
  const user = openIdOf(ev.operator);
  const pressedIn = String((ev.context && ev.context.open_chat_id) || "").trim();
  if (!value || typeof value !== "object" || !user) return null;
  if (pressedIn && !chatAllowed(host, pressedIn)) return null;
  const id = String(value.id || "").trim();
  if (!id) return null;

  if (value.k === "ap" && (value.d === "a" || value.d === "d")) {
    const askedIn = approvalChats.get(id) || pressedIn;
    if (pressedIn && askedIn !== pressedIn) return toast("This request was asked in another chat.");
    host
      .deliverApproval({ approvalId: id, userId: user, chatId: askedIn, approved: value.d === "a" })
      .catch((err) => console.error("lark approval error:", err && err.message ? err.message : err));
    return toast("Received.");
  }
  if (value.k === "aq") {
    const optionIndex = Number(value.i);
    if (!Number.isInteger(optionIndex) || optionIndex < 0) return null;
    const asked = questions.get(id);
    const askedIn = asked ? asked.chatId : pressedIn;
    if (pressedIn && askedIn !== pressedIn) return toast("This question was asked in another chat.");
    host
      .deliverQuestion({ questionId: id, optionIndex, userId: user, chatId: askedIn })
      .then((result) => {
        if (!result || !result.answered) console.info(`lark question ${id} is closed`);
      })
      .catch((err) => console.error("lark question error:", err && err.message ? err.message : err));
    return toast("Received.");
  }
  return null;
}

// One event of the long connection, as JSON. What it returns goes back to Lark in the answer.
function dispatch(host, body) {
  const header = (body && body.header) || {};
  const kind = String(header.event_type || "");
  if (kind !== "im.message.receive_v1" && kind !== "card.action.trigger") return null;
  if (!takeEvent(String(header.event_id || ""))) return null;
  return kind === "card.action.trigger" ? handleCardAction(host, body) : handleMessage(host, body);
}

// ---------------------------------------------------------------------------------------------
// The long connection
// ---------------------------------------------------------------------------------------------

async function openEndpoint(host) {
  const { appId, appSecret } = credentials(host);
  const res = await host.fetch(`${apiOrigin(host)}/callback/ws/endpoint`, {
    method: "POST",
    headers: { "Content-Type": "application/json; charset=utf-8", locale: "zh" },
    body: JSON.stringify({ AppID: appId, AppSecret: appSecret }),
  });
  const parsed = parseJSON(res.text);
  const data = (parsed && parsed.data) || {};
  const url = String(data.URL || "");
  if (!res.ok || !parsed || parsed.code !== 0 || !/^wss?:\/\//.test(url)) {
    const err = apiError("long connection endpoint", res.status, parsed);
    err.refused = Boolean(parsed && ENDPOINT_REFUSED.includes(parsed.code));
    throw err;
  }
  const service = /[?&]service_id=(\d+)/.exec(url);
  return { url, serviceId: service ? Number(service[1]) : 0, config: data.ClientConfig || {} };
}

function pingMsOf(config, fallback) {
  const seconds = Number(config && config.PingInterval);
  return seconds > 0 ? Math.max(seconds * 1000, 10) : fallback;
}

// Sends a ping every PingInterval for as long as the connection is open, and closes a
// connection that has been silent for three of them: the server answers every ping.
async function pingLoop(host, conn) {
  while (!conn.closed) {
    try {
      await conn.ws.sendBinary(toBase64(encodeFrame({ service: conn.serviceId, method: FRAME_CONTROL, headers: [["type", "ping"]] })));
    } catch (err) {
      if (!conn.closed) console.warn("lark ping failed:", err && err.message ? err.message : err);
      break;
    }
    // Waited in short steps: a pong may change the interval, and a closed connection ends the loop.
    for (const pingedAt = Date.now(); !conn.closed; ) {
      const left = pingedAt + conn.pingMs - Date.now();
      if (left <= 0) break;
      await host.sleep(Math.min(left, 1000));
    }
    if (!conn.closed && Date.now() - conn.lastSeen > conn.pingMs * 3 + 5000) {
      console.warn("lark long connection is silent; reconnecting");
      break;
    }
  }
  if (!conn.closed) {
    conn.closed = true;
    await conn.ws.close(1000, "reconnect").catch(() => {});
  }
}

async function handleFrame(host, conn, bytes) {
  let frame;
  try {
    frame = decodeFrame(bytes);
  } catch (err) {
    console.warn("lark frame could not be read:", err && err.message ? err.message : err);
    return;
  }
  const type = frame.headers.type || "";
  if (frame.method === FRAME_CONTROL) {
    // A pong may bring new connection settings.
    if (type === "pong" && frame.payload.length > 0) conn.pingMs = pingMsOf(parseJSON(utf8Decode(frame.payload)), conn.pingMs);
    return;
  }
  if (frame.method !== FRAME_DATA || (type !== "event" && type !== "card")) return;

  let payload = frame.payload;
  const sum = Number(frame.headers.sum || 1);
  if (sum > 1) {
    payload = reassemble(frame.headers.message_id || "", sum, Number(frame.headers.seq || 0), payload);
    if (!payload) return;
  }
  const started = Date.now();
  const answer = { code: 200 };
  const body = parseJSON(utf8Decode(payload));
  if (!body) {
    answer.code = 500;
  } else {
    try {
      const shown = dispatch(host, body);
      if (shown) answer.data = toBase64(utf8Encode(JSON.stringify(shown)));
    } catch (err) {
      console.error("lark event error:", err && err.stack ? err.stack : err);
    }
  }
  // Answered at once, before the runtime has done anything with it: Lark sends an event again
  // when its answer takes more than three seconds.
  await conn.ws.sendBinary(
    toBase64(encodeFrame({ answers: frame, headers: [["biz_rt", String(Date.now() - started)]], payload: utf8Encode(JSON.stringify(answer)) }))
  );
}

function questionText(req) {
  let text = String(req.text || "").trim();
  const options = Array.isArray(req.options) ? req.options : [];
  options.forEach((option, i) => {
    text += `${i === 0 ? "\n" : ""}\n${i + 1}. **${option.label}**`;
    if (option.description) text += ` - ${option.description}`;
  });
  return text;
}

const channel = {
  async run(host) {
    host.setStatus({ state: "connecting" });
    const appId = configText(host, "app_id");
    const appSecret = configText(host, "app_secret");
    if (!appId || !appSecret) {
      host.setStatus({
        state: "not_configured",
        detail: `Lark needs ${[!appId && "app_id", !appSecret && "app_secret"].filter(Boolean).join(" and ")}.`,
      });
      return { retryAfterMs: 60000 };
    }

    let endpoint;
    try {
      await tenantToken(host, false);
      endpoint = await openEndpoint(host);
    } catch (err) {
      if (err && err.refused) host.setStatus({ state: "offline", detail: `Lark refused the app: ${err.message}.` });
      throw err;
    }
    await loadBot(host);
    await loadSent(host);

    const ws = await host.openWebSocket(endpoint.url, { binaryFrames: "object" });
    const conn = { ws, serviceId: endpoint.serviceId, pingMs: pingMsOf(endpoint.config, DEFAULT_PING_MS), lastSeen: Date.now(), closed: false };
    host.setStatus({ state: "online", account: bot.name || appId });
    pingLoop(host, conn).catch((err) => console.error("lark ping loop error:", err && err.stack ? err.stack : err));
    try {
      for await (const frame of ws) {
        conn.lastSeen = Date.now();
        if (typeof frame === "string" || !frame || !frame.dataBase64) continue;
        await handleFrame(host, conn, fromBase64(frame.dataBase64));
      }
    } finally {
      conn.closed = true;
    }
    // The connection is gone; the runtime calls run again, which opens a new one.
    return { retryAfterMs: 1000 };
  },

  async sendText(host, req) {
    return sendMarkdown(host, req.chatId, req.text, req.replyTo);
  },

  async editText(host, req) {
    await updateMessage(host, req.messageId, req.text);
  },

  async deleteMessage(host, req) {
    await larkApi(host, "DELETE", `/im/v1/messages/${encodeURIComponent(String(req.messageId))}`);
  },

  async addReaction(host, req) {
    await larkApi(host, "POST", `/im/v1/messages/${encodeURIComponent(String(req.messageId))}/reactions`, {
      reaction_type: { emoji_type: emojiType(req.emoji) },
    });
  },

  async fetchMedia(host, item) {
    const meta = (item && item.meta) || {};
    const messageId = String(meta.messageId || "");
    const key = String((item && item.id) || "");
    if (!messageId || !key) throw new Error("lark attachment has no message or file key");
    const type = meta.type === "image" ? "image" : "file";
    const url = `${apiBase(host)}/im/v1/messages/${encodeURIComponent(messageId)}/resources/${encodeURIComponent(key)}?type=${type}`;
    return host.downloadToCache(url, {
      headers: { Authorization: `Bearer ${await tenantToken(host, false)}` },
      fileName: item.name || "lark_file",
      maxBytes: host.channel.maxFileBytes,
    });
  },

  // A picture is uploaded as an image and shown in the chat, a voice message as Opus audio, and
  // anything else as a file. Lark has no caption: it follows as a message of its own.
  async sendFile(host, req) {
    const target = req.target || req.chatId;
    destination(target);
    const name = String(req.name || "attachment");
    const asFile = async (fileType, msgType) => {
      const data = await larkUpload(host, "/im/v1/files", {
        fileField: "file",
        filePath: req.path,
        fileName: name,
        mimeType: req.mimeType || undefined,
        fields: { file_type: fileType, file_name: name },
      });
      if (!data.file_key) throw new Error("lark file upload returned no file_key");
      return sendMessage(host, target, msgType, { file_key: String(data.file_key) }, req.replyTo);
    };
    let result;
    if (req.as === "photo") {
      let imageKey = "";
      try {
        const data = await larkUpload(host, "/im/v1/images", {
          fileField: "image",
          filePath: req.path,
          fileName: name,
          mimeType: req.mimeType || undefined,
          fields: { image_type: "message" },
        });
        imageKey = data.image_key ? String(data.image_key) : "";
      } catch (err) {
        // A picture Lark will not take as an image (too large, an odd format) still arrives, as a file.
        if (!err || !err.larkCode) throw err;
      }
      result = imageKey ? await sendMessage(host, target, "image", { image_key: imageKey }, req.replyTo) : await asFile(fileTypeOf(name), "file");
    } else if (req.as === "voice") {
      result = await asFile("opus", "audio");
    } else {
      result = await asFile(fileTypeOf(name), "file");
    }
    const caption = String(req.caption || "").trim();
    if (caption) await sendMarkdown(host, target, caption, "");
    return result;
  },

  async sendProactive(host, req) {
    const dest = destination(req.target || req.peerId, req.protocol);
    const target = `${dest.type === "chat_id" ? "lark" : "lark_user"}:${dest.id}`;
    if (req.filePath) {
      await channel.sendFile(host, {
        chatId: target,
        path: req.filePath,
        name: req.fileName || "attachment",
        caption: req.caption || req.text || "",
      });
      return;
    }
    for (const part of splitText(req.text, host.channel.maxTextLength)) {
      await sendMarkdown(host, target, part, "");
    }
  },

  // Heartbeat notifications go to the owners; without owners, to the allowed chats.
  notifyTargets(host) {
    const owners = parseList(host.config.owner_user_ids);
    if (owners.length > 0) return owners.map((id) => `lark_user:${id}`);
    return parseList(host.config.allowed_chat_ids).map((id) => `lark:${id}`);
  },

  async sendApproval(host, req) {
    approvalChats.set(req.approvalId, req.chatId);
    const buttons = [
      button("Approve", "primary", { k: "ap", d: "a", id: req.approvalId }),
      button("Deny", "danger", { k: "ap", d: "d", id: req.approvalId }),
    ];
    return sendMarkdown(host, req.chatId, req.text || "Approval required.", req.replyTo, buttons);
  },

  async updateApproval(host, req) {
    approvalChats.delete(req.approvalId);
    await updateMessage(host, req.messageId, req.outcome || (req.approved ? "Approved." : "Denied."));
  },

  async sendQuestion(host, req) {
    const options = Array.isArray(req.options) ? req.options : [];
    const buttons = options.map((option) => button(String(option.label).slice(0, 60), "default", { k: "aq", id: req.questionId, i: option.index }));
    let hint = "Reply with your answer.";
    if (options.length > 0) hint = req.choicesOnly ? "Choose one." : "Choose one, or reply with your own answer.";
    questions.set(req.questionId, { chatId: req.chatId, text: String(req.text || "").trim() });
    return sendMarkdown(host, req.chatId, questionText(req), req.replyTo, buttons, hint);
  },

  async updateQuestion(host, req) {
    const asked = questions.get(req.questionId);
    questions.delete(req.questionId);
    await updateMessage(host, req.messageId, (asked && asked.text) || "Question", [], req.outcome || "");
  },
};

export default channel;
