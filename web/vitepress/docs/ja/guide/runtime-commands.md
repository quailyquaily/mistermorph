---
title: コマンド
description: chat、Console、channel runtime で使えるコマンド。
---

# コマンド

コマンドは、interactive chat、Console task、channel runtime の中で送る、`/` で始まるメッセージです。

> Slack では `/` が Slack 自身の command system を起動するため、`/` の前に空白を入れます。例: ` /models`
>
> Slack の group chat では bot を明示してコマンドを送る必要があります。Telegram の group chat では `/models@BotName` のような通常の bot command を使えます。
>
> Mixin の group chat では、`@7000123456 /models` のように bot の Mixin ID mention をコマンドの前に付けます。
>
> Discord では、これらのコマンドは slash command としても登録されます。サーバーでコマンドを入力するときは、`@Morph /models` のように bot をメンションします。

## 共通コマンド

次のコマンドは CLI chat、Console Web、Telegram、Slack、LINE、Lark、Mixin Messenger、Discord、WeChat、WhatsApp で使えます。

| コマンド | 内容 |
|---|---|
| `/help` | 現在使えるコマンドを表示します。 |
| `/stop` | この conversation で実行中の task を停止します。 |
| `/models` | 現在の model を表示します。 |
| `/think <task>` | `think` LLM route で task を実行します。 |
| `/skills` | 現在の skills を表示します。 |
| `/ctx` | 現在の conversation の context window 使用量を表示します。 |
| `/ctx compact` | 古い conversation context を checkpoint に圧縮します。 |
| `/workspace` | 現在の workspace directory を表示します。 |

`/stop` は、同じ runtime、同じ conversation、topic、thread の active task だけを対象にします。実行中の task がなければ `🤔` を返します。停止リクエストを受け付けると `👌` を返します。

task の実行中に通常の non-command message を送ると、新しい task は作らず、その同じ task への steer input として扱います。steer を受け付けると `👌` を返します。task はあるが steer を受け付けられない場合は `😵‍💫` を返します。

`/clear` は会話履歴を消します。CLI chat、Console Web、Telegram、Mixin Messenger、Discord、WeChat、WhatsApp、Bluesky と X のダイレクトメッセージで使えます。以前の名前 `/reset` も引き続き使えます。

`/ctx` は LLM を呼びません。まだ agent turn の使用量が記録されていない場合は、記録がないことを表示します。

`/ctx compact` は自動圧縮のしきい値を確認せず、checkpoint 用の LLM request を 1 回だけ実行します。通常の agent loop には入らず、コマンドと成功メッセージは conversation history に追加されません。context compaction が無効な場合や、安全に圧縮できる history prefix がない場合はエラーを返します。

`/workspace` は次の形に対応しています。

| コマンド | 内容 |
|---|---|
| `/workspace` | 現在の workspace directory を表示します。 |
| `/workspace attach <dir>` | workspace directory を設定または置き換えます。 |
| `/workspace detach` | 現在の workspace を外します。 |

`/models` は次の形に対応しています。

| コマンド | 内容 |
|---|---|
| `/models` | 現在の model を表示します。 |
| `/models list` | 設定済みの model profile を一覧表示します。 |
| `/models set <profile_name>` | 現在の model を切り替えます。 |
| `/models reset` | model selection を自動モードに戻します。 |

`/think` では、コマンドの後ろに task を書きます。

| コマンド | 内容 |
|---|---|
| `/think <task>` | コマンド prefix を取り除き、`llm.routes.think` を解決し、その task だけ `reasoning_effort=xhigh` を適用します。 |

## CLI Chat 専用コマンド

次のコマンドは `mistermorph chat` でのみ使えます。

| コマンド | 内容 |
|---|---|
| `/exit` | chat session を終了します。 |
| `/quit` | chat session を終了します。 |
| `/clear` | 現在の conversation history を消します。 |
| `/init` | 現在の project に `AGENTS.md` を生成します。 |
| `/update` | `AGENTS.md` を再生成し、既存ファイルを上書きします。 |

## Telegram 専用コマンド

次のコマンドは Telegram でのみ使えます。

| コマンド | 内容 |
|---|---|
| `/id` | 現在の Telegram chat id と chat type を表示します。 |
| `/clear` | その chat の履歴、sticky skills、known mentions、init state を消します。 |

## Mixin Messenger 専用コマンド

| コマンド | 内容 |
|---|---|
| `/id` | 現在の Mixin conversation UUID と type を表示します。 |
| `/clear` | conversation history、sticky skills、checkpoint state を消します。 |

## Discord 専用コマンド

| コマンド | 内容 |
|---|---|
| `/id` | 現在の chat id（`discord:<channel_id>`）、サーバー ID、type、自分のユーザー参照を表示します。 |
| `/clear` | conversation history、sticky skills、checkpoint state を消します。 |
| `/approve <id>`、`/deny <id>` | 保留中の承認を決定します。承認メッセージにもボタンがあります。 |

## WeChat と WhatsApp

| コマンド | 内容 |
|---|---|
| `/id` | chat id（`wechat:<user_id>` または `whatsapp:<user_id>`）、自分のユーザー参照、bot または agent のアカウントを表示します。 |
| `/approve <id>`、`/deny <id>` | 保留中の承認を決定します。 |
