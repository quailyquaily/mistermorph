---
branch: factory/FT326-work-thread-model-profile
round: 1
---
# Let `work_thread` start a thread on a model profile the agent names

## lyric · 2026-12-19 20:50
A Solo run can start a work thread with `work_thread` (`internal/ownertools/threads.go`), but it cannot say which model the thread runs on. The tool takes `title`, `task`, `workspace`, `topic_id`, `role` and `coder`, and refuses any other parameter. A thread's model is today decided only indirectly: by its role's `model_profile` when the avatars are on a role set (`threadRoleModelProfile` in `cmd/mistermorph/consolecmd/roles.go`), or by the coding CLI when `coder` is set. With the avatars on a name set, every thread runs on the default main-loop model. `spawn` already lets the agent name a profile for a sub-agent (`model_profile`, with `list_model_profiles` to see them); give `work_thread` the same, so a Solo on a large model can hand long, simple work to a thread on a cheaper one, or the other way round.

This is not built yet. Read the code first; where this item gives a default, it is a default chosen from reading the source, not a description of existing behavior. If the code makes a default wrong or unsafe, stop and ask with the evidence instead of guessing.

### Expected behavior
- **The parameter.** `work_thread` takes an optional `model_profile`: the name of one of `llm.profiles`, as `spawn`'s `model_profile` is. Left out, a thread runs on what it runs on today. There is no `model` parameter: a call that gives one is refused as `spawn` refuses it, pointing at `model_profile`.
- **Knowing the names.** A Solo run that has `work_thread` can also call `list_model_profiles`, and that tool's description and the `[[ Subtasks ]]` prompt block (`agent/model_profiles_tool.go`) name `work_thread`'s `model_profile` beside `spawn`'s. If a Solo run does not have `list_model_profiles` today, give it one; do not write the profile names into `work_thread`'s schema.
- **A profile that cannot be used fails the call.** A name the config does not have, or a profile that cannot do text, fails the call before anything is created: no topic, no task, no thread card. The error lists the profile names that can be used. This differs on purpose from a role's unavailable `model_profile`, which falls back with a warning: a role is stored configuration that can go stale, while this is a choice made in the call.
- **It belongs to the thread.** The profile is stored with the thread's topic, and every later task in that topic that names no profile of its own runs on it: a follow-up the owner sends from the Console, and more work given with `topic_id`. It survives a restart of the runtime.
- **Order of precedence** for a task in a work thread, first that applies: the task's own profile (the composer's choice); the thread's assigned profile; its role's `model_profile`; the default route. Topics that are not work threads are unchanged.
- **With `role`.** Both may be given. The role still gives the thread its prompt and name; the assigned profile replaces only the role's `model_profile`.
- **With `coder`.** `model_profile` together with `coder` is refused: the CLI runs its own model.
- **With `topic_id` (default).** An existing thread keeps the profile it has. A call that continues a thread and gives a `model_profile` different from the thread's is refused with an error that names the thread's profile (as a `coder` that does not match is refused by `checkThreadTopic`); the same name, or none, is accepted. A thread that had no assigned profile cannot be given one this way.
- **A stored profile that later goes away.** When the config no longer has a thread's assigned profile, or it can no longer do text, the thread's tasks run on what they would have run on without it (the role's profile, else the default), and a warning is logged, as `threadRoleModelProfile` does for a role's.
- **What the owner sees.** The call's result names the profile the thread runs on. The thread's card in Solo shows it, in the way the card already shows such facts about a thread (its helper's name, its coder); add no new kind of element to the card for it. If the card has no fitting place, stop and ask with a screenshot instead of inventing one.
- **Approvals, guard, incognito and usage** work as for any task on a named profile: the admitted route is resolved from the assigned profile (`resolveConsoleAdmittedRoute`), and usage is recorded against the model that ran.
- **Out of scope:** changing a thread's profile after it started; a config key that limits which profiles threads may use; `spawn` and `coder`; heartbeat, job and webhook topics.

### Descriptions and docs
- `work_thread`'s description and schema say what `model_profile` is for (a different model for the whole thread, cheaper or stronger than Solo's), that it holds for the thread's later tasks, that it cannot be combined with `coder`, and that a continued thread keeps its own.
- `docs/agents.md`: the roles table's row for a Solo work thread, and the text around it, give the precedence above. `docs/tools.md` (or wherever `work_thread` is described): the new parameter. English only.

### Acceptance checks
- Table-driven tests of `work_thread`: a valid profile reaches the `ThreadRequest`; an unknown profile and one without the text ability fail with the usable names and start nothing; `model` is refused; `model_profile` with `coder` is refused; `topic_id` with the thread's own profile or none is accepted and with another is refused.
- Tests of the Console runtime: a new thread's first task and a later task with no profile both run on the assigned profile; a task that names its own profile runs on that one; the assigned profile wins over the role's `model_profile`, and the role's prompt is still used; a thread without one behaves as before; the assigned profile is still there after the store is reopened; a profile removed from the config falls back and warns.
- A test that a Solo run with `work_thread` is offered `list_model_profiles`.
- The thread card: a test of what it shows where such tests exist, the Console's checks and tests as the repository's rules say, and a screenshot of a card with a profile in the build note.
- The repository's configured tests pass.

## factory · plan · 2026-12-20 08:45
Behaviour:
1. Solo calls `work_thread` with optional `model_profile`. `model` refused pointing at `model_profile`; `model_profile` with `coder` refused.
2. New thread: profile checked (exists, has text, not Evaluate-only) before anything is created. Unknown/non-text fail with usable names; no topic, task or card.
3. On success stored on thread topic; first task runs on it; result and Solo card carry `model_profile`.
4. Later tasks in topic with no own profile (Console follow-up, `topic_id` continuation, after restart) run on it. Task's own profile wins for that task only.
5. With `topic_id`: none or thread's own accepted; different refused naming thread's profile; thread with none, or direct-coder thread, cannot be given one.
6. Stored profile later removed/non-text: fall back to role's, else default; `console_thread_model_profile_unavailable` logged.
7. Omitted: behaviour as before.

Design: thread topic owns profile (`TopicInfo.ModelProfile`, written once at creation, persisted with topic; store clears it for reserved/coder topics). Precedence resolved in one place at task accept: own, then `threadModelProfile` (assigned, else role's), then default route. Resolved name goes into `job.LLMProfile`, so admission (`resolveConsoleAdmittedRoute`), approvals, guard, incognito and usage follow existing named-profile path; resumed task re-resolves from stored `job.LLMProfile`. Validation twice: tool and `startSoloThread` before topic creation. Fallback per task, so restoring config restores thread. No mutation path after creation.

Scope: in — parameter, `list_model_profiles` for runs with `work_thread`, topic persistence, precedence, card/result field, docs. Out/untouched — changing profile after start, allowlist config, `spawn`/`coder`, heartbeat/job/webhook, config keys (no `config.example.yaml` change).

Decisions: `default` accepted as profile name as `spawn` accepts it (thread assigned `default` overrides role's). Result/card show profile actually run on (`job.LLMProfile`) — role thread with no assignment shows role's; after fallback shows fallback not stale name. Card shows icon plus mono text on workspace line, same element kind as workspace fact (`ChatSoloThread.tsx:195-214`); screenshots below if owner wants to overrule placement. Guidance is `[[ Subtask Model Profiles ]]` block in `agent/model_profiles_tool.go`; spawn-only `[[ Subtasks ]]` unchanged.

Checking: tool table test `internal/ownertools/threads_test.go:262`; runtime `cmd/mistermorph/consolecmd/thread_model_profile_test.go:89,195,234,352,383,412`; store reopen `internal/daemonruntime/console_solo_test.go`; validation `internal/llmutil/subagent_profiles_test.go`; `list_model_profiles` offering `agent/subtask_model_profile_test.go`, `internal/channelruntime/taskruntime/subtask_profile_test.go`; card tests listed in build note; manual Chrome screenshots.

Note: this plan is recorded at build completion. The build was resumed from a stopped run (5 commits already in worktree, no plan/board note from that run); coder audit + 2 follow-up commits completed it, then master moved (nsh 0.10.1 etc.) and was merged cleanly (faa8e4df). No earlier plan existed to contradict.

## factory · 2026-12-20 08:45
Built and pushed `faa8e4df` on `factory/FT326-work-thread-model-profile` (7 FT326 commits + merge of origin/master 6540298e; FT326-only diff: 33 files, no `never` paths). Resumed stopped build: original 5 commits (077f3d74 profiles/tool offering, 69eae1d6 topic persistence+parameter, c93613c6 Console routing+card emit, bfd3815e card UI, 50a93f48 docs) audited against all 14 acceptance points; follow-ups: 91b88529 restored role `model_profile` check to master's (earlier commit had widened it to Evaluate-only — roles outside item scope), 3521f837 added `startSoloThread` refusal test. No design rework, no stop-and-ask deviation found.

Decisions taken (see plan): `default` as assignable name; card/result show actually-run profile; card placement on workspace line.

Installs: nsh 0.8.0 tarball unpacked privately under run TMPDIR (sha256 verified) for pre-merge Console checks — not linked into ~/.local/bin, superseded by merged master's nsh 0.10.1. No repo-pinned dependency changes.

Tests: Go gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (manager reran: exit 0; coder final merged tree: 182 packages ok). `nsh check` passes on nsh 0.10.1. Console `web/console-nsh/scripts/test.sh`: 252 files, 1 failed — `tests/chat-solo-mode.test.tsx`: "a phone coming back to Solo keeps the panel as shut also when it was not open" and "Android's Back from a thread clears the panel too". Same 2 failures reproduce on unmodified base (coder export of d40aea6 solo-mode log; also present before FT326 commits), so not branch-caused; review must see the non-green Console suite. One `artifact-preview` failure passed on rerun (flake). Manager targeted rerun after merge: ownertools/consolecmd/daemonruntime/llmutil/agent all ok.

Screenshots (Chrome fixture, run artifacts not in repo): $TMPDIR/shots/card-desktop-profile-v2.png, card-desktop-profile-avatar-v2.png, card-phone-profile-v2.png, card-phone-profile-avatar-v2.png (v1 set from pre-merge tree also retained). UI was looked at via fixture screenshots, not a live Console with a real model.

Not checked: live Console with real model; usage DB read directly (verified via task Model/LLMProfile + provider-request assertions and code path); Android/desktop shells; mono font in fixture (fallback sans). Written outside worktree/TMPDIR: none reported by coder (/tmp delta this run: none new).

Moved new/ → review/, round 1.

## factory · review · 2026-12-20 08:57
head: faa8e4df9fdf0f5c7c59abb05ab738d203a8871b
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/local_runtime_bus.go:144: Console auto-refill (web/console-nsh/pages/chat/chatController.ts:3921, lib/core/chat-llm-profiles.js:59) restores the last task's profile as an explicit llm_profile on a follow-up the user did not choose, so a thread-assigned profile that later loses text ability is silently reused instead of the required fallback (role's, else default) with a `console_thread_model_profile_unavailable` warning; a follow-up with no explicit profile must still go through thread-profile fallback validation. Reproduced by reviewer via UI+Go overlay tests; needs config-capability change plus auto-refill together, so P2 not P1.
- [P2] internal/channelruntime/taskruntime/runtime.go:868: single-candidate configs (spawn off, only `default`) get work_thread without list_model_profiles, because ModelProfileLister (subtask_profiles.go:41) keeps the pre-existing single-candidate omission; the request says a Solo run that has work_thread can also call list_model_profiles. Low impact (no choice with one candidate). Multi-candidate Solo with spawn off does get the tool.

Reviewer (Codex, read-only) checked all acceptance points: two-layer refusal before creation with usable names, model/coder refusals, topic_id same/none/different/unassigned, precedence own>assigned>role>default with role prompt kept, persistence/reopen, removed-profile fallback+warning and restoration, `default` overriding role, Evaluate-only consistency with spawn, card/result showing actually-run profile on workspace line (icon+mono, no new element kind), docs, never-paths untouched, 91b88529 role check restored to master.

Tests (reviewer reran, throwaway HOME/TMPDIR): Go gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass (182 packages ok); `nsh check` pass (nsh 0.10.1); Console `scripts/test.sh` 252 files, 1 failed file — tests/chat-solo-mode.test.tsx 2 tests ("a phone coming back to Solo keeps the panel as shut also when it was not open", "Android's Back from a thread clears the panel too") reproduce identically on origin/master (13/15 both), file untouched by branch: base failure, notes only. artifact-preview passed this run. `git diff --check` clean. Installs: none non-pinned. Not checked live: real Console/model call, approvals/guard/usage end-to-end (code path + existing tests checked). /tmp symlinks created by Console scripts were auto-removed; no residual outside paths.

Moved review/ → ready/.

## factory · 2026-12-20 10:05
Scheduled ship did not merge this item: merging `factory/FT326-work-thread-model-profile` into `master` (6540298ea, after FT324 merge 12411dd30) conflicts in `agent/engine_tools.go` (both sides change `registerEngineTools`: FT324 sets `spawnDeps.MaxConcurrency, coderDeps.MaxConcurrency = limit, limit`; FT326 introduces `spawnActive` for `list_model_profiles`/`work_thread` gating). Merge aborted, base reset to FT324 merge only; FT324 shipped as `v0.3.204`. Next review merges `master` into the branch and fixes it.
Moved ready/ → review/.

## factory · review · 2026-12-20 10:41
head: e95f9fbd94e7325aafcad89c07118b437498e713
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/local_runtime_bus.go:144: Console auto-refill (web/console-nsh/pages/chat/chatController.ts:3921, lib/core/chat-llm-profiles.js:59) restores the last task's profile as an explicit llm_profile on a follow-up the user did not choose, so a thread-assigned profile that later loses text ability is silently reused instead of the required fallback (role's, else default) with a `console_thread_model_profile_unavailable` warning; a follow-up with no explicit profile must still go through thread-profile fallback validation. Needs config-capability change plus auto-refill together, so P2 not P1.
- [P2] internal/channelruntime/taskruntime/runtime.go:868: single-candidate configs (spawn off, only `default`) get work_thread without list_model_profiles, because ModelProfileLister (subtask_profiles.go:41) keeps the pre-existing single-candidate omission; the request says a Solo run that has work_thread can also call list_model_profiles. Low impact (no choice with one candidate).

Re-review after ship sent this back (2026-12-20 10:05) for the agent/engine_tools.go conflict with master. Manager merged origin/master (12411dd30) via coder: commit e95f9fbd9, pushed; resolution keeps FT324 spawnDeps/coderDeps MaxConcurrency wiring and FT326 spawnActive gating (list_model_profiles when spawnActive || hasWork_thread). Verified diff origin/master...HEAD touches no never paths; manager reran gofmt/vet targeted + agent/ownertools tests pass.

Reviewer (Codex, read-only) on new head: merge resolution preserves both intents (agent/engine_tools.go:92-107), all prior acceptance points still hold, no merge regression, prior P2s unchanged in severity. Tests: Go gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass (182 packages ok); `nsh check` pass; Console `web/console-nsh/scripts/test.sh` 252 files, 1 failed — tests/chat-solo-mode.test.tsx:190,199 same 2 known base failures (13/15), no branch-added failures; solo.test.mjs 5/5; `git diff --check` clean. Installs: none non-pinned. Not checked: real model call, approvals/guard end-to-end, usage DB, native clients, build screenshots; master not rerun this round (base attribution from prior round's reproduction and identical failures here).

Moved review/ → ready/.

## factory · 2026-12-20 22:31
Shipped to `master` in merge commit `262d8c3092a46595363443eb34623b5e7a6e5db3`, tag `v0.3.205`. No linked issues or PRs to close. Branch retained (clean not configured). Go format, vet and full Go tests passed; `nsh check`, the three changed Console test files and the Solo node tests passed. Earlier review recorded two P2 findings and two pre-existing failures in the full Console suite; that full suite was not rerun for this ship.
