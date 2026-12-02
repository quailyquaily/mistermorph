---
branch: factory/FT248-nsh-0.8-upgrade
round: 1
---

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


## factory · plan · 2026-12-02 23:30
Behaviour / Scope / Decisions / Checking (see item thread). Summary:
- Console (web/console-nsh) under nsh 0.8.0: Speech->nsh-extra(speech), Share->nsh-extra(share), SegmentedControl/Switch/DateTimePicker->nsh-system-controls nshm; nsh check + scripts/test.sh green; PORTING.md updated.
- Desktop (desktop/nsh): crates =0.8.0, renamed Rust names (NavStack/NavPage/Dialog/AlertDialogRequest), new struct fields (..Default::default()), window close/quit semantics; 6 patches re-applied to 0.8.0 or dropped where 0.8.0 covers them.
- Android: patched ScrollBox.java rebased on 0.8.0 or dropped; android-host.sh patched_nsh updated.
- CI: setup-desktop-build nsh-version default v0.8.0 + workflows.
- Docs/README/AGENTS naming 0.6.0 -> 0.8.0. Feat doc records findings.
Decisions: machine nsh is already 0.8.0, so no separate install needed. Defaults taken; recorded in item.
Checking: nsh check, scripts/test.sh, cargo build desktop/nsh, repo test (gofmt/vet/go test). Cannot check: macOS/Windows build, real Android device, iOS.

## factory · 2026-12-03 00:37
branch: factory/FT248-nsh-0.8-upgrade
round: 1

Built on nsh 0.8.0 (the machine's `nsh` is already 0.8.0; the item's separate `$HOME/.nsh-0.8.0` install was not needed).

Commits:
- c6c835a2 build(desktop): nsh 0.8.0 for the desktop app
- e963ec41 build(android): nsh 0.8.0's runtime, with only InputBox patched
- d8cfeb36 feat(console): Speech from the nshm nsh-extra (nsh 0.8.0)
- 9ff04512 fix(console): keep the composer's focus under nsh 0.8's presses
- 882aed94 docs: nsh 0.8.0 in the docs, CI's nsh install and the iOS build

What changed:
- Console (web/console-nsh): Speech moved to the `nsh-extra` nshm (`nsh add nsh-extra --features speech`, new `nsh.lock`); voice tests use the nshm's fake. `Share` and `SegmentedControl`/`Switch`/`DateTimePicker` needed nothing (the Console does not use them). nsh 0.8 ends a field's editing when a press lands outside it; the composer's frame and the chat's column row are `focusable={false}` so the Console's existing focus behaviour holds. PORTING.md gained an "nsh 0.8.0" section.
- Desktop: crates pinned `=0.8.0`; nsh-extra added and registered in main.rs; renamed Rust names, new struct fields and window/quit semantics applied; all six GPUI patches are still needed in 0.8.0 and were re-applied, the vendor copy and patches/ regenerated. build.rs removes CARGO_TARGET_DIR before `nsh build` (the nested Cargo otherwise waits on the outer build's lock).
- Android: the ScrollBox patch is dropped (0.8.0's own scroll view now stands aside when an inner one claims the drag) and ModalKeyboardRoom is dropped (0.8.0 no longer pads scroll views in dialog windows); the InputBox patch is re-applied to 0.8.0's file; android-host.sh accepts only 0.8.0; build-android.sh keeps the prebuilt runner.
- CI/docs: setup-desktop-build's nsh default is `v0.8.0`; build-ios.sh adds the iOS Rust target; READMEs, AGENTS.md, docs/app.md, corners.md and the older feat notes name 0.8.0. New feat doc `docs/feat/feat_20261202_nsh_0_8_upgrade.md`.

Decisions:
- nsh-extra is linked on iOS and the desktops only; on the web and Android it resolves to `lib/speechStandIn.ts` (both record through the host). Linking it there would build a per-app runtime for a recognizer neither uses.
- The machine's nsh is already 0.8.0, so no side-by-side install; noted in the item.
- Comments recording what nsh 0.6 did are left as written (they say what was checked on which version).

Installs (nothing the repo does not already pin):
- `nsh add nsh-extra --features speech` (new `web/console-nsh/nsh.lock`).
- Shared caches: `~/.cargo` registry/cache, Go build and module caches; nsh's one-time TypeScript download. Under TMPDIR (removed at the end): an nsh home leaving `~/.nsh` untouched, symlinks for the Linux desktop build's system libraries, an LLVM 20.1.8 download.

Test result:
- `gofmt -l .` clean; `go vet ./...` clean; `go test ./...` all pass.
- Console: `nsh check` passes. Full `scripts/test.sh`: 222 files, 1 failed — `tests/todo-calendar.test.tsx`, which also fails on `origin/master` with the host at Asia/Tokyo (a pre-existing failure that depends on the host's time zone, not this change; verified on base). Two Chrome files failed in the batch run and passed alone (nsh 0.8's shared bundle-cache race at a parallel start; test.sh re-runs each alone).
- Desktop: `cargo build` and `cargo test` pass on Linux (124 tests, 5 ignored).

Not checked: the Android native part (no JDK/SDK here; android-host.sh test not run, no APK built), iOS/macOS/Windows builds, CI installing v0.8.0, the desktop app in a real window (touchpad scroll, masks, pastes) and the focus behaviour outside the headless tests.

Written outside dir: `/tmp/nshrel` (a scratch dir the coder left; not named after the item) — noted for a later `factory clean`.

## factory · review · 2026-12-03 00:57
head: 882aed94c874…
verdict: pass
notes:
- [P3] web/console-nsh/tests/todo-calendar.test.tsx: fails on this host (JST: 6 of 10; TZ=UTC: 1), exactly as on origin/master under nsh 0.6.0 — pre-existing, not from this branch; the fixture's "headless resolves to UTC" comment is wrong. Fix separately.
- [P3] macOS/Windows link the real nsh-extra recognizer now; whether it needs a framework, entitlement or plist key was not checked.

## factory · 2026-12-03 07:05
Shipped: merged into `master` as e8606512f1cd2236b9c5577534e72e88c247bff7 (v0.3.163), pushed `master` and tag `v0.3.163` atomically.
Linked issues/PRs: none (no `source`, no Closes/Fixes). `ship` in factory.toml: default merge, tag, push (no clean), so `factory/FT248-nsh-0.8-upgrade` was left in place.
