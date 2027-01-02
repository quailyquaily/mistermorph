package llmutil

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/codexauth"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/pricingutil"
	"github.com/quailyquaily/mistermorph/internal/xaiauth"
	"github.com/quailyquaily/mistermorph/llm"
	codexProvider "github.com/quailyquaily/mistermorph/providers/codex"
	uniaiProvider "github.com/quailyquaily/mistermorph/providers/uniai"
	uniaiapi "github.com/quailyquaily/uniai"
	uniaSubscription "github.com/quailyquaily/uniai/subscription"
	"github.com/spf13/viper"
)

type ConfigReader interface {
	GetString(string) string
	UnmarshalKey(string, any, ...viper.DecoderConfigOption) error
}

type RuntimeValues struct {
	UserAgent         string   `config:"user_agent"`
	Description       string   `config:"llm.description"`
	Abilities         []string `config:"llm.abilities"`
	InferenceProvider string   `config:"llm.inference_provider"`
	Provider          string   `config:"llm.provider"`
	Endpoint          string   `config:"llm.endpoint"`
	APIKey            string   `config:"llm.api_key"`
	Model             string   `config:"llm.model"`
	// SupportsImageParts overrides model-name detection of image input; nil leaves it to the name.
	SupportsImageParts *bool  `config:"llm.supports_image_parts"`
	ContextWindowRaw   string `config:"llm.context_window_tokens"`
	Headers            map[string]string
	CacheTTL           string `config:"llm.cache_ttl"`
	CacheKeyPrefix     string `config:"llm.cache_key_prefix"`
	AzureDeployment    string `config:"llm.azure.deployment"`
	RequestTimeoutRaw  string `config:"llm.request_timeout"`
	ToolsEmulationMode string `config:"llm.tools_emulation_mode"`
	TemperatureRaw     string `config:"llm.temperature"`
	ReasoningEffortRaw string `config:"llm.reasoning_effort"`
	ReasoningBudgetRaw string `config:"llm.reasoning_budget_tokens"`
	PricingFile        string `config:"llm.pricing_file"`
	ConfigPath         string `config:"config"`
	FileStateDir       string `config:"file_state_dir"`
	Profiles           map[string]ProfileConfig
	Routes             RoutesConfig
	// The image model is chosen by llm.routes.image; only these image settings are shared.
	ImageTimeoutRaw string
	ImageOptions    llm.ImageProviderOptions
	// The transcription model is chosen by llm.routes.transcription.
	TranscriptionTimeoutRaw string
	// The text-to-speech model is chosen by llm.routes.speech; the voice, the way to speak and
	// the timeout are shared.
	SpeechTimeoutRaw   string
	SpeechVoice        string
	SpeechInstructions string

	BedrockAWSKey          string `config:"llm.bedrock.aws_key"`
	BedrockAWSSecret       string `config:"llm.bedrock.aws_secret"`
	BedrockAWSSessionToken string `config:"llm.bedrock.aws_session_token"`
	BedrockAWSProfile      string `config:"llm.bedrock.aws_profile"`
	BedrockAWSRegion       string `config:"llm.bedrock.region"`
	BedrockModelARN        string `config:"llm.bedrock.model_arn"`
	CloudflareAccountID    string `config:"llm.cloudflare.account_id"`
	CloudflareAPIToken     string `config:"llm.cloudflare.api_token"`
}

type ImageClientMetadata struct {
	Provider string
	Endpoint string
	Model    string
}

func RuntimeValuesFromReader(r ConfigReader) (RuntimeValues, error) {
	if r == nil {
		return RuntimeValues{}, fmt.Errorf("config reader is nil")
	}
	headers, err := loadStringMapKeyFromReader(r, "llm.headers")
	if err != nil {
		return RuntimeValues{}, err
	}
	profiles, err := loadLLMProfilesFromReader(r)
	if err != nil {
		return RuntimeValues{}, err
	}
	routes, err := loadLLMRoutesFromReader(r)
	if err != nil {
		return RuntimeValues{}, err
	}
	var abilities []string
	if err := r.UnmarshalKey("llm.abilities", &abilities); err != nil {
		return RuntimeValues{}, fmt.Errorf("decode llm.abilities: %w", err)
	}
	openAIImageOptions, err := loadAnyMapKeyFromReader(r, "llm.image.options.openai")
	if err != nil {
		return RuntimeValues{}, err
	}
	geminiImageOptions, err := loadAnyMapKeyFromReader(r, "llm.image.options.gemini")
	if err != nil {
		return RuntimeValues{}, err
	}
	cloudflareImageOptions, err := loadAnyMapKeyFromReader(r, "llm.image.options.cloudflare")
	if err != nil {
		return RuntimeValues{}, err
	}
	supportsImageParts, err := OptionalBoolFromValue(r.GetString("llm.supports_image_parts"), "llm.supports_image_parts")
	if err != nil {
		return RuntimeValues{}, err
	}
	return RuntimeValues{
		UserAgent:               strings.TrimSpace(r.GetString("user_agent")),
		Description:             strings.TrimSpace(r.GetString("llm.description")),
		Abilities:               abilities,
		InferenceProvider:       strings.TrimSpace(r.GetString("llm.inference_provider")),
		Provider:                strings.TrimSpace(r.GetString("llm.provider")),
		Endpoint:                strings.TrimSpace(r.GetString("llm.endpoint")),
		APIKey:                  strings.TrimSpace(r.GetString("llm.api_key")),
		Model:                   strings.TrimSpace(r.GetString("llm.model")),
		SupportsImageParts:      supportsImageParts,
		ContextWindowRaw:        strings.TrimSpace(r.GetString("llm.context_window_tokens")),
		Headers:                 headers,
		CacheTTL:                strings.TrimSpace(r.GetString("llm.cache_ttl")),
		CacheKeyPrefix:          strings.TrimSpace(r.GetString("llm.cache_key_prefix")),
		AzureDeployment:         strings.TrimSpace(r.GetString("llm.azure.deployment")),
		RequestTimeoutRaw:       strings.TrimSpace(r.GetString("llm.request_timeout")),
		ToolsEmulationMode:      strings.TrimSpace(r.GetString("llm.tools_emulation_mode")),
		TemperatureRaw:          strings.TrimSpace(r.GetString("llm.temperature")),
		ReasoningEffortRaw:      strings.TrimSpace(r.GetString("llm.reasoning_effort")),
		ReasoningBudgetRaw:      strings.TrimSpace(r.GetString("llm.reasoning_budget_tokens")),
		PricingFile:             strings.TrimSpace(r.GetString("llm.pricing_file")),
		ConfigPath:              strings.TrimSpace(r.GetString("config")),
		FileStateDir:            strings.TrimSpace(r.GetString("file_state_dir")),
		Profiles:                profiles,
		Routes:                  routes,
		ImageTimeoutRaw:         strings.TrimSpace(r.GetString("llm.image.request_timeout")),
		TranscriptionTimeoutRaw: strings.TrimSpace(r.GetString("llm.transcription.request_timeout")),
		SpeechTimeoutRaw:        strings.TrimSpace(r.GetString("llm.speech.request_timeout")),
		SpeechVoice:             strings.TrimSpace(r.GetString("llm.speech.voice")),
		SpeechInstructions:      strings.TrimSpace(r.GetString("llm.speech.instructions")),
		ImageOptions: llm.ImageProviderOptions{
			OpenAI:     openAIImageOptions,
			Gemini:     geminiImageOptions,
			Cloudflare: cloudflareImageOptions,
		},
		BedrockAWSKey:          firstNonEmpty(r.GetString("llm.bedrock.aws_key"), r.GetString("llm.aws.key")),
		BedrockAWSSecret:       firstNonEmpty(r.GetString("llm.bedrock.aws_secret"), r.GetString("llm.aws.secret")),
		BedrockAWSSessionToken: strings.TrimSpace(r.GetString("llm.bedrock.aws_session_token")),
		BedrockAWSProfile:      strings.TrimSpace(r.GetString("llm.bedrock.aws_profile")),
		BedrockAWSRegion:       firstNonEmpty(r.GetString("llm.bedrock.region"), r.GetString("llm.aws.region")),
		BedrockModelARN:        firstNonEmpty(r.GetString("llm.bedrock.model_arn"), r.GetString("llm.aws.bedrock_model_arn")),
		CloudflareAccountID:    strings.TrimSpace(r.GetString("llm.cloudflare.account_id")),
		CloudflareAPIToken:     strings.TrimSpace(r.GetString("llm.cloudflare.api_token")),
	}, nil
}

func RuntimeValuesWithClientConfig(values RuntimeValues, cfg llmconfig.ClientConfig) RuntimeValues {
	out := values
	out.InferenceProvider = InferInferenceProvider(cfg.Provider, cfg.Endpoint)
	out.Provider = strings.TrimSpace(cfg.Provider)
	out.Endpoint = strings.TrimSpace(cfg.Endpoint)
	out.APIKey = strings.TrimSpace(cfg.APIKey)
	out.Model = strings.TrimSpace(cfg.Model)
	if cfg.ContextWindowTokens > 0 {
		out.ContextWindowRaw = strconv.FormatInt(cfg.ContextWindowTokens, 10)
	}
	out.Headers = cloneStringMap(cfg.Headers)
	if cfg.RequestTimeout > 0 {
		out.RequestTimeoutRaw = cfg.RequestTimeout.String()
	}
	return out
}

// ImageRouteValues returns the settings of the model that generates and edits images. With
// llm.routes.image set, that is the route's profile. Otherwise the image model is the one the
// caller is already using (current), as before image routes existed.
func ImageRouteValues(values RuntimeValues, current RuntimeValues) (RuntimeValues, error) {
	return ImageRouteValuesWithProfile(values, current, "")
}

// ImageRouteValuesWithProfile resolves the image model settings using an explicit profileOverride
// from llm.profiles when non-empty (such as image-studio's `profile` plugin config), otherwise
// falling back to llm.routes.image and then current.
func ImageRouteValuesWithProfile(values RuntimeValues, current RuntimeValues, profileOverride string) (RuntimeValues, error) {
	if trimmed := strings.TrimSpace(profileOverride); trimmed != "" {
		profile, err := ResolveProfile(values, trimmed)
		if err != nil {
			return RuntimeValues{}, err
		}
		return profile.Values, nil
	}
	if values.Routes.ParseErr != nil {
		return RuntimeValues{}, values.Routes.ParseErr
	}
	policy := values.Routes.Image
	if err := validateRoutePolicy(policy, RoutePurposeImage); err != nil {
		return RuntimeValues{}, err
	}
	if strings.TrimSpace(policy.Profile) == "" {
		return current, nil
	}
	profile, err := ResolveProfile(values, policy.Profile)
	if err != nil {
		return RuntimeValues{}, err
	}
	return profile.Values, nil
}

// ImageClientFromValues builds the image client from an image route's values (see ImageRouteValues).
func ImageClientFromValues(values RuntimeValues) (llm.ImageClient, error) {
	meta := ResolveImageClientMetadata(values)
	apiKey := APIKeyForProviderWithValues(meta.Provider, values)
	requestTimeout, err := requestTimeoutFromValue(values.ImageTimeoutRaw, "llm.image.request_timeout")
	if err != nil {
		return nil, err
	}
	pricing, _, err := LoadPricingCatalog(values)
	if err != nil {
		return nil, err
	}
	c, err := uniaiProvider.New(uniaiProvider.Config{
		Provider:            meta.Provider,
		Endpoint:            strings.TrimSpace(meta.Endpoint),
		APIKey:              strings.TrimSpace(apiKey),
		Model:               strings.TrimSpace(meta.Model),
		Pricing:             pricing,
		RequestTimeout:      requestTimeout,
		CloudflareAccountID: firstNonEmpty(values.CloudflareAccountID),
		CloudflareAPIToken:  firstNonEmpty(values.CloudflareAPIToken, apiKey),
		CloudflareAPIBase:   strings.TrimSpace(meta.Endpoint),
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

func ImageClientFromValuesWithStats(values RuntimeValues, logger *slog.Logger) (llm.ImageClient, error) {
	client, err := ImageClientFromValues(values)
	if err != nil {
		return nil, err
	}
	meta := ResolveImageClientMetadata(values)
	return llmstats.WrapRuntimeImageClient(client, meta.Provider, meta.Endpoint, meta.Model, logger), nil
}

func ResolveImageClientMetadata(values RuntimeValues) ImageClientMetadata {
	if resolved, err := ResolveRuntimeValuesInferenceProvider(values); err == nil {
		values = resolved
	}
	sourceProvider := strings.ToLower(strings.TrimSpace(values.Provider))
	provider := normalizeImageProviderForUniai(sourceProvider)
	return ImageClientMetadata{
		Provider: provider,
		Endpoint: imageEndpointForValues(sourceProvider, provider, values),
		Model:    strings.TrimSpace(values.Model),
	}
}

func normalizeImageProviderForUniai(provider string) string {
	provider = normalizeProvider(provider)
	switch provider {
	case "openai_codex", "openai_resp":
		return "openai"
	default:
		return provider
	}
}

func imageEndpointForValues(sourceProvider string, imageProvider string, values RuntimeValues) string {
	// The Codex endpoint serves chat only; images use the provider's own API base.
	if normalizeProvider(sourceProvider) == "openai_codex" {
		return ""
	}
	return EndpointForProviderWithValues(imageProvider, values)
}

// ErrTranscriptionRouteUnset is returned when llm.routes.transcription is not set, so voice input
// stays as audio.
var ErrTranscriptionRouteUnset = errors.New("no transcription model: set llm.routes.transcription to a profile with a speech-to-text model")

// TranscriptionRouteValues returns the settings of the model that transcribes voice input: the
// profile llm.routes.transcription points at. Unlike images, chat models cannot transcribe, so
// an unset route returns ErrTranscriptionRouteUnset instead of falling back to the chat model.
func TranscriptionRouteValues(values RuntimeValues) (RuntimeValues, error) {
	if values.Routes.ParseErr != nil {
		return RuntimeValues{}, values.Routes.ParseErr
	}
	policy := values.Routes.Transcription
	if err := validateRoutePolicy(policy, RoutePurposeTranscription); err != nil {
		return RuntimeValues{}, err
	}
	if strings.TrimSpace(policy.Profile) == "" {
		return RuntimeValues{}, ErrTranscriptionRouteUnset
	}
	profile, err := ResolveProfile(values, policy.Profile)
	if err != nil {
		return RuntimeValues{}, err
	}
	if strings.TrimSpace(profile.Values.Model) == "" {
		return RuntimeValues{}, fmt.Errorf("llm.routes.transcription: profile %q has no model", profile.Name)
	}
	return profile.Values, nil
}

// TranscriptionClientFromValues builds the speech-to-text client from a transcription route's
// values (see TranscriptionRouteValues).
func TranscriptionClientFromValues(values RuntimeValues) (llm.TranscriptionClient, error) {
	meta, err := ResolveTranscriptionClientMetadata(values)
	if err != nil {
		return nil, err
	}
	apiKey := APIKeyForProviderWithValues(meta.Provider, values)
	requestTimeout, err := requestTimeoutFromValue(values.TranscriptionTimeoutRaw, "llm.transcription.request_timeout")
	if err != nil {
		return nil, err
	}
	c, err := uniaiProvider.New(uniaiProvider.Config{
		Provider:            meta.Provider,
		Endpoint:            strings.TrimSpace(meta.Endpoint),
		APIKey:              strings.TrimSpace(apiKey),
		Model:               strings.TrimSpace(meta.Model),
		RequestTimeout:      requestTimeout,
		CloudflareAccountID: firstNonEmpty(values.CloudflareAccountID),
		CloudflareAPIToken:  firstNonEmpty(values.CloudflareAPIToken, apiKey),
		CloudflareAPIBase:   strings.TrimSpace(meta.Endpoint),
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

func TranscriptionClientFromValuesWithStats(values RuntimeValues, logger *slog.Logger) (llm.TranscriptionClient, error) {
	client, err := TranscriptionClientFromValues(values)
	if err != nil {
		return nil, err
	}
	meta, _ := ResolveTranscriptionClientMetadata(values)
	return llmstats.WrapRuntimeTranscriptionClient(client, meta.Provider, meta.Endpoint, meta.Model, logger), nil
}

// ResolveTranscriptionClientMetadata maps a profile's provider to the uniai audio provider.
// uniai transcribes through OpenAI's /audio/transcriptions (OpenAI and OpenAI-compatible APIs
// such as Groq) and Cloudflare Workers AI.
func ResolveTranscriptionClientMetadata(values RuntimeValues) (ImageClientMetadata, error) {
	if resolved, err := ResolveRuntimeValuesInferenceProvider(values); err == nil {
		values = resolved
	}
	sourceProvider := normalizeProvider(values.Provider)
	var provider string
	switch sourceProvider {
	case "openai", "openai_resp":
		provider = "openai"
	case "cloudflare":
		provider = "cloudflare"
	default:
		return ImageClientMetadata{}, fmt.Errorf("provider %q does not support transcription (use OpenAI, an OpenAI-compatible API such as Groq, or Cloudflare)", firstNonEmpty(values.InferenceProvider, sourceProvider))
	}
	return ImageClientMetadata{
		Provider: provider,
		Endpoint: EndpointForProviderWithValues(provider, values),
		Model:    strings.TrimSpace(values.Model),
	}, nil
}

// ErrSpeechRouteUnset is returned when llm.routes.speech is not set, so nothing is read aloud.
var ErrSpeechRouteUnset = errors.New("no speech model: set llm.routes.speech to a profile with a text-to-speech model")

// SpeechRouteValues returns the settings of the model that reads text aloud: the profile
// llm.routes.speech points at. As with transcription, an unset route returns
// ErrSpeechRouteUnset instead of falling back to the chat model, and the profile must have the
// speech ability.
func SpeechRouteValues(values RuntimeValues) (RuntimeValues, error) {
	if values.Routes.ParseErr != nil {
		return RuntimeValues{}, values.Routes.ParseErr
	}
	policy := values.Routes.Speech
	if err := validateRoutePolicy(policy, RoutePurposeSpeech); err != nil {
		return RuntimeValues{}, err
	}
	if strings.TrimSpace(policy.Profile) == "" {
		return RuntimeValues{}, ErrSpeechRouteUnset
	}
	profile, err := ResolveProfile(values, policy.Profile)
	if err != nil {
		return RuntimeValues{}, err
	}
	if strings.TrimSpace(profile.Values.Model) == "" {
		return RuntimeValues{}, fmt.Errorf("llm.routes.speech: profile %q has no model", profile.Name)
	}
	if !HasAbility(profile.Values.Abilities, AbilitySpeech) {
		return RuntimeValues{}, fmt.Errorf("llm.routes.speech: profile %q does not have the speech ability", profile.Name)
	}
	return profile.Values, nil
}

// SpeechClientFromValues builds the text-to-speech client from a speech route's values (see
// SpeechRouteValues).
func SpeechClientFromValues(values RuntimeValues) (llm.SpeechClient, error) {
	meta, err := ResolveSpeechClientMetadata(values)
	if err != nil {
		return nil, err
	}
	requestTimeout, err := requestTimeoutFromValue(values.SpeechTimeoutRaw, "llm.speech.request_timeout")
	if err != nil {
		return nil, err
	}
	c, err := uniaiProvider.New(uniaiProvider.Config{
		Provider:       meta.Provider,
		Endpoint:       strings.TrimSpace(meta.Endpoint),
		APIKey:         strings.TrimSpace(APIKeyForProviderWithValues(meta.Provider, values)),
		Model:          strings.TrimSpace(meta.Model),
		RequestTimeout: requestTimeout,
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ResolveSpeechClientMetadata maps a profile's provider to the uniai speech provider. uniai
// speaks through OpenAI's Realtime API (OpenAI, and APIs that serve it at their base URL).
func ResolveSpeechClientMetadata(values RuntimeValues) (ImageClientMetadata, error) {
	if resolved, err := ResolveRuntimeValuesInferenceProvider(values); err == nil {
		values = resolved
	}
	sourceProvider := normalizeProvider(values.Provider)
	switch sourceProvider {
	case "openai", "openai_resp":
	default:
		return ImageClientMetadata{}, fmt.Errorf("provider %q does not support speech (use OpenAI with a Realtime model)", firstNonEmpty(values.InferenceProvider, sourceProvider))
	}
	return ImageClientMetadata{
		Provider: "openai",
		Endpoint: EndpointForProviderWithValues("openai", values),
		Model:    strings.TrimSpace(values.Model),
	}, nil
}

func RuntimeValuesFromViper() (RuntimeValues, error) {
	return RuntimeValuesFromReader(viper.GetViper())
}

func EndpointForProviderWithValues(provider string, values RuntimeValues) string {
	provider = normalizeProvider(provider)
	switch provider {
	case "openai_codex":
		return firstNonEmpty(values.Endpoint, codexauth.DefaultAPIBase)
	case xaiauth.ProviderName:
		return xaiauth.DefaultAPIBase
	case "cloudflare":
		generic := strings.TrimSpace(values.Endpoint)
		if generic != "" && generic != "https://api.openai.com" && generic != "https://api.openai.com/v1" {
			return generic
		}
		return ""
	default:
		return strings.TrimSpace(values.Endpoint)
	}
}

func APIKeyForProviderWithValues(provider string, values RuntimeValues) string {
	provider = normalizeProvider(provider)
	switch normalizeInferenceProvider(values.InferenceProvider) {
	case InferenceProviderMagpie:
		return firstNonEmpty(values.APIKey, "magpie")
	case InferenceProviderCCSwitch:
		return firstNonEmpty(values.APIKey, "PROXY_MANAGED")
	}
	switch provider {
	case xaiauth.ProviderName:
		return ""
	case "cloudflare":
		return firstNonEmpty(
			values.CloudflareAPIToken,
			values.APIKey,
		)
	default:
		return strings.TrimSpace(values.APIKey)
	}
}

func ModelForProviderWithValues(provider string, values RuntimeValues) string {
	provider = normalizeProvider(provider)
	switch provider {
	case "azure":
		return firstNonEmpty(
			values.AzureDeployment,
			values.Model,
		)
	case "openai_codex":
		return firstNonEmpty(
			values.Model,
			codexauth.DefaultModel,
		)
	case xaiauth.ProviderName:
		return firstNonEmpty(
			values.Model,
			xaiauth.DefaultModel,
		)
	default:
		return strings.TrimSpace(values.Model)
	}
}

func ClientFromConfigWithValues(cfg llmconfig.ClientConfig, values RuntimeValues) (llm.Client, error) {
	if userAgent := strings.TrimSpace(values.UserAgent); userAgent != "" {
		hasUserAgent := false
		for name := range cfg.Headers {
			if strings.EqualFold(strings.TrimSpace(name), "User-Agent") {
				hasUserAgent = true
				break
			}
		}
		if !hasUserAgent {
			cfg.Headers = cloneStringMap(cfg.Headers)
			if cfg.Headers == nil {
				cfg.Headers = make(map[string]string)
			}
			cfg.Headers["User-Agent"] = userAgent
		}
	}
	toolsEmulationMode, err := toolsEmulationModeFromValue(values.ToolsEmulationMode)
	if err != nil {
		return nil, err
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	var temperature *float64
	if provider == "openai_codex" {
		if strings.TrimSpace(values.TemperatureRaw) != "" {
			slog.Warn("llm_temperature_ignored", "provider", provider, "field", "llm.temperature")
		}
	} else {
		temperature, err = optionalFloat64FromValue(values.TemperatureRaw, "llm.temperature")
		if err != nil {
			return nil, err
		}
	}
	reasoningEffort, err := reasoningEffortFromValue(values.ReasoningEffortRaw)
	if err != nil {
		return nil, err
	}
	var reasoningBudget *int
	if provider == "openai_codex" || provider == xaiauth.ProviderName {
		if strings.TrimSpace(values.ReasoningBudgetRaw) != "" {
			slog.Warn("llm_reasoning_budget_ignored", "provider", provider, "field", "llm.reasoning_budget_tokens")
		}
	} else {
		reasoningBudget, err = optionalIntFromValue(values.ReasoningBudgetRaw, "llm.reasoning_budget_tokens")
		if err != nil {
			return nil, err
		}
	}
	var pricing *uniaiapi.PricingCatalog
	if provider != xaiauth.ProviderName {
		pricing, _, err = LoadPricingCatalog(values)
		if err != nil {
			return nil, err
		}
	}
	if provider == "openai_resp" && reasoningBudget != nil {
		slog.Warn("llm_reasoning_budget_ignored", "provider", provider, "field", "llm.reasoning_budget_tokens")
	}
	var codexSubscription, xaiSubscription uniaSubscription.CredentialSource
	if provider == "openai_codex" && strings.TrimSpace(cfg.APIKey) == "" {
		codexSubscription = codexSubscriptionSource{stateDir: strings.TrimSpace(values.FileStateDir)}
	}
	if provider == xaiauth.ProviderName {
		xaiSubscription = xaiSubscriptionSource{stateDir: strings.TrimSpace(values.FileStateDir)}
	}
	uniaiProviderName := normalizeProvider(provider)
	switch provider {
	case "openai_codex":
		if codexSubscription == nil {
			return codexProvider.New(codexProvider.Config{
				Endpoint:           strings.TrimSpace(cfg.Endpoint),
				APIKey:             strings.TrimSpace(cfg.APIKey),
				Model:              strings.TrimSpace(cfg.Model),
				Headers:            cloneStringMap(cfg.Headers),
				Pricing:            pricing,
				RequestTimeout:     cfg.RequestTimeout,
				ToolsEmulationMode: toolsEmulationMode,
				ReasoningEffort:    reasoningEffort,
				StateDir:           strings.TrimSpace(values.FileStateDir),
			}), nil
		}
		fallthrough
	case xaiauth.ProviderName, "typesafe", "openai", "openai_resp", "deepseek", "xai", "meta", "sakana", "gemini", "azure", "anthropic", "bedrock", "susanoo", "cloudflare":
		c, err := uniaiProvider.New(uniaiProvider.Config{
			Provider:           uniaiProviderName,
			InferenceProvider:  strings.TrimSpace(values.InferenceProvider),
			EvaluateOnly:       IsEvaluateOnly(values),
			NativeDecision:     usesNativeDecisionAPI(values),
			Endpoint:           strings.TrimSpace(cfg.Endpoint),
			APIKey:             strings.TrimSpace(cfg.APIKey),
			Model:              strings.TrimSpace(cfg.Model),
			Headers:            cloneStringMap(cfg.Headers),
			Pricing:            pricing,
			CodexSubscription:  codexSubscription,
			XAISubscription:    xaiSubscription,
			RequestTimeout:     cfg.RequestTimeout,
			CacheTTL:           strings.TrimSpace(values.CacheTTL),
			CacheKeyPrefix:     strings.TrimSpace(values.CacheKeyPrefix),
			ToolsEmulationMode: toolsEmulationMode,
			Temperature:        temperature,
			ReasoningEffort:    reasoningEffort,
			ReasoningBudget:    reasoningBudget,
			AzureAPIKey:        strings.TrimSpace(cfg.APIKey),
			AzureEndpoint:      strings.TrimSpace(cfg.Endpoint),
			AzureDeployment:    strings.TrimSpace(cfg.Model),
			AwsKey:             firstNonEmpty(values.BedrockAWSKey),
			AwsSecret:          firstNonEmpty(values.BedrockAWSSecret),
			AwsSessionToken:    firstNonEmpty(values.BedrockAWSSessionToken),
			AwsProfile:         firstNonEmpty(values.BedrockAWSProfile),
			AwsRegion:          firstNonEmpty(values.BedrockAWSRegion),
			AwsBedrockModelArn: firstNonEmpty(values.BedrockModelARN),
			CloudflareAccountID: firstNonEmpty(
				values.CloudflareAccountID,
			),
			CloudflareAPIToken: firstNonEmpty(
				values.CloudflareAPIToken,
				values.APIKey,
			),
			CloudflareAPIBase: strings.TrimSpace(cfg.Endpoint),
		})
		if err != nil {
			return nil, err
		}
		return c, nil
	default:
		return nil, fmt.Errorf("unknown provider: %s", cfg.Provider)
	}
}

func LoadPricingCatalog(values RuntimeValues) (*uniaiapi.PricingCatalog, string, error) {
	return pricingutil.LoadCatalog(values.PricingFile, values.ConfigPath)
}

type BaseClientBuilder func(cfg llmconfig.ClientConfig, values RuntimeValues) (llm.Client, error)

type ClientWrapFunc func(client llm.Client, cfg llmconfig.ClientConfig, profile string) llm.Client

func BuildRouteClient(route ResolvedRoute, primaryOverride *llmconfig.ClientConfig, build BaseClientBuilder, wrap ClientWrapFunc, logger *slog.Logger) (llm.Client, error) {
	if build == nil {
		return nil, fmt.Errorf("base client builder is nil")
	}
	if route.Purpose != RoutePurposeDecision && route.Purpose != RoutePurposeAddressing {
		configs := []llmconfig.ClientConfig{route.ClientConfig}
		if primaryOverride != nil {
			configs = append(configs, *primaryOverride)
		}
		for _, candidate := range route.Candidates {
			configs = append(configs, candidate.ClientConfig)
		}
		for _, fallback := range route.Fallbacks {
			configs = append(configs, fallback.ClientConfig)
		}
		for _, cfg := range configs {
			if cfg.EvaluateOnly {
				return nil, fmt.Errorf("an Evaluate-only profile (TypeSafe, or decision without text) serves only the decision route, not %q", route.Purpose)
			}
		}
	}
	if len(route.Candidates) > 0 {
		return buildWeightedRouteClient(route, primaryOverride, build, wrap, logger)
	}
	primaryCfg := route.ClientConfig
	if primaryOverride != nil {
		primaryCfg = *primaryOverride
	}
	primaryClient, err := build(primaryCfg, route.Values)
	if err != nil {
		return nil, errors.Join(err, closeDistinctClients(primaryClient))
	}
	if wrap != nil {
		primaryClient = wrap(primaryClient, primaryCfg, route.Profile)
	}
	candidates := make([]FallbackCandidate, 0, len(route.Fallbacks))
	builtClients := []llm.Client{primaryClient}
	for _, fallback := range route.Fallbacks {
		client, err := build(fallback.ClientConfig, fallback.Values)
		if err != nil {
			return nil, errors.Join(err, closeDistinctClients(append(builtClients, client)...))
		}
		if wrap != nil {
			client = wrap(client, fallback.ClientConfig, fallback.Profile)
		}
		builtClients = append(builtClients, client)
		candidates = append(candidates, FallbackCandidate{
			Profile: fallback.Profile,
			Model:   strings.TrimSpace(fallback.ClientConfig.Model),
			Client:  client,
		})
	}

	return NewFallbackClient(FallbackClientOptions{
		Primary:        primaryClient,
		PrimaryProfile: route.Profile,
		PrimaryModel:   strings.TrimSpace(primaryCfg.Model),
		Fallbacks:      candidates,
		Logger:         logger,
	}), nil
}

func toolsEmulationModeFromValue(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return "off", nil
	}
	switch mode {
	case "off", "fallback", "force":
		return mode, nil
	default:
		return "", fmt.Errorf("invalid llm.tools_emulation_mode %q (expected off|fallback|force)", mode)
	}
}

func SystemPromptCacheControl(rawTTL string) (*llm.CacheControl, error) {
	rawTTL = strings.TrimSpace(rawTTL)
	if rawTTL == "" || strings.EqualFold(rawTTL, "off") {
		return nil, nil
	}

	switch strings.ToLower(rawTTL) {
	case "short", "long":
		return &llm.CacheControl{TTL: strings.ToLower(rawTTL)}, nil
	}

	if _, err := time.ParseDuration(rawTTL); err != nil {
		return nil, fmt.Errorf("invalid llm.cache_ttl %q (expected off|short|long|Go duration)", rawTTL)
	}
	return &llm.CacheControl{TTL: rawTTL}, nil
}

func optionalFloat64FromValue(raw, path string) (*float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid %s %q", path, raw)
	}
	return &v, nil
}

func optionalIntFromValue(raw, path string) (*int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid %s %q", path, raw)
	}
	return &v, nil
}

func optionalNonNegativeInt64FromValue(raw, path string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q", path, raw)
	}
	if v < 0 {
		return 0, fmt.Errorf("invalid %s %q (expected >= 0)", path, raw)
	}
	return v, nil
}

// OptionalBoolFromValue reads an optional true/false setting, as config.yaml or the environment
// gives it. Empty is unset (nil).
func OptionalBoolFromValue(raw, path string) (*bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseBool(strings.ToLower(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid %s %q (expected true or false)", path, raw)
	}
	return &v, nil
}

func reasoningEffortFromValue(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "", nil
	}
	switch value {
	case "none", "minimal", "low", "medium", "high", "max", "xhigh":
		return value, nil
	default:
		return "", fmt.Errorf("invalid llm.reasoning_effort %q (expected none|minimal|low|medium|high|max|xhigh)", raw)
	}
}

func requestTimeoutFromValue(raw, path string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q", path, raw)
	}
	return value, nil
}

func normalizeProvider(provider string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return "openai"
	}
	return provider
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func loadStringMapKeyFromReader(r ConfigReader, key string) (map[string]string, error) {
	var raw map[string]string
	if err := r.UnmarshalKey(key, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", key, err)
	}
	return cloneStringMap(raw), nil
}

func loadAnyMapKeyFromReader(r ConfigReader, key string) (map[string]any, error) {
	var raw map[string]any
	if err := r.UnmarshalKey(key, &raw); err != nil {
		return nil, fmt.Errorf("decode %s: %w", key, err)
	}
	return cloneAnyMap(raw), nil
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		k := strings.TrimSpace(key)
		if k == "" {
			continue
		}
		out[k] = strings.TrimSpace(value)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		k := strings.TrimSpace(key)
		if k == "" {
			continue
		}
		out[k] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
