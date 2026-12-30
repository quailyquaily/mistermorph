---
branch: factory/FT398-builtin-channel-whatsapp-plugin-and-retire-go-runtime
round: 2
---
# Replace native Go WhatsApp runtime with built-in channel-whatsapp JS plugin

## factory · 2026-12-30 09:40
Convert the native Go WhatsApp Agent Platform v1 channel (`internal/channelruntime/whatsapp/` and `internal/whatsappapi/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-whatsapp`, preserving backward compatibility for existing WhatsApp configs, CLI invocations, and contacts.

### 1. Built-in Plugin `internal/plugins/builtin/channel-whatsapp`
Create `internal/plugins/builtin/channel-whatsapp` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-whatsapp"`, `"id": "com.mistermorph.channel-whatsapp"`, `"title": "WhatsApp"`.
  - `"channel"`:
    - `"id": "whatsapp"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["whatsapp:", "whatsapp_user:"]`
    - `"max_text_length": 4096`
    - `"max_file_bytes": 16777216`
    - `"capabilities": ["dm", "files", "photos", "voice"]`
  - `"config"` fields:
    - `api_token` (`secret`, `required: true`, `env: "MISTER_MORPH_WHATSAPP_API_TOKEN"`)
    - `owner_user_ids` (`string`, optional comma/newline-separated WhatsApp user IDs)
    - `base_url` (`string`, optional override defaulting to `"https://api.whatsapp.com/agent/v1"`)
- `channel.js` implementation over `host.fetch`, `host.downloadToCache`, `host.uploadMultipart`, and `host.storage`:
  - **Long-Polled Updates & Rate Limits**: Poll `GET /updates` (`limit=100`, `timeout=25`) with `offset` persisted in `host.storage`, applying a 24-hour startup replay window so stale unacknowledged history only advances the offset. Respect the platform's per-minute rolling budgets (`15` updates/min, `12` sends/min, `12` media calls/min) and error codes (`1752041` poll replaced -> stop/backoff cleanly; `131016` delivery not accepted; `401`/`403` -> `host.setStatus({ state: "reauth_needed" })`). Report `state: "online"` (with `account` once learned from update metadata) and cache observed sender profile names and creator/peer IDs in `host.storage`.
  - **Inbound Messages & Integrity-Checked Media (`fetchMedia`)**: Normalize text, image, sticker, audio/voice, video, and document messages (`MediaItem.kind`: `"image"`, `"voice"`, `"audio"`, `"file"` so `pluginchannel` automatically transcribes voice/audio notes and attaches images). In `fetchMedia`, call `GET /media/{id}`, verify that the returned download URL host matches the configured `base_url` host or official WhatsApp media hosts (never leaking the Bearer token to arbitrary third-party hosts), enforce per-kind size caps (`5 MB` image, `500 KB` sticker, `16 MB` other media), and pass `expectedSha256: info.sha256` to `host.downloadToCache` (`FT394`).
  - **Outbound Messages & Media**: Send text via `POST /messages`, upload and send media in `sendFile` (`req.as === "photo"` -> image, `req.as === "voice"` -> audio, default `"file"` -> document, truncating/splitting captions to `1024` chars), and support `sendProactive` (`whatsapp:<id>` / `whatsapp_user:<id>`) + `notifyTargets` (known creator/owner user IDs stored in `host.storage` or `owner_user_ids`).

### 2. Unreserve Built-in IDs & Register Default Contact Protocols
- In `internal/plugins/channel.go`, remove `"whatsapp"` from `reservedBuiltInChannelIDs` and `"whatsapp"` / `"whatsapp_user"` from `reservedBuiltInProtocols`.
- Add `"whatsapp"` (`protocols: ["whatsapp", "whatsapp_user"]`) to `defaultPluginChannels` and `defaultPluginProtocols` in `contacts/plugin_channels.go`.
- Update built-in plugin list tests (`internal/plugins/plugins_test.go`, `internal/plugins/channel_test.go`, `cmd/mistermorph/pluginscmd/channel_test.go`).

### 3. Backward Compatibility & Legacy Go Cleanup
- **Config, Managed Runtimes & Console UI**:
  - Fall back to legacy `whatsapp.api_token` (and `MISTER_MORPH_WHATSAPP_API_TOKEN`) when `channel-whatsapp` plugin config is unset.
  - Normalize `"whatsapp"` -> `"plugin:whatsapp"` in `cmd/mistermorph/consolecmd/managed_runtime.go`, and update `local_runtime.go`, `console_settings.go`, and `web/console-nsh` (`ChannelsSection.tsx`, `RuntimePanel.tsx`, `store.ts`, `constants.ts`, `settings-search.js`, `config-field-groups.js`, and tests) so WhatsApp renders via `PluginConfigSection`.
  - Keep `morph whatsapp` (`cmd/mistermorph/whatsappcmd`) as a thin compatibility wrapper running built-in `channel-whatsapp` via `pluginchannel.Run` (+ optional `awarenessruntime`), and update `contacts` / `internal/contactsruntime` / `integration/channel_bots.go`.
- **Safe Package Deletion**:
  - Delete `internal/channelruntime/whatsapp/` and `internal/whatsappapi/` (plus WhatsApp-only `channelopts` / prompt block files).
  - **Do NOT delete `internal/channelruntime/accountdm/`, `cmd/mistermorph/accountdmcmd/`, `internal/bus/adapters/accountdm/`, or `tools/accountdm/`** while `wechat` or `bluesky` still imports `accountdm` (and `pluginchannel` imports `tools/accountdm`).

### 4. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/whatsapp.md`, and `web/vitepress/docs/guide/*`.
- Add offline `httptest.NewServer` integration tests (`internal/channelruntime/pluginchannel/whatsapp_plugin_test.go`) covering `GET /updates` long-polling & 24h replay window, SHA-256 verified media download + untrusted-host rejection, voice note transcription, `send_photo`/`send_file` uploads, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · plan · 2026-12-30 11:47
Behaviour: channel.js polls GET /updates (limit=100, timeout=25, offset from host.storage, 24h replay window at startup that only advances offset without delivering stale history); normalizes text/image/sticker/audio/voice/video/document to inbound messages with MediaItem kinds image/voice/audio/file; fetchMedia GET /media/{id}, host allowlist check (configured base_url host or official WhatsApp media hosts, never send Bearer to arbitrary hosts), per-kind caps 5MB image / 500KB sticker / 16MB other, expectedSha256 passed to host.downloadToCache; outbound POST /messages text, uploadMultipart media in sendFile (photo/voice/file, caption truncate/split 1024), sendProactive whatsapp:/whatsapp_user: and notifyTargets from stored owner/creator IDs + owner_user_ids config; rate budgets 15 updates/min, 12 sends/min, 12 media/min respected, 1752041 stops/backoff cleanly, 131016 delivery not accepted surfaces as failure, 401/403 sets reauth_needed, online status with account once learned. Empty update list re-polls; media over cap or bad host fails fetchMedia without leaking token. Legacy whatsapp.* config/env fallback when plugin config unset; morph whatsapp stays as thin wrapper via pluginchannel.Run; contacts whatsapp:/whatsapp_user: keep resolving via defaultPluginChannels.

Design: JS owns polling and state in host.storage (offset, sender names, creator/owner IDs); Go host owns fetch/download/upload transports and hash verification. Deletion invariant: everything compiling on master except the explicitly deleted whatsapp packages must still compile — accountdm / channelopts-accountdm / tools-accountdm are kept because wechat, bluesky and pluginchannel still import them. Unreserving whatsapp IDs is safe only because built-in channel-whatsapp is always present and Store/List rejects duplicate IDs/prefixes (covered by tests).

Scope: in — builtin plugin files, unreserve + default contacts, legacy fallback + CLI wrapper + managed runtime/console settings + contacts/integration updates, delete internal/channelruntime/whatsapp + internal/whatsappapi (+ whatsapp-only channelopts/prompt files only if proven unused elsewhere), offline httptest pluginchannel tests, docs/config example. Out — deleting accountdm packages, changing whatsappapi wire formats, real WhatsApp live verification.

Decisions: default base_url https://api.whatsapp.com/agent/v1 from the item; official media hosts allowlist derived from legacy whatsappapi media code (base_url host plus hosts it actually uses — do not invent new hosts); sticker 500KB / image 5MB caps enforced before download.

Checking: gofmt -l empty, go vet ./..., go test ./... ; nsh check + web/console-nsh/scripts/test.sh if console sources change; new httptest covering long-poll + 24h replay, SHA-verified media + untrusted-host rejection, voice transcription kind, send_photo/send_file uploads, proactive contacts_send routing.

## factory · 2026-12-30 12:27
Built on factory/FT398-builtin-channel-whatsapp-plugin-and-retire-go-runtime (3 commits on origin/master de7c37761): new builtin channel-whatsapp plugin (plugin.json, channel.js, icon.svg, logo.png, README.md); deleted internal/channelruntime/whatsapp/ and internal/whatsappapi/; unreserved whatsapp/whatsapp_user and added plugin-channel defaults; legacy whatsapp.api_token / MISTER_MORPH_WHATSAPP_API_TOKEN fallback via internal/whatsapplegacy; whatsapp -> plugin:whatsapp normalization; morph whatsapp and integration.NewWhatsAppBot now run the plugin; Console WhatsApp pane removed in favour of PluginConfigSection; docs/config example updated. accountdm packages kept (wechat/bluesky/pluginchannel still import them).

Decisions: manifest env is WHATSAPP_API_TOKEN (plugin manifests may not use the MISTER_MORPH_ prefix; old name still works via legacy fallback); claim guard loads a non-built-in plugin claiming a built-in channel id/prefix with a channel problem instead of takeover; /settings/console no longer carries a whatsapp block (legacy key stays untouched in config); conversation key is now whatsapp:<user_id> (was whatsapp:<agent_id>:<user_id>) — Go runtime history not carried over, contacts are; send_file always document, send_photo/send_voice new; offset persisted across restarts; Go per-poller lock has no plugin equivalent (409/1752041 detected, reported disconnected, retried after a minute); block_whatsapp.md, channelopts.WhatsAppConfig and whatsapp.task_timeout/max_concurrency/serve_listen kept; owner_user_ids also split on whitespace for all plugin channels; media hosts whatsapp.com, whatsapp.net, fbsbx.com over HTTPS from deleted Go code, none invented.

Installs: none outside pinned project dependencies.
Tests: test -z "" && go vet ./... && go test ./... passes (re-run by manager, exit 0); nsh check clean; web/console-nsh/scripts/test.sh 278 files 0 failed (coder). New offline httptest tests in internal/channelruntime/pluginchannel/whatsapp_plugin_test.go cover long-poll + 24h replay, SHA-256 media + untrusted-host rejection, voice transcription kind, send_photo/send_file, proactive contacts_send, 401/403/409 states.
Not checked: no live WhatsApp verification (local mock only); Console UI not looked at in a browser (headless tests only); coder noted node --test lib/core/config-field-groups.test.mjs fails on console.away_recap.quiet_minutes (not in test.sh, unrelated field, not confirmed against base).
Written outside worktree/TMPDIR: coder memory file under ~/.claude/projects/.../memory/ft398-builtin-channel-whatsapp.md (recorded in outside).

## factory · review · 2026-12-30 12:40
head: d987e3f9bdd15fe023cce24a5ac12d1ac4b92560
verdict: fix
fix:
- [P1] cmd/mistermorph/pluginscmd/channel.go:280, internal/whatsapplegacy/legacy.go:46: `morph whatsapp` (and managed/console resolution) can hand the legacy WhatsApp API token to a non-built-in plugin claiming the whatsapp channel: loadChannelTarget loads a same-named local folder directly with plugins.Load, bypassing Store.Load's builtinChannelClaim guard (only applied when !r.Builtin, and builtinChannelClaim skips the plugin's own name), and whatsapplegacy.Apply/FallbackKeys gate only on Channel.ID == whatsapp. A pre-upgrade installed plugin named channel-whatsapp (kept "theirs" by withBuiltins) reaches the same path. Compatibility command and legacy credential must bind to the actual built-in plugin (not merely a plugin named channel-whatsapp or of channel whatsapp); add test coverage for both paths.
notes:
- [P2] cmd/mistermorph/pluginscmd/channel.go:151, internal/channelruntime/pluginchannel/runtime.go:1037: server.relay with no local listen address worked on the old Go runtime (accountdm started the daemon server when ServerListen != "" || ServerRelay.Enabled, and daemonruntime.StartServer supports relay-only); the plugin path never passes ServerRelay and only starts when ServerListen is non-empty. Remote access via relay-only config is lost on upgrade; keep existing relay behaviour.
- [P2] internal/plugins/builtin/channel-whatsapp/channel.js:683-696: send_photo/send voice upload over the per-type limit without downgrade: host only enforces the manifest 16 MiB cap, so a >5 MiB JPEG/PNG still goes as image; old Go runtime downgraded an over-limit image to document (whatsappapi.MaxBytesFor). Outbound media must respect per-type limits (image 5 MiB, document 16 MiB).
- Tests (coder, manager-verified paths): gofmt clean, go vet pass, go test ./... 186 packages pass 0 fail, nsh check pass, web/console-nsh/scripts/test.sh 278 files 0 failed. node --test lib/core/config-field-groups.test.mjs fails identically on origin/master (de7c37761) and HEAD (console.away_recap.quiet_minutes) — pre-existing, not a branch finding. No installs beyond pinned deps (nsh-extra built in isolation). Not checked: live WhatsApp, real relay tunnel, browser UI by hand (automated Chrome tests ran), same-name takeover executed live (code-path verified).

## factory · 2026-12-30 15:08
Fix round 2 built on `factory/FT398-builtin-channel-whatsapp-plugin-and-retire-go-runtime` (1 commit on `d987e3f9b`, head `aac2fc1a0`, pushed). The single P1 finding from the 2026-12-30 12:40 review is fixed at its root cause; the earlier plan stands with no replan. The P2 notes (relay-only server, send_photo per-type downgrade) were left out of scope.

1. Built-in identity is now explicit, not name-based: `Plugin.Builtin` is set only when `Store.Load` loads a canonical active built-in record unpacked from `builtinFS`; `withBuiltins` canonicalizes `r.Builtin` records and `Store.Root` prioritizes `r.Builtin`, so a persisted built-in index entry cannot divert its root via `Source`/`Linked`/`Subdir`.
2. The `strings.EqualFold(name, pluginName)` skip is removed from `builtinChannelClaim`. That check only applies to non-built-in plugins (`!r.Builtin`, local folders via new `Store.LoadDir`, install previews), so a pre-upgrade installed plugin named `channel-whatsapp` kept non-built-in by `withBuiltins`, or a same-named local folder, can no longer bypass the WhatsApp channel claim guard. Local folders stay `Builtin: false` and no longer inherit stored secrets belonging to a built-in (or different installed) plugin of the same name (`readStoredConfigForPlugin`).
3. New `Store.LoadBuiltin` loads only the genuine compiled-in built-in record (clear shadowed-plugin error if a non-built-in record occupies the name; respects disabled state). `morph whatsapp` binds via `pluginscmd.RunBuiltinChannel` (`Builtin: true`) and never resolves a cwd folder or installed record.
4. Legacy credential gating is strict: `whatsapplegacy.IsBuiltin` gates `Apply`, `FallbackKeys` and `LoadPlugin`, plus the managed-runtime legacy limit check, on `p.Builtin && p.Name == "channel-whatsapp" && channel id == "whatsapp"` — not name or channel id alone.

Decisions: if a pre-upgrade non-built-in `channel-whatsapp` record is present, `LoadBuiltin` fails with an actionable shadowed-plugin message (`morph plugins remove channel-whatsapp`) rather than silently sharing data/config dirs with the non-built-in record. No `web/console-nsh` or config schema files changed this round, so `nsh check`/`test.sh` were not re-run.

Installs: none.

Tests: manager re-ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` — exit 0, all packages ok. New/updated tests cover both finding paths: (a) same-named local folder (`./channel-whatsapp`, `./whatsapp`) ignored by `morph whatsapp`, rejected by `morph plugins channel`, denied legacy token and stored built-in secrets; (b) pre-upgrade installed non-built-in `channel-whatsapp` stripped of the claim on `Store.Load`, refused by `LoadBuiltin`/`whatsapplegacy.LoadPlugin`/`morph whatsapp`/managed/console resolution. Known pre-existing `config-field-groups.test.mjs` failure on base not chased.

Not checked: live WhatsApp Agent Platform traffic (offline tests only); Console not viewed in a browser.

Written outside worktree/TMPDIR: coder wrote only standard Go caches and Antigravity conversation logs under `~/.gemini/antigravity-cli/brain/...` (outside paths recorded during the run).

## factory · review · 2026-12-30 15:18
head: aac2fc1a0de3a0854584b16c0c6238b1137a52e5
verdict: pass
notes:
- [P2] cmd/mistermorph/pluginscmd/channel.go:180, internal/channelruntime/pluginchannel/runtime.go:1037: relay-only server (server.relay enabled, no listen address) still does not start the remote service on the plugin path; carried from the round-1 review at the same severity, not a regression from this fix round.
- [P2] internal/plugins/builtin/channel-whatsapp/channel.js:683-696: send_photo still uploads a JPEG/PNG over the 5 MiB per-type limit (up to the 16 MiB manifest cap) as an image instead of downgrading to document as the old Go runtime did; carried from the round-1 review at the same severity.
- [P3] docs/channels/whatsapp.md:53: documents `--serve-listen` but the registered flag is `--server-listen` (cmd/mistermorph/pluginscmd/channel.go:78), so following the doc errors on an unknown flag.
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:31: standalone node test fails identically on origin/master and this head (console.away_recap.quiet_minutes) — pre-existing base failure, no causal link to this diff.
- Round-1 P1 verified resolved: morph whatsapp binds via LoadBuiltin/RunBuiltinChannel to the genuine built-in only, same-named local folders are checked via LoadDir and denied stored built-in secrets, a pre-upgrade installed non-built-in channel-whatsapp loses the whatsapp claim and LoadBuiltin refuses it, and whatsapplegacy.IsBuiltin (Builtin + name channel-whatsapp + channel whatsapp) gates legacy token for Apply/FallbackKeys/LoadPlugin and the managed-runtime limit check. Tests cover both paths.
- Tests (coder, manager re-verified): gofmt clean, go vet pass, go test ./... 186 packages ok 0 fail (exit 0, GOTOOLCHAIN=auto go1.27.5); nsh check pass; settings-plugin-channels test file pass (full test.sh not run by reviewer due to TMPDIR path; round-2 build also did not re-run it as no console sources changed that round). No installs beyond pinned deps (isolated nsh-extra 0.10.1, TypeScript via nsh check). Not checked: live WhatsApp traffic, real relay tunnel, browser UI by hand.

## factory · 2026-12-30 21:11
Merged as 9e414e6caf34a4804ea035dea6834b9e6db6afc4 into master and pushed through de3aa9747. The owner requested no tag. No linked issues or pull requests to close. The feature branch was retained.
