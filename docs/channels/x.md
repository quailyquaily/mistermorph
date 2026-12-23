# X

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for X (`channel-x`, channel ID `x`). It polls X API v2 over HTTPS for direct messages and—once X approves automated replies—public mentions, and supports proactive timeline/thread posting (`channel_post` / `x:timeline`) for owner and scheduled runs.

**Every X API call is billed** to your app's prepaid credits (pay-per-use; there is no free tier for new developers). Check X's current pricing and set a spending limit in the X Developer Console before enabling polling.

## Prepare the account and app

1. Create a dedicated X account for the agent (not your personal account), enable X's **Automated** account label pointing to your managing account, and state in its bio that it is an automated bot.
2. In the [X Developer Console](https://developer.x.com), create an app with OAuth 2.0 user authentication (`dm.read`, `dm.write`, `tweet.read`, `tweet.write`, `users.read`, `offline.access`) and obtain an initial OAuth 2.0 `refresh_token` for the agent account.
3. **Mentions require X policy approval**: X's developer rules require prior approval before posting automated public replies. Keep `mentions_enabled` off (`false`, the default) until approved; direct messages initiated by users work without it.

## Plugin configuration

Configure `channel-x` in Console (**Settings › Channels › X**), via `morph plugins config channel-x set <key>=<value>`, or via environment variables:

| Key | Env fallback | Default | Description |
| --- | --- | --- | --- |
| `client_id` | `X_CLIENT_ID` | `""` | X OAuth 2.0 Client ID (required). |
| `client_secret` | `X_CLIENT_SECRET` | `""` | Optional X OAuth 2.0 Client Secret (for confidential clients). |
| `refresh_token` | `X_REFRESH_TOKEN` | `""` | Initial OAuth 2.0 refresh token. X rotates refresh tokens on use; the plugin persists rotated tokens automatically in plugin storage (`channel_state.json`). |
| `owner_user_ids` | `X_OWNER_USER_IDS` | `""` | Comma- or whitespace-separated X user IDs treated as the owner in DMs and authorized to publish public posts. |
| `posts_enabled` | — | `true` | Allow owner conversations and scheduled cron/heartbeat jobs to publish public posts and threads. |
| `max_thread_posts` | — | `6` | Maximum posts in a proactive `channel_post` thread. |
| `allow_links_in_proactive_posts` | — | `true` | Keep URLs in proactive owner/scheduled posts. |
| `dm_enabled` | — | `true` | Poll direct messages (`GET /2/dm_events`). |
| `dm_poll_interval_sec` | — | `60` | Seconds between DM polls. |
| `dm_allowed_user_ids` | — | `""` | X user IDs allowed to trigger tasks via DM. **Set this on public accounts.** |
| `mentions_enabled` | — | `false` | Poll and reply to public `@mentions`. |
| `mentions_poll_interval_sec` | — | `120` | Seconds between mention polls. |
| `mentions_allowed_user_ids` | — | `""` | Optional allowlist of X user IDs for public mentions. |
| `mentions_blocked_user_ids` | — | `""` | X user IDs ignored for public mention replies. |
| `thread_context_depth` | — | `3` | Parent posts fetched above a triggering mention. |
| `max_reply_posts` | — | `3` | Maximum reply posts chained for one mention answer (280 weighted characters each). |
| `max_posts_per_day` | — | `50` | Daily UTC cap on public posts created by the plugin. |
| `allow_links_in_posts` | — | `false` | Keep URLs in public mention replies (off by default because X bills posts with links at a higher tier). |
| `base_url` | — | `""` | Optional X API v2 base URL override (defaults to `https://api.x.com`). |

## Run inside Console

In Console, open **Settings › Channels › X**, fill in `client_id`, `refresh_token`, and `dm_allowed_user_ids` (plugin fields auto-save), then turn on **Run in Console** and save (which adds `"plugin:x"` to `console.managed_runtimes`). **Settings › Status** displays the live connection state (`running`, `reauth_needed`, `out_of_credits`) and daily API usage counters.

## Run standalone from the CLI

```bash
X_CLIENT_ID="..." X_REFRESH_TOKEN="..." morph plugins channel x
```

Only one process should poll the same X account at a time so rotated OAuth refresh tokens stay in sync.

## Direct messages, mentions, and `channel_post`

- **Direct messages**: Polls `dm_events` every `dm_poll_interval_sec` seconds. X allows automated DMs only to users who have messaged the account first; the plugin records messaged peers and refuses unsolicited DMs to others.
- **Public mentions**: Records a high-water mark on first run so older mentions are not answered retroactively. Fetches up to `thread_context_depth` parent posts and inbound photos, strips URLs when `allow_links_in_posts` is `false`, respects `"stop"` / `"start"` opt-outs, and enforces `max_posts_per_day`.
- **Proactive posts (`channel_post` & `x:timeline`)**: Because `channel-x` declares the `posts` capability, owner conversations and scheduled cron/heartbeat jobs can publish single posts or multi-post threads via the `channel_post` tool or `x:timeline` delivery target (subject to `posts_enabled`, `max_thread_posts`, `max_posts_per_day`, and `allow_links_in_proactive_posts`).
- **Contacts**: Peers are stored as `x_user:<user_id>` (and conversations as `x:<user_id>`), routing seamlessly through `contacts_send` and `agent_send`.
