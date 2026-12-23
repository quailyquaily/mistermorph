# Telegram Setup and Runtime Policy

Mister Morph can run as a Telegram bot in private chats, groups, and supergroup forum topics. It polls updates via `getUpdates` (no public webhook required) and delivers replies through the Telegram Bot API.

## 1. Configuration and Quickstart

Create a bot with `@BotFather` in Telegram, copy its bot token, and supply it via `MISTER_MORPH_TELEGRAM_BOT_TOKEN` (or `telegram.bot_token` in config):

```yaml
telegram:
  bot_token: ""                     # or MISTER_MORPH_TELEGRAM_BOT_TOKEN
  allowed_chat_ids: []              # empty allows every chat
  group_trigger_mode: "talkative"   # strict | smart | talkative
  record_untriggered: true
  addressing_confidence_threshold: 0.7
  addressing_interject_threshold: 0.6
  poll_timeout: "30s"
  task_timeout: "0s"                # 0s uses the top-level timeout
  max_concurrency: 8
  serve_listen: ""                  # optional /runtime API address (protected by server.auth_token)
```

### Run Standalone (`morph telegram`)

```bash
export MISTER_MORPH_TELEGRAM_BOT_TOKEN='123456:ABC-...'
morph telegram
```

Common CLI overrides: `--telegram-bot-token`, `--telegram-allowed-chat-id`, `--telegram-group-trigger-mode`, `--telegram-addressing-confidence-threshold`, `--telegram-addressing-interject-threshold`, `--telegram-poll-timeout`, `--telegram-task-timeout`, `--telegram-max-concurrency`, `--inspect-prompt`, and `--inspect-request`.

### Run Inside Console

Add `"telegram"` to `console.managed_runtimes` (or toggle **Run in Console** under **Settings → Channels → Telegram**):

```yaml
console:
  managed_runtimes: ["telegram"]
```

Do not run the same bot token in both `morph telegram` and a Console-managed runtime at the same time; both processes would contend for the same `getUpdates` stream.

### Group Delivery Prerequisite (BotFather Privacy Mode)

Disabling Group Privacy in `@BotFather` does **not** update groups the bot has already joined. After turning privacy mode off, remove the bot from each existing group and add it back—or promote the bot to a group administrator (see Telegram's [Privacy Mode](https://core.telegram.org/bots/features#privacy-mode) docs).

If private messages work while group `@mentions` produce no Morph logs at all, group privacy is still cached on that group. No Morph restart is needed after re-adding the bot:

1. Send `/id@bot_username` in the group.
2. Add the returned group ID to `telegram.allowed_chat_ids`, or leave `allowed_chat_ids` empty to allow every chat.
3. Send `@bot_username ping` from a human account.

### Contact Profile Photos

When an authorized sender is observed, Morph asynchronously fetches their profile photo via `getUserProfilePhotos` and `getFile`, caching it locally for seven days without delaying message handling. Morph records the numeric sender ID as `tg_user_id` so active Contacts can also be prewarmed at startup. Bot-token file URLs are never written to Contact records or exposed to Console.

---

## 2. Inbound Decision Model and Flow

Handling an inbound Telegram message involves three independent decisions:

1. **Trigger decision**: should this group message enter the main agent run?
2. **Reaction execution**: did `message_react` execute during pre-run or main run?
3. **Text publish decision**: should the runtime send `final.output` as a text message?

```text
Inbound Telegram message (group path shown)
  -> prefilter (reply/mention guard)
  -> addressing LLM + grouptrigger.Decide(...)
     -> may call message_react in pre-run
     -> decide trigger yes/no
  -> if triggered: runTelegramTask (main run)
     -> main run may call message_react again
     -> final.is_lightweight decides whether text is published
```

### 2.1 Runtime Delivery Path

```text
                           +-------------------------+
                           | Telegram inbound update |
                           +------------+------------+
                                        |
                           +------------v------------+
                           | prefilter + grouptrigger|
                           +------+------------------+
                                  |
                     +------------+------------+
                     | trigger no              | trigger yes
                     |                         |
             +-------v------+          +-------v------------------+
             | ignore / end |          | runTelegramTask          |
             +--------------+          | agent.Engine             |
                                       +------------+-------------+
                                                    |
                                       +------------v-------------+
                                       | final.is_lightweight?    |
                                       | false -> outbound bus    |
                                       +------------+-------------+
                                                    |
                                       +------------v-------------+
                                       | telegram delivery        |
                                       | adapter -> sendMessage   |
                                       +--------------------------+
```

### 2.2 Group Reply Prefilter (`shouldSkipGroupReplyWithoutBodyMention`)

Before invoking the addressing LLM in a group chat, `shouldSkipGroupReplyWithoutBodyMention` (`internal/channelruntime/telegram/trigger.go`) skips messages where **all** of the following hold:

- The sender is a human (not a bot).
- `ReplyTo` is present (the message replies to an earlier message).
- The reply target is **not** this bot.
- The message body does not mention `@bot_username` (`groupBodyMentionReason(...) == false`).

Topic and thread reply-shape edge cases in supergroups intersect here because forum topic messages often carry an implicit thread root in `ReplyTo`.

Examples:
- **Skipped by prefilter**: replying `"ok got it"` to Alice's message without mentioning `@bot_username`.
- **Passed to `groupTriggerDecision(...)`**: a top-level message (`ReplyTo == nil`) such as `"@alice please grant me a few EC2 instances"`—not a reply, so in `smart` or `talkative` mode the addressing LLM still evaluates it.

## 3. Trigger Stage (Pre-Run)

### 3.1 Group Trigger Modes and Explicit Signals

`telegram.group_trigger_mode` controls group triggering:

- `strict`: accepts only explicit triggers (reply to the bot, mention entity, body `@bot_username`, or command).
- `smart`: accepts explicit triggers immediately; otherwise requires `confidence >= addressing_confidence_threshold` (how likely the message is addressed to the bot).
- `talkative`: accepts explicit triggers immediately; otherwise requires `interject > addressing_interject_threshold` (how strongly the bot wants to join in).

Reply format is classified alongside addressing via `reply` (`text` or `emoji`) and `emoji` (used when `reply` is `emoji`).

### 3.2 Pre-Run `message_react` and Fallback

During group addressing (`grouptrigger.DecideViaLLM(...)`), the runtime binds a temporary `ReactTool` to the inbound `chat_id` and `message_id`:

- **Direct tool call**: If the addressing model calls `message_react`, the Telegram reaction is sent immediately (`telegram_group_addressing_reaction_applied`). A pre-run reaction does not stop the pipeline; if the trigger decision accepts the message, the main run still starts.
- **JSON fallback**: If no `message_react` tool call ran during the addressing loop, the runtime checks the parsed addressing JSON and fires one fallback `message_react` call when `is_lightweight == true` and `reaction` is non-empty. If `is_lightweight == true` but `reaction` is empty (and the model emitted no tool call under `tool_choice=auto`), no pre-run reaction is sent.

### 3.3 Lightweight Pre-Check (`decision` Route)

When `llm.routes.decision` uses a different profile from the main loop (`ChannelRuntimeBundle.LightweightPrecheck`), messages already addressed to the bot (private chats and explicitly triggered group messages) run a fast pre-check (`grouptrigger.DecideLightweight`) before bus publication to choose `"text or which emoji"`:

- **Emoji**: the runtime sends the reaction, records the inbound message and reaction in history, and skips the main run.
- **Text**: the message is published with `LightweightDecided`, stripping lightweight-reaction rules from the main run's prompt so `final.is_lightweight` stays `false`.
- **Error or failed reaction**: falls back to the normal main run with standard lightweight rules.

The pre-check is skipped for slash commands, `/compact`, messages with files or images, and messages steered into a running task. Group messages already classified as `text` during addressing also carry `LightweightDecided` without a second check.

### 3.4 Addressing Output Metadata

`Decision.Addressing` records classification metadata (`confidence`, `interject`, `impulse`, `is_lightweight`, `reason`). `Decision.Addressing.is_lightweight` describes only the pre-run classification; it does not suppress final text delivery on its own.

## 4. Main Run, Text Publishing, and Bus Boundary

Inside `runTelegramTask(...)`, the runtime builds a fresh tool registry and registers a main-run `ReactTool` instance (when the API client and `message_id` are present):

- **Main-run reaction tracking**: After `agent.Engine.Run(...)`, a non-nil `reactTool.LastReaction()` logs `message_reaction_applied` and appends an outbound reaction entry to history. Because pre-run and main-run use separate `ReactTool` instances, an inbound message can receive both a pre-run reaction and a main-run reaction when the `decision` route shares the main profile (whereas a separate `decision` profile suppresses main-run reaction-only replies via `LightweightDecided`).
- **Text publish rule**: Final text delivery depends solely on `shouldPublishTelegramText(final) == !final.IsLightweight`:
  - `final.is_lightweight == true`: text is not published.
  - `final.is_lightweight == false`: final text is published over the outbound bus to the Telegram delivery adapter (`sendMessage`), alongside plan progress updates and error/file-download replies.
- **Why draft streaming is disabled**: Telegram's `sendMessageDraft` behaves as transient preview UI rather than an in-place final message primitive, causing disappearing replies or duplicate shadow bubbles in private chats. The runtime therefore uses `typing` status tickers plus canonical final `sendMessage` delivery.

## 5. Behavior Matrix

| Pre-run reaction | Main-run reaction | `final.is_lightweight` | Outcome |
| --- | --- | --- | --- |
| Yes | No | `false` | Reaction + text reply |
| Yes | Yes | `false` | Up to two reaction API calls + text reply |
| Yes | No | `true` | Reaction only |
| No | Yes | `true` | Reaction only |
| No | No | *(main run skipped or `addressing.is_lightweight=true` with empty `reaction`)* | No reaction and no text (edge case when addressing omits `reaction` without calling `message_react`) |

## 6. Debugging Logs and Code Pointers

Key log events:
- `telegram_group_ignored_reply_without_at_mention`
- `telegram_group_ignored`
- `telegram_group_trigger`
- `telegram_group_addressing_reaction_applied`
- `message_reaction_applied`

Code locations:
- `internal/channelruntime/telegram/runtime.go`
- `internal/channelruntime/telegram/trigger.go`
- `internal/channelruntime/telegram/runtime_task.go`
- `tools/telegram/react_tool.go`
- `internal/grouptrigger/decision.go`
- `internal/grouptrigger/addressing_prompts.go`
