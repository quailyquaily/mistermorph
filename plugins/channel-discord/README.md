# channel-discord (`discord_js`)

JavaScript channel plugin implementing Discord Gateway v10 + REST API v10 on `moejs`:

- Gateway WebSocket (`Hello`, `Heartbeat`, `Identify`, session `Resume`, reconnects)
- Direct messages and server channels (`strict`, `smart`, and `talkative` addressing modes)
- Slash commands (`/help`, `/id`, `/models`, `/skills`, `/clear`, `/stop`, `/approve`, `/deny`) via deferred interaction responses
- Interactive Approve / Deny button components for guarded tool calls
- Live streaming synthesis (`sendText` + `editText` + `deleteMessage`), typing indicator, emoji reactions (`message_react`), attachment downloads (`fetchMedia`), file uploads (`send_file`), and proactive messaging (`discord_js:<channel_id>` / `discord_js_user:<user_id>`)

## Quick Run

```bash
DISCORD_JS_BOT_TOKEN="..." mistermorph plugins channel ./plugins/channel-discord
```
