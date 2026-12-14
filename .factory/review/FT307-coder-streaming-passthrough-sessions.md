---
source: issue #101
branch: factory/FT307-coder-streaming-passthrough-sessions
round: 1
---
# Coder & integration: live streaming deltas and direct passthrough coder sessions

## factory · 2026-12-15 00:48
Implements GitHub issue #101 (https://github.com/quailyquaily/mistermorph/issues/101; the local `ultraviolet` replacement in `go.mod` noted in item 3 of #101 has already been removed on `master`).

Today `codex`, `claude`, `agy`, and `grok` can only be driven through the `coder` sub-agent tool behind an outer `agent.Engine` loop, discarding live text/thinking/tool deltas until `SubtaskResult` finishes and tearing down `codersessions.Sessions` after each `integration.Runtime` task run. Add live streaming events to `internal/codersessions` and expose persistent, direct passthrough coder sessions on `integration.Runtime` while keeping the existing `coder` sub-agent tool path compact and unchanged.

### 1. Live streaming deltas, session resume, and graceful interrupt in `internal/codersessions`

1. **Optional structured `Stream func(Event)` on `codersessions.Request` (`internal/codersessions/request.go`):**
   - Keep `Progress` and `Note` working as before so `agent/coder_tool.go` keeps its compact `SubtaskResult` behavior when `Stream == nil`.
   - Emit structured live events across all four backends:
     - `text_delta`: incremental assistant reply text (`claude` `stream_event` -> `content_block_delta` `text_delta`; `codex` `item/agentMessage/delta`; `agy` and `grok` `session/update` `agent_message_chunk`).
     - `thinking_delta`: incremental reasoning/thinking text (`claude` `stream_event` -> `content_block_delta` `thinking_delta`; `codex` reasoning deltas when present; `agy` and `grok` `agent_thought_chunk` when present).
     - `tool_call` and `tool_result`: tool invocation start, title/progress updates, and completion (`ID`, `Name`, `Title`, `Input`, `Output`, `IsError`) mapped from `claude` (`content_block_start`, `tool_progress`, `assistant`/`user` `tool_use` & `tool_result`), `codex` (`item/started`, `item/completed`, `item/commandExecution/outputDelta`), `agy` (`tool_call`, `tool_call_update`), and `grok` (`tool_call`, `tool_call_update`).
     - `plan`: plan updates (`codex` `turn/plan/updated`, `agy` and `grok` `plan`).
   - **Claude sub-agent separation:** `claude -p` lines emitted by internal sub-agents carry a non-empty `parent_tool_use_id` (`internal/codersessions/claude.go`). Tag sub-agent events (`ParentToolUseID` / `Subagent: true`) and never mix sub-agent `text_delta` chunks into top-level assistant reply deltas.
   - **Paragraph boundary parity across tool calls:** when a backend emits assistant text, executes one or more tools, and then emits another assistant text block without a leading blank line, emit the `\n\n` paragraph separator in the top-level `text_delta` stream (or explicit message-segment boundaries) so concatenating top-level `text_delta` chunks matches the final returned `output`.

2. **Cold-start session resume via `SessionID`:**
   - Allow `codersessions.Request` to accept an optional `SessionID` to seed `s.id` (and `s.resumable` for `claude --resume`) when starting a cold process after a host restart, and surface the active backend session/thread ID back to the caller.
   - If reopening a saved `SessionID` fails because the CLI session file/state is gone, fall back cleanly to starting a fresh session (matching existing `claude` and `grok` recovery semantics).

3. **Graceful mid-turn interrupt:**
   - On `ctx` cancellation during a turn, give protocol-capable backends (`codex` `turn/interrupt`, `agy` `session/cancel`, `grok` `session/cancel`) a short bounded grace window to acknowledge turn cancellation and keep the warm RPC process alive for subsequent turns in the same scope; close and reap the process (`s.rpc.close()`) if it does not settle within the grace window or on transport error (`claude -p` continues to close on cancel and reopen via `--resume` on the next turn).

### 2. Persistent coder sessions and direct passthrough API on `integration.Runtime`

1. **Runtime-owned `codersessions.Sessions` lifecycle:**
   - Move `codersessions.Sessions` onto `integration.Runtime` so warm CLI sessions persist across turns for the lifetime of the `Runtime`, and close them in `(*Runtime).Close()` (idempotent; extend or add `Close() error` on `integration.Runtime` if not already closing coder sessions).
   - Also wire `RunTaskWithOptions` (when `TopicID` is set) to share the runtime's `codersessions.Sessions` scoped by topic rather than destroying coder sessions at the end of each `RunTaskWithOptions` call.

2. **Public direct passthrough API in `package integration`:**
   - Do not expose `internal/codersessions` or `internal/coderusage` types in exported `integration` signatures (`integration/runtime_boundary_test.go` must pass).
   - Add exported types and methods on `*integration.Runtime` (e.g. `RunCoderTurn(ctx context.Context, req CoderTurnRequest) (CoderTurnResult, error)` and `ResetCoderSession(topicID string)` / per-backend reset):
     - Scope sessions by `(topic_id, backend)` with `CWD` resolved from `DefaultWorkspaceDir` when empty and validated against configured `PathRoots` (restarting the backend session when `CWD` or `BypassApprovals` changes, as `codersessions.Sessions` already does).
     - Merge configured `tools.coder.env` with per-request env overrides.
     - Support `BypassApprovals bool` and `Ask func(context.Context, CoderQuestion) (CoderAnswer, error)`: when `Ask != nil`, enable `CanAsk` so permission approvals and CLI questions (`AskUserQuestion`, `requestUserInput`, `session/request_permission`, `x.ai/ask_user_question`, `x.ai/exit_plan_mode`) are answered interactively by the embedding host instead of forcing approval bypass or failing on questions.
     - Stream live `CoderEvent` items via `OnEvent func(CoderEvent)`, report child PID via `OnProcess func(int)`, and return final `Output`, `BackendSessionID`, `TaskID`, `TopicID`, and normalized `CoderUsage` / `*CoderQuota`.
     - Bypass `agent.Engine` completely (no outer LLM client required or invoked).
   - **Journal and usage persistence:**
     - When `PersistTask` is true, append the turn's `task_upsert` and `task_update` (`queued` -> `running` -> `done` / `failed` / `canceled`) events to `journal.db` via `taskdomain`, including `TopicID`, prompt, final output, and coder metadata (`coder_backend`, `coder_session_id`).
     - Record normalized coder run usage and subscription quota into `usage.db` (`llmstats` / coder usage store under `Paths`) just like `taskruntime`, so usage and quota views reflect direct passthrough turns.

### Acceptance criteria
- `internal/codersessions` tests cover live `text_delta`, `thinking_delta`, `tool_call`/`tool_result`, and `plan` streaming across `claude`, `codex`, `agy`, and `grok`; `claude` sub-agent `parent_tool_use_id` isolation; `\n\n` paragraph parity across tool calls; cold-start `SessionID` resume; and graceful mid-turn cancellation without leaking child processes.
- Existing `coder` sub-agent tool tests pass unchanged with compact `SubtaskResult` output.
- `integration` tests cover multi-turn warm session reuse across `RunCoderTurn` calls on the same `TopicID` with zero outer LLM calls, interactive `Ask` approvals and questions, live `OnEvent` streaming before turn completion, `PersistTask` `journal.db` + `usage.db` recording, `ResetCoderSession` / `Runtime.Close()` cleanup, and `runtime_boundary_test.go` package boundary checks.

## factory · plan · 2026-12-15 00:52
**Behaviour** (the two layers, each with empty, error and first-run cases):
1. `internal/codersessions`: add an optional `Stream func(Event)` to `Request`. When `Stream == nil` nothing changes: `Progress`/`Note` keep the compact `SubtaskResult` path in `agent/coder_tool.go`. When it is set, parse and forward structured events from all four backends: `text_delta`, `thinking_delta`, `tool_call`, `tool_result`, `plan`.
   - Claude: from `stream_event`/`content_block_delta` (`text_delta`, `thinking_delta`), `content_block_start`, `tool_progress`, `assistant`/`user` `tool_use`/`tool_result`. Lines with a non-empty `parent_tool_use_id` are sub-agent events: tag them (`ParentToolUseID`, `Subagent: true`) and never merge their `text_delta` into top-level reply text.
   - Codex: `item/agentMessage/delta`, reasoning deltas when present, `item/started`/`item/completed`, `item/commandExecution/outputDelta`, `turn/plan/updated`.
   - agy/grok: `session/update` `agent_message_chunk`, `agent_thought_chunk` when present, `tool_call`/`tool_call_update`, `plan`.
   - Paragraph parity: when assistant text, tools, then text again arrive with no blank line between, emit `\n\n` in the top-level `text_delta` stream so concatenated deltas equal the final `output`.
   - First run / empty / errors: a backend that emits no assistants text still returns `output` unchanged; unknown or malformed events are ignored, not fatal.
2. Cold-start resume: `Request.SessionID` seeds `s.id` (and `s.resumable` for `claude --resume`) on a cold process; surface the active backend session/thread ID back to the caller. A missing CLI session file falls back to a fresh session (as `claude`/`grok` already recover).
3. Graceful mid-turn interrupt: on `ctx` cancel, give `codex` (`turn/interrupt`), `agy`/`grok` (`session/cancel`) a short bounded grace window to acknowledge and keep the warm process for the next turn; close and reap (`s.rpc.close()`) if it does not settle. `claude -p` keeps closing on cancel and reopening via `--resume`.
4. `integration.Runtime`: own one `codersessions.Sessions` for the Runtime's lifetime, close it in `(*Runtime).Close()` (idempotent), and share it from `RunTaskWithOptions` when `TopicID` is set (scoped by topic), instead of tearing sessions down per task.
5. Public passthrough API in `package integration`: `RunCoderTurn(ctx, CoderTurnRequest) (CoderTurnResult, error)` and `ResetCoderSession(topicID)`. Sessions scoped by `(topic_id, backend)`, `CWD` defaulted from `DefaultWorkspaceDir` and validated against `PathRoots` (backend session restarts when `CWD`/`BypassApprovals` change). Merge `tools.coder.env` with per-request env. `BypassApprovals` and `Ask func(ctx, CoderQuestion) (CoderAnswer, error)`: `Ask != nil` enables `CanAsk` so approvals/questions (`AskUserQuestion`, `requestUserInput`, `session/request_permission`, `x.ai/ask_user_question`, `x.ai/exit_plan_mode`) reach the host. Stream `CoderEvent` via `OnEvent`, child PID via `OnProcess`, return `Output`, `BackendSessionID`, `TaskID`, `TopicID`, normalized `CoderUsage`/`*CoderQuota`. Bypass `agent.Engine` entirely (no outer LLM call).
   - No `internal/codersessions` or `internal/coderusage` types in exported `integration` signatures: `integration/runtime_boundary_test.go` must pass.
   - Persistence: with `PersistTask`, append `task_upsert`/`task_update` (`queued`→`running`→terminal) to `journal.db` via `taskdomain` (TopicID, prompt, output, `coder_backend`, `coder_session_id`); record run usage and quota into `usage.db` (`llmstats`) as `taskruntime` does.

**Scope**: in — `internal/codersessions` (streaming, resume, interrupt), `integration` (runtime-owned sessions + passthrough API + boundaries + persistence), tests for both, and `agent/coder_tool.go` only where needed to keep its compact path unchanged. I intend to implement the streaming + direct passthrough end to end and prove it with tests the way the acceptance criteria state. Left out — Console UI (a follow-up item), and any change to the existing `coder` sub-agent tool semantics.

**Decisions** (what the request leaves open → default):
- `Stream` event shape: one struct `Event` with a `Kind` and the fields §1.1 names; unknown backends/events ignored. Reason: one callback keeps `Request` small and the boundary test simple.
- Sub-agent isolation: mark rather than drop — hosts may want sub-agent detail; top-level `text_delta` stays clean.
- `CoderEvent` in `integration` is its own exported type, mapped 1:1 from `codersessions.Event`, so no internal type crosses the boundary.
- Reset without an explicit session argument: `ResetCoderSession(topicID)` resets every backend for that topic — the caller's unit is the topic.
- Grace window: a few hundred ms; if the backend does not acknowledge, reap. Reason: bounded, and matches the "keep warm only if it settles" intent.
- `journal.db`/`usage.db` writes reuse `taskdomain`/`llmstats` exactly as `taskruntime` does, so the views need no change.

**Checking**: `go test ./internal/codersessions/... ./integration/... ./agent/...` plus the gate `test = gofmt -l . && go vet ./... && go test ./...`; new tests for the streaming events per backend with scripted JSON, sub-agent isolation, `\n\n` parity, cold-start `SessionID` resume, mid-turn cancel with no leaked child, `RunCoderTurn` warm reuse with zero outer LLM calls, interactive `Ask`, live `OnEvent` before completion, `PersistTask` writes, `ResetCoderSession`/`Close` cleanup, and the boundary test. New tests get a throwaway `HOME` from `mktemp -d` and a `TMPDIR` under the worktree. By hand: nothing UI-side is in scope, so nothing to look at.

## factory · 2026-12-15 01:16
Built on branch `factory/FT307-coder-streaming-passthrough-sessions` (head `deea2dc4`), from `origin/master` (`71c67418`). Two commits: `c7a51ed0` (`internal/codersessions`: live streaming events, `SessionID` resume, graceful interrupt), `deea2dc4` (`integration`: persistent coder sessions + direct passthrough API).

What was built:
- `codersessions.Request` gained optional `SessionID`, `Session func(string)` and `Stream func(Event)`; with `Stream == nil`, `Progress`/`Note` and the compact `coder` sub-agent path are unchanged. New `EventKind`s `text_delta`, `thinking_delta`, `tool_call`, `tool_result`, `plan`, emitted by all four backends (claude `stream_event`/`content_block_delta`/`tool_progress`/`tool_use`/`tool_result`; codex `item/agentMessage/delta`, reasoning deltas, `item/started|completed`, `item/commandExecution/outputDelta`, `turn/plan/updated`; agy/grok ACP `agent_message_chunk`, `agent_thought_chunk`, `tool_call`, `tool_call_update`, `plan`). `\n\n` paragraph parity is enforced across tool calls; claude lines with non-empty `parent_tool_use_id` are tagged `Subagent: true` and kept out of top-level `text_delta`.
- Cold-start `SessionID` seeding (incl. `resumable` for `claude`) with in-place fallback to a fresh session when the CLI session is gone; `Sessions.SessionID` / `Request.Session` surface the active id.
- Mid-turn cancel: bounded 500 ms grace window lets `codex` `turn/interrupt` and `agy`/`grok` `session/cancel` settle and keeps the warm process; otherwise `s.rpc.close()` reaps it outside `m.mu`. `claude -p` still closes and reopens via `--resume`.
- `integration.Runtime` now owns one `codersessions.Sessions` for its lifetime (closed idempotently in `(*Runtime).Close()`, shared by `RunTaskWithOptions` when `TopicID` is set). New `RunCoderTurn` / `ResetCoderSession` with boundary-safe exported types: sessions scoped by `(topic_id, backend)`, `CWD` defaulted from `DefaultWorkspaceDir` and validated against `PathRoots`, `tools.coder.env` merged with per-request env, `Ask` enabling `CanAsk` for approvals/questions, `OnEvent`/`OnProcess`, and returned `Output`/`BackendSessionID`/`TaskID`/`TopicID`/`CoderUsage`/`CoderQuota`, bypassing `agent.Engine`. `PersistTask` appends `task_upsert`/`task_update` to `journal.db` and records usage/quota to `usage.db`.

Decisions: grace window 500 ms; per-event struct with `Kind` plus fields; sub-agent events marked, not dropped; `ResetCoderSession(topicID)` resets every backend for the topic; journal metadata (`coder_backend`, `coder_session_id`) stored alongside `final.output` in `TaskInfo.Result` to avoid a schema change; `cfg.Overrides["tools.coder.env"]` read before viper lowercases keys.

Installs: none (only already-pinned Go modules).

Test result: `TMPDIR=<worktree tmp> umask 0022 bash -c 'test -z "$(gofmt -l .)" && go vet ./... && go test ./...'` → **PASS** (run by the manager in the worktree). `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/... ./internal/channelruntime/taskruntime/...` also passed. New tests cover per-backend streaming, claude sub-agent isolation, `\n\n` parity, cold-start `SessionID` resume + missing-session fallback, settled vs hung mid-turn cancel without leaked processes, `integration` warm multi-turn reuse with zero outer LLM calls, interactive `Ask`, live `OnEvent` before completion, `PersistTask` writes, `ResetCoderSession`/`Close` cleanup, and the AST boundary checks.

Not checked: opt-in live tests against real installed CLIs (`MISTERMORPH_TEST_CLAUDE=1`, `MISTER_MORPH_CODER_SESSION_TEST=...`) were skipped, as in CI; protocol paths verified with scripted JSON stand-in CLIs. No UI changed, so nothing to look at.
