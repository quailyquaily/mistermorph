# Mister Morph

Desktop app, CLI, and reusable Go runtime for AI agents.

Other languages: [简体中文](docs/zh-CN/README.md) | [日本語](docs/ja-JP/README.md)

To try Mister Morph, start with the desktop App from the [downloads page](https://mistermorph.com/downloads/). It includes the Console UI, starts the local backend, and guides first-run setup.

## Why Mister Morph

- 🖥️ App-first setup: use the desktop App to get started; use the CLI when you need a server or script.
- 🧩 Reusable Go core: run Mister Morph as an App, CLI, or Console backend, or embed it in your projects.
- 🤝 Connection: [Aqua](https://mistermorph.com/aqua) and Agent Link let agents talk to each other, so multiple agents can plan and work together.
- 🛠️ Practical extensions: built-in tools, `SKILL.md` skills, plugins (hooks, canvases, JS channels), and Go embedding cover local use and automation.
- 🔒 Security-minded: auth profiles, outbound policy, approvals, and redaction are built in.

## Quick Start

### Desktop App (recommended)

1. Download a release asset from the [downloads page](https://mistermorph.com/downloads/) (all releases and changelogs: [mistermorph.com/releases](https://mistermorph.com/releases/); [GitHub Releases](https://github.com/quailyquaily/mistermorph/releases) keeps the latest 10):
   - macOS: `MrMorph-darwin-arm64.dmg`
   - Linux: `MrMorph-linux-amd64.AppImage` or `MrMorph-linux-amd64.deb`
   - Windows: `MrMorph-windows-amd64.zip`
2. Open the App.
3. Complete first-run setup and start chatting.

Build, packaging, and platform notes: [docs/app.md](docs/app.md)

### CLI

Install the CLI:

```bash
curl -fsSL -o /tmp/install-mistermorph.sh https://raw.githubusercontent.com/quailyquaily/mistermorph/refs/heads/master/scripts/install-release.sh
sudo bash /tmp/install-mistermorph.sh
```

Or build from source:

```bash
git clone https://github.com/quailyquaily/mistermorph.git
cd mistermorph
go build -o "$(go env GOPATH)/bin/morph" ./cmd/mistermorph
```

Initialize state, set an API key, and run one task:

```bash
morph install
export MISTER_MORPH_LLM_API_KEY="YOUR_API_KEY"
morph run "Hello!"
```

`morph install` runs the setup wizard and initializes config, persona, and state in `~/.morph/agent.db`.

Run `morph` to start an interactive terminal chat, equivalent to `morph chat`. The agent runs locally and shares topics and history with Web Console through the same state directory. Chat does not start Console or require a runtime token; use `/topic` to open existing topics and `morph console` when you want the Web UI. Local flags such as `morph --model MODEL` work directly. See [Terminal Chat](docs/chat.md) for details, or `morph --help` for commands and flags.

Use `morph console` to start the Web Console (`morph console serve` and `morph run --task "Hello!"` remain supported). For `run`, pass either positional task text or `--task`, not both; use `--` before task text that starts with a dash.

CLI modes and configuration details: [docs/modes.md](docs/modes.md), [docs/configuration.md](docs/configuration.md)

## What It Includes

- A desktop App (macOS, Linux, Windows) and mobile Console clients (Android, iOS).
- A CLI for interactive chat, one-shot tasks, scripts, automation, and server modes.
- A local Console server for setup, runtime management, scheduling, and monitoring.
- Built-in channel runtimes for Telegram, Slack, LINE, Lark, Mixin, Discord, WeChat, WeCom, WhatsApp, Bluesky, and X, plus JavaScript channel plugins.
- A Go integration layer (`integration/`) for embedding Mister Morph into other projects.
- Built-in tools, a `SKILL.md` skills system, MCP client support, and Claude Code / `.morph-plugin` plugins.
- Security controls for auth profiles, outbound policies, command elevation, approvals, and redaction.

## Documentation

Online docs site: [docs.mistermorph.com](https://docs.mistermorph.com) (source in [web/vitepress/](web/vitepress/README.md))

[Developers](https://docs.mistermorph.com/developers/) covers the Runtime API, Go embedding, plugins, skills and downloadable schemas.

Start here:

- [Desktop & Mobile Apps](docs/app.md)
- [Terminal Chat](docs/chat.md)
- [Runtime Modes](docs/modes.md)
- [Configuration](docs/configuration.md)
- [Troubleshooting](docs/troubleshoots.md)

Reference:

- [Console](docs/console.md)
- [Runtime API](docs/runtime-api.md)
- [Aqua Connection](docs/aqua.md)
- [Tools](docs/tools.md)
- [Memories](docs/memories.md)
- [Skills](docs/skills.md)
- [Plugins](docs/plugins.md)
- [Security](docs/security.md)
- [Integration](docs/integration.md)
- [Architecture](docs/arch/arch.md)

Channel setup:

- [Telegram](docs/channels/telegram.md)
- [Slack](docs/channels/slack.md)
- [LINE](docs/channels/line.md)
- [Lark](docs/channels/lark.md)
- [Mixin Messenger](docs/channels/mixin.md)
- [Discord](docs/channels/discord.md)
- [WeChat](docs/channels/wechat.md)
- [WeCom](docs/channels/wecom.md)
- [WhatsApp](docs/channels/whatsapp.md)
- [Bluesky](docs/channels/bluesky.md)
- [X](docs/channels/x.md)

Full docs index: [docs/README.md](docs/README.md)

## Development

Useful commands:

```bash
./scripts/build-backend.sh --output ./bin/morph
./scripts/build-desktop.sh --release
go test ./...
```

These scripts build the nsh Console (`web/console-nsh/`, using nsh 0.10.1) and the nsh desktop app (`desktop/nsh/`, which also requires Rust). See [docs/console.md](docs/console.md) and [docs/app.md](docs/app.md) for build details.

## Configuration Template

The canonical config template is [assets/config/config.example.yaml](assets/config/config.example.yaml).
Environment variables use the `MISTER_MORPH_` prefix. Full config notes and CLI flags are in [docs/configuration.md](docs/configuration.md).

## Star History

[![Star History Chart](https://api.star-history.com/svg?repos=quailyquaily/mistermorph&type=date&legend=top-left)](https://www.star-history.com/#quailyquaily/mistermorph&type=date&legend=top-left)
