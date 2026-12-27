package agentdb

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTopicRecapsMigrationDeterministicIDCapAndPruning(t *testing.T) {
	ctx := context.Background()
	db, err := OpenStateDir(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("OpenStateDir() error = %v", err)
	}
	defer func() { _ = db.Close() }()

	// Verify table and index exist in schema.
	var indexCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND tbl_name = 'topic_recaps' AND name = 'topic_recaps_by_topic_created'`,
	).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("topic_recaps_by_topic_created count = %d, err = %v", indexCount, err)
	}

	sum := sha1.Sum([]byte("topic-1\x00task-9"))
	wantID := "recap-" + hex.EncodeToString(sum[:])[:16]
	if got := TopicRecapID("topic-1", "task-9"); got != wantID || !strings.HasPrefix(got, "recap-") || len(got) != len("recap-")+16 {
		t.Fatalf("TopicRecapID() = %q, want %q", got, wantID)
	}

	// Insert 25 recaps in topic-1 and 2 recaps in topic-2: topic-1 must retain the 20 newest in chronological order.
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 25; i++ {
		_, err := db.PutTopicRecap(ctx, TopicRecap{
			TopicID:     "topic-1",
			AfterTaskID: fmt.Sprintf("task-%02d", i),
			Ask:         fmt.Sprintf("ask %d", i),
			Recap:       fmt.Sprintf("I completed step %d.", i),
			Model:       "gpt-test",
			CreatedAt:   FormatTimePrecise(base.Add(time.Duration(i) * time.Minute)),
		})
		if err != nil {
			t.Fatalf("PutTopicRecap(%d) error = %v", i, err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := db.PutTopicRecap(ctx, TopicRecap{
			TopicID:     "topic-2",
			AfterTaskID: fmt.Sprintf("other-%d", i),
			Ask:         "",
			Recap:       "I checked the logs.",
			CreatedAt:   FormatTimePrecise(base.Add(time.Duration(i) * time.Minute)),
		}); err != nil {
			t.Fatalf("PutTopicRecap(topic-2, %d) error = %v", i, err)
		}
	}

	recaps, err := db.ListTopicRecaps(ctx, "topic-1")
	if err != nil {
		t.Fatalf("ListTopicRecaps() error = %v", err)
	}
	if len(recaps) != TopicRecapMaxPerTopic {
		t.Fatalf("len(recaps) = %d, want %d", len(recaps), TopicRecapMaxPerTopic)
	}
	if recaps[0].AfterTaskID != "task-05" || recaps[len(recaps)-1].AfterTaskID != "task-24" {
		t.Fatalf("retained window = [%s .. %s], want [task-05 .. task-24]", recaps[0].AfterTaskID, recaps[len(recaps)-1].AfterTaskID)
	}

	var totalRows int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM topic_recaps WHERE topic_id = 'topic-1'`).Scan(&totalRows); err != nil || totalRows != 20 {
		t.Fatalf("stored rows in topic-1 = %d, want 20 (err=%v)", totalRows, err)
	}

	// Upsert on UNIQUE(topic_id, after_task_id) updates ask, recap, model, created_at without duplicating.
	updated, err := db.PutTopicRecap(ctx, TopicRecap{
		TopicID:     "topic-1",
		AfterTaskID: "task-24",
		Ask:         "updated ask",
		Recap:       "I finished the deployment after your approval.",
		Model:       "gpt-new",
		CreatedAt:   FormatTimePrecise(base.Add(40 * time.Minute)),
	})
	if err != nil {
		t.Fatalf("PutTopicRecap(upsert) error = %v", err)
	}
	if updated.ID != TopicRecapID("topic-1", "task-24") {
		t.Fatalf("updated.ID = %q", updated.ID)
	}
	recaps, err = db.ListTopicRecaps(ctx, "topic-1")
	if err != nil || len(recaps) != 20 || recaps[len(recaps)-1].Recap != "I finished the deployment after your approval." {
		t.Fatalf("after upsert: len=%d last=%+v err=%v", len(recaps), recaps[len(recaps)-1], err)
	}

	// DeleteTopicRecapsForTasks removes replaced tasks only.
	if err := db.DeleteTopicRecapsForTasks(ctx, "topic-1", []string{"task-23", "task-24"}); err != nil {
		t.Fatalf("DeleteTopicRecapsForTasks() error = %v", err)
	}
	recaps, err = db.ListTopicRecaps(ctx, "topic-1")
	if err != nil || len(recaps) != 18 || recaps[len(recaps)-1].AfterTaskID != "task-22" {
		t.Fatalf("after DeleteTopicRecapsForTasks: len=%d err=%v", len(recaps), err)
	}

	// ListAndPruneTopicRecaps omits and deletes recaps whose after_task_id is missing.
	pruned, err := db.ListAndPruneTopicRecaps(ctx, "topic-1", func(afterTaskID string) bool {
		return afterTaskID == "task-10" || afterTaskID == "task-22"
	})
	if err != nil || len(pruned) != 2 || pruned[0].AfterTaskID != "task-10" || pruned[1].AfterTaskID != "task-22" {
		t.Fatalf("ListAndPruneTopicRecaps() = %+v, err=%v", pruned, err)
	}
	if afterPrune, err := db.ListTopicRecaps(ctx, "topic-1"); err != nil || len(afterPrune) != 2 {
		t.Fatalf("persisted rows after prune = %d, err=%v", len(afterPrune), err)
	}

	// DeleteTopicRecaps clears topic-1 while leaving topic-2 intact.
	if err := db.DeleteTopicRecaps(ctx, "topic-1"); err != nil {
		t.Fatalf("DeleteTopicRecaps() error = %v", err)
	}
	if left, err := db.ListTopicRecaps(ctx, "topic-1"); err != nil || len(left) != 0 {
		t.Fatalf("topic-1 after clear = %+v, err=%v", left, err)
	}
	if other, err := db.ListTopicRecaps(ctx, "topic-2"); err != nil || len(other) != 2 {
		t.Fatalf("topic-2 = %+v, err=%v", other, err)
	}
}
