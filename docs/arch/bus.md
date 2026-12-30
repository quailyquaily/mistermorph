# Multi-Channel Messaging Architecture (Bus + Adapters)

This document describes the in-process message bus and channel adapter architecture in Mister Morph (`internal/bus`, `internal/bus/adapters/*`, `contacts`, and `internal/contactsruntime`).

## 1. Bus Runtime (`internal/bus`)

Current mode: in-process (`inproc`).

Core behavior:
- Entry point: `StartInproc(BootstrapOptions)`.
- Ordering and concurrency: fixed shard workers route by `hash(conversation_key)`; messages sharing a `conversation_key` are delivered sequentially.
- Bounded backpressure:
  - `bus.max_inflight` (default `1024`) controls the token pool and shard queue capacity.
  - Publish timeout (`context.DeadlineExceeded`) is surfaced as typed error `QUEUE_FULL`.
- Re-entrant handler scopes: handlers that publish derived messages using their active delivery `context.Context` bypass external backpressure tokens and drain cleanly during `Close()`.
- Topology freeze: one handler per topic; once the first publish occurs, further `Subscribe` calls are rejected with `TOPIC_FROZEN`.
- Publish and error APIs:
  - `PublishValidated(ctx, msg)`: boundary entrypoint with full message validation.
  - `PublishValidatedAndWait(ctx, msg)`: validates, publishes, and waits for topic handler completion before returning.
  - `Publish(ctx, msg)`: internal fast path assuming boundary validation already succeeded.
  - `Errors() <-chan DeliveryError`: stream of asynchronous delivery errors (including panic recovery in `deliver()`).

### Typed Error Model (`internal/bus/errors.go`)

Callers classify errors uniformly via `ErrorCodeOf(err)`:
- `BUS_CLOSED`
- `NO_SUBSCRIBER`
- `QUEUE_FULL`
- `TOPIC_ALREADY_HANDLED`
- `TOPIC_FROZEN`
- `INVALID_MESSAGE`
- `INVALID_TOPIC`

## 2. Message, Topic, and Conversation Keys

### `BusMessage` (`internal/bus/message.go`)

- `id`
- `direction` (`inbound` | `outbound`)
- `channel` (`console`, `telegram`, `slack`, `line`, `lark`, `discord`, `mixin`, `wechat`, `wecom`, `whatsapp`, `bluesky`, `x`)
- `topic`
- `conversation_key`
- `participant_key`
- `idempotency_key`
- `correlation_id`
- `causation_id` (optional)
- `payload_base64`
- `created_at`
- `extensions` (typed extension fields such as `reply_to`, `thread_ts`, etc.)

### Topics and `MessageEnvelope`

Registered topic allowlist:
- `share.proactive.v1`
- `dm.checkin.v1`
- `dm.reply.v1`
- `chat.message`

`MessageEnvelope` fields:
- `message_id` (required)
- `text` (required)
- `sent_at` (required, RFC3339)
- `session_id` (required for dialogue topics; must be UUIDv7)
- `reply_to` (optional)

### Conversation Key Rules (`internal/bus/conversation_key.go`)

Generic constructor: `BuildConversationKey(channel, id)`.

Channel-specific formats and constructors:
- Console: `console:<topic_id>`
- Telegram chat / forum topic: `tg:<chat_id>` or `tg:<chat_id>_<thread_id>` (`BuildTelegramChatConversationKey`, `BuildTelegramTopicConversationKey`, `ParseTelegramConversationKey`, which also reads the Telegram channel's `tg:<chat_id>/<thread_id>`; note `tg:@<username>` is not valid for delivery)
- Slack channel: `slack:<team_id>:<channel_id>` (`BuildSlackChannelConversationKey` avoids cross-team collisions)
- LINE chat: `line:<chat_id>`
- Lark chat: `lark:<chat_id>`
- Mixin conversation: `mixin:<conversation_id>` (`BuildMixinConversationKey`, `ParseMixinConversationKey`)
- WeCom pairing: `wecom:<install_id>:<binding_id>`
- Account channels (`wechat`): `<prefix>:<account_id>:<peer_id>` (`BuildAccountConversationKey`, `ParseAccountConversationKey`)
- JavaScript channel plugins (including built-in `discord` and `x`): `<prefix>:<chat_id>` (via `BuildConversationKey`)

## 3. Adapter Layer (`internal/bus/adapters/*`)

### Shared Inbound Flow (`InboundFlow`)

```text
platform event
  -> normalize adapter input
  -> validate required fields
  -> dedupe check by inbox key: (channel, platform_message_id)
  -> PublishValidated(bus message)
  -> persist inbox seen record
```

### Shared Outbound Flow

```text
business output / proactive sender
  -> build outbound BusMessage (+ idempotency_key)
  -> PublishValidated / PublishValidatedAndWait
  -> bus handler routes by channel
  -> DeliveryAdapter.Deliver(...)
  -> record outbox state transition (pending -> sent | failed)
```

### Implemented Adapter Packages

- `internal/bus/adapters/telegram` (`inbound.go`, `delivery.go`)
- `internal/bus/adapters/slack` (`inbound.go`, `delivery.go`)
- `internal/bus/adapters/line` (`inbound.go`, `delivery.go` — `reply` token first, fallback `push`)
- `internal/bus/adapters/lark` (`inbound.go`, `delivery.go`)
- `internal/bus/adapters/mixin` (`delivery.go` for `contacts_send` without a running Mixin channel; `inbound.go` has had no caller since Mixin became the `channel-mixin` plugin)
- `internal/bus/adapters/accountdm` (`accountdm.go` — shared inbound/delivery adapter for WeChat and WeCom)

### Slack Thread Handling

Slack thread metadata travels in message payload/extensions rather than `conversation_key`:
- Inbound writes Slack `thread_ts` to `MessageEnvelope.reply_to`, `extensions.reply_to`, and `extensions.thread_ts`.
- Outbound delivery resolves thread target by priority: `extensions.thread_ts` -> `extensions.reply_to` -> `envelope.reply_to`.
- Because sharding uses `slack:<team_id>:<channel_id>`, threads within the same Slack channel share the per-channel shard order while runtime history remains thread-scoped.

## 4. Outbound Routing (`internal/contactsruntime/sender.go`)

`NewRoutingSender` initializes an internal `inproc` bus and routes proactive/contact messages across channels:
- Bus delivery adapters for Telegram, Slack, LINE, and Mixin (`publishAndAwait` waits synchronously for the delivery outcome).
- Direct/runtime senders for Lark, Agent Link (`mm:<instance_id>`), AccountDM channels (WeChat and WeCom), and embedded JavaScript channel plugins (including built-in `bluesky`, `discord`, `telegram`, `whatsapp` and `x`).
- Fail-fast rule: missing `idempotency_key` returns an immediate error.

## 5. Inbox, Outbox, and Idempotency (`contacts` & `agent.db`)

### SQLite Persistence

Live bus deduplication and delivery state live in `<file_state_dir>/agent.db` (one-time legacy `bus_inbox.json` and `bus_outbox.json` files are imported on upgrade and renamed `.imported`):
- `contact_bus_inbox`: keyed by `(channel, platform_message_id)`.
- `contact_bus_outbox`: keyed by `(channel, idempotency_key)` with status `pending | sent | failed`, `attempts`, `accepted`, `deduped`, `last_error`, `last_attempt_at`, and `sent_at`.
- `morph state compact` prunes old inbox/outbox records (default 7-day retention).

### Outbox State Machine (`contacts/outbox_state_machine.go`)

All outbox transitions go through `contacts.NextOutboxRecord(...)`:
- `start_attempt`: `pending | failed -> pending` (increments `Attempts`).
- `mark_sent`: `pending -> sent`.
- `mark_failed`: `pending -> failed`.

Fail-fast invariants:
- `start_attempt` from `sent` is rejected.
- `mark_sent` and `mark_failed` are valid only from `pending`.
- `mark_failed` requires a non-empty `error_text`.
- `(channel, idempotency_key)` identity mismatches are rejected.

### Idempotency Key Builders (`internal/idempotency/key.go`)

- `idempotency.ManualContactKey(contactID)` -> `manual:<token>:<uuid>`
- `idempotency.MessageEnvelopeKey(messageID)` -> `msg:<token>`

## 6. Configuration

```yaml
bus:
  max_inflight: 1024
```
