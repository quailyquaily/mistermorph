package wecom

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/cron"
)

func TestJobDefinitionCheckedBeforeExecutionCommitAndDelivery(t *testing.T) {
	t.Run("changed before execution", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r, _, now := scopedFixture(t)
		r.lifetime = ctx
		store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
		t.Cleanup(store.Close)
		added, err := store.AddRecurring(cron.Task{
			ID: "recurring", Title: "Daily", Content: "old text", Cron: "0 9 * * *", TZ: "UTC",
		})
		if err != nil {
			t.Fatal(err)
		}
		var answered atomic.Int32
		r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) {
			answered.Add(1)
			return task.Content, nil
		}})
		b := loadState(t, r.store).Binding
		if err := r.SelectJob(ctx, added.Task.ID, "wecom:"+b.Handle); err != nil {
			t.Fatal(err)
		}
		selected, found, err := store.FindByID(added.Task.ID)
		if err != nil || !found {
			t.Fatal(err)
		}
		newContent := "changed text"
		if _, err := store.Update(ctx, added.Task.ID, cron.TaskPatch{Content: &newContent}); err != nil {
			t.Fatal(err)
		}
		due := cron.DueTask{
			Task:           selected,
			ScheduledAtUTC: now,
			RunID:          "run-1",
			Cause:          cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID},
		}
		if err := r.RunJob(ctx, due); err == nil {
			t.Fatal("expected changed job to be rejected before execution")
		}
		if answered.Load() != 0 {
			t.Fatalf("answer ran %d times for changed job", answered.Load())
		}
	})

	t.Run("changed during execution before commit", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r, _, now := scopedFixture(t)
		r.lifetime = ctx
		store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
		t.Cleanup(store.Close)
		added, err := store.AddRecurring(cron.Task{
			ID: "recurring", Title: "Daily", Content: "old text", Cron: "0 9 * * *", TZ: "UTC",
		})
		if err != nil {
			t.Fatal(err)
		}
		r.SetJobOptions(JobOptions{Store: store, Answer: func(ctx context.Context, task cron.Task) (string, error) {
			newContent := "edited mid-run"
			if _, err := store.Update(ctx, task.ID, cron.TaskPatch{Content: &newContent}); err != nil {
				t.Error(err)
			}
			return "stale answer", nil
		}})
		b := loadState(t, r.store).Binding
		if err := r.SelectJob(ctx, added.Task.ID, "wecom:"+b.Handle); err != nil {
			t.Fatal(err)
		}
		selected, _, err := store.FindByID(added.Task.ID)
		if err != nil {
			t.Fatal(err)
		}
		due := cron.DueTask{
			Task:           selected,
			ScheduledAtUTC: now,
			RunID:          "run-2",
			Cause:          cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID},
		}
		if err := r.RunJob(ctx, due); err == nil {
			t.Fatal("expected mid-run edited job commit to fail")
		}
		if len(loadState(t, r.store).Deliveries) != 0 {
			t.Fatal("committed delivery for job changed during execution")
		}
	})

	t.Run("changed before delivery and manual resend", func(t *testing.T) {
		for _, manualResend := range []bool{false, true} {
			name := "delivery"
			if manualResend {
				name = "resend"
			}
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				r, _, now := scopedFixture(t)
				r.lifetime = ctx
				store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
				t.Cleanup(store.Close)
				added, err := store.AddRecurring(cron.Task{
					ID: "recurring", Title: "Daily", Content: "old text", Cron: "0 9 * * *", TZ: "UTC",
				})
				if err != nil {
					t.Fatal(err)
				}
				r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) {
					return task.Content, nil
				}})
				b := loadState(t, r.store).Binding
				if err := r.SelectJob(ctx, added.Task.ID, "wecom:"+b.Handle); err != nil {
					t.Fatal(err)
				}
				selected, _, err := store.FindByID(added.Task.ID)
				if err != nil {
					t.Fatal(err)
				}
				due := cron.DueTask{
					Task:           selected,
					ScheduledAtUTC: now,
					RunID:          "run-3",
					Cause:          cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID},
				}
				if err := r.RunJob(ctx, due); err != nil {
					t.Fatal(err)
				}
				var run jobRun
				for _, item := range loadState(t, r.store).Jobs {
					run = item
				}
				var retry *resend
				if manualResend {
					// Simulate an unacked first attempt leaving delivery in unknown state.
					if err := r.writeDelivery(ctx, run.ID, "generation", now, nil, func(outbound) error { return nil }); err != nil {
						t.Fatal(err)
					}
					if err := r.store.reconcileDeliveries(ctx, "generation", now.Add(6*time.Second)); err != nil {
						t.Fatal(err)
					}
					d := loadState(t, r.store).Deliveries[run.ID]
					retry = &resend{final: d.Final, part: 1}
				}
				// Edit the job without re-selecting it.
				newContent := "updated text"
				if _, err := store.Update(ctx, added.Task.ID, cron.TaskPatch{Content: &newContent}); err != nil {
					t.Fatal(err)
				}
				writes := 0
				if err := r.writeDelivery(ctx, run.ID, "generation", now.Add(7*time.Second), retry, func(outbound) error {
					writes++
					return nil
				}); err == nil || writes != 0 {
					t.Fatalf("stale job result was delivered (err=%v writes=%d)", err, writes)
				}
				d := loadState(t, r.store).Deliveries[run.ID]
				if d.State != "expired" || d.Content != "" || len(d.Parts) != 0 {
					t.Fatalf("stale delivery not invalidated: %+v", d)
				}
			})
		}
	})

	t.Run("reused id and target after one-time retirement invalidates stale result", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r, _, now := scopedFixture(t)
		r.lifetime = ctx
		store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
		t.Cleanup(store.Close)
		added, err := store.AddOnce(cron.Task{
			ID: "reused-id", Title: "Once", Content: "first reminder", At: now.UTC().Format(cron.TimestampLayout), TZ: "UTC",
		})
		if err != nil {
			t.Fatal(err)
		}
		r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) {
			return task.Content, nil
		}})
		b := loadState(t, r.store).Binding
		target := "wecom:" + b.Handle
		if err := r.SelectJob(ctx, added.Task.ID, target); err != nil {
			t.Fatal(err)
		}
		selected, _, err := store.FindByID(added.Task.ID)
		if err != nil {
			t.Fatal(err)
		}
		due := cron.DueTask{
			Task:           selected,
			ScheduledAtUTC: now,
			RunID:          "once-1",
			Cause:          cron.RunCause{Kind: cron.CauseSchedule, TriggerID: selected.Triggers[0].ID},
		}
		if err := r.RunJob(ctx, due); err != nil {
			t.Fatal(err)
		}
		// Recreate a new job with the same ID and same WeCom target.
		if _, err := store.AddOnce(cron.Task{
			ID: "reused-id", Title: "Once", Content: "second reminder",
			At: now.Add(time.Hour).UTC().Format(cron.TimestampLayout), TZ: "UTC", ChatID: target,
		}); err != nil {
			t.Fatal(err)
		}
		var run jobRun
		for _, item := range loadState(t, r.store).Jobs {
			run = item
		}
		writes := 0
		if err := r.writeDelivery(ctx, run.ID, "generation", now, nil, func(outbound) error {
			writes++
			return nil
		}); err == nil || writes != 0 {
			t.Fatalf("retired delivery sent after ID reuse (err=%v writes=%d)", err, writes)
		}
		d := loadState(t, r.store).Deliveries[run.ID]
		if d.State != "expired" || d.Content != "" {
			t.Fatalf("stale retired delivery was not invalidated: %+v", d)
		}
		// Running the recreated job without re-selecting must also be rejected.
		recreated, _, err := store.FindByID("reused-id")
		if err != nil {
			t.Fatal(err)
		}
		if err := r.RunJob(ctx, cron.DueTask{
			Task:           recreated,
			ScheduledAtUTC: now.Add(time.Hour),
			RunID:          "once-2",
			Cause:          cron.RunCause{Kind: cron.CauseSchedule, TriggerID: recreated.Triggers[0].ID},
		}); err == nil {
			t.Fatal("reused ID ran without new SelectJob")
		}
	})
}

func TestOnceTriggerRetirementDoesNotDeleteRescheduledJob(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, _, now := scopedFixture(t)
	r.lifetime = ctx
	store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(store.Close)
	oldAt := now.UTC().Format(cron.TimestampLayout)
	newAt := now.Add(2 * time.Hour).UTC().Format(cron.TimestampLayout)
	added, err := store.AddOnce(cron.Task{
		ID: "rescheduled", Title: "Once", Content: "drink water", At: oldAt, TZ: "UTC",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) {
		return task.Content, nil
	}})
	b := loadState(t, r.store).Binding
	target := "wecom:" + b.Handle
	if err := r.SelectJob(ctx, added.Task.ID, target); err != nil {
		t.Fatal(err)
	}
	selected, _, err := store.FindByID(added.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	origTrigger := selected.Triggers[0]

	// Record an unretired completed run from the original schedule (as if crash happened before retirement).
	state := loadState(t, r.store)
	jt := state.JobTargets[added.Task.ID]
	occ := "occ-old"
	runID := "wcom-old-once"
	if err := r.store.update(ctx, func(s *installationState) error {
		if s.Jobs == nil {
			s.Jobs = make(map[string]jobRun)
		}
		scope := authorization{Binding: s.Binding.Handle, Epoch: s.Epoch}
		s.Jobs[occ] = jobRun{
			ID: runID, Job: added.Task.ID, Target: target,
			Revision: jt.Revision, Definition: jt.Definition,
			Snapshot: normalizeJobSnapshot(selected),
			Scope:    scope, Trigger: origTrigger, Once: true,
			State: "completed", Created: now, Scheduled: now,
		}
		s.Deliveries[runID] = delivery{
			Scope: scope, Final: randomToken(), Content: "drink water", State: "pending",
			Parts: []string{taskLabel(runID) + "drink water"}, Expires: now.Add(24 * time.Hour), Job: occ, NoHistory: true,
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}

	// Reschedule the job: Update keeps the exact same trigger ID!
	res, err := store.Update(ctx, added.Task.ID, cron.TaskPatch{At: &newAt})
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.Triggers[0].ID != origTrigger.ID || res.Task.Triggers[0].At != newAt {
		t.Fatalf("expected rescheduled job to keep trigger ID %s with new time %s, got %+v", origTrigger.ID, newAt, res.Task.Triggers[0])
	}

	// Run recovery (which calls retireJob on the old unretired run).
	r.recoverJobs(ctx, now)

	// The rescheduled job and its trigger must still exist intact in cron.Store!
	after, found, err := store.FindByID(added.Task.ID)
	if err != nil || !found {
		t.Fatalf("old run retirement deleted rescheduled job: found=%v err=%v", found, err)
	}
	if len(after.Triggers) != 1 || after.Triggers[0].ID != origTrigger.ID || after.Triggers[0].At != newAt {
		t.Fatalf("old run retirement altered rescheduled trigger: %+v", after.Triggers)
	}

	// And the stale delivery from the old schedule must be invalidated and marked retired.
	post := loadState(t, r.store)
	if !post.Jobs[occ].Retired {
		t.Fatal("old run was not marked retired after mismatch")
	}
	if d := post.Deliveries[runID]; d.State != "expired" || d.Content != "" {
		t.Fatalf("stale delivery was not invalidated: %+v", d)
	}
}

func TestMultiTriggerOnceRetirementPreservesJobAndOtherTrigger(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, _, now := scopedFixture(t)
	r.lifetime = ctx
	store := cron.NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(store.Close)
	onceAt := now.UTC().Format(cron.TimestampLayout)
	added, err := store.AddOnce(cron.Task{
		ID: "multi", Title: "Multi", Content: "check status", At: onceAt, TZ: "UTC",
		Triggers: []cron.Trigger{
			{Kind: cron.TriggerSchedule, Cron: "0 9 * * *", TZ: "UTC"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.SetJobOptions(JobOptions{Store: store, Answer: func(_ context.Context, task cron.Task) (string, error) {
		return task.Content, nil
	}})
	b := loadState(t, r.store).Binding
	if err := r.SelectJob(ctx, added.Task.ID, "wecom:"+b.Handle); err != nil {
		t.Fatal(err)
	}
	selected, _, err := store.FindByID(added.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var onceTrigger, cronTrigger cron.Trigger
	for _, tr := range selected.Triggers {
		if tr.At != "" {
			onceTrigger = tr
		} else {
			cronTrigger = tr
		}
	}
	if err := r.RunJob(ctx, cron.DueTask{
		Task: selected, ScheduledAtUTC: now, RunID: "once-part",
		Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: onceTrigger.ID},
	}); err != nil {
		t.Fatal(err)
	}
	remaining, found, err := store.FindByID(added.Task.ID)
	if err != nil || !found || len(remaining.Triggers) != 1 || remaining.Triggers[0].ID != cronTrigger.ID {
		t.Fatalf("expected only recurring trigger to remain, got found=%v triggers=%+v err=%v", found, remaining.Triggers, err)
	}
	// The retired one-time trigger's delivery must still send while the remaining job is unchanged.
	var onceRunID string
	for _, run := range loadState(t, r.store).Jobs {
		onceRunID = run.ID
	}
	var sent frame
	if err := r.writeDelivery(ctx, onceRunID, "generation", now, nil, frameSink(func(f frame) error {
		sent = f
		return nil
	})); err != nil || !strings.Contains(string(sent.Body), "check status") {
		t.Fatalf("multi-trigger once delivery failed: err=%v frame=%+v", err, sent)
	}
	// And the remaining recurring trigger of the same job can still run.
	if err := r.RunJob(ctx, cron.DueTask{
		Task: remaining, ScheduledAtUTC: now.Add(time.Hour), RunID: "cron-part",
		Cause: cron.RunCause{Kind: cron.CauseSchedule, TriggerID: cronTrigger.ID},
	}); err != nil {
		t.Fatalf("remaining trigger failed after once trigger retired: %v", err)
	}
}
