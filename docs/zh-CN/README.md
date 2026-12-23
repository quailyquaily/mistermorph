# Mister Morph

面向 AI Agent 的桌面 App、CLI，以及可复用的 Go 运行时。

其他语言：[English](../../README.md) | [日本語](../ja-JP/README.md)

想先体验 Mister Morph，推荐从 [下载页面](https://mistermorph.com/downloads/) 获取桌面 App。它自带 Console UI、自动启动本地后端，并在首次启动时引导完成配置。

## 为什么选择 Mister Morph

- 🖥️ App 优先的上手路径：用桌面 App 快速开始；需要服务器或脚本自动化时使用 CLI。
- 🧩 可复用的 Go 核心：既可以作为桌面 App、CLI、Console 后端运行，也可以嵌入到你的 Go 项目中。
- 🤝 多智能体连接：[Aqua](https://mistermorph.com/aqua) 与 Agent Link 让多个 Agent 彼此对话、共同规划与协作。
- 🛠️ 实用的扩展模型：内置工具、`SKILL.md` 技能、插件（Hooks、Canvas、JS 渠道插件）与 Go 嵌入层，覆盖本地使用与自动化集成。
- 🔒 内建安全机制：Auth Profiles、出站策略、命令提权审批与敏感信息脱敏开箱即用。

## 快速开始

### 桌面 App（推荐）

1. 从 [下载页面](https://mistermorph.com/downloads/) 获取对应平台的安装包（全部版本与更新日志见 [mistermorph.com/releases](https://mistermorph.com/releases/)；[GitHub Releases](https://github.com/quailyquaily/mistermorph/releases) 保留最近 10 个版本）：
   - macOS: `MrMorph-darwin-arm64.dmg`
   - Linux: `MrMorph-linux-amd64.AppImage` 或 `MrMorph-linux-amd64.deb`
   - Windows: `MrMorph-windows-amd64.zip`
2. 打开 App。
3. 完成首次引导并开始使用 Agent。

构建、打包与平台说明见：[../app.md](../app.md)

### CLI

安装 CLI：

```bash
curl -fsSL -o /tmp/install-mistermorph.sh https://raw.githubusercontent.com/quailyquaily/mistermorph/refs/heads/master/scripts/install-release.sh
sudo bash /tmp/install-mistermorph.sh
```

或从源码构建：

```bash
git clone https://github.com/quailyquaily/mistermorph.git
cd mistermorph
go build -o "$(go env GOPATH)/bin/morph" ./cmd/mistermorph
```

初始化状态目录、设置 API Key 并运行一次任务：

```bash
morph install
export MISTER_MORPH_LLM_API_KEY="YOUR_API_KEY"
morph run "Hello!"
```

`morph install` 会启动初始化向导，并将配置、Persona 与初始状态写入 `~/.morph/agent.db`。

直接运行 `morph`（等同于 `morph chat`）即可进入终端交互对话。Agent 在本地运行，并通过同一个状态目录与 Web Console 共享会话主题和历史记录，无需先启动 Console 或配置访问令牌。使用 `/topics` 可切换已有会话，需要浏览器界面时运行 `morph console`（兼容旧版 `morph console serve` 与 `morph run --task "Hello!"`）。终端聊天详情见 [../chat.md](../chat.md)，或运行 `morph --help` 查看命令与参数。

CLI 模式与配置说明见：[../modes.md](../modes.md)、[../configuration.md](../configuration.md)

## Mister Morph 包含什么

- 桌面 App（macOS、Linux、Windows）与移动端 Console 客户端（Android、iOS）。
- 支持终端对话、单次任务、脚本自动化与服务模式的 CLI。
- 提供设置、运行态管理、定时任务与监控界面的本地 Console 服务。
- 内置 Telegram、Slack、LINE、Lark、Mixin、Discord、WeChat、WeCom、WhatsApp、Bluesky、X 渠道运行时，并支持 JavaScript 渠道插件。
- 可嵌入其他 Go 项目的集成层（`integration/`）。
- 内置工具、`SKILL.md` 技能系统、MCP 客户端与 Claude Code / `.morph-plugin` 插件系统。
- Auth Profiles、出站策略、提权审批与日志脱敏等安全控制。

## 文档导航

在线文档站点：[docs.mistermorph.com](https://docs.mistermorph.com)

入门：

- [桌面与移动 App](../app.md)
- [终端对话](../chat.md)
- [运行模式](../modes.md)
- [配置](../configuration.md)
- [故障排查](../troubleshoots.md)

参考：

- [Console](../console.md)
- [Runtime API](../runtime-api.md)
- [Aqua 通讯](../aqua.md)
- [Tools](../tools.md)
- [Memories](../memories.md)
- [Skills](../skills.md)
- [Plugins](../plugins.md)
- [Security](../security.md)
- [Integration](../integration.md)
- [Architecture](../arch/arch.md)

渠道接入：

- [Telegram](../channels/telegram.md)
- [Slack](../channels/slack.md)
- [LINE](../channels/line.md)
- [Lark](../channels/lark.md)
- [Mixin Messenger](../channels/mixin.md)
- [Discord](../channels/discord.md)
- [WeChat](../channels/wechat.md)
- [WeCom](../channels/wecom.md)
- [WhatsApp](../channels/whatsapp.md)
- [Bluesky](../channels/bluesky.md)
- [X](../channels/x.md)

完整文档索引：[../README.md](../README.md)

## 开发

常用本地命令：

```bash
./scripts/build-backend.sh --output ./bin/morph
./scripts/build-desktop.sh --release
go test ./...
```

上述脚本会构建基于 nsh（0.10.1）的 Console（`web/console-nsh/`）以及需要 Rust 工具链的桌面壳（`desktop/nsh/`）。本地构建细节见：[../console.md](../console.md) 与 [../app.md](../app.md)。

## 配置模板

规范配置模板位于 [../../assets/config/config.example.yaml](../../assets/config/config.example.yaml)。
环境变量统一使用 `MISTER_MORPH_` 前缀。完整配置说明与常用 flags 见 [../configuration.md](../configuration.md)。
