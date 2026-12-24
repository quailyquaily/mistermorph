package chatcmd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/contextcheckpoint"
	"github.com/quailyquaily/mistermorph/llm"
)

type chatCheckpointTestStore struct {
	checkpoint agent.ContextCheckpoint
	found      bool
	err        error
}

func (s chatCheckpointTestStore) Load(context.Context) (agent.ContextCheckpoint, bool, error) {
	return s.checkpoint, s.found, s.err
}

func (chatCheckpointTestStore) Save(context.Context, int64, agent.ContextCheckpoint) error {
	return errors.New("unexpected Save call")
}

func (chatCheckpointTestStore) Delete(context.Context, int64) error {
	return errors.New("unexpected Delete call")
}

func TestReconcileChatHistoryWithCheckpointFiltersCoveredMessages(t *testing.T) {
	history := []llm.Message{
		{Role: "user", Content: "old question"},
		{Role: "assistant", Content: "old answer"},
		{Role: "user", Content: "new question"},
	}
	boundaries := []string{"turn-1-user", "turn-1-assistant", "turn-2-user"}
	store := chatCheckpointTestStore{
		found: true,
		checkpoint: agent.ContextCheckpoint{
			CoveredThrough: "turn-1-assistant",
		},
	}

	gotHistory, gotBoundaries, err := reconcileChatHistoryWithCheckpoint(
		context.Background(), store, history, boundaries, "",
	)
	if err != nil {
		t.Fatalf("reconcile history: %v", err)
	}
	if len(gotHistory) != 1 || gotHistory[0].Content != "new question" {
		t.Fatalf("history = %#v", gotHistory)
	}
	if len(gotBoundaries) != 1 || gotBoundaries[0] != "turn-2-user" {
		t.Fatalf("boundaries = %#v", gotBoundaries)
	}
}

func TestReconcileChatHistoryWithCheckpointClearsHistoryWhenCurrentInputWasCompacted(t *testing.T) {
	store := chatCheckpointTestStore{
		found: true,
		checkpoint: agent.ContextCheckpoint{
			CoveredThrough: "current-user",
		},
	}

	history, boundaries, err := reconcileChatHistoryWithCheckpoint(
		context.Background(),
		store,
		[]llm.Message{{Role: "user", Content: "previous question"}},
		[]string{"previous-user"},
		"current-user",
	)
	if err != nil {
		t.Fatalf("reconcile history: %v", err)
	}
	if history != nil || boundaries != nil {
		t.Fatalf("history = %#v, boundaries = %#v, want nil", history, boundaries)
	}
}

// A topic's history is rebuilt from its tasks at every turn. A checkpoint whose covered-through
// turn is still there filters the history and stays; one whose turn has left the history is
// expired, and nothing is filtered.
func TestTopicHistoryAfterCheckpoint(t *testing.T) {
	history := []llm.Message{
		{Role: "user", Content: "old question"},
		{Role: "assistant", Content: "old answer"},
		{Role: "user", Content: "new question"},
	}
	boundaries := []string{"turn-1-user", "turn-1-assistant", "turn-2-user"}
	cases := []struct {
		name           string
		coveredThrough string
		inherited      bool
		wantHistory    int
		wantCheckpoint bool
	}{
		{name: "anchor present", coveredThrough: "turn-1-assistant", wantHistory: 1, wantCheckpoint: true},
		{name: "anchor gone", coveredThrough: "turn-0-assistant", wantHistory: 3, wantCheckpoint: false},
		{name: "no boundary", coveredThrough: "", wantHistory: 3, wantCheckpoint: true},
		{name: "anchor in an inherited prefix", coveredThrough: "origin-turn", inherited: true, wantHistory: 3, wantCheckpoint: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			sess := &chatSession{fileStateDir: t.TempDir(), projectID: "ft346"}
			store, err := contextcheckpoint.NewFileStore(sess.contextCheckpointRoot(), sess.conversationKey())
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			if err := store.Save(ctx, 0, agent.ContextCheckpoint{
				Version: 1, Revision: 1, CompactionCount: 1, CreatedAt: now, UpdatedAt: now,
				Message:        llm.Message{Role: "user", Content: "summary"},
				CoveredThrough: tc.coveredThrough,
			}); err != nil {
				t.Fatal(err)
			}
			if tc.inherited {
				if err := contextcheckpoint.SaveWorkThreadPrefix(sess.contextCheckpointRoot(), sess.conversationKey(), contextcheckpoint.WorkThreadPrefix{
					Messages:   []llm.Message{{Role: "user", Content: "origin"}},
					Boundaries: []string{"origin-turn"},
				}); err != nil {
					t.Fatal(err)
				}
			}
			checkpoint, found, err := store.Load(ctx)
			if err != nil || !found {
				t.Fatalf("Load() found = %v, error = %v", found, err)
			}

			gotHistory, gotBoundaries, err := sess.topicHistoryAfterCheckpoint(ctx, store, checkpoint, history, boundaries)
			if err != nil {
				t.Fatal(err)
			}
			if len(gotHistory) != tc.wantHistory || len(gotBoundaries) != tc.wantHistory {
				t.Fatalf("history = %#v, boundaries = %#v, want %d", gotHistory, gotBoundaries, tc.wantHistory)
			}
			if last := gotHistory[len(gotHistory)-1].Content; last != "new question" {
				t.Fatalf("history ends with %q", last)
			}
			if _, found, err := store.Load(ctx); err != nil || found != tc.wantCheckpoint {
				t.Fatalf("checkpoint found = %v, error = %v, want found = %v", found, err, tc.wantCheckpoint)
			}
		})
	}
}

// A checkpoint saved again since it was read is not the one that outlived the history: it stays.
func TestTopicHistoryAfterCheckpointKeepsANewerCheckpoint(t *testing.T) {
	ctx := context.Background()
	sess := &chatSession{fileStateDir: t.TempDir(), projectID: "ft346"}
	store, err := contextcheckpoint.NewFileStore(sess.contextCheckpointRoot(), sess.conversationKey())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	stale := agent.ContextCheckpoint{
		Version: 1, Revision: 1, CompactionCount: 1, CreatedAt: now, UpdatedAt: now,
		Message: llm.Message{Role: "user", Content: "summary"}, CoveredThrough: "turn-0-assistant",
	}
	if err := store.Save(ctx, 0, stale); err != nil {
		t.Fatal(err)
	}
	newer := stale
	newer.Revision, newer.CoveredThrough = 2, "turn-1-user"
	if err := store.Save(ctx, 1, newer); err != nil {
		t.Fatal(err)
	}
	history, _, err := sess.topicHistoryAfterCheckpoint(ctx, store, stale, []llm.Message{{Role: "user", Content: "question"}}, []string{"turn-1-user"})
	if err != nil || len(history) != 1 {
		t.Fatalf("history = %#v, error = %v", history, err)
	}
	if checkpoint, found, err := store.Load(ctx); err != nil || !found || checkpoint.Revision != 2 {
		t.Fatalf("checkpoint = %#v, found = %v, error = %v, want the newer one kept", checkpoint, found, err)
	}
}
