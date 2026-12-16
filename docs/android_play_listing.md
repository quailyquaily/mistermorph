# Google Play Listing

The text, images and answers for the Google Play page of **Morph**, the Android app. Paste them into the Play Console when you set up the app (see [Android Release](android_release.md), Part 6). The text follows [iOS App Store Listing](ios_app_store_listing.md), changed for Android.

## Name and short description

The store name stays `Morph - AI Agent`, as on the App Store. Google Play has no keywords field: search reads the name and the descriptions.

| Field | Limit | Text |
| --- | --- | --- |
| App name | 30 characters | Morph - AI Agent |
| Short description | 80 characters | Your self-hosted AI agent: chat, run tasks and plan, on a server you control. |

## Full description

Paste the text below as it stands. It is about 1,500 of the 4,000 characters allowed. It says up front that the app needs a server, so reviewers know to use the demo server from **App access**.

```text
Morph is the Android app for Mister Morph, an open-source AI agent you run on your own computer or server. The app connects to your agent and lets you work with it from anywhere.

Morph needs a Mister Morph server. Install Mister Morph on a Mac, Linux or Windows machine (mistermorph.com/downloads), start its Console, then sign in from the app with the server's address, or scan the QR code it shows.

What you can do

• Chat with your agent in topics, each with its own history and workspace
• Use Solo: one conversation where the agent answers, recalls what you discussed, or starts work in its own topic
• Follow runs as they happen: the tools the agent calls, the files it writes, and what it is waiting on
• Send photos, and save the files the agent makes to your phone
• Speak instead of typing, when your server has a transcription model
• Get a notification when a task in one of your topics finishes or fails
• Plan with todos and scheduled jobs, and see when each one ran
• Review memories, skills, contacts, logs and usage
• Change settings, models and integrations without a terminal

Your server, your data

The app talks only to the server you sign in to. Your messages, files and keys stay on that server and go to the model providers you configure there. Morph has no account system of its own, no ads and no analytics.

Open source

Mister Morph is open source on GitHub (quailyquaily/mistermorph). The same agent also runs as a desktop app, a command-line tool, and on Telegram, Slack, LINE and Lark.
```

The App Store text says "Send photos and files"; the Android app attaches only images so far ([App](app.md)), so this one says photos.

Add a Japanese translation of the name, the short description and the full description under **Main store listing** → **Manage translations**, since the company is Japanese and Japan is likely the first market:

| Field (`ja-JP`) | Limit | Text |
| --- | --- | --- |
| App name | 30 characters | Morph - AI エージェント |
| Short description | 80 characters | 自分のサーバーで動かすセルフホスト型 AI エージェント。チャット、タスク実行、スケジュール管理をどこからでも。 |

```text
Morph は、自分の PC やサーバー上で動かせるオープンソースの AI エージェント「Mister Morph」の Android クライアントアプリです。外出先からでも自分のエージェントに接続して作業を進められます。

ご利用には Mister Morph サーバーが必要です。Mac・Linux・Windows マシンに Mister Morph をインストール（mistermorph.com/downloads）して Console を起動し、アプリからサーバーのアドレスを入力するか QR コードを読み取ってサインインしてください。

主な機能

• トピックごとの履歴とワークスペースでエージェントとチャット
• Solo モード：1 つの会話から質問への回答、過去の記憶の参照、専用トピックでの自律作業を開始
• 実行中のツール呼び出し、生成されたファイル、承認待ちの状態をリアルタイムに確認
• 写真を送信し、エージェントが作成したファイルをスマートフォンに保存
• 音声入力に対応（サーバー側に音声認識モデルが設定されている場合）
• トピック内のタスクが完了・失敗した際にプッシュ通知でお知らせ
• TODO と定期スケジュールジョブ（Cron）の管理・実行履歴の確認
• メモリ、スキル、連絡先、ログ、トークン・コスト使用量の確認
• ターミナルを開かずにモデルや連携設定を変更

あなたのサーバー、あなたのデータ

アプリはサインインしたサーバーとのみ直接通信します。メッセージ、ファイル、API キーはすべてあなた自身のサーバーに留まり、設定したモデルプロバイダーへ直接送信されます。独自のクラウドアカウント基盤や広告、アクセス解析トラッカーは一切ありません。

オープンソース

Mister Morph は GitHub（quailyquaily/mistermorph）で公開されているオープンソースソフトウェアです。デスクトップアプリ、CLI、Telegram・Slack・LINE・Lark でも利用できます。
```

## Graphics

| Asset | Required | Size | Ready file |
| --- | --- | --- | --- |
| App icon | Yes | 512 × 512 PNG, up to 1 MB | `design/store/google-play/play-icon-512.png` (24-bit RGB full-bleed square; Play rounds the corners itself) |
| Feature graphic | Yes | 1024 × 500 JPEG or 24-bit PNG, no transparency | `design/store/google-play/feature-graphic-1024x500.png` (Aojashin optical-camouflage banner) |
| Phone screenshots | 2 to 8 | JPEG or 24-bit PNG, each side 320 to 3,840 pixels, the long side at most twice the short one | `design/store/google-play/screenshots/01-overview-agents.png` .. `05-models-matrix.png` (1170 × 2340, 24-bit RGB, rendered with synthetic mock data) |
| Tablet screenshots | No | The same rules | Only if you want the app shown to tablets |

Regenerate the icon, feature graphic and mock screenshots anytime with:

```bash
python3 design/store/google-play/generate.py
node design/store/google-play/capture_screenshots.mjs
```

## Store settings

| Field | Value |
| --- | --- |
| App category | Productivity |
| Tags | Pick up to five from Play's list, such as Productivity, Personal assistant, Notes |
| Email address | A support address. Play shows it on the store page |
| Website | https://mistermorph.com |
| Phone number (optional) | Leave it empty unless you want calls |
| Privacy policy | https://mistermorph.com/privacy/ (`../mistermorph-website/content/privacy.{en,ja,zh}.md`) |

## App access

Choose **All or some functionality in my app is restricted**, and add one set of instructions:

| Field | Value |
| --- | --- |
| Name | Demo server |
| Username | The demo server's https address |
| Password | Its Console password |
| Any other information | Morph is a client for a self-hosted Mister Morph server. On the first screen, enter the address above as the server, then the password. The demo server is provided for review and has a model configured, so chat answers. |

Keep the demo server running while a review is pending, as for App Review ([iOS Release](ios_release.md), Part 10).

## Content rating

Fill in the questionnaire with a contact email. Morph is an AI chat client: the agent writes text, and users can send it text, photos and voice. It has no violence, sexual content, gambling or purchases of its own, shares no location, and lets users talk only to their own agent, not to other people. Answer the questions about user interaction and AI-generated content accordingly; the rating comes from the answers.

## Target audience and content

- **Target age**: 18 and over only. The app connects to a server the user runs, and lower ages would bring in the Families policy.
- **Appeal to children**: No.

## Data safety

Answer for what leaves the phone. The app sends what the user enters only to the server they sign in to, which the user runs; you receive none of it. The form still asks about data that leaves the device, so declare it, and let the privacy policy say where it goes.

| Question | Answer |
| --- | --- |
| Does your app collect or share any of the required user data types? | Yes |
| Is all of the user data collected by your app encrypted in transit? | No: users may connect to their own server over plain http on their local network |
| Which of the following methods of account creation does your app support? | None: the app signs in to a server; it creates no accounts |
| Do you provide a way for users to request that their data is deleted? | The data stays on the user's own server, where they delete it themselves; say so in the privacy policy |

The data types to declare, each **collected**, **not shared**, **required** for the feature that sends it, for **App functionality** only:

| Category | Data type | When |
| --- | --- | --- |
| Messages | Other in-app messages | What the user writes to the agent |
| Photos and videos | Photos | Photos the user attaches |
| Audio | Voice or sound recordings | Voice input, sent to the server to be transcribed |
| App activity | Other user-generated content | Todos, scheduled jobs and settings the user changes |

Not collected: location, contacts, device IDs, crash logs, diagnostics. The QR scanner's camera frames stay on the phone; the server address it reads is kept on the phone.

## Release notes

Each release's **Release notes** box takes up to 500 characters per language. Use one line and a link to the release's notes on GitHub, `https://github.com/quailyquaily/mistermorph/releases/tag/<tag>`.

Ready in the repository (push `../mistermorph-website` so `mistermorph.com/privacy/` goes live):

- [x] **Privacy policy URL**: `https://mistermorph.com/privacy/` (`../mistermorph-website/content/privacy.{en,ja,zh}.md`)
- [x] **App icon (512 × 512)**: `design/store/google-play/play-icon-512.png`
- [x] **Feature graphic (1024 × 500)**: `design/store/google-play/feature-graphic-1024x500.png`
- [x] **Phone screenshots (1170 × 2340, mock data)**: `design/store/google-play/screenshots/01-overview-agents.png` .. `05-models-matrix.png`
- [x] **Japanese translation (`ja-JP`)** of the store text (above)
