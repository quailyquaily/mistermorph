---
source: pr #98
branch: factory/FT276-desktop-websocket-reply-streaming
round: 1
---
# Desktop: enable WebSocket reply streaming

## lyric · 2026-12-09 22:55
Copied from GitHub PR #98 (`fix(desktop): enable WebSocket reply streaming`, by linhui0813-byte).
Put straight into review: the branch is the PR's head as it stands (`30da0907`), with no build of ours
on top. Review it against what the PR says it does.

What the PR says it does: the desktop app's task stream uses the JavaScript `WebSocket` API. With
nsh 0.8.0, GPUI's `websocket` feature enables support in `nsh-core` but not the native transport
in `nsh-js`, and the desktop host supplies no transport of its own, so the Console falls back to
HTTP polling. The PR enables `nsh-engine/websocket` in `desktop/nsh/Cargo.toml` (with the lock's
lines) and adds `desktop/nsh/tests/websocket.rs`, a loopback test that two partial replies are
each mounted before the final one. No backend, Guard or config changes.

Checked by reading before this went in: the claim holds. `vendor/nsh-platform-gpui` passes
`websocket: None` and its `websocket` feature is `nsh-core/websocket` only; the lock had
`nsh-js` 0.6.0 with `tokio-tungstenite` before the nsh 0.8.0 upgrade (`c6c835a2`) and has none
since. The Android and iOS platforms enable `nsh-engine/websocket` themselves, so only the desktop
is affected.

Check in particular:

- The new test was run on the author's Mac only, and CI here runs only gofmt: build the desktop
  shell and run `cargo test --locked --manifest-path desktop/nsh/Cargo.toml --test websocket` on
  Linux.
- That the lock's changes are only what the feature pulls in, and no nsh or gpui-fast crate moves.
- That `desktop/nsh/tests/nsh_features.rs` and the README's notes on features still say what the
  manifest does.

## factory · review · 2026-12-09 23:06
head: 30da090764fb7cb92126bdfab5ebbd4a9a577a87
verdict: pass
notes:
- No findings. The required Go formatting, vet, and test gate passed. The Linux desktop suite built the shell and passed, including the locked WebSocket test and GPUI feature check (5 existing tests ignored). Linux used local pkg-config metadata for system libraries. The lockfile adds only dependency edges for the feature and test; no nsh or gpui-fast versions changed. The README feature notes remain accurate.
- The running desktop app with the real Console and Go backend was not tested end to end; macOS and Windows were not run in this review.

## factory · 2026-12-10 08:32
Merged into `master` at `846d7b3aa5f8b2bb74205f7700b2551b38a73834`; released in `v0.3.179`. Linked PR #98: already merged. Factory branch retained.
