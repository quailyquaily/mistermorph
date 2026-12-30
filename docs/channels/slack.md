# Slack Setup (Socket Mode)

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for Slack (`channel-slack`, channel ID `slack`). It connects over Slack Socket Mode (`apps.connections.open` WebSocket) and sends replies, Block Kit approvals/questions, reactions, and v2 external file uploads through the Slack Web API—no public webhook URL is required.

## 1. Credential Types

- `client_id` / `client_secret`
  - Used for OAuth token exchange (`code -> token`).
  - Cannot be used directly to run Slack Socket Mode.
- Bot Token (`xoxb-...`)
  - Used for Slack Web API calls (`auth.test`, `conversations.open`, `chat.postMessage`, `chat.update`, `files.*`, `reactions.add`, `users.info`).
  - Configured as `bot_token` on `channel-slack` (env: `SLACK_BOT_TOKEN`; legacy fallback: `slack.bot_token` or `MISTER_MORPH_SLACK_BOT_TOKEN`).
- App Token (`xapp-...`)
  - Used by Socket Mode to open the dynamic WebSocket URL (`apps.connections.open`).
  - Configured as `app_token` on `channel-slack` (env: `SLACK_APP_TOKEN`; legacy fallback: `slack.app_token` or `MISTER_MORPH_SLACK_APP_TOKEN`).

## 2. Enable Socket Mode and Generate Tokens

1. In the [Slack App dashboard](https://api.slack.com/apps), open **Socket Mode** and turn on **Enable Socket Mode**.
2. Open **Basic Information → App-Level Tokens**, click **Generate Token and Scopes**, add the `connections:write` scope, and copy the `xapp-...` token.
3. Open **OAuth & Permissions → Bot Token Scopes**, add the required bot scopes below, click **Install to Workspace** (or **Reinstall to Workspace** after any scope change), and copy **Bot User OAuth Token** (`xoxb-...`).

If you only have `client_id` and `client_secret`, complete OAuth authorization for an authorization `code` and exchange it for the `xoxb-...` `access_token`:

```bash
curl -X POST https://slack.com/api/oauth.v2.access \
  -d client_id=YOUR_CLIENT_ID \
  -d client_secret=YOUR_CLIENT_SECRET \
  -d code=AUTH_CODE \
  -d redirect_uri=YOUR_REDIRECT_URI
```

## 3. Required Permissions & Events

Required **Bot Token Scopes** (`xoxb-...`):

- `app_mentions:read`
- `channels:history`, `groups:history`, `im:history`, `mpim:history`
- `channels:read`, `groups:read`, `im:read`, `mpim:read`
- `im:write` (opening direct messages for proactive `contacts_send`, notifications, and DM file uploads via `conversations.open`)
- `chat:write`
- `files:read` (inbound images, voice clips, and files)
- `files:write` (`send_file` and file `contacts_send`)
- `emoji:read` and `reactions:write` (`message_react`)
- `users:read` (sender display names and usernames)

Required **App-Level Token Scope** (`xapp-...`):

- `connections:write`

Required **Event Subscriptions** (under **Event Subscriptions → Subscribe to bot events**):

- `app_mention`
- `message.channels`
- `message.groups`
- `message.im`
- `message.mpim`

Enable **Interactivity & Shortcuts** (Socket Mode routes Block Kit button clicks over the WebSocket automatically without a Request URL) so interactive **Approve / Deny** and `ask_user` choice buttons deliver callbacks.

Verify tokens and granted scopes at any time with:

```bash
morph doctor
```

`morph doctor` checks `auth.test`, inspects `X-OAuth-Scopes`, and tests `apps.connections.open` using the built-in `channel-slack` plugin settings (falling back to legacy `slack.*` / `MISTER_MORPH_SLACK_*`) without printing secrets.

## 4. Plugin Configuration

Configure `channel-slack` in Console (**Settings › Channels › Slack**), via `morph plugins config channel-slack set <key>=<value>`, or via environment variables:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `bot_token` | secret | `""` | Bot User OAuth Token (`xoxb-...`; reads `SLACK_BOT_TOKEN` when unset). |
| `app_token` | secret | `""` | App-level Socket Mode token (`xapp-...`; reads `SLACK_APP_TOKEN` when unset). |
| `group_trigger_mode` | select | `"strict"` | Channel trigger policy: `strict` (mentions & replies in bot threads), `smart` (LLM addressing), or `talkative` (LLM addressing + interjections). |
| `allowed_team_ids` | string | `""` | Comma- or newline-separated workspace `T...` IDs (empty allows all workspaces the app is in). |
| `allowed_channel_ids` | string | `""` | Comma- or newline-separated `C...` / `G...` / `D...` conversation IDs; threads inherit their parent channel's permission (empty allows all). |
| `owner_user_ids` | string | `""` | Comma- or newline-separated Slack user IDs (`U...` or `T...:U...`) treated as agent owners and primary heartbeat notification recipients. |
| `base_url` | string | `""` | Optional Slack Web API base URL override (defaults to `https://slack.com/api`). |

### Legacy `slack.*` Backward Compatibility

Existing `config.yaml` files and environment variables from the earlier Go runtime continue to work when the corresponding `channel-slack` plugin field is unset, in strict precedence order:

1. `channel-slack` saved plugin setting or `SLACK_BOT_TOKEN` / `SLACK_APP_TOKEN`
2. `slack.*` in `config.yaml` (`bot_token`, `app_token`, `allowed_team_ids`, `allowed_channel_ids`, `group_trigger_mode`, `base_url`)
3. `MISTER_MORPH_SLACK_BOT_TOKEN` / `MISTER_MORPH_SLACK_APP_TOKEN`

Runtime tuning keys under `slack.*` (`slack.task_timeout`, `slack.max_concurrency`, `slack.record_untriggered`, `slack.addressing_confidence_threshold`, `slack.addressing_interject_threshold`, and `slack.serve_listen`) continue to apply to `morph slack` and Console's managed `plugin:slack` runner.

## 5. Run Inside Console or Standalone

### Console

Open **Settings › Channels › Slack**, save `bot_token` and `app_token` (and optional allowlists or `owner_user_ids`), and turn on **Run in Console** (which records `"plugin:slack"` in `console.managed_runtimes`; legacy `"slack"` entries normalize to `"plugin:slack"` automatically).

Do not run the same Slack app in both Console and a standalone CLI process at the same time—Socket Mode distributes events across open connections.

### Standalone CLI

`morph slack` runs the trusted built-in `channel-slack` plugin directly while preserving all legacy `--slack-*` flags:

```bash
SLACK_BOT_TOKEN="xoxb-..." SLACK_APP_TOKEN="xapp-..." morph slack
```

Or via the generic plugin channel runner:

```bash
morph plugins channel slack --set group_trigger_mode=smart
```

## 6. Threads, Streaming, Media, Approvals & Contacts

- **Thread isolation**: Direct messages and top-level channel messages use conversation key `slack:<team_id>:<channel_id>`. Channel thread messages use `slack:<team_id>:<channel_id>/<thread_ts>`, keeping each thread's history, context compaction checkpoint, streaming edits, file uploads, and replies isolated to that thread.
- **Markdown & streaming**: Agent Markdown (headings, bold/italic/strikethrough, lists, links, blockquotes, code blocks) is converted to Slack `mrkdwn` and streamed via `chat.postMessage` + throttled `chat.update`.
- **Reactions**: `message_react` normalizes Unicode emoji (such as `👍` or `👀`), `:shortcode:`, and bare Slack names (`+1`, `eyes`) for `reactions.add`.
- **Inbound & outbound files**: Inbound images, voice clips (`slack_audio`), audio, and files up to 20 MiB are downloaded with `Bearer <bot_token>` into `file_cache_dir` (calling `files.info` first when Slack sends a `check_file_info` placeholder). Outbound `send_file` and `contacts_send` attachments use Slack's v2 external upload flow (`files.getUploadURLExternal` -> raw binary upload -> `files.completeUploadExternal`).
- **Interactive approvals & questions**: Tool approvals and `ask_user` prompts render Block Kit action buttons and update the message in place once answered.
- **Contacts & heartbeat notifications**: Contacts use `slack:<team_id>:<user_id>` for users and `slack:<team_id>:<channel_id>` for channels. When Slack is active in-process, `contacts_send` routes live through the plugin; one-shot `morph run` invocations fall back to the Slack Web API (`conversations.open` + `chat.postMessage` / external file upload). Heartbeat notifications target `owner_user_ids` when configured, falling back to `allowed_channel_ids`.
