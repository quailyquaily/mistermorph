# channel-line (`line`)

Built-in JavaScript channel plugin implementing the LINE Messaging API on `moejs`:

- Webhook ingress at `/webhooks/channel/line` (`onWebhook`): every request is checked against `X-Line-Signature` (HMAC-SHA256 of the raw body under the channel secret, compared in constant time) before anything in it is read; LINE is answered at once and the events are handed over after, in order per chat
- Direct messages, groups and rooms (`strict`, `smart`, and `talkative` addressing modes), a group and room allowlist, mentions of the bot (`mention.mentionees`), sender names from the profile and member APIs
- Replies with the event's reply token (`/v2/bot/message/reply`), falling back to a push (`/v2/bot/message/push`) when the token is used up or too old; proactive messaging to `line_user:<user_id>` and `line:<group_or_room_id>`
- Image and audio messages downloaded on demand from the content API (`fetchMedia`); audio is transcribed when `llm.routes.transcription` is set
- Buttons templates with postback actions for guarded tool calls (Approve / Deny) and for `ask_user` choices, quick replies when there are more than four choices
- The loading animation in chats with one user (`/v2/bot/chat/loading/start`)

## Quick Run

```bash
LINE_CHANNEL_ACCESS_TOKEN="..." LINE_CHANNEL_SECRET="..." morph plugins channel line --webhook-listen 127.0.0.1:18080
```

`morph line` runs the same plugin and keeps the flags and the `line.*` config keys of the Go runtime it replaced, among them the webhook path of old (`/line/webhook`); see `docs/channels/line.md`.
