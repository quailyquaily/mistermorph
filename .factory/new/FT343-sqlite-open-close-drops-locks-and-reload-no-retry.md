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
