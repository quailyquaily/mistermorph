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
			result, err := sanitizeInferenceResultError(llm.Result{Text: "partial", Usage: llm.Usage{Cost: &llm.UsageCost{Total: cost}}}, cause, "grok-special")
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

func TestIsUnauthorizedReadsWrappedHTTPError(t *testing.T) {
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
			if got := isUnauthorized(tt.err); got != tt.want {
				t.Fatalf("isUnauthorized() = %v, want %v", got, tt.want)
			}
		})
	}
}

// An error event of a stream is an HTTP error without a status: it is passed on as it is, like
// any error that is not an HTTP answer.
func TestSanitizeInferenceErrorPassesOnErrorsWithoutStatus(t *testing.T) {
	for _, cause := range []error{
		fmt.Errorf("openai responses stream error: %w", &uniaichat.HTTPError{Provider: "openai_resp", Code: "server_error", Message: "overloaded"}),
		context.DeadlineExceeded,
		errors.New("dial tcp: connection refused"),
	} {
		cost := llm.UsageCost{Total: 1}
		result, err := sanitizeInferenceResultError(llm.Result{Usage: llm.Usage{Cost: &cost}}, cause, "grok-special")
		if err != cause {
			t.Fatalf("error = %v, want %v unchanged", err, cause)
		}
		if result.Usage.Cost != nil {
			t.Fatal("cost was kept")
		}
	}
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
	_, err = newClient().Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Chat() error = %v, want ErrUnauthorized", err)
	}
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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			result, err := client.Chat(context.Background(), llm.Request{
				Messages: []llm.Message{{Role: "user", Content: "hello"}},
			})
			if err == nil {
				t.Fatal("Chat() error = nil")
			}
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
