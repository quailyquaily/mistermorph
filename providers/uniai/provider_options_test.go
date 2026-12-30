package uniai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
	uniaichat "github.com/quailyquaily/uniai/chat"
)

// legacyJSONMap mirrors goutils structs.JSONMap and caller-defined named option maps.
type legacyJSONMap map[string]any

func TestMergeProviderOptionsShapesAndImmutability(t *testing.T) {
	type marker struct{ id string }
	ptrVal := &marker{id: "keep-identity"}

	t.Run("nil dst and nil or non-map inputs are no-ops", func(t *testing.T) {
		mergeProviderOptions(map[string]any{"a": 1}, nil)

		var typedNilPlain map[string]any
		var typedNilUniai uniaiapi.JSONMap
		var typedNilLegacy legacyJSONMap
		for _, raw := range []any{
			nil,
			typedNilPlain,
			typedNilUniai,
			typedNilLegacy,
			"not-a-map",
			42,
			map[int]any{1: "wrong-key-kind"},
			map[string]string{"a": "wrong-elem-kind"},
		} {
			dst := uniaiapi.JSONMap{"existing": "keep"}
			mergeProviderOptions(raw, dst)
			if len(dst) != 1 || dst["existing"] != "keep" {
				t.Fatalf("mergeProviderOptions(%T) mutated dst = %#v", raw, dst)
			}
		}
	})

	t.Run("plain, uniai, and legacy named maps copy non-blank keys without mutating caller", func(t *testing.T) {
		plainSrc := map[string]any{
			"parallel_tool_calls": false,
			"count":               3,
			"marker":              ptrVal,
			"explicit_nil":        nil,
			"":                    "skip-empty",
			"   \t\n ":            "skip-whitespace",
		}
		uniaiSrc := uniaiapi.JSONMap{
			"parallel_tool_calls": true,
			"count":               5,
			"marker":              ptrVal,
			"explicit_nil":        nil,
			"":                    "skip-empty",
			"  ":                  "skip-spaces",
		}
		legacySrc := legacyJSONMap{
			"parallel_tool_calls": false,
			"count":               8,
			"marker":              ptrVal,
			"explicit_nil":        nil,
			"":                    "skip-empty",
			"\t":                  "skip-tab",
		}

		for _, tc := range []struct {
			name     string
			src      any
			wantBool bool
			wantCnt  int
			checkSrc func(t *testing.T)
		}{
			{
				name:     "plain map[string]any",
				src:      plainSrc,
				wantBool: false,
				wantCnt:  3,
				checkSrc: func(t *testing.T) {
					if len(plainSrc) != 6 || plainSrc[""] != "skip-empty" {
						t.Fatalf("plainSrc mutated: %#v", plainSrc)
					}
					if _, leaked := plainSrc["seed"]; leaked {
						t.Fatalf("plainSrc gained dst key: %#v", plainSrc)
					}
				},
			},
			{
				name:     "uniaiapi.JSONMap",
				src:      uniaiSrc,
				wantBool: true,
				wantCnt:  5,
				checkSrc: func(t *testing.T) {
					if len(uniaiSrc) != 6 || uniaiSrc[""] != "skip-empty" {
						t.Fatalf("uniaiSrc mutated: %#v", uniaiSrc)
					}
					if _, leaked := uniaiSrc["seed"]; leaked {
						t.Fatalf("uniaiSrc gained dst key: %#v", uniaiSrc)
					}
				},
			},
			{
				name:     "legacy goutils-shaped JSONMap",
				src:      legacySrc,
				wantBool: false,
				wantCnt:  8,
				checkSrc: func(t *testing.T) {
					if len(legacySrc) != 6 || legacySrc[""] != "skip-empty" {
						t.Fatalf("legacySrc mutated: %#v", legacySrc)
					}
					if _, leaked := legacySrc["seed"]; leaked {
						t.Fatalf("legacySrc gained dst key: %#v", legacySrc)
					}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dst := uniaiapi.JSONMap{"seed": "initial"}
				mergeProviderOptions(tc.src, dst)
				if len(dst) != 5 {
					t.Fatalf("dst = %#v, want 5 keys", dst)
				}
				if dst["seed"] != "initial" {
					t.Fatalf("seed = %#v", dst["seed"])
				}
				if dst["parallel_tool_calls"] != tc.wantBool {
					t.Fatalf("parallel_tool_calls = %#v, want %v", dst["parallel_tool_calls"], tc.wantBool)
				}
				if gotCnt, ok := dst["count"].(int); !ok || gotCnt != tc.wantCnt {
					t.Fatalf("count = %T(%#v), want int(%d)", dst["count"], dst["count"], tc.wantCnt)
				}
				if dst["marker"] != ptrVal {
					t.Fatalf("pointer identity lost: got %#v, want %p", dst["marker"], ptrVal)
				}
				if val, exists := dst["explicit_nil"]; !exists || val != nil {
					t.Fatalf("explicit_nil = (%#v, %v), want (nil, true)", val, exists)
				}
				tc.checkSrc(t)
			})
		}
	})
}

func TestBuildChatOptionsPreservesNamedOpenAIAndAzureOptions(t *testing.T) {
	origOpenAI := legacyJSONMap{
		"parallel_tool_calls": false,
		"verbosity":           "low",
		"   ":                 "ignored",
	}
	origAzure := legacyJSONMap{
		"custom_azure_flag": "enabled",
		"store":             true,
		"":                  "ignored",
	}
	origParams := map[string]any{
		"openai": origOpenAI,
		"azure":  origAzure,
	}

	c := &Client{
		provider: "azure",
		model:    "gpt-5.4",
		cacheTTL: "long",
	}
	dropped := map[string]struct{}{
		"verbosity": {},
		"store":     {},
	}
	opts, _ := c.buildChatOptionsWithDropped(llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "stable system"},
			{Role: "user", Content: "hello"},
		},
		Parameters: origParams,
	}, true, dropped)

	built, err := uniaichat.BuildRequest(opts...)
	if err != nil {
		t.Fatalf("BuildRequest() error = %v", err)
	}
	if built.Options.OpenAI["parallel_tool_calls"] != false {
		t.Fatalf("OpenAI parallel_tool_calls = %#v, want false", built.Options.OpenAI["parallel_tool_calls"])
	}
	if built.Options.OpenAI["response_format"] != "json_object" {
		t.Fatalf("OpenAI response_format = %#v, want json_object", built.Options.OpenAI["response_format"])
	}
	if _, exists := built.Options.OpenAI["verbosity"]; exists {
		t.Fatalf("dropped verbosity should be absent: %#v", built.Options.OpenAI)
	}
	if _, exists := built.Options.OpenAI["   "]; exists {
		t.Fatalf("blank key should be absent: %#v", built.Options.OpenAI)
	}

	if built.Options.Azure["custom_azure_flag"] != "enabled" {
		t.Fatalf("Azure custom_azure_flag = %#v, want enabled", built.Options.Azure["custom_azure_flag"])
	}
	if built.Options.Azure["response_format"] != "json_object" {
		t.Fatalf("Azure response_format = %#v, want json_object", built.Options.Azure["response_format"])
	}
	if built.Options.Azure["prompt_cache_retention"] != "24h" {
		t.Fatalf("Azure prompt_cache_retention = %#v, want 24h", built.Options.Azure["prompt_cache_retention"])
	}
	if _, exists := built.Options.Azure["store"]; exists {
		t.Fatalf("dropped store should be absent: %#v", built.Options.Azure)
	}
	if _, exists := built.Options.Azure[""]; exists {
		t.Fatalf("empty key should be absent: %#v", built.Options.Azure)
	}

	// Caller maps must not gain merged keys or lose dropped keys.
	if len(origOpenAI) != 3 || origOpenAI["verbosity"] != "low" {
		t.Fatalf("caller openai map mutated: %#v", origOpenAI)
	}
	if _, leaked := origOpenAI["response_format"]; leaked {
		t.Fatalf("caller openai map gained response_format: %#v", origOpenAI)
	}
	if len(origAzure) != 3 || origAzure["store"] != true {
		t.Fatalf("caller azure map mutated: %#v", origAzure)
	}
	if _, leaked := origAzure["prompt_cache_retention"]; leaked {
		t.Fatalf("caller azure map gained prompt_cache_retention: %#v", origAzure)
	}
}

func TestClientChatSendsNamedOpenAIOptionsInOutgoingRequest(t *testing.T) {
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test",
			"object":"chat.completion",
			"model":"gpt-5.2",
			"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}
		}`))
	}))
	defer server.Close()

	client, err := New(Config{
		Provider: "openai",
		Endpoint: server.URL,
		APIKey:   "test-key",
		Model:    "gpt-5.2",
		CacheTTL: "short",
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	callerOpenAI := legacyJSONMap{
		"prompt_cache_key":    "custom-named-cache-key",
		"parallel_tool_calls": false,
		"  ":                  "skip-blank",
	}
	callerParams := map[string]any{
		"openai": callerOpenAI,
	}
	_, err = client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "system"},
			{Role: "user", Content: "hello"},
		},
		Tools: []llm.Tool{{
			Name:           "ping",
			Description:    "ping",
			ParametersJSON: `{"type":"object","properties":{}}`,
		}},
		Parameters: callerParams,
	})
	if err != nil {
		t.Fatalf("Chat() error = %v", err)
	}
	if captured["prompt_cache_key"] != "custom-named-cache-key" {
		t.Fatalf("outgoing prompt_cache_key = %#v, want custom-named-cache-key", captured["prompt_cache_key"])
	}
	if captured["parallel_tool_calls"] != false {
		t.Fatalf("outgoing parallel_tool_calls = %#v, want false", captured["parallel_tool_calls"])
	}
	if _, exists := captured["  "]; exists {
		t.Fatalf("blank key leaked into outgoing payload: %#v", captured)
	}
	if len(callerOpenAI) != 3 {
		t.Fatalf("caller named map mutated: %#v", callerOpenAI)
	}
	if _, leaked := callerOpenAI["prompt_cache_retention"]; leaked {
		t.Fatalf("caller named map gained prompt_cache_retention: %#v", callerOpenAI)
	}
}
