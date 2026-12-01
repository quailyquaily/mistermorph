---
branch: factory/FT228-mobile-sidebar-headtabs-left-alignment
round: 1
---
# Mobile right sidebar: headtabs left edge alignment with content text

## lyric · 2026-12-01 11:37

移动端 right sidebar 的 info 和 workspace headtabs，它的 left edge 应该跟下面文字的 left edge 对齐。现状是里面第一个 item 的图标跟下面文字对齐，这太靠左了。

## factory · plan · 2026-12-01 11:45

cc 分析基准：远端 master `d4039c1d`（v0.3.158），路径 `web/console-nsh/`。

### 当前状态

| 内容 | 文件 | 行号 | 值 |
|---|---|---|---|
| tabs 渲染 | `pages/chat/WorkspacePanel.tsx` | 399-435 | `WorkspacePanelTabs` → `HeadTabs` |
| 左边距 | `pages/chat/WorkspacePanel.tsx` | 383 | `PANEL_TABS_LEFT = { wide: 2, phone: 2 }` |
| 手机行 | `pages/chat/WorkspacePanel.tsx` | 418-419 | `pr-4`, `paddingLeft: left()` |
| 下方文字 | `pages/chat/WorkspacePanel.tsx` | 111, 207, 218, 240 | `px-4` = 16pt |
| 手机入口 | `pages/chat/ChatPage.tsx` | 856-858 | `WorkspaceSheet` + `phone` |

tab 圆是 44pt，图标 16pt → 图标在 2 + 14 = **16pt**，与文字对齐，但圆的左边在 **2pt**，显得太靠左。

### 改动方案

```ts
const PANEL_TABS_LEFT = { wide: 2, phone: 16 };
```

底部蓝色凹线由 `left()` 计算（411-414 行），会自动跟随。

**改动文件：**
- `pages/chat/WorkspacePanel.tsx:383` — 改常量
- `pages/chat/WorkspacePanel.tsx:382, 387, 393-394` — 更新注释

**不变：**
- 桌面用 `wide`，不受影响
- `HeadTabs` 组件不用改
- Contacts 和 Jobs 也不受影响

### 风险

- **低**：未选中的 tab 没有底色。选中第二个时，第一个只看到图标，视觉左缘在 30pt，会显得缩进。
- **低**：两个 tab 到 104pt 为止，宽度足够。

### 测试更新

- `chat-workspace-sheet.test.tsx:74, 86, 91` — `2` → `16`，图标位置改为 `30`
- 桌面用例（114, 122, 126）不变

## factory · 2026-12-01 13:18

Built on `factory/FT228-mobile-sidebar-headtabs-left-alignment` at `f2f3c810`.

**Changes:**
- `pages/chat/WorkspacePanel.tsx`: `PANEL_TABS_LEFT.phone` 2 → 16, comments updated to match. The 44pt tab circle's left edge now sits on the 16pt gutter.
- `tests/chat-workspace-sheet.test.tsx`: phone positions updated (circle at 16, icon at 30), added check that first circle's left edge is on the 16pt gutter.

**Decisions:** "Left edge" means the tab circle's edge, so the icon sits 14pt to its right. Also fixed an outdated comment: the circles are 44pt, not 38pt.

**Test results:**
- Go: gofmt, go vet, and go test ./... pass.
- Console: nsh check passes; all 12 chat-workspace-sheet tests pass.
- Full Console suite: `todo-calendar` fails 6 of 10 tests (same without this change — it expects UTC, this machine is on JST); `chat-attachments` passes on its own. No regressions from this change.

**Installs:** None.

**Not checked:** Not run on a physical Android or iOS device.

## factory · review · 2026-12-01 13:21
head: f2f3c8101211ea5d77363cd7a7e29de155eff86a
verdict: pass
notes:
- [P3] pages/chat/WorkspacePanel.tsx:383: `PANEL_TABS_LEFT.phone` is now 16pt, matching the `px-4` (16pt) gutter of the text below; verified by the updated tests.

## factory · 2026-12-01 15:01
Shipped in v0.3.159: merged into master as b7259138.
- Linked issues and PRs: none.
- Branch kept (no `clean` in ship).
- Merged base passed gofmt, go vet, go test ./... and nsh check. The Console suite fails only `todo-calendar.test.tsx` (6 of 10), which fails the same way on master before this ship.
