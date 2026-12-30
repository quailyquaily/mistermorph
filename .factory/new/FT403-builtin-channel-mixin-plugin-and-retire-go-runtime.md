# Replace native Go Mixin runtime with built-in channel-mixin JS plugin

## factory · 2026-12-30 09:40
Convert the native Go Mixin Messenger Blaze channel (`internal/channelruntime/mixin/` and `tools/mixin/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-mixin` using `FT394` (`openWebSocket` with `Mixin-Blaze-1` subprotocol + binary frames + `uploadFile`) and `FT393` (`gzipBase64` / `gunzipText`, `ed25519SignBase64`, `ed25519PrivateToX25519Base64`, `ed25519PublicToX25519Base64`, `x25519SharedKeyBase64`, `aesEncryptBase64` / `aesDecryptBase64` `"aes-128-gcm"`).

### 1. Built-in Plugin `internal/plugins/builtin/channel-mixin`
Create `internal/plugins/builtin/channel-mixin` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-mixin"`, `"id": "com.mistermorph.channel-mixin"`, `"title": "Mixin"`.
  - `"channel"`:
    - `"id": "mixin"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["mixin:"]`
    - `"max_text_length": 4000`
    - `"max_file_bytes": 20971520`
    - `"group_trigger_default": "strict"`
    - `"capabilities": ["group", "files", "photos", "voice", "approvals"]`
  - `"config"` fields:
    - `keystore_json` (`secret`, `required: true`, `env: "MISTER_MORPH_MIXIN_KEYSTORE_JSON"`, pasteable Mixin bot keystore JSON containing `client_id`/`app_id`, `session_id`, `private_key`)
    - `group_trigger_mode` (`select`: `strict` / `smart` / `talkative`, default `"strict"`)
    - `allowed_conversation_ids` (`string`, comma/newline-separated conversation UUIDs; empty allows all)
    - `owner_user_ids` (`string`, comma/newline-separated Mixin user UUIDs or identity numbers)
    - `api_base_url` (`string`, default `"https://api.mixin.one"`)
    - `blaze_url` (`string`, default `"wss://blaze.mixin.one/"`)
- `channel.js` implementation:
  - **EdDSA JWT Signing & Blaze Gzip Binary WebSocket (`run`)**:
    - Parse bot credentials (`app_id`/`client_id`, `session_id`, Ed25519 `private_key`), mint per-request EdDSA JWTs (`sig = sha256Hex(METHOD + PATH_WITH_QUERY + BODY)`, signed via `host.crypto.ed25519SignBase64({ privateKeyBase64, data, urlSafe: true })`), verify bot profile via `GET /me` (`host.setStatus({ state: "online", account: me.full_name + " (" + me.identity_number + ")" })`).
    - Connect to `blaze_url` via `host.openWebSocket(url, { protocols: ["Mixin-Blaze-1"], headers: { Authorization: "Bearer " + jwt } })`, send gzipped JSON frames (`host.crypto.gzipBase64` -> `ws.sendBinary`), decompress inbound binary frames (`host.crypto.gunzipText`), issue `LIST_PENDING_MESSAGES` on connect, and immediately send `ACKNOWLEDGE_MESSAGE_RECEIPT` for processed messages.
  - **E2EE `ENCRYPTED_*` & `PLAIN_*` Messages, Media, and Approvals**:
    - Support both `PLAIN_*` and `ENCRYPTED_*` (`TEXT`, `POST`, `IMAGE`, `DATA`, `AUDIO`, `STICKER`) categories: fetch & cache recipient device sessions via `POST /sessions/fetch`, compute session MD5 checksums, and decrypt/encrypt payloads using Mixin's session envelope format (`version=1`, X25519 ECDH via `ed25519PrivateToX25519Base64` / `ed25519PublicToX25519Base64` / `x25519SharedKeyBase64` + `aes-128-gcm` session key wrapping and body encryption, refreshing sessions automatically on session mismatch responses).
    - Resolve conversation metadata (`GET /conversations/{id}`) and sender profiles (`GET /users/{id}`) with caching, enforce `allowed_conversation_ids`, detect `@identity_number` mentions and quote replies (`quote_message_id`), download attachments into `host.downloadToCache` (with `FT390` voice/audio STT), upload outbound `sendFile` (`as: "photo" | "voice" | "file"`) via `POST /attachments` -> `host.uploadFile` (`PUT` `upload_url`), render `sendApproval` via `APP_BUTTON_GROUP` (`input:/approve <id>` & `input:/deny <id>`), and support `sendProactive` (`mixin:<user_or_conversation_uuid>` or `mixin:@<identity_number>` via `GET /search/{identity_number}` and deterministic unique conversation UUIDs).

### 2. Unreserve Built-in IDs, Keystore File Compatibility & Legacy Cleanup
- Remove `"mixin"` from `reservedBuiltInChannelIDs` and `"mixin"` from `reservedBuiltInProtocols` in `internal/plugins/channel.go`; add `"mixin"` (`protocols: ["mixin"]`) to `defaultPluginChannels` / `defaultPluginProtocols` in `contacts/plugin_channels.go`; update built-in plugin list tests.
- **Legacy `mixin.keystore_file` Fallback**: When `channel-mixin`'s `keystore_json` config is unset, automatically read legacy `mixin.keystore_file` (or `MISTER_MORPH_MIXIN_KEYSTORE_FILE`, resolving relative paths from the config/state dir just like `channelopts`) and `mixin.allowed_conversation_ids` so existing Mixin deployments upgrade seamlessly without manual keystore copy-paste!
- Normalize `"mixin"` -> `"plugin:mixin"` in `managed_runtime.go`, migrate Console `Settings › Channels` to `PluginConfigSection`, keep `morph mixin` (`cmd/mistermorph/mixincmd`, including `--mixin-keystore-file`) as a thin compatibility wrapper over `pluginchannel.Run`, update `integration/channel_bots.go`, prefer `livesend` in `internal/contactsruntime` while keeping offline `contacts_send` fallback, and delete `internal/channelruntime/mixin/` and `tools/mixin/`.

### 3. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/mixin.md`, and `web/vitepress/docs/guide/*`.
- Add offline mock Blaze WebSocket + Mixin REST API integration tests (`internal/channelruntime/pluginchannel/mixin_plugin_test.go`) testing EdDSA JWT auth, `Mixin-Blaze-1` gzip binary frames, `PLAIN_TEXT` and `ENCRYPTED_TEXT` E2EE round-trip (cross-checked against `internal/mixinapi` encryption/decryption!), attachment upload/download, `APP_BUTTON_GROUP` approvals, `mixin.keystore_file` legacy fallback, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · 2026-12-31 00:19
Moved from backlog/ to new/ at the owner's request on 2026-12-31.
