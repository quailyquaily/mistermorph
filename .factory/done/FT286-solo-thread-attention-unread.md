---
source: pr #99
branch: factory/FT286-solo-thread-attention-unread
round: 2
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

## factory · review · 2026-12-13 02:55
head: afb0a65abdf06b0a9ccb8cdaac3d70a6843f2585
verdict: fix
fix:
- [P1] web/console-nsh/lib/core/topic-activity.js:108 (baseline set at :77 and :86): the unread baseline is the client's clock (`baselineAt ??= requestedAt`), and it is compared with the server's `latest_done_at`. Master never read the client clock here, so this is a regression on the branch. A client behind the server by δ marks every topic that finished within δ before the page opened as unread on load; confirmed with a page probe whose finish times were all in the server's past and the server clock 5 minutes ahead (head 1 unread, master 0). The branch also makes an existing test fail: `tests/chat-quiet-runs.test.tsx:275` ("a quiet run leaves its topic where it was…") builds its fixture times as today 07:00 local, so from 00:00 to 06:59 local that completion is in the future and the page-load check sees 1 unread where it expects 0. It failed on this head at 02:40 JST (twice, once alone), passed on `origin/master` at the same hour, and passed on this head from 07:05 local on. The reruns in `web/console-nsh/scripts/test.sh` do not rescue it, and no GitHub workflow runs that suite, so only local and factory runs see it. Take the baseline from server time: a `now` field in the `/topics/activity` answer, minus the request's elapsed time, keeps "a reply finishing while the first snapshot is in flight"; the newest `latest_done_at` of the first snapshot is the fallback and passes the skew probe, `chat-quiet-runs` and `chat-solo-dashboard`, but breaks `lib/core/topic-activity.test.mjs`'s in-flight case. Also give the fixture finish times that are always in the past and add a clock-skew case to `topic-activity.test.mjs`.
notes:
- [P2] desktop/nsh/src/attention.rs:62 (read at :121): macOS "shown" is `isVisible() && !isMiniaturized()`, where GPUI read `NSWindow.occlusionState`. A key window on a sleeping display or behind another window still counts as foreground, so the completion notification is suppressed and the unread mark is dropped while that thread is open. The event is stored as handled (topic-task-notifications.js:95) before the check (:96), so it is never retried. Read `occlusionState().contains(NSWindowOcclusionState::Visible)` live, with `!isMiniaturized()`, and add an occluded case to the tests. Not reproduced on real macOS; only the Linux unit tests ran.
- [P3] web/console-nsh/pages/solo/SoloOverviewPages.tsx:45: opening a thread from "See all" only navigates, so it skips the explicit-open clearing that the panel, pinned rows and chips use (chatController.ts:1616). It clears only when the live window reading says shown and focused.
- [P3] web/console-nsh/lib/topicActivity.ts:116 and pages/solo/soloWork.ts:51: a hidden desktop window keeps polling at the full rate (12 requests per minute each to /topics/activity, /topics and /todo/runs in a 60-second hidden window; web made none). Pause or slow it when the live reading says hidden.
- [P3] desktop/nsh/src/host.rs:401 and :828: `morph.visibility.get` and `windowAttention` are missing from the host contract table in desktop/nsh/README.md, and `features_match_the_contract` does not check `windowAttention`.
- Verified against head afb0a65a. The merge of master into the branch is sound: the `FEATURES` array keeps `windowAttention`, `voiceLevel` and `audioPlay`, the declared length 18 matches, and no change was lost.
- Tests on this head: `gofmt -l .` clean, `go vet ./...` pass, `go test ./...` 178 packages ok; `cargo test --locked` in desktop/nsh 161 passed, 6 ignored; `nsh check` exit 0; `node --test lib/core/topic-activity.test.mjs` 20/20; the Console suite `web/console-nsh/scripts/test.sh` exit 1 (254 files, `chat-quiet-runs` failed before 07:00 local; 11 others failed beside the rest and passed alone).
- Not checked: real macOS and Windows behaviour (the P2 depends on whether a window keeps key status when the display sleeps), the 6 ignored desktop tests, the Android build and tests, and how the app behaves when the server and client clocks really differ.
- master merged without conflicts; nothing was pushed by the review besides the merge commit afb0a65a.

## factory · plan · 2026-12-13 03:05

Fix round 2 for FT286.

Behaviour (what must hold after this round):
- The unread baseline (the moment the page starts watching) is taken from the runtime's clock, not the device's.
  - A device whose clock is behind the runtime by delta must not mark as unread the topics whose `latest_done_at` finished within delta before the page opened.
  - A device whose clock is ahead must not miss a completion that happens just after the page opens.
- "A reply finishing while the first snapshot is in flight is only unread if not viewed" keeps working: a done task whose `latest_done_at` is after the baseline but which was already shown/viewed is not unread.
- First load and newly discovered topics still never make old completions unread.
- No client-clock value (`Date.now()`, `now()`) is ever compared with a server timestamp (`latest_done_at`).

Scope:
- `web/console-nsh/lib/core/topic-activity.js`: take the baseline from server time.
- `internal/daemonruntime/server_routes_tasks.go`: add the server's `now` to the `/topics/activity` answer (a top-level field next to `topics`).
- `web/console-nsh/lib/topicActivity.ts`: pass the server `now` (and the request's elapsed time) into the tracker.
- Tests: a clock-skew case in `lib/core/topic-activity.test.mjs`; fixtures in `tests/chat-quiet-runs.test.tsx` given finish times always in the past.
- Out of scope: the P2 (macOS `occlusionState`) and the P3s.

Decisions:
- Baseline source: a `now` field (RFC3339, the runtime's clock at answer time) on `/topics/activity`. The tracker's baseline for the first accepted snapshot is that server `now` minus the request's elapsed time; the newest `latest_done_at` of the first snapshot is the fallback when the runtime sent no `now`.
- `Date.parse(item.latest_done_at)` stays the only timestamp compared; the client clock only measures elapsed time.

Checking:
- `node --test web/console-nsh/lib/core/topic-activity.test.mjs` (all cases plus the skew case).
- `web/console-nsh/scripts/test.sh` and `nsh check`.
- `gofmt -l .`, `go vet ./...`, `go test ./...` for the server change.


## factory · 2026-12-13 03:24

Built on `factory/FT286-solo-thread-attention-unread` (fix round 2). Two commits on top of `afb0a65a`:

- `7bd41c54` fix(solo): take the unread baseline from the runtime's clock
- `d8a0304a` test(console): the quiet runs' fixtures finish on a day gone by

What was built, against the review's fix list:

- [P1] `web/console-nsh/lib/core/topic-activity.js:108` (baseline at `:86`): the baseline is no longer the client clock. `GET /topics/activity` now also sends `now` (RFC3339Nano, UTC; `internal/daemonruntime/server_routes_tasks.go`). The tracker's first accepted snapshot uses that server `now` minus the request's elapsed time; the client clock is only measured for the elapsed time and is never compared with `latest_done_at`. Without a server `now` (older runtime) the newest `latest_done_at` of the first snapshot stands in. `web/console-nsh/lib/topicActivity.ts` passes `{ serverNow, elapsed }` through `apply`.
- `web/console-nsh/tests/chat-quiet-runs.test.tsx`: fixture finish times are now on a fixed past day, so the test cannot fail between 00:00 and 06:59 local. Assertions unchanged.
- Tests added: tracker cases with the server 5 and 90 minutes ahead and behind, and a no-`now` case (`lib/core/topic-activity.test.mjs`, now 22/22); a Console case with the clocks 5 minutes apart each way (`tests/chat-solo-dashboard.test.tsx`); a server check on the `now` field (`internal/daemonruntime/server_topic_activity_test.go`). `docs/console.md` documents the new field.

Decisions:
- `apply` takes an optional fourth argument, `{ serverNow, elapsed }`; existing call sites keep working.
- The elapsed time is read when the answer arrives, before the desktop window-focus check, so that wait is not counted.
- The in-flight test now passes the server's time; the intent it checks is unchanged.

Tests:
- `gofmt -l .` clean; `go vet ./...` pass; `node --test web/console-nsh/lib/core/topic-activity.test.mjs` 22/22; `nsh check` exit 0; `web/console-nsh/scripts/test.sh` 254 files, 0 failed; `go test ./...` — see below.
- `go test ./...` fails `cmd/mistermorph/skillscmd` `TestRemoteSkillInstallMovesTheFetchedFilesIn` (folder mode -rwx------, want 0755) under this machine's `umask 077`. The same failure happens on clean `origin/master` with the same umask, and passes on both with `umask 022`: it is an environment artifact, not this branch. Not fixed here.
- The new clock tests fail against the old tracker; the in-flight tests fail if the elapsed time is dropped.

Installs: none on the system.

Not checked: real macOS and Windows native behaviour (the P2 in the review notes is untouched); no real-server skew probe (only the stubbed Console test); Android and desktop builds not run by hand.

Still open from the review (not in this round's scope, left in the notes): the P2 at `desktop/nsh/src/attention.rs` (macOS `occlusionState`), and the P3s (See-all explicit open, hidden-window polling rate, host-contract doc).

Pushed: `afb0a65a..7bd41c54` on `factory/FT286-solo-thread-attention-unread`.

## factory · review · 2026-12-13 03:41
head: 7bd41c546b9e4ed1f0b7c3af73a8737b18ac1b19
verdict: pass
notes:
- [P2] desktop/nsh/src/attention.rs:62 (read at :119): macOS "shown" is `isVisible() && !isMiniaturized()`, where GPUI read `NSWindow.occlusionState`. A key window on a sleeping display or behind another window still counts as foreground, so the completion notification is suppressed and the unread mark is dropped while that thread is open; the event is stored as handled (topic-task-notifications.js) before the check, so it is never retried. Read `occlusionState().contains(NSWindowOcclusionState::Visible)` live, with `!isMiniaturized()`, and add an occluded case to the tests. Not reproduced on real macOS; only the Linux unit tests ran.
- [P3] web/console-nsh/pages/solo/SoloOverviewPages.tsx:45: opening a thread from the "See all" page only navigates, so it skips the explicit-open clearing that the panel, pinned rows and chips use. With the window reading false, the unread mark stayed after "See all" while it cleared from the panel.
- [P3] web/console-nsh/lib/topicActivity.ts:116 and pages/solo/soloWork.ts:51: a hidden desktop window keeps polling at the full rate (12 requests per minute each to /topics/activity, /topics and /todo/runs, measured); slow or pause it when the live reading says hidden. docs/console.md:520 still says it polls only "while visible".
- [P3] desktop/nsh/src/host.rs:401 and :828: `morph.visibility.get` and `windowAttention` are missing from the host contract table in desktop/nsh/README.md, and `features_match_the_contract` does not check `windowAttention`.
- The round-1 P1 (client-clock baseline vs server `latest_done_at`) is fixed at this head: the device clock only measures the request's elapsed time; the baseline is the server `now` minus that time, with the newest `latest_done_at` of the first snapshot as fallback when no `now` is sent. Verified against the real Go `/topics/activity` route with the device clock at 0, ±5 and ±90 minutes: only the reply that finished during the first request, and later ones, were unread; the pre-fix tracker marked a 2-minute-old reply unread when behind and missed new replies when ahead.
- The `chat-quiet-runs` fixture time-of-day failure is gone: at 03:40 local the old fixture with the old code failed, and either half of the fix alone makes it pass; the file passed in eight time zones (00:11, 03:41, 06:41, 23:41 local among them).
- New tests are meaningful: the tracker cases fail on the pre-fix tracker (3 of 22) and when the elapsed time, the server time or the fallback is removed; the Console skew case fails pre-fix with the server ahead and behind; the Go `now` check fails on the pre-fix route. Note: `topic-activity.test.mjs` is not part of `web/console-nsh/scripts/test.sh`; the shared test stubs send no `now`, so the one Console skew test is the only one covering the main server-`now` path.
- Tests at head 7bd41c54: `test` (`gofmt -l .` + `go vet ./...` + `go test ./...`) exit 0 under umask 022, 178 packages ok; under this machine's default umask 077 `cmd/mistermorph/skillscmd TestRemoteSkillInstallMovesTheFetchedFilesIn` fails (folder mode), the same on clean origin/master, so not this branch. `nsh check` exit 0; `web/console-nsh/scripts/test.sh` 254 files, 0 failed (eight files failed in the parallel pass while probes ran, passed on rerun); `cargo test --locked` in desktop/nsh 161 passed, 6 ignored.
- Not checked: real macOS and Windows native behaviour (the P2 rests on whether a window keeps key status when the display sleeps), the Android build and tests, the 6 ignored desktop tests, and the whole app against a real server whose clock differs. master merged without conflicts.

## factory · 2026-12-13 10:05
Shipped in a scheduled ship run: merged into `master` at `45bdef3e` (merge commit `45bdef3e038b818355e03b3adf55f403a13d9e81`), tagged `v0.3.185`. Source PR #99 was already merged, nothing to close. Moved to `done/`.
