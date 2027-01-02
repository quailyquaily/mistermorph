package toolsutil

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/quailyquaily/mistermorph/internal/imagesession"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/pluginimage"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
)

const imageToolRetentionTurns = 16

type ImageToolsRegisterConfig struct {
	GenerateEnabled bool
	EditEnabled     bool
	FileCacheDir    string
	FileStateDir    string
	Configured      bool
	Profile         string
	Provider        string
	Model           string
	Options         llm.ImageProviderOptions
	SessionStore    *imagesession.Store
	SessionScope    imagesession.Scope
}

// ImageToolLLMConfig is the image model's settings: the profile llm.routes.image points at, or
// the caller's current model when no image route is set (see llmutil.ImageRouteValues).
type ImageToolLLMConfig struct {
	Provider            string
	APIKey              string
	Model               string
	CloudflareAccountID string
	CloudflareAPIToken  string
}

func LoadImageToolsRegisterConfigFromReader(r runtimeRegisterConfigReader) ImageToolsRegisterConfig {
	if r == nil {
		return ImageToolsRegisterConfig{}
	}
	fileStateDir := strings.TrimSpace(r.GetString("file_state_dir"))
	resolvedStateDir := ""
	if fileStateDir != "" {
		resolvedStateDir = pathutil.ExpandHomePath(fileStateDir)
	}
	studio := pluginimage.ResolveStudioSettings(resolvedStateDir)
	cfg := ImageToolsRegisterConfig{
		GenerateEnabled: studio.PluginEnabled && studio.GenerateEnabled,
		EditEnabled:     studio.PluginEnabled && studio.EditEnabled,
		FileCacheDir:    strings.TrimSpace(r.GetString("file_cache_dir")),
		FileStateDir:    fileStateDir,
		Profile:         studio.Profile,
		Options: llm.ImageProviderOptions{
			OpenAI:     loadImageOptionsMap(r, "llm.image.options.openai"),
			Gemini:     loadImageOptionsMap(r, "llm.image.options.gemini"),
			Cloudflare: loadImageOptionsMap(r, "llm.image.options.cloudflare"),
		},
	}
	resolved := resolveImageRouteFromReader(r, studio.Profile)
	cfg.Profile = resolved.profile
	return ApplyImageToolLLMConfig(cfg, resolved.llmCfg)
}

type resolvedImageRoute struct {
	profile   string
	values    llmutil.RuntimeValues
	llmCfg    ImageToolLLMConfig
	routeErr  string
	hasValues bool
}

// resolveImageRouteFromReader resolves the image LLM configuration for image-studio's explicit
// `profile` setting or `llm.routes.image`. When an explicit profile or image route fails to
// resolve, it stops with routeErr and an unconfigured ImageToolLLMConfig instead of silently
// falling back to the default `llm.*` provider/credentials.
func resolveImageRouteFromReader(r runtimeRegisterConfigReader, studioProfile string) resolvedImageRoute {
	studioProfile = strings.TrimSpace(studioProfile)
	if r == nil {
		return resolvedImageRoute{profile: studioProfile}
	}
	if reader, ok := r.(llmutil.ConfigReader); ok {
		values, err := llmutil.RuntimeValuesFromReader(reader)
		if err != nil {
			routeProfile := firstNonEmptyTrimmed(r.GetString("llm.routes.image"), r.GetString("llm.routes.image.profile"))
			effectiveProfile := firstNonEmptyTrimmed(studioProfile, routeProfile)
			return resolvedImageRoute{
				profile:  effectiveProfile,
				routeErr: formatImageRouteResolutionError(studioProfile, routeProfile, err),
			}
		}
		routeProfile := strings.TrimSpace(values.Routes.Image.Profile)
		effectiveProfile := firstNonEmptyTrimmed(studioProfile, routeProfile)
		imageValues, err := llmutil.ImageRouteValuesWithProfile(values, values, studioProfile)
		if err != nil {
			return resolvedImageRoute{
				profile:  effectiveProfile,
				routeErr: formatImageRouteResolutionError(studioProfile, routeProfile, err),
			}
		}
		return resolvedImageRoute{
			profile:   effectiveProfile,
			values:    imageValues,
			llmCfg:    ImageToolLLMConfigFromValues(imageValues),
			hasValues: true,
		}
	}

	routeProfile := firstNonEmptyTrimmed(r.GetString("llm.routes.image"), r.GetString("llm.routes.image.profile"))
	effectiveProfile := firstNonEmptyTrimmed(studioProfile, routeProfile)
	if effectiveProfile != "" {
		err := fmt.Errorf("missing profile %q", effectiveProfile)
		return resolvedImageRoute{
			profile:  effectiveProfile,
			routeErr: formatImageRouteResolutionError(studioProfile, routeProfile, err),
		}
	}
	llmCfg := ImageToolLLMConfig{
		Provider:            r.GetString("llm.provider"),
		APIKey:              r.GetString("llm.api_key"),
		Model:               r.GetString("llm.model"),
		CloudflareAccountID: r.GetString("llm.cloudflare.account_id"),
		CloudflareAPIToken:  r.GetString("llm.cloudflare.api_token"),
	}
	return resolvedImageRoute{
		values: llmutil.RuntimeValues{
			Provider:            llmCfg.Provider,
			APIKey:              llmCfg.APIKey,
			Model:               llmCfg.Model,
			CloudflareAccountID: llmCfg.CloudflareAccountID,
			CloudflareAPIToken:  llmCfg.CloudflareAPIToken,
		},
		llmCfg:    llmCfg,
		hasValues: true,
	}
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func formatImageRouteResolutionError(studioProfile, routeProfile string, err error) string {
	if trimmed := strings.TrimSpace(studioProfile); trimmed != "" {
		return fmt.Sprintf("Image Studio profile %q could not be resolved (%v) — update Profile in Image Studio settings or Settings › Models.", trimmed, err)
	}
	if trimmed := strings.TrimSpace(routeProfile); trimmed != "" {
		return fmt.Sprintf("Image route profile %q could not be resolved (%v) — update the Image route in Settings › Models.", trimmed, err)
	}
	return fmt.Sprintf("Image route configuration is invalid (%v) — check the Image route in Settings › Models.", err)
}

// LoadCanvasImageConfig builds the live `pluginimage.CanvasConfig` for standalone and chat-docked
// `image-studio` Canvas actions (`status`, `history`, `preview`, `generate`, `edit`, `clear_history`).
func LoadCanvasImageConfig(
	r runtimeRegisterConfigReader,
	fallbackStateDir string,
	fallbackCacheDir string,
	usageDBPath string,
	logger *slog.Logger,
) pluginimage.CanvasConfig {
	stateDir := strings.TrimSpace(fallbackStateDir)
	cacheDir := strings.TrimSpace(fallbackCacheDir)
	workspaceDir := ""
	if r != nil {
		if v := strings.TrimSpace(r.GetString("file_state_dir")); v != "" {
			stateDir = v
		}
		if v := strings.TrimSpace(r.GetString("file_cache_dir")); v != "" {
			cacheDir = v
		}
		workspaceDir = strings.TrimSpace(r.GetString("workspace_dir"))
	}
	if stateDir != "" {
		stateDir = pathutil.ExpandHomePath(stateDir)
	}
	if cacheDir != "" {
		cacheDir = pathutil.ExpandHomePath(cacheDir)
	}
	if workspaceDir != "" {
		workspaceDir = pathutil.ExpandHomePath(workspaceDir)
	}

	studio := pluginimage.ResolveStudioSettings(stateDir)
	roots := pathroots.New(workspaceDir, cacheDir, stateDir)
	var sessionStore *imagesession.Store
	if stateDir != "" {
		sessionStore = imagesession.NewStore(stateDir)
	}
	out := pluginimage.CanvasConfig{
		GenerateEnabled: studio.PluginEnabled && studio.GenerateEnabled,
		EditEnabled:     studio.PluginEnabled && studio.EditEnabled,
		Roots:           roots,
		Session:         sessionStore,
	}
	if r == nil {
		return out
	}

	resolved := resolveImageRouteFromReader(r, studio.Profile)
	regCfg := ImageToolsRegisterConfig{
		GenerateEnabled: out.GenerateEnabled,
		EditEnabled:     out.EditEnabled,
		FileCacheDir:    cacheDir,
		FileStateDir:    stateDir,
		Profile:         resolved.profile,
		Options: llm.ImageProviderOptions{
			OpenAI:     loadImageOptionsMap(r, "llm.image.options.openai"),
			Gemini:     loadImageOptionsMap(r, "llm.image.options.gemini"),
			Cloudflare: loadImageOptionsMap(r, "llm.image.options.cloudflare"),
		},
	}
	regCfg = ApplyImageToolLLMConfig(regCfg, resolved.llmCfg)
	configured := resolved.routeErr == "" && resolved.hasValues && regCfg.Configured && strings.TrimSpace(regCfg.Model) != ""
	out.Status = pluginimage.RouteStatus{
		Configured: configured,
		Profile:    strings.TrimSpace(regCfg.Profile),
		Provider:   strings.TrimSpace(regCfg.Provider),
		Model:      strings.TrimSpace(regCfg.Model),
		Error:      strings.TrimSpace(resolved.routeErr),
	}
	out.Options = cloneImageOptions(regCfg.Options)
	if configured {
		capturedValues := resolved.values
		capturedUsageDB := strings.TrimSpace(usageDBPath)
		out.NewClient = func() (llm.ImageClient, error) {
			client, err := llmutil.ImageClientFromValues(capturedValues)
			if err != nil {
				return nil, err
			}
			meta := llmutil.ResolveImageClientMetadata(capturedValues)
			return llmstats.WrapImageClient(client, llmstats.ClientOptions{
				Provider:     meta.Provider,
				APIBase:      meta.Endpoint,
				DefaultModel: meta.Model,
				UsageDBPath:  capturedUsageDB,
				Logger:       logger,
			}), nil
		}
	}
	return out
}

// ImageToolLLMConfigFromValues reads the image model's settings from resolved runtime values.
func ImageToolLLMConfigFromValues(values llmutil.RuntimeValues) ImageToolLLMConfig {
	return ImageToolLLMConfig{
		Provider:            values.Provider,
		APIKey:              values.APIKey,
		Model:               values.Model,
		CloudflareAccountID: values.CloudflareAccountID,
		CloudflareAPIToken:  values.CloudflareAPIToken,
	}
}

type ImageToolRetentionMode string

const (
	ImageToolRetentionNone      ImageToolRetentionMode = ""
	ImageToolRetentionSticky    ImageToolRetentionMode = "sticky"
	ImageToolRetentionCountdown ImageToolRetentionMode = "countdown"
)

type ImageToolRetention struct {
	Enabled     bool
	TurnsLeft   int
	TriggeredAt time.Time
}

type ImageToolRetentionStore struct {
	mu    sync.Mutex
	items map[string]*ImageToolRetention
}

func NewImageToolRetentionStore() *ImageToolRetentionStore {
	return &ImageToolRetentionStore{items: map[string]*ImageToolRetention{}}
}

func (s *ImageToolRetentionStore) Resolve(scope string, mode ImageToolRetentionMode, triggered bool) bool {
	scope = strings.TrimSpace(scope)
	if s == nil || scope == "" || mode == ImageToolRetentionNone {
		return triggered
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = map[string]*ImageToolRetention{}
	}
	item := s.items[scope]
	if item == nil {
		if !triggered {
			return false
		}
		item = &ImageToolRetention{}
		s.items[scope] = item
	}
	retained := item.Resolve(mode, triggered)
	if mode == ImageToolRetentionCountdown && !item.Enabled {
		delete(s.items, scope)
	}
	return retained
}

func (r *ImageToolRetention) Resolve(mode ImageToolRetentionMode, triggered bool) bool {
	if r == nil {
		return triggered
	}
	switch mode {
	case ImageToolRetentionSticky:
		if triggered {
			r.Enabled = true
			r.TriggeredAt = time.Now().UTC()
		}
		return r.Enabled || triggered
	case ImageToolRetentionCountdown:
		if triggered {
			r.Enabled = true
			r.TurnsLeft = imageToolRetentionTurns
			r.TriggeredAt = time.Now().UTC()
			return true
		}
		if r.Enabled && r.TurnsLeft > 0 {
			r.TurnsLeft--
			if r.TurnsLeft <= 0 {
				r.Enabled = false
			}
			return true
		}
		return false
	default:
		return triggered
	}
}

func RegisterImageTools(reg *tools.Registry, cfg ImageToolsRegisterConfig, client llm.ImageClient, triggered bool) {
	if reg == nil || !triggered || (!cfg.GenerateEnabled && !cfg.EditEnabled) || !cfg.Configured ||
		strings.TrimSpace(cfg.Model) == "" || client == nil || strings.TrimSpace(cfg.FileCacheDir) == "" {
		return
	}
	stateDir := strings.TrimSpace(cfg.FileStateDir)
	if stateDir != "" {
		stateDir = pathutil.ExpandHomePath(stateDir)
	}
	pluginimage.RegisterTools(reg, pluginimage.ToolConfig{
		GenerateEnabled: cfg.GenerateEnabled,
		EditEnabled:     cfg.EditEnabled,
		Client:          client,
		Profile:         strings.TrimSpace(cfg.Profile),
		Provider:        strings.TrimSpace(cfg.Provider),
		Model:           strings.TrimSpace(cfg.Model),
		Options:         cloneImageOptions(cfg.Options),
		Roots:           pathroots.New("", strings.TrimSpace(cfg.FileCacheDir), stateDir),
		Session:         cfg.SessionStore,
		Scope:           cfg.SessionScope,
	})
}

func ImageToolIntentMatches(task string, active bool) bool {
	text := normalizeIntentText(task)
	if text == "" {
		return false
	}
	active = active || containsCurrentImageAttachment(text)
	for _, phrase := range imageGenerationPhrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	for _, phrase := range imageEditPhrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	if active {
		for _, phrase := range imageFollowupEditPhrases {
			if strings.Contains(text, phrase) {
				return true
			}
		}
	}
	return false
}

func containsCurrentImageAttachment(text string) bool {
	return strings.Contains(text, "local image files available to image_edit") ||
		strings.Contains(text, "attached image")
}

var imageGenerationPhrases = []string{
	"画图",
	"作图",
	"做图",
	"画个图",
	"画张图",
	"生成图片",
	"生成一张图",
	"画一张",
	"图片生成",
	"生成海报",
	"生成插画",
	"画像生成",
	"画像を生成",
	"画像作成",
	"絵を描",
	"描いて",
	"作画",
	"イラストを作",
	"generate image",
	"generate an image",
	"generate a picture",
	"generate a photo",
	"create image",
	"create an image",
	"create a picture",
	"create a photo",
	"make an image",
	"make a picture",
	"make a photo",
	"draw me",
	"draw a",
	"draw an",
	"draw the",
	"draw image",
	"draw picture",
	"draw illustration",
	"create a poster",
	"create an illustration",
}

var imageEditPhrases = []string{
	"修图",
	"改图",
	"编辑图片",
	"修改图片",
	"重绘",
	"换背景",
	"去背景",
	"调亮",
	"调暗",
	"画像編集",
	"編集して",
	"修正して",
	"描き直",
	"背景を変え",
	"明るくして",
	"暗くして",
	"edit image",
	"modify image",
	"change the image",
	"redraw",
	"change background",
	"remove background",
	"make it brighter",
	"make it darker",
}

var imageFollowupEditPhrases = []string{
	"再亮一点",
	"亮一点",
	"暗一点",
	"换背景",
	"去背景",
	"明るくして",
	"暗くして",
	"背景を変え",
	"brighter",
	"darker",
	"change background",
	"remove background",
}

func normalizeIntentText(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func cloneImageOptions(in llm.ImageProviderOptions) llm.ImageProviderOptions {
	return llm.ImageProviderOptions{
		OpenAI:     cloneImageAnyMap(in.OpenAI),
		Gemini:     cloneImageAnyMap(in.Gemini),
		Cloudflare: cloneImageAnyMap(in.Cloudflare),
	}
}

func loadImageOptionsMap(r runtimeRegisterConfigReader, key string) map[string]any {
	reader, ok := any(r).(interface {
		GetStringMap(string) map[string]any
	})
	if !ok {
		return nil
	}
	return cloneImageAnyMap(reader.GetStringMap(key))
}

func cloneImageAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ResolveImageToolLLMConfig reports the image provider and model, and whether they can be used:
// OpenAI and Gemini need an API key, Cloudflare an account ID and a token. OAuth sign-ins (Codex,
// xAI) do not grant image access, so those providers are never configured for images.
func ResolveImageToolLLMConfig(cfg ImageToolLLMConfig) (provider string, model string, configured bool) {
	source := strings.ToLower(strings.TrimSpace(cfg.Provider))
	provider = normalizeImageToolProvider(source)
	model = strings.TrimSpace(cfg.Model)
	switch source {
	case "openai", "openai_resp", "gemini":
		return provider, model, strings.TrimSpace(cfg.APIKey) != ""
	case "cloudflare":
		return provider, model, cloudflareImageConfigAvailable(cfg)
	default:
		return provider, model, false
	}
}

func ApplyImageToolLLMConfig(cfg ImageToolsRegisterConfig, llmCfg ImageToolLLMConfig) ImageToolsRegisterConfig {
	provider, model, configured := ResolveImageToolLLMConfig(llmCfg)
	cfg.Provider = provider
	cfg.Model = model
	cfg.Configured = configured
	return cfg
}

func normalizeImageToolProvider(provider string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	switch provider {
	case "openai_codex", "openai_resp":
		return "openai"
	default:
		return provider
	}
}

func cloudflareImageConfigAvailable(cfg ImageToolLLMConfig) bool {
	if strings.TrimSpace(cfg.CloudflareAccountID) == "" {
		return false
	}
	return strings.TrimSpace(cfg.CloudflareAPIToken) != "" || strings.TrimSpace(cfg.APIKey) != ""
}
