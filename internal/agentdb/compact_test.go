package agentdb

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

func TestDBCompactTopicContextsSnapshotsAndBusRetention(t *testing.T) {
	ctx := context.Background()
	db, err := OpenWithoutImports(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("OpenWithoutImports() error = %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	coldTime := now.Add(-45 * 24 * time.Hour)
	freshTime := now.Add(-5 * 24 * time.Hour)
	oldBus := now.Add(-10 * 24 * time.Hour)
	freshBus := now.Add(-2 * 24 * time.Hour)

	bigRequest := bytes.Repeat([]byte("R"), 64*1024)

	// 1. topic_contexts & topic_context_snapshots:
	//    - deleted topic ("topic_del"): both rows should be deleted
	//    - cold live topic ("topic_cold"): context & snapshot head kept, request nulled
	//    - fresh live topic ("topic_fresh"): context, snapshot head & request kept
	//    - empty topic_id (""): never treated as deleted
	for _, row := range []struct {
		key, topicID string
		ts           time.Time
		req          []byte
	}{
		{"console:topic_del", "topic_del", freshTime, bigRequest},
		{"console:topic_cold", "topic_cold", coldTime, bigRequest},
		{"console:topic_fresh", "topic_fresh", freshTime, bigRequest},
		{"tg:no_topic", "", freshTime, bigRequest},
	} {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO topic_contexts (conversation_key, topic_id, runtime, model, used_input_tokens, updated_at)
			VALUES (?, ?, 'console', 'gpt-test', 1234, ?)`,
			row.key, row.topicID, FormatTime(row.ts)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO topic_context_snapshots (conversation_key, topic_id, run_id, model, captured_at, snapshot, request)
			VALUES (?, ?, 'run_1', 'gpt-test', ?, '{"head":true}', ?)`,
			row.key, row.topicID, FormatTime(row.ts), row.req); err != nil {
			t.Fatal(err)
		}
	}

	// 2. contact_bus_inbox: old (>7d) deleted, fresh (<7d) kept.
	for i := 0; i < 20; i++ {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO contact_bus_inbox (channel, platform_message_id, conversation_key, seen_at)
			VALUES ('telegram', ?, 'tg:1', ?)`,
			fmt.Sprintf("old_msg_%d", i), FormatTimePrecise(oldBus.Add(time.Duration(i)*time.Second))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO contact_bus_inbox (channel, platform_message_id, conversation_key, seen_at)
		VALUES ('telegram', 'fresh_msg', 'tg:1', ?)`,
		FormatTimePrecise(freshBus)); err != nil {
		t.Fatal(err)
	}

	// 3. contact_bus_outbox:
	//    - old sent -> deleted
	//    - old failed -> deleted
	//    - old pending -> MUST STAY (never deleted!)
	//    - fresh sent & fresh failed -> stay
	for _, item := range []struct {
		key    string
		status string
		ts     time.Time
		body   []byte
	}{
		{"old_sent", "sent", oldBus, bigRequest},
		{"old_failed", "failed", oldBus, bigRequest},
		{"old_pending", "pending", oldBus, bigRequest},
		{"fresh_sent", "sent", freshBus, []byte("ok")},
		{"fresh_failed", "failed", freshBus, []byte("err")},
	} {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO contact_bus_outbox (channel, idempotency_key, status, payload, created_at, updated_at)
			VALUES ('telegram', ?, ?, ?, ?, ?)`,
			item.key, item.status, item.body, FormatTimePrecise(item.ts), FormatTimePrecise(item.ts)); err != nil {
			t.Fatal(err)
		}
	}

	res, err := db.Compact(ctx, CompactOptions{
		Now: now,
		DeletedTopicIDs: []DeletedTopic{
			{Target: "console", TopicID: "topic_del"},
			{Target: "console", TopicID: ""},
			{Target: "console", TopicID: "topic_del"},
		},
		Vacuum: sqlitedb.VacuumOptions{MinFreeRatio: 0.20},
	})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}

	if res.DeletedTopicContexts != 1 {
		t.Fatalf("DeletedTopicContexts = %d, want 1", res.DeletedTopicContexts)
	}
	if res.DeletedTopicContextSnapshots != 1 {
		t.Fatalf("DeletedTopicContextSnapshots = %d, want 1", res.DeletedTopicContextSnapshots)
	}
	if res.NulledColdSnapshotRequests != 1 {
		t.Fatalf("NulledColdSnapshotRequests = %d, want 1", res.NulledColdSnapshotRequests)
	}
	if res.PrunedBusInbox != 20 {
		t.Fatalf("PrunedBusInbox = %d, want 20", res.PrunedBusInbox)
	}
	if res.PrunedBusOutbox != 2 {
		t.Fatalf("PrunedBusOutbox = %d, want 2", res.PrunedBusOutbox)
	}
	if !res.Vacuumed {
		t.Fatalf("Vacuumed = false, want true")
	}

	// Verify topic_contexts: topic_del gone; topic_cold, topic_fresh, empty topic_id kept with stats.
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM topic_contexts WHERE conversation_key = 'console:topic_del'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted topic_contexts count = %d, err = %v; want 0", count, err)
	}
	var usedTokens int64
	if err := db.QueryRowContext(ctx, `SELECT used_input_tokens FROM topic_contexts WHERE conversation_key = 'console:topic_cold'`).Scan(&usedTokens); err != nil || usedTokens != 1234 {
		t.Fatalf("cold topic_contexts stats = %d, %v; want 1234", usedTokens, err)
	}

	// Verify topic_context_snapshots: cold has request IS NULL and snapshot intact; fresh still has request.
	var coldSnap string
	var coldReq []byte
	if err := db.QueryRowContext(ctx, `SELECT snapshot, request FROM topic_context_snapshots WHERE conversation_key = 'console:topic_cold'`).Scan(&coldSnap, &coldReq); err != nil {
		t.Fatalf("read cold snapshot: %v", err)
	}
	if coldSnap != `{"head":true}` || coldReq != nil {
		t.Fatalf("cold snapshot = (%q, len=%d), want head kept and request NULL", coldSnap, len(coldReq))
	}
	var freshReq []byte
	if err := db.QueryRowContext(ctx, `SELECT request FROM topic_context_snapshots WHERE conversation_key = 'console:topic_fresh'`).Scan(&freshReq); err != nil || len(freshReq) != len(bigRequest) {
		t.Fatalf("fresh snapshot request len = %d, err = %v; want %d", len(freshReq), err, len(bigRequest))
	}
	var noTopicCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM topic_contexts WHERE conversation_key = 'tg:no_topic'`).Scan(&noTopicCount); err != nil || noTopicCount != 1 {
		t.Fatalf("empty topic_id row count = %d, err = %v; want 1", noTopicCount, err)
	}

	// Verify inbox: only fresh_msg survives.
	var inboxID string
	if err := db.QueryRowContext(ctx, `SELECT platform_message_id FROM contact_bus_inbox`).Scan(&inboxID); err != nil || inboxID != "fresh_msg" {
		t.Fatalf("surviving inbox = %q, %v; want fresh_msg", inboxID, err)
	}

	// Verify outbox: old_pending, fresh_sent, fresh_failed survive; old_sent and old_failed gone.
	for _, wantPresent := range []string{"old_pending", "fresh_sent", "fresh_failed"} {
		var status string
		if err := db.QueryRowContext(ctx, `SELECT status FROM contact_bus_outbox WHERE idempotency_key = ?`, wantPresent).Scan(&status); err != nil {
			t.Fatalf("expected outbox row %q to survive, err = %v", wantPresent, err)
		}
	}
	for _, wantGone := range []string{"old_sent", "old_failed"} {
		var status string
		err := db.QueryRowContext(ctx, `SELECT status FROM contact_bus_outbox WHERE idempotency_key = ?`, wantGone).Scan(&status)
		if err != sql.ErrNoRows {
			t.Fatalf("expected outbox row %q to be deleted, err = %v", wantGone, err)
		}
	}

	// Second compaction run is an idempotent no-op.
	res2, err := db.Compact(ctx, CompactOptions{
		Now:             now,
		DeletedTopicIDs: []DeletedTopic{{Target: "console", TopicID: "topic_del"}},
	})
	if err != nil {
		t.Fatalf("second Compact() error = %v", err)
	}
	if res2.TotalAffected() != 0 || res2.Vacuumed {
		t.Fatalf("second Compact() = %#v, want 0 affected and Vacuumed=false", res2)
	}
}

func TestDBCompactScopesDeletedTopicsByTarget(t *testing.T) {
	ctx := context.Background()
	db, err := OpenWithoutImports(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("OpenWithoutImports() error = %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	ts := FormatTime(now)

	// Seed topic_contexts + topic_context_snapshots across targets sharing topic IDs.
	for _, row := range []struct {
		key, topicID, runtime string
		hasContext            bool
	}{
		// Shared "_awareness": console is deleted, integration must stay intact.
		{"console:_awareness", "_awareness", "console", true},
		{"integration:_awareness", "_awareness", "integration", true},
		// Chat CLI shares console topic with conversation_key "console:<topic_id>" and runtime "chat".
		{"console:chat_shared", "chat_shared", "chat", true},
		// Custom integration session key: matched via topic_contexts.runtime = 'integration'.
		{"sess_custom_1", "custom_t", "integration", true},
		// Orphan snapshot with non-canonical key and no topic_contexts row: narrowest safe default leaves it alone.
		{"orphan_unowned_key", "custom_t", "", false},
		// Orphan snapshot with canonical console key and no topic_contexts row: deleted via canonical key.
		{"console:orphan_canonical", "orphan_canonical", "", false},
		// Untargeted context/snapshot row (runtime=''): deleted by untargeted tombstone.
		{"legacy_untargeted", "untargeted_t", "", true},
	} {
		if row.hasContext {
			if _, err := db.ExecContext(ctx, `
				INSERT INTO topic_contexts (conversation_key, topic_id, runtime, model, used_input_tokens, updated_at)
				VALUES (?, ?, ?, 'gpt-test', 100, ?)`,
				row.key, row.topicID, row.runtime, ts); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO topic_context_snapshots (conversation_key, topic_id, run_id, model, captured_at, snapshot, request)
			VALUES (?, ?, 'run_1', 'gpt-test', ?, '{}', ?)`,
			row.key, row.topicID, ts, []byte("req")); err != nil {
			t.Fatal(err)
		}
	}

	res, err := db.Compact(ctx, CompactOptions{
		Now: now,
		DeletedTopicIDs: []DeletedTopic{
			{Target: "console", TopicID: "_awareness"},
			{Target: "console", TopicID: "chat_shared"},
			{Target: "integration", TopicID: "custom_t"},
			{Target: "console", TopicID: "orphan_canonical"},
			// Untargeted tombstone for "_awareness" must NOT touch integration:_awareness.
			{Target: "", TopicID: "_awareness"},
			{Target: "", TopicID: "untargeted_t"},
		},
		ColdSnapshotRetention: -1,
		BusInboxRetention:     -1,
		BusOutboxRetention:    -1,
	})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if res.DeletedTopicContexts != 4 {
		t.Fatalf("DeletedTopicContexts = %d, want 4", res.DeletedTopicContexts)
	}
	if res.DeletedTopicContextSnapshots != 5 {
		t.Fatalf("DeletedTopicContextSnapshots = %d, want 5", res.DeletedTopicContextSnapshots)
	}

	assertRowCount := func(table, key string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE conversation_key = ?`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Fatalf("%s[%q] count = %d, want %d", table, key, n, want)
		}
	}

	for _, gone := range []string{"console:_awareness", "console:chat_shared", "sess_custom_1", "legacy_untargeted"} {
		assertRowCount("topic_contexts", gone, 0)
		assertRowCount("topic_context_snapshots", gone, 0)
	}
	assertRowCount("topic_context_snapshots", "console:orphan_canonical", 0)

	// Other target's shared topic and unattributable orphan snapshot survive untouched.
	assertRowCount("topic_contexts", "integration:_awareness", 1)
	assertRowCount("topic_context_snapshots", "integration:_awareness", 1)
	assertRowCount("topic_context_snapshots", "orphan_unowned_key", 1)
}
