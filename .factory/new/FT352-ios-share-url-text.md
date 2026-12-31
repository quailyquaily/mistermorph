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
