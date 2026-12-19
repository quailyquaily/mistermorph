# Plugin hooks: let a PreToolUse hook rewrite a tool's input (`updatedInput`)

## lyric · 2026-12-19 12:20
A `PreToolUse` hook can refuse a tool call today, and nothing else: `updatedInput` in its output is ignored (`docs/plugins.md` says it has no effect; `internal/plugins/hooks.go` reads only a block or a deny). Support it, so a plugin can change a call instead of only bouncing it back to the model: for example, turn a plain `git merge` into the plugin's own merge command.

Read Claude Code's hooks reference for `PreToolUse` and `updatedInput` first and follow its shape and meaning where they fit; say in the docs where we differ.

### Expected behavior
- When a `PreToolUse` hook does not block and its output carries `updatedInput` (an object), the tool runs with that input in place of the model's.
- The rewrite may use the tool's own parameter names or the names hooks are given (`file_path` for `path`, and `command` for `cmd` if that alias exists by then); map them back, and never pass a name the tool does not have.
- The rewritten input is checked exactly as the model's would be: the tool's parameter validation, guard rules, deny lists, protected paths and approvals all apply to what will actually run, and an approval card shows that input. A rewrite never skips a forced approval and cannot change which tool runs.
- A rewrite that is not an object, or that the tool's validation rejects, refuses the call with a reason naming the plugin. Do not fall back to the original input: the hook may have been making it safe.
- Hooks run in order; each sees the input as the earlier ones left it; a block from any hook wins.
- What ran is visible: the tool call's record and the Console show the input that ran and which plugin changed it, the model is told in the tool's result that a plugin changed its input and what ran, and `PostToolUse` hooks get the input that ran.
- It applies wherever `PreToolUse` hooks already run (chat, scheduled jobs, `/poke`), and nowhere else.
- `updatedInput` on any other event still has no effect.

### Acceptance checks
- Tests cover: a rewrite that runs; alias names mapped back; an invalid rewrite refused; two hooks in order; block winning over a rewrite; a rewritten call that needs approval pausing and resuming with the rewritten input; guard rules applied to the rewritten input; the model-visible note; `PostToolUse` receiving the final input.
- `docs/plugins.md`: the hooks table and the sentence listing fields without effect are updated, with what a rewrite can and cannot do, and a warning in the install section that a plugin's hooks can change what a tool runs.
- If the Console shows the change, run its checks and tests as the repository's rules say.
- The repository's configured tests pass.
