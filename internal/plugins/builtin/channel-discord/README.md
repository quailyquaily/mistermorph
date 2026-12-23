# channel-discord (`discord`)

Built-in JavaScript channel plugin implementing Discord Gateway v10 + REST API v10 on `moejs`:

- Gateway WebSocket (`Hello`, `Heartbeat`, `Identify`, session `Resume`, reconnects)
- Direct messages and server channels (`strict`, `smart`, and `talkative` addressing modes)
- Slash commands (`/help`, `/id`, `/models`, `/skills`, `/clear`, `/stop`, `/approve`, `/deny`) via deferred interaction responses
- Interactive Approve / Deny button components for guarded tool calls
- Live streaming synthesis (`sendText` + `editText` + `deleteMessage`), typing indicator, emoji reactions (`message_react`), attachment downloads (`fetchMedia`), file uploads (`send_file`), and proactive messaging (`discord:<channel_id>` / `discord_user:<user_id>`)

## Quick Run

```bash
DISCORD_BOT_TOKEN="..." morph plugins channel discord
```
