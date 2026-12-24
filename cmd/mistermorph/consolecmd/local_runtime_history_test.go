package consolecmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/llm"
)

// The run's history carries each finished turn's tool record; the lightweight decision and a
// steer's reply go by the conversation alone.
func TestConsoleRunHistoryHasToolRecordsAndTheConversationHasNone(t *testing.T) {
	store, err := daemonruntime.NewConsoleFileStore(daemonruntime.ConsoleFileStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().UTC().Add(-time.Hour)
	finished := created.Add(time.Minute)
	if err := store.Upsert(daemonruntime.TaskInfo{
		ID: "t1", TopicID: "topic", Task: "ask the coder", Status: daemonruntime.TaskDone, CreatedAt: created, FinishedAt: &finished,
		Result: map[string]any{
			"final": map[string]any{"output": "started"},
			"trace": map[string]any{"entries": []any{map[string]any{"event": map[string]any{
				"kind": "tool_done", "tool_name": "coder", "args": map[string]any{"coder": "codex"}, "text": "started\n\nKIWI",
			}}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	r := &consoleLocalRuntime{store: store}
	job := consoleLocalTaskJob{TaskID: "t2", TopicID: "topic", CreatedAt: time.Now().UTC()}
	kinds := func(items []chathistory.ChatHistoryItem) (out []string) {
		for _, item := range items {
			out = append(out, item.Kind)
		}
		return out
	}
	run := r.loadConsoleRunHistory(job)
	if got := kinds(run); len(got) != 3 || got[1] != chathistory.KindToolRecord {
		t.Fatalf("run history kinds = %v", got)
	}
	if got := kinds(r.loadConsoleTopicHistory(job)); len(got) != 2 || got[0] != chathistory.KindInboundUser || got[1] != chathistory.KindOutboundAgent {
		t.Fatalf("conversation kinds = %v", got)
	}
}

// A run's history is append-only: past the six turns the short requests beside a run go by, each
// turn's main request still starts with the conversation's first message, byte for byte, and only
// grows at its end.
func TestConsoleRunHistoryIsAppendOnlyOnTheWire(t *testing.T) {
	h := newSoloHarness(t)
	topicID := h.ownerTopic(t, t.TempDir())
	const turns = 10
	var firstHistory []json.RawMessage
	for turn := 1; turn <= turns; turn++ {
		sent := h.chat(topicID, fmt.Sprintf("append-only-turn-%02d", turn))
		h.client.wait(sent.ID, daemonruntime.TaskDone)
		bodies := h.provider.rawBodiesFor(sent.ID)
		if len(bodies) == 0 {
			t.Fatalf("turn %d sent no request", turn)
		}
		req := decodeWireRequest(t, bodies[0])
		meta := metaIndexOfWireMessages(t, req.Messages)
		// messages[0] is the system prompt; the history runs from messages[1] to the run's meta.
		history := req.Messages[1:meta]
		if turn == 1 {
			if len(history) != 0 {
				t.Fatalf("turn 1 has %d history messages, want none", len(history))
			}
			continue
		}
		if len(history) <= len(firstHistory) {
			t.Fatalf("turn %d has %d history messages, turn %d had %d: the history did not grow", turn, len(history), turn-1, len(firstHistory))
		}
		for i, message := range firstHistory {
			if !bytes.Equal(message, history[i]) {
				t.Fatalf("turn %d: history message %d changed:\nwas %s\nnow %s", turn, i, message, history[i])
			}
		}
		if _, text := messageTextOfWire(t, history[0]); !strings.Contains(text, "append-only-turn-01") {
			t.Fatalf("turn %d: history starts with %q, want the first turn", turn, text)
		}
		firstHistory = history
	}

	// The requests beside a run still go by the last six turns alone.
	next := consoleLocalTaskJob{TaskID: "next", TopicID: topicID, CreatedAt: time.Now().UTC().Add(time.Minute)}
	tail := h.rt.loadConsoleTopicHistory(next)
	inbound := 0
	for _, item := range tail {
		if item.Kind == chathistory.KindInboundUser {
			inbound++
		}
	}
	if inbound != consoleHistoryRestoreTaskLimit || !strings.Contains(tail[0].Text, fmt.Sprintf("append-only-turn-%02d", turns-consoleHistoryRestoreTaskLimit+1)) {
		t.Fatalf("bounded history = %d turns starting %q, want the last %d", inbound, tail[0].Text, consoleHistoryRestoreTaskLimit)
	}
	run := h.rt.loadConsoleRunHistory(next)
	if !strings.Contains(run[0].Text, "append-only-turn-01") {
		t.Fatalf("run history starts with %q, want the first turn", run[0].Text)
	}
}

// A work thread started after its calling run compacted inherits the run's context as it is now:
// the new checkpoint, and of the snapshot's prefix what the checkpoint does not cover.
func TestWorkThreadOriginAfterCompaction(t *testing.T) {
	message := func(text string) llm.Message { return llm.Message{Role: "user", Content: text} }
	snapshot := func() *workThreadOriginSnapshot {
		return &workThreadOriginSnapshot{
			TopicID:             "origin",
			ConversationKey:     "console:origin",
			HasOriginCheckpoint: true,
			OriginCheckpoint:    agent.ContextCheckpoint{Revision: 1, CoveredThrough: "b0"},
			PrefixMessages:      []llm.Message{message("m1"), message("m2"), message("m3"), message("calling")},
			PrefixBoundaries:    []string{"b1", "b2", "b3", "current"},
		}
	}
	for _, tt := range []struct {
		name         string
		checkpoint   agent.ContextCheckpoint
		found        bool
		wantSame     bool
		wantMessages []string
		wantRevision int64
	}{
		{name: "no checkpoint stored", wantSame: true},
		{name: "the snapshot's own checkpoint", checkpoint: agent.ContextCheckpoint{Revision: 1, CoveredThrough: "b0"}, found: true, wantSame: true},
		{name: "compacted through a prefix message", checkpoint: agent.ContextCheckpoint{Revision: 2, CoveredThrough: "b2"}, found: true, wantMessages: []string{"m3", "calling"}, wantRevision: 2},
		{name: "compacted through the calling message", checkpoint: agent.ContextCheckpoint{Revision: 2, CoveredThrough: "current"}, found: true, wantMessages: nil, wantRevision: 2},
		{name: "covers through a message the prefix does not hold", checkpoint: agent.ContextCheckpoint{Revision: 2, CoveredThrough: "elsewhere"}, found: true, wantSame: true},
		{name: "checkpoint without a boundary", checkpoint: agent.ContextCheckpoint{Revision: 2}, found: true, wantSame: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			origin := snapshot()
			got := workThreadOriginAfterCompaction(origin, tt.checkpoint, tt.found)
			if len(origin.PrefixMessages) != 4 || origin.OriginCheckpoint.Revision != 1 {
				t.Fatalf("the shared snapshot was changed: %+v", origin)
			}
			if tt.wantSame {
				if got != origin {
					t.Fatalf("origin = %+v, want the snapshot unchanged", got)
				}
				return
			}
			var texts []string
			for _, m := range got.PrefixMessages {
				texts = append(texts, m.Content)
			}
			if !slices.Equal(texts, tt.wantMessages) || len(got.PrefixBoundaries) != len(got.PrefixMessages) {
				t.Fatalf("prefix = %v (boundaries %v), want %v", texts, got.PrefixBoundaries, tt.wantMessages)
			}
			if !got.HasOriginCheckpoint || got.OriginCheckpoint.Revision != tt.wantRevision {
				t.Fatalf("checkpoint = %+v, want revision %d", got.OriginCheckpoint, tt.wantRevision)
			}
		})
	}
	// A snapshot taken without a checkpoint takes the one the run has written since.
	origin := snapshot()
	origin.HasOriginCheckpoint = false
	origin.OriginCheckpoint = agent.ContextCheckpoint{}
	got := workThreadOriginAfterCompaction(origin, agent.ContextCheckpoint{Revision: 1, CoveredThrough: "b1"}, true)
	if got == origin || !got.HasOriginCheckpoint || len(got.PrefixMessages) != 3 {
		t.Fatalf("origin = %+v, want the new checkpoint and the three messages after b1", got)
	}
}
