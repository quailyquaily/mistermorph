---
title: Create Your Own AI Agent
description: Use the integration package provided by Mister Morph to embed an AI agent into your Go program.
---

# Create Your Own AI Agent

`integration` wraps Mister Morph's agent loop, built-in tools, skills, Guard policies, and channel runners into a clean Go API so you can embed an AI agent with minimal setup.

## Minimal Example

In a new directory, initialize a Go module and add the integration package.

```bash
go mod init example.com/my-agent
go get github.com/quailyquaily/mistermorph/integration
```

Save the following program as `main.go`. Set `OPENAI_API_KEY` in your environment and run `go run .` from the module directory.

```go
package main

import (
  "context"
  "fmt"
  "os"

  "github.com/quailyquaily/mistermorph/agent"
  "github.com/quailyquaily/mistermorph/integration"
)

func main() {
  cfg := integration.DefaultConfig()
  cfg.AddPromptBlock("[[ Project Policy ]]\n- Answer in French by default.")
  cfg.Set("llm.inference_provider", "openai")
  cfg.Set("llm.model", "gpt-5.4")
  cfg.Set("llm.api_key", os.Getenv("OPENAI_API_KEY"))

  rt, err := integration.NewChecked(cfg)
  if err != nil {
    panic(err)
  }
  defer rt.Close()

  final, _, err := rt.RunTask(context.Background(), "Hello!", agent.RunOptions{})
  if err != nil {
    panic(err)
  }

  fmt.Println("Agent:", final.Output)
}
```

Key calls:
- `cfg.AddPromptBlock(...)`: appends a static policy block to the system prompt.
- `cfg.Set(...)`: overrides any setting from [Config Fields](/guide/config-reference).
- `integration.NewChecked(cfg)`: validates configuration and builds an immutable runtime snapshot (`defer rt.Close()` cleans up warm coding CLI sessions and usage recorders).
- `rt.RunTask(...)`: runs a one-shot task and returns the final output.

Continue with [Embedding with Go](/guide/build-your-own-agent-advanced) or [register a custom tool](/developers/agent/tools).

## Working Demos in the Repository

- [`demo/embed-go/`](https://github.com/quailyquaily/mistermorph/tree/master/demo/embed-go) — Go library embedding (one-shot task, Telegram bot, Slack bot)
- [`demo/embed-console/`](https://github.com/quailyquaily/mistermorph/tree/master/demo/embed-console) — expose `rt.ServeRuntimeAPI(...)` so a Console UI can chat with and monitor your Go program ([Connect a Console to Your Program](/guide/connect-console))
- [`demo/embed-cli/`](https://github.com/quailyquaily/mistermorph/tree/master/demo/embed-cli) — invoke `morph` as a subprocess
