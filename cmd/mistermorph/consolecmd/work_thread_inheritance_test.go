package consolecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/solo"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

type recordedWireRequest struct {
	Model          string            `json:"model"`
	PromptCacheKey string            `json:"prompt_cache_key"`
	Tools          json.RawMessage   `json:"tools"`
	Messages       []json.RawMessage `json:"messages"`
}

func (p *soloProvider) rawBodiesFor(taskID string) []string {
	own := regexp.MustCompile(`console_task_id[^A-Za-z0-9_]{1,8}` + regexp.QuoteMeta(taskID))
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for i, raw := range p.requests {
		if own.MatchString(raw) && i < len(p.rawBodies) {
			out = append(out, p.rawBodies[i])
		}
	}
	return out
}

func decodeWireRequest(t *testing.T, body string) recordedWireRequest {
	t.Helper()
	var req recordedWireRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal wire request: %v\n%s", err, body)
	}
	return req
}

func metaIndexOfWireMessages(t *testing.T, msgs []json.RawMessage) int {
	t.Helper()
	for i, m := range msgs {
		role, text := messageTextOfWire(t, m)
		if role == "user" && strings.HasPrefix(strings.TrimSpace(text), `{"mister_morph_meta":`) {
			return i
		}
	}
	t.Fatalf("no mister_morph_meta user message in %d wire messages", len(msgs))
	return -1
}

func messageTextOfWire(t *testing.T, raw json.RawMessage) (role string, text string) {
	t.Helper()
	var obj struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal wire message: %v", err)
	}
	var s string
	if json.Unmarshal(obj.Content, &s) == nil {
		return obj.Role, s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(obj.Content, &parts) == nil {
		var buf strings.Builder
		for _, p := range parts {
			buf.WriteString(p.Text)
		}
		return obj.Role, buf.String()
	}
	return obj.Role, string(obj.Content)
}

func canonicalJSON(t *testing.T, raw json.RawMessage) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("canonicalJSON unmarshal: %v", err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("canonicalJSON marshal: %v", err)
	}
	return out
}

// assertByteIdenticalPrefix checks that the thread's first request matches the origin run's first
// request byte-for-byte on tools, prompt_cache_key, system message, and every message up to the
// origin history marker (immediately before origin's mister_morph_meta), and that the calling
// turn's user message appears as one more history record right before the thread's meta.
func assertByteIdenticalPrefix(t *testing.T, originBody, threadBody, callingTurnSubstr, threadTaskText string) {
	t.Helper()
	orig := decodeWireRequest(t, originBody)
	th := decodeWireRequest(t, threadBody)

	if !bytes.Equal(canonicalJSON(t, orig.Tools), canonicalJSON(t, th.Tools)) {
		t.Fatalf("tools differ:\norigin=%s\nthread=%s", string(orig.Tools), string(th.Tools))
	}
	if orig.PromptCacheKey == "" {
		t.Fatal("origin request missing prompt_cache_key")
	}
	if orig.PromptCacheKey != th.PromptCacheKey {
		t.Fatalf("prompt_cache_key differs: origin=%q thread=%q", orig.PromptCacheKey, th.PromptCacheKey)
	}

	origMeta := metaIndexOfWireMessages(t, orig.Messages)
	thMeta := metaIndexOfWireMessages(t, th.Messages)
	// Thread must have exact origin prefix [0..origMeta-1] PLUS 1 message (the calling turn's user message).
	if thMeta != origMeta+1 {
		t.Fatalf("thread meta index = %d, want %d (origin meta %d + 1 calling turn)", thMeta, origMeta+1, origMeta)
	}
	for i := 0; i < origMeta; i++ {
		if !bytes.Equal(canonicalJSON(t, orig.Messages[i]), canonicalJSON(t, th.Messages[i])) {
			t.Fatalf("message[%d] differs:\norigin=%s\nthread=%s", i, string(orig.Messages[i]), string(th.Messages[i]))
		}
	}

	callingRole, callingText := messageTextOfWire(t, th.Messages[origMeta])
	if callingRole != "user" || !strings.Contains(callingText, callingTurnSubstr) {
		t.Fatalf("calling turn history record [%d] = (%s) %q, want user containing %q", origMeta, callingRole, callingText, callingTurnSubstr)
	}
	if strings.Contains(callingText, `"current_message"`) {
		t.Fatalf("calling turn history record must be a history item, not current_message wrapper: %s", callingText)
	}

	// Thread's final user message is threadTaskText with NO FT335 origin note.
	_, lastText := messageTextOfWire(t, th.Messages[len(th.Messages)-1])
	if !strings.Contains(lastText, threadTaskText) {
		t.Fatalf("thread current message lacks %q:\n%s", threadTaskText, lastText)
	}
	if strings.Contains(lastText, "Origin: topic") {
		t.Fatalf("inherited thread must not receive FT335 origin note:\n%s", lastText)
	}
}

// Checking (1): Byte-identical prefix for Solo origin, ordinary origin, and checkpoint-present variant.
func TestWorkThreadInheritsByteIdenticalPrefix(t *testing.T) {
	t.Run("Solo origin", func(t *testing.T) {
		h := newSoloHarness(t)
		project := t.TempDir()
		h.provider.setThreadTask("thread-work finish the quarterly report")

		// Seed prior Solo turns so origin history is non-empty.
		turn1 := h.chat(daemonruntime.ConsoleSoloTopicID, "solo-context alpha budget is 42k")
		h.client.wait(turn1.ID, daemonruntime.TaskDone)

		dispatch := h.chat(daemonruntime.ConsoleSoloTopicID, "solo-dispatch "+project+" build report from alpha budget")
		h.client.wait(dispatch.ID, daemonruntime.TaskDone)

		var card daemonruntime.SoloThread
		for _, task := range h.soloTasks() {
			if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard && rec.OriginTaskID == dispatch.ID {
				card = rec
			}
		}
		if card.TaskID == "" {
			t.Fatal("Solo did not record a thread card")
		}
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		originBodies := h.provider.rawBodiesFor(dispatch.ID)
		threadBodies := h.provider.rawBodiesFor(card.TaskID)
		if len(originBodies) == 0 || len(threadBodies) == 0 {
			t.Fatalf("missing wire bodies: origin=%d thread=%d", len(originBodies), len(threadBodies))
		}
		assertByteIdenticalPrefix(t, originBodies[0], threadBodies[0], "solo-dispatch "+project+" build report from alpha budget", "thread-work finish the quarterly report")

		// Verify stored thread task text has NO origin note.
		var storedTask daemonruntime.TaskInfo
		h.client.ok("GET", "/tasks/"+card.TaskID, nil, &storedTask)
		if storedTask.Task != "thread-work finish the quarterly report" {
			t.Fatalf("stored thread task = %q, want exact task without origin note", storedTask.Task)
		}
	})

	t.Run("ordinary topic origin", func(t *testing.T) {
		h := newSoloHarness(t)
		origin, err := h.rt.store.CreateNamedTopic("Architecture")
		if err != nil {
			t.Fatal(err)
		}
		project := t.TempDir()
		h.provider.setThreadTask("thread-work draft design doc")

		turn1 := h.chat(origin.ID, "ordinary-context we chose postgres")
		h.client.wait(turn1.ID, daemonruntime.TaskDone)

		dispatch := h.chat(origin.ID, "ordinary-dispatch "+project+" draft postgres design")
		h.client.wait(dispatch.ID, daemonruntime.TaskDone)

		var card daemonruntime.SoloThread
		for _, task := range h.topicTasks(origin.ID) {
			if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard && rec.OriginTaskID == dispatch.ID {
				card = rec
			}
		}
		if card.TaskID == "" {
			t.Fatal("ordinary topic did not record a thread card")
		}
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		originBodies := h.provider.rawBodiesFor(dispatch.ID)
		threadBodies := h.provider.rawBodiesFor(card.TaskID)
		if len(originBodies) == 0 || len(threadBodies) == 0 {
			t.Fatalf("missing wire bodies: origin=%d thread=%d", len(originBodies), len(threadBodies))
		}
		assertByteIdenticalPrefix(t, originBodies[0], threadBodies[0], "ordinary-dispatch "+project+" draft postgres design", "thread-work draft design doc")
	})

	t.Run("origin with existing context checkpoint", func(t *testing.T) {
		h := newSoloHarness(t)
		origin, err := h.rt.store.CreateNamedTopic("Long history")
		if err != nil {
			t.Fatal(err)
		}
		project := t.TempDir()
		h.provider.setThreadTask("thread-work continue from checkpoint")

		t1 := h.chat(origin.ID, "first historical message before checkpoint")
		h.client.wait(t1.ID, daemonruntime.TaskDone)
		t2 := h.chat(origin.ID, "second historical message after checkpoint")
		h.client.wait(t2.ID, daemonruntime.TaskDone)

		// Seed a context checkpoint covering through t1's outbound reply in the origin topic.
		t1Info, ok := h.rt.store.Get(t1.ID)
		if !ok {
			t.Fatal("t1 not found")
		}
		t1Out, ok := chathistory.TaskOutbound(*t1Info)
		if !ok {
			t.Fatal("t1 outbound missing")
		}
		originKey := buildConsoleConversationKey(origin.ID)
		originStore, err := contextcheckpoint.NewFileStore(h.rt.runtimePaths.CheckpointRoot, originKey)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		if err := originStore.Save(context.Background(), 0, agent.ContextCheckpoint{
			Version:         1,
			Revision:        1,
			Message:         llm.Message{Role: "user", Content: `{"context_checkpoint":{"summary":"Earlier work covered t1."}}`},
			CoveredThrough:  chathistory.BoundaryForItem(t1Out),
			CompactionCount: 1,
			CreatedAt:       now,
			UpdatedAt:       now,
		}); err != nil {
			t.Fatalf("seed origin checkpoint: %v", err)
		}

		dispatch := h.chat(origin.ID, "ordinary-dispatch "+project+" keep going")
		h.client.wait(dispatch.ID, daemonruntime.TaskDone)

		var card daemonruntime.SoloThread
		for _, task := range h.topicTasks(origin.ID) {
			if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard && rec.OriginTaskID == dispatch.ID {
				card = rec
			}
		}
		if card.TaskID == "" {
			t.Fatal("ordinary topic did not record a thread card")
		}
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		originBodies := h.provider.rawBodiesFor(dispatch.ID)
		threadBodies := h.provider.rawBodiesFor(card.TaskID)
		if len(originBodies) == 0 || len(threadBodies) == 0 {
			t.Fatalf("missing wire bodies: origin=%d thread=%d", len(originBodies), len(threadBodies))
		}
		assertByteIdenticalPrefix(t, originBodies[0], threadBodies[0], "ordinary-dispatch "+project+" keep going", "thread-work continue from checkpoint")

		// Confirm the checkpoint message itself is present right after system in BOTH requests.
		thWire := decodeWireRequest(t, threadBodies[0])
		_, ckptText := messageTextOfWire(t, thWire.Messages[1])
		if !strings.Contains(ckptText, "Earlier work covered t1.") {
			t.Fatalf("thread messages[1] = %q, want seeded origin checkpoint", ckptText)
		}
	})
}

// Checking (2) & (9): Different profile, role with different profile, continuation, direct coder,
// and route-mismatch/fallback keep FT335 note and do NOT inherit origin context. Also verifies
// named model_profile resolving to the SAME route DOES inherit.
func TestWorkThreadInheritanceDecisionsByProfileAndKind(t *testing.T) {
	t.Run("different named model_profile does not inherit and gets origin note", func(t *testing.T) {
		h := newSoloHarnessWith(t, configureThreadProfiles)
		project := t.TempDir()
		h.provider.setThreadTask("thread-work audit logs")
		h.provider.mu.Lock()
		h.provider.threadModelProfile = "cheap"
		h.provider.mu.Unlock()

		prior := h.chat(daemonruntime.ConsoleSoloTopicID, "secret-origin-token-999")
		h.client.wait(prior.ID, daemonruntime.TaskDone)

		card := h.dispatch(t, project)
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		reqs, models := h.provider.requestsFor(card.TaskID)
		if len(reqs) == 0 || models[0] != "cheap-model" {
			t.Fatalf("requests=%d models=%v, want cheap-model", len(reqs), models)
		}
		if strings.Contains(reqs[0], "secret-origin-token-999") {
			t.Fatalf("different-profile thread inherited origin history:\n%s", reqs[0])
		}
		lastUser := lastUserMessageContent(t, decodeRecordedMessages(t, reqs[0]))
		if !strings.Contains(lastUser, "Origin: topic _solo") || !strings.Contains(lastUser, "topic_read") {
			t.Fatalf("different-profile thread lacks FT335 origin note:\n%s", lastUser)
		}
	})

	t.Run("role with different model_profile does not inherit and gets origin note", func(t *testing.T) {
		h := roleHarness(t, nil)
		project := t.TempDir()
		h.provider.setThreadTask("thread-work role task")
		h.provider.mu.Lock()
		h.provider.threadRole = "builder" // builder runs on "fast" -> "fast-model"
		h.provider.mu.Unlock()

		prior := h.chat(daemonruntime.ConsoleSoloTopicID, "role-origin-secret-888")
		h.client.wait(prior.ID, daemonruntime.TaskDone)

		card := h.dispatch(t, project)
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		reqs, models := h.provider.requestsFor(card.TaskID)
		if len(reqs) == 0 || models[0] != "fast-model" {
			t.Fatalf("requests=%d models=%v, want fast-model", len(reqs), models)
		}
		if strings.Contains(reqs[0], "role-origin-secret-888") {
			t.Fatalf("role-different-profile thread inherited origin history:\n%s", reqs[0])
		}
		lastUser := lastUserMessageContent(t, decodeRecordedMessages(t, reqs[0]))
		if !strings.Contains(lastUser, "Origin: topic _solo") {
			t.Fatalf("role-different-profile thread lacks FT335 origin note:\n%s", lastUser)
		}
	})

	t.Run("named model_profile resolving to same route DOES inherit", func(t *testing.T) {
		h := newSoloHarnessWith(t, configureThreadProfiles)
		project := t.TempDir()
		h.provider.setThreadTask("thread-work same route named")
		h.provider.mu.Lock()
		h.provider.threadModelProfile = "default"
		h.provider.mu.Unlock()

		prior := h.chat(daemonruntime.ConsoleSoloTopicID, "same-route-marker-777")
		h.client.wait(prior.ID, daemonruntime.TaskDone)

		card := h.dispatch(t, project)
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		reqs, _ := h.provider.requestsFor(card.TaskID)
		if len(reqs) == 0 {
			t.Fatal("thread sent no request")
		}
		if !strings.Contains(reqs[0], "same-route-marker-777") {
			t.Fatalf("same-route named profile did not inherit origin history:\n%s", reqs[0])
		}
		lastUser := lastUserMessageContent(t, decodeRecordedMessages(t, reqs[0]))
		if strings.Contains(lastUser, "Origin: topic") {
			t.Fatalf("inherited thread should not have origin note:\n%s", lastUser)
		}
	})

	t.Run("continuation inherits nothing and keeps origin note", func(t *testing.T) {
		h := newSoloHarness(t)
		existing, err := h.rt.store.CreateNamedTopic("Existing thread target")
		if err != nil {
			t.Fatal(err)
		}
		project := t.TempDir()
		// Run a turn in Solo with a distinctive token.
		prior := h.chat(daemonruntime.ConsoleSoloTopicID, "solo-continuation-secret-666")
		h.client.wait(prior.ID, daemonruntime.TaskDone)

		cont, err := h.rt.startSoloThread(context.Background(), ownertools.ThreadRequest{
			TopicID:       existing.ID,
			Task:          "follow-up check",
			WorkspaceDir:  project,
			OriginTopicID: daemonruntime.ConsoleSoloTopicID,
			OriginTaskID:  prior.ID,
		})
		if err != nil {
			t.Fatalf("continue: %v", err)
		}
		h.client.wait(cont.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		reqs, _ := h.provider.requestsFor(cont.TaskID)
		if len(reqs) == 0 {
			t.Fatal("continued thread sent no request")
		}
		if strings.Contains(reqs[0], "solo-continuation-secret-666") {
			t.Fatalf("continued thread inherited origin history:\n%s", reqs[0])
		}
		lastUser := lastUserMessageContent(t, decodeRecordedMessages(t, reqs[0]))
		if !strings.Contains(lastUser, "Origin: topic _solo") || !strings.Contains(lastUser, prior.ID) {
			t.Fatalf("continued thread lacks origin note:\n%s", lastUser)
		}
	})
}

// Checking (3) & (4): System prompt stability across thread lifecycle, Solo/ordinary/work-thread
// system+tools equality, different workspaces same system, and moved blocks after meta on every run.
func TestConsoleOwnerSystemPromptStabilityAndMovedBlocks(t *testing.T) {
	h := roleHarness(t, nil)
	wsA := t.TempDir()
	wsB := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsA, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.provider.setThreadTask("thread-block build the report")
	// Use a role with no custom model_profile ("lead" has empty ModelProfile -> default route -> inherits!)
	h.provider.mu.Lock()
	h.provider.threadRole = "lead"
	h.provider.mu.Unlock()

	// 1. Solo before any thread starts.
	soloBefore := h.chat(daemonruntime.ConsoleSoloTopicID, "solo before thread")
	h.client.wait(soloBefore.ID, daemonruntime.TaskDone)

	// 2. Ordinary topic with workspace wsA and a file reference.
	ordA, err := h.rt.store.CreateNamedTopic("Topic A")
	if err != nil {
		t.Fatal(err)
	}
	var submitA daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID:      ordA.ID,
		Task:         "check notes in topic A",
		WorkspaceDir: wsA,
		FileReferences: []daemonruntime.FileReference{
			{DirName: "workspace_dir", Path: "notes.txt"},
		},
		Trigger: &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &submitA)
	h.client.wait(submitA.ID, daemonruntime.TaskDone)

	// 3. Ordinary topic with a DIFFERENT workspace wsB.
	ordB, err := h.rt.store.CreateNamedTopic("Topic B")
	if err != nil {
		t.Fatal(err)
	}
	var submitB daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		TopicID:      ordB.ID,
		Task:         "check topic B",
		WorkspaceDir: wsB,
		Trigger:      &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &submitB)
	h.client.wait(submitB.ID, daemonruntime.TaskDone)

	// 4. Start a work thread from Solo, finish it, then run Solo again AND run a second turn in the thread.
	card := h.dispatch(t, wsB)
	select {
	case <-h.provider.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("thread did not reach model")
	}
	close(h.provider.release)
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	soloAfter := h.chat(daemonruntime.ConsoleSoloTopicID, "solo after thread ended")
	h.client.wait(soloAfter.ID, daemonruntime.TaskDone)

	threadSecond := h.chat(card.TopicID, "second run in thread")
	h.client.wait(threadSecond.ID, daemonruntime.TaskDone)

	// Helper to extract system message and post-meta context notes from first wire request of a task.
	extract := func(taskID string) (req recordedWireRequest, system string, afterMetaNotes []string) {
		t.Helper()
		bodies := h.provider.rawBodiesFor(taskID)
		if len(bodies) == 0 {
			t.Fatalf("task %s made no model requests", taskID)
		}
		req = decodeWireRequest(t, bodies[0])
		_, system = messageTextOfWire(t, req.Messages[0])
		metaIdx := metaIndexOfWireMessages(t, req.Messages)
		for i := metaIdx + 1; i < len(req.Messages)-1; i++ {
			_, txt := messageTextOfWire(t, req.Messages[i])
			afterMetaNotes = append(afterMetaNotes, txt)
		}
		return req, system, afterMetaNotes
	}

	reqSoloBefore, sysSoloBefore, notesSoloBefore := extract(soloBefore.ID)
	reqSoloAfter, sysSoloAfter, notesSoloAfter := extract(soloAfter.ID)
	reqOrdA, sysOrdA, notesOrdA := extract(submitA.ID)
	_, sysOrdB, notesOrdB := extract(submitB.ID)
	reqThread1, sysThread1, notesThread1 := extract(card.TaskID)
	_, sysThread2, notesThread2 := extract(threadSecond.ID)

	// Solo system prompt identical BEFORE and AFTER thread start+end!
	if sysSoloBefore != sysSoloAfter {
		t.Fatalf("Solo system prompt changed after thread lifecycle!")
	}
	// Solo vs ordinary vs work thread: identical system prompt AND identical initial tools!
	if sysSoloBefore != sysOrdA || sysSoloBefore != sysOrdB || sysSoloBefore != sysThread1 || sysSoloBefore != sysThread2 {
		t.Fatalf("system prompts diverged across Solo / ordinary(wsA) / ordinary(wsB) / thread1 / thread2")
	}
	if !bytes.Equal(canonicalJSON(t, reqSoloBefore.Tools), canonicalJSON(t, reqOrdA.Tools)) {
		t.Fatalf("Solo vs ordinary initial tools differ:\nsolo=%s\nord=%s", string(reqSoloBefore.Tools), string(reqOrdA.Tools))
	}
	if !bytes.Equal(canonicalJSON(t, reqSoloBefore.Tools), canonicalJSON(t, reqThread1.Tools)) {
		t.Fatalf("Solo vs work thread initial tools differ:\nsolo=%s\nthread=%s", string(reqSoloBefore.Tools), string(reqThread1.Tools))
	}
	// Because work_thread is directly listed with one unified schema across Solo, ordinary topics,
	// and work threads, Solo's subsequent turns after dispatching a thread ALSO keep the exact same
	// tools JSON as the work thread!
	if !bytes.Equal(canonicalJSON(t, reqSoloAfter.Tools), canonicalJSON(t, reqThread1.Tools)) {
		t.Fatalf("Solo after dispatch vs work thread tools differ:\nsoloAfter=%s\nthread=%s", string(reqSoloAfter.Tools), string(reqThread1.Tools))
	}

	// Verify moved blocks are ABSENT from system prompt.
	for _, forbidden := range []string{"## Solo", "## Workspace", "## Console Artifact Preview", "## Task File References", "## Your role:", "LEAD-PROMPT", wsA, wsB} {
		if strings.Contains(sysSoloBefore, forbidden) {
			t.Fatalf("system prompt still contains moved block %q", forbidden)
		}
	}

	// Verify moved blocks REACH the model after meta on every run.
	joined := func(notes []string) string { return strings.Join(notes, "\n---\n") }
	if s := joined(notesSoloBefore); !strings.Contains(s, "## Solo") || !strings.Contains(s, "## Console Artifact Preview") {
		t.Fatalf("Solo before notes lack Solo/artifact blocks:\n%s", s)
	}
	if s := joined(notesSoloAfter); !strings.Contains(s, "## Solo") || !strings.Contains(s, "Recent work threads") || !strings.Contains(s, "42 pages") {
		t.Fatalf("Solo after notes lack updated recent threads:\n%s", s)
	}
	if s := joined(notesOrdA); !strings.Contains(s, wsA) || !strings.Contains(s, "## Console Artifact Preview") || !strings.Contains(s, "## Task File References") || !strings.Contains(s, "notes.txt") || !strings.Contains(s, "LEAD-PROMPT") {
		t.Fatalf("Topic A after-meta notes missing expected blocks:\n%s", s)
	}
	if s := joined(notesOrdB); !strings.Contains(s, wsB) || !strings.Contains(s, "## Console Artifact Preview") {
		t.Fatalf("Topic B after-meta notes missing workspace/artifact blocks:\n%s", s)
	}
	for runNum, notes := range [][]string{notesThread1, notesThread2} {
		s := joined(notes)
		if !strings.Contains(s, wsB) || !strings.Contains(s, "## Console Artifact Preview") || !strings.Contains(s, "Your role: Lead") || !strings.Contains(s, "LEAD-PROMPT") {
			t.Fatalf("thread run %d after-meta notes missing workspace/artifact/role blocks:\n%s", runNum+1, s)
		}
	}
}

// Checking (5): Inherited prefix is context only — NOT stored in thread tasks, Console API,
// topic_read, or topic_search.
func TestWorkThreadInheritedPrefixNotInThreadTasksOrTopicRead(t *testing.T) {
	h := newSoloHarness(t)
	project := t.TempDir()
	h.provider.setThreadTask("thread-work own thread task")

	uniqueOriginPhrase := "unique-origin-canary-phrase-xyzzy"
	originTurn := h.chat(daemonruntime.ConsoleSoloTopicID, uniqueOriginPhrase)
	h.client.wait(originTurn.ID, daemonruntime.TaskDone)

	card := h.dispatch(t, project)
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	// Sanity check: the thread's LLM request DID receive the inherited prefix.
	threadReqs, _ := h.provider.requestsFor(card.TaskID)
	if len(threadReqs) == 0 || !strings.Contains(threadReqs[0], uniqueOriginPhrase) {
		t.Fatalf("thread did not inherit origin phrase in LLM request")
	}

	// 1. Store-level & HTTP API check: thread topic has ONLY its own task(s).
	tasks := h.topicTasks(card.TopicID)
	if len(tasks) != 1 || tasks[0].ID != card.TaskID {
		t.Fatalf("thread store tasks = %+v, want only [%s]", tasks, card.TaskID)
	}
	if strings.Contains(tasks[0].Task, uniqueOriginPhrase) {
		t.Fatalf("thread TaskInfo leaked origin phrase: %q", tasks[0].Task)
	}

	// 2. ownertools topic_read and topic_search over the thread return ONLY thread's own content.
	gen, err := h.rt.captureGeneration()
	if err != nil {
		t.Fatal(err)
	}
	defer gen.release()
	deps := h.rt.ownerToolDeps(gen, consoleLocalTaskJob{TaskID: "probe_run", TopicID: daemonruntime.ConsoleSoloTopicID}, pathroots.NewWorkspaceSwitch(h.soloWS))
	ownerCtx := llmstats.WithRunID(audience.NewContext(context.Background(), audience.Owner()), "probe_run")
	toolsByName := map[string]any{}
	var topicRead, topicSearch interface {
		Execute(context.Context, map[string]any) (string, error)
	}
	for _, tl := range ownertools.New(deps) {
		toolsByName[tl.Name()] = tl
		if tl.Name() == ownertools.TopicReadName {
			topicRead = tl
		}
		if tl.Name() == ownertools.TopicSearchName {
			topicSearch = tl
		}
	}
	readOut, err := topicRead.Execute(ownerCtx, map[string]any{"topic_id": card.TopicID})
	if err != nil {
		t.Fatalf("topic_read error = %v", err)
	}
	if !strings.Contains(readOut, "thread-work own thread task") {
		t.Fatalf("topic_read missing thread's own task: %s", readOut)
	}
	if strings.Contains(readOut, uniqueOriginPhrase) || strings.Contains(readOut, "solo-dispatch") {
		t.Fatalf("topic_read leaked inherited origin prefix: %s", readOut)
	}

	searchOut, err := topicSearch.Execute(ownerCtx, map[string]any{"query": uniqueOriginPhrase})
	if err != nil {
		t.Fatalf("topic_search error = %v", err)
	}
	if strings.Contains(searchOut, card.TopicID) {
		t.Fatalf("topic_search matched thread topic on origin-only phrase: %s", searchOut)
	}
}

// Checking (6): Compaction folds inherited prefix into new checkpoint, next run has no duplicated
// origin turns, and prefix file stops prepending.
func TestWorkThreadCompactionFoldsInheritedPrefixEndToEnd(t *testing.T) {
	h := newSoloHarness(t)
	project := t.TempDir()
	h.provider.setThreadTask("thread-work initial thread turn")

	originCanary := "origin-turn-to-be-compacted-alpha"
	prior := h.chat(daemonruntime.ConsoleSoloTopicID, originCanary)
	h.client.wait(prior.ID, daemonruntime.TaskDone)

	card := h.dispatch(t, project)
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	// Verify prefix file exists and second turn BEFORE compaction still includes originCanary.
	threadKey := buildConsoleConversationKey(card.TopicID)
	if _, found, err := contextcheckpoint.LoadWorkThreadPrefix(h.rt.runtimePaths.CheckpointRoot, threadKey); err != nil || !found {
		t.Fatalf("work_thread_prefix.json missing before compaction: found=%v err=%v", found, err)
	}
	beforeCompact := h.chat(card.TopicID, "before-compact thread follow-up")
	h.client.wait(beforeCompact.ID, daemonruntime.TaskDone)
	beforeReqs, _ := h.provider.requestsFor(beforeCompact.ID)
	if len(beforeReqs) == 0 || !strings.Contains(beforeReqs[0], originCanary) {
		t.Fatalf("second thread turn before compaction lost inherited prefix")
	}

	// Trigger compaction in the thread via /ctx compact.
	compactTask := h.chat(card.TopicID, "/ctx compact")
	h.client.wait(compactTask.ID, daemonruntime.TaskDone)

	// Next turn after compaction must start with system + new checkpoint and contain NO duplicated origin turns.
	afterCompact := h.chat(card.TopicID, "after-compact thread turn")
	h.client.wait(afterCompact.ID, daemonruntime.TaskDone)
	afterBodies := h.provider.rawBodiesFor(afterCompact.ID)
	if len(afterBodies) == 0 {
		t.Fatal("after-compact turn sent no model request")
	}
	wire := decodeWireRequest(t, afterBodies[0])
	_, msg1Text := messageTextOfWire(t, wire.Messages[1])
	if !strings.Contains(msg1Text, "Compacted origin and thread history.") {
		t.Fatalf("after-compact messages[1] = %q, want new checkpoint", msg1Text)
	}
	if strings.Contains(afterBodies[0], originCanary) || strings.Contains(afterBodies[0], "solo-dispatch") {
		t.Fatalf("after-compact request still duplicated origin turns:\n%s", afterBodies[0])
	}
	if _, found, err := contextcheckpoint.LoadWorkThreadPrefix(h.rt.runtimePaths.CheckpointRoot, threadKey); err != nil || found {
		t.Fatalf("work_thread_prefix.json should be removed once compaction covers thread turns: found=%v err=%v", found, err)
	}
}

// threadCardFrom is the card of the thread a task started, among its topic's tasks.
func threadCardFrom(t *testing.T, tasks []daemonruntime.TaskInfo, originTaskID string) daemonruntime.SoloThread {
	t.Helper()
	for _, task := range tasks {
		if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard && rec.OriginTaskID == originTaskID {
			return rec
		}
	}
	t.Fatalf("no thread card for the task %s", originTaskID)
	return daemonruntime.SoloThread{}
}

// foundToolsOf is a topic's found_tools.json.
func (h soloHarness) foundToolsOf(t *testing.T, topicID string) []string {
	t.Helper()
	found, err := contextcheckpoint.LoadFoundTools(h.rt.runtimePaths.CheckpointRoot, buildConsoleConversationKey(topicID))
	if err != nil {
		t.Fatalf("found tools of %s: %v", topicID, err)
	}
	return found
}

// assertSameWireTools checks that two requests carry the same tools and cache key, byte for byte.
func assertSameWireTools(t *testing.T, wantBody, gotBody string) {
	t.Helper()
	want, got := decodeWireRequest(t, wantBody), decodeWireRequest(t, gotBody)
	if !bytes.Equal(canonicalJSON(t, want.Tools), canonicalJSON(t, got.Tools)) {
		t.Fatalf("tools differ:\nwant=%s\ngot =%s", want.Tools, got.Tools)
	}
	if want.PromptCacheKey == "" || want.PromptCacheKey != got.PromptCacheKey {
		t.Fatalf("prompt_cache_key: want=%q got=%q", want.PromptCacheKey, got.PromptCacheKey)
	}
}

func wireToolsContain(t *testing.T, body, name string) bool {
	t.Helper()
	return strings.Contains(string(decodeWireRequest(t, body).Tools), `"name":"`+name+`"`)
}

// Checking (7): work_thread is directly listed with one byte-identical schema across Solo, ordinary
// topics, and work threads (refused at execution time inside a work thread), and a new thread that
// inherits its origin's prefix starts with the tools the calling run found with tool_search, so
// its tools (the head of the cached prefix) match the calling run's.
func TestWorkThreadDirectVisibilityAndFoundToolsInheritance(t *testing.T) {
	// The origin found topic_read in an earlier turn: the turn that starts the thread lists it from
	// its first request, and so do the thread's first turn and its later ones.
	persisted := func(t *testing.T, h soloHarness, originID, dispatchWord string, tasks func() []daemonruntime.TaskInfo) {
		project := t.TempDir()
		other, err := h.rt.store.CreateNamedTopic("Reference")
		if err != nil {
			t.Fatal(err)
		}
		refTurn := h.chat(other.ID, "ref detail")
		h.client.wait(refTurn.ID, daemonruntime.TaskDone)
		recall := h.chat(originID, "solo-recall "+other.ID+" check ref")
		h.client.wait(recall.ID, daemonruntime.TaskDone)
		// The search finds topic_read among other tools; the conversation keeps them all.
		originFound := h.foundToolsOf(t, originID)
		if !slices.Contains(originFound, ownertools.TopicReadName) {
			t.Fatalf("origin found tools = %v, want topic_read among them", originFound)
		}

		h.provider.setThreadTask("thread-work check found tools")
		calling := dispatchWord + " " + project + " please do the work"
		dispatch := h.chat(originID, calling)
		h.client.wait(dispatch.ID, daemonruntime.TaskDone)
		card := threadCardFrom(t, tasks(), dispatch.ID)
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		// The origin's first turn already listed work_thread directly, before any search.
		recallTools := h.provider.toolsFor(recall.ID)
		if len(recallTools) == 0 || !slices.Contains(recallTools[0], ownertools.WorkThreadName) || slices.Contains(recallTools[0], ownertools.TopicReadName) {
			t.Fatalf("origin first turn tools = %v, want work_thread and no topic_read yet", recallTools)
		}
		originBodies := h.provider.rawBodiesFor(dispatch.ID)
		threadBodies := h.provider.rawBodiesFor(card.TaskID)
		if len(originBodies) == 0 || len(threadBodies) == 0 {
			t.Fatalf("missing wire bodies: origin=%d thread=%d", len(originBodies), len(threadBodies))
		}
		if !wireToolsContain(t, originBodies[0], ownertools.TopicReadName) || !wireToolsContain(t, originBodies[0], ownertools.WorkThreadName) {
			t.Fatalf("the calling turn does not list topic_read and work_thread: %v", h.provider.toolsFor(dispatch.ID)[0])
		}
		assertByteIdenticalPrefix(t, originBodies[0], threadBodies[0], calling, "thread-work check found tools")
		if got := h.foundToolsOf(t, card.TopicID); !slices.Equal(got, originFound) {
			t.Fatalf("thread found tools = %v, want the origin's %v", got, originFound)
		}

		// The thread's next turn keeps them.
		next := h.chat(card.TopicID, "one more question")
		h.client.wait(next.ID, daemonruntime.TaskDone)
		nextBodies := h.provider.rawBodiesFor(next.ID)
		if len(nextBodies) == 0 {
			t.Fatal("the thread's second turn asked its model nothing")
		}
		assertSameWireTools(t, threadBodies[0], nextBodies[0])
		if got := h.foundToolsOf(t, card.TopicID); !slices.Equal(got, originFound) {
			t.Fatalf("thread found tools after its second turn = %v, want %v", got, originFound)
		}
	}
	t.Run("Solo origin with tools found in an earlier turn", func(t *testing.T) {
		h := newSoloHarness(t)
		persisted(t, h, daemonruntime.ConsoleSoloTopicID, "solo-dispatch", h.soloTasks)
	})
	t.Run("ordinary origin with tools found in an earlier turn", func(t *testing.T) {
		h := newSoloHarness(t)
		origin, err := h.rt.store.CreateNamedTopic("Architecture")
		if err != nil {
			t.Fatal(err)
		}
		persisted(t, h, origin.ID, "ordinary-dispatch", func() []daemonruntime.TaskInfo { return h.topicTasks(origin.ID) })
	})

	// The calling run finds topic_read in its first step and starts the thread in its second: the
	// thread's tools are those of the second request, which the conversation has not saved yet.
	sameTurn := func(t *testing.T, h soloHarness, originID string, earlier []string, tasks func() []daemonruntime.TaskInfo) {
		project := t.TempDir()
		prior := h.chat(originID, "context we chose postgres")
		h.client.wait(prior.ID, daemonruntime.TaskDone)
		if len(earlier) > 0 {
			if err := contextcheckpoint.SaveFoundTools(h.rt.runtimePaths.CheckpointRoot, buildConsoleConversationKey(originID), earlier, nil); err != nil {
				t.Fatal(err)
			}
		}
		h.provider.setThreadTask("thread-work check same-turn tools")
		calling := "found-dispatch " + project + " please do the work"
		dispatch := h.chat(originID, calling)
		h.client.wait(dispatch.ID, daemonruntime.TaskDone)
		card := threadCardFrom(t, tasks(), dispatch.ID)
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		originBodies := h.provider.rawBodiesFor(dispatch.ID)
		threadBodies := h.provider.rawBodiesFor(card.TaskID)
		if len(originBodies) != 3 || len(threadBodies) == 0 {
			t.Fatalf("wire bodies: origin=%d (want search, work_thread, answer) thread=%d", len(originBodies), len(threadBodies))
		}
		if wireToolsContain(t, originBodies[0], ownertools.TopicReadName) || !wireToolsContain(t, originBodies[1], ownertools.TopicReadName) {
			t.Fatalf("calling run tools = %v, want topic_read from its second request", h.provider.toolsFor(dispatch.ID))
		}
		for _, name := range earlier {
			if !wireToolsContain(t, originBodies[0], name) {
				t.Fatalf("calling run's first request does not list %s: %v", name, h.provider.toolsFor(dispatch.ID)[0])
			}
		}
		// The thread matches the request that called work_thread, not the run's first.
		assertByteIdenticalPrefix(t, originBodies[1], threadBodies[0], calling, "thread-work check same-turn tools")
		if first := decodeWireRequest(t, originBodies[0]); bytes.Equal(canonicalJSON(t, first.Tools), canonicalJSON(t, decodeWireRequest(t, threadBodies[0]).Tools)) {
			t.Fatal("the thread's tools match the calling run's first request, before its search")
		}
		// The thread starts with what the origin keeps once its turn ends: what the run found (the
		// search finds topic_read among other tools), then what the conversation had.
		threadFound := h.foundToolsOf(t, card.TopicID)
		if !slices.Contains(threadFound, ownertools.TopicReadName) || len(threadFound) <= len(earlier) || !slices.Equal(threadFound[len(threadFound)-len(earlier):], earlier) {
			t.Fatalf("thread found tools = %v, want topic_read among the run's finds, then %v", threadFound, earlier)
		}
		if got := h.foundToolsOf(t, originID); !slices.Equal(got, threadFound) {
			t.Fatalf("origin found tools after its turn = %v, thread's = %v, want the same", got, threadFound)
		}
	}
	t.Run("Solo origin finds a tool in the calling turn", func(t *testing.T) {
		h := newSoloHarness(t)
		sameTurn(t, h, daemonruntime.ConsoleSoloTopicID, nil, h.soloTasks)
	})
	t.Run("ordinary origin finds a tool in the calling turn, beside earlier ones", func(t *testing.T) {
		h := newSoloHarness(t)
		origin, err := h.rt.store.CreateNamedTopic("Architecture")
		if err != nil {
			t.Fatal(err)
		}
		sameTurn(t, h, origin.ID, []string{ownertools.WorkspaceUseName}, func() []daemonruntime.TaskInfo { return h.topicTasks(origin.ID) })
	})

	t.Run("a thread on another route starts without the origin's found tools", func(t *testing.T) {
		h := newSoloHarnessWith(t, configureThreadProfiles)
		project := t.TempDir()
		if err := contextcheckpoint.SaveFoundTools(h.rt.runtimePaths.CheckpointRoot, buildConsoleConversationKey(daemonruntime.ConsoleSoloTopicID), []string{ownertools.TopicReadName}, nil); err != nil {
			t.Fatal(err)
		}
		h.provider.setThreadTask("thread-work audit logs")
		h.provider.mu.Lock()
		h.provider.threadModelProfile = "cheap"
		h.provider.mu.Unlock()

		card := h.dispatch(t, project)
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		dispatchTools := h.provider.toolsFor(card.OriginTaskID)
		if len(dispatchTools) == 0 || !slices.Contains(dispatchTools[0], ownertools.TopicReadName) {
			t.Fatalf("calling turn tools = %v, want topic_read", dispatchTools)
		}
		_, models := h.provider.requestsFor(card.TaskID)
		threadTools := h.provider.toolsFor(card.TaskID)
		if len(threadTools) == 0 || len(models) == 0 || models[0] != "cheap-model" {
			t.Fatalf("thread requests = %d, models = %v, want cheap-model", len(threadTools), models)
		}
		if slices.Contains(threadTools[0], ownertools.TopicReadName) || !slices.Contains(threadTools[0], ownertools.WorkThreadName) {
			t.Fatalf("thread on another route tools = %v, want work_thread and no topic_read", threadTools[0])
		}
		if got := h.foundToolsOf(t, card.TopicID); len(got) != 0 {
			t.Fatalf("thread on another route found tools = %v, want none", got)
		}
	})

	t.Run("an existing thread given more work keeps its own found tools", func(t *testing.T) {
		h := newSoloHarness(t)
		existing, err := h.rt.store.CreateNamedTopic("Existing thread target")
		if err != nil {
			t.Fatal(err)
		}
		root := h.rt.runtimePaths.CheckpointRoot
		if err := contextcheckpoint.SaveFoundTools(root, buildConsoleConversationKey(daemonruntime.ConsoleSoloTopicID), []string{ownertools.TopicReadName}, nil); err != nil {
			t.Fatal(err)
		}
		if err := contextcheckpoint.SaveFoundTools(root, buildConsoleConversationKey(existing.ID), []string{ownertools.WorkspaceUseName}, nil); err != nil {
			t.Fatal(err)
		}
		h.provider.setThreadTask("continue the earlier work")
		h.provider.mu.Lock()
		h.provider.threadTopicID = existing.ID
		h.provider.mu.Unlock()

		card := h.dispatch(t, t.TempDir())
		if !card.Continued || card.TopicID != existing.ID {
			t.Fatalf("card = %+v, want the existing thread continued", card)
		}
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		dispatchTools := h.provider.toolsFor(card.OriginTaskID)
		if len(dispatchTools) == 0 || !slices.Contains(dispatchTools[0], ownertools.TopicReadName) {
			t.Fatalf("calling turn tools = %v, want topic_read", dispatchTools)
		}
		threadTools := h.provider.toolsFor(card.TaskID)
		if len(threadTools) == 0 || slices.Contains(threadTools[0], ownertools.TopicReadName) || !slices.Contains(threadTools[0], ownertools.WorkspaceUseName) {
			t.Fatalf("continued thread tools = %v, want its own workspace_use and no topic_read", threadTools)
		}
		if got := h.foundToolsOf(t, existing.ID); !slices.Equal(got, []string{ownertools.WorkspaceUseName}) {
			t.Fatalf("continued thread found tools = %v, want its own", got)
		}
	})

	t.Run("tool_search off lists work_thread identically across Solo and work thread", func(t *testing.T) {
		h := newSoloHarnessWith(t, func(reader *viper.Viper) {
			reader.Set("tools.tool_search.enabled", false)
		})
		project := t.TempDir()
		h.provider.setThreadTask("thread-work search off check")

		card := h.dispatch(t, project)
		h.client.wait(card.TaskID, daemonruntime.TaskDone)
		h.rt.soloSyncs.Wait()

		soloTools := h.provider.toolsFor(card.OriginTaskID)
		if len(soloTools) == 0 || !slices.Contains(soloTools[0], ownertools.WorkThreadName) {
			t.Fatalf("Solo tools with tool_search off = %v, want work_thread listed", soloTools)
		}
		threadTools := h.provider.toolsFor(card.TaskID)
		if len(threadTools) == 0 || !slices.Contains(threadTools[0], ownertools.WorkThreadName) {
			t.Fatalf("work thread tools with tool_search off = %v, want shared work_thread schema", threadTools)
		}
	})
}

// Checking (8): Incognito origin topic does NOT inherit context and falls back to FT335 note.
func TestWorkThreadIncognitoOriginDoesNotInherit(t *testing.T) {
	h := newSoloHarness(t)
	project := t.TempDir()
	h.provider.setThreadTask("thread-work from incognito")

	// Start an incognito ordinary topic via POST /tasks with Incognito: true.
	var prior daemonruntime.SubmitTaskResponse
	h.client.ok("POST", "/tasks", daemonruntime.SubmitTaskRequest{
		Task:      "incognito-secret-data-555",
		Incognito: true,
		Trigger:   &daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef},
	}, &prior)
	h.client.wait(prior.ID, daemonruntime.TaskDone)
	var incTopic daemonruntime.TopicInfo
	h.client.ok("GET", "/topics/"+prior.TopicID, nil, &incTopic)
	if !incTopic.Incognito {
		t.Fatalf("created topic is not incognito: %+v", incTopic)
	}

	dispatch := h.chat(incTopic.ID, "ordinary-dispatch "+project+" handle private work")
	h.client.wait(dispatch.ID, daemonruntime.TaskDone)

	var card daemonruntime.SoloThread
	for _, task := range h.topicTasks(incTopic.ID) {
		if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard && rec.OriginTaskID == dispatch.ID {
			card = rec
		}
	}
	if card.TaskID == "" {
		t.Fatal("incognito topic did not record a thread card")
	}
	h.client.wait(card.TaskID, daemonruntime.TaskDone)
	h.rt.soloSyncs.Wait()

	// No prefix file persisted, no incognito history in thread request, FT335 note present.
	threadKey := buildConsoleConversationKey(card.TopicID)
	if _, found, err := contextcheckpoint.LoadWorkThreadPrefix(h.rt.runtimePaths.CheckpointRoot, threadKey); err != nil || found {
		t.Fatalf("incognito origin unexpectedly wrote work_thread_prefix.json: found=%v err=%v", found, err)
	}
	reqs, _ := h.provider.requestsFor(card.TaskID)
	if len(reqs) == 0 {
		t.Fatal("thread sent no request")
	}
	if strings.Contains(reqs[0], "incognito-secret-data-555") {
		t.Fatalf("thread inherited incognito origin history:\n%s", reqs[0])
	}
	lastUser := lastUserMessageContent(t, decodeRecordedMessages(t, reqs[0]))
	if !strings.Contains(lastUser, "Origin: topic "+incTopic.ID) {
		t.Fatalf("incognito origin fallback lacked FT335 origin note:\n%s", lastUser)
	}
}

// Regression test for weighted main_loop.candidates: work-thread inheritance must judge route
// equality using the same task ID selection key that acceptTaskWithOptions admits the thread's
// first task on, rather than the empty key (which always picks candidate 0).
func TestWorkThreadInheritanceWeightedMainLoopCandidates(t *testing.T) {
	configureWeightedMainLoop := func(reader *viper.Viper) {
		base := strings.TrimSuffix(reader.GetString("llm.endpoint"), "/v1")
		apiKey := reader.GetString("llm.api_key")
		reader.Set("llm.profiles", map[string]any{
			"cand_a": map[string]any{
				"provider": "openai",
				"model":    "cand-a-model",
				"endpoint": base + "/cand-a/v1",
				"api_key":  apiKey,
			},
			"cand_b": map[string]any{
				"provider": "openai",
				"model":    "cand-b-model",
				"endpoint": base + "/cand-b/v1",
				"api_key":  apiKey,
			},
		})
		reader.Set("llm.routes", map[string]any{
			"main_loop": map[string]any{
				"candidates": []map[string]any{
					{"profile": "cand_a", "weight": 1},
					{"profile": "cand_b", "weight": 1},
				},
			},
		})
	}

	type testCase struct {
		name        string
		originModel string
		threadModel string
		wantInherit bool
	}
	cases := []testCase{
		{name: "origin_a_thread_a_inherits", originModel: "cand-a-model", threadModel: "cand-a-model", wantInherit: true},
		{name: "origin_a_thread_b_no_inherit", originModel: "cand-a-model", threadModel: "cand-b-model", wantInherit: false},
		{name: "origin_b_thread_a_no_inherit", originModel: "cand-b-model", threadModel: "cand-a-model", wantInherit: false},
		{name: "origin_b_thread_b_inherits", originModel: "cand-b-model", threadModel: "cand-b-model", wantInherit: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newSoloHarnessWith(t, configureWeightedMainLoop)
			gen, err := h.rt.captureGeneration()
			if err != nil {
				t.Fatalf("captureGeneration() error = %v", err)
			}
			weightedRoute, err := gen.commonDeps.ResolveLLMRoute(llmutil.RoutePurposeMainLoop)
			gen.release()
			if err != nil {
				t.Fatalf("ResolveLLMRoute(main_loop) error = %v", err)
			}
			if len(weightedRoute.Candidates) != 2 {
				t.Fatalf("main_loop candidates = %d, want 2", len(weightedRoute.Candidates))
			}
			// Confirm empty selection key always resolves to candidate 0 (cand-a-model),
			// which is what previously diverged from admission on cand-b-model.
			if got := llmutil.SelectRouteCandidate(weightedRoute, "").ClientConfig.Model; got != "cand-a-model" {
				t.Fatalf("empty selection key model = %q, want cand-a-model", got)
			}

			keysByModel := map[string][]string{}
			for i := 0; i < 200 && (len(keysByModel["cand-a-model"]) < 2 || len(keysByModel["cand-b-model"]) < 2); i++ {
				key := fmt.Sprintf("console_weighted_%s_%d", tc.name, i)
				selected := llmutil.SelectRouteCandidate(weightedRoute, key)
				m := selected.ClientConfig.Model
				if len(keysByModel[m]) < 2 {
					keysByModel[m] = append(keysByModel[m], key)
				}
			}
			if len(keysByModel["cand-a-model"]) < 2 || len(keysByModel["cand-b-model"]) < 2 {
				t.Fatalf("failed to find two selection keys for each weighted candidate: %#v", keysByModel)
			}
			originKey := keysByModel[tc.originModel][0]
			threadKey := keysByModel[tc.threadModel][1]

			origin, err := h.rt.store.CreateNamedTopic("Weighted origin")
			if err != nil {
				t.Fatal(err)
			}
			project := t.TempDir()
			h.provider.setThreadTask("thread-work weighted task")

			canary := "weighted-origin-canary-" + tc.name
			prior := h.chat(origin.ID, canary)
			h.client.wait(prior.ID, daemonruntime.TaskDone)

			var queueMu sync.Mutex
			queuedIDs := []string{originKey, threadKey}
			h.rt.nextTaskIDFunc = func(time.Time) string {
				queueMu.Lock()
				defer queueMu.Unlock()
				if len(queuedIDs) == 0 {
					return ""
				}
				id := queuedIDs[0]
				queuedIDs = queuedIDs[1:]
				return id
			}

			dispatch := h.chat(origin.ID, "ordinary-dispatch "+project+" weighted check")
			if dispatch.ID != originKey {
				t.Fatalf("dispatch task ID = %q, want %q", dispatch.ID, originKey)
			}
			h.client.wait(dispatch.ID, daemonruntime.TaskDone)

			var card daemonruntime.SoloThread
			for _, task := range h.topicTasks(origin.ID) {
				if rec, ok := solo.ThreadOf(task); ok && rec.Kind == daemonruntime.SoloRecordCard && rec.OriginTaskID == dispatch.ID {
					card = rec
				}
			}
			if card.TaskID == "" {
				t.Fatal("origin topic did not record a thread card")
			}
			if card.TaskID != threadKey {
				t.Fatalf("thread task ID = %q, want %q", card.TaskID, threadKey)
			}
			h.client.wait(card.TaskID, daemonruntime.TaskDone)
			h.rt.soloSyncs.Wait()

			// Verify both origin and thread actually admitted and ran on their expected candidate models.
			var originTask, threadTask daemonruntime.TaskInfo
			h.client.ok("GET", "/tasks/"+dispatch.ID, nil, &originTask)
			h.client.ok("GET", "/tasks/"+card.TaskID, nil, &threadTask)
			if originTask.Model != tc.originModel {
				t.Fatalf("admitted origin model = %q, want %q", originTask.Model, tc.originModel)
			}
			if threadTask.Model != tc.threadModel {
				t.Fatalf("admitted thread model = %q, want %q", threadTask.Model, tc.threadModel)
			}

			// Persisted work_thread_prefix.json presence must match actual admitted route equality.
			threadConvKey := buildConsoleConversationKey(card.TopicID)
			_, foundPrefix, err := contextcheckpoint.LoadWorkThreadPrefix(h.rt.runtimePaths.CheckpointRoot, threadConvKey)
			if err != nil {
				t.Fatalf("LoadWorkThreadPrefix() error = %v", err)
			}
			if foundPrefix != tc.wantInherit {
				t.Fatalf("work_thread_prefix.json found = %t, want %t (origin=%s thread=%s)", foundPrefix, tc.wantInherit, tc.originModel, tc.threadModel)
			}

			originBodies := h.provider.rawBodiesFor(dispatch.ID)
			threadBodies := h.provider.rawBodiesFor(card.TaskID)
			if len(originBodies) == 0 || len(threadBodies) == 0 {
				t.Fatalf("missing wire bodies: origin=%d thread=%d", len(originBodies), len(threadBodies))
			}
			if got := decodeWireRequest(t, originBodies[0]).Model; got != tc.originModel {
				t.Fatalf("origin wire model = %q, want %q", got, tc.originModel)
			}
			if got := decodeWireRequest(t, threadBodies[0]).Model; got != tc.threadModel {
				t.Fatalf("thread wire model = %q, want %q", got, tc.threadModel)
			}

			if tc.wantInherit {
				assertByteIdenticalPrefix(t, originBodies[0], threadBodies[0], "ordinary-dispatch "+project+" weighted check", "thread-work weighted task")
				if threadTask.Task != "thread-work weighted task" {
					t.Fatalf("inherited thread stored task = %q, want exact task without origin note", threadTask.Task)
				}
			} else {
				reqs, _ := h.provider.requestsFor(card.TaskID)
				if len(reqs) == 0 {
					t.Fatal("thread sent no request")
				}
				if strings.Contains(reqs[0], canary) {
					t.Fatalf("different-route weighted thread inherited origin history:\n%s", reqs[0])
				}
				lastUser := lastUserMessageContent(t, decodeRecordedMessages(t, reqs[0]))
				if !strings.Contains(lastUser, "Origin: topic "+origin.ID) || !strings.Contains(lastUser, "topic_read") {
					t.Fatalf("different-route weighted thread lacks FT335 origin note:\n%s", lastUser)
				}
			}
		})
	}
}

// A run submitted on a profile other than the default (the composer's choice for that turn) hands
// it to the thread it starts without a model_profile: the thread is on the run's route, so it
// inherits the run's context, and keeps the profile for its later tasks.
func TestWorkThreadInheritsCallingRunProfileAndPrefix(t *testing.T) {
	for _, origin := range []string{"Solo", "ordinary topic"} {
		t.Run(origin, func(t *testing.T) {
			h := newSoloHarnessWith(t, configureThreadProfiles)
			project := t.TempDir()
			h.provider.setThreadTask("thread-work audit logs")
			originTopicID := daemonruntime.ConsoleSoloTopicID
			if origin != "Solo" {
				originTopicID = h.ownerTopic(t, project)
			}

			prior := h.chatWithProfile(originTopicID, "alt-origin-marker-345", "cheap")
			h.client.wait(prior.ID, daemonruntime.TaskDone)

			dispatchID, card := h.dispatchOn(t, originTopicID, project, "cheap")
			h.client.wait(card.TaskID, daemonruntime.TaskDone)
			h.rt.soloSyncs.Wait()

			if card.ModelProfile != "cheap" {
				t.Fatalf("card.ModelProfile = %q, want cheap", card.ModelProfile)
			}
			topic, ok := h.rt.store.GetTopic(card.TopicID)
			if !ok || topic.ModelProfile != "cheap" {
				t.Fatalf("thread topic = %+v, want ModelProfile=cheap", topic)
			}
			_, originModels := h.provider.requestsFor(dispatchID)
			if len(originModels) == 0 || originModels[0] != "cheap-model" {
				t.Fatalf("calling run models = %v, want cheap-model", originModels)
			}
			originReqs, _ := h.provider.requestsFor(dispatchID)
			if !strings.Contains(originReqs[len(originReqs)-1], `\"model_profile\":\"cheap\"`) {
				t.Fatalf("work_thread result did not report model_profile: %s", originReqs[len(originReqs)-1])
			}

			// Turn 1: on the run's profile, with the run's context and no origin note.
			reqs, models := h.provider.requestsFor(card.TaskID)
			if len(reqs) == 0 || models[0] != "cheap-model" {
				t.Fatalf("thread requests=%d models=%v, want cheap-model", len(reqs), models)
			}
			var first daemonruntime.TaskInfo
			h.client.ok("GET", "/tasks/"+card.TaskID, nil, &first)
			if first.LLMProfile != "cheap" || first.Model != "cheap-model" {
				t.Fatalf("first task = profile %q model %q, want cheap/cheap-model", first.LLMProfile, first.Model)
			}
			if first.Task != "thread-work audit logs" {
				t.Fatalf("first task text = %q, want the task without an origin note", first.Task)
			}
			if !strings.Contains(reqs[0], "alt-origin-marker-345") {
				t.Fatalf("thread did not inherit the origin's history:\n%s", reqs[0])
			}
			if _, found, err := contextcheckpoint.LoadWorkThreadPrefix(h.rt.currentGeneration().paths.CheckpointRoot, buildConsoleConversationKey(card.TopicID)); err != nil || !found {
				t.Fatalf("work thread prefix: found=%v err=%v, want it stored", found, err)
			}

			// Turn 2, submitted without a profile, stays on the thread's.
			followUp := h.chat(card.TopicID, "follow up without profile")
			h.client.wait(followUp.ID, daemonruntime.TaskDone)
			_, models = h.provider.requestsFor(followUp.ID)
			if len(models) != 1 || models[0] != "cheap-model" {
				t.Fatalf("follow-up models = %v, want [cheap-model]", models)
			}
		})
	}
}
