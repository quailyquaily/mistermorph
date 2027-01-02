// WeCom (Enterprise WeChat) Intelligent Robot channel plugin on the standard pluginchannel runtime.
//
// Inbound direct messages and @mentioned group callbacks arrive over the single outbound WebSocket
// managed by transport.js (wss://openws.work.weixin.qq.com). Replies use the callback's passive
// finished stream response (`aibot_respond_msg`) when the callback token is fresh and the UTF-8
// payload fits within 20,480 bytes, and fall back to proactive Markdown parts (`aibot_send_msg`)
// whenever a callback token was already consumed, expired across a reconnect, or exceeds one frame.

import {
  ENDPOINT,
  OUTCOME,
  PASSIVE_LIMIT,
  STATUS,
  hostSession,
  identifier,
  planParts,
  utf8Length,
} from "./transport.js";

const RETRY_MAX_MS = 30000;
const USED_TOKENS_CAP = 2048;

let activeSession = null;
const queues = new Map();
const usedTokens = new Set();

function configText(host, key) {
  const value = host && host.config ? host.config[key] : undefined;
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

function isOwner(host, userId) {
  return Boolean(userId) && parseList(host.config && host.config.owner_user_ids).includes(userId);
}

function chatAllowed(host, chatId, senderId, direct) {
  const allowed = parseList(host.config && host.config.allowed_chat_ids);
  if (allowed.length === 0) return true;
  if (allowed.includes(chatId)) return true;
  return Boolean(direct && isOwner(host, senderId));
}

function destination(raw) {
  let value = String(raw || "").trim();
  const prefixed = /^(?:wecom_user|wecom):(.*)$/i.exec(value);
  if (prefixed) value = prefixed[1].trim();
  if (!identifier(value)) {
    throw new Error(`invalid WeCom target: ${String(raw || "").trim() || "(empty)"}`);
  }
  return value;
}

function parseInteractionToken(token) {
  const raw = String(token || "").trim();
  const sep = raw.indexOf(":");
  if (sep <= 0 || sep >= raw.length - 1) return null;
  const generation = raw.slice(0, sep);
  const requestId = raw.slice(sep + 1);
  if (!identifier(generation) || !identifier(requestId)) return null;
  return { raw, generation, requestId };
}

function consumeToken(raw) {
  if (usedTokens.has(raw)) return false;
  usedTokens.add(raw);
  if (usedTokens.size > USED_TOKENS_CAP) {
    const oldest = usedTokens.values().next().value;
    if (oldest !== undefined) usedTokens.delete(oldest);
  }
  return true;
}

function enqueue(chatId, job) {
  const previous = queues.get(chatId) || Promise.resolve();
  const next = previous.then(job).catch((err) => {
    console.error("wecom inbound error:", err && err.stack ? err.stack : err);
  });
  queues.set(chatId, next);
  next.then(() => {
    if (queues.get(chatId) === next) queues.delete(chatId);
  });
}

async function deliverUntilTaken(host, session, event) {
  let wait = 1000;
  for (let attempt = 1; ; attempt++) {
    try {
      await host.deliver(event);
      return;
    } catch (err) {
      if (activeSession !== session) return;
      console.warn(
        `wecom message ${event.messageId} in ${event.chatId} was not taken (attempt ${attempt}), retrying in ${wait}ms:`,
        err && err.message ? err.message : err,
      );
      await host.sleep(wait);
      wait = Math.min(wait * 2, RETRY_MAX_MS);
    }
  }
}

async function sendProactiveText(host, rawTarget, text) {
  const session = activeSession;
  if (!session) throw new Error("WeCom connection is not online");
  const chatId = destination(rawTarget);
  const content = String(text || "");
  if (!content) return { messageId: "" };
  const parts = planParts("", content, PASSIVE_LIMIT);
  const outcome = await session.sendParts({ chatId, parts, limit: PASSIVE_LIMIT });
  if (outcome.state === OUTCOME.accepted) {
    const first = outcome.outcomes && outcome.outcomes[0];
    return { messageId: (first && first.requestId) || "" };
  }
  if (outcome.state === OUTCOME.uncertain) {
    console.warn(`wecom proactive delivery to ${chatId} ended uncertain (${outcome.reason || "timeout"})`);
    const first = outcome.outcomes && outcome.outcomes[0];
    return { messageId: (first && first.requestId) || "" };
  }
  throw new Error(
    `WeCom send failed: ${outcome.reason || outcome.state}${outcome.errcode ? ` (errcode ${outcome.errcode})` : ""}`,
  );
}

const channel = {
  async run(host) {
    const botId = configText(host, "bot_id");
    const botSecret = configText(host, "bot_secret");
    if (!botId || !botSecret) {
      host.setStatus({
        state: "not_configured",
        detail: `WeCom needs ${[!botId && "bot_id", !botSecret && "bot_secret"].filter(Boolean).join(" and ")}.`,
      });
      return { retryAfterMs: 60000 };
    }
    if (!identifier(botId)) {
      host.setStatus({ state: "offline", detail: "WeCom bot_id is not a valid identifier." });
      throw new Error("WeCom bot_id is not a valid identifier");
    }

    const endpoint = configText(host, "endpoint") || ENDPOINT;
    let lastStatus = STATUS.connecting;
    const session = hostSession(host, {
      endpoint,
      allowGroup: true,
      exitOnStopState: true,
      onStatus: (st) => {
        lastStatus = st;
        switch (st) {
          case STATUS.connecting:
            host.setStatus({ state: "connecting", account: botId });
            break;
          case STATUS.connected:
            host.setStatus({ state: "online", account: botId });
            break;
          case STATUS.reconnecting:
            host.setStatus({ state: "reconnecting", account: botId });
            break;
          case STATUS.rejected:
            host.setStatus({ state: "offline", account: botId, detail: "WeCom rejected bot_id or bot_secret." });
            break;
          case STATUS.displaced:
            host.setStatus({
              state: "displaced",
              account: botId,
              detail: "Another connection took this WeCom bot's place.",
            });
            break;
          default:
            break;
        }
      },
      onCallback: (record, connection) => {
        const direct = record.chatType !== "group";
        const chatId = direct ? record.senderId : record.chatId;
        if (!chatAllowed(host, chatId, record.senderId, direct)) return;
        const text = record.text !== null ? record.text : record.voiceText || "";
        const unsupported = record.type !== "text" && !(record.type === "voice" && text !== "");
        const event = {
          mode: "chat",
          chatId,
          chatType: direct ? "dm" : "group",
          guildId: record.organization || "",
          messageId: record.messageId,
          senderId: record.senderId,
          senderIsBot: false,
          senderIsOwner: isOwner(host, record.senderId),
          text,
          mentionedSelf: !direct,
          interactionToken: `${connection.generation}:${record.requestId}`,
          sentAt: record.createdAt ? new Date(record.createdAt).toISOString().replace(/\.\d{3}Z$/, "Z") : "",
          unsupported,
        };
        enqueue(chatId, () => deliverUntilTaken(host, session, event));
      },
    });

    activeSession = session;
    try {
      await session.run();
    } finally {
      if (activeSession === session) activeSession = null;
    }
    if (lastStatus === STATUS.displaced) {
      return { retryAfterMs: 30000 };
    }
    return { retryAfterMs: 2000 };
  },

  async sendText(host, req) {
    const session = activeSession;
    if (!session) throw new Error("WeCom connection is not online");
    const content = String((req && req.text) || "");
    if (!content) return { messageId: "" };

    const token = parseInteractionToken(req && req.interactionToken);
    const bytes = utf8Length(content);
    if (token && bytes > 0 && bytes <= PASSIVE_LIMIT && consumeToken(token.raw)) {
      const streamId = host.crypto.randomHex(16);
      const outcome = await session.reply({
        generation: token.generation,
        requestId: token.requestId,
        streamId,
        content,
      });
      if (outcome.state === OUTCOME.accepted) {
        return { messageId: streamId };
      }
      if (outcome.state === OUTCOME.uncertain) {
        console.warn(`wecom passive reply ${token.requestId} ended uncertain (${outcome.reason || "timeout"})`);
        return { messageId: streamId };
      }
      // `not_written` (e.g. socket reconnected mid-task) or `failed` (callback window expired):
      // nothing was delivered, so fall back to proactive Markdown delivery.
    }

    return sendProactiveText(host, req.chatId, content);
  },

  async sendProactive(host, req) {
    const target = (req && (req.target || req.peerId)) || "";
    const text = String((req && (req.text || req.caption)) || "");
    if (!text) return;
    await sendProactiveText(host, target, text);
  },

  notifyTargets(host) {
    const owners = parseList(host.config && host.config.owner_user_ids);
    if (owners.length > 0) return owners.map((id) => `wecom_user:${id}`);
    return parseList(host.config && host.config.allowed_chat_ids).map((id) => `wecom:${id}`);
  },
};

export const run = channel.run;
export const sendText = channel.sendText;
export const sendProactive = channel.sendProactive;
export const notifyTargets = channel.notifyTargets;
export default channel;
