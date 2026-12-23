const PAUSE_15M_MS = 15 * 60 * 1000;
const REPLAY_WINDOW_MS = 24 * 60 * 60 * 1000;
const MAX_DM_PAGES = 10;

let selfId = "";
let selfUsername = "";

const BASE64_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

function encodeBase64(str) {
  const bytes = [];
  for (let i = 0; i < str.length; i++) {
    let code = str.charCodeAt(i);
    if (code < 0x80) {
      bytes.push(code);
    } else if (code < 0x800) {
      bytes.push(0xc0 | (code >> 6), 0x80 | (code & 0x3f));
    } else {
      bytes.push(0xe0 | (code >> 12), 0x80 | ((code >> 6) & 0x3f), 0x80 | (code & 0x3f));
    }
  }
  let out = "";
  for (let i = 0; i < bytes.length; i += 3) {
    const b0 = bytes[i];
    const b1 = i + 1 < bytes.length ? bytes[i + 1] : 0;
    const b2 = i + 2 < bytes.length ? bytes[i + 2] : 0;
    out += BASE64_CHARS[b0 >> 2];
    out += BASE64_CHARS[((b0 & 3) << 4) | (b1 >> 4)];
    out += i + 1 < bytes.length ? BASE64_CHARS[((b1 & 15) << 2) | (b2 >> 6)] : "=";
    out += i + 2 < bytes.length ? BASE64_CHARS[b2 & 63] : "=";
  }
  return out;
}

function apiBase(host) {
  return String(host.config.base_url || "https://api.x.com").replace(/\/+$/, "");
}

function parseIdSet(raw) {
  const set = new Set();
  for (const part of String(raw || "").split(/[\s,]+/)) {
    const id = part.trim();
    if (id) set.add(id);
  }
  return set;
}

function todayKey() {
  return new Date().toISOString().slice(0, 10);
}

async function loadUsage(host) {
  const day = todayKey();
  const cur = (await host.storage.get("x_usage")) || {};
  if (cur.day !== day) {
    const fresh = { day, dmReads: 0, mentionReads: 0, posts: 0, dmsSent: 0, rateLimits: 0 };
    await host.storage.set("x_usage", fresh);
    return fresh;
  }
  return {
    day,
    dmReads: Number(cur.dmReads || 0),
    mentionReads: Number(cur.mentionReads || 0),
    posts: Number(cur.posts || 0),
    dmsSent: Number(cur.dmsSent || 0),
    rateLimits: Number(cur.rateLimits || 0),
  };
}

async function bumpUsage(host, field, delta = 1) {
  const usage = await loadUsage(host);
  usage[field] = Number(usage[field] || 0) + delta;
  await host.storage.set("x_usage", usage);
  if (selfUsername || selfId) {
    host.setStatus({
      state: "online",
      account: selfUsername ? `@${selfUsername}` : selfId,
      extra: { x_usage: usage },
    });
  }
  return usage;
}

function encodeForm(params) {
  return Object.entries(params)
    .filter(([, v]) => v !== undefined && v !== null && String(v) !== "")
    .map(([k, v]) => `${encodeURIComponent(k)}=${encodeURIComponent(String(v))}`)
    .join("&");
}

function credentialFingerprint(host) {
  const clientId = String(host.config.client_id || "").trim();
  const configRefresh = String(host.config.refresh_token || "").trim();
  if (!clientId && !configRefresh) return "";
  return host.crypto.sha256Base64URL(`${clientId}\n${configRefresh}`);
}

async function exchangeRefreshToken(host, clientId, clientSecret, refreshToken) {
  const headers = { "Content-Type": "application/x-www-form-urlencoded" };
  const form = {
    grant_type: "refresh_token",
    refresh_token: refreshToken,
    client_id: clientId,
  };
  if (clientSecret) {
    headers.Authorization = `Basic ${encodeBase64(`${clientId}:${clientSecret}`)}`;
  }

  return host.fetch(`${apiBase(host)}/2/oauth2/token`, {
    method: "POST",
    headers,
    body: encodeForm(form),
  });
}

async function refreshAccessToken(host) {
  const storedRaw = (await host.storage.get("oauth_tokens")) || {};
  const clientId = String(host.config.client_id || "").trim();
  const clientSecret = String(host.config.client_secret || "").trim();
  const configRefresh = String(host.config.refresh_token || "").trim();
  const currentFp = credentialFingerprint(host);

  const storedMatchesConfig =
    !storedRaw.configFingerprint || storedRaw.configFingerprint === currentFp;
  if (!storedMatchesConfig) {
    selfId = "";
    selfUsername = "";
  }
  const storedRefresh = storedMatchesConfig ? String(storedRaw.refreshToken || "").trim() : "";
  let refreshToken = storedRefresh || configRefresh;
  if (!refreshToken || !clientId) {
    const err = new Error("X client_id and refresh_token are required");
    err.reauth = true;
    throw err;
  }

  let res = await exchangeRefreshToken(host, clientId, clientSecret, refreshToken);

  // Legacy storage fallback: if a pre-fingerprint stored refresh token is rejected (400/401)
  // and config supplies a different refresh_token, retry once with the configured token.
  if (
    !res.ok &&
    (res.status === 400 || res.status === 401) &&
    !storedRaw.configFingerprint &&
    storedRefresh &&
    configRefresh &&
    configRefresh !== storedRefresh
  ) {
    selfId = "";
    selfUsername = "";
    refreshToken = configRefresh;
    res = await exchangeRefreshToken(host, clientId, clientSecret, refreshToken);
  }

  if (!res.ok) {
    if (res.status === 400 || res.status === 401) {
      const usage = await loadUsage(host);
      host.setStatus({
        state: "reauth_needed",
        account: selfUsername ? `@${selfUsername}` : selfId,
        detail: `OAuth token refresh rejected (${res.status})`,
        extra: { x_usage: usage },
      });
      const err = new Error(`X OAuth refresh rejected (${res.status}): ${res.text}`);
      err.pause15m = true;
      throw err;
    }
    throw new Error(`X OAuth refresh failed (${res.status}): ${res.text}`);
  }

  const data = res.json();
  const nextAccess = String(data.access_token || "").trim();
  const nextRefresh = String(data.refresh_token || refreshToken).trim();
  const expiresInSec = Math.max(60, Number(data.expires_in || 7200));
  if (!nextAccess) {
    throw new Error("X OAuth token endpoint returned empty access_token");
  }
  const nextState = {
    accessToken: nextAccess,
    refreshToken: nextRefresh,
    expiresAt: Date.now() + expiresInSec * 1000,
    configFingerprint: currentFp,
  };
  await host.storage.set("oauth_tokens", nextState);
  return nextAccess;
}

async function getAccessToken(host, forceRefresh = false) {
  if (!forceRefresh) {
    const stored = await host.storage.get("oauth_tokens");
    const currentFp = credentialFingerprint(host);
    const storedMatchesConfig =
      !stored || !stored.configFingerprint || stored.configFingerprint === currentFp;
    if (
      storedMatchesConfig &&
      stored &&
      stored.accessToken &&
      Number(stored.expiresAt || 0) > Date.now() + 60_000
    ) {
      return String(stored.accessToken);
    }
  }
  return refreshAccessToken(host);
}

async function xRequest(host, method, pathWithQuery, body, retriedAuth = false) {
  const token = await getAccessToken(host, false);
  const headers = {
    Authorization: `Bearer ${token}`,
    ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
  };
  const res = await host.fetch(`${apiBase(host)}${pathWithQuery}`, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : "",
  });

  if (res.status === 401 && !retriedAuth) {
    await getAccessToken(host, true);
    return xRequest(host, method, pathWithQuery, body, true);
  }

  if (res.status === 402) {
    const usage = await loadUsage(host);
    host.setStatus({
      state: "out_of_credits",
      account: selfUsername ? `@${selfUsername}` : selfId,
      detail: "X API credits depleted (HTTP 402)",
      extra: { x_usage: usage },
    });
    const err = new Error(`X API out of credits (402): ${res.text}`);
    err.pause15m = true;
    throw err;
  }

  if (res.status === 429) {
    await bumpUsage(host, "rateLimits", 1);
    const resetEpoch = Number((res.headers && res.headers["x-rate-limit-reset"]) || 0);
    let waitMs = 5000;
    if (resetEpoch > 0) {
      waitMs = Math.max(1000, Math.min(60_000, resetEpoch * 1000 - Date.now()));
    }
    const err = new Error(`X API rate limited (429) on ${pathWithQuery}`);
    err.retryAfterMs = waitMs;
    throw err;
  }

  if (!res.ok) {
    throw new Error(`X ${method} ${pathWithQuery} failed (${res.status}): ${res.text}`);
  }
  if (!res.text || res.status === 204) return {};
  return res.json();
}

async function ensureSelf(host) {
  if (selfId) return;
  const resp = await xRequest(host, "GET", "/2/users/me?user.fields=username,name");
  const me = resp && resp.data;
  if (!me || !me.id) throw new Error("X /2/users/me returned no user id");
  selfId = String(me.id);
  selfUsername = me.username ? String(me.username) : "";
  const usage = await loadUsage(host);
  host.setStatus({
    state: "online",
    account: selfUsername ? `@${selfUsername}` : selfId,
    extra: { x_usage: usage },
  });
}

function compareSnowflakes(a, b) {
  const sa = String(a || "").trim();
  const sb = String(b || "").trim();
  if (/^\d+$/.test(sa) && /^\d+$/.test(sb)) {
    if (sa.length !== sb.length) return sa.length < sb.length ? -1 : 1;
    return sa < sb ? -1 : sa > sb ? 1 : 0;
  }
  return sa < sb ? -1 : sa > sb ? 1 : 0;
}

async function recordMessagedUser(host, userId) {
  const map = (await host.storage.get("messaged_users")) || {};
  if (!map[userId]) {
    map[userId] = true;
    await host.storage.set("messaged_users", map);
  }
}

async function hasUserMessagedFirst(host, userId) {
  const map = (await host.storage.get("messaged_users")) || {};
  return Boolean(map[userId]);
}

function buildLookupMaps(includes) {
  const users = new Map();
  const media = new Map();
  if (includes && Array.isArray(includes.users)) {
    for (const u of includes.users) {
      if (u && u.id) users.set(String(u.id), u);
    }
  }
  if (includes && Array.isArray(includes.media)) {
    for (const m of includes.media) {
      if (m && m.media_key) media.set(String(m.media_key), m);
    }
  }
  return { users, media };
}

function extractPhotos(attachments, mediaMap) {
  const keys = (attachments && Array.isArray(attachments.media_keys) && attachments.media_keys) || [];
  const items = [];
  for (const key of keys) {
    const m = mediaMap.get(String(key));
    if (!m) continue;
    const url = m.url || m.preview_image_url;
    if (m.type === "photo" && url) {
      items.push({
        id: String(key),
        url: String(url),
        kind: "image",
        name: `${key}.jpg`,
        mimeType: "image/jpeg",
      });
    }
  }
  return items;
}

async function pollDMs(host) {
  await ensureSelf(host);
  const cursor = String((await host.storage.get("dm_cursor")) || "");
  const allowedUsers = parseIdSet(host.config.dm_allowed_user_ids);
  const cutoffMs = Date.now() - REPLAY_WINDOW_MS;

  const collected = [];
  let paginationToken = "";
  let stopPaging = false;

  for (let page = 0; page < MAX_DM_PAGES && !stopPaging; page++) {
    let url =
      "/2/dm_events?event_types=MessageCreate" +
      "&dm_event.fields=id,text,sender_id,dm_conversation_id,created_at,attachments" +
      "&expansions=attachments.media_keys,sender_id" +
      "&media.fields=url,preview_image_url,type" +
      "&user.fields=username,name";
    if (paginationToken) {
      url += `&pagination_token=${encodeURIComponent(paginationToken)}`;
    }

    const resp = await xRequest(host, "GET", url);
    await bumpUsage(host, "dmReads", 1);
    const events = Array.isArray(resp.data) ? resp.data : [];
    const maps = buildLookupMaps(resp.includes);

    if (events.length === 0) break;
    for (const ev of events) {
      if (!ev || !ev.id) continue;
      const evId = String(ev.id);
      if (cursor && compareSnowflakes(evId, cursor) <= 0) {
        stopPaging = true;
        break;
      }
      if (ev.created_at) {
        const ts = Date.parse(ev.created_at);
        if (!Number.isNaN(ts) && ts < cutoffMs) {
          stopPaging = true;
          break;
        }
      }
      collected.push({ ev, maps });
    }
    paginationToken = (resp.meta && resp.meta.next_token) ? String(resp.meta.next_token) : "";
    if (!paginationToken) break;
  }

  if (collected.length === 0) return;
  collected.reverse();

  const failures = (await host.storage.get("dm_failures")) || {};
  let latestCursor = cursor;

  for (const { ev, maps } of collected) {
    const evId = String(ev.id);
    const senderId = String(ev.sender_id || "");
    if (!senderId || senderId === selfId) {
      if (!latestCursor || compareSnowflakes(evId, latestCursor) > 0) {
        latestCursor = evId;
        await host.storage.set("dm_cursor", latestCursor);
      }
      continue;
    }

    await recordMessagedUser(host, senderId);

    if (allowedUsers.size > 0 && !allowedUsers.has(senderId)) {
      if (!latestCursor || compareSnowflakes(evId, latestCursor) > 0) {
        latestCursor = evId;
        await host.storage.set("dm_cursor", latestCursor);
      }
      continue;
    }

    const userObj = maps.users.get(senderId);
    const senderName =
      (userObj && (userObj.username ? `@${userObj.username}` : userObj.name)) || senderId;
    const media = extractPhotos(ev.attachments, maps.media);

    try {
      await host.deliver({
        mode: "chat",
        chatId: senderId,
        chatType: "dm",
        messageId: evId,
        senderId,
        senderName: String(senderName),
        text: String(ev.text || ""),
        sentAt: ev.created_at ? String(ev.created_at) : "",
        media,
      });
      if (failures[evId]) {
        delete failures[evId];
        await host.storage.set("dm_failures", failures);
      }
      if (!latestCursor || compareSnowflakes(evId, latestCursor) > 0) {
        latestCursor = evId;
        await host.storage.set("dm_cursor", latestCursor);
      }
    } catch (err) {
      const count = Number(failures[evId] || 0) + 1;
      if (count >= 3) {
        console.warn(`skipping poison X DM ${evId} after ${count} failures:`, err.message || err);
        delete failures[evId];
        await host.storage.set("dm_failures", failures);
        if (!latestCursor || compareSnowflakes(evId, latestCursor) > 0) {
          latestCursor = evId;
          await host.storage.set("dm_cursor", latestCursor);
        }
      } else {
        failures[evId] = count;
        await host.storage.set("dm_failures", failures);
        throw err;
      }
    }
  }
}

function stripLeadingSelfMentions(text, username) {
  let out = String(text || "").trim();
  if (!username) return out;
  const escaped = username.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const re = new RegExp(`^(?:@${escaped}\\s+)+`, "i");
  return out.replace(re, "").trim();
}

async function fetchThreadContext(host, tweet, depth) {
  const maxDepth = Math.max(0, Math.min(10, Number(depth ?? 3)));
  const chain = [];
  let cur = tweet;

  for (let i = 0; i < maxDepth; i++) {
    const refs = Array.isArray(cur && cur.referenced_tweets) ? cur.referenced_tweets : [];
    const replied = refs.find((r) => r && r.type === "replied_to" && r.id);
    if (!replied) break;
    try {
      const resp = await xRequest(
        host,
        "GET",
        `/2/tweets/${encodeURIComponent(replied.id)}?tweet.fields=author_id,text,referenced_tweets&expansions=author_id&user.fields=username,name`
      );
      const parent = resp && resp.data;
      if (!parent || !parent.text) break;
      const maps = buildLookupMaps(resp.includes);
      const author = maps.users.get(String(parent.author_id || ""));
      const handle = author && author.username ? `@${author.username}` : String(parent.author_id || "user");
      chain.push(`${handle}: ${parent.text}`);
      cur = parent;
    } catch (_) {
      break;
    }
  }
  chain.reverse();
  return chain;
}

async function pollMentions(host) {
  await ensureSelf(host);
  const storedCursor = await host.storage.get("mentions_cursor");
  let url =
    `/2/users/${encodeURIComponent(selfId)}/mentions` +
    "?tweet.fields=id,text,author_id,created_at,conversation_id,referenced_tweets,attachments" +
    "&expansions=author_id,attachments.media_keys" +
    "&media.fields=url,preview_image_url,type" +
    "&user.fields=username,name";
  if (storedCursor && storedCursor !== "__seeded_empty__") {
    url += `&since_id=${encodeURIComponent(String(storedCursor))}`;
  }

  const resp = await xRequest(host, "GET", url);
  await bumpUsage(host, "mentionReads", 1);
  const tweets = Array.isArray(resp.data) ? resp.data : [];
  const maps = buildLookupMaps(resp.includes);

  // First poll seeds the cursor without replying to historical mentions!
  if (!storedCursor) {
    let newest = "__seeded_empty__";
    for (const tw of tweets) {
      if (tw && tw.id && (newest === "__seeded_empty__" || compareSnowflakes(String(tw.id), newest) > 0)) {
        newest = String(tw.id);
      }
    }
    await host.storage.set("mentions_cursor", newest);
    return;
  }

  if (tweets.length === 0) return;

  const allowedUsers = parseIdSet(host.config.mentions_allowed_user_ids);
  const blockedUsers = parseIdSet(host.config.mentions_blocked_user_ids);
  const optedOut = (await host.storage.get("opted_out_users")) || {};
  const ordered = [...tweets].sort((a, b) => compareSnowflakes(a.id, b.id));
  let latest = storedCursor === "__seeded_empty__" ? "" : String(storedCursor);

  for (const tw of ordered) {
    if (!tw || !tw.id) continue;
    const tweetId = String(tw.id);
    if (latest && compareSnowflakes(tweetId, latest) <= 0) continue;

    const advance = async () => {
      latest = tweetId;
      await host.storage.set("mentions_cursor", latest);
    };

    const authorId = String(tw.author_id || "");
    if (!authorId || authorId === selfId) {
      await advance();
      continue;
    }
    if (blockedUsers.has(authorId)) {
      await advance();
      continue;
    }
    if (allowedUsers.size > 0 && !allowedUsers.has(authorId)) {
      await advance();
      continue;
    }

    const cleaned = stripLeadingSelfMentions(tw.text || "", selfUsername);
    const cmdLower = cleaned.toLowerCase();
    if (cmdLower === "stop") {
      optedOut[authorId] = true;
      await host.storage.set("opted_out_users", optedOut);
      await advance();
      continue;
    }
    if (cmdLower === "start") {
      delete optedOut[authorId];
      await host.storage.set("opted_out_users", optedOut);
      await advance();
      continue;
    }
    if (optedOut[authorId]) {
      await advance();
      continue;
    }

    const depth = Number(host.config.thread_context_depth ?? 3);
    const threadContext = await fetchThreadContext(host, tw, depth);
    const media = extractPhotos(tw.attachments, maps.media);
    const userObj = maps.users.get(authorId);
    const senderName =
      (userObj && (userObj.username ? `@${userObj.username}` : userObj.name)) || authorId;

    await host.deliver({
      mode: "mention",
      chatId: tweetId,
      chatType: "group",
      messageId: tweetId,
      replyTo: tweetId,
      senderId: authorId,
      senderName: String(senderName),
      text: cleaned || String(tw.text || ""),
      threadContext,
      sentAt: tw.created_at ? String(tw.created_at) : "",
      media,
    });
    await advance();
  }
}

function charWeight(cp) {
  // X weighted length: ASCII / basic Latin & common BMP up to 0x10FF = 1, CJK / wide / emoji = 2.
  if (cp <= 0x10ff) return 1;
  if (cp >= 0x2000 && cp <= 0x200d) return 1;
  if (cp >= 0x2010 && cp <= 0x201f) return 1;
  if (cp >= 0x2032 && cp <= 0x2037) return 1;
  return 2;
}

function weightedLength(str) {
  let total = 0;
  for (const ch of String(str || "")) {
    total += charWeight(ch.codePointAt(0));
  }
  return total;
}

function sliceToWeightedLimit(str, maxWeight) {
  let weight = 0;
  let out = "";
  for (const ch of str) {
    const w = charWeight(ch.codePointAt(0));
    if (weight + w > maxWeight) break;
    out += ch;
    weight += w;
  }
  return out;
}

function splitPostsWeighted(rawText, maxPosts = 3, maxWeight = 280) {
  const text = String(rawText || "").trim();
  if (!text) return [];
  const limitPosts = Math.max(1, Number(maxPosts || 3));
  const chunks = [];
  let rest = text;

  while (rest.length > 0 && chunks.length < limitPosts) {
    if (weightedLength(rest) <= maxWeight) {
      chunks.push(rest);
      rest = "";
      break;
    }
    const isLastAllowed = chunks.length === limitPosts - 1;
    const budget = isLastAllowed ? maxWeight - 2 : maxWeight;
    let head = sliceToWeightedLimit(rest, budget);
    if (!isLastAllowed) {
      const nl = head.lastIndexOf("\n");
      const sp = head.lastIndexOf(" ");
      const breakAt = Math.max(nl, sp);
      if (breakAt >= Math.floor(head.length * 0.5)) {
        head = head.slice(0, breakAt);
      }
      chunks.push(head.trim());
      rest = rest.slice(head.length).trim();
    } else {
      chunks.push(`${head.trimEnd()}…`);
      rest = "";
    }
  }
  return chunks.filter(Boolean);
}

function sanitizePostText(text, allowLinks) {
  let out = String(text || "");
  if (!allowLinks) {
    out = out.replace(/https?:\/\/\S+/gi, "").replace(/[ \t]{2,}/g, " ");
  }
  return out.trim();
}

function extractTargetUserId(rawTarget) {
  const target = String(rawTarget || "").trim();
  if (!target) throw new Error("X target is required");
  const colon = target.indexOf(":");
  const id = colon > 0 ? target.slice(colon + 1).trim() : target;
  if (!id) throw new Error(`invalid X target: ${rawTarget}`);
  return id;
}

export default {
  async run(host) {
    host.setStatus({ state: "connecting" });
    try {
      await ensureSelf(host);
    } catch (err) {
      if (err && err.pause15m) {
        return { retryAfterMs: PAUSE_15M_MS };
      }
      throw err;
    }

    const dmEnabled = host.config.dm_enabled !== false;
    const mentionsEnabled = Boolean(host.config.mentions_enabled);
    const dmIntervalMs = Math.max(0.05, Number(host.config.dm_poll_interval_sec || 60)) * 1000;
    const mentionsIntervalMs = Math.max(0.05, Number(host.config.mentions_poll_interval_sec || 120)) * 1000;

    let nextDmAt = 0;
    let nextMentionsAt = 0;

    while (true) {
      const now = Date.now();
      try {
        if (dmEnabled && now >= nextDmAt) {
          await pollDMs(host);
          nextDmAt = Date.now() + dmIntervalMs;
        }
        if (mentionsEnabled && now >= nextMentionsAt) {
          await pollMentions(host);
          nextMentionsAt = Date.now() + mentionsIntervalMs;
        }
      } catch (err) {
        if (err && err.pause15m) {
          return { retryAfterMs: PAUSE_15M_MS };
        }
        if (err && err.retryAfterMs) {
          await host.sleep(err.retryAfterMs);
          continue;
        }
        throw err;
      }

      const candidates = [];
      if (dmEnabled) candidates.push(nextDmAt);
      if (mentionsEnabled) candidates.push(nextMentionsAt);
      const wakeAt = candidates.length > 0 ? Math.min(...candidates) : Date.now() + 30_000;
      const sleepMs = Math.max(50, wakeAt - Date.now());
      await host.sleep(sleepMs);
    }
  },

  async fetchMedia(host, item) {
    const token = await getAccessToken(host, false);
    return host.downloadToCache(item.url, {
      headers: { Authorization: `Bearer ${token}` },
      fileName: item.name || "x_media.jpg",
    });
  },

  async sendText(host, req) {
    const participantId = extractTargetUserId(req.chatId);
    const resp = await xRequest(
      host,
      "POST",
      `/2/dm_conversations/with/${encodeURIComponent(participantId)}/messages`,
      { text: String(req.text || "") }
    );
    await bumpUsage(host, "dmsSent", 1);
    const msgId = resp && resp.data && (resp.data.dm_event_id || resp.data.id);
    return { messageId: msgId ? String(msgId) : "" };
  },

  async sendProactive(host, req) {
    const participantId = extractTargetUserId(req.target);
    if (!(await hasUserMessagedFirst(host, participantId))) {
      throw new Error(
        `cannot send proactive X DM to user ${participantId}: recipient must message this X account first`
      );
    }
    await xRequest(
      host,
      "POST",
      `/2/dm_conversations/with/${encodeURIComponent(participantId)}/messages`,
      { text: String(req.text || "") }
    );
    await bumpUsage(host, "dmsSent", 1);
  },

  async replyMention(host, req) {
    const allowLinks = Boolean(host.config.allow_links_in_posts);
    const maxReplyPosts = Math.max(1, Number(host.config.max_reply_posts || 3));
    const maxPostsPerDay = Math.max(1, Number(host.config.max_posts_per_day || 50));

    const cleaned = sanitizePostText(req.text, allowLinks);
    if (!cleaned) return { postIds: [] };

    const chunks = splitPostsWeighted(cleaned, maxReplyPosts, 280);
    if (chunks.length === 0) return { postIds: [] };

    const usage = await loadUsage(host);
    if (usage.posts + chunks.length > maxPostsPerDay) {
      throw new Error(
        `daily X public post limit reached (${usage.posts}/${maxPostsPerDay})`
      );
    }

    const postIds = [];
    let replyToId = String(req.replyTo || req.chatId || "").trim();
    for (const chunk of chunks) {
      const payload = { text: chunk };
      if (replyToId) {
        payload.reply = { in_reply_to_tweet_id: replyToId };
      }
      const resp = await xRequest(host, "POST", "/2/tweets", payload);
      await bumpUsage(host, "posts", 1);
      const createdId = resp && resp.data && resp.data.id ? String(resp.data.id) : "";
      if (createdId) {
        postIds.push(createdId);
        replyToId = createdId;
      }
    }
    return { postIds };
  },

  async createPost(host, req) {
    if (host.config.posts_enabled === false) {
      throw new Error("X proactive public posting is disabled (posts_enabled=false)");
    }
    await ensureSelf(host);

    const allowLinks = host.config.allow_links_in_proactive_posts !== false;
    const maxThreadPosts = Math.max(1, Number(host.config.max_thread_posts || 6));
    const maxPostsPerDay = Math.max(1, Number(host.config.max_posts_per_day || 50));

    const chunks = [];
    if (Array.isArray(req.thread) && req.thread.length > 0) {
      for (const item of req.thread) {
        if (chunks.length >= maxThreadPosts) break;
        const cleanedItem = sanitizePostText(item, allowLinks);
        if (!cleanedItem) continue;
        const subChunks = splitPostsWeighted(cleanedItem, maxThreadPosts - chunks.length, 280);
        chunks.push(...subChunks);
      }
    } else {
      const cleaned = sanitizePostText(req.text, allowLinks);
      if (cleaned) {
        chunks.push(...splitPostsWeighted(cleaned, maxThreadPosts, 280));
      }
    }

    if (chunks.length === 0) {
      throw new Error("X post text is empty after sanitization");
    }

    const usage = await loadUsage(host);
    if (usage.posts + chunks.length > maxPostsPerDay) {
      throw new Error(
        `daily X public post limit reached (${usage.posts}/${maxPostsPerDay})`
      );
    }

    const postIds = [];
    let chainReplyToId = String(req.replyToId || "").trim();
    const quotePostId = String(req.quotePostId || "").trim();

    for (let i = 0; i < chunks.length; i++) {
      const payload = { text: chunks[i] };
      if (i === 0 && quotePostId) {
        payload.quote_tweet_id = quotePostId;
      }
      if (chainReplyToId) {
        payload.reply = { in_reply_to_tweet_id: chainReplyToId };
      }
      const resp = await xRequest(host, "POST", "/2/tweets", payload);
      await bumpUsage(host, "posts", 1);
      const createdId = resp && resp.data && resp.data.id ? String(resp.data.id) : "";
      if (createdId) {
        postIds.push(createdId);
        chainReplyToId = createdId;
      }
    }

    const firstId = postIds[0] || "";
    const url = firstId
      ? selfUsername
        ? `https://x.com/${selfUsername}/status/${firstId}`
        : `https://x.com/i/web/status/${firstId}`
      : "";
    return {
      channel: "x",
      postIds,
      url,
    };
  },
};
