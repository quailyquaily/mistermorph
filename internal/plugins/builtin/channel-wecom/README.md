# channel-wecom

Built-in JavaScript channel plugin for WeCom (Enterprise WeChat) Intelligent Robot over its
outbound WebSocket (`wss://openws.work.weixin.qq.com`).

It runs on the standard `pluginchannel` runtime (`internal/channelruntime/pluginchannel`), just
like `channel-lark`, `channel-wechat`, and `channel-telegram` — either inside Console
(Settings › Channels › WeCom › **Run in Console**, `"plugin:wecom"` / `"wecom"` in
`console.managed_runtimes`) or standalone via `morph plugins channel channel-wecom`.

| File | What it is |
| --- | --- |
| `.morph-plugin/plugin.json` | Manifest: channel `wecom`, contact prefixes `wecom:` and `wecom_user:`, credentials and allowlists. |
| `transport.js` | Strict WeCom Intelligent Robot WebSocket codec, single-connection session, passive stream replies, and UTF-8 part planner. |
| `channel.js` | Standard `pluginchannel` adapter (`run`, `sendText`, `sendProactive`, `notifyTargets`). |

## Configuration

| Key | Type | Env | Description |
| --- | --- | --- | --- |
| `bot_id` | `string` (required) | `WECOM_BOT_ID` | Bot ID of the WeCom Intelligent Robot. |
| `bot_secret` | `secret` (required) | `WECOM_BOT_SECRET` | Bot Secret of the WeCom Intelligent Robot. |
| `owner_user_ids` | `string` | — | Comma- or newline-separated WeCom user IDs treated as agent owners and heartbeat recipients. |
| `allowed_chat_ids` | `string` | — | Comma- or newline-separated WeCom user IDs or group chat IDs allowed to talk to the bot (empty allows all). |
| `endpoint` | `string` | — | WebSocket endpoint (default `wss://openws.work.weixin.qq.com`). |

## Delivery

- **Inbound**: Direct messages (`chattype: "single"`) and `@mentioned` group messages
  (`chattype: "group"`) are validated strictly by `transport.js` (`messageCallback`), including
  WeCom's built-in voice transcription (`voice.content`).
- **Outbound**: Replies use the callback's passive stream response (`aibot_respond_msg`) when the
  callback's `interactionToken` (`<generation>:<req_id>`) is unconsumed on the live socket and the
  UTF-8 text is at most 20,480 bytes. Multi-part replies, replies after a socket reconnect, and
  proactive messages (`contacts_send`, scheduled jobs, heartbeats) use `aibot_send_msg` Markdown
  frames split cleanly on UTF-8 character boundaries via `planParts`.

## Tests

```bash
go test ./internal/channelruntime/pluginchannel -run TestWeCom
go test ./internal/plugins -run TestWeCom
```
