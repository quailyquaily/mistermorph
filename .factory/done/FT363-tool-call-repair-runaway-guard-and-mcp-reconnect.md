---
branch: factory/FT363-tool-call-repair-runaway-guard-and-mcp-reconnect
round: 4
---
# Engine & MCP self-healing: zero-LLM tool-call schema repair, streaming runaway detector, normalized loop guard, active-wait clock, and MCP reconnect

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

1. **Avoidable tool-call failures burn LLM retry turns.** Open-weights and gateway-proxied models frequently emit minor tool-name aliases (e.g. `Read` / `open_file` for `read_file`, `exec` / `run_command` / `shell` for `bash`, `fetch` for `url_fetch`, `default_api:bash` namespace prefixes), parameter-key aliases (`command`/`script` for `cmd`, `file_path`/`filename`/`file` for `path`), double-encoded or slightly malformed JSON arguments, or stringified primitives (`"60"` instead of `60`, `"true"` instead of `true`, `null` on optional fields) that fail Go / MCP JSON-Schema validation (`internal/mcphost/tool_adapter.go:57-70`).
2. **Runaway periodic tool-argument streaming wastes minutes and tokens.** When a model gets stuck repeating a token cycle inside streaming tool-call JSON arguments, Morph waits until `max_tokens` or `request_timeout` (`90s`-`600s`) instead of cutting the degenerate stream early.
3. **`tool_loop_guard` (`agent/tool_loop_guard.go`) can false-positive or miss loops due to dynamic timestamps.** JSON tool observations carrying `*Ms`, `*At`, `timestamp`, or `duration` fields look non-identical across identical failed polls, while identical normalized outputs should be compared cleanly.
4. **Human think-time burns task and tool execution deadlines.** While Guard `pending` approvals exit the lease cleanly, `ask_user` (`internal/channelruntime/taskruntime/ask_user.go:200-235`), interactive coder permission/question prompts (`coder_sessions.go:26-40`, `coder_topic.go:506-520`), and `elevated` password prompts (`tools/builtin/bash.go:134-166`) block *inside* `tool.Execute` while the task's `ctx` timeout (`60m`) and `ToolCallTimeout` (`agent/engine_loop.go:764-769`) keep ticking.
5. **Dead MCP stdio/HTTP sessions never recover mid-runtime (`internal/mcphost/host.go`, `tool_adapter.go`).** Static `mcp.servers` capture a single `*mcp.ClientSession` pointer at startup (`host.go:52-146`). If a stdio MCP child process crashes or an HTTP MCP session drops, every subsequent `CallTool` fails permanently until runtime reload; even plugin MCP servers (`internal/plugins/mcp.go:416-470`) only `Ping` before a run starts, not when a session dies mid-run.

### Required behaviour

#### 1. Zero-LLM deterministic tool-call & MCP input repair (`agent/tool_repair.go`, `tools/`, `internal/mcphost/`)

- **Tool name normalization & alias resolution** (applied only when exact `registry.Get(name)` misses, before returning "unknown tool"):
  1. Strip tool namespace prefixes matching `^[A-Za-z0-9_-]+(?:[:.][A-Za-z0-9_-]+)*[:.]([A-Za-z0-9_-]+)$` (e.g. `functions.bash`, `default_api:read_file`), taking care not to strip valid registered MCP names if an exact or normalized match exists in `registry`.
  2. Case- and punctuation-insensitive match (`lowercase`, strip `[-_]`) against registered tools in `registry`.
  3. Built-in alias table (resolved **only** if the target canonical tool is currently registered in `registry`, so disabled/withheld tools are never conjured):
     - `read_file` <- `read`, `open_file`, `view_file`, `get_file`, `cat`
     - `write_file` <- `write`, `create_file`, `save_file`, `overwrite_file`
     - `bash` <- `shell`, `terminal`, `exec`, `execute`, `run_command`, `bash_command`, `run_bash`, `run_shell`, `run_terminal_command`
     - `url_fetch` <- `web_fetch`, `fetch`, `fetch_url`, `http_request`
     - `web_search` <- `search_web`, `internet_search`, `google_search`
     - `job_manage` <- `todo_update` (preserving existing `registry.go` alias)
- **Malformed JSON argument recovery** (when `json.Unmarshal` of raw tool arguments fails):
  - Empty/whitespace -> `{}`; unwrap double-encoded JSON strings (`"{\"cmd\":\"ls\"}"`); strip surrounding ` ```json ... ``` ` fences; escape raw control bytes (`< 0x20`: `\n`, `\r`, `\t`) inside JSON string literals; trim excess trailing `}` or append up to 2 missing closing `}` when truncated cleanly after a complete value outside a string. Reject `__proto__`, `constructor`, `prototype` keys.
- **Schema-driven parameter healing (`HealToolParams(schemaJSON, params)`)** applied to both built-in `tools.Tool` (`ParameterSchema()`) and MCP `ToolAdapter` (`mcp.Tool.InputSchema`):
  1. **Key aliasing** (only when the canonical schema property exists, is absent from `params`, and an alias key is present):
     - `path` <-> `file_path`, `filepath`, `file`, `filename`, `target_file`, `target_path`
     - `cmd` <-> `command`, `shell_command`, `bash_command`, `script`
     - `cwd` <- `working_directory`, `workdir`, `dir`, `directory`
     - `timeout_seconds` <- `timeout` (converting `timeout_ms` -> `timeout_seconds / 1000.0` when `timeout_seconds` is expected)
     - `start_line` <- `offset`, `from_line`; `end_line` <- `to_line`
     - `content` <- `contents`, `text`, `body`
     - `url` <- `uri`, `link`
     - `query` <- `q`, `search_query`, `keyword`
  2. **Null stripping & type coercion** (recursively following `properties`, `items`, `anyOf`/`oneOf`):
     - Delete `nil` (`null`) entries for non-`required` properties whose schema does not allow `"null"`.
     - Coerce string -> `integer`/`number` (`"60"` -> `60`, rejecting fractional strings for `integer`), string -> `boolean` (`"true"|"false"|"1"|"0"|"yes"|"no"`, case-insensitive), string starting with `[` or `{` -> `array`/`object` when valid JSON, `number`/`boolean` -> `string`, and case-insensitive `enum` value matching (`"OVERWRITE"` -> `"overwrite"`).
  - Never mutate/log raw secrets inappropriately; pass the healed `params` and resolved canonical tool name into `guardPreCheck`, `runBeforeToolHooks`, and `tool.Execute` so Guard policies evaluate the exact canonical tool and healed arguments!

#### 2. Runaway streaming tool-input detector (`agent/runaway_stream.go` or `providers/uniai/`)

- Where tool-call argument deltas stream (`OnStream` / provider stream accumulator before `Chat` returns):
  - Track each in-flight tool call's argument buffer. Every `1024` newly appended bytes once buffer length `>= 16384`, check the trailing `16384`-byte window for exact periodic repetition across periods `p = 1 .. 256` (`buf[i] == buf[i-p]` for all `i` in `[p, 16384)`).
  - On detection, cancel that single in-flight LLM stream attempt immediately instead of waiting for `max_tokens` / `request_timeout`, surface a structured recoverable parse/format retry message to the step loop (`"Tool call arguments entered a repeating loop (<sample>) and were cut off; reissue the tool call concisely."`) counting against `ParseRetries` rather than aborting the whole task!

#### 3. Timestamp-normalized repeat-call signature in `agent/tool_loop_guard.go`

- When computing output hashes/equality for `identicalOutputRunsBeforeBlock` in `agent/tool_loop_guard.go`:
  - Normalize JSON object outputs (recursively or top-level + 1 level) by stripping volatile timing keys (`*Ms`, `*At`, `*_at`, `*_ms`, `timestamp`, `duration`, `elapsed`) and RFC3339 / Unix-ms operational envelope lines before comparing consecutive outputs, while leaving genuine domain changes intact.

#### 4. Active-time clock (`userwait`) pausing task & tool deadlines during human prompts (`internal/userwait/`, `agent/`, `internal/runtimecontrol/`, `internal/channelruntime/taskruntime/`, `internal/elevate/`)

- Introduce a lightweight thread-safe `userwait.Tracker` attached to the task/run `context.Context` (`userwait.WithTracker(ctx)`):
  - `BeginWait() (end func())` reference-counts active human-input waits (`open++` / `open--` with `sync.Once` on `end`) and tracks total elapsed human-wait duration.
  - Wrap human-wait sites with `defer userwait.Begin(ctx)()`:
    1. `ask_user` (`internal/channelruntime/taskruntime/ask_user.go`)
    2. Interactive `coder` permission/question prompts (`coder_sessions.go` & `coder_topic.go`)
    3. `elevated` password approval sessions (`internal/elevate` / `tools/builtin/bash.go` & `powershell.go`)
    4. `morph run --interactive` Ctrl-C stdin prompt (`cmd/mistermorph/runcmd/run.go`)
  - Replace fixed `context.WithTimeout` task lease & `ToolCallTimeout` timers with an active-time deadline context (`userwait.WithActiveTimeout(parentCtx, timeout)`) whose timer automatically extends/re-arms by any `userwait` duration accrued while the timer was armed (and pauses firing while `tracker.Waiting() == true`, while **still honoring explicit parent cancellation `/stop` immediately**!).

#### 5. Mid-run MCP session reconnect (`internal/mcphost/`, `internal/plugins/mcp.go`)

- Refactor `mcphost.ToolAdapter` (`internal/mcphost/tool_adapter.go`) to hold a session provider / reconnectable server handle rather than an immutable `*mcp.ClientSession` pointer:
  - When `CallTool` fails with a transport/connection-closed/EOF/broken-pipe error (and `ctx.Err() == nil`), serialize reconnect per server under a mutex (`Ping` existing session first in case a sibling goroutine already reconnected; otherwise close dead session, re-dial stdio/HTTP with connect timeout, swap session, and retry `CallTool` **at most once** when safe / idempotent transport failure occurred before request dispatch or stdio EOF).
  - Apply the same mid-run dead-session recovery to plugin MCP servers (`internal/plugins/mcp.go`).

### Scope guard

- Do not bypass Guard pre-checks or tool hooks: canonicalized tool names and healed params must always pass through `guardPreCheck` and `BeforeToolUse` hooks.
- Do not auto-retry non-transport MCP tool execution errors (`res.IsError == true` returned cleanly by a live MCP server is a tool error, not a transport disconnect).

### Acceptance

- [ ] Tool name aliases, namespace prefixes, malformed/double-encoded JSON args, key aliases, `null` optional fields, and string/number/bool/enum mismatches are deterministically repaired for both built-in tools and MCP tools, and Guard checks the canonicalized call.
- [ ] A streaming tool-call argument entering a `1..256`-byte periodic loop over `16 KiB` is cut off immediately and converted into a recoverable step-loop format retry instead of timing out or crashing the run.
- [ ] `tool_loop_guard` detects identical repeated tool outputs even when JSON responses contain changing `*At` / `*Ms` / `timestamp` fields, without flagging polling calls whose non-timestamp payload changes.
- [ ] Waiting on `ask_user`, coder interactive prompts, or `elevated` password prompts does not consume the task's active execution timeout or `ToolCallTimeout`, while explicit `/stop` cancellation still aborts immediately.
- [ ] Killing an MCP stdio child process between tool calls automatically respawns/reconnects the MCP session on the next tool call and succeeds without restarting `morph`.
- [ ] Unit tests cover all five mechanisms; `gofmt`, `go vet ./...`, and `go test ./...` pass.

## factory · plan · 2026-12-27 01:58
Behaviour: (1) Unknown tool -> strip namespace / case-punct-insensitive / alias table only if canonical registered; malformed JSON recovered (empty, double-encoded, fences, control bytes, trailing/missing braces up to 2, reject __proto__/constructor/prototype); HealToolParams key aliases, null-strip non-required, string<->number/bool/array/object/enum coercion per schema recursively; canonical+healed passed to guard/hooks/Execute for builtin+MCP. (2) Streaming tool args >=16384, every 1024 bytes check trailing 16384 for period 1..256; on hit cancel that stream attempt, recoverable ParseRetries message. (3) Loop guard strips volatile timing keys before identical-output compare. (4) userwait.Tracker via context, BeginWait refcount+Once, WithActiveTimeout pauses while waiting, parent cancel immediate; wrap ask_user, coder prompts, elevated pw, morph run interactive. (5) MCP adapter holds provider; transport error -> serialized reconnect (ping first, close, redial, swap), retry at most once; no retry on IsError; same for plugin MCP.
Design: agent/tool_repair.go owns name/JSON/Heal; mcphost reconnectable handle mutex per server; internal/userwait standalone; runaway detector wired where tool arg deltas accumulate -> parse retry.
Scope: no Guard bypass, no config keys, no Console. Decisions: healing only when canonical prop exists/absent; enum case-insensitive; timeout_ms only if timeout_seconds expected.
Checking: unit tests all five; gofmt/vet/go test.

## factory · 2026-12-27 01:58
Built on factory/FT363-tool-call-repair-runaway-guard-and-mcp-reconnect (3230ed540, fc17ab5dc, a8dde1296): zero-LLM tool name/JSON/schema repair wired before guard/hooks/Execute (exact Registry.Get hit preserved, e.g. todo_update; bidirectional query/q where schema declares only one); streaming runaway detector cancelling single attempt into ParseRetries with tools kept enabled; timestamp-normalized loop guard; internal/userwait active-time clock wired into task/tool timeouts, ask_user, coder prompts, elevated prompts, morph run Ctrl-C; reconnectable MCP serverHandle in mcphost and plugins (ping-first, single retry on transport errors only, never IsError). No installs. Tests: manager-verified  passes in throwaway HOME. Not checked live: Windows UAC / macOS osascript elevation dialogs (build/vet/unit only).

## factory · review · 2026-12-27 02:03
head: a8dde12967899ab9ea5d3518c6c92b1c50531114
verdict: fix
fix:
- [P1] internal/mcphost/session_handle.go:173-177, internal/mcphost/tool_adapter.go:59-62: after a failed redial the old session is already cleared, so later calls on the same adapter return "not connected" forever even after the server recovers and cannot trigger reconnect again; an unclosed handle must be allowed to reconnect on a later independent call (still at most one retry per call).
- [P1] tools/builtin/bash.go:161, tools/builtin/powershell.go:126: the external askpass and Windows UAC paths count the whole elevated command execution as user wait, so task/tool timers stay paused for the command runtime even after instant approval or with no password prompt; only time actually waiting for the user may be excluded from the execution budget.
- [P1] agent/tool_repair.go:135-145, agent/tool_search.go:225-230: namespace stripping can call the wrong tool, e.g. with `mcp_srv__files.write` and `write_file` registered, `functions.mcp_srv__files.write` reduces to `write` and maps to local `write_file`; with tool search a hidden full registered name can also be shadowed by a visible alias; full registered names and provider-prefix-stripped full names must win before alias/visibility shortcuts so the call target never changes.
notes:
- [P2] internal/mcphost/session_handle.go:280-298: substring transport-error matching can misclassify a JSON-RPC business error such as "unexpected EOF while parsing input" as a disconnect and re-execute the call; explicit protocol/business errors should be excluded first (tests cover IsError only).
- [P2] agent/runaway_stream.go:115-119: a single delta spanning multiple checkpoints is only checked at the delta end, so an early qualifying 16KiB window can be missed; each crossed 1024-byte checkpoint should be checked.
- [P2] internal/userwait/userwait.go:180-182,264-265: if the parent is already cancelled when AfterFunc is registered, the callback can run before stopParent is assigned; the unsynchronised assignment races with finish() reading/clearing it under lock (parent-cancel test cancels only after construction).
- [P2] agent/tool_repair.go:1103-1106,909-910: with multiple object branches in nested oneOf/anyOf, picking the first object branch by type alone can choose wrong, e.g. first branch requires path, second requires integer limit, input {"limit":"5"} then misses integer coercion.
- [P3] agent/tool_loop_guard.go:223-226,246-247: duration/timestamp are stripped at every level, so media duration or event time that is itself the query result changing is judged identical output; no test covers that field-semantics conflict.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed (exit 0) in throwaway HOME with manager TMPDIR. No installs. Not checked live: Windows UAC, macOS elevation dialogs, external askpass, real LLM streams, external MCP servers; race detector not run.

## factory · 2026-12-27 12:01
Fix round 2 built on factory/FT363-tool-call-repair-runaway-guard-and-mcp-reconnect (8b9d68891, bd3c4f4f5, db75c81ef): MCP handle after failed redial now (nil,nil) so a later independent call reconnects (closed handles still fail, at most one reconnect/retry per call), with JSON-RPC protocol errors excluded from transport-error classification; elevated bash/powershell userwait now covers only the askpass/UAC prompt (FIFO-signaling askpass wrapper, Start-Process separated from WaitForExit with loopback handshake, per-prompt Approval deadline cap, shell timeouts via WithActiveTimeout) not whole command execution; tool resolution order is exact full name > provider-prefix-stripped exact full name (never stripping into/past mcp_* / *__ segments) > case/punct-folded registered > alias, hidden full names never shadowed by visible aliases, plus union object-branch affinity scoring; runaway detector checks every crossed 1024-byte checkpoint; userwait stopParent assignment synchronized under lock. No new plan: design held, findings were isolated root-cause fixes. No installs. Tests: manager-verified `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes in throwaway HOME (exit 0); coder also ran race tests on touched packages and Windows cross-compile test builds. Not checked live: Windows UAC secure-desktop dialog, macOS elevation dialogs, external askpass GUI, real LLM streams, external MCP servers (unit/cross-compile/handshake simulation only).

## factory · review · 2026-12-27 12:56
head: db75c81efa7938f9310b58353f4e1e67debd451a
verdict: fix
fix:
- [P1] agent/context_compaction_engine.go:239-258, providers/codex/client.go:64-66: when the caller provides no OnStream the engine installs no runaway detector, but morph run takes that path while the Codex provider then enables streaming itself, so degenerate tool-arg streams run to max_tokens/timeout instead of being cut early; every streaming request that actually receives tool-argument deltas must pass through the detector regardless of caller OnStream subscription (the post-hoc check at line 274 cannot cancel the stream).
- [P1] internal/mcphost/tool_adapter.go:75-79, internal/mcphost/session_handle.go:291-325: an HTTP MCP call that already executed server-side but whose response is lost (EOF/connection reset before the reply) is reconnected and re-executed, risking duplicate non-idempotent effects; Ping proves only current liveness, not that the first call did not run. Distinguish reconnect from call replay: retry a CallTool only when it is provably safe to replay (failure before dispatch), per the item scope guard.
notes:
- [P2] agent/tool_repair.go:734-745: requested path/file_path and cmd/command aliases were bidirectionally specified, but healing converts only toward path/cmd; MCP schemas requiring file_path/command still miss required params when the model sends path/cmd. Support the reverse when the target property exists and is unambiguous.
- [P2] agent/tool_repair.go:1125-1132: null-stripping also deletes nulls inside undeclared open-object fields, e.g. {"patch":{"nickname":null}} becomes {"patch":{}} and loses meant-to-clear semantics; strip null only for schema-declared optional fields that disallow null.
- [P2] agent/tool_loop_guard.go:190-206: JSON outputs with a standalone RFC3339/Unix-ms timestamp prefix line return raw unnormalized text, so identical polls can still bypass the identical-output guard; the requested envelope-line normalization should apply there too.
- [P3] agent/tool_loop_guard.go:223-226,246-247: duration/timestamp are still stripped at every level, so media duration or event time that is itself the result can be judged identical output; field-semantics heuristic limit, unchanged from round 1.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes in the review worktree (coder and manager re-run, throwaway HOME, exit 0); coder also ran userwait -race -count=3 and Windows/Darwin cross vet/test-compile for elevate/builtin, pass. Prior round findings verified fixed at root cause (MCP reconnect-after-failed-redial, elevated prompt-only userwait, tool-name precedence, JSON-RPC exclusion, runaway checkpoints, stopParent sync, union branch affinity; the two P1s above are new findings on paths the prior fixes did not cover). No installs. Not checked live: Windows UAC secure-desktop dialog, macOS elevation dialogs, external askpass GUI (no pwsh in env; handshake simulation/cross-compile only), real LLM streams, external MCP servers.

## factory · 2026-12-27 15:51
Fix round 3 built on factory/FT363-tool-call-repair-runaway-guard-and-mcp-reconnect (37a976ca4 merge origin/master, 15625faf3, 4a63b85af): runaway detector now installed unconditionally in chatMainAttempt regardless of caller OnStream (nil base discards events after Observe; verified codex/uniai/xaioauth/fallback preserve the wrapper; requestCheckpoint has no tools so cannot emit tool-arg deltas), with a nil-OnStream cancelling test and the local_topics fake server taught SSE-on-stream. MCP: reconnect split from replay — isReconnectableCallError heals the handle for future calls, isSafeToReplayCallError permits at most one replay only for provably pre-dispatch failures (ErrSessionMissing, or -32005 rejected-by-transport with no post-send EOF/reset/truncated-body/status causes; stdio never replays, SDK surfaces write-vs-read identically); response-lost-after-execution HTTP calls now error once (handler count == 1) and the next independent call succeeds on the healed session. P2s also fixed: unambiguous reverse file_path<-path / command<-cmd healing, null-stripping only for schema-declared optional fields disallowing null, standalone RFC3339/Unix-ms timestamp prefix-line normalization in the loop guard. No new plan: design held, findings were isolated root-cause fixes. No installs. Tests: manager-verified `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes in throwaway HOME (exit 0); coder also ran -race on touched packages. Not checked live: real LLM runaway streams under morph run, external third-party MCP servers behind proxies. Paths written outside dir during the run (recorded in outside, may belong to concurrent runs): /tmp/mt369.txt, /tmp/urltest.go.

## factory · review · 2026-12-27 16:39
head: 4a63b85af52895bdb1b695097f935cd977f63bd6
verdict: fix
fix:
- [P1] internal/mcphost/tool_adapter.go:75-83: a stdio child killed between calls still returns EOF on the next Execute after reconnecting; the existing test calls EnsureConnected first and masks the real call path. A session that died while idle must recover and succeed on the next tool call, without replaying a request whose outcome is unknown.
- [P1] internal/mcphost/session_handle.go:364-367: an HTTP/2 stream that breaks after the server executed the operation but before response headers still returns ErrRejected and is judged safe to replay, so a non-idempotent operation runs twice. Replay is allowed only when the request is provably not dispatched yet; not matching the exclusion list is not proof of safety.
notes:
- [P3] agent/tool_loop_guard.go:291-294,314-315: duration/timestamp are still stripped at every level, so media duration or event time that is itself the result can be judged identical output; unchanged from earlier rounds.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0) in the review worktree; coder also ran targeted tests with -count=2 and `go test -race -count=3 ./internal/userwait`, pass, and reproduced both P1s three times each with in-memory overlay tests (direct stdio call after idle kill returns EOF; lost-response HTTP/2 call executes twice). Manager re-ran `go test ./internal/mcphost/` — pass. Prior rounds verified fixed: MCP reconnect after failed redial, elevated prompt-only userwait, tool-name precedence, JSON-RPC exclusion, runaway checkpoints, stopParent sync, union branch affinity, and the no-OnStream runaway detector; the round-2 HTTP lost-response P1 is still broken on the HTTP/2 ErrRejected path above. No installs. Not checked live: Windows UAC, macOS elevation dialogs, external askpass GUI, real LLM streams, external MCP servers.

## factory · 2026-12-27 17:12
Fix round 4 on `factory/FT363-tool-call-repair-runaway-guard-and-mcp-reconnect` at `cfeda503`:

Resolved both Round 3 MCP P1 findings at root cause:
- Idle-killed `stdio` recovery directly on `ToolAdapter.Execute` without `EnsureConnected` and without unsafe post-dispatch replay (`internal/mcphost/session_handle.go`, `internal/mcphost/tool_adapter.go`, `internal/mcphost/host.go`): attached a background `session.Wait()` watcher (`watchSession`) that clears `s.session` as soon as an idle session disconnects, plus a pre-dispatch `sessionForCall(ctx)` wire liveness probe (`probeSessionAlive`) for `stdio` handles before `CallTool` is ever dispatched. Accounted for `go-sdk` v1.9.1 protocol `>= 2026-07-28` where `ClientSession.Ping` returns local `CodeMethodNotFound` without touching the pipe by using uncached `ClientSession.Discover` on `>= 2026-07-28` and `Ping` on `< 2026-07-28`. When a `stdio` child dies while idle (including immediately before `Execute`), `sessionForCall` reconnects via `reconnectFrom` and dispatches `CallTool` once on the fresh subprocess; mid-call `stdio` crashes after `CallTool` dispatch heal the handle without replaying the ambiguous call.
- Positive pre-dispatch replay whitelist & `httptrace.WroteRequest` boundary (`internal/mcphost/host.go`, `internal/mcphost/session_handle.go`): removed the exclusion-list heuristic on `ErrRejected` (`-32005`). Wrapped HTTP `RoundTripper` in `dispatchTrackingTransport` recording `httptrace.ClientTrace.WroteRequest` (`info.Err == nil` marks full HTTP headers + JSON-RPC body written -> `*postDispatchTransportError`, else `*preDispatchTransportError` when no response byte arrived), and restricted `isSafeToReplayCallError` strictly to provable pre-dispatch cases (`mcp.ErrSessionMissing` HTTP 404, `*net.OpError{Op: "dial"}`, or `*preDispatchTransportError`, never `*postDispatchTransportError`). HTTP/2 stream resets (`RST_STREAM` / `StreamError` / `panic(http.ErrAbortHandler)` after server handler execution before response headers) and bare `ErrRejected` errors are never replayed (`toolCalls == 1`) while healing the session for subsequent calls.
- Added direct post-kill `Execute` (single & concurrent, without `EnsureConnected`) and HTTP/2 (`EnableHTTP2 = true`, `StartTLS()`) lost-response `RST_STREAM` regression tests in `internal/mcphost/reconnect_test.go`, using portable `os.FindProcess(...).Kill()` so Windows cross-vet compiles cleanly.

Decisions: preserve `req.Body` concrete `*bytes.Reader` without wrapping by observing `httptrace.ClientTrace.WroteRequest` directly on `req.WithContext(traceCtx)`.
Installs: none.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` in throwaway `HOME` (exit 0); `GOOS=windows` and `GOOS=darwin` `go vet` on `./internal/mcphost ./internal/userwait ./internal/elevate ./tools/builtin` (pass); `go test -race -count=10 ./internal/mcphost` (pass); `go test -race -count=50 ./internal/plugins -run TestPluginMCPToolReconnectsWhenServerRestartsMidRun` (pass); `git diff --check origin/master...HEAD` (clean).
Not checked: live external third-party MCP servers behind remote HTTP/2 reverse proxies, Windows UAC / macOS GUI elevation dialogs, real LLM runaway streams.

## factory · review · 2026-12-27 17:55
head: cfeda503025178b5c60a8a31f1e93670ae2a43de
verdict: pass
notes:
- [P2] internal/mcphost/session_handle.go:388,481,502-511: a JSON-RPC business error whose message ends with ": Not Found" and contains "session" (e.g. CodeInvalidParams "delete session: Not Found") is string-matched as HTTP 404 session-missing and replayed once, so the tool handler runs twice; replay eligibility must rest on proof the request was not dispatched, not on message text (manager reproduced isSafeToReplayCallError=true for that error, false for a plain InvalidParams control). Narrow trigger, hence P2 not P1.
- [P3] agent/tool_loop_guard.go:291-294,314-315: duration/timestamp are still stripped at every level, so media duration or event time that is itself the result can be judged identical output; unchanged from earlier rounds.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0, 180 packages) in the review worktree, manager re-run in throwaway HOME; coder also ran race tests on internal/userwait and internal/mcphost and overlay reproductions: both round-3 P1s failed 3/3 on the previous head and pass on this head (idle-killed stdio succeeds on the next direct Execute without EnsureConnected; lost-response HTTP/2 and SSE calls execute exactly once). Prior rounds verified fixed at root cause (reconnect after failed redial, elevated prompt-only userwait, tool-name precedence, JSON-RPC exclusion, runaway checkpoints, stopParent sync, union branch affinity, no-OnStream runaway detector, reverse alias healing, null-strip scoping, timestamp prefix-line normalization). No installs. Not checked live: Windows UAC, macOS elevation dialogs, external askpass GUI, real LLM/Codex streams, external MCP servers behind remote proxies.

## factory · 2026-12-27 18:52
Merged into `master` at `3c6e9b1b9014905fa9a23027b76a3676adff50fe` (with post-merge HTTP MCP session-drain & SSE fake-server test commit `ab8c0957976ae85bf41416cda2ad601931821cdb`).
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT363-tool-call-repair-runaway-guard-and-mcp-reconnect` not deleted (ship has no clean action).
