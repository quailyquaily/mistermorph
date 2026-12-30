# LINE

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for LINE (`channel-line`, channel ID `line`). It speaks the LINE Messaging API: LINE tells the bot of messages by a signed webhook, and the bot answers over HTTPS.

```text
LINE user / group / room message
        |
        v
LINE Messaging API  --POST-->  /webhooks/channel/line   (Console, `morph line`, or
        |                      checked against           `morph plugins channel line`)
        |                      X-Line-Signature
        |                              |
        |                              v
        |                      channel-line plugin  -->  agent task
        |                              |
        +<-- reply (the event's reply token), else push --+
```

## Create the channel in the LINE Developers Console

1. **Create a Messaging API channel**: open the LINE Developers Console, create or select a Provider, and create a `Messaging API` channel (not LIFF-only).
2. **Copy the channel secret** from **Basic settings**.
3. **Issue a channel access token** (long-lived) under **Messaging API**.
4. **Start the channel** (see [Run inside Console](#run-inside-console) or [Run standalone from the CLI](#run-standalone-from-the-cli)) and make its webhook reachable over public HTTPS, which LINE requires. For a local test, `ngrok http 18080` gives a public address for `morph line`.
5. **Set the webhook URL** under **Messaging API** to `https://<your host>/webhooks/channel/line`, turn on **Use webhook**, and press **Verify**.
6. **Allow group chats** if the bot is to be invited to groups: turn on **Allow bot to join group chats** (with it off, the bot leaves a group as soon as it is invited).
7. Turn off the channel's **Auto-reply messages**, or LINE answers beside the agent.

Keep the token and the secret out of the repository. Save them in Console (**Settings › Channels › LINE**, stored encrypted in the plugin's config) or pass `LINE_CHANNEL_ACCESS_TOKEN` and `LINE_CHANNEL_SECRET` in the environment.

## Plugin configuration

Configure `channel-line` in Console (**Settings › Channels › LINE**), via `morph plugins config channel-line set <key>=<value>`, or via `--set <key>=<value>`:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `channel_access_token` | secret | `""` | Channel access token (falls back to `LINE_CHANNEL_ACCESS_TOKEN`). Required. |
| `channel_secret` | secret | `""` | Channel secret every webhook request is checked against (falls back to `LINE_CHANNEL_SECRET`). Required. |
| `group_trigger_mode` | select | `strict` | `strict`: only mentions of the bot and `/` commands in groups and rooms. `smart`: every group message goes through the addressing LLM, which must find it addressed to the bot. `talkative`: the addressing LLM may also let the bot join in. |
| `allowed_group_ids` | string | `""` | Group and room IDs, separated by commas or new lines. Empty allows every group and room the bot is in. Chats with one user are never filtered by it. |
| `owner_user_ids` | string | `""` | LINE user IDs (`U…`) treated as the owner in their direct chat; heartbeat notifications go to them. |
| `base_url` | string | `https://api.line.me` | Messaging API endpoint. |
| `data_base_url` | string | `https://api-data.line.me` | Endpoint images and audio are downloaded from. |

The group trigger thresholds and the journal switch are the config's: `line.addressing_confidence_threshold`, `line.addressing_interject_threshold` and `line.record_untriggered` (shown in the LINE pane under the plugin's fields).

### Settings from before the plugin

LINE used to be a Go runtime configured under `line.*`. Those settings keep working:

- `line.channel_access_token` and `line.channel_secret`, and `MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN` and `MISTER_MORPH_LINE_CHANNEL_SECRET`, are used for each credential the plugin has none of its own for. Console shows them as set; saving a credential in the LINE pane stores it in the plugin's config, which then wins.
- `line.allowed_group_ids` and `line.base_url` stand in for the plugin's `allowed_group_ids` and `base_url` when those are not set. A `line.base_url` other than LINE's own is used for content downloads too, as it was.
- `line.group_trigger_mode` applies when the plugin's `group_trigger_mode` is not set and either the channel still runs on the config's `line.channel_access_token` or the mode is written in the config (or given as `MISTER_MORPH_LINE_GROUP_TRIGGER_MODE`). A LINE channel set up in the plugin alone, or by `MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN` and `MISTER_MORPH_LINE_CHANNEL_SECRET` alone, starts in `strict`.
- `line.task_timeout` and `line.max_concurrency` apply to `morph line` and to the Console runtime; `line.serve_listen`, `line.webhook_listen` and `line.webhook_path` apply to `morph line`.
- `"line"` in `console.managed_runtimes` is read as `"plugin:line"`.

Console no longer has LINE fields of its own: it neither writes nor clears the `line.*` keys.

## Run inside Console

In Console, open **Settings › Channels › LINE**, save the channel access token and the channel secret, then turn on **Run in Console** (which adds `"plugin:line"` to `console.managed_runtimes`). The pane shows the webhook path, `/webhooks/channel/line`: the webhook URL to give LINE is the Console's public address followed by it. The Console serves that path without a sign-in; the plugin checks each request's signature itself.

The runtime shares the Console task store, and the Runtime page shows its connection status.

## Run standalone from the CLI

```bash
LINE_CHANNEL_ACCESS_TOKEN="..." LINE_CHANNEL_SECRET="..." morph line
```

`morph line` runs the built-in plugin and serves its webhook on `--line-webhook-listen` (default `127.0.0.1:18080`) at two paths: `/webhooks/channel/line`, and `--line-webhook-path` (default `/line/webhook`), the path of the Go runtime, so a webhook URL or a reverse proxy set up before keeps working. It keeps the flags of old:

```text
--line-channel-access-token
--line-channel-secret
--line-allowed-group-id
--line-group-trigger-mode
--line-addressing-confidence-threshold
--line-addressing-interject-threshold
--line-task-timeout
--line-max-concurrency
--line-base-url
--line-webhook-listen
--line-webhook-path
--inspect-prompt
--inspect-request
```

`morph plugins channel line --webhook-listen 127.0.0.1:18080` is the same with the generic flags, and serves `/webhooks/channel/line` only.

To expose the standard remote Runtime API, set `line.serve_listen` (or `--serve-listen` on `morph plugins channel line`) and `server.auth_token`. The API base path is `/runtime`.

## Behavior

- **Webhook**: only `POST` is taken (anything else is answered `405`). The `X-Line-Signature` header must be the base64 HMAC-SHA256 of the request's raw body under the channel secret; the comparison takes the same time whatever differs. A request without a signature, or with a wrong one, is answered `401` and nothing in it is read. A signed body that is not JSON is answered `400`. A signed request is answered `200` at once (LINE's **Verify** sends one with no events) and its events are handled afterwards, in order per chat. An event LINE sends again (same `webhookEventId`) is handled once; events in `standby` mode are left to the module that is active.
- **Messages**: text, images and audio are read, in chats with one user, in groups and in rooms. An image or an audio message is downloaded to `file_cache_dir/line/` when its message is answered (20 MB at most); audio is transcribed when `llm.routes.transcription` is set. When a download fails the message is still delivered, without the file. Stickers, videos, files and locations are not read.
- **Groups and rooms**: a mention of the bot (`mention.mentionees`, by `isSelf` or the bot's user ID) and a message that starts with `/` are addressed to the bot in every mode; the mention itself is taken out of the text. Other messages follow `group_trigger_mode`. A message from a group or room that is not in `allowed_group_ids` is dropped without a reply. A message that quotes one the bot sent since the channel started is addressed to the bot too.
- **Sender names** come from the profile API (or the group's or room's member API) and are remembered; when LINE does not tell a name, the message is delivered without one.
- **Replies** go out with the event's reply token, which costs nothing of the monthly message quota. A reply token is good once and for a short time: when LINE no longer takes it, or the answer has more than one part (answers over 4,500 characters are split), the rest is pushed. A push LINE fails with a server error is sent again, up to three times, under the same `X-Line-Retry-Key`, so a message is never delivered twice.
- **Loading animation**: shown while a task runs in a chat with one user; LINE has none for groups and rooms.
- **Approvals and questions**: a guarded tool call is asked about with **Approve** and **Deny** buttons, and an `ask_user` question with a button for each choice (a Buttons template for up to four short choices, quick replies under a numbered list otherwise). A press comes back as a postback event; only the person who was asked can decide. LINE cannot edit a message, so the buttons stay: a press of **Deny** is answered "Denied.", and a press on a question already answered is told so, both with the press's own reply token. `/approve <id>` and `/deny <id>` work as typed text too.
- **Commands** work as typed text: `/help`, `/models`, `/skills`, `/clear`, `/stop`, `/id`.
- The agent cannot send files or reactions on LINE: replies are text.

## A rejected token

At start, and every 15 minutes after, the plugin asks LINE who the bot is (`GET /v2/bot/info`). While that works the channel is `online` and the Runtime page shows the bot's name. Without a channel access token or channel secret, or when LINE rejects the token (`401`/`403`), the channel is `offline` and says why; it is tried again with a growing delay. Issue a new token in the LINE Developers Console and save it in Console (the Console runtime restarts with it), or update the environment and restart `morph line`.

## Heartbeat, cron and contacts

A message sent outside a reply is pushed, and counts against the channel's monthly quota:

- `contacts_send` to a `line_user:<user_id>` contact, or with `chat_id: line:<group_or_room_id>` for a group or room the contact was met in. Files cannot be sent.
- Cron tasks whose `chat_id` is `line:<chat_id>`.
- Heartbeat notifications, to the users in `owner_user_ids`.

When a LINE channel runs in the same process (`morph line`, or the Console runtime) it does the sending. When none does (a one-shot `morph run`, a Console without LINE turned on), the message is pushed directly with the channel access token: the plugin's own, else `line.channel_access_token`.

## Prompt and request dumps

`morph line --inspect-prompt --inspect-request` writes `dump/prompt_line_YYYYMMDD_HHmmss.md` and `dump/request_line_YYYYMMDD_HHmmss.md`.

## Common problems

- **`401 invalid signature` on the webhook**: the channel secret is not the one of the channel that sends the webhook, or a proxy in between changes the request body.
- **Verify fails in the LINE Developers Console**: the URL does not reach the channel. Check that the path is `/webhooks/channel/line` (or the `--line-webhook-path` of `morph line`), that the channel runs, and that the public address forwards to it.
- **No answer in a group**: in `strict` the bot answers mentions and `/` commands only; check `allowed_group_ids` too.
- **The webhook is answered but nothing is sent**: the channel access token is wrong or revoked (the channel then reports `offline`), or the monthly push quota is used up and the reply token had run out.
