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
