package plugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
)

func TestBuiltinModelsPluginAndCapabilityGate(t *testing.T) {
	BuiltinsForTest(t)
	ctx := context.Background()
	stateDir := t.TempDir()
	store := NewStore(stateDir)

	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, rec := range records {
		if rec.Name == "models" {
			if !rec.Builtin || !rec.Enabled {
				t.Fatalf("models record = %+v, want builtin & enabled", rec)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("builtin models plugin not listed")
	}

	// Verify Canvas metadata and precompiled fallback (without MISTER_MORPH_PLUGIN_COMPILER).
	t.Setenv("MISTER_MORPH_PLUGIN_COMPILER", "")
	view, err := store.canvasView(ctx, "models", nativeCanvasRuntime)
	if err != nil {
		t.Fatalf("canvasView(models) = %v", err)
	}
	if view.Type != CanvasTypeNative || view.Surface != CanvasSurfaceNav || view.Runtime != nativeCanvasRuntime || !strings.Contains(view.Module, "models-page") || !strings.Contains(view.Module, "bottom-inset") {
		t.Fatalf("unexpected native canvas view: type=%q surface=%q runtime=%q len(module)=%d", view.Type, view.Surface, view.Runtime, len(view.Module))
	}
	studioView, err := store.canvasView(ctx, "image-studio", nativeCanvasRuntime)
	if err != nil {
		t.Fatalf("canvasView(image-studio) = %v", err)
	}
	if studioView.Type != CanvasTypeNative || studioView.Surface != CanvasSurfaceBoth || studioView.Runtime != nativeCanvasRuntime || !strings.Contains(studioView.Module, "image-studio-page") || !strings.Contains(studioView.Module, "bottom-inset") {
		t.Fatalf("unexpected image-studio native canvas view: type=%q surface=%q runtime=%q len(module)=%d", studioView.Type, studioView.Surface, studioView.Runtime, len(studioView.Module))
	}
	uiDTS, err := os.ReadFile(filepath.Join("..", "..", "assets", "schema", "morph-plugin-ui.d.ts"))
	if err != nil {
		t.Fatalf("read morph-plugin-ui.d.ts: %v", err)
	}
	if !strings.Contains(string(uiDTS), "bottomInset: number;") {
		t.Fatalf("morph-plugin-ui.d.ts missing bottomInset: number; declaration")
	}

	// Run default `refresh` action against default pricing catalog.
	res, err := store.CanvasAction(ctx, CanvasActionRequest{
		Name:   "models",
		Action: "refresh",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(refresh) = %v", err)
	}
	if !res.Ran || res.State == nil {
		t.Fatalf("CanvasAction(refresh) result = %+v", res)
	}
	var payload struct {
		Models          []llm.PricedModel `json:"models"`
		LatestCheckedAt string            `json:"latest_checked_at"`
		RefreshedAt     string            `json:"refreshed_at"`
	}
	if err := json.Unmarshal(res.State.State, &payload); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if len(payload.Models) < 100 || payload.LatestCheckedAt == "" || payload.RefreshedAt == "" {
		t.Fatalf("unexpected models state: count=%d checked=%q refreshed=%q", len(payload.Models), payload.LatestCheckedAt, payload.RefreshedAt)
	}

	// Custom catalog override via WithModelsCatalog (e.g. llm.pricing_file).
	store.WithModelsCatalog(func(_ context.Context) (any, error) {
		return llm.PricedCatalog{
			LatestCheckedAt: "2027-01-02",
			Models: []llm.PricedModel{{
				Provider:         "custom",
				Model:            "local-pro",
				PricedModelRates: llm.PricedModelRates{Input: 1.5, Output: 4.5},
				Latest:           true,
			}},
		}, nil
	})
	res2, err := store.CanvasAction(ctx, CanvasActionRequest{
		Name:   "models",
		Action: "refresh",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(refresh custom) = %v", err)
	}
	var customPayload struct {
		Models []llm.PricedModel `json:"models"`
	}
	if err := json.Unmarshal(res2.State.State, &customPayload); err != nil {
		t.Fatal(err)
	}
	if len(customPayload.Models) != 1 || customPayload.Models[0].Model != "local-pro" {
		t.Fatalf("custom catalog = %+v", customPayload.Models)
	}

	// Capability gate: a plugin without "models" in capabilities is denied `host.models.catalog()`.
	unprivDir := filepath.Join(t.TempDir(), "unpriv")
	writeFile(t, filepath.Join(unprivDir, NativeManifest), `{
		"schema_version": 2,
		"name": "unpriv",
		"canvas": {
			"entry": "Page.tsx",
			"type": "native",
			"actions": [{"name": "peek", "entry": "actions.js", "confirm": false}]
		}
	}`)
	writeFile(t, filepath.Join(unprivDir, "Page.tsx"), `import {mount,Text} from "nsh"; mount(() => <Text>Hi</Text>);`)
	writeFile(t, filepath.Join(unprivDir, "actions.js"), `export async function onAction(host) { await host.models.catalog(); }`)
	if _, err := store.Install(ctx, InstallOptions{Source: unprivDir, FromPerson: true}); err != nil {
		t.Fatalf("install unpriv: %v", err)
	}
	if _, err := store.CanvasAction(ctx, CanvasActionRequest{Name: "unpriv", Action: "peek", Args: json.RawMessage(`{}`)}, nil); err == nil || !strings.Contains(err.Error(), "models") {
		t.Fatalf("expected capability denial for unpriv plugin, got: %v", err)
	}

	// If morph-plugin-compiler is available in ./bin/, verify live compilation matches too.
	if compilerAbs, err := filepath.Abs("../../bin/morph-plugin-compiler"); err == nil {
		if _, statErr := os.Stat(compilerAbs); statErr == nil {
			t.Setenv("MISTER_MORPH_PLUGIN_COMPILER", compilerAbs)
			liveView, err := store.canvasView(ctx, "models", nativeCanvasRuntime)
			if err != nil || !strings.Contains(liveView.Module, "models-page") {
				t.Fatalf("live compiler canvasView = %v", err)
			}
		}
	}
}
