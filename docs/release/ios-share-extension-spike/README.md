# iOS Share Extension probe (FT351, FT352)

An opt-in build of the iPhone app with a Share Extension for web addresses and text.
It is a probe: tagged releases and ordinary builds have no extension, no App Group and no reader.

Run **Build iOS App** manually with **Build and verify the FT351 share extension** selected.
The probe skips TestFlight upload and external submission even if both boxes are checked.

```sh
gh workflow run build_ios.yml --ref master -f version=0.3.229 -f share_probe=true -f upload=false -f submit=false
```

## Status

| Question | Answer | Evidence |
| --- | --- | --- |
| Q1. Can nsh embed and sign an extension with an App Group? | Yes | [Signed run 52978855506](https://github.com/quailyquaily/mistermorph/actions/runs/52978855506/job/164032783387) at `730acde56`: `PlugIns/MorphShareProbe.appex`, both profiles, both App Group entitlements |
| Q2. Does the app read what the extension staged? | Not proven | Reader written and tested on Linux (below). Never compiled for iOS, never run on a device |
| Q3. Does the share sheet offer Morph and stage a share? | Not proven | Needs a device |

Signing proves Q1 only. **FT352 stays gated**: the production feature is not built until a probe
build on a device shows Q2 and Q3. Nothing here ships in a release build.

## Parts

| Part | Where | Runs in |
| --- | --- | --- |
| Extension (writer) | [probe/ShareViewController.swift](probe/ShareViewController.swift), [probe/Info.plist](probe/Info.plist) | The share sheet's process |
| Reader | [probe/reader](probe/reader) (Rust, an nshm named `morph-share-probe`) | The app's process |
| Receiving side | `web/console-nsh/lib/mobileHost.ts`, `lib/incomingShares.ts` (FT410, unchanged) | The app's JS |

The extension writes `shared/<id>/text` and `subject` in the container of
`group.com.mistermorph.console`, then `ready` last. `<id>` is 28 hex digits: the time in
milliseconds, then random ones. On success it says "Staged in Morph — switch back to Morph to send".
It sends nothing and does not open Morph.

The reader answers the contract Android's native part answers (`SharedFiles.java`):

- `pending` lists ready shares oldest first as `{ id, files: [], text?, subject? }`. It takes nothing.
- `release` deletes one share by id. A second release, an unknown id and anything that is not
  8 to 40 lower-case hex digits do nothing, so no path leaves `shared/`.
- A share without `ready` is invisible, and removed after 30 minutes. A ready share is removed after 3 days.
- Text is cut to 64 KiB and a subject to 1 KiB at a whole UTF-8 character, again on reading.
- No container, no `shared/` directory or no ready share answers `[]`.
- Links to directories or files are neither read nor followed. Names that are no ids are left alone.

The directory is the only state. The reader keeps nothing in memory.

## How the app reaches the reader

The shared contract is `host.call("morph.share.pending")` and `host.call("morph.share.release")`.
In nsh 0.10.1 a packaged iOS app cannot answer its own host calls:

- The packaged runner's `main` only sets the UI sets and calls `nsh_ios_app::main()`
  (`nsh-ios-app-0.10.1/src/main.rs:4-7`).
- That builds its options in a private `setup()` with `..AppOptions::default()`
  (`nsh-ios-app-0.10.1/src/lib.rs:61-80`). The host channel is `AppOptions::host`
  (`nsh-platform-ios-0.10.1/src/app.rs:67-70`), a new, empty one by default.
- The running app's view is a private thread-local (`nsh-platform-ios-0.10.1/src/app.rs:96`).
  No public function returns it or its channel.
- A call on a channel without a handler fails: "the embedding app handles no …"
  (`nsh-engine-0.10.1/src/host_channel.rs:598-614`).
- `nsh_app_set_host_handler` (`nsh-platform-ios-0.10.1/src/embed.rs:1530`) belongs to the
  embedding API for a custom UIKit app, not to the packaged runner.

What nsh does offer a packaged app is an nshm: a Rust crate with a `#[native_module]` entry,
linked into the runner and imported from JS (`nsh-extra-0.10.1/src/lib.rs:63`, the pattern
`nsh-extra`'s speech module already uses in this app). nsh 0.10.1 takes one by path:
its `nsh.json` error text reads `{ "version", "features", "targets", "github" | "git" | "path", "tag" | "rev" }`,
and its template says `"dependencies": { "<specifier>": { "path": "<dir>" } }`.

So the reader is an nshm, and `lib/mobileHost.ts` asks it when the host channel does not answer:

1. At boot it calls `host.call("morph.share.pending")`. Android's native part answers. Nothing changes there.
2. If that fails it calls `ShareProbe.pending()` from `morph-share-probe`.
   In the probe build this is the reader. Everywhere else it is
   `lib/shareProbeStandIn.ts` (`resolve.alias` in `nsh.json`), which rejects.
3. Whoever answered is asked from then on. If nobody did, the app is no share target, as before.

FT410's receiving side is unchanged: a new topic's draft in Topics mode, Solo's draft in Solo mode,
appended to words already there, released only after the words are in the draft, never sent.

### What keeps it out of release builds

- `web/console-nsh/nsh.json` lists no `morph-share-probe` dependency, no `ios.extensions` and no
  `ios.entitlements`. It only names the stand-in for the import.
- `scripts/build-ios.sh` links the reader only when `IOS_SHARE_PROFILE_PATH` is set. Only the
  workflow's probe step sets it. The script copies the crate to `ios-spike/reader`, adds the
  dependency for iOS with [probe/link-reader.mjs](probe/link-reader.mjs), and restores `nsh.json` on exit.
- The workflow needs no change: the existing `share_probe=true` run now also links the reader.

## Signing

Assign both explicit App IDs to the App Group `group.com.mistermorph.console`.
Generate an App Store Connect profile for each using the same Apple Distribution certificate.
Store the Base64-encoded profiles in repository secrets.

| Bundle ID | Secret |
| --- | --- |
| `com.mistermorph.console` | `IOS_PROVISIONING_PROFILE_BASE64` |
| `com.mistermorph.console.share` | `IOS_SHARE_PROVISIONING_PROFILE_BASE64` |

The job compiles the Swift extension, adds the extension and group entitlements to the
runner's copy of `nsh.json`, and passes both profiles to nsh. The build checks the signatures
and [verifies](probe/verify.py) the embedded profiles, identifiers, team, App Group, versions
and activation rules before uploading the Morph-ios artifact.

## Checked on Linux

```sh
# The reader's rules: 12 tests (order, ready gate, caps, expiry, release, path refusal, links, JSON).
cd docs/release/ios-share-extension-spike/probe/reader
rustc --edition 2021 --test src/store.rs -o "$TMPDIR/store-tests" && "$TMPDIR/store-tests"
# The whole crate against nsh-core 0.10.1, for the host target only.
cargo check && cargo test

# The probe's nsh.json step.
node --test docs/release/ios-share-extension-spike/probe/link-reader.test.mjs

# The app's side, with the test playing the reader: 7 tests.
cd web/console-nsh && scripts/test-file.sh tests/ios-share-probe.test.tsx --web-host tests/noHost.js
```

`build-ios.sh` was run with stand-ins for `nsh`, `codesign`, `security` and `plutil`:
an ordinary build gives nsh no reader; a probe build gives it the dependency and the crate;
`nsh.json` is restored after a success and after a failure.

## Not checked: needs macOS or a device

These were never run. A failure in any of them is a finding for Q2, not a regression in the app.

1. nsh accepts the path dependency with `"targets": ["ios"]` beside a `resolve.alias` of the same
   specifier, and uses the reader on iOS. `nsh-extra` works this way here, with a registry version.
2. The reader compiles for `aarch64-apple-ios`. Its iOS-only part is `shared_dir()` in
   `reader/src/lib.rs` (objc2-foundation's `containerURLForSecurityApplicationGroupIdentifier`).
3. nsh generates the module's JS face as `ShareProbe.pending()` and `ShareProbe.release(id)`.
4. The app's process can read and delete in the container with the injected entitlement.
5. The extension appears in the share sheet for a page and for selected text, and stages.
6. Returning to Morph shows the draft. Nothing reaches TestFlight from a probe run.

## Owner steps for Q2 and Q3

1. Run the workflow as above (`share_probe=true`, `upload=false`, `submit=false`).
2. In the **Build Morph.ipa** log, find `links morph-share-probe from ios-spike/reader on iOS`,
   both `Verified profile, signature and App Group` lines, and
   `the app's runner names the reader`. A warning instead of the last line means check 1 or 2 failed.
3. Install the artifact's `Morph.ipa` on a device registered for the profile, or upload that
   build to TestFlight by hand. The probe run itself never uploads.
4. Open Morph and sign in to a server. Leave it in Topics mode.
5. In Safari, share a page to **Morph**. Expect "Staged in Morph — switch back to Morph to send".
6. Switch back to Morph. Expect a new topic's composer holding the title, then the address. Nothing is sent.
7. Switch away and back twice. Expect the draft unchanged.
8. Force-quit Morph, share another page, then open Morph. Expect that page in a new topic's draft, once.
9. Share selected text with words already in the draft. Expect the text after them.
10. In Solo mode, share again. Expect Solo's own draft.
11. Send one draft. Expect one message, and no fetch of the address by the app.

Steps 6 to 8 passing answers Q2. Step 5 answers Q3. Record the run and device in this file.

Known limit, as on Android: a draft lives in memory. A share released into a draft is lost if the
app dies before Send.
