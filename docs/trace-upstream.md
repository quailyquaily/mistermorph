# nsh Upstream

What Mister Morph sends to [nsh](https://github.com/longbridge/nsh): the pull requests and issues
opened there, and, for each patch we carry against nsh, whether it has gone upstream and when it can
be dropped. Update this page when a pull request or issue is opened, merged or closed, and on every
nsh upgrade.

Last checked: 2026-12-03, against nsh 0.8.0 (the version we pin) and nsh `main` at `9c0790ef`.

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
- **Checks before sending a GPUI change:** in `crates/gpui`, `cargo test`, `cargo clippy` and
  `cargo +nightly fmt --all`. The crate's default features need the GTK development libraries; the
  desktop app's own feature set (`desktop/nsh/Cargo.toml`) builds without them, and the window
  tests (`src/tests.rs`) need the `shot` feature too.

## Patches we carry

| Patch | Where | Upstream | Drop it when |
|---|---|---|---|
| `nsh-wayland-touchpad` | `desktop/nsh/patches` | PR [#4154](https://github.com/longbridge/nsh/pull/4154), open | A release has #4154 |
| `nsh-paste-images` | `desktop/nsh/patches` | PR [#4155](https://github.com/longbridge/nsh/pull/4155), open: the file's name and type only | Never in full: converting BMP, TIFF and ICO to PNG is ours. With #4155 it keeps only the conversion |
| `nsh-paste-paths` | `desktop/nsh/patches` | Mostly fixed by nsh's own [#4032](https://github.com/longbridge/nsh/pull/4032) (merged 2026-12-02, after 0.8.0): backslashes in Unix file names | Recheck on the release after 0.8.0. What #4032 leaves: a non-Unicode Linux file name is made lossy, and a path with no URL is our `file:` stand-in (app-shaped) |
| `nsh-paste-intent`: `insertText` | `desktop/nsh/patches` | PR ready, not opened (branch `gpui-insert-text`) | A release has it |
| `nsh-paste-intent`: the paste gate (`set_paste_gate`) | `desktop/nsh/patches` | Not sent. A new hook, so an issue first; its paste mark (`file:#morph-inserted`) is ours and would need a design nsh agrees to | — |
| `nsh-gpui-masks` | `desktop/nsh/patches` | Declined in issue [#1278](https://github.com/longbridge/nsh/issues/1278): "maskImage cannot be supported on the GPUI backend". A PR branch is drafted but held (`gpui-mask-image-text`) | Not expected |
| `nsh-scroll-speed` | `desktop/nsh/patches` | Not sent: doubling the scroll amount on Windows and Linux is a taste choice, not a bug | — |
| `nsh-perf-monitor` | `desktop/nsh/patches` | Not sent yet. Planned as an issue first: an embedding app cannot read the engine's JS VM samples itself | An nsh API for them |
| `InputBox.java` (FT197) | `web/console-nsh/android/src/com/longbridge/nsh/` | Not sent. Bounds a pasted image's read and tells the app when one is refused; before Android 12, keeps a menu Paste from inserting an image's URI as text | A release with the fix |

The desktop patches are described in `desktop/nsh/README.md` ("Patches to nsh-platform-gpui"), the
Android one in `docs/feat/feat_20261202_nsh_0_8_upgrade.md`.

## Pull requests

| PR | Opened | State | What | Our patch |
|---|---|---|---|---|
| [#4154](https://github.com/longbridge/nsh/pull/4154) | 2026-12-03 | Open | gpui: Scroll a Wayland touchpad as far as the fingers move | `nsh-wayland-touchpad` |
| [#4155](https://github.com/longbridge/nsh/pull/4155) | 2026-12-03 | Open | gpui: Name a pasted image by the format the clipboard gave | `nsh-paste-images` (part) |
| [#2518](https://github.com/longbridge/nsh/pull/2518) | 2026-11-19 | Merged 2026-11-19 | android: Leave no keyboard padding in a dialog's scroll view | The Android `ModalKeyboardRoom` (dropped with 0.8.0) |

### Prepared, not opened

The branches are in the clone at `~/Codework/arch/nsh` (a worktree each) and are pushed to the fork
`lyricat/nsh` only when opened.

| Branch | Worktree | Title | State |
|---|---|---|---|
| `gpui-insert-text` | `~/Codework/arch/nsh-insert-text` | gpui: Carry out insertText so a reported paste is not lost | Committed and tested; ready to open |
| `gpui-mask-image-text` | `~/Codework/arch/nsh-mask-image` | gpui: Fade text through a linear maskImage | Held, not committed or tested: the maintainer has ruled `maskImage` out on GPUI (#1278) |

## Issues

| Issue | Opened | State | What |
|---|---|---|---|
| [#2101](https://github.com/longbridge/nsh/issues/2101) | 2026-11-15 | Fixed by #2106 | Android: a backdrop-filter view under another one can stay unblurred |
| [#1286](https://github.com/longbridge/nsh/issues/1286) | 2026-11-08 | Open | web: scrolling costs 20x native |
| [#1278](https://github.com/longbridge/nsh/issues/1278) | 2026-11-08 | Closed | gpui: maskImage is ignored, and repeating gradients blur past 768 px. Repeating gradients fixed by #1546; `maskImage` declined on GPUI |
| [#1277](https://github.com/longbridge/nsh/issues/1277) | 2026-11-08 | Fixed by #1546 | docs: repeating-linear-gradient isn't documented |
| [#1276](https://github.com/longbridge/nsh/issues/1276) | 2026-11-08 | Not planned | base: TextView tables can't fit a phone |
| [#1275](https://github.com/longbridge/nsh/issues/1275) | 2026-11-08 | Not planned | base: Select has no way to open its list below the trigger |
| [#1274](https://github.com/longbridge/nsh/issues/1274) | 2026-11-08 | Fixed by #1299 | base: Button drops its tooltip prop |

## On each nsh upgrade

1. For each open pull request above, check whether the new release has it; if so, drop or shrink
   the patch and move the row to its final state.
2. Re-apply the patches that remain (`desktop/nsh/README.md`) and note in the upgrade's feat doc
   which ones are still needed and why.
3. Update "Last checked" at the top.
