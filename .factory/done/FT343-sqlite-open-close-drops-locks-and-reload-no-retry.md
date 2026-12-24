---
branch: factory/FT343-sqlite-open-close-drops-locks-and-reload-no-retry
round: 1
---
# SQLite: opening the same db twice drops the process locks, WAL forks, and a failed config reload never retries

## lyric · 2026-12-24 10:45
Found live on this nest on 2026-12-24 (JST). Three defects, one trigger chain. Fix all three, in this order of importance: lock loss, WAL fork, reload no-retry.

### Symptoms (measured, not inferred)

1. Console reload fails forever after a config edit. Log, repeated: `console_runtime_reload_failed: open journal: .../journal db: begin migration: disk I/O error (522)` (`SQLITE_IOERR_SHORT_READ`). Disk is not full (root 58%, 188G free), inode use is 8%, `PRAGMA quick_check` is `ok`. A separate process opening the same db read/write probes fine — that is expected, see defect 2.
2. The running nest process holds 24 `journal db-wal (deleted)` and 27 journal db fds. `/proc/<pid>/locks` shows POSIX READ locks for the other state databases but **no lock at all on the journal db**, even though the process is the only writer and has it open. Data written after ~06:56 JST exists only in the deleted WAL inode (5.8MB, still growing); the on-disk journal db does not see it. Any second writer that checkpoints and unlinks the WAL deepens the fork. `kill -9` loses that data.
3. Reload is one-shot: `internal/daemonruntime/serve.go` ~line 76 (`pollConfigFile`) sets `st.fingerprint = fp` **before** attempting the reload. On failure it logs WARN and continues; every later tick sees `fp == st.fingerprint` and skips. There is no retry with backoff. Result on this nest: two config edits on 2026-12-24, zero successful reloads, the process still runs the previous generation's config (which is why an `llm.supports_image_parts: true` set that morning on the `meta` profile was never picked up and image parts silently fell back to the model-name heuristic).

### Defect 1 (root cause): `sqlitedb.OpenWithOptions` closes a fd on a db the process already has open

`internal/sqlitedb/sqlitedb.go:63-67` (on `origin/master` at investigate time):

```go
f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
if err == nil {
    _ = f.Close()
}
```

POSIX/fcntl semantics: closing **any** fd a process holds on a file releases **all** of that process's fcntl locks on that file. The journal is opened repeatedly inside the process (see defect 2a for the exact count: 2 `sql.Open` sites under 20+ indirect callers; `journal_search` opens a fresh connection per call), so each `OpenWithOptions` silently drops every SQLite lock this process holds on that db. The daemon then believes it holds SHARED/RESERVED locks that the kernel does not have.

Verified against `/proc/<pid>/locks` and fd tables on the live nest; code path verified in source. This alone does not fork data — it needs a second writer (defect 2) — but it removes the lock that would have prevented one.

Fix direction:

- Only create-if-missing: stat first; do not `OpenFile`+`Close` an existing file. If the file exists, leave it alone. Keep `0o600` creation semantics for the create case.
- Audit every other `os.OpenFile(...O_CREATE...)` + immediate `Close` on a sqlite path in the repo; same rule.
- Add a regression test: open the db through `OpenWithOptions` twice in one process, read/write between, and assert a conflicting EXCLUSIVE lock from another process/connection still blocks (i.e. the second open did not drop the first connection's lock) — or assert the lock survives via the driver's locking behaviour. Simpler acceptable check: two sequential `OpenWithOptions` calls on an existing file must not touch its locks; test with a held write transaction.

### Defect 2: multiple live connections + an external writer forks the WAL

With the locks gone (defect 1), an external process opened the journal db read/write at 06:56 JST (our own diagnostic probe via the agent `bash` tool), took EXCLUSIVE, and on close checkpointed and unlinked the WAL/shm sidecars. The daemon kept writing to the unlinked WAL inode. New daemon connections open a fresh WAL by path but reuse the in-process shared shm index (which remembers ~1000 frames from the old WAL) → short read → error 522 on migration.

This is two problems:

a) **In-process connection proliferation — a reuse layer exists, the journal never migrated to it.** `internal/sqlitedb/shared.go:33` (`sqlitedb.Shared`, since 2026-11-09) is already a per-path singleton registry with reference counting, and it works: on the live nest, `/proc/<pid>/locks` shows POSIX READ locks held for `agent.db` and `usage.db`, which go through `Shared`. The journal db and `memory.db` do **not** use it — every caller constructs its own connection pool. The earlier "~8 open sites" figure was imprecise; the verified breakdown is three separate layers:

- Actual `sql.Open` calls for the journal path: only **2** — `domainjournal/journal.go:102` (`New`) and `:158` (`readHandle`).
- Direct non-test callers of `domainjournal.New`: **7** (Console startup, each channel / managed-runtime instance, `agentpair`, `untriggered_journal`, `journal_search` per call, HTTP journal search per request).
- Indirect callers above those: **20+**. The number of live pools in a process is decided by the outermost caller, not by `sql.Open` count.
- Three of the holders never close anything: `ConsoleFileStore`, `FileTaskStore`, and `agentpair.Manager` have no `Close`, so their pools live until process exit and every managed-runtime restart adds another one. An injection seam already exists (`ConsoleFileStoreOptions.Journal`) but production callers mostly pass a path and let the constructor open its own pool.

Verdict on intent: mixed. Mostly historical accident — the journal was JSONL segment files where each subsystem owning its handle was reasonable, and the SQLite migration never brought it onto `Shared` the way `agent.db` was. Deliberate independent opens exist too and must stay: `statecompact`, read-only direct connections, and per-test temporary databases.

Fix direction — converge on the existing registry, do not build a new one:

- Give `domainjournal` a package-level `Shared` (wrapping `sqlitedb.Shared`): `New` and `readHandle` go through `Acquire`/`release`; `Journal.Close` becomes refcount release instead of pool close. Give `memory.db` the same treatment.
- Wire `Close` through `ConsoleFileStore`, `FileTaskStore`, and `agentpair.Manager` (or document why process-lifetime pools there are intended, with the refcount making restarts not leak).
- Production callers should pass the shared `Journal` via the existing injection seam where one exists, instead of a path.
- One trap when merging pools: the journal's writers/readers currently set `synchronous` differently (FULL vs NORMAL). A single shared pool has one pragma set — it must be FULL, otherwise a writer acquiring the NORMAL-configured pool silently loses the durability guarantee. Pin this in code and test.

b) **The agent `bash` tool can write state dbs.** `protected_paths.go` blocks some paths but not journal writes via `python3 -c sqlite3.connect(...)`. This is a policy hole, not the core bug, and it is how the fork was actually triggered. Minimum fix: the tooling/guard should force agent-initiated sqlite access to state dbs to `mode=ro`. If guarding `bash` broadly is out of scope, say so explicitly in the build report and fix (a) so a single stray external open cannot fork the daemon's WAL — that robustness is the real requirement.

Acceptance for defect 2:

- One `*sql.DB` per db path per process for the journal and for `memory.db` (the other state dbs already get this via `sqlitedb.Shared`): repeated `domainjournal.New` / `readHandle` calls return the same underlying pool until the last `release`; test asserts identity / refcount behaviour, and that `Close` on one holder does not close the pool under another holder.
- An external connection that checkpoints/unlinks the WAL while the daemon holds the db open must not produce `SQLITE_IOERR_SHORT_READ` for the daemon afterwards: either the daemon's locks (defect 1 fixed) prevent the exclusive checkpoint, or new connections recover by re-reading the shm. At minimum, after defect 1 is fixed, the daemon holding a live write transaction blocks the external EXCLUSIVE lock, and the test in defect 1 covers it. State clearly which guarantee holds and test that one.

### Defect 3: a failed config reload is never retried

`internal/daemonruntime/serve.go` `pollConfigFile`: update the fingerprint **only after** a successful reload, or keep the old fingerprint on failure so the next tick retries. Add bounded backoff so a persistently failing reload (e.g. journal migration error) does not spin every second, but does retry when the failure clears. Log each failure (already done) and log the eventual success with the number of failed attempts.

Acceptance for defect 3:

- Test: make the reload fail once (inject a failing opener/reloader), then succeed; assert the next poll applies the new config without the file changing again.
- Test: a permanently failing reload retries at the backoff interval and does not busy-loop; fingerprint is not advanced past the unapplied config.

### Out of scope

- Repairing this nest's already-forked journal (operational: copy the WAL/shm fds via `/proc/<pid>/fd/` plus the journal file aside, then restart the nest so the last connection checkpoints the old WAL back). Do not add a recovery tool for the forked state in this item.
- `ModelSupportsImageParts` model-name whitelist gaps (e.g. `muse-ember-*`) — separate item if wanted.
- Segmentation/retention of the journal — see FT285 (stop) / FT305 (done).

### Checking

- `gofmt -l`, `go vet ./...`, `go test ./...` (repo test command from `.factory/factory.toml`).
- New tests named above for defects 1–3.
- Manual check worth doing in review: on a running nest, `ls -l /proc/<pid>/fd | grep journal` shows no `(deleted)` WAL after an external read-only open, and `/proc/<pid>/locks` shows a lock on the journal db (before the fix it shows locks for the `Shared`-backed dbs but none for the journal).

## factory · plan · 2026-12-24 12:30
Behaviour:
- Defect 1: opening an existing sqlite database through `sqlitedb.OpenWithOptions` never opens/closes its file outside SQLite, so the process's POSIX locks survive a second open. A missing file is still created owner-only (0600).
- Defect 2a: repeated `domainjournal.New` on one directory and repeated `memories.Open` on one path return handles sharing one `*sql.DB` pool per process. Closing one holder releases only its reference; the pool closes with the last holder. A closed journal still refuses appends and still reads. The shared journal pool is always `synchronous=FULL`, whatever the first opener asked for.
- Defect 2b: no bash guarding change in this item (see report). The shipped guarantee is defect 1's lock.
- Defect 3: a failed console config reload keeps its fingerprint unapplied and is retried with bounded backoff (first retry one poll interval later, doubling, capped at 30s; a newer config or a reported save retries at once). Eventual success is logged with `failed_attempts`. The poller still waits for a running reload before exiting.

Design:
- `sqlitedb`: stat first; create-private only when missing. The create-case close is safe because no connection of this process exists on a just-created file; the exists case must not touch the file (POSIX close drops all of the process's locks on it).
- `domainjournal` and `memories`: package-level `sqlitedb.Shared` registries; `New`/`Open` Acquire, `Close` releases once (idempotent). Journal reads after Close take their own reference for the read. Durable is pinned FULL in the journal pool.
- Ownership: `FileTaskStore`, `ConsoleFileStore`, `agentpair.Manager` get `Close()` closing only a journal the store/manager opened itself, never an injected one. `ConsoleFileStore.ApplyConfig` closes the handle it replaces.
- Poller: apply the fingerprint only after a successful reload; backoff state resets on success or on a different fingerprint.

Scope: sqlitedb create path + lock regression test; shared journal/memory pools + Close wiring + tests; console poller retry + tests. Out: protected_paths bash guarding, journal fork recovery tooling, ModelSupportsImageParts, segmentation/retention.

Decisions: backoff base = poll interval, doubling, cap 30s; defect 2b handled by stating the guarantee, not by denying journal/memory basenames in bash; stores close only self-owned journals.

Checking: `gofmt -l` empty, `go vet ./...`, `go test ./...`; new tests for lock survival (fails on old code), pool identity/refcount/FULL pinning, store Close ownership, poller fail-once-then-succeed and bounded retries. Not checked by hand: live nest `/proc/<pid>/locks` and deleted-WAL inspection (for review on a running nest).

## factory · 2026-12-24 12:30
Built on `factory/FT343-sqlite-open-close-drops-locks-and-reload-no-retry` (3 commits from `origin/master` a2bd1f444):

- `1d7b292cb` fix(sqlitedb): opening a database that exists no longer opens and closes its file — `createPrivate` stats first and touches an existing file not at all; regression test in `internal/sqlitedb/lock_unix_test.go` asks from a child process for SQLite's EXCLUSIVE byte range before/after a second open and after the second pool closes, and fails on the old code (`"locked" after the second open`).
- `7566cf27c` fix(journal,memories): one connection pool per journal.db and memory.db in a process — shared registries in `domainjournal` (always Durable/FULL) and `memories`; `Close` is a refcount release; `FileTaskStore`/`ConsoleFileStore`/`agentpair.Manager` gain `Close()` for self-owned journals only; `ConsoleFileStore.ApplyConfig` closes the replaced handle. Tests assert pool identity, close-one-holder-doesn't-break-another, reopen-after-last-release, and FULL pinning (`TestJournalDurableSetting` updated to the new invariant). `contacts_test.go` now closes via the store's `Close` instead of `s.db.Close()`, keeping its closed-store assertion.
- `1bcbb2f67` fix(console): a config reload that failed is retried, with backoff — fingerprint applies only after success; retry after one poll interval, doubling to a 30s cap; a changed config or `noteConfigSaved` retries at once; success logged with `failed_attempts`; cancel-during-reload semantics preserved. Tests cover fail-once-then-succeed without the file changing again and bounded retries under permanent failure.

Decisions: backoff cap 30s; defect 2b not built — `protected_paths.go` unchanged, because denying journal.db/memory.db basenames to agent bash would break legitimate workflows and is a policy change beyond this item. Audit: `internal/sqlitedb/snapshot.go` uses O_EXCL create on a destination that must not exist, which is not the open-existing-file bug; other OpenFile sites are not sqlite-path creates. External-WAL guarantee that holds: after defect 1, the daemon holding a live write transaction blocks an external EXCLUSIVE acquisition; locks are no longer dropped by in-process opens, so a single stray external open cannot checkpoint/unlink under a locked writer. No claim is made against an external writer that ignores locks.

Installs: none.

Tests: `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` — pass (exit 0), run by the coder and re-run by the manager in the worktree. Console sources did not change, so no `nsh check` was needed.

Not checked: live-nest `/proc/<pid>/locks` / deleted-WAL inspection (for review on a running nest); repairing this nest's already-forked journal is operational and out of scope.

Written outside the worktree and TMPDIR: none from this run's coder beyond shared caches; `/tmp` entries seen during the runs were recorded in the build dir's `outside` list (`/tmp/TestJournalCompactWriteLockDoesNotScaleWithPayloadSize515645772`, `/tmp/go-build3309118120`).

Recovery note: the previous build run for this item stopped mid-work (defect 1 committed, defect 2a uncommitted, lock left stale). This run took over the stale lock after it aged past 10 minutes, kept the worktree, finished the item with Claude Code, and verified and pushed it. The coder process was stopped by the manager after it had committed and the full suite passed but before it exited cleanly; no commits were lost.

## factory · review · 2026-12-24 12:38
head: 1bcbb2f67a2e2d0d8d7a6d3d3df4fac80542ef56
verdict: pass
notes:
- [P2] internal/sqlitedb/sqlitedb.go:94: two creators racing when the file is missing can still have the second open and close the file the first just created, releasing the process locks; the first creation should not open an existing file either (e.g. O_EXCL, handling EEXIST).
- [P2] cmd/mistermorph/consolecmd/serve.go:802: if a YAML load failure disables a channel runtime with side effects, restoring the previous file hits the already-applied fingerprint and clears retry state, leaving the side-effected runtime disabled; a reload that failed with side effects should also reload when the config returns to the applied one.
- [P2] cmd/mistermorph/consolecmd/local_runtime.go:995: on Console exit only the snapshot is flushed, the new store Close() is not called; channel runtimes' FileTaskStore and agentpair.Manager also lack a release call, so repeated restarts accumulate references and the shared pool can stay open after the last user exits.
- [P3] internal/memories/store.go:112: while another handle still holds the shared pool, a closed Store can still read and write; the no-use-after-close rule is left to callers and the test only covers failure after the last handle closes.

## factory · 2026-12-24 12:46
Merged into master at dce861a026957b43219ff3a9465a49614559bb2e (no tag created per owner request). Linked issues/PRs: none. Branch factory/FT343-sqlite-open-close-drops-locks-and-reload-no-retry kept on origin.
