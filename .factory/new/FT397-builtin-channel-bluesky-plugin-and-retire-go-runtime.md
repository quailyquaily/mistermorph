# Replace native Go Bluesky runtime with built-in channel-bluesky JS plugin

## factory · 2026-12-30 09:40
Convert the native Go Bluesky channel (`internal/channelruntime/bluesky/` and `internal/blueskyapi/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-bluesky`, matching `channel-x` and `channel-discord` while preserving backward compatibility for existing Bluesky configs, CLI invocations, and contacts.

### 1. Built-in Plugin `internal/plugins/builtin/channel-bluesky`
Create `internal/plugins/builtin/channel-bluesky` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-bluesky"`, `"id": "com.mistermorph.channel-bluesky"`, `"title": "Bluesky"`.
  - `"channel"`:
    - `"id": "bluesky"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["bluesky:", "bluesky_user:"]`
    - `"max_text_length": 1000` (DM text limit; public posts split into grapheme/UTF-8 300-char posts inside `replyMention` and `createPost`)
    - `"max_file_bytes": 5242880`
    - `"capabilities": ["dm", "mentions", "posts"]`
  - `"config"` fields:
    - `identifier` (`string`, `required: true`, `env: "MISTER_MORPH_BLUESKY_IDENTIFIER"`, handle or DID)
    - `app_password` (`secret`, `required: true`, `env: "MISTER_MORPH_BLUESKY_APP_PASSWORD"`)
    - `service_url` (`string`, default `"https://bsky.social"`)
    - `owner_user_ids` (`string`, comma/newline-separated owner handles or DIDs; resolved to DIDs at startup so `isConfiguredOwnerSender` and `notifyTargets` work reliably)
    - `dm_enabled` (`boolean`, default `true`)
    - `dm_poll_interval_sec` (`number`, default `10`, min `5`)
    - `dm_allowed_user_ids` (`string`, comma/newline-separated handles or DIDs; empty allows all DMs)
    - `mentions_enabled` (`boolean`, default `true`)
    - `mentions_poll_interval_sec` (`number`, default `30`, min `10`)
    - `mentions_allowed_user_ids` (`string`)
    - `mentions_blocked_user_ids` (`string`)
    - `thread_context_depth` (`number`, default `6`, min `0`, max `20`)
    - `max_reply_posts` (`number`, default `3`, min `1`, max `10`)
    - `posts_enabled` (`boolean`, default `true`)
- `channel.js` implementation over `host.fetch` and `host.storage`:
  - **ATProto Session Management**: Authenticate via `com.atproto.server.createSession`, persist `{ did, handle, accessJwt, refreshJwt, serviceEndpoint }` in `host.storage`, automatically refresh expired access tokens via `com.atproto.server.refreshSession` (falling back to `createSession` when refresh expires; reporting `state: "reauth_needed"` on invalid credentials and `state: "online", account: "@" + handle` when connected). Resolve configured owner/allowlist/blocklist handles to DIDs via `com.atproto.identity.resolveHandle`.
  - **Direct Messages (`chat.bsky.convo.*`)**: Route DM XRPC calls with `atproto-proxy: did:web:api.bsky.chat#bsky_chat`, poll `chat.bsky.convo.listConvos` / `getLog` or `getMessages` tracking cursor/seen IDs in `host.storage` with a 24-hour replay window on first run, mark read via `updateRead`, deliver `mode: "chat", chatType: "dm"` events (`senderId: senderDid`, `senderUsername: senderHandle`), and send DM replies via `chat.bsky.convo.sendMessage`.
  - **Public Mentions & Posts (`app.bsky.*`)**: Poll `app.bsky.notification.listNotifications` (`reasons: ["mention", "reply", "quote"]`) with cursor persistence and 24-hour startup window, fetch ancestor thread context up to `thread_context_depth` via `app.bsky.feed.getPostThread`, deliver `mode: "mention"` events, and implement `replyMention` + `createPost` via `com.atproto.repo.createRecord` (`app.bsky.feed.post`) with UTF-8 byte-offset rich-text facets (URLs and `@handle` mentions) and thread chaining (`reply.root` / `reply.parent`) up to `max_reply_posts`.
  - **Proactive DMs & Notifications**: Implement `sendProactive` (opening/finding conversation via `chat.bsky.convo.getConvoForMembers` for `bluesky:<did_or_handle>` / `bluesky_user:<did_or_handle>`) and `notifyTargets` returning configured owner DIDs.

### 2. Unreserve Built-in IDs & Register Default Contact Protocols
- In `internal/plugins/channel.go`, remove `"bluesky"` from `reservedBuiltInChannelIDs` and `"bluesky"` / `"bluesky_user"` from `reservedBuiltInProtocols`.
- Add `"bluesky"` (`protocols: ["bluesky", "bluesky_user"]`) to `defaultPluginChannels` and `defaultPluginProtocols` in `contacts/plugin_channels.go`.
- Update built-in plugin list tests (`internal/plugins/plugins_test.go`, `internal/plugins/channel_test.go`, `cmd/mistermorph/pluginscmd/channel_test.go`).

### 3. Backward Compatibility & Legacy Go Cleanup
- **Config, Managed Runtimes & Console UI**:
  - Fall back to legacy `bluesky.*` Viper keys (`bluesky.service_url`, `bluesky.identifier`, `bluesky.app_password`, `bluesky.owners`, `bluesky.dm.*`, `bluesky.mentions.*`) when `channel-bluesky` plugin config is unset.
  - Normalize `"bluesky"` -> `"plugin:bluesky"` in `cmd/mistermorph/consolecmd/managed_runtime.go`, and update `local_runtime.go`, `console_settings.go`, and `web/console-nsh` (`ChannelsSection.tsx`, `RuntimePanel.tsx`, `store.ts`, `constants.ts`, `settings-search.js`, `config-field-groups.js`, and tests) so Bluesky uses `PluginConfigSection` like Discord and X.
  - Keep `morph bluesky` (`cmd/mistermorph/blueskycmd`) as a thin compatibility wrapper running built-in `channel-bluesky` via `pluginchannel.Run` (+ optional `awarenessruntime`), and update `contacts` / `internal/contactsruntime` / `integration/channel_bots.go` consistently with `channel-x`.
- **Safe Package Deletion**:
  - Delete `internal/channelruntime/bluesky/` and `internal/blueskyapi/` (plus Bluesky-only `channelopts` / prompt block files).
  - Verify whether `internal/channelruntime/socialpost/` has zero remaining importers; if unused, delete `internal/channelruntime/socialpost/` as well.
  - **Do NOT delete `internal/channelruntime/accountdm/`, `cmd/mistermorph/accountdmcmd/`, `internal/bus/adapters/accountdm/`, or `tools/accountdm/`** (still imported by `whatsapp`/`wechat` and `pluginchannel`).

### 4. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/bluesky.md`, and `web/vitepress/docs/guide/*`.
- Add offline `httptest.NewServer` integration tests (`internal/channelruntime/pluginchannel/bluesky_plugin_test.go`) covering ATProto login + token refresh, DM polling & reply, mention thread context & `replyMention`, `createPost`, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.
