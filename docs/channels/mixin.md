# Mixin Messenger

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for Mixin Messenger (`channel-mixin`, channel ID `mixin`). It runs a Mixin bot in private conversations and groups: messages arrive over the Mixin Blaze WebSocket and replies go out through the Mixin Messenger API, end-to-end encrypted.

The channel handles messages only. It does not read assets, transfer funds, or use the wallet fields in a Mixin keystore.

## 1. Create the bot

1. Create an Application in Mixin Developer Dashboard.
2. Download its Ed25519 keystore JSON.
3. Keep the keystore outside the repository.

The plugin reads `app_id`, `session_id`, and `session_private_key` from current Dashboard keystores. It also accepts the older names `client_id` and `private_key`. It ignores PIN, server public key, and wallet fields.

## 2. Plugin Configuration

Configure `channel-mixin` in Console (**Settings › Channels › Mixin**), via `morph plugins config channel-mixin set <key>=<value>`, or via the environment:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `keystore_json` | secret, required | `""` | The bot's keystore, pasted as JSON (reads `MIXIN_KEYSTORE_JSON` when unset). |
| `group_trigger_mode` | select | `"strict"` | Group trigger policy: `strict` (mentions of the bot's Mixin ID and replies to the bot), `smart` (LLM addressing), or `talkative` (LLM addressing + interjections). |
| `allowed_conversation_ids` | string | `""` | Comma- or newline-separated conversation UUIDs (empty allows every conversation the bot is in). |
| `owner_user_ids` | string | `""` | Comma- or newline-separated user UUIDs or Mixin IDs (the number on a profile) treated as agent owners and heartbeat notification recipients. |
| `api_base_url` | string | `https://api.mixin.one` | Address of the Mixin API. |
| `blaze_url` | string | `wss://blaze.mixin.one/` | Address of the Blaze WebSocket. |

To find a conversation's UUID, send `/id` in it (in a group, together with a mention of the bot). `/id` is answered even in a conversation that is not allowed.

### Legacy `mixin.*` Backward Compatibility

Config files and environment variables from the earlier Go runtime continue to work for each `channel-mixin` setting that has no value of its own, in this order:

1. the `channel-mixin` saved plugin setting, or `MIXIN_KEYSTORE_JSON`
2. `mixin.*` in `config.yaml`: `keystore_file` (and `allowed_conversation_ids`)
3. `MISTER_MORPH_MIXIN_KEYSTORE_FILE`, or the keystore itself in `MISTER_MORPH_MIXIN_KEYSTORE_JSON`

```yaml
mixin:
  keystore_file: "./secrets/mixin-keystore.json"
  allowed_conversation_ids: []
  task_timeout: "0s"
  max_concurrency: 8
  serve_listen: ""
```

A relative `keystore_file` is resolved from the directory containing `config.yaml`, or from the state folder when the config is in `agent.db`. Importing `~/.morph/config.yaml` into the `agent.db` of another state folder rewrites a relative `keystore_file` as the absolute path it pointed at. On Unix, run `chmod 600 <keystore>`: a keystore file readable by group or other users is refused, and the channel is then reported as not configured (`morph mixin` says why).

Console **Settings › Channels › Mixin** shows the values these keys give until others are saved there.

The runtime keys `mixin.task_timeout`, `mixin.max_concurrency`, and `mixin.serve_listen` continue to apply to `morph mixin` and to Console's managed `plugin:mixin` runner.

The plugin's own environment variable is `MIXIN_KEYSTORE_JSON`, not `MISTER_MORPH_MIXIN_KEYSTORE_JSON`: a plugin may not declare a variable that starts with `MISTER_MORPH_`. The `MISTER_MORPH_MIXIN_*` names are read by the legacy fallback only.

## 3. Run Inside Console or Standalone

### Console

Open **Settings › Channels › Mixin**, save the keystore, and turn on **Run in Console** (which records `"plugin:mixin"` in `console.managed_runtimes`; a legacy `"mixin"` entry starts the same plugin). The channel then shares the Console task store and does not appear as a separate endpoint.

Do not start the same bot both in Console and as a separate process. Both would consume the same Blaze message stream.

### Standalone CLI

`morph mixin` runs the built-in `channel-mixin` plugin and keeps the flags of the Go runtime:

```bash
morph mixin --mixin-keystore-file ./secrets/mixin-keystore.json
```

```text
--mixin-keystore-file
--mixin-allowed-conversation-id
--mixin-task-timeout
--mixin-max-concurrency
```

Or use the generic plugin channel runner:

```bash
MIXIN_KEYSTORE_JSON="$(cat ./secrets/mixin-keystore.json)" morph plugins channel mixin --set group_trigger_mode=smart
```

To expose the standard remote Runtime API, set a listen address and a server token:

```yaml
server:
  auth_token: "${MISTER_MORPH_SERVER_AUTH_TOKEN}"

mixin:
  serve_listen: "127.0.0.1:8792"
```

The API base path is `/runtime`.

Without a keystore the channel reports `not_configured` and waits for one. A keystore that is set and cannot be used (not a JSON object, a missing or malformed `app_id`, `session_id`, or private key) is an error: the channel goes `offline` with `Mixin keystore is invalid: …`, which names the field and never a value of the keystore, and `morph mixin` and `morph plugins channel mixin` exit with that error.

## 4. Private conversations and groups

Private messages trigger a task directly.

The official Mixin Messenger client sends readable group messages to a bot only when the text explicitly mentions it, so ordinary group traffic does not reach Morph. With `group_trigger_mode: strict` (the default) a group message is answered when it mentions `@<bot_mixin_id>` or quotes one of the bot's messages; `smart` and `talkative` let the addressing model decide for every group message the bot receives.

Mixin group commands must include the bot mention so that multiple bots do not answer the same command:

```text
@7000123456 /id
@7000123456 /models
@7000123456 /stop
```

Private conversations can use commands without the mention.

## 5. Encryption

Normal message and attachment traffic is strictly end-to-end encrypted (`ENCRYPTED_*`). Inbound `ENCRYPTED_*` messages are opened with the bot's session key, and outbound text and media messages are sent as one `ENCRYPTED_*` copy per recipient via `POST /encrypted_messages`, sealed for each of the recipient's device sessions (`POST /sessions/fetch`). When Mixin reports that a recipient's sessions changed (`FAILED`), the message is sealed again once for the updated sessions. If a recipient has no valid encrypted device sessions, sending fails with an error rather than downgrading to `PLAIN_*`.

In Mixin Messenger, a human user who has not opened the bot's profile page yet to initialize an encrypted session sends `PLAIN_*` messages. Morph never decodes `PLAIN_*` message bodies or delivers them to the agent. Instead, it verifies the sender via `GET /users/<user_id>`, ignores bot senders, and replies to human senders (even in conversations outside `allowed_conversation_ids`) with a directed `APP_CARD` pointing to `mixin://apps/<app_id>` ("Open this bot and send your message again."). If the sender lookup or card send fails, the message is left unacknowledged so Blaze redelivers it. Only `APP_CARD` and `APP_BUTTON_GROUP` messages use `POST /messages`, since Mixin does not encrypt `APP_*` categories.

## 6. Files and approvals

The channel accepts text, posts, images and stickers (up to 5 MiB), files, videos (as files), and voice messages; attachments are downloaded into `file_cache_dir`. A sticker is given to the agent as a picture: its image is looked up with `GET /stickers/<sticker_id>` (an animated Lottie sticker is not a picture; the agent is only told that a sticker was sent). Cards, locations, and other kinds do not enter the agent prompt; their sender is told the bot cannot read that kind of message.

The following tools are available inside a Mixin task:

```text
send_file
send_photo
send_voice
```

A picture is sent as an image when it is a PNG, JPEG, or GIF whose size could be read, and as a file otherwise. Mixin has no captions: a caption follows as a message of its own.

When a tool needs approval, the bot sends the request and two buttons, **Approve** and **Deny**. A press types the command in the presser's name; the commands can also be typed:

```text
/approve <approval_id>
/deny <approval_id>
```

In a group, include the bot mention before a typed command. Only the person whose message started the task can approve or deny it: a press or command from another member of the group, or in another conversation than the one the request was made in, is refused and the request stays open.

## 7. Contacts

Mixin users are stored as `mixin:<user_uuid>`, with their public Mixin ID and the conversations they were met in. Conversations are referenced as `mixin:<conversation_uuid>`. While the channel runs, `contacts_send` goes through it and also accepts `mixin:@<mixin_id>`, which the channel looks up. Without a running channel (a one-shot `morph run`), `contacts_send` calls the Mixin API directly with the same keystore and needs a UUID.

## Current limits

- Mixin does not provide the typing, message editing, thread/topic, or reaction behavior used by some other channels.
- Bots cannot read ordinary group traffic. Group messages must explicitly mention the bot.
- Wallet messages and payment events do not enter the agent prompt.
- The channel has been tested against a mock of the Mixin API and Blaze, not against a live bot account.

## Changes from the Go runtime

- Group messages follow `group_trigger_mode`; the Go runtime had no trigger mode.
- Approvals have buttons.
- Encrypted stickers (`ENCRYPTED_STICKER`) are read, as pictures. The Go runtime answered that it could not read them.
- Deterministic UUIDs for per-recipient group copies and `PLAIN_*` guidance `APP_CARD` replies use MD5 rather than SHA-1.
- The sender's avatar is no longer copied to the contact's profile image.
