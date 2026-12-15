package cron

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/internal/bus"
)

var ErrWeComTarget = errors.New("WeCom recipient must be selected through the authenticated Console")

func IsWeComTarget(chatID string) bool {
	value := strings.ToLower(strings.TrimSpace(chatID))
	return value == "wecom" || strings.HasPrefix(value, "wecom:")
}

type wecomMutationKey struct{}
type wecomMutation struct {
	SelectID, RetireID string
}

func canonicalWeComTarget(target string) bool {
	handle, ok := strings.CutPrefix(target, "wecom:")
	if !ok {
		return false
	}
	_, _, err := bus.ParseAccountConversationKey(bus.ChannelWeCom, "wecom:"+handle+":"+handle)
	return err == nil
}

// SelectWeComTarget is called after the managed channel verifies explicit
// owner selection of a live, eligible binding.
func (s *Store) SelectWeComTarget(ctx context.Context, id, target string) error {
	if !canonicalWeComTarget(target) {
		return ErrWeComTarget
	}
	ctx = context.WithValue(ctx, wecomMutationKey{}, wecomMutation{SelectID: id})
	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		for i, task := range tasks {
			if task.ID == id {
				tasks[i].ChatID = target
				return writeTasks(ctx, tx, File{Version: Version, Tasks: tasks})
			}
		}
		return ErrTaskNotFound
	})
}

func updateWeComRevisions(ctx context.Context, tx *sql.Tx, old map[string]*Task, tasks []Task) error {
	override, _ := ctx.Value(wecomMutationKey{}).(wecomMutation)
	for _, current := range tasks {
		prior := old[current.ID]
		wecom := IsWeComTarget(current.ChatID)
		wasWeCom := prior != nil && IsWeComTarget(prior.ChatID)
		if wecom {
			if !canonicalWeComTarget(current.ChatID) ||
				(override.SelectID != current.ID && (!wasWeCom || prior.ChatID != current.ChatID)) {
				return ErrWeComTarget
			}
		}
		if override.RetireID != current.ID {
			switch {
			case wecom && (override.SelectID == current.ID || !sameTaskDefinition(*prior, current)):
				if err := writeWeComRevision(ctx, tx, current.ID, current.ChatID); err != nil {
					return err
				}
			case !wecom && wasWeCom:
				if err := writeWeComRevision(ctx, tx, current.ID, ""); err != nil {
					return err
				}
			case prior == nil:
				// Reusing a deleted job ID must not authorize a retired delivery.
				if _, err := tx.ExecContext(ctx, "UPDATE job_wecom_targets SET target = '', revision = ? WHERE job_id = ?", uuid.NewString(), current.ID); err != nil {
					return err
				}
			}
		}
		delete(old, current.ID)
	}
	for id, prior := range old {
		if id != override.RetireID && IsWeComTarget(prior.ChatID) {
			if err := writeWeComRevision(ctx, tx, id, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeWeComRevision(ctx context.Context, tx *sql.Tx, id, target string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO job_wecom_targets (job_id, target, revision) VALUES (?, ?, ?)
		ON CONFLICT(job_id) DO UPDATE SET target=excluded.target, revision=excluded.revision`, id, target, uuid.NewString())
	return err
}

// WithWeComTarget takes the same SQLite write lock as an edit or deletion.
// It permits a completion already authorized before one-time cleanup.
func (s *Store) WithWeComTarget(ctx context.Context, jobID, target, expected string, apply func(string, *Task) error) error {
	return s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		if _, err := tx.ExecContext(ctx, "UPDATE job_wecom_targets SET revision = revision WHERE job_id = ?", jobID); err != nil {
			return err
		}
		var revision string
		err := tx.QueryRowContext(ctx, "SELECT revision FROM job_wecom_targets WHERE job_id = ? AND target = ?", jobID, target).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && expected != "" && revision != expected) {
			return ErrWeComTarget
		}
		if err != nil {
			return err
		}
		for i, task := range tasks {
			if task.ID == jobID && task.ChatID == target {
				return apply(revision, &tasks[i])
			}
		}
		return apply(revision, nil)
	})
}

// ConsumeWeComTrigger retires only the exact schedule of the reserved snapshot.
func (s *Store) ConsumeWeComTrigger(ctx context.Context, id, target, revision string, trigger Trigger) error {
	ctx = context.WithValue(ctx, wecomMutationKey{}, wecomMutation{RetireID: id})
	_, err := s.consumeOnceTrigger(ctx, id, trigger.ID, func(ctx context.Context, tx *sql.Tx, task Task, current Trigger) (bool, error) {
		var live string
		err := tx.QueryRowContext(ctx, "SELECT revision FROM job_wecom_targets WHERE job_id = ? AND target = ?", id, target).Scan(&live)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil && live == revision && task.ChatID == target && trigger == current, err
	})
	return err
}

func SameDefinition(a, b Task) bool {
	return sameTaskDefinition(a, b)
}
