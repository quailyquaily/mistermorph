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
