---
branch: factory/FT337-steer-inherits-context-tools-and-settlement
round: 3
---
# Steer replies inherit the active run's cached prefix, run safe tools, and settle before the main run drains them

## lyric · 2026-12-23 16:38

Today, steering a message into an active run (`internal/runtimecontrol/steer_reply.go`, `internal/runtimecontrol/steer_responder.go`, `internal/channelruntime/core/steer_reply.go`, `cmd/mistermorph/consolecmd/local_runtime_steer.go`) answers the person with a standalone, tool-less `client.Chat` call on a separate `steerReplySystemPrompt`, `Scene: "runtime.steer_reply"`, and a JSON user message holding at most 12 truncated lines of conversation. Meanwhile, the raw input string is pushed straight into `SteerQueue` (`internal/runtimecontrol/steer_queue.go`) and drained blindly by `agent.Engine` (`agent/engine_loop.go`).

This has three structural problems:

1. **Broken context and 0% prompt cache reuse.** Because the steer call swaps out `tools`, `system`, `Scene` (`derivedPromptCacheKey`), and the message array, it misses 100% of the active run's prompt cache and loses the conversation's persona, `AGENTS.md`, memories, skills, and compacted checkpoint summary.
2. **No safe tools for immediate read-only answers or dispatching a parallel work thread.** Even when the person only asks a quick read-only side question (`read_file`, `web_search`, `url_fetch`, `job_list`, `workspace_list`, `topic_search`, `topic_read`), asks to save a preference (`memory_save`), or asks Console to spin off an independent background `work_thread`, the steer responder cannot call any tools and can only defer everything to the main run's next step.
3. **Uncoordinated `SteerQueue` consumption.** The main run drains raw text from `SteerQueue` without knowing whether the steer responder is still running, what tools it already executed, or what it promised the person. If steer could start a `work_thread` or answer a side question on its own, an uncoordinated main run would duplicate the `work_thread`, re-answer a resolved side question, burn a redundant LLM round after `TypeFinal`, or race with an in-flight steer reply and drop the message with `SteerNotApplied`.

Upgrade steer across **all runtimes** — Console (ordinary topics, Solo, and work threads) and every channel runtime built on `taskruntime.Runtime` (Telegram, Slack, Lark, Mixin, LINE, AccountDM, and `pluginchannel`) — to use one shared prefix-inheriting, tool-confined steer runner and one generalized `SteerQueue` settlement barrier.

### 1. Inherit the active run's cached prefix (`taskruntime` + Console + all channels)

The prompt cache layout in `docs/arch/prompt.md` is: `tools`, `system [*]`, `checkpoint`, `history [*]`, followed by `mister_morph_meta`, `AfterHistoryNotes`, and the current user message (`*metaMessageIndex - 1` is the history cache marker; on `openai`, `openai_resp`, and `azure`, `derivedPromptCacheKey` hashes model, scene, system, and tools).

- When an active run is prepared and running through `taskruntime.Runtime.Run` (`internal/channelruntime/taskruntime/runtime.go`, called by Console in `cmd/mistermorph/consolecmd/local_runtime.go` and by every channel runtime), bind a steer runner to the active run that reuses the active run's exact cached prefix:
  - **Model & Scene:** the same resolved `route`, `model`, and `scene` as the active run (for example `console.loop` or the channel's main loop scene, not `runtime.steer_reply`) so provider cache routing and `derivedPromptCacheKey` match. Usage continues to be attributed to the active run's `TaskID` (`llmstats.WithRunID`).
  - **Tools:** the exact same initial visible `tools` schema slice that the active run sent on its first step (including `tool_search` and any sticky/initial visible tools already present on step 1 of the active run). Do not add steer-only tool schemas or remove disabled tool schemas from the request's `tools` list, as changing `tools` breaks the cached prefix at token 0.
  - **System prompt:** the exact same `PromptSpec` / `system` message as the active run (including `LightweightDecided`, persona, memories, skills, and channel/owner prompt blocks).
  - **Checkpoint & History:** the exact same `CheckpointPrompt` (if any) and `History` messages (`[]llm.Message` up to `*metaMessageIndex - 1`) that the active run started with.
  - **Console `work_thread` origin snapshot:** in Console runs where `work_thread` is registered (Solo and ordinary owner topics that are not themselves work threads), carry the active run's `originSnap` (`workThreadOriginSnapshot`) into the steer run's `work_thread` tool so a new work thread spawned from steer also inherits the topic's cached prefix when routed to the same model.
- Put all steer-specific context **after `mister_morph_meta`** via `AfterHistoryNotes`, with the steered `Input` as the current user message:
  - The active run's current `Task`, live `Progress` snapshot (`Snapshot()`), `Elapsed` duration, earlier steer exchanges during this run (`Earlier`), or the open `Question` when `Answered` is true (a typed answer to an open `ask_user` prompt).
  - Steer role instructions: reply in the user's language in concise plain text (at most a few short sentences; never bare emoji or punctuation); use allowed read-only tools, `memory_save`, or `work_thread` (when available) directly when they resolve a question or dispatch independent parallel work; never claim file edits, shell commands, or ongoing main-task work are already completed; and prefix the final reply with a machine disposition header `[MAIN_TASK:CONTINUE]` or `[MAIN_TASK:APPLY]` (stripped before `MeaningfulSteerReply` validation and user delivery).
- **Fallback:** if a steer reply is requested before the active run has bound its prepared steer runner (or in unit tests that register an `ActiveRun` on `RunControl` without `taskruntime.Runtime`), fall back cleanly to the plain `SteerReplyFunc` path so existing lightweight callers and tests keep working.

### 2. Option B tool confinement (untouched tool schemas + default-deny `PreToolUse` whitelist)

Steer runs must stay fast and side-effect-safe without mutating the request's `tools` schema:

- Enforce a **default-deny `PreToolUse` hook** (`agent.WithToolHooks`) on the steer `agent.Engine`:
  - **Allowed tools:**
    - Discovery: `tool_search`. Any tools discovered via `tool_search` during a steer run stay local to that steer run and must **not** overwrite the conversation's persisted `found_tools.json` (avoiding races with the active run's own `SaveFoundTools`).
    - Read-only local & web inspection: `read_file`, `web_search`, and `url_fetch` **only** when `method` is empty, `GET`, or `HEAD` with an empty `body` (reject `POST`, `PUT`, `PATCH`, `DELETE`, or non-empty request bodies).
    - Workspace, topic, job, contact, and profile inspection: `workspace_list`, `topic_search`, `topic_read`, `job_list` (and legacy `todo_list` alias if invoked), `contacts_list`, `list_model_profiles`.
    - Lightweight side actions: `memory_save` (when memories are writable for the run's audience) and `work_thread` (only in runs where `work_thread` is already registered and permitted).
  - **Blocked tools (everything else, default-deny):** including `bash`, `powershell`, `write_file`, `spawn`, `codemode`, `plan_create`, `ask_user`, `workspace_use`, `job_manage`, `contacts_send`, `channel_post`, channel media/reaction tools (`send_file`, `send_photo`, `send_voice`, `message_react`), and all external `mcp_*` tools. When the model calls a blocked tool, deny execution in `PreToolUse` and return a clear, non-fatal tool observation stating that mutating, interactive, or long-running tools cannot run inside the steer responder and must be left to the running main task (or handed to a separate `work_thread` when independent and available).
- **No interactive blocking:** do not attach `ask_user` question handlers or interactive elevation/approval prompts to the steer run. Any tool invocation that would require interactive approval is denied immediately without opening cards or blocking.
- **Tight execution bounds:** cap the steer engine to a small step budget (for example `MaxSteps: 4` or `5` — enough for `tool_search` -> `read_file` / `work_thread` -> final reply) and a short timeout (bounded by the responder timeout, e.g. `30s`–`45s`).

### 3. Generalized `SteerQueue` settlement barrier & structured handoff (`internal/runtimecontrol` + `agent`)

All channels (`console`, `telegram`, `slack`, `lark`, `mixin`, `line`, `accountdm`, `pluginchannel`) must share one settlement protocol between `RunControl` / `SteerQueue` / `SteerResponder` and `agent.Engine`:

- **Atomic in-flight queuing (zero race window, zero deadlock):**
  - When a human steer message is queued to be answered by `SteerResponder`, the item must enter `SteerQueue` **already marked in-flight (unsettled)** atomically under `SteerQueue`'s lock before `Drain` can observe it. If `SteerResponder.Respond` fails synchronously, errors, panics, or times out, settle the item immediately so `Drain` can never hang.
  - Fire-and-forget steers that do not go through `SteerResponder` — such as inbound Agent Link peer replies calling `trySteerConsoleRun` in `cmd/mistermorph/consolecmd/agentlink_runtime.go`, or direct `SteerQueue.Push` / `RunControl.Steer` calls without a responder — must enter `SteerQueue` **already settled** (`APPLY` disposition, raw input text) so `Drain` consumes them immediately with zero wait.
  - Typed answers to an open `ask_user` question (`SteerResult.Answered == true`, `ticket == nil`) continue to deliver the answer directly to the open question channel without entering `SteerQueue`, while `SteerResponder` writes its acknowledgement reply using the inherited prefix.
- **Settlement barrier at engine steer checkpoints:**
  - When `agent.Engine` reaches `applyQueuedSteer` (before a step's LLM call, or at `TypeFinal` / `TypeFinalAnswer` before finishing) or `applyFinalQueuedSteer`, draining the steer source waits for any already-queued in-flight steer items to settle, bounded by the steer responder timeout and aborting immediately if the main run's `ctx` is canceled (`/stop` or task deadline).
  - Because `TypeFinal` waits briefly for an already-accepted in-flight steer to settle instead of closing the queue while `SteerResponder` is mid-reply, an accepted steer message is no longer spuriously dropped with `SteerNotApplied` just because the main run reached `TypeFinal` while the steer reply was being written. (`SteerNotQueued` when a run is already stopping/finishing before acceptance, and `SteerStopped` when the user stops the run while waiting, remain explicit.)
- **Structured settlement record & `[MAIN_TASK:CONTINUE]` vs `[MAIN_TASK:APPLY]` disposition:**
  - When a steer run finishes, settle its queue item with:
    1. `Input`: the user's message;
    2. `Tools`: concise summaries of allowed tools actually executed by steer (tool name and brief outcome, such as `work_thread` topic ID/title started, `memory_save`, `read_file`), plus whether any blocked tool was attempted;
    3. `Reply`: the cleaned reply text delivered to the user (with the `[MAIN_TASK:...]` tag stripped);
    4. `Disposition`: `CONTINUE` (steer fully answered or dispatched the request; no change to the running main task is needed) or `APPLY` (the running main task must act on or adjust for this message).
  - **Safe fallback to `APPLY`:** default to `APPLY` whenever the reply omits the tag, when steer reply generation fails or times out, or **whenever the steer run attempted any blocked tool** (attempting a blocked tool signals work that steer could not complete itself).
  - **Mid-run checkpoint (`step < MaxSteps` before the next main LLM call):** inject every drained settled item into `st.messages` with the user's input, any tools steer executed, and the reply steer already sent:
    - For `CONTINUE`: mark the note as already handled by the sidecar steer responder, included for conversational continuity only, and instruct the main run **not** to repeat actions steer already completed (such as spawning a duplicate `work_thread` or re-answering a resolved side question).
    - For `APPLY`: instruct the main run to apply the user's message to the current turn consistent with what steer already inspected and promised the user, without repeating side actions steer already completed.
  - **`TypeFinal` / `TypeFinalAnswer` checkpoint (after the main run already produced a final answer):**
    - Wait for any in-flight queued items to settle first.
    - If **every** drained item settled as `CONTINUE`, mark their tickets applied (emitting `EventKindSteerApplied` / recording step so no `SteerNotApplied` follow-up fires) and **return the main run's already-finished `Final` output immediately** without appending another turn or burning an extra LLM round.
    - If **any** drained item settled as `APPLY`, append `result.Text` and the enriched steer message(s) and `continue` into the next step as today.

### Acceptance criteria

- A request-structure test verifies that for an active run and a steer run during it (covering both Console and channel `taskruntime` runs), the first steer request's `tools`, `system` message, every message up to the active run's history cache marker (`*metaMessageIndex - 1`), and `Scene` / derived prompt cache key are byte-identical.
- `PreToolUse` confinement tests verify:
  - Allowed tools (`tool_search`, `read_file`, `url_fetch` with `GET`/`HEAD`, `web_search`, `workspace_list`, `topic_search`, `topic_read`, `job_list`, `contacts_list`, `list_model_profiles`, `memory_save`, and Console `work_thread`) execute cleanly during steer.
  - `url_fetch` with `POST`/`PUT`/`PATCH`/`DELETE` or a request body, `bash`, `powershell`, `write_file`, `spawn`, `codemode`, `plan_create`, `ask_user`, `workspace_use`, `job_manage`, `contacts_send`, `channel_post`, channel media/reaction tools, and `mcp_*` tools are blocked with a non-fatal observation and force disposition `APPLY`.
  - `tool_search` inside steer does not overwrite the conversation's `found_tools.json`.
  - In Console (Solo and ordinary owner topics), `work_thread` called from steer starts the background thread with `originSnap` prefix inheritance and does not cause the main run to spawn a duplicate thread.
- Settlement barrier and disposition tests verify:
  - When the main run hits a step checkpoint while steer is mid-flight (for example executing `read_file` or `work_thread`), the main run waits for settlement and receives the enriched steer note including steer's executed tools and delivered reply.
  - When the main run hits `TypeFinal` while a `CONTINUE` steer is in flight, it waits for settlement, marks the ticket applied (no `SteerNotApplied` follow-up), and finishes immediately without an extra main-run LLM call.
  - When the main run hits `TypeFinal` while an `APPLY` steer (or failed/untagged/blocked-tool steer) is in flight, it waits for settlement and continues into the next main-run step with the enriched steer note.
  - Canceling/stopping the main run (`/stop`) unblocks the settlement wait immediately and resolves unapplied tickets as `SteerStopped`.
  - Fire-and-forget steers without `SteerResponder` (such as Agent Link replies via `trySteerConsoleRun` or direct `SteerQueue.Push`) settle immediately and never block `Drain`.
  - User-visible replies, Console steer task outputs, and `steerLog` never contain raw `[MAIN_TASK:CONTINUE]` or `[MAIN_TASK:APPLY]` tags.
- All existing Console and channel steer tests are updated and pass, and documentation (`docs/chat.md`, `docs/console.md`, `docs/arch/prompt.md`) is updated in English to describe context-inherited, tool-confined steer replies and settlement handoff.

### Say in the plan

- Where the active run's prepared prefix and steer runner are stored/bound across `taskruntime.Runtime` and `runtimecontrol.RunControl` / `ActiveRun`, and how cleanup/generation lifecycle works when the main run finishes while a watcher or late callback exists.
- The exact state machine of a `SteerQueue` item (`settled` immediately vs `in-flight` awaiting `SteerResponder`) that guarantees zero race between queuing and `Drain` and zero deadlock when no responder runs.
- How Console and channel `SteerResponder` wire into the shared steer runner so channel runtimes (`telegram`, `slack`, `lark`, `mixin`, `line`, `accountdm`, `pluginchannel`) and Console do not duplicate prompt or whitelist logic.

### Boundaries

- Do not change direct child steering (`SteerChild` / `ChildSteering` for messaging a running `spawn` subagent directly).
- Do not change provider-layer cache marker placement rules.
- No new config keys unless strictly necessary (reuse existing responder timeout / step bounds with sensible defaults).

## factory · plan · 2026-12-23 17:26
**Behaviour:** Steer during an active run reuses that run's exact cached prefix (model/scene, tools schema, system, checkpoint, history to the cache marker), puts steer context after mister_morph_meta via AfterHistoryNotes with the steered input as current message, runs a second agent.Engine on that prefix with default-deny PreToolUse confinement (allowed read-only/discovery/memory_save/work_thread tools; url_fetch GET/HEAD only; everything else blocked non-fatally), 5 steps / 45s, no interactive approvals. Reply is prefixed [MAIN_TASK:CONTINUE] or [MAIN_TASK:APPLY], stripped before delivery/validation; missing tag, failure, timeout or any blocked-tool attempt force APPLY. Console work_thread from steer carries originSnap. Falls back to plain SteerReplyFunc when no runner is bound (Resume, direct coder, morph chat, subtasks, unit tests).
**Design:** Engine hands out RunPrefix via RunOptions.OnPrefix once first request is laid out (model, scene, session, messages to mister_morph_meta, exact tool schemas). taskruntime.Runtime.Run creates one steerRunner per run (internal/channelruntime/taskruntime/steer_runner.go) storing the prefix and binding itself to the run's runtimecontrol.SteerQueue (same queue ActiveRun exposes via RunControl). Steer engine built lazily as second agent.New on same client/registry/spec, confinement hook first, run via Engine.RunSidecar with Prefix and NoApprovals so usage lands on task run id and no task processes are swept. Cleanup: Run return closes runner (unbind, cancel in-flight steer runs, wait) before client cleanup; generation counter guards late unbind; late calls get ErrSteerRunnerClosed and fall back. SteerQueue state machine: settled-at-push (Push/PushTicket/RunControl.Steer, agent-link fire-and-forget) vs in-flight (PushInFlight/SteerForReply); each in-flight item settles exactly once via Settle/SettleAsIs/Abandon, deadline (62s at push, responder timeout+2s at reply start), or queue close/stop; typed ask_user answers bypass queue. Engine checkpoints use DrainSettled: step waits for items queued at checkpoint start, final waits for all in-flight, ctx cancel aborts; if all CONTINUE at final, tickets marked applied and Final returned with no extra LLM round, any APPLY continues with enriched note (input + tools executed + reply delivered). One SteerResponder serves Console and all channels: they call SteerForReply and the responder asks the queue for its bound runner, so no prompt/whitelist duplication.
**Scope:** runtimecontrol steer queue/responder/run, agent prefix/sidecar + steer waits, taskruntime runner, Console and channel callers switched to SteerForReply, ownertools work_thread steered-text folder, docs chat/console/arch-prompt. Out: SteerChild child steering, provider cache-marker placement, new config keys, Resume/coder/chat/subtask steer runs.
**Decisions:** CONTINUE reply still delivered when ticket dropped-not-stopped with no follow-up; url_fetch download_path also blocked; guard approvals refused in steer runs; work_thread from steer accepts folder named in steered message (ownertools.WithSteeredText) else refused; steer events not in task trace (Solo chips do not show steer-started threads); small window between final drain and queue close reports late input as not applied.
**Checking:** request-structure tests (tools/system/history-to-marker/scene byte-identical, wire prompt_cache_key in Console test); PreToolUse confinement tests incl found_tools.json not overwritten and work_thread originSnap/no-duplicate; settlement tests (mid-step wait, TypeFinal CONTINUE no extra LLM + no SteerNotApplied, APPLY/failure/untagged/blocked continues, /stop unblocks as SteerStopped, fire-and-forget never blocks, no raw [MAIN_TASK:] tags in replies/outputs/steerLog); full gate gofmt+vet+go test ./...

## factory · 2026-12-23 17:26
Built in 3 commits on factory/FT337-steer-inherits-context-tools-and-settlement (65fed4f8d feat(agent), 6ac3fbd51 feat(runtimecontrol), fb22a6fae docs; head 6ac3fbd51): prefix-inheriting steer runner bound per taskruntime run, default-deny confinement (5 steps, 45s, no new config), generalized SteerQueue settlement barrier with CONTINUE/APPLY handoff, Console + all channel runtimes wired through one SteerResponder, docs updated in docs/chat.md, docs/console.md, docs/arch/prompt.md. Decisions as in plan above. Installs: none. Tests: full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed on final tree (178 packages ok, per coder; manager re-verified gofmt, vet on touched packages, and go test for runtimecontrol/agent/taskruntime). Not checked: live provider cache hits (request structure asserted only), Console UI not looked at (web/console-nsh untouched), per-channel end-to-end beyond shared taskruntime tests. Race runs on runtimecontrol/agent and steer tests passed before last small edits and were not repeated.

## factory · review · 2026-12-23 17:30
head: 6ac3fbd51a9044015eb03c75d75a80da0384be4c
verdict: fix
fix:
- [P1] internal/channelruntime/taskruntime/runtime.go:947: 插件的 PreToolUse 在 steer 白名单检查之后执行，可通过 updatedInput 将已获准的 url_fetch GET 改成 POST 或加 download_path，agent/engine_loop.go:521 接受改写后不重查；实际执行的最终参数必须满足 steer 限制，违规拒绝并强制 APPLY。
- [P1] internal/channelruntime/taskruntime/steer_runner.go:76: 白名单允许 HEAD 与显式空 body，但真实工具 tools/builtin/url_fetch.go:195 不支持 HEAD、第 246 行拒绝带空 body 的 GET，验收要求的请求实际执行不了；现有测试用 steerStubTool 掩盖了差异，修复须让真实工具路径可用并用真实工具或等价路径测试。
- [P1] agent/engine.go:584: OnPrefix 在首轮上下文压缩之前保存历史，长对话触发压缩（agent/context_compaction_engine.go:62）后主请求用新 checkpoint 与缩短历史、steer 仍用压缩前内容且禁用自身压缩，前缀不一致甚至可能超窗；应以主任务实际发送的首轮请求为准。
- [P1] internal/runtimecontrol/steer_responder.go:312: 在第 199 行实际投递回复之前就结算 CONTINUE，Telegram 发布或 Console 写入失败时主任务仍把输入标为已答并直接返回原 Final、用户收不到答案；须确认投递成功后才算已处理，投递失败保留工具记录并回退 APPLY。
notes:
- [P2] internal/runtimecontrol/steer_responder.go:194: 停止导致真实 runner 返回取消错误时回复状态为 SteerReplyFailed、不进停止提示分支，用户可能收到“将在下一步处理”的错误提示；停止测试用的是取消后仍返回成功的模拟 runner。
- [P2] internal/channelruntime/taskruntime/steer_runner.go:325: 生成允许工具列表时明确跳过 list_model_profiles，角色提示没列出这个已获准工具；confinement 测试也未覆盖它。
- [P2] cmd/mistermorph/consolecmd/steer_inherits_test.go:79: 线程继承测试是普通命名话题，未直接覆盖 Solo 话题；新增测试也未直接验证真实 guard 审批拒绝与旧 generation 延迟解绑。

## factory · 2026-12-23 18:11
Fix round 2 built in 3 commits on factory/FT337-steer-inherits-context-tools-and-settlement (2bbceacee fix(url_fetch), 0f91bb200 fix(agent), f86e06d00 fix(runtimecontrol); head f86e06d00): (1) steer PreToolUse confinement now re-validates the final tool+input after every plugin hook's updatedInput (ToolHooks.Confine), violation refused and forces APPLY; tested with a real plugin rewriting GET to POST/DELETE/body/download_path. (2) Real url_fetch tool now runs HEAD and treats null/"" body on GET/HEAD/DELETE as no body (download_path refused with HEAD; auth profiles still reject HEAD); whitelist tightened to absent/null/"" body, no download_path; tests use the real tool against httptest. (3) OnPrefix now fires at the actual first sent request after compaction (and again on context-length re-send), so steer inherits the post-compaction checkpoint/history the main run really sent. (4) SteerResponder settles CONTINUE only after successful delivery; delivery failure settles APPLY retaining the tool record, main run answers itself. P2 notes also fixed: stopped/cancelled steer gets the stopped notice not a misleading next-step reply; list_model_profiles in the allowed role note + test; Console work_thread steer test now covers Solo plus ordinary topics. No new plan/replan: design held, findings were isolated slips. Installs: none. Tests: full gate test -z "$(gofmt -l .)" && go vet ./... && go test ./... passed on final tree (178 packages ok, coder); race on agent/runtimecontrol/taskruntime/tools/builtin/ownertools and consolecmd Steer|Solo passed (coder). Manager re-verified gofmt, vet on touched packages, and targeted go test (agent, runtimecontrol, taskruntime, tools/builtin, consolecmd Steer|Prefix|UrlFetch|Compaction|PreToolUse|Solo) passed; never paths untouched. Not checked: live provider cache hits (request structure only), real Telegram/Console delivery failure (simulated), per-channel end-to-end beyond shared taskruntime tests, Console UI not looked at (web/console-nsh untouched). Written outside worktree/$TMPDIR: ~/.claude/projects memory note (coder), and a ~/.morph shared-memory file timestamped in the coder's early ad-hoc test window (unconfirmed owner).

## factory · review · 2026-12-23 18:15
head: f86e06d00bd88edcdf24725bee9bc9c78a7fe140
verdict: pass
notes:
- [P2] internal/channelruntime/taskruntime/steer_runner.go:69: explicit method: null passes the steer whitelist but the real tool rejects it at tools/builtin/url_fetch.go:185-189; whitelist and real tool should treat empty method consistently.
- [P3] docs/console.md:142: says steer inherits memories, but internal/channelruntime/taskruntime/runtime.go:938-940 registers MemoriesRunContext only on the main engine; the docs should distinguish memory rules in the system prompt from dynamically injected saved memories.

## lyric · 2026-12-23 18:58

Please add two follow-up improvements on this branch before shipping (neither touches the cached prefix before `mister_morph_meta`):

1. **Carry the active run's post-meta `AfterHistoryNotes` and `MemoriesRunContext` into the steer run.**
   - In `internal/channelruntime/taskruntime/runtime.go` and `internal/channelruntime/taskruntime/steer_runner.go`, pass the active run's `RunRequest.AfterHistoryNotes` (cloned) ahead of `runtimecontrol.SteerRunNotes(req, s.has)` in the steer run's `AfterHistoryNotes`. In Console (`cmd/mistermorph/consolecmd/local_runtime.go`), `AfterHistoryNotes` carries the topic's attached workspace (`workspace.PromptBlock`), artifact preview, task file references, Solo block (`soloPromptBlock`), and avatar role block (`topicRolePromptBlock`); without them, a steer run in a workspace-attached topic or Solo does not see the topic's attached workspace path (which `work_thread` requires) or role instructions unless it calls `workspace_list` first.
   - Register `agent.WithRunContext(MemoriesRunContext(memoryStore, memoryAudience, steerLogger))` on `steerOpts` when `memoryStore != nil` (and `JobReferencesRunContext(jobReferences)` when non-nil; do **not** attach `memoryReminderHook`), so the steer run also receives the `[[ Saved Memories ]]` block after `mister_morph_meta`. In `agent/engine.go`, when `opts.Prefix != nil` clears `opts.History`, pass the trailing history slice from `opts.Prefix.Messages` (after `fixedMessageCount`, skipping the checkpoint summary if `hasCheckpoint`) into `RunInput.History` for `e.runContext`, so `memoryQuery` still ranks relevant memories using the steered message together with the recent turns.
   - Keep a test verifying that the cached prefix up to `*metaMessageIndex - 1` remains byte-identical while the steer request after `mister_morph_meta` contains the active run's `AfterHistoryNotes` (e.g. attached workspace block) and `[[ Saved Memories ]]`.

2. **Allow read-only memory and journal lookup tools in `steerAllowedTools`.**
   - `steerAllowedTools` in `internal/channelruntime/taskruntime/steer_runner.go` currently allows `memory_save` (`memorytools.SaveName`) while blocking the read-only lookup tools registered by `AttachMemories`: `memory_search` (`memorytools.SearchName`), `journal_search` (`memorytools.JournalSearchName`), and `journal_read` (`memorytools.JournalReadName`), keeping `memory_forget` blocked.
   - Add `memory_search`, `journal_search`, and `journal_read` to `steerAllowedTools` and to `steerRunToolsOf` (`SteerRunTools.Allowed` when registered), and cover them (plus `memory_forget` remaining blocked) in the steer confinement and role-note tests.

## factory · 2026-12-23 19:19
Fix round 3 built in 3 commits on factory/FT337-steer-inherits-context-tools-and-settlement (54ed4065d fix(url_fetch), 57601f56f feat(agent), 3bd5d46cb feat(taskruntime); head 3bd5d46cb), pushed. Recovery: the 19:00 build run had stopped with this work uncommitted (its gate had passed at 19:07); this run reused the same worktree, reviewed the diff, and committed it. (1) Steer runs now carry a clone of the active run's AfterHistoryNotes ahead of SteerRunNotes, register MemoriesRunContext and JobReferencesRunContext (not memoryReminderHook) on steerOpts, and find context notes with the prefix's trailing history (after the fixed messages, skipping the checkpoint summary) in agent/engine.go, so saved memories rank with the steered message plus recent turns; prefix before mister_morph_meta unchanged and test-asserted byte-identical, while the steer tail carries the task's notes, job references and [[ Saved Memories ]]. (2) memory_search, journal_search and journal_read allowed in steer (role note included, real tools tested), memory_forget stays refused. Also fixed the 18:15 review notes: real url_fetch now takes an explicit method:null as GET like the whitelist, and docs/console.md wording now distinguishes system-prompt memory rules from injected saved memories (docs/chat.md, docs/arch/prompt.md updated too). No new plan/replan: design held. Installs: none. Tests: full gate test -z "$(gofmt -l .)" && go vet ./... && go test ./... passed (178 packages ok, coder); race on agent/taskruntime/runtimecontrol/tools/builtin passed (coder); manager re-verified gofmt, vet and go test on agent, taskruntime, runtimecontrol, tools/builtin in a throwaway HOME. never paths untouched. Not checked: live provider cache hits (request structure only), Console's real AfterHistoryNotes blocks end to end (stand-in notes via shared taskruntime), Console UI not looked at (web/console-nsh untouched). Written outside worktree/$TMPDIR: a ~/.claude/projects memory note (coder, round notes).

## factory · review · 2026-12-23 19:25
head: 3bd5d46cbed84565ebd8b40341082bd5d4b7c55f
verdict: pass
notes:
- [P3] docs/chat.md:77: “Same context, no cache miss” promises an actual cache hit; the code and tests guarantee an identical request prefix, while a hit still depends on the provider. Align with docs/arch/prompt.md:145, which states local tests verify byte-identical prefixes, not live provider cache hits.

## factory · 2026-12-23 21:25
Shipped: merged into master as 46dbc9361c552234d9ac040b5415c386b1164bd9, tagged v0.3.212 and pushed (master and tag verified on origin). No linked issue/PR to close. Branch left on origin (ship has no clean action).
