package cron

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A recurring job's occurrence starts one run. DueLenient does not report an occurrence due again
// once the trigger started a run for it (job_runs), so a second scheduler tick inside the same
// minute starts nothing.
//
// A second tick inside the minute is what a starting cron loop does: RunCronLoop ticks at once
// when it gets the scheduler lock (internal/channelruntime/awareness/cron.go, runScheduler:
// fsstore.WithLock -> r.tick). That is a runtime that restarts, or a second runtime that takes the
// scheduler lock over from one that exits, within the minute a job already ran.
func TestInsight_RecurringJobDueAgainInTheSameMinute(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(store.Close)
	ctx := context.Background()
	if err := store.Write(File{Version: Version, Tasks: []Task{
		{ID: "daily", Cron: "0 9 * * *", TZ: "UTC", Content: "Send the daily report."},
	}}); err != nil {
		t.Fatal(err)
	}
	occurrence := time.Date(2030, 1, 2, 9, 0, 0, 0, time.UTC)

	// First loop, tick at 09:00:05: the 09:00 occurrence is due.
	first := occurrence.Add(5 * time.Second)
	due, taskErrs, err := store.DueLenient(first)
	if err != nil || len(taskErrs) != 0 || len(due) != 1 {
		t.Fatalf("first tick: due = %+v, %v, %v", due, taskErrs, err)
	}
	if !due[0].ScheduledAtUTC.Equal(occurrence) {
		t.Fatalf("first tick: scheduled at %s, want %s", due[0].ScheduledAtUTC, occurrence)
	}

	// The loop runs it, as cronLoopRunner.admit and runItem record it, and it ends done at 09:00:20.
	rec, err := store.RecordRun(ctx, RunRecord{JobID: "daily", QueuedAt: RunTime(first), Cause: due[0].Cause})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunStart("daily", first); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunStarted(ctx, rec.RunID, first); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordRunResult("daily", RunStatusDone); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunFinished(ctx, rec.RunID, RunStatusDone, "", "", occurrence.Add(20*time.Second)); err != nil {
		t.Fatal(err)
	}

	// 09:00:40: a loop that starts now (a restart, or the next holder of the scheduler lock) ticks
	// at once. The 09:00 occurrence already ran: it must not be due a second time.
	again, taskErrs, err := store.DueLenient(occurrence.Add(40 * time.Second))
	if err != nil || len(taskErrs) != 0 {
		t.Fatalf("second tick: %v %v", err, taskErrs)
	}
	if len(again) != 0 {
		t.Fatalf("second tick in the same minute: job %q is due again for %s (trigger %q), though its run for that occurrence ended %q at %s",
			again[0].Task.ID, again[0].ScheduledAtUTC.Format(time.RFC3339), again[0].Cause.TriggerID,
			again[0].Task.LastRunStatus, again[0].Task.LastRunAt)
	}
}
