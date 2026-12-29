package uniai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
	uniaichat "github.com/quailyquaily/uniai/chat"
	"github.com/quailyquaily/uniai/subscription"
)

type Config struct {
	Provider          string
	InferenceProvider string
	// EvaluateOnly limits the client to Evaluate requests; Chat is refused.
	EvaluateOnly bool
	// NativeDecision answers Evaluate through OpenAI's native decision API instead of Chat.
	NativeDecision    bool
	Endpoint          string
	APIKey            string
	Model             string
	Headers           map[string]string
	Pricing           *uniaiapi.PricingCatalog
	CodexSubscription subscription.CredentialSource
	XAISubscription   subscription.CredentialSource

	RequestTimeout  time.Duration
	Temperature     *float64
	ReasoningEffort string
	ReasoningBudget *int
	CacheTTL        string
	CacheKeyPrefix  string

	ToolsEmulationMode  string
	AzureAPIKey         string
	AzureEndpoint       string
	AzureDeployment     string
	AwsKey              string
	AwsSecret           string
	AwsSessionToken     string
	AwsProfile          string
	AwsRegion           string
	AwsBedrockModelArn  string
	CloudflareAccountID string
	CloudflareAPIToken  string
	CloudflareAPIBase   string

	Debug bool
}

type Client struct {
	provider           string
	inferenceProvider  string
	endpoint           string
	baseURLKey         string
	evaluateOnly       bool
	nativeDecision     bool
	model              string
	pricing            *uniaiapi.PricingCatalog
	requestTimeout     time.Duration
	temperature        *float64
	reasoningEffort    string
	reasoningBudget    *int
	cacheTTL           string
	bedrockModelArn    string
	cacheKeyPrefix     string
	toolsEmulationMode uniaiapi.ToolsEmulationMode
	credentials        []string
	hasSubscription    bool
	client             *uniaiapi.Client

	unsupportedStore      *unsupportedParamStore
	localStoreOnce        sync.Once
	localUnsupportedStore *unsupportedParamStore
}

func resolveCacheBaseURL(provider string, cfg Config) string {
	switch provider {
	case "openai", "openai_resp", "openai_codex", "anthropic":
		return normalizeOpenAIBase(cfg.Endpoint)
	case "azure":
		return strings.TrimRight(strings.TrimSpace(firstNonEmpty(cfg.AzureEndpoint, cfg.Endpoint)), "/")
	case "cloudflare":
		base := strings.TrimRight(strings.TrimSpace(firstNonEmpty(cfg.CloudflareAPIBase, cfg.Endpoint)), "/")
		if acct := strings.TrimSpace(cfg.CloudflareAccountID); acct != "" {
			return base + "#" + acct
		}
		return base
	case "bedrock":
		return strings.TrimRight(strings.TrimSpace(firstNonEmpty(cfg.Endpoint, cfg.AwsRegion)), "/")
	default:
		return strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	}
}

func New(cfg Config) (*Client, error) {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	pricing := cfg.Pricing
	if pricing == nil {
		pricing = uniaiapi.DefaultPricingCatalog()
	}

	if provider == "bedrock" {
		if err := ResolveBedrockCredentials(context.Background(), &cfg); err != nil {
			return nil, fmt.Errorf("resolve bedrock credentials: %w", err)
		}
	}

	openAIBase := normalizeOpenAIBase(cfg.Endpoint)
	openAIKey := strings.TrimSpace(cfg.APIKey)

	azureAPIKey := firstNonEmpty(cfg.AzureAPIKey, cfg.APIKey)
	azureEndpoint := firstNonEmpty(cfg.AzureEndpoint, cfg.Endpoint)
	azureDeployment := firstNonEmpty(cfg.AzureDeployment, cfg.Model)

	anthropicKey := strings.TrimSpace(cfg.APIKey)
	anthropicModel := strings.TrimSpace(cfg.Model)

	geminiKey := strings.TrimSpace(cfg.APIKey)
	geminiBase := strings.TrimSpace(cfg.Endpoint)
	credentials := collectCredentials(cfg)

	maxRetries := 0
	uCfg := uniaiapi.Config{
		TypeSafeAPIKey:      strings.TrimSpace(cfg.APIKey),
		TypeSafeAPIBase:     strings.TrimSpace(cfg.Endpoint),
		Provider:            provider,
		OpenAIAPIKey:        openAIKey,
		OpenAIAPIBase:       openAIBase,
		OpenAIModel:         strings.TrimSpace(cfg.Model),
		ChatHeaders:         cloneStringMap(cfg.Headers),
		AzureOpenAIAPIKey:   strings.TrimSpace(azureAPIKey),
		AzureOpenAIEndpoint: strings.TrimSpace(azureEndpoint),
		AzureOpenAIModel:    strings.TrimSpace(azureDeployment),
		AnthropicAPIKey:     strings.TrimSpace(anthropicKey),
		AnthropicAPIBase:    normalizeOpenAIBase(cfg.Endpoint),
		AnthropicModel:      strings.TrimSpace(anthropicModel),
		AwsKey:              strings.TrimSpace(cfg.AwsKey),
		AwsSecret:           strings.TrimSpace(cfg.AwsSecret),
		AwsSessionToken:     strings.TrimSpace(cfg.AwsSessionToken),
		AwsRegion:           strings.TrimSpace(cfg.AwsRegion),
		AwsBedrockModelArn:  strings.TrimSpace(cfg.AwsBedrockModelArn),
		CloudflareAccountID: strings.TrimSpace(cfg.CloudflareAccountID),
		CloudflareAPIToken:  strings.TrimSpace(cfg.CloudflareAPIToken),
		CloudflareAPIBase:   strings.TrimSpace(cfg.CloudflareAPIBase),
		GeminiAPIKey:        strings.TrimSpace(geminiKey),
		GeminiAPIBase:       strings.TrimSpace(geminiBase),
		CodexSubscription:   cfg.CodexSubscription,
		XAISubscription:     cfg.XAISubscription,
		// One HTTP client per Client: Chat attempts are observed in its transport, and nothing
		// process-wide is changed. Subscription-backed requests inherit it. The outer Chat loop
		// owns retries, so the SDKs behind uniai make a single attempt.
		HTTPClient: &http.Client{Transport: &uniaiRoundTripper{}},
		MaxRetries: &maxRetries,
		Pricing:    pricing,

		// When credentials are configured, emit diagnostics only through the redacted DebugFn callback.
		Debug: uniaiRawDebugEnabled(cfg.Debug, credentials),
	}

	return &Client{
		provider:           provider,
		inferenceProvider:  strings.TrimSpace(cfg.InferenceProvider),
		endpoint:           strings.TrimSpace(cfg.Endpoint),
		baseURLKey:         resolveCacheBaseURL(provider, cfg),
		evaluateOnly:       cfg.EvaluateOnly,
		nativeDecision:     cfg.NativeDecision,
		model:              strings.TrimSpace(cfg.Model),
		pricing:            pricing,
		requestTimeout:     cfg.RequestTimeout,
		temperature:        cloneFloat64(cfg.Temperature),
		reasoningEffort:    strings.ToLower(strings.TrimSpace(cfg.ReasoningEffort)),
		reasoningBudget:    cloneInt(cfg.ReasoningBudget),
		cacheTTL:           strings.TrimSpace(cfg.CacheTTL),
		bedrockModelArn:    strings.TrimSpace(cfg.AwsBedrockModelArn),
		cacheKeyPrefix:     strings.TrimSpace(cfg.CacheKeyPrefix),
		toolsEmulationMode: normalizeToolsEmulationMode(cfg.ToolsEmulationMode),
		credentials:        credentials,
		hasSubscription:    cfg.CodexSubscription != nil || cfg.XAISubscription != nil,
		client:             uniaiapi.New(uCfg),
		unsupportedStore:   globalUnsupportedParamStore,
	}, nil
}

func (c *Client) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	if c.provider == "typesafe" {
		return llm.Result{}, fmt.Errorf("typesafe supports Evaluate, not Chat")
	}
	if c.evaluateOnly {
		return llm.Result{}, fmt.Errorf("a decision-only profile supports Evaluate, not Chat")
	}
	start := time.Now()
	if timeout := max(c.requestTimeout, req.MinRequestTimeout); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if strings.TrimSpace(req.InferenceProvider) == "" && c.inferenceProvider != "" {
		req.InferenceProvider = c.inferenceProvider
	}
	estimatedTokens := llm.EstimateRequestTokens(req)
	req.DebugFn = c.redactDebugFn(req.DebugFn)
	streamDebug := newStreamDebugCapture(c.provider, req.DebugFn, req.OnStream != nil && supportsStreaming(c.provider))
	if streamDebug != nil {
		req.OnStream = streamDebug.Wrap(req.OnStream)
	}
	userStream := req.OnStream
	effectiveModel := c.effectiveCacheModel(req.Model)
	cacheKey := c.unsupportedParamCacheKey(effectiveModel)
	dropped := c.snapshotUnsupportedParams(cacheKey)
	forceJSON := req.ForceJSON
	retriedForceJSON := false
	distinctStripped := 0

	var resp *uniaichat.Result
	var err error
	for attempt := 1; ; attempt++ {
		attemptReq := req
		streamedAny := false
		if userStream != nil {
			attemptReq.OnStream = func(ev llm.StreamEvent) error {
				streamedAny = true
				return userStream(ev)
			}
		}
		opts, sent := c.buildChatOptionsWithDropped(attemptReq, forceJSON, dropped)
		callCtx, cancelAttempt, attemptState := withChatAttemptState(ctx, c.provider, dropped)
		var rawErr error
		resp, rawErr = c.client.Chat(callCtx, opts...)
		cancelAttempt()
		if rawErr != nil {
			if tErr := attemptState.getTransportErr(); tErr != nil && ctx.Err() == nil {
				rawErr = tErr
			}
			recordWireSentParamsFromBody(effectiveModel, attemptState.getWireBody(), sent)
		}
		err = c.normalizeAndRedactHTTPErrorWithState(rawErr, attemptState)
		if err == nil {
			break
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			streamDebug.EmitPartial(err)
			c.emitChatError(req.DebugFn, err, forceJSON, attempt)
			break
		}
		if llm.IsContextLengthError(err) || llm.IsContextLengthError(rawErr) ||
			llm.IsContextLengthErrorForTokens(err, estimatedTokens) {
			err = llm.MarkContextLengthError(err)
			streamDebug.EmitPartial(err)
			c.emitChatError(req.DebugFn, err, forceJSON, attempt)
			break
		}
		if !streamedAny && forceJSON && !retriedForceJSON && (shouldRetryWithoutResponseFormat(err) || shouldRetryWithoutResponseFormat(rawErr)) {
			retriedForceJSON = true
			forceJSON = false
			streamDebug.Reset()
			continue
		}
		if !streamedAny && distinctStripped < maxParamHealStrips {
			param, ok := findHealableUnsupportedParam(err, sent, dropped)
			if !ok {
				param, ok = findHealableUnsupportedParam(rawErr, sent, dropped)
			}
			if ok {
				c.learnUnsupportedParam(cacheKey, param)
				if dropped == nil {
					dropped = make(map[string]struct{}, 1)
				}
				dropped[param] = struct{}{}
				distinctStripped++
				streamDebug.Reset()
				continue
			}
		}
		streamDebug.EmitPartial(err)
		c.emitChatError(req.DebugFn, err, forceJSON, attempt)
		break
	}
	if err != nil {
		return llm.Result{}, err
	}
	if resp == nil {
		err = fmt.Errorf("uniai: empty response")
		c.emitChatError(req.DebugFn, err, req.ForceJSON, 0)
		return llm.Result{}, err
	}
	streamDebug.EmitResponse(resp)

	toolCalls := toLLMToolCalls(resp.ToolCalls)
	model := firstNonEmpty(req.Model, c.model)
	usage := toLLMUsage(resp.Usage)
	if providerUsesOpenAICompatibleUsage(c.provider) {
		if enriched, changed := enrichUsageFromOpenAICompatibleRaw(usage, resp.Raw); changed {
			usage = recalculateUsageCost(enriched, c.pricing, req.InferenceProvider, model)
		}
	}
	if shouldEnsureGeminiThoughtSignature(c.provider) {
		toolCalls = ensureGeminiToolCallThoughtSignatures(toolCalls)
	}

	return llm.Result{
		Text:         resp.Text,
		Parts:        toLLMParts(resp.Parts),
		Messages:     toLLMMessages(uniaiapi.AssistantReplayMessages(resp)),
		ToolCalls:    toolCalls,
		Usage:        usage,
		Duration:     time.Since(start),
		FinishReason: resp.FinishReason,
	}, nil
}

// CountTokens asks the provider how many input tokens req holds, without running it. The request
// is built as Chat would build it. Providers uniai cannot count return llm.ErrTokenCountUnsupported.
func (c *Client) CountTokens(ctx context.Context, req llm.Request) (int, error) {
	if c == nil || c.client == nil || !c.client.SupportsCountTokens(c.provider) {
		return 0, llm.ErrTokenCountUnsupported
	}
	if c.requestTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.requestTimeout)
		defer cancel()
	}
	if strings.TrimSpace(req.InferenceProvider) == "" && c.inferenceProvider != "" {
		req.InferenceProvider = c.inferenceProvider
	}
	req.OnStream = nil
	req.DebugFn = c.redactDebugFn(req.DebugFn)
	dropped := c.snapshotUnsupportedParams(c.unsupportedParamCacheKey(c.effectiveCacheModel(req.Model)))
	opts, _ := c.buildChatOptionsWithDropped(req, false, dropped)
	count, err := c.client.CountTokens(ctx, opts...)
	err = c.redactError(err)
	if err != nil {
		if errors.Is(err, uniaiapi.ErrTokenCountUnsupported) {
			return 0, fmt.Errorf("%w: %v", llm.ErrTokenCountUnsupported, err)
		}
		return 0, err
	}
	if count == nil {
		return 0, fmt.Errorf("uniai: empty token count")
	}
	return count.InputTokens, nil
}

func supportsStreaming(provider string) bool {
	return strings.ToLower(strings.TrimSpace(provider)) != "cloudflare"
}

func cloneFloat64(v *float64) *float64 {
	if v == nil {
		return nil
	}
	out := *v
	return &out
}

func cloneInt(v *int) *int {
	if v == nil {
		return nil
	}
	out := *v
	return &out
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func normalizeToolsEmulationMode(mode string) uniaiapi.ToolsEmulationMode {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "force":
		return uniaiapi.ToolsEmulationForce
	case "fallback":
		return uniaiapi.ToolsEmulationFallback
	default:
		return uniaiapi.ToolsEmulationOff
	}
}

func shouldRetryWithoutResponseFormat(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "response_format") || strings.Contains(msg, "response format")
}

func normalizeOpenAIBase(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	endpoint = strings.TrimRight(endpoint, "/")
	if strings.Contains(endpoint, "/backend-api/codex") {
		endpoint = strings.TrimSuffix(endpoint, "/v1")
		return endpoint
	}
	// If the endpoint already ends with a version segment like /v1, /v2, /v4,
	// trust it and do not append an extra /v1.
	if matched, _ := regexp.MatchString(`/v\d+$`, endpoint); matched {
		return endpoint
	}
	if strings.HasSuffix(endpoint, "/v1") || strings.Contains(endpoint, "/v1/") ||
		strings.HasSuffix(endpoint, "/v1beta/openai") || strings.Contains(endpoint, "/v1beta/openai/") {
		return endpoint
	}
	return endpoint + "/v1"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func floatFromAny(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		if val, err := v.Float64(); err == nil {
			return val, true
		}
	case string:
		if val, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return val, true
		}
	}
	return 0, false
}

func intFromAny(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		if val, err := v.Int64(); err == nil {
			return int(val), true
		}
	case string:
		if val, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return val, true
		}
	}
	return 0, false
}

func stringSliceFromAny(value any) ([]string, bool) {
	switch v := value.(type) {
	case []string:
		return append([]string{}, v...), true
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, false
		}
		return []string{strings.TrimSpace(v)}, true
	default:
		return nil, false
	}
}
