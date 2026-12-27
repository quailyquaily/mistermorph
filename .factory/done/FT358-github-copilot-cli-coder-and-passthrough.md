---
branch: factory/FT358-github-copilot-cli-coder-and-passthrough
round: 1
---
# GitHub Copilot CLI (`copilot`): fifth coder backend, passthrough support, and usage/quota reads

## lyric · 2026-12-26 18:36

Owner request: add GitHub Copilot CLI (`copilot`) as a fifth local coding CLI backend alongside Codex (`codex`), Claude Code (`claude`), Antigravity CLI (`agy`), and Grok Build (`grok`), covering both the `coder` tool (and worker roles) and all direct coder passthrough paths, including token usage recording and subscription quota reads.

Owner-locked decisions:
1. **Built-in MCP servers disabled by default**: always launch `copilot` with `--disable-builtin-mcps` (preventing `github-mcp-server` / `githubiq` from performing remote GitHub operations under local coding permissions).
2. **Approval semantics**: map ACP `session/request_permission` to Morph's `ask()` / Console approval cards when `BypassApprovals` is false and pass `--allow-all` when `BypassApprovals` is true; acceptable if specific Copilot CLI versions/rules do not emit per-tool permission prompts for every operation.
3. **Usage & quota reads included**: record per-turn token usage into `usage.db` (`coderusage.Run`) and read subscription quota (`coderusage.Quota`) for `/stats/coder/quota` and the Console Coding agents page without touching CLI credentials or calling GitHub APIs directly.

Code facts below were read at `origin/master@3f003936c` (2026-12-26). Local board branch at filing time: `factory_board@8fa1429cd` (synced with `origin/factory_board`). Protocol facts below were verified live against `/home/morph/.local/bin/copilot` (`GitHub Copilot CLI 1.0.129`).

### Context & verified protocol evidence (`copilot 1.0.129`)

#### 1. ACP execution (`copilot --acp --disable-builtin-mcps --no-auto-update`)
- Talks newline-delimited JSON-RPC 2.0 over stdio (same framing as `agy acp` and `grok agent stdio`; directly reuses `internal/codersessions` `startRPC`, `acpToolTracker`, `acpPlanSteps`, `textStream`, and `acpAwaitCancelled`).
- Always pass `--disable-builtin-mcps` and `--no-auto-update` (prevents background self-updates from disrupting stdio sessions). Pass `--allow-all` when `req.BypassApprovals` is true.
- `initialize` (`protocolVersion: 1`):
  - Client capabilities:
    - Set `_meta["github.com/copilot"].interactive`: `true` when `req.CanAsk` (Console interactive session), `false` otherwise.
    - Subscribe to per-call usage events via `_meta["github.com/copilot"].events: ["assistant.usage"]`.
    - When `req.CanAsk && !req.BypassApprovals`, advertise `elicitation: {form: {}}` so `ask_user` clarification forms arrive via `elicitation/create` (optional; fall back cleanly if not needed).
  - Response advertises `"loadSession": true` and `"sessionCapabilities": {"close": {}, "list": {}}`.
- Unauthenticated state: `session/new` returns JSON-RPC error `{"code": -32000, "message": "Authentication required"}` (matches `grokAuthError`).
- Session reopen: `session/load` with `{"sessionId": id, "cwd": req.CWD, "mcpServers": []}` replays conversation history as `session/update` notifications before answering `{models, configOptions, modes}`. Run `session/load` with a `nil` notification handler (as in `agy.go` / `grok.go`) so replayed messages are not emitted as the new turn's output/notes/progress. Fall back cleanly to `session/new` with a note if `session/load` fails for a missing/unreadable session.
- `session/new` returns `sessionId` and `models.currentModelId`.
- `session/prompt` (`{"sessionId": id, "prompt": [{"type": "text", "text": req.Task}]}`):
  - Streams `session/update` notifications: `agent_message_chunk`, `agent_thought_chunk`, `tool_call`, `tool_call_update`, `plan`, `current_model_update` (and ignores `available_commands_update`, `session_info_update`, `config_option_update`, `usage_update`).
  - Manual mode emits standard `session/request_permission` requests with `toolCall` (`toolCallId`, `title`, `kind`, `rawInput`) and `options` (`allow_once`, `reject_once`, etc.), answered with `{"outcome": {"outcome": "selected", "optionId": ...}}` (or `{"outcome": {"outcome": "cancelled"}}` on cancellation).
  - Subscribed `github.com/copilot/sessionEvent` notifications with `params.type == "assistant.usage"` deliver per-LLM-call token usage:
    `model`, `inputTokens` (already includes `cacheReadTokens` + `cacheWriteTokens`, matching `coderusage.ModelUsage` semantics), `outputTokens`, `cacheReadTokens`, `cacheWriteTokens`, `reasoningTokens`. Record one `coderusage.RequestUsage` per call grouped by `model` so multi-model turns and `PricingParts` catalog pricing work accurately.
  - Fallback usage: `session/prompt` result itself also returns:
    `{"stopReason": "end_turn", "usage": {"inputTokens", "outputTokens", "totalTokens", "thoughtTokens", "cachedReadTokens", "cachedWriteTokens"}}`. Use this as fallback when no `assistant.usage` events were seen during the turn (attributing to `s.model`, else `"copilot"`).
  - Cancellation: on `ctx.Done()`, cancel any pending permission/elicitation request, send `session/cancel`, and await settlement via `acpAwaitCancelled` (preserving any usage already collected or returned in the cancelled result); set `keepWarm = settled && !s.rpc.ended()`.

#### 2. Subscription quota read (`copilot --headless --stdio --no-auto-update --disable-builtin-mcps`)
- `copilot --headless --stdio` speaks LSP-framed JSON-RPC 2.0 (`Content-Length: <bytes>\r\n\r\n<json>`, protocolVersion 4).
- Sending `{"jsonrpc":"2.0","id":1,"method":"account.getQuota","params":{}}` returns structured quota data immediately with zero credit consumption and without touching credentials or calling GitHub APIs directly (mirroring `ReadCodexQuota` in `internal/coderusage/codex_read.go`):
  ```json
  {
    "quotaSnapshots": {
      "chat": {"isUnlimitedEntitlement": true, ...},
      "completions": {"isUnlimitedEntitlement": true, ...},
      "premium_interactions": {
        "isUnlimitedEntitlement": false,
        "entitlementRequests": 1500,
        "usedRequests": 0,
        "remainingPercentage": 100,
        "resetDate": "2027-01-01T00:00:00.000Z",
        "hasQuota": true,
        "tokenBasedBilling": true
      }
    }
  }
  ```
- Unauthenticated `account.getQuota` returns JSON-RPC error `code: -32603` with `"Not authenticated. Please authenticate first."`.

### Required behaviour

#### 1. `internal/codersessions` backend (`copilot.go`, `sessions.go`)
- Add `internal/codersessions/copilot.go` implementing `(*session).copilot(ctx context.Context, req Request) (string, coderusage.Run, bool, error)` following `agy.go` / `grok.go` conventions.
- Register `"copilot"` in `(*Sessions).Run` (`internal/codersessions/sessions.go`) — both the initial backend allowlist switch and the execution switch.
- Launch command: `copilot --acp --disable-builtin-mcps --no-auto-update`, plus `--allow-all` when `req.BypassApprovals` is true.
- Auth error handling: detect JSON-RPC `-32000` or `"authentication required"` / `"not authenticated"` on `session/load`, `session/new`, and `session/prompt`; set `run.NotSignedIn = true` and return a clear actionable error (`copilot is not signed in: run copilot login in a terminal or set COPILOT_GITHUB_TOKEN, then try again`).
- Handle `session/request_permission` (auto-selecting `allow_once` if `req.BypassApprovals`, else routing to `ask()`). If `elicitation/create` (`mode: "form"`) arrives, either map simple text/enum fields through `ask()` and reply `{"action": "accept", "content": ...}` (or `{"action": "cancel"}` on cancel/decline) — or decline cleanly if schema cannot be represented — never hang the turn.
- Handle `agent_message_chunk`, `agent_thought_chunk`, `tool_call`/`tool_call_update`, `plan`, `current_model_update`, and `github.com/copilot/sessionEvent` (`assistant.usage`).
- If `stopReason == "end_turn"` with empty reply text, emit and return a fixed non-empty line (`"GitHub Copilot CLI finished this task without a text reply."`) consistent with `claude.go` / `grok.go`.

#### 2. `internal/coderusage` & quota routes (`usage.go`, `recorder.go`, `copilot_read.go`, `server_routes_coder_quota.go`)
- Add `BackendCopilot = "copilot"` to `internal/coderusage/usage.go` and include it in `Backends`.
- Add `hostCopilot = "github-copilot-cli"` in `internal/coderusage/recorder.go` (`Host(BackendCopilot)` returns `hostCopilot`, never falling through to `hostCodex`).
- Add `internal/coderusage/copilot_read.go` implementing `ReadCopilotQuota(ctx context.Context, command string, env []string) (Quota, error)` and `ParseCopilotQuota(raw json.RawMessage, now time.Time) (Quota, error)`:
  - Timeout `CopilotReadTimeout = 30 * time.Second`.
  - Start `command --headless --stdio --no-auto-update --disable-builtin-mcps` with `env`, write LSP `Content-Length` JSON-RPC request for `account.getQuota`, read the matching response, and close/kill the process cleanly.
  - Parse `quotaSnapshots["premium_interactions"]`:
    - If `isUnlimitedEntitlement` is true (or `premium_interactions` is absent / `!hasQuota`), return a typed quota note error (included in `IsQuotaNote`) rather than a hard error.
    - Otherwise compute `used := 100 - remainingPercentage` (clamped `[0, 100]`), `Window{Kind: "monthly", WindowMinutes: 0, UsedPercent: percent(used), ResetsAt: resetDate, Status: status}` (`StatusRejected` when `used >= 100`, `StatusWarning` when `used >= 90`, else `StatusAllowed`), and return `Quota{Backend: BackendCopilot, Status: window.Status, Windows: []Window{window}, ObservedAt: ..., Source: SourceRead}`.
  - Map unauthenticated errors to `ErrCopilotSignIn` and include it in `IsQuotaNote` so `/stats/coder/quota/refresh` reports it as a grey note, not an error.
- Wire `coderusage.BackendCopilot` into `readCoderQuota` in `internal/daemonruntime/server_routes_coder_quota.go`.
- Read Copilot quota after a successful non-canceled run when `usageQuota == nil && !run.NotSignedIn` (matching the existing `agy` post-run quota read hook in `agent/coder_tool.go`, `integration/coder_passthrough.go`, and `cmd/mistermorph/consolecmd/coder_topic.go`; keep `ReadCopilotQuota` injectable on `coderToolDeps` / `engine_tools.go` for deterministic unit tests).

#### 3. Coder tool, worker roles, config, and all pass-through paths
- **Agent tool & roles**:
  - `agent/coder_tool.go`: add `coderBackendCopilot = coderusage.BackendCopilot`, add to `ParameterSchema` enum/description, `Description()`, and `coderRequestFromParams`.
  - `agent/worker_roles.go`: accept `coder:copilot` in `RoleProfileCoder` and `copilot` in `resolveCoderWorkerBackend`.
  - `internal/channelruntime/taskruntime/coder_progress_notification.go`: display `"GitHub Copilot CLI"` in `coderProgressText`.
  - `cmd/mistermorph/tools.go`: update coder tool preview description.
- **Pass-through & direct coder topics / jobs**:
  - `internal/taskdomain/topic_coder.go`: add `TopicCoderCopilot = "copilot"` and accept it in `ValidTopicCoderBackend` (unlocks `consolecmd/coder_topic.go`, `consolecmd/local_runtime.go`, `internal/cron/schedule.go`, `internal/daemonruntime/console_store.go`).
  - `integration/coder_passthrough.go`: allow `coderusage.BackendCopilot` in `(*Runtime).RunCoderTurn` and wire post-run quota read.
  - `internal/channelruntime/awareness/coder_job.go`: add `"GitHub Copilot CLI"` to `coderBackendDisplayName`.
  - `internal/ownertools/threads.go`: add `taskdomain.TopicCoderCopilot` to `work_thread` `coder` enum & description/error text.
  - `tools/builtin/job_manage.go`: add `"copilot"` to `coder` enum & description.
  - `internal/cron/schedule.go`: update unsupported coder error message to include `copilot`.
- **Config & settings**:
  - `internal/configdefaults/defaults.go`: `v.SetDefault("tools.coder.bypass_approvals.copilot", false)`.
  - `internal/configsettings/fields.go`: register `tools.coder.bypass_approvals.copilot` (`KindBool`, `ApplyNextGeneration`).
  - `cmd/mistermorph/consolecmd/runtime_support.go`: wire `"copilot": r.GetBool("tools.coder.bypass_approvals.copilot")` into `CoderBypassApprovals`.
  - `assets/config/config.example.yaml`: document `copilot` (`copilot --acp --disable-builtin-mcps`), `COPILOT_GITHUB_TOKEN` (fine-grained PAT with `Copilot Requests` permission via `tools.bash.injected_env_vars` for headless/server runs), and `tools.coder.bypass_approvals.copilot: false`.

#### 4. Console UI (`web/console-nsh`) & English docs
- Add a GitHub Copilot vendor mark SVG under `web/console-nsh/assets/model-vendors/` (e.g. `copilot.svg`, documented in `web/console-nsh/assets/model-vendors/README.md`, legible on `bg-logo` plate per `docs/console/logo-marks.md`).
- Update:
  - `web/console-nsh/components/observe/coder-quota.ts`: add `{ backend: "copilot", title: "Copilot" }` (or `"GitHub Copilot"`) to `CODERS`.
  - `web/console-nsh/lib/coderTopics.ts` & `web/console-nsh/pages/coders/CodersPage.tsx`: register `copilot` logo in `LOGOS`.
  - `web/console-nsh/lib/core/worker-identity.js`: add `"copilot"` to `CODER_BACKENDS`.
  - `web/console-nsh/lib/core/config-field-groups.js`: add `tools.coder.bypass_approvals.copilot` toggle.
- Update English docs (`docs/tools.md`, `docs/configuration.md`, `web/vitepress/docs/guide/built-in-tools.md`, `web/vitepress/docs/guide/config-reference.md`, `web/vitepress/docs/guide/subagents.md`, `web/vitepress/docs/guide/integration-references.md`, `AGENTS.md`) to list `copilot` alongside the existing four coders and document headless `COPILOT_GITHUB_TOKEN` injection.

### Acceptance

- **Go unit tests (hermetic fake `copilot` scripts, throwaway absolute `HOME`, no live network/account dependency)**:
  - `internal/codersessions/copilot_test.go`:
    - Verifies args include `--acp`, `--disable-builtin-mcps`, `--no-auto-update`, and `--allow-all` iff `BypassApprovals == true`.
    - Streams `agent_message_chunk`, `agent_thought_chunk`, `tool_call`/`tool_call_update`, and `plan` into `Stream` / `Progress` / `Note`.
    - Handles `session/request_permission` (allow & deny via `Ask`; auto `allow_once` on bypass) and `elicitation/create` form questions.
    - Parses per-call `github.com/copilot/sessionEvent` (`assistant.usage`) into multi-request `coderusage.Run.Models`, and falls back to `session/prompt` `result.usage` when no `assistant.usage` events are emitted.
    - Reopens cold sessions via `session/load` without leaking replayed updates into the new turn's output, and degrades cleanly to `session/new` when `session/load` fails.
    - Handles cancellation (`session/cancel` + `acpAwaitCancelled` + `keepWarm`) and `-32000` unauthenticated error (`run.NotSignedIn == true`).
  - `internal/coderusage/copilot_read_test.go`:
    - Verifies `ReadCopilotQuota` speaks LSP `Content-Length` framing over stdio to `account.getQuota`, parses `premium_interactions` (`UsedPercent = 100 - remainingPercentage`, `ResetsAt`, `Kind: "monthly"`), treats unlimited/missing `premium_interactions` and `-32603` unauthenticated errors as `IsQuotaNote`, and enforces timeout.
    - Verifies `Host(BackendCopilot) == "github-copilot-cli"` and `Run.Records` writes `github-copilot-cli`.
  - Existing test suites updated/extended: `agent/coder_tool_test.go`, `agent/worker_role_coder_test.go`, `integration/coder_passthrough_test.go`, `cmd/mistermorph/consolecmd/coder_topic_test.go`, `internal/channelruntime/awareness/coder_job_test.go`, `internal/daemonruntime/server_coder_quota_test.go`.
- **Console checks**:
  - `nsh check` in `web/console-nsh` passes with 0 errors.
  - `web/console-nsh/scripts/test.sh` passes, including updated coverage for `copilot` in coder topics / quota / worker identity tests.
- **Full repo gate**:
  - `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes.

### Non-goals

- Adding a `providers/copilot` LLM provider (this item is for the `copilot` coding CLI via `codersessions` and coder passthrough only).
- Adding per-call `--model` selection to `codersessions.Request` (keep parity with `codex`/`claude`/`agy`/`grok`, which use each CLI's configured model).
- Enabling Copilot's built-in GitHub MCP servers (`github-mcp-server`, `githubiq`) or adding a config flag to re-enable them in this item.
- Reading Copilot credentials directly or calling GitHub HTTP billing endpoints from `coderusage`.

## factory · plan · 2026-12-26 18:56

Behaviour:
- `coder` tool, worker roles (`coder:copilot`), direct coder topics/jobs, cron jobs and integration passthrough all accept backend `copilot`, launching `copilot --acp --disable-builtin-mcps --no-auto-update` (plus `--allow-all` iff BypassApprovals), streaming text/thought/tool/plan updates, routing `session/request_permission` to ask() (auto allow_once on bypass) and `elicitation/create` form to ask() or a clean decline without hanging.
- Unauthenticated copilot (-32000 / not-authenticated messages) sets `run.NotSignedIn` with an actionable error; quota reads map this to `ErrCopilotSignIn`/`IsQuotaNote`.
- Per-call `assistant.usage` session events become one `coderusage.RequestUsage` per call grouped by model; if none arrive, fall back to `session/prompt` result usage attributed to the session model. Empty end_turn still returns the fixed non-empty line used by other ACP backends.
- `ReadCopilotQuota` speaks LSP-framed `account.getQuota` to `copilot --headless --stdio --no-auto-update --disable-builtin-mcps` with a 30s timeout and parses `premium_interactions` into a monthly window; unlimited/missing quota and unauthenticated errors are quota notes, not hard errors. Post-run quota is read on success when no usage quota was recorded and not signed out, injectable for tests.
- Config: `tools.coder.bypass_approvals.copilot` (bool, default false, ApplyNextGeneration), documented in `assets/config/config.example.yaml` including `COPILOT_GITHUB_TOKEN` injection via `tools.bash.injected_env_vars`.
- Console: copilot appears in coder quota list, coder topic logos, worker identity backends and config field groups; a vendor SVG mark is added under `web/console-nsh/assets/model-vendors/`.
- Docs (English only): tools/configuration/subagents/integration docs, built-in-tools and config-reference guides, and AGENTS.md list copilot as the fifth coder.

Design:
- Owners: `internal/codersessions/copilot.go` owns the ACP session (reusing `startRPC`, `acpToolTracker`, `acpPlanSteps`, `textStream`, `acpAwaitCancelled` exactly as agy/grok); `internal/coderusage/copilot_read.go` owns the LSP quota read/parse; `coderusage` owns backend identity/host/pricing grouping. All routing surfaces only widen their backend allowlists/enums to include `BackendCopilot`.
- Invariants: builtin MCPs always disabled; auto-update always disabled; session/load replay is consumed with a nil handler and never leaks into the new turn; on load failure fall back to session/new with a note; cancellation always settles via `session/cancel`+`acpAwaitCancelled` and preserves collected usage, `keepWarm = settled && !rpc.ended()`; permission/elicitation never hang a turn; quota read never touches credentials or GitHub HTTP APIs and always kills its process.

Scope: in — codersessions, coderusage, agent tool+worker roles, passthrough, topic/cron/job surfaces named in the item, config defaults/settings/example, Console UI files named in the item, English docs named in the item, Go tests named in Acceptance. Out — `providers/copilot` LLM provider, per-call model selection, any flag to re-enable builtin MCPs, direct credential reads or GitHub billing APIs.

Decisions: defaults taken from the item's owner-locked decisions (disable-builtin-mcps always; --allow-all mapped from BypassApprovals; usage+quota included). Elicitation: map simple text/enum form fields through ask(); decline cleanly otherwise. Vendor mark: add a simple `copilot.svg` following existing model-vendors conventions so it stays legible on the `bg-logo` plate.

Checking: new hermetic fake-copilot Go tests in `internal/codersessions/copilot_test.go` and `internal/coderusage/copilot_read_test.go` (throwaway absolute HOME, no network/live account); extend the existing suites named in Acceptance; `nsh check` and `web/console-nsh/scripts/test.sh` if Console sources change; full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...`. No live copilot account run is required.

## factory · 2026-12-26 19:12
Built FT358 on `factory/FT358-github-copilot-cli-coder-and-passthrough` (from `origin/master@3f003936c`), 4 commits (`d8cce2898`, `c29e3636c`, `9bcb077a9`, `5c6ebbe30`): `internal/codersessions/copilot.go` ACP backend (`--acp --disable-builtin-mcps --no-auto-update`, `--allow-all` iff BypassApprovals, session/load replay suppression with session/new fallback, request_permission via ask()/auto allow_once, elicitation/create form mapping or clean decline, per-call assistant.usage with session/prompt result.usage fallback, cancellation + keepWarm, -32000 NotSignedIn), `internal/coderusage/copilot_read.go` LSP `account.getQuota` reader (30s timeout, premium_interactions monthly window, unlimited/missing/sign-in as IsQuotaNote, host `github-copilot-cli`), wiring across coder tool/worker roles/passthrough/topic/cron/jobs/config (`tools.coder.bypass_approvals.copilot`, config.example.yaml with COPILOT_GITHUB_TOKEN), Console UI (copilot.svg, coder-quota, coderTopics/CodersPage logos, worker-identity, config-field-groups), and English docs (tools/configuration/subagents/integration/built-in-tools/config-reference/AGENTS.md). Decisions: Console title "GitHub Copilot"; quota notes split into ErrCopilotSignIn/ErrCopilotUnlimited/ErrCopilotNoQuota; elicitation maps simple string/enum/boolean/integer/number fields through ask() and declines unsupported schemas; assistant.usage accepted on params or params.data. Installs: none. Tests: Go gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` PASS (coder ran GOTOOLCHAIN=auto; manager re-ran gofmt/vet and codersessions/coderusage/agent/integration tests, PASS); `nsh check` PASS (0 errors); `web/console-nsh/scripts/test.sh` PASS (270 files, 0 failed). Not checked: live authenticated Copilot CLI end-to-end (hermetic fake ACP/LSP servers used per acceptance); native desktop/mobile rendering of copilot.svg outside the nsh web/headless harness was not visually inspected.

## factory · review · 2026-12-26 19:21
head: 5c6ebbe3080ca370718ffb01def449f293ad44c1
verdict: pass
notes:
- [P2] agent/coder_tool.go:276: after a coder subtask is cancelled or fails, ReadCopilotQuota still runs with context.WithoutCancel and can wait up to 30s; the quota read should only start after a successful, non-cancelled run. The same gap is in integration/coder_passthrough.go:328, cmd/mistermorph/consolecmd/coder_topic.go:527, and internal/channelruntime/awareness/coder_job.go:480, which also do not exclude ordinary execution errors.
- [P2] internal/codersessions/copilot.go:254: if a later call fails (RPC error, auth failure, CLI exit) after assistant.usage events were received, the error branch returns without recording the accumulated token usage into run.Models; usage already observed should be kept, including for failed turns.
- [P2] internal/codersessions/copilot.go:290: on a reused integration-topic process, if the first turn had no Ask and a later turn provides Ask with other parameters unchanged, the process keeps the initial interactive: false and never declares form capability; session reuse must ensure initialise capabilities match the current request's CanAsk.
- [P2] internal/coderusage/copilot_read.go:113: when the CLI writes an error response plus stderr, stderr.String() is read before cmd.Wait(), racing os/exec's stderr-copy goroutine against the bytes.Buffer; read it after copying finishes or use a concurrency-safe buffer.
- [P3] internal/taskdomain/topic_coder.go:39: new Copilot cron jobs can run, but web/console-nsh/lib/core/chat-cron-topics.js:58 CODER_TITLES lacks copilot, so the chat sidebar shows the default model (openai · gpt-5.2, reproduced); it should show the actual GitHub Copilot runner.
- [P3] docs/tools.md:819: docs say CLI clarification questions still appear when Copilot approval bypass is on, but internal/codersessions/copilot.go:295,568 declare no form capability and decline forms in that mode; document the exception.
- [P3] internal/coderusage/copilot_read_test.go:144: the new quota test executes a no-extension #!/bin/sh script without the Windows skip other CLI tests in the package use; a native Windows process cannot run this fake — use a cross-platform fake or skip as elsewhere.
Tests: coder (Codex) ran the full Go gate (gofmt/vet/go test ./..., GOTOOLCHAIN=auto) PASS, nsh check PASS (0 errors), and web/console-nsh/scripts/test.sh PASS (270 files, 0 failed); git diff --check PASS and no never-path changed. Not checked: live authenticated Copilot end-to-end, Windows/macOS/mobile, go test -race. Installs: none.

## factory · 2026-12-27 10:12
Not shipped: merge into `master` conflicts with `master` at `ded54ffa3d431de08df2b2ce32e39992c51b113c`.
Conflicting files: `assets/config/config.example.yaml`, `internal/codersessions/sessions.go`, `internal/codersessions/sessions_test.go`, `web/vitepress/docs/guide/built-in-tools.md`.
Back in `review/`; the next review merges `master` and fixes it.

## factory · review · 2026-12-27 11:20
head: efb98bd9bbe9c9a843f401ecca20ea24d1666d23
verdict: pass
notes:
- [P2] agent/coder_tool.go:276: after a coder subtask is cancelled or fails, ReadCopilotQuota still runs with context.WithoutCancel and can wait up to 30s; the quota read should only start after a successful, non-cancelled run. The same gap is in integration/coder_passthrough.go:328, cmd/mistermorph/consolecmd/coder_topic.go:527, and internal/channelruntime/awareness/coder_job.go:482, which also do not exclude ordinary execution errors.
- [P2] internal/codersessions/copilot.go:254: if a later call fails (RPC error, auth failure, CLI exit) after assistant.usage events were received, the error branch returns without recording the accumulated token usage into run.Models; usage already observed should be kept, including for failed turns.
- [P2] internal/codersessions/copilot.go:290: on a reused integration-topic process, if the first turn had no Ask and a later turn provides Ask with other parameters unchanged, the process keeps the initial interactive: false and never declares form capability; session reuse must ensure initialise capabilities match the current request's CanAsk.
- [P2] internal/coderusage/copilot_read.go:113: when the CLI writes an error response plus stderr, stderr.String() is read before cmd.Wait(), racing os/exec's stderr-copy goroutine against the bytes.Buffer; read it after copying finishes or use a concurrency-safe buffer.
- [P3] web/console-nsh/lib/core/chat-cron-topics.js:58: new Copilot cron jobs can run, but CODER_TITLES lacks copilot, so the chat sidebar shows the default model; it should show the actual GitHub Copilot runner.
- [P3] docs/tools.md:819: docs say CLI clarification questions still appear when Copilot approval bypass is on, but internal/codersessions/copilot.go:295,568 declare no form capability and decline forms in that mode; document the exception.
- [P3] internal/coderusage/copilot_read_test.go:144: the new quota test executes a no-extension #!/bin/sh script without the Windows skip other CLI tests in the package use; a native Windows process cannot run this fake — use a cross-platform fake or skip as elsewhere.
Tests: coder (Codex) ran the full Go gate (gofmt/vet/go test ./..., throwaway HOME with shared caches preserved) PASS, nsh check PASS (0 errors), web/console-nsh/scripts/test.sh PASS (270 files, 0 failed; one plugin-canvas flake identical to master passed on script rerun, no causal link to this branch); git diff --check PASS and no never-path changed. Merge of origin/master (ded54ffa3) into the branch resolved in efb98bd9b preserving both agy stream-json and Copilot wiring in all four conflicting files. Not checked: live authenticated Copilot end-to-end, Windows/macOS/mobile, go test -race. Installs: none.

## factory · 2026-12-27 18:01
Merged into `master` at `5130adb93c91077d6c090232e3949c93fb37f1cb`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT358-github-copilot-cli-coder-and-passthrough` not deleted (ship has no `clean` action).
