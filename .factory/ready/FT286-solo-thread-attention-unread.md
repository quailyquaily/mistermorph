---
source: pr #99
branch: factory/FT286-solo-thread-attention-unread
round: 1
---
# Keep Solo thread activity and unread markers in sync

## lyric · 2026-12-12 19:20
GitHub PR #99 (fix(desktop): keep Solo thread activity and unread markers in sync, +969/-62, by linhui0813-byte): macOS 上改用窗口可见性决定完成通知；Console 端按未读基线轮询 latest_done_at 标未读；从线程面板/卡片/chip 打开即清未读。放到 review/。

## factory · 2026-12-12 19:30
Item created from pr #99 at the owner's word. Branch factory/FT286-solo-thread-attention-unread created from the PR head (0bf31266) and pushed; placed in review/ without a build round. An informal cc review was run on 2026-12-12 before this item existed: no P0/P1, one P2 (desktop/nsh/src/attention.rs:62 — isVisible alone counts occluded/asleep-display windows as visible, so completion notifications are lost on macOS when the display sleeps) and one P3 (web/console-nsh/lib/core/topic-activity.js:108 — baselineAt uses the client clock against server latest_done_at, so clock skew causes false or missed unread marks). The scheduled review should verify these against the current head.

## factory · review · 2026-12-12 19:52
head: 0bf312664474b7dbdddb8e19666148566c878cbc
verdict: pass
notes:
- [P2] desktop/nsh/src/attention.rs:62: "shown" is now `isVisible && !isMiniaturized`; the old GPUI `Window::is_visible()` read `NSWindow.occlusionState`. `isVisible` is true for occluded windows and sleeping displays, so a completion notification is lost on macOS when the display sleeps, and the event is marked handled before the check (topic-task-notifications.js:95) so it is never retried. Read `native.occlusionState().contains(NSWindowOcclusionState::Visible)` live, with `!isMiniaturized()`.
- [P3] web/console-nsh/lib/core/topic-activity.js:108: `baselineAt` comes from the client clock but is compared with the server's `latest_done_at`; clock skew causes false or missed unread marks (reproduced for a Console on another machine). Take the baseline from server time, e.g. a `now` field in the `/topics/activity` answer or the response's `Date` header.
- [P3] web/console-nsh/pages/solo/SoloOverviewPages.tsx:45: opening a thread from the "See all" page only navigates, so it skips the new explicit-open clearing that the panel, pinned rows and chips use (chatController.ts:1542). Carry the explicit-open intent through this route too.
- [P3] web/console-nsh/lib/topicActivity.ts:116, pages/solo/soloWork.ts:51: a hidden desktop window now keeps polling (12 requests per minute each to /topics/activity, /topics and /todo/runs in a simulation with Solo hidden; base made none). Done on purpose to survive stale window events; the live reading could pause or slow it down when the window really is hidden.
- [P3] desktop/nsh/src/host.rs:392: `morph.visibility.get` is missing from the host contract table in desktop/nsh/README.md, and `features_match_the_contract` does not check `windowAttention`.
- Verified against head 0bf31266: both earlier findings (attention.rs:62 isVisible -> P2; topic-activity.js:108 clock skew -> P3) are still present; the clock skew was reproduced.
- Tests: `gofmt -l .` clean; `go vet ./...` pass; `go test ./...` 177 packages ok, 0 failed. `nsh check` exit 0; `web/console-nsh/scripts/test.sh` exit 0, 246 files, 0 failed. Extra `cargo test --locked` in desktop/nsh: 153 passed, 5 ignored.
- Not checked: the macOS and Windows native code was neither compiled nor run (only Linux targets installed); the Rust tests cover the mapping, not the native reads. Branch merges master (225d3f2c) without conflicts.
