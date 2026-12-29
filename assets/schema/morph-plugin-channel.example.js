// @ts-check
// A channel module to start from: the two required functions and the common optional ones of
// the interface (morph-plugin-channel.d.ts), against a made-up HTTP messaging service that is
// asked for new messages again and again. Copy it to your plugin as channel.js, declare it in
// the manifest, and put your service's requests in place of these:
//
//   "channel": {
//     "id": "notes_chat",
//     "entry": "channel.js",
//     "contact_prefixes": ["noteschat:"],
//     "max_text_length": 4000,
//     "capabilities": ["dm", "group", "edit", "typing", "questions"]
//   },
//   "config": [
//     { "key": "server_url", "type": "string", "required": true },
//     { "key": "bot_token", "type": "secret", "required": true }
//   ]
//
// Run it while you write it with: morph plugins channel ./my-plugin --set bot_token=...

/** @typedef {import("./morph-plugin-channel").ChannelHost} ChannelHost */
/** @typedef {import("./morph-plugin-channel").SendTextRequest} SendTextRequest */
/** @typedef {import("./morph-plugin-channel").EditTextRequest} EditTextRequest */
/** @typedef {import("./morph-plugin-channel").TypingRequest} TypingRequest */
/** @typedef {import("./morph-plugin-channel").QuestionPromptRequest} QuestionPromptRequest */
/** @typedef {import("./morph-plugin-channel").QuestionUpdateRequest} QuestionUpdateRequest */
/** @typedef {import("./morph-plugin-channel").WebhookRequest} WebhookRequest */

/**
 * One request to the service. A status outside 200-299 is an error.
 * @param {ChannelHost} host
 * @param {string} method
 * @param {string} path
 * @param {unknown} [body]
 */
async function call(host, method, path, body) {
  const base = String(host.config.server_url || "").replace(/\/+$/, "");
  const res = await host.fetch(base + path, {
    method,
    headers: { "Content-Type": "application/json", Authorization: "Bearer " + String(host.config.bot_token || "") },
    body: body === undefined ? "" : JSON.stringify(body),
    timeoutMs: 40000,
  });
  if (!res.ok) throw new Error("the service answered " + res.status);
  return res.text ? res.json() : null;
}

/**
 * Required. Stays connected and hands over every message that comes in. When it throws, the
 * runtime calls it again after a wait, so an error here needs no handling of its own.
 * @param {ChannelHost} host
 */
export async function run(host) {
  host.setStatus({ state: "connecting" });
  const me = await call(host, "GET", "/me");
  host.setStatus({ state: "online", account: String(me.name) });

  // host.storage outlives a restart: the channel goes on from the last message it handed over.
  let after = String((await host.storage.get("after")) || "");
  for (;;) {
    const data = await call(host, "GET", "/updates?after=" + encodeURIComponent(after));
    const messages = (data && data.messages) || [];
    for (const m of messages) {
      if (m.pressed) {
        // A press of a button sendQuestion made: "<questionId>:<index of the choice>".
        const [questionId, index] = String(m.pressed).split(":");
        const res = await host.deliverQuestion({ questionId, optionIndex: Number(index), userId: String(m.from), chatId: String(m.chat) });
        if (!res.answered) await call(host, "POST", "/notices", { chat: m.chat, to: m.from, text: "This question is closed." });
      } else {
        await host.deliver({
          chatId: String(m.chat),
          chatType: m.group ? "group" : "dm",
          messageId: String(m.id),
          senderId: String(m.from),
          senderName: String(m.name || ""),
          // The service's handle, when it has such a thing: contacts can be written by it.
          senderUsername: String(m.username || ""),
          text: String(m.text || ""),
          // In a group the agent answers only when it is addressed: say when it is.
          mentionedSelf: Boolean(m.mentions_me),
        });
      }
      after = String(m.id);
      await host.storage.set("after", after);
    }
    if (messages.length === 0) await host.sleep(1000);
  }
}

/**
 * Required. Sends a text and returns its id, so that it can be edited or answered later.
 * @param {ChannelHost} host
 * @param {SendTextRequest} req
 */
export async function sendText(host, req) {
  const data = await call(host, "POST", "/messages", { chat: req.chatId, text: req.text, reply_to: req.replyTo || null });
  return { messageId: String(data.id) };
}

/**
 * Optional (capability "edit"). Leave it out and messages are never edited.
 * @param {ChannelHost} host
 * @param {EditTextRequest} req
 */
export async function editText(host, req) {
  await call(host, "PATCH", "/messages/" + encodeURIComponent(req.messageId), { chat: req.chatId, text: req.text });
}

/**
 * Optional (capability "typing").
 * @param {ChannelHost} host
 * @param {TypingRequest} req
 */
export async function sendTyping(host, req) {
  await call(host, "POST", "/typing", { chat: req.chatId });
}

/**
 * Optional (capability "questions"). A question of the agent's, with a button for each choice.
 * Leave it out and the agent asks in its reply instead.
 * @param {ChannelHost} host
 * @param {QuestionPromptRequest} req
 */
export async function sendQuestion(host, req) {
  const buttons = (req.options || []).map((o) => ({ text: o.label, data: req.questionId + ":" + o.index }));
  const data = await call(host, "POST", "/messages", { chat: req.chatId, text: req.text, reply_to: req.replyTo || null, buttons });
  return { messageId: String(data.id) };
}

/**
 * Optional (capability "questions"). Takes the buttons away and says how the question ended.
 * @param {ChannelHost} host
 * @param {QuestionUpdateRequest} req
 */
export async function updateQuestion(host, req) {
  await call(host, "PATCH", "/messages/" + encodeURIComponent(req.messageId), { chat: req.chatId, text: req.outcome, buttons: [] });
}

/**
 * Optional. The users the agent's heartbeat notifications go to.
 * @param {ChannelHost} host
 */
export async function notifyTargets(host) {
  const owner = String(host.config.owner_chat || "").trim();
  return owner ? [host.channel.id + ":" + owner] : [];
}

/**
 * Optional (capability "webhook", which the manifest above does not declare: add it to take
 * requests). Answers what the service sends to /webhooks/channel/notes_chat. Nobody has checked
 * who sent it, so check before believing it: a real service signs the body, and the signature is
 * verified over req.bodyBase64. This made-up one sends the bot's token back.
 * @param {ChannelHost} host
 * @param {WebhookRequest} req
 */
export async function onWebhook(host, req) {
  if (req.headers["x-notes-token"] !== String(host.config.bot_token || "")) return { status: 401, body: "bad token" };
  if (req.method !== "POST") return { status: 405, body: "POST only" };
  const m = JSON.parse(req.body);
  await host.deliver({
    chatId: String(m.chat),
    chatType: m.group ? "group" : "dm",
    messageId: String(m.id),
    senderId: String(m.from),
    senderName: String(m.name || ""),
    text: String(m.text || ""),
    mentionedSelf: Boolean(m.mentions_me),
  });
  // Returning nothing answers 200 with "{}".
}
