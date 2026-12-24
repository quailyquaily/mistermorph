package consolecmd

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/solo"
)

// steerWireBodies splits the requests made for a task into the task's own and its steer runs': a
// steer run is counted with the task (console_task_id), and told by its role note.
func steerWireBodies(h soloHarness, taskID string) (main []string, steer []string) {
	for _, body := range h.provider.rawBodiesFor(taskID) {
		if strings.Contains(body, "[[ Steer Reply ]]") {
			steer = append(steer, body)
		} else {
			main = append(main, body)
		}
	}
	return main, steer
}

// assertSteerSharesPrefix checks that a steer run's first request has the task's first request's
// tools, cache key, and every message up to the history cache marker, byte for byte.
func assertSteerSharesPrefix(t *testing.T, mainBody, steerBody, steeredText string) {
	t.Helper()
	mainReq, steerReq := decodeWireRequest(t, mainBody), decodeWireRequest(t, steerBody)
	if mainReq.Model != steerReq.Model {
		t.Fatalf("model differs: task=%q steer=%q", mainReq.Model, steerReq.Model)
	}
	if !bytes.Equal(canonicalJSON(t, mainReq.Tools), canonicalJSON(t, steerReq.Tools)) {
		t.Fatalf("tools differ:\ntask =%s\nsteer=%s", mainReq.Tools, steerReq.Tools)
	}
	// The key is derived from the model, the scene, the system prompt and the tools.
	if mainReq.PromptCacheKey == "" || mainReq.PromptCacheKey != steerReq.PromptCacheKey {
		t.Fatalf("prompt_cache_key: task=%q steer=%q", mainReq.PromptCacheKey, steerReq.PromptCacheKey)
	}
	mainMeta, steerMeta := metaIndexOfWireMessages(t, mainReq.Messages), metaIndexOfWireMessages(t, steerReq.Messages)
	if mainMeta != steerMeta || mainMeta < 3 {
		t.Fatalf("meta index: task=%d steer=%d, want the same, after a system prompt and history", mainMeta, steerMeta)
	}
	for i := 0; i < mainMeta; i++ {
		if !bytes.Equal(mainReq.Messages[i], steerReq.Messages[i]) {
			t.Fatalf("message[%d] differs:\ntask =%s\nsteer=%s", i, mainReq.Messages[i], steerReq.Messages[i])
		}
	}
	role, last := messageTextOfWire(t, steerReq.Messages[len(steerReq.Messages)-1])
	if role != "user" || last != steeredText {
		t.Fatalf("steer current message = %s %q, want the steered message", role, last)
	}
	var notes strings.Builder
	for _, raw := range steerReq.Messages[steerMeta+1 : len(steerReq.Messages)-1] {
		_, text := messageTextOfWire(t, raw)
		notes.WriteString(text + "\n")
	}
	for _, want := range []string{"[[ Main Task State ]]", "main-hold write the migration plan", "[[ Steer Reply ]]", "[MAIN_TASK:APPLY]"} {
		if !strings.Contains(notes.String(), want) {
			t.Errorf("steer notes miss %q:\n%s", want, notes.String())
		}
	}
}

func waitForHold(t *testing.T, h soloHarness) {
	t.Helper()
	select {
	case <-h.provider.holdEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("the task did not reach its first model call")
	}
}

func TestConsoleSteerRunInheritsPrefixAndStartsWorkThread(t *testing.T) {
	t.Run("an ordinary owner topic", func(t *testing.T) {
		h := newSoloHarness(t)
		origin, err := h.rt.store.CreateNamedTopic("Architecture")
		if err != nil {
			t.Fatal(err)
		}
		testConsoleSteerRunStartsWorkThread(t, h, origin.ID)
	})
	t.Run("the Solo topic", func(t *testing.T) {
		testConsoleSteerRunStartsWorkThread(t, newSoloHarness(t), daemonruntime.ConsoleSoloTopicID)
	})
}

// testConsoleSteerRunStartsWorkThread steers a message into a task of the topic, whose steer
// reply starts a work thread for it.
func testConsoleSteerRunStartsWorkThread(t *testing.T, h soloHarness, originID string) {
	origin := struct{ ID string }{ID: originID}
	project := t.TempDir()
	h.provider.setThreadTask("thread-work draft the design doc")

	earlier := h.chat(origin.ID, "ordinary-context we chose postgres")
	h.client.wait(earlier.ID, daemonruntime.TaskDone)

	main := h.chat(origin.ID, "main-hold write the migration plan")
	waitForHold(t, h)
	steered := "steer-thread " + project + " also draft a design doc"
	steer := h.chat(origin.ID, steered)
	if steer.SteerTargetTaskID != main.ID {
		t.Fatalf("steer response = %+v, want it steered into %s", steer, main.ID)
	}
	steerTask := h.client.wait(steer.ID, daemonruntime.TaskDone)
	if output := chathistory.TaskResultOutput(steerTask.Result); output != "I started a thread for the design doc." {
		t.Fatalf("steer task output = %q, want the reply without its header", output)
	}

	// The thread was started by the steer run, from the task that was steered.
	var card daemonruntime.SoloThread
	cards := 0
	for _, task := range h.topicTasks(origin.ID) {
		if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard {
			cards++
			card = rec
		}
	}
	if cards != 1 || card.OriginTaskID != main.ID || card.TaskID == "" {
		t.Fatalf("thread cards = %d, card = %+v, want one started from task %s", cards, card, main.ID)
	}

	close(h.provider.holdRelease)
	mainTask := h.client.wait(main.ID, daemonruntime.TaskDone)
	if output := chathistory.TaskResultOutput(mainTask.Result); output != "Plan written." {
		t.Fatalf("task output = %q, want the answer it had already given", output)
	}
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	mainBodies, steerBodies := steerWireBodies(h, main.ID)
	// The steer reply dispatched the message in full: the task ends with its answer, asks its
	// model nothing more, and starts no thread of its own.
	if len(mainBodies) != 1 {
		t.Fatalf("task model requests = %d, want 1", len(mainBodies))
	}
	if len(steerBodies) != 2 {
		t.Fatalf("steer model requests = %d, want 2 (direct work_thread, reply)", len(steerBodies))
	}
	assertSteerSharesPrefix(t, mainBodies[0], steerBodies[0], steered)

	// The thread inherits the topic's cached prefix from the steered task, as one the task started.
	threadBodies := h.provider.rawBodiesFor(card.TaskID)
	if len(threadBodies) == 0 {
		t.Fatal("the thread asked its model nothing")
	}
	assertByteIdenticalPrefix(t, mainBodies[0], threadBodies[0], "main-hold write the migration plan", "thread-work draft the design doc")

	// What the steer run found with tool_search is not kept for the conversation.
	if _, err := os.Stat(filepath.Join(project, "out.txt")); err != nil {
		t.Fatalf("the thread did not work in its workspace: %v", err)
	}
	for _, task := range h.topicTasks(origin.ID) {
		if strings.Contains(chathistory.TaskResultOutput(task.Result), "MAIN_TASK") {
			t.Fatalf("task %s shows the disposition header: %q", task.ID, chathistory.TaskResultOutput(task.Result))
		}
	}
}

func TestConsoleSteerRunRefusesBashAndLeavesTheMessageToTheTask(t *testing.T) {
	h := newSoloHarness(t)
	origin, err := h.rt.store.CreateNamedTopic("Ops")
	if err != nil {
		t.Fatal(err)
	}
	earlier := h.chat(origin.ID, "ordinary-context we chose postgres")
	h.client.wait(earlier.ID, daemonruntime.TaskDone)

	main := h.chat(origin.ID, "main-hold write the migration plan")
	waitForHold(t, h)
	steer := h.chat(origin.ID, "steer-bash run the cleanup too")
	steerTask := h.client.wait(steer.ID, daemonruntime.TaskDone)
	if output := chathistory.TaskResultOutput(steerTask.Result); output != "The task will run that command." {
		t.Fatalf("steer task output = %q", output)
	}
	close(h.provider.holdRelease)
	mainTask := h.client.wait(main.ID, daemonruntime.TaskDone)
	if output := chathistory.TaskResultOutput(mainTask.Result); output != "Plan written, with the steered message applied." {
		t.Fatalf("task output = %q, want the task to have applied the message", output)
	}
	// The topic works in the default workspace: the command would have left its file there.
	for _, dir := range []string{h.soloWS, "."} {
		if _, err := os.Stat(filepath.Join(dir, "steer-ran.txt")); !os.IsNotExist(err) {
			t.Fatalf("bash ran inside the steer run (stat %s error = %v)", dir, err)
		}
	}
	mainBodies, steerBodies := steerWireBodies(h, main.ID)
	if len(mainBodies) != 2 || len(steerBodies) != 2 {
		t.Fatalf("model requests: task=%d steer=%d, want 2 and 2", len(mainBodies), len(steerBodies))
	}
	assertSteerSharesPrefix(t, mainBodies[0], steerBodies[0], "steer-bash run the cleanup too")
	// The steer run was told why; the task is told what the steer run tried and said.
	for _, want := range []string{"bash cannot run inside a steer reply", "leave this to the main task"} {
		if !strings.Contains(steerBodies[1], want) {
			t.Errorf("the steer run's refusal misses %q", want)
		}
	}
	for _, want := range []string{"[[ Runtime Steer ]]", "steer-bash run the cleanup too", "bash: blocked, not run", "The task will run that command."} {
		if !strings.Contains(mainBodies[1], want) {
			t.Errorf("the task's steer note misses %q", want)
		}
	}
	if strings.Contains(mainBodies[1], "MAIN_TASK") {
		t.Fatal("the task's steer note carries the disposition header")
	}
}

func TestConsoleSteerInsideWorkThreadRefusesWorkThread(t *testing.T) {
	h := newSoloHarness(t)
	project := t.TempDir()
	thread, err := h.rt.store.CreateThreadTopic("Worker", daemonruntime.ConsoleSoloTopicID)
	if err != nil {
		t.Fatal(err)
	}
	earlier := h.chat(thread.ID, "ordinary-context we chose postgres")
	h.client.wait(earlier.ID, daemonruntime.TaskDone)

	main := h.chat(thread.ID, "main-hold write the migration plan")
	waitForHold(t, h)
	steered := "steer-thread " + project + " also draft a design doc"
	steer := h.chat(thread.ID, steered)
	h.client.wait(steer.ID, daemonruntime.TaskDone)

	close(h.provider.holdRelease)
	mainTask := h.client.wait(main.ID, daemonruntime.TaskDone)
	if output := chathistory.TaskResultOutput(mainTask.Result); output != "Plan written, with the steered message applied." {
		t.Fatalf("task output = %q, want blocked work_thread in steer to force APPLY", output)
	}
	if records := h.rt.soloThreadRecords(0); len(records) != 0 {
		t.Fatalf("work thread steer unexpectedly spawned threads: %+v", records)
	}
	mainBodies, steerBodies := steerWireBodies(h, main.ID)
	if len(mainBodies) != 2 || len(steerBodies) != 2 {
		t.Fatalf("model requests: task=%d steer=%d, want 2 and 2", len(mainBodies), len(steerBodies))
	}
	assertSteerSharesPrefix(t, mainBodies[0], steerBodies[0], steered)
	if !strings.Contains(steerBodies[1], "work_thread cannot run inside a steer reply (a work thread cannot start another work thread)") {
		t.Fatalf("steer refusal missing work-thread reason:\n%s", steerBodies[1])
	}
}

// A steer run runs on the task's cached prefix, whose tools are the ones the task started with. A
// thread it starts takes the conversation's found tools, and not what the steer run found itself.
func TestConsoleSteerRunWorkThreadInheritsTheTasksFoundTools(t *testing.T) {
	h := newSoloHarness(t)
	origin, err := h.rt.store.CreateNamedTopic("Architecture")
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	h.provider.setThreadTask("thread-work draft the design doc")

	earlier := h.chat(origin.ID, "ordinary-context we chose postgres")
	h.client.wait(earlier.ID, daemonruntime.TaskDone)
	// The conversation found workspace_use before.
	if err := contextcheckpoint.SaveFoundTools(h.rt.runtimePaths.CheckpointRoot, buildConsoleConversationKey(origin.ID), []string{ownertools.WorkspaceUseName}, nil); err != nil {
		t.Fatal(err)
	}

	main := h.chat(origin.ID, "main-hold write the migration plan")
	waitForHold(t, h)
	steer := h.chat(origin.ID, "steer-found-thread "+project+" also draft a design doc")
	if steer.SteerTargetTaskID != main.ID {
		t.Fatalf("steer response = %+v, want it steered into %s", steer, main.ID)
	}
	h.client.wait(steer.ID, daemonruntime.TaskDone)
	card := threadCardFrom(t, h.topicTasks(origin.ID), main.ID)
	close(h.provider.holdRelease)
	h.client.wait(main.ID, daemonruntime.TaskDone)
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	mainBodies, steerBodies := steerWireBodies(h, main.ID)
	if len(mainBodies) != 1 || len(steerBodies) != 3 {
		t.Fatalf("model requests: task=%d steer=%d, want 1 and 3 (search, work_thread, reply)", len(mainBodies), len(steerBodies))
	}
	if !wireToolsContain(t, mainBodies[0], ownertools.WorkspaceUseName) || wireToolsContain(t, mainBodies[0], ownertools.TopicReadName) {
		t.Fatalf("task tools = %v, want workspace_use and no topic_read", h.provider.toolsFor(main.ID)[0])
	}
	// The steer run called work_thread with its own find listed.
	if !wireToolsContain(t, steerBodies[1], ownertools.TopicReadName) {
		t.Fatal("the steer run's second request does not list the tool it found")
	}

	threadBodies := h.provider.rawBodiesFor(card.TaskID)
	if len(threadBodies) == 0 {
		t.Fatal("the thread asked its model nothing")
	}
	assertByteIdenticalPrefix(t, mainBodies[0], threadBodies[0], "main-hold write the migration plan", "thread-work draft the design doc")
	if got := h.foundToolsOf(t, card.TopicID); !slices.Equal(got, []string{ownertools.WorkspaceUseName}) {
		t.Fatalf("thread found tools = %v, want the conversation's workspace_use only", got)
	}
	if got := h.foundToolsOf(t, origin.ID); !slices.Equal(got, []string{ownertools.WorkspaceUseName}) {
		t.Fatalf("origin found tools = %v, want them as they were", got)
	}
}
