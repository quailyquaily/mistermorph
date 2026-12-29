package uniai

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	awsretry "github.com/aws/aws-sdk-go-v2/aws/retry"
	smithy "github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/gorilla/websocket"
	"github.com/quailyquaily/mistermorph/llm"
)

// useDefaultTransport makes rt the process's default transport for the test. The tests of this
// package do not run in parallel.
func useDefaultTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	previous := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = previous })
}

// redirectTransport returns an *http.Transport that sends every request, whatever its host, to
// srv. It carries no dial hooks for TLS, so a test can tell if one was added.
func redirectTransport(t *testing.T, srv *httptest.Server) *http.Transport {
	t.Helper()
	addr := srv.Listener.Addr().String()
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		ForceAttemptHTTP2: true,
	}
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}

const chatCompletionJSON = `{"id":"c1","object":"chat.completion","model":"gpt-5.2","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

func newBedrockTestClient(t *testing.T) *Client {
	t.Helper()
	client, err := New(Config{
		Provider:           "bedrock",
		Model:              "anthropic.claude-sonnet-4-5",
		AwsKey:             "AKIATEST",
		AwsSecret:          "secret",
		AwsRegion:          "us-east-1",
		AwsBedrockModelArn: "arn:aws:bedrock:us-east-1::foundation-model/anthropic.claude-sonnet-4-5",
	})
	if err != nil {
		t.Fatalf("New(bedrock) error = %v", err)
	}
	return client
}

func throttledBedrock(calls *atomic.Int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Amzn-Errortype", "ThrottlingException")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"message":"Too many requests"}`)
	})
}

// Importing the package, New and Chat (Bedrock too) leave the process's HTTP transport and the
// AWS SDK's retry rules as they were.
func TestClientLeavesProcessGlobalsAlone(t *testing.T) {
	// What importing the package left behind (other tests put back what they replace).
	if std, ok := http.DefaultTransport.(*http.Transport); !ok {
		t.Fatalf("http.DefaultTransport is %T after import, want *http.Transport", http.DefaultTransport)
	} else if std.DialTLSContext != nil || std.DialTLS != nil {
		t.Fatal("http.DefaultTransport has a TLS dial hook after import")
	}
	for _, r := range awsretry.DefaultRetryables {
		if rt := reflect.TypeOf(r); rt != nil && strings.Contains(rt.String(), "uniai") {
			t.Fatalf("awsretry.DefaultRetryables holds %s", rt)
		}
	}

	var chatCalls, bedrockCalls atomic.Int64
	throttled := throttledBedrock(&bedrockCalls)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/model/") {
			throttled.ServeHTTP(w, r)
			return
		}
		chatCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, chatCompletionJSON)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)

	tr := redirectTransport(t, srv)
	useDefaultTransport(t, tr)
	wantRetryables := len(awsretry.DefaultRetryables)
	check := func(step string) {
		t.Helper()
		if http.DefaultTransport != http.RoundTripper(tr) {
			t.Fatalf("%s: http.DefaultTransport was replaced by %T", step, http.DefaultTransport)
		}
		if tr.DialTLSContext != nil || tr.DialTLS != nil {
			t.Fatalf("%s: http.DefaultTransport got a TLS dial hook", step)
		}
		if got := len(awsretry.DefaultRetryables); got != wantRetryables {
			t.Fatalf("%s: len(awsretry.DefaultRetryables) = %d, want %d", step, got, wantRetryables)
		}
	}

	openaiClient, err := New(Config{Provider: "openai", Endpoint: srv.URL, APIKey: "test-key", Model: "gpt-5.2"})
	if err != nil {
		t.Fatalf("New(openai) error = %v", err)
	}
	check("New(openai)")
	res, err := openaiClient.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}})
	if err != nil || res.Text != "ok" {
		t.Fatalf("Chat(openai) res=%+v err=%v", res, err)
	}
	check("Chat(openai)")

	bedrockClient := newBedrockTestClient(t)
	check("New(bedrock)")
	if _, err := bedrockClient.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}}); err == nil {
		t.Fatal("Chat(bedrock) error = nil, want the throttling error")
	}
	check("Chat(bedrock)")
	if chatCalls.Load() != 1 || bedrockCalls.Load() != 1 {
		t.Fatalf("requests: openai=%d bedrock=%d, want 1 and 1", chatCalls.Load(), bedrockCalls.Load())
	}
}

// A throttled Bedrock Chat is one request (the outer loop owns retries), while the AWS SDK's
// own retry rules still apply to every other AWS client in the process.
func TestBedrockChatSingleAttemptKeepsOtherAWSClientRetries(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewTLSServer(throttledBedrock(&calls))
	t.Cleanup(srv.Close)
	useDefaultTransport(t, redirectTransport(t, srv))

	client := newBedrockTestClient(t)
	_, err := client.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatal("Chat() error = nil, want the throttling error")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1 (err=%v)", got, err)
	}
	if !strings.Contains(err.Error(), "Too many requests") {
		t.Fatalf("Chat() error = %v, want the upstream message", err)
	}

	standard := awsretry.NewStandard()
	throttle := func(ctx context.Context, rawURL string) error {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, nil)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		return &smithyhttp.ResponseError{
			Response: &smithyhttp.Response{Response: &http.Response{StatusCode: http.StatusTooManyRequests, Request: req}},
			Err:      &smithy.GenericAPIError{Code: "ThrottlingException", Message: "Rate exceeded"},
		}
	}
	if !standard.IsErrorRetryable(throttle(context.Background(), "https://secretsmanager.us-east-1.amazonaws.com/")) {
		t.Fatal("a ThrottlingException of another AWS client is no longer retryable")
	}
	// Nothing global looks at the Chat attempt any more: single attempts come from the Bedrock
	// client's own retryer.
	attemptCtx, release, _ := withChatAttemptState(context.Background(), "bedrock", nil)
	defer release()
	if !standard.IsErrorRetryable(throttle(attemptCtx, "https://bedrock-runtime.us-east-1.amazonaws.com/model/claude/invoke")) {
		t.Fatal("the AWS SDK's default retry rules changed for requests of a Chat attempt")
	}
}

// h2Server serves OpenAI Chat Completions and the Realtime speech WebSocket over TLS with
// HTTP/2 on offer, and records the protocol each kind of request arrived on.
type h2Server struct {
	*httptest.Server
	mu          sync.Mutex
	chatProtos  []int
	speakProtos []int
	upgrades    int
}

func (s *h2Server) protos() (chat, speak []int, upgrades int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.chatProtos...), append([]int(nil), s.speakProtos...), s.upgrades
}

func newH2Server(t *testing.T, audio [][]byte) *h2Server {
	t.Helper()
	s := &h2Server{}
	upgrader := websocket.Upgrader{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/realtime") {
			s.mu.Lock()
			s.chatProtos = append(s.chatProtos, r.ProtoMajor)
			s.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, chatCompletionJSON)
			return
		}
		s.mu.Lock()
		s.speakProtos = append(s.speakProtos, r.ProtoMajor)
		s.mu.Unlock()
		if got := r.URL.Query().Get("model"); got != "gpt-realtime-2.1-mini" {
			t.Errorf("realtime model = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("realtime authorization = %q", got)
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("websocket upgrade: %v", err)
			return
		}
		defer conn.Close()
		s.mu.Lock()
		s.upgrades++
		s.mu.Unlock()
		send := func(ev map[string]any) { _ = conn.WriteJSON(ev) }
		recv := func() bool {
			var ev map[string]any
			return conn.ReadJSON(&ev) == nil
		}
		send(map[string]any{"type": "session.created", "session": map[string]any{"model": "gpt-realtime-2.1-mini"}})
		if !recv() { // session.update
			return
		}
		send(map[string]any{"type": "session.updated"})
		if !recv() || !recv() { // conversation.item.create, response.create
			return
		}
		send(map[string]any{"type": "response.created"})
		for _, chunk := range audio {
			send(map[string]any{"type": "response.output_audio.delta", "delta": base64.StdEncoding.EncodeToString(chunk)})
		}
		send(map[string]any{"type": "response.done", "response": map[string]any{
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 12, "output_tokens": 30, "total_tokens": 42},
		}})
		for recv() { // until the client closes
		}
	}))
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func (s *h2Server) trustingTransport(t *testing.T, nextProtos []string) *http.Transport {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: pool, NextProtos: nextProtos},
		ForceAttemptHTTP2: true,
	}
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}

// Ordinary HTTPS Chat requests keep HTTP/2 through the per-client transport.
func TestChatKeepsHTTP2(t *testing.T) {
	srv := newH2Server(t, nil)
	useDefaultTransport(t, srv.trustingTransport(t, nil))

	client, err := New(Config{Provider: "openai", Endpoint: srv.URL, APIKey: "test-key", Model: "gpt-5.2"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	for range 2 {
		res, err := client.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}})
		if err != nil || res.Text != "ok" {
			t.Fatalf("Chat() res=%+v err=%v", res, err)
		}
	}
	chat, _, _ := srv.protos()
	if !reflect.DeepEqual(chat, []int{2, 2}) {
		t.Fatalf("Chat request protocols = %v, want HTTP/2 for both", chat)
	}
}

// Realtime text-to-speech opens its WebSocket over HTTP/1.1 while the default transport, and
// Chat on the same Client, speak HTTP/2 to the same server.
func TestSpeakRealtimeWebSocketOverHTTP2CapableTransport(t *testing.T) {
	cases := []struct {
		name       string
		nextProtos []string
		chat       bool
	}{
		{name: "default protocols", chat: true},
		{name: "h2 and http/1.1 offered", nextProtos: []string{"h2", "http/1.1"}, chat: true},
		{name: "H2 offered", nextProtos: []string{"H2"}, chat: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newH2Server(t, [][]byte{[]byte("abc"), []byte("def")})
			tr := srv.trustingTransport(t, tc.nextProtos)
			useDefaultTransport(t, tr)

			client, err := New(Config{Provider: "openai", Endpoint: srv.URL, APIKey: "test-key", Model: "gpt-5.2", RequestTimeout: 20 * time.Second})
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			if tc.chat {
				res, err := client.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}})
				if err != nil || res.Text != "ok" {
					t.Fatalf("Chat() res=%+v err=%v", res, err)
				}
			}

			stream, err := client.Speak(context.Background(), llm.SpeechRequest{
				Model:  "gpt-realtime-2.1-mini",
				Input:  "Hello from the test.",
				Voice:  "marin",
				Format: "pcm",
			})
			if err != nil {
				t.Fatalf("Speak() error = %v", err)
			}
			data, err := io.ReadAll(stream.Audio)
			if err != nil {
				t.Fatalf("read audio: %v", err)
			}
			_ = stream.Audio.Close()
			if string(data) != "abcdef" {
				t.Fatalf("audio = %q, want %q", data, "abcdef")
			}
			if stream.Model != "gpt-realtime-2.1-mini" {
				t.Fatalf("model = %q", stream.Model)
			}

			chat, speak, upgrades := srv.protos()
			if tc.chat && !reflect.DeepEqual(chat, []int{2}) {
				t.Fatalf("Chat request protocols = %v, want [2]", chat)
			}
			if !reflect.DeepEqual(speak, []int{1}) || upgrades != 1 {
				t.Fatalf("speech request protocols = %v, upgrades = %d; want one HTTP/1.1 upgrade", speak, upgrades)
			}
			// The default transport itself was not turned into an HTTP/1.1 one.
			if !keepsHTTP2(tr, tc.nextProtos) {
				t.Fatalf("default transport changed: ForceAttemptHTTP2=%v Protocols=%v NextProtos=%v", tr.ForceAttemptHTTP2, tr.Protocols, tr.TLSClientConfig.NextProtos)
			}
			if tc.chat {
				if _, err := client.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "again"}}}); err != nil {
					t.Fatalf("Chat() after Speak error = %v", err)
				}
				if chat, _, _ := srv.protos(); !reflect.DeepEqual(chat, []int{2, 2}) {
					t.Fatalf("Chat request protocols after Speak = %v, want [2 2]", chat)
				}
			}
		})
	}
}

// The handshake response of the HTTP/1.1 copy is a 101 whose body is the connection.
func TestRoundTripperWebSocketUpgradeSwitchesProtocols(t *testing.T) {
	srv := newH2Server(t, nil)
	useDefaultTransport(t, srv.trustingTransport(t, []string{"h2", "http/1.1"}))

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/v1/realtime?model=gpt-realtime-2.1-mini", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "keep-alive, Upgrade")
	req.Header.Set("Upgrade", "WebSocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")))
	req.Header.Set("Authorization", "Bearer test-key")
	resp, err := (&uniaiRoundTripper{}).RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.ProtoMajor != 1 {
		t.Fatalf("status = %d over HTTP/%d, want 101 over HTTP/1", resp.StatusCode, resp.ProtoMajor)
	}
	if _, ok := resp.Body.(io.ReadWriteCloser); !ok {
		t.Fatalf("101 body is %T, want the writable connection", resp.Body)
	}
}

// keepsHTTP2 reports whether tr still attempts HTTP/2 and still offers the protocols it was given.
// net/http itself adds "h2" and "http/1.1" to a transport's NextProtos on its first use or Clone.
func keepsHTTP2(tr *http.Transport, given []string) bool {
	if !tr.ForceAttemptHTTP2 || tr.Protocols != nil || tr.TLSNextProto == nil || tr.TLSNextProto["h2"] == nil {
		return false
	}
	for _, proto := range given {
		found := false
		for _, have := range tr.TLSClientConfig.NextProtos {
			found = found || have == proto
		}
		if !found {
			return false
		}
	}
	return true
}

func TestIsWebSocketUpgrade(t *testing.T) {
	cases := []struct {
		name       string
		connection []string
		upgrade    string
		want       bool
	}{
		{name: "websocket handshake", connection: []string{"Upgrade"}, upgrade: "websocket", want: true},
		{name: "token in a list, any case", connection: []string{"keep-alive, upgrade"}, upgrade: "WebSocket", want: true},
		{name: "token in a second header line", connection: []string{"keep-alive", "Upgrade"}, upgrade: "websocket", want: true},
		{name: "no connection token", upgrade: "websocket"},
		{name: "another upgrade", connection: []string{"Upgrade"}, upgrade: "h2c"},
		{name: "plain request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, "https://example.test/", nil)
			for _, v := range tc.connection {
				req.Header.Add("Connection", v)
			}
			if tc.upgrade != "" {
				req.Header.Set("Upgrade", tc.upgrade)
			}
			if got := isWebSocketUpgrade(req); got != tc.want {
				t.Fatalf("isWebSocketUpgrade() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHTTP1OnlyTransportLeavesTheOriginalAlone(t *testing.T) {
	for _, nextProtos := range [][]string{nil, {"H2"}, {"h2", "http/1.1"}, {"h2", "acme"}} {
		orig := &http.Transport{TLSClientConfig: &tls.Config{NextProtos: nextProtos}, ForceAttemptHTTP2: true}
		cloned := http1OnlyTransport(orig)
		if !keepsHTTP2(orig, nextProtos) {
			t.Fatalf("NextProtos %v: the original transport changed", nextProtos)
		}
		if cloned.ForceAttemptHTTP2 || cloned.Protocols == nil || cloned.Protocols.HTTP2() || !cloned.Protocols.HTTP1() || cloned.TLSNextProto == nil {
			t.Fatalf("NextProtos %v: the copy still allows HTTP/2", nextProtos)
		}
		got := cloned.TLSClientConfig.NextProtos
		for _, proto := range got {
			if strings.EqualFold(proto, "h2") {
				t.Fatalf("NextProtos %v: the copy offers %v", nextProtos, got)
			}
		}
		if len(got) == 0 {
			t.Fatalf("NextProtos %v: the copy offers nothing", nextProtos)
		}
	}
	if cloned := http1OnlyTransport(&http.Transport{}); cloned.Protocols == nil || cloned.Protocols.HTTP2() {
		t.Fatal("the copy of a transport without a TLS config still allows HTTP/2")
	}
}

// A streaming Chat response that breaks off mid-body leaves its read error on the attempt.
func TestRoundTripperRecordsMidStreamReadError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, "data: {}\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(srv.Close)

	for _, complete := range []bool{false, true} {
		ctx, release, state := withChatAttemptState(context.Background(), "openai", nil)
		url := srv.URL
		if complete {
			url = srv.URL + "/unused"
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"stream":true}`))
		if err != nil {
			t.Fatal(err)
		}
		rt := http.RoundTripper(&uniaiRoundTripper{})
		if complete {
			// A body read to its end records nothing.
			useDefaultTransport(t, roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("data: {}\n\n"))}, nil
			}))
		}
		resp, err := rt.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip() error = %v", err)
		}
		_, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		release()
		if complete {
			if readErr != nil || state.getTransportErr() != nil {
				t.Fatalf("complete body: read error = %v, recorded = %v", readErr, state.getTransportErr())
			}
			continue
		}
		if readErr == nil {
			t.Fatal("broken body: read error = nil")
		}
		if got := state.getTransportErr(); got != readErr {
			t.Fatalf("recorded transport error = %v, want %v", got, readErr)
		}
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (fn roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

// Requests outside a Chat attempt reach whatever http.DefaultTransport is at that moment, with
// their body untouched.
func TestRoundTripperDelegatesToCurrentDefaultTransport(t *testing.T) {
	var seen []string
	body := io.NopCloser(strings.NewReader("payload"))
	for _, name := range []string{"first", "second"} {
		useDefaultTransport(t, roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			seen = append(seen, name)
			if req.Body != body {
				t.Errorf("request body was replaced by %T", req.Body)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body}, nil
		}))
		req, _ := http.NewRequest(http.MethodPost, "https://example.test/v1/images", body)
		// A WebSocket upgrade over a transport that is not an *http.Transport goes straight through too.
		if name == "second" {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
		}
		resp, err := (&uniaiRoundTripper{}).RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip() error = %v", err)
		}
		if resp.Body != body {
			t.Fatalf("response body was wrapped in %T", resp.Body)
		}
	}
	if !reflect.DeepEqual(seen, []string{"first", "second"}) {
		t.Fatalf("transports used = %v", seen)
	}
}

func TestRoundTripperChatAttemptStripsDroppedParams(t *testing.T) {
	var got map[string]any
	useDefaultTransport(t, roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(req.Body).Decode(&got); err != nil {
			t.Errorf("decode wire body: %v", err)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}))
	ctx, release, state := withChatAttemptState(context.Background(), "openai", map[string]struct{}{"prompt_cache_retention": {}})
	defer release()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.test/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-5.5","prompt_cache_retention":"24h","prompt_cache_key":"k"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&uniaiRoundTripper{}).RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	_ = resp.Body.Close()
	if _, sent := got["prompt_cache_retention"]; sent || got["model"] != "gpt-5.5" || got["prompt_cache_key"] != "k" {
		t.Fatalf("wire body = %v", got)
	}
	if !strings.Contains(string(state.getWireBody()), `"prompt_cache_key"`) {
		t.Fatalf("recorded wire body = %s", state.getWireBody())
	}
}
