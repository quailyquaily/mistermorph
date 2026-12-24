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
