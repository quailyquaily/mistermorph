# Lark / Feishu

Mister Morph can run as a Lark or Feishu bot in private and group chats. It receives inbound events over the official SDK WebSocket long connection (`im.message.receive_v1`) and replies through the Lark/Feishu IM API. There is no public webhook URL, `verification_token`, or `encrypt_key` to configure.

## 1. Create and Configure the App

Feishu (China) and Lark (Global) share the same API shape and runtime, with separate developer consoles and base URLs:

1. Open the developer console for your tenant:
   - Feishu CN: `https://open.feishu.cn/app`
   - Lark Global: `https://open.larksuite.com/app`
2. Create a custom (self-built) app and copy its credentials:
   - **App ID** -> `lark.app_id` (or `MISTER_MORPH_LARK_APP_ID`)
   - **App Secret** -> `lark.app_secret` (or `MISTER_MORPH_LARK_APP_SECRET`)
3. Enable the **Bot** capability for the app.
4. Under **Events & Callbacks**, choose **Long Connection** (WebSocket) mode and subscribe to:
   - `im.message.receive_v1`
5. Under **Permissions & Scopes**, grant the permissions required by your tenant:
   - Send and reply as bot (`im:message` / `im:message:send_as_bot`)
   - Read group and private messages (`im:message.group_msg:readonly` and the tenant's P2P message read permission)
   - Download/upload message images and files (`im:resource`, needed for multimodal image input and file tools)
   - Message reactions (needed for `message_react`)
   - Contact profile visibility (optional, used to asynchronously cache sender profile photos by `open_id`)
6. Publish a new app version, install or refresh it in the tenant, and add the bot to target group chats or open a private chat with it.

## 2. Configuration

```yaml
lark:
  # Feishu CN default; set https://open.larksuite.com/open-apis for Lark Global.
  base_url: "https://open.feishu.cn/open-apis"
  app_id: ""                      # or MISTER_MORPH_LARK_APP_ID
  app_secret: ""                  # or MISTER_MORPH_LARK_APP_SECRET
  allowed_chat_ids: []            # empty allows every chat the bot receives
  group_trigger_mode: "talkative" # strict | smart | talkative
  record_untriggered: true
  addressing_confidence_threshold: 0.6
  addressing_interject_threshold: 0.6
  task_timeout: "0s"
  max_concurrency: 8
  serve_listen: ""
```

Field notes:
- `base_url`: defaults to `https://open.feishu.cn/open-apis` (Feishu CN); set `https://open.larksuite.com/open-apis` for Lark Global. The WebSocket SDK domain is derived by stripping `/open-apis`. One runtime process serves one app credential set; run two instances if you need both Feishu and Lark.
- `allowed_chat_ids`: when non-empty, messages from unlisted chats are ignored.
- Inbound images (PNG, JPEG, WebP; up to 3 images per message, 5 MiB each) are downloaded under `file_cache_dir/lark/` and passed to image-capable models.

## 3. Start the Runtime

Standalone CLI:

```bash
morph lark \
  --lark-app-id "$MISTER_MORPH_LARK_APP_ID" \
  --lark-app-secret "$MISTER_MORPH_LARK_APP_SECRET"
```

Or run inside Console by adding `"lark"` to `console.managed_runtimes` (or toggling **Run in Console** in Settings → Channels → Lark).

## 4. Routing, Triggers, and Tools

### Identity and Routing

- Conversation key: `lark:<chat_id>` (`private` or `group`)
- Contact identity: `lark_user:<open_id>`
- Proactive / cron delivery target: `chat_id: lark:<chat_id>`

### Trigger Rules

- **Private chats**: always start a task.
- **Group chats**:
  - Explicit trigger when the message carries a mention or starts with `/`.
  - Otherwise evaluated according to `group_trigger_mode` (`strict`, `smart`, or `talkative`).

### Outbound Delivery and Channel Tools

Replies prefer the Lark `reply` API when an inbound `message_id` is present, falling back to `send` for proactive messages.

Task runs on Lark expose four channel tools (paths restricted to `file_cache_dir`):
- `send_file`: upload and send a file message.
- `send_photo`: upload and send an image message.
- `send_voice`: upload and send an OPUS audio message.
- `message_react`: attach a reaction to the triggering `message_id`.

## 5. References

- [Feishu Event Subscription Overview](https://open.feishu.cn/document/server-docs/event-subscription-guide/overview)
- [Feishu Receive Message Event (`im.message.receive_v1`)](https://open.feishu.cn/document/server-docs/im-v1/message/events/receive)
- [Feishu Send Message](https://open.feishu.cn/document/server-docs/im-v1/message/create) & [Reply Message](https://open.feishu.cn/document/server-docs/im-v1/message/reply)
- [Official Go SDK WebSocket Client (`oapi-sdk-go/ws`)](https://github.com/larksuite/oapi-sdk-go/tree/v3_main/ws)
- [Lark Global Developer Portal](https://open.larksuite.com/)
