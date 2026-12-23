package taskruntime

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/internal/domainjournal"
	"github.com/quailyquaily/mistermorph/internal/jobrefs"
	"github.com/quailyquaily/mistermorph/internal/memories"
	"github.com/quailyquaily/mistermorph/internal/memorytools"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

// saveSteerMemory saves a memory of the owner's in the harness's store, before the run.
func saveSteerMemory(t *testing.T, h *steerHarness, name, description, body string) string {
	t.Helper()
	store, err := memories.Open(context.Background(), h.memoryDB)
	if err != nil {
		t.Fatalf("memories.Open() error = %v", err)
	}
	defer store.Close()
	saved, err := store.Save(context.Background(), audience.Owner(), memories.Draft{
		Subject: "owner", Name: name, Type: memories.TypeFeedback, Description: description, Body: body,
	})
	if err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	return saved.Memory.ID
}

func steerMemoryIDs(t *testing.T, h *steerHarness) []string {
	t.Helper()
	store, err := memories.Open(context.Background(), h.memoryDB)
	if err != nil {
		t.Fatalf("memories.Open() error = %v", err)
	}
	defer store.Close()
	items, _, err := store.Search(context.Background(), audience.Owner(), memories.SearchOptions{})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	var ids []string
	for _, m := range items {
		ids = append(ids, m.ID)
	}
	return ids
}

// What a steer run reads after mister_morph_meta: the saved memories found for the steered message
// and the turns before it, the task's job references and its own notes (the topic's workspace and
// role), then the steer notes and the message. Nothing before mister_morph_meta moves.
func TestSteerRunReadsTheRunsNotesAndSavedMemories(t *testing.T) {
	h := newSteerHarnessWith(t, steerHarnessOptions{toolSearch: true, stubs: []string{"read_file", "bash", "work_thread"}, memories: true})
	saveSteerMemory(t, h, "release-notes", "Release notes by DM", "DM release notes to the owner.")
	saveSteerMemory(t, h, "tea", "Likes tea", "The owner drinks green tea.")
	store, err := contextcheckpoint.NewFileStore(h.stateDir, "tg:42")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.Save(context.Background(), 0, agent.ContextCheckpoint{
		Version: 1, Revision: 1, CompactionCount: 1, CreatedAt: now, UpdatedAt: now,
		Message: llm.Message{Role: "user", Content: `{"context_checkpoint":{"summary":"Earlier: the user is planning a launch."}}`},
	}); err != nil {
		t.Fatal(err)
	}
	workspaceNote := "[[ Attached Workspace ]]\nThis topic's workspace is /srv/launch. Use it as workspace_dir for work_thread."
	roleNote := "[[ Topic Role ]]\nYou are the release manager: be brief."
	notes := []string{workspaceNote, roleNote}
	// The steered message says little on its own: the turn before it is what it is about.
	h.steerDuringFirstCall("ok, and who gets them?")
	h.steerScript = func(int, llm.Request) llm.Result {
		return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] The owner, by DM."}`}
	}
	if _, err := h.run(RunRequest{
		Task: "Write the launch plan",
		History: []llm.Message{
			{Role: "user", Content: "how do release notes go out?"},
			{Role: "assistant", Content: "I will check."},
		},
		CurrentMessage:         &llm.Message{Role: "user", Content: "Write the launch plan"},
		Meta:                   map[string]any{"trigger": "telegram"},
		AfterHistoryNotes:      notes,
		ContextCheckpointStore: store,
		JobReferences: &jobrefs.Resolved{ResolvedAt: "2026-12-23T10:00:00Z", Jobs: []jobrefs.Job{
			{Ref: "job:weekly-digest", ID: "weekly-digest", Title: "Weekly digest", Kind: "cron", Instructions: "Write the digest."},
		}},
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !reflect.DeepEqual(notes, []string{workspaceNote, roleNote}) {
		t.Fatalf("the request's notes were changed: %q", notes)
	}
	mainReqs, steerReqs, replies := h.snapshot()
	if len(mainReqs) != 1 || len(steerReqs) != 1 {
		t.Fatalf("task model calls = %d, steer model calls = %d, want 1 and 1", len(mainReqs), len(steerReqs))
	}
	if len(replies) != 1 || replies[0].Status != runtimecontrol.SteerReplied || replies[0].Text != "The owner, by DM." {
		t.Fatalf("replies = %+v", replies)
	}
	mainReq, steerReq := mainReqs[0], steerReqs[0]

	// The cached prefix: what the cache key is derived from, the tools, and every message up to
	// *metaMessageIndex - 1 (system, checkpoint, history), byte for byte.
	if steerReq.Model != mainReq.Model || steerReq.Scene != mainReq.Scene || steerReq.Scene != "telegram.loop" || steerReq.SessionID != mainReq.SessionID {
		t.Fatalf("steer request model/scene/session = %q/%q/%q, want the task's %q/%q/%q", steerReq.Model, steerReq.Scene, steerReq.SessionID, mainReq.Model, mainReq.Scene, mainReq.SessionID)
	}
	if got, want := mustJSON(t, steerReq.Tools), mustJSON(t, mainReq.Tools); got != want {
		t.Fatalf("steer tools differ from the task's:\nsteer=%s\ntask =%s", got, want)
	}
	mainMeta, steerMeta := metaIndexOf(t, mainReq), metaIndexOf(t, steerReq)
	if mainMeta != steerMeta || mainMeta != 4 {
		t.Fatalf("meta index: task %d, steer %d, want 4 (system, checkpoint, two history messages)", mainMeta, steerMeta)
	}
	for i := 0; i < mainMeta; i++ {
		if !reflect.DeepEqual(mainReq.Messages[i], steerReq.Messages[i]) || mustJSON(t, mainReq.Messages[i]) != mustJSON(t, steerReq.Messages[i]) {
			t.Fatalf("message[%d] differs:\ntask =%s\nsteer=%s", i, mustJSON(t, mainReq.Messages[i]), mustJSON(t, steerReq.Messages[i]))
		}
	}
	if mustJSON(t, mainReq.Messages[:mainMeta]) != mustJSON(t, steerReq.Messages[:steerMeta]) {
		t.Fatal("the prefix before mister_morph_meta differs")
	}
	for i, message := range steerReq.Messages[:steerMeta] {
		// (The system prompt's memory rules name the saved memories note; the memories are not in it.)
		for _, later := range []string{"DM release notes to the owner.", "[[ Attached Workspace ]]", "[[ Topic Role ]]", "[[ Steer Reply ]]", "mister_morph_job_references"} {
			if strings.Contains(message.Content, later) {
				t.Fatalf("prefix message[%d] carries %q", i, later)
			}
		}
	}

	// After mister_morph_meta, in order: saved memories, job references, the task's notes, the
	// steer notes, the steered message.
	tail := steerReq.Messages[steerMeta+1:]
	if len(tail) != 7 {
		t.Fatalf("steer messages after meta = %d, want 7: %+v", len(tail), tail)
	}
	for i, message := range tail {
		if message.Role != "user" {
			t.Fatalf("steer tail[%d] role = %q", i, message.Role)
		}
	}
	memoriesNote := tail[0].Content
	if !strings.HasPrefix(memoriesNote, "[[ Saved Memories ]]") || !strings.Contains(memoriesNote, "DM release notes to the owner.") || !strings.Contains(memoriesNote, "The owner drinks green tea.") {
		t.Fatalf("steer tail[0] = %q, want the saved memories", memoriesNote)
	}
	// Found with the steered message together with the turn before it: "ok, and who gets them?"
	// alone names no memory.
	if !regexp.MustCompile(`name="release-notes"[^>]*relevant="true">`).MatchString(memoriesNote) ||
		strings.Count(memoriesNote, `relevant="true">`) != 1 || strings.Index(memoriesNote, "DM release notes") > strings.Index(memoriesNote, "green tea") {
		t.Fatalf("saved memories = %q, want the release notes memory first, as the one the turn is about", memoriesNote)
	}
	if !strings.Contains(tail[1].Content, "mister_morph_job_references") || !strings.Contains(tail[1].Content, "weekly-digest") {
		t.Fatalf("steer tail[1] = %q, want the task's job references", tail[1].Content)
	}
	if tail[2].Content != workspaceNote || tail[3].Content != roleNote {
		t.Fatalf("steer tail[2:4] = %q, %q, want the task's notes", tail[2].Content, tail[3].Content)
	}
	if !strings.HasPrefix(tail[4].Content, "[[ Main Task State ]]") || !strings.HasPrefix(tail[5].Content, "[[ Steer Reply ]]") {
		t.Fatalf("steer tail[4:6] = %.40q, %.40q, want the steer notes after the task's", tail[4].Content, tail[5].Content)
	}
	if tail[6].Content != "ok, and who gets them?" {
		t.Fatalf("steer current message = %+v", tail[6])
	}
	for _, name := range []string{memorytools.SearchName, memorytools.JournalSearchName, memorytools.JournalReadName, memorytools.SaveName} {
		if !strings.Contains(tail[5].Content, name) {
			t.Errorf("role note misses %s:\n%s", name, tail[5].Content)
		}
	}
	if strings.Contains(tail[5].Content, memorytools.ForgetName) {
		t.Errorf("role note names memory_forget:\n%s", tail[5].Content)
	}
	for _, message := range steerReq.Messages {
		if strings.Contains(message.Content, "Nothing has been saved to memory for several turns") {
			t.Fatal("the steer run carries the reminder to save memories")
		}
	}

	// The task's own request has the same notes, with its own memories note, and none of the steer's.
	mainTail := mainReq.Messages[mainMeta+1:]
	if len(mainTail) != 5 || !strings.HasPrefix(mainTail[0].Content, "[[ Saved Memories ]]") || !reflect.DeepEqual(mainTail[1], tail[1]) ||
		mainTail[2].Content != workspaceNote || mainTail[3].Content != roleNote || mainTail[4].Content != "Write the launch plan" {
		t.Fatalf("task messages after meta = %+v", mainTail)
	}
}

// The memory and journal lookups run in a steer run, as the real tools; memory_forget does not.
func TestSteerRunLooksUpMemoriesAndTheJournal(t *testing.T) {
	setup := func(t *testing.T, readOnly bool) (h *steerHarness, memoryID string) {
		h = newSteerHarnessWith(t, steerHarnessOptions{memories: true, memoriesReadOnly: readOnly})
		memoryID = saveSteerMemory(t, h, "release-notes", "Release notes by DM", "DM release notes to the owner.")
		journal, err := domainjournal.New(domainjournal.JournalOptions{Dir: h.journalDir})
		if err != nil {
			t.Fatalf("domainjournal.New() error = %v", err)
		}
		if _, err := journal.Append(domainjournal.Event{
			ID: "evt_1", Time: "2026-10-01T10:00:00Z", Domain: "task", Type: "task_upsert", SchemaVersion: 1,
			Trace:   domainjournal.Trace{TaskID: "t1"},
			Payload: json.RawMessage(`{"task":{"id":"t1","task":"budget review for friday","status":"queued"}}`),
		}); err != nil {
			t.Fatalf("Append() error = %v", err)
		}
		_ = journal.Close()
		return h, memoryID
	}
	roleNoteOf := func(t *testing.T, req llm.Request) string {
		t.Helper()
		for _, message := range req.Messages {
			if strings.HasPrefix(message.Content, "[[ Steer Reply ]]") {
				return message.Content
			}
		}
		t.Fatal("the steer request has no role note")
		return ""
	}
	lookups := []struct {
		tool string
		args map[string]any
		want string
	}{
		{memorytools.SearchName, map[string]any{"query": "release"}, "DM release notes to the owner."},
		{memorytools.JournalSearchName, map[string]any{"query": "budget"}, "budget review for friday"},
		{memorytools.JournalReadName, map[string]any{"seq": 1}, "budget review for friday"},
	}
	for _, readOnly := range []bool{false, true} {
		for _, tc := range lookups {
			name := tc.tool
			if readOnly {
				name += " in a read-only run"
			}
			t.Run(name, func(t *testing.T) {
				h, _ := setup(t, readOnly)
				h.steerDuringFirstCall("what did we say about this?")
				var observation string
				h.steerScript = func(call int, req llm.Request) llm.Result {
					if call == 1 {
						return steerToolCall(tc.tool, tc.args)
					}
					observation = req.Messages[len(req.Messages)-1].Content
					return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] Here is what I found."}`}
				}
				if _, err := h.run(RunRequest{Task: "Write the launch plan", Meta: map[string]any{"trigger": "telegram"}}); err != nil {
					t.Fatalf("Run() error = %v", err)
				}
				mainReqs, steerReqs, replies := h.snapshot()
				if len(steerReqs) != 2 {
					t.Fatalf("steer model calls = %d, want 2", len(steerReqs))
				}
				if !strings.Contains(observation, tc.want) || strings.Contains(observation, "cannot run inside a steer reply") {
					t.Fatalf("observation = %q, want the tool's own result with %q", observation, tc.want)
				}
				// The lookup handled the message: the task is not asked to apply it.
				if len(mainReqs) != 1 {
					t.Fatalf("task model calls = %d, want 1", len(mainReqs))
				}
				if len(replies) != 1 || replies[0].Status != runtimecontrol.SteerReplied || replies[0].Text != "Here is what I found." {
					t.Fatalf("replies = %+v", replies)
				}
				role := roleNoteOf(t, steerReqs[0])
				for _, allowed := range []string{memorytools.SearchName, memorytools.JournalSearchName, memorytools.JournalReadName} {
					if !strings.Contains(role, allowed) {
						t.Errorf("role note misses %s:\n%s", allowed, role)
					}
				}
				if strings.Contains(role, memorytools.ForgetName) {
					t.Errorf("role note names memory_forget:\n%s", role)
				}
				if strings.Contains(role, memorytools.SaveName) == readOnly {
					t.Errorf("role note names memory_save = %v in a run with read-only = %v:\n%s", !readOnly, readOnly, role)
				}
			})
		}
	}

	t.Run("memory_forget is refused and the message left to the task", func(t *testing.T) {
		h, memoryID := setup(t, false)
		h.steerDuringFirstCall("forget what you know about release notes")
		var observation string
		h.steerScript = func(call int, req llm.Request) llm.Result {
			if call == 1 {
				return steerToolCall(memorytools.ForgetName, map[string]any{"id": memoryID})
			}
			observation = req.Messages[len(req.Messages)-1].Content
			return llm.Result{Text: `{"type":"final","output":"[MAIN_TASK:CONTINUE] Forgotten."}`}
		}
		if _, err := h.run(RunRequest{Task: "Write the launch plan", Meta: map[string]any{"trigger": "telegram"}}); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		mainReqs, steerReqs, replies := h.snapshot()
		if len(steerReqs) != 2 {
			t.Fatalf("steer model calls = %d, want 2: a refused call does not end the steer run", len(steerReqs))
		}
		if !strings.Contains(observation, "memory_forget cannot run inside a steer reply") {
			t.Fatalf("observation = %q, want the steer refusal", observation)
		}
		if ids := steerMemoryIDs(t, h); len(ids) != 1 || ids[0] != memoryID {
			t.Fatalf("memories after the steer run = %v, want %s kept", ids, memoryID)
		}
		if len(replies) != 1 || replies[0].Status != runtimecontrol.SteerReplied {
			t.Fatalf("replies = %+v", replies)
		}
		// Whatever header the reply has, the task applies the message.
		if len(mainReqs) != 2 {
			t.Fatalf("task model calls = %d, want 2: the task applies the message", len(mainReqs))
		}
		note := mainReqs[1].Messages[len(mainReqs[1].Messages)-1].Content
		for _, want := range []string{"[[ Runtime Steer ]]", "forget what you know about release notes", "memory_forget: blocked, not run"} {
			if !strings.Contains(note, want) {
				t.Errorf("the task's steer note misses %q:\n%s", want, note)
			}
		}
	})

	t.Run("what the run has decides what the role note allows", func(t *testing.T) {
		for _, readOnly := range []bool{false, true} {
			reg := memoryToolRegistry(readOnly)
			has := steerRunToolsOf(reg, false, false, readOnly)
			want := []string{memorytools.JournalReadName, memorytools.JournalSearchName, memorytools.SearchName}
			if !readOnly {
				want = []string{memorytools.JournalReadName, memorytools.JournalSearchName, memorytools.SaveName, memorytools.SearchName}
			}
			if !reflect.DeepEqual(has.Allowed, want) || has.MemorySave == readOnly {
				t.Errorf("read-only %v: steerRunToolsOf() = %+v, want allowed %v", readOnly, has, want)
			}
		}
		// A run that still has memory_save registered but may not save does not offer it.
		if has := steerRunToolsOf(memoryToolRegistry(false), false, false, true); has.MemorySave || strings.Contains(strings.Join(has.Allowed, ","), memorytools.SaveName) ||
			!strings.Contains(strings.Join(has.Allowed, ","), memorytools.SearchName) {
			t.Errorf("steerRunToolsOf() of a read-only run = %+v", has)
		}
	})
}

// memoryToolRegistry is a registry with the memory and journal tools AttachMemories registers.
func memoryToolRegistry(readOnly bool) *tools.Registry {
	reg := tools.NewRegistry()
	for _, tool := range memorytools.New(memorytools.Deps{JournalDir: "-", ReadOnly: readOnly}) {
		reg.Register(tool)
	}
	return reg
}
