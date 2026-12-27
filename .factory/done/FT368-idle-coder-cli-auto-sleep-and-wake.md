---
branch: factory/FT368-idle-coder-cli-auto-sleep-and-wake
round: 4
---
# Coder sessions: automatic idle CLI sleep to reclaim RAM and singleflight transparent wake-on-message

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

In `internal/codersessions/sessions.go:258-295`, once a coding CLI turn finishes in Console (`direct_coder:<topicID>` topics in `cmd/mistermorph/consolecmd/coder_topic.go` or `console:<topicID>` `coder` tool sub-sessions), `s.rpc` is kept alive in `m.items[k]` **indefinitely** (`s.busy = false`). Every warm `claude -p --input-format stream-json`, `codex app-server`, `agy --input-format stream-json`, or `grok agent stdio` child server holds hundreds of MB of RSS (plus language/MCP helpers) even when the topic has sat untouched for hours or days. Across a dozen coding topics, idle background CLIs consume multiple gigabytes of RAM forever until `morph console serve` restarts.

Meanwhile, calling `Sessions.Reset(scope)` (`sessions.go:298-366`) deletes `m.items[k]`, wiping in-memory session state (`s.id`, `s.resumable`, `s.usage` `*CodexUsageReader`, `s.tokenTotal`), whereas keeping `*session` in `m.items[k]` and closing only `s.rpc` allows every backend (`codex.go:296-360`, `claude.go:80-108`, `agy_stream.go:55-76`, `agy.go:142-206`, `grok.go:180-202`, and any future ACP backend in `Sessions`) to seamlessly re-spawn and `--resume` / `thread/resume` / `--conversation` / `session/resume` on the very next turn!

### Required behaviour

#### 1. Config & defaults (`tools.coder.idle_sleep_timeout`)

- Add `tools.coder.idle_sleep_timeout` (`duration` string, **default `"30m"`**; `"0"` / `"0s"` / `"off"` disables automatic idle sleeping):
  - Document in `assets/config/config.example.yaml` under `tools.coder:`.
  - Set default `"30m"` in `internal/configdefaults/defaults.go`.
  - Register in `internal/configsettings/fields.go`, `internal/configtools/catalog.go`, `web/console-nsh/lib/core/config-field-groups.js` (`TOOL_ADVANCED_CONFIG_GROUPS.coder`), and wire live config reload into `Sessions` (`SetIdleSleepTimeout(d time.Duration)`).

#### 2. Idle tracking & bounded background sleep sweeper (`internal/codersessions/sessions.go`, `sleep.go`)

- Extend `codersessions.session` (`internal/codersessions/sessions.go:34-53`) with:
  - `lastUsedAt time.Time` (updated when a turn starts and when a turn finishes).
  - `sleeping bool` (true when an established session's `rpc` was put to sleep for idleness; cleared to `false` when woken or reset).
  - `sleepBusyUntil time.Time` (10-minute cooldown when a sleep check finds active background child work, so unsleepable sessions do not monopolize every sweep).
- **Sweep loop**:
  - Run a background ticker inside `Sessions` (e.g. every `1 * time.Minute` when `idleSleepTimeout > 0`, stopped cleanly by `Sessions.Close()`, with an injectable clock / `SweepIdle(now time.Time) int` method for deterministic unit tests).
  - Each sweep puts at most **`maxSleepPerSweep = 4`** longest-idle eligible sessions to sleep (ordered by `lastUsedAt` ascending).
- **Strict sleep-blocking guards** — a session `s` MUST NOT be put to sleep if ANY of the following hold:
  1. `s.rpc == nil` or `s.rpc.ended()` (already asleep or exited — if `s.rpc.ended()` while `!s.busy`, clean up `s.rpc = nil` and mark `s.sleeping = (s.id != "")`).
  2. `s.busy == true` (covers active streaming turns, active tool executions, AND any in-flight `ask()` permission approval or clarifying question wait!).
  3. `now.Sub(s.lastUsedAt) < idleSleepTimeout` or `now.Before(s.sleepBusyUntil)`.
  4. **Non-resumable session**: `s.id == ""` OR (`!s.resumable` for backends that gate resume on `s.resumable`, such as `claude` and `agy`; verify `codex` and `grok` where `s.id != ""` is resumable) — never sleep a session whose conversation context would be lost on wake!
  5. **Active non-helper background child processes (`hasActiveChildWork`)**:
     - Before closing `s.rpc`, inspect live OS descendants of `s.rpc.pid()` (reusing `internal/proctrack` process snapshot / OS proc inspection on supported platforms):
     - Ignore known long-lived helper descendants (`mcp`, `mcp-server`, `language-server`, `lsp`, `fsmonitor`, `gitstatusd`) and helper children started within `30s` of the coder server's own start time.
     - If any other descendant process (e.g. a dev server, test watcher, or background build started under the coder process tree) is still alive, **skip sleeping** this session and set `s.sleepBusyUntil = now.Add(10 * time.Minute)`.

#### 3. Graceful sleep & zero-process history serving

- **Lock-free graceful shutdown**:
  - Under `m.mu`, mark `s.busy = true` (temporary sleep barrier so a concurrent incoming `Sessions.Run` waits cleanly on `s.finished` instead of racing `rpc.close()`!), detach `toClose := s.rpc; s.rpc = nil; s.sleeping = true`, and create `done := make(chan struct{}); s.finished = done`.
  - Release `m.mu` and call `toClose.close()` (which honors backend exit grace such as `grokExitGrace` 3s stdin close -> `SIGTERM` -> `SIGKILL`).
  - Re-acquire `m.mu`, set `s.busy = false; s.finished = nil`, and `close(done)`.
  - **Keep `s` in `m.items[k]`!** Preserve `s.id`, `s.resumable`, `s.cwd`, `s.cwdInfo`, `s.model`, `s.command`, `s.env`, `s.bypass`, `s.useAgyACP`, `s.usage` (`*CodexUsageReader`), `s.protocolUsage`, and `s.tokenTotal`.
- **Zero impact on Console history & `/coders`**:
  - Direct-coder topic history (`journal.db`) and `TopicInfo.Coder.SessionID` remain completely intact on disk, so opening/scrolling a sleeping coder topic in Console renders full history instantly without waking or spawning any CLI process.
  - `/tasks/<id>/processes` (`proctrack.Default.Tree`) naturally reports no live coder server while asleep, and `/coders` subscription quota tanks (`internal/coderusage`) are unaffected.

#### 4. Singleflight transparent wake-on-message

- When a new turn arrives via `Sessions.Run(ctx, req)` for a sleeping session (`s.rpc == nil && s.sleeping`):
  - If a sleep shutdown is currently in flight (`s.busy == true`), `Sessions.Run` already waits on `<-s.finished` (respecting `ctx.Done()`) before acquiring `s.busy = true`, guaranteeing sleep and wake **never** race!
  - Concurrent `Sessions.Run` calls for the same key serialize behind the first waking turn (`while s.busy { wait <-s.finished }`), so only one CLI process is ever spawned.
  - The backend runner sees `s.rpc == nil` and `s.id != ""`, spawns the CLI with the current request config (`cwd`, `model`, `env`, `bypass`), resumes `s.id` (falling back to `req.SessionID`, and gracefully starting a fresh session only if the upstream CLI reports the saved session file was deleted on disk), clears `s.sleeping = false`, updates `s.lastUsedAt`, invokes `req.OnProcess(pid)` so `proctrack.AddRoot` tracks the woken server PID, and executes the user's message seamlessly!

### Scope guard

- Do not kill or delete `TopicCoder.SessionID` on idle sleep (`Sessions.Reset` on explicit `/clear` or topic delete continues deleting `m.items[k]` as before).
- Implementing sleep/wake at the `Sessions` / `s.rpc` layer in `sessions.go` must remain backend-agnostic so existing backends (`codex`, `claude`, `agy`, `grok`) and any newly added ACP backends work automatically without per-backend duplication.

### Acceptance

- [ ] `tools.coder.idle_sleep_timeout` defaults to `"30m"` (`0` / `"off"` disables), is documented in `assets/config/config.example.yaml`, exposed in settings schema/UI groups, and updates dynamically on config reload.
- [ ] Idle resumable coder sessions (`s.busy == false`, idle `>= timeout`, no active non-helper child work) cleanly shut down their child OS process (`max 4` per sweep) while retaining `s.id`, `s.resumable`, and usage accumulators in memory.
- [ ] Active turns, sessions waiting on `ask()` approvals/questions, non-resumable sessions (`s.id == ""`), and sessions with active non-helper background child processes are never put to sleep.
- [ ] Viewing a sleeping Direct Coder Topic in Console serves full message history from `journal.db` without spawning the CLI process.
- [ ] Sending a message (including concurrent/queued messages or a message arriving mid-sleep-shutdown) wakes and resumes the exact backend session once, re-registers the new PID with `proctrack`, and completes the turn with zero race conditions.
- [ ] Deterministic unit tests cover sweep selection, busy/approval/child-process sleep blocks, mid-sleep wake barrier, and wake-resume across backends; `gofmt`, `go vet ./...`, and `go test ./...` pass.

## factory · plan · 2026-12-27 07:45
Behaviour: idle_sleep_timeout default 30m (0/0s/off disables). Sweeper every 1m, max 4/sweep longest-idle. Sleep only rpc live, !busy, idle>=timeout, not in sleepBusyUntil cooldown, resumable, no active non-helper descendant. Sleep: busy barrier, detach rpc, sleeping=true, close outside mu, clear busy/finished, keep session+id+usage. Wake: Run waits on finished if busy, spawns/resumes once, sleeping=false, lastUsedAt update, OnProcess.
Design: Sessions owns state in sessions.go+sleep.go; backend-agnostic. Injectable clock/SweepIdle(now). hasActiveChildWork via proctrack snapshot, ignore known helpers + helpers within 30s of server start; other descendant -> skip + 10m cooldown. ended rpc cleanup.
Scope: config in defaults/example/fields/catalog/config-field-groups + SetIdleSleepTimeout live reload. No Reset/journal/history changes, no TopicCoder.SessionID deletion.
Decisions: codex/grok/agy-ACP resume by non-empty id; claude/headless agy gate on resumable flag. "off" parsed as 0. Catalog derives from fields/defaults/example so no catalog.go change needed. Lazy sweeper only while timeout>0, not closed, and sessions exist.
Checking: unit tests sweep selection, busy/approval/child blocks, mid-sleep wake barrier, wake-resume; gofmt/vet/go test; nsh check + console test.sh when console sources change.

## factory · 2026-12-27 08:35
Built on factory/FT368-idle-coder-cli-auto-sleep-and-wake (116cad97a, 1bcbbd4b5). Added sleep.go/sleep_test.go idle sweeper (max 4/sweep, busy/ask/non-resumable/child-work guards, 10m cooldown, graceful close outside lock, singleflight wake distinguishing sleepClosing/waking from ordinary ErrScopeBusy turns), tools.coder.idle_sleep_timeout (default 30m, 0/off disables) in defaults, config.example.yaml, configsettings (Normalize for 0/off), configtools tests, Console field groups, and live SetIdleSleepTimeout wiring across consolecmd, channelruntime, chat/run, and integration runtimes. Decisions: per-backend resumability mirrors each backend resume predicate; lazy ticker only while enabled/not closed/sessions exist. Installs: none. Tests: gofmt clean, go vet ./... and go test ./... pass with throwaway HOME (manager verify; a run with real HOME failed on a pre-existing local DB schema version mismatch in consolecmd tests, unrelated to this branch), race tests for codersessions/config packages pass, nsh check pass, web/console-nsh/scripts/test.sh pass (270 files). Not checked: live end-to-end sleep/wake against external authenticated codex/claude/agy/grok accounts over real 30m intervals (covered deterministically with fake CLI servers, injectable clock and proc snapshots).

## factory · review · 2026-12-27 08:43
head: 1bcbbd4b5472e69aae3ccccf845a583e0c066268
verdict: fix
fix:
- [P1] internal/codersessions/sleep.go:480,495: a descendant with empty Args panics on args[1:] (proctrack snapshots may return empty Args when the command line cannot be read; reproduced with Python and Bash process snapshots). The background sweeper therefore crashes the whole service. Guard empty Args and treat such a process according to the child-work invariant: a session with live descendants whose identity cannot be checked must not be slept.
- [P1] internal/codersessions/sleep.go:449-459,480: helper recognition is too broad and skips helper subtrees. An ordinary background task started within 30s of server start, a work process later spawned by an MCP server, and a pytest whose argument path contains "mcp" are all ignored, so a session with live user background work is slept and closing its process group can kill that work (reproduced with real Linux children). Only identifiable helper processes themselves may be skipped; their descendants must still be inspected, helper matching must not fire on arbitrary argument paths, and the 30s startup window must not exempt ordinary tasks.
notes:
- [P2] internal/codersessions/sleep.go:336,396-411: when the process snapshot fails or is unsupported the sweep still sleeps, leaving background work unprotected; consider skipping sleep (with cooldown) instead of proceeding.
- [P2] internal/channelruntime/awareness/run.go:901: awareness one-shot Sessions are not given the idle sleep timeout, so idle CLIs inside long awareness tasks are not controlled by the config.
- Config catalog auto-generation, defaults, off/0 handling, Console live reload, max-4 longest-idle selection, ask/busy guards, concurrent wake, and usage preservation were confirmed implemented. Codex/Grok/Agy-ACP resume-failure session replacement follows base behaviour and was not counted as a new defect.
- Tests reviewed: gofmt, go vet ./..., go test ./..., sleep race tests, nsh check, Console scripts/test.sh (270 files, 0 failures), and config-field node tests (4/4) pass; the two P1 findings were reproduced with targeted process-snapshot probes. Not checked: real-account end-to-end sleep/wake for claude/codex/agy/grok, macOS/Windows live behaviour.

## factory · 2026-12-27 13:35
Fix round 2 on `factory/FT368-idle-coder-cli-auto-sleep-and-wake` at `d0a73fe84` (merged cleanly with `origin/master@ded54ffa`).

Resolved all Round 1 P1 findings and P2 notes:
- Safe empty-`Args` handling & unreadable descendant protection (`internal/codersessions/sleep.go`): eliminated unbounded `Args[1:]` slicing when `proctrack` returns empty/nil `Args`, and treated any live descendant whose command line cannot be read (`len(p.Args) == 0`) as unverified active child work (blocks sleep and applies the 10-minute `sleepBusyUntil` cooldown).
- Strict helper classification & full subtree traversal (`internal/codersessions/sleep.go`): restricted helper matching to the executable basename, `git fsmonitor--daemon` subcommand, or the single target entrypoint script/module/package of well-known launchers (`node`/`deno`/`npx`/`uvx`/`python`, never arbitrary user argument paths such as `pytest tests/test_mcp.py` or `python -m pytest tests/mcp-server/...`); traversed all descendants beneath every skipped helper so user tasks spawned under an MCP server still block sleep; and restricted the 30s startup window strictly to internal coder-CLI worker binaries (same executable as root or `*-helper` / `<coder>-*`) so ordinary user tasks started early are never exempted.
- Conservative snapshot-failure cooldown & awareness wiring (`internal/codersessions/sleep.go`, `internal/channelruntime/awareness/run.go`): skipped sleeping (with 10m cooldown) when process snapshotting is supported/configured and returns an error, and wired `engineToolsConfig.CoderIdleSleepTimeout` into awareness `codersessions.Sessions`.
- Added table-driven regression tests in `internal/codersessions/sleep_test.go` covering empty `Args` (`python3`, `bash`, and helper-like `comm`), early (<30s) user tasks, work processes spawned under an MCP server subtree, `pytest` / `python -m pytest` with `mcp` paths, and snapshot errors.

Decisions: treat any descendant with `len(Args) == 0` and any snapshot error on supported platforms as potentially active child work with the standard 10-minute `sleepBusyUntil` cooldown.
Installs: none.
Tests: `go test -race ./internal/codersessions ./internal/channelruntime/awareness ./internal/configsettings ./internal/configtools ./internal/configdefaults` (pass), `nsh check` in `web/console-nsh` (pass), and `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` with throwaway `HOME` (exit 0).
Not checked: real-account end-to-end 30m idle sleep/wake against external authenticated `codex`/`claude`/`agy`/`grok` providers (covered deterministically with fake CLI servers, injectable clocks, and process snapshots).

## factory · review · 2026-12-27 14:26
head: d0a73fe84d572fbf5c9d6a358a0650408a22ca33
verdict: fix
fix:
- [P1] internal/codersessions/sleep.go:502-504: matching the root executable basename still exempts ordinary work started within 30 seconds (reproduced with `node cli.js` spawning `node server.js`; SweepIdle slept the session and killed the server). Sharing an interpreter does not establish helper identity; live user work must block sleep regardless of startup time, so the startup window must not exempt a descendant merely because its executable matches the root's.
- [P1] internal/codersessions/sleep.go:243-250: Grok sessions are treated as resumable solely because they have an ID. With `MM_GROK_CAPS=none` the sweep slept the session and the next turn issued `session/new`, losing conversation context (grok.go only reopens via session/resume or session/load when the advertised capabilities allow it). A session may be slept only when its backend can actually reopen it; ACP sessions must support reopening before automatic sleep is allowed.
- [P1] internal/codersessions/sleep.go:378, internal/codersessions/rpc.go:266-272: automatic sleep immediately kills processes whose grace is zero, including Codex, Claude and headless Agy (an EOF-aware probe process was killed before completing cleanup; with a 500ms grace it exited normally). Idle sleep must allow graceful shutdown after stdin close before forced termination.
notes:
- [P2] internal/codersessions/sleep.go:495-513: a simulated `node codex.js app-server` -> native `codex app-server` tree blocks sleep indefinitely; the startup heuristic does not recognize this launcher relationship.
- Round 1 P1s resolved: empty-Args panic fixed (unverifiable descendants block sleep with cooldown), helper-subtree traversal and MCP-path matching fixed, snapshot-error cooldown and awareness timeout wiring confirmed.
- Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass (179 packages); targeted idle-sleep tests pass, including -race; `nsh check` pass; `web/console-nsh/scripts/test.sh` pass (270 files, 0 failed; one unrelated timing failure passed on retry); config-field node tests 4/4 pass. Manager re-ran gofmt check, go vet and go test for internal/codersessions with throwaway HOME (pass). The three P1 findings were reproduced with temporary Go overlay probes using fake CLI servers and process trees.
- Not checked: real-account end-to-end 30m idle sleep/wake against external authenticated codex/claude/agy/grok providers (covered deterministically with fake servers, injectable clocks and process snapshots); macOS/Windows live behaviour.

## factory · 2026-12-27 17:10
Fix round 3 built on `factory/FT368-idle-coder-cli-auto-sleep-and-wake` (commit 4bdc975d7), fixing the three P1 findings from the 2026-12-27 14:26 review. The earlier plan still holds; no replan was needed — these were isolated gaps against its stated invariants.

What was built:
- Startup exemption: removed the root-executable-basename match from `isStartupCoderHelper`, so a descendant sharing the root interpreter/basename within 30s (e.g. `node cli.js` -> `node server.js`) no longer exempts live user work and blocks sleep with the 10-minute cooldown. Added a narrow `isLaunchedNativeCoderServer` recognition (P2) that exempts only a direct child native coder binary (`codex`/`claude`/`agy`/`grok`) launched by a JS runtime running the matching launcher script, where both sides carry the exact server-mode subcommand/flags; descendants beneath it are still inspected.
- ACP reopen gate: extracted `acpReopenMethod` mirroring grok's exact capability check (`sessionCapabilities["resume"]` -> `session/resume`, else `loadSession` -> `session/load`), shared by grok and agy ACP. `s.acpCanReopen` is recorded on ACP initialize and `isResumable` now requires it for grok/agy-ACP sessions, so a session with `MM_GROK_CAPS=none` is never slept and never loses context to a fresh `session/new`.
- Graceful EOF shutdown: idle sleep now closes via `closeWithIdleGrace` with `idleSleepExitGrace` (3s, reusing `grokExitGrace`) for zero-grace backends (Codex, Claude, headless Agy), so EOF-aware processes complete cleanup after stdin close before forced termination; explicit Close/Reset keep the immediate `close()` path, and a mid-sleep Reset/Close cancels the idle grace.

Decisions: reused `grokExitGrace` (3s) as the idle-sleep grace, respecting any explicit non-zero rpc grace; gated both ACP backends on `acpCanReopen`. No merge of `origin/master` was needed (no conflicts reported locally; manager did not fetch for the coder).

Installs: none.

Tests: coder ran `gofmt` check, `go vet ./...`, `go test -race -count=1 ./internal/codersessions`, and `go test ./...` in a throwaway HOME — all PASS. Manager re-ran gofmt check, `go vet ./...`, and `go test -count=1 ./internal/codersessions` in a throwaway HOME — PASS. Console sources unchanged this round, so `nsh check` / Console test script were not re-run.

Not checked: live interactive end-to-end sleep/wake against real authenticated codex/claude/agy/grok providers over real 30m intervals, and macOS/Windows process-tree behaviour, were not done; covered deterministically with fake CLI servers, injectable clocks, and process snapshots.

## factory · review · 2026-12-27 17:44
head: 4bdc975d73280254d3cd96062161b17b928eb82e
verdict: fix
fix:
- [P1] internal/codersessions/sleep.go:892-911: helper-name matching uses `strings.Contains`, so ordinary background work whose lowercased entrypoint contains a helper substring is exempted and can be slept/killed — reproduced live with `node assetsServer.js`, `node eventsServer.js`, and `node paymentsServer.js` (all contain `tsserver` after lowercasing; still reproduced when started 35s after server start, outside the startup window), while `node server.js`/`node assets-server.js` correctly blocked sleep. Only a descendant whose helper identity is positively confirmed may be exempted; a process whose name merely contains a helper substring must block sleep (sleepBusyUntil cooldown) like any other live user work.
notes:
- Round 2 P1s resolved: root-executable-basename startup exemption removed for ordinary work (the previous `node cli.js` -> `node server.js` case now blocks sleep), ACP sessions are gated on actual reopen capability (`session/resume` or `session/load`, so `MM_GROK_CAPS=none` is never slept), and idle sleep now closes zero-grace backends with the 3s EOF grace instead of immediate forced termination. The previous P2 (`node codex.js app-server` -> native `codex app-server` tree) also resolves.
- Tests: coder ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` (179 packages pass), `go test -race -count=1 ./internal/codersessions` (pass), `nsh check` (pass), Console `scripts/test.sh` (270 files, 0 failed), config-field node tests (4/4 pass), and `git diff --check` (pass); the P1 above was reproduced with real Linux child processes and a temporary Go overlay probe (probe files removed, worktree clean). Manager re-ran gofmt check, `go vet ./internal/codersessions/`, and `go test -count=1 ./internal/codersessions/` in a throwaway HOME (pass).
- Installs: none manually installed by the coder; `nsh` auto-downloaded `nsh-extra 0.10.1` and TypeScript 7.0.2 during Console checks.
- Not checked: live end-to-end 30m idle sleep/wake against real authenticated codex/claude/agy/grok accounts, and macOS/Windows process-tree behaviour (covered deterministically with fake CLI servers, injectable clocks, and process snapshots).
- Round is 3 of max_rounds 3, so this item stays in `review/` for the owner to decide.

## factory · 2026-12-27 18:23
Fix round 4 on `factory/FT368-idle-coder-cli-auto-sleep-and-wake` at `770fe128` (merged cleanly with `origin/master@f133bfd4`):

- Replaced `strings.Contains` helper-name matching in `matchesExplicitHelperServerName` (`internal/codersessions/sleep.go`) with exact alphanumeric-delimiter token and contiguous-token-sequence matching (`tokenizeAlnumSegments` / `hasContiguousTokens`), so ordinary background processes whose lowercased names happen to contain helper substrings (`node assetsServer.js`, `node eventsServer.js`, `node paymentsServer.js`, `node slangServer.js`, `cargopls`) are never exempted as helpers and block sleep with the 10-minute cooldown, while genuine language/MCP helpers (`tsserver`, `typescript-language-server`, `mcp-server-*`, `pyright-langserver`, `rust-analyzer`, `gopls`, `gitstatusd-*`, `*-lsp`) remain exempted.
- Wired `s.acpCanReopen` capability detection in `copilotOpen` (`internal/codersessions/copilot.go`) and added `copilot` alongside `grok` in `isResumable` and startup launcher recognition (`internal/codersessions/sleep.go`) after merging `origin/master`.
- Added regression tests for `assetsServer.js`, `eventsServer.js`, `paymentsServer.js`, `slangServer.js`, and `cargopls` in `internal/codersessions/sleep_test.go`.

Installs: none.
Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` in throwaway `HOME` (exit 0); `go test -race -count=3 ./internal/codersessions` (3/3 pass); `git diff --check origin/master...HEAD` (clean).

## factory · review · 2026-12-27 18:23
head: 770fe128a1fd5c9d366da88fb71c4a76dbe0436b
verdict: pass
Round 3 P1 (`strings.Contains` helper-substring exemption on `assetsServer.js` / `eventsServer.js` / `paymentsServer.js`) verified fixed via exact token/contiguous-token-sequence matching and regression tests; `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` and `go test -race -count=3 ./internal/codersessions` pass in throwaway `HOME`. Moved directly to `ready/` per owner instruction.

## factory · 2026-12-27 18:52
Merged into `master` at `60ed1131e80264ab5cf9759626b419ab909a0e5f` (pushed at `ab8c0957976ae85bf41416cda2ad601931821cdb`).
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT368-idle-coder-cli-auto-sleep-and-wake` not deleted (ship has no clean action).
