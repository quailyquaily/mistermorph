---
branch: factory/FT208-solo-thread-navigation-transitions
round: 1
---
# Solo ↔ thread: consistent forward and back transitions

## factory · 2026-11-29 12:54
Recorded from the owner's NEW Morph UX fix request: entering and leaving a thread from Solo mode lacks transition animation; add transitions in both directions. Requirements intake only; no implementation, build, review, release or shipping in this intake.

### Required behavior and scope
- On phone layouts, opening a thread from Solo uses the existing forward-detail motion: the thread enters from the right while Solo recedes to the left. Returning from that thread to Solo reverses the same motion: the thread exits right and Solo is revealed. Reuse the Console's existing transition primitives, easing and timing (currently 280 ms), not a new animation framework or a major visual redesign.
- Cover the existing Solo thread entry points: live/summary thread cards, thread source chips and selection from the mobile Threads popup. Any existing topic-chip entry using the same Solo-to-conversation flow must remain consistent; do not change its destination or classification. Popup dismissal keeps its own existing motion; the conversation transition runs once after the existing selection/dismissal flow, with no duplicate popup or page animation.
- Apply the reverse transition when existing navigation actually returns to Solo: toolbar Back, Android system Back/button/OS back gesture, iOS app-managed edge swipe, and browser history Back where supported by current routing. History Forward into the thread uses the forward transition. Preserve platform eligibility and current history/provenance semantics; do not add a new gesture, history entry, Back interception or return destination merely to obtain animation. Wide browser/desktop/native layouts should use the existing wide-layout entrance/exit convention consistently in both directions, without imposing the phone's stacked-page slide or changing the sidebar/detail arrangement.
- Animate only committed navigation. A canceled/insufficient swipe, canceled leave guard, or Back consumed by keyboard/dialog/popup dismissal does not start a Solo/thread page transition. Preserve existing overlay/keyboard priority, endpoint isolation, direct-entry behavior and FT188/FT204 Back semantics. Do not turn ordinary thread-to-thread changes or endpoint/mode switching into a fabricated Solo return.
- Maintain visible content throughout both directions: no blank frames, flicker, wrong-thread flash, Solo appearing twice, or duplicate/competing page/pane transitions. Keep departing content stable until its transition ends, without binding it to the incoming thread's data. Outgoing layers must not accept input, retain focus, expose duplicate content to assistive technology or keep stale Back handlers active; release temporary layers/listeners when done.
- The committed destination must become usable promptly; do not wait for a network fetch or add an artificial timer, debounce/cooldown or input lock to make motion work. Retain the existing thread loading/empty/error presentation. Rapid open/Back/reopen, navigation during motion, resize/rotation and breakpoint changes must settle on the actual latest destination without jumps to stale content, double navigation, stuck transforms or orphan layers. Reuse the existing interrupted-motion behavior.
- Honor the existing reduced-motion preference on entry and return, including changes while a transition is active: use immediate/no-motion navigation per the current Console convention, with identical content, focus and routing results. No new setting or motion-only delay.

### Acceptance criteria and regression checks
- Add integration coverage through rendered Solo entry controls and the real navigation/transition host. Assert one correctly directed transition per committed entry/return and stable outgoing/incoming content part-way through motion, not only the final route or a callback count. Cover live and summary cards, chips and the mobile Threads popup, plus supported browser history Back/Forward.
- Exercise toolbar Back, Android Back routing and iOS edge-swipe eligibility/commit/cancel; verify dismissal/keyboard/leave-guard priority and one return to Solo, with subsequent Back retaining its existing behavior. Test direct thread entry and normal Topics navigation for nonregression, and ensure endpoint/mode changes do not retain stale Solo return/animation state.
- At 360/390-wide phone layouts verify forward and reverse positions, no blank/flickering frames, one active input/focus/Back scope, stable messages and usable destination controls. Include loading, empty and error thread content, repeated/rapid entry-return and interrupted motion. Check wide layouts, both themes, resize/rotation, reduced motion enabled initially and enabled mid-transition. Preserve drafts and current scroll-restoration behavior rather than introducing a new persistence policy.
- During implementation run configured Go gates and Console nsh check plus scripts/test.sh, adding focused transition/Solo regression coverage. Inspect browser frames or equivalent intermediate visual samples in both directions; record actual browser/native runtime and checks performed. Explicitly mark untested Android/iOS gestures, physical devices and visual cases; mocked callbacks or a final screenshot do not prove smooth native motion or absence of intermediate flicker. No tests are run as part of this requirements-only intake.

### Source evidence and boundaries
Inspected factory configuration, current item conventions, AGENTS.md and origin/master 7f5f95e353b65337ebeeb84b0d672687cf72fa56 during intake. The symptom is owner-reported, not independently reproduced here; these are investigation entry points, not a verified root cause:
- docs/console/page-transitions.md documents the phone forward/reverse geometry, existing 280 ms easing, wide-layout entrance, reduced motion, outgoing-layer isolation and interruption behavior.
- web/console-nsh/pages/chat/ChatPage.tsx uses createPaneStack based on showChatPane; Solo and a thread may occupy the same conversation pane. Inspect this state boundary rather than assuming a route change automatically animates. Its Threads popup selects via afterListGone and openTopicFromSolo.
- pages/chat/chatController.ts owns openTopicFromSolo, soloReturn and leaveConversation. components/motion/PaneStack.tsx, components/frame/PageStack.tsx, lib/router.ts and lib/systemBack.ts own relevant motion/routing/back scopes. Recheck current code before implementation.
- Reuse applicable tests/chat-solo-mode.test.tsx, page-transitions.test.tsx, page-transitions-back.test.tsx, pane-stack.test.tsx and ios-swipe-back.test.tsx coverage.
- Preserve FT188, FT203 and FT204 navigation behavior. FT206 removes the Topics Solo row; FT207 separately fixes duplicate mobile Threads popups. This item must coexist with those requirements, not implement or redefine them. No backend/thread lifecycle change, new navigation system, interaction redesign or edits to historical done items.

## factory · 2026-11-29 13:06
Owner, quoted verbatim: “move FT208 back to backlog”. Moved new/ → backlog/; not built, no branch.

## factory · 2026-11-29 13:12
Owner, quoted verbatim: “move FT208 and FT207 to factory new/ let the factory do them”. Moved backlog/ → new/; not built, no branch.

## factory · plan · 2026-11-29 16:18

### Behaviour
Animate committed Solo-to-thread and reverse navigation with existing 280ms primitives. Hold stable departing content; isolate departing input, focus and Back. Preserve history/provenance, canceled navigation, unrelated topic switches, endpoint isolation, reduced motion and interrupted-motion behavior. Wide layouts keep existing entrance convention.
### Scope
Console conversation presentation, minimal committed navigation state, regression tests and English documentation. No new routing framework or backend changes. Preserve FT188/203/204 and FT206/207 behavior.
### Decisions
Solo and threads currently share conversation pane level 1, so showChatPane changes alone cannot animate them. Reuse primitives with a scoped conversation presentation boundary and frozen outgoing content; avoid duplicated live controllers, fabricated history or timer-based navigation locks. Intake-only wording describes completed intake, not this build authorization.
### Checking
Rendered controls and real transition host, intermediate frames/content and inert outgoing scope; cards/chips/popup, history, Back/swipe eligibility and cancellation, overlays, rapid reversal, resize, reduced motion. Run configured Go gate, nsh check, scripts/test.sh. Inspect real browser intermediate samples in both directions; explicitly mark untested devices/visual cases.

## factory · 2026-11-29 16:18

Built committed Solo/thread forward and reverse transitions with existing motion primitives, frozen departing content and inactive outgoing input/focus/Back scope. Preserved routing/provenance and added regression coverage plus transition documentation. Wide Solo entrance also runs with dashboard closed.

head: c86a689e
Tests: manager independently verified configured gofmt/vet/go test gate, nsh check, and required scripts/test.sh on committed tree: 190 files, 0 failed. Earlier coder runs exposed and fixed Android direct-entry and test-expectation regressions; focused regression now included.

Installs: none unpinned. Browser headless Chrome intermediate-frame/content/scroll checks performed in both directions, popup/history, light/dark; some secondary scenarios used earlier branch builds. NOT TESTED: real Android/iOS gestures/devices, GPUI, Safari/Firefox, screen readers, wide history Forward, endpoint switching mid-slide, IME composition, comprehensive themes. Known limitation: unusual history/pane restacking may lose outgoing scroll. New-topic creation and deletion returns do not animate. Review frozen presentation, interrupted navigation, route timing and focus isolation.

Process deviations: coder single-file tests/builds/browser probes used real HOME, unlike required throwaway HOME; reported agent-memory writes and possible Chrome crash-report setting modification, plus Go telemetry modification of uncertain origin. Manager verification used throwaway HOME/XDG; temporary system paths observed are recorded in outside list, not deleted. No user-setting cleanup attempted. No merge or ship.

## factory · review · 2026-11-29 16:35
head: c86a689e3213c497a79714f2501f434e73394e06
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/chatController.ts:1381: openTopicFromSolo turns before Solo-mode classification rejects an ordinary topic. Example: press the Recipes chip (topic-2, not a Solo thread) in Solo mode on a phone: Chrome shows incoming Solo 390→0 over outgoing Solo 0→-117, although history replaces back to /chat/_solo. The next Threads-popup selection also resets departing Solo scroll from 3019 to 0. Avoid turning for a rejected topic, or cancel the turn.
- [P2] web/console-nsh/pages/chat/chatController.ts:3619: resetConversationSlot reads the old route when async route checks outlast the slide, leaving Solo in slot 2 and restacking its scroller on entry. Example: Chrome 390×844, Topics mode, /auth/me delayed 400ms; Trip plans → Back → Solo row → thread chip changes departing Solo scrollTop 6520→0 on the first frame; without the delay it stays 6520. Reset to slot 1 at the list regardless of pending route, or repeat after route commit.
- [P2] web/console-nsh/pages/chat/ChatPage.tsx:681: separate ChatHistoryList instances sharing a memory key no longer consistently clear Solo's saved position on topic changes. Example: Chrome Solo scrolled to 5753, open a short thread by chip, Back: head returns to 5753/7670, base to newest 7868/7868; a long 20-task thread instead clears head's memory and returns to 7940/7940. Clear saved position when a turn changes topic to preserve existing policy.

Claude Code reviewed all 16 changed files against origin/master (2e3f142f, also merge base), with the review-code skill. No P0/P1 findings; moved review/ → ready/ per factory priority policy. The three confirmed P2 defects above remain for the owner to assess before shipping. No source changes or commits made by reviewer; manager confirmed clean worktree and unchanged head. No merge or ship.

Validation (coder-run): configured gofmt/vet/go test gate passed (172 packages); nsh check passed; required parallel scripts/test.sh passed, 190 files, 0 failed, 479 seconds. Seven files passed on the script's isolated retry after failing in parallel. Chrome intermediate frames covered popup/chips, toolbar Back, history Back/Forward, focus, reduced motion enabled mid-slide and rotation. Headless probes covered interruptions, drafts and Back/swipe routing; scratch-copy gesture probes do not establish native runtime behavior.

Residual risks: real Android/iOS devices/gestures, GPUI, Safari/Firefox, screen readers, IME, themes, 360px and wide-layout frames untested in this review. Committed iOS test does not actually exercise edge-swipe commit/cancel; reduced-motion mid-slide is not covered by committed tests. Direction after reload is unknown, so history Forward may lack motion. Browser Tab into the aria-hidden but non-inert outgoing pane was not verified. A headless outgoing-input press was accepted; browser impact not established.

Installs: none. Temporary probe artifacts removed at end. No newly observed top-level system-temporary paths; existing coder harness system-temporary root recorded in outside inventory without deletion. Coder reports harness tool/background logs outside the run directory; no known settings, memory or telemetry writes. Earlier review worktree FT207 recovered by removing it as prescribed. Initial auth check outside a repository failed context resolution; rerun with explicit repository succeeded.

## factory · 2026-11-29 23:01
Shipped on the owner's word, with the other items in ready/ (FT205–FT210). Merge commit 6d001970, tag v0.3.150, master pushed at d6ad8cfc. Conflicts in pages/chat/ChatPage.tsx and tests/harness.ts with FT207 and the Solo dashboard; both sides combined.
On the merged master: gofmt, go vet and go test ./... pass; nsh check passes; scripts/test.sh ran 197 files with one failure, scripts/color-steps.test.mjs on a border colour in master's own CoContributors.tsx, fixed in d6ad8cfc and re-run alone (the whole suite was not run again after that one-class change). No linked issue or pull request. Branch kept (ship has no clean action).
