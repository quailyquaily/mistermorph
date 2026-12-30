package domainjournal

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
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
	return appendTaskJSONTarget(t, j, "console", id, at, typ, topicID, taskID, payload)
}

func appendTaskJSONTarget(t *testing.T, j *Journal, target, id string, at time.Time, typ, topicID, taskID string, payload map[string]any) Cursor {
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
		Trace:         Trace{Runtime: target, Target: target, TopicID: topicID, TaskID: taskID},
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
	wantDeleted := []DeletedTopic{{Target: "console", TopicID: "topic_gone"}}
	if !reflect.DeepEqual(res.DeletedTopicIDs, wantDeleted) {
		t.Fatalf("DeletedTopicIDs = %#v, want %#v", res.DeletedTopicIDs, wantDeleted)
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
	if !reflect.DeepEqual(res2.DeletedTopicIDs, wantDeleted) {
		t.Fatalf("second Compact().DeletedTopicIDs = %#v, want %#v", res2.DeletedTopicIDs, wantDeleted)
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

func explainQueryPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed for %q: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan EXPLAIN QUERY PLAN: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate EXPLAIN QUERY PLAN: %v", err)
	}
	return strings.Join(lines, " | ")
}

func TestJournalCompactQueryPlansUsePartialIndexes(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	db, err := j.handle()
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name         string
		query        string
		args         []any
		wantAnyIndex []string
	}{
		{
			name:         "select deleted-topic seqs",
			query:        compactDeletedTopicSeqsSQL,
			args:         []any{"console", "topic_1", 10, 0, 20, compactBatchSize},
			wantAnyIndex: []string{"USING INDEX journal_events_target_topic", "USING INDEX journal_events_topic"},
		},
		{
			name:         "topic revival events after seq",
			query:        compactTopicEventsAfterSeqSQL,
			args:         []any{"console", "topic_1", 10, 20},
			wantAnyIndex: []string{"USING INDEX journal_events_target_topic", "USING INDEX journal_events_topic"},
		},
		{
			name:         "topic concurrent event guard",
			query:        compactTopicHasEventAfterSeqSQL,
			args:         []any{"console", "topic_1", 20},
			wantAnyIndex: []string{"USING INDEX journal_events_target_topic", "USING INDEX journal_events_topic"},
		},
		{
			name:         "select replaced task seqs",
			query:        compactReplacedTaskSeqsSQL,
			args:         []any{"console", "task_1", 0, 20, compactBatchSize},
			wantAnyIndex: []string{"USING INDEX journal_events_task"},
		},
		{
			name:         "task concurrent event guard",
			query:        compactTaskHasEventAfterSeqSQL,
			args:         []any{"console", "task_1", 20},
			wantAnyIndex: []string{"USING INDEX journal_events_task"},
		},
		{
			name:         "select superseded topic metadata seqs",
			query:        compactSupersededTopicMetaSeqsSQL,
			args:         []any{"console", "topic_1", 0, 20, compactBatchSize},
			wantAnyIndex: []string{"USING INDEX journal_events_target_topic", "USING INDEX journal_events_topic"},
		},
		{
			name:         "fold terminal task intermediate select",
			query:        compactFoldIntermediateTaskUpdatesSQL,
			args:         []any{"console", "task_1", 20},
			wantAnyIndex: []string{"USING INDEX journal_events_task"},
		},
		{
			name:         "fold terminal task candidate EXISTS",
			query:        compactFoldTerminalTaskCandidatesSQL,
			args:         []any{100},
			wantAnyIndex: []string{"SEARCH cand EXISTS USING INDEX journal_events_task"},
		},
		{
			name:         "select untriggered inbound seqs",
			query:        compactUntriggeredInboundSeqsSQL,
			args:         []any{int64(1000), 0, 100, compactBatchSize},
			wantAnyIndex: []string{"USING INDEX journal_events_kind"},
		},
		{
			name:         "ReadIndex by task",
			query:        readIndexByTaskSQL,
			args:         []any{"task_1", 50},
			wantAnyIndex: []string{"USING COVERING INDEX journal_events_task"},
		},
		{
			name:         "ReadIndex by topic",
			query:        readIndexByTopicSQL,
			args:         []any{"topic_1", 50},
			wantAnyIndex: []string{"USING COVERING INDEX journal_events_topic"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainQueryPlan(t, db, tc.query, tc.args...)
			t.Logf("%s plan: %s", tc.name, plan)
			matched := false
			for _, want := range tc.wantAnyIndex {
				if strings.Contains(plan, want) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("query plan = %q, want one of %q", plan, tc.wantAnyIndex)
			}
		})
	}
}

func TestJournalCompactPurgesLateRowsAfterTopicDeleted(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	base := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	deletedAt := base.Add(2 * time.Second).Format(time.RFC3339)

	// Pre-delete prompt + topic_deleted tombstone + late task_update arriving AFTER delete.
	seqBefore := appendTaskJSONTarget(t, j, "console", "evt_late_1", base, "task_upsert", "topic_race", "task_race", map[string]any{
		"task": map[string]any{"id": "task_race", "topic_id": "topic_race", "status": "running", "task": "secret race prompt before delete"},
	})
	seqTombstone := appendTaskJSONTarget(t, j, "console", "evt_late_del", base.Add(2*time.Second), "topic_deleted", "topic_race", "", map[string]any{
		"topic": map[string]any{"id": "topic_race", "title": "Race", "deleted_at": deletedAt},
	})
	// Late output written after topic_deleted (no topic field), initially IS MAX(seq).
	seqLate := appendTaskJSONTarget(t, j, "console", "evt_late_after", base.Add(3*time.Second), "task_update", "topic_race", "task_race", map[string]any{
		"task": map[string]any{
			"id": "task_race", "topic_id": "topic_race", "status": "done",
			"result": map[string]any{"final": map[string]any{"output": "secret late output after delete"}},
		},
	})

	// Compact while seqLate is MAX(seq): pre-delete row is purged, tombstone AND MAX(seq) stay.
	res1, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("first Compact() error = %v", err)
	}
	if res1.PurgedDeletedTopics != 1 {
		t.Fatalf("first PurgedDeletedTopics = %d, want 1", res1.PurgedDeletedTopics)
	}
	if got := maxSeqOf(t, j); got != seqLate.Seq {
		t.Fatalf("MAX(seq) = %d, want %d", got, seqLate.Seq)
	}
	if _, err := j.ReadAt(RecordRef{Seq: seqBefore.Seq}); err == nil {
		t.Fatalf("expected pre-delete row seq %d to be purged", seqBefore.Seq)
	}
	if _, err := j.ReadAt(RecordRef{Seq: seqTombstone.Seq}); err != nil {
		t.Fatalf("expected tombstone seq %d to survive: %v", seqTombstone.Seq, err)
	}
	if _, err := j.ReadAt(RecordRef{Seq: seqLate.Seq}); err != nil {
		t.Fatalf("expected MAX(seq) %d to survive: %v", seqLate.Seq, err)
	}
	checkFTSIntegrity(t, j)

	// Append an unrelated event (and a same-topic_id event on a DIFFERENT target) so seqLate < MAX(seq).
	seqOtherTarget := appendTaskJSONTarget(t, j, "integration", "evt_other_target", base.Add(4*time.Second), "task_upsert", "topic_race", "task_other_target", map[string]any{
		"task": map[string]any{"id": "task_other_target", "topic_id": "topic_race", "status": "done", "task": "integration topic_race survives"},
	})
	seqTail := appendTaskJSONTarget(t, j, "console", "evt_tail", base.Add(5*time.Second), "topic_upsert", "topic_other", "", map[string]any{
		"topic": map[string]any{"id": "topic_other", "title": "Other"},
	})

	// Second Compact purges the late post-delete row too, while keeping the tombstone, MAX(seq),
	// and the other target's row for the same topic_id.
	res2, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("second Compact() error = %v", err)
	}
	if res2.PurgedDeletedTopics != 1 {
		t.Fatalf("second PurgedDeletedTopics = %d, want 1", res2.PurgedDeletedTopics)
	}
	if got := maxSeqOf(t, j); got != seqTail.Seq {
		t.Fatalf("MAX(seq) = %d, want %d", got, seqTail.Seq)
	}
	if _, err := j.ReadAt(RecordRef{Seq: seqLate.Seq}); err == nil {
		t.Fatalf("expected late post-delete row seq %d to be purged", seqLate.Seq)
	}
	if _, err := j.ReadAt(RecordRef{Seq: seqTombstone.Seq}); err != nil {
		t.Fatalf("expected tombstone seq %d to survive: %v", seqTombstone.Seq, err)
	}
	if _, err := j.ReadAt(RecordRef{Seq: seqOtherTarget.Seq}); err != nil {
		t.Fatalf("expected other-target row seq %d to survive: %v", seqOtherTarget.Seq, err)
	}
	checkFTSIntegrity(t, j)

	for _, gone := range []string{"secret race prompt", "secret late output"} {
		if hits, _, err := j.Search(SearchOptions{Query: gone, AllAudiences: true}); err != nil || len(hits) != 0 {
			t.Fatalf("Search(%q) = %#v, %v; want 0 hits", gone, hits, err)
		}
	}
	if hits, _, err := j.Search(SearchOptions{Query: "integration topic_race survives", AllAudiences: true}); err != nil || len(hits) != 1 {
		t.Fatalf("Search(other target) = %#v, %v; want 1 hit", hits, err)
	}
}

func TestJournalCompactTwoTargetsSharedTopicID(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	base := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	deletedAt := base.Add(10 * time.Second).Format(time.RFC3339)

	// Shared topic "_awareness": console deletes it; integration keeps it alive (even writes after console's delete).
	seqConsoleAwTask := appendTaskJSONTarget(t, j, "console", "evt_c_aw_1", base, "task_upsert", "_awareness", "c_task_aw", map[string]any{
		"topic": map[string]any{"id": "_awareness", "title": "Console Awareness"},
		"task":  map[string]any{"id": "c_task_aw", "topic_id": "_awareness", "status": "done", "task": "console awareness prompt"},
	})
	seqIntAwTask1 := appendTaskJSONTarget(t, j, "integration", "evt_i_aw_1", base.Add(time.Second), "task_upsert", "_awareness", "i_task_aw", map[string]any{
		"topic": map[string]any{"id": "_awareness", "title": "Integration Awareness"},
		"task":  map[string]any{"id": "i_task_aw", "topic_id": "_awareness", "status": "done", "task": "integration awareness prompt"},
	})
	seqConsoleAwDel := appendTaskJSONTarget(t, j, "console", "evt_c_aw_del", base.Add(2*time.Second), "topic_deleted", "_awareness", "", map[string]any{
		"topic": map[string]any{"id": "_awareness", "title": "Console Awareness", "deleted_at": deletedAt},
	})
	// Integration writes another live event on "_awareness" AFTER console deleted it; must NOT revive console's topic.
	seqIntAwTask2 := appendTaskJSONTarget(t, j, "integration", "evt_i_aw_2", base.Add(3*time.Second), "task_upsert", "_awareness", "i_task_aw_2", map[string]any{
		"topic": map[string]any{"id": "_awareness", "title": "Integration Awareness"},
		"task":  map[string]any{"id": "i_task_aw_2", "topic_id": "_awareness", "status": "done", "task": "integration awareness second prompt"},
	})

	// Shared topic "_cron_daily": both targets have metadata updates; console's latest is newer than integration's latest.
	seqIntMetaOld := appendTaskJSONTarget(t, j, "integration", "evt_i_m1", base.Add(4*time.Second), "topic_upsert", "_cron_daily", "", map[string]any{
		"topic": map[string]any{"id": "_cron_daily", "title": "Integration Old"},
	})
	seqIntMetaLatest := appendTaskJSONTarget(t, j, "integration", "evt_i_m2", base.Add(5*time.Second), "topic_title_updated", "_cron_daily", "", map[string]any{
		"topic": map[string]any{"id": "_cron_daily", "title": "Integration Final"},
	})
	seqConsoleMetaOld := appendTaskJSONTarget(t, j, "console", "evt_c_m1", base.Add(6*time.Second), "topic_upsert", "_cron_daily", "", map[string]any{
		"topic": map[string]any{"id": "_cron_daily", "title": "Console Old"},
	})
	seqConsoleMetaLatest := appendTaskJSONTarget(t, j, "console", "evt_c_m2", base.Add(7*time.Second), "topic_title_updated", "_cron_daily", "", map[string]any{
		"topic": map[string]any{"id": "_cron_daily", "title": "Console Final"},
	})

	res, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}

	wantDeleted := []DeletedTopic{{Target: "console", TopicID: "_awareness"}}
	if !reflect.DeepEqual(res.DeletedTopicIDs, wantDeleted) {
		t.Fatalf("DeletedTopicIDs = %#v, want %#v", res.DeletedTopicIDs, wantDeleted)
	}
	if res.PurgedDeletedTopics != 1 {
		t.Fatalf("PurgedDeletedTopics = %d, want 1", res.PurgedDeletedTopics)
	}
	if res.PurgedTopicMetadata != 2 {
		t.Fatalf("PurgedTopicMetadata = %d, want 2 (1 per target)", res.PurgedTopicMetadata)
	}

	for _, gone := range []Cursor{seqConsoleAwTask, seqIntMetaOld, seqConsoleMetaOld} {
		if _, err := j.ReadAt(RecordRef{Seq: gone.Seq}); err == nil {
			t.Fatalf("expected seq %d to be deleted", gone.Seq)
		}
	}
	for _, kept := range []Cursor{seqConsoleAwDel, seqIntAwTask1, seqIntAwTask2, seqIntMetaLatest, seqConsoleMetaLatest} {
		if _, err := j.ReadAt(RecordRef{Seq: kept.Seq}); err != nil {
			t.Fatalf("expected seq %d to survive: %v", kept.Seq, err)
		}
	}
	checkFTSIntegrity(t, j)

	if hits, _, err := j.Search(SearchOptions{Query: "console awareness prompt", AllAudiences: true}); err != nil || len(hits) != 0 {
		t.Fatalf("Search(deleted console awareness) = %#v, %v; want 0 hits", hits, err)
	}
	if hits, _, err := j.Search(SearchOptions{Query: "integration awareness prompt", AllAudiences: true}); err != nil || len(hits) != 2 {
		t.Fatalf("Search(live integration awareness) = %#v, %v; want 2 hits", hits, err)
	}
}

func TestJournalCompactTwoTargetsSharedTaskID(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	base := time.Date(2026, 10, 3, 14, 0, 0, 0, time.UTC)

	// 1. Replaced-task purge must be scoped by target:
	// Both targets have task_id = "shared_rep_task", only console replaces it.
	seqIntRep1 := appendTaskJSONTarget(t, j, "integration", "evt_ir_1", base, "task_upsert", "topic_1", "shared_rep_task", map[string]any{
		"task": map[string]any{"id": "shared_rep_task", "topic_id": "topic_1", "status": "queued", "task": "integration shared replaced prompt"},
	})
	seqIntRep2 := appendTaskJSONTarget(t, j, "integration", "evt_ir_2", base.Add(time.Second), "task_update", "topic_1", "shared_rep_task", map[string]any{
		"task": map[string]any{
			"id": "shared_rep_task", "topic_id": "topic_1", "status": "done",
			"result": map[string]any{"final": map[string]any{"output": "integration shared replaced answer"}},
		},
	})
	seqConRep1 := appendTaskJSONTarget(t, j, "console", "evt_cr_1", base.Add(2*time.Second), "task_upsert", "topic_1", "shared_rep_task", map[string]any{
		"task": map[string]any{"id": "shared_rep_task", "topic_id": "topic_1", "status": "queued", "task": "console replaced secret prompt"},
	})
	seqConRep2 := appendTaskJSONTarget(t, j, "console", "evt_cr_2", base.Add(3*time.Second), "task_update", "topic_1", "shared_rep_task", map[string]any{
		"task": map[string]any{
			"id": "shared_rep_task", "topic_id": "topic_1", "status": "done",
			"result": map[string]any{"final": map[string]any{"output": "console replaced secret answer"}},
		},
	})
	seqConReplace := appendTaskJSONTarget(t, j, "console", "evt_cr_rep", base.Add(4*time.Second), "task_replace", "topic_1", "console_rep_new", map[string]any{
		"removed_task_ids": []string{"shared_rep_task"},
		"task":             map[string]any{"id": "console_rep_new", "topic_id": "topic_1", "status": "done", "task": "console edited prompt"},
	})

	// 2. Terminal-task fold must be scoped by target (direction A):
	// integration has a NON-terminal (running) task with intermediate updates; console later has a
	// terminal (done) task with its own intermediate update and the SAME task_id. Only console's
	// intermediate update may be folded; integration's earlier running updates must survive.
	seqIntFoldAUpsert := appendTaskJSONTarget(t, j, "integration", "evt_ifa_1", base.Add(5*time.Second), "task_upsert", "topic_1", "shared_fold_a", map[string]any{
		"task": map[string]any{"id": "shared_fold_a", "topic_id": "topic_1", "status": "queued", "task": "integration running a"},
	})
	seqIntFoldAMid1 := appendTaskJSONTarget(t, j, "integration", "evt_ifa_2", base.Add(6*time.Second), "task_update", "topic_1", "shared_fold_a", map[string]any{
		"task": map[string]any{"id": "shared_fold_a", "topic_id": "topic_1", "status": "running"},
	})
	seqIntFoldAMid2 := appendTaskJSONTarget(t, j, "integration", "evt_ifa_3", base.Add(7*time.Second), "task_update", "topic_1", "shared_fold_a", map[string]any{
		"task": map[string]any{"id": "shared_fold_a", "topic_id": "topic_1", "status": "running"},
	})
	seqConFoldAUpsert := appendTaskJSONTarget(t, j, "console", "evt_cfa_1", base.Add(8*time.Second), "task_upsert", "topic_1", "shared_fold_a", map[string]any{
		"task": map[string]any{"id": "shared_fold_a", "topic_id": "topic_1", "status": "queued", "task": "console done a"},
	})
	seqConFoldAMid := appendTaskJSONTarget(t, j, "console", "evt_cfa_mid", base.Add(8*time.Second+500*time.Millisecond), "task_update", "topic_1", "shared_fold_a", map[string]any{
		"task": map[string]any{"id": "shared_fold_a", "topic_id": "topic_1", "status": "running"},
	})
	seqConFoldADone := appendTaskJSONTarget(t, j, "console", "evt_cfa_2", base.Add(9*time.Second), "task_update", "topic_1", "shared_fold_a", map[string]any{
		"task": map[string]any{
			"id": "shared_fold_a", "topic_id": "topic_1", "status": "done",
			"result": map[string]any{"final": map[string]any{"output": "console done a output"}},
		},
	})

	// 3. Terminal-task fold must be scoped by target (direction B):
	// console has a terminal (done) task with an intermediate update; integration later has a
	// NON-terminal (running) task with the SAME task_id. console's intermediate row MUST be folded
	// while integration's rows survive.
	seqConFoldBUpsert := appendTaskJSONTarget(t, j, "console", "evt_cfb_1", base.Add(10*time.Second), "task_upsert", "topic_1", "shared_fold_b", map[string]any{
		"task": map[string]any{"id": "shared_fold_b", "topic_id": "topic_1", "status": "queued", "task": "console done b"},
	})
	seqConFoldBMid := appendTaskJSONTarget(t, j, "console", "evt_cfb_2", base.Add(11*time.Second), "task_update", "topic_1", "shared_fold_b", map[string]any{
		"task": map[string]any{"id": "shared_fold_b", "topic_id": "topic_1", "status": "running"},
	})
	seqConFoldBDone := appendTaskJSONTarget(t, j, "console", "evt_cfb_3", base.Add(12*time.Second), "task_update", "topic_1", "shared_fold_b", map[string]any{
		"task": map[string]any{
			"id": "shared_fold_b", "topic_id": "topic_1", "status": "done",
			"result": map[string]any{"final": map[string]any{"output": "console done b output"}},
		},
	})
	seqIntFoldBUpsert := appendTaskJSONTarget(t, j, "integration", "evt_ifb_1", base.Add(13*time.Second), "task_upsert", "topic_1", "shared_fold_b", map[string]any{
		"task": map[string]any{"id": "shared_fold_b", "topic_id": "topic_1", "status": "queued", "task": "integration running b"},
	})
	seqIntFoldBRun := appendTaskJSONTarget(t, j, "integration", "evt_ifb_2", base.Add(14*time.Second), "task_update", "topic_1", "shared_fold_b", map[string]any{
		"task": map[string]any{"id": "shared_fold_b", "topic_id": "topic_1", "status": "running"},
	})

	res, err := j.Compact(context.Background(), CompactOptions{})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if res.PurgedReplacedTasks != 2 {
		t.Fatalf("PurgedReplacedTasks = %d, want 2 (only console's rows)", res.PurgedReplacedTasks)
	}
	if res.FoldedTaskUpdates != 2 {
		t.Fatalf("FoldedTaskUpdates = %d, want 2 (only console's shared_fold_a and shared_fold_b intermediates)", res.FoldedTaskUpdates)
	}

	for _, gone := range []Cursor{seqConRep1, seqConRep2, seqConFoldAMid, seqConFoldBMid} {
		if _, err := j.ReadAt(RecordRef{Seq: gone.Seq}); err == nil {
			t.Fatalf("expected seq %d to be deleted", gone.Seq)
		}
	}
	for _, kept := range []Cursor{
		seqIntRep1, seqIntRep2, seqConReplace,
		seqIntFoldAUpsert, seqIntFoldAMid1, seqIntFoldAMid2, seqConFoldAUpsert, seqConFoldADone,
		seqConFoldBUpsert, seqConFoldBDone, seqIntFoldBUpsert, seqIntFoldBRun,
	} {
		if _, err := j.ReadAt(RecordRef{Seq: kept.Seq}); err != nil {
			t.Fatalf("expected seq %d to survive: %v", kept.Seq, err)
		}
	}
	checkFTSIntegrity(t, j)

	if hits, _, err := j.Search(SearchOptions{Query: "console replaced secret", AllAudiences: true}); err != nil || len(hits) != 0 {
		t.Fatalf("Search(console replaced) = %#v, %v; want 0 hits", hits, err)
	}
	if hits, _, err := j.Search(SearchOptions{Query: "integration shared replaced prompt", AllAudiences: true}); err != nil || len(hits) != 1 {
		t.Fatalf("Search(integration live prompt) = %#v, %v; want 1 hit", hits, err)
	}
}

func TestJournalCompactConcurrentAppendInvalidatesCandidates(t *testing.T) {
	base := time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)

	t.Run("task becomes non-terminal between read and delete", func(t *testing.T) {
		dir := t.TempDir()
		j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		defer func() { _ = j.Close() }()

		writer, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
		if err != nil {
			t.Fatalf("open writer: %v", err)
		}
		defer func() { _ = writer.Close() }()

		seqUpsert := appendTaskJSON(t, j, "evt_r_1", base, "task_upsert", "topic_1", "task_race", map[string]any{
			"task": map[string]any{"id": "task_race", "topic_id": "topic_1", "status": "queued", "task": "race prompt"},
		})
		seqMid1 := appendTaskJSON(t, j, "evt_r_2", base.Add(time.Second), "task_update", "topic_1", "task_race", map[string]any{
			"task": map[string]any{"id": "task_race", "topic_id": "topic_1", "status": "running"},
		})
		seqMid2 := appendTaskJSON(t, j, "evt_r_3", base.Add(2*time.Second), "task_update", "topic_1", "task_race", map[string]any{
			"task": map[string]any{"id": "task_race", "topic_id": "topic_1", "status": "running"},
		})
		seqDone := appendTaskJSON(t, j, "evt_r_4", base.Add(3*time.Second), "task_update", "topic_1", "task_race", map[string]any{
			"task": map[string]any{
				"id": "task_race", "topic_id": "topic_1", "status": "done",
				"result": map[string]any{"final": map[string]any{"output": "initial done"}},
			},
		})

		var injected Cursor
		var injectedOnce bool
		res, err := j.compact(context.Background(), CompactOptions{}, &compactHooks{
			beforeDeleteBatch: func(phase string) {
				if phase == "fold_task_updates" && !injectedOnce {
					injectedOnce = true
					injected = appendTaskJSON(t, writer, "evt_r_reopen", base.Add(4*time.Second), "task_update", "topic_1", "task_race", map[string]any{
						"task": map[string]any{"id": "task_race", "topic_id": "topic_1", "status": "running"},
					})
				}
			},
		})
		if err != nil {
			t.Fatalf("compact() error = %v", err)
		}
		if !injectedOnce {
			t.Fatalf("expected fold_task_updates hook to fire")
		}
		if res.FoldedTaskUpdates != 0 {
			t.Fatalf("FoldedTaskUpdates = %d, want 0 after concurrent reopen", res.FoldedTaskUpdates)
		}
		for _, kept := range []Cursor{seqUpsert, seqMid1, seqMid2, seqDone, injected} {
			if _, err := j.ReadAt(RecordRef{Seq: kept.Seq}); err != nil {
				t.Fatalf("expected seq %d to survive: %v", kept.Seq, err)
			}
		}
		checkFTSIntegrity(t, j)
	})

	t.Run("deleted topic revived between read and delete", func(t *testing.T) {
		dir := t.TempDir()
		j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		defer func() { _ = j.Close() }()

		writer, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
		if err != nil {
			t.Fatalf("open writer: %v", err)
		}
		defer func() { _ = writer.Close() }()

		seqTop1 := appendTaskJSON(t, j, "evt_tr_1", base, "topic_upsert", "topic_rev_race", "", map[string]any{
			"topic": map[string]any{"id": "topic_rev_race", "title": "Original"},
		})
		seqTask1 := appendTaskJSON(t, j, "evt_tr_2", base.Add(time.Second), "task_upsert", "topic_rev_race", "task_rev_1", map[string]any{
			"task": map[string]any{"id": "task_rev_1", "topic_id": "topic_rev_race", "status": "done", "task": "revived topic early prompt"},
		})
		seqDel := appendTaskJSON(t, j, "evt_tr_3", base.Add(2*time.Second), "topic_deleted", "topic_rev_race", "", map[string]any{
			"topic": map[string]any{"id": "topic_rev_race", "title": "Original", "deleted_at": base.Add(2 * time.Second).Format(time.RFC3339)},
		})

		var seqRevived Cursor
		var injectedOnce bool
		res, err := j.compact(context.Background(), CompactOptions{}, &compactHooks{
			beforeDeleteBatch: func(phase string) {
				if phase == "deleted_topics" && !injectedOnce {
					injectedOnce = true
					seqRevived = appendTaskJSON(t, writer, "evt_tr_revived", base.Add(3*time.Second), "task_upsert", "topic_rev_race", "task_rev_2", map[string]any{
						"topic": map[string]any{"id": "topic_rev_race", "title": "Revived"},
						"task":  map[string]any{"id": "task_rev_2", "topic_id": "topic_rev_race", "status": "done", "task": "concurrently revived prompt"},
					})
				}
			},
		})
		if err != nil {
			t.Fatalf("compact() error = %v", err)
		}
		if !injectedOnce {
			t.Fatalf("expected deleted_topics hook to fire")
		}
		if res.PurgedDeletedTopics != 0 {
			t.Fatalf("PurgedDeletedTopics = %d, want 0 after concurrent revival", res.PurgedDeletedTopics)
		}
		if res.PurgedTopicMetadata != 0 {
			t.Fatalf("PurgedTopicMetadata = %d, want 0 after concurrent revival", res.PurgedTopicMetadata)
		}
		if len(res.DeletedTopicIDs) != 0 {
			t.Fatalf("DeletedTopicIDs = %#v, want empty after concurrent revival", res.DeletedTopicIDs)
		}
		for _, kept := range []Cursor{seqTop1, seqTask1, seqDel, seqRevived} {
			if _, err := j.ReadAt(RecordRef{Seq: kept.Seq}); err != nil {
				t.Fatalf("expected seq %d to survive: %v", kept.Seq, err)
			}
		}
		if hits, _, err := j.Search(SearchOptions{Query: "concurrently revived prompt", AllAudiences: true}); err != nil || len(hits) != 1 {
			t.Fatalf("Search(revived prompt) = %#v, %v; want 1 hit", hits, err)
		}
		checkFTSIntegrity(t, j)
	})

	t.Run("replaced task receives concurrent event between read and delete", func(t *testing.T) {
		dir := t.TempDir()
		j, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		defer func() { _ = j.Close() }()

		writer, err := New(JournalOptions{Dir: dir, SyncEachWrite: true})
		if err != nil {
			t.Fatalf("open writer: %v", err)
		}
		defer func() { _ = writer.Close() }()

		seqOld := appendTaskJSON(t, j, "evt_rr_1", base, "task_upsert", "topic_1", "task_rep_race", map[string]any{
			"task": map[string]any{"id": "task_rep_race", "topic_id": "topic_1", "status": "done", "task": "old replaced task"},
		})
		seqRep := appendTaskJSON(t, j, "evt_rr_2", base.Add(time.Second), "task_replace", "topic_1", "task_rep_new", map[string]any{
			"removed_task_ids": []string{"task_rep_race"},
			"task":             map[string]any{"id": "task_rep_new", "topic_id": "topic_1", "status": "done"},
		})

		var seqNew Cursor
		var injectedOnce bool
		res, err := j.compact(context.Background(), CompactOptions{}, &compactHooks{
			beforeDeleteBatch: func(phase string) {
				if phase == "replaced_tasks" && !injectedOnce {
					injectedOnce = true
					seqNew = appendTaskJSON(t, writer, "evt_rr_3", base.Add(2*time.Second), "task_update", "topic_1", "task_rep_race", map[string]any{
						"task": map[string]any{"id": "task_rep_race", "topic_id": "topic_1", "status": "running"},
					})
				}
			},
		})
		if err != nil {
			t.Fatalf("compact() error = %v", err)
		}
		if !injectedOnce {
			t.Fatalf("expected replaced_tasks hook to fire")
		}
		if res.PurgedReplacedTasks != 0 {
			t.Fatalf("PurgedReplacedTasks = %d, want 0 after concurrent append", res.PurgedReplacedTasks)
		}
		for _, kept := range []Cursor{seqOld, seqRep, seqNew} {
			if _, err := j.ReadAt(RecordRef{Seq: kept.Seq}); err != nil {
				t.Fatalf("expected seq %d to survive: %v", kept.Seq, err)
			}
		}
		checkFTSIntegrity(t, j)
	})
}

// realisticPayloadText builds a deterministic ~size-byte string with realistic token entropy
// (flate compresses ~3:1 rather than collapsing repeated characters to a few hundred bytes).
func realisticPayloadText(seed, size int) string {
	words := [...]string{
		"handler", "request", "context", "database", "transaction", "sqlite", "journal", "compaction",
		"snapshot", "payload", "terminal", "status", "metadata", "schedule", "message", "summary",
		"artifact", "workflow", "dispatch", "provider", "response", "markdown", "endpoint", "pipeline",
		"segment", "storage", "trigger", "session", "browser", "command", "timeout", "retries",
	}
	var b strings.Builder
	b.Grow(size + 64)
	x := uint64(seed)*6364136223846793005 + 1442695040888963407
	for b.Len() < size {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		b.WriteString(words[x%uint64(len(words))])
		if x&7 == 0 {
			b.WriteByte('_')
			b.WriteByte('0' + byte((x>>8)%10))
			b.WriteByte('0' + byte((x>>12)%10))
			b.WriteByte('a' + byte((x>>16)%26))
		}
		if x&31 == 0 {
			b.WriteByte('\n')
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()[:size]
}

func TestJournalCompactWriteLockDoesNotScaleWithPayloadSize(t *testing.T) {
	runCase := func(t *testing.T, payloadBytes int, withConcurrentWriter bool) (totalElapsed, maxWriteTx, totalWriteTx time.Duration, txCount int, appendsDuring int64) {
		t.Helper()
		dir := t.TempDir()
		j, err := New(JournalOptions{Dir: dir, SyncEachWrite: false})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		defer func() { _ = j.Close() }()

		db, err := j.handle()
		if err != nil {
			t.Fatal(err)
		}
		base := time.Date(2026, 10, 4, 10, 0, 0, 0, time.UTC)
		tx, err := db.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		insertRaw := func(id, typ, topicID, taskID string, payload map[string]any) {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := insertEvent(context.Background(), tx, Event{
				ID:            id,
				Time:          base.UTC().Format(time.RFC3339Nano),
				Domain:        "task",
				Type:          typ,
				SchemaVersion: 1,
				Trace:         Trace{Runtime: "console", Target: "console", TopicID: topicID, TaskID: taskID},
				Payload:       raw,
			}); err != nil {
				t.Fatal(err)
			}
		}

		const taskCount = 400
		for i := 0; i < taskCount; i++ {
			tid := fmt.Sprintf("task_scale_%d", i)
			top := fmt.Sprintf("topic_scale_%d", i%10)
			insertRaw(fmt.Sprintf("es_u_%d", i), "task_upsert", top, tid, map[string]any{
				"task": map[string]any{"id": tid, "topic_id": top, "status": "queued", "task": fmt.Sprintf("prompt %d", i)},
			})
			for s := 0; s < 3; s++ {
				insertRaw(fmt.Sprintf("es_r_%d_%d", i, s), "task_update", top, tid, map[string]any{
					"task": map[string]any{"id": tid, "topic_id": top, "status": "running"},
				})
			}
			resultObj := map[string]any{
				"final": map[string]any{"output": fmt.Sprintf("done %d", i)},
			}
			if payloadBytes > 0 {
				resultObj["trace_blob"] = realisticPayloadText(i+1, payloadBytes)
			}
			insertRaw(fmt.Sprintf("es_d_%d", i), "task_update", top, tid, map[string]any{
				"task": map[string]any{"id": tid, "topic_id": top, "status": "done", "result": resultObj},
			})
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}

		var (
			stopWriter chan struct{}
			wg         sync.WaitGroup
			appended   atomic.Int64
			writeErrMu sync.Mutex
			writeErrs  []error
			writer     *Journal
		)
		if withConcurrentWriter {
			writer, err = New(JournalOptions{Dir: dir, SyncEachWrite: false})
			if err != nil {
				t.Fatalf("open concurrent writer: %v", err)
			}
			defer func() { _ = writer.Close() }()
			stopWriter = make(chan struct{})
			wg.Add(1)
			go func() {
				defer wg.Done()
				raw, _ := json.Marshal(map[string]any{
					"task": map[string]any{"id": "live_scale", "topic_id": "topic_scale_0", "status": "done", "task": "live append"},
				})
				for i := 0; ; i++ {
					select {
					case <-stopWriter:
						return
					default:
					}
					if _, err := writer.Append(Event{
						ID:            fmt.Sprintf("evt_scale_live_%d", i),
						Time:          base.Add(time.Hour).Format(time.RFC3339Nano),
						Domain:        "task",
						Type:          "task_upsert",
						SchemaVersion: 1,
						Trace:         Trace{Runtime: "console", Target: "console", TopicID: "topic_scale_0", TaskID: fmt.Sprintf("live_%d", i)},
						Payload:       raw,
					}); err != nil {
						writeErrMu.Lock()
						writeErrs = append(writeErrs, err)
						writeErrMu.Unlock()
						return
					}
					appended.Add(1)
					time.Sleep(time.Millisecond)
				}
			}()
			deadline := time.Now().Add(2 * time.Second)
			for appended.Load() == 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
		}

		appendedBefore := appended.Load()
		start := time.Now()
		res, err := j.compact(context.Background(), CompactOptions{
			Vacuum: sqlitedb.VacuumOptions{MinFreeRatio: -1, MinFreeBytes: -1},
		}, &compactHooks{
			afterWriteTx: func(_ string, d time.Duration) {
				txCount++
				totalWriteTx += d
				if d > maxWriteTx {
					maxWriteTx = d
				}
			},
		})
		totalElapsed = time.Since(start)
		appendsDuring = appended.Load() - appendedBefore

		if withConcurrentWriter {
			close(stopWriter)
			wg.Wait()
			if len(writeErrs) > 0 {
				t.Fatalf("concurrent writer failed with %d error(s), first: %v", len(writeErrs), writeErrs[0])
			}
		}
		if err != nil {
			t.Fatalf("compact() error = %v", err)
		}
		if res.FoldedTaskUpdates != taskCount*3 {
			t.Fatalf("FoldedTaskUpdates = %d, want %d", res.FoldedTaskUpdates, taskCount*3)
		}
		checkFTSIntegrity(t, j)
		return totalElapsed, maxWriteTx, totalWriteTx, txCount, appendsDuring
	}

	smallTotal, smallMaxTx, smallSumTx, smallTxs, _ := runCase(t, 0, false)
	largeTotal, largeMaxTx, largeSumTx, largeTxs, appendsDuring := runCase(t, 100<<10, true)

	t.Logf("small payloads: total=%v maxWriteTx=%v totalWriteTx=%v (%d txs)", smallTotal, smallMaxTx, smallSumTx, smallTxs)
	t.Logf("100KB payloads: total=%v maxWriteTx=%v totalWriteTx=%v (%d txs) appendsDuring=%d", largeTotal, largeMaxTx, largeSumTx, largeTxs, appendsDuring)

	if largeMaxTx >= sqlitedb.BusyTimeout {
		t.Fatalf("max single write tx = %v, want < BusyTimeout (%v)", largeMaxTx, sqlitedb.BusyTimeout)
	}
	if largeSumTx >= sqlitedb.BusyTimeout {
		t.Fatalf("sum of write txs = %v, want < BusyTimeout (%v)", largeSumTx, sqlitedb.BusyTimeout)
	}
	// Each write tx only deletes a batch of seqs; it must stay far below BusyTimeout even with 100KB terminal payloads.
	if largeMaxTx > 2*time.Second {
		t.Fatalf("max single write tx = %v with 100KB payloads, want <= 2s (payload decode must happen outside write lock)", largeMaxTx)
	}
	// Read/decode of ~40MB of JSON payloads must dominate wall time over write-locked deletes.
	if largeTotal <= largeSumTx {
		t.Fatalf("expected non-locked read/decode time to exceed totalWriteTx: total=%v totalWriteTx=%v", largeTotal, largeSumTx)
	}
	if appendsDuring < 5 {
		t.Fatalf("expected concurrent writer to make progress during 100KB-payload compaction, got %d appends during compact", appendsDuring)
	}
}

func TestJournalCompactLargeJournalTimingAndConcurrentWriter(t *testing.T) {
	dir := t.TempDir()
	j, err := New(JournalOptions{Dir: dir, SyncEachWrite: false})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer func() { _ = j.Close() }()

	// Build a large journal (~10,160 rows) with realistic ~100 KB result payloads on terminal rows:
	// - 1,000 terminal tasks x 5 events (1 upsert + 3 intermediate updates + 1 done update with ~100KB result) = 5,000 rows
	// - 10 deleted topics x 200 rows + 1 tombstone = 2,010 rows
	// - 50 replaced tasks x 2 rows + 1 task_replace = 150 rows
	// - 50 live topics x 10 metadata rows = 500 rows
	// - 2,500 live single-row tasks = 2,500 rows
	db, err := j.handle()
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}

	insertRaw := func(id, typ, target, topicID, taskID string, at time.Time, payload map[string]any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := insertEvent(context.Background(), tx, Event{
			ID:            id,
			Time:          at.UTC().Format(time.RFC3339Nano),
			Domain:        "task",
			Type:          typ,
			SchemaVersion: 1,
			Trace:         Trace{Runtime: target, Target: target, TopicID: topicID, TaskID: taskID},
			Payload:       raw,
		}); err != nil {
			t.Fatal(err)
		}
	}

	const terminalPayloadBytes = 100 << 10
	for i := 0; i < 1000; i++ {
		tid := fmt.Sprintf("task_term_%d", i)
		top := fmt.Sprintf("topic_live_%d", i%50)
		insertRaw(fmt.Sprintf("e_tu_%d", i), "task_upsert", "console", top, tid, base, map[string]any{
			"task": map[string]any{"id": tid, "topic_id": top, "status": "queued", "task": fmt.Sprintf("terminal prompt %d", i)},
		})
		for s := 0; s < 3; s++ {
			insertRaw(fmt.Sprintf("e_tr_%d_%d", i, s), "task_update", "console", top, tid, base, map[string]any{
				"task": map[string]any{"id": tid, "topic_id": top, "status": "running"},
			})
		}
		insertRaw(fmt.Sprintf("e_td_%d", i), "task_update", "console", top, tid, base, map[string]any{
			"task": map[string]any{
				"id": tid, "topic_id": top, "status": "done",
				"result": map[string]any{
					"final": map[string]any{"output": fmt.Sprintf("done %d", i)},
					"trace": realisticPayloadText(i+1, terminalPayloadBytes),
				},
			},
		})
	}
	deletedAt := base.Add(time.Hour).Format(time.RFC3339)
	for d := 0; d < 10; d++ {
		top := fmt.Sprintf("topic_del_%d", d)
		for k := 0; k < 200; k++ {
			tid := fmt.Sprintf("task_del_%d_%d", d, k)
			insertRaw(fmt.Sprintf("e_dt_%d_%d", d, k), "task_upsert", "console", top, tid, base, map[string]any{
				"task": map[string]any{"id": tid, "topic_id": top, "status": "done", "task": fmt.Sprintf("deleted prompt %d %d", d, k)},
			})
		}
		insertRaw(fmt.Sprintf("e_dt_tomb_%d", d), "topic_deleted", "console", top, "", base.Add(time.Hour), map[string]any{
			"topic": map[string]any{"id": top, "deleted_at": deletedAt},
		})
	}
	for r := 0; r < 50; r++ {
		oldID := fmt.Sprintf("task_rep_old_%d", r)
		newID := fmt.Sprintf("task_rep_new_%d", r)
		insertRaw(fmt.Sprintf("e_ro1_%d", r), "task_upsert", "console", "topic_live_0", oldID, base, map[string]any{
			"task": map[string]any{"id": oldID, "topic_id": "topic_live_0", "status": "queued", "task": "old"},
		})
		insertRaw(fmt.Sprintf("e_ro2_%d", r), "task_update", "console", "topic_live_0", oldID, base, map[string]any{
			"task": map[string]any{"id": oldID, "topic_id": "topic_live_0", "status": "done"},
		})
		insertRaw(fmt.Sprintf("e_rn_%d", r), "task_replace", "console", "topic_live_0", newID, base, map[string]any{
			"removed_task_ids": []string{oldID},
			"task":             map[string]any{"id": newID, "topic_id": "topic_live_0", "status": "done"},
		})
	}
	for m := 0; m < 50; m++ {
		top := fmt.Sprintf("topic_live_%d", m)
		for u := 0; u < 10; u++ {
			insertRaw(fmt.Sprintf("e_tm_%d_%d", m, u), "topic_title_updated", "console", top, "", base, map[string]any{
				"topic": map[string]any{"id": top, "title": fmt.Sprintf("Title %d", u)},
			})
		}
	}
	for s := 0; s < 2500; s++ {
		tid := fmt.Sprintf("task_single_%d", s)
		insertRaw(fmt.Sprintf("e_s_%d", s), "task_upsert", "console", "topic_live_1", tid, base, map[string]any{
			"task": map[string]any{"id": tid, "topic_id": "topic_live_1", "status": "done", "task": "single row"},
		})
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	maxBefore := maxSeqOf(t, j)

	// Open a separate Journal handle on the same directory to exercise real concurrent SQLite locking.
	writer, err := New(JournalOptions{Dir: dir, SyncEachWrite: false})
	if err != nil {
		t.Fatalf("open concurrent writer: %v", err)
	}
	defer func() { _ = writer.Close() }()

	stopWriter := make(chan struct{})
	var appended atomic.Int64
	var writeErrMu sync.Mutex
	var writeErrs []error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		raw, _ := json.Marshal(map[string]any{
			"task": map[string]any{"id": "live_turn", "topic_id": "topic_live_0", "status": "done", "task": "concurrent live turn"},
		})
		for i := 0; ; i++ {
			select {
			case <-stopWriter:
				return
			default:
			}
			cur, err := writer.Append(Event{
				ID:            fmt.Sprintf("evt_concurrent_%d", i),
				Time:          base.Add(2 * time.Hour).Format(time.RFC3339Nano),
				Domain:        "task",
				Type:          "task_upsert",
				SchemaVersion: 1,
				Trace:         Trace{Runtime: "console", Target: "console", TopicID: "topic_live_0", TaskID: fmt.Sprintf("live_%d", i)},
				Payload:       raw,
			})
			if err != nil {
				writeErrMu.Lock()
				writeErrs = append(writeErrs, err)
				writeErrMu.Unlock()
				return
			}
			if cur.Seq <= maxBefore {
				writeErrMu.Lock()
				writeErrs = append(writeErrs, fmt.Errorf("concurrent append seq %d <= maxBefore %d", cur.Seq, maxBefore))
				writeErrMu.Unlock()
				return
			}
			appended.Add(1)
			time.Sleep(time.Millisecond)
		}
	}()

	// Wait until the concurrent writer has started appending before starting Compact.
	deadline := time.Now().Add(2 * time.Second)
	for appended.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	appendedBefore := appended.Load()
	var (
		maxWriteTx   time.Duration
		totalWriteTx time.Duration
		writeTxCount int
	)
	start := time.Now()
	res, err := j.compact(context.Background(), CompactOptions{
		Vacuum: sqlitedb.VacuumOptions{MinFreeRatio: -1, MinFreeBytes: -1},
	}, &compactHooks{
		afterWriteTx: func(_ string, d time.Duration) {
			writeTxCount++
			totalWriteTx += d
			if d > maxWriteTx {
				maxWriteTx = d
			}
		},
	})
	elapsed := time.Since(start)
	appendedDuring := appended.Load() - appendedBefore

	// Let writer perform a few more appends after compaction finishes, then stop it.
	afterStart := appended.Load()
	postDeadline := time.Now().Add(2 * time.Second)
	for appended.Load() < afterStart+5 && time.Now().Before(postDeadline) {
		time.Sleep(time.Millisecond)
	}
	close(stopWriter)
	wg.Wait()

	t.Logf("Compacted %d-row journal (~100KB terminal payloads) in %v (writeTx: max=%v total=%v count=%d): deleted=%d (folded=%d, deleted_topics=%d, replaced=%d, metadata=%d); concurrent appends=%d (during=%d)",
		maxBefore, elapsed, maxWriteTx, totalWriteTx, writeTxCount, res.TotalDeleted(), res.FoldedTaskUpdates, res.PurgedDeletedTopics, res.PurgedReplacedTasks, res.PurgedTopicMetadata, appended.Load(), appendedDuring)

	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if len(writeErrs) > 0 {
		t.Fatalf("concurrent writer failed with %d error(s), first: %v", len(writeErrs), writeErrs[0])
	}
	if appended.Load() < 5 {
		t.Fatalf("concurrent writer appended only %d events, want >= 5", appended.Load())
	}
	if appendedDuring < 5 {
		t.Fatalf("concurrent writer appended only %d events during compaction, want >= 5", appendedDuring)
	}
	if res.FoldedTaskUpdates != 3000 {
		t.Fatalf("FoldedTaskUpdates = %d, want 3000", res.FoldedTaskUpdates)
	}
	if res.PurgedDeletedTopics != 2000 {
		t.Fatalf("PurgedDeletedTopics = %d, want 2000", res.PurgedDeletedTopics)
	}
	if res.PurgedReplacedTasks != 100 {
		t.Fatalf("PurgedReplacedTasks = %d, want 100", res.PurgedReplacedTasks)
	}
	if res.PurgedTopicMetadata != 450 {
		t.Fatalf("PurgedTopicMetadata = %d, want 450", res.PurgedTopicMetadata)
	}
	// Each write-locked delete batch must stay well below BusyTimeout (10s).
	if maxWriteTx >= sqlitedb.BusyTimeout {
		t.Fatalf("max write tx took %v on %d rows, want under BusyTimeout (%v)", maxWriteTx, maxBefore, sqlitedb.BusyTimeout)
	}
	if totalWriteTx >= sqlitedb.BusyTimeout {
		t.Fatalf("total write tx time %v on %d rows, want under BusyTimeout (%v)", totalWriteTx, maxBefore, sqlitedb.BusyTimeout)
	}
	checkFTSIntegrity(t, j)
}
