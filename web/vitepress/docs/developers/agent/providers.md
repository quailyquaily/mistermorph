---
title: Custom LLM providers
description: Supply a Go model client directly to the agent engine.
---

# Custom LLM providers

Use [runtime profiles](/guide/llm-routing) for providers already supported by Morph. To implement a different transport in your own Go application, pass an `llm.Client` to [`agent.New`](/guide/agent-level-customization).

## Implement the client

This adapter takes a function owned by your application. It forwards cancellation and deadlines and leaves the request and result types intact.

```go
package adapter

import (
    "context"

    "github.com/quailyquaily/mistermorph/llm"
)

type Complete func(context.Context, llm.Request) (llm.Result, error)

func (call Complete) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
    return call(ctx, req)
}

var _ llm.Client = Complete(nil)
```

## Connect your transport

In your implementation of `Complete`, map `req.Messages` in order and pass the selected `req.Model`. Preserve tool definitions and tool call IDs across requests. Return text in `llm.Result.Text`, structured calls in `ToolCalls` and the provider's usage in `Usage`. Propagate errors so the engine can report a failed step.

```go
client := adapter.Complete(callProvider)
engine := agent.New(client, registry, agent.Config{MaxSteps: 8}, agent.DefaultPromptSpec())
```

Use the same engine setup as the [runnable example](/guide/agent-level-customization), replacing the provider constructor with your adapter. Test a plain answer, a tool call followed by its result, and a canceled request.

[Request and result definitions](https://github.com/quailyquaily/mistermorph/blob/master/llm/llm.go) · [UniAI implementation](https://github.com/quailyquaily/mistermorph/tree/master/providers/uniai)
