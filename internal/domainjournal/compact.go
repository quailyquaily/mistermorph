package domainjournal

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

const compactBatchSize = 500

// CompactOptions configures Journal.Compact.
type CompactOptions struct {
	// UntriggeredInboundBefore, when non-zero, deletes conversation/untriggered_inbound rows
	// older than this timestamp (at_ms < cutoff, never deleting MAX(seq)). Default zero (off).
	UntriggeredInboundBefore time.Time
	// Vacuum controls post-compaction SQLite VACUUM thresholds.
	Vacuum sqlitedb.VacuumOptions
}

// CompactResult reports what Journal.Compact removed and whether VACUUM ran.
type CompactResult struct {
	// FoldedTaskUpdates is the number of intermediate task_update rows deleted for terminal tasks.
	FoldedTaskUpdates int64
	// PurgedDeletedTopics is the number of earlier task/topic rows deleted for deleted topics.
	PurgedDeletedTopics int64
	// PurgedReplacedTasks is the number of earlier rows deleted for tasks removed by task_replace.
	PurgedReplacedTasks int64
	// PurgedTopicMetadata is the number of superseded topic-only metadata rows deleted for live topics.
	PurgedTopicMetadata int64
	// PrunedUntriggered is the number of conversation/untriggered_inbound rows deleted by retention.
	PrunedUntriggered int64
	// DeletedTopicIDs lists topic_ids whose latest topic state is topic_deleted, sorted.
	DeletedTopicIDs []string
	// Vacuumed reports whether VACUUM ran after the delete transaction committed.
	Vacuumed bool
}

// TotalDeleted returns the sum of all deleted journal rows.
func (r CompactResult) TotalDeleted() int64 {
	return r.FoldedTaskUpdates +
		r.PurgedDeletedTopics +
		r.PurgedReplacedTasks +
		r.PurgedTopicMetadata +
		r.PrunedUntriggered
}

type topicSeq struct {
	topicID string
	seq     int64
}

type taskLatestRow struct {
	taskID  string
	seq     int64
	payload []byte
}

type seqPayload struct {
	seq     int64
	payload []byte
}

// Compact losslessly folds intermediate snapshots of terminal tasks, purges history before
// topic_deleted and task_replace tombstones, drops superseded topic-only metadata rows, and
// optionally prunes old conversation/untriggered_inbound rows. All deletes run in one transaction
// (synchronized with journal_text via the AFTER DELETE trigger), never modifying surviving seq
// values or MAX(seq). When free pages exceed opts.Vacuum thresholds, VACUUM runs after commit.
func (j *Journal) Compact(ctx context.Context, opts CompactOptions) (CompactResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := j.handle()
	if err != nil {
		return CompactResult{}, err
	}

	var result CompactResult
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return CompactResult{}, fmt.Errorf("begin journal compact: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var maxSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM journal_events`).Scan(&maxSeq); err != nil {
		return CompactResult{}, fmt.Errorf("read journal max seq: %w", err)
	}
	if maxSeq > 0 {
		deletedTopics, err := findDeletedTopicsTx(ctx, tx)
		if err != nil {
			return CompactResult{}, err
		}
		if len(deletedTopics) > 0 {
			result.DeletedTopicIDs = make([]string, 0, len(deletedTopics))
			for topicID := range deletedTopics {
				result.DeletedTopicIDs = append(result.DeletedTopicIDs, topicID)
			}
			sort.Strings(result.DeletedTopicIDs)
			for _, topicID := range result.DeletedTopicIDs {
				deletedSeq := deletedTopics[topicID]
				res, err := tx.ExecContext(ctx,
					`DELETE FROM journal_events WHERE domain = 'task' AND topic_id = ? AND seq < ? AND seq < ?`,
					topicID, deletedSeq, maxSeq)
				if err != nil {
					return CompactResult{}, fmt.Errorf("purge deleted topic %q: %w", topicID, err)
				}
				n, _ := res.RowsAffected()
				result.PurgedDeletedTopics += n
			}
		}

		purgedReplaced, err := purgeReplacedTasksTx(ctx, tx, maxSeq)
		if err != nil {
			return CompactResult{}, err
		}
		result.PurgedReplacedTasks = purgedReplaced

		purgedTopicMeta, err := purgeSupersededTopicMetadataTx(ctx, tx, deletedTopics, maxSeq)
		if err != nil {
			return CompactResult{}, err
		}
		result.PurgedTopicMetadata = purgedTopicMeta

		folded, err := foldTerminalTaskUpdatesTx(ctx, tx, maxSeq)
		if err != nil {
			return CompactResult{}, err
		}
		result.FoldedTaskUpdates = folded

		if !opts.UntriggeredInboundBefore.IsZero() {
			res, err := tx.ExecContext(ctx,
				`DELETE FROM journal_events WHERE domain = 'conversation' AND type = 'untriggered_inbound' AND at_ms < ? AND seq < ?`,
				opts.UntriggeredInboundBefore.UTC().UnixMilli(), maxSeq)
			if err != nil {
				return CompactResult{}, fmt.Errorf("prune untriggered inbound events: %w", err)
			}
			n, _ := res.RowsAffected()
			result.PrunedUntriggered = n
		}
	}

	if err := tx.Commit(); err != nil {
		return CompactResult{}, fmt.Errorf("commit journal compact: %w", err)
	}

	vacRes, err := sqlitedb.VacuumIfNeeded(ctx, db, opts.Vacuum)
	if err != nil {
		return result, fmt.Errorf("vacuum journal: %w", err)
	}
	result.Vacuumed = vacRes.Vacuumed
	return result, nil
}

func findDeletedTopicsTx(ctx context.Context, tx *sql.Tx) (map[string]int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT topic_id, MAX(seq)
		FROM journal_events
		WHERE domain = 'task' AND type = 'topic_deleted' AND topic_id != ''
		GROUP BY topic_id`)
	if err != nil {
		return nil, fmt.Errorf("query deleted topics: %w", err)
	}
	var candidates []topicSeq
	for rows.Next() {
		var item topicSeq
		if err := rows.Scan(&item.topicID, &item.seq); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan deleted topic: %w", err)
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate deleted topics: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	deleted := make(map[string]int64, len(candidates))
	for _, cand := range candidates {
		revived, err := topicRevivedAfterSeqTx(ctx, tx, cand.topicID, cand.seq)
		if err != nil {
			return nil, err
		}
		if !revived {
			deleted[cand.topicID] = cand.seq
		}
	}
	return deleted, nil
}

func topicRevivedAfterSeqTx(ctx context.Context, tx *sql.Tx, topicID string, deletedSeq int64) (bool, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT payload
		FROM journal_events
		WHERE domain = 'task' AND topic_id = ? AND seq > ?
		ORDER BY seq DESC`, topicID, deletedSeq)
	if err != nil {
		return false, fmt.Errorf("query topic events after delete for %q: %w", topicID, err)
	}
	var payloads [][]byte
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			_ = rows.Close()
			return false, fmt.Errorf("scan topic event after delete for %q: %w", topicID, err)
		}
		payloads = append(payloads, payload)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	if err := rows.Close(); err != nil {
		return false, err
	}

	for _, compressed := range payloads {
		raw, err := decompress(compressed)
		if err != nil {
			continue
		}
		var env struct {
			Topic *struct {
				DeletedAt *string `json:"deleted_at"`
			} `json:"topic"`
		}
		if json.Unmarshal(raw, &env) != nil || env.Topic == nil {
			continue
		}
		// The latest topic-carrying event after deletedSeq determines whether the topic came back.
		return env.Topic.DeletedAt == nil || strings.TrimSpace(*env.Topic.DeletedAt) == "", nil
	}
	return false, nil
}

func purgeReplacedTasksTx(ctx context.Context, tx *sql.Tx, maxSeq int64) (int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT seq, payload
		FROM journal_events
		WHERE domain = 'task' AND type = 'task_replace'
		ORDER BY seq`)
	if err != nil {
		return 0, fmt.Errorf("query task_replace events: %w", err)
	}
	var replaces []seqPayload
	for rows.Next() {
		var item seqPayload
		if err := rows.Scan(&item.seq, &item.payload); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan task_replace event: %w", err)
		}
		replaces = append(replaces, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	maxReplaceByTask := map[string]int64{}
	for _, item := range replaces {
		raw, err := decompress(item.payload)
		if err != nil {
			continue
		}
		var env struct {
			RemovedTaskIDs []string `json:"removed_task_ids"`
		}
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		for _, id := range env.RemovedTaskIDs {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if item.seq > maxReplaceByTask[id] {
				maxReplaceByTask[id] = item.seq
			}
		}
	}

	if len(maxReplaceByTask) == 0 {
		return 0, nil
	}

	taskIDs := make([]string, 0, len(maxReplaceByTask))
	for id := range maxReplaceByTask {
		taskIDs = append(taskIDs, id)
	}
	sort.Strings(taskIDs)

	var total int64
	for _, taskID := range taskIDs {
		replaceSeq := maxReplaceByTask[taskID]
		// Keep earlier task_replace rows so incremental replay from a cursor before an earlier
		// replace still sees its RemovedTaskIDs tombstones; task_replace has no indexed text.
		res, err := tx.ExecContext(ctx,
			`DELETE FROM journal_events WHERE domain = 'task' AND task_id = ? AND type != 'task_replace' AND seq < ? AND seq < ?`,
			taskID, replaceSeq, maxSeq)
		if err != nil {
			return total, fmt.Errorf("purge replaced task %q: %w", taskID, err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

func purgeSupersededTopicMetadataTx(ctx context.Context, tx *sql.Tx, deletedTopics map[string]int64, maxSeq int64) (int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT topic_id, MAX(seq)
		FROM journal_events
		WHERE domain = 'task'
		  AND topic_id != ''
		  AND task_id = ''
		  AND type IN ('topic_upsert', 'topic_title_updated', 'topic_tags_updated', 'topic_plugins_updated', 'topic_deleted')
		GROUP BY topic_id
		HAVING COUNT(*) > 1`)
	if err != nil {
		return 0, fmt.Errorf("query topic metadata rows: %w", err)
	}
	var topics []topicSeq
	for rows.Next() {
		var item topicSeq
		if err := rows.Scan(&item.topicID, &item.seq); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan topic metadata row: %w", err)
		}
		topics = append(topics, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	var total int64
	for _, item := range topics {
		if _, isDeleted := deletedTopics[item.topicID]; isDeleted {
			continue
		}
		res, err := tx.ExecContext(ctx, `
			DELETE FROM journal_events
			WHERE domain = 'task'
			  AND topic_id = ?
			  AND task_id = ''
			  AND text = ''
			  AND type IN ('topic_upsert', 'topic_title_updated', 'topic_tags_updated', 'topic_plugins_updated', 'topic_deleted')
			  AND seq < ?
			  AND seq < ?`,
			item.topicID, item.seq, maxSeq)
		if err != nil {
			return total, fmt.Errorf("purge superseded topic metadata for %q: %w", item.topicID, err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

type taskFoldEnvelope struct {
	Trigger *json.RawMessage `json:"trigger"`
	Task    *struct {
		Status string `json:"status"`
	} `json:"task"`
	Topic *json.RawMessage `json:"topic"`
}

func foldTerminalTaskUpdatesTx(ctx context.Context, tx *sql.Tx, maxSeq int64) (int64, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT latest.task_id, latest.seq, latest.payload
		FROM journal_events latest
		JOIN (
			SELECT task_id, MAX(seq) AS max_seq
			FROM journal_events
			WHERE domain = 'task' AND task_id != ''
			GROUP BY task_id
			HAVING SUM(CASE WHEN type = 'task_update' AND text = '' THEN 1 ELSE 0 END) > 0
		) agg ON latest.seq = agg.max_seq
		WHERE EXISTS (
			SELECT 1 FROM journal_events cand
			WHERE cand.domain = 'task'
			  AND cand.task_id = latest.task_id
			  AND cand.type = 'task_update'
			  AND cand.text = ''
			  AND cand.seq < latest.seq
		)`)
	if err != nil {
		return 0, fmt.Errorf("query terminal task candidates: %w", err)
	}
	var latestRows []taskLatestRow
	for rows.Next() {
		var row taskLatestRow
		if err := rows.Scan(&row.taskID, &row.seq, &row.payload); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan terminal task candidate: %w", err)
		}
		latestRows = append(latestRows, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	var deleteSeqs []int64
	for _, latest := range latestRows {
		raw, err := decompress(latest.payload)
		if err != nil {
			continue
		}
		var latestEnv taskFoldEnvelope
		if json.Unmarshal(raw, &latestEnv) != nil || latestEnv.Task == nil {
			continue
		}
		if !isTerminalTaskStatus(latestEnv.Task.Status) {
			continue
		}
		latestHasTrigger := hasNonNullJSON(latestEnv.Trigger)

		candRows, err := tx.QueryContext(ctx, `
			SELECT seq, payload
			FROM journal_events
			WHERE domain = 'task'
			  AND task_id = ?
			  AND type = 'task_update'
			  AND text = ''
			  AND seq < ?
			  AND seq < ?`,
			latest.taskID, latest.seq, maxSeq)
		if err != nil {
			return 0, fmt.Errorf("query intermediate updates for task %q: %w", latest.taskID, err)
		}
		var cands []seqPayload
		for candRows.Next() {
			var c seqPayload
			if err := candRows.Scan(&c.seq, &c.payload); err != nil {
				_ = candRows.Close()
				return 0, fmt.Errorf("scan intermediate update for task %q: %w", latest.taskID, err)
			}
			cands = append(cands, c)
		}
		if err := candRows.Err(); err != nil {
			_ = candRows.Close()
			return 0, err
		}
		if err := candRows.Close(); err != nil {
			return 0, err
		}

		for _, cand := range cands {
			candRaw, err := decompress(cand.payload)
			if err != nil {
				continue
			}
			var candEnv taskFoldEnvelope
			if json.Unmarshal(candRaw, &candEnv) != nil {
				continue
			}
			// Keep any intermediate row that carries a topic state update or a trigger missing on latest.
			if hasNonNullJSON(candEnv.Topic) {
				continue
			}
			if !latestHasTrigger && hasNonNullJSON(candEnv.Trigger) {
				continue
			}
			deleteSeqs = append(deleteSeqs, cand.seq)
		}
	}

	return deleteSeqsTx(ctx, tx, deleteSeqs)
}

func deleteSeqsTx(ctx context.Context, tx *sql.Tx, seqs []int64) (int64, error) {
	if len(seqs) == 0 {
		return 0, nil
	}
	var total int64
	for start := 0; start < len(seqs); start += compactBatchSize {
		end := min(start+compactBatchSize, len(seqs))
		chunk := seqs[start:end]
		args := make([]any, len(chunk))
		for i, seq := range chunk {
			args[i] = seq
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(chunk)), ", ")
		res, err := tx.ExecContext(ctx, `DELETE FROM journal_events WHERE seq IN (`+placeholders+`)`, args...)
		if err != nil {
			return total, fmt.Errorf("delete compacted journal rows: %w", err)
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

func isTerminalTaskStatus(status string) bool {
	switch strings.TrimSpace(strings.ToLower(status)) {
	case "done", "failed", "canceled":
		return true
	default:
		return false
	}
}

func hasNonNullJSON(raw *json.RawMessage) bool {
	if raw == nil {
		return false
	}
	trimmed := bytes.TrimSpace(*raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}
