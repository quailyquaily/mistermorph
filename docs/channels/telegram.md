# Telegram

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for Telegram (`channel-telegram`, channel ID `telegram`). It reads updates from the Telegram Bot API by long polling (`getUpdates`) and sends replies through the same API—no webhook server is required. It works in private chats, groups, supergroups, and forum topics.

The plugin replaces the Go Telegram runtime of earlier versions. A bot configured for that runtime keeps running: see [Settings from before the plugin](#settings-from-before-the-plugin).

## Create the bot

1. In Telegram, talk to `@BotFather`, create a bot, and copy its token.
2. Keep the token out of version control. Save it in Console **Settings › Channels › Telegram** (stored encrypted in plugin config) or pass `TELEGRAM_BOT_TOKEN` in the environment.
3. Only for `smart` and `talkative` trigger modes: turn **Group Privacy** off for the bot in `@BotFather`, so it receives every group message. The default `strict` mode works with privacy on.

Turning Group Privacy off does **not** change groups the bot has already joined. Remove the bot from each such group and add it back, or make it a group administrator (see Telegram's [Privacy Mode](https://core.telegram.org/bots/features#privacy-mode) docs).

## Plugin configuration

Configure `channel-telegram` in Console (**Settings › Channels › Telegram**), with `morph plugins config channel-telegram set <key>=<value>`, or with `--set <key>=<value>` on `morph plugins channel telegram`:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `bot_token` | secret | `""` | Bot token from `@BotFather` (falls back to `TELEGRAM_BOT_TOKEN`). Required. |
| `group_trigger_mode` | enum | `"strict"` | Group trigger policy: `strict`, `smart`, or `talkative`. |
| `allowed_chat_ids` | string | `""` | Comma- or newline-separated chat IDs the bot answers in (empty allows every chat). |
| `owner_user_ids` | string | `""` | Comma- or newline-separated user IDs treated as the agent's owner in private chats; heartbeat notifications go to them, or to the allowed chats when none is set. |
| `poll_timeout_seconds` | int | `30` | Long polling timeout, 1 to 60 seconds. |
| `base_url` | string | `""` | Bot API address, for a self-hosted Bot API server (defaults to `https://api.telegram.org`). |

Send `/id` to the bot (`/id@bot_username` in a group) to read a chat's and your own ID.

## Run inside Console

In Console, open **Settings › Channels › Telegram**, save `bot_token` (and an optional allowlist), then turn on **Run in Console**, which adds `"plugin:telegram"` to `console.managed_runtimes`. The older name `"telegram"` in that list means the same.

Only one process may poll a bot token. Do not run the same bot inside Console and as a separate `morph telegram` process at the same time: Telegram answers the second one `409 Conflict`, and the channel's status reads `conflict` until the other stops.

## Run standalone from the CLI

```bash
TELEGRAM_BOT_TOKEN="123456:ABC-..." morph telegram
# the same channel, by its plugin name
morph plugins channel telegram
```

`morph telegram` runs the built-in `channel-telegram` plugin—always the one the program carries, never a folder of that name in the current directory—as `morph plugins channel telegram` does, and keeps the flags of earlier versions: `--telegram-bot-token`, `--telegram-allowed-chat-id`, `--telegram-group-trigger-mode`, `--telegram-addressing-confidence-threshold`, `--telegram-addressing-interject-threshold`, `--telegram-poll-timeout`, `--telegram-task-timeout`, `--telegram-max-concurrency`, `--inspect-prompt`, and `--inspect-request`.

With the plugin's own command, pass overrides and runtime flags directly:

```bash
morph plugins channel telegram \
  --set group_trigger_mode=smart \
  --max-concurrency 8 \
  --task-timeout 5m \
  --serve-listen 127.0.0.1:8793
```

## Private chats, groups, and topics

Every private message from an allowed chat starts a task.

In groups, `group_trigger_mode` controls which messages start one:

- `strict` (default): messages that mention `@bot_username`, reply to one of the bot's messages, or are a command for it.
- `smart`: other group messages are judged by the addressing model, and answered when addressed to the bot.
- `talkative`: other group messages are judged by the addressing model, and the bot may chime in when it helps.

Each chat has its own conversation, keyed `telegram:<chat_id>`. A forum topic is its own chat, `<chat_id>/<thread_id>`, so each topic has a separate history and replies stay in the topic. The bot's `@bot_username` is removed from the text the agent reads; a reply that says only `@bot_username` asks the agent about the message it replies to.

If private messages work while group mentions produce no logs at all, the group still has privacy cached (see [Create the bot](#create-the-bot)), or the chat is not in `allowed_chat_ids`.

## Commands, streaming, files, reactions, and approvals

- **Commands**: registers `/help`, `/id`, `/models`, `/skills`, `/ctx`, `/workspace`, `/think`, `/clear`, and `/stop` on start. In groups, `/command@bot_username` addresses this bot; a command for another bot is ignored. `/pair` of earlier versions is not part of this channel.
- **Replies**: the agent's Markdown is sent as Telegram HTML, and again as plain text when Telegram cannot parse the markup. Replies are streamed by editing the message (`stream` + `edit`), with a typing indicator while a task runs. Messages over 4,000 characters are split.
- **Inbound media**: photos, static stickers, voice messages, audio, and documents are downloaded into `file_cache_dir` (Telegram serves a bot files of up to 20 MB). Voice messages are transcribed when `llm.routes.transcription` is set.
- **Tools**: tasks in Telegram can call `message_react` (an emoji reaction, from the set Telegram accepts from bots), `send_file`, `send_photo`, `send_voice`, and `ask_user`.
- **Approvals and questions**: a tool call that needs confirmation is posted with inline **Approve** and **Deny** buttons, and an `ask_user` question with one button per choice. A button of a question that is already answered replies "This question is closed."

- **Updates that cannot be handled**: an update the runtime could not take (a full conversation queue, a send that failed) is kept in the plugin's storage and tried again—after 1 s, 2 s, 4 s, up to once a minute—across restarts too. Later messages of the same chat wait behind it; other chats go on. The place in the bot's update queue moves past an update only once it is handled or kept this way. The plugin keeps up to 200 updates; with more, it stops moving its place and Telegram holds the rest. A kept update that still fails after 24 hours (as long as Telegram itself keeps an update) is dropped and logged.

## Contacts

Telegram chats are stored as `tg:<chat_id>`, and public usernames can be addressed as `tg:@<username>`. `contacts_send` and heartbeat notifications reach `tg:<chat_id>`, `tg:<chat_id>/<thread_id>` (a forum topic; `tg:<chat_id>_<thread_id>` is read the same), or `tg:@<username>`. While the channel runs, they are sent through it; otherwise they go straight to the Bot API with the same token.

A person who writes to the bot becomes the contact `tg:<user_id>`, with their username (so `tg:@<username>` finds them), their private chat, and the groups they wrote in.

`contacts_send` can send a file from the workspace or from `file_cache_dir`. The channel plugin itself reads files under `file_cache_dir` only; a workspace file is handed to it as a copy under `<file_cache_dir>/telegram/outbound/`, removed once the send is over.

## Settings from before the plugin

A setting that is not saved in the plugin is read from the keys the Go runtime used:

| Plugin setting | Read from |
| --- | --- |
| `bot_token` | `telegram.bot_token` as the config holds it, then `MISTER_MORPH_TELEGRAM_BOT_TOKEN`, then `TELEGRAM_BOT_TOKEN` |
| `allowed_chat_ids` | `telegram.allowed_chat_ids` |
| `group_trigger_mode` | `telegram.group_trigger_mode` (when set) |
| `poll_timeout_seconds` | `telegram.poll_timeout` (when set) |
| `base_url` | `telegram.base_url` |

`telegram.task_timeout`, `telegram.max_concurrency`, `telegram.record_untriggered`, `telegram.addressing_confidence_threshold`, `telegram.addressing_interject_threshold`, and `telegram.serve_listen` still say how the channel is run.

What changes for a bot that moves over:

- **Group trigger mode**: the Go runtime's default was `talkative`; the plugin's is `strict`. A config that never set `telegram.group_trigger_mode` now answers mentions, replies, and commands only. Set `group_trigger_mode` to keep the old behavior.
- **Conversation keys**: conversations are keyed `telegram:<chat_id>` (they were `tg:<chat_id>`), so a chat starts with an empty history, and `/id` prints the new key. Contacts keep their `tg:` IDs.
- **Console settings**: Telegram is configured under its plugin in **Settings › Channels**. The Console no longer writes the `telegram.*` keys, and leaves the ones in a config file as they are. A setting that comes from those keys is shown as set; saving it in the pane stores it in the plugin from then on.
- **`/pair`** is gone.

## Code pointers

- `internal/plugins/builtin/channel-telegram/` — the plugin (`channel.js`, manifest, README).
- `internal/channelruntime/pluginchannel/` — the runtime every JavaScript channel plugin runs in.
- `internal/telegramlegacy/` — the fallback to the settings of earlier versions.
