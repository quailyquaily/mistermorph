# WeCom transport for a JavaScript channel (candidate)

`transport.js` is the WeCom Intelligent Robot socket protocol as a module for the embedded
JavaScript channel runtime. It is a **candidate**: the shipping WeCom channel is still the Go one in
`internal/wecom`, which this work does not touch.

Nothing here is registered or discovered. The folder has no plugin manifest and no Go package, it is
not under `internal/plugins/builtin/` (which is embedded and discovered by folder) and not under
`plugins/` (which is what people install), and the channel id `wecom` stays reserved for the Go
channel. Nothing loads these files but the tests. FT419 decides the manifest, the entry, the id and
the switch.

| File | What it is |
| --- | --- |
| `transport.js` | The module: codec, session, delivery encoding. No host dependency but the socket it is given. |
| `channel.candidate.js` | How it sits in a channel's `run(host)`. Connects and reports status; hands no message to the agent. |
| `testdata/frames.json`, `outbound.json` | Cases with what `internal/wecom` does with each, written by Go itself. |
| `testdata/handoff.json` | The record handed over for one message, and what an `InboundEvent` cannot carry of it. |
| `testdata/harness.js` | The test module: codec cases, fake-socket scenarios, a real socket. |
| `testdata/go_parity_test.go.txt`, `parity.sh` | The Go side of the comparison, compiled into `internal/wecom` for one run. |

## What it does

- **Socket protocol.** Subscribes with `bot_id` and the secret, answers to nothing until the
  subscription is acknowledged, pings every 30 s while no request of its own is outstanding, and
  gives a subscription or a ping 5 s to be acknowledged. A connection that ends is made again after
  1 s, doubling to 60 s, less up to a quarter at random; a session that was subscribed starts the
  wait over. Refused credentials (`credentials_rejected`) and a displaced connection (`displaced`,
  the `disconnected_event`) dial nothing until `reconnect()`. `stop()` closes the socket and ends
  every wait at once.
- **Inbound.** A private message becomes
  `{ requestId, messageId, botId, organization, senderId, chatType: "single", type, text, quoted, createdAt }`.
  `organization` is `null` when the service gave none and is never `""`. `text` is `null` for
  voice, image, mixed, file and video. `quoted` is true when the message carries a quote; the
  message is handed over all the same, so that the host can refuse it. `createdAt` is in
  milliseconds, or `null`. The record says who wrote; it never says whether that is the owner.
- **Outbound.** `reply` answers a callback on the connection it came on with one finished stream
  message of at most 20480 bytes. `planParts` cuts a text into labelled parts (`part i/n`) within a
  byte limit of 64 to 20480, between characters, at most 99; `sendParts` sends them one after the
  other. Text that does not fit is refused, never cut.
- **Outcomes.** Every send resolves one of `accepted` (acknowledged with code 0), `failed` (the
  service refused it: `errcode`), `not_written` (it never left, and may be sent again) and
  `uncertain` (written, and no acknowledgement in 5 s or before the connection ended: it may have
  been delivered). The transport never sends an `uncertain` frame again. A late acknowledgement is
  passed on through `onAcknowledgement` with `settled: false`.
- **Pairing reply.** `fixedReply(callback, streamId, content)` builds the fixed private reply to a
  callback: it goes to the callback's request and names no chat. Whether a reply is due and what it
  says is the host's; there is no pairing state here.
- **Secrets.** The secret is written into the subscription frame and nowhere else: not into a
  status, an outcome, an error or the log. Errors of the socket are never quoted.

Left to the host (FT418): who may talk to the agent, the owner binding, receipts, durable retries,
and what to do with an `uncertain` delivery.

## Compared with the Go decoder

`testdata/frames.json` holds 241 frames and `outbound.json` 42 texts. What each expects was written
by `internal/wecom` itself (`parity.sh --update`), and `parity.sh` checks that Go still does it.
`TestWeComTransportReadsFramesAsGoDoes` and `TestWeComTransportWritesWhatGoWrites`
(`internal/channelruntime/pluginchannel/wecom_transport_test.go`) hold the module to the same
files, so the two agree frame by frame and byte by byte.

```bash
internal/wecomjs/parity.sh            # Go against the files
go test ./internal/channelruntime/pluginchannel -run TestWeCom   # the module against the files
```

`parity.sh` is not part of `go test ./...`: its test file is compiled into `internal/wecom` with
`go test -overlay`, so that `internal/wecom` itself stays as it is. Run it when either side changes.

The module refuses three frames that Go takes (`"jsStricter": true` in `frames.json`), two of the
first kind and one of the second:

1. **A protocol name written with U+017F (long s)**, such as `"mſgid"`. Go's own check lowers the
   name, which leaves the long s as it is, and lets it pass; `encoding/json` then folds it to
   `msgid`. In the shipping decoder a frame with both `"msgid"` and `"mſgid"` is accepted, and the
   second value wins: the duplicate-field rejection can be walked around. This is a finding about
   `internal/wecom/protocol.go`, which this item does not change. The module folds the name first
   and refuses both forms.
2. **A frame with U+FFFD written in it.** See the first gap below.

## What the host contract cannot carry

No host API was added. These are the gaps, each with the fixture that shows it.

| Gap | What the module does | Fixture |
| --- | --- | --- |
| A text frame is given as a string. Bytes that are not UTF-8 arrive as U+FFFD, so the module cannot tell them from a U+FFFD the sender wrote. Go checks the bytes. | Refuses any frame with U+FFFD written in it (the escape `\ufffd` is read as Go reads it). A message that really contains U+FFFD is dropped. | The `rawBase64` cases of `frames.json`, sent by `TestWeComTransportOnARealSocket`; `text with a written replacement character`. |
| The socket reads frames of up to 8 MiB; Go sets a read limit of 256 KiB. | Refuses a frame over 256 KiB after it was read. The bytes are still read. | `frame of 256 KiB and a byte`. |
| `host.openWebSocket` dials for up to 20 s and writes for up to 15 s; Go gives both 5 s. Neither can be set. | Gives a dial up after 5 s and closes the socket if it opens later. The 5 s for an acknowledgement run from the write, so a write that hangs ends as `uncertain`, and `not_written` is reported only for a write the socket refused within those 5 s. | Scenarios `dial_timeout`, `write_failures`. |
| An `InboundEvent` has no field for the bot, the organization or its absence, the connection a reply must go out on, the quote or the kind of message. `guildId` is the chat's workspace, not the sender's organization, and is not used for it. | Hands the whole record to `onCallback`; `channel.candidate.js` calls no `host.deliver`. | `testdata/handoff.json`, held by `TestWeComTransportHandoffGap`. |
| `sendText` and `sendProactive` return a message id or throw. There is no way to say `uncertain`. | Resolves the four outcomes to its caller. | `testdata/handoff.json`; scenarios `passive_reply`, `proactive_parts`. |
| A module is not told that its call was cancelled, and the runtime has no signal for "dial again" after refused credentials or a displaced connection. | `stop()` and `reconnect()` are functions of the session. In `run(host)` the session stays inside `run` when it must not dial, so the runtime does not call `run` again and spin; stopping the host ends it. | Scenarios `credentials_rejected`, `displaced`, `stop_is_prompt`; `TestWeComCandidateRun`. |

One difference from Go is by decision: a write the socket refuses is `not_written`, which the host
may send again. The Go store leaves such an attempt open and later calls it unknown. A socket that
refused a write took no whole frame, so the service read none.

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

None of these may be checked with a second live connection for a bot the Go channel is using: the
new connection would displace it.
