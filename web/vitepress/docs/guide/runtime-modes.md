---
title: Runtime Modes
description: All standalone and Console-managed runtime entrypoints supported by Mister Morph.
---

# Runtime Modes

## Interactive Terminal Chat (`morph` / `morph chat`)

Running `morph` with no subcommand (or `morph chat`) starts an interactive terminal session sharing topics, workspace attachments, and history with Web Console through the same state directory (or connecting to a remote Console via `--runtime-url`).

```bash
morph
morph chat --topic <topic-id>
morph chat --runtime-url https://morph.example.com/runtime
```

See [`docs/chat.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/chat.md).

## One-Shot Task (`morph run`)

Run a single task from scripts, cron jobs, or CI pipelines:

```bash
morph run "Summarize the latest commit"
```

## Web Console (`morph console`)

Starts the Web Console UI, `/runtime` control API, scheduled job runner, and any channels listed in `console.managed_runtimes`:

```bash
morph console
morph console stop   # stops a local Console process
```

(`morph console serve` remains supported as an alias.) See [`docs/console.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/console.md).

## Remote Relay (`morph relay serve`)

Runs a stateless relay server so outbound Console tunnels (`server.relay.*`) can be reached across NAT without opening inbound firewall ports:

```bash
morph relay serve --listen 0.0.0.0:9090
```

## Telegram Bot (`morph telegram`)

Long-polling Telegram bot for private chats, groups, and supergroup topics, run by the built-in `channel-telegram` plugin (`morph telegram` is a short form of `morph plugins channel telegram`):

```bash
morph telegram --log-level info
```

See [`docs/channels/telegram.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/telegram.md).

## Slack Bot (`morph slack` / `morph plugins channel slack`)

Built-in JavaScript (`moejs`) Slack Socket Mode runtime (`channel-slack`) for DMs, channels, and threads:

```bash
SLACK_BOT_TOKEN="xoxb-..." SLACK_APP_TOKEN="xapp-..." morph slack --log-level info
```

Configure in Console (**Settings › Channels › Slack**), via `SLACK_BOT_TOKEN` / `SLACK_APP_TOKEN`, or via legacy `slack.*` / `MISTER_MORPH_SLACK_*` fallbacks. See [`docs/channels/slack.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/slack.md).

## LINE Bot (`morph line` / `morph plugins channel line`)

Built-in JavaScript (`moejs`) LINE Messaging API runtime (`channel-line`) for chats with one user, groups and rooms. LINE sends its webhook requests to `/webhooks/channel/line`:

```bash
LINE_CHANNEL_ACCESS_TOKEN="..." LINE_CHANNEL_SECRET="..." morph line --log-level info
```

Configure in Console (**Settings › Channels › LINE**), via `LINE_CHANNEL_ACCESS_TOKEN` / `LINE_CHANNEL_SECRET`, or via legacy `line.*` / `MISTER_MORPH_LINE_*` fallbacks. `morph line` also serves the webhook at `--line-webhook-path` (default `/line/webhook`). See [`docs/channels/line.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/line.md).

## Lark / Feishu Bot (`morph lark` / `morph plugins channel lark`)

Built-in JavaScript (`moejs`) Lark / Feishu WebSocket long-connection runtime (`channel-lark`; no public webhook required):

```bash
LARK_APP_ID="cli_..." LARK_APP_SECRET="..." morph lark --log-level info
```

Configure in Console (**Settings › Channels › Lark / Feishu**), via `LARK_APP_ID` / `LARK_APP_SECRET`, or via legacy `lark.*` / `MISTER_MORPH_LARK_*` fallbacks. See [`docs/channels/lark.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/lark.md).

## Mixin Messenger Bot (`morph mixin`)

Mixin Messenger bot over the Blaze WebSocket, run by the built-in `channel-mixin` plugin:

```bash
morph mixin --log-level info
```

Save the Ed25519 keystore from Mixin Developer Dashboard in **Settings › Channels › Mixin** (or set `MIXIN_KEYSTORE_JSON`); `mixin.keystore_file` and `--mixin-keystore-file` still work. See [`docs/channels/mixin.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/mixin.md).

## Discord Bot (`morph plugins channel discord`)

Built-in JavaScript (`moejs`) Discord Gateway v10 runtime for DMs, server channels, and threads:

```bash
DISCORD_BOT_TOKEN="..." morph plugins channel discord
```

Configure in Console (**Settings › Channels › Discord**) or via `DISCORD_BOT_TOKEN`. See [`docs/channels/discord.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/discord.md).

## WeChat Bot (`morph wechat`)

WeChat iLink long-polling runtime for private chats, run by the built-in `channel-wechat` JavaScript channel plugin (`morph plugins channel wechat` is the same). Pair once via QR code:

```bash
morph wechat login
morph wechat --log-level info
```

The sign-in (also in Console, **Settings › Channels › WeChat**) saves the bot as the plugin's settings; `wechat.bot_token` and `MISTER_MORPH_WECHAT_BOT_TOKEN` are still read. See [`docs/channels/wechat.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/wechat.md).

## WeCom Assistant (Console-managed)

Paired private Enterprise WeChat (WeCom) assistant connecting outbound over TLS WebSocket to WeCom's Intelligent Robot endpoint. Managed inside Console (`console.managed_runtimes: ["wecom"]` or paired from Settings › Channels › WeCom). The socket is held by the built-in `channel-wecom` JavaScript channel plugin; pairing, authorization and delivery stay in the Go host, and the settings are still `wecom.*`. See [`docs/channels/wecom.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/wecom.md).

## WhatsApp Agent (`morph whatsapp`)

WhatsApp Agent Platform v1 runtime for private chat with the agent's creator, run by the built-in `channel-whatsapp` JavaScript channel plugin (`morph plugins channel whatsapp` is the same):

```bash
morph whatsapp --log-level info
```

Configure the API key in Console (**Settings › Channels › WhatsApp**), via `morph plugins config channel-whatsapp set api_token=...`, or in `WHATSAPP_API_TOKEN`; `whatsapp.api_token` and `MISTER_MORPH_WHATSAPP_API_TOKEN` are still read. See [`docs/channels/whatsapp.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/whatsapp.md).

## Bluesky Account (`morph plugins channel bluesky`)

Runs the built-in `channel-bluesky` plugin, which polls a Bluesky account's direct messages and public mentions/replies over HTTPS (`morph bluesky` runs the same plugin):

```bash
morph plugins channel bluesky --log-level info
```

Configure in Console (**Settings › Channels › Bluesky**), via `morph plugins config channel-bluesky set ...`, or with `BLUESKY_IDENTIFIER` and `BLUESKY_APP_PASSWORD`; the legacy `bluesky.*` keys still fill settings left unset. See [`docs/channels/bluesky.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/bluesky.md).

## X Account (`morph plugins channel x`)

Built-in JavaScript (`moejs`) X (Twitter) API v2 runtime polling direct messages and (once approved by X) public mentions, plus owner `channel_post`. Every X API call is billed:

```bash
X_CLIENT_ID="..." X_REFRESH_TOKEN="..." morph plugins channel x
```

Configure in Console (**Settings › Channels › X**) or via `morph plugins config channel-x set ...`. See [`docs/channels/x.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/channels/x.md).

## JavaScript Channel Plugins (`morph plugins channel`)

Run any built-in or installed JavaScript (`moejs`) channel plugin standalone or inside `console.managed_runtimes` (`"plugin:<id>"`):

```bash
morph plugins channel discord
morph plugins channel ./my-channel-plugin
```

See [Plugins](/guide/plugins).
