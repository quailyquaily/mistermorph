package daemonruntime

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

func TestConsoleFileStoreTopicsHaveAvatars(t *testing.T) {
	root := t.TempDir()
	open := func() *ConsoleFileStore {
		t.Helper()
		store, err := NewConsoleFileStore(ConsoleFileStoreOptions{RootDir: root, Persist: true, JournalDir: filepath.Join(root, "journal")})
		if err != nil {
			t.Fatalf("NewConsoleFileStore() error = %v", err)
		}
		return store
	}
	store := open()

	named, err := store.CreateNamedTopic("Trip plans")
	if err != nil {
		t.Fatal(err)
	}
	thread, err := store.CreateThreadTopic("Build report", ConsoleSoloTopicID)
	if err != nil {
		t.Fatal(err)
	}
	solo, err := store.EnsureSoloTopic()
	if err != nil {
		t.Fatal(err)
	}
	// A topic a task brings into being: a job's.
	if err := store.UpsertWithTrigger(TaskInfo{
		ID: "run_1", Status: TaskQueued, Task: "backup", CreatedAt: time.Now().UTC(), TopicID: CronTopicID("job_1"),
	}, TaskTrigger{Source: "cron", Event: "cron_fire"}, "Nightly backup"); err != nil {
		t.Fatal(err)
	}
	job, ok := store.GetTopic(CronTopicID("job_1"))
	if !ok {
		t.Fatal("the job's topic is missing")
	}

	avatars := map[string]TopicAvatar{}
	names := map[string]string{}
	for _, topic := range []TopicInfo{named, thread, solo, *job} {
		if !taskdomain.ValidTopicAvatar(topic.Avatar) {
			t.Fatalf("topic %s avatar = %+v", topic.ID, topic.Avatar)
		}
		name := topic.Avatar.Prefix + " " + topic.Avatar.Core
		if other, taken := names[name]; taken {
			t.Fatalf("topics %s and %s are both %q", other, topic.ID, name)
		}
		names[name] = topic.ID
		avatars[topic.ID] = *topic.Avatar
	}

	// Recorded: the same after a reload, not derived again.
	reloaded := open()
	for id, want := range avatars {
		got, ok := reloaded.GetTopic(id)
		if !ok || got.Avatar == nil || !taskdomain.SameTopicAvatar(*got.Avatar, want) {
			t.Fatalf("reloaded topic %s avatar = %+v, want %+v", id, got, want)
		}
	}
}

func TestNormalizeTopicInfoDerivesAMissingAvatar(t *testing.T) {
	legacy := normalizeTopicInfo(TopicInfo{ID: "01a23062-7bb8-7411-b1d2-8d74ed5064d7", Title: "From before avatars"})
	want := taskdomain.DerivedTopicAvatar(legacy.ID)
	if legacy.Avatar == nil || !taskdomain.SameTopicAvatar(*legacy.Avatar, want) {
		t.Fatalf("legacy topic avatar = %+v, want the derived %+v", legacy.Avatar, want)
	}
	// Normalized again (as every save does), it keeps it.
	if again := normalizeTopicInfo(legacy); !taskdomain.SameTopicAvatar(*again.Avatar, want) {
		t.Fatalf("normalized again = %+v", again.Avatar)
	}
}

func TestConsoleFileStoreDrawsAvatarsFromTheConfiguredSet(t *testing.T) {
	set := "scientists"
	store, err := NewConsoleFileStore(ConsoleFileStoreOptions{RootDir: t.TempDir(), AvatarNameSet: func() string { return set }})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.CreateNamedTopic("One")
	if err != nil {
		t.Fatal(err)
	}
	if first.Avatar == nil || first.Avatar.NameSet != "scientists" || first.Avatar.Prefix != "" {
		t.Fatalf("avatar = %+v, want a scientist", first.Avatar)
	}
	// Read as each topic comes into being: a change names the next one, and leaves the first.
	set = "musicians"
	second, err := store.CreateNamedTopic("Two")
	if err != nil {
		t.Fatal(err)
	}
	if second.Avatar.NameSet != "musicians" {
		t.Fatalf("second avatar = %+v, want a musician", second.Avatar)
	}
	if got, _ := store.GetTopic(first.ID); got.Avatar.NameSet != "scientists" {
		t.Fatalf("first avatar renamed: %+v", got.Avatar)
	}
}
