package agentdb

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// TopicRecapMaxPerTopic caps how many newest away recaps are retained per topic.
const TopicRecapMaxPerTopic = 20

// TopicRecap is an inline away recap anchored immediately after AfterTaskID in a Console topic.
type TopicRecap struct {
	ID          string `json:"id"`
	TopicID     string `json:"topic_id"`
	AfterTaskID string `json:"after_task_id"`
	Ask         string `json:"ask"`
	Recap       string `json:"recap"`
	Model       string `json:"model"`
	CreatedAt   string `json:"created_at"`
}

// TopicRecapID returns the deterministic recap ID for (topicID, afterTaskID):
// "recap-" + sha1(topicID + "\x00" + afterTaskID)[:16].
func TopicRecapID(topicID, afterTaskID string) string {
	topicID = strings.TrimSpace(topicID)
	afterTaskID = strings.TrimSpace(afterTaskID)
	sum := sha1.Sum([]byte(topicID + "\x00" + afterTaskID))
	return "recap-" + hex.EncodeToString(sum[:])[:16]
}

// PutTopicRecap inserts or updates a recap for (TopicID, AfterTaskID) and trims the topic's stored
// recaps to the TopicRecapMaxPerTopic newest rows.
func (d *DB) PutTopicRecap(ctx context.Context, item TopicRecap) (TopicRecap, error) {
	if d == nil || d.DB == nil {
		return TopicRecap{}, fmt.Errorf("agent database is not open")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	item.TopicID = strings.TrimSpace(item.TopicID)
	item.AfterTaskID = strings.TrimSpace(item.AfterTaskID)
	item.Ask = strings.TrimSpace(item.Ask)
	item.Recap = strings.TrimSpace(item.Recap)
	item.Model = strings.TrimSpace(item.Model)
	item.CreatedAt = strings.TrimSpace(item.CreatedAt)
	if item.TopicID == "" {
		return TopicRecap{}, fmt.Errorf("topic_id is required")
	}
	if item.AfterTaskID == "" {
		return TopicRecap{}, fmt.Errorf("after_task_id is required")
	}
	if item.Recap == "" {
		return TopicRecap{}, fmt.Errorf("recap is required")
	}
	item.ID = TopicRecapID(item.TopicID, item.AfterTaskID)
	if item.CreatedAt == "" {
		item.CreatedAt = FormatTimePrecise(time.Now())
	}

	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return TopicRecap{}, fmt.Errorf("begin put topic recap: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO topic_recaps (id, topic_id, after_task_id, ask, recap, model, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.TopicID, item.AfterTaskID, item.Ask, item.Recap, item.Model, item.CreatedAt,
	); err != nil {
		return TopicRecap{}, fmt.Errorf("upsert topic recap: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM topic_recaps
		WHERE topic_id = ?
		  AND rowid NOT IN (
		    SELECT rowid FROM topic_recaps
		    WHERE topic_id = ?
		    ORDER BY created_at DESC, rowid DESC
		    LIMIT ?
		  )`,
		item.TopicID, item.TopicID, TopicRecapMaxPerTopic,
	); err != nil {
		return TopicRecap{}, fmt.Errorf("cap topic recaps: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return TopicRecap{}, fmt.Errorf("commit put topic recap: %w", err)
	}
	return item, nil
}

// ListTopicRecaps returns the stored recaps for topicID (at most TopicRecapMaxPerTopic newest),
// ordered oldest-to-newest so they match conversation timeline order.
func (d *DB) ListTopicRecaps(ctx context.Context, topicID string) ([]TopicRecap, error) {
	return d.ListAndPruneTopicRecaps(ctx, topicID, nil)
}

// ListAndPruneTopicRecaps lists stored recaps for topicID in chronological order, and when keep is
// non-nil, deletes and omits any recap whose after_task_id keep rejects.
func (d *DB) ListAndPruneTopicRecaps(ctx context.Context, topicID string, keep func(afterTaskID string) bool) ([]TopicRecap, error) {
	if d == nil || d.DB == nil {
		return []TopicRecap{}, fmt.Errorf("agent database is not open")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return []TopicRecap{}, nil
	}
	rows, err := d.DB.QueryContext(ctx, `
		SELECT id, topic_id, after_task_id, ask, recap, model, created_at
		FROM (
			SELECT rowid, id, topic_id, after_task_id, ask, recap, model, created_at
			FROM topic_recaps
			WHERE topic_id = ?
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		)
		ORDER BY created_at ASC, rowid ASC`,
		topicID, TopicRecapMaxPerTopic,
	)
	if err != nil {
		return []TopicRecap{}, fmt.Errorf("list topic recaps: %w", err)
	}
	var loaded []TopicRecap
	for rows.Next() {
		var item TopicRecap
		var model sql.NullString
		if err := rows.Scan(&item.ID, &item.TopicID, &item.AfterTaskID, &item.Ask, &item.Recap, &model, &item.CreatedAt); err != nil {
			_ = rows.Close()
			return []TopicRecap{}, fmt.Errorf("scan topic recap: %w", err)
		}
		item.Model = strings.TrimSpace(model.String)
		loaded = append(loaded, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return []TopicRecap{}, fmt.Errorf("iterate topic recaps: %w", err)
	}
	if err := rows.Close(); err != nil {
		return []TopicRecap{}, err
	}

	if keep == nil {
		if loaded == nil {
			return []TopicRecap{}, nil
		}
		return loaded, nil
	}

	kept := make([]TopicRecap, 0, len(loaded))
	var staleIDs []string
	for _, item := range loaded {
		if keep(item.AfterTaskID) {
			kept = append(kept, item)
		} else {
			staleIDs = append(staleIDs, item.ID)
		}
	}
	if len(staleIDs) > 0 {
		args := make([]any, 0, 1+len(staleIDs))
		args = append(args, topicID)
		for _, id := range staleIDs {
			args = append(args, id)
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(staleIDs)), ", ")
		_, _ = d.DB.ExecContext(ctx,
			`DELETE FROM topic_recaps WHERE topic_id = ? AND id IN (`+placeholders+`)`,
			args...,
		)
	}
	return kept, nil
}

// DeleteTopicRecaps deletes all stored recaps for topicID (used on /clear and topic deletion).
func (d *DB) DeleteTopicRecaps(ctx context.Context, topicID string) error {
	if d == nil || d.DB == nil {
		return fmt.Errorf("agent database is not open")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil
	}
	if _, err := d.DB.ExecContext(ctx, `DELETE FROM topic_recaps WHERE topic_id = ?`, topicID); err != nil {
		return fmt.Errorf("delete topic recaps: %w", err)
	}
	return nil
}

// DeleteTopicRecapsForTasks deletes recaps of topicID anchored after any of taskIDs.
func (d *DB) DeleteTopicRecapsForTasks(ctx context.Context, topicID string, taskIDs []string) error {
	if d == nil || d.DB == nil {
		return fmt.Errorf("agent database is not open")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || len(taskIDs) == 0 {
		return nil
	}
	args := make([]any, 0, 1+len(taskIDs))
	args = append(args, topicID)
	for _, raw := range taskIDs {
		if id := strings.TrimSpace(raw); id != "" {
			args = append(args, id)
		}
	}
	if len(args) <= 1 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(args)-1), ", ")
	if _, err := d.DB.ExecContext(ctx,
		`DELETE FROM topic_recaps WHERE topic_id = ? AND after_task_id IN (`+placeholders+`)`,
		args...,
	); err != nil {
		return fmt.Errorf("delete topic recaps for tasks: %w", err)
	}
	return nil
}
