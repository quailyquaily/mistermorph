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
