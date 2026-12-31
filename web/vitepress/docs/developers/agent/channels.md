---
title: Channel integration
description: Connect a Go runtime to Telegram or Slack.
---

# Channel integration

Create [a Go runtime](/guide/build-your-own-agent) first. Pass a cancelable `ctx` to the runner. Its `Run` method blocks until shutdown or an error. Start one runner per account.

## Telegram

```go
tg, err := rt.NewTelegramBot(integration.TelegramOptions{BotToken: os.Getenv("MISTER_MORPH_TELEGRAM_BOT_TOKEN")})
if err != nil {
  return err
}
defer tg.Close()
return tg.Run(ctx)
```

The Telegram runner runs the built-in `channel-telegram` plugin, the same one `morph telegram` runs. `TelegramOptions.Hooks` is deprecated: the hooks observed the Go runtime that the plugin replaced, and are no longer called.

## Slack

```go
sl, err := rt.NewSlackBot(integration.SlackOptions{
  BotToken: os.Getenv("MISTER_MORPH_SLACK_BOT_TOKEN"),
  AppToken: os.Getenv("MISTER_MORPH_SLACK_APP_TOKEN"),
})
if err != nil {
  return err
}
defer sl.Close()
return sl.Run(ctx)
```
