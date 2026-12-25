package llm

import "testing"

func TestIsLatestModel(t *testing.T) {
	tests := []struct {
		provider, model string
		want            bool
	}{
		{"openai", "gpt-6.3-astra", true},
		{"openai", "gpt-6.2-astra", false},
		{"OpenAI", "GPT-6.2-Sol", true},
		{"openai", "gpt-6.1-terra", true},
		{"openai", "gpt-5.5-pro", false},
		{"anthropic", "claude-fable-5-2", true},
		{"anthropic", "claude-opus-5-6", true},
		{"anthropic", "claude-opus-5-5", false},
		{"anthropic", "claude-opus-4-8", false},
		{"zai", "glm-5.4", true},
		{"zai", "glm-5.3", false},
		// A model is the latest of its own provider's line only.
		{"anthropic", "gpt-6.3-astra", false},
		{"", "gpt-6.3-astra", false},
		{"openai", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.provider+"/"+tt.model, func(t *testing.T) {
			if got := IsLatestModel(tt.provider, tt.model); got != tt.want {
				t.Fatalf("IsLatestModel(%q, %q) = %v, want %v", tt.provider, tt.model, got, tt.want)
			}
		})
	}
}

func TestLatestModelsCatalog(t *testing.T) {
	models := LatestModels()
	if len(models) < 20 {
		t.Fatalf("LatestModels() = %d entries, want the catalog's", len(models))
	}
	if got := LatestModelsCheckedAt(); len(got) != len("2026-12-01") {
		t.Fatalf("LatestModelsCheckedAt() = %q, want a YYYY-MM-DD day", got)
	}
}
