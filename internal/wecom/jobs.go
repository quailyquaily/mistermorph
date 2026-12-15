package wecom

import (
	"context"
	"errors"
	"time"

	"github.com/quailyquaily/mistermorph/internal/cron"
)

type jobRun struct {
	ID, Job, Target, Revision, State string
	Scope                            authorization
	Trigger                          cron.Trigger
	Scheduled, Created               time.Time
	Retired                          bool
}

type JobOptions struct {
	Store *cron.Store
	// Answer runs an isolated reminder without notification tools, memories,
	// or reuse of a different job's output.
	Answer func(context.Context, cron.Task) (string, error)
}

func (r *Runtime) SetJobOptions(options JobOptions) {
	r.jobs = options
}

func (r *Runtime) SelectJob(ctx context.Context, id, expectedTarget string) error {
	if r.ConfirmedOwner() || r.jobs.Store == nil || r.proactiveLimit() == 0 || id == "" {
		return errScope
	}
	var target string
	return r.store.access(ctx, func(state *installationState) error {
		if !state.Enabled || state.Binding == nil || !state.Binding.Eligible {
			return errScope
		}
		target = "wecom:" + state.Binding.Handle
		if target != expectedTarget {
			return errScope
		}
		return nil
	}, func() error {
		return r.jobs.Store.SelectWeComTarget(ctx, id, target)
	}, false)
}

func (r *Runtime) RunJob(ctx context.Context, due cron.DueTask) error {
	if r.ConfirmedOwner() || r.jobs.Store == nil || r.jobs.Answer == nil || r.proactiveLimit() == 0 ||
		(due.Cause.Kind != cron.CauseSchedule && due.Cause.Kind != "" && due.Cause.Kind != cron.CauseManual) {
		return errScope
	}
	isManual := due.Manual || due.Cause.Kind == cron.CauseManual
	trigger, found := cron.FindTrigger(due.Task, due.Cause.TriggerID)
	if !isManual && (!found || trigger.Kind != cron.TriggerSchedule || due.ScheduledAtUTC.IsZero()) {
		return errScope
	}
	if isManual && due.RunID == "" {
		return errScope
	}
	r.mu.Lock()
	lifetime := r.lifetime
	r.mu.Unlock()
	if lifetime == nil || lifetime.Err() != nil {
		return errScope
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()

	var run jobRun
	var occurrence string
	err := r.store.update(runCtx, func(state *installationState) error {
		if !state.Enabled || state.Binding == nil || !state.Binding.Eligible || due.Task.ChatID != "wecom:"+state.Binding.Handle {
			return errScope
		}
		return r.jobs.Store.WithWeComTarget(runCtx, due.Task.ID, due.Task.ChatID, "", func(revision string, current *cron.Task) error {
			if current == nil || !cron.TaskEnabled(*current) || !cron.SameDefinition(*current, due.Task) {
				return errScope
			}
			key := due.Task.ID + "\x00" + trigger.ID + "\x00" + revision + "\x00" + due.ScheduledAtUTC.UTC().Format(time.RFC3339Nano)
			if isManual {
				key = due.Task.ID + "\x00manual\x00" + due.RunID
			}
			occurrence = fingerprint(state.Key, key)
			if _, exists := state.Jobs[occurrence]; exists || len(state.Jobs) >= 4096 {
				return errScope
			}
			if state.Jobs == nil {
				state.Jobs = make(map[string]jobRun)
			}
			run = jobRun{
				ID: "wcom-" + randomToken(), Job: due.Task.ID, Target: due.Task.ChatID, Revision: revision,
				Scope: authorization{Binding: state.Binding.Handle, Epoch: state.Epoch},
				State: "running", Created: time.Now(), Scheduled: due.ScheduledAtUTC,
			}
			if !isManual && trigger.At != "" {
				run.Trigger = trigger
			}
			state.Jobs[occurrence] = run
			return nil
		})
	}, nil)
	if err != nil {
		return errors.New("WeCom reminder suppressed or already reserved")
	}

	// The reserve is never retried, even if cancellation or a crash occurs
	// before this isolated inference returns.
	if err := r.store.view(runCtx, func(state *installationState) error {
		if !state.authorized(run.Scope) || state.Jobs[occurrence].State != "running" {
			return errScope
		}
		return r.jobs.Store.WithWeComTarget(runCtx, run.Job, run.Target, run.Revision, func(_ string, current *cron.Task) error {
			if current == nil {
				return errScope
			}
			return nil
		})
	}); err != nil {
		return errScope
	}
	content, runErr := r.jobs.Answer(runCtx, due.Task)
	parts, planErr := planParts(taskLabel(run.ID), content, r.proactiveLimit())
	now := time.Now()
	commitCtx, cancelCommit := context.WithTimeout(context.WithoutCancel(runCtx), ackBudget)
	defer cancelCommit()
	err = r.store.update(commitCtx, func(state *installationState) error {
		current := state.Jobs[occurrence]
		if !state.authorized(run.Scope) || current.State != "running" {
			return errScope
		}
		current.State = "failed"
		if runCtx.Err() != nil {
			current.State = "stopped"
		}
		if runErr == nil && planErr == nil && runCtx.Err() == nil {
			err := r.jobs.Store.WithWeComTarget(commitCtx, run.Job, run.Target, run.Revision, func(_ string, task *cron.Task) error {
				if task == nil {
					return errScope
				}
				return nil
			})
			if err != nil {
				return err
			}
			state.Deliveries[run.ID] = delivery{
				Scope: run.Scope, Final: randomToken(), Content: content, State: "pending",
				Parts: parts, Expires: now.Add(24 * time.Hour), Job: occurrence, NoHistory: true,
			}
			current.State = "completed"
		}
		state.Jobs[occurrence] = current
		return nil
	}, nil)
	if err != nil {
		return errors.New("WeCom reminder result was not confirmed")
	}
	if err := r.retireJob(commitCtx, occurrence); err != nil {
		return errors.New("WeCom reminder cleanup pending")
	}
	if runErr != nil || planErr != nil || runCtx.Err() != nil {
		return errors.New("WeCom reminder produced no delivery")
	}
	return nil
}

func (r *Runtime) retireJob(ctx context.Context, occurrence string) error {
	return r.store.update(ctx, func(state *installationState) error {
		run := state.Jobs[occurrence]
		if run.Retired || run.Trigger.ID == "" || !state.authorized(run.Scope) ||
			(run.State != "completed" && run.State != "failed" && run.State != "stopped") {
			return errNoChange
		}
		if err := r.jobs.Store.ConsumeWeComTrigger(ctx, run.Job, run.Target, run.Revision, run.Trigger); err != nil {
			return err
		}
		run.Retired = true
		state.Jobs[occurrence] = run
		return nil
	}, nil)
}

func (r *Runtime) recoverJobs(ctx context.Context, now time.Time) {
	if r.jobs.Store == nil {
		return
	}
	var retire []string
	_ = r.store.update(ctx, func(state *installationState) error {
		changed := false
		for id, run := range state.Jobs {
			if now.After(run.Created.Add(7 * 24 * time.Hour)) {
				delete(state.Jobs, id)
				delete(state.Deliveries, run.ID)
				changed = true
				continue
			}
			if run.Trigger.ID != "" && !run.Retired && state.authorized(run.Scope) &&
				(run.State == "completed" || run.State == "failed" || run.State == "stopped") {
				retire = append(retire, id)
			}
		}
		if !changed {
			return errNoChange
		}
		return nil
	}, nil)
	for _, id := range retire {
		_ = r.retireJob(ctx, id)
	}
}

func (r *Runtime) writeDelivery(ctx context.Context, id, generation string, now time.Time, retry *resend, write func(frame) error) error {
	var run jobRun
	var isJob bool
	err := r.store.view(ctx, func(state *installationState) error {
		d := state.Deliveries[id]
		if d.Purpose == "heartbeat" && !r.config.Heartbeat {
			return errScope
		}
		if key := d.Job; key != "" {
			isJob = true
			run = state.Jobs[key]
			if run.ID != id || run.State != "completed" || (run.Trigger.ID != "" && !run.Retired) || r.jobs.Store == nil {
				return errScope
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !isJob {
		return r.store.writeDelivery(ctx, id, generation, now, r.proactiveLimit(), retry, write)
	}
	// Avoid spending a manual confirmation against a known stale revision.
	if retry != nil {
		if err := r.jobs.Store.WithWeComTarget(ctx, run.Job, run.Target, run.Revision, func(string, *cron.Task) error { return nil }); err != nil {
			return err
		}
	}
	// Acquire locks in the same order as explicit target selection. The
	// outbox attempt is already durable when this gate starts the wire write.
	return r.store.writeDelivery(ctx, id, generation, now, r.proactiveLimit(), retry, func(f frame) error {
		return r.jobs.Store.WithWeComTarget(ctx, run.Job, run.Target, run.Revision, func(_ string, _ *cron.Task) error {
			return write(f)
		})
	})
}
