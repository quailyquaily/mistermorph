---
branch: factory/FT391-builtin-channel-telegram-plugin-and-retire-go-runtime
round: 3
---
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

## factory · plan · 2026-12-30 09:35

### Behaviour
1. New built-in JS channel plugin `internal/plugins/builtin/channel-telegram` (manifest, channel.js, icon.svg, logo.png, README.md, schema example update if schema changes) serves channel id `telegram`, contact prefix `tg:`, exactly as specified in the request (config fields, capabilities, limits). It is the ONLY telegram runtime after this item.
2. Startup: getMe -> setStatus online with @username, best-effort setMyCommands, long-poll getUpdates (message+callback_query, timeout from poll_timeout_seconds default 30 clamped 1..60), persist next_update_id in host.storage, recover from 429 retry_after / transient errors without losing the cursor or busy-looping.
3. Inbound: forum topics encode chatId "<chat>/<thread>"; allowed_chat_ids enforced on base chat id; @bot suffix stripped from commands; mentionedSelf/repliedToSelf per request (incl. forum-topic-root suppression); reply quoting into threadContext and the bare-reply placeholder sentence; media mapping photo/sticker(still+emoji)/voice/audio/document per request, unreadable/no-text payloads unsupported only when nothing readable, service events ignored; fetchMedia resolves getFile -> host.downloadToCache; sender fields include senderId/senderName/senderUsername (lowercase, no @) so FT390 contact resolution works; remember @username->private chat_id in storage on private DMs.
4. Outbound: Markdown->Telegram HTML with plain-text fallback on 400 entity errors, "message is not modified" = success; sendText/editText/deleteMessage/sendTyping/sendFile(photo|voice|file)/sendApproval/updateApproval/sendQuestion/updateQuestion/addReaction (allowlisted emojis) all parse chat[/thread]; callbacks answerCallbackQuery always, deliverApproval/deliverQuestion, closed-question notice when answered:false.
5. Empty/error/first-run: missing bot_token -> plugin reports a clear not-configured/offline status and `morph telegram` fails actionably, never panics or polls; empty allowed lists allow all; transient API errors back off and resume; first run starts at update 0 / current offset without replaying ancient backlog beyond Telegram retention.
6. Backward compat (see Decisions): legacy telegram.* config + env fallback when plugin config unset; `morph telegram` still works (thin delegating command); `morph plugins channel telegram` works; managed runtime normalizes telegram -> plugin:telegram; console configures Telegram via PluginConfigSection only; one-shot contacts_send to tg: works in-process via livesend when plugin active, else HTTP Bot API fallback; integration.NewTelegramBot compiles for all callers.
7. `/pair` is NOT migrated. FT392 already removed internal/agentpair from master; do not restore it (latest factory note overrides the request's older keep-agentpair line).

### Design
- pluginchannel (moejs host) owns lifecycle, streaming, approvals/questions delivery, contacts observation. channel.js owns all Telegram Bot API shapes, HTML conversion/fallback, topic encoding, reaction allowlist, update cursor. Go side owns: channel registration/unreserving, legacy config fallback helper, managed-runtime normalization, CLI thin command, contacts sender routing, deletion of native runtime.
- Invariants: (a) built-in telegram always present after unreserving, so external plugins still cannot hijack id/prefix (duplicate rejection in Store/List is the guard; test it). (b) Forum thread isolation: every outbound path parses "<chat>/<thread>" identically; plain chats unchanged. (c) At-least-once polling with persisted cursor: never advance cursor past an unhandled update; dedupe/skip failures must not skip messages. (d) HTML failure never loses a message: retry once as plain text. (e) No native telegram code path remains reachable: deleting internal/channelruntime/telegram + tools/telegram must leave go build ./... green; shared pkgs telegramutil/telegramapi/bus telegram adapter/chatinfo stay only if still referenced outside deleted code (verify by grep+build, not by assumption).
- Reuse channel-discord/channel-x patterns (81394ca3b) and FT390 pluginchannel host APIs (photos/voice/attachments, questions, senderUsername) rather than inventing new host surface. Prefer host.fetch/downloadToCache/uploadMultipart/storage only.

### Scope
IN: builtin plugin files; unreserve telegram/tg + default plugin channels/protocols (locate actual names on master; request's file paths may have drifted); legacy config fallback; managed_runtime, local_runtime, running_tasks, tool_schemas, relay, console_settings + nsh UI/tests; telegramcmd thin command; integration/channel_bots delegation; contacts senders + chatinfo token fallback; delete native telegram runtime/tools (and channelopts/telegram.go, prompt block, go-webpbin if orphaned) after grep proves unused; docs (AGENTS.md, config.example.yaml, docs/channels/telegram.md if present, docs/plugins.md, docs/modes.md, vitepress guide); offline mock-API tests telegram_plugin_test.go.
OUT: /pair migration; any new pluginchannel host capability; changing slack/mixin/lark/line; deleting shared packages still used elsewhere.

### Decisions
- Legacy fallback precedence: plugin config value > legacy telegram.* config > env (MISTER_MORPH_TELEGRAM_BOT_TOKEN, then TELEGRAM_BOT_TOKEN). Applied in one Go helper used by managed runtime, CLI, contacts fallback, chatinfo — no scattered lookups. Empty plugin value means unset.
- group_trigger_default "strict" in manifest; group_trigger_mode config select strict/smart/talkative.
- Cursor: persist next_update_id after handling each batch; on restart resume from stored offset.
- Tests offline only: mock Telegram HTTP API; no real bot/network.
- If a request-named file/symbol no longer exists on master (drift since writing), take the equivalent current location and note it in the report; do not resurrect deleted structures (agentpair precedent).

### Checking
- gofmt clean, go vet ./..., go test ./... (factory test command).
- New/updated tests: plugin polling+cursor, forum routing, command @strip, mention/reply detection, media mapping+fetchMedia, HTML fallback, edit no-op, photo/voice/file sends, approvals/questions callbacks, proactive tg:/tg:@username, unreserve+collision rejection, legacy config fallback, managed-runtime normalization, contacts fallback, CLI delegation.
- Console: if nsh sources change, `nsh check` in web/console-nsh and web/console-nsh/scripts/test.sh (required; do not run whole-suite nsh test serially).
- Hand-check (cannot do live): real Telegram bot DM/group/forum/voice/photo flows — record as not checked in report.

## factory · 2026-12-30 10:36
Built on `factory/FT391-builtin-channel-telegram-plugin-and-retire-go-runtime` (4 commits, head `e9a06e1b3`, pushed). Telegram now runs as the built-in `channel-telegram` JS plugin (`internal/plugins/builtin/channel-telegram/`); the native Go runtime (`internal/channelruntime/telegram/`, `tools/telegram/`, 54 files) is deleted; `go mod tidy` dropped go-webpbin/go-binwrapper. `/pair` was not migrated and `internal/agentpair` was not restored (FT392 already removed it).

Behaviour changes a migrating user will see: group trigger default is now the plugin's `strict` when `telegram.group_trigger_mode` was never set (the two viper defaults that hid "unset" were removed); conversation keys are `telegram:<chat>` (were `tg:<chat>`), so existing chats start with empty history and `/id` prints the new key, while contacts keep `tg:` ids; `integration.TelegramHooks` still compiles but is never called (a warning is logged); the Console settings API has no `telegram` part any more (old clients' key is ignored, `telegram.*` config keys left untouched).

Decisions: legacy fallback token order is plugin saved value, then `telegram.bot_token`, then `MISTER_MORPH_TELEGRAM_BOT_TOKEN`, then `TELEGRAM_BOT_TOKEN` (new package `internal/telegramlegacy`). The plugin manifest env is `TELEGRAM_BOT_TOKEN` because the plugin contract refuses `MISTER_MORPH_*` names; the old variable still works through the legacy helper. Legacy run keys (`task_timeout`, `max_concurrency`, `record_untriggered`, addressing thresholds, `serve_listen`) still apply but are no longer editable in the Console. Hijack protection is general: an installed plugin naming any built-in channel id/prefix loses its channel unless installed under the built-in's own name. `RunOptions.JobTriggers` was added to the plugin channel runtime so message-trigger jobs keep firing (a chat outside `allowed_chat_ids` no longer fires them, the plugin drops it first). `host.fetch` now honours `timeoutMs` beyond the HTTP client timeout (long-poll fix). `HTTPHandlerOptions.ConfigFallback` was added so the Console does not report the token missing for legacy-configured bots. A failing update is retried five times then skipped; outbound sends are not limited by `allowed_chat_ids`; heartbeat targets are the owners, else the allowed chats. Shared packages kept: `internal/bus/adapters/telegram` stays as the contacts sender's Bot API fallback. Unused `settings_console_telegram_*` i18n keys and the static "Telegram tools" rows of `morph tools` were left as is.

Installs: none.

Tests: factory Go gate passes on the final tree — gofmt clean, `go vet ./...` clean, `go test ./...` all packages ok (manager re-ran full suite after the coder returned: exit 0). `nsh check` in web/console-nsh: no type errors. `web/console-nsh/scripts/test.sh`: 278 files, 0 failed. One unrelated-looking failure outside that script: `node --test lib/core/config-field-groups.test.mjs` has 1 of 4 failing on `console.away_recap.quiet_minutes`; the diff does not touch that field and base could not be run standalone to confirm.

Not checked: anything against the live Telegram service (real polling, 409 conflicts, HTML parse errors, flood waits, file limits, forum topics, inline buttons) — covered only by the offline mock Bot API. Console not viewed in a browser; desktop/Android/iOS builds not run.

## factory · review · 2026-12-30 10:49
head: e9a06e1b36efda5c60354070af4b488bc925550b
verdict: fix
fix:
- [P1] internal/plugins/builtin/channel-telegram/channel.js:812-815: after 5 failed handling attempts the plugin persists saveOffset(failedId + 1), so a queue-full or routing failure lasting >~15s permanently skips undelivered messages (offline sim: cursor 10→11→12, then message 11 handled). Invariant that must hold: the persisted cursor never advances past an unhandled update — retry/backoff instead of giving up, or dead-letter without losing the message.
- [P1] cmd/mistermorph/telegramcmd/command.go:63, cmd/mistermorph/pluginscmd/channel.go:302-319: `morph telegram` resolves the fixed plugin name through the generic directory resolver, so a valid ./channel-telegram/ in the current directory loads local code ahead of the built-in and can take the Telegram config/token, bypassing Store.Load's built-in conflict check. The compat command must load the trusted built-in plugin record, never cwd-selected code.
- [P1] internal/telegramlegacy/config.go:165-166: with Viper AutomaticEnv on (cmd/mistermorph/root.go:251-253, cmd/mistermorph/consolecmd/runtime_config.go:145-147), GetString("telegram.bot_token") already returns MISTER_MORPH_TELEGRAM_BOT_TOKEN, so a config-file token loses to the env var and the documented precedence (plugin > legacy config > env) breaks. TestBotTokenOrder uses v.Set() and masks this. Make the precedence hold under AutomaticEnv.
- [P1] internal/contactsruntime/sender.go:295, internal/entryutil/refid/refid.go:65, internal/bus/conversation_key.go:55: contacts_send with the new forum format tg:-100123/77 fails before reaching the plugin — upstream parsing only recognises `_`-separated thread ids. The new test at sender_bus_test.go:740 feeds the old format and only checks conversion. Both livesend and the HTTP fallback must accept the new chat/thread format and preserve the thread id.
- [P1] internal/channelruntime/pluginchannel/runtime.go:624, contacts/sender.go:138-145: on a first private DM the generic contact observer stores only the numeric id (no TGUsername; groups get no TGGroupChatIDs), so a later contacts_send to tg:@ann via contacts/service.go:624-649 finds nobody and the plugin's stored username map is never reached. The old runtime populated these fields; the observer path must too.
- [P1] internal/contactsruntime/sender.go:303-304, internal/plugins/builtin/channel-telegram/channel.js:894-896: contacts_send allows workspace files, but on the plugin path the raw path goes to uploadMultipart and host.go:2223 (pluginjs) rejects files outside the file cache via filecache.ResolveFile — workspace file sends that worked over the old HTTP path now fail. Preserve the capability without loosening the host file-access restriction (stage validated workspace files into cache, or equivalent).
notes:
- [P2] internal/plugins/builtin/channel-telegram/channel.js:670-680: a callback_query without message skips the allowlist check and delivers with an empty chatId (host runtime.go:952,965 accepts it). Reject un-sourced callbacks while still answering the callback query.
- [P2] internal/plugins/builtin/channel-telegram/channel.js:889: file captions over Telegram's 1024 UTF-16-unit limit are silently truncated; the old sender_file.go:65-77 sent the remainder as a follow-up. Send the rest or fail loudly.
- [P2] internal/plugins/builtin/channel-telegram/channel.js:374-382: fence detection doesn't match whole lines, so a single-line triple-backtick span can open a multi-line block and empty the body — the HTML parse-error fallback can't recover text already lost in conversion.
- [P2] internal/plugins/builtin.go:83-88,136-143: a pre-existing external plugin named channel-telegram blocks the built-in from the list (same-name exemption) on upgrade; new-install path is protected but the legacy-index path is not. Tests cover other names claiming telegram/tg/discord, not a same-name legacy record.
- [P2] integration/channel_bots.go:230-237: TelegramHooks still compiles but all three callbacks are dead (deprecation comment + warning logged). Embedders relying on them silently lose message/error recording.
- [P3] cmd/mistermorph/consolecmd/console_settings.go:443-447: an old client posting a `telegram` settings part can get success while the change is ignored (existing config is safely preserved, but the client may believe the token/allowlist updated).
- [P3] demo/embed-go/go.mod:51, demo/embed-console/go.mod:51: both demo modules still require go-webpbin/go-binwrapper; `go mod tidy -diff` confirms they can be dropped.

Tests at `e9a06e1b3`: factory gate (`gofmt` clean, `go vet ./...`, `go test ./...`) passes — 184 packages ok, 21 without tests. `nsh check` clean; `web/console-nsh/scripts/test.sh` 278 files, 0 failed. `node --test lib/core/config-field-groups.test.mjs` fails 1/4 (`console.away_recap.quiet_minutes`) identically on origin/master — pre-existing base failure, not this branch (notes only). No `never` paths touched; native runtime/tools fully deleted; agentpair not restored. Not checked: live Telegram service, browser console.

## factory · 2026-12-30 13:32
Fix round 2 built on `factory/FT391-builtin-channel-telegram-plugin-and-retire-go-runtime` (5 commits on `e9a06e1b3`, head `5fdf83f1d`, pushed). All six P1 findings from the 2026-12-30 10:49 review are addressed; the earlier plan stands with no replan.

1. Polling cursor reworked in `channel.js`: the give-up-after-5 path is gone. Unhandled updates are parked in plugin storage (tied to the token fingerprint) and retried with backoff (1s doubling to 60s), including after a restart; later updates of the same chat wait behind the parked one, other chats keep flowing; cursor advances past an update only once handled or durably saved (save before cursor); above 200 parked updates the cursor is held at the first that does not fit and handled updates beyond it are not run twice. A parked update failing for 24h is dropped and logged, matching Telegram's own retention.
2. `morph telegram` now forces `ChannelRun.Builtin` via new `Store.LoadBuiltin`, never folder lookup; root fix in the resolver: a bare name resolves to installed/built-in before a cwd folder (explicit `./x` still loads a folder).
3. Token precedence holds under Viper AutomaticEnv: `telegramlegacy.configToken` reads the config's own `telegram` section when the reader answer equals the env var, so plugin > legacy config > env; new test uses a real AutomaticEnv reader.
4. Forum format `tg:<chat>/<thread>` accepted by `refid.ParseTelegramChatIDHint` and `bus.ParseTelegramConversationKey` alongside the old `_` format; tests feed the new format through planner, livesend, bus fallback, HTTP file fallback, and the real plugin end to end.
5. `ObservePluginChannelSender` records `TGUsername`/`TGUserID`/`TGPrivateChatID`/`TGGroupChatIDs` for Telegram (other plugin channels untouched); `InboundSender` gained `ChatID`/`ChatType`.
6. Workspace files: `pluginLiveSender.SendFile` stages files outside the file cache into `<cache>/<channel>/outbound/send-*/` and removes them after; host `ResolveFile` restriction unchanged — plugin itself still cannot upload outside the cache (test confirms). This shared live-sender staging applies to all plugin channels.

Decisions: 24h parked-update expiry (above); strict `LoadBuiltin` refuses a non-built-in record under the built-in name (defensive; Install already refuses). Token edge case: if code ever `v.Set`s another `telegram.*` key while env equals the reader answer, the config-section read misses and env wins — nothing in repo does this today (untested). Single-recipient contacts_send with a chat_id the contact is not in is still not refused at planning time (existing behaviour, unchanged).

Installs: none unpinned. Go toolchain/modules fetched into throwaway HOME caches only.

Tests: manager re-ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` — exit 0, all packages ok. Mutation checks by coder: removing observer chat info and bypassing file staging each fail `TestTelegramPluginEndToEnd`. `web/console-nsh` untouched this round, so nsh check/test.sh not re-run (round 1 passed them). Known pre-existing `config-field-groups.test.mjs` failure on base not chased.

Not checked: live Telegram Bot API (mock only); 24h expiry branch has no test (no clock seam); console not viewed in browser.

Written outside worktree/TMPDIR: coder memory files under `~/.claude/projects/.../memory/ft391-builtin-channel-telegram.md` and `MEMORY.md`; harness background-task output under `/tmp/claude-995/...` (not written by coder). Stopped prior FT399 build left uncommitted changes in its worktree — untouched this run.

## factory · review · 2026-12-30 13:39
head: 5fdf83f1d31f215f7c83c1f0c5266c3905109361
verdict: fix
fix:
- [P1] internal/plugins/builtin/channel-telegram/channel.js:774-778: kept updates older than PARK_MAX_AGE_MS (24h) are dropped outright, including updates that were never attempted because an earlier update of the same chat kept failing. The getUpdates offset has already moved past them (save-before-offset at 835-841), so Telegram can no longer redeliver them; verified with a mock clock (restart at 23h delivers 11/12/13, at 25h only 13). Invariant that must hold: the persisted cursor never advances past an unhandled update and a kept update is never discarded unhandled merely for age — keep retrying with backoff however long the trouble lasts, or dead-letter it somewhere recoverable without losing the message. Telegram's own 24h retention only covers updates not yet taken, not ones this plugin has taken and parked.
notes:
- [P2] internal/channelruntime/pluginchannel/telegram_poll_test.go:113: the retry test stops after three failed tries; it covers neither the old give-up-after-five boundary nor parked-update expiry. Cover long failure followed by recovery (and, once fixed, that nothing expires unhandled).
- [P2] internal/plugins/builtin/channel-telegram/channel.js:1000: file captions over Telegram's 1024 UTF-16-unit limit are still silently truncated (known from the previous review).

The other five P1 findings from 2026-12-30 10:49 are resolved: morph telegram loads the built-in via Store.LoadBuiltin (bare names resolve to installed/built-in before cwd folders); token precedence plugin > legacy config > env now holds under Viper AutomaticEnv with a real-reader test; tg:<chat>/<thread> is accepted by refid and bus conversation-key parsing alongside the old `_` form end to end; ObservePluginChannelSender records TGUsername/TGUserID/TGPrivateChatID/TGGroupChatIDs for Telegram; workspace files are staged into the file cache by the live sender with the host ResolveFile restriction unchanged. Tests at 5fdf83f1d: factory gate (gofmt clean, go vet ./..., go test ./...) passes, 184 packages ok (coder-run). No never paths touched; not checked: live Telegram service, browser console.

## factory · 2026-12-30 15:33
Fix round 3 built on `factory/FT391-builtin-channel-telegram-plugin-and-retire-go-runtime` (1 commit on `5fdf83f1d`, head `b1a1ebb0a`, pushed). The one P1 left from the 2026-12-30 13:39 review is addressed; the earlier plan stands with no replan.

`PARK_MAX_AGE_MS` and the 24-hour drop in `createInbox.take()` are gone: once the plugin parks an unhandled update and advances the getUpdates offset past it, Telegram can never redeliver it, so age-based eviction lost the failing head update and any behind-head updates of the same chat that were never attempted. Parked updates now retry with backoff (1s doubling to 60s) for as long as the trouble lasts, including across restarts; later updates of the same chat wait behind the parked one, other chats keep flowing; above 200 parked updates the offset is held at the first that does not fit. Storage ordering was also hardened: in-memory `parked`/`offset` update only after `host.storage.set` succeeds, `saveOffset` enforces monotonic advance, loaded parked entries are sorted by update_id, and a lane resets its retry count to 1 when partial progress advances to a new head. The `{update, parkedAt}` storage schema is kept for compatibility/diagnostics; `parkedAt` no longer expires anything. Docs (`docs/channels/telegram.md`) updated to match.

Decisions: retry indefinitely with capped backoff instead of a dead-letter queue — preserves per-chat ordering and guarantees no message loss across multi-day outages without manual replay. Test-only timing overrides (`_retry_base_ms`/`_retry_max_ms`) added inside channel.js, no manifest schema change.

Installs: none.

Tests: new test drives a parked update past 25h/72h (persisted `parkedAt` backdated) through a restart while its chat is still blocked, then unblocks and verifies every update arrives once, in order (32 on another chat, then 11, 12, 13); the earlier retry test now goes well past the old five-try boundary (>=8 failed tries before restart, >=6 after, hitting the backoff cap) with same-chat ordering held. Manager re-ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` — exit 0, 184 packages ok. Console untouched this round, so nsh check/test.sh not re-run (round 1 passed them).

Not checked: live Telegram Bot API over a real multi-day outage (mock Bot API only); console not viewed in a browser.

Written outside worktree/TMPDIR: coder-run harness logs under `~/.gemini/antigravity-cli/brain/...` (not written by the coder directly) and the manager's own verification log `/tmp/ft391-verify.log`.

## factory · review · 2026-12-30 15:45
head: b1a1ebb0a1200e9ea29c0bb65e8944f0c3510a9c
verdict: pass
notes:
- [P2] internal/plugins/builtin/channel-telegram/channel.js:826-836: when the parked backlog exceeds PARK_LIMIT, the whole unhandled batch is left with Telegram and the offset stays at its first update, even if fewer than PARK_LIMIT slots are free (simulated 150 parked + 51 failing: cursor held at 151, 50 slots unused); at the 200 cap, Telegram's 100-update getUpdates pages mean other chats behind that page also stall. Nothing is dropped — delivery resumes in order once the blockage clears — but other chats can wait behind a full backlog. `handledAhead` is in-memory only, so a restart during the hold can redeliver already-handled other-chat updates.
- [P2] internal/channelruntime/pluginchannel/telegram_plugin_test.go:157: the mock returns all pending updates at once and never simulates Telegram's 100-update page limit, so telegram_poll_test.go:251-288 does not prove other chats keep flowing past the parked cap.
- [P2] internal/plugins/builtin/channel-telegram/channel.js:1004: file captions over Telegram's 1024 UTF-16-unit limit are still silently truncated (carried over from earlier reviews); the old HTTP path sent the remainder as a follow-up.
- [P3] web/console-nsh/lib/core/config-field-groups.test.mjs:31: `console.away_recap.quiet_minutes` assertion fails identically on this branch and origin/master (3 passed, 1 failed both) — pre-existing base failure, not this branch.

The blocking P1 from the 2026-12-30 13:39 review is resolved: PARK_MAX_AGE_MS and the 24h drop are gone, no other age-based discard path was found, and a parked update (including never-attempted behind-head same-chat updates, and old-format {update, parkedAt} storage loaded after restart) retries with 1s-to-60s backoff however long the failure lasts; storage state (parked/offset) updates only after host.storage.set succeeds. The other five P1s from 2026-12-30 10:49 also still hold: morph telegram loads the built-in via LoadBuiltin, token precedence plugin > legacy config > env holds under AutomaticEnv, tg:<chat>/<thread> works end to end, ObservePluginChannelSender records the Telegram contact fields, and workspace files are staged into the file cache with the host restriction unchanged. Native Go runtime/tools deleted; /pair not migrated and internal/agentpair not restored (gone from base via FT392); no never paths touched. Tests at b1a1ebb0a: factory gate (gofmt clean, go vet ./..., go test ./...) passes, 184 packages ok (coder-run, worktree clean, manager-verified head/never-diff); poll regression tests run twice pass; nsh check clean and web/console-nsh/scripts/test.sh 278 files 0 failed (one parallel flake passed on script rerun). Not checked: live Telegram service or a real multi-day outage, browser console.

## factory · 2026-12-30 21:11
Merged as 96165a25499353398bd4c6902438326ce3135b34 into master and pushed through de3aa9747. The owner requested no tag. No linked issues or pull requests to close. The feature branch was retained.
