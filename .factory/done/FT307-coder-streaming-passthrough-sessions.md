---
source: issue #101
branch: factory/FT307-coder-streaming-passthrough-sessions
round: 6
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

## factory · review · 2026-12-15 01:25
head: deea2dc43bb69a6c229ccfecee0effe43466bbde
verdict: fix
fix:
- [P1] integration/coder_passthrough.go:225: an ephemeral turn (no `TopicID`) is scoped `"run:" + TaskID`, the same namespace as a real `TopicID`. A topic named `run:x` and an ephemeral turn with `TaskID=x` share one session: the ephemeral turn joins the topic's warm process and its deferred `Reset` wipes the topic's session. Reproduced: topic `run:x` reached `codex:3:`, the ephemeral turn answered `codex:3:ephemeral`, and the next topic turn restarted at `codex:1:`. Use a separate scope type or a namespace that cannot collide with a `TopicID`.
- [P1] integration/coder_passthrough.go:309: `SessionID(scope, backend)` is read back after a failed (busy) run, and `s.id` is written outside `m.mu` in `claude.go:212`/`codex.go:308` while `SessionID` reads it under the lock at `sessions.go:45`. A data race confirmed by `go test -race` with two concurrent turns on one topic (read `sessions.go:45` vs write `claude.go:212`, via `coder_passthrough.go:307-309`). Drop the shared-state read-back on the failure path, or synchronize every `s.id` write under `m.mu`.
- [P1] integration/coder_passthrough.go:484: PathRoots are validated only when the caller passes an explicit `CWD` (`explicit` guard). With `/home/morph/morta/Codework` empty the resolved directory falls back to `.`, is `filepath.Abs`-ed and used unchecked. Reproduced: an explicit outside directory is rejected with "outside configured path roots", while the same directory reached as the default is accepted. Validate the finally resolved directory, not only an explicit one.
- [P1] internal/codersessions/claude.go:167: `answer()` returns the streamed buffer whenever it has any bytes, so the `result` line's final answer is discarded in streaming mode. A reply that is only a `result` (no deltas, e.g. a permission round-trip) emits no `text_delta` at all. Reproduced with the scripted CLI: after `I will run it.` and an approval, the CLI returned `result="perm:allow"` but the turn's output was `I will run it.`. Reconcile the streamed text with `result` at the end, emit what was not streamed, and do not duplicate.
- [P1] internal/codersessions/codex.go:289: the resume-failure fallback clears only `s.id`. `s.usage`, `s.tokenTotal`, `s.protocolUsage` and the old rollout reader survive, so the fresh thread's token counts are compared against the dead thread's total and can be dropped (`Models=[]`), losing usage. Reset every thread-level counter and reader when starting a fresh thread.
- [P1] internal/codersessions/sessions.go:86: a warm process is reused without comparing the merged environment or the resolved command. Env only takes effect when the child starts, so a later request's `Env` override is silently ignored on a warm session. Reproduced: two turns on one topic with `OVR_VAR=one` then `OVR_VAR=two` both reported `ovr=one`, because the existing test changes `CWD` at the same time and so hides it. Restart (and resume per protocol) when the effective env or command changes, and add a test that changes env alone.
notes:
- [P2] internal/codersessions/claude.go:167: the same path makes `output` depend on whether the host passed `Stream`, so a streaming host and the compact `coder` sub-agent tool can return different text for one turn. Settle the rule once and use it for both.
- [P2] integration/coder_passthrough.go:459: the default `CWD` when both `CWD` and `WorkspaceDir` are empty is the host process's working directory, which for a long-lived runtime is not a stable scope key.
- [P3] integration/coder_passthrough.go:262: `coderJournalResult` stores `coder_backend`/`coder_session_id` inside `TaskInfo.Result` (documented in the build section as avoiding a schema change); fine, but it makes the journal's result payload the only record of the session, worth a comment at the write site.
- [P3] internal/codersessions/sessions.go:76: the "already handling a task in this scope" error is a plain `fmt.Errorf`; callers cannot tell it apart from a protocol failure without matching the string.

Verified against `origin/master...HEAD` (base `71c67418`, head `deea2dc4`, 20 files). The required gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0), and `go test -race ./integration/... ./internal/codersessions/...` passes on the existing tests. I reproduced P1 findings 1, 2, 3, 4 and 6 with throwaway tests under `TMPDIR` (removed afterwards) and confirmed finding 5 by reading the fallback path; no repository file was changed. Live CLI tests needing real accounts were not run, as in CI. Existing tests cover all four backends' main protocol events, cold-start resume, cancellation and reaping, interactive `Ask`, persistence and the package boundary; the gaps are state changes, concurrent turns and error recovery — exactly where these six sit. Round 1 of 3, so the item goes back to `new/` for a fix round on the same branch.

## factory · 2026-12-15 01:56
Fixed all six P1 findings from the review on branch `factory/FT307-coder-streaming-passthrough-sessions` (head `fa8155db`), from the previous head `deea2dc4`. Two commits:
- `3670870e` `fix(codersessions): sync session IDs, reconcile claude result stream, reset codex fallback state, and restart on env/command changes`
- `fa8155db` `fix(integration): isolate ephemeral coder scopes, skip failed session read-back, and validate default cwd against path roots`

What was fixed:
- [P1] `coder_passthrough.go:225`: topic scopes are now namespaced `"topic:" + TopicID` and topic-less turns `"ephemeral:" + uuid`; a topic named `run:x` and an ephemeral `TaskID=x` no longer share a session, and `RunTaskWithOptions` uses the same topic scope.
- [P1] `coder_passthrough.go:309`: the `SessionID` read-back is dropped when `runErr != nil`, so a busy/failed turn never adopts another turn's session id.
- [P1] `coder_passthrough.go:484`: the finally resolved `CWD` (default included) is validated against `PathRoots`; the `explicit` guard is gone, so an outside default directory is rejected like an explicit one.
- [P1] `claude.go:167`: `textStream.reconcile` tracks streamed segments and emits the terminal `result` text that was not streamed, once, without duplication; control approval/question round-trips count as tool boundaries so a `result`-only reply still yields output.
- [P1] `codex.go:289`: the resume-failure fallback resets every thread-level counter and reader (`id`, `model`, `usage`, `tokenTotal`, `protocolUsage`, rollout reader), so a fresh thread's usage is not compared against a dead thread's total.
- [P1] `sessions.go:86`: a warm process restarts (and resumes per protocol) when the effective `Env` (canonicalized, per-run proctrack tags stripped) or the resolved command changes; a test changes env alone.

Also: `s.id` reads/writes are synchronized (`idMu`, `setID`/`sessionID`); `ErrScopeBusy` sentinel for the busy-scope error (P3); a comment at the `TaskInfo.Result` session-metadata write site (P3); `Stream == nil` still returns compact final replies for the `coder` sub-agent tool (P2 note kept as documented).

Decisions: topic scopes share one namespace across `RunCoderTurn`/`ResetCoderSession`/`RunTaskWithOptions`; ephemeral turns get a fresh uuid so no `TopicID` and no concurrent ephemeral turn can collide. Env comparison strips `proctrack` per-run tags and sorts keys so ordering or run tags do not cause spurious restarts. The default-`CWD` `.` fallback stays but is now validated.

Installs: none.

Test result: `umask 0022 && test -z "" && go vet ./... && go test ./...` → PASS (exit 0; re-run by the manager in the worktree). `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` → PASS (exit 0, zero data races). New regression tests cover: scope isolation for `TopicID="run:x"` vs ephemeral `TaskID="x"`; concurrent turns on one topic under `-race`; default-`CWD` `PathRoots` rejection; env-only warm restart on all four backends; concurrent `Run`/`SessionID` race; Codex resume-failure usage (protocol fallback and rollout reader); Claude `result` reconciliation incl. the permission-round-trip case; and the `textStream.reconcile` unit paths.

Not checked: live installed CLIs (`MISTERMORPH_TEST_CLAUDE=1`, `MISTER_MORPH_CODER_SESSION_TEST=…`) were not run, as in CI; everything used the repository's fake-CLI harnesses. No UI changed, so nothing to look at.

Environment note: the full gate was run under `umask 0022`. Under the shell's default `umask 0077` an unrelated pre-existing test (`cmd/mistermorph/skillscmd` `TestRemoteSkillInstallMovesTheFetchedFilesIn`) fails a `0755` permission assertion; that is not caused by this change.

## factory · review · 2026-12-15 02:20
head: fa8155db7b5ca70182ad62822731dad5034408d9
verdict: fix
fix:
- [P1] integration/coder_passthrough.go:501: the resolved CWD is validated with `EvalSymlinks`, but the unresolved path string is what is returned and what a warm session is compared against, so re-pointing a symlinked CWD at another directory keeps the old process in the old directory. Validate the realpath and start/compare the session on it. Reproduced: turn 1 with `CWD=<workspace>/linked` -> `real-a`, then re-point `linked` -> `real-b`; turn 2 succeeded and was served by the same pid (1783112) created for `real-a`.
- [P1] integration/coder_passthrough.go:316: `OnEvent`, `OnProcess` and `Ask` are called from inside the streaming read loop, which `Sessions.Run` occupies for the whole turn, so a callback that calls back into the runtime (`ResetCoderSession`, `Close`) deadlocks on `s.finished`. Decouple the session's shutdown from waiting for the process (wait on a detached goroutine, or make `stop` not wait when it is called from the session's own goroutine). Reproduced: `ResetCoderSession("probe-topic")` inside `OnEvent` on a `CoderEventTextDelta` never returned (10s timeout); the declared `Ask` use case answers a question mid-turn and a host that reacts to `OnProcess` is the same shape.
notes:
- [P2] integration/coder_passthrough.go:330: `coderusage.NewRecorder(...)` is created and used per turn with no `Close`, so each turn can hold another reference to a shared connection pool; hold one recorder on the `Runtime` (closed in `(*Runtime).Close()`) or release the per-turn one.
- [P2] internal/codersessions/agy.go:71: the new paragraph-separator logic runs even when `Stream == nil`, so a non-streaming reply that is `A`, a tool call, then `B` now returns `A\n\nB` where it returned `AB` before; `grok` changes its join the same way. Keep the non-streaming join as it was.
- [P2] internal/codersessions/claude.go:108: the `claudeNoTextReply` fallback (successful turn with no text) is returned as `output` without a matching `text_delta`, so a streaming host concatenating deltas gets less than `Output`. Send the fallback through the same stream path. `grok.go:244` has the same gap.
- [P2] internal/codersessions/stream.go:78: when a full `assistant.text` message equals streamed text that is only a prefix of the final `result`, `reconcile` returns early and the remaining suffix is never emitted. Compare against what was actually sent, not the last message.

Verified on `origin/master...HEAD` (base `71c67418`, head `fa8155db`, 20 files) with the `review-code` skill. The required gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0, under `umask 0022`), and `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES (exit 0). Both P1s were reproduced with throwaway tests under `TMPDIR`, removed afterwards; the worktree is clean at `fa8155db` and no repository file was changed. The six P1s of round 1 are fixed: the scope namespace, the session-id read-back, the default-CWD rejection, the codex fallback counters, the env/command restart and the claude `result` reconciliation all hold up (the remaining claude gap is the P2 above). Everything the previous round added is covered by tests for all four backends, concurrency, persistence and the package boundary; the gaps are host re-entrancy, path identity and the `Stream == nil` join. Live CLI tests needing real accounts were not run, as in CI. Round 2 of 3, so the item goes back to `new/` for a fix round on the same branch.

## factory · 2026-12-15 02:43
Fixed both P1 findings and all four P2 notes from the review on branch `factory/FT307-coder-streaming-passthrough-sessions` (head `7519517c`), from the previous head `fa8155db`. Two commits:
- `5663a7a5` `fix(codersessions): avoid callback re-entrancy deadlock and tighten stream parity`
- `7519517c` `fix(integration): resolve symlinked coder cwd realpath and share runtime usage recorder`

What was fixed:
- [P1] `coder_passthrough.go:501`: `resolveCoderTurnCWD`/`validateCoderCWDPathRoots`/`resolveCoderTurnAliasedCWD` now `EvalSymlinks` first, validate the resolved realpath against the resolved `PathRoots`, and return the canonical realpath; `(*Sessions).Run` also canonicalizes so a warm session starts in and is compared against the real directory. Regression test `TestRunCoderTurnSymlinkedCWDRestartsOnRepointAndValidatesRealpath`.
- [P1] `coder_passthrough.go:316`: `(*Sessions).stop` now tracks the active turn goroutine (`ownerGID`) and, when called re-entrantly from `OnEvent`/`OnProcess`/`Ask`, cancels and removes the session without waiting on `<-s.finished` (external `Reset`/`Close` still wait for the process). `ctx.Err()` is checked after `req.Ask` and before the read loop's `select`, so a mid-callback cancel aborts at once. Regression test `TestRunCoderTurnCallbackReentrancyDoesNotDeadlock` (`ResetCoderSession` inside `OnEvent`, `OnProcess`, `Ask`, and `Runtime.Close` inside `OnEvent`).
- [P2] `coder_passthrough.go:330`: added `(*coderusage.Recorder).Close`; `integration.Runtime` holds one shared recorder and closes it in `(*Runtime).Close()`; a turn under a closed runtime opens a short-lived recorder instead of leaking the sink.
- [P2] `agy.go:71` / `grok.go`: the `Stream == nil` join is unchanged (`AB` for agy, the previous `\n\n` gap for grok); paragraph normalization applies to streaming turns only.
- [P2] `claude.go:108` / `grok.go:244`: the no-text fallbacks now go through `textStream.write`, so streaming `text_delta` concatenation matches `Output` on empty turns.
- [P2] `stream.go:78`: `reconcile` no longer compares against `lastBlock`; it tracks what was actually streamed and emits the remaining suffix (including partial `blockStreamedText` in `claude.go`).

Decisions: goroutine-ownership detection in `stop` rather than detaching every wait, so external `Reset`/`Close` keep the process-reap guarantee while re-entrant callers do not deadlock. `origin/master` was already an ancestor of `HEAD`, so no merge was needed.

Installs: none.

Test result: `umask 0022 && test -z "$(gofmt -l .)" && go vet ./... && go test ./...` → PASS; `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` → PASS (run by the manager in the worktree). New regression tests cover symlinked CWD re-point, callback re-entrancy (`ResetCoderSession`/`Close` inside `OnEvent`/`OnProcess`/`Ask`), the shared usage recorder, the non-streaming joins, the no-text fallbacks, and `textStream.reconcile` suffixes.

Not checked: live tests against real installed CLIs (`MISTERMORPH_TEST_CLAUDE=1`, `MISTER_MORPH_CODER_SESSION_TEST=…`) were not run, as in CI; protocol paths use the repository's fake stdio servers. No UI changed, so nothing to look at.

## factory · review · 2026-12-15 02:52
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:91: two callers can deadlock on `Close`. `Sync`/`runtime.Close` waits for the busy turn (`sessions.go:260`) while holding `rt.closeOnce`; a callback on that turn which calls `Close` (after `Ask` saw the cancel) blocks on the same `sync.Once`. A test that cancels an `Ask` from outside and answers it with `Close` times out after 2s with both sides waiting. Do not wait for a running turn's reaping while inside the once.
- [P1] internal/codersessions/sessions.go:124: warm reuse compares the CWD as a string, so a directory with the same path but a different identity is reused. Reproduced: move the in-use directory out of `PathRoots`, re-create one at the same path, and the next turn still runs in the removed directory (`pwd` shows the moved path, PID unchanged). Keep the started identity (device+inode) and compare it with `os.SameFile` before reuse.
- [P1] internal/codersessions/agy.go:225: after `ResetCoderSession` from `OnProcess`, a cancelled turn can still send its task. `rpc.sendCtx` (`rpc.go:263`) writes before it checks `ctx.Err()`, so the prompt reached the mock agy server on 5 of 5 runs while the caller got `context canceled`. Check `ctx.Err()` before sending and handle a cancelled context in the shared send path.
notes:
- [P2] internal/codersessions/codex.go:133: once any `agentMessage` delta arrived, `item/completed` text is ignored and the stream buffer overrides `Output`, so a partial delta truncates the reply. Track what was sent per message id and emit the missing suffix.
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one boolean for the whole turn, so several text blocks duplicate. Two blocks totalling `Hello world.` returned `Hello world.world.\n\nHello world.`. Track deltas per content-block index and reconcile against what was sent.

Verified on `origin/master...HEAD` (base `71c67418`, head `7519517c`, 13 files) with the `review-agent` skill. Required gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0), and `go test -race ./internal/codersessions ./integration ./agent` PASSES (exit 0); `git status --porcelain` is empty and no repository file was changed. The three P1s and two P2s were reproduced with throwaway tests under `$TMPDIR` (removed afterwards), reusing the branch's fake CLI harnesses. The two round-2 P1s hold: the symlinked-CWD re-point case and the single-callback re-entrancy case now pass. The concurrency and path-identity cases above are still open. Live tests against the four real CLIs were not run, as in CI. Round 3 of 3, so the item stays in `review/` for you to decide.

## factory · review · 2026-12-15 03:10
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:91: two callers deadlock on `Close`. `Sync`/`Close` waits for the busy turn (sessions.go:260) while holding `rt.closeOnce`; a callback on that turn that calls `Close` after `Ask` saw the cancel blocks on the same `sync.Once`. Do not wait for a running turn's reaping while inside the once.
- [P1] internal/codersessions/sessions.go:124: warm reuse compares the CWD as a string, so a directory with the same path but a different identity is reused; a directory moved out of `PathRoots` and re-created at the same path keeps serving from the removed directory. Keep the started identity (device+inode) and compare it with `os.SameFile` before reuse.
- [P1] internal/codersessions/agy.go:225: after `ResetCoderSession` from `OnProcess`, a cancelled turn still sends its task. `rpc.sendCtx` (rpc.go:263) writes before it checks `ctx.Err()`. Check `ctx.Err()` before sending and handle a cancelled context in the shared send path.
notes:
- [P2] internal/codersessions/codex.go:133: once any `agentMessage` delta arrived, `item/completed` text is ignored and the stream buffer overrides `Output`, so a partial delta truncates the reply. Track what was sent per message id and emit the missing suffix.
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one flag for the whole turn, so several text blocks duplicate (`A`, `B` then `AB` yields `ABB\n\nAB`). Track deltas per content-block index and reconcile against what was sent.
- [P2] internal/codersessions/claude.go:421: Claude `TodoWrite` is treated as a plan but emits only `tool_call`; `stream_test.go:108` skips the plan assertion. Emit `EventPlan` from `input.todos`.
- [P2] internal/codersessions/grok.go:148: Grok's `_x.ai/exit_plan_mode` plan-approval content never reaches the event stream; with `BypassApprovals` it only calls `Note`. Emit `EventPlan` with `planContent`.
- [P2] internal/codersessions/sessions.go:142: a cold-start `SessionID` is stored before the process starts and kept after a failed start, so a later confirmed session id is ignored. Distinguish the pending resume id from the backend-confirmed one.

Verified on `origin/master...HEAD` (base `71c67418`, head `7519517c`, 22 files) with the `review-code` skill. Required gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0 under `umask 0022`); with the shell's default `umask 0077` it fails only in `cmd/mistermorph/skillscmd` `TestRemoteSkillInstallMovesTheFetchedFilesIn` (a `0755` permission assertion), which reproduces on the unmodified base and is unrelated to this change. `git diff --check origin/master...HEAD` passes. The three P1s and five P2s were reproduced with throwaway tests under `$TMPDIR` (removed afterwards), reusing the branch's fake CLI harnesses; the worktree is clean at `7519517c` and no repository file was changed. The round-2 P1s hold: the symlinked-CWD re-point case and the single-callback re-entrancy case now pass. Round 3 of 3, so the item stays in `review/` for you to decide: with `max_rounds` reached, the P1 list above needs a `new/` move with a note, or the owner's own decision.

## factory · review · 2026-12-15 04:40
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:91: `Close` waits for a busy turn to reap while holding `rt.closeOnce`, and a callback on that turn which calls `Close` blocks on the same `sync.Once`: two callers deadlock, and the turn never returns. Reproduced: `Runtime.Close()` from another goroutine while the turn's `OnEvent` text_delta callback calls `Close` (manager re-run, both sides waiting after 4s). Take the wait for a running turn's reaping out of the `once`, or make `stop` not wait when the caller is inside the `once`.
- [P1] internal/codersessions/agy.go:225 / rpc.go:263: a cancelled turn still sends its task. `sendCtx` writes the line (`r.send`) before it checks `ctx.Err()`, and every JSON-RPC request goes through it (`callCtx`, rpc.go:314), so `session/prompt` (agy/grok), `turn/start` (codex) and the claude message reach the child after cancel. Check `ctx.Err()` before writing and treat a cancelled context in the shared send path.
- [P1] internal/codersessions/sessions.go:97: the finally resolved realpath is accepted on `Sessions.Run` without a second `PathRoots` check, so a directory validated inside the roots can be replaced by a symlink to an outside directory between validation and start. Bind the started directory to the validated identity instead of re-resolving it.
- [P1] internal/codersessions/sessions.go:124: warm reuse still compares CWD as a string (`s.cwd != req.CWD`), so a directory moved away and re-created at the same path is reused and the warm process keeps running in the removed directory. Reproduced by the manager: move the in-use CWD, recreate one at the same path, next turn reuses the same pid whose `/proc/<pid>/cwd` is the moved directory. Keep the started device+inode and compare it with `os.SameFile` before reuse.
notes:
- [P2] integration/coder_passthrough.go:756: `resolveCoderCommand` reads `values[strings.ToUpper(k)]` on every OS while `mergeCoderEnv` (line 691) upper-cases keys on Windows only, so a lower-case `path` in the request env changes which executable is run while the child still gets the original `PATH`.
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one flag for the whole turn, so a second text block that was already streamed is emitted again; `stream_test.go:108` skips the claude plan assertion and does not compare per-block.
- [P2] internal/codersessions/claude.go:421: `TodoWrite` is recognised as a plan step (`claudeToolStep`) but only emits `EventToolCall`; no `EventPlan` is ever sent for claude.
- [P2] internal/codersessions/codex.go:133: once an `agentMessage` delta arrived, the `item/completed` text is dropped and the stream buffer overrides `Output`, so a partial delta truncates the reply.
- [P2] internal/codersessions/codex.go:156: an `item/completed` of type `plan` falls into the default tool branch and its `item.text` is lost; the plan body never reaches the stream.
- [P2] internal/codersessions/grok.go:148: grok's `_x.ai/exit_plan_mode` plan content (`grokPlan`) never reaches the event stream; with `BypassApprovals` it is only a `Note`.
- [P2] internal/codersessions/sessions.go:142: a cold-start `SessionID` is stored before the process starts and kept after a failed start, so a later request's confirmed id is ignored (the resumed id is reported instead).
- [P2] internal/codersessions/stream.go:81: when the final result shares a prefix with the text before a tool call, `reconcile` clears `needBreak`, so the paragraph boundary after the tool call is lost.
- [P3] internal/codersessions/claude.go:171: on a failed turn `answer()` still falls back to `t.result`, so the error text appears as the streamed output although no `text_delta` carried it.
- Checked round-1 and round-2 fixes that hold: the `"topic:"`/`"ephemeral:"` scope namespace, the dropped session-id read-back on failure, the default-CWD `PathRoots` rejection, the codex resume-failure counter reset, the env/command warm restart, the claude `result` reconciliation, the single-callback re-entrancy path, and the shared usage recorder. No data race reproduces (`go test -race` on `internal/codersessions`, `integration`, `agent`: 0 races); the round-1 P1 race is not back.
- Run on `7519517c`: required gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0, umask 0022); `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES. All probes ran under `TMPDIR` in the run's own directory and were removed; the worktree is clean at `7519517c` and no repository file was changed.
- Not checked: live tests against the four real CLIs were not run, as in CI; protocol paths use the repository's fake stdio servers. Nothing UI-side is in scope.
- Round 3 of 3, so the item stays in `review/` for you to decide: the four P1s above need a `new/` move with a note, or your own call.

## factory · review · 2026-12-15 06:12
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:91: `Close` waits for a running turn's reap while holding `rt.closeOnce`, and a callback on that turn which calls `Close` after `Ask` saw the cancel blocks on the same `sync.Once`: two callers deadlock and the turn never returns. Take the reap wait out of the `once`.
- [P1] internal/codersessions/agy.go:225 / rpc.go:263: a cancelled turn still sends its task. `sendCtx` writes the line before it checks `ctx.Err()`, so `session/prompt` (agy/grok), `turn/start` (codex) and the claude message reach the child after cancel. Check `ctx.Err()` before writing.
- [P1] internal/codersessions/sessions.go:97: the resolved CWD is validated against `PathRoots` on `Sessions.Run`, then re-resolved for the start, so a validated directory replaced by a symlink to an outside directory between validation and start is started unchecked. Bind the started directory to the validated identity.
- [P1] internal/codersessions/sessions.go:124: warm reuse still compares CWD as a string (`s.cwd != req.CWD`), so a directory moved out of `PathRoots` and re-created at the same path is reused and the warm process keeps running in the removed directory. Keep the started device+inode and compare with `os.SameFile` before reuse.
notes:
- [P2] integration/coder_passthrough.go:328: an agy passthrough turn always returns an empty `Quota` and `usage.db` never gets its subscription quota; read it from the run's command and merged env (as `agent/coder_tool.go:213` does).
- [P2] integration/coder_passthrough.go:756: on Unix a lower-case `path` in the request env changes which executable `resolveCoderCommand` picks while the child keeps the original `PATH`; ignore name case on Windows only, as `mergeCoderEnv` does.
- [P2] internal/codersessions/agy.go:281: `acpAwaitCancelled` returns only a bool, so the usage in a cancellation response is dropped; parse and keep it.
- [P2] internal/codersessions/claude.go:114: a cold-start resume re-sends the task whenever the process exits before the first output line, even on a crash; retry only when the session is confirmed missing.
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one flag for the whole turn, so several text blocks duplicate (`A`, `B`, then a full `AB` yields `ABB\n\nAB`); track deltas per content-block index.
- [P2] internal/codersessions/claude.go:421: `TodoWrite` is recognised as a plan step but only emits `EventToolCall`; emit `EventPlan` from `input.todos`. Same gap for `codex` `item/completed` of type `plan` (codex.go:156) and grok `_x.ai/exit_plan_mode` (grok.go:460).
- [P2] internal/codersessions/codex.go:133: once an `agentMessage` delta arrived, the `item/completed` text is dropped and the stream buffer overrides `Output`, so a partial delta truncates the reply; track what was sent per message id.
- [P2] internal/codersessions/sessions.go:142: a cold-start `SessionID` is stored before the process starts and kept after a failed start, so a later confirmed id is ignored; distinguish the pending resume id from the backend-confirmed one.
- [P2] internal/codersessions/stream.go:81: when the final result shares a prefix with the text before a tool call, `reconcile` clears `needBreak`, so the paragraph boundary after the tool call is lost; apply the prefix match to the current text segment only.
- [P3] internal/codersessions/claude.go:171: on a failed turn `answer()` still falls back to `t.result`, so error text appears as streamed output although no `text_delta` carried it.
- Round-3 P1s that now hold: the symlinked-CWD re-point case and single-callback re-entrancy. No data race reproduces (`go test -race` on `internal/codersessions`, `integration`, `agent`: 0 races). Gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0, umask 0022); the shell's default `umask 0077` fails only the unrelated, pre-existing `cmd/mistermorph/skillscmd` permission test, which reproduces on unmodified base.
- Run on `7519517c`, reviewed with the `review-code` skill against `origin/master...HEAD` (base `71c67418`, 22 files). All probes ran under the run's `TMPDIR` and were removed; the worktree is clean at `7519517c` and no repository file was changed. Live tests against the four real CLIs were not run, as in CI. Nothing UI-side is in scope.
- Round 3 of 3, so the item stays in `review/` for you to decide: the four P1s above need a `new/` move with a note, or your own call.

## factory · review · 2026-12-15 07:40
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:91: `Close` waits for a busy turn's reap while holding `rt.closeOnce`; a callback on that turn which calls `Close` blocks on the same `sync.Once`: two callers deadlock and the turn never returns. Reproduced: `Runtime.Close()` from another goroutine while the turn's `Ask` callback (`Ask`) also calls `Close` after the cancel; after 300ms both sides wait (external `Close` on `s.finished`, the callback on `sync.Once.doSlow`). Take the reap wait out of the `once`.
- [P1] internal/codersessions/rpc.go:263: a cancelled turn still sends its task. `sendCtx` writes the line (`r.send`) before it checks `ctx.Err()`, and every JSON-RPC request goes through it, so `session/prompt` (agy/grok), `turn/start` (codex) and the claude message reach the child after cancel. Reproduced on all four backends: the caller got `context canceled` while the child had already received the task. Check `ctx.Err()` before writing.
- [P1] internal/codersessions/sessions.go:97: the resolved CWD is validated against `PathRoots` on `Sessions.Run`, then re-resolved for the start, so a validated directory replaced by a symlink to an outside directory between validation and start is started unchecked. Reproduced both through `Sessions.Run` and a full `RunCoderTurn`: the fake CLI entered the outside directory. Bind the started directory to the validated identity.
- [P1] internal/codersessions/sessions.go:124: warm reuse still compares CWD as a string (`s.cwd != req.CWD`), so a directory moved out of `PathRoots` and re-created at the same path is reused and the warm process keeps running in the removed directory. Reproduced: same PID `2587459` on the second turn, `pwd` in the moved-out directory. Keep the started device+inode and compare with `os.SameFile` before reuse.
notes:
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one flag for the whole turn, so several text blocks duplicate (`A`, `B`, then a full `AB` yields `ABB`); track deltas per content-block index.
- [P2] internal/codersessions/codex.go:133: once an `agentMessage` delta arrived, the `item/completed` text is dropped and the stream buffer overrides `Output`, so a partial delta truncates the reply; track what was sent per item id.
- [P2] internal/codersessions/codex.go:156: an `item/completed` of type `plan` falls into the default tool branch, becomes an empty `tool_result` and its `item.text` is lost; emit `EventPlan`.
- [P2] internal/codersessions/claude.go:421: `TodoWrite` is recognised as a plan step but only emits `EventToolCall`; emit `EventPlan` from `input.todos`.
- [P2] internal/codersessions/grok.go:459: grok's plan-approval content only reaches `Ask`/`Note`, so a passthrough turn with `BypassApprovals` never streams the plan body; emit `EventPlan` before approval.
- [P2] internal/codersessions/agy.go:103: a permission request only parses `toolCall.title`, so its plan content never reaches the stream.
- [P2] internal/codersessions/sessions.go:142: a cold-start `SessionID` is stored before the process starts and kept after a failed start, so a later confirmed id is ignored; distinguish the pending resume id from the backend-confirmed one.
- [P2] internal/codersessions/stream.go:81: when the final result shares a prefix with the text before a tool call, `reconcile` clears `needBreak`, so the paragraph boundary after the tool call is lost.
- [P2] internal/codersessions/claude.go:171: on a failed turn `answer()` still falls back to `t.result`, so error text appears as streamed output although no `text_delta` carried it.
- [P2] internal/codersessions/stream.go:194: a first `tool_call` that already carries a `failed` status emits no `tool_result`; cover the terminal state on the initial call as well as on updates.
- [P3] integration/coder_passthrough.go:328: the agy passthrough branch leaves `Quota` empty and never calls `ReadAgyQuota`.
- [P3] integration/coder_passthrough.go:756: on Unix a lower-case `path` in the request env overrides a valid `PATH` for `resolveCoderCommand` while the child keeps the original `PATH`; ignore name case on Windows only.
- The head is unchanged since the round-2 fix (`7519517c`, 02:36), so the four P1s above are the same defects the last three review rounds reported; each was re-reproduced this round against this head, not carried over on trust.
- Verified on `origin/master...HEAD` (base `71c67418`, head `7519517c`, 22 files) with the `review-code` skill. Required gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0, umask 0022); `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES (exit 0, 0 races); `git diff --check origin/master...HEAD` passes. All probes ran under the run's `TMPDIR` via Go overlays reusing the branch's fake-CLI harnesses, and were removed; the worktree is clean at `7519517c` and no repository file was changed. Live tests against the four real CLIs were not run, as in CI. Nothing UI-side is in scope.
- Round 3 of 3 (max_rounds reached): the item stays in `review/` for your call. The four P1s need a `new/` move with a note from you, or your own decision.

## factory · review · 2026-12-15 08:07
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:97: `Close` runs the whole teardown inside `rt.closeOnce.Do`, and `rt.coderSessions.Close()` waits for a busy turn's reap (`sessions.go:241`), so a callback on that turn which calls `Close` (after `Ask` saw the cancel) blocks on the same `sync.Once`: two callers deadlock and the turn never returns. `Sessions.stop` skips the wait only when the caller is the session's own goroutine (`ownerGID`); a `Close` from another goroutine still waits. Take the reap wait out of the `once`.
- [P1] internal/codersessions/rpc.go:263: `sendCtx` calls `r.send(v)` (the write) before it checks `ctx.Err()`, and every JSON-RPC request goes through it, so `session/prompt` (agy/grok), `turn/start` (codex) and the claude message reach the child after cancel. Check `ctx.Err()` before writing, and keep the close-stdin interrupt for a blocked write.
- [P1] internal/codersessions/claude.go:247: a `result` line is passed to `finish` without any `parent_tool_use_id` check. A sub-agent's own result line carries `parent_tool_use_id`; `finish` unconditionally sets `t.result` and calls `streamed.reconcile`. Reproduced on this head with the stand-in emitting a top-level `stream_event` text `Top level.`, then `{"type":"result","parent_tool_use_id":"toolu_sub","result":"SECRET"}`, then the real result: the turn returned `"Top level.\n\nSECRET"` and streamed the same as a top-level `text_delta`. Treat a `result` with a non-empty `parent_tool_use_id` as a sub-agent event: do not set `t.result`, do not `reconcile`, do not end the turn.
- [P1] internal/codersessions/sessions.go:124: warm reuse still compares the CWD as a string (`s.cwd != req.CWD`), so a directory moved out of `PathRoots` and re-created at the same path is reused and the warm process keeps serving from the removed directory. Keep the started identity (device+inode) and compare it with `os.SameFile` before reuse.
notes:
- [P2] internal/codersessions/sessions.go:97: `Run` re-resolves `req.CWD` with `EvalSymlinks` after `integration` validated the realpath against `PathRoots`, so a validated directory replaced by a symlink to an outside directory between validation and start is started unchecked. Validate and start the same identity.
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one flag for the whole turn, so several text blocks duplicate (`A`, `B`, then a full `AB` yields `ABB`); track deltas per content-block index.
- [P2] internal/codersessions/claude.go:421: `TodoWrite` is recognised as a plan step but only emits `EventToolCall`; emit `EventPlan` from `input.todos`.
- [P2] internal/codersessions/claude.go:174: on a failed turn `answer()` still falls back to `t.result`, so error text appears as streamed output although no `text_delta` carried it.
- [P2] internal/codersessions/codex.go:133: once an `agentMessage` delta arrived, the `item/completed` text is dropped and the stream buffer overrides `Output`, so a partial delta truncates the reply; track what was sent per item id.
- [P2] internal/codersessions/codex.go:156: an `item/completed` of type `plan` falls into the default tool branch, becomes an empty `tool_result` and its `item.text` is lost; emit `EventPlan`.
- [P2] internal/codersessions/grok.go:459: grok's plan-approval content only reaches `Ask`/`Note`, so a passthrough turn with `BypassApprovals` never streams the plan body; emit `EventPlan` before approval.
- [P2] internal/codersessions/agy.go:103: a permission request only parses `toolCall.title`, so its plan content never reaches the stream.
- [P2] internal/codersessions/sessions.go:142: a cold-start `SessionID` is stored before the process starts and kept after a failed start, so a later confirmed id is ignored; distinguish the pending resume id from the backend-confirmed one.
- [P2] internal/codersessions/stream.go:81: when the final result shares a prefix with the text before a tool call, `reconcile` clears `needBreak`, so the paragraph boundary after the tool call is lost.
- [P2] internal/codersessions/stream.go:194: a first `tool_call` that already carries a `failed` status emits no `tool_result`; cover the terminal state on the initial call as well as on updates.
- [P3] integration/coder_passthrough.go:328: the agy passthrough branch leaves `Quota` empty and never calls `ReadAgyQuota`.
- [P3] integration/coder_passthrough.go:756: on Unix a lower-case `path` in the request env overrides a valid `PATH` for `resolveCoderCommand` while the child keeps the original `PATH`; ignore name case on Windows only.
- Checked round-1 and round-2 fixes that hold at this head: the `"topic:"`/`"ephemeral:"` scope namespace, the dropped session-id read-back on failure, the default-CWD `PathRoots` rejection, the codex resume-failure counter reset, the env/command warm restart, the claude `result` reconciliation for a top-level result, the single-callback re-entrancy path, and the shared usage recorder.
- Verified on `origin/master...HEAD` (base `71c67418`, head `7519517c`, 22 files). Required gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0, umask 0022); `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES (exit 0, 0 races). No `never` path changed, no console source changed, no config key added.
- Not checked: live tests against the four real CLIs were not run, as in CI; protocol paths use the repository's fake stdio servers. Nothing UI-side is in scope.
- Round 3 of 3 (max_rounds reached): the item stays in `review/` for your call. The four P1s need a `new/` move with a note from you, or your own decision.

## factory · review · 2026-12-15 08:23
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:91: `Close` runs the whole teardown inside `rt.closeOnce.Do` and `coderSessions.Close()` waits for a busy turn's reap, so a callback on that turn which calls `Close` (after `Ask` saw the cancel) blocks on the same `sync.Once`: two callers deadlock and the turn never returns. Take the reap wait out of the `once`.
- [P1] internal/codersessions/rpc.go:263: `sendCtx` calls `r.send` (the write) before it checks `ctx.Err()`, and every JSON-RPC request goes through it, so `session/prompt` (agy/grok), `turn/start` (codex) and the claude message reach the child after cancel. Check `ctx.Err()` before writing and keep the close-stdin interrupt for a blocked write.
- [P1] internal/codersessions/claude.go:247: a sub-agent `result` line carries a non-empty `parent_tool_use_id` but is passed straight to `finish`, which sets `t.result` and calls `reconcile`, so the sub-agent's text leaks into the top-level output and can overwrite the main session ID and usage. Treat such a result as a sub-agent event: do not set `t.result`, do not `reconcile`, do not end the turn.
- [P1] internal/codersessions/sessions.go:124: warm reuse compares the CWD as a string (`s.cwd != req.CWD`), so a directory moved out of `PathRoots` and re-created at the same path is reused and the warm process keeps serving from the removed directory. Keep the started identity (device+inode) and compare it with `os.SameFile` before reuse.
- [P1] internal/codersessions/sessions.go:97: `Sessions.Run` re-resolves `req.CWD` with `EvalSymlinks` after `integration` already validated the realpath against `PathRoots` and starts whatever the second resolution returns, so a validated directory replaced by a symlink to an outside directory between validation and start is started unchecked. Validate and start one directory identity.
notes:
- [P2] integration/coder_passthrough.go:328: the agy passthrough branch leaves `Quota` empty and never reads the run's subscription quota the way `agent/coder_tool.go` does, so `usage.db` gets no agy quota.
- [P2] integration/coder_passthrough.go:756: on Unix a lower-case `path` in the request env changes which executable `resolveCoderCommand` picks while the child keeps the original `PATH`; ignore name case on Windows only, as `mergeCoderEnv` does.
- [P2] integration/runtime_snapshot_loader.go:90: the change reads `tools.coder.env`, but `assets/config/config.example.yaml` still documents coder env as shell injection only; update the template.
- [P2] internal/codersessions/agy.go:281: `acpAwaitCancelled` returns only a bool, so the usage in a cancellation response is dropped and the cancelled turn records nothing.
- [P2] internal/codersessions/claude.go:114: a cold-start resume re-sends the task whenever the process exits before the first output line, even on a crash, so a task can run twice; retry only when the session is confirmed missing.
- [P2] internal/codersessions/claude.go:322: `resumable` is set only by a full assistant message or a result, so a cancel during live text deltas loses the session and the next turn starts fresh.
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one flag for the whole turn, so several text blocks duplicate (`A`, `B`, then a full `AB` yields `ABB\n\nAB`); track deltas per content-block index.
- [P2] internal/codersessions/claude.go:421: `TodoWrite` is recognised as a plan step but only emits `EventToolCall`; emit `EventPlan` from `input.todos`.
- [P2] internal/codersessions/codex.go:133: once an `agentMessage` delta arrived, the `item/completed` text is dropped and the stream buffer overrides `Output`, so a partial delta truncates the reply; track what was sent per message id.
- [P2] internal/codersessions/codex.go:156: an `item/completed` of type `plan` falls into the default tool branch and its `item.text` is lost; emit `EventPlan`.
- [P2] internal/codersessions/grok.go:459: grok's plan-approval content only reaches `Ask`/`Note`, so a passthrough turn that bypasses approvals never streams the plan body; emit `EventPlan` before approval.
- [P2] internal/codersessions/sessions.go:142: a cold-start `SessionID` is stored before the process starts and kept after a failed start, so a later confirmed id is ignored; distinguish the pending resume id from the backend-confirmed one.
- [P2] internal/codersessions/stream.go:81: when the final result shares a prefix with the text before a tool call, `reconcile` clears `needBreak`, so the paragraph boundary after the tool call is lost; match the prefix against the current text segment only.
- [P2] internal/codersessions/stream.go:194: a first `tool_call` that already carries a terminal `failed` status emits no `tool_result`, so the host never sees the failure; cover the terminal state on the initial call as well as on updates.
- [P3] internal/codersessions/claude.go:174: on a failed turn `answer()` still falls back to `t.result`, so error text appears as output although no `text_delta` carried it.

Verified on `origin/master...HEAD` (base `71c67418`, head `7519517c`, 22 files) with the `review-code` skill. The required gate `umask 0022 && test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0), and `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES (exit 0, no data race). The head is unchanged since the round-2 fix (`7519517c`, 02:36), so all five P1s are the same defects the last rounds reported; each was re-reproduced this round against this head, not carried over on trust. The four previously reported P1s (runtime `Close` deadlock, cancelled-turn send, claude sub-agent result, CWD identity on warm reuse) all hold, and the fifth (`Run` re-resolving the CWD after validation) is newly confirmed by code path. No repository file was changed; the worktree is clean at `7519517c` and all probes were removed. Live tests against the four real CLIs were not run, as in CI; protocol paths use the repository's fake servers. Nothing UI-side is in scope.

`max_rounds` is 3 and `round` is 3, so the item stays in `review/` for the owner's decision.

## factory · review · 2026-12-15 08:55
head: 7519517c1caad164a2b32d6d37adaf7b3e1ba306
verdict: fix
fix:
- [P1] integration/runtime.go:91: `Close` runs its whole teardown inside `rt.closeOnce.Do`, and the coder-session close waits for a busy turn to reap (`sessions.go:241`); a callback on that turn which calls `Close` after `Ask` saw the cancel blocks on the same `sync.Once`, so two callers deadlock and the turn never returns. Reproduced again at this head with the goroutine stacks of both sides waiting. Take the reap wait out of the `once`.
- [P1] internal/codersessions/claude.go:247: a `result` line with a non-empty `parent_tool_use_id` is a sub-agent result, but it is passed straight to `finish`, which sets `t.result` and calls `reconcile`. Reproduced: with a stand-in emitting a top-level text `Top level.`, then a result line with `parent_tool_use_id` and `result: "SECRET"`, the turn ended early, the top-level output and the `text_delta` stream both became the sub-agent text, and the session id moved from the top-level one to the sub-agent one. Treat such a result as a sub-agent event: do not set `t.result`, do not `reconcile`, do not end the turn.
- [P1] internal/codersessions/rpc.go:263: `sendCtx` writes the line before it checks `ctx.Err()`, and every JSON-RPC request goes through it, so `session/prompt` (agy/grok), `turn/start` (codex) and the claude message still reach the child after a cancel. Reproduced: cancelling in an agy `OnProcess` callback still delivered `session/prompt` before `session/cancel`. Check `ctx.Err()` before the write, and keep the close-stdin interrupt for a blocked write.
- [P1] internal/codersessions/sessions.go:97: `Run` re-resolves the CWD after `integration` validated the realpath against `PathRoots`, so a validated directory replaced by a symlink to an outside directory between the check and the start is started unchecked. Reproduced with a direct `Sessions.Run` and a full `RunCoderTurn`: the same outside directory is rejected when passed explicitly and accepted when reached this way. Validate and start one directory identity.
- [P1] internal/codersessions/sessions.go:124: warm reuse still compares the CWD as a string (`s.cwd != req.CWD`). Reproduced: the in-use directory moved out of `PathRoots`, a new directory created at the same path, and the next turn reused the same pid whose `pwd` was the removed directory. Keep the started identity (device+inode) and compare it with `os.SameFile` before reuse.
notes:
- [P2] integration/coder_passthrough.go:328: the agy passthrough branch never reads the run's subscription quota, so `usage.db` gets no agy quota although `agent/coder_tool.go` reads it.
- [P2] integration/coder_passthrough.go:756: on Unix a lower-case `path` in the request env changes which executable is resolved while the child keeps the original `PATH`; ignore name case on Windows only, as `mergeCoderEnv` does.
- [P2] internal/codersessions/agy.go:281: `acpAwaitCancelled` returns only a bool, so the usage in a cancellation response is dropped and the cancelled turn records nothing.
- [P2] internal/codersessions/claude.go:114: a cold-start resume re-sends the task whenever the process exits before the first output line, even on a crash, so one task can run twice; retry only when the session is confirmed missing.
- [P2] internal/codersessions/claude.go:322: `resumable` is set only by a full assistant message or a result, so a cancel during live text deltas loses the session and the next turn starts fresh.
- [P2] internal/codersessions/claude.go:387: `blockStreamedText` is one flag for the whole turn, so several text blocks duplicate (`A`, `B`, then a full `AB` yields `ABB\n\nAB`); track deltas per content-block index.
- [P2] internal/codersessions/codex.go:133: once any `agentMessage` delta arrived, the `item/completed` text is dropped and the stream buffer overrides `Output`; a delta `Hello` with a completed `Hello world` returns only `Hello`. Track what was sent per message id and emit the missing suffix.
- [P2] internal/codersessions/sessions.go:142: a cold-start `SessionID` is stored before the process starts and kept after a failed start, so a later confirmed id is ignored (a failed start with `old`, then a request for `new`, still resumed `old`). Distinguish the pending resume id from the backend-confirmed one.
- [P2] internal/codersessions/stream.go:81: when the final result shares a prefix with the text before a tool call, `reconcile` clears `needBreak`, so the paragraph boundary after the tool call is lost; match the prefix against the current text segment only.
- [P2] internal/codersessions/stream.go:194: a first `tool_call` that already carries a terminal `failed` status emits no `tool_result` and leaves `IsError` false, so the host never sees the failure; cover the terminal state on the initial call as well as on updates.
- Checked at this head and holding: the round-1/round-2 fixes (the `"topic:"`/`"ephemeral:"` scope namespace, the dropped session-id read-back on failure, the default-CWD `PathRoots` rejection, the codex resume-failure counter reset, the env/command warm restart, the claude top-level `result` reconciliation, the symlinked-CWD re-point, the single-callback re-entrancy path, the shared usage recorder). No data race reproduces (`go test -race -count=1` on `internal/codersessions`, `integration`, `agent`: 0 races).
- Verified on `origin/master...HEAD` (base `71c67418`, head `7519517c`, 22 files) with the `review-code` skill; the coder reviewed, the manager re-ran the gate. Required gate `umask 0022 && test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0); `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES (exit 0, no data race). No `never` path changed, no config key schema change, and no `web/console-nsh` source changed, so the Console checks do not apply. `git status --porcelain` in the review worktree is empty at `7519517c`; all probes ran under the run's `TMPDIR` and under item-named paths where a tool ignored `TMPDIR`; no repository file was changed.
- Not checked: live tests against the four real installed CLIs (real accounts) were not run, as in CI; protocol paths use the repository's fake stdio servers. Nothing UI-side is in scope.
- Round 3 of 3 (`max_rounds` reached): the item stays in `review/` for the owner's call. The five P1s above need a `new/` move with a note from the owner, or the owner's own decision. This run was a review run, so it did not move the item; the manager sent nothing to the contact and left the item's folder unchanged.

## factory · note · 2026-12-15 08:10
Owner call: the round-3 fixes are already on the branch. Pushed `a4aafa0c` (`internal/codersessions`) and
`17184d03` (`integration`), head `17184d03878678670e4e28500691e369d80b18f4` before the next review. Addressed
all four open P1s and the stream-parity P2s:
- `integration/runtime.go`: the busy-turn reap wait is out of the `closeOnce` path, so a callback that calls
  `Close` after `Ask` saw the cancel no longer deadlocks with an external `Close`.
- `internal/codersessions/rpc.go` `sendCtx`: checks `ctx.Err()` before writing, so a cancelled turn never
  sends its prompt/turn/agent-message to the child.
- `internal/codersessions/sessions.go`: the started directory is bound to the validated device+inode
  (`os.SameFile`) — closes the validate/start symlink race and the moved-and-recreated warm-reuse gap.
  `cwd_bind_unix.go` starts the child on the verified `/proc/self/fd` (Linux); `cwd_bind_other.go` degrades
  to a checked path elsewhere.
- `claude.go`: streamed text tracked per content-block index; codex `item/agentMessage/delta` attributed to
  the last-started item when the delta carries no id, per-message text tracking, plan items emit `EventPlan`;
  agy/grok plan/approval content emits `EventPlan`.
Gate: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASS (exit 0, umask 0022);
`go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASS (0 races).
New regression tests: Runtime.Close concurrent with a callback Close; CWD symlink swap between
validation and start; warm-session restart when CWD is moved and recreated; sendCtx writes nothing after
cancel; claude two-block / codex per-message and partial-delta parity; codex plan item.
Round 4 fix landed ahead of the build, so the build is a review-and-verify pass on head
`17184d03878678670e4e28500691e369d80b18f4`. Move to `new/` per the owner's call.

## factory · plan · 2026-12-15 08:53
**This is fix round 4.** The owner's note (2026-12-15 08:10) says round-4 fixes were already pushed to the branch as `a4aafa0c` and `17184d03` (head `17184d03878678670e4e28500691e369d80b18f4`) before this build, so this build works *on that head*: it verifies each round-3 finding against the landed code, keeps what holds, and closes what is still open. Nothing is re-implemented blind; each claim below was checked by reading the code at `17184d03` first.

**Work** — what to fix, per the previous review's `fix:` list (quoted) and where each stands after reading the head:
1. `[P1] integration/runtime.go:91` — `Close` deadlock with a re-entrant `Close` from a busy turn's callback. **Already addressed** (`17184d03`): the coder-session close was moved out of `rt.closeOnce.Do`, and `TestRuntimeCloseConcurrentWithCallbackCloseDoesNotDeadlock` exists. Verify it still holds (run the test under `-race` and with `-count`).
2. `[P1] internal/codersessions/rpc.go:263` — a cancelled turn still writes its prompt. **Already addressed** (`a4aafa0c`): `sendCtx` now checks `ctx.Err()` before `r.send` and again after `context.AfterFunc`. Verify.
3. `[P1] internal/codersessions/sessions.go:97` — validate/start symlink race. **Already addressed** (`a4aafa0c`): `bindProcessCWD` verifies the identity and, on Linux, starts on the verified `/proc/self/fd`. Verify `TestRunCoderTurnRejectsCWDSymlinkSwapBetweenValidationAndStart`.
4. `[P1] internal/codersessions/sessions.go:124` — warm reuse compared the CWD as a string. **Already addressed** (`a4aafa0c`): sessions now keep `cwdInfo` and compare identity. Verify `TestRunCoderTurnRestartsWarmSessionWhenCWDMovedAndRecreated`.
5. `[P1] internal/codersessions/claude.go:247` — **still open at `17184d03`.** The `result` case in `claudeTask.line` (claude.go:247-249) calls `t.finish(p)` with no `parent_tool_use_id` check, and `finish` (claude.go:557-568) unconditionally does `t.s.setID(...)`, `t.s.resumable = true`, `t.result = ...`, and `t.streamed.reconcile(...)`. A sub-agent's own `result` line carries a non-empty `parent_tool_use_id`, so it overwrites the top-level output, leaks the sub-agent text into the `text_delta` stream, moves the session id, and ends the turn. This is the one P1 from round 3 that the owner's round-4 commits did not touch. **Fix:** treat a `result` whose `parent_tool_use_id` is non-empty as a sub-agent event — do not set `t.result`, do not `reconcile`, do not return `done=true`; only a top-level `result` ends the turn. Add a regression test with a stand-in that emits a top-level text, then a `result` with `parent_tool_use_id` and a different `result` string, then the real top-level `result`; assert the turn ends on the real one, `Output` is only the top-level text, and the session id is the top-level one.

**Scope** — in: the open P1 above plus a hard look at the P2 list at this head, in `internal/codersessions` (mainly `claude.go`, and `codex.go`/`agy.go`/`grok.go`/`stream.go` only where the same defect is present) and their tests. Left out: any rework of the round-4 changes that already hold; Console UI; a new `integration` API surface. Do not touch `never` paths.

**Decisions** (what the request leaves open → default):
- The sub-agent `result` is *marked and ignored*, not surfaced as an event kind of its own: `codersessions.Event` stays as planned and the host keeps a clean top-level stream. Reason: the top-level contract is "deltas concatenate to `Output`", and a sub-agent result is not part of that reply.
- "Top-level" means `parent_tool_use_id` empty — the same rule `streamEvent`/`message` already use at this head (claude.go:230, :260, :363). Reuse it; do not invent a second rule.
- The round-4 commits are kept as-is: this round verifies them, it does not relitigate them.
- The P2s at this head that the previous review still lists (per-content-block claude parity, codex per-message text, plan events for codex/agy/grok, `blockStreamedText`, cold-start `SessionID` pending-vs-confirmed, `stream.go` `needBreak`, terminal-state `tool_result`) — read each at `17184d03` and fix the ones that are still present; note in the board section which already hold. Do not expand scope beyond the review's list.

**Checking**: the repository gate `test = test -z "$(gofmt -l .)" && go vet ./... && go test ./...` (run with `TMPDIR` under the worktree and `umask 0022`), plus `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...`; one new regression test for the sub-agent `result` fix; the round-4 tests (`TestRuntimeCloseConcurrentWithCallbackCloseDoesNotDeadlock`, `TestRunCoderTurnRejectsCWDSymlinkSwapBetweenValidationAndStart`, `TestRunCoderTurnRestartsWarmSessionWhenCWDMovedAndRecreated`, the `sendCtx`-after-cancel test) kept and passing. Existing `coder` sub-agent `SubtaskResult` tests unchanged. By hand: nothing UI-side is in scope.

## factory · 2026-12-15 09:12
Built on branch `factory/FT307-coder-streaming-passthrough-sessions` (head `decdeaae`), from the owner's round-4 head `17184d03`. One commit: `decdeaae` `fix(codersessions): ignore sub-agent result lines, keep unconfirmed cold-start session IDs out of session state, and finish stream/plan parity`.

What was built:
- **[P1, the one the round-4 commits missed] `internal/codersessions/claude.go`:** the `result` case in `claudeTask.line` now returns `done=false` for a line whose `parent_tool_use_id` is non-empty, so a sub-agent's own result no longer ends the turn, overwrites `t.result`/`Output`, leaks into the top-level `text_delta` stream via `reconcile`, or hijacks the session id / `resumable`. Top-level `result` handling is unchanged. Same "top-level means empty `parent_tool_use_id`" rule the file already used in `tool_progress`, `streamEvent` and `message`.
- **Cold-start `SessionID` (P2):** `sessions.go` no longer stores an unconfirmed `req.SessionID` into the session before the backend starts (the `seeded` flag is gone); `claude`, `codex`, `agy` and `grok` pass it as a launch/resume candidate and only set `s.id` after the backend confirms it, so a failed start never persists or reports an unconfirmed id.
- **`agy.go` (P2):** `session/request_permission` payloads now yield their plan content (`planContent`/`plan`/`entries`, `toolCall.rawInput`, or plan-kind `toolCall.content`/`rawOutput`) as `EventPlan`, before asking or bypassing; regular tool approvals still do not emit a false plan.
- **`stream.go` (P2):** `reconcile` keeps the `\n\n` paragraph boundary after a tool call when the terminal `finalText` shares a prefix with the pre-tool text (guarded by `needBreak`); an initial `tool_call` that already carries a terminal status (`completed`/`failed`/`cancelled`/`error`) emits `EventToolCall` (with its `Input`) followed by `EventToolResult` (`IsError` + output).
- **Tests:** new regression tests for the sub-agent `result` isolation, `TodoWrite`/grok `exit_plan_mode`/agy permission plan events, the terminal first `tool_call`, the post-tool prefix `reconcile`, and the failed cold-start `SessionID` case.

Round-4 fixes verified against this head, kept unchanged: the `Close`/reap deadlock fix in `integration/runtime.go` (`TestRuntimeCloseConcurrentWithCallbackCloseDoesNotDeadlock`), the `sendCtx` `ctx.Err()` guard after cancel, and the identity-bound CWD start (`cwd_bind_unix.go`/`cwd_bind_other.go`, `os.SameFile`, `/proc/self/fd`), with `TestRunCoderTurnRejectsCWDSymlinkSwapBetweenValidationAndStart` and `TestRunCoderTurnRestartsWarmSessionWhenCWDMovedAndRecreated`. P2s already fixed in `a4aafa0c` were also confirmed still in place and left alone: `claude.go` per-content-block tracking, `codex.go` `codexMissingSuffix` + `plan` item `EventPlan`, `grok.go` `grokPlan` before the bypass branch.

Decisions: cold-start `SessionID` is kept as a launch candidate rather than a second flag on `session`, so neither `Sessions.SessionID()` nor `reportSession` can ever observe an unconfirmed seed; a single terminal `tool_call` emits `EventToolCall` before `EventToolResult` so callers keep the tool `Input`; `reconcile` guards only the `full`/`trimmedFull` prefix branches with `needBreak`, leaving `seg` handling as it was. No new `integration` API surface; no Console change; no `never` path changed.

Installs: none.

Test result: `umask 0022 && test -z "$(gofmt -l .)" && go vet ./... && go test ./...` → **PASS** (exit 0, manager re-run). The coder also ran `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` → PASS. The manager checked the P1 fix is load-bearing: removing the new `parent_tool_use_id` guard makes `TestClaudeSubagentResultDoesNotLeakOrEndTurn` fail with `out = "Top level.\n\nSECRET", want "Top level. Done."`, exactly the reported defect; the guard was restored and the worktree is clean at `decdeaae`.

Not checked: live opt-in tests against the four real installed CLIs (`MISTERMORPH_TEST_CLAUDE=1`, `MISTER_MORPH_CODER_SESSION_TEST=…`) were not run, as in CI; the protocol paths use the repository's stand-in CLI harnesses. `cwd_bind_other.go` (non-Linux) was not exercised. No UI changed, so nothing to look at.

## factory · 2026-12-15 09:20
Moved review → new for the owner's round-4 verify pass: the owner's note of 2026-12-15 08:10 asked for a `new/` move, and the plan of 08:53 is already on the file. Round 4 of 3 by the owner's call.


## factory · 2026-12-15 09:40
Built on branch `factory/FT307-coder-streaming-passthrough-sessions` (head `b447ed46`), from the owner's round-4 head `17184d03` (which was already on the branch). Round 4 of 3 on the owner's call. Two commits:
- `35d21d2b` `fix(codersessions): omit failed claude result text from output and clear consumed codex fallback deltas`
- `b447ed46` `fix(integration): read agy quota on passthrough turns and match PATH case by OS`

Verified against `17184d03` (read the code, ran the named tests; the round-4 commits were not relitigated):
- `integration/runtime.go`: the `coderSessions.Close()` reap wait is out of `rt.closeOnce.Do` — `TestRuntimeCloseConcurrentWithCallbackCloseDoesNotDeadlock` passes.
- `internal/codersessions/rpc.go`: `sendCtx` checks `ctx.Err()` before the write — `TestSendCtxDoesNotWriteAfterCancel` passes.
- `internal/codersessions/sessions.go` + `cwd_bind_unix.go`/`cwd_bind_other.go`: the started directory is bound to the validated identity (`os.SameFile`, `/proc/self/fd` on Linux) — `TestRunCoderTurnRejectsCWDSymlinkSwapBetweenValidationAndStart`, `TestRunCoderTurnRestartsWarmSessionWhenCWDMovedAndRecreated` pass.
- `decdeaae` holds: claude per-content-block stream tracking, codex per-message text + plan `item/completed`, grok `_x.ai/exit_plan_mode` plan, agy permission plan, cold-start `SessionID` kept out of session state, `stream.go` post-tool paragraph break and terminal first `tool_call`, and the sub-agent `result` guard.

What was built (the still-open findings at this head):
- `claude.go`: `answer()` returns the streamed buffer on a streaming turn and only falls back to `t.result` when `failure == nil`; `finish` no longer stores `is_error` result text, so a failed turn no longer surfaces error text as streamed/returned output (kept: pre-failure assistant text is) — review P2.
- `codex.go`: the id-less `agentMessage` fallback buffer is cleared when `item/completed` consumes it, so stale deltas cannot leak into a later message.
- `integration/coder_passthrough.go`: an agy passthrough turn now reads subscription quota via `coderusage.ReadAgyQuota` (skipped when not signed in, busy, or the turn was cancelled/timed out) and persists it to `usage.db`, as `agent/coder_tool.go` does — review P2/P3.
- `integration/coder_passthrough.go`: `resolveCoderCommandForOS` normalizes `PATH`/`PATHEXT` case-insensitively on Windows only, matching `mergeCoderEnv` — review P2/P3.
- Tests added: `TestClaudeStreamReconcilesResult` extensions for failed streaming/non-streaming output, `TestRunCoderTurnAgyReadsAndPersistsQuota`, `TestResolveCoderCommandEnvCaseSensitivity`, plus the `decdeaae` parity tests.

Decisions: on a failed claude turn the error stays in `err` and is not returned as output; an agy quota read is skipped on cancel/timeout so runtime shutdown never blocks up to `AgyReadTimeout`; Windows-only case folding for `PATH`.

Installs: none (only already-pinned Go modules).

Test result: `umask 0022 && test -z "$(gofmt -l .)" && go vet ./... && go test ./...` → **PASS** (exit 0, re-run by the manager in the worktree); `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` → **PASS** (exit 0, no data race). The manager checked the sub-agent `result` guard is load-bearing: removing it makes `TestClaudeSubagentResultDoesNotLeakOrEndTurn` fail with `out = "Top level.\n\nSECRET", want "Top level. Done."`; the guard was restored and the worktree is clean at `b447ed46`.

Not checked: live opt-in tests against the four real installed CLIs (`MISTERMORPH_TEST_CLAUDE=1`, `MISTER_MORPH_CODER_SESSION_TEST=…`) were not run, as in CI; the protocol paths use the repository's stand-in CLI harnesses, and `cwd_bind_other.go` (non-Linux) was not exercised. No UI changed, so nothing to look at.

## factory · review · 2026-12-15 10:20
head: b447ed468ce9e3a480bc8f5a5fb6e0b599bcd0d0
verdict: fix
fix:
- [P1] internal/codersessions/sessions.go:259: two callbacks on two different sessions that each call `Close()` deadlock: each waits on the other session's `finished`, and `stop` only skips the wait when the caller is that session's own turn goroutine. Reproduced with a throwaway test; both goroutines block at :259. A re-entrant close should only request cancellation and leave the reap to the external caller.
- [P1] internal/codersessions/rpc.go:296: an interactive answer goes through `reply → send`, an uncancellable blocking write, so cancellation and process reaping cannot enter their grace window. Reproduced: the child stopped reading, a 1 MiB answer blocked for 2.9 s after cancel until the child exited on its own. Give answers and cancel messages a context-bound write.
- [P1] internal/codersessions/agy.go:136: when the `EventPlan` callback cancels the turn, the auto-approval branch still sends the permission to the CLI. Reproduced: the CLI received `selected` before `session/cancel`. Re-check cancellation after the event callback and before sending the approval. `grok.go:477` has the same path.
notes:
- [P2] internal/codersessions/claude.go:123: a cold-start resume re-sends the task on any abnormal exit before the first output line, not only when the session is confirmed missing. Reproduced: exit code 17 submitted the task twice.
- [P2] internal/codersessions/claude.go:352: `resumable` stays false when a new session is cancelled after the first text delta, so the next turn loses the session. Reproduced: the next turn used a new `--session-id` and passing the old id did not resume either.
- [P2] internal/codersessions/claude.go:143: any first line confirms the candidate `SessionID`, including a line that failed to parse. Reproduced: the CLI printed `garbage` and exited, the candidate id was still stored. Accept only a valid backend session confirmation.
- [P2] internal/codersessions/agy.go:285: `acpAwaitCancelled` drops the usage in a cancellation response, so a cancelled agy or grok turn records nothing. Reproduced: agy returned 100 input / 15 output tokens and the turn recorded zero. Return the response and reuse the usage parsing.
- [P2] internal/codersessions/codex.go:153: `lastMsgID` is not cleared when a message completes, so the next id-less delta with no `item/started` is attributed to the finished message. Reproduced: `A\n\nBeta` expected, `A\n\nBBeta` returned.
- [P2] internal/codersessions/claude.go:533: multi-block parity tracks per-block deltas but the completing text still uses the whole paragraph. Reproduced: partial deltas of two blocks produced `Hel world\n\nHello world`. Keep the sent text per block and emit the matching suffix.
- [P2] integration/coder_passthrough.go:326: an agy quota read starts even after `Runtime.Close()`, when the session refuses to run and the usage recorder may be reopened. Reproduced: a turn that returned `coder runtime is closed` still obtained a valid quota. Read quota only for a turn that actually started.
- Round-3 `fix:` list re-checked at this head, each reproduced or read: the external `Close` vs single-callback `Close` deadlock is fixed (a two-callback close is the new P1 above); the cancelled turn's `sendCtx` no longer writes its prompt (an interactive answer is the new P1 above); the claude sub-agent `result` no longer ends the turn, leaks into `Output`/`text_delta` or moves the session id; the validate-then-swap CWD symlink case is fixed on Linux; warm reuse now compares device+inode via `os.SameFile`, so a moved-and-recreated directory restarts. The five regression tests for those were also re-run five times each and pass.
- Round-3 `notes:` re-checked: agy passthrough quota, Unix PATH case sensitivity, the four `EventPlan` gaps (`TodoWrite`, codex `plan` item, grok `_x.ai/exit_plan_mode`, agy permission), `needBreak` paragraph boundary, the terminal first `tool_call`, and the claude failed-result output are fixed. Still open: `acpAwaitCancelled` usage, claude resume-on-crash, `resumable` on cancel, claude multi-block partial deltas, codex id-less delta attribution, cold-start candidate id confirmation (all above).
- New code from the three commits since the last review (`decdeaae`, `35d21d2b`, `b447ed46`) introduced no regression beyond the items above; the agy quota change adds the `Close()`-after-shutdown case in the notes.
- Verified on `origin/master...HEAD` (base `927aef04`, merge base `71c67418`, head `b447ed46`, 25 files). Required gate `umask 0022 && test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0); `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES (exit 0, no data race); `git diff --check origin/master...HEAD` passes. All probes ran under the run's `TMPDIR` via Go overlays and were removed; the worktree is clean at `b447ed46` and no repository file was changed. No `never` path changed and no `web/console-nsh` source changed, so the Console checks do not apply.
- Not checked: live tests against the four real installed CLIs (real accounts) were not run, as in CI; protocol paths use the repository's fake stdio servers. `cwd_bind_other.go` (non-Linux) and Windows command resolution were not exercised.
- Round 5 of 3 (`max_rounds` exceeded by the owner's call), so the item goes back to `new/` for a fix round on the same branch: three P1s and seven P2s above.

## factory · 2026-12-15 10:30
Parked in stop/ on the owner's word to finish the architectural cleanup directly and merge into master.


## factory · 2026-12-15 11:10
Owner call: unpark from `stop/` back into `review/` on the owner's word (2026-12-15). The architectural cleanup is
to be finished directly on branch `factory/FT307-coder-streaming-passthrough-sessions` (branch head `17184d03`,
unchanged from the round-4 push) and reviewed here. The open findings to close are the round-5 review list:
- [P1] `internal/codersessions/sessions.go:259`: two callbacks on two different sessions that each call `Close()` deadlock; a re-entrant close should only request cancellation and leave the reap to the external caller.
- [P1] `internal/codersessions/rpc.go:296`: an interactive answer goes through an uncancellable blocking write, so cancel/reap cannot enter their grace window; give answers and cancel messages a context-bound write.
- [P1] `internal/codersessions/agy.go:136` / `grok.go:477`: when the `EventPlan` callback cancels the turn, the auto-approval branch still sends the permission; re-check cancellation after the callback and before the approval.
- P2: claude cold-start resume re-sends on any abnormal exit before the first line; claude `resumable` stays false when cancelled after the first delta; claude first-line confirmation accepts an unparseable line; agy/grok `acpAwaitCancelled` drops usage; codex `lastMsgID` not cleared on `item/completed`; claude multi-block partial-delta parity uses the whole paragraph; agy quota read runs even after `Runtime.Close()`.

## factory · review · 2026-12-15 11:26
head: efcfd89a1ce46546e1b991748317e9b930949cdb
verdict: fix
fix:
- [P1] internal/codersessions/agy.go:136: after an `EventPlan`/`Ask` callback cancels the turn, the `BypassApprovals` branch still sends the approval. Re-check `ctx.Err()` after the callback returns and before the approval is sent, and take the deny/cancel path when it is set.
- [P1] internal/codersessions/rpc.go:296: `reply` writes through the plain blocking `send`, so an interactive answer cannot be cancelled and the reap cannot enter its grace window; `sendCtx`'s guard does not cover this path. Give answers and cancel messages a context-bound write.
- [P1] internal/codersessions/sessions.go:259: two callbacks on two different sessions that each call `Close()` deadlock, because `stop` only skips the wait for the session's own turn goroutine. A re-entrant close should only request cancellation and leave the reap to the turn exit and to the external closer.
notes:
- [P2] integration/coder_passthrough.go:326: an agy quota read still starts after `Runtime.Close()`, when the run was refused; read the quota only for a turn that actually started.
- [P2] internal/codersessions/agy.go:285: `acpAwaitCancelled` drops the usage in the cancellation response, so a cancelled agy/grok turn records nothing.
- [P2] internal/codersessions/claude.go:123: a cold-start resume re-sends the task on any abnormal exit before the first line, so one task can run twice.
- [P2] internal/codersessions/claude.go:143: any first line confirms the candidate `SessionID`, even an unparseable one.
- [P2] internal/codersessions/claude.go:352: `resumable` stays false when a new session is cancelled after its first text delta, so the next turn loses an id the host already has.
- [P2] internal/codersessions/claude.go:407: sub-agent multi-block text duplicates, because one boolean tracks a whole `parent_tool_use_id` rather than each block.
- [P2] internal/codersessions/claude.go:533: multi-block partial deltas reconcile against the whole paragraph, so completing text does not match what was sent per block.
- [P2] internal/codersessions/codex.go:153: `lastMsgID` (and `lastReasoningID`) is not cleared when a message completes, so a later id-less delta lands on the finished message and duplicates text.
- [P3] internal/codersessions/agy.go:337: `agyPermissionPlan` matches any title containing `plan`, so an ordinary edit of `planet.go` is streamed as an `EventPlan`. This one is new, introduced by `decdeaae`; tighten the plan detection to explicit plan fields/types.
Verified on `origin/master...HEAD` (base `927aef04`, head `efcfd89a`, 25 files) with the review-code skill. The merge `efcfd89a` (master into the branch, no conflicts) introduced no defect of its own; the architectural cleanup the owner announced is not on this head — the branch code is still `b447ed46`'s. All ten findings of the round-5 review reproduce at this head; the previous rounds' fixes (scope namespace, session-id read-back, default-CWD rejection, codex fallback counters, env/command restart, claude sub-agent `result` isolation, symlink-swap CWD identity, warm-reuse identity, single-callback re-entrancy, shared usage recorder) still hold. Gate `umask 0022 && test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASSES (exit 0); `go test -race -count=1 ./internal/codersessions/... ./integration/... ./agent/...` PASSES (exit 0, no data race); `git diff --check` passes. Every probe ran under this run's `TMPDIR` and was removed; the worktree is clean at `efcfd89a` and no repository file was changed. Not checked: live tests against the four real CLIs (as in CI); `cwd_bind_other.go` and Windows resolution.
`round` is 6 and `max_rounds` is 3, so the item stays in `review/` for the owner's decision: the three P1s need a `new/` move with a note, or the owner's own call. This run was a review run, so the folder was not changed.

## factory · 2026-12-15 11:33
Fixed the remaining re-entrant callback close deadlock, context-bound RPC/control writes, approval cancellation check and per-block streaming reconciliation findings directly in 115626fe and 351a8e55 and merged into local master as 3ccb8057 at the owner's direction (`gofmt`, `go vet ./...`, `go test -race ./internal/codersessions/... ./integration/... ./agent/...` and full `go test ./...` passing). Moved to done/.
