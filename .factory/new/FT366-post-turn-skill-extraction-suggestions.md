# Skills: opt-in post-turn automatic skill extraction suggestion cards (`skills.auto_extract.enabled`)

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

When an agent solves a non-trivial multi-step workflow (debugging an environment quirk, composing CLI tools, running a domain procedure), that reusable procedural knowledge stays trapped in the topic's transcript unless the user manually asks to author a `SKILL.md`. At the same time, automatic background skill extraction spends LLM calls after tool-heavy turns and must **never** run silently without an explicit user toggle, nor write/overwrite `SKILL.md` files without explicit user review and confirmation.

### Required behaviour

#### 1. Configuration & Console Settings toggle (`skills.auto_extract.*`)

- Add configuration keys (documented in `assets/config/config.example.yaml` under `skills:`, defaulted in `internal/configdefaults/defaults.go`, registered in `internal/configsettings/fields.go`, `internal/configtools/catalog.go`, `internal/agentsettings/`, and `web/console-nsh/lib/core/config-field-groups.js`):
  - `skills.auto_extract.enabled` (`bool`, **default `false`** — strictly opt-in; also requires `skills.enabled == true`).
  - `skills.auto_extract.min_tool_calls` (`int`, default `5`, clamped `[2, 100]`).
- **Console Settings UI (`web/console-nsh/components/settings/SkillsPanel.tsx`)**:
  - Expose an explicit toggle switch **"Suggest reusable skills after complex tasks"** (`skills.auto_extract.enabled`, persisted via `GET /settings/agent/skills` & `PUT /settings/agent` alongside `skills.enabled`) so users can turn post-turn skill extraction suggestions on or off directly from **Settings -> Skills**.

#### 2. 5-layer post-turn eligibility gate & quiet backoff (`internal/skillextract/`, `cmd/mistermorph/consolecmd/local_runtime.go`)

Hook asynchronously after a Console task transitions to `TaskDone` (`handleTaskJob` in `cmd/mistermorph/consolecmd/local_runtime.go:2971-2986`, following the `maybeRefreshTopicTitle` background-worker pattern on `r.workersCtx` with `job.Generation.acquire()`), evaluating all 5 gates in order before making any LLM call:

1. **Feature enabled**: `skills.enabled && skills.auto_extract.enabled`.
2. **Interactive user topic only**: skip incognito topics (`r.store.TopicIncognito(topicID)`), quiet/cron/heartbeat/awareness topics (`daemonruntime.IsQuietTask`, `_awareness`, `cron:*`, `_cron_*`), and failed/canceled tasks.
3. **Cumulative tool-call floor**: total completed tool calls across the topic's active history (since latest `/clear`) must be `>= min_tool_calls` (default `5`).
4. **Doubling re-analysis cooldown**: track `last_analyzed_tool_calls` per topic in `agent.db` (`skill_suggestions` / topic metadata). If `last > 0`, require `total - last >= max(min_tool_calls, last)` (tool-call count must at least double and gain `>= min_tool_calls` before re-analyzing the same topic).
5. **Dismissal quiet backoff & per-topic mute**:
   - Dismissing a suggestion on a topic mutes further skill suggestions in that topic (until `/clear`).
   - Track consecutive global dismissals without an acceptance in `agent.db`: enforce a cross-topic quiet cooldown of `[1, 3, 7, 14, 30]` days for `1..5+` consecutive dismissals; accepting any suggestion resets the counter to `0`.

#### 3. Recency-weighted transcript condensation & 2-step LLM extraction pipeline

- **Text-capable lightweight LLM route**:
  - Resolve `llmutil.RoutePurposeDecision` first; **if** the configured `decision` profile is Evaluate-only (`typesafe` / lacks Chat text capability, see `providers/uniai/client.go:154-159`), automatically fall back to `llmutil.RoutePurposeMainLoop`. Record token usage in `usage.db` under scene `"console.skill_extract"`.
- **Recency-weighted input summary** (capped at `18,000` runes, redacted through `guard.Redactor` so secrets never enter a generated `SKILL.md`!):
  - Earlier turns before the last 8 items: condensed (`<= 300` runes per message + `[Tool: <name>]`, section cap `3,000` runes).
  - Latest 8 turn items: detailed (`<= 3,000` runes per user/assistant message + tool names, brief args/outcomes).
- **Step 1 — Worthiness & Dedup Analysis**:
  - Pass the condensed conversation + currently discovered skills (`- <id>: <description>` from `skills.Discover` + `LoadFrontmatter`) to a strict JSON analysis prompt:
    `{"worthy": bool, "skill_id": "kebab-case", "description": "...", "reasoning": "...", "existing_skill_to_update": "<id or null>"}`.
  - Reject one-off Q&A, trivial edits, project-private throwaway state, or patterns already covered by an existing skill with nothing new to add. If `!worthy`, stamp `last_analyzed_tool_calls = total` and exit quietly.
- **Step 2 — `SKILL.md` Draft Generation / Merge & Frontmatter Validation**:
  - If `existing_skill_to_update` matches a writable user skill under `<file_state_dir>/<skills.dir_name>/` (never overwrite bundled/read-only plugin skills!), load its existing `SKILL.md` and prompt the model to merge the new reusable guidance (`action: "update"`); otherwise generate a fresh `SKILL.md` (`action: "create"`).
  - Sanitize & validate frontmatter using `skills.ParseFrontmatter`: auto-quote top-level YAML scalar values containing unquoted `": "` (a common LLM YAML failure), verify `skill_id` matches `^[a-z0-9][a-z0-9-]{1,62}$` with zero path-traversal characters, and run `skillinstall` static safety checks (`audit` patterns for suspicious downloads/exfiltration). Drop the suggestion if validation fails.

#### 4. Interactive Console `SuggestedSkill` card & Accept / Edit / Dismiss API

- Persist pending/resolved suggestions in `agent.db` (`skill_suggestions` table keyed by `id`, linked to `topic_id` and `after_task_id`, holding `skill_id`, `name`, `description`, `content`, `action` `"create"|"update"`, `status` `"pending"|"accepted"|"dismissed"`, `created_at`) and push live notification over Console `/api/stream/ws`.
- **REST endpoints (`cmd/mistermorph/consolecmd/`)**:
  - `GET <api>/topics/{topic_id}/skill-suggestions` — returns active/recent suggestions for the topic.
  - `POST <api>/skill-suggestions/{id}/accept` (optional edited `{ content, skill_id }` body):
    1. Re-validates `skill_id` and `SKILL.md` frontmatter.
    2. Writes `<primary_skills_root>/<skill_id>/SKILL.md` atomically (keeping a backup byte slice on `"update"`), refreshes skill discovery (`skills.Discover` + `LoadFrontmatter`), and **rolls back** (deletes new dir or restores backup bytes) if the written skill fails to load cleanly!
    3. Enables `<skill_id>` in agent settings (`enableSkill` under `settingsWriteMu`), marks suggestion `"accepted"`, resets global dismissal backoff to `0`, and returns the saved skill metadata.
  - `POST <api>/skill-suggestions/{id}/dismiss`: marks suggestion `"dismissed"`, mutes the topic, increments global dismissal backoff, and broadcasts update.
- **Console Chat UI (`web/console-nsh/components/chat/`)**:
  - Render a compact, non-blocking **Suggested Skill** card below the completed turn (`"Create skill: <name>"` or `"Update skill: <name>"`, 1-line description, expandable `SKILL.md` preview/editor, **Save & Enable** primary button, and **Dismiss** button).

### Scope guard

- Never auto-write a `SKILL.md` to disk without an explicit user click on **Save & Enable** (`POST .../accept`).
- Never modify skills outside the primary writable user skills directory (`<file_state_dir>/<skills.dir_name>/`).

### Acceptance

- [ ] `skills.auto_extract.enabled` defaults to `false`, is documented in `assets/config/config.example.yaml`, and can be toggled in Console **Settings -> Skills** (`SkillsPanel.tsx`).
- [ ] When disabled (`false`), zero post-turn extraction LLM calls occur.
- [ ] When enabled (`true`), incognito/quiet/cron topics and topics below `min_tool_calls` are skipped, doubling tool-call cooldown prevents repeated checks, and consecutive dismissals apply per-topic mute + `1/3/7/14/30`-day global quiet backoff.
- [ ] Evaluate-only `decision` profiles (`typesafe`) cleanly fall back to `main_loop` without errors, and unquoted colons in generated YAML frontmatter are repaired and verified before surfacing a suggestion.
- [ ] Users can preview/edit, **Save & Enable** (atomically writing `<skills_dir>/<id>/SKILL.md` with load-verification rollback and enabling it), or **Dismiss** from the Console chat card.
- [ ] Go unit tests, `nsh check`, and `web/console-nsh/scripts/test.sh` pass.
