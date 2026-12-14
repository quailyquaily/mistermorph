# Desktop updater: use nsh's native updater (download, auto-install, restart)

## lyric · 2026-12-02 20:21
(Written by the agent from my words, after the 2026-12-02 read-only updater study of `mistermorph`
at `origin/master 02780e44`.)

My decision: on **desktop only**, the app should **download an update, install it and restart**, not
just check and point me at a link. The cleanest way to get that is nsh's own updater instead of the
hand-ported `desktop/nsh/src/update.rs`.

This is kept in `backlog/` until we take it, because the change is large and **it depends on an nsh
upgrade that must land first** (see below), not because the goal is unclear.

## What we have today (from the study)

- The Go backend `internal/updatecheck` checks, downloads and verifies; the Rust desktop shell
  `desktop/nsh/src/update.rs` is a **hand-ported copy** of it (its first line says so) and only
  checks / downloads / tells the user; there is no auto-install-and-restart path.
- `desktop/nsh/Cargo.toml` pins `nsh-base`, `nsh-engine`, `nsh-platform-gpui` at **`=0.6.0`** and
  **deliberately turns the `updater` feature off**: the comment says "`src/update.rs` is the app's
  own", and `tests/nsh_features.rs` guards it.
- On `0.6.x`, enabling nsh's native updater does **nothing** for us: it only serves apps produced by
  `nsh package`, and nsh's own source says an app like ours (a GPUI shell embedding nsh) "has no
  installation" (`nsh-updater/src/install.rs`). To get install-and-restart we must call the
  `nsh-updater` **library** from `update.rs`, i.e. the shell restarts through nsh's install path.

## Why the nsh upgrade comes first

0.6.0 is behind. The release line is 0.6.1 → 0.7.0/0.7.1 → 0.7.2 → **0.8.0 (2026-12-02)**, and 0.8 is
the last minor before the 0.9 API freeze. The upgrade is the real work, and it is **not** the updater:

- Rust deps are pinned `=0.6.0`; `nsh-platform-gpui` is **vendored with six patches**
  (`patches/nsh-*.patch`); each must be rebased on the new release.
- `android-host.sh` **refuses to build on any version but 0.6.0**, and the runtime patches
  (`ScrollBox/ScrollClaim/InputBox`, …) have to be re-ported.
- `Speech` moves to `nsh-extra`; focus / Escape semantics changed, and the Console leans on Escape
  layering (`web/console-nsh/PORTING.md`), so regression risk is real.
- `scripts/build-backend.sh` still names 0.4.0 (stale; fix while we are here).

So the shape is: **upgrade nsh first (0.8.x, or the 0.9 freeze), then switch the desktop updater to
`nsh-updater`.** Target whichever nsh version is current when we start, not 0.7.0 specifically.

## Scope when we take it

1. Upgrade `nsh-*` to the current release: re-vendor `nsh-platform-gpui`, rebase the patches, lift the
   0.6.0 pin in `android-host.sh`, re-port the runtime patches, and re-run the Console test path.
2. Rewire the desktop shell to auto-install-and-restart:
   - `desktop/nsh/src/update.rs` becomes a thin adapter over the `nsh-updater` library; turn the
     `updater` feature on (update `tests/nsh_features.rs`).
   - Move to nsh's signed manifest: `latest.json` + `.sig` (Ed25519), **watched by `nsh keygen` /
     `nsh certify`**; the private signing key goes into CI. Our current manifest / platform key names
     (`macos-arm64` vs nsh's `macos-aarch64`) must be reconciled.
   - Keep the Go backend as the **source of truth for the manifest format / version compare**, since
     `DownloadTarget` (choosing another platform's file for the machine running the Console) has no
     nsh equivalent and stays in `internal/updatecheck`.
3. Unify what can be unified: one manifest format, signature scheme and version-compare rule shared by
   Go and Rust. The two updaters cannot become one process (Go serves any client; Rust updates only
   the local app), so `update.rs` stays a glue layer, not a duplicate.

## Out of scope

- **Mobile.** Android and iOS get nothing new from nsh's updater: on those platforms it only checks
  and opens a link (`canInstall=false`) — exactly what we do now (APK link / TestFlight). iOS full
  packages still go through the store; OTA/store-policy questions are untouched here.
- The Go `internal/updatecheck` `DownloadTarget` logic (stays in Go).
- Any change to the Console / skills.

## Open question to settle before building

Linux packaging: a deb installs under `/opt` (not user-writable) and an AppImage may not be writable;
auto-install-and-restart may not be possible there and we would fall back to the link. Confirm per
package format during the build spike.

## Checks (when taken)

- Windows / macOS: an update downloads, installs and the app restarts on the new version; a bad or
  missing signature is refused.
- `desktop/nsh/tests/nsh_features.rs` reflects the `updater` feature being on.
- `nsh check` and `web/console-nsh/scripts/test.sh` still pass after the nsh upgrade.
- Follow `.factory/factory.toml` (`read = ["AGENTS.md"]`, `test`, `never`).

## lyric · 2026-12-05 22:29

Replaced. The nsh upgrade this waited for is done (0.8.0), and the study after it showed nsh's updater does not fit an app that embeds nsh: no networking, no restart, no AppImage or deb, and a second manifest format. We build our own install-and-restart instead: see the item `desktop-self-update-install-restart` in `new/`. This one stays here as the record; do not build it.

## factory · 2026-12-14 10:43
Moved from backlog to stop on the owner's word (already superseded by FT263 in done/). Parked: the factory ignores it until the owner moves it back.
