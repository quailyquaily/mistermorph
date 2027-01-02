package llmutil

import (
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/xaiauth"
)

const (
	InferenceProviderOpenAI                   = "openai"
	InferenceProviderMagpie                   = "magpie"
	InferenceProviderCCSwitch                 = "cc_switch"
	InferenceProviderOpenAICodex              = "openai_codex"
	InferenceProviderGemini                   = "gemini"
	InferenceProviderAnthropic                = "anthropic"
	InferenceProviderBedrock                  = "bedrock"
	InferenceProviderCloudflare               = "cloudflare"
	InferenceProviderXAI                      = "xai"
	InferenceProviderXAIOAuth                 = "xai_oauth"
	InferenceProviderMeta                     = "meta"
	InferenceProviderDeepseek                 = "deepseek"
	InferenceProviderKimi                     = "kimi"
	InferenceProviderQwen                     = "qwen"
	InferenceProviderOpenRouter               = "openrouter"
	InferenceProviderGroq                     = "groq"
	InferenceProviderSakana                   = "sakana"
	InferenceProviderAIAPINetwork             = "aiapi_network"
	InferenceProviderOpenAIChatCompatible     = "openai_chat_compatible"
	InferenceProviderOpenAIResponseCompatible = "openai_response_compatible"
	InferenceProviderAnthropicCompatible      = "anthropic_compatible"
)

const (
	DefaultOpenAIEndpoint     = "https://api.openai.com"
	DefaultMagpieEndpoint     = "http://127.0.0.1:3425/v1"
	DefaultCCSwitchEndpoint   = "http://127.0.0.1:15721/v1"
	DefaultGeminiEndpoint     = "https://generativelanguage.googleapis.com"
	DefaultAnthropicEndpoint  = "https://api.anthropic.com"
	DefaultCloudflareEndpoint = "https://api.cloudflare.com/client/v4"
	DefaultXAIEndpoint        = "https://api.x.ai"
	DefaultXAIOAuthEndpoint   = xaiauth.DefaultAPIBase
	DefaultMetaEndpoint       = "https://api.meta.ai/v1"
	// legacyMetaEndpoint is the Meta Model API's first address, which older configs still name.
	legacyMetaEndpoint          = "https://api.ai.meta.com/v1"
	DefaultDeepseekEndpoint     = "https://api.deepseek.com"
	DefaultKimiEndpoint         = "https://api.moonshot.cn"
	DefaultOpenRouterEndpoint   = "https://openrouter.ai/api/v1"
	DefaultGroqEndpoint         = "https://api.groq.com/openai/v1"
	DefaultSakanaEndpoint       = "https://api.sakana.ai/v1"
	DefaultAIAPINetworkEndpoint = "https://api.aiapi.network/v1"
)

type InferenceProviderInfo struct {
	Label                 string
	Value                 string
	Provider              string
	Endpoint              string
	SupportsCustomAPIBase bool
	RequiresAPIBase       bool
	// EvaluateOnly providers answer only Evaluate requests, never Chat.
	EvaluateOnly bool
	// NativeEvaluate providers may have a native decision API (OpenAI Decisions), which
	// decision-only profiles call; other profiles answer Evaluate through Chat.
	NativeEvaluate bool
}

var inferenceProviderRegistry = []InferenceProviderInfo{
	{Label: "TypeSafe", Value: "typesafe", Provider: "typesafe", SupportsCustomAPIBase: true, EvaluateOnly: true, NativeEvaluate: true},
	{Label: "OpenAI", Value: InferenceProviderOpenAI, Provider: "openai_resp", Endpoint: DefaultOpenAIEndpoint, NativeEvaluate: true},
	{Label: "Magpie", Value: InferenceProviderMagpie, Provider: "openai_resp", Endpoint: DefaultMagpieEndpoint, SupportsCustomAPIBase: true},
	{Label: "CC Switch", Value: InferenceProviderCCSwitch, Provider: "openai_resp", Endpoint: DefaultCCSwitchEndpoint, SupportsCustomAPIBase: true},
	{Label: "OpenAI Codex", Value: InferenceProviderOpenAICodex, Provider: "openai_codex", SupportsCustomAPIBase: true},
	{Label: "Google Gemini", Value: InferenceProviderGemini, Provider: "gemini", Endpoint: DefaultGeminiEndpoint},
	{Label: "Claude AI", Value: InferenceProviderAnthropic, Provider: "anthropic", Endpoint: DefaultAnthropicEndpoint},
	{Label: "AWS Bedrock", Value: InferenceProviderBedrock, Provider: "bedrock"},
	{Label: "Cloudflare", Value: InferenceProviderCloudflare, Provider: "cloudflare", Endpoint: DefaultCloudflareEndpoint},
	{Label: "xAI", Value: InferenceProviderXAI, Provider: "xai", Endpoint: DefaultXAIEndpoint},
	{Label: "xAI Grok OAuth", Value: InferenceProviderXAIOAuth, Provider: xaiauth.ProviderName, Endpoint: DefaultXAIOAuthEndpoint},
	{Label: "Meta", Value: InferenceProviderMeta, Provider: "meta", Endpoint: DefaultMetaEndpoint},
	{Label: "Deepseek", Value: InferenceProviderDeepseek, Provider: "deepseek", Endpoint: DefaultDeepseekEndpoint},
	{Label: "Kimi", Value: InferenceProviderKimi, Provider: "openai", Endpoint: DefaultKimiEndpoint},
	// Alibaba Cloud Model Studio has no one address: each workspace has its own host, by region
	// (https://<workspace id>.<region>.maas.aliyuncs.com/compatible-mode/v1), so the API base is asked for.
	{Label: "Qwen", Value: InferenceProviderQwen, Provider: "openai", SupportsCustomAPIBase: true, RequiresAPIBase: true},
	{Label: "OpenRouter", Value: InferenceProviderOpenRouter, Provider: "openai", Endpoint: DefaultOpenRouterEndpoint},
	{Label: "Groq", Value: InferenceProviderGroq, Provider: "openai", Endpoint: DefaultGroqEndpoint},
	{Label: "Sakana AI", Value: InferenceProviderSakana, Provider: "sakana", Endpoint: DefaultSakanaEndpoint},
	{Label: "AI API (aiapi.network)", Value: InferenceProviderAIAPINetwork, Provider: "openai", Endpoint: DefaultAIAPINetworkEndpoint},
	{Label: "OpenAI Chat Compatible", Value: InferenceProviderOpenAIChatCompatible, Provider: "openai", SupportsCustomAPIBase: true, RequiresAPIBase: true},
	{Label: "OpenAI Response Compatible", Value: InferenceProviderOpenAIResponseCompatible, Provider: "openai_resp", SupportsCustomAPIBase: true, RequiresAPIBase: true, NativeEvaluate: true},
	{Label: "Claude AI Compatible", Value: InferenceProviderAnthropicCompatible, Provider: "anthropic", SupportsCustomAPIBase: true, RequiresAPIBase: true},
}

// ChatInferenceProviders returns the selectable chat providers in display order.
func ChatInferenceProviders() []InferenceProviderInfo {
	var providers []InferenceProviderInfo
	for _, p := range inferenceProviderRegistry {
		if !p.EvaluateOnly {
			providers = append(providers, p)
		}
	}
	return providers
}

func InferenceProviderInfoByValue(value string) (InferenceProviderInfo, bool) {
	value = normalizeInferenceProvider(value)
	for _, item := range inferenceProviderRegistry {
		if item.Value == value {
			return item, true
		}
	}
	return InferenceProviderInfo{}, false
}

// IsEvaluateOnly reports whether resolved values answer only Evaluate requests: an Evaluate-only
// provider such as TypeSafe, or abilities with decision but not text.
func IsEvaluateOnly(values RuntimeValues) bool {
	if normalizeProvider(values.Provider) == "typesafe" || decisionOnly(values.Abilities) {
		return true
	}
	info, ok := InferenceProviderInfoByValue(values.InferenceProvider)
	return ok && info.EvaluateOnly
}

func decisionOnly(raw []string) bool {
	abilities, err := NormalizeAbilities(raw)
	return err == nil && HasAbility(abilities, AbilityDecision) && !HasAbility(abilities, AbilityText)
}

// usesNativeDecisionAPI reports whether a decision-only profile calls OpenAI Decisions. Only the
// Responses API providers may serve it; other profiles answer Evaluate through Chat.
func usesNativeDecisionAPI(values RuntimeValues) bool {
	if !decisionOnly(values.Abilities) {
		return false
	}
	info, ok := InferenceProviderInfoByValue(values.InferenceProvider)
	return ok && info.NativeEvaluate
}

func ResolveRuntimeValuesInferenceProvider(values RuntimeValues) (RuntimeValues, error) {
	inferenceProvider := normalizeInferenceProvider(values.InferenceProvider)
	if inferenceProvider == "" {
		inferenceProvider = InferInferenceProvider(values.Provider, values.Endpoint)
	}
	if inferenceProvider == "" {
		if strings.TrimSpace(values.Provider) != "" {
			return RuntimeValues{}, fmt.Errorf("invalid llm.provider %q", strings.TrimSpace(values.Provider))
		}
		return values, nil
	}
	info, ok := InferenceProviderInfoByValue(inferenceProvider)
	if !ok {
		return RuntimeValues{}, invalidInferenceProviderError(inferenceProvider)
	}
	values.InferenceProvider = info.Value
	values.Provider = info.Provider
	if info.SupportsCustomAPIBase {
		values.Endpoint = firstNonEmpty(values.Endpoint, info.Endpoint)
	} else {
		values.Endpoint = strings.TrimSpace(info.Endpoint)
	}
	return values, nil
}

func InferInferenceProvider(provider string, endpoint string) string {
	provider = normalizeProvider(provider)
	endpoint = normalizeEndpoint(endpoint)
	switch provider {
	case "typesafe":
		return "typesafe"
	case "openai_codex":
		return InferenceProviderOpenAICodex
	case "gemini":
		return InferenceProviderGemini
	case "anthropic":
		if endpoint == "" || endpoint == normalizeEndpoint(DefaultAnthropicEndpoint) {
			return InferenceProviderAnthropic
		}
		return InferenceProviderAnthropicCompatible
	case "bedrock":
		return InferenceProviderBedrock
	case "cloudflare":
		return InferenceProviderCloudflare
	case "xai":
		return InferenceProviderXAI
	case xaiauth.ProviderName:
		return InferenceProviderXAIOAuth
	case "meta":
		return InferenceProviderMeta
	case "deepseek":
		return InferenceProviderDeepseek
	case "qwen":
		return InferenceProviderQwen
	case "openrouter":
		return InferenceProviderOpenRouter
	case "groq":
		return InferenceProviderGroq
	case "sakana":
		return InferenceProviderSakana
	case "openai_resp":
		switch endpoint {
		case "", normalizeEndpoint(DefaultOpenAIEndpoint), normalizeEndpoint(DefaultOpenAIEndpoint + "/v1"):
			return InferenceProviderOpenAI
		case normalizeEndpoint(DefaultSakanaEndpoint):
			return InferenceProviderSakana
		default:
			return InferenceProviderOpenAIResponseCompatible
		}
	case "openai":
		switch endpoint {
		case "", normalizeEndpoint(DefaultOpenAIEndpoint), normalizeEndpoint(DefaultOpenAIEndpoint + "/v1"):
			return InferenceProviderOpenAI
		case normalizeEndpoint(DefaultXAIEndpoint), normalizeEndpoint(DefaultXAIEndpoint + "/v1"):
			return InferenceProviderXAI
		case normalizeEndpoint(DefaultMetaEndpoint), normalizeEndpoint(legacyMetaEndpoint):
			return InferenceProviderMeta
		case normalizeEndpoint(DefaultDeepseekEndpoint), normalizeEndpoint(DefaultDeepseekEndpoint + "/v1"):
			return InferenceProviderDeepseek
		case normalizeEndpoint(DefaultKimiEndpoint), normalizeEndpoint(DefaultKimiEndpoint + "/v1"):
			return InferenceProviderKimi
		case normalizeEndpoint(DefaultOpenRouterEndpoint):
			return InferenceProviderOpenRouter
		case normalizeEndpoint(DefaultGroqEndpoint):
			return InferenceProviderGroq
		case normalizeEndpoint(DefaultAIAPINetworkEndpoint):
			return InferenceProviderAIAPINetwork
		case normalizeEndpoint(DefaultSakanaEndpoint):
			return InferenceProviderSakana
		default:
			if isQwenEndpoint(endpoint) {
				return InferenceProviderQwen
			}
			return InferenceProviderOpenAIChatCompatible
		}
	default:
		return ""
	}
}

// isQwenEndpoint reports whether a normalized endpoint is one of Alibaba Cloud Model Studio's
// OpenAI-compatible addresses: a workspace's own host, or the older shared DashScope ones.
func isQwenEndpoint(endpoint string) bool {
	rest, ok := strings.CutPrefix(endpoint, "https://")
	if !ok {
		return false
	}
	host, path, _ := strings.Cut(rest, "/")
	if !strings.HasPrefix(path, "compatible-mode") {
		return false
	}
	return strings.HasSuffix(host, ".maas.aliyuncs.com") || host == "dashscope.aliyuncs.com" || strings.HasPrefix(host, "dashscope-") && strings.HasSuffix(host, ".aliyuncs.com")
}

func normalizeInferenceProvider(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "openai_compatible":
		return InferenceProviderOpenAIChatCompatible
	case "openai_chat":
		return InferenceProviderOpenAIChatCompatible
	case "openai_response":
		return InferenceProviderOpenAIResponseCompatible
	case "claude", "claude_ai":
		return InferenceProviderAnthropic
	case "claude_compatible", "claude_ai_compatible":
		return InferenceProviderAnthropicCompatible
	case "google_gemini":
		return InferenceProviderGemini
	case "open_router":
		return InferenceProviderOpenRouter
	default:
		return value
	}
}

func normalizeEndpoint(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimRight(value, "/")
	return strings.ToLower(value)
}

func invalidInferenceProviderError(value string) error {
	allowed := make([]string, 0, len(inferenceProviderRegistry))
	for _, item := range inferenceProviderRegistry {
		allowed = append(allowed, item.Value)
	}
	return &InvalidInferenceProviderError{Value: value, Allowed: allowed}
}

type InvalidInferenceProviderError struct {
	Value   string
	Allowed []string
}

func (e *InvalidInferenceProviderError) Error() string {
	return "invalid llm.inference_provider " + strconvQuote(e.Value) + " (expected one of: " + strings.Join(e.Allowed, "|") + ")"
}

func strconvQuote(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}
