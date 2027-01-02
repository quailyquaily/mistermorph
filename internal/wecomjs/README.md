# WeCom transport: shared cases

The WeCom Intelligent Robot socket is held by the built-in `channel-wecom` plugin
(`internal/plugins/builtin/channel-wecom`: `transport.js`, `channel.js`), which runs on the
standard `pluginchannel` runtime (`internal/channelruntime/pluginchannel`).

This folder holds the wire-protocol fixtures and fake-socket test harness that `transport.js` is
checked against in `internal/channelruntime/pluginchannel/wecom_transport_test.go`.

| File | What it is |
| --- | --- |
| `testdata/frames.json`, `outbound.json` | 241 inbound frame cases and 42 outbound reply/part cases. |
| `testdata/sdk-1.0.6.json` | Canonical frame shapes from the official WeCom Intelligent Robot SDK (`1.0.6`). |
| `testdata/handoff.json` | Normalized private callback record fixture checked by `TestWeComTransportHandoffGap`. |
| `testdata/harness.js` | Test harness module: codec cases, 22 fake-socket session scenarios, and live WebSocket helpers. |

## Running the tests

```bash
go test ./internal/channelruntime/pluginchannel -run TestWeCom
```
