// The test module of transport.js (internal/plugins/builtin/channel-wecom). internal/channelruntime/pluginchannel/wecom_transport_test.go
// loads it as a channel entry beside transport.js and calls its functions: `frames` and
// `outbound` run the shared cases through the codec, `scenario` drives a session over fake
// sockets and a fake clock, and `run` with the `live*` functions serves a real socket.

import * as wecom from "./transport.js";

const BOT = "fixture-bot";
const SECRET = "fixture-secret-0f3a9c";

// ---------------------------------------------------------------------------------------------
// The codec against the shared cases
// ---------------------------------------------------------------------------------------------

function frames(host, req) {
  return req.cases.map((c) => {
    let frame;
    try {
      frame = wecom.decodeFrame(c.raw);
    } catch (err) {
      return { frame: null, callback: null, error: String(err && err.message) };
    }
    const out = { frame: { command: frame.command, requestId: frame.requestId, code: frame.code }, callback: null };
    try {
      out.callback = wecom.privateCallback(frame, c.bot);
    } catch (err) {
      out.error = String(err && err.message);
    }
    return out;
  });
}

function textOf(runs) {
  let out = "";
  for (const [unit, count] of runs) out += unit.repeat(count);
  return out;
}

function outbound(host, req) {
  return req.cases.map((c) => {
    const text = textOf(c.text);
    try {
      if (c.kind === "parts") {
        const parts = wecom.planParts(c.label || "", text, c.limit);
        return {
          error: false,
          count: parts.length,
          sizes: parts.map((p) => wecom.utf8Length(p)),
          sha256: host.crypto.sha256Hex(parts.map((p) => p + "\u0000").join("")),
          // What the session would make of each part: a frame within the limit.
          framed: wecom.validLimit(c.limit) ? parts.every((p) => wecom.markdownFrame("r", "fixture-user", p, c.limit).body.markdown.content === p) : null,
        };
      }
      const frame = wecom.finishedReply(c.request, c.stream, text);
      return { error: false, frame, size: wecom.utf8Length(text), sha256: host.crypto.sha256Hex(frame.body.stream.content) };
    } catch (err) {
      return { error: true, name: err && err.name };
    }
  });
}

// ---------------------------------------------------------------------------------------------
// A fake clock and fake sockets
// ---------------------------------------------------------------------------------------------

function world(options = {}) {
  let now = 0;
  let seq = 1;
  let tokens = 0;
  const timers = new Map();
  const sockets = [];
  const statuses = [];
  const callbacks = [];
  const acks = [];
  const dials = [];
  const w = {
    random: 0,
    answerPings: true,
    // What the next dial does: "open" (the default), "fail", "hang", or a function.
    dial: "open",
    sockets,
    statuses,
    callbacks,
    acks,
    dials,
    timers,
    now: () => now,
    // The most sockets that were open at once: a socket is open until its close is over.
    mostOpen: 0,
  };

  const settle = async () => {
    for (let i = 0; i < 60; i++) await null;
  };
  w.settle = settle;
  // Runs every timer that is due within `ms`, in order, and lets the promises settle between.
  w.advance = async (ms) => {
    const end = now + ms;
    for (;;) {
      await settle();
      let next = null;
      for (const [id, t] of timers) {
        if (t.at <= end && (next === null || t.at < next.at || (t.at === next.at && id < next.id))) next = { id, at: t.at, fn: t.fn };
      }
      if (next === null) break;
      timers.delete(next.id);
      now = next.at;
      next.fn();
    }
    now = end;
    await settle();
  };

  function socket() {
    const queue = [];
    const waiters = [];
    const s = {
      sent: [],
      pings: [],
      closed: false,
      closes: 0,
      // False once the close is over: until then the socket is still a connection.
      open: true,
      // How close() ends: "ok" (at once), "hold" (when finishClose is called), "never", or
      // "throw" (it fails).
      closing: "ok",
      finishClose: () => {},
      // "ok", "throw" (the write fails) or "hang" (the write never ends).
      write: "ok",
      send(text) {
        if (s.closed) return Promise.reject(new Error("websocket is closed"));
        if (s.write === "throw") return Promise.reject(new Error("write tcp: broken pipe " + SECRET));
        if (s.write === "hang") return new Promise(() => {});
        const frame = typeof text === "string" ? JSON.parse(text) : text;
        // The service answers a ping, unless the scenario is about one that is not answered.
        if (frame.cmd === "ping" && w.answerPings) {
          s.pings.push(frame);
          s.ack(frame.headers.req_id);
        } else s.sent.push(frame);
        return Promise.resolve();
      },
      nextFrame() {
        if (queue.length > 0) return Promise.resolve(queue.shift());
        if (s.closed) return Promise.resolve({ done: true });
        return new Promise((resolve) => waiters.push(resolve));
      },
      close() {
        s.closes++;
        s.closed = true;
        while (waiters.length > 0) waiters.shift()({ done: true });
        if (s.closing === "never") return new Promise(() => {});
        if (s.closing === "hold") {
          return new Promise((resolve) => {
            s.finishClose = () => {
              s.open = false;
              resolve();
            };
          });
        }
        s.open = false;
        if (s.closing === "throw") return Promise.reject(new Error("close: broken pipe " + SECRET));
        return Promise.resolve();
      },
      give(frame) {
        if (waiters.length > 0) waiters.shift()(frame);
        else queue.push(frame);
      },
      // A text frame from the service: a string as it is, anything else as JSON.
      push(data) {
        s.give({ done: false, binary: false, data: typeof data === "string" ? data : JSON.stringify(data) });
      },
      pushBinary(dataBase64) {
        s.give({ done: false, binary: true, dataBase64 });
      },
      // The service closes the connection.
      end() {
        s.closed = true;
        s.give({ done: true });
      },
      // The read fails, as a connection that breaks does.
      breakRead() {
        s.closed = true;
        if (waiters.length > 0) waiters.shift()(Promise.reject(new Error("read: connection reset")));
      },
      ack(requestId, errcode = 0, cmd) {
        const frame = { headers: { req_id: requestId }, errcode, errmsg: errcode === 0 ? "ok" : "refused" };
        if (cmd !== undefined) frame.cmd = cmd;
        s.push(frame);
      },
    };
    sockets.push(s);
    w.mostOpen = Math.max(w.mostOpen, sockets.filter((x) => x.open).length);
    return s;
  }
  w.socket = socket;

  w.session = wecom.createSession({
    botId: options.botId === undefined ? BOT : options.botId,
    secret: options.secret === undefined ? SECRET : options.secret,
    openSocket: () => {
      dials.push(now);
      const how = w.dial;
      if (typeof how === "function") return how();
      if (how === "fail") return Promise.reject(new Error("dial tcp: refused " + SECRET));
      if (how === "hang") return new Promise(() => {});
      return Promise.resolve(socket());
    },
    randomToken: () => "t" + ++tokens,
    random: () => w.random,
    timers: {
      setTimeout: (fn, ms) => {
        const id = seq++;
        timers.set(id, { at: now + ms, fn });
        return id;
      },
      clearTimeout: (id) => {
        timers.delete(id);
      },
    },
    onStatus: (s) => statuses.push(s),
    onCallback: options.onCallback || ((m, c) => callbacks.push({ message: m, generation: c.generation })),
    onAcknowledgement: (a) => acks.push(a),
  });

  // Starts run() and keeps how it ended.
  w.start = () => {
    w.ended = false;
    w.error = null;
    w.running = w.session.run().then(
      () => {
        w.ended = true;
      },
      (err) => {
        w.ended = true;
        w.error = String(err && err.message);
      },
    );
  };
  // Starts, and subscribes on the first socket.
  w.connect = async () => {
    w.start();
    await settle();
    const s = sockets[sockets.length - 1];
    s.ack(s.sent[0].headers.req_id);
    await settle();
    return s;
  };
  return w;
}

function callbackFrame(over = {}, requestId = "callback") {
  return {
    cmd: "aibot_msg_callback",
    headers: { req_id: requestId },
    body: { aibotid: BOT, chattype: "single", from: { userid: "fixture-user" }, msgid: "message", msgtype: "text", text: { content: "你好" }, ...over },
  };
}

function checker() {
  const failures = [];
  // The same value whatever order its fields were written in.
  const canonical = (v) => {
    if (Array.isArray(v)) return v.map(canonical);
    if (v && typeof v === "object") {
      const out = {};
      for (const k of Object.keys(v).sort()) out[k] = canonical(v[k]);
      return out;
    }
    return v;
  };
  const same = (a, b) => JSON.stringify(canonical(a)) === JSON.stringify(canonical(b));
  return {
    failures,
    ok(cond, what) {
      if (!cond) failures.push(what);
    },
    eq(got, want, what) {
      if (!same(got, want)) failures.push(what + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
    },
  };
}

// ---------------------------------------------------------------------------------------------
// Scenarios
// ---------------------------------------------------------------------------------------------

const scenarios = {
  // The subscription goes out first, and messages are handed over once it is acknowledged.
  async subscribe_and_private_text(t, fixture) {
    const w = world();
    w.start();
    await w.settle();
    t.eq(w.statuses, ["connecting"], "status before the subscription is acknowledged");
    const s = w.sockets[0];
    t.eq(s.sent, [{ cmd: "aibot_subscribe", headers: { req_id: "t2" }, body: { bot_id: BOT, secret: SECRET } }], "the subscription");
    t.eq(Object.keys(s.sent[0]).sort(), Object.keys(fixture.subscribe).sort(), "the subscription's fields, against the SDK's");
    t.eq(Object.keys(s.sent[0].body).sort(), Object.keys(fixture.subscribe.body).sort(), "the subscription body's fields, against the SDK's");
    t.eq(w.session.generation(), "", "generation before the subscription is acknowledged");

    // A message that comes before the acknowledgement is not handed over.
    s.push(fixture.text);
    await w.settle();
    t.eq(w.callbacks.length, 0, "messages handed over before the subscription is acknowledged");

    s.ack("t2");
    await w.settle();
    t.eq(w.statuses, ["connecting", "connected"], "status after the acknowledgement");
    t.eq(w.session.generation(), "t1", "generation after the acknowledgement");

    s.push(fixture.text);
    s.push(fixture.voice);
    s.push(callbackFrame({ from: { userid: "fixture-user", corpid: "corp-1" }, create_time: 1767250000, quote: { msgtype: "text" }, msgid: "third" }, "third"));
    await w.settle();
    t.eq(w.callbacks, [
      {
        message: { requestId: "callback", messageId: "message", botId: BOT, organization: null, senderId: "fixture-user", chatType: "single", type: "text", text: "你好", quoted: false, createdAt: null },
        generation: "t1",
      },
      {
        message: { requestId: "voice", messageId: "voice", botId: BOT, organization: null, senderId: "fixture-user", chatType: "single", type: "voice", text: null, quoted: true, createdAt: null },
        generation: "t1",
      },
      {
        message: { requestId: "third", messageId: "third", botId: BOT, organization: "corp-1", senderId: "fixture-user", chatType: "single", type: "text", text: "你好", quoted: true, createdAt: 1767250000000 },
        generation: "t1",
      },
    ], "the messages handed over");
    t.ok(!("senderIsOwner" in w.callbacks[0].message) && !("owner" in w.callbacks[0].message), "the record says nothing about the owner");
    w.session.stop();
    await w.settle();
  },

  // What is not a private message of this bot's is dropped, and the connection stays.
  async rejected_callbacks(t) {
    const w = world();
    const s = await w.connect();
    const refused = [
      callbackFrame({ chattype: "group" }),
      callbackFrame({ aibotid: "someone-else" }),
      callbackFrame({ chatid: "room-1" }),
      callbackFrame({ chatid: null }),
      callbackFrame({ from: { userid: "fixture-user", corpid: null } }),
      callbackFrame({ from: { userid: "fixture user" } }),
      callbackFrame({ from: { userid: BOT } }),
      callbackFrame({ create_time: 0 }),
      callbackFrame({ text: { content: "  " } }),
      callbackFrame({ msgtype: "voice" }),
      callbackFrame({ msgtype: "event" }),
    ];
    for (const frame of refused) s.push(frame);
    const malformed = [
      '{"cmd":"aibot_msg_callback","headers":{"req_id":"callback","Req_ID":"other"},"body":{}}',
      JSON.stringify(callbackFrame()).replace('"msgid"', '"MSGID"'),
      JSON.stringify(callbackFrame()).replace('"msgid":"message"', '"msgid":"message","msgid":"other"'),
      "not json",
      "",
      '{"headers":{"req_id":"with space"},"errcode":0}',
    ];
    for (const raw of malformed) s.push(raw);
    s.pushBinary("AAEC");
    s.push(callbackFrame({ msgid: "kept" }, "kept"));
    await w.settle();
    t.eq(w.callbacks.map((c) => c.message.messageId), ["kept"], "the messages handed over");
    t.eq(w.session.stats(), { connections: 1, refusedFrames: malformed.length, refusedCallbacks: refused.length }, "what was refused");
    t.eq(w.statuses, ["connecting", "connected"], "status");
    t.ok(!s.closed, "the socket stays open");
    w.session.stop();
    await w.settle();
  },

  // A ping every 30 seconds while nothing else is outstanding; an acknowledged one keeps the
  // connection, and one that is not acknowledged in 5 seconds ends it.
  async keepalive(t) {
    const w = world();
    w.answerPings = false;
    const s = await w.connect();
    await w.advance(29999);
    t.eq(s.sent.length, 1, "frames sent before the first heartbeat");
    await w.advance(1);
    t.eq(s.sent[1], { cmd: "ping", headers: { req_id: "t3" } }, "the first ping");
    s.ack("t3");
    await w.advance(29999);
    t.eq(s.sent.length, 2, "frames sent before the second heartbeat");
    t.ok(!s.closed, "an acknowledged ping keeps the socket");
    await w.advance(1);
    t.eq(s.sent[2], { cmd: "ping", headers: { req_id: "t4" } }, "the second ping, under a new request");
    // An acknowledgement of another request does not count.
    s.ack("t3");
    await w.advance(4999);
    t.ok(!s.closed, "the socket is kept for the whole budget");
    await w.advance(1);
    t.ok(s.closed, "a ping that is not acknowledged in 5 seconds closes the socket");
    t.eq(w.statuses, ["connecting", "connected", "reconnecting"], "status");
    t.eq(w.dials.length, 1, "dials before the wait is over");
    // The session was healthy: the wait starts from a second, less up to a quarter.
    await w.advance(749);
    t.eq(w.dials.length, 1, "dials a millisecond before the wait is over");
    await w.advance(1);
    t.eq(w.dials.length, 2, "dials after the wait");
    t.eq(w.sockets[1].sent[0].cmd, "aibot_subscribe", "the new socket subscribes");
    t.ok(w.sockets[1].sent[0].headers.req_id !== "t2", "under a new request");
    w.session.stop();
    await w.settle();
  },

  // A ping is not sent while the subscription is outstanding, and one the service refuses ends
  // the connection.
  async keepalive_refused(t) {
    const w = world();
    w.answerPings = false;
    const s = await w.connect();
    await w.advance(30000);
    s.ack(s.sent[1].headers.req_id, 42001);
    await w.settle();
    t.ok(s.closed, "a refused ping closes the socket");
    t.eq(w.statuses, ["connecting", "connected", "reconnecting"], "status: a refused ping is not a refused credential");
    w.session.stop();
    await w.settle();
  },

  // A connection that says nothing: the subscription is not acknowledged in 5 seconds.
  async stale_connection(t) {
    const w = world();
    w.random = 0;
    w.start();
    await w.advance(4999);
    t.ok(!w.sockets[0].closed, "the socket is kept for the whole budget");
    await w.advance(1);
    t.ok(w.sockets[0].closed, "the socket is closed when the subscription is not acknowledged");
    t.eq(w.statuses, ["connecting", "reconnecting"], "status");
    // Never healthy: each wait is twice the one before, up to a minute.
    const waits = [];
    for (let i = 0; i < 9; i++) {
      const before = w.now();
      const dialed = w.dials.length;
      for (let step = 0; step < 70000 && w.dials.length === dialed; step += 250) await w.advance(250);
      waits.push(w.now() - before);
      await w.advance(5000); // the new socket's subscription runs out too
    }
    t.eq(waits, [750, 1500, 3000, 6000, 12000, 24000, 45000, 45000, 45000], "the waits with no jitter");
    t.ok(w.statuses.every((s) => s === "connecting" || s === "reconnecting"), "status never says connected");
    w.session.stop();
    await w.settle();
    t.ok(w.ended, "run ends");
  },

  // The wait has up to a quarter of jitter, and starts over after a healthy session.
  async backoff_jitter_and_reset(t) {
    const w = world();
    w.dial = "fail";
    w.random = 0.999;
    w.start();
    await w.settle();
    const at = [];
    let seen = w.dials.length;
    const watch = async (ms) => {
      for (let step = 0; step < ms; step += 1) {
        await w.advance(1);
        if (w.dials.length !== seen) {
          seen = w.dials.length;
          at.push(w.now());
        }
      }
    };
    await watch(7100);
    t.eq(at, [1000, 3000, 6999], "dials with the most jitter: after 1000, 2000 and 3999 ms");
    // A session that was healthy starts the wait over.
    w.dial = "open";
    await w.advance(8000);
    const s = w.sockets[w.sockets.length - 1];
    s.ack(s.sent[0].headers.req_id);
    await w.settle();
    t.eq(w.statuses[w.statuses.length - 1], "connected", "status once a dial works");
    w.random = 0;
    const lost = w.now();
    s.end();
    await w.settle();
    seen = w.dials.length;
    at.length = 0;
    await watch(800);
    t.eq(at.map((x) => x - lost), [750], "the wait after a healthy session is a second, less a quarter");
    t.ok(!JSON.stringify([w.statuses, w.error]).includes(SECRET), "a dial's error does not reach a status");
    w.session.stop();
    await w.settle();
  },

  // A dial that does not finish in 5 seconds is given up, and its socket is closed if it comes.
  async dial_timeout(t) {
    const w = world();
    w.random = 0;
    let late;
    w.dial = () => new Promise((resolve) => (late = resolve));
    w.start();
    await w.advance(4999);
    t.eq(w.statuses, ["connecting"], "status while the dial hangs");
    await w.advance(1);
    t.eq(w.statuses, ["connecting", "reconnecting"], "status after the dial is given up");
    const stray = w.socket();
    late(stray);
    await w.settle();
    t.ok(stray.closed, "a socket that opens late is closed");
    t.eq(stray.sent.length, 0, "and nothing is sent on it");
    w.session.stop();
    await w.settle();
  },

  // Refused credentials: the status says so, and nothing is dialed until reconnect().
  async credentials_rejected(t) {
    const w = world();
    w.start();
    await w.settle();
    w.sockets[0].ack("t2", 40014);
    await w.settle();
    t.ok(w.sockets[0].closed, "the socket is closed");
    t.eq(w.statuses, ["connecting", "credentials_rejected"], "status");
    await w.advance(3600000);
    t.eq(w.dials.length, 1, "dials within the hour after the refusal");
    t.eq(w.timers.size, 0, "timers left while it waits");
    const out = await w.session.reply({ generation: "t1", requestId: "callback", streamId: "final", content: "hi" });
    t.eq(out, { state: "not_written", reason: "not_connected", requestId: "callback" }, "a reply while refused");
    w.session.reconnect();
    await w.settle();
    t.eq(w.dials.length, 2, "dials after reconnect()");
    t.eq(w.statuses, ["connecting", "credentials_rejected", "connecting"], "status after reconnect()");
    const s = w.sockets[1];
    s.ack(s.sent[0].headers.req_id, 40014);
    await w.settle();
    // reconnect() asked for once, before the wait, is kept for it.
    t.eq(w.statuses[w.statuses.length - 1], "credentials_rejected", "status after a second refusal");
    w.session.stop();
    await w.settle();
    t.ok(w.ended && w.error === null, "stop ends run while it waits");
    t.eq(w.statuses[w.statuses.length - 1], "disabled", "the last status");
    t.ok(!JSON.stringify([w.statuses, w.acks, w.session.stats()]).includes(SECRET), "the secret is in no status");
  },

  // Another connection took the bot's place: the status says so, and nothing is dialed.
  async displaced(t) {
    const w = world();
    w.start();
    await w.settle();
    const event = { cmd: "aibot_event_callback", headers: { req_id: "event" }, body: { event: { eventtype: "disconnected_event" } } };
    // Before the subscription is acknowledged the event means nothing.
    w.sockets[0].push(event);
    await w.settle();
    t.ok(!w.sockets[0].closed, "an event before the acknowledgement is ignored");
    w.sockets[0].ack("t2");
    w.sockets[0].push({ cmd: "aibot_event_callback", headers: { req_id: "other" }, body: { event: { eventtype: "enter_chat" } } });
    w.sockets[0].push({ cmd: "aibot_event_callback", headers: { req_id: "odd" }, body: { event: "disconnected_event" } });
    w.sockets[0].push({ cmd: "aibot_event_callback", headers: { req_id: "acked" }, errcode: 0, body: { event: { eventtype: "disconnected_event" } } });
    await w.settle();
    t.ok(!w.sockets[0].closed, "other events are ignored");
    const pending = w.session.reply({ generation: "t1", requestId: "callback", streamId: "final", content: "hi" });
    await w.settle();
    w.sockets[0].push(event);
    await w.settle();
    t.ok(w.sockets[0].closed, "the socket is closed");
    t.eq(w.statuses, ["connecting", "connected", "displaced"], "status");
    t.eq(await pending, { state: "uncertain", reason: "connection_lost", requestId: "callback" }, "a reply that was on its way");
    await w.advance(3600000);
    t.eq(w.dials.length, 1, "dials within the hour after");
    w.session.reconnect();
    await w.settle();
    t.eq(w.dials.length, 2, "dials after reconnect()");
    w.session.stop();
    await w.settle();
    t.ok(w.ended, "run ends");
  },

  // reconnect() while connected is kept, and used when the connection is next displaced.
  async reconnect_is_kept(t) {
    const w = world();
    const s = await w.connect();
    w.session.reconnect();
    s.push({ cmd: "aibot_event_callback", headers: { req_id: "event" }, body: { event: { eventtype: "disconnected_event" } } });
    await w.settle();
    t.eq(w.statuses, ["connecting", "connected", "displaced", "connecting"], "status");
    t.eq(w.dials.length, 2, "dials");
    w.session.stop();
    await w.settle();
  },

  // The service closes the connection, or it breaks: the session waits and dials again.
  async close_and_reconnect(t) {
    const w = world();
    w.random = 0;
    const s = await w.connect();
    const pending = w.session.reply({ generation: "t1", requestId: "callback", streamId: "final", content: "hi" });
    await w.settle();
    s.end();
    await w.settle();
    t.eq(await pending, { state: "uncertain", reason: "connection_lost", requestId: "callback" }, "a reply that was written when the connection closed");
    t.eq(w.statuses, ["connecting", "connected", "reconnecting"], "status");
    t.eq(w.session.generation(), "", "generation between connections");
    await w.advance(750);
    const second = w.sockets[1];
    t.ok(second !== undefined, "a second socket is opened");
    second.ack(second.sent[0].headers.req_id);
    await w.settle();
    t.eq(w.statuses, ["connecting", "connected", "reconnecting", "connected"], "status after the new subscription");
    t.ok(w.session.generation() !== "t1" && w.session.generation() !== "", "the new connection has a generation of its own");
    // A reply to a callback of the connection before is not sent on this one.
    const stale = await w.session.reply({ generation: "t1", requestId: "older", streamId: "final", content: "hi" });
    t.eq(stale, { state: "not_written", reason: "stale_connection", requestId: "older" }, "a reply to the connection before");
    t.eq(second.sent.length, 1, "frames on the new socket");
    // A read that fails ends the connection as a close does.
    second.breakRead();
    await w.settle();
    t.eq(w.statuses[w.statuses.length - 1], "reconnecting", "status after a read fails");
    t.eq(w.session.stats().connections, 2, "connections");
    w.session.stop();
    await w.settle();
  },

  // A socket that was left is closed before the next is dialed, however long its close takes:
  // the bot never has two connections. The wait to dial again is not the wait for the close.
  async delayed_close(t) {
    const displaced = { cmd: "aibot_event_callback", headers: { req_id: "event" }, body: { event: { eventtype: "disconnected_event" } } };

    // A ping that is not acknowledged.
    let w = world();
    w.random = 0;
    w.answerPings = false;
    let s = await w.connect();
    s.closing = "hold";
    await w.advance(35000);
    t.ok(s.closed && s.open, "ping: the close of the socket has begun and is not over");
    t.eq(w.statuses, ["connecting", "connected", "reconnecting"], "ping: status");
    await w.advance(20000);
    t.eq(w.dials.length, 1, "ping: dials while the socket before is closing, long after the wait to dial again");
    s.finishClose();
    await w.settle();
    t.eq(w.dials.length, 2, "ping: dials once the close is over");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "ping: sockets open at once");

    // A subscription that is not acknowledged, and a close that is over within the wait.
    w = world();
    w.random = 0;
    w.start();
    await w.settle();
    s = w.sockets[0];
    s.closing = "hold";
    await w.advance(5000);
    t.ok(s.closed && s.open, "subscription: the close has begun and is not over");
    await w.advance(500);
    s.finishClose();
    await w.advance(249);
    t.eq(w.dials.length, 1, "subscription: dials before the wait to dial again is over");
    await w.advance(1);
    t.eq(w.dials.length, 2, "subscription: a close that is over in time does not lengthen the wait");
    w.sockets[1].closing = "hold";
    await w.advance(5000 + 1500 + 20000);
    t.eq(w.dials.length, 2, "subscription: dials while the second socket is closing");
    w.sockets[1].finishClose();
    await w.settle();
    t.eq(w.dials.length, 3, "subscription: dials once it is over");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "subscription: sockets open at once");

    // The service closes the connection: the host's close of the socket is waited for as well.
    w = world();
    w.random = 0;
    s = await w.connect();
    s.closing = "hold";
    s.end();
    await w.advance(20000);
    t.eq(w.dials.length, 1, "service close: dials while the socket is closing");
    s.finishClose();
    await w.settle();
    t.eq(w.dials.length, 2, "service close: dials once it is over");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "service close: sockets open at once");

    // Displaced, and asked to connect again before the close is over.
    w = world();
    s = await w.connect();
    s.closing = "hold";
    s.push(displaced);
    await w.settle();
    t.eq(w.statuses, ["connecting", "connected", "displaced"], "displaced: the status does not wait for the close");
    w.session.reconnect();
    await w.advance(20000);
    t.eq(w.statuses, ["connecting", "connected", "displaced", "connecting"], "displaced: status after reconnect()");
    t.eq(w.dials.length, 1, "displaced: dials while the socket is closing");
    s.finishClose();
    await w.settle();
    t.eq(w.dials.length, 2, "displaced: dials once it is over");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "displaced: sockets open at once");

    // A socket that opens after its dial was given up is closed first, too.
    w = world();
    w.random = 0;
    let late;
    w.dial = () => new Promise((resolve) => (late = resolve));
    w.start();
    await w.advance(5000);
    w.dial = "open";
    const stray = w.socket();
    stray.closing = "hold";
    late(stray);
    await w.advance(20000);
    t.ok(stray.closed && stray.sent.length === 0, "late socket: it is closed unused");
    t.eq(w.dials.length, 1, "late socket: dials while it is closing");
    stray.finishClose();
    await w.settle();
    t.eq(w.dials.length, 2, "late socket: dials once it is over");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "late socket: sockets open at once");

    // A close that fails is over: the host ends the connection whatever the handshake came to.
    w = world();
    w.random = 0;
    s = await w.connect();
    s.closing = "throw";
    s.end();
    await w.advance(750);
    t.eq(w.dials.length, 2, "failed close: dials after the wait");
    w.session.stop();
    await w.settle();
    t.ok(w.error === null && !JSON.stringify(w.statuses).includes(SECRET), "failed close: its error goes nowhere");

    // A close that is never over: nothing is dialed, and run gives up so that the host can take
    // the sockets away.
    w = world();
    w.random = 0;
    w.answerPings = false;
    s = await w.connect();
    s.closing = "never";
    await w.advance(35000);
    await w.advance(750 + 29999);
    t.ok(!w.ended, "stuck close: run waits for the whole budget");
    await w.advance(1);
    t.ok(w.ended, "stuck close: run ends when the budget is over");
    t.eq(w.error, "WeCom socket did not close", "stuck close: how run ended");
    t.eq(w.statuses, ["connecting", "connected", "reconnecting", "disabled"], "stuck close: status");
    await w.advance(3600000);
    t.eq(w.dials.length, 1, "stuck close: dials");
    t.eq(w.timers.size, 0, "stuck close: timers left");
    // Run again, it still dials nothing while that socket is there.
    w.start();
    await w.advance(29999);
    t.ok(!w.ended && w.dials.length === 1, "stuck close: a second run waits and dials nothing");
    await w.advance(1);
    t.eq([w.ended, w.error, w.dials.length], [true, "WeCom socket did not close", 1], "stuck close: the second run");

    // stop() does not wait for a close.
    w = world();
    w.random = 0;
    w.answerPings = false;
    s = await w.connect();
    s.closing = "never";
    await w.advance(35000 + 750 + 1000);
    t.ok(!w.ended, "stop: run is waiting for the close");
    w.session.stop();
    await w.settle();
    t.ok(w.ended && w.error === null, "stop: run ends at once");
    t.eq(w.timers.size, 0, "stop: timers left");
    t.eq(w.dials.length, 1, "stop: dials");
  },

  // A dial that was given up has not ended: the host goes on dialing (for up to 20 s) and may
  // still open a socket. Nothing is dialed until it is known to have failed, or until the socket
  // it opened is closed, so a handshake slower than the 5 seconds never makes a second connection.
  async slow_dial(t) {
    // It fails, long after it was given up.
    let w = world();
    w.random = 0;
    let fail;
    w.dial = () => new Promise((_, reject) => (fail = reject));
    w.start();
    await w.advance(5000);
    t.eq(w.statuses, ["connecting", "reconnecting"], "fails late: status after the dial is given up");
    w.dial = "open";
    await w.advance(15000);
    t.eq(w.dials.length, 1, "fails late: dials while the first dial has not ended, long after the wait to dial again");
    fail(new Error("dial tcp: i/o timeout " + SECRET));
    await w.settle();
    t.eq(w.dials.length, 2, "fails late: dials once the first is known to have failed");
    t.eq(w.sockets.length, 1, "fails late: sockets");
    w.session.stop();
    await w.settle();
    t.ok(w.error === null && !JSON.stringify(w.statuses).includes(SECRET), "fails late: its error goes nowhere");

    // It opens after all, and the close of its socket takes time.
    w = world();
    w.random = 0;
    let late;
    w.dial = () => new Promise((resolve) => (late = resolve));
    w.start();
    await w.advance(5000);
    w.dial = "open";
    await w.advance(1400);
    t.eq(w.dials.length, 1, "opens late: dials while the handshake goes on");
    let stray = w.socket();
    stray.closing = "hold";
    late(stray);
    await w.advance(20000);
    t.ok(stray.closed && stray.open && stray.sent.length === 0, "opens late: the socket is closed unused, and its close is not over");
    t.eq(w.dials.length, 1, "opens late: dials while it is closing");
    stray.finishClose();
    await w.settle();
    t.eq(w.dials.length, 2, "opens late: dials once its close is over");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "opens late: sockets open at once");

    // It never ends: nothing is dialed, and run gives up so that the host can take it away.
    w = world();
    w.random = 0;
    w.dial = () => new Promise(() => {});
    w.start();
    await w.advance(5000 + 750 + 29999);
    t.ok(!w.ended, "never ends: run waits for the whole budget");
    await w.advance(1);
    t.eq([w.ended, w.error], [true, "WeCom dial did not end"], "never ends: how run ended");
    t.eq(w.statuses, ["connecting", "reconnecting", "disabled"], "never ends: status");
    await w.advance(3600000);
    t.eq(w.dials.length, 1, "never ends: dials");
    t.eq(w.timers.size, 0, "never ends: timers left");

    // stop() does not wait for a dial that was given up.
    w = world();
    w.random = 0;
    w.dial = () => new Promise((resolve) => (late = resolve));
    w.start();
    await w.advance(5000 + 750 + 1000);
    t.ok(!w.ended, "stop: run is waiting for the dial");
    w.session.stop();
    await w.settle();
    t.ok(w.ended && w.error === null, "stop: run ends at once");
    t.eq(w.timers.size, 0, "stop: timers left");
    // Run again, it waits for that dial still, and for the close of the socket it opens.
    w.dial = "open";
    w.start();
    await w.advance(10000);
    t.eq(w.dials.length, 1, "stop: a second run dials nothing while the dial has not ended");
    stray = w.socket();
    stray.closing = "hold";
    late(stray);
    await w.advance(10000);
    t.eq(w.dials.length, 1, "stop: nor while its socket is closing");
    stray.finishClose();
    await w.settle();
    t.eq(w.dials.length, 2, "stop: the second run dials once it is over");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "stop: sockets open at once");

    // A dial that stop() interrupted is waited for by the next run as well.
    w = world();
    w.dial = () => new Promise((resolve) => (late = resolve));
    w.start();
    await w.settle();
    w.session.stop();
    await w.settle();
    t.ok(w.ended, "stopped while dialing: run ends");
    w.dial = "open";
    w.start();
    await w.advance(10000);
    t.eq(w.dials.length, 1, "stopped while dialing: a second run dials nothing meanwhile");
    late(w.socket());
    await w.settle();
    t.eq(w.dials.length, 2, "stopped while dialing: it dials once the late socket is closed");
    w.session.stop();
    await w.settle();
    t.eq(w.mostOpen, 1, "stopped while dialing: sockets open at once");
  },

  // stop() ends everything at once, wherever the session is.
  async stop_is_prompt(t) {
    // Connected.
    let w = world();
    let s = await w.connect();
    const pending = w.session.reply({ generation: "t1", requestId: "callback", streamId: "final", content: "hi" });
    await w.settle();
    w.session.stop();
    await w.settle();
    t.ok(s.closed, "connected: the socket is closed");
    t.ok(w.ended && w.error === null, "connected: run ends without a wait");
    t.eq(w.statuses, ["connecting", "connected", "disabled"], "connected: status");
    t.eq(w.timers.size, 0, "connected: timers left");
    t.eq(await pending, { state: "uncertain", reason: "stopped", requestId: "callback" }, "connected: a reply that was on its way");
    await w.advance(3600000);
    t.eq(w.dials.length, 1, "connected: dials after stop");
    t.eq(await w.session.reply({ generation: "t1", requestId: "later", streamId: "final", content: "hi" }), { state: "not_written", reason: "not_connected", requestId: "later" }, "a reply after stop");

    // Waiting to dial again.
    w = world();
    w.dial = "fail";
    w.start();
    await w.settle();
    t.eq(w.statuses, ["connecting", "reconnecting"], "waiting: status");
    w.session.stop();
    await w.settle();
    t.ok(w.ended, "waiting: run ends without the wait");
    t.eq(w.timers.size, 0, "waiting: timers left");

    // Dialing.
    w = world();
    let late;
    w.dial = () => new Promise((resolve) => (late = resolve));
    w.start();
    await w.settle();
    w.session.stop();
    await w.settle();
    t.ok(w.ended, "dialing: run ends without the dial");
    s = w.socket();
    late(s);
    await w.settle();
    t.ok(s.closed && s.sent.length === 0, "dialing: the socket that opens after stop is closed unused");

    // At once after run(): nothing is dialed.
    w = world();
    w.start();
    w.session.stop();
    await w.settle();
    t.ok(w.ended && w.error === null, "at once: run ends");
    t.eq(w.dials.length, 0, "at once: dials");
    t.eq(w.statuses, ["connecting", "disabled"], "at once: status");
    await w.advance(3600000);
    t.eq([w.dials.length, w.timers.size], [0, 0], "at once: dials and timers afterwards");

    // Before the subscription is acknowledged.
    w = world();
    w.start();
    await w.settle();
    w.session.stop();
    await w.settle();
    t.ok(w.ended && w.sockets[0].closed, "subscribing: run ends and the socket is closed");
    t.eq(w.statuses, ["connecting", "disabled"], "subscribing: status");

    // It can be run again afterwards.
    w.start();
    await w.settle();
    t.eq(w.sockets.length, 2, "a stopped session runs again");
    w.session.stop();
    await w.settle();
  },

  async run_refusals(t) {
    let w = world({ secret: "" });
    w.start();
    await w.settle();
    t.eq(w.error, "missing WeCom credentials", "without a secret");
    t.eq(w.dials.length, 0, "dials without a secret");
    w = world({ botId: "bot id" });
    w.start();
    await w.settle();
    t.eq(w.error, "missing WeCom credentials", "with a bot id that is not an identifier");
    w = world();
    await w.connect();
    let second = null;
    await w.session.run().catch((err) => (second = String(err.message)));
    t.eq(second, "WeCom connection already running", "a second run");
    t.eq(w.statuses, ["connecting", "connected"], "the second run changes no status");
    w.session.stop();
    await w.settle();
  },

  // A listener that throws, or whose promise rejects, does not end the connection.
  async listener_failures(t) {
    let n = 0;
    const w = world({
      onCallback: () => {
        n++;
        if (n === 1) throw new Error("listener failed");
        return Promise.reject(new Error("listener failed later"));
      },
    });
    const s = await w.connect();
    s.push(callbackFrame({}, "one"));
    s.push(callbackFrame({}, "two"));
    s.push(callbackFrame({}, "three"));
    await w.settle();
    t.eq(n, 3, "messages handed over");
    t.ok(!s.closed, "the socket stays open");
    w.session.stop();
    await w.settle();
  },

  // A passive reply: what is sent, and the four ways it ends.
  async passive_reply(t, fixture) {
    const w = world();
    const s = await w.connect();
    s.push(fixture.text);
    await w.settle();
    const message = w.callbacks[0].message;
    const generation = w.callbacks[0].generation;

    // Accepted.
    let pending = w.session.reply({ generation, requestId: message.requestId, streamId: "final", content: "你好" });
    await w.settle();
    t.eq(s.sent[1], fixture.passive, "the reply, against the SDK's");
    t.eq(wecom.fixedReply(message, "final", "你好"), fixture.passive, "fixedReply, against the SDK's");
    t.ok(!("chatid" in s.sent[1].body), "a passive reply names no chat");
    s.ack("callback", 0, "aibot_respond_msg");
    t.eq(await pending, { state: "accepted", requestId: "callback" }, "acknowledged with code 0");
    t.eq(w.acks, [{ generation: "t1", requestId: "callback", command: "aibot_respond_msg", errcode: 0, settled: true }], "the acknowledgement as the host is told it");

    // One request is answered once on a connection.
    t.eq(await w.session.reply({ generation, requestId: "callback", streamId: "again", content: "again" }), { state: "not_written", reason: "request_reused", requestId: "callback" }, "a second reply to one request");
    t.eq(s.sent.length, 2, "frames sent after the second reply was refused");

    // Refused by the service.
    pending = w.session.reply({ generation, requestId: "second", streamId: "final", content: "hi" });
    await w.settle();
    s.ack("second", 93000);
    t.eq(await pending, { state: "failed", reason: "rejected", errcode: 93000, requestId: "second" }, "acknowledged with another code");

    // An acknowledgement that names another command is not this frame's.
    pending = w.session.reply({ generation, requestId: "third", streamId: "final", content: "hi" });
    await w.settle();
    s.ack("third", 0, "aibot_send_msg");
    await w.advance(4999);
    let done = false;
    pending.then(() => (done = true));
    await w.settle();
    t.ok(!done, "the reply waits the whole budget");
    const sentBefore = s.sent.length;
    await w.advance(1);
    t.eq(await pending, { state: "uncertain", reason: "ack_timeout", requestId: "third" }, "no acknowledgement in 5 seconds");
    await w.advance(20000);
    t.eq(s.sent.length, sentBefore, "a reply whose outcome is not known is not sent again");
    t.ok(!s.closed, "the connection is kept");

    // The acknowledgement comes after all: the host is told, with `settled` false.
    s.ack("third", 0);
    await w.settle();
    t.eq(w.acks[w.acks.length - 1], { generation: "t1", requestId: "third", command: "", errcode: 0, settled: false }, "a late acknowledgement");

    // Not valid: nothing is written and nothing is cut to fit.
    const before = s.sent.length;
    t.eq(await w.session.reply({ generation, requestId: "fourth", streamId: "final", content: "a".repeat(20481) }), { state: "not_written", reason: "invalid_frame", requestId: "fourth" }, "a reply over the limit");
    t.eq(await w.session.reply({ generation, requestId: "fourth", streamId: "final", content: "你".repeat(6827) }), { state: "not_written", reason: "invalid_frame", requestId: "fourth" }, "a reply over the limit by part of a character");
    t.eq(await w.session.reply({ generation, requestId: "fourth", streamId: "final", content: "" }), { state: "not_written", reason: "invalid_frame", requestId: "fourth" }, "an empty reply");
    t.eq(await w.session.reply({ generation, requestId: "four th", streamId: "final", content: "hi" }), { state: "not_written", reason: "invalid_frame", requestId: "four th" }, "a request that is not an identifier");
    t.eq(s.sent.length, before, "frames sent for replies that are not valid");

    // Exactly the limit, with multi-byte characters up to the last byte.
    const full = "你".repeat(6826) + "ab";
    pending = w.session.reply({ generation, requestId: "fourth", streamId: "final", content: full });
    await w.settle();
    t.ok(s.sent[s.sent.length - 1].body.stream.content === full, "a reply of exactly 20480 bytes goes out whole");
    s.ack("fourth");
    t.eq((await pending).state, "accepted", "a reply of exactly 20480 bytes");
    w.session.stop();
    await w.settle();
  },

  // A write the socket refuses: nothing was sent, and the connection is made again.
  async write_failures(t) {
    const w = world();
    w.random = 0;
    const s = await w.connect();
    s.write = "throw";
    const out = await w.session.reply({ generation: "t1", requestId: "callback", streamId: "final", content: "hi" });
    t.eq(out, { state: "not_written", reason: "write_failed", requestId: "callback" }, "a reply the socket refuses");
    t.ok(!JSON.stringify(out).includes(SECRET), "the socket's error is not in the outcome");
    await w.settle();
    t.ok(s.closed, "the socket is closed");
    t.eq(w.statuses, ["connecting", "connected", "reconnecting"], "status");

    // A write that never ends is not known to have failed.
    await w.advance(750);
    const second = w.sockets[1];
    second.ack(second.sent[0].headers.req_id);
    await w.settle();
    second.write = "hang";
    const pending = w.session.sendMarkdown({ chatId: "fixture-user", content: "hi", limit: 20480 });
    await w.advance(5000);
    const hung = await pending;
    t.eq([hung.state, hung.reason], ["uncertain", "ack_timeout"], "a write that does not end in 5 seconds");

    // The subscription's own write fails.
    const w2 = world();
    w2.dial = () => {
      const x = w2.socket();
      x.write = "throw";
      return Promise.resolve(x);
    };
    w2.start();
    await w2.settle();
    t.eq(w2.statuses, ["connecting", "reconnecting"], "status when the subscription cannot be written");
    t.ok(w2.sockets[0].closed, "that socket is closed");
    w.session.stop();
    w2.session.stop();
    await w.settle();
  },

  // The host's own writes: the frame the host made, under the request it named, on the
  // connection it named, written once. Whether it left is known at once; how it ended, later.
  async host_writes(t, fixture) {
    const w = world();
    const s = await w.connect();
    const reply = { generation: "t1", command: "aibot_respond_msg", requestId: "callback", streamId: "final", content: "你好" };

    // Written, then accepted.
    let sent = w.session.write(reply);
    t.eq(await sent.written, { state: "written" }, "a reply the socket took");
    t.eq(s.sent[1], fixture.passive, "the reply, against the SDK's");
    let over = false;
    sent.outcome.then(() => (over = true));
    await w.settle();
    t.ok(!over, "the outcome waits for the service");
    s.ack("callback", 0, "aibot_respond_msg");
    t.eq(await sent.outcome, { state: "accepted", requestId: "callback" }, "the outcome of an acknowledged reply");

    // A proactive message goes to the recipient the host names, under the host's request.
    sent = w.session.write({ generation: "t1", command: "aibot_send_msg", requestId: "host-1", recipient: "fixture-user", content: "part" });
    t.eq(await sent.written, { state: "written" }, "a message the socket took");
    t.eq(s.sent[2], { cmd: "aibot_send_msg", headers: { req_id: "host-1" }, body: { chatid: "fixture-user", msgtype: "markdown", markdown: { content: "part" } } }, "the message");
    s.ack("host-1", 93000);
    t.eq(await sent.outcome, { state: "failed", reason: "rejected", errcode: 93000, requestId: "host-1" }, "a message the service refuses");

    // What never leaves: a request used before, another connection's generation, none, a
    // command that is not the host's, and a frame that is not valid.
    const before = s.sent.length;
    const never = async (req, reason, what) => {
      const refused = w.session.write(req);
      t.eq(await refused.written, { state: "not_written", reason }, what + ": whether it left");
      t.eq(await refused.outcome, { state: "not_written", reason, requestId: req.requestId }, what + ": how it ended");
    };
    await never(reply, "request_reused", "a request used before");
    await never({ ...reply, requestId: "other", generation: "t0" }, "stale_connection", "another connection's generation");
    await never({ ...reply, requestId: "other", generation: undefined }, "stale_connection", "no generation");
    await never({ ...reply, requestId: "other", command: "aibot_subscribe" }, "invalid_frame", "a command that is not the host's");
    await never({ ...reply, requestId: "other", command: undefined }, "invalid_frame", "no command");
    await never({ ...reply, requestId: "other", content: "a".repeat(20481) }, "invalid_frame", "a reply over the limit");
    await never({ ...reply, requestId: "other", streamId: "" }, "invalid_frame", "a reply without a stream");
    await never({ generation: "t1", command: "aibot_send_msg", requestId: "other", recipient: "", content: "hi" }, "invalid_frame", "a message to nobody");
    await never({ generation: "t1", command: "aibot_send_msg", requestId: "o ther", recipient: "fixture-user", content: "hi" }, "invalid_frame", "a request that is not an identifier");
    t.eq(s.sent.length, before, "frames sent for writes that were refused");

    // Written and never acknowledged: it left, and its outcome is uncertain after 5 seconds.
    sent = w.session.write({ generation: "t1", command: "aibot_send_msg", requestId: "host-2", recipient: "fixture-user", content: "hi" });
    t.eq(await sent.written, { state: "written" }, "a message nobody acknowledges");
    await w.advance(5000);
    t.eq(await sent.outcome, { state: "uncertain", reason: "ack_timeout", requestId: "host-2" }, "no acknowledgement in 5 seconds");
    const quiet = s.sent.length;
    await w.advance(2000);
    t.eq(s.sent.length, quiet, "an uncertain write is not sent again");
    s.ack("host-2", 0);
    await w.settle();
    t.eq(w.acks[w.acks.length - 1], { generation: "t1", requestId: "host-2", command: "", errcode: 0, settled: false }, "its late acknowledgement");

    // A write that never ends: nobody can tell whether it left.
    s.write = "hang";
    sent = w.session.write({ generation: "t1", command: "aibot_send_msg", requestId: "host-3", recipient: "fixture-user", content: "hi" });
    let known = false;
    sent.written.then(() => (known = true));
    await w.advance(4999);
    t.ok(!known, "a hanging write is not called written or not written before the budget is over");
    await w.advance(1);
    t.eq(await sent.written, { state: "uncertain", reason: "ack_timeout" }, "a write that does not end in 5 seconds");
    t.eq((await sent.outcome).state, "uncertain", "its outcome");

    // A write the socket refuses certainly did not leave.
    s.write = "throw";
    sent = w.session.write({ generation: "t1", command: "aibot_send_msg", requestId: "host-4", recipient: "fixture-user", content: "hi" });
    const refusedWrite = await sent.written;
    t.eq(refusedWrite, { state: "not_written", reason: "write_failed" }, "a write the socket refuses");
    t.ok(!JSON.stringify(refusedWrite).includes(SECRET), "the socket's error is not in the answer");
    await w.settle();
    t.ok(s.closed, "the socket is closed");

    // Without a connection nothing is written, and a write pending when it ends is uncertain.
    await never({ generation: "t1", command: "aibot_send_msg", requestId: "host-5", recipient: "fixture-user", content: "hi" }, "not_connected", "no connection");
    await w.advance(750);
    const second = w.sockets[1];
    second.ack(second.sent[0].headers.req_id);
    await w.settle();
    await never({ generation: "t1", command: "aibot_send_msg", requestId: "host-6", recipient: "fixture-user", content: "hi" }, "stale_connection", "the generation of the connection before");
    const next = w.session.generation();
    t.ok(next !== "" && next !== "t1", "the new connection has a generation of its own");
    sent = w.session.write({ generation: next, command: "aibot_send_msg", requestId: "host-7", recipient: "fixture-user", content: "hi" });
    t.eq(await sent.written, { state: "written" }, "a message on the new connection");
    second.end();
    t.eq(await sent.outcome, { state: "uncertain", reason: "connection_lost", requestId: "host-7" }, "a write pending when the connection ends");
    w.session.stop();
    await w.settle();
  },

  // Proactive parts: one after the other, and never one twice.
  async proactive_parts(t, fixture) {
    const w = world();
    const s = await w.connect();
    const sendFrames = () => s.sent.filter((f) => f.cmd === "aibot_send_msg");

    // One message, as the SDK writes it.
    let pending = w.session.sendMarkdown({ chatId: "fixture-user", content: "你好", limit: 20480 });
    await w.settle();
    const first = sendFrames()[0];
    t.eq({ ...first, headers: { req_id: "send" } }, fixture.proactive, "the message, against the SDK's");
    s.ack(first.headers.req_id, 0, "aibot_send_msg");
    t.eq(await pending, { state: "accepted", requestId: first.headers.req_id, generation: "t1" }, "one message accepted");

    // Three parts.
    const parts = wecom.planParts("[task-1] ", "好".repeat(40), 64);
    t.eq(parts.length, 3, "parts planned");
    t.ok(parts.every((p, i) => p.startsWith("[task-1] part " + (i + 1) + "/3\n") && wecom.utf8Length(p) <= 64), "each part has its label and fits");
    t.eq(parts.map((p) => p.split("\n")[1]).join(""), "好".repeat(40), "the parts carry the whole text");
    let before = sendFrames().length;
    let whole = w.session.sendParts({ chatId: "fixture-user", parts, limit: 64 });
    await w.settle();
    t.eq(sendFrames().length, before + 1, "only the first part goes out before it is acknowledged");
    await w.advance(1000);
    t.eq(sendFrames().length, before + 1, "the second part waits for the first one's acknowledgement");
    s.ack(sendFrames()[before].headers.req_id);
    await w.settle();
    t.eq(sendFrames().length, before + 2, "the second part follows the first one's acknowledgement");
    s.ack(sendFrames()[before + 1].headers.req_id);
    await w.settle();
    s.ack(sendFrames()[before + 2].headers.req_id);
    let result = await whole;
    t.eq([result.state, result.accepted, result.total], ["accepted", 3, 3], "all parts accepted");
    t.eq(sendFrames().slice(before).map((f) => f.body.markdown.content), parts, "the parts as they were sent");
    t.eq(new Set(s.sent.map((f) => f.headers.req_id)).size, s.sent.length, "every frame has a request of its own");

    // The second part is refused: the third is never sent.
    before = sendFrames().length;
    whole = w.session.sendParts({ chatId: "fixture-user", parts, limit: 64 });
    await w.settle();
    s.ack(sendFrames()[before].headers.req_id);
    await w.settle();
    s.ack(sendFrames()[before + 1].headers.req_id, 45009);
    result = await whole;
    t.eq([result.state, result.reason, result.errcode, result.accepted, result.total], ["failed", "rejected", 45009, 1, 3], "a refused part");
    await w.advance(20000);
    t.eq(sendFrames().length, before + 2, "no part follows a refused one");

    // The host goes on from the part that was refused.
    before = sendFrames().length;
    whole = w.session.sendParts({ chatId: "fixture-user", parts, limit: 64, from: 1 });
    await w.settle();
    t.eq(sendFrames()[before].body.markdown.content, parts[1], "sending goes on from the part named");
    s.ack(sendFrames()[before].headers.req_id);
    await w.settle();
    // The third part is not acknowledged: uncertain, and not sent again.
    await w.advance(5000);
    result = await whole;
    t.eq([result.state, result.reason, result.accepted, result.total], ["uncertain", "ack_timeout", 2, 3], "a part that is not acknowledged");
    t.eq(result.outcomes.map((o) => [o.part, o.state]), [[1, "accepted"], [2, "uncertain"]], "each part's outcome");
    await w.advance(20000);
    t.eq(sendFrames().length, before + 2, "a part whose outcome is not known is not sent again");

    // The connection ends while a part is on its way.
    before = sendFrames().length;
    whole = w.session.sendParts({ chatId: "fixture-user", parts, limit: 64 });
    await w.settle();
    s.end();
    result = await whole;
    t.eq([result.state, result.reason, result.accepted], ["uncertain", "connection_lost", 0], "a part on its way when the connection ends");
    result = await w.session.sendParts({ chatId: "fixture-user", parts, limit: 64 });
    t.eq([result.state, result.reason, result.accepted], ["not_written", "not_connected", 0], "parts while there is no connection");
    w.session.stop();
    await w.settle();
  },

  // What the session refuses to send at all.
  async proactive_refusals(t) {
    const w = world();
    const s = await w.connect();
    const reasons = [];
    for (const req of [
      { chatId: "fixture-user", content: "hi", limit: 63 },
      { chatId: "fixture-user", content: "hi", limit: 20481 },
      { chatId: "fixture-user", content: "hi", limit: 64.5 },
      { chatId: "fixture-user", content: "hi" },
      { chatId: "fixture-user", content: "", limit: 64 },
      { chatId: "fixture-user", content: "a".repeat(65), limit: 64 },
      { chatId: "fixture-user", content: "你".repeat(21) + "ab", limit: 64 },
      { chatId: "fixture user", content: "hi", limit: 64 },
      { chatId: "", content: "hi", limit: 64 },
    ]) {
      const out = await w.session.sendMarkdown(req);
      reasons.push(out.state + "/" + out.reason);
    }
    t.eq(reasons, Array(9).fill("not_written/invalid_frame"), "messages that are not valid");
    t.eq(s.sent.length, 1, "frames sent for them");
    const fits = w.session.sendMarkdown({ chatId: "fixture-user", content: "你".repeat(21) + "a", limit: 64 });
    await w.settle();
    t.eq(s.sent.length, 2, "a message of exactly the limit goes out");
    s.ack(s.sent[1].headers.req_id);
    t.eq((await fits).state, "accepted", "a message of exactly the limit");
    let result = await w.session.sendParts({ chatId: "fixture-user", parts: [], limit: 64 });
    t.eq([result.state, result.reason], ["not_written", "invalid_frame"], "no parts");
    result = await w.session.sendParts({ chatId: "fixture-user", parts: Array(100).fill("x"), limit: 64 });
    t.eq([result.state, result.reason], ["not_written", "invalid_frame"], "a hundred parts");
    result = await w.session.sendParts({ chatId: "fixture-user", parts: ["a", "b"], limit: 64, from: 2 });
    t.eq([result.state, result.reason], ["not_written", "invalid_frame"], "a start past the last part");
    t.eq(s.sent.length, 2, "frames sent for those");
    w.session.stop();
    await w.settle();
  },

  // The secret goes to the service in the subscription and nowhere else.
  async secret_stays_in_the_subscription(t) {
    const w = world();
    w.random = 0;
    const seen = [];
    w.dial = "fail";
    w.start();
    await w.advance(800);
    w.dial = "open";
    await w.advance(2000);
    const s = w.sockets[0];
    s.ack(s.sent[0].headers.req_id, 40014);
    await w.settle();
    w.session.reconnect();
    await w.settle();
    const second = w.sockets[1];
    second.ack(second.sent[0].headers.req_id);
    await w.settle();
    second.push(callbackFrame());
    second.push("not json " + SECRET);
    await w.settle();
    second.write = "throw";
    seen.push(await w.session.reply({ generation: w.session.generation(), requestId: "callback", streamId: "final", content: "hi" }));
    seen.push(await w.session.sendMarkdown({ chatId: "fixture-user", content: "hi", limit: 64 }));
    try {
      wecom.decodeFrame('{"secret":"' + SECRET + '"');
    } catch (err) {
      seen.push(String(err), err.message, err.stack || "");
    }
    w.session.stop();
    await w.settle();
    seen.push(w.statuses, w.callbacks, w.acks, w.session.stats(), w.error, w.session.status());
    t.ok(!JSON.stringify(seen).includes(SECRET), "the secret is in no status, outcome, error or record");
    const subscriptions = w.sockets.flatMap((x) => x.sent).filter((f) => JSON.stringify(f).includes(SECRET));
    t.ok(subscriptions.length === 2 && subscriptions.every((f) => f.cmd === "aibot_subscribe"), "the secret is sent in subscriptions only");
  },
};

async function scenario(host, req) {
  const t = checker();
  const fn = scenarios[req.name];
  if (!fn) return { failures: ["no scenario " + req.name] };
  try {
    await fn(t, req.fixture);
  } catch (err) {
    t.failures.push("threw: " + (err && err.stack ? err.stack : err));
  }
  return { failures: t.failures };
}

// ---------------------------------------------------------------------------------------------
// A real socket
// ---------------------------------------------------------------------------------------------

const liveState = { statuses: [], callbacks: [], acks: [], session: null, ended: false };

async function run(host) {
  if (!host.config.endpoint) return new Promise(() => {});
  liveState.session = wecom.hostSession(host, {
    endpoint: String(host.config.endpoint),
    onStatus: (s) => {
      liveState.statuses.push(s);
      host.setStatus({ state: s });
    },
    onCallback: (message, c) => liveState.callbacks.push({ message, generation: c.generation }),
    onAcknowledgement: (a) => liveState.acks.push(a),
  });
  await liveState.session.run();
  liveState.ended = true;
}

function live(host) {
  return {
    statuses: liveState.statuses,
    callbacks: liveState.callbacks,
    acks: liveState.acks,
    ended: liveState.ended,
    stats: liveState.session ? liveState.session.stats() : null,
  };
}

function liveReply(host, req) {
  return liveState.session.reply(req);
}

function liveSend(host, req) {
  return liveState.session.sendParts({ chatId: req.chatId, parts: wecom.planParts(req.label, req.text, req.limit), limit: req.limit });
}

function liveStop() {
  liveState.session.stop();
  return {};
}

function liveReconnect() {
  liveState.session.reconnect();
  return {};
}

export default {
  run,
  frames,
  outbound,
  scenario,
  scenarioNames: () => Object.keys(scenarios),
  live,
  liveReply,
  liveSend,
  liveStop,
  liveReconnect,
};
