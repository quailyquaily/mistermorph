---
branch: factory/FT334-work-thread-from-ordinary-topics
round: 1
---
# Let ordinary topics start work threads

## lyric · 2026-12-23 09:10

Today only Solo can start an avatar: `work_thread` is registered for the owner's runs in Solo alone, and every other run is refused. Open it to the owner's ordinary Console topics, so that a topic that finds work with a goal of its own can hand it to a thread the same way Solo does. Threads themselves still cannot start threads.

### Who gets `work_thread`

- The owner's chat runs in Solo: as today, always listed.
- The owner's chat runs in an ordinary topic that is not itself a work thread (no `started_from`): new. Here it is a deferred tool, found with `tool_search`, like `topic_search` and `workspace_use`; the owner tools prompt block (`ownerToolsPromptBlock`) says it exists and when to use it.
- Still refused, with a clear error: a run in a work thread (no chains of threads), TODO, Awareness and Agent Link runs, channel runtimes, other audiences, subtasks, codemode scripts.

### Expected behavior

- A thread started from an ordinary topic is the same thing as one started from Solo: a new topic with its workspace attached, its task on the normal queue in the background, the calling run returning at once. Parameters, workspace checks, `role` handling and the coder-thread path stay as they are.
- `started_from` records the topic that started the thread, not only `_solo`. Everything that today asks "was this topic started from Solo" to mean "is this a work thread" (role prompt and model profile for the thread, the mark in the topic list, the thread's name and profile image, participant feed) applies to a thread from any origin.
- The origin topic gets what Solo gets: the thread's card with its state, and the thread's summary when its task ends, including the catch-up for threads that ended while the runtime was down. Reuse Solo's machinery rather than building a second one; say in the plan how the summary reaches a topic that is idle and one that is mid-run.
- `work_thread` with `topic_id` (more work for an existing topic) keeps its refusals and also refuses the caller's own topic.
- Solo's behavior does not change, and records written before this change read as before.

### Where it is fixed to Solo today (`origin/master` at `12640ace3`)

- Registration: `NewWorkThread` is added only under `soloRun` in `cmd/mistermorph/consolecmd/local_runtime.go`; the tool itself refuses non-Solo runs (`internal/ownertools/threads.go`, `TestWorkThreadIsTheOwnersSoloRunsAlone`).
- Origin: a `started_from` other than Solo is rejected in `local_runtime.go` (`IsSoloTopicID(reqStartedFrom)`); the store's `TopicStartedFromSolo` is what `roles.go` and the Solo sources read.
- Cards and summaries: `startSoloThread` and the rest of `cmd/mistermorph/consolecmd/solo.go`, `internal/solo/`, the Solo records in `internal/daemonruntime/console_store.go`, and the Console's Solo card UI in `web/console-nsh`.

### Acceptance criteria

- From an ordinary owner topic, the agent can find `work_thread` with `tool_search` and start a thread; the thread runs in its own topic and workspace, and its card and summary show up in the topic that started it.
- A run inside a work thread cannot find or call `work_thread`.
- A thread started from an ordinary topic takes a role the same way a Solo thread does while `avatars.role_set` is set.
- Solo's existing tests pass unchanged in meaning; new tests cover registration per kind of run, the recorded origin, the card and summary in an ordinary origin topic, and the refusals.
- `docs/agents.md` (the trigger table's "Another avatar" row, and "`work_thread` is the one push from avatar to avatar"), `docs/tools.md` (`work_thread`, the tool list) and `docs/console.md` say that ordinary topics can start threads.

### Boundaries

- Do not make `work_thread` deferred in Solo, and do not move prompt blocks around for prompt caching: that is the item "Work threads inherit the origin's context on a shared cached prefix", built after this one.
- No new config key unless the plan shows one is needed.
- In this item the thread still does not see the origin topic's conversation. Telling it where it came from is the item "Tell a work thread where it came from"; whichever is built second must fit the first.

## factory · plan · 2026-12-23 09:37

**Behaviour**
1. Solo owner run: unchanged. `work_thread` always listed, card+summary in Solo.
2. Ordinary owner topic (no `started_from` on its topic): `work_thread` registered deferred (found with `tool_search`; listed when tool_search is off, like topic_search/topic_read). `ownerToolsPromptBlock` for such a run says work_thread exists and when to use it. A call starts/continues a thread exactly as from Solo (workspace checks, role, coder, model_profile), returns at once, card+summary land in the origin topic.
3. Work-thread run (its topic has any `started_from`): no `work_thread` registration, no prompt sentence; a forged call is refused. TODO/Awareness/Agent Link runs, channel runtimes, other audiences, subtasks, codemode: as today (never registered; checkCall/SubtaskExcluded/CodeModeExcluded still refuse).
4. `work_thread` with `topic_id` equal to the caller's own topic: refused. Other existing refusals (reserved/gone/wrong-workspace/wrong-coder/wrong-profile topics) unchanged.
5. Empty/error cases: unknown workspace -> ask user (unchanged); busy topic -> error (unchanged); origin topic deleted between registration and call -> starter refuses, nothing started; thread topic creation fails -> cleanup as today.
6. First run / old records: topics with `started_from:"_solo"` and SoloThread records without an origin field read exactly as before (empty origin defaults to Solo).

**Design**
- State owner: topic record `started_from` `= origin topic id`; thread card origin: new `SoloThread.OriginTopicID` (omitempty; empty = `_solo` for old records). Origin topic id travels in `ThreadRequest.OriginTopicID` (new) from the tool (Deps.CallerTopicID `= job.TopicID`) to the starter.
- Two predicates (daemonruntime store): `TopicIsWorkThread(id)` = StartedFrom != "" (roles, model profile, source classification, UI mark); `TopicStartedFromSolo(id)` kept solo-specific (Solo prompt records, Solo-only consumers). No blanket rename.
- Validity of an origin (store create + SubmitTask started_from): Solo, or an existing non-deleted ordinary topic that is not itself a work thread and not a cron/agentlink/awareness reserved topic (`default` counts ordinary). This is the no-chains invariant at both doors; the tool path uses the store door.
- Registration (local_runtime run setup): eligible `= ownerRun && (soloRun || !isWorkThreadTopic)`. Solo \rightarrow  listed variant (today). Ordinary eligible \rightarrow  deferred variant when `tools.tool_search.enabled` (mirroring skill_install searchable pattern), else listed. WorkThreadTool gains a `deferred` flag (zero value = listed, so Catalog()/existing tests keep meaning) and an origin-neutral description for the ordinary variant (card/summary "here", not "in Solo"); Solo wording/test substrings preserved on the listed variant.
- Starter: generalised `startSoloThread` (name kept, comment updated) uses `req.OriginTopicID` (empty \rightarrow  `_solo`) instead of the constant for CreateThreadTopicWithModelProfile/CreateCoderTopic and for the card; continued topics keep their own started_from, card goes to the caller origin. Bus path (submitTaskViaBusWithOptions) writes its card for any non-empty startedFrom with that origin; ensureSoloTopic only for Solo.
- Cards/summaries generalised, one machinery: `soloRecordInfo` takes origin topic (TopicID + conversation key), `writeSoloThreadCard`/`syncSoloThread`/`postSoloSummaryLocked` resolve origin `= rec.OriginTopicID or _solo` and check the card lives there. Delivery: records are finished tasks in the origin topic history/UI (live via store update); an idle origin's next run loads them as history; a mid-run origin does not get steered mid-run (history already loaded, same as Solo today) and reads card+summary from the next message. Reconcile after restart enumerates cards in every topic (global card-id scan), not only Solo; `soloThreadRecords` stays Solo-only for the Solo prompt block.
- Store clear/edit preservation: a soloRecordID task survives Replace/Clear in any topic (prefix is unmistakable), not only Solo.
- Roles/model: roles.go gates switch TopicStartedFromSolo \rightarrow  TopicIsWorkThread. SourceCollector predicate passed TopicIsWorkThread in console + terminal Solo runs.
- list_model_profiles: register wherever work_thread (any variant) or spawn is offered.
- Web: new `topicIsWorkThread` (started_from non-empty) for the topic-list mark (sidebar + its controller callback); Solo-scoped helpers (soloWork, overview, topicStartedFromSolo) stay solo-specific. Card component already renders from result.solo_thread in any topic.

**Scope**: internal/ownertools, internal/daemonruntime (store+solo records), internal/solo (predicate wording only if needed), cmd/mistermorph/consolecmd (local_runtime, solo, roles, owner_tools, bus), cmd/mistermorph/chatcmd (one predicate argument), web/console-nsh lib/pages sidebar mark, docs/agents.md, docs/tools.md, docs/console.md. Out: FT335 origin-hint note, FT336 (deferred-in-Solo, prompt-block moves, inheritance/cache), no new config key, no prompt-cache reshaping, no sources on ordinary replies.

**Decisions**
- Deferred only for ordinary origins (item boundary: never deferred in Solo).
- `default` topic counts as ordinary origin; incognito origins get no special refusal in this item (inheritance is FT336's question).
- Origin-thread-of-thread via API/store refused (no chains invariant), not only via tool registration.
- Keep `startSoloThread` name and `solo_thread` trigger/record names to avoid churn; comments generalised.
- Summary delivery reuses Solo's record mechanism; no waking/steering of a mid-run origin.

**Checking**: Go tests \mdash  ownertools (deferred flag, own-topic refusal, OriginTopicID in request, work-thread caller), store (ordinary/missing/work-thread/reserved origins for thread+coder topics, TopicIsWorkThread vs TopicStartedFromSolo, record preservation on clear in ordinary topic, reconcile posts summary to ordinary origin), consolecmd integration via solo fake provider (ordinary dispatch via tool_search -> thread runs -> card+summary in origin; thread run tool list lacks work_thread; role/profile from ordinary origin; Solo unchanged). Web: nsh check + scripts/test.sh (factory test does not run these). Factory test: gofmt clean, go vet, go test ./....

## factory · 2026-12-23 09:52

Built on `factory/FT334-work-thread-from-ordinary-topics` at `edbbe0638` (`feat(console): let ordinary topics start work threads`), from `origin/master` `12640ace3`.

What was built:
- Ordinary owner topics (no `started_from`) now get `work_thread`: deferred when `tools.tool_search.enabled` is on (found with `tool_search`), listed when it is off; `ownerToolsPromptBlock` tells an eligible ordinary run it exists and when to use it. Solo keeps it always listed, unchanged. Work-thread runs get no registration and no prompt sentence, and the tool itself refuses a work-thread/deleted/reserved caller; `work_thread` with `topic_id` equal to the caller's own topic is refused. TODO/Awareness/Agent Link, channel, subtask and codemode refusals are unchanged.
- `started_from` now records the origin topic id (was only `_solo`). The store validates an origin atomically at topic creation (Solo, `default`, or an existing non-deleted ordinary topic; a work thread, a missing/deleted topic and Awareness/TODO/Agent Link topics are refused), and `SubmitTask` uses the same validation. `TopicIsWorkThread` (any `started_from`) now drives role prompt/model profile and source classification; `TopicStartedFromSolo` stays for Solo-only consumers. Old records without an origin field read as Solo.
- Cards and summaries reuse Solo's machinery in the origin topic: `SoloThread.OriginTopicID` on the record, card/participant/summary writes and the restart catch-up (`AllThreadRecords`) resolve the origin topic. Delivery: the card/summary are finished tasks in the origin topic (live updates while it is open, history for its next run); a mid-run origin is not steered and reads them from its next message, same as Solo today.

Decisions: deferred only for ordinary origins (never in Solo); `default` counts as an ordinary origin; incognito origins get no special refusal in this item (that is FT336's question); the no-chains rule is enforced in the store as well as at registration; `startSoloThread`/`solo_thread` names kept.

Installs: none.

Tests: factory test (`gofmt` clean, `go vet ./...`, `go test ./...`) passes, re-run by the manager in the worktree. Web: `nsh check` passes; `web/console-nsh/scripts/test.sh` passes (260 files, 0 failed; two files passed on the script's built-in retry after parallel contention). New/updated tests cover registration per kind of run, deferred vs listed, origin validation, own-topic and work-thread refusals, role/model from an ordinary origin, and card+summary in an ordinary origin topic.

Not checked: live end-to-end runs against real LLM providers and manual desktop/Android visual inspection were not run. The Console UI changed (topic-list mark for ordinary-origin threads, live card polling in any open topic) and was covered by the web test suite, not by eye.

Written outside the worktree: `/tmp/tmp.dZNFcUTI6q` (the web test script's own output log).

## factory · review · 2026-12-23 10:04
head: d1549794f52803edac62ee7fbec64633a07272df
verdict: pass
notes:
- [P3] docs/configuration.md:319: role configuration still mentions only Solo's `work_thread`; ordinary-topic threads can also take a role, so the configuration doc should match actual behaviour.
- [P3] cmd/mistermorph/consolecmd/solo_test.go:714: new test verifies the summary is written to the ordinary origin topic but does not verify the next model request actually includes the summary; current history-loading code supports it, coverage gap only.

Conflict with `master` resolved before review: merged `origin/master` (92b976ee1, docs restructure) into the branch and pushed d1549794f. Conflicts in docs/agents.md → docs/arch/agents.md, docs/tools.md and docs/console.md resolved keeping master's new structure and FT334's ordinary-topic text. Tests after merge: factory test (gofmt clean, go vet, go test ./...) passes (re-run by manager); `nsh check` passes; `web/console-nsh/scripts/test.sh` passes (260 files, 0 failed). No installs. Not checked: live LLM end-to-end, desktop/mobile visual inspection, end-to-end next-request inclusion of the summary (see P3 above).

## factory · 2026-12-23 14:55
Merged into `master` at `d31a681a` (shipped without a version tag per owner request). Linked issues/PRs: none. Remote branch `factory/FT334-work-thread-from-ordinary-topics` kept ( not enabled).
