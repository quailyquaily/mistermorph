---
branch: factory/FT375-workspace-managed-git-worktrees-and-cow-clone
round: 3
---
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

## factory · plan · 2026-12-28 03:12
Behaviour: a new managed-worktree facility in internal/workspace on *Store: CreateWorktree verifies a git repo (show-toplevel + git-common-dir), preserves the subdirectory offset (SourceDir <repo>/packages/web to WorkspaceDir <worktree>/packages/web), allocates <stateDir>/worktrees/<slug>-<shortid> on branch morph/<slug>-<shortid> (or validated caller suffix) from BaseRef (default HEAD), runs git worktree add with sanitized env and a 60s timeout, records a managed_worktrees row (new appended migration) and RecordUse; any failure rolls back the partial worktree and row. .worktreeinclude entries are materialized only if present, gitignored (git check-ignore), non-symlink and inside the repo (wildcards expanded, escapes rejected); COW fast path via unix.Clonefile (darwin) / FICLONE with a per-device 5-minute probe (linux), staged atomic rename; plain-copy fallback under maxCopyBytes=2GiB / maxCopyEntries=50000 (COW files charge 0 bytes), oversized patterns skipped with a warning, creation still succeeds. InspectWorktree reports dirty files/count, unpushed commits, behind-base count + subjects, git_locked and blocker codes. RemoveWorktree is fail-closed unless Force: not_managed, git_locked, active_session, dirty, unpushed_commits, git_unknown all block; top-level symlinks are removed via Lstat only, then worktree remove/prune, merged morph/ branch deletion, row deletion. HTTP: GET/POST /workspace/worktrees and DELETE /workspace/worktrees/{id}?force=true in daemonruntime (conflict returns 409). work_thread gains worktree: inherit|new (default inherit; refused with topic_id): consolecmd starter provisions before topic creation, binds coder and model threads alike, prepends [Worktree: <dir> on branch <branch>], and origin_scope becomes console:<topic>. Empty/first-run/no-git cases error precisely and create no topic.
Design: internal/workspace owns git, COW and DB rows; injected ActiveCheck keeps it free of runtime imports. daemonruntime owns route func types and blocked-error mapping. consolecmd supplies worktreeActive (codersessions busy CWDs via new ActiveCWDs() plus queued/running/pending topic workspaces) wiring Store.ActiveWorktreeCheck, and provisions in startSoloThreadWithOrigin before topic creation. Invariants: a primary checkout is never removed; no worktree is left half-registered; ownertools exemption is recorded roots only, after deny_paths.
Scope: internal/workspace (+migration), internal/daemonruntime routes, internal/ownertools work_thread param, internal/codersessions ActiveCWDs, consolecmd wiring + solo starter, tests. Out: no Console UI changes, no plugin host API (FT376), no new config keys.
Decisions: provisioning lives in the consolecmd starter, not ownertools Execute; HTTP origin_scope is runtime:http; caller suffix becomes morph/<suffix> after check-ref-format; warnings returned not persisted; a worktree provisioned before a failed acceptTask stays recorded and removable.
Checking: hermetic tests with real git init repos and throwaway HOME: subdir offset, .worktreeinclude + symlink/escape/budget, COW probe + fallback, every RemoveWorktree blocker + Force, route codes, schema stability and two concurrent new worktrees. Manager re-runs gofmt + vet + targeted packages + darwin/windows cross-builds.

## factory · 2026-12-28 03:12
Built on factory/FT375-workspace-managed-git-worktrees-and-cow-clone at 3e575f101 (three commits on origin/master cec035697). Managed worktrees in internal/workspace (create/inspect/remove fail-closed, .worktreeinclude with Clonefile/FICLONE COW and 2GiB/50000-entry copy budget, managed_worktrees migration), /workspace/worktrees HTTP routes wired by consolecmd (active check via codersessions ActiveCWDs + running topic workspaces), and work_thread worktree new provisioning in the Solo starter with the [Worktree: ...] note. Decisions: HEAD base resolved in repo_root for drift checks; acceptTask failure after provisioning leaves worktree recorded and removable. Installs: none. Tests: gofmt clean, vet pass, workspace/daemonruntime/ownertools/codersessions/agentdb packages and consolecmd worktree tests pass (manager re-ran targeted packages + cross-builds; coder ran full suite green). Not checked: live reflink on this ext4/tmpfs host (probe unsupported, copy fallback exercised; darwin/windows by cross-compile only); no Console UI touched. No paths written outside worktree/TMPDIR other than shared caches.

## factory · review · 2026-12-28 03:17
head: 3e575f101a8a551cf76fae24d9cb9d142751bda7
verdict: fix
fix:
- [P1] internal/workspace/cow.go:107: COW success skips the entry/byte budget check entirely, so on reflink-capable filesystems a `.worktreeinclude` directory with more than 50000 entries is still fully materialised. COW may charge 0 bytes, but files and directories must count against the shared 50000-entry budget, and over-budget patterns must be skipped with a warning.
- [P1] internal/workspace/worktree.go:213: when `git worktree add` itself fails (e.g. a post-checkout hook exits 1), CreateWorktree returns before the rollback defer is registered, leaving the partial worktree directory and branch with no `managed_worktrees` row. A failed create must clean up the worktree and branch it just made.
- [P1] internal/workspace/worktree.go:631: RemoveWorktree (non-Force) unlinks top-level symlinks before `git worktree remove`, including git-tracked symlinks; a clean worktree then shows ` D link` and removal fails with exit 128. A clean worktree must remove normally, and a failed removal must not destroy tracked files — only untracked/ignored symlinks may be pre-removed, or restore on failure.
- [P1] cmd/mistermorph/consolecmd/worktrees.go:74: the active-session check uses per-status `List` (default limit 20, stealth topics excluded), so a stealth topic (or a task past the first page) actively using a clean managed worktree is missed and a plain DELETE can remove it under the live session. The check must cover every queued/running/pending task regardless of topic visibility or pagination.
- [P1] internal/workspace/worktree.go:427 + internal/ownertools/workspaces.go:285: the state-dir exemption is granted on lexical path prefix alone (`IsManagedWorktreeDir(dir)` / `(real)`), so a symlink inside a managed worktree pointing at another state-dir subdirectory passes the `workspace_use` check and escapes into state files. The exemption must require the resolved real directory to still be inside a recorded managed worktree.
notes:
- [P2] internal/workspace/worktree.go:243: relSubdir escape is checked lexically only; if BaseRef replaces the source subdir with a symlink to outside, MkdirAll and later binding follow it out of the worktree. Resolve the workspace dir and require it inside the worktree.
- [P2] internal/workspace/worktree.go:745: BaseRef expressions like `@` resolved against the new worktree's HEAD make the worktree its own baseline, masking unpushed commits. Resolve drift refs in repo_root.
- [P2] cmd/mistermorph/consolecmd/solo_worktree_test.go:58: the two worktrees are created sequentially, concurrency is not exercised; no tests for git_unknown, COW entry over-budget, create-failure rollback, or tracked top-level symlink removal. Add coverage for the fix items.
- [P3] Live macOS Clonefile and reflink-capable Linux filesystems not exercised on this host; migration is append-only (no existing migration edited).
- Tests: `gofmt -l .` clean, `go vet ./...` pass, `go test ./...` pass (183 packages, 21 no-test packages) on head 3e575f101. Installs: none.

## factory · 2026-12-28 06:25
Fix round 2 built on factory/FT375-workspace-managed-git-worktrees-and-cow-clone at b5d428747 (two new commits 844dd6e97, b5d428747 on 3e575f101). Fixes all five review P1s at root cause: shared includeCopyBudget counts COW files/dirs against the 50000-entry budget (0 bytes) with bounded walks and rollback on fallback overflow (cowCloneFunc hook makes COW accounting testable without reflink); CreateWorktree pre-checks dir/branch existence and registers rollback before git worktree add, and startSoloThreadWithOrigin rolls back a provisioned worktree if topic/task admission fails; non-Force RemoveWorktree pre-unlinks only untracked+gitignored top-level symlinks and restores them on failure, never tracked links; active-session check now uses ConsoleFileStore.ActiveTasks() (all queued/running/pending, stealth included, fail-closed on lock error) plus live execution workspace tracking; IsManagedWorktreeDir/checkAllowedDir require EvalSymlinks real path strictly inside a recorded managed worktree. P2s also addressed: relSubdir resolved segment-by-segment inside the worktree, BaseRef drift resolved in repo_root, tests added for git_unknown, COW over-budget, hook-failure rollback, tracked symlink removal, incognito/past-page active blocking, symlink-escape exemption, and barrier-synchronized concurrent provisioning. Decisions: GOTOOLCHAIN=auto against cached go1.27.5; ActiveTasks lock failure fails closed. Installs: none. Tests: coder ran full suite green; manager re-ran gofmt (clean), vet on touched packages, workspace/ownertools/daemonruntime/codersessions/agentdb packages, consolecmd worktree tests, and darwin/windows cross-builds of internal/workspace — all pass. Not checked: native darwin Clonefile execution and Windows junction cases on this Linux host (cross-compile + injected COW path only); no Console UI touched. No paths written outside worktree/TMPDIR other than shared caches.

## factory · review · 2026-12-28 06:29
head: b5d428747997da72c8c767b8407e82ebec239f54
verdict: fix
fix:
- [P1] internal/workspace/worktree.go:537: dirty check runs `git status --porcelain=v1` with no `--untracked-files=all`, so a repo config `status.showUntrackedFiles=no` hides untracked non-ignored files; manager reproduced the git semantics (plain porcelain empty, `--untracked-files=all` shows the file) and the coder reproduced a plain (non-Force) removal deleting an uncommitted `new.go`. The dirty check must be independent of the repo's display config (e.g. always untracked-files=all/normal with an explicit override), so any untracked non-ignored file blocks non-Force removal.
- [P1] internal/workspace/worktree.go:705: non-Force `git worktree remove` has no retry for trees `.worktreeinclude` materialised with read-only directory modes (e.g. 0555, restored in cow.go); git fails part-way (exit 255 in the coder's repro) after deleting the worktree `.git` file and registration, leaving the directory behind while the `managed_worktrees` row is still kept — registration and filesystem diverge. Normal (non-Force) cleanup must handle the read-only dirs the create path preserves (e.g. makeTreeWritable + retry, as the Force path already does, or an fs-based fallback) and must not leave a half-removed worktree with a live row on failure.
notes:
- [P2] internal/workspace/worktree.go:159: creating B from an existing managed worktree A records A as B's `repo_root`; after A is removed, B's lock check and all cleanup git commands run with a gone cwd. Distinguish source worktree from the persistent main-repo path (resolve via the common git dir).
- [P2] internal/workspace/cow.go:649: directory copy preserves internal relative symlinks (and keeps a link when `EvalSymlinks` fails); the request said reject symlinks, while existing tests require preserving internal links. Duplicate-tree internal links staying inside the copied tree are the current contract — reconcile request wording, code and tests in the fix round, don't silently widen it.
- Verified: all five round-1 P1s are fixed at root cause (COW entry budget, create-failure rollback before `git worktree add`, tracked-symlink-safe removal with restore, `ActiveTasks()` covering stealth/past-page tasks, real-path managed-worktree exemption) and the round-1 P2s (relSubdir escape, `@` base resolution in repo_root) plus the added tests (git_unknown, COW over-budget, hook rollback, tracked symlink, concurrent provisioning) hold with no regression found.
- Tests: coder ran `gofmt -l .` clean, `go vet ./...` pass, `go test ./...` pass (183 packages, 21 no-test packages) on head b5d428747 with the run TMPDIR and a throwaway HOME, plus temp-repo repros of both P1s above; manager re-ran gofmt on touched packages and `go test ./internal/workspace/` (GOTOOLCHAIN=auto) — pass. Installs: none. Not checked: native macOS Clonefile, Windows junctions, reflink-capable Linux filesystems (cross-compile / injected COW path only, as before); no Console UI touched, worktree clean after review.
## factory · 2026-12-28 08:20
Fix round 3 built on factory/FT375-workspace-managed-git-worktrees-and-cow-clone at d06970a74 (three new commits 35b5f38b6, 4cb171079, d06970a74 on b5d428747). Both round-2 review P1s fixed at root cause: dirty check now pins --untracked-files=all (+ --ignore-submodules=none and -c status.showUntrackedFiles=all, also passed to non-Force git worktree remove) so repo/worktree/global config cannot hide untracked files; non-Force removal makes read-only dirs writable before git worktree remove, restores modes/symlinks and keeps the row if git refuses while still registered, and finishes filesystem removal + deletes the row if git already dropped registration after a verified-clean inspection. P2s also addressed: B created from managed A records the main repo owning the common git dir as repo_root (HEAD base recorded as source branch/SHA when source is a linked worktree); .worktreeinclude internal relative symlinks staying inside the copied tree are recreated as links and never followed, links whose resolution fails are left out with a warning (contract now stated in code). Design holds, no replan. Decisions: part-way git failures staged with a PATH git wrapper in tests; rows already written with a worktree as repo_root are not migrated; if finishing a part-way removal fails the row is kept for a later Force removal. Installs: none beyond repo-pinned (GOTOOLCHAIN=auto go1.27.5 into shared cache). Tests: coder ran gofmt clean, go vet ./... pass, go test ./... pass (183 packages, 0 failures); manager re-ran gofmt on touched packages, vet on workspace/consolecmd, and go test ./internal/workspace/ — pass. New tests failed on old code (showUntrackedFiles=no blocks removal at local/worktree/global scope, 0555 tree non-Force removal completes, refusal restores tree/row, dropped-registration finishes removal, B-from-A removable after A gone, symlink table). Not checked: native macOS Clonefile/Windows paths (permission/symlink tests skip there/root), real git worktree remove failing part-way after pre-emptive chmod (staged version only); no Console UI touched. No paths written outside worktree/TMPDIR other than shared caches.

## factory · review · 2026-12-28 08:25
head: d06970a74b1c09f843eab8d97dee051d2652e7d3
verdict: pass
notes:
- [P2] internal/workspace/worktree.go:786: if a managed worktree is switched to detached HEAD and the main checkout then takes its branch, plain removal succeeds for the directory and git registration but branch deletion fails, leaving the managed_worktrees row behind. After worktree cleanup, the row should match filesystem state.
- [P2] internal/workspace/cow.go:392: only the source ignore rules are checked; uncommitted .gitignore changes in the source, or a target BaseRef with different ignore rules, can leave a copied .env.local committable by `git add .` in the new worktree. A copied sensitive path should stay protected by the target worktree's ignore rules.
- [P3] cmd/mistermorph/consolecmd/solo.go:497: prepending the worktree note to the task breaks command parsing for tasks starting with /think; the worktree context should preserve existing model-routing semantics.
- Verified fixed, not regressed: round-2 P1 dirty check now pins --untracked-files=all (local/worktree/global showUntrackedFiles=no still blocks plain removal); round-2 P1 read-only (0555) trees remove cleanly non-Force, refusals restore tree/row, dropped registration finishes removal with row deleted; all five round-1 P1s (COW entry budget, create-failure rollback, tracked-symlink-safe removal, ActiveTasks stealth/past-page coverage, real-path exemption) and round-1/2 P2s (relSubdir escape, repo_root base resolution, B-from-A main-repo root, internal symlink contract).
- Tests: reviewer (Codex) ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` with isolated HOME/TMPDIR (go1.27.5): gofmt clean, vet pass, 183 packages ok, 21 no-test packages, 0 failures. No installs; working tree clean; never paths unchanged; merge-tree vs origin/master clean.
- Not checked: native macOS Clonefile, Windows junctions, reflink-capable Linux filesystems (cross-compile / injected COW path only, as in prior rounds); no Console UI touched.

## factory · 2026-12-28 12:51
Merged into master at 1e731902cbb5350df9c975c30269c03243508f77 and tagged v0.3.222. Affected package tests and the full Go checks passed. No linked issues or PRs. Branch retained (clean disabled).
