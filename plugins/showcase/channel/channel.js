// Embedded JavaScript (`moejs` / QuickJS) zero-token loopback channel adapter for `plugins/showcase`.
//
// Demonstrates:
//   - Relative ES module imports (`./format.js`)
//   - `host.config`, `host.channel`, `host.storage`, `host.crypto`, `host.setStatus`, `host.sleep`
//   - Live streaming & message lifecycle (`sendText`, `editText`, `deleteMessage`, `sendTyping`, `addReaction`)
//   - Proactive delivery (`sendProactive`, `notifyTargets`, `sendFile`)
//   - Owner timeline publishing (`createPost` -> exposes `channel_post` and `showcase:timeline`)
//   - Interactive approval callbacks (`sendApproval`, `updateApproval`)
//
// Every outbound event is persisted via `host.storage` to `<MORPH_PLUGIN_DATA>/channel_state.json`,
// which `hooks/showcase.sh` merges into `state.json` so the Canvas Playground can inspect it without
// needing any external bot account or API token.

import { clipText, nowISO, recordOutbox } from "./format.js";

let stopped = false;

export default {
  async run(host) {
    stopped = false;
    const badge = String(host.config.badge_label || "SHOWCASE");
    const hasSecret = Boolean(host.config.api_secret);
    const detail = `Loopback ready (badge=${badge}, secret=${hasSecret ? "configured" : "none"})`;

    await host.storage.set("status", detail);
    await host.storage.set("account", "showcase_loopback");
    await host.storage.set("started_at", nowISO());

    host.setStatus({
      state: "running",
      account: "showcase_loopback",
      detail,
      extra: {
        channelId: host.channel.id,
        capabilities: host.channel.capabilities,
      },
    });

    while (!stopped) {
      await host.sleep(5000);
    }
    return { retryAfterMs: 1000 };
  },

  async sendText(host, req) {
    const item = await recordOutbox(host, {
      kind: "sendText",
      target: req.chatId || "showcase:demo",
      text: req.text,
      meta: req.replyTo ? { replyTo: req.replyTo } : null,
    });
    return { messageId: item.id };
  },

  async editText(host, req) {
    await recordOutbox(host, {
      id: req.messageId,
      kind: "editText",
      target: req.chatId || "showcase:demo",
      text: req.text,
    });
  },

  async deleteMessage(host, req) {
    await recordOutbox(host, {
      id: req.messageId,
      kind: "deleteMessage",
      target: req.chatId || "showcase:demo",
      text: "(message deleted)",
    });
  },

  async sendTyping(host, req) {
    await host.storage.set("last_typing", { chatId: req.chatId, ts: nowISO() });
  },

  async addReaction(host, req) {
    await recordOutbox(host, {
      kind: "addReaction",
      target: req.chatId || "showcase:demo",
      text: `${req.emoji} on ${req.messageId}`,
    });
  },

  async sendFile(host, req) {
    const item = await recordOutbox(host, {
      kind: "sendFile",
      target: req.target || req.chatId || "showcase:demo",
      text: `${req.name || req.path}${req.caption ? " — " + req.caption : ""}`,
      meta: { mimeType: req.mimeType || "" },
    });
    return { messageId: item.id };
  },

  async replyMention(host, req) {
    const item = await recordOutbox(host, {
      kind: "replyMention",
      target: req.chatId || "showcase:mentions",
      text: req.text,
      meta: { replyTo: req.replyTo },
    });
    return { messageId: item.id };
  },

  async sendProactive(host, req) {
    await recordOutbox(host, {
      kind: "sendProactive",
      target: req.target || `${req.protocol || "showcase"}:${req.peerId || "demo"}`,
      text: req.text || req.caption || req.fileName || "(file)",
    });
  },

  async notifyTargets() {
    return ["showcase:demo"];
  },

  async sendApproval(host, req) {
    const item = await recordOutbox(host, {
      kind: "sendApproval",
      target: req.chatId || "showcase:demo",
      text: `[${req.toolName || "tool"}] ${clipText(req.text, 200)}`,
      meta: { approvalId: req.approvalId },
    });
    return { messageId: item.id };
  },

  async updateApproval(host, req) {
    await recordOutbox(host, {
      id: req.messageId,
      kind: "updateApproval",
      target: req.chatId || "showcase:demo",
      text: `Approval ${req.approvalId}: ${req.approved ? "approved" : "denied"} (${req.outcome || ""})`,
    });
  },

  async createPost(host, req) {
    const parts = Array.isArray(req.thread) && req.thread.length > 0
      ? req.thread.map((t) => String(t || "").trim()).filter(Boolean)
      : [String(req.text || "").trim()].filter(Boolean);
    if (parts.length === 0) {
      throw new Error("showcase post text cannot be empty");
    }
    const postIds = [];
    for (const part of parts) {
      const digest = host.crypto.sha256Base64URL(part).slice(0, 8);
      const id = `post_${host.crypto.randomHex(4)}_${digest}`;
      postIds.push(id);
      await recordOutbox(host, {
        id,
        kind: "createPost",
        target: "showcase:timeline",
        text: part,
        meta: req.replyToId ? { replyToId: req.replyToId } : null,
      });
    }
    return {
      channel: "showcase",
      postIds,
      url: `https://showcase.invalid/posts/${postIds[0]}`,
    };
  },
};
