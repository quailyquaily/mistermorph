# channel-lark (`lark`)

Built-in JavaScript channel plugin implementing the Lark / Feishu long connection + Open API on `moejs`:

- Long connection over `host.openWebSocket`: the endpoint from `POST /callback/ws/endpoint`, binary Protobuf frames (`pbbp2.Frame`) encoded and decoded in the module itself, ping frames at the interval the server gives, reassembly of events split over several frames, an answer (`{"code":200}`) to every event within Feishu's three seconds, and reconnects with backoff
- `im.message.receive_v1`: direct chats (`p2p`) and group chats (`strict`, `smart`, and `talkative` addressing modes), `text`, `post`, `image`, `file`, `audio` and `media` messages, mentions, replies to the bot's own messages, and deduplication by event ID
- `card.action.trigger`: the buttons of the approval and `ask_user` cards
- A chat allowlist (`allowed_chat_ids`)
- Markdown replies as interactive cards (plain text when a card is refused), live streaming and edits (`PATCH` / `PUT /im/v1/messages/:id`), deletes, and reactions (`/im/v1/messages/:id/reactions`)
- Attachment downloads (`/im/v1/messages/:id/resources/:key`), image / OPUS voice / file uploads (`/im/v1/images`, `/im/v1/files`), and proactive messaging (`lark:<chat_id>`, `lark_user:<open_id>`)
- A tenant access token kept in memory and renewed before it expires or when the Open API refuses it

No webhook, public URL, verification token or encrypt key is needed: enable **long connection** event delivery for the app in the developer console, and subscribe it to `im.message.receive_v1` (and `card.action.trigger` for the buttons).

## Quick Run

```bash
LARK_APP_ID="cli_..." LARK_APP_SECRET="..." morph plugins channel lark
```

`morph lark` runs the same plugin and keeps the flags, the `lark.*` config keys and the `MISTER_MORPH_LARK_APP_ID` / `MISTER_MORPH_LARK_APP_SECRET` variables of the Go runtime it replaced; see `docs/channels/lark.md`.

## Settings

| Key | Environment | Notes |
| --- | --- | --- |
| `app_id` | `LARK_APP_ID` | Required. |
| `app_secret` | `LARK_APP_SECRET` | Required; kept as a secret. |
| `group_trigger_mode` | | `strict` (default), `smart` or `talkative`. |
| `allowed_chat_ids` | | Comma-separated chat IDs (`oc_...`); empty allows every chat. |
| `owner_user_ids` | | Comma-separated open IDs (`ou_...`) that may approve guarded tool calls and receive heartbeat notes. |
| `base_url` | | `https://open.feishu.cn/open-apis` by default; `https://open.larksuite.com/open-apis` for Lark outside China. |

## Notes

- `send_voice` uploads the file as OPUS audio, which is the only audio Feishu plays as a voice message.
- Reactions take a Feishu `emoji_type` (`THUMBSUP`, `OK`, `DONE`, ...); common Unicode emoji and names are mapped to one.
- The IDs of the messages the bot sent are kept in the plugin's storage so a reply to one of them is recognised after a restart.
