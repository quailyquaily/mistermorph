---
title: Filesystem Roots
description: What workspace_dir, file_cache_dir, and file_state_dir mean, and how Mistermorph uses them.
---

# Filesystem Roots

Mistermorph uses three different filesystem roots for three different jobs:

- `workspace_dir`: the attached project directory for the current session or topic.
- `file_cache_dir`: rebuildable cache files.
- `file_state_dir`: persistent runtime state.

Keep them separate. The model behaves better when the project tree, temporary files, and runtime state do not blur together.

## The Three Roots

| Root | What it means | Typical contents | Persistence |
|---|---|---|---|
| `workspace_dir` | The active project tree the agent treats as its working directory. Can be set globally via `workspace_dir` in config or overridden per topic, job, or CLI session. | source code, docs, config files, project notes | user-managed |
| `file_cache_dir` | Rebuildable files created while the system runs | downloads, temporary conversions, fetched artifacts, generated media | safe to prune |
| `file_state_dir` | Durable databases and files that preserve agent state across restarts | `agent.db`, `memory.db`, `usage.db`, `journal/journal.db`, `worktrees/`, skills, plugins, guard state | keep persistent |

By default:

- `file_state_dir` is `~/.morph` (override via `--state-dir` or `MISTER_MORPH_FILE_STATE_DIR`)
- `file_cache_dir` is `~/.cache/morph`
- `workspace_dir` is empty by default (no global workspace unless configured via `workspace_dir` / `MISTER_MORPH_WORKSPACE_DIR` or attached to the session/topic)

## How `workspace_dir` Is Attached

In CLI chat:

```bash
morph chat --workspace .
```

Current behavior:

- `morph` / `morph chat` attaches the current working directory by default.
- `morph chat --workspace <dir>` (or `morph run --workspace <dir>`) attaches a specific directory.
- `morph chat --no-workspace` (or `morph run --no-workspace`) starts without a workspace attachment.
- Inside chat or Console, `/workspace`, `/workspace <dir>`, and `/workspace detach` inspect or change the conversation's workspace attachment (detaching reveals the configured global `workspace_dir` default, if set).

Other runtimes can provide `workspace_dir` in their own way. The important point is the same: `workspace_dir` describes the project tree for the current conversation, not the global state home.

## Path Aliases

These aliases make the target root explicit:

- `workspace_dir/...`
- `file_cache_dir/...`
- `file_state_dir/...`

Use them when you want to avoid ambiguity, especially in prompts, scripts, or tool parameters.

## How Tools Resolve Paths

### `read_file`

- Relative paths resolve under `workspace_dir` when one is attached.
- Without a workspace attachment, relative paths resolve under `file_cache_dir`.
- Aliases can force a specific root.

### `write_file`

- Relative paths resolve under `workspace_dir` when one is attached.
- Without a workspace attachment, relative paths resolve under `file_cache_dir`.
- Writes are restricted to `workspace_dir`, `file_cache_dir`, or `file_state_dir`.
- Aliases can force a specific root.

### `edit_file`

- Resolves paths and restricts writes exactly as `write_file` does.
- The file must already exist, and the files `read_file` denies are refused.

### `bash` and `powershell`

- Command text can use `workspace_dir`, `file_cache_dir`, and `file_state_dir` aliases.
- When shell `cwd` is omitted and `workspace_dir` exists, the shell starts there by default.

This is why `workspace_dir` matters even when you are not explicitly calling `read_file` or `write_file`.

## Managed Git Worktrees

To let parallel Console work threads, direct coding CLIs, or orchestration plugins edit the same Git repository without colliding, pass `worktree: "new"` to `work_thread` or `morph plugins topic create` (or call `POST /workspace/worktrees`):

- **Location & branches**: Managed worktrees live under `file_state_dir/worktrees/<id>` on a fresh `morph/<suffix>` branch, tracked in `agent.db` with their resolved main repository root (`repo_root`) and optional monorepo subdirectory (`rel_subdir`).
- **`.worktreeinclude` with pure-Go Copy-on-Write**: Gitignored files or directories listed in the repository's `.worktreeinclude` (such as `.env`, `node_modules`, or build caches) are materialized into the new worktree using native Copy-on-Write where supported (`Clonefile` on macOS APFS, `FICLONE` on Linux Btrfs/XFS) and fall back to bounded copying (`2 GiB` non-CoW byte budget and `50,000` shared entries; symlinks outside the repository are never followed).
- **Inspection & fail-closed cleanup**: `GET /workspace/worktrees` inspects each worktree's dirty files, unpushed commits, commits behind base, Git lock status, and active sessions; `DELETE /workspace/worktrees/{id}[?force=true]` fails closed with HTTP `409 Conflict` when any blocker is present (`not_managed`, `git_locked`, `active_session`, `dirty`, `unpushed_commits`, `git_unknown`), and always refuses `not_managed` paths (such as primary checkouts) even with `force=true`.

## Practical Rules

- Put the repo or project you want the agent to edit in `workspace_dir`.
- Put temporary downloads and throwaway generated files in `file_cache_dir`.
- Put contacts, installed skills, task state, and other durable runtime files in `file_state_dir`.

## Related Pages

- [CLI Flags](/guide/cli-flags)
- [Config Fields](/guide/config-reference)
- [Built-in Tools](/guide/built-in-tools)
- [Config Patterns](/guide/config-patterns)
