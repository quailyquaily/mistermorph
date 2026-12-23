package contextcheckpoint

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/topicstate"
	"github.com/quailyquaily/mistermorph/llm"
)

func testCheckpoint(rev int64, coveredThrough, content string) agent.ContextCheckpoint {
	now := time.Now().UTC()
	return agent.ContextCheckpoint{
		Version:         1,
		Revision:        rev,
		Message:         llm.Message{Role: "user", Content: content},
		CoveredThrough:  coveredThrough,
		CompactionCount: int(rev),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}

func testHistoryItem(id, text string) chathistory.ChatHistoryItem {
	return chathistory.ChatHistoryItem{
		Channel:   "console",
		Kind:      chathistory.KindInboundUser,
		ChatID:    "console:thread-1",
		MessageID: id,
		Text:      text,
	}
}

func TestWorkThreadPrefixLifecycleAndCompactionFolding(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	key := "console:thread-1"

	prefix := WorkThreadPrefix{
		Version: 1,
		Messages: []llm.Message{
			{Role: "user", Content: `{"text":"origin-1"}`},
			{Role: "assistant", Content: `{"type":"final","output":"origin-reply-1"}`},
			{Role: "user", Content: `{"text":"origin-calling-turn"}`},
		},
		Boundaries: []string{"origin:b1", "origin:b2", "origin:b3"},
	}
	if err := SaveWorkThreadPrefix(root, key, prefix); err != nil {
		t.Fatalf("SaveWorkThreadPrefix() error = %v", err)
	}

	// Verify file lives inside topics/<key>/work_thread_prefix.json.
	wantPath := filepath.Join(root, "topics", topicstate.Key(key), workThreadPrefixFileName)
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("prefix file not found at %s: %v", wantPath, err)
	}

	// 1. No checkpoint yet: full prefix prepended ahead of thread history.
	t1 := testHistoryItem("t1", "thread turn 1")
	t2 := testHistoryItem("t2", "thread turn 2")
	current := testHistoryItem("t3", "thread turn 3")
	prepared, err := PrepareHistory(ctx, root, key, []chathistory.ChatHistoryItem{t1, t2}, current)
	if err != nil {
		t.Fatalf("PrepareHistory() error = %v", err)
	}
	if len(prepared.PrefixMessages) != 3 || len(prepared.PrefixBoundaries) != 3 {
		t.Fatalf("PrefixMessages=%d PrefixBoundaries=%d, want 3", len(prepared.PrefixMessages), len(prepared.PrefixBoundaries))
	}
	if len(prepared.History) != 2 {
		t.Fatalf("History=%d, want 2", len(prepared.History))
	}

	// 2. Partial compaction covering origin:b1 -> drops M0, keeps M1+M2, keeps all thread history.
	if err := prepared.Store.Save(ctx, 0, testCheckpoint(1, "origin:b1", "checkpoint-partial")); err != nil {
		t.Fatalf("Save partial checkpoint: %v", err)
	}
	prepared, err = PrepareHistory(ctx, root, key, []chathistory.ChatHistoryItem{t1, t2}, current)
	if err != nil {
		t.Fatalf("PrepareHistory after partial compaction: %v", err)
	}
	if len(prepared.PrefixMessages) != 2 || prepared.PrefixBoundaries[0] != "origin:b2" || prepared.PrefixBoundaries[1] != "origin:b3" {
		t.Fatalf("after partial compaction prefix = %+v (%v), want [b2, b3]", prepared.PrefixMessages, prepared.PrefixBoundaries)
	}
	if len(prepared.History) != 2 {
		t.Fatalf("thread history filtered unexpectedly: %d", len(prepared.History))
	}
	// Checkpoint must still exist (not outlived).
	if cp, ok, err := prepared.Store.Load(ctx); err != nil || !ok || cp.CoveredThrough != "origin:b1" {
		t.Fatalf("checkpoint = %+v ok=%v err=%v", cp, ok, err)
	}

	// 3. Compaction covering through last prefix boundary origin:b3 -> stops prepending prefix, keeps checkpoint alive across runs.
	if err := prepared.Store.Save(ctx, 1, testCheckpoint(2, "origin:b3", "checkpoint-full-prefix")); err != nil {
		t.Fatalf("Save full-prefix checkpoint: %v", err)
	}
	for run := 0; run < 2; run++ {
		prepared, err = PrepareHistory(ctx, root, key, []chathistory.ChatHistoryItem{t1, t2}, current)
		if err != nil {
			t.Fatalf("PrepareHistory run %d after full prefix compaction: %v", run, err)
		}
		if len(prepared.PrefixMessages) != 0 || len(prepared.PrefixBoundaries) != 0 {
			t.Fatalf("run %d: prefix still prepended after full fold: %+v", run, prepared.PrefixMessages)
		}
		if len(prepared.History) != 2 {
			t.Fatalf("run %d: thread history = %d, want 2", run, len(prepared.History))
		}
		if cp, ok, err := prepared.Store.Load(ctx); err != nil || !ok || cp.CoveredThrough != "origin:b3" {
			t.Fatalf("run %d: checkpoint prematurely expired: %+v ok=%v err=%v", run, cp, ok, err)
		}
	}

	// 4. Compaction covering through native thread boundary t1 -> deletes prefix file, filters thread history after t1.
	t1Boundary := chathistory.BoundaryForItem(t1)
	if err := prepared.Store.Save(ctx, 2, testCheckpoint(3, t1Boundary, "checkpoint-native")); err != nil {
		t.Fatalf("Save native checkpoint: %v", err)
	}
	prepared, err = PrepareHistory(ctx, root, key, []chathistory.ChatHistoryItem{t1, t2}, current)
	if err != nil {
		t.Fatalf("PrepareHistory after native compaction: %v", err)
	}
	if len(prepared.PrefixMessages) != 0 {
		t.Fatalf("prefix messages = %d, want 0", len(prepared.PrefixMessages))
	}
	if len(prepared.History) != 1 || prepared.History[0].MessageID != "t2" {
		t.Fatalf("thread history = %+v, want [t2]", prepared.History)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Fatalf("work_thread_prefix.json was not removed after native compaction (err=%v)", err)
	}
}

func TestWorkThreadPrefixWithSeededOriginCheckpointSurvivesPrepareHistory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	key := "console:thread-seeded"

	originCP := testCheckpoint(4, "origin:old-covered", "origin summary checkpoint")
	if err := SeedWorkThreadCheckpoint(ctx, root, key, originCP); err != nil {
		t.Fatalf("SeedWorkThreadCheckpoint() error = %v", err)
	}
	prefix := WorkThreadPrefix{
		Version:              1,
		Messages:             []llm.Message{{Role: "user", Content: `{"text":"calling"}`}},
		Boundaries:           []string{"origin:calling"},
		SeededCheckpoint:     true,
		SeededCoveredThrough: originCP.CoveredThrough,
	}
	if err := SaveWorkThreadPrefix(root, key, prefix); err != nil {
		t.Fatalf("SaveWorkThreadPrefix() error = %v", err)
	}

	// Thread has NO history yet, and origin:old-covered is not in threadHistory or prefix.Boundaries.
	// PrepareHistory must NOT expire the seeded checkpoint.
	prepared, err := PrepareHistory(ctx, root, key, nil, testHistoryItem("t1", "first thread task"))
	if err != nil {
		t.Fatalf("PrepareHistory() error = %v", err)
	}
	cp, ok, err := prepared.Store.Load(ctx)
	if err != nil || !ok {
		t.Fatalf("seeded checkpoint was expired or missing: ok=%v err=%v", ok, err)
	}
	if cp.Revision != 1 || cp.Message.Content != "origin summary checkpoint" || cp.CoveredThrough != "origin:old-covered" {
		t.Fatalf("seeded checkpoint = %+v", cp)
	}
	if len(prepared.PrefixMessages) != 1 || prepared.PrefixBoundaries[0] != "origin:calling" {
		t.Fatalf("prefix = %+v (%v)", prepared.PrefixMessages, prepared.PrefixBoundaries)
	}

	// Reset removes both checkpoint and prefix file.
	if err := Reset(ctx, root, key); err != nil {
		t.Fatalf("Reset() error = %v", err)
	}
	if _, found, err := LoadWorkThreadPrefix(root, key); err != nil || found {
		t.Fatalf("prefix still present after Reset: found=%v err=%v", found, err)
	}
	if _, found, err := prepared.Store.Load(ctx); err != nil || found {
		t.Fatalf("checkpoint still present after Reset: found=%v err=%v", found, err)
	}
}
