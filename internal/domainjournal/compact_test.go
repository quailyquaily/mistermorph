package domainjournal

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

func checkFTSIntegrity(t *testing.T, j *Journal) {
	t.Helper()
	db, err := j.handle()
	if err != nil {
		t.Fatalf("journal handle: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO journal_text(journal_text) VALUES ('integrity-check')`); err != nil {
		t.Fatalf("journal_text integrity-check failed: %v", err)
	}
}

func maxSeqOf(t *testing.T, j *Journal) int64 {
	t.Helper()
	db, err := j.handle()
	if err != nil {
		t.Fatalf("journal handle: %v", err)
	}
	var seq int64
	if err := db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM journal_events`).Scan(&seq); err != nil {
		t.Fatalf("read max seq: %v", err)
	}
	return seq
}

func appendTaskJSON(t *testing.T, j *Journal, id string, at time.Time, typ, topicID, taskID string, payload map[string]any) Cursor {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := j.Append(Event{
		ID:            id,
		Time:          at.UTC().Format(time.RFC3339Nano),
		Domain:        "task",
		Type:          typ,
		SchemaVersion: 1,
		Trace:         Trace{Runtime: "console", Target: "console", TopicID: topicID, TaskID: taskID},
		Payload:       raw,
	})
	if err != nil {
		t.Fatalf("Append(%s) error = %v", id, err)
	}
	return cur
}

func TestJournalCompactLosslessFoldingTombstonesFTSAndIdempotency(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	// 1. Live topic with superseded topic metadata rows.
	seqTopicUpsert := appendTaskJSON(t, j, "evt_top_1", base, "topic_upsert", "topic_live", "", map[string]any{
		"topic": map[string]any{"id": "topic_live", "title": "Initial"},
	})
	seqTopicTitle := appendTaskJSON(t, j, "evt_top_2", base.Add(time.Second), "topic_title_updated", "topic_live", "", map[string]any{
		"topic": map[string]any{"id": "topic_live", "title": "Renamed"},
	})
	seqTopicTags := appendTaskJSON(t, j, "evt_top_3", base.Add(2*time.Second), "topic_tags_updated", "topic_live", "", map[string]any{
		"topic": map[string]any{"id": "topic_live", "title": "Renamed", "tags": []string{"work"}},
	})

	// 2. Terminal task with intermediate running snapshots + prompt + final output.
	seqT1Upsert := appendTaskJSON(t, j, "evt_t1_upsert", base.Add(3*time.Second), "task_upsert", "topic_live", "task_1", map[string]any{
		"trigger": map[string]any{"source": "console", "event": "message"},
		"task":    map[string]any{"id": "task_1", "topic_id": "topic_live", "status": "queued", "task": "summarize quarterly roadmap"},
	})
	seqT1Run1 := appendTaskJSON(t, j, "evt_t1_run1", base.Add(4*time.Second), "task_update", "topic_live", "task_1", map[string]any{
		"trigger": map[string]any{"source": "console", "event": "message"},
		"task":    map[string]any{"id": "task_1", "topic_id": "topic_live", "status": "running", "task": "summarize quarterly roadmap"},
	})
	seqT1Run2 := appendTaskJSON(t, j, "evt_t1_run2", base.Add(5*time.Second), "task_update", "topic_live", "task_1", map[string]any{
		"trigger": map[string]any{"source": "console", "event": "message"},
		"task":    map[string]any{"id": "task_1", "topic_id": "topic_live", "status": "running", "task": "summarize quarterly roadmap"},
	})
	seqT1Done := appendTaskJSON(t, j, "evt_t1_done", base.Add(6*time.Second), "task_update", "topic_live", "task_1", map[string]any{
		"trigger": map[string]any{"source": "console", "event": "message"},
		"task": map[string]any{
			"id": "task_1", "topic_id": "topic_live", "status": "done", "task": "summarize quarterly roadmap",
			"result": map[string]any{"final": map[string]any{"output": "roadmap milestones published"}},
		},
	})

	// 3. Active (non-terminal) task: intermediate updates must NOT be folded.
	appendTaskJSON(t, j, "evt_t2_upsert", base.Add(7*time.Second), "task_upsert", "topic_live", "task_active", map[string]any{
		"task": map[string]any{"id": "task_active", "topic_id": "topic_live", "status": "queued", "task": "deploy service"},
	})
	seqActiveMid := appendTaskJSON(t, j, "evt_t2_run1", base.Add(8*time.Second), "task_update", "topic_live", "task_active", map[string]any{
		"task": map[string]any{"id": "task_active", "topic_id": "topic_live", "status": "running", "task": "deploy service"},
	})
	appendTaskJSON(t, j, "evt_t2_run2", base.Add(9*time.Second), "task_update", "topic_live", "task_active", map[string]any{
		"task": map[string]any{"id": "task_active", "topic_id": "topic_live", "status": "running", "task": "deploy service"},
	})

	// 4. Replaced task (task_replace removes task_old).
	seqOldUpsert := appendTaskJSON(t, j, "evt_old_upsert", base.Add(10*time.Second), "task_upsert", "topic_live", "task_old", map[string]any{
		"task": map[string]any{"id": "task_old", "topic_id": "topic_live", "status": "queued", "task": "secret replaced prompt"},
	})
	appendTaskJSON(t, j, "evt_old_done", base.Add(11*time.Second), "task_update", "topic_live", "task_old", map[string]any{
		"task": map[string]any{
			"id": "task_old", "topic_id": "topic_live", "status": "done", "task": "secret replaced prompt",
			"result": map[string]any{"final": map[string]any{"output": "secret replaced answer"}},
		},
	})
	seqReplace := appendTaskJSON(t, j, "evt_replace", base.Add(12*time.Second), "task_replace", "topic_live", "task_new", map[string]any{
		"removed_task_ids": []string{"task_old"},
		"task":             map[string]any{"id": "task_new", "topic_id": "topic_live", "status": "queued", "task": "edited prompt"},
	})

	// 5. Deleted topic: earlier topic + task rows purged, tombstone kept.
	appendTaskJSON(t, j, "evt_del_top_1", base.Add(13*time.Second), "topic_upsert", "topic_gone", "", map[string]any{
		"topic": map[string]any{"id": "topic_gone", "title": "Doomed"},
	})
	appendTaskJSON(t, j, "evt_del_task_1", base.Add(14*time.Second), "task_upsert", "topic_gone", "task_gone_1", map[string]any{
		"task": map[string]any{"id": "task_gone_1", "topic_id": "topic_gone", "status": "queued", "task": "ephemeral deleted topic prompt"},
	})
	appendTaskJSON(t, j, "evt_del_task_2", base.Add(15*time.Second), "task_update", "topic_gone", "task_gone_1", map[string]any{
		"task": map[string]any{
			"id": "task_gone_1", "topic_id": "topic_gone", "status": "done",
			"result": map[string]any{"final": map[string]any{"output": "ephemeral deleted topic answer"}},
		},
	})
	deletedAt := base.Add(16 * time.Second).Format(time.RFC3339)
	seqTopicDeleted := appendTaskJSON(t, j, "evt_del_tombstone", base.Add(16*time.Second), "topic_deleted", "topic_gone", "", map[string]any{
		"topic": map[string]any{"id": "topic_gone", "title": "Doomed", "deleted_at": deletedAt},
	})

	// 6. Revived topic (like _awareness): deleted then revived by a later task_upsert carrying a live topic.
	appendTaskJSON(t, j, "evt_rev_del", base.Add(17*time.Second), "topic_deleted", "_awareness", "", map[string]any{
		"topic": map[string]any{"id": "_awareness", "title": "Awareness", "deleted_at": deletedAt},
	})
	appendTaskJSON(t, j, "evt_rev_live", base.Add(18*time.Second), "task_upsert", "_awareness", "task_aw_1", map[string]any{
		"topic": map[string]any{"id": "_awareness", "title": "Awareness"},
		"task":  map[string]any{"id": "task_aw_1", "topic_id": "_awareness", "status": "done", "task": "awareness revived ping"},
	})

	maxBefore := maxSeqOf(t, j)

	res, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}

	if res.PurgedDeletedTopics != 3 {
		t.Fatalf("PurgedDeletedTopics = %d, want 3", res.PurgedDeletedTopics)
	}
	if res.PurgedReplacedTasks != 2 {
		t.Fatalf("PurgedReplacedTasks = %d, want 2", res.PurgedReplacedTasks)
	}
	if res.PurgedTopicMetadata != 2 {
		t.Fatalf("PurgedTopicMetadata = %d, want 2", res.PurgedTopicMetadata)
	}
	if res.FoldedTaskUpdates != 2 {
		t.Fatalf("FoldedTaskUpdates = %d, want 2", res.FoldedTaskUpdates)
	}
	if res.PrunedUntriggered != 0 {
		t.Fatalf("PrunedUntriggered = %d, want 0", res.PrunedUntriggered)
	}
	if len(res.DeletedTopicIDs) != 1 || res.DeletedTopicIDs[0] != "topic_gone" {
		t.Fatalf("DeletedTopicIDs = %v, want [topic_gone]", res.DeletedTopicIDs)
	}

	// MAX(seq) and surviving seq values are preserved.
	if got := maxSeqOf(t, j); got != maxBefore {
		t.Fatalf("MAX(seq) = %d, want %d", got, maxBefore)
	}
	for _, kept := range []Cursor{seqTopicTags, seqT1Upsert, seqT1Done, seqActiveMid, seqReplace, seqTopicDeleted} {
		if _, err := j.ReadAt(RecordRef{Seq: kept.Seq}); err != nil {
			t.Fatalf("expected seq %d to survive compaction, ReadAt err = %v", kept.Seq, err)
		}
	}
	for _, gone := range []Cursor{seqTopicUpsert, seqTopicTitle, seqT1Run1, seqT1Run2, seqOldUpsert} {
		if _, err := j.ReadAt(RecordRef{Seq: gone.Seq}); err == nil {
			t.Fatalf("expected seq %d to be deleted by compaction", gone.Seq)
		}
	}

	// ReadIndex still works for surviving task rows.
	idx, err := j.ReadIndex("task", "task_1", 10)
	if err != nil {
		t.Fatalf("ReadIndex(task_1) error = %v", err)
	}
	if len(idx) != 2 || idx[0].Ref.Seq != seqT1Upsert.Seq || idx[1].Ref.Seq != seqT1Done.Seq {
		t.Fatalf("ReadIndex(task_1) = %#v, want seqs [%d, %d]", idx, seqT1Upsert.Seq, seqT1Done.Seq)
	}

	// FTS5 integrity check passes and search reflects surviving vs deleted text.
	checkFTSIntegrity(t, j)

	if hits, _, err := j.Search(SearchOptions{Query: "quarterly roadmap", AllAudiences: true}); err != nil || len(hits) != 1 || hits[0].ID != "evt_t1_upsert" {
		t.Fatalf("Search(prompt) = %#v, %v; want evt_t1_upsert", hits, err)
	}
	if hits, _, err := j.Search(SearchOptions{Query: "milestones published", AllAudiences: true}); err != nil || len(hits) != 1 || hits[0].ID != "evt_t1_done" {
		t.Fatalf("Search(final output) = %#v, %v; want evt_t1_done", hits, err)
	}
	if hits, _, err := j.Search(SearchOptions{IDs: []string{"evt_t1_upsert"}, AllAudiences: true}); err != nil || len(hits) != 1 {
		t.Fatalf("Search(IDs provenance) = %#v, %v; want 1 hit", hits, err)
	}
	if hits, _, err := j.Search(SearchOptions{Query: "awareness revived", AllAudiences: true}); err != nil || len(hits) != 1 {
		t.Fatalf("Search(revived topic) = %#v, %v; want 1 hit", hits, err)
	}
	for _, deletedQuery := range []string{"secret replaced prompt", "secret replaced answer", "ephemeral deleted topic prompt", "ephemeral deleted topic answer"} {
		if hits, _, err := j.Search(SearchOptions{Query: deletedQuery, AllAudiences: true}); err != nil || len(hits) != 0 {
			t.Fatalf("Search(%q) = %#v, %v; want 0 hits after compaction", deletedQuery, hits, err)
		}
	}

	// Second compaction run is a clean idempotent no-op (still reporting DeletedTopicIDs).
	res2, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("second Compact() error = %v", err)
	}
	if res2.TotalDeleted() != 0 || res2.Vacuumed {
		t.Fatalf("second Compact() = %#v, want 0 deletes and Vacuumed=false", res2)
	}
	if len(res2.DeletedTopicIDs) != 1 || res2.DeletedTopicIDs[0] != "topic_gone" {
		t.Fatalf("second Compact().DeletedTopicIDs = %v, want [topic_gone]", res2.DeletedTopicIDs)
	}
	checkFTSIntegrity(t, j)
}

func TestJournalCompactUntriggeredRetentionPreservesMaxSeq(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	oldTime := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	cutoff := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	appendUntriggered := func(id string, at time.Time, text string) Cursor {
		raw, _ := json.Marshal(map[string]any{"text": text})
		cur, err := j.Append(Event{
			ID:            id,
			Time:          at.UTC().Format(time.RFC3339Nano),
			Domain:        "conversation",
			Type:          "untriggered_inbound",
			SchemaVersion: 1,
			Audience:      "conversation:tg:1",
			Payload:       raw,
		})
		if err != nil {
			t.Fatal(err)
		}
		return cur
	}

	c1 := appendUntriggered("evt_u1", oldTime, "old chatter one")
	c2 := appendUntriggered("evt_u2", oldTime.Add(time.Minute), "old chatter two")
	// Make the very last row (MAX(seq)) also older than cutoff to verify MAX(seq) is never deleted.
	c3 := appendUntriggered("evt_u3", oldTime.Add(2*time.Minute), "old chatter tail")

	// Default off deletes nothing.
	resOff, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("Compact(default off) error = %v", err)
	}
	if resOff.PrunedUntriggered != 0 {
		t.Fatalf("Compact(default off).PrunedUntriggered = %d, want 0", resOff.PrunedUntriggered)
	}

	// With cutoff set, c1 and c2 are deleted, c3 (MAX(seq)) is preserved.
	resOn, err := j.Compact(context.Background(), CompactOptions{UntriggeredInboundBefore: cutoff})
	if err != nil {
		t.Fatalf("Compact(cutoff) error = %v", err)
	}
	if resOn.PrunedUntriggered != 2 {
		t.Fatalf("PrunedUntriggered = %d, want 2", resOn.PrunedUntriggered)
	}
	if got := maxSeqOf(t, j); got != c3.Seq {
		t.Fatalf("MAX(seq) = %d, want %d", got, c3.Seq)
	}
	if _, err := j.ReadAt(RecordRef{Seq: c1.Seq}); err == nil {
		t.Fatalf("expected seq %d deleted", c1.Seq)
	}
	if _, err := j.ReadAt(RecordRef{Seq: c2.Seq}); err == nil {
		t.Fatalf("expected seq %d deleted", c2.Seq)
	}
	if _, err := j.ReadAt(RecordRef{Seq: c3.Seq}); err != nil {
		t.Fatalf("expected MAX(seq) %d preserved: %v", c3.Seq, err)
	}
	checkFTSIntegrity(t, j)

	// Next append gets strictly greater seq (> c3.Seq).
	c4 := appendUntriggered("evt_u4", cutoff.Add(time.Hour), "fresh chatter")
	if c4.Seq <= c3.Seq {
		t.Fatalf("next append seq = %d, want > %d", c4.Seq, c3.Seq)
	}
}

func TestJournalCompactVacuumsReclaimedPages(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	// Write a large deleted topic so deleting its rows frees well over 20% of pages.
	bigBlob := strings.Repeat("compressible-ish-text-0123456789abcdefghijklmnopqrstuvwxyz ", 80)
	for i := 0; i < 60; i++ {
		appendTaskJSON(t, j, fmt.Sprintf("evt_big_%d", i), base.Add(time.Duration(i)*time.Second), "task_upsert", "topic_big", fmt.Sprintf("task_big_%d", i), map[string]any{
			"task": map[string]any{
				"id": fmt.Sprintf("task_big_%d", i), "topic_id": "topic_big", "status": "done",
				"task": fmt.Sprintf("unique-%d %s", i, bigBlob),
			},
		})
	}
	appendTaskJSON(t, j, "evt_big_del", base.Add(time.Hour), "topic_deleted", "topic_big", "", map[string]any{
		"topic": map[string]any{"id": "topic_big", "deleted_at": base.Add(time.Hour).Format(time.RFC3339)},
	})

	res, err := j.Compact(context.Background(), CompactOptions{
		Vacuum: sqlitedb.VacuumOptions{MinFreeRatio: 0.20},
	})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if res.PurgedDeletedTopics != 60 {
		t.Fatalf("PurgedDeletedTopics = %d, want 60", res.PurgedDeletedTopics)
	}
	if !res.Vacuumed {
		t.Fatalf("Compact().Vacuumed = false, want true")
	}
	checkFTSIntegrity(t, j)
}

func TestJournalCompactMigratesExistingV2DatabaseAndSyncsFTS(t *testing.T) {
	dir := t.TempDir()
	dbPath := dir + "/" + DBFilename

	// Create a v2 journal database (first two migrations only, without the FTS delete trigger).
	v2Migrations := migrations(dir)[:2]
	rawDB, err := sqlitedb.Open(context.Background(), dbPath, v2Migrations)
	if err != nil {
		t.Fatalf("open v2 journal db: %v", err)
	}
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	taskPayload, _ := json.Marshal(map[string]any{
		"task": map[string]any{"id": "task_v2", "topic_id": "topic_v2", "status": "done", "task": "legacy prompt before migration"},
	})
	if _, err := insertEvent(context.Background(), rawDB, Event{
		ID: "evt_v2_1", Time: base.Format(time.RFC3339Nano), Domain: "task", Type: "task_upsert", SchemaVersion: 1,
		Trace: Trace{TopicID: "topic_v2", TaskID: "task_v2"}, Payload: taskPayload,
	}); err != nil {
		t.Fatal(err)
	}
	delPayload, _ := json.Marshal(map[string]any{
		"topic": map[string]any{"id": "topic_v2", "deleted_at": base.Add(time.Minute).Format(time.RFC3339)},
	})
	if _, err := insertEvent(context.Background(), rawDB, Event{
		ID: "evt_v2_2", Time: base.Add(time.Minute).Format(time.RFC3339Nano), Domain: "task", Type: "topic_deleted", SchemaVersion: 1,
		Trace: Trace{TopicID: "topic_v2"}, Payload: delPayload,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening via New applies migration 3 (journal_events_text_delete trigger).
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() on v2 db error = %v", err)
	}
	defer func() { _ = j.Close() }()

	res, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if res.PurgedDeletedTopics != 1 {
		t.Fatalf("PurgedDeletedTopics = %d, want 1", res.PurgedDeletedTopics)
	}
	checkFTSIntegrity(t, j)
	if hits, _, err := j.Search(SearchOptions{Query: "legacy prompt", AllAudiences: true}); err != nil || len(hits) != 0 {
		t.Fatalf("Search(deleted legacy prompt) = %#v, %v; want 0 hits", hits, err)
	}
}
