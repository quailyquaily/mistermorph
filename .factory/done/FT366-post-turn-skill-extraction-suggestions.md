---
branch: factory/FT366-post-turn-skill-extraction-suggestions
round: 3
---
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

## factory · plan · 2026-12-27 06:45
Behaviour:
- skills.auto_extract.enabled default false; also requires skills.enabled. min_tool_calls default 5 clamped [2,100]. Documented in config.example.yaml, defaults, settings fields/catalog, Console field groups, SkillsPanel toggle persisted via existing settings APIs.
- Disabled: zero post-turn extraction LLM calls. Enabled: after Console task reaches TaskDone for interactive user topic only, async on workersCtx with job.Generation, evaluate 5 gates in order: enabled; not incognito/quiet/cron/heartbeat/awareness and not failed/cancelled; cumulative tool calls since latest /clear >= min; doubling cooldown total-last >= max(min,last) if last>0; dismissal mute per topic + global consecutive-dismissal backoff [1,3,7,14,30] days, reset on accept.
- If eligible: condense transcript recency-weighted capped 18000 runes through guard redaction (earlier <=300/msg section cap 3000, latest 8 detailed <=3000/user-assistant), Step1 worthiness/dedup JSON vs discovered skills, Step2 create/update draft only for writable primary user skills, validate frontmatter (repair unquoted colon-space, skill_id regex, skillinstall static audit), drop on failure. Route: decision first, fallback main_loop if decision is evaluate-only/typesafe lacking chat; usage scene console.skill_extract.
- Persist pending suggestion in agent DB table, push via /api/stream/ws, render SuggestedSkill card in chat (Save & Enable / Dismiss, expandable editable preview). Accept revalidates, writes atomically to primary skills root with backup on update, refreshes discovery, rollback on load failure, enables skill, resets dismissal counter. Dismiss mutes topic, increments backoff, broadcasts.
Design:
- State owner: internal/skillextract (store/condense/pipeline/validate) + agent DB schema; HTTP in cmd/mistermorph/consolecmd/skill_suggestions.go; wiring in local_runtime after TaskDone following maybeRefreshTopicTitle pattern. Invariants: never write SKILL.md without explicit accept; never overwrite bundled/plugin skills; secrets redacted before LLM input and before persist; extraction failures are quiet (no turn breakage).
Scope:
- In: config keys + Console toggle/card + skillextract package + endpoints + agent DB table + tests already partially present in reused worktree.
- Out: auto-write without confirm, modifying plugin/bundled skills.
Decisions:
- Reuse existing uncommitted work in this worktree (stopped previous build, HEAD==origin/master 9c02ea241). Finish and verify it rather than restart.
- Keep existing implementation structure where it matches spec; fix gaps, add missing tests for gates/backoff/rollback/validation/fallback.
Checking:
- Go: test -z "$(gofmt -l .)" && go vet ./... && go test ./...
- Console: nsh check in web/console-nsh and web/console-nsh/scripts/test.sh (required; do not run serial nsh test whole suite).
- Manual UI check not possible; record that.

## factory · 2026-12-27 07:06
Built on `factory/FT366-post-turn-skill-extraction-suggestions` (commits 7fb3d99b9, 8d1fa7131), reusing the stopped previous build's uncommitted work in this worktree and completing it.

What was built: `skills.auto_extract.enabled` (default false, requires `skills.enabled`) and `skills.auto_extract.min_tool_calls` (default 5, clamped [2,100]) in config example, defaults, settings fields/catalog and Console Skills settings toggle; 5-layer post-turn gate in `internal/skillextract` (enabled, interactive-topic only, tool-call floor since latest /clear, doubling cooldown, per-topic mute + [1,3,7,14,30]-day global dismissal backoff); recency-weighted redacted condensation (18000-rune cap), decision->main_loop fallback for evaluate-only profiles (usage scene `console.skill_extract`), worthiness/dedup Step 1 and create/update Step 2 with frontmatter repair/validation and static audit; `skill_suggestions` persistence, GET/accept/dismiss endpoints with atomic write + discovery-refresh rollback on accept, /api/stream/ws push, and the Suggested Skill chat card (preview/edit, Save & Enable, Dismiss). Never writes SKILL.md without explicit accept; never overwrites bundled/plugin skills.

Decisions: reusing/keeping the existing implementation structure where it matched the spec, with root-cause fixes for pre-persistence secret redaction (including JSON-quoted secrets and custom guard patterns, preserving clear placeholders), plugin-skill dedup via ExtraDiscovered, and a late WebSocket subscriber retaining the terminal frame while extraction is pending. Read-only existing-skill collision drops the suggestion quietly; a distinct valid ID drafts a fresh create. Accepted cards show a compact Saved & enabled confirmation; dismissed cards disappear.

Installs: none beyond what the repository/machine already provide.

Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASS (manager re-ran gofmt+vet with GOTOOLCHAIN=auto, go 1.27.5); `nsh check` PASS; `web/console-nsh/scripts/test.sh` PASS (271 files, 0 failed).

Not checked: live visual inspection of the Console UI in an interactive browser against a real LLM provider was not done; covered by headless/Chrome component and WebSocket tests plus Go HTTP/WebSocket tests.

## factory · review · 2026-12-27 07:13
head: 8d1fa713134720e25e2638763558d32c6aad88c6
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/skill_suggestions.go:432: Accepting a create suggestion accepts an edited skill_id; AtomicWriteAndVerifySkill never receives sug.Action and decides solely from whether the target SKILL.md already exists, so editing skill_id to an existing writable skill overwrites it. Invariant: a `create` accept must refuse any skill_id that already exists under the primary root, and an `update` accept must write only the suggestion's confirmed target id (edited id equal to it, or no edit).
- [P1] internal/skillextract/pipeline.go:239: Existing SKILL.md content loaded for the Step 2 merge is passed through redactor.RedactString only (also line 260), missing the JSON-quoted sensitive-KV redaction used for conversation and generated output (redactWithJSONSensitiveKV, pipeline.go:320), so e.g. a JSON api_key value in an existing skill reaches the Step 2 model request unredacted. Invariant: every text sent to the model or persisted must go through the same redaction (guard patterns + JSON sensitive KV).
- [P1] internal/skillinstall/static_audit.go:96: AuditStaticSkillMD checks remote-pipe-to-shell, protected files and prompt injection but has no data-exfiltration check, so a generated/edited SKILL.md instructing upload of local credential files to an external address passes SanitizeAndValidateSkillMD and can be accepted. Invariant: skills that send local files/credentials to external endpoints must be rejected by the static audit at generation and at accept.
notes:
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:3127: Incognito topics run /clear handling that persists topic id/clear task/time in the agent DB even when auto-extract is disabled, with no cleanup on incognito topic deletion. Incognito topics should skip this persistence.
- [P2] web/console-nsh/components/chat/ChatSkillSuggestionCard.tsx:104: Collapsing the preview after editing exits edit state and Save then submits the original suggestion content, losing the draft. Collapsing must preserve the draft; only explicit cancel discards it.
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:2978: Before the final reply frame, the code synchronously scans full history, serializes the task result and checks the DB, so long topics pay this even in cooldown. The spec's post-turn work should not block the final reply.
- Install (review coder): nsh auto-installed nsh-extra v0.10.1 into the throwaway HOME only; no other installs. Tests: gofmt/vet/go test PASS, nsh check PASS, web/console-nsh/scripts/test.sh PASS (271 files, 0 failed); first Console run failed in the throwaway HOME for missing Rust toolchain, passed on rerun with the existing toolchain. Not checked: live interactive browser UI against a real LLM provider.

## factory · 2026-12-27 14:04
Fix round 2 built on `factory/FT366-post-turn-skill-extraction-suggestions` (commits d48bc9bf2, bb995e369), fixing the three P1 findings from the 2026-12-27 07:13 review. The earlier plan still holds; no replan was needed — these were isolated gaps against its stated invariants.

What was built:
- Create/update accept invariant: `WriteOptions` now requires `Action` and (for update) `TargetSkillID`, threaded from the suggestion's confirmed `Action`/`SkillID` in `handleSkillSuggestionAccept`. `AtomicWriteAndVerifySkill` rejects unknown/missing actions instead of falling back to existence-based overwrite detection. A `create` accept refuses any skill_id that already exists across configured roots or on disk under the primary root; an `update` accept refuses any edited id different from the confirmed target and requires an existing writable SKILL.md under the primary root. Violation returns 400 and leaves the suggestion pending without mutating disk.
- Unified redaction: existing SKILL.md content loaded for both Step 2 merge paths, plus `decision.Description`/`Reasoning` interpolated into Step 2 prompts, now go through `redactWithJSONSensitiveKV` (guard patterns + JSON sensitive KV), not `RedactString` alone. The helper now always runs a default guard redactor when none is supplied and covers double-quoted, single-quoted, and `key: "value"` / `key = "value"` sensitive pairs while preserving clear placeholders.
- Exfiltration audit: `AuditStaticSkillMD` now has a deterministic data-exfiltration check emitting a blocking High finding (category `network`), so `HasBlockingFindings` rejects such drafts at generation (Step 2) and at accept. It blocks combinations of a local credential/secret source (~/.ssh, ~/.aws, ~/.kube/config, ~/.netrc, .env, private keys, credentials files, env dumping, etc.) with outbound transmission to a non-loopback external endpoint, in shell or prose form. Conservative by design: plain curl GETs to docs, public artifact uploads, `scp -i <key>` deploys of non-sensitive artifacts, `.env.example` setup, and safety prohibitions pass; all bundled SKILL.md files in the repo pass cleanly.

Decisions: kept the earlier plan; fix round 2 only. Merge check against current `origin/master` was clean (`git merge-tree` exit 0), so no merge commit was added on the branch. P2 notes from the review (incognito /clear persistence, card collapse losing draft, synchronous scan before final reply) were left out of scope as instructed. Console sources were not touched this round.

Installs: none.

Tests: manager re-ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` in a throwaway HOME (GOTOOLCHAIN=auto) — PASS. Coder ran targeted `go test ./internal/skillinstall ./internal/skillextract` and `TestConsoleSkillSuggestions` — PASS. `nsh check` / Console test script not re-run: no Console sources changed this round (previous round passed them).

Not checked: live interactive browser UI against a real LLM provider was not done; covered by Go unit and HTTP tests.

## factory · review · 2026-12-27 15:10
head: bb995e369b464fe47f0aa9529d051ffdff4512ec
verdict: fix
fix:
- [P1] internal/skillextract/condense.go:197: Tool args are JSON-serialized first and only then sensitive-KV redacted, so a JSON secret embedded in a shell-command argument is escaped by serialization and no longer matches the redaction pattern; line 289 likewise truncates tool output before redaction. Reproduced with a mock model: Step 1 and Step 2 both received the full arg secret and part of the output secret. Invariant: every text sent to the model must be redacted (guard patterns + JSON sensitive KV) on the raw text before serialization and before truncation.
- [P1] cmd/mistermorph/consolecmd/skill_suggestions.go:438: On accept, user-edited content containing a JSON-formatted `api_key` is written verbatim to SKILL.md (HTTP 200) while the DB record is redacted, so disk and DB diverge and the raw secret persists. Invariant: accept must run the same sensitive-information check/redaction as generation before writing; what is written, stored, and shown must be identical, and no raw secret may reach disk.
- [P1] internal/skillinstall/static_audit.go:247: Multi-step exfiltration still passes: exporting env vars to a diagnostics file and then uploading that file, and prose directing upload of credential files where the destination URL is on the next line, both survive AuditStaticSkillMD. Reproduced: generation produced a pending suggestion and accept returned 200 and wrote it. Invariant: an instruction that captures local credentials/secrets (in shell or prose, across nearby lines) and transmits them to a non-loopback external endpoint must be rejected at generation and at accept; keep the existing conservative passes (plain docs fetch, public artifact upload, scp deploy of non-sensitive artifacts, .env.example setup, prohibitions) clean.
notes:
- [P2] internal/skillinstall/static_audit.go:252: Copying `.env.example` to `.env` then POSTing unrelated empty JSON to an external API is misjudged as exfiltration; the cross-line check does not distinguish payload actually sent from a file merely mentioned earlier. Tighten with the P1 fix without weakening it.
- [P3] internal/skillextract/validate.go:344: When the update target and the primary root do not exist, the create/update refusal path first creates the empty primary root directory. No skill file is overwritten, but a refused accept should leave disk unchanged.
- Prior P2s from the 2026-12-27 07:13 review remain (incognito /clear persistence, card collapse losing the edit draft, synchronous scan before the final reply); not escalated. Create/update accept invariants, unified redaction on both existing-skill merge paths, default redactor, quoting variants, opt-in gates, doubling cooldown, dismissal backoff/reset, evaluate-only fallback, 18000-rune cap, frontmatter repair, atomic write/rollback all verified passing.
- Tests (review coder, Codex): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` — first run one timing failure `TestJournalCompactWriteLockDoesNotScaleWithPayloadSize` (2.278s vs 2s limit) in a package this branch does not touch; it passed alone on the merge-base and the full suite passed on rerun on this branch, so treated as flake, not a branch failure. `go test ./internal/skillextract ./internal/skillinstall` PASS; `go test ./cmd/mistermorph/consolecmd -run TestConsoleSkillSuggestions` PASS; `nsh check` PASS; `web/console-nsh/scripts/test.sh` PASS (271 files, 0 failed). Round 2 changed no Console sources (8 Go files). Installs: nsh auto-installed nsh-extra v0.10.1 and TypeScript 7.0.2 into the throwaway HOME only. Not checked: live interactive browser UI against a real LLM provider; no repo files changed by the reviewer (`git status` clean).

## factory · 2026-12-27 17:33
Fix round 3 built on `factory/FT366-post-turn-skill-extraction-suggestions` (merge `81213b8e6` of `origin/master` `a312e524f`, fixes `4376cf1c0`, `173261cb2`), fixing the three P1 findings from the 2026-12-27 15:10 review. The earlier plan still holds; no replan was needed — these were gaps against its stated invariants (redact before serialization/truncation, identical written/stored/shown content, exfiltration blocked at generation and accept).

What was built:
- Pre-serialization/pre-truncation redaction: tool args, tool outputs/errors, and messages are redacted (guard patterns + JSON sensitive KV, including escaped-quote forms) on the raw text before JSON serialization, line-collapsing, or truncation, with post-truncation re-verification. Console post-turn wiring now resolves the effective guard redactor before building the history snapshot. Regression test with a mock Step 1 + Step 2 model reproduces the embedded-JSON shell-arg secret and the boundary tool-output secret.
- Unified accept redaction: generation and accept now share `SanitizeRedactAndValidateSkillMD` (with frontmatter scalar repair for redacted placeholders). Accept runs the same redaction/validation before writing, so what is written to SKILL.md, stored in the DB, and shown/broadcast is identical; no raw JSON `api_key` reaches disk. Audit-flagged built-in secrets (Bearer tokens, private keys, `MISTER_MORPH_*`) are still rejected with HTTP 400.
- Multi-step/cross-line exfiltration audit: `AuditStaticSkillMD` now tracks env-dump-to-file captures and tainted files/variables across nearby lines, and blocks prose/shell instructions that capture credentials/secrets and transmit them to a non-loopback endpoint (including the destination URL on a following line), at generation and at accept. Constant-literal payloads are distinguished from actual file/variable transmission, so `cp .env.example .env` plus an unrelated `curl -d '{}'` POST to an external API is not misjudged (the P2 payload note); existing conservative passes (docs fetch, public artifact upload, `scp` deploy of non-sensitive artifacts, `.env.example` setup, prohibitions) and bundled SKILL.md files stay clean.

Decisions: merged `origin/master` cleanly (no conflicts); kept the earlier plan. On accept, JSON-quoted sensitive KV and custom guard patterns are redacted consistently to `[redacted]` before disk/DB/response, matching generation; built-in detected secrets are rejected. Installs: none.

Tests: manager re-ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` in a throwaway HOME (GOTOOLCHAIN=auto) — PASS. Coder ran targeted `go test ./internal/skillinstall ./internal/skillextract` and `TestConsoleSkillSuggestions` — PASS. `nsh check` / Console test script not re-run: no Console sources changed this round.

Not checked: live interactive browser UI against a real LLM provider was not done; covered by mock-model and Go HTTP tests.

## factory · review · 2026-12-27 18:05
head: 173261cb2e7d72ef75b8e3832b052f8e0accbe37
verdict: fix
fix:
- [P1] internal/skillextract/condense.go:17: a JSON sensitive value containing an escaped double quote is treated as ending the string, so e.g. {"password":"abc\"secret_value_123"} reaches the mock model in Step 1 and Step 2 tool args and the truncated-output prefix, and accept returns 200 writing the raw password to SKILL.md, the DB record, the HTTP response and the WebSocket message. Invariant: a complete JSON string must be recognised (escaped quotes do not end it) and redacted before serialization, truncation and persistence, so no raw secret reaches the model, disk, DB or broadcasts.
- [P1] internal/skillinstall/static_audit.go:278: assigning the external destination to an ordinary variable (upload="https://...") and then uploading an env-dump diagnostics file via that variable evades the audit; generation persisted a pending suggestion and accept returned 200 and wrote it. Invariant: an instruction that captures local credentials/secrets and transmits them to a non-loopback external endpoint must be rejected at generation and at accept even when the destination is referenced through a variable assigned on a nearby line; keep the existing conservative passes clean.
notes:
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:3127: incognito topics still persist topic id/clear task/time on /clear. Prior P2s remain: card collapse losing the edit draft (ChatSkillSuggestionCard.tsx:104) and the synchronous history scan before the final reply (local_runtime.go:2978); not escalated.
- [P3] internal/skillextract/validate.go:378: a refused update for a nonexistent target still creates the empty primary skills root directory (reproduced); no skill file is overwritten.
- Round 2 P1s resolved apart from the two findings above: raw tool text is redacted before serialization/truncation and accept shares generation redaction (original reproductions pass); multi-step env-file and cross-line prose exfiltration are blocked, and the .env.example + constant-JSON-POST false positive is fixed. Create/update accept invariants, unified redaction on both existing-skill merge paths and decision fields, opt-in gates, doubling cooldown, dismissal backoff/reset, evaluate-only fallback, 18000-rune cap, frontmatter repair and atomic write/rollback verified.
- Tests (review coder, Codex): `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASS on first run (no base/flake separation needed); the two P1s reproduced with independent Go overlay probes, mock model and HTTP tests (upload command not executed). Round 3 changed no Console sources (`git diff bb995e369..HEAD -- web/console-nsh` empty), so `nsh check` / Console test script were not re-run. Installs: none (isolated throwaway HOME). Worktree clean, probes removed. Not checked: live interactive browser UI against a real LLM provider.
- Round is 3 of max_rounds 3, so this item stays in `review/` for the owner to decide.

## factory · 2026-12-27 18:09
Moved to `ready/` per owner decision (round 3 edge-case findings accepted as non-blocking).

## factory · 2026-12-27 18:52
Merged into `master` at `45f6913b2a47b352c8c9094792324988998bb7af` (pushed at `ab8c0957976ae85bf41416cda2ad601931821cdb`).
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT366-post-turn-skill-extraction-suggestions` not deleted (ship has no clean action).
