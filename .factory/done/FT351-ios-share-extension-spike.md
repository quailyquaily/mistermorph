---
branch: factory/FT351-ios-share-extension-spike
round: 2
---
# iOS share extension: verify nsh embedding and App Group handoff (spike)

## lyric · 2026-12-25 23:18

Hope iOS aligns with Android URL/text sharing (FT350). Before building it, verify the one uncertain link: can the current nsh toolchain embed a Share Extension, and can the main app read what the extension stages?

This is a time-boxed spike, not the feature. FT352 (implementation) must not start until this item's three questions are answered with evidence.

### Questions to answer

1. **Embedding**: Does the pinned nsh version support `ios.extensions` with a prebuilt `.appex` (embed into `PlugIns/`, sign, ship in the IPA)? Build the smallest possible signed IPA containing a dummy Share Extension and prove it installs (TestFlight or equivalent). Note the repo currently has no iOS native code, no extensions/entitlements config, and Capabilities are off — enumerate exactly what would be added (extension target/`NSExtensionActivationRule`, extension bundle ID, App Group entitlement on both targets, provisioning profiles).
2. **Handoff**: Can the main app read extension-staged content via an App Group container, answered through the same host contract Android uses (`morph.share.pending` shape: ordered items, text/subject, file references)? Recommended approach is App Group + nshm native bridge; reject the URL-scheme-launch workaround unless evidence shows the bridge impossible, and say why (App Review risk).
3. **Reachability**: Does a real share sheet offer Morph for WebURL and Text activation rules, and does the extension complete correctly? Confirm the known iOS limitation: the user is not auto-switched into Morph; they must switch back manually. State how the UX copy should set that expectation.

### Deliverable

- A short evidence report appended here as a `factory` section (or, if the build produces it, a checked-in note): answers to the three questions, the exact packaging/signing changes needed, and an estimate for FT352 (URL+text only vs files included).
- If question 1 or 2 cannot be answered "yes" in this environment (e.g. no macOS/Xcode signing path available to the factory), say so explicitly with what is blocking, rather than guessing. The item then moves according to its findings; do not fake a pass.
- Any throwaway spike code must be clearly marked and must not ship as the feature. Prefer no production code changes; keep throwaways out of the final branch or isolate them.

### Out of scope

- The real share feature (FT352).
- iOS file sharing (separate decision after the spike; extension memory limits make large files a distinct problem).
- Any Android change (FT350).

### Acceptance

- Q1: a signed IPA with an embedded dummy appex exists or installs, or a concrete blocker is documented with the exact missing piece (toolchain version, signing asset, CI runner).
- Q2: main app demonstrably reads a staged item from the App Group container through the host bridge, or a concrete blocker is documented.
- Q3: share sheet behaviour on a device/simulator observed and recorded, including the no-auto-switch limitation.
- FT352 estimate updated with the spike's facts (scope: URL+text first; files only if evidence supports it).

## factory · 2026-12-25 23:54
Moved to `backlog/`: the item cannot be built here. Its own text makes a signed IPA with an embedded dummy `.appex` installed on a device (TestFlight or equivalent), a demonstrative App Group handoff into the main app, and observed share-sheet behaviour the acceptance, and says to document a concrete blocker rather than guess when that environment is missing. This factory machine is Linux x86_64 with no macOS/Xcode path: `xcodebuild`, `xcrun`, `swift`, `codesign`, `plutil` and `sips` are all absent, and `web/console-nsh/scripts/build-ios.sh` exits at once off Darwin ("the iOS app builds on macOS only (nsh's iOS runtime and codesign); CI builds it on macos-15"). The App ID `com.mistermorph.console` must also be re-registered with the App Groups and no additional extension provisioning/capabilities are currently enabled, and `nsh.json` has no `ios.extensions` or entitlements (`docs/release/ios_release.md` Part 2 even says "Capabilities: leave them all off"). The signing assets that can produce an App Store/TestFlight IPA live only as GitHub Actions secrets for `.github/workflows/build_ios.yml` (macos-15, Xcode 26, distribution certificate/profile and App Store Connect key); the factory must not change workflows (`never`), cannot run `gh` from a coder, and has no device/simulator to observe Q3. No signed IPA, appex embed, App Group read, or share-sheet observation can be produced or faked here, so FT352's gate cannot be answered by this run. Unblock it by running the spike on a macOS/Xcode 26 machine (or a `macos-15` workflow the owner approves) with a distribution/development identity, an extension provisioning profile and a device/simulator or TestFlight, then move it back to `new/`; the remaining document-only parts (exact `ios.extensions`, bundle IDs, `NSExtensionActivationRule`, App Group entitlement and provisioning to add) are listed in `nsh package --help` (repeat `--profile` per extension) and should be confirmed against that signed build, not inferred.

## factory · 2026-12-31 22:00
Reopened at the owner's request. Use the existing macOS CI path. The v0.3.226 job built and signed the app and uploaded it to TestFlight (https://github.com/quailyquaily/mistermorph/actions/runs/52639620332/job/162908939030). This establishes the main app build only. FT410 already added the JS receiving side.

Start with the work possible on Linux. Check the pinned nsh packaging and bridge contracts, prepare an isolated probe and document the exact CI and signing steps for the owner. The current build-ios.sh takes a single profile although nsh accepts repeated --profile arguments. Check the extension App ID, shared App Group entitlements and both provisioning profiles. Apple account setup remains unverified. Workflow edits are outside Factory's allowed paths. Identify any required owner changes explicitly.

For the first signed build use upload=false and submit=false. Inspect the embedded extension, signatures and entitlements. Record separate evidence for the App Group read and share sheet behaviour. Keep the original FT352 prerequisites pending until demonstrated. A successful main app build alone does not satisfy them.

## factory · plan · 2026-12-31 22:04
Reopened spike, Linux scope only (owner note 2026-12-31 22:00). Behaviour: no user-facing change and no production iOS share feature. The build checks the pinned nsh 0.10.1 packaging contract, records the exact morph.share.* contract the future iOS native part must answer, prepares an isolated unbuilt probe, fixes build-ios.sh to pass repeated --profile values (one per bundle, backward compatible with the single-profile workflow call), and documents the exact Apple-account, secret, workflow and CI steps for the first signed probe build with upload=false and submit=false. Design: Q1/Q2/Q3 evidence slots stay separate and pending until a signed build on macos-15, an App Group read through the host bridge, and a share-sheet observation on device/simulator are each demonstrated; a main-app build alone satisfies none. Real nsh.json gains no ios.extensions or entitlements (that would break every release until profiles and workflow exist). Scope in: docs/release/ios-share-extension-spike/ (evidence + probe sources), build-ios.sh repeated-profile handling and PlugIns check when extensions are listed, one line in docs/release/ios_release.md. Out: workflows (.github/workflows/ is never), FT352 implementation, files sharing, any claim of a signed IPA, appex embed, App Group read or share-sheet pass. Decisions: URL+text only for the probe (WebURL max 1, Text); proposed extension ID com.mistermorph.console.share under app ID com.mistermorph.console; proposed App Group group.com.mistermorph.console on both targets; URL-scheme workaround rejected; iOS native hook for morph.share.* is an open question (Android hooks in MorphApplication; iOS hook mechanism not in repo today) and is recorded, not invented. Checking: bash -n and stubbed-profile runs for build-ios.sh on Linux; factory Go gate; no Swift compile, codesign, IPA inspection, device or simulator check is possible on this Linux factory — all recorded as not checked.

## factory · 2026-12-31 22:14
Built on `factory/FT351-ios-share-extension-spike` (commits `f7fd6bcb1`, `1a75c82d0`), pushed. Moved to `review/`. This spike run does NOT answer Q1, Q2 or Q3 — all three remain pending, and FT352 stays gated.

What changed:
- `web/console-nsh/scripts/build-ios.sh`: --profile is now repeatable and every profile is passed to `nsh package` (nsh takes one per bundle, matched by identifier). A single-profile call, as build_ios.yml makes today, behaves as before. When nsh.json lists ios.extensions (it lists none today), the built app is checked: PlugIns/ holds that many .appex bundles, each codesign-verified and each with embedded.mobileprovision.
- `docs/release/ios-share-extension-spike/README.md`: the evidence record. Q1: pinned nsh 0.10.1 help and binary messages support ios.extensions (prebuilt .appex into PlugIns/, signed before the app, per-bundle profile, simulatorPath for simulator builds) but no build was made. Q2: the morph.share.pending/release/read/upload contract is specified exactly from mobileHost/platform/SharedFiles code, with the App Group staging layout mirrored (ready marker, 64 KiB text / 1 KiB subject caps, consume-once via release); FT410 JS + foreground pickup is ready; the open question is the iOS native hook mechanism (proposed: app-owned Rust/nshm module answering pending/release, unverified). Q3: NOT OBSERVED — expected behaviour recorded (Morph offered for WebURL/Text, no auto-switch, manual return, then FT410 foreground pickup; completion copy must say staged, not sent). Owner steps are listed exactly: register extension App ID com.mistermorph.console.share, enable the same App Group on both IDs, two App Store provisioning profiles granting it, new secret IOS_EXTENSION_PROVISIONING_PROFILE_BASE64 (proposed name), an owner workflow edit (factory never touches .github/workflows/) to decode the second profile, pass both, and dispatch with upload=false submit=false, then inspect the IPA artifact (PlugIns/*.appex, codesign --verify both bundles, embedded.mobileprovision per bundle, entitlements, NSExtension Info.plist). Apple account setup is unverified throughout. FT352 estimate in the doc: URL+text first, files out.
- `docs/release/ios-share-extension-spike/probe/` (Info.plist, ShareExtension.entitlements, ShareViewController.swift): clearly-marked dummy extension that extracts WebURL/text and stages it in the App Group; compiled by nothing, wired into nothing, not shipped. `web/console-nsh/nsh.json` is unchanged (no ios.extensions, no entitlements).
- `docs/release/ios_release.md`: one line pointing at the spike doc.

Decisions: probe-only config skeleton lives in the doc, not in production nsh.json; URL-scheme launch rejected; separate evidence slots for embed vs App Group read vs share sheet.

Installs: none beyond what the repository already pins.

Tests: `bash -n build-ios.sh` pass; coder exercised the script on Linux with stubbed uname/sips/nsh/plutil/codesign/rustup (one profile, two profiles, no profile, missing file, appex-check outcomes). Factory Go gate: gofmt clean, go vet pass, go test ./... fails only on pre-existing `TestAchievementsHook` (internal/plugins, 2026-12-31 earns extra badges; reproduces on origin/master, no Go files changed here). Not checked: no signed IPA, no appex embed/sign, no App Group read, no share-sheet observation, no Swift compile, no macOS run of the changed script — Linux factory has no Xcode/codesign/plutil/swift and nsh ios component is not published for linux-x86_64. UI was not looked at (no UI change; probe is not built).

## factory · review · 2026-12-31 22:27
head: 1a75c82d02335365b8777c5ee33f9d660dafac19
verdict: fix
fix:
- [P1] docs/release/ios-share-extension-spike/README.md:242-250: following the documented steps separately in the signing and build steps, the second `--profile` receives an empty value, so the first signed build cannot start. The workflow does not map the extension secret to an environment variable, and the `ext_profile` shell variable defined in the signing step does not carry into the build step (compare the existing `IOS_PROFILE_PATH` written to `$GITHUB_ENV`). The doc must state the secret mapping and cross-step passing (e.g. via `$GITHUB_ENV`) so the build step reads two valid profiles.
notes:
- [P2] docs/release/ios-share-extension-spike/probe/ShareViewController.swift:138-141: when attachment reading fails with no valid text/title, `keep` skips both files yet `stage` still writes `ready` and returns success; the probe can falsely report staged content, muddying Q3 evidence. Only show success when valid content was actually saved.
- [P3] docs/release/ios_release.md:282: "none of that exists yet" states the Apple account configuration as definitely absent, but account status was not verified; distinguish "not configured in this repo" from "account state unknown".
- Q1/Q2/Q3 are recorded separately and all remain not demonstrated; FT352 stays gated. The probe is not wired into production, the protected paths are untouched, and `nsh.json` is unchanged.
- web/console-nsh/scripts/build-ios.sh:112-123: extension count, codesign verification and per-bundle embedded profile checks match the plan; an equal count alone does not prove the embedded appex is the expected extension, so the documented IPA identity/entitlement inspection is still required.
Tests: factory Go gate (`gofmt` clean, `go vet` pass, `go test ./...`) shows no branch-caused failure: `TestAchievementsHook` reproduces on `origin/master` (no Go files changed here), and `TestJournalCompactLargeJournalTimingAndConcurrentWriter` passes on rerun on both branch and base (timing flake). `bash -n web/console-nsh/scripts/build-ios.sh` passes; stubbed runs cover single/multiple profiles, spaces, missing/empty args, appex count/signing/profile checks. Not checked: macOS build, Swift compilation, Apple account/signing assets, signed IPA, device install, App Group read, share-sheet behaviour. Installs: none beyond pinned. Paths outside worktree/$TMPDIR: `/tmp/tmp.3fxaf72Gbd` (empty mktemp dir from unset TMPDIR, already removed).

## factory · 2026-12-31 22:39
Fix round 2 built on `factory/FT351-ios-share-extension-spike` (commits `d821c8cfd`, `edb4fac1a`), pushed. Moved to `review/`. This fixes the review findings in round 1; it does not change the spike's evidence state — Q1, Q2 and Q3 all remain pending and FT352 stays gated.

What was fixed:
- [P1] `docs/release/ios-share-extension-spike/README.md` probe steps: the extension secret is now documented as mapped in the job `env` and added to the required-secrets check; **Set up iOS signing** decodes it, checks it non-empty (`test -s`), and writes `IOS_EXTENSION_PROFILE_PATH` to `$GITHUB_ENV` like `IOS_PROFILE_PATH`; **Build Morph.ipa** reads `${IOS_EXTENSION_PROFILE_PATH}` with `:?` and `test -s` guards, so a second empty `--profile` can no longer be passed. One sentence states that shell variables do not carry between steps and `$GITHUB_ENV` does. No workflow file was changed (workflows are in `never`); the snippets remain marked untested.
- [P2] `probe/ShareViewController.swift`: `keep` now returns whether it wrote a file. If neither text nor subject was kept, `stage` removes the directory, does not write `ready`, and returns false, so the caller shows "Could not stage this in Morph" instead of a false success. Truncation and ready-last ordering unchanged.
- [P3] `docs/release/ios_release.md`: the share-extension gap now says this repository configures none of it and that whether anything is registered in the Apple account was not checked.
- Appex-count note: README and a `build-ios.sh` comment now state the script's count/sign/profile check verifies but does not identify the embedded appex; the per-bundle IPA identity/entitlement inspection in the doc is still required.

Decisions: a subject alone counts as valid staged content; adding the extension secret to the secrets check means a probe-branch run without it warns and builds nothing, like the other secrets. No replan: the original plan still holds; the findings were isolated slips.

Installs: none beyond what the repository already pins.

Tests: `bash -n web/console-nsh/scripts/build-ios.sh` pass (only a comment changed there this round; stubbed-profile runs not repeated). Factory Go gate: gofmt clean, `go vet ./...` pass (with `GOTOOLCHAIN=go1.27.5`, which go.mod requires; the default toolchain refuses it), `go test ./...` fails only on pre-existing `TestAchievementsHook` (internal/plugins, 2026-12-31 earns extra badges; no Go files changed on this branch, verified against `origin/master...HEAD`). Not checked: Swift compilation of the probe (no Swift compiler on this Linux factory), the workflow snippets (not run), any macOS build, signing, signed IPA, appex embed, App Group read, device install, or share-sheet observation — all still pending. UI was not looked at (no UI change; the probe is not built). Paths outside worktree/$TMPDIR: none.

## factory · review · 2026-12-31 22:44
head: edb4fac1a9cbc920df6cc7c175b2b3026cba0fec
verdict: pass
notes:
- [P3] docs/release/ios-share-extension-spike/probe/ShareViewController.swift:158-164: the whitespace check runs before truncation, so a subject of 1024 leading spaces followed by real characters and no body still saves pure whitespace and reports success. Judge validity on the content actually kept after truncation. UTF-8 truncation handling is correct.
- [P3] docs/release/ios-share-extension-spike/probe/ShareViewController.swift:18, docs/release/ios-share-extension-spike/probe/ShareExtension.entitlements:6: probe comments still assert the App Group is not registered yet; Apple account state should uniformly be "not verified", as docs/release/ios_release.md:282 now states.
- Round 1 P1 resolved: docs/release/ios-share-extension-spike/README.md:244-276 now maps the extension secret into the job env, includes it in the required-secrets check, passes IOS_EXTENSION_PROFILE_PATH via $GITHUB_ENV with non-empty guards, and the build step reads it guarded; no path passes a second empty --profile (verified by stubbed runs).
- Round 1 P2 resolved: probe/ShareViewController.swift:139-151 stages nothing and shows failure when neither text nor subject was kept, allows subject-only staging (incomingShares.ts accepts subject-only shares), and still writes `ready` last.
- web/console-nsh/scripts/build-ios.sh:112-123 extension count/codesign/embedded-profile checks match the plan; README requires separate IPA identity/entitlement inspection, so an equal appex count alone is not claimed as identity proof.
- Q1 (signed embedded appex + install), Q2 (App Group read) and Q3 (share sheet + manual return) are recorded separately at README.md:345-355 and all remain pending; FT352 stays gated. The diff touches only the six planned files; real nsh.json and all `never` paths are untouched, the probe is wired into no build or release, and no secrets or machine paths were found.
Tests: factory Go gate (`gofmt` clean, `go vet` pass, `go test ./...` with Go 1.27.5) fails only on pre-existing `TestAchievementsHook` (internal/plugins/plugins_test.go:1119-1120, expects 2 badges on 2026-12-31, gets 4), reproduced identically on an origin/master baseline archive; this branch changes no Go files. `bash -n web/console-nsh/scripts/build-ios.sh` passes; stubbed Linux runs cover single/multiple profiles, paths with spaces, missing/empty args, cross-step passing, and appex count/signing/profile checks. `nsh package --help` confirms repeated `--profile` in 0.10.1; both probe plists parse; `git diff --check origin/master...HEAD` passes. Not checked: Swift compilation, macOS build, real workflow execution, Apple account/signing assets, signed IPA, device install, App Group read, share-sheet behaviour. Installs: none beyond pinned. Paths outside worktree/$TMPDIR: none recorded by the coder.

## factory · 2026-12-31 23:31
Signed packaging verified on the separate probe branch ci/ft351-share-probe at 730acde56, based on reviewed head edb4fac1a. Evidence: https://github.com/quailyquaily/mistermorph/actions/runs/52978855506/job/164032783387 (Morph-ios artifact, 0.3.229 build 3229). The actual extension secret is IOS_SHARE_PROVISIONING_PROFILE_BASE64.

The macOS job built the Swift extension and embedded PlugIns/MorphShareProbe.appex. Both com.mistermorph.console and com.mistermorph.console.share passed strict signature checks. The embedded profiles matched the inputs, the team and versions matched, and both signed entitlements and both profiles granted group.com.mistermorph.console. The URL and text activation rules were present. The probe branch is for verification only. No TestFlight upload or release workflow change on master.

Q1 device installation, Q2 App Group read through the main app host bridge and Q3 share sheet behaviour remain unverified. The probe only writes staged content. Keep FT352 pending.

## factory · 2027-01-01 07:58
Shipped in `v0.3.231`. Merge commit on `master`: `a23f27c215fd1775d01bd135e22057d5122b3ff1` for this ship run; this item's branch head `edb4fac1a9cbc920df6cc7c175b2b3026cba0fec` was already an ancestor of `master` (merged earlier as `1f6df43e3`), so the merge here reported "Already up to date" and no new code commit was added for FT351. No linked issue or PR was closed (none in the header or owner sections). Branch deletion was not in this run's `ship` actions (`merge`, `tag`, `push` only).

Tests on the merged base: `tests/ios-share-probe.test.tsx` pass; reader `cargo test` 12/12 pass. Factory Go gate (`gofmt` clean, `go vet` pass, `go test ./...` with Go 1.27.5) fails only on pre-existing failures reproduced identically on `origin/master` before this merge (`TestAchievementsHook`, `TestExecuteStoreCommandLifecycle`, `TestDirectCoderThreadReadsItsRolePromptInEveryTask`, `TestConsoleSteerCommandInputGetsAReply`); this branch changed no Go files. Q1 device installation, Q2 App Group read through the host bridge, and Q3 share-sheet behaviour remain as recorded above; this ship does not change that evidence state.
