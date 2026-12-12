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
