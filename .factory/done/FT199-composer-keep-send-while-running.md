---
branch: factory/FT199-composer-keep-send-while-running
round: 1
---
# Composer: keep Send available while a task is running

## factory · 2026-11-29 02:41
Recorded from the owner's corrected Morph UI/UX request. Target: quailyquaily/mistermorph only. Queue requirements in new/; this intake does not implement, build, review or ship.

### Requirements
- While a task runs, the chat composer keeps Send available in its normal ready-to-send state. Do not turn Send into Stop, replace its send icon or accessible action with cancellation, or make it unavailable merely because the task is running.
- Users can continue entering and sending follow-up messages as steering to the active task. Sending must not cancel or restart that task, lose the draft, or silently discard successive steering messages.
- No Stop button is needed in the composer now: do not add a separate Stop button as compensation. Preserve ordinary input validation and genuine per-message submission/error handling; running-task state alone is not a reason to disable or show a busy Send.
- Keep existing keyboard submission policy, mobile keyboard dismissal, attachments, voice recording controls, focus and accessible naming intact. A recording Stop action is not task cancellation and is outside this request.

### Related requirements and supersession
- Current source evidence: origin/master ChatComposer.tsx declares stopMode/onStop, changes Send into a stop glyph, and routes a press to onStop. This requirement supersedes that running-task composer behavior, including comments/tests that require it. Inspect ChatPage/controller wiring as well as the shared component before implementation.
- FT73 (meaningful steering responses) and FT184 (targeted child steering) remain valid; preserve their delivery and response semantics rather than inventing a new steering protocol.
- FT175's ready Send styling remains authoritative for appearance. FT48's mobile Send keyboard dismissal remains valid.
- FT71 and FT152 concern separate cron-job execution controls. They are NOT superseded: do not remove those controls or backend cancellation APIs under this composer-only request.

### Acceptance and regression coverage
- Idle → running → finished/failed: with sendable text, Send retains the normal ready appearance, accessible Send action and send behavior throughout. No task Stop action appears in the composer.
- Send several messages during a running task; each reaches the existing steering path once, in order, without cancellation or lost input. Cover task completion racing with a send through the existing lifecycle behavior.
- Cover mouse/touch Send and keyboard submission, empty draft, attachment-only draft, genuine submission pending/error, voice states and mobile keyboard dismissal. Check desktop and mobile, light and dark appearances.
- Add focused Console regression tests and run repository-required checks when implemented. Record actual visual/platform checks separately; no implementation, tests or UI verification were performed in this intake.

## factory · plan · 2026-11-29 02:53
### Behaviour
- Send remains Send when idle, running, completed or failed; running alone neither disables it nor adds busy styling. Empty drafts remain invalid under existing validation; attachment-only drafts retain existing validation unless already supported. Voice recording Stop remains recording-only.
- Pointer Send and keyboard submit use the existing submission and server-side steering path. Each accepted follow-up is posted once, in order. Submission pending/errors retain real protection and preserve drafts; active-task polling must not keep per-message sending true for the task lifetime.
- Preserve lifecycle races: the server decides whether the message steers a still-running task or starts the next task after completion. Keep current response placement, worker targeting and task APIs.
### Scope
- Shared ChatComposer, ChatPage and chatController wiring plus focused Console tests. Remove composer task cancellation mode/wiring; leave Jobs execution controls and backend cancellation untouched.
- Preserve FT175 ready styling, FT48 keyboard dismissal, attachments, focus, editing, voice and accessible naming.
### Decisions
- Do not invent client steering queues or protocols. Keep genuine request pending guards, release them once a submission has been accepted rather than after the agent finishes if current lifecycle requires it. Inspect async polling carefully and separate background tracking safely.
- Remove dead composer-only stop API where no longer used, without changing unrelated execution controls. A frame running indicator may stay if it is independent of Send and does not interfere with voice.
### Checking
- Add regression coverage for idle/running/finished/failed Send appearance/action; multiple sequential steering submissions with unresolved tasks; no stop request; completion racing with submit; real pending/error and draft retention; empty and attachment-only validation; keyboard/touch dismissal and voice transitions.
- Run required Go format/vet/test, nsh check and scripts/test.sh (parallel suite; failed files retried individually by the script). Record actual UI/platform viewing separately; automated tests do not count as manual visual verification.

## factory · 2026-11-29 03:20
Built round 1 at b21dee50 (start point 324b6c5a), pushed branch factory/FT199-composer-keep-send-while-running.

- Send stays Send throughout task lifecycle. Removed composer-only task cancellation mode, glyph and wiring; kept Jobs/TODO and recording Stop controls and backend APIs.
- Submission guards cover the message request, not subsequent topic/route/status work. Guard ownership prevents an older completion releasing a newer submission. Existing server steering protocol is unchanged; accepted messages arrive once in order. History requests predating a new send cannot erase its optimistic message.
- Preserved keyboard/touch dismissal, focus, voice, editing, attachments and ordinary empty/attachment-only draft validation. Running frame beam stays independent of Send.
- Added seven focused running-send tests, updated composer/voice/mobile regressions, gallery and English docs.
- Installs: none; no manifest changes.
- Checks: gofmt, go vet ./..., go test ./... passed. nsh check passed. Full Console scripts/test.sh passed: 183 files, zero failures including existing Chrome paste coverage. After final edit-counter adjustment, seven affected files passed again. Manager independently reran the Go gate, nsh check and running-send regression file: all passed.
- Not checked: manual browser/desktop/mobile light/dark appearances, real backend/model steering. Headless tests are not manual visual verification.
- Outside-dir writes: coder reported project memory notes (FT199 note plus MEMORY.md update) in Claude's user memory directory; these were outside the requested worktree/TMPDIR restriction. Harness task outputs were written under /tmp/claude-995. Observation also found /tmp/hsperfdata_morph and /tmp/legiod-history-measurements.json, recorded as written outside dir; attribution is uncertain. Nothing in /tmp was deleted.
- Initial credential push required per-command credential.useHttpPath=true; retry succeeded. No change to persistent user git settings.

## factory · review · 2026-11-29 03:34
head: b21dee50919aed622960f58e8d38355425c951f3
verdict: pass
notes:
- Claude Code reviewed all 11 changed files against origin/master (324b6c5a); no confirmed introduced findings. Branch merges cleanly with base; review made no code changes or commits.
- Checked Send action/appearance wiring, removed composer-only cancellation, sequential request ownership, history refresh guards, edits, focus, keyboard/mobile and voice behavior. Existing Jobs/backend cancellation controls remain unchanged.
- Go formatting, go vet ./... and go test ./... passed. nsh check passed. Initial full parallel Console run had an environmental Chrome startup failure (socket path too long); isolated rerun passed all six browser tests. Manager then reran the complete required scripts/test.sh with a relative TMPDIR inside the run directory: 183 files, zero failures, including Chrome.
- Installs: none. No settings or memory writes reported; harness output used its existing external temporary directory. No new top-level temporary paths observed.
- Residual risks: no manual desktop/mobile light/dark appearance check or real backend/model steering run. Late-refresh regression uses real sleep rather than controlled app timers, so its guard coverage is uncertain; that path was additionally inspected. Existing loadHistory/send race and attachment-only draft policy were not introduced here.
- Moved review/ → ready/; not merged or shipped.

## factory · 2026-11-29 07:14
Shipped ready/ → done/. Merge commit: 9577765764e3eb7ae16f29a74fb94c7306cd5c7a. Tag: v0.3.148. Atomically pushed master and tag.
Checks: each merge passed nsh check and affected Console tests; final merged base passed Go formatting, go vet ./... and go test ./..., plus the full Console runner (186 files, zero failures, including Chrome). Initial Go launch used a relative TMPDIR incompatible with cgo; rerun with an absolute run-local TMPDIR passed. No code fixes or coder calls were needed in this scheduled ship.
Linked issues/PRs: none. Branch retained (ship configuration does not include clean). Installs: none. Manual/native UI and real-model steering checks were not performed by ship; prior review limitations and advisory notes remain.
