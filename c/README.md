# Morph C 内核

Linux x86-64 上的独立 Agent 库和 CLI。当前实现覆盖 [M0 至 M6、MCP、ACP 和 M8 控制接口子集](../docs/arch/c-agent-plan.md)。独立构建使用 C 内核。组合构建中的渠道命令和消息发送由 Go 服务处理。

## 构建

默认生成一个带 SQLite 的 `morph`。首次构建缺少 QuickJS、libyaml、SQLite 或 zlib 源码时，Make 调用 curl 下载固定版本的源码，校验 SHA-256 后解压。离线构建可用 `JS`、`YAML`、`SQLITE` 和 `ZLIB` 指定已有的源码目录。`make WITH_SQLITE=0` 将精简版写入独立目录（默认 `build/ftlc-lite/morph`），不需要 SQLite 或 zlib 源码，运行时不支持数据库操作。两个版本可以同时保留。`libmorph.a` 始终独立于 SQLite。

在本目录运行。需要 FTLC 0.5.4 或支持 GNU C23 的 GCC、GNU Make、ar、Python 3、PyYAML 和 Go。构建时用 Go 生成提示词片段、数据库迁移 SQL、工具参数和命令行定义。C 已实现的命令运行时无需 Go。默认从 Morph 同级的 chacha 仓库读取源码，已验证版本为 `c16eb69`，包含 pthread 保护和自定义输出目录支持。其他位置可通过 Make 变量 `CHACHA` 指定。

```sh
make
make CC=gcc
build/ftlc/morph run --model "$MORPH_MODEL" "简要说明你的能力"
build/ftlc/morph run --model "$MORPH_MODEL" --workspace ./workspace "读取 README 并把摘要写入 summary.md"
```

## 命令行兼容范围

[构建程序](../cmd/mistermorph/cli_gen.go) 从 Go 版的 Cobra 命令树生成帮助文本和 C 解析器所用的参数定义。`morph --help` 显示共享命令树，标准错误说明 C 版的支持范围。

| 命令 | C 版行为 |
| --- | --- |
| `morph`、`morph chat` | 交互终端使用 C TUI，管道按行收发文本。支持 `--topic`、`--profile` 和 `--runtime-url`。 |
| `morph run [task...]` | 合并多个位置参数，也可用 `--task`、配置中的 `task` 或标准输入。位置参数不能和 `--task` 或 `--heartbeat` 同时使用。 |
| `morph console`、`morph console serve` | 提供本机网页、Runtime API 和可选的端对端加密连接。 |
| `morph tools`、`morph skills list` | 枚举 C 工具和本地技能。技能目录由 `--skills-dir` 或状态目录指定。 |
| `morph version`、`morph credits` | 使用构建时 Go 命令生成的文本。 |
| `morph config` | 支持 `where`、`get`、`set`、`edit`、`import`、`export`。文件模式支持 YAML 和 JSON，路径可含列表下标。改写 YAML 会改变格式、丢失注释，不支持合并键。 |
| `morph auth` | 通过 Chacha 管理 Codex 和 xAI OAuth 的登录、状态、退出和令牌刷新。 |
| `morph skills install` | 安装内置技能或一个 HTTPS 地址上的 SKILL.md。远端文档由用户审核，不执行下载内容。 |
| `morph console stop` | 使用私有文件 `console/runtime.json` 中的凭据关闭本机服务。启动时保留已有文件，正常退出时只删除自己发布的文件。 |
| `morph relay serve` | 只转发端对端加密连接。 |
| `morph state export`、`import` | 处理配置、身份、人格、心跳、两份联系人列表和定时任务。只支持部分 Go 字段，不能用作完整备份。 |
| `morph state compact` | 按保留时间整理日志、任务和用量数据，可执行 VACUUM。 |
| `morph state snapshot DIR` | 将四个数据库分别用 `VACUUM INTO` 导出到空目录，复制其他普通文件和符号链接。用 `--skip journal,usage` 排除指定库。各库的快照时间可能不同。 |
| `morph completion` | 从 Cobra 生成 Bash、Zsh、Fish 和 PowerShell 补全脚本。C 动态补全提供命令名和参数名。 |
| `morph install`、`doctor`、`benchmark` | 独立版分别提供初始化、基本配置检查和五项文本模型测试。尚未实现完整安装向导、渠道诊断和音频测试。 |

`run --interactive` 在收到 Ctrl+C 后于当前模型步骤结束时暂停。输入补充内容后以空行结束，或使用 `/continue`、`/abort`。`--inspect-prompt` 和 `--inspect-request` 将系统提示词、请求消息及工具定义写到 `dump/` 的私有 Markdown 文件。消息可能含有敏感数据，不包含 HTTP 鉴权头。

### 终端对话

直接运行 `morph` 或 `morph chat`。当标准输入和输出都是终端时，界面显示模型名、输入区和快捷键。运行时显示耗时、当前工具、上下文用量和回答末尾最多 8 行。预览最多缓存 256 KiB。任务结束后，完整回答留在终端滚动区。管道模式只输出最终回答。

| 操作 | 按键或命令 |
| --- | --- |
| 发送、换行 | Enter、Ctrl+J |
| 移动光标、查看历史 | 左右方向键、上下方向键 |
| 查看命令、补全命令 | `/help`、Tab |
| 浏览最近话题、按 ID 打开 | `/topics`、`/topic switch ID`、`/topic ID` |
| 查看模型、话题和上下文用量，开始新话题 | `/status`、`/new`、`/topic new` |
| 查看近期对话，确认删除当前本地话题 | `/topic history`、`/topic delete` |
| 清屏，保留当前对话 | `/clear` |
| 清空草稿或停止任务 | Ctrl+C |
| 退出 | `/exit`、空行按 Ctrl+D 或连按两次 Ctrl+C |

编辑器保留本进程最近 64 条输入，单条上限 64 KiB。任务运行时，输入补充指令并按 Enter。当前模型请求继续执行，下一步读取补充指令。ACP 会在同一会话中追加一次请求。任务已经结束时保留未发送的草稿。

启动聊天时默认创建新话题。指定 `--topic ID` 或输入 `/topic ID` 可以续聊。`/topics` 最多列出 200 个话题，输入序号切换，直接回车返回。切换时显示最近 10 个任务。启用持久化后，列表先展示本进程记录，再从存储补充历史话题和已完成的对话。

`ctx` 显示最近一次模型请求的输入 token 数。模型没有报告用量时，按消息和工具定义的字节数估算，前面加 `~`。窗口大小取自配置或模型目录，未知时省略百分比。ACP 模式不显示用量。

### 配置与日志

显式 `--profile` 优先于 `llm.routes.main_loop`。路由可以指定一个 profile 或一组带权重的 candidates。当前在创建引擎时选择一次。没有路由时使用默认 profile。Codex 和 xAI OAuth 在未指定模型时使用 Go 版的默认值。

```sh
morph chat --log-level debug --log-format json --log-add-source
morph run --log-include-tool-params=false --log-include-thoughts=false "检查项目结构"
```

日志写入标准错误和状态目录中的 `logs/mistermorph-YYYY-MM-DD.jsonl`。交互终端默认只显示任务进度，显式指定日志级别或格式可以同时查看日志。日志文件按本地日期切换，默认保留 7 天。可通过 `logging.file.dir` 和 `logging.file.max_age` 修改目录和保留时间。

`info` 记录任务、工具、审批和结束状态。`debug` 还记录配置来源、模型、请求耗时和 token 用量。使用 `--log-format text|json` 选择终端格式。文件始终使用 JSON Lines。记录中的 `task_id` 和 `run_id` 可用于关联同一次执行中的事件。

模型返回的结构化 `thought` 字段和工具参数默认写入日志，技能正文默认关闭。对应开关是 `--log-include-thoughts`、`--log-include-tool-params` 和 `--log-include-skill-contents`。长度限制见 `--log-max-thought-chars`、`--log-max-json-bytes`、`--log-max-string-value-chars` 和 `--log-max-skill-content-chars`。工具参数会递归遮盖常见凭据字段，可重复使用 `--log-redact-key` 添加字段名。命令文本、文件正文、URL 和模型输出仍可能包含敏感内容，处理私密数据时请关闭对应日志。

### 组合构建

在 `c/` 运行 `make full`，得到同一目录下的 `build/ftlc/full/morph` 与 `morph-services`。部署时保留这两个文件。只有 Telegram、Slack、LINE、Lark、Mixin、Bluesky、微信和 WhatsApp 命令交给同目录的 Go 程序执行，参数和退出码保持不变。独立构建也可用 `MORPH_GO_BIN` 指定可信 Go 程序的绝对路径来运行这些渠道。

组合构建的 Console 在批准 `contacts_send` 或 `agent_send` 后，通过标准输入将调用交给同目录的 `morph-services`。两个构建都不执行插件命令。共享帮助列出 Go 版的选项，部分选项尚未实现。

```sh
make full
build/ftlc/full/morph telegram --help
build/ftlc/morph run 总结 今天 的日志 --timeout=2m --max-steps 20
build/ftlc/morph run -- --explain
```

CLI 默认使用 OpenAI Chat Completions。用 `--provider`、`--endpoint`、`--model`、`--api-key` 覆盖模型配置。密钥优先用环境变量 `MISTER_MORPH_LLM_API_KEY` 提供，避免出现在命令历史中。默认提供商、`openai` 和 `openai_resp` 可回退到 `OPENAI_API_KEY` 和 `OPENAI_BASE_URL`。`SSL_CERT_FILE` 可指定信任的 CA 文件。调用真实模型可能计费。

默认上限为 1024 步、1 小时，单次模型请求 90 秒。分别用 `--max-steps`、`--timeout` 和 `--llm-request-timeout` 调整。时长支持 `1m30s`、`0.5s` 和 `250ms`，C 版按毫秒计时，最长约 24.8 天。`--parse-retries` 控制协议解析重试，`--max-token-budget` 控制累计用量，`--tool-repeat-limit` 限制同一工具的成功调用次数。`--context` 单独设置模型窗口。

旧脚本仍可使用 `serve`、`--port`、`--session`、`--dir`、`--base-url`、`--steps` 和 `--timeout-ms`。

- 默认不提供文件和 Shell 工具。仅指定技能目录时开放技能文档读取。`--workspace` 指定已存在的可读写目录。模型可以覆盖其中的文件，请使用专用目录。文件工具只接受相对路径，拒绝符号链接、多硬链接和非普通文件。读取最多 64 KiB。
- `--bash` 需要 `--workspace`，允许直接执行模型生成的命令。工作目录无法限制命令访问其他路径或网络。仅在可信环境或外部沙箱中启用。取消时终止命令进程组，另起会话的进程可能脱离该进程组。
- `--workers` 开启同步子任务，默认最多一层。子任务看不到写文件和 Bash 工具。需要审批时子任务返回未完成，宿主不会把它当作成功结果。

## 提示词、角色和技能

```sh
build/ftlc/morph run --model "$MORPH_MODEL" --skills-dir ../assets/skills \
  --skill google-maps-parse '请阅读 $google-maps-parse 并说明用法'
```

- `--persona-dir` 指向包含 `identity.yaml` 或 `soul.md` 的目录。每次启动 Run 时读入原文。宿主可用 `identity`、`soul` 分别覆盖。设置 `system` 会替换整段提示词，跳过角色和技能注入。
- `--skills-dir` 可重复指定。Engine 只扫描指定目录，最多进入 32 层子目录，读取并缓存 `SKILL.md`，跳过隐藏项和子目录中的符号链接。单文件最多 64 KiB。同一技能 ID 优先使用先指定的目录。元数据支持常见的 `name`、`description` 和 `auth_profiles` 写法，未实现完整 YAML 解析。
- `--skill` 可重复指定 ID 或名称，与任务中的 `$名称` 取并集。未选择技能或指定 `--skill '*'` 时列出全部。宿主通过 `skill_roots`、`skills` 和对应计数配置。
- 提示词只列出选中技能的元数据和虚拟路径。模型用 `read_file` 读取 `file_state_dir/skills/<id>/SKILL.md`。技能目录不会因此获得写权限，也不会自动执行脚本。`--workspace` 和 `--bash` 授予的权限独立生效。

## 配置、会话和存储

`run`、`chat`、`console serve` 都接受 `--config FILE`，读取 YAML 或 JSON 文件。示例使用环境变量引用，整个字符串必须是一个引用。

```json
{
  "llm": {
    "provider": "openai",
    "model": "${MORPH_MODEL}",
    "api_key": "${MORPH_API_KEY}",
    "context_window_tokens": 32768
  },
  "max_steps": 16,
  "timeout": "2m"
}
```

可选的 `llm.endpoint` 指定 HTTPS 地址。`fallback` 与 `llm` 共用模型、协议、地址和密钥字段。主模型优先使用命令行，然后是 `MISTER_MORPH_LLM_MODEL`、`MISTER_MORPH_LLM_PROVIDER`、`MISTER_MORPH_LLM_ENDPOINT`、`MISTER_MORPH_LLM_API_KEY`，其次是 `MORPH_MODEL`、`MORPH_PROVIDER`、`MORPH_BASE_URL` 和 `MORPH_API_KEY`，最后读取配置文件。切换提供商时应一并核对地址、密钥和环境变量。C 版支持 `llm.request_timeout`，未接入系统密钥库。

```sh
build/ftlc/morph chat --config config.json --topic notes
build/ftlc/morph chat --config config.json --topic notes --state-dir state-c
```

- `chat` 每行一个任务，`/exit` 退出。执行期间按 Ctrl+C 取消当前任务。每轮重新生成角色与技能提示词，继承已完成的消息和工具结果。失败、取消的任务不写入对话历史。已执行的外部操作不会回滚。
- [Runtime](include/morph_runtime.h) 使用固定数量的工作线程。同一话题按提交顺序执行，不同话题可并发。排队和等待审批不消耗任务执行时间。审批 24 小时后失效。启用 SQLite 话题持久化的 C Console 把待审批快照保存到 `agent.db` 的 `meta` 表。快照包含私有消息与工具参数。重启后工作目录及模型配置匹配时恢复审批，批准或拒绝会先在数据库中核销。核销后崩溃不会重放操作。宿主先停止外部调用，再销毁 Runtime、存储和 Engine。
- Runtime 在内存中保留最多 256 条任务记录，优先淘汰最早提交、已结束且无人读取的记录。话题失去最后一条记录时会释放其内存历史和 ACP 进程。所有记录都在使用时拒绝新提交。

## SQLite 状态目录

默认构建的本地 `run`、`chat` 和 `console serve` 会打开下列四个库，按需创建文件和执行迁移。目录按以下顺序确定。

1. `--state-dir DIR`。
2. 环境变量 `MISTER_MORPH_FILE_STATE_DIR`。
3. 显式指定 `--config` 时读取该文件的 `file_state_dir`。没有指定时，依次检查 `~/.morph/config.yaml` 和 `~/.morph/config.yaml.imported` 中的目录设置。
4. `~/.morph`。

旧 YAML 和 Markdown 文件需用 state import 显式导入。未指定 `--config` 时从 `agent.db` 读取配置。`morph config where` 可查看配置来源。命令行整份配置替换不支持含有 MCP、路由、认证或 Console 专用表的库。网页设置按字段更新。CLI 可以读取上述专用表，按列表下标查询端点和 MCP 服务，并可单独修改普通标量。CLI 的 `config get` 和 `config set` 支持单独读写默认及命名模型的 `provider`、`model`、`endpoint`、`api_key`、`inference_provider`、`context_window_tokens` 和 `request_timeout`，保留其他专用表。

本地聊天和 Console 默认保存话题。若 `tasks.persistence_targets` 显式设置为不包含 `console` 的列表，则关闭话题持久化。远程聊天使用服务端的存储。ACP 和 `WITH_SQLITE=0` 构建使用内存会话。

**注意** 使用与 Go 版相同的目录会读写已有数据。临时库已验证前一版本升级和部分配置互读。历史数据和旧版本的覆盖范围见 [对齐计划](../docs/arch/c-parity.md)。可用 `--state-dir` 指定独立目录进行隔离。

| 文件 | C 版使用范围 |
| --- | --- |
| `agent.db` | 读取角色和默认模型配置，记录话题上下文用量。指定 `--config` 后以配置文件为准。外部指定提供商或地址时不读取库中的密钥。 |
| `journal/journal.db` | `chat` 和 `console serve` 保存任务事件，按话题恢复最近 256 组已完成的用户输入和最终回复。排队任务、审批和工具过程不会跨进程恢复。 |
| `memory.db` | 加 `--memory` 后启用 `memory_search`、`memory_save`、`memory_forget`、`journal_search` 和 `journal_read`。调用者按所有者处理，能读取私有记忆和日志，仅供受信任的所有者使用。`console serve` 写入和删除需要审批。 |
| `usage.db` | 记录成功的模型请求、用量、费用和耗时。 |

[生成器](schema_gen.go) 从 Go 包读取迁移 SQL。每个库单独提交事务。首次迁移会依文件名顺序导入旧日志和用量 JSONL，保留原文件。坏行写入拒绝记录，单行超过 32 MiB 或读取失败会回滚该库的迁移。日志载荷使用原始 DEFLATE 格式。日志和记忆表用 SQLite FTS5 建立全文索引。trigram 按连续三个字符切分，记忆搜索对不足三个字符的词用子串匹配。启用记忆工具后可搜索日志。记忆相关性排序尚未与 Go 版完全一致。

宿主可通过 `morph_store` 提供加载、保存和事件回调。旧参数 `--db FILE` 仅用于 [C 版单文件会话](sqlite.c)，与 `--state-dir` 互斥。该文件包含工具参数和结果。

## 端对端加密的远程连接

C Relay 只提供健康检查和 `/v1/e2e/host`、`/v1/e2e/client` 两个 WebSocket 入口。`/v1/tunnel` 和 `/e/<endpoint_id>/runtime` 返回 404。C endpoint 不读取 `endpoint_id`。客户端和 endpoint 使用相同配对码计算路由 ID，在加密连接内访问 `/api/`。连接失败时直接报错。

1. 在中继机设置 `MISTER_MORPH_RELAY_TOKEN`，运行 `morph relay serve`。默认监听 `127.0.0.1:9090`。对外提供 HTTPS 时，在前面配置支持 WebSocket 的 TLS 反向代理。
2. 在 endpoint 设置 `MISTER_MORPH_SERVER_RELAY_URL=https://relay.example.com` 和与中继机相同的注册密钥 `MISTER_MORPH_SERVER_RELAY_TOKEN`。配置文件中若有 `console.pairing.enabled: false`，需改成 `true`。设置本机 Console 登录密码 `MISTER_MORPH_CONSOLE_PASSWORD`，配置模型并运行 `morph console serve`。
3. 在本机登录 Console，打开 **Pair device** 查看配对二维码和配对码。二维码使用 `morph://connect` 格式。通过可信渠道把配对码交给客户端。中继机无需配对码。
4. 客户端将配对码设为 `MISTER_MORPH_CONNECT_CODE`，运行 `morph chat --runtime-url https://relay.example.com`。地址只填中继站点。配对成功后即可访问话题、任务、审批和 endpoint 列表。客户端不需要服务令牌。配对管理和关闭服务只允许从本机操作。

**持有码的人可以读取对话、执行任务、批准工具调用、访问部分设置和工作区文件。** 在网页中选 **Rotate code** 会断开已有连接，旧码不能重新连接。**Reconnect** 重新向 Relay 注册当前配对码。C 版暂不支持按设备撤销授权、局域网直连和 Go 版设备登录会话。

使用四库状态目录时，自动生成的配对码保存在 `agent.db` 的 `console_pairing_codes` 表。其他模式仅保留在内存中，重启后需要重新配对。也可以在 endpoint 设置 `MISTER_MORPH_CONNECT_CODE` 固定配对码，内容为 32 个安全随机字节的无填充 base64url 编码，共 43 字符。此时网页不允许轮换，需更新环境变量并重启。使用下节的本机直连时，先在客户端取消设置配对码。

## 本机 Runtime API

在浏览器打开监听地址即可使用内置网页。用 `--console-base-path` 指定路径，或用 `--console-static-dir` 提供自己的网页。登录优先验证 `console.password_hash` 的 bcrypt 哈希，其次验证 `console.password`。也可以用环境变量 `MISTER_MORPH_CONSOLE_PASSWORD_HASH` 和 `MISTER_MORPH_CONSOLE_PASSWORD`。配置中的凭据引用无法解析时拒绝启动。密码校验使用 [musl 的 bcrypt 源码](vendor/musl/crypt_blowfish.c)。

**未设置密码时，本机用户可以直接进入 Console。** C 版不校验请求的 Host 和 Origin。即使只监听回环地址，其他网站也可能借浏览器触发免密操作。请勿将免密 Console 暴露到网络。独立的 `/runtime` 控制接口仍要求服务令牌。服务令牌不会作为 Console 的默认密码。

`morph config get console.password` 查询保存的配置。键不存在时提示 `console.password is not set`。只保存哈希时会提示已配置哈希，不会显示它。该命令不会打印环境变量覆盖值。

先设置 `MISTER_MORPH_SERVER_AUTH_TOKEN`，在两个终端分别运行服务和客户端。

```sh
build/ftlc/morph console serve --config config.json --console-listen 127.0.0.1:9080 --concurrency 4
```

```sh
MISTERMORPH_RUNTIME_TOKEN="$MISTER_MORPH_SERVER_AUTH_TOKEN" build/ftlc/morph chat --runtime-url http://127.0.0.1:9080/runtime
```

服务仅监听 IPv4 回环地址，按连接串行读取 HTTP 请求，任务在工作线程中运行。请求体最多 1 MiB，使用 Content-Length。除健康检查外，`/runtime` 请求都要带 Bearer 凭据。共享该凭据的调用者可以访问全部话题和审批。不要对外转发端口。

| 相对于 `/runtime` 的路径 | 行为 |
| --- | --- |
| `GET /health`、`HEAD /health` | 报告 `mode=morph-c` |
| `POST /tasks` | 提交 `task` 文本，可传 `topic_id` 和正整数加 ms、s 或 m 的 `timeout`。省略话题 ID 会创建新话题，指定未加载的 ID 会尝试从存储恢复，找不到时新建。 |
| `GET /tasks/{id}` | 运行时可读取 `preview`、`used_input_tokens`、`context_estimated` 和 `context_window_tokens`。成功输出在 `result.final.output`，等待审批时返回 `approval_request_id` |
| `GET /tasks`、`GET /topics`、`GET /topics/{id}` | 优先读取内存记录。话题和按话题过滤的已完成任务可跨重启分页。列表支持 `limit` 和 `cursor`，任务可按 `topic_id`、`status` 过滤。 |
| `PUT /topics/{id}/title`、`DELETE /topics/{id}` | 本机 SQLite 模式支持改名和删除。删除使用日志标记，拒绝删除忙碌话题和保留话题。 |
| `POST /tasks/{id}/replace` | 传入 `topic_id` 和修改后的 `task`，移除该条及后续记录并重新执行。不能撤销已执行的外部操作。 |
| `POST /tasks/{id}/steer` | 用 `{"task":"补充指令"}` 追加到正在运行的任务。无法接收时返回 409。 |
| `POST /tasks/{id}/stop`、`POST /topics/{id}/stop` | 取消一个任务或话题中尚未完成的任务 |
| `GET /approvals`、`GET /approvals/{id}` | 查看待处理操作及参数 |
| `POST /approvals/{id}/approve`、`POST /approvals/{id}/deny` | 一次性决定，恢复后继续查询原任务 |
| `GET /settings/agent`、`GET /workspace` | 读取模型、提供商、工作区根目录和当前子目录 |

`console serve` 对写入、编辑、Bash 和 MCP 调用要求审批。普通 `run` 和 `chat` 按命令行直接授权。同话题的普通任务按顺序排队。运行中追加指令需使用 `steer`。

### 内置 Console

[内置网页](console.html) 和 [NSH 网页](../web/console-nsh) 都可连接 C Console。管理请求走本机 `/api/`。NSH 用 `/api/proxy?endpoint=ep_console_local&uri=%2Ftopics` 访问本机话题，通过 `proxy/download` 读取头像。远程代理只允许任务、话题、审批和部分只读运行信息，禁止远程关机及读取配对码。详细覆盖范围见[对齐记录](../docs/arch/c-parity.md)。

NSH 的设置接口分为 `settings/agent`、`settings/console`、`settings/system` 和 `settings/auto-update`。修改 SQLite 设置时带上上次查询返回的 `config_revision`。版本过期返回 409，重新读取后再编辑。改密用 `new_password`，清除用 `clear_password`。改密后保留当前会话，其他会话和已登记的设备信任失效。

| 页面 | 行为 |
| --- | --- |
| Settings | `settings/config` 可修改默认和已有命名模型配置、备用模型、超时、步数、日志、Console 和 Relay 设置。写入当前配置文件或 `agent.db`，重启后生效。密钥只显示是否配置，可覆盖和删除。保存 YAML 会重新序列化，注释不会保留。 |
| Devices | 登记时再次输入密码。浏览器用 Web Crypto 生成不可导出的 P-256 私钥，保存在 IndexedDB。服务端保存公钥。信任期 90 天，签名挑战有效期 2 分钟且只能使用一次。撤销后关闭该设备的会话及 WebSocket。 |
| Endpoints | 填写名称、中继地址和配对码。选择已登记的端点后，`proxy` 通过端对端连接转发任务。默认保存在 `agent.db` 的 `meta` 表中，键为 `c.e2e.endpoints`。显式配置文件和无 SQLite 构建使用权限为 0600 的 `console/endpoints.json`。两种存储都含配对码，备份时应按凭据保护。 |
| Files | 以 `--dir` 指定的目录为根。空闲时可为所有本地任务切换子目录。上传最多 760 KiB，使用随机前缀创建新文件并将相对路径加入草稿。可预览不超过 768 KiB 的文本和常见位图。 |
| Notifications | 网页打开期间，可接收本地任务结束、失败和审批通知。使用浏览器安装 PWA 后，离线可加载页面框架。Service Worker 不缓存 API 响应。 |

NSH 网页的 `workspace/browse`、`workspace/tree`、`workspace/directory` 和 `workspace/known` 以 `--dir` 为根目录。带话题 ID 的工作区设置只影响该话题，有 SQLite 时可跨重启恢复。省略话题 ID 会在进程空闲时切换默认目录。工具 `workspace_use` 只在当前任务内生效。提交任务时指定的目录必须与话题工作区一致。`files/upload` 每次接收一个文件，最大 768 KiB。

网页支持切换话题、运行中追加、停止、审批、回答预览和用量显示。Edit 仅可修改本进程仍有完整历史的已完成任务。归档记录只读。ACP 不支持历史编辑。

网页用 `stream/ticket` 获取绑定登录会话、有效期 30 秒的一次性票据。`stream/ws` 推送变化后的任务快照，`notifications/ws` 推送最近 20 个任务的简要状态。连接不可用或选择远程端点时，任务状态改用 HTTP 轮询。

## 内置工具

[工具定义生成器](tool_gen.go) 从 Go 的工具目录生成名称、说明和 JSON Schema。`settings/tools/schemas` 返回定义目录，模型请求只携带本次运行可用的工具。可用性取决于构建选项、配置、工作区和子任务权限。

- `config_get` 和 `config_set` 只处理字段目录中的非敏感标量。Console 写入需要审批。`topic_search`、`topic_read`、`work_thread` 和 `ask_user` 用于查阅对话、提交其他话题的任务和等待回答。
- Shell 可通过 `keep_running` 保留后台进程。提权需要在 Console 中审批，并设置 `tools.bash.elevation.askpass` 的绝对路径。长输出最多另存 8 MiB，日志文件可能包含敏感数据。工作区目录和路径检查不能隔离外部程序。
- `codemode` 在每次调用时创建独立的 QuickJS 运行时。脚本可用 `await tools.read_file({path:"README"})` 等只读调用，结果为字符串。用 `text`、`console.log` 和 `return` 输出。默认超时 120 秒，最多调用 256 次，JS 堆限 64 MiB，输出限 64 KiB。可用 `tools.codemode.enabled: false` 关闭。脚本没有系统模块，不能直接写文件或执行命令。原生工具分配的内存不计入 JS 堆上限。
- `list_model_profiles` 只返回名称、模型、描述和当前选择。`spawn` 支持工具白名单、命名模型和 JSON 输出。指定 `output_schema` 时检查结果能否解析为 JSON，不校验自定义模式。`plan_create` 用单独的模型请求生成步骤。
- `tools.powershell.enabled` 和 `tools.coder.enabled` 需要显式开启并指定工作区。PowerShell 需要本机的 `pwsh`。编码工具调用本机已有的 CLI，具有当前用户的系统权限。Console 会请求审批。
- `contacts_list`、`job_list` 和 `job_manage` 使用状态目录中的 SQLite 数据。任务修改检查版本号，查询只显示环境变量名。启用 SQLite 的 Console 会执行已有日程和心跳工作流。可通过 `cron.enabled` 和 `heartbeat.enabled` 分别关闭自动触发。测试时请使用独立的状态目录。
- `llm.routes.image` 指定图片模型配置。生成和编辑使用 OpenAI 格式的 HTTPS 接口，结果保存在工作区，拒绝覆盖已有文件。编辑可引用本轮上一次生成的图片。
- 有技能目录时，Console 支持预览、审批和安装 HTTPS 单文件 `SKILL.md`，也可从 GitHub 链接或 `skills.store.index_url` 指定的索引获取。预览有效期十分钟。审批后重新下载，核对来源、名称和内容摘要，安装后重启生效。预览内容来自第三方，应先审核。

### 文件和网络工具

- `--workspace` 同时开启 `edit_file` 和 `search_files`。编辑要求 `old_text` 在不超过 64 KiB 的文本中恰好出现一次，然后用 `new_text` 替换。写入为原地修改。搜索按相对路径子串匹配，最多 100 项，忽略隐藏项和链接，最多进入 32 层目录。
- `--fetch-origin https://docs.example.org` 允许 `url_fetch` 向指定来源发送 GET 和 HEAD。Console 中 POST、PUT、PATCH 和 DELETE 需逐次审批。来源只能包含协议、域名和可选端口。禁止重定向。请求头限于 `Accept`、`Accept-Language`、`Content-Type`、`If-Match`、`If-None-Match` 和 `If-Modified-Since`。POST、PUT、PATCH 支持单行文本和 JSON。请求体上限 64 KiB。响应默认 64 KiB，`max_bytes` 最多 1 MiB。Console 可审批下载到工作区新文件，或审批使用 `secrets.allow_profiles` 中的认证配置。认证只支持环境变量提供的 raw 或 bearer 请求头，默认只允许公网 IPv4，不能与下载合用。
- `--search-url https://search.example.org/search` 开启 `web_search`。向可信搜索服务发送 GET 查询参数 `q`，从 DuckDuckGo HTML 提取标题和链接，纯文本响应原样返回。两个网络工具均使用系统 curl。请只指定可信地址，网页内容按不可信输入处理。

## ACP 编码会话

`run`、`chat` 和 `console serve` 都可用 `--acp acp.json` 直接调用本地 ACP 程序。配置形如 `{"command":"acp-agent","args":["--stdio"],"env":{}}`。命令和参数取决于已安装的程序。只加载可信配置，程序具有当前用户权限。`--workspace` 指定传给 ACP 的工作目录，无法隔离外部程序。

每个话题复用一个 stdio 进程和 ACP 会话。客户端只传 PATH 和显式 env，支持协议版本 1 的初始化、创建会话、文本提示、拼接文本增量和取消。客户端拒绝权限请求，不提供文件和终端回调。超时或取消时尝试发送 `session/cancel`，关闭输入并回收进程组。断线后不重放，下一次提交会新建会话。此模式不调用 Chacha，不叠加角色、技能、MCP 或 SQLite。测试使用模拟 ACP 对端，未验证特定厂商的登录流程。

## 嵌入和模块边界

[公共头文件](include/morph.h) 和 [CLI](main.c) 展示基本生命周期。[测试宿主](tests/host.c) 展示工具注册、审批、快照、流回调和并发取消。应用按顺序链接同一编译器输出目录中的 `libmorph.a` 和 `chacha/libchacha.a`，GCC 加 `-pthread`。头文件搜索路径包括本目录和 Chacha 各自的 `include`。

| 模块 | 负责的行为 |
| --- | --- |
| [collections.c](src/collections.c) | 动态数组扩容、字符串哈希表，供工具、技能和调用记录共用 |
| [session.c](src/session.c)、[runtime.c](src/runtime.c) | 多轮历史、队列、审批、取消和线程调度 |
| [runtime_json.c](src/runtime_json.c)、[server.c](server.c) | 任务、话题和审批的 JSON 表示与 HTTP 控制接口 |
| [acp.c](src/acp.c)、[web.c](src/web.c) | ACP 客户端与 HTTPS 工具 |
| [run.c](src/run.c) | 注册、运行循环、截止时间、取消、追加指令、快照与审批恢复 |
| [prompt.c](src/prompt.c) | 角色加载、技能发现与选择、提示词拼装、MCP 和技能共用的任务引用解析 |
| [model.c](src/model.c) | Chacha 消息与流映射、重试、参数修复、备用模型和费用分项 |
| [context.c](src/context.c) | 模型窗口、历史分组、旧工具输出和图片清理、摘要 |
| [dispatch.c](src/dispatch.c) | 参数改写、权限检查、重复调用限制、并行调度和有序回填 |
| [tools.c](src/tools.c)、[shell.c](src/shell.c) | 文件、命令、计划、工具搜索、子任务 |
| [mcp.c](src/mcp.c)、[mcp_io.c](src/mcp_io.c) | 工具发现、JSON-RPC、stdio 与 Streamable HTTP |
| [process.c](src/process.c)、[transport.c](src/transport.c) | Bash、MCP、ACP 和网络工具共用的子进程管理与通信 |

构建直接调用 Chacha 的 `make sdk`，将静态库和目标文件写到当前项目的构建目录。Chacha 默认启用 mbedTLS pthread 保护，修复两个客户端并发握手时出现的重复释放。Morph 复用 SDK 的 yyjson 和定价接口。`catalog.py` 从 [Go 版窗口表](../llm/model_context_windows.yaml) 生成查找表。

工具和技能按数组顺序枚举。哈希表借用字符串，索引保存数组下标加一，零表示尚未赋值。工具名区分大小写，技能按 ID 优先、名称其次查找，忽略大小写。[循环检测](src/loop.c) 跟踪最多三种工具与参数组合，第四种新组合清空旧记录。同一组合连续四次结果相同或累计执行十九次后拦截下一次调用。新组合允许旧组合再试一次，同参数的 `tool_search` 只运行一次。计数随检查点保存，压缩历史后保留。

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
- 实测 Chacha 拒绝明文 HTTP 与 IPv6 字面地址，忽略 HTTPS_PROXY，使用 Connection: close。Go 版的模型配置、Guard 策略和服务接口尚未完全覆盖。插件和持久 Worker 暂缓。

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

嵌入时在 `morph_start` 前调用一次 `morph_mcp_load`。传入任务文本用于选择按需服务。交互服务启动时只加载常驻服务，后续任务可以用 `$mcp_服务名` 显式选择按需服务。配置加载失败会撤回本次注册的工具。每个服务的发现时间最多 10 秒，若任务超时设置更短则用该设置。启动时加载的服务可在同一 Engine 内共享。运行期间按需启动的服务在任务结束后释放。

| 行为 | C 实现和 Go 对照 |
| --- | --- |
| 配置 | CLI 从 YAML 或 JSON 的 `mcp.servers` 读取服务，`--mcp` 文件也支持顶层 `servers`。支持 `enable`、`on_demand` 和 `allowed_tools`。未指定或空列表允许全部工具。只使用可信配置，stdio 服务会启动配置中指定的命令。 |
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
make parity
make check-services
make compare
make sanitize
```

`make parity` 用 `morph_c` 构建标签将 Go 测试输入传给 [C 测试程序](tests/parity.c)，比较根命令分派、任务参数、配置列表修改、各级命令的帮助输出、工具循环、记忆写入的允许与可见性、日志索引文本、对话恢复和双向压缩。默认的 `make compare` 和 `make sanitize` 包含这组测试。Relay 测试用 Go 客户端访问 C endpoint，并用 C 客户端访问 Go 模拟服务，覆盖并发请求、配对码轮换、旧会话关闭和旧路径拒绝。伪终端测试使用本地 ACP 模拟程序检查中文编辑、历史和取消。

[存储测试](parity/storage_test.go) 在临时目录中验证四库初始化、相邻版本升级、快照和 Go/C 配置读写。`make test` 还会检查写锁等待、持锁进程异常退出后的 WAL 恢复及高版本库拒写。

`make check-services` 用非法参数比较组合入口和 Go 服务的错误输出与退出码，命令在实际启动前退出。另有文件测试验证快照显式跳过四个数据库的行为。

测试使用 Python、OpenSSL、curl 和 GNU time，只连接本机回环服务。compare 另需已安装的 Go 模块，使用 [Go MCP SDK 服务](tests/mcp_server.go) 验证两种传输。[模拟服务](tests/mcp_fixture.py) 另覆盖分页、白名单、工具错误、断线重连和取消。测试复用 Chacha 的临时证书生成函数。文件操作和 Shell 测试在临时目录运行。sanitize 使用 GCC 的 ASan 和 UBSan 重编内核和依赖。

新增工具、调度和端对端接口的范围见[对齐记录](../docs/arch/c-parity.md)。`make fuzz` 运行固定种子的输入变异测试。`make soak SOAK_SECONDS=300` 用本地模拟模型连续运行五分钟。

真实模型验证单独运行 `make live`，可能计费。设置 `MORPH_MODEL`、`MORPH_API_KEY`，可选 `MORPH_PROVIDER` 和 `MORPH_BASE_URL`。[验证脚本](tests/live.py) 在临时目录生成随机角色名和技能文档，检查模型能否读出文档中的随机值、写入指定文件，并用角色名回答。

GCC 常规构建显式开启栈保护、栈冲突防护、`_FORTIFY_SOURCE=3`、PIE、完整 RELRO 和不可执行栈。FTLC 的静态程序使用固定主程序地址，不能假设 GCC 的保护选项同样生效。两者的工具进程都需要独立的操作系统隔离。

`make sanitize` 使用独立目录，给 Morph、chacha 和 QuickJS 加上 ASan 和 UBSan。ASan 检查越界和释放后访问，UBSan 检查整数移位、对齐等未定义行为。检查只覆盖实际执行的路径。QuickJS 的 M4 宏在构建副本中用无符号整数左移高字节，再转回可变参数要求的 int。

SQLite 和 QuickJS 都提供独立探针。已有源码时用 `SQLITE`、`JS` 指定解压目录。以下第一条命令从官网获取固定版本源码并核对 SHA-256。

```sh
sh probes/sources.sh
make sqlite js
make CC=gcc sqlite js
```

FTLC 与 GCC 均编译、链接并执行了两个探针。SQLite 3.50.4 返回匹配的版本，threadsafe 和 ENABLE_FTS5 均为 1，未打开数据库。QuickJS 2025-09-13 调用宿主函数返回 42，4 MiB 限制下分配 8 MiB 触发内存异常，无限循环被中断。FTLC 编译 QuickJS 有 offsetof 重定义警告，GCC 编译第三方源码有 const 限定警告。moejs 插件兼容性未验证。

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
