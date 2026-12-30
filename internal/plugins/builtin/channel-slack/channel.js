// Slack as a channel: Socket Mode for what comes in, the Web API for what goes out.
//
// A chat is "<team>:<channel>" for a direct message or the top level of a channel, and
// "<team>:<channel>/<thread_ts>" for a thread of a channel, so a thread's replies stay in it.
// A sender is "<team>:<user>": with the "slack:" prefix both are the contact IDs the Go runtime
// used, so contacts saved before Slack was a plugin still name the same people and channels.

const DEFAULT_BASE_URL = "https://slack.com/api";
const APPROVAL_APPROVE = "morph_approval_approve";
const APPROVAL_DENY = "morph_approval_deny";
const APPROVAL_VALUE = "ap:";
const QUESTION_ACTION = "morph_ask_";
const QUESTION_VALUE = "aq:";
const USER_CACHE_MS = 6 * 60 * 60 * 1000;
const RETRY_MAX_MS = 30000;
const SECTION_TEXT_LIMIT = 2900;

// Who the bot is, from auth.test.
const self = { userId: "", botId: "", teamId: "", user: "" };
// users.info and bots.info answers, by "<team>:<id>".
const identities = new Map();
// Direct message channels opened with conversations.open, by user ID.
const dmChannels = new Map();
// The timestamps of messages this bot posted, by channel: a thread under one answers the bot.
const sentMessages = new Map();
// Messages taken from the socket, by chat and timestamp. A mention comes as two events (message
// and app_mention) with one timestamp; the second finds the first here. A message stays in its
// chat's queue below until the runtime has taken it, whatever this map says.
const taken = new Map();
// One queue of deliveries per chat, so a chat's messages reach the runtime in order.
const queues = new Map();
// The chat each open approval and question was asked in, and a question's text.
const approvalChats = new Map();
const questions = new Map();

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

function botToken(host) {
  const token = configText(host, "bot_token");
  if (!token) throw new Error("slack bot_token is required");
  return token;
}

function retryBaseMs(host) {
  const ms = Number(host.config.delivery_retry_ms);
  return ms > 0 ? ms : 1000;
}

function retryMaxMs(host) {
  const ms = Number(host.config.delivery_retry_max_ms);
  return ms > 0 ? Math.min(ms, RETRY_MAX_MS) : RETRY_MAX_MS;
}

function setSelf(auth) {
  const nextTeam = String((auth && auth.team_id) || "");
  if (nextTeam && self.teamId && self.teamId !== nextTeam) {
    dmChannels.clear();
  }
  self.userId = String((auth && auth.user_id) || "");
  self.botId = String((auth && auth.bot_id) || "");
  self.teamId = nextTeam;
  self.user = String((auth && (auth.user || auth.user_id)) || "");
}

async function ensureWorkspace(host) {
  if (self.teamId) return self.teamId;
  const auth = await slackApi(host, "auth.test", {});
  setSelf(auth);
  if (!self.teamId) throw new Error("slack auth.test returned no team_id");
  return self.teamId;
}

// Calls a Web API method. `form` sends the arguments as a form (files.getUploadURLExternal reads
// no JSON); `token` is the app token for apps.connections.open and the bot token otherwise.
async function slackApi(host, method, args, opts = {}) {
  const token = opts.token || botToken(host);
  const headers = { Authorization: `Bearer ${token}` };
  let body = "";
  if (opts.form) {
    headers["Content-Type"] = "application/x-www-form-urlencoded";
    body = Object.keys(args || {})
      .map((key) => `${encodeURIComponent(key)}=${encodeURIComponent(String(args[key]))}`)
      .join("&");
  } else {
    headers["Content-Type"] = "application/json; charset=utf-8";
    body = JSON.stringify(args || {});
  }
  for (let attempt = 0; ; attempt++) {
    const res = await host.fetch(`${apiBase(host)}/${method}`, { method: "POST", headers, body });
    if (res.status === 429 && attempt < 2) {
      const after = Number((res.headers && (res.headers["retry-after"] || res.headers["Retry-After"])) || 1);
      await host.sleep(Math.min(Math.max(after, 1) * 1000, 30000));
      continue;
    }
    let parsed = null;
    try {
      parsed = res.text ? JSON.parse(res.text) : null;
    } catch (_) {}
    if (!res.ok || !parsed || parsed.ok !== true) {
      const reason = (parsed && parsed.error) || `HTTP ${res.status}`;
      const err = new Error(`slack ${method} failed: ${reason}`);
      err.slackError = parsed && parsed.error ? String(parsed.error) : "";
      err.status = res.status;
      throw err;
    }
    return parsed;
  }
}

// ---------------------------------------------------------------------------------------------
// Chats and targets
// ---------------------------------------------------------------------------------------------

function isUserId(id) {
  return /^[UW][A-Z0-9]+$/.test(id);
}

function isDirectChannel(id) {
  return String(id || "").startsWith("D");
}

function chatIdOf(team, channel, thread) {
  return thread ? `${team}:${channel}/${thread}` : `${team}:${channel}`;
}

// Reads "<team>:<id>", "<id>", each with or without the "slack:" prefix and a "/<thread_ts>".
// Every function that sends reads its chat with this, so that they all agree where a chat is.
function parseTarget(host, raw) {
  let value = String(raw || "").trim();
  if (value.toLowerCase().startsWith("slack:")) value = value.slice("slack:".length).trim();
  let thread = "";
  const slash = value.indexOf("/");
  if (slash >= 0) {
    thread = value.slice(slash + 1).trim();
    value = value.slice(0, slash).trim();
  }
  const parts = value.split(":").map((part) => part.trim());
  let team = "";
  let id = "";
  if (parts.length === 1) {
    id = parts[0];
  } else if (parts.length === 2) {
    team = parts[0];
    id = parts[1];
  }
  if (!id || (parts.length === 2 && !team) || parts.length > 2 || (slash >= 0 && !/^\d+\.\d+$/.test(thread))) {
    throw new Error(`invalid slack target: ${String(raw || "").trim() || "(empty)"}`);
  }
  if (team) {
    const allowedTeams = parseList(host.config.allowed_team_ids);
    if (allowedTeams.length > 0 && !allowedTeams.includes(team)) {
      throw new Error(`slack workspace ${team} is not in allowed_team_ids`);
    }
  }
  // A chat or person of another workspace is not this workspace's chat or person of the same ID.
  if (team && self.teamId && team !== self.teamId) {
    throw new Error(`slack target ${team}:${id} is not in this bot's workspace (${self.teamId})`);
  }
  return { team, id, thread };
}

// The channel to post in: the target's own, or the direct message channel of a user.
async function resolveChannel(host, target) {
  if (!isUserId(target.id)) return target.id;
  const key = `${self.teamId}:${target.id}`;
  if (dmChannels.has(key)) return dmChannels.get(key);
  const opened = await slackApi(host, "conversations.open", { users: target.id });
  const channel = opened.channel && opened.channel.id ? String(opened.channel.id) : "";
  if (!channel) throw new Error(`slack conversations.open returned no channel for ${target.id}`);
  dmChannels.set(key, channel);
  return channel;
}

async function destination(host, raw) {
  const target = parseTarget(host, raw);
  if (target.team || isUserId(target.id)) {
    const botTeam = await ensureWorkspace(host);
    if (target.team && target.team !== botTeam) {
      throw new Error(`slack target ${target.team}:${target.id} is not in this bot's workspace (${botTeam})`);
    }
  }
  return { channel: await resolveChannel(host, target), thread: target.thread };
}

function rememberSent(channel, ts) {
  if (!channel || !ts) return;
  let list = sentMessages.get(channel);
  if (!list) {
    list = [];
    sentMessages.set(channel, list);
  }
  list.push(ts);
  if (list.length > 500) list.splice(0, list.length - 500);
}

function sentByBot(channel, ts) {
  const list = sentMessages.get(channel);
  return Boolean(list && list.includes(ts));
}

// ---------------------------------------------------------------------------------------------
// Markdown to mrkdwn
// ---------------------------------------------------------------------------------------------

function escapeMrkdwn(text) {
  return text
    .replace(/&(?!(?:amp|lt|gt);)/g, "&amp;")
    .replace(/<(?:[@#!][^<>\s][^<>]*|https?:\/\/[^<>\s]+(?:\|[^<>]*)?|mailto:[^<>\s]+(?:\|[^<>]*)?)>|[<>]/g, (match) => {
      if (match.length > 1) return match;
      return match === "<" ? "&lt;" : "&gt;";
    });
}

function convertInline(text) {
  let out = text
    .split("\n")
    .map((line) => {
      const quote = /^(\s*)>\s?(.*)$/.exec(line);
      return quote ? `${quote[1]}\u0002${escapeMrkdwn(quote[2])}` : escapeMrkdwn(line);
    })
    .join("\n");
  out = out.replace(/!?\[([^\]\n]*)\]\(([^()\s]+)(?:\s+"[^"]*")?\)/g, (_, label, url) => {
    const clean = String(label).replace(/[<>|]/g, " ").trim();
    return clean ? `<${url}|${clean}>` : `<${url}>`;
  });
  out = out.replace(/^(\s*)#{1,6}\s+(.+?)\s*#*\s*$/gm, (_, indent, title) => `${indent}\u0001${title.replace(/\*\*|__/g, "")}\u0001`);
  out = out.replace(/^(\s*)[-*+]\s+/gm, "$1• ");
  out = out.replace(/\*\*([^*\n]+?)\*\*/g, "\u0001$1\u0001");
  out = out.replace(/(^|[^\w_])__([^_\n]+?)__(?![\w_])/g, "$1\u0001$2\u0001");
  out = out.replace(/(^|[^*\w])\*([^*\s][^*\n]*?)\*(?![*\w])/g, "$1_$2_");
  out = out.replace(/~~([^~\n]+?)~~/g, "~$1~");
  return out.replace(/\u0001/g, "*").replace(/\u0002/g, "> ");
}

// Turns the Markdown the agent writes into Slack's mrkdwn. Code is left as it is.
function toMrkdwn(markdown) {
  const text = String(markdown || "").replace(/\r\n/g, "\n");
  const pattern = /```[^\n`]*\n?([\s\S]*?)```|`[^`\n]+`/g;
  let out = "";
  let last = 0;
  let match;
  while ((match = pattern.exec(text)) !== null) {
    out += convertInline(text.slice(last, match.index));
    if (match[0].startsWith("```")) {
      out += "```\n" + match[1].replace(/\n$/, "") + "\n```";
    } else {
      out += match[0];
    }
    last = match.index + match[0].length;
  }
  return out + convertInline(text.slice(last));
}

function escapeInline(text) {
  return String(text || "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/`/g, "'");
}

function sectionBlock(text) {
  let body = String(text || "");
  if (body.length > SECTION_TEXT_LIMIT) body = body.slice(0, SECTION_TEXT_LIMIT) + "…";
  return { type: "section", text: { type: "mrkdwn", text: body || " " } };
}

function contextBlock(text) {
  return { type: "context", elements: [{ type: "mrkdwn", text: String(text || " ") }] };
}

function splitText(text, limit) {
  const str = String(text || "");
  const max = limit > 0 ? limit : 3500;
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

// ---------------------------------------------------------------------------------------------
// Reactions
// ---------------------------------------------------------------------------------------------

const EMOJI_NAMES = {
  "👍": "+1",
  "👎": "-1",
  "👀": "eyes",
  "❤": "heart",
  "😂": "joy",
  "🤣": "rolling_on_the_floor_laughing",
  "🎉": "tada",
  "🙏": "pray",
  "✅": "white_check_mark",
  "✔": "heavy_check_mark",
  "❌": "x",
  "🤔": "thinking_face",
  "🔥": "fire",
  "👏": "clap",
  "🙌": "raised_hands",
  "😄": "smile",
  "😀": "grinning",
  "🙂": "slightly_smiling_face",
  "😊": "blush",
  "😢": "cry",
  "😭": "sob",
  "😮": "open_mouth",
  "😱": "scream",
  "😡": "rage",
  "🚀": "rocket",
  "💯": "100",
  "⭐": "star",
  "✨": "sparkles",
  "👌": "ok_hand",
  "💪": "muscle",
  "🤝": "handshake",
  "👋": "wave",
  "⚠": "warning",
  "❓": "question",
  "❗": "exclamation",
  "💡": "bulb",
  "📝": "memo",
  "⏳": "hourglass_flowing_sand",
  "🐛": "bug",
  "☕": "coffee",
  "🫡": "saluting_face",
  "😅": "sweat_smile",
  "😎": "sunglasses",
  "🥳": "partying_face",
  "💔": "broken_heart",
  "😴": "sleeping",
};

// A reaction's name as reactions.add takes it: a Unicode emoji by its Slack name, ":name:" and
// "name" as the name. Skin tones and variation selectors are dropped.
function reactionName(raw) {
  let value = String(raw || "").trim();
  if (!value) throw new Error("slack reaction emoji is required");
  const wrapped = /^:([^:\s]+)(?:::skin-tone-\d)?:$/.exec(value);
  if (wrapped) value = wrapped[1];
  if (/^[A-Za-z0-9_+\-']+$/.test(value)) return value.toLowerCase();
  const bare = value.replace(/[\uFE0E\uFE0F\u200D]|\uD83C[\uDFFB-\uDFFF]/g, "");
  if (EMOJI_NAMES[bare]) return EMOJI_NAMES[bare];
  throw new Error(`slack has no reaction name for ${value}; use a Slack emoji name such as "eyes"`);
}

// ---------------------------------------------------------------------------------------------
// Messages that come in
// ---------------------------------------------------------------------------------------------

async function lookupIdentity(host, team, id, isBot) {
  const key = `${team}:${id}`;
  const cached = identities.get(key);
  if (cached && cached.expires > Date.now()) return cached;
  const entry = { userId: isBot ? "" : id, username: "", name: "", expires: Date.now() + USER_CACHE_MS };
  try {
    if (isBot) {
      const res = await slackApi(host, "bots.info", { bot: id }, { form: true });
      const bot = res.bot || {};
      entry.userId = bot.user_id ? String(bot.user_id) : "";
      entry.name = bot.name ? String(bot.name) : "";
    } else {
      const res = await slackApi(host, "users.info", { user: id }, { form: true });
      const user = res.user || {};
      const profile = user.profile || {};
      entry.username = user.name ? String(user.name) : "";
      entry.name = String(profile.display_name || profile.real_name || user.real_name || user.name || "");
    }
  } catch (err) {
    // The message is still answered, under the sender's ID; the lookup is tried again soon.
    console.warn(`slack sender lookup failed for ${id}:`, err && err.message ? err.message : err);
    entry.expires = Date.now() + 60000;
  }
  identities.set(key, entry);
  return entry;
}

function mentionedUsers(text) {
  const out = [];
  const pattern = /<@([A-Z0-9]+)(?:\|[^>]+)?>/g;
  let match;
  while ((match = pattern.exec(text)) !== null) {
    if (!out.includes(match[1])) out.push(match[1]);
  }
  return out;
}

function stripSelfMention(text) {
  if (!self.userId) return text.trim();
  return text
    .replace(new RegExp(`<@${self.userId}(?:\\|[^>]+)?>`, "g"), " ")
    .replace(/[ \t]+/g, " ")
    .trim();
}

function mediaOf(files) {
  const out = [];
  const seen = new Set();
  for (const file of Array.isArray(files) ? files : []) {
    if (!file) continue;
    const id = file.id ? String(file.id) : "";
    const url = String(file.url_private_download || file.url_private || "");
    const needsInfo = Boolean(id) && (file.file_access === "check_file_info" || file.mode === "file_access");
    if (!url && !needsInfo) continue;
    const key = id || url;
    if (seen.has(key)) continue;
    seen.add(key);
    const mime = String(file.mimetype || "").toLowerCase().split(";")[0].trim();
    let kind = "file";
    if (mime.startsWith("image/")) kind = "image";
    else if (file.subtype === "slack_audio") kind = "voice";
    else if (mime.startsWith("audio/")) kind = "audio";
    out.push({
      id,
      url,
      kind,
      name: String(file.name || file.title || "slack_file"),
      mimeType: mime,
      size: Number(file.size || 0),
    });
  }
  return out;
}

function isOwner(host, team, user) {
  const owners = parseList(host.config.owner_user_ids);
  return owners.includes(user) || owners.includes(`${team}:${user}`);
}

function teamAndChannelAllowed(host, team, channel) {
  const teams = parseList(host.config.allowed_team_ids);
  if (teams.length > 0 && !teams.includes(team)) return false;
  const channels = parseList(host.config.allowed_channel_ids);
  // A thread has its channel's ID, so it is allowed when its channel is.
  return channels.length === 0 || channels.includes(channel);
}

// Hands the runtime a message until it takes it. The socket envelope was acknowledged when it
// came, so Slack will not send the message again: a delivery that fails is tried again here,
// with a wait that grows to half a minute, for as long as the plugin runs.
async function deliverUntilTaken(host, event) {
  let wait = retryBaseMs(host);
  const maxWait = retryMaxMs(host);
  for (let attempt = 1; ; attempt++) {
    try {
      await host.deliver(event);
      return;
    } catch (err) {
      console.warn(
        `slack message ${event.messageId} in ${event.chatId} was not taken (attempt ${attempt}), retrying in ${wait}ms:`,
        err && err.message ? err.message : err
      );
      await host.sleep(wait);
      wait = Math.min(wait * 2, maxWait);
    }
  }
}

function enqueue(chatId, job) {
  const previous = queues.get(chatId) || Promise.resolve();
  const next = previous.then(job).catch((err) => {
    console.error("slack inbound error:", err && err.stack ? err.stack : err);
  });
  queues.set(chatId, next);
  next.then(() => {
    if (queues.get(chatId) === next) queues.delete(chatId);
  });
}

function handleEvent(host, payload) {
  const ev = payload && payload.event;
  if (!ev || (ev.type !== "message" && ev.type !== "app_mention")) return;
  const subtype = String(ev.subtype || "");
  if (subtype && subtype !== "bot_message" && subtype !== "file_share" && subtype !== "thread_broadcast") return;

  const botId = ev.bot_id ? String(ev.bot_id) : "";
  const fromBot = subtype === "bot_message" || botId !== "";
  const user = ev.user ? String(ev.user) : "";
  if ((fromBot && !botId) || (!fromBot && !user)) return;
  if ((self.userId && user === self.userId) || (self.botId && botId === self.botId)) return;

  const channel = ev.channel ? String(ev.channel) : "";
  const ts = ev.ts ? String(ev.ts) : "";
  if (!channel || !ts) return;
  const auths = Array.isArray(payload.authorizations) ? payload.authorizations : [];
  const team = String(payload.team_id || ev.team || (auths[0] && auths[0].team_id) || self.teamId || "");
  if (!team) {
    console.warn(`slack event ${payload.event_id || ts} has no team_id; ignored`);
    return;
  }
  if (!teamAndChannelAllowed(host, team, channel)) return;

  const channelType = String(ev.channel_type || "").toLowerCase();
  const direct = channelType ? channelType === "im" : isDirectChannel(channel);
  const rawText = String(ev.text || "").trim();
  const media = mediaOf(ev.files);
  if (!rawText && media.length === 0) return;

  const mentions = mentionedUsers(rawText);
  const mentionedSelf = ev.type === "app_mention" || Boolean(self.userId && mentions.includes(self.userId));
  if (!direct) {
    // In a channel, a message that starts by naming somebody else is theirs, and a bot is
    // answered only when it names this one.
    if (mentions.length > 0 ? mentions[0] !== self.userId : fromBot) return;
  }

  const threadTs = ev.thread_ts && String(ev.thread_ts) !== ts ? String(ev.thread_ts) : "";
  const chatId = chatIdOf(team, channel, direct ? "" : threadTs);
  const takenKey = `${chatId}\n${ts}`;
  if (taken.has(takenKey)) return;
  taken.set(takenKey, Date.now());
  if (taken.size > 4096) {
    const cutoff = Date.now() - 60 * 60 * 1000;
    for (const [key, at] of taken) {
      if (at < cutoff) taken.delete(key);
    }
  }

  const repliedToSelf = Boolean(
    threadTs && ((self.userId && String(ev.parent_user_id || "") === self.userId) || sentByBot(channel, threadTs))
  );
  const sentAt = Number(ts) > 0 ? new Date(Number(ts) * 1000).toISOString().replace(/\.\d{3}Z$/, "Z") : "";

  enqueue(chatId, async () => {
    const identity = await lookupIdentity(host, team, fromBot ? botId : user, fromBot);
    const senderUser = fromBot ? identity.userId || botId : user;
    await deliverUntilTaken(host, {
      mode: "chat",
      chatId,
      chatType: direct ? "dm" : "group",
      guildId: team,
      messageId: ts,
      replyTo: threadTs,
      senderId: `${team}:${senderUser}`,
      senderName: identity.name || identity.username || senderUser,
      senderUsername: identity.username,
      senderIsBot: fromBot,
      senderIsOwner: !fromBot && isOwner(host, team, user),
      text: direct ? rawText : stripSelfMention(rawText),
      mentionedSelf,
      repliedToSelf,
      sentAt,
      media,
    });
  });
}

// A press of a button: an approval's Approve or Deny, or a question's choice.
async function handleInteractive(host, payload) {
  if (!payload || payload.type !== "block_actions") return;
  const team = String((payload.team && payload.team.id) || (payload.user && payload.user.team_id) || self.teamId || "");
  const user = payload.user && payload.user.id ? String(payload.user.id) : "";
  const channel = String((payload.channel && payload.channel.id) || (payload.container && payload.container.channel_id) || "");
  if (!user || !channel || !teamAndChannelAllowed(host, team, channel)) return;
  const message = payload.message || {};
  const threadTs = message.thread_ts && message.thread_ts !== message.ts ? String(message.thread_ts) : "";
  const pressedIn = chatIdOf(team, channel, isDirectChannel(channel) ? "" : threadTs);

  for (const action of Array.isArray(payload.actions) ? payload.actions : []) {
    const actionId = String((action && action.action_id) || "");
    const value = String((action && action.value) || "").trim();
    if ((actionId === APPROVAL_APPROVE || actionId === APPROVAL_DENY) && value.startsWith(APPROVAL_VALUE)) {
      const rest = value.slice(APPROVAL_VALUE.length);
      const colon = rest.indexOf(":");
      const decision = colon > 0 ? rest.slice(0, colon) : "";
      const approvalId = colon > 0 ? rest.slice(colon + 1).trim() : "";
      if (!approvalId || (decision !== "a" && decision !== "d")) continue;
      const askedIn = approvalChats.get(approvalId) || pressedIn;
      const askedTarget = parseTarget(host, askedIn);
      if ((askedTarget.team && askedTarget.team !== team) || askedTarget.id !== channel) return;
      await host.deliverApproval({ approvalId, userId: `${team}:${user}`, chatId: askedIn, approved: decision === "a" });
      return;
    }
    if (actionId.startsWith(QUESTION_ACTION) && value.startsWith(QUESTION_VALUE)) {
      const rest = value.slice(QUESTION_VALUE.length);
      const colon = rest.lastIndexOf(":");
      const questionId = colon > 0 ? rest.slice(0, colon).trim() : "";
      const optionIndex = colon > 0 ? Number(rest.slice(colon + 1)) : NaN;
      if (!questionId || !Number.isInteger(optionIndex) || optionIndex < 0) continue;
      const asked = questions.get(questionId);
      const askedIn = asked ? asked.chatId : pressedIn;
      const askedTarget = parseTarget(host, askedIn);
      if ((askedTarget.team && askedTarget.team !== team) || askedTarget.id !== channel) return;
      const result = await host.deliverQuestion({ questionId, optionIndex, userId: `${team}:${user}`, chatId: askedIn });
      if (!result || !result.answered) console.info(`slack question ${questionId} is closed`);
      return;
    }
  }
}

async function postMessage(host, chatId, body) {
  const dest = await destination(host, chatId);
  const args = { channel: dest.channel, unfurl_links: false, ...body };
  if (dest.thread) args.thread_ts = dest.thread;
  const res = await slackApi(host, "chat.postMessage", args);
  const ts = res.ts ? String(res.ts) : "";
  rememberSent(dest.channel, ts);
  return { messageId: ts };
}

function approvalBlocks(text, approvalId) {
  return [
    sectionBlock(text || "Approval required."),
    {
      type: "actions",
      elements: [
        {
          type: "button",
          text: { type: "plain_text", text: "Approve" },
          style: "primary",
          action_id: APPROVAL_APPROVE,
          value: `${APPROVAL_VALUE}a:${approvalId}`,
        },
        {
          type: "button",
          text: { type: "plain_text", text: "Deny" },
          style: "danger",
          action_id: APPROVAL_DENY,
          value: `${APPROVAL_VALUE}d:${approvalId}`,
        },
      ],
    },
  ];
}

function questionText(req) {
  let text = toMrkdwn(String(req.text || "").trim());
  const options = Array.isArray(req.options) ? req.options : [];
  options.forEach((option, i) => {
    text += `${i === 0 ? "\n" : ""}\n${i + 1}. *${escapeInline(option.label)}*`;
    if (option.description) text += ` - ${escapeInline(option.description)}`;
  });
  return text;
}

export default {
  async run(host) {
    host.setStatus({ state: "connecting" });
    const bot = configText(host, "bot_token");
    const app = configText(host, "app_token");
    if (!bot || !app) {
      host.setStatus({
        state: "not_configured",
        detail: `Slack needs ${[!bot && "bot_token", !app && "app_token"].filter(Boolean).join(" and ")}.`,
      });
      return { retryAfterMs: 60000 };
    }

    let auth;
    let opened;
    try {
      auth = await slackApi(host, "auth.test", {});
      opened = await slackApi(host, "apps.connections.open", {}, { token: app });
    } catch (err) {
      const reason = err && err.slackError ? err.slackError : "";
      if (["invalid_auth", "not_authed", "account_inactive", "token_revoked", "not_allowed_token_type"].includes(reason)) {
        host.setStatus({ state: "offline", detail: `Slack refused the token: ${reason}.` });
        return { retryAfterMs: 60000 };
      }
      throw err;
    }
    setSelf(auth);
    const url = String(opened.url || "");
    if (!/^wss?:\/\//.test(url)) throw new Error("slack apps.connections.open returned no socket URL");

    const ws = await host.openWebSocket(url);
    host.setStatus({ state: "online", account: "@" + self.user });
    for await (const frame of ws) {
      if (typeof frame !== "string") continue;
      let envelope;
      try {
        envelope = JSON.parse(frame);
      } catch (_) {
        continue;
      }
      // Acknowledged at once, before anything is done with it: Slack sends an envelope again
      // when its acknowledgement is late.
      if (envelope.envelope_id) await ws.send({ envelope_id: String(envelope.envelope_id) });
      if (envelope.type === "disconnect") {
        // Slack is about to close this connection; a new one is opened straight away.
        await ws.close(1000, "disconnect requested").catch(() => {});
        return { retryAfterMs: 200 };
      }
      if (envelope.type === "events_api") {
        try {
          handleEvent(host, envelope.payload);
        } catch (err) {
          console.error("slack event error:", err && err.stack ? err.stack : err);
        }
      } else if (envelope.type === "interactive") {
        handleInteractive(host, envelope.payload).catch((err) =>
          console.error("slack interactive error:", err && err.stack ? err.stack : err)
        );
      }
    }
    return { retryAfterMs: 1000 };
  },

  async sendText(host, req) {
    return postMessage(host, req.chatId, { text: toMrkdwn(req.text), mrkdwn: true });
  },

  async editText(host, req) {
    const dest = await destination(host, req.chatId);
    await slackApi(host, "chat.update", { channel: dest.channel, ts: String(req.messageId), text: toMrkdwn(req.text) });
  },

  async deleteMessage(host, req) {
    const dest = await destination(host, req.chatId);
    await slackApi(host, "chat.delete", { channel: dest.channel, ts: String(req.messageId) });
  },

  async addReaction(host, req) {
    const dest = await destination(host, req.chatId);
    try {
      await slackApi(host, "reactions.add", {
        channel: dest.channel,
        timestamp: String(req.messageId),
        name: reactionName(req.emoji),
      });
    } catch (err) {
      if (err && err.slackError === "already_reacted") return;
      throw err;
    }
  },

  async fetchMedia(host, item) {
    let url = String(item.url || "");
    if (!url && item.id) {
      const info = await slackApi(host, "files.info", { file: String(item.id) }, { form: true });
      const file = info.file || {};
      url = String(file.url_private_download || file.url_private || "");
    }
    if (!url) throw new Error("slack file has no download URL");
    return host.downloadToCache(url, {
      headers: { Authorization: `Bearer ${botToken(host)}` },
      fileName: item.name || "slack_file",
      maxBytes: host.channel.maxFileBytes,
    });
  },

  // The external upload flow: ask for an upload URL, send the file's bytes to it, then tell Slack
  // which chat the file is for.
  async sendFile(host, req) {
    const dest = await destination(host, req.target || req.chatId);
    const name = String(req.name || "attachment");
    const size = Number(req.size || 0);
    if (!(size > 0)) throw new Error("slack file upload needs the file's size");
    const ticket = await slackApi(host, "files.getUploadURLExternal", { filename: name, length: size }, { form: true });
    if (!ticket.upload_url || !ticket.file_id) throw new Error("slack files.getUploadURLExternal returned no upload URL");
    const uploaded = await host.uploadFile(String(ticket.upload_url), {
      method: "POST",
      filePath: req.path,
      contentType: req.mimeType || "application/octet-stream",
    });
    if (!uploaded.ok) throw new Error(`slack file upload failed (${uploaded.status})`);
    const complete = { files: [{ id: String(ticket.file_id), title: name }], channel_id: dest.channel };
    if (dest.thread) complete.thread_ts = dest.thread;
    if (req.caption) complete.initial_comment = toMrkdwn(req.caption);
    await slackApi(host, "files.completeUploadExternal", complete);
  },

  async sendProactive(host, req) {
    const target = req.target || req.peerId;
    for (const part of splitText(req.text, host.channel.maxTextLength)) {
      await postMessage(host, target, { text: toMrkdwn(part), mrkdwn: true });
    }
  },

  // Heartbeat notifications go to the owners; without owners, to the allowed channels.
  notifyTargets(host) {
    const owners = parseList(host.config.owner_user_ids);
    const targets = owners.length > 0 ? owners : parseList(host.config.allowed_channel_ids);
    return targets.map((id) => `slack:${id}`);
  },

  async sendApproval(host, req) {
    const text = toMrkdwn(req.text);
    approvalChats.set(req.approvalId, req.chatId);
    return postMessage(host, req.chatId, { text, blocks: approvalBlocks(text, req.approvalId) });
  },

  async updateApproval(host, req) {
    approvalChats.delete(req.approvalId);
    const dest = await destination(host, req.chatId);
    const text = toMrkdwn(req.outcome || (req.approved ? "Approved." : "Denied."));
    await slackApi(host, "chat.update", { channel: dest.channel, ts: String(req.messageId), text, blocks: [sectionBlock(text)] });
  },

  async sendQuestion(host, req) {
    const text = questionText(req);
    const options = Array.isArray(req.options) ? req.options : [];
    const blocks = [sectionBlock(text)];
    if (options.length > 0) {
      blocks.push({
        type: "actions",
        elements: options.map((option) => ({
          type: "button",
          text: { type: "plain_text", text: String(option.label).slice(0, 75) },
          action_id: `${QUESTION_ACTION}${option.index}`,
          value: `${QUESTION_VALUE}${req.questionId}:${option.index}`,
        })),
      });
    }
    let hint = "Reply with your answer.";
    if (options.length > 0) hint = req.choicesOnly ? "Choose one." : "Choose one, or reply with your own answer.";
    blocks.push(contextBlock(hint));
    questions.set(req.questionId, { chatId: req.chatId, text: toMrkdwn(String(req.text || "").trim()) });
    return postMessage(host, req.chatId, { text, blocks });
  },

  async updateQuestion(host, req) {
    const asked = questions.get(req.questionId);
    questions.delete(req.questionId);
    const dest = await destination(host, req.chatId);
    const text = (asked && asked.text) || "Question";
    await slackApi(host, "chat.update", {
      channel: dest.channel,
      ts: String(req.messageId),
      text,
      blocks: [sectionBlock(text), contextBlock(escapeInline(req.outcome || ""))],
    });
  },
};
