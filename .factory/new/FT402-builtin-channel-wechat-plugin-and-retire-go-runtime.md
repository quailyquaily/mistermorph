---
branch: factory/FT402-builtin-channel-wechat-plugin-and-retire-go-runtime
round: 1
---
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

## factory · plan · 2026-12-31 02:58
**Behaviour:** `morph wechat` and the plugin runtime do QR login (`wait`/`scaned`/`need_code` via `need_verifycode`, bare-hostname-only `scaned_but_redirect`, `expired`/`verify_code_blocked`/`binded_redirect`, `confirmed` -> `bot_token` secret + `bot_id`/`base_url` values, poll <=15s), persist `get_updates_buf` in `host.storage`, long-poll `/ilink/bot/getupdates`, dispatch inbound text/media (voice `voice_item.text` shortcut when present, otherwise AES-128-ECB CDN decryption after WeChat-CDN host validation, handling raw-base64 and hex AES keys), reply with the peer's latest `context_token`, renew typing via `sendtyping`, report `reauth_needed` on session expiry and `online`/`botId` when healthy, and send proactive `wechat:`/`wechat_user:` messages. Missing `bot_token` is a clear run error, not a panic. Empty `owner_user_ids` follows the existing Go behaviour.
**Design:** JS owns the iLink wire protocol, QR login and CDN AES-128-ECB (`internal/plugins/builtin/channel-wechat`). Go owns only registration (unreserve, contact defaults), legacy fallback (`internal/wechatlegacy`: `wechat.bot_token`/`bot_id`/`base_url` + `MISTER_MORPH_WECHAT_BOT_TOKEN` applied as a unit while the plugin has no token, with Console Settings showing/editing the non-secret values the runtime actually uses), `morph wechat` compat wrapper, generic Console `PluginLoginPanel`/`PluginConfigSection`, and `managed_runtime.go` `"wechat"` -> `"plugin:wechat"` normalization. Invariants: no Go WeChat runtime/api/login packages remain and no caller of deleted packages; `/settings/wechat/login/*` routes gone; manifest env name is `WECHAT_BOT_TOKEN` (manifest env names may not start with `MISTER_MORPH_`), old env/`wechat.*` stay Go-side fallbacks.
**Scope:** Built-in plugin, unreserve + contact defaults, compat rewiring, Console migration, delete `internal/channelruntime/wechat/`, `internal/wechatapi/`, `internal/wechatlogin/`, conditional `accountdm` runtime deletion if no importers remain (never `tools/accountdm/`), tests and docs. Out of scope: other channel items; `tools/builtin/url_fetch_wechat*` (live article extraction, not runtime).
**Decisions:** Follow on-master channel-slack/telegram/whatsapp wiring. Old bot applied as a unit; sign-out clears legacy bot too (new `AfterLogout` hook; env token cannot be cleared, CLI says so). Redirect validation is bare hostname only (stricter than Go). Plugin has no one-poller lock (documented divergence); conversations keyed `wechat:<user_id>`.
**Checking:** New offline `wechat_plugin_test.go` (QR flow, getupdates + context_token, AES CDN decrypt/encrypt, proactive, session expiry, no-token, host/key checks); full `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`; `nsh check` + `web/console-nsh/scripts/test.sh`. Live WeChat unavailable: mock servers only.

## factory · 2026-12-31 02:58
Built on `factory/FT402-builtin-channel-wechat-plugin-and-retire-go-runtime` (0b28c8f28, 24188e2bb), pushed. Tests pass: gofmt clean, `go vet ./...` clean, `go test ./...` 180 packages ok (coder run); manager re-ran gofmt/vet + pluginchannel/wechatlegacy/plugins/wechatcmd/integration, all ok. `nsh check` clean, Console test script 277 files 0 failed. One pre-existing-looking failure outside the script: `config-field-groups.test.mjs` `console.away_recap.quiet_minutes` 1 failure (untouched `console.*` key, not re-verified on base by coder). Not checked: live WeChat/iLink/CDN (mocks only); Console UI changed but not looked at in a browser; `docs/arch/go-dependency-audit.md` still links deleted `accountdmcmd/awareness.go` (left as audit snapshot). No installs. Decisions: manifest env `WECHAT_BOT_TOKEN` with `MISTER_MORPH_WECHAT_BOT_TOKEN` + `wechat.*` Go fallbacks; legacy bot applied as a unit; sign-out clears legacy via new `AfterLogout` hook (not wired in standalone `/runtime` daemon); actual old routes were `/settings/wechat/login/start|poll` and `/settings/wechat/logout`; inbound images typed by content (own commit, shared path); `url_fetch_wechat*` kept; unused `accountdm` runtime packages deleted, `tools/accountdm/` kept; `internal/runtimelock` left with no importers. Outside worktree/TMPDIR: coder memory note `ft402-builtin-channel-wechat.md` + line in `MEMORY.md` under `~/.claude/projects/.../memory/`.

## factory · review · 2026-12-31 03:17
head: 24188e2bb0eca47aeeffd7f8c8fbd8b297f9b2cd
verdict: fix
fix:
- [P1] cmd/mistermorph/pluginscmd/login.go:50, internal/daemonruntime/server_plugins.go:67: a generic WeChat sign-out (`morph plugins login channel-wechat --logout`, or the standalone `/runtime` plugin logout) reports success but leaves the legacy `wechat.bot_token` in place, so internal/wechatlegacy/legacy.go:104 applies the old bot again on the next start; every entry point that claims to sign out of WeChat must clear the persisted legacy credentials that can resurrect the bot (or refuse and say so), matching the Console AfterLogout and `morph wechat logout` behaviour. Verified by the reviewer with a temporary config and a fake token: generic logout exit 0 with the old token still present, `wechat logout` exit 0 with it removed.
notes:
- [P2] cmd/mistermorph/wechatcmd/command.go:126: logout warns only about MISTER_MORPH_WECHAT_BOT_TOKEN, not WECHAT_BOT_TOKEN; with the latter set it still prints disconnected and the next start uses it. The same invariant as the P1 above (a sign-out must not silently leave a live credential) applies to the warning.
- [P2] internal/plugins/builtin/channel-wechat/channel.js:504: on session expiry the plugin returns retryAfterMs 120000, so the host calls run again and re-polls, contradicting docs/channels/wechat.md:93 (stop polling) and the old Go behaviour; session expiry must stop polling until a fresh sign-in.
- [P2] internal/plugins/builtin/channel-wechat/channel.js:747: a file of exactly 50 MiB (52428800 bytes, the manifest max_file_bytes) expands past that limit under AES padding, so decryption validation or upload is then refused by the host; the declared plaintext limit must leave room for encryption overhead or the limit must account for ciphertext size.
- [P3] docs/arch/go-dependency-audit.md:118: still links the deleted accountdmcmd/awareness.go; point it at the historical version if the audit snapshot is kept.
- [P3] internal/runtimelock/lock.go:1: no production importers remain after this branch; dead code, no runtime effect.
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` exit 0 (180 packages ok, 17 no-test); `nsh check` clean; `web/console-nsh/scripts/test.sh` 277 files 0 failed (a first Console run failed only for a missing Rust toolchain in the throwaway HOME; with the existing toolchain all passed). Extra `config-field-groups.test.mjs` failure on console.away_recap.quiet_minutes reproduced identically on origin/master (3 pass, 1 fail) — base failure, not this branch. Not checked: live WeChat/iLink/CDN (mocks only, by design), Console UI in a browser, standalone /runtime logout over HTTP (code path only). No installs beyond nsh-extra/TypeScript auto-installed under the throwaway HOME by the Console test script.
