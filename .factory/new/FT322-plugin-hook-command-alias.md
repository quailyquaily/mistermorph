# Plugin hooks: give tool hooks the shell command as `command`

## lyric · 2026-12-19 12:20
A plugin's `PreToolUse` and `PostToolUse` hooks get the tool's parameters as `tool_input`. Our `bash` and `powershell` tools name their command `cmd`, while Claude Code's Bash tool names it `command`. A hook written for Claude Code reads `tool_input.command`, finds nothing here, and silently does nothing: a gate that should refuse a command lets everything through. We already add `file_path` beside `path` for the same reason (`toolPayload` in `internal/plugins/runtime.go`). Do the same for the command. Do not rename the tools' own `cmd` parameter.

### Expected behavior
- For `bash` and `powershell`, the `tool_input` given to tool hooks (`PreToolUse`, `PostToolUse`, `PostToolUseFailure`) also has `command`, with the value of `cmd`. `cmd` stays, so plugins that read it keep working.
- `command` is added only when the tool's parameters have a string `cmd` and no `command` of their own. No other tool's input changes.
- The alias exists only in what hooks receive. The tool's schema, what the model is told, stored tool calls, logs, guard checks and approvals are unchanged.

### Acceptance checks
- Table-driven tests of the hook payload: `bash` and `powershell` with `cmd`; a call without `cmd`; input that already has `command`; another tool with a `cmd`-like field left alone; `path` still gives `file_path`.
- A test that a `PreToolUse` command hook reading `tool_input.command` can refuse a `bash` call.
- `docs/plugins.md`: the sentence on `tool_input` in the Hooks section names `command` beside `file_path`, and says for which tools.
- The repository's configured tests pass.
