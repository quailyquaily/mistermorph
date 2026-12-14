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

// CompactOptions configures DB.Compact.
type CompactOptions struct {
	// Now overrides the clock used to compute retention cutoffs (defaults to time.Now).
	Now time.Time
	// DeletedTopicIDs are topic IDs whose latest journal event is topic_deleted. Matching rows in
	// topic_contexts and topic_context_snapshots are deleted.
	DeletedTopicIDs []string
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

	deletedTopics := uniqueNonEmptyStrings(opts.DeletedTopicIDs)

	var result CompactResult
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return CompactResult{}, fmt.Errorf("begin agent db compact: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(deletedTopics) > 0 {
		deletedCtx, err := deleteByTopicIDsTx(ctx, tx, "topic_contexts", deletedTopics)
		if err != nil {
			return CompactResult{}, fmt.Errorf("delete orphaned topic_contexts: %w", err)
		}
		result.DeletedTopicContexts = deletedCtx

		deletedSnap, err := deleteByTopicIDsTx(ctx, tx, "topic_context_snapshots", deletedTopics)
		if err != nil {
			return CompactResult{}, fmt.Errorf("delete orphaned topic_context_snapshots: %w", err)
		}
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

func deleteByTopicIDsTx(ctx context.Context, tx *sql.Tx, table string, topicIDs []string) (int64, error) {
	var total int64
	for start := 0; start < len(topicIDs); start += compactBatchSize {
		end := min(start+compactBatchSize, len(topicIDs))
		chunk := topicIDs[start:end]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(chunk)), ", ")
		res, err := tx.ExecContext(ctx,
			`DELETE FROM `+table+` WHERE topic_id != '' AND topic_id IN (`+placeholders+`)`,
			args...)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

func uniqueNonEmptyStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		val := strings.TrimSpace(raw)
		if val == "" {
			continue
		}
		if _, exists := seen[val]; exists {
			continue
		}
		seen[val] = struct{}{}
		out = append(out, val)
	}
	sort.Strings(out)
	return out
}
