// LINE Messaging API: a bot that is told of messages by a signed webhook and answers over HTTP.
// See docs/channels/line.md.

const DEFAULT_BASE_URL = "https://api.line.me";
const DEFAULT_DATA_BASE_URL = "https://api-data.line.me";

const REQUEST_TIMEOUT_MS = 30 * 1000;
const PROFILE_TIMEOUT_MS = 5 * 1000;
// How often the token is checked again while the channel waits for webhooks.
const RECHECK_MS = 15 * 60 * 1000;

// A text message holds at most 5000 characters; the manifest cuts replies at 4500.
const MAX_TEXT_LENGTH = 4500;
// Limits of a Buttons template and of quick replies.
const TEMPLATE_TEXT_LENGTH = 160;
const TEMPLATE_MAX_ACTIONS = 4;
const QUICK_REPLY_MAX_ITEMS = 13;
const ACTION_LABEL_LENGTH = 20;
const ALT_TEXT_LENGTH = 400;
const POSTBACK_DATA_LENGTH = 300;

// A reply token answers one webhook event, once, and only for a short while. An older one is
// not tried: the message is pushed.
const REPLY_TOKEN_MAX_AGE_MS = 10 * 60 * 1000;
const MAX_REPLY_TOKENS = 500;
const MAX_SEEN_EVENTS = 1000;
const MAX_SENT_MESSAGES = 500;
const MAX_KNOWN_NAMES = 500;
const NAME_RETRY_MS = 5 * 60 * 1000;
const LOADING_SECONDS = 20;

const PUSH_ATTEMPTS = 3;
const PUSH_RETRY_FIRST_MS = 1000;

// The module's state lives as long as the process: run is called again after it returns.
let botUserId = "";
let botBasicId = "";
let botName = "";
/** Reply tokens not used yet, by the id of the message they came with, and when each came. */
const replyTokens = new Map();
const tokenTimes = new Map();
/** Reply tokens that were used, or found to be dead. */
const spentTokens = new Set();
/** The webhook events handled so far, by webhookEventId: LINE sends one again when it is not sure. */
const seenEvents = new Set();
/** The ids of the messages this bot sent, to know an answer to one of them. */
const sentMessages = new Set();
/** Display names by user id; a failed lookup is kept as "" until `retryAt`. */
const names = new Map();
/** What is being delivered, one chain per chat, so that a chat's messages stay in order. */
const lanes = new Map();

// ---------------------------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------------------------

function trimBase(raw, fallback) {
  const base = String(raw || "").trim().replace(/\/+$/, "");
  return base || fallback;
}

function apiBase(host) {
  return trimBase(host.config.base_url, DEFAULT_BASE_URL);
}

function dataBase(host) {
  return trimBase(host.config.data_base_url, DEFAULT_DATA_BASE_URL);
}

function accessToken(host) {
  return String(host.config.channel_access_token || "").trim();
}

function channelSecret(host) {
  return String(host.config.channel_secret || "").trim();
}

function authHeaders(host, more) {
  return { Authorization: `Bearer ${accessToken(host)}`, ...(more || {}) };
}

/** The ids of a setting that lists them, separated by commas, spaces or new lines. */
function idList(raw) {
  const ids = [];
  for (const part of String(raw || "").split(/[\s,]+/)) {
    const id = chatOf(part);
    if (id && !ids.includes(id)) ids.push(id);
  }
  return ids;
}

function groupAllowed(host, groupId) {
  const allowed = idList(host.config.allowed_group_ids);
  return allowed.length === 0 || allowed.includes(groupId);
}

// ---------------------------------------------------------------------------------------------
// IDs
// ---------------------------------------------------------------------------------------------

/** The bare LINE id of a chat id or target: "line:<id>", "line_user:<id>" or "<id>". */
function chatOf(raw) {
  let value = String(raw || "").trim();
  const prefixed = /^(line_user|line):/i.exec(value);
  if (prefixed) value = value.slice(prefixed[0].length).trim();
  return value && !/[:\s/]/.test(value) ? value : "";
}

/** A user's id starts with "U"; a group's with "C" and a room's with "R". */
function isUserChat(chatId) {
  return /^U/.test(chatId);
}

function remember(set, value, max) {
  if (!value) return;
  set.delete(value);
  set.add(value);
  while (set.size > max) set.delete(set.values().next().value);
}

/** A version 4 UUID, for X-Line-Retry-Key. */
function retryKey(host) {
  const hex = host.crypto.randomHex(16);
  const variant = ((parseInt(hex.slice(16, 18), 16) & 0x3f) | 0x80).toString(16).padStart(2, "0");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-4${hex.slice(13, 16)}-${variant}${hex.slice(18, 20)}-${hex.slice(20, 32)}`;
}

/** The text, cut to what LINE counts as `max` characters (UTF-16 units), without splitting one. */
function cut(text, max) {
  const value = String(text || "");
  if (value.length <= max) return value;
  let out = "";
  for (const char of value) {
    if (out.length + char.length > max - 1) break;
    out += char;
  }
  return out + "…";
}

/** Compares two strings without stopping at the first difference. */
function constantTimeEqual(a, b) {
  const left = String(a);
  const right = String(b);
  let diff = left.length ^ right.length;
  const length = Math.max(left.length, right.length);
  for (let i = 0; i < length; i++) {
    diff |= (i < left.length ? left.charCodeAt(i) : 0) ^ (i < right.length ? right.charCodeAt(i) : 0);
  }
  return diff === 0;
}

// ---------------------------------------------------------------------------------------------
// The Messaging API
// ---------------------------------------------------------------------------------------------

/** An error response: the HTTP status and what the API said. */
function apiError(what, res) {
  let message = "";
  let details = [];
  try {
    const parsed = JSON.parse(res.text || "{}") || {};
    message = String(parsed.message || "").trim();
    for (const detail of Array.isArray(parsed.details) ? parsed.details : []) {
      const part = [String((detail && detail.property) || "").trim(), String((detail && detail.message) || "").trim()]
        .filter(Boolean)
        .join(": ");
      if (part) details.push(part);
    }
  } catch (_) {
    message = String(res.text || "").trim().slice(0, 200);
  }
  let text = `line: ${what} failed (HTTP ${res.status})`;
  if (message) text += `: ${message}`;
  if (details.length > 0) text += ` (${details.join("; ")})`;
  const err = new Error(text);
  err.status = Number(res.status || 0);
  err.apiMessage = `${message} ${details.join(" ")}`.toLowerCase();
  return err;
}

async function api(host, method, path, body, init) {
  const headers = authHeaders(host, { Accept: "application/json", ...((init && init.headers) || {}) });
  const request = { method, headers, timeoutMs: (init && init.timeoutMs) || REQUEST_TIMEOUT_MS };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    request.body = JSON.stringify(body);
  }
  const res = await host.fetch(`${apiBase(host)}${path}`, request);
  if (!res.ok) throw apiError(`${method} ${path}`, res);
  if (!res.text) return {};
  try {
    return JSON.parse(res.text) || {};
  } catch (_) {
    return {};
  }
}

/** A missing, revoked or wrong channel access token: trying again does not help. */
function isUnauthorized(err) {
  return !!err && (err.status === 401 || err.status === 403);
}

/** The reply token is used up, too old, or was never one: the message can still be pushed. */
function isDeadReplyToken(err) {
  if (!err || err.status !== 400) return false;
  const message = String(err.apiMessage || "").replace(/_/g, " ");
  return message.includes("reply token") || message.includes("replytoken");
}

function noteSent(result) {
  const sent = Array.isArray(result && result.sentMessages) ? result.sentMessages : [];
  let first = "";
  for (const message of sent) {
    const id = String((message && message.id) || "").trim();
    if (!id) continue;
    if (!first) first = id;
    remember(sentMessages, id, MAX_SENT_MESSAGES);
  }
  return first;
}

/**
 * Pushes messages to a chat. A push that got no answer, or a 5xx, is sent again under the same
 * retry key, which LINE answers 409 to when it had taken the first.
 */
async function push(host, chatId, messages) {
  const key = retryKey(host);
  let wait = PUSH_RETRY_FIRST_MS;
  for (let attempt = 1; ; attempt++) {
    try {
      return noteSent(await api(host, "POST", "/v2/bot/message/push", { to: chatId, messages }, { headers: { "X-Line-Retry-Key": key } }));
    } catch (err) {
      if (err && err.status === 409) return "";
      const transient = !err || !err.status || err.status >= 500;
      if (!transient || attempt >= PUSH_ATTEMPTS) throw err;
      await host.sleep(wait);
      wait *= 2;
    }
  }
}

/**
 * Sends messages to a chat: as the reply to a webhook event when its token is given and still
 * good, which costs nothing of the monthly quota, and as a push otherwise.
 */
async function send(host, chatId, messages, replyToken) {
  if (!chatId) throw new Error("line: a chat id is required");
  const token = String(replyToken || "").trim();
  if (token && !spentTokens.has(token) && isFresh(token)) {
    remember(spentTokens, token, MAX_REPLY_TOKENS * 2);
    try {
      return { messageId: noteSent(await api(host, "POST", "/v2/bot/message/reply", { replyToken: token, messages })) };
    } catch (err) {
      if (!isDeadReplyToken(err)) throw err;
      console.warn(`line: the reply token for ${chatId} was not accepted; pushing instead`);
    }
  }
  return { messageId: await push(host, chatId, messages) };
}

function keepReplyToken(messageId, token) {
  if (!messageId || !token) return;
  replyTokens.delete(messageId);
  replyTokens.set(messageId, token);
  while (replyTokens.size > MAX_REPLY_TOKENS) replyTokens.delete(replyTokens.keys().next().value);
  tokenTimes.delete(token);
  tokenTimes.set(token, Date.now());
  while (tokenTimes.size > MAX_REPLY_TOKENS) tokenTimes.delete(tokenTimes.keys().next().value);
}

/** False for a token that came too long ago to be worth a try. */
function isFresh(token) {
  const at = tokenTimes.get(token);
  return at === undefined || Date.now() - at <= REPLY_TOKEN_MAX_AGE_MS;
}

/** The reply token that came with a message, taken out: it is good for one send. */
function takeReplyToken(messageId) {
  const id = String(messageId || "").trim();
  const token = id ? replyTokens.get(id) : "";
  if (!token) return "";
  replyTokens.delete(id);
  return token;
}

/**
 * The token to answer with: the one the runtime hands back, or the one kept for the message
 * that is answered. Either way it is taken out of what is kept.
 */
function replyTokenFor(req) {
  const kept = takeReplyToken(req.replyTo);
  return String(req.interactionToken || "").trim() || kept;
}

// ---------------------------------------------------------------------------------------------
// Who the bot is, and who writes to it
// ---------------------------------------------------------------------------------------------

async function loadIdentity(host) {
  const info = await api(host, "GET", "/v2/bot/info");
  const userId = String(info.userId || "").trim();
  if (!userId) throw new Error("line: /v2/bot/info returned no userId");
  botUserId = userId;
  botBasicId = String(info.basicId || "").trim();
  botName = String(info.displayName || "").trim();
  await host.storage.set("bot", { userId: botUserId, basicId: botBasicId, displayName: botName });
  return botName || botBasicId || botUserId;
}

/** The sender's display name, asked once and remembered. "" when LINE does not tell. */
async function senderName(host, source, userId) {
  const known = names.get(userId);
  if (known && (known.name || Date.now() < known.retryAt)) return known.name;
  let path = `/v2/bot/profile/${encodeURIComponent(userId)}`;
  if (source.type === "group" && source.groupId) {
    path = `/v2/bot/group/${encodeURIComponent(source.groupId)}/member/${encodeURIComponent(userId)}`;
  } else if (source.type === "room" && source.roomId) {
    path = `/v2/bot/room/${encodeURIComponent(source.roomId)}/member/${encodeURIComponent(userId)}`;
  }
  let name = "";
  try {
    const profile = await api(host, "GET", path, undefined, { timeoutMs: PROFILE_TIMEOUT_MS });
    name = String(profile.displayName || "").trim();
  } catch (_) {
    name = "";
  }
  names.delete(userId);
  names.set(userId, { name, retryAt: Date.now() + NAME_RETRY_MS });
  while (names.size > MAX_KNOWN_NAMES) names.delete(names.keys().next().value);
  return name;
}

// ---------------------------------------------------------------------------------------------
// Webhook events
// ---------------------------------------------------------------------------------------------

/** Where an event happened: the chat, whether it is a group, and who did it. null to ignore it. */
function placeOf(host, event) {
  const source = (event && event.source) || {};
  const userId = String(source.userId || "").trim();
  const type = String(source.type || "").trim().toLowerCase();
  let chatId = "";
  if (type === "user") chatId = userId;
  else if (type === "group") chatId = String(source.groupId || "").trim();
  else if (type === "room") chatId = String(source.roomId || "").trim();
  if (!chatId || !userId) return null;
  const group = type !== "user";
  if (group && !groupAllowed(host, chatId)) return null;
  return { chatId, userId, group, source: { type, groupId: source.groupId, roomId: source.roomId } };
}

/** The text without the mention of the bot itself, and whether there was one. */
function readMentions(message) {
  let text = String(message.text || "");
  const mentionees = (message.mention && Array.isArray(message.mention.mentionees) && message.mention.mentionees) || [];
  const own = [];
  for (const mentionee of mentionees) {
    if (!mentionee) continue;
    const self = mentionee.isSelf === true || (!!botUserId && String(mentionee.userId || "").trim() === botUserId);
    if (self) own.push(mentionee);
  }
  // The positions are of the text as it came, so the last mention is cut first.
  for (const mentionee of own.slice().sort((a, b) => Number(b.index || 0) - Number(a.index || 0))) {
    const index = Number(mentionee.index);
    const length = Number(mentionee.length);
    if (Number.isInteger(index) && Number.isInteger(length) && index >= 0 && length > 0 && index + length <= text.length) {
      text = text.slice(0, index) + text.slice(index + length);
    }
  }
  return { text: text.replace(/[ \t]{2,}/g, " ").trim(), mentionedSelf: own.length > 0 };
}

/** An image or audio message as the runtime wants it: fetched only when the message is answered. */
function mediaItem(message, kind) {
  const id = String(message.id).trim();
  const provider = message.contentProvider || {};
  const item = { id, kind, name: `line_${id.replace(/[^A-Za-z0-9_-]/g, "_")}${kind === "audio" ? ".m4a" : ".jpg"}`, meta: {} };
  if (String(provider.type || "").toLowerCase() === "external" && provider.originalContentUrl) {
    // Content LINE does not keep: it is fetched from where the sender's client put it.
    item.url = String(provider.originalContentUrl);
    item.meta.external = true;
  }
  return item;
}

async function handleMessage(host, event) {
  const place = placeOf(host, event);
  const message = event.message || {};
  const messageId = String(message.id || "").trim();
  if (!place || !messageId) return;

  const inbound = {
    mode: "chat",
    chatId: place.chatId,
    chatType: place.group ? "group" : "dm",
    messageId,
    senderId: place.userId,
    text: "",
  };
  switch (String(message.type || "").toLowerCase()) {
    case "text": {
      const read = readMentions(message);
      if (!read.text) return;
      inbound.text = read.text;
      if (read.mentionedSelf) inbound.mentionedSelf = true;
      break;
    }
    case "image":
      inbound.media = [mediaItem(message, "image")];
      break;
    case "audio":
      inbound.media = [mediaItem(message, "audio")];
      break;
    default:
      // Stickers, videos, files and locations are not read.
      return;
  }
  const quoted = String(message.quotedMessageId || "").trim();
  if (quoted) {
    inbound.replyTo = quoted;
    if (sentMessages.has(quoted)) inbound.repliedToSelf = true;
  }
  const timestamp = Number(event.timestamp);
  if (Number.isFinite(timestamp) && timestamp > 0) inbound.sentAt = new Date(timestamp).toISOString();

  const replyToken = String(event.replyToken || "").trim();
  if (replyToken) {
    keepReplyToken(messageId, replyToken);
    // The runtime takes a message that carries a token for one addressed to the bot. In a group
    // that holds for a mention and for a command; any other message keeps its token here, and
    // sendText finds it by the id of the message it answers.
    if (!place.group || inbound.mentionedSelf || inbound.text.startsWith("/")) inbound.interactionToken = replyToken;
  }

  if (!place.group && idList(host.config.owner_user_ids).includes(place.userId)) inbound.senderIsOwner = true;

  const name = await senderName(host, place.source, place.userId);
  if (name) inbound.senderName = name;
  await host.deliver(inbound);
}

/**
 * Says something with a reply token and nothing else: what is said to a press of a button is not
 * worth a pushed message when the token is no longer good.
 */
async function replyOnly(host, replyToken, text) {
  if (!replyToken || spentTokens.has(replyToken)) return;
  remember(spentTokens, replyToken, MAX_REPLY_TOKENS * 2);
  await api(host, "POST", "/v2/bot/message/reply", { replyToken, messages: [{ type: "text", text }] }).catch(() => {});
}

async function handlePostback(host, event) {
  const place = placeOf(host, event);
  const data = String((event.postback && event.postback.data) || "").trim();
  if (!place || !data) return;
  const replyToken = String(event.replyToken || "").trim();

  const approval = /^ap:(.+):([01])$/.exec(data);
  if (approval) {
    const approved = approval[2] === "1";
    try {
      await host.deliverApproval({ approvalId: approval[1], userId: place.userId, chatId: place.chatId, approved });
    } catch (err) {
      // Not this user's to decide, or decided already.
      console.warn("line: a press on an approval's buttons was not taken:", (err && err.message) || err);
      return;
    }
    // An approved run goes on and answers; a denied one says nothing more, so the press is
    // answered here, with its own token.
    if (!approved) await replyOnly(host, replyToken, "Denied.");
    return;
  }
  const question = /^aq:(.+):(\d+)$/.exec(data);
  if (question) {
    const result = await host.deliverQuestion({
      questionId: question[1],
      optionIndex: Number(question[2]),
      userId: place.userId,
      chatId: place.chatId,
    });
    if (!(result && result.answered)) await replyOnly(host, replyToken, "This question is closed.");
  }
  // Any other postback is not one of this bot's buttons.
}

/** Hands one event over, after the ones of its chat that came before it. */
function accept(host, event) {
  if (!event || typeof event !== "object") return;
  // In standby another module of the channel answers, and this one may not.
  if (String(event.mode || "active").toLowerCase() === "standby") return;
  const type = String(event.type || "").toLowerCase();
  if (type !== "message" && type !== "postback") return;
  const eventId = String(event.webhookEventId || "").trim();
  if (eventId) {
    if (seenEvents.has(eventId)) return;
    remember(seenEvents, eventId, MAX_SEEN_EVENTS);
  }
  const source = event.source || {};
  const lane = String(source.groupId || source.roomId || source.userId || "");
  const work = () => (type === "message" ? handleMessage(host, event) : handlePostback(host, event));
  const next = (lanes.get(lane) || Promise.resolve()).then(work).catch((err) => {
    console.error(`line: ${type} event ${eventId || "(no id)"} failed:`, (err && err.message) || err);
  });
  lanes.set(lane, next);
  next.then(() => {
    if (lanes.get(lane) === next) lanes.delete(lane);
  });
}

// ---------------------------------------------------------------------------------------------
// Buttons
// ---------------------------------------------------------------------------------------------

function postbackAction(label, data, displayText) {
  if (data.length > POSTBACK_DATA_LENGTH) throw new Error("line: the button's data is too long");
  return { type: "postback", label: cut(label, ACTION_LABEL_LENGTH), data, displayText: cut(displayText || label, 300) };
}

/** A text message, and a Buttons template under it. The template's own text is short. */
function buttonMessages(text, actions) {
  const body = String(text || "").trim() || "Choose one.";
  const messages = [];
  if (body.length > TEMPLATE_TEXT_LENGTH) messages.push({ type: "text", text: cut(body, MAX_TEXT_LENGTH) });
  messages.push({
    type: "template",
    altText: cut(body, ALT_TEXT_LENGTH),
    template: { type: "buttons", text: messages.length > 0 ? "Choose below." : body, actions },
  });
  return messages;
}

function questionMessages(req) {
  const options = Array.isArray(req.options) ? req.options : [];
  const question = String(req.text || "").trim();
  if (options.length === 0) return [{ type: "text", text: cut(question, MAX_TEXT_LENGTH) }];

  const plain = options.every((option) => !option.description && String(option.label || "").length <= ACTION_LABEL_LENGTH);
  const action = (option) => postbackAction(String(option.label || `Option ${option.index + 1}`), `aq:${req.questionId}:${option.index}`, String(option.label || ""));
  if (plain && options.length <= TEMPLATE_MAX_ACTIONS) return buttonMessages(question, options.map(action));

  // More choices than a template holds, or choices that need a line of their own: they are
  // listed in the text, with a quick reply for each of the first thirteen.
  const lines = [question, ""];
  options.forEach((option, i) => {
    const description = String(option.description || "").trim();
    lines.push(`${i + 1}. ${String(option.label || "").trim()}${description ? ` — ${description}` : ""}`);
  });
  return [
    {
      type: "text",
      text: cut(lines.join("\n").trim(), MAX_TEXT_LENGTH),
      quickReply: { items: options.slice(0, QUICK_REPLY_MAX_ITEMS).map((option) => ({ type: "action", action: action(option) })) },
    },
  ];
}

// ---------------------------------------------------------------------------------------------
// What the runtime calls
// ---------------------------------------------------------------------------------------------

export default {
  async run(host) {
    if (!accessToken(host) || !channelSecret(host)) {
      host.setStatus({ state: "offline", detail: "Set the channel access token and the channel secret of the LINE channel." });
      throw new Error("line: channel_access_token and channel_secret are required");
    }
    if (!botUserId) {
      const stored = (await host.storage.get("bot")) || {};
      botUserId = String(stored.userId || "").trim();
    }
    host.setStatus({ state: "connecting" });
    for (;;) {
      let account = "";
      try {
        account = await loadIdentity(host);
      } catch (err) {
        if (isUnauthorized(err)) {
          host.setStatus({ state: "offline", detail: "LINE rejected the channel access token. Issue a new one in the LINE Developers Console." });
        }
        throw err;
      }
      host.setStatus({ state: "online", account });
      // Messages come in by webhook; there is nothing to stay connected to.
      await host.sleep(RECHECK_MS);
    }
  },

  async onWebhook(host, req) {
    if (String(req.method || "").toUpperCase() !== "POST") {
      return { status: 405, headers: { Allow: "POST" }, body: "method not allowed" };
    }
    const secret = channelSecret(host);
    const given = String((req.headers && req.headers["x-line-signature"]) || "").trim();
    let expected = "";
    if (secret && given) {
      try {
        expected = host.crypto.hmacSha256Base64(secret, { base64: String(req.bodyBase64 || "") });
      } catch (_) {
        expected = "";
      }
    }
    if (!expected || !constantTimeEqual(expected, given)) {
      return { status: 401, body: "invalid signature" };
    }

    let payload = null;
    try {
      payload = JSON.parse(req.body);
    } catch (_) {
      payload = null;
    }
    if (!payload || typeof payload !== "object" || Array.isArray(payload)) {
      return { status: 400, body: "invalid json" };
    }
    // LINE wants its answer at once: the events are handed over after it, in order per chat.
    for (const event of Array.isArray(payload.events) ? payload.events : []) accept(host, event);
    return { status: 200, body: "{}" };
  },

  async sendText(host, req) {
    const text = String(req.text || "").trim();
    const token = replyTokenFor(req);
    if (!text) return {};
    return send(host, chatOf(req.chatId), [{ type: "text", text }], token);
  },

  /** LINE shows the loading animation in a chat with one user only. */
  async sendTyping(host, req) {
    const chatId = chatOf(req.chatId);
    if (!isUserChat(chatId)) return;
    await api(host, "POST", "/v2/bot/chat/loading/start", { chatId, loadingSeconds: LOADING_SECONDS });
  },

  async fetchMedia(host, item) {
    const init = { fileName: item.name || "line_attachment", maxBytes: host.channel.maxFileBytes };
    if (item.meta && item.meta.external && item.url) return host.downloadToCache(String(item.url), init);
    const id = String(item.id || "").trim();
    if (!id) throw new Error("line: the attachment has no message id");
    return host.downloadToCache(`${dataBase(host)}/v2/bot/message/${encodeURIComponent(id)}/content`, {
      ...init,
      headers: authHeaders(host),
    });
  },

  async sendProactive(host, req) {
    if (req.filePath) throw new Error("line: files cannot be sent");
    const chatId = chatOf(req.peerId) || chatOf(req.target);
    if (!chatId) throw new Error(`line: ${JSON.stringify(String(req.target || ""))} is not a LINE user, group or room`);
    const text = String(req.text || "").trim();
    if (!text) throw new Error("line: text is required");
    const chars = Array.from(text);
    for (let start = 0; start < chars.length; start += MAX_TEXT_LENGTH) {
      await push(host, chatId, [{ type: "text", text: chars.slice(start, start + MAX_TEXT_LENGTH).join("") }]);
    }
  },

  notifyTargets(host) {
    return idList(host.config.owner_user_ids)
      .filter(isUserChat)
      .map((id) => `line_user:${id}`);
  },

  async sendApproval(host, req) {
    const approve = postbackAction("Approve", `ap:${req.approvalId}:1`, "Approve");
    const deny = postbackAction("Deny", `ap:${req.approvalId}:0`, "Deny");
    return send(host, chatOf(req.chatId), buttonMessages(req.text, [approve, deny]), takeReplyToken(req.replyTo));
  },

  async sendQuestion(host, req) {
    return send(host, chatOf(req.chatId), questionMessages(req), takeReplyToken(req.replyTo));
  },
};
