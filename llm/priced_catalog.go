package llm

import (
	"strings"

	uniaiapi "github.com/quailyquaily/uniai"
)

// PricedModelRates are one set of prices, in USD per 1M tokens. A pointer is nil where the catalog gives none.
type PricedModelRates struct {
	Input       float64  `json:"input"`
	Output      float64  `json:"output"`
	CachedInput *float64 `json:"cached_input,omitempty"`
	CacheWrite  *float64 `json:"cache_write,omitempty"`
}

// PricedModelTier is the rates of requests up to MaxInputTokens input tokens (nil: and above).
type PricedModelTier struct {
	MaxInputTokens *int `json:"max_input_tokens,omitempty"`
	PricedModelRates
}

// PricedModel is one priced chat model joined with its context window and latest-generation flag.
type PricedModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// PricedModelRates are the model's standard rates: its flat ones, or its first tier's.
	PricedModelRates
	// Tiers are set when the price depends on a request's input tokens; the first repeats PricedModelRates.
	Tiers               []PricedModelTier `json:"tiers,omitempty"`
	ContextWindowTokens int64             `json:"context_window_tokens,omitempty"`
	MaxOutputTokens     int64             `json:"max_output_tokens,omitempty"`
	Latest              bool              `json:"latest"`
}

// PricedCatalog lists priced chat models joined with context windows and latest-generation metadata.
type PricedCatalog struct {
	Models []PricedModel `json:"models"`
	// LatestCheckedAt is the day the latest-generation list was last gone through.
	LatestCheckedAt string `json:"latest_checked_at,omitempty"`
}

// BuildPricedCatalog lists the chat models catalog prices, in its order (a provider's newest first).
// A rule with no input or no output price is left out: there is nothing to compare it by.
func BuildPricedCatalog(catalog *uniaiapi.PricingCatalog) PricedCatalog {
	lib := PricedCatalog{Models: []PricedModel{}, LatestCheckedAt: LatestModelsCheckedAt()}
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
		model := PricedModel{Provider: provider, Model: name}
		if len(rule.Tiers) > 0 {
			for _, tier := range rule.Tiers {
				model.Tiers = append(model.Tiers, PricedModelTier{
					MaxInputTokens: tier.MaxInputTokens,
					PricedModelRates: PricedModelRates{
						Input:       tier.InputUSDPerMillion,
						Output:      tier.OutputUSDPerMillion,
						CachedInput: tier.CachedInputUSDPerMillion,
						CacheWrite:  tier.CacheCreationInputUSDPerMillion,
					},
				})
			}
			model.PricedModelRates = model.Tiers[0].PricedModelRates
			if len(model.Tiers) == 1 {
				model.Tiers = nil
			}
		} else {
			model.PricedModelRates = PricedModelRates{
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
		if window, ok := ResolveModelContextWindow(name); ok {
			model.ContextWindowTokens = window.ContextWindowTokens
			model.MaxOutputTokens = window.MaxOutputTokens
		}
		model.Latest = IsLatestModel(provider, name)
		lib.Models = append(lib.Models, model)
	}
	return lib
}
