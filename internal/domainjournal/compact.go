package domainjournal

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

const compactBatchSize = 500

const (
	compactMaxSeqSQL = `SELECT COALESCE(MAX(seq), 0) FROM journal_events`

	compactReadPayloadBySeqSQL = `SELECT payload FROM journal_events WHERE seq = ?`

	compactFindDeletedTopicsSQL = `
		SELECT target, topic_id, MAX(seq)
		FROM journal_events
		WHERE domain = 'task' AND type = 'topic_deleted' AND topic_id != '' AND seq <= ?
		GROUP BY target, topic_id`

	compactTopicEventsAfterSeqSQL = `
		SELECT seq
		FROM journal_events
		WHERE domain = 'task'
		  AND topic_id != ''
		  AND target = ?
		  AND topic_id = ?
		  AND seq > ?
		  AND seq <= ?
		ORDER BY seq DESC`

	compactTopicHasEventAfterSeqSQL = `
		SELECT 1
		FROM journal_events
		WHERE domain = 'task'
		  AND topic_id != ''
		  AND target = ?
		  AND topic_id = ?
		  AND seq > ?
		LIMIT 1`

	compactDeletedTopicSeqsSQL = `
		SELECT seq
		FROM journal_events
		WHERE domain = 'task'
		  AND topic_id != ''
		  AND target = ?
		  AND topic_id = ?
		  AND seq != ?
		  AND seq > ?
		  AND seq < ?
		ORDER BY seq
		LIMIT ?`

	compactTaskReplaceEventsSQL = `
		SELECT target, seq
		FROM journal_events
		WHERE domain = 'task' AND type = 'task_replace' AND seq <= ?
		ORDER BY seq`

	compactReplacedTaskSeqsSQL = `
		SELECT seq
		FROM journal_events
		WHERE domain = 'task'
		  AND task_id != ''
		  AND target = ?
		  AND task_id = ?
		  AND type != 'task_replace'
		  AND seq > ?
		  AND seq < ?
		ORDER BY seq
		LIMIT ?`

	compactTaskHasEventAfterSeqSQL = `
		SELECT 1
		FROM journal_events
		WHERE domain = 'task'
		  AND task_id != ''
		  AND target = ?
		  AND task_id = ?
		  AND seq > ?
		LIMIT 1`

	compactFindSupersededTopicMetaSQL = `
		SELECT target, topic_id, MAX(seq)
		FROM journal_events
		WHERE domain = 'task'
		  AND topic_id != ''
		  AND task_id = ''
		  AND type IN ('topic_upsert', 'topic_title_updated', 'topic_tags_updated', 'topic_plugins_updated', 'topic_deleted')
		  AND seq <= ?
		GROUP BY target, topic_id
		HAVING COUNT(*) > 1`

	compactSupersededTopicMetaSeqsSQL = `
		SELECT seq
		FROM journal_events
		WHERE domain = 'task'
		  AND topic_id != ''
		  AND target = ?
		  AND topic_id = ?
		  AND task_id = ''
		  AND text = ''
		  AND type IN ('topic_upsert', 'topic_title_updated', 'topic_tags_updated', 'topic_plugins_updated', 'topic_deleted')
		  AND seq > ?
		  AND seq < ?
		ORDER BY seq
		LIMIT ?`

	compactFoldTerminalTaskCandidatesSQL = `
		SELECT latest.target, latest.task_id, latest.seq
		FROM journal_events latest
		JOIN (
			SELECT target, task_id, MAX(seq) AS max_seq
			FROM journal_events
			WHERE domain = 'task' AND task_id != '' AND seq <= ?
			GROUP BY task_id, target
			HAVING COUNT(*) > 1
			   AND SUM(CASE WHEN type = 'task_update' AND text = '' THEN 1 ELSE 0 END) > 0
		) agg ON latest.seq = agg.max_seq
		WHERE EXISTS (
			SELECT 1 FROM journal_events cand
			WHERE cand.domain = 'task'
			  AND cand.task_id != ''
			  AND cand.target = latest.target
			  AND cand.task_id = latest.task_id
			  AND cand.type = 'task_update'
			  AND cand.text = ''
			  AND cand.seq < latest.seq
		)`

	compactFoldIntermediateTaskUpdatesSQL = `
		SELECT seq, payload
		FROM journal_events
		WHERE domain = 'task'
		  AND task_id != ''
		  AND target = ?
		  AND task_id = ?
		  AND type = 'task_update'
		  AND text = ''
		  AND seq < ?
		ORDER BY seq`

	compactUntriggeredInboundSeqsSQL = `
		SELECT seq
		FROM journal_events
		WHERE domain = 'conversation'
		  AND type = 'untriggered_inbound'
		  AND at_ms < ?
		  AND seq > ?
		  AND seq < ?
		ORDER BY seq
		LIMIT ?`
)

// CompactOptions configures Journal.Compact.
type CompactOptions struct {
	// UntriggeredInboundBefore, when non-zero, deletes conversation/untriggered_inbound rows
	// older than this timestamp (at_ms < cutoff, never deleting MAX(seq)). Default zero (off).
	UntriggeredInboundBefore time.Time
	// Vacuum controls post-compaction SQLite VACUUM thresholds.
	Vacuum sqlitedb.VacuumOptions
}

// DeletedTopic identifies a topic whose latest journal state is topic_deleted within a target.
type DeletedTopic struct {
	Target  string
	TopicID string
}

// CompactResult reports what Journal.Compact removed and whether VACUUM ran.
type CompactResult struct {
	// FoldedTaskUpdates is the number of intermediate task_update rows deleted for terminal tasks.
	FoldedTaskUpdates int64
	// PurgedDeletedTopics is the number of task/topic rows deleted for deleted topics.
	PurgedDeletedTopics int64
	// PurgedReplacedTasks is the number of earlier rows deleted for tasks removed by task_replace.
	PurgedReplacedTasks int64
	// PurgedTopicMetadata is the number of superseded topic-only metadata rows deleted for live topics.
	PurgedTopicMetadata int64
	// PrunedUntriggered is the number of conversation/untriggered_inbound rows deleted by retention.
	PrunedUntriggered int64
	// DeletedTopicIDs lists (target, topic_id) pairs whose latest topic state is topic_deleted, sorted.
	DeletedTopicIDs []DeletedTopic
	// Vacuumed reports whether VACUUM ran after the delete transactions committed.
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

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type compactHooks struct {
	beforeDeleteBatch func(phase string)
	afterWriteTx      func(phase string, d time.Duration)
}

type topicSeq struct {
	target  string
	topicID string
	seq     int64
}

type taskKey struct {
	target string
	taskID string
}

type taskSeq struct {
	target string
	taskID string
	seq    int64
}

type seqTarget struct {
	target string
	seq    int64
}

type guardedTaskSeq struct {
	key      taskKey
	guardSeq int64
	seq      int64
}

// Compact losslessly folds intermediate snapshots of terminal tasks, purges rows of deleted topics
// (keeping each tombstone) and history before task_replace tombstones, drops superseded topic-only
// metadata rows, and optionally prunes old conversation/untriggered_inbound rows. Candidate scans
// and payload decompression/decoding run outside any write transaction; deletes execute by seq in
// short batched write transactions (synchronized with journal_text via the AFTER DELETE trigger)
// that re-check concurrent appends before deleting, never modifying surviving seq values or
// MAX(seq). When free pages exceed opts.Vacuum thresholds, VACUUM runs after all deletes commit.
func (j *Journal) Compact(ctx context.Context, opts CompactOptions) (CompactResult, error) {
	return j.compact(ctx, opts, nil)
}

func (j *Journal) compact(ctx context.Context, opts CompactOptions, hooks *compactHooks) (CompactResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := j.handle()
	if err != nil {
		return CompactResult{}, err
	}

	var result CompactResult
	var snapshotMax int64
	if err := db.QueryRowContext(ctx, compactMaxSeqSQL).Scan(&snapshotMax); err != nil {
		return CompactResult{}, fmt.Errorf("read journal max seq: %w", err)
	}
	if snapshotMax > 0 {
		deletedTopicIDs, skipTopics, purgedDeleted, err := purgeDeletedTopics(ctx, db, snapshotMax, hooks)
		if err != nil {
			return CompactResult{}, err
		}
		result.DeletedTopicIDs = deletedTopicIDs
		result.PurgedDeletedTopics = purgedDeleted

		purgedReplaced, err := purgeReplacedTasks(ctx, db, snapshotMax, hooks)
		if err != nil {
			return CompactResult{}, err
		}
		result.PurgedReplacedTasks = purgedReplaced

		purgedTopicMeta, err := purgeSupersededTopicMetadata(ctx, db, skipTopics, snapshotMax, hooks)
		if err != nil {
			return CompactResult{}, err
		}
		result.PurgedTopicMetadata = purgedTopicMeta

		folded, err := foldTerminalTaskUpdates(ctx, db, snapshotMax, hooks)
		if err != nil {
			return CompactResult{}, err
		}
		result.FoldedTaskUpdates = folded

		if !opts.UntriggeredInboundBefore.IsZero() {
			pruned, err := pruneUntriggeredInbound(ctx, db, opts.UntriggeredInboundBefore.UTC().UnixMilli(), snapshotMax, hooks)
			if err != nil {
				return CompactResult{}, err
			}
			result.PrunedUntriggered = pruned
		}
	}

	vacRes, err := sqlitedb.VacuumIfNeeded(ctx, db, opts.Vacuum)
	if err != nil {
		return result, fmt.Errorf("vacuum journal: %w", err)
	}
	result.Vacuumed = vacRes.Vacuumed
	return result, nil
}

func runWriteTx(ctx context.Context, db *sql.DB, phase string, hooks *compactHooks, fn func(tx *sql.Tx) error) error {
	if hooks != nil && hooks.beforeDeleteBatch != nil {
		hooks.beforeDeleteBatch(phase)
	}
	start := time.Now()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin journal compact %s: %w", phase, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		if hooks != nil && hooks.afterWriteTx != nil {
			hooks.afterWriteTx(phase, time.Since(start))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		if hooks != nil && hooks.afterWriteTx != nil {
			hooks.afterWriteTx(phase, time.Since(start))
		}
		return fmt.Errorf("commit journal compact %s: %w", phase, err)
	}
	if hooks != nil && hooks.afterWriteTx != nil {
		hooks.afterWriteTx(phase, time.Since(start))
	}
	return nil
}

func readPayloadBySeq(ctx context.Context, q queryer, seq int64) ([]byte, bool, error) {
	var payload []byte
	err := q.QueryRowContext(ctx, compactReadPayloadBySeqSQL, seq).Scan(&payload)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return payload, true, nil
}

func topicHasEventAfterSeq(ctx context.Context, q queryer, target, topicID string, afterSeq int64) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, compactTopicHasEventAfterSeqSQL, target, topicID, afterSeq).Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check concurrent events for topic %q (target %q): %w", topicID, target, err)
	}
	return true, nil
}

func taskHasEventAfterSeq(ctx context.Context, q queryer, target, taskID string, afterSeq int64) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, compactTaskHasEventAfterSeqSQL, target, taskID, afterSeq).Scan(&one)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check concurrent events for task %q (target %q): %w", taskID, target, err)
	}
	return true, nil
}

func purgeDeletedTopics(ctx context.Context, db *sql.DB, snapshotMax int64, hooks *compactHooks) ([]DeletedTopic, map[DeletedTopic]struct{}, int64, error) {
	deletedCandidates, err := findDeletedTopics(ctx, db, snapshotMax)
	if err != nil {
		return nil, nil, 0, err
	}
	if len(deletedCandidates) == 0 {
		return nil, nil, 0, nil
	}

	ordered := make([]DeletedTopic, 0, len(deletedCandidates))
	for topic := range deletedCandidates {
		ordered = append(ordered, topic)
	}
	sort.Slice(ordered, func(i, k int) bool {
		if ordered[i].Target != ordered[k].Target {
			return ordered[i].Target < ordered[k].Target
		}
		return ordered[i].TopicID < ordered[k].TopicID
	})

	skipTopics := make(map[DeletedTopic]struct{}, len(ordered))
	var confirmed []DeletedTopic
	var total int64

	for _, topic := range ordered {
		if err := ctx.Err(); err != nil {
			return confirmed, skipTopics, total, err
		}
		deletedSeq := deletedCandidates[topic]
		afterSeq := int64(0)
		aborted := false
		sawRows := false

		for {
			seqs, err := querySeqBatch(ctx, db, compactDeletedTopicSeqsSQL,
				topic.Target, topic.TopicID, deletedSeq, afterSeq, snapshotMax, compactBatchSize)
			if err != nil {
				return confirmed, skipTopics, total, fmt.Errorf("query deleted topic %q (target %q): %w", topic.TopicID, topic.Target, err)
			}
			if len(seqs) == 0 {
				if !sawRows {
					hasNewer, err := topicHasEventAfterSeq(ctx, db, topic.Target, topic.TopicID, snapshotMax)
					if err != nil {
						return confirmed, skipTopics, total, err
					}
					if hasNewer {
						aborted = true
					}
				}
				break
			}
			sawRows = true
			afterSeq = seqs[len(seqs)-1]

			var deletedCount int64
			if err := runWriteTx(ctx, db, "deleted_topics", hooks, func(tx *sql.Tx) error {
				hasNewer, err := topicHasEventAfterSeq(ctx, tx, topic.Target, topic.TopicID, snapshotMax)
				if err != nil {
					return err
				}
				if hasNewer {
					aborted = true
					return nil
				}
				n, err := deleteSeqsTx(ctx, tx, seqs)
				if err != nil {
					return fmt.Errorf("purge deleted topic %q (target %q): %w", topic.TopicID, topic.Target, err)
				}
				deletedCount = n
				return nil
			}); err != nil {
				return confirmed, skipTopics, total, err
			}
			total += deletedCount
			if aborted || len(seqs) < compactBatchSize {
				break
			}
		}

		// Both confirmed deleted topics and concurrently-touched deleted-topic candidates are
		// excluded from superseded-metadata pruning in this pass.
		skipTopics[topic] = struct{}{}
		if !aborted {
			confirmed = append(confirmed, topic)
		}
	}

	return confirmed, skipTopics, total, nil
}

func findDeletedTopics(ctx context.Context, db *sql.DB, snapshotMax int64) (map[DeletedTopic]int64, error) {
	rows, err := db.QueryContext(ctx, compactFindDeletedTopicsSQL, snapshotMax)
	if err != nil {
		return nil, fmt.Errorf("query deleted topics: %w", err)
	}
	var candidates []topicSeq
	for rows.Next() {
		var item topicSeq
		if err := rows.Scan(&item.target, &item.topicID, &item.seq); err != nil {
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

	deleted := make(map[DeletedTopic]int64, len(candidates))
	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		revived, err := topicRevivedAfterSeq(ctx, db, cand.target, cand.topicID, cand.seq, snapshotMax)
		if err != nil {
			return nil, err
		}
		if !revived {
			deleted[DeletedTopic{Target: cand.target, TopicID: cand.topicID}] = cand.seq
		}
	}
	return deleted, nil
}

func topicRevivedAfterSeq(ctx context.Context, db *sql.DB, target, topicID string, deletedSeq, snapshotMax int64) (bool, error) {
	rows, err := db.QueryContext(ctx, compactTopicEventsAfterSeqSQL, target, topicID, deletedSeq, snapshotMax)
	if err != nil {
		return false, fmt.Errorf("query topic events after delete for %q (target %q): %w", topicID, target, err)
	}
	var seqs []int64
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			_ = rows.Close()
			return false, fmt.Errorf("scan topic event after delete for %q (target %q): %w", topicID, target, err)
		}
		seqs = append(seqs, seq)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	if err := rows.Close(); err != nil {
		return false, err
	}

	for _, seq := range seqs {
		compressed, found, err := readPayloadBySeq(ctx, db, seq)
		if err != nil {
			return false, fmt.Errorf("read topic event %d after delete for %q (target %q): %w", seq, topicID, target, err)
		}
		if !found {
			continue
		}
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

func purgeReplacedTasks(ctx context.Context, db *sql.DB, snapshotMax int64, hooks *compactHooks) (int64, error) {
	rows, err := db.QueryContext(ctx, compactTaskReplaceEventsSQL, snapshotMax)
	if err != nil {
		return 0, fmt.Errorf("query task_replace events: %w", err)
	}
	var replaces []seqTarget
	for rows.Next() {
		var item seqTarget
		if err := rows.Scan(&item.target, &item.seq); err != nil {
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

	maxReplaceByTask := map[taskKey]int64{}
	for _, item := range replaces {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		compressed, found, err := readPayloadBySeq(ctx, db, item.seq)
		if err != nil {
			return 0, fmt.Errorf("read task_replace event %d: %w", item.seq, err)
		}
		if !found {
			continue
		}
		raw, err := decompress(compressed)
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
			key := taskKey{target: item.target, taskID: id}
			if item.seq > maxReplaceByTask[key] {
				maxReplaceByTask[key] = item.seq
			}
		}
	}

	if len(maxReplaceByTask) == 0 {
		return 0, nil
	}

	keys := make([]taskKey, 0, len(maxReplaceByTask))
	for key := range maxReplaceByTask {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, k int) bool {
		if keys[i].target != keys[k].target {
			return keys[i].target < keys[k].target
		}
		return keys[i].taskID < keys[k].taskID
	})

	var total int64
	pending := make([]guardedTaskSeq, 0, compactBatchSize)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		limitSeq := min(maxReplaceByTask[key], snapshotMax)
		afterSeq := int64(0)
		for {
			// Keep earlier task_replace rows so incremental replay from a cursor before an earlier
			// replace still sees its RemovedTaskIDs tombstones; task_replace has no indexed text.
			seqs, err := querySeqBatch(ctx, db, compactReplacedTaskSeqsSQL,
				key.target, key.taskID, afterSeq, limitSeq, compactBatchSize)
			if err != nil {
				return total, fmt.Errorf("query replaced task %q (target %q): %w", key.taskID, key.target, err)
			}
			if len(seqs) == 0 {
				break
			}
			afterSeq = seqs[len(seqs)-1]
			for _, seq := range seqs {
				pending = append(pending, guardedTaskSeq{
					key:      key,
					guardSeq: snapshotMax,
					seq:      seq,
				})
				if len(pending) >= compactBatchSize {
					n, err := flushGuardedTaskDeletes(ctx, db, "replaced_tasks", hooks, pending[:compactBatchSize])
					if err != nil {
						return total, err
					}
					total += n
					pending = append(pending[:0], pending[compactBatchSize:]...)
				}
			}
			if len(seqs) < compactBatchSize {
				break
			}
		}
	}
	for len(pending) > 0 {
		end := min(len(pending), compactBatchSize)
		n, err := flushGuardedTaskDeletes(ctx, db, "replaced_tasks", hooks, pending[:end])
		if err != nil {
			return total, err
		}
		total += n
		pending = pending[end:]
	}
	return total, nil
}

func purgeSupersededTopicMetadata(ctx context.Context, db *sql.DB, skipTopics map[DeletedTopic]struct{}, snapshotMax int64, hooks *compactHooks) (int64, error) {
	rows, err := db.QueryContext(ctx, compactFindSupersededTopicMetaSQL, snapshotMax)
	if err != nil {
		return 0, fmt.Errorf("query topic metadata rows: %w", err)
	}
	var topics []topicSeq
	for rows.Next() {
		var item topicSeq
		if err := rows.Scan(&item.target, &item.topicID, &item.seq); err != nil {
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
	pending := make([]int64, 0, compactBatchSize)
	flush := func(chunk []int64) error {
		var deleted int64
		if err := runWriteTx(ctx, db, "superseded_topic_meta", hooks, func(tx *sql.Tx) error {
			n, err := deleteSeqsTx(ctx, tx, chunk)
			if err != nil {
				return fmt.Errorf("purge superseded topic metadata: %w", err)
			}
			deleted = n
			return nil
		}); err != nil {
			return err
		}
		total += deleted
		return nil
	}

	for _, item := range topics {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if _, skip := skipTopics[DeletedTopic{Target: item.target, TopicID: item.topicID}]; skip {
			continue
		}
		limitSeq := min(item.seq, snapshotMax)
		afterSeq := int64(0)
		for {
			seqs, err := querySeqBatch(ctx, db, compactSupersededTopicMetaSeqsSQL,
				item.target, item.topicID, afterSeq, limitSeq, compactBatchSize)
			if err != nil {
				return total, fmt.Errorf("query superseded topic metadata for %q (target %q): %w", item.topicID, item.target, err)
			}
			if len(seqs) == 0 {
				break
			}
			afterSeq = seqs[len(seqs)-1]
			pending = append(pending, seqs...)
			for len(pending) >= compactBatchSize {
				if err := flush(pending[:compactBatchSize]); err != nil {
					return total, err
				}
				pending = append(pending[:0], pending[compactBatchSize:]...)
			}
			if len(seqs) < compactBatchSize {
				break
			}
		}
	}
	for len(pending) > 0 {
		end := min(len(pending), compactBatchSize)
		if err := flush(pending[:end]); err != nil {
			return total, err
		}
		pending = pending[end:]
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

func foldTerminalTaskUpdates(ctx context.Context, db *sql.DB, snapshotMax int64, hooks *compactHooks) (int64, error) {
	rows, err := db.QueryContext(ctx, compactFoldTerminalTaskCandidatesSQL, snapshotMax)
	if err != nil {
		return 0, fmt.Errorf("query terminal task candidates: %w", err)
	}
	var candidates []taskSeq
	for rows.Next() {
		var item taskSeq
		if err := rows.Scan(&item.target, &item.taskID, &item.seq); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan terminal task candidate: %w", err)
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	var total int64
	pending := make([]guardedTaskSeq, 0, compactBatchSize)
	for _, latest := range candidates {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		compressed, found, err := readPayloadBySeq(ctx, db, latest.seq)
		if err != nil {
			return total, fmt.Errorf("read latest payload for task %q (target %q): %w", latest.taskID, latest.target, err)
		}
		if !found {
			continue
		}
		raw, err := decompress(compressed)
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

		seqs, err := collectFoldableIntermediateSeqs(ctx, db, latest, latestHasTrigger, snapshotMax)
		if err != nil {
			return total, err
		}
		key := taskKey{target: latest.target, taskID: latest.taskID}
		for _, seq := range seqs {
			pending = append(pending, guardedTaskSeq{
				key:      key,
				guardSeq: latest.seq,
				seq:      seq,
			})
			if len(pending) >= compactBatchSize {
				n, err := flushGuardedTaskDeletes(ctx, db, "fold_task_updates", hooks, pending[:compactBatchSize])
				if err != nil {
					return total, err
				}
				total += n
				pending = append(pending[:0], pending[compactBatchSize:]...)
			}
		}
	}
	for len(pending) > 0 {
		end := min(len(pending), compactBatchSize)
		n, err := flushGuardedTaskDeletes(ctx, db, "fold_task_updates", hooks, pending[:end])
		if err != nil {
			return total, err
		}
		total += n
		pending = pending[end:]
	}
	return total, nil
}

func collectFoldableIntermediateSeqs(ctx context.Context, db *sql.DB, latest taskSeq, latestHasTrigger bool, snapshotMax int64) ([]int64, error) {
	rows, err := db.QueryContext(ctx, compactFoldIntermediateTaskUpdatesSQL,
		latest.target, latest.taskID, min(latest.seq, snapshotMax))
	if err != nil {
		return nil, fmt.Errorf("query intermediate updates for task %q (target %q): %w", latest.taskID, latest.target, err)
	}
	defer func() { _ = rows.Close() }()

	var seqs []int64
	for rows.Next() {
		var (
			seq     int64
			payload []byte
		)
		if err := rows.Scan(&seq, &payload); err != nil {
			return nil, fmt.Errorf("scan intermediate update for task %q (target %q): %w", latest.taskID, latest.target, err)
		}
		candRaw, err := decompress(payload)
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
		seqs = append(seqs, seq)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return seqs, nil
}

func pruneUntriggeredInbound(ctx context.Context, db *sql.DB, cutoffMS, snapshotMax int64, hooks *compactHooks) (int64, error) {
	var total int64
	afterSeq := int64(0)
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		seqs, err := querySeqBatch(ctx, db, compactUntriggeredInboundSeqsSQL,
			cutoffMS, afterSeq, snapshotMax, compactBatchSize)
		if err != nil {
			return total, fmt.Errorf("query untriggered inbound events: %w", err)
		}
		if len(seqs) == 0 {
			break
		}
		afterSeq = seqs[len(seqs)-1]
		var deleted int64
		if err := runWriteTx(ctx, db, "untriggered_inbound", hooks, func(tx *sql.Tx) error {
			n, err := deleteSeqsTx(ctx, tx, seqs)
			if err != nil {
				return fmt.Errorf("prune untriggered inbound events: %w", err)
			}
			deleted = n
			return nil
		}); err != nil {
			return total, err
		}
		total += deleted
		if len(seqs) < compactBatchSize {
			break
		}
	}
	return total, nil
}

func querySeqBatch(ctx context.Context, q queryer, query string, args ...any) ([]int64, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var seqs []int64
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			return nil, err
		}
		seqs = append(seqs, seq)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return seqs, nil
}

func flushGuardedTaskDeletes(ctx context.Context, db *sql.DB, phase string, hooks *compactHooks, batch []guardedTaskSeq) (int64, error) {
	if len(batch) == 0 {
		return 0, nil
	}
	var deleted int64
	if err := runWriteTx(ctx, db, phase, hooks, func(tx *sql.Tx) error {
		hasNewerByKey := make(map[taskKey]bool)
		deleteSeqs := make([]int64, 0, len(batch))
		for _, item := range batch {
			hasNewer, checked := hasNewerByKey[item.key]
			if !checked {
				var err error
				hasNewer, err = taskHasEventAfterSeq(ctx, tx, item.key.target, item.key.taskID, item.guardSeq)
				if err != nil {
					return err
				}
				hasNewerByKey[item.key] = hasNewer
			}
			if !hasNewer {
				deleteSeqs = append(deleteSeqs, item.seq)
			}
		}
		if len(deleteSeqs) == 0 {
			return nil
		}
		n, err := deleteSeqsTx(ctx, tx, deleteSeqs)
		if err != nil {
			return err
		}
		deleted = n
		return nil
	}); err != nil {
		return 0, err
	}
	return deleted, nil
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
