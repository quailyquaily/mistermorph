// The built-in WeCom channel, which is a transport and nothing more. It keeps the Intelligent
// Robot socket (transport.js) and moves messages for the WeCom host (internal/wecom), which owns
// the binding, the authorization, the tasks, the approvals and the outbox.
//
// It does not use the channel host's message path: no host.deliver, no sendText, no owner list.
// A message handed to host.deliver would be answered by the generic channel runtime, which takes
// a sender for the owner on a plugin's word or a setting; the WeCom owner is the durable binding
// alone. So the host side is the bridge of internal/channelruntime/wecomchannel, which calls the
// functions below and hands what they give to the host's accept, deliver and acknowledge:
//
//   run(host)           connects and stays connected; ends when the host is stopped.
//   pull(host)          waits for what happened since the last call and returns it in order:
//                         { kind: "status", status, generation }
//                         { kind: "message", generation, record }      a private message
//                         { kind: "ack", generation, requestId, command, result }
//                       result is "accepted", "rejected" or "uncertain".
//   write(host, m)      writes one message the host made, once:
//                         { generation, command, requestId, streamId, recipient, content }
//                       and resolves as soon as it is known whether the frame left:
//                         { state: "written" | "not_written" | "uncertain", reason }
//                       What the service answered comes later, through pull.
//   reconnect(host)     dials again after credentials_rejected or displaced.
//
// Nothing here reads a setting but bot_id and bot_secret, writes to storage, or logs a message.

import { hostSession, OUTCOME } from "./transport.js";

const MAX_EVENTS = 4096;

let session = null;
let events = [];
let waiting = null;

function push(event) {
  // The host pulls all the time. Should it stop, the oldest events go first: a status that is
  // lost is followed by a newer one, and a message that is lost was never admitted.
  if (events.length >= MAX_EVENTS) events.shift();
  events.push(event);
  if (waiting) {
    const wake = waiting;
    waiting = null;
    wake();
  }
}

/** Connects with the host's settings and stays connected. `options.endpoint` is for tests. */
export async function start(host, options = {}) {
  if (session) throw new Error("WeCom connection already running");
  const made = hostSession(host, {
    endpoint: options.endpoint,
    // Only a subscribed connection has a generation: it is "" with every other status.
    onStatus: (status) => push({ kind: "status", status, generation: made.generation() }),
    onCallback: (record, connection) => push({ kind: "message", generation: connection.generation, record }),
    // Every answer of the service, also one that comes after its write was given up: the host
    // decides what a late answer still counts for.
    onAcknowledgement: (answer) =>
      push({
        kind: "ack",
        generation: answer.generation,
        requestId: answer.requestId,
        command: answer.command,
        result: answer.errcode === 0 ? "accepted" : "rejected",
      }),
  });
  session = made;
  try {
    await made.run();
  } finally {
    if (session === made) session = null;
  }
}

export async function run(host) {
  await start(host);
}

export async function pull() {
  if (events.length === 0) {
    if (waiting) waiting();
    await new Promise((resolve) => {
      waiting = resolve;
    });
  }
  const batch = events;
  events = [];
  return batch;
}

export async function write(_host, message) {
  const live = session;
  if (!live || !message) return { state: OUTCOME.notWritten, reason: "not_connected" };
  const sent = live.write(message);
  sent.outcome.then((outcome) => {
    // The transport gave up waiting. It sends nothing again; the host is told so at once.
    if (outcome.state === OUTCOME.uncertain) {
      push({ kind: "ack", generation: message.generation, requestId: message.requestId, command: message.command, result: "uncertain" });
    }
  });
  return sent.written;
}

export function reconnect() {
  if (session) session.reconnect();
  return { ok: session !== null };
}
