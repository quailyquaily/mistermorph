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
