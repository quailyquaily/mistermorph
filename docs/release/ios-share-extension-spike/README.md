# iOS Share Extension spike (FT351): evidence and owner steps

**Status on 2026-12-31: none of the three questions is answered.** No signed build with an extension exists, no App Group read was demonstrated, and no share sheet was observed. This document records what could be checked on Linux, what is proposed, and the exact steps that produce the missing evidence. A successful build of the main app (the v0.3.226 TestFlight job) answers none of the questions.

FT352 (the feature) stays blocked until the evidence table in [Evidence](#evidence) is filled in from a real build.

Nothing here ships. `web/console-nsh/nsh.json` has no `ios.extensions` and no `ios.entitlements`, and the files in [`probe/`](probe/) are compiled by nothing.

## How to read the labels

| Label | Meaning |
| --- | --- |
| **CODE** | Read in this repository. |
| **NSH 0.10.1** | Printed by the pinned `nsh` (`nsh 0.10.1 (b799cb0)`), or a message found in its binary. Messages in the binary show that a check exists, not that it works. |
| **NSH DOCS 0.12** | From nsh.dev, whose pages are for v0.12.0. The repository pins 0.10.1, so each such point must be confirmed on the pinned version. |
| **PROPOSED** | A name or design chosen here. Nothing depends on it yet. |
| **UNVERIFIED** | Not checked. Apple account state, anything that needs macOS, and anything that needs a device are all in this class. |

## What this machine could not do

The factory machine is Linux x86_64.

- `nsh component add ios` fails with `error the component 'ios' is not published for linux-x86_64` (exit code 1). `nsh component list` does not list an `ios` component at all.
- `xcodebuild`, `xcrun`, `swift`, `swiftc`, `codesign`, `plutil`, `sips` and `security` are not installed.
- `web/console-nsh/scripts/build-ios.sh` stops off macOS by design.
- There is no signing identity, no provisioning profile, no simulator and no device.

So no `.appex` was compiled, no IPA was built, nothing was signed, and the Swift in `probe/` has never met a compiler.

## Q1 Embedding

*Can the pinned nsh embed a prebuilt `.appex` into `PlugIns/`, sign it and ship it in the IPA?*

**Answer: not demonstrated.** The pinned tool describes the feature. No build has used it.

### What the pinned nsh says

- **NSH 0.10.1**, `nsh package --help`: `--profile <PROFILE>`: "Provisioning profile for devices (`.mobileprovision`). Repeat it to give each app extension (`nsh.json` `ios.extensions`) its own: every bundle takes the profile for its identifier."
- **NSH 0.10.1**, messages in the binary:
  - `nsh.json ios.extensions need the app's "id", which their identifiers start with`
  - `… its identifier … does not start with the app's, …`
  - `… is not an app extension (a .appex directory)`
  - `none of the provisioning profiles is for … (they are for …): pass its profile with another --profile`
  - `… are both provisioning profiles for …: pass one of them`
  - `the provisioning profile does not grant the entitlement … (nsh.json …): enable its capability for the app's identifier and download the profile again`
  - `… is built for …, so the simulator package leaves it out: set nsh.json ios.extensions[…].simulatorPath to its build for the simulator`
  - the names `ios.extensions[…].entitlements`, `ios.entitlements` and `PlugIns`
- **NSH DOCS 0.12** (nsh.dev/docs/packaging), to confirm on 0.10.1:
  - Each entry of `ios.extensions` has `path` (the device build), `simulatorPath` and `entitlements`. The key `path` was not found as a distinct message in the 0.10.1 binary.
  - You build the `.appex` yourself, "with Xcode or `swiftc`". nsh does not compile it.
  - nsh copies each extension into `PlugIns/`, gives it the app's version and build, signs it with the profile for its identifier, and signs it before the app.
  - A profile that names a bundle's identifier wins over a wildcard profile.
  - The app's entitlements come from `ios.entitlements` and are checked against the profile.

### What would be added

Everything in this table is **PROPOSED**, and every Apple account item is **UNVERIFIED**.

| Item | Value |
| --- | --- |
| Extension bundle ID | `com.mistermorph.console.share`. It must start with the app's id, `com.mistermorph.console`. |
| Extension point | `com.apple.share-services` |
| `NSExtensionActivationRule` | `NSExtensionActivationSupportsWebURLWithMaxCount = 1` and `NSExtensionActivationSupportsText = true`. No file, image or movie keys: files are out of scope. |
| App Group | `group.com.mistermorph.console` |
| Entitlement on both targets | `com.apple.security.application-groups = ["group.com.mistermorph.console"]` |
| Profiles | Two App Store profiles from the same team and the same Apple Distribution certificate: one for `com.mistermorph.console`, one for `com.mistermorph.console.share`. Both must grant the App Group. |
| Extension bundle contents | `MorphShareProbe.appex/` with `Info.plist` ([probe/Info.plist](probe/Info.plist)) and the executable `MorphShareProbe`. nsh adds `embedded.mobileprovision` and the signature. |
| Signing order | The extension first, then the app. nsh does this (NSH DOCS 0.12). |

The `nsh.json` change, for a probe branch only:

```json
{
  "ios": {
    "entitlements": {
      "com.apple.security.application-groups": ["group.com.mistermorph.console"]
    },
    "extensions": [
      {
        "path": "ios-spike/build/iphoneos/MorphShareProbe.appex",
        "simulatorPath": "ios-spike/build/iphonesimulator/MorphShareProbe.appex",
        "entitlements": {
          "com.apple.security.application-groups": ["group.com.mistermorph.console"]
        }
      }
    ]
  }
}
```

### Why this is not in the real `nsh.json`

Adding either block to `web/console-nsh/nsh.json` on `master` would break every tagged release until the Apple account and the workflow are ready:

- `ios.extensions` names an `.appex` that no step builds, and the workflow passes one profile. nsh would stop at "is not an app extension" or at "none of the provisioning profiles is for …".
- `ios.entitlements` names an App Group that today's profile does not grant. nsh would stop at "the provisioning profile does not grant the entitlement …".

### `build-ios.sh`

`web/console-nsh/scripts/build-ios.sh` took one `--profile`, so it could not sign an extension. It now takes `--profile` any number of times and hands each to `nsh package`. A call with one profile, which is what `build_ios.yml` makes, runs as before.

When `nsh.json` lists extensions, the script also checks the built app: `PlugIns/` holds that many `.appex` bundles, each passes `codesign --verify --strict`, and each has an `embedded.mobileprovision`. With no `ios.extensions`, as today, this check does not run.

The check counts and verifies; it does not identify. An equal count does not show that the embedded `.appex` is the expected extension, that its profile is the one for its identifier, or that either bundle carries the App Group. Only the inspection of the IPA in [Owner steps, 4](#4-first-signed-build-no-upload) shows that, and Q1 needs it whatever this check says.

This was exercised on Linux with stand-ins for `uname`, `sips`, `nsh`, `plutil`, `codesign` and `rustup`: one profile, two profiles, no profile, a missing profile file, and the three outcomes of the extension check. It has not run on macOS since the change.

## Q2 Handoff

*Can the main app read what the extension staged, through the host contract Android uses?*

**Answer: not demonstrated, and one part is an open design question.** The JavaScript side is ready. The iOS native side does not exist, and how it should be attached is not established.

### The contract, as the code has it

**CODE**: `web/console-nsh/lib/mobileHost.ts`, `lib/platform.ts`, `lib/incomingShares.ts`, `android/src/com/mistermorph/console/SharedFiles.java`, `MorphApplication.java`.

| Message | Direction | Shape |
| --- | --- | --- |
| `morph.share.pending` | app → native | Answer: `[{ id, files: [{ id, name, type, size, error? }], text?, subject? }]`, oldest first. `text` and `subject` are present only when the share has them. Asking removes nothing. |
| `morph.share.release` | app → native | `{ id }`: a share's id deletes the whole share; a file's id (`<share>/<n>`) deletes that file, and the share with its last file. |
| `morph.share.read` | app → native | `{ id, offset, length }` → `{ name, type, size, base64, eof }`. Files only. |
| `morph.share.upload` | app → native | `{ id, url, method, headers, field, fields }` → `{ ok, status, statusText, body }`. Files only. |
| `morph.share.arrived` | native → app | No payload. The app then asks for `pending`. |

Facts that shape the iOS side:

- The app decides that it is a share target by one call at start: if `morph.share.pending` answers, it is (`probeShare` in `mobileHost.ts`). The platform's name decides nothing.
- For a share of a link or text, `files` is `[]`. The iOS side for FT352 needs `pending` and `release` only.
- FT410 already asks for `pending` at start, on `morph.share.arrived`, and each time the app returns to the front (`lib/incomingShares.ts`). iOS needs no `arrived` message: the user's return to Morph triggers the check.
- Text is bounded twice: by the native store (64 KiB of UTF-8 for `text`, 1 KiB for `subject`, cut at a whole character) and again in `platform.ts` (`SHARE_TEXT_MAX`).
- A shared link is text. Nothing opens or fetches it.

### Proposed staging layout in the App Group

**PROPOSED.** It mirrors `SharedFiles.java` so that both platforms keep one description.

```
<App Group container>/shared/
  <id>/            id: 12 hex digits of the time in ms + 16 random hex digits
    text           UTF-8, at most 64 KiB, cut at a whole character; absent when blank
    subject        UTF-8, at most 1 KiB; absent when blank
    ready          written last; a share without it is not listed
```

- The extension writes `text` and `subject`, then `ready`.
- The reader lists directories that have `ready`, oldest first, and answers `{ id, files: [], text?, subject? }`.
- `release { id }` deletes the directory. That makes a share consume-once.
- The reader removes a share older than three days, and a directory without `ready` older than thirty minutes, as Android does.

[probe/ShareViewController.swift](probe/ShareViewController.swift) writes this layout.

### The open question: how iOS native code answers `morph.share.*`

On Android the app's own Java registers handlers on nsh's view (`view.handle("morph.share.pending", …)` in `MorphApplication.java`), and `build-android.sh` merges that Java into the runtime. The repository has no iOS counterpart: `web/console-nsh/ios/` holds only the icon, and `build-ios.sh` adds no native code.

What was found on Linux:

- **NSH 0.10.1**: nsh's own `Application` event `openText` ("Text another app shared to the app") is Android only. Its generated documentation says the event comes "on Android (its share sheet, when the app accepts `text/plain`)", and that of the application's events "only `openFiles` comes on iOS and Android too". So nsh has no built-in share target for iOS.
- **NSH 0.10.1**: no message or help text describes registering a handler for `host.call` in a packaged iOS app.
- **NSH 0.10.1**: an nshm crate can carry iOS native code. The pinned `nsh-extra` 0.10.1 does so in Rust with the `objc2` crates (`src/push/ios.rs`, `src/share/ios.rs`), registered in a `#[native_module]` entry, and `build-ios.sh` already builds the app's runner with Cargo for it.
- **NSH DOCS 0.12**: an app can have a crate of its own, listed in `nsh.json` `dependencies` by path, whose `#[module]` functions TypeScript imports.

The candidate that follows from this, **PROPOSED and UNVERIFIED**: a small Rust crate of the app's own that finds the container (`containerURL(forSecurityApplicationGroupIdentifier:)`), lists and deletes staged shares, and is imported by `mobileHost.ts`, which would answer `morph.share.pending` and `morph.share.release` from it on iOS. Other targets would get a stand-in through `resolve.alias`, as `nsh-extra` has today (`lib/speechStandIn.ts`).

Not known, and to be settled on macOS before FT352 is planned:

1. Whether nsh 0.10.1 builds a crate of the app's own into a packaged iOS app, and with which `nsh.json` key.
2. Whether the packaged app, signed with the App Group entitlement, gets a container URL from that crate.
3. Whether a native handler for `host.call` exists on iOS. If it does, it is closer to Android's shape than the module route.

No API was written for this. The probe has no reader.

### The URL-scheme workaround is rejected

The workaround is to have the extension open `morph://…` with the shared text, so that the app starts and reads the URL.

- iOS gives a share extension no supported way to open its app. `NSExtensionContext.open(_:completionHandler:)` is documented as working for Today widgets only. The known ways around it reach `UIApplication` through the responder chain, which is use of an API outside the extension's allowance: an App Review risk (guideline 2.5.1, public APIs; guideline 4.4, extensions) and a break risk on each iOS release.
- A URL also carries the content in a place with a length limit and no consume-once rule.

These points come from Apple's documentation as generally known. They were not re-read during this run. The App Group route stays the recommendation unless the macOS probe shows the bridge is impossible.

## Q3 Reachability

*Does a real share sheet offer Morph for a web address and for text, and does the extension complete?*

**Answer: NOT OBSERVED.** No device and no simulator were used.

Expected, to be confirmed:

- With the activation rule above, Morph appears in the share sheet for one web address (Safari's Share) and for selected text. It does not appear for files, photos or several addresses.
- The extension stages the content and completes. iOS does not switch to Morph. The user goes back to Morph by hand, and the FT410 check on return to the front puts the share in the composer.
- The extension's last screen must say that the content is staged and where to go next. The probe uses: **"Staged in Morph — switch back to Morph to send"**. It must never say "sent": nothing is sent until the user presses Send in the app.
- When staging fails (no container, a full disk) or nothing readable came (the attachment could not be read and there was no text or title), the extension says so and does not claim success. The probe writes `ready` only after it kept a `text` or a `subject`.

## Owner steps

The factory cannot do any of these: they need the Apple account, GitHub secrets, or an edit under `.github/workflows/`, which is outside the factory's allowed paths.

Do the probe on a branch of its own, and start the workflow from that branch. A `workflow_dispatch` run uses the workflow file of the branch it is started from, so `master` and the tagged releases stay as they are.

### 1. Apple Developer portal (all UNVERIFIED today)

1. **Identifiers → App Groups → +**: register `group.com.mistermorph.console`.
2. **Identifiers → `com.mistermorph.console`**: turn on **App Groups** and select the group.
3. **Identifiers → +** → App ID → App: register `com.mistermorph.console.share` (explicit, not a wildcard), turn on **App Groups** and select the same group.
4. **Profiles → +** → App Store Connect: a profile for `com.mistermorph.console.share` with the same Apple Distribution certificate as the app's.
5. **Profiles**: make the app's profile again. A profile made before step 2 does not grant the group.

`docs/release/ios_release.md` Part 2 says to leave all capabilities off. That stays true for `master` until FT352 ships.

Not known: whether Apple marks the app's current profile invalid at step 2, and whether a build without the entitlement still signs with the old profile afterwards. Do step 2 between releases, and keep the old profile until a release has built with the new one.

### 2. GitHub secrets

- `IOS_EXTENSION_PROVISIONING_PROFILE_BASE64` (name **PROPOSED**): the extension's profile, base64.
- `IOS_PROVISIONING_PROFILE_BASE64`: update it with the app's new profile only when the branch that needs the entitlement is the one being built. If the probe must not touch it, give the probe's app profile a secret of its own.

```bash
base64 -w0 Morph_Share_App_Store.mobileprovision | gh secret set IOS_EXTENSION_PROVISIONING_PROFILE_BASE64
```

### 3. Probe branch

On the branch, and only there:

1. Copy `docs/release/ios-share-extension-spike/probe/` to `web/console-nsh/ios-spike/`.
2. Add the `ios.entitlements` and `ios.extensions` blocks from [Q1](#what-would-be-added) to `web/console-nsh/nsh.json`.
3. Add a workflow step that builds the `.appex` before **Build Morph.ipa**. Untested sketch:

   ```bash
   cd web/console-nsh/ios-spike
   out=build/iphoneos/MorphShareProbe.appex
   mkdir -p "$out"
   xcrun -sdk iphoneos swiftc -target arm64-apple-ios15.0 \
     -module-name MorphShareProbe -parse-as-library -application-extension \
     -O ShareViewController.swift \
     -Xlinker -e -Xlinker _NSExtensionMain \
     -o "$out/MorphShareProbe"
   cp Info.plist "$out/Info.plist"
   ```

   These flags were not run. `_NSExtensionMain` as the entry point and `-application-extension` are the usual way to build an extension without Xcode. If nsh does not set the extension's version (NSH DOCS 0.12 says it does), set `CFBundleShortVersionString` and `CFBundleVersion` here to the app's.
4. Give the job the extension's profile, in three places of `.github/workflows/build_ios.yml`. A shell variable set in one step is gone in the next: each step runs in a shell of its own, and only what a step writes to `$GITHUB_ENV` reaches the steps after it. That is how the app's profile already travels (`IOS_PROFILE_PATH`), and the extension's goes the same way as `IOS_EXTENSION_PROFILE_PATH`. Untested, like the rest of this section.

   1. Map the secret in the job's `env`, beside the other `IOS_*` lines. A secret that is not mapped is an empty string in every step:

      ```yaml
      IOS_EXTENSION_PROVISIONING_PROFILE_BASE64: ${{ secrets.IOS_EXTENSION_PROVISIONING_PROFILE_BASE64 }}
      ```

      Add the name to the list in **Check the iOS signing secrets** too, so a run without the secret warns and builds nothing, as it does for the others:

      ```bash
      for name in IOS_CERTIFICATE_BASE64 IOS_CERTIFICATE_PASSWORD IOS_CODESIGN_IDENTITY \
        IOS_PROVISIONING_PROFILE_BASE64 IOS_EXTENSION_PROVISIONING_PROFILE_BASE64 \
        IOS_APP_STORE_APP_ID IOS_API_KEY_BASE64 IOS_API_KEY_ID \
        APPLE_API_ISSUER_ID; do
      ```

   2. In **Set up iOS signing**, after the lines that write `IOS_PROFILE_PATH`, decode the second profile, stop if it came out empty, and write its path to `$GITHUB_ENV`:

      ```bash
      ext_profile="${RUNNER_TEMP}/MorphShare.mobileprovision"
      printf '%s' "${IOS_EXTENSION_PROVISIONING_PROFILE_BASE64}" | base64 --decode > "${ext_profile}"
      test -s "${ext_profile}" || { echo "::error::the extension's provisioning profile is empty"; exit 1; }
      echo "IOS_EXTENSION_PROFILE_PATH=${ext_profile}" >> "${GITHUB_ENV}"
      ```

   3. In **Build Morph.ipa**, pass both profiles, reading the second from the environment (`ext_profile` does not exist in this step). The two guards stop the build when the path is unset or the file is empty, so `build-ios.sh` never gets an empty `--profile`:

      ```bash
      : "${IOS_EXTENSION_PROFILE_PATH:?not set: Set up iOS signing did not write it to GITHUB_ENV}"
      test -s "${IOS_EXTENSION_PROFILE_PATH}"
      web/console-nsh/scripts/build-ios.sh --sign "${CODESIGN_IDENTITY}" \
        --profile "${IOS_PROFILE_PATH}" --profile "${IOS_EXTENSION_PROFILE_PATH}" --out dist/Morph.ipa
      ```

      The app's own profile is passed as today. The rest of the step (the checksum line) stays.

### 4. First signed build: no upload

Run **Build iOS App** from the probe branch with **Upload to TestFlight** and **Send to external testers** both off:

```bash
gh workflow run build_ios.yml --ref <probe-branch> -f version=<version> -f upload=false -f submit=false
```

With `upload=false` no build number is used up. The job uploads `Morph.ipa` as the artifact `Morph-ios`.

Inspect it on `macos-15`, in a workflow step or on a Mac:

```bash
work=$(mktemp -d)
unzip -q dist/Morph.ipa -d "$work"
app=$(find "$work/Payload" -maxdepth 1 -name '*.app')
appex="$app/PlugIns/MorphShareProbe.appex"

# 1. The extension is embedded.
ls -la "$app/PlugIns"

# 2. Both signatures hold, and both are from the same team.
codesign --verify --strict --verbose=2 "$appex"
codesign --verify --strict --verbose=2 "$app"
codesign -dvv "$appex" 2>&1 | grep -E 'Identifier|TeamIdentifier|Authority'
codesign -dvv "$app" 2>&1 | grep -E 'Identifier|TeamIdentifier|Authority'

# 3. What each is signed with: the App Group must be in both.
codesign -d --entitlements :- "$appex"
codesign -d --entitlements :- "$app"

# 4. What each profile grants, and which App ID it is for.
for bundle in "$app" "$appex"; do
  security cms -D -i "$bundle/embedded.mobileprovision" > "$work/profile.plist"
  plutil -extract Name raw -o - "$work/profile.plist"
  plutil -extract Entitlements xml1 -o - "$work/profile.plist"
done

# 5. The extension's Info.plist: identifier, versions equal to the app's, the activation rule.
plutil -extract CFBundleIdentifier raw -o - "$appex/Info.plist"
for key in CFBundleShortVersionString CFBundleVersion; do
  echo "$key: app $(plutil -extract $key raw -o - "$app/Info.plist") / extension $(plutil -extract $key raw -o - "$appex/Info.plist")"
done
plutil -extract NSExtension xml1 -o - "$appex/Info.plist"
```

Q1's first half passes when all five hold, read for each bundle by itself: the extension's identifier is `com.mistermorph.console.share`, its profile is the one for that identifier, and the App Group is in the signed entitlements of both. `build-ios.sh` passing its own check (a count of `.appex` bundles, a valid signature, a profile present) is not one of the five and does not stand in for them. Record the job's URL and the output in the evidence table.

### 5. Install: TestFlight, internal testers only

Q1 asks that the build installs. That needs one upload: run again with `upload=true` and `submit=false`, then add the build to the internal group by hand (`ios_release.md`, Part 8). `submit=false` keeps it from external testers and from Beta App Review.

The upload uses up its build number, which comes from the version. Choose a version that no release will reuse; this is the owner's call.

App Store Connect's processing email, or its absence, is evidence too: a rejected extension bundle is reported there (the hand-written `Info.plist` is a known risk, see [probe/Info.plist](probe/Info.plist)).

### 6. Evidence for Q2 and Q3

Keep them apart: each has its own row in the table.

- **Q3, on a device with the TestFlight build**: share a page from Safari, and selected text from Notes. Record whether Morph is offered for each, the extension's final words, that iOS stays in the sharing app, and that Morph is not offered for a photo.
- **Q2, after Q3**: the staged share must reach the composer through `morph.share.pending` when the user returns to Morph. This needs the app-side reader, which does not exist. Settle the three unknowns of [the open question](#the-open-question-how-ios-native-code-answers-morphshare) first, on the probe branch.
- **A weaker Q2 check without a device** (PROPOSED, not run): build for the simulator, find the group's container with `xcrun simctl get_app_container booted com.mistermorph.console groups`, write a staged share there by hand, start the app, and take a screenshot (`xcrun simctl io booted screenshot`). The simulator does not enforce provisioning, so this shows the reader and the layout, not the signed entitlement.

## Evidence

Fill in the right-hand column from real runs. "Pending" means no evidence exists.

| Slot | What counts | State |
| --- | --- | --- |
| Q1-a Embedded and signed | The five inspection results of step 4, with the job's URL | **Pending.** Blocked: the extension App ID, App Group and second profile are not known to exist (the Apple account was not checked); the workflow maps no extension secret and passes one profile; no macOS here. |
| Q1-b Installs | The TestFlight build installed on a device | **Pending.** Blocked on Q1-a and an upload. |
| Q2 App Group read | A share staged by the extension shown in Morph's composer, read through `morph.share.pending` | **Pending.** Blocked: no iOS native reader, and how to attach one is open. |
| Q3-a Share sheet offers Morph | Observed for a web address and for text, and not for a photo | **Pending.** Blocked: no device or simulator. |
| Q3-b Completion and no auto-switch | The extension's final words and the manual return, observed | **Pending.** Blocked as Q3-a. |

Done on Linux:

| Item | Evidence |
| --- | --- |
| The pinned nsh documents repeated `--profile` and validates `ios.extensions` | `nsh package --help`; messages in the 0.10.1 binary |
| The iOS runtime is not available on Linux | `nsh component add ios`, exit code 1 |
| The host contract is fixed and the JavaScript side consumes it | `mobileHost.ts`, `platform.ts`, `incomingShares.ts` (FT410) |
| nsh has no built-in iOS share target | Generated docs of the `openText` event |
| `build-ios.sh` passes several profiles and checks embedded extensions | The script, exercised with stand-in tools on Linux only |
| A probe extension exists as source | [`probe/`](probe/), never compiled |

Not claimed: an unsigned build, a simulator build, a compiled extension, or any behaviour of iOS.

## Estimate for FT352

Scope: a web address and text only. Files stay out of the first iteration.

The estimate is rough, and it assumes Q1 to Q3 pass with the App Group route.

| Part | Size |
| --- | --- |
| The extension: Swift, `Info.plist`, wording in the Console's seven languages, a build step in `build-ios.sh` for device and simulator | Small. About 200 lines of Swift. |
| The app-side reader: a native store with `pending` and `release`, age limits, and its wiring in `mobileHost.ts` with stand-ins for the other targets | Medium. The store's logic is plain file handling and can be unit-tested on Linux. The attachment to nsh is the unknown. |
| `nsh.json`, `build-ios.sh` and the release guide (`ios_release.md` Parts 2, 3 and 6) | Small. |
| Owner work: Apple account, secrets, the workflow edit | Small, but it gates everything and is outside the factory. |
| Verification on a device through TestFlight | The main cost. Each round is a CI build plus Apple's processing, and there is no local Mac. |

In total: about three to five factory runs, and most of the elapsed time is the device loop, not the code.

What would raise it:

- The app-side reader cannot be attached with nsh 0.10.1, so an nsh upgrade comes first.
- App Store Connect refuses an extension built with `swiftc`, so an Xcode project is needed.
- The share sheet's rule needs tuning for the apps people share from.

Files are a separate decision, and roughly double the work: the extension must copy large files within its memory limit, the store needs the `read` and `upload` messages with native uploads (and the end-to-end encrypted path), and the activation rule widens to types that need their own review.
