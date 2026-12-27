package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func TestEstimateMessageTokensCJKAwareImageAndFraming(t *testing.T) {
	// Empty message framing = +10
	if got := estimateMessageTokens(llm.Message{Role: "user"}); got != 10 {
		t.Fatalf("empty message tokens = %d, want 10", got)
	}

	// 400 ASCII bytes -> 100 tokens + 10 framing = 110
	asciiMsg := llm.Message{Role: "user", Content: strings.Repeat("a", 400)}
	if got := estimateMessageTokens(asciiMsg); got != 110 {
		t.Fatalf("400-byte ASCII message tokens = %d, want 110", got)
	}

	// 400 CJK runes -> 200 tokens + 10 framing = 210 (~2 runes/token)
	cjkMsg := llm.Message{Role: "user", Content: strings.Repeat("漢", 400)}
	if got := estimateMessageTokens(cjkMsg); got != 210 {
		t.Fatalf("400-rune CJK message tokens = %d, want 210", got)
	}

	// Unmeasured image part uses 1600 placeholder instead of counting huge base64 bytes.
	hugeBase64 := strings.Repeat("QUJD", 25_000) // 100,000 chars
	imgMsg := llm.Message{
		Role:    "user",
		Content: "abcd",
		Parts: []llm.Part{
			{Type: llm.PartTypeText, Text: "abcd"},
			{Type: llm.PartTypeImageBase64, MIMEType: "image/png", DataBase64: hugeBase64},
		},
	}
	// 10 framing + 1 ("abcd") + 1600 (image) = 1611
	if got := estimateMessageTokens(imgMsg); got != 1611 {
		t.Fatalf("image message tokens = %d, want 1611", got)
	}

	// Tool call framing (+8/call) and tool result framing (+8/result)
	tcMsg := llm.Message{
		Role: "assistant",
		ToolCalls: []llm.ToolCall{
			{ID: "c1", Name: "bash", RawArguments: "{}"},
			{ID: "c2", Name: "bash", RawArguments: "{}"},
		},
	}
	plainAsst := llm.Message{Role: "assistant"}
	if diff := estimateMessageTokens(tcMsg) - estimateMessageTokens(plainAsst); diff < 16 {
		t.Fatalf("two tool calls added %d tokens, want >= 16 (+8/call)", diff)
	}
	toolRes := llm.Message{Role: "tool", ToolCallID: "c1", Content: "abcd"}
	// 10 (msg) + 1 ("abcd") + 8 (tool result) + 1 ("c1") = 20
	if got := estimateMessageTokens(toolRes); got != 20 {
		t.Fatalf("tool result tokens = %d, want 20", got)
	}
}

func TestWireRatioAnchorClampPersistenceAndModelFamilyReset(t *testing.T) {
	engine := &Engine{}
	smallReq := llm.Request{
		Messages: []llm.Message{{Role: "user", Content: strings.Repeat("a", 4000)}}, // ~1010 tokens (< 8000 floor)
	}
	largeReq := llm.Request{
		Messages: []llm.Message{{Role: "user", Content: strings.Repeat("a", 40_000)}}, // 10,010 estimated tokens (>= 8000)
	}
	largeEst := estimateMainRequestTokens(largeReq.Messages, nil)
	if largeEst < 8000 {
		t.Fatalf("largeEst = %d, want >= 8000", largeEst)
	}

	st := &engineLoopState{
		model:               "claude-sonnet-4-5",
		wireRatio:           1.0,
		contextWindowTokens: 200_000,
		contextCompaction:   resolveContextCompactionConfig(NewContextCompactionConfig(true, 0.8), false),
	}

	// Below 8000 estimated tokens: wireRatio stays 1.0 even if measured is high.
	engine.recordSuccessfulMainInput(context.Background(), st, smallReq, llm.Result{Usage: llm.Usage{InputTokens: 5000}})
	if st.wireRatio != 1.0 {
		t.Fatalf("wireRatio anchored below 8000 floor = %v, want 1.0", st.wireRatio)
	}

	// Measured < estimated -> clamped to 1.0.
	engine.recordSuccessfulMainInput(context.Background(), st, largeReq, llm.Result{Usage: llm.Usage{InputTokens: largeEst / 2}})
	if st.wireRatio != 1.0 {
		t.Fatalf("wireRatio lower clamp = %v, want 1.0", st.wireRatio)
	}

	// Measured = 2x estimated -> 2.0.
	engine.recordSuccessfulMainInput(context.Background(), st, largeReq, llm.Result{Usage: llm.Usage{InputTokens: largeEst * 2}})
	if st.wireRatio < 1.99 || st.wireRatio > 2.01 {
		t.Fatalf("wireRatio = %v, want ~2.0", st.wireRatio)
	}

	// Measured = 5x estimated -> clamped to 3.0.
	engine.recordSuccessfulMainInput(context.Background(), st, largeReq, llm.Result{Usage: llm.Usage{InputTokens: largeEst * 5}})
	if st.wireRatio != 3.0 {
		t.Fatalf("wireRatio upper clamp = %v, want 3.0", st.wireRatio)
	}

	// Same model family inherits WireRatio from persisted checkpoint.
	ckpt := ContextCheckpoint{
		Version:     1,
		Revision:    1,
		Message:     llm.Message{Role: "user", Content: "ckpt"},
		SourceModel: "anthropic/claude-opus-4-6",
		WireRatio:   2.4,
	}
	sameFamilyState := &engineLoopState{model: "claude-haiku-4-5"}
	initLoopCompactionState(sameFamilyState, ckpt, true)
	if sameFamilyState.wireRatio != 2.4 || sameFamilyState.modelFamilySwitched {
		t.Fatalf("same family state = %+v, want wireRatio=2.4 switched=false", sameFamilyState)
	}

	// Different model family resets wireRatio=1.0, clears anti-thrash, and takes max(anchored, fullHeuristic).
	switchedState := &engineLoopState{
		model:                  "gemini-2.5-pro",
		messages:               largeReq.Messages,
		fixedMessageCount:      0,
		lastMainInputTokens:    3000, // stale smaller measurement from prior model
		lastMainMessageCount:   len(largeReq.Messages),
		hasLastMainInputTokens: true,
		thrashState:            contextCompactionThrashSuspended,
		suspendedAtTokens:      150_000,
		contextWindowTokens:    200_000,
		contextCompaction:      resolveContextCompactionConfig(NewContextCompactionConfig(true, 0.8), false),
	}
	initLoopCompactionState(switchedState, ckpt, true)
	if switchedState.wireRatio != 1.0 || !switchedState.modelFamilySwitched || switchedState.thrashState != "" {
		t.Fatalf("switched family state = %+v", switchedState)
	}
	dec := engine.contextCompactionDecision(switchedState)
	if dec.EstimatedInput != largeEst {
		t.Fatalf("EstimatedInput after family switch = %d, want max(3000, %d) = %d", dec.EstimatedInput, largeEst, largeEst)
	}

	// Verify model family classifier across all required families.
	families := map[string]string{
		"claude-sonnet-4-5":     "claude",
		"google/gemini-2.5-pro": "gemini",
		"gpt-5.4":               "gpt-o",
		"openai/o3-mini":        "gpt-o",
		"deepseek-reasoner":     "deepseek",
		"kimi-k2":               "kimi-qwen-glm",
		"qwen3-coder":           "kimi-qwen-glm",
		"glm-4.6":               "kimi-qwen-glm",
		"grok-4":                "grok-4",
	}
	for model, want := range families {
		if got := classifyModelFamily(model); got != want {
			t.Errorf("classifyModelFamily(%q) = %q, want %q", model, got, want)
		}
	}
}

func TestAntiThrashVerifySuspendAndAllFourRearmConditions(t *testing.T) {
	// Window = 100,000 -> default output reserve = 10,000 -> inputLimit = 90,000 -> trigger (0.80) = 72,000.
	const window = int64(100_000)
	cfg := resolveContextCompactionConfig(NewContextCompactionConfig(true, 0.80), false)
	inputLimit, trigger, _ := contextInputLimits(window, cfg, 0)
	if inputLimit != 90_000 || trigger != 72_000 {
		t.Fatalf("limits = %d/%d, want 90000/72000", inputLimit, trigger)
	}

	makeCompactedVerifyState := func() (*Engine, *engineLoopState) {
		e := newContextCompactionEngine(newMockClient(contextCompactionResult()), contextCompactionTestConfig())
		st := &engineLoopState{
			model: "gpt-5.4",
			messages: []llm.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", Content: strings.Repeat("old history ", 2000)},
				{Role: "assistant", Content: strings.Repeat("old reply ", 2000)},
				{Role: "user", Content: "current"},
			},
			fixedMessageCount:   1,
			contextWindowTokens: window,
			contextCompaction:   cfg,
			checkpointStore:     newRunLocalCheckpointStore(),
			agentCtx:            NewContext("current", 10),
		}
		err := e.compactContext(context.Background(), st, 0, contextCompactionDecision{
			ShouldCompact:  true,
			Reason:         "input_threshold",
			EstimatedInput: 80_000,
			InputLimit:     inputLimit,
			TargetLimit:    inputLimit,
			OutputReserve:  10_000,
		})
		if err != nil {
			t.Fatalf("compactContext: %v", err)
		}
		if st.thrashState != contextCompactionThrashVerify {
			t.Fatalf("thrashState after preventive compaction = %q, want verify", st.thrashState)
		}
		// Add compactable turns after checkpoint so low-gain guard would allow compaction once re-armed.
		st.messages = append(st.messages,
			llm.Message{Role: "assistant", Content: strings.Repeat("step work ", 3000)},
			llm.Message{Role: "user", Content: "next"},
		)
		return e, st
	}

	t.Run("first measured below trigger clears verify without suspending", func(t *testing.T) {
		e, st := makeCompactedVerifyState()
		e.recordSuccessfulMainInput(context.Background(), st, llm.Request{Messages: st.messages}, llm.Result{
			Usage: llm.Usage{InputTokens: 55_000},
		})
		if st.thrashState != "" || st.suspendedAtTokens != 0 {
			t.Fatalf("thrashState = %q (%d), want cleared", st.thrashState, st.suspendedAtTokens)
		}
	})

	t.Run("rearm 1: grows past min(suspendedAt+min(50000,window/10), int(window*0.95))", func(t *testing.T) {
		e, st := makeCompactedVerifyState()
		// Measured = 75,000 (>= 72,000 trigger) -> suspended at 75,000.
		// window/10 = 10,000 -> ceiling = min(75,000+10,000, 95,000) = 85,000.
		e.recordSuccessfulMainInput(context.Background(), st, llm.Request{Messages: st.messages}, llm.Result{
			Usage: llm.Usage{InputTokens: 75_000},
		})
		if st.thrashState != contextCompactionThrashSuspended || st.suspendedAtTokens != 75_000 {
			t.Fatalf("thrashState = %q (%d), want suspended at 75000", st.thrashState, st.suspendedAtTokens)
		}
		// At 84,000 (<= 85,000): still suspended, ShouldCompact must be false!
		st.lastMainInputTokens = 84_000
		if dec := e.contextCompactionDecision(st); dec.ShouldCompact {
			t.Fatalf("expected suspension at 84000 <= 85000, got %+v", dec)
		}
		// At 85,001 (> 85,000): re-arms and compacts!
		st.lastMainInputTokens = 85_001
		dec := e.contextCompactionDecision(st)
		if !dec.ShouldCompact || st.thrashState != "" {
			t.Fatalf("expected re-arm above 85000, got dec=%+v thrashState=%q", dec, st.thrashState)
		}

		// Also verify the 0.95*window (95,000) cap when suspendedAt = 88,000 (88,000+10,000 = 98,000 > 95,000).
		if got := antiThrashRearmCeiling(88_000, window); got != 95_000 {
			t.Fatalf("antiThrashRearmCeiling at 88000 = %d, want 95000", got)
		}
	})

	t.Run("rearm 2: usage drops below triggerRatio - 0.10", func(t *testing.T) {
		e, st := makeCompactedVerifyState()
		e.recordSuccessfulMainInput(context.Background(), st, llm.Request{Messages: st.messages}, llm.Result{
			Usage: llm.Usage{InputTokens: 75_000},
		})
		// triggerRatio - 0.10 = 0.70 -> 0.70 * 90,000 = 63,000.
		// At 62,999 (< 63,000): re-arms!
		e.recordSuccessfulMainInput(context.Background(), st, llm.Request{Messages: st.messages}, llm.Result{
			Usage: llm.Usage{InputTokens: 62_999},
		})
		if st.thrashState != "" || st.suspendedAtTokens != 0 {
			t.Fatalf("expected re-arm when usage dropped below 0.70*targetLimit, got %q (%d)", st.thrashState, st.suspendedAtTokens)
		}
	})

	t.Run("rearm 3: model family change clears suspension", func(t *testing.T) {
		e, st := makeCompactedVerifyState()
		e.recordSuccessfulMainInput(context.Background(), st, llm.Request{Messages: st.messages}, llm.Result{
			Usage: llm.Usage{InputTokens: 75_000},
		})
		st.model = "claude-sonnet-4-5" // gpt-o -> claude
		dec := e.contextCompactionDecision(st)
		if st.thrashState != "" || st.wireRatio != 1.0 {
			t.Fatalf("expected family switch to clear thrashState and wireRatio, got %q/%v (dec=%+v)", st.thrashState, st.wireRatio, dec)
		}
	})

	t.Run("rearm 4: reactive IsContextLengthError clears suspension and compacts", func(t *testing.T) {
		compactions := 0
		mainCalls := 0
		client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			mainCalls++
			switch mainCalls {
			case 1:
				// Post-compaction call returns InputTokens >= trigger -> enters "suspended".
				return llm.Result{
					ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file", Arguments: map[string]any{"path": "a"}}},
					Usage:     llm.Usage{InputTokens: 75_000, OutputTokens: 10, TotalTokens: 75_010},
				}, nil
			case 2:
				// Suspended step skips preventive compaction, then provider returns context_length_error!
				return llm.Result{}, llm.MarkContextLengthError(errors.New("context length exceeded"))
			case 3:
				return finalResponse("recovered"), nil
			default:
				return llm.Result{}, fmt.Errorf("unexpected main call %d", mainCalls)
			}
		}}
		reg := tools.NewRegistry()
		reg.Register(&mockTool{name: "read_file", result: strings.Repeat("x", 200)})
		engine := New(client, reg, contextCompactionTestConfig(), DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
			return "sys"
		}))
		history := []llm.Message{
			{Role: "user", Content: strings.Repeat("history word ", 25_000)},
			{Role: "assistant", Content: strings.Repeat("reply word ", 25_000)},
		}
		final, _, err := engine.Run(context.Background(), "go", RunOptions{
			Model:               "gpt-5.4",
			Scene:               "chat.loop",
			History:             history,
			ContextWindowTokens: window,
		})
		if err != nil || final == nil || final.Output != "recovered" {
			t.Fatalf("Run() final=%#v err=%v", final, err)
		}
		if compactions != 2 {
			t.Fatalf("compactions = %d, want 2 (initial preventive + reactive re-arm)", compactions)
		}
	})
}

// strictJSONCheckpointStore round-trips every saved checkpoint through strict JSON encoding/decoding
// (mirroring fsstore.ReadJSONStrict) so cross-turn tests verify actual JSON serialization fidelity.
type strictJSONCheckpointStore struct {
	inner *runLocalCheckpointStore
	raw   []byte
}

func newStrictJSONCheckpointStore() *strictJSONCheckpointStore {
	return &strictJSONCheckpointStore{inner: newRunLocalCheckpointStore()}
}

func (s *strictJSONCheckpointStore) Save(ctx context.Context, expectedRevision int64, checkpoint ContextCheckpoint) error {
	encoded, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	var decoded ContextCheckpoint
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return err
	}
	if err := s.inner.Save(ctx, expectedRevision, decoded); err != nil {
		return err
	}
	s.raw = append([]byte(nil), encoded...)
	return nil
}

func (s *strictJSONCheckpointStore) Load(ctx context.Context) (ContextCheckpoint, bool, error) {
	_, found, err := s.inner.Load(ctx)
	if err != nil || !found {
		return ContextCheckpoint{}, found, err
	}
	var decoded ContextCheckpoint
	dec := json.NewDecoder(bytes.NewReader(s.raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return ContextCheckpoint{}, false, err
	}
	return decoded, true, nil
}

func (s *strictJSONCheckpointStore) Delete(ctx context.Context, expectedRevision int64) error {
	if err := s.inner.Delete(ctx, expectedRevision); err != nil {
		return err
	}
	s.raw = nil
	return nil
}

func TestCrossTurnAntiThrashSuspensionWireRatioRetentionAndAllFourRearmConditions(t *testing.T) {
	// Exact review geometry: window = 100,000, trigger = 16,000 (TriggerRatio = 0.80, MaxTriggerTokens = 16,000).
	// outputReserve = 10,000 -> inputLimit = 90,000 -> trigger = 16,000 -> targetLimit = 20,000.
	// Suspension at 18,827 -> re-arm ceiling = min(18,827 + min(50,000, 10,000), 95,000) = 28,827.
	// Drop re-arm floor = 20,000 * (0.80 - 0.10) = 14,000.
	const window = int64(100_000)
	compactionCfg := NewContextCompactionConfig(true, 0.80).WithMaxTriggerTokens(16_000)
	cfg := Config{
		MaxSteps:          5,
		ContextCompaction: compactionCfg,
	}
	resolved := resolveContextCompactionConfig(compactionCfg, false)
	inputLimit, trigger, _ := contextInputLimits(window, resolved, 0)
	targetLimit := contextCompactionTargetLimit(inputLimit, trigger, resolved)
	if trigger != 16_000 || targetLimit != 20_000 || antiThrashRearmCeiling(18_827, window) != 28_827 {
		t.Fatalf("unexpected limits: trigger=%d targetLimit=%d ceiling=%d", trigger, targetLimit, antiThrashRearmCeiling(18_827, window))
	}

	// ~6,010-token system prompt leaves ~2,500+ raw tokens (~5,400+ scaled tokens >= 2,000 minGain)
	// of room for uncompacted history at 18,850 scaled tokens; Turn 1's current task adds ~2,500 raw
	// tokens so the post-compaction request on Turn 1 exceeds the 8,000-token wireRatio anchor floor.
	sysPrompt := strings.Repeat("s", 24_000) // ~6,010 tokens
	turn1AnchorTask := "turn 1 task " + strings.Repeat("t", 10_000)

	newTestEngine := func(client llm.Client) *Engine {
		return New(client, tools.NewRegistry(), cfg, DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
			return sysPrompt
		}))
	}

	// runInitialSuspendedTurn runs Turn 1 with large prior history so preventive compaction fires,
	// and returns InputTokens = 18,827 on the post-compaction main call to suspend at 18,827.
	runInitialSuspendedTurn := func(t *testing.T) (*strictJSONCheckpointStore, ContextCheckpoint) {
		t.Helper()
		store := newStrictJSONCheckpointStore()
		compactions := 0
		client := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			res := finalResponse("turn-1-ok")
			res.Usage = llm.Usage{InputTokens: 18_827, OutputTokens: 25, TotalTokens: 18_852}
			return res, nil
		}}
		engine := newTestEngine(client)
		history := []llm.Message{
			{Role: "user", Content: strings.Repeat("a", 20_000)},
			{Role: "assistant", Content: strings.Repeat("b", 20_000)},
		}
		final, _, err := engine.Run(context.Background(), turn1AnchorTask, RunOptions{
			SessionID:              "cross-turn-thrash",
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                history,
			HistoryBoundaries:      []string{"h1", "h2"},
			CurrentMessageBoundary: "t1",
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		})
		if err != nil || final == nil || final.Output != "turn-1-ok" {
			t.Fatalf("Turn 1 Run() final=%#v err=%v", final, err)
		}
		if compactions != 1 {
			t.Fatalf("Turn 1 compactions = %d, want 1", compactions)
		}
		ckpt, found, err := store.Load(context.Background())
		if err != nil || !found {
			t.Fatalf("Turn 1 Load checkpoint: found=%v err=%v", found, err)
		}
		if ckpt.ThrashState != contextCompactionThrashSuspended || ckpt.SuspendedAtTokens != 18_827 {
			t.Fatalf("Turn 1 persisted checkpoint thrash = %q/%d, want suspended/18827", ckpt.ThrashState, ckpt.SuspendedAtTokens)
		}
		if ckpt.WireRatio <= 1.0 || ckpt.SourceModel != "gpt-5.4" {
			t.Fatalf("Turn 1 persisted wireRatio/model = %v/%q, want >1.0 / gpt-5.4", ckpt.WireRatio, ckpt.SourceModel)
		}
		return store, ckpt
	}

	// buildHistoryForScaledTarget constructs uncompacted post-checkpoint history [user, assistant]
	// whose scaled main-request estimate (with sysPrompt + checkpoint + meta + task) lands on targetScaledTokens,
	// with compactable tokens well above minPreventiveCompactionGain(16000) = 2000 so skipLowGainCompaction
	// would NOT block compaction on its own.
	buildHistoryForScaledTarget := func(t *testing.T, ckpt ContextCheckpoint, task string, targetScaledTokens int, ratio float64) []llm.Message {
		t.Helper()
		rawTarget := int(math.Round(float64(targetScaledTokens) / effectiveWireRatio(ratio)))
		baseMsgs := []llm.Message{
			{Role: "system", Content: sysPrompt},
			ckpt.Message,
			{Role: "user", Content: `{"mister_morph_meta":{"host_os":"linux","model":"gpt-5.4","run_id":"r","time":"2026-12-27T00:00:00Z"}}`},
			{Role: "user", Content: task},
		}
		baseTokens := estimateMainRequestTokens(baseMsgs, nil)
		needTokens := rawTarget - baseTokens
		if needTokens < 1200 {
			t.Fatalf("targetScaledTokens %d too small for baseTokens %d at ratio %v", targetScaledTokens, baseTokens, ratio)
		}
		// Split across a [user, assistant] pair (~4 ASCII bytes per token, minus 2*10 framing).
		totalBytes := max(800, (needTokens-20)*4)
		half := totalBytes / 2
		hist := []llm.Message{
			{Role: "user", Content: strings.Repeat("u", half)},
			{Role: "assistant", Content: strings.Repeat("v", totalBytes-half)},
		}
		all := []llm.Message{baseMsgs[0], baseMsgs[1], hist[0], hist[1], baseMsgs[2], baseMsgs[3]}
		gotScaled := scaleTokensByWireRatio(estimateMainRequestTokens(all, nil), ratio)
		if gotScaled < targetScaledTokens-40 || gotScaled > targetScaledTokens+40 {
			t.Fatalf("scaled estimate = %d, want ~%d", gotScaled, targetScaledTokens)
		}
		compactableScaled := scaleTokensByWireRatio(estimateMessagesTokens(hist), ratio)
		if compactableScaled < minPreventiveCompactionGain(trigger) {
			t.Fatalf("compactableScaled = %d < minGain %d (test would be masked by skipLowGainCompaction)",
				compactableScaled, minPreventiveCompactionGain(trigger))
		}
		return hist
	}

	t.Run("suspended at 18827 prevents compaction at 18850 on next Run and preserves FT346 prefix bytes, then re-arms past 28827", func(t *testing.T) {
		store, ckpt1 := runInitialSuspendedTurn(t)
		hist18850 := buildHistoryForScaledTarget(t, ckpt1, "turn 2 task", 18_850, ckpt1.WireRatio)

		compactions := 0
		var turn2Prefix []llm.Message
		client2 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			res := finalResponse("turn-2-no-compact")
			res.Usage = llm.Usage{InputTokens: 18_850, OutputTokens: 20, TotalTokens: 18_870}
			return res, nil
		}}
		final2, _, err := newTestEngine(client2).Run(context.Background(), "turn 2 task", RunOptions{
			SessionID:              "cross-turn-thrash",
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                hist18850,
			HistoryBoundaries:      []string{"t1_u", "t1_a"},
			CurrentMessageBoundary: "t2",
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
			OnPrefix: func(p RunPrefix) {
				turn2Prefix = append([]llm.Message(nil), p.Messages...)
			},
		})
		if err != nil || final2 == nil || final2.Output != "turn-2-no-compact" {
			t.Fatalf("Turn 2 Run() final=%#v err=%v", final2, err)
		}
		if compactions != 0 {
			t.Fatalf("Turn 2 re-invoked summarizer (%d times) at 18850 tokens despite suspension at 18827!", compactions)
		}

		// Turn 2B (still suspended, non-compacting, even after metadata write-back from Turn 2's 18850 calibration):
		// verify FT346 prompt-cache prefix bytes for Messages[1..len(turn2Prefix)-1] stay byte-identical!
		var turn2BPrefix []llm.Message
		histTurn2B := append(append([]llm.Message(nil), hist18850...),
			llm.Message{Role: "user", Content: "turn 2 task"},
			llm.Message{Role: "assistant", Content: "turn-2-no-compact"},
		)
		final2B, _, err := newTestEngine(client2).Run(context.Background(), "turn 2b task", RunOptions{
			SessionID:              "cross-turn-thrash",
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                histTurn2B,
			HistoryBoundaries:      []string{"t1_u", "t1_a", "t2", "t2_a"},
			CurrentMessageBoundary: "t2b",
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
			OnPrefix: func(p RunPrefix) {
				turn2BPrefix = append([]llm.Message(nil), p.Messages...)
			},
		})
		if err != nil || final2B == nil || compactions != 0 {
			t.Fatalf("Turn 2B Run() err=%v compactions=%d", err, compactions)
		}
		wantPrefixJSON, _ := json.Marshal(turn2Prefix)
		gotPrefixJSON, _ := json.Marshal(turn2BPrefix[:len(turn2Prefix)])
		if string(wantPrefixJSON) != string(gotPrefixJSON) {
			t.Fatalf("FT346 prefix mutated across metadata write-back!\nwant=%s\ngot =%s", wantPrefixJSON, gotPrefixJSON)
		}

		// Turn 3: context grows past ceiling 28,827 (e.g. 30,500) -> must re-arm across turns and compact!
		ckptAfter2B, _, _ := store.Load(context.Background())
		hist30500 := buildHistoryForScaledTarget(t, ckptAfter2B, "turn 3 task", 30_500, ckptAfter2B.WireRatio)
		client3 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			return finalResponse("turn-3-compacted"), nil
		}}
		final3, _, err := newTestEngine(client3).Run(context.Background(), "turn 3 task", RunOptions{
			SessionID:              "cross-turn-thrash",
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                hist30500,
			HistoryBoundaries:      []string{"h3_u", "h3_a"},
			CurrentMessageBoundary: "t3",
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		})
		if err != nil || final3 == nil || final3.Output != "turn-3-compacted" {
			t.Fatalf("Turn 3 Run() final=%#v err=%v", final3, err)
		}
		if compactions != 1 {
			t.Fatalf("Turn 3 compactions = %d, want 1 after growing past 28827 ceiling", compactions)
		}
	})

	t.Run("cross-turn rearm 1b: 0.95*window hard ceiling overrides suspendedAt+window/10", func(t *testing.T) {
		// Uncapped 0.80 trigger on window 100,000 -> inputLimit 90,000 -> trigger 72,000.
		// Suspended at 88,000 -> min(88,000+10,000, 95,000) = 95,000.
		highCfg := Config{MaxSteps: 4, ContextCompaction: NewContextCompactionConfig(true, 0.80)}
		highEngine := func(c llm.Client) *Engine {
			return New(c, tools.NewRegistry(), highCfg, DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
				return sysPrompt
			}))
		}
		store := newStrictJSONCheckpointStore()
		compactions := 0
		client1 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			res := finalResponse("high-1")
			res.Usage = llm.Usage{InputTokens: 88_000, OutputTokens: 20, TotalTokens: 88_020}
			return res, nil
		}}
		_, _, err := highEngine(client1).Run(context.Background(), turn1AnchorTask, RunOptions{
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                []llm.Message{{Role: "user", Content: strings.Repeat("x", 150_000)}, {Role: "assistant", Content: strings.Repeat("y", 150_000)}},
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		})
		if err != nil || compactions != 1 {
			t.Fatalf("high Turn 1 err=%v compactions=%d", err, compactions)
		}
		ckpt, _, _ := store.Load(context.Background())
		if ckpt.SuspendedAtTokens != 88_000 {
			t.Fatalf("SuspendedAtTokens = %d, want 88000", ckpt.SuspendedAtTokens)
		}

		// Turn 2 at ~93,000 (<= 95,000 hard ceiling): stays suspended!
		hist93k := buildHistoryForScaledTarget(t, ckpt, "high turn 2", 93_000, ckpt.WireRatio)
		compactions = 0
		client2 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			return finalResponse("high-2"), nil
		}}
		if _, _, err := highEngine(client2).Run(context.Background(), "high turn 2", RunOptions{
			Model: "gpt-5.4", Scene: "chat.loop", History: hist93k, ContextWindowTokens: window, ContextCheckpointStore: store,
		}); err != nil || compactions != 0 {
			t.Fatalf("high Turn 2 at 93000 <= 95000 compacted unexpectedly: compactions=%d err=%v", compactions, err)
		}

		// Turn 3 at ~96,000 (> 95,000 hard ceiling, even though < 88,000+10,000=98,000): re-arms and compacts!
		hist96k := buildHistoryForScaledTarget(t, ckpt, "high turn 3", 96_000, ckpt.WireRatio)
		if _, _, err := highEngine(client2).Run(context.Background(), "high turn 3", RunOptions{
			Model: "gpt-5.4", Scene: "chat.loop", History: hist96k, ContextWindowTokens: window, ContextCheckpointStore: store,
		}); err != nil || compactions != 1 {
			t.Fatalf("high Turn 3 at 96000 > 95000 failed to re-arm: compactions=%d err=%v", compactions, err)
		}
	})

	t.Run("cross-turn rearm 2: usage drop below triggerRatio-0.10 clears suspension in store for following Run", func(t *testing.T) {
		store, ckpt1 := runInitialSuspendedTurn(t)

		// Use a short system prompt on Turn 2 so usage drops to ~12,000 (< 14,000 = 20,000 * 0.70).
		shortEngine := func(c llm.Client) *Engine {
			return New(c, tools.NewRegistry(), cfg, DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
				return "short sys"
			}))
		}
		compactions := 0
		client2 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			res := finalResponse("turn-2-dropped")
			res.Usage = llm.Usage{InputTokens: 12_000, OutputTokens: 20, TotalTokens: 12_020}
			return res, nil
		}}
		if _, _, err := shortEngine(client2).Run(context.Background(), "lightweight turn 2", RunOptions{
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		}); err != nil || compactions != 0 {
			t.Fatalf("Turn 2 err=%v compactions=%d", err, compactions)
		}
		afterDrop, _, _ := store.Load(context.Background())
		if afterDrop.ThrashState != "" || afterDrop.SuspendedAtTokens != 0 {
			t.Fatalf("expected drop < triggerRatio-0.10 to persist cleared thrashState, got %q/%d", afterDrop.ThrashState, afterDrop.SuspendedAtTokens)
		}

		// Turn 3 back at 18,850 tokens (<= old 28,827 ceiling): because Turn 2 cleared suspension in store, Turn 3 MUST compact!
		hist18850 := buildHistoryForScaledTarget(t, ckpt1, "turn 3 after drop", 18_850, afterDrop.WireRatio)
		client3 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			return finalResponse("turn-3-compacted"), nil
		}}
		if _, _, err := newTestEngine(client3).Run(context.Background(), "turn 3 after drop", RunOptions{
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                hist18850,
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		}); err != nil || compactions != 1 {
			t.Fatalf("Turn 3 after drop re-arm: compactions=%d, want 1 (err=%v)", compactions, err)
		}
	})

	t.Run("cross-turn rearm 3: model-family change resets wireRatio and clears suspension across turns", func(t *testing.T) {
		store, ckpt1 := runInitialSuspendedTurn(t)

		// Build raw 18,850-token input (at reset wireRatio=1.0, still <= old 28,827 ceiling and >= 16,000 trigger).
		histRaw18850 := buildHistoryForScaledTarget(t, ckpt1, "turn 2 claude", 18_850, 1.0)
		compactions := 0
		client2 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			return finalResponse("claude-turn-2"), nil
		}}
		if _, _, err := newTestEngine(client2).Run(context.Background(), "turn 2 claude", RunOptions{
			Model:                  "claude-sonnet-4-5",
			Scene:                  "chat.loop",
			History:                histRaw18850,
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		}); err != nil {
			t.Fatalf("Turn 2 claude Run: %v", err)
		}
		if compactions != 1 {
			t.Fatalf("expected family switch to clear suspension and compact at 18850, got compactions=%d", compactions)
		}
		afterSwitch, _, _ := store.Load(context.Background())
		if afterSwitch.WireRatio != 1.0 || afterSwitch.SourceModel != "claude-sonnet-4-5" {
			t.Fatalf("persisted checkpoint after family switch = %+v", afterSwitch)
		}

		// Also verify non-compacting family switch persists reset even if LLM call errors mid-turn!
		storeCutShort, _ := runInitialSuspendedTurn(t)
		errClient := &contextCompactionTestClient{handler: func(_ int, _ llm.Request) (llm.Result, error) {
			return llm.Result{}, errors.New("network cut short before response")
		}}
		_, _, _ = newTestEngine(errClient).Run(context.Background(), "short claude turn", RunOptions{
			Model:                  "claude-sonnet-4-5",
			Scene:                  "chat.loop",
			ContextWindowTokens:    window,
			ContextCheckpointStore: storeCutShort,
		})
		resetCkpt, _, _ := storeCutShort.Load(context.Background())
		if resetCkpt.ThrashState != "" || resetCkpt.SuspendedAtTokens != 0 || resetCkpt.WireRatio != 1.0 || resetCkpt.SourceModel != "claude-sonnet-4-5" {
			t.Fatalf("cut-short family switch did not persist reset metadata: %+v", resetCkpt)
		}
	})

	t.Run("cross-turn rearm 4: reactive context_length_error on next Run overrides persisted suspension", func(t *testing.T) {
		store, ckpt1 := runInitialSuspendedTurn(t)
		hist18850 := buildHistoryForScaledTarget(t, ckpt1, "turn 2 reactive", 18_850, ckpt1.WireRatio)

		compactions := 0
		mainCalls := 0
		client2 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			mainCalls++
			if mainCalls == 1 {
				return llm.Result{}, llm.MarkContextLengthError(errors.New("provider context length exceeded"))
			}
			res := finalResponse("recovered-turn-2")
			res.Usage = llm.Usage{InputTokens: 11_000, OutputTokens: 20, TotalTokens: 11_020}
			return res, nil
		}}
		final2, _, err := newTestEngine(client2).Run(context.Background(), "turn 2 reactive", RunOptions{
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                hist18850,
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		})
		if err != nil || final2 == nil || final2.Output != "recovered-turn-2" {
			t.Fatalf("Turn 2 reactive Run() final=%#v err=%v", final2, err)
		}
		if mainCalls != 2 || compactions != 1 {
			t.Fatalf("expected 1 skipped preventive -> main error -> 1 reactive compaction -> retry main, got mainCalls=%d compactions=%d", mainCalls, compactions)
		}
		afterReactive, _, _ := store.Load(context.Background())
		if afterReactive.ThrashState != "" || afterReactive.SuspendedAtTokens != 0 {
			t.Fatalf("expected reactive compaction to clear persisted suspension, got %q/%d", afterReactive.ThrashState, afterReactive.SuspendedAtTokens)
		}
	})

	t.Run("latest wireRatio calibrated after compaction is retained across turns even when turn is cut short", func(t *testing.T) {
		store := newStrictJSONCheckpointStore()

		// Turn 1: preventive compaction writes initial WireRatio=1.0, then post-compaction measured call
		// reports 11,000 (< 16,000 trigger, so NOT suspended; ~1.25 wireRatio).
		compactions := 0
		client1 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			res := finalResponse("t1")
			res.Usage = llm.Usage{InputTokens: 11_000, OutputTokens: 20, TotalTokens: 11_020}
			return res, nil
		}}
		if _, _, err := newTestEngine(client1).Run(context.Background(), turn1AnchorTask, RunOptions{
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                []llm.Message{{Role: "user", Content: strings.Repeat("a", 40_000)}, {Role: "assistant", Content: strings.Repeat("b", 40_000)}},
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		}); err != nil || compactions != 1 {
			t.Fatalf("Turn 1 err=%v compactions=%d", err, compactions)
		}
		ckpt1, _, _ := store.Load(context.Background())
		if ckpt1.ThrashState != "" || ckpt1.WireRatio <= 1.1 {
			t.Fatalf("Turn 1 ckpt = %+v, want ThrashState='' and calibrated WireRatio > 1.1", ckpt1)
		}

		// Turn 2: NO compaction at step 0; step 0's measured call calibrates a higher wireRatio (~1.80x)
		// and requests a tool call, then Turn 2 is canceled during tool execution before step 1 starts!
		turn2Ctx, cancelTurn2 := context.WithCancel(context.Background())
		defer cancelTurn2()
		reg := tools.NewRegistry()
		reg.Register(&stage2FuncTool{name: "noop", fn: func(context.Context, map[string]any) (string, error) {
			cancelTurn2()
			return "", context.Canceled
		}})
		engineWithTool := New(&contextCompactionTestClient{handler: func(callIdx int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				t.Fatalf("unexpected compaction on Turn 2")
			}
			if callIdx == 0 {
				est := estimateMainRequestTokens(req.Messages, req.Tools)
				return llm.Result{
					ToolCalls: []llm.ToolCall{{ID: "c_cal", Name: "noop", Arguments: map[string]any{}}},
					Usage:     llm.Usage{InputTokens: int(math.Round(float64(est) * 1.80)), OutputTokens: 20},
				}, nil
			}
			return llm.Result{}, errors.New("unexpected step 1 call after cancel")
		}}, reg, cfg, DefaultPromptSpec(), WithPromptBuilder(func(*tools.Registry, string) string {
			return sysPrompt
		}))
		if _, _, err := engineWithTool.Run(turn2Ctx, "t2 calibrate "+strings.Repeat("t", 10_000), RunOptions{
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		}); err == nil {
			t.Fatal("expected Turn 2 canceled error, got nil")
		}
		ckpt2, _, _ := store.Load(context.Background())
		if ckpt2.WireRatio < 1.75 || ckpt2.WireRatio > 1.85 {
			t.Fatalf("Turn 2 persisted WireRatio after cut-short turn = %v, want ~1.80", ckpt2.WireRatio)
		}

		// Turn 3: raw request estimate is ~9,500 tokens (< 16,000 trigger at wireRatio=1.0 and at Turn 1's ~1.26x!),
		// with ~3,320 raw compactable tokens (~5,976 scaled >= 2,000 minGain).
		// Because Turn 3 restores WireRatio = 1.80 from the checkpoint, scaled estimate is ~17,100 >= 16,000 -> compacts!
		compactions = 0
		client3 := &contextCompactionTestClient{handler: func(_ int, req llm.Request) (llm.Result, error) {
			if strings.HasSuffix(req.Scene, "context_compact") {
				compactions++
				return contextCompactionResult(), nil
			}
			return finalResponse("t3"), nil
		}}
		rawHist3300 := []llm.Message{
			{Role: "user", Content: strings.Repeat("h", 6600)},
			{Role: "assistant", Content: strings.Repeat("k", 6600)},
		}
		if _, _, err := newTestEngine(client3).Run(context.Background(), "t3 uses calibrated wireRatio", RunOptions{
			Model:                  "gpt-5.4",
			Scene:                  "chat.loop",
			History:                rawHist3300,
			ContextWindowTokens:    window,
			ContextCheckpointStore: store,
		}); err != nil {
			t.Fatalf("Turn 3 err=%v", err)
		}
		if compactions != 1 {
			t.Fatalf("Turn 3 compactions = %d, want 1 (driven by persisted 1.80 wireRatio on ~9.5k raw tokens)", compactions)
		}
	})
}

type stage2FuncTool struct {
	name string
	fn   func(context.Context, map[string]any) (string, error)
}

func (t *stage2FuncTool) Name() string            { return t.name }
func (t *stage2FuncTool) Description() string     { return "test func tool" }
func (t *stage2FuncTool) ParameterSchema() string { return `{"type":"object","properties":{}}` }
func (t *stage2FuncTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	return t.fn(ctx, params)
}
