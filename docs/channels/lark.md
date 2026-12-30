# Lark / Feishu

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for Lark and Feishu (`channel-lark`, channel ID `lark`). It receives events over the platform's WebSocket long connection (`im.message.receive_v1`, `card.action.trigger`), speaking its binary Protobuf frame protocol itself, and replies through the IM Open API. There is no public webhook URL, `verification_token`, or `encrypt_key` to configure.

## 1. Create and Configure the App

Feishu (China) and Lark (Global) share the same API shape and runtime, with separate developer consoles and base URLs:

1. Open the developer console for your tenant:
   - Feishu CN: `https://open.feishu.cn/app`
   - Lark Global: `https://open.larksuite.com/app`
2. Create a custom (self-built) app and copy its credentials:
   - **App ID** -> `app_id` on `channel-lark` (env: `LARK_APP_ID`; legacy fallback: `lark.app_id` or `MISTER_MORPH_LARK_APP_ID`)
   - **App Secret** -> `app_secret` on `channel-lark` (env: `LARK_APP_SECRET`; legacy fallback: `lark.app_secret` or `MISTER_MORPH_LARK_APP_SECRET`)
3. Enable the **Bot** capability for the app.
4. Under **Events & Callbacks**, choose **Long Connection** (WebSocket) mode and subscribe to:
   - `im.message.receive_v1`
   - `card.action.trigger` (under **Callbacks**; delivers the **Approve / Deny** and `ask_user` buttons)
5. Under **Permissions & Scopes**, grant the permissions required by your tenant:
   - Send and reply as bot (`im:message` / `im:message:send_as_bot`)
   - Read group and private messages (`im:message.group_msg:readonly` and the tenant's P2P message read permission)
   - Download/upload message images and files (`im:resource`, needed for inbound images, voice and files, and for the file tools)
   - Message reactions (needed for `message_react`)
   - Contact profile visibility (optional, used to show sender names)
6. Publish a new app version, install or refresh it in the tenant, and add the bot to target group chats or open a private chat with it.

## 2. Plugin Configuration

Configure `channel-lark` in Console (**Settings › Channels › Lark / Feishu**), via `morph plugins config channel-lark set <key>=<value>`, or via environment variables:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `app_id` | string | `""` | App ID (`cli_...`; reads `LARK_APP_ID` when unset). |
| `app_secret` | secret | `""` | App Secret (reads `LARK_APP_SECRET` when unset). |
| `group_trigger_mode` | select | `"strict"` | Group trigger policy: `strict` (mentions & replies to the bot), `smart` (LLM addressing), or `talkative` (LLM addressing + interjections). |
| `allowed_chat_ids` | string | `""` | Comma- or newline-separated chat IDs (`oc_...`); messages from other chats are ignored (empty allows every chat the bot receives). |
| `owner_user_ids` | string | `""` | Comma- or newline-separated open IDs (`ou_...`) treated as agent owners and primary heartbeat notification recipients. |
| `base_url` | string | `https://open.feishu.cn/open-apis` | Open API base URL; set `https://open.larksuite.com/open-apis` for Lark Global. The long-connection endpoint is asked of the same host. |

One runtime process serves one app; run two instances if you need both Feishu and Lark.

### Legacy `lark.*` Backward Compatibility

Existing `config.yaml` files and environment variables from the earlier Go runtime continue to work when the corresponding `channel-lark` plugin field is unset, in strict precedence order:

1. `channel-lark` saved plugin setting or `LARK_APP_ID` / `LARK_APP_SECRET`
2. `lark.*` in `config.yaml` (`app_id`, `app_secret`, `allowed_chat_ids`, `group_trigger_mode`, `base_url`)
3. `MISTER_MORPH_LARK_APP_ID` / `MISTER_MORPH_LARK_APP_SECRET`

Console's **Settings › Channels › Lark / Feishu** shows the value each field runs with, including one that comes from a legacy key (the app secret is only listed as set). Changing a field there saves it as a `channel-lark` plugin setting, which then takes precedence; the legacy key itself is left as it is.

Runtime tuning keys under `lark.*` (`lark.task_timeout`, `lark.max_concurrency`, `lark.record_untriggered`, `lark.addressing_confidence_threshold`, `lark.addressing_interject_threshold`, and `lark.serve_listen`) continue to apply to `morph lark` and Console's managed `plugin:lark` runner.

## 3. Run Inside Console or Standalone

### Console

Open **Settings › Channels › Lark / Feishu**, save `app_id` and `app_secret` (and an optional allowlist or `owner_user_ids`), and turn on **Run in Console** (which records `"plugin:lark"` in `console.managed_runtimes`; legacy `"lark"` entries normalize to `"plugin:lark"` automatically).

Do not run the same app in both Console and a standalone CLI process at the same time: the platform delivers each event to only one of an app's open long connections.

### Standalone CLI

`morph lark` runs the built-in `channel-lark` plugin directly while preserving the legacy `--lark-*` flags:

```bash
LARK_APP_ID="cli_..." LARK_APP_SECRET="..." morph lark
```

Or via the generic plugin channel runner:

```bash
morph plugins channel lark --set group_trigger_mode=smart
```

## 4. Routing, Triggers, and Tools

### Identity and Routing

- Conversation key: `lark:<chat_id>` (private or group)
- Contact identity: `lark_user:<open_id>`
- Proactive / cron delivery target: `chat_id: lark:<chat_id>`

### Trigger Rules

- **Private chats**: always start a task.
- **Group chats**:
  - Explicit trigger when the message mentions the bot or replies to one of its messages.
  - Otherwise evaluated according to `group_trigger_mode` (`strict`, `smart`, or `talkative`).

### Inbound Messages

`text`, `post` (rich text), `image`, `file`, `audio`, and `media` messages are read. Images, voice clips and files up to 20 MiB are downloaded under `file_cache_dir` and passed to the agent (images to image-capable models). Each event is answered within the platform's three seconds and deduplicated by event ID, so a redelivery starts no second task.

### Outbound Delivery and Channel Tools

Replies are sent as interactive cards (Markdown), streamed by editing the card in place, and fall back to plain text when the platform refuses a card. They use the `reply` API when an inbound `message_id` is present, falling back to `send` for proactive messages.

Task runs on Lark expose these channel tools (paths restricted to `file_cache_dir`):
- `send_file`: upload and send a file message.
- `send_photo`: upload and send an image message.
- `send_voice`: upload and send an OPUS audio message.
- `message_react`: attach a reaction to the triggering `message_id` (a Feishu `emoji_type` such as `THUMBSUP`; common Unicode emoji are mapped).
- `ask_user`: ask a question with choice buttons on a card.

Guarded tool calls show **Approve / Deny** buttons on a card in the chat that asked; the runtime decides whose press counts (the owners in `owner_user_ids`), and the card is updated in place once answered.

### Contacts and Heartbeat Notifications

Contacts use `lark_user:<open_id>` for people and `lark:<chat_id>` for chats. When Lark is active in-process, `contacts_send` routes live through the plugin; one-shot `morph run` invocations fall back to the IM Open API with the same credentials. Heartbeat notifications target `owner_user_ids` when configured, falling back to `allowed_chat_ids`.

## 5. References

- [Feishu Event Subscription Overview](https://open.feishu.cn/document/server-docs/event-subscription-guide/overview)
- [Feishu Receive Message Event (`im.message.receive_v1`)](https://open.feishu.cn/document/server-docs/im-v1/message/events/receive)
- [Feishu Send Message](https://open.feishu.cn/document/server-docs/im-v1/message/create) & [Reply Message](https://open.feishu.cn/document/server-docs/im-v1/message/reply)
- [Official Go SDK WebSocket Client (`oapi-sdk-go/ws`)](https://github.com/larksuite/oapi-sdk-go/tree/v3_main/ws), the reference for the long-connection frame protocol the plugin implements
- [Lark Global Developer Portal](https://open.larksuite.com/)
