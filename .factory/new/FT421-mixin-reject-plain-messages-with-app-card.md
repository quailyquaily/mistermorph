# Restore Mixin encrypted-only policy and guide plain senders with APP_CARD

## lyric · 2027-01-02 17:35

FT403 (`1ff599d258fef55824aead14ef4ee8b4a98ed7eb`) replaced the native Go Mixin runtime with `internal/plugins/builtin/channel-mixin/channel.js`, but regressed the encrypted-only policy established in `b86b78b08eb88e39a2c3c8d68a23982808c8774e`: `channel.js` currently decodes inbound `PLAIN_*` messages, delivers them to the agent via `host.deliver`, tracks `plainChats` to answer in plaintext (`POST /messages`), and silently downgrades to `PLAIN_*` when a recipient has no encrypted device sessions.

In Mixin Messenger, human senders emit `PLAIN_*` when they have not opened the bot's profile page yet to initialize an encrypted session. Morph must never process `PLAIN_*` message bodies or downgrade replies/attachments to plaintext; instead, it must guide human `PLAIN_*` senders with a directed `APP_CARD` pointing to `mixin://apps/<app_id>` and keep all normal message/attachment traffic strictly on `ENCRYPTED_*`.

### Reference Go Implementation (Source of Truth)

Inspect these exact commits and files via `git show`:

- **Original design & implementation commit**: `b86b78b08eb88e39a2c3c8d68a23982808c8774e` (`fix(mixin): use encrypted messages and guide plain senders with app cards`) — https://github.com/quailyquaily/mistermorph/commit/b86b78b08eb88e39a2c3c8d68a23982808c8774e
- **Final pre-FT403 Go runtime state (`1ff599d25^1` = `e3ceca0d3`, retired in `0ba62bb4478fc9578b6f8f21e6ce814747c1ae7c`)**:
  - `e3ceca0d3:internal/channelruntime/mixin/plain_message.go` (`(*mixinIngress).HandlePlainMessage`, lines 15–67) — https://github.com/quailyquaily/mistermorph/blob/e3ceca0d3/internal/channelruntime/mixin/plain_message.go
  - `e3ceca0d3:internal/channelruntime/mixin/plain_message_test.go` (lines 1–150) — https://github.com/quailyquaily/mistermorph/blob/e3ceca0d3/internal/channelruntime/mixin/plain_message_test.go
  - `e3ceca0d3:internal/channelruntime/mixin/runtime.go` (`runMixinLoop` Blaze handler short-circuit before `Normalize`, lines 572–576) — https://github.com/quailyquaily/mistermorph/blob/e3ceca0d3/internal/channelruntime/mixin/runtime.go#L572-L576
- **Still on `master` for reference**:
  - `internal/mixinapi/client.go` (`User.UnmarshalJSON` lines 45–69 for `app.app_id` / `app_id` bot detection; `SendMessages` lines 224–252) and `internal/mixinapi/app_card_test.go`
  - `internal/mixinapi/blaze.go` (lines 284–291: handler error prevents `ACKNOWLEDGE_MESSAGE_RECEIPT` and closes/reconnects Blaze so unacknowledged messages are redelivered)
  - `internal/mixinapi/encrypted_message.go` (lines 349–368: rejects malformed session `public_key` and fails with `no mixin sessions found for recipient <id>` instead of downgrading to plaintext)

### Required Changes

1. **Intercept inbound `PLAIN_*` in `internal/plugins/builtin/channel-mixin/channel.js` before body decoding, allowlist filtering, or `host.deliver`**:
   - Retain the bot's `appId` (`(me.app && me.app.app_id) || me.app_id`, falling back to `bot.userId` / `creds.clientId`) and `avatarUrl` (`me.avatar_url`) when reading `GET /me` in `run()`.
   - When `category` (trimmed, uppercased) starts with `"PLAIN_"`:
     - Do **not** decode `data_base64`, do **not** read conversation metadata or attachments, and do **not** call `host.deliver` or `host.deliverApproval`.
     - If `conversationId`, `senderId`, or `messageId` is missing/invalid, or `senderId === bot.userId`, or `view.source === "ACKNOWLEDGE_MESSAGE_RECEIPT"`, ignore and acknowledge (`READ`).
     - **Strict sender check (do not use `userProfile()`'s best-effort fallback cache)**: `userProfile()` currently catches errors and defaults to `isBot: false` (`channel.js:515`), which would misclassify a bot as a human on transient API errors and risk a bot loop. Instead, fetch `GET /users/${senderId}` directly via `mixinApi` and verify the returned `user_id` matches `senderId`:
       - **Bot sender** (`Boolean((user.app && user.app.app_id) || user.app_id)`): silently ignore and acknowledge (`READ`); send nothing.
       - **Human sender**: send a directed `APP_CARD` via `POST /messages` (`postPlain`) in `conversationId` with `recipient_id: senderId` (directed only to that sender even in a group conversation) and deterministic `message_id` derived from `(bot.userId, messageId)` (e.g. `md5UUID(host, "mixin:plain-app-card:" + bot.userId + ":" + messageId)`):
         ```json
         {
           "app_id": "<bot.appId || bot.userId>",
           "title": "<bot.name truncated to <=36 Unicode code points, or \"Morph\" if empty>",
           "icon_url": "<bot.avatarUrl>",
           "description": "Open this bot and send your message again.",
           "action": "mixin://apps/<app_id>"
         }
         ```
     - **Unacknowledged retry on failure**: If `GET /users/${senderId}` fails, returns a mismatched user, or sending the `APP_CARD` fails, do **not** send `ACKNOWLEDGE_MESSAGE_RECEIPT` for that message (`dispatch` must not unconditionally ACK in `finally` when handling throws; release `inFlight` and close/reconnect Blaze or let Blaze redeliver, reusing the deterministic `message_id` on retry, matching `plain_message.go` + `blaze.go:284-291`).

2. **Enforce `ENCRYPTED_*` only for normal inbound & outbound messages (`channel.js`)**:
   - Inbound: only `ENCRYPTED_*` messages proceed to `openEnvelope`, `readContent`, `/id` & `conversationAllowed`, approvals, and `deliverUntilTaken` (`host.deliver`).
   - Outbound: remove `plainChats` (`channel.js:43, 758, 956-957`). Every outbound text/media message (`TEXT`, `IMAGE`, `AUDIO`, `DATA`) must require recipients and go through `postEncrypted` (`ENCRYPTED_*` via `POST /encrypted_messages`). Only `APP_*` categories (`APP_CARD`, `APP_BUTTON_GROUP`) use `postPlain` (`POST /messages`).
   - Session validation & no plaintext fallback: in `keepSessions` / `postEncrypted` (`channel.js:461-475, 710-722`), do **not** fall back to `PLAIN_*` via `postPlain` when a recipient has zero sessions or malformed session `public_key` data; throw an explicit error instead (matching `internal/mixinapi/encrypted_message.go:357-367`).

3. **Tests & Documentation**:
   - Update `internal/channelruntime/pluginchannel/mixin_plugin_test.go` to achieve full parity with `e3ceca0d3:internal/channelruntime/mixin/plain_message_test.go`:
     - Human `PLAIN_*` (`PLAIN_TEXT`, `PLAIN_POST`, `PLAIN_IMAGE`, `PLAIN_AUDIO`, `PLAIN_DATA`, `PLAIN_VIDEO`, `PLAIN_STICKER`, whitespace/lowercase `" plain_text "`, non-base64 `data_base64`, and conversations outside `allowed_conversation_ids`) receives a directed `APP_CARD` on `POST /messages` (`recipient_id == senderId`, `action == "mixin://apps/" + appId`, valid 1..36 code-point `title`, `icon_url`), is ACKed, and never reaches the LLM/agent (`sawCount == 0`, no conversation/attachment reads).
     - Bot `PLAIN_*` (`app.app_id` and legacy top-level `app_id`), self `PLAIN_*`, and `source: "ACKNOWLEDGE_MESSAGE_RECEIPT"` are ignored and ACKed with zero `APP_CARD` messages and zero LLM calls.
     - Transient `GET /users/<id>` failure, mismatched profile `user_id`, or `POST /messages` failure during `PLAIN_*` handling does not guess sender kind, does **not** ACK the message, and on redelivery reuses the exact same `APP_CARD` `message_id`.
     - Outbound reply / proactive send to a recipient with no encrypted sessions (or malformed session public key) errors instead of downgrading to `PLAIN_*` on `/messages`.
   - Update `internal/plugins/builtin/channel-mixin/README.md` and `docs/channels/mixin.md` (including `Changes from the Go runtime`) so they accurately document the encrypted-only policy and `APP_CARD` guidance for `PLAIN_*` senders.

### Acceptance

- `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes cleanly.
- No production path in `channel-mixin` decodes `PLAIN_*` bodies into `host.deliver` or downgrades `ENCRYPTED_*` messages/attachments to `PLAIN_*` on `POST /messages`.
