---
date: 2026-12-19
title: nsh 0.10.1 for the Console, the desktop app and the Android app
status: implemented (Console tests, the Linux desktop build and tests, and an Android APK build checked; nothing run on a phone, no iOS, macOS or Windows build)
---

# nsh 0.10.1

The Console (`web/console-nsh`), the desktop app (`desktop/nsh`), the Android and iOS apps and CI
move from nsh 0.8.0 to 0.10.1. What changed in nsh and what the Console had to do about it is
listed in `web/console-nsh/PORTING.md` ("nsh 0.10.1"). This note records the decisions and what was
and was not checked.

## Console

`nsh.json` asks for nsh-extra `^0.10.1`; `nsh.lock` has 0.10.1.

### Code that had to change

- **`computed` in a generic helper** (`pages/chat/ChatPage.tsx` `heldOnWayOut`): 0.10 added async
  overloads, so the callback's parameter and result are typed.
- **A spread on a `Canvas`** (`components/ui.tsx` `FabMark`, `components/todo/TodoFlow.tsx`): a
  Canvas evaluates a spread once for each prop it takes. A part probe made in the spread gave its
  ref and its layout listener to two different probes. The probe is made once and then spread.
  Only tests listen to these probes.
- **Dropped web links** (`components/chat/fileDrop.ts`): `onFileDrop` reports them in `links`, no
  longer in `uris`. Without a change a link dropped on the composer did nothing; the composer
  passes them to the host as before, and its refusal ("only files and folders on this computer")
  shows.
- **Pastes left unread** (`components/chat/filePaste.ts`, `pages/chat/chatController.ts`): a paste
  event's `tooLarge` files are counted and told with the existing "larger than 128 MiB" notice.

### Bugs the stricter tests found

- **The Settings save bar under a pane's scrim.** A side pane is a `Sheet`, modal over a scrim.
  The save bar was a view of the page, so with a pane open it was under the scrim: the first press
  on Save only closed the pane. The same on 0.8.0 (checked in Chrome with a 0.8.0 build); 0.10's
  test host refuses a press on a covered view, which is how it showed. An open pane now draws the
  bar in an `Overlay` of its sheet (`components/shared/sidePaneOver.ts`, `SidePane` in
  `components/ui.tsx`, `components/settings-page/SaveBar.tsx`). Checked in Chrome on a 0.10.1
  build: the bar is above the scrim, Save sends the request, the pane stays open.
- **The chat history going back to the newest message after a long jump up**
  (`components/chat/ChatHistoryList.tsx` `reported`). 0.10 caps a list's overscan at 1000pt a
  side, so a jump of several screens has rows measured on its way and the content's height changes
  under it. The list took "the last offset is past the new content's end" for content getting
  shorter under a list at its end, and scrolled to the end. It now counts that only when the list
  rests at the new end.

### Tests adapted (no change of behavior)

- A press on something under a pane's scrim, a dialog's scrim or a floating bar: the test closes
  the pane first, or scrolls the row clear (`android`, `audit`, `settings-integrations-panels`,
  `settings-profile-duplicate`, `settings-json-dialog`, `mobile-nav-roots`, `mobile-back-subpages`,
  `page-transitions-back`, `chat-solo-mode`).
- Typing replaces a selection and Escape closes a focused field's dialog (`chat-topic-rename`,
  `dialogs-over-sidebar`).
- An opening sheet takes the focus, so Tab starts from its first control (`chat-solo-dashboard`,
  `chat-solo-pinned`).
- `app.scroll` returns to the offset it was sent to when the content's height changes under it;
  the jump-to-latest tests measure every row first (`chat-jump-latest`).

## Desktop app

- `nsh-base`, `nsh-engine`, `nsh-extra` and `nsh-platform-gpui` are `=0.10.1`.
- **GPUI Fast 0.1.23, Rust 1.100.** nsh 0.10.1 uses gpui-fast 0.1.23, which needs
  `std::mem::DropGuard` (stable in Rust 1.100). `rust-toolchain.toml` pins 1.100.0 (was 1.99.1).
- **The window opens asynchronously.** `cx.open_window` returns a `Task` in GPUI Fast 0.1.23.
  `shell::open` returns that task and `main.rs` awaits it in the app's spawn; a window that fails
  to open is logged and the app quits with a failure, as before.

### Patches to nsh-platform-gpui

All seven were made again on 0.10.1 (`vendor/nsh-platform-gpui`, `patches/*.patch` regenerated).
0.10.1 plus the seven patches, applied in order, is the vendored `src` byte for byte.

| Patch | On 0.10.1 |
| --- | --- |
| `nsh-wayland-touchpad` | Still needed: GPUI Fast 0.1.23 multiplies a Wayland touchpad's scroll by 3. Merged by hand around 0.10's comment. |
| `nsh-gpui-masks` | Applies unchanged. |
| `nsh-scroll-speed` | Merged by hand: 0.10 added `ScrollDelta::Pages`. A page scrolls the surface's size, whatever the gain (`scroll_amounts` takes the page size; a new test). |
| `nsh-paste-images` | 0.10 names a pasted image by its format itself (our #4155). The patch keeps our conversion (`crate::paste_image`) in place of nsh's `pasted_image`. nsh's own test of the names expects an icon that does not decode as `image/ico`; ours names it `image/x-icon`, and the patch changes that expectation. |
| `nsh-paste-paths` | Applies unchanged. |
| `nsh-paste-intent` | Applies unchanged. |
| `nsh-perf-monitor` | Both test calls kept in `tests.rs`. |

## Android app

- **InputBox patch kept, smaller.** 0.10 reads a pasted file natively from its open descriptor
  (`Picker.Opened`, `mounter.paste(id, text, files, maxBytes, uris)`) and keeps an image's URI out
  of the text before Android 12 itself. `InputBox.java` is 0.10.1's (SHA-256 `ad141f94…61a8`) with
  ours in `pasted` only: an image is opened only when its declared size is within 128 MiB and the
  paste's images within 256 MiB together (checked again on the open descriptor's length), a field
  without `pasteMaxSize` has the engine read at most 128 MiB, and a refusal (too large, over the
  batch, unreadable) is told to the Console (`PasteNotices`). `PasteReads.readAtMost` is no longer
  used by the field; its bounds are.
- `scripts/android-host.sh`: `patched_nsh=0.10.1`.
- The `WEB_SAFE_*` corners (a web view in a box with continuous corners crashed under Vulkan) stay:
  nsh has the fix since 0.9.0 (#4527), but nothing was run on a phone for this upgrade.

## CI and docs

- `.github/actions/setup-desktop-build/action.yml`: `nsh-version` defaults to `v0.10.1`.
- `AGENTS.md`, `README.md`, `docs/zh-CN/README.md`, `docs/ja-JP/README.md`, `docs/app.md`,
  `docs/android_release.md`, `docs/console/web-performance.md`, `desktop/nsh/README.md`,
  `web/console-nsh/PORTING.md`, `docs/trace-upstream.md`, the build scripts' headers.
- Comments that say what an older nsh did, where it was found, were left as they are.

## Checks

- Console: `nsh check`; `scripts/test.sh` with the Chrome runs: 252 files, only `chat-solo-mode`
  failing, with two tests (the workspace panel kept as shut on coming back to Solo) that fail the
  same way on master with nsh 0.8.0.
- Web build: `scripts/build-web.sh`, opened in Chrome against a throwaway agent (Settings, Add
  Profile, typing, saving, the save bar over an open pane).
- Desktop (Linux): `cargo test` in `desktop/nsh` (176 + 1 + 5 + 1 tests); the patched crate's own
  tests in a copy of nsh 0.10.1 with the patches applied (344 unit tests and the window tests,
  with the app's features and `shot`); `scripts/build-desktop.sh`, and the built app started on a
  virtual X display with software Vulkan: the window opens, the backend starts, the setup page is
  drawn.
- Android: `scripts/android-host.sh test` (the JVM tests), and `scripts/build-android.sh` builds a
  debug-signed arm64 APK: the new `InputBox.java` compiles against 0.10.1's `nsh.aar` and replaces
  the runtime's classes.
- Go: `gofmt`, `go vet ./...`, `go test ./...`.

## Not checked

- Nothing on a phone or an emulator: pastes (the reworked `InputBox`), the keyboard, the web view
  corners.
- The desktop app was started, not used: the touchpad, wheel and page scrolling, masks and pastes on
  0.10.1 were not seen. No Wayland run.
- iOS, macOS and Windows builds; CI's install of nsh v0.10.1 and of Rust 1.100.
