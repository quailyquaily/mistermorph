package agent

import (
	"context"
	"strings"
	"testing"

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
