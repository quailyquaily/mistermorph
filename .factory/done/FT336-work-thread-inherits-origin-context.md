---
branch: factory/FT336-work-thread-inherits-origin-context
round: 2
---
# Work threads inherit the origin's context on a shared cached prefix

## lyric · 2026-12-23 09:55

A work thread starts with only the `task` text its origin wrote. Make it start with the origin's conversation instead, and arrange the request so the thread's first request reuses the prompt cache the origin's run just used: same tool definitions, same system prompt, same leading history, same model. The thread then lacks no context, and the inherited part is read at the cached price.

This builds on "Let ordinary topics start work threads" and "Tell a work thread where it came from". Build it after them.

### Expected behavior

- A new work thread whose LLM profile resolves to the same provider and model as the run that called `work_thread` inherits: its request begins with the origin's checkpoint (if any) and history messages exactly as the calling run sent them, then the calling turn's user message as one more history record, then the thread's own task.
- A thread on a different LLM profile (its role's `model_profile`, or one the call names), and a direct coder thread, do not inherit. They start as today, with the task text and the origin note from "Tell a work thread where it came from", and can read the origin with `topic_read`.
- The rule is the same whatever the origin is: Solo or an ordinary topic.
- Inheritance happens once, when the thread is created. More work for an existing topic (`work_thread` with `topic_id`) inherits nothing; it gets the origin note.
- The inherited conversation is the thread's context, not its content: the thread's page in the Console shows the thread's own messages, and `topic_read` and `topic_search` over the thread do not return the origin's turns as the thread's. The thread's later runs keep the inherited prefix until the thread's own compaction folds it into its checkpoint.
- `work_thread`'s `task` text and the Solo prompt stop saying that the thread does not see the conversation when it will; the task still has to say what the thread is to do.

### What has to be identical, and is not today (`origin/master` at `12640ace3`)

The request layout is in `docs/prompt.md` (Request layout): tools, system `[*]`, checkpoint, history `[*]`, then meta and the current message, with cache markers only at the two `[*]`. A thread hits the origin's cache only if everything up to the history marker is byte-identical.

- **Tools.** Solo's runs have `work_thread` listed (`NewWorkThread` under `soloRun`). Make the listed set the same for Solo, ordinary owner topics and work threads: `work_thread` becomes a deferred tool everywhere it is offered, found with `tool_search`, and Solo's prompt says it exists; a thread's run refuses it when called. Check that no other tool is listed for one of the three kinds of run and not the others.
- **System prompt.** These blocks differ between an origin and its thread, or change during a conversation, and must leave the system prompt: the Solo block (`soloPromptBlock`; it also lists recent threads and their state, so Solo's system prompt changes whenever a thread starts or ends, which already breaks Solo's own cache), the role block (`topicRolePromptBlock`), the workspace block (`workspace.PromptBlock`: the thread's `workspace_dir` is usually not the origin's), and the artifact preview and file references blocks next to it. Give them to the model after the history marker, once per run (beside meta and the current message), so they are never part of the cached prefix and a compaction cannot drop them. The owner tools block is the same for all three kinds of run and can stay; it gains the sentence about `work_thread`.
- **Model.** Same provider and model, as above. On `openai`, `openai_resp` and `azure` the cache key is derived from model, scene, system and tools (`derivedPromptCacheKey`), so the scene must match too.
- **History.** The thread needs the origin's checkpoint and history window as the calling run rendered them, stored so that the thread's later runs render the same bytes.

### Acceptance criteria

- A test builds the calling run's request and the new thread's first request and finds the tools, the system message and every message up to the origin's history marker byte-identical, for a thread from Solo and for one from an ordinary topic.
- A thread on a different LLM profile and a direct coder thread get no inherited messages, and get the origin note.
- Solo's system prompt is the same before and after a thread starts and after it ends.
- A Solo run and an ordinary owner topic's run on the same profile send the same tools and the same system message; so do two topics with different workspaces.
- The model still learns, each run, the workspace, the role's prompt, Solo's guidance and recent threads, and the task's file references; existing tests for those are updated to where the text now is, not dropped.
- The thread's Console page and `topic_read` show no origin turns as the thread's own.
- `docs/prompt.md` (layout, what is in the system prompt and what follows meta), `docs/agents.md` (Context: what a thread inherits and when; "the thread does not see Solo's conversation"), `docs/tools.md` (`work_thread`, the tool list) and `docs/console.md` (Solo) are updated.

### Say in the plan

- Where the moved blocks go exactly (in meta, or a message of their own after it), and whether the move covers only the Console's owner runs or every run that uses these blocks.
- How the inherited prefix is stored for the thread and how its compaction treats it.
- What a thread started from an incognito topic inherits.
- What happens to the tools already found with `tool_search` in the calling run: they are part of that run's tool set but not of the cached prefix.

### Boundaries

- No inheritance for sub-agents (`spawn`, `coder`).
- Do not add cache markers or change the provider layer's cache rules; if the plan finds a provider where the shared prefix cannot hit, say so.
- Local tests check request structure, not real provider cache hits; say that in the build report rather than claiming a hit rate.

## factory · plan · 2026-12-23 10:55

**Behaviour**
1. New work thread (no topic_id) on same resolved provider+model (+scene console.loop) as calling run inherits: tools/system byte-identical, origin checkpoint (if any) + origin history exactly as calling run sent them + calling turn as one more history record, then thread task (no origin note) as current message. Different profile (role/named), direct coder thread, continuation (topic_id), incognito origin: no inheritance, FT335 origin note stays. Inheritance once at creation; later thread runs keep prefix until thread compaction folds it.
2. Prefix is context not content: stored outside thread tasks (topics/<key>/work_thread_prefix.json + seeded thread checkpoint rev1 clone). Console thread page, topic_read/topic_search show only thread's own messages.
3. Moved blocks (workspace, artifact preview, file references, Solo block, role block) leave system prompt, go after history marker once per run beside meta/current for Console owner runs only; model still gets them every run, compaction cannot drop them. Owner tools block stays in system, gains work_thread sentence.
4. work_thread deferred everywhere (found via tool_search); Solo prompt says it exists; work thread's own run has no work_thread. Tools already found via tool_search in calling run are not inherited. Empty/error cases: prefix capture/route mismatch/incognito/continuation/coder all fall back to FT335 note, task unchanged.

**Design**
- Seam: agent.RunOptions.AfterHistoryNotes []string appended after mister_morph_meta + runContext notes, before current message; counted in contextMessageCount so cache markers/compaction exclude them. Plumbed via taskruntime.RunRequest.
- State owner: consolecmd captures workThreadOriginSnapshot right after PrepareContextHistory (origin checkpoint, rendered history, calling turn as PromptMessageItem history record, route/provider/model/endpoint/scene, incognito). Starter startSoloThreadWithOrigin decides inherit-vs-note, persists prefix, seeds thread checkpoint.
- Folding: internal/contextcheckpoint.PrepareHistory handles prefix atomically (SeededCoveredThrough + prefix boundaries): covered prefix segments stop prepending, seeded/folded checkpoint survives checkpointOutlived, file deleted at native-boundary compaction or Reset.
- Invariants: tools+system+checkpoint+prefix bytes identical up to history marker for Solo and ordinary origins; Solo system unchanged by thread start/end; prefix never duplicated after compaction; failures keep prior snapshot.

**Scope**: agent, internal/channelruntime/taskruntime (plumb only), internal/contextcheckpoint, internal/ownertools, internal/solo, cmd/mistermorph/consolecmd, docs (arch/prompt, arch/agents, tools, console). Out: spawn/coder inheritance, provider cache markers/cache.go, web (unchanged, none needed). Prerequisites FT334+FT335 merged first (both ready/): manager merged FT334 (e054617d1), coder merged FT335 resolving conflicts (0a0705949).

**Decisions**: moved blocks as separate post-meta user messages (not in meta JSON, not merged into current); Console owner runs only; calling turn rendered as history record not current-message render; route equality = provider+model+endpoint+scene; incognito origin never inherits; discovered tools not inherited.

**Checking**: repo rules — scripted tests throwaway HOME absolute under TMPDIR. New tests: byte-identical prefix incl. prompt_cache_key (Solo, ordinary, checkpoint-present), profile/role/continuation/incognito decisions, system stability + moved blocks after meta, prefix absent from thread tasks/topic_read, /ctx compact folding end-to-end, deferred visibility/refusal/no-found-tools. Factory test gofmt+vet+go test ./... must pass. Web unchanged so nsh check/test.sh not run. Local tests check structure, not real provider cache hits.

## factory · 2026-12-23 11:21

Built on `factory/FT336-work-thread-inherits-origin-context` at `debd0f5a3`, from `origin/master` `99f5ef44d` plus prerequisite merges FT334 (`e054617d1`) and FT335 (`0a0705949`, conflicts resolved keeping both sides: workThreadTaskWithOriginNote, CallerTopicID/OriginTopicID, ordinary-topic work_thread).

What was built:
- Same-route new work threads inherit origin checkpoint + rendered history + calling turn as a history record, then task without origin note; byte-identical tools/system/prefix through history marker (tests also check prompt_cache_key equality). Different profile, role profile, direct coder, continuation, incognito origin, or capture failure fall back to FT335 origin note.
- Prefix persisted in thread topic state (work_thread_prefix.json + seeded checkpoint rev1), prepended on later runs until compaction folds it; PrepareHistory drops covered segments and deletes prefix at native-boundary compaction/Reset. Prefix is not thread tasks: Console page and topic_read/topic_search over thread show only its own messages.
- AfterHistoryNotes seam in agent engine (after meta, before current; excluded from markers/compaction span), plumbed through taskruntime. Workspace/artifact/file-references/Solo/role blocks moved there for Console owner runs only; owner tools block unified and stays in system with work_thread sentence. Solo system prompt no longer changes when threads start/end.
- work_thread always deferred; absent from work threads' registries/catalogs; discovered tool_search tools not inherited. Descriptions/Solo prompt no longer claim the thread cannot see the conversation. Docs updated: docs/arch/prompt.md, docs/arch/agents.md, docs/tools.md, docs/console.md.

Decisions: post-meta separate messages for moved blocks (Console owner runs only); calling turn as PromptMessageItem history record; route equality provider+model+endpoint+scene console.loop. Provider limits unchanged and noted: openai_codex SessionID-keyed cache cannot hit origin cache from a new thread; bedrock non-Claude/other marker-stripping providers carry no explicit breakpoints (automatic prefix caching provider-dependent). Local tests check request structure, not real provider cache hits.

Installs: none.

Tests: factory test (gofmt clean, go vet ./..., go test ./...) passes, re-run by manager in worktree. New tests cover byte identity, decisions, system stability, moved blocks, topic isolation, compaction folding, deferred/refusal, incognito.

Not checked: live provider cache hits (structure only, see above). No web/console-nsh sources changed by FT336 itself (FT334's web changes ride along in the prerequisite merge), so nsh check/scripts/test.sh not run for this item.

Written outside worktree/TMPDIR: none.

## factory · review · 2026-12-23 11:26
head: debd0f5a3db0c70d93d6dc83267ee61f9ec64dd1
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/solo.go:319: with weighted `main_loop.candidates`, the inheritance decision resolves the thread route with an empty selection key (always the first candidate), while the actual task admission in local_runtime_bus.go:148 re-selects with the new task ID. The two picks can differ, so origin history can be handed to a different model/endpoint than judged, or a same-route thread wrongly loses inheritance. The inheritance decision must use the route the task will actually be admitted on.
notes:
- [P2] internal/channelruntime/taskruntime/runtime.go:879: with `spawn` off and at least two available model profiles, the origin registers `list_model_profiles` and adds its system prompt, the work thread gets neither. Same-route tool definitions and system message still differ.
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:3206: the origin snapshot is fixed before the engine runs. If the engine auto-compacts before calling `work_thread`, the thread still inherits pre-compaction history and the old checkpoint, not the prefix of the actual calling request. Existing tests cover a pre-existing checkpoint and the thread's own manual compaction only.
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:3378: with a separate `decision` route configured, a source message with file references skips lightweight precheck while a plain thread task may pass it and get `PrecheckText`. `LightweightDecided` changes reply rules in the system prompt, so same-route system message and cache key differ.
- [P3] docs/arch/prompt.md:118: the byte-identical prefix claim is too absolute. Tools the origin previously discovered and retained enter later requests' tool lists, the thread does not inherit them, and `derivedPromptCacheKey` includes the actual tool list. State this shared-cache limitation explicitly.

## factory · 2026-12-23 11:41

Fix round 2 built on `factory/FT336-work-thread-inherits-origin-context` at `68be00351` (from `debd0f5a3`).

What was fixed (P1):
- Shared task ID + extracted `resolveTaskAdmissionRoute`: `startSoloThreadWithOrigin` pre-generates the thread task ID, resolves the candidate route with that selection key (same profile derivation via `threadModelProfile`, privacy via `TopicIncognito(topicID)`, and /think extraction as admission; the origin note only appends trailing text), and passes the same task ID into `acceptTaskWithOptions` via `acceptTaskOptions.taskID`. Other callers unchanged. Inheritance now uses the route the task is actually admitted on, including under weighted `main_loop.candidates`.
- Regression test `TestWorkThreadInheritanceWeightedMainLoopCandidates`: two weighted candidates differing in model and endpoint, selection keys found for each, all four (origin, thread) combinations verified — prefix persistence, wire prefix identity, and FT335 origin-note fallback match the admitted candidate, not the empty-key first candidate.
- P3 doc note: `docs/arch/prompt.md` now scopes the byte-identical claim and explicitly states the discovered-tools limitation (origin-retained `tool_search` tools enter its later tool lists, thread does not inherit them, `derivedPromptCacheKey` includes the actual tool list).

Decisions: pre-generating task ID (shared selection key) over deciding after admission, so no task is recorded with wrong text and mutated; narrow `nextTaskIDFunc` hook for deterministic weighted test. P2 review notes left untouched (out of fix: scope).

Installs: none.

Tests: factory test (gofmt clean, go vet ./..., go test ./...) passes, re-run by manager in worktree; targeted `TestWorkThread -race` also passed under coder. Not checked: live provider cache hits (structure only, as before). No web/console-nsh sources changed, so nsh check/test.sh not run.

Written outside worktree/TMPDIR: none.

## factory · review · 2026-12-23 11:44
head: 68be00351bef7a5122c23d71a863f7122b31313a
verdict: pass
notes:
- [P2] internal/channelruntime/taskruntime/runtime.go:879: with `spawn` off and at least two available model profiles, the origin registers `list_model_profiles` and adds its system prompt, the work thread gets neither. Same-route tool definitions and system message still differ.
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:3206: the origin snapshot is fixed before the engine runs. If the engine auto-compacts before calling `work_thread`, the thread still inherits pre-compaction history and the old checkpoint, not the prefix of the actual calling request.
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:3379: with a separate `decision` route configured, a source message with file references skips lightweight precheck while a plain thread task may pass it and get `PrecheckText`. `LightweightDecided` changes reply rules in the system prompt, so same-route system message and cache key differ.

## factory · 2026-12-23 14:55
Merged into `master` at `e527ae06` (shipped without a version tag per owner request). Linked issues/PRs: none. Remote branch `factory/FT336-work-thread-inherits-origin-context` kept ( not enabled).
