# LINE Setup and Configuration

This document explains how to configure `morph line` end-to-end.

Current runtime capability:
- Webhook ingress with signature verification (`X-Line-Signature`)
- Text message handling for group and private chats
- Image message handling (download to cache + multimodal parts)
- Main agent execution (`runLineTask`)
- Group trigger modes: `strict | smart | talkative`
- No `message_react` tool in LINE runtime (LINE responses are text-only)
- Outbound delivery with `reply` first, fallback to `push` when reply token is invalid/expired
- Asynchronous Contact profile image refresh from the user or group/room member profile visible to the Bot

Contact profile image lookup runs after an authorized sender is observed and does not delay webhook handling. A missing or inaccessible profile image leaves the Contact usable and Console displays an initial fallback.

## Runtime Architecture (ASCII)

```text
LINE user/group message
        |
        v
LINE Messaging API webhook
        |
        v
line runtime HTTP handler
(verify signature + normalize event)
        |
        v
line inbound adapter
        |
        v
inproc bus (topic: chat.message, inbound)
        |
        v
line runtime dispatcher
(per-conversation worker queue)
        |
        v
runLineTask
(trigger decision -> prompt build -> agent.Engine)
        |
        v
inproc bus (topic: chat.message, outbound)
        |
        v
line delivery adapter
  |- reply (when replyToken is valid)
  `- push  (fallback on token missing/expired/invalid)
        |
        v
LINE Messaging API send
```

## 1. LINE Console Step-by-Step (Do This First)

Follow this sequence in the LINE Developers Console to prepare credentials and verify your webhook:

1. **Create a LINE Messaging API channel**: open the LINE Developers Console, create or select a Provider, and create a `Messaging API` channel (not LIFF-only).
2. **Copy the Channel secret**: open **Basic settings**, copy **Channel secret**, and map it to `line.channel_secret` (or `MISTER_MORPH_LINE_CHANNEL_SECRET`).
3. **Issue a Channel access token**: open **Messaging API**, issue a long-lived **Channel access token**, and map it to `line.channel_access_token` (or `MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN`).
4. **Start `morph line` locally**:
   ```bash
   morph line \
     --line-channel-access-token "$MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN" \
     --line-channel-secret "$MISTER_MORPH_LINE_CHANNEL_SECRET" \
     --line-webhook-listen 127.0.0.1:18080 \
     --line-webhook-path /line/webhook
   ```
5. **Expose the local webhook over public HTTPS** (required by LINE): for example, `ngrok http 18080` produces a public URL such as `https://abc123.ngrok-free.app/line/webhook`.
6. **Verify the webhook in LINE Console**: under **Messaging API**, set **Webhook URL** to your public HTTPS endpoint, enable **Use webhook**, and click **Verify**.
7. **Allow group chats**: under **Messaging API**, enable **Allow bot to join group chats** (when disabled, inviting the bot to a group causes it to leave immediately).
8. **Send a test message**: send a direct message to the bot account and confirm `line_task_enqueued` appears in the runtime logs.

## 2. Required Config

You must set both:
- `line.channel_access_token`
- `line.channel_secret`

You can set them via environment variables:

```bash
export MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN='...'
export MISTER_MORPH_LINE_CHANNEL_SECRET='...'
```

Or in config:

```yaml
line:
  channel_access_token: "..."
  channel_secret: "..."
```

## 3. Recommended Full Config

```yaml
line:
  base_url: "https://api.line.me"
  channel_access_token: "..."
  channel_secret: "..."
  webhook_listen: "127.0.0.1:18080"
  webhook_path: "/line/webhook"
  allowed_group_ids: [] # empty means allow all groups
  group_trigger_mode: "talkative" # strict|smart|talkative
  record_untriggered: true
  addressing_confidence_threshold: 0.6
  addressing_interject_threshold: 0.6
  task_timeout: "0s" # 0 means use top-level timeout
  max_concurrency: 8
  serve_listen: ""
```

Field notes:
- `base_url`: keep default unless you are using a test/mocked LINE API endpoint.
- `webhook_listen`: local bind address for the webhook HTTP server.
- `webhook_path`: must match the path in LINE Console webhook URL.
- `allowed_group_ids`: applies to group chats only; private chats are still accepted.
- image recognition is enabled by default; inbound images are downloaded and attached as multimodal parts.
- `group_trigger_mode`:
  - `strict`: only explicit triggers (mention/command prefix) in groups.
  - `smart`: use addressing LLM and require addressed+confidence.
  - `talkative`: use addressing LLM and allow proactive interjection.

## 4. Group Trigger Rules

In group chats, the LINE runtime treats either of the following as an explicit trigger:
- The bot's user ID appears in `mention_users`.
- The message text starts with `/` (command prefix).

Notes:
- Matching an explicit trigger sends the message straight into the main task run.
- Non-explicit group messages follow `group_trigger_mode` (`strict`, `smart`, or `talkative`).
- `reply-to-bot` is not treated as an explicit trigger on LINE because webhook payloads do not carry a stable reply-target user ID.

## 5. Run Command

```bash
morph line \
  --line-channel-access-token "$MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN" \
  --line-channel-secret "$MISTER_MORPH_LINE_CHANNEL_SECRET" \
  --line-webhook-listen 127.0.0.1:18080 \
  --line-webhook-path /line/webhook
```

If your webhook is exposed through reverse proxy/tunnel:
- public URL should be `https://<public-host>/line/webhook`
- proxy forwards to your local `webhook_listen` address

## 6. How to Verify Configuration

Startup log checks:
- `line_start` appears
- `bot_user_id_present=true` is preferred (used for mention trigger detection)

Inbound checks:
- send a private message to bot, expect `line_task_enqueued`
- send a group message, expect either `line_group_trigger` or `line_group_ignored`

Outbound checks:
- bot replies successfully in chat
- no LINE reaction log should appear (`message_react` is not offered on LINE)
- if reply token is expired, fallback log `line_reply_failed_fallback_push` should appear and message is sent via push

## 7. Prompt and Request Dump Inspection

To inspect LINE prompt and request payloads, pass `--inspect-prompt` and `--inspect-request`:

```bash
morph line \
  --line-channel-access-token "$MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN" \
  --line-channel-secret "$MISTER_MORPH_LINE_CHANNEL_SECRET" \
  --inspect-prompt \
  --inspect-request
```

Generated files:
- `dump/prompt_line_YYYYMMDD_HHmmss.md`
- `dump/request_line_YYYYMMDD_HHmmss.md`

Use this when checking:
- whether LINE block/profile text was injected into the final prompt
- whether multimodal `Parts` were built for inbound images

## 8. Common Misconfigurations

- `missing line.channel_access_token` or `missing line.channel_secret`
  - credentials are not set or env var names are wrong.
- `invalid signature` on webhook
  - `line.channel_secret` does not match the channel used by webhook URL.
- no group messages processed
  - check `allowed_group_ids` and whether the incoming group id is in allowlist.
- webhook receives events but no reply
  - verify outbound token permission and bot friendship/invite state in LINE.
