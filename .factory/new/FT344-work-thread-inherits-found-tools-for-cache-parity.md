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
