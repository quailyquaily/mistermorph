package pluginimage_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/imagesession"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pluginimage"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/toolsutil"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

type stubImageClient struct {
	genCalls  int
	editCalls int
	genReq    llm.ImageRequest
	editReq   llm.ImageEditRequest
	assetData []byte
	mimeType  string
}

func makeSolidPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / max(1, w)),
				G: uint8((y * 255) / max(1, h)),
				B: 180,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeSolidJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / max(1, w)),
				G: 120,
				B: uint8((y * 255) / max(1, h)),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeDataURLConfig(t *testing.T, dataURL string) (image.Config, []byte) {
	t.Helper()
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		t.Fatalf("expected %q prefix, got %q", prefix, dataURL[:min(len(dataURL), 40)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	if err != nil {
		t.Fatalf("decode base64 data URL: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode JPEG config from data URL: %v", err)
	}
	return cfg, raw
}

func (s *stubImageClient) GenerateImage(_ context.Context, req llm.ImageRequest) (llm.ImageResult, error) {
	s.genCalls++
	s.genReq = req
	mime := s.mimeType
	if mime == "" {
		mime = "image/png"
	}
	return llm.ImageResult{
		Image: llm.ImageAsset{
			Data:          s.assetData,
			MIMEType:      mime,
			RevisedPrompt: "cinematic " + req.Prompt,
		},
		Usage: llm.Usage{InputTokens: 20, OutputTokens: 100},
	}, nil
}

func (s *stubImageClient) EditImage(_ context.Context, req llm.ImageEditRequest) (llm.ImageResult, error) {
	s.editCalls++
	s.editReq = req
	mime := s.mimeType
	if mime == "" {
		mime = "image/png"
	}
	return llm.ImageResult{
		Image: llm.ImageAsset{
			Data:          s.assetData,
			MIMEType:      mime,
			RevisedPrompt: "edited " + req.Prompt,
		},
		Usage: llm.Usage{InputTokens: 40, OutputTokens: 120},
	}, nil
}

func TestImageStudioGenerateEditLineageSandboxAndCanvasActions(t *testing.T) {
	plugins.BuiltinsForTest(t)
	ctx := context.Background()
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	workspaceDir := t.TempDir()
	roots := pathroots.New(workspaceDir, cacheDir, stateDir)

	client := &stubImageClient{assetData: makeSolidPNGBytes(t, 16, 16)}
	sessionStore := imagesession.NewStore(stateDir)
	scope := imagesession.NewScope("console:topic-1")

	reg := tools.NewRegistry()
	pluginimage.RegisterTools(reg, pluginimage.ToolConfig{
		GenerateEnabled: true,
		EditEnabled:     true,
		Client:          client,
		Profile:         "painter",
		Provider:        "openai",
		Model:           "gpt-image-2",
		Roots:           roots,
		Session:         sessionStore,
		Scope:           scope,
	})

	genTool, ok := reg.Get("image_generate")
	if !ok {
		t.Fatal("image_generate not registered")
	}
	editTool, ok := reg.Get("image_edit")
	if !ok {
		t.Fatal("image_edit not registered")
	}

	// 1. Refuse writing into file_state_dir.
	if _, err := genTool.Execute(ctx, map[string]any{
		"prompt":      "mountain cabin",
		"output_path": "file_state_dir/secret.png",
	}); err == nil || !strings.Contains(err.Error(), "file_state_dir") {
		t.Fatalf("expected file_state_dir refusal, got: %v", err)
	}

	// 2. Generate image into file_cache_dir/images/.
	genOut, err := genTool.Execute(ctx, map[string]any{
		"prompt": "mountain cabin at sunrise",
	})
	if err != nil {
		t.Fatalf("image_generate Execute() = %v", err)
	}
	var genRes struct {
		Image struct {
			Path          string `json:"path"`
			MIMEType      string `json:"mime_type"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"image"`
		ActiveImageID string `json:"active_image_id"`
	}
	if err := json.Unmarshal([]byte(genOut), &genRes); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(genRes.Image.Path, "file_cache_dir/images/") || genRes.ActiveImageID == "" {
		t.Fatalf("unexpected generate output: %+v", genRes)
	}

	// 3. Follow-up edit using `use_active_image: true` records parent lineage.
	editOut, err := editTool.Execute(ctx, map[string]any{
		"prompt":           "add northern lights in the sky",
		"use_active_image": true,
	})
	if err != nil {
		t.Fatalf("image_edit Execute() = %v", err)
	}
	var editRes struct {
		ActiveImageID string `json:"active_image_id"`
	}
	if err := json.Unmarshal([]byte(editOut), &editRes); err != nil {
		t.Fatal(err)
	}
	if editRes.ActiveImageID == "" || editRes.ActiveImageID == genRes.ActiveImageID {
		t.Fatalf("expected new active_image_id after edit: gen=%q edit=%q", genRes.ActiveImageID, editRes.ActiveImageID)
	}

	// 4. Canvas refresh & clear_history actions inspect studio gallery via host.image with thumbnails.
	store := plugins.NewStore(stateDir).WithImageOp(pluginimage.CanvasImageOp(func(_ *plugins.Plugin) pluginimage.CanvasConfig {
		return pluginimage.CanvasConfig{
			Status: pluginimage.RouteStatus{
				Configured: true,
				Profile:    "painter",
				Provider:   "openai",
				Model:      "gpt-image-2",
			},
			GenerateEnabled: true,
			EditEnabled:     true,
			Roots:           roots,
			Client:          client,
		}
	}))
	actionRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "refresh",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(refresh) = %v", err)
	}
	var state struct {
		Status pluginimage.RouteStatus    `json:"status"`
		Items  []pluginimage.GalleryEntry `json:"items"`
	}
	if err := json.Unmarshal(actionRes.State.State, &state); err != nil {
		t.Fatal(err)
	}
	if !state.Status.Configured || state.Status.Profile != "painter" || len(state.Items) != 2 {
		t.Fatalf("unexpected studio canvas state: %+v", state)
	}
	if state.Items[0].Source != "image_edit" || len(state.Items[0].ParentIDs) != 1 || state.Items[0].ParentIDs[0] != genRes.ActiveImageID {
		t.Fatalf("expected parent lineage on edited item, got: %+v", state.Items[0])
	}
	if state.Items[0].ThumbnailDataURL == "" || state.Items[0].PreviewDataURL == "" || state.Items[0].Missing {
		t.Fatalf("expected preview data on selected first item, got: %+v", state.Items[0])
	}
	if state.Items[1].ThumbnailDataURL == "" || state.Items[1].PreviewDataURL != "" {
		t.Fatalf("expected thumbnail-only on non-selected second item, got thumb=%v preview=%v", state.Items[1].ThumbnailDataURL != "", state.Items[1].PreviewDataURL != "")
	}

	clearRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "clear_history",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(clear_history) = %v", err)
	}
	if err := json.Unmarshal(clearRes.State.State, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Items) != 0 {
		t.Fatalf("expected cleared gallery items, got %d", len(state.Items))
	}

	// 5. Profile override and plugin disablement via Settings > Plugins.
	if err := store.SetConfig(ctx, "image-studio", plugins.ConfigUpdate{
		Values: map[string]any{
			"generate_enabled": true,
			"edit_enabled":     false,
			"profile":          "gemini_art",
		},
	}); err != nil {
		t.Fatalf("SetConfig(image-studio) = %v", err)
	}
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_state_dir: ` + stateDir + `
file_cache_dir: ` + cacheDir + `
llm:
  provider: openai
  api_key: default-key
  model: gpt-5.4
  profiles:
    gemini_art:
      provider: gemini
      api_key: gem-key
      model: imagen-4
`)); err != nil {
		t.Fatal(err)
	}
	loadedCfg := toolsutil.LoadImageToolsRegisterConfigFromReader(v)
	if !loadedCfg.GenerateEnabled || loadedCfg.EditEnabled || loadedCfg.Provider != "gemini" || loadedCfg.Model != "imagen-4" || loadedCfg.Profile != "gemini_art" {
		t.Fatalf("unexpected profile/config resolution: %+v", loadedCfg)
	}

	if err := store.SetEnabled("image-studio", false); err != nil {
		t.Fatal(err)
	}
	disabledReg := tools.NewRegistry()
	pluginimage.RegisterTools(disabledReg, pluginimage.ToolConfig{
		GenerateEnabled: true,
		EditEnabled:     true,
		Client:          client,
		Provider:        "openai",
		Model:           "gpt-image-2",
		Roots:           roots,
	})
	if _, ok := disabledReg.Get("image_generate"); ok {
		t.Fatal("image_generate should not register when image-studio plugin is disabled")
	}

	// Check precompiled native TSX canvas view loads cleanly without compiler env set, and matches Console fixture.
	if err := store.SetEnabled("image-studio", true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISTER_MORPH_PLUGIN_COMPILER", "")
	handler := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir: stateDir,
		Active:   func() bool { return true },
	})
	mux := http.NewServeMux()
	for route, serve := range handler.Routes() {
		mux.HandleFunc(route, serve)
	}
	req := httptest.NewRequest(http.MethodGet, "/settings/plugins/canvas?name=image-studio&native=0.10.1", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /settings/plugins/canvas?name=image-studio&native=0.10.1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var view plugins.CanvasView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Runtime != "0.10.1" || !strings.Contains(view.Module, "image-studio-composer") {
		t.Fatalf("expected precompiled native module for image-studio, runtime=%q len(module)=%d", view.Runtime, len(view.Module))
	}

	canonicalPage, err := os.ReadFile(filepath.Join("..", "plugins", "builtin", "image-studio", "canvas", "Page.tsx"))
	if err != nil {
		t.Fatalf("read canonical Page.tsx: %v", err)
	}
	fixturePagePath := filepath.Join("..", "..", "web", "console-nsh", "tests", "fixtures", "image-studio-canvas", "App.tsx")
	fixturePage, err := os.ReadFile(fixturePagePath)
	if err != nil {
		t.Fatalf("read console test fixture %s: %v", fixturePagePath, err)
	}
	const marker = "// --- BEGIN Page.tsx ---\n"
	idx := bytes.Index(fixturePage, []byte(marker))
	if idx < 0 {
		t.Fatalf("fixture %s missing %q marker", fixturePagePath, strings.TrimSpace(marker))
	}
	wantBody := bytes.Replace(canonicalPage, []byte("import { Button, Card, Empty, Input, Progress, Tabs } from \"morph/ui\";\n"), nil, 1)
	gotBody := fixturePage[idx+len(marker):]
	if !bytes.Equal(wantBody, gotBody) {
		t.Fatalf("console test fixture %s drifted from internal/plugins/builtin/image-studio/canvas/Page.tsx", fixturePagePath)
	}
}

func TestCanvasDirectGenerateEditLineagePreviewsAndConfinement(t *testing.T) {
	plugins.BuiltinsForTest(t)
	ctx := context.Background()
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	workspaceDir := t.TempDir()
	outsideDir := t.TempDir()
	roots := pathroots.New(workspaceDir, cacheDir, stateDir)

	// 1600x1000 PNG to verify thumbnail (<=320px) and on-demand preview (<=1024px) downscaling bounds.
	largePNG := makeSolidPNGBytes(t, 1600, 1000)
	client := &stubImageClient{
		assetData: largePNG,
		mimeType:  "image/png",
	}
	configured := false
	genEnabled := true
	editEnabled := true

	store := plugins.NewStore(stateDir).WithImageOp(pluginimage.CanvasImageOp(func(_ *plugins.Plugin) pluginimage.CanvasConfig {
		return pluginimage.CanvasConfig{
			Status: pluginimage.RouteStatus{
				Configured: configured,
				Profile:    "studio_art",
				Provider:   "openai",
				Model:      "gpt-image-1",
			},
			GenerateEnabled: genEnabled,
			EditEnabled:     editEnabled,
			Roots:           roots,
			Client:          client,
		}
	}))

	// 1. Unconfigured route returns a clear, user-actionable error on direct Canvas generate/edit.
	_, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "generate",
		Args:   json.RawMessage(`{"prompt":"sunset lighthouse"}`),
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "Settings") {
		t.Fatalf("expected unconfigured Settings guidance error, got: %v", err)
	}
	if client.genCalls != 0 {
		t.Fatalf("expected 0 GenerateImage calls while unconfigured, got %d", client.genCalls)
	}

	// 2. Enable route and run standalone direct Canvas `generate` (no TopicID, no chat task runner).
	configured = true
	genRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "generate",
		Args:   json.RawMessage(`{"prompt":"sunset lighthouse"}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(generate) = %v", err)
	}
	if !genRes.Ran || genRes.State == nil {
		t.Fatalf("expected ran=true with immediate state, got: %+v", genRes)
	}
	type studioCanvasState struct {
		Status     pluginimage.RouteStatus    `json:"status"`
		SelectedID string                     `json:"selected_id"`
		Items      []pluginimage.GalleryEntry `json:"items"`
	}
	mustDecodeState := func(raw json.RawMessage) studioCanvasState {
		t.Helper()
		var out studioCanvasState
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	state := mustDecodeState(genRes.State.State)
	if len(state.Items) != 1 {
		t.Fatalf("expected 1 item after generate, got %d", len(state.Items))
	}
	first := state.Items[0]
	if !strings.HasPrefix(first.ID, "img_") || state.SelectedID != first.ID {
		t.Fatalf("expected generated item selected immediately: id=%q selected_id=%q", first.ID, state.SelectedID)
	}
	if first.Width != 1600 || first.Height != 1000 || first.Missing {
		t.Fatalf("unexpected generated dimensions/missing: %+v", first)
	}

	// Verify thumbnail bounds (<= 320px longest edge, <= 18 KB raw) and preview bounds (<= 1024px longest edge).
	thumbCfg, thumbRaw := decodeDataURLConfig(t, first.ThumbnailDataURL)
	if thumbCfg.Width != 320 || thumbCfg.Height != 200 || len(thumbRaw) > 18*1024 {
		t.Fatalf("thumbnail bounds violated: %dx%d (%d bytes)", thumbCfg.Width, thumbCfg.Height, len(thumbRaw))
	}
	previewCfg, previewRaw := decodeDataURLConfig(t, first.PreviewDataURL)
	if previewCfg.Width != 1024 || previewCfg.Height != 640 || len(previewRaw) > 180*1024 {
		t.Fatalf("preview bounds violated: %dx%d (%d bytes)", previewCfg.Width, previewCfg.Height, len(previewRaw))
	}

	// 3. Direct Canvas `edit` with JPEG response sets ParentIDs to the source gallery item's ID and decodes JPEG preview.
	client.assetData = makeSolidJPEGBytes(t, 900, 1200)
	client.mimeType = "image/jpeg"
	editArgs, _ := json.Marshal(map[string]any{
		"prompt":     "turn into starry night",
		"input_path": first.Path,
	})
	editRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "edit",
		Args:   editArgs,
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(edit) = %v", err)
	}
	state = mustDecodeState(editRes.State.State)
	if len(state.Items) != 2 {
		t.Fatalf("expected 2 items after edit, got %d", len(state.Items))
	}
	edited := state.Items[0]
	if edited.Source != "image_edit" || len(edited.ParentIDs) != 1 || edited.ParentIDs[0] != first.ID {
		t.Fatalf("expected edited item ParentIDs=[%s], got %+v", first.ID, edited.ParentIDs)
	}
	if state.SelectedID != edited.ID || edited.MIMEType != "image/jpeg" {
		t.Fatalf("unexpected edited item state: selected=%q mime=%q", state.SelectedID, edited.MIMEType)
	}
	editThumbCfg, _ := decodeDataURLConfig(t, edited.ThumbnailDataURL)
	if editThumbCfg.Height != 320 || editThumbCfg.Width != 240 {
		t.Fatalf("expected portrait JPEG thumbnail 240x320, got %dx%d", editThumbCfg.Width, editThumbCfg.Height)
	}
	editPreviewCfg, _ := decodeDataURLConfig(t, edited.PreviewDataURL)
	if editPreviewCfg.Height != 1024 || editPreviewCfg.Width != 768 {
		t.Fatalf("expected portrait JPEG preview 768x1024, got %dx%d", editPreviewCfg.Width, editPreviewCfg.Height)
	}
	// Non-selected item keeps its thumbnail but omits the 1024px preview_data_url.
	if state.Items[1].ThumbnailDataURL == "" || state.Items[1].PreviewDataURL != "" {
		t.Fatalf("expected non-selected item to carry thumbnail only")
	}

	// 3b. Verify gallery.json on disk never persists preview data URLs or transient projection fields,
	// and verify generate_enabled=false / edit_enabled=false directly reject Canvas generate/edit actions.
	rawGalleryOnDisk, err := os.ReadFile(filepath.Join(store.DataDir("image-studio"), "gallery.json"))
	if err != nil {
		t.Fatalf("read gallery.json: %v", err)
	}
	for _, forbidden := range []string{"thumbnail_data_url", "preview_data_url", "data:image/", `"width"`, `"height"`, `"missing"`} {
		if bytes.Contains(rawGalleryOnDisk, []byte(forbidden)) {
			t.Fatalf("gallery.json must not persist transient preview/projection field %s", forbidden)
		}
	}

	genCallsBeforeDisable := client.genCalls
	genEnabled = false
	if _, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "generate",
		Args:   json.RawMessage(`{"prompt":"blocked when generate disabled"}`),
	}, nil); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected generate-disabled rejection, got: %v", err)
	}
	if client.genCalls != genCallsBeforeDisable {
		t.Fatalf("GenerateImage should not run when generate_enabled=false")
	}
	genEnabled = true

	editCallsBeforeDisable := client.editCalls
	editEnabled = false
	if _, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "edit",
		Args:   editArgs,
	}, nil); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected edit-disabled rejection, got: %v", err)
	}
	if client.editCalls != editCallsBeforeDisable {
		t.Fatalf("EditImage should not run when edit_enabled=false")
	}
	editEnabled = true

	// 4. On-demand `preview` action switches the 1024px preview to `first.ID`.
	prevArgs, _ := json.Marshal(map[string]any{"id": first.ID})
	prevRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "preview",
		Args:   prevArgs,
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(preview) = %v", err)
	}
	state = mustDecodeState(prevRes.State.State)
	if state.Items[0].PreviewDataURL != "" || state.Items[1].PreviewDataURL == "" {
		t.Fatalf("expected on-demand preview on second item (%s) only", first.ID)
	}

	// 5. Missing file on disk sets missing=true with empty preview fields while keeping other items intact.
	firstDiskPath := filepath.Join(cacheDir, strings.TrimPrefix(first.Path, "file_cache_dir/"))
	if err := os.Remove(firstDiskPath); err != nil {
		t.Fatalf("remove first image file: %v", err)
	}
	refreshRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "refresh",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(refresh after delete) = %v", err)
	}
	state = mustDecodeState(refreshRes.State.State)
	if state.Items[0].Missing || state.Items[0].ThumbnailDataURL == "" {
		t.Fatalf("remaining file should still render preview: %+v", state.Items[0])
	}
	if !state.Items[1].Missing || state.Items[1].ThumbnailDataURL != "" || state.Items[1].PreviewDataURL != "" {
		t.Fatalf("deleted file should set missing=true and empty previews: %+v", state.Items[1])
	}

	// 6. Path-escape refusal: tampering gallery.json with paths outside roots or symlinks escaping roots
	// yields missing=true and zero leaked bytes, and edit refuses outside paths.
	outsideSecret := filepath.Join(outsideDir, "secret.png")
	if err := os.WriteFile(outsideSecret, makeSolidPNGBytes(t, 32, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(cacheDir, "images", "escape-link.png")
	_ = os.Symlink(outsideSecret, escapeLink)

	dataDir := store.DataDir("image-studio")
	tampered := []pluginimage.GalleryEntry{
		{
			ID:        "img_abs_escape",
			Path:      outsideSecret,
			MIMEType:  "image/png",
			Bytes:     200,
			Source:    "image_generate",
			Prompt:    "abs escape",
			CreatedAt: "2027-01-02T00:00:00Z",
		},
		{
			ID:        "img_rel_escape",
			Path:      "file_cache_dir/../../" + filepath.Base(outsideDir) + "/secret.png",
			MIMEType:  "image/png",
			Bytes:     200,
			Source:    "image_generate",
			Prompt:    "rel escape",
			CreatedAt: "2027-01-02T00:00:00Z",
		},
		{
			ID:        "img_state_escape",
			Path:      "file_state_dir/secret.png",
			MIMEType:  "image/png",
			Bytes:     200,
			Source:    "image_generate",
			Prompt:    "state escape",
			CreatedAt: "2027-01-02T00:00:00Z",
		},
		{
			ID:        "img_symlink_escape",
			Path:      "file_cache_dir/images/escape-link.png",
			MIMEType:  "image/png",
			Bytes:     200,
			Source:    "image_generate",
			Prompt:    "symlink escape",
			CreatedAt: "2027-01-02T00:00:00Z",
		},
	}
	rawTampered, _ := json.Marshal(tampered)
	if err := os.WriteFile(filepath.Join(dataDir, "gallery.json"), rawTampered, 0o600); err != nil {
		t.Fatal(err)
	}

	escapeRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "refresh",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(refresh tampered) = %v", err)
	}
	state = mustDecodeState(escapeRes.State.State)
	if len(state.Items) != len(tampered) {
		t.Fatalf("expected %d tampered items, got %d", len(tampered), len(state.Items))
	}
	for _, item := range state.Items {
		if !item.Missing || item.ThumbnailDataURL != "" || item.PreviewDataURL != "" {
			t.Fatalf("expected path escape %q to be refused with missing=true and no preview bytes, got: %+v", item.ID, item)
		}
	}

	// Direct Canvas `edit` must also refuse escaping input_path.
	badEditArgs, _ := json.Marshal(map[string]any{
		"prompt":     "attempt escape read",
		"input_path": outsideSecret,
	})
	if _, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "edit",
		Args:   badEditArgs,
	}, nil); err == nil {
		t.Fatal("expected Canvas edit with outside input_path to fail")
	}
}

func TestCanvasEditStopsWithClearErrorWhenPluginProfileIsMissing(t *testing.T) {
	plugins.BuiltinsForTest(t)
	ctx := context.Background()
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	sourcePath := filepath.Join(cacheDir, "images", "source.png")
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, makeSolidPNGBytes(t, 32, 32), 0o600); err != nil {
		t.Fatal(err)
	}

	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_state_dir: ` + stateDir + `
file_cache_dir: ` + cacheDir + `
llm:
  provider: openai
  api_key: valid-default-key
  model: gpt-5.4
`)); err != nil {
		t.Fatal(err)
	}

	store := plugins.NewStore(stateDir).WithImageOp(pluginimage.CanvasImageOp(func(_ *plugins.Plugin) pluginimage.CanvasConfig {
		return toolsutil.LoadCanvasImageConfig(v, stateDir, cacheDir, "", nil)
	}))
	if err := store.SetConfig(ctx, "image-studio", plugins.ConfigUpdate{
		Values: map[string]any{
			"generate_enabled": true,
			"edit_enabled":     true,
			"profile":          "deleted_private_artist",
		},
	}); err != nil {
		t.Fatalf("SetConfig(image-studio) = %v", err)
	}

	refreshRes, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "refresh",
		Args:   json.RawMessage(`{}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(refresh) = %v", err)
	}
	var state struct {
		Status pluginimage.RouteStatus `json:"status"`
	}
	if err := json.Unmarshal(refreshRes.State.State, &state); err != nil {
		t.Fatal(err)
	}
	if state.Status.Configured || !strings.Contains(state.Status.Error, "deleted_private_artist") {
		t.Fatalf("expected unconfigured status with explicit profile error, got: %+v", state.Status)
	}

	if _, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "edit",
		Args:   json.RawMessage(`{"prompt":"brighten sky","input_path":"file_cache_dir/images/source.png"}`),
	}, nil); err == nil || !strings.Contains(err.Error(), "deleted_private_artist") {
		t.Fatalf("expected Canvas edit to stop with deleted_private_artist error instead of falling back, got: %v", err)
	}
}

func TestWebPPreviewAndSixtyItemCanvasStateBudget(t *testing.T) {
	plugins.BuiltinsForTest(t)
	ctx := context.Background()
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	roots := pathroots.New("", cacheDir, stateDir)

	imagesDir := filepath.Join(cacheDir, "images")
	if err := os.MkdirAll(imagesDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. Valid 1x1 VP8L lossless WebP decodes to a JPEG thumbnail; unsupported/corrupt WebP skips thumbnail without setting missing=true.
	validWebP, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imagesDir, "valid.webp"), validWebP, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(imagesDir, "unsupported.webp"), []byte("RIFF\x10\x00\x00\x00WEBPANIM\x04\x00\x00\x00test"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Populate 60 high-frequency noisy images to verify state.json never exceeds MaxCanvasStateBytes (1 MB).
	noisyImg := image.NewNRGBA(image.Rect(0, 0, 640, 640))
	seed := uint32(0x12345678)
	for y := 0; y < 640; y++ {
		for x := 0; x < 640; x++ {
			seed = seed*1664525 + 1013904223
			noisyImg.SetNRGBA(x, y, color.NRGBA{
				R: uint8(seed >> 24),
				G: uint8(seed >> 16),
				B: uint8(seed >> 8),
				A: 255,
			})
		}
	}
	var noisyBuf bytes.Buffer
	if err := jpeg.Encode(&noisyBuf, noisyImg, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	noisyBytes := noisyBuf.Bytes()

	entries := []pluginimage.GalleryEntry{
		{
			ID:        "img_webp_ok",
			Path:      "file_cache_dir/images/valid.webp",
			MIMEType:  "image/webp",
			Bytes:     len(validWebP),
			Source:    "image_generate",
			Prompt:    "valid webp",
			CreatedAt: "2027-01-02T12:00:00Z",
		},
		{
			ID:        "img_webp_skip",
			Path:      "file_cache_dir/images/unsupported.webp",
			MIMEType:  "image/webp",
			Bytes:     24,
			Source:    "image_generate",
			Prompt:    "unsupported webp",
			CreatedAt: "2027-01-02T12:00:01Z",
		},
	}
	// Build max-length (~8 KiB) prompts & revised prompts with JSON-escaped characters (<, >, &, quotes, newlines)
	// so 60 records' text metadata alone would push uncapped state.json well past MaxCanvasStateBytes (1 MiB).
	longPromptChunk := `watercolor "alpine" <cabin> &晨雾 landscape\n`
	longPrompt := strings.Repeat(longPromptChunk, (8000)/len(longPromptChunk))
	longRevised := "revised: " + strings.Repeat(longPromptChunk, (8000)/len(longPromptChunk))

	for i := 0; i < 58; i++ {
		name := filepath.Join(imagesDir, "noisy_"+string(rune('a'+(i/26)))+string(rune('a'+(i%26)))+".jpg")
		if err := os.WriteFile(name, noisyBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, pluginimage.GalleryEntry{
			ID:            "img_noisy_" + filepath.Base(name),
			Path:          "file_cache_dir/images/" + filepath.Base(name),
			MIMEType:      "image/jpeg",
			Bytes:         len(noisyBytes),
			Source:        "image_generate",
			Prompt:        longPrompt,
			RevisedPrompt: longRevised,
			CreatedAt:     "2027-01-02T12:01:00Z",
		})
	}

	client := &stubImageClient{assetData: noisyBytes, mimeType: "image/jpeg"}
	store := plugins.NewStore(stateDir).WithImageOp(pluginimage.CanvasImageOp(func(_ *plugins.Plugin) pluginimage.CanvasConfig {
		return pluginimage.CanvasConfig{
			Status:          pluginimage.RouteStatus{Configured: true, Provider: "openai", Model: "gpt-image-1"},
			GenerateEnabled: true,
			EditEnabled:     true,
			Roots:           roots,
			Client:          client,
		}
	}))
	dataDir := store.DataDir("image-studio")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rawGallery, _ := json.Marshal(entries)
	if err := os.WriteFile(filepath.Join(dataDir, "gallery.json"), rawGallery, 0o600); err != nil {
		t.Fatal(err)
	}

	// Request on-demand preview for a tail item (#59, well past the thumbnail budget) with 60 long-prompt items.
	tailID := entries[len(entries)-1].ID
	res, err := store.CanvasAction(ctx, plugins.CanvasActionRequest{
		Name:   "image-studio",
		Action: "refresh",
		Args:   json.RawMessage(`{"selected_id":"` + tailID + `"}`),
	}, nil)
	if err != nil {
		t.Fatalf("CanvasAction(refresh 60 long-prompt noisy items) = %v", err)
	}
	if len(res.State.State) >= plugins.MaxCanvasStateBytes {
		t.Fatalf("canvas state %d bytes exceeded MaxCanvasStateBytes (%d)", len(res.State.State), plugins.MaxCanvasStateBytes)
	}
	var state struct {
		Items []pluginimage.GalleryEntry `json:"items"`
	}
	if err := json.Unmarshal(res.State.State, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Items) != 60 {
		t.Fatalf("expected 60 items, got %d", len(state.Items))
	}
	if state.Items[0].Missing || state.Items[0].ThumbnailDataURL == "" {
		t.Fatalf("expected valid WebP thumbnail, got: %+v", state.Items[0])
	}
	if state.Items[1].Missing || state.Items[1].ThumbnailDataURL != "" {
		t.Fatalf("expected unsupported WebP to keep missing=false and empty thumbnail, got: %+v", state.Items[1])
	}
	tailProjected := state.Items[len(state.Items)-1]
	if tailProjected.ID != tailID || tailProjected.PreviewDataURL == "" || tailProjected.Prompt != longPrompt {
		t.Fatalf("expected selected tail item %q to receive 1024px PreviewDataURL and keep full prompt: preview=%v promptLen=%d", tailID, tailProjected.PreviewDataURL != "", len(tailProjected.Prompt))
	}

	// Also verify direct syncCanvasStateLocked (written during tool/Canvas generate) stays under MaxCanvasStateBytes.
	reg := tools.NewRegistry()
	pluginimage.RegisterTools(reg, pluginimage.ToolConfig{
		GenerateEnabled: true,
		Client:          client,
		Provider:        "openai",
		Model:           "gpt-image-1",
		Roots:           roots,
	})
	genTool, ok := reg.Get("image_generate")
	if !ok {
		t.Fatal("image_generate not registered")
	}
	if _, err := genTool.Execute(ctx, map[string]any{"prompt": longPrompt}); err != nil {
		t.Fatalf("genTool.Execute(longPrompt) = %v", err)
	}
	diskState, err := os.ReadFile(filepath.Join(dataDir, plugins.CanvasStateFile))
	if err != nil {
		t.Fatalf("read synced state.json: %v", err)
	}
	if len(diskState) >= plugins.MaxCanvasStateBytes {
		t.Fatalf("synced state.json %d bytes exceeded MaxCanvasStateBytes (%d)", len(diskState), plugins.MaxCanvasStateBytes)
	}
	diskGallery, err := os.ReadFile(filepath.Join(dataDir, "gallery.json"))
	if err != nil {
		t.Fatalf("read gallery.json after 60-item write: %v", err)
	}
	if bytes.Contains(diskGallery, []byte("data:image/")) {
		t.Fatal("gallery.json must never contain embedded preview data URLs")
	}
}
