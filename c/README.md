# Morph C 内核

Linux x86-64 上的独立 Agent 库和 CLI。当前实现覆盖 [M0 至 M6 和 M7 的 MCP 客户端](../docs/arch/c-agent-plan.md)。Go 程序和现有数据目录保持独立。

## 构建

在本目录运行。需要 FTLC 0.5.4 或支持 GNU C23 的 GCC、GNU Make、ar、Python 3 和 PyYAML。默认从 Morph 同级的 chacha 仓库读取源码，已验证版本为 `c16eb69`，包含 pthread 保护和自定义输出目录支持。其他位置可通过 Make 变量 `CHACHA` 指定。

```sh
make
make CC=gcc
build/ftlc/morph run --model "$MORPH_MODEL" "简要说明你的能力"
build/ftlc/morph run --model "$MORPH_MODEL" --dir ./workspace "读取 README 并把摘要写入 summary.md"
```

CLI 使用 OpenAI Chat Completions。提供 `OPENAI_API_KEY`，可通过 `OPENAI_BASE_URL` 或 `--base-url` 指定包含版本路径的 HTTPS 地址。`SSL_CERT_FILE` 可指定信任的 CA 文件。调用真实模型可能计费。默认上限为 16 步、120 秒，使用 `--steps`、`--timeout-ms` 调整。`--context` 覆盖模型窗口。标准输出只有最终结果，错误写到标准错误。

- 默认不提供文件和 Shell 工具。`--dir` 指定已存在的可读写目录。模型可以覆盖其中的文件，请使用专用目录。文件工具只接受相对路径，拒绝符号链接、多硬链接和非普通文件。读取最多 64 KiB。
- `--bash` 需要 `--dir`，允许直接执行模型生成的命令。工作目录无法限制命令访问其他路径或网络。仅在可信环境或外部沙箱中启用。取消时终止命令进程组，另起会话的进程可能脱离该进程组。
- `--workers` 开启同步子任务，默认最多一层。子任务看不到写文件和 Bash 工具。需要审批时子任务返回未完成，宿主不会把它当作成功结果。

## 嵌入和模块边界

[公共头文件](include/morph.h) 和 [CLI](main.c) 展示基本生命周期。[测试宿主](tests/host.c) 展示工具注册、审批、快照、流回调和并发取消。应用按顺序链接同一编译器输出目录中的 `libmorph.a` 和 `chacha/libchacha.a`，GCC 加 `-pthread`。头文件搜索路径包括本目录和 Chacha 各自的 `include`。

| 模块 | 负责的行为 |
| --- | --- |
| [run.c](src/run.c) | 注册、运行循环、截止时间、取消、追加指令、快照与审批恢复 |
| [model.c](src/model.c) | Chacha 消息与流映射、重试、参数修复、备用模型和费用分项 |
| [context.c](src/context.c) | 模型窗口、历史分组、旧工具输出和图片清理、摘要 |
| [dispatch.c](src/dispatch.c) | 参数改写、权限检查、重复调用限制、并行调度和有序回填 |
| [tools.c](src/tools.c)、[shell.c](src/shell.c) | 文件、命令、计划、工具搜索、子任务 |
| [mcp.c](src/mcp.c)、[mcp_io.c](src/mcp_io.c) | 工具发现、JSON-RPC、stdio 与 Streamable HTTP |
| [process.c](src/process.c) | Bash 和 MCP 共用的进程组启动与回收 |

构建直接调用 Chacha 的 `make sdk`，将静态库和目标文件写到当前项目的构建目录。Chacha 默认启用 mbedTLS pthread 保护，修复两个客户端并发握手时出现的重复释放。Morph 复用 SDK 的 yyjson 和定价接口。`catalog.py` 从 [Go 版窗口表](../llm/model_context_windows.yaml) 生成查找表。

### 宿主约定

1. 创建 Engine 后先注册工具，再启动 Run。配置里的指针、工具定义和回调数据需要存活到 Engine 释放。同一个 Run 由一个线程驱动。其他线程可调用取消、查询剩余时间、追加指令。执行返回后再释放 Run，所有 Run 结束后再释放 Engine。
2. 每批先按顺序改写参数和检查权限。仅当整批工具声明可并行且没有待审批操作时并行执行，每组最多四个，结果按模型顺序写回。自定义工具应主动检查剩余时间。工具返回的字符串由内核释放。
3. 宿主注册 guard 后可允许、拒绝或要求审批。没有 guard 时，已注册工具默认允许。审批时使用 `morph_pending` 获取操作，宿主负责验证审批人的决定并通过 `claim` 原子核销这份操作，跨进程也要防止重复核销。没有 claim 时拒绝需要审批的调用。示例只用内存做单次核销。
4. checkpoint 回调在模型调用前收到历史快照。暂停时可调用 `morph_snapshot` 保存待审批调用、剩余批次、步数和剩余时间。恢复仅接受同配置、同工作目录、可信来源的版本 1 快照。快照包含私有消息和工具参数，不能直接展示给用户。暂停期间不计入恢复后的剩余时间。普通检查点不能保证崩溃时外部操作恰好执行一次。
5. 流回调中的字段只在回调期间有效。已向宿主发出流事件后不自动重试，避免重复输出。仅完整的响应可以调度工具。当前接受普通文本和带字符串 output 的 final、final_answer。工具参数支持空值补全和解开一层 JSON 字符串。计划工具用非空字符串数组替换当前计划。

### 当前兼容范围

- Chacha 一个消息最多带一张图片。`morph_append` 按顺序追加多条用户消息，保留文本、图片和缓存标记。模型端可能区分连续用户消息与同一条消息内的多个内容块。
- 超时、429、服务端错误和无效结果有界重试。参数修复只移除上游明确拒绝的 temperature 或 prompt_cache_key。可配置一个备用模型。模型声明的工具 Schema 仍需工具实现自行校验。
- Token 预算按历史 JSON 和工具 Schema 字节数除以四估算，默认为输出预留四分之一。未知窗口可手工指定。摘要保留系统指令、原始任务和最近一组交互。上游返回 413 或 context_length 时尝试压缩后重发一次。没有可压缩的历史时返回模型错误。
- 实测 Chacha 拒绝明文 HTTP 与 IPv6 字面地址，忽略 HTTPS_PROXY，使用 Connection: close。当前 CLI 不提供通用 URL 抓取。Go 的全部模型、插件、Guard 策略、持久 Worker 和服务接口尚未迁移。

## MCP 工具

将下列 JSON 保存为 `mcp.json`，用实际可用的命令和地址替换示例值。只加载可信配置。stdio 服务会在发现工具时以当前用户权限启动，独立于 Bash 工具开关。

```json
{
  "mcp": {
    "servers": [
      {
        "name": "notes",
        "command": "notes-server",
        "args": ["--stdio"],
        "allowed_tools": ["search"]
      },
      {
        "name": "remote",
        "type": "http",
        "on_demand": true,
        "url": "https://mcp.example.com/mcp",
        "headers": {"Authorization": "Bearer ${MCP_TOKEN}"}
      }
    ]
  }
}
```

```sh
build/ftlc/morph run --model "$MORPH_MODEL" --mcp mcp.json '用 notes 搜索最近的笔记'
build/ftlc/morph run --model "$MORPH_MODEL" --mcp mcp.json '用 $mcp_remote 搜索项目文档'
```

嵌入时在 `morph_start` 前调用一次 `morph_mcp_load`。传入任务文本用于选择按需服务。配置加载失败会撤回本次注册的工具。每个服务的发现时间最多 10 秒，若任务超时设置更短则用该设置。发现后，同一 Engine 的各次运行共享已选择的服务和会话。

| 行为 | C 实现和 Go 对照 |
| --- | --- |
| 配置 | 接受 JSON 的 `mcp.servers` 或顶层 `servers`。支持 `enable`、`on_demand` 和 `allowed_tools`。未指定或空列表允许全部工具。未接入 Go 的 YAML 配置加载器。 |
| 工具发现 | 初始化后分页调用 `tools/list`。沿用 Go 的 `mcp_<服务名>__<工具名>` 和输入 Schema。复用现有工具注册、权限检查与脱敏逻辑，默认对子任务隐藏。 |
| stdio | 直接执行 command 与 args，子进程只传入 PATH 和显式 env。按行读写 JSON-RPC，支持服务端 ping。取消和超时终止本地进程组。 |
| Streamable HTTP | 通过系统 curl 发送 POST，处理 JSON、SSE、协议版本和会话 ID。每次请求单独启动 curl，参数和请求头从标准输入传递。每个头值支持一个环境变量引用。退出时尝试 DELETE 会话。 |
| 结果 | 优先保留非空结构化结果。空对象与文本同时出现时保留文本。工具报错与断线分别返回给模型。单条消息最多 4 MiB。 |
| 断线 | 同一服务串行调用。响应丢失后不自动重放，下一次调用重新初始化。Go 版还能区分部分允许安全重试的错误。取消 HTTP 请求无法保证远端操作停止。 |

协议范围参考 [MCP 传输规范](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) 和 [初始化流程](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle)。本版限工具调用，未实现独立 GET 事件流、动态工具列表刷新、OAuth 和 HTTP 服务端反向请求。

## 验证

```sh
make test
make CC=gcc test
make compare
make sanitize
```

测试使用 Python、OpenSSL、curl 和 GNU time，只连接本机回环服务。compare 另需 Go 和已安装的 Go 模块，使用 [Go MCP SDK 服务](tests/mcp_server.go) 验证两种传输。[模拟服务](tests/mcp_fixture.py) 另覆盖分页、白名单、工具错误、断线重连和取消。测试复用 Chacha 的临时证书生成函数。文件操作和 Shell 测试在临时目录运行。sanitize 使用 GCC 的 ASan 和 UBSan 重编内核和依赖。

SQLite 和 QuickJS 探针独立于库和 CLI。已有源码时用 `SQLITE`、`JS` 指定解压目录。以下第一条命令从官网获取固定版本源码并核对 SHA-256。

```sh
sh probes/sources.sh
make sqlite js
make CC=gcc sqlite js
```

FTLC 与 GCC 均编译、链接并执行了两个探针。SQLite 3.50.4 返回匹配的版本，threadsafe 为 1，未打开数据库。QuickJS 2025-09-13 调用宿主函数返回 42，4 MiB 限制下分配 8 MiB 触发内存异常，无限循环被中断。FTLC 编译 QuickJS 有 offsetof 重定义警告，GCC 编译第三方源码有 const 限定警告。尚未验证 SQLite 文件锁、数据库读写或 moejs 插件兼容性。

### M6 本地对照样本（接入 MCP 前）

2026-12-30，Linux x86-64，FTLC 0.5.4 与 [Go 对照程序](tests/reference.go)。每格为一次独立进程的观测值。首段从进入 main 到首个文本或工具增量。总耗时和 CPU 含启动与计时程序，峰值 RSS 由 GNU time 记录。服务端按相同顺序返回预设响应，不含模型推理。两边使用各自的提示词和工具定义。

| 任务 | 实现 | 首段 ms | 总耗时 ms | CPU ms | 峰值 RSS KiB |
| --- | --- | ---: | ---: | ---: | ---: |
| 直接回答 | C | 3.38 | 5.11 | 3.16 | 1152 |
| 直接回答 | Go | 18.05 | 30.56 | 40.22 | 36992 |
| 读取文件后回答 | C | 2.50 | 6.79 | 4.72 | 1152 |
| 读取文件后回答 | Go | 16.61 | 32.06 | 39.20 | 36992 |
| 读取、写摘要、回答 | C | 3.39 | 11.75 | 8.18 | 1152 |
| 读取、写摘要、回答 | Go | 17.45 | 38.55 | 45.32 | 37376 |

FTLC 静态 CLI 为 1,066,176 字节，Go 对照程序为 59,723,997 字节。开发中一次新输出目录构建，FTLC 用时 1.87 秒，Go 复用现有模块和编译缓存用时 1.35 秒。两者未清空编译器缓存。这些数字仅描述本地样本。
