package llm

import (
	"embed"
	"sort"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

//go:embed model_latest.yaml
var modelLatestFS embed.FS

type modelLatestCatalog struct {
	CheckedAt string              `yaml:"checked_at"`
	Providers map[string][]string `yaml:"providers"`
}

var (
	modelLatestOnce      sync.Once
	modelLatestSet       map[string]struct{}
	modelLatestCheckedAt string
)

func modelLatestKey(provider, model string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + "\x00" + strings.ToLower(strings.TrimSpace(model))
}

func loadModelLatest() {
	modelLatestSet = map[string]struct{}{}
	data, err := modelLatestFS.ReadFile("model_latest.yaml")
	if err != nil {
		return
	}
	var catalog modelLatestCatalog
	if err := yaml.Unmarshal(data, &catalog); err != nil {
		return
	}
	modelLatestCheckedAt = strings.TrimSpace(catalog.CheckedAt)
	for provider, models := range catalog.Providers {
		for _, model := range models {
			if strings.TrimSpace(model) == "" {
				continue
			}
			modelLatestSet[modelLatestKey(provider, model)] = struct{}{}
		}
	}
}

// IsLatestModel reports whether model is of its provider's latest generation: the newest release
// of one of the lines the provider sells (llm/model_latest.yaml). The names are the pricing
// catalog's, matched without regard to case.
func IsLatestModel(provider, model string) bool {
	modelLatestOnce.Do(loadModelLatest)
	_, ok := modelLatestSet[modelLatestKey(provider, model)]
	return ok
}

// LatestModels lists the latest generation as "provider/model", sorted.
func LatestModels() []string {
	modelLatestOnce.Do(loadModelLatest)
	out := make([]string, 0, len(modelLatestSet))
	for key := range modelLatestSet {
		out = append(out, strings.Replace(key, "\x00", "/", 1))
	}
	sort.Strings(out)
	return out
}

// LatestModelsCheckedAt is the day the list was last gone through (YYYY-MM-DD).
func LatestModelsCheckedAt() string {
	modelLatestOnce.Do(loadModelLatest)
	return modelLatestCheckedAt
}
