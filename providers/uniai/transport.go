package uniai

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/llm"
)

type chatAttemptKey struct{}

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

var (
	transportHookMu      sync.Mutex
	hookedStdTransport   *http.Transport
	upstreamStdTransport *http.Transport
)

func init() {
	prepareTransportForChat()
}

// prepareTransportForChat ensures http.DefaultTransport routes active providers/uniai Chat
// attempts through executeAttemptRoundTrip while preserving *http.Transport as the concrete type
// of http.DefaultTransport whenever the stdlib transport is installed.
func prepareTransportForChat() {
	transportHookMu.Lock()
	defer transportHookMu.Unlock()
	switch dt := http.DefaultTransport.(type) {
	case *http.Transport:
		if dt != nil && dt != hookedStdTransport {
			installOnStdTransportLocked(dt)
		}
	case *uniaiDirectRoundTripper:
	default:
		if dt != nil {
			http.DefaultTransport = &uniaiDirectRoundTripper{next: dt}
		}
	}
}

func installOnStdTransportLocked(dt *http.Transport) {
	upstream := dt.Clone()
	origProxy := dt.Proxy
	origDialContext := dt.DialContext
	origDialTLSContext := dt.DialTLSContext

	hooked := dt.Clone()
	hooked.Proxy = func(req *http.Request) (*url.URL, error) {
		if req != nil && chatAttemptFromContext(req.Context()) != nil {
			if req.URL != nil && strings.EqualFold(req.URL.Scheme, "http") {
				return &url.URL{Scheme: "http", Host: "uniai-intercept.invalid"}, nil
			}
			return nil, nil
		}
		if origProxy != nil {
			return origProxy(req)
		}
		return nil, nil
	}
	hooked.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if state := chatAttemptFromContext(ctx); state != nil {
			return dialAttemptPipe(state, upstream, "http", addr), nil
		}
		if origDialContext != nil {
			return origDialContext(ctx, network, addr)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	hooked.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if state := chatAttemptFromContext(ctx); state != nil {
			return dialAttemptPipe(state, upstream, "https", addr), nil
		}
		if origDialTLSContext != nil {
			return origDialTLSContext(ctx, network, addr)
		}
		return dialStandardTLS(ctx, network, addr, origDialContext, upstream)
	}

	upstreamStdTransport = upstream
	hookedStdTransport = hooked
	http.DefaultTransport = hooked
}

func dialStandardTLS(
	ctx context.Context,
	network, addr string,
	origDialContext func(context.Context, string, string) (net.Conn, error),
	upstream *http.Transport,
) (net.Conn, error) {
	var rawConn net.Conn
	var err error
	if origDialContext != nil {
		rawConn, err = origDialContext(ctx, network, addr)
	} else {
		var d net.Dialer
		rawConn, err = d.DialContext(ctx, network, addr)
	}
	if err != nil {
		return nil, err
	}
	var tlsCfg *tls.Config
	if upstream != nil && upstream.TLSClientConfig != nil {
		tlsCfg = upstream.TLSClientConfig.Clone()
	} else {
		tlsCfg = &tls.Config{}
	}
	if tlsCfg.ServerName == "" {
		host := addr
		if h, _, splitErr := net.SplitHostPort(addr); splitErr == nil {
			host = h
		}
		tlsCfg.ServerName = host
	}
	if len(tlsCfg.NextProtos) == 0 {
		tlsCfg.NextProtos = []string{"h2", "http/1.1"}
	}
	tlsConn := tls.Client(rawConn, tlsCfg)
	handshakeCtx := ctx
	if upstream != nil && upstream.TLSHandshakeTimeout > 0 {
		var cancel context.CancelFunc
		handshakeCtx, cancel = context.WithTimeout(ctx, upstream.TLSHandshakeTimeout)
		defer cancel()
	}
	if err := tlsConn.HandshakeContext(handshakeCtx); err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	return tlsConn, nil
}

type uniaiDirectRoundTripper struct {
	next http.RoundTripper
}

func (r *uniaiDirectRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	target := r.resolveNext()
	if state := chatAttemptFromContext(req.Context()); state != nil {
		return executeAttemptRoundTrip(req, state, target)
	}
	return target.RoundTrip(req)
}

func (r *uniaiDirectRoundTripper) resolveNext() http.RoundTripper {
	if r != nil && r.next != nil {
		return r.next
	}
	transportHookMu.Lock()
	defer transportHookMu.Unlock()
	switch dt := http.DefaultTransport.(type) {
	case *http.Transport:
		if dt != hookedStdTransport && dt != nil {
			installOnStdTransportLocked(dt)
		}
		if upstreamStdTransport != nil {
			return upstreamStdTransport
		}
		return dt
	case *uniaiDirectRoundTripper:
		if dt.next != nil {
			return dt.next
		}
	}
	return http.DefaultTransport
}

func dialAttemptPipe(state *chatAttemptState, rt http.RoundTripper, defaultScheme, dialAddr string) net.Conn {
	clientConn, serverConn := net.Pipe()
	go serveAttemptPipeConn(serverConn, state, rt, defaultScheme, dialAddr)
	return clientConn
}

func serveAttemptPipeConn(serverConn net.Conn, state *chatAttemptState, rt http.RoundTripper, defaultScheme, dialAddr string) {
	defer serverConn.Close()

	stopWatch := make(chan struct{})
	defer close(stopWatch)
	if state != nil && state.upstreamCtx != nil {
		go func() {
			select {
			case <-state.upstreamCtx.Done():
				_ = serverConn.Close()
			case <-stopWatch:
			}
		}()
	}

	br := bufio.NewReader(serverConn)
	inReq, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	if strings.EqualFold(inReq.Header.Get("Expect"), "100-continue") {
		_, _ = io.WriteString(serverConn, "HTTP/1.1 100 Continue\r\n\r\n")
		inReq.Header.Del("Expect")
	}
	if inReq.URL.Scheme == "" {
		inReq.URL.Scheme = defaultScheme
	}
	if inReq.URL.Host == "" {
		inReq.URL.Host = firstNonEmpty(inReq.Host, dialAddr)
	}
	// Preserve explicit User-Agent suppression (Header["User-Agent"] = {""}): if the inner
	// HTTP client wrote no User-Agent header at all, prevent outReq from re-adding Go's default.
	if _, hasUA := inReq.Header["User-Agent"]; !hasUA {
		inReq.Header.Set("User-Agent", "")
	}
	// If the inner transport added a default Accept-Encoding: gzip header, clear it so the
	// real upstream transport manages compression and transparent decompression for 2xx and 4xx/5xx.
	if strings.EqualFold(strings.TrimSpace(inReq.Header.Get("Accept-Encoding")), "gzip") {
		inReq.Header.Del("Accept-Encoding")
	}

	resp, err := executeAttemptRoundTrip(inReq, state, rt)
	if err != nil {
		_, _ = io.WriteString(serverConn, "HTTP/1.1 502 Bad Gateway\r\nX-Should-Retry: false\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		resp.Proto = "HTTP/1.1"
		resp.ProtoMajor = 1
		resp.ProtoMinor = 1
		resp.Close = true
		resp.Header.Set("Connection", "close")
		_ = resp.Write(serverConn)
		return
	}

	statusText := http.StatusText(resp.StatusCode)
	if statusText == "" {
		statusText = "OK"
	}
	hdr := resp.Header.Clone()
	hdr.Del("Content-Length")
	hdr.Del("Transfer-Encoding")
	hdr.Set("Transfer-Encoding", "chunked")
	hdr.Set("Connection", "close")

	var headBuf bytes.Buffer
	fmt.Fprintf(&headBuf, "HTTP/1.1 %d %s\r\n", resp.StatusCode, statusText)
	_ = hdr.Write(&headBuf)
	headBuf.WriteString("\r\n")
	if _, werr := serverConn.Write(headBuf.Bytes()); werr != nil {
		return
	}

	cw := httputil.NewChunkedWriter(serverConn)
	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := cw.Write(buf[:n]); werr != nil {
				return
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				_ = cw.Close()
				_, _ = io.WriteString(serverConn, "\r\n")
			} else {
				state.setTransportErr(rerr)
			}
			return
		}
	}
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

	outCtx := state.upstreamCtx
	if outCtx == nil {
		outCtx = context.Background()
	}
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

	// Strip nested cache markers inside message/system/tool/input parts without removing any
	// message, content block, or tool definition.
	stripCacheMarkers := isParamDropped(dropped, "cache_control")
	stripPromptBreakpoints := stripCacheMarkers || isParamDropped(dropped, "prompt_cache_options")
	if stripCacheMarkers || stripPromptBreakpoints {
		for _, containerKey := range []string{"system", "messages", "tools", "input"} {
			if val, exists := root[containerKey]; exists {
				if stripNestedCacheMarkers(val, stripCacheMarkers, stripPromptBreakpoints) {
					changed = true
				}
			}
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

func stripNestedCacheMarkers(node any, stripCacheControl, stripBreakpoints bool) bool {
	changed := false
	switch v := node.(type) {
	case []any:
		for _, item := range v {
			if stripNestedCacheMarkers(item, stripCacheControl, stripBreakpoints) {
				changed = true
			}
		}
	case map[string]any:
		if stripCacheControl {
			for _, k := range []string{"cache_control", "cache_point", "cachePoint"} {
				if _, exists := v[k]; exists {
					delete(v, k)
					changed = true
				}
			}
		}
		if stripBreakpoints {
			if _, exists := v["prompt_cache_breakpoint"]; exists {
				delete(v, "prompt_cache_breakpoint")
				changed = true
			}
		}
		for _, child := range v {
			if stripNestedCacheMarkers(child, stripCacheControl, stripBreakpoints) {
				changed = true
			}
		}
	}
	return changed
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
	for _, containerKey := range []string{"system", "messages", "tools", "input"} {
		if val, exists := root[containerKey]; exists {
			hasCC, hasBP := detectNestedCacheMarkers(val)
			if hasCC || hasBP {
				sent["cache_control"] = struct{}{}
			}
			if hasBP && openAIModelUsesPromptCacheOptions(model) {
				sent["prompt_cache_options"] = struct{}{}
			}
		}
	}
}

func detectNestedCacheMarkers(node any) (hasCacheControl bool, hasBreakpoint bool) {
	switch v := node.(type) {
	case []any:
		for _, item := range v {
			cc, bp := detectNestedCacheMarkers(item)
			hasCacheControl = hasCacheControl || cc
			hasBreakpoint = hasBreakpoint || bp
		}
	case map[string]any:
		for _, k := range []string{"cache_control", "cache_point", "cachePoint"} {
			if _, exists := v[k]; exists {
				hasCacheControl = true
			}
		}
		if _, exists := v["prompt_cache_breakpoint"]; exists {
			hasBreakpoint = true
		}
		for _, child := range v {
			cc, bp := detectNestedCacheMarkers(child)
			hasCacheControl = hasCacheControl || cc
			hasBreakpoint = hasBreakpoint || bp
		}
	}
	return hasCacheControl, hasBreakpoint
}
