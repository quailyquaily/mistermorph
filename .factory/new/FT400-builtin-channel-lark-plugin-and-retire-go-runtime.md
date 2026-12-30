# Replace native Go Lark/Feishu runtime with built-in channel-lark JS plugin and drop oapi-sdk-go

## factory · 2026-12-30 09:40
Convert the native Go Lark / Feishu channel (`internal/channelruntime/lark/` and `tools/lark/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-lark`, implementing Feishu/Lark's binary Protobuf WebSocket long-connection protocol directly over `FT394` (`openWebSocket` binary frames) so `github.com/larksuite/oapi-sdk-go/v3` can be removed from `go.mod`.

### 1. Built-in Plugin `internal/plugins/builtin/channel-lark`
Create `internal/plugins/builtin/channel-lark` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-lark"`, `"id": "com.mistermorph.channel-lark"`, `"title": "Lark / Feishu"`.
  - `"channel"`:
    - `"id": "lark"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["lark:", "lark_user:"]`
    - `"max_text_length": 4000`
    - `"max_file_bytes": 20971520`
    - `"stream_min_interval_ms": 900`
    - `"group_trigger_default": "strict"`
    - `"capabilities": ["group", "stream", "edit", "delete", "reactions", "files", "photos", "voice", "approvals", "questions"]`
  - `"config"` fields:
    - `app_id` (`string`, `required: true`, `env: "MISTER_MORPH_LARK_APP_ID"`)
    - `app_secret` (`secret`, `required: true`, `env: "MISTER_MORPH_LARK_APP_SECRET"`)
    - `group_trigger_mode` (`select`: `strict` / `smart` / `talkative`, default `"strict"`)
    - `allowed_chat_ids` (`string`, comma/newline-separated `oc_...` chat IDs; empty allows all)
    - `owner_user_ids` (`string`, comma/newline-separated `ou_...` open IDs)
    - `base_url` (`string`, default `"https://open.feishu.cn/open-apis"`, also supporting `"https://open.larksuite.com/open-apis"`)
- `channel.js` implementation over `host.openWebSocket` (binary frames), `host.fetch`, `host.downloadToCache`, `host.uploadMultipart`, and `host.storage`:
  - **Tenant Token & Binary Protobuf Long-Connection (`run`)**:
    - Cache and auto-refresh `tenant_access_token` via `POST /auth/v3/tenant_access_token/internal`.
    - Obtain the WebSocket endpoint via `POST <origin>/callback/ws/endpoint` (`{ AppID, AppSecret }`) returning `{ URL, ClientConfig }`, connect with `host.openWebSocket`, and encode/decode `pbbp2.Frame` protobuf wire messages (`SeqID=1 varint`, `LogID=2 varint`, `service=3 varint`, `method=4 varint` where `0` is control/ping-pong and `1` is data/event, `headers=5 repeated {key=1, value=2}`, `payload_encoding=6`, `payload_type=7`, `payload=8 bytes`, `LogIDNew=9`) in ~100 lines of pure JS:
      - Send periodic control `ping` frames using `service_id` from the endpoint URL query and `PingInterval` from `ClientConfig`.
      - Reassemble multi-part frames when headers carry `sum > 1` (`message_id`, `seq`), send the `{"code":200}` response frame within 3s via `ws.sendBinary`, and dispatch `im.message.receive_v1` and interactive card action events (`card.action.trigger`).
  - **Messages, Cards, Media & Reactions**:
    - Parse `text`, `post` (rich text + embedded images), `image`, `file`, `audio`, and `media` messages; detect `@_user_1` bot mentions (`mentionedSelf`) and self-replies; download resources via `GET /im/v1/messages/{message_id}/resources/{file_key}?type=...` into `host.downloadToCache` (with `FT390` voice/audio transcription).
    - Send/edit/delete messages via `/im/v1/messages` (using interactive Markdown cards or `text`/`post` with plain fallback), upload and send images (`/im/v1/images`, `msg_type: "image"` for `req.as === "photo"`), opus voice messages (`file_type: "opus"`, `msg_type: "audio"` for `req.as === "voice"`), and documents (`/im/v1/files`, `msg_type: "file"` for `req.as === "file"`), implement `addReaction` (`/im/v1/messages/{id}/reactions` mapping Unicode emoji to Feishu `emoji_type`), interactive card buttons for `approvals` and `questions`, and `sendProactive` (`lark:oc_...` `receive_id_type=chat_id`, `lark_user:ou_...` `receive_id_type=open_id`).

### 2. Unreserve Built-in IDs, Backward Compatibility & SDK Removal
- Remove `"lark"` from `reservedBuiltInChannelIDs` and `"lark"` / `"lark_user"` from `reservedBuiltInProtocols` in `internal/plugins/channel.go`; add `"lark"` (`protocols: ["lark", "lark_user"]`) to `defaultPluginChannels` / `defaultPluginProtocols` in `contacts/plugin_channels.go`; update built-in plugin list tests.
- Fall back to legacy `lark.*` Viper keys (`lark.app_id`, `lark.app_secret`, `lark.allowed_chat_ids`, `lark.group_trigger_mode`, `lark.base_url`), normalize `"lark"` -> `"plugin:lark"` in `managed_runtime.go`, migrate Console `Settings › Channels` to `PluginConfigSection`, keep `morph lark` (`cmd/mistermorph/larkcmd`) as a thin compatibility wrapper over `pluginchannel.Run`, update `integration/channel_bots.go`, and prefer `livesend` in `internal/contactsruntime` while keeping `internal/larkapi` HTTP fallback for `chatinfo` and offline `morph run` `contacts_send`.
- Delete `internal/channelruntime/lark/` and `tools/lark/`, remove `github.com/larksuite/oapi-sdk-go/v3` from `go.mod` / `go.sum` (and `demo/embed-*/go.mod` if present) via `go mod tidy`.

### 3. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/lark.md`, and `web/vitepress/docs/guide/*`.
- Add offline mock Feishu HTTP + binary Protobuf WebSocket tests (`internal/channelruntime/pluginchannel/lark_plugin_test.go`) testing `pbbp2.Frame` ping/event/fragmented-payload handling, ack frames, text/post/image/audio inbound, `send_photo`/`send_voice`/`send_file`, card `approvals` & `questions`, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · 2026-12-31 00:19
Moved from backlog/ to new/ at the owner's request on 2026-12-31.
