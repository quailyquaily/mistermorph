---
branch: factory/FT403-builtin-channel-mixin-plugin-and-retire-go-runtime
round: 2
---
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

## factory · plan · 2026-12-31 03:01
**Behaviour:** `morph mixin` and the plugin runtime mint per-request EdDSA JWTs, verify the bot via `GET /me`, connect to Blaze over binary WebSocket (`Mixin-Blaze-1`), send gzipped frames, `LIST_PENDING_MESSAGES` on connect (and periodically as keepalive), ACK processed messages, and dispatch PLAIN_* and ENCRYPTED_* (TEXT/POST/IMAGE/DATA/AUDIO/STICKER/VIDEO) inbound. ENCRYPTED payloads use `/sessions/fetch` recipient sessions with MD5 checksum and the session envelope, refreshing sessions on mismatch. Outbound photo/voice/file go via `POST /attachments` + `host.uploadFile`; approvals render as `APP_BUTTON_GROUP`; proactive `mixin:<uuid>` and `mixin:@<identity_number>` resolve to the deterministic person-to-person conversation. Empty `allowed_conversation_ids` allows all. Legacy `mixin.keystore_file` + `MISTER_MORPH_MIXIN_KEYSTORE_FILE`/`_JSON` still configure the plugin; missing/invalid credentials are a clear run error, not a panic. First run and error cases reconnect with backoff.
**Design:** JS owns the Mixin wire protocol (JWT, Blaze gzip binary WS, session E2EE, media, approvals) in `internal/plugins/builtin/channel-mixin`. Go owns registration (unreserve, contact defaults), legacy fallback (`internal/mixinlegacy`), `morph mixin` compat wrapper, Console PluginConfigSection migration, `managed_runtime.go` `"mixin"` -> `"plugin:mixin"`, livesend preference with `internal/mixinapi` offline fallback (mixinapi kept, not deleted). Invariants: no `internal/channelruntime/mixin/` or `tools/mixin/` remains and no caller of deleted packages; after migration the Console displays and edits the non-secret config the runtime actually uses (ConfigFallback backfills allowed_conversation_ids/group_trigger_mode/URLs, not only credentials); manifest env name is `MIXIN_KEYSTORE_JSON` (manifest env names may not start with `MISTER_MORPH_`), with `MISTER_MORPH_MIXIN_KEYSTORE_JSON`/`_FILE` and `mixin.*` as Go fallbacks.
**Scope:** Built-in plugin, unreserve + contact defaults, compat rewiring (wrapper, integration bot, contacts_send livesend), Console migration, delete the two Go packages above, tests and docs. Out of scope: FT400/FT401/FT402/FT405; new Mixin features beyond legacy parity.
**Decisions:** Follow on-master channel-slack/telegram/whatsapp wiring. Manifest env `MIXIN_KEYSTORE_JSON` (differs from item wording, which requested `MISTER_MORPH_MIXIN_KEYSTORE_JSON` — that name is rejected by manifest validation; old names remain Go-side fallbacks). Per-recipient message ids MD5-derived (host has no SHA-1); PLAIN_ answered unencrypted; groups follow `group_trigger_mode`.
**Checking:** New offline `mixin_plugin_test.go` (mock Blaze WS + Mixin REST: JWT auth, gzip frames, LIST_PENDING/ACK, PLAIN_TEXT and ENCRYPTED_TEXT round-trip cross-checked against `internal/mixinapi`, attachments, approvals, legacy keystore_file fallback, proactive, missing credentials, allowlist); full `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`; `nsh check` + `web/console-nsh/scripts/test.sh`. Live Mixin unavailable: mocks only.

## factory · 2026-12-31 03:50
Built on `factory/FT403-builtin-channel-mixin-plugin-and-retire-go-runtime` (2f084ee3b, 0ba62bb44, 5b8c71030, 53b88be77), pushed. Tests pass: gofmt clean, `go vet ./...` clean, `go test ./...` 183 packages ok, 18 no-test (coder run); manager re-ran gofmt, targeted vet and pluginchannel/mixinlegacy/mixinapi/mixincmd tests, all ok (TestMixinPlugin* 6/6). `nsh check` clean, Console test script 278 files 0 failed. One pre-existing-looking failure outside the script: `config-field-groups.test.mjs` `console.away_recap.quiet_minutes` (untouched `console.*` key, also failing on base in FT400/FT401/FT402 runs). Not checked: live Mixin/Blaze (mocks only); Console UI changed but not looked at in a browser. No installs beyond repo-pinned deps/toolchain. Decisions: manifest env `MIXIN_KEYSTORE_JSON` with `MISTER_MORPH_MIXIN_*` + `mixin.*` Go fallbacks (see plan); message ids MD5-derived; PLAIN_ answered unencrypted; `mixin:@<id>` proactive works only while the channel runs. `internal/mixinapi` kept (offline fallback + envelope cross-check, new `envelope.go` exports existing helpers); callerless leftovers noted by coder: `internal/promptprofile` Mixin blocks, `internal/bus/adapters/mixin/inbound.go`, `internal/mixinapi/blaze.go`. Outside worktree/TMPDIR: coder memory note under `~/.claude/projects/.../memory/` and harness files under `/tmp/claude-995/`.

## factory · review · 2026-12-31 04:00
head: 53b88be77939cf524f6c24d26cfb03ca2fa29ad7
verdict: fix
fix:
- [P1] internal/plugins/builtin/channel-mixin/channel.js:953: group approval only checks the conversation (approvalChats); pluginchannel/runtime.go:749,1002 text-command and button paths likewise do not check the originator, so any other member of the same group can approve or deny someone else's task (the old Go runtime on master checked conversation and originator). An approval must be applied only when the presser is the originator in that conversation; an unauthorized attempt leaves the approval pending.
- [P1] internal/plugins/builtin/channel-mixin/channel.js:837: readContent has no STICKER case, so PLAIN_STICKER and ENCRYPTED_STICKER are both dispatched as unsupported despite the plan requiring STICKER handling (docs/channels/mixin.md:118 also documents it as unsupported). Both sticker categories must enter a working sticker handling path.
- [P1] internal/plugins/builtin/channel-mixin/channel.js:1047: a non-empty but malformed keystore from env/config only sets not_configured and returns a 60s retry with no error, while pluginchannel/runtime.go:1199,1204 fail-fast requires an error with state offline, so `morph mixin` loops silently instead of reporting a startup error. Invalid (non-empty) credentials must produce a clear, redacted startup error (distinct from missing credentials), not a silent retry loop.
notes:
- [P2] internal/plugins/builtin/channel-mixin/channel.js:453,698: invalid device public keys are silently dropped; when every record is invalid the plugin falls back to plaintext /messages, where the old internal/mixinapi code errored. Distinguish "no encrypted session" from unparseable session data; malformed session data must not silently downgrade to plaintext.
- [P2] internal/contactsruntime/sender.go:1566: an unsaved mixin:<user_uuid> contact is parsed as a conversation and rewritten to mixin:conversation:<uuid>, losing the plugin's per-user deterministic private-conversation fallback; saved contacts and mixin:@<identity_number> are unaffected. The full contacts_send path for a bare user UUID needs coverage.
- [P2] internal/plugins/builtin/channel-mixin/.morph-plugin/plugin.json:48: clearing a non-empty legacy allowed_conversation_ids in the Console deletes the saved plugin value (internal/plugins/config.go:271,848), after which the legacy fallback resurrects the old allowlist, so migrated users cannot express "allow all conversations" through plugin settings alone.
- [P2] internal/plugins/builtin/channel-mixin/channel.js:1066: the Blaze handshake always signs GET/ regardless of a configured blaze_url path/query, so a non-default blaze_url would send a JWT whose signature does not match the request URI; the default URL is unaffected.
- [P3] docs/channels/mixin.md:51: says the Console managed runtime also uses mixin.serve_listen, but managed_runtime.go:620 inherits only timeout/concurrency for it; document the CLI and Console-managed modes accurately.
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:28: `console.away_recap.quiet_minutes` failure reproduces on origin/master (base), not caused by this branch. Branch tests otherwise pass: gofmt/vet/go test (183 packages ok, 18 no-test), nsh check clean, console test script 278 files 0 failed on rerun.

## factory · 2026-12-31 07:26
Fix round 2 built on `factory/FT403-builtin-channel-mixin-plugin-and-retire-go-runtime` (d328a8c00, 48465f1c1), pushed. All three round-1 P1s fixed at their root cause, no plan change (earlier design holds): (1) approvals — the pluginchannel runtime now requires the presser/typer to be the sender of the message the task came from (`approvalRequester` in runtime.go, both the text-command and `deliverApproval` paths; a refusal restores the claim so the approval stays open, missing userId also refused), applied to every plugin channel; Mixin's own group check stays as the first line. Contract documented in `assets/schema/morph-plugin-channel.d.ts` and `docs/plugins.md`. (2) Stickers — `PLAIN_STICKER`/`ENCRYPTED_STICKER` are read as pictures: attachment-form stickers download as images, `sticker_id` stickers are fetched via `GET /stickers/<id>` (Lottie/non-picture assets are not downloaded and are reported to the agent as an attachment note; a sticker naming nothing fetchable is unsupported). Docs updated (`docs/channels/mixin.md`, plugin README). (3) Keystore — a missing/blank keystore still waits as `not_configured` with a 60s retry; a non-empty invalid keystore now sets `offline` with a redacted `Mixin keystore is invalid: …` detail and throws, so `morph mixin` exits via FailFastOffline; key values are redacted from the message. Tests pass: gofmt clean, `go vet` clean (targeted rerun by manager over pluginchannel/plugins), full `go test ./...` gate completed by the coder before committing, and manager reran `internal/channelruntime/pluginchannel` (incl. TestMixinPluginStickers, TestMixinPluginGroupApprovalNeedsRequester, TestMixinPluginInvalidKeystoreFailsFast, TestPluginChannelApprovalNeedsRequester, TestMixinPluginEndToEnd), `internal/mixinlegacy`, `internal/mixinapi`, `internal/plugins` — all ok. `web/console-nsh` untouched this round, so no `nsh check`/Console script rerun. Not checked: live Mixin/Blaze and real sticker assets (mocks only). No installs beyond repo-pinned deps. The round-1 P2 notes were left untouched, as instructed.

## factory · review · 2026-12-31 07:37
head: 48465f1c17fcf6162b947d89df60e2e3672d7556
verdict: pass
notes:
- [P2] internal/plugins/builtin/channel-mixin/channel.js:467: Invalid device public keys are silently discarded. If all records are invalid, line 711 falls back to plaintext. Malformed session data must remain distinguishable from recipients without encrypted sessions.
- [P2] internal/contactsruntime/sender.go:1566: An unsaved `mixin:<user_uuid>` is treated as a conversation, preventing the plugin's deterministic private-conversation fallback. Bare user UUIDs must remain resolvable through the complete `contacts_send` path.
- [P2] internal/plugins/builtin/channel-mixin/.morph-plugin/plugin.json:48: Clearing a migrated allowlist deletes the plugin setting and restores the legacy allowlist. Users must be able to explicitly select allow-all through Console settings.
- [P2] internal/plugins/builtin/channel-mixin/channel.js:1109: Blaze authentication always signs `/`. A configured URL containing a path or query requires the actual request URI in the JWT signature.
- [P3] docs/channels/mixin.md:51: Console-managed Mixin inherits timeout and concurrency but ignores `mixin.serve_listen`. Documentation must distinguish standalone and managed runtime settings.
- [P3] docs/channels/mixin.md:96: Missing credentials cause CLI validation to exit immediately. Only the directly invoked plugin waits in `not_configured`. Document both startup paths.
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:28: The `console.away_recap.quiet_minutes` assertion fails identically on HEAD and origin/master. This is a pre-existing failure.
- [P3] web/console-nsh/tests/plugin-canvas.test.tsx:308: The workspace-read assertion failed once during parallel execution, passed on automatic retry, and passed separately on origin/master. No causal link to this diff was found.

## factory · 2026-12-31 09:14
Shipped to master in merge 1ff599d258fef55824aead14ef4ee8b4a98ed7eb, tagged v0.3.227 and pushed. No linked issue or PR to close. Branch left in place (ship has no clean step).
