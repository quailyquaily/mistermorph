package llmutil

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/llm"
	uniaiProvider "github.com/quailyquaily/mistermorph/providers/uniai"
	"github.com/quailyquaily/mistermorph/tools"
	uniaiapi "github.com/quailyquaily/uniai"
)

func TestNilErrorNeverClassified(t *testing.T) {
	hugeReq := llm.Request{
		Messages: []llm.Message{{Role: "user", Content: strings.Repeat("x", 350000)}},
	}
	if isContextLengthFailure(nil, hugeReq) {
		t.Fatal("nil error classified as context length failure")
	}
	if llm.IsOpaqueBareContextStatusError(nil) {
		t.Fatal("nil error classified as bare 400/413")
	}
	if isHardQuotaError(nil) {
		t.Fatal("nil error classified as hard quota")
	}
	if isTransient400Error(nil) {
		t.Fatal("nil error classified as transient 400")
	}
	if got := parseRetryAfter(nil); got != 0 {
		t.Fatalf("parseRetryAfter(nil) = %s, want 0", got)
	}
	if retry, minDelay, capDelay := decideSameProfileRetry(nil, "status_500", 0, false); retry || minDelay != 0 || capDelay != 0 {
		t.Fatalf("decideSameProfileRetry(nil) = (%v, %s, %s), want (false, 0, 0)", retry, minDelay, capDelay)
	}
}

func TestParseRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		futureDate := time.Now().UTC().Add(25 * time.Second).Format(http.TimeFormat)
		pastDate := time.Now().UTC().Add(-10 * time.Second).Format(http.TimeFormat)

		tests := []struct {
			name string
			err  error
			want time.Duration
		}{
			{
				name: "structured Retry-After-Ms header takes precedence",
				err: llm.WrapHTTPError(
					errors.New(`POST "https://api.example.com/v1/chat/completions": 429 Too Many Requests`),
					"",
					llm.HTTPErrorMeta{StatusCode: 429, RetryAfter: "10", RetryAfterMS: "1250"},
				),
				want: 1250 * time.Millisecond,
			},
			{
				name: "structured Retry-After HTTP-date header",
				err: llm.WrapHTTPError(
					errors.New(`POST "https://api.example.com/v1/chat/completions": 429 Too Many Requests`),
					"",
					llm.HTTPErrorMeta{StatusCode: 429, RetryAfter: futureDate},
				),
				want: 25 * time.Second,
			},
			{
				name: "structured malformed Retry-After falls back safely to 0",
				err: llm.WrapHTTPError(
					errors.New(`POST "https://api.example.com/v1/chat/completions": 429 Too Many Requests`),
					"",
					llm.HTTPErrorMeta{StatusCode: 429, RetryAfter: "not-a-duration"},
				),
				want: 0,
			},
			{name: "retry-after-ms", err: errors.New("HTTP 429: too many requests; retry-after-ms: 1500"), want: 1500 * time.Millisecond},
			{name: "retry-after integer seconds", err: errors.New("HTTP 429: Retry-After: 12"), want: 12 * time.Second},
			{name: "retry-after fractional seconds", err: errors.New(`status 429: {"retry-after": 1.75}`), want: 1750 * time.Millisecond},
			{name: "xaioauth duration phrase", err: errors.New("xAI OAuth inference was rate limited (HTTP 429); retry after 18s"), want: 18 * time.Second},
			{name: "duration phrase with trailing sentence period", err: errors.New("HTTP 429: Rate limit reached. Please retry after 12s."), want: 12 * time.Second},
			{name: "compound Go duration phrase", err: errors.New("HTTP 429: rate limited, retry after 1m15s"), want: 75 * time.Second},
			{name: "http date future", err: errors.New("HTTP 429; Retry-After: " + futureDate), want: 25 * time.Second},
			{name: "http date past", err: errors.New("HTTP 429; Retry-After: " + pastDate), want: 0},
			{name: "http date unparseable", err: errors.New("HTTP 429; Retry-After: Wed, 99 Foo 2099 99:99:99 GMT"), want: 0},
			{name: "zero", err: errors.New("HTTP 429; Retry-After: 0"), want: 0},
			{name: "negative", err: errors.New("HTTP 429; Retry-After: -5"), want: 0},
			{name: "absent", err: errors.New("HTTP 429: too many requests"), want: 0},
		}
		for _, tt := range tests {
			if got := parseRetryAfter(tt.err); got != tt.want {
				t.Fatalf("%s: parseRetryAfter(%q) = %s, want %s", tt.name, tt.err, got, tt.want)
			}
		}
	})
}

func TestHardQuotaAndTransient400Patterns(t *testing.T) {
	for _, msg := range []string{
		"HTTP 429: insufficient_quota",
		"HTTP 429: quota_exceeded for organization",
		"HTTP 429: usage-limit-reached",
		"HTTP 429: billing_hard_limit reached",
		"HTTP 429: Your credit balance is too low",
		"HTTP 429: credit balance too low",
		"HTTP 429: account is out of credits",
		"HTTP 429: account is out of allowance",
		"HTTP 429: You hit your 5-hour usage limit",
		"HTTP 429: weekly limit reached",
		"HTTP 429: monthly usage limit exceeded",
		"HTTP 429: daily limit reached",
		"HTTP 429: 账户余额不足",
		"HTTP 429: 可用额度不足，请充值",
		"HTTP 429: 账户已欠费",
	} {
		if !isHardQuotaError(errors.New(msg)) {
			t.Errorf("expected hard quota match for %q", msg)
		}
	}

	for _, msg := range []string{
		"status 400: Invalid JSON: Floating point NaN is not allowed",
		"status 400: not-a-number encountered in logits",
		"status 400: internal error while decoding",
		"status 400: server overloaded",
		"status 400: model temporarily unavailable",
		"status 400: upstream error",
		"status 400: upstream timeout",
	} {
		if !isTransient400Error(errors.New(msg)) {
			t.Errorf("expected transient 400 match for %q", msg)
		}
	}
	for _, msg := range []string{
		"status 400: bad request",
		"status 400: invalid tool schema",
		"status 400: unsupported parameter 'foo'",
	} {
		if isTransient400Error(errors.New(msg)) {
			t.Errorf("unexpected transient 400 match for %q", msg)
		}
	}
}

func TestTransient400RecoversOnRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		client := NewFallbackClient(FallbackClientOptions{
			Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
				calls++
				if calls < 3 {
					return llm.Result{}, errors.New(`POST "https://api.example.invalid/v1/chat/completions": 400 Bad Request {"error":{"message":"Floating point NaN"}}`)
				}
				return llm.Result{Text: "recovered"}, nil
			}},
		})
		res, err := client.Chat(context.Background(), llm.Request{Model: "main"})
		if err != nil || res.Text != "recovered" || calls != 3 {
			t.Fatalf("res=%+v err=%v calls=%d, want recovered in 3 calls", res, err, calls)
		}
	})
}

func TestSingleProfileTransient429HonorsRetryAfterAndCapsAt60s(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var callTimes []time.Time
		client := NewFallbackClient(FallbackClientOptions{
			Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
				callTimes = append(callTimes, time.Now())
				if len(callTimes) == 1 {
					return llm.Result{}, errors.New("HTTP 429: too many requests; Retry-After: 10")
				}
				if len(callTimes) == 2 {
					return llm.Result{}, errors.New("HTTP 429: too many requests; Retry-After: 60")
				}
				return llm.Result{Text: "ok"}, nil
			}},
		})
		res, err := client.Chat(context.Background(), llm.Request{Model: "main"})
		if err != nil || res.Text != "ok" || len(callTimes) != 3 {
			t.Fatalf("res=%+v err=%v calls=%d", res, err, len(callTimes))
		}
		if d1 := callTimes[1].Sub(callTimes[0]); d1 < 10*time.Second || d1 > 60*time.Second {
			t.Fatalf("first retry delay = %s, want [10s, 60s]", d1)
		}
		if d2 := callTimes[2].Sub(callTimes[1]); d2 != 60*time.Second {
			t.Fatalf("second retry delay = %s, want 60s", d2)
		}
	})
}

func TestTransient429Over60sFastFailsWithoutSleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		start := time.Now()
		rateErr := errors.New("HTTP 429: rate limit exceeded; retry after 61s")
		client := NewFallbackClient(FallbackClientOptions{
			Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
				calls++
				return llm.Result{}, rateErr
			}},
		})
		_, err := client.Chat(context.Background(), llm.Request{Model: "main"})
		if !errors.Is(err, rateErr) || calls != 1 || time.Since(start) != 0 {
			t.Fatalf("err=%v calls=%d elapsed=%s, want 1 call with 0 sleep", err, calls, time.Since(start))
		}
	})
}

func TestTransient429FailoverPolicyWithFallbacks(t *testing.T) {
	t.Run("no retry-after hops after 1 primary attempt", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			primaryCalls, fallbackCalls := 0, 0
			start := time.Now()
			client := NewFallbackClient(FallbackClientOptions{
				Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					primaryCalls++
					return llm.Result{}, errors.New("HTTP 429: too many requests")
				}},
				Fallbacks: []FallbackCandidate{{
					Model: "backup",
					Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						fallbackCalls++
						return llm.Result{Text: "backup-ok"}, nil
					}},
				}},
			})
			res, err := client.Chat(context.Background(), llm.Request{Model: "main"})
			if err != nil || res.Text != "backup-ok" || primaryCalls != 1 || fallbackCalls != 1 || time.Since(start) != 0 {
				t.Fatalf("res=%+v err=%v primary=%d fallback=%d elapsed=%s", res, err, primaryCalls, fallbackCalls, time.Since(start))
			}
		})
	})

	t.Run("retry-after >2s hops after 1 primary attempt without sleeping", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			primaryCalls, fallbackCalls := 0, 0
			start := time.Now()
			client := NewFallbackClient(FallbackClientOptions{
				Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					primaryCalls++
					return llm.Result{}, errors.New("HTTP 429: too many requests; Retry-After: 5")
				}},
				Fallbacks: []FallbackCandidate{{
					Model: "backup",
					Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						fallbackCalls++
						return llm.Result{Text: "backup-ok"}, nil
					}},
				}},
			})
			res, err := client.Chat(context.Background(), llm.Request{Model: "main"})
			if err != nil || res.Text != "backup-ok" || primaryCalls != 1 || fallbackCalls != 1 || time.Since(start) != 0 {
				t.Fatalf("res=%+v err=%v primary=%d fallback=%d elapsed=%s", res, err, primaryCalls, fallbackCalls, time.Since(start))
			}
		})
	})

	t.Run("retry-after <=2s tries primary once before hopping to healthy fallback", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var primaryTimes []time.Time
			fallbackCalls := 0
			client := NewFallbackClient(FallbackClientOptions{
				Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					primaryTimes = append(primaryTimes, time.Now())
					return llm.Result{}, errors.New("HTTP 429: too many requests; retry-after-ms: 1500")
				}},
				Fallbacks: []FallbackCandidate{{
					Model: "backup",
					Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						fallbackCalls++
						return llm.Result{Text: "backup-ok"}, nil
					}},
				}},
			})
			res, err := client.Chat(context.Background(), llm.Request{Model: "main"})
			if err != nil || res.Text != "backup-ok" || len(primaryTimes) != 2 || fallbackCalls != 1 {
				t.Fatalf("res=%+v err=%v primary=%d fallback=%d, want 2 primary calls (1 retry) then fallback", res, err, len(primaryTimes), fallbackCalls)
			}
			if d := primaryTimes[1].Sub(primaryTimes[0]); d < 1500*time.Millisecond || d > 2*time.Second {
				t.Fatalf("quick primary retry delay = %s, want [1.5s, 2s]", d)
			}
		})
	})

	t.Run("all fallbacks exhausted resumes primary transient 429 retries up to llmRequestRetries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var callOrder []string
			var primaryTimes []time.Time
			client := NewFallbackClient(FallbackClientOptions{
				Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					callOrder = append(callOrder, "primary")
					primaryTimes = append(primaryTimes, time.Now())
					if len(primaryTimes) < 4 {
						return llm.Result{}, errors.New("HTTP 429: too many requests; Retry-After: 5")
					}
					return llm.Result{Text: "primary-recovered"}, nil
				}},
				Fallbacks: []FallbackCandidate{{
					Model: "backup",
					Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						callOrder = append(callOrder, "backup")
						return llm.Result{}, errors.New("HTTP 429: insufficient_quota")
					}},
				}},
			})
			res, err := client.Chat(context.Background(), llm.Request{Model: "main"})
			if err != nil || res.Text != "primary-recovered" {
				t.Fatalf("res=%+v err=%v, want primary-recovered", res, err)
			}
			wantOrder := []string{"primary", "backup", "primary", "primary", "primary"}
			if strings.Join(callOrder, ",") != strings.Join(wantOrder, ",") {
				t.Fatalf("callOrder = %v, want %v", callOrder, wantOrder)
			}
			if d := primaryTimes[1].Sub(primaryTimes[0]); d < 5*time.Second {
				t.Fatalf("resumed primary delay = %s, want >= 5s", d)
			}
		})
	})

	t.Run("all fallbacks exhausted caps total primary attempts at llmRequestRetries+1", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			primaryCalls, fallbackCalls := 0, 0
			rateErr := errors.New("HTTP 429: too many requests")
			client := NewFallbackClient(FallbackClientOptions{
				Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					primaryCalls++
					return llm.Result{}, rateErr
				}},
				Fallbacks: []FallbackCandidate{{
					Model: "backup",
					Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						fallbackCalls++
						return llm.Result{}, errors.New("HTTP 404: backup model not found")
					}},
				}},
			})
			_, err := client.Chat(context.Background(), llm.Request{Model: "main"})
			if !errors.Is(err, rateErr) || primaryCalls != 6 || fallbackCalls != 1 {
				t.Fatalf("err=%v primaryCalls=%d fallbackCalls=%d, want 6 primary (1+5 retries) and 1 fallback", err, primaryCalls, fallbackCalls)
			}
		})
	})

	t.Run("hard-quota 429 with retry-after <=2s still fast-hops without retry even if fallback fails", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			primaryCalls, fallbackCalls := 0, 0
			start := time.Now()
			client := NewFallbackClient(FallbackClientOptions{
				Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					primaryCalls++
					return llm.Result{}, errors.New("HTTP 429: insufficient_quota; Retry-After: 1")
				}},
				Fallbacks: []FallbackCandidate{{
					Model: "backup",
					Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						fallbackCalls++
						return llm.Result{}, errors.New("HTTP 429: 账户余额不足")
					}},
				}},
			})
			_, err := client.Chat(context.Background(), llm.Request{Model: "main"})
			if err == nil || primaryCalls != 1 || fallbackCalls != 1 || time.Since(start) != 0 {
				t.Fatalf("err=%v primary=%d fallback=%d elapsed=%s, want 1/1 and 0 sleep", err, primaryCalls, fallbackCalls, time.Since(start))
			}
		})
	})
}

func TestUniaiHTTPHeadersFlowIntoFallbackClientRetryAfter(t *testing.T) {
	for _, provider := range []string{"openai", "anthropic", "gemini"} {
		for _, maxRetries := range []int{0, 1} {
			name := provider
			if maxRetries == 1 {
				name += "/max_retries_1"
			}
			t.Run(name, func(t *testing.T) {
				var hits atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Retry-After", "90")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached"}}`))
				}))
				defer server.Close()

				base, err := uniaiProvider.New(uniaiProvider.Config{
					Provider: provider,
					Endpoint: server.URL,
					APIKey:   "test-key",
					Model:    "gpt-5.2",
					Pricing:  &uniaiapi.PricingCatalog{},
				})
				if err != nil {
					t.Fatal(err)
				}
				client := NewFallbackClient(FallbackClientOptions{Primary: base})
				start := time.Now()
				_, chatErr := client.Chat(context.Background(), llm.Request{
					MaxRetries: maxRetries,
					Messages:   []llm.Message{{Role: "user", Content: "ping"}},
				})
				if chatErr == nil {
					t.Fatal("expected 429 error")
				}
				if got := hits.Load(); got != 1 {
					t.Fatalf("HTTP hits = %d, want 1 (no SDK internal retry or same-profile retry)", got)
				}
				if got := parseRetryAfter(chatErr); got != 90*time.Second {
					t.Fatalf("parseRetryAfter(%s 429) = %s, want 90s from HTTP header", provider, got)
				}
				if !strings.Contains(chatErr.Error(), "1m30s") {
					t.Fatalf("expected reset window note in >60s Retry-After error (maxRetries=%d), got %q", maxRetries, chatErr.Error())
				}
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("Retry-After > 60s should not sleep, elapsed = %s", elapsed)
				}
			})
		}
	}

	t.Run("openai insufficient_quota makes 1 HTTP hit and fails over without SDK internal retries", func(t *testing.T) {
		var primaryHits, fallbackHits atomic.Int32
		primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			primaryHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`))
		}))
		defer primaryServer.Close()

		fallbackServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fallbackHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cmpl-fb","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"fallback ok"},"finish_reason":"stop"}]}`))
		}))
		defer fallbackServer.Close()

		primaryBase, err := uniaiProvider.New(uniaiProvider.Config{
			Provider: "openai",
			Endpoint: primaryServer.URL,
			APIKey:   "test-key",
			Model:    "gpt-5.2",
			Pricing:  &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatal(err)
		}
		fallbackBase, err := uniaiProvider.New(uniaiProvider.Config{
			Provider: "openai",
			Endpoint: fallbackServer.URL,
			APIKey:   "test-key",
			Model:    "gpt-5.2-backup",
			Pricing:  &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatal(err)
		}

		client := NewFallbackClient(FallbackClientOptions{
			Primary:   primaryBase,
			Fallbacks: []FallbackCandidate{{Profile: "backup", Model: "gpt-5.2-backup", Client: fallbackBase}},
		})
		res, chatErr := client.Chat(context.Background(), llm.Request{
			Messages: []llm.Message{{Role: "user", Content: "hello"}},
		})
		if chatErr != nil || res.Text != "fallback ok" {
			t.Fatalf("res=%+v err=%v, want fallback ok", res, chatErr)
		}
		if primaryHits.Load() != 1 || fallbackHits.Load() != 1 {
			t.Fatalf("HTTP hits primary=%d fallback=%d, want 1 and 1", primaryHits.Load(), fallbackHits.Load())
		}
	})
}

func TestOpaqueLarge400ReachesEngineContextCompactionWithoutFallbackSwallowing(t *testing.T) {
	primaryCalls := 0
	fallbackCalls := 0
	compactCalls := 0

	primary := &testLLMClient{chatFn: func(_ context.Context, req llm.Request) (llm.Result, error) {
		if strings.HasSuffix(req.Scene, ".context_compact") {
			compactCalls++
			return llm.Result{Text: `{"summary":"compacted","user_intent":["finish"],"references":{"files":[],"directories":[],"urls":[]},"progress":{"completed":["step1"],"in_progress":[],"pending":[]},"intermediate_results":[]}`}, nil
		}
		primaryCalls++
		if llm.EstimateRequestTokens(req) > llm.OpaqueContextLengthTokenThreshold {
			return llm.Result{}, errors.New(`POST "https://api.example.invalid/v1/chat/completions": 400 Bad Request`)
		}
		return llm.Result{Text: `{"type":"final","output":"compacted-ok"}`}, nil
	}}
	fallback := &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
		fallbackCalls++
		return llm.Result{Text: `{"type":"final","output":"wrong-fallback"}`}, nil
	}}

	wrapped := NewFallbackClient(FallbackClientOptions{
		Primary:   primary,
		Fallbacks: []FallbackCandidate{{Model: "backup", Client: fallback}},
	})
	cfg := agent.Config{
		MaxSteps:          3,
		DefaultModel:      "custom-large-window-model",
		ContextCompaction: agent.NewContextCompactionConfig(true, 0.99),
	}
	engine := agent.New(wrapped, tools.NewRegistry(), cfg, agent.DefaultPromptSpec())
	history := []llm.Message{
		{Role: "user", Content: strings.Repeat("h", 310_000)},
	}
	final, _, err := engine.Run(context.Background(), "follow up question", agent.RunOptions{
		Scene:               "chat.loop",
		History:             history,
		HistoryBoundaries:   []string{"old-boundary"},
		ContextWindowTokens: 500_000,
	})
	if err != nil || final == nil || final.Output != "compacted-ok" {
		t.Fatalf("final=%+v err=%v, want compacted-ok", final, err)
	}
	if primaryCalls != 2 || compactCalls != 1 || fallbackCalls != 0 {
		t.Fatalf("primaryCalls=%d compactCalls=%d fallbackCalls=%d, want 2, 1, 0", primaryCalls, compactCalls, fallbackCalls)
	}

	// End-to-end over real HTTP + uniai client: a 310,000-byte request answered with plain-text
	// "400 Bad Request" body must fast-path into compaction in 1 HTTP call with 0 fallback hops.
	var httpPrimaryChatHits, httpCompactHits, httpFallbackHits atomic.Int32
	primaryHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		if r.Body != nil {
			buf := make([]byte, 400_000)
			for {
				n, err := r.Body.Read(buf)
				body = append(body, buf[:n]...)
				if err != nil {
					break
				}
			}
		}
		if !strings.Contains(string(body), "follow up question") {
			httpCompactHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cmpl-compact","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"{\"summary\":\"compacted\",\"user_intent\":[\"finish\"],\"references\":{\"files\":[],\"directories\":[],\"urls\":[]},\"progress\":{\"completed\":[\"step1\"],\"in_progress\":[],\"pending\":[]},\"intermediate_results\":[]}"},"finish_reason":"stop"}]}`))
			return
		}
		if len(body) > 300_000 {
			httpPrimaryChatHits.Add(1)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("400 Bad Request"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		httpPrimaryChatHits.Add(1)
		_, _ = w.Write([]byte(`{"id":"cmpl-ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"{\"type\":\"final\",\"output\":\"http-compacted-ok\"}"},"finish_reason":"stop"}]}`))
	}))
	defer primaryHTTP.Close()

	fallbackHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpFallbackHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cmpl-fb","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"{\"type\":\"final\",\"output\":\"wrong-fallback\"}"},"finish_reason":"stop"}]}`))
	}))
	defer fallbackHTTP.Close()

	realPrimary, err := uniaiProvider.New(uniaiProvider.Config{
		Provider: "openai",
		Endpoint: primaryHTTP.URL,
		APIKey:   "test-key",
		Model:    "custom-large-window-model",
		CacheTTL: "off",
		Pricing:  &uniaiapi.PricingCatalog{},
	})
	if err != nil {
		t.Fatal(err)
	}
	realFallback, err := uniaiProvider.New(uniaiProvider.Config{
		Provider: "openai",
		Endpoint: fallbackHTTP.URL,
		APIKey:   "test-key",
		Model:    "backup",
		CacheTTL: "off",
		Pricing:  &uniaiapi.PricingCatalog{},
	})
	if err != nil {
		t.Fatal(err)
	}
	httpEngine := agent.New(
		NewFallbackClient(FallbackClientOptions{
			Primary:   realPrimary,
			Fallbacks: []FallbackCandidate{{Model: "backup", Client: realFallback}},
		}),
		tools.NewRegistry(),
		cfg,
		agent.DefaultPromptSpec(),
	)
	httpFinal, _, err := httpEngine.Run(context.Background(), "follow up question", agent.RunOptions{
		Scene:               "chat.loop",
		History:             history,
		HistoryBoundaries:   []string{"old-boundary"},
		ContextWindowTokens: 500_000,
	})
	if err != nil || httpFinal == nil || httpFinal.Output != "http-compacted-ok" {
		t.Fatalf("httpFinal=%+v err=%v, want http-compacted-ok", httpFinal, err)
	}
	if httpPrimaryChatHits.Load() != 2 || httpCompactHits.Load() != 1 || httpFallbackHits.Load() != 0 {
		t.Fatalf("HTTP hits primaryChat=%d compact=%d fallback=%d, want 2 (1 fast-path 400 + 1 post-compaction), 1, 0",
			httpPrimaryChatHits.Load(), httpCompactHits.Load(), httpFallbackHits.Load())
	}
}
