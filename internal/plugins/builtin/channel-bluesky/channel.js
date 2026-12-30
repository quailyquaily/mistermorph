// Bluesky as a channel: direct messages through the chat service, public mentions answered in
// their thread, and proactive posts. Everything the AT Protocol needs (the app-password session,
// rich-text facets, splitting by graphemes) lives here; the runtime owns the conversations.

const DEFAULT_SERVICE = "https://bsky.social";
// Requests carrying this header are forwarded to the chat service by the PDS.
const CHAT_PROXY = "did:web:api.bsky.chat#bsky_chat";
const MAX_MESSAGE_GRAPHEMES = 1000;
const MAX_POST_GRAPHEMES = 300;
// How old an unread message or mention may be and still be answered after a start; older ones are
// only marked read.
const REPLAY_WINDOW_MS = 24 * 60 * 60 * 1000;
const MAX_BACKOFF_MS = 5 * 60 * 1000;
const REAUTH_PAUSE_MS = 15 * 60 * 1000;
const MAX_RETRY_WAIT_MS = 60 * 1000;
const MAX_IMAGE_BYTES = 5 * 1024 * 1024;
const IMAGE_HOSTS = ["cdn.bsky.app", "video.bsky.app"];
// The most a list method gives in one page.
const PAGE_SIZE = 100;
const SEEN_MENTIONS_KEPT = 500;
const POST_REFS_KEPT = 200;

const STATUS_CONNECTING = "connecting";
const STATUS_ONLINE = "online";
const STATUS_DISCONNECTED = "disconnected";
const STATUS_REAUTH = "reauth_needed";
const STATUS_NOT_CONFIGURED = "not_configured";

const DM_ACCESS_HINT =
  'the app password has no access to direct messages: create one with "Allow access to your direct messages" ticked';

let session = null;
let refreshing = null;
let lists = null;
let modeStatus = {};
const postRefs = new Map();
const handleCache = new Map();

// ---------------------------------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------------------------------

function configText(host, key) {
  const value = host.config[key];
  if (value === undefined || value === null) return "";
  if (Array.isArray(value)) return value.join(",");
  return String(value).trim();
}

function configNumber(host, key, fallback, min, max) {
  let n = Number(host.config[key]);
  if (host.config[key] === undefined || host.config[key] === null || host.config[key] === "" || Number.isNaN(n)) {
    n = fallback;
  }
  if (min !== undefined && n < min) n = min;
  if (max !== undefined && n > max) n = max;
  return n;
}

function identifierOf(host) {
  return configText(host, "identifier").replace(/^@/, "");
}

function serviceOf(host) {
  return (configText(host, "service_url") || DEFAULT_SERVICE).replace(/\/+$/, "");
}

function isDid(value) {
  return /^did[:.]/.test(String(value || "").trim());
}

// A DID without colons ("did:plc:abc" -> "did.plc.abc"): the form Morph's chat and contact ids
// use. didFromPeer reads it back.
function peerId(did) {
  const value = String(did || "").trim();
  if (!value.startsWith("did:")) return value;
  const parts = value.split(":");
  return [parts[0], parts[1], parts.slice(2).join(":")].join(".");
}

function didFromPeer(peer) {
  const value = String(peer || "").trim();
  if (!value.startsWith("did.")) return value;
  const first = value.indexOf(".");
  const second = value.indexOf(".", first + 1);
  if (second < 0) return value;
  return `${value.slice(0, first)}:${value.slice(first + 1, second)}:${value.slice(second + 1)}`;
}

function cleanHandle(handle) {
  const value = String(handle || "").trim().replace(/^@/, "").toLowerCase();
  return value === "handle.invalid" ? "" : value;
}

const segmenter =
  typeof Intl !== "undefined" && typeof Intl.Segmenter === "function"
    ? new Intl.Segmenter(undefined, { granularity: "grapheme" })
    : null;

// The text's graphemes, which is what Bluesky's length limits count. Without Intl.Segmenter it
// falls back to code points, which never undercounts.
function graphemes(text) {
  const value = String(text || "");
  if (!segmenter) return Array.from(value);
  const out = [];
  for (const part of segmenter.segment(value)) out.push(part.segment);
  return out;
}

const utf8 = typeof TextEncoder === "function" ? new TextEncoder() : null;

function utf8Length(text) {
  if (utf8) return utf8.encode(text).length;
  let n = 0;
  for (const ch of text) {
    const cp = ch.codePointAt(0);
    n += cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
  }
  return n;
}

function breakIndex(window) {
  for (let i = window.length - 1; i > 1; i--) {
    if (window[i] === "\n" && window[i - 1] === "\n") return i + 1;
  }
  for (const sep of ["\n", "\r\n", " "]) {
    const i = window.lastIndexOf(sep);
    if (i > 0) return i + 1;
  }
  return window.length;
}

// Cuts text into parts of at most `max` graphemes: at a paragraph end, else a line end, else a
// space, else anywhere.
function splitText(text, max) {
  const trimmed = String(text || "").trim();
  if (!trimmed) return [];
  let rest = graphemes(trimmed);
  const parts = [];
  while (rest.length > max) {
    let cut = breakIndex(rest.slice(0, max));
    let chunk = rest.slice(0, cut).join("").replace(/[ \t\r\n]+$/, "");
    if (!chunk) {
      cut = max;
      chunk = rest.slice(0, cut).join("");
    }
    parts.push(chunk);
    rest = rest.slice(cut);
    while (rest.length > 0 && /^[\r\n]+$/.test(rest[0])) rest.shift();
  }
  if (rest.length > 0) parts.push(rest.join(""));
  return parts;
}

// At most maxPosts posts of at most `limit` graphemes; the last ends with an ellipsis when the
// text is longer than that.
function splitPosts(text, limit, maxPosts) {
  const parts = splitText(text, limit);
  if (parts.length <= maxPosts) return parts;
  const kept = parts.slice(0, maxPosts);
  let last = graphemes(kept[maxPosts - 1].trim());
  if (last.length > limit - 1) last = last.slice(0, limit - 1);
  kept[maxPosts - 1] = `${last.join("")}…`;
  return kept;
}

function parseTime(value) {
  const ms = Date.parse(String(value || "").trim());
  return Number.isNaN(ms) ? 0 : ms;
}

function isBot(profile) {
  const labels = (profile && Array.isArray(profile.labels) && profile.labels) || [];
  return labels.some(
    (label) =>
      label &&
      String(label.val || "").toLowerCase() === "bot" &&
      String(label.src || "").toLowerCase() === String(profile.did || "").toLowerCase()
  );
}

// ---------------------------------------------------------------------------------------------
// XRPC and the session
// ---------------------------------------------------------------------------------------------

function xrpcError(nsid, res) {
  let name = "";
  let message = "";
  try {
    const body = res.json() || {};
    name = String(body.error || "").trim();
    message = String(body.message || "").trim();
  } catch (_) {
    // Not JSON: the status says what there is to say.
  }
  let text = `Bluesky ${nsid}: HTTP ${res.status}`;
  if (name) text += ` ${name}`;
  if (message) text += `: ${message}`;
  const err = new Error(text);
  err.xrpc = true;
  err.status = res.status;
  err.code = name;
  err.detail = message;
  // ratelimit-reset is the Unix time at which the window resets.
  const reset = Number((res.headers && res.headers["ratelimit-reset"]) || 0);
  err.retryAfterMs = reset > 0 ? reset * 1000 - Date.now() : 0;
  return err;
}

// Credentials the server refused: retrying does not help until they change.
function isUnauthorized(err) {
  if (!err || !err.xrpc) return false;
  if (["AuthenticationRequired", "AccountTakedown", "AccountDeactivated", "InvalidToken"].includes(err.code)) {
    return true;
  }
  return err.status === 401;
}

function isExpired(err) {
  if (!err || !err.xrpc) return false;
  return err.code === "ExpiredToken" || (err.code === "InvalidToken" && err.status === 400);
}

// An app password made without access to direct messages.
function isMissingScope(err) {
  if (!err || !err.xrpc) return false;
  const text = `${err.code} ${err.detail}`.toLowerCase();
  return text.includes("scope") || text.includes("xrpcnotsupported") || text.includes("bad token method");
}

function encodeQuery(params) {
  const pairs = [];
  for (const [key, value] of Object.entries(params || {})) {
    for (const item of Array.isArray(value) ? value : [value]) {
      if (item === undefined || item === null || String(item) === "") continue;
      pairs.push(`${encodeURIComponent(key)}=${encodeURIComponent(String(item))}`);
    }
  }
  return pairs.join("&");
}

async function call(host, method, nsid, params, body, token, proxy) {
  let url = `${serviceOf(host)}/xrpc/${nsid}`;
  const query = encodeQuery(params);
  if (query) url += `?${query}`;
  const headers = {};
  if (token) headers.Authorization = `Bearer ${token}`;
  if (proxy) headers["atproto-proxy"] = proxy;
  if (body !== undefined && body !== null) headers["Content-Type"] = "application/json";
  const res = await host.fetch(url, {
    method,
    headers,
    body: body !== undefined && body !== null ? JSON.stringify(body) : "",
  });
  if (!res.ok) throw xrpcError(nsid, res);
  if (!res.text || !res.text.trim()) return {};
  try {
    return res.json() || {};
  } catch (_) {
    throw new Error(`Bluesky ${nsid}: the response is not JSON`);
  }
}

function pdsEndpoint(didDoc) {
  const services = (didDoc && Array.isArray(didDoc.service) && didDoc.service) || [];
  const pds = services.find((s) => s && String(s.id || "").endsWith("#atproto_pds"));
  return pds && pds.serviceEndpoint ? String(pds.serviceEndpoint) : "";
}

async function saveSession(host, data, previous) {
  session = {
    did: String(data.did || (previous && previous.did) || ""),
    handle: String(data.handle || (previous && previous.handle) || ""),
    accessJwt: String(data.accessJwt || ""),
    refreshJwt: String(data.refreshJwt || ""),
    serviceEndpoint: pdsEndpoint(data.didDoc) || (previous && previous.serviceEndpoint) || "",
    identifier: identifierOf(host).toLowerCase(),
    service: serviceOf(host),
  };
  if (!session.did || !session.accessJwt) {
    session = null;
    throw new Error("Bluesky returned a session without a DID or an access token");
  }
  await host.storage.set("session", session);
}

// Opens a new session with the app password.
async function login(host) {
  let data;
  try {
    data = await call(host, "POST", "com.atproto.server.createSession", null, {
      identifier: identifierOf(host),
      password: configText(host, "app_password"),
    });
  } catch (err) {
    if (err && err.xrpc && err.status === 401 && !err.code) err.code = "AuthenticationRequired";
    throw err;
  }
  await saveSession(host, data, null);
}

// Renews the session after the access token `failed` was refused ("" when there is none). One
// renewal runs at a time; a call that waited and finds another access token in place uses it.
function refreshSession(host, failed) {
  if (refreshing) return refreshing;
  refreshing = (async () => {
    if (session && session.accessJwt && session.accessJwt !== failed) return;
    if (!session || !session.refreshJwt) {
      await login(host);
      return;
    }
    let data;
    try {
      data = await call(host, "POST", "com.atproto.server.refreshSession", null, null, session.refreshJwt);
    } catch (err) {
      // A refresh token that expired or was revoked: log in again. Anything else (a server
      // fault, a rate limit, the network) is retried as a refresh by the next call, because
      // logins are limited far more tightly.
      if (isExpired(err) || isUnauthorized(err)) {
        await login(host);
        return;
      }
      throw err;
    }
    await saveSession(host, data, session);
  })().finally(() => {
    refreshing = null;
  });
  return refreshing;
}

// Makes sure there is a session: the saved one of the same account, else a new login.
async function connect(host) {
  const identifier = identifierOf(host).toLowerCase();
  const service = serviceOf(host);
  if (session && (session.identifier !== identifier || session.service !== service)) session = null;
  if (!session) {
    const saved = await host.storage.get("session");
    const same =
      saved &&
      saved.refreshJwt &&
      saved.service === service &&
      (String(saved.did || "").toLowerCase() === identifier ||
        String(saved.handle || "").toLowerCase() === identifier ||
        saved.identifier === identifier);
    if (same) session = { ...saved, identifier, service };
  }
  if (!session || !session.accessJwt) await refreshSession(host, "");
}

// Calls a method with the session, renewing it once when it expired.
async function xrpc(host, method, nsid, params, body, proxy) {
  await connect(host);
  for (let attempt = 0; ; attempt++) {
    const token = session ? session.accessJwt : "";
    try {
      return await call(host, method, nsid, params, body, token, proxy);
    } catch (err) {
      if (attempt === 0 && (isExpired(err) || (isUnauthorized(err) && token))) {
        await refreshSession(host, token);
        continue;
      }
      if (attempt < 2 && err && err.xrpc && err.status === 429) {
        await host.sleep(Math.min(Math.max(err.retryAfterMs || 0, 1000), MAX_RETRY_WAIT_MS));
        continue;
      }
      throw err;
    }
  }
}

function chat(host, method, nsid, params, body) {
  return xrpc(host, method, `chat.bsky.convo.${nsid}`, params, body, CHAT_PROXY);
}

// ---------------------------------------------------------------------------------------------
// Status
// ---------------------------------------------------------------------------------------------

function account() {
  return session && session.handle ? `@${session.handle}` : "";
}

function statusRank(state) {
  switch (state) {
    case STATUS_REAUTH:
      return 3;
    case STATUS_DISCONNECTED:
      return 2;
    case STATUS_CONNECTING:
      return 1;
    default:
      return 0;
  }
}

// The status of the whole account (the login), replacing what the poll modes saw.
function setAccountStatus(host, state, detail) {
  modeStatus = {};
  host.setStatus({ state, account: account(), detail: detail || "" });
}

// What one poll mode last saw. The account's status is the worst of its modes, so a mode that
// works does not hide one that fails.
function setModeStatus(host, mode, state, detail) {
  modeStatus[mode] = { state, detail: detail || "" };
  let worst = modeStatus[mode];
  for (const other of Object.values(modeStatus)) {
    if (statusRank(other.state) > statusRank(worst.state)) worst = other;
  }
  host.setStatus({ state: worst.state, account: account(), detail: worst.detail });
}

function noteError(host, mode, err) {
  if (!err) {
    setModeStatus(host, mode, STATUS_ONLINE, "");
  } else if (isUnauthorized(err)) {
    setModeStatus(host, mode, STATUS_REAUTH, String(err.message || err));
  } else if (isMissingScope(err)) {
    setModeStatus(host, mode, STATUS_DISCONNECTED, DM_ACCESS_HINT);
  } else {
    setModeStatus(host, mode, STATUS_DISCONNECTED, String(err.message || err));
  }
}

// ---------------------------------------------------------------------------------------------
// Handles and user lists
// ---------------------------------------------------------------------------------------------

async function resolveHandle(host, handle) {
  const key = cleanHandle(handle);
  if (!key) return "";
  if (handleCache.has(key)) return handleCache.get(key);
  let did = "";
  try {
    const out = await xrpc(host, "GET", "com.atproto.identity.resolveHandle", { handle: key });
    did = String(out.did || "");
  } catch (err) {
    if (!err || !err.xrpc || err.status !== 400) throw err;
    // 400: there is no such handle.
  }
  handleCache.set(key, did);
  return did;
}

// A configured list of handles and DIDs. `restricted` says the list was set at all: a list whose
// handles could not be resolved still admits nobody else.
async function resolveUsers(host, key, saved) {
  const list = { restricted: false, dids: new Set(), handles: new Set() };
  for (const raw of configText(host, key).split(/[\s,]+/)) {
    const entry = raw.trim().replace(/^@/, "");
    if (!entry) continue;
    list.restricted = true;
    if (isDid(entry)) {
      list.dids.add(peerId(didFromPeer(entry)));
      continue;
    }
    const handle = entry.toLowerCase();
    list.handles.add(handle);
    let did = "";
    try {
      did = await resolveHandle(host, handle);
    } catch (err) {
      console.warn(`bluesky: handle ${handle} could not be resolved:`, String((err && err.message) || err));
      handleCache.delete(handle);
      // The DID it had the last time it resolved.
      did = String(saved[handle] || "");
    }
    if (!did) {
      console.warn(`bluesky: handle ${handle} (${key}) does not resolve to an account`);
      continue;
    }
    saved[handle] = did;
    list.dids.add(peerId(did));
  }
  return list;
}

function listHas(list, did, handle) {
  if (list.dids.has(peerId(did))) return true;
  const clean = cleanHandle(handle);
  return clean !== "" && list.handles.has(clean);
}

async function loadLists(host) {
  const saved = (await host.storage.get("resolved_handles")) || {};
  const before = JSON.stringify(saved);
  const next = {
    owners: await resolveUsers(host, "owner_user_ids", saved),
    dmAllowed: await resolveUsers(host, "dm_allowed_user_ids", saved),
    mentionsAllowed: await resolveUsers(host, "mentions_allowed_user_ids", saved),
    mentionsBlocked: await resolveUsers(host, "mentions_blocked_user_ids", saved),
  };
  if (JSON.stringify(saved) !== before) await host.storage.set("resolved_handles", saved);
  lists = next;
  return next;
}

async function ensureLists(host) {
  return lists || loadLists(host);
}

// ---------------------------------------------------------------------------------------------
// Rich text
// ---------------------------------------------------------------------------------------------

const LINK_PATTERN = /https?:\/\/[^\s<>()\[\]"']+/g;
const MENTION_PATTERN =
  /(?:^|[\s(])(@([a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?)+))/g;

// The links and mentions in text, as facets over its UTF-8 bytes. A mention whose handle does
// not resolve stays text.
async function buildFacets(host, text) {
  const facets = [];
  const facet = (start, end, feature) => ({
    index: { byteStart: utf8Length(text.slice(0, start)), byteEnd: utf8Length(text.slice(0, end)) },
    features: [feature],
  });
  for (const match of text.matchAll(LINK_PATTERN)) {
    const start = match.index;
    let end = start + match[0].length;
    // A sentence's closing punctuation is not part of the link.
    while (end > start && ".,;:!?".includes(text[end - 1])) end--;
    if (end > start) {
      facets.push(facet(start, end, { $type: "app.bsky.richtext.facet#link", uri: text.slice(start, end) }));
    }
  }
  for (const match of text.matchAll(MENTION_PATTERN)) {
    const start = match.index + match[0].length - match[1].length;
    let did = "";
    try {
      did = await resolveHandle(host, match[2]);
    } catch (_) {
      handleCache.delete(cleanHandle(match[2]));
    }
    if (!did) continue;
    facets.push(facet(start, start + match[1].length, { $type: "app.bsky.richtext.facet#mention", did }));
  }
  return facets;
}

// ---------------------------------------------------------------------------------------------
// Direct messages
// ---------------------------------------------------------------------------------------------

function isGroupConvo(convo) {
  return Boolean(convo && convo.kind && String(convo.kind.$type || "").endsWith("#groupConvo"));
}

function isMessageView(msg) {
  return Boolean(msg) && (!msg.$type || String(msg.$type).endsWith("#messageView"));
}

function admitsDM(peerLists, other) {
  const listed = listHas(peerLists.dmAllowed, other.did, other.handle);
  if (peerLists.dmAllowed.restricted && !listed) return false;
  // An unlisted bot is not answered, so two agents never talk to each other in a loop.
  if (isBot(other) && !listed) return false;
  return true;
}

// Reads a chat list (conversations, requests) to its last page.
async function listAll(host, nsid, params, field) {
  const items = [];
  let cursor = "";
  while (true) {
    const out = await chat(host, "GET", nsid, { ...params, limit: PAGE_SIZE, cursor });
    const page = Array.isArray(out[field]) ? out[field] : [];
    items.push(...page);
    const next = String(out.cursor || "");
    if (page.length === 0 || !next || next === cursor) return items;
    cursor = next;
  }
}

// The conversation's messages that may still be owed, oldest first. The service lists them newest
// first, a page at a time: pages are read back to the message that was delivered last (seenRev),
// or to the first one too old to be answered, so a backlog longer than a page loses nothing.
async function pendingMessages(host, convoId, seenRev, startedAt) {
  const messages = [];
  let cursor = "";
  while (true) {
    const out = await chat(host, "GET", "getMessages", { convoId, limit: PAGE_SIZE, cursor });
    const page = (Array.isArray(out.messages) ? out.messages : []).filter(Boolean);
    messages.push(...page);
    const reached = page.some((msg) => {
      const rev = String(msg.rev || "");
      if (seenRev && rev && rev <= seenRev) return true;
      const sentMs = parseTime(msg.sentAt);
      return sentMs > 0 && startedAt - sentMs > REPLAY_WINDOW_MS;
    });
    const next = String(out.cursor || "");
    if (reached || page.length === 0 || !next || next === cursor) break;
    cursor = next;
  }
  return messages
    .filter(isMessageView)
    .sort((a, b) => (String(a.rev || "") < String(b.rev || "") ? -1 : String(a.rev || "") > String(b.rev || "") ? 1 : 0));
}

// Delivers the conversation's new messages, oldest first, and marks it read up to the last one
// that is dealt with. A message the runtime does not take ends the round for this conversation:
// neither the seen mark nor the read position moves past it, so the next poll starts from it,
// however often it fails. It answers that failure, or null.
async function deliverConvo(host, peerLists, convo, other, startedAt) {
  const seen = (await host.storage.get("dm_seen")) || {};
  const seenRev = String(seen[convo.id] || "");
  const messages = await pendingMessages(host, convo.id, seenRev, startedAt);
  const peer = peerId(other.did);
  const handle = cleanHandle(other.handle);
  let last = "";
  let failed = null;

  for (const msg of messages) {
    if (!msg.id || !msg.sender || msg.sender.did !== other.did) continue;
    const rev = String(msg.rev || "");
    if (seenRev && rev && rev <= seenRev) {
      last = msg.id;
      continue;
    }
    const sentMs = parseTime(msg.sentAt);
    const text = String(msg.text || "");
    if (!(sentMs && startedAt - sentMs > REPLAY_WINDOW_MS)) {
      try {
        await host.deliver({
          mode: "chat",
          chatType: "dm",
          chatId: peer,
          messageId: String(msg.id),
          replyTo: msg.replyTo && msg.replyTo.messageId ? String(msg.replyTo.messageId) : "",
          senderId: peer,
          senderUsername: handle,
          senderName: String(other.displayName || other.handle || other.did),
          senderIsBot: isBot(other),
          senderIsOwner: listHas(peerLists.owners, other.did, other.handle),
          text,
          sentAt: sentMs ? new Date(sentMs).toISOString() : "",
          unsupported: text.trim() === "",
        });
      } catch (err) {
        console.warn(`bluesky: message ${msg.id} was not delivered and is tried again:`, String((err && err.message) || err));
        failed = err || new Error(`Bluesky message ${msg.id} was not delivered`);
        break;
      }
    }
    last = msg.id;
    if (rev) {
      seen[convo.id] = rev;
      await host.storage.set("dm_seen", seen);
    }
  }

  if (last) {
    try {
      await chat(host, "POST", "updateRead", null, { convoId: convo.id, messageId: last });
    } catch (err) {
      console.warn(`bluesky: conversation ${convo.id} could not be marked read:`, String((err && err.message) || err));
    }
  }
  return failed;
}

// Polls unread conversations and requests, delivering each message from the other member that
// is new, then marks the conversation read. A message that could not be delivered holds back its
// own conversation only; the poll fails with it once the others are served.
async function pollDMs(host, startedAt) {
  const peerLists = await ensureLists(host);
  const convos = await listAll(host, "listConvos", { kind: "direct", readState: "unread" }, "convos");
  const requests = await listAll(host, "listConvoRequests", {}, "requests");
  const all = convos.concat(
    requests.filter((item) => item && item.id && (!item.$type || String(item.$type).endsWith("#convoView")))
  );
  const known = (await host.storage.get("dm_convos")) || {};
  let knownChanged = false;
  let failed = null;

  for (const convo of all) {
    if (!convo || !convo.id || isGroupConvo(convo)) continue;
    const other = (Array.isArray(convo.members) ? convo.members : []).find((m) => m && m.did && m.did !== session.did);
    if (!other) continue;
    const peer = peerId(other.did);
    if (known[peer] !== convo.id) {
      known[peer] = convo.id;
      knownChanged = true;
    }
    if (!admitsDM(peerLists, other)) continue;
    if (convo.status === "request") {
      try {
        await chat(host, "POST", "acceptConvo", null, { convoId: convo.id });
      } catch (err) {
        console.warn(`bluesky: conversation request ${convo.id} could not be accepted:`, String((err && err.message) || err));
        continue;
      }
    } else if (!Number(convo.unreadCount || 0)) {
      continue;
    }
    if (knownChanged) {
      await host.storage.set("dm_convos", known);
      knownChanged = false;
    }
    failed = (await deliverConvo(host, peerLists, convo, other, startedAt)) || failed;
  }
  if (knownChanged) await host.storage.set("dm_convos", known);
  if (failed) throw failed;
}

function targetDid(raw) {
  let value = String(raw || "").trim();
  const colon = value.indexOf(":");
  if (colon > 0 && !value.startsWith("did:")) value = value.slice(colon + 1).trim();
  return value.replace(/^@/, "");
}

// The DID a chat id, contact id or handle names.
async function resolveTarget(host, raw) {
  const value = targetDid(raw);
  if (!value) throw new Error("Bluesky target is required");
  if (isDid(value)) return didFromPeer(value);
  const did = await resolveHandle(host, value);
  if (!did) throw new Error(`Bluesky handle ${value} does not resolve to an account`);
  return did;
}

// The conversation with a user, opened when there is none yet.
async function convoFor(host, did) {
  const peer = peerId(did);
  const known = (await host.storage.get("dm_convos")) || {};
  if (known[peer]) return String(known[peer]);
  let out;
  try {
    out = await chat(host, "GET", "getConvoForMembers", { members: [did] });
  } catch (err) {
    throw new Error(`open Bluesky conversation with ${did}: ${String((err && err.message) || err)}`);
  }
  const id = out && out.convo && out.convo.id ? String(out.convo.id) : "";
  if (!id) throw new Error(`open Bluesky conversation with ${did}: no conversation was returned`);
  const latest = (await host.storage.get("dm_convos")) || {};
  latest[peer] = id;
  await host.storage.set("dm_convos", latest);
  return id;
}

async function sendMessage(host, convoId, text, replyTo) {
  const message = { text };
  const facets = await buildFacets(host, text);
  if (facets.length > 0) message.facets = facets;
  if (replyTo) {
    try {
      return await chat(host, "POST", "sendMessage", null, {
        convoId,
        message: { ...message, replyTo: { messageId: replyTo } },
      });
    } catch (err) {
      if (isUnauthorized(err) || isMissingScope(err) || (err && err.status === 429)) throw err;
      // A quote of a message that is gone: send it plainly.
    }
  }
  return chat(host, "POST", "sendMessage", null, { convoId, message });
}

async function sendDM(host, did, text, replyTo) {
  const parts = splitText(text, MAX_MESSAGE_GRAPHEMES);
  if (parts.length === 0) return "";
  let convoId = await convoFor(host, did);
  let firstId = "";
  for (let i = 0; i < parts.length; i++) {
    let sent;
    try {
      sent = await sendMessage(host, convoId, parts[i], i === 0 ? replyTo : "");
    } catch (err) {
      if (isUnauthorized(err)) setModeStatus(host, "dm", STATUS_REAUTH, String(err.message || err));
      throw err;
    }
    if (!firstId && sent && sent.id) firstId = String(sent.id);
  }
  return firstId;
}

// ---------------------------------------------------------------------------------------------
// Posts
// ---------------------------------------------------------------------------------------------

function parseAtUri(uri) {
  const match = /^at:\/\/([^/]+)\/([^/]+)\/([^/?#]+)$/.exec(String(uri || "").trim());
  return match ? { repo: match[1], collection: match[2], rkey: match[3] } : null;
}

// The chat a thread's posts belong to: its root post, written without colons or slashes.
function threadChatId(rootUri) {
  const parsed = parseAtUri(rootUri);
  if (!parsed) return `thread.${String(rootUri).replace(/[^A-Za-z0-9._-]+/g, "_")}`;
  return `thread.${peerId(parsed.repo)}.${parsed.rkey}`;
}

function embeddedImages(embed) {
  if (!embed) return [];
  if (Array.isArray(embed.images) && embed.images.length > 0) return embed.images;
  if (embed.media && Array.isArray(embed.media.images)) return embed.media.images;
  return [];
}

async function rememberRef(host, uri, ref) {
  postRefs.set(uri, ref);
  const saved = (await host.storage.get("post_refs")) || {};
  delete saved[uri];
  saved[uri] = ref;
  const keys = Object.keys(saved);
  for (const key of keys.slice(0, Math.max(0, keys.length - POST_REFS_KEPT))) delete saved[key];
  await host.storage.set("post_refs", saved);
}

// A post's address as an at:// URI: given as one, or as its bsky.app link.
async function postUri(host, raw) {
  const value = String(raw || "").trim();
  if (parseAtUri(value)) return value;
  const link = /^https?:\/\/[^/]+\/profile\/([^/]+)\/post\/([^/?#]+)/.exec(value);
  if (!link) throw new Error(`"${value}" is not a Bluesky post: give its at:// URI or its bsky.app link`);
  let repo = decodeURIComponent(link[1]);
  if (!isDid(repo)) {
    const did = await resolveHandle(host, repo);
    if (!did) throw new Error(`Bluesky handle ${repo} does not resolve to an account`);
    repo = did;
  }
  return `at://${repo}/app.bsky.feed.post/${link[2]}`;
}

async function getThread(host, uri, parents) {
  const out = await xrpc(host, "GET", "app.bsky.feed.getPostThread", {
    uri,
    depth: 0,
    parentHeight: Math.min(Math.max(parents, 0), 1000),
  });
  // The post first, then its parents, nearest first. A deleted or blocked post ends the chain.
  const chain = [];
  let node = out.thread;
  while (node && node.post && String(node.$type || "").endsWith("#threadViewPost")) {
    chain.push(node.post);
    node = node.parent;
  }
  if (chain.length === 0) throw new Error(`Bluesky post ${uri} is not available`);
  return chain;
}

// What a reply to a post needs: the post and its thread's root, each with its CID.
async function refFor(host, raw) {
  const uri = await postUri(host, raw);
  if (postRefs.has(uri)) return postRefs.get(uri);
  const saved = (await host.storage.get("post_refs")) || {};
  if (saved[uri] && saved[uri].post && saved[uri].root) {
    postRefs.set(uri, saved[uri]);
    return saved[uri];
  }
  const post = (await getThread(host, uri, 0))[0];
  const self = { uri: String(post.uri), cid: String(post.cid) };
  const reply = post.record && post.record.reply;
  const root = reply && reply.root && reply.root.uri ? { uri: String(reply.root.uri), cid: String(reply.root.cid) } : self;
  const ref = { post: self, root };
  postRefs.set(uri, ref);
  return ref;
}

async function createRecord(host, text, reply, embed) {
  await connect(host);
  const record = { $type: "app.bsky.feed.post", text, createdAt: new Date().toISOString() };
  const facets = await buildFacets(host, text);
  if (facets.length > 0) record.facets = facets;
  if (reply) record.reply = reply;
  if (embed) record.embed = embed;
  const out = await xrpc(host, "POST", "com.atproto.repo.createRecord", null, {
    repo: session.did,
    collection: "app.bsky.feed.post",
    record,
  });
  if (!out.uri || !out.cid) throw new Error("Bluesky created a post without saying where it is");
  return { uri: String(out.uri), cid: String(out.cid) };
}

function maxPosts(host) {
  return Math.floor(configNumber(host, "max_reply_posts", 3, 1, 10));
}

function stripLeadingSelfMentions(text, handle) {
  const value = String(text || "").trim();
  if (!handle) return value;
  const escaped = handle.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return value.replace(new RegExp(`^(?:@${escaped}\\s+)+`, "i"), "").trim();
}

async function threadContext(host, uri, depth) {
  if (depth <= 0) return [];
  try {
    const chain = await getThread(host, uri, depth);
    return chain
      .slice(1, depth + 1)
      .reverse()
      .map((post) => {
        const author = post.author || {};
        const name = cleanHandle(author.handle) ? `@${cleanHandle(author.handle)}` : String(author.did || "user");
        return `${name}: ${String((post.record && post.record.text) || "")}`;
      });
  } catch (err) {
    console.warn(`bluesky: the thread above ${uri} could not be read:`, String((err && err.message) || err));
    return [];
  }
}

function notificationTime(n) {
  return parseTime(n.record && n.record.createdAt) || parseTime(n.indexedAt);
}

function admitsMention(peerLists, author) {
  if (!author.did || author.did === session.did) return false;
  if (listHas(peerLists.mentionsBlocked, author.did, author.handle)) return false;
  const listed = listHas(peerLists.mentionsAllowed, author.did, author.handle);
  if (peerLists.mentionsAllowed.restricted && !listed) return false;
  // An unlisted bot is not answered, so two agents never answer each other in public.
  if (isBot(author) && !listed) return false;
  return true;
}

function withoutMentions(text) {
  return String(text || "")
    .split(/\s+/)
    .filter((word) => word && !word.startsWith("@"))
    .join(" ");
}

// "stop" or "start" when that is all a post says besides its mentions: the author asks not to be
// answered any more, or to be answered again.
function optOutCommand(text) {
  const word = withoutMentions(text)
    .replace(/^[.!。！]+|[.!。！]+$/g, "")
    .toLowerCase();
  if (["stop", "unsubscribe", "停止", "やめて"].includes(word)) return "stop";
  if (["start", "subscribe"].includes(word)) return "start";
  return "";
}

// The account's mentions, replies and quotes that may still be owed. The service lists them
// newest first, a page at a time: pages are read back to the first notification that is read
// (updateSeen is only ever sent for what was dealt with) or too old to be answered, so a backlog
// longer than a page loses nothing.
async function pendingNotifications(host, startedAt) {
  const notifications = [];
  let cursor = "";
  while (true) {
    const out = await xrpc(host, "GET", "app.bsky.notification.listNotifications", {
      limit: PAGE_SIZE,
      reasons: ["mention", "reply", "quote"],
      cursor,
    });
    const page = (Array.isArray(out.notifications) ? out.notifications : []).filter(Boolean);
    notifications.push(...page);
    const reached = page.some((n) => {
      const indexed = parseTime(n.indexedAt);
      return n.isRead || (indexed > 0 && startedAt - indexed > REPLAY_WINDOW_MS);
    });
    const next = String(out.cursor || "");
    if (reached || page.length === 0 || !next || next === cursor) return notifications;
    cursor = next;
  }
}

// Polls the account's mentions, replies and quotes, delivering each new one, oldest first. A
// mention the runtime does not take is not marked seen, however often it fails: it holds back
// the rest of its own thread, and the service is told that notifications were seen only up to
// the one before it.
async function pollMentions(host, startedAt) {
  const peerLists = await ensureLists(host);
  const notifications = await pendingNotifications(host, startedAt);
  let seen = (await host.storage.get("mentions_seen")) || [];
  if (!Array.isArray(seen)) seen = [];
  const seenSet = new Set(seen);
  const markSeen = async (uri) => {
    if (seenSet.has(uri)) return;
    seenSet.add(uri);
    seen.push(uri);
    if (seen.length > SEEN_MENTIONS_KEPT) seen = seen.slice(seen.length - SEEN_MENTIONS_KEPT);
    await host.storage.set("mentions_seen", seen);
  };

  const fresh = [];
  for (const n of notifications) {
    if (n.isRead || !n.uri || seenSet.has(n.uri)) continue;
    if (startedAt - notificationTime(n) > REPLAY_WINDOW_MS) continue;
    fresh.push(n);
  }
  // Oldest first, so a thread's posts are answered in order.
  fresh.sort((a, b) => notificationTime(a) - notificationTime(b));

  const depth = Math.floor(configNumber(host, "thread_context_depth", 6, 0, 20));
  let failed = null;
  // The notifications that stay owed, and the threads they hold back.
  const owed = [];
  const heldThreads = new Set();
  for (const n of fresh) {
    const record = n.record;
    const author = n.author || {};
    if (!record || typeof record.text !== "string" || !n.cid || !admitsMention(peerLists, author)) {
      await markSeen(n.uri);
      continue;
    }
    // "stop" and "start" are never answered; who said "stop" is not answered until they say "start".
    const who = peerId(author.did);
    const command = optOutCommand(record.text);
    if (command) {
      const optedOut = (await host.storage.get("opted_out_users")) || {};
      if (command === "stop") optedOut[who] = true;
      else delete optedOut[who];
      await host.storage.set("opted_out_users", optedOut);
      await markSeen(n.uri);
      continue;
    }
    const hasImages = embeddedImages(record.embed).length > 0;
    if (((await host.storage.get("opted_out_users")) || {})[who] || (withoutMentions(record.text) === "" && !hasImages)) {
      await markSeen(n.uri);
      continue;
    }
    const self = { uri: String(n.uri), cid: String(n.cid) };
    const root =
      record.reply && record.reply.root && record.reply.root.uri
        ? { uri: String(record.reply.root.uri), cid: String(record.reply.root.cid || "") }
        : self;
    const chatId = threadChatId(root.uri);
    if (heldThreads.has(chatId)) {
      owed.push(n);
      continue;
    }
    await rememberRef(host, self.uri, { post: self, root });

    const media = [];
    if (hasImages) {
      media.push({ id: self.uri, kind: "image", name: "bluesky_image.jpg", meta: { uri: self.uri } });
    }
    const sentMs = notificationTime(n);
    try {
      await host.deliver({
        mode: "mention",
        chatType: "group",
        chatId,
        messageId: self.uri,
        senderId: who,
        senderUsername: cleanHandle(author.handle),
        senderName: String(author.displayName || author.handle || author.did),
        senderIsBot: isBot(author),
        mentionedSelf: n.reason === "mention",
        repliedToSelf: n.reason === "reply",
        text: stripLeadingSelfMentions(record.text, session.handle) || record.text,
        threadContext: await threadContext(host, self.uri, depth),
        sentAt: sentMs ? new Date(sentMs).toISOString() : "",
        media,
      });
    } catch (err) {
      console.warn(`bluesky: mention ${self.uri} was not delivered and is tried again:`, String((err && err.message) || err));
      failed = failed || err || new Error(`Bluesky mention ${self.uri} was not delivered`);
      owed.push(n);
      heldThreads.add(chatId);
      continue;
    }
    await markSeen(self.uri);
  }

  // The service marks as read everything up to the time it is given, so that time stays before
  // every notification that is still owed.
  let before = Infinity;
  for (const n of owed) before = Math.min(before, parseTime(n.indexedAt));
  let newest = null;
  for (const n of notifications) {
    const indexed = parseTime(n.indexedAt);
    if (indexed > 0 && indexed < before && (!newest || indexed > parseTime(newest.indexedAt))) newest = n;
  }
  if (newest && !newest.isRead) {
    try {
      await xrpc(host, "POST", "app.bsky.notification.updateSeen", null, { seenAt: String(newest.indexedAt) });
    } catch (err) {
      console.warn("bluesky: notifications could not be marked seen:", String((err && err.message) || err));
    }
  }
  if (failed) throw failed;
}

function postLink(uri) {
  const parsed = parseAtUri(uri);
  if (!parsed) return "";
  const who = session && session.handle && cleanHandle(session.handle) ? session.handle : parsed.repo;
  return `https://bsky.app/profile/${who}/post/${parsed.rkey}`;
}

// ---------------------------------------------------------------------------------------------
// The channel
// ---------------------------------------------------------------------------------------------

export default {
  async run(host) {
    lists = null;
    host.setStatus({ state: STATUS_CONNECTING });
    if (!identifierOf(host) || !configText(host, "app_password")) {
      host.setStatus({
        state: STATUS_NOT_CONFIGURED,
        detail: "Set the account's handle and an app password with direct-message access.",
      });
      return { retryAfterMs: MAX_BACKOFF_MS };
    }
    if (!/^https?:\/\/[^/\s]+/i.test(serviceOf(host))) {
      host.setStatus({ state: STATUS_NOT_CONFIGURED, detail: `The service URL "${serviceOf(host)}" is not an http(s) address.` });
      return { retryAfterMs: MAX_BACKOFF_MS };
    }

    try {
      await connect(host);
    } catch (err) {
      if (isUnauthorized(err)) {
        setAccountStatus(host, STATUS_REAUTH, "The identifier or app password was refused.");
        return { retryAfterMs: REAUTH_PAUSE_MS };
      }
      setAccountStatus(host, STATUS_DISCONNECTED, String((err && err.message) || err));
      throw err;
    }
    setAccountStatus(host, STATUS_ONLINE, "");
    await loadLists(host);

    const startedAt = Date.now();
    const modes = [];
    const addMode = (name, enabled, seconds, poll) => {
      if (!enabled) return;
      const intervalMs = Math.max(0.05, seconds) * 1000;
      modes.push({ name, poll, intervalMs, backoffMs: intervalMs, nextAt: 0 });
    };
    addMode("dm", host.config.dm_enabled !== false, configNumber(host, "dm_poll_interval_sec", 10), pollDMs);
    addMode("mentions", host.config.mentions_enabled !== false, configNumber(host, "mentions_poll_interval_sec", 30), pollMentions);

    while (true) {
      for (const mode of modes) {
        if (Date.now() < mode.nextAt) continue;
        try {
          await mode.poll(host, startedAt);
          noteError(host, mode.name, null);
          mode.backoffMs = mode.intervalMs;
          mode.nextAt = Date.now() + mode.intervalMs;
        } catch (err) {
          noteError(host, mode.name, err);
          if (isUnauthorized(err)) return { retryAfterMs: REAUTH_PAUSE_MS };
          console.warn(
            `bluesky: ${mode.name} poll failed, next try in ${Math.round(mode.backoffMs / 1000)}s:`,
            String((err && err.message) || err)
          );
          mode.nextAt = Date.now() + mode.backoffMs;
          mode.backoffMs = Math.min(mode.backoffMs * 2, MAX_BACKOFF_MS);
        }
      }
      // With both modes off the channel still sends: proactive messages and posts.
      const wakeAt = modes.length > 0 ? Math.min(...modes.map((mode) => mode.nextAt)) : Date.now() + 30_000;
      await host.sleep(Math.max(50, wakeAt - Date.now()));
    }
  },

  async sendText(host, req) {
    const did = await resolveTarget(host, req.chatId);
    const messageId = await sendDM(host, did, String(req.text || ""), String(req.replyTo || ""));
    return { messageId };
  },

  async sendProactive(host, req) {
    if (!String(req.text || "").trim()) {
      throw new Error("Bluesky direct messages carry text only");
    }
    const did = await resolveTarget(host, req.peerId || req.target);
    await sendDM(host, did, String(req.text), "");
  },

  async notifyTargets(host) {
    await connect(host);
    return Array.from((await ensureLists(host)).owners.dids);
  },

  async fetchMedia(host, item) {
    const uri = String((item && item.meta && item.meta.uri) || (item && item.id) || "");
    const post = (await getThread(host, uri, 0))[0];
    const images = embeddedImages(post.embed);
    const url = images.length > 0 ? String(images[0].fullsize || "") : "";
    const address = /^https:\/\/([^/:?#]+)(?::\d+)?(?:[/?#]|$)/i.exec(url);
    if (!address) throw new Error("the post has no image to download over https");
    if (!IMAGE_HOSTS.includes(address[1].toLowerCase())) {
      throw new Error(`Bluesky image host ${address[1]} is not allowed`);
    }
    return host.downloadToCache(url, { fileName: (item && item.name) || "bluesky_image.jpg", maxBytes: MAX_IMAGE_BYTES });
  },

  // Posts the answer as a chain: the first part under the mention, each next under the previous.
  async replyMention(host, req) {
    const parts = splitPosts(req.text, MAX_POST_GRAPHEMES, maxPosts(host));
    if (parts.length === 0) return { postIds: [] };
    const ref = await refFor(host, req.replyTo);
    const postIds = [];
    let parent = ref.post;
    for (const part of parts) {
      try {
        parent = await createRecord(host, part, { root: ref.root, parent });
      } catch (err) {
        noteError(host, "mentions", err);
        throw err;
      }
      postIds.push(parent.uri);
    }
    return { postIds };
  },

  async createPost(host, req) {
    if (host.config.posts_enabled === false) {
      throw new Error("Bluesky proactive public posting is disabled (posts_enabled=false)");
    }
    const limit = maxPosts(host);
    let parts = [];
    if (Array.isArray(req.thread) && req.thread.length > 0) {
      for (const item of req.thread) parts.push(...splitText(item, MAX_POST_GRAPHEMES));
      if (parts.length > limit) {
        throw new Error(`the thread needs ${parts.length} Bluesky posts, and max_reply_posts allows ${limit}`);
      }
    } else {
      parts = splitPosts(req.text, MAX_POST_GRAPHEMES, limit);
    }
    if (parts.length === 0) throw new Error("Bluesky post text is empty");

    let reply = null;
    if (String(req.replyToId || "").trim()) {
      const ref = await refFor(host, req.replyToId);
      reply = { root: ref.root, parent: ref.post };
    }
    let embed = null;
    if (String(req.quotePostId || "").trim()) {
      const quoted = await refFor(host, req.quotePostId);
      embed = { $type: "app.bsky.embed.record", record: quoted.post };
    }

    const postIds = [];
    for (let i = 0; i < parts.length; i++) {
      const created = await createRecord(host, parts[i], reply, i === 0 ? embed : null);
      postIds.push(created.uri);
      reply = { root: reply ? reply.root : created, parent: created };
    }
    return { channel: "bluesky", postIds, url: postLink(postIds[0]) };
  },
};
