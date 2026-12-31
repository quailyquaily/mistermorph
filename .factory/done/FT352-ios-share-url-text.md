---
branch: factory/FT352-ios-share-url-text
round: 1
---
# iOS share extension: receive URLs and text into a new topic or Solo

## lyric · 2026-12-25 23:18

Align iOS with Android sharing: Morph appears in the iOS share sheet, and shared URLs/text land in the composer the same way as FT350 — new-topic draft in Topics mode, `_solo` draft in Solo mode, nothing auto-sent.

**Gate: do not build before FT351 answers yes (with evidence) on appex embedding and App Group handoff.** If FT351 ends blocked, this item goes back to backlog with that section quoted; do not implement on a workaround (no URL-scheme forced launch) without the owner's explicit say-so.

### Required behaviour (mirror FT350 semantics)

1. A native Share Extension with `NSExtensionActivationRule` covering WebURL and Text (files only if FT351 evidence supports including them within extension memory limits; otherwise URL+text for this item).
2. The extension extracts items via `NSExtensionItem` / `NSItemProvider` (URL, title when provided, plain text), copies/stages them into the App Group container, and completes. It must clearly distinguish "staged in Morph" from "sent".
3. The main app, on next activation, consumes the pending share exactly once through the same host contract as Android (`morph.share.pending` shape: items with text/subject and any file references), then routes it: Topics -> new-topic draft, Solo -> `_solo` draft.
4. Composer insertion identical to FT350: empty draft filled, non-empty draft appended to (never overwritten), `subject\ntext` composition, existing default body only when there are files and no text.
5. Limits/safety identical to FT350: 64 KiB text cap with safe truncation; URLs are plain text — no fetching, preview expansion, or scheme filtering by the app; nothing auto-sent (this is also the anti-phishing property).
6. Duplicate consumption guard: consume-once semantics across activation, extension completion, and relaunch; staged content removed after consumption or expiry.
7. UX copy sets the iOS expectation: after sharing, the user switches back to Morph manually (system limitation, confirmed in FT351). The share extension's completion state must not claim the message was sent.

### Out of scope

- Android changes (FT350).
- Opening Morph automatically from the extension.
- Background upload scheduling; upload happens through the existing composer/send flow.
- Rich/HTML text.

### Acceptance

- On a real iOS device: sharing a web page from Safari/Chrome to Morph stages `title + URL`; switching back to Morph shows it in the composer (new topic or Solo per active mode), unsent, draft-safe.
- Pure text share works; repeated app activations do not duplicate the insertion.
- No network request to the shared URL between share and send.
- Signed extension + main app ship together (both bundle IDs, App Group entitlement, provisioning) and pass the repo's iOS packaging checks; App Review guideline 4.4 considerations noted in the build report.
- Console tests for the shared pending-share contract pass (`nsh check`, `web/console-nsh/scripts/test.sh` per factory rules), plus any native-side tests the toolchain supports.

### References

- FT351 spike findings (gate — read its report section before planning).
- FT350 for the Android semantics this item mirrors.
- CC investigation 2026-12-25 on `origin/master@0b8f8dd86`: nsh 0.10.1 `ios.extensions` support exists (prebuilt appex embed/sign), repo currently has no iOS extension/App Group setup.


## factory · 2026-12-25 23:55
Moved to `backlog/`: FT351 ended blocked, so this item's gate is not met and it must not be implemented on a workaround. FT351's evidence, quoted:

## factory · 2026-12-25 23:54
Moved to `backlog/`: the item cannot be built here. Its own text makes a signed IPA with an embedded dummy `.appex` installed on a device (TestFlight or equivalent), a demonstrative App Group handoff into the main app, and observed share-sheet behaviour the acceptance, and says to document a concrete blocker rather than guess when that environment is missing. This factory machine is Linux x86_64 with no macOS/Xcode path: `xcodebuild`, `xcrun`, `swift`, `codesign`, `plutil` and `sips` are all absent, and `web/console-nsh/scripts/build-ios.sh` exits at once off Darwin ("the iOS app builds on macOS only (nsh's iOS runtime and codesign); CI builds it on macos-15"). The App ID `com.mistermorph.console` must also be re-registered with the App Groups and no additional extension provisioning/capabilities are currently enabled, and `nsh.json` has no `ios.extensions` or entitlements (`docs/release/ios_release.md` Part 2 even says "Capabilities: leave them all off"). The signing assets that can produce an App Store/TestFlight IPA live only as GitHub Actions secrets for `.github/workflows/build_ios.yml` (macos-15, Xcode 26, distribution certificate/profile and App Store Connect key); the factory must not change workflows (`never`), cannot run `gh` from a coder, and has no device/simulator to observe Q3. No signed IPA, appex embed, App Group read, or share-sheet observation can be produced or faked here, so FT352's gate cannot be answered by this run. Unblock it by running the spike on a macOS/Xcode 26 machine (or a `macos-15` workflow the owner approves) with a distribution/development identity, an extension provisioning profile and a device/simulator or TestFlight, then move it back to `new/`; the remaining document-only parts (exact `ios.extensions`, bundle IDs, `NSExtensionActivationRule`, App Group entitlement and provisioning to add) are listed in `nsh package --help` (repeat `--profile` per extension) and should be confirmed against that signed build, not inferred.
Unblock it by answering FT351 yes on a macOS/Xcode 26 machine with signing and a device/TestFlight (see above), then move FT351 and this item back to `new/`; do not build this item from documents alone.

## factory · 2026-12-31 22:00
Requeued at the owner's request behind FT351. Before implementation, check FT351 for evidence of both signed extension embedding and an App Group read through the host bridge. The existing main app CI run alone is insufficient. The original dependency still applies.

Reuse the JS receiving side shipped in FT410. Focus on the native URL and plain text path, including morph.share.pending and morph.share.release. Verify the unsent draft and consume-once behaviour on a device via TestFlight. Leave file sharing out of this iteration.

## factory · 2026-12-31 22:16
Moved to `backlog/`: the item cannot be built in this run. Its own gate says do not build before FT351 answers yes (with evidence) on appex embedding and App Group handoff, and not on a workaround without the owner's explicit say-so. FT351's latest section (2026-12-31 22:14, built and in `review/`) states explicitly that it does NOT answer Q1, Q2 or Q3 — all three remain pending: no signed IPA was made, no appex embed/sign was inspected, no App Group read through the host bridge was demonstrated, and no share-sheet behaviour was observed on a device/simulator. Its plan keeps FT352 gated until each is demonstrated separately; a main-app CI build alone satisfies none. This factory machine is Linux with no macOS/Xcode/codesign/device path, so this run cannot produce that evidence either. Unblock by completing FT351's signed probe on macos-15 (upload=false, submit=false) with the owner steps FT351 lists, evidencing embed, App Group read and share sheet separately, then move FT351 and this item back to `new/`; do not implement this item from documents alone.

## factory · 2027-01-01 00:32
Requeued at the owner's request. FT351's signing probe is now on master at 1f6df43e3. The signed build verified the embedded extension, both profiles and both App Group entitlements (https://github.com/quailyquaily/mistermorph/actions/runs/52978855506/job/164032783387). See docs/release/ios-share-extension-spike/README.md.

Start with the outstanding FT351 handoff check. Extend the isolated probe with a minimal native reader for the staged text and URL via morph.share.pending and morph.share.release, reusing FT410. Keep the probe out of release builds. Record what can be verified locally and what still requires macOS or device testing. Signing alone does not prove that the app reads the shared data. Retain the original prerequisite for the production feature.

## factory · plan · 2027-01-01 00:45
### Behaviour
1. Gate check first, recorded in writing: FT351 signing evidence DOES prove embedded appex + both profiles + both App Group entitlements on the probe branch. It does NOT prove Q2 (main app reads staged content via host bridge) or Q3 (device share sheet). Therefore this build does NOT ship the production FT352 feature in release builds. It extends the isolated, opt-in probe only, and retains the FT352 production gate: FT352 the production feature stays gated until a probe build demonstrates pending -> draft on macos-15/device.
2. Probe reader (the outstanding handoff check): a minimal native reader in the main app process that, when the probe build runs, reads what the probe extension staged and answers pending/release so the FT410 JS path can consume it. Opt-in only (workflow_dispatch share_probe=true, owner-run; workflow file is in never). Production nsh.json gains NO ios.extensions, NO entitlements; release builds unchanged.
3. Reader contract mirrors Android SharedFiles + mobileHost: ready shares oldest-first from <AppGroup>/shared/<id>/ (id ^[0-9a-f]{8,40}$, ready file required), {id, files: [], text?, subject?} omitting empty, 64KiB/1KiB UTF-8-safe caps on read, 30min staging / 3-day ready expiry, pending never consumes, release deletes exactly once and refuses malformed ids.
4. Consumption unchanged: FT410 JS routes Topics->new-topic draft / Solo->_solo draft, nothing auto-sent, no fetch/open/filter of URLs. Reader must not change JS semantics; prefer zero JS change if the hook sits below host.call.
5. Empty/error: no container/dir/shares => pending []; errors must not crash the app.

### Design
State owner is the App Group shared/ directory (writer ready-last, reader pending-reads/release-deletes); pending is a pure function of it. Invariants: no ready => invisible; pending never consumes; release id-validated and idempotent; caps on write and read; production build has no reader wired. The iOS native hook for host.call is the open question: verify what nsh 0.10.1 packaged runner offers (local Rust nshm vs embed C ABI vs platform host). If none exists without a custom runner, ship isolated probe sources + an honest blocker doc, no fake stub. Manager-established facts for the coder to verify: packaged iOS runner registers no host handlers; an app-owned Rust nshm imported from JS (nsh-extra pattern) is proven in this repo.

### Scope
In: probe reader (pending+release), <=probe README evidence + owner steps, Linux reader-logic tests, ios_release.md one-liner only if false. Out: production feature in release builds, files, workflow edits (document for owner), Android changes, JS semantic changes, any unevidenced device/signing claim.

### Decisions
URL+text only, files: [] always. Probe-only via share_probe dispatch. Reader hook only if verified in nsh 0.10.1 sources. Keep FT351 subject semantics.

### Checking
Reader logic tests on Linux; nsh check + test.sh only if JS touched; bash-n/plist parse; plainly state no iOS compile/signed build/device/ share-sheet/App Group read check is possible on this Linux factory.

## factory · 2027-01-01 01:25
Built on `factory/FT352-ios-share-url-text` (commit `c09b1f66d`), pushed. Moved to `review/`. This extends the opt-in probe only and does NOT answer Q2 or Q3: the reader has never been compiled for iOS or run on a device, so the FT352 production feature stays gated. Production nsh.json has no ios.extensions, no entitlements and no reader dependency; release builds are unchanged.

What changed:
- `docs/release/ios-share-extension-spike/probe/reader/`: `src/store.rs` (std-only rules mirroring Android SharedFiles: ready shares oldest first, id `^[0-9a-f]{8,40}$`, pending never consumes, release deletes once and refuses non-ids, 64KiB text / 1KiB subject UTF-8-safe caps on read, 30min staging / 3-day ready expiry, symlinks not followed) and `src/lib.rs` (nshm `morph-share-probe`: ShareProbe.pending() JSON, ShareProbe.release(id) bool). Mechanism verified in nsh 0.10.1 cargo sources: packaged iOS runner registers no host handlers (nsh-ios-app main/lib, nsh-platform-ios app.rs, nsh-engine host_channel.rs:598-614, embed.rs:1530 is the custom-embedding API), so an app-owned Rust nshm imported from JS is the only hook without a custom runner.
- `web/console-nsh/lib/mobileHost.ts`: probeShare asks the host channel first (Android unchanged), then the module; FT410 receiving code untouched. `lib/shareProbeStandIn.ts` + `lib/shareProbe.d.ts` stand-in/types reject in every non-probe build, so production is no share target as today. nsh.json gains only a resolve.alias; tests/fixtures/paste-page/nsh.json same alias.
- `web/console-nsh/scripts/build-ios.sh`: only when IOS_SHARE_PROFILE_PATH is set (workflow share_probe run) copies the crate to ios-spike/reader, links it iOS-only via probe/link-reader.mjs, restores nsh.json on exit; ios-spike/ git-ignored. No workflow change needed or made.
- Docs: probe README rewritten (status table, Linux evidence, not-checked list, eleven owner steps for the device run answering Q2/Q3); ios_release.md one-line wording fix; ShareViewController.swift header comment only.

Decisions: no workflow change (build-ios.sh gating instead); JS changed only on the feature-detect path because no hook exists below host.call; non-id names in shared/ are skipped not deleted (deviation from Android); ids <12 hex digits treated as expired; probe builds answering [] advertise shareTarget (probe only); post-build binary-name check is a warning not a failure.

Installs: none beyond pinned. nsh check downloaded TypeScript 7.0.2 into the throwaway HOME.

Tests: reader store 12/12 (rustc --test and cargo test --offline, host target); link-reader node tests 3/3; nsh check clean; ios-share-probe.test.tsx 7/7; build-web.sh builds with stand-in; full console scripts/test.sh 278 files, 2 failed (chat-detail-panel, chat-escape-stop) — identical on base 1f6df43e3 export, pre-existing. build-ios.sh stubbed runs (ordinary vs probe, nsh.json restored on success and forced failure, verify.py issue noted). Manager Go gate: gofmt clean, go vet pass (GOTOOLCHAIN=go1.27.5), go test fails in consolecmd/plugins/workspace — no Go files changed on this branch, pre-existing/date-dependent as in FT351 (TestAchievementsHook etc.). Not checked: no Xcode/iOS SDK, aarch64-apple-ios target absent, nsh ios component unpublished for Linux; reader iOS shared_dir() uncompiled; whether nsh links the path dep with targets ios + alias and exposes ShareProbe.pending/release; Swift compile, signed build with reader, device install, share sheet, App Group read/delete in app process, TestFlight. UI was not looked at. Paths outside worktree/$TMPDIR: /tmp/mt.out recorded in outside list; coder also wrote memory notes under ~/.claude/projects (not factory-owned).

## factory · review · 2027-01-01 01:33
head: c09b1f66d6ba7aca2adf06aa42fff9017ba49393
verdict: pass
notes:
- [P2] docs/release/ios-share-extension-spike/probe/reader/src/store.rs:50: when `shared/` itself is a symlink, `pending` (and `release` at line 90) follow it: a temp-dir check read and deleted shares in the link target. Existing tests cover only child links. Reads and deletes must stay inside the real `shared/` directory.
- [P2] docs/release/ios-share-extension-spike/probe/reader/src/store.rs:164: when a body file is temporarily unreadable, `read_text` turns the error into an empty string and the share is still returned; a permission-denied check returned an id-only record that FT410 drops and releases. A share whose read failed must be retained for retry, not presented as empty.
- [P3] docs/release/ios-share-extension-spike/README.md:146: the docs read the binary-name check warning as link/compile failure, but the build script only checks a string and whether the release binary keeps that string is unverified. The warning only means the link result is unconfirmed.

Reviewer (Codex) re-ran: never-path diff clean (19 files, no workflow/factory.toml/config/secrets); `git diff --check` pass; Go 1.27.5 gate gofmt+vet pass, `go test ./...` failures reproduce on base (`TestDirectCoderThreadReadsItsRolePromptInEveryTask`, `TestConsoleSteerCommandInputGetsAReply`, `TestAchievementsHook`, `TestExecuteStoreCommandLifecycle`); `TestLarkPluginEndToEnd` timed out in the full run and passed on rerun on both branch and base. Reader `rustc --test` and `cargo test --offline` 12/12; link-reader 3/3; `nsh check` passes for ordinary and probe configs with the generated iOS entry registering the reader; `ios-share-probe` 7/7; existing Android share tests pass; console `scripts/test.sh` (278 files) 3 failures — the two chat cases reproduce on base, `relayE2E` lacked test data in the temp copy and passed 3/3 alone once restored; `build-web.sh`, `bash -n`, plist parse pass; simulated ordinary/probe packaging failures restore the original config. Installs: none beyond pinned (TypeScript 7.0.2 into the throwaway HOME by `nsh check`). Not checked: iOS native compile, signed IPA with reader, device share sheet, App Group read/delete in the app process, consume-once across process restart, TestFlight. Q2/Q3 remain unproven and the production gate stays retained; this pass covers the probe-only plan as built, not the production feature. Worktree clean after review.

## factory · 2027-01-01 07:58
Shipped in `v0.3.231`. Merge commit on `master`: `a23f27c215fd1775d01bd135e22057d5122b3ff1` (merging `factory/FT352-ios-share-url-text` at `c09b1f66d6ba7aca2adf06aa42fff9017ba49393` with `--no-ff`). No linked issue or PR was closed (none in the header or owner sections). Branch deletion was not in this run's `ship` actions (`merge`, `tag`, `push` only).

Tests on the merged base: `tests/ios-share-probe.test.tsx` pass; reader `cargo test` 12/12 pass. Factory Go gate (`gofmt` clean, `go vet` pass, `go test ./...` with Go 1.27.5) fails only on pre-existing failures reproduced identically on `origin/master` before this merge (`TestAchievementsHook`, `TestExecuteStoreCommandLifecycle`, `TestDirectCoderThreadReadsItsRolePromptInEveryTask`, `TestConsoleSteerCommandInputGetsAReply`); this branch changed no Go files. Q2/Q3 remain unproven and the production gate stays retained, as recorded in the review; this pass covers the probe-only plan as built.
