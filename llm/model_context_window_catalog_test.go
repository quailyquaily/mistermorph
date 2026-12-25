package llm

import (
	"testing"
)

func TestResolveModelContextWindow(t *testing.T) {
	tests := []string{
		"gpt-5.5",
		"openai/gpt-5.5",
		"gpt-5.5-2026-05-22",
		"vendor/models/gpt-5.5-2026-05-22",
	}
	for _, model := range tests {
		t.Run(model, func(t *testing.T) {
			got, ok := ResolveModelContextWindow(model)
			if !ok {
				t.Fatalf("ResolveModelContextWindow(%q) found = false, want true", model)
			}
			if got.ContextWindowTokens != 1050000 {
				t.Fatalf("context window = %d, want 1050000", got.ContextWindowTokens)
			}
			if len(got.Sources) == 0 || got.Sources[0].URL == "" {
				t.Fatalf("sources = %#v, want official source URL", got.Sources)
			}
		})
	}
}

func TestResolveModelContextWindowUnknown(t *testing.T) {
	if _, ok := ResolveModelContextWindow("unknown-model"); ok {
		t.Fatalf("ResolveModelContextWindow(unknown-model) found = true, want false")
	}
}

func TestResolveModelContextWindowCatalogExamples(t *testing.T) {
	tests := map[string]int64{
		"gpt-6-astra":                            1050000,
		"gpt-6-sol":                              1050000,
		"openai/gpt-6-sol":                       1050000,
		"gpt-6-luna":                             1050000,
		"openai/gpt-6-luna":                      1050000,
		"gpt-5.6":                                1050000,
		"gpt-5.6-sol":                            1050000,
		"gpt-5.6-terra":                          1050000,
		"gpt-5.6-luna":                           1050000,
		"gpt-5.5-pro":                            1050000,
		"fugu-ultra":                             1000000,
		"fugu-ultra-v1.1":                        1000000,
		"sakana-namazu":                          262144,
		"sakana-namazu-v1.0":                     262144,
		"qwen4-35b-a3b":                          1000000,
		"qwen/qwen4-35b-a3b":                     1000000,
		"claude-fable-5-2":                       1000000,
		"claude-mythos-5-2":                      1000000,
		"claude-fable-5-1":                       1000000,
		"claude-mythos-5-1":                      1000000,
		"claude-opus-5":                          1000000,
		"claude-opus-5-5":                        1000000,
		"anthropic/claude-opus-5-5":              1000000,
		"claude-opus-5.5":                        1000000,
		"anthropic/claude-opus-5.5":              1000000,
		"claude-sonnet-5":                        1000000,
		"claude-sonnet-4-6":                      1000000,
		"claude-haiku-4-5":                       200000,
		"gemini-4-carbon":                        1048576,
		"google/gemini-4-argon":                  1048576,
		"models/gemini-4-hydrogen":               1048576,
		"gemini-3.8-flash":                       1048576,
		"gemini-2.5-pro":                         1048576,
		"kimi-k3":                                1048576,
		"kimi-k2.7-code":                         262144,
		"kimi-k2.7-code-highspeed":               262144,
		"kimi-k2.6":                              262144,
		"MiniMax-M3":                             1000000,
		"MiniMax-M2.7":                           204800,
		"deepseek-v4-flash-vision-exp":           1000000,
		"deepseek-chat":                          1000000,
		"openai/gpt-oss-120b":                    131072,
		"@cf/moonshotai/kimi-k2.5":               256000,
		"GLM-4.5-AirX":                           128000,
		"grok-4.6":                               500000,
		"grok-4.6-latest":                        500000,
		"grok-4.5-latest":                        500000,
		"grok-4.20-reasoning":                    1000000,
		"grok-4.20-multi-agent":                  1000000,
		"muse-spark-1.3":                         1048576,
		"meta/muse-spark-1.3":                    1048576,
		"muse-spark-1.3-contributor":             1048576,
		"muse-spark-1.2":                         1048576,
		"muse-spark-1.1":                         1048576,
		"muse-wonder-1.0":                        1048576,
		"muse-ember-1.1":                         1048576,
		"muse-ember-1.0":                         1048576,
		"mistral-medium-3-5":                     256000,
		"mistral-medium-3":                       256000,
		"mistral-medium-latest":                  256000,
		"GLM-5.3":                                1048576,
		"GLM-5.3-Flash":                          1048576,
		"command-r-plus-08-2024":                 128000,
		"gpt-5.4-pro-2026-03-05":                 1050000,
		"gemini-3.1-pro-preview":                 1048576,
		"claude-opus-4-5-20251101":               200000,
		"claude-sonnet-4-5":                      200000,
		"gemini-2.5-flash-preview-09-2025":       1048576,
		"@cf/deepseek-ai/deepseek-v4-flash-0731": 1310720,
		"@cf/deepseek-ai/deepseek-v4-pro-0813":   1048576,
		"@cf/zai-org/glm-5.2":                    262144,
		"@cf/zai-org/glm-5.3":                    1048576,
		"@cf/zai-org/glm-5.3-flash":              1048576,
		"@cf/moonshotai/kimi-k2.6":               262144,
		"@cf/moonshotai/kimi-k2.7-code":          262144,
	}
	for model, want := range tests {
		t.Run(model, func(t *testing.T) {
			got, ok := ResolveModelContextWindow(model)
			if !ok {
				t.Fatalf("ResolveModelContextWindow(%q) found = false, want true", model)
			}
			if got.ContextWindowTokens != want {
				t.Fatalf("context window = %d, want %d", got.ContextWindowTokens, want)
			}
		})
	}
}

func TestModelContextWindowCatalogNewModels(t *testing.T) {
	for model, want := range map[string]int64{
		"claude-opus-5-6":                 1000000,
		"anthropic/claude-opus-5.6":       1000000,
		"claude-sonnet-5-6":               1000000,
		"anthropic/claude-sonnet-5.6":     1000000,
		"claude-sonnet-5-5":               1000000,
		"anthropic/claude-sonnet-5.5":     1000000,
		"gpt-6.3-astra":                   1050000,
		"openai/gpt-6.3-astra":            1050000,
		"gpt-6.2-cyber":                   1050000,
		"gpt-6-cyber":                     1050000,
		"gpt-5.6-cyber":                   400000,
		"gpt-6.2-astra":                   1050000,
		"openai/gpt-6.2-astra":            1050000,
		"gpt-6.2-sol":                     1050000,
		"openai/gpt-6.2-sol":              1050000,
		"gpt-6.1-sol":                     1050000,
		"gpt-6.1-terra":                   1050000,
		"openai/gpt-6.1-terra":            1050000,
		"claude-haiku-5-5":                1000000,
		"anthropic/claude-haiku-5.5":      1000000,
		"gemini-4-neon":                   1048576,
		"models/gemini-4-neon":            1048576,
		"gemini-helium":                   1048576,
		"google/gemini-helium":            1048576,
		"gemini-3.7-flash":                1048576,
		"models/gemini-3.1-pro-preview":   1048576,
		"mistral-5-flash":                 1000000,
		"mistral-5-0-flash":               1000000,
		"mistral-5-nano":                  1000000,
		"mistral-5-0-nano":                1000000,
		"mistral-large-4":                 1000000,
		"mistral-large-4-0":               1000000,
		"mistral-large-latest":            1000000,
		"mistral-small-4-0-26-03":         256000,
		"mistral-small-latest":            256000,
		"zai-glm-5-4":                     1000000,
		"GLM-5.4":                         1048576,
		"GLM-5.3-FlashX":                  1048576,
		"GLM-5.3-FlashX-Legal":            1048576,
		"fugu-max":                        1000000,
		"fugu-max-v2.0":                   1000000,
		"fugu-ultra-v2.0":                 1000000,
		"MiniMax-M4":                      1000000,
		"MiniMax-M4-Highspeed":            1000000,
		"MiniMax-M3.1-Flash":              1000000,
		"qwen4-max":                       1000000,
		"qwen4-max-preview":               1000000,
		"qwen/qwen3.8-27b":                131072,
		"doubao-seed-evolving":            1048576,
		"doubao-seed-2-2-turbo-261215":    1048576,
		"doubao-seed-2-1-pro-260915":      1048576,
		"doubao-seed-2-0-pro-260215":      262144,
		"doubao-seed-character-260628":    131072,
		"doubao-seed-translation-250915":  4096,
		"grok-4.7":                        500000,
		"deepseek-flash":                  1000000,
		"deepseek-v4.1-flash":             1000000,
		"deepseek-v4.1-flash-1214":        1000000,
		"deepseek-v4.1-flash-1017":        1000000,
		"deepseek-ai/DeepSeek-V4.1-Flash": 1000000,
		"kimi-k3":                         1048576,
	} {
		entry, ok := ResolveModelContextWindow(model)
		if !ok || entry.ContextWindowTokens != want {
			t.Errorf("ResolveModelContextWindow(%q) = %d, %v; want %d", model, entry.ContextWindowTokens, ok, want)
		}
	}
}

func TestResolveModelMaxOutputTokens(t *testing.T) {
	tests := map[string]int64{
		"claude-opus-5-6":             128000,
		"anthropic/claude-opus-5.6":   128000,
		"claude-sonnet-5-6":           128000,
		"anthropic/claude-sonnet-5.6": 128000,
		"claude-opus-5-5":             128000,
		"anthropic/claude-opus-5.5":   128000,
		"claude-fable-5-2":            128000,
		"claude-mythos-5-2":           128000,
		"claude-fable-5-1":            128000,
		"claude-mythos-5-1":           128000,
		"claude-sonnet-5-5":           128000,
		"claude-haiku-5-5":            128000,
		"claude-sonnet-5":             128000,
		"claude-fable-5":              128000,
		"claude-mythos-5":             128000,
		"claude-opus-5":               128000,
		"claude-opus-4-8":             128000,
		"claude-opus-4-7":             128000,
		"claude-opus-4-6":             128000,
		"claude-sonnet-4-6":           128000,
		"claude-opus-4-5":             64000,
		"claude-opus-4-5-20251101":    64000,
		"claude-sonnet-4-5-20250929":  64000,
		"claude-haiku-4-5":            64000,
		// Models whose docs give no output limit to record keep none.
		"gpt-6-astra": 0,
	}
	for model, want := range tests {
		t.Run(model, func(t *testing.T) {
			got, ok := ResolveModelContextWindow(model)
			if !ok {
				t.Fatalf("ResolveModelContextWindow(%q) found = false, want true", model)
			}
			if got.MaxOutputTokens != want {
				t.Fatalf("max output = %d, want %d", got.MaxOutputTokens, want)
			}
		})
	}
}
