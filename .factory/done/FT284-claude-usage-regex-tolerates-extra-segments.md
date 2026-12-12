---
branch: factory/FT284-claude-usage-regex-tolerates-extra-segments
round: 1
---
# Claude /usage parsing drops windows when the CLI adds progress segments

## lyric · 2026-12-12 07:50
claude -p /usage 现在输出三个窗口，但新版 morph 的 code agent usage 对 Claude 只显示一个 bucket。已定案是服务端解析问题，修复它。

## 证据（2026-12-12 复现，基于 origin/master ceed4085）
用真实 /usage 输出直接跑 `ParseClaudeUsage`，只返回 1 个 window（seven_day_fable 86%）：

```
Current session: 57% used · 1h 8m of 5h · resets Dec 12, 11:40am (Asia/Tokyo)
Current week (all models): 48% used · day 3 of 7 · resets Dec 16, 3pm (Asia/Tokyo)
Current week (Fable): 86% used · resets Dec 16, 3pm (Asia/Tokyo)
```

`internal/coderusage/claude_read.go` 的 `claudeUsageLine` 正则是：

```
^Current (session|week \(([^)]+)\)):\s*([0-9]+(?:\.[0-9]+)?)% used(?:\s*·\s*resets\s+(.+))?$
```

`% used` 之后只允许直接接可选的 `· resets ...$`。新版 Claude CLI 在 `% used` 和 `resets` 之间插入了额外段（session 行的 `· 1h 8m of 5h ·`，week 行的 `· day 3 of 7 ·`），于是 session 和 all-models 两行不匹配被丢弃，只剩没有额外段的 Fable 行。老版 CLI 没有这些段，所以老版本能显示三个 bucket。前端逐 window 渲染没有问题。

## 修复方向
正则在 `% used` 后容忍任意 ` · ... ` 段：匹配到 `% used` 加行尾剩余部分，再在剩余部分里找 `resets\s+(.+)$` 提取 reset 时间；或等价实现。无 resets 的行也要能匹配（当前 optional group 在 `$` 前失败即整行丢弃）。

## 验收
- 上面三行原文 → `ParseClaudeUsage` 返回 3 个 windows：five_hour、seven_day、seven_day_fable，used 分别 57/48/86，resets 分别解析正确（Asia/Tokyo → UTC）。
- 老格式（`% used · resets ...` 与 `% used` 无 resets）仍按现有测试通过。
- 复现测试进 testdata 或单测，防回归。

## factory · plan · 2026-12-12 08:55
**Behaviour**
- `claudeUsageLine` matches a line that starts `Current session:` / `Current week (<model>):` followed by `<n>% used` and then any number of ` · … ` segments, ending the line. After `% used` the remaining tail is kept as one capture.
- The reset time is found by searching that tail for `· resets <time>$` (rightmost match), not by requiring `resets` to follow `% used` directly.
- A line with `% used` and no `resets` at all still matches; the window gets no `ResetsAt`.
- The three real lines from the report parse to three windows: `five_hour` 57, `seven_day` 48, `seven_day_fable` 86, in that order (sort by kind), each with its reset parsed (Asia/Tokyo → UTC).
- Old-format lines (`…% used · resets Nov 14, 12:10am (Asia/Tokyo)` and `…% used` with nothing after) behave exactly as before.

**Scope**
- Change only `internal/coderusage/claude_read.go` (`claudeUsageLine` and the `ParseClaudeUsage` loop that reads the captures).
- Add tests to `internal/coderusage/coderusage_test.go` covering the new CLI format and a regression case for the old format. May add a `testdata` fixture; tests are table-driven per repo style.
- Left out: any frontend/rendering change (report says rendering is fine), any change to `claudeReset` (reset parsing is correct), any change to other backends.

**Decisions**
- Implement the "match `% used`, then find `resets …` in the tail" approach rather than enumerating known extra segment shapes, so an unknown future segment does not drop the line again. Default taken because the report asks for exactly this tolerance.
- Keep the tail capture non-greedy and anchor `resets` to the line end so a leading segment containing the word "resets" is not chosen over the real reset.
- If a line has `% used` but the tail is malformed, still emit the window without `ResetsAt` (matches current "optional group" intent) instead of dropping it.

**Checking**
- Go tests: new + existing cases in `TestParseClaudeUsage`, run via `go test ./internal/coderusage/`.
- The repo `test` command (`gofmt -l`, `go vet ./...`, `go test ./...`) must pass.
- By hand: feed the exact three report lines and confirm 3 windows with 57/48/86.

## factory · 2026-12-12 09:10
Built on `factory/FT284-claude-usage-regex-tolerates-extra-segments` (commit 2bc1fffd).
- **What changed**: `internal/coderusage/claude_read.go` — `claudeUsageLine` now matches `<n>% used` and keeps the whole tail as one capture; a second regex (`claudeUsageReset`) pulls the reset from the tail's rightmost `resets …$`, so any number of ` · ` progress segments are tolerated. A missing or unparseable reset still yields the window, with `ResetsAt` empty. `internal/coderusage/coderusage_test.go` adds the real three-line /usage sample, the old format, multiple `resets`, and missing/invalid reset cases.
- **Decisions**: tail-then-search for `resets` instead of enumerating segment shapes; `resets` anchored to the line end so a segment that itself says "resets" is not picked over the real one; malformed reset keeps the window.
- **Installs**: none the repo did not already pin.
- **Test result**: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes. (Full suite's `skillscmd` dir-permission assertion needs umask 0022; the run's shell umask is 0077.)
- **Not checked**: not exercised against a live Claude account; verification used the exact /usage output from the report.

## factory · review · 2026-12-12 09:25
head: 2bc1fffdd3380690f57ed326711e7cb78f251d1d
verdict: pass
notes:
- [P3] internal/coderusage/claude_read.go:67: `claudeUsageReset` searches the whole tail for `\bresets\s+(.+)$`, so a progress segment that itself says "resets" can supply the window's reset. `Current session: 57% used · extra usage resets Dec 16, 3pm (Asia/Tokyo)` parses to five_hour with ResetsAt 2026-12-16T06:00:00Z, though that segment is a description, not a limit's reset. Real Claude segments are counters ("1h 8m of 5h", "day 3 of 7") and carry no "resets", so this is a narrow edge, not a regression: the previous regex matched no such line at all. Anchoring the last segment (`·\s*resets\s+([^·]+)$`) would close it.

## factory · 2026-12-12 12:15
Shipped: merged into master as ff6925cf, tagged v0.3.182 and pushed. No linked issue or PR to close. The branch was kept.
