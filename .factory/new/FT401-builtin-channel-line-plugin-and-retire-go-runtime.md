# Replace native Go LINE runtime with built-in channel-line JS webhook plugin

## factory · 2026-12-30 09:40
Convert the native Go LINE Messaging API channel (`internal/channelruntime/line/`) into a compiled-in `moejs` JavaScript webhook channel plugin at `internal/plugins/builtin/channel-line` using `FT395` (`onWebhook`) and `FT393` (`host.crypto.hmacSha256Base64`).

### 1. Built-in Plugin `internal/plugins/builtin/channel-line`
Create `internal/plugins/builtin/channel-line` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-line"`, `"id": "com.mistermorph.channel-line"`, `"title": "LINE"`.
  - `"channel"`:
    - `"id": "line"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["line:", "line_user:"]`
    - `"max_text_length": 4500`
    - `"max_file_bytes": 20971520`
    - `"group_trigger_default": "strict"`
    - `"capabilities": ["group", "typing", "approvals", "questions", "webhook"]`
  - `"config"` fields:
    - `channel_access_token` (`secret`, `required: true`, `env: "MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN"`)
    - `channel_secret` (`secret`, `required: true`, `env: "MISTER_MORPH_LINE_CHANNEL_SECRET"`)
    - `group_trigger_mode` (`select`: `strict` / `smart` / `talkative`, default `"strict"`)
    - `allowed_group_ids` (`string`, comma/newline-separated LINE group/room IDs; empty allows all)
    - `owner_user_ids` (`string`, comma/newline-separated LINE user IDs `U...`)
    - `base_url` (`string`, default `"https://api.line.me"`)
    - `data_base_url` (`string`, default `"https://api-data.line.me"`)
- `channel.js` implementation over `onWebhook`, `host.crypto.hmacSha256Base64`, `host.fetch`, `host.downloadToCache`, and `host.storage`:
  - **Startup & Webhook Signature Verification**: Verify bot profile via `GET /v2/bot/info` in `run(host)` (recording bot `userId` and `@basicId` and reporting `host.setStatus({ state: "online", account: info.displayName || info.basicId })`, then awaiting cancellation). In `onWebhook(host, req)`, reject non-`POST` requests (`405`), compute `host.crypto.hmacSha256Base64(host.config.channel_secret, { base64: req.bodyBase64 })`, compare in constant time against `req.headers["x-line-signature"]` (returning `401` on mismatch), parse `events`, and return `200` `{}`.
  - **Events, Mentions, Media & Quick-Reply/Template Buttons**:
    - Handle `message` events (`user`, `group`, `room` sources), enforcing `allowed_group_ids` on groups/rooms, checking `mention.mentionees` (`isSelf` or `userId === botUserId`) for `mentionedSelf`, resolving sender display names best-effort via `/v2/bot/profile/{userId}` or `/v2/bot/group/{groupId}/member/{userId}` (cached in memory), and attaching `event.replyToken` as `InboundEvent.interactionToken`.
    - Map inbound `image` and `audio` messages to `MediaItem` (`kind: "image"` / `"audio"`) fetched on demand via `GET <data_base_url>/v2/bot/message/{messageId}/content` into `host.downloadToCache` (triggering `FT390` automatic voice/audio transcription).
    - Handle `postback` events (`ap:<approvalId>:1|0` and `aq:<questionId>:<index>`) via `host.deliverApproval` and `host.deliverQuestion`, and render `sendApproval` / `sendQuestion` using LINE Template Buttons / Quick Reply items.
    - Implement `sendTyping` via `POST /v2/bot/chat/loading/start` (for 1-on-1 user chats), `sendText` using `POST /v2/bot/message/reply` when `req.interactionToken` (`replyToken`) is present (falling back automatically to `POST /v2/bot/message/push` if the reply token expired or on subsequent split chunks), `sendProactive` via `/v2/bot/message/push` (`line:<id>` / `line_user:<id>`), and `notifyTargets`.

### 2. Unreserve Built-in IDs, Backward Compatibility & Legacy Go Cleanup
- Remove `"line"` from `reservedBuiltInChannelIDs` and `"line"` / `"line_user"` from `reservedBuiltInProtocols` in `internal/plugins/channel.go`; add `"line"` (`protocols: ["line", "line_user"]`) to `defaultPluginChannels` / `defaultPluginProtocols` in `contacts/plugin_channels.go`; update built-in plugin list tests.
- Fall back to legacy `line.*` Viper keys (`line.channel_access_token`, `line.channel_secret`, `line.allowed_group_ids`, `line.group_trigger_mode`, `line.base_url`), normalize `"line"` -> `"plugin:line"` in `managed_runtime.go`, migrate Console `Settings › Channels` to `PluginConfigSection` (showing the `/webhooks/channel/line` webhook endpoint hint), and keep `morph line` (`cmd/mistermorph/linecmd`) as a thin compatibility wrapper serving both `/webhooks/channel/line` and legacy `--line-webhook-path` (default `/line/webhook`) on `--line-webhook-listen` so existing reverse-proxy setups keep working without reconfiguration!
- Update `integration/channel_bots.go`, prefer `livesend` in `internal/contactsruntime` with HTTP push fallback for offline `morph run` `contacts_send`, and delete `internal/channelruntime/line/` (plus LINE-only `channelopts` / prompt blocks).

### 3. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/line.md`, and `web/vitepress/docs/guide/*`.
- Add offline integration tests (`internal/channelruntime/pluginchannel/line_plugin_test.go`) testing `X-Line-Signature` HMAC validation (`401` vs `200`), `replyToken` reply + `push` fallback, inbound image & audio transcription, postback `approvals`/`questions`, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · 2026-12-31 00:19
Moved from backlog/ to new/ at the owner's request on 2026-12-31.
