# channel-bluesky (`bluesky`)

Built-in JavaScript channel plugin that runs Mister Morph as a Bluesky account over the AT Protocol (XRPC) on `moejs`:

- App-password session (`com.atproto.server.createSession`) kept in plugin `channel_state.json`; an expired access token is renewed with `refreshSession`, and a refused refresh token falls back to a new login. Refused credentials set the `reauth_needed` status and pause the channel for 15 minutes
- Direct messages through the chat service (`atproto-proxy: did:web:api.bsky.chat#bsky_chat`): polls unread conversations and conversation requests, accepts requests from admitted users, delivers each new message once (the last delivered revision of every conversation is saved), and marks the conversation read up to it. A backlog is read to its end, page by page, and a message the runtime does not take is tried again on every poll: neither the saved revision nor the read position moves past it. Messages older than 24 hours at start are only marked read
- Public mentions, replies and quotes (`app.bsky.notification.listNotifications`, every page back to the last one seen) with the thread above as context, `updateSeen` never sent past a mention that is still to be delivered, an allow list and a block list, "stop" / "start" opt-outs, and replies posted as a chain of at most `max_reply_posts` posts of 300 graphemes under the mention
- Proactive public posting (`posts` capability): the `channel_post` tool (one post, automatic splitting, an explicit `thread`, `reply_to_post_id`, `quote_post_id`) and the delivery target `bluesky:timeline`, for **owner** conversations and **cron / heartbeat** runs only
- Rich-text facets for links and `@handle` mentions, with UTF-8 byte offsets
- Handles in `owner_user_ids` and the allow/block lists are resolved to DIDs at start; a list that is set admits nobody else even when one of its handles cannot be resolved

IDs: a user is `bluesky_user:<did>` and a direct-message chat `bluesky:<did>`, with the DID written without colons (`did:plc:abc` → `did.plc.abc`). `contacts_send` also takes a handle (`bluesky:alice.bsky.social`).

## Quick Run

```bash
BLUESKY_IDENTIFIER="agent.bsky.social" BLUESKY_APP_PASSWORD="xxxx-xxxx-xxxx-xxxx" morph plugins channel bluesky
```

`morph bluesky` runs the same plugin. Settings left unset are taken from the legacy `bluesky.*` config keys (and `MISTER_MORPH_BLUESKY_APP_PASSWORD`). See `docs/channels/bluesky.md`.
