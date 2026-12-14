package daemonruntime

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
	"github.com/quailyquaily/mistermorph/internal/statesnapshot"
)

func copyProjectionSnapshot(t *testing.T, srcRoot, dstRoot string) {
	t.Helper()
	snap, ok, err := loadTaskProjectionSnapshot(srcRoot)
	if err != nil {
		t.Fatalf("loadTaskProjectionSnapshot(%s) error = %v", srcRoot, err)
	}
	if !ok {
		t.Fatalf("expected console projection snapshot in %s", srcRoot)
	}
	if err := saveTaskProjectionSnapshot(dstRoot, snap); err != nil {
		t.Fatalf("saveTaskProjectionSnapshot(%s) error = %v", dstRoot, err)
	}
}

func assertConsoleStoreEquivalent(t *testing.T, label string, got, want *ConsoleFileStore, deletedTopicID string) {
	t.Helper()
	gotTopics := got.ListTopicsPage(TopicListOptions{Limit: 100})
	wantTopics := want.ListTopicsPage(TopicListOptions{Limit: 100})
	if !reflect.DeepEqual(gotTopics, wantTopics) {
		t.Fatalf("%s: ListTopicsPage mismatch:\ngot:  %#v\nwant: %#v", label, gotTopics, wantTopics)
	}

	gotTasks := got.List(TaskListOptions{Limit: 100, AllTopics: true})
	wantTasks := want.List(TaskListOptions{Limit: 100, AllTopics: true})
	if !reflect.DeepEqual(gotTasks, wantTasks) {
		t.Fatalf("%s: List(AllTopics) mismatch:\ngot:  %#v\nwant: %#v", label, gotTasks, wantTasks)
	}
	for _, task := range wantTasks {
		gotTrigger, gotOK := got.GetTrigger(task.ID)
		wantTrigger, wantOK := want.GetTrigger(task.ID)
		if gotOK != wantOK || gotTrigger != wantTrigger {
			t.Fatalf("%s: trigger for %s = (%#v, %v), want (%#v, %v)", label, task.ID, gotTrigger, gotOK, wantTrigger, wantOK)
		}
	}

	gotDeleted, ok := got.GetTopic(deletedTopicID)
	if !ok || gotDeleted.DeletedAt == nil {
		t.Fatalf("%s: deleted topic %q = (%#v, %v), want tombstone with DeletedAt != nil", label, deletedTopicID, gotDeleted, ok)
	}
	if tasks := got.List(TaskListOptions{Limit: 100, TopicID: deletedTopicID}); len(tasks) != 0 {
		t.Fatalf("%s: deleted topic %q resurrected tasks: %#v", label, deletedTopicID, tasks)
	}
}

func TestConsoleAndFileStoreReplayAndSnapshotAfterJournalCompact(t *testing.T) {
	stateDir := t.TempDir()
	journalDir := filepath.Join(stateDir, "journal")
	consoleRoot := filepath.Join(stateDir, "tasks", "console")
	tgRoot := filepath.Join(stateDir, "tasks", "telegram")

	consoleStore, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir:      consoleRoot,
		JournalDir:   journalDir,
		Persist:      true,
		SkipRecovery: true,
	})
	if err != nil {
		t.Fatalf("NewConsoleFileStore() error = %v", err)
	}
	tgStore, err := NewFileTaskStore(FileTaskStoreOptions{
		RootDir:    tgRoot,
		Target:     "telegram",
		Persist:    true,
		JournalDir: journalDir,
	})
	if err != nil {
		t.Fatalf("NewFileTaskStore() error = %v", err)
	}

	base := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)

	// 1. Live topic with multiple metadata updates and tasks (folding + chained replace/clear).
	liveTopic, err := consoleStore.CreateTopic("Initial Topic")
	if err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.SetTopicTitle(liveTopic.ID, "Renamed Once"); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.SetTopicTitle(liveTopic.ID, "Final Title"); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleStore.SetTopicTags(liveTopic.ID, []string{"alpha", "beta"}); err != nil {
		t.Fatal(err)
	}

	// Task 1: finishes with intermediate running updates (will be folded, then later cleared).
	trig1 := TaskTrigger{Source: "console", Event: "submit", Ref: "ref1", TraceID: "tr1"}
	if err := consoleStore.UpsertWithTrigger(TaskInfo{
		ID: "task_clear_me", TopicID: liveTopic.ID, Status: TaskQueued, Task: "first question", CreatedAt: base,
	}, trig1, ""); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpdateWithTrigger("task_clear_me", trig1, func(info *TaskInfo) { info.Status = TaskRunning }); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpdateWithTrigger("task_clear_me", trig1, func(info *TaskInfo) {
		info.Status = TaskDone
		info.Result = map[string]any{"final": map[string]any{"output": "first answer"}}
	}); err != nil {
		t.Fatal(err)
	}

	// Task 2: finishes, will be replaced by edit-and-resend (task_edited).
	trig2 := TaskTrigger{Source: "console", Event: "submit", Ref: "ref2", TraceID: "tr2"}
	if err := consoleStore.UpsertWithTrigger(TaskInfo{
		ID: "task_typo", TopicID: liveTopic.ID, Status: TaskQueued, Task: "typo question", CreatedAt: base.Add(time.Minute),
	}, trig2, ""); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpdateWithTrigger("task_typo", trig2, func(info *TaskInfo) {
		info.Status = TaskDone
		info.Result = map[string]any{"final": map[string]any{"output": "typo answer"}}
	}); err != nil {
		t.Fatal(err)
	}

	// Deleted topic: create and populate BEFORE taking snapshotBeforeTombstones.
	doomedTopic, err := consoleStore.CreateTopic("Doomed Topic")
	if err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpsertWithTrigger(TaskInfo{
		ID: "task_doomed", TopicID: doomedTopic.ID, Status: TaskQueued, Task: "doomed prompt", CreatedAt: base.Add(2 * time.Minute),
	}, trig1, ""); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpdateWithTrigger("task_doomed", trig1, func(info *TaskInfo) {
		info.Status = TaskDone
		info.Result = map[string]any{"final": map[string]any{"output": "doomed answer"}}
	}); err != nil {
		t.Fatal(err)
	}

	// Capture snapshot #1: BEFORE any tombstone (task_typo, task_clear_me, doomedTopic all alive).
	snapBeforeDir := filepath.Join(t.TempDir(), "snap_before")
	if _, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: snapBeforeDir, JournalDir: journalDir, Persist: true, SkipRecovery: true,
	}); err != nil {
		t.Fatalf("capture snapBefore: %v", err)
	}

	// Tombstone #1: edit-and-resend replaces task_typo with task_edited.
	trig3 := TaskTrigger{Source: "console", Event: "edit", Ref: "ref3", TraceID: "tr3"}
	if _, err := consoleStore.ReplaceTopicTasks("task_typo", TaskInfo{
		ID: "task_edited", TopicID: liveTopic.ID, Status: TaskQueued, Task: "corrected question", CreatedAt: base.Add(3 * time.Minute),
	}, trig3); err != nil {
		t.Fatalf("ReplaceTopicTasks() error = %v", err)
	}
	if err := consoleStore.UpdateWithTrigger("task_edited", trig3, func(info *TaskInfo) { info.Status = TaskRunning }); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpdateWithTrigger("task_edited", trig3, func(info *TaskInfo) {
		info.Status = TaskDone
		info.Result = map[string]any{"final": map[string]any{"output": "corrected answer"}}
	}); err != nil {
		t.Fatal(err)
	}

	// Capture snapshot #2: BETWEEN tombstones (after edit-and-resend, before /clear and topic delete).
	snapBetweenDir := filepath.Join(t.TempDir(), "snap_between")
	if _, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: snapBetweenDir, JournalDir: journalDir, Persist: true, SkipRecovery: true,
	}); err != nil {
		t.Fatalf("capture snapBetween: %v", err)
	}

	// Tombstone #2: /clear keeps task_keep and drops task_clear_me AND task_edited (chained task_replace!).
	trigKeep := TaskTrigger{Source: "console", Event: "clear", Ref: "ref_keep", TraceID: "tr_keep"}
	if err := consoleStore.UpsertWithTrigger(TaskInfo{
		ID: "task_keep", TopicID: liveTopic.ID, Status: TaskQueued, Task: "/clear", CreatedAt: base.Add(4 * time.Minute),
	}, trigKeep, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleStore.ClearTopicTasks("task_keep"); err != nil {
		t.Fatalf("ClearTopicTasks() error = %v", err)
	}
	if err := consoleStore.UpdateWithTrigger("task_keep", trigKeep, func(info *TaskInfo) { info.Status = TaskRunning }); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpdateWithTrigger("task_keep", trigKeep, func(info *TaskInfo) {
		info.Status = TaskDone
		info.Result = map[string]any{"final": map[string]any{"output": "topic cleared"}}
	}); err != nil {
		t.Fatal(err)
	}

	// Tombstone #3: delete doomedTopic.
	if deleted, err := consoleStore.DeleteTopic(doomedTopic.ID); err != nil || !deleted {
		t.Fatalf("DeleteTopic() = (%v, %v), want (true, nil)", deleted, err)
	}

	// Capture snapshot #3: AFTER all tombstones.
	snapAfterDir := filepath.Join(t.TempDir(), "snap_after")
	if _, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: snapAfterDir, JournalDir: journalDir, Persist: true, SkipRecovery: true,
	}); err != nil {
		t.Fatalf("capture snapAfter: %v", err)
	}

	// Also add a FileTaskStore terminal task with intermediate running snapshots.
	tgTrig := TaskTrigger{Source: "telegram", Event: "message", Ref: "tg:99", TraceID: "tg_tr1"}
	if err := tgStore.RecordTaskUpsert(TaskInfo{
		ID: "tg_task_1", Status: TaskQueued, Task: "hello telegram", CreatedAt: base.Add(5 * time.Minute),
	}, tgTrig); err != nil {
		t.Fatal(err)
	}
	if err := tgStore.RecordTaskUpdate("tg_task_1", tgTrig, func(info *TaskInfo) { info.Status = TaskRunning }); err != nil {
		t.Fatal(err)
	}
	if err := tgStore.RecordTaskUpdate("tg_task_1", tgTrig, func(info *TaskInfo) { info.Status = TaskRunning }); err != nil {
		t.Fatal(err)
	}
	if err := tgStore.RecordTaskUpdate("tg_task_1", tgTrig, func(info *TaskInfo) {
		info.Status = TaskDone
		info.Result = map[string]any{"final": map[string]any{"output": "hi back"}}
	}); err != nil {
		t.Fatal(err)
	}

	// Capture pre-compaction FileTaskStore snapshot.
	tgSnapDir := filepath.Join(t.TempDir(), "tg_snap")
	if _, err := NewFileTaskStore(FileTaskStoreOptions{
		RootDir: tgSnapDir, Target: "telegram", Persist: true, JournalDir: journalDir,
	}); err != nil {
		t.Fatalf("capture tgSnap: %v", err)
	}

	// Capture pre-compaction baseline views from full replay (Cursor{}).
	baselineConsole, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "baseline_console"), JournalDir: journalDir, Persist: true, SkipRecovery: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	baselineTG, err := NewFileTaskStore(FileTaskStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "baseline_tg"), Target: "telegram", Persist: true, JournalDir: journalDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Run Journal.Compact.
	journal, err := domainjournal.New(domainjournal.JournalOptions{Dir: journalDir, SyncEachWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	compactRes, err := journal.Compact(context.Background(), domainjournal.CompactOptions{
		Vacuum: sqlitedb.VacuumOptions{Force: true},
	})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if compactRes.TotalDeleted() == 0 {
		t.Fatalf("expected compaction to delete rows, got %#v", compactRes)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}

	// 1. ConsoleFileStore full replay from Cursor{}.
	replayedFull, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "replayed_full"), JournalDir: journalDir, Persist: true, SkipRecovery: true,
	})
	if err != nil {
		t.Fatalf("replayedFull error = %v", err)
	}
	assertConsoleStoreEquivalent(t, "full replay from Cursor{}", replayedFull, baselineConsole, doomedTopic.ID)

	// 2. ConsoleFileStore incremental replay from snapshots before / between / after tombstones.
	for _, tc := range []struct {
		name    string
		snapDir string
	}{
		{"before tombstones", snapBeforeDir},
		{"between tombstones", snapBetweenDir},
		{"after tombstones", snapAfterDir},
	} {
		workDir := filepath.Join(t.TempDir(), tc.name)
		copyProjectionSnapshot(t, tc.snapDir, workDir)
		incStore, err := NewConsoleFileStore(ConsoleFileStoreOptions{
			RootDir: workDir, JournalDir: journalDir, Persist: true, SkipRecovery: true,
		})
		if err != nil {
			t.Fatalf("incremental replay (%s) error = %v", tc.name, err)
		}
		assertConsoleStoreEquivalent(t, "incremental replay "+tc.name, incStore, baselineConsole, doomedTopic.ID)
	}

	// 3. FileTaskStore full replay and incremental replay.
	replayedTGFull, err := NewFileTaskStore(FileTaskStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "replayed_tg_full"), Target: "telegram", Persist: true, JournalDir: journalDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(replayedTGFull.List(TaskListOptions{Limit: 100}), baselineTG.List(TaskListOptions{Limit: 100})) {
		t.Fatalf("FileTaskStore full replay mismatch")
	}
	if gotTrig, ok := replayedTGFull.GetTrigger("tg_task_1"); !ok || gotTrig != tgTrig {
		t.Fatalf("FileTaskStore trigger = (%#v, %v), want (%#v, true)", gotTrig, ok, tgTrig)
	}
	replayedTGInc, err := NewFileTaskStore(FileTaskStoreOptions{
		RootDir: tgSnapDir, Target: "telegram", Persist: true, JournalDir: journalDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(replayedTGInc.List(TaskListOptions{Limit: 100}), baselineTG.List(TaskListOptions{Limit: 100})) {
		t.Fatalf("FileTaskStore incremental replay mismatch")
	}

	// 4. statesnapshot.Take snapshots and restores the compacted journal cleanly.
	snapshotDir := filepath.Join(t.TempDir(), "state_snapshot")
	snapRes, err := statesnapshot.Take(context.Background(), stateDir, snapshotDir, statesnapshot.Options{})
	if err != nil {
		t.Fatalf("statesnapshot.Take() error = %v", err)
	}
	if len(snapRes.Databases) == 0 || snapRes.Databases[0] != "journal" {
		t.Fatalf("statesnapshot databases = %v, want journal included", snapRes.Databases)
	}
	restoredJournalDB := filepath.Join(snapshotDir, "journal", domainjournal.DBFilename)
	if err := sqlitedb.IntegrityCheck(context.Background(), restoredJournalDB); err != nil {
		t.Fatalf("IntegrityCheck(restored journal) error = %v", err)
	}
	restoredConsole, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir:      filepath.Join(t.TempDir(), "restored_console"),
		JournalDir:   filepath.Join(snapshotDir, "journal"),
		Persist:      true,
		SkipRecovery: true,
	})
	if err != nil {
		t.Fatalf("NewConsoleFileStore(restored snapshot) error = %v", err)
	}
	assertConsoleStoreEquivalent(t, "restored snapshot", restoredConsole, baselineConsole, doomedTopic.ID)
}

func TestTwoTargetsSharedTopicIDReplayAfterJournalCompact(t *testing.T) {
	stateDir := t.TempDir()
	journalDir := filepath.Join(stateDir, "journal")
	consoleRoot := filepath.Join(stateDir, "tasks", "console")
	intRoot := filepath.Join(stateDir, "tasks", "integration")

	consoleStore, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir:      consoleRoot,
		Target:       "console",
		JournalDir:   journalDir,
		Persist:      true,
		SkipRecovery: true,
	})
	if err != nil {
		t.Fatalf("NewConsoleFileStore(console) error = %v", err)
	}
	intStore, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir:      intRoot,
		Target:       "integration",
		JournalDir:   journalDir,
		Persist:      true,
		SkipRecovery: true,
	})
	if err != nil {
		t.Fatalf("NewConsoleFileStore(integration) error = %v", err)
	}

	base := time.Date(2026, 10, 6, 10, 0, 0, 0, time.UTC)
	sharedTopicA := "shared_topic_a"
	sharedTopicB := "shared_topic_b"
	cronTopicID := CronTopicID("daily")

	// Both targets use the same topic IDs: shared_topic_a, shared_topic_b, _awareness, and _cron_daily.
	cTrig := TaskTrigger{Source: "console", Event: "chat", Ref: "c1", TraceID: "tr_c1"}
	iTrig := TaskTrigger{Source: "integration", Event: "chat", Ref: "i1", TraceID: "tr_i1"}

	if err := consoleStore.UpsertWithTrigger(TaskInfo{
		ID: "c_a_1", TopicID: sharedTopicA, Status: TaskDone, Task: "console topic A", CreatedAt: base,
		Result: map[string]any{"final": map[string]any{"output": "console A out"}},
	}, cTrig, "Console Topic A"); err != nil {
		t.Fatal(err)
	}
	if err := intStore.UpsertWithTrigger(TaskInfo{
		ID: "i_a_1", TopicID: sharedTopicA, Status: TaskDone, Task: "integration topic A", CreatedAt: base.Add(time.Second),
		Result: map[string]any{"final": map[string]any{"output": "integration A out"}},
	}, iTrig, "Integration Topic A"); err != nil {
		t.Fatal(err)
	}

	// Both targets update metadata on sharedTopicB and _cron_daily; console's updates are newer than integration's.
	if err := intStore.UpsertWithTrigger(TaskInfo{
		ID: "i_b_1", TopicID: sharedTopicB, Status: TaskDone, Task: "integration topic B", CreatedAt: base.Add(2 * time.Second),
		Result: map[string]any{"final": map[string]any{"output": "integration B ok"}},
	}, iTrig, "Integration B"); err != nil {
		t.Fatal(err)
	}
	if err := intStore.SetTopicTitle(sharedTopicB, "Integration B v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := intStore.SetTopicTags(sharedTopicB, []string{"int-tag"}); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpsertWithTrigger(TaskInfo{
		ID: "c_b_1", TopicID: sharedTopicB, Status: TaskDone, Task: "console topic B", CreatedAt: base.Add(3 * time.Second),
		Result: map[string]any{"final": map[string]any{"output": "console B ok"}},
	}, cTrig, "Console B"); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.SetTopicTitle(sharedTopicB, "Console B v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleStore.SetTopicTags(sharedTopicB, []string{"console-tag"}); err != nil {
		t.Fatal(err)
	}

	// Shared reserved topic _cron_daily: both targets update metadata (tags/title) and keep it live.
	if err := intStore.UpsertWithTrigger(TaskInfo{
		ID: "i_cron_1", TopicID: cronTopicID, Status: TaskDone, Task: "integration daily job", CreatedAt: base.Add(4 * time.Second),
		Result: map[string]any{"final": map[string]any{"output": "integration daily ok"}},
	}, iTrig, "Integration Cron"); err != nil {
		t.Fatal(err)
	}
	if _, err := intStore.SetTopicTags(cronTopicID, []string{"int-cron"}); err != nil {
		t.Fatal(err)
	}
	if err := consoleStore.UpsertWithTrigger(TaskInfo{
		ID: "c_cron_1", TopicID: cronTopicID, Status: TaskDone, Task: "console daily job", CreatedAt: base.Add(5 * time.Second),
		Result: map[string]any{"final": map[string]any{"output": "console daily ok"}},
	}, cTrig, "Console Cron"); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleStore.SetTopicTags(cronTopicID, []string{"console-cron"}); err != nil {
		t.Fatal(err)
	}

	// Console deletes sharedTopicA; integration keeps sharedTopicA alive.
	if deleted, err := consoleStore.DeleteTopic(sharedTopicA); err != nil || !deleted {
		t.Fatalf("consoleStore.DeleteTopic(%s) = (%v, %v), want (true, nil)", sharedTopicA, deleted, err)
	}
	// Integration deletes sharedTopicB; console keeps sharedTopicB alive.
	if deleted, err := intStore.DeleteTopic(sharedTopicB); err != nil || !deleted {
		t.Fatalf("intStore.DeleteTopic(%s) = (%v, %v), want (true, nil)", sharedTopicB, deleted, err)
	}

	// Capture pre-compaction baselines for both targets from full replay.
	baselineConsole, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "base_console"), Target: "console", JournalDir: journalDir, Persist: true, SkipRecovery: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	baselineInt, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "base_int"), Target: "integration", JournalDir: journalDir, Persist: true, SkipRecovery: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Compact the shared journal.
	journal, err := domainjournal.New(domainjournal.JournalOptions{Dir: journalDir, SyncEachWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	compactRes, err := journal.Compact(context.Background(), domainjournal.CompactOptions{})
	if err != nil {
		t.Fatalf("Compact() error = %v", err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}

	wantDeleted := []domainjournal.DeletedTopic{
		{Target: "console", TopicID: sharedTopicA},
		{Target: "integration", TopicID: sharedTopicB},
	}
	if !reflect.DeepEqual(compactRes.DeletedTopicIDs, wantDeleted) {
		t.Fatalf("DeletedTopicIDs = %#v, want %#v", compactRes.DeletedTopicIDs, wantDeleted)
	}

	// Replay both targets from Cursor{} and assert each matches its pre-compaction baseline exactly.
	replayedConsole, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "rep_console"), Target: "console", JournalDir: journalDir, Persist: true, SkipRecovery: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertConsoleStoreEquivalent(t, "console two-target full replay", replayedConsole, baselineConsole, sharedTopicA)
	if topic, ok := replayedConsole.GetTopic(sharedTopicB); !ok || topic.DeletedAt != nil || topic.Title != "Console B v1" || !reflect.DeepEqual(topic.Tags, []string{"console-tag"}) {
		t.Fatalf("console %s after compaction = (%#v, %v), want live topic with Console B v1 / [console-tag]", sharedTopicB, topic, ok)
	}
	if topic, ok := replayedConsole.GetTopic(cronTopicID); !ok || !reflect.DeepEqual(topic.Tags, []string{"console-cron"}) {
		t.Fatalf("console %s after compaction = (%#v, %v), want [console-cron]", cronTopicID, topic, ok)
	}

	replayedInt, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir: filepath.Join(t.TempDir(), "rep_int"), Target: "integration", JournalDir: journalDir, Persist: true, SkipRecovery: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertConsoleStoreEquivalent(t, "integration two-target full replay", replayedInt, baselineInt, sharedTopicB)
	if topic, ok := replayedInt.GetTopic(sharedTopicA); !ok || topic.DeletedAt != nil {
		t.Fatalf("integration %s after compaction = (%#v, %v), want live topic", sharedTopicA, topic, ok)
	}
	if tasks := replayedInt.List(TaskListOptions{Limit: 10, TopicID: sharedTopicA}); len(tasks) != 1 || tasks[0].ID != "i_a_1" {
		t.Fatalf("integration %s tasks after compaction = %#v, want [i_a_1]", sharedTopicA, tasks)
	}
	if topic, ok := replayedInt.GetTopic(cronTopicID); !ok || !reflect.DeepEqual(topic.Tags, []string{"int-cron"}) {
		t.Fatalf("integration %s after compaction = (%#v, %v), want [int-cron]", cronTopicID, topic, ok)
	}
}
