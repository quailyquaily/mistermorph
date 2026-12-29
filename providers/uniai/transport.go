package uniai

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/llm"
)

type chatAttemptKey struct{}
type upstreamRoundTripKey struct{}

type chatAttemptState struct {
	provider    string
	upstreamCtx context.Context
	dropped     map[string]struct{}

	mu           sync.Mutex
	httpMeta     llm.HTTPErrorMeta
	hasHTTPMeta  bool
	extraBody    string
	transportErr error
	wireBody     []byte
}

func withChatAttemptState(ctx context.Context, provider string, dropped map[string]struct{}) (context.Context, context.CancelFunc, *chatAttemptState) {
	upstreamCtx, cancel := context.WithCancel(ctx)
	state := &chatAttemptState{
		provider:    provider,
		upstreamCtx: upstreamCtx,
		dropped:     cloneParamSet(dropped),
	}
	return context.WithValue(upstreamCtx, chatAttemptKey{}, state), cancel, state
}

func chatAttemptFromContext(ctx context.Context) *chatAttemptState {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(chatAttemptKey{}).(*chatAttemptState)
	return state
}

func withUpstreamRoundTrip(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, upstreamRoundTripKey{}, true)
}

func isUpstreamRoundTrip(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	active, _ := ctx.Value(upstreamRoundTripKey{}).(bool)
	return active
}

func activeChatAttemptForIntercept(ctx context.Context) *chatAttemptState {
	if isUpstreamRoundTrip(ctx) {
		return nil
	}
	return chatAttemptFromContext(ctx)
}

func cloneParamSet(src map[string]struct{}) map[string]struct{} {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(src))
	for k := range src {
		out[k] = struct{}{}
	}
	return out
}

func (s *chatAttemptState) resetAttemptOutcome(wireBody []byte) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.httpMeta = llm.HTTPErrorMeta{}
	s.hasHTTPMeta = false
	s.extraBody = ""
	s.transportErr = nil
	s.wireBody = wireBody
}

func (s *chatAttemptState) setTransportErr(err error) {
	if s == nil || err == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transportErr = err
}

func (s *chatAttemptState) getTransportErr() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transportErr
}

func (s *chatAttemptState) recordHTTPError(statusCode int, hdr http.Header, body []byte) {
	if s == nil {
		return
	}
	trimmed := strings.TrimSpace(string(body))
	isBare := llm.IsBareStatusBody(statusCode, trimmed)
	meta := llm.HTTPErrorMeta{
		StatusCode: statusCode,
		BodyKnown:  true,
		BodyEmpty:  isBare,
		Body:       trimmed,
	}
	if hdr != nil {
		meta.RetryAfter = strings.TrimSpace(hdr.Get("Retry-After"))
		meta.RetryAfterMS = strings.TrimSpace(hdr.Get("Retry-After-Ms"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.httpMeta = meta
	s.hasHTTPMeta = true
	if !isBare {
		s.extraBody = trimmed
	} else {
		s.extraBody = ""
	}
	s.transportErr = nil
}

func (s *chatAttemptState) getHTTPFailure() (llm.HTTPErrorMeta, string, bool) {
	if s == nil {
		return llm.HTTPErrorMeta{}, "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.httpMeta, s.extraBody, s.hasHTTPMeta
}

func (s *chatAttemptState) getWireBody() []byte {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wireBody
}

// uniaiRoundTripper is the transport of the http.Client each Client hands to uniai
// (uniai.Config.HTTPClient). It is stateless and resolves http.DefaultTransport on every round
// trip, so nothing process-wide is changed and a later replacement of http.DefaultTransport (the
// macOS system proxy, a test transport) is picked up.
//
// A request of an active Chat attempt goes through executeAttemptRoundTrip. A WebSocket upgrade
// goes over an HTTP/1.1-only copy of the default transport. Every other request goes to the
// default transport as it is.
type uniaiRoundTripper struct{}

func (*uniaiRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := http.DefaultTransport
	if base == nil {
		return nil, errors.New("uniai: http.DefaultTransport is nil")
	}
	if state := activeChatAttemptForIntercept(req.Context()); state != nil {
		resp, err := executeAttemptRoundTrip(req, state, base)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && resp.Body != nil {
			resp.Body = &attemptBody{ReadCloser: resp.Body, state: state}
		}
		return resp, nil
	}
	if httpTr, ok := base.(*http.Transport); ok && httpTr != nil && isWebSocketUpgrade(req) {
		cloned := http1OnlyTransport(httpTr)
		// The upgraded connection belongs to the response body; only spare ones are closed.
		defer cloned.CloseIdleConnections()
		return cloned.RoundTrip(req)
	}
	return base.RoundTrip(req)
}

// attemptBody records a streaming Chat response that broke off mid-body on its attempt.
type attemptBody struct {
	io.ReadCloser
	state *chatAttemptState
}

func (b *attemptBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		b.state.setTransportErr(err)
	}
	return n, err
}

func isWebSocketUpgrade(req *http.Request) bool {
	if req == nil || !strings.EqualFold(strings.TrimSpace(req.Header.Get("Upgrade")), "websocket") {
		return false
	}
	for _, value := range req.Header.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

// http1OnlyTransport returns a copy of tr that never negotiates HTTP/2: a WebSocket handshake
// (RFC 6455) is an HTTP/1.1 Upgrade, which an h2 connection refuses with "http2: invalid Upgrade
// request header". uniai makes such a copy itself only when the client's transport is an
// *http.Transport, which uniaiRoundTripper is not. tr is left as it is.
func http1OnlyTransport(tr *http.Transport) *http.Transport {
	cloned := tr.Clone()
	cloned.ForceAttemptHTTP2 = false
	cloned.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	cloned.Protocols = &protocols
	if cloned.TLSClientConfig != nil {
		// Clone() already copied the TLS config; copy again so the edit never depends on that.
		cloned.TLSClientConfig = cloned.TLSClientConfig.Clone()
		nextProtos := make([]string, 0, len(cloned.TLSClientConfig.NextProtos))
		for _, proto := range cloned.TLSClientConfig.NextProtos {
			if !strings.EqualFold(strings.TrimSpace(proto), "h2") {
				nextProtos = append(nextProtos, proto)
			}
		}
		if len(nextProtos) == 0 {
			nextProtos = []string{"http/1.1"}
		}
		cloned.TLSClientConfig.NextProtos = nextProtos
	}
	return cloned
}

func executeAttemptRoundTrip(inReq *http.Request, state *chatAttemptState, rt http.RoundTripper) (*http.Response, error) {
	var bodyBytes []byte
	if inReq.Body != nil && inReq.Body != http.NoBody {
		var readErr error
		bodyBytes, readErr = io.ReadAll(inReq.Body)
		_ = inReq.Body.Close()
		if readErr != nil {
			state.setTransportErr(readErr)
			return nil, readErr
		}
	}

	if len(state.dropped) > 0 && len(bodyBytes) > 0 && isJSONWirePayload(inReq.Header.Get("Content-Type"), bodyBytes) {
		bodyBytes = stripDroppedParamsFromWireJSON(bodyBytes, state.dropped)
	}
	state.resetAttemptOutcome(bodyBytes)

	outCtx := withUpstreamRoundTrip(state.upstreamCtx)
	outURL := *inReq.URL
	outReq, err := http.NewRequestWithContext(outCtx, inReq.Method, outURL.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		state.setTransportErr(err)
		return nil, err
	}
	outReq.Header = inReq.Header.Clone()
	outReq.Header.Del("Proxy-Connection")
	outReq.ContentLength = int64(len(bodyBytes))
	if inReq.Host != "" {
		outReq.Host = inReq.Host
	}

	resp, err := rt.RoundTrip(outReq)
	if err != nil {
		state.setTransportErr(err)
		return nil, err
	}

	if resp.StatusCode >= 400 {
		var errBody []byte
		if resp.Body != nil {
			var readErr error
			errBody, readErr = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil {
				state.setTransportErr(readErr)
				return nil, readErr
			}
		}
		state.recordHTTPError(resp.StatusCode, resp.Header, errBody)

		hdr := resp.Header.Clone()
		if hdr == nil {
			hdr = make(http.Header)
		}
		hdr.Del("Content-Encoding")
		hdr.Del("Transfer-Encoding")
		hdr.Set("Content-Length", strconv.Itoa(len(errBody)))
		// Neutralize internal SDK retry loops (such as openai-go's 429/5xx retry loop) so outer
		// llmutil classification, Retry-After handling, failover, and MaxRetries govern attempts.
		hdr.Set("X-Should-Retry", "false")

		respCopy := *resp
		respCopy.Header = hdr
		respCopy.Body = io.NopCloser(bytes.NewReader(errBody))
		respCopy.ContentLength = int64(len(errBody))
		respCopy.TransferEncoding = nil
		return &respCopy, nil
	}

	return resp, nil
}

func isJSONWirePayload(contentType string, body []byte) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.Contains(ct, "json") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// stripDroppedParamsFromWireJSON enforces healed optional-parameter drops on the final serialized
// JSON request body so provider/SDK model overlays (for example uniai re-injecting
// prompt_cache_retention="24h" on GPT-5.5 whenever prompt_cache_key is present) cannot resend a
// rejected optional field while keeping core and remaining fields intact.
func stripDroppedParamsFromWireJSON(body []byte, dropped map[string]struct{}) []byte {
	if len(body) == 0 || len(dropped) == 0 {
		return body
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil || root == nil {
		return body
	}

	changed := false
	delTop := keysToDeleteForDropped(dropped)
	for k := range root {
		lk := strings.ToLower(strings.TrimSpace(k))
		if isProtectedWireKey(lk) {
			continue
		}
		if _, skip := delTop[lk]; skip {
			delete(root, k)
			changed = true
		}
	}

	// Responses API nests verbosity under text.verbosity alongside text.format.
	if isParamDropped(dropped, "verbosity") {
		if textMap, ok := root["text"].(map[string]any); ok {
			if _, exists := textMap["verbosity"]; exists {
				delete(textMap, "verbosity")
				if len(textMap) == 0 {
					delete(root, "text")
				}
				changed = true
			}
		}
	}

	// Anthropic parallel-tool toggle lives on tool_choice.disable_parallel_tool_use.
	if isParamDropped(dropped, "parallel_tool_calls") {
		if tcMap, ok := root["tool_choice"].(map[string]any); ok {
			if _, exists := tcMap["disable_parallel_tool_use"]; exists {
				delete(tcMap, "disable_parallel_tool_use")
				changed = true
			}
		}
	}

	// Anthropic reasoning budget lives on thinking.budget_tokens.
	if isParamDropped(dropped, "reasoning_budget") && !isParamDropped(dropped, "thinking", "reasoning") {
		if thinkMap, ok := root["thinking"].(map[string]any); ok {
			if _, exists := thinkMap["budget_tokens"]; exists {
				delete(thinkMap, "budget_tokens")
				changed = true
			}
		}
	}

	// Gemini reasoning controls live under generationConfig.thinkingConfig.
	if genMap, ok := root["generationConfig"].(map[string]any); ok {
		if isParamDropped(dropped, "thinking", "reasoning") {
			if _, exists := genMap["thinkingConfig"]; exists {
				delete(genMap, "thinkingConfig")
				if len(genMap) == 0 {
					delete(root, "generationConfig")
				}
				changed = true
			}
		} else if thinkCfg, ok := genMap["thinkingConfig"].(map[string]any); ok {
			if isParamDropped(dropped, "reasoning_effort") {
				if _, exists := thinkCfg["thinkingLevel"]; exists {
					delete(thinkCfg, "thinkingLevel")
					changed = true
				}
			}
			if isParamDropped(dropped, "reasoning_budget") {
				if _, exists := thinkCfg["thinkingBudget"]; exists {
					delete(thinkCfg, "thinkingBudget")
					changed = true
				}
			}
			if len(thinkCfg) == 0 {
				delete(genMap, "thinkingConfig")
				if len(genMap) == 0 {
					delete(root, "generationConfig")
				}
				changed = true
			}
		}
	}

	// Strip cache markers only from request/message/part/tool envelopes without descending into
	// tool JSON schemas (input_schema / parameters / functionDeclarations) or tool call inputs.
	stripCacheMarkers := isParamDropped(dropped, "cache_control")
	stripPromptBreakpoints := stripCacheMarkers || isParamDropped(dropped, "prompt_cache_options")
	if stripCacheMarkers || stripPromptBreakpoints {
		if stripScopedRequestCacheMarkers(root, stripCacheMarkers, stripPromptBreakpoints) {
			changed = true
		}
	}

	if !changed {
		return body
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(root); err != nil {
		return body
	}
	return bytes.TrimRight(out.Bytes(), "\n")
}

func deleteCacheMarkersOnMap(m map[string]any, stripCacheControl, stripBreakpoints bool) bool {
	if len(m) == 0 {
		return false
	}
	changed := false
	if stripCacheControl {
		for _, k := range []string{"cache_control", "cache_point", "cachePoint"} {
			if _, exists := m[k]; exists {
				delete(m, k)
				changed = true
			}
		}
	}
	if stripBreakpoints {
		if _, exists := m["prompt_cache_breakpoint"]; exists {
			delete(m, "prompt_cache_breakpoint")
			changed = true
		}
	}
	return changed
}

func detectCacheMarkersOnMap(m map[string]any) (hasCacheControl bool, hasBreakpoint bool) {
	if len(m) == 0 {
		return false, false
	}
	for _, k := range []string{"cache_control", "cache_point", "cachePoint"} {
		if _, exists := m[k]; exists {
			hasCacheControl = true
		}
	}
	if _, exists := m["prompt_cache_breakpoint"]; exists {
		hasBreakpoint = true
	}
	return hasCacheControl, hasBreakpoint
}

func visitScopedCacheMarkerMaps(root map[string]any, fn func(map[string]any)) {
	if len(root) == 0 || fn == nil {
		return
	}
	if sysBlocks, ok := root["system"].([]any); ok {
		for _, item := range sysBlocks {
			if block, ok := item.(map[string]any); ok {
				fn(block)
			}
		}
	}
	if msgs, ok := root["messages"].([]any); ok {
		for _, item := range msgs {
			msg, ok := item.(map[string]any)
			if !ok {
				continue
			}
			fn(msg)
			parts, ok := msg["content"].([]any)
			if !ok {
				continue
			}
			for _, rawPart := range parts {
				part, ok := rawPart.(map[string]any)
				if !ok {
					continue
				}
				fn(part)
				if partType, _ := part["type"].(string); strings.EqualFold(strings.TrimSpace(partType), "tool_result") {
					if subParts, ok := part["content"].([]any); ok {
						for _, rawSub := range subParts {
							if subPart, ok := rawSub.(map[string]any); ok {
								fn(subPart)
							}
						}
					}
				}
			}
		}
	}
	if inputs, ok := root["input"].([]any); ok {
		for _, item := range inputs {
			inItem, ok := item.(map[string]any)
			if !ok {
				continue
			}
			fn(inItem)
			if parts, ok := inItem["content"].([]any); ok {
				for _, rawPart := range parts {
					if part, ok := rawPart.(map[string]any); ok {
						fn(part)
					}
				}
			}
		}
	}
	if tools, ok := root["tools"].([]any); ok {
		for _, item := range tools {
			if tool, ok := item.(map[string]any); ok {
				fn(tool)
			}
		}
	}
}

func stripScopedRequestCacheMarkers(root map[string]any, stripCacheControl, stripBreakpoints bool) bool {
	changed := false
	visitScopedCacheMarkerMaps(root, func(m map[string]any) {
		if deleteCacheMarkersOnMap(m, stripCacheControl, stripBreakpoints) {
			changed = true
		}
	})
	return changed
}

func detectScopedRequestCacheMarkers(root map[string]any) (hasCacheControl bool, hasBreakpoint bool) {
	visitScopedCacheMarkerMaps(root, func(m map[string]any) {
		cc, bp := detectCacheMarkersOnMap(m)
		hasCacheControl = hasCacheControl || cc
		hasBreakpoint = hasBreakpoint || bp
	})
	return hasCacheControl, hasBreakpoint
}

func recordWireSentParamsFromBody(model string, body []byte, sent map[string]struct{}) {
	if len(body) == 0 || sent == nil {
		return
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return
	}
	recordSentParamsFromMapKeys(root, model, sent)
	if textMap, ok := root["text"].(map[string]any); ok {
		if _, hasVerbosity := textMap["verbosity"]; hasVerbosity {
			sent["verbosity"] = struct{}{}
		}
	}
	if genMap, ok := root["generationConfig"].(map[string]any); ok {
		if thinkCfg, ok := genMap["thinkingConfig"].(map[string]any); ok && len(thinkCfg) > 0 {
			sent["thinking"] = struct{}{}
			sent["reasoning"] = struct{}{}
			if _, ok := thinkCfg["thinkingLevel"]; ok {
				sent["reasoning_effort"] = struct{}{}
			}
			if _, ok := thinkCfg["thinkingBudget"]; ok {
				sent["reasoning_budget"] = struct{}{}
			}
		}
	}
	hasCC, hasBP := detectScopedRequestCacheMarkers(root)
	if hasCC || hasBP {
		sent["cache_control"] = struct{}{}
	}
	if hasBP && openAIModelUsesPromptCacheOptions(model) {
		sent["prompt_cache_options"] = struct{}{}
	}
}
