package daemonruntime

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSoloTopicIsMadeOnceAndKept(t *testing.T) {
	root := t.TempDir()
	opts := ConsoleFileStoreOptions{RootDir: root, JournalDir: filepath.Join(root, "journal"), Persist: true}
	store, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetTopic(ConsoleSoloTopicID); ok {
		t.Fatal("Solo exists before its first use")
	}
	first, err := store.EnsureSoloTopic()
	if err != nil || first.ID != ConsoleSoloTopicID || first.Title != ConsoleSoloTopicTitle {
		t.Fatalf("EnsureSoloTopic() = %+v, %v", first, err)
	}
	again, err := store.EnsureSoloTopic()
	if err != nil || again.CreatedAt != first.CreatedAt {
		t.Fatalf("second EnsureSoloTopic() = %+v, %v", again, err)
	}
	if deleted, err := store.DeleteTopic(ConsoleSoloTopicID); deleted || err != nil {
		t.Fatalf("DeleteTopic(Solo) = %v, %v", deleted, err)
	}
	if _, err := store.RenameTopic(ConsoleSoloTopicID, "Mine"); err == nil {
		t.Fatal("Solo was renamed")
	}
	if !IsReservedTopicID(ConsoleSoloTopicID) || TopicRenamable(ConsoleSoloTopicID) || !IsSoloTopicID(" _solo ") {
		t.Fatal("Solo is not reserved")
	}
	thread, err := store.CreateThreadTopic("Build report", ConsoleSoloTopicID)
	if err != nil || !thread.TitleCustomized || thread.StartedFrom != ConsoleSoloTopicID {
		t.Fatalf("CreateThreadTopic() = %+v, %v", thread, err)
	}
	plain, err := store.CreateTopic("Pricing")
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	// Which topics are Solo's threads comes from their stored records.
	var noStore *ConsoleFileStore
	if !reloaded.TopicStartedFromSolo(thread.ID) || !reloaded.TopicStartedFromSolo(" "+thread.ID+" ") ||
		reloaded.TopicStartedFromSolo(plain.ID) || reloaded.TopicStartedFromSolo(ConsoleSoloTopicID) ||
		reloaded.TopicStartedFromSolo("missing") || reloaded.TopicStartedFromSolo("") || noStore.TopicStartedFromSolo(thread.ID) {
		t.Fatal("TopicStartedFromSolo is wrong about a topic")
	}
	solo, ok := reloaded.GetTopic(ConsoleSoloTopicID)
	if !ok || solo.Title != ConsoleSoloTopicTitle || solo.DeletedAt != nil {
		t.Fatalf("reloaded Solo = %+v", solo)
	}
	got, _ := reloaded.GetTopic(thread.ID)
	if got.StartedFrom != ConsoleSoloTopicID || got.Title != "Build report" {
		t.Fatalf("reloaded thread = %+v", got)
	}
	topics := 0
	for _, topic := range reloaded.ListTopicsPage(TopicListOptions{Limit: 10}) {
		if topic.ID == ConsoleSoloTopicID {
			topics++
		}
	}
	if topics != 1 {
		t.Fatalf("Solo listed %d times", topics)
	}
}

func TestSoloRecordIDsAndStates(t *testing.T) {
	if SoloThreadTaskIDFromCard(SoloThreadCardID("t1")) != "t1" || SoloThreadTaskIDFromCard(SoloThreadSummaryID("t1")) != "" {
		t.Fatal("card ids")
	}
	for status, want := range map[TaskStatus]string{
		TaskQueued: SoloThreadRunning, TaskRunning: SoloThreadRunning, TaskPending: SoloThreadWaiting,
		TaskDone: SoloThreadDone, TaskFailed: SoloThreadFailed, TaskCanceled: SoloThreadCanceled,
	} {
		if got := SoloThreadStateOf(status); got != want {
			t.Fatalf("SoloThreadStateOf(%s) = %s, want %s", status, got, want)
		}
	}
	if SoloThreadStateEnded(SoloThreadWaiting) || !SoloThreadStateEnded(SoloThreadCanceled) {
		t.Fatal("ended states")
	}
}

// An edit in Solo drops the edited message and the later messages, but not the cards and
// summaries of the work threads: the threads run on, and their cards are the way to them.
func TestSoloEditKeepsWorkThreadRecords(t *testing.T) {
	root := t.TempDir()
	store, err := NewConsoleFileStore(ConsoleFileStoreOptions{RootDir: root, JournalDir: filepath.Join(root, "journal"), Persist: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureSoloTopic(); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-time.Hour)
	put := func(topicID, id, text string, minute int) {
		t.Helper()
		at := start.Add(time.Duration(minute) * time.Minute)
		if err := store.Upsert(TaskInfo{ID: id, TopicID: topicID, Task: text, Status: TaskDone, CreatedAt: at, FinishedAt: &at}); err != nil {
			t.Fatal(err)
		}
	}
	put(ConsoleSoloTopicID, "m0", "hello", 0)
	put(ConsoleSoloTopicID, "m1", "migrate the db", 1)
	put(ConsoleSoloTopicID, SoloThreadCardID("th1"), "", 2)
	put(ConsoleSoloTopicID, SoloThreadSummaryID("th1"), "", 3)
	put(ConsoleSoloTopicID, "m2", "thanks", 4)

	now := time.Now().UTC()
	removed, err := store.ReplaceTopicTasks("m1", TaskInfo{ID: "m1b", TopicID: ConsoleSoloTopicID, Task: "migrate the test db", Status: TaskQueued, CreatedAt: now}, TaskTrigger{Source: "ui", Event: "chat_edit"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(removed, ",") != "m2,m1" {
		t.Fatalf("removed = %v", removed)
	}
	for _, id := range []string{"m0", SoloThreadCardID("th1"), SoloThreadSummaryID("th1"), "m1b"} {
		if _, ok := store.Get(id); !ok {
			t.Fatalf("%s is gone", id)
		}
	}
	// An ordinary topic also keeps work thread cards and summaries on edit and clear, while
	// dropping regular tasks.
	topic, err := store.CreateTopic("Other")
	if err != nil {
		t.Fatal(err)
	}
	put(topic.ID, "o1", "first", 10)
	put(topic.ID, SoloThreadCardID("x"), "", 11)
	put(topic.ID, SoloThreadSummaryID("x"), "", 12)
	put(topic.ID, "o2", "later", 13)
	removed, err = store.ReplaceTopicTasks("o1", TaskInfo{ID: "o1b", TopicID: topic.ID, Task: "first again", Status: TaskQueued, CreatedAt: now}, TaskTrigger{Source: "ui", Event: "chat_edit"})
	if err != nil || strings.Join(removed, ",") != "o2,o1" {
		t.Fatalf("ordinary replace removed = %v, %v", removed, err)
	}
	for _, id := range []string{SoloThreadCardID("x"), SoloThreadSummaryID("x"), "o1b"} {
		if _, ok := store.Get(id); !ok {
			t.Fatalf("ordinary topic %s is gone after replace", id)
		}
	}
	// Mark o1b done, then clear with a new command task: regular finished tasks go, thread records stay.
	if err := store.Update("o1b", func(info *TaskInfo) { info.Status = TaskDone; info.FinishedAt = &now }); err != nil {
		t.Fatal(err)
	}
	put(topic.ID, "o_clear", "/clear", 20)
	cleared, err := store.ClearTopicTasks("o_clear")
	if err != nil || strings.Join(cleared, ",") != "o1b" {
		t.Fatalf("ordinary clear removed = %v, %v", cleared, err)
	}
	for _, id := range []string{SoloThreadCardID("x"), SoloThreadSummaryID("x"), "o_clear"} {
		if _, ok := store.Get(id); !ok {
			t.Fatalf("ordinary topic %s is gone after clear", id)
		}
	}
	// The kept records survive a reload of the journal too.
	reloaded, err := NewConsoleFileStore(ConsoleFileStoreOptions{RootDir: root, JournalDir: filepath.Join(root, "journal"), Persist: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{SoloThreadCardID("th1"), SoloThreadCardID("x"), SoloThreadSummaryID("x")} {
		if _, ok := reloaded.Get(id); !ok {
			t.Fatalf("%s is gone after a reload", id)
		}
	}
	if _, ok := reloaded.Get("m2"); ok {
		t.Fatal("m2 is back after a reload")
	}
	if _, ok := reloaded.Get("o1b"); ok {
		t.Fatal("o1b is back after a reload")
	}
}

func TestThreadTopicModelProfilePersistsAcrossReopen(t *testing.T) {
	root := t.TempDir()
	opts := ConsoleFileStoreOptions{RootDir: root, JournalDir: filepath.Join(root, "journal"), Persist: true}
	store, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	thread, err := store.CreateThreadTopicWithModelProfile("Cheap audit", ConsoleSoloTopicID, "", " cheap ")
	if err != nil {
		t.Fatal(err)
	}
	if thread.ModelProfile != "cheap" {
		t.Fatalf("created ModelProfile = %q, want cheap", thread.ModelProfile)
	}
	// Updating the topic (e.g. rename) keeps its assigned model profile.
	renamed, err := store.RenameTopic(thread.ID, "Cheaper audit")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.ModelProfile != "cheap" {
		t.Fatalf("renamed ModelProfile = %q, want cheap", renamed.ModelProfile)
	}
	reloaded, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.GetTopic(thread.ID)
	if !ok || got.ModelProfile != "cheap" || got.StartedFrom != ConsoleSoloTopicID {
		t.Fatalf("reloaded thread = %+v, want ModelProfile=cheap", got)
	}
}

func TestWorkThreadOriginValidationAndPredicates(t *testing.T) {
	root := t.TempDir()
	opts := ConsoleFileStoreOptions{RootDir: root, JournalDir: filepath.Join(root, "journal"), Persist: true}
	store, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := store.CreateNamedTopic("Project planning")
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := store.CreateNamedTopic("Old topic")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteTopic(deleted.ID); err != nil {
		t.Fatal(err)
	}

	// Valid origins: Solo, default, and an existing non-deleted ordinary topic.
	soloThread, err := store.CreateThreadTopic("From Solo", ConsoleSoloTopicID)
	if err != nil || soloThread.StartedFrom != ConsoleSoloTopicID {
		t.Fatalf("CreateThreadTopic(Solo) = %+v, %v", soloThread, err)
	}
	ordinaryThread, err := store.CreateThreadTopic("From Ordinary", ordinary.ID)
	if err != nil || ordinaryThread.StartedFrom != ordinary.ID {
		t.Fatalf("CreateThreadTopic(ordinary) = %+v, %v", ordinaryThread, err)
	}
	defaultThread, err := store.CreateThreadTopic("From Default", ConsoleDefaultTopicID)
	if err != nil || defaultThread.StartedFrom != ConsoleDefaultTopicID {
		t.Fatalf("CreateThreadTopic(default) = %+v, %v", defaultThread, err)
	}
	ordinaryCoder, err := store.CreateCoderTopic("Coder From Ordinary", ordinary.ID, "", TopicCoder{Backend: "codex"})
	if err != nil || ordinaryCoder.StartedFrom != ordinary.ID {
		t.Fatalf("CreateCoderTopic(ordinary) = %+v, %v", ordinaryCoder, err)
	}

	// Predicates: TopicIsWorkThread matches any non-empty StartedFrom; TopicStartedFromSolo only "_solo".
	var noStore *ConsoleFileStore
	for _, id := range []string{soloThread.ID, ordinaryThread.ID, defaultThread.ID, ordinaryCoder.ID} {
		if !store.TopicIsWorkThread(id) {
			t.Fatalf("TopicIsWorkThread(%s) = false, want true", id)
		}
	}
	for _, id := range []string{ordinary.ID, ConsoleSoloTopicID, ConsoleDefaultTopicID, "missing", ""} {
		if store.TopicIsWorkThread(id) {
			t.Fatalf("TopicIsWorkThread(%s) = true, want false", id)
		}
	}
	if noStore.TopicIsWorkThread(ordinaryThread.ID) {
		t.Fatal("nil store TopicIsWorkThread = true")
	}
	if !store.TopicStartedFromSolo(soloThread.ID) || store.TopicStartedFromSolo(ordinaryThread.ID) || store.TopicStartedFromSolo(defaultThread.ID) {
		t.Fatal("TopicStartedFromSolo must match Solo-started threads alone")
	}

	// Invalid origins for both CreateThreadTopic and CreateCoderTopic (no chains, no missing/deleted/system origins).
	invalidOrigins := map[string]string{
		"missing":         "does-not-exist",
		"deleted":         deleted.ID,
		"solo thread":     soloThread.ID,
		"ordinary thread": ordinaryThread.ID,
		"awareness":       ConsoleAwarenessTopicID,
		"cron":            CronTopicID("job-1"),
		"agentlink":       AgentLinkTopicID("peer-1"),
	}
	for name, origin := range invalidOrigins {
		if _, err := store.CreateThreadTopic("Bad", origin); err == nil {
			t.Fatalf("CreateThreadTopic(%s=%q) succeeded, want error", name, origin)
		}
		if _, err := store.CreateCoderTopic("Bad", origin, "", TopicCoder{Backend: "codex"}); err == nil {
			t.Fatalf("CreateCoderTopic(%s=%q) succeeded, want error", name, origin)
		}
	}
	if _, err := store.CreateThreadTopic("Empty", ""); err == nil {
		t.Fatal("CreateThreadTopic('') succeeded, want error")
	}
	// SoloThread.OriginTopic defaults empty to Solo for legacy records.
	if got := (SoloThread{}).OriginTopic(); got != ConsoleSoloTopicID {
		t.Fatalf("empty SoloThread.OriginTopic() = %q, want %q", got, ConsoleSoloTopicID)
	}
	if got := (SoloThread{OriginTopicID: ordinary.ID}).OriginTopic(); got != ordinary.ID {
		t.Fatalf("SoloThread.OriginTopic() = %q, want %q", got, ordinary.ID)
	}
}
