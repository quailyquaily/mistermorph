package codex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/codexauth"
	"github.com/quailyquaily/mistermorph/internal/testhttp"
	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
)

// legacyJSONMap mirrors goutils structs.JSONMap and caller-defined named option maps.
type legacyJSONMap map[string]any

func TestPrepareCodexRequestMovesSystemMessagesToInstructions(t *testing.T) {
	req := llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "system prompt"},
			{Role: "developer", Content: "developer prompt"},
			{Role: "user", Content: "hello"},
		},
		Parameters: map[string]any{
			"openai": map[string]any{
				"parallel_tool_calls": true,
			},
		},
	}

	got, err := prepareCodexRequest(req)
	if err != nil {
		t.Fatalf("prepareCodexRequest() error = %v", err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	options, ok := got.Parameters["openai"].(map[string]any)
	if !ok {
		t.Fatalf("openai options type = %T", got.Parameters["openai"])
	}
	if options["instructions"] != "system prompt\n\ndeveloper prompt" {
		t.Fatalf("instructions = %q", options["instructions"])
	}
	if options["store"] != false {
		t.Fatalf("store = %#v", options["store"])
	}
	if options["parallel_tool_calls"] != true {
		t.Fatalf("existing option lost: %#v", options["parallel_tool_calls"])
	}
}

func TestPrepareCodexRequestLeavesCompatibilityFilteringToUniai(t *testing.T) {
	got, err := prepareCodexRequest(llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "system prompt"},
			{Role: "user", Content: "hello"},
		},
		Parameters: map[string]any{
			"max_tokens":  1024,
			"temperature": 0.2,
			"openai": map[string]any{
				"prompt_cache_key":        "mistermorph",
				"prompt_cache_retention":  "24h",
				"prompt_cache_options":    map[string]any{"mode": "explicit"},
				"max_output_tokens":       512,
				"reasoning_budget_tokens": 4096,
			},
		},
	})
	if err != nil {
		t.Fatalf("prepareCodexRequest() error = %v", err)
	}
	options, ok := got.Parameters["openai"].(map[string]any)
	if !ok {
		t.Fatalf("openai options type = %T", got.Parameters["openai"])
	}
	if got.Parameters["max_tokens"] != 1024 || got.Parameters["temperature"] != 0.2 {
		t.Fatalf("shared compatibility fields changed: %#v", got.Parameters)
	}
	for _, key := range []string{
		"prompt_cache_key",
		"prompt_cache_retention",
		"prompt_cache_options",
		"max_output_tokens",
		"reasoning_budget_tokens",
	} {
		if _, ok := options[key]; !ok {
			t.Fatalf("%s should be preserved for uniai filtering: %#v", key, options)
		}
	}
}

func TestPrepareCodexRequestLeavesJSONModeToUniai(t *testing.T) {
	got, err := prepareCodexRequest(llm.Request{
		ForceJSON: true,
		Messages: []llm.Message{
			{Role: "system", Content: "system prompt"},
			{Role: "user", Content: "hello"},
		},
		Parameters: map[string]any{
			"max_tokens":  1024,
			"temperature": 0,
			"openai": map[string]any{
				"max_output_tokens": 512,
			},
		},
		Tools: []llm.Tool{{
			Name:           "read_file",
			ParametersJSON: `{"type":"object","properties":{"path":{"type":"string"}}}`,
		}},
	})
	if err != nil {
		t.Fatalf("prepareCodexRequest() error = %v", err)
	}
	options, ok := got.Parameters["openai"].(map[string]any)
	if !ok {
		t.Fatalf("openai options type = %T", got.Parameters["openai"])
	}
	if _, ok := options["response_format"]; ok {
		t.Fatalf("response_format should be added by the shared uniai adapter: %#v", options)
	}
	if len(got.Messages) != 1 || got.Messages[0].Content != "hello" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	if got.Parameters["max_tokens"] != 1024 || got.Parameters["temperature"] != 0 {
		t.Fatalf("shared options changed: %#v", got.Parameters)
	}
	if options["max_output_tokens"] != 512 {
		t.Fatalf("max_output_tokens changed: %#v", options)
	}
}

func TestClientUsesOpenAICodexTransport(t *testing.T) {
	stateDir := t.TempDir()
	if err := codexauth.WriteToken(stateDir, codexauth.Token{
		AccessToken: "access-token",
		AccountID:   "account-id",
		ExpiresAt:   time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatalf("WriteToken() error = %v", err)
	}

	type capturedRequest struct {
		Path      string
		Auth      string
		AccountID string
		Payload   map[string]any
		Err       error
	}
	captured := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		err := json.NewDecoder(r.Body).Decode(&payload)
		select {
		case captured <- capturedRequest{
			Path:      r.URL.Path,
			Auth:      r.Header.Get("Authorization"),
			AccountID: r.Header.Get("ChatGPT-Account-ID"),
			Payload:   payload,
			Err:       err,
		}:
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"stop after capture"}}`))
	}))
	defer server.Close()

	client := New(Config{
		Endpoint: server.URL,
		Model:    "gpt-5.5",
		StateDir: stateDir,
	})
	_, chatErr := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "system prompt"},
			{Role: "user", Content: "hello"},
		},
		Parameters: map[string]any{
			"temperature": 0.2,
			"max_tokens":  512,
			"openai": map[string]any{
				"prompt_cache_options": map[string]any{"mode": "explicit"},
			},
		},
	})

	select {
	case got := <-captured:
		if got.Err != nil {
			t.Fatalf("decode request: %v", got.Err)
		}
		if got.Path != "/v1/responses" {
			t.Fatalf("path = %q, want /v1/responses", got.Path)
		}
		if got.Auth != "Bearer access-token" || got.AccountID != "account-id" {
			t.Fatalf("auth headers = authorization %q, account %q", got.Auth, got.AccountID)
		}
		for _, key := range []string{"temperature", "max_output_tokens", "prompt_cache_options"} {
			if _, ok := got.Payload[key]; ok {
				t.Fatalf("unexpected %s in Codex request: %#v", key, got.Payload[key])
			}
		}
		if got.Payload["instructions"] != "system prompt" || got.Payload["store"] != false {
			t.Fatalf("Codex request metadata = %#v", got.Payload)
		}
	case <-time.After(time.Second):
		t.Fatalf("Codex request did not reach the configured endpoint: %v", chatErr)
	}
}

func TestClientUsesAPIKeyForCustomEndpoint(t *testing.T) {
	captured := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case captured <- r.Header.Clone():
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"stop after capture"}}`))
	}))
	defer server.Close()

	client := New(Config{
		Endpoint: server.URL,
		APIKey:   "provider-key",
		Model:    "gpt-5.5",
		StateDir: t.TempDir(),
		Headers:  map[string]string{"ChatGPT-Account-ID": "must-not-be-sent"},
	})
	_, chatErr := client.Chat(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: "system", Content: "system prompt"},
		{Role: "user", Content: "hello"},
	}})

	select {
	case headers := <-captured:
		if got := headers.Get("Authorization"); got != "Bearer provider-key" {
			t.Fatalf("Authorization = %q, want provider API key", got)
		}
		if got := headers.Get("ChatGPT-Account-ID"); got != "" {
			t.Fatalf("ChatGPT-Account-ID = %q, want empty for API key auth", got)
		}
	case <-time.After(time.Second):
		t.Fatalf("Codex request did not reach the configured endpoint: %v", chatErr)
	}
}

func TestPrepareCodexRequestRequiresInstructions(t *testing.T) {
	_, err := prepareCodexRequest(llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if err == nil || !strings.Contains(err.Error(), "requires") {
		t.Fatalf("error = %v", err)
	}
}

func TestPrepareCodexRequestCapsInstructions(t *testing.T) {
	longPrompt := strings.Repeat("a", codexInstructionsMaxBytes) + "尾部"
	got, err := prepareCodexRequest(llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: longPrompt},
			{Role: "user", Content: "hello"},
		},
	})
	if err != nil {
		t.Fatalf("prepareCodexRequest() error = %v", err)
	}
	options, ok := got.Parameters["openai"].(map[string]any)
	if !ok {
		t.Fatalf("openai options type = %T", got.Parameters["openai"])
	}
	instructions, _ := options["instructions"].(string)
	if len(instructions) > codexInstructionsMaxBytes {
		t.Fatalf("instructions length = %d, want <= %d", len(instructions), codexInstructionsMaxBytes)
	}
	if len(got.Messages) != 2 || got.Messages[0].Role != "system" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	if !strings.Contains(got.Messages[0].Content, "尾部") {
		t.Fatalf("overflow message missing tail: %+v", got.Messages[0])
	}
}

func TestPrepareCodexRequestOptionShapesAndCallerImmutability(t *testing.T) {
	type marker struct{ id string }
	ptrVal := &marker{id: "identity"}

	t.Run("nil parameters", func(t *testing.T) {
		got, err := prepareCodexRequest(llm.Request{
			Messages: []llm.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", Content: "hi"},
			},
		})
		if err != nil {
			t.Fatalf("prepareCodexRequest() error = %v", err)
		}
		opts, ok := got.Parameters["openai"].(map[string]any)
		if !ok {
			t.Fatalf("openai options type = %T, want map[string]any", got.Parameters["openai"])
		}
		if opts["instructions"] != "sys" || opts["store"] != false || len(opts) != 2 {
			t.Fatalf("options = %#v", opts)
		}
	})

	t.Run("nil and non-map openai entries", func(t *testing.T) {
		var typedNilLegacy legacyJSONMap
		var typedNilUniai uniaiapi.JSONMap
		var typedNilPlain map[string]any
		for _, tc := range []struct {
			name string
			raw  any
		}{
			{"untyped nil", nil},
			{"typed nil plain map", typedNilPlain},
			{"typed nil uniai JSONMap", typedNilUniai},
			{"typed nil legacy JSONMap", typedNilLegacy},
			{"non-map value", "not-a-map"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				origParams := map[string]any{"openai": tc.raw}
				got, err := prepareCodexRequest(llm.Request{
					Messages: []llm.Message{
						{Role: "system", Content: "sys"},
						{Role: "user", Content: "hi"},
					},
					Parameters: origParams,
				})
				if err != nil {
					t.Fatalf("prepareCodexRequest() error = %v", err)
				}
				opts, ok := got.Parameters["openai"].(map[string]any)
				if !ok {
					t.Fatalf("openai options type = %T, want map[string]any", got.Parameters["openai"])
				}
				if opts["instructions"] != "sys" || opts["store"] != false || len(opts) != 2 {
					t.Fatalf("options = %#v", opts)
				}
				if !reflect.DeepEqual(origParams["openai"], tc.raw) {
					t.Fatalf("caller Parameters mutated: %#v", origParams)
				}
			})
		}
	})

	t.Run("plain map preserves values without mutating caller", func(t *testing.T) {
		origOpenAI := map[string]any{
			"parallel_tool_calls": true,
			"max_output_tokens":   512,
			"marker":              ptrVal,
			"explicit_nil":        nil,
			"store":               true,
		}
		origParams := map[string]any{
			"temperature": 0.1,
			"openai":      origOpenAI,
		}
		got, err := prepareCodexRequest(llm.Request{
			Messages: []llm.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", Content: "hi"},
			},
			Parameters: origParams,
		})
		if err != nil {
			t.Fatalf("prepareCodexRequest() error = %v", err)
		}
		opts, ok := got.Parameters["openai"].(map[string]any)
		if !ok {
			t.Fatalf("openai options type = %T, want map[string]any", got.Parameters["openai"])
		}
		if opts["instructions"] != "sys" || opts["store"] != false {
			t.Fatalf("instructions/store not set: %#v", opts)
		}
		if opts["parallel_tool_calls"] != true {
			t.Fatalf("parallel_tool_calls = %#v", opts["parallel_tool_calls"])
		}
		if gotInt, ok := opts["max_output_tokens"].(int); !ok || gotInt != 512 {
			t.Fatalf("max_output_tokens = %T(%#v), want int(512)", opts["max_output_tokens"], opts["max_output_tokens"])
		}
		if opts["marker"] != ptrVal {
			t.Fatalf("pointer identity lost: got %#v, want %p", opts["marker"], ptrVal)
		}
		if val, exists := opts["explicit_nil"]; !exists || val != nil {
			t.Fatalf("explicit_nil = (%#v, %v), want (nil, true)", val, exists)
		}
		if _, leaked := origOpenAI["instructions"]; leaked {
			t.Fatalf("caller map gained instructions: %#v", origOpenAI)
		}
		if origOpenAI["store"] != true || len(origOpenAI) != 5 {
			t.Fatalf("caller map mutated: %#v", origOpenAI)
		}
		if origParams["openai"] == nil {
			t.Fatalf("caller outer map mutated: %#v", origParams)
		}
	})

	t.Run("uniai JSONMap and legacy named map preserve values without mutating caller", func(t *testing.T) {
		origUniai := uniaiapi.JSONMap{
			"prompt_cache_key": "cache-u",
			"count":            7,
			"marker":           ptrVal,
			"explicit_nil":     nil,
		}
		origLegacy := legacyJSONMap{
			"prompt_cache_key": "cache-l",
			"count":            9,
			"marker":           ptrVal,
			"explicit_nil":     nil,
		}
		for _, tc := range []struct {
			name    string
			raw     any
			wantKey string
			wantCnt int
			check   func(t *testing.T)
		}{
			{
				name:    "uniai JSONMap",
				raw:     origUniai,
				wantKey: "cache-u",
				wantCnt: 7,
				check: func(t *testing.T) {
					if _, leaked := origUniai["instructions"]; leaked {
						t.Fatalf("uniai JSONMap gained instructions: %#v", origUniai)
					}
					if _, leaked := origUniai["store"]; leaked {
						t.Fatalf("uniai JSONMap gained store: %#v", origUniai)
					}
					if len(origUniai) != 4 {
						t.Fatalf("uniai JSONMap mutated: %#v", origUniai)
					}
				},
			},
			{
				name:    "legacy goutils-shaped JSONMap",
				raw:     origLegacy,
				wantKey: "cache-l",
				wantCnt: 9,
				check: func(t *testing.T) {
					if _, leaked := origLegacy["instructions"]; leaked {
						t.Fatalf("legacyJSONMap gained instructions: %#v", origLegacy)
					}
					if _, leaked := origLegacy["store"]; leaked {
						t.Fatalf("legacyJSONMap gained store: %#v", origLegacy)
					}
					if len(origLegacy) != 4 {
						t.Fatalf("legacyJSONMap mutated: %#v", origLegacy)
					}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				origParams := map[string]any{"openai": tc.raw}
				got, err := prepareCodexRequest(llm.Request{
					Messages: []llm.Message{
						{Role: "system", Content: "sys"},
						{Role: "user", Content: "hi"},
					},
					Parameters: origParams,
				})
				if err != nil {
					t.Fatalf("prepareCodexRequest() error = %v", err)
				}
				opts, ok := got.Parameters["openai"].(map[string]any)
				if !ok {
					t.Fatalf("openai options type = %T, want map[string]any", got.Parameters["openai"])
				}
				if opts["instructions"] != "sys" || opts["store"] != false {
					t.Fatalf("instructions/store not set: %#v", opts)
				}
				if opts["prompt_cache_key"] != tc.wantKey {
					t.Fatalf("prompt_cache_key = %#v, want %q", opts["prompt_cache_key"], tc.wantKey)
				}
				if gotCnt, ok := opts["count"].(int); !ok || gotCnt != tc.wantCnt {
					t.Fatalf("count = %T(%#v), want int(%d)", opts["count"], opts["count"], tc.wantCnt)
				}
				if opts["marker"] != ptrVal {
					t.Fatalf("pointer identity lost: got %#v, want %p", opts["marker"], ptrVal)
				}
				if val, exists := opts["explicit_nil"]; !exists || val != nil {
					t.Fatalf("explicit_nil = (%#v, %v), want (nil, true)", val, exists)
				}
				tc.check(t)
			})
		}
	})
}

func TestClientPreservesNamedMapOptionsInOutgoingRequest(t *testing.T) {
	captured := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		select {
		case captured <- payload:
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"stop after capture"}}`))
	}))
	defer server.Close()

	client := New(Config{
		Endpoint: server.URL,
		APIKey:   "provider-key",
		Model:    "gpt-5.5",
		StateDir: t.TempDir(),
	})
	callerOpenAI := legacyJSONMap{
		"prompt_cache_key":    "caller-cache-key",
		"parallel_tool_calls": false,
	}
	callerParams := map[string]any{
		"openai": callerOpenAI,
	}
	_, chatErr := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "system prompt"},
			{Role: "user", Content: "hello"},
		},
		Parameters: callerParams,
	})

	select {
	case payload := <-captured:
		if payload["instructions"] != "system prompt" || payload["store"] != false {
			t.Fatalf("Codex metadata = %#v", payload)
		}
		if payload["prompt_cache_key"] != "caller-cache-key" {
			t.Fatalf("prompt_cache_key = %#v, want caller-cache-key", payload["prompt_cache_key"])
		}
		if payload["parallel_tool_calls"] != false {
			t.Fatalf("parallel_tool_calls = %#v, want false", payload["parallel_tool_calls"])
		}
	case <-time.After(time.Second):
		t.Fatalf("Codex request did not reach endpoint: %v", chatErr)
	}

	if _, leaked := callerOpenAI["instructions"]; leaked {
		t.Fatalf("caller named map gained instructions: %#v", callerOpenAI)
	}
	if _, leaked := callerOpenAI["store"]; leaked {
		t.Fatalf("caller named map gained store: %#v", callerOpenAI)
	}
	if len(callerOpenAI) != 2 {
		t.Fatalf("caller named map mutated: %#v", callerOpenAI)
	}
}

func TestSanitizeHeadersDropsAuthorization(t *testing.T) {
	got := sanitizeHeaders(map[string]string{
		"Authorization":      "Bearer bad",
		"ChatGPT-Account-ID": "bad-account",
		"X-Test":             "ok",
	})
	if _, ok := got["Authorization"]; ok {
		t.Fatalf("authorization header was not dropped: %#v", got)
	}
	if got["X-Test"] != "ok" {
		t.Fatalf("X-Test = %q", got["X-Test"])
	}
	if _, ok := got["ChatGPT-Account-ID"]; ok {
		t.Fatalf("ChatGPT-Account-ID should only come from the OAuth token: %#v", got)
	}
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
			endpoint := testhttp.WithDefaultTransport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				var deadline time.Time
				if deadline, hasDeadline = r.Context().Deadline(); hasDeadline {
					remaining = time.Until(deadline)
				}
				w.WriteHeader(http.StatusBadRequest)
			}))
			client := New(Config{Endpoint: endpoint, APIKey: "key", Model: "gpt-5.5", StateDir: t.TempDir(), RequestTimeout: tt.profile})
			_, err := client.Chat(context.Background(), llm.Request{
				Messages:          []llm.Message{{Role: "system", Content: "system"}, {Role: "user", Content: "hello"}},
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
