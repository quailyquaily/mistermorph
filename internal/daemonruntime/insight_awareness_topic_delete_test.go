package daemonruntime

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

// The Awareness topic ("_awareness") is where every heartbeat and /poke run records its task
// (internal/channelruntime/awareness/run.go, recordAwarenessTaskStart, which fails the run when
// the record cannot be written). Like the other topics the runtime writes to on its own (an Agent
// Link agent's, a TODO item's, Solo), DeleteTopic refuses it: a deleted topic refuses every new
// task. So after DELETE /topics/_awareness awareness runs are recorded as before, also after a
// restart.
func TestInsight_AwarenessTopicDeleteBlocksLaterRuns(t *testing.T) {
	root := t.TempDir()
	opts := ConsoleFileStoreOptions{RootDir: filepath.Join(root, "console"), JournalDir: filepath.Join(root, "journal"), Persist: true}
	store, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	trigger := TaskTrigger{Source: "heartbeat", Event: "heartbeat_tick"}
	now := time.Now().UTC()
	if err := store.UpsertWithTrigger(TaskInfo{ID: "hb-1", Status: TaskDone, Task: "Run heartbeat checklist.", CreatedAt: now, TopicID: ConsoleAwarenessTopicID},
		trigger, ConsoleAwarenessTopicTitle); err != nil {
		t.Fatalf("first heartbeat record: %v", err)
	}

	// What DELETE /topics/_awareness does (server_routes_tasks.go -> TopicDeleter.DeleteTopic).
	deleted, err := store.DeleteTopic(ConsoleAwarenessTopicID)
	if err != nil {
		t.Fatalf("DeleteTopic: %v", err)
	}
	t.Logf("DeleteTopic(%q) = %v", ConsoleAwarenessTopicID, deleted)

	// The next heartbeat records its task as recordAwarenessTaskStart does.
	next := TaskInfo{ID: "hb-2", Status: TaskRunning, Task: "Run heartbeat checklist.", CreatedAt: now.Add(time.Minute), TopicID: ConsoleAwarenessTopicID}
	if err := store.UpsertWithTrigger(next, trigger, ConsoleAwarenessTopicTitle); err != nil {
		t.Errorf("heartbeat after the delete cannot be recorded: %v", err)
	}

	// A restart does not bring the topic back either.
	reopened, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	next.ID = "hb-3"
	next.CreatedAt = now.Add(2 * time.Minute)
	if err := reopened.UpsertWithTrigger(next, trigger, ConsoleAwarenessTopicTitle); err != nil {
		t.Errorf("heartbeat after the delete and a restart cannot be recorded: %v", err)
	}
}

// A store written before DeleteTopic refused the Awareness topic may hold a deleted one. The next
// heartbeat brings it back, and the journal keeps it back over a restart.
func TestInsight_DeletedAwarenessTopicComesBackWithNextRun(t *testing.T) {
	root := t.TempDir()
	opts := ConsoleFileStoreOptions{RootDir: filepath.Join(root, "console"), JournalDir: filepath.Join(root, "journal"), Persist: true}
	store, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	trigger := TaskTrigger{Source: "heartbeat", Event: "heartbeat_tick"}
	now := time.Now().UTC()
	if err := store.UpsertWithTrigger(TaskInfo{ID: "hb-1", Status: TaskDone, Task: "Run heartbeat checklist.", CreatedAt: now, TopicID: ConsoleAwarenessTopicID},
		trigger, ConsoleAwarenessTopicTitle); err != nil {
		t.Fatal(err)
	}

	// The delete as the earlier DeleteTopic journaled it.
	unlock, err := store.lockShared()
	if err != nil {
		t.Fatal(err)
	}
	topic := store.topics[ConsoleAwarenessTopicID]
	topic.DeletedAt = &now
	cursor, err := store.appendTopicEventLocked(taskdomain.JournalTypeTopicDeleted, topic, now, TaskTrigger{})
	if err != nil {
		unlock()
		t.Fatal(err)
	}
	store.topics[ConsoleAwarenessTopicID] = topic
	store.orderedTopicIDs = removeOrderedTopicID(store.orderedTopicIDs, ConsoleAwarenessTopicID)
	store.projectionCursor = cursor
	unlock()
	if got, ok := store.GetTopic(ConsoleAwarenessTopicID); !ok || !topicDeleted(*got) {
		t.Fatal("setup: the Awareness topic is not deleted after the journaled delete")
	}

	next := TaskInfo{ID: "hb-2", Status: TaskRunning, Task: "Run heartbeat checklist.", CreatedAt: now.Add(time.Minute), TopicID: ConsoleAwarenessTopicID}
	if err := store.UpsertWithTrigger(next, trigger, ConsoleAwarenessTopicTitle); err != nil {
		t.Fatalf("heartbeat into a deleted Awareness topic: %v", err)
	}
	if got, ok := store.GetTopic(ConsoleAwarenessTopicID); !ok || topicDeleted(*got) {
		t.Error("the Awareness topic did not come back")
	}
	reopened, err := NewConsoleFileStore(opts)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := reopened.GetTopic(ConsoleAwarenessTopicID); !ok || topicDeleted(*got) {
		t.Error("after a restart: the Awareness topic did not come back")
	}
}
