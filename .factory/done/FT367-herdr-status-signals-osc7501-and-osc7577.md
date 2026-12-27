---
branch: factory/FT367-herdr-status-signals-osc7501-and-osc7577
round: 2
---
# Terminal & Herdr integration: `$HERDR_PANE_ID` / `$HC_TERMINAL_SOCKET` status signals, `OSC 7501` Program Status Protocol, and `OSC 7577` Program Resume Protocol

## lyric · 2026-12-26 23:45

Code facts below were read at `origin/master@9c02ea241` (2026-12-26).

### Problem

When users run `morph chat` or `morph run` inside modern agent-aware terminals and multiplexers (Ghostty, Rex, Contour, Otty, classic `herdr`, and `herdr-core` / Alma), the host terminal currently has no structured out-of-band signal telling it:
1. Whether `morph` is actively `working`, `blocked` waiting on user permission/question/password, `done`, `error`, or `idle` (`OSC 7501 — Program Status Protocol` and Herdr pane/socket signals).
2. How to automatically resurrect the exact `morph chat --topic <id>` conversation after a terminal/multiplexer restart or machine reboot instead of dropping back to an empty login shell (`OSC 7577 — Program Resume Protocol`).

### Required behaviour

Create a clean, dependency-light package `internal/termstatus/` and wire it into `cmd/mistermorph/chatcmd/` (both local and `--runtime-url` remote modes) and `cmd/mistermorph/runcmd/`.

#### 1. Controlling-TTY writer & output safety invariants (`internal/termstatus/tty.go`)

- **Never corrupt stdout data streams or Bubble Tea layout**:
  - Open the controlling terminal directly (`/dev/tty` on Unix; `CONOUT$` on Windows) when available, falling back to `stderr` **only** when `stderr` is a real TTY (`term.IsTerminal(fd)`). **Never** write OSC sequences to `morph run`'s `os.Stdout` (which emits `--json` / task output at `cmd/mistermorph/runcmd/run.go:462`), and **never** route OSC sequences through Bubble Tea's `tea.Println` / `ansi.Hardwrap` transcript pipeline (`cmd/mistermorph/chatcmd/bubble.go:634-662`), which would wrap or split escape sequences.
  - Suppress raw OSC emission when no TTY is attached or `TERM == "dumb"` (Herdr socket/CLI reporting still runs if `$HERDR_PANE_ID` / `$HC_TERMINAL_SOCKET` is set).
  - Serialize all writes under a `sync.Mutex` and deduplicate consecutive identical status emissions so streaming token deltas never flood the TTY.

#### 2. `OSC 7501 — Program Status Protocol` (`internal/termstatus/osc7501.go`)

- **Exact wire format**:
  `\x1b]7501;state=<state>[:kind=<kind>]:app=morph[:progress=<0..100>][:title=<b64>][:msg=<b64>]\x1b\\`
  and on deliberate exit:
  `\x1b]7501;state=clear\x1b\\`
  - Field separator is colon `:` (never `;` after `7501;`).
  - `app=morph` on all non-`clear` status reports.
  - `title=` and `msg=` encode UTF-8 strings with **standard padded RFC 4648 Base64 (`base64.StdEncoding.EncodeToString`)** with no line wraps. Clamp raw UTF-8 before encoding so decoded `title <= 192` bytes, decoded `msg <= 2048` bytes, and total escape sequence `<= 4096` bytes.
  - `progress=<0..100>` integer emitted when plan step progress is known (`plan_create` active/completed steps ratio).
- **Exact lifecycle mapping**:
  - `state=working` (`msg` = active tool name or `"Thinking..."`, optional `progress=`): while an agent turn is executing (`thinkingMsg{on: true}` / `startChatTurn` in `chatcmd`, active execution in `runcmd`).
  - `state=blocked:kind=permission` (`msg` = tool summary): when waiting on a Guard / forced-approval prompt (`approvalMsg` in `chatcmd/bubble.go:460-466`).
  - `state=blocked:kind=question` (`msg` = question prompt): when waiting on an `ask_user` / coder clarifying question (`chatPromptQuestion` in `chatcmd/prompt.go`, or `morph run --interactive` Ctrl-C stdin prompt in `runcmd/run.go:342-347`).
  - `state=blocked:kind=auth` (`msg` = command elevation summary): when waiting on an `elevated` sudo/UAC password prompt (`chatPromptElevation` in `chatcmd/prompt.go`).
  - `state=error` (`msg` = concise single-line error): when a turn ends with an unrecovered error (excluding user `context.Canceled` / `/stop`).
  - `state=idle`: when `morph chat` is at the interactive composer ready for user input (startup `Init()`, after `/stop`, or once user acknowledges/types; after a successful turn completes in `morph chat`, either emit `state=idle` or `state=done` -> `state=idle` on next keystroke; ensure `herdr-core` sees the pane no longer working/blocked).
  - `state=clear`: unconditionally emitted in `defer` / `Close()` when `morph chat` or `morph run` exits so the parent shell never inherits a stale `working`/`blocked`/`error` badge.

#### 3. `OSC 7577 — Program Resume Protocol` (`internal/termstatus/osc7577.go`)

- **Gate**: read `token := os.Getenv("OSC7577_TOKEN")`. **If `token == ""` emit nothing.**
- **Exact wire format & MAC calculation**:
  - Register / update resume command:
    `body := fmt.Sprintf("pid=%d:time=%d:argv=%s:cwd=%s", os.Getpid(), now.Unix(), argvCSV, b64(cwd))`
    where each element of `argv` is individually encoded with **`base64.StdEncoding.EncodeToString([]byte(arg))`** and joined by `,` (`argvCSV`), and `cwd` is `base64.StdEncoding.EncodeToString([]byte(cwd))`.
  - Clear resume state on deliberate exit (`/quit`, `/exit`, `Ctrl+D`, `Ctrl+C` quit in `morph chat`):
    `body := fmt.Sprintf("pid=%d:time=%d:clear=1", os.Getpid(), now.Unix())`
  - **MAC** (plain SHA-256 over `body + ":" + token`, **NOT** HMAC, per the OSC 7577 spec):
    `sum := sha256.Sum256([]byte(body + ":" + token))`
    `seq := fmt.Sprintf("\x1b]7577;%s:mac=%x\x1b\\", body, sum)`
- **Dynamic topic tracking in `morph chat` (`cmd/mistermorph/chatcmd/`)**:
  - Do **not** register `OSC 7577` for one-shot `morph run` (one-shot tasks should not re-execute on terminal restart).
  - In `morph chat`:
    - Construct deterministic resume `argv`: `[exePath, "chat"]` + preserved explicit session CLI flags (`--config`, `--state-dir`, `--runtime-url`, `--profile`, `--provider`, `--model`, `--workspace`, `--no-workspace`) + `["--topic", activeTopicID]` whenever `activeTopicID != ""`.
    - Emit initial `OSC 7577` registration on `morph chat` startup (`--topic <id>` if passed, else bare `morph chat` until a topic exists).
    - Re-emit updated `OSC 7577` immediately whenever `topicID` is first created on the first user message (`local_topics.go:132-154` and `remote.go`), switched (`/topic switch <id>`, `/topics` picker, `/solo` -> `--topic _solo`), or reset (`/topic new` -> omits `--topic` until next message creates one).
    - On deliberate interactive exit (`quitMsg` / clean `runChat` return), emit `clear=1` so `herdr-core` / terminal does not resurrect a closed chat; if `morph chat` is killed by `SIGTERM`/`SIGHUP`/crash during terminal restart, `clear=1` is **not** sent so the terminal resumes `morph chat --topic <activeTopicID>` automatically!

#### 4. Herdr (`$HERDR_PANE_ID`) & Herdr Core (`$HC_TERMINAL_SOCKET` / `$HC_TERMINAL_ID`) signals (`internal/termstatus/herdr.go`)

- **Classic Herdr (`os.Getenv("HERDR_PANE_ID") != ""`)**:
  - Connect to Unix socket `$HERDR_SOCKET_PATH` (or `$HERDR_SOCKET`, else `<XDG_CONFIG_HOME|~/.config>/herdr/sessions/<$HERDR_SESSION>/herdr.sock` -> `<config>/herdr/herdr.sock`; on Windows `\\.\pipe\...`), sending newline-delimited JSON RPC `pane.report_agent` (`pane_id`, `source: "morph"`, `agent: "morph"`, `state`: `"working"|"blocked"|"idle"`, plus `session_kind: "morph-topic"`, `session_value: topicID` when non-empty), falling back best-effort to `$HERDR_BIN_PATH pane report-agent` if socket path is unavailable.
  - On exit, send `pane.release_agent` (`$HERDR_BIN_PATH pane release-agent`).
- **Herdr Core (`os.Getenv("HC_TERMINAL_SOCKET") != ""` and `os.Getenv("HC_TERMINAL_ID") != ""`)**:
  - `herdr-core` natively consumes the `OSC 7501` and `OSC 7577` sequences emitted in Requirements 2 & 3!
  - Additionally, send non-blocking JSON-RPC 2.0 `terminal.label` over `$HC_TERMINAL_SOCKET` (Unix socket, or `\\.\pipe\<name>` on Windows; short `500ms` dial/write timeout, never blocking the agent loop on failure):
    `{"id":"morph:<pid>:<seq>","jsonrpc":"2.0","method":"terminal.label","params":{"terminal":"<HC_TERMINAL_ID>","labels":{"morph.topic":"<topicID>","morph.status":"<state>"}}}`
    whenever `topicID` or coarse status changes, and clear/mark idle on exit.

### Scope guard

- All terminal/socket notifications are strictly best-effort and non-blocking: a missing/dead Herdr socket or closed TTY must never fail, delay, or log noisy errors into `morph chat` or `morph run`.

### Acceptance

- [ ] `OSC 7501` emits canonical `\x1b]7501;state=...[:kind=permission|question|auth]:app=morph...\x1b\\` (padded `base64.StdEncoding` `title`/`msg`, size-capped `<= 4096B`) across `working`, `blocked` (Guard approval, `ask_user`, `elevated`), `error`, `idle`, and `state=clear` on exit.
- [ ] `OSC 7577` emits nothing when `$OSC7577_TOKEN` is unset; when set, emits canonical `pid=...:time=...:argv=...:cwd=...:mac=<sha256(body+":"+token)>` in `morph chat`, dynamically updates `--topic <id>` on first topic creation and `/topic switch` / `/solo` / `/topic new`, and emits `clear=1` on deliberate user exit (not on `SIGHUP`/crash).
- [ ] `morph run --json` stdout remains 100% pure JSON with zero escape-sequence contamination, and Bubble Tea line wrapping in `morph chat` never wraps or corrupts OSC sequences.
- [ ] `$HERDR_PANE_ID` reports `pane.report_agent` / `pane.release_agent` and `$HC_TERMINAL_SOCKET` + `$HC_TERMINAL_ID` updates `terminal.label` cleanly over mock Unix sockets in unit tests.
- [ ] Comprehensive unit tests verify wire byte sequences, Base64 padding, SHA-256 MAC vectors, topic transitions, and mock Herdr/Herdr-Core sockets; `gofmt`, `go vet ./...`, and `go test ./...` pass.

## factory · plan · 2026-12-27 07:39
Behaviour: OSC 7501 working/blocked(permission/question/auth)/error/idle/done->idle/clear and OSC 7577 gated chat-only resume (argv with preserved flags + --topic updates, clear=1 only on deliberate exit) are emitted via controlling-TTY writer (mutex+dedupe, TERM=dumb/no-TTY suppression for raw OSC only); Herdr pane.report_agent/release_agent and Herdr Core terminal.label are best-effort non-blocking over mock-verified sockets. morph run never writes OSC to stdout and never emits OSC 7577; Bubble Tea never routes OSC through its wrap pipeline.
Design: internal/termstatus owns wire formats, clamps (title<=192B decoded, msg<=2048B, seq<=4096B, padded StdEncoding base64, SHA-256(body+":"+token) MAC not HMAC), TTY writer and reporter fan-out. chatcmd owns lifecycle and resume argv/topic tracking; runcmd owns working/blocked-question/error/clear. Invariants hold across errors/retries: dedupe+serialization under one mutex, clamps before encode, clear unconditionally deferred on exit, OSC7577 clear only via deliberate-exit path.
Scope: new internal/termstatus package, chatcmd wiring, minimal runcmd wiring, unit/integration tests. Out: config keys, Console UI, never paths.
Decisions: audit and complete the previous uncommitted attempt in this worktree instead of rewriting; omit progress when no plan_create steps exist; done->idle on next keystroke (Herdr maps done to idle); Windows Herdr socket falls back to named pipes then %APPDATA%.
Checking: wire byte/base64/MAC vectors, token gate, topic transitions, mock Herdr/Herdr-Core sockets, stdout purity; gofmt check, go vet ./... and go test ./...; Windows cross-vet for internal/termstatus.

## factory · 2026-12-27 07:39
Built on factory/FT367-herdr-status-signals-osc7501-and-osc7577 at b00ca806f. Completed the previous uncommitted attempt: kept core termstatus wire/reporters and chatcmd hooks; fixed TERM=dumb TTY-open skip, Unix-socket test paths under long TMPDIR, Windows named-pipe socket resolution; completed done->idle lifecycle in chatcmd; added missing runcmd wiring (working/tool+plan progress, interactive blocked:kind=question, error excluding context.Canceled/abort, deferred clear, no stdout OSC, no OSC 7577) with chatcmd/runcmd tests.
Decisions: progress omitted without plan steps, computed as completed*100/total otherwise; chat done->idle on next keystroke/paste matching error->idle.
Installs: none.
Tests: manager re-ran gofmt check + go vet ./... + go test ./... in the worktree - pass. Coder also ran -race on termstatus/chatcmd/runcmd and GOOS=windows go vet ./internal/termstatus - pass.
Not checked: live interactive PTY on physical Windows CONOUT$/named pipes (cross-vet + unit tests only) and live GUI herdr/herdr-core binaries (mock Unix sockets/CLI fallbacks only). UI changed in chat TUI wiring but was not visually inspected; covered by chatcmd lifecycle tests.
Written outside dir: ephemeral /tmp/ft367-* dirs during termstatus Unix-socket tests (t.Cleanup removed them; none remaining after manager verification).

## factory · review · 2026-12-27 07:46
head: b00ca806f9176d50a05ce30d94295f78407d338f
verdict: fix
fix:
- [P1] internal/termstatus/reporter.go:242: `Report`, `SetTopic` and `Close` write to the TTY synchronously under lock. Reproduced by pausing Linux PTY output for 1.5s: `Report` blocked 1.5008s. When the terminal stops reading, the chat event loop and `run` execution can stall. Notifications must stay non-blocking and must not depend on timely terminal consumption.
- [P1] cmd/mistermorph/chatcmd/remote.go:302: When a remote new topic's first turn fails before first load, `refresh=false` skips error-state handling but the failed task is already stored in `m.tasks`, so later refreshes see no state change and keep reporting `idle`. Reproduced. The current task's unrecoverable error must report `error`, including on first topic binding.
- [P1] internal/termstatus/termstatus_test.go:409: Mock-socket tests close the listener right after the client writes, so the server may not yet have accepted queued connections, failing RPC-count assertions. Full-suite run failed; under `GOMAXPROCS=1` it failed 10/10 and `-count=50` failed 39 times. Tests must confirm the server received the expected messages before ending the listener.
notes:
- [P2] internal/termstatus/tty_windows.go:22: Windows named pipes are opened synchronously and `herdr.go:147` ignores the error from setting a write deadline; per current Go stdlib the handle cannot guarantee the 500ms write timeout. A blocked pipe can occupy the sole notification worker and queue later status/exit notifications behind it.
- [P2] internal/termstatus/reporter.go:466: `Close` synchronously waits up to one second. Under persistent socket/CLI timeouts, exit is delayed and the queued release/idle notifications at the tail may never be sent. Exit notification should likewise be best-effort without delaying exit.
- [P2] cmd/mistermorph/runcmd/termstatus_test.go:148: Stdout-purity test does not pass `--json`; both base and branch CLIs return `Error: unknown flag: --json`. The test proves the default success path emits no OSC in JSON output but does not cover the acceptance wording's command/plan-progress/interactive/error combinations. The missing flag is baseline behaviour.
- [P3] internal/termstatus/termstatus_test.go:498: Path test calls the current OS resolver but fixes expectations to two Unix paths; on Windows the actual result also includes two named pipes, which cross-compilation cannot catch.

Reviewer (Codex) ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` with the run TMPDIR, a throwaway HOME and isolated caches: gofmt and vet pass, full test suite fails on the P1 mock-socket race above (`TestSuppressionWithDumbTermAndNoTTYStillReportsToHerdrAndHerdrCore/dumb`: herdr RPC count 4, want 5; 0 under GOMAXPROCS=1). Targeted termstatus/chatcmd/runcmd tests (incl. `-race`) and `GOOS=windows` vet/build pass. Reproduced the PTY-blocking and remote first-turn-error defects with temporary Go overlays, without modifying the worktree (verified clean at the reviewed head). No installs. Not checked: physical Windows CONOUT$/named pipes, real Herdr/Herdr Core clients, full interactive TUI, real signal/crash end-to-end. OSC 7501 format, UTF-8 clamping, Base64, OSC 7577 MAC/token gate, topic argv updates and output isolation otherwise match the request and latest plan.

## factory · 2026-12-27 13:24
Fix round 2 on `factory/FT367-herdr-status-signals-osc7501-and-osc7577` at `4cb65cb68` (merged cleanly with `origin/master@ded54ffa`).

Resolved all Round 1 P1 findings and P2/P3 notes:
- Non-blocking TTY & socket/pipe I/O (`internal/termstatus/reporter.go`, `internal/termstatus/herdr.go`): moved TTY escape emission onto an asynchronous dedicated `ttyWorker` queue with bounded coalescing (`maxQueuedOSC = 64`) and a 2ms fast-path wait when idle, wrapped socket/named-pipe dial+write in a goroutine bounded by `ctx.Done()` so synchronous Windows named-pipe opens/writes cannot stall the worker indefinitely, and bounded `Close()` drain across both TTY and socket workers with a shared 150ms context deadline while preserving FIFO exit notifications.
- Remote first-turn failure reporting (`cmd/mistermorph/chatcmd/remote.go`): tracked `submittedTaskID` across newly created remote topics and evaluated terminal failure transitions on newly observed tasks even during the initial `refresh=false` topic load, reporting `state=error` instead of remaining `idle` (`TestRemoteChatFirstTurnFailureReportsErrorStatus`).
- Deterministic mock Unix-socket server & OS path tests (`internal/termstatus/termstatus_test.go`, `cmd/mistermorph/runcmd/termstatus_test.go`): accepted and read mock Unix-socket connections sequentially in FIFO order with explicit `waitLines` synchronization before closing listeners, pinned `resolveHerdrSocketPathsForOS("linux", ...)` / `"windows"` explicitly, and verified `morph run` stdout JSON stream purity across `plan_create` progress, tool execution, and error paths.

Decisions: preserved FIFO socket ordering on `Close()` while bounding total `Close()` wait to 150ms via shared context timeout so healthy sockets deliver all transitions and stalled TTYs/pipes never block exit.
Installs: none.
Tests: `GOMAXPROCS=1 go test -count=50 ./internal/termstatus` (50/50 pass), `go test -race ./internal/termstatus ./cmd/mistermorph/runcmd ./cmd/mistermorph/chatcmd` (pass), `GOOS=windows go vet ./internal/termstatus` (pass), and `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` with throwaway `HOME` (exit 0).
Not checked: live interactive PTY on physical Windows `CONOUT$`/named pipes and live GUI `herdr` / `herdr-core` binaries (covered by mock sockets, stalled-writer/stalled-pipe tests, and cross-OS vet). UI wiring in chat TUI was not visually inspected.

## factory · review · 2026-12-27 14:10
head: 4cb65cb689419a9683277aa0f2a0d97ba8bdb4a5
verdict: pass
notes:
- [P2] cmd/mistermorph/chatcmd/remote.go:775: a rejected submission (HTTP 403) returns terminal status to idle while the UI displays an authentication failure (reproduced with a temporary overlay probe). Explicit submission failures should report error, excluding cancellation.
- [P3] cmd/mistermorph/chatcmd/termstatus_test.go:123: several assertions read asynchronous TTY output immediately after an update; the 2 ms fast-path wait does not guarantee delivery. Tests should synchronize before inspecting output. No failures observed in 500 repetitions.
- [P3] internal/termstatus/herdr.go:149: the timeout bounds the worker's wait, but a Windows pipe operation that ignores cancellation can leave its goroutine blocked. The original worker-stall problem is resolved.
Reviewer (Codex) verified all round-1 P1s resolved at 4cb65cb68: stalled-TTY non-blocking handling and mock-socket receipt synchronization (GOMAXPROCS=1 go test -count=50 ./internal/termstatus pass), remote first-turn failure reports error and persists across refresh (go test -count=500 for lifecycle/first-turn tests pass). Full test command `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` pass exit 0; go test -race ./internal/termstatus ./cmd/mistermorph/chatcmd ./cmd/mistermorph/runcmd pass; GOOS=windows go vet for those packages pass; git diff --check pass. No installs. Not checked: live Windows PTY and named pipes, real Herdr binaries, visual TUI rendering, unsupported baseline --json flag. No P0/P1 findings, so the item moves to ready/.

## factory · 2026-12-27 18:01
Merged into `master` at `f792dd37a8b5949b9469ee068cd46cb406398e6f`.
Tagged: none (merged without release tag as requested).
Closed: none (no linked issue or PR).
Branch `factory/FT367-herdr-status-signals-osc7501-and-osc7577` not deleted (ship has no `clean` action).
