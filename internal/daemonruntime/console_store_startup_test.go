package daemonruntime

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

func TestConsoleFileStoreCleanLoadSkipsRewritingProjections(t *testing.T) {
	root := t.TempDir()
	storeRoot := filepath.Join(root, "tasks", "console")
	journalDir := filepath.Join(root, "journal")
	topicsProj := filepath.Join(root, "stats", "topics_projection.json")

	store, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir:              storeRoot,
		Persist:              true,
		JournalDir:           journalDir,
		TopicsProjectionPath: topicsProj,
	})
	if err != nil {
		t.Fatalf("initial NewConsoleFileStore() error = %v", err)
	}
	topic, err := store.CreateNamedTopic("Startup topic")
	if err != nil {
		t.Fatalf("CreateNamedTopic() error = %v", err)
	}
	now := time.Now().UTC()
	if err := store.UpsertWithTrigger(TaskInfo{
		ID:        "task_clean_1",
		TopicID:   topic.ID,
		Status:    TaskDone,
		Task:      "hello",
		CreatedAt: now,
	}, TaskTrigger{Source: "ui", Event: "submit"}, ""); err != nil {
		t.Fatalf("UpsertWithTrigger() error = %v", err)
	}
	if err := store.FlushSnapshot(); err != nil {
		t.Fatalf("FlushSnapshot() error = %v", err)
	}
	if err := store.journal.Close(); err != nil {
		t.Fatalf("journal.Close() error = %v", err)
	}

	snapPath := filepath.Join(storeRoot, taskProjectionSnapshotFilename)
	past := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(snapPath, past, past); err != nil {
		t.Fatalf("Chtimes(projection.json) error = %v", err)
	}
	if err := os.Chtimes(topicsProj, past, past); err != nil {
		t.Fatalf("Chtimes(topics_projection.json) error = %v", err)
	}

	reopened, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir:              storeRoot,
		Persist:              true,
		JournalDir:           journalDir,
		TopicsProjectionPath: topicsProj,
	})
	if err != nil {
		t.Fatalf("reopen NewConsoleFileStore() error = %v", err)
	}
	defer func() { _ = reopened.journal.Close() }()

	if got, ok := reopened.Get("task_clean_1"); !ok || got.Task != "hello" {
		t.Fatalf("reopened Get(task_clean_1) = %#v, %v", got, ok)
	}
	snapStat, err := os.Stat(snapPath)
	if err != nil {
		t.Fatalf("Stat(projection.json) error = %v", err)
	}
	if !snapStat.ModTime().Equal(past) {
		t.Fatalf("clean load rewrote projection.json: mtime = %v, want %v", snapStat.ModTime(), past)
	}
	topicsStat, err := os.Stat(topicsProj)
	if err != nil {
		t.Fatalf("Stat(topics_projection.json) error = %v", err)
	}
	if !topicsStat.ModTime().Equal(past) {
		t.Fatalf("clean load rewrote topics_projection.json: mtime = %v, want %v", topicsStat.ModTime(), past)
	}

	// Appending a new journal record must mark the snapshot dirty on the next load.
	_ = reopened.journal.Close()
	j, err := taskdomain.NewJournal(journalDir)
	if err != nil {
		t.Fatalf("NewJournal() error = %v", err)
	}
	_, err = taskdomain.AppendJournalEvent(j, "console", taskdomain.JournalTypeTaskUpsert, now.Add(time.Second), TaskTrigger{}, &TaskInfo{
		ID:        "task_clean_2",
		TopicID:   topic.ID,
		Status:    TaskDone,
		Task:      "new event",
		CreatedAt: now.Add(time.Second),
	}, nil)
	if err != nil {
		t.Fatalf("AppendJournalEvent() error = %v", err)
	}
	_ = j.Close()

	dirtyLoaded, err := NewConsoleFileStore(ConsoleFileStoreOptions{
		RootDir:              storeRoot,
		Persist:              true,
		JournalDir:           journalDir,
		TopicsProjectionPath: topicsProj,
	})
	if err != nil {
		t.Fatalf("dirty NewConsoleFileStore() error = %v", err)
	}
	defer func() { _ = dirtyLoaded.journal.Close() }()
	snapStatAfter, err := os.Stat(snapPath)
	if err != nil {
		t.Fatalf("Stat(projection.json) error = %v", err)
	}
	if snapStatAfter.ModTime().Equal(past) {
		t.Fatal("dirty load did not rewrite projection.json")
	}
}
