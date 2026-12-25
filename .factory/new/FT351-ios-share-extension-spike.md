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
