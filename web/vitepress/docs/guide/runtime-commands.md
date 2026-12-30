---
title: Commands
description: Slash commands supported by terminal chat, Web Console, and channel runtimes.
---

# Commands

Commands are messages that start with `/` inside interactive terminal chat (`morph`), Web Console, or channel runtimes.

> In Slack, `/` triggers Slack's built-in slash command picker, so add a leading space before `/` (for example ` /models`), and mention the bot in channels.
>
> In Telegram groups, `/models@BotName` is supported. In Mixin groups, prefix with the bot's mention (`@7000123456 /models`). On Discord, commands are registered as native slash commands and also work via `@Morph /models`.

## Common Commands

Available across CLI chat, Web Console, Telegram, Slack, LINE, Lark, Mixin Messenger, Discord, WeChat, WhatsApp, and Bluesky / X direct messages (public mentions take no commands):

| Command | What it does |
|---|---|
| `/help` | Lists currently available commands. |
| `/stop` | Stops the active running task in this conversation. |
| `/models` | Shows or switches the active model profile (`list`, `set <profile>`, `reset`). |
| `/think <task>` | Runs `<task>` through `llm.routes.think` with `reasoning_effort=xhigh`. |
| `/skills` | Lists skills loaded for this runtime/conversation. |
| `/ctx` | Shows context-window usage for the current conversation (no LLM call). |
| `/ctx compact` | Immediately compacts older conversation history into a checkpoint summary. |
| `/workspace` | Shows, attaches (`attach <dir>`), or detaches (`detach`) the conversation workspace. |

While a task is running, sending an ordinary non-command message steers the active task rather than queuing a separate turn (`👌` when accepted, `😵‍💫` when the run can no longer take steer input).

### `/clear` (and alias `/reset`)

Available in CLI chat, Web Console, Telegram, Mixin, Discord, WeChat, WhatsApp, and Bluesky / X direct messages:

- In **CLI chat and Web Console**, `/clear` resets the topic's model context and compaction checkpoint (and clears `tool_search` discoveries) while **preserving** the saved conversation history in Web Console.
- On **chat channels**, `/clear` resets conversation history, sticky skills, and checkpoint state for that chat.

## CLI Chat Commands (`morph` / `morph chat`)

In addition to all common commands above, terminal chat provides topic management, sub-agent inspection, child steering, and approval controls:

| Command | What it does |
|---|---|
| `/topics` | Opens the interactive topic picker for the current workspace. |
| `/topic new` | Starts or resumes a new-topic draft. |
| `/topic switch <id>` | Switches to an existing topic by ID. |
| `/topic history [more]` | Redisplays loaded history or loads the next older page. |
| `/topic title regenerate` | Regenerates the topic title and icon (connected Console runtime). |
| `/topic delete` | Deletes the current topic after confirmation. |
| `/solo` | Opens Solo, the owner's single pinned conversation. |
| `/agents [id]` | Inspects sub-agent (`spawn` / `coder`) execution records (aliases: `/agent`, `/subagents`; shortcut: `Ctrl+G`). |
| `/steer <child-id> <msg>` | Sends a direct message to a running `spawn` sub-agent at its next step. |
| `/approve`, `/deny` | Approves or denies the pending Guard/install/elevation request (`y`/`n` also works in the panel). |
| `/status` | Displays full endpoint, topic, workspace, and context status. |
| `/init` | Generates an `AGENTS.md` repository guide in the current workspace. |
| `/update` | Regenerates and overwrites `AGENTS.md` in the current workspace. |
| `/exit`, `/quit` | Exits terminal chat (disconnects without stopping remote server tasks when using `--runtime-url`). |

## Channel-Specific Commands

| Channel | Extra commands |
|---|---|
| Telegram | `/id` (chat ID & chat type), `/approve <id>`, `/deny <id>` |
| Mixin Messenger | `/id` (Mixin conversation UUID & type), `/approve <id>`, `/deny <id>` (also sent by the approval buttons) |
| Discord | `/id` (chat ID `discord:<channel_id>`, guild ID, type, user ref), `/approve <id>`, `/deny <id>` (plus interactive buttons) |
| WeChat, WhatsApp, Bluesky DMs, X DMs | `/id` (`<channel>:<peer_id>`, user ref, bot account), `/approve <id>`, `/deny <id>` |
