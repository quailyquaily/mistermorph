---
branch: factory/FT207-mobile-solo-threads-single-popup
round: 1
---
# Mobile Solo: one Threads activation opens exactly one popup

## factory · 2026-11-29 12:52
Recorded from the owner's NEW Morph UI fix request. Requirements only; commit and push factory_board. No implementation, build, review, release or shipping in this intake.

### Reported defect and required behavior
In Solo mode at a mobile viewport, clicking/tapping Threads reportedly opens its popup twice. One intentional activation must open exactly one Threads popup, with normal dismissal and repeatable reopening. The report does not establish whether this is duplicate input delivery, component mounting, transition behavior or another cause. Reproduce and identify the cause during implementation; do not prescribe event suppression or a debounce without evidence.

### Acceptance criteria
- With Solo and at least one work thread available, one Threads click/tap produces exactly one visible, interactive popup, one modal/backdrop layer and one opening transition. No stacked copy, second flash/reopen, doubled focus capture or duplicate overlay/back registration from the same activation.
- While open, further trigger activation must not stack another instance. After dismissal, the next independent activation promptly opens exactly one popup again. No arbitrary cooldown, permanently consumed click, stuck open flag, or accumulating listeners/overlays across repeated cycles.
- Preserve existing dismissal routes supported by this popup: outside/backdrop interaction, close/cancel if present, Escape where supported, and native/system Back where supported. One dismissal closes the popup fully, releases its modal/focus/back state, and does not immediately reopen it or navigate behind it from that same interaction.
- Choosing a thread closes the popup and opens that thread exactly once, preserving existing mobile return-to-Solo/Back behavior. Scrolling or canceling a touch must not select a thread or activate content underneath. Preserve labels, thread contents/order, availability rules, focus/accessibility behavior and localization.
- Switching mode/endpoint, navigating away or changing responsive layout while open must not leave an orphan/duplicate popup or stale handler. Returning to mobile Solo allows normal single-popup use. Preserve wide desktop Solo/thread layout and existing desktop navigation; do not introduce a mobile popup there.

### Regression checks
- Add an integration regression through the rendered Solo page and actual Threads trigger/popup, not only a mocked open callback. Assert instance/layer and opening-transition counts across the activation and animation interval, not just the final screenshot or final open boolean, so a transient duplicate cannot pass unnoticed.
- At 360/390-wide phone layouts exercise touch/pointer activation and mouse click. Where the host delivers a touch/pointer sequence followed by a compatibility click for one physical tap, prove exactly one open. Also prove independent later clicks/taps after dismissal still work, including prompt reopen and several open/close cycles. Test the actual affected adapter if the cause is platform-specific; synthetic double dispatch alone is not evidence of device behavior.
- Verify supported outside/close/Escape/system-Back dismissal paths, one-time thread selection/navigation, scroll/canceled gestures, no click-through, and cleanup after mode/endpoint/navigation/viewport changes. Preserve empty/no-thread trigger behavior and unrelated popup controls; do not suppress clicks globally.
- Check wide desktop mouse and supported keyboard activation/navigation for nonregression, plus phone keyboard/focus behavior where supported. Include both themes and existing localized labels; no unrelated visual redesign.
- During implementation run repository-required Go gates and Console nsh check plus scripts/test.sh as applicable, and focused adapter/native tests if changed. Record the browser/runtime, input type and actual viewport/device used for reproduction and verification; explicitly mark untested physical/native cases. A final stable screenshot or a single callback assertion is insufficient to prove no duplicate opening.

### Source evidence, relationships and limits
Inspected origin/master 7f5f95e353b65337ebeeb84b0d672687cf72fa56 and all existing factory item text/IDs at factory_board 10259e16. No existing item covers this exact defect; allocated after FT206, with prior maximum FT205.
- web/console-nsh/pages/chat/ChatPage.tsx owns threadsOpen, threadsButton, the chat-solo-threads-button onPress and PopupList with partID chat-solo-threads. These are investigation entry points, not a verified root cause.
- tests/chat-solo-mode.test.tsx already provides Solo/thread data and phone fixtures. Reuse/extend applicable mode and navigation coverage; inspect the current shared PopupList and host event paths during reproduction.
- FT186 introduced Solo, FT188 covers mobile return-to-Solo, FT203 covers thread-card activation and FT204 covers root Back; none requests this Threads popup fix. Preserve those behaviors and historical done records. FT206 independently removes the special Solo row from Topics mode, not this popup or the mode dropdown.
- No backend/thread lifecycle redesign, blanket event suppression, new popup system, implementation, tests or live-device reproduction in this intake. The duplicate-open symptom is owner-reported and has not been independently reproduced here.

## factory · 2026-11-29 13:10
Owner, quoted verbatim: “move FT207 back to backlog”. Moved new/ → backlog/; not built, no branch.

## factory · 2026-11-29 13:12
Owner, quoted verbatim: “move FT208 and FT207 to factory new/ let the factory do them”. Moved backlog/ → new/; not built, no branch.
From a reproduction attempt in the owner's checkout before this move (no code changed): on master 7f5f95e3, headless Chrome at 390×844, Solo mode, three work threads, one touch tap and one mouse click on chat-solo-threads-button each gave one chat-solo-threads layer, one list and one slide-in, sampled every frame for 1.5 s. The duplicate was not reproduced there; the Android app, a real device, a focused composer with the keyboard up and the owner's own data were not tried.

## factory · plan · 2026-11-29 15:09

### Behaviour
One mobile Solo Threads activation creates one interactive sheet/backdrop/open transition. Repeated activation while open does not stack; dismissal fully clears modal/history/back state; later activation reopens promptly. Thread selection navigates once after existing dismissal/history behavior. Mode/endpoint/layout changes discard stale popup state.
### Scope
Investigate rendered ChatPage, shared PopupList and runtime event/lifecycle paths. Fix evidenced duplicate-open or lifecycle defect narrowly, preserving wide layout, labels, scrolling, accessibility and unrelated popups. No debounce or blanket input suppression. Preserve FT208 navigation scope for its own item.
### Decisions
Intake-only wording describes previous intake, not this authorized build. Existing headless Chrome attempt did not reproduce the reported duplicate; investigate alternate actual render/lifecycle/layout paths and document reproduction limits honestly. Add regression coverage even if a physical device is unavailable; do not invent device proof.
### Checking
Rendered Solo integration at 360/390 phone layouts: count instances/backdrops and opening transitions throughout animation, compatibility input sequences, repeated cycles, one-time selection, dismissal routes and cleanup on mode/endpoint/layout change. Preserve desktop and empty states. Run configured gofmt/vet/go test gate, Console nsh check and scripts/test.sh. Explicitly report browser/runtime/input/viewport exercised and physical/native cases NOT TESTED.

## factory · 2026-11-29 15:09

Built and pushed head 116a536e (commits 40ab3698 and 116a536e). One activation now opens one mobile Solo Threads sheet without polling-driven repeat slide-ins. DialogLayer previously treated unchanged true open expressions as fresh openings after topic polls; reproduced in headless Chrome at 390x844: one tap over 30 seconds produced seven slide-ins on base, one with fix. This reproduces the symptom, not proof of the owner's exact device cause.

Also fixed stale reopening after mode/agent/layout changes, duplicate row choices, browser dialog Back state overwritten during navigation, and a row-owned history listener causing the 900ms fallback delay. Shared DialogLayer/PickerList and browser history changes preserve existing primitives; no debounce or global event suppression. FT208 page transitions left unchanged.

Tests: manager independently ran configured gofmt/vet/go test gate on final head: pass. Coder reports nsh check and required scripts/test.sh passed on final head (191 files, 0 failed); attachment parallel-test flake passed alone and reproduced on base (4/40 changed vs 3/40 base). Added 17 rendered Solo popup tests and three browser-history tests, with mutation checks. Headless Chrome sampled intermediate frames, polling, input, dismissal, navigation, resize and rotation at 390px and repeated cycles at 360px; Light and Midnight screenshots inspected. Simulated Android/iOS tests are not native-device evidence.

Installs: none; no manifest changes. NOT TESTED: physical devices, Android APK/iOS app, real software keyboard, Safari/Firefox, desktop native window, screen readers, owner's own data. Review shared popup lifecycle and browser history-state preservation, plus selection/dismissal ownership.

Outside dir: harness command output observed under /tmp/claude-995; other observed shared temporary paths are recorded in the run outside list, not deleted. No shared temporary directory or cache cleanup performed. Moved new/ → review/; nothing merged or shipped.

## factory · review · 2026-11-29 15:35
head: c553427bfedc35ec7e51a93b4cd8415b25695f0e
verdict: pass
notes:
- Claude Code reviewed all 10 changed files in origin/master...HEAD against the request and plan using review-code. No qualifying findings.
- Merged origin/master 2e3f142f into the item branch, preserving both sides of the ChatPage import conflict, and pushed merge c553427b. Master's change is the Solo dashboard/toolbar, not FT208.
- Required gofmt, go vet and go test -count=1 ./... passed (172 packages). nsh check passed. Required Console scripts/test.sh passed: 191 files, 0 failed. Earlier absolute-TMPDIR Chrome socket-path failures were resolved by using the same TMPDIR as a relative path; final full run passed without isolated reruns.
- Reviewer independently reproduced polling-driven repeated opening transitions on base in headless Chromium at 390x844: four slide-ins over 17 seconds versus one on head. Frame sampling, dismissal/reopening, Back/Forward/reload, viewport changes, keyboard selection and touch drag checked; double-click at 360x780 checked. Playwright WebKit also checked; this is not Safari/device evidence. Scratch mutation checks failed 10/17 popup tests with base ui.tsx, 4/17 with base ChatPage.tsx.
- Installs: none. NOT TESTED: physical Android/iOS, APK/iOS app, real software keyboard, screen readers, Safari itself, Firefox, native desktop window, owner's data, system-canceled touch. Polling cause is reproduced, but not proven to be the owner's exact device cause.
- Outside dir: Claude harness temporary output recorded in the review run outside list; shared temporary paths not deleted. Recovered by removing the previous review-FT206 worktree. Moved review/ → ready/; no base merge, tag or release.

## factory · 2026-11-29 23:01
Shipped on the owner's word, with the other items in ready/ (FT205–FT210). Merge commit 855e8074, tag v0.3.150, master pushed at d6ad8cfc. One conflict, in host.js: two unrelated functions added at the same place; both kept.
On the merged master: gofmt, go vet and go test ./... pass; nsh check passes; scripts/test.sh ran 197 files with one failure, scripts/color-steps.test.mjs on a border colour in master's own CoContributors.tsx, fixed in d6ad8cfc and re-run alone (the whole suite was not run again after that one-class change). No linked issue or pull request. Branch kept (ship has no clean action).
