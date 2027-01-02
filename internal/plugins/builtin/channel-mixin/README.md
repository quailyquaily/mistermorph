# channel-mixin (`mixin`)

Built-in JavaScript channel plugin implementing a Mixin Messenger bot on `moejs`: the Blaze WebSocket for what comes in, the Mixin HTTP API for what goes out.

- Blaze over `Mixin-Blaze-1` with gzipped JSON in binary frames: `LIST_PENDING_MESSAGES` when the connection opens (and again every 25 s as a liveness check, since the host has no WebSocket ping), `ACKNOWLEDGE_MESSAGE_RECEIPT` once the agent took a message, reconnects
- Every request signed with a per-request EdDSA JWT made with the bot's session key
- Encrypted-only inbound (`ENCRYPTED_*`): `TEXT`, `POST`, `IMAGE`, `STICKER`, `DATA`, `AUDIO` and `VIDEO` are read (a sticker as a picture, fetched with `GET /stickers/<sticker_id>`); other `ENCRYPTED_*` kinds are reported as unsupported (a human sender is told so). Inbound `PLAIN_*` message bodies are never decoded or delivered to the agent: human senders receive a directed `APP_CARD` (`mixin://apps/<app_id>`) asking them to open the bot and send their message again, while bot `PLAIN_*` senders are ignored (and failed sender lookups or card sends stay unacknowledged so Blaze redelivers them)
- End-to-end encrypted outbound (`ENCRYPTED_*` only for text and media): one copy for each recipient, sealed for each of their device sessions (`POST /sessions/fetch`), sealed again once when Mixin answers `FAILED` with the recipient's current sessions; recipients without valid device sessions error instead of downgrading to `PLAIN_*` (only `APP_CARD` and `APP_BUTTON_GROUP` use `POST /messages`)
- Direct conversations and groups (`strict`, `smart` and `talkative` addressing modes); in `strict` a group message is answered when it mentions `@<bot Mixin ID>` or quotes a message of the bot
- Conversation allowlist; `/id` is answered in any conversation, so its ID can be found and allowed
- Approvals for guarded tool calls: the request as text and an `APP_BUTTON_GROUP` with **Approve** / **Deny** buttons (`input:/approve <id>`, `input:/deny <id>`); a press by anybody but the person who asked for the task, or in another conversation, is refused and leaves the request open
- Attachment downloads (`fetchMedia`, images up to 5 MiB) and uploads (`POST /attachments`, then a `PUT` to the address Mixin gives): a picture as `IMAGE` when the runtime could read its size (PNG, JPEG or GIF; a file otherwise), a voice message as `AUDIO`, anything else as `DATA`; a caption follows as a message that quotes the file
- Proactive messaging: `mixin:<uuid>` (a conversation when Mixin knows one by that ID, else a user), `mixin:user:<uuid>`, `mixin:conversation:<uuid>`, and `mixin:@<Mixin ID>` (looked up with `GET /search`); heartbeat notes go to `owner_user_ids`, or to the allowed conversations when there are no owners

## Settings

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `keystore_json` | secret, required | `""` | The bot's keystore as JSON: `app_id` (or `client_id`), `session_id`, `session_private_key` (or `private_key`). Reads `MIXIN_KEYSTORE_JSON` when unset. |
| `group_trigger_mode` | select | `strict` | `strict`, `smart` or `talkative`. |
| `allowed_conversation_ids` | string | `""` | Conversation UUIDs, separated by commas or new lines; empty allows every conversation. |
| `owner_user_ids` | string | `""` | User UUIDs or Mixin IDs of the agent's owners. |
| `api_base_url` | string | `https://api.mixin.one` | Address of the Mixin API. |
| `blaze_url` | string | `wss://blaze.mixin.one/` | Address of the Blaze WebSocket. |

## Quick Run

```bash
MIXIN_KEYSTORE_JSON="$(cat ./secrets/mixin-keystore.json)" morph plugins channel mixin
```

`morph mixin` runs the same plugin and keeps the flags and the `mixin.*` config keys of the Go runtime it replaced; see `docs/channels/mixin.md`.

## Settings of the Go runtime

A setting the plugin has no value of its own for is taken from where the Go runtime read it (`internal/mixinlegacy`):

- the keystore: `mixin.keystore_file` or `MISTER_MORPH_MIXIN_KEYSTORE_FILE` (a relative path is taken from the folder of the config file; on Unix a file that group or others can read is refused), or the keystore itself in `MISTER_MORPH_MIXIN_KEYSTORE_JSON`
- `mixin.allowed_conversation_ids`
- `mixin.task_timeout`, `mixin.max_concurrency` and `mixin.serve_listen`, which configure the run and not the plugin

The plugin's own variable is `MIXIN_KEYSTORE_JSON`, not `MISTER_MORPH_MIXIN_KEYSTORE_JSON`: a plugin manifest may not declare an environment variable that starts with `MISTER_MORPH_`. The `MISTER_MORPH_MIXIN_*` names are read by the legacy fallback only.

## Changes from the Go runtime

- Group messages follow `group_trigger_mode`. The Go runtime answered every group message it received.
- Approvals have buttons; the text commands `/approve <id>` and `/deny <id>` still work. As before, only the person who asked for the task decides them.
- Stickers (`ENCRYPTED_STICKER`) are read, as pictures. The Go runtime reported them as unsupported.
- Deterministic UUIDs for each recipient's copy of a group message and for the `APP_CARD` sent to a `PLAIN_*` sender are derived with MD5 (version 3 style UUIDs), not SHA-1.
- Inbound images are still limited to 5 MiB.
