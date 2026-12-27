package uniai

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
	"github.com/quailyquaily/uniai/evaluate"
)

const maxParamHealStrips = 3

var allowlistedOptionalParams = map[string]struct{}{
	"reasoning_effort":       {},
	"reasoning":              {},
	"reasoning_budget":       {},
	"thinking":               {},
	"prompt_cache_key":       {},
	"prompt_cache_retention": {},
	"prompt_cache_options":   {},
	"cache_control":          {},
	"parallel_tool_calls":    {},
	"store":                  {},
	"verbosity":              {},
	"stream_options":         {},
}

var optionalParamAliases = map[string]string{
	"reasoning_budget_tokens": "reasoning_budget",
	"budget_tokens":           "reasoning_budget",
	"thinking_budget":         "reasoning_budget",
	"thinkingbudget":          "reasoning_budget",
	"thinking_level":          "reasoning_effort",
	"thinkinglevel":           "reasoning_effort",
	"output_config":           "reasoning_effort",
	"thinking_config":         "thinking",
	"thinkingconfig":          "thinking",
	"include_thoughts":        "thinking",
	"includethoughts":         "thinking",
	"cache_point":             "cache_control",
	"cachepoint":              "cache_control",
	"prompt_cache_breakpoint": "cache_control",
}

var (
	paramHealStatusWordPattern = regexp.MustCompile(`(?i)\b(?:status(?:\s+code)?|http)(?:[:=]|/\d(?:\.\d)?)?\s*(\d{3})\b`)
	paramHealStatusSDKPattern  = regexp.MustCompile(`(?:^|:\s+)([45]\d{2})(?:\s+[A-Za-z]|:\s|\b)`)

	paramRejectionPhrasePattern = regexp.MustCompile(`(?i)unsupported parameters?|unknown fields?|unknown parameters?|unknown names?|unrecognized (?:request\s+)?arguments?|unrecognized parameters?|not support parameters?|extra_forbidden|extra (?:inputs|fields) (?:are )?not permitted|(?:parameter|field|argument)\s+\\?['"` + "`" + `]?[A-Za-z_][A-Za-z0-9_.]*\\?['"` + "`" + `]?\s+is\s+not\s+(?:supported|recognized|permitted|allowed)|is\s+not\s+a\s+(?:supported|recognized)\s+(?:request\s+)?(?:parameter|field|argument)`)

	// Targeted patterns that extract the named rejected parameter rather than incidental English
	// words ("reasoning", "store") elsewhere in an error sentence.
	jsonParamFieldPattern = regexp.MustCompile(`(?i)"param"\s*:\s*"([A-Za-z_][A-Za-z0-9_.\[\]]*)"`)
	jsonLocArrayPattern   = regexp.MustCompile(`(?i)"loc"\s*:\s*\[([^\]]+)\]`)
	jsonQuotedToken       = regexp.MustCompile(`"([A-Za-z_][A-Za-z0-9_.]*)"`)

	afterRejectionPhrasePattern = regexp.MustCompile("(?i)(?:unsupported|unknown|unrecognized)\\s+(?:request\\s+)?(?:parameter|field|argument|name)s?(?:\\s+supplied)?\\s*(?:[:=]\\s*)?(?:\\\\?['\"`\\[])?([A-Za-z_][A-Za-z0-9_.]*)(?:\\\\?['\"`\\]])?")
	afterNotSupportPattern      = regexp.MustCompile("(?i)not\\s+support\\s+parameters?\\s*(?:[:=]\\s*)?(?:\\\\?['\"`])?([A-Za-z_][A-Za-z0-9_.]*)(?:\\\\?['\"`])?")
	bracketedParamsPattern      = regexp.MustCompile(`(?i)(?:not\s+support|unsupported)\s+parameters?\s*[:=]?\s*\[([^\]]+)\]`)
	afterExtraForbiddenPattern  = regexp.MustCompile("(?i)(?:extra\\s+(?:inputs|fields)\\s+(?:are\\s+)?not\\s+permitted|extra_forbidden)\\s*[:=]\\s*(?:\\\\?['\"`\\[])?([A-Za-z_][A-Za-z0-9_.]*)(?:\\\\?['\"`\\]])?")
	beforeNotSupportedPattern   = regexp.MustCompile("(?i)(?:(?:parameter|field|argument|name)\\s+)?\\\\?['\"`]([A-Za-z_][A-Za-z0-9_.]*)\\\\?['\"`]\\s*(?::\\s*)?(?:is\\s+not\\s+(?:a\\s+)?(?:supported|recognized|permitted|allowed)|extra\\s+(?:inputs|fields)\\s+(?:are\\s+)?not\\s+permitted)")
	colonExtraInputsPattern     = regexp.MustCompile(`(?i)(?:^|["\s,{])([A-Za-z_][A-Za-z0-9_.]*)\s*:\s*extra\s+(?:inputs|fields)\s+(?:are\s+)?not\s+permitted`)
)

type unsupportedParamStore struct {
	mu    sync.Mutex
	byKey map[string]map[string]struct{}
}

func newUnsupportedParamStore() *unsupportedParamStore {
	return &unsupportedParamStore{
		byKey: make(map[string]map[string]struct{}),
	}
}

// globalUnsupportedParamStore caches learned unsupported optional parameters across Client
// instances constructed via New(...) within the same process, keyed by (provider, baseURL, model).
var globalUnsupportedParamStore = newUnsupportedParamStore()

func canonicalizeUnsupportedParam(raw string) (string, bool) {
	cleaned := strings.Trim(raw, " \t\r\n'\"`:,;.[](){}")
	if cleaned == "" {
		return "", false
	}
	lower := strings.ToLower(cleaned)
	if isProtectedWireKey(lower) {
		return "", false
	}
	if canon, ok := canonicalizeSingleParamToken(lower); ok {
		return canon, true
	}
	// Handle dotted paths such as "generation_config.thinking_config", "messages.0.cache_control",
	// or "reasoning.effort", as long as no segment names a protected field unless the leaf is
	// explicitly cache_control.
	if strings.Contains(lower, ".") {
		parts := strings.Split(lower, ".")
		leaf := strings.TrimSpace(parts[len(parts)-1])
		if leaf == "cache_control" || leaf == "cache_point" || leaf == "cachepoint" || leaf == "prompt_cache_breakpoint" {
			return "cache_control", true
		}
		for _, seg := range parts {
			if isProtectedWireKey(seg) {
				return "", false
			}
		}
		if canon, ok := canonicalizeSingleParamToken(leaf); ok {
			return canon, true
		}
		if canon, ok := canonicalizeSingleParamToken(parts[0]); ok {
			return canon, true
		}
	}
	return "", false
}

func canonicalizeSingleParamToken(lower string) (string, bool) {
	if _, ok := allowlistedOptionalParams[lower]; ok {
		return lower, true
	}
	if alias, ok := optionalParamAliases[lower]; ok {
		return alias, true
	}
	return "", false
}

func parseParamHealHTTPStatus(err error, msg string) (int, bool) {
	if meta, ok := llm.ExtractHTTPErrorMeta(err); ok && meta.StatusCode >= 100 && meta.StatusCode <= 599 {
		return meta.StatusCode, true
	}
	var apiErr *openai.Error
	if errors.As(err, &apiErr) && apiErr != nil && apiErr.StatusCode >= 100 && apiErr.StatusCode <= 599 {
		return apiErr.StatusCode, true
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return 0, false
	}
	if match := paramHealStatusWordPattern.FindStringSubmatch(msg); len(match) == 2 {
		if code, parseErr := strconv.Atoi(match[1]); parseErr == nil {
			return code, true
		}
	}
	if match := paramHealStatusSDKPattern.FindStringSubmatch(msg); len(match) == 2 {
		if code, parseErr := strconv.Atoi(match[1]); parseErr == nil {
			return code, true
		}
	}
	return 0, false
}

// inspectProviderHTTPError extracts structured HTTP status, Retry-After / Retry-After-Ms headers,
// body emptiness, and any non-OpenAI-schema error body omitted from (*openai.Error).Error().
func inspectProviderHTTPError(err error) (meta llm.HTTPErrorMeta, extraBody string, hasMeta bool) {
	if err == nil {
		return llm.HTTPErrorMeta{}, "", false
	}
	if existing, ok := llm.ExtractHTTPErrorMeta(err); ok {
		return existing, "", true
	}
	var apiErr *openai.Error
	if errors.As(err, &apiErr) && apiErr != nil {
		hasMeta = true
		meta.StatusCode = apiErr.StatusCode
		if apiErr.Response != nil {
			meta.RetryAfter = strings.TrimSpace(apiErr.Response.Header.Get("Retry-After"))
			meta.RetryAfterMS = strings.TrimSpace(apiErr.Response.Header.Get("Retry-After-Ms"))
		}
		if rawJSON := strings.TrimSpace(apiErr.RawJSON()); rawJSON != "" {
			meta.BodyKnown = true
			meta.BodyEmpty = llm.IsBareStatusBody(meta.StatusCode, rawJSON)
			meta.Body = rawJSON
			return meta, "", true
		}
		if apiErr.Response != nil && apiErr.Response.Body != nil {
			data, readErr := io.ReadAll(io.LimitReader(apiErr.Response.Body, 16*1024))
			apiErr.Response.Body = io.NopCloser(bytes.NewReader(data))
			if readErr == nil {
				trimmed := strings.TrimSpace(string(data))
				meta.BodyKnown = true
				meta.BodyEmpty = llm.IsBareStatusBody(meta.StatusCode, trimmed)
				meta.Body = trimmed
				if !meta.BodyEmpty {
					extraBody = trimmed
				}
			}
		}
		return meta, extraBody, true
	}
	var awsErr *awshttp.ResponseError
	if errors.As(err, &awsErr) && awsErr != nil && awsErr.Response != nil {
		meta.StatusCode = awsErr.HTTPStatusCode()
		if awsErr.Response.Header != nil {
			meta.RetryAfter = strings.TrimSpace(awsErr.Response.Header.Get("Retry-After"))
			meta.RetryAfterMS = strings.TrimSpace(awsErr.Response.Header.Get("Retry-After-Ms"))
		}
		var apiErr smithy.APIError
		if errors.As(awsErr.Err, &apiErr) && apiErr != nil {
			code := strings.TrimSpace(apiErr.ErrorCode())
			msg := strings.TrimSpace(apiErr.ErrorMessage())
			_, isGeneric := apiErr.(*smithy.GenericAPIError)
			if isGeneric && (code == "" || strings.EqualFold(code, "UnknownError")) && llm.IsBareStatusBody(meta.StatusCode, msg) {
				meta.BodyKnown = true
				meta.BodyEmpty = true
				meta.Body = msg
			} else if code != "" || msg != "" {
				meta.BodyKnown = true
				meta.BodyEmpty = false
				if code != "" && msg != "" {
					meta.Body = code + ": " + msg
				} else if msg != "" {
					meta.Body = msg
				} else {
					meta.Body = code
				}
			}
		}
		return meta, "", true
	}
	var evalErr *evaluate.APIError
	if errors.As(err, &evalErr) && evalErr != nil {
		meta.StatusCode = evalErr.StatusCode
		meta.RetryAfter = strings.TrimSpace(evalErr.RetryAfter)
		trimmed := strings.TrimSpace(string(evalErr.Body))
		meta.BodyKnown = true
		meta.BodyEmpty = llm.IsBareStatusBody(meta.StatusCode, trimmed)
		meta.Body = trimmed
		return meta, "", true
	}
	return llm.HTTPErrorMeta{}, "", false
}

func paramHealErrorText(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	meta, extraBody, hasMeta := inspectProviderHTTPError(err)
	if extraBody != "" && !strings.Contains(msg, extraBody) {
		msg = strings.TrimSpace(msg + " " + extraBody)
	}
	if hasMeta && !meta.BodyEmpty && meta.Body != "" && !strings.Contains(msg, meta.Body) {
		msg = strings.TrimSpace(msg + " " + meta.Body)
	}
	return msg
}

func extractUnsupportedParams(err error) []string {
	if err == nil {
		return nil
	}
	msg := paramHealErrorText(err)
	if msg == "" {
		return nil
	}
	status, ok := parseParamHealHTTPStatus(err, msg)
	if !ok || (status != 400 && status != 422) {
		return nil
	}
	if !paramRejectionPhrasePattern.MatchString(msg) {
		return nil
	}

	var candidates []string
	appendCandidate := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw != "" {
			candidates = append(candidates, raw)
		}
	}

	for _, m := range jsonParamFieldPattern.FindAllStringSubmatch(msg, -1) {
		if len(m) == 2 {
			appendCandidate(m[1])
		}
	}
	for _, m := range jsonLocArrayPattern.FindAllStringSubmatch(msg, -1) {
		if len(m) == 2 {
			tokens := jsonQuotedToken.FindAllStringSubmatch(m[1], -1)
			var pathParts []string
			for _, tok := range tokens {
				if len(tok) == 2 && !strings.EqualFold(tok[1], "body") && !strings.EqualFold(tok[1], "query") && !strings.EqualFold(tok[1], "header") {
					pathParts = append(pathParts, tok[1])
				}
			}
			if len(pathParts) > 0 {
				appendCandidate(strings.Join(pathParts, "."))
			}
		}
	}
	for _, m := range bracketedParamsPattern.FindAllStringSubmatch(msg, -1) {
		if len(m) == 2 {
			for _, part := range strings.FieldsFunc(m[1], func(r rune) bool {
				return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
			}) {
				appendCandidate(part)
			}
		}
	}
	for _, pat := range []*regexp.Regexp{
		afterRejectionPhrasePattern,
		afterNotSupportPattern,
		afterExtraForbiddenPattern,
		beforeNotSupportedPattern,
		colonExtraInputsPattern,
	} {
		for _, m := range pat.FindAllStringSubmatch(msg, -1) {
			if len(m) == 2 {
				appendCandidate(m[1])
			}
		}
	}

	if len(candidates) == 0 {
		return nil
	}
	out := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, cand := range candidates {
		canon, ok := canonicalizeUnsupportedParam(cand)
		if !ok {
			continue
		}
		if _, exists := seen[canon]; exists {
			continue
		}
		seen[canon] = struct{}{}
		out = append(out, canon)
	}
	return out
}

func detectUnsupportedParam(err error) (string, bool) {
	params := extractUnsupportedParams(err)
	if len(params) == 0 {
		return "", false
	}
	return params[0], true
}

func findHealableUnsupportedParam(err error, sent map[string]struct{}, dropped map[string]struct{}) (string, bool) {
	if len(sent) == 0 {
		return "", false
	}
	for _, param := range extractUnsupportedParams(err) {
		if _, alreadyDropped := dropped[param]; alreadyDropped {
			continue
		}
		if _, wasSent := sent[param]; !wasSent {
			continue
		}
		return param, true
	}
	return "", false
}

func (c *Client) getUnsupportedStore() *unsupportedParamStore {
	if c == nil {
		return nil
	}
	if c.unsupportedStore != nil {
		return c.unsupportedStore
	}
	c.localStoreOnce.Do(func() {
		c.localUnsupportedStore = newUnsupportedParamStore()
	})
	return c.localUnsupportedStore
}

func (c *Client) cacheBaseURL() string {
	if c == nil {
		return ""
	}
	if c.baseURLKey != "" {
		return c.baseURLKey
	}
	return strings.TrimRight(strings.TrimSpace(c.endpoint), "/")
}

func (c *Client) effectiveCacheModel(reqModel string) string {
	if c == nil {
		return strings.TrimSpace(reqModel)
	}
	if strings.EqualFold(strings.TrimSpace(c.provider), "bedrock") && strings.TrimSpace(c.bedrockModelArn) != "" {
		return strings.TrimSpace(c.bedrockModelArn)
	}
	return strings.TrimSpace(firstNonEmpty(reqModel, c.model))
}

func (c *Client) unsupportedParamCacheKey(effectiveModel string) string {
	if c == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(c.provider)) + "\x00" +
		c.cacheBaseURL() + "\x00" +
		strings.TrimSpace(effectiveModel)
}

func (c *Client) snapshotUnsupportedParams(key string) map[string]struct{} {
	store := c.getUnsupportedStore()
	if store == nil || key == "" {
		return nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	src := store.byKey[key]
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(src))
	for k := range src {
		out[k] = struct{}{}
	}
	return out
}

func (c *Client) learnUnsupportedParam(key, param string) {
	store := c.getUnsupportedStore()
	if store == nil || key == "" {
		return
	}
	canon, ok := canonicalizeUnsupportedParam(param)
	if !ok {
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	set := store.byKey[key]
	if set == nil {
		set = make(map[string]struct{})
		store.byKey[key] = set
	}
	set[canon] = struct{}{}
}

func isParamDropped(dropped map[string]struct{}, names ...string) bool {
	if len(dropped) == 0 {
		return false
	}
	for _, name := range names {
		if _, ok := dropped[name]; ok {
			return true
		}
	}
	return false
}

func keysToDeleteForDropped(dropped map[string]struct{}) map[string]struct{} {
	if len(dropped) == 0 {
		return nil
	}
	del := make(map[string]struct{}, len(dropped)+6)
	for param := range dropped {
		canon, ok := canonicalizeUnsupportedParam(param)
		if !ok {
			continue
		}
		del[canon] = struct{}{}
		switch canon {
		case "reasoning", "thinking":
			for _, k := range []string{
				"reasoning", "reasoning_effort", "reasoning_budget", "reasoning_budget_tokens",
				"thinking", "thinking_config", "thinkingconfig", "budget_tokens",
				"thinking_budget", "thinkingbudget", "thinking_level", "thinkinglevel",
				"include_thoughts", "includethoughts", "output_config",
			} {
				del[k] = struct{}{}
			}
		case "reasoning_effort":
			del["thinking_level"] = struct{}{}
			del["thinkinglevel"] = struct{}{}
			del["output_config"] = struct{}{}
		case "reasoning_budget":
			del["reasoning_budget_tokens"] = struct{}{}
			del["budget_tokens"] = struct{}{}
			del["thinking_budget"] = struct{}{}
			del["thinkingbudget"] = struct{}{}
		case "cache_control":
			del["cache_point"] = struct{}{}
			del["cachepoint"] = struct{}{}
		}
	}
	return del
}

func isProtectedWireKey(lowerKey string) bool {
	switch lowerKey {
	case "model", "messages", "tools", "tool_choice", "response_format", "system", "systeminstruction", "contents", "input":
		return true
	default:
		return false
	}
}

func cloneRequestParametersWithoutDropped(params map[string]any, dropped map[string]struct{}) map[string]any {
	if params == nil {
		return nil
	}
	del := keysToDeleteForDropped(dropped)
	out := make(map[string]any, len(params))
	for k, v := range params {
		lk := strings.ToLower(strings.TrimSpace(k))
		if !isProtectedWireKey(lk) {
			if _, skip := del[lk]; skip {
				continue
			}
		}
		out[k] = v
	}
	return out
}

func deleteDroppedFromJSONMap(dst uniaiapi.JSONMap, dropped map[string]struct{}) {
	if len(dst) == 0 || len(dropped) == 0 {
		return
	}
	del := keysToDeleteForDropped(dropped)
	if len(del) == 0 {
		return
	}
	for k := range dst {
		lk := strings.ToLower(strings.TrimSpace(k))
		if isProtectedWireKey(lk) {
			continue
		}
		if _, skip := del[lk]; skip {
			delete(dst, k)
		}
	}
}

func recordSentParamsFromMapKeys[M ~map[string]any](m M, model string, sent map[string]struct{}) {
	for k := range m {
		lk := strings.ToLower(strings.TrimSpace(k))
		canon, ok := canonicalizeUnsupportedParam(lk)
		if !ok {
			continue
		}
		sent[canon] = struct{}{}
		switch canon {
		case "reasoning_effort", "reasoning_budget":
			sent["reasoning"] = struct{}{}
			sent["thinking"] = struct{}{}
		case "reasoning":
			sent["reasoning_effort"] = struct{}{}
			sent["thinking"] = struct{}{}
		case "thinking":
			sent["reasoning"] = struct{}{}
		case "prompt_cache_retention":
			if openAIModelUsesPromptCacheOptions(model) {
				sent["prompt_cache_options"] = struct{}{}
			}
		}
	}
}

func shouldDropReasoningDetailsForDropped(provider string, dropped map[string]struct{}) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai_resp", "openai_codex", "xai_oauth", "sakana":
		return isParamDropped(dropped, "reasoning", "thinking")
	case "anthropic", "gemini":
		return isParamDropped(dropped, "thinking", "reasoning")
	default:
		return false
	}
}

func recordReasoningDetailsWireParams(provider string, sent map[string]struct{}) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai_resp", "openai_codex", "xai_oauth", "sakana":
		sent["reasoning"] = struct{}{}
	case "anthropic", "gemini":
		sent["thinking"] = struct{}{}
	}
}

func providerStreamsWithStreamOptions(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openai", "azure", "deepseek", "deepseek_cn", "xai", "groq", "meta", "ark", "doubao":
		return true
	default:
		return false
	}
}
