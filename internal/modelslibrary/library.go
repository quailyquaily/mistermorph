// Package modelslibrary joins what morph knows of each priced model for the Console's Models
// page: its prices per 1M tokens (uniai's pricing catalog, or the configured one), its context
// window (llm/model_context_windows.yaml) and whether it is of its provider's latest generation
// (llm/model_latest.yaml).
package modelslibrary

import (
	"strings"

	uniaiapi "github.com/quailyquaily/uniai"

	"github.com/quailyquaily/mistermorph/llm"
)

// Rates are one set of prices, in USD per 1M tokens. A pointer is nil where the catalog gives none.
type Rates struct {
	Input       float64  `json:"input"`
	Output      float64  `json:"output"`
	CachedInput *float64 `json:"cached_input,omitempty"`
	CacheWrite  *float64 `json:"cache_write,omitempty"`
}

// Tier is the rates of requests up to MaxInputTokens input tokens (nil: and above).
type Tier struct {
	MaxInputTokens *int `json:"max_input_tokens,omitempty"`
	Rates
}

// Model is one priced chat model.
type Model struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Rates are the model's standard rates: its flat ones, or its first tier's.
	Rates
	// Tiers are set when the price depends on a request's input tokens; the first repeats Rates.
	Tiers               []Tier `json:"tiers,omitempty"`
	ContextWindowTokens int64  `json:"context_window_tokens,omitempty"`
	MaxOutputTokens     int64  `json:"max_output_tokens,omitempty"`
	Latest              bool   `json:"latest"`
}

// Library is the Models page's data.
type Library struct {
	Models []Model `json:"models"`
	// LatestCheckedAt is the day the latest-generation list was last gone through.
	LatestCheckedAt string `json:"latest_checked_at,omitempty"`
}

// Build lists the chat models catalog prices, in its order (a provider's newest first). A rule
// with no input or no output price is left out: there is nothing to compare it by.
func Build(catalog *uniaiapi.PricingCatalog) Library {
	lib := Library{Models: []Model{}, LatestCheckedAt: llm.LatestModelsCheckedAt()}
	if catalog == nil {
		return lib
	}
	seen := map[string]struct{}{}
	for _, rule := range catalog.Chat {
		name := strings.TrimSpace(rule.Model)
		provider := strings.TrimSpace(rule.InferenceProvider)
		if name == "" {
			continue
		}
		model := Model{Provider: provider, Model: name}
		if len(rule.Tiers) > 0 {
			for _, tier := range rule.Tiers {
				model.Tiers = append(model.Tiers, Tier{
					MaxInputTokens: tier.MaxInputTokens,
					Rates: Rates{
						Input:       tier.InputUSDPerMillion,
						Output:      tier.OutputUSDPerMillion,
						CachedInput: tier.CachedInputUSDPerMillion,
						CacheWrite:  tier.CacheCreationInputUSDPerMillion,
					},
				})
			}
			model.Rates = model.Tiers[0].Rates
			if len(model.Tiers) == 1 {
				model.Tiers = nil
			}
		} else {
			model.Rates = Rates{
				Input:       rule.InputUSDPerMillion,
				Output:      rule.OutputUSDPerMillion,
				CachedInput: rule.CachedInputUSDPerMillion,
				CacheWrite:  rule.CacheCreationInputUSDPerMillion,
			}
		}
		if model.Input <= 0 || model.Output <= 0 {
			continue
		}
		// The catalog may price one name twice (a preview's free rule beside its paid one): the first priced one stands.
		key := strings.ToLower(provider + "\x00" + name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if window, ok := llm.ResolveModelContextWindow(name); ok {
			model.ContextWindowTokens = window.ContextWindowTokens
			model.MaxOutputTokens = window.MaxOutputTokens
		}
		model.Latest = llm.IsLatestModel(provider, name)
		lib.Models = append(lib.Models, model)
	}
	return lib
}
