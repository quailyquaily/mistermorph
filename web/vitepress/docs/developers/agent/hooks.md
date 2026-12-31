---
title: Prompts and hooks
description: Control the system prompt and intercept steps, tool calls and final answers.
---

# Prompts and hooks

For a static instruction, call `cfg.AddPromptBlock(...)` before `integration.NewChecked(cfg)`. For per-step control, use the [agent engine](/guide/agent-level-customization) and pass options to `agent.New`.

## Inject Prompt Blocks with `PromptSpec`

```go
spec := agent.DefaultPromptSpec()
spec.Blocks = append(spec.Blocks, agent.PromptBlock{
  Content: "[[ Project Policy ]]\nAlways include trace_id in external API calls.",
})

engine := agent.New(client, reg, agentCfg, spec)
```

## Replace Prompt Builder

```go
engine := agent.New(
  client,
  reg,
  agentCfg,
  spec,
  agent.WithPromptBuilder(func(reg *tools.Registry, task string) string {
    return "your fully custom system prompt"
  }),
)
```

## Other Low-Level Hooks & Options

- `agent.WithHook(...)` (runs once per step before the LLM call)
- `agent.WithToolHooks(...)` (pre/post tool execution hooks)
- `agent.WithStopHook(...)` (inspect or reject final answers before returning)
- `agent.WithEngineToolsConfig(...)` (`spawn` / `coder` availability, role sets, concurrency)
- `agent.WithCodeMode(...)` and `agent.WithToolSearch(...)`
- `agent.WithGuard(...)`
- `agent.WithParamsBuilder(...)`
- `agent.WithOnToolSuccess(...)`
- `agent.WithFallbackFinal(...)`
- `agent.WithPlanStepUpdate(...)`


## Check a tool call

A `Before` hook can return a message to refuse a call. Use `Confine` to inspect the final arguments after input rewrites. These hooks also apply to child runs.

```go
policy := agent.WithToolHooks(agent.ToolHooks{
    Confine: func(ctx context.Context, call agent.ToolCall) string {
        if call.Name == "write_file" {
            return "This review cannot write files."
        }
        return ""
    },
})
engine := agent.New(client, reg, agentCfg, spec, policy)
```

This example blocks one tool. For read-only access, restrict the tool registry and workspace permissions too. Other tools can modify files.

[Prompt architecture](/guide/prompt-architecture) · [Engine options](https://github.com/quailyquaily/mistermorph/blob/master/agent/engine.go)
