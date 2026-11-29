---
branch: factory/FT203-thread-card-navigation-and-loading-beam
round: 1
---
# Thread cards: full-card navigation and beam loading indication

## factory · 2026-11-29 07:32
Recorded from the owner's Morph UI fix request. Requirements intake only: add to new/, commit and push; no implementation or shipping in this intake.

### Owner request (verbatim)
thread card: remove the 'Open thread' button; make the entire card clickable to enter the thread; remove loading status at the right side of the card, instead use beam-style loading indication.

### Acceptance criteria
- Remove the separate visible "Open thread" button. The whole thread card, including its padding, heading, title, workspace and other non-interactive content, opens the same thread exactly once via the existing navigation callback.
- Provide keyboard-accessible full-card activation with appropriate navigation semantics, a meaningful accessible name including the thread title, a normal tab stop and a clearly visible focus indicator. Support the activation keys appropriate to the chosen semantic control; do not use a pointer-only click handler. Preserve screen-reader access to the thread's state and content.
- Any nested interactive control or link, including controls rendered in summary content, keeps its own pointer/keyboard behavior and must not also trigger card navigation. Do not create invalid nested interactive semantics or turn passive participant badges into worker-navigation controls.
- Replace the right-side running/loading status label and mark/spinner with a beam around the card, reusing the existing border-beam style/pattern rather than introducing a second animation system. There must be no separate right-side loading label or spinner while running. The beam must not intercept pointer events, obscure focus/content or alter card dimensions.
- Show the beam only for the existing active/running state and remove it when the state changes. Respect reduced motion: retain a meaningful static indication without continuous movement, using the existing pattern. Keep loading state available to assistive technology without restoring the removed visible label.
- Preserve appropriate non-loading state information: waiting-for-user indication and warning treatment, completion, failure/error details and canceled/stopped state must remain understandable. Do not blanket-remove the status container for every state or hide actionable/error information. Keep title, workspace, participant roster and summary content.
- Apply consistently to both live thread cards and terminal summary cards rendered by the shared component; summaries navigate but have no running beam once terminal. Preserve existing desktop routing and mobile return-to-Solo/back behavior.
- Verify pointer activation on multiple card regions, keyboard activation and visible focus, nested-control event isolation, absence of the separate button/right-side loading indicator, running-to-waiting/done/failed/canceled transitions, reduced motion, both themes and phone/desktop layouts. Add/update focused regression tests and retain source-chip and participant coverage. Run repository-required checks during implementation, and explicitly report visual/native checks not performed.

### Relevant source and existing pattern
Inspected origin/master at intake; these are source references, not an implementation plan:
- `web/console-nsh/components/chat/ChatSoloThread.tsx`: `ChatSoloThread` renders both `kind: "card"` and `kind: "summary"`; its root is currently a non-pressable `View`, the heading's trailing status renders `StatusMark` plus `stateLabel()`, and the footer renders the `chat-solo-thread-open` button calling `props.onOpen`. Participant badges are passive; `props.children` supplies summary content.
- `web/console-nsh/components/motion/BorderBeam.tsx`: existing decorative, pointer-transparent border beam. Uses `reduceMotion` for a static resting position rather than continuous animation. `components/chat/ChatComposer.tsx` already uses it around a running composer; `components/ui.tsx` exposes the button-oriented `BusyBeam` wrapper. Prefer the existing card-suitable border pattern; no new loading framework is needed.
- `web/console-nsh/pages/chat/chatController.ts`: `openTopicFromSolo` and `soloReturn` retain mobile return provenance. Reuse the existing callback flow rather than adding a navigation route.
- `web/console-nsh/tests/chat-solo.test.tsx`, `chat-solo-sources.test.tsx` and `chat-solo-participants.test.tsx` currently activate `chat-solo-thread-open` and/or assert the visible running status. Update those expectations to cover the card target while preserving their original behavior checks.

### Scope, compatibility and interpretation
- This intentionally supersedes FT189's instruction to preserve the separate Open thread button, and FT188's button-specific wording only. FT186 Solo behavior, FT188 mobile Back semantics and FT189 participant identity/roster behavior remain in force. Existing requirements are not edited.
- "Thread card" is interpreted as both variants of the shared `ChatSoloThread`; "loading" means its current `running` state, not `waiting` for user input. The owner did not specify beam geometry or new colors: reuse current theme/corner conventions. These are recorded defaults, not unresolved blockers.
- No backend changes, thread lifecycle redesign, participant navigation, unrelated UI redesign, code changes, test execution or shipping are authorized by this intake.

## factory · plan · 2026-11-29 08:08

Behaviour: Both live and summary cards navigate through existing onOpen exactly once when any noninteractive region is activated. Remove visible Open thread button. Provide normal focusable, meaningfully named navigation control with supported keyboard activation and visible focus, without nesting interactive controls. Preserve summary links/controls independently and passive participants. Only running cards show existing BorderBeam; hide running right-side mark/label but keep accessible state. Waiting/done/failed/canceled retain meaningful state and details. State transitions remove beam, reduced motion uses existing static pattern. Preserve existing routing/mobile return.
Scope: Shared ChatSoloThread, focused regression tests and affected existing tests; no backend/lifecycle/new routes/participant navigation or new animation framework.
Decisions: Follow current nsh 0.6 APIs and semantic controls; prefer a sibling stretched navigation control/overlay with isolated content controls if feasible, otherwise use framework-supported accessible full-card structure without invalid nesting. Reuse BorderBeam length/corner/theme conventions; no new palette. Intake-only restrictions describe the earlier intake, not this authorized build.
Checking: Exercise multiple card regions, keyboard/focus semantics, nested controls and summaries, all state transitions, absent old button/running label, roster/source regressions and reduced motion. Run nsh check and repository script full Console suite; gofmt/go vet/go test. Report unperformed browser/native/theme/phone visual checks honestly.

## factory · 2026-11-29 08:08
Built at ccb7fbfa. Full-card sibling navigation link plus non-focusable group press forwards noninteractive regions once; existing summary controls isolate their presses. Live running cards reuse BorderBeam; other states retain their marks/details. Source and participant regressions updated; native summary text made nonselectable to allow card taps. Routing unchanged.

Checks: nsh check passed. Required full Console scripts/test.sh passed: 187 files, zero failures, no retries, including Chrome tests. Required gofmt/go vet/go test passed in coder verification and independent manager verification (initial manager attempt timed out; rerun passed). No forbidden paths changed; one item-specific commit verified. No installs.

Browser fixture checked across four themes and phone/desktop widths; built Console with stubbed API checked light/dark, phone/desktop and mobile Back. Native Android/iOS/GPUI apps and screen readers were not exercised; failed/stopped visual states were not inspected in built Console. Native text selection behavior warrants review.

Process deviations reported by coder: early focused tests/Chrome probes and one aborted preliminary full suite used normal HOME; final suite used throwaway HOME. Some early commands lacked TMPDIR. Claude wrote memory outside the run directory and harness files in its own user configuration and temporary area; manager recorded the reported external temporary directory in outside for owner inspection, without deletion. No owner settings changes were authorized. First branch push failed credential path resolution; command-scoped credential.useHttpPath retry succeeded. No shipping performed.

## factory · review · 2026-11-29 08:26
head: ccb7fbfa8a460f94e1e2cb4a47c7a6b9deb4bdd2
verdict: pass
notes:
- [P3] web/console-nsh/components/chat/ChatMarkdown.tsx:69: Android summary code-block taps do not reach full-card navigation. Disabling text selection does not bypass the surrounding horizontal Scroll: Android HorizontalScrollView consumes ACTION_DOWN when it has a child and no tap forwarding reaches the card. Example: tap `make all` inside a fenced sh block in a terminal summary (not its Copy control); Solo remains open, while tapping a paragraph opens the thread. Source-traced through nsh 0.6.0 ScrollBox/TextBox and Android 14 HorizontalScrollView; not reproduced on a device. Preserve horizontal scrolling while forwarding a plain non-control tap to navigation. Similar table behavior remains unverified.

Scope: Claude Code reviewed all 12 changed files in origin/master...HEAD; base cfbe7f40, merge-base 6f31273d. Merge-tree confirms clean integration with current master. No P0/P1/P2 findings. Tracked worktree is clean; no commits or code changes made during review.

Validation: required gofmt/go vet/go test passed (172 packages). nsh check passed. First required full Console suite failed: Chrome rejected long TMPDIR socket paths, and chat-attachments had a flaky coverage assertion. A complete second suite with a shorter relative TMPDIR inside the run directory passed all 187 files, zero failures, no solo retries, including three Chrome files. Attachment test flaked 1/5 on both head and origin/master in isolated repetitions; treated as existing flakiness, not an introduced P1. Extra Chromium fixture probes passed padding/corners/heading activation, keyboard/focus/accessibility tree, reduced motion, card sizing, and phone taps.

Residual risks: native Android/iOS/GPUI apps and screen readers not exercised; iOS per-text selection interaction unresolved. Native summary text selection is now unavailable and copying requires opening the thread; accepted as a product tradeoff, not a specified defect. Review screenshots cover default theme only; failed/stopped states tested but not visually inspected. Short web text-selection drags may navigate within existing framework press slop.

Installs: none. Claude reports unavoidable harness writes to its user project area and temporary area outside the run directory; no memory or settings writes. External temporary root recorded in the run's outside inventory for owner inspection, without deletion. Ignored framework and paste-fixture outputs remain in review worktree. Initial auth status from outside a clone could not infer App installation; rerun inside clone succeeded. No shipping performed. Moved review/ → ready/ under factory policy (no P0/P1).


## factory · 2026-11-29 09:10
Shipped by explicit owner authorization: “Ship morph ready items”.
merge: f4ed586c74cf6457520ed4aa16c85ae301ec7f8f
tag: v0.3.149
release-head: 7f5f95e353b65337ebeeb84b0d672687cf72fa56
Atomic push of master and annotated tag succeeded; remote master and peeled tag independently verified at release-head. Latest passing review still matches branch head. Claude Code completed final read-only pre-push verification: no P0/P1 release blockers, no unrelated or forbidden paths changed.
Checks: each item's affected Console tests passed; nsh check passed after each merge. Final required gofmt/go vet/go test passed; complete required Console runner passed 189 files, zero failures, including three Chrome files. FT203 Chrome card checks also passed (3/3). Initial FT203 targeted command included an unmatched chat-rich glob; corrected rerun passed (6 files). First atomic push could not resolve credential repository path; one retry with command-scoped credential.useHttpPath=true succeeded. No installs or code fixes.
Linked issues/PRs: none; nothing to close. Branch retained: clean is not configured in ship actions.
Known nonblocking review notes remain: FT203 P3 Android summary code-block tap may not navigate (source-traced, no device reproduction); FT204 P2 wide native inline unsaved edits may be lost on Back. Native devices, exit/predictive-back animations, real iOS gestures and screen readers were not validated in ship. User checkout and unrelated work preserved.
Moved ready/ → done/ after verified push.
