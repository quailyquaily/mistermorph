# WeChat

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for WeChat (`channel-wechat`, channel ID `wechat`). It runs a WeChat bot in private chats over Tencent's iLink bot protocol (the one behind the official OpenClaw WeChat plugin): the plugin long-polls for new messages and sends replies over HTTPS. There is no webhook to host.

Only private chats are supported. Group messages are ignored.

## Connect the bot

Sign in by scanning a QR code with WeChat, either in a terminal:

```bash
morph wechat login
```

(the same as `morph plugins login channel-wechat`), or in Console: **Settings › Channels › WeChat › Connect WeChat**.

The sign-in prints a link (Console draws it as a QR code). Scan it with WeChat and confirm on your phone; if WeChat displays a verification code, enter it when prompted (in a non-interactive terminal such as a service or `</dev/null`, the sign-in exits with an error instead of waiting for input). On success, the plugin's settings are saved:

- `bot_token` in the system keyring (the plugin's config keeps a `${secret:...}` reference; on a headless system without a keyring it is kept in the plugin's `0600` config file);
- `bot_id` and `base_url`, the bot's ID and the API host WeChat assigned to it.

The token never passes through the browser and is never printed.

To disconnect and delete the token:

```bash
morph wechat logout
```

or **Disconnect** in the Console pane, or `morph plugins login channel-wechat --logout`, or the sign-out route of a running `morph wechat` (`POST /settings/plugins/login/logout`). Every one of them also removes a bot that an older version left in the config file (see below).

## Plugin configuration

The sign-in fills these in. They can also be set in Console (**Settings › Channels › WeChat**), via `morph plugins config channel-wechat set <key>=<value>`, or via `--set <key>=<value>`:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `bot_token` | secret | `""` | The bot's token, written by the QR sign-in (falls back to `WECHAT_BOT_TOKEN`). |
| `bot_id` | string | `""` | The bot's ID, written by the QR sign-in. |
| `base_url` | string | `https://ilinkai.weixin.qq.com` | iLink API host, written by the QR sign-in. |
| `cdn_base_url` | string | `https://novac2c.cdn.weixin.qq.com/c2c` | The CDN that media is downloaded from and uploaded to. |
| `owner_user_ids` | string | `""` | Comma- or newline-separated WeChat user IDs treated as the owner; heartbeat notifications go to them. Empty: notifications go to whoever has written to the bot. |

There is no allowlist: WeChat lets only the person who scanned the QR code chat with the bot. Send `/id` to the bot to see your WeChat user ID (it looks like `o9cq80...@im.wechat`).

### Settings from before the plugin

WeChat used to be a Go runtime configured under `wechat.*`. Those settings keep working:

- `wechat.bot_token` (or `MISTER_MORPH_WECHAT_BOT_TOKEN`), with `wechat.bot_id` and `wechat.base_url` beside it, are used while the plugin has no bot token of its own. The three belong to one bot and are taken together; Console shows the token as set, and the bot ID and API host with their values. A new sign-in saves the bot in the plugin's config, which then wins.
- `wechat.task_timeout` and `wechat.max_concurrency` apply to `morph wechat` and to the Console runtime; `wechat.serve_listen` applies to `morph wechat`.
- `"wechat"` in `console.managed_runtimes` is read as `"plugin:wechat"`.
- A sign-out removes `wechat.bot_token`, `wechat.bot_id` and `wechat.base_url` from the config file, and the token from the keyring, so that the older bot does not come back. A bot token in the environment (`WECHAT_BOT_TOKEN`, `MISTER_MORPH_WECHAT_BOT_TOKEN`) is yours to unset: the commands say so when one is still set, and a sign-out from the Console or a runtime's route removes what is saved and answers with an error that names the variable.

The conversation history of the Go runtime is not carried over (its conversations were keyed `wechat:<bot_id>:<user_id>`); contacts are.

## Run inside Console

In Console, open **Settings › Channels › WeChat**, connect the bot, then turn on **Run in Console** (which adds `"plugin:wechat"` to `console.managed_runtimes`). The runtime shares the Console task store, and the Runtime page shows its connection status. A new sign-in from Console restarts it with the new token.

## Run standalone from the CLI

```bash
morph wechat
```

`morph wechat` runs the built-in plugin; `morph plugins channel wechat` is the same with the generic flags. `morph wechat` keeps its own:

```text
--wechat-bot-token
--wechat-task-timeout
--wechat-max-concurrency
```

With no bot connected, `morph wechat` exits at once with an error that says to run `morph wechat login`.

To expose the standard remote Runtime API, set `wechat.serve_listen` (or `--server-listen` on `morph plugins channel wechat`) and `server.auth_token`. The API base path is `/runtime`.

Only one process should poll a bot at a time. Do not run the same bot inside Console and as a separate `morph wechat` process: WeChat hands each message to one of the pollers only. (The Go runtime refused a second process with a lock file; the plugin does not.)

## Behavior

- Every private message starts a task. A quoted message is passed to the model as a `> ` quote above the text, and a voice message is read through WeChat's own transcript. The conversation is keyed `wechat:<user_id>`.
- While a task runs the bot shows "typing…".
- Answers are plain text; Markdown is not rendered by WeChat. Answers longer than 4,000 characters are split.
- Images are downloaded, decrypted (WeChat's CDN stores media AES-128-ECB encrypted) and saved to `file_cache_dir/wechat/`, then given to the model. Files, videos, and voice messages WeChat did not transcribe are saved there too and named in the message, so the agent can read them with its tools.
- Media is downloaded only over HTTPS from the configured CDN host or a `qq.com` host; a download anywhere else is refused.
- The agent can send files under `file_cache_dir`: `send_photo` sends an image as an image, `send_file` sends a video as a video and anything else as a file. Each is encrypted with a fresh AES-128 key and uploaded to WeChat's CDN. Files are limited to 50 MB.
- Commands work as typed text: `/help`, `/models`, `/skills`, `/clear`, `/stop`, `/id`, `/approve <id>`, `/deny <id>`.

## Session expiry

When WeChat ends the bot's session, the plugin stops polling and reports `reauth_needed`; the Runtime page shows it. It remembers the token whose session ended (by a hash, in its storage) and makes no call with it again, not after a restart either: only a new sign-in, which saves another token, starts polling. Sign in again (`morph wechat login`, or **Reconnect** in Console); a Console runtime picks up the new token by itself, a `morph wechat` process needs a restart.

The plugin keeps the poll cursor in its storage (`channel_state.json` in the plugin's data directory), so a restart goes on where the last run stopped. A different bot starts from its own beginning.

## Heartbeat, cron and contacts

WeChat only accepts a message that carries the context of the user's latest message, and that context lives in the running channel's memory. So everything sent outside a reply goes through the runtime in the same process (`morph wechat`, or the Console runtime), and reaches only users who have written to the bot since it started:

- `contacts_send` to a `wechat_user:<user_id>` contact, or with `chat_id: wechat:<user_id>`, including files sent with its `path` parameter.
- Cron tasks whose `chat_id` is `wechat:<user_id>`.
- Heartbeat notifications: when heartbeat is enabled, they go to `owner_user_ids`, or else to the users the plugin has recorded as having messaged the bot (on WeChat, only the user who scanned the QR code).

WeChat users are stored as `wechat_user:<user_id>`.

## Embedding

`integration.Runtime.NewWeChatBot(WeChatOptions{BotToken, BotID, BaseURL})` runs the same built-in plugin with the bot it is given.

## Current limits

- Private chats only; no groups.
- Voice messages are read through WeChat's transcript only; the SILK audio of an untranscribed one is saved but not converted.
- Messages to a user who has not written since the runtime started cannot be sent.
- No streaming: the answer is sent when it is complete.
