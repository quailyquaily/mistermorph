// Package skillextract evaluates post-turn skill extraction gates, condenses and redacts topic
// conversations, runs the two-step LLM extraction pipeline, validates SKILL.md frontmatter and
// static safety, and persists suggestion cards and cooldown/backoff state in agent.db.
package skillextract

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

const (
	ActionCreate = "create"
	ActionUpdate = "update"

	StatusPending   = "pending"
	StatusAccepted  = "accepted"
	StatusDismissed = "dismissed"

	UsageScene = "console.skill_extract"
)

var (
	ErrSuggestionNotFound = errors.New("skill suggestion not found")
	ErrSuggestionResolved = errors.New("skill suggestion is already resolved")
)

// BackoffDaysSequence defines the quiet global cooldown in days for 1..5+ consecutive dismissals
// without an acceptance.
var BackoffDaysSequence = []int{1, 3, 7, 14, 30}

// BackoffDuration returns the global quiet cooldown duration for consecutiveDismissals >= 1.
func BackoffDuration(consecutiveDismissals int) time.Duration {
	if consecutiveDismissals <= 0 {
		return 0
	}
	idx := consecutiveDismissals - 1
	if idx >= len(BackoffDaysSequence) {
		idx = len(BackoffDaysSequence) - 1
	}
	return time.Duration(BackoffDaysSequence[idx]) * 24 * time.Hour
}

// Suggestion is a persisted post-turn skill suggestion card.
type Suggestion struct {
	ID          string `json:"id"`
	TopicID     string `json:"topic_id"`
	AfterTaskID string `json:"after_task_id"`
	SkillID     string `json:"skill_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	Action      string `json:"action"` // "create" | "update"
	Status      string `json:"status"` // "pending" | "accepted" | "dismissed"
	CreatedAt   string `json:"created_at"`
}

// TopicState tracks per-topic extraction state in agent.db across /clear epochs.
type TopicState struct {
	TopicID               string
	ClearEpoch            string
	LastAnalyzedToolCalls int
	Muted                 bool
}

// GlobalState tracks consecutive dismissals and global quiet backoff across all topics.
type GlobalState struct {
	ConsecutiveDismissals int
	BackoffUntil          time.Time
}

// GateInput holds the inputs needed to evaluate the 5 post-turn eligibility gates before any LLM call.
type GateInput struct {
	SkillsEnabled      bool
	AutoExtractEnabled bool
	MinToolCalls       int

	TopicID       string
	TopicDeleted  bool
	Incognito     bool
	Task          daemonruntime.TaskInfo
	Trigger       daemonruntime.TaskTrigger
	IsCommandTask bool

	ClearEpoch         string
	CompletedToolCalls int
	Now                time.Time
}

// GateResult reports whether extraction is eligible and, if not, which gate rejected it.
type GateResult struct {
	Eligible     bool
	RejectedGate int    // 1..5 when !Eligible
	Reason       string // machine-readable short reason
}

// Store persists skill suggestions, per-topic cooldown/mute markers, and global dismissal backoff
// inside agent.db.
type Store struct {
	lazy     *agentdb.Lazy
	db       *agentdb.DB
	now      func() time.Time
	redactor *guard.Redactor
}

// NewStore wraps a lazy agent.db handle.
func NewStore(lazy *agentdb.Lazy) *Store {
	return &Store{
		lazy:     lazy,
		now:      time.Now,
		redactor: guard.NewRedactor(guard.RedactionConfig{Enabled: true}),
	}
}

// NewStoreWithDB wraps an already-open *agentdb.DB handle.
func NewStoreWithDB(db *agentdb.DB) *Store {
	return &Store{
		db:       db,
		now:      time.Now,
		redactor: guard.NewRedactor(guard.RedactionConfig{Enabled: true}),
	}
}

// WithRedactor overrides the store's pre-persistence secret redactor.
func (s *Store) WithRedactor(redactor *guard.Redactor) *Store {
	if s != nil && redactor != nil {
		s.redactor = redactor
	}
	return s
}

func (s *Store) effectiveRedactor() *guard.Redactor {
	if s != nil && s.redactor != nil {
		return s.redactor
	}
	return guard.NewRedactor(guard.RedactionConfig{Enabled: true})
}

// WithClock overrides the store's clock (used in tests).
func (s *Store) WithClock(now func() time.Time) *Store {
	if s != nil && now != nil {
		s.now = now
	}
	return s
}

func (s *Store) currentNow(override time.Time) time.Time {
	if !override.IsZero() {
		return override.UTC()
	}
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) handle(ctx context.Context) (*agentdb.DB, error) {
	if s == nil {
		return nil, errors.New("skill extract store is nil")
	}
	if s.db != nil {
		return s.db, nil
	}
	if s.lazy == nil {
		return nil, errors.New("agent database is not configured")
	}
	return s.lazy.Get(ctx)
}

// EvaluateGates checks all 5 post-turn eligibility gates in strict order without making any LLM call.
func (s *Store) EvaluateGates(ctx context.Context, in GateInput) (GateResult, error) {
	// Gate 1: skills.enabled && skills.auto_extract.enabled
	if !in.SkillsEnabled || !in.AutoExtractEnabled {
		return GateResult{Eligible: false, RejectedGate: 1, Reason: "disabled"}, nil
	}

	// Gate 2: interactive user topic only — skip incognito, quiet/cron/heartbeat/awareness, failed/canceled
	if reason := checkInteractiveTopicAndTask(in); reason != "" {
		return GateResult{Eligible: false, RejectedGate: 2, Reason: reason}, nil
	}

	// Gate 3: cumulative completed tool calls across topic active history since latest /clear >= min_tool_calls
	minCalls := ClampMinToolCalls(in.MinToolCalls)
	if in.CompletedToolCalls < minCalls {
		return GateResult{Eligible: false, RejectedGate: 3, Reason: "below_min_tool_calls"}, nil
	}

	db, err := s.handle(ctx)
	if err != nil {
		return GateResult{}, err
	}
	now := s.currentNow(in.Now)
	topicID := strings.TrimSpace(in.TopicID)
	epoch := strings.TrimSpace(in.ClearEpoch)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return GateResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	topicState, err := readOrSyncTopicStateTx(ctx, tx, topicID, epoch, now)
	if err != nil {
		return GateResult{}, err
	}

	// Gate 4: doubling cooldown: if last > 0 require total - last >= max(min_tool_calls, last)
	if topicState.LastAnalyzedToolCalls > 0 {
		requiredDelta := max(minCalls, topicState.LastAnalyzedToolCalls)
		if in.CompletedToolCalls-topicState.LastAnalyzedToolCalls < requiredDelta {
			if err := tx.Commit(); err != nil {
				return GateResult{}, err
			}
			return GateResult{Eligible: false, RejectedGate: 4, Reason: "doubling_cooldown"}, nil
		}
	}

	// Gate 5: dismissal: per-topic mute until /clear + global consecutive-dismissal backoff
	if topicState.Muted {
		if err := tx.Commit(); err != nil {
			return GateResult{}, err
		}
		return GateResult{Eligible: false, RejectedGate: 5, Reason: "topic_muted"}, nil
	}
	globalState, err := readGlobalStateTx(ctx, tx)
	if err != nil {
		return GateResult{}, err
	}
	if !globalState.BackoffUntil.IsZero() && now.Before(globalState.BackoffUntil) {
		if err := tx.Commit(); err != nil {
			return GateResult{}, err
		}
		return GateResult{Eligible: false, RejectedGate: 5, Reason: "global_backoff"}, nil
	}

	if err := tx.Commit(); err != nil {
		return GateResult{}, err
	}
	return GateResult{Eligible: true}, nil
}

// ClampMinToolCalls normalizes min_tool_calls (0/unset -> default 5; explicit values clamped [2, 100]).
func ClampMinToolCalls(n int) int {
	if n == 0 {
		return configdefaults.DefaultSkillsAutoExtractMinToolCalls
	}
	return configdefaults.ClampSkillsAutoExtractMinToolCalls(n)
}

func checkInteractiveTopicAndTask(in GateInput) string {
	if in.Task.Status != daemonruntime.TaskDone {
		return "task_not_done"
	}
	if strings.TrimSpace(in.Task.SteerTargetTaskID) != "" {
		return "steer_task"
	}
	if in.IsCommandTask {
		return "command_task"
	}
	if in.TopicDeleted {
		return "topic_deleted"
	}
	if in.Incognito {
		return "incognito_topic"
	}
	if daemonruntime.IsQuietTask(in.Task) {
		return "quiet_task"
	}
	topicID := strings.TrimSpace(in.TopicID)
	if topicID == "" {
		return "empty_topic"
	}
	lowerTopic := strings.ToLower(topicID)
	if topicID == daemonruntime.ConsoleAwarenessTopicID || lowerTopic == "_awareness" {
		return "awareness_topic"
	}
	if daemonruntime.IsCronTopicID(topicID) || strings.HasPrefix(lowerTopic, "cron:") || strings.HasPrefix(lowerTopic, "_cron_") {
		return "cron_topic"
	}
	if daemonruntime.IsAgentLinkTopicID(topicID) || strings.HasPrefix(lowerTopic, "agentlink:") {
		return "agentlink_topic"
	}
	if daemonruntime.IsCronRunTrigger(in.Trigger) {
		return "cron_trigger"
	}
	switch strings.ToLower(strings.TrimSpace(in.Trigger.Source)) {
	case "cron", "heartbeat", "awareness", "agent_link", "agentlink":
		return "background_trigger"
	}
	return ""
}

// StampAnalyzed updates last_analyzed_tool_calls for topicID in clearEpoch.
func (s *Store) StampAnalyzed(ctx context.Context, topicID, clearEpoch string, totalToolCalls int) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return errors.New("topic_id is required")
	}
	if totalToolCalls < 0 {
		totalToolCalls = 0
	}
	db, err := s.handle(ctx)
	if err != nil {
		return err
	}
	now := s.currentNow(time.Time{})
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	state, err := readOrSyncTopicStateTx(ctx, tx, topicID, strings.TrimSpace(clearEpoch), now)
	if err != nil {
		return err
	}
	state.LastAnalyzedToolCalls = totalToolCalls
	if err := upsertTopicStateTx(ctx, tx, state, now); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearTopic resets per-topic mute and last_analyzed_tool_calls when /clear runs on a topic.
func (s *Store) ClearTopic(ctx context.Context, topicID, clearEpoch string) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil
	}
	db, err := s.handle(ctx)
	if err != nil {
		return err
	}
	now := s.currentNow(time.Time{})
	_, err = db.ExecContext(ctx, `
		INSERT INTO skill_extract_topics (topic_id, clear_epoch, last_analyzed_tool_calls, muted, updated_at)
		VALUES (?, ?, 0, 0, ?)
		ON CONFLICT(topic_id) DO UPDATE SET
			clear_epoch = excluded.clear_epoch,
			last_analyzed_tool_calls = 0,
			muted = 0,
			updated_at = excluded.updated_at
	`, topicID, strings.TrimSpace(clearEpoch), agentdb.FormatTime(now))
	return err
}

// CreateSuggestion inserts a new pending skill suggestion and stamps last_analyzed_tool_calls in one transaction.
func (s *Store) CreateSuggestion(ctx context.Context, sug Suggestion, clearEpoch string, analyzedToolCalls int) (Suggestion, error) {
	sug.TopicID = strings.TrimSpace(sug.TopicID)
	sug.AfterTaskID = strings.TrimSpace(sug.AfterTaskID)
	sug.SkillID = strings.TrimSpace(sug.SkillID)
	sug.Name = strings.TrimSpace(sug.Name)
	sug.Description = strings.TrimSpace(sug.Description)
	if sug.TopicID == "" {
		return Suggestion{}, errors.New("topic_id is required")
	}
	if sug.SkillID == "" {
		return Suggestion{}, errors.New("skill_id is required")
	}
	if sug.Action != ActionCreate && sug.Action != ActionUpdate {
		return Suggestion{}, fmt.Errorf("invalid suggestion action %q", sug.Action)
	}
	if strings.TrimSpace(sug.ID) == "" {
		sug.ID = newSuggestionID()
	}
	sug.Status = StatusPending
	now := s.currentNow(time.Time{})
	if strings.TrimSpace(sug.CreatedAt) == "" {
		sug.CreatedAt = agentdb.FormatTime(now)
	}
	red := s.effectiveRedactor()
	sug.Name = strings.TrimSpace(redactWithJSONSensitiveKV(red, sug.Name))
	sug.Description = strings.TrimSpace(redactWithJSONSensitiveKV(red, sug.Description))
	sug.Content = redactWithJSONSensitiveKV(red, sug.Content)
	if sug.Name == "" {
		sug.Name = sug.SkillID
	}

	db, err := s.handle(ctx)
	if err != nil {
		return Suggestion{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Suggestion{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO skill_suggestions (
			id, topic_id, after_task_id, skill_id, name, description, content, action, status, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sug.ID, sug.TopicID, sug.AfterTaskID, sug.SkillID, sug.Name, sug.Description, sug.Content, sug.Action, sug.Status, sug.CreatedAt); err != nil {
		return Suggestion{}, err
	}

	if analyzedToolCalls > 0 {
		state, err := readOrSyncTopicStateTx(ctx, tx, sug.TopicID, strings.TrimSpace(clearEpoch), now)
		if err != nil {
			return Suggestion{}, err
		}
		state.LastAnalyzedToolCalls = analyzedToolCalls
		if err := upsertTopicStateTx(ctx, tx, state, now); err != nil {
			return Suggestion{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Suggestion{}, err
	}
	return sug, nil
}

// GetSuggestion returns one suggestion by ID.
func (s *Store) GetSuggestion(ctx context.Context, id string) (Suggestion, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Suggestion{}, ErrSuggestionNotFound
	}
	db, err := s.handle(ctx)
	if err != nil {
		return Suggestion{}, err
	}
	return readSuggestionRow(db.QueryRowContext(ctx, `
		SELECT id, topic_id, after_task_id, skill_id, name, description, content, action, status, created_at
		FROM skill_suggestions
		WHERE id = ?
	`, id))
}

// ListTopicSuggestions returns suggestions for topicID ordered by created_at ASC, rowid ASC.
// When statusFilter is non-empty, only suggestions with that status are returned.
func (s *Store) ListTopicSuggestions(ctx context.Context, topicID, statusFilter string) ([]Suggestion, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return []Suggestion{}, nil
	}
	db, err := s.handle(ctx)
	if err != nil {
		return nil, err
	}
	statusFilter = strings.TrimSpace(statusFilter)
	var (
		rows *sql.Rows
	)
	if statusFilter != "" {
		rows, err = db.QueryContext(ctx, `
			SELECT id, topic_id, after_task_id, skill_id, name, description, content, action, status, created_at
			FROM skill_suggestions
			WHERE topic_id = ? AND status = ?
			ORDER BY created_at ASC, rowid ASC
		`, topicID, statusFilter)
	} else {
		rows, err = db.QueryContext(ctx, `
			SELECT id, topic_id, after_task_id, skill_id, name, description, content, action, status, created_at
			FROM skill_suggestions
			WHERE topic_id = ?
			ORDER BY created_at ASC, rowid ASC
		`, topicID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Suggestion{}
	for rows.Next() {
		var sug Suggestion
		if err := rows.Scan(
			&sug.ID, &sug.TopicID, &sug.AfterTaskID, &sug.SkillID,
			&sug.Name, &sug.Description, &sug.Content, &sug.Action,
			&sug.Status, &sug.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, sug)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// MarkAccepted transitions a pending suggestion to accepted (recording any edited skill_id, name,
// description, content) and resets global consecutive_dismissals to 0 in one transaction.
// Calling MarkAccepted on an already-resolved suggestion returns ErrSuggestionResolved.
func (s *Store) MarkAccepted(ctx context.Context, id, skillID, name, description, content string) (Suggestion, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Suggestion{}, ErrSuggestionNotFound
	}
	db, err := s.handle(ctx)
	if err != nil {
		return Suggestion{}, err
	}
	now := s.currentNow(time.Time{})
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Suggestion{}, err
	}
	defer func() { _ = tx.Rollback() }()

	sug, err := readSuggestionRow(tx.QueryRowContext(ctx, `
		SELECT id, topic_id, after_task_id, skill_id, name, description, content, action, status, created_at
		FROM skill_suggestions
		WHERE id = ?
	`, id))
	if err != nil {
		return Suggestion{}, err
	}
	if sug.Status != StatusPending {
		return sug, ErrSuggestionResolved
	}

	red := s.effectiveRedactor()
	if strings.TrimSpace(skillID) != "" {
		sug.SkillID = strings.TrimSpace(skillID)
	}
	if strings.TrimSpace(name) != "" {
		sug.Name = strings.TrimSpace(redactWithJSONSensitiveKV(red, name))
	}
	if strings.TrimSpace(description) != "" {
		sug.Description = strings.TrimSpace(redactWithJSONSensitiveKV(red, description))
	}
	if content != "" {
		sug.Content = redactWithJSONSensitiveKV(red, content)
	}
	sug.Status = StatusAccepted

	res, err := tx.ExecContext(ctx, `
		UPDATE skill_suggestions
		SET skill_id = ?, name = ?, description = ?, content = ?, status = ?
		WHERE id = ? AND status = ?
	`, sug.SkillID, sug.Name, sug.Description, sug.Content, StatusAccepted, sug.ID, StatusPending)
	if err != nil {
		return Suggestion{}, err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sug, ErrSuggestionResolved
	}

	if err := writeGlobalStateTx(ctx, tx, GlobalState{ConsecutiveDismissals: 0}, now); err != nil {
		return Suggestion{}, err
	}

	if err := tx.Commit(); err != nil {
		return Suggestion{}, err
	}
	return sug, nil
}

// Dismiss transitions a pending suggestion to dismissed, mutes its topic until /clear, and
// increments consecutive global dismissals with [1,3,7,14,30]-day backoff in one transaction.
// Calling Dismiss on an already-resolved suggestion returns ErrSuggestionResolved without
// incrementing backoff.
func (s *Store) Dismiss(ctx context.Context, id, currentClearEpoch string) (Suggestion, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Suggestion{}, ErrSuggestionNotFound
	}
	db, err := s.handle(ctx)
	if err != nil {
		return Suggestion{}, err
	}
	now := s.currentNow(time.Time{})
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Suggestion{}, err
	}
	defer func() { _ = tx.Rollback() }()

	sug, err := readSuggestionRow(tx.QueryRowContext(ctx, `
		SELECT id, topic_id, after_task_id, skill_id, name, description, content, action, status, created_at
		FROM skill_suggestions
		WHERE id = ?
	`, id))
	if err != nil {
		return Suggestion{}, err
	}
	if sug.Status != StatusPending {
		return sug, ErrSuggestionResolved
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE skill_suggestions
		SET status = ?
		WHERE id = ? AND status = ?
	`, StatusDismissed, sug.ID, StatusPending)
	if err != nil {
		return Suggestion{}, err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return sug, ErrSuggestionResolved
	}
	sug.Status = StatusDismissed

	// Mute topic until /clear. If caller passed "", preserve existing clear_epoch on the row.
	topicState, err := readTopicStateRawTx(ctx, tx, sug.TopicID)
	if err != nil {
		return Suggestion{}, err
	}
	epoch := strings.TrimSpace(currentClearEpoch)
	if epoch != "" && topicState.ClearEpoch != epoch {
		topicState.ClearEpoch = epoch
		topicState.LastAnalyzedToolCalls = 0
	} else if topicState.TopicID == "" {
		topicState.ClearEpoch = epoch
	}
	topicState.TopicID = sug.TopicID
	topicState.Muted = true
	if err := upsertTopicStateTx(ctx, tx, topicState, now); err != nil {
		return Suggestion{}, err
	}

	globalState, err := readGlobalStateTx(ctx, tx)
	if err != nil {
		return Suggestion{}, err
	}
	globalState.ConsecutiveDismissals++
	globalState.BackoffUntil = now.Add(BackoffDuration(globalState.ConsecutiveDismissals))
	if err := writeGlobalStateTx(ctx, tx, globalState, now); err != nil {
		return Suggestion{}, err
	}

	if err := tx.Commit(); err != nil {
		return Suggestion{}, err
	}
	return sug, nil
}

// GlobalState returns the current global consecutive-dismissal count and backoff timestamp.
func (s *Store) GlobalState(ctx context.Context) (GlobalState, error) {
	db, err := s.handle(ctx)
	if err != nil {
		return GlobalState{}, err
	}
	return readGlobalStateQuery(ctx, db.DB)
}

// TopicState returns the stored per-topic extraction state.
func (s *Store) TopicState(ctx context.Context, topicID string) (TopicState, error) {
	db, err := s.handle(ctx)
	if err != nil {
		return TopicState{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return TopicState{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return readTopicStateRawTx(ctx, tx, strings.TrimSpace(topicID))
}

func readSuggestionRow(row *sql.Row) (Suggestion, error) {
	var sug Suggestion
	err := row.Scan(
		&sug.ID, &sug.TopicID, &sug.AfterTaskID, &sug.SkillID,
		&sug.Name, &sug.Description, &sug.Content, &sug.Action,
		&sug.Status, &sug.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Suggestion{}, ErrSuggestionNotFound
	}
	if err != nil {
		return Suggestion{}, err
	}
	return sug, nil
}

func readTopicStateRawTx(ctx context.Context, tx *sql.Tx, topicID string) (TopicState, error) {
	var (
		state TopicState
		muted int
	)
	err := tx.QueryRowContext(ctx, `
		SELECT topic_id, clear_epoch, last_analyzed_tool_calls, muted
		FROM skill_extract_topics
		WHERE topic_id = ?
	`, topicID).Scan(&state.TopicID, &state.ClearEpoch, &state.LastAnalyzedToolCalls, &muted)
	if errors.Is(err, sql.ErrNoRows) {
		return TopicState{}, nil
	}
	if err != nil {
		return TopicState{}, err
	}
	state.Muted = muted != 0
	return state, nil
}

func readOrSyncTopicStateTx(ctx context.Context, tx *sql.Tx, topicID, clearEpoch string, now time.Time) (TopicState, error) {
	state, err := readTopicStateRawTx(ctx, tx, topicID)
	if err != nil {
		return TopicState{}, err
	}
	if state.TopicID == "" {
		return TopicState{TopicID: topicID, ClearEpoch: clearEpoch}, nil
	}
	if state.ClearEpoch != clearEpoch {
		state = TopicState{
			TopicID:               topicID,
			ClearEpoch:            clearEpoch,
			LastAnalyzedToolCalls: 0,
			Muted:                 false,
		}
		if err := upsertTopicStateTx(ctx, tx, state, now); err != nil {
			return TopicState{}, err
		}
	}
	return state, nil
}

func upsertTopicStateTx(ctx context.Context, tx *sql.Tx, state TopicState, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO skill_extract_topics (topic_id, clear_epoch, last_analyzed_tool_calls, muted, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(topic_id) DO UPDATE SET
			clear_epoch = excluded.clear_epoch,
			last_analyzed_tool_calls = excluded.last_analyzed_tool_calls,
			muted = excluded.muted,
			updated_at = excluded.updated_at
	`, state.TopicID, state.ClearEpoch, state.LastAnalyzedToolCalls, agentdb.Bool(state.Muted), agentdb.FormatTime(now))
	return err
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readGlobalStateTx(ctx context.Context, tx *sql.Tx) (GlobalState, error) {
	return readGlobalStateQuery(ctx, tx)
}

func readGlobalStateQuery(ctx context.Context, q rowQuerier) (GlobalState, error) {
	var (
		count      int
		backoffRaw string
	)
	err := q.QueryRowContext(ctx, `
		SELECT consecutive_dismissals, backoff_until
		FROM skill_extract_state
		WHERE id = 1
	`).Scan(&count, &backoffRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return GlobalState{}, nil
	}
	if err != nil {
		return GlobalState{}, err
	}
	backoffUntil, _ := agentdb.ParseTime(backoffRaw)
	return GlobalState{
		ConsecutiveDismissals: count,
		BackoffUntil:          backoffUntil,
	}, nil
}

func writeGlobalStateTx(ctx context.Context, tx *sql.Tx, state GlobalState, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO skill_extract_state (id, consecutive_dismissals, backoff_until, updated_at)
		VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			consecutive_dismissals = excluded.consecutive_dismissals,
			backoff_until = excluded.backoff_until,
			updated_at = excluded.updated_at
	`, state.ConsecutiveDismissals, agentdb.FormatTime(state.BackoffUntil), agentdb.FormatTime(now))
	return err
}

func newSuggestionID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "sks_" + hex.EncodeToString(b[:])
}
