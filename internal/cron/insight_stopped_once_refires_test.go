package cron

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A one-time ("at") schedule whose run a person stopped must not fire again from its past time
// (docs/arch.md: "a one-time item stopped at or after its time is kept, but its past time does not
// fire it again ... until it is given a new time or run manually").
//
// "Stopped" is read from the trigger's own runs (job_runs), not from the job row's last_run_at /
// last_run_status, which every later run of the job overwrites. So after the job's other trigger
// (here a daily cron trigger) runs the job, the stopped one-time trigger stays stopped.
func TestInsight_StoppedOnceRefiresAfterAnotherTriggersRun(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "cron.yaml"))
	t.Cleanup(store.Close)
	ctx := context.Background()
	job := Task{
		ID:      "report",
		Content: "Send the report.",
		Triggers: []Trigger{
			{ID: "once", Kind: TriggerSchedule, At: "2030-01-02 09:00", TZ: "UTC"},
			{ID: "daily", Kind: TriggerSchedule, Cron: "30 9 * * *", TZ: "UTC"},
		},
	}
	if err := store.Write(File{Version: Version, Tasks: []Task{job}}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2030, 1, 2, 9, 0, 0, 0, time.UTC)

	dueTriggerAt := func(now time.Time) string {
		t.Helper()
		due, taskErrs, err := store.DueLenient(now)
		if err != nil || len(taskErrs) != 0 {
			t.Fatalf("DueLenient: %v %v", err, taskErrs)
		}
		if len(due) == 0 {
			return ""
		}
		return due[0].Cause.TriggerID
	}
	// run records one run of the job as the cron loop does: queued, started, ended.
	run := func(now time.Time, triggerID, status string) {
		t.Helper()
		rec, err := store.RecordRun(ctx, RunRecord{JobID: "report", QueuedAt: RunTime(now),
			Cause: RunCause{Kind: CauseSchedule, TriggerID: triggerID}})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.RecordRunStart("report", now); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkRunStarted(ctx, rec.RunID, now); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordRunResult("report", status); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkRunFinished(ctx, rec.RunID, status, "", "", now.Add(10*time.Second)); err != nil {
			t.Fatal(err)
		}
	}

	// 09:00: the one-time trigger fires, and a person stops that run.
	if got := dueTriggerAt(at); got != "once" {
		t.Fatalf("at its time: due trigger = %q, want %q", got, "once")
	}
	run(at.Add(5*time.Second), "once", RunStatusCanceled)

	// 09:01: the stopped one-time trigger is held (this is what the code does today).
	if got := dueTriggerAt(at.Add(time.Minute)); got != "" {
		t.Fatalf("a minute after the stop: due trigger = %q, want none", got)
	}

	// 09:30: the job's daily trigger fires and that run ends done.
	if got := dueTriggerAt(at.Add(30 * time.Minute)); got != "daily" {
		t.Fatalf("09:30: due trigger = %q, want %q", got, "daily")
	}
	run(at.Add(30*time.Minute+2*time.Second), "daily", RunStatusDone)

	// 09:31: nothing was given a new time and nobody ran the job by hand. The stopped one-time
	// trigger must still be held; the daily one does not match this minute.
	if got := dueTriggerAt(at.Add(31 * time.Minute)); got != "" {
		t.Fatalf("09:31, after the daily trigger's run: trigger %q is due again; a stopped one-time schedule must stay stopped", got)
	}
}
