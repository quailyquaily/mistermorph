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

// With the avatars on a role set, a topic's avatar takes a role in place of a name: the one it is
// given, or the set's first when nobody chose (a topic a schedule, a webhook, a neighbor or a
// person starts). Two with one role at work at one time are told apart.
func TestConsoleFileStoreAvatarsTakeRoles(t *testing.T) {
	root := t.TempDir()
	roles := &taskdomain.AvatarRoleSet{ID: "engineering", Roles: []taskdomain.AvatarRole{{ID: "lead", Name: "Lead"}, {ID: "builder", Name: "Builder"}}}
	open := func() *ConsoleFileStore {
		t.Helper()
		store, err := NewConsoleFileStore(ConsoleFileStoreOptions{
			RootDir: root, Persist: true, JournalDir: filepath.Join(root, "journal"),
			AvatarNameSet: func() string { return "scientists" },
			AvatarRoles:   func() *taskdomain.AvatarRoleSet { return roles },
		})
		if err != nil {
			t.Fatalf("NewConsoleFileStore() error = %v", err)
		}
		return store
	}
	store := open()
	work := func(topicID, taskID string) {
		t.Helper()
		if err := store.UpsertWithTrigger(TaskInfo{ID: taskID, Status: TaskRunning, Task: "work", CreatedAt: time.Now().UTC(), TopicID: topicID},
			TaskTrigger{Source: "ui", Event: SoloThreadTriggerEvent}, ""); err != nil {
			t.Fatal(err)
		}
	}
	thread := func(role string) TopicInfo {
		t.Helper()
		topic, err := store.CreateThreadTopicWithRole("Thread", ConsoleSoloTopicID, role)
		if err != nil {
			t.Fatal(err)
		}
		return topic
	}

	first := thread("builder")
	if a := first.Avatar; a == nil || a.RoleSet != "engineering" || a.Role != "builder" || a.Name != "Builder" || !a.RoleGiven || a.NameSet != "" || a.NameIndex != nil || a.Prefix != "" ||
		!taskdomain.ValidTopicAvatar(a) || a.ProfileImageIndex < 0 || a.ProfileImageIndex >= taskdomain.AvatarProfileImageCount {
		t.Fatalf("first avatar = %+v", first.Avatar)
	}
	// Nobody else is at work as Builder yet: an idle topic's name is not held.
	if second := thread("builder"); second.Avatar.Name != "Builder" {
		t.Fatalf("second avatar while the first is idle = %+v", second.Avatar)
	}
	work(first.ID, "task_1")
	second := thread("builder")
	if second.Avatar.Name != "Builder-2" || second.Avatar.Role != "builder" || !second.Avatar.RoleGiven {
		t.Fatalf("second avatar = %+v", second.Avatar)
	}
	work(second.ID, "task_2")
	if third := thread("builder"); third.Avatar.Name != "Builder-3" {
		t.Fatalf("third avatar = %+v", third.Avatar)
	}
	if lead := thread("lead"); lead.Avatar.Name != "Lead" || lead.Avatar.Role != "lead" || !lead.Avatar.RoleGiven {
		t.Fatalf("lead avatar = %+v", lead.Avatar)
	}
	explicitOpt, err := store.CreateTopicWithOptions(TopicCreateOptions{
		Title:     "Explicit Role Topic",
		RoleSetID: "plugin:legion",
		Role:      &taskdomain.AvatarRole{ID: "inspector", Name: "Inspector"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if explicitOpt.Avatar == nil || !explicitOpt.Avatar.RoleGiven || explicitOpt.Avatar.RoleSet != "plugin:legion" {
		t.Fatalf("explicit CreateTopicWithOptions avatar = %+v", explicitOpt.Avatar)
	}
	unassignedOpt, err := store.CreateTopicWithOptions(TopicCreateOptions{
		Title: "Unassigned Options Topic",
	})
	if err != nil {
		t.Fatal(err)
	}
	if unassignedOpt.Avatar == nil || unassignedOpt.Avatar.Role != "lead" || unassignedOpt.Avatar.RoleGiven {
		t.Fatalf("unassigned CreateTopicWithOptions avatar = %+v", unassignedOpt.Avatar)
	}

	// Nobody chose: a named topic, and a topic a job's run brings into being, take the first role without RoleGiven.
	named, err := store.CreateNamedTopic("Trip plans")
	if err != nil {
		t.Fatal(err)
	}
	if named.Avatar.Role != "lead" || named.Avatar.Name != "Lead" || named.Avatar.RoleGiven {
		t.Fatalf("named topic avatar = %+v", named.Avatar)
	}
	if err := store.UpsertWithTrigger(TaskInfo{ID: "run_1", Status: TaskQueued, Task: "backup", CreatedAt: time.Now().UTC(), TopicID: CronTopicID("job_1")},
		TaskTrigger{Source: "cron", Event: "cron_fire"}, "Nightly backup"); err != nil {
		t.Fatal(err)
	}
	job, ok := store.GetTopic(CronTopicID("job_1"))
	if !ok || job.Avatar == nil || job.Avatar.Role != "lead" || job.Avatar.RoleSet != "engineering" || job.Avatar.RoleGiven {
		t.Fatalf("job topic avatar = %+v", job)
	}
	// An ID the set does not have gives the first role too, and does not count as an explicit role match.
	if odd := thread("painter"); odd.Avatar.Role != "lead" || odd.Avatar.RoleGiven {
		t.Fatalf("avatar for an unknown role = %+v", odd.Avatar)
	}

	// Editing or deleting the set changes nothing a past avatar shows, and the record (including RoleGiven) survives a
	// reload; with no role set, new avatars are named from the name set again.
	roles = nil
	store = open()
	if got, ok := store.GetTopic(second.ID); !ok || got.Avatar == nil || got.Avatar.Name != "Builder-2" || got.Avatar.Role != "builder" || got.Avatar.RoleSet != "engineering" || !got.Avatar.RoleGiven {
		t.Fatalf("reloaded avatar = %+v", got)
	}
	if gotNamed, ok := store.GetTopic(named.ID); !ok || gotNamed.Avatar == nil || gotNamed.Avatar.RoleGiven {
		t.Fatalf("reloaded unassigned named avatar = %+v", gotNamed)
	}
	if gotExplicit, ok := store.GetTopic(explicitOpt.ID); !ok || gotExplicit.Avatar == nil || !gotExplicit.Avatar.RoleGiven {
		t.Fatalf("reloaded explicit options avatar = %+v", gotExplicit)
	}
	plain, err := store.CreateThreadTopicWithRole("Plain", ConsoleSoloTopicID, "builder")
	if err != nil {
		t.Fatal(err)
	}
	if plain.Avatar.Role != "" || plain.Avatar.Name != "" || plain.Avatar.NameSet != "scientists" || plain.Avatar.NameIndex == nil {
		t.Fatalf("avatar without a role set = %+v", plain.Avatar)
	}
	// A set without roles is no role set.
	roles = &taskdomain.AvatarRoleSet{ID: "empty"}
	if topic, err := store.CreateNamedTopic("Empty"); err != nil || topic.Avatar.Role != "" || topic.Avatar.NameSet != "scientists" {
		t.Fatalf("avatar on an empty set = %+v, %v", topic.Avatar, err)
	}
}
