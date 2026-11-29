---
branch: factory/FT204-root-back-to-topics-or-solo
round: 1
---
# Back from other navigation roots returns to Topics or Solo before app exit

## factory · 2026-11-29 07:42
Recorded from the owner's Morph UX fix request. Requirements intake only: add to new/, commit and push; no implementation, build, release or shipping in this intake.

### Owner request
On root pages other than Topics or Solo, using the back gesture should return first to Topics/Solo rather than exit the app. Interpret the primary Topics/Solo destination according to the existing active mode/preference. Preserve ordinary nested-page back navigation; do not introduce gesture traps on the primary Topics/Solo root or change its existing exit behavior. Include platform scope based on actual app back/gesture handling and meaningful regression cases.

### Acceptance criteria
- In the native Console, Back on an authenticated endpoint navigation root other than the primary Topics/Solo destination returns to that endpoint's primary Topics/Solo destination instead of falling through to native app exit. This applies both after switching among root pages and when launching/restoring directly onto another eligible root with no prior in-app history. Do not walk backwards through previously visited root tabs or use history length to classify a root.
- Determine eligibility from the existing page hierarchy and live page state, not URL depth alone. Cover Contacts, TODO, Memories, Skills, Stats, Audit and the Settings sections index. A Settings section address can still show its index; a contact, task, memory, skill or other detail can share its parent's address. Existing nested-page actions must take precedence over the new root fallback.
- Resolve Topics versus Solo from the existing active primary mode/preference for the current endpoint, where available; do not hard-code Solo globally, introduce a new user setting, or reopen an arbitrary last ordinary topic as the primary destination. Topics is the endpoint's chat list (`/e/<ref>/chat`); Solo uses the existing Solo identity/route and availability rules. With no explicit Solo primary selection/preference, use Topics, the existing phone root default. Missing/unavailable Solo must safely fall back to Topics. Preserve endpoint identity and existing submit-endpoint mapping; never reuse another endpoint's remembered state.
- This is a lowest-priority root fallback: existing keyboard handling, dialogs, sheets, More/agent menus, leave guards and eligible page/detail Back actions keep their current precedence and semantics. In particular, contact/task/etc. detail first returns to its index, Settings section first returns to the sections index, Skill Store and Logs retain their current parents, and a topic opened from Solo retains FT188's return-to-Solo behavior. Only a subsequent Back from an eligible non-primary index invokes this requirement.
- At the actual primary Topics/Solo root, this new fallback is ineligible immediately, including while the departing root is still animating out. Do not bounce back to the prior root, alternate Topics and Solo, repeatedly consume Back with a no-op, or add a second exit confirmation/double-Back gate. Existing Back actions already belonging to Topics/Solo remain unchanged: this item does not reclassify every Solo/topic conversation as a root or remove its existing parent action. When no existing action applies at the primary root, Android Back remains native and may leave the app; iOS must not claim an edge swipe solely for this fallback.
- Keep root-page toolbar/back-arrow visibility and bottom-navigation visibility unchanged; this request adds native Back/gesture routing, not a visible back arrow on every root. Preserve existing nested controls and unrelated gestures.

### Platform scope
- Android: the system Back button and either-edge OS navigation gesture share `BackHandler` in `lib/systemBack.ts`; both must invoke the same root fallback. Apply consistently at phone and wide/tablet native window sizes, since this handler is platform-based, not limited to the phone breakpoint. Do not change native exit/predictive-back behavior when the app has no eligible action.
- iOS: extend the existing app-managed left-edge swipe through the same action eligibility/priority. Retain its edge/direction/distance/velocity thresholds, cancellation and scroll/tap isolation. Apply wherever this existing native handler is active, including wide native layouts; do not add a new OS Back or exit mechanism.
- Browser and desktop: leave browser Back/Forward, browser-native swipe history, desktop Escape and desktop navigation unchanged. A narrow web viewport alone must not activate the native fallback. No native gesture framework or navigation-history redesign.
- Login, setup/repair, endpoint Overview, preview/gallery and unknown/shellless routes are not ordinary endpoint navigation roots and must not acquire a fallback that bypasses guards or traps the user when no usable endpoint exists.

### Regression checks required during implementation
- Parameterize the eligible root indexes on Android: first Back reaches the correct primary destination from direct entry, restored entry and root-to-root navigation, without invoking exit or visiting intermediate tabs. Include empty/loading/error content and a wide native window.
- Cover Topics default and the existing explicit Solo primary state if available, missing/unavailable Solo fallback, endpoint switching and submit-endpoint mapping. Demonstrate that an ordinary remembered topic does not become the primary target.
- Exercise Android Back button and equivalent gesture event routing; verify listener eligibility is released at the primary root and subsequent Back is unhandled when no pre-existing action applies. Cover fast/repeated Back and outgoing-page animation scopes without duplicate navigation or loops.
- Cover nested detail → index → primary, Settings section → index → primary, Skill Store → Skills → primary, Logs → Settings parent/index using its existing hierarchy, and Solo-origin thread/topic → Solo with unchanged existing semantics. Include same-path detail state and Settings index retained under a section URL.
- Cover overlay/sheet/More dismissal and keyboard-first behavior before root navigation, plus canceled leave guards. These must not navigate away underneath an active overlay or discard unsaved work.
- Cover iOS eligible-root swipe, ineligible primary root, canceled/short/vertical/non-edge gestures, and ordinary detail swipes. Retain existing threshold tests and add behavioral eligibility/routing checks; threshold-only tests are insufficient.
- Retain root toolbar/bottom-nav assertions and web/browser/desktop non-regression coverage. Run repository-required checks during implementation. Verify native Android and iOS behavior on device/emulator where available and explicitly report any unperformed native/visual checks; a harness test does not prove native exit or gesture animation.

### Evidence and compatibility
Inspected latest fetched `origin/master` at `31a944fb9cea0666e25188cfd3ad3a76d1dfddcb` and latest `origin/factory_board` at intake.
- `web/console-nsh/lib/systemBack.ts`: eligible registered actions drive Android listener lifetime and iOS edge-swipe capture. No eligible action currently means Android may exit. `SystemBackScope` excludes outgoing pages. There is no separate Android app-owned edge gesture.
- `web/console-nsh/lib/shell.ts`: `isMobileNavRoot`, `markMobileDetail` and `mobileDetailOpen` distinguish root/index from live detail state. `goTo` can restore the last ordinary topic; that generic behavior must not be blindly equated to the requested primary root. `switchEndpoint` defaults to the Topics list on phones.
- `web/console-nsh/lib/core/chat-topic-memory.js` stores the last topic per endpoint, not a dedicated Topics/Solo mode preference. No dedicated primary-mode preference was identified in the inspected shell/router/chat navigation code. Therefore Topics is the explicit default above; reuse any genuine existing primary-mode preference discovered during implementation, without inventing one from arbitrary topic history.
- `web/console-nsh/lib/router.ts`, `lib/mobileHost.ts` and `pages/chat/chatController.ts`: endpoint/guard/history semantics and FT188 Solo return provenance must remain intact. `App.tsx` starts Android Back and attaches iOS swipe handling.
- Relevant tests: `tests/mobile-back-subpages.test.tsx`, `android.test.tsx`, `ios-swipe-back.test.tsx`, `mobile-nav-roots.test.tsx`, `page-transitions-back.test.tsx`, `contacts-todo-switch.test.tsx` and Solo navigation coverage. Existing assertions that all non-primary roots reject native Back need narrowly updated expectations, not wholesale removal.
- This requirement intentionally supersedes FT169 only where it forbids app-handled native Back/edge swipe on non-primary navigation roots. FT169's root toolbar visibility, nested-page hierarchy and browser/desktop exclusions remain. FT188 and FT203 remain unchanged, including Solo-origin topic return behavior.

### Scope and ambiguity
Requirements only. No application/native code, tests, existing requirements or factory configuration are changed by this intake. No implementation checks have been run.
The owner's phrase "active mode/preference" has no dedicated counterpart in the inspected navigation code; the explicit Topics default and conditional reuse of a real existing Solo preference above are the intake interpretation. No new preference UI or persistence policy is requested. This is the only remaining product-model ambiguity; it does not authorize changing existing Back behavior within Topics/Solo.

## factory · 2026-11-29 08:02

Owner, quoted verbatim: “implement ft204”. Moved to `backlog/` so no factory build takes it: the owner has it implemented outside the factory, in their own checkout, as FT190 was. Since intake, the chat page has a real mode preference (Solo mode, `lib/stores/chatModeStore.js`, commit `cfbe7f40`), which is the "active mode/preference" this item asks for.

## factory · 2026-11-29 08:28
Owner, quoted verbatim: “finish? move to review/”. Built outside the factory, in the owner's checkout, by the session the owner asked ("implement ft204"). Commit ad6a695b on base cfbe7f40; pushed the item branch. Moved backlog/ → review/.
What it does: `lib/systemBack.ts` gains a last-resort Back action (`setRootBack`), asked only when no registered action applies; `lib/shell.ts` sets it (`rootBackTarget`): on Android and iOS, on an endpoint-scoped navigation root that is not the chat page and has no detail open, Back opens that endpoint's chat page (`/e/<ref>/chat`) with `openParentPage`. The chat page resolves Topics or Solo itself from the Solo mode preference added in cfbe7f40 (`lib/stores/chatModeStore.js`) and from whether the agent has Solo; no remembered topic is reopened. Ineligible on the chat page, also while its address is still being opened.
Decisions: the "active mode/preference" is the Solo mode of cfbe7f40, which did not exist at intake. The target is the chat page's own address rather than `/chat/_solo`, so a runtime without Solo falls back to Topics without extra code. 14 existing assertions that a non-primary root rejects Back were narrowed to "Back opens the chat page, the next Back is the system's" in android, mobile-back-subpages, page-transitions-back and contacts-todo-switch; `expectRoot` in mobile-back-subpages no longer presses Back on non-chat roots.
Tests: nsh check passes; required Console parallel runner: 188 files, 0 failed, including new tests/mobile-root-back.test.tsx (17 tests: the seven roots, a wide Android window, root-to-root without walking history, a remembered topic not targeted, repeated Back while the old page slides out, Solo mode and missing Solo, a second endpoint, skill store → Skills → chat, a sheet first, Overview ineligible, browser narrow and wide unchanged, an iOS non-edge drag). No Go change.
Not checked: any real Android or iOS device, native exit and predictive-back animation; the iOS edge swipe itself (the harness cannot perform one; it shares the decision code); loading and error content on the roots (empty lists only); a leave guard on a root beyond the existing Settings test; endpoint switching and submit-endpoint mapping beyond one test on a second endpoint. docs/console/page-transitions.md and web/console-nsh/PORTING.md were updated for the rule.

## factory · review · 2026-11-29 08:50
head: ad6a695b3b99f9d7444106121d6b1943d21d9c5f
verdict: pass
notes:
- [P2] web/console-nsh/lib/shell.ts:208: On wide native windows, rootBackTarget relies on mobileDetailOpen(), but Skills and Contacts mark details only on mobile layouts. An unsaved inline editor can therefore be unmounted by the root fallback without confirmation. Verified at 1280x800: /e/default/skills?skill=weather → Edit → type UNSAVED → Android Back (or iOS edge swipe) opens /e/default/chat and loses the draft; base leaves the editor open. Make the fallback ineligible, or ask first, while an unsaved inline edit is open. This remains nonblocking under the factory P0/P1 policy.
- Claude Code reviewed all nine changed files against origin/master cfbe7f40. No P0/P1 findings; no code changes or commits. No installs.
- Required Go formatting, go vet ./..., go test ./..., and nsh check passed. Full Console scripts/test.sh rerun passed: 188 files, 0 failed, 284s. Initial Chrome socket-path failures were infrastructure-only and resolved by giving TMPDIR as a short relative path; the complete runner was rerun successfully.
- Scratch-copy probes covered eligible error roots, wide/phone Settings leave guards, endpoint submit mapping, Solo/Topics modes, remembered-topic exclusion, repeated Back, overlay precedence and iOS routing. Loading states were not probed. No device/emulator checks: native exit, predictive back, real edge gestures and visual behavior remain unverified.
- Coder reported an unauthorized memory-note write outside the worktree during its first pass; no memory/settings writes in validation rerun. Harness temporary output outside dir was recorded for owner inspection; nothing in /tmp was deleted.


## factory · 2026-11-29 09:10
Shipped by explicit owner authorization: “Ship morph ready items”.
merge: 7f5f95e353b65337ebeeb84b0d672687cf72fa56
tag: v0.3.149
release-head: 7f5f95e353b65337ebeeb84b0d672687cf72fa56
Atomic push of master and annotated tag succeeded; remote master and peeled tag independently verified at release-head. Latest passing review still matches branch head. Claude Code completed final read-only pre-push verification: no P0/P1 release blockers, no unrelated or forbidden paths changed.
Checks: each item's affected Console tests passed; nsh check passed after each merge. Final required gofmt/go vet/go test passed; complete required Console runner passed 189 files, zero failures, including three Chrome files. FT203 Chrome card checks also passed (3/3). Initial FT203 targeted command included an unmatched chat-rich glob; corrected rerun passed (6 files). First atomic push could not resolve credential repository path; one retry with command-scoped credential.useHttpPath=true succeeded. No installs or code fixes.
Linked issues/PRs: none; nothing to close. Branch retained: clean is not configured in ship actions.
Known nonblocking review notes remain: FT203 P3 Android summary code-block tap may not navigate (source-traced, no device reproduction); FT204 P2 wide native inline unsaved edits may be lost on Back. Native devices, exit/predictive-back animations, real iOS gestures and screen readers were not validated in ship. User checkout and unrelated work preserved.
Moved ready/ → done/ after verified push.
