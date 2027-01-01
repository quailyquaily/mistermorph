# channel-wecom

The socket side of the WeCom (Enterprise WeChat) Intelligent Robot channel, as a built-in
JavaScript channel plugin. The user guide, the host contract, the upgrade and rollback notes and
the real-bot checklist are in [`docs/channels/wecom.md`](../../../../docs/channels/wecom.md).

This plugin is a **transport only**. It keeps one outbound TLS WebSocket to
`wss://openws.work.weixin.qq.com`, speaks the wire protocol, and reports what happens. It does not
know who the owner is, stores nothing, and cannot hand a message to the agent. All of that is the
Go host's (`internal/wecom`), which is also the only reader and writer of `wecom.json`.

| File | What it is |
| --- | --- |
| `.morph-plugin/plugin.json` | The manifest: channel `wecom`, contact prefixes `wecom:` and `wecom_user:`, no settings. |
| `transport.js` | Codec, session and delivery encoding. No host dependency but the socket it is given. |
| `channel.js` | The entry: the five functions the host calls. |

## How it is run

Unlike the other built-in channels, it is not run by the generic plugin channel runtime
(`internal/channelruntime/pluginchannel`), which refuses it: that runtime decides ownership from
`senderIsOwner` and owner lists, and WeCom's owner is the paired binding only. The channel id and
both prefixes are reserved for this plugin (`internal/plugins/channel.go`), so an installed plugin
cannot declare them.

`internal/channelruntime/wecomchannel` starts the module for the WeCom runtime of the Console and
calls its exports:

| Export | Called | Does |
| --- | --- | --- |
| `run(host)` | once | Opens the session with `bot_id` and `bot_secret` from the config the bridge passes (the values of `wecom.*`) and stays until the host is closed. |
| `pull(host)` | in a loop | Resolves with what happened since the last call, in order: `{kind: "status", status, generation}`, `{kind: "message", generation, record}` or `{kind: "ack", generation, requestId, command, result}`. |
| `write(host, {generation, command, requestId, ...})` | once per due write | Writes one frame on that generation. Resolves `{state}` with `written`, `not_written` or `uncertain`; never writes a frame twice. |
| `reconnect(host)` | on the owner's request | Dials again after `credentials_rejected` or `displaced`. |
| `start(host, {endpoint})` | tests only | `run` against another endpoint. |

The module is given no `host.deliver`, and `record` has no owner field: it says who wrote
(`botId`, `organization`, `senderId`), and the host decides. No generic plugin host API was added
for this.

## The protocol

- **Socket.** Subscribes with `bot_id` and the secret, answers to nothing until the subscription
  is acknowledged, pings every 30 s while no request of its own is outstanding, and gives a
  subscription or a ping 5 s to be acknowledged. A connection that ends is made again after 1 s,
  doubling to 60 s, less up to a quarter at random; a session that was subscribed starts the wait
  over. Refused credentials (`credentials_rejected`) and a displaced connection (`displaced`, the
  `disconnected_event`) dial nothing until `reconnect()`. Stopping closes the socket and ends
  every wait at once.
- **One connection.** A socket counts from the moment its dial begins until its close is over or
  its dial is known to have failed. A socket that was left (an unanswered ping or subscription,
  a displaced or ended connection) is closed, and nothing is dialed until its close is over,
  however long the wait to dial again was: the close handshake of a real socket can take longer
  than that wait. A dial that was given up after 5 s, or at `stop()`, has not ended either: the
  host goes on dialing for up to 20 s. Nothing is dialed until it has failed, or until the
  socket it opened late is closed, unused. That wait has 30 s, counted from the moment `run` is
  next about to dial: after the wait to dial again, or, when the connection was displaced or
  the credentials refused, from `reconnect()`. When it is not over by then `run` ends with an
  error and dials nothing; the bridge closes the module's host, which takes every socket away
  and waits for each to be closed, and the channel reads `transport_unavailable` until
  **Reconnect**. Nothing is dialed after `stop()`.
- **Inbound.** A private message becomes
  `{ requestId, messageId, botId, organization, senderId, chatType: "single", type, text, quoted, createdAt }`.
  `organization` is `null` when the service gave none and is never `""`. `text` is `null` for
  voice, image, mixed, file and video. `quoted` is true when the message carries a quote; the
  message is handed over all the same, so that the host can refuse it. `createdAt` is in
  milliseconds, or `null`.
- **Outbound.** One finished stream reply (`aibot_respond_msg`) or one proactive Markdown part
  (`aibot_send_msg`) per `write`, at most 20480 bytes. Cutting a text into parts and deciding
  what is due is the host's.
- **Outcomes.** An acknowledgement with code 0 is `accepted`, one with an `errcode` is
  `rejected`; a frame that was written and has no acknowledgement after 5 s, or whose connection
  ended, is `uncertain`. The module never sends an `uncertain` frame again; whether the owner may
  ask for one resend is the host's.
- **Secrets.** The secret is written into the subscription frame and nowhere else: not into a
  status, an outcome, an error or the log. Errors of the socket are never quoted.

## Tests

```bash
go test ./internal/channelruntime/wecomchannel                   # plugin + host, end to end, on a local stand-in
go test ./internal/channelruntime/pluginchannel -run TestWeCom   # the module against the shared cases
internal/wecomjs/parity.sh                                       # the Go reference decoder against the same cases
```

None of them contacts WeCom. `internal/wecomjs` holds the shared cases and explains the three
places where the module is stricter than, or differs from, the Go reference.

## What still needs a real bot

The tests use fake sockets, a stand-in for the service on a real local socket, and the SDK's frame
shapes (`internal/wecom/testdata/sdk-1.0.6.json`). They cannot show:

- that the service accepts the subscription and a passive reply to a sender who is not bound (the
  pairing reply), and what it answers with;
- what the service sends when another connection takes the bot's place, and whether the displaced
  connection is closed by the service as well;
- the byte limits as the service enforces them (20480 for a stream reply and for Markdown), and
  the `errcode` of a message over the limit;
- how the service acknowledges: whether an acknowledgement repeats the command, and how long one
  takes under load against the 5 s budget;
- reconnecting against the real endpoint: its TLS handshake within 5 s, its close codes, and
  whether it limits how often a bot may subscribe;
- whether the service ever sends a frame with U+FFFD in it, which this module drops.

All of these are pending. The checklist to run is in `docs/channels/wecom.md`.
