---
title: Subagents
description: Delegate isolated work with spawn, external coding CLIs (coder), roles, and subtask shell runs.
---

# Subagents

## Choosing the Right Isolation Boundary

Mister Morph provides three synchronous subtask mechanisms that keep noisy intermediate steps out of the parent conversation context:

| Entry | Engine | Best for | Returns |
|---|---|---|---|
| `spawn` | Child `agent.Engine` loop | Multi-step research, file inspection, or tool workflows with a restricted tool whitelist | `SubtaskResult` JSON envelope |
| `coder` | External coding CLI (`codex`, `claude`, `agy`, `grok`, `copilot`, `muse`) | Repository coding, refactoring, and test-fix loops delegated to a local coding CLI | `SubtaskResult` JSON envelope |
| `bash` (`run_in_subtask: true`) | Single isolated shell process | One noisy or slow shell command that needs no follow-up LLM reasoning | `SubtaskResult` JSON envelope |

> For background tasks that run asynchronously in their own topic (optionally in an isolated parallel Git worktree via `worktree: "new"` and with a qualified plugin role such as `plugin:<name>/<role>`) while you keep chatting, use the **`work_thread`** tool (always visible in Solo and ordinary Console owner topics) instead.

## Concurrency and Nesting

- **Parallel fan-out**: when a top-level task (depth `0`) emits multiple `spawn` and/or `coder` calls in a single turn, they run concurrently up to `tools.agent_max_concurrency` (default `4`, shared across both tools; `1` runs sequentially). Calls targeting the same `(coder, cwd)` session serialize in call order so they share state safely.
- **Nesting depth (`2`)**: `SubtaskMaxDepth` is `2`. If the parent includes `"spawn"` in a depth-1 `spawn` call's `tools` whitelist, that sub-agent can itself call `spawn` (sequentially) up to depth `2`. `coder` is never re-exposed inside child sub-agents.
- **Live child steering**: in Web Console or terminal chat (`/agents`, `/steer <child-id> <message>`), users can send messages directly to a running `spawn` sub-agent without stopping the parent task.
- **Plugin lifecycle hooks**: in-process `spawn` sub-agents fire plugin `SubagentStart` and `SubagentEnd` hooks (matched by `agent_type`, carrying `agent_id`, `outcome`, redacted `error`, and `usage`), in addition to wrapping every sub-agent tool call with `PreToolUse` / `PostToolUse` / `PostToolUseFailure`.
- **Approvals**: `spawn` sub-agents cannot pause for Guard approvals — if a sub-agent hits a guarded tool call, it fails immediately and instructs the parent agent to invoke that tool directly.

## `spawn`

`spawn` starts an isolated child `agent.Engine` run.

Parameters:
- `task` (`string`, required): self-contained instructions (the child does not see parent conversation history).
- `tools` (`string[]`, required): non-empty whitelist of tool names taken from the parent registry (include `"spawn"` to permit depth-2 nesting).
- `model_profile` (`string`, optional): named text-capable profile from `llm.profiles` (discoverable via `list_model_profiles`), or `"default"` for top-level `llm.*`. *(Note: passing `model` is rejected with an error; always use `model_profile`.)*
- `role` (`string`, required while `tools.agent_role_set` is set): role ID from the active role set (such as `"engineering"`, `"research"`, `"writing"`, a custom set in `agent.db`, or `"plugin:<name>"`).
- `output_schema` (`string`, optional): contract label requiring the sub-agent's final output to be valid JSON.
- `observe_profile` (`string`, optional): `default`, `long_shell`, or `web_extract`.

## `coder`

`coder` delegates a task to a local coding CLI over a non-interactive stdio/ACP session:

Parameters:
- `coder` (`string`, required unless inferred from a `coder:<backend>` role): `codex`, `claude`, `agy`, `grok`, `copilot`, or `muse`.
- `task` (`string`, required): coding instructions for the CLI.
- `cwd` (`string`, optional): working directory override.
- `role` (`string`, required while `tools.agent_role_set` is set): role ID whose prompt is prepended to the task text (roles that restrict `tools` are excluded from `coder`).

Supported coding CLIs:
- **Codex (`codex`)**: `codex app-server` (JSON-RPC over stdio).
- **Claude Code (`claude`)**: `claude -p --input-format stream-json --output-format stream-json --permission-prompt-tool stdio --session-id <uuid>` (resumed across Console turns via `--resume <uuid>`).
- **Antigravity (`agy`)**: `agy --input-format stream-json --output-format stream-json` (resumed across Console turns via `--conversation <uuid>`; sign in once in a terminal first).
- **Grok Build (`grok`)**: `grok --no-auto-update agent --no-leader stdio` (ACP over stdio; sign in with `grok login` or inject `XAI_API_KEY`).
- **GitHub Copilot CLI (`copilot`)**: `copilot --acp --disable-builtin-mcps --no-auto-update` (ACP over stdio; built-in MCP servers always disabled; sign in with `copilot login` or inject `COPILOT_GITHUB_TOKEN` — a fine-grained PAT with `Copilot Requests` permission — via `tools.bash.injected_env_vars` for headless/server runs).
- **Muse Code (`muse`)**: `muse acp -c <setting>=false …` (ACP over stdio; self-update, telemetry, remote feature configuration, cross-session messaging and computer use always off, and `muse serve` never started; sign in with `muse login` in a terminal first; install with `https://dev.meta.ai/install.sh`). It has no approval flag: with `tools.coder.bypass_approvals.muse` the session is switched to its `allowAll` mode.

Session and environment rules:
- **Session lifetime**: in a Console conversation, each `(coder, cwd)` session stays warm across tasks so subsequent turns build on prior context; outside Console, sessions last for one task.
- **Permissions**: in Console, coder permission requests and `AskUserQuestion` / plan cards appear interactively unless `tools.coder.bypass_approvals.<backend>` (`codex`, `claude`, `agy`, `grok`, `copilot`, `muse`) is `true`. Outside Console, approvals are bypassed and interactive CLI questions fail the call.
- **Clean environment**: coders launch in the `bash` tool's allowlisted environment (`powershell` on Windows) plus `tools.bash.injected_env_vars` — service secrets never leak automatically. Proxy variables, `CODEX_HOME`, `CLAUDE_CONFIG_DIR`, `GROK_HOME`, or API-billing keys / tokens (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `XAI_API_KEY`, `COPILOT_GITHUB_TOKEN`) must be listed in `injected_env_vars` when needed.
- **PATH resolution**: `tools.coder.path_extra`, then `tools.bash.path_extra`, then process `PATH`, then (when `tools.coder.path_extra` is empty) standard install directories (`~/.local/bin`, Homebrew, `nvm` Node bins, and Windows `%LOCALAPPDATA%` CLI paths).

## `bash` with `run_in_subtask: true`

Runs a single shell command inside the subtask boundary without starting a second LLM loop (`output_schema: "subtask.bash.result.v1"`, `observe_profile: "long_shell"`). Works even when `tools.spawn.enabled: false`.

## Background Work Threads (`work_thread`) and Git Worktrees

In Console owner conversations (Solo and ordinary topics), `work_thread` starts an asynchronous background topic that reports back when finished:

- **Isolated parallel Git worktrees (`worktree: "new"`)**: passing `worktree: "new"` provisions a managed Git worktree under `<file_state_dir>/worktrees/<id>` on a fresh `morph/<suffix>` branch—materializing `.worktreeinclude` entries via pure-Go Copy-on-Write (`Clonefile` on macOS APFS, `FICLONE` on Linux Btrfs/XFS, or a bounded copy fallback)—so multiple threads or direct coding CLIs can edit the same repository in parallel without colliding. See [Filesystem Roots](/guide/filesystem-roots#managed-git-worktrees).
- **Qualified plugin roles (`plugin:<plugin>/<role>`)**: `work_thread` accepts qualified `<set>/<role>` references even when `avatars.role_set` is unset or points to another set, applying the role's prompt, `model_profile` (including `coder:<backend>`), and `tools` allowlist (roles that restrict `tools` cannot run on a direct coding CLI). See [Plugins](/guide/plugins#roles).

## `SubtaskResult` Envelope

All three entries return a normalized JSON envelope:

```json
{
  "task_id": "sub_01j...",
  "status": "done",
  "summary": "subtask completed",
  "output_kind": "text",
  "output_schema": "",
  "output": "concise findings...",
  "error": "",
  "usage": "claude run: 48.2k in (31.0k cached) · 3.1k out · $0.21 at list price",
  "worker": {
    "id": "wrk_1",
    "kind": "coder",
    "name": "Builder"
  }
}
```

Optional fields include `worker` (display identity/role metadata), `usage` (coder token/cost and remaining quota summary), `user_messages` (messages steered to the child by the user), and `note`.

## Configuration and Go Embedding

```yaml
tools:
  spawn:
    enabled: true
  coder:
    enabled: false
    path_extra: []
    bypass_approvals:
      codex: false
      claude: false
      agy: false
      grok: false
      copilot: false
      muse: false
  agent_name_set: "scientists"   # scientists | musicians | artists | rare
  agent_role_set: ""             # e.g. "engineering" or "plugin:my-team"
  agent_max_concurrency: 4
```

In Go embedding via `integration`:

```go
cfg := integration.DefaultConfig()
cfg.BuiltinToolNames = []string{"read_file", "url_fetch", "spawn", "coder"}
cfg.Set("tools.spawn.enabled", true)
cfg.Set("tools.coder.enabled", true)
```

When constructing a low-level `agent.Engine` directly with `agent.New(...)`, configure engine tools via `agent.WithEngineToolsConfig(agent.EngineToolsConfig{SpawnEnabled: true, CoderEnabled: false})`.

See also:
- [Built-in Tools](/guide/built-in-tools)
- [`docs/arch/agents.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/arch/agents.md)
- [Config Fields](/guide/config-reference)

[Inspect child runs over HTTP](/developers/runtime/api/tasks#listTaskAgents)
