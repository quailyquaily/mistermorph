# WhatsApp

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for WhatsApp (`channel-whatsapp`, channel ID `whatsapp`). It speaks WhatsApp's Agent Platform (v1): an agent created in WhatsApp chats privately with the person who created it; the plugin long-polls the agent's updates and sends replies over HTTPS. There is no webhook to host.

This is not the Cloud API for business numbers, and not a linked WhatsApp Web device: the agent has no phone number of its own and does not join groups.

## Create the agent

1. In WhatsApp, create an agent (Settings → Agents).
2. Open the chat with the agent, then **Chat info → API key**, and copy the key.
3. Keep the key out of the repository. Save it in Console (**Settings › Channels › WhatsApp**, stored encrypted in plugin config) or pass `WHATSAPP_API_TOKEN` in the environment.

## Plugin configuration

Configure `channel-whatsapp` in Console (**Settings › Channels › WhatsApp**), via `morph plugins config channel-whatsapp set <key>=<value>`, or via `--set <key>=<value>`:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `api_token` | secret | `""` | The agent's API key (falls back to `WHATSAPP_API_TOKEN`). |
| `owner_user_ids` | string | `""` | Comma- or newline-separated WhatsApp user IDs treated as the owner; heartbeat notifications go to them. Empty: notifications go to whoever has written to the agent. |
| `base_url` | string | `https://api.whatsapp.com/agent/v1` | Agent Platform base URL. |

There is no allowlist: the platform only delivers messages from the agent's creator.

### Settings from before the plugin

WhatsApp used to be a Go runtime configured under `whatsapp.*`. Those settings keep working:

- `whatsapp.api_token` and `MISTER_MORPH_WHATSAPP_API_TOKEN` are used when the plugin has no API key of its own. Console shows the key as set; saving a key in the WhatsApp pane stores it in the plugin's config, which then wins.
- `whatsapp.task_timeout` and `whatsapp.max_concurrency` apply to `morph whatsapp` and to the Console runtime; `whatsapp.serve_listen` applies to `morph whatsapp`.
- `"whatsapp"` in `console.managed_runtimes` is read as `"plugin:whatsapp"`.

The conversation history of the Go runtime is not carried over (its conversations were keyed `whatsapp:<agent_id>:<user_id>`); contacts are.

## Run inside Console

In Console, open **Settings › Channels › WhatsApp**, save the API key, then turn on **Run in Console** (which adds `"plugin:whatsapp"` to `console.managed_runtimes`). The runtime shares the Console task store, and the Runtime page shows its connection status.

## Run standalone from the CLI

```bash
WHATSAPP_API_TOKEN="..." morph whatsapp
```

`morph whatsapp` runs the built-in plugin; `morph plugins channel whatsapp` is the same with the generic flags. `morph whatsapp` keeps its own:

```text
--whatsapp-api-token
--whatsapp-task-timeout
--whatsapp-max-concurrency
```

To expose the standard remote Runtime API, set `whatsapp.serve_listen` (or `--serve-listen` on `morph plugins channel whatsapp`) and `server.auth_token`. The API base path is `/runtime`.

Only one process may poll an agent at a time. Do not run the same agent inside Console and as a separate process: WhatsApp hands the updates to the newer poller, and the older one stops polling, reports `disconnected`, and tries again after a minute.

## Behavior

- Every message starts a task; the answer quotes the message it answers. The conversation is keyed `whatsapp:<user_id>`.
- Answers use WhatsApp formatting (`*bold*`, `_italic_`, `~strikethrough~`, ```` ``` ```` for monospace), not Markdown. Answers longer than 4,096 characters are split.
- Images and stickers are downloaded to `file_cache_dir/whatsapp/` and given to the model, with the caption as the message text. Voice notes and audio are transcribed when `llm.routes.transcription` is set. Documents and videos are saved there too and named in the message. Reactions are ignored; a message of a kind the plugin cannot read is answered with a short notice.
- A media download is looked up with `GET /media/{id}`, limited by kind (5 MB for an image, 500 KB for a sticker, 16 MB otherwise) and checked against its SHA-256. The API key is sent only to the API's own host and to WhatsApp's media hosts (`whatsapp.com`, `whatsapp.net`, `fbsbx.com`, over HTTPS); a download anywhere else is refused.
- The agent can send files under `file_cache_dir`: `send_file` as a document, `send_photo` as an image (JPEG or PNG; anything else goes as a document), `send_voice` as audio. Uploads are limited to 16 MB. A caption over 1,024 characters is sent first as a text message.
- Commands work as typed text: `/help`, `/models`, `/skills`, `/clear`, `/stop`, `/id`, `/approve <id>`, `/deny <id>`.
- No "typing…" indicator: the platform only offers it together with a read receipt.

The platform allows about 15 polls, 12 sends, and 12 calls to each media method a minute; the plugin waits rather than exceed them. A send WhatsApp does not accept for delivery (error `131016`) or refuses for rate is tried up to three times and then fails where the caller sees it; a send whose outcome is unknown (a server error or timeout) is not retried, so a message is never sent twice.

## Restarts and a rejected key

The plugin keeps the poll offset in its storage (`channel_state.json` in the plugin's data directory), so a restart goes on where the last run stopped. Messages older than 24 hours when the channel starts are skipped; they only move the offset on. A different API key starts from that agent's beginning.

When WhatsApp rejects the key, the plugin stops polling and reports `reauth_needed`; the Runtime page shows it. Copy a new key from Chat info and save it in Console (the Console runtime restarts with it), or update the environment and restart `morph whatsapp`.

## Heartbeat, cron and contacts

Messages sent outside a reply go through the runtime in the same process (`morph whatsapp`, or the Console runtime), so they share its rate limit:

- `contacts_send` to a `whatsapp_user:<user_id>` contact, or with `chat_id: whatsapp:<user_id>`, including files sent with its `path` parameter.
- Cron tasks whose `chat_id` is `whatsapp:<user_id>`.
- Heartbeat notifications go to `owner_user_ids`, or, when that is empty, to whoever has written to the agent (remembered in the plugin's storage across restarts).

WhatsApp users are stored as `whatsapp_user:<user_id>`. Send `/id` to see the IDs.

## Current limits

- One private chat with the agent's creator; no groups.
- No streaming: the answer is sent when it is complete.
- Messages are never edited; reactions are neither read nor sent.
