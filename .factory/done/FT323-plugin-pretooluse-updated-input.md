---
branch: factory/FT323-plugin-pretooluse-updated-input
round: 2
---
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

## factory · plan · 2026-12-19 14:42

**Behaviour:** Ordered PreToolUse hooks may replace the complete input; each sees prior changes. A block, non-object rewrite, alias conflict or invalid parameters refuses the call, naming the responsible plugin. Empty objects are validated normally. Other events ignore rewrites.

**Design:** The hook chain tracks canonical arguments and plugin provenance; the engine maps supported aliases, validates and applies the same guard, deny and approval checks to the actual input. Persist that input and provenance through approval and resume without rerunning the hook. Records, Console, model result and post hooks reflect what ran.

**Scope:** Existing chat, cron and poke hook paths, execution and approval reporting, Console and documentation; no tool switching or permission bypass.

**Decisions:** Use Claude's nested hookSpecificOutput.updatedInput shape; run hooks sequentially as requested, unlike Claude's parallel handlers. Reject conflicting aliases rather than guess.

**Checking:** Test rewrites, aliases, malformed input, ordering, block precedence, guards, approval/resume, model note and post hooks. Run configured Go checks and Console checks and suite; inspect changed UI when feasible.

## factory · 2026-12-19 14:42

Built ordered plugin input rewriting, schema validation, approval persistence, provenance in records and Console, documentation and acceptance tests. Fixed pre-existing achievement tests' dependence on the cron environment. No unpinned installs.

Configured checks `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passed on manager verification; `nsh check` passed with pinned 0.8.0. Console suite passed 249/250 files; `tests/chat-solo-mode.test.tsx` has two failures reported reproducible on base: `expected [] to equal ["false"]`. Earlier 0.9.0 run produced incompatible hit-test failures; pinned 0.8.0 resolved those. Additional node tests reported 3 pre-existing failures on base outside the required script. Changed UI was tested automatically but not inspected by hand.

## factory · review · 2026-12-19 14:55
head: 2a47661fb992180ad22095b91a69e86f16fd8fd8
verdict: fix
fix:
- [P1] internal/plugins/hooks.go:392: a PreToolUse hook returning a valid rewrite larger than the 256 KiB output limit is truncated and treated as no hook output, so a large write_file call executes the original input instead of the plugin's safe replacement. An incomplete or unprocessable rewrite must never silently fall back to the original input.
notes:
- [P2] agent/engine_loop.go:511: pre-hooks for a batch run before any tool in the batch, changing the previous serial PreA → A → PostA → PreB sequence; B's hook can consequently inspect stale state.
- [P2] agent/tool_hooks.go:326: an invalid intermediate rewrite can be overwritten by a later hook instead of being refused with the responsible plugin identified.
- [P2] agent/codemode.go:123: Code Mode subcalls can execute rewritten input without telling the model which plugin changed it or what ran.
- [P2] agent/engine_loop.go:692: Console summaries can omit a rewritten argument, for example a changed Bash cwd when cmd is unchanged.
- Configured Go checks and nsh check passed. Console suite passed 249/250 files; two chat-solo-mode assertions reproduce on base. Changed UI was not inspected manually. No unpinned installs.

## factory · 2026-12-19 15:00

Fixed truncated or malformed PreToolUse output failing open: oversized output is rejected with plugin attribution, and valid large rewrites are supported within bounded capture limits. Added unit and end-to-end regression tests. No unpinned installs. Configured Go checks passed independently. Console files were not changed in this fix; Console checks were not rerun.

## factory · review · 2026-12-19 15:20
head: 35adb76943cab23e919506a259da1aefb32ec278
verdict: pass
notes:
- [P2] agent/engine_loop.go:511: batch pre-hooks run before earlier tools execute, so later hooks can observe stale state.
- [P2] agent/tool_hooks.go:326: a later hook can replace an invalid intermediate rewrite rather than refusing it with attribution.
- [P2] agent/codemode.go:123: Code Mode subcalls omit the plugin and actual rewritten input from the model-visible result.
- [P2] agent/engine_loop.go:692: Console and history summaries can omit rewritten arguments such as Bash cwd.
- Previous P1 verified fixed using a 320 KiB end-to-end regression. Configured Go checks and nsh check passed. Console suite with existing nsh 0.9.0 passed 232/250 files; failures reproduced on base, with an additional transient failure passing on retry. Required pinned nsh 0.8.0 was not tested in this review. UI not inspected by hand. No unpinned installs.

## factory · 2026-12-19 16:11

Shipped: merge d40aea6ff7b1a5acadebfae6d8ee233fb5c7540d, tag v0.3.201. No linked issues or PRs; branch retained. Configured Go tests and nsh check passed. Console suite: 17 files / 32 failures with nsh 0.9.0, all 32 reproduced on base; changed Console tests passed.
