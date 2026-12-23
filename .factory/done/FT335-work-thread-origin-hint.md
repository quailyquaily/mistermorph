---
branch: factory/FT335-work-thread-origin-hint
round: 1
---
# Tell a work thread where it came from

## lyric · 2026-12-23 09:10

A work thread does not see the conversation that started it: it gets only the `task` text Solo wrote. When Solo leaves something out, the thread has no way to know where the missing context is, so it guesses. It could already read it: a thread's run is an owner chat run, so it has `topic_search` and `topic_read` (deferred), and `topic_read` accepts the Solo topic. Nothing tells it to.

Tell the thread, once, where it came from and how to look there.

### Expected behavior

- The first task of a new work thread carries a short note with its instructions: which topic started it and which task in that topic (the store already has the origin task id, `ThreadRequest.OriginTaskID`), and that when the instructions leave out something it needs, it can read that conversation with `topic_read` (found with `tool_search` when it is not listed) before it guesses or asks.
- The note is part of the thread's first task message, not a system prompt block: it is said once and stays in the thread's history. The thread's system prompt does not change.
- The note names the origin by topic id, not as "Solo" in fixed text, so it is right for a thread started from any topic (see the item "Let ordinary topics start work threads").
- More work given to an existing topic (`work_thread` with `topic_id`) carries the same note for that task, since the new instructions come from the origin's conversation too.
- What the owner sees as the thread's first message in the Console is the task Solo wrote; decide in the plan whether the note is shown, folded or hidden, and keep `topic_read` and `topic_search` results over the thread readable.
- The tools stay deferred. `topic_read` keeps its limits (page size, truncated messages and replies).
- `work_thread`'s `task` description still asks for complete instructions: the note is a fallback, not a reason to write less.

### Acceptance criteria

- A new thread's first request contains the origin topic id, the origin task id and the pointer to `topic_read`; a test checks the text the model receives.
- With `tools.tool_search.enabled` off, the note still makes sense (the tools are listed, or the note does not promise a tool the run does not have).
- A thread whose origin topic is gone gets no broken pointer.
- A run in a topic that is not a work thread gets no note.
- `docs/agents.md` ("Avatars share by pulling") and `docs/tools.md` (`work_thread`) say that a thread is told its origin and can read it.

### Boundaries

- In this item the thread does not inherit the origin's conversation, and none of it is copied into the thread. The item "Work threads inherit the origin's context on a shared cached prefix" later lets a thread on the origin's LLM profile inherit it; the note then stays for the threads that do not inherit (another LLM profile, a direct coder thread, more work for an existing topic). Keep the note's code where that item can switch it per thread.
- No change to which runs get `topic_search` and `topic_read`, and none to their output.

## factory · plan · 2026-12-23 10:31

**Behaviour**
1. Solo owner run: work_thread task unchanged from the caller's side; the starter appends one origin note to the task the thread receives. Ordinary topics get the same once FT334 lands (same field names); FT336 later decides inherit-vs-note per thread.
2. New thread: first task = caller task + trailing note naming origin topic id, origin task id (when known), and, for ordinary model threads, that missing context can be read from that topic with topic_read (found with tool_search when not listed) before guessing or asking.
3. Continued thread (work_thread with topic_id): same note appended to that task. Later plain user messages sent directly in the thread topic get no note (the note is added only by the starter for the task it submits, never at render time).
4. Display: SHOWN. The stored TaskInfo.Task is the augmented text, so Console shows what the thread got, and history/topic_read over the thread and compaction stay readable with no hidden second representation. The note is a clear trailing paragraph, not a system prompt block; the thread system prompt does not change.
5. Error/first-run cases: tools.tool_search.enabled off -> topic_read/topic_search are still registered for owner runs (listed then), so the conditional tool_search wording is true either way. Direct coder thread (new with coder, or continued coder-bound topic) -> note names origin topic/task ids only, no topic_read promise (its CLI has no such tool). Origin topic gone/deleted at start -> no note at all, task unchanged (no broken pointer); deleted later -> topic_read's existing no-topic error. Empty origin task id -> topic only; empty task -> no note-only task.

**Design**
- State owner: cmd/mistermorph/consolecmd solo.go startSoloThread, via one self-contained helper workThreadTaskWithOriginNote(task, originTopicID, originTaskID, originExists, canReadOrigin). FT336 switches here per thread.
- Plumbing (names match FT334's branch for a trivial merge): ownertools.Deps.CallerTopicID (set from job.TopicID in ownerToolDeps), ThreadRequest.OriginTopicID populated in Execute. Starter precedence: req.OriginTopicID, else the created/continued topic's StartedFrom. originExists = store topic found, not deleted, id matches. canReadOrigin = not a direct coder thread.
- Invariants: note appended at most once, only in the starter-submitted task text; stored text (not render injection) so compaction/history cannot duplicate or silently drop it; work_thread description still demands complete task text, with wording changed only to stop claiming the thread cannot look back.

**Scope**: internal/ownertools (Deps.CallerTopicID, ThreadRequest.OriginTopicID), cmd/mistermorph/consolecmd (owner_tools.go, solo.go), their tests, docs/arch/agents.md, docs/tools.md. Out: FT334 (ordinary-topic registration/cards), FT336 (inheritance, prompt-block moves, cache identity), system prompt blocks, topic_search/topic_read behaviour, web UI, bus SubmitTask started_from path, config keys. Base origin/master 92b976ee1; FT334 was in review/ at build time (now ready/), so this branch builds from base and carries the real origin id through instead of fixed Solo text.

**Decisions**: shown not folded/hidden (see Behaviour 4); starter layer not render time; gone origin -> no note; coder thread -> ids only.

**Checking**: helper unit tests (normal/coder/gone/empty task id/empty topic/empty task); ownertools Execute populates OriginTopicID; consolecmd fake-provider integration (first request contains origin topic id, origin task id, topic_read pointer; continued task also; plain later message in thread gets no new note; tool_search off; deleted origin). Factory test must pass; no web sources change, so nsh check/test.sh not required.

## factory · 2026-12-23 10:31

Built on `factory/FT335-work-thread-origin-hint` at `184cd4510` (`feat(console): tell work threads their origin topic and task`), from `origin/master` `92b976ee1`.

What was built:
- work_thread tasks (new thread and topic_id continuation) now carry a trailing origin note: `Origin: topic <originTopicID>, task <originTaskID>.` plus, for ordinary model-backed threads, `If these instructions leave out something you need, read that conversation with topic_read (found with tool_search when it is not listed) before guessing or asking.` The note is part of the stored task text (shown in Console, kept in history and compaction), said once by the starter, and never added to later plain messages in the thread topic or to non-work-thread runs. The system prompt is unchanged.
- Origin plumbing: Deps.CallerTopicID from the calling run's topic, ThreadRequest.OriginTopicID in Execute, starter fallback to the thread topic's StartedFrom. The note names the origin by topic id, never fixed Solo text.
- Direct coder threads (new with coder, or continued coder-bound topics) get origin ids only, with no topic_read promise. A gone/deleted origin topic gets no note at all. With tools.tool_search.enabled off the conditional tool_search wording still holds (topic_read is listed then).
- work_thread description no longer claims the thread cannot see the conversation, while still requiring task to say everything it needs. Docs updated (docs/arch/agents.md "Avatars share by pulling", docs/tools.md work_thread).

Decisions: note shown (stored task text) rather than folded/hidden; single helper in solo.go as FT336's per-thread switch point; field names match FT334 so the merges compose.

Installs: none.

Tests: factory test (gofmt clean, go vet ./..., go test ./...) passes, re-run by the manager in the worktree. New tests cover the helper variants, OriginTopicID plumbing, and fake-provider integration for new/continued threads, tool_search off, deleted origin, ordinary topics and plain later messages.

Not checked: live end-to-end runs against real LLM providers were not run. No web/console-nsh sources changed, so nsh check and scripts/test.sh were not run. The note is visible as a trailing paragraph of the thread's first/continued message by design; it was not eyeballed in the running Console.

## factory · review · 2026-12-23 10:35
head: 184cd45108121f8988d39b1161558d3c7d4a9d4f
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/solo.go:132: 当派发的任务显式包含 `$skill_install_preview`、`$plugin_install` 等安装工具引用时，`local_runtime.go:3292-3295` 会限制可用工具，移除 `topic_read`，但新增提示仍要求线程使用它。提示应与实际工具权限一致，可在此类任务中仅保留来源 ID，无需扩大工具权限。
- [P3] internal/ownertools/threads.go:87: `work_thread` 的工具描述笼统地说线程可以读取来源对话，但直接 coder 线程没有该能力。建议限定为普通模型线程，避免调用方误判。完整任务说明的要求仍然保留。

Reviewed `origin/master...HEAD` (184cd4510) against the request and latest plan by the coder (Codex); manager verified head, diff scope (no `never` paths), and the two notes against the code. Acceptance holds: fake-provider tests check the model-received first/continued task text (origin topic id, origin task id, topic_read pointer); continued threads get the note, later plain messages in the thread topic and non-work-thread runs do not; with `tools.tool_search.enabled` off topic_read is listed, so the conditional wording holds; gone/deleted origin gets no note; direct coder threads get ids only; empty task / empty origin task id handled; note is stored TaskInfo.Task text (shown, kept in history/compaction), system prompt unchanged, tools stay deferred. Docs updated. Factory test (`gofmt -l` clean, `go vet ./...`, `go test ./...`) passes. Installs: none. No files changed by the review.

## factory · 2026-12-23 14:55
Merged into `master` at `0ec488c6` (shipped without a version tag per owner request). Linked issues/PRs: none. Remote branch `factory/FT335-work-thread-origin-hint` kept ( not enabled).
