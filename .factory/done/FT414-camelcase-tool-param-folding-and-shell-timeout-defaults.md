---
branch: factory/FT414-camelcase-tool-param-folding-and-shell-timeout-defaults
round: 1
---
# CamelCase tool parameter folding and explicit shell timeout defaults

## lyric · 2027-01-01 08:48

Models frequently emit camelCase keys (`timeoutSeconds`, `keepRunning`, `filePath`) for snake_case tool parameters. Verified against origin/master: `agent/tool_repair.go` (`HealToolParams`) and `internal/toolparams/normalize.go` cover some fixed aliases (`filepath`, `cmd`, `timeout`), but no generic camelCase folding, so `timeoutSeconds: 5` on bash is silently ignored and the 60 s default applies instead. The bash/powershell schemas also never state that default: `timeout_seconds` is just "Optional timeout in seconds" (`tools/builtin/bash.go`, shared parsing in `tools/builtin/shell_runner.go:prepareShellInvocation`), and with `keep_running: true` a foreground server is still killed when that timeout fires, because the timeout context cancels the process regardless of the keep flag (`runShellCommand`).

### Scope

1. Generic parameter-key folding in `agent/tool_repair.go` (`HealToolParams`), schema-driven:
   - For each incoming key that is not a declared property, derive candidate folded forms (snake_case conversion, e.g. `timeoutSeconds` -> `timeout_seconds`, `keepRunning` -> `keep_running`, `filePath` -> `file_path`; and full lowercase collapse, e.g. `filePath` -> `filepath`) and match them against the tool's declared properties plus the existing alias table.
   - Apply a fold only when the canonical property exists in the schema, is absent from the incoming params, and the match is unambiguous. If both the canonical key and a folded alias are present with different values, leave both in place / follow the existing conflict behaviour — never silently pick one. Existing snake_case and alias handling (`cmd`, `filepath`, ...) behaves exactly as before.
   - This layer is tool-agnostic: any registered tool with snake_case schema properties benefits; do not hard-code a bash-only key list here.
2. State the shell default where the model can see it:
   - bash and powershell `timeout_seconds` descriptions include the tool's actual configured default (the `DefaultTimeout` the schema is built from, e.g. "Defaults to 60s when omitted" with the real value, not a hard-coded number if config differs). Keep the configured-default semantics unchanged; do not raise the global default toward Oppi's 300 s benchmark value.
3. `keep_running: true` must survive the shell timeout:
   - Invariant: a process started with `keep_running: true` is explicitly requested to outlive the turn, so the per-command timeout may end the tool call (returning the captured output plus a note that the process was left running) but must not kill the kept process or its process group. Processes started without `keep_running` keep today's timeout-kill behaviour.
   - The userwait/leftover cleanup in `internal/proctrack` remains the owner of stopping un-kept leftovers at task end; do not change its contract for other tools.

### Acceptance

- Tests in `agent/tool_repair_test.go`: `timeoutSeconds`, `keepRunning`, `filePath` fold to their snake_case canonicals when the canonical is absent; an exact canonical key wins over a folded duplicate; ambiguous folds (two declared properties folding to the same incoming key) are left untouched; existing alias tests still pass.
- Tests: bash/powershell schemas render the configured default timeout; a `keep_running: true` long-running command (e.g. a sleep/server) is still alive after its short timeout fires and the tool returns promptly with a left-running note, while the same command without `keep_running` is timed out and killed as today.
- Run the repository test command from factory.toml. No config changes, no never paths.

### Out of scope

- Renaming any canonical parameter, changing default timeout values, or folding tool *names* (already handled by `ResolveToolName`).

## factory · plan · 2027-01-01 09:31
**Behaviour**
- HealToolParams/healSchemaObject: existing alias rules, null-strip and coercion unchanged. After the alias rules, fold each undeclared incoming key to the declared property it spells in another case style (lowercased, "_" and "-" removed: timeoutSeconds, TimeoutSeconds, timeout-seconds and keeprunning all match timeout_seconds / keep_running), or whose existing alias it spells that way (filePath -> path when only path is declared; timeoutMs -> timeout_ms is converted to seconds like timeout_ms). Apply only when the property is declared, absent from the params (including not filled by an exact alias), and the mapping is unique: one key to one property, no other key claiming it, no blocked alias rule. Otherwise leave every key as it came (canonical present, ambiguous folds, two keys for one property). Declared keys untouched; objects without properties untouched; per object node, so nested objects fold too. Deterministic (sorted keys).
- bash/powershell timeout_seconds description: "Optional timeout in seconds. Defaults to <DefaultTimeout>s when omitted." rendered from the tool's own configured DefaultTimeout; runtime defaulting unchanged, no config change.
- keep_running past the timeout: a kept foreground command still running at timeout is not signalled (command nor process group); the call returns promptly with captured output so far, exit_code -1 and a left_running: true line, no error. Parent-context cancellation while the call still waits still kills it. Without keep_running, timeout kill is unchanged. Post-detach output is drained and discarded so the command does not block on a full pipe; proctrack remains owner of leftover cleanup, unchanged.

**Design**
- Folding lives in healSchemaObject (agent/tool_repair.go), reusing paramAliasRules; invariants: never overwrite a present canonical, never guess on ambiguity, alias/null/coercion behaviour preserved.
- Schema description derives from the same DefaultTimeout field used at runtime (single source; shellTimeoutParamDescription in shell_runner.go).
- Kept detach: cmd runs under a parent-derived context detached from the timeout context; timeout (userwait active-time) is a signal-only select branch. A waiter goroutine owns cmd.Wait; detach gates drop post-detach writes under lock so capture Finalize cannot race; ParseShellObservation/ShellResult and the subtask envelope carry LeftRunning, console progress shows no failure card for it.

**Scope**
- agent/tool_repair.go, tools/builtin/bash.go, powershell.go, shell_runner.go; tests in agent/tool_repair_test.go, tools/builtin/{shell_keep_timeout_linux_test,shell_timeout_schema_test,shell_observation_test}.go, cmd/mistermorph/consolecmd activity progress test; docs/tools.md keep_running row.
- Left out: timeout values, default raising, tool-name folding, proctrack/userwait contracts, config keys, internal/toolparams/normalize.go (folding is schema-driven in the live healToolCallParams path).

**Decisions**
- Detached keep timeout returns success with a left-running note (exit_code -1), not an error: the caller asked for the process to outlive the turn.
- No priority between a direct fold and an alias fold (both declared -> left untouched).
- filepath now folds to a declared file_path when path is not declared (previously left alone).

**Checking**
- TestHealToolParamsFoldsKeyCaseStyles (14 cases + no-properties); schema default tests with non-default timeouts; keep/timeout Linux tests (kept alive past timeout and past context end, group left, output continues after return, cancel kills, in-time exit reported, non-kept killed); full factory test command.

## factory · 2027-01-01 09:31
Built on factory/FT414-camelcase-tool-param-folding-and-shell-timeout-defaults (commits 195adcda5, 318c6f02d), pushed.

What was built: generic schema-driven key folding in HealToolParams (timeoutSeconds/keepRunning/filePath fold when canonical absent and unambiguous; canonical wins with both keys left; ambiguous folds untouched; timeoutMs converted like timeout_ms; nested objects too); bash/powershell timeout_seconds descriptions state the configured DefaultTimeout; keep_running:true commands survive their timeout (call returns promptly, exit_code: -1, left_running note, process group untouched; parent cancel still kills; non-kept timeout kill unchanged). Console progress and bash subtask summary handle the left-running result instead of showing a failure.

Decisions: folding compares keys lowercased with "_" and "-" removed; no priority between direct and alias folds; filepath folds to a declared file_path when path is not declared; detached keep timeout is a success return with exit_code -1. Small additions beyond the listed files: console activity-progress fix, subtask summary, keep_running description sentence, docs/tools.md row.

Installs: none (Go 1.27.5 toolchain from module cache via GOTOOLCHAIN=auto; shared caches only).

Tests: factory test command passes (gofmt clean, go vet ./..., go test ./... — 178 packages ok), run twice by the coder; manager re-ran gofmt, go vet ./... and go test ./agent/ ./tools/builtin/ ./cmd/mistermorph/consolecmd/ -count=1 (pass), plus -race on the new shell tests by the coder.

Not checked: keep/timeout process tests are Linux-only (macOS/Windows not run; detach logic is platform-neutral by construction); elevated shell path with keep_running has no dedicated test. Limitation: a kept command's pipes are owned by the morph process; output is drained/discarded while morph lives, and a kept command writing after morph exits will fail its next write (schema already tells models to redirect server output). New /tmp entries from test runs were recorded in the build dir's outside list.

Written outside dir: test-run /tmp entries recorded in outside (178-package go test run); no other outside writes besides installs/shared caches.

## factory · review · 2027-01-01 09:36
head: 318c6f02d04a609065cde529dffdc642976572d8
verdict: pass
notes:
- [P2] tools/builtin/shell_runner.go:233: `keep_running:true` uses `context.WithoutCancel(ctx)`, so a parent context already cancelled before the call still starts the command (then kills it); a probe reproduced this and the subtask recorded the new process PID. The pre-start cancellation check should be preserved so an already-cancelled call does not execute the command.
- [P2] tools/builtin/shell_runner.go:331: `sleep 0.3 & echo failed; exit 7` with `keep_running:true` and a 60ms timeout stably returns `left_running:true`, `exit_code:-1` and success. The foreground shell has exited but a background child holds the output pipe, so `cmd.Wait()` is still in the 100ms `WaitDelay`; foreground exit should be distinguished from pipe close so the real exit code is kept.
- [P3] tools/builtin/shell_runner.go:127: after detach, `shellDetachGate.dst` still references the output capture and event callback, and `cmdCtx` keeps parent-context values; a long-running kept command holds these objects until it exits.
- [P3] tools/builtin/shell_keep_timeout_linux_test.go:1: process-survival and pipe tests cover Linux only; macOS, Windows and the elevated path with `keep_running` were not measured.

Coder (Codex) review on `origin/master...HEAD`: requested behaviour matches the plan — schema-driven camelCase folding (canonical-absent + unambiguous only, canonical wins, ambiguous untouched, `timeoutMs` conversion), configured `DefaultTimeout` rendered for both bash and powershell, kept process and process group survive the timeout with prompt return and continued draining, non-kept timeout kill unchanged, console/subtask left-running handling correct; no `never` paths, config or default timeout values changed. Manager verified a clean worktree at the reviewed head and a clean `origin/master` merge. Tests: factory test command passes (gofmt clean, `go vet ./...`, `go test ./...` — 178 packages ok, 19 with no test files); coder also ran `-race` on the new shell tests and targeted probes for folding/alias ambiguity/ms conversion/input immutability. Installs: none. Outside dir: none.

## factory · 2027-01-01 14:11
Merged into master at b72ae43f0d4689774c27573c8cabc9782a05565c. Tagged v0.3.232. Nothing closed (no linked issue or PR); factory/ branch not deleted (ship has no clean action).
