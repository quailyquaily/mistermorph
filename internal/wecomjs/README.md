# WeCom transport: shared cases and the Go reference

The WeCom Intelligent Robot socket is held by the built-in `channel-wecom` plugin
(`internal/plugins/builtin/channel-wecom`: `transport.js`, `channel.js`). This folder holds what
the module is checked against: the cases, the test module, and the comparison with the Go decoder
that used to be the transport.

That Go socket and decoder are no longer part of the program. They are test files of
`internal/wecom` (`reference_socket_test.go`, `reference_protocol_test.go`), kept as the reference
the cases were written by and as the transport of the host's own tests.

| File | What it is |
| --- | --- |
| `testdata/frames.json`, `outbound.json` | Cases with what the Go reference does with each, written by Go itself. |
| `testdata/handoff.json` | The record handed over for one message, and what an `InboundEvent` of the generic channel runtime cannot carry of it. |
| `testdata/harness.js` | The test module: codec cases, fake-socket scenarios, a real socket. |
| `testdata/go_parity_test.go.txt`, `parity.sh` | The Go side of the comparison, compiled into `internal/wecom` for one run. |

What the module does is described in the plugin's README; how it is joined to the host, in
`docs/channels/wecom.md`.

## Compared with the Go decoder

`testdata/frames.json` holds 241 frames and `outbound.json` 42 texts. What each expects was written
by the Go reference itself (`parity.sh --update`), and `parity.sh` checks that Go still does it.
`TestWeComTransportReadsFramesAsGoDoes` and `TestWeComTransportWritesWhatGoWrites`
(`internal/channelruntime/pluginchannel/wecom_transport_test.go`) hold the module to the same
files, so the two agree frame by frame and byte by byte.

```bash
internal/wecomjs/parity.sh            # Go against the files
go test ./internal/channelruntime/pluginchannel -run TestWeCom   # the module against the files
```

`parity.sh` is not part of `go test ./...`: its test file is compiled into the tests of
`internal/wecom` with `go test -overlay`. Run it when either side changes.

The module refuses one frame that Go takes (`"jsStricter": true` in `frames.json`): **a frame with
U+FFFD written in it.** See the first gap below.

Both refuse a protocol name written with a character that folds onto it, such as `"mſgid"`
(U+017F, long s) or `"chatİd"` (U+0130), and two names that fold together. Go once let the long s
pass, so that a second `"mſgid"` replaced the value of `"msgid"`; `foldKey` in
`internal/wecom/reference_protocol_test.go` folds names as the module does.

## What the host contract cannot carry

No host API was added for WeCom. These are the gaps between the module and the generic channel
contract, each with the fixture that shows it. They are why the plugin is run by its own bridge
(`internal/channelruntime/wecomchannel`) and not by the generic runtime.

| Gap | What the module does | Fixture |
| --- | --- | --- |
| A text frame is given as a string. Bytes that are not UTF-8 arrive as U+FFFD, so the module cannot tell them from a U+FFFD the sender wrote. Go checks the bytes. | Refuses any frame with U+FFFD written in it (the escape `\ufffd` is read as Go reads it). A message that really contains U+FFFD is dropped. | The `rawBase64` cases of `frames.json`, sent by `TestWeComTransportOnARealSocket`; `text with a written replacement character`. |
| The socket reads frames of up to 8 MiB; Go sets a read limit of 256 KiB. | Refuses a frame over 256 KiB after it was read. The bytes are still read. | `frame of 256 KiB and a byte`. |
| `host.openWebSocket` dials for up to 20 s and writes for up to 15 s; Go gives both 5 s. Neither can be set. | Gives a dial up after 5 s, dials nothing until that dial has failed or the socket it opened later is closed unused, and ends `run` with an error when neither is so in 30 s. The 5 s for an acknowledgement run from the write, so a write that hangs ends as `uncertain`, and `not_written` is reported only for a write the socket refused within those 5 s. | Scenarios `dial_timeout`, `slow_dial`, `write_failures`; `TestWeComTransportWaitsForASlowHandshakeBeforeItDials`. |
| An `InboundEvent` has no field for the bot, the organization or its absence, the connection a reply must go out on, the quote or the kind of message. `guildId` is the chat's workspace, not the sender's organization, and is not used for it. | Hands the whole record to `onCallback`; `channel.js` passes it to the WeCom host through `pull` and calls no `host.deliver`. | `testdata/handoff.json`, held by `TestWeComTransportHandoffGap`. |
| `sendText` and `sendProactive` return a message id or throw. There is no way to say `uncertain`. | Resolves the four outcomes to its caller; `write` and the `ack` events of `pull` carry them to the host. | `testdata/handoff.json`; scenarios `passive_reply`, `proactive_parts`. |
| `close()` of a socket settles when the close handshake is over, which can take seconds, and the generic contract does not ask a module to wait for it. | Dials nothing while a socket it left is still closing, and ends `run` with an error when a close is not over 30 s after it was next about to dial, so that the bridge closes the host, which returns when every socket of the module is closed, and the channel reads `transport_unavailable`. | Scenario `delayed_close`; `TestWeComTransportWaitsForTheCloseBeforeItDials`, `TestWeComTransportReadsWhatCameBeforeTheServiceLeft`, `TestJSHostCloseWaitsForASocketACancelledCallIsClosing`. |
| A module is not told that its call was cancelled, and the runtime has no signal for "dial again" after refused credentials or a displaced connection. | `stop()` and `reconnect()` are functions of the session. In `run(host)` the session stays inside `run` when it must not dial; the bridge calls the export `reconnect`, and closing the host ends it. | Scenarios `credentials_rejected`, `displaced`, `stop_is_prompt`; `TestRejectedCredentialsAndDisplacementStayDown` (`internal/channelruntime/wecomchannel`). |

One difference from the Go reference is by decision: a write the socket refuses is `not_written`,
which the host sends again (a proactive part after 2 s, 10 s and 60 s). The Go socket left such an
attempt open, and the host later called it unknown. A socket that
refused a write took no whole frame, so the service read none.

## What still needs a real bot

See the plugin's README and the owner-run checklist in `docs/channels/wecom.md`. Everything there
is pending: no test in this repository contacts WeCom.
