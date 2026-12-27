package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func makeCompletedToolPair(id string, output string) []llm.Message {
	return []llm.Message{
		{
			Role: "assistant",
			ToolCalls: []llm.ToolCall{{
				ID:        id,
				Name:      "read_file",
				Arguments: map[string]any{"path": id + ".txt"},
			}},
		},
		{
			Role:       "tool",
			ToolCallID: id,
			Content:    output,
		},
	}
}

func TestPlanToolOutputClearingNewest3ProtectTokensAndThresholds(t *testing.T) {
	// Build 7 completed tool exchanges:
	// call_1..call_4: older tool results
	// call_5..call_7: newest 3 tool results (must NEVER be cleared)
	bigOut := strings.Repeat("abcd", 4500) // 18,000 bytes -> ~4,518 tokens each
	smallOut := strings.Repeat("s", 599)   // 599 bytes (< 600 byte minimum)
	var msgs []llm.Message
	msgs = append(msgs, llm.Message{Role: "system", Content: "sys"})
	msgs = append(msgs, llm.Message{Role: "user", Content: "start"})
	msgs = append(msgs, makeCompletedToolPair("call_1", bigOut)...)
	msgs = append(msgs, makeCompletedToolPair("call_2", bigOut)...)
	msgs = append(msgs, makeCompletedToolPair("call_3", smallOut)...) // <600B: must not clear
	// call_img has an image part: must not clear
	msgs = append(msgs,
		llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call_img", Name: "read_file"}}},
		llm.Message{
			Role:       "tool",
			ToolCallID: "call_img",
			Content:    bigOut,
			Parts: []llm.Part{
				{Type: llm.PartTypeText, Text: bigOut},
				{Type: llm.PartTypeImageBase64, MIMEType: "image/png", DataBase64: "aW1hZ2U="},
			},
		},
	)
	msgs = append(msgs, makeCompletedToolPair("call_4", bigOut)...)
	// Newest 3 completed tool results:
	msgs = append(msgs, makeCompletedToolPair("call_5", bigOut)...)
	msgs = append(msgs, makeCompletedToolPair("call_6", bigOut)...)
	msgs = append(msgs, makeCompletedToolPair("call_7", bigOut)...)

	opts := transcriptBlockOptions{
		FixedMessageCount:           1,
		PreparedImageMessageIndexes: imageMessageIndexes(msgs),
	}

	t.Run("newest 3 untouched and protectTokens boundary respected", func(t *testing.T) {
		// Newest 3 (call_5, call_6, call_7) take ~3 * 4520 = ~13,560 tokens.
		// Setting protectTokens = 19,000 also protects call_4 (~4520 -> ~18,080 <= 19,000),
		// leaving only call_1 and call_2 (~9,000 saved >= 8,000) to be cleared!
		plan := planToolOutputClearing(msgs, opts, 19_000, false, nil, "workspace_dir/.mistermorph/compaction-archives/s/0001.md")
		if !plan.MeetsThreshold {
			t.Fatalf("expected plan to meet >=8000 threshold, got saved=%d", plan.TotalSavedTokens)
		}
		var gotIDs []string
		for _, c := range plan.Candidates {
			gotIDs = append(gotIDs, c.ToolCallID)
		}
		wantIDs := []string{"call_1", "call_2"}
		if !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Fatalf("candidates = %v, want %v (call_4 protected by protectTokens; call_3 <600B; call_img has image; call_5..7 newest-3)", gotIDs, wantIDs)
		}
	})

	t.Run("preventive <8000 saving skipped vs reactive >0 accepted", func(t *testing.T) {
		// Protect up to 24,000 tokens -> protects call_7, call_6, call_5, call_4, call_img, call_3, call_2;
		// only call_1 (~4,450 tokens saved < 8,000) is beyond protectTokens.
		prevPlan := planToolOutputClearing(msgs, opts, 29_000, false, nil, "")
		if prevPlan.TotalSavedTokens <= 0 || prevPlan.TotalSavedTokens >= toolClearMinSavedTokens {
			t.Fatalf("expected 0 < saved < 8000, got %d", prevPlan.TotalSavedTokens)
		}
		if prevPlan.MeetsThreshold {
			t.Fatal("preventive plan with <8000 tokens saved should not meet threshold")
		}
		reactivePlan := planToolOutputClearing(msgs, opts, 29_000, true, nil, "")
		if !reactivePlan.MeetsThreshold {
			t.Fatal("reactive context_length_error plan with positive saving must meet threshold")
		}
	})
}

func TestStage1SkipsLLMSummarizationArchivesLosslesslyAndPersistsReapply(t *testing.T) {
	wsDir := t.TempDir()
	store := newRunLocalCheckpointStore()

	// 6 completed tool exchanges in history: oldest 3 have 20,000 bytes each (~15,000 tokens total >= 8,000),
	// newest 3 have 800 bytes each (~600 tokens total).
	oldSecret1 := "EXACT_LINE_CALL_1_SHA_9c02ea241 " + strings.Repeat("alpha ", 3400)
	oldSecret2 := "EXACT_LINE_CALL_2_TRACE " + strings.Repeat("bravo ", 3400)
	oldSecret3 := "EXACT_LINE_CALL_3_TRACE " + strings.Repeat("charlie ", 3400)
	recentOut := strings.Repeat("recent ", 120) // 840 bytes (>=600B, but in newest 3 so untouched!)

	var history []llm.Message
	var boundaries []string
	appendTurn := func(boundary string, msgs ...llm.Message) {
		for _, m := range msgs {
			history = append(history, m)
			boundaries = append(boundaries, boundary)
		}
	}
	appendTurn("b1", append([]llm.Message{{Role: "user", Content: "step 1"}}, makeCompletedToolPair("tc_old_1", oldSecret1)...)...)
	appendTurn("b2", makeCompletedToolPair("tc_old_2", oldSecret2)...)
	appendTurn("b3", makeCompletedToolPair("tc_old_3", oldSecret3)...)
	appendTurn("b4", makeCompletedToolPair("tc_new_1", recentOut)...)
	appendTurn("b5", makeCompletedToolPair("tc_new_2", recentOut)...)
	appendTurn("b6", append(makeCompletedToolPair("tc_new_3", recentOut), llm.Message{Role: "assistant", Content: "ready"})...)

	// Window 36,000 -> reserve 4,096 -> inputLimit 31,904 -> trigger 25,523, desiredInput ~19,142.
	// Pre-clear history is ~16,500 tokens; let's choose window 24,000 -> reserve 4,096 -> inputLimit 19,904 -> trigger 15,923, desiredInput 11,942.
	// Clearing tc_old_1..3 drops ~15,000 tokens down to ~1,800 <= 11,942 -> skips LLM call!
	var mainRequests []llm.Request
	client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		if strings.HasSuffix(req.Scene, "context_compact") {
			t.Fatalf("Stage 1 clearing should have skipped LLM summarization, got request to %s", req.Scene)
		}
		mainRequests = append(mainRequests, req)
		return finalResponse("turn complete"), nil
	}}

	ctx := pathroots.WithWorkspaceDir(context.Background(), wsDir)
	engine := newContextCompactionEngine(client, contextCompactionTestConfig())

	// Turn 7: triggers Stage 1 tool clearing, skips LLM summarization.
	if _, _, err := engine.Run(ctx, "turn 7 question", RunOptions{
		SessionID:              "console:stage1-topic",
		Model:                  "claude-sonnet-4-5",
		Scene:                  "chat.loop",
		History:                history,
		HistoryBoundaries:      boundaries,
		CurrentMessageBoundary: "b7",
		ContextWindowTokens:    24_000,
		ContextCheckpointStore: store,
	}); err != nil {
		t.Fatalf("Turn 7 Run: %v", err)
	}
	if len(mainRequests) != 1 {
		t.Fatalf("mainRequests = %d, want 1", len(mainRequests))
	}

	ckpt, found, err := store.Load(context.Background())
	if err != nil || !found {
		t.Fatalf("Load checkpoint: found=%v err=%v", found, err)
	}
	if !reflect.DeepEqual(ckpt.ClearedToolCallIDs, []string{"tc_old_1", "tc_old_2", "tc_old_3"}) {
		t.Fatalf("ClearedToolCallIDs = %v", ckpt.ClearedToolCallIDs)
	}
	if ckpt.ClearedThrough != "b3" {
		t.Fatalf("ClearedThrough = %q, want b3", ckpt.ClearedThrough)
	}

	// Verify Stage 0 archive on disk has lossless original outputs before clearing.
	archives := previousArchivePathsFromCheckpoint(ckpt, true)
	if len(archives) != 1 {
		t.Fatalf("archives in checkpoint = %v, want 1", archives)
	}
	archiveDiskPath := filepath.Join(wsDir, filepath.FromSlash(strings.TrimPrefix(archives[0], "workspace_dir/")))
	archiveBytes, err := os.ReadFile(archiveDiskPath)
	if err != nil {
		t.Fatalf("read Stage 0 archive: %v", err)
	}
	for _, want := range []string{"EXACT_LINE_CALL_1_SHA_9c02ea241", "EXACT_LINE_CALL_2_TRACE", "EXACT_LINE_CALL_3_TRACE", "tc_old_1"} {
		if !strings.Contains(string(archiveBytes), want) {
			t.Fatalf("Stage 0 archive missing %q", want)
		}
	}

	// Verify exact placeholder format in sent messages and that newest 3 tool outputs are untouched.
	wantPlaceholder1 := fmt.Sprintf(
		"[Output cleared to save context: %d bytes. Full output saved in compaction archive %s; search for tool_call_id tc_old_1 or re-run the tool if current state is needed.]",
		len(oldSecret1),
		archives[0],
	)
	sentTurn7 := mainRequests[0]
	foundPh1 := false
	newestCount := 0
	for _, m := range sentTurn7.Messages {
		if m.ToolCallID == "tc_old_1" && m.Content == wantPlaceholder1 {
			foundPh1 = true
		}
		if strings.HasPrefix(m.ToolCallID, "tc_new_") && m.Content == recentOut {
			newestCount++
		}
	}
	if !foundPh1 || newestCount != 3 {
		t.Fatalf("foundPh1=%v newestCount=%d (want true, 3)", foundPh1, newestCount)
	}

	// Now append Turn 7 (plus a Turn 8 that reuses ID "tc_old_1" AFTER ClearedThrough="b3"!)
	// and run non-compacting Turns 8, 9, 10 from raw un-cleared history to verify deterministic
	// re-application AND FT346 byte-identical prompt-cache prefixes!
	history = append(history,
		llm.Message{Role: "user", Content: "turn 7 question"},
		llm.Message{Role: "assistant", Content: "turn complete"},
	)
	boundaries = append(boundaries, "b7", "b7_out")

	metaIdx := func(msgs []llm.Message) int {
		for i, m := range msgs {
			if m.Role == "user" && strings.Contains(m.Content, "mister_morph_meta") {
				return i
			}
		}
		t.Fatal("missing mister_morph_meta")
		return -1
	}

	prevPrefix := sentTurn7.Messages[1:metaIdx(sentTurn7.Messages)]
	for turn := 8; turn <= 10; turn++ {
		bIn := fmt.Sprintf("b%d", turn)
		q := fmt.Sprintf("question %d", turn)
		if _, _, err := engine.Run(ctx, q, RunOptions{
			SessionID:              "console:stage1-topic",
			Model:                  "claude-sonnet-4-5",
			Scene:                  "chat.loop",
			History:                history, // raw un-cleared history!
			HistoryBoundaries:      boundaries,
			CurrentMessageBoundary: bIn,
			ContextWindowTokens:    24_000,
			ContextCheckpointStore: store,
		}); err != nil {
			t.Fatalf("Turn %d Run: %v", turn, err)
		}
		sent := mainRequests[len(mainRequests)-1]
		curPrefix := sent.Messages[1:metaIdx(sent.Messages)]
		if len(curPrefix) <= len(prevPrefix) {
			t.Fatalf("turn %d prefix did not grow: %d <= %d", turn, len(curPrefix), len(prevPrefix))
		}
		// FT346 invariant: Messages[1..N] must be byte-for-byte identical across non-compacting turns!
		prevJSON, _ := json.Marshal(prevPrefix)
		curSliceJSON, _ := json.Marshal(curPrefix[:len(prevPrefix)])
		if string(prevJSON) != string(curSliceJSON) {
			t.Fatalf("turn %d broke prompt-cache prefix!\nprev=%s\ncur =%s", turn, prevJSON, curSliceJSON)
		}
		prevPrefix = curPrefix

		// Suppose turn 8 made a new tool call that reused ID "tc_old_1" under boundary b8_tools:
		// ClearedThrough="b3" must prevent clobbering turn 8's new "tc_old_1" on turn 9!
		if turn == 8 {
			history = append(history,
				llm.Message{Role: "user", Content: q},
				llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "tc_old_1", Name: "read_file"}}},
				llm.Message{Role: "tool", ToolCallID: "tc_old_1", Content: "FRESH_TURN_8_OUTPUT"},
				llm.Message{Role: "assistant", Content: "turn complete"},
			)
			boundaries = append(boundaries, bIn, bIn, bIn, bIn+"_out")
		} else {
			history = append(history,
				llm.Message{Role: "user", Content: q},
				llm.Message{Role: "assistant", Content: "turn complete"},
			)
			boundaries = append(boundaries, bIn, bIn+"_out")
		}
		if turn == 9 {
			foundFresh := false
			for _, m := range sent.Messages {
				if m.ToolCallID == "tc_old_1" && m.Content == "FRESH_TURN_8_OUTPUT" {
					foundFresh = true
				}
			}
			if !foundFresh {
				t.Fatal("ClearedThrough failed to protect newer turn's reused tool_call_id")
			}
		}
	}
}

func TestFT346TenTurnPrefixByteIdenticalWithoutCompactionAndBackwardCompatibleCheckpointJSON(t *testing.T) {
	// 1. 10-turn conversation where neither Stage 1 nor Stage 2 triggers: Messages[1..N] byte-identical.
	var requests []llm.Request
	client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		if strings.HasSuffix(req.Scene, "context_compact") {
			t.Fatal("unexpected compaction on 10-turn non-compacting test")
		}
		requests = append(requests, req)
		return finalResponse("ok"), nil
	}}
	reg := tools.NewRegistry()
	engine := New(client, reg, contextCompactionTestConfig(), DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
		return "stable system prompt"
	}))
	store := newRunLocalCheckpointStore()
	var history []llm.Message
	var boundaries []string
	var prevPrefix []byte

	for turn := 1; turn <= 10; turn++ {
		userMsg := fmt.Sprintf("user message turn %02d", turn)
		if _, _, err := engine.Run(context.Background(), userMsg, RunOptions{
			SessionID:              "ft346-10-turn",
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                history,
			HistoryBoundaries:      boundaries,
			CurrentMessageBoundary: fmt.Sprintf("t%02d_in", turn),
			ContextWindowTokens:    200_000,
			ContextCheckpointStore: store,
		}); err != nil {
			t.Fatalf("turn %d: %v", turn, err)
		}
		sent := requests[len(requests)-1]
		meta := -1
		for i, m := range sent.Messages {
			if strings.Contains(m.Content, "mister_morph_meta") {
				meta = i
				break
			}
		}
		if turn > 1 {
			prefixSlice := sent.Messages[1 : 1+2*(turn-2)]
			curBytes, _ := json.Marshal(prefixSlice)
			if turn > 2 && string(curBytes) != string(prevPrefix) {
				t.Fatalf("turn %d prefix mutated:\nwas=%s\nnow=%s", turn, prevPrefix, curBytes)
			}
			fullPrefixBytes, _ := json.Marshal(sent.Messages[1:meta])
			prevPrefix = fullPrefixBytes
		}
		history = append(history,
			llm.Message{Role: "user", Content: userMsg},
			llm.Message{Role: "assistant", Content: "ok"},
		)
		boundaries = append(boundaries, fmt.Sprintf("t%02d_in", turn), fmt.Sprintf("t%02d_out", turn))
	}

	// 2. Old on-disk context_checkpoint.json without new FT362 fields loads cleanly under ReadJSONStrict.
	checkpointPath := filepath.Join(t.TempDir(), "context_checkpoint.json")
	legacyJSON := `{
  "version": 1,
  "revision": 3,
  "message": {"role": "user", "content": "legacy checkpoint message"},
  "covered_through": "b_legacy",
  "source_model": "gpt-4.1",
  "source_run_id": "run_legacy",
  "compaction_count": 2,
  "created_at": "2026-12-01T00:00:00Z",
  "updated_at": "2026-12-01T00:05:00Z"
}`
	if err := os.WriteFile(checkpointPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	var loaded ContextCheckpoint
	found, err := fsstore.ReadJSONStrict(checkpointPath, &loaded)
	if err != nil || !found {
		t.Fatalf("legacy checkpoint ReadJSONStrict failed: found=%v err=%v", found, err)
	}
	if err := ValidateContextCheckpoint(loaded, loaded.Revision-1); err != nil {
		t.Fatalf("ValidateContextCheckpoint on legacy JSON: %v", err)
	}
	if loaded.Revision != 3 || loaded.WireRatio != 0 || len(loaded.ClearedToolCallIDs) != 0 || loaded.ClearedThrough != "" {
		t.Fatalf("unexpected loaded legacy checkpoint: %+v", loaded)
	}
	_ = errors.New
}

func TestStage1TrimsKeptTailDuringStage2Compaction(t *testing.T) {
	wsDir := t.TempDir()
	ctx := pathroots.WithWorkspaceDir(context.Background(), wsDir)

	// Prefix has large conversational history (~15,000 tokens); kept tail (final parallel tool batch
	// which selectTranscriptPrefix never folds because it is the last block!) has 6 tool results:
	// oldest 3 in that batch are 18,000 bytes each (~13,500 tokens >= 8,000), newest 3 are 800 bytes each!
	bigTailOut := "KEPT_TAIL_ORIGINAL_LINE " + strings.Repeat("payload ", 2300) // ~18,400 bytes
	recentTailOut := strings.Repeat("recent ", 120)

	var history []llm.Message
	for i := 0; i < 6; i++ {
		history = append(history,
			llm.Message{Role: "user", Content: fmt.Sprintf("discussion %d ", i) + strings.Repeat("context words ", 400)},
			llm.Message{Role: "assistant", Content: fmt.Sprintf("response %d ", i) + strings.Repeat("answer words ", 400)},
		)
	}
	// Parallel tool batch right at the end of history:
	history = append(history, llm.Message{
		Role: "assistant",
		ToolCalls: []llm.ToolCall{
			{ID: "tail_1", Name: "read_file"},
			{ID: "tail_2", Name: "read_file"},
			{ID: "tail_3", Name: "read_file"},
			{ID: "tail_4", Name: "read_file"},
			{ID: "tail_5", Name: "read_file"},
			{ID: "tail_6", Name: "read_file"},
		},
	},
		llm.Message{Role: "tool", ToolCallID: "tail_1", Content: bigTailOut},
		llm.Message{Role: "tool", ToolCallID: "tail_2", Content: bigTailOut},
		llm.Message{Role: "tool", ToolCallID: "tail_3", Content: bigTailOut},
		llm.Message{Role: "tool", ToolCallID: "tail_4", Content: recentTailOut},
		llm.Message{Role: "tool", ToolCallID: "tail_5", Content: recentTailOut},
		llm.Message{Role: "tool", ToolCallID: "tail_6", Content: recentTailOut},
	)

	compactionCalls := 0
	var mainSent llm.Request
	client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
		if strings.HasSuffix(req.Scene, "context_compact") {
			compactionCalls++
			return contextCompactionResult(), nil
		}
		mainSent = req
		return finalResponse("done"), nil
	}}

	store := newRunLocalCheckpointStore()
	// Window = 16,000 -> reserve 4,096 -> inputLimit 11,904 -> desiredInput ~7,142.
	// Clearing tail_1..3 leaves ~16,500 tokens > 7,142, so BOTH Stage 1 kept-tail clearing AND Stage 2
	// LLM prefix summarization must run!
	if _, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(ctx, "continue", RunOptions{
		SessionID:              "kept-tail-trim",
		Model:                  "gpt-5.4",
		Scene:                  "chat.loop",
		History:                history,
		ContextWindowTokens:    16_000,
		ContextCheckpointStore: store,
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if compactionCalls != 1 {
		t.Fatalf("compactionCalls = %d, want 1", compactionCalls)
	}

	// Verify kept-tail tail_1..3 were cleared while tail_4..6 (newest 3) stayed untouched,
	// and prefix discussion 0 was folded into checkpoint!
	for _, m := range mainSent.Messages {
		if strings.Contains(m.Content, "discussion 0") {
			t.Fatal("prefix discussion 0 should have been folded by Stage 2")
		}
		if m.ToolCallID == "tail_1" && !strings.HasPrefix(m.Content, clearedToolOutputPrefix) {
			t.Fatalf("kept-tail tail_1 was not cleared: %.100q", m.Content)
		}
		if m.ToolCallID == "tail_6" && m.Content != recentTailOut {
			t.Fatalf("newest-3 tail_6 was unexpectedly modified: %.100q", m.Content)
		}
	}
}

func TestReapplyClearedToolOutputsSkipsReusedIDsAfterClearedThroughFoldedOutOfWindow(t *testing.T) {
	history := []llm.Message{
		{Role: "user", Content: "newer turn 5"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "read_file"}}},
		{Role: "tool", ToolCallID: "call_1", Content: "FRESH_NEWER_TURN_CALL_1_OUTPUT"},
		{Role: "assistant", Content: "done turn 5"},
	}
	boundaries := []string{"b5_in", "b5_in", "b5_in", "b5_out"}
	ckpt := ContextCheckpoint{
		Version:            1,
		Revision:           2,
		CoveredThrough:     "b4_out",
		ClearedThrough:     "b2_out", // already folded out of the remaining history window!
		ClearedToolCallIDs: []string{"call_1"},
		ClearedToolPlaceholders: map[string]string{
			"call_1": "[Output cleared to save context: 9000 bytes. Compaction archive unavailable; search for tool_call_id call_1 or re-run the tool if current state is needed.]",
		},
	}

	got := reapplyCheckpointClearedToolOutputs(history, boundaries, ckpt)
	if got[2].Content != "FRESH_NEWER_TURN_CALL_1_OUTPUT" {
		t.Fatalf("reused tool ID after folded-out ClearedThrough was erroneously cleared: %q", got[2].Content)
	}
}
