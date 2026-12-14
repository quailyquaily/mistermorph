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
