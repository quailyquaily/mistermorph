# FT212 · Jobs 定时任务 timeout：代理与执行环境排查

## factory · 2026-11-29 21:00

FT ID：FT212

记录日期：2026-11-29
状态：backlog，待 owner 处理；本条仅记录调查，不代表授权修复或调度执行。

## 用户报告
内网必须走 HTTP proxy；聊天通过代理正常，jobs 定时任务全部 timeout。需要查清是否为 cron 代理路径或其他执行差异，不能预设代理就是根因。

## 已有调查
Claude Code 已调查最新远端 `origin/master` commit `2e3f142f4f5cea7ac799f8478c5d1ef048d66d55`，在隔离 worktree 中检查；原本地 master 为 `88e34339`，并非最新。未实施修复、提交、推送、发版或修改定时任务。

以下为本次对话中 cc 调查结论的整理；文件行号针对上述 commit，后续修改前需要重新核对。

### 结论与证据
未发现 cron 固有的代理旁路。同一进程内，聊天和 jobs 使用同一套 `CreateLLMClient` / `BuildRouteClient`，mock 中两者 LLM 请求都可走代理。

1. **不同进程的代理环境不一致（候选原因，mock 已复现）**
   - 带代理的 console 聊天成功；共用状态目录、不带代理的 Telegram 进程取得调度锁后，job 直连失败。
   - 调度锁：`internal/cron/store.go:749`、`internal/channelruntime/awareness/cron.go:235–240`。
   - Telegram 启动调度：`telegramcmd/command.go:165`。
   - systemd 不继承登录 shell 环境，模板使用 `EnvironmentFile`：`deploy/systemd/mister-morph.service:27–28`。
2. **LLM 走代理但 url_fetch 不走（mock 已确认路径差异）**
   - 默认 guard `deny_private_ips: true` 会强制关闭代理，即便 `allow_proxy: true`。
   - `tools/builtin/url_fetch.go:443–444、791`；auth profile 另有默认关闭代理限制，见 `:417`。
   - 同样影响聊天；纯聊天不调用工具时可能不暴露。
3. **LLM profile 与超时差异（候选原因）**
   - 聊天使用 `main_loop` / 界面选定 profile；jobs 使用 `awareness` / 任务 `llm_profile`。
   - `internal/channelruntime/awareness/run.go:118、545–555`。
   - 命名 profile 未设置 `request_timeout` 时不继承全局值：`internal/llmutil/routes.go:504`；mock 验证 job 可持续挂起而聊天正常。
4. **bash / coder 子进程联网（环境隔离已验证）**
   - 默认不继承代理变量，需显式注入：`internal/shellenv/tool_env.go:75`。

### 代理配置应用
- Go 标准 HTTP transport 使用 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`，有小写后备；不使用 `ALL_PROXY`。
- HTTP 与 HTTPS 目标分别匹配对应变量。
- 桌面版产品代理配置会设置这些变量，但独立服务进程不一定获得相同配置。
- `NO_PROXY` 和 HTTPS CONNECT 未单独完成端到端验证。

### 验证边界
- cc 报告相关四个包测试及代理专项测试通过，并做了本地 mock。
- 未复现用户现场的字面 timeout；隔离网络中的失败为 DNS 拒绝。
- 用户现场根因尚未确认，本机服务配置不代表现场配置。

## 后续最小处理建议（未执行）
1. 确认实际取得调度锁的进程，统一所有共用状态目录进程的代理环境，或仅由一个进程启用 cron。
2. 若失败在 bash/coder，显式注入代理环境；若在 url_fetch，处理 guard 与代理的冲突，不以直接关闭 SSRF 防护作为通用修复。
3. 考虑对代理与 guard 冲突明确报错；命名 profile 缺省超时继承全局配置。

## 回归验证
- 双进程竞争调度锁，代理环境不同。
- HTTP_PROXY / HTTPS_PROXY 大小写、仅 ALL_PROXY、NO_PROXY 与 HTTPS CONNECT。
- 产品代理配置在聊天、jobs 与独立进程中的应用。
- url_fetch 的 guard / auth profile 组合，保留 SSRF 防护。
- bash / coder 子进程环境。
- awareness 与 main_loop 路由、命名 profile 超时继承。

## 待获取的现场信息
- 实际部署版本。
- 进程与状态目录对应关系、调度锁归属。
- 各进程代理变量是否存在（不记录变量值、代理凭证）。
- 任务实际 LLM 路由。
- 失败日志中的 source、timeout_scope 及失败阶段：LLM / 具体工具。

## 调查副作用披露
cc 曾误执行 `/opt/morph/morph version`，程序尝试打开默认数据库后因 schema 较新退出；未进一步核对该数据库，不能声称该操作绝无副作用。

## factory · 2026-11-29 22:28
Moved from backlog to stop on the owner's word. Parked: the factory ignores it until the owner moves it back.
