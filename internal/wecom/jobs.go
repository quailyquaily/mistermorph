package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/cron"
)

type jobTarget struct {
	Target         string
	Revision       string
	Definition     string
	RetiredDeleted bool
}

type jobRun struct {
	ID, Job, Target, Revision, State string
	Definition                       string
	Snapshot                         cron.Task
	Scope                            authorization
	Trigger                          cron.Trigger
	Once                             bool
	Scheduled, Created               time.Time
	Retired                          bool
	RetiredDeleted                   bool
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

func normalizeJobSnapshot(task cron.Task) cron.Task {
	task.LastRunAt = ""
	task.LastRunStatus = ""
	enabled := cron.TaskEnabled(task)
	task.Enabled = &enabled
	triggers := cron.TriggersForTask(task)
	if len(triggers) == 0 {
		task.Triggers = nil
	} else {
		task.Triggers = append([]cron.Trigger(nil), triggers...)
	}
	if len(task.BashEnv) == 0 {
		task.BashEnv = nil
	}
	if len(task.Uses) == 0 {
		task.Uses = nil
	}
	return task
}

func jobDefinition(key string, task cron.Task) string {
	raw, _ := json.Marshal(normalizeJobSnapshot(task))
	return fingerprint(key, "wecom:job-def:v1\x00"+string(raw))
}

func triggerMatches(task cron.Task, expected cron.Trigger) bool {
	if expected.ID == "" {
		return true
	}
	cur, ok := cron.FindTrigger(task, expected.ID)
	return ok && cur == expected
}

func invalidateDeliveryLocked(state *installationState, id string) bool {
	d, ok := state.Deliveries[id]
	if !ok || d.State == "accepted" || d.State == "expired" {
		return false
	}
	d.State = "expired"
	d.Content, d.Wire, d.Parts = "", "", nil
	state.Deliveries[id] = d
	return true
}

func invalidateStaleJobDeliveriesLocked(state *installationState, jobID, keepRevision, keepDefinition string, keepRetiredDeleted bool) bool {
	changed := false
	for key, run := range state.Jobs {
		if run.Job != jobID {
			continue
		}
		if keepRetiredDeleted && run.Once && run.Retired && run.RetiredDeleted {
			continue
		}
		if keepRevision != "" && run.Revision == keepRevision && run.Definition == keepDefinition {
			continue
		}
		if invalidateDeliveryLocked(state, run.ID) {
			changed = true
		}
		if run.State == "completed" {
			run.State = "expired"
			state.Jobs[key] = run
			changed = true
		}
	}
	return changed
}

func (r *Runtime) invalidateJobDeliveries(ctx context.Context, jobID, keepRevision, keepDefinition string, keepRetiredDeleted bool) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), ackBudget)
	defer cancel()
	_ = r.store.update(cleanup, func(state *installationState) error {
		if !invalidateStaleJobDeliveriesLocked(state, jobID, keepRevision, keepDefinition, keepRetiredDeleted) {
			return errNoChange
		}
		return nil
	}, nil)
}

func (r *Runtime) SelectJob(ctx context.Context, id, expectedTarget string) error {
	if r.ConfirmedOwner() || r.ConfirmedChat() || r.jobs.Store == nil || r.proactiveLimit() == 0 || strings.TrimSpace(id) == "" {
		return errScope
	}
	var target string
	if err := r.store.view(ctx, func(state *installationState) error {
		if !state.Enabled || state.Binding == nil || !state.Binding.Eligible {
			return errScope
		}
		target = "wecom:" + state.Binding.Handle
		if target != expectedTarget {
			return errScope
		}
		return nil
	}); err != nil {
		return err
	}
	task, found, err := r.jobs.Store.FindByID(id)
	if err != nil || !found || !cron.TaskEnabled(task) {
		return errScope
	}
	res, err := r.jobs.Store.Update(ctx, id, cron.TaskPatch{ChatID: &target})
	if err != nil || res.Task == nil {
		if err != nil {
			return err
		}
		return errScope
	}
	updated := *res.Task
	return r.store.update(ctx, func(state *installationState) error {
		if !state.Enabled || state.Binding == nil || !state.Binding.Eligible || "wecom:"+state.Binding.Handle != target {
			return errScope
		}
		if state.JobTargets == nil {
			state.JobTargets = make(map[string]jobTarget)
		}
		rev := randomToken()
		def := jobDefinition(state.Key, updated)
		state.JobTargets[id] = jobTarget{Target: target, Revision: rev, Definition: def}
		invalidateStaleJobDeliveriesLocked(state, id, rev, def, false)
		return nil
	}, nil)
}

type jobLiveStatus int

const (
	jobValid jobLiveStatus = iota
	jobInvalid
	jobTransientErr
)

func (r *Runtime) checkJobLive(run jobRun, key string) jobLiveStatus {
	if r.jobs.Store == nil || key == "" || run.Definition == "" {
		return jobInvalid
	}
	task, found, err := r.jobs.Store.FindByID(run.Job)
	if err != nil {
		return jobTransientErr
	}
	if run.Once && run.Retired && run.RetiredDeleted {
		// Once a one-time job was retired by deleting it, any newly created job
		// reusing the same ID invalidates the retired result.
		if found {
			return jobInvalid
		}
		return jobValid
	}
	if !found || !cron.TaskEnabled(task) || task.ChatID != run.Target || jobDefinition(key, task) != run.Definition {
		return jobInvalid
	}
	if (!run.Once || !run.Retired) && !triggerMatches(task, run.Trigger) {
		return jobInvalid
	}
	return jobValid
}

func (r *Runtime) RunJob(ctx context.Context, due cron.DueTask) error {
	if r.ConfirmedOwner() || r.ConfirmedChat() || r.jobs.Store == nil || r.jobs.Answer == nil || r.proactiveLimit() == 0 ||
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

	current, exists, err := r.jobs.Store.FindByID(due.Task.ID)
	if err != nil || !exists || !cron.TaskEnabled(current) || current.ChatID != due.Task.ChatID {
		if err == nil {
			r.invalidateJobDeliveries(runCtx, due.Task.ID, "", "", !exists)
		}
		return errors.New("WeCom reminder suppressed or already reserved")
	}
	if !isManual && !triggerMatches(current, trigger) {
		r.invalidateJobDeliveries(runCtx, due.Task.ID, "", "", false)
		return errors.New("WeCom reminder suppressed or already reserved")
	}

	var run jobRun
	var occurrence string
	var stateKey string
	staleDetected := false
	err = r.store.update(runCtx, func(state *installationState) error {
		if !state.Enabled || state.Binding == nil || !state.Binding.Eligible || due.Task.ChatID != "wecom:"+state.Binding.Handle {
			return errScope
		}
		jt, ok := state.JobTargets[due.Task.ID]
		if !ok || jt.RetiredDeleted || jt.Target != due.Task.ChatID || jt.Revision == "" || jt.Definition == "" {
			return errScope
		}
		dueDef := jobDefinition(state.Key, due.Task)
		curDef := jobDefinition(state.Key, current)
		if dueDef != jt.Definition || curDef != jt.Definition {
			staleDetected = true
			return errScope
		}
		key := due.Task.ID + "\x00" + trigger.ID + "\x00" + jt.Revision + "\x00" + jt.Definition + "\x00" + due.ScheduledAtUTC.UTC().Format(time.RFC3339Nano)
		if isManual {
			key = due.Task.ID + "\x00manual\x00" + jt.Revision + "\x00" + jt.Definition + "\x00" + due.RunID
		}
		occurrence = fingerprint(state.Key, key)
		if _, exists := state.Jobs[occurrence]; exists || len(state.Jobs) >= 4096 {
			return errScope
		}
		if state.Jobs == nil {
			state.Jobs = make(map[string]jobRun)
		}
		stateKey = state.Key
		run = jobRun{
			ID: "wcom-" + randomToken(), Job: due.Task.ID, Target: due.Task.ChatID,
			Revision: jt.Revision, Definition: jt.Definition, Snapshot: normalizeJobSnapshot(current),
			Scope: authorization{Binding: state.Binding.Handle, Epoch: state.Epoch},
			State: "running", Created: time.Now(), Scheduled: due.ScheduledAtUTC,
		}
		if !isManual {
			run.Trigger = trigger
			run.Once = strings.TrimSpace(trigger.At) != ""
		}
		state.Jobs[occurrence] = run
		return nil
	}, nil)
	if err != nil {
		if staleDetected {
			r.invalidateJobDeliveries(runCtx, due.Task.ID, "", "", false)
		}
		return errors.New("WeCom reminder suppressed or already reserved")
	}

	// Re-verify before running the answer function.
	if err := r.verifyJobTarget(runCtx, run, occurrence, true); err != nil {
		cleanup, cancelCleanup := context.WithTimeout(context.WithoutCancel(runCtx), ackBudget)
		defer cancelCleanup()
		_ = r.store.update(cleanup, func(state *installationState) error {
			if cur, ok := state.Jobs[occurrence]; ok && cur.State == "running" {
				cur.State = "failed"
				state.Jobs[occurrence] = cur
			}
			invalidateStaleJobDeliveriesLocked(state, run.Job, "", "", false)
			return nil
		}, nil)
		return errScope
	}
	content, runErr := r.jobs.Answer(runCtx, current)
	parts, planErr := planParts(taskLabel(run.ID), content, r.proactiveLimit())
	now := time.Now()
	commitCtx, cancelCommit := context.WithTimeout(context.WithoutCancel(runCtx), ackBudget)
	defer cancelCommit()
	liveStatus := r.checkJobLive(run, stateKey)
	committed := false
	err = r.store.update(commitCtx, func(state *installationState) error {
		cur := state.Jobs[occurrence]
		if !state.authorized(run.Scope) || cur.State != "running" {
			return errScope
		}
		cur.State = "failed"
		if runCtx.Err() != nil {
			cur.State = "stopped"
		}
		if liveStatus == jobInvalid {
			invalidateStaleJobDeliveriesLocked(state, run.Job, "", "", false)
		}
		if runErr == nil && planErr == nil && runCtx.Err() == nil && liveStatus == jobValid {
			jt, ok := state.JobTargets[run.Job]
			if !ok || jt.RetiredDeleted || jt.Target != run.Target || jt.Revision != run.Revision || jt.Definition != run.Definition {
				return errScope
			}
			state.Deliveries[run.ID] = delivery{
				Scope: run.Scope, Final: randomToken(), Content: content, State: "pending",
				Parts: parts, Expires: now.Add(24 * time.Hour), Job: occurrence, NoHistory: true,
			}
			cur.State = "completed"
			committed = true
		}
		state.Jobs[occurrence] = cur
		return nil
	}, nil)
	if err != nil {
		return errors.New("WeCom reminder result was not confirmed")
	}
	if run.Once {
		matched, retireErr := r.retireJob(commitCtx, occurrence)
		if retireErr != nil {
			return errors.New("WeCom reminder cleanup pending")
		}
		if committed && !matched {
			return errors.New("WeCom reminder changed before retirement")
		}
	}
	if runErr != nil || planErr != nil || runCtx.Err() != nil || !committed {
		return errors.New("WeCom reminder produced no delivery")
	}
	return nil
}

func (r *Runtime) verifyJobTarget(ctx context.Context, run jobRun, occurrence string, requireRunning bool) error {
	var key string
	if err := r.store.view(ctx, func(state *installationState) error {
		if !state.authorized(run.Scope) {
			return errScope
		}
		if requireRunning && state.Jobs[occurrence].State != "running" {
			return errScope
		}
		jt, ok := state.JobTargets[run.Job]
		if !ok || jt.RetiredDeleted || jt.Target != run.Target || jt.Revision != run.Revision || jt.Definition != run.Definition {
			return errScope
		}
		key = state.Key
		return nil
	}); err != nil {
		return err
	}
	if r.checkJobLive(run, key) != jobValid {
		return errScope
	}
	return nil
}

func (r *Runtime) retireJob(ctx context.Context, occurrence string) (bool, error) {
	var run jobRun
	if err := r.store.view(ctx, func(state *installationState) error {
		run = state.Jobs[occurrence]
		if run.Retired || !run.Once || run.Trigger.ID == "" || !state.authorized(run.Scope) ||
			(run.State != "completed" && run.State != "failed" && run.State != "stopped") {
			return errNoChange
		}
		return nil
	}); err != nil {
		return false, err
	}
	if run.Retired || !run.Once || run.Trigger.ID == "" {
		return true, nil
	}
	deleted, matched, after, err := r.jobs.Store.ConsumeOnceTriggerIfMatching(ctx, run.Snapshot, run.Trigger)
	if err != nil {
		return false, err
	}
	err = r.store.update(ctx, func(state *installationState) error {
		cur := state.Jobs[occurrence]
		if cur.Retired || !cur.Once || cur.Trigger.ID == "" || !state.authorized(cur.Scope) {
			return errNoChange
		}
		cur.Retired = true
		switch {
		case !matched:
			invalidateDeliveryLocked(state, cur.ID)
			if cur.State == "completed" {
				cur.State = "expired"
			}
		case deleted:
			cur.RetiredDeleted = true
			if jt, ok := state.JobTargets[cur.Job]; ok && jt.Revision == cur.Revision && jt.Definition == cur.Definition {
				jt.RetiredDeleted = true
				state.JobTargets[cur.Job] = jt
			}
		case after != nil:
			oldDef := cur.Definition
			newDef := jobDefinition(state.Key, *after)
			cur.Definition = newDef
			cur.Snapshot = normalizeJobSnapshot(*after)
			if jt, ok := state.JobTargets[cur.Job]; ok && jt.Revision == cur.Revision && jt.Definition == oldDef {
				jt.Definition = newDef
				state.JobTargets[cur.Job] = jt
			}
		}
		state.Jobs[occurrence] = cur
		return nil
	}, nil)
	return matched, err
}

func (r *Runtime) recoverJobs(ctx context.Context, now time.Time) {
	if r.jobs.Store == nil {
		return
	}
	var retire []string
	var check []jobRun
	var stateKey string
	_ = r.store.update(ctx, func(state *installationState) error {
		changed := false
		stateKey = state.Key
		for id, run := range state.Jobs {
			if now.After(run.Created.Add(7 * 24 * time.Hour)) {
				delete(state.Jobs, id)
				delete(state.Deliveries, run.ID)
				changed = true
				continue
			}
			if run.Once && !run.Retired && state.authorized(run.Scope) &&
				(run.State == "completed" || run.State == "failed" || run.State == "stopped") {
				retire = append(retire, id)
				continue
			}
			if d, ok := state.Deliveries[run.ID]; ok && (d.State == "pending" || d.State == "unknown") &&
				state.authorized(run.Scope) && (!run.Once || run.Retired) {
				check = append(check, run)
			}
		}
		if !changed {
			return errNoChange
		}
		return nil
	}, nil)
	for _, id := range retire {
		_, _ = r.retireJob(ctx, id)
	}
	var staleJobs []string
	for _, run := range check {
		if r.checkJobLive(run, stateKey) == jobInvalid {
			staleJobs = append(staleJobs, run.Job)
		}
	}
	if len(staleJobs) > 0 {
		_ = r.store.update(ctx, func(state *installationState) error {
			changed := false
			for _, jobID := range staleJobs {
				if invalidateStaleJobDeliveriesLocked(state, jobID, "", "", false) {
					changed = true
				}
			}
			if !changed {
				return errNoChange
			}
			return nil
		}, nil)
	}
}

func (r *Runtime) writeDelivery(ctx context.Context, id, generation string, now time.Time, retry *resend, write func(frame) error) error {
	var run jobRun
	var stateKey string
	var isJob bool
	var permanentInvalid bool
	var unretiredOnce bool
	err := r.store.view(ctx, func(state *installationState) error {
		stateKey = state.Key
		d, ok := state.Deliveries[id]
		if !ok {
			return errScope
		}
		if d.Purpose == "heartbeat" && !r.config.Heartbeat {
			permanentInvalid = true
			return errScope
		}
		if key := d.Job; key != "" {
			isJob = true
			run = state.Jobs[key]
			if run.ID != id || run.State != "completed" || r.jobs.Store == nil {
				permanentInvalid = true
				return errScope
			}
			jt, ok := state.JobTargets[run.Job]
			if !ok || jt.Target != run.Target || jt.Revision != run.Revision || jt.Definition != run.Definition {
				permanentInvalid = true
				return errScope
			}
			if run.Once && !run.Retired {
				unretiredOnce = true
				return errScope
			}
		}
		return nil
	})
	if err != nil {
		if permanentInvalid {
			r.store.terminateDelivery(ctx, id, false)
		} else if unretiredOnce && retry == nil {
			r.store.backoffDelivery(ctx, id, now, time.Second)
		}
		return err
	}
	if isJob {
		switch r.checkJobLive(run, stateKey) {
		case jobInvalid:
			r.invalidateJobDeliveries(ctx, run.Job, "", "", false)
			r.store.terminateDelivery(ctx, id, false)
			return errScope
		case jobTransientErr:
			if retry == nil {
				r.store.backoffDelivery(ctx, id, now, 2*time.Second)
			}
			return errTransientDelivery
		}
		wrappedWrite := write
		write = func(f frame) error {
			switch r.checkJobLive(run, stateKey) {
			case jobInvalid:
				return errJobStale
			case jobTransientErr:
				return errNotWritten
			}
			return wrappedWrite(f)
		}
	}
	err = r.store.writeDelivery(ctx, id, generation, now, r.proactiveLimit(), retry, write)
	if errors.Is(err, errJobStale) {
		r.invalidateJobDeliveries(ctx, run.Job, "", "", false)
		r.store.terminateDelivery(ctx, id, false)
		return errScope
	}
	if err != nil && retry == nil {
		r.handleDeliveryWriteError(ctx, id, generation, now, err)
	}
	return err
}

var (
	errJobStale          = fmt.Errorf("WeCom reminder definition changed: %w", errNotWritten)
	errTransientDelivery = errors.New("WeCom delivery temporarily unavailable")
)

func (r *Runtime) handleDeliveryWriteError(ctx context.Context, id, generation string, now time.Time, writeErr error) {
	if errors.Is(writeErr, errNotWritten) || errors.Is(writeErr, errState) {
		return
	}
	if errors.Is(writeErr, errFrame) {
		r.store.terminateDelivery(ctx, id, true)
		return
	}
	if !errors.Is(writeErr, errScope) {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), ackBudget)
	defer cancel()
	_ = r.store.update(cleanup, func(state *installationState) error {
		d, ok := state.Deliveries[id]
		if !ok || d.State != "pending" {
			return errNoChange
		}
		permanent := !state.authorized(d.Scope) || !now.Before(d.Expires)
		if !permanent && len(d.Parts) == 0 {
			if d.Generation != generation || (!d.SendBy.IsZero() && !now.Before(d.SendBy)) {
				permanent = true
			} else {
				for _, other := range state.Deliveries {
					for _, previous := range other.Attempts {
						if previous.Generation == generation && previous.Request == d.Request {
							permanent = true
							break
						}
					}
					if permanent {
						break
					}
				}
			}
		}
		if permanent {
			d.State = "expired"
			d.Content, d.Wire, d.Parts = "", "", nil
			state.Deliveries[id] = d
			return nil
		}
		if now.Before(d.NextAttempt) {
			return errNoChange
		}
		d.TransientFailures++
		delays := [...]time.Duration{2 * time.Second, 10 * time.Second, time.Minute}
		idx := min(d.TransientFailures-1, len(delays)-1)
		delay := delays[idx]
		d.NextAttempt = now.Add(delay)
		state.Deliveries[id] = d
		return nil
	}, nil)
}
