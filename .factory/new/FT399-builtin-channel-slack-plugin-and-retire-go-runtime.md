# Replace native Go Slack runtime with built-in channel-slack JS plugin

## factory · 2026-12-30 09:40
Convert the native Go Slack Socket Mode channel (`internal/channelruntime/slack/` and `tools/slack/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-slack`, preserving backward compatibility for existing Slack configs, CLI invocations, Console settings, and contacts.

### 1. Built-in Plugin `internal/plugins/builtin/channel-slack`
Create `internal/plugins/builtin/channel-slack` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-slack"`, `"id": "com.mistermorph.channel-slack"`, `"title": "Slack"`.
  - `"channel"`:
    - `"id": "slack"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["slack:"]`
    - `"max_text_length": 3500`
    - `"max_file_bytes": 20971520`
    - `"stream_min_interval_ms": 1000`
    - `"group_trigger_default": "strict"`
    - `"capabilities": ["group", "stream", "edit", "delete", "reactions", "files", "approvals", "questions"]`
  - `"config"` fields:
    - `bot_token` (`secret`, `required: true`, `env: "MISTER_MORPH_SLACK_BOT_TOKEN"`, `xoxb-...`)
    - `app_token` (`secret`, `required: true`, `env: "MISTER_MORPH_SLACK_APP_TOKEN"`, `xapp-...`)
    - `group_trigger_mode` (`select`: `strict` / `smart` / `talkative`, default `"strict"`)
    - `allowed_team_ids` (`string`, comma/newline-separated workspace `T...` IDs; empty allows all)
    - `allowed_channel_ids` (`string`, comma/newline-separated channel `C...`/`G...`/`D...` IDs; empty allows all)
    - `owner_user_ids` (`string`, comma/newline-separated Slack user IDs `U...` or `T...:U...`)
    - `base_url` (`string`, optional override defaulting to `"https://slack.com/api"`)
- `channel.js` implementation over `host.openWebSocket`, `host.fetch`, `host.downloadToCache`, `host.uploadFile`, and `host.storage`:
  - **Socket Mode Connection (`run`)**: Authenticate bot identity via `auth.test` (recording `user_id`, `bot_id`, `team_id`, `user`, and reporting `host.setStatus({ state: "online", account: "@" + auth.user })`), call `POST /apps.connections.open` with `app_token` to obtain the dynamic `wss://` Socket Mode URL, open the WebSocket, immediately acknowledge every envelope having `envelope_id` (`ws.send({ envelope_id })`), and reconnect cleanly on `type === "disconnect"` frames.
  - **Threads, Allowlists & Mention Rules**: Encode channel/thread scopes into `chatId` (e.g. `"<team_id>:<channel_id>"` for DMs/top-level or `"<team_id>:<channel_id>/<thread_ts>"` for channel threads so thread replies stay isolated in-thread and preserve `slack:<team_id>:<channel_id>` / `slack:<team_id>:<user_id>` compatibility). Enforce `allowed_team_ids` and `allowed_channel_ids`, detect `<@BOT_ID>` mentions (`mentionedSelf`) and thread/parent self-replies (`repliedToSelf`), ignore group messages whose leading `<@U...>` mention targets another user, and resolve sender display names via cached `users.info`.
  - **Markdown to Slack `mrkdwn` & Streaming**: Format standard Markdown headings/bold/code/links cleanly for Slack `mrkdwn` in `sendText` (`chat.postMessage`) and `editText` (`chat.update`), implement `deleteMessage` (`chat.delete`), and implement `addReaction` (`reactions.add`, normalizing Unicode emoji or `:short_name:` to Slack reaction names).
  - **Block Kit Approvals & Questions**: Implement `sendApproval` / `updateApproval` and `sendQuestion` / `updateQuestion` using Slack `actions` blocks (`button` elements), routing Socket Mode `interactive` (`block_actions`) envelopes to `host.deliverApproval` and `host.deliverQuestion`.
  - **Inbound Media & v2 External File Uploads**: Map Slack `files` attachments to `MediaItem` (`image`, `voice`/`audio`, `file`) and download `url_private_download` / `url_private` with `Authorization: Bearer <bot_token>` via `host.downloadToCache`. Implement `sendFile` using Slack's v2 external upload flow (`files.getUploadURLExternal` -> `host.uploadFile` raw binary upload -> `files.completeUploadExternal` with `channel_id`, `thread_ts`, and `initial_comment`).
  - **Proactive Sends & Notifications**: Implement `sendProactive` supporting `slack:<team>:<channel_or_user>`, `slack:<channel_or_user>` (opening a DM channel via `conversations.open` when target is a `U...`/`W...` user ID), and `notifyTargets` returning configured `allowed_channel_ids` / `owner_user_ids`.

### 2. Unreserve Built-in IDs & Register Default Contact Protocols
- In `internal/plugins/channel.go`, remove `"slack"` from `reservedBuiltInChannelIDs` and `"slack"` from `reservedBuiltInProtocols`.
- Add `"slack"` (`protocols: ["slack"]`) to `defaultPluginChannels` and `defaultPluginProtocols` in `contacts/plugin_channels.go`.
- Update built-in plugin list tests (`internal/plugins/plugins_test.go`, `internal/plugins/channel_test.go`, `cmd/mistermorph/pluginscmd/channel_test.go`).

### 3. Backward Compatibility & Legacy Go Cleanup
- **Config, Managed Runtimes & Console UI**:
  - Fall back to legacy `slack.*` Viper keys (`slack.bot_token`, `slack.app_token`, `slack.allowed_team_ids`, `slack.allowed_channel_ids`, `slack.group_trigger_mode`, `slack.base_url`, plus `MISTER_MORPH_SLACK_BOT_TOKEN` / `MISTER_MORPH_SLACK_APP_TOKEN`) when `channel-slack` plugin config is unset.
  - Normalize `"slack"` -> `"plugin:slack"` in `cmd/mistermorph/consolecmd/managed_runtime.go`, and update `local_runtime.go`, `running_tasks.go` / tests, `tool_schemas.go`, `relay.go`, `console_settings.go`, and `web/console-nsh` (`ChannelsSection.tsx`, `RuntimePanel.tsx`, `store.ts`, `constants.ts`, `settings-search.js`, `config-field-groups.js`, and tests) so Slack uses `PluginConfigSection`.
  - Keep `morph slack` (`cmd/mistermorph/slackcmd`) as a thin compatibility wrapper running built-in `channel-slack` via `pluginchannel.Run` (+ optional `awarenessruntime`), and update `integration/channel_bots.go`.
  - In `internal/contactsruntime/sender.go` and `sender_file.go`, prefer `livesend` (`"slack"`) when the `slack` plugin runtime is active in-process, keeping the `internal/slackclient` HTTP fallback (resolving token from `channel-slack` plugin config or legacy `slack.bot_token`) so offline `morph run` `contacts_send` calls to `slack:` contacts still succeed.
- **Safe Package Deletion**:
  - Delete `internal/channelruntime/slack/` and `tools/slack/` (and Slack-only `channelopts` / prompt block files once unused). Keep `internal/slackclient` and `internal/bus/adapters/slack` where still imported by `internal/chatinfo` or offline `internal/contactsruntime`.

### 4. Tests & Documentation
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/slack.md`, and `web/vitepress/docs/guide/*`.
- Add offline mock Socket Mode WebSocket + Web API tests (`internal/channelruntime/pluginchannel/slack_plugin_test.go`) covering envelope ack & reconnect, thread replies, streaming `chat.update`, Block Kit `approvals` and `questions`, `reactions.add`, v2 external `uploadFile`, voice/file downloads, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.
