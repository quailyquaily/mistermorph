---
branch: factory/FT410-ios-share-js-receiving-side
round: 1
---
# iOS share: JS receiving side for a future native share target (no native code)

## lyric · 2026-12-31

Split out of FT352 (which stays in backlog behind the FT351 gate). Implement only the part that works without macOS, signing, a device, or any iOS native code: make the Console JS/TS side ready to receive iOS shares through the existing `morph.share.*` host contract, so that when FT351/FT352 later add a native part answering that contract on iOS, no JS rework is needed. This item must not add, guess, or stub any iOS native artifact (no `.appex`, no `ShareViewController.swift`, no entitlements, no `nsh.json` `ios.extensions`): FT351 has not decided the App Group bridge shape (own Rust module vs nshm vs upstream change), and guessing it here would create rework or, worse, a fake "iOS share works" claim.

**Gate: none.** Unlike FT352 this item is intentionally native-free, so it does not wait for FT351. It also must not claim to unblock or pass any part of FT352's acceptance: no real-device share, no signed extension, no App Group handoff is in scope or may be reported as done.

### Current state (verified against `origin/master@eac2ec28a`)

- Android already works end to end (FT350, shipped): `ShareReceiveActivity`/`SharedFiles` stage files and text, `mobileHost` answers `morph.share.pending` / `morph.share.release` / `morph.share.read` / `morph.share.upload`, `platform.ts` exposes `pendingShares()` / `releaseShare()` / `onShareArrived()` behind the `shareTarget` feature, and `incomingShares.ts` + `chatController.ts` (`receiveShare` / `attachShare`) route a share into the new-topic draft (Topics) or `_solo` draft (Solo), never auto-send, never overwrite a non-empty draft.
- On iOS there is no native part, so `mobileHost.ts` `probeShare()` fails, `nativeShare` stays false, the `shareTarget` feature is not advertised, and `sharePending()` returns `[]`. The comment at `mobileHost.ts:375-377` still says "or the iOS app, is no share target" — which is now meant to become a conditional truth only when no native part answers.
- Two JS-side gaps remain even after a future iOS native part exists:
  1. **Foreground return is not polled.** `installIncomingShares` checks once at install and again only on `morph.share.arrived`. iOS cannot auto-switch into Morph after a share (FT351 Q3 / FT352 requirement 7): the user switches back manually, and the already-running app gets no `morph.share.arrived` (that event is Android `ShareReceiveActivity` telling a running app). So a staged iOS share sitting in a running Morph would never be picked up until restart. The JS side must re-check pending shares when the app comes back to the front (`onVisibilityChange` in `lib/platform.ts`, fed by `morph.visibility` from nsh `lifecycle` in `mobileHost.ts`).
  2. **The iOS-specific wording is hard-coded as permanent.** `mobileHost.ts:375-377` ("or the iOS app, is no share target") and `docs/app.md:152` ("The iOS app is not a share target yet") must be reworded to describe feature detection, not platform impossibility, so they stay true both before and after FT352 ships a native part.

### Required behaviour

1. **Feature-detected, not platform-detected.** The `shareTarget` feature on mobile must be offered exactly when the native part actually answers `morph.share.pending` (today's probe semantics in `mobileHost.ts`), with no `ios`/`android` branching in JS and no change to Android behaviour. On an iOS build with no native part (every build today) the feature stays off and nothing changes for the user. Update the `mobileHost.ts:375-377` comment to say the probe decides, naming Android `ShareReceiveActivity`/`SharedFiles` as today's only answerer.
2. **Re-check on foreground return.** When the app returns to the front (`onVisibilityChange` with visible/focused, and/or `isVisible()`/`hasFocus()` going false→true), re-run the pending-share check (`checkIncomingShares` in `lib/incomingShares.ts`) so a share staged while Morph was backgrounded — the iOS manual-switch flow — is offered without a restart. Dedupe must keep working: the existing once-per-run `taken` set, the `checking`/`again` guard, and `shareMeantFor`/Solo-missing questions in `chatController.receiveShare` are unchanged; repeated foreground returns must not duplicate insertion, and a share taken but not yet attached (e.g. the server/Solo question is open) must not be re-offered or lost.
3. **Contract unchanged.** `IncomingShare` (`platform.ts`: `id`, `files`, optional `text`/`subject`), `SHARE_TEXT_MAX` handling, `shareText()` composition (`subject\ntext`, subject-only, containment), draft rules (empty filled, non-empty appended, never overwritten, no auto-send, words-only share makes no topic, empty share declined with the existing notice) stay exactly as FT350 defined them. This item changes no semantics, only reachability: where a share can be picked up from (foreground return, any platform) and how the feature is described.
4. **Files stay future-proof but inert.** If a future iOS native part stages files, today's `morph.share.read`/`upload` calls in `mobileHost.ts` (`shareUpload`) would be invoked via `PickedFile.shared`. Do not build, mock, or test-claim an iOS file path in this item; just do not break the existing shared-file plumbing while changing (1)–(2). If the foreground re-check interacts with shared files (a files+caption share staged in background), the caption must still land per FT350 rule 3 and files must still upload as picked files.
5. **Copy stays honest.** No user-facing string may claim iOS sharing exists. `docs/app.md` "Share to Morph" section: keep "The iOS app is not a share target yet" as the user-facing truth for shipped builds, but reword surrounding text so it describes the feature-detected contract rather than naming iOS as permanently excluded (e.g. "a build whose native part answers is a share target; Android's does, iOS's does not yet"). No new i18n strings unless a changed string forces it; existing `chat_share_*` strings are untouched.
6. **No native code, no packaging changes.** Out of scope and forbidden in this item: anything under an `ios/` source tree, `ShareViewController`, entitlements/App Group, `nsh.json` `ios.extensions`, `build-ios.sh`, workflows. If the planner believes one of these is unavoidable for the JS work, stop and say why in the build report instead of adding a guess-shaped stub.

### Acceptance

- With a host that answers `morph.share.pending` (the existing `chat-share-target.test.tsx` harness, FEATURES including `shareTarget`): a text/URL share that appears in pending **after** the app has started is picked up on the next foreground return (`morph.visibility` visible+focused) with no restart, no `morph.share.arrived`, and no second insertion on a further foreground return. Topics → new-topic draft, Solo → `_solo` draft, nothing auto-sent, non-empty draft appended to.
- Without `shareTarget` (today's iOS situation): foreground returns cause no pending call, no error, no UI change; Android paths (`morph.share.arrived`, cold start) behave exactly as before.
- Cold-start behaviour unchanged: a share already pending at launch is still offered once, behind login if needed, exactly as today.
- `nsh check` passes in `web/console-nsh`; `web/console-nsh/scripts/test.sh` passes (at minimum `chat-share-target` plus any new/changed file, and the full suite per factory rules). Add test coverage for the foreground-return pickup and for the no-feature no-op; do not weaken existing `chat-share-target` cases.
- Report must state plainly: iOS users still cannot share to Morph (no native part), FT351/FT352 remain the gate for real iOS sharing, and this item only removes the JS-side blockers/rework. No device, signing, or App Group claim anywhere in the report.

### References

- FT352 (backlog, gated on FT351): the full iOS feature this item prepares for; its requirements 3–6 are the contract mirrored here.
- FT351 (backlog): spike that must still answer appex embedding / App Group bridge shape on macOS before any native code is written.
- FT350 (done, shipped `c07130be`): Android semantics this item must not change.
- Code on `origin/master@eac2ec28a`: `web/console-nsh/lib/mobileHost.ts` (`probeShare` ~L382, `sharePending` ~L396, feature list ~L826, `morph.visibility` emit ~L793), `web/console-nsh/lib/platform.ts` (`IncomingShare` ~L1046, `pendingShares` ~L1073, `onVisibilityChange` ~L584), `web/console-nsh/lib/incomingShares.ts` (`checkIncomingShares`, `installIncomingShares`, `taken` dedupe), `web/console-nsh/pages/chat/chatController.ts` (`receiveShare`/`attachShare` ~L2404), `web/console-nsh/tests/chat-share-target.test.tsx`, `docs/app.md` "Share to Morph (Android)" ~L152.
- Factory rules (`.factory/factory.toml`): Console changes run `nsh check` and `web/console-nsh/scripts/test.sh`; docs in English only.

## factory · plan · 2026-12-31 08:46

### Behaviour
1. Feature detection unchanged: `shareTarget` is advertised exactly when the native host answers `morph.share.pending` (existing `probeShare()` in `lib/mobileHost.ts`). No `ios`/`android` branching in JS. On every shipped build today (iOS has no native part) the feature stays off, `pendingShares()` returns `[]`, and nothing changes for the user. Update the comment at `mobileHost.ts:375-377` to say the probe decides, naming Android `ShareReceiveActivity`/`SharedFiles` as today's only answerer.
2. Foreground pickup: in `lib/incomingShares.ts` `installIncomingShares`, subscribe to `onVisibilityChange` from `lib/platform.ts`. When the app returns to the front — `isVisible() && hasFocus()` true (the same pair `topicActivity`/`chatController` use as "in front") — re-run `checkIncomingShares()`. Do not check when going to background/unfocused. This covers the iOS manual-switch flow where no `morph.share.arrived` ever fires. Android `morph.share.arrived` and the one cold-start check stay exactly as they are.
3. Dedupe invariants unchanged: the once-per-run `taken` set, the `checking`/`again` guard in `checkIncomingShares`, `takeIncomingShare`/`discardShare`, `shareMeantFor`, and `chatController.receiveShare`/`attachShare` are not modified in semantics. Repeated foreground returns must not duplicate insertion; a share taken but not yet attached must not be re-offered or lost (it is already out of `incomingShare` and in `taken`, and `checkIncomingShares` only offers the oldest not-taken share).
4. No-feature no-op: without `shareTarget`, `pendingShares()` already returns `[]` without calling the host and `onShareArrived` is inert. The new visibility subscription must likewise cause no pending call, no error, no UI change when the feature is absent. Guard on the feature/hosted state the same way `pendingShares`/`onShareArrived` do, or rely on those inert paths and prove it in the test by counting host calls.
5. Contract unchanged: `IncomingShare`, `SHARE_TEXT_MAX`, `shareText()`, draft rules (empty filled, non-empty appended, never overwritten, no auto-send, words-only makes no topic, empty declined with notice) stay as FT350 defined them. Do not touch `chatController.receiveShare`/`attachShare` semantics. Do not break shared-file plumbing (`morph.share.read`/`upload`, `PickedFile.shared`); a files+caption share staged while backgrounded must still land caption + uploads via the foreground check. Do not build/mock/claim an iOS file path.
6. Copy: `docs/app.md` "Share to Morph (Android)" (~L152): keep "The iOS app is not a share target yet" as the shipped-build truth, but reword the surrounding text to describe the feature-detected contract (a build whose native part answers `morph.share.pending` is a share target; Android's does, iOS's does not yet). No new i18n strings; existing `chat_share_*` strings untouched. No user-facing string may claim iOS sharing exists.

### Design
- State owner: `incomingShares.ts` keeps `taken`, `checking`/`again`, `installed`. The visibility subscription is added once inside `installIncomingShares` (guarded by the existing `installed` flag), alongside the existing `onShareArrived` subscription. No new module, no new signal.
- `onVisibilityChange` listeners receive no payload; read `isVisible()`/`hasFocus()` at fire time (platform.ts keeps module-level `visible`/`focused` updated by `startVisibilityTracking` from `morph.visibility`, which `mobileHost.ts` emits from nsh `lifecycle()`). Fire `checkIncomingShares()` only on the visible+focused state.
- Invariants across retries/errors: `checkIncomingShares` already serialises via `checking`/`again` and swallows/logs errors; a foreground storm collapses into at most one extra pass. `taken` is only added in `takeIncomingShare`/`discardShare`, never by the visibility path, so re-checks cannot consume a share.
- Module boundaries: only `lib/incomingShares.ts`, the comment in `lib/mobileHost.ts`, `docs/app.md`, and `tests/chat-share-target.test.tsx` (extend `open()` with a way to stage a share without sending `morph.share.arrived`, e.g. a `stage(next)` helper, and to send `morph.visibility`). No changes to `platform.ts` unless a trivial export proves necessary (it should not).

### Scope
In: foreground re-check in `incomingShares.ts`; `mobileHost.ts` comment reword; `docs/app.md` reword; new tests in `chat-share-target.test.tsx` for (a) foreground pickup after start with no `morph.share.arrived`, no duplicate on a second foreground return, Topics and Solo destinations as existing cases assert; (b) no-`shareTarget` foreground no-op (no pending call, no error, no UI change).
Out (forbidden): any `ios/` tree, `ShareViewController`, entitlements/App Group, `nsh.json` `ios.extensions`, `build-ios.sh`, workflows, packaging; any change to FT350 draft/attach semantics.

### Decisions
- Trigger condition is `isVisible() && hasFocus()` (both true), matching requirement 2's "visible/focused" and the codebase's existing "in front" pair, rather than `isVisible()` alone: on mobile `morph.visibility` maps `visible = state !== "background"`, `focused = state === "active"`, so visible-only would also fire on the "inactive" state (e.g. permission prompt) before the user is actually back. Default taken: both must be true.
- The subscription lives in `installIncomingShares`, not in `chatController`, because share pickup already lives there and `installed` gives once-only semantics; `onVisibilityChange` returns an unsubscribe that this install-once path intentionally does not use (same as `onShareArrived`).

### Checking
- `nsh check` in `web/console-nsh`.
- `web/console-nsh/scripts/test.sh` (the required full run; do not substitute serial `nsh test` over the whole suite). At minimum `chat-share-target` must pass with the new foreground and no-feature cases; do not weaken existing cases.
- Go-side factory test command `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` is unaffected by JS-only changes but the manager will run it; keep Go files untouched.
- Manual: none possible (no device/native part); state that in the report.

## factory · 2026-12-31 09:08
Built on `factory/FT410-ios-share-js-receiving-side` (commit `2a44b2cf5`), pushed. Moved to `review/`.

What changed:
- `web/console-nsh/lib/incomingShares.ts`: `installIncomingShares` now also subscribes to `onVisibilityChange`; when the app is back in front (`isVisible() && hasFocus()`) it re-runs `checkIncomingShares()`. No check on the way to background or when only shown-but-unfocused. The once-per-run `taken` set, the `checking`/`again` guard, `takeIncomingShare`/`discardShare`, and `chatController.receiveShare`/`attachShare` are unchanged, so repeated foreground returns cannot duplicate insertion and a taken-but-unattached share is neither re-offered nor lost. `resetIncomingShares` (tests only) now also drops this subscription. Android `morph.share.arrived` and cold-start behaviour are untouched.
- `web/console-nsh/lib/mobileHost.ts`: comment at the share section reworded — the boot probe (`probeShare`, answering `morph.share.pending`) alone decides `shareTarget`, not the platform; Android `ShareReceiveActivity`/`SharedFiles` named as today's only answerer. No behaviour change; no `ios`/`android` branching added.
- `docs/app.md` ("Share to Morph (Android)"): keeps "The iOS app is not a share target yet" for shipped builds, and now describes the feature-detected contract (native part answering `morph.share.*`, checked once at start; shares looked for at start, on announcement, and on each foreground return; only Android has such a part today). No new i18n strings; `chat_share_*` untouched.
- `web/console-nsh/tests/chat-share-target.test.tsx`: harness gained `features` override, a `stage()` helper (host given a share, app told nothing), an `asked()` pending-call counter, and `leave`/`comeBack` visibility helpers. Six new cases: foreground pickup after start with no `morph.share.arrived` and no duplicate on further returns (Topics new-topic draft); Solo destination on foreground return; non-empty draft keeps its words and the share's follow; files+caption staged while away attach once despite repeated returns; a share waiting on the Solo-missing question survives foreground returns and attaches once answered; a host without `shareTarget` is never asked (0 pending calls, no UI change). No existing case weakened (file: 35 tests).

Decisions: foreground means visible *and* focused (the pair the rest of the Console uses for "in front"), not visible alone — on mobile `morph.visibility` is `visible = state !== "background"`, `focused = state === "active"`, so visible-only would also fire while inactive (e.g. a permission prompt). Subscription lives in `installIncomingShares` beside `onShareArrived`. No `platform.ts` change was needed.

Installs: none beyond what the repository already pins.

Tests:
- `nsh check` in `web/console-nsh`: pass ("No type errors").
- `web/console-nsh/scripts/test.sh`: pass — 278 files, 0 failed, 289s. `chat-share-target.test.tsx`: 35 passed, 0 failed.
- Go factory test (`gofmt` clean, `go vet ./...` pass, `go test ./...`): one pre-existing failure, `TestAchievementsHook` in `internal/plugins` (earned-badge count on 2026-12-31). It reproduces identically on unmodified `origin/master` (`eac2ec28a`) and this branch changes no Go files, so it is not caused by this item; left for the review/base to see, not fixed here.

Not checked: no device, no signing, no App Group — there is still no iOS native part, so iOS users still cannot share to Morph. FT351/FT352 remain the gate for real iOS sharing; this item only removes the JS-side blockers (foreground pickup and permanent platform wording) so a future native part needs no JS rework. The Console UI was not looked at on a device (this change is reachability only; the harness renders the same UI the existing tests drive).

## factory · review · 2026-12-31 09:17
head: 2a44b2cf5b709618dca9e17a71a885d7cb5cbbf6
verdict: pass
notes:
- [P3] web/console-nsh/tests/chat-share-target.test.tsx:478: the pending-call baseline is recorded after `leave(app)`, so a future regression that queries pending on going to background (before a share is staged) could still pass; invariant: going to background or visible-but-unfocused must not trigger a pending query. Current implementation holds; test-coverage gap only.
- [P3] internal/plugins/plugins_test.go:1120: `TestAchievementsHook` fails identically on this head and on `origin/master` (2026-12-31 earns extra year-end/hat-trick badges: 4 of 64 vs expected 2); baseline failure, not caused by this branch (no Go files changed).
Tests in review: `nsh check` clean; `web/console-nsh/scripts/test.sh` 278 files 0 failed (259s, after the script's own retries; two first-pass UI flakes — `chat-solo-threads-popup` JS budget timeout, `mobile-nav-sink` expected true to be false — passed on rerun with no causal link to this diff); `chat-share-target.test.tsx` 35/35. Diff is 4 files (incomingShares.ts, mobileHost.ts comment, docs/app.md, test file), no `never` paths, no ios/ native artifacts or `ios.extensions`, `git diff --check` clean. No installs. Not checked: no device/signing/App Group — iOS users still cannot share; FT351/FT352 remain the gate. Review made no file changes; worktree clean at the reviewed head. Outside dir: test script Chrome symlinks under /tmp (auto-removed).
