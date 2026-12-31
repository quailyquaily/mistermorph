---
branch: factory/FT400-builtin-channel-lark-plugin-and-retire-go-runtime
round: 3
---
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

## factory · plan · 2026-12-31 01:04
**Behaviour:** `morph lark` and the plugin runtime obtain a tenant token, fetch the WS endpoint, connect over binary `openWebSocket`, ping on the ClientConfig interval, ack data frames with `{"code":200}` within 3s, and dispatch `im.message.receive_v1` / `card.action.trigger` as normalized inbound messages. Send paths map photo/voice/file to Feishu image/audio/file uploads; proactive `lark:oc_...` and `lark_user:ou_...` route by receive_id_type. Empty `allowed_chat_ids` allows all chats. Legacy `lark.*` Viper keys still configure the plugin; missing app_id/app_secret is a clear run error, not a panic. First run and error cases follow the channel-slack plugin's restart-on-drop pattern.
**Design:** JS owns the Feishu wire protocol — the `pbbp2.Frame` codec is isolated in small pure functions so it is testable offline against a mock WS/HTTP pair. Go owns only registration (unreserve, contact defaults), legacy fallback (`internal/larklegacy`), `morph lark` compat wrapper, Console PluginConfigSection migration, and livesend preference with `internal/larkapi` HTTP fallback for chatinfo/offline sending. Invariant: no `oapi-sdk-go` import remains; `internal/larkapi` does not depend on the SDK.
**Scope:** Built-in plugin `internal/plugins/builtin/channel-lark`, unreserve + contact defaults, compat rewiring, delete `internal/channelruntime/lark/` and `tools/lark/`, `go mod tidy`, tests and docs. Out of scope: LINE/WeChat/Mixin items; `internal/bus/adapters/lark` only if it has no remaining caller.
**Decisions:** Follow the on-master channel-slack/telegram wiring for builtin registration, legacy fallback, command wrapper and livesend. Manifest env names use `LARK_APP_ID`/`LARK_APP_SECRET` (manifest env names may not start with `MISTER_MORPH_`); `MISTER_MORPH_LARK_*` and `lark.*` remain fallbacks — recorded here as it differs from the item wording.
**Checking:** New offline `lark_plugin_test.go` (frame ping/event/fragmentation, ack, text/post/image/audio inbound, photo/voice/file sends, approvals/questions cards, proactive send); full `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`; `nsh check` + `web/console-nsh/scripts/test.sh` since Console sources change. Live Feishu tenant not available: protocol behaviour checked only against mocks.

## factory · 2026-12-31 01:04
Built on `factory/FT400-builtin-channel-lark-plugin-and-retire-go-runtime` (1b7b71940, ab1571f0b, ac0049e49), pushed. Tests pass: gofmt clean, `go vet ./...` clean, `go test ./...` 182 packages ok, `nsh check` clean, Console test script 278 files 0 failed. Not checked: live Feishu/Lark tenant (frame protocol, cards, emoji types, uploads verified only against offline mocks); Console UI changed but was not looked at in a browser (headless tests only); demos tidied but not built/run. No installs beyond repo-pinned dependencies. Decisions: manifest env names are `LARK_APP_ID`/`LARK_APP_SECRET` with `MISTER_MORPH_LARK_*` + `lark.*` fallbacks (see plan); `internal/bus/adapters/lark` deleted (no caller left); `integration/channel_bots.go` untouched (no Lark bot there); Lark prompt block removed like Slack's. One pre-existing-looking failure outside the required test script: `config-field-groups.test.mjs` 1/4 on `console.away_recap.quiet_minutes`, untouched by this change and not re-verified on base.

## factory · review · 2026-12-31 01:16
head: ac0049e49b1b1e3ff9e17e3249c4556f7cea7137
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/relay.go:65: after legacy migration the Console shows defaults (strict, empty allowed_chat_ids, Feishu CN base_url) while the runtime uses the legacy values (e.g. lark.group_trigger_mode=talkative, a chat allowlist, the intl base_url); FallbackKeys only marks credentials configured and ConfigFallback backfill handles only Telegram, and picking the displayed strict does not trigger a save. Invariant: after migration the Console must display and allow editing the non-secret config the runtime actually uses.
notes:
- [P2] internal/contactsruntime/sender.go:355: after livesend delivers the file, a failing caption loses partial-success state (the HTTP path keeps it via PartialDeliveryError), so a retry can re-send the file; reproduced with a mock request.
- [P2] internal/plugins/builtin/channel-lark/channel.js:1106: attachment download does not refresh-and-retry on token expiry (401), unlike the API/upload paths; mock HTTP 401 confirmed a single attempt.
- [P2] web/console-nsh/lib/core/config-field-groups.js:282: migration removed Lark timeout/concurrency/listen/group-threshold settings with no plugin-config equivalent; legacy values still read at runtime but no longer editable from Settings.
- [P2] docs/channels/lark.md:104: docs claim approval buttons are restricted to owner_user_ids, but the approval callback only validates the chat ID; docs must describe the actual authorization scope.
- [P3] docs/arch/go-dependency-audit.md:52: still references the deleted Go Lark runtime files and SDK dependency; main module, both demos and Go imports confirmed free of oapi-sdk-go, no callers of deleted packages found.
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:28: console.away_recap.quiet_minutes fails 3-pass/1-fail on both origin/master and this head; baseline failure, not branch-caused.
Tests in review: gofmt clean, go vet clean, go test ./... passed on full rerun (182 packages ok, 18 no-test; first run had one telegram poll timeout flake that passed alone and routes to notes, not fix); TestLarkPlugin 5/5 offline mock HTTP+binary WS (fragmentation, ACK without waiting for task, token refresh, media, approvals/questions, proactive); nsh check clean; web/console-nsh/scripts/test.sh 278 files 0 failed. Not checked: live Feishu/Lark tenant, human browser interaction, demo builds. No installs. Review made no file changes; worktree clean at the reviewed head.

## factory · 2026-12-31 04:26
Fix round 2 built on `factory/FT400-builtin-channel-lark-plugin-and-retire-go-runtime` (3a4509ab6, a548d9ea4), pushed. The latest review's P1 is fixed at its root cause: `larklegacy.fallbackValues` is now the single source behind runtime `Apply`, the new Console `ConfigFallback`, and `FallbackKeys`, so the Console (both `consolecmd/relay.go` and the standalone runtime's Plugins page in `daemonruntime/server_plugins.go`) displays and lets the owner save the legacy `lark.*` values the channel actually runs with — group_trigger_mode, allowed_chat_ids, base_url, and credentials per the Telegram contract — while plugin-saved values still win and the group_trigger_mode explicitness rule is unchanged. No plan change: the earlier design holds, this was an isolated wiring gap. Tests pass: gofmt clean, `go vet ./...` clean, `go test ./...` 182 packages ok (throwaway HOME); manager re-ran `internal/larklegacy`, `cmd/mistermorph/consolecmd` and `internal/daemonruntime` — all ok. `nsh check`/Console script not run: no `web/console-nsh` source changed. Not checked: live Feishu/Lark tenant; real Console UI in a browser; clearing a legacy allowlist to empty from the page (existing Apply behaviour). No installs beyond repo-pinned dependencies. The four P2 review notes were left untouched, as instructed; the P3 docs note in `docs/arch/go-dependency-audit.md` was updated.

## factory · review · 2026-12-31 04:32
head: a548d9ea46cb7abed5440b8892b0b245f7e9fa35
verdict: fix
fix:
- [P1] internal/daemonruntime/server_plugins.go:172: the standalone runtime Plugins page can still show the wrong Lark config on the production path, where the reader it gets is already a snapshot (`FileOwner.CurrentReader()` / `NewReaderSnapshot`), so the original `InConfig` information is lost: with only plugin credentials configured the runtime runs `strict` but the page shows `talkative`, and with both a legacy config value and an env var for App ID the runtime uses the config-file value but the page shows the env value; both reproduced in review. This is the round-1 P1 not fully resolved on this surface. Invariant: both Console surfaces must display the non-secret config the runtime actually uses, from the reader flavour the production path actually passes, not only from a live Viper reader.
notes:
- [P2] internal/plugins/builtin/channel-lark/.morph-plugin/plugin.json:62: with a non-empty legacy allowlist, clearing `allowed_chat_ids` in the Console deletes the plugin field and the legacy allowlist is read again on both surfaces (reproduced); an explicit empty value must allow all chats, only an unset value falls back.
- [P2] internal/contactsruntime/sender.go:355: unchanged from round 1; after the file is delivered a failing caption still loses partial-success state on the livesend path.
- [P2] internal/plugins/builtin/channel-lark/channel.js:1106: unchanged from round 1; attachment download does not refresh-and-retry on a 401 token expiry, unlike the API/upload paths.
- [P2] web/console-nsh/lib/core/config-field-groups.js:282: unchanged from round 1; removed legacy Lark settings still have no plugin-config equivalent in Settings.
- [P2] docs/channels/lark.md:106: unchanged from round 1; docs restrict approvals to owner_user_ids while the callback only validates the chat; no evidence any of the four round-1 P2s worsened.
Tests in review: gofmt clean, `go vet ./...` clean, `go test ./...` passed (182 packages ok); `nsh check` clean and `web/console-nsh/scripts/test.sh` 278 files 0 failed after script retries (round 2 touched no `web/console-nsh` source). Production-snapshot flavour reproduced with a Go overlay test (values above); round-1 fix holds on the live-reader path. `AwayRecap` passed alone on this head, `origin/master` and `master` in this review; the round-1 baseline failure did not reproduce. No `oapi-sdk-go` in Go sources or module files, old Lark dirs deleted, `never` paths untouched, `git diff --check` clean. Not checked: live Feishu/Lark tenant. No installs. Outside dir: the Console test script auto-created `/tmp/nsh.F4lq10` (symlink into this run's TMPDIR, auto-removed). Worktree clean at the reviewed head; review made no file changes.

## factory · 2026-12-31 07:46
Fix round 3 built on `factory/FT400-builtin-channel-lark-plugin-and-retire-go-runtime` (97fac8975), pushed. The round-2 review P1 is fixed at its shared root cause: `agentsettings.ReaderSnapshot` now keeps the source's config layer (`InConfig` provenance and `ConfigValue`) through every copy and the file owner's reload, and `larklegacy` reads a config value from that layer, so the standalone runtime's Plugins page — which production feeds a snapshot (`FileOwner.CurrentReader()` / `NewReaderSnapshot`) — displays the non-secret config the run actually uses. Reproduced cases now agree: plugin credentials only no longer show the default `talkative`, and a legacy config `lark.app_id` wins over `MISTER_MORPH_LARK_APP_ID` on the page as it does at runtime. The daemonruntime surface-local wrapper was removed; the earlier plan holds, no replan. Tests pass: gofmt clean, `go vet` clean on changed packages, coder full gate `go test ./...` EXIT=0 (182 packages ok) in its log, and manager re-ran `internal/agentsettings`, `internal/larklegacy`, `internal/daemonruntime`, `cmd/mistermorph/consolecmd` — all ok. `nsh check`/Console script not run: no `web/console-nsh` source changed. Not checked: live Feishu/Lark tenant; real Console UI in a browser. The four P2 notes were left untouched, as instructed. No installs beyond repo-pinned dependencies. Outside dir: none new in `/tmp` from this round (Console test script not run).

## factory · review · 2026-12-31 07:52
head: 97fac89750144a4aa4259c4bb85a027e2d15535c
verdict: pass
notes:
- [P2] internal/chatinfo/fetcher.go:135: after plugin config overrides the legacy credentials and API address, clearing the plugin config leaves an existing Fetcher on the cleared values; larkAccess() recomputes from the previously merged f.larkCreds and loses the original fallback values (reproduced in review: a reused instance returns cli_override where a fresh instance returns cli_old). Invariant: clearing the plugin override must return an existing Fetcher to the same legacy fallback a fresh instance would use.
- [P2] internal/plugins/builtin/channel-lark/.morph-plugin/plugin.json:62: unchanged from round 2; with a non-empty legacy allowlist, clearing allowed_chat_ids in the Console deletes the plugin field and the legacy allowlist is read again on both surfaces and at runtime (reproduced); an explicit empty value must allow all chats, only an unset value falls back.
- [P2] internal/contactsruntime/sender.go:355: unchanged from round 1; after the file is delivered via livesend a failing caption still loses partial-success state.
- [P2] internal/plugins/builtin/channel-lark/channel.js:1106: unchanged from round 1; attachment download does not refresh-and-retry on a 401 token expiry, unlike the API/upload paths.
- [P2] web/console-nsh/lib/core/config-field-groups.js:282: unchanged from round 1; removed legacy Lark timeout/concurrency/listen/group-threshold settings still have no plugin-config equivalent in Settings.
- [P2] docs/channels/lark.md:106: unchanged from round 1; docs restrict approvals to owner_user_ids while the callback in internal/channelruntime/pluginchannel/runtime.go:1001 only validates the chat.
Tests in review: gofmt clean, `go vet ./...` clean, `go test ./...` passed on first run (182 packages ok, 18 no-test); TestLarkPlugin 5/5 rerun. Round-2 P1 verified fixed via temporary Go overlay reproductions (TestFT400Audit, files not kept in the worktree): production HTTP route and snapshot-injected relay FallbackKeys/ConfigFallback agree with resolveManagedPluginChannel in 4/4 scenarios (48 page comparisons) across NewReaderSnapshot, FileOwner.CurrentReader() and LoadCandidate/ReplaceReader snapshots — plugin-credentials-only now shows strict (not talkative), and a legacy config lark.app_id (cli_file) wins over MISTER_MORPH_LARK_APP_ID (cli_env) on both surfaces as it does at runtime; non-secret config/env combinations also agree, and no App Secret was exposed. The two P2 reproductions above (cleared allowlist, cleared chatinfo override) failed as described and are notes, not fix. `nsh check`/Console script skipped: round 3 changed no web/console-nsh source. No oapi-sdk-go in Go sources or module files (main and demos), old Lark dirs deleted, never paths untouched, `git diff --check` clean, origin/master already merged into the branch (merge-tree clean). Not checked: live Feishu/Lark tenant, real Console UI in a browser, demo builds. No installs. Outside dir: none new in /tmp from this review. Worktree clean at the reviewed head; review made no file changes.

## factory · 2026-12-31 09:14
Shipped to master in merge 0f467f471ec6da76bc0b5e25b33bfdaa6706f589, tagged v0.3.227 and pushed. No linked issue or PR to close. Branch left in place (ship has no clean step).
