package agent

import (
	"context"
	"errors"
	"fmt"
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
	engine.recordSuccessfulMainInput(st, smallReq, llm.Result{Usage: llm.Usage{InputTokens: 5000}})
	if st.wireRatio != 1.0 {
		t.Fatalf("wireRatio anchored below 8000 floor = %v, want 1.0", st.wireRatio)
	}

	// Measured < estimated -> clamped to 1.0.
	engine.recordSuccessfulMainInput(st, largeReq, llm.Result{Usage: llm.Usage{InputTokens: largeEst / 2}})
	if st.wireRatio != 1.0 {
		t.Fatalf("wireRatio lower clamp = %v, want 1.0", st.wireRatio)
	}

	// Measured = 2x estimated -> 2.0.
	engine.recordSuccessfulMainInput(st, largeReq, llm.Result{Usage: llm.Usage{InputTokens: largeEst * 2}})
	if st.wireRatio < 1.99 || st.wireRatio > 2.01 {
		t.Fatalf("wireRatio = %v, want ~2.0", st.wireRatio)
	}

	// Measured = 5x estimated -> clamped to 3.0.
	engine.recordSuccessfulMainInput(st, largeReq, llm.Result{Usage: llm.Usage{InputTokens: largeEst * 5}})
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
		e.recordSuccessfulMainInput(st, llm.Request{Messages: st.messages}, llm.Result{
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
		e.recordSuccessfulMainInput(st, llm.Request{Messages: st.messages}, llm.Result{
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
		e.recordSuccessfulMainInput(st, llm.Request{Messages: st.messages}, llm.Result{
			Usage: llm.Usage{InputTokens: 75_000},
		})
		// triggerRatio - 0.10 = 0.70 -> 0.70 * 90,000 = 63,000.
		// At 62,999 (< 63,000): re-arms!
		e.recordSuccessfulMainInput(st, llm.Request{Messages: st.messages}, llm.Result{
			Usage: llm.Usage{InputTokens: 62_999},
		})
		if st.thrashState != "" || st.suspendedAtTokens != 0 {
			t.Fatalf("expected re-arm when usage dropped below 0.70*targetLimit, got %q (%d)", st.thrashState, st.suspendedAtTokens)
		}
	})

	t.Run("rearm 3: model family change clears suspension", func(t *testing.T) {
		e, st := makeCompactedVerifyState()
		e.recordSuccessfulMainInput(st, llm.Request{Messages: st.messages}, llm.Result{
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
