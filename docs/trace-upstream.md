# nsh Upstream

What Mister Morph sends to [nsh](https://github.com/longbridge/nsh): the pull requests and issues
opened there, and, for each patch we carry against nsh, whether it has gone upstream and when it can
be dropped. Update this page when a pull request or issue is opened, merged or closed, and on every
nsh upgrade.

Last checked: 2026-12-19, against nsh 0.10.1 (the version we pin and the latest release,
2026-12-18) and nsh `main` at `d30879d`.

## What nsh accepts

From nsh's `CONTRIBUTING.md` and `docs/dev/gpui.md`. They decide what is worth sending.

- **One pull request does one thing.** Commit titles are `<area>: <what it does>` (`gpui: …`,
  `android: …`, `core: …`).
- **Bug fixes, performance work and refinements** need no issue first.
- **The GPUI backend (`crates/gpui`) is for embedding** nsh in a GPUI app, not for standalone
  desktop apps (nsh points those to its AppKit, Win32 and GTK backends). A change there is accepted
  only as a bug fix or a performance improvement, as keeping up with nsh and GPUI Fast, or as
  something an embedding app needs and cannot do itself, agreed on an issue first. Porting another
  backend's feature to GPUI is not a reason on its own, and effects GPUI cannot draw natively
  (masks, blur, blend modes) are out of scope.
- **A fault of GPUI Fast is fixed in GPUI Fast.** A change in nsh that makes up for its behavior is
  declined, even when the bug is real (#4154).
- **New public API justifies itself** (since 2026-12-03). The description follows the pull request
  template and lists each item under `## Public API` with its use case and why existing API, the
  app's own code, a Rust extension or an nshm cannot do it. An option that completes an `nsh/base`
  component and is common in its domain needs no issue first (#4472).
- **Checks before sending a GPUI change:** in `crates/gpui`, `cargo test`, `cargo clippy` and
  `cargo +nightly fmt --all`. The crate's default features need the GTK development libraries; the
  desktop app's own feature set (`desktop/nsh/Cargo.toml`) builds without them, and the window
  tests (`src/tests.rs`) need the `shot` feature too.

## Patches we carry

| Patch | Where | Upstream | Drop it when |
|---|---|---|---|
| `nsh-wayland-touchpad` | `desktop/nsh/patches` | ❌ PR [#4154](https://github.com/longbridge/nsh/pull/4154), closed 2026-12-03 without merging: the bug is real, but the fix belongs in GPUI Fast (drop its 3x gain for finger scrolls on Wayland, and end the scroll on `axis_stop`). Not sent there yet. Still needed on 0.10.1: GPUI Fast 0.1.23 multiplies a Wayland touchpad's scroll by 3 as before | A GPUI Fast that nsh uses has the fix |
| `nsh-paste-images` | `desktop/nsh/patches` | ✅ PR [#4155](https://github.com/longbridge/nsh/pull/4155), merged 2026-12-03, in 0.9.0: the file's name and type only | Never in full: converting BMP, TIFF and ICO to PNG is ours. Since 0.10.1 the patch is that conversion only, in place of nsh's own `pasted_image` |
| `nsh-paste-paths` | `desktop/nsh/patches` | ✅ Mostly fixed by nsh's own [#4032](https://github.com/longbridge/nsh/pull/4032) (merged 2026-12-02, in 0.9.0): backslashes in Unix file names | Still carried on 0.10.1, where it applies unchanged. What #4032 leaves: a non-Unicode Linux file name is made lossy, and a path with no URL is our `file:` stand-in (app-shaped) |
| `nsh-paste-intent`: `insertText` | `desktop/nsh/patches` | 📝 PR ready, not opened (branch `gpui-insert-text`) | A release has it |
| `nsh-paste-intent`: the paste gate (`set_paste_gate`) | `desktop/nsh/patches` | ⚪ Not sent. A new hook, so an issue first; its paste mark (`file:#morph-inserted`) is ours and would need a design nsh agrees to | — |
| `nsh-gpui-masks` | `desktop/nsh/patches` | ❌ Declined in issue [#1278](https://github.com/longbridge/nsh/issues/1278): "maskImage cannot be supported on the GPUI backend". A PR branch is drafted but held (`gpui-mask-image-text`) | Not expected |
| `nsh-scroll-speed` | `desktop/nsh/patches` | ⚪ Not sent: doubling the scroll amount on Windows and Linux is a taste choice, not a bug | — |
| `nsh-perf-monitor` | `desktop/nsh/patches` | ⚪ Not sent yet. Planned as an issue first: an embedding app cannot read the engine's JS VM samples itself | An nsh API for them |
| Circular corners on boxes that clip a web view, on Android (`WEB_SAFE_CARD_CORNERS`, `WEB_SAFE_CONTINUOUS` in `web/console-nsh/components/corners.ts`) | `web/console-nsh` (a workaround in the app, not a patch to nsh) | ✅ PR [#4527](https://github.com/longbridge/nsh/pull/4527), merged, in 0.9.0. The workaround is still in the app: nothing was run on a phone for the 0.10.1 upgrade. The bug was: a web view in a box clipping to continuous corners kills the app under Vulkan (`web/console-nsh/PORTING.md`) | A phone shows 0.10.1 no longer crashes: the two constants go back to `corner-squircle` everywhere. FT261's in-window full screen can stay |
| `InputBox.java` (FT197) | `web/console-nsh/android/src/com/longbridge/nsh/` | ⚪ Not sent. Bounds a pasted image's read and tells the app when one is refused. nsh 0.10 reads a paste natively from open file descriptors and keeps an image's URI out of the text itself (before Android 12 too), so the patch is the bound and the notice only; it also reports `tooLarge` for a paste past `pasteMaxSize`, which the Console does not use (its own bound comes first) | nsh bounds an image's decoded size, not only its bytes |

The desktop patches are described in `desktop/nsh/README.md` ("Patches to nsh-platform-gpui"), the
Android one in `docs/feat/feat_20261202_nsh_0_8_upgrade.md` and, as made again on 0.10.1, in
`docs/feat/feat_20261219_nsh_0_10_upgrade.md`.

## Pull requests

| PR | Opened | State | What | Our patch |
|---|---|---|---|---|
| [#4527](https://github.com/longbridge/nsh/pull/4527) | 2026-12-05 | ✅ Merged, in 0.9.0 | android: Clip a box with continuous corners that holds a web view by path | The `WEB_SAFE_*` corners (a workaround, still in the app until a phone is checked) |
| [#4472](https://github.com/longbridge/nsh/pull/4472) | 2026-12-05 | ✅ Merged 2026-12-05, in 0.9.0 | calendar: Add defaultMonth, the month shown while there is no value | None |
| [#4154](https://github.com/longbridge/nsh/pull/4154) | 2026-12-03 | ❌ Closed 2026-12-03, not merged: to be fixed in GPUI Fast | gpui: Scroll a Wayland touchpad as far as the fingers move | `nsh-wayland-touchpad` (stays) |
| [#4155](https://github.com/longbridge/nsh/pull/4155) | 2026-12-03 | ✅ Merged 2026-12-03, in 0.9.0 | gpui: Name a pasted image by the format the clipboard gave | `nsh-paste-images` (part) |
| [#2518](https://github.com/longbridge/nsh/pull/2518) | 2026-11-19 | ✅ Merged 2026-11-19 | android: Leave no keyboard padding in a dialog's scroll view | The Android `ModalKeyboardRoom` (dropped with 0.8.0) |

### Prepared, not opened

The branches are in the clone at `~/Codework/arch/nsh` (a worktree each) and are pushed to the fork
`lyricat/nsh` only when opened.

| Branch | Worktree | Title | State |
|---|---|---|---|
| `gpui-insert-text` | `~/Codework/arch/nsh-insert-text` | gpui: Carry out insertText so a reported paste is not lost | 📝 Committed and tested; ready to open |
| `gpui-mask-image-text` | `~/Codework/arch/nsh-mask-image` | gpui: Fade text through a linear maskImage | ⏸️ Held, not committed or tested: the maintainer has ruled `maskImage` out on GPUI (#1278) |

## Issues

| Issue | Opened | State | What |
|---|---|---|---|
| [#2101](https://github.com/longbridge/nsh/issues/2101) | 2026-11-15 | ✅ Fixed by #2106 | Android: a backdrop-filter view under another one can stay unblurred |
| [#1286](https://github.com/longbridge/nsh/issues/1286) | 2026-11-08 | 🟢 Open | web: scrolling costs 20x native |
| [#1278](https://github.com/longbridge/nsh/issues/1278) | 2026-11-08 | ❌ Closed | gpui: maskImage is ignored, and repeating gradients blur past 768 px. Repeating gradients fixed by #1546; `maskImage` declined on GPUI |
| [#1277](https://github.com/longbridge/nsh/issues/1277) | 2026-11-08 | ✅ Fixed by #1546 | docs: repeating-linear-gradient isn't documented |
| [#1276](https://github.com/longbridge/nsh/issues/1276) | 2026-11-08 | 🚫 Not planned | base: TextView tables can't fit a phone |
| [#1275](https://github.com/longbridge/nsh/issues/1275) | 2026-11-08 | 🚫 Not planned | base: Select has no way to open its list below the trigger |
| [#1274](https://github.com/longbridge/nsh/issues/1274) | 2026-11-08 | ✅ Fixed by #1299 | base: Button drops its tooltip prop |

## On each nsh upgrade

1. For each open pull request above, check whether the new release has it; if so, drop or shrink
   the patch and move the row to its final state.
2. Re-apply the patches that remain (`desktop/nsh/README.md`) and note in the upgrade's feat doc
   which ones are still needed and why.
3. Update "Last checked" at the top.
