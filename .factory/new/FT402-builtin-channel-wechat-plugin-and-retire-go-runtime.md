# Replace native Go WeChat runtime and login endpoints with built-in channel-wechat JS plugin

## factory · 2026-12-30 09:40
Convert the native Go WeChat iLink channel (`internal/channelruntime/wechat/`, `internal/wechatapi/`, `internal/wechatlogin/`, and `cmd/mistermorph/consolecmd/wechat_login.go`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-wechat` using `FT396` (`channel.login` QR & verification-code sign-in), `FT393` (`aesEncryptCacheFile` / `aesDecryptCacheFile` `"aes-128-ecb"`), and `FT394` (`host.uploadFile`).

### 1. Built-in Plugin `internal/plugins/builtin/channel-wechat`
Create `internal/plugins/builtin/channel-wechat` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-wechat"`, `"id": "com.mistermorph.channel-wechat"`, `"title": "WeChat"`.
  - `"channel"`:
    - `"id": "wechat"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["wechat:", "wechat_user:"]`
    - `"max_text_length": 4000`
    - `"max_file_bytes": 52428800` (50 MB)
    - `"capabilities": ["dm", "typing", "files", "photos"]`
    - `"login": { "mode": "qr", "account_key": "bot_id", "secret_key": "bot_token" }`
  - `"config"` fields:
    - `bot_token` (`secret`, `required: true`, `env: "MISTER_MORPH_WECHAT_BOT_TOKEN"`)
    - `bot_id` (`string`, written automatically by QR login)
    - `base_url` (`string`, written automatically by QR login or defaulting to official iLink host)
    - `cdn_base_url` (`string`, optional override defaulting to `"https://novac2c.cdn.weixin.qq.com/c2c"`)
    - `owner_user_ids` (`string`, optional comma/newline-separated WeChat `@im.wechat` user IDs)
- `channel.js` implementation:
  - **QR & Verification-Code Login (`loginStart`, `loginPoll`)**: Implement `get_bot_qrcode` (`loginStart` returning `{ qrText, state }`) and `get_qrcode_status` (`loginPoll` handling `wait`, `scaned`, `need_verifycode` -> `"need_code"`, `scaned_but_redirect` validating bare redirect hostname without path/scheme injection, `expired`, `verify_code_blocked`, `binded_redirect`, and `confirmed` -> returning `secrets: { bot_token }` and `values: { bot_id, base_url }`, keeping poll timeout <= 15s so remote Console endpoint proxying stays responsive).
  - **iLink Long-Polling & Context Tokens (`run`, `sendText`, `sendTyping`, `sendProactive`)**: Poll `/ilink/bot/getupdates` persisting `get_updates_buf` in `host.storage`, track each user's latest `context_token` and typing ticket in memory (also persisting known user IDs for `notifyTargets`), report `state: "reauth_needed"` on session-expired iLink error codes and `state: "online", account: botId` when healthy, renew typing status via `sendtyping`, and send text messages carrying the peer's `context_token`.
  - **AES-128-ECB CDN Media (`fetchMedia`, `sendFile`)**:
    - For voice items that already carry a WeChat server-side `voice_item.text` transcript, deliver that text directly; when `voice_item.text` is empty, or for `image_item` / `file_item` / `video_item`, validate that the CDN URL belongs to a WeChat CDN host (or `cdn_base_url`), download ciphertext via `host.downloadToCache`, and decrypt on disk via `host.crypto.aesDecryptCacheFile({ algorithm: "aes-128-ecb", keyBase64, inputPath })` (handling both 16-byte raw base64 and 32-char hex AES key encodings from `image_item.aeskey` / `media.aes_key`).
    - For outbound `sendFile` (`req.as === "photo"` vs `"file"`), generate a random 16-byte AES key (`host.crypto.randomHex(16)`), encrypt the local file on disk via `host.crypto.aesEncryptCacheFile({ algorithm: "aes-128-ecb", ... })`, request upload parameters via `getuploadurl` using plaintext/ciphertext sizes and `md5Hex`, stream ciphertext to CDN via `host.uploadFile`, and send the resulting `CDNMedia` item message.

### 2. Unreserve Built-in IDs, Backward Compatibility & Legacy Cleanup
- Remove `"wechat"` from `reservedBuiltInChannelIDs` and `"wechat"` / `"wechat_user"` from `reservedBuiltInProtocols` in `internal/plugins/channel.go`; add `"wechat"` (`protocols: ["wechat", "wechat_user"]`) to `defaultPluginChannels` / `defaultPluginProtocols` in `contacts/plugin_channels.go`; update built-in plugin list tests.
- Fall back to legacy `wechat.*` Viper keys (`wechat.bot_token`, `wechat.bot_id`, `wechat.base_url`, `MISTER_MORPH_WECHAT_BOT_TOKEN`), normalize `"wechat"` -> `"plugin:wechat"` in `managed_runtime.go`, and switch Console `Settings › Channels` to render WeChat through the generic `PluginLoginPanel` + `PluginConfigSection` (`FT396`), deleting `cmd/mistermorph/consolecmd/wechat_login.go`, `wechat_login_test.go`, `/api/channels/wechat/login/*` routes, and the hardcoded `WeChatLoginPanel` in `web/console-nsh/components/settings/ChannelLoginPanels.tsx`!
- Keep `morph wechat`, `morph wechat login`, and `morph wechat logout` (`cmd/mistermorph/wechatcmd`) working as thin compatibility wrappers delegating to `channel-wechat` (`pluginchannel.Run` and `plugins` login runner).
- Delete `internal/channelruntime/wechat/`, `internal/wechatapi/`, and `internal/wechatlogin/` (plus WeChat-only `channelopts` / prompt blocks). If `internal/channelruntime/bluesky` and `internal/channelruntime/whatsapp` have already been retired on `master` so zero packages still import `internal/channelruntime/accountdm`, `cmd/mistermorph/accountdmcmd`, or `internal/bus/adapters/accountdm`, delete those unused `accountdm` runtime packages too (**never** delete `tools/accountdm/`, which `pluginchannel` uses).

### 3. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/wechat.md`, and `web/vitepress/docs/guide/*`.
- Add offline `httptest.NewServer` integration tests (`internal/channelruntime/pluginchannel/wechat_plugin_test.go`) covering QR login (`wait -> scaned_but_redirect -> need_verifycode -> confirmed`), `getupdates` + `context_token` replies, AES-128-ECB CDN download decryption & upload encryption, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · 2026-12-31 00:19
Moved from backlog/ to new/ at the owner's request on 2026-12-31.
