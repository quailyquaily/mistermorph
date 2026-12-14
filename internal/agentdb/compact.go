package agentdb

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

const (
	// DefaultColdSnapshotRetention is how long topic_context_snapshots.request is kept before
	// being nulled out for inactive topics.
	DefaultColdSnapshotRetention = 30 * 24 * time.Hour
	// DefaultBusRetention is how long contact_bus_inbox and terminal contact_bus_outbox rows
	// are retained before cleanup.
	DefaultBusRetention = 7 * 24 * time.Hour

	compactBatchSize = 500
)

// DeletedTopic identifies a deleted topic within a specific runtime target.
type DeletedTopic struct {
	Target  string
	TopicID string
}

// CompactOptions configures DB.Compact.
type CompactOptions struct {
	// Now overrides the clock used to compute retention cutoffs (defaults to time.Now).
	Now time.Time
	// DeletedTopicIDs are (target, topic_id) pairs whose latest journal event is topic_deleted.
	// Matching rows in topic_contexts and topic_context_snapshots for that target are deleted.
	DeletedTopicIDs []DeletedTopic
	// ColdSnapshotRetention nulls topic_context_snapshots.request payloads older than this window.
	// Zero uses DefaultColdSnapshotRetention (30 days); negative disables.
	ColdSnapshotRetention time.Duration
	// BusInboxRetention deletes contact_bus_inbox rows whose seen_at is older than this window.
	// Zero uses DefaultBusRetention (7 days); negative disables.
	BusInboxRetention time.Duration
	// BusOutboxRetention deletes terminal (sent/failed) contact_bus_outbox rows whose updated_at
	// is older than this window. Pending rows are never deleted.
	// Zero uses DefaultBusRetention (7 days); negative disables.
	BusOutboxRetention time.Duration
	// Vacuum controls post-compaction SQLite VACUUM thresholds.
	Vacuum sqlitedb.VacuumOptions
}

// CompactResult reports what DB.Compact modified and whether VACUUM ran.
type CompactResult struct {
	DeletedTopicContexts         int64
	DeletedTopicContextSnapshots int64
	NulledColdSnapshotRequests   int64
	PrunedBusInbox               int64
	PrunedBusOutbox              int64
	Vacuumed                     bool
}

// TotalAffected returns the sum of deleted and updated rows across agent.db tables.
func (r CompactResult) TotalAffected() int64 {
	return r.DeletedTopicContexts +
		r.DeletedTopicContextSnapshots +
		r.NulledColdSnapshotRequests +
		r.PrunedBusInbox +
		r.PrunedBusOutbox
}

// Compact deletes orphaned topic context rows for deleted topics, nulls out cold snapshot request
// payloads, prunes expired contact bus inbox and terminal outbox rows (never pending), and runs
// VACUUM when free pages exceed opts.Vacuum thresholds.
func (d *DB) Compact(ctx context.Context, opts CompactOptions) (CompactResult, error) {
	if d == nil || d.DB == nil {
		return CompactResult{}, fmt.Errorf("agent database is not open")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	coldRetention := opts.ColdSnapshotRetention
	if coldRetention == 0 {
		coldRetention = DefaultColdSnapshotRetention
	}
	inboxRetention := opts.BusInboxRetention
	if inboxRetention == 0 {
		inboxRetention = DefaultBusRetention
	}
	outboxRetention := opts.BusOutboxRetention
	if outboxRetention == 0 {
		outboxRetention = DefaultBusRetention
	}

	deletedTopics := uniqueDeletedTopics(opts.DeletedTopicIDs)

	var result CompactResult
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return CompactResult{}, fmt.Errorf("begin agent db compact: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(deletedTopics) > 0 {
		deletedCtx, deletedSnap, err := deleteDeletedTopicsTx(ctx, tx, deletedTopics)
		if err != nil {
			return CompactResult{}, err
		}
		result.DeletedTopicContexts = deletedCtx
		result.DeletedTopicContextSnapshots = deletedSnap
	}

	if coldRetention > 0 {
		cutoff := FormatTime(now.Add(-coldRetention))
		res, err := tx.ExecContext(ctx,
			`UPDATE topic_context_snapshots SET request = NULL WHERE request IS NOT NULL AND captured_at != '' AND captured_at < ?`,
			cutoff)
		if err != nil {
			return CompactResult{}, fmt.Errorf("null cold topic_context_snapshots requests: %w", err)
		}
		n, _ := res.RowsAffected()
		result.NulledColdSnapshotRequests = n
	}

	if inboxRetention > 0 {
		cutoff := FormatTimePrecise(now.Add(-inboxRetention))
		res, err := tx.ExecContext(ctx,
			`DELETE FROM contact_bus_inbox WHERE seen_at != '' AND seen_at < ?`,
			cutoff)
		if err != nil {
			return CompactResult{}, fmt.Errorf("prune contact_bus_inbox: %w", err)
		}
		n, _ := res.RowsAffected()
		result.PrunedBusInbox = n
	}

	if outboxRetention > 0 {
		cutoff := FormatTimePrecise(now.Add(-outboxRetention))
		res, err := tx.ExecContext(ctx,
			`DELETE FROM contact_bus_outbox WHERE status IN ('sent', 'failed') AND updated_at != '' AND updated_at < ?`,
			cutoff)
		if err != nil {
			return CompactResult{}, fmt.Errorf("prune contact_bus_outbox: %w", err)
		}
		n, _ := res.RowsAffected()
		result.PrunedBusOutbox = n
	}

	if err := tx.Commit(); err != nil {
		return CompactResult{}, fmt.Errorf("commit agent db compact: %w", err)
	}

	vacRes, err := sqlitedb.VacuumIfNeeded(ctx, d.DB, opts.Vacuum)
	if err != nil {
		return result, fmt.Errorf("vacuum agent db: %w", err)
	}
	result.Vacuumed = vacRes.Vacuumed
	return result, nil
}

func deleteDeletedTopicsTx(ctx context.Context, tx *sql.Tx, topics []DeletedTopic) (deletedCtx, deletedSnap int64, err error) {
	ctxKeySet := make(map[string]struct{})
	snapKeySet := make(map[string]struct{})

	for _, topic := range topics {
		var rows *sql.Rows
		if topic.Target != "" {
			canonicalKey := topic.Target + ":" + topic.TopicID
			snapKeySet[canonicalKey] = struct{}{}
			rows, err = tx.QueryContext(ctx, `
				SELECT conversation_key
				FROM topic_contexts
				WHERE topic_id != ''
				  AND topic_id = ?
				  AND (LOWER(runtime) = LOWER(?) OR conversation_key = ?)`,
				topic.TopicID, topic.Target, canonicalKey)
		} else {
			// Untargeted tombstones cannot be attributed to a named runtime safely, so only
			// remove untargeted rows (runtime = '').
			rows, err = tx.QueryContext(ctx, `
				SELECT conversation_key
				FROM topic_contexts
				WHERE topic_id != ''
				  AND topic_id = ?
				  AND runtime = ''`,
				topic.TopicID)
		}
		if err != nil {
			return 0, 0, fmt.Errorf("query orphaned topic_contexts for %q (target %q): %w", topic.TopicID, topic.Target, err)
		}
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				_ = rows.Close()
				return 0, 0, fmt.Errorf("scan orphaned topic_contexts key: %w", err)
			}
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			ctxKeySet[key] = struct{}{}
			snapKeySet[key] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return 0, 0, fmt.Errorf("iterate orphaned topic_contexts keys: %w", err)
		}
		if err := rows.Close(); err != nil {
			return 0, 0, err
		}
	}

	ctxKeys := sortedKeySlice(ctxKeySet)
	snapKeys := sortedKeySlice(snapKeySet)

	if len(ctxKeys) > 0 {
		deletedCtx, err = deleteByConversationKeysTx(ctx, tx, "topic_contexts", ctxKeys)
		if err != nil {
			return 0, 0, fmt.Errorf("delete orphaned topic_contexts: %w", err)
		}
	}
	if len(snapKeys) > 0 {
		deletedSnap, err = deleteByConversationKeysTx(ctx, tx, "topic_context_snapshots", snapKeys)
		if err != nil {
			return deletedCtx, 0, fmt.Errorf("delete orphaned topic_context_snapshots: %w", err)
		}
	}
	return deletedCtx, deletedSnap, nil
}

func deleteByConversationKeysTx(ctx context.Context, tx *sql.Tx, table string, keys []string) (int64, error) {
	var total int64
	for start := 0; start < len(keys); start += compactBatchSize {
		end := min(start+compactBatchSize, len(keys))
		chunk := keys[start:end]
		args := make([]any, len(chunk))
		for i, key := range chunk {
			args[i] = key
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(chunk)), ", ")
		res, err := tx.ExecContext(ctx,
			`DELETE FROM `+table+` WHERE conversation_key IN (`+placeholders+`)`,
			args...)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

func uniqueDeletedTopics(items []DeletedTopic) []DeletedTopic {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[DeletedTopic]struct{}, len(items))
	out := make([]DeletedTopic, 0, len(items))
	for _, raw := range items {
		item := DeletedTopic{
			Target:  strings.TrimSpace(raw.Target),
			TopicID: strings.TrimSpace(raw.TopicID),
		}
		if item.TopicID == "" {
			continue
		}
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].Target != out[k].Target {
			return out[i].Target < out[k].Target
		}
		return out[i].TopicID < out[k].TopicID
	})
	return out
}

func sortedKeySlice(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
