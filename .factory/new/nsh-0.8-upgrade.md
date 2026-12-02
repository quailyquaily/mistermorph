# Upgrade nsh from 0.6.0 to 0.8.0: the Console, the desktop app, Android, CI and docs

## lyric · 2026-12-02 23:20
(Written by Claude Code from my words in a session.)

Upgrade to nsh v0.8.0 (https://github.com/longbridge/nsh/releases/tag/v0.8.0). We are on 0.6.0, so v0.7.0's breaking changes apply too (https://github.com/longbridge/nsh/releases/tag/v0.7.0); read both releases' Breaking Changes before starting.

**Install it beside 0.6.0, not over it.** `nsh update` replaces the one installed nsh, and other builds on the machine still need 0.6.0. The installer takes `NSH_INSTALL_DIR`: `curl -fsSL https://github.com/longbridge/nsh/releases/download/v0.8.0/install.sh | NSH_INSTALL_DIR=$HOME/.nsh-0.8.0 sh`, then run this work with `$HOME/.nsh-0.8.0/bin` first on PATH. Do not run `nsh update` and do not change `~/.nsh`; the owner switches the machine's nsh after the merge.

What it touches (found in a session; check each):

1. **Console** (`web/console-nsh`), first, with `nsh check` clean and `scripts/test.sh` green under 0.8.0:
   - `Speech` moved to `nsh-extra` in 0.7 (3 files: voice input): `nsh add nsh-extra --features speech`, import from `"nsh-extra"`; tests use `app.fake("nsh-extra/speech", ...)`.
   - `Share` moved to `nsh-extra` in 0.8 (5 files): `--features share`, import from `"nsh-extra"`.
   - The one `nsh/mobile` import: `SegmentedControl`, `Switch` and `DateTimePicker` left it for the nsh-system-controls nshm.
   - Behaviour to check through the tests: on macOS a pointer press no longer moves keyboard focus (`ref.focus()` in `onPress` where it relied on it), Escape reaches focused content with `captureKeys` before an open Popover or Sheet, a dialog focuses its first control, desktop alerts no longer dim the window, `Clipboard.writeText` resolves with a result, the bundler fails on an import nothing resolves, `nsh-extra` follows the building nsh's version.
   - Unaffected as far as found: no `WebSocket`, auth session or `<Window>` code.
   - Update `web/console-nsh/PORTING.md` for traps that are gone or new.
2. **Desktop app** (`desktop/nsh`, Rust): `nsh-base`, `nsh-engine` and `nsh-platform-gpui` from `=0.6.0` to `=0.8.0` (`Cargo.toml`, `Cargo.lock`), the renamed Rust names (`NavStack`, `NavPage`, `Dialog`, `AlertDialogRequest`), new struct fields (`..Default::default()`), windows that close on their own (`window()`, `quit()`, `application.quitMode`), and the six patches in `desktop/nsh/patches` against nsh-platform-gpui 0.6.0 (gpui-masks, paste-images, paste-intent, paste-paths, scroll-speed, wayland-touchpad): re-apply each to 0.8.0, or drop it where 0.8.0 already does what it did, saying which in the feat doc. `desktop/nsh/README.md` and its build notes.
3. **Android**: the app's patched copy of 0.6.0's `ScrollBox.java` (`docs/feat/feat_20261125_android_nested_scroll.md`): check 0.8.0's own; keep the patch rebased on it, or drop it if 0.8.0 fixes the nested scroll. `docs/app.md`.
4. **CI and docs**: `.github/actions/setup-desktop-build`'s `nsh-version` and the workflows that pass it, `README.md`, `AGENTS.md` ("nsh (0.6.0)"), `docs/console/corners.md` and the other docs that name 0.6.0.

Write the findings (what changed, each patch kept or dropped and why, what could not be checked) in a feat doc. A part that cannot be done or checked here (an Android device, a macOS or Windows desktop build) is said so in the item, not guessed.

The factory's own `rules` in `factory.toml` still say "nsh 0.5.0"; I update that file myself.
