# Discord

Mister Morph ships a built-in JavaScript (`moejs`) channel plugin for Discord (`channel-discord`, channel ID `discord`). It connects to Discord Gateway v10 over WebSocket and sends replies through the Discord REST API v10—no webhook server is required.

## Create the bot

1. In the [Discord Developer Portal](https://discord.com/developers/applications), create an Application, open **Bot**, and copy the bot token.
2. Keep the token out of version control. Configure it in Console **Settings › Channels › Discord** (stored encrypted in plugin config) or pass `DISCORD_BOT_TOKEN` in the environment.
3. Invite the bot to a server: under **OAuth2 → URL Generator**, select the `bot` scope and at least View Channels, Send Messages, Send Messages in Threads, Read Message History, Add Reactions, and Attach Files.
4. Only for `smart` and `talkative` trigger modes: under **Bot → Privileged Gateway Intents**, enable **Message Content Intent**. The default `strict` mode does not require it.

## Plugin configuration

Configure `channel-discord` in Console (**Settings › Channels › Discord**), via `morph plugins config channel-discord set <key>=<value>`, or via `--set <key>=<value>`:

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `bot_token` | secret | `""` | Discord bot token (falls back to `DISCORD_BOT_TOKEN`). |
| `allowed_guild_ids` | string | `""` | Comma- or newline-separated server snowflake IDs (empty allows all servers). |
| `allowed_channel_ids` | string | `""` | Comma- or newline-separated channel snowflake IDs; threads inherit their parent channel's permission, and heartbeat notifications target listed channels. |
| `allowed_user_ids` | string | `""` | Comma- or newline-separated user snowflake IDs allowed to DM the bot (empty allows anyone; other bots must be listed explicitly). |
| `group_trigger_mode` | enum | `"strict"` | Server trigger policy: `strict`, `smart`, or `talkative`. |
| `base_url` | string | `""` | Optional Discord REST API v10 base URL override (defaults to `https://discord.com/api/v10`). |

Turn on **Developer Mode** in Discord (**Settings → Advanced**) to copy snowflake IDs, or send `/id` to the bot.

## Run inside Console

In Console, open **Settings › Channels › Discord**, save `bot_token` (and optional allowlists), then turn on **Run in Console** (which adds `"plugin:discord"` to `console.managed_runtimes`).

Do not run the same bot inside Console and as a separate `morph plugins channel discord` process at the same time—both would connect to the Gateway and answer every message.

## Run standalone from the CLI

```bash
DISCORD_BOT_TOKEN="..." morph plugins channel discord
```

Or pass overrides and runtime flags directly:

```bash
morph plugins channel discord \
  --set group_trigger_mode=smart \
  --max-concurrency 8 \
  --task-timeout 5m \
  --serve-listen 127.0.0.1:8793
```

## Direct messages and servers

Every direct message from an allowed user starts a task.

In servers, `group_trigger_mode` controls which messages trigger a run:

- `strict` (default): messages that `@mention` the bot or reply to one of its messages.
- `smart`: evaluates channel messages with the addressing model and answers when addressed.
- `talkative`: evaluates channel messages with the addressing model and may chime in when helpful.

Each channel and thread has its own conversation keyed `discord:<channel_id>`. Replies quote the triggering message and suppress `@everyone`, role, and user pings (`allowed_mentions: { parse: [] }`).

## Commands, streaming, files, reactions, and approvals

- **Slash & text commands**: Registers `/help`, `/model`, `/skills`, `/context`, `/compact`, `/workspace`, `/think`, `/clear`, `/stop`, `/id`, `/approve`, `/deny` on connect. Text commands work directly in DMs and via `@Bot /command` in servers.
- **Streaming & attachments**: Shows typing indicators, streams and edits partial replies smoothly (`stream` + `edit` capabilities), splits messages over 2,000 characters cleanly outside code fences, and downloads inbound image attachments into `file_cache_dir`.
- **Tools**: Tasks in Discord can call `message_react` (add an emoji reaction) and `send_file` (upload cached files up to 10 MiB).
- **Approvals**: Posts interactive **Approve** and **Deny** buttons when a tool call requires confirmation (and updates the card once resolved); `/approve <id>` and `/deny <id>` also work.

## Contacts

Discord users are stored as `discord_user:<user_id>` and channels as `discord:<channel_id>`. `contacts_send` can message either a user (opening a DM channel automatically when needed) or a channel.
