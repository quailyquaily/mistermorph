package toolsutil

import (
	"context"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/viper"
)

type fakeRegisterImageClient struct{}

func (fakeRegisterImageClient) GenerateImage(context.Context, llm.ImageRequest) (llm.ImageResult, error) {
	return llm.ImageResult{}, nil
}

func (fakeRegisterImageClient) EditImage(context.Context, llm.ImageEditRequest) (llm.ImageResult, error) {
	return llm.ImageResult{}, nil
}

type recordingRegisterImageClient struct {
	generateReq llm.ImageRequest
}

func (c *recordingRegisterImageClient) GenerateImage(_ context.Context, req llm.ImageRequest) (llm.ImageResult, error) {
	c.generateReq = req
	return llm.ImageResult{Image: llm.ImageAsset{Data: []byte("png"), MIMEType: "image/png"}}, nil
}

func (c *recordingRegisterImageClient) EditImage(context.Context, llm.ImageEditRequest) (llm.ImageResult, error) {
	return llm.ImageResult{}, nil
}

func TestImageToolIntentMatchesLanguages(t *testing.T) {
	tests := []struct {
		name   string
		task   string
		active bool
		want   bool
	}{
		{name: "chinese generate", task: "请帮我生成图片", want: true},
		{name: "japanese edit", task: "この画像を明るくして", want: true},
		{name: "english generate phrase", task: "Create an illustration of a quiet desk", want: true},
		{name: "english generate with article", task: "generate an image of a cat", want: true},
		{name: "english generate picture", task: "generate a picture of a cat", want: true},
		{name: "tool trigger with natural generate words", task: "$image_generate 请帮我生成图片", want: true},
		{name: "tool trigger only is not natural image intent", task: "$image_generate", want: false},
		{name: "english no bare draw", task: "draw conclusions from this log", want: false},
		{name: "follow up requires active state", task: "brighter", active: false, want: false},
		{name: "follow up with active state", task: "brighter", active: true, want: true},
		{name: "follow up with current image path note", task: "brighter\n\nLocal image files available to image_edit:\n- attached image 1: file_cache_dir/input.png", active: false, want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ImageToolIntentMatches(tc.task, tc.active); got != tc.want {
				t.Fatalf("ImageToolIntentMatches() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRegisterRuntimeToolsExplicitImageGenerate(t *testing.T) {
	reg := tools.NewRegistry()
	RegisterRuntimeTools(reg, RuntimeToolsRegisterConfig{
		Image: ImageToolsRegisterConfig{
			GenerateEnabled: false,
			FileCacheDir:    t.TempDir(),
			Configured:      true,
			Provider:        "openai",
			Model:           "gpt-image-2",
		},
	}, RuntimeToolLLMOptions{
		ImageClient:  fakeRegisterImageClient{},
		ToolTriggers: map[string]bool{BuiltinImageGenerate: true},
	})
	if _, ok := reg.Get(BuiltinImageGenerate); !ok {
		t.Fatalf("image_generate not registered")
	}
	if _, ok := reg.Get(BuiltinImageEdit); ok {
		t.Fatalf("image_edit registered without explicit or enabled config")
	}
}

func TestImageToolRetentionSticky(t *testing.T) {
	var r ImageToolRetention
	if got := r.Resolve(ImageToolRetentionSticky, true); !got {
		t.Fatalf("first image task should retain tools")
	}
	if got := r.Resolve(ImageToolRetentionSticky, false); !got {
		t.Fatalf("sticky retention should keep tools enabled")
	}
}

func TestImageToolRetentionCountdownRefreshes(t *testing.T) {
	var r ImageToolRetention
	if got := r.Resolve(ImageToolRetentionCountdown, true); !got {
		t.Fatalf("first image task should retain tools")
	}
	for i := 0; i < imageToolRetentionTurns; i++ {
		if got := r.Resolve(ImageToolRetentionCountdown, false); !got {
			t.Fatalf("turn %d should still retain tools", i+1)
		}
	}
	if got := r.Resolve(ImageToolRetentionCountdown, false); got {
		t.Fatalf("retention should expire after %d turns", imageToolRetentionTurns)
	}

	if got := r.Resolve(ImageToolRetentionCountdown, true); !got {
		t.Fatalf("image task should refresh retention")
	}
	if r.TurnsLeft != imageToolRetentionTurns {
		t.Fatalf("turns left = %d, want %d", r.TurnsLeft, imageToolRetentionTurns)
	}
}

func TestImageToolRetentionStoreDoesNotCreateItemsForOrdinaryScopes(t *testing.T) {
	store := NewImageToolRetentionStore()
	if got := store.Resolve("tg:ordinary", ImageToolRetentionCountdown, false); got {
		t.Fatalf("ordinary message should not retain image tools")
	}
	if len(store.items) != 0 {
		t.Fatalf("retention items = %d, want 0", len(store.items))
	}

	if got := store.Resolve("tg:ordinary", ImageToolRetentionCountdown, true); !got {
		t.Fatalf("image task should retain image tools")
	}
	for i := 0; i < imageToolRetentionTurns; i++ {
		_ = store.Resolve("tg:ordinary", ImageToolRetentionCountdown, false)
	}
	if len(store.items) != 0 {
		t.Fatalf("expired retention item should be deleted")
	}
}

func TestRegisterImageToolsRequiresIntentOrRetention(t *testing.T) {
	cfg := ImageToolsRegisterConfig{
		GenerateEnabled: true,
		EditEnabled:     true,
		FileCacheDir:    t.TempDir(),
		Configured:      true,
		Provider:        "openai",
		Model:           "gpt-image-2",
	}
	client := fakeRegisterImageClient{}

	reg := tools.NewRegistry()
	RegisterImageTools(reg, cfg, client, false)
	if _, ok := reg.Get("image_generate"); ok {
		t.Fatalf("image_generate registered without intent")
	}

	disabledCfg := cfg
	disabledCfg.Configured = false
	RegisterImageTools(reg, disabledCfg, client, true)
	if _, ok := reg.Get("image_generate"); ok {
		t.Fatalf("image_generate registered without usable image config")
	}

	RegisterImageTools(reg, cfg, nil, true)
	if _, ok := reg.Get("image_generate"); ok {
		t.Fatalf("image_generate registered without image client")
	}

	RegisterImageTools(reg, cfg, client, true)
	if _, ok := reg.Get("image_generate"); !ok {
		t.Fatalf("image_generate not registered under retention")
	}
	if _, ok := reg.Get("image_edit"); !ok {
		t.Fatalf("image_edit not registered under retention")
	}
}

func TestRegisterRuntimeToolsImageModelInheritsDefaultModel(t *testing.T) {
	cacheDir := t.TempDir()
	client := &recordingRegisterImageClient{}
	reg := tools.NewRegistry()
	RegisterRuntimeTools(reg, RuntimeToolsRegisterConfig{
		Image: ImageToolsRegisterConfig{
			GenerateEnabled: true,
			FileCacheDir:    cacheDir,
			Configured:      true,
			Provider:        "openai",
		},
	}, RuntimeToolLLMOptions{
		DefaultModel:  "gpt-5.5",
		ImageClient:   client,
		ImageRetained: true,
	})
	tool, ok := reg.Get("image_generate")
	if !ok {
		t.Fatalf("image_generate not registered")
	}
	if _, err := tool.Execute(context.Background(), map[string]any{"prompt": "生成图片"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if client.generateReq.Model != "gpt-5.5" {
		t.Fatalf("image model = %q, want gpt-5.5", client.generateReq.Model)
	}
}

func TestLoadImageToolsRegisterConfigFromReader(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
file_state_dir: /state
llm:
  provider: openai
  api_key: chat-key
  model: gpt-5.5
  image:
    options:
      openai:
        quality: high
  profiles:
    painter:
      provider: openai
      api_key: image-key
      model: gpt-image-2
  routes:
    image: painter
tools:
  image_generate:
    enabled: true
  image_edit:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}

	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if !cfg.GenerateEnabled || !cfg.EditEnabled {
		t.Fatalf("image tools not enabled: %#v", cfg)
	}
	if cfg.FileCacheDir != "/cache" || cfg.FileStateDir != "/state" {
		t.Fatalf("paths = %q/%q", cfg.FileCacheDir, cfg.FileStateDir)
	}
	if cfg.Provider != "openai" {
		t.Fatalf("provider = %q, want openai", cfg.Provider)
	}
	if cfg.Model != "gpt-image-2" {
		t.Fatalf("model = %q, want gpt-image-2", cfg.Model)
	}
	if !cfg.Configured {
		t.Fatalf("Configured = false, want true")
	}
	if got := cfg.Options.OpenAI["quality"]; got != "high" {
		t.Fatalf("openai quality = %#v, want high", got)
	}
}

func TestLoadImageToolsRegisterConfigInheritsLLMModel(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
llm:
  provider: openai
  api_key: openai-key
  model: gpt-5.5
tools:
  image_generate:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if cfg.Model != "gpt-5.5" {
		t.Fatalf("model = %q, want gpt-5.5", cfg.Model)
	}
	if !cfg.Configured {
		t.Fatalf("Configured = false, want true")
	}
}

func TestLoadImageToolsRegisterConfigAllowsRuntimeModelFallback(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
llm:
  provider: openai
  api_key: openai-key
tools:
  image_generate:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if !cfg.Configured {
		t.Fatalf("Configured = false, want true")
	}
	if cfg.Model != "" {
		t.Fatalf("model = %q, want empty before runtime fallback", cfg.Model)
	}
}

func TestApplyImageToolLLMConfigUsesEffectiveOverrides(t *testing.T) {
	cfg := ApplyImageToolLLMConfig(ImageToolsRegisterConfig{
		GenerateEnabled: true,
		FileCacheDir:    t.TempDir(),
	}, ImageToolLLMConfig{
		Provider: "openai",
		APIKey:   "image-key",
		Model:    "gpt-image-2",
	})
	if !cfg.Configured {
		t.Fatalf("Configured = false, want true")
	}
	if cfg.Provider != "openai" || cfg.Model != "gpt-image-2" {
		t.Fatalf("image config = %#v", cfg)
	}
}

func TestLoadImageToolsRegisterConfigDoesNotInheritCodexAuth(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
llm:
  provider: openai_codex
  api_key: ignored-for-images
  model: gpt-5.5
tools:
  image_generate:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if cfg.Provider != "openai" {
		t.Fatalf("provider = %q, want openai", cfg.Provider)
	}
	if cfg.Configured {
		t.Fatalf("Configured = true, want false")
	}
}

func TestLoadImageToolsRegisterConfigDoesNotInheritXAIOAuth(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
llm:
  provider: xai_oauth
  api_key: ignored-for-images
  model: grok-4.5
tools:
  image_generate:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if cfg.Provider != "xai_oauth" {
		t.Fatalf("provider = %q, want xai_oauth", cfg.Provider)
	}
	if cfg.Configured {
		t.Fatalf("Configured = true, want false")
	}
}

func TestLoadImageToolsRegisterConfigAllowsImageRouteWithXAIOAuth(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
llm:
  provider: xai_oauth
  model: grok-4.5
  profiles:
    painter:
      provider: openai
      api_key: image-key
      model: gpt-image-2
  routes:
    image:
      profile: painter
tools:
  image_generate:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if cfg.Provider != "openai" || cfg.Model != "gpt-image-2" || !cfg.Configured {
		t.Fatalf("image config = %#v", cfg)
	}
}

func TestLoadImageToolsRegisterConfigRejectsImageRouteToCodexProfile(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
llm:
  provider: openai
  api_key: openai-key
  model: gpt-5.5
  profiles:
    codex:
      provider: openai_codex
      api_key: codex-key
      model: gpt-5.5
  routes:
    image: codex
tools:
  image_generate:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if cfg.Configured {
		t.Fatalf("Configured = true, want false: a Codex sign-in does not grant image access")
	}
}

func TestLoadImageToolsRegisterConfigRejectsImageProfileWithoutKey(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
file_cache_dir: /cache
llm:
  provider: openai
  api_key: openai-key
  model: gpt-5.5
  profiles:
    painter:
      provider: gemini
      model: gemini-image
  routes:
    image: painter
tools:
  image_generate:
    enabled: true
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadImageToolsRegisterConfigFromReader(v)
	if cfg.Provider != "gemini" {
		t.Fatalf("provider = %q, want gemini", cfg.Provider)
	}
	if cfg.Configured {
		t.Fatalf("Configured = true, want false")
	}
}

func TestLoadCanvasImageConfigResolvesRouteClientAndRoots(t *testing.T) {
	stateDir := t.TempDir()
	cacheDir := t.TempDir()
	workspaceDir := t.TempDir()

	// Nil reader falls back cleanly to unconfigured status with fallback roots.
	unconf := LoadCanvasImageConfig(nil, stateDir, cacheDir, "", nil)
	if unconf.Status.Configured || unconf.NewClient != nil {
		t.Fatalf("expected unconfigured CanvasConfig for nil reader, got: %+v", unconf.Status)
	}
	if unconf.Roots.FileStateDir != stateDir || unconf.Roots.FileCacheDir != cacheDir {
		t.Fatalf("unexpected fallback roots: %+v", unconf.Roots)
	}

	// Configured image route supplies client factory and pathroots.
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
workspace_dir: ` + workspaceDir + `
llm:
  provider: openai
  api_key: default-key
  model: gpt-5.4
  profiles:
    painter:
      provider: gemini
      api_key: gemini-key
      model: imagen-4
  routes:
    image: painter
`)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	cfg := LoadCanvasImageConfig(v, stateDir, cacheDir, "", nil)
	if !cfg.Status.Configured || cfg.Status.Profile != "painter" || cfg.Status.Provider != "gemini" || cfg.Status.Model != "imagen-4" {
		t.Fatalf("unexpected Status: %+v", cfg.Status)
	}
	if cfg.Roots.WorkspaceDir != workspaceDir || cfg.Roots.FileCacheDir != cacheDir || cfg.Roots.FileStateDir != stateDir {
		t.Fatalf("unexpected Roots: %+v", cfg.Roots)
	}
	if cfg.NewClient == nil {
		t.Fatal("expected non-nil NewClient for configured image route")
	}
	client, err := cfg.NewClient()
	if err != nil || client == nil {
		t.Fatalf("NewClient() = (%v, %v), want non-nil client", client, err)
	}
}

func TestLoadImageConfigRejectsBrokenProfileOrRouteWithoutDefaultFallback(t *testing.T) {
	plugins.BuiltinsForTest(t)
	ctx := context.Background()

	t.Run("deleted plugin profile does not fall back to default or image route", func(t *testing.T) {
		stateDir := t.TempDir()
		cacheDir := t.TempDir()
		store := plugins.NewStore(stateDir)
		if err := store.SetConfig(ctx, "image-studio", plugins.ConfigUpdate{
			Values: map[string]any{
				"generate_enabled": true,
				"edit_enabled":     true,
				"profile":          "deleted_studio_profile",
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
  api_key: valid-default-openai-key
  model: gpt-5.4
  profiles:
    painter:
      provider: gemini
      api_key: valid-gemini-key
      model: imagen-4
  routes:
    image: painter
`)); err != nil {
			t.Fatalf("ReadConfig() error = %v", err)
		}

		regCfg := LoadImageToolsRegisterConfigFromReader(v)
		if regCfg.Configured {
			t.Fatalf("LoadImageToolsRegisterConfigFromReader() Configured = true, want false when explicit plugin profile is missing: %+v", regCfg)
		}
		if regCfg.Profile != "deleted_studio_profile" || regCfg.Provider != "" || regCfg.Model != "" {
			t.Fatalf("unexpected fallback fields in RegisterConfig: %+v", regCfg)
		}

		canvasCfg := LoadCanvasImageConfig(v, stateDir, cacheDir, "", nil)
		if canvasCfg.Status.Configured || canvasCfg.NewClient != nil {
			t.Fatalf("LoadCanvasImageConfig() fell back to default provider: status=%+v hasClient=%v", canvasCfg.Status, canvasCfg.NewClient != nil)
		}
		if canvasCfg.Status.Profile != "deleted_studio_profile" {
			t.Fatalf("Status.Profile = %q, want deleted_studio_profile", canvasCfg.Status.Profile)
		}
		if !strings.Contains(canvasCfg.Status.Error, "deleted_studio_profile") {
			t.Fatalf("Status.Error = %q, want clear message naming deleted_studio_profile", canvasCfg.Status.Error)
		}
	})

	t.Run("deleted llm.routes.image profile does not fall back to default", func(t *testing.T) {
		stateDir := t.TempDir()
		cacheDir := t.TempDir()

		v := viper.New()
		v.SetConfigType("yaml")
		if err := v.ReadConfig(strings.NewReader(`
file_state_dir: ` + stateDir + `
file_cache_dir: ` + cacheDir + `
llm:
  provider: openai
  api_key: valid-default-openai-key
  model: gpt-5.4
  routes:
    image: deleted_route_profile
`)); err != nil {
			t.Fatalf("ReadConfig() error = %v", err)
		}

		regCfg := LoadImageToolsRegisterConfigFromReader(v)
		if regCfg.Configured {
			t.Fatalf("LoadImageToolsRegisterConfigFromReader() Configured = true, want false when llm.routes.image profile is missing: %+v", regCfg)
		}
		if regCfg.Profile != "deleted_route_profile" {
			t.Fatalf("Profile = %q, want deleted_route_profile", regCfg.Profile)
		}

		canvasCfg := LoadCanvasImageConfig(v, stateDir, cacheDir, "", nil)
		if canvasCfg.Status.Configured || canvasCfg.NewClient != nil {
			t.Fatalf("LoadCanvasImageConfig() fell back to default provider: status=%+v", canvasCfg.Status)
		}
		if !strings.Contains(canvasCfg.Status.Error, "deleted_route_profile") {
			t.Fatalf("Status.Error = %q, want clear message naming deleted_route_profile", canvasCfg.Status.Error)
		}
	})

	t.Run("invalid llm.routes.image candidates policy does not fall back to default", func(t *testing.T) {
		stateDir := t.TempDir()
		cacheDir := t.TempDir()

		v := viper.New()
		v.SetConfigType("yaml")
		if err := v.ReadConfig(strings.NewReader(`
file_state_dir: ` + stateDir + `
file_cache_dir: ` + cacheDir + `
llm:
  provider: openai
  api_key: valid-default-openai-key
  model: gpt-5.4
  profiles:
    painter:
      provider: gemini
      api_key: valid-gemini-key
      model: imagen-4
  routes:
    image:
      candidates:
        - painter
`)); err != nil {
			t.Fatalf("ReadConfig() error = %v", err)
		}

		if regCfg := LoadImageToolsRegisterConfigFromReader(v); regCfg.Configured {
			t.Fatalf("expected Configured=false on invalid llm.routes.image policy, got: %+v", regCfg)
		}
		canvasCfg := LoadCanvasImageConfig(v, stateDir, cacheDir, "", nil)
		if canvasCfg.Status.Configured || canvasCfg.NewClient != nil || !strings.Contains(canvasCfg.Status.Error, "llm.routes.image") {
			t.Fatalf("expected unconfigured CanvasConfig with route policy error, got: %+v", canvasCfg.Status)
		}
	})
}
