# Terminal Chat

Run `morph chat` (or `morph`) to start or continue interactive conversations shared with the Web Console.

By default, the agent executes directly inside the `morph chat` process: it does not launch the Console server, bind an HTTP listener, or require `server.auth_token`. Start `morph console` separately whenever you want the browser UI. Both processes share topics automatically as long as they use the same `file_state_dir` and task storage configuration with `console` in `tasks.persistence_targets` (enabled by default).

## Topics and session lifecycle

- **Starting and switching topics**: `morph chat` opens in a fresh conversation draft. Sending your first message creates the shared topic (without inserting a synthetic topic heading) so it immediately appears in the Web Console. Use `/topics` to open the topic picker, `/topic new` to start a new conversation, or `morph chat --topic <id>` to resume an existing topic directly.
- **Live status indicator**: While sending or executing a turn, a `Running` spinner and elapsed timer appear; both clear upon completion without entering the transcript. The status line beneath the composer displays the active model, workspace, and context window usage (prioritized ahead of keyboard hints in narrow terminals).
- **Exiting and concurrency**: Exiting local `morph chat` cancels any active local turn and saves its outcome without affecting a separately running Console. Both Web Console and terminal chat can read shared history while a turn is running, retrieve updates, and wait until a busy topic becomes idle before starting the next turn.

## Controls and slash commands

Terminal chat uses the same UI for both local and remote Console execution—sharing input editing, completion menus, multiline paste handling, and local input history (including multiline entries recalled via Up/Down arrows, stored separately from shared conversation history).

### Keyboard shortcuts

| Key | Action |
| --- | --- |
| `Enter` | Send message (or execute selected `/` command; on `$` skill menu, inserts reference without sending). |
| `Ctrl+J` / `Shift+Enter` | Insert a newline in the composer. |
| `/` or `$` | Open slash-command or skill completion menu (`Up`/`Down` to select, `Tab` to complete, `Esc` to close). |
| `Esc` / `Ctrl+C` | Cancel the active turn (in main chat view). |
| `y` / `n` | Approve or deny a pending tool approval card (resolve local task approvals in the terminal that owns the task). |
| `Ctrl+G` | Toggle the subagent inspector from chat (including while an approval prompt is open), preserving your input draft. |

### Slash commands

| Command | Behavior |
| --- | --- |
| `/topics`, `/topic new` | Browse existing shared topics or start a new conversation. |
| `/status` | Display runtime connection, model, and workspace details. |
| `/stop` | Stop the active turn (finish or stop the current turn before switching topics, clearing context, or changing workspace). |
| `/approve`, `/deny` | Approve or reject a pending tool call. |
| `/clear` (`/reset`) | Clear the topic's model context while preserving shared chat history. |
| `/init`, `/update` | Create `AGENTS.md` in the local workspace (or display it if present); `/update` regenerates it. |
| `/agents [<id>]` | Open the subagent picker or inspect a specific child run (`/agent` and `/subagents` are aliases). |
| `/steer <id> <message>` | Send a steering message to a running subagent. |

## Connecting to a remote Console

Pass `--runtime-url <full-base-url>` to delegate execution to a running Console instance instead of executing locally:

- Requires the target Console to expose its runtime API with `server.auth_token` set, and requires `MISTERMORPH_RUNTIME_TOKEN` in the client environment. See [Shared topics in the terminal](console.md#shared-topics-in-the-terminal) for workspace, history, and connection details.
- Skill completions, workspace paths, and task execution belong to the remote Console; exiting the terminal client leaves remote tasks running, and local execution flags are rejected.
- Without `--runtime-url`, local overrides such as `--model` and `--workspace` apply directly (`--standalone` remains a hidden compatibility alias for default local execution).

## Inspect subagents

Run `/agents` (or `/agent`, `/subagents`, or press `Ctrl+G`) to open the subagent picker, use `Up`/`Down` and `Enter` to select a child run, or run `/agents <id>` (accepting a full ID or unique prefix) to jump straight to its execution trace.

The live inspector displays the child's task prompt, model, current step, elapsed time, inherited deadline, model requests, tool calls and outputs, retries, and final result or error. A child past its deadline that has not yet exited shows **Timed out · waiting for exit**.

- `Up`/`Down` and `Page Up`/`Page Down` scroll the trace; `Home` jumps to the earliest retained entry and `End` follows live output.
- `Esc` steps back to the picker and then to chat; `Ctrl+G` or `Ctrl+C` returns directly to chat (`Ctrl+C` inside the inspector does **not** cancel the task—return to chat and run `/stop`).
- Inspection is strictly read-only: parent and child tasks keep running in the background, and main-thread output accumulated while inspecting renders when you return to chat.

### Trace retention and limits

Subagent inspection works in both local execution and remote Console sessions (which stream live execution records; the Console must run a current build to serve traces and restored commands). Reopening a topic restores retained tool outputs, plans, file diffs, and child records (older tasks restore saved plans and tool activities, though details never persisted at the time cannot be reconstructed).

| Limit | Cap |
| --- | --- |
| Retained child records in inspector | Up to **32** records (running children are always retained even at capacity). |
| Entries per child record | Up to **128** entries and **256 KiB** total text. |
| Single text field size | Up to **16 KiB**. |
| Shared history trace per task | Up to **512** trace entries and **256 KiB** total. |
| File diff snapshot limit | Each file version must fit within **64 KiB**. |

Truncated fields and omitted entries are explicitly marked in the UI.

## Message a running subagent

Use `/steer <child-id> <message>` while a turn is active to redirect any running child subagent (including nested subagents). `<child-id>` accepts any full ID, unique prefix, or worker label (such as `worker-2`) shown in `/agents`.

- **Step-boundary delivery**: The child receives your message at its next step without interrupting an in-flight model call or tool execution, framed as direct user guidance rather than instructions from its parent agent.
- **Trace and parent visibility**: The child's `/agents` trace marks the message `queued`, then `applied` on the step that consumes it (or `not applied` if the child finishes first). The child's return payload notifies the parent agent that you redirected it so the changed outcome is not treated as an error, and subsequent turns retain the steering message in conversation history after your original prompt.
- **Non-steerable targets**:
  - If the child has already finished, `/steer` reports that it exited and preserves your text so you can resend it without `/steer` to the main agent.
  - External coding CLI children (`coder`) cannot receive live steering messages and report so immediately.
  - Calling `/steer` with no active task, missing `<child-id>`, or empty `<message>` returns usage guidance and never leaks the command to the main agent.
- Plain text entered without `/steer` while a task runs continues to address the main agent. Remote `--runtime-url` sessions require a Console version that supports subagent steering.
