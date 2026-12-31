# Morph Go 依赖精简审计

## 2026-12-31 复测

在 uniai v0.2.0 上统一 YAML 和 WebSocket，移除 AWS Go SDK。根模块和两个 Go 嵌入示例都已更新依赖。下表只统计 Linux amd64 CLI，使用同一份 Console 网页构建、`CGO_ENABLED=0` 和 `-ldflags="-s -w"`。实际模块数来自 `go version -m`。

| 构建 | 外部模块 | 产物字节 |
| --- | ---: | ---: |
| 升级 uniai v0.2.0 后 | 85 | 90,923,168 |
| 统一 YAML、WebSocket 并移除 AWS Go SDK 后 | 68 | 86,589,600 |
| 在上一版基础上用轻量词法着色替换 Chroma | 66 | 82,509,984 |
| 轻量高亮版的内嵌资源只保留 gzip 和没有压缩副本的文件 | 66 | 57,049,248 |
| 在 gzip 版基础上只支持 YAML 配置文件 | 64 | 56,971,424 |
| 在 YAML 版基础上移除 Bubble Tea、Bubbles 和 Lip Gloss | 51 | 54,661,280 |
| 保留 Chroma 和原有静态资源，用空实现替换 MCP SDK，仅作对照 | 62 | 84,914,336 |

根 go.mod 声明从 92 项减到 56 项，现有 30 项直接依赖和 26 项间接依赖。

- YAML 统一为 `go.yaml.in/yaml/v3`，WebSocket 统一为 `github.com/coder/websocket`。明文 WebSocket 经 HTTP 代理时使用带完整 URL 的 GET，TLS 连接仍使用 CONNECT。
- Bedrock 支持直接读取配置和环境变量中的密钥。命名配置、角色凭据及 Secrets Manager 需要 [AWS CLI v2](../configuration.md)。上述体积不含外部程序。
- [配置文件](../configuration.md) 只支持 YAML，移除了 INI 解码器及其间接依赖。Viper 内部仍引用 `go-toml/v2`。
- [go-diff](../../internal/clifmt/diff.go) 用于显示本地和远程文件修改。[Goldmark](../../internal/clifmt/markdown.go) 解析终端聊天中的 Markdown，也用于 [Telegram 消息转换](../../internal/telegramapi/html.go)。两项均保留。
- 本地和远程聊天共用[终端事件循环](../../internal/tui/program.go)和[输入编辑器](../../cmd/mistermorph/chatcmd/editor.go)。移除 Bubble Tea、Bubbles 和 Lip Gloss 后，CLI 少链接 13 个模块，体积减少 2.20 MiB。聊天和 Markdown 排版仍用 `x/ansi` 计算显示宽度和换行。
- [终端代码高亮](../../internal/clifmt/syntax.go) 使用 Go 标准库识别常见关键字、字符串、数字和注释。移除 Chroma 和 regexp2 后减少 3.89 MiB。复杂语法的着色精度有所下降。
- MCP 对照构建保留 Morph 的宿主代码，用临时 Go overlay 替换 SDK 类型和方法。减少的六个模块为 SDK、segmentio/asm、segmentio/encoding、uritemplate、x/oauth2 和 x/time。1.60 MiB 是尚未实现替代协议时的差值。[连接管理](../../internal/mcphost/session_handle.go) 涉及协议版本、会话恢复和工具调用重试。自行实现还要支持 stdio、Streamable HTTP 和流式响应。

### 内嵌 Console 资源

[构建脚本](../../scripts/stage-console-assets.sh) 在复制网页后去掉 Brotli 文件和已有 gzip 副本的原文件。`index.html` 保留原文，供服务端替换路径。[静态文件服务](../../cmd/mistermorph/consolecmd/static_assets.go) 按请求直接发送 gzip 或解压后返回原文。此次构建减少 24.28 MiB，具体数值随网页版本变化。外置目录仍可提供 Brotli 和 gzip。

### JS 引擎体积对照

在 Linux amd64 上用 `noembedconsole` 和临时 Go overlay 把插件宿主与 Code Mode 入口换成空实现，以 42,598,560 字节为基线。分别编入创建运行时并加载同一个简单 ES 模块所需的代码，只测链接体积。

| 引擎 | 产物字节 | 相对基线增加 |
| --- | ---: | ---: |
| moejs v0.1.1，纯 Go | 48,894,112 | 6.00 MiB |
| QuickJS 2025-09-13，cgo | 43,387,024 | 0.75 MiB |

QuickJS 取自 `feat/c-kernel` 锁定的源码，用 GCC 的 `-O1` 编译，静态链接引擎，动态链接系统 libc 和 libm。两者相差 5.25 MiB。这个差值不含完整宿主的 Go/C 数据转换、异步回调和模块加载适配，不能直接当作迁移后的节省量。

## 2026-12-30 原始审计

下文记录 `master` 的 `a32b51c12`，只评估根模块的依赖用途和替换成本。此后 Lark 已迁移到内置插件，WebP、goutils 和 OpenAI Go SDK 相关依赖已移除，部分旧文件链接已失效。

## 统计范围

按 [后端构建脚本](../../scripts/build-backend.sh) 的默认 CGO 设置，在 Linux amd64 使用 Go 1.27.5，`CGO_ENABLED=0`，无额外构建标签。使用工作树已有的 Console 静态资源，未重建网页。没有纳入三个自带 go.mod 的演示项目、前端和桌面应用。

| 范围 | 直接模块 | 间接模块 | 合计 |
| --- | ---: | ---: | ---: |
| 根 go.mod 声明 | 43 | 62 | 105 |
| CLI 实际构建 | 42 | 57 | 99 |
| 同平台根模块全部包及其测试的依赖并集 | 42 | 57 | 99 |

CLI 包图包括 195 个项目包和 526 个第三方包。用 `go version -m` 读取产物，模块集合与包图一致。42 个直接模块中，有 18 个即使移除 Morph 自己的全部导入，也仍会被其他模块引入。

未出现在此次构建的 6 项均有来源。`purego` 用于 [macOS 系统代理](../../internal/systemproxy/proxy_darwin.go)。`wincred` 和 `mousetrap` 分别由 go-keyring 和 Cobra 声明，`go-isatty` 和 `go-strftime` 出现在 SQLite 依赖链，`x/exp` 出现在 Lip Gloss 等模块的清单。不能根据单个平台的结果删除这些声明。

## 对照构建

每次从同一基线出发，使用临时 `go build -overlay` 替换少量源码。统一使用 `-ldflags="-s -w"`，基线为 105,316,512 字节。差值包含链接布局变化，不代表模块源码大小。只编译产物，未运行下载的第三方程序。

| 单次试验 | 减少的模块 | 减少字节 | 成本与决定 |
| --- | --- | ---: | --- |
| Codex 和 uniai 移除 structs.JSONMap 分支 | goutils、decimal | 118,784 | 代码量小，嵌入调用兼容性需确认 |
| Telegram 直接传原始图片给本机 cwebp | go-webpbin、go-binwrapper | 20,480 | 探测体积用，未保留图片预处理 |
| 合并前两项，恢复解码、PNG 转换、质量 75 及 VENDOR_PATH 查找 | 上述四项 | 143,360 | 推荐验证此方向，未验证完整编码行为 |
| 省略 INI 解码器注册 | encoding/ini、ini.v1 | 65,536 | 会破坏现有配置兼容，保留 |
| 终端代码块输出原文，保留外框 | Chroma、regexp2 | 3,981,312 | 仅在确有精简发行需求时考虑 |
| 禁用 Lark 长连接入口和 SDK 事件转换 | Lark SDK、gogo/protobuf | 2,088,960 | 不使用 Lark 的部署可评估，默认保留 |
| 43 个生产文件改用 go.yaml.in/yaml/v3 | 无 | 0 | uniai 仍引入旧路径，暂缓 |

### 1. 合并 Telegram 图片编码路径

[现有实现](../../internal/channelruntime/telegram/webp_encode.go) 先用 `webpbin.Encode`，失败后尝试本机 `cwebp`。注释和[测试](../../internal/channelruntime/telegram/webp_encode_test.go) 仍假定第一条路径使用自动下载的程序。核对锁定版本 `4584fd694f25` 的 README、encoder.go、cwebp.go 和 webpbin.go，自动下载已移除。它将图片转为 PNG，并通过 go-binwrapper 调用本机程序。项目已有带 30 秒超时的执行函数。

- **改动小，验证成本中等。** 复用 `encodeWebPWithLocalCwebp`，保留 `VENDOR_PATH`、PATH 和已有目录查找顺序，处理 Windows 可执行文件后缀。保留解码错误分类，避免坏图使后续请求永久跳过首选路径。无需自行实现 WebP 编解码。
- **验收。** 用本地测试替身检查命令、输入、超时和错误。用已批准的编码器核对 JPEG、带透明通道的 PNG、GIF 首帧、损坏输入和工具缺失。比较尺寸、透明度和质量参数。明确是否保留转换失败时直接发送原始图片的行为。检查代码和测试中对下载行为的旧描述。

### 2. 去掉只为一个类型引入的工具库

[Codex](../../providers/codex/client.go) 用 `structs.JSONMap` 复制 OpenAI 选项，[uniai 适配器](../../providers/uniai/message.go) 同时接受该类型、普通 map 和 `uniaiapi.JSONMap`。Morph 没有调用 goutils 的方法。移除它还可以去掉经该包引入的 decimal。

- **改动小，兼容成本中等。** 内部统一使用 `map[string]any`，复用现有 `cloneAnyMap`，保留 uniai 自有类型的处理。复制后才能写入 instructions 和 store，不能改动调用方的 map。
- **验收。** 临时覆盖同步调整了 [Codex 测试](../../providers/codex/client_test.go) 的输入和类型断言，5 个 `TestPrepareCodexRequest` 用例通过。旧版嵌入调用方仍可能通过 any 传入具名 map。直接删除类型分支会静默丢弃其选项。发布前核对使用方，验证自定义参数、空值、调用后原值不变和最终请求内容。需要继续接受旧类型时保留依赖。

### 3. 仅在有部署需求时拆分功能

- [Chroma](../../internal/clifmt/syntax.go) 只有一个导入文件。无终端的部署可用纯文本实现替代 `highlightCode`。保留制表符展开、代码框、行号和 diff 可读性。仅增加运行时开关无法消除静态导入。
- Lark 连接（`internal/channelruntime/lark/websocket.go`）和事件转换（`internal/channelruntime/lark/event_normalize.go`）是 SDK 的两个入口（已移除，见文首更新）。去掉它们能少编译 146 个包，实际少约 2 MiB。若提供可选构建，应让被禁用的命令明确报错，并验证默认构建的重连与事件解析。自行维护长连接协议成本高。
- [INI](../../internal/configutil/expand.go) 虽只注册一次，但已有[密钥引用展开测试](../../internal/configutil/expand_test.go)。只有决定停止支持该格式后才值得移除。

### 4. 保留成熟实现，减少重复工作

C 分支 `319fb31c6` 的 `c/src/collections.c` 处理数组扩容和映射，Go 已有 slice 和 map。[排期解析](../../internal/cron/schedule.go) 也已由项目自己实现。C 分支仍使用 SQLite、QuickJS 和 libyaml。评估依赖时应区分内部数据转换、通用格式解析和需要长期跟踪的外部协议。

- **配置和 CLI。** Viper 涉及 71 个文件，Cobra 涉及 41 个文件。替换需要覆盖环境变量、命令参数、配置文件、默认值和优先级。仅重写 [MCP 配置转换](../../internal/mcphost/config.go) 无法移除 cast，Viper 也使用它。
- **看似重复的依赖。** Viper 引入新版 YAML 路径，uniai 引入旧路径。uniai 还使用 coder/websocket，Morph 和 Lark 使用 gorilla/websocket。先协调上游，再考虑统一类型。仅为减少清单条目改写 21 个 WebSocket 调用文件没有直接收益。
- **小 API 也可能承担复杂行为。** [行差异](../../internal/clifmt/diff.go) 使用 DiffMain 和 DiffCleanupSemantic。[Grok 用量](../../internal/coderusage/grok_dashboard_unix.go) 需要 PTY 和终端屏幕模拟。自行替代需要覆盖大输入、控制序列和宽字符。现阶段均保留。
- **云服务与数据。** AWS 配置包由 [Bedrock](../../providers/uniai/bedrock_credentials.go) 和 [Secrets Manager](../../internal/secref/aws.go) 共用。只移除 Secrets Manager 会少一个模块，凭据链仍存在。保留 SDK、SQLite、系统密钥库、密码学和 JS 引擎。

## 复核方法

从仓库根目录运行以下命令。若工作区有临时生成的 Go 文件，应先确认它们不属于 `./...` 的扫描范围。

```sh
export CGO_ENABLED=0
out=$(mktemp -d)
go mod edit -json > "$out/modules.json"
go list -mod=readonly -deps -json ./cmd/mistermorph > "$out/packages.json"
go list -mod=readonly -deps -test -f '{{if .Module}}{{.Module.Path}}{{end}}' ./... | sort -u > "$out/tests.txt"
go build -mod=readonly -ldflags="-s -w" -o "$out/morph" ./cmd/mistermorph
go version -m "$out/morph" > "$out/build.txt"
wc -c "$out/morph"
```

按包的 Module.Path 去重并排除主模块、标准库和空行。每个候选从 CLI 入口重新遍历 Imports，只跳过主模块直接指向候选的边，比较前后可达集合。要复核体积变化，按试验表单独修改临时副本，用相同参数重新编译，比较文件长度和构建信息中的 dep 列表。临时覆盖文件未入库。

## 直接依赖明细

按根模块清单顺序排列。文件数只统计该构建读取的 Morph 源文件。API 示例取自 Go AST 中的包限定名，包含函数、类型和常量，未计入实例方法。SQLite 通过空白导入注册。末列之前的数字为单独移除该模块的所有 Morph 直接导入后，包图中不再可达的第三方包数和模块数。未计替代实现带来的依赖，各行不能相加。点击文件数查看一处调用。

| 模块 | 文件 | API 示例 | 减少包 / 模块 | 建议及用途 |
| --- | ---: | --- | ---: | --- |
| `charm.land/bubbles/v2` | [3](../../cmd/mistermorph/chatcmd/bubble.go) | `Model`、`Blink`、`New` | 8 / 2 | 保留，输入框、按键绑定和光标 |
| `charm.land/bubbletea/v2` | [15](../../cmd/mistermorph/chatcmd/agent_inspect_view.go) | `Cmd`、`Msg`、`Batch` | 0 / 0 | 保留，事件循环和键盘交互 |
| `charm.land/lipgloss/v2` | [2](../../cmd/mistermorph/chatcmd/bubble.go) | `Color`、`NewStyle`、`AdaptiveColor` | 1 / 0 | 保留，样式和布局，Bubbles 也依赖它 |
| `github.com/MoeForge/moejs` | [2](../../internal/codemode/run.go) | `Value`、`Realm`、`Runtime` | 9 / 2 | 保留，插件与代码工具共用 JS 运行时 |
| `github.com/alecthomas/chroma/v2` | [1](../../internal/clifmt/syntax.go) | `Fallback`、`Get`、`StyleEntry` | 9 / 2 | 可选，关闭终端语法高亮 |
| `github.com/aws/aws-sdk-go-v2` | [3](../../internal/secref/aws.go) | `DefaultRetryables`、`FalseTernary`、`UnknownTernary` | 0 / 0 | 保留，AWS 客户端和错误处理 |
| `github.com/aws/aws-sdk-go-v2/config` | [2](../../internal/secref/aws.go) | `LoadDefaultConfig`、`LoadOptions`、`WithRegion` | 41 / 9 | 保留，Bedrock 与 Secrets Manager 共用凭据链 |
| `github.com/aws/aws-sdk-go-v2/credentials` | [1](../../providers/uniai/bedrock_credentials.go) | `NewStaticCredentialsProvider` | 0 / 0 | 保留，静态凭据与配置加载 |
| `github.com/aws/aws-sdk-go-v2/service/secretsmanager` | [1](../../internal/secref/aws.go) | `GetSecretValueInput`、`GetSecretValueOutput`、`NewFromConfig` | 6 / 1 | 保留，单独移除会取消 AWS 密钥读取 |
| `github.com/aws/smithy-go` | [2](../../providers/uniai/param_heal.go) | `APIError`、`GenericAPIError`、`RequestSendError` | 0 / 0 | 保留，识别错误类型和重试条件 |
| `github.com/charmbracelet/x/ansi` | [8](../../cmd/mistermorph/chatcmd/agent_inspect_view.go) | `StringWidth`、`Hardwrap`、`Truncate` | 0 / 0 | 保留，ANSI 转义及宽度计算 |
| `github.com/clipperhouse/uax29/v2` | [1](../../cmd/mistermorph/consolecmd/message_react_tool.go) | `FromString` | 0 / 0 | 保留，表情按字素切分 |
| `github.com/creack/pty` | [1](../../internal/coderusage/grok_dashboard_unix.go) | `StartWithSize`、`Winsize` | 1 / 1 | 保留，Grok 仪表盘伪终端 |
| `github.com/ebitengine/purego` | [0](../../internal/systemproxy/proxy_darwin.go) | `Dlopen`（Darwin） | 0 / 0 | 保留，macOS 系统代理 |
| `github.com/go-viper/encoding/ini` | [1](../../internal/configutil/expand.go) | `Codec` | 2 / 2 | 可选，决定是否继续支持 INI |
| `github.com/google/jsonschema-go` | [3](../../agent/tool_hooks.go) | `Schema`、`Resolved` | 0 / 0 | 保留，工具模式解析，MCP 也依赖它 |
| `github.com/google/uuid` | [57](../../cmd/mistermorph/chatcmd/session.go) | `NewString`、`Parse`、`NewV7` | 0 / 0 | 保留，涉及多种 UUID 和持久化 ID |
| `github.com/gorilla/websocket` | [21](../../cmd/mistermorph/chatcmd/remote_stream.go) | `Conn`、`CloseGoingAway`、`CloseNormalClosure` | 0 / 0 | 保留，Console 和 Relay 等共用 |
| `github.com/hashicorp/yamux` | [3](../../internal/relaytunnel/client.go) | `ErrSessionShutdown`、`Client`、`Config` | 1 / 1 | 保留，现有 Relay 流复用 |
| `github.com/hinshun/vt10x` | [1](../../internal/coderusage/grok_dashboard_unix.go) | `New`、`WithSize` | 1 / 1 | 保留，解析 Grok 终端屏幕 |
| `github.com/larksuite/oapi-sdk-go/v3` | 2（`internal/channelruntime/lark/event_normalize.go`，已移除） | `StringValue`、`P2MessageReceiveV1`、`EventDispatcher` | 146 / 2 | 可选，Lark 长连接 |
| `github.com/lyricat/goutils` | [2](../../providers/codex/client.go) | `JSONMap` | 2 / 2 | 优先，统一参数类型 |
| `github.com/mattn/go-runewidth` | [2](../../internal/clifmt/diff.go) | `RuneWidth`、`StringWidth` | 0 / 0 | 保留，宽字符和表格对齐 |
| `github.com/modelcontextprotocol/go-sdk` | [3](../../internal/mcphost/host.go) | `ClientSession`、`Transport`、`Error` | 27 / 6 | 保留，协议协商、传输与工具会话 |
| `github.com/nickalie/go-webpbin` | [1](../../internal/channelruntime/telegram/webp_encode.go) | `Encode` | 2 / 2 | 优先，复用本地编码路径 |
| `github.com/openai/openai-go/v3` | [1](../../providers/uniai/param_heal.go) | `Error` | 0 / 0 | 保留，错误分类，uniai 也使用 |
| `github.com/quailyquaily/uniai` | [23](../../internal/agentsettings/connection.go) | `PricingCatalog`、`Credential`、`JSONMap` | 86 / 6 | 保留，模型调用和定价 |
| `github.com/sergi/go-diff` | [1](../../internal/clifmt/diff.go) | `DiffDelete`、`DiffEqual`、`DiffInsert` | 1 / 1 | 保留，行级差异与语义清理 |
| `github.com/spf13/cast` | [1](../../internal/mcphost/config.go) | `ToString`、`ToBool`、`ToStringMapString` | 0 / 0 | 保留，MCP 配置转换，Viper 也使用 |
| `github.com/spf13/cobra` | [41](../../cmd/mistermorph/auth_codex.go) | `Command`、`ExactArgs`、`MaximumNArgs` | 1 / 1 | 保留，CLI 命令树 |
| `github.com/spf13/pflag` | [2](../../cmd/mistermorph/chatcmd/connection.go) | `Flag` | 0 / 0 | 保留，Cobra 和 Viper 共用 |
| `github.com/spf13/viper` | [71](../../cmd/mistermorph/accountdmcmd/awareness.go) | `Viper`、`GetViper`、`GetString` | 30 / 9 | 保留，配置加载和参数绑定 |
| `github.com/yuin/goldmark` | [2](../../internal/clifmt/markdown.go) | `Node`、`BufWriter`、`WalkContinue` | 9 / 1 | 保留，Markdown 和表格渲染 |
| `github.com/zalando/go-keyring` | [2](../../internal/secref/os_store_keyring.go) | `ErrNotFound`、`Delete`、`Get` | 3 / 2 | 保留，系统密钥存储 |
| `golang.org/x/crypto` | [3](../../cmd/mistermorph/consolecmd/auth.go) | `PointSize`、`X25519`、`Basepoint` | 3 / 1 | 保留，密码验证和密钥交换 |
| `golang.org/x/image` | [3](../../cmd/mistermorph/consolecmd/pwa.go) | `CatmullRom`、`DecodeConfig`、`Draw` | 6 / 1 | 保留，图片缩放和 WebP 解码 |
| `golang.org/x/net` | [5](../../internal/plugins/canvas_viewport.go) | `Node`、`ElementNode`、`TextNode` | 2 / 0 | 保留，HTML 解析 |
| `golang.org/x/sync` | [4](../../cmd/mistermorph/consolecmd/away_recap.go) | `Group`、`Result` | 1 / 0 | 保留，重复请求合并 |
| `golang.org/x/sys` | [6](../../internal/codersessions/cwd_bind_unix.go) | `EINTR`、`Stat_t`、`EAGAIN` | 0 / 0 | 保留，文件锁和系统调用 |
| `golang.org/x/term` | [9](../../cmd/mistermorph/chatcmd/tui_activity.go) | `IsTerminal`、`GetSize`、`MakeRaw` | 1 / 1 | 保留，终端状态切换 |
| `gopkg.in/yaml.v3` | [43](../../cmd/mistermorph/auth_codex.go) | `Node`、`MappingNode`、`ScalarNode` | 0 / 0 | 保留，YAML 节点和别名处理 |
| `modernc.org/sqlite` | [2](../../internal/dbmetrics/dbmetrics.go) | 空白导入 | 10 / 6 | 保留，纯 Go SQLite 驱动注册 |
| `mvdan.cc/sh/v3` | [1](../../internal/plugins/hook_redact.go) | `Node`、`Word`、`Assign` | 2 / 1 | 保留，Shell 语法解析和脱敏 |

## 传递依赖明细

每个进入构建的间接模块只列一次。存在多个上游时优先展示直接依赖，再按模块路径排序选取一个。表中上游表示其包直接导入了右列模块中的包。完整版本见 [go.mod](../../go.mod)。

| 上游模块 | 引入的间接模块 |
| --- | --- |
| `charm.land/bubbles/v2` | `github.com/atotto/clipboard`、`github.com/rivo/uniseg` |
| `charm.land/bubbletea/v2` | `github.com/charmbracelet/colorprofile`、`github.com/charmbracelet/ultraviolet`、`github.com/charmbracelet/x/term`、`github.com/lucasb-eyer/go-colorful`、`github.com/muesli/cancelreader` |
| `charm.land/lipgloss/v2` | `github.com/clipperhouse/displaywidth` |
| `github.com/Azure/azure-sdk-for-go/sdk/azcore` | `github.com/Azure/azure-sdk-for-go/sdk/internal` |
| `github.com/MoeForge/moejs` | `github.com/MoeForge/moego` |
| `github.com/alecthomas/chroma/v2` | `github.com/dlclark/regexp2/v2` |
| `github.com/aws/aws-sdk-go-v2/config` | `github.com/aws/aws-sdk-go-v2/feature/ec2/imds`、`github.com/aws/aws-sdk-go-v2/service/signin`、`github.com/aws/aws-sdk-go-v2/service/sso`、`github.com/aws/aws-sdk-go-v2/service/ssooidc`、`github.com/aws/aws-sdk-go-v2/service/sts` |
| `github.com/aws/aws-sdk-go-v2/service/bedrockruntime` | `github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream` |
| `github.com/aws/aws-sdk-go-v2/service/secretsmanager` | `github.com/aws/aws-sdk-go-v2/internal/configsources`、`github.com/aws/aws-sdk-go-v2/internal/endpoints/v2` |
| `github.com/aws/aws-sdk-go-v2/service/sts` | `github.com/aws/aws-sdk-go-v2/internal/v4a`、`github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding`、`github.com/aws/aws-sdk-go-v2/service/internal/presigned-url` |
| `github.com/charmbracelet/colorprofile` | `github.com/xo/terminfo` |
| `github.com/charmbracelet/ultraviolet` | `github.com/charmbracelet/x/termios`、`github.com/charmbracelet/x/windows` |
| `github.com/charmbracelet/x/ansi` | `github.com/bits-and-blooms/bitset` |
| `github.com/go-viper/encoding/ini` | `gopkg.in/ini.v1` |
| `github.com/larksuite/oapi-sdk-go/v3` | `github.com/gogo/protobuf` |
| `github.com/lyricat/goutils` | `github.com/shopspring/decimal` |
| `github.com/modelcontextprotocol/go-sdk` | `github.com/segmentio/encoding`、`github.com/yosida95/uritemplate/v3`、`golang.org/x/oauth2`、`golang.org/x/time` |
| `github.com/nickalie/go-webpbin` | `github.com/nickalie/go-binwrapper` |
| `github.com/openai/openai-go/v3` | `github.com/Azure/azure-sdk-for-go/sdk/azcore`、`github.com/tidwall/gjson`、`github.com/tidwall/sjson` |
| `github.com/quailyquaily/uniai` | `github.com/aws/aws-sdk-go-v2/service/bedrockruntime`、`github.com/coder/websocket` |
| `github.com/sagikazarmark/locafero` | `github.com/sourcegraph/conc` |
| `github.com/segmentio/encoding` | `github.com/segmentio/asm` |
| `github.com/spf13/viper` | `github.com/fsnotify/fsnotify`、`github.com/go-viper/mapstructure/v2`、`github.com/pelletier/go-toml/v2`、`github.com/sagikazarmark/locafero`、`github.com/spf13/afero`、`github.com/subosito/gotenv`、`go.yaml.in/yaml/v3` |
| `github.com/tidwall/gjson` | `github.com/tidwall/match`、`github.com/tidwall/pretty` |
| `github.com/zalando/go-keyring` | `github.com/godbus/dbus/v5` |
| `golang.org/x/net` | `golang.org/x/text` |
| `modernc.org/libc` | `github.com/dustin/go-humanize`、`modernc.org/mathutil`、`modernc.org/memory` |
| `modernc.org/mathutil` | `github.com/remyoudompheng/bigfft` |
| `modernc.org/sqlite` | `modernc.org/libc` |
