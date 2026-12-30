# Replace native Go Telegram runtime with built-in channel-telegram JS plugin

## factory · 2026-12-30 00:22
Depends on `FT390` being merged into `master` first (`pluginchannel` support for voice/audio transcription, `photos`/`voice` outbound media modes, `questions` interactive buttons, and `senderUsername` contact resolution).

Convert the native Go Telegram channel (`internal/channelruntime/telegram/` and `tools/telegram/`) into a compiled-in `moejs` JavaScript channel plugin at `internal/plugins/builtin/channel-telegram`, following the architecture established by `channel-discord` and `channel-x` while preserving seamless backward compatibility for existing Telegram users, configs, CLI invocations, and contacts.

### Explicit Scope Exclusion Confirmed by Owner
- **Drop `/pair @Agent` on Telegram**: Do **not** migrate `internal/channelruntime/telegram/agent_pair.go` or `/pair` command handling to `channel-telegram` (Telegram Bot API forbids bot-to-bot messages and cross-agent communication is handled by `agentlink` / `agent_send`). Keep `internal/agentpair` itself intact because `internal/channelruntime/slack` and `internal/channelruntime/mixin` still import it.

### 1. Built-in Plugin `internal/plugins/builtin/channel-telegram`
Create `internal/plugins/builtin/channel-telegram` with `.morph-plugin/plugin.json`, `channel.js`, `icon.svg`, `logo.png`, and `README.md`:
- Manifest (`.morph-plugin/plugin.json`):
  - `"name": "channel-telegram"`, `"id": "com.mistermorph.channel-telegram"`, `"title": "Telegram"`.
  - `"channel"`:
    - `"id": "telegram"`
    - `"icon": "icon.svg"`
    - `"entry": "channel.js"`
    - `"contact_prefixes": ["tg:"]`
    - `"max_text_length": 4000`
    - `"max_file_bytes": 20971520`
    - `"stream_min_interval_ms": 900`
    - `"group_trigger_default": "strict"`
    - `"capabilities": ["stream", "edit", "delete", "typing", "reactions", "files", "photos", "voice", "approvals", "questions"]`
  - `"config"` fields:
    - `bot_token` (`secret`, `required: true`, `env: "MISTER_MORPH_TELEGRAM_BOT_TOKEN"`)
    - `group_trigger_mode` (`select`: `strict` / `smart` / `talkative`, default `"strict"`)
    - `allowed_chat_ids` (`string`, comma/newline-separated chat IDs; empty allows all chats)
    - `owner_user_ids` (`string`, comma/newline-separated numeric Telegram user IDs treated as owner in DMs)
    - `poll_timeout_seconds` (`number`, default `30`, min `1`, max `60`)
    - `base_url` (`string`, optional override defaulting to `"https://api.telegram.org"`)
- `channel.js` implementation over `host.fetch`, `host.downloadToCache`, `host.uploadMultipart`, and `host.storage`:
  - **Startup & Long-Polling (`run`)**: Call `getMe` to learn bot `id` and `@username`, report `host.setStatus({ state: "online", account: "@" + me.username })`, register bot commands via `setMyCommands` (best-effort), and poll `getUpdates` (`allowed_updates: ["message", "callback_query"]`) persisting `next_update_id` in `host.storage` (recovering cleanly from HTTP 429 `retry_after` and transient network errors).
  - **Forum Topics & Chat IDs**: Encode supergroup forum topic threads (`message.is_topic_message && message.message_thread_id`) into `chatId` as `"<chat_id>/<message_thread_id>"` (and plain `"<chat_id>"` otherwise), parsing `chat_id` + optional `message_thread_id` across `sendText`, `editText`, `deleteMessage`, `sendTyping`, `sendFile`, `sendApproval`, `sendQuestion`, and `addReaction` so forum topics isolate conversation history and route replies to the right thread. Enforce `allowed_chat_ids` against the base numeric `chat_id`.
  - **Mentions, Replies & Quoted Context**: Strip `@<bot_username>` suffix from slash commands (`/models@MyBot` -> `/models`), detect `mentionedSelf` (`@username` entity or `text_mention` matching bot `id`) and `repliedToSelf` (`reply_to_message.from.id === me.id`, ignoring implicit forum topic root headers when `reply_to_message.message_id === message_thread_id` and `reply_to_message.forum_topic_created` is set). Include non-empty `reply_to_message` text/caption in `threadContext` (and if the user sent a bare reply with empty text and no media, populate `text` with `"Please read the quoted message, and proceed according to the previous context, or your understanding, in the same language."`).
  - **Inbound Media (`media` + `fetchMedia`)**: Map `photo` (largest `PhotoSize` within `max_file_bytes`) -> `kind: "image"`, static `sticker` (`!is_animated && !is_video`, `.webp`) -> `kind: "image"` (including sticker emoji note), `voice` -> `kind: "voice"` (`voice.ogg`, `audio/ogg`), `audio` -> `kind: "audio"`, and `document` -> `kind: "image"` (for image MIME/extensions) or `kind: "file"`. Mark animated/video stickers or other unreadable service payloads without text as `unsupported: true` only when nothing readable is present (ignore service join/pin/topic-status events). Resolve `getFile` inside `fetchMedia` and stream into `host.downloadToCache`.
  - **Formatting & Outbound Calls**: Convert Markdown output to Telegram-safe HTML (`<b>`, `<i>`, `<code>`, `<pre>`, `<a href="...">`, `<blockquote>`) with automatic plain-text fallback when Telegram returns HTTP 400 entity parse errors on `sendMessage` or `editMessageText`; treat `"message is not modified"` on `editMessageText` as a no-op success.
  - **Outbound Media (`sendFile`)**: Route `req.as === "photo"` to `sendPhoto`, `req.as === "voice"` to `sendVoice`, and default `"file"` to `sendDocument` via `host.uploadMultipart` (including `message_thread_id` and `caption`).
  - **Reactions (`addReaction`)**: Validate/normalize against Telegram's standard `ReactionTypeEmoji` allowlist and call `setMessageReaction`.
  - **Interactive Approvals & Questions**: Implement `sendApproval` / `updateApproval` (`ap:<approvalId>:1` / `ap:<approvalId>:0`) and `sendQuestion` / `updateQuestion` (`aq:<questionId>:<index>`) using Telegram `inline_keyboard`, handling `callback_query` presses via `host.deliverApproval` and `host.deliverQuestion` and always calling `answerCallbackQuery` (with `"This question is closed."` when `deliverQuestion` returns `{ answered: false }`).
  - **Proactive Delivery & Contacts (`sendProactive`, `notifyTargets`)**: Remember observed `@username -> private chat_id` mappings in `host.storage` when private DMs arrive so `sendProactive` supports `tg:<chat_id>`, `tg:<chat_id>/<thread_id>`, and `tg:@<username>`; return `allowed_chat_ids` / `owner_user_ids` from `notifyTargets` when configured.

### 2. Unreserve Built-in Telegram Channel ID & Prefix Safely
- In `internal/plugins/channel.go`, remove `"telegram"` from `reservedBuiltInChannelIDs` and `"tg"` from `reservedBuiltInProtocols` (matching `"discord"` and `"x"` in commit `81394ca3b`).
- Verify and test that external/user-installed plugins still cannot hijack `"telegram"` or `"tg:"` because built-in `channel-telegram` is always present and `Store` / `List` rejects duplicate channel IDs, plugin IDs, and colliding `contact_prefixes`.
- Add `"telegram"` / `"tg"` to `defaultPluginChannels` and `defaultPluginProtocols` in `contacts/plugin_channels.go`, and update built-in plugin list assertions in `internal/plugins/plugins_test.go`, `internal/plugins/channel_test.go`, and `cmd/mistermorph/pluginscmd/channel_test.go`.

### 3. Seamless Backward Compatibility (Config, CLI, Console, Contacts, Integration)
- **Legacy `telegram.*` Config Fallback**:
  - Provide a clean helper so when `channel-telegram`'s plugin config in `agent.db` has not yet configured `bot_token` (or `allowed_chat_ids`, `group_trigger_mode`, `poll_timeout_seconds`, `base_url`), runtime config resolution falls back to legacy Viper keys `telegram.bot_token` (and `MISTER_MORPH_TELEGRAM_BOT_TOKEN` / `TELEGRAM_BOT_TOKEN`), `telegram.allowed_chat_ids`, `telegram.group_trigger_mode`, `telegram.poll_timeout`, and `telegram.base_url`. Existing deployments upgrade without losing bot connectivity.
- **Managed Runtimes & Console Settings UI**:
  - In `cmd/mistermorph/consolecmd/managed_runtime.go`, normalize `"telegram"` -> `"plugin:telegram"` in `normalizeManagedRuntimeKinds` (just like `"discord"` and `"x"`), removing the legacy `managedRuntimeTelegram` branch while applying the legacy `telegram.*` config fallback when building `"plugin:telegram"`.
  - Update `cmd/mistermorph/consolecmd/local_runtime.go`, `running_tasks.go` / tests, `tool_schemas.go`, `relay.go`, and `console_settings.go` + `web/console-nsh` (`ChannelsSection.tsx`, `RuntimePanel.tsx`, `store.ts`, `constants.ts`, `settings-search.js`, `config-field-groups.js`, and `web/console-nsh/tests/*`) so Telegram is configured through the built-in plugin channel settings UI (`PluginConfigSection`, matching Discord and X) instead of a duplicate hardcoded native drawer.
- **CLI (`morph telegram` + `morph plugins channel telegram`) & `integration`**:
  - Keep `morph telegram` (`cmd/mistermorph/telegramcmd`) working as a thin compatibility command (~80-100 lines) that loads built-in `channel-telegram`, maps `--telegram-*` CLI flags and `telegram.*` Viper values onto `pluginchannel.RunOptions` (+ optional `awarenessruntime`), and delegates to `pluginchannel.Run` — while `morph plugins channel telegram` also works directly.
  - Check `integration/channel_bots.go`: either delegate `NewTelegramBot` cleanly to `pluginchannel` using built-in `channel-telegram` or update `integration` consistently with `81394ca3b` (check all callers in `integration/`, `demo/`, and tests so everything compiles and passes).
- **Contacts, Proactive `contacts_send`, and Shared Packages**:
  - In `internal/contactsruntime/sender.go` and `sender_file.go`: when sending to `contacts.ChannelTelegram`, prefer `livesend` (`livesend.Send` / `livesend.SendFile` to `"telegram"`) whenever the `telegram` plugin runtime is active in-process, and keep the HTTP Bot API fallback (resolving token from `channel-telegram` plugin config or legacy `telegram.bot_token`) so one-shot `morph run` `contacts_send` calls to `tg:` contacts continue working offline!
  - **Do NOT delete shared packages still imported outside `internal/channelruntime/telegram`**:
    - Keep `internal/telegramutil` (used by `imagehistory`, `lark`, `line`, `slack`, `file_cache_test.go`).
    - Keep `internal/telegramapi` and `internal/bus/adapters/telegram` if still used by `internal/chatinfo/fetcher.go` and `internal/contactsruntime` offline fallback (updating `chatinfo.FetcherOptionsFromReader` to also fall back to `channel-telegram` plugin token if `telegram.bot_token` is unset).
  - Delete `internal/channelruntime/telegram/` and `tools/telegram/` (and remove `internal/channelopts/telegram.go` once any helper like `ParseTelegramAllowedChatIDs` is no longer needed, plus `internal/promptprofile/prompts/block_telegram.md` if unused). Check if `github.com/nickalie/go-webpbin` in `go.mod` has no remaining imports and tidy `go.mod` / `go.sum` if unused.

### 4. Documentation & Verification
- Update `AGENTS.md`, `assets/config/config.example.yaml`, `docs/channels/telegram.md` (if present) / `docs/plugins.md` / `docs/modes.md` / `web/vitepress/docs/guide/*` to reflect `channel-telegram` as a built-in channel plugin alongside `channel-discord` and `channel-x`.
- Add comprehensive offline mock-Telegram HTTP API tests (`internal/channelruntime/pluginchannel/telegram_plugin_test.go`) testing `getUpdates` polling, Forum Topic `chatId/threadId` routing, Markdown-to-HTML fallback, streaming edits, `send_photo` / `send_voice` / `send_file`, inline keyboard `approvals` and `questions` (`callback_query`), voice note transcription, and proactive `contacts_send`.
- Run `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`, plus `nsh check` and `web/console-nsh/scripts/test.sh` in `web/console-nsh`.

## factory · 2026-12-30 00:49
Update on `internal/agentpair`: `FT392` removes `/pair` and deletes `internal/agentpair` across `telegram`, `slack`, and `mixin`. Once `FT392` is merged into `master`, `internal/agentpair` will already be gone; do not preserve or restore it when building `FT391`.

## factory · 2026-12-30 09:20
Moved from `backlog/` to `new/`: `FT390` and `FT392`–`FT396` are now merged into `master` (`v0.3.226`).
