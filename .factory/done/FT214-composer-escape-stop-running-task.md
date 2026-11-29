---
branch: factory/FT214-composer-escape-stop-running-task
round: 1
---
# Escape in the focused composer stops its current running task

## factory · 2026-11-30 00:42
Owner requests requirement intake only: no implementation, merge, or shipping in this task.

### Goal and related work
Add plain Escape as a composer-scoped task-stop shortcut. This is a follow-up to completed FT199 (Send stays Send while running), not a reversal: do not restore a Stop button, change Send into Stop, disable steering submissions, or confuse voice recording Stop with task cancellation. Reuse FT96's shortcut discovery/customization conventions and FT164's shared platform/physical-keyboard eligibility policy. Preserve FT136 popup behavior and FT140 edit cancellation. No existing board item specifically requesting this task-stop Escape shortcut was found across all board states; do not reopen or modify those completed items.

### Code evidence and integration boundary
Inspected origin/master `66a976db`, repository AGENTS.md, `web/console-nsh/components/chat/ChatComposer.tsx`, `pages/chat/ChatPage.tsx`, `pages/chat/chatController.ts`, `lib/shortcuts.ts`, `lib/shortcutPolicy.ts`, `pages/chat/ActivityDetailPanel.tsx`, `components/chat/todoJob.ts`, and `internal/daemonruntime/server_tasks_test.go`.
- Composer already owns Escape for suggestions and editing, tracks focus, popupOpen and outgoing-view state. Activity panes and dialogs also own dismissal Escape.
- FT199 removed composer-only cancellation wiring; do not assume an onStop prop or controller stop method still exists. Wire through the existing authenticated task-stop transport/semantics: runtime `POST /tasks/{task_id}/stop` (topic-stop semantics are also covered by server_tasks_test.go). Do not substitute process kill (`/processes/kill`), recording stop, or a newly scheduled job action. Reuse existing TODO job/run stop action when that is the active stoppable execution, retaining its run ID and permissions rather than inventing another cancellation protocol.

### Required behavior and priority
- Default is unmodified Escape on an eligible platform, only while the visible active conversation's main message composer text field is focused and owns the event. Include the active Solo conversation when using that composer. Not a global hotkey: focus in history, sidebar/search, another page/field, worker/subagent message composer, background/hidden/leaving pane or another conversation must not stop work.
- Resolve the active endpoint and task/execution identity at activation. Stop only that composer's current stoppable running execution, never all tasks, another topic's task, an arbitrary background task or an entire Solo team. If state cannot identify one current stoppable target safely, no-op; do not guess among concurrent runs. Existing permission/read-only and availability checks apply.
- Escape first belongs to IME composition, open dialogs/sheets/popovers/menus, composer suggestions and any existing edit-cancel or pane-dismiss action. The event that dismisses one of those must NEVER also stop a task, even if dismissal synchronously clears popup state or moves focus. Shortcut recording's Escape remains cancel-recording. Honor consumed/prevented events and prevent propagation only when this action actually owns/handles the key.
- Never cancel during IME composition (including host/browser composition edge cases supported by existing input handling), with modifiers, or via key auto-repeat. Do not clear/send/alter the draft, attachments, caret/selection, edit state or voice recording state as a side effect.
- No stoppable execution, pending stop, completed/failed/canceled execution, unavailable endpoint, or insufficient permission means no stop request. Deduplicate in-flight stops by endpoint/execution across repeated keydown, holding Escape and overlapping existing stop controls. Completion/navigation races cannot retarget a pending stop to a successor task. Failure uses existing error handling and permits a deliberate retry after pending state clears.
- Keep shared shortcut platform policy live as layout/physical-keyboard state changes (FT164). Integrate the action with current shortcut help/settings and effective-binding conventions (FT96), preserving existing overrides, clear/rebind/reset and conflict handling; default Escape must remain safe in editable composer context without broadly enabling reserved Escape actions elsewhere. Do not add an independent window-level Escape listener that bypasses focus, priority or eligibility.

### Acceptance checks
1. Focused composer + one authorized running task: one plain Escape produces exactly one existing stop request for the correct endpoint/task or job/run ID; normal lifecycle/status refresh follows. Send remains Send and its keyboard submission/steering behavior is unchanged (FT199).
2. Idle/finished/failed/canceled, missing/ambiguous target, read-only/unauthorized and unavailable endpoint: zero stop requests. Multiple topics/endpoints and Solo threads prove only the active focused target can stop.
3. Open each dialog/popover/menu/suggestion list, edit quote, shortcut recorder and dismissible detail pane over the conversation; Escape performs only its existing local action. Assert zero stop requests on that same key event, including dismissal that restores composer focus. A subsequent fresh Escape can stop only after focus and target conditions qualify.
4. Composition start/update/end and Escape within composition, modifiers, auto-repeat, stopped propagation and default-prevented events: zero accidental stops. Other fields/pages, worker composer and hidden/leaving views are inert.
5. Hold Escape/repeat keydown and overlap another stop action while a request is unresolved: at most one request per target. Cover stop success/failure/retry, task finishing just before dispatch, navigation during request, and successor task arrival without stopping the successor.
6. Confirm unchanged draft/attachments/selection/voice behavior and normal Enter/Shift+Enter behavior. Cover desktop web, narrow desktop native, ineligible mobile web, native mobile external keyboard connected/disconnected/unknown and live policy changes using established fixtures; report any untested hardware interactions.
7. Tests cover default/help/customization persistence, rebind/clear/reset and conflicts without breaking existing shortcut overrides or dismissal Escape. Add focused composer/controller/action integration regressions; run repository-required Console checks/tests when implemented. Do not claim real-host keyboard verification from headless tests alone.

## factory · plan · 2026-11-30 02:27
### Behaviour
The visible active conversation main composer may stop its one safely identifiable authorized running execution using the effective stop shortcut (default Escape). Missing, ambiguous, unavailable, idle, terminal or stopping targets are inert. Dialogs, menus, suggestions, editing cancellation, detail dismissal, composition and consumed events retain priority; dismissal cannot cascade into a stop. Capture endpoint/execution for each request, deduplicate overlapping controls, preserve draft, attachments, selection, voice and Send/steering.

### Scope
Console shortcut registration/customization/help, composer eligibility, controller task-stop transport, shared TODO stop deduplication and focused regression tests. No backend protocol changes, Stop button restoration, process/team cancellation or unrelated factory work.

### Decisions
Reuse shared live platform eligibility and effective bindings; reserve Escape generally except this scoped action. No independent window Escape action. Conservatively no-op without one safe current target. Existing authenticated task stop transport is used. Historical intake-only wording describes the intake task; this scheduled run explicitly requests implementation.

### Checking
Cover scope and target isolation, inert states, dismissal/event priority, IME/modifiers/repeat, failure/retry, pending/navigation/successor races, unchanged editing/send/voice, live platform policy and shortcut persistence/conflicts. Run nsh check, required parallel Console test script and repository Go checks; distinguish headless verification from hardware verification.

## factory · 2026-11-30 02:27
Built and pushed commit `217d387b` on `factory/FT214-composer-escape-stop-running-task`.

- Added chat.stopTask (Escape default), localized Settings/help and scoped composer dispatch; introduced dismissal holds/settling and browser consumed-event/IME guards.
- Controller resolves one connected conversation task, including Solo, and uses POST /tasks/{id}/stop. Shared endpoint/execution claims cover existing TODO Stop controls. TODO topics have no main composer, so the shortcut does not target TODO runs.
- Conservative exclusions include queued/approval tasks, steering replies, Awareness and runtimes without topics. Accepted stops remain stopping until completion; failed/not-found requests can be retried. Rebound non-Escape keys may work while an edit/detail panel is open, without changing Escape dismissal.
- Tests: coder reports nsh check passed; required Console script: 198 files, 0 failed, chat-attachments passed the script's isolated retry; focused tests rerun after comment-only changes: 52 chat-escape-stop and 8 shortcut-model passed; built Console Chrome checks 25/25. Manager independently reran required gofmt + go vet ./... + go test ./... successfully.
- A lib/core node thread-record test outside the required Console script also fails on base, according to coder; not repaired here.
- Installs: none; no dependency manifest/config changes.
- Not verified: real device/OS keyboards, Safari and actual IMEs. On X11, a held dismissal Escape may appear as a new press when repeat metadata is absent; documented limitation. Headless Chrome is not real-host keyboard verification.
- Process exceptions: coder reports writing project auto-memory outside the worktree and early checks/build/Chrome with real HOME, possibly updating caches; two early checks preceded TMPDIR setup. These are not approved factory storage locations for task notes. Harness /tmp/claude-995 and concurrently observed /tmp/unused-reviews-test were recorded in the run's outside inventory; attribution of concurrent paths is not established. No /tmp paths were deleted.

## factory · review · 2026-11-30 02:39
head: 217d387b11f54fd2bb3005b67f3deefe45123cfe
verdict: pass
notes:
- [P3] web/console-nsh/pages/chat/chatController.ts:2819: An accepted stop claim is released only on terminal status/error, so a task that pauses for approval and resumes with the same ID remains incorrectly treated as stopping. Release the claim on a polled non-running pause and add a regression. Verified frontend example: t1 running → stop returns found:true/status:stopping → pending approval → running again → fresh Escape sends no second request; without the earlier stop the same resumed task can be stopped. The backend approval/stop race is code-traced, not timing-reproduced.
- Claude Code reviewed all 25 changed files against origin/master...HEAD, request and plan; no P0/P1/P2 findings. Manager inspected the finding and required-check exit logs. Branch merges cleanly with base 66a976db.
- Required validation actually rerun: gofmt cleanliness + go vet ./... + go test ./... passed; nsh check passed; required parallel Console test script passed 198 files, zero failures. Extra node lib tests passed 327/328; solo.test.mjs failure also reproduced on a partial base copy, not treated as introduced. Headless Chrome verified key consumption/composition/dismissal/holding cases; actual keyboard/IME/Safari/native hardware remains unverified.
- Security coverage limitation: the coder did not separately read the security reference. Existing authenticated transport is reused, but full authorization/CSRF/endpoint-isolation tracing and live-backend permission/Solo/platform verification were not independently completed; this review is not a complete security assessment.
- Installs: none. No tracked code changes or review commits. Ignored generated test output remains in the review worktree.
- Process notes: scripted checks/builds used fresh HOME; Console test script used a relative TMPDIR resolving to the intended run directory to fit Chrome socket limits. Some read-only inspection/tool metadata commands used real HOME or lacked exported TMPDIR. Harness transcript/output writes outside the worktree/TMPDIR were reported; no auto-memory written. Existing /tmp/claude-995 is inventoried; concurrent /tmp/unused-reviews-test attribution is unestablished. No /tmp paths deleted.
- Moved review/ → ready/. No merge, tag or release; P3 is non-blocking under factory policy.

## factory · 2026-11-30 07:31
Shipped in scheduled factory ship.
- Merge commit: dabb976b2589cbbf6bcc8e15b30289801c57e8fd; base: master; tag: v0.3.152. Base and tag pushed atomically.
- Latest passing review head matched the remote item branch; no later owner notes.
- Merged-base checks passed for each item: gofmt cleanliness, go vet ./..., go test ./..., nsh check and the official parallel Console script including Chrome. FT213: 198 files, 0 failed; FT214 combined base: 199 files, 0 failed. Final configured Go checks passed again.
- Linked issues/PRs: none. No closes required. Branch retained (clean is not configured). No installs.
- Existing non-blocking P3 review notes remain recorded; real-device/keyboard/accessibility/live-backend coverage not extended by this ship.
- Moved ready/ → done/.
