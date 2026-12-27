package llmutil

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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
		httpPrimaryChatHits.Add(1)
		var parsed struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &parsed)
		if parsed.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			chunk, _ := json.Marshal(map[string]any{
				"id":     "cmpl-ok",
				"object": "chat.completion.chunk",
				"choices": []any{map[string]any{
					"index":         0,
					"delta":         map[string]string{"content": `{"type":"final","output":"http-compacted-ok"}`},
					"finish_reason": "stop",
				}},
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
			return
		}
		w.Header().Set("Content-Type", "application/json")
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

func TestReusedHTTPSConnectionAfterCountTokensCapturesRetryAfterAndHeals(t *testing.T) {
	for _, provider := range []string{"anthropic", "gemini"} {
		for _, enableHTTP2 := range []bool{false, true} {
			protoName := "http1_tls"
			if enableHTTP2 {
				protoName = "http2_tls"
			}
			t.Run(provider+"/"+protoName, func(t *testing.T) {
				var tlsConns, countHits, chatHits atomic.Int32
				srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.Contains(r.URL.Path, "count_tokens") || strings.Contains(r.URL.Path, ":countTokens") {
						countHits.Add(1)
						w.Header().Set("Content-Type", "application/json")
						if provider == "anthropic" {
							_, _ = w.Write([]byte(`{"input_tokens":7}`))
						} else {
							_, _ = w.Write([]byte(`{"totalTokens":7}`))
						}
						return
					}
					chatHits.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Retry-After", "90")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"error":{"message":"rate limit reached"}}`))
				}))
				srv.EnableHTTP2 = enableHTTP2
				srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
					if state == http.StateNew {
						tlsConns.Add(1)
					}
				}
				srv.StartTLS()
				defer srv.Close()

				prevTransport := http.DefaultTransport
				http.DefaultTransport = srv.Client().Transport
				defer func() {
					http.DefaultTransport = prevTransport
				}()

				base, err := uniaiProvider.New(uniaiProvider.Config{
					Provider: provider,
					Endpoint: srv.URL,
					APIKey:   "test-key",
					Model:    "test-model",
					Pricing:  &uniaiapi.PricingCatalog{},
				})
				if err != nil {
					t.Fatal(err)
				}

				req := llm.Request{
					MaxRetries: 1,
					Messages:   []llm.Message{{Role: "user", Content: "ping"}},
				}
				tokens, err := base.CountTokens(context.Background(), req)
				if err != nil || tokens != 7 {
					t.Fatalf("CountTokens() = (%d, %v), want (7, nil)", tokens, err)
				}
				if countHits.Load() != 1 || tlsConns.Load() != 1 {
					t.Fatalf("after CountTokens: countHits=%d tlsConns=%d, want 1 and 1", countHits.Load(), tlsConns.Load())
				}

				client := NewFallbackClient(FallbackClientOptions{Primary: base})
				start := time.Now()
				_, chatErr := client.Chat(context.Background(), req)
				if chatErr == nil {
					t.Fatal("expected 429 error")
				}
				if got := chatHits.Load(); got != 1 {
					t.Fatalf("Chat HTTP hits = %d, want 1", got)
				}
				if got := tlsConns.Load(); got != 1 {
					t.Fatalf("TLS connections opened = %d, want 1 (HTTPS connection must be reused)", got)
				}
				if got := parseRetryAfter(chatErr); got != 90*time.Second {
					t.Fatalf("parseRetryAfter() = %s, want 90s", got)
				}
				if !strings.Contains(chatErr.Error(), "1m30s") {
					t.Fatalf("expected 1m30s reset-window note, got %q", chatErr.Error())
				}
				if elapsed := time.Since(start); elapsed > 2*time.Second {
					t.Fatalf("Retry-After > 60s should not sleep, elapsed = %s", elapsed)
				}
			})
		}
	}

	t.Run("anthropic wire-level param healing works over reused HTTPS connection with in-place TLSClientConfig", func(t *testing.T) {
		var tlsConns, countHits, chatHits atomic.Int32
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "count_tokens") {
				countHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"input_tokens":12}`))
				return
			}
			chatHits.Add(1)
			bodyBytes, _ := io.ReadAll(r.Body)
			if strings.Contains(string(bodyBytes), `"cache_control"`) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"messages.0.content.0.cache_control: Extra inputs are not permitted"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"msg_tls","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"healed over reused tls"}],"stop_reason":"end_turn","usage":{"input_tokens":12,"output_tokens":4}}`))
		}))
		srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				tlsConns.Add(1)
			}
		}
		srv.StartTLS()
		defer srv.Close()

		stdTransport, ok := http.DefaultTransport.(*http.Transport)
		if !ok || stdTransport == nil {
			t.Fatalf("expected *http.Transport DefaultTransport, got %T", http.DefaultTransport)
		}
		origTLS := stdTransport.TLSClientConfig
		stdTransport.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		defer func() {
			stdTransport.TLSClientConfig = origTLS
		}()

		base, err := uniaiProvider.New(uniaiProvider.Config{
			Provider: "anthropic",
			Endpoint: srv.URL,
			APIKey:   "test-key",
			Model:    "claude-sonnet-4-5",
			CacheTTL: "short",
			Pricing:  &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatal(err)
		}
		req := llm.Request{
			Messages: []llm.Message{{
				Role: "user",
				Parts: []llm.Part{{
					Type:         llm.PartTypeText,
					Text:         "hello over reused tls",
					CacheControl: &llm.CacheControl{TTL: "short"},
				}},
			}},
		}
		if n, err := base.CountTokens(context.Background(), req); err != nil || n != 12 {
			t.Fatalf("CountTokens() = (%d, %v), want (12, nil)", n, err)
		}
		res, err := NewFallbackClient(FallbackClientOptions{Primary: base}).Chat(context.Background(), req)
		if err != nil || res.Text != "healed over reused tls" {
			t.Fatalf("Chat() res=%+v err=%v", res, err)
		}
		if countHits.Load() != 1 || chatHits.Load() != 2 || tlsConns.Load() != 1 {
			t.Fatalf("countHits=%d chatHits=%d tlsConns=%d, want 1, 2 (1 rejected + 1 healed), and 1 reused TLS conn",
				countHits.Load(), chatHits.Load(), tlsConns.Load())
		}
	})
}

func TestGeminiInsufficientQuotaInHTTPErrorMetaBodyFastFailsWithoutSameProfileRetry(t *testing.T) {
	var primaryHits, fallbackHits atomic.Int32
	primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		// uniai's Gemini adapter flattens err.Error() to error.message ("Resource has been exhausted."),
		// leaving "insufficient_quota" only in HTTPErrorMeta.Body.
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Resource has been exhausted.","status":"RESOURCE_EXHAUSTED","details":[{"reason":"insufficient_quota"}]}}`))
	}))
	defer primaryServer.Close()

	primaryBase, err := uniaiProvider.New(uniaiProvider.Config{
		Provider: "gemini",
		Endpoint: primaryServer.URL,
		APIKey:   "test-gemini-key",
		Model:    "gemini-2.5-pro",
		Pricing:  &uniaiapi.PricingCatalog{},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Single-profile: hard quota in HTTPErrorMeta.Body must make 1 HTTP request (0 retries).
	singleClient := NewFallbackClient(FallbackClientOptions{Primary: primaryBase})
	_, singleErr := singleClient.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if singleErr == nil {
		t.Fatal("expected 429 error")
	}
	if strings.Contains(strings.ToLower(singleErr.Error()), "insufficient_quota") {
		t.Fatalf("expected flattened Gemini message so test exercises HTTPErrorMeta.Body path, got %q", singleErr.Error())
	}
	if got := primaryHits.Load(); got != 1 {
		t.Fatalf("single-profile Gemini hard-quota HTTP hits = %d, want 1 (no same-profile retry)", got)
	}

	// With healthy fallback and Retry-After: 1s header: hard quota in HTTPErrorMeta.Body must
	// skip even the <=2s quick primary retry and fail over after 1 primary request.
	primaryHits.Store(0)
	primaryShortRetryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Resource has been exhausted.","code_name":"insufficient_quota"}}`))
	}))
	defer primaryShortRetryServer.Close()

	fallbackServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"gemini fallback ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer fallbackServer.Close()

	primaryBase2, err := uniaiProvider.New(uniaiProvider.Config{
		Provider: "gemini",
		Endpoint: primaryShortRetryServer.URL,
		APIKey:   "test-gemini-key",
		Model:    "gemini-2.5-pro",
		Pricing:  &uniaiapi.PricingCatalog{},
	})
	if err != nil {
		t.Fatal(err)
	}
	fallbackBase, err := uniaiProvider.New(uniaiProvider.Config{
		Provider: "gemini",
		Endpoint: fallbackServer.URL,
		APIKey:   "test-gemini-key",
		Model:    "gemini-2.5-flash",
		Pricing:  &uniaiapi.PricingCatalog{},
	})
	if err != nil {
		t.Fatal(err)
	}
	withFallback := NewFallbackClient(FallbackClientOptions{
		Primary:   primaryBase2,
		Fallbacks: []FallbackCandidate{{Profile: "backup", Model: "gemini-2.5-flash", Client: fallbackBase}},
	})
	res, fbErr := withFallback.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "hello"}},
	})
	if fbErr != nil || res.Text != "gemini fallback ok" {
		t.Fatalf("fallback res=%+v err=%v", res, fbErr)
	}
	if primaryHits.Load() != 1 || fallbackHits.Load() != 1 {
		t.Fatalf("HTTP hits primary=%d fallback=%d, want 1 and 1", primaryHits.Load(), fallbackHits.Load())
	}
}

func TestSmallPayloadBare413OpenAIAndResponsesUsesFallbackWhileLargeBare413FastPaths(t *testing.T) {
	for _, provider := range []string{"openai", "openai_resp"} {
		t.Run(provider, func(t *testing.T) {
			var primaryHits, fallbackHits atomic.Int32
			primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				primaryHits.Add(1)
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			}))
			defer primaryServer.Close()

			fallbackServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				if provider == "openai_resp" {
					_, _ = w.Write([]byte(`{"id":"resp_fb","object":"response","status":"completed","model":"gpt-5.2-backup","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"fallback after 413"}]}]}`))
					return
				}
				_, _ = w.Write([]byte(`{"id":"cmpl-fb","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"fallback after 413"},"finish_reason":"stop"}]}`))
			}))
			defer fallbackServer.Close()

			primaryBase, err := uniaiProvider.New(uniaiProvider.Config{
				Provider: provider,
				Endpoint: primaryServer.URL,
				APIKey:   "test-key",
				Model:    "gpt-5.2",
				CacheTTL: "off",
				Pricing:  &uniaiapi.PricingCatalog{},
			})
			if err != nil {
				t.Fatal(err)
			}
			fallbackBase, err := uniaiProvider.New(uniaiProvider.Config{
				Provider: provider,
				Endpoint: fallbackServer.URL,
				APIKey:   "test-key",
				Model:    "gpt-5.2-backup",
				CacheTTL: "off",
				Pricing:  &uniaiapi.PricingCatalog{},
			})
			if err != nil {
				t.Fatal(err)
			}

			client := NewFallbackClient(FallbackClientOptions{
				Primary:   primaryBase,
				Fallbacks: []FallbackCandidate{{Profile: "backup", Model: "gpt-5.2-backup", Client: fallbackBase}},
			})

			// 4-character prompt ("ping"): bare 413 must NOT be treated as context overflow and must hop to fallback.
			smallRes, smallErr := client.Chat(context.Background(), llm.Request{
				Model:    "gpt-5.2",
				Messages: []llm.Message{{Role: "user", Content: "ping"}},
			})
			if smallErr != nil || smallRes.Text != "fallback after 413" {
				t.Fatalf("%s 4-char bare 413: res=%+v err=%v, want fallback success", provider, smallRes, smallErr)
			}
			if primaryHits.Load() != 1 || fallbackHits.Load() != 1 {
				t.Fatalf("%s 4-char bare 413 hits: primary=%d fallback=%d, want 1 and 1",
					provider, primaryHits.Load(), fallbackHits.Load())
			}

			// >100,000-token payload (310,000 bytes): bare 413 must fast-path ErrContextLength in 1 call with 0 fallback hops.
			primaryHits.Store(0)
			fallbackHits.Store(0)
			_, largeErr := client.Chat(context.Background(), llm.Request{
				Model:    "gpt-5.2",
				Messages: []llm.Message{{Role: "user", Content: strings.Repeat("x", 310_000)}},
			})
			if !llm.IsContextLengthError(largeErr) || !errors.Is(largeErr, llm.ErrContextLength) {
				t.Fatalf("%s >100k bare 413: expected ErrContextLength, got %v", provider, largeErr)
			}
			if primaryHits.Load() != 1 || fallbackHits.Load() != 0 {
				t.Fatalf("%s >100k bare 413 hits: primary=%d fallback=%d, want 1 and 0",
					provider, primaryHits.Load(), fallbackHits.Load())
			}
		})
	}
}

func TestBedrockTLSThrottlingExceptionRetryAfter90MakesSingleHTTPRequest(t *testing.T) {
	if os.Getenv("FT364_BEDROCK_TLS_CHILD") == "1" {
		base, err := uniaiProvider.New(uniaiProvider.Config{
			Provider:           "bedrock",
			AwsRegion:          "us-east-1",
			AwsKey:             "AKIAIOSFODNN7EXAMPLE",
			AwsSecret:          "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
			AwsBedrockModelArn: "arn:aws:bedrock:us-east-1::foundation-model/anthropic.claude-sonnet-4-5-20250929-v1:0",
			Pricing:            &uniaiapi.PricingCatalog{},
		})
		if err != nil {
			t.Fatalf("New(bedrock) error = %v", err)
		}
		client := NewFallbackClient(FallbackClientOptions{Primary: base})
		start := time.Now()
		_, chatErr := client.Chat(context.Background(), llm.Request{
			MaxRetries: 1,
			Messages:   []llm.Message{{Role: "user", Content: "ping"}},
		})
		if chatErr == nil {
			t.Fatal("expected Bedrock ThrottlingException error")
		}
		if got := parseRetryAfter(chatErr); got != 90*time.Second {
			t.Fatalf("parseRetryAfter(bedrock) = %s, want 90s", got)
		}
		if !strings.Contains(chatErr.Error(), "1m30s") {
			t.Fatalf("expected 1m30s reset-window note, got %q", chatErr.Error())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("expected no retry sleep, elapsed = %s", elapsed)
		}
		return
	}

	const bedrockHost = "bedrock-runtime.us-east-1.amazonaws.com"
	tlsCert, certPEM := generateSelfSignedHostCert(t, bedrockHost)

	var hits atomic.Int32
	bedrockTLS := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Amzn-Errortype", "ThrottlingException")
		w.Header().Set("Retry-After", "90")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"Too many requests, please wait before trying again."}`))
	}))
	bedrockTLS.TLS = &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
	}
	bedrockTLS.StartTLS()
	defer bedrockTLS.Close()

	targetAddr := bedrockTLS.Listener.Addr().String()
	connectProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		upConn, err := net.Dial("tcp", targetAddr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			_ = upConn.Close()
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		clientConn, buf, err := hj.Hijack()
		if err != nil {
			_ = upConn.Close()
			return
		}
		_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		if buffered := buf.Reader.Buffered(); buffered > 0 {
			peeked, _ := buf.Reader.Peek(buffered)
			_, _ = upConn.Write(peeked)
		}
		go func() {
			_, _ = io.Copy(upConn, clientConn)
			_ = upConn.Close()
		}()
		_, _ = io.Copy(clientConn, upConn)
		_ = clientConn.Close()
	}))
	defer connectProxy.Close()

	tmpHome := t.TempDir()
	certFile := filepath.Join(tmpHome, "bedrock-ca.pem")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestBedrockTLSThrottlingExceptionRetryAfter90MakesSingleHTTPRequest$", "-test.v")
	env := make([]string, 0, len(os.Environ())+12)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "HOME", "TMPDIR", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
			"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
			"SSL_CERT_FILE", "AWS_MAX_ATTEMPTS", "AWS_BEARER_TOKEN_BEDROCK":
			continue
		}
		env = append(env, kv)
	}
	childTmp := filepath.Join(tmpHome, "tmp")
	if err := os.MkdirAll(childTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	env = append(env,
		"FT364_BEDROCK_TLS_CHILD=1",
		"HOME="+tmpHome,
		"TMPDIR="+childTmp,
		"XDG_CACHE_HOME="+filepath.Join(tmpHome, ".cache"),
		"XDG_CONFIG_HOME="+filepath.Join(tmpHome, ".config"),
		"XDG_DATA_HOME="+filepath.Join(tmpHome, ".local", "share"),
		"XDG_STATE_HOME="+filepath.Join(tmpHome, ".local", "state"),
		"HTTPS_PROXY="+connectProxy.URL,
		"HTTP_PROXY="+connectProxy.URL,
		"NO_PROXY=",
		"SSL_CERT_FILE="+certFile,
	)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child Bedrock TLS test failed: %v\noutput:\n%s", err, string(out))
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("Bedrock TLS ThrottlingException HTTP hits = %d, want 1\nchild output:\n%s", got, string(out))
	}
}

func generateSelfSignedHostCert(t *testing.T, dnsName string) (tls.Certificate, []byte) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: dnsName},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{dnsName},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return tlsCert, certPEM
}
