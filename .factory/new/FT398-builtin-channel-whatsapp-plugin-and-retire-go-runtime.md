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
