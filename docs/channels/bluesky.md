# Bluesky

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for Bluesky (`channel-bluesky`, channel ID `bluesky`). It answers the account's direct messages, and posts that mention the account, reply to it or quote it, in the thread; owner conversations and scheduled runs can publish posts with `channel_post`. It polls the AT Protocol over HTTPS; there is no webhook to host.

The plugin replaces the Go runtime of earlier versions. `morph bluesky`, the `bluesky.*` config keys and `MISTER_MORPH_BLUESKY_APP_PASSWORD` keep working: see [Upgrading from the Go runtime](#upgrading-from-the-go-runtime).

## Prepare the account

Bluesky has no separate kind of bot account. Use an ordinary account made for the agent, not your own:

1. Create the account (on `bsky.social`, or on your own PDS).
2. Label it as a bot: Bluesky asks automated accounts to carry the `bot` self-label on their profile. Morph does not answer other accounts that carry it unless they are on an allow list, so two agents never answer each other in a loop.
3. Create an **app password** (Settings → Privacy and security → App passwords) and tick **Allow access to your direct messages**. Without that box, direct messages fail.
4. Keep the app password out of the repository: put it in Console (**Settings › Channels › Bluesky**), or set `BLUESKY_APP_PASSWORD`.

## Plugin configuration

Configure `channel-bluesky` in Console (**Settings › Channels › Bluesky**), with `morph plugins config channel-bluesky set <key>=<value>`, or with environment variables:

| Key | Env fallback | Default | Description |
| --- | --- | --- | --- |
| `identifier` | `BLUESKY_IDENTIFIER` | `""` | Handle or DID of the agent's account (required). |
| `app_password` | `BLUESKY_APP_PASSWORD` | `""` | App password with direct-message access (required). |
| `service_url` | — | `https://bsky.social` | The PDS that hosts the account. |
| `owner_user_ids` | `BLUESKY_OWNER_USER_IDS` | `""` | Comma- or whitespace-separated handles or DIDs of the owners: their direct messages are the owner's, and heartbeat notifications go to them. |
| `dm_enabled` | — | `true` | Poll and answer direct messages. |
| `dm_poll_interval_sec` | — | `10` | Seconds between direct-message polls (5 at least). |
| `dm_allowed_user_ids` | — | `""` | Handles or DIDs who may message the agent; empty allows anyone. **Set this on a public account.** |
| `mentions_enabled` | — | `true` | Answer posts that mention the account, reply to it or quote it. |
| `mentions_poll_interval_sec` | — | `30` | Seconds between notification polls (10 at least). |
| `mentions_allowed_user_ids` | — | `""` | Handles or DIDs whose mentions are answered; empty answers anyone. |
| `mentions_blocked_user_ids` | — | `""` | Handles or DIDs whose mentions are never answered. |
| `thread_context_depth` | — | `6` | Posts above a mention that the task reads (0 to 20). |
| `max_reply_posts` | — | `3` | The most posts one answer, or one `channel_post` thread, is split into (1 to 10). |
| `posts_enabled` | — | `true` | Let owner conversations and scheduled runs publish posts with `channel_post`. |

Whoever may message the agent can start tasks, and can approve its tool calls with `/approve`. Handles in the lists are resolved to DIDs at start; a list whose handles cannot be resolved still admits nobody else.

## Run inside Console

In Console, open **Settings › Channels › Bluesky**, fill in `identifier` and `app_password` (plugin fields save on their own), then turn on **Run in Console** and save, which adds `"plugin:bluesky"` to `console.managed_runtimes`. **Settings › Status** shows the connection state: `online`, `disconnected` while a poll fails and is retried with a growing delay (five minutes at most), `not_configured`, or `reauth_needed` when Bluesky refuses the identifier or app password. Refused credentials are tried again only every 15 minutes, since Bluesky limits logins far more than other calls.

## Run standalone from the CLI

```bash
BLUESKY_IDENTIFIER="agent.bsky.social" BLUESKY_APP_PASSWORD="..." morph plugins channel bluesky
```

`morph bluesky` runs the built-in plugin under the old command (always the plugin the program carries: a folder or an installed plugin called `bluesky` is not taken for it), with the flags it had: `--bluesky-identifier`, `--bluesky-app-password`, `--bluesky-task-timeout`, `--bluesky-max-concurrency`, `--inspect-prompt` and `--inspect-request`. To expose the standard Runtime API, pass `--server-listen` to `morph plugins channel bluesky` and set `server.auth_token`.

Run one process per account. The session (access and refresh tokens, never the app password) is kept in the plugin's storage, `channel_state.json` under the plugin's data folder, and refreshed there; when the refresh token is refused, the plugin logs in again with the app password.

## Direct messages

- Unread conversations and message requests are polled every `dm_poll_interval_sec`. A request is accepted only from someone allowed to message the agent; the conversation is then marked read.
- Each message starts a task, with the same commands, approvals, plan step messages and history as the other private-chat channels.
- Messages are plain text up to 1,000 characters; longer answers are split. Links and @mentions in the answer become links. Files cannot be sent.
- At start, unread messages from the last 24 hours are answered; older ones are only marked read. Each message is answered once. A message the runtime could not take is tried again on every following poll and is never skipped: the conversation is marked read only up to the message before it, and the messages after it wait. Other conversations go on. The same holds for mentions, where an undelivered one holds back only its own thread.

## Public mentions

- A post that mentions the account, replies to one of its posts, or quotes it starts a task. Nothing else is answered.
- The task reads up to `thread_context_depth` posts above the mention, and the images of the mention.
- Only the final answer is posted, as a reply in the thread, split into at most `max_reply_posts` posts of 300 characters (graphemes, as Bluesky counts them); a longer answer is cut with "…". Links and @mentions become links.
- Not answered: the agent's own posts, accounts with the `bot` label (unless listed in `mentions_allowed_user_ids`), `mentions_blocked_user_ids`, users outside `mentions_allowed_user_ids` when it is set, posts older than 24 hours, and anyone who opted out. Someone who posts only "stop" (with the mention) is not answered again until they post "start".

## Posts, heartbeat, cron and contacts

- **Posts (`channel_post`)**: the plugin declares the `posts` capability, so owner conversations and scheduled cron/heartbeat runs can publish a post, a thread, a reply (`reply_to_post_id`) or a quote (`quote_post_id`, an `at://` URI or a `bsky.app` link) while `posts_enabled` is on; scheduled runs can also deliver to `bluesky:timeline`. A text over 300 characters becomes a thread; a thread longer than `max_reply_posts` is refused, not cut.
- People who message the agent become contacts `bluesky_user:<did>`, with the DID's colons written as dots (`bluesky_user:did.plc.abc123`). `contacts_send` and `agent_send` to them send a direct message. A `chat_id` given with a contact must be that contact's own (`bluesky:<did>` or `bluesky_user:<did>` with the contact's DID): a message for one person is never sent to another's conversation.
- A mention is a public thread: like a group chat, it gets `contacts_send` only when the post says `$contacts_send`, also with tool search on, and never as a text to the post's author.
- Cron tasks may target `chat_id: bluesky:<did>` (either form of the DID, or a handle).
- Heartbeat notifications go to `owner_user_ids` by direct message.

## Upgrading from the Go runtime

Nothing has to be changed at once:

- **Config keys**: a plugin setting that has no value of its own is taken from the legacy key: `bluesky.identifier`, `bluesky.app_password` (and so `MISTER_MORPH_BLUESKY_APP_PASSWORD`), `bluesky.service_url`, `bluesky.owners` → `owner_user_ids`, `bluesky.dm.enabled`, `bluesky.dm.poll_interval`, `bluesky.dm.allowed_user_ids`, `bluesky.mentions.enabled`, `bluesky.mentions.poll_interval`, `bluesky.mentions.allowed_user_ids`, `bluesky.mentions.blocked_user_ids`, `bluesky.mentions.thread_context_depth`, `bluesky.mentions.max_reply_posts`. A value saved for the plugin, or its `BLUESKY_*` environment variable, always wins. `bluesky.task_timeout` and `bluesky.max_concurrency` still set the run's timeout and concurrency, and `bluesky.serve_listen` the Runtime API address of `morph bluesky`.
- **Console**: `bluesky` in `console.managed_runtimes` is read as `plugin:bluesky`. The Bluesky pane now shows the plugin's fields; values that come from the legacy keys are in use but not shown there until you save them in the pane.
- **Contacts and cron targets** keep their ids (`bluesky_user:did.plc.…`, `bluesky:<did>`).
- **Not carried over**: the saved login (`file_state_dir/auth/bluesky.json`; the plugin logs in once and keeps its own session), the list of handled posts and opt-outs (`file_state_dir/socialpost/bluesky.json`; mentions already marked read on Bluesky are not answered again, and someone who opted out has to say "stop" once more), and thread conversations, which have new keys (`bluesky:thread.<did>.<rkey>`).

## Current limits

- No group conversations.
- No files or images in messages, replies or posts.
- Requests go to `service_url`; set it to the account's own PDS when the account is not on `bsky.social`.
