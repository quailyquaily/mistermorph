package uniai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	awsretry "github.com/aws/aws-sdk-go-v2/aws/retry"
	smithy "github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
	uniaichat "github.com/quailyquaily/uniai/chat"
)

func TestDetectUnsupportedParam(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		wantParam string
		wantOK    bool
	}{
		{
			name:      "nil error",
			err:       nil,
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "openai 400 unsupported parameter quoted",
			err:       errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request {"error":{"message":"Unsupported parameter: 'reasoning_effort' is not supported with this model."}}`),
			wantParam: "reasoning_effort",
			wantOK:    true,
		},
		{
			name:      "status 400 unknown field double-quoted",
			err:       errors.New(`openai API request failed with status 400: {"error":{"message":"unknown field \"prompt_cache_key\""}}`),
			wantParam: "prompt_cache_key",
			wantOK:    true,
		},
		{
			name:      "422 pydantic extra_forbidden",
			err:       errors.New(`POST "https://proxy.example.com/v1/chat/completions": 422 Unprocessable Entity {"detail":[{"type":"extra_forbidden","loc":["body","verbosity"],"msg":"Extra inputs are not permitted"}]}`),
			wantParam: "verbosity",
			wantOK:    true,
		},
		{
			name:      "400 gateway not support parameters bracketed",
			err:       errors.New(`status 400: Model does not support parameters: [prompt_cache_retention]`),
			wantParam: "prompt_cache_retention",
			wantOK:    true,
		},
		{
			name:      "400 unrecognized argument backticks",
			err:       errors.New("HTTP 400: unrecognized argument `parallel_tool_calls`: not allowed"),
			wantParam: "parallel_tool_calls",
			wantOK:    true,
		},
		{
			name:      "422 unrecognized parameter bare",
			err:       errors.New("status code 422: unrecognized parameter stream_options"),
			wantParam: "stream_options",
			wantOK:    true,
		},
		{
			name:      "400 unknown parameter store",
			err:       errors.New("status 400: unknown parameter: STORE"),
			wantParam: "store",
			wantOK:    true,
		},
		{
			name:      "400 reasoning object",
			err:       errors.New("HTTP 400: unsupported parameter: 'reasoning'"),
			wantParam: "reasoning",
			wantOK:    true,
		},
		{
			name:      "400 reasoning_budget",
			err:       errors.New("HTTP 400: unknown field 'reasoning_budget'"),
			wantParam: "reasoning_budget",
			wantOK:    true,
		},
		{
			name:      "400 prompt_cache_options",
			err:       errors.New("HTTP 400: extra inputs are not permitted: prompt_cache_options"),
			wantParam: "prompt_cache_options",
			wantOK:    true,
		},
		{
			name:      "400 anthropic cache_control extra inputs",
			err:       errors.New(`anthropic api error: status 400: {"type":"error","error":{"type":"invalid_request_error","message":"messages.0.content.0.cache_control: Extra inputs are not permitted"}}`),
			wantParam: "cache_control",
			wantOK:    true,
		},
		{
			name:      "400 responses prompt_cache_breakpoint extra inputs",
			err:       errors.New(`POST "https://proxy.example.com/v1/responses": 400 Bad Request {"error":{"message":"input.0.content.0.prompt_cache_breakpoint: Extra inputs are not permitted"}}`),
			wantParam: "cache_control",
			wantOK:    true,
		},
		{
			name:      "400 singular does not support parameter",
			err:       errors.New(`status 400: model does not support parameter 'parallel_tool_calls'`),
			wantParam: "parallel_tool_calls",
			wantOK:    true,
		},
		{
			name:      "400 parameter X is not supported",
			err:       errors.New(`status 400: parameter 'verbosity' is not supported by this model`),
			wantParam: "verbosity",
			wantOK:    true,
		},
		{
			name:      "422 pydantic v1 extra fields not permitted",
			err:       errors.New(`status 422: {"detail":[{"loc":["body","stream_options"],"msg":"extra fields not permitted","type":"value_error.extra"}]}`),
			wantParam: "stream_options",
			wantOK:    true,
		},
		{
			name:      "400 gemini unknown name thinkingConfig",
			err:       errors.New(`gemini api error: status 400: Invalid JSON payload received. Unknown name "thinkingConfig" at 'generation_config': Cannot find field.`),
			wantParam: "thinking",
			wantOK:    true,
		},
		{
			name:      "400 budget_tokens alias",
			err:       errors.New(`status 400: unsupported parameter 'budget_tokens'`),
			wantParam: "reasoning_budget",
			wantOK:    true,
		},
		{
			name:      "prose mentioning reasoning for non-allowlisted param must NOT match reasoning",
			err:       errors.New(`POST "https://api.openai.com/v1/chat/completions": 400 Bad Request {"error":{"message":"Unsupported parameter: 'temperature' is not supported with reasoning models.","param":"temperature"}}`),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "prose mentioning store for core tools param must NOT match store",
			err:       errors.New(`status 400: unsupported parameter 'tools' in vector store mode`),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "suggested replacement parameter is not captured",
			err:       errors.New(`status 400: Unsupported parameter: 'reasoning_budget'. Use 'reasoning_effort' instead.`),
			wantParam: "reasoning_budget",
			wantOK:    true,
		},
		{
			name:      "response_format not allowlisted",
			err:       errors.New("status 400: unsupported parameter 'response_format'"),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "tools not allowlisted",
			err:       errors.New("status 400: unsupported parameter 'tools'"),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "messages not allowlisted",
			err:       errors.New("status 400: unknown field 'messages'"),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "model not allowlisted",
			err:       errors.New("status 400: unknown parameter 'model'"),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "unknown param name not allowlisted",
			err:       errors.New("status 400: unsupported parameter 'custom_foo'"),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "unknown rejection phrase",
			err:       errors.New("status 400: invalid value for parameter 'reasoning_effort'"),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "500 status rejected",
			err:       errors.New("status 500: unsupported parameter 'reasoning_effort'"),
			wantParam: "",
			wantOK:    false,
		},
		{
			name:      "no status rejected",
			err:       errors.New("unsupported parameter 'reasoning_effort'"),
			wantParam: "",
			wantOK:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := detectUnsupportedParam(tt.err)
			if ok != tt.wantOK || got != tt.wantParam {
				t.Fatalf("detectUnsupportedParam(%v) = (%q, %v), want (%q, %v)", tt.err, got, ok, tt.wantParam, tt.wantOK)
			}
			if tt.name == "suggested replacement parameter is not captured" {
				all := extractUnsupportedParams(tt.err)
				if len(all) != 1 || all[0] != "reasoning_budget" {
					t.Fatalf("extractUnsupportedParams() = %v, want only [reasoning_budget]", all)
				}
			}
		})
	}
}

func TestBuildChatOptionsWithDroppedPlumbing(t *testing.T) {
	budget := 2048
	c := &Client{
		provider:        "openai",
		endpoint:        "https://proxy.example.com/v1",
		model:           "gpt-5.2",
		cacheTTL:        "short",
		reasoningEffort: "high",
		reasoningBudget: &budget,
	}

	origOpenAI := map[string]any{
		"store":               true,
		"verbosity":           "low",
		"parallel_tool_calls": false,
		"stream_options":      map[string]any{"include_usage": true},
	}
	origParams := map[string]any{
		"temperature": 0.2,
		"store":       true,
		"openai":      origOpenAI,
	}
	req := llm.Request{
		Model: "gpt-5.2",
		Messages: []llm.Message{
			{Role: "system", Content: "system instructions"},
			{Role: "user", Content: "hello"},
		},
		Tools: []llm.Tool{{
			Name:           "lookup",
			Description:    "lookup item",
			ParametersJSON: `{"type":"object"}`,
		}},
		ForceJSON:  true,
		Parameters: origParams,
	}

	key := c.unsupportedParamCacheKey("gpt-5.2")
	for _, p := range []string{"reasoning_effort", "prompt_cache_key", "store", "verbosity"} {
		c.learnUnsupportedParam(key, p)
	}
	// Attempt to learn protected names — must be ignored.
	for _, protected := range []string{"model", "messages", "tools", "tool_choice", "response_format"} {
		c.learnUnsupportedParam(key, protected)
	}

	dropped := c.snapshotUnsupportedParams(key)
	opts, sent := c.buildChatOptionsWithDropped(req, true, dropped)
	built, err := uniaichat.BuildRequest(opts...)
	if err != nil {
		t.Fatalf("BuildRequest() error = %v", err)
	}

	if built.Options.ReasoningEffort != nil {
		t.Fatalf("expected learned reasoning_effort to be absent, got %v", *built.Options.ReasoningEffort)
	}
	if built.Options.ReasoningBudget == nil || *built.Options.ReasoningBudget != budget {
		t.Fatalf("expected reasoning_budget to remain when only reasoning_effort dropped, got %v", built.Options.ReasoningBudget)
	}
	if _, exists := built.Options.OpenAI["prompt_cache_key"]; exists {
		t.Fatalf("expected learned prompt_cache_key to be absent from OpenAI options: %#v", built.Options.OpenAI)
	}
	if got := built.Options.OpenAI["prompt_cache_retention"]; got != "in_memory" {
		t.Fatalf("expected prompt_cache_retention to remain in_memory, got %#v", got)
	}
	for _, k := range []string{"store", "verbosity"} {
		if _, exists := built.Options.OpenAI[k]; exists {
			t.Fatalf("expected %s to be omitted from OpenAI options: %#v", k, built.Options.OpenAI)
		}
		if _, wasSent := sent[k]; wasSent {
			t.Fatalf("expected %s not to be marked sent", k)
		}
	}
	if _, exists := built.Options.OpenAI["parallel_tool_calls"]; !exists {
		t.Fatalf("expected unlearned parallel_tool_calls to remain: %#v", built.Options.OpenAI)
	}
	if len(built.Tools) != 1 || built.Model != "gpt-5.2" || len(built.Messages) != 2 {
		t.Fatalf("protected fields altered: model=%q msgs=%d tools=%d", built.Model, len(built.Messages), len(built.Tools))
	}

	// Verify caller maps were not mutated.
	if origParams["store"] != true || origOpenAI["store"] != true || origOpenAI["verbosity"] != "low" {
		t.Fatalf("caller req.Parameters was mutated: params=%#v openai=%#v", origParams, origOpenAI)
	}

	// Dropping "reasoning" drops both effort and budget (and ReasoningDetails on openai_resp).
	respClient := &Client{
		provider:        "openai_resp",
		model:           "gpt-5.2",
		reasoningEffort: "medium",
		reasoningBudget: &budget,
	}
	opts2, _ := respClient.buildChatOptionsWithDropped(
		llm.Request{Model: "gpt-5.2", ReasoningDetails: true, Messages: []llm.Message{{Role: "user", Content: "hi"}}},
		false,
		map[string]struct{}{"reasoning": {}},
	)
	built2, err := uniaichat.BuildRequest(opts2...)
	if err != nil {
		t.Fatalf("BuildRequest(reasoning dropped) error = %v", err)
	}
	if built2.Options.ReasoningEffort != nil || built2.Options.ReasoningBudget != nil || built2.Options.ReasoningDetails {
		t.Fatalf("expected reasoning drop to clear effort, budget, and Responses details: %+v", built2.Options)
	}

	// Dropping "thinking" and "cache_control" on anthropic clears thinking/details and explicit
	// cache marks while keeping tools and messages intact.
	anthClient := &Client{
		provider:        "anthropic",
		model:           "claude-sonnet-4-5",
		cacheTTL:        "short",
		reasoningEffort: "high",
		reasoningBudget: &budget,
	}
	anthReq := llm.Request{
		Model:            "claude-sonnet-4-5",
		ReasoningDetails: true,
		Messages: []llm.Message{
			{Role: "system", Parts: []llm.Part{{Type: llm.PartTypeText, Text: "sys", CacheControl: &llm.CacheControl{TTL: "short"}}}},
			{Role: "user", Content: "hi"},
		},
		Tools: []llm.Tool{{
			Name:           "lookup",
			Description:    "lookup",
			ParametersJSON: `{"type":"object"}`,
			CacheControl:   &llm.CacheControl{TTL: "short"},
		}},
	}
	opts3, _ := anthClient.buildChatOptionsWithDropped(
		anthReq,
		false,
		map[string]struct{}{"thinking": {}, "cache_control": {}},
	)
	built3, err := uniaichat.BuildRequest(opts3...)
	if err != nil {
		t.Fatalf("BuildRequest(anthropic thinking+cache_control dropped) error = %v", err)
	}
	if built3.Options.ReasoningEffort != nil || built3.Options.ReasoningBudget != nil || built3.Options.ReasoningDetails {
		t.Fatalf("expected thinking drop to clear effort, budget, and details: %+v", built3.Options)
	}
	if len(built3.Tools) != 1 || built3.Tools[0].CacheControl != nil {
		t.Fatalf("expected tool definition preserved and tool CacheControl stripped: %+v", built3.Tools)
	}
	for i, msg := range built3.Messages {
		for j, part := range msg.Parts {
			if part.CacheControl != nil {
				t.Fatalf("message[%d].part[%d] retained CacheControl: %+v", i, j, part.CacheControl)
			}
		}
	}
}

func TestClientChatParamHealingAndCrossClientCacheIsolation(t *testing.T) {
	var gpt52Calls atomic.Int32
	var otherModelCalls atomic.Int32

	newHealingServer := func(counter *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			model, _ := body["model"].(string)
			if model == "gpt-5.2" {
				counter.Add(1)
				for _, unsupported := range []string{"reasoning_effort", "prompt_cache_key", "store"} {
					if _, present := body[unsupported]; present {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						_, _ = fmt.Fprintf(w, `{"error":{"message":"Unsupported parameter: '%s' is not supported"}}`, unsupported)
						return
					}
				}
			} else {
				otherModelCalls.Add(1)
				if _, present := body["reasoning_effort"]; !present {
					http.Error(w, "expected reasoning_effort on other-model", http.StatusInternalServerError)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"healed ok"},"finish_reason":"stop"}]}`))
		}))
	}

	serverA := newHealingServer(&gpt52Calls)
	defer serverA.Close()

	var serverBCalls atomic.Int32
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serverBCalls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, present := body["reasoning_effort"]; !present {
			http.Error(w, "serverB expected reasoning_effort not to be dropped across baseURLs", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cmpl-b","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"b ok"},"finish_reason":"stop"}]}`))
	}))
	defer serverB.Close()

	cfgA := Config{
		Provider:        "openai",
		Endpoint:        serverA.URL,
		APIKey:          "test-key",
		Model:           "gpt-5.2",
		ReasoningEffort: "high",
		CacheTTL:        "short",
		Pricing:         &uniaiapi.PricingCatalog{},
	}
	client1, err := New(cfgA)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	req := llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "stable system prompt"},
			{Role: "user", Content: "hello"},
		},
		Parameters: map[string]any{
			"openai": map[string]any{"store": true},
		},
	}

	res, err := client1.Chat(context.Background(), req)
	if err != nil || res.Text != "healed ok" {
		t.Fatalf("first Chat() res=%+v err=%v", res, err)
	}
	if got := gpt52Calls.Load(); got != 4 {
		t.Fatalf("first Chat() HTTP calls = %d, want 4 (3 stripped + 1 success)", got)
	}

	// A freshly constructed Client with the same (provider, baseURL, model) shares the learned
	// capability cache (matching per-run / per-call client construction in taskruntime and codex).
	cfgASlash := cfgA
	cfgASlash.Endpoint = serverA.URL + "/"
	client2, err := New(cfgASlash)
	if err != nil {
		t.Fatalf("New(client2) error = %v", err)
	}
	res2, err := client2.Chat(context.Background(), req)
	if err != nil || res2.Text != "healed ok" {
		t.Fatalf("second client Chat() res=%+v err=%v", res2, err)
	}
	if got := gpt52Calls.Load(); got != 5 {
		t.Fatalf("total HTTP calls after second client Chat() = %d, want 5 (1 cached call)", got)
	}

	// Different model on the same endpoint is isolated.
	otherReq := req
	otherReq.Model = "gpt-5.4"
	res3, err := client2.Chat(context.Background(), otherReq)
	if err != nil || res3.Text != "healed ok" || otherModelCalls.Load() != 1 {
		t.Fatalf("other model Chat() res=%+v err=%v calls=%d", res3, err, otherModelCalls.Load())
	}

	// Different baseURL with the same provider and model is isolated.
	cfgB := cfgA
	cfgB.Endpoint = serverB.URL
	clientB, err := New(cfgB)
	if err != nil {
		t.Fatalf("New(clientB) error = %v", err)
	}
	resB, err := clientB.Chat(context.Background(), req)
	if err != nil || resB.Text != "b ok" || serverBCalls.Load() != 1 {
		t.Fatalf("other baseURL Chat() res=%+v err=%v calls=%d", resB, err, serverBCalls.Load())
	}

	// Different provider with the same endpoint and model has a distinct cache key.
	azureClient := &Client{provider: "azure", baseURLKey: client1.cacheBaseURL(), model: "gpt-5.2", unsupportedStore: globalUnsupportedParamStore}
	if snap := azureClient.snapshotUnsupportedParams(azureClient.unsupportedParamCacheKey("gpt-5.2")); len(snap) != 0 {
		t.Fatalf("different provider inherited cached drops: %#v", snap)
	}
}

func TestClientChatCoreFieldRefusalDoesNotStripToolsOrHeal(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'tools' is not supported for reasoning models","param":"tools"}}`))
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
		t.Fatal(err)
	}
	_, chatErr := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hi"}},
		Tools: []llm.Tool{{
			Name:           "bash",
			Description:    "run shell",
			ParametersJSON: `{"type":"object"}`,
		}},
	})
	if chatErr == nil {
		t.Fatal("expected 400 error when core tools field is refused")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("HTTP calls = %d, want 1 (no healing or prose-poisoned reasoning retry)", got)
	}
	if snap := client.snapshotUnsupportedParams(client.unsupportedParamCacheKey("gpt-5.2")); len(snap) != 0 {
		t.Fatalf("unexpected cached params after core field refusal: %#v", snap)
	}
}

func TestClientChatNonOpenAIErrorBodyAndHeadersPreservedAcrossRedaction(t *testing.T) {
	const secret = "sk-non-openai-body-secret-99"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After-Ms", "1750")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprintf(w, `{"detail":"quota exceeded for token %s"}`, secret)
	}))
	defer server.Close()

	client, err := New(Config{
		Provider: "openai",
		Endpoint: server.URL,
		APIKey:   secret,
		Model:    "gpt-5.2",
		Pricing:  &uniaiapi.PricingCatalog{},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, chatErr := client.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "ping"}},
	})
	if chatErr == nil {
		t.Fatal("expected 429 error")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("HTTP calls = %d, want 1 (SDK internal 429 retry must be disabled)", got)
	}
	if strings.Contains(chatErr.Error(), secret) || !strings.Contains(chatErr.Error(), "[redacted]") {
		t.Fatalf("expected secret redacted from non-OpenAI body, got %q", chatErr.Error())
	}
	if !strings.Contains(chatErr.Error(), "quota exceeded") {
		t.Fatalf("expected non-OpenAI body detail preserved in error message, got %q", chatErr.Error())
	}
	meta, ok := llm.ExtractHTTPErrorMeta(chatErr)
	if !ok || meta.StatusCode != 429 || meta.RetryAfterMS != "1750" || !meta.BodyKnown || meta.BodyEmpty {
		t.Fatalf("ExtractHTTPErrorMeta() = (%+v, %v), want status 429 with Retry-After-Ms 1750 and non-empty body", meta, ok)
	}
}

func TestClientChatParamHealingMax3BoundAndForceJSONPrecedence(t *testing.T) {
	t.Run("stops after 3 distinct strips in one Chat call", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, unsupported := range []string{"reasoning_effort", "prompt_cache_key", "store", "verbosity"} {
				if _, present := body[unsupported]; present {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = fmt.Fprintf(w, `{"detail":"extra inputs are not permitted: %s"}`, unsupported)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
		}))
		defer server.Close()

		client, err := New(Config{
			Provider:        "openai",
			Endpoint:        server.URL,
			APIKey:          "test-key",
			Model:           "gpt-5.2",
			ReasoningEffort: "high",
			CacheTTL:        "short",
			Pricing:         &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.Chat(context.Background(), llm.Request{
			Messages: []llm.Message{
				{Role: "system", Content: "sys"},
				{Role: "user", Content: "hi"},
			},
			Parameters: map[string]any{
				"openai": map[string]any{"store": true, "verbosity": "low"},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "422") {
			t.Fatalf("expected 422 error after 3 strips exhausted, got %v", err)
		}
		if got := calls.Load(); got != 4 {
			t.Fatalf("calls = %d, want 4 (initial + 3 heals)", got)
		}
		learned := client.snapshotUnsupportedParams(client.unsupportedParamCacheKey("gpt-5.2"))
		if len(learned) != 3 {
			t.Fatalf("learned = %#v, want 3 params", learned)
		}
		if _, has4th := learned["verbosity"]; has4th {
			t.Fatalf("4th param verbosity should not have been stripped: %#v", learned)
		}
	})

	t.Run("ForceJSON response_format retry composes with param healing", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, hasRF := body["response_format"]; hasRF {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'response_format' is not supported"}}`))
				return
			}
			if _, hasEffort := body["reasoning_effort"]; hasEffort {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'reasoning_effort' is not supported"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"{\"ok\":true}"},"finish_reason":"stop"}]}`))
		}))
		defer server.Close()

		client, err := New(Config{
			Provider:        "openai",
			Endpoint:        server.URL,
			APIKey:          "test-key",
			Model:           "gpt-5.2",
			ReasoningEffort: "high",
			CacheTTL:        "off",
			Pricing:         &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Chat(context.Background(), llm.Request{
			Messages:  []llm.Message{{Role: "user", Content: "json please"}},
			ForceJSON: true,
		})
		if err != nil || res.Text != `{"ok":true}` || calls.Load() != 3 {
			t.Fatalf("res=%+v err=%v calls=%d, want 3 calls", res, err, calls.Load())
		}
	})

	t.Run("canceled context never heals", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			cancel()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'reasoning_effort'"}}`))
		}))
		defer server.Close()

		client, err := New(Config{
			Provider:        "openai",
			Endpoint:        server.URL,
			APIKey:          "test-key",
			Model:           "gpt-5.2",
			ReasoningEffort: "high",
			CacheTTL:        "off",
			Pricing:         &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = client.Chat(ctx, llm.Request{Messages: []llm.Message{{Role: "user", Content: "hi"}}})
		if calls.Load() > 1 {
			t.Fatalf("calls = %d after cancel, want <= 1", calls.Load())
		}
		if snap := client.snapshotUnsupportedParams(client.unsupportedParamCacheKey("gpt-5.2")); len(snap) != 0 {
			t.Fatalf("learned params on canceled ctx: %#v", snap)
		}
	})

	t.Run("concurrent cache access is safe", func(t *testing.T) {
		client := &Client{provider: "openai", endpoint: "https://example.com", model: "gpt-5.2"}
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				key := client.unsupportedParamCacheKey("gpt-5.2")
				params := []string{"reasoning_effort", "prompt_cache_key", "store", "verbosity"}
				client.learnUnsupportedParam(key, params[idx%len(params)])
				_ = client.snapshotUnsupportedParams(key)
			}(i)
		}
		wg.Wait()
		if got := len(client.snapshotUnsupportedParams(client.unsupportedParamCacheKey("gpt-5.2"))); got != 4 {
			t.Fatalf("cached count = %d, want 4", got)
		}
	})
}

func TestClientChatSingleHTTPAttemptAndHeaderCaptureAcrossProviders(t *testing.T) {
	t.Run("openai insufficient_quota makes 1 HTTP request without X-Should-Retry masking", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`))
		}))
		defer server.Close()

		client, err := New(Config{
			Provider: "openai",
			Endpoint: server.URL,
			APIKey:   "test-key",
			Model:    "gpt-5.2",
			Pricing:  &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, chatErr := client.Chat(context.Background(), llm.Request{
			Messages: []llm.Message{{Role: "user", Content: "ping"}},
		})
		if chatErr == nil {
			t.Fatal("expected 429 insufficient_quota error")
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("HTTP calls = %d, want 1", got)
		}
	})

	for _, provider := range []string{"anthropic", "gemini"} {
		t.Run(provider+" plain transport 429 captures Retry-After header", func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "90")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"message":"rate limit exceeded"}}`))
			}))
			defer server.Close()

			client, err := New(Config{
				Provider: provider,
				Endpoint: server.URL,
				APIKey:   "test-key",
				Model:    "test-model",
				Pricing:  &uniaiapi.PricingCatalog{},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, chatErr := client.Chat(context.Background(), llm.Request{
				Messages: []llm.Message{{Role: "user", Content: "ping"}},
			})
			if chatErr == nil {
				t.Fatal("expected 429 error")
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("HTTP calls = %d, want 1", got)
			}
			meta, ok := llm.ExtractHTTPErrorMeta(chatErr)
			if !ok || meta.StatusCode != 429 || meta.RetryAfter != "90" {
				t.Fatalf("ExtractHTTPErrorMeta(%s) = (%+v, %v), want status 429 with Retry-After=90", provider, meta, ok)
			}
		})
	}
}

func TestClientChatGPT55PromptCacheRetentionHealingStaysAbsentOnWire(t *testing.T) {
	for _, provider := range []string{"openai", "openai_resp"} {
		t.Run(provider, func(t *testing.T) {
			var calls atomic.Int32
			var seenBodies []map[string]any
			var mu sync.Mutex

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				mu.Lock()
				seenBodies = append(seenBodies, body)
				mu.Unlock()

				if _, hasRetention := body["prompt_cache_retention"]; hasRetention {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'prompt_cache_retention' is not supported"}}`))
					return
				}
				if _, hasKey := body["prompt_cache_key"]; !hasKey {
					http.Error(w, "expected prompt_cache_key to remain present", http.StatusInternalServerError)
					return
				}

				w.Header().Set("Content-Type", "application/json")
				if provider == "openai_resp" {
					_, _ = w.Write([]byte(`{"id":"resp_1","object":"response","status":"completed","model":"gpt-5.5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"gpt55 ok"}]}]}`))
					return
				}
				_, _ = w.Write([]byte(`{"id":"cmpl_1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"gpt55 ok"},"finish_reason":"stop"}]}`))
			}))
			defer server.Close()

			cfg := Config{
				Provider: provider,
				Endpoint: server.URL,
				APIKey:   "test-key",
				Model:    "gpt-5.5",
				CacheTTL: "short",
				Pricing:  &uniaiapi.PricingCatalog{},
			}
			client1, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			req := llm.Request{
				Messages: []llm.Message{
					{Role: "system", Content: "stable system instructions"},
					{Role: "user", Content: "hello gpt-5.5"},
				},
			}

			res1, err := client1.Chat(context.Background(), req)
			if err != nil || res1.Text != "gpt55 ok" {
				t.Fatalf("first Chat() res=%+v err=%v", res1, err)
			}
			if got := calls.Load(); got != 2 {
				t.Fatalf("first Chat() HTTP calls = %d, want 2 (1 rejected + 1 healed)", got)
			}

			// Subsequent call via a fresh Client sharing (provider, baseURL, model) hits the
			// learned cache and omits prompt_cache_retention on the very first wire request.
			client2, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			res2, err := client2.Chat(context.Background(), req)
			if err != nil || res2.Text != "gpt55 ok" {
				t.Fatalf("second Chat() res=%+v err=%v", res2, err)
			}
			if got := calls.Load(); got != 3 {
				t.Fatalf("total HTTP calls after cached Chat() = %d, want 3", got)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(seenBodies) != 3 {
				t.Fatalf("recorded bodies = %d, want 3", len(seenBodies))
			}
			if _, ok := seenBodies[0]["prompt_cache_retention"]; !ok {
				t.Fatalf("attempt 1 expected initial prompt_cache_retention: %#v", seenBodies[0])
			}
			for idx := 1; idx < 3; idx++ {
				if _, ok := seenBodies[idx]["prompt_cache_retention"]; ok {
					t.Fatalf("request %d unexpectedly re-injected prompt_cache_retention: %#v", idx+1, seenBodies[idx])
				}
				if _, ok := seenBodies[idx]["prompt_cache_key"]; !ok {
					t.Fatalf("request %d lost prompt_cache_key: %#v", idx+1, seenBodies[idx])
				}
			}
		})
	}
}

func TestClientChatContextLengthFastPathPrecedesForceJSONAndParamHeal(t *testing.T) {
	t.Run("explicit context error naming response_format and reasoning_effort makes 1 HTTP request", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"maximum context length exceeded while validating unsupported parameter 'response_format' and 'reasoning_effort'"}}`))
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
			t.Fatal(err)
		}
		_, chatErr := client.Chat(context.Background(), llm.Request{
			Messages:  []llm.Message{{Role: "user", Content: "hi"}},
			ForceJSON: true,
		})
		if !llm.IsContextLengthError(chatErr) || !errors.Is(chatErr, llm.ErrContextLength) {
			t.Fatalf("expected marked context length error, got %v", chatErr)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("HTTP calls = %d, want 1 (must return before ForceJSON drop or param heal)", got)
		}
		if snap := client.snapshotUnsupportedParams(client.unsupportedParamCacheKey("gpt-5.2")); len(snap) != 0 {
			t.Fatalf("unexpected learned params on explicit context error: %#v", snap)
		}
	})

	t.Run("310k plain-text 400 Bad Request marks ErrContextLength in 1 HTTP request", func(t *testing.T) {
		for _, provider := range []string{"openai", "anthropic", "gemini"} {
			t.Run(provider, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte("400 Bad Request\n"))
				}))
				defer server.Close()

				client, err := New(Config{
					Provider: provider,
					Endpoint: server.URL,
					APIKey:   "test-key",
					Model:    "test-model",
					Pricing:  &uniaiapi.PricingCatalog{},
				})
				if err != nil {
					t.Fatal(err)
				}
				_, chatErr := client.Chat(context.Background(), llm.Request{
					Messages:  []llm.Message{{Role: "user", Content: strings.Repeat("x", 310_000)}},
					ForceJSON: true,
				})
				if !llm.IsContextLengthError(chatErr) || !errors.Is(chatErr, llm.ErrContextLength) {
					t.Fatalf("%s: expected ErrContextLength for 310k plain-text 400 Bad Request, got %v", provider, chatErr)
				}
				if got := calls.Load(); got != 1 {
					t.Fatalf("%s: HTTP calls = %d, want 1", provider, got)
				}
			})
		}
	})

	t.Run("310k empty-body bare 413 marks ErrContextLength in 1 HTTP request while 4-char bare 413 does not", func(t *testing.T) {
		for _, provider := range []string{"openai", "openai_resp", "anthropic", "gemini"} {
			t.Run(provider, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.WriteHeader(http.StatusRequestEntityTooLarge)
				}))
				defer server.Close()

				client, err := New(Config{
					Provider: provider,
					Endpoint: server.URL,
					APIKey:   "test-key",
					Model:    "gpt-5.2",
					Pricing:  &uniaiapi.PricingCatalog{},
				})
				if err != nil {
					t.Fatal(err)
				}

				_, smallErr := client.Chat(context.Background(), llm.Request{
					Messages: []llm.Message{{Role: "user", Content: "ping"}},
				})
				if smallErr == nil {
					t.Fatalf("%s: expected 413 error on 4-char prompt", provider)
				}
				if llm.IsContextLengthError(smallErr) || errors.Is(smallErr, llm.ErrContextLength) {
					t.Fatalf("%s: 4-char bare 413 must NOT be classified as context length error: %v", provider, smallErr)
				}
				if got := calls.Load(); got != 1 {
					t.Fatalf("%s: small bare 413 HTTP calls = %d, want 1", provider, got)
				}

				_, largeErr := client.Chat(context.Background(), llm.Request{
					Messages:  []llm.Message{{Role: "user", Content: strings.Repeat("x", 310_000)}},
					ForceJSON: true,
				})
				if !llm.IsContextLengthError(largeErr) || !errors.Is(largeErr, llm.ErrContextLength) {
					t.Fatalf("%s: expected ErrContextLength for 310k bare 413, got %v", provider, largeErr)
				}
				if got := calls.Load(); got != 2 {
					t.Fatalf("%s: total HTTP calls = %d, want 2 (1 small + 1 large)", provider, got)
				}
			})
		}
	})
}

func TestAnthropicCacheControlHealingPreservesToolSchemaCacheControlProperty(t *testing.T) {
	var calls atomic.Int32
	var seenBodies []map[string]any
	var mu sync.Mutex

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		seenBodies = append(seenBodies, body)
		mu.Unlock()

		hasRequestCacheControl := false
		if sysBlocks, ok := body["system"].([]any); ok {
			for _, item := range sysBlocks {
				if block, ok := item.(map[string]any); ok && block["cache_control"] != nil {
					hasRequestCacheControl = true
				}
			}
		}
		if msgs, ok := body["messages"].([]any); ok {
			for _, item := range msgs {
				msg, _ := item.(map[string]any)
				if parts, ok := msg["content"].([]any); ok {
					for _, p := range parts {
						if part, ok := p.(map[string]any); ok && part["cache_control"] != nil {
							hasRequestCacheControl = true
						}
					}
				}
			}
		}
		if tools, ok := body["tools"].([]any); ok {
			for _, item := range tools {
				if tool, ok := item.(map[string]any); ok && tool["cache_control"] != nil {
					hasRequestCacheControl = true
				}
			}
		}

		if hasRequestCacheControl {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"messages.0.content.0.cache_control: Extra inputs are not permitted"}}`))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"anthropic healed ok"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":4}}`))
	}))
	defer server.Close()

	cfg := Config{
		Provider: "anthropic",
		Endpoint: server.URL,
		APIKey:   "test-anthropic-key",
		Model:    "claude-sonnet-4-5",
		CacheTTL: "short",
		Pricing:  &uniaiapi.PricingCatalog{},
	}
	client1, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	req := llm.Request{
		Messages: []llm.Message{
			{
				Role: "system",
				Parts: []llm.Part{{
					Type:         llm.PartTypeText,
					Text:         "system instructions",
					CacheControl: &llm.CacheControl{TTL: "short"},
				}},
			},
			{
				Role: "user",
				Parts: []llm.Part{{
					Type:         llm.PartTypeText,
					Text:         "set HTTP caching",
					CacheControl: &llm.CacheControl{TTL: "short"},
				}},
			},
			{
				Role: "assistant",
				ToolCalls: []llm.ToolCall{{
					ID:           "toolu_1",
					Type:         "function",
					Name:         "set_http_headers",
					RawArguments: `{"cache_control":"no-store"}`,
				}},
			},
			{
				Role:       "tool",
				ToolCallID: "toolu_1",
				Content:    "applied",
			},
		},
		Tools: []llm.Tool{{
			Name:           "set_http_headers",
			Description:    "Configure HTTP response headers",
			ParametersJSON: `{"type":"object","properties":{"cache_control":{"type":"string","description":"Cache-Control header value"}},"required":["cache_control"]}`,
			CacheControl:   &llm.CacheControl{TTL: "short"},
		}},
	}

	res1, err := client1.Chat(context.Background(), req)
	if err != nil || res1.Text != "anthropic healed ok" {
		t.Fatalf("first Chat() res=%+v err=%v", res1, err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("first Chat() HTTP calls = %d, want 2 (1 rejected + 1 healed)", got)
	}

	client2, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res2, err := client2.Chat(context.Background(), req)
	if err != nil || res2.Text != "anthropic healed ok" {
		t.Fatalf("cached Chat() res=%+v err=%v", res2, err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("total HTTP calls after cached Chat() = %d, want 3", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenBodies) != 3 {
		t.Fatalf("recorded bodies = %d, want 3", len(seenBodies))
	}
	for idx := 1; idx < 3; idx++ {
		tools, ok := seenBodies[idx]["tools"].([]any)
		if !ok || len(tools) != 1 {
			t.Fatalf("attempt %d missing tools: %#v", idx+1, seenBodies[idx]["tools"])
		}
		tool0, _ := tools[0].(map[string]any)
		if _, hasToolCC := tool0["cache_control"]; hasToolCC {
			t.Fatalf("attempt %d failed to strip tool-level cache_control: %#v", idx+1, tool0)
		}
		schema, _ := tool0["input_schema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if _, hasProp := props["cache_control"]; !hasProp {
			t.Fatalf("attempt %d stripped user tool schema property cache_control: %#v", idx+1, schema)
		}
		reqSlice, _ := schema["required"].([]any)
		if len(reqSlice) != 1 || reqSlice[0] != "cache_control" {
			t.Fatalf("attempt %d altered tool schema required list: %#v", idx+1, schema)
		}

		// Also verify assistant tool_use input {"cache_control":"no-store"} was preserved.
		msgs, _ := seenBodies[idx]["messages"].([]any)
		foundToolUseInput := false
		for _, rawMsg := range msgs {
			msg, _ := rawMsg.(map[string]any)
			parts, _ := msg["content"].([]any)
			for _, rawPart := range parts {
				part, _ := rawPart.(map[string]any)
				if part["type"] == "tool_use" {
					inputMap, _ := part["input"].(map[string]any)
					if inputMap["cache_control"] == "no-store" {
						foundToolUseInput = true
					}
				}
			}
		}
		if !foundToolUseInput {
			t.Fatalf("attempt %d stripped tool_use input.cache_control: %#v", idx+1, msgs)
		}
	}
}

func TestStreamOptionsHealingPreservesStreamingOnRetryAndCacheHit(t *testing.T) {
	var calls atomic.Int32
	var seenBodies []map[string]any
	var mu sync.Mutex

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		seenBodies = append(seenBodies, body)
		mu.Unlock()

		if _, hasStreamOpts := body["stream_options"]; hasStreamOpts {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'stream_options' is not supported with this model."}}`))
			return
		}

		if streamVal, _ := body["stream"].(bool); streamVal {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"cmpl-s1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hel\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"id\":\"cmpl-s1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"lo\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"id\":\"cmpl-s1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cmpl-ns1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"non-stream ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	cfg := Config{
		Provider: "openai",
		Endpoint: server.URL,
		APIKey:   "test-key",
		Model:    "gpt-5.2",
		CacheTTL: "off",
		Pricing:  &uniaiapi.PricingCatalog{},
	}
	client1, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	var retryDeltas []string
	var retrySawDone bool
	res1, err := client1.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "stream please"}},
		OnStream: func(ev llm.StreamEvent) error {
			if ev.Delta != "" {
				retryDeltas = append(retryDeltas, ev.Delta)
			}
			if ev.Done {
				retrySawDone = true
			}
			return nil
		},
	})
	if err != nil || res1.Text != "hello" {
		t.Fatalf("first streaming Chat() res=%+v err=%v", res1, err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("first streaming Chat() HTTP calls = %d, want 2 (1 rejected + 1 healed stream)", got)
	}
	if strings.Join(retryDeltas, "") != "hello" || !retrySawDone {
		t.Fatalf("expected live streaming deltas on immediate heal retry, got deltas=%v done=%v", retryDeltas, retrySawDone)
	}

	// Subsequent streaming call on fresh Client sharing (provider, baseURL, model) hits cache:
	// omits stream_options on the first attempt while still sending stream:true.
	client2, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var cachedDeltas []string
	var cachedSawDone bool
	res2, err := client2.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "stream again"}},
		OnStream: func(ev llm.StreamEvent) error {
			if ev.Delta != "" {
				cachedDeltas = append(cachedDeltas, ev.Delta)
			}
			if ev.Done {
				cachedSawDone = true
			}
			return nil
		},
	})
	if err != nil || res2.Text != "hello" {
		t.Fatalf("cached streaming Chat() res=%+v err=%v", res2, err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("total HTTP calls after cached streaming Chat() = %d, want 3", got)
	}
	if strings.Join(cachedDeltas, "") != "hello" || !cachedSawDone {
		t.Fatalf("expected live streaming deltas on cache hit, got deltas=%v done=%v", cachedDeltas, cachedSawDone)
	}

	// Non-streaming call on the same cached model stays non-streaming (neither stream_options nor stream).
	res3, err := client2.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "no stream"}},
	})
	if err != nil || res3.Text != "non-stream ok" {
		t.Fatalf("non-streaming Chat() res=%+v err=%v", res3, err)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("total HTTP calls after non-streaming Chat() = %d, want 4", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenBodies) != 4 {
		t.Fatalf("recorded bodies = %d, want 4", len(seenBodies))
	}
	if seenBodies[0]["stream"] != true || seenBodies[0]["stream_options"] == nil {
		t.Fatalf("attempt 1 expected stream:true and stream_options, got %#v", seenBodies[0])
	}
	for _, idx := range []int{1, 2} {
		if seenBodies[idx]["stream"] != true {
			t.Fatalf("request %d expected stream:true preserved, got %#v", idx+1, seenBodies[idx])
		}
		if _, exists := seenBodies[idx]["stream_options"]; exists {
			t.Fatalf("request %d unexpectedly sent stream_options: %#v", idx+1, seenBodies[idx])
		}
	}
	if _, hasStream := seenBodies[3]["stream"]; hasStream {
		t.Fatalf("non-streaming request 4 unexpectedly sent stream: %#v", seenBodies[3])
	}
	if _, hasStreamOpts := seenBodies[3]["stream_options"]; hasStreamOpts {
		t.Fatalf("non-streaming request 4 unexpectedly sent stream_options: %#v", seenBodies[3])
	}
}

func TestBedrockSingleAttemptRetryerPreservesOtherAWSClientRetries(t *testing.T) {
	prepareTransportForChat()
	standard := awsretry.NewStandard()

	// Non-Chat AWS SDK requests (e.g. Secrets Manager) carry no chatAttemptState on req.Context()
	// and must keep standard AWS SDK retryability.
	plainReq, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://secretsmanager.us-east-1.amazonaws.com/", nil)
	if err != nil {
		t.Fatal(err)
	}
	nonChatErr := &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: http.StatusTooManyRequests, Request: plainReq}},
		Err:      &smithy.GenericAPIError{Code: "ThrottlingException", Message: "Rate exceeded"},
	}
	if !standard.IsErrorRetryable(nonChatErr) {
		t.Fatal("expected non-Chat AWS SDK ThrottlingException to remain retryable")
	}

	// Active providers/uniai Chat attempts carry chatAttemptState on req.Context() and must never
	// be internally retried by the AWS SDK.
	attemptCtx, release, _ := withChatAttemptState(context.Background(), "bedrock", nil)
	defer release()
	chatReq, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, "https://bedrock-runtime.us-east-1.amazonaws.com/model/claude/invoke", nil)
	if err != nil {
		t.Fatal(err)
	}
	chatErr := &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: http.StatusTooManyRequests, Request: chatReq}},
		Err:      &smithy.GenericAPIError{Code: "ThrottlingException", Message: "Too many requests"},
	}
	if standard.IsErrorRetryable(chatErr) {
		t.Fatal("expected providers/uniai Bedrock Chat ThrottlingException not to be retried internally by AWS SDK")
	}
}
