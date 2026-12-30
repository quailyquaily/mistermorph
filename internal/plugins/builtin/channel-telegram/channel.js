// Telegram Bot API channel: long polling with getUpdates, private chats, groups and forum topics.
//
// A chat is named "<chat_id>", and a forum topic "<chat_id>/<message_thread_id>": every function
// that sends reads a chat id that way (parseChat), so a reply stays in the topic it answers.

const DEFAULT_BASE_URL = "https://api.telegram.org";
const DEFAULT_POLL_TIMEOUT_SECONDS = 30;
const TEXT_LIMIT = 4000;
const CAPTION_LIMIT = 1024;
const CALLBACK_DATA_LIMIT = 64;
const QUOTE_LIMIT = 2000;
// An update whose handling keeps failing is tried this many times before it is given up, so that
// one bad update cannot stop the channel for good.
const UPDATE_ATTEMPTS = 5;
const BARE_REPLY_TEXT =
  "Please read the quoted message, and proceed according to the previous context, or your understanding, in the same language.";
const QUESTION_CLOSED_TEXT = "This question is closed.";

const BOT_COMMANDS = [
  { command: "help", description: "Show available commands" },
  { command: "id", description: "Show this chat's and your IDs" },
  { command: "models", description: "Inspect or change the active model" },
  { command: "skills", description: "Show loaded skills" },
  { command: "ctx", description: "Show or compact context usage" },
  { command: "workspace", description: "Show or change the workspace" },
  { command: "think", description: "Run a task with extra reasoning" },
  { command: "clear", description: "Clear conversation history" },
  { command: "stop", description: "Stop the running task in this chat" },
];
// Commands this bot answers in a group without "@bot" after them.
const OWN_COMMANDS = new Set([...BOT_COMMANDS.map((c) => c.command), "reset", "approve", "deny"]);

// The emoji Telegram takes as a reaction (ReactionTypeEmoji).
const REACTION_EMOJIS = [
  "👍", "👎", "❤", "🔥", "🥰", "👏", "😁", "🤔", "🤯", "😱", "🤬", "😢", "🎉", "🤩", "🤮", "💩",
  "🙏", "👌", "🕊", "🤡", "🥱", "🥴", "😍", "🐳", "❤️‍🔥", "🌚", "🌭", "💯", "🤣", "⚡", "🍌", "🏆",
  "💔", "🤨", "😐", "🍓", "🍾", "💋", "🖕", "😈", "😴", "😭", "🤓", "👻", "👨‍💻", "👀", "🎃", "🙈",
  "😇", "😨", "🤝", "✍", "🤗", "🫡", "🎅", "🎄", "☃", "💅", "🤪", "🗿", "🆒", "💘", "🙉", "🦄",
  "😘", "💊", "🙊", "😎", "👾", "🤷‍♂️", "🤷", "🤷‍♀️", "😡",
];
// Emoji the agent may pick that Telegram has no reaction for, and the nearest one it has.
const REACTION_ALIASES = { "😂": "🤣", "✅": "👌", "👍🏻": "👍", "🙂": "😁", "😊": "🥰", "😀": "😁", "🚀": "🔥", "👋": "🤝" };
const reactionByKey = new Map();
for (const emoji of REACTION_EMOJIS) reactionByKey.set(reactionKey(emoji), emoji);

// Kinds of message the bot cannot read. A message with one of these and nothing readable is
// answered as unsupported; a message with none of them and no text is a service event.
const UNREADABLE_FIELDS = [
  "video", "animation", "video_note", "contact", "location", "venue", "poll", "dice", "game", "story", "invoice", "paid_media",
];
const IMAGE_EXTENSIONS = new Set(["jpg", "jpeg", "png", "gif", "webp", "bmp"]);

let me = null; // { id, username } of the bot, from getMe
let dmChats = null; // username (lower case, no "@") -> private chat id, kept in storage
const promptTexts = new Map(); // "<chat>\n<message id>" -> the text of a question that was asked

// ---------------------------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------------------------

function botToken(host) {
  return String(host.config.bot_token || "").trim();
}

function apiBase(host) {
  return String(host.config.base_url || DEFAULT_BASE_URL).trim().replace(/\/+$/, "") || DEFAULT_BASE_URL;
}

function parseIdList(raw) {
  const out = [];
  for (const part of String(raw === undefined || raw === null ? "" : raw).split(/[\s,;]+/)) {
    const id = part.trim().replace(/^tg:/i, "");
    if (id && !out.includes(id)) out.push(id);
  }
  return out;
}

function pollTimeoutSeconds(host) {
  const n = Math.floor(Number(host.config.poll_timeout_seconds));
  if (!Number.isFinite(n) || n <= 0) return DEFAULT_POLL_TIMEOUT_SECONDS;
  return Math.min(60, Math.max(1, n));
}

function chatAllowed(host, baseChatId) {
  const allowed = parseIdList(host.config.allowed_chat_ids);
  return allowed.length === 0 || allowed.includes(String(baseChatId));
}

// scrub takes the bot token out of a message: it is part of every request's address.
function scrub(host, text) {
  const token = botToken(host);
  const str = String(text === undefined || text === null ? "" : text);
  return token ? str.split(token).join("[REDACTED]") : str;
}

// ---------------------------------------------------------------------------------------------
// Bot API
// ---------------------------------------------------------------------------------------------

function apiResult(method, status, text) {
  let parsed = null;
  try {
    parsed = text ? JSON.parse(text) : null;
  } catch (_) {}
  if (status >= 200 && status < 300 && parsed && parsed.ok) return parsed.result;
  const description =
    parsed && parsed.description ? String(parsed.description) : String(text || "").slice(0, 300) || `HTTP ${status}`;
  const err = new Error(`Telegram ${method} failed (${status}): ${description}`);
  err.status = parsed && parsed.error_code ? Number(parsed.error_code) : status;
  err.description = description;
  err.retryAfter = parsed && parsed.parameters ? Number(parsed.parameters.retry_after) || 0 : 0;
  throw err;
}

async function apiOnce(host, method, params, timeoutMs) {
  const token = botToken(host);
  if (!token) throw new Error("telegram bot_token is not set");
  const res = await host.fetch(`${apiBase(host)}/bot${token}/${method}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(params || {}),
    timeoutMs,
  });
  return apiResult(method, res.status, res.text);
}

// api calls a Bot API method and waits out a short flood limit (HTTP 429) once or twice.
async function api(host, method, params) {
  for (let attempt = 0; ; attempt++) {
    try {
      return await apiOnce(host, method, params);
    } catch (err) {
      if (err && err.status === 429 && attempt < 2 && err.retryAfter <= 20) {
        await host.sleep(Math.max(1, err.retryAfter) * 1000);
        continue;
      }
      throw err;
    }
  }
}

function isEntityParseError(err) {
  const d = String((err && err.description) || "").toLowerCase();
  return Boolean(err && err.status === 400 && (d.includes("can't parse entities") || d.includes("can't parse entity")));
}

function isNotModified(err) {
  return Boolean(err && err.status === 400 && String(err.description || "").toLowerCase().includes("message is not modified"));
}

// ---------------------------------------------------------------------------------------------
// Chats
// ---------------------------------------------------------------------------------------------

function chatIdOf(message) {
  const base = String(message.chat.id);
  if (message.is_topic_message && message.message_thread_id) return `${base}/${message.message_thread_id}`;
  return base;
}

function numericId(raw) {
  const n = Number(raw);
  return /^-?\d+$/.test(raw) && Number.isSafeInteger(n) ? n : raw;
}

// parseChat reads "<chat>", "<chat>/<thread>" or "@username", with or without "tg:" before it.
async function parseChat(host, raw) {
  let value = String(raw === undefined || raw === null ? "" : raw).trim();
  if (value.toLowerCase().startsWith("tg:")) value = value.slice(3).trim();
  if (!value) throw new Error("telegram chat id is required");
  if (value.startsWith("@")) {
    const username = value.slice(1).toLowerCase();
    const known = (await loadDmChats(host))[username];
    // A person's private chat is known once they have written to the bot. A name that is not
    // known is given to Telegram as it is, which finds a public group or channel by it.
    if (!known) return { chatId: "@" + username, base: "@" + username, threadId: 0 };
    return { chatId: numericId(String(known)), base: String(known), threadId: 0 };
  }
  const m = /^(-?\d+)(?:\/(\d+))?$/.exec(value);
  if (!m) throw new Error(`invalid telegram chat id: ${value}`);
  return { chatId: numericId(m[1]), base: m[1], threadId: m[2] ? Number(m[2]) : 0 };
}

// target is the chat a request is sent to, as the fields of a Bot API call.
async function target(host, raw) {
  const chat = await parseChat(host, raw);
  const fields = { chat_id: chat.chatId };
  if (chat.threadId > 0) fields.message_thread_id = chat.threadId;
  return fields;
}

function replyParameters(replyTo) {
  const id = Number(replyTo);
  if (!replyTo || !Number.isSafeInteger(id) || id <= 0) return undefined;
  return { message_id: id, allow_sending_without_reply: true };
}

async function loadDmChats(host) {
  if (!dmChats) {
    const stored = await host.storage.get("dm_chats");
    dmChats = stored && typeof stored === "object" ? stored : {};
  }
  return dmChats;
}

async function rememberDmChat(host, username, chatId) {
  if (!username) return;
  const known = await loadDmChats(host);
  if (String(known[username]) === String(chatId)) return;
  known[username] = String(chatId);
  await host.storage.set("dm_chats", known);
}

// ---------------------------------------------------------------------------------------------
// Markdown to Telegram HTML
// ---------------------------------------------------------------------------------------------

function escapeHtml(text) {
  return String(text).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function escapeAttr(text) {
  return escapeHtml(text).replace(/"/g, "&quot;");
}

function allowedHref(href) {
  return /^(https?:\/\/|tg:\/\/|mailto:)/i.test(href);
}

function isWordChar(ch) {
  return ch !== undefined && /[0-9A-Za-z\u00C0-\uFFFF]/.test(ch);
}

// closingDelimiter finds where an emphasis that opens at `from` closes: the delimiter after a
// character that is not a space, on the same line.
function closingDelimiter(src, from, delim) {
  let at = from;
  for (;;) {
    const end = src.indexOf(delim, at);
    if (end < 0) return -1;
    if (end > from && !/\s/.test(src[end - 1]) && src[end - 1] !== "\\") return end;
    at = end + 1;
  }
}

function matchLink(src, i) {
  const close = src.indexOf("](", i);
  if (close < 0) return null;
  const label = src.slice(i + 1, close);
  if (!label || label.includes("\n") || label.includes("[")) return null;
  let depth = 0;
  for (let j = close + 2; j < src.length; j++) {
    const ch = src[j];
    if (ch === "\n" || ch === " ") return null;
    if (ch === "(") depth++;
    if (ch === ")") {
      if (depth === 0) {
        const href = src.slice(close + 2, j);
        return href ? { label, href, end: j + 1 } : null;
      }
      depth--;
    }
  }
  return null;
}

// renderInline turns one line of Markdown into Telegram HTML: code, links, bold, italic and
// strikethrough. Anything it does not take for markup stays as written.
function renderInline(src, inLink) {
  let out = "";
  let plain = "";
  const flush = () => {
    out += escapeHtml(plain);
    plain = "";
  };
  let i = 0;
  while (i < src.length) {
    const ch = src[i];
    if (ch === "\\" && i + 1 < src.length && /[\\`*_{}\[\]()#+\-.!~>|]/.test(src[i + 1])) {
      plain += src[i + 1];
      i += 2;
      continue;
    }
    if (ch === "`") {
      let n = 1;
      while (src[i + n] === "`") n++;
      const fence = "`".repeat(n);
      const end = src.indexOf(fence, i + n);
      if (end > i + n) {
        flush();
        out += `<code>${escapeHtml(src.slice(i + n, end))}</code>`;
        i = end + n;
        continue;
      }
      plain += fence;
      i += n;
      continue;
    }
    if (ch === "h" && !isWordChar(src[i - 1])) {
      // An address written out stays as it is: its underscores and stars are not emphasis.
      const url = /^https?:\/\/[^\s<>]+/.exec(src.slice(i));
      if (url) {
        plain += url[0];
        i += url[0].length;
        continue;
      }
    }
    if (ch === "[" && !inLink) {
      const link = matchLink(src, i);
      if (link) {
        flush();
        if (allowedHref(link.href)) {
          out += `<a href="${escapeAttr(link.href)}">${renderInline(link.label, true)}</a>`;
        } else {
          out += `${renderInline(link.label, true)} (${escapeHtml(link.href)})`;
        }
        i = link.end;
        continue;
      }
    }
    if (ch === "<" && !inLink) {
      const auto = /^<((?:https?:\/\/|mailto:)[^\s<>]+)>/.exec(src.slice(i));
      if (auto) {
        flush();
        out += `<a href="${escapeAttr(auto[1])}">${escapeHtml(auto[1])}</a>`;
        i += auto[0].length;
        continue;
      }
    }
    const two = src.slice(i, i + 2);
    if (two === "**" || two === "__" || two === "~~") {
      const next = src[i + 2];
      const end = next !== undefined && !/\s/.test(next) ? closingDelimiter(src, i + 2, two) : -1;
      const wordOk = two !== "__" || (!isWordChar(src[i - 1]) && !isWordChar(src[end + 2]));
      if (end > 0 && wordOk) {
        flush();
        const tag = two === "~~" ? "s" : "b";
        out += `<${tag}>${renderInline(src.slice(i + 2, end), inLink)}</${tag}>`;
        i = end + 2;
        continue;
      }
      plain += two;
      i += 2;
      continue;
    }
    if (ch === "*" || ch === "_") {
      const next = src[i + 1];
      let end = -1;
      if (next !== undefined && !/\s/.test(next) && next !== ch) {
        end = closingDelimiter(src, i + 1, ch);
        // A closing "*" that is half of "**" belongs to a bold further on.
        while (end > 0 && src[end + 1] === ch) end = closingDelimiter(src, end + 2, ch);
      }
      const wordOk = ch !== "_" || (!isWordChar(src[i - 1]) && !isWordChar(src[end + 1]));
      if (end > 0 && wordOk) {
        flush();
        out += `<i>${renderInline(src.slice(i + 1, end), inLink)}</i>`;
        i = end + 1;
        continue;
      }
    }
    plain += ch;
    i++;
  }
  flush();
  return out;
}

function renderBlocks(lines, inQuote) {
  const out = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    const fence = /^\s{0,3}(`{3,}|~{3,})\s*([A-Za-z0-9_+#.-]*)/.exec(line);
    if (fence) {
      const marker = fence[1][0].repeat(3);
      const body = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith(marker)) body.push(lines[i++]);
      i++; // the closing fence, when there is one
      const code = escapeHtml(body.join("\n"));
      out.push(fence[2] ? `<pre><code class="language-${escapeAttr(fence[2])}">${code}</code></pre>` : `<pre>${code}</pre>`);
      continue;
    }
    if (!inQuote && /^\s{0,3}>/.test(line)) {
      const quoted = [];
      while (i < lines.length && /^\s{0,3}>/.test(lines[i])) quoted.push(lines[i++].replace(/^\s{0,3}>\s?/, ""));
      out.push(`<blockquote>${renderBlocks(quoted, true).join("\n")}</blockquote>`);
      continue;
    }
    if (/^\s*\|.*\|\s*$/.test(line) && i + 1 < lines.length && /^\s*\|[\s:|-]+\|\s*$/.test(lines[i + 1])) {
      const rows = [];
      while (i < lines.length && /^\s*\|.*\|\s*$/.test(lines[i])) rows.push(lines[i++]);
      out.push(`<pre>${escapeHtml(rows.join("\n"))}</pre>`);
      continue;
    }
    const heading = /^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$/.exec(line);
    if (heading) {
      out.push(heading[1] ? `<b>${renderInline(heading[1], false)}</b>` : "");
    } else if (/^\s{0,3}([-*_])(\s*\1){2,}\s*$/.test(line)) {
      out.push("");
    } else {
      const bullet = /^(\s*)[-*+]\s+(.*)$/.exec(line);
      const numbered = bullet ? null : /^(\s*)(\d+)[.)]\s+(.*)$/.exec(line);
      if (bullet) out.push(`${bullet[1]}• ${renderInline(bullet[2], false)}`);
      else if (numbered) out.push(`${numbered[1]}${numbered[2]}. ${renderInline(numbered[3], false)}`);
      else out.push(renderInline(line, false));
    }
    i++;
  }
  return out;
}

// markdownToHtml is the agent's Markdown as the HTML Telegram takes with parse_mode "HTML":
// <b>, <i>, <s>, <code>, <pre>, <a> and <blockquote>.
function markdownToHtml(markdown) {
  const lines = String(markdown || "").replace(/\r\n?/g, "\n").split("\n");
  return renderBlocks(lines, false).join("\n").replace(/\n{3,}/g, "\n\n").trim();
}

// withHtmlFallback sends text as HTML and, when Telegram cannot parse the markup, once more as
// plain text: a message is never lost to its formatting.
async function withHtmlFallback(text, send) {
  const plain = String(text || "");
  const html = markdownToHtml(plain);
  if (!html) return send({ text: plain });
  try {
    return await send({ text: html, parse_mode: "HTML" });
  } catch (err) {
    if (!isEntityParseError(err)) throw err;
    return send({ text: plain });
  }
}

function splitText(text, limit) {
  const parts = [];
  let rest = String(text || "");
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

function utf8Length(text) {
  return unescape(encodeURIComponent(String(text))).length;
}

// ---------------------------------------------------------------------------------------------
// Messages that come in
// ---------------------------------------------------------------------------------------------

function displayName(user) {
  if (!user) return "";
  const full = [user.first_name, user.last_name].map((s) => String(s || "").trim()).filter(Boolean).join(" ");
  return full || String(user.username || "").trim() || String(user.id || "");
}

function textOf(message) {
  if (!message) return "";
  const text = String(message.text || "");
  return text.trim() ? text : String(message.caption || "");
}

function entitiesOf(message) {
  const fromText = String(message.text || "").trim() !== "";
  const list = fromText ? message.entities : message.caption_entities;
  return Array.isArray(list) ? list : [];
}

// isTopicRoot says whether a message is the service message a forum topic starts with. Telegram
// gives it as reply_to_message for every message of the topic, which answers nothing.
function isTopicRoot(message, reply) {
  if (!reply) return false;
  if (reply.forum_topic_created) return true;
  return Boolean(message.is_topic_message && message.message_thread_id && reply.message_id === message.message_thread_id && !textOf(reply).trim());
}

function fileExtension(name) {
  const m = /\.([A-Za-z0-9]{1,8})$/.exec(String(name || ""));
  return m ? m[1].toLowerCase() : "";
}

// mediaOf lists what of a message can be downloaded, and a note for a sticker's emoji.
function mediaOf(host, message) {
  const media = [];
  let note = "";
  if (!message) return { media, note };
  const maxBytes = Number(host.channel.maxFileBytes) || 0;
  const item = (kind, file, name, mimeType) => {
    if (!file || !file.file_id) return;
    media.push({
      id: String(file.file_unique_id || file.file_id),
      kind,
      name,
      mimeType,
      size: Number(file.file_size) || 0,
      meta: { fileId: String(file.file_id) },
    });
  };
  if (Array.isArray(message.photo) && message.photo.length > 0) {
    // Sizes come smallest first: the largest that fits is taken.
    let best = null;
    for (const size of message.photo) {
      if (!size || !size.file_id) continue;
      const bytes = Number(size.file_size) || 0;
      if (maxBytes > 0 && bytes > maxBytes) continue;
      best = size;
    }
    item("image", best, "photo.jpg", "image/jpeg");
  }
  if (message.sticker && !message.sticker.is_animated && !message.sticker.is_video) {
    item("image", message.sticker, "sticker.webp", "image/webp");
    note = message.sticker.emoji ? `[sticker ${message.sticker.emoji}]` : "[sticker]";
  }
  if (message.voice) item("voice", message.voice, "voice.ogg", String(message.voice.mime_type || "audio/ogg"));
  if (message.audio) {
    const mime = String(message.audio.mime_type || "audio/mpeg");
    item("audio", message.audio, String(message.audio.file_name || "audio." + (mime.split("/")[1] || "mp3")), mime);
  }
  if (message.document) {
    const name = String(message.document.file_name || "document");
    const mime = String(message.document.mime_type || "");
    const isImage = mime.toLowerCase().startsWith("image/") || (!mime && IMAGE_EXTENSIONS.has(fileExtension(name)));
    item(isImage ? "image" : "file", message.document, name, mime);
  }
  return { media, note };
}

function hasUnreadable(message) {
  if (message.sticker && (message.sticker.is_animated || message.sticker.is_video)) return true;
  return UNREADABLE_FIELDS.some((field) => message[field] !== undefined && message[field] !== null);
}

function quoteOf(reply) {
  let text = textOf(reply).trim();
  if (!text && (mediaOf({ channel: {} }, reply).media.length > 0 || hasUnreadable(reply))) text = "[attachment]";
  if (!text) return "";
  if (text.length > QUOTE_LIMIT) text = text.slice(0, QUOTE_LIMIT) + "…";
  const username = reply.from && reply.from.username ? String(reply.from.username).trim() : "";
  return username ? `@${username}: ${text}` : text;
}

// A command may name the bot it is for: "/help@my_bot". The name is taken off one that is for
// this bot; a command for another bot is not ours to read.
function readCommand(text) {
  const m = /^\/([A-Za-z0-9_]+)(?:@([A-Za-z0-9_]+))?(?=\s|$)/.exec(text);
  if (!m) return { text, command: "", forOther: false, forSelf: false };
  const command = m[1].toLowerCase();
  if (!m[2]) return { text, command, forOther: false, forSelf: false };
  if (!me || m[2].toLowerCase() !== me.username.toLowerCase()) return { text, command, forOther: true, forSelf: false };
  return { text: "/" + m[1] + text.slice(m[0].length), command, forOther: false, forSelf: true };
}

function mentionsSelf(message, text) {
  if (!me) return false;
  const handle = me.username ? "@" + me.username.toLowerCase() : "";
  for (const entity of entitiesOf(message)) {
    const type = String((entity && entity.type) || "").toLowerCase();
    if (type === "text_mention" && entity.user && entity.user.id === me.id) return true;
    // Offsets are in UTF-16 code units, as a JavaScript string counts.
    if (type === "mention" && handle && text.substr(entity.offset, entity.length).toLowerCase() === handle) return true;
  }
  if (!handle) return false;
  // Some clients leave the entity out.
  const lower = text.toLowerCase();
  for (let at = lower.indexOf(handle); at >= 0; at = lower.indexOf(handle, at + 1)) {
    if (!/[a-z0-9_]/.test(lower[at + handle.length] || "")) return true;
  }
  return false;
}

function onlyMentionsSelf(text) {
  if (!me || !me.username) return false;
  const handle = "@" + me.username.toLowerCase();
  const words = text.toLowerCase().split(/\s+/).filter(Boolean);
  return words.length > 0 && words.every((word) => word === handle);
}

async function handleMessage(host, message) {
  if (!message || !message.chat || !message.message_id || !message.from) return;
  const from = message.from;
  if (me && from.id === me.id) return;
  const chatType = String(message.chat.type || "").toLowerCase();
  const isGroup = chatType === "group" || chatType === "supergroup";
  if (!isGroup && chatType !== "private") return;

  const baseChatId = String(message.chat.id);
  const chatId = chatIdOf(message);
  const username = String(from.username || "").trim().replace(/^@+/, "").toLowerCase();

  const read = readCommand(textOf(message).trim());
  if (read.forOther) return;
  let text = read.text;
  const reply = message.reply_to_message && !isTopicRoot(message, message.reply_to_message) ? message.reply_to_message : null;

  let mentionedSelf = read.forSelf || mentionsSelf(message, text);
  if (!mentionedSelf && isGroup && read.command && OWN_COMMANDS.has(read.command)) mentionedSelf = true;
  const repliedToSelf = Boolean(me && reply && reply.from && reply.from.id === me.id);

  if (!chatAllowed(host, baseChatId)) {
    // Say so where someone spoke to the bot, with the id to allow; stay silent otherwise.
    if (!from.is_bot && (!isGroup || mentionedSelf || repliedToSelf)) {
      const notice = `You don't have permission to use this bot. Please contact the admin.\nchat_id: ${baseChatId}, type: ${chatType}`;
      const fields = { chat_id: numericId(baseChatId), text: notice };
      if (chatId !== baseChatId) fields.message_thread_id = message.message_thread_id;
      await api(host, "sendMessage", fields).catch((err) => console.warn("unauthorized notice not sent:", scrub(host, err.message)));
    }
    return;
  }

  if (!isGroup) await rememberDmChat(host, username, baseChatId).catch(() => {});

  const own = mediaOf(host, message);
  const media = own.media.slice();
  if (reply) media.push(...mediaOf(host, reply).media);
  if (own.note) text = text ? `${text}\n${own.note}` : own.note;

  const threadContext = [];
  const quoted = reply ? quoteOf(reply) : "";
  if (quoted) threadContext.push(quoted);

  // A reply that says nothing but the bot's name asks for the quoted message to be read.
  if (quoted && own.media.length === 0 && onlyMentionsSelf(text)) text = BARE_REPLY_TEXT;

  let unsupported = false;
  if (!text && own.media.length === 0) {
    if (hasUnreadable(message)) unsupported = true;
    else if (quoted) text = BARE_REPLY_TEXT;
    else return; // a service event: someone joined, a message was pinned, a topic was renamed
  }

  await host.deliver({
    mode: "chat",
    chatId,
    chatType: isGroup ? "group" : "dm",
    messageId: String(message.message_id),
    replyTo: reply ? String(reply.message_id) : "",
    senderId: String(from.id),
    senderName: displayName(from),
    senderUsername: username,
    senderIsBot: Boolean(from.is_bot),
    text,
    threadContext,
    mentionedSelf,
    repliedToSelf,
    sentAt: message.date ? new Date(Number(message.date) * 1000).toISOString() : "",
    unsupported,
    media,
  });
}

// handleCallback takes the press of an inline button. Whatever comes of it, the press is
// answered, or the button keeps spinning in the person's app.
async function handleCallback(host, query) {
  if (!query || !query.id) return;
  let notice = "";
  try {
    const data = String(query.data || "");
    const message = query.message && query.message.chat ? query.message : null;
    const chatId = message ? chatIdOf(message) : "";
    const userId = query.from && query.from.id ? String(query.from.id) : "";
    const cut = data.lastIndexOf(":");
    const id = cut > 3 ? data.slice(3, cut) : "";
    const tail = cut > 3 ? data.slice(cut + 1) : "";
    if (message && !chatAllowed(host, String(message.chat.id))) {
      notice = "This chat is not allowed to use this bot.";
    } else if (data.startsWith("ap:") && id && (tail === "1" || tail === "0")) {
      try {
        await host.deliverApproval({ approvalId: id, userId, chatId, approved: tail === "1" });
        notice = tail === "1" ? "Approved." : "Denied.";
      } catch (err) {
        notice = "Approval failed: " + scrub(host, (err && err.message) || err);
      }
    } else if (data.startsWith("aq:") && id && /^\d+$/.test(tail)) {
      const res = await host.deliverQuestion({ questionId: id, optionIndex: Number(tail), userId, chatId });
      if (!res || !res.answered) notice = QUESTION_CLOSED_TEXT;
    }
  } catch (err) {
    console.error("callback_query error:", scrub(host, err && err.stack ? err.stack : err));
  } finally {
    const answer = { callback_query_id: String(query.id) };
    if (notice) answer.text = notice.slice(0, 190);
    await api(host, "answerCallbackQuery", answer).catch((err) =>
      console.warn("answerCallbackQuery failed:", scrub(host, err.message))
    );
  }
}

// ---------------------------------------------------------------------------------------------
// Polling
// ---------------------------------------------------------------------------------------------

function tokenFingerprint(host) {
  const token = botToken(host);
  return token ? host.crypto.sha256Base64URL(token) : "";
}

// handleBatch handles a batch of updates, chats side by side and each chat's updates in order,
// and returns the id of the first update that could not be handled, or 0 when all were.
async function handleBatch(host, updates) {
  const lanes = new Map();
  for (const update of updates) {
    const message = update.message || (update.callback_query && update.callback_query.message);
    const lane = message && message.chat ? String(message.chat.id) : "";
    if (!lanes.has(lane)) lanes.set(lane, []);
    lanes.get(lane).push(update);
  }
  const failures = await Promise.all(
    [...lanes.values()].map(async (lane) => {
      for (const update of lane) {
        try {
          if (update.callback_query) await handleCallback(host, update.callback_query);
          else if (update.message) await handleMessage(host, update.message);
        } catch (err) {
          console.error(`update ${update.update_id} failed:`, scrub(host, err && err.stack ? err.stack : err));
          return Number(update.update_id);
        }
      }
      return 0;
    })
  );
  const failed = failures.filter((id) => id > 0);
  return failed.length > 0 ? Math.min(...failed) : 0;
}

const channel = {
  async run(host) {
    if (!botToken(host)) {
      host.setStatus({ state: "not_configured", detail: "Set the bot token from @BotFather to start the Telegram channel." });
      return { retryAfterMs: 60000 };
    }
    host.setStatus({ state: "connecting" });
    let user;
    try {
      user = await apiOnce(host, "getMe");
    } catch (err) {
      if (err && (err.status === 401 || err.status === 404)) {
        host.setStatus({ state: "reauth_needed", detail: "Telegram rejected the bot token: " + scrub(host, err.description || err.message) });
        return { retryAfterMs: 60000 };
      }
      throw new Error(scrub(host, (err && err.message) || err));
    }
    if (!user || !user.id) throw new Error("Telegram getMe returned no bot");
    me = { id: user.id, username: String(user.username || "") };
    const account = me.username ? "@" + me.username : String(me.id);
    host.setStatus({ state: "online", account });
    await api(host, "setMyCommands", { commands: BOT_COMMANDS }).catch((err) =>
      console.warn("setMyCommands skipped:", scrub(host, err.message))
    );

    // The place in the bot's update queue is kept between runs, with the token it belongs to:
    // another bot's queue has other numbers.
    const fingerprint = tokenFingerprint(host);
    const stored = (await host.storage.get("poll")) || {};
    let offset = stored.tokenHash === fingerprint && Number(stored.nextUpdateId) > 0 ? Number(stored.nextUpdateId) : 0;
    const saveOffset = async (next) => {
      if (next === offset) return;
      offset = next;
      await host.storage.set("poll", { nextUpdateId: offset, tokenHash: fingerprint });
    };

    const timeout = pollTimeoutSeconds(host);
    let backoffMs = 1000;
    let troubled = false;
    let stuckAt = 0;
    let stuckTries = 0;
    for (;;) {
      let updates;
      try {
        updates = await apiOnce(
          host,
          "getUpdates",
          { offset, timeout, allowed_updates: ["message", "callback_query"] },
          (timeout + 15) * 1000
        );
      } catch (err) {
        if (err && err.status === 401) {
          host.setStatus({ state: "reauth_needed", account, detail: "Telegram rejected the bot token." });
          return { retryAfterMs: 60000 };
        }
        let waitMs = backoffMs;
        if (err && err.status === 429) waitMs = Math.max(1, err.retryAfter) * 1000;
        else backoffMs = Math.min(backoffMs * 2, 30000);
        const detail = scrub(host, (err && (err.description || err.message)) || err);
        troubled = true;
        host.setStatus({ state: err && err.status === 409 ? "conflict" : "reconnecting", account, detail });
        console.warn(`getUpdates failed, next try in ${waitMs} ms:`, detail);
        await host.sleep(waitMs);
        continue;
      }
      if (troubled) host.setStatus({ state: "online", account });
      troubled = false;
      backoffMs = 1000;
      if (!Array.isArray(updates) || updates.length === 0) continue;
      updates.sort((a, b) => Number(a.update_id) - Number(b.update_id));

      const failedId = await handleBatch(host, updates);
      if (!failedId) {
        stuckTries = 0;
        await saveOffset(Number(updates[updates.length - 1].update_id) + 1);
        continue;
      }
      // The place moves up to the update that failed and no further: it is fetched again, with
      // those after it. The ones that were handled are known by their message ids and not run twice.
      stuckTries = stuckAt === failedId ? stuckTries + 1 : 1;
      stuckAt = failedId;
      if (stuckTries >= UPDATE_ATTEMPTS) {
        console.error(`update ${failedId} failed ${stuckTries} times and is given up`);
        stuckTries = 0;
        await saveOffset(failedId + 1);
        continue;
      }
      await saveOffset(failedId);
      await host.sleep(Math.min(1000 * 2 ** (stuckTries - 1), 15000));
    }
  },

  async sendText(host, req) {
    const fields = await target(host, req.chatId);
    const reply = replyParameters(req.replyTo);
    const sent = await withHtmlFallback(req.text, (body) =>
      api(host, "sendMessage", { ...fields, ...body, link_preview_options: { is_disabled: true }, reply_parameters: reply })
    );
    return { messageId: sent && sent.message_id ? String(sent.message_id) : "" };
  },

  async editText(host, req) {
    const fields = await target(host, req.chatId);
    try {
      await withHtmlFallback(req.text, (body) =>
        api(host, "editMessageText", {
          chat_id: fields.chat_id,
          message_id: Number(req.messageId),
          ...body,
          link_preview_options: { is_disabled: true },
        })
      );
    } catch (err) {
      // The message already reads so: nothing to do.
      if (!isNotModified(err)) throw err;
    }
  },

  async deleteMessage(host, req) {
    const fields = await target(host, req.chatId);
    await api(host, "deleteMessage", { chat_id: fields.chat_id, message_id: Number(req.messageId) });
  },

  async sendTyping(host, req) {
    const fields = await target(host, req.chatId);
    await api(host, "sendChatAction", { ...fields, action: "typing" });
  },

  async addReaction(host, req) {
    const emoji = normalizeReaction(req.emoji);
    if (!emoji) throw new Error(`emoji is not in Telegram's reaction list: ${String(req.emoji || "")}`);
    const fields = await target(host, req.chatId);
    await api(host, "setMessageReaction", {
      chat_id: fields.chat_id,
      message_id: Number(req.messageId),
      reaction: [{ type: "emoji", emoji }],
    });
  },

  async fetchMedia(host, item) {
    const fileId = item && item.meta && item.meta.fileId ? String(item.meta.fileId) : "";
    if (!fileId) throw new Error("telegram media item has no file id");
    const file = await api(host, "getFile", { file_id: fileId });
    if (!file || !file.file_path) throw new Error("Telegram getFile returned no file path");
    let fileName = String(item.name || "attachment");
    const ext = fileExtension(file.file_path);
    if (ext && !fileExtension(fileName)) fileName += "." + ext;
    const path = String(file.file_path).split("/").map(encodeURIComponent).join("/");
    const downloaded = await host.downloadToCache(`${apiBase(host)}/file/bot${botToken(host)}/${path}`, { fileName });
    // Telegram serves every file as application/octet-stream: what the message said it is holds.
    return { ...downloaded, mimeType: item.mimeType || downloaded.mimeType };
  },

  async sendFile(host, req) {
    const fields = await target(host, req.target || req.chatId);
    const form = { chat_id: String(fields.chat_id) };
    if (fields.message_thread_id) form.message_thread_id = String(fields.message_thread_id);
    const caption = String(req.caption || "").trim();
    if (caption) form.caption = caption.slice(0, CAPTION_LIMIT);
    const reply = replyParameters(req.replyTo);
    if (reply) form.reply_parameters = JSON.stringify(reply);

    const upload = async (method, fileField) => {
      const res = await host.uploadMultipart(`${apiBase(host)}/bot${botToken(host)}/${method}`, {
        fileField,
        filePath: req.path,
        fileName: req.name || "attachment",
        mimeType: req.mimeType || undefined,
        fields: form,
      });
      return apiResult(method, res.status, res.text);
    };
    let sent;
    if (req.as === "photo") {
      // A picture Telegram will not show as a photo (too large, an odd shape) still arrives, as a file.
      sent = await upload("sendPhoto", "photo").catch((err) => {
        if (!err || err.status !== 400) throw err;
        return upload("sendDocument", "document");
      });
    } else if (req.as === "voice") {
      sent = await upload("sendVoice", "voice");
    } else {
      sent = await upload("sendDocument", "document");
    }
    return { messageId: sent && sent.message_id ? String(sent.message_id) : "" };
  },

  async sendProactive(host, req) {
    const to = req.target || req.peerId;
    if (req.filePath) {
      await channel.sendFile(host, {
        chatId: to,
        path: req.filePath,
        name: req.fileName || "attachment",
        caption: req.caption || req.text || "",
      });
      return;
    }
    for (const part of splitText(req.text, TEXT_LIMIT)) {
      await channel.sendText(host, { chatId: to, text: part });
    }
  },

  notifyTargets(host) {
    const owners = parseIdList(host.config.owner_user_ids);
    const ids = owners.length > 0 ? owners : parseIdList(host.config.allowed_chat_ids);
    return ids.map((id) => "tg:" + id);
  },

  async sendApproval(host, req) {
    const fields = await target(host, req.chatId);
    const approve = `ap:${req.approvalId}:1`;
    const deny = `ap:${req.approvalId}:0`;
    // Callback data is 64 bytes at most. A longer id goes without buttons: /approve and /deny
    // with the id, which the text names, still answer.
    const markup =
      utf8Length(approve) <= CALLBACK_DATA_LIMIT
        ? { inline_keyboard: [[{ text: "Approve", callback_data: approve }, { text: "Deny", callback_data: deny }]] }
        : undefined;
    const reply = replyParameters(req.replyTo);
    const sent = await withHtmlFallback(req.text, (body) =>
      api(host, "sendMessage", {
        ...fields,
        ...body,
        link_preview_options: { is_disabled: true },
        reply_parameters: reply,
        reply_markup: markup,
      })
    );
    const messageId = sent && sent.message_id ? String(sent.message_id) : "";
    if (messageId) rememberPrompt(req.chatId, messageId, String(req.text || ""));
    return { messageId };
  },

  async updateApproval(host, req) {
    const asked = takePrompt(req.chatId, req.messageId);
    await channel.editText(host, {
      chatId: req.chatId,
      messageId: req.messageId,
      text: asked ? `${asked}\n\n${req.outcome}` : String(req.outcome || ""),
    });
  },

  async sendQuestion(host, req) {
    const fields = await target(host, req.chatId);
    const options = Array.isArray(req.options) ? req.options : [];
    let text = String(req.text || "").trim();
    if (options.length > 0) {
      text += "\n";
      options.forEach((option, i) => {
        text += `\n${i + 1}. **${option.label}**` + (option.description ? ` - ${option.description}` : "");
      });
      text += req.choicesOnly ? "\n\n_Tap a choice._" : "\n\n_Tap a choice, or reply with your own answer._";
    } else {
      text += "\n\n_Reply with your answer._";
    }
    const rows = [];
    for (const option of options) {
      const data = `aq:${req.questionId}:${option.index}`;
      if (utf8Length(data) <= CALLBACK_DATA_LIMIT) rows.push([{ text: String(option.label), callback_data: data }]);
    }
    const reply = replyParameters(req.replyTo);
    const sent = await withHtmlFallback(text, (body) =>
      api(host, "sendMessage", {
        ...fields,
        ...body,
        link_preview_options: { is_disabled: true },
        reply_parameters: reply,
        reply_markup: rows.length > 0 ? { inline_keyboard: rows } : undefined,
      })
    );
    const messageId = sent && sent.message_id ? String(sent.message_id) : "";
    if (messageId) rememberPrompt(req.chatId, messageId, String(req.text || "").trim());
    return { messageId };
  },

  async updateQuestion(host, req) {
    const asked = takePrompt(req.chatId, req.messageId);
    // Editing the text takes the buttons away with it.
    await channel.editText(host, {
      chatId: req.chatId,
      messageId: req.messageId,
      text: asked ? `${asked}\n\n${req.outcome}` : String(req.outcome || ""),
    });
  },
};

export default channel;

function promptKey(chatId, messageId) {
  return `${String(chatId).replace(/^tg:/i, "")}\n${messageId}`;
}

function rememberPrompt(chatId, messageId, text) {
  if (promptTexts.size > 500) promptTexts.delete(promptTexts.keys().next().value);
  promptTexts.set(promptKey(chatId, messageId), text);
}

function takePrompt(chatId, messageId) {
  const key = promptKey(chatId, messageId);
  const text = promptTexts.get(key) || "";
  promptTexts.delete(key);
  return text;
}

// An emoji with and without its variation selector is one reaction.
function reactionKey(emoji) {
  return String(emoji || "").trim().replace(/\uFE0F/g, "");
}

function normalizeReaction(raw) {
  const key = reactionKey(raw);
  if (!key) return "";
  if (reactionByKey.has(key)) return reactionByKey.get(key);
  for (const [from, to] of Object.entries(REACTION_ALIASES)) {
    if (reactionKey(from) === key) return reactionByKey.get(reactionKey(to)) || "";
  }
  return "";
}
