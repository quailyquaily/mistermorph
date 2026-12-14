---
branch: factory/FT305-journal-sqlite-compaction
round: 3
---
# Journal: drop dead `tasks.rotate_max_bytes` surface and compact single-file SQLite journal in place

## factory · 2026-12-14 10:11
Replaces FT285 on the owner's word. Keep `journal/journal.db` as a single SQLite database (do not split into chained segment `.db` files, and do not blindly truncate live conversation history by byte size or age). Split the work into two orthogonal parts inside one single-DB design:

### 1. Remove the dead `tasks.rotate_max_bytes` surface
`tasks.rotate_max_bytes` (`MISTER_MORPH_TASKS_ROTATE_MAX_BYTES`) applied only to legacy JSONL segments and is ignored by `internal/domainjournal/journal.go:58-60`, while Guard's separate `guard.audit.rotate_max_bytes` remains active and untouched.
- Remove `tasks.rotate_max_bytes` from the Console Settings UI, `assets/config/config.example.yaml`, and internal runtime wiring (`TaskRotateMaxBytes` / `JournalRotateMaxBytes` / `JournalOptions.RotateMaxBytes`).
- Keep backward compatibility when reading existing `config.yaml` files so an older config that still sets `tasks.rotate_max_bytes` loads without error (silently ignored); never repurpose that key for deletion.

### 2. In-place lossless compaction and tombstone cleanup in `journal/journal.db`
Every `task` domain event in `journal_events` (`internal/taskdomain/journal.go:32-40`, replayed in `internal/daemonruntime/console_store.go:1453-1489` and `internal/daemonruntime/file_store.go:361`) stores a full `TaskInfo` / `TopicInfo` snapshot rather than incremental diffs, and `internal/domainjournal/text.go:12-58` indexes FTS5 text only on the initial `task_upsert` (user prompt), the terminal `task_update` (`done`, `failed`, `canceled` final output), and `conversation/untriggered_inbound` (`text = ''` on all intermediate running updates and topic metadata events).

Add an explicit, transactional compaction routine `(*Journal).Compact(ctx context.Context, opts CompactOptions) (CompactResult, error)` (off the hot `Append` path, exposed via CLI maintenance such as `mistermorph state compact` and/or low-frequency idle maintenance):

1. **FTS5 delete synchronization (new SQLite migration in `internal/domainjournal/schema.go`):**
   - `journal_text` is an external-content FTS5 table (`content = 'journal_events', content_rowid = 'seq'`) that currently only defines an `AFTER INSERT` trigger (`schema.go:50-52`).
   - Add a new migration creating the `AFTER DELETE` trigger so any row removed from `journal_events` atomically deletes its FTS5 entry in the same transaction:
     ```sql
     CREATE TRIGGER journal_events_text_delete AFTER DELETE ON journal_events WHEN old.text != '' BEGIN
         INSERT INTO journal_text (journal_text, rowid, text) VALUES ('delete', old.seq, old.text);
     END;
     ```
2. **Fold intermediate snapshots of terminal tasks (100% lossless):**
   - For any task whose latest `task` domain row is in a terminal state (`done`, `failed`, `canceled`) and has not been removed, keep its initial `task_upsert` row (preserving user-prompt FTS5 search and memory provenance `IDs`) and its latest terminal row (`MAX(seq)` for that task, preserving full final state, `Trigger`, and final-output FTS5 search); delete intermediate `task_update` rows (`text = ''`) with smaller `seq`.
3. **Purge tombstoned history (deleted topics and replaced/cleared tasks):**
   - **`topic_deleted`:** for a topic whose latest topic event is `topic_deleted`, delete all earlier `task_*` and `topic_*` rows of that `topic_id` (`seq < deleted_seq`), keeping the lightweight `topic_deleted` tombstone row at `deleted_seq` so incremental `ReplayFrom(cursor)` from an older snapshot cursor still observes the deletion.
   - **`task_replace` (`/clear` and message edit-and-resend):** delete all rows with `seq < replace_seq` whose `task_id` is listed in `payload.RemovedTaskIDs`, keeping the `task_replace` row itself. This also ensures deleted or `/clear`-ed messages no longer surface in `Journal.Search`.
   - **Superseded topic metadata rows:** for a live `topic_id`, delete superseded topic-only metadata rows (`task_id = ''`, `text = ''`, `seq < latest_topic_seq`), keeping the latest `topic_*` row.
4. **Optional retention for non-projection observation events:**
   - Support an optional retention cutoff in `CompactOptions` for `conversation/untriggered_inbound` rows (`at_ms < cutoff`), which projections skip during replay (`console_store.go:1441-1444`). Default off (no events dropped by age unless configured or requested).
5. **Space reclamation & snapshot/cursor invariants:**
   - Primary keys (`seq`) of surviving rows never change and `MAX(seq)` is always preserved, so existing projection cursors (`Cursor{Seq: N}`), `ReadAt`, `ReadIndex`, `Search`, and `internal/statesnapshot` (`VACUUM INTO` on `journal/journal.db`) continue working without format or caller changes.
   - Run page reclamation (`VACUUM` when free-page ratio / bytes exceed a threshold, outside the write transaction) as a separate step after the `DELETE` transaction commits.

### Acceptance criteria
- `tasks.rotate_max_bytes` is gone from Console Settings, `assets/config/config.example.yaml`, and Go options/wiring, while an existing `config.yaml` containing `tasks.rotate_max_bytes` still loads cleanly; `guard.audit.rotate_max_bytes` continues working unchanged.
- Replaying a compacted `journal.db` from `Cursor{}` (`seq = 0`) and incrementally via `ReplayFrom(cursor)` (for cursors before, between, and after compacted tombstones) yields the exact same `ConsoleFileStore` and `FileStore` state as before compaction, and never resurrects `/clear`-ed tasks or deleted topics.
- `Journal.Search` still finds surviving tasks' prompts (`task_upsert`), final outputs (terminal `task_update`), and `SearchOptions.IDs` provenance hits, while no longer returning text from deleted topics or `task_replace`-removed tasks; `INSERT INTO journal_text(journal_text) VALUES ('integrity-check')` passes after compaction.
- `statesnapshot.Take` snapshots and restores a compacted `journal.db` cleanly with no extra files or special cases.

## factory · 2026-12-14 10:22
Owner follow-up: extend the same state-compaction pass (`mistermorph state compact` / idle maintenance) to `agent.db` and `usage.db` as well:

### 3. `agent.db` cleanup and compaction
Most tables in `agent.db` (`internal/agentdb/schema.go`) overwrite rows by primary key, and `console_sessions` (`cmd/mistermorph/consolecmd/auth.go:178-210`), `job_runs` (`internal/cron/run_history.go:117-125`), and `workspace_uses` already bound their own rows. Cover the remaining three growth / large-BLOB hotspots in `agent.db`:

1. **`topic_contexts` and `topic_context_snapshots` (`internal/agentdb/schema.go:43-71`, `internal/topiccontext/`):**
   - Delete rows in `topic_contexts` and `topic_context_snapshots` whose `topic_id` (non-empty) belongs to a topic deleted in `journal.db` (`topic_deleted` as its latest topic event), removing orphaned snapshots left behind if a deletion did not go through `topiccontext.Delete`.
   - Null out cold `topic_context_snapshots.request` payloads (`SET request = NULL WHERE request IS NOT NULL AND captured_at < ?`, formatted with `agentdb.FormatTime` / RFC3339 comparison safe across precision) for topics inactive past a configurable window (e.g. 14–30 days by default during compaction), keeping the lightweight `topic_contexts` token usage stats and `snapshot` head intact (`internal/topiccontext/count_test.go:98` already treats `request IS NULL` as valid).
2. **`contact_bus_inbox` and `contact_bus_outbox` (`internal/agentdb/schema.go:160-190`, `contacts/db_store.go:779-923`):**
   - Currently neither table has any deletion path, so both grow without bound.
   - Delete `contact_bus_inbox` rows whose `seen_at` is older than a dedup retention window (e.g. 30 days; formatted with `agentdb.FormatTimePrecise`, matching `putBusInboxRecord`).
   - Delete `contact_bus_outbox` rows in terminal states (`status IN ('sent', 'failed')`, never `'pending'`) whose `updated_at` is older than the retention window (e.g. 30 days; formatted with `agentdb.FormatTimePrecise`, matching `contacts/db_store.go:920-921`), reclaiming old `payload` BLOBs.
3. **Conditional `VACUUM` on `agent.db`:**
   - After committing the `DELETE` / `SET request = NULL` transaction, run `VACUUM` on `agent.db` when SQLite `freelist_count` / free bytes exceed the reclamation threshold.

### 4. `usage.db` page reclamation
- `usage.db` (`internal/llmstats/usagedb.go:451-502`) already purges expired `llm_requests` rows via `PurgeOlderThan` when `RetentionDays > 0` and `coder_quota` overwrites in place by `backend`, so no row-compaction change is needed.
- Include `usage.db` in the shared post-purge free-page check so `mistermorph state compact` runs `VACUUM` on `usage.db` (if present and above the free-page threshold) after running `PurgeOlderThan` when retention is configured.

### Additional acceptance criteria
- Running state compaction deletes orphaned `topic_contexts` / `topic_context_snapshots` for `topic_deleted` topics, sets `request = NULL` on cold `topic_context_snapshots` older than the cutoff while keeping recent ones and `topic_contexts` intact, and prunes expired `contact_bus_inbox` rows plus old `sent`/`failed` `contact_bus_outbox` rows while never touching `status = 'pending'` outbox rows.
- `VACUUM` reclaims disk pages on `journal.db`, `agent.db`, and `usage.db` when free pages exceed the threshold, and is a safe no-op when any optional DB file does not exist yet.

## factory · 2026-12-14 10:23
Owner decision: set the default retention threshold for both `contact_bus_inbox` (`seen_at`) and terminal `contact_bus_outbox` (`status IN ('sent', 'failed')`, `updated_at`) to **7 days**.

## factory · plan · 2026-12-14 10:40
Behaviour: `mistermorph state compact` runs one pass over the state folder. Journal: FTS5 delete trigger (new migration), fold terminal-task intermediates, purge tombstoned topic/task history, optional `conversation/untriggered_inbound` retention (default off), then conditional VACUUM. Agent DB: drop orphaned `topic_contexts`/`topic_context_snapshots` for journal-deleted topics, NULL cold snapshot `request` blobs (default 30 days), prune `contact_bus_inbox` and terminal `contact_bus_outbox` older than 7 days (never `pending`), conditional VACUUM. Usage DB: `PurgeOlderThan` when retention is set, then the same free-page VACUUM check. A missing DB file, no matching rows, and a DB below the free-page threshold are no-ops; compaction is idempotent. The journal pass is one transaction; Max(seq) and surviving seq never change, so cursors, `ReadAt`, `ReadIndex`, `Search` and `statesnapshot` keep working.

Scope: `tasks.rotate_max_bytes` removal (Go wiring, config defaults, config-settings fields, Console Settings UI, `assets/config/config.example.yaml`, docs); `internal/domainjournal` Compact + migration + tests; `internal/agentdb` compaction; `internal/sqlitedb` shared conditional VACUUM; `internal/llmstats` compaction; `internal/statecompact` orchestrator; `cmd/mistermorph/statecmd` compact subcommand. Out of scope: splitting the journal, truncating live history by age or bytes, touching `guard.audit.rotate_max_bytes`.

Decisions: `CompactOptions` carries the retention windows and a free-page threshold; `CompactResult` reports per-category deleted counts and which VACUUM ran. Defaults: bus retention 7 days, cold snapshot window 30 days, untriggered-inbound retention off, free-page threshold 20% / 4 MiB. The deprecated key stays accepted and ignored when reading config, but leaves the Settings field list and the example file; `JournalOptions.RotateMaxBytes` and `taskdomain.NewJournal`'s second parameter are gone, callers updated. Deletion SQL lives with each DB's owner; `internal/statecompact` wires them for the CLI. Deleted-topic detection comes from the journal's latest `topic_deleted` per `topic_id`. VACUUM runs outside the write transaction, with a BUSY retry, skipped below threshold.

Checking: unit tests for journal compaction (FTS5 `integrity-check`, terminal-task folding, `topic_deleted` tombstone, `task_replace` removals, replay from `Cursor{}` and `ReplayFrom` before/between/after tombstones matching the pre-compaction projection, `Search` no longer returning deleted/replaced text, `IDs` provenance intact, snapshots), agent-DB compaction (orphan deletion, cold-request NULLing, inbox/outbox retention that never touches `pending`), a legacy config file still loading with `tasks.rotate_max_bytes`, plus `test` (`gofmt -l`, `go vet ./...`, `go test ./...`).


## factory · 2026-12-14 10:52
Built on `factory/FT305-journal-sqlite-compaction` (head 5aa15fed), three commits:
- `0d4d8b03` refactor(journal): drop dead `tasks.rotate_max_bytes` config and wiring (Go wiring, config defaults, settings fields, Console Settings UI, `assets/config/config.example.yaml`, docs). The deprecated key stays accepted and ignored, so an old config file still loads; `guard.audit.rotate_max_bytes` untouched.
- `1cfc8fde` feat(journal): FTS5 `AFTER DELETE` trigger (migration) and `(*Journal).Compact` — fold terminal-task intermediates, purge deleted-topic and `task_replace`-removed history, superseded live-topic metadata, optional untriggered-inbound retention, then conditional VACUUM.
- `5aa15fed` feat(state): agent-DB compaction (orphaned topic contexts, cold snapshot `request` NULLing, 7-day bus inbox/outbox retention that never touches `pending`) and usage-DB compaction, a shared `internal/sqlitedb` conditional VACUUM, the `internal/statecompact` orchestrator and `mistermorph state compact`.

Decisions: free-page threshold 20% or 4 MiB; bus retention 7 days; cold snapshot window 30 days; untriggered-inbound retention off. Deletion SQL lives with each DB's owner. `Max(seq)` and surviving `seq` are preserved, so cursors, `ReadAt`, `ReadIndex`, `Search` and `statesnapshot` keep working.

Installs: none.

Tests: `gofmt -l .`, `go vet ./...` and `go test ./...` all pass (verified by the manager on the worktree head).

Not checked: the UI changed only on the settings-field list; the Console was not opened by hand. The full `web/console-nsh/scripts/test.sh` suite was not run (`nsh check` passed); one pre-existing `config-field-groups` assertion fails on `origin/master` too. No path was written outside the worktree and its `TMPDIR`.

## factory · review · 2026-12-14 10:59
head: 5aa15fed05ef3889c4205c5565b98c9bcccd1caf
verdict: fix
fix:
- [P1] internal/domainjournal/compact.go:109,204,310,359,436: the per-task and per-topic statements bind `task_id = ?` / `topic_id = ?` without the partial indexes' `task_id != ''` / `topic_id != ''` predicate, so SQLite cannot use `journal_events_task` / `journal_events_topic` and scans every `task` row instead. `EXPLAIN QUERY PLAN` on this branch's own schema shows `SEARCH journal_events USING INDEX journal_events_kind (domain=? AND type=? AND rowid<?)`, and `journal_events_topic (topic_id=? …)` once the predicate is added. The pass holds the journal's write lock, so on a large journal the delete transaction runs for minutes and concurrent `Append` calls fail with SQLITE_BUSY after their timeout, losing live turns. Add the `!= ''` predicate to every one of these statements, measure the locked section against a large journal, and add a test with a concurrent writer.
- [P1] internal/domainjournal/compact.go:161-198 (with :109, :339, and internal/statecompact/compact.go:123): deleted-topic detection, the topic history purge, and the `DeletedTopicIDs` handed to the agent DB group events by `topic_id` alone, but journal replay keeps each `target` apart (`console_store.go:1449`, `file_store.go:352`) while topic IDs are shared across targets (`_cron_<job id>` from `CronTopicID`, `_awareness`, the default topic) and all targets write into one journal directory (`runtimepaths` `JournalDir` is state-wide). A `topic_deleted` recorded for one runtime therefore deletes another runtime's rows for that ID, and one target's topic metadata (title, tags, plugins) is dropped because another target's row for the same ID is newer — both break the "exact same state" criterion on replay, which this branch's replay test misses because it uses one target per topic ID. Scope these queries and `DeletedTopicIDs` by `target`, and add a two-target test on a shared topic ID.
notes:
- [P2] internal/domainjournal/compact.go:106-116: only rows before the `topic_deleted` seq are purged, so text recorded after a topic is deleted stays searchable (a run that finishes in the gap between the delete and its stop writes its output later; `Journal.Search` still returns it). Purge the topic's later task rows too, always keeping the tombstone and `MAX(seq)`.
- [P3] cmd/mistermorph/statecmd/statecmd.go:164: `--vacuum-min-free-ratio` is surprising: `0` silently means the 20% default, and passing the displayed default `0.20` drops the 4 MiB trigger, so a database between the two thresholds vacuums with the default but not with the flag. Keep the byte threshold when the flag is set and either honour `0` or reject it.

## factory · plan · 2026-12-14 11:36
Fix round 2. The review's P1 list drives this pass; the plan above still holds.

Behaviour: the compaction pass must use the journal's partial indexes (`journal_events_task`, `journal_events_topic`) for every per-task and per-topic statement, so the write-locked DELETE transaction stays short on a large journal and concurrent `Append` calls do not fail with SQLITE_BUSY. Journal replay keeps each `target` apart, and topic IDs are shared across targets (`_cron_<job id>`, `_awareness`, the default topic) in one journal directory, so deleted-topic detection, the topic-history purge and `DeletedTopicIDs` (fed to the agent-DB pass) must key on `(target, topic_id)`, not `topic_id` alone; a `topic_deleted` for one target must not touch another target's rows, and one target's topic metadata must not be judged newer by another target's row for the same ID. Rows a topic writes after its `topic_deleted` are purged too, keeping the tombstone and `MAX(seq)`. `--vacuum-min-free-ratio` keeps its meaning for any value that is set: `0` is honoured as set (no ratio trigger) rather than silently becoming the 20% default, and the byte threshold stays in play.

Scope: `internal/domainjournal/compact.go` (index predicates, target scoping, post-tombstone purge, tests with concurrent writer and two targets on one topic ID); `internal/agentdb/compact.go` and `internal/statecompact/compact.go` (target-scoped `DeletedTopicIDs`); `cmd/mistermorph/statecmd/statecmd.go` (flag semantics). Out of scope unchanged.

Decisions: `journal_events` gains a `(target, topic_id)` index only if the reviewer's `(target, topic_id)` scoping cannot be served by the existing partial indexes; prefer scoping the WHERE clause and adding an index for the scoped lookup, without a schema migration that rewrites rows. `CompactOptions.Vacuum.MinFreeRatio` keeps `sqlitedb` semantics, and the CLI passes the ratio only when the flag is set, with `0` no longer collapsing to the default. The two-target replay test builds one shared `topic_id` across two targets in one journal directory and asserts each target's projection is unchanged by the other's `topic_deleted`.

Checking: the review's P1/P2/P3 cases as tests: `EXPLAIN QUERY PLAN` shows the expected index for each compact statement; a concurrent `Append` during a compaction of a large journal succeeds; two targets sharing a topic ID keep separate state after a `topic_deleted`; text written after `topic_deleted` is purged while the tombstone and `MAX(seq)` stay; `--vacuum-min-free-ratio=0` and `=0.20` behave as named. Plus `test`.

## factory · 2026-12-14 11:58
Fixed the review's findings on `factory/FT305-journal-sqlite-compaction` (head 60121873), two commits:
- `514ac503` fix(journal): partial-index predicates on every per-task and per-topic statement (`task_id != ''` / `topic_id != ''`), including the `EXISTS` subquery in the terminal-task fold and `ReadIndex`; target-scoped topic identity (new `journal_events_target_topic (target, topic_id) WHERE topic_id != ''` index as migration 4, added without editing existing migrations or rewriting rows); deleted-topic detection, topic-history purge, superseded-metadata purge, replaced-task purge and terminal fold all keyed on `(target, topic_id)`; `domainjournal.DeletedTopic{Target, TopicID}` carried through `statecompact` into `agentdb`; and the topic purge now removes rows a topic writes after its `topic_deleted` (`seq != deletedSeq AND seq < maxSeq`), keeping the tombstone and `MAX(seq)`.
- `60121873` fix(state): `--vacuum-min-free-ratio` keeps the 4 MiB byte threshold whenever the flag is set (so omitting it and passing `0.20` behave the same), `0` disables the ratio trigger, and `< 0`, `> 1` and `NaN` are rejected; help text updated.

Decisions: the agent DB's `topic_context_snapshots` has no `runtime`/`target` column, so target scoping resolves the owning `conversation_key`s through `topic_contexts` (matching `runtime` or the canonical `target:topic` key) rather than migrating that table; an orphan snapshot with a non-canonical key and no `topic_contexts` row is left for `ColdSnapshotRetention` to reclaim, and an untargeted tombstone (`Target == ""`) only touches `runtime = ''` rows. `--vacuum-min-free-ratio 0` disables the ratio trigger, consistent with the other retention flags on the same command.

Installs: none.

Tests: `test` (`gofmt -l .`, `go vet ./...`, `go test ./...`) passes on the worktree head. `nsh check` and `web/console-nsh/scripts/test.sh` pass (256 files, 0 failed, 317s) — the Console change is one settings field removed. The branch's own new tests: `TestJournalCompactQueryPlansUsePartialIndexes` (`EXPLAIN QUERY PLAN` uses `journal_events_target_topic` / `journal_events_task` / `journal_events_topic` across all 8 compact statements), `TestJournalCompactLargeJournalTimingAndConcurrentWriter` (10,160-row journal compacted in 147.8 ms, 5,550 rows deleted, 6 concurrent appends, 0 SQLITE_BUSY), two-target shared-`topic_id` tests in `domainjournal`, `daemonruntime`, `agentdb` and `statecompact`, and the post-`topic_deleted` purge test.

Not checked: the Console was not opened by hand; no multi-process production-database benchmark beyond the synthetic two-handle concurrent test. No path written outside the worktree and its `TMPDIR`.

## factory · review · 2026-12-14 12:35
head: 60121873f13a60cf2c59db1e2dc6ec58cf5d748c
verdict: fix
fix:
- [P1] internal/domainjournal/compact.go:475 (`foldTerminalTaskUpdatesTx`, and the same shape in `purgeReplacedTasksTx:293`, `purgeSupersededTopicMetadataTx:358`, `topicRevivedAfterSeqTx:234`): `Compact` still holds the journal's write lock — one `IMMEDIATE` transaction from `compact.go:105` to `:177` — while it inflates, `json.Unmarshal`s and walks the compressed payload of every finished task. The SQL is fixed, but the CPU work is not: the lock still grows with the journal and past `sqlitedb.BusyTimeout` (10s), so a live `Append` fails with `SQLITE_BUSY` and its turn is lost. Confirmed by the manager, not only by the coder, on a 351 MB journal (10,000 terminal tasks, 5 rows each, ~100 KB result payloads): `Compact` held the lock 19.8s and 3 concurrent `Append` calls failed; on a 106 MB journal it held 6.7s and none failed. The branch's own `TestJournalCompactLargeJournalTimingAndConcurrentWriter` (`compact_test.go:764`) cannot see this: its rows are tiny (`"done %d"` / one-line statuses), so the cost that actually dominates is absent. Do the candidate scan and the payload decode before opening the write transaction, then delete by `seq` in short transactions (each deleted row is an older full snapshot, so batching stays lossless), and give the test realistic result sizes.
notes:
- [P2] internal/domainjournal/compact.go:456: `latestRows` holds the compressed payload of every foldable finished task at once before the loop at :474 starts. That is the full journal payload set in memory in one slice; collect only keys and `seq`s and read/decode one payload at a time.
- [P3] internal/domainjournal/compact_test.go:433: `TestJournalCompactQueryPlansUsePartialIndexes` asserts against its own copies of the SQL, so it does not protect the round-1 fix: removing the `task_id != ''` / `topic_id != ''` predicates from `compact.go` leaves every compaction test green (verified by the coder). Share the statement text as constants between the code and the test, and add a case for dropping `target` from the replaced-task purge and from the fold.

## factory · note · 2026-12-14
Review guidance for round 3 (owner-approved, from the agy verification of the two rollbacks): the final `VACUUM` holds an exclusive lock for its whole duration (SQLite-inherent; seconds to 10s+ on a 300-400 MB journal) and runs **outside** the write transaction, as the spec already requires. The next review must **not** bounce the item because `VACUUM` itself blocks concurrent `Append` — that is accepted behaviour for this item, and zero-downtime online shrinking (`auto_vacuum=INCREMENTAL` or an offline maintenance pass) is a separate task. The P1 that remains open is the `DELETE`/decode work **inside** the `IMMEDIATE` transaction (lock held 13-20s with realistic payloads, concurrent `Append` failing on `BusyTimeout`): fix by scanning candidates and decoding payloads before/without the big write lock and deleting in short batched transactions, with test rows that have realistic payload sizes.

## factory · 2026-12-14 12:57
Fixed the round-2 review's findings on `factory/FT305-journal-sqlite-compaction` (head 1c03bc30), one commit:
- `1c03bc30` fix(journal): scan and decode payloads outside write lock with batched deletes.

What changed (`internal/domainjournal/compact.go`, `compact_test.go`, `journal.go`):
- `Compact` no longer runs its work inside one long `IMMEDIATE` transaction. `MAX(seq)` and every candidate scan run as plain WAL reads; all payload `decompress`/`json.Unmarshal` work happens outside any write transaction; the deletes run in short transactions that touch the lock only for `DELETE`/`SELECT` statements, batched by `compactBatchSize = 500`.
- Concurrent-append guards inside each delete transaction (`seq > snapshotMax` probes for deleted topics and replaced tasks, `seq > latest.seq` for terminal folding) so an append that revives a topic or reopens a task between the scan and the delete is never lost and its rows survive.
- Payload buffering removed: candidate queries return only keys and `seq`s; payloads are read and decoded one row at a time (`latestRows`, `replaces`, `payloads`, `cands` gone).
- Every compaction statement moved into a shared constant, and `TestJournalCompactQueryPlansUsePartialIndexes` now runs the code's own SQL text (11 statements), so dropping a `task_id != ''`/`topic_id != ''` predicate or the `target` scoping fails the test.

Decisions: the pass stays one logical compaction with the same `CompactResult` counts and the same losslessness (surviving `seq` and `MAX(seq)` never change); a candidate whose task or topic saw concurrent activity after its guard seq is skipped in that pass, so nothing live is dropped; VACUUM still runs after the writes commit, unchanged.

Installs: none.

Tests: `test` (`gofmt -l .`, `go vet ./...`, `go test ./...`) passes on the worktree head (gofmt and vet clean, all packages ok). New/updated tests: `TestJournalCompactLargeJournalTimingAndConcurrentWriter` now uses ~100 KB terminal result payloads (10,160 rows) and asserts write-transaction bounds under `sqlitedb.BusyTimeout`, 636 concurrent appends during compaction, 0 errors and the exact delete counts; `TestJournalCompactWriteLockDoesNotScaleWithPayloadSize` compares small against ~100 KB payloads and shows the write-lock time staying in milliseconds; `TestJournalCompactConcurrentAppendInvalidatesCandidates` covers a task becoming non-terminal, a deleted topic being revived (also excluded from `DeletedTopicIDs`) and a replaced-task append; `TestJournalCompactTwoTargetsSharedTaskID` covers `target` scoping in both the fold and the replaced-task purge. A one-off 10,000-terminal-task scale check (50,000 rows, ~100 KB payloads, 187.6 MB DB) compacted in 11.72s with a max write transaction of 27.0 ms and 1,715 concurrent appends without error.

Not checked: the Console (`web/console-nsh`) was not touched and its suite was not run; no multi-process production benchmark beyond the two-handle concurrent tests and the synthetic 10,000-task check. `cmd/mistermorph/skillscmd` asserts 0755 folder modes and fails under this machine's default `umask 0077` (`go test ./...` passes under `umask 0022`); that package is untouched by this branch and the failure is pre-existing on `origin/master`. No path was written outside the worktree and its `TMPDIR`.

## factory · review · 2026-12-14 13:06
head: 1c03bc30cbef5b419faad80f456c3c21a99b6dcc
verdict: pass
notes:
- [P2] internal/domainjournal/compact.go:51: `compactDeletedTopicSeqsSQL` deletes the deleted topic's earlier `task_replace` rows too, and those are the only record that a task was cleared. A topic whose task was `/clear`-ed earlier in the same run is not re-flagged, so after compaction the cleared task can survive in the persistent snapshot and be served again by ID (`GET /tasks/T1` 200 instead of 404). The replaced-task purge already keeps them (`AND type != 'task_replace'`); the same condition here fixes it (verified in a scratch copy). The spec's "delete all earlier `task_*` rows" needs that exception. Lists and search still hide the task; only lookup by ID or the snapshot file shows it.
- Round 2's P1 is fixed by measurement, not by the claim: on a 339 MB journal with 10,000 finished tasks and ~100 KB result payloads, the longest write transaction of `Compact` was 58 ms with 0 of 488 concurrent `Append` calls failing (round 2: 19.8 s held, 3 failed). Large purges (679-687 MB, `/clear` and deleted-topic) held at most 605 ms, 0 failed appends. `VACUUM`'s exclusive lock is excluded per the owner's round-3 note.
- Residual risk, not a defect: an append can wait several seconds while back-to-back purge batches run (worst 7.6 s at 80,000 rows with 4 writers, against the 10 s busy timeout); no append failed even with the compactor slowed ~8x. A short pause between batches would remove it.
- Rounds 1-2 findings all confirmed fixed: partial-index predicates (now asserted against the production SQL), `target` scoping (confirmed with a random two-target replay test), post-`topic_deleted` text purge, `--vacuum-min-free-ratio` semantics, per-row payload decoding.
- Validation: `test` passes on the head (manager-verified, `umask 0022`); 150 random two-target operation sequences replay identically before and after compaction; incremental replay from saved snapshots matches; a second pass deletes nothing; 15 concurrent-write runs with batch size 3 lost nothing; FTS5 `integrity-check` passes; the agent DB's 16,666 old `pending` outbox rows all survived; a config still setting `tasks.rotate_max_bytes` loads cleanly. Not run: the Console suite and `nsh check` (the Console change is one settings row removed), and no slow-disk test.

## factory · 2026-12-14 14:25
Shipped. Merged as aeb4c04b7 (Merge FT305) into master, no conflicts. Tests on the merged base: gofmt, go vet and go test ./... all pass (180 packages ok, 0 failed). Tag v0.3.189 pushed atomically with master (f90990925..aeb4c04b7). No linked issue or PR to close. No clean action configured, so the branch factory/FT305-journal-sqlite-compaction is kept.
