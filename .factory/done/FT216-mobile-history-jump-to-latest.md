---
branch: factory/FT216-mobile-history-jump-to-latest
round: 1
---
# Mobile conversation history: direction-gated jump to latest

## factory · 2026-11-30 09:31
Owner requests requirements only: register in new/ and push factory_board. No implementation, build, merge, release, tag or shipping in this intake.

### Scope and visual intent
Add one floating icon button to the mobile topic conversation history, returning the reader to the latest bottom. This is the conversation's messages, not the Topics list, root-page navigation, a markdown/terminal scroller or the desktop chat. Apply to mobile topic histories using the shared history component, including read-only/job histories where present; position above their existing footer/toolbar instead of assuming an editable composer. No new unread counter, message fetching, notification system, navigation redesign or scroll engine.

Owner's screenshot reference is `1000019643.png` (accessible PNG, 864×340). Its specified visual intent is a small circular light floating surface with a downward chevron, at the right above the composer. The red arrow is an annotation, never UI. Capture only that control's intent, not the screenshot's unrelated UI. Use existing theme tokens, icon and button conventions for a light/raised surface in light theme and a legible equivalent in dark theme, with sufficient icon/background contrast. The image was accessible as a file during intake; no successful visual rendering was available, so its visual details here come from the owner's description. Do not depend on a machine-local image path at build/runtime.

### Required behavior
1. **Two conditions, both mandatory.** Let H be the current usable visible conversation scroll viewport height, and D the remaining scroll distance to the latest bottom. Show only when H > 0, D > 2 × H (strictly greater, not greater-or-equal), AND the reader has begun meaningful user-driven movement toward newer messages/the bottom. In the current chronological non-inverted list that means increasing content offset / decreasing distance under stable geometry. Finger motion is not the direction definition. Browsing upward into older history never reveals this button, even many screens from bottom. Opening/restoring a history far from bottom also starts hidden.
2. **User intent, not arbitrary scroll callbacks.** Derive direction from actual conversation scrolling caused by a user gesture (touch drag and its continuing inertial fling; wheel/trackpad or keyboard scrolling of that history where supported). A touch without displacement does not count. Composer editing, nested code/table/terminal scrolling and page/sidebar scrolling do not count. Offset changes caused by initial positioning, restoration/reapplication, navigation, automatic following, button activation, content insertion/streaming, row measurement, anchor correction, pagination or viewport/keyboard resizing must not arm/show it or be classified as a user reversal. Do not infer intent merely from a changed D or `onScroll`. Use existing input/scroll facilities; add only minimal provenance plumbing if current callbacks are insufficient.
3. **Direction lifecycle.** Once revealed by downward user movement while far away, keep it visible through that movement's end/pause while the two-screen distance condition holds; no arbitrary inactivity timeout. Fade out on meaningful upward user reversal or whenever D <= 2 × H, including near/bottom. Tiny touch noise, a zero delta and elastic bounce are not reversals. Use a small documented movement deadband/accumulation (default 8 logical px/pt of net user movement per direction), so jitter does not toggle opacity every event. Never delay hiding past the strict distance cutoff or use distance hysteresis that leaves it visible at/below 2H. After hiding for reversal or geometry/content changes, require fresh qualifying downward user motion to reveal it again. If content growth or keyboard shrink alone changes a previously ineligible distance to >2H, it remains hidden; an already visible eligible control may stay visible if the recalculated condition still holds. Reset gesture/direction state on topic, endpoint, scroll-container or mobile-mode changes and while loading/unmounted/outgoing/hidden panes; outgoing panes cannot keep an active overlay.
4. **Correct viewport geometry.** Measure the actual history area visible between the top bar and the current footer/composer/keyboard, in the same logical units as offsets. Existing history extends behind an overlaid composer: raw window/screen height or raw List height alone is not usable H. Exclude covered top/bottom room once, without double-subtracting insets. D uses the existing reachable latest-end target including the padding that clears the footer; it is zero at that target and clamps overscroll to nonnegative values. Recompute after keyboard open/close, orientation/window changes, browser chrome changes, composer growth, attachments, font size and safe-area changes. Invalidate/rebase direction samples for changed geometry/content so reflow is not interpreted as input. Zero/unknown sizes, empty/short content, first loading and full-load error show no button. Document the exact geometry mapping to the existing List/insets when implemented.
5. **Press returns to latest.** On activation hide/disarm immediately and use the existing conversation scroll-to-bottom path (`stickToBottom`/List end targeting and existing near/far policy), not a DOM-only `scrollTop` workaround or a second renderer. Reach the actual latest end after virtualized rows settle, with the last message clear of the footer, and resume existing follow-bottom behavior. It is acceptable/preferred to jump directly over a multi-screen distance rather than slowly traverse history. Intervening scroll callbacks must not reveal the control again. Do not submit a message, change topic, fetch pages, open/dismiss the keyboard, clear the draft/selection or steal composer focus. If a keyboard user activates it, avoid leaving focus on an invisible button; use an existing logical history focus target without opening the keyboard.
6. **Preserve reading.** While browsing history, streamed text, new messages, status/tool updates, completion reloads, older-message pagination and height changes above/below the view preserve the existing visible-message anchor and viewport offset. Arrival alone neither shows the control nor forces the reader to latest. Keep current auto-follow when already following, intentional send/load navigation and RAM-only position restoration; returning via this button intentionally resumes following. Showing/hiding the overlay does not reflow content, change scroll offset or alter history/footer measurements.
7. **Fade, layout and access.** Fade opacity in/out with the existing restrained motion conventions (default about 150ms); no slide/bounce or repeated animation restarts from duplicate reports. Reduced motion removes the fade and any animated jump. Put it above and clear of the measured composer/footer at the right conversation gutter, respecting keyboard, bottom/right safe area, mobile bottom navigation and other floating controls. No overlap with send/stop/attachments/footer actions; no full-width invisible hit-catching layer. Use at least a 44×44 logical-unit touch target, accessible localized name such as “Jump to latest” in English/Chinese/Japanese, button semantics, keyboard activation and visible focus. The chevron is decorative. As soon as hide begins it is non-interactive and absent from keyboard/screen-reader navigation, including during fade-out; opacity zero alone is insufficient. Only the actual visible target intercepts touches; surrounding history remains scrollable/selectable.

### Existing work and inspected sources
Inspected remote master `dabb976b2589cbbf6bcc8e15b30289801c57e8fd` and factory_board `05ccddc40909ec31f965948aba314af0cdadad5f`, `.factory/factory.toml`, `AGENTS.md`, and searched requirements across all board states. No existing item specifically requests this two-condition jump button. Recheck current sources before implementation.
- `web/console-nsh/components/chat/ChatHistoryList.tsx`: chronological virtualized List; stable IDs, `following`, `HISTORY_FOLLOW_THRESHOLD = 32`, anchor save/restore, `onScrollFromEnd(distance, viewport)`, List size/content/offset callbacks and `topInset`/`endInset`. The existing callback provides distance/size, not proven user-intent provenance. Its current broad follow heuristics alone are not sufficient direction evidence for this requirement.
- `web/console-nsh/pages/chat/chatController.ts`: `stickToBottom`, `scrollHistoryToBottom` (near/far 1.5-screen animation policy), `historyDistanceFromEnd`, `historyViewport`, `setHistoryScroll`. Reuse these paths and do not accidentally alter existing send behavior or thresholds.
- `web/console-nsh/pages/chat/ChatPage.tsx`: `History`, `ChatMain`, measured `composerRoom`/`footRoom`, overlaid footer, `barInset`, keyboard-frame handling, read-only/job footer and held outgoing panes. Relevant for usable H, overlay positioning and pane isolation.
- `web/console-nsh/lib/scrollMemory.ts`, `lib/navScroll.ts` and `components/ui.tsx`: existing restore/reporting, direction patterns and shared accessible button facilities; reuse appropriate primitives but do not connect this conversation action to root-nav compaction.
- `.factory/done/FT63-console-chat-scroll-jumps-during-running-task.md`: preserve stable row identity, anchor retention and follow/resume; do not reopen the scroll-jump problem or replace that mechanism. `.factory/done/FT121-remember-page-column-scroll-positions.md`: preserve same-topic RAM-only restoration and reset on selection changes. `.factory/done/FT172-scroll-responsive-mobile-bottom-nav.md`: related direction/jitter/motion conventions, but a separate root-navigation feature, not this button's eligibility logic. FT215 concerns Solo dashboard sections/pages, not history scrolling.
- Existing test entry points: `web/console-nsh/tests/chat-scroll-anchor.test.tsx`, `tests/fixtures/chat-scroll-anchor-app.tsx`, `tests/chat-history-older.test.tsx`, `tests/scroll-memory-pages.test.tsx`, `tests/mobile-nav-scroll.test.tsx`. Keep their existing contracts.

### Focused acceptance checks for implementation
- Deterministic eligibility/state tests at D below, exactly equal to and above 2H; downward start vs upward browsing; first far-away restore hidden; deadband/noise/zero/bounce; downward pause retains visibility; meaningful reversal hides; downward again re-arms only above threshold; cutoff during fade cancels interaction immediately. Unknown/zero H and empty/short/loading/error states stay hidden.
- Real shared-history fixture: upward several screens stays hidden, then meaningful downward reveals while still >2H, continuation hides at cutoff. A press from far away lands at latest and resumes follow; no reappearance from its own callbacks, no lost draft, duplicate action or changed topic. Assert desktop absence and topic/endpoint/container/outgoing-pane reset.
- Provenance and anchor regression: inject content growth/shrink, streamed updates, upstream remeasurement, older pagination and restoration/programmatic scrolls; none arms the button. Preserve visible message ID/offset while paused or browsing even when content dimensions change. Verify following readers still follow. Exercise nested scrollers without changing button direction.
- Geometry/layout: 360/390px phone widths, orientation/resize, keyboard open/close, multi-line composer/attachments, larger text, safe areas, job/read-only footer and mobile nav. Verify actual usable H/D and strict threshold after each change, no double-subtracted inset, no overlay/footer overlap and no layout/anchor shift.
- Accessibility/motion: both themes, localized name, 44-unit target, keyboard/focus, screen-reader state and reduced motion. During/after fade-out, hit-test and focus traversal reach underlying history, not a transparent control. Repeated callbacks/reversals do not flicker or restart transitions indefinitely.
- Run configured Go gates plus Console `nsh check` and `web/console-nsh/scripts/test.sh` when implemented. Inspect the running mobile-sized Console (including fades and keyboard geometry); report browser/native/device checks actually performed and limitations separately. Intake is Markdown only: no implementation tests or UI behavior verification claimed here.


## factory · plan · 2026-11-30 11:21
Behaviour
- Mobile shared conversation history starts hidden, including restoration; show only for proven meaningful newer-directed user scrolling (8 logical units accumulated net), with positive usable H and D strictly > 2H. Keep across pauses; hide/disarm on reversal, cutoff, inactive pane/loading/context reset; reflows rebase rather than infer intent.
- Derive actual input provenance using available nsh input/scroll facilities, including inertia and keyboard/wheel, excluding nested scrollers. Do not claim provenance solely from onScroll offsets or elapsed timers.
- Use current List end distance including end padding; usable H is actual List visible height minus measured overlaid footer and covered top bar once (not arbitrary top content padding). Document mapping. Resize/insets/content changes invalidate direction samples.
- Float an accessible localized 44-unit down-chevron target over history at measured footer + gutter, mobile only and only current pane. Fade 150ms (none reduced motion), remove interaction/accessibility immediately on hide. Activate existing List/controller end targeting, disarm immediately, restore follow, do not alter draft/focus/keyboard.
Scope
- Shared ChatHistoryList + ChatPage/controller minimal wiring, small pure state/provenance helper, existing localization catalogs, focused regressions and short English geometry documentation. No alternate renderer, root-nav changes, fetching, unread counts, broad scroll-engine rewrite or change to existing restoration/anchor behavior.
Decisions
- Existing section's “no implementation in this intake” describes completed intake, not this explicitly requested build. Implement detailed requirements. No linked GitHub sources.
- Prefer framework-supported input provenance; inspect nsh types/runtime rather than invent unsupported callbacks. If needed add minimal adapter scoped to conversation. Stable content/geometry excludes synthetic movement. Use direct end jump at far distance and existing near policy otherwise; reduced motion never animates.
Checking
- Deterministic strict threshold, deadband, reset, geometry/content/programmatic changes, pauses/reversals and nested input tests. Real shared-history fixture with far upward/downward scrolling, click-to-end/follow, anchor/content/restoration regressions, inactive/desktop absence, access/fade/reduced motion and measured footer geometry.
- Run configured Go formatting/vet/tests, Console nsh check and scripts/test.sh. Inspect running mobile-sized UI if facilities available; record exact checks and native/device/keyboard limitations honestly.

## factory · 2026-11-30 11:21
Built and pushed commit `773e9542`. Moved new/ → review/.

# FT216 report

Commit on factory/FT216-mobile-history-jump-to-latest (one, on top of origin/master dabb976b; merges clean, nothing to merge in). Not pushed.

## Changes (web/console-nsh, docs/console/chat-jump-to-latest.md)
- components/chat/historyJump.ts: pure rules (D > 2H strict, 8pt net, rebase on changed geometry) + state. JumpToLatest.tsx: fading face (inert) and a 44pt button that exists only while shown.
- ChatHistoryList: nsh drag/momentum/scroll-end/wheel/key events as provenance; zero-height list footer as end mark (the gap before it replaces the 20pt end padding, same content height); per-frame reports on phones, the existing follow/restore work still at most every 100 ms.
- ChatPage/chatController: wiring, `jumpToLatest` on scrollHistoryToBottom; page scrolls announce themselves. host.js `watchQuietTaps`: the browser's mouse press after the tap does not blur the composer or hit what is under. en/zh/ja label. PORTING row.

## Decisions
- H = list height - glass bar - measured footer float; D = the list's own end distance.
- Wheel/key input counts its own direction until onScrollEnd (1 s limit). Content change: that report, and one within 100 ms, only rebase.
- The list is a Tab stop only while it holds focus after keyboard activation (inset ring).
- Button bottom = the float's measured top (24pt fade between it and the composer).

## Installs
None.

## Tests
- gofmt, go vet, go test ./...: pass (throwaway HOME, modules from the local download cache).
- nsh check: pass. scripts/test.sh: 200 files, 0 failed, 396 s; chat-attachments failed beside the others and passed alone (known flake).
- tests/chat-jump-latest.test.tsx: 32/32; the last case (Android app, system bars) and a doc line were added after the full suite run, and this file was rerun.

## UI checks performed (Chrome, built site, stubbed API)
Touch drags, fling, wheel, Tab/Enter, PageUp/arrows/End, hide at 2H (1219 shown, 1212 hidden with line 1214), fade frames 150 ms both ways, hit through the fading face, tap/mouse with a focused draft, 500pt-tall window as a keyboard stand-in, 5-line composer, 320/360/390/844 wide, font size 5, dark, job and read-only footers, zh, reduced motion (0 s). Screenshots looked at: light, dark, job, focus, list focus.

## Limitations
- No Android/iOS device, emulator or desktop (GPUI) run: native keyboard, fling, TalkBack/VoiceOver, safe areas unverified. Chrome's safe-area override had no effect; Android insets only headless (works, not measured).
- Nested sideways scroller checked headless only (Chrome probe found no table in view). Streaming during a drag: rules only, plus staged updates headless.
- Phones' native apps get no wheel event from nsh. Keys that scroll the list by pointer position (focus elsewhere), and the part of a nested vertical scroller's drag passed on by the browser, do not arm it.


Manager verification: changed paths and sole item commit checked; no protected paths changed; configured gofmt/vet/Go test gate passed independently (initial cold-cache run timed out, rerun passed). No installs.

Process deviations: coder reports one note and index update in its own memory directory outside factory scope; no repository user data reported there. Harness output `/tmp/claude-995` tracked in outside list, not deleted. No native/device checks; browser and headless checks above only.


## factory · review · 2026-11-30 11:44
head: 773e95421cd8651acadbca42c10661de18c34ae3
verdict: pass
notes:
- [P3] web/console-nsh/host.js:671: A touch starting on the jump button that becomes a drag leaves the global click guard armed after pointercancel. The next scripted click (including saveFile's download link or pickFiles input) is prevented. Verified in Chrome: scripted download count 1; drag 60px from the button and retry download: still 1; complete another button press and retry: 2. Disarm on pointercancel/after pointerup and ignore untrusted clicks; add regression coverage.

Review scope: origin/master...HEAD, base/merge-base dabb976b, head 773e9542, all 12 changed files. No P0/P1/P2 findings. Branch merges cleanly with base; no code changes or commits made during review. Moved review/ → ready/ under factory policy (P3 is nonblocking).

Validation: gofmt, go vet, go test ./... passed (172 packages, 20 without tests); nsh check passed. Complete required scripts/test.sh rerun passed: 200 headless files, 2155 tests; 8 Node checks; 6 Chrome files, 25 tests; 0 failed, 381 seconds. Focused jump-to-latest suite 32/32. Initial suite exit 1 was Chrome socket-path length infrastructure failure; short relative TMPDIR resolved it. Initial parallel chat-attachments flake passed its automatic retry and the full rerun without retry.

UI verification: built web site/shared-history fixture in headless Chrome with stubbed API; upward/downward flings, strict 2H cutoff, activation to D=0/follow, mouse composer focus/draft, keyboard/history focus, programmatic/content-update provenance, 320/360/390/844 widths, multiline composer, job/read-only footer; light-theme screenshots inspected. No Android/iOS/GPUI/device run, native keyboard, safe-area or screen-reader verification; Firefox/WebKit, dark theme, live streaming during drag, attachments and larger text not checked in this review. Existing build checks do not replace these missing checks.

Installs: none unpinned; no manifest changes. Process outputs outside factory scope: coder harness temporary output and local harness session files, plus manager lock; no coder memory writes reported. Newly observed temporary paths were tracked in the run's outside inventory, not deleted. No merge, release or tag.

## factory · 2026-11-30 13:57
Shipped on the owner's word ("ship ready/ items").
- Merge commit: 2bb49cb69d01fd754de94f31716970980db3c926 into master, tagged v0.3.153 (with FT215 and FT216), pushed.
- The latest passing review's head matched the remote branch; the merge was clean.
- Its own tests ran as part of the full suite on the merged master below.
- On the merged master with both items: gofmt, go vet ./... and go test ./... passed (172 packages); nsh check passed; the Console's scripts/test.sh passed, Chrome included (202 files, 0 failed, 457s).
- Linked issues and PRs: none, so nothing to close. Branch kept (clean is not in ship). No installs.
- The review's P3 note stays open: a touch that starts on the jump button and becomes a drag leaves the click guard armed (web/console-nsh/host.js). Not checked in this ship: Android, iOS, the native keyboard, safe areas, a screen reader.
- Moved ready/ → done/.
