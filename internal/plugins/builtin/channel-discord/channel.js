const INTENT_GUILDS = 1 << 0;
const INTENT_GUILD_MESSAGES = 1 << 9;
const INTENT_DIRECT_MESSAGES = 1 << 12;
const INTENT_MESSAGE_CONTENT = 1 << 15;

const SLASH_COMMANDS = [
  { name: "help", description: "Show available commands", contexts: [0, 1] },
  { name: "id", description: "Show current chat and user IDs", contexts: [0, 1] },
  { name: "models", description: "List or switch LLM models", contexts: [0, 1], options: [{ name: "args", description: "Optional model arguments", type: 3, required: false }] },
  { name: "skills", description: "List loaded skills", contexts: [0, 1] },
  { name: "clear", description: "Clear conversation history", contexts: [0, 1] },
  { name: "stop", description: "Stop the running task in this chat", contexts: [0, 1] },
  { name: "approve", description: "Approve a pending tool action", contexts: [0, 1], options: [{ name: "id", description: "Approval ID", type: 3, required: true }] },
  { name: "deny", description: "Deny a pending tool action", contexts: [0, 1], options: [{ name: "id", description: "Approval ID", type: 3, required: true }] },
];

let botId = "";
let appId = "";
let botAccount = "";
const threadParents = new Map();
const dmChannels = new Map();

function tokenFingerprint(host) {
  const token = String(host.config.bot_token || "").trim();
  return token ? host.crypto.sha256Base64URL(token) : "";
}

async function saveGatewaySession(host, sessionId, resumeGatewayUrl, seq) {
  await host.storage.set("gateway_session", {
    sessionId,
    resumeGatewayUrl,
    seq,
    botId,
    appId,
    account: botAccount || botId,
    tokenHash: tokenFingerprint(host),
  });
}

function parseIdSet(raw) {
  const set = new Set();
  for (const part of String(raw || "").split(/[\s,]+/)) {
    const id = part.trim();
    if (id) set.add(id);
  }
  return set;
}

function apiBase(host) {
  return String(host.config.base_url || "https://discord.com/api/v10").replace(/\/+$/, "");
}

function authHeaders(host, extra = {}) {
  const token = String(host.config.bot_token || "").trim();
  if (!token) throw new Error("discord bot_token is required");
  return {
    Authorization: `Bot ${token}`,
    ...extra,
  };
}

async function discordRequest(host, method, path, body, attempt = 0) {
  const headers = authHeaders(host, body !== undefined ? { "Content-Type": "application/json" } : {});
  const res = await host.fetch(`${apiBase(host)}${path}`, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : "",
  });
  if (res.status === 429 && attempt < 2) {
    let retryMs = 1000;
    try {
      const parsed = res.text ? JSON.parse(res.text) : {};
      if (parsed.retry_after) retryMs = Math.ceil(Number(parsed.retry_after) * 1000);
    } catch (_) {}
    await host.sleep(Math.min(retryMs, 10000));
    return discordRequest(host, method, path, body, attempt + 1);
  }
  if (!res.ok) {
    let detail = res.text || `HTTP ${res.status}`;
    try {
      const parsed = JSON.parse(res.text);
      if (parsed && parsed.message) detail = parsed.message;
    } catch (_) {}
    const err = new Error(`Discord ${method} ${path} failed (${res.status}): ${detail}`);
    err.status = res.status;
    throw err;
  }
  if (!res.text || res.status === 204) return null;
  return JSON.parse(res.text);
}

async function ensureIdentity(host) {
  if (botId && appId) return;
  const me = await discordRequest(host, "GET", "/users/@me");
  if (me && me.id) {
    botId = String(me.id);
    if (!appId) appId = botId;
    if (!botAccount) botAccount = me.username ? String(me.username) : botId;
  }
}

async function resolveParentChannel(host, channelId) {
  if (threadParents.has(channelId)) return threadParents.get(channelId);
  try {
    const ch = await discordRequest(host, "GET", `/channels/${encodeURIComponent(channelId)}`);
    const parent = ch && ch.parent_id ? String(ch.parent_id) : "";
    threadParents.set(channelId, parent);
    return parent;
  } catch (_) {
    return "";
  }
}

async function isAllowedLocation(host, guildId, channelId, userId) {
  const allowedGuilds = parseIdSet(host.config.allowed_guild_ids);
  const allowedChannels = parseIdSet(host.config.allowed_channel_ids);
  const allowedUsers = parseIdSet(host.config.allowed_user_ids);

  if (!guildId) {
    if (allowedUsers.size > 0 && !allowedUsers.has(String(userId || ""))) {
      return false;
    }
    return true;
  }
  if (allowedGuilds.size > 0 && !allowedGuilds.has(String(guildId))) {
    return false;
  }
  if (allowedChannels.size > 0) {
    if (allowedChannels.has(String(channelId))) return true;
    const parentId = await resolveParentChannel(host, String(channelId));
    if (parentId && allowedChannels.has(parentId)) return true;
    return false;
  }
  return true;
}

function stripBotMention(text, selfId) {
  if (!selfId) return String(text || "").trim();
  const escaped = selfId.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const re = new RegExp(`<@!?${escaped}>`, "g");
  return String(text || "").replace(re, " ").replace(/\s+/g, " ").trim();
}

function formatSlashCommand(data) {
  const parts = [`/${data.name}`];
  const opts = Array.isArray(data.options) ? data.options : [];
  for (const opt of opts) {
    if (opt && opt.value !== undefined && opt.value !== null && String(opt.value).trim() !== "") {
      if (opt.type === 6) {
        parts.push(`<@${opt.value}>`);
      } else {
        parts.push(String(opt.value).trim());
      }
    }
  }
  return parts.join(" ");
}

async function resolveChannelTarget(host, rawTarget) {
  const target = String(rawTarget || "").trim();
  if (!target) throw new Error("discord target is required");
  let protocol = "";
  let id = target;
  const colon = target.indexOf(":");
  if (colon > 0) {
    protocol = target.slice(0, colon).toLowerCase();
    id = target.slice(colon + 1).trim();
  }
  if (!id) throw new Error(`invalid discord target: ${rawTarget}`);
  if (protocol === "discord_user") {
    if (dmChannels.has(id)) return dmChannels.get(id);
    const dm = await discordRequest(host, "POST", "/users/@me/channels", { recipient_id: id });
    if (!dm || !dm.id) throw new Error(`failed to open Discord DM channel for user ${id}`);
    dmChannels.set(id, String(dm.id));
    return String(dm.id);
  }
  return id;
}

function splitText(text, limit = 2000) {
  const str = String(text || "");
  if (str.length <= limit) return [str];
  const parts = [];
  let rest = str;
  while (rest.length > limit) {
    let cut = rest.lastIndexOf("\n", limit);
    if (cut <= 0) cut = rest.lastIndexOf(" ", limit);
    if (cut <= 0) cut = limit;
    parts.push(rest.slice(0, cut));
    rest = rest.slice(cut).replace(/^\s+/, "");
  }
  if (rest) parts.push(rest);
  return parts;
}

async function handleMessageCreate(host, d) {
  if (!d || !d.id || !d.channel_id || !d.author || !d.author.id) return;
  if (d.author.bot || d.webhook_id) return;
  if (!botId) {
    await ensureIdentity(host);
  }
  if (botId && String(d.author.id) === botId) return;
  const msgType = Number(d.type || 0);
  if (msgType !== 0 && msgType !== 19) return;

  const guildId = d.guild_id ? String(d.guild_id) : "";
  const channelId = String(d.channel_id);
  const senderId = String(d.author.id);
  if (!(await isAllowedLocation(host, guildId, channelId, senderId))) return;

  const mentions = Array.isArray(d.mentions) ? d.mentions : [];
  let mentionedSelf = Boolean(botId && mentions.some((u) => u && String(u.id) === botId));
  const rawContent = String(d.content || "");
  if (!mentionedSelf && botId && (rawContent.includes(`<@${botId}>`) || rawContent.includes(`<@!${botId}>`))) {
    mentionedSelf = true;
  }
  const repliedToSelf = Boolean(
    botId && d.referenced_message && d.referenced_message.author && String(d.referenced_message.author.id) === botId
  );

  const cleanedText = guildId ? stripBotMention(rawContent, botId) : rawContent.trim();
  const attachments = Array.isArray(d.attachments) ? d.attachments : [];
  const media = attachments
    .filter((a) => a && a.url)
    .map((a) => {
      const mime = String(a.content_type || "");
      return {
        id: String(a.id || ""),
        url: String(a.url),
        kind: mime.startsWith("image/") ? "image" : "file",
        name: String(a.filename || "attachment"),
        mimeType: mime,
        size: Number(a.size || 0),
      };
    });

  const unsupported = cleanedText === "" && media.length === 0;
  const senderName =
    (d.member && d.member.nick) || d.author.global_name || d.author.username || senderId;

  await host.deliver({
    mode: "chat",
    chatId: channelId,
    chatType: guildId ? "group" : "dm",
    guildId,
    messageId: String(d.id),
    replyTo: d.message_reference && d.message_reference.message_id ? String(d.message_reference.message_id) : "",
    senderId,
    senderName: String(senderName),
    text: cleanedText,
    mentionedSelf,
    repliedToSelf,
    sentAt: d.timestamp ? String(d.timestamp) : "",
    unsupported,
    media,
  });
}

async function handleInteractionCreate(host, d) {
  if (!d || !d.id || !d.token) return;
  const guildId = d.guild_id ? String(d.guild_id) : "";
  const channelId = d.channel_id ? String(d.channel_id) : "";
  const user = (d.member && d.member.user) || d.user;
  if (!user || !user.id || !channelId) return;
  const senderId = String(user.id);
  if (!(await isAllowedLocation(host, guildId, channelId, senderId))) return;

  if (d.type === 2 && d.data && d.data.name) {
    await discordRequest(host, "POST", `/interactions/${encodeURIComponent(d.id)}/${encodeURIComponent(d.token)}/callback`, {
      type: 5,
    });
    const senderName =
      (d.member && d.member.nick) || user.global_name || user.username || senderId;
    await host.deliver({
      mode: "chat",
      chatId: channelId,
      chatType: guildId ? "group" : "dm",
      guildId,
      messageId: String(d.id),
      senderId,
      senderName: String(senderName),
      text: formatSlashCommand(d.data),
      mentionedSelf: true,
      interactionToken: String(d.token),
    });
    return;
  }

  if (d.type === 3 && d.data && d.data.custom_id) {
    const customId = String(d.data.custom_id);
    let approved = false;
    let approvalId = "";
    if (customId.startsWith("approve:")) {
      approved = true;
      approvalId = customId.slice("approve:".length).trim();
    } else if (customId.startsWith("deny:")) {
      approved = false;
      approvalId = customId.slice("deny:".length).trim();
    }
    if (!approvalId) return;
    await discordRequest(host, "POST", `/interactions/${encodeURIComponent(d.id)}/${encodeURIComponent(d.token)}/callback`, {
      type: 6,
    });
    await host.deliverApproval({
      approvalId,
      userId: senderId,
      chatId: channelId,
      approved,
    });
  }
}

export default {
  async run(host) {
    host.setStatus({ state: "connecting" });
    const storedRaw = (await host.storage.get("gateway_session")) || {};
    const curTokenHash = tokenFingerprint(host);
    const stored =
      storedRaw.tokenHash && curTokenHash && storedRaw.tokenHash !== curTokenHash
        ? {}
        : storedRaw;
    let sessionId = stored.sessionId ? String(stored.sessionId) : "";
    let lastSeq = stored.seq !== undefined ? stored.seq : null;
    let gatewayBase = stored.resumeGatewayUrl ? String(stored.resumeGatewayUrl) : "";
    if (stored.botId) botId = String(stored.botId);
    if (stored.appId) appId = String(stored.appId);
    if (stored.account) botAccount = String(stored.account);
    if (sessionId && lastSeq !== null && (!botId || !appId)) {
      await ensureIdentity(host);
    }

    if (!gatewayBase) {
      const gwInfo = await discordRequest(host, "GET", "/gateway/bot");
      if (!gwInfo || !gwInfo.url) throw new Error("Discord /gateway/bot returned no url");
      gatewayBase = String(gwInfo.url);
    }

    const sep = gatewayBase.includes("?") ? "&" : "?";
    const wsUrl = `${gatewayBase.replace(/\/+$/, "")}${sep}v=10&encoding=json`;
    const ws = await host.openWebSocket(wsUrl);
    let heartbeatTimer = null;
    let awaitingAck = false;

    const mode = String(host.config.group_trigger_mode || "strict").toLowerCase();
    let intents = INTENT_GUILDS | INTENT_GUILD_MESSAGES | INTENT_DIRECT_MESSAGES;
    if (mode === "smart" || mode === "talkative") {
      intents |= INTENT_MESSAGE_CONTENT;
    }

    try {
      for await (const rawFrame of ws) {
        const pkt = JSON.parse(rawFrame);
        if (pkt.s !== null && pkt.s !== undefined) {
          lastSeq = pkt.s;
          if (sessionId) {
            await saveGatewaySession(host, sessionId, gatewayBase, lastSeq);
          }
        }

        switch (pkt.op) {
          case 10: {
            const intervalMs = Math.max(1000, Number(pkt.d && pkt.d.heartbeat_interval) || 41250);
            if (heartbeatTimer) clearInterval(heartbeatTimer);
            heartbeatTimer = setInterval(() => {
              if (awaitingAck) {
                ws.close(4000, "heartbeat timeout").catch(() => {});
                return;
              }
              awaitingAck = true;
              ws.send({ op: 1, d: lastSeq }).catch(() => {});
            }, intervalMs);

            const token = String(host.config.bot_token || "").trim();
            if (sessionId && lastSeq !== null) {
              await ws.send({
                op: 6,
                d: { token, session_id: sessionId, seq: lastSeq },
              });
            } else {
              await ws.send({
                op: 2,
                d: {
                  token,
                  intents,
                  properties: { os: "linux", browser: "mistermorph", device: "mistermorph" },
                },
              });
            }
            break;
          }
          case 11:
            awaitingAck = false;
            break;
          case 1:
            await ws.send({ op: 1, d: lastSeq });
            break;
          case 7:
            await ws.close(4000, "server requested reconnect");
            return;
          case 9:
            if (!pkt.d) {
              sessionId = "";
              lastSeq = null;
              gatewayBase = "";
              await host.storage.delete("gateway_session");
            }
            await ws.close(4000, "invalid session");
            return;
          case 0: {
            const t = pkt.t;
            const d = pkt.d || {};
            if (t === "READY") {
              if (d.user && d.user.id) botId = String(d.user.id);
              appId = String((d.application && d.application.id) || botId);
              botAccount = d.user && d.user.username ? String(d.user.username) : botId;
              sessionId = String(d.session_id || "");
              if (d.resume_gateway_url) gatewayBase = String(d.resume_gateway_url);
              await saveGatewaySession(host, sessionId, gatewayBase, lastSeq);
              host.setStatus({ state: "online", account: botAccount });
              if (appId) {
                discordRequest(host, "PUT", `/applications/${encodeURIComponent(appId)}/commands`, SLASH_COMMANDS).catch(
                  (err) => console.warn("slash command registration skipped:", err.message || err)
                );
              }
            } else if (t === "RESUMED") {
              if (!botId || !appId) {
                await ensureIdentity(host);
              }
              if (sessionId) {
                await saveGatewaySession(host, sessionId, gatewayBase, lastSeq);
              }
              host.setStatus({ state: "online", account: botAccount || botId });
            } else if (t === "GUILD_CREATE") {
              const channels = Array.isArray(d.channels) ? d.channels : [];
              const threads = Array.isArray(d.threads) ? d.threads : [];
              for (const ch of [...channels, ...threads]) {
                if (ch && ch.id) {
                  threadParents.set(String(ch.id), ch.parent_id ? String(ch.parent_id) : "");
                }
              }
            } else if (t === "MESSAGE_CREATE") {
              handleMessageCreate(host, d).catch((err) =>
                console.error("MESSAGE_CREATE error:", err && err.stack ? err.stack : err)
              );
            } else if (t === "INTERACTION_CREATE") {
              handleInteractionCreate(host, d).catch((err) =>
                console.error("INTERACTION_CREATE error:", err && err.stack ? err.stack : err)
              );
            }
            break;
          }
        }
      }
    } finally {
      if (heartbeatTimer) clearInterval(heartbeatTimer);
    }
  },

  async sendText(host, req) {
    if (req.interactionToken) {
      await ensureIdentity(host);
      const msg = await discordRequest(
        host,
        "PATCH",
        `/webhooks/${encodeURIComponent(appId)}/${encodeURIComponent(req.interactionToken)}/messages/@original`,
        {
          content: String(req.text || ""),
          allowed_mentions: { parse: [] },
        }
      );
      return { messageId: msg && msg.id ? String(msg.id) : "" };
    }

    const channelId = await resolveChannelTarget(host, req.chatId);
    const payload = {
      content: String(req.text || ""),
      allowed_mentions: { parse: [] },
    };
    if (req.replyTo) {
      payload.message_reference = {
        message_id: String(req.replyTo),
        fail_if_not_exists: false,
      };
    }
    const msg = await discordRequest(host, "POST", `/channels/${encodeURIComponent(channelId)}/messages`, payload);
    return { messageId: msg && msg.id ? String(msg.id) : "" };
  },

  async editText(host, req) {
    const channelId = await resolveChannelTarget(host, req.chatId);
    await discordRequest(
      host,
      "PATCH",
      `/channels/${encodeURIComponent(channelId)}/messages/${encodeURIComponent(req.messageId)}`,
      {
        content: String(req.text || ""),
        allowed_mentions: { parse: [] },
      }
    );
  },

  async deleteMessage(host, req) {
    const channelId = await resolveChannelTarget(host, req.chatId);
    await discordRequest(
      host,
      "DELETE",
      `/channels/${encodeURIComponent(channelId)}/messages/${encodeURIComponent(req.messageId)}`
    );
  },

  async sendTyping(host, req) {
    const channelId = await resolveChannelTarget(host, req.chatId);
    await discordRequest(host, "POST", `/channels/${encodeURIComponent(channelId)}/typing`);
  },

  async addReaction(host, req) {
    const channelId = await resolveChannelTarget(host, req.chatId);
    const emoji = encodeURIComponent(String(req.emoji || ""));
    await discordRequest(
      host,
      "PUT",
      `/channels/${encodeURIComponent(channelId)}/messages/${encodeURIComponent(req.messageId)}/reactions/${emoji}/@me`
    );
  },

  async fetchMedia(host, item) {
    return host.downloadToCache(item.url, {
      fileName: item.name || "discord_attachment",
    });
  },

  async sendFile(host, req) {
    const channelId = await resolveChannelTarget(host, req.target || req.chatId);
    const payloadJson = JSON.stringify({
      content: String(req.caption || ""),
      allowed_mentions: { parse: [] },
    });
    const res = await host.uploadMultipart(
      `${apiBase(host)}/channels/${encodeURIComponent(channelId)}/messages`,
      {
        headers: authHeaders(host),
        fileField: "files[0]",
        filePath: req.path,
        fileName: req.name || "attachment",
        fields: { payload_json: payloadJson },
      }
    );
    if (!res.ok) {
      throw new Error(`Discord file upload failed (${res.status}): ${res.text}`);
    }
    const msg = res.text ? res.json() : {};
    return { messageId: msg && msg.id ? String(msg.id) : "" };
  },

  async sendProactive(host, req) {
    if (req.filePath) {
      return this.sendFile(host, {
        chatId: req.target || req.peerId,
        target: req.target,
        protocol: req.protocol,
        peerId: req.peerId,
        path: req.filePath,
        name: req.fileName || "attachment",
        caption: req.caption || req.text || "",
      });
    }
    const channelId = await resolveChannelTarget(host, req.target);
    for (const part of splitText(req.text, 2000)) {
      await discordRequest(host, "POST", `/channels/${encodeURIComponent(channelId)}/messages`, {
        content: part,
        allowed_mentions: { parse: [] },
      });
    }
  },

  async sendApproval(host, req) {
    const channelId = await resolveChannelTarget(host, req.chatId);
    const payload = {
      content: String(req.text || ""),
      allowed_mentions: { parse: [] },
      components: [
        {
          type: 1,
          components: [
            {
              type: 2,
              style: 3,
              label: "Approve",
              custom_id: `approve:${req.approvalId}`,
            },
            {
              type: 2,
              style: 4,
              label: "Deny",
              custom_id: `deny:${req.approvalId}`,
            },
          ],
        },
      ],
    };
    if (req.replyTo) {
      payload.message_reference = {
        message_id: String(req.replyTo),
        fail_if_not_exists: false,
      };
    }
    const msg = await discordRequest(host, "POST", `/channels/${encodeURIComponent(channelId)}/messages`, payload);
    return { messageId: msg && msg.id ? String(msg.id) : "" };
  },

  async updateApproval(host, req) {
    const channelId = await resolveChannelTarget(host, req.chatId);
    await discordRequest(
      host,
      "PATCH",
      `/channels/${encodeURIComponent(channelId)}/messages/${encodeURIComponent(req.messageId)}`,
      {
        content: String(req.text || ""),
        allowed_mentions: { parse: [] },
        components: [],
      }
    );
  },
};
