---
branch: factory/FT345-work-thread-model-profile-inherits-origin-topic-profile
round: 1
---
# Work thread model_profile resolution inherits the current origin turn/topic profile before falling back to the global default

## lyric · 2026-12-24 16:13

Today, when starting a new model-backed work thread (`cmd/mistermorph/consolecmd/solo.go`, `cmd/mistermorph/consolecmd/roles.go`, `cmd/mistermorph/consolecmd/local_runtime_bus.go`), its effective `model_profile` is chosen using only three tiers:

1. Explicit `model_profile` passed to `work_thread`;
2. `role.ModelProfile` of the thread's assigned `role` (`req.Role`);
3. The runtime's global default `main_loop` route (`Settings` default / `/models set`).

### Problem

When the user selects a non-default LLM profile in the Console chat composer for the current conversation/turn (which sends `SubmitTaskRequest.LLMProfile` -> `job.LLMProfile`, without mutating global `Settings` or `/models set`), or starts a work thread from a topic already bound to a specific `ModelProfile`:

1. The parent turn executes on the composer-selected profile (e.g. `meta`), so `originSnap.Route` is `meta`.
2. When the model calls `work_thread(task="...")`, it is unaware that `meta` came from a per-turn/per-topic selection rather than the global default, so it omits `model_profile`.
3. `startSoloThreadWithOrigin` calls `resolveTaskAdmissionRoute(generation, req.Task, "", "", topicID, preTaskID)` with `requestedProfile = ""`, which falls straight through to the global default profile (e.g. `default` / `openai_codex`).
4. As a result, the spawned work thread unexpectedly runs on the wrong model instead of the current conversation's profile, **and** `sameWorkThreadRoute` returns `false`, silently discarding `work_thread_prefix` context inheritance and losing ~90% KV cache reuse.
5. Similarly, when `acceptTaskWithOptions` (`cmd/mistermorph/consolecmd/local_runtime_bus.go`) creates a new non-coder work thread directly via `SubmitTaskRequest.StartedFrom != ""` with `llm_profile` set, `CreateThreadTopicWithRole` does not persist `llmProfile` onto `TopicInfo.ModelProfile`, causing Turn 2 in that thread to revert to the global default profile.

### Required 4-tier priority for new model-backed work threads

Resolve and persist a new model-backed work thread's profile in strict 4-tier priority order:

1. **Tier 1 — Explicit `work_thread.model_profile`:**
   - When `req.ModelProfile != ""`, validate via `validateThreadModelProfile` (returning an error if invalid, as today) and store it on the thread topic via `CreateThreadTopicWithModelProfile`.
2. **Tier 2 — Role's `model_profile` (`req.Role`):**
   - When `req.ModelProfile == ""` and `req.Role != ""` resolves to a role with a configured `model_profile`:
     - Keep existing direct-coder role handling unchanged when `agent.RoleProfileCoder` matches.
     - When the role names a usable text-capable LLM profile, Tier 2 wins over Tier 3. Do **not** stamp Tier 3's profile onto `TopicInfo.ModelProfile` in this case, because `threadAssignedModelProfile` takes precedence over `threadRoleModelProfile`. (If the role's configured `model_profile` is unavailable/invalid in current config, log the existing warning and allow fallback to Tier 3 -> Tier 4.)
3. **Tier 3 — Current origin turn / origin topic's profile (New):**
   - When neither Tier 1 nor Tier 2 selected a usable profile, check the origin context:
     - First, the calling run's explicit `job.LLMProfile` carried on `originSnap` (including when `work_thread` is called from a prefix-inheriting steer run bound to that calling run);
     - Second, if empty (or `originSnap == nil`), the origin topic's stored `TopicInfo.ModelProfile` when `originTopicID` has one.
   - Validate the candidate with `validateThreadModelProfile`:
     - If valid, persist it onto the new work thread's `TopicInfo.ModelProfile` (`CreateThreadTopicWithModelProfile`) so **both** Turn 1 (admission route, `sameWorkThreadRoute` prefix & found-tools inheritance, `SoloThread` card `ModelProfile`, and `ThreadStarted.ModelProfile`) **and** all subsequent follow-up turns inside that work thread (`threadAssignedModelProfile`) stay pinned to that profile.
     - If the inherited candidate profile is no longer valid/text-capable in the current config, log a warning and fall through cleanly to Tier 4 without failing `work_thread`.
   - Also update `acceptTaskWithOptions` (`cmd/mistermorph/consolecmd/local_runtime_bus.go`) when `topicID == ""` and `startedFrom != ""` (non-coder) so an explicit `llmProfile` on the submission is saved via `CreateThreadTopicWithModelProfile(topicTitle, startedFrom, "", llmProfile)` (or falls back to the origin topic's `ModelProfile` when `llmProfile == ""`).
4. **Tier 4 — Global default `main_loop` route:**
   - When Tiers 1–3 all yield `""`, leave `TopicInfo.ModelProfile` empty and resolve via the runtime's default `main_loop` route as today.

Continuing an existing thread (`req.TopicID != ""`) keeps existing validation and profile resolution rules unchanged. Update tool descriptions/docs only where `work_thread` documents its `model_profile` fallback order (`internal/ownertools/threads.go`, `docs/tools.md`, `web/vitepress/docs/guide/built-in-tools.md`).

### Tests

Add tests in `cmd/mistermorph/consolecmd/thread_model_profile_test.go` and `cmd/mistermorph/consolecmd/work_thread_inheritance_test.go` covering:
- Parent turn in Solo and in an ordinary topic submitted with `LLMProfile: "alt"` (while global default is `"default"`) calls `work_thread` without `model_profile`: new thread runs Turn 1 on `"alt"`, inherits `work_thread_prefix` (`inherited == true`), records `ModelProfile: "alt"` on the topic and thread card, and runs Turn 2 (submitted with empty `LLMProfile`) on `"alt"`.
- Precedence checks: explicit `work_thread(model_profile="explicit")` overrides parent `LLMProfile: "alt"`; `work_thread(role="researcher")` where `researcher` binds `model_profile: "role_prof"` overrides parent `LLMProfile: "alt"`; `work_thread(role="plain_role")` where `plain_role` has empty `model_profile` inherits parent `LLMProfile: "alt"`.
- Direct `POST /tasks` submission with `StartedFrom` and `LLMProfile: "alt"` persists `ModelProfile: "alt"` on the created thread topic so Turn 2 keeps `"alt"`.

## factory · plan · 2026-12-24 16:46

**Behaviour.** A new model-backed work thread resolves its profile once, when its topic is created: (1) the call's `model_profile`, validated, an error when unusable; (2) its role's profile when the config can run it as a text profile; (3) the profile the calling run was submitted with, else the origin topic's stored `model_profile`; (4) the default `main_loop` route. Steps 1 and 3 store the profile on the thread's topic; step 2 stores nothing, so the thread keeps following its role. An inherited profile, or a role profile, that the config can no longer run is skipped with a warning and the next step applies; `work_thread` does not fail for it. Continuing a thread (`topic_id`) and direct coder threads are unchanged.

**Design.** The calling run's profile travels on `workThreadOriginSnapshot.LLMProfile`. The snapshot is now made for every Solo or work-thread-eligible run, and carries a context prefix only when the run's context can be inherited (not incognito, checkpoint readable), so the profile reaches the thread either way while the prefix guard is as before. The stored topic profile is the single source for the thread's later tasks (`threadAssignedModelProfile`), and for turn 1's admission route, so the route check that decides context inheritance sees the inherited profile. `acceptTaskWithOptions` resolves the profile of a `started_from` submission before the route is admitted, and stores it on the topic it creates.

**Scope.** `cmd/mistermorph/consolecmd` (`solo.go`, `roles.go`, `local_runtime.go`, `local_runtime_bus.go`), the `work_thread` description (`internal/ownertools/threads.go`), `docs/tools.md`, `web/vitepress/docs/guide/built-in-tools.md`. Left out: inheriting tools found with `tool_search` (FT344).

**Decisions.** An incognito calling run hands over its profile too (never its context). When the calling run's profile is unusable, the origin topic's stored profile is not tried in its place: one candidate, then the default route. A `POST /tasks` thread stores the submitted `llm_profile` as given, as the route admission accepted it.

**Checking.** Tests for Solo and ordinary-topic origins, the precedence of the four steps, an unavailable role profile, an unusable inherited profile, and the `POST /tasks` path.

## factory · 2026-12-24 16:46

Built on `factory/FT345-work-thread-model-profile-inherits-origin-topic-profile` (41a427fb), in the owner's checkout at the owner's request, and moved from `backlog/` to `review/` on the owner's word.

- `startSoloThreadWithOrigin` picks the new thread's stored profile in the four-step order; `inheritedThreadModelProfile` validates the calling run's or the origin topic's profile and warns (`console_thread_inherited_model_profile_unavailable`) when it cannot be used.
- `usableRoleModelProfile` is the one check of a role's profile, used before the topic exists and by `threadRoleModelProfile` after.
- `acceptTaskWithOptions` stores the profile of a `started_from` submission with `CreateThreadTopicWithModelProfile`.
- New tests: `TestWorkThreadInheritsCallingRunProfileAndPrefix` (Solo, ordinary topic), `TestWorkThreadModelProfilePrecedenceOverCallingRunProfile`, `TestWorkThreadUnavailableRoleProfileFallsToCallingRunProfile`, `TestStartSoloThreadSkipsUnusableInheritedProfile`, `TestBusStartedThreadKeepsSubmittedProfile`. With the inheritance switched off by hand, the first three fail.

Installs: none. Test: `gofmt -l`, `go vet` on the changed packages and `go test ./...` pass. Not checked: the origin topic's stored-profile fallback has no test of its own, since no origin topic can hold a stored profile today (only work threads are given one, and they cannot start threads); a `work_thread` call from a steer run is covered by the shared snapshot, not by a test of its own. No UI changed.

## factory · review · 2026-12-24 16:53
head: 41a427fbc9761e7ffe5429a58bc231819c529411
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/roles.go:194: a role profile pointing at an Evaluate-only TypeSafe model with no declared abilities is treated as a usable text profile, blocking Tier 3 inheritance, then chat client creation fails; the usable-profile check must also reject EvaluateOnly routes. Pre-existing validation gap on base that this branch's new Tier 2 check reuses.
- [P3] docs/tools.md:531: docs describe inheriting the calling run's model profile together with its context; incognito runs and unreadable checkpoints inherit the profile only, not the context.
Test: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass (reviewer run; manager verified gofmt and `git diff --check`, worktree clean, head unchanged). Installs: none. Not checked: origin-topic stored-profile fallback, steer and incognito end-to-end profile inheritance (static review only, as in the build report).

## factory · 2026-12-24 18:38
Shipped on the owner's word: merged into `master` as 918f545c. No tag, as the owner asked; the owner tests locally first. Item tests pass. Linked issues/PRs: none. Branch not deleted.
