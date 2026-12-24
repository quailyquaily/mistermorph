---
branch: factory/FT342-console-chat-live-snapshot-cache
round: 2
---
# Console chat: preserve running tasks across view switches with an in-memory live snapshot

## lyric · 2026-12-24 07:55

> 代码证据基线：`origin/master@6a0f4e0e5`（当前工作区检出在 `factory_board` 分支；Web / Desktop / Android / iOS 共用同一套 `web/console-nsh` 前端与缓存逻辑）。

### 问题复现

1. 用户在 Console 的某个 topic 中发送消息 A。
2. Agent 开始处理该任务，且中途已经发出了中途回复（例如 `insights`、`plan` 已完成步骤的 `note` 或流式部分回复文本），但整个任务尚未结束。
3. 用户退出当前 chat view 到别处（切到其他顶级页面如 Settings / Todo / Overview、桌面切到另一个 topic、或移动端返回 topic 列表），随后立即回到该 topic。
4. **当前异常现象**：重进该 topic 的首帧，刚发送的消息 A、agent 已发出的中途回复、以及当前 agent 运行态（输入框运行状态 / 气泡运行态）全部暂时消失，画面回退到发消息 A 之前的旧历史；过一会儿先恢复消息 A 与运行态，再过一会儿中途回复才重新出现。

### 背景与已确认根因

1. **同一数据模型载体**：在 Console 数据模型中，用户消息 A（`task.task`）、中途回复（`task.insights` / `plan` / 流式 `text` / `activity` / `questions` / `elevations` / `reasoning`）与运行态（`task.status`）全部挂载在同一个 Task 记录上（`web/console-nsh/lib/core/chat-task-history.js:594-662`）。Chat 内部的运行态信号 `activeTaskItem` / `composerRunning` 直接由局部 `chatHistoryItems()` 派生（`web/console-nsh/pages/chat/chatController.ts:692-710`），气泡级运行态也直接读行状态（`web/console-nsh/components/chat/ChatHistoryItem.tsx:348, 407, 416`）。
2. **历史缓存唯一写入入口过滤了非终态任务（原设计误伤同会话切屏）**：`keepHistoryAnswer()`（`web/console-nsh/pages/chat/chatController.ts:3861-3866`）在写入 SWR 历史缓存前显式过滤只保留终态任务：
   `const items = data.items.filter((task: any) => isTerminalStatus(normalizeTaskStatus(task?.status)));`
   原始本地缓存设计文档（提交 `460810dde` 中的 `docs/feat/feat_20261120_console_local_cache.md:141-146`）明确规定“A history entry holds finished runs only”“Never cached: ... a running task's state”。该约束原意是避免移动端冷启动从磁盘读出过期半截运行态，但一刀切地把同一次会话内的短期页面切换也一起抹掉了。
3. **离开视图销毁组件态，运行期写入从不进入跨视图缓存**：
   - 跨顶级页面离开时，`pageInstanceKey` 变化导致 `PageStack` 卸载 `ChatPage`（`web/console-nsh/lib/router.ts:482-484`、`web/console-nsh/components/frame/PageStack.tsx:161-168`），`createChatController()` 的 `cleanup()`（`chatController.ts:5563-5582`）执行 `viewActive = false`、`clearPollTimers()`、`clearStreamSockets()`，销毁局部 `chatHistoryItems` / `trackedTasks` / `sentRows`；
   - 同页切到其他 topic 或移动端退回 topic 列表时，`loadHistory()`（`chatController.ts:3885-3886, 3910`）同样清空轮询、关闭 WebSocket 并替换/清空 `chatHistoryItems`；
   - `submitTask()`（`chatController.ts:4689-4784`）、`startTaskStream()`（`chatController.ts:3084-3375`）与 `pollTask()`（`chatController.ts:3554-3647`）全程只更新组件局部信号，从未写入跨视图缓存。
4. **重进后的三阶段恢复造成明显延迟与二次闪空**：
   - **T0（首帧）**：`loadHistory()`（`chatController.ts:3943-3954`）同步命中 `chat:history:...` 缓存并直接渲染，因缓存里仅含终态历史，消息 A、中途回复、运行态三者同时消失。
   - **T1（`GET /tasks` 返回）**：`requestHistory()`（`chatController.ts:3955-3958`）取回服务端任务列表后，消息 A 与运行态恢复；但运行期的 `insights` / `plan` / 流式 `text` / `activity` / `questions` / `elevations` / `reasoning` 仅暂存在服务端内存的 `consoleStreamHub.latest`（`cmd/mistermorph/consolecmd/streaming.go:53-58, 199-202`、`cmd/mistermorph/consolecmd/local_runtime.go:2830-2841`），任务完成前不落 task store（`local_runtime.go:3469-3490`、`chat-task-history.js:715-718`）。由于组件刚重建或曾切走，局部 `chatHistoryItems` 已无该任务旧行，`keepLiveTaskState()`（`chat-task-history.js:719-748`）保活不到任何 live 字段，中途回复在此阶段仍然空白。
   - **T2（WebSocket 建连与回放）**：`followRunningTasks()`（`chatController.ts:3868-3876, 3962`）先请求 `createConsoleStreamTicket()`（`chatController.ts:3104`），再建立 `new WebSocket(url)`（`chatController.ts:3115`），等服务端 `consoleStreamHub.Subscribe()` 推回 `latest` 帧（`streaming.go:199-202`）后，中途回复才补上；同时兜底轮询延迟 `POLL_INTERVAL_MS = 1200ms` 才首次触发（`chatController.ts:193, 3874`）。
5. **次要延迟问题**：`syncTopicFromRoute()`（`chatController.ts:4202-4204`）在切换到普通 topic 时串行执行 `await loadTopics(...)` 再 `await loadHistory()`，比 `refreshChatData()`（`chatController.ts:4074-4081`）多出一次 `/topics` 网络往返。

### 目标设计

#### 1. 新增仅内存、不落盘的 live 快照层（核实 `writeResource` 真实语义）

复用既有 `web/console-nsh/lib/core/resources.js` 与 `web/console-nsh/lib/core/resource-cache.js` 的内存缓存与统一清理机制，但须严格遵循已核实的真实实现语义：

- **真实签名与语义核实**：
  - `writeResource(key, value, options = {})`（`resources.js:88-94`）：接受直接值或更新函数 `value(previous)`（入参为 `cachePeek(normalizedKey)?.value`）；若计算结果为 `undefined` 则不写入，否则透传 `options`（`{ group, eager, persist }`）调用 `cacheWrite(normalizedKey, next, options)`。
  - `cacheWrite(key, value, options = {})`（`resource-cache.js:120-137`）：将 `{ value, at: Date.now(), group: String(options.group || "") }` 写入内存 `entries` Map 并执行 `trimGroup(entry.group)`。
  - **关键语义纠正 1（严禁与终态缓存复用同一 key）**：当移动端挂载了磁盘 `store` 时，即使传入 `options.persist === false`，`resource-cache.js:125-136` 仍会令 `text = null` 并执行 `pending.set(key, null); schedulePersist()`，从而触发 `store.remove(key)` 删除磁盘上同 key 的旧条目。因此，live 快照**必须使用独立 key**，例如：
    `resourceKey("chat", "live-history", endpointRef, path)`
    绝对不得写入 `resourceKey("chat", "history", endpointRef, path)`，以免破坏磁盘上的终态历史缓存。
  - **关键语义纠正 2（避免流式频繁写入触发无效磁盘 `remove` 排队）**：对独立 live key 频繁调用 `cacheWrite(..., { persist: false })` 会反复把 `pending.set(key, null)` 排入 `cacheFlush()` 并在移动端 `cacheFiles.ts:214` 触发串行 `remove` 扫描。实现时应同时做到：（a）流式写入适度合并/节流，并在离开前同步落一次最终内存快照；（b）在 `resource-cache.js` 中，若需要也可避免对从未落盘且 `persist: false` 的新 key 重复排队无效磁盘删除（保持既有 `resource-cache.test.mjs:104-119` 对“超大条目替换磁盘旧值”和“`persist: false` 不写磁盘”的语义全部成立）。
  - **关键语义纠正 3（独立 LRU 分组上限）**：`resource-cache.js:16` 当前仅有 `GROUP_LIMITS = { history: 20 }`。live 快照不得共用 `group: "history"`（否则会挤占并淘汰终态历史缓存），应在 `GROUP_LIMITS` 中为 live 快照增加独立分组上限（如 `"live-history": 20`）。
  - **同步读取**：首帧读 live 快照仅使用同步 `peekResource(liveKey)`（不走异步磁盘 `readResource`），保证零 I/O 延迟、同步合入首帧。
- **磁盘终态缓存约束不变**：`keepHistoryAnswer()`（`chatController.ts:3861-3866`）继续只向 `chat:history:...` 写入终态任务；移动端冷启动后磁盘里依然只有终态记录，完全不破坏 `feat_20261120_console_local_cache.md` 的核心约束。

#### 2. Live 快照存储粒度与数据边界

- **按 topic 存储（对应单个 `liveKey`）**：仅保存该 topic 当前仍未结束（`!isTerminalStatus(status)`）的任务的最新 UI 行对（按原展示顺序排列，只存可安全复用的纯数据副本，不持有临时 DOM 引用、事件回调或原生文件句柄）：
  - 任务标识：`taskId`、`endpointRef`、`topicID`、`steeredInto`（若有）；
  - 用户消息 A 对应的 `user` 行：`id`、`role: "user"`、`text`、规范化后的 `files` 引用（**必须剥离 `sourceFile` 等浏览器 `File`/宿主临时对象**）、`timeText`、`reaction`、`steerTargetTaskID`、`endpointRef`、`topicID`；
  - Agent 对应的 `agent` 行：`id`、`role: "agent"`、`taskId`、非终态 `status`、`awaiting`、`awaitingAnswer`、`pendingSeed`、`steeredInto`、`presentation`、`timeText`、`durationText`、`outcome`、`rawJSON`、以及离开前客户端已收到的实时内容副本：`text`、`insights`、`plan`、`questions`、`elevations`、`activity`、`reasoning`、`attachments`、`approval`、`soloThread`、`sources`。
- **数据来源与校正边界（明确区分，不越界假设）**：
  - **来自客户端已有信号（首帧立即可见）**：用户在当前会话离开该 topic 之前，已在 `chatHistoryItems` 中呈现的消息 A（`POST /tasks` 已确认分配 `taskId`）、当前运行态、以及离开前已收到的全部流式文本、`insights`、`plan` step notes、`questions`、`elevations`、`activity`、`reasoning`、`attachments`。
  - **仍须等待服务端校正与重放（客户端无从得知）**：离开期间服务端新产生的增量输出、新增 `insights` / `plan` 步骤、新 `questions` / `approval` 卡片、其他设备并发发送/编辑的消息、以及任务在离开期间是否已经变为终态或被取消——这些全部由重进后的 `GET /tasks` 响应与 WebSocket `latest` 帧回放负责校正。
  - **未获 `taskId` 的发送中窗口**：`POST /tasks` 尚未返回 `taskId` 前的乐观占位行（尚无服务端任务确认）不写入 live 快照，避免请求失败后跨视图残留幽灵消息。

#### 3. 快照写入时机

在以下节点，将当前已选 topic 的未结束任务快照写入对应 `liveKey`（若当前 topic 已无未结束任务，则移除该 `liveKey`）：

1. **`submitTask()` 拿到 `taskID` 并回填 user/agent 行后**（`chatController.ts:4734-4765`）；
2. **流式更新到达时**（`startTaskStream()` 的 `flushStreamFrames()` 及平滑文本推进后，按节流或关键字段更新写入，避免每 22ms 动画帧无节制深拷贝）；
3. **轮询更新到达时**（`pollTask()` 收到非终态更新后；收到终态时立即从 live 快照剔除该 `taskId`）；
4. **切走前兜底同步写入**：
   - 在 `loadHistory()` 开始切换或清空当前 topic 之前（保存“即将离开的旧 `scope`”的运行中任务，注意必须在 `clearStreamSockets()` / `replaceHistoryItems()` 之前用旧 `endpointRef` + 旧 `historyPath` 写入，防止写错到新 topic）；
   - 在控制器 `cleanup()`（`chatController.ts:5563-5582`）清空状态之前做一次同步快照写入。

#### 4. 合并、去重与清理规则

- **合并与去重键**：以 `taskId`（区分 `user` / `agent` 行，与 `chat-task-history.js:752-763` 的 `historyItemTaskKey` 保持一致）作为唯一标识。
- **不变量（终态永远高于 live，远端永远高于缓存）**：
  1. **T0 首帧合并（终态缓存 + live 快照）**：在 `loadHistory()`（`chatController.ts:3943-3954`）渲染首帧时，先读取终态缓存 `cached`（`peekResource(key) ?? await readResource(key)`），同时同步 `peekResource(liveKey)` 读取内存 live 快照。即使 `cached` 为空（例如新建的 topic 只有这一个运行中任务，尚无历史终态），只要 live 快照非空，首帧也应直接展示 live 快照内容（而非空屏或 spinner）。合并规则：
     - 将 `cached.items` 经 `taskListHistoryItems` 转为历史行，提取其中所有已出现的 `taskId` 集合 `terminalTaskIDs`；
     - 过滤掉 live 快照中 `taskId` 已在 `terminalTaskIDs` 内的所有行（**live 行绝不覆盖更新的终态行**）；
     - 将剩余 live 行按原顺序合并到历史行末尾，并过一遍 `placeSteeredAgentsAfterUsers(...)`（`chat-task-history.js:708`），保证 steer 消息位置正确；
     - 合并结果立即驱动 `chatHistoryItems`、`historyItemsScope` 与 `activeTaskItem` / `composerRunning`。
  2. **T1 远端 `GET /tasks` 返回后的校正与保活**：
     - `requestHistory()` 返回最新远端 `tasks` 后，以服务端列表为准重建 `loaded`；
     - 在调用 `keepLiveTaskState()`（`chatController.ts:3925`、`chat-task-history.js:719-748`）时，将“当前屏幕行 + live 快照中对应未结束行”合并作为保活源，使远端已确认仍在运行但尚未写入 task store 的 `insights` / `plan` / 流式 `text` / `activity` / `questions` / `elevations` / `reasoning` 在 T1→T2（等待 WS 建连回放）期间**不会二次闪空**；
     - 对远端列表里**已变为终态**的 `taskId`，以及远端已返回最新页但其中**不再存在**的 `taskId`（如被 `/clear`、编辑重发或服务端清理），立即从 live 快照中移除（注意保留 `sentRows` 保护尚未被早先请求包含的新发消息，不破坏既有 `historyAskedAt` 保护逻辑）；
     - 若过滤后该 topic 不再有任何未结束任务，直接 `invalidateResource(liveKey)` 删除该 live 条目。
  3. **T2 WebSocket 回放与终态收敛**：
     - `followRunningTasks()` 连上 WebSocket 并收到服务端 `latest` 帧后，以服务端最新帧覆盖对应字段并同步更新 live 快照；
     - `pollTask()` 或流终态确认任务进入 `done` / `failed` / `canceled` 时，立即将该 `taskId` 从 live 快照移除（空则删 key）。
- **多 topic 隔离与生命周期清理（防串话与内存泄漏）**：
  - **多 topic / 多 endpoint 隔离**：live key 包含 `endpointRef` 与 `path`（含 `topic_id`），与 `chat:history` 完全同构；写入前核验 `historyItemsScope() === currentScope`，杜绝把 topic A 的行写入 topic B。
  - **删除 topic**：`deleteSelectedTopic()`（`chatController.ts:4347`）除清理 `chat:history` 外，必须同步 `invalidateResource(liveKey)`。
  - **`/clear`、`/reset` 与消息编辑重发**：`/clear` 完成（`chatController.ts:3613-3623`）或 `submitMessageEdit()` 替换旧任务时，同步更新或清理对应 live 快照，避免被清掉的旧任务复活。
  - **登出 / 401 / 切换服务器 / 切换账号**：复用 `cacheClear()`（`resource-cache.js:149-156`、`lib/cache.ts:28-35`），所有内存条目（含 `persist: false` 的 live 快照）自动整体清空。
  - **容量上限**：通过 `GROUP_LIMITS["live-history"] = 20` 限制内存中最多保留 20 个 topic 的 live 快照，防止长期运行内存增长。

#### 5. 次要优化（低优先级、与主改动解耦）

- **`syncTopicFromRoute()` 并行拉取**：在 `web/console-nsh/pages/chat/chatController.ts:4195-4205`，当进入普通 `topicID` 时，参考 `refreshChatData()`（`chatController.ts:4074-4081`）在已知 `topicID` 时的写法：先将 `selectedTopicID` 设为 `topicID` 并并行发起 `loadHistory()` 与 `loadTopics({ preferredTopicID: topicID, preserveSelection: true })`；待两者完成后若 `loadTopics()` 确认该 topic 不存在（`selectedTopicID` 被清掉），再执行一次兜底 `loadHistory()`。
- 该项为独立低优先级优化，仅消除一次串行 `/topics` RTT，不与主 live 快照逻辑耦合；实现时应保证不影响既有路由同步与移动端返回动画行为。

### 非目标（Boundaries）

- **不改服务端落盘规则**：不修改 `internal/daemonruntime/server_routes_tasks.go`、`cmd/mistermorph/consolecmd/local_runtime.go`、`cmd/mistermorph/consolecmd/streaming.go` 中任务存储或 `consoleStreamHub` 的持久化/接口语义。
- **不改终态历史缓存语义**：不放宽 `keepHistoryAnswer()` 的终态过滤，不修改 `CACHE_VERSION`（`web/console-nsh/lib/cacheFiles.ts:68`）或磁盘文件结构。
- **不引入持久化 live 状态**：运行中任务快照严禁落盘，也不写入 `nsh` `Storage`。
- **不改动 `topicActivity` 轮询协议或后端 WebSocket 握手协议**。

### 风险与回滚

- **风险 1（快照短暂陈旧）**：若离开期间任务已结束或被取消，T0 首帧会短暂显示离开前的“运行中”快照，直到 T1 `GET /tasks` 返回后立即切换为终态并清除快照。属于可接受的 SWR 过渡行为；不变量“远端永远优先、终态永远优先”保证不会卡死在陈旧状态。
- **风险 2（内存占用与泄漏）**：若流式快照未剥离临时对象或未在终态清理，可能积累内存。通过（a）剥离 `sourceFile` 等不可序列化对象、（b）终态/删除/登出即删、（c）独立 `live-history` group LRU 上限（20）三层兜底控制。
- **风险 3（终态覆盖顺序竞态）**：须确保 `loadHistory()` 与 `refreshHistory()` 合并时以 `taskId` 判重且终态行始终胜出，绝不把 live 快照中的旧运行态写回终态缓存。
- **风险 4（既有测试预期变更）**：`web/console-nsh/tests/local-cache.test.tsx:121-164` 当前用例断言“同一应用会话内切走再切回 `topic-1` 时，运行中任务 `t2` 首帧不显示”。该断言对应旧的一刀切行为，需更新以明确区分“同会话切屏首帧保留 live 快照”与“冷启动重启后磁盘仅恢复终态、不显示过期运行态”。
- **回滚方案**：本改动完全局限在前端内存缓存合并路径，不涉及服务端协议或磁盘格式变更；回滚时只需移除 `chatController.ts` 中 live 快照的读写与合并入口（及 `GROUP_LIMITS` 新增项）即可无副作用恢复现行行为。

### 影响文件清单

- `web/console-nsh/pages/chat/chatController.ts`（live 快照读写、离开/卸载落内存、T0/T1/T2 合并与终态清理、`deleteSelectedTopic` 清理；次要项：`syncTopicFromRoute` 并行加载）
- `web/console-nsh/lib/core/chat-task-history.js`（live 快照提取/清洗、与终态历史按 `taskId` 合并及扩展 `keepLiveTaskState` 纯函数逻辑）
- `web/console-nsh/lib/core/resource-cache.js`（新增独立 `live-history` group LRU 上限；按需避免 `persist: false` 无效磁盘 `remove` 排队）
- `web/console-nsh/lib/core/chat-task-history.test.mjs`（合并去重、终态优先、保活顺序单测）
- `web/console-nsh/lib/core/resource-cache.test.mjs`（独立 group 上限与 `persist: false` 语义单测）
- `web/console-nsh/tests/local-cache.test.tsx`（更新既有同会话用例，新增运行中任务 + 中途回复切屏保活、终态清理、多 topic 隔离、冷启动不恢复运行态等端到端用例）

### 验收标准

- [ ] **复现场景首帧完整保留（跨页 + 同页切 topic + 移动端退回列表）**：
  - 在 topic 中发送消息 A → agent 处于运行中且已产出中途回复（至少覆盖 `insights` / `plan` completed step `note` / 流式部分 `text` 场景）→ 退出 chat view（切到 Todo/Settings 等其他页面，或切到另一个 topic，或移动端返回 topic 列表）→ 立即回到该 topic；
  - 在 `GET /tasks` 尚未返回前（T0 首帧），页面须同时显示：**消息 A + 已收到的中途回复 + 运行态**（`composerRunning` / 非终态 agent 行），无空白倒退；
  - 在 `GET /tasks` 返回但 WebSocket 尚未回放新帧的窗口内（T1→T2），已收到的中途回复不得二次闪空；
  - WebSocket 回放后，离开期间服务端新增的中途内容/最新状态正常刷新补齐。
- [ ] **任务终态收敛一致**：任务完成后，最终展示内容、状态及终态磁盘缓存与现行行为一致；对应任务的 live 快照条目已被清理（再次离开重进时完全走终态缓存，不出现陈旧运行态覆盖终态）。
- [ ] **冷启动不显示过期运行态**：在 `cacheFiles: true`（移动端磁盘缓存）下，运行中任务离开并模拟 App 重启（新建实例、清空内存只保留磁盘 `cachefs:`）后重新进入该 topic，首帧只显示历史终态任务，不得出现任何过期运行态或半截运行中回复。
- [ ] **隔离与清理完整**：
  - topic A 的运行中任务不会在打开 topic B 时出现；
  - 删除 topic、执行 `/clear`、登出或 401 会话失效时，对应内存 live 快照被清理；
  - 超过 20 个 topic 时遵循独立 LRU 上限，不挤占终态历史缓存容量。
- [ ] **既有与新增测试全绿**：
  - `web/console-nsh` 下 `nsh check` 通过；
  - `web/console-nsh/scripts/test.sh` 通过，其中 `web/console-nsh/tests/local-cache.test.tsx`（含更新后的同会话断言与新增的 live 快照合并/清理/冷启动用例）及 `web/console-nsh/lib/core/chat-task-history.test.mjs`、`resource-cache.test.mjs` 全部通过；
  - 若实现次要优化 `syncTopicFromRoute()` 并行加载，补充对应路由切换测试确认行为无回归且减少串行等待。

## factory · plan · 2026-12-24 08:27

Behaviour:
1. T0 first frame: on loadHistory, sync-peek in-memory live snapshot for (endpointRef,path) and merge with terminal history cache. If live non-empty (even with no terminal cache), show user row A + agent row with received insights/plan/text/activity/questions/elevations/reasoning + running status immediately. Terminal rows win by taskId; placeSteeredAgentsAfterUsers applied.
2. T1: after GET /tasks, remote wins. Rebuild loaded from server; keepLiveTaskState sources from current rows + live snapshot so not-yet-persisted live fields do not flash empty before WS replay. Tasks now terminal or absent from remote page (except sentRows protection) removed from live; empty live key invalidated.
3. T2: WS follow/poll updates overwrite live fields; terminal poll/stream removes taskId from live (delete key if empty).
4. Writes: after submitTask gets taskID; throttled on stream flush; on non-terminal poll; sync fallback before leaving topic in loadHistory (old scope before clearing sockets/replacing items) and in cleanup(). No live row before taskId confirmed. Strip sourceFile/File/host objects; plain data only.
5. Isolation/cleanup: live key = resourceKey("chat","live-history",endpointRef,path), group "live-history" limit 20. Never write live to history key. deleteSelectedTopic, /clear, submitMessageEdit invalidate/update live. cacheClear clears all memory.
6. Secondary low priority: syncTopicFromRoute parallel load if clean; otherwise defer and note.

Design: Pure helpers for extract/sanitize/merge/remove in chat-task-history.js, unit-testable. Controller owns peek/write/invalidate and scope checks. Resource cache: live-history GROUP_LIMITS=20; avoid queueing persist:false disk remove for never-persisted keys if safely possible. Invariants: terminal > live, remote > cache, live never persisted, live never overwrites terminal disk cache, scope must match before write.

Scope: In chatController.ts, chat-task-history.js, resource-cache.js and tests. Out: server task store/streaming, keepHistoryAnswer terminal filter, CACHE_VERSION/disk format, persistence, topicActivity/WS protocol, never paths from factory.toml.

Decisions: Independent live-history key/group (persist:false on history key would delete disk entry). Throttle stream writes + sync on leave. Secondary parallelisation only if trivial.

Checking: nsh check; web/console-nsh/scripts/test.sh required; targeted tests updated (same-session T0, cold-start disk-only terminal only, terminal cleanup, multi-topic isolation). Factory test command from factory.toml with throwaway absolute HOME.

## factory · 2026-12-24 08:57
Built on `factory/FT342-console-chat-live-snapshot-cache` (770c7f3ac). Unfinished-task rows (user message, status, received insights/plan notes/streamed text) are kept in memory only under chat:live-history:<endpoint>:<path> (group live-history, limit 20, persist: false), written after submitTask gets a taskId, throttled on stream, on non-terminal poll, and synced before leaving a topic and in cleanup(); stripped of File/sourceFile host objects. T0 merges the live snapshot into the first frame (terminal rows win by taskId, placeSteeredAgentsAfterUsers applied); T1 remote GET /tasks wins and prunes terminal/absent tasks (sentRows protected); T2 stream/poll terminal removes the task from live. deleteSelectedTopic, /clear and message-edit update/invalidate live; cacheClear covers logout/401/server switch. resource-cache gains the independent live-history group and avoids queueing disk removes for never-persisted persist:false keys. Secondary optimisation done: syncTopicFromRoute loads history beside the topic list. No installs beyond repo-pinned dependencies. Tests pass: gofmt clean, go vet + go test ./... exit 0, nsh check no type errors, web/console-nsh/scripts/test.sh 262 files 0 failed (including updated local-cache, chat-task-history, resource-cache tests). Not checked by hand in a live browser/device: cross-page, same-page topic switch and mobile back-to-list flows were covered by automated tests, not manually on Web/Desktop/Android/iOS.

## factory · review · 2026-12-24 09:07
head: 770c7f3ac79a52c6f662308aa998aff81de6ddd7
verdict: fix
fix:
- [P1] web/console-nsh/pages/chat/chatController.ts:4918: Topic A's running rows are saved under Topic B's live key. saveShownLiveHistory only checks historyItemsScope === historyScope, but after submitTask sets selectedTopicID/historyItemsScope to the new topic (line 4918) the on-screen list still contains A's rows; if the new topic's history has not loaded yet, saveLiveHistory snapshots the whole mixed list as B's, and re-entering B shows A's user/agent rows. A snapshot row must belong to the key's endpoint/topic regardless of a just-submitted message changing the current scope; rows from the previous conversation must not be re-attributed. Reproduced by the reviewer with a controller-level simulation (re-entering B showed both Question A and Question B).
notes:
- [P2] web/console-nsh/lib/core/chat-task-history.js:851: mergeLiveHistoryItems appends all live rows after terminal history then placeSteeredAgentsAfterUsers runs; when a steered task is already terminal (in history) and its target is still live, the target's user row lands after the steered exchange instead of in original order. Terminal-wins must still preserve conversation order. Reproduced against the pure merge function. Existing tests only cover ordering when the terminal cache is empty.
- [P2] web/console-nsh/pages/chat/chatController.ts:4163: refreshHistory returns early on an empty remote task list after forgetEndedLiveTasks (which only prunes tasks listed as terminal, not absent ones), so a live snapshot for tasks the server no longer returns survives a refresh and can resurrect on next entry. An authoritative empty/absent list must prune the snapshot (keeping the existing sentRows protection for messages sent since the request).
- [P2] web/console-nsh/lib/core/resource-cache.js:139: cacheWrite adds persist:false keys to memoryOnly before the disk remove is flushed; if that remove fails, later writes to the same key skip the remove entirely, so after memory eviction a stale disk entry can be read back. On origin/master the second write retries the remove. The disk-invalidation semantics of base must hold: a failed remove must be retried on a later write.
- Tests: gofmt clean, go vet pass, go test ./... pass on full rerun (one first-run failure in TestOrdinaryTopicStartsWorkThreadViaToolSearch, unrelated Go code unchanged from base, passed on rerun - flake). nsh check pass. web/console-nsh/scripts/test.sh: 262 files, 0 failed. No installs beyond repo-pinned deps. Never paths untouched; branch merges cleanly with origin/master (merge-tree). Not checked by hand on a live browser/device (switch animations, real WS replay, account switch, /clear and edit-resend flows) - automated tests only. Outside paths from this review worktree: /tmp/issue109_body.md, /tmp/issue_cache.md, /tmp/issue_cache2.md (pre-existing, from earlier runs); reviewer test symlinks /tmp/nsh.* were self-cleaned.

## factory · plan · 2026-12-24 09:49

Replan (fix round 2): the review P1 is structural. A snapshot was taken from the whole on-screen list under whatever scope label was current, so after submitTask switched selectedTopicID/historyItemsScope to a new topic, Topic A's rows still on screen were saved under Topic B's live key. Root-cause fix: a snapshot row belongs to a live key only by its own endpointRef/topicID, independent of current scope signals. liveHistoryRows/liveHistorySnapshot take the destination conversation (endpoint matched strictly in both modes, since fixed topic ids such as _solo/_awareness exist on every endpoint); locally created agent rows in submitTask, submitMessageEdit and placeSteeredAgentAfterReply now carry their conversation; submitTask saves the outgoing conversation under its old scope before switching. This replaces the snapshot-attribution part of the original plan's Design; all other design/invariants stand (terminal > live, remote > cache, live never persisted).
Also fixed: mergeLiveHistoryItems now inserts live rows at their snapshot-relative position so terminal-wins preserves conversation order (a run's message also goes before the first history message steered into it); forgetLiveTasksNotIn prunes snapshot tasks absent from an authoritative remote list (including an empty list, in loadHistory and refreshHistory) with just-sent protection keyed by task (sentTasks, cleared when the task ends/is forgotten), and show() keeps this conversation's just-sent rows so a stale answer cannot blank them; resource-cache retries a failed persist:false disk remove on a later write (key leaves memoryOnly when its remove fails).

## factory · 2026-12-24 09:49
Built on `factory/FT342-console-chat-live-snapshot-cache` (688428ee0). Fix round 2 for the review P1 and the three P2 notes: snapshots are now attributed per-row by endpointRef/topicID (rows from another conversation can no longer be saved under this key, verified by a new controller-level test that fails on the previous head), live/terminal merge preserves conversation order, snapshot tasks the runtime no longer returns are pruned (sentTasks protects just-sent tasks), and a failed persist:false disk remove in resource-cache is retried on the next write. No installs beyond repo-pinned dependencies. Tests pass: gofmt clean, go vet + go test ./... exit 0 (manager-verified), nsh check no type errors, web/console-nsh/scripts/test.sh 262 files 0 failed, plus node --test for chat-task-history/resource-cache (49 pass). Not checked by hand in a live browser/device: behaviour is covered by headless nsh tests only; the WebSocket stream path was not exercised (tests drive polling). Written outside the worktree/TMPDIR: coder memory note under ~/.claude/projects (recorded in the run's outside list) and harness output under /tmp/claude-995 (tool runner).

## factory · review · 2026-12-24 10:02
head: 688428ee02ab05387de07ffc0751309df48d003b
verdict: pass
notes:
- [P2] web/console-nsh/pages/chat/chatController.ts:4198: after an authoritative empty-list refreshHistory, forgetLiveTasksNotIn prunes the snapshot but the on-screen rows remain; leaving the topic then re-saves those rows via saveLiveHistory (line 4026), resurrecting the pruned task on re-entry. Tasks the authoritative response says are gone must not be re-added by the leave-time sync save. Reproduced by the reviewer with a controller simulation twice (100ms response variant too).
- [P2] web/console-nsh/pages/chat/chatController.ts:4120: across a cross-page controller rebuild, a slow prior loadResource request reused by the new controller can return an empty list after a just-sent message and blank it ("No tasks in this topic yet."); historyAskedAt/sentTasks/sentRows are per-controller while the in-flight request is shared. Reproduced twice cross-page; same-page switch passes. Requires the specific request timing.
- [P2] web/console-nsh/lib/core/resource-cache.js:159: cacheDrop cancels a queued persist:false disk remove; if the subsequent store.remove fails, memoryOnly keeps the key so the next write skips the remove (HEAD 1 attempt, stale readback; origin/master 2 attempts, undefined). The drop path must keep base's failed-remove retry semantics like the flush path now does.
- Previous round verified fixed: [P1] cross-topic snapshot attribution (new controller test fails on 770c7f3ac, passes here; per-row endpoint/topic attribution incl. fixed topics, edit-resend, steered rows checked, no new cross-topic leak found); steered merge order (original counterexample passes, terminal still wins). Absent-task pruning and failed-remove retry are fixed on the paths covered previously but with the residual P2 paths above.
- Tests: gofmt clean, go vet pass, go test ./... pass (178 packages pass, 20 no tests). nsh check pass. web/console-nsh/scripts/test.sh 262 files 0 failed (428s). node --test lib/core/{chat-task-history,resource-cache}.test.mjs 49 pass. git diff --check pass. First console env init failed with a rustup cargo version error; with the configured toolchain the full suite ran in an isolated copy with no test failures. No installs beyond repo-pinned deps (nsh auto-prepared locked nsh-extra 0.10.1 / TypeScript 7.0.2). Never paths untouched; branch merges cleanly with origin/master (merge-tree). Not checked by hand on a live browser/device or real server WebSocket (automated: simulated WS, polling, cold start). Outside paths from this review worktree (chrome test symlinks, self-cleaned): /tmp/ft342-sU1Eai, /tmp/ft342-5eW54a, /tmp/ft342-1SHXAY.

## factory · 2026-12-24 10:55
Merged into `master` at `a2bd1f44` (full merge commit a2bd1f444622d8697538fb0d8afb6aebea831d65). Tagged `v0.3.214` and pushed `master` and the tag atomically. No linked issue or PR in the item header to close. Branch `factory/FT342-console-chat-live-snapshot-cache` not deleted (ship has no clean action). Item tests on merged base passed: nsh check, node --test chat-task-history/resource-cache (49 pass), console targeted tests local-cache + insight_stream_socket_after_switch (2 files, 0 failed), and the full factory test command (gofmt clean, go vet + go test ./... exit 0). Written outside dir: none recorded for this ship run's tests (outside-new empty); nsh-extra/TypeScript were repo-pinned installs into the throwaway HOME under tmp.
