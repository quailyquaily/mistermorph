package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

func TestRunRejectsInvalidContextCompactionConfig(t *testing.T) {
	client := newMockClient(finalResponse("unexpected"))
	engine := New(client, tools.NewRegistry(), Config{
		ContextCompaction: ContextCompactionConfig{TriggerRatio: 1},
	}, DefaultPromptSpec())

	_, _, err := engine.Run(context.Background(), "task", RunOptions{})
	if err == nil || !strings.Contains(err.Error(), "context compaction trigger ratio") {
		t.Fatalf("Run() error = %v", err)
	}
	if calls := client.allCalls(); len(calls) != 0 {
		t.Fatalf("client calls = %d, want 0", len(calls))
	}
}

func TestNewContextCompactionConfigKeepsExplicitDisabledValue(t *testing.T) {
	config := NewContextCompactionConfig(false, 0.75)
	resolved := resolveContextCompactionConfig(config, false)
	if resolved.Enabled {
		t.Fatal("resolved enabled = true, want false")
	}
	if resolved.TriggerRatio != 0.75 {
		t.Fatalf("resolved config = %+v", resolved)
	}
}

func TestNewContextCompactionConfigRejectsExplicitZeroTriggerRatio(t *testing.T) {
	config := NewContextCompactionConfig(true, 0)
	if err := config.Validate(); err == nil || !strings.Contains(err.Error(), "trigger ratio") {
		t.Fatalf("Validate() error = %v, want trigger ratio error", err)
	}
}

func TestContextCompactionTriggerTokens(t *testing.T) {
	// A 200K window reserves 20K for output (a tenth, within 4K..32K); 80% of the 180K left is 144K.
	if got := ContextCompactionTriggerTokens(200_000, "", NewContextCompactionConfig(true, 0.8)); got != 144_000 {
		t.Fatalf("trigger = %d, want 144000", got)
	}
	// A model with an output limit reserves the main loop's budget for it: 64K for Haiku 4.5, so 80%
	// of the 136K left is 108.8K.
	if got := ContextCompactionTriggerTokens(200_000, "claude-haiku-4-5", NewContextCompactionConfig(true, 0.8)); got != 108_800 {
		t.Fatalf("trigger for claude-haiku-4-5 = %d, want 108800", got)
	}
	// An out-of-range ratio falls back to the default.
	if got := ContextCompactionTriggerTokens(200_000, "", NewContextCompactionConfig(true, 1.5)); got <= 0 || got >= 180_000 {
		t.Fatalf("trigger with the default ratio = %d", got)
	}
	if got := ContextCompactionTriggerTokens(200_000, "", NewContextCompactionConfig(false, 0.8)); got != 0 {
		t.Fatalf("trigger with compaction off = %d, want 0", got)
	}
	if got := ContextCompactionTriggerTokens(0, "", NewContextCompactionConfig(true, 0.8)); got != 0 {
		t.Fatalf("trigger with an unknown window = %d, want 0", got)
	}
}

func TestCheckpointMaxOutputTokens(t *testing.T) {
	for _, tt := range []struct{ reserve, want int }{
		{-1, 0}, {0, 0}, {4096, 4096}, {6553, 6553}, {12800, 12800}, {16000, 16000}, {64000, 16000},
	} {
		if got := checkpointMaxOutputTokens(tt.reserve); got != tt.want {
			t.Errorf("checkpointMaxOutputTokens(%d) = %d, want %d", tt.reserve, got, tt.want)
		}
	}
}

func TestCheckpointRetainedEstimate(t *testing.T) {
	for _, tt := range []struct{ reserve, want int }{
		{-1, 0}, {0, 0}, {1000, 1000}, {4096, 4096}, {6553, 4096}, {12800, 4096}, {16000, 4096}, {64000, 4096},
	} {
		if got := checkpointRetainedEstimate(tt.reserve); got != tt.want {
			t.Errorf("checkpointRetainedEstimate(%d) = %d, want %d", tt.reserve, got, tt.want)
		}
	}
}

func TestContextCompactionMaxTriggerTokensCapsTheTrigger(t *testing.T) {
	capped := func(maxTrigger int) ContextCompactionConfig {
		return NewContextCompactionConfig(true, 0.8).WithMaxTriggerTokens(maxTrigger)
	}
	// A 1M window reserves 32768 for output; 80% of the 967232 left is 773785.
	for _, tt := range []struct {
		name       string
		window     int64
		maxTrigger int
		want       int64
	}{
		{name: "large window is capped", window: 1_000_000, maxTrigger: 180_000, want: 180_000},
		{name: "zero is no cap", window: 1_000_000, maxTrigger: 0, want: 773_785},
		{name: "cap above the ratio's trigger changes nothing", window: 128_000, maxTrigger: 180_000, want: 92_160},
		{name: "cap at the ratio's trigger changes nothing", window: 128_000, maxTrigger: 92_160, want: 92_160},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := ContextCompactionTriggerTokens(tt.window, "", capped(tt.maxTrigger)); got != tt.want {
				t.Fatalf("trigger = %d, want %d", got, tt.want)
			}
			resolved := resolveContextCompactionConfig(capped(tt.maxTrigger), false)
			inputLimit, trigger, _ := contextInputLimits(tt.window, resolved, 0)
			if int64(trigger) != tt.want || trigger > inputLimit {
				t.Fatalf("contextInputLimits trigger = %d (input limit %d), want %d", trigger, inputLimit, tt.want)
			}
		})
	}
	if err := capped(-1).Validate(); err == nil || !strings.Contains(err.Error(), "max trigger tokens") {
		t.Fatalf("Validate() error = %v, want max trigger tokens error", err)
	}
	if err := capped(0).Validate(); err != nil {
		t.Fatalf("Validate() with no cap: %v", err)
	}
}

// With the trigger capped far below a large window, a compaction still folds a real share of the
// context: its target is scaled from the cap, not from the window.
func TestContextCompactionReleaseTargetScalesWithCappedTrigger(t *testing.T) {
	for _, tt := range []struct {
		name        string
		window      int64
		maxTrigger  int
		lastInput   int
		wantCompact bool
		wantTarget  int
	}{
		// 180000 / 0.80 = 225000; 60% of it is 135000; 181000 - 135000 + 4096 retained.
		{name: "capped 1M window", window: 1_000_000, maxTrigger: 180_000, lastInput: 181_000, wantCompact: true, wantTarget: 50_096},
		{name: "below the cap", window: 1_000_000, maxTrigger: 180_000, lastInput: 179_999},
		// No cap: 60% of the 967232 input limit is 580339.
		{name: "uncapped 1M window", window: 1_000_000, lastInput: 780_000, wantCompact: true, wantTarget: 780_000 - 580_339 + 4096},
		// 128K window: input limit 115200, 60% is 69120; the cap is above the ratio's trigger.
		{name: "cap above the ratio's trigger", window: 128_000, maxTrigger: 180_000, lastInput: 100_000, wantCompact: true, wantTarget: 100_000 - 69_120 + 4096},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := &engineLoopState{
				// A transcript with something to fold: the decision turns down a compaction
				// that has nothing to work on.
				messages: []llm.Message{
					{Role: "system", Content: "system"},
					{Role: "user", Content: "old question"},
					{Role: "assistant", Content: "old answer"},
					{Role: "user", Content: "current"},
				},
				fixedMessageCount:      1,
				lastMainMessageCount:   4,
				contextCompaction:      resolveContextCompactionConfig(NewContextCompactionConfig(true, 0.8).WithMaxTriggerTokens(tt.maxTrigger), false),
				contextWindowTokens:    tt.window,
				lastMainInputTokens:    tt.lastInput,
				hasLastMainInputTokens: true,
			}
			decision := (&Engine{}).contextCompactionDecision(st)
			if decision.ShouldCompact != tt.wantCompact {
				t.Fatalf("ShouldCompact = %v, want %v (%+v)", decision.ShouldCompact, tt.wantCompact, decision)
			}
			if !tt.wantCompact {
				return
			}
			if got := contextCompactionReleaseTarget(decision, st, nil); got != tt.wantTarget {
				t.Fatalf("release target = %d, want %d (%+v)", got, tt.wantTarget, decision)
			}
		})
	}
}
