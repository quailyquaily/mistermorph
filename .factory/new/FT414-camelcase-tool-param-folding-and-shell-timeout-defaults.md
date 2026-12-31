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
