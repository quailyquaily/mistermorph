# Modes

This page collects the runtime entrypoints beyond one-shot `morph run` and the desktop App.

## Terminal Chat

- Command: `morph` or `morph chat`
- Purpose: run the agent interactively in the terminal while sharing topics and history with Web Console through the same state directory (or connecting remotely via `--runtime-url`). Includes a sub-agent thread inspector (`/agents`, `/steer`).
- Docs: [chat.md](./chat.md)

## Console

- Command: `morph console` (`morph console serve` remains supported; `morph console stop` stops a local server)
- Purpose: local Web UI backend, `/runtime` HTTP/WebSocket control surface, job scheduler, and managed channel supervisor (`console.managed_runtimes`).
- Docs: [console.md](./console.md)

## Remote Relay

- Command: `morph relay serve`
- Purpose: lightweight relay server that bridges Remote Control clients to outbound Console runtime tunnels (`server.relay`).
- Docs: [configuration.md](./configuration.md)

## Telegram

- Command: `morph telegram` (a short form of `morph plugins channel telegram`)
- Purpose: long-polling Telegram bot (private chats, groups, supergroup topics), run by the built-in `channel-telegram` plugin.
- Docs: [channels/telegram.md](./channels/telegram.md)

## Slack

- Command: `morph slack` or `morph plugins channel slack` (or `plugin:slack` in `console.managed_runtimes`)
- Purpose: Built-in JavaScript (`moejs`) Slack Socket Mode bot runtime (DMs, channels, threads).
- Docs: [channels/slack.md](./channels/slack.md)

## LINE

- Command: `morph line` or `morph plugins channel line --webhook-listen <addr>` (or `plugin:line` in `console.managed_runtimes`)
- Purpose: Built-in JavaScript (`moejs`) LINE Messaging API bot runtime, told of messages by a signed webhook at `/webhooks/channel/line`.
- Docs: [channels/line.md](./channels/line.md)

## Lark

- Command: `morph lark` or `morph plugins channel lark` (or `plugin:lark` in `console.managed_runtimes`)
- Purpose: Built-in JavaScript (`moejs`) Lark / Feishu WebSocket long-connection bot runtime.
- Docs: [channels/lark.md](./channels/lark.md)

## Mixin Messenger

- Command: `morph mixin`
- Purpose: Mixin Messenger bot over the Blaze WebSocket (runs the built-in `channel-mixin` plugin; same as `morph plugins channel mixin`).
- Docs: [channels/mixin.md](./channels/mixin.md)

## Discord

- Command: `morph plugins channel discord` (or `plugin:discord` in `console.managed_runtimes`)
- Purpose: Built-in JavaScript (`moejs`) Discord Gateway v10 bot runtime (DMs, server channels, threads).
- Docs: [channels/discord.md](./channels/discord.md)

## WeChat

- Command: `morph wechat` (`morph wechat login` to pair via QR code; or `plugin:wechat` in `console.managed_runtimes`)
- Purpose: WeChat iLink long-polling bot runtime (private chats), run by the built-in `channel-wechat` JavaScript channel plugin.
- Docs: [channels/wechat.md](./channels/wechat.md)

## WeCom

- Runtime: managed inside Console (`console.managed_runtimes: ["wecom"]` or paired from Console Channels UI)
- Purpose: Enterprise WeChat (WeCom) Intelligent Robot outbound TLS WebSocket assistant (1:1 owner chat). The socket is held by the built-in `channel-wecom` JavaScript channel plugin; pairing, authorization and delivery stay in the Go host.
- Docs: [channels/wecom.md](./channels/wecom.md)

## WhatsApp

- Command: `morph whatsapp`
- Purpose: WhatsApp Agent Platform v1 long-polling runtime (private chat with the agent's creator), run by the built-in `channel-whatsapp` JavaScript channel plugin.
- Docs: [channels/whatsapp.md](./channels/whatsapp.md)

## Bluesky

- Command: `morph plugins channel bluesky` or `morph bluesky` (or `plugin:bluesky` in `console.managed_runtimes`)
- Purpose: Built-in JavaScript (`moejs`) Bluesky (AT Protocol) runtime polling direct messages and public mentions/replies, plus owner `channel_post`.
- Docs: [channels/bluesky.md](./channels/bluesky.md)

## X

- Command: `morph plugins channel x` (or `plugin:x` in `console.managed_runtimes`)
- Purpose: Built-in JavaScript (`moejs`) X (Twitter) API v2 runtime polling direct messages and public mentions, plus owner `channel_post`.
- Docs: [channels/x.md](./channels/x.md)

## JavaScript Channel Plugins

- Command: `morph plugins channel <plugin-name|channel-id|folder>` (or `plugin:<id>` in `console.managed_runtimes`). A bare name is an installed or built-in plugin's name or a channel ID first, and a folder of the current directory only when no plugin matches; name a folder with a path (`./my-channel`).
- Purpose: run an embedded JavaScript (`moejs`) channel adapter packaged as a `.morph-plugin` (including built-in `bluesky`, `telegram`, `slack`, `lark`, `line`, `wechat`, `whatsapp`, `discord` and `x` under `internal/plugins/builtin/`).
- Docs: [plugins.md](./plugins.md)
