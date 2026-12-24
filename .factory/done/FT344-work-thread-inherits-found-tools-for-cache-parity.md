---
branch: factory/FT344-work-thread-inherits-found-tools-for-cache-parity
round: 1
---
# Work threads inherit the origin conversation's discovered tool_search tools to preserve Token-0 prompt cache hits

## lyric · 2026-12-24 16:13

Empirical prompt-cache testing on Console work threads (related to issue #109) showed that when an origin topic (Solo `_solo` or an ordinary Console topic) has never run `tool_search`, a newly spawned model-backed `work_thread` on the same model route achieves ~90% KV cache hit on Turn 1 Step 1 (`Tools + System + inherited history` all hit). However, as soon as the origin topic has ever invoked `tool_search` even once, the spawned work thread's Turn 1 Step 1 cache hit drops from ~90% to **0.0%**.

### Root cause

1. When `tools.tool_search.enabled` is on, `taskruntime.Runtime.prepareRun` (`internal/channelruntime/taskruntime/runtime.go`) loads per-conversation `found_tools.json` via `contextcheckpoint.LoadFoundTools(checkpointRoot, conversationKey)` and passes those tool names into `ToolSearchOption` as initially visible tools. Additionally, during an active `agent.Engine` run, any `tool_search` call unlocks matching deferred tools into that run's visible `Tools` schema slice for subsequent steps of the same turn before `saveFoundTools` persists them at the end of the turn.
2. When `startSoloThreadWithOrigin` (`cmd/mistermorph/consolecmd/solo.go`) creates a new model-backed work thread on the same route (`sameWorkThreadRoute == true`), `persistInheritedWorkThreadPrefix` seeds the thread's `work_thread_prefix.json` (and any origin checkpoint), **but leaves the new thread's `found_tools.json` empty**.
3. Because `Tools` sits at **Token 0** of every LLM request (ahead of `System` and `Messages`, and is also hashed into `derivedPromptCacheKey` on `openai`, `openai_resp`, and `azure`), any difference between the origin run's visible `Tools` slice (e.g. 23 tools in `_solo`) and the spawned thread's visible `Tools` slice (18 default tools) breaks the KV cache right at Token 0, invalidating the entire system prompt and inherited history prefix.

### Required changes

1. **Capture the origin run's active `tool_search` found tools on `workThreadOriginSnapshot`:**
   - Include both:
     - the origin conversation's persisted `found_tools.json` loaded at run preparation (`contextcheckpoint.LoadFoundTools`), and
     - any deferred tools newly discovered via `tool_search` earlier in the **same** calling run before `work_thread` was executed (for example when Step 0 ran `tool_search` and Step 1 called `work_thread`, so the parent's cached prefix on Step 1+ already includes those newly unlocked tools).
   - When `work_thread` is invoked from a prefix-inheriting steer run (`FT337`), the steer run shares the active main run's initial visible tool set (and steer-local `tool_search` discoveries are not persisted to the origin conversation); inherit the origin snapshot's initial found tools that match the active main run's cached prefix.

2. **Seed `found_tools.json` for newly created, prefix-inheriting work threads:**
   - In `persistInheritedWorkThreadPrefix` (or alongside it in `startSoloThreadWithOrigin` when `!continued && !isDirectCoder && inherited`), persist the origin snapshot's active found tools to `threadConversationKey` via `contextcheckpoint.SaveFoundTools` (respecting `contextcheckpoint.MaxFoundTools`, preserving recency order).
   - Do **not** copy or overwrite `found_tools.json` when:
     - continuing an existing work thread (`continued == true`),
     - starting a direct coding-CLI thread (`coder != ""`),
     - running from an incognito origin topic, or
     - routing the work thread to a different model/provider/endpoint (`sameWorkThreadRoute == false`).
   - On failure/rollback (if seeding fails or task admission fails after creating the thread topic), ensure `contextcheckpoint.Reset` cleans up the thread's `found_tools.json` together with `work_thread_prefix.json` and any seeded checkpoint.

3. **Tests (`cmd/mistermorph/consolecmd/work_thread_inheritance_test.go`):**
   - Origin topic (both `_solo` and an ordinary topic) with persisted `found_tools.json` entries (e.g. `topic_read`, `config_set`, `send_file`, `contacts_send`) spawns a `work_thread` on the same route: assert the spawned thread's Turn 1 Step 1 `llm.Request.Tools` slice is **byte-for-byte identical** to the parent run's `llm.Request.Tools` slice, and remains stable on Turn 2 of the spawned thread.
   - Same-turn discovery: parent run calls `tool_search` on Step 0 (unlocking a deferred tool) and calls `work_thread` on Step 1 -> assert the spawned thread's Turn 1 Step 1 `llm.Request.Tools` matches parent Step 1's `llm.Request.Tools`.
   - Negative cases: cross-route `work_thread` (`model_profile` pointing to a different model/provider) starts with empty `found_tools.json`; continuing an existing thread (`topic_id` set) preserves that thread's own `found_tools.json` without overwriting it from the origin topic.

## factory · plan · 2026-12-24 16:48
Behaviour: a new model-backed work thread on the same route inherits the calling run's whole cached prefix including Token 0 (Tools). The thread's found_tools.json is seeded at work_thread call time with the tools the calling run's requests carry: same-run tool_search finds/uses first, then the origin conversation's persisted found_tools.json as loaded at run preparation. First thread request Tools and derived prompt cache key then match the calling request byte-for-byte; later thread turns keep the tools via its own found_tools.json.
Design: workThreadOriginSnapshot is captured before the engine runs, so the active set cannot be snapshot at run start (it would miss same-turn discoveries, and the origin file is only rewritten at turn end). Resolve at call time instead: a new agent.RunFoundTools(ctx) accessor over the run's tool-search state (reachable from the executing tool's ctx), merged in solo.go ahead of the origin's on-disk list, seeded through contextcheckpoint.SaveFoundTools (MaxFoundTools/recency) inside persistInheritedWorkThreadPrefix. A run on a borrowed prefix (steer runs) is marked in the engine and reports none of its own finds, so a steer-started thread takes the main run's saved list and not steer-local discoveries. Seeding failure goes through the existing warn + contextcheckpoint.Reset + origin-note fallback (Reset clears found_tools).
Scope: agent/engine.go, agent/tool_search.go, cmd/mistermorph/consolecmd/solo.go; corrected docs/arch/prompt.md and docs/arch/agents.md lines that stated found tools are not inherited; tests in work_thread_inheritance_test.go, steer_inherits_test.go, agent/tool_search_test.go (plus provider scripts in solo_test.go). Out of scope: FT345 model_profile tiers, config keys, Console UI.
Decisions: no new snapshot field (built too early; call-time resolution is the invariant); unreadable origin found_tools.json logs a warning and seeds the run's finds only; no tool search in the calling run seeds nothing. Remaining limits: one-run-only visible tools the run never called, and more than MaxFoundTools (20) carried over only most-recent-first truncated — both keep history inheritance but miss the cache, noted in docs/arch/prompt.md.
Checking: Solo and ordinary origins with persisted found tools -> thread Turn 1 Tools byte-identical to parent and stable on Turn 2 (the earlier 'no found-tools inheritance' test reversed); same-turn tool_search then work_thread -> thread matches parent step 2; cross-route model_profile -> empty; continued thread keeps its own list; steer-started thread gets saved list not steer finds; agent-level RunFoundTools including sidecar case. Full factory test command must pass.

## factory · 2026-12-24 16:48
Built on factory/FT344-work-thread-inherits-found-tools-for-cache-parity at 9d0a9e81e538ae74b5937eb5db2140111fe7d191.
What changed: agent.RunFoundTools(ctx) reports the calling run's found/used hidden tools most-recent-first (borrowed-prefix/steer runs report none of their own); persistInheritedWorkThreadPrefix now seeds the new thread's found_tools.json via SaveFoundTools (run finds ahead of the origin's persisted list, read at call time), only on the existing same-route, non-incognito, new-thread inheritance path, with the existing Reset fallback on failure. Tests: reversed TestWorkThreadDirectVisibilityAndFoundToolsInheritance (Solo/ordinary, Turn-2 stability, same-turn discovery, cross-route negative, continued-thread negative), new steer test (thread gets the task's saved list, not the steer run's find), new agent RunFoundTools test. Corrected two docs lines that said found tools are not inherited.
Decisions: see plan; installs: none.
Tests: factory test (gofmt clean, go vet ./..., go test ./...) passes — 178 packages ok, re-run by manager on the commit; targeted console WorkThread/Steer tests and agent ToolSearch/RunFoundTools tests pass.
Not checked: seeding-failure/admission-failure rollback has no test (code read only: Reset clears found_tools, deleteTopic calls Reset); MaxFoundTools overflow and unreadable-origin-file paths untested; no real-provider run, so actual cache-hit rate unmeasured. UI unchanged.

## factory · review · 2026-12-24 16:59
head: 9d0a9e81e538ae74b5937eb5db2140111fe7d191
verdict: pass
notes:
- [P2] cmd/mistermorph/consolecmd/solo.go:190: when the parent has already found all hidden tools and no other searchable MCP service remains, ToolSearchOption returns nil, RunFoundTools reports ok=false, and inheritance skips the persisted found_tools.json; the new thread still has hidden tools so it re-enables tool_search and its first request Tools differ from the parent's. Same-route inheritance must keep the calling request's actual tool set (see internal/channelruntime/taskruntime/tool_catalog.go:56 and :125). Cache-benefit limit on this edge, not a regression on the normal path.
- [P2] docs/arch/prompt.md:118: with plan_create enabled, a parent discovering plan_create via tool_search then calling work_thread passes the same Tools to the thread, but the thread rebuilds its system prompt from the inherited visible tools (agent/prompts/system.md:78 .HasPlanCreate branch) while the parent only rebuilt st.tools mid-run, so derivedPromptCacheKey (which hashes the system prompt) can still differ. Document this cache limit; plan_create is off by default.
- [P3] cmd/mistermorph/consolecmd/work_thread_inheritance_test.go:723: Tools comparison goes through canonicalJSON, which normalises object field order/whitespace, so it proves tool order, field content and cache-key equality but not strict raw-byte identity; compare json.RawMessage directly for a strict byte-for-byte assertion. Same normalisation at the prefix comparison near line 120.
- Tests: full factory test command passes on the reviewed head (gofmt clean, go vet ./..., go test ./...; 178 packages ok, no failures reproduced on base).
- Not checked: real-provider cache-hit rate; fault injection for seeding/admission/unreadable-origin paths (code-read: Reset clears found_tools, deleteTopic calls Reset); MaxFoundTools overflow at thread-integration level (existing TestFoundToolsKeepMostRecentAndClearOnReset covers store-level dedupe/cap/Reset); the two P2 cache edges above were not dynamically reproduced. Installs: none.

## factory · 2026-12-24 18:38
Shipped on the owner's word: merged into `master` as 723e5123. No tag, as the owner asked; the owner tests locally first. Item tests pass. Linked issues/PRs: none. Branch not deleted.
