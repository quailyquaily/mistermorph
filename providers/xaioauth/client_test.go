package xaioauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/testhttp"
	"github.com/quailyquaily/mistermorph/internal/xaiauth"
	"github.com/quailyquaily/mistermorph/llm"
	uniaichat "github.com/quailyquaily/uniai/chat"
)

const testOAuthScope = "openid offline_access model.request"

func TestNewCopiesTemperature(t *testing.T) {
	temperature := 0.2
	client := New(Config{Temperature: &temperature})
	temperature = 0.9

	if client.cfg.Temperature == nil || *client.cfg.Temperature != 0.2 {
		t.Fatalf("temperature = %v, want an independent 0.2 copy", client.cfg.Temperature)
	}
}

func TestClientUsesFixedResponsesEndpointAndMapsImageInput(t *testing.T) {
	now := time.Date(2026, 7, 29, 4, 0, 0, 0, time.UTC)
	stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "api.x.ai" || r.URL.Path != "/v1/responses" {
			t.Fatalf("request URL = %s", r.URL.String())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer access-secret" {
			t.Fatalf("authorization = %q", got)
		}
		for _, name := range []string{"Proxy-Authorization", "X-API-Key", "API-Key"} {
			if got := r.Header.Get(name); got != "" {
				t.Fatalf("%s = %q, want empty", name, got)
			}
		}
		if got := r.Header.Get("X-Test"); got != "kept" {
			t.Fatalf("X-Test = %q", got)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		if !strings.Contains(body, `"model":"grok-4.5"`) {
			t.Fatalf("request has wrong model: %s", body)
		}
		if !strings.Contains(body, `"type":"input_image"`) ||
			!strings.Contains(body, `data:image/png;base64,QUJD`) {
			t.Fatalf("request has no image input: %s", body)
		}
		writeCompletedResponse(t, w, "ok")
	})
	testhttp.WithDefaultTransport(t, handler)

	client := New(Config{
		StateDir: stateDir,
		Model:    "grok-4.5",
		Headers: map[string]string{
			"Authorization":       "Bearer attacker",
			"Proxy-Authorization": "Basic attacker",
			"X-API-Key":           "attacker-key",
			"API-Key":             "attacker-key",
			"X-Test":              "kept",
		},
		OAuth: xaiauth.OAuthConfig{
			ClientID: "mistermorph-test-client",
			Scope:    testOAuthScope,
			Now:      func() time.Time { return now },
		},
	})
	result, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{
			Role: "user",
			Parts: []llm.Part{
				{Type: llm.PartTypeText, Text: "describe this"},
				{Type: llm.PartTypeImageBase64, MIMEType: "image/png", DataBase64: "QUJD"},
			},
		}},
	})
	if err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
	if result.Text != "ok" || result.Usage.TotalTokens != 3 {
		t.Fatalf("result = %+v", result)
	}
	if result.Usage.Cost != nil {
		t.Fatalf("subscription usage must not have monetary cost: %+v", result.Usage.Cost)
	}
}

func TestClientRetriesUnauthorizedOnlyOnce(t *testing.T) {
	now := time.Date(2026, 7, 29, 4, 30, 0, 0, time.UTC)
	stateDir := writeUsableToken(t, now, "access-old", "refresh-old")
	var inferenceCount atomic.Int32
	var refreshCount atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			writeJSON(w, map[string]any{
				"issuer":                        xaiauth.DefaultIssuer,
				"device_authorization_endpoint": xaiauth.DefaultIssuer + "/oauth2/device/code",
				"token_endpoint":                xaiauth.DefaultIssuer + "/oauth2/token",
			})
		case "/oauth2/token":
			refreshCount.Add(1)
			writeJSON(w, map[string]any{
				"access_token":  "access-new",
				"refresh_token": "refresh-new",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
		case "/v1/responses":
			inferenceCount.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]any{
				"error": map[string]any{
					"message": "expired",
					"type":    "invalid_request_error",
					"code":    "invalid_token",
				},
			})
		default:
			http.NotFound(w, r)
		}
	})
	testhttp.WithDefaultTransport(t, handler)

	client := New(Config{
		StateDir: stateDir,
		OAuth: xaiauth.OAuthConfig{
			ClientID:   "mistermorph-test-client",
			Scope:      testOAuthScope,
			HTTPClient: testhttp.NewClient(handler),
			Now:        func() time.Time { return now },
		},
	})
	_, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Chat() error = %v, want ErrUnauthorized", err)
	}
	if got := inferenceCount.Load(); got != 2 {
		t.Fatalf("inference count = %d, want 2", got)
	}
	if got := refreshCount.Load(); got != 1 {
		t.Fatalf("refresh count = %d, want 1", got)
	}
}

func TestClientRequestTimeoutIncludesTokenRefresh(t *testing.T) {
	now := time.Date(2026, 7, 29, 4, 45, 0, 0, time.UTC)
	stateDir := t.TempDir()
	if err := xaiauth.WriteToken(stateDir, xaiauth.Token{
		AccessToken:  "access-old",
		RefreshToken: "refresh-old",
		TokenType:    "Bearer",
		ExpiresAt:    now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			writeJSON(w, map[string]any{
				"issuer":                        xaiauth.DefaultIssuer,
				"device_authorization_endpoint": xaiauth.DefaultIssuer + "/oauth2/device/code",
				"token_endpoint":                xaiauth.DefaultIssuer + "/oauth2/token",
			})
		case "/oauth2/token":
			select {
			case <-r.Context().Done():
				return
			case <-time.After(150 * time.Millisecond):
				writeJSON(w, map[string]any{
					"access_token":  "access-new",
					"refresh_token": "refresh-new",
					"token_type":    "Bearer",
					"expires_in":    3600,
				})
			}
		case "/v1/responses":
			writeCompletedResponse(t, w, "late")
		default:
			http.NotFound(w, r)
		}
	})
	testhttp.WithDefaultTransport(t, handler)

	client := New(Config{
		StateDir:       stateDir,
		RequestTimeout: 20 * time.Millisecond,
		OAuth: xaiauth.OAuthConfig{
			ClientID:   "mistermorph-test-client",
			Scope:      testOAuthScope,
			HTTPClient: testhttp.NewClient(handler),
			Now:        func() time.Time { return now },
		},
	})
	start := time.Now()
	_, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Chat() error = %v, want context deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed >= 100*time.Millisecond {
		t.Fatalf("Chat() elapsed = %s, want refresh bounded by request timeout", elapsed)
	}
}

func TestClientRefreshesOnceAfterUnauthorized(t *testing.T) {
	now := time.Date(2026, 7, 29, 5, 0, 0, 0, time.UTC)
	stateDir := writeUsableToken(t, now, "access-old", "refresh-old")
	var inferenceCount atomic.Int32
	var refreshCount atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			writeJSON(w, map[string]any{
				"issuer":                        xaiauth.DefaultIssuer,
				"device_authorization_endpoint": xaiauth.DefaultIssuer + "/oauth2/device/code",
				"token_endpoint":                xaiauth.DefaultIssuer + "/oauth2/token",
				"revocation_endpoint":           xaiauth.DefaultIssuer + "/oauth2/revoke",
			})
		case "/oauth2/token":
			refreshCount.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("refresh_token") != "refresh-old" {
				t.Fatalf("refresh token = %q", r.Form.Get("refresh_token"))
			}
			writeJSON(w, map[string]any{
				"access_token":  "access-new",
				"refresh_token": "refresh-new",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
		case "/v1/responses":
			inferenceCount.Add(1)
			switch r.Header.Get("Authorization") {
			case "Bearer access-old":
				w.WriteHeader(http.StatusUnauthorized)
				writeJSON(w, map[string]any{
					"error": map[string]any{
						"message": "expired",
						"type":    "invalid_request_error",
						"code":    "invalid_token",
					},
				})
			case "Bearer access-new":
				writeCompletedResponse(t, w, "refreshed")
			default:
				t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
			}
		default:
			http.NotFound(w, r)
		}
	})
	testhttp.WithDefaultTransport(t, handler)

	client := New(Config{
		StateDir: stateDir,
		Model:    "grok-4.5",
		OAuth: xaiauth.OAuthConfig{
			ClientID:   "mistermorph-test-client",
			Scope:      testOAuthScope,
			HTTPClient: testhttp.NewClient(handler),
			Now:        func() time.Time { return now },
		},
	})
	result, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
	if result.Text != "refreshed" {
		t.Fatalf("text = %q", result.Text)
	}
	if got := inferenceCount.Load(); got != 2 {
		t.Fatalf("inference count = %d, want 2", got)
	}
	if got := refreshCount.Load(); got != 1 {
		t.Fatalf("refresh count = %d, want 1", got)
	}
}

func TestClientMapsForbiddenToEntitlementError(t *testing.T) {
	now := time.Date(2026, 7, 29, 6, 0, 0, 0, time.UTC)
	stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(w, map[string]any{
			"error": map[string]any{
				"message": "not entitled",
				"type":    "permission_error",
				"code":    "forbidden",
			},
		})
	})
	testhttp.WithDefaultTransport(t, handler)

	client := New(Config{
		StateDir: stateDir,
		OAuth: xaiauth.OAuthConfig{
			ClientID: "mistermorph-test-client",
			Scope:    testOAuthScope,
			Now:      func() time.Time { return now },
		},
	})
	_, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if !errors.Is(err, ErrEntitlement) {
		t.Fatalf("Chat() error = %v, want ErrEntitlement", err)
	}
}

func TestClientPreservesToolCallAndToolResultAcrossTurns(t *testing.T) {
	now := time.Date(2026, 7, 29, 7, 0, 0, 0, time.UTC)
	stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
	var requests atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		switch requests.Add(1) {
		case 1:
			if !strings.Contains(body, `"type":"function"`) ||
				!strings.Contains(body, `"name":"weather"`) {
				t.Fatalf("first request has no function tool: %s", body)
			}
			writeCompletedToolCallResponse(t, w)
		case 2:
			for _, want := range []string{
				`"type":"function_call"`,
				`"call_id":"call_weather_1"`,
				`"type":"function_call_output"`,
				`"output":"sunny"`,
			} {
				if !strings.Contains(body, want) {
					t.Fatalf("second request missing %s: %s", want, body)
				}
			}
			writeCompletedResponse(t, w, "It is sunny.")
		default:
			t.Fatalf("unexpected request %d", requests.Load())
		}
	})
	testhttp.WithDefaultTransport(t, handler)

	client := New(Config{
		StateDir: stateDir,
		OAuth: xaiauth.OAuthConfig{
			ClientID: "mistermorph-test-client",
			Scope:    testOAuthScope,
			Now:      func() time.Time { return now },
		},
	})
	user := llm.Message{Role: "user", Content: "How is the weather?"}
	first, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{user},
		Tools: []llm.Tool{{
			Name:           "weather",
			Description:    "Read weather",
			ParametersJSON: `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`,
		}},
	})
	if err != nil {
		t.Fatalf("first Chat() error = %v", err)
	}
	if len(first.ToolCalls) != 1 || first.ToolCalls[0].ID != "call_weather_1" ||
		first.ToolCalls[0].Name != "weather" || first.ToolCalls[0].RawArguments != `{"city":"Tokyo"}` {
		t.Fatalf("first tool calls = %#v", first.ToolCalls)
	}

	second, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{
			user,
			{Role: "assistant", ToolCalls: first.ToolCalls},
			{Role: "tool", ToolCallID: first.ToolCalls[0].ID, Content: "sunny"},
		},
		Tools: []llm.Tool{{
			Name:           "weather",
			Description:    "Read weather",
			ParametersJSON: `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`,
		}},
	})
	if err != nil {
		t.Fatalf("second Chat() error = %v", err)
	}
	if second.Text != "It is sunny." {
		t.Fatalf("second text = %q", second.Text)
	}
}

func TestClientStreamsTextAndUsageWithoutMonetaryCost(t *testing.T) {
	now := time.Date(2026, 7, 29, 7, 30, 0, 0, time.UTC)
	stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		writeSSEJSON(t, w, map[string]any{
			"type":            "response.output_text.delta",
			"output_index":    0,
			"content_index":   0,
			"sequence_number": 1,
			"item_id":         "msg_1",
			"delta":           "streamed",
			"logprobs":        []any{},
		})
		writeCompletedResponse(t, w, "streamed")
	})
	testhttp.WithDefaultTransport(t, handler)

	client := New(Config{
		StateDir: stateDir,
		OAuth: xaiauth.OAuthConfig{
			ClientID: "mistermorph-test-client",
			Scope:    testOAuthScope,
			Now:      func() time.Time { return now },
		},
	})
	var events []llm.StreamEvent
	result, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
		OnStream: func(event llm.StreamEvent) error {
			events = append(events, event)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
	if result.Text != "streamed" {
		t.Fatalf("result text = %q", result.Text)
	}
	if len(events) < 2 || events[0].Delta != "streamed" {
		t.Fatalf("stream events = %#v", events)
	}
	final := events[len(events)-1]
	if !final.Done || final.Usage == nil || final.Usage.TotalTokens != 3 {
		t.Fatalf("final stream event = %#v", final)
	}
	if final.Usage.Cost != nil {
		t.Fatalf("subscription stream usage must not have monetary cost: %#v", final.Usage.Cost)
	}
}

func TestClientNotLoggedInErrorExplainsHowToLogin(t *testing.T) {
	client := New(Config{
		StateDir: t.TempDir(),
		OAuth: xaiauth.OAuthConfig{
			ClientID: "mistermorph-test-client",
			Scope:    testOAuthScope,
		},
	})
	_, err := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if !errors.Is(err, xaiauth.ErrNotLoggedIn) {
		t.Fatalf("Chat() error = %v, want ErrNotLoggedIn", err)
	}
	if !strings.Contains(err.Error(), "mistermorph auth xai login") {
		t.Fatalf("Chat() error does not explain how to login: %v", err)
	}
}

func TestSanitizeInferenceErrorIncludesSafeActionableDetails(t *testing.T) {
	const secret = "xai-access-token-secret"
	tests := []struct {
		name       string
		statusCode int
		retryAfter string
		want       []string
		wantIs     error
	}{
		{
			name:       "unauthorized",
			statusCode: http.StatusUnauthorized,
			want:       []string{"mistermorph auth xai login"},
			wantIs:     ErrUnauthorized,
		},
		{
			name:       "entitlement",
			statusCode: http.StatusForbidden,
			want:       []string{"entitlement", "region", "team policy"},
			wantIs:     ErrEntitlement,
		},
		{
			name:       "rate limit in seconds",
			statusCode: http.StatusTooManyRequests,
			retryAfter: "12",
			want:       []string{"HTTP 429", "retry after 12s"},
		},
		{
			name:       "rate limit in milliseconds",
			statusCode: http.StatusTooManyRequests,
			retryAfter: "250ms",
			want:       []string{"HTTP 429", "retry after 250ms"},
		},
		{
			name:       "model unavailable",
			statusCode: http.StatusNotFound,
			want:       []string{"grok-special", "available model"},
		},
		{
			name:       "another status",
			statusCode: http.StatusBadGateway,
			want:       []string{"HTTP 502"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Wrapped, and with no SDK error behind it.
			cause := fmt.Errorf("attempt failed: %w", &uniaichat.HTTPError{
				Provider:   "openai_resp",
				StatusCode: tt.statusCode,
				Code:       "code-with-" + secret,
				Param:      "param-with-" + secret,
				Message:    "message with " + secret,
				Body:       []byte(`{"error":{"message":"body with ` + secret + `"}}`),
				RetryAfter: tt.retryAfter,
			})
			cost := 1.5
			result, err := sanitizeInferenceResultError(context.Background(), llm.Result{Text: "partial", Usage: llm.Usage{Cost: &llm.UsageCost{Total: cost}}}, cause, "grok-special")
			if err == nil {
				t.Fatal("sanitizeInferenceResultError() expected error")
			}
			if result.Text != "" || result.Usage.Cost != nil {
				t.Fatalf("result = %+v, want it empty", result)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want %q", err, want)
				}
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Fatalf("error = %v, want %v", err, tt.wantIs)
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(fmt.Sprintf("%+v %#v", err, err), secret) {
				t.Fatalf("error leaks the upstream response: %q", err)
			}
			var httpErr *uniaichat.HTTPError
			if errors.As(err, &httpErr) {
				t.Fatal("the upstream HTTP error is still reachable from the returned error")
			}
		})
	}
}

func TestUnauthorizedIsReadFromWrappedHTTPError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil},
		{name: "plain error that mentions 401", err: errors.New("HTTP 401 unauthorized")},
		{name: "direct", err: &uniaichat.HTTPError{StatusCode: http.StatusUnauthorized}, want: true},
		{name: "wrapped twice", err: fmt.Errorf("a: %w", fmt.Errorf("b: %w", &uniaichat.HTTPError{StatusCode: http.StatusUnauthorized})), want: true},
		{name: "forbidden", err: &uniaichat.HTTPError{StatusCode: http.StatusForbidden}},
		{name: "stream error event", err: &uniaichat.HTTPError{Code: "unauthorized"}},
		{name: "status kept as metadata", err: llm.WrapHTTPError(errors.New("redacted"), "", llm.HTTPErrorMeta{StatusCode: http.StatusUnauthorized}), want: true},
		{name: "metadata without a status", err: llm.WrapHTTPError(errors.New("redacted"), "", llm.HTTPErrorMeta{RetryAfter: "3"})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := sanitizeInferenceResultError(context.Background(), llm.Result{}, tt.err, "grok-special")
			if got := errors.Is(err, ErrUnauthorized); got != tt.want {
				t.Fatalf("sanitised error = %v, is ErrUnauthorized = %v, want %v", err, got, tt.want)
			}
		})
	}
}

// A request this side stopped is passed on as the same error: a deadline and a cancelled context
// stay what they are to errors.Is, however the inner client wrapped them.
func TestSanitizeInferenceErrorPassesOnLocalStops(t *testing.T) {
	for _, cause := range []error{
		context.DeadlineExceeded,
		context.Canceled,
		fmt.Errorf("Post %q: %w", "https://api.x.ai/v1/responses", context.DeadlineExceeded),
		fmt.Errorf("openai responses stream: %w", fmt.Errorf("read: %w", context.Canceled)),
		llm.WrapHTTPError(fmt.Errorf("stream: %w", context.Canceled), "", llm.HTTPErrorMeta{StatusCode: http.StatusBadGateway}),
	} {
		cost := llm.UsageCost{Total: 1}
		result, err := sanitizeInferenceResultError(context.Background(), llm.Result{Text: "partial", Usage: llm.Usage{Cost: &cost}}, cause, "grok-special")
		if err != cause {
			t.Fatalf("error = %v, want %v unchanged", err, cause)
		}
		if result.Text != "" || result.Usage.Cost != nil {
			t.Fatalf("result = %+v, want it empty", result)
		}
	}
}

// When the context of the call has ended and the inner client's error does not say so, the
// context's error is returned, and not the text of that error.
func TestSanitizeInferenceErrorReturnsTheContextErrorOfAnEndedCall(t *testing.T) {
	const secret = "ended-secret-5512"
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	for _, tt := range []struct {
		ctx  context.Context
		want error
	}{{cancelled, context.Canceled}, {expired, context.DeadlineExceeded}} {
		for _, cause := range []error{
			errors.New("received error while streaming: " + secret),
			&uniaichat.HTTPError{StatusCode: http.StatusUnauthorized, Message: secret},
		} {
			_, err := sanitizeInferenceResultError(tt.ctx, llm.Result{}, cause, "grok-special")
			if err != tt.want {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		}
	}
}

// An error of the inner client without an HTTP status is replaced like one with a status, whatever
// it is and whatever it says: nothing of its text is returned. The cases are examples, not a list
// the code knows.
func TestSanitizeInferenceErrorReplacesUpstreamErrorsWithoutStatus(t *testing.T) {
	const secret = "stream-secret-4410"
	tests := []struct {
		name  string
		cause error
	}{
		{
			name: "stream error event",
			cause: fmt.Errorf("openai responses stream error: %w", &uniaichat.HTTPError{
				Provider: "openai_resp",
				Code:     "code-" + secret,
				Param:    "param-" + secret,
				Message:  "overloaded " + secret,
				Body:     []byte("body " + secret),
			}),
		},
		{
			name:  "http error alone, without a cause",
			cause: &uniaichat.HTTPError{Code: "server_error", Message: "overloaded " + secret},
		},
		{
			name:  "stream error event the inner client replaced",
			cause: errors.New("openai responses stream error: openai_resp: overloaded " + secret + " for Bearer [redacted]"),
		},
		{
			name:  "failed response",
			cause: errors.New("openai responses failed: " + secret),
		},
		{
			name:  "top-level error of a stream",
			cause: errors.New(`received error while streaming: {"message":"overloaded ` + secret + `"}`),
		},
		{
			name:  "incomplete response with a reason of the service",
			cause: errors.New("openai responses incomplete: " + secret),
		},
		{
			name:  "incomplete response with a known reason",
			cause: errors.New("openai responses incomplete: max_output_tokens"),
		},
		{
			name:  "answer that could not be decoded",
			cause: fmt.Errorf("decode response: %w", errors.New("invalid character 'o' in "+secret)),
		},
		{
			name:  "error of a kind nobody listed",
			cause: errors.New(secret),
		},
		{
			name:  "transport error",
			cause: errors.New("dial tcp: connection refused " + secret),
		},
		{
			name:  "metadata without a status",
			cause: llm.WrapHTTPError(errors.New("connection reset "+secret), "", llm.HTTPErrorMeta{RetryAfter: "3", Body: secret}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cost := llm.UsageCost{Total: 1}
			result, err := sanitizeInferenceResultError(context.Background(), llm.Result{Text: "partial", Usage: llm.Usage{Cost: &cost}}, tt.cause, "grok-special")
			if !errors.Is(err, errUpstreamFailure) {
				t.Fatalf("error = %v, want the generic upstream failure", err)
			}
			if result.Text != "" || result.Usage.Cost != nil {
				t.Fatalf("result = %+v, want it empty", result)
			}
			for _, leaked := range []string{secret, "overloaded", "server_error", "code-", "param-", "max_output_tokens", "incomplete", "dial tcp"} {
				if strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), leaked) {
					t.Fatalf("error leaks %q: %q", leaked, err)
				}
			}
			if errors.Unwrap(err) != nil {
				t.Fatalf("the returned error has a cause: %v", errors.Unwrap(err))
			}
			if got := withheldDebugPayload(err); strings.Contains(got, secret) || !strings.Contains(got, "xAI OAuth inference failed") {
				t.Fatalf("placeholder = %s, want the sanitised error and nothing else", got)
			}
			var httpErr *uniaichat.HTTPError
			if errors.As(err, &httpErr) {
				t.Fatal("the upstream HTTP error is still reachable from the returned error")
			}
		})
	}
	t.Run("a status seen on the wire still decides", func(t *testing.T) {
		cause := llm.WrapHTTPError(&uniaichat.HTTPError{Message: secret}, "", llm.HTTPErrorMeta{StatusCode: http.StatusForbidden})
		if _, err := sanitizeInferenceResultError(context.Background(), llm.Result{}, cause, "grok-special"); !errors.Is(err, ErrEntitlement) {
			t.Fatalf("error = %v, want ErrEntitlement", err)
		}
	})
}

// A 401 whose body repeats the bearer token reaches this package without the HTTP error (the
// inner client replaced it to drop the token). It still gets its one refresh.
func TestClientRefreshesAfterUnauthorizedThatEchoesTheToken(t *testing.T) {
	now := time.Date(2026, 7, 29, 5, 0, 0, 0, time.UTC)
	stateDir := writeUsableToken(t, now, "access-old", "refresh-old")
	var inferenceCount, refreshCount atomic.Int32
	alwaysReject := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			writeJSON(w, map[string]any{
				"issuer":                        xaiauth.DefaultIssuer,
				"device_authorization_endpoint": xaiauth.DefaultIssuer + "/oauth2/device/code",
				"token_endpoint":                xaiauth.DefaultIssuer + "/oauth2/token",
			})
		case "/oauth2/token":
			refreshCount.Add(1)
			writeJSON(w, map[string]any{
				"access_token":  "access-new",
				"refresh_token": "refresh-new",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
		case "/v1/responses":
			inferenceCount.Add(1)
			if !alwaysReject && r.Header.Get("Authorization") == "Bearer access-new" {
				writeCompletedResponse(t, w, "refreshed")
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]any{
				"error": map[string]any{
					"message": "upstream-detail " + r.Header.Get("Authorization"),
					"type":    "invalid_request_error",
					"code":    "invalid_token",
				},
			})
		default:
			http.NotFound(w, r)
		}
	})
	testhttp.WithDefaultTransport(t, handler)
	newClient := func() *Client {
		return New(Config{
			StateDir: stateDir,
			Model:    "grok-4.5",
			OAuth: xaiauth.OAuthConfig{
				ClientID:   "mistermorph-test-client",
				Scope:      testOAuthScope,
				HTTPClient: testhttp.NewClient(handler),
				Now:        func() time.Time { return now },
			},
		})
	}

	result, err := newClient().Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if err != nil || result.Text != "refreshed" {
		t.Fatalf("Chat() = (%q, %v), want the answer after one refresh", result.Text, err)
	}
	if inferenceCount.Load() != 2 || refreshCount.Load() != 1 {
		t.Fatalf("inference count = %d, refresh count = %d, want 2 and 1", inferenceCount.Load(), refreshCount.Load())
	}

	alwaysReject = true
	inferenceCount.Store(0)
	refreshCount.Store(0)
	debug := &debugRecorder{}
	_, err = newClient().Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
		DebugFn:  debug.record,
	})
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Chat() error = %v, want ErrUnauthorized", err)
	}
	debug.assertWithheld(t, 2, "upstream-detail", "access-", "refresh-", "invalid_token")
	if strings.Contains(err.Error(), "access-") || strings.Contains(err.Error(), "upstream-detail") {
		t.Fatalf("error leaks the response: %q", err)
	}
	if inferenceCount.Load() != 2 || refreshCount.Load() != 1 {
		t.Fatalf("inference count = %d, refresh count = %d, want 2 and 1", inferenceCount.Load(), refreshCount.Load())
	}
}

func TestFormatRetryAfter(t *testing.T) {
	tests := []struct {
		name         string
		retryAfter   string
		retryAfterMS string
		want         string
	}{
		{name: "absent"},
		{name: "seconds", retryAfter: " 12 ", want: "12s"},
		{name: "fractional seconds", retryAfter: "0.5", want: "500ms"},
		{name: "duration in milliseconds", retryAfter: "250ms", want: "250ms"},
		{name: "duration in seconds", retryAfter: "1.5s", want: "1.5s"},
		{name: "duration in minutes", retryAfter: "2m", want: "2m0s"},
		{name: "milliseconds header", retryAfterMS: "250", want: "250ms"},
		{name: "milliseconds header first", retryAfter: "30", retryAfterMS: "1750", want: "1.75s"},
		{name: "malformed milliseconds fall back to seconds", retryAfter: "30", retryAfterMS: "soon", want: "30s"},
		{name: "zero", retryAfter: "0"},
		{name: "negative seconds", retryAfter: "-5"},
		{name: "negative duration", retryAfter: "-250ms"},
		{name: "not a number", retryAfter: "NaN"},
		{name: "too large", retryAfter: "1e300"},
		{name: "malformed", retryAfter: "in a while"},
		{name: "unit alone", retryAfter: "ms"},
		{name: "date in the past", retryAfter: "Wed, 21 Oct 2015 07:28:00 GMT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatRetryAfter(tt.retryAfter, tt.retryAfterMS); got != tt.want {
				t.Fatalf("formatRetryAfter(%q, %q) = %q, want %q", tt.retryAfter, tt.retryAfterMS, got, tt.want)
			}
		})
	}
	t.Run("date ahead", func(t *testing.T) {
		deadline := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
		got := formatRetryAfter(deadline, "")
		wait, err := time.ParseDuration(got)
		if err != nil || wait < 80*time.Second || wait > 91*time.Second {
			t.Fatalf("formatRetryAfter(%q) = %q, want about 1m30s", deadline, got)
		}
	})
}

// Responses of the mocked endpoint go through uniai's mapping and the inner client before they
// are turned into what the user reads.
func TestClientMapsUpstreamResponsesWithoutLeakingThem(t *testing.T) {
	const bodySecret = "body-secret-7781"
	tests := []struct {
		name   string
		status int
		header map[string]string
		want   []string
		wantIs error
	}{
		{
			name:   "rate limit in seconds",
			status: http.StatusTooManyRequests,
			header: map[string]string{"Retry-After": "12"},
			want:   []string{"HTTP 429", "retry after 12s"},
		},
		{
			name:   "rate limit in milliseconds",
			status: http.StatusTooManyRequests,
			header: map[string]string{"Retry-After-Ms": "250"},
			want:   []string{"HTTP 429", "retry after 250ms"},
		},
		{
			name:   "milliseconds before seconds",
			status: http.StatusTooManyRequests,
			header: map[string]string{"Retry-After": "30", "Retry-After-Ms": "1750"},
			want:   []string{"HTTP 429", "retry after 1.75s"},
		},
		{
			name:   "rate limit with unreadable advice",
			status: http.StatusTooManyRequests,
			header: map[string]string{"Retry-After": "later, " + bodySecret},
			want:   []string{"HTTP 429"},
		},
		{
			name:   "forbidden",
			status: http.StatusForbidden,
			want:   []string{"entitlement"},
			wantIs: ErrEntitlement,
		},
		{
			name:   "model unavailable",
			status: http.StatusNotFound,
			want:   []string{`"grok-special"`, "available model"},
		},
	}
	type mode struct {
		name   string
		stream bool
	}
	for _, tt := range tests {
		for _, m := range []mode{{name: "plain"}, {name: "streamed", stream: true}} {
			t.Run(tt.name+"/"+m.name, func(t *testing.T) {
				now := time.Date(2026, 7, 29, 6, 0, 0, 0, time.UTC)
				stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
				var inferenceCount atomic.Int32
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					inferenceCount.Add(1)
					for k, v := range tt.header {
						w.Header().Set(k, v)
					}
					w.WriteHeader(tt.status)
					writeJSON(w, map[string]any{
						"error": map[string]any{
							"message": "refused " + bodySecret + " for " + r.Header.Get("Authorization"),
							"type":    "some_error",
							"code":    "code-" + bodySecret,
						},
					})
				})
				testhttp.WithDefaultTransport(t, handler)

				client := New(Config{
					StateDir: stateDir,
					Model:    "grok-special",
					OAuth: xaiauth.OAuthConfig{
						ClientID: "mistermorph-test-client",
						Scope:    testOAuthScope,
						Now:      func() time.Time { return now },
					},
				})
				debug := &debugRecorder{}
				req := llm.Request{
					Messages: []llm.Message{{Role: "user", Content: "hello"}},
					DebugFn:  debug.record,
				}
				var events []llm.StreamEvent
				if m.stream {
					req.OnStream = func(event llm.StreamEvent) error {
						events = append(events, event)
						return nil
					}
				}
				result, err := client.Chat(context.Background(), req)
				if err == nil {
					t.Fatal("Chat() error = nil")
				}
				if len(events) != 0 {
					t.Fatalf("stream events = %#v, want none for a refused request", events)
				}
				debug.assertWithheld(t, 1, bodySecret, "access-secret", "refresh-secret", "refused", "some_error")
				if got := inferenceCount.Load(); got != 1 {
					t.Fatalf("inference count = %d, want 1 (no refresh, no retry)", got)
				}
				if result.Usage.Cost != nil {
					t.Fatalf("cost = %+v, want none", result.Usage.Cost)
				}
				for _, want := range tt.want {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("error = %q, want %q", err, want)
					}
				}
				if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
					t.Fatalf("error = %v, want %v", err, tt.wantIs)
				}
				for _, secret := range []string{bodySecret, "access-secret", "refresh-secret", "refused"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("error leaks %q: %q", secret, err)
					}
				}
				if strings.Contains(err.Error(), "retry after") != (len(tt.want) > 1 && strings.Contains(tt.want[1], "retry after")) {
					t.Fatalf("error = %q, retry advice does not match the response", err)
				}
			})
		}
	}
}

// debugRecorder keeps what a request wrote to its debug callback.
type debugRecorder struct {
	entries []heldDebug
}

func (d *debugRecorder) record(label, payload string) {
	d.entries = append(d.entries, heldDebug{label: label, payload: payload})
}

func (d *debugRecorder) labels() []string {
	out := make([]string, 0, len(d.entries))
	for _, entry := range d.entries {
		out = append(out, entry.label)
	}
	return out
}

// assertWithheld checks the debug output of a call that failed: it holds the requests that were
// sent as they were, a placeholder under each label of the failed responses, and none of leaked.
func (d *debugRecorder) assertWithheld(t *testing.T, wantRequests int, leaked ...string) {
	t.Helper()
	requests, withheld := 0, 0
	for _, entry := range d.entries {
		for _, text := range leaked {
			if strings.Contains(entry.payload, text) || strings.Contains(entry.label, text) {
				t.Fatalf("debug output %q leaks %q: %s", entry.label, text, entry.payload)
			}
		}
		if strings.HasSuffix(entry.label, ".request") {
			requests++
			if !strings.Contains(entry.payload, `"model"`) {
				t.Fatalf("request debug output was not passed on: %s", entry.payload)
			}
			continue
		}
		if !strings.Contains(entry.payload, `"withheld"`) {
			t.Fatalf("debug output %q of a failed request was passed on: %s", entry.label, entry.payload)
		}
		withheld++
	}
	if requests != wantRequests {
		t.Fatalf("debug labels = %v, want %d request(s)", d.labels(), wantRequests)
	}
	// The inner layers report a failure under the response label and the error label at least.
	if withheld < 2*wantRequests {
		t.Fatalf("debug labels = %v, want the failure reported (as placeholders)", d.labels())
	}
	joined := strings.Join(d.labels(), " ")
	for _, label := range []string{"openai.responses.response", "openai_resp.chat.error"} {
		if !strings.Contains(joined, label) {
			t.Fatalf("debug labels = %v, want %q among them", d.labels(), label)
		}
	}
}

// The service can fail after it answered 200: with an error event in the stream, with an error
// object that is not an event of the Responses API at all, or with a response that ends as failed
// or incomplete. None has an HTTP status, and what the service wrote reaches neither the returned
// error, nor the debug output, nor the stream handler, whether the caller streams or not.
func TestClientHidesUpstreamErrorsWithoutStatus(t *testing.T) {
	const marker = "stream-marker-9920"
	ended := func(status string, extra map[string]any) func(t *testing.T, w http.ResponseWriter, r *http.Request) {
		return func(t *testing.T, w http.ResponseWriter, r *http.Request) {
			response := map[string]any{
				"id":     "resp_" + status,
				"model":  "grok-4.5",
				"object": "response",
				"status": status,
				"output": []any{},
			}
			for k, v := range extra {
				response[k] = v
			}
			writeSSEJSON(t, w, map[string]any{
				"type":            "response." + status,
				"sequence_number": 2,
				"response":        response,
			})
		}
	}
	tests := []struct {
		name  string
		write func(t *testing.T, w http.ResponseWriter, r *http.Request)
	}{
		{
			name: "stream error event",
			write: func(t *testing.T, w http.ResponseWriter, r *http.Request) {
				writeSSEJSON(t, w, map[string]any{
					"type":            "error",
					"sequence_number": 2,
					"code":            "code-" + marker,
					"param":           "param-" + marker,
					"message":         "overloaded " + marker,
				})
			},
		},
		{
			name: "stream error event that repeats the token",
			write: func(t *testing.T, w http.ResponseWriter, r *http.Request) {
				writeSSEJSON(t, w, map[string]any{
					"type":            "error",
					"sequence_number": 2,
					"code":            "server_error",
					"message":         "overloaded " + marker + " for " + r.Header.Get("Authorization"),
				})
			},
		},
		{
			name: "top-level error object",
			write: func(t *testing.T, w http.ResponseWriter, r *http.Request) {
				writeSSEJSON(t, w, map[string]any{
					"error": map[string]any{"message": "overloaded " + marker},
				})
			},
		},
		{
			name: "top-level error object that repeats the token",
			write: func(t *testing.T, w http.ResponseWriter, r *http.Request) {
				writeSSEJSON(t, w, map[string]any{
					"error": map[string]any{"message": "overloaded " + marker + " for " + r.Header.Get("Authorization")},
				})
			},
		},
		{
			name: "failed response",
			write: ended("failed", map[string]any{
				"error": map[string]any{"code": "server_error", "message": "failed " + marker},
			}),
		},
		{
			name: "incomplete response with a reason of the service",
			write: ended("incomplete", map[string]any{
				"incomplete_details": map[string]any{"reason": "overloaded " + marker},
			}),
		},
		{
			name: "event that cannot be decoded",
			write: func(t *testing.T, w http.ResponseWriter, r *http.Request) {
				if _, err := io.WriteString(w, "data: {\"type\":\"response.completed\", overloaded "+marker+"\n\n"); err != nil {
					t.Errorf("write: %v", err)
				}
			},
		},
	}
	for _, tt := range tests {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", tt.name, stream), func(t *testing.T) {
				now := time.Date(2026, 7, 29, 6, 30, 0, 0, time.UTC)
				stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
				var inferenceCount atomic.Int32
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					inferenceCount.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					writeSSEJSON(t, w, map[string]any{
						"type":            "response.output_text.delta",
						"output_index":    0,
						"content_index":   0,
						"sequence_number": 1,
						"item_id":         "msg_1",
						"delta":           "partial answer",
						"logprobs":        []any{},
					})
					tt.write(t, w, r)
				})
				testhttp.WithDefaultTransport(t, handler)

				client := New(Config{
					StateDir: stateDir,
					Model:    "grok-special",
					OAuth: xaiauth.OAuthConfig{
						ClientID: "mistermorph-test-client",
						Scope:    testOAuthScope,
						Now:      func() time.Time { return now },
					},
				})
				debug := &debugRecorder{}
				req := llm.Request{
					Messages: []llm.Message{{Role: "user", Content: "hello"}},
					DebugFn:  debug.record,
				}
				var events []llm.StreamEvent
				if stream {
					req.OnStream = func(event llm.StreamEvent) error {
						events = append(events, event)
						return nil
					}
				}
				result, err := client.Chat(context.Background(), req)
				if err != errUpstreamFailure {
					t.Fatalf("Chat() error = %v, want the generic upstream failure", err)
				}
				if result.Text != "" || result.Usage.Cost != nil {
					t.Fatalf("result = %+v, want it empty", result)
				}
				leaked := []string{marker, "overloaded", "server_error", "access-secret", "refresh-secret", "incomplete:", "while streaming"}
				for _, text := range leaked {
					if strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), text) {
						t.Fatalf("error leaks %q: %q", text, err)
					}
					if strings.Contains(fmt.Sprintf("%+v", events), text) {
						t.Fatalf("stream events leak %q: %+v", text, events)
					}
				}
				debug.assertWithheld(t, 1, leaked...)
				if got := inferenceCount.Load(); got != 1 {
					t.Fatalf("inference count = %d, want 1 (no refresh, no retry)", got)
				}
			})
		}
	}
}

// A request this side stops (a cancelled context, the request timeout) ends in that context error
// as the inner client returned it, and its debug output is still withheld.
func TestClientPassesOnLocalStops(t *testing.T) {
	const marker = "stop-marker-3307"
	tests := []struct {
		name    string
		timeout time.Duration
		want    error
		text    string
	}{
		{name: "cancelled", want: context.Canceled, text: "context canceled"},
		{name: "deadline", timeout: 40 * time.Millisecond, want: context.DeadlineExceeded, text: "context deadline exceeded"},
	}
	for _, tt := range tests {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", tt.name, stream), func(t *testing.T) {
				now := time.Date(2026, 7, 29, 6, 40, 0, 0, time.UTC)
				stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					writeSSEJSON(t, w, map[string]any{
						"type":            "response.output_text.delta",
						"output_index":    0,
						"content_index":   0,
						"sequence_number": 1,
						"item_id":         "msg_1",
						"delta":           "partial " + marker,
						"logprobs":        []any{},
					})
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
					if tt.timeout == 0 {
						cancel()
					}
					select {
					case <-r.Context().Done():
					case <-time.After(5 * time.Second):
					}
				})
				testhttp.WithDefaultTransport(t, handler)
				client := New(Config{
					StateDir:       stateDir,
					RequestTimeout: tt.timeout,
					OAuth: xaiauth.OAuthConfig{
						ClientID: "mistermorph-test-client",
						Scope:    testOAuthScope,
						Now:      func() time.Time { return now },
					},
				})
				debug := &debugRecorder{}
				req := llm.Request{
					Messages: []llm.Message{{Role: "user", Content: "hello"}},
					DebugFn:  debug.record,
				}
				if stream {
					req.OnStream = func(llm.StreamEvent) error { return nil }
				}
				start := time.Now()
				result, err := client.Chat(ctx, req)
				if !errors.Is(err, tt.want) {
					t.Fatalf("Chat() error = %v, want %v", err, tt.want)
				}
				if err == errUpstreamFailure {
					t.Fatalf("Chat() error = %v, a local stop was replaced", err)
				}
				if elapsed := time.Since(start); elapsed > 3*time.Second {
					t.Fatalf("Chat() took %s, want it to stop with the context", elapsed)
				}
				if result.Text != "" || result.Usage.Cost != nil {
					t.Fatalf("result = %+v, want it empty", result)
				}
				placeholders := 0
				for _, entry := range debug.entries {
					if strings.HasSuffix(entry.label, ".request") {
						continue
					}
					if strings.Contains(entry.payload, marker) || !strings.Contains(entry.payload, `"withheld"`) {
						t.Fatalf("debug output %q of a stopped request was passed on: %s", entry.label, entry.payload)
					}
					if !strings.Contains(entry.payload, `"error":"`+tt.text+`"`) {
						t.Fatalf("placeholder %q = %s, want it to name %q and nothing else", entry.label, entry.payload, tt.text)
					}
					placeholders++
				}
				if placeholders == 0 {
					t.Fatalf("debug labels = %v, want the stop reported (as placeholders)", debug.labels())
				}
			})
		}
	}
}

// A request that succeeds keeps its debug output, the response included.
func TestClientPassesOnDebugOutputOfAnAnswer(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", stream), func(t *testing.T) {
			now := time.Date(2026, 7, 29, 6, 45, 0, 0, time.UTC)
			stateDir := writeUsableToken(t, now, "access-secret", "refresh-secret")
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeCompletedResponse(t, w, "the answer")
			})
			testhttp.WithDefaultTransport(t, handler)
			client := New(Config{
				StateDir: stateDir,
				OAuth: xaiauth.OAuthConfig{
					ClientID: "mistermorph-test-client",
					Scope:    testOAuthScope,
					Now:      func() time.Time { return now },
				},
			})
			debug := &debugRecorder{}
			req := llm.Request{
				Messages: []llm.Message{{Role: "user", Content: "hello"}},
				DebugFn:  debug.record,
			}
			if stream {
				req.OnStream = func(llm.StreamEvent) error { return nil }
			}
			if _, err := client.Chat(context.Background(), req); err != nil {
				t.Fatalf("Chat() error = %v", err)
			}
			if len(debug.entries) < 2 || debug.entries[0].label != "openai.responses.request" {
				t.Fatalf("debug labels = %v, want the request first", debug.labels())
			}
			var response string
			for _, entry := range debug.entries {
				if strings.Contains(entry.payload, "access-secret") {
					t.Fatalf("debug output %q holds the token", entry.label)
				}
				if strings.Contains(entry.payload, `"withheld"`) {
					t.Fatalf("debug output %q of an answer was withheld", entry.label)
				}
				if entry.label == "openai.responses.response" {
					response = entry.payload
				}
			}
			if !strings.Contains(response, "the answer") {
				t.Fatalf("debug labels = %v, response = %q, want the answer in it", debug.labels(), response)
			}
		})
	}
}

func TestDebugGate(t *testing.T) {
	const secret = "gate-secret"
	t.Run("nobody listens", func(t *testing.T) {
		gate := newDebugGate(nil)
		if gate.debugFn() != nil {
			t.Fatal("debugFn() is not nil without a listener")
		}
		gate.finish(errors.New("ignored"))
	})
	t.Run("an attempt that was retried is withheld, the answer is not", func(t *testing.T) {
		debug := &debugRecorder{}
		gate := newDebugGate(debug.record)
		emit := gate.debugFn()
		emit("openai.responses.request", `{"model":"a"}`)
		emit("openai.responses.response", "400 "+secret)
		emit("openai.responses.response.raw_text", "HTTP/1.1 400 "+secret)
		emit("openai.responses.request", `{"model":"b"}`)
		emit("tool_emulation.start", "started")
		emit("openai.responses.response", "answer")
		if len(debug.entries) != 5 {
			t.Fatalf("debug labels = %v, want the answer held until the call ends", debug.labels())
		}
		gate.finish(nil)
		want := []heldDebug{
			{"openai.responses.request", `{"model":"a"}`},
			{"openai.responses.response", withheldDebugPayload(nil)},
			{"openai.responses.response.raw_text", withheldDebugPayload(nil)},
			{"openai.responses.request", `{"model":"b"}`},
			{"tool_emulation.start", "started"},
			{"openai.responses.response", "answer"},
		}
		if fmt.Sprint(debug.entries) != fmt.Sprint(want) {
			t.Fatalf("debug output = %v, want %v", debug.entries, want)
		}
	})
	t.Run("a call that fails is withheld under every label", func(t *testing.T) {
		debug := &debugRecorder{}
		gate := newDebugGate(debug.record)
		emit := gate.debugFn()
		emit("openai.responses.request", `{"model":"a"}`)
		for _, label := range []string{
			"openai.responses.response",
			"openai.responses.response.raw_text",
			"openai.responses.stream.partial",
			"openai.chat.stream.raw_error",
			"openai_resp.chat.error",
			"a.label.nobody.knows",
		} {
			emit(label, secret)
		}
		gate.finish(ErrEntitlement)
		emit("late.label", secret)
		if len(debug.entries) != 8 {
			t.Fatalf("debug labels = %v, want all 8", debug.labels())
		}
		for _, entry := range debug.entries[1:] {
			if strings.Contains(entry.payload, secret) || !strings.Contains(entry.payload, `"withheld"`) {
				t.Fatalf("debug output %q = %s, want a placeholder", entry.label, entry.payload)
			}
		}
		if !strings.Contains(debug.entries[1].payload, "entitlement") {
			t.Fatalf("placeholder = %s, want the sanitised error in it", debug.entries[1].payload)
		}
	})
	t.Run("a placeholder never quotes an error this package did not write", func(t *testing.T) {
		for _, err := range []error{
			errors.New("received error while streaming: " + secret),
			fmt.Errorf("openai responses incomplete: %s", secret),
			&uniaichat.HTTPError{StatusCode: http.StatusForbidden, Message: secret, Body: []byte(secret)},
			fmt.Errorf("%s: %w", secret, context.Canceled),
			fmt.Errorf("%s: %w", secret, context.DeadlineExceeded),
			fmt.Errorf("%s: %w", secret, ErrUnauthorized),
			fmt.Errorf("%s: %w", secret, errUpstreamFailure),
		} {
			debug := &debugRecorder{}
			gate := newDebugGate(debug.record)
			emit := gate.debugFn()
			emit("openai.responses.request", `{"model":"a"}`)
			emit("openai.responses.response", secret)
			gate.finish(err)
			if len(debug.entries) != 2 {
				t.Fatalf("debug labels = %v, want 2", debug.labels())
			}
			if got := debug.entries[1].payload; strings.Contains(got, secret) || !strings.Contains(got, `"withheld"`) {
				t.Fatalf("placeholder for %T = %s, want none of the error text", err, got)
			}
		}
	})
	t.Run("a placeholder names the errors this package wrote and local stops", func(t *testing.T) {
		for _, tt := range []struct {
			err  error
			want string
		}{
			{ErrUnauthorized, ErrUnauthorized.Error()},
			{ErrEntitlement, ErrEntitlement.Error()},
			{errUpstreamFailure, errUpstreamFailure.Error()},
			{&inferenceError{text: "xAI OAuth inference failed with HTTP 502"}, "xAI OAuth inference failed with HTTP 502"},
			{context.Canceled, "context canceled"},
			{fmt.Errorf("Post %q: %w", "https://api.x.ai/v1/responses", context.DeadlineExceeded), "context deadline exceeded"},
		} {
			var payload map[string]any
			if err := json.Unmarshal([]byte(withheldDebugPayload(tt.err)), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["error"] != tt.want {
				t.Fatalf("placeholder error for %v = %v, want %q", tt.err, payload["error"], tt.want)
			}
		}
	})
}

func writeUsableToken(t *testing.T, now time.Time, accessToken, refreshToken string) string {
	t.Helper()
	stateDir := t.TempDir()
	if err := xaiauth.WriteToken(stateDir, xaiauth.Token{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    "Bearer",
		ExpiresAt:    now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	return stateDir
}

func writeCompletedResponse(t *testing.T, w http.ResponseWriter, text string) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	payload := map[string]any{
		"type":            "response.completed",
		"sequence_number": 1,
		"response": map[string]any{
			"id":                  "resp_123",
			"model":               "grok-4.5",
			"object":              "response",
			"parallel_tool_calls": true,
			"status":              "completed",
			"output": []any{map[string]any{
				"id":     "msg_1",
				"type":   "message",
				"role":   "assistant",
				"status": "completed",
				"content": []any{map[string]any{
					"type":        "output_text",
					"text":        text,
					"annotations": []any{},
				}},
			}},
			"usage": map[string]any{
				"input_tokens":         2,
				"input_tokens_details": map[string]any{},
				"output_tokens":        1,
				"output_tokens_details": map[string]any{
					"reasoning_tokens": 0,
				},
				"total_tokens": 3,
			},
			"text": map[string]any{
				"format": map[string]any{"type": "text"},
			},
		},
	}
	writeSSEJSON(t, w, payload)
}

func writeCompletedToolCallResponse(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	payload := map[string]any{
		"type":            "response.completed",
		"sequence_number": 1,
		"response": map[string]any{
			"id":                  "resp_tool_1",
			"model":               "grok-4.5",
			"object":              "response",
			"parallel_tool_calls": true,
			"status":              "completed",
			"output": []any{map[string]any{
				"id":        "fc_1",
				"type":      "function_call",
				"call_id":   "call_weather_1",
				"name":      "weather",
				"arguments": `{"city":"Tokyo"}`,
				"status":    "completed",
			}},
			"usage": map[string]any{
				"input_tokens":         8,
				"input_tokens_details": map[string]any{},
				"output_tokens":        3,
				"output_tokens_details": map[string]any{
					"reasoning_tokens": 0,
				},
				"total_tokens": 11,
			},
			"text": map[string]any{
				"format": map[string]any{"type": "text"},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(append(append([]byte("data: "), raw...), []byte("\n\n")...)); err != nil {
		t.Fatal(err)
	}
}

func writeSSEJSON(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(append(append([]byte("data: "), raw...), []byte("\n\n")...)); err != nil {
		t.Fatal(err)
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func TestClientChatAppliesMinRequestTimeout(t *testing.T) {
	for _, tt := range []struct {
		name         string
		profile, min time.Duration
		want         time.Duration
	}{
		{"profile only", 90 * time.Second, 0, 90 * time.Second},
		{"minimum raises profile", 90 * time.Second, 300 * time.Second, 300 * time.Second},
		{"longer profile is kept", 600 * time.Second, 300 * time.Second, 600 * time.Second},
		{"minimum without profile", 0, 300 * time.Second, 300 * time.Second},
		{"neither", 0, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var called, hasDeadline bool
			var remaining time.Duration
			testhttp.WithDefaultTransport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				var deadline time.Time
				if deadline, hasDeadline = r.Context().Deadline(); hasDeadline {
					remaining = time.Until(deadline)
				}
				w.WriteHeader(http.StatusBadRequest)
			}))
			now := time.Date(2026, 7, 29, 5, 0, 0, 0, time.UTC)
			client := New(Config{
				StateDir:       writeUsableToken(t, now, "access", "refresh"),
				RequestTimeout: tt.profile,
				OAuth: xaiauth.OAuthConfig{
					ClientID: "mistermorph-test-client",
					Scope:    testOAuthScope,
					Now:      func() time.Time { return now },
				},
			})
			_, err := client.Chat(context.Background(), llm.Request{
				Messages:          []llm.Message{{Role: "user", Content: "hello"}},
				MinRequestTimeout: tt.min,
			})
			if !called {
				t.Fatalf("no request was sent: %v", err)
			}
			if tt.want == 0 {
				if hasDeadline {
					t.Fatalf("request deadline in %s, want none", remaining)
				}
				return
			}
			if !hasDeadline || remaining > tt.want || remaining < tt.want-30*time.Second {
				t.Fatalf("request deadline in %s (set: %v), want %s", remaining, hasDeadline, tt.want)
			}
		})
	}
}
