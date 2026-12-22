# Mister Morph

AI Agent 向けのデスクトップ App、CLI、そして再利用可能な Go ランタイムです。

他の言語：[English](../../README.md) | [简体中文](../zh-CN/README.md)

まず試すなら、[ダウンロードページ](https://mistermorph.com/downloads/) からデスクトップ App を入手するのが最短です。Console UI を同梱し、ローカルバックエンドの起動から初回セットアップまで案内します。

## Mister Morph を選ぶ理由

- 🖥️ App 起点のセットアップ: デスクトップ App で迷わず始められ、サーバー運用やスクリプト自動化には CLI を使えます。
- 🧩 再利用可能な Go コア: デスクトップ App、CLI、Console バックエンドとして動かすほか、他の Go プロジェクトへ組み込むこともできます。
- 🤝 マルチエージェント連携: [Aqua](https://mistermorph.com/aqua) と Agent Link により、複数の Agent が会話し、計画し、協調できます。
- 🛠️ 実用的な拡張性: 組み込みツール、`SKILL.md` スキル、プラグイン（Hooks、Canvas、JS チャネル）、Go 組み込みでローカル利用から自動化まで対応します。
- 🔒 セキュリティ重視の設計: Auth Profiles、送信先ポリシー、特権昇格の承認、秘匿化が標準で組み込まれています。

## クイックスタート

### デスクトップ App（推奨）

1. [ダウンロードページ](https://mistermorph.com/downloads/) から対象プラットフォームの配布物を取得します（全リリースと変更履歴は [mistermorph.com/releases](https://mistermorph.com/releases/)、[GitHub Releases](https://github.com/quailyquaily/mistermorph/releases) には直近 10 件を掲載）：
   - macOS: `MrMorph-darwin-arm64.dmg`
   - Linux: `MrMorph-linux-amd64.AppImage` または `MrMorph-linux-amd64.deb`
   - Windows: `MrMorph-windows-amd64.zip`
2. App を起動します。
3. 初回セットアップを完了し、Agent を使い始めます。

ビルド、パッケージ、プラットフォーム別メモは [../app.md](../app.md) を参照してください。

### CLI

CLI をインストールします：

```bash
curl -fsSL -o /tmp/install-mistermorph.sh https://raw.githubusercontent.com/quailyquaily/mistermorph/refs/heads/master/scripts/install-release.sh
sudo bash /tmp/install-mistermorph.sh
```

またはソースからビルドします：

```bash
git clone https://github.com/quailyquaily/mistermorph.git
cd mistermorph
go build -o "$(go env GOPATH)/bin/morph" ./cmd/mistermorph
```

初期設定を行い、API Key を設定してタスクを 1 回実行します：

```bash
morph install
export MISTER_MORPH_LLM_API_KEY="YOUR_API_KEY"
morph run "Hello!"
```

`morph install` はセットアップウィザードを起動し、設定・Persona・初期状態を `~/.morph/agent.db` に保存します。

引数なしで `morph`（`morph chat` と同等）を実行するとターミナルチャットが始まります。Agent はローカルで動作し、同じ状態ディレクトリを通じて Web Console とトピックや履歴を共有します（Console の起動やトークン設定は不要です）。`/topics` で既存トピックを開き、ブラウザ UI が必要なときは `morph console` を使います（従来の `morph console serve` や `morph run --task "Hello!"` も引き続き利用できます）。詳細は [../chat.md](../chat.md) または `morph --help` を参照してください。

CLI モードと設定の詳細は [../modes.md](../modes.md) と [../configuration.md](../configuration.md) を参照してください。

## Mister Morph に含まれるもの

- デスクトップ App（macOS、Linux、Windows）およびモバイル Console クライアント（Android、iOS）
- 対話チャット、単発タスク、スクリプト、自動化、サーバーモード向けの CLI
- 設定、ランタイム管理、ジョブスケジュール、監視を行うローカル Console サーバー
- Telegram、Slack、LINE、Lark、Mixin、Discord、WeChat、WeCom、WhatsApp、Bluesky、X の組み込みチャネルランタイムと JavaScript チャネルプラグイン
- 他プロジェクトへ組み込める Go 統合レイヤー（`integration/`）
- 組み込みツール群、`SKILL.md` スキルシステム、MCP クライアント、Claude Code / `.morph-plugin` プラグイン
- Auth Profiles、送信先ポリシー、特権昇格の承認、秘匿化などのセキュリティ制御

## ドキュメント

オンラインドキュメント：[docs.mistermorph.com](https://docs.mistermorph.com)

まず読むもの：

- [デスクトップ & モバイル App](../app.md)
- [ターミナルチャット](../chat.md)
- [モード](../modes.md)
- [設定](../configuration.md)
- [トラブルシュート](../troubleshoots.md)

リファレンス：

- [Console](../console.md)
- [Runtime API](../runtime-api.md)
- [Aqua 通信](../aqua.md)
- [Tools](../tools.md)
- [Memories](../memories.md)
- [Skills](../skills.md)
- [Plugins](../plugins.md)
- [Security](../security.md)
- [Integration](../integration.md)
- [Architecture](../arch/arch.md)

チャネル設定：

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

完全なドキュメント一覧は [../README.md](../README.md) を参照してください。

## 開発

よく使うローカルコマンド：

```bash
./scripts/build-backend.sh --output ./bin/morph
./scripts/build-desktop.sh --release
go test ./...
```

これらのスクリプトは nsh (0.10.1) ベースの Console (`web/console-nsh/`) と、Rust を使うデスクトップシェル (`desktop/nsh/`) をビルドします。詳細は [../console.md](../console.md) と [../app.md](../app.md) を参照してください。

## 設定テンプレート

正規の設定テンプレートは [../../assets/config/config.example.yaml](../../assets/config/config.example.yaml) にあります。
環境変数は `MISTER_MORPH_` プレフィックスを使います。設定と代表的な flags の詳細は [../configuration.md](../configuration.md) にまとめています。
