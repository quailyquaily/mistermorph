# channel-whatsapp (`whatsapp`)

Built-in JavaScript channel plugin implementing the WhatsApp Agent Platform v1 on `moejs`: a private chat between a WhatsApp agent and its creator, polled over HTTP.

- Long-polled `GET /updates` (`limit=100`, `timeout=25`) with the offset kept in plugin storage (`channel_state.json`), and a 24-hour replay window at start: older unacknowledged history only advances the offset
- Per-method budgets over a rolling minute (15 polls, 12 sends, 12 media lookups, 12 uploads), counted before a call starts
- Text, image, sticker, audio, voice note, video, and document messages; voice notes and audio are transcribed when `llm.routes.transcription` is set
- Media downloads (`GET /media/{id}`) verified by SHA-256 and capped per kind (5 MB image, 500 KB sticker, 16 MB otherwise); the API key is sent only to the API's own host and to WhatsApp's media hosts (`whatsapp.com`, `whatsapp.net`, `fbsbx.com`)
- `send_file` (document), `send_photo` (image), and `send_voice` (audio) uploads through `POST /media`; a caption over 1024 characters goes first as text
- Proactive messages (`whatsapp:<user_id>` / `whatsapp_user:<user_id>`) and heartbeat notifications to `owner_user_ids`, or to whoever has written to the agent
- `reauth_needed` on a rejected API key, `disconnected` when another process polls the same agent (error 1752041), and a surfaced failure when a send is not accepted for delivery (error 131016)

## Quick Run

```bash
WHATSAPP_API_TOKEN="..." morph whatsapp
```

`morph plugins channel whatsapp` runs the same plugin. The older `whatsapp.api_token` config key and `MISTER_MORPH_WHATSAPP_API_TOKEN` are still read when the plugin has no API key of its own.
