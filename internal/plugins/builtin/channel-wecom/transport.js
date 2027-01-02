// The WeCom Intelligent Robot transport: the socket protocol of the built-in channel-wecom plugin
// (channel.js beside it). It is the protocol and nothing more: it decides nothing about who may
// talk to the agent, binds no owner, keeps no receipts and retries no delivery whose outcome it
// does not know. Those are the host's (internal/wecom). See README.md, and
// internal/wecomjs/README.md for the cases it is held to.
//
// The module needs nothing of the host but what it is given: a function that opens a socket (the
// shape of host.openWebSocket's connection: send, nextFrame, close), a source of random tokens,
// and, for tests, timers and a random number.

export const ENDPOINT = "wss://openws.work.weixin.qq.com";
export const PASSIVE_LIMIT = 20480;
export const DEFAULT_PROACTIVE_LIMIT = PASSIVE_LIMIT;
export const MIN_PROACTIVE_LIMIT = 64;
export const MAX_FRAME_BYTES = 256 * 1024;
export const ACK_BUDGET_MS = 5000;
export const HEARTBEAT_MS = 30000;
export const RECONNECT_MIN_MS = 1000;
export const RECONNECT_MAX_MS = 60000;
// How long a socket that was left may take to close before the session gives up: longer than the
// host's close can take (its close handshake and the wait for its reader come to 25 seconds).
export const CLOSE_BUDGET_MS = 30000;
export const MAX_PARTS = 99;

export const COMMANDS = Object.freeze({
  subscribe: "aibot_subscribe",
  ping: "ping",
  messageCallback: "aibot_msg_callback",
  eventCallback: "aibot_event_callback",
  respond: "aibot_respond_msg",
  send: "aibot_send_msg",
});

export const STATUS = Object.freeze({
  connecting: "connecting",
  connected: "connected",
  reconnecting: "reconnecting",
  rejected: "credentials_rejected",
  displaced: "displaced",
  disabled: "disabled",
});

/** The one error of the codec. Its message never quotes the frame. */
export class FrameError extends Error {
  constructor() {
    super("invalid WeCom frame");
    this.name = "FrameError";
  }
}

// ---------------------------------------------------------------------------------------------
// Text
// ---------------------------------------------------------------------------------------------

/** The length of a string in UTF-8 bytes, or -1 when it has a surrogate without its pair. */
export function utf8Length(text) {
  let n = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c < 0x80) n += 1;
    else if (c < 0x800) n += 2;
    else if (c >= 0xd800 && c <= 0xdbff) {
      const next = i + 1 < text.length ? text.charCodeAt(i + 1) : 0;
      if (next < 0xdc00 || next > 0xdfff) return -1;
      n += 4;
      i++;
    } else if (c >= 0xdc00 && c <= 0xdfff) return -1;
    else n += 3;
  }
  return n;
}

// Go's unicode.IsSpace.
function isSpace(c) {
  return (
    (c >= 0x09 && c <= 0x0d) || c === 0x20 || c === 0x85 || c === 0xa0 || c === 0x1680 ||
    (c >= 0x2000 && c <= 0x200a) || c === 0x2028 || c === 0x2029 || c === 0x202f || c === 0x205f || c === 0x3000
  );
}

// Go's unicode.IsControl.
function isControl(c) {
  return c < 0x20 || (c >= 0x7f && c <= 0x9f);
}

function isBlank(text) {
  for (let i = 0; i < text.length; i++) {
    if (!isSpace(text.charCodeAt(i))) return false;
  }
  return true;
}

/**
 * An identifier as the service gives one: not empty, at most 256 bytes, and without white space,
 * control characters or U+FFFD.
 */
export function identifier(value) {
  if (typeof value !== "string" || value === "") return false;
  const bytes = utf8Length(value);
  if (bytes < 0 || bytes > 256) return false;
  for (let i = 0; i < value.length; i++) {
    const c = value.charCodeAt(i);
    if (isSpace(c) || isControl(c) || c === 0xfffd) return false;
  }
  return true;
}

// ---------------------------------------------------------------------------------------------
// Reading a frame
// ---------------------------------------------------------------------------------------------

// The names the protocol gives a meaning. One written in another case is refused, so that no
// reader that folds case can be told something this one was not.
const KNOWN_FIELDS = new Set([
  "cmd", "headers", "req_id", "body", "errcode", "msgid", "aibotid", "chattype", "chatid", "msgtype",
  "from", "userid", "corpid", "text", "content", "quote", "create_time", "event", "eventtype",
]);

// The name as a reader that folds case sees it. U+0130, U+017F and U+212A are the three
// characters outside ASCII that fold to an ASCII letter.
function foldName(name) {
  let out = "";
  // One character at a time: a whole-string lower case depends on a letter's neighbours.
  for (const ch of name) {
    if (ch === "\u0130") out += "i";
    else if (ch === "\u017f") out += "s";
    else if (ch === "\u212a") out += "k";
    else out += ch.toLowerCase();
  }
  return out;
}

/** A number as it was written: a frame's numbers are never rounded through a double. */
class JSONNumber {
  constructor(raw) {
    this.raw = raw;
  }
}

const MAX_DEPTH = 32;

// A JSON reader that keeps what JSON.parse throws away: it refuses a name given twice in one
// object (in any case), a protocol name in another case, and nesting deeper than 32. Objects are
// Maps, numbers are JSONNumbers.
function parseStrict(text) {
  let at = 0;
  const fail = () => {
    throw new FrameError();
  };
  const skip = () => {
    for (;;) {
      const c = text.charCodeAt(at);
      if (c === 0x20 || c === 0x09 || c === 0x0a || c === 0x0d) at++;
      else return;
    }
  };
  const hex4 = () => {
    if (at + 4 > text.length) fail();
    let v = 0;
    for (let i = 0; i < 4; i++) {
      const c = text.charCodeAt(at + i);
      let d;
      if (c >= 0x30 && c <= 0x39) d = c - 0x30;
      else if (c >= 0x41 && c <= 0x46) d = c - 0x37;
      else if (c >= 0x61 && c <= 0x66) d = c - 0x57;
      else fail();
      v = v * 16 + d;
    }
    at += 4;
    return v;
  };
  const string = () => {
    at++; // the opening quote
    let out = "";
    let from = at;
    for (;;) {
      if (at >= text.length) fail();
      const c = text.charCodeAt(at);
      if (c === 0x22) {
        out += text.slice(from, at);
        at++;
        return out;
      }
      if (c < 0x20) fail();
      if (c !== 0x5c) {
        at++;
        continue;
      }
      out += text.slice(from, at);
      at++;
      const e = text.charCodeAt(at);
      at++;
      if (e === 0x22) out += '"';
      else if (e === 0x5c) out += "\\";
      else if (e === 0x2f) out += "/";
      else if (e === 0x62) out += "\b";
      else if (e === 0x66) out += "\f";
      else if (e === 0x6e) out += "\n";
      else if (e === 0x72) out += "\r";
      else if (e === 0x74) out += "\t";
      else if (e === 0x75) {
        const unit = hex4();
        if (unit >= 0xd800 && unit <= 0xdbff) {
          // A high surrogate counts only with the low one written right after it.
          if (text.charCodeAt(at) === 0x5c && text.charCodeAt(at + 1) === 0x75) {
            const mark = at;
            at += 2;
            const low = hex4();
            if (low >= 0xdc00 && low <= 0xdfff) out += String.fromCharCode(unit, low);
            else {
              out += "\ufffd";
              at = mark;
            }
          } else out += "\ufffd";
        } else if (unit >= 0xdc00 && unit <= 0xdfff) out += "\ufffd";
        else out += String.fromCharCode(unit);
      } else fail();
      from = at;
    }
  };
  const number = () => {
    const start = at;
    if (text.charCodeAt(at) === 0x2d) at++;
    const digits = () => {
      const first = at;
      while (text.charCodeAt(at) >= 0x30 && text.charCodeAt(at) <= 0x39) at++;
      if (at === first) fail();
    };
    if (text.charCodeAt(at) === 0x30) at++;
    else digits();
    if (text.charCodeAt(at) === 0x2e) {
      at++;
      digits();
    }
    const e = text.charCodeAt(at);
    if (e === 0x65 || e === 0x45) {
      at++;
      const sign = text.charCodeAt(at);
      if (sign === 0x2b || sign === 0x2d) at++;
      digits();
    }
    const raw = text.slice(start, at);
    // A number too large for a double is refused wherever it is, as the Go decoder refuses it.
    if (!Number.isFinite(Number(raw))) fail();
    return new JSONNumber(raw);
  };
  const word = (name, value) => {
    if (text.startsWith(name, at)) {
      at += name.length;
      return value;
    }
    return fail();
  };
  const value = (depth) => {
    if (depth > MAX_DEPTH) fail();
    skip();
    const c = text.charCodeAt(at);
    if (c === 0x7b) {
      at++;
      const object = new Map();
      const seen = new Set();
      skip();
      if (text.charCodeAt(at) === 0x7d) {
        at++;
        return object;
      }
      for (;;) {
        skip();
        if (text.charCodeAt(at) !== 0x22) fail();
        const name = string();
        const folded = foldName(name);
        if (seen.has(folded) || (KNOWN_FIELDS.has(folded) && name !== folded)) fail();
        seen.add(folded);
        skip();
        if (text.charCodeAt(at) !== 0x3a) fail();
        at++;
        object.set(name, value(depth + 1));
        skip();
        const next = text.charCodeAt(at);
        at++;
        if (next === 0x7d) return object;
        if (next !== 0x2c) fail();
      }
    }
    if (c === 0x5b) {
      at++;
      const list = [];
      skip();
      if (text.charCodeAt(at) === 0x5d) {
        at++;
        return list;
      }
      for (;;) {
        list.push(value(depth + 1));
        skip();
        const next = text.charCodeAt(at);
        at++;
        if (next === 0x5d) return list;
        if (next !== 0x2c) fail();
      }
    }
    if (c === 0x22) return string();
    if (c === 0x74) return word("true", true);
    if (c === 0x66) return word("false", false);
    if (c === 0x6e) return word("null", null);
    if (c === 0x2d || (c >= 0x30 && c <= 0x39)) return number();
    return fail();
  };
  const result = value(0);
  skip();
  if (at !== text.length) fail();
  return result;
}

// A field read as a string: one that is left out or null reads as "". Anything else is refused.
function stringField(object, name) {
  const v = object.get(name);
  if (v === undefined || v === null) return "";
  if (typeof v !== "string") throw new FrameError();
  return v;
}

// A field read as an object: one that is left out or null reads as null.
function objectField(object, name) {
  const v = object.get(name);
  if (v === undefined || v === null) return null;
  if (!(v instanceof Map)) throw new FrameError();
  return v;
}

const INT64_MAX = "9223372036854775807";
const INT64_MIN = "9223372036854775808";

// A field read as a 64-bit integer written without fraction or exponent; null when left out or
// null. The value is given as its sign and digits, so nothing is lost.
function integerField(object, name) {
  const v = object.get(name);
  if (v === undefined || v === null) return null;
  if (!(v instanceof JSONNumber) || !/^-?[0-9]+$/.test(v.raw)) throw new FrameError();
  const negative = v.raw[0] === "-";
  const digits = (negative ? v.raw.slice(1) : v.raw).replace(/^0+(?=[0-9])/, "");
  const limit = negative ? INT64_MIN : INT64_MAX;
  if (digits.length > limit.length || (digits.length === limit.length && digits > limit)) throw new FrameError();
  return { negative: negative && digits !== "0", digits, zero: digits === "0" };
}

/**
 * Reads one text frame. Returns { command, requestId, body, code }: `command` is "" when the frame
 * has none, `body` is undefined when it has none, and `code` is null unless the frame has an
 * `errcode`, which makes it an acknowledgement. Throws FrameError for anything else: a frame over
 * 256 KiB, text that is not UTF-8, JSON that is not one value, a name given twice in one object
 * in any case, a protocol name in another case, a field of the wrong type, or a `req_id` that is
 * not an identifier.
 *
 * A socket of the host gives a text frame as a string, in which a byte that was not UTF-8 has
 * become U+FFFD. A frame that has U+FFFD written in it is therefore refused as well: written as
 * the escape \ufffd it is read as the Go decoder reads it.
 */
export function decodeFrame(raw) {
  if (typeof raw !== "string") throw new FrameError();
  const bytes = utf8Length(raw);
  if (bytes < 0 || bytes > MAX_FRAME_BYTES || raw.indexOf("\ufffd") >= 0) throw new FrameError();
  const root = parseStrict(raw);
  // The frame is read into a record: null leaves every field as it is, and so without a req_id.
  if (!(root instanceof Map)) throw new FrameError();
  const command = stringField(root, "cmd");
  const headers = objectField(root, "headers");
  const requestId = headers ? stringField(headers, "req_id") : "";
  const code = integerField(root, "errcode");
  if (!identifier(requestId)) throw new FrameError();
  return {
    command,
    requestId,
    body: root.get("body"),
    code: code === null ? null : code.zero ? 0 : Number((code.negative ? "-" : "") + code.digits),
  };
}

/**
 * Reads a frame as a private message to `botId`. Returns the normalized record, or throws
 * FrameError: for a frame that is not a message callback, one for another bot, one from a group
 * or with a chat id, a sender or message id that is not an identifier, a sender that is the bot,
 * an organization, chat id or sender organization given as null, a time that is given but is not
 * a positive integer, a text message without text, another kind of message with text, and a kind
 * the protocol does not name.
 *
 * The record says who wrote and under which organization. It does not say whether that person is
 * the owner: that is the host's decision, over botId, organization and senderId together.
 */
export function privateCallback(frame, botId) {
  if (!frame || frame.command !== COMMANDS.messageCallback || frame.code !== null) throw new FrameError();
  if (frame.body === undefined) throw new FrameError();
  // A body of null reads as an empty record, which is nobody's message.
  if (frame.body === null || !(frame.body instanceof Map)) throw new FrameError();
  const body = frame.body;
  const messageId = stringField(body, "msgid");
  const bot = stringField(body, "aibotid");
  const chatType = stringField(body, "chattype");
  const chatId = stringField(body, "chatid");
  const type = stringField(body, "msgtype");
  const from = objectField(body, "from");
  const sender = from ? stringField(from, "userid") : "";
  const organization = from && from.has("corpid") ? from.get("corpid") : undefined;
  if (organization !== undefined && organization !== null && typeof organization !== "string") throw new FrameError();
  const text = objectField(body, "text");
  const content = text ? stringField(text, "content") : "";
  const created = integerField(body, "create_time");

  if (bot !== botId || chatType !== "single" || chatId !== "") throw new FrameError();
  if (typeof organization === "string" && !identifier(organization)) throw new FrameError();
  if (!identifier(sender) || sender === botId || !identifier(messageId)) throw new FrameError();
  if (body.get("chatid") === null) throw new FrameError();
  // Only a time that is left out or null is no time. One that is given and is not a time must
  // not come to mean the same.
  if (created !== null && (created.negative || created.zero)) throw new FrameError();
  if (organization === null) throw new FrameError();
  if (type === "text") {
    if (text === null || isBlank(content)) throw new FrameError();
  } else if (type === "voice" || type === "image" || type === "mixed" || type === "file" || type === "video") {
    if (text !== null) throw new FrameError();
  } else throw new FrameError();

  return {
    requestId: frame.requestId,
    messageId,
    botId: bot,
    organization: organization === undefined ? null : organization,
    senderId: sender,
    chatType: "single",
    type,
    text: type === "text" ? content : null,
    quoted: body.has("quote"),
    createdAt: created === null ? null : Number(created.digits) * 1000,
  };
}

/**
 * Reads a frame as a direct or group message callback to `botId`. Direct messages require an empty
 * `chatid` (`chattype === "single"`); group callbacks require an identifier `chatid`
 * (`chattype === "group"`). Voice callbacks carrying WeCom's built-in transcription expose it as
 * `voiceText`.
 */
export function messageCallback(frame, botId) {
  if (!frame || frame.command !== COMMANDS.messageCallback || frame.code !== null) throw new FrameError();
  if (frame.body === undefined || frame.body === null || !(frame.body instanceof Map)) throw new FrameError();
  const body = frame.body;
  const messageId = stringField(body, "msgid");
  const bot = stringField(body, "aibotid");
  const chatType = stringField(body, "chattype");
  const chatId = stringField(body, "chatid");
  const type = stringField(body, "msgtype");
  const from = objectField(body, "from");
  const sender = from ? stringField(from, "userid") : "";
  const organization = from && from.has("corpid") ? from.get("corpid") : undefined;
  if (organization !== undefined && organization !== null && typeof organization !== "string") throw new FrameError();
  const text = objectField(body, "text");
  const content = text ? stringField(text, "content") : "";
  const voice = objectField(body, "voice");
  const voiceContent = voice ? stringField(voice, "content") : "";
  const created = integerField(body, "create_time");

  if (bot !== botId) throw new FrameError();
  if (chatType === "single") {
    if (chatId !== "" || body.get("chatid") === null) throw new FrameError();
  } else if (chatType === "group") {
    if (!identifier(chatId)) throw new FrameError();
  } else {
    throw new FrameError();
  }
  if (typeof organization === "string" && !identifier(organization)) throw new FrameError();
  if (!identifier(sender) || sender === botId || !identifier(messageId)) throw new FrameError();
  if (created !== null && (created.negative || created.zero)) throw new FrameError();
  if (organization === null) throw new FrameError();
  if (type === "text") {
    if (text === null || isBlank(content)) throw new FrameError();
  } else if (type === "voice" || type === "image" || type === "mixed" || type === "file" || type === "video") {
    if (text !== null) throw new FrameError();
  } else throw new FrameError();

  return {
    requestId: frame.requestId,
    messageId,
    botId: bot,
    organization: organization === undefined ? null : organization,
    senderId: sender,
    chatId: chatType === "group" ? chatId : sender,
    chatType,
    type,
    text: type === "text" ? content : null,
    voiceText: type === "voice" && !isBlank(voiceContent) ? voiceContent : null,
    quoted: body.has("quote"),
    createdAt: created === null ? null : Number(created.digits) * 1000,
  };
}

// True for the event that says another connection took this bot's place.
function displacedEvent(frame) {
  if (frame.command !== COMMANDS.eventCallback || frame.code !== null) return false;
  try {
    if (!(frame.body instanceof Map)) return false;
    const event = objectField(frame.body, "event");
    return event !== null && stringField(event, "eventtype") === "disconnected_event";
  } catch (_) {
    return false;
  }
}

// ---------------------------------------------------------------------------------------------
// Writing a frame
// ---------------------------------------------------------------------------------------------

function command(name, requestId, body) {
  const frame = { cmd: name, headers: { req_id: requestId } };
  if (body !== undefined) frame.body = body;
  return frame;
}

export function subscribeFrame(requestId, botId, secret) {
  return command(COMMANDS.subscribe, requestId, { bot_id: botId, secret });
}

export function pingFrame(requestId) {
  return command(COMMANDS.ping, requestId);
}

/**
 * The frame that answers a callback once and for all: a stream that is finished in its first
 * message. `requestId` is the callback's, `streamId` an identifier of the caller's. Throws
 * FrameError for empty content and for content over 20480 bytes: nothing is cut to fit.
 */
export function finishedReply(requestId, streamId, content) {
  if (!identifier(requestId) || !identifier(streamId) || typeof content !== "string" || content === "") throw new FrameError();
  const bytes = utf8Length(content);
  if (bytes < 0 || bytes > PASSIVE_LIMIT) throw new FrameError();
  return command(COMMANDS.respond, requestId, {
    msgtype: "stream",
    stream: { id: streamId, finish: true, content },
  });
}

/**
 * The frame of a fixed private reply to the callback it answers, such as the pairing code's: it
 * goes to the callback's request and names no chat, so it reaches the person who wrote and nobody
 * else, bound or not. What the reply says, and whether one is due, is the host's to decide.
 */
export function fixedReply(callback, streamId, content) {
  return finishedReply(callback && callback.requestId, streamId, content);
}

/**
 * The frame of one proactive Markdown message to a person. Throws FrameError for empty content
 * and for content over `limit` bytes.
 */
export function markdownFrame(requestId, chatId, content, limit) {
  if (!identifier(requestId) || !identifier(chatId) || typeof content !== "string" || content === "") throw new FrameError();
  const bytes = utf8Length(content);
  if (bytes < 0 || !validLimit(limit) || bytes > limit) throw new FrameError();
  return command(COMMANDS.send, requestId, { chatid: chatId, msgtype: "markdown", markdown: { content } });
}

/** True for a proactive byte limit a configuration may give: a whole number from 64 to 20480. */
export function validLimit(limit) {
  return Number.isInteger(limit) && limit >= MIN_PROACTIVE_LIMIT && limit <= PASSIVE_LIMIT;
}

// The largest count of UTF-16 units from `start` whose characters come to at most `budget` bytes.
function cut(text, start, budget) {
  let bytes = 0;
  let i = start;
  while (i < text.length) {
    const c = text.charCodeAt(i);
    const pair = c >= 0xd800 && c <= 0xdbff;
    const size = c < 0x80 ? 1 : c < 0x800 ? 2 : pair ? 4 : 3;
    if (bytes + size > budget) break;
    bytes += size;
    i += pair ? 2 : 1;
  }
  return i;
}

/**
 * Cuts a text into the messages that carry it, each at most `limit` bytes with its label. One
 * message is `label + text`. More are `label + "part i/n\n" + piece`, cut between characters and
 * never inside one. Room is kept for the longest part label, so the count never changes a cut.
 * Throws FrameError for empty text, a limit too small to hold a character, and more than 99 parts.
 */
export function planParts(label, text, limit) {
  if (typeof label !== "string" || typeof text !== "string" || text === "") throw new FrameError();
  const labelBytes = utf8Length(label);
  let remaining = utf8Length(text);
  if (labelBytes < 0 || remaining < 0 || !Number.isInteger(limit)) throw new FrameError();
  if (labelBytes + remaining <= limit) return [label + text];
  const budget = limit - labelBytes - "part 99/99\n".length;
  if (budget < 4) throw new FrameError();
  const pieces = [];
  let start = 0;
  while (remaining > budget) {
    const end = cut(text, start, budget);
    const piece = text.slice(start, end);
    pieces.push(piece);
    if (pieces.length === MAX_PARTS) throw new FrameError();
    remaining -= utf8Length(piece);
    start = end;
  }
  pieces.push(text.slice(start));
  return pieces.map((piece, i) => label + "part " + (i + 1) + "/" + pieces.length + "\n" + piece);
}

// ---------------------------------------------------------------------------------------------
// The session
// ---------------------------------------------------------------------------------------------

/**
 * How a frame that was to be sent ended.
 *
 *   accepted     the service acknowledged it with code 0.
 *   failed       the service refused it (`errcode`). It was not delivered.
 *   not_written  it never left: there is no subscribed connection, the connection is not the one
 *                the callback came on, the request was used before, the frame is not valid, or
 *                the socket refused the write. It was not delivered and may be sent again.
 *   uncertain    it was written and no acknowledgement came: in time (`ack_timeout`), or before
 *                the connection ended (`connection_lost`, `stopped`). It may have been delivered.
 *                The transport never sends it again; whether to is the host's decision.
 */
export const OUTCOME = Object.freeze({
  accepted: "accepted",
  failed: "failed",
  notWritten: "not_written",
  uncertain: "uncertain",
});

/**
 * One connection to the service, kept alive and made again when it ends.
 *
 * options:
 *   botId, secret   the bot's credentials. The secret is sent to the service and goes nowhere
 *                   else: not to a status, an outcome, an error or the log.
 *   openSocket()    opens a socket to the service: host.openWebSocket's connection.
 *   randomToken()   a new identifier nobody can guess (host.crypto.randomHex).
 *   onStatus(s)     a word of STATUS, as the connection changes.
 *   onCallback(m, c)  a private message, normalized; `c.generation` names the connection it came
 *                   on, which is the only one a reply to it can go out on.
 *   onAcknowledgement(a)  every acknowledgement of a frame that is not the session's own, also
 *                   one that came after its send was given up as uncertain:
 *                   { generation, requestId, command, errcode, settled }.
 *   timers, random, now   for tests: { setTimeout, clearTimeout }, a number in [0, 1).
 */
export function createSession(options) {
  const botId = options.botId;
  const secret = options.secret;
  const openSocket = options.openSocket;
  const randomToken = options.randomToken;
  const timers = options.timers || { setTimeout: (fn, ms) => setTimeout(fn, ms), clearTimeout: (id) => clearTimeout(id) };
  const random = options.random || Math.random;
  const onStatus = typeof options.onStatus === "function" ? options.onStatus : () => {};
  const onCallback = typeof options.onCallback === "function" ? options.onCallback : () => {};
  const onAcknowledgement = typeof options.onAcknowledgement === "function" ? options.onAcknowledgement : () => {};
  const parseCallback = options.allowGroup ? messageCallback : privateCallback;
  const exitOnStopState = Boolean(options.exitOnStopState);

  let running = false;
  let stopped = false;
  let status = STATUS.disabled;
  let live = null; // the connection that is served now
  let wakeStop = null; // ends whatever run is waiting for
  let reconnectAsked = false;
  let wakeReconnect = null;
  // The bot has one connection at a time, so every socket is counted from the moment its dial
  // begins until its close is over or its dial is known to have failed. One of them is `live`;
  // the others are here, and nothing is dialed while there is one (released):
  const closing = new Set(); // the sockets that were left and whose close is not over
  let dialing = 0; // the dials that were given up and have not ended: each may still open a socket
  let wakeFree = null;
  const stats = { connections: 0, refusedFrames: 0, refusedCallbacks: 0 };

  function report(next) {
    status = next;
    try {
      onStatus(next);
    } catch (_) {
      // A listener's failure is not the connection's.
    }
  }

  // Waits for a time, or until stop. Resolves true when stopped.
  function pause(ms) {
    return new Promise((resolve) => {
      if (stopped) return resolve(true);
      const id = timers.setTimeout(() => {
        wakeStop = null;
        resolve(stopped);
      }, ms);
      wakeStop = () => {
        timers.clearTimeout(id);
        wakeStop = null;
        resolve(true);
      };
    });
  }

  // Waits for reconnect() or stop. Resolves true when stopped.
  function awaitReconnect() {
    return new Promise((resolve) => {
      if (stopped) return resolve(true);
      if (reconnectAsked) {
        reconnectAsked = false;
        return resolve(false);
      }
      const done = (value) => {
        wakeStop = null;
        wakeReconnect = null;
        resolve(value);
      };
      wakeStop = () => done(true);
      wakeReconnect = () => done(false);
    });
  }

  const freed = () => {
    if (closing.size === 0 && dialing === 0 && wakeFree) wakeFree();
  };

  // Closes a socket that is left. Until its close is over it may still be a connection of the
  // bot's at the service, so it is kept in `closing` and nothing is dialed meanwhile (released).
  // A close that fails is over too: the host ends the connection whatever became of the
  // handshake.
  function release(socket) {
    closing.add(socket);
    const over = () => {
      closing.delete(socket);
      freed();
    };
    let closed;
    try {
      closed = Promise.resolve(socket.close());
    } catch (_) {
      closed = Promise.resolve();
    }
    closed.then(over, over);
  }

  // Waits until no socket is left over from before: every socket that was left is closed, and
  // every dial that was given up has failed or had the socket it opened closed. Resolves "free",
  // "stopped" when stop came first, or "stuck" when that is not so within the budget.
  function released() {
    return new Promise((resolve) => {
      if (stopped) return resolve("stopped");
      if (closing.size === 0 && dialing === 0) return resolve("free");
      const done = (how) => {
        timers.clearTimeout(timer);
        wakeStop = null;
        wakeFree = null;
        resolve(how);
      };
      const timer = timers.setTimeout(() => done("stuck"), CLOSE_BUDGET_MS);
      wakeStop = () => done("stopped");
      wakeFree = () => done("free");
    });
  }

  // Opens a socket within the acknowledgement budget, and resolves it or null. Nothing is dialed
  // after stop. A dial that is given up, in time or at stop, has not ended: the host may still
  // open its socket. It is counted in `dialing` until it fails, or until it opens, and then its
  // socket is closed unused and kept in `closing` as every socket that is left.
  function dial() {
    return new Promise((resolve) => {
      if (stopped) return resolve(null);
      let givenUp = false;
      const giveUp = () => {
        givenUp = true;
        dialing++;
        timers.clearTimeout(timer);
        wakeStop = null;
        resolve(null);
      };
      const ended = (socket) => {
        if (givenUp) {
          if (socket) release(socket);
          dialing--;
          freed();
          return;
        }
        timers.clearTimeout(timer);
        wakeStop = null;
        resolve(socket || null);
      };
      const timer = timers.setTimeout(giveUp, ACK_BUDGET_MS);
      wakeStop = giveUp;
      let opening;
      try {
        opening = Promise.resolve(openSocket());
      } catch (_) {
        return ended(null);
      }
      opening.then(ended, () => ended(null));
    });
  }

  // Serves one socket until it is to be left. Resolves { status, healthy }.
  function serve(socket) {
    return new Promise((resolve) => {
      const generation = randomToken();
      let request = randomToken();
      let expected = COMMANDS.subscribe;
      let healthy = false;
      let done = false;
      let ackTimer = 0;
      let heartbeat = 0;
      const used = new Set([request]);
      const pending = new Map(); // request id -> { command, settle, timer }

      const finish = (next) => {
        if (done) return;
        done = true;
        timers.clearTimeout(ackTimer);
        timers.clearTimeout(heartbeat);
        if (live === connection) live = null;
        const reason = next === STATUS.disabled ? "stopped" : "connection_lost";
        for (const [id, wait] of Array.from(pending)) wait.settle({ state: OUTCOME.uncertain, reason, requestId: id });
        release(socket);
        resolve({ status: next, healthy });
      };

      const write = (frame) => {
        let sending;
        try {
          sending = Promise.resolve(socket.send(JSON.stringify(frame)));
        } catch (err) {
          sending = Promise.reject(err);
        }
        return sending;
      };

      const armAck = () => {
        timers.clearTimeout(ackTimer);
        ackTimer = timers.setTimeout(() => finish(STATUS.reconnecting), ACK_BUDGET_MS);
      };

      const beat = () => {
        heartbeat = timers.setTimeout(() => {
          if (done) return;
          beat();
          if (!healthy || request !== "") return;
          request = randomToken();
          expected = COMMANDS.ping;
          used.add(request);
          armAck();
          write(pingFrame(request)).catch(() => finish(STATUS.reconnecting));
        }, HEARTBEAT_MS);
      };

      // Sends one frame of the host's and resolves how it ended. `onWritten`, when given, is
      // called once the socket took the frame.
      const deliver = (frame, onWritten) =>
        new Promise((settleOutcome) => {
          const id = frame.headers.req_id;
          if (done || !healthy) return settleOutcome({ state: OUTCOME.notWritten, reason: "not_connected", requestId: id });
          if (used.has(id)) return settleOutcome({ state: OUTCOME.notWritten, reason: "request_reused", requestId: id });
          used.add(id);
          let over = false;
          const wait = {
            command: frame.cmd,
            settle: (outcome) => {
              if (over) return;
              over = true;
              timers.clearTimeout(wait.timer);
              pending.delete(id);
              settleOutcome(outcome);
            },
            timer: 0,
          };
          // The budget runs from the write, as the Go store's does from the attempt it records.
          wait.timer = timers.setTimeout(() => wait.settle({ state: OUTCOME.uncertain, reason: "ack_timeout", requestId: id }), ACK_BUDGET_MS);
          pending.set(id, wait);
          write(frame).then(
            () => {
              if (typeof onWritten === "function") onWritten();
            },
            () => {
              // The socket took no whole frame, so the service read none. The connection is
              // of no more use.
              wait.settle({ state: OUTCOME.notWritten, reason: "write_failed", requestId: id });
              finish(STATUS.reconnecting);
            },
          );
        });

      const acknowledge = (frame) => {
        const wait = pending.get(frame.requestId);
        const matches = wait !== undefined && (frame.command === "" || frame.command === wait.command);
        if (matches) {
          if (frame.code === 0) wait.settle({ state: OUTCOME.accepted, requestId: frame.requestId });
          else wait.settle({ state: OUTCOME.failed, reason: "rejected", errcode: frame.code, requestId: frame.requestId });
        }
        try {
          onAcknowledgement({ generation, requestId: frame.requestId, command: frame.command, errcode: frame.code, settled: matches });
        } catch (_) {
          // A listener's failure is not the connection's.
        }
      };

      const receive = (text) => {
        let frame;
        try {
          frame = decodeFrame(text);
        } catch (_) {
          stats.refusedFrames++;
          return;
        }
        if (request !== "" && frame.requestId === request && frame.code !== null && (frame.command === "" || frame.command === expected)) {
          if (frame.code !== 0) return finish(expected === COMMANDS.subscribe ? STATUS.rejected : STATUS.reconnecting);
          request = "";
          timers.clearTimeout(ackTimer);
          if (!healthy) {
            healthy = true;
            report(STATUS.connected);
          }
          return;
        }
        if (!healthy) return;
        if (frame.code !== null) return acknowledge(frame);
        if (frame.command === COMMANDS.eventCallback) {
          if (displacedEvent(frame)) finish(STATUS.displaced);
          return;
        }
        let message;
        try {
          message = parseCallback(frame, botId);
        } catch (_) {
          stats.refusedCallbacks++;
          return;
        }
        try {
          const handled = onCallback(message, { generation });
          if (handled && typeof handled.catch === "function") handled.catch(() => {});
        } catch (_) {
          // A listener's failure is not the connection's.
        }
      };

      const connection = { generation, deliver, finish, healthy: () => healthy && !done };
      live = connection;
      stats.connections++;

      (async () => {
        for (;;) {
          let frame;
          try {
            frame = await socket.nextFrame();
          } catch (_) {
            break;
          }
          if (done || !frame || frame.done) break;
          if (frame.binary || typeof frame.data !== "string") continue;
          receive(frame.data);
          if (done) break;
        }
        finish(STATUS.reconnecting);
      })();

      armAck();
      beat();
      write(subscribeFrame(request, botId, secret)).catch(() => finish(STATUS.reconnecting));
    });
  }

  /**
   * Connects and stays connected until stop(). Resolves after stop; rejects at once without
   * credentials or when it is running already. After the service refuses the credentials or
   * gives the bot's place to another connection, it waits for reconnect() and dials nothing.
   *
   * Nothing is dialed while a socket that was left is still closing, or while a dial that was
   * given up may still open one. The wait for that begins when run() is next about to dial: after
   * the wait to dial again, or at reconnect(). Should it not be over in CLOSE_BUDGET_MS, run()
   * rejects and dials nothing: there may still be a connection of the bot's, and only the host,
   * which can take the module's sockets away, can start again.
   */
  async function run() {
    if (!identifier(botId) || typeof secret !== "string" || secret === "") throw new Error("missing WeCom credentials");
    if (typeof openSocket !== "function" || typeof randomToken !== "function") throw new Error("missing WeCom socket");
    if (running) throw new Error("WeCom connection already running");
    running = true;
    stopped = false;
    reconnectAsked = false;
    try {
      let delay = RECONNECT_MIN_MS;
      report(STATUS.connecting);
      while (!stopped) {
        const before = await released();
        if (before === "stuck") throw new Error(closing.size > 0 ? "WeCom socket did not close" : "WeCom dial did not end");
        // Stop may have come since, also with nothing to wait for: dial() opens nothing then.
        const socket = await dial();
        if (socket !== null) {
          if (stopped) {
            release(socket);
            break;
          }
          const served = await serve(socket);
          if (served.status === STATUS.rejected || served.status === STATUS.displaced) {
            report(served.status);
            if (exitOnStopState) {
              if (served.status === STATUS.rejected) throw new Error("WeCom rejected bot credentials");
              return;
            }
            if (await awaitReconnect()) break;
            report(STATUS.connecting);
            delay = RECONNECT_MIN_MS;
            continue;
          }
          if (served.healthy) delay = RECONNECT_MIN_MS;
        }
        if (stopped) break;
        report(STATUS.reconnecting);
        const quarter = Math.floor(delay / 4);
        if (await pause(delay - quarter + Math.floor(random() * (quarter + 1)))) break;
        delay = Math.min(delay * 2, RECONNECT_MAX_MS);
      }
    } finally {
      running = false;
      report(STATUS.disabled);
    }
  }

  /** Ends run() at once: the socket is closed and no wait is sat out. */
  function stop() {
    stopped = true;
    if (live) live.finish(STATUS.disabled);
    if (wakeStop) wakeStop();
  }

  /** Lets run() dial again after credentials_rejected or displaced. Kept until it is used. */
  function reconnect() {
    if (wakeReconnect) wakeReconnect();
    else if (running && !stopped) reconnectAsked = true;
  }

  const refused = (reason, requestId) => Promise.resolve({ state: OUTCOME.notWritten, reason, requestId });

  /**
   * Answers a callback on the connection it came on: { generation, requestId, streamId, content }.
   * Resolves an outcome. A request is answered once per connection; the answer is never sent
   * again here.
   */
  function reply(req) {
    let frame;
    try {
      frame = finishedReply(req.requestId, req.streamId, req.content);
    } catch (_) {
      return refused("invalid_frame", req && req.requestId);
    }
    if (!live || !live.healthy()) return refused("not_connected", req.requestId);
    if (live.generation !== req.generation) return refused("stale_connection", req.requestId);
    return live.deliver(frame);
  }

  /**
   * Sends one proactive Markdown message: { chatId, content, limit }. Resolves an outcome with
   * the request id it was sent under.
   */
  function sendMarkdown(req) {
    const requestId = randomToken();
    let frame;
    try {
      frame = markdownFrame(requestId, req.chatId, req.content, req.limit);
    } catch (_) {
      return refused("invalid_frame", requestId);
    }
    if (!live || !live.healthy()) return refused("not_connected", requestId);
    const generation = live.generation;
    return live.deliver(frame).then((outcome) => ({ ...outcome, generation }));
  }

  /**
   * Sends the parts planParts made, in order, from part `from` (0 unless given), each after the
   * one before it was accepted: { chatId, parts, limit, from }. It stops at the first part that
   * was not accepted and sends no part twice. Resolves { state, accepted, total, outcomes }:
   * `accepted` is how many parts the service has now, counting those before `from`.
   */
  async function sendParts(req) {
    const parts = Array.isArray(req.parts) ? req.parts : [];
    const outcomes = [];
    let accepted = Number.isInteger(req.from) && req.from > 0 ? req.from : 0;
    if (parts.length === 0 || parts.length > MAX_PARTS || accepted >= parts.length) {
      return { state: OUTCOME.notWritten, reason: "invalid_frame", accepted, total: parts.length, outcomes };
    }
    for (let i = accepted; i < parts.length; i++) {
      const outcome = await sendMarkdown({ chatId: req.chatId, content: parts[i], limit: req.limit });
      outcomes.push({ ...outcome, part: i });
      if (outcome.state !== OUTCOME.accepted) {
        return { state: outcome.state, reason: outcome.reason, errcode: outcome.errcode, accepted, total: parts.length, outcomes };
      }
      accepted++;
    }
    return { state: OUTCOME.accepted, accepted, total: parts.length, outcomes };
  }

  /**
   * Writes one message the host made, under the request the host named, on the connection the
   * host names: { generation, command, requestId, streamId, recipient, content }. `command` is
   * aibot_respond_msg (a finished reply to the callback `requestId`, on stream `streamId`) or
   * aibot_send_msg (Markdown to `recipient`). It is written once and never again.
   *
   * Returns two promises. `written` resolves as soon as it is known whether the frame left:
   * { state: "written" }, { state: "not_written", reason } when it certainly did not, and
   * { state: "uncertain", reason } when that cannot be told. `outcome` resolves how it ended,
   * as every send's does.
   */
  function write(req) {
    const requestId = req && req.requestId;
    const never = (reason) => {
      const outcome = refused(reason, requestId);
      return { written: Promise.resolve({ state: OUTCOME.notWritten, reason }), outcome };
    };
    let frame;
    try {
      if (req.command === COMMANDS.respond) frame = finishedReply(requestId, req.streamId, req.content);
      else if (req.command === COMMANDS.send) frame = markdownFrame(requestId, req.recipient, req.content, PASSIVE_LIMIT);
      else throw new FrameError();
    } catch (_) {
      return never("invalid_frame");
    }
    if (!live || !live.healthy()) return never("not_connected");
    if (typeof req.generation !== "string" || live.generation !== req.generation) return never("stale_connection");
    let left;
    const written = new Promise((resolve) => {
      left = resolve;
    });
    const outcome = live.deliver(frame, () => left({ state: "written" }));
    outcome.then((ended) => {
      // An outcome before the socket said the frame left: an answer means it did.
      if (ended.state === OUTCOME.notWritten) left({ state: OUTCOME.notWritten, reason: ended.reason });
      else if (ended.state === OUTCOME.uncertain) left({ state: OUTCOME.uncertain, reason: ended.reason });
      else left({ state: "written" });
    });
    return { written, outcome };
  }

  return Object.freeze({
    run,
    stop,
    reconnect,
    reply,
    sendMarkdown,
    sendParts,
    write,
    status: () => status,
    generation: () => (live && live.healthy() ? live.generation : ""),
    stats: () => ({ ...stats }),
  });
}

/**
 * A session on a channel module's host: the credentials are the settings `bot_id` and
 * `bot_secret`, the socket is host.openWebSocket's and the tokens are host.crypto's. `options`
 * are createSession's; `endpoint` is for tests.
 */
export function hostSession(host, options = {}) {
  const config = host.config || {};
  const configuredEndpoint = typeof config.endpoint === "string" ? config.endpoint.trim() : "";
  const endpoint = options.endpoint || configuredEndpoint || ENDPOINT;
  return createSession({
    ...options,
    botId: typeof config.bot_id === "string" ? config.bot_id.trim() : "",
    secret: typeof config.bot_secret === "string" ? config.bot_secret.trim() : "",
    openSocket: () => host.openWebSocket(endpoint),
    randomToken: () => host.crypto.randomHex(16),
  });
}
