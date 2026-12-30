---
branch: factory/FT409-server-git-hardening-and-untrusted-worktree-gate
round: 1
---
# Harden server-side Git execution and gate untrusted managed worktrees

## factory · 2026-12-30 20:58
Centralize and harden all server-managed `git` subprocess invocations against malicious repository hooks/config and background process starvation, and add an explicit `Untrusted` gate on managed worktrees that blocks `.worktreeinclude` secret/cache materialization (and inherits across child worktrees) until explicitly trusted.

### Problem
1. **Inconsistent server-side `git` hardening & unbounded background concurrency**: Server packages (`internal/workspace/worktree.go`, `internal/plugins/{workspace.go,store.go,preview.go}`, and `cmd/mistermorph/consolecmd/orchestration.go`) invoke `exec.CommandContext(..., "git", ...)` directly with varying flags and environments. Without `-c core.fsmonitor=false`, routine read-only commands (`git status`, `git diff`, `git ls-files`, `git rev-parse`) inside an untrusted checkout can execute an attacker-controlled `core.fsmonitor` binary configured in `.git/config`. Without `-c core.quotepath=false`, non-ASCII file paths are octal-escaped inconsistently across parsers. Without bounded priority concurrency, bursts of background worktree/plugin `git` status polls can contend with or starve interactive worktree creation and removal.
2. **No trust gate on managed worktrees**: `workspace.Store.CreateWorktree` (`internal/workspace/worktree.go` and `internal/workspace/cow.go`) unconditionally copies or COW-clones `.worktreeinclude` entries (commonly local `.env` secrets, auth tokens, and build caches) into every new managed worktree and stores no trust state in `agent.db`. Creating a managed worktree to inspect an untrusted external branch or cross-repository fork PR therefore either copies local `.worktreeinclude` secrets into the untrusted checkout or lacks any durable trust flag that child worktrees and runtime APIs can enforce.

### 1. Hardened, Priority-Bounded Server Git Runner (`internal/gitexec`)
- Create a focused internal package `internal/gitexec` for server-managed `git` subprocess execution (leaving user/agent `bash` and `powershell` tool execution untouched):
  - **Mandatory safe config flags**: Automatically prepend `-c core.quotepath=false -c core.fsmonitor=false` before the `git` subcommand on every invocation so repository-local `core.fsmonitor` hooks never execute during server-side `git` calls and non-ASCII paths are emitted verbatim.
  - **Sanitized non-interactive environment**: Default to stripping ambient repository-redirecting `GIT_*` variables (`GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY`, `GIT_ALTERNATE_OBJECT_DIRECTORIES`, `GIT_COMMON_DIR`, `GIT_CEILING_DIRECTORIES`, `GIT_DISCOVERY_ACROSS_FILESYSTEM`, `GIT_PREFIX`, `GIT_SUPER_PREFIX`, `GIT_NAMESPACE`, `GIT_QUARANTINE_PATH`) and enforcing `GIT_TERMINAL_PROMPT=0`, while allowing callers with custom isolated environments (`internal/plugins/workspace.go`'s `GIT_CONFIG_NOSYSTEM=1` + `safe.directory` environment and `internal/plugins/preview.go`'s SSRF-proxy `filteredGitPreviewEnv`) to pass their explicit `Env` while still guaranteeing `GIT_TERMINAL_PROMPT=0` and `-c core.quotepath=false -c core.fsmonitor=false`.
  - **Priority-bounded concurrency**: Enforce a bounded process semaphore (default concurrency 6) with three priority levels—`PriorityHigh` (interactive mutations: worktree create/remove/trust, orchestration topic worktree add/remove, plugin install/update/preview clone), `PriorityNormal` (explicit single-item reads/inspections), and `PriorityBackground` (bulk/background status scans such as `ListWorktrees` inspections and Canvas workspace git metadata polling). When all slots are busy, queued `PriorityHigh` waiters must acquire slots ahead of `PriorityNormal` and `PriorityBackground` waiters, and canceled contexts (`ctx.Done()`) must abort waiting immediately without leaking slots.
- Route all server-side `git` subprocess calls in `internal/workspace/worktree.go`, `internal/plugins/workspace.go`, `internal/plugins/store.go`, `internal/plugins/preview.go`, and `cmd/mistermorph/consolecmd/orchestration.go` through `internal/gitexec`.

### 2. Untrusted Managed Worktree Gate & Inheritance (`internal/agentdb`, `internal/workspace`, `internal/daemonruntime`, `cmd/mistermorph/consolecmd`)
- **SQLite schema migration (`internal/agentdb`)**:
  - Add a forward-compatible migration adding `untrusted INTEGER NOT NULL DEFAULT 0 CHECK (untrusted IN (0, 1))` and `untrusted_source TEXT NOT NULL DEFAULT ''` to `managed_worktrees` (and include both columns in fresh database creation), keeping all existing rows at `0` / `''`.
- **`workspace.Store` trust enforcement (`internal/workspace/worktree.go`, `internal/workspace/cow.go`)**:
  - Add `Untrusted bool` (`json:"untrusted,omitempty"`) and `UntrustedSource string` (`json:"untrusted_source,omitempty"`) to `CreateWorktreeOptions`, `ManagedWorktree`, and `WorktreeInspection`.
  - **Automatic inheritance**: During `CreateWorktree`, if `opts.SourceDir` resolves inside an existing managed worktree that has `Untrusted == true`—or if `opts.BaseRef` resolves to the branch of an existing untrusted managed worktree on the same `RepoRoot`—automatically inherit `Untrusted = true` (and inherit `UntrustedSource` when `opts.UntrustedSource` is empty) so branching a new worktree from an untrusted worktree cannot bypass the gate.
  - **Skip `.worktreeinclude` materialization while untrusted**: When `Untrusted` is `true`, `CreateWorktree` must NOT run `materializeWorktreeInclude` (zero `.worktreeinclude` files copied or cloned) and must include a clear human-readable warning on `ManagedWorktree.Warnings` and `WorktreeInspection.Warnings` indicating that `.worktreeinclude` materialization is skipped while the worktree is untrusted.
  - **Explicit trust promotion (`Store.TrustWorktree`)**: Add `TrustWorktree(ctx context.Context, idOrDir string) (ManagedWorktree, error)`:
    - Look up the managed worktree by ID or directory (returning the same `BlockerNotManaged` `*WorktreeBlockerError` as `InspectWorktree`/`RemoveWorktree` when not found, and verifying `verifyManagedSafety`).
    - When already trusted (`!wt.Untrusted`), return `wt` idempotently.
    - Materialize `.worktreeinclude` from `wt.RepoRoot` into `wt.WorktreeDir` without clobbering any file or directory that already exists in `wt.WorktreeDir` (so edits or tracked files in the worktree are never overwritten), update `managed_worktrees` to `untrusted = 0, untrusted_source = '', last_used_at = ?`, and return the updated `ManagedWorktree` (including any materialization warnings).
- **Runtime HTTP API parity (`internal/daemonruntime`, `cmd/mistermorph/consolecmd/worktrees.go`)**:
  - Expose `Untrusted bool` and `UntrustedSource string` on `daemonruntime.CreateWorktreeRequest` and `daemonruntime.ManagedWorktree`.
  - Add `WorktreesTrust WorktreesTrustFunc` (`POST /workspace/worktrees/{id}/trust`) in `internal/daemonruntime` and wire it in `cmd/mistermorph/consolecmd` (`local_runtime.go` and `worktrees.go`) to `Store.TrustWorktree`, returning HTTP 200 with the updated `daemonruntime.ManagedWorktree` (and HTTP 404 when `NotFound`).

### 3. Tests
- Unit tests in `internal/gitexec`:
  - Verify `-c core.quotepath=false -c core.fsmonitor=false` and `GIT_TERMINAL_PROMPT=0` are enforced across default and custom-env runs.
  - Create a temporary Git repository configured with a local `core.fsmonitor` canary script that writes a marker file when executed, run `status`/`rev-parse` via `gitexec`, and assert the canary script is never executed.
  - Verify non-ASCII filenames round-trip without octal escaping.
  - Verify priority semaphore ordering under saturation (`PriorityHigh` runs before queued `PriorityBackground` callers) and clean cancellation when a queued caller's context expires.
- Unit and HTTP route tests in `internal/agentdb`, `internal/workspace`, `internal/daemonruntime`, and `cmd/mistermorph/consolecmd`:
  - Verify existing `agent.db` migration preserves legacy `managed_worktrees` rows with `Untrusted == false`.
  - Verify `CreateWorktree` with `Untrusted: true` skips `.worktreeinclude` files, persists `Untrusted` + `UntrustedSource`, and surfaces the untrusted warning in `CreateWorktree` and `InspectWorktree`.
  - Verify creating a child worktree from an untrusted worktree's directory or branch automatically inherits `Untrusted` and `UntrustedSource`.
  - Verify `TrustWorktree` and `POST /workspace/worktrees/{id}/trust` clear `Untrusted`, materialize missing `.worktreeinclude` entries without overwriting existing worktree files, and behave idempotently on repeat calls.

## factory · plan · 2026-12-30 22:01
Behaviour: trusted (default) keeps today's worktree behaviour behind the hardened runner. Untrusted create: worktree created, DB row untrusted=1 + source, zero .worktreeinclude files, warning in create result and inspection; child worktrees inherit from source dir inside an untrusted worktree or from BaseRef matching its branch on the same repo root. TrustWorktree / POST trust: materialize missing .worktreeinclude entries only, clear flags, idempotent when already trusted, BlockerNotManaged/404 for unknown IDs. Cancelled queued git calls abort without starting a process or leaking a slot.
Design: new internal/gitexec owns argv prefix (-c core.quotepath=false -c core.fsmonitor=false), env sanitisation (strip redirecting GIT_* by default, GIT_TERMINAL_PROMPT=0 always, custom Env preserved otherwise), and a 6-slot priority semaphore (High > Normal > Background). Callers keep Dir/args/parsing/errors and propagate priority via context, acquiring per single git invocation to avoid re-entrant deadlock. agentdb owns the untrusted/untrusted_source migration; workspace.Store owns inheritance, gating and non-clobbering trust materialisation; daemonruntime/consolecmd own HTTP shape only.
Scope: internal/gitexec (new), all server git call sites in internal/workspace/worktree.go, internal/plugins/workspace.go, internal/plugins/store.go, internal/plugins/preview.go, cmd/mistermorph/consolecmd/orchestration.go (plus background ListWorktrees in worktrees.go), agentdb migration, workspace trust gate, daemonruntime POST /workspace/worktrees/{id}/trust wiring, and tests. Out: user/agent bash git use, Console UI, config keys.
Decisions: default concurrency 6; gitexec API Run(ctx, Options{Dir,Env,Args,Priority}) acquiring per invocation; inherited source = parent UntrustedSource verbatim if set else "worktree:<parentID>"; trust materialises missing descendants inside existing real directories without overwriting existing files/symlinks.
Checking: gitexec unit tests (flags/env, fsmonitor canary, non-ASCII paths, priority order, cancellation); agentdb legacy migration; workspace untrusted skip/inherit/trust-no-clobber/idempotent; daemonruntime + consolecmd trust route 200/404 and field parity. Factory test: gofmt clean, go vet ./..., go test ./... .

## factory · 2026-12-30 22:01
Built on factory/FT409-server-git-hardening-and-untrusted-worktree-gate (09677d84b, 349d3b41b), pushed. Tests pass (factory test, including full go test ./... re-run by manager; -race on gitexec/agentdb/workspace by coder).
Decisions: per-invocation semaphore slot with priority propagated via context (no held outer slot, no re-entrant deadlock); child inherits parent UntrustedSource or worktree:<parentID> fallback; trust fills missing entries inside existing real directories without clobbering. Toolchain: GOTOOLCHAIN=auto used (cached go1.27.5; user GOENV pinned older).
Installs: none (non-pinned).
Not checked: Windows/macOS COW/filesystem paths on this Linux host. No UI changed.

## factory · review · 2026-12-30 22:07
head: 349d3b41b1bbc2631783cc846c811213e5c0ff91
verdict: pass
notes:
- [P2] internal/workspace/cow.go:627: when merging into an existing directory, the check for a new symlink is lexical only; an existing intermediate symlink in the target pointing outside can land the new link outside the intended tree. Copied inner links must stay within the target directory.
- [P2] internal/workspace/worktree.go:396: Trust materialises .worktreeinclude files before the DB update; if that update fails or the request is cancelled, the files stay while the DB still marks the worktree untrusted. Not blocking (explicit trust already happened, a repeat call retries), but file state and DB state can diverge on failure.
- [P2] internal/workspace/worktree.go:1512: the previous production calls forced GIT_CONFIG_NOSYSTEM=1; the default env no longer guarantees it, so system-level Git config may again affect worktree operations. Test helpers still set the old value.
- [P3] internal/workspace/worktree.go:509: branch^0, branch~0 and branch^{commit} do not return a symbolic branch name, so branch-based trust inheritance is not triggered for them. The ticket scopes inheritance to the branch, so noted only.
Tests: coder review ran `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` at this head (GOTOOLCHAIN=auto, go1.27.5, throwaway HOME) — all pass, exit 0. Installs: none. Not checked: Windows/macOS filesystem, COW and case-insensitive paths; DB write-failure injection.

## factory · 2026-12-30 22:18
Merged as 69e886f3d8233f2822259e67dcc420ee792553a4 into master and pushed without a tag at the owner’s request. No linked issues or pull requests to close. The feature branch was retained.
