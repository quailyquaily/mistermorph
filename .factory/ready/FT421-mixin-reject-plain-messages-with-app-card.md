---
branch: factory/FT421-mixin-reject-plain-messages-with-app-card
round: 1
---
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

## factory · plan · 2027-01-02 17:45

Behaviour:
1. Inbound PLAIN_* (category trimmed+uppercased, starts with PLAIN_) is intercepted in handleMessage before any body decoding, conversation/attachment reads, allowlist filtering or host.deliver/host.deliverApproval:
   - Missing conversationId/senderId/messageId, senderId === bot.userId, or view.source === "ACKNOWLEDGE_MESSAGE_RECEIPT": ignore, normal ACK (READ).
   - Otherwise strict sender check: GET /users/<senderId> via mixinApi directly (never userProfile()'s fallback cache), verify returned user_id == senderId. Bot (app.app_id or top-level app_id): ignore + ACK, send nothing. Human: directed APP_CARD via POST /messages (postPlain) in that conversation, recipient_id = senderId, deterministic message_id = md5UUID(host, "mixin:plain-app-card:" + bot.userId + ":" + messageId), category APP_CARD, data_base64 = toBase64URL(utf8Encode(JSON.stringify(card))) where card = {app_id: bot.appId || bot.userId, title: bot.name truncated to <=36 Unicode code points or "Morph" if empty, icon_url: bot.avatarUrl, description: "Open this bot and send your message again.", action: "mixin://apps/" + app_id}.
   - Profile fetch failure, user_id mismatch, or APP_CARD send failure: throw; do NOT ACK. dispatch/enqueue must delete inFlight for that message and close/reconnect Blaze so it is redelivered; redelivery reuses the same deterministic card message_id.
2. Inbound non-PLAIN: only ENCRYPTED_* proceeds to openEnvelope/readContent//id/allowlist/approvals/deliverUntilTaken. Other categories ignored as today (SYSTEM_CONVERSATION handling unchanged, before the PLAIN check).
3. Outbound: remove plainChats entirely. APP_* (APP_CARD, APP_BUTTON_GROUP) alone uses postPlain. Every TEXT/IMAGE/AUDIO/DATA outbound requires >=1 recipient and goes postEncrypted as ENCRYPTED_* (one sealed copy per recipient); zero recipients is an explicit error.
4. Sessions: postEncrypted must not downgrade. A recipient with zero sessions after fetch, or whose fetched sessions are all malformed (not 32-byte public_key), throws an explicit error naming the recipient (no mixin sessions found for recipient <id>), matching internal/mixinapi/encrypted_message.go. No PLAIN_* fallback on POST /messages for normal traffic, on first attempt or after FAILED reseal.
5. Bot identity: extend bot with appId and avatarUrl. readUser captures appId ((user.app && user.app.app_id) || user.app_id) and avatarUrl (user.avatar_url). In run(), after GET /me: bot.appId = me.appId || creds.clientId || me.userId; bot.avatarUrl = me.avatarUrl || "".

Design:
- State: bot gains appId/avatarUrl (set once in run()); plainChats deleted (no cross-message plaintext state, so no invariant to keep across retries). Deterministic APP_CARD message_id is the idempotency key across Blaze redeliveries.
- Boundary: handlePlainMessage(host, view, conversationId, senderId, messageId) is a small separate function called at the top of handleMessage after SYSTEM_CONVERSATION and the missing/self check shared with it; it returns true when handled (ignored or card sent). Failures throw to dispatch.
- dispatch: wrap handleMessage so a throw releases inFlight (inFlight.delete) and drops the current connection (mark closed + ws.close) instead of acknowledging; successful/ignored handling keeps today's finally-acknowledge. Keep enqueue's logging for other errors only where it does not ACK a failed PLAIN. Invariant: a PLAIN_* message is ACKed iff it was ignored by rule or its APP_CARD was accepted by Mixin; failures stay pending and are redelivered on the next Blaze connection (LIST_PENDING_MESSAGES), which the mock already models via pending/acked.
- postEncrypted: replace the `open` plain-fallback bucket with a throw for empty per-recipient session lists, before any /messages send for normal messages. keepSessions/sealForSessions validation stays; FAILED-session refresh retry stays unchanged.

Scope: internal/plugins/builtin/channel-mixin/channel.js, internal/channelruntime/pluginchannel/mixin_plugin_test.go, internal/plugins/builtin/channel-mixin/README.md, docs/channels/mixin.md. Nothing else; no config keys change (no config.example.yaml change).

Decisions:
- md5UUID (JS, per item) not Go SHA1 for the card ID; deterministic either way and consistent with recipientMessageId.
- Malformed sessions that keepSessions filters out surface as the same explicit "no mixin sessions" error once the list is empty; do not add a new session-validation layer.
- Existing tests that expected PLAIN_* delivery/plain replies (Bob) are rewritten to the new policy rather than kept as encrypted fixtures; Bob (a user with no devices) becomes the plain/outbound-no-sessions subject. Outbound send-retry coverage moves to a path that still posts (e.g. encrypted send failure injection or APP_*), coder's choice, and must still prove mixinSend retries.

Checking:
- Parity tests vs e3ceca0d3 plain_message_test.go: human PLAIN_TEXT/POST/IMAGE/AUDIO/DATA/VIDEO/STICKER, " plain_text ", non-base64 body, disallowed conversation -> directed APP_CARD on POST /messages (recipient, action, 1..36 code-point title, icon_url), ACKed, sawCount==0, no conversation/attachment/sticker reads; bot (app.app_id and legacy app_id), self, ACKNOWLEDGE_MESSAGE_RECEIPT -> ACKed, zero cards, zero LLM; GET /users failure, mismatched user_id, POST /messages failure -> not ACKed, redelivery reuses exact card message_id and then ACKs; outbound to no-session/malformed-session recipient errors and posts no PLAIN_* to /messages.
- Full test: test -z "$(gofmt -l .)" && go vet ./... && go test ./... (throwaway HOME/TMPDIR per rules).

Reference (read-only, in this repo history): b86b78b08 plain_message.go, e3ceca0d3 internal/channelruntime/mixin/plain_message.go + plain_message_test.go + runtime.go short-circuit, internal/mixinapi/client.go User/SendMessages, blaze.go handler-error/no-ACK, encrypted_message.go session errors.

## factory · 2027-01-02 18:19

Built on `factory/FT421-mixin-reject-plain-messages-with-app-card` at `dace52a37` and pushed. Tests pass (`test -z "$(gofmt -l .)" && go vet ./... && go test ./...`).

What was built:
- Inbound `PLAIN_*` is intercepted in `handleMessage` before body decoding, conversation/attachment reads, allowlist, approvals or delivery. Missing/invalid conversation, sender or message ID, self-authored, and `ACKNOWLEDGE_MESSAGE_RECEIPT` are ignored and acknowledged. Other senders are checked with a direct `GET /users/<id>` (never the best-effort `userProfile` cache); bot senders (`app.app_id` or legacy `app_id`) are ignored and acknowledged. Human senders get a directed `APP_CARD` on `POST /messages` with `recipient_id` set to the sender, `action` `mixin://apps/<app_id>`, title truncated to 36 code points (default "Morph"), `icon_url` from the bot profile, and deterministic message ID `md5UUID(host, "mixin:plain-app-card:" + botUserId + ":" + messageId)`.
- Profile lookup failure, mismatched `user_id`, or `APP_CARD` send failure throws: the message is not acknowledged, `inFlight` is released and Blaze is closed so the message is redelivered on reconnect with the same card message ID.
- `plainChats` removed. Only `ENCRYPTED_*` inbound proceeds to decoding/delivery. Only `APP_*` outbound uses plaintext `POST /messages`; text/media require at least one recipient and go through `postEncrypted`.
- A recipient with zero valid sessions (none fetched, or all malformed 32-byte `public_key`s filtered out) raises `no mixin sessions found for recipient <id>` instead of downgrading to `PLAIN_*`, on first send and after a `FAILED` reseal.
- Tests in `mixin_plugin_test.go` cover all `PLAIN_*` kinds plus `" plain_text "`, non-base64 bodies and disallowed conversations (card, ACK, zero LLM calls, zero conversation/attachment/sticker reads), bot/self/receipt ignores, unacknowledged retry on profile/card failures with stable message ID, and outbound rejection with no/malformed sessions. `README.md` and `docs/channels/mixin.md` updated.

Decisions: JS `md5UUID` for the card ID (consistent with `recipientMessageId`); malformed sessions surface as the same "no mixin sessions" error; `mixinSend` retry coverage moved to `POST /encrypted_messages`; queued jobs on a closed Blaze connection return unprocessed so reconnect redelivers them.

Installs: none.

Not checked: live Mixin client rendering of the `APP_CARD` and live Blaze behaviour (verified against the local mock and `internal/mixinapi` envelope checks).

## factory · review · 2027-01-02 18:25
head: dace52a37b444b042ca950f7104eee931a2fee32
verdict: pass
notes:
- [P2] docs/channels/mixin.md:116: doc says attachment traffic is fully end-to-end encrypted, but channel.js:1239-1253 uploads the original file before encrypting the attachment message; distinguish file upload from message encryption (upload behaviour is pre-existing in base).
- [P3] internal/plugins/builtin/channel-mixin/channel.js:1056: empty message_id returns without the READ ack the plan requires; with no id there is no ack target, so impact is limited.
- [P3] internal/plugins/builtin/channel-mixin/channel.js:465: public-key regex allows arbitrary trailing "=" (a valid 32-byte key plus "===" is accepted in mock simulation); strict Base64 validation should reject it. No plaintext downgrade found.

Reviewer (Codex) verified: PLAIN_* intercept ordering (no decode/metadata/attachment reads first), strict sender check with user_id match and both bot markers, directed APP_CARD fields and deterministic id, no-ACK + inFlight release + Blaze close/reconnect + same card id on redelivery (including queued same-conversation jobs), plainChats removed, no PLAIN_ fallback for zero recipients / no valid sessions / FAILED reseal. Branch merges cleanly with origin/master (1a842078c). Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (pluginchannel 161.8s, mixinapi 1.1s). Installs: none beyond repo-pinned Go toolchain/deps. Not checked: live Mixin APP_CARD rendering and live Blaze redelivery.
