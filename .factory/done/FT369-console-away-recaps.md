---
branch: factory/FT369-console-away-recaps
round: 3
---
# Console & Solo: Away Recaps (inline timeline topic recaps and Solo "while you were away" digest)

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

When a user returns to Console (Desktop, Web, or Mobile) after stepping away—or switches back into a long multi-step topic / Direct Coder Topic / Solo (`_solo`) where background `work_thread`s and scheduled jobs ran—they have to scroll through dozens of tool calls and long replies to reconstruct:
1. What the topic's original goal was (`Ask`), what the agent finished or discovered, and what is waiting next (`Recap`).
2. Across Solo (`_solo`), which background work threads finished or hit an approval/question gate while the user was away.

### Required behaviour

#### 1. Configuration & settings (`console.away_recap.*`)

- Add configuration keys (documented in `assets/config/config.example.yaml` under `console:`, defaulted in `internal/configdefaults/defaults.go`, registered in `internal/configsettings/fields.go`, `internal/configtools/catalog.go`, and `web/console-nsh/lib/core/config-field-groups.js`):
  - `console.away_recap.enabled` (`bool`, **default `true`**).
  - `console.away_recap.quiet_minutes` (`int`, **default `5`**, clamped `[1, 1440]` — minimum quiet duration since a topic's latest activity before generating an inline recap).

#### 2. Per-topic Away Recap backend (`cmd/mistermorph/consolecmd/away_recap.go`, `internal/agentdb/`)

- **Storage (`agent.db` migration in `internal/agentdb`)**:
  - Create table `topic_recaps` (`id TEXT PRIMARY KEY`, `topic_id TEXT NOT NULL`, `after_task_id TEXT NOT NULL`, `ask TEXT NOT NULL`, `recap TEXT NOT NULL`, `model TEXT`, `created_at TEXT NOT NULL`, `UNIQUE(topic_id, after_task_id)` with index on `(topic_id, created_at)`).
  - **Never mutate `journal/journal.db` task records**: recaps live strictly in `topic_recaps` (capped at `20` newest recaps per topic), are cleared when a topic is `/clear`ed or deleted, and any recap whose `after_task_id` no longer exists (e.g. replaced via `POST /tasks/{id}/replace`) is pruned/omitted.
- **Endpoints (`cmd/mistermorph/consolecmd/`)**:
  - `GET <api>/topics/{topic_id}/recaps`: returns cached recaps `{ "enabled": bool, "recaps": [...] }` immediately with **zero** LLM calls (used while a topic is actively `running` or on initial render).
  - `POST <api>/topics/{topic_id}/recaps`: checks eligibility and either returns existing recaps (`{"status": "cached"|"skipped", "reason": "...", "recaps": [...]}`) or generates at most one new recap anchored at the latest terminal task (`after_task_id`), coalesced via **per-topic singleflight** so Desktop + Mobile opening the same topic simultaneously share a single LLM call!
- **Eligibility gate (`planTopicRecap`)** — returns `skipped` with zero LLM calls unless ALL hold:
  1. `console.away_recap.enabled == true`.
  2. Topic exists, is **not** incognito (`!r.store.TopicIncognito(topicID)`), and is **not** a quiet cron/awareness system topic.
  3. Topic has **no** active task in `queued`, `running`, or `pending` (and not `awaiting_answer`—WAIT: if a task is paused `pending` on Guard approval or `awaiting_answer` for `>= quiet_minutes`, or finished `done`/`failed` for `>= quiet_minutes`, evaluate thoughtfully: when actively streaming/executing tools (`running` without `awaiting_answer`, or `queued`), return `reason: "busy"` so client re-triggers once settled; when settled `done`/`failed` OR blocked `pending`/`awaiting_answer` with zero activity for `>= quiet_minutes`, a recap telling the returning user *"Finished X; waiting for your approval on Y"* is allowed and anchored to that latest task!).
  4. **Quiet threshold**: `now.Sub(latestActivityAt) >= time.Duration(quiet_minutes) * time.Minute` (default `5m`).
  5. **Not already recapped at current anchor**: latest stored recap for `topic_id` does not already cover `anchorTaskID` at its current terminal/blocked state.
  6. **New work & non-trivial topic**: tasks since `/clear` (and since previous recap's `after_task_id`) contain new agent output/tool work, and the topic is non-trivial (`>= 2` user turns OR `>= 1` tool/subagent/coder activity step—a 1-turn plain text Q&A with 0 tools fits on one screen and skips recap with `reason: "trivial"`).
- **Head+Tail deterministic condensation & grounded 2-line LLM generation (`45s` timeout)**:
  - **Opening context (`<= 4,000` runes)**: first up to `3` user asks (`<= 1,500` runes each) + early agent replies (`<= 600` runes each) since `/clear` so the original session goal is captured even in 50-turn threads.
  - **Recent tail (`<= 12,000` runes)**: latest up to `6` tasks (`User`, `Agent`, condensed tool/coder step summaries + any failure/pending approval note, prefixed by `Earlier recap:` if one exists), redacted via `guard.Redactor`.
  - **Model route**: resolve `llmutil.RoutePurposeDecision`; if the `decision` profile is Evaluate-only (`typesafe` / non-Chat, `providers/uniai/client.go:154-159`), automatically fall back to `llmutil.RoutePurposeMainLoop`. Record usage in `usage.db` with scene `"console.away_recap"`.
  - **Two-line plain-text output contract**:
    - `Ask:` `<= 20` words (`~40` CJK chars, max `200` runes) stating the user's goal in the conversation's language (or empty if ungrounded/none).
    - `Recap:` `<= 40` words (`~80` CJK chars, max `600` runes), 1-2 plain sentences in first person as the agent summarizing what was accomplished/found and what is next or waiting on the user (strip markdown headings/HTML).
    - Deterministic ID: `"recap-" + sha1(topicID + "\x00" + afterTaskID)[:16]`.

#### 3. Per-topic inline timeline Recap card & Solo return digest (`web/console-nsh/`)

- **Client trigger & throttling (`web/console-nsh/pages/chat/`)**:
  - Trigger recap check on: (a) entering/switching to a topic, or (b) app/window regaining foreground visibility & focus (`isVisible() && hasFocus()` / `lifecycle() === "active"` after being hidden/unfocused).
  - While the topic has an actively streaming/running task (not blocked on user), call `GET /topics/{id}/recaps` once to render any existing timeline recaps and set a `wantRecapOnSettle` flag; when idle/settled, throttle `POST /topics/{id}/recaps` to at most **once per `60s` per topic**.
- **Virtual render-time splice (`ChatPage` / message items)**:
  - Never mutate the task history cache or item IDs; at render time, splice a synthetic timeline item (`id: "recap:" + recap.id`) immediately **after** the task row matching `recap.after_task_id` (only when that task row is present in the loaded history window).
  - **Visual design**: subtle full-width rounded timeline card (`1px` muted border, soft muted surface background) with a small history/clock icon + `"Recap"` header label, an optional muted `"Original request: <ask>"` line (hidden when `ask` is empty), and the 1-2 sentence `recap` text. Scrolls naturally up the timeline as new turns are sent (no modal popups).
- **Solo "While you were away" return digest (`web/console-nsh/pages/solo/SoloDashboard.tsx`)**:
  - Track the client's last active foreground timestamp in Solo (`lastSoloSeenAt` when leaving Solo or losing app visibility/focus).
  - When returning to Solo after `>= quiet_minutes` (`5m`) away, if one or more background `work_thread`s (or non-quiet scheduled jobs) transitioned to **`Wait for you`** (`pending` approval / `awaiting_answer` / unviewed `done` or `failed`) since `lastSoloSeenAt`, render a compact, dismissible **"While you were away"** banner card at the top of `SoloDashboard` summarizing counts (e.g. *"2 threads finished · 1 waiting for your answer"*) with direct 1-tap links to each affected thread (zero extra LLM call needed for the Solo count/link card!).

### Scope guard

- Never block chat loading, message submission, or streaming on recap generation (`POST /topics/{id}/recaps` runs completely asynchronously in the background).
- Never generate recaps for incognito topics or 1-turn tool-less chats.

### Acceptance

- [ ] `console.away_recap.enabled` (default `true`) and `console.away_recap.quiet_minutes` (default `5`) are documented in `assets/config/config.example.yaml` and wired through config settings.
- [ ] `GET /topics/{id}/recaps` is pure read-only; `POST /topics/{id}/recaps` enforces all 6 eligibility gates, coalesces concurrent requests via singleflight, falls back cleanly from Evaluate-only `decision` profiles to `main_loop`, and stores recaps in `agent.db` `topic_recaps` without mutating `journal.db`.
- [ ] `/clear` and topic deletion remove stored recaps for that topic, and replaced tasks (`POST /tasks/{id}/replace`) do not leave orphan recaps displayed.
- [ ] Opening or refocusing a quiet multi-step topic renders the inline `Recap` card directly below `after_task_id` without flickering or altering optimistic message keys, and returning to Solo after `>= 5m` away highlights newly finished / waiting work threads.
- [ ] Go unit tests, `nsh check`, and `web/console-nsh/scripts/test.sh` pass.

## factory · plan · 2026-12-27 09:32
Behaviour:
1. Config console.away_recap.enabled bool default true; quiet_minutes int default 5 clamped [1,1440]; documented in assets/config/config.example.yaml, defaults, configsettings fields, configtools catalog, config-field-groups.js. Disabled -> GET enabled=false, POST skipped, zero LLM.
2. Storage agent.db topic_recaps (id PK, topic_id, after_task_id, ask, recap, model, created_at; UNIQUE(topic_id,after_task_id), index(topic_id,created_at)); cap 20/topic; never mutate journal records; cleared on /clear and topic deletion; after_task_id gone (replace) pruned/omitted.
3. Endpoints GET/POST {api}/topics/{topic_id}/recaps: GET zero-LLM {enabled,recaps[]}; POST cached/skipped or at most one generation anchored at latest terminal/blocked task, per-topic singleflight, 45s timeout.
4. Gate zero LLM unless all hold: enabled; exists, not incognito, not quiet cron/awareness; not busy (queued/running-without-awaiting -> busy; settled done/failed or blocked pending/awaiting_answer quiet >=quiet allowed); quiet >=quiet_minutes; anchor not already covered at current state; new work since /clear and previous recap and non-trivial (>=2 user turns OR >=1 tool/subagent/coder step; 1-turn tool-less -> trivial).
5. Generation: opening <=4000 runes; tail <=12000 runes, guard.Redactor; route decision fallback main_loop if evaluate-only/typesafe; usage scene console.away_recap; Ask <=20w max200 runes empty if ungrounded; Recap <=40w max600 1-2 sentences first-person strip markdown/HTML; deterministic id.
6. Client: trigger enter/switch or visibility/focus regain; while running GET once + wantRecapOnSettle; idle POST throttled <=once/60s/topic; render splice synthetic recap item after after_task_id row if present, never mutate cache/ids. Solo: lastSoloSeenAt, return >=quiet with Wait-for-you transitions -> dismissible While you were away banner counts+links, zero LLM.
Design: consolecmd away recap owns gate/singleflight/condensation; storage owns durable state; client in pages/chat + SoloDashboard. Invariants: GET never LLM; POST never blocks load/submit/stream; journal untouched; UNIQUE anchor.
Scope: in config wiring, storage migration, endpoints, Console card + Solo banner, tests. Out: extra config keys, journal changes, modals, notifications.
Decisions: quiet clamp [1,1440]; Solo uses exposed configured quiet_minutes else 5m; Ask empty if ungrounded.
Checking: Go gates/singleflight/fallback/prune/caps tests; factory test command; nsh check + Console test script; visual not checked.

## factory · 2026-12-27 10:20
Built on `factory/FT369-console-away-recaps` at `b1b1b44cd` (2 commits: `1313799ea`, `b1b1b44cd` on origin/master `9c02ea241`).

Implemented console.away_recap.enabled (default true) and quiet_minutes (default 5, clamped [1,1440]) in config example/defaults/fields/catalog/config-field-groups; topic_recaps storage (UNIQUE(topic_id,after_task_id), index, deterministic recap id, cap 20/topic, cleanup on /clear, topic deletion and edit/replacement, read pruning, journal untouched); GET (zero LLM) and POST recaps with planTopicRecap gates incl. busy vs blocked-settled, per-topic singleflight, 45s timeout, head+tail redacted condensation (4000/12000 runes), decision->main_loop fallback for evaluate-only profiles with usage scene console.away_recap, and Ask/Recap caps; Console chat inline Recap card render-spliced after after_task_id (never mutating history cache/ids) with enter/switch and visibility/focus triggers and 60s POST throttle; Solo While you were away banner with counts and 1-tap links and zero LLM.

Decisions: GET/POST also return quiet_minutes and Settings syncs console.away_recap.* so Solo uses configured value else 5m; anchor updates in place when a blocked anchor later settles and goes quiet; steered follow-up child tasks are skipped as anchors in favor of the parent run row.

Installs: none.

Tests: factory test command passes (gofmt clean, go vet, go test), manager re-ran it in the worktree with throwaway HOME, exit 0. Coder: nsh check pass, Console test script pass (272 files, 0 failed).

Not checked: live visual inspection in a physical desktop/mobile window against an external LLM provider (headless/Chrome tests only). UI changed, so visual check was not done. A temporary ft369 symlink for the Console test socket path was created and removed on script exit; no files remain outside the worktree/TMPDIR.


## factory · review · 2026-12-27 11:51
head: b1b1b44cdcd788c866cdf776f576a7ac9011f42e
verdict: fix
fix:
- [P1] cmd/mistermorph/consolecmd/away_recap.go:437: GET performs deletions: DeleteTopicRecaps for unknown/deleted/incognito topics, and ListAndPruneTopicRecaps via listValidTopicRecaps for known ones. GET must stay pure read-only (filter invalid recaps in the response; persistent cleanup belongs on write paths), as the acceptance criteria require.
- [P1] cmd/mistermorph/consolecmd/away_recap.go:372: loadRecapTasksSinceClear truncates history on any /clear command task, but only a successful /clear (TaskDone, and pending-approval rejection in local_runtime resets) actually clears history and recaps. A refused /clear would delete earlier recaps on the next read and ignore the pending task. Reuse the finished-clearly semantics (chathistory taskClearsHistory).
- [P1] cmd/mistermorph/consolecmd/away_recap.go:634: non-trivial check is applied only to tasks after the previous recap, conflating topic complexity with new work: a multi-turn topic with one plain new answer after a recap is skipped as trivial, while two failed no-output requests can trigger generation. Check topic complexity across tasks since /clear and new work separately since the previous recap.
- [P1] web/console-nsh/pages/solo/soloAwayDigest.ts:177: a running/queued thread at leave that later settles to state "" is classified failed without evidence; TopicInfo has no last_task_status/last_run_status fields the code reads, so a successful task becoming read (done -> read) or a canceled task is misreported as failed. Failed must require an actual failed task state.
- [P1] web/console-nsh/pages/solo/soloAwayDigest.ts:335: digest compares the leave-time baseline against live state with no return-time bound, so work finishing after the user returns to Solo (no change while away) still triggers the "while you were away" banner. Only transitions that occurred while away (before return) may be counted.
notes:
- [P2] web/console-nsh/pages/solo/SoloDashboard.tsx:50: at most four direct links are shown; when threads and jobs both exceed four, "view more" always prefers the thread list and truncated jobs may be unreachable. Every affected item should have a direct entry.
- [P2] web/console-nsh/pages/chat/chatController.ts:5363: editing/replacing a message clears the topic POST timestamp, so refocus can POST again within 60s. Keep the throttle record when the recap cache is invalidated.
- [P2] web/console-nsh/pages/chat/chatController.ts:5430: POST returning busy does not re-set wantRecapOnSettle; if loaded history does not yet show the running task, the settle check is missed.
- [P3] cmd/mistermorph/consolecmd/solo_test.go:820: one timing flake in TestOrdinaryTopicStartsWorkThreadViaToolSearch on first full run (summary task nil right after card update); passed on rerun and on origin/master, no causal link to this diff.
Tests: factory test passed on rerun (gofmt clean, go vet, go test ./... exit 0; first run one flake above). nsh check pass; web/console-nsh/scripts/test.sh pass (272 files, 0 failed; needs existing stable rustup toolchain in throwaway HOME, baseline reproduces the same env failure). Installs: TypeScript 7.0.2 auto-downloaded by nsh check. Not checked: live LLM provider, visual inspection on real devices; 45s timeout verified by code only. No P0.

## factory · 2026-12-27 14:07
Fix round 2 on `factory/FT369-console-away-recaps` at `79f27a778` (merged cleanly with `origin/master@ded54ffa`).

Resolved all 5 Round 1 P1 findings and all 3 P2 notes:
- Pure read-only `GET /topics/{topic_id}/recaps` (`cmd/mistermorph/consolecmd/away_recap.go`): split `readValidTopicRecaps` (read-only `ListTopicRecaps` + in-memory anchor filtering, zero `DeleteTopicRecaps` or `ListAndPruneTopicRecaps` SQL deletions) from `pruneAndListValidTopicRecaps`, keeping persistent database cleanup strictly on write paths (`POST`, `/clear`, `deleteTopic`, `pruneReplacedTopicRecaps`).
- Finished-`/clear` truncation semantics (`cmd/mistermorph/consolecmd/away_recap.go`): introduced `taskClearsRecapHistory` matching `chathistory`'s `taskClearsHistory` (`IsClearCommand` AND `Status == TaskDone`), so refused/failed/canceled/pending `/clear` tasks never hide earlier turns or prune stored recaps.
- Separated topic complexity from new work since previous recap (`cmd/mistermorph/consolecmd/away_recap.go`): evaluated topic non-triviality (`>= 2` user turns OR `>= 1` tool/subagent/coder/blocked step) across all conversational tasks since `/clear`, and independently verified `hasTaskAgentOutputOrToolWork` on tasks after `prevBeforeAnchor` (allowing a plain-text follow-up turn in a multi-turn recapped topic while skipping failed no-output turns with `reason: "no_new_work"`).
- Evidence-based Solo thread failure classification & return-time sealing (`web/console-nsh/pages/solo/soloAwayDigest.ts`, `soloWork.ts`): verified settled `state === ""` active/updated candidate threads against `GET /tasks?topic_id=<id>&limit=1` so only an actual `status === "failed"` task is classified as `failed` (never already-read `done` or `canceled` runs), bounded `updatedWhileAway` by `returnedAt`, and sealed `frozenDigest` once the return snapshot completes so tasks finishing after returning to Solo never trigger or grow the away banner.
- UI & client polish (`web/console-nsh/pages/solo/SoloDashboard.tsx`, `web/console-nsh/pages/chat/chatController.ts`): rendered direct 1-tap links for every affected thread and job in `AwayBanner`, preserved `recapLastPostAt` across message edit/replace recap invalidation to enforce the 60s `POST` throttle, and armed `wantRecapOnSettle` when `POST` returns `status: "skipped", reason: "busy"` (or `topicActivity` reports an active run).
- Added Go and Console regression tests in `cmd/mistermorph/consolecmd/away_recap_test.go` and `web/console-nsh/tests/solo-away-banner.test.tsx`.

Decisions: probe `GET /tasks?topic_id=<id>&limit=1` only for Solo threads that were active at leave (or updated while away) and settled to `state === ""`, keeping `GET /topics/activity` wire contract unchanged while verifying authoritative failed task state.
Installs: none.
Tests: `go test -race ./cmd/mistermorph/consolecmd -run TestAwayRecap` (pass), `nsh check` in `web/console-nsh` (0 errors, 0 warnings), `web/console-nsh/scripts/test.sh` (272 files, 0 failed), and `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` with throwaway `HOME` (exit 0).
Not checked: live visual inspection on physical desktop/mobile windows against an external LLM provider (covered by headless and Chrome test suites).

## factory · review · 2026-12-27 15:29
head: 79f27a77805b8f37f863f3a483b08bd4ae13f5ef
verdict: fix
fix:
- [P1] web/console-nsh/pages/solo/SoloDashboard.tsx:168: `lastSoloSeenAt` is only tracked while `SoloDashboard` is mounted (the hook lives in `useSoloAwayDigest` at soloAwayDigest.ts:375, called only from SoloDashboard). On a phone the dashboard is a sheet that is not mounted until opened (pages/chat/ChatPage.tsx:1033-1043; tests/chat-solo-dashboard.test.tsx:886 expects `id:chat-solo-dashboard` count 0 before pressing the button), so a user who enters Solo, backgrounds the app for >= quiet_minutes without opening the sheet, then opens it for the first time has an empty `lastSoloSeenAt` and the digest is skipped entirely. Leave/return tracking must follow Solo page and app visibility/focus, not whether the dashboard sheet is mounted, as the item requires ("when leaving Solo or losing app visibility/focus").
notes:
- [P2] web/console-nsh/pages/solo/soloAwayDigest.ts:246: round-1 P1 #5 only partly resolved: a state change during the return refresh still bypasses the return-time bound via `baseline.threadWait.get(row.id) !== row.state || updatedWhileAway`, so a thread finishing ~2s after return can be counted in the frozen digest. The window is now only the return refresh, hence P2, but the invariant is that only transitions in [awaySince, returnedAt] may count, before and after freezing.
- [P2] web/console-nsh/pages/chat/chatController.ts:5428: a POST returning busy re-arms the settle check, and the settle path evaluateTopicAwayRecap(true) bypasses the 60s throttle; if the task settles within 10s the same topic can POST twice inside 60s. The restore-on-settle check must still obey the per-topic 60s cap.
- [P2] web/console-nsh/pages/solo/soloAwayDigest.ts:245: plain `pending` is shown as waiting for approval, while lib/core/solo-overview.js distinguishes `approval` (has an approval request) from `pending` (no user action needed). The digest should keep that distinction.
- [P3] cmd/mistermorph/consolecmd/away_recap.go:353: GET still reaches `ensureSoloTopic()` in a special branch when Solo tasks exist but the topic record is missing, which may write a topic log. No routine trigger path was found; GET's read-only invariant should hold even there.
Round 1 P1s 1-4 resolved (read-only GET away_recap.go:426-445,467-486; successful-/clear-only truncation away_recap.go:374,396-397; complexity vs new-work split away_recap.go:640-689; evidence-based failed classification soloAwayDigest.ts:219-228,251-258). Round 1 P1 #5: main after-return polling case fixed by freezing, residual return-refresh window downgraded to the P2 above.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass; `nsh check` pass; `web/console-nsh/scripts/test.sh` pass (272 files, 0 failed); `git diff --check origin/master...HEAD` pass. Installs: TypeScript 7.0.2 auto-downloaded by nsh check; locked nsh-extra 0.10.1. Not checked: live LLM provider, visual/interaction on real devices, 45s timeout live. No P0.

## factory · 2026-12-27 16:32
Fix round 3 on `factory/FT369-console-away-recaps` at `58253df9` (merged cleanly with `origin/master@a312e524`).

Resolved the Round 2 P1 finding and the first two P2 notes:
- Page-level Solo presence & baseline tracking independent of `SoloDashboard` sheet mount (`web/console-nsh/pages/solo/soloAwayDigest.ts`, `web/console-nsh/pages/solo/soloWork.ts`, `web/console-nsh/pages/chat/ChatPage.tsx`): extracted `useSoloAwayTracker({ active, topics })` and wired it directly in `ChatPage` while `c.soloMode()` is active, keeping phone `SoloDashboard` lazy-mounted inside `WorkspaceSheet` (`id:chat-solo-dashboard` count `0` until opened) while tracking `lastSoloSeenAt`, baseline state, and return snapshots across route changes and app visibility/lifecycle transitions (`morph.visibility` / mobile `lifecycle`). When `SoloDashboard` is actively mounted (`soloWorkActive()`), the tracker reuses `soloWork`'s single poll without duplicate fallback requests.
- Strict `[awaySince, returnedAt]` upper bound during the return refresh (`web/console-nsh/lib/topicActivity.ts`, `web/console-nsh/pages/solo/soloAwayDigest.ts`): recorded per-topic `latest_done_at` and server clock offset side tables from `GET /topics/activity` (preserving `normalizeTopicActivity` output shapes) and rejected any thread or job transition whose `updated_at`, `latest_done_at`, `started_at`, or failed-task `finished_at` timestamp is strictly greater than `returnedBound`, even while the return refresh HTTP request is in flight before sealing `frozenDigest`.
- Strict 60-second per-topic `POST` cap on the restore-on-settle path (`web/console-nsh/pages/chat/chatController.ts`): removed the settle-path bypass in `requestTopicRecapsPost` and scheduled a single deferred retry timer (`recapDeferredSettleTimers`, cleaned up on scope reset and controller disposal) for the remaining `60_000 - (now - lastAt)` window whenever a task settles within 60s of an earlier `POST` (such as a `POST` that returned `status: "skipped", reason: "busy"`).
- Added phone lifecycle/sheet-unmounted + slow-return-refresh and busy-settle 60s-cap regression tests in `web/console-nsh/tests/solo-away-banner.test.tsx` and `web/console-nsh/tests/chat-away-recaps.test.tsx`.

Decisions: defer initial phone fallback snapshot seeding by one microtask and gate it on `!soloWorkActive()` so desktop viewports where `SoloDashboard` mounts in the same render pass issue zero duplicate `/topics` or `/topics/<id>` lookups.
Installs: none.
Tests: `nsh check` in `web/console-nsh` (0 errors, 0 warnings), `node --test lib/core/topic-activity.test.mjs lib/core/chat-away-recaps.test.mjs` (pass), `web/console-nsh/scripts/test.sh` (272 files, 0 failed), `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` with throwaway `HOME` (exit 0), and `git diff --check origin/master...HEAD` (clean).
Not checked: live visual inspection on physical desktop/mobile devices against an external LLM provider (covered by headless and Chrome test suites).

## factory · review · 2026-12-27 17:10
head: 58253df9b55cc227a7551d42251bd553c7ac5463
verdict: pass
notes:
- [P2] web/console-nsh/pages/solo/soloAwayDigest.ts:391: after the user returns but before the refresh completes, a thread that was running at leave and just enters waiting-for-answer/approval can still be counted in the away digest: ordinary threads entering a waiting state do not synchronously update the topic's updated_at, so the state difference alone passes the check. The digest should count only state changes that occurred between leaving and returning; the added slow-refresh test covers only tasks completing after return.
- [P2] web/console-nsh/pages/solo/soloAwayDigest.ts:384: when pending > 0 and approvals = 0, ordinary pending is still counted in the digest and shown at line 309 as waiting for approval. Follow Solo's own distinction: only `approval` means a user action is needed, plain `pending` does not.
- [P3] cmd/mistermorph/consolecmd/away_recap.go:353: with only _solo tasks, a missing topic record, and Solo not yet initialized, GET calls ensureSoloTopic() and may write a topic log. GET should stay read-only and return an empty list when the topic is missing.
Round 2 P1 (Solo presence tracked only while SoloDashboard mounted) resolved: page-level useSoloAwayTracker wired in ChatPage while soloMode is active, phone sheet stays lazy. Round 2 P2 busy-settle 60s throttle bypass resolved (deferred retry timer). Round 1 P1s remain resolved.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass; `nsh check` pass; `web/console-nsh/scripts/test.sh` pass (272 files, 0 failed); `node --test lib/core/topic-activity.test.mjs lib/core/chat-away-recaps.test.mjs` pass (25); `git diff --check origin/master...HEAD` pass. Phone sheet-unmounted leave tracking and busy 60s-cap regression tests pass. 36 changed files, none in never paths; 6 commits are FT369 work and master merges only. Installs: TypeScript 7.0.2 auto-downloaded by nsh check; locked nsh-extra 0.10.1. Not checked: live LLM provider, visual/interaction on real desktop/mobile devices; 45s timeout verified by code only. No P0.

## factory · 2026-12-27 18:01
Merged into `master` at `1d784a09b9709b5b2e7c59426b70cb6611e2d655`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT369-console-away-recaps` not deleted (ship has no `clean` action).
