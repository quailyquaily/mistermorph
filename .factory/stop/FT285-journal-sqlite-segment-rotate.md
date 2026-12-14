# Journal: rotate the SQLite event log instead of the old JSONL segments

## lyric · 2026-12-12 00:40
(记录自 2026-12-12 的只读审查；Codex 按 reviewer/architect 出的设计初稿，尚未实现，也没跑测试。)

From the 2026-12-11/12 read-only audit of the SQLite switch: the domain journal
(`internal/domainjournal`) no longer writes JSONL segments, so `tasks.rotate_max_bytes`
is accepted and ignored (`journal.go:56-62` in `v0.3.181` / commit `2019c1946f12`). Nothing
in that package bounds `journal/journal.db` growth: `WAL` checkpointing is not history
cleanup, and there is no retention or size cap on committed events. `journal.db` can only
grow.

This item is kept in `backlog/` because the shape is not fixed: do we cap by total size, by
age, or only offer manual/preview cleanup? Do we delete events or only move them to new
volumes? Does the earlier JSONL `rotate` semantic (switch files, lose nothing) apply, or is
the goal to actually bound disk? Decide before building.

### What the audit found (verified, not from an old skill)

- The old `tasks.rotate_max_bytes` / `MISTER_MORPH_TASKS_ROTATE_MAX_BYTES` still appears in
  defaults, the config registry, the Console field group and `config.example.yaml`, but the
  value is dead: `internal/domainjournal/journal.go` takes `RotateMaxBytes` and never uses
  it. Guard's own `guard.audit.rotate_max_bytes` is a different key and still works.
- Events are rows in `journal_events` (`internal/domainjournal/schema.go:18-55`); the Console
  replays them into a cursor (`internal/daemonruntime/console_store.go:1400-1406`). `/clear`
  does **not** delete the topic's events; it appends a `task_replace` event and moves the
  projection (`console_store.go:487-506`). So "the journal only grows" is not only about file
  size, it is also about replay correctness if we ever delete rows.
- The state snapshot backs up the fixed `journal/journal.db` file
  (`internal/statesnapshot/snapshot.go:28-34`); whatever rotate design we pick must keep the
  snapshot able to restore the whole log.

### Two designs on the table (pick one, then decide retention)

1. **Lossless SQLite segmentation (Codex, architect).** Keep `journal.db` as the first
   segment; when the active segment hits a soft threshold (new key `journal.segment_max_bytes`,
   default off), create and fsync the next segment inside the write lock, then commit the
   successor pointer and seal the old segment. Keep the global `seq` unbroken across segments
   so replay/search/`ReadAfter` stay cursor-compatible; teaching `state snapshot` to walk the
   chain is mandatory or backups miss the new segments. **No committed business events are
   auto-deleted** in the first version. This matches the old JSONL semantics (switch, lose
   nothing) but does **not** bound total disk — it only bounds the active file's size. Do this
   only if the goal is file size / WAL sweep, not saving disk.
2. **Retention + safe pruning (research note, unverified).** Keep one DB, add a retention
   window and delete only event streams proven pruneable; update the FTS and the water-mark in
   the same small transaction; make old cursors below the water-mark demand a resync rather
   than silently skipping; run delete and `VACUUM`/checkpoint as separate steps. This **can**
   bound disk, but it can silently drop history if the "proven pruneable" proof is wrong, so it
   needs the same replay/snapshot guarantees plus crash-recovery tests first.

Do not reuse `tasks.rotate_max_bytes` for either: it only ever switched files, so wiring it to
deletion would silently change the meaning of every existing config.

### Acceptance criteria (whichever design wins)

- Replay, search and `ReadAfter` keep working across the whole log (all segments or the
  retained window); no caller changes cursors.
- A crash mid-switch (design 1) onto a new segment loses no committed event; concurrent
  writers produce exactly one successor, not two.
- `state snapshot` restores every retained event, including any new segment.
- With Guard's separate audit rotation untouched, and with the existing ignored
  `tasks.rotate_max_bytes` still ignored.
- Before any auto-deletion, a test proves "persisted snapshot + remaining events" replays to
  the same state, and that a `/clear`-before snapshot restore does not resurrect cleared tasks.

## factory · 2026-12-14 10:11
Moved from backlog to stop on the owner's word; superseded by FT305 (single-file in-place SQLite journal compaction and removal of the dead `tasks.rotate_max_bytes` surface). Parked: the factory ignores it until the owner moves it back.
