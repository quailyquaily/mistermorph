# Runtime Layers

This document explains the runtime layering used by channel runtimes such as Telegram, Slack, LINE, Lark, and Console.

The short version:

- The **adapter layer** decides whether an inbound event should become a task.
- **`runtimecore`** decides when and where an accepted task runs, and drives task status transitions.
- **`daemonruntime.TaskView`** holds the current task metadata view.
- **`taskruntime`** executes the accepted task through the agent engine.

## Three Layers

### 1. Adapter Layer

This is channel-owned logic.

It includes:

- inbound transport handling
- event parsing
- group trigger / addressing
- image download
- reply strategy
- reaction policy
- task source mapping (conversation and participants)

The key question at this layer is:

> Should this inbound event become a task at all?

If the answer is no, execution stops here.

### 2. `runtimecore`

This is the worker and lifecycle layer.

It includes:

- per-conversation queue (`16` waiting jobs; when full, new messages on Telegram, Slack, Discord, and account DM channels are rejected immediately with a busy reply and a `canceled` task record)
- per-conversation worker
- task status transitions
- writing queued/running/done/failed snapshots into the runtime task view
- version/reset handling

The key question at this layer is:

> This task was accepted. When does it run, in which conversation lane, and what is its status?

`runtimecore` does **not** know prompt details, tool registration, or LLM wiring.
It also does **not** own the storage format; it only updates the injected task view.

### 3. `taskruntime`

This is the run-one-task execution layer.

It includes:

- main / plan client wiring
- runtime tool registration
- prompt assembly with sticky skills
- shared prompt blocks
- guard wiring
- `agent.Engine` construction

The key question at this layer is:

> This task is already accepted and scheduled. How do we actually run it and get a final result?

`taskruntime` does **not** decide whether a group message should be accepted.

## Sequence

```text
Inbound message
    |
    v
Adapter layer
    - parse event
    - group trigger / addressing
    - channel-specific preprocessing
    |
    +--> rejected
    |      - ignore / append lightweight history / maybe react
    |      - stop
    |
    +--> accepted
           |
           v
runtimecore
    - enqueue by conversation key
    - select worker
    - mark queued/running/done/failed
    - handle reset/version
           |
           +--> daemonruntime.TaskView
           |      - MemoryStore, ConsoleFileStore, or FileTaskStore
           |      - powers /tasks and optional /topics APIs
           |
           v
channel run*Task wrapper
    - build channel-specific registry additions
    - build channel-specific current message
    - attach task source context
           |
           v
taskruntime.Run(...)
    - register runtime tools
    - build prompt
    - apply shared prompt blocks
    - apply optional channel prompt block
    - run agent.Engine
           |
           v
result
    - final output
    - loaded skills
    - agent context
```

## One Concrete Example

Using Slack as the example:

1. Slack adapter logic receives a message.
2. Group trigger logic decides whether the bot should respond.
3. If accepted, a `slackJob` is enqueued into the conversation worker.
4. `runtimecore` runs that job in order for that chat.
5. `runSlackTask(...)` prepares Slack-specific data.
6. `taskruntime.Run(...)` executes the shared prompt/tool/engine path.
7. Slack runtime publishes output back to Slack and updates history/state.

Telegram and Discord follow the same steps inside the plugin channel runtime (`internal/channelruntime/pluginchannel/`), with the platform side written in JavaScript.

This means:

- group trigger is **before** `runtimecore`
- worker/lifecycle is **inside** `runtimecore`
- task metadata view is a sidecar updated during lifecycle changes
- actual shared task execution is **inside** `taskruntime`

## Why This Split Exists

Without the split, each channel runtime had to duplicate two different categories of logic:

- scheduling/lifecycle logic
- task execution wiring

Those two categories change for different reasons:

- worker/lifecycle changes are about concurrency, ordering, reset semantics, and daemon task state
- task execution changes are about prompt/tool/LLM/guard wiring
- task view/storage changes are about query semantics, persistence, replay, and admin API reads

So they should not live in the same abstraction.

## Rule of Thumb

When reading or changing code, use this rule:

- **"Should we respond?" or "How do we talk to this platform?"** -> adapter layer
- **"When does this job run?" or "What task status should it have?"** -> `runtimecore`
- **"How is the accepted task exposed to `/tasks` or persisted to disk?"** -> `daemonruntime.TaskView`
- **"How do we run the accepted task through the agent?"** -> `taskruntime`

## Code Pointers

- `runtimecore`: `internal/channelruntime/core/`
- `daemonruntime.TaskView`: `internal/daemonruntime/{store,console_store,file_store}.go`
- `taskruntime`: `internal/channelruntime/taskruntime/`
- Slack group trigger decision: `internal/channelruntime/slack/runtime.go`
- Slack task execution wrapper: `internal/channelruntime/slack/runtime_task.go`
- Plugin channels (Telegram, Discord, X): `internal/channelruntime/pluginchannel/runtime.go`
