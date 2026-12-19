---
branch: factory/FT322-plugin-hook-command-alias
round: 1
---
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

## factory · plan · 2026-12-19 13:27
**Behaviour:** For bash and powershell hooks, add command from a string cmd only when command is absent. Preserve cmd and existing command, and leave missing or non-string cmd unchanged; retain the path alias.

**Design:** Construct the alias centrally on the copied hook input in toolPayload for all three tool events, without mutating the original tool call or changing validation, guard, approval, logs or storage.

**Scope:** Hook payload implementation, tests and documentation only. No tool schema changes.

**Decisions:** Existing command takes precedence regardless of value. Other tools remain unchanged.

**Checking:** Table-driven payload and non-mutation tests, a real blocking PreToolUse hook, event coverage, documentation, and configured tests.

## factory · 2026-12-19 13:38
Built and pushed eb71b33a. Added hook-only command alias, table-driven and hook integration tests, and documentation. No unpinned installs; no UI changes.

Tests: targeted plugin tests pass. The full suite passes with MISTERMORPH_RUN_SOURCE unset; with the cron environment inherited, the configured suite fails in pre-existing achievements tests because those tests inherit MISTERMORPH_RUN_SOURCE=cron: `TestAchievementsCanvas: state totals remain zero`. The coder reproduced the environment-dependent failure and identified the pre-existing achievements hook guard. Review should check this failure and its attribution.

## factory · review · 2026-12-19 13:43
head: eb71b33ac2ab213423aa8f337fa537e0ee53e6d1
verdict: pass
notes:
- Configured tests pass with MISTERMORPH_RUN_SOURCE unset. With it set to cron, TestAchievementsCanvas and TestAchievementsBadges fail on both the branch and base; this is a pre-existing environment-dependent failure.

## factory · 2026-12-19 16:11

Shipped: merge 7d6224d946690bd64755c4580265ac531a2d67e5, tag v0.3.201. No linked issues or PRs; branch retained. Configured Go tests and nsh check passed. Console suite: 17 files / 32 failures with nsh 0.9.0, all 32 reproduced on base; changed Console tests passed.
