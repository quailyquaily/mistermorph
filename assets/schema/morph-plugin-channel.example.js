// @ts-check
// A channel module to start from: the two required functions and three common optional ones of
// the interface (morph-plugin-channel.d.ts), against a made-up HTTP messaging service that is
// asked for new messages again and again. Copy it to your plugin as channel.js, declare it in
// the manifest, and put your service's requests in place of these:
//
//   "channel": {
//     "id": "notes_chat",
//     "entry": "channel.js",
//     "contact_prefixes": ["noteschat:"],
//     "max_text_length": 4000,
//     "capabilities": ["dm", "group", "edit", "typing"]
//   },
//   "config": [
//     { "key": "server_url", "type": "string", "required": true },
//     { "key": "bot_token", "type": "secret", "required": true }
//   ]
//
// Run it while you write it with: morph plugins channel ./my-plugin --set bot_token=...
//
// The three login functions at the end are for a service whose token is not typed but got by
// signing in. Leave them out otherwise. With them, the manifest's channel says so, and names the
// settings a sign-in fills:
//
//   "channel": { ..., "login": { "mode": "code", "secret_key": "bot_token", "account_key": "account" } },
//   "config": [ ..., { "key": "account", "type": "string" } ]
//
// Sign an installed plugin in with: morph plugins login my-plugin

/** @typedef {import("./morph-plugin-channel").ChannelHost} ChannelHost */
/** @typedef {import("./morph-plugin-channel").SendTextRequest} SendTextRequest */
/** @typedef {import("./morph-plugin-channel").EditTextRequest} EditTextRequest */
/** @typedef {import("./morph-plugin-channel").TypingRequest} TypingRequest */
/** @typedef {import("./morph-plugin-channel").Host} Host */
/** @typedef {import("./morph-plugin-channel").LoginPollRequest} LoginPollRequest */
/** @typedef {import("./morph-plugin-channel").LoginPollResult} LoginPollResult */

/**
 * One request to the service. A status outside 200-299 is an error.
 * @param {Host} host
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
      await host.deliver({
        chatId: String(m.chat),
        chatType: m.group ? "group" : "dm",
        messageId: String(m.id),
        senderId: String(m.from),
        senderName: String(m.name || ""),
        text: String(m.text || ""),
        // In a group the agent answers only when it is addressed: say when it is.
        mentionedSelf: Boolean(m.mentions_me),
      });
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
 * Optional. The users the agent's heartbeat notifications go to.
 * @param {ChannelHost} host
 */
export async function notifyTargets(host) {
  const owner = String(host.config.owner_chat || "").trim();
  return owner ? [host.channel.id + ":" + owner] : [];
}

/**
 * Optional (the manifest's channel.login). Starts a sign-in: here the service gives a link to
 * open and a code to type there. What loginPoll needs to go on is returned as `state`; the
 * runtime keeps it and never shows it.
 * @param {Host} host
 */
export async function loginStart(host) {
  const data = await call(host, "POST", "/login/start", {});
  return {
    state: { ticket: String(data.ticket) },
    authUrl: String(data.url),
    userCode: String(data.code),
    expiresInSec: Number(data.expires_in) || 300,
  };
}

/**
 * Optional (required with loginStart). Called again and again until the sign-in ends. With
 * "confirmed" it hands over the credentials: the runtime saves them as the plugin's settings.
 * @param {Host} host
 * @param {LoginPollRequest} req
 * @returns {Promise<LoginPollResult>}
 */
export async function loginPoll(host, req) {
  const data = await call(host, "POST", "/login/poll", { ticket: req.state.ticket, code: req.verifyCode || null });
  if (data.status === "pending") return { status: "wait" };
  if (data.status === "code_required") return { status: "need_code", message: "Type the code the service sent you." };
  if (data.status === "expired") return { status: "expired" };
  if (data.status !== "ok") return { status: "error", message: String(data.error || "The sign-in failed.") };
  return { status: "confirmed", account: String(data.name), secrets: { bot_token: String(data.token) } };
}

/**
 * Optional. Signs out at the service; the runtime then clears the saved token and account.
 * @param {Host} host
 */
export async function loginLogout(host) {
  await call(host, "POST", "/logout", {});
}
