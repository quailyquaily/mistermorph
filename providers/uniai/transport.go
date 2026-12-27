package uniai

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsretry "github.com/aws/aws-sdk-go-v2/aws/retry"
	smithyhttp "github.com/aws/smithy-go/transport/http"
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

var activeBedrockChatAttempts atomic.Int64

func withChatAttemptState(ctx context.Context, provider string, dropped map[string]struct{}) (context.Context, context.CancelFunc, *chatAttemptState) {
	upstreamCtx, cancel := context.WithCancel(ctx)
	isBedrock := strings.EqualFold(strings.TrimSpace(provider), "bedrock")
	if isBedrock {
		activeBedrockChatAttempts.Add(1)
	}
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			if isBedrock {
				activeBedrockChatAttempts.Add(-1)
			}
			cancel()
		})
	}
	state := &chatAttemptState{
		provider:    provider,
		upstreamCtx: upstreamCtx,
		dropped:     cloneParamSet(dropped),
	}
	return context.WithValue(upstreamCtx, chatAttemptKey{}, state), release, state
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

var (
	transportHookMu           sync.Mutex
	hookedStdTransport        *http.Transport
	bedrockRetryHookInstalled bool
)

func init() {
	prepareTransportForChat()
}

// prepareTransportForChat ensures http.DefaultTransport routes active providers/uniai Chat
// attempts through executeAttemptRoundTrip on every request (including reused HTTP/1.1 keep-alive
// and HTTP/2 TLS connections) while preserving *http.Transport as the concrete type of
// http.DefaultTransport whenever the stdlib transport is installed, and ensures Bedrock AWS SDK
// clients constructed by uniai execute a single attempt per outer Chat call.
func prepareTransportForChat() {
	transportHookMu.Lock()
	defer transportHookMu.Unlock()
	prepareBedrockSingleAttemptRetryerLocked()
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

func prepareBedrockSingleAttemptRetryerLocked() {
	if bedrockRetryHookInstalled {
		return
	}
	awsretry.DefaultRetryables = append(
		[]awsretry.IsErrorRetryable{uniaiBedrockSingleAttemptRetryable{}},
		awsretry.DefaultRetryables...,
	)
	bedrockRetryHookInstalled = true
}

type uniaiBedrockSingleAttemptRetryable struct{}

func (uniaiBedrockSingleAttemptRetryable) IsErrorRetryable(err error) aws.Ternary {
	if err == nil {
		return aws.UnknownTernary
	}
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) &&
		respErr != nil &&
		respErr.Response != nil &&
		respErr.Response.Response != nil &&
		respErr.Response.Request != nil {
		if chatAttemptFromContext(respErr.Response.Request.Context()) != nil {
			return aws.FalseTernary
		}
	}
	if activeBedrockChatAttempts.Load() > 0 {
		var sendErr *smithyhttp.RequestSendError
		var urlErr *url.Error
		if errors.As(err, &sendErr) && errors.As(err, &urlErr) && urlErr != nil && isBedrockInvokeURL(urlErr.URL) {
			return aws.FalseTernary
		}
	}
	return aws.UnknownTernary
}

func isBedrockInvokeURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed == nil {
		return false
	}
	p := strings.ToLower(parsed.Path)
	return strings.Contains(p, "/model/") &&
		(strings.HasSuffix(p, "/invoke") || strings.HasSuffix(p, "/invoke-with-response-stream"))
}

func stdTransportAllowsHTTP2(dt *http.Transport) bool {
	if dt == nil {
		return false
	}
	if dt.Protocols != nil {
		return dt.Protocols.HTTP2()
	}
	if dt.TLSNextProto != nil {
		return dt.TLSNextProto["h2"] != nil
	}
	if dt.ForceAttemptHTTP2 {
		return true
	}
	return dt.TLSClientConfig == nil &&
		dt.Dial == nil &&
		dt.DialContext == nil &&
		dt.DialTLS == nil &&
		dt.DialTLSContext == nil
}

func installOnStdTransportLocked(dt *http.Transport) {
	origProxy := dt.Proxy
	origDialContext := dt.DialContext
	origDial := dt.Dial
	origDialTLSContext := dt.DialTLSContext
	origDialTLS := dt.DialTLS
	allowsHTTP2 := stdTransportAllowsHTTP2(dt)

	hooked := dt.Clone()
	if allowsHTTP2 && hooked.Protocols == nil && hooked.TLSNextProto == nil {
		hooked.ForceAttemptHTTP2 = true
	}
	hooked.Proxy = func(req *http.Request) (*url.URL, error) {
		if req != nil && activeChatAttemptForIntercept(req.Context()) != nil {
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
		if state := activeChatAttemptForIntercept(ctx); state != nil {
			return dialAttemptPipe(state, hooked, "http", addr), nil
		}
		if origDialContext != nil {
			return origDialContext(ctx, network, addr)
		}
		if origDial != nil {
			return origDial(network, addr)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	hooked.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if state := activeChatAttemptForIntercept(ctx); state != nil {
			return dialAttemptPipe(state, hooked, "https", addr), nil
		}
		if origDialTLSContext != nil {
			return origDialTLSContext(ctx, network, addr)
		}
		if origDialTLS != nil {
			return origDialTLS(network, addr)
		}
		return dialStandardTLS(ctx, network, addr, origDialContext, origDial, hooked, allowsHTTP2)
	}

	// Register per-request protocol hooks before triggering nextProtoOnce via Clone(): alt is a
	// pointer (*uniaiAltRoundTripper), so onceSetNextProtoDefaults still initializes bundled
	// h2Transport while keeping alt as the primary per-request RoundTripper for http and https.
	alt := &uniaiAltRoundTripper{transport: hooked}
	hooked.RegisterProtocol("http", alt)
	hooked.RegisterProtocol("https", alt)
	_ = hooked.Clone()

	hookedStdTransport = hooked
	http.DefaultTransport = hooked
}

type uniaiAltRoundTripper struct {
	transport *http.Transport
}

func (a *uniaiAltRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if state := activeChatAttemptForIntercept(req.Context()); state != nil {
		return executeAttemptRoundTrip(req, state, a.transport)
	}
	return nil, http.ErrSkipAltProtocol
}

func dialStandardTLS(
	ctx context.Context,
	network, addr string,
	origDialContext func(context.Context, string, string) (net.Conn, error),
	origDial func(string, string) (net.Conn, error),
	transport *http.Transport,
	allowsHTTP2 bool,
) (net.Conn, error) {
	var rawConn net.Conn
	var err error
	switch {
	case origDialContext != nil:
		rawConn, err = origDialContext(ctx, network, addr)
	case origDial != nil:
		rawConn, err = origDial(network, addr)
	default:
		var d net.Dialer
		rawConn, err = d.DialContext(ctx, network, addr)
	}
	if err != nil {
		return nil, err
	}
	var tlsCfg *tls.Config
	if transport != nil && transport.TLSClientConfig != nil {
		tlsCfg = transport.TLSClientConfig.Clone()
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
		if allowsHTTP2 {
			tlsCfg.NextProtos = []string{"h2", "http/1.1"}
		} else {
			tlsCfg.NextProtos = []string{"http/1.1"}
		}
	}
	tlsConn := tls.Client(rawConn, tlsCfg)
	handshakeCtx := ctx
	if transport != nil && transport.TLSHandshakeTimeout > 0 {
		var cancel context.CancelFunc
		handshakeCtx, cancel = context.WithTimeout(ctx, transport.TLSHandshakeTimeout)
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
	if state := activeChatAttemptForIntercept(req.Context()); state != nil {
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
		if hookedStdTransport != nil {
			return hookedStdTransport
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
