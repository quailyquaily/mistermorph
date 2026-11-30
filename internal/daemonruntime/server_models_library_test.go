package daemonruntime

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

type modelsLibraryPayload struct {
	Models []struct {
		Provider string  `json:"provider"`
		Model    string  `json:"model"`
		Input    float64 `json:"input"`
		Output   float64 `json:"output"`
		Latest   bool    `json:"latest"`
		Tiers    []struct {
			MaxInputTokens *int    `json:"max_input_tokens"`
			Input          float64 `json:"input"`
		} `json:"tiers"`
		ContextWindowTokens int64 `json:"context_window_tokens"`
	} `json:"models"`
	LatestCheckedAt string `json:"latest_checked_at"`
}

func getModelsLibrary(t *testing.T, mux *http.ServeMux, method, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/models/library", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestModelsLibraryRoute(t *testing.T) {
	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: testRuntimePaths(t.TempDir())})

	if rec := getModelsLibrary(t, mux, http.MethodGet, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: status = %d, want 401", rec.Code)
	}
	if rec := getModelsLibrary(t, mux, http.MethodPost, "token"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status = %d, want 405", rec.Code)
	}
	rec := getModelsLibrary(t, mux, http.MethodGet, "token")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var payload modelsLibraryPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Models) < 100 || payload.LatestCheckedAt == "" {
		t.Fatalf("models = %d, latest_checked_at = %q", len(payload.Models), payload.LatestCheckedAt)
	}
	for _, model := range payload.Models {
		if model.Provider == "openai" && model.Model == "gpt-6.2-astra" {
			if !model.Latest || model.Input != 8 || model.ContextWindowTokens != 1050000 || len(model.Tiers) != 2 || model.Tiers[1].Input != 16 {
				t.Fatalf("gpt-6.2-astra = %+v", model)
			}
			return
		}
	}
	t.Fatalf("gpt-6.2-astra is not in the library")
}

// The page prices requests with the catalog the usage totals are priced with: the configured file's.
func TestModelsLibraryRouteUsesTheConfiguredPricingFile(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	configDir := t.TempDir()
	content := "version: uniai.pricing.v1\nchat:\n  - inference_provider: openai\n    model: test-model\n    input_usd_per_million: 3\n    output_usd_per_million: 7\n"
	if err := os.WriteFile(filepath.Join(configDir, "pricing.yaml"), []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	settings := viper.New()
	settings.Set("config", filepath.Join(configDir, "config.yaml"))
	settings.Set("llm.pricing_file", "pricing.yaml")

	mux := http.NewServeMux()
	RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "token", RuntimePaths: testRuntimePaths(t.TempDir()), AgentSettingsReader: settings})
	rec := getModelsLibrary(t, mux, http.MethodGet, "token")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var payload modelsLibraryPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Models) != 1 || payload.Models[0].Model != "test-model" || payload.Models[0].Input != 3 || payload.Models[0].Output != 7 || payload.Models[0].Latest {
		t.Fatalf("models = %+v", payload.Models)
	}
}
