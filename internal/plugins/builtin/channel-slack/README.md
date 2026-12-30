# channel-slack (`slack`)

Built-in JavaScript channel plugin implementing Slack Socket Mode + Web API on `moejs`:

- Socket Mode WebSocket (`auth.test`, `apps.connections.open`, envelope acknowledgements, reconnects); a message whose delivery to the agent fails is retried with backoff, never dropped after the acknowledgement
- Direct messages, channels and channel threads (`strict`, `smart`, and `talkative` addressing modes); a thread is a chat of its own (`<team>:<channel>/<thread_ts>`)
- Workspace and channel allowlists, sender names from a `users.info` cache
- Markdown replies rendered as Slack `mrkdwn`, live streaming (`chat.postMessage` + `chat.update` + `chat.delete`), emoji reactions (`reactions.add`)
- Block Kit Approve / Deny buttons for guarded tool calls and choice buttons for `ask_user`
- Attachment downloads (`fetchMedia`), file uploads through the external upload flow (`files.getUploadURLExternal` + `files.completeUploadExternal`), and proactive messaging (`slack:<team_id>:<channel_or_user_id>` / `slack:<channel_or_user_id>`)

## Quick Run

```bash
SLACK_BOT_TOKEN="xoxb-..." SLACK_APP_TOKEN="xapp-..." morph plugins channel slack
```

`morph slack` runs the same plugin and keeps the flags and the `slack.*` config keys of the Go runtime it replaced; see `docs/channels/slack.md`.
