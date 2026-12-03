---
date: 2026-12-02
title: nsh 0.8.0 for the Console, the desktop app and the Android app
status: implemented (Console tests and the Linux desktop build checked; no Android, iOS, macOS or Windows build run)
---

# nsh 0.8.0

The Console (`web/console-nsh`), the desktop app (`desktop/nsh`), the Android and iOS apps and CI
move from nsh 0.6.0 to 0.8.0. What changed in nsh, and what the Console had to do about it, is
listed in `web/console-nsh/PORTING.md` ("nsh 0.8.0"). This note records the decisions and what was
and was not checked.

## Console

### Speech is the nshm nsh-extra's

nsh 0.7 moved `Speech` (and `Share`) to the nshm nsh-extra, and `SegmentedControl`, `Switch` and
`DateTimePicker` to nsh-system-controls. The Console uses only `Speech`: its `Switch` is nsh/base's,
`BackHandler` comes from nsh/mobile, and it shares nothing.

- `nsh add nsh-extra --features speech`: `nsh.json` `dependencies` and a new `nsh.lock`.
- `components/chat/voice.ts` imports `Speech` and `SpeechSession` from `"nsh-extra"`. The API did not
  change (`available()`, `start({ lang, interim })`, the session's `result` and `end`).
- Tests use the nshm's fake: `app.fake("nsh-extra/speech", "hear", [text])` in place of
  `app.hear(text)` (tests/chat-voice.test.tsx, tests/android-voice.test.tsx).

**Decision: nsh-extra is linked on iOS and the desktops only.** nsh-extra has Rust. An app that
links it gets its own runtime built for the web (Rust, clang, `llvm-ar`, wasm-bindgen) and its own
runner for Android (the NDK), and neither the web nor Android uses the recognizer: both record
with the host (host.js, the APK's Java). So the dependency has
`"targets": ["ios", "macos", "windows", "linux"]`, and `"resolve": {"alias": {"nsh-extra":
"./lib/speechStandIn.ts"}}` gives every other target a module that recognizes nothing
(`available()` is false, `start()` throws `ERR_FEATURE_UNAVAILABLE_ON_PLATFORM`).

- The web build (`scripts/build-web.sh`) keeps the prebuilt runtime and bundles the stand-in (checked:
  18 s, no `"nsh-extra"` import in the bundle).
- Headless `nsh test` runs as the host's desktop, so the real module and its fake are there.
- The desktop bundle (`nsh build`) imports `"nsh-extra"` natively (checked in the built bundle).

### Presses and the keyboard focus

nsh 0.7 made a press outside the focused field end its editing on the desktops and the web, as a
click on a page does, unless the press is in a view inside a `focusable={false}` one. Android keeps
the focus.

**Decision: keep the Console's behaviour.** The Console had been built, and tested, so that pressing
the composer's controls, an entry of a reply, a fold of Solo's dashboard or a topic leaves the
composer focused (closing the detail panel then returns to the composer). Two views now carry
`focusable={false}`, the toolbar case nsh's docs name:

- the composer's frame (`components/chat/ChatComposer.tsx`), wherever the composer is;
- the chat page's row of columns (`pages/chat/ChatPage.tsx`): the topics, the conversation, Solo's
  dashboard and the workspace panel.

`focusable` counts only for the view that has it, so the buttons inside are still Tab stops. The
frame itself, which focuses the field when pressed, is no longer a Tab stop.

Tests changed for nsh behaviour the Console takes as it is:

- A dialog opens with its first control focused on the desktops: one Tab fewer reaches a card
  (tests/paste-intent-dialog.test.tsx).
- Apply takes the focus off the JSON dialog's field, so Escape reaches the dialog without a Tab
  first (tests/settings-json-dialog.test.tsx).
- A headless `drag` on a desktop is the mouse, which scroll views do not follow: the place row is
  scrolled with `app.scroll` (tests/workspace-dir-picker.test.tsx).
- The composer-field fixture's draft buttons stand in for programmatic drafts and sit in a
  `focusable={false}` row (tests/fixtures/composer-field-app.tsx). A one-line field's content size
  is now a whole point, rounded up (tests/chat-composer-field.test.tsx).
- A long reply measures taller on a phone, so the scroll-anchor test scrolls until it is off screen
  rather than a fixed 1800 pt (tests/chat-scroll-anchor.test.tsx).
- The X login stub approves once the test has seen the wait: the press step had settled over both
  quick answers (tests/settings-integrations-channels.test.tsx).
- In Chrome, the sentence that wrapped the composer's field onto a second line fits one line now: it
  is longer (tests/web/chat-composer-rows.test.tsx).
- In Chrome, a press on the paste fixture's buttons ends the field's editing, and the next paste
  goes in at the end: the test selects the word again before it. That a held paste replaces the
  selection it was made over, after the field lost the focus, is still tested
  (tests/web/chat-held-paste.test.tsx).

### Paste

`PasteEvent` has `tooLarge`, and `Input` takes `pasteMaxSize`. The Console sets no `pasteMaxSize`: it
checks sizes itself, as before.

## Desktop app

- `nsh-base`, `nsh-engine` and `nsh-platform-gpui` are `=0.8.0`. The new `nsh-extra =0.8.0`
  (feature `speech`) is registered beside nsh-base (`set_ui_sets` in `src/main.rs`), because the
  bundle imports it. The app still records voice with its own recorder (`src/voice.rs`).
- No Rust names used by the app were renamed. `tests/nsh_features.rs` passes unchanged: 0.8.0's
  default features are 0.6.0's.
- **gpui-fast at 0.1.19.** `cargo update` took the gpui-fast crates to 0.1.20, whose
  gpui-fast-macros does not build on the pinned toolchain (1.99.1). `Cargo.lock` keeps every
  gpui-fast crate at 0.1.19, the version nsh 0.8.0's own lock has (`--precise 0.1.19`). That also
  took wasm-bindgen back to 0.2.129. `gpui_platform` asks for 0.1.19.
- **`build.rs` and `CARGO_TARGET_DIR`.** With the nshm, `nsh build` builds a crate of nsh-extra's
  declarations with Cargo. If a `CARGO_TARGET_DIR` set for the outer build is inherited, that Cargo
  uses the outer build's target directory and waits for ever for the outer build's lock (seen
  here). `build.rs` now removes `CARGO_TARGET_DIR` from `nsh build`'s environment. Without the
  variable the build was fine as it was, so nothing else in `build.rs` changed.

### Patches to nsh-platform-gpui

All six were re-applied to 0.8.0 (`vendor/nsh-platform-gpui`, `patches/*.patch` regenerated). None
is redundant in 0.8.0. 0.8.0 plus the six patches, applied in order with `git apply`, is
byte-for-byte the vendored copy (apart from cargo's `.cargo-ok` and `.cargo_vcs_info.json`).

| Patch | Why it stays |
| --- | --- |
| `nsh-wayland-touchpad` | gpui-fast-linux 0.1.19 still multiplies Wayland touchpad amounts by 3 (`let modifier = 3.0`). |
| `nsh-gpui-masks` | 0.8.0's GPUI renderer still draws no `maskImage`. Rebased onto 0.8.0's rounded `clip_path`, which shares the clip stack with the masks. |
| `nsh-scroll-speed` | 0.8.0 still passes GPUI's scroll amounts on as they are. |
| `nsh-paste-images` | 0.8.0 still names every clipboard image `image.png` (`PastedFile::image`). |
| `nsh-paste-paths` | 0.8.0 still makes `file:` URLs of copied files its own way. |
| `nsh-paste-intent` | 0.8.0 still only warns on `insertText` ("not supported on GPUI yet"). The paste gate moved into 0.8.0's new `paste_content`, so the test agent's pastes go through it too. |

## Android app

- **ScrollBox patch dropped.** 0.8.0's `ScrollBox` has `childClaimed`: an inner scroll view's
  `requestDisallowInterceptTouchEvent` sets it, and the outer one then stands aside on the move. That
  is what `ScrollBox.java`/`ScrollClaim.java` did. They and `ScrollClaimTest` are removed
  (`feat_20261125_android_nested_scroll.md` is marked superseded).
- **ModalKeyboardRoom dropped.** 0.8.0's `Mounter` pads no scroll view whose window is not the app's
  root, and reveals the field once the window has shrunk (`scrollShrank`). The dialog windows'
  empty band that `ModalKeyboardRoom` took back is no longer made. It and its install in
  `MorphApplication` are removed.
- **InputBox patch kept, rebased.** 0.8.0's field still reads a pasted image's whole stream, and
  before Android 12 still leaves a menu Paste's URI to TextView. `InputBox.java` is 0.8.0's
  (SHA-256 `7df3e10d…5dab` of the crate's source) with the FT197 change made again. One difference
  from FT197: a field with 0.8.0's `pasteMaxSize` keeps 0.8.0's own read (`Picker.readFile`), and
  the bounded read is used only without it (the Console's case).
- `scripts/android-host.sh`: `patched_nsh=0.8.0`, `patched_classes=(InputBox)`; the `ScrollClaimTest`
  run is gone.
- `scripts/build-android.sh` runs `nsh package` with a failing `cargo` first on `PATH`. nsh 0.8
  builds an app's own runner whenever it finds Cargo ("no cargo here" otherwise); the stub keeps the
  prebuilt runner, the one the patched InputBox is built against, and needs no NDK.
- **`android/res` is nsh's now** (fix after v0.3.164's release run). nsh 0.8 compiles and links the
  app's `android/res` itself; the script's own `res.zip`, appended to each `aapt2 link`, defined the
  launcher and notification icons twice and aapt2 refused the link. The script no longer compiles
  or appends it; its aapt2 shim still patches the manifest (`android-manifest.mjs`).

## iOS

`scripts/build-ios.sh` adds Rust's `aarch64-apple-ios` target when rustup is there and the target is
missing: the iOS app links nsh-extra, which has Rust.

That runner is built against the active Xcode's iOS SDK, which `nsh package` also writes into
Info.plist (`DTSDKName`). nsh 0.6's prebuilt runner had been built with the iOS 26.5 SDK; on
macos-15, whose default Xcode is 16.4 (iOS 18.5), v0.3.163 and v0.3.164 were refused by App Store
Connect (409, "must be built with the iOS 26 SDK or later"). `.github/workflows/build_ios.yml` now
selects `/Applications/Xcode_26.3.app` (iOS 26.2 SDK) before the build and fails early when the
selected iOS SDK is older than 26. Not run: no macOS here.

## CI and docs

- `.github/actions/setup-desktop-build/action.yml`: `nsh-version` defaults to `v0.8.0`. The
  workflows pass no version, so none of them changes.
- `AGENTS.md`, `README.md`, `docs/zh-CN/README.md`, `docs/ja-JP/README.md` (they said 0.4.0),
  `docs/app.md`, `docs/console/corners.md` (0.8.0 sources read again), `desktop/nsh/README.md`,
  `web/console-nsh/PORTING.md`.
- Comments that say what nsh 0.6 did, where it was found, were left as they are: they say what was
  checked on which version.
- `.factory/factory.toml` still says nsh 0.5.0; its owner updates it.

## Checks

- Console: `nsh check`; `scripts/test.sh` with the Chrome runs: 222 files, only `todo-calendar`
  failing, which depends on the host's time zone and fails on the base too. Run in parallel, nsh
  0.8 fails some files at their start ("bundle failed: checksum error", "read after the end of the
  buffer"); the script's run of each by itself passes them. The two Chrome files changed after
  that run were run again by themselves.
- Web build: `scripts/build-web.sh` into a temporary folder.
- Desktop (Linux): `cargo build` and `cargo test` in `desktop/nsh` (118 + 1 + 5 tests), with the
  bundle built by `build.rs`.
- Go: `gofmt`, `go vet ./...`, `go test ./...`.

## Not checked

- Android: no JDK or Android SDK here. The rebased `InputBox.java` was not compiled,
  `scripts/android-host.sh test` was not run, no APK was built, and nothing was checked on a device:
  the nested scroll views and dialog keyboards on nsh's own code, and pastes.
- iOS, macOS and Windows builds, and `build-ios.sh`'s new rustup step.
- CI's nsh install of v0.8.0.
- The desktop app was built and tested, not run: touchpad, masks and pastes on 0.8.0 were not seen in
  a window.
- The press and focus behaviour in a real browser or desktop window: only headless tests covered it.
