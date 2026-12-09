package topiccontext

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

// CountSnapshot asks the provider to count the conversation's snapshot (several calls, seconds
// each). A request the running task makes meanwhile (ObserveRequest) replaces the row with a newer
// snapshot: the count of the older request is then not saved over it, and the newer snapshot is
// what CountSnapshot returns and what stays stored.
func TestInsight_CountSnapshotOverwritesANewerSnapshot(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "topic_context.json"))
	request, layout := testRequest()
	ctx := llm.WithRequestLayout(WithScope(context.Background(), Scope{ConversationKey: "console:t1", TopicID: "t1"}), layout)

	firstAt := time.Date(2030, 1, 2, 9, 0, 0, 0, time.UTC)
	secondAt := firstAt.Add(30 * time.Second)
	store.ObserveRequest(ctx, request, UsageSample{Scene: "console.loop", RunID: "run-1", InputTokens: 6000, Model: "claude-x", UpdatedAt: firstAt})

	// While the provider counts the first request, the task makes its next request.
	observed := false
	counting := func(_ context.Context, req llm.Request) (int, error) {
		if !observed {
			observed = true
			store.ObserveRequest(ctx, request, UsageSample{Scene: "console.loop", RunID: "run-2", InputTokens: 9000, Model: "claude-x", UpdatedAt: secondAt})
		}
		n := 0
		for _, message := range req.Messages {
			n += 10 + len(messageText(message))
		}
		for _, tool := range req.Tools {
			n += len(tool.Name) + len(tool.Description) + len(tool.ParametersJSON)
		}
		return n, nil
	}
	if _, err := store.CountSnapshot(ctx, "console:t1", counting); err != nil {
		t.Fatalf("CountSnapshot: %v", err)
	}
	if !observed {
		t.Fatal("the count function was never called")
	}

	// The conversation's latest request is the second one: that is the snapshot the store must hold.
	latest, ok, err := store.Snapshot("console:t1")
	if err != nil || !ok {
		t.Fatalf("Snapshot: %v, %v", ok, err)
	}
	if latest.RunID != "run-2" || latest.InputTokens != 9000 || latest.CapturedAt != secondAt.Format(time.RFC3339) {
		t.Fatalf("the count of the earlier request replaced the newer snapshot: run_id %q, input_tokens %d, captured_at %s, method %q (want run-2, 9000, %s)",
			latest.RunID, latest.InputTokens, latest.CapturedAt, latest.Method, secondAt.Format(time.RFC3339))
	}
}
