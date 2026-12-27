# Workspaces: managed parallel Git worktrees with pure-Go Copy-on-Write (`Clonefile` / `FICLONE`), `.worktreeinclude`, and fail-closed cleanup

## lyric · 2026-12-28 01:05

Code facts below were read at `origin/master@cec035697` (2026-12-28).

### Problem

Today in `mistermorph`, Solo `work_thread` (`internal/ownertools/threads.go`) and `coder` sessions (`agent/coder_tool.go:67`, `internal/codersessions/sessions.go:33`) bind directly to a single checkout directory (`workspace_dir`). When multiple parallel work threads, subagents, or external coding CLIs work on the same repository simultaneously, they either block serially on `(backend, cwd)` or overwrite each other's uncommitted files and branches in the owner's primary checkout.

We need a first-class, pure-Go managed Git worktree facility inside `internal/workspace`—accelerated by filesystem Copy-on-Write where supported—so parallel threads and orchestration plugins can provision isolated checkouts in milliseconds without dirtying the primary working tree or duplicating gigabytes of disk blocks.

### Required behaviour

#### 1. Managed Git worktree store & provisioning (`internal/workspace/worktree.go`)

- Persist managed worktrees in `agent.db` (`managed_worktrees` table in `internal/agentdb`, keyed by `id`):
  - Fields: `id`, `repo_root`, `worktree_dir`, `branch`, `base_ref`, `base_sha`, `origin_scope` (e.g. `console:<topic_id>` or `plugin:<name>`), `created_at`, `last_used_at`.
- `CreateWorktree(ctx, CreateWorktreeOptions) (ManagedWorktree, error)`:
  - Verify `SourceDir` is inside a valid Git repository (`git rev-parse --show-toplevel` and `--git-common-dir`), resolving any subdirectory relative offset `relSubdir` so if `SourceDir` was `<repo>/packages/web`, the returned `WorkspaceDir` points to `<worktree>/packages/web`!
  - Allocate `<file_state_dir>/worktrees/<repo-slug>-<short-id>` and branch `morph/<slug>-<short-id>` (or caller-supplied validated branch suffix) starting from `BaseRef` (default `HEAD`).
  - Run `git worktree add -b <branch> <worktree_root> <base>` with bounded timeout and sanitized Git environment.
  - Record the new worktree in `managed_worktrees` and `RecordUse` so `workspace.ValidateDir` and `pathroots` treat it as a valid workspace root.

#### 2. Pure-Go Copy-on-Write `.worktreeinclude` materialization (`cow_darwin.go`, `cow_linux.go`, `cow_other.go`)

- After `git worktree add`, if `<repo_root>/.worktreeinclude` exists (gitignore-style patterns naming gitignored caches/env files such as `.env.local`, `node_modules`, `.cache`, `vendor` to seed into new worktrees):
  - Only materialize entries that exist in the primary checkout AND are gitignored (`git check-ignore`), rejecting any symlink or path escaping `<repo_root>`.
  - **Filesystem Copy-on-Write fast path** (using `golang.org/x/sys/unix`, zero CGO / zero external C helper):
    - **macOS (`darwin`)**: use `unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW)` on APFS (clones an entire file or directory tree atomically in one syscall with zero extra disk blocks).
    - **Linux (`linux`)**: probe same-device reflink support once per `st_dev` (cached in memory for 5 minutes) by creating an unlinked/temp 4096-byte file in `<file_state_dir>/worktrees/.cow-probe-*` and testing `unix.IoctlFileClone(dstFD, srcFD)` (`FICLONE`), so Btrfs, bcachefs, and reflink-enabled XFS succeed while `reflink=0` XFS/ext4 cleanly report unsupported. Clone directory trees into a staging path using `FICLONE`, preserving mode bits (creating intermediate dirs `0700` while populating read-only package trees, then restoring perms) and atomically renaming into place.
    - **Fallback (Windows / ext4 / cross-device)**: regular bounded file copy, enforcing a strict pre-copy budget of **`maxCopyBytes = 2 << 30` (2 GiB)** and **`maxCopyEntries = 50_000`** (CoW-cloned files charge `0` bytes against `maxCopyBytes` and `1` entry against `maxCopyEntries`). Exceeding the budget skips the oversized pattern with a logged warning rather than failing worktree creation.

#### 3. Base-drift inspection & 16-gate fail-closed cleanup (`RemoveWorktree`)

- `InspectWorktree(ctx, idOrDir)` reports: `dirty_files` (`git status --porcelain`), `unpushed_commits` (commits ahead of base/upstream), `behind_base_count` & up to 5 recent base commit subjects (`BaseDrift`, useful for worker prompts), and `git_locked`.
- `RemoveWorktree(ctx, idOrDir, RemoveWorktreeOptions)`:
  - **Fail-closed by default (`Force == false`)**: refuse removal with a typed blocker reason if ANY of the following hold:
    1. Path is not a recorded `managed_worktrees` entry under `<file_state_dir>/worktrees/` (never touch the user's primary checkout or external manual worktrees!).
    2. `git worktree list` shows the worktree is locked.
    3. Any topic/task or `codersessions` process is currently active in `worktree_dir`.
    4. `git status --porcelain` is non-empty (dirty or untracked non-ignored files).
    5. `HEAD` has commits not reachable from `base_ref` or any remote tracking branch (`unpushed_commits`).
    6. Git status fails (`git_unknown`).
  - Before `git worktree remove`, safely `os.Remove` any top-level symlinks inside the worktree verified via `os.Lstat` (`ModeSymlink`) so shared directory links are never traversed. Then run `git worktree remove` (`--force` only when `opts.Force == true`), `git worktree prune`, delete the `morph/...` branch if fully merged (or `Force`), and delete the `managed_worktrees` row.

#### 4. Runtime HTTP routes & `work_thread` `worktree: "new"` integration

- Add runtime HTTP endpoints in `internal/daemonruntime/server_routes_workspace.go` (and proxy in `consolecmd` if needed):
  - `GET /workspace/worktrees` — list managed worktrees with live status/blockers.
  - `POST /workspace/worktrees` — `{ "workspace_dir": "...", "title"?: "...", "base_ref"?: "..." }` → creates and returns `ManagedWorktree`.
  - `DELETE /workspace/worktrees/{id}` (`?force=true` optional) — fail-closed removal.
- Extend `work_thread` (`internal/ownertools/threads.go` & `consolecmd` thread starter):
  - Add optional parameter `"worktree": { "type": "string", "enum": ["inherit", "new"] }` (default `"inherit"`).
  - When `"worktree": "new"` is passed with a Git `workspace` (or when continuing from a topic attached to a Git workspace), provision a new managed worktree via `CreateWorktree`, bind the new work thread (including `coder` threads!) to the new worktree directory, and prepend a concise `[Worktree: <dir> on branch <branch>]` note to the thread's initial context.

#### 5. Tests

- Unit and integration tests (using throwaway `HOME` and real local `git init` repositories in `t.TempDir()`) covering:
  - Subdirectory offset preservation, `.worktreeinclude` materialization, symlink escape rejection, and copy-budget enforcement.
  - CoW probe and clone path on the current OS (`FICLONE` or graceful fallback on Linux tmpfs/ext4; `Clonefile` on macOS).
  - Every fail-closed blocker on `RemoveWorktree` (primary checkout refusal, dirty files, unpushed commits, active session lock) plus `Force: true` override.
  - `work_thread` with `worktree: "new"` running two concurrent threads against the same repo without colliding on working files.
