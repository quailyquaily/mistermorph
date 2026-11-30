package modelslibrary

import (
	"strings"
	"testing"

	uniaiapi "github.com/quailyquaily/uniai"

	"github.com/quailyquaily/mistermorph/llm"
)

func find(lib Library, provider, model string) (Model, bool) {
	for _, item := range lib.Models {
		if item.Provider == provider && item.Model == model {
			return item, true
		}
	}
	return Model{}, false
}

func TestBuildDefaultCatalog(t *testing.T) {
	lib := Build(uniaiapi.DefaultPricingCatalog())
	if len(lib.Models) < 100 {
		t.Fatalf("Build() = %d models, want the catalog's chat models", len(lib.Models))
	}
	if lib.LatestCheckedAt == "" {
		t.Fatalf("LatestCheckedAt is empty")
	}
	for _, item := range lib.Models {
		if item.Input <= 0 || item.Output <= 0 {
			t.Fatalf("%s/%s has no input or output price", item.Provider, item.Model)
		}
	}

	astra, ok := find(lib, "openai", "gpt-6.2-astra")
	if !ok {
		t.Fatalf("gpt-6.2-astra is not listed")
	}
	if astra.Input != 8 || astra.Output != 40 || astra.CachedInput == nil || *astra.CachedInput != 0.4 {
		t.Fatalf("gpt-6.2-astra standard rates = %+v", astra.Rates)
	}
	if len(astra.Tiers) != 2 || astra.Tiers[0].MaxInputTokens == nil || *astra.Tiers[0].MaxInputTokens != 272000 {
		t.Fatalf("gpt-6.2-astra tiers = %+v", astra.Tiers)
	}
	if astra.Tiers[1].MaxInputTokens != nil || astra.Tiers[1].Input != 16 || astra.Tiers[1].Output != 60 {
		t.Fatalf("gpt-6.2-astra long-context tier = %+v", astra.Tiers[1])
	}
	if astra.ContextWindowTokens != 1050000 || !astra.Latest {
		t.Fatalf("gpt-6.2-astra window, latest = %d, %v", astra.ContextWindowTokens, astra.Latest)
	}

	fable, ok := find(lib, "anthropic", "claude-fable-5-2")
	if !ok || len(fable.Tiers) != 0 || fable.Input != 8 || fable.MaxOutputTokens != 128000 || !fable.Latest {
		t.Fatalf("claude-fable-5-2 = %+v, found %v", fable, ok)
	}
	if old, ok := find(lib, "openai", "gpt-5.5-pro"); !ok || old.Latest {
		t.Fatalf("gpt-5.5-pro = %+v, found %v: want listed, not latest", old, ok)
	}
}

// Every model named in llm/model_latest.yaml is one the default catalog prices: a name that was
// renamed or dropped upstream would silently leave its provider without a latest generation.
func TestLatestModelsArePriced(t *testing.T) {
	lib := Build(uniaiapi.DefaultPricingCatalog())
	priced := map[string]bool{}
	latest := 0
	for _, item := range lib.Models {
		priced[strings.ToLower(item.Provider+"/"+item.Model)] = true
		if item.Latest {
			latest++
		}
	}
	for _, name := range llm.LatestModels() {
		if !priced[name] {
			t.Errorf("llm/model_latest.yaml names %s, which the pricing catalog does not price", name)
		}
	}
	if latest != len(llm.LatestModels()) {
		t.Errorf("%d models are marked latest, the list has %d", latest, len(llm.LatestModels()))
	}
}

func TestBuildLeavesOutUnpricedAndRepeats(t *testing.T) {
	cached := 0.5
	lib := Build(&uniaiapi.PricingCatalog{Chat: []uniaiapi.ChatPricingRule{
		{InferenceProvider: "x", Model: "free", InputUSDPerMillion: 1},
		{InferenceProvider: "x", Model: "paid", InputUSDPerMillion: 1, OutputUSDPerMillion: 2, CachedInputUSDPerMillion: &cached},
		{InferenceProvider: "x", Model: "paid", InputUSDPerMillion: 9, OutputUSDPerMillion: 9},
		{InferenceProvider: "x", Model: " "},
	}})
	if len(lib.Models) != 1 || lib.Models[0].Model != "paid" || lib.Models[0].Input != 1 || lib.Models[0].Latest {
		t.Fatalf("Build() = %+v", lib.Models)
	}
	if got := Build(nil); got.Models == nil || len(got.Models) != 0 {
		t.Fatalf("Build(nil) = %+v, want an empty list", got.Models)
	}
}
