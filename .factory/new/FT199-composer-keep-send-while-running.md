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
