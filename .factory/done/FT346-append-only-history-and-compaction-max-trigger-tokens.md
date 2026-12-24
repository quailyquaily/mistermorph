---
branch: factory/FT346-append-only-history-and-compaction-max-trigger-tokens
round: 2
---
# Switch all runtimes to append-only main-loop history and add context_compaction.max_trigger_tokens

## lyric · 2026-12-24 16:32

Today, every MisterMorph runtime already wires `PrepareContextHistory`, per-item `RenderHistoryMessages`, and `agent.Engine` auto-compaction (`agent/context_compaction_engine.go`). However, almost every runtime still truncates conversation history with a small pre-compaction **slide-by-1** window before `PrepareContextHistory` runs:

- **Console** (Solo, ordinary topics, work threads — `cmd/mistermorph/consolecmd/local_runtime_history.go`): `consoleHistoryRestoreTaskLimit = 6` tasks;
- **Telegram / Slack / Lark / LINE** (`internal/channelruntime/{telegram,slack,lark,line}/`): `trimChatHistoryItems` of `8` items (default) or `16` items (talkative);
- **Mixin** (`internal/channelruntime/mixin/`): `trimMixinHistory`;
- **AccountDM** (WeChat / WhatsApp — `internal/channelruntime/accountdm/`): `historyLimit = 8` items;
- **PluginChannel** (Discord / X / embedded JS channels — `internal/channelruntime/pluginchannel/`): `historyLimit = 12` items;
- **AgentLink** (`internal/channelruntime/agentlink/`): `historyLimit = 8` items;
- **CLI `morph chat` local topics** (`cmd/mistermorph/chatcmd/local_topics.go`): `BuildTaskHistory(..., 200)` (slides by 1 after 200 tasks).

This slide-by-1 truncation causes three severe problems across all runtimes:

1. **100% history KV-cache invalidation on every turn once the small cap is reached:** From turn 5–7 onward, dropping 1 item from the front shifts `Messages[1]` on every single turn, busting the entire conversation-history KV cache on every turn and retaining cache hits only on `Tools + System`.
2. **Premature context loss & unintended checkpoint deletion:** Conversations lose earlier turns at ~10K–15K tokens (far below the compaction threshold), and within 4–6 turns after a compaction, the `checkpoint.CoveredThrough` boundary slides out of the small window, causing `checkpointOutlived` (`internal/contextcheckpoint/history.go`) to delete the valid checkpoint summary.
3. **Unbounded growth on 1M-window models once history is append-only:** With 400K–1M context-window models (e.g. `muse-ember-1.1`, `gpt-6.2-sol`, Claude 1M, Gemini 1M), pure `trigger_ratio: 0.80` waits until ~800,000 tokens before compacting, crossing 200K tiered-pricing cliffs and degrading latency/attention in long-lived chats like Solo or IM DMs.

Adopt the standard append-only + sawtooth-compaction methodology (as used in Claude Code / Codex CLI / OpenCode) across **all** MisterMorph runtimes, and add `context_compaction.max_trigger_tokens`.

---

### 1. Add `context_compaction.max_trigger_tokens` (sawtooth cap for large-window models)

Add an integer config option `context_compaction.max_trigger_tokens` (default `180000`; `0` means unlimited / no token cap, using `trigger_ratio` alone):

- **Effective trigger formula (`agent/context_compaction_config.go`):**
  - Compute `ratioTrigger = int(float64(inputLimit) * resolved.TriggerRatio)` as today.
  - When `resolved.MaxTriggerTokens > 0 && resolved.MaxTriggerTokens < ratioTrigger`, cap `trigger = resolved.MaxTriggerTokens` (still clamped `>= 1` and `<= inputLimit`).
  - `ContextCompactionTriggerTokens(contextWindowTokens, model, config)` must return this capped trigger so Console's Context Inspector (`CompactionTriggerTokens`) reports the true threshold.
  - Validation: `MaxTriggerTokens < 0` is invalid.
- **Sawtooth release target (`contextCompactionReleaseTarget` in `agent/context_compaction_engine.go`):**
  - Today `desiredInput = int(float64(decision.InputLimit) * contextCompactionTargetRatio)` (`0.60 * InputLimit`). On a 1M-window model (`InputLimit ~ 968K`) with `trigger = 180000`, `0.60 * InputLimit = 580K > 180K`, which would yield `target <= 0` and compact only 1 block per turn!
  - Fix `desiredInput` so it scales with the **effective** cap: `effectiveLimit := min(decision.InputLimit, int(float64(trigger)/resolved.TriggerRatio))` and `desiredInput = int(float64(effectiveLimit) * contextCompactionTargetRatio)` (e.g. at `trigger = 180000` and `trigger_ratio = 0.80`, `desiredInput = 135000`, folding ~45K+ tokens plus `checkpointRetainedEstimate` in one sawtooth drop).
- **Cross-turn Step 0 compaction check (`contextCompactionDecision` in `agent/context_compaction_engine.go`):**
  - Today, on Step 0 of a new turn (`!st.hasLastMainInputTokens`), `contextCompactionDecision` only triggers when `decision.EstimatedInput > decision.InputLimit` (100% of physical window) rather than `>= trigger`. Consequently, multi-turn chats made of 1-step turns never compacted at `trigger` (`80%` or `max_trigger_tokens`).
  - Fix Step 0 so `decision.EstimatedInput >= trigger` triggers compaction before the first main request of the turn (using reason `"estimated_input_over_limit"` when `> decision.InputLimit` and `"input_threshold"` otherwise).
  - In Console (`cmd/mistermorph/consolecmd/local_runtime.go` / `solo.go`), if the calling turn auto-compacted on Step 0 before invoking `work_thread`, ensure `startSoloThreadWithOrigin` refreshes `originSnap` against the origin store's latest checkpoint (`FilterMessageHistory` through the updated `CoveredThrough`) so a newly spawned work thread inherits the post-compaction checkpoint + filtered prefix that the parent turn actually sent.
- **Config, defaults, catalog, and Console Settings UI wiring:**
  - `internal/configdefaults/defaults.go`: `v.SetDefault("context_compaction.max_trigger_tokens", 180000)`.
  - `assets/config/config.example.yaml`: document `max_trigger_tokens: 180000` under `context_compaction:` (`0` disables the token cap and uses `trigger_ratio` alone).
  - `internal/configsettings/fields.go`: register `{Path: "context_compaction.max_trigger_tokens", Kind: KindInt, ApplyMode: ApplyNextGeneration, Min: &zero}`.
  - `internal/configtools/catalog.go`: document `context_compaction.max_trigger_tokens`.
  - Wire `max_trigger_tokens` into every `ContextCompactionConfig` construction site (`cmd/mistermorph/consolecmd/local_runtime.go`, `cmd/mistermorph/chatcmd/session.go`, `cmd/mistermorph/runcmd/run.go`, `internal/channelopts/options.go`, `integration/`, etc.).
  - Console Settings UI (`web/console-nsh/lib/core/config-field-groups.js`, `config-field-groups.test.mjs`, and locale strings if keyed): add `context_compaction.max_trigger_tokens` to `LLM_CONTEXT_CONFIG_GROUPS` using `type: "int", editor: "limit", defaultLimit: "180000", dependsOn: "context_compaction.enabled"` (matching `max_token_budget`'s existing `editor: "limit"` control).

---

### 2. Pure Append-Only main-loop history across all runtimes (no slide-by-1 truncation)

Keep `Messages[1]` pinned across turns in every runtime until `context_compaction` folds older turns (or `/clear` resets the conversation):

- **Decouple auxiliary lightweight/addressing history from main-loop history:**
  - Decision-route / addressing / lightweight-precheck calls (`loadConsoleTopicHistory` in Console, `runtimecore.RunLightweightPrecheck`, and group addressing evaluators in `telegram`, `slack`, `lark`, `line`, `mixin`, `accountdm`, `pluginchannel`) must **continue passing only the recent tail** (e.g. last 6 tasks in Console; last 8 default / 16 talkative items in channels, sliced at the precheck/addressing call site without mutating stored conversation history) so small decision models stay fast and cheap.
- **Console (`cmd/mistermorph/consolecmd/local_runtime_history.go`) & CLI `morph chat` (`cmd/mistermorph/chatcmd/local_topics.go`):**
  - Remove the `6`-task cap on `loadConsoleRunHistory` (keeping `6` only for `loadConsoleTopicHistory`).
  - Restore all conversation tasks since the latest `/clear` (scanning enough tasks from the topic store, e.g. up to `1000` or paging back to `/clear` / `checkpoint.CoveredThrough`, so `checkpointOutlived` continues to work as designed when `POST /tasks/{id}/replace` edits and drops a turn covered by a checkpoint in `local_runtime_edit.go`).
  - Fallback safety ceiling when `context_compaction.enabled` is `false` and a topic exceeds the high scan cap (e.g. > `600` tasks): advance the start offset in **aligned chunks** (e.g. multiples of `100` tasks from the oldest retained boundary, never sliding by `1` task per turn) so `Messages[1]` remains stable for 100 consecutive turns even with compaction disabled.
- **In-memory channel runtimes (`telegram`, `slack`, `lark`, `line`, `mixin`, `accountdm`, `pluginchannel`, `agentlink`, `socialpost`):**
  - Replace the `8` / `12` / `16` slide-by-1 `trim*` calls on `history[conversationKey]` with a shared append-only history helper in `internal/chathistory`:
    1. **Normal append:** append new `ChatHistoryItem` entries monotonically without per-turn front-trimming.
    2. **Post-compaction memory reclamation without breaking `checkpointOutlived`:** when `PrepareContextHistory` / a completed run has a persisted `checkpoint` with non-empty `CoveredThrough` present at index `k > 0` of `history[conversationKey]`, prune `history[conversationKey]` to `history[k:]` — **retaining the single `CoveredThrough` anchor item at index `0`** and freeing everything strictly before it! Because `FilterAfterBoundary` already excludes `CoveredThrough` itself from prompt messages, keeping `history[0] == CoveredThrough` costs 0 prompt tokens, bounds in-memory slice growth across arbitrarily many compactions, and keeps `checkpointOutlived` returning `false` for active checkpoints!
    3. **High chunked safety ceiling (for `context_compaction.enabled: false` or unaddressed group chatter):** enforce a high safety ceiling (e.g. `maxItems = 600`, chunk stride `100`) that drops `100` items at once only when `len(items) > maxItems`, never sliding by `1` item per message.

---

### 3. Tests & Docs

- Unit tests in `agent/` for:
  - `context_compaction.max_trigger_tokens` capping `ContextCompactionTriggerTokens` and `contextInputLimits` on large-window models (e.g. 1M window with `max_trigger_tokens: 180000` triggers at `180000`; `max_trigger_tokens: 0` triggers at `0.80 * inputLimit`; 128K window with `max_trigger_tokens: 180000` triggers at `0.80 * inputLimit`).
  - `contextCompactionReleaseTarget` folding a substantial prefix when `max_trigger_tokens` caps a 1M window (no 1-block-per-turn thrashing).
  - Step 0 (`!st.hasLastMainInputTokens`) triggering compaction when multi-turn 1-step history crosses `trigger`.
- Unit tests in `internal/chathistory`, `cmd/mistermorph/consolecmd`, and channel runtimes verifying:
  - Turns 7, 8, 9+ in Console and channel runtimes keep `Messages[1]` byte-identical (append-only, no slide-by-1 shift), while `LightweightPrecheck` / addressing still receives only the bounded tail slice.
  - Post-compaction in-memory pruning reclaims items strictly before `CoveredThrough`, keeps the `CoveredThrough` anchor so the checkpoint does not expire on subsequent turns, and Console message edit (`local_runtime_edit_test.go`) still drops checkpoints whose covered turn was replaced.
  - `config.example.yaml`, defaults tests, and `web/console-nsh` config field group tests pass.

## factory · plan · 2026-12-24 16:59

**Behaviour.** The main loop's history is the whole conversation since its latest `/clear` in the Console (Solo, topics, work threads), `morph chat` topics and the channel runtimes; no turn leaves it because a newer one arrived. Older turns leave when compaction folds them. Compaction triggers at `trigger_ratio` of the usable input window and at `context_compaction.max_trigger_tokens` at the latest (default `180000`; `0`: no cap), also before a turn's first request, on its estimated size. A conversation over the ceiling loses its oldest part in chunks: 600 turns in steps of 100 (Console, `morph chat`), 600 items in steps of 100 (channels). After a compaction a channel's in-memory history is cut back to the item the checkpoint covers through, which stays first. The lightweight decision, group addressing and precheck calls keep reading the recent tail only.

**Design.** `agent`: `ContextCompactionConfig.MaxTriggerTokens` caps the trigger in `contextInputLimits`; the decision carries a `TargetLimit` (the limit the capped trigger is the ratio of), which the release target is scaled from. `internal/chathistory`: `BuildRunTaskHistory` + `TasksSinceClear` (pages the task store back to the `/clear`) for task-store conversations; `AppendStored`, `PruneCovered`, `Tail` for in-memory ones; `ChunkedOverflow` is the one ceiling rule for both. The stored history is the single source; tails are sliced at the call site without changing it. `startSoloThreadWithOrigin` reads the origin's checkpoint when a thread is started and hands over the checkpoint and prefix as the calling run sends them then (a copy; the run's snapshot is shared and unchanged).

**Scope.** `agent/`, `internal/chathistory`, `internal/contextcheckpoint` (a reader), `internal/channelruntime/{telegram,slack,lark,line,mixin,accountdm,pluginchannel,agentlink,taskruntime}`, `cmd/mistermorph/{consolecmd,chatcmd,runcmd}`, `integration`, config defaults, settings fields, catalog, `config.example.yaml`, the Console settings group, docs. `socialpost` keeps no stored history and is unchanged.

**Decisions.** The Console and `morph chat` page the whole topic back to its `/clear` rather than a fixed scan cap, so the chunked ceiling is counted from the conversation's start and stays aligned. A zero-value `ContextCompactionConfig` (embedders that build it themselves) has no cap; the default comes from the config defaults. Channels prune after a completed run that appends history. If more than 600 items pile up after a checkpoint's anchor, the ceiling drops the anchor and the checkpoint expires, as with any history that moved past it. A thread started after a compaction that covers the calling message itself inherits nothing and gets the origin note.

**Checking.** Unit tests in `agent`, `internal/chathistory`; wire-level test in the Console that history messages stay byte-identical across ten turns; end-to-end history tests in telegram and agentlink; the origin refresh as a pure function.

## factory · 2026-12-24 16:59

Built on `factory/FT346-append-only-history-and-compaction-max-trigger-tokens` (50152d81), in the owner's checkout at the owner's request, and moved from `backlog/` to `review/` on the owner's word. The channel-runtime part was written by a second agent and read before the commit.

- `agent`: capped trigger, `TargetLimit`, and compaction at the trigger before a turn's first request (`input_threshold`, or `estimated_input_over_limit` past the window). `TestRun_PrefixIsTheFirstRequestAsSentAfterCompaction` now uses a wider window for its refusal case, since the old one is compacted before the request.
- Console and `morph chat`: `loadConsoleRunHistory` and `localTopicHistory` use `TasksSinceClear` + `BuildRunTaskHistory`; `loadConsoleTopicHistory` keeps its 6 turns.
- Channels: `trimChatHistoryItems`, `trimMixinHistory`, `trimHistory` are gone; runs append with `taskruntime.AppendTurnHistory`, other appends with `chathistory.AppendStored`; addressing and precheck read `chathistory.Tail` (8 / 16 talkative; 12 for plugin channels).
- `context_compaction.max_trigger_tokens` in defaults, settings fields, catalog, `config.example.yaml`, every `ContextCompactionConfig` construction site, and the Console's context settings group.
- Docs: `docs/arch/prompt.md`, `web/vitepress/docs/guide/config-reference.md`, `prompt-architecture.md`.

Installs: none. Test: `gofmt -l .` empty, `go vet ./...` and `go test ./...` pass. Console: `nsh check` clean, `web/console-nsh/scripts/test.sh` 262 files, 0 failed (4 passed on their second run), `config-field-groups.test.mjs` passes.

Not checked: the new settings field was not looked at in the Console UI. The origin refresh after a step-0 compaction is tested as a pure function, not through a run that compacts and then calls `work_thread`. Slack, Lark, LINE, Mixin, AccountDM and plugin channels have no end-to-end history test of their own (their suites pass); the call-site tail there is covered by the `Tail` unit test, since group addressing cuts its input to 3 items downstream anyway. Paging a very long topic back to its `/clear` on every turn was not measured.

## factory · review · 2026-12-24 17:09
head: 50152d816fce76244da9f6b6fcfecbe691f6ff8d
verdict: fix
fix:
- [P1] internal/channelruntime/slack/runtime_state_job.go:304: Slack stores and prunes thread history by `historyScopeKey` but reads the checkpoint by channel-level `job.ConversationKey` (`runtime_task.go:92` also prepares history with the channel-level key). After thread A compacts and its covered originals are pruned, thread B's next run in the same channel finds no anchor for A's checkpoint in B's history and `PrepareHistory` deletes A's checkpoint; returning to A loses both summary and pruned originals. Checkpoint read, write, expiry and history pruning must use the same thread scope. Add a regression test with two alternating threads.
notes:
- [P2] internal/channelruntime/taskruntime/context_covered.go:27: `AppendTurnHistory` applies the capacity ceiling before checkpoint pruning. With 600 items, a new checkpoint covering through index 50, and 2 appended items, the ceiling drops the first 100 items including the new anchor, while pruning to the anchor would keep only 552 items. Judge the ceiling on the post-compaction effective history so a fresh checkpoint is not expired early.
- [P2] cmd/mistermorph/chatcmd/local_topics.go:169: after chunked trimming, `repl.go:706` still only calls `FilterMessageHistory`. When 601 history tasks trigger trimming and the checkpoint anchor is in the first 100 tasks, the boundary is not found so all remaining messages are kept and the old checkpoint still loads, unlike Console. This difference pre-exists on base; the item's expiry handling does not fully cover `morph chat`.
tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed; `nsh check` passed (0 type errors); `web/console-nsh/scripts/test.sh` 262 files, 0 failed; `config-field-groups.test.mjs` 4 passed; `git diff --check origin/master...HEAD` passed.
installs: none kept (a partial rustup 1.100.1 download in a throwaway HOME was aborted; the existing toolchain was used). Paths written outside the worktree/TMPDIR: none remaining (`/tmp/ft346-a0C7e1/` link removed by the coder).
not_checked: Settings field not visually checked in the Console UI; no real two-thread Slack compaction reproduction (the P1 above is by code inspection); no end-to-end Step-0-compaction-then-work_thread run; very-long-topic paging performance not measured; Slack/Lark/LINE/Mixin/AccountDM/pluginchannel lack their own full history-compaction end-to-end coverage.

## factory · 2026-12-24 17:32
Fix round 2 built on `factory/FT346-append-only-history-and-compaction-max-trigger-tokens` (cac053fb9), fixing the P1 and both P2 notes from the 2026-12-24 17:09 review. The 16:59 plan held; no replan.

- P1 Slack: new `slackContextCheckpointKeyForJob` (the history scope key) is used for `PrepareContextHistory` and `ContextCoveredThrough`; the engine's checkpoint store comes from that prepare call, so read, write, expiry and pruning share the thread scope. Non-thread and synthesized quote-reply jobs still resolve to the channel key. Audit of telegram, lark, line, mixin, accountdm, pluginchannel, agentlink and socialpost found each uses one key for history, checkpoint and reset - no same-pattern bug. Found tools, workspace and run scope stay channel-scoped in Slack (not tied to history/checkpoint). Regression test `TestSlackThreadsKeepTheirOwnContextCheckpoint`: threads A and B plus channel messages, real compaction in A, A pruned to its anchor, B/channel keep running, A's checkpoint survives and its summary is live on return; fails on the pre-fix Slack sources.
- P2 (notes): `AppendTurnHistory` now prunes covered items first and judges the 600/100 ceiling on what remains, so a fresh anchor is not dropped by the ceiling (`TestAppendTurnHistory`). `morph chat` shared-topics path now expires a checkpoint whose covered-through boundary is no longer in the rebuilt topic history, revision-checked (`TestTopicHistoryAfterCheckpoint`); anchor present = unchanged behaviour. Decisions: the in-memory chat path and work threads with an inherited prefix keep their checkpoint (a missing anchor is normal there).
- Docs: one line in `docs/channels/slack.md`.

Installs: none. Test: `gofmt -l .` empty, `go vet ./...` pass, `go test ./...` pass (verified by the manager in a throwaway HOME). No Console sources changed, so `nsh check` / Console suite not run this round.

Not checked: no live Slack workspace run (runtime test with stub LLM only); the chat change is tested at helper level, not through the TUI loop; the settings field still not visually checked in the Console UI; very-long-topic paging performance still not measured.

## factory · review · 2026-12-24 17:47
head: cac053fb93b42f02f770ee78d8e1175efa6815a0
verdict: pass
notes:
- [P2] cmd/mistermorph/chatcmd/local_topics.go:205: Console includes tool records in history (`local_runtime_history.go:49`), while `morph chat` excludes them (`local_topics.go:170`). If Console compaction ends on a tool record, opening the shared topic in chat can delete a valid checkpoint. Expiry must distinguish a boundary omitted by the client from one removed by history trimming.
- [P3] internal/channelruntime/slack/runtime_task.go:524: `slackContextCheckpointKeyForJob` only renames `slackHistoryScopeKeyForJob`, contrary to the repository's no-thin-wrapper rule. Both checkpoint call sites can use the existing history scope helper directly.
tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed; `nsh check` passed; `web/console-nsh/scripts/test.sh` passed, 262 files, 0 failed; `node --test lib/core/config-field-groups.test.mjs` passed, 4 tests; `git diff --check origin/master...HEAD` passed; all protected paths unchanged; working tree clean.
installs: none
not_checked: Live Slack workspace, interactive chat TUI, visual Settings inspection, end-to-end Step 0 compaction followed by work-thread creation, and long-topic paging performance. The cross-client tool-record finding is based on code inspection.

## factory · 2026-12-24 18:38
Shipped on the owner's word: merged into `master` as 0c665bc5. No tag, as the owner asked; the owner tests locally first. Conflict with FT344 in `cmd/mistermorph/consolecmd/solo.go` resolved in the merge commit: both sides kept, the new thread takes its found tools from the origin as refreshed after a compaction. `gofmt`, `go vet ./...` and `go test ./...` pass on the merged `master`; the Console suite was not rerun on the merge (no Console source differs from the reviewed head). Linked issues/PRs: none. Branch not deleted.
