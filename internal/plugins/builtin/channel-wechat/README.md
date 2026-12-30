# channel-wechat (`wechat`)

Built-in JavaScript channel plugin implementing WeChat's iLink Bot protocol on `moejs`: private chats between a WeChat bot and the user who bound it, polled over HTTP. It follows the client behaviour of Tencent's `openclaw-weixin` plugin.

- QR sign-in (`channel.login`, mode `qr`): `get_bot_qrcode`, then `get_qrcode_status` polled through `wait`, `scaned`, `need_verifycode` (a verification code typed in Settings or the terminal), `scaned_but_redirect` (only a bare host name is followed), `expired`, `verify_code_blocked` and `confirmed`, which saves `bot_token` (system keyring), `bot_id` and `base_url`
- Long-polled `POST /ilink/bot/getupdates` with the cursor (`get_updates_buf`) kept in plugin storage; a new bot token drops the stored cursor
- Text messages, quoted text, and voice messages WeChat transcribed are read as text; images, files, videos and untranscribed voice (SILK) are downloaded from the CDN and decrypted on disk (AES-128-ECB, key as raw base64 or as hex) only when the message is answered
- Media URLs are taken from the configured CDN or an `https` host under `qq.com` only
- Replies carry the user's latest `context_token`, which lives in memory: the bot can write to a user only after that user has written since the channel started
- `send_file` and `send_photo`: the file is encrypted on disk with a new key, `getuploadurl` is given the plain and encrypted sizes and the plain MD5, the ciphertext is streamed to the CDN, and the message names it
- Typing sign through `getconfig` (ticket) and `sendtyping`, renewed while a run works
- Proactive messages (`wechat:<user_id>` / `wechat_user:<user_id>`) and heartbeat notifications to `owner_user_ids`, or to whoever has written to the bot
- `reauth_needed` when the session ended (`ret` or `errcode` -14) or no bot is connected; `disconnected` while polling fails. A token whose session ended is remembered by its hash (`ended_session` in the plugin's storage) and no call is made with it again, by a later `run` or after a restart, until a sign-in saves another token

## Quick Run

```bash
morph wechat login   # scan the QR code
morph wechat
```

`morph plugins login wechat` and `morph plugins channel wechat` run the same plugin. The older `wechat.bot_token`, `wechat.bot_id` and `wechat.base_url` config keys and `MISTER_MORPH_WECHAT_BOT_TOKEN` are still read when the plugin has no bot token of its own.
