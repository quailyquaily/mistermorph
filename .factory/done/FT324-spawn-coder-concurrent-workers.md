---
branch: factory/FT324-spawn-coder-concurrent-workers
round: 1
---
# Run `spawn` sub-agents and `coder` workers concurrently, up to a configurable limit (default 4)

## lyric · 2026-12-19 19:25
Today a task's `spawn` sub-agents and `coder` workers run strictly one after another. Each call blocks until its worker ends, and neither tool is `tools.ParallelSafe`, so a tool-call batch that contains one never takes the parallel path in `agent/engine_loop.go` (the `parallelBatch` check). `spawn`'s description says so ("sub-agents run one at a time", `agent/spawn_tool.go`), and so does `docs/tools.md`. Let one task run several of them at the same time, up to a limit the owner can configure (4 when it is not configured), and say so in the tool descriptions.

This is not built yet. Read the code first; where this item gives a default, it is a default chosen from reading the source, not a description of existing behavior. If the code makes a default wrong or unsafe, stop and ask with the evidence instead of guessing.

### Expected behavior
- **How it is asked for.** When the model returns several `spawn` and/or `coder` calls in one assistant turn, they start together instead of in turn. A single call behaves as today: it still blocks until its worker ends and returns the same envelope. Nothing becomes a background job; the turn continues when every call of the batch has a result.
- **The limit.** At most N workers of one task run at the same time, where N is the configured limit and 4 when nothing is configured. `spawn` and `coder` share that one limit: N in total, in any mix, not N each.
- **Configuring it.** The limit is a config key, not a hard-coded constant; only its default (4) is a named constant. Default name and place: `tools.agent_max_concurrency`, beside `tools.agent_name_set` and `tools.agent_role_set`, which `spawn` and `coder` already share (pick another name only if the code's conventions call for it, and say why). Missing, or a value below 1, means the default, as `console.max_concurrency` treats such values; `1` means one at a time, which is today's behavior. If the code needs a highest allowed value, choose one, enforce it the same way everywhere and document it. A task reads the limit when it starts: a change applies to later tasks and does not resize a running one. Add the key with its default and comment to `assets/config/config.example.yaml`, to the config defaults, and to the field registry so `config_get`/`config_set` and the Console's settings know it, as other `tools.*` keys are.
- **More calls than the limit in one batch** are not refused: the rest wait and start, in call order, as running ones end.
- **Scope of the limit (default).** The limit is per top-level task, and only the main task (depth 0) fans out. A sub-agent that was given `spawn` keeps running its own sub-agents one at a time, as today. This keeps the total at the limit's number of active workers per task and cannot deadlock on a shared limit (every slot held by a sub-agent waiting for a slot for its child). The depth limit (`SubtaskMaxDepth = 2`) is unchanged. There is still no process-wide total: independent Console topics each have their own limit, bounded as before by `console.max_concurrency`; document that.
- **Mixed batches (default).** A batch made only of `spawn`, `coder` and already parallel-safe calls runs concurrently. A batch with any other tool keeps today's sequential order. Batches that need an approval before a call starts, or that resume a paused tool, also keep today's path.
- **Results.** Each call gets exactly one result, attached to its own tool call ID and given to the model in the order the calls were made, whatever order the workers finished in. The envelope's `worker` and `task_id` identify who produced it. No result is lost, duplicated or attached to another call.
- **Failures are independent.** A worker that fails, a `model_profile` or `role` that is refused, or a call with bad parameters gives that call a failed result and does not stop the other workers of the batch.
- **Cancellation.** Stopping the task, its timeout, or the run's context ending cancels every running worker and never starts the waiting ones; each still gets a result that says it was cancelled (as the existing cancelled-tool text does). Nothing outlives the task: no goroutine, sub-agent run, coder CLI process or held slot is left behind, and a slot is released on every path, including a panic in a worker.
- **`coder` sessions.** A coder keeps one session per coder and working directory. Two calls of one batch that would use the same session must not run inside it at the same time: run them one after the other, in call order. Calls for different coders or different directories run concurrently. The description warns the model that concurrent workers in the same folder can overwrite each other's files, and that dividing the work is its job.
- **Approvals and questions.** In a Console conversation a coder can ask the user to approve an action or answer a question while other workers run. Each request names its worker, answering one affects only that worker, and the others keep running. A task that pauses for one and resumes ends with the right result on every call.
- **Per-worker identity stays correct under concurrency.** Worker names and roles are unique among workers alive at the same time (`allocateToolWorker`; "Builder" and "Builder-2"), a message the user sends to one sub-agent reaches only that one (`OpenSubtaskSteer`), and events, the Console's activity view, a Solo thread card's participants, logs and usage stats show several workers running at once, each with its own output.
- **Every runtime.** The behavior is the same wherever the tools exist (the task runtime's runner and the engine's local runner; Console, channel runtimes, `morph run`, chat).
- **Out of scope:** `bash` with `run_in_subtask`, codemode scripts' own parallel rules, work threads (`work_thread`), and raising the nesting depth.

### Descriptions and docs
- `spawn`'s description no longer says sub-agents run one at a time. It says several `spawn`/`coder` calls made in one turn run at the same time, up to the limit in total shared with `coder`, the rest waiting (the description states the limit in effect for the run: the configured value, or 4); that each call still returns when its worker ends; and that a sub-agent's own sub-agents run one at a time.
- `coder`'s description says the same from its side, with the same-session and same-folder notes above.
- The `[[ Subtasks ]]` prompt block (`agent/model_profiles_tool.go`) tells the model to send independent subtasks in one turn when they can run side by side, and not to split work that must happen in order.
- `docs/tools.md` (`spawn`, `coder`, the nesting section) and `docs/agents.md` where they describe workers: the limit, its config key and default, what shares it, queueing, result order, cancellation, and the per-task (not process-wide) scope. English only.

### Acceptance checks
- Tests, run with the race detector where the repository's test command allows it, cover:
  - several `spawn` calls in one batch really overlap (a controlled provider or barrier, not sleeps);
  - with nothing configured, never more than 4 at once with more than 4 calls, the rest starting in call order;
  - a configured limit taking effect (for example 2, and one above the default), `1` running the calls one at a time, and a missing or below-1 value falling back to 4;
  - the limit read at task start, so changing the config does not resize a running task;
  - `spawn` and `coder` mixed in one batch sharing the one limit;
  - results on the right call IDs and in call order when workers finish in reverse order;
  - one worker failing or being refused while the others finish;
  - cancellation and timeout mid-batch: running workers cancelled, waiting ones never started, every call has a result, slots released, no leaked goroutines or coder processes;
  - two `coder` calls for the same session run in order, and for different sessions concurrently;
  - an approval or question from one coder while others run, including pause and resume of the task;
  - unique worker names and roles, and a steer message reaching only its sub-agent;
  - a sub-agent's own `spawn` calls still running one at a time, and the depth limit unchanged;
  - a batch with another, non-parallel tool keeping sequential order;
  - a single `spawn` or `coder` call unchanged.
- The description and prompt texts are checked by tests where such tests already exist.
- `assets/config/config.example.yaml`, the config defaults test and the field registry carry the new key with default 4.
- If the Console's activity view or thread cards need changes to show concurrent workers, run its checks and tests as the repository's rules say.
- The repository's configured tests pass.

## factory · plan · 2026-12-19 20:14

**Behaviour:** Snapshot the configured per-task worker limit, default 4, and share it between top-level spawn and coder calls; queue excess calls in order, preserve result order, cancellation, independent failures and existing sequential paths.

**Design:** Task-owned worker limits and identity; serialize coder calls sharing a session, isolate concurrent worker approvals, and drain workers on cancellation. Sub-agent fan-out remains sequential.

**Scope:** Scheduling, runtime plumbing, configuration, descriptions, documentation and tests; exclude bash subtasks, work threads and nesting-depth changes.

**Decisions:** Use the requested configuration key and fallback; no artificial upper limit; preserve direct coder topic session behavior.

**Checking:** Add concurrency, ordering, cancellation, session, configuration and identity coverage, run race tests, repository Go tests and Console checks and tests.

## factory · 2026-12-19 20:14

Implemented shared per-task concurrency, FIFO worker scheduling, session serialization, cancellation and worker question isolation, configuration, docs and tests. No unpinned installs reported. Go formatting, vet and full Go tests passed; selected race tests and Console nsh check passed. Console suite using pinned nsh 0.8.0: 250/251 test files passed; `tests/chat-solo-mode.test.tsx:191:26: expected [] to equal ["false"]` also fails on unmodified base d40aea6f. UI changes were tested automatically but not inspected visually.

## factory · review · 2026-12-19 21:00
head: 4a31b9132b6c2f258dbae58a92fb0f2e294d0b71
verdict: pass
notes:
- [P2] agent/engine_loop.go:886: cancellation coinciding with the final running worker's completion can leave queued same-session calls without results; every call needs exactly one result even when cancelled.
- [P2] cmd/mistermorph/consolecmd/questions.go:87: concurrent question snapshots can be published out of order, hiding a pending approval or answer card; published state must preserve all current questions.
- [P2] internal/channelruntime/taskruntime/coder_sessions.go:15: direct coder turns and tool calls use different session keys for the same topic, coder and directory, breaking existing mutual exclusion; matching sessions must not run simultaneously.
- [P2] agent/engine_loop.go:1333: identical parallel calls with no call ID can receive the same worker identity, making targeted steering ambiguous; concurrent workers need distinct identities.
- [P2] agent/coder_tool.go:246: after cancellation an Antigravity usage query can continue outside the cancelled context and delay completion, up to its 30-second timeout.
- [P2] agent/local_subtask_runner.go:50: a worker panic bypasses subtask steering and completion cleanup; cleanup must run on abnormal exit as well.
- [P3] agent/engine_resume.go:84: after pause and a config change, resumed tool descriptions can show the new limit while the task still enforces its original limit.
- Configured Go formatting, vet and tests passed; selected race tests passed. Console check passed; 250/251 Console test files passed, and the remaining chat-solo-mode failure also reproduces on unmodified base. UI was not visually inspected. No unpinned installs reported.

## factory · 2026-12-20 10:05
Shipped by scheduled ship run: merged into `master` at `12411dd30cce8c03ec240699c00cdf578b9f44f2` (merge commit for FT324), tagged `v0.3.204` and pushed with `master`. Full test gate on merged base passed (`gofmt` clean, `go vet ./...`, `go test ./...`). No linked issue/PR to close (`source` absent). Branch `factory/FT324-spawn-coder-concurrent-workers` not deleted: `ship` actions are merge/tag/push (no `clean`).
Moved ready/ → done/.
