package pluginimage_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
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
	genReq  llm.ImageRequest
	editReq llm.ImageEditRequest
	pngData []byte
}

func makePNGBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (s *stubImageClient) GenerateImage(_ context.Context, req llm.ImageRequest) (llm.ImageResult, error) {
	s.genReq = req
	return llm.ImageResult{
		Image: llm.ImageAsset{
			Data:          s.pngData,
			MIMEType:      "image/png",
			RevisedPrompt: "cinematic " + req.Prompt,
		},
		Usage: llm.Usage{InputTokens: 20, OutputTokens: 100},
	}, nil
}

func (s *stubImageClient) EditImage(_ context.Context, req llm.ImageEditRequest) (llm.ImageResult, error) {
	s.editReq = req
	return llm.ImageResult{
		Image: llm.ImageAsset{
			Data:          s.pngData,
			MIMEType:      "image/png",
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

	client := &stubImageClient{pngData: makePNGBytes(t)}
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
		Roots:           pathroots.New(workspaceDir, cacheDir, stateDir),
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

	// 4. Canvas refresh & clear_history actions inspect studio gallery via host.image.
	store := plugins.NewStore(stateDir).WithImageOp(pluginimage.CanvasImageOp(func(_ *plugins.Plugin) pluginimage.RouteStatus {
		return pluginimage.RouteStatus{
			Configured: true,
			Profile:    "painter",
			Provider:   "openai",
			Model:      "gpt-image-2",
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
		Roots:           pathroots.New(workspaceDir, cacheDir, stateDir),
	})
	if _, ok := disabledReg.Get("image_generate"); ok {
		t.Fatal("image_generate should not register when image-studio plugin is disabled")
	}

	// Check precompiled native TSX canvas view loads cleanly without compiler env set.
	if err := store.SetEnabled("image-studio", true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISTER_MORPH_PLUGIN_COMPILER", "")
	if _, err := os.Stat(filepath.Join("..", "plugins", "builtin", "image-studio", "canvas", "Page.tsx.js")); err != nil {
		t.Fatalf("missing precompiled Page.tsx.js: %v", err)
	}
}
