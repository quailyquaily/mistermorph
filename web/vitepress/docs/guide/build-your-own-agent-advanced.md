---
title: "Embedding with Go"
description: Configure a runtime and choose how your application starts and manages tasks.
---

<span id="create-your-own-ai-agent-advanced"></span>

# Embedding with Go

## Config Layer

`integration.Config` is the only explicit config entry point in the `integration` package.

Your host program can read environment variables, config files, or a database, write the final values into `Config`, then pass it to `integration.NewChecked(cfg)`.

### Example

```go
cfg := integration.DefaultConfig()
cfg.Set("llm.inference_provider", "openai")
cfg.Set("llm.model", "gpt-5.4")
cfg.Set("llm.api_key", os.Getenv("OPENAI_API_KEY"))
```

### Override Defaults

Mister Morph itself supports CLI flags, environment variables, and `config.yaml`.
As an embedding user, you can use any configuration source you prefer, then call `Set(key, value)` to override any default value. Any field from `config.yaml` can be set this way. See [Config Fields](/guide/config-reference).

### Feature Toggles

`Features.*` controls optional runtime features. The current toggles are:

- `PlanTool`: whether to register the runtime helper tool `plan_create`.
- `Guard`: whether to inject guard into the runtime.
- `Skills`: whether to enable skill loading during prompt construction.

### Built-in Tools

`BuiltinToolNames` controls which built-in tools are enabled. Leave it empty to include all built-ins.

### Custom Prompt

If you want prompt customization at the `integration` layer, use `cfg.AddPromptBlock(...)`.

These blocks are appended to the end of the system prompt automatically.

### Inspectors

Mister Morph provides inspector options so you can inspect lower-level LLM behavior:

```go
cfg.Inspect.Prompt = true
cfg.Inspect.Request = true
cfg.Inspect.DumpDir = "./dump"
```

This writes detailed prompt and request dumps into the dump directory.

### LLM Routing Policies

Similarly, you can override `llm.routes.*` to customize which LLM route is used by each purpose.

You can define multiple profiles under `llm.profiles`, then use a route like this to require one feature to use a specific profile:

```go
// Use the profile named reasoning when creating plans.
cfg.Set("llm.routes.plan_create", "reasoning")
```

Full route rules and examples are documented separately in [LLM Routing Policies](/guide/llm-routing).

### Switch Main LLM Profile at Runtime

If your host app needs a model picker, `integration.Runtime` can inspect and override the current `main_loop` profile at runtime.

```go
profiles, err := rt.ListLLMProfiles()
if err != nil {
  panic(err)
}

selection, err := rt.GetLLMProfileSelection()
if err != nil {
  panic(err)
}

fmt.Println("mode:", selection.Mode)

if len(profiles) > 0 {
  if err := rt.SetLLMProfile(profiles[0].Name); err != nil {
    panic(err)
  }
}

rt.ResetLLMProfile()
```

Important semantics:

- This state is scoped to one `integration.Runtime` instance.
- `SetLLMProfile(...)` only overrides `main_loop`.
- `ResetLLMProfile()` returns to the configured `llm.routes.main_loop` policy.
- If `main_loop` uses weighted `candidates`, `GetLLMProfileSelection()` reports the strategy as candidates instead of pretending there is one fixed profile.

### Config Snapshot

Once configuration is complete, call `rt, err := integration.NewChecked(cfg)` (and `defer rt.Close()`) to validate, snapshot the config, and create the agent runtime.

## Custom Tools

<span id="custom-tool-example"></span>

[Custom Go tools](/developers/agent/tools) — Implement a tool, describe its arguments and register it with the runtime.

## Runtime Execution Modes

### Prepared Engine API

Use this when you want lifecycle control, session reuse, explicit cleanup, or your own scheduling/orchestration layer.

- Controlled lifecycle: you decide when to call `Cleanup()`.
- Reusability: reuse the same `prepared.Engine` across multiple runs.
- Per-run flexibility: each `Run` call can receive different `RunOptions` such as `History`, `Meta`, or `OnStream`.
- Better orchestration: you can access both `prepared.Model` and `Engine` directly.

```go
prepared, err := rt.NewRunEngine(context.Background(), task)
if err != nil {
  panic(err)
}
defer prepared.Cleanup()

final, runCtx, err := prepared.Engine.Run(context.Background(), task, agent.RunOptions{
  Model: prepared.Model,
})
if prepared.SaveFoundTools != nil {
  prepared.SaveFoundTools(runCtx)
}
```

### Convenience API

This is a good fit for one-shot tasks. If you need a custom registry, engine reuse, or explicit lifecycle control, prefer `PreparedRun`.

```go
final, runCtx, err := rt.RunTask(context.Background(), task, agent.RunOptions{})
_ = final
_ = runCtx
_ = err
```

If the host needs a task id, run id, and optional task journal records for later observation, use `RunTaskWithOptions`:

```go
result, err := rt.RunTaskWithOptions(context.Background(), task, integration.RunTaskOptions{
  Agent: agent.RunOptions{},
  LLMProfile: "cheap",            // optional; applies only to this task
  PersistTask: true,
  TopicID: "support-thread-123", // optional
  TraceID: "http-request-123",   // optional external correlation id
})
if err != nil {
  panic(err)
}

fmt.Println(result.TaskID)
fmt.Println(result.Final.Output)
```

`LLMProfile` overrides the primary route for this call only. Leave it empty to follow the configured default route; it does not change the runtime-wide profile selection.

`RunTaskWithOptions` writes task lifecycle records only when `PersistTask` is true.

### Context Compaction

Every engine created by `integration` uses the `context_compaction.*` settings. Compaction is enabled by default. The engine can compact older messages when the input approaches the context limit, or after the provider returns a context-length error.

For `RunTask(...)` and `RunTaskWithOptions(...)`, the host owns conversation state:

- Without `ContextCheckpointStore`, the engine uses a run-local store. Compaction can help the current run, but its checkpoint is discarded afterward.
- To retain a checkpoint across calls, provide a per-conversation implementation of `agent.ContextCheckpointStore` together with stable `HistoryBoundaries`.
- Before the next call, load the checkpoint and remove history through `checkpoint.CoveredThrough`; otherwise both the checkpoint and the messages it replaces will be sent.

The one-shot Integration APIs do not dispatch runtime commands. Passing `/compact` as task text alone runs it as a normal task. Set `ContextCompactionOnly` explicitly to request one manual compaction:

```go
_, _, err := rt.RunTask(ctx, "/compact", agent.RunOptions{
  History:                history,
  HistoryBoundaries:      historyBoundaries,
  ContextCheckpointStore: checkpointStore, // one store per conversation
  ContextCompactionOnly:  true,
})
```

`NewTelegramBot(...)`, `NewSlackBot(...)`, and the other channel bot constructors already manage checkpoint state per conversation and recognize `/compact`. See [Commands](/guide/runtime-commands).

## Channel Integration

<span id="telegram"></span><span id="slack"></span>

[Channel integration](/developers/agent/channels) — Connect a Go runtime to Telegram or Slack.

## Manage It from a Console

Serve the runtime API with `rt.ServeRuntimeAPI(...)` and add the program to a Console as an endpoint: you can then chat with it, with its own tools, and watch the tasks it runs. See [Connect a Console to Your Program](/guide/connect-console).
