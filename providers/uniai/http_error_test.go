package uniai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
	uniaichat "github.com/quailyquaily/uniai/chat"
)

// countingCause stands in for the SDK error a uniai HTTP error may wrap: it counts how often its
// text is read.
type countingCause struct {
	reads atomic.Int32
	msg   string
}

func (e *countingCause) Error() string {
	e.reads.Add(1)
	return e.msg
}

func TestInspectProviderHTTPErrorReadsChatHTTPError(t *testing.T) {
	const envelope = `{"message":"Unsupported parameter: 'store'","type":"invalid_request_error","param":"store","code":"unsupported_parameter"}`
	tests := []struct {
		name      string
		err       error
		wantMeta  llm.HTTPErrorMeta
		wantExtra string
		wantOK    bool
	}{
		{
			name: "wrapped, without a cause",
			err: fmt.Errorf("chat failed: %w", &uniaichat.HTTPError{
				Provider:   "openai",
				StatusCode: http.StatusBadRequest,
				Code:       "unsupported_parameter",
				Param:      "store",
				Message:    "Unsupported parameter: 'store'",
				Body:       []byte(envelope),
			}),
			wantMeta: llm.HTTPErrorMeta{StatusCode: 400, BodyKnown: true, Body: envelope},
			wantOK:   true,
		},
		{
			name: "body of another schema is the extra text",
			err: &uniaichat.HTTPError{
				StatusCode: http.StatusTooManyRequests,
				Body:       []byte(` {"detail":"quota exceeded"} `),
				RetryAfter: "12",
			},
			wantMeta:  llm.HTTPErrorMeta{StatusCode: 429, RetryAfter: "12", BodyKnown: true, Body: `{"detail":"quota exceeded"}`},
			wantExtra: `{"detail":"quota exceeded"}`,
			wantOK:    true,
		},
		{
			name:     "empty body",
			err:      &uniaichat.HTTPError{StatusCode: http.StatusBadRequest},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: true},
			wantOK:   true,
		},
		{
			name:     "bare status body",
			err:      &uniaichat.HTTPError{StatusCode: http.StatusBadRequest, Body: []byte("400 Bad Request")},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: true, Body: "400 Bad Request"},
			wantOK:   true,
		},
		{
			name:     "empty body of a status that is never bare",
			err:      &uniaichat.HTTPError{StatusCode: http.StatusServiceUnavailable},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 503, BodyKnown: true},
			wantOK:   true,
		},
		{
			name:     "fields without a body leave the body unknown",
			err:      &uniaichat.HTTPError{StatusCode: http.StatusBadRequest, Code: "invalid_request", Message: "no"},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 400},
			wantOK:   true,
		},
		{
			name:     "retry after in milliseconds",
			err:      &uniaichat.HTTPError{StatusCode: 429, Code: "rate_limited", RetryAfter: "250ms"},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 429, RetryAfterMS: "250"},
			wantOK:   true,
		},
		{
			name:     "retry after in fractional milliseconds",
			err:      &uniaichat.HTTPError{StatusCode: 429, Code: "rate_limited", RetryAfter: "1750.5ms"},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 429, RetryAfterMS: "1750.5"},
			wantOK:   true,
		},
		{
			name:     "retry after as a duration in seconds",
			err:      &uniaichat.HTTPError{StatusCode: 429, Code: "rate_limited", RetryAfter: "1.5s"},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 429, RetryAfterMS: "1500"},
			wantOK:   true,
		},
		{
			name:     "retry after as an HTTP date",
			err:      &uniaichat.HTTPError{StatusCode: 429, Code: "rate_limited", RetryAfter: " Wed, 21 Oct 2099 07:28:00 GMT "},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 429, RetryAfter: "Wed, 21 Oct 2099 07:28:00 GMT"},
			wantOK:   true,
		},
		{
			name:     "malformed retry after is kept as text",
			err:      &uniaichat.HTTPError{StatusCode: 429, Code: "rate_limited", RetryAfter: "soon"},
			wantMeta: llm.HTTPErrorMeta{StatusCode: 429, RetryAfter: "soon"},
			wantOK:   true,
		},
		{
			name: "error event of a stream has no status",
			err:  fmt.Errorf("stream: %w", &uniaichat.HTTPError{Provider: "openai_resp", Code: "server_error", Message: "boom"}),
		},
		{
			name: "not an HTTP error",
			err:  errors.New("dial tcp: connection refused"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta, extra, ok := inspectProviderHTTPError(tt.err)
			if ok != tt.wantOK || meta != tt.wantMeta || extra != tt.wantExtra {
				t.Fatalf("inspectProviderHTTPError() = (%+v, %q, %v), want (%+v, %q, %v)", meta, extra, ok, tt.wantMeta, tt.wantExtra, tt.wantOK)
			}
		})
	}
}

// The values put back into Retry-After / Retry-After-Ms are the ones the retry loop reads.
func TestInspectProviderHTTPErrorRetryAfterKeepsItsUnit(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"12":    12 * time.Second,
		"0.5":   500 * time.Millisecond,
		"250ms": 250 * time.Millisecond,
		"2s":    2 * time.Second,
	} {
		retryAfter, retryAfterMS := splitHTTPErrorRetryAfter(raw)
		var got time.Duration
		switch {
		case retryAfterMS != "":
			var ms float64
			if _, err := fmt.Sscanf(retryAfterMS, "%g", &ms); err != nil {
				t.Fatalf("%q: Retry-After-Ms %q is not a number", raw, retryAfterMS)
			}
			got = time.Duration(ms * float64(time.Millisecond))
		default:
			var s float64
			if _, err := fmt.Sscanf(retryAfter, "%g", &s); err != nil {
				t.Fatalf("%q: Retry-After %q is not a number", raw, retryAfter)
			}
			got = time.Duration(s * float64(time.Second))
		}
		if got != want {
			t.Fatalf("%q: wait = %s (Retry-After %q, Retry-After-Ms %q), want %s", raw, got, retryAfter, retryAfterMS, want)
		}
	}
	for _, raw := range []string{"", "  ", "soon", "-3s", "ms"} {
		retryAfter, retryAfterMS := splitHTTPErrorRetryAfter(raw)
		if retryAfterMS != "" || retryAfter != strings.TrimSpace(raw) {
			t.Fatalf("%q: got (%q, %q), want the trimmed text and no milliseconds", raw, retryAfter, retryAfterMS)
		}
	}
}

func TestInspectProviderHTTPErrorBoundsTheBody(t *testing.T) {
	body := []byte(strings.Repeat("é", maxInspectedHTTPErrorBody))
	meta, _, ok := inspectProviderHTTPError(&uniaichat.HTTPError{StatusCode: 500, Body: body[:maxInspectedHTTPErrorBody+1]})
	if !ok || len(meta.Body) > maxInspectedHTTPErrorBody || len(meta.Body) < maxInspectedHTTPErrorBody-4 {
		t.Fatalf("body length = %d (ok=%v), want at most %d", len(meta.Body), ok, maxInspectedHTTPErrorBody)
	}
	if strings.ContainsRune(meta.Body, '\uFFFD') {
		t.Fatal("body was cut inside a rune")
	}
}

func TestDetectUnsupportedParamFromChatHTTPError(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantParam string
		wantOK    bool
	}{
		{
			name: "code and param alone, wrapped without a cause",
			err: fmt.Errorf("attempt 1: %w", &uniaichat.HTTPError{
				Provider:   "openai",
				StatusCode: 400,
				Code:       "unsupported_parameter",
				Param:      "reasoning_effort",
				Message:    "This model does not take it.",
			}),
			wantParam: "reasoning_effort",
			wantOK:    true,
		},
		{
			name: "dotted param path",
			err: &uniaichat.HTTPError{
				StatusCode: 400,
				Code:       "unknown_parameter",
				Param:      "reasoning.effort",
			},
			wantParam: "reasoning",
			wantOK:    true,
		},
		{
			name: "message alone",
			err: &uniaichat.HTTPError{
				StatusCode: 400,
				Message:    "Unsupported parameter: 'prompt_cache_key' is not supported with this model.",
			},
			wantParam: "prompt_cache_key",
			wantOK:    true,
		},
		{
			name: "message beyond what the error text shows",
			err: &uniaichat.HTTPError{
				StatusCode: 400,
				Message:    strings.Repeat("x", 600) + " Unsupported parameter: 'store'",
			},
			wantParam: "store",
			wantOK:    true,
		},
		{
			name: "body of another schema alone",
			err: &uniaichat.HTTPError{
				StatusCode: 422,
				Body:       []byte(`{"detail":[{"type":"extra_forbidden","loc":["body","verbosity"],"msg":"Extra inputs are not permitted"}]}`),
			},
			wantParam: "verbosity",
			wantOK:    true,
		},
		{
			name:   "protected param is never stripped",
			err:    &uniaichat.HTTPError{StatusCode: 400, Code: "unsupported_parameter", Param: "messages", Message: "Unsupported parameter: 'messages'"},
			wantOK: false,
		},
		{
			name:   "param that is not optional",
			err:    &uniaichat.HTTPError{StatusCode: 400, Code: "unsupported_parameter", Param: "max_tokens", Message: "Unsupported parameter: 'max_tokens'"},
			wantOK: false,
		},
		{
			name:   "another code with a param is not a refusal of the parameter",
			err:    &uniaichat.HTTPError{StatusCode: 400, Code: "unsupported_value", Param: "reasoning_effort", Message: "Value 'minimal' is not valid."},
			wantOK: false,
		},
		{
			name:   "status that does not heal",
			err:    &uniaichat.HTTPError{StatusCode: 500, Code: "unsupported_parameter", Param: "store", Message: "Unsupported parameter: 'store'"},
			wantOK: false,
		},
		{
			name:   "empty body",
			err:    &uniaichat.HTTPError{StatusCode: 400},
			wantOK: false,
		},
		{
			name:   "stream error event without a status",
			err:    &uniaichat.HTTPError{Code: "unsupported_parameter", Param: "store", Message: "Unsupported parameter: 'store'"},
			wantOK: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := detectUnsupportedParam(tt.err)
			if ok != tt.wantOK || got != tt.wantParam {
				t.Fatalf("detectUnsupportedParam() = (%q, %v), want (%q, %v)", got, ok, tt.wantParam, tt.wantOK)
			}
		})
	}
}

// What the HTTP error wraps is not consulted: neither for the status nor for the parameter.
func TestParamHealIgnoresTheCauseOfChatHTTPError(t *testing.T) {
	cause := &countingCause{msg: `POST "https://api.example.com/v1/chat/completions": 400 Bad Request {"error":{"message":"Unsupported parameter: 'reasoning_effort'"}}`}
	err := fmt.Errorf("chat: %w", &uniaichat.HTTPError{
		Provider:   "openai",
		StatusCode: http.StatusBadGateway,
		Message:    "upstream unavailable",
		Err:        cause,
	})
	if param, ok := detectUnsupportedParam(err); ok {
		t.Fatalf("detectUnsupportedParam() = %q, want nothing taken from the cause", param)
	}
	if status, ok := parseParamHealHTTPStatus(err, paramHealErrorText(err)); !ok || status != http.StatusBadGateway {
		t.Fatalf("status = (%d, %v), want 502 from the HTTP error", status, ok)
	}
	if _, _, ok := inspectProviderHTTPError(err); !ok {
		t.Fatal("inspectProviderHTTPError() found no metadata")
	}
	if got := cause.reads.Load(); got != 0 {
		t.Fatalf("the cause was read %d times", got)
	}
}

// A real response goes through uniai's own mapping: the refusal is only recognisable from the
// code and param of the error, the message does not name the parameter.
func TestClientChatHealsFromMappedHTTPErrorCodeAndParam(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, present := body["reasoning_effort"]; present {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"This model does not take it.","type":"invalid_request_error","param":"reasoning_effort","code":"unsupported_parameter"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"cmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"healed ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	client, err := New(Config{
		Provider:        "openai",
		Endpoint:        server.URL,
		APIKey:          "test-key",
		Model:           "gpt-5.2",
		ReasoningEffort: "high",
		Pricing:         &uniaiapi.PricingCatalog{},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	result, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
	if result.Text != "healed ok" {
		t.Fatalf("text = %q", result.Text)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("HTTP calls = %d, want 2 (refused, then without reasoning_effort)", got)
	}
}

// A response that cannot be healed comes back as uniai's HTTP error with the status, code, param
// and retry advice of the response, after one request.
func TestClientChatReturnsMappedHTTPError(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		header     map[string]string
		body       string
		wantCode   string
		wantParam  string
		wantRetry  string
		wantMS     string
		wantEmpty  bool
		wantInText string
	}{
		{
			name:       "400 that names a required field",
			status:     http.StatusBadRequest,
			body:       `{"error":{"message":"Invalid value for 'messages'.","type":"invalid_request_error","param":"messages","code":"invalid_value"}}`,
			wantCode:   "invalid_value",
			wantParam:  "messages",
			wantInText: "Invalid value for 'messages'.",
		},
		{
			name:      "400 without a body",
			status:    http.StatusBadRequest,
			wantEmpty: true,
		},
		{
			name:       "429 with seconds",
			status:     http.StatusTooManyRequests,
			header:     map[string]string{"Retry-After": "12"},
			body:       `{"error":{"message":"Slow down.","type":"rate_limit_error","code":"rate_limit_exceeded"}}`,
			wantCode:   "rate_limit_exceeded",
			wantRetry:  "12",
			wantInText: "Slow down.",
		},
		{
			name:       "429 with milliseconds",
			status:     http.StatusTooManyRequests,
			header:     map[string]string{"Retry-After-Ms": "250"},
			body:       `{"error":{"message":"Slow down.","type":"rate_limit_error","code":"rate_limit_exceeded"}}`,
			wantCode:   "rate_limit_exceeded",
			wantMS:     "250",
			wantInText: "Slow down.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				for k, v := range tt.header {
					w.Header().Set(k, v)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			client, err := New(Config{
				Provider:        "openai",
				Endpoint:        server.URL,
				APIKey:          "test-key",
				Model:           "gpt-5.2",
				ReasoningEffort: "high",
				Pricing:         &uniaiapi.PricingCatalog{},
			})
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			_, chatErr := client.Chat(context.Background(), llm.Request{
				Messages: []llm.Message{{Role: "user", Content: "hello"}},
			})
			if chatErr == nil {
				t.Fatal("Chat() error = nil")
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("HTTP calls = %d, want 1", got)
			}
			var httpErr *uniaichat.HTTPError
			if !errors.As(chatErr, &httpErr) {
				t.Fatalf("Chat() error %T (%v) carries no *chat.HTTPError", chatErr, chatErr)
			}
			if httpErr.StatusCode != tt.status || httpErr.Code != tt.wantCode || httpErr.Param != tt.wantParam {
				t.Fatalf("HTTPError = status %d code %q param %q, want %d %q %q", httpErr.StatusCode, httpErr.Code, httpErr.Param, tt.status, tt.wantCode, tt.wantParam)
			}
			// What the structured error alone gives, without the response the transport saw.
			own, _, ok := inspectProviderHTTPError(httpErr)
			if !ok || own.StatusCode != tt.status || own.RetryAfter != tt.wantRetry || own.RetryAfterMS != tt.wantMS || own.BodyEmpty != tt.wantEmpty {
				t.Fatalf("inspectProviderHTTPError(HTTPError) = (%+v, %v), want status %d, Retry-After %q, Retry-After-Ms %q, empty %v", own, ok, tt.status, tt.wantRetry, tt.wantMS, tt.wantEmpty)
			}
			meta, ok := llm.ExtractHTTPErrorMeta(chatErr)
			if !ok || meta.StatusCode != tt.status || meta.RetryAfter != tt.wantRetry || meta.RetryAfterMS != tt.wantMS || meta.BodyEmpty != tt.wantEmpty || !meta.BodyKnown {
				t.Fatalf("ExtractHTTPErrorMeta() = (%+v, %v), want status %d, Retry-After %q, Retry-After-Ms %q, empty %v", meta, ok, tt.status, tt.wantRetry, tt.wantMS, tt.wantEmpty)
			}
			if tt.wantInText != "" && !strings.Contains(chatErr.Error(), tt.wantInText) {
				t.Fatalf("Chat() error = %q, want it to contain %q", chatErr, tt.wantInText)
			}
		})
	}
}

// uniai's Bedrock route reports a failure as its own error, neither a *chat.HTTPError nor an AWS
// SDK error. The status, the retry advice and the body still arrive, from the response the
// transport saw.
func TestBedrockHTTPFailureKeepsResponseMetadata(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		errorType string
		body      string
		wantEmpty bool
		wantText  string
	}{
		{name: "throttled", status: http.StatusTooManyRequests, errorType: "ThrottlingException", body: `{"message":"Too many requests"}`, wantText: "Too many requests"},
		{name: "validation", status: http.StatusBadRequest, errorType: "ValidationException", body: `{"message":"Malformed input request"}`, wantText: "Malformed input request"},
		{name: "empty body", status: http.StatusBadRequest, wantEmpty: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				if tt.errorType != "" {
					w.Header().Set("X-Amzn-Errortype", tt.errorType)
				}
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)
			useDefaultTransport(t, redirectTransport(t, srv))

			_, err := newBedrockTestClient(t).Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}})
			if err == nil {
				t.Fatal("Chat() error = nil")
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("upstream requests = %d, want 1", got)
			}
			meta, ok := llm.ExtractHTTPErrorMeta(err)
			if !ok || meta.StatusCode != tt.status || meta.RetryAfter != "7" || !meta.BodyKnown || meta.BodyEmpty != tt.wantEmpty || meta.Body != tt.body {
				t.Fatalf("ExtractHTTPErrorMeta() = (%+v, %v), want status %d, Retry-After 7, body %q", meta, ok, tt.status, tt.body)
			}
			if !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("Chat() error = %q, want it to contain %q", err, tt.wantText)
			}
		})
	}
}
