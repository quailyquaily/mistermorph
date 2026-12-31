# channel-telegram (`telegram`)

Built-in JavaScript channel plugin for the Telegram Bot API, running on `moejs`:

- Long polling with `getUpdates`; the place in the update queue is kept between runs
- Private chats, groups, supergroups, and forum topics (a topic is the chat `<chat_id>/<thread_id>`, so replies stay in it)
- Group addressing modes `strict` (mentions and replies), `smart`, and `talkative`
- Commands `/help`, `/id`, `/model`, `/skills`, `/context`, `/compact`, `/workspace`, `/think`, `/clear`, `/stop`, also as `/command@your_bot`
- Photos, static stickers, voice messages, audio, and documents coming in (`fetchMedia`), with voice transcription when `llm.routes.transcription` is set
- Replies in Telegram HTML rendered from the agent's Markdown, sent again as plain text when Telegram cannot parse the markup
- Streamed replies (`sendText` + `editText`), typing indicator, emoji reactions (`message_react`), and `send_file`, `send_photo`, `send_voice`
- Inline Approve / Deny buttons for guarded tool calls, and a button for each choice of an `ask_user` question
- Proactive messages (`contacts_send`, heartbeat alerts) to `tg:<chat_id>`, `tg:<chat_id>/<thread_id>`, or `tg:@<username>`

## Quick Run

```bash
TELEGRAM_BOT_TOKEN="123456:ABC..." morph telegram
# the same channel, by its plugin name
morph plugins channel telegram
```

In the Console, turn the channel on under Settings > Channels, or add `plugin:telegram` (or `telegram`) to `console.managed_runtimes`.

## Settings

| Key | Meaning |
| --- | --- |
| `bot_token` | Bot token from @BotFather. Required. Read from `TELEGRAM_BOT_TOKEN` when not saved. |
| `group_trigger_mode` | `strict` (default), `smart`, or `talkative`. |
| `allowed_chat_ids` | Comma-separated chat IDs the bot answers in. Empty allows every chat. |
| `owner_user_ids` | Comma-separated user IDs treated as the agent's owner in private chats; heartbeat alerts go to them. |
| `poll_timeout_seconds` | Long polling timeout, 1 to 60 (default 30). |
| `base_url` | Bot API address, for a self-hosted Bot API server (default `https://api.telegram.org`). |

Set them in Console > Settings > Channels or with `morph plugins config channel-telegram`.

## Settings from before Telegram was a plugin

A setting that is not saved in the plugin is read from the keys the Go runtime used, so a bot
configured that way keeps running:

| Plugin setting | Read from |
| --- | --- |
| `bot_token` | `telegram.bot_token`, then `MISTER_MORPH_TELEGRAM_BOT_TOKEN`, then `TELEGRAM_BOT_TOKEN` |
| `allowed_chat_ids` | `telegram.allowed_chat_ids` |
| `group_trigger_mode` | `telegram.group_trigger_mode` (when set) |
| `poll_timeout_seconds` | `telegram.poll_timeout` (when set) |
| `base_url` | `telegram.base_url` |

`telegram.task_timeout`, `telegram.max_concurrency`, `telegram.record_untriggered`,
`telegram.addressing_confidence_threshold`, `telegram.addressing_interject_threshold`, and
`telegram.serve_listen` still say how the channel is run.

## Notes

- In `smart` and `talkative` modes the bot must read every group message: turn Privacy Mode off for it in @BotFather.
- Only one process may poll a bot token. A second one makes Telegram answer `409 Conflict`; the channel's status then reads `conflict` until the other stops.
- Telegram serves a bot files of up to 20 MB; larger attachments are not downloaded.
- Reactions are limited to the emoji Telegram accepts from bots.
- `/pair` is not part of this channel.
