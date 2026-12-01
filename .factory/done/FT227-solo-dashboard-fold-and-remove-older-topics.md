---
branch: factory/FT227-solo-dashboard-fold-and-remove-older-topics
round: 1
---
# Solo dashboard: default fold behavior, empty hint alignment, and remove Load older topics

## lyric · 2026-12-01 11:37

morph Solo dashboard UX 优化：

1. `other threads` 和 `working` 分区默认折叠；`wait for you` 分区有 item 时才展开。empty hint 文字需加 padding-left，跟 section title 对齐。
2. Solo mode 不需要 "Load older topics" 按钮。

## factory · plan · 2026-12-01 11:45

cc 分析基准：远端 master `d4039c1d`（v0.3.158），路径均在 `web/console-nsh/`。

### 需求 1：折叠行为

**当前状态：** `soloGroupsOpen`（`pages/chat/chatController.ts:819-824`）初始三组全开，Solo 会话或 agent 变化时重置全开。

**改动方案：**

1. controller 只存用户手动选择（`choice` map），开合由数据推导：
   - `waiting`：有 item 时开，无 item 时闭
   - `other` 和 `working`：默认闭，用户手动打开后保持
2. `onOpenChange` 只记录真正变化的那一组；scope 变化时清空 `choice`（替换 823 行）
3. 推导逻辑放在 `SoloDashboard` 组件内，`:93` 的 `useSoloWork` 也改用推导后的值

**改动文件：**
- `pages/chat/chatController.ts:819-824` — 展开状态初始化
- `pages/solo/SoloDashboard.tsx:135-142` — Accordion 受控开合
- `pages/solo/soloWork.ts:491` — `soloThreads("waiting")` 分组逻辑

**风险：**
- **FT218 冲突**：FT218 要求"默认全开、刷新不自动开合"。`waiting` 的自动开合推翻了这一要求。以本需求为准。
- `waiting` 自动展开会把下方内容推下去，可能误点。
- `waiting` 为空时折叠，它的提示文字只在手动展开后才可见。

### 需求 1：empty hint 对齐

**当前状态：** 提示文字 `px-3`（12pt），分区标题含箭头占 31pt（12 + 箭头 11 + 间距 8），文字对齐的是箭头，比标题偏左 19pt。

**改动方案：**
- 在 `Accordion` 导出 `ACCORDION_TITLE_INSET = 31`
- 给 `SoloGroupState` 加可选缩进，只在 `SoloDashboard.tsx:105` 传入
- 不要直接改 `NOTE` — 总览页（`SoloOverviewPages.tsx:76`）也用，那里没有箭头

**改动文件：**
- `components/shared/Accordion.tsx:80-88` — 导出标题缩进常量
- `pages/solo/SoloRows.tsx:225, 294-310` — empty hint 的 padding

Pinned 和 Jobs 标题**没有箭头**，已经在 12pt 对齐，不动。

### 需求 2：去掉 Load older topics 按钮

有三处使用同一文案：

| # | 位置 | 建议 |
|---|---|---|
| A | `SoloDashboard.tsx:67-69`（Pinned 区） | **删除** |
| B | `TopicSidebar.tsx:727`（Solo 宽屏线程列表） | **待你确认** |
| C | `SoloOverviewPages.tsx:180-182`（See all 页） | 保留 |

**改动方案（先只删 A）：**
- 移除三行和不再使用的 import
- `SoloOlderRow` 组件保留（C 还在用）
- `SoloOlderKind` 的 `"pinned"` 分支（`soloWork.ts:630, 637-641`）一并清掉
- 若 B 也要删：`<If when={c.topicsNextCursor() && !c.soloMode()}>`，不影响 Topics 模式

**风险：**
- **中**：首页一次读 100 个话题。删 A 后排在后面的置顶话题可能永远不显示，与 FT222 "较早的置顶话题必须能找到" 冲突。
- **中，与需求 1 叠加**：现在 `other` 展开时会自动往前翻页凑够 5 个线程（`SoloDashboard.tsx:93`），改为默认折叠后不再翻页，置顶更不全。
- **低**：删 A 后状态仍是 `partial`，会一直显示 `3+` 或 "None among the topics read so far."，却没有后续操作。

### 待确认

1. `waiting` 清空后是否自动折叠？cc 按"是"设计，用户手动点过的优先。
2. 需求 2 只删 A（Pinned 区），还是 A 和 B（Solo 宽屏侧栏）都删？
3. 未查看的已完成线程算 `waiting`（`lib/core/solo-overview.js:63-97`），也会触发展开。
4. 较早置顶话题找不到的问题：自动读完所有页，还是后端支持按 pinned 查询？

### 回归测试影响

- `chat-solo-dashboard.test.tsx`（89, 117, 275, 400, 430, 443…）
- `solo-overviews.test.tsx:51-53`
- `chat-solo-pinned.test.tsx:19, 151-190`

## factory · 2026-12-01 12:19
branch: factory/FT227-solo-dashboard-fold-and-remove-older-topics, commit 37f94e1e.
Round 1 built.

Decisions:
- Working and Other default to folded; Wait for you opens while it has a thread. The reader's choice per group is remembered and cleared on agent/conversation change.
- The Wait for you group can still be closed by hand while it has items (an explicit close wins).
- Pinned Load older row removed from dashboard only; the overview "See all" page keeps it for threads and jobs. The `"pinned"` member of `SoloOlderKind` and its branch in `loadOlderSolo` are gone.

Installs: none.

Tests: `go vet ./...` and `go test ./...` pass. `nsh check` passes. The Console suite (`scripts/test.sh`) has one pre-existing failure in `todo-calendar.test.tsx` (6 of 10 tests fail the same way without these changes — a timezone issue on this machine).

Not checked: the UI was not visually verified in the real Console, desktop, Android or iOS apps. Chrome screenshot of the test fixture shows the hint aligned with the title.


## factory · review · 2026-12-01 12:30
head: 37f94e1edfc2aba04f99fd50928f0a6838a28994
verdict: pass

## factory · 2026-12-01 15:01
Shipped in v0.3.159: merged into master as 7f02c35a.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check. The Console suite fails only `todo-calendar.test.tsx` (6 of 10), which fails the same way on master before this ship.
