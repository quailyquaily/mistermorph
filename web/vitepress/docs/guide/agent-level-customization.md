---
title: Agent engine
description: Low-level customization beyond integration runtime APIs.
---

<span id="agent-level-customization"></span>

# Agent engine

Use this page when you need behavior not exposed by `integration.Runtime`.

## Minimal Runnable Example (Agent Low-Level API)

This example uses `agent.New(...)` directly, without `integration.Runtime`.

```go
package main

import (
  "context"
  "fmt"
  "os"

  "github.com/quailyquaily/mistermorph/agent"
  "github.com/quailyquaily/mistermorph/providers/uniai"
  "github.com/quailyquaily/mistermorph/tools"
)

func main() {
  client, err := uniai.New(uniai.Config{
    Provider: "openai",
    Endpoint: "https://api.openai.com",
    APIKey:   os.Getenv("OPENAI_API_KEY"),
    Model:    "gpt-5.4",
  })

  if err != nil {
    panic(err)
  }

  reg := tools.NewRegistry() // minimal example: no tools

  spec := agent.DefaultPromptSpec()
  spec.Blocks = append(spec.Blocks, agent.PromptBlock{
    Content: "[[ Runtime Rule ]]\nAnswer in one short paragraph.",
  })

  eng := agent.New(client, reg, agent.Config{
    MaxSteps:        8,
    ParseRetries:    2,
    ToolRepeatLimit: 3,
  }, spec)

  final, _, err := eng.Run(context.Background(), "Introduce yourself", agent.RunOptions{
    Model: "gpt-5.4",
  })
  if err != nil {
    panic(err)
  }

  fmt.Println(final.Output)
}
```

## Typical Cases

- inject dynamic prompt blocks from code per task
- replace system prompt rendering logic
- inject extra LLM request params
- customize tool success/fallback handling

<span id="inject-prompt-blocks-with-promptspec"></span><span id="replace-prompt-builder"></span><span id="other-low-level-hooks-options"></span>

## Prompts and hooks

[Configure the prompt and intercept tool calls](/developers/agent/hooks) or [supply your own model client](/developers/agent/providers).

## Scope Boundary

- custom tool registration: [Custom Go tools](/developers/agent/tools)
- Telegram channel integration: [Channel integration](/developers/agent/channels)

## Recommendation

Prefer `integration` by default. Static prompt blocks are now supported via `integration.Config.AddPromptBlock(...)`. Move to this level only when you need capabilities that `integration` still does not expose, such as per-task dynamic prompt shaping or full system prompt replacement.
