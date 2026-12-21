# channel-x (`x_js`)

JavaScript channel plugin implementing X (Twitter) API v2 Direct Messages and Public Mentions on `moejs`:

- OAuth 2.0 refresh-token rotation persisted atomically in plugin `channel_state.json`, with `reauth_needed` (400/401) and `out_of_credits` (402) 15-minute pause handling
- Direct Message polling (`/2/dm_events`) with persistent cursor, 24-hour replay cutoff, poison-item skip after 3 failed deliveries, and proactive DM opt-in guard (`x_js:` / `x_js_user:` requires recipient to have DMed first)
- Public Mentions polling (`/2/users/:id/mentions`) with first-poll cursor seeding, `"stop"` / `"start"` user opt-out, parent thread context lookup, 280 CJK-weighted character reply chain splitting, optional link stripping, and daily post cap
- Proactive Public Posting (`posts` capability):
  - `channel_post` tool (single post, automatic 280 CJK-weighted thread splitting, explicit `thread` list, `reply_to_post_id`, `quote_post_id`)
  - Virtual delivery target `x_js:timeline` for scheduled Cron jobs and `contacts_send`
  - Enforced authorization: restricted strictly to **Owner** sessions (`owner_user_ids` or `owner: true` contact) and **Cron / Heartbeat** runs
- Live `x_usage` accounting reported to runtime status

## Quick Run

```bash
X_JS_CLIENT_ID="..." X_JS_REFRESH_TOKEN="..." mistermorph plugins channel ./plugins/channel-x
```
