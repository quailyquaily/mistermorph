---
branch: factory/FT377-plugin-canvas-workbench-surface-and-watch-scaling
round: 3
---
# Plugin Canvas: standalone workbench `surface` navigation, `128`-session terminal-state `watch`, concurrent command actions, and `1 MB` `state.json`

## lyric · 2026-12-28 01:05

Code facts below were read at `origin/master@cec035697` (2026-12-28).

### Problem

Multi-agent orchestration plugins (Kanban Board, Doorbell Swarm, Legion squads, Sprint harnesses) and diagnostic plugins (Rearview) render their dashboards as `.morph-plugin` Canvas pages (`internal/plugins/canvas.go`, `web/console-nsh/lib/pluginCanvas.ts`, `web/console-nsh/components/plugins/PluginCanvasView.tsx`). Four current Canvas constraints prevent a plugin Canvas from acting as a first-class multi-session workbench:

1. **No top-level workbench surface & `open_session` fails outside an adjacent chat.**
   A Canvas page can only be opened beside one specific chat topic or inside **Settings › Plugins › Open** preview dialog (`inChat: false`). When opened standalone (`init.chat === false`), `open_session` is ignored/disabled (`docs/plugins.md:519`), so clicking a Kanban card or Rearview trace entry cannot navigate the Console to that worker's conversation!
2. **`watch` is capped at 32 sessions and drops terminal outcomes (`done` vs `error`).**
   `CANVAS_WATCH_SESSIONS_MAX = 32` (`web/console-nsh/lib/pluginCanvas.ts:45`) is smaller than a 40-member Swarm or project Board, and `CanvasSessionStatus` only reports `"running" | "waiting"`, omitting idle/finished/failed sessions so the Canvas cannot distinguish a cleanly completed worker from a crashed one via live `sessions` events.
3. **Global single-action `busy` lock blocks rapid UI interactions.**
   `pluginCanvas.ts` allows only one Canvas action in flight at a time, returning `code: "busy"` if the user drags two Kanban cards or clicks two filter/pin actions quickly—even when both actions are fast stateless `command` scripts that do not touch the chat transcript!
4. **`state.json` is capped at `256 KB`.**
   `maxCanvasStateBytes = 256 * 1024` (`internal/plugins/canvas.go:46`) is tight for a multi-sprint board or 600-post swarm snapshot with card excerpts.

### Required behaviour

#### 1. `maxCanvasStateBytes` → `1 MB` & `canvas.surface` (`internal/plugins`, `assets/schema`)

- Raise `maxCanvasStateBytes` in `internal/plugins/canvas.go` from `256 * 1024` to `1024 * 1024` (`1 MB`).
- Add optional `"surface": "topic" | "nav" | "both"` (default `"topic"`) under `canvas` in `.morph-plugin/plugin.json` (`internal/plugins/canvas.go`, `canvas_claim.go`, `schema_test.go`, `assets/schema/morph-plugin.schema.json`, `assets/schema/morph-plugin.example.json`):
  - `"topic"` (default): existing per-topic sidebar Canvas behavior.
  - `"nav"`: top-level workbench plugin page accessible directly from the Console navigation / sidebar (and `/e/:endpoint/plugins/:plugin` route) without attaching as a per-topic right-hand pane.
  - `"both"`: available both in the Console navigation as a standalone workbench page AND attachable beside individual chat topics.
- Expose `surface` on `GET /settings/plugins` and `GET /settings/plugins/canvas` payloads (`normalizeCanvas` in `web/console-nsh/lib/pluginCanvas.ts`).

#### 2. Console workbench route & `open_session` navigation (`web/console-nsh`)

- Add a dedicated Console route `/e/:endpoint/plugins/:plugin` (and show enabled plugins whose `canvas.surface` is `"nav"` or `"both"`—with their `PluginLogo` or fallback puzzle icon and display title—in the Console sidebar navigation so they are one click away on desktop and mobile!).
- Enable `{"type":"open_session","session":"console:<topic_id>"}` from **both** topic-adjacent Canvas panes AND standalone/workbench Canvas pages (`/e/:endpoint/plugins/:plugin` and **Settings › Plugins › Open**):
  - When `open_session` is called from a standalone/workbench page (or preview dialog) for an existing `console:<topic_id>` on the same endpoint, close any preview dialog and navigate the Console router directly to that conversation (`/e/:endpoint/chat/<topic_id>` or Solo thread view as appropriate)!
  - Keep task-backed actions (actions *without* a `command`) and `voice_*` gated on `chat: true` (since they require an adjacent chat topic), while `command` actions, `watch`, `refresh`, `ui_state`, and `open_session` work seamlessly on workbench pages (`init` adds `"can_open_session": true` alongside `"chat": false` so pages know session navigation is supported).

#### 3. Concurrent `command` actions (`web/console-nsh/lib/pluginCanvas.ts`)

- Include `has_command: boolean` (or `kind: "command" | "task"`) on `CanvasAction` metadata served by `GET /settings/plugins/canvas`.
- In `lib/pluginCanvas.ts`:
  - Keep the single-flight `busy` guard **strictly** for task-backed actions (`!action.has_command`) and `confirm: true` modal prompts (so two confirmation dialogs never stack).
  - Allow up to **8 concurrent non-confirm `command` actions** in flight simultaneously, tagging optional `"req_id"` (string/number) in `{"action":"...","args":{...},"req_id":...}` and echoing `"req_id"` back in the `{"type":"action",...}` response so modern Canvas UIs can correlate parallel responses cleanly while remaining 100% backward-compatible when `req_id` is omitted!

#### 4. `128`-session `watch` with terminal states (`web/console-nsh`, `daemonruntime`/`consolecmd`)

- Raise `CANVAS_WATCH_SESSIONS_MAX` from `32` to `128` in `web/console-nsh/lib/pluginCanvas.ts`.
- Expand watched session reporting (`GET /topics/activity` / `CanvasSessionHost`) so watched keys that exist report `"running" | "waiting" | "done" | "error" | "idle"` (rather than omitting `"done"` and `"error"`), while nonexistent/deleted keys remain omitted. Keep `"running"` and `"waiting"` string values identical for backward compatibility with existing Canvas pages!

#### 5. Tests & documentation

- Update `assets/schema/morph-plugin.schema.json`, `morph-plugin.example.json`, `internal/plugins/schema_test.go`, `internal/plugins/canvas_test.go`, and `docs/plugins.md`.
- Add Go tests (`canvas_test.go`) for `1 MB` `state.json`, `surface` validation (`"topic"`, `"nav"`, `"both"`, rejecting unknown values cleanly into `CanvasProblem`), and `has_command` serialization.
- Extend `web/console-nsh/tests/plugin-canvas.test.tsx` (following `nsh` tokenized typography and `overflow-hidden` image rules) to verify:
  - Workbench `/e/:endpoint/plugins/:plugin` route rendering and sidebar entry for `surface: "nav" | "both"`.
  - `open_session` navigating to `/e/default/chat/<topic_id>` from a workbench Canvas page.
  - Parallel `confirm: false` `command` actions succeeding concurrently with echoed `req_id`, while task-backed actions still enforce `busy`.
  - `watch` accepting up to 128 keys and reporting `"done"` / `"error"` states.

## factory · plan · 2026-12-28 04:17
Behaviour: canvas.surface topic(default)/nav/both (unknown -> CanvasProblem), exposed on GET /settings/plugins and GET /settings/plugins/canvas; state.json cap 256KB -> 1MB; workbench route /e/:endpoint/plugins/:plugin with sidebar entries for nav|both; open_session console:<topic> works from topic pane, workbench and Settings preview (init can_open_session); up to 8 concurrent non-confirm command actions with req_id echoed on every action response, task-backed/confirm actions exclusive; watch raised to 128 keys reporting running|waiting|done|error|idle for existing topics, omitted for nonexistent ones.
Design: Canvas.Surface + canvasClaim.Surface + CanvasView.Surface; CanvasAction.HasCommand (json has_command); schema enum + example both. daemonruntime TopicActivity.LatestOutcome (done non-quiet / failed / canceled by FinishedAt) with LatestDone* unchanged; Console tracker passes latest_outcome through a raw accessor without changing snapshot() semantics. pluginCanvas.ts per-flight records, CANVAS_WATCH_SESSIONS_MAX=128, expanded CanvasSessionStatus. Router pluginCanvas page; shell.ts dynamic nav from /settings/plugins; topicCanvas excludes surface=nav.
Scope: in as above + docs/plugins.md + Go/Console tests; out: FT378-382 features, Go-side action limiter, snapshot() semantics.
Decisions: confirm:true command actions are exclusive; canceled latest task maps to error; can_open_session always present in init; nav list refreshes on endpoint change/startShell; non-string/number req_id treated as omitted.
Checking: gofmt/vet/go test; nsh check; single-file nsh tests for plugin-canvas and settings-plugins. No live browser check.

## factory · 2026-12-28 04:38
Built on factory/FT377-plugin-canvas-workbench-surface-and-watch-scaling (5fb38f5b1, 68be69f21; base origin/master cec035697). Go: maxCanvasStateBytes 1MB, canvas.surface (topic/nav/both, invalid -> CanvasProblem) on both payloads, CanvasAction.has_command, schema/example/docs updated. daemonruntime: TopicActivity.latest_outcome from latest finished task (done non-quiet -> done; failed/canceled -> error), LatestDone* unchanged. Console: CANVAS_WATCH_SESSIONS_MAX=128, statuses running|waiting|done|error|idle via a raw activity accessor (snapshot() unchanged), per-flight concurrency (8 non-confirm command actions, task/confirm exclusive, req_id echoed on all action responses), init.can_open_session, workbench route /e/:endpoint/plugins/:plugin + sidebar/mobile nav entries for surface nav|both (PluginLogo/puzzle fallback), open_session from workbench and Settings preview closing the dialog and navigating to the chat, surface=nav excluded from per-topic tabs.
Decisions beyond plan: separate rawTopicActivity signal so Chat/Solo do not re-render on terminal changes; workbench page looks up /topics so zero-task topics report idle; workbench route marked mobileBottomNav with MobileBarSpacer.
Installs: none (non-pinned).
Tests: coder ran gofmt/vet/go test ./... PASS, nsh check PASS, plugin-canvas 66/66, settings-plugins 11/11, topic-activity 23/23. Manager re-ran gofmt check + go vet + go test ./internal/plugins/ ./internal/daemonruntime/ PASS.
Not checked: live browser/native WebView rendering (headless nsh tests only); full 18-min Console suite sweep skipped per rules. UI changed and was not looked at in a browser.
Written outside worktree/$TMPDIR: none reported (routine caches only).

## factory · review · 2026-12-28 04:45
head: 68be69f217a3af9bdfe9f498cc2475a7a4466216
verdict: fix
fix:
- [P1] web/console-nsh/components/settings/PluginsPanel.tsx:162: Settings preview creates a standalone session host but never calls useTopicActivity(), so refreshTopicActivity() (web/console-nsh/lib/topicActivity.ts:128) returns early with no subscriber and watch in the preview returns stale/empty data with no push updates; the preview must subscribe to topic activity while open and recognise existing zero-task topics, instead of only testing open_session.
notes:
- [P2] web/console-nsh/pages/plugins/PluginCanvasPage.tsx:30: workbench known-topics lookup reads only the first 200 topics (/topics?limit=200), so an older existing zero-task topic beyond page 1 is treated as nonexistent and omitted instead of reporting idle; existence lookup must cover watched topics beyond the first page.
- [P2] internal/plugins/canvas_claim.go:145: explicit surface:null is treated as omitted/default (and a test accepts it), while assets/schema/morph-plugin.schema.json allows only the three strings; loader and schema should agree on whether null is invalid.
- [P2] web/console-nsh/lib/pluginCanvas.ts:783: on a standalone page (chat:false) a task-backed action still prompts for confirm and posts to the backend, and line 826 maps the backend no_topic refusal to code failed, contradicting docs/plugins.md:665 (task-backed actions fail with no_topic); refuse task-backed actions client-side when chat is false, preserving req_id and the documented code.
- [P3] web/console-nsh/tests/plugin-canvas.test.tsx:2915: trailing blank line at EOF; git diff --check origin/master...HEAD fails on it.
Tests run by reviewer (Codex): gofmt/vet/go test ./... PASS; nsh check PASS; plugin-canvas 66/66; settings-plugins 11/11; topic-activity 23/23. git diff --check failed only on the P3 above. No live browser check. Installs: none. Outside worktree/$TMPDIR: none.

## factory · 2026-12-28 07:39
Fix round 2 on factory/FT377-plugin-canvas-workbench-surface-and-watch-scaling (0e300fde3, e70f1038b; base origin/master cec035697, no merge needed). Fixes the review P1 and its P2/P3 notes; earlier plan unchanged, no replan.
Settings preview now subscribes to topic activity while open: PluginCanvasPreview mounts inside <If when={pageOf()}> in PluginsPanel.tsx and calls useTopicActivity(), so refreshTopicActivity() no longer returns early and watch pushes live updates; it cleans up on close/open_session. Shared standalone host in canvasSessionHost.ts now owns the paginated known-topics lookup for both the workbench page and the preview: page 1 (/topics?limit=200) on open, demand-driven cursor pages only while watched keys are unresolved, stopping when all watched IDs are found, next_cursor is empty/unchanged, or 50 pages (10,000 topics) are reached, with one page-1 refresh after exhaustion so topics created after mount are discovered. Existing zero-task topics anywhere in that range now report idle.
parseCanvasClaim checks surface key presence, so explicit "surface": null is a CanvasProblem like the JSON schema; omitted surface still defaults to topic. Go loader/schema tests updated; other optional fields' null handling left as-is.
pluginCanvas act() refuses task-backed (!has_command) actions client-side with code no_topic (req_id preserved) when chat is false, before confirm prompt or backend post; backend no_topic codes are preserved in the error handler instead of mapping to failed. docs/plugins.md action-code table lists no_topic.
Trailing blank line at EOF in plugin-canvas.test.tsx removed; git diff --check origin/master...HEAD passes.
Decisions: demand-driven pagination capped at 50 pages; no_topic check right after unknown_action and before flight/confirm gating so standalone task actions never prompt or consume a flight slot.
Installs: none (non-pinned).
Tests: coder ran gofmt/vet/go test ./... PASS (183 packages), nsh check PASS, plugin-canvas 68/68, settings-plugins 11/11, topic-activity 23/23, insight_activity_poll_slow_answers 1/1. Manager re-ran gofmt, go vet and go test ./internal/plugins/ ./internal/daemonruntime/ with a throwaway HOME PASS (a run under the real HOME fails one unrelated daemonruntime test on a local database schema version).
Not checked: live browser/native WebView rendering (headless nsh tests only). UI changed and was not looked at in a browser.
Written outside worktree/$TMPDIR: /tmp/ft146-ship-tmp appeared during the coder call (not named after this item; likely another program's). Coder report named only its own harness transcript under ~/.gemini, no worktree-external writes.

## factory · review · 2026-12-28 07:44
head: e70f1038b66f8455a97e79212949eb647c75f712
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/WorkspacePanel.tsx:622-629: chat-side CanvasPanel readStatus only checks loaded c.topics() and rawTopicActivity, so an existing zero-task topic beyond the loaded topic list (and absent from /topics/activity) is omitted instead of reporting idle; workbench/preview paginate via canvasSessionHost, chat pane still has this boundary. Existing-topic watch reporting should not depend on the loaded list page.
Tests run by reviewer (Codex): gofmt/vet/go test ./... PASS (183 packages); nsh check PASS; node topic-activity 23/23; scripts/test.sh 15 targeted files 187/187 incl. plugin-canvas 68/68, settings-plugins 11/11. git diff --check origin/master...HEAD PASS. Previous review P1/P2/P3 all confirmed resolved (preview useTopicActivity via canvasSessionHost.ts:19, paginated known-topics, surface:null CanvasProblem canvas_claim.go:145, standalone task no_topic pluginCanvas.ts:783/828, EOF blank line). No live browser check. Installs: nsh auto-installed nsh-extra v0.10.1 / TypeScript 7.0.2 (routine). Outside worktree/$TMPDIR: none reported. Manager verified clean worktree, head e70f1038b, diff --check PASS, merge-tree vs origin/master clean.

## factory · 2026-12-28 12:51
Ship reset master to 1e731902cbb5350df9c975c30269c03243508f77 after a Console failure. Go package tests and nsh check passed. scripts/test.sh failed 1 of 274 files, including an isolated retry. tests/ui-components.test.tsx:377:67 (the controls work on local state, the overlays open and close, and nothing is asked of the console): expected ["GET /settings/plugins"] to equal []. The file passed on master after removing FT377. Merge master into the branch and fix the failure before re-review.

## factory · review · 2026-12-28 13:42
head: e915bbfb9e286a8c50ec8658c7e9b924bd7059fe
verdict: fix
fix:
- [P1] web/console-nsh/lib/pluginCanvas.ts:783: after merging master, a JS action declared with `entry: "canvas/pin.js"` is misjudged as a chat task on workbench and Settings preview pages and refused with `no_topic`; `normalizeCanvas()` drops `entry` and Go sets `has_command` only for shell commands. Reproduced against both versions: origin/master posts to the backend once, this head posts zero times. JS entry actions must keep executing standalone as on master; only actions with neither `command` nor `entry` require a chat context. Add a regression test for a JS entry action on a standalone page.
notes:
- [P2] web/console-nsh/pages/chat/WorkspacePanel.tsx:622-629: chat-side Canvas still only checks the loaded `c.topics()` list and activity records, so an existing zero-task topic beyond the loaded list is omitted instead of reporting `idle`; workbench/preview paginate via canvasSessionHost. Same boundary as the previous review, kept at P2.
- [P2] web/console-nsh/components/plugins/canvasSessionHost.ts:50-59: standalone `knownTopics` only adds, never removes; a session cached at open and deleted by another client during the page's life still reports `idle` (line 150) after its activity record disappears, until the page is reopened or the endpoint changes.
Tests run by reviewer (Codex): git diff --check origin/master...HEAD PASS; gofmt/vet/go test ./... PASS (186 packages, 21 no-test); nsh check PASS; node topic-activity 23/23; scripts/test.sh 7 targeted files 108/108 incl. plugin-canvas 68/68, settings-plugins 12/12, ui-components 19/19. Ship BOOT fix verified correct (legitimate boot preload; post-load request assertion unchanged). Prior preview-subscription, pagination, surface:null, true-task no_topic and EOF fixes still hold; merge kept master's JS/orchestration work, 1MB cap, surface and latest_outcome. No live browser check. Installs: routine nsh TypeScript 7.0.2 / nsh-extra cache. Outside worktree/$TMPDIR: none.
Ship re-review: merged origin/master be9388767 (dc520f5bb; conflicts in canvas.go, canvas_claim.go, schema_test.go resolved keeping both sides) and fixed the ui-components BOOT failure (e915bbfb9), pushed e915bbfb9e286a8c50ec8658c7e9b924bd7059fe.

## factory · 2026-12-28 13:53
Fix round 3 on factory/FT377-plugin-canvas-workbench-surface-and-watch-scaling (e34f51d23, 2e73a3e87; base origin/master be9388767 already merged, no re-merge needed). Fixes the latest review P1; earlier plan unchanged, no replan.
Root cause: round 2 refused every !has_command action on standalone pages with no_topic, but master JS entry actions (entry: "canvas/pin.js", no command) run through the backend without a chat. Go now serializes has_entry on CanvasAction (mirrors has_command, additive; entry still served as on master). Console normalizeCanvas keeps has_entry (fallback non-empty entry); act() uses canvasActionNeedsChat() for both no_topic refusal and exclusivity: only actions with neither command nor entry require chat. Entry actions gate like commands (up to 8 concurrent non-confirm, confirm:true exclusive). docs/plugins.md task-backed definition and has_command/has_entry updated. The two P2 notes left (different root cause).
Decisions: has_entry boolean; entry treated as non-task for flight; no plugin.json schema change (response field).
Installs: none (non-pinned; nsh TypeScript 7.0.2 into throwaway HOME is routine).
Tests: coder ran gofmt/vet/go test ./... PASS, nsh check PASS, plugin-canvas 70/70 (2 new incl. standalone entry regression), settings-plugins and ui-components 19/19 PASS; mutation check (revert helper) fails exactly the 2 new tests. Manager re-ran gofmt, go vet and go test ./internal/plugins/ ./internal/daemonruntime/ with throwaway HOME PASS.
Not checked: live browser/native WebView rendering; end-to-end real moejs entry action against a live agent from a standalone page (Console tests stub backend); full Console suite skipped per rules. UI changed and was not looked at in a browser.
Written outside worktree/$TMPDIR: none reported (routine caches only; no new /tmp paths).

## factory · review · 2026-12-28 13:56
head: 2e73a3e878982124560cf4e42ca2b29762c990d6
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/WorkspacePanel.tsx:619-629: chat-side Canvas still only checks the loaded c.topics() list and activity records, so an existing zero-task topic beyond the loaded list is omitted instead of reporting idle; workbench/preview paginate via canvasSessionHost. Same boundary as the previous reviews, kept at P2.
- [P2] web/console-nsh/components/plugins/canvasSessionHost.ts:50-59,116-123,145-150: standalone knownTopics only adds, never removes; a session cached at open and deleted by another client during the page's life still reports idle after its activity record disappears, until the page is reopened or the endpoint changes. Same as the previous review, kept at P2.
- [P2] web/console-nsh/lib/shell.ts:373-376,519-521: a failed first plugin-list load is converted to null and cached as an empty loaded list, so ordinary route switches on the same endpoint do not retry; sidebar plugin entries can stay missing after network recovery until Settings reloads the list or the page reloads.
Tests run by reviewer (Codex): gofmt/vet/go test ./... PASS (186 packages, 21 no-test); nsh check PASS (0 type errors); scripts/test.sh 7 targeted files 110/110 incl. plugin-canvas, settings-plugins, ui-components; node topic-activity/session-activity/pluginCanvasGuard 32/32. git diff --check origin/master...HEAD PASS. Round 3 P1 confirmed fixed: Go serializes has_entry (canvas.go, canvas_claim.go rejects command+entry together), normalizeCanvas retains it, canvasActionNeedsChat() requires chat only when action has neither command nor entry; entry actions gate like commands (8 concurrent non-confirm, confirm exclusive), req_id preserved; regression tests cover standalone entry execution in workbench and Settings preview and fail on the old behaviour. Earlier fixes (preview subscription, pagination, surface:null, true-task no_topic, 1MB, surface, latest_outcome, BOOT preload) still hold. origin/master be9388767 is ancestor of HEAD, no merge conflict. No live browser check. Installs: none. Outside worktree/$TMPDIR: /tmp/tmp.GkTK28vrZL, /tmp/tmp.UkRiDU0Nba (coder test temp dirs, recorded in outside).

## factory · 2026-12-28 14:14
Merged FT377 into master as 5064aa0a0d1072c34c50ee8358df6ef9bd87e829 and verified the push to origin. No tag was created or pushed at the owner's request. No linked issues or pull requests to close. The feature branch was retained.

On the merged tree, gofmt was clean, go vet passed and go test ./... passed (186 packages). Console nsh check passed and scripts/test.sh passed all 274 files, including tests/ui-components.test.tsx, which failed in the previous ship run.
