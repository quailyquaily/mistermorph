package llmutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/llm"
)

func TestRouteClientRetriesTimeoutWithoutFallback(t *testing.T) {
	for _, weighted := range []bool{false, true} {
		t.Run(fmt.Sprintf("weighted=%v", weighted), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := llmconfig.ClientConfig{Model: "main"}
				route := ResolvedRoute{ClientConfig: cfg}
				if weighted {
					route.Candidates = []ResolvedCandidate{{ClientConfig: cfg, Weight: 1}}
				}
				var calls []time.Time
				client, err := BuildRouteClient(route, nil, func(llmconfig.ClientConfig, RuntimeValues) (llm.Client, error) {
					return &testLLMClient{chatFn: func(ctx context.Context, req llm.Request) (llm.Result, error) {
						if ctx.Err() != nil || req.Model != "main" || req.Messages[0].Content != "task" {
							t.Fatalf("retry changed request or reused expired context: %+v, %v", req, ctx.Err())
						}
						calls = append(calls, time.Now())
						if len(calls) < 6 {
							return llm.Result{}, context.DeadlineExceeded
						}
						return llm.Result{Text: "ok"}, nil
					}}, nil
				}, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				result, err := client.Chat(context.Background(), llm.Request{Model: "main", Messages: []llm.Message{{Role: "user", Content: "task"}}})
				if err != nil || result.Text != "ok" || len(calls) != 6 {
					t.Fatalf("result=%+v err=%v calls=%d", result, err, len(calls))
				}
				for i := 1; i < len(calls); i++ {
					limit := time.Second << (i - 1)
					if delay := calls[i].Sub(calls[i-1]); delay < limit/2 || delay > limit {
						t.Fatalf("retry %d delay=%s, want [%s,%s]", i, delay, limit/2, limit)
					}
				}
			})
		})
	}
}

func TestFallbackClientRetriesEachModelBeforeSwitching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var models []string
		makeClient := func(model string) llm.Client {
			return &testLLMClient{chatFn: func(_ context.Context, req llm.Request) (llm.Result, error) {
				if req.Model != model {
					t.Fatalf("model=%q, want %q", req.Model, model)
				}
				models = append(models, model)
				return llm.Result{}, context.DeadlineExceeded
			}}
		}
		client := NewFallbackClient(FallbackClientOptions{
			Primary:   makeClient("main"),
			Fallbacks: []FallbackCandidate{{Model: "backup", Client: makeClient("backup")}},
		})
		_, err := client.Chat(context.Background(), llm.Request{Model: "main"})
		want := []string{"main", "main", "main", "main", "main", "main", "backup", "backup", "backup", "backup", "backup", "backup"}
		if !errors.Is(err, context.DeadlineExceeded) || !reflect.DeepEqual(models, want) {
			t.Fatalf("models=%v err=%v", models, err)
		}
	})
}

func TestFallbackClientRequestRetryClassification(t *testing.T) {
	hugeReq := llm.Request{
		Messages: []llm.Message{{Role: "user", Content: strings.Repeat("a", 305000)}},
	}
	smallReq := llm.Request{
		Messages: []llm.Message{{Role: "user", Content: "short prompt"}},
	}
	for _, tt := range []struct {
		name              string
		req               llm.Request
		err               error
		calls             int
		wantContextLength bool
	}{
		{name: "wrapped deadline", err: fmt.Errorf("request: %w", context.DeadlineExceeded), calls: 6},
		{name: "network timeout", err: &net.DNSError{IsTimeout: true}, calls: 6},
		{name: "timeout message", err: errors.New("upstream request timed out"), calls: 6},
		{name: "408", err: errors.New("status 408: request timeout"), calls: 6},
		{name: "504", err: errors.New("status 504: gateway timeout"), calls: 6},
		{name: "subscription HTTP 408", err: errors.New("codex subscription inference failed with HTTP 408"), calls: 6},
		{name: "subscription HTTP 504", err: errors.New("codex subscription inference failed with HTTP 504"), calls: 6},
		{name: "500", err: errors.New("status 500: server error"), calls: 6},
		{name: "503", err: errors.New("status 503: unavailable"), calls: 6},
		{name: "529", err: errors.New("HTTP 529: overloaded"), calls: 6},
		{name: "400", req: smallReq, err: errors.New("status 400: bad request"), calls: 1},
		{name: "NaN 400", err: errors.New("status 400: Floating point NaN"), calls: 6},
		{name: "malformed 400 with body", req: hugeReq, err: errors.New("status 400: invalid JSON in tool arguments"), calls: 1},
		{name: "context length 400", req: smallReq, err: errors.New("status 400: maximum context length exceeded"), calls: 1, wantContextLength: true},
		{name: "413 structured request_too_large body", req: smallReq, err: errors.New(`HTTP 413: {"error":{"type":"request_too_large","message":"payload too large"}}`), calls: 1, wantContextLength: true},
		{name: "bare 413 reason phrase huge request", req: hugeReq, err: errors.New("HTTP 413: payload too large"), calls: 1, wantContextLength: true},
		{name: "bare 413 reason phrase small request", req: smallReq, err: errors.New("HTTP 413: payload too large"), calls: 1, wantContextLength: false},
		{name: "bare 413 SDK reason phrase small request", req: smallReq, err: errors.New(`POST "https://api.example.invalid/v1/chat/completions": 413 Request Entity Too Large`), calls: 1, wantContextLength: false},
		{name: "opaque empty 400 huge request", req: hugeReq, err: errors.New("status 400: bad request"), calls: 1, wantContextLength: true},
		{name: "opaque empty 400 SDK huge request", req: hugeReq, err: errors.New(`POST "https://api.example.invalid/v1/chat/completions": 400 Bad Request`), calls: 1, wantContextLength: true},
		{name: "opaque empty 400 small request", req: smallReq, err: errors.New(`POST "https://api.example.invalid/v1/chat/completions": 400 Bad Request`), calls: 1, wantContextLength: false},
		{name: "bare 413 small request without context phrase", req: smallReq, err: errors.New("HTTP 413"), calls: 1, wantContextLength: false},
		{name: "400 body mentioning timed out is still non-retryable 400", req: smallReq, err: errors.New(`POST "https://api.example.invalid/v1/chat/completions": 400 Bad Request {"error":{"message":"invalid parameter 'timed out'"}}`), calls: 1, wantContextLength: false},
		{name: "EOF", err: io.EOF, calls: 6},
		{name: "unexpected EOF", err: io.ErrUnexpectedEOF, calls: 6},
		{name: "connection refused", err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, calls: 6},
		{name: "connection reset", err: &net.OpError{Op: "read", Err: syscall.ECONNRESET}, calls: 6},
		{name: "DNS failure", err: &net.DNSError{Err: "no such host"}, calls: 6},
		{name: "unmatched", err: errors.New("unknown provider failure"), calls: 6},
		{name: "401", err: errors.New("HTTP 401: unauthorized"), calls: 1},
		{name: "403", err: errors.New("HTTP 403: forbidden"), calls: 1},
		{name: "404", err: errors.New("HTTP 404: model not found"), calls: 1},
		{name: "415", err: errors.New("HTTP 415: unsupported media"), calls: 1},
		{name: "422", err: errors.New("HTTP 422: unprocessable entity"), calls: 1},
		{name: "429", err: errors.New("HTTP 429: too many requests"), calls: 6},
		{name: "rate limit", err: errors.New("rate limit reached"), calls: 6},
		{name: "hard quota 429", err: errors.New("HTTP 429: insufficient_quota"), calls: 1},
		{name: "transient 429 retry-after > 60s", err: errors.New("HTTP 429: too many requests; Retry-After: 65"), calls: 1},
		{name: "canceled", err: context.Canceled, calls: 1},
		{name: "wrapped canceled", err: fmt.Errorf("request: %w", context.Canceled), calls: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				var notifications []RetryEvent
				ctx := WithRetryNotification(context.Background(), func(_ context.Context, event RetryEvent) {
					notifications = append(notifications, event)
				})
				client := NewFallbackClient(FallbackClientOptions{Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					calls++
					return llm.Result{}, tt.err
				}}})
				_, err := client.Chat(ctx, tt.req)
				if !errors.Is(err, tt.err) || calls != tt.calls {
					t.Fatalf("err=%v calls=%d, want %d", err, calls, tt.calls)
				}
				if gotMarked := errors.Is(err, llm.ErrContextLength); gotMarked != tt.wantContextLength {
					t.Fatalf("errors.Is(err, ErrContextLength)=%v, want %v (err=%v)", gotMarked, tt.wantContextLength, err)
				}
				if gotCtxLen := llm.IsContextLengthError(err); gotCtxLen != tt.wantContextLength {
					t.Fatalf("IsContextLengthError(err)=%v, want %v (err=%v)", gotCtxLen, tt.wantContextLength, err)
				}
				if len(notifications) != tt.calls-1 {
					t.Fatalf("notifications=%d, want %d", len(notifications), tt.calls-1)
				}
			})
		})
	}
}

func TestFallbackClientNotifiesEveryRetryBeforeWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var notices []RetryEvent
		var notifiedAt []time.Time
		var calls []time.Time
		clientFor := func(failures int) llm.Client {
			count := 0
			return &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
				calls = append(calls, time.Now())
				count++
				if count <= failures {
					return llm.Result{}, errors.New(`POST "https://example.invalid/v1/chat/completions?key=secret": 504 Gateway Timeout`)
				}
				return llm.Result{Text: "ok"}, nil
			}}
		}
		client := NewFallbackClient(FallbackClientOptions{
			Primary: clientFor(6), PrimaryProfile: "primary",
			Fallbacks: []FallbackCandidate{{Profile: "backup", Model: "backup-model", Client: clientFor(2)}},
		})
		ctx := WithRetryNotification(context.Background(), func(_ context.Context, event RetryEvent) {
			notices = append(notices, event)
			notifiedAt = append(notifiedAt, time.Now())
			if time.Now() != calls[len(calls)-1] {
				t.Fatal("retry notification was delayed until after backoff")
			}
		})
		result, err := client.Chat(ctx, llm.Request{Model: "main-model", Scene: "chat.loop"})
		if err != nil || result.Text != "ok" || len(notices) != 7 {
			t.Fatalf("result=%+v err=%v notices=%+v", result, err, notices)
		}
		for i, event := range notices {
			attempt, profile, model, nextCall := i+1, "primary", "main-model", i+1
			if i >= 5 {
				attempt, profile, model, nextCall = i-4, "backup", "backup-model", i+2
			}
			if event.Attempt != attempt || event.MaxRetries != 5 || event.Profile != profile || event.Model != model || event.Scene != "chat.loop" {
				t.Fatalf("notice %d = %+v", i, event)
			}
			if event.Reason != "HTTP 504 Gateway Timeout" || calls[nextCall].Sub(notifiedAt[i]) != event.Delay {
				t.Fatalf("notice %d has wrong reason or delay: %+v", i, event)
			}
			if text := event.StatusText(); !strings.Contains(text, "504") || !strings.Contains(text, fmt.Sprintf("%d/5", attempt)) || strings.Contains(text, "secret") || strings.Contains(text, "example.invalid") {
				t.Fatalf("unsafe or incomplete status: %q", text)
			}
		}
	})
}

func TestRetryReasonDescriptions(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "Request timed out"},
		{fmt.Errorf("response: %w", io.ErrUnexpectedEOF), "Response stream interrupted"},
		{io.EOF, "Response stream interrupted"},
		{&net.DNSError{Err: "no such host"}, "DNS lookup failed"},
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, "Connection refused"},
		{&net.OpError{Op: "dial", Err: syscall.ENETUNREACH}, "Network connection failed"},
		{errors.New(`Post "http://127.0.0.1:3425/v1/responses": dial tcp 127.0.0.1:3425: connect: connection refused`), "Connection refused"},
		{errors.New("read tcp 10.0.0.2:51234->1.2.3.4:443: read: connection reset by peer"), "Connection reset"},
		{errors.New("dial tcp: lookup api.example.invalid: no such host"), "DNS lookup failed"},
		{errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"), "TLS handshake failed"},
		{errors.New("read response: unexpected EOF"), "Response stream interrupted"},
		{errors.New("rate limit reached for requests"), "HTTP 429 Too Many Requests"},
		{errors.New("Overloaded"), "Model service overloaded"},
		{errors.New("openai API request failed with status 500: upstream error"), "HTTP 500 Internal Server Error"},
		{errors.New("invalid anthropic replay content: json: error calling MarshalJSON for type json.RawMessage: unexpected end of JSON input"), "Request or response encoding failed"},
		{fmt.Errorf("%w: missing output", errInvalidResponse), "Invalid model response"},
		{fmt.Errorf("%w: final response missing non-empty output: %w", errInvalidResponse, &llm.EmptyResponseError{FinishReason: llm.FinishReasonLength, OutputTokens: 8192}), "Model hit its output limit (8192 tokens) before answering"},
		{fmt.Errorf("%w: %w", errInvalidResponse, &llm.EmptyResponseError{FinishReason: llm.FinishReasonLength}), "Model hit its output limit before answering"},
		{fmt.Errorf("%w: %w", errInvalidResponse, &llm.EmptyResponseError{FinishReason: llm.FinishReasonContentFilter}), "Response blocked by the provider's content filter"},
		{fmt.Errorf("%w: %w", errInvalidResponse, &llm.EmptyResponseError{FinishReason: llm.FinishReasonStop}), "Model returned an empty answer"},
		{errors.New("openai responses incomplete: max_output_tokens"), "Model hit its output limit before answering"},
		{errors.New("openai responses incomplete: content_filter"), "Response blocked by the provider's content filter"},
		{errors.New(`anthropic API request failed with status 400: {"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}`), "Request is larger than the model's context window"},
		{errors.New("openai API request failed with status 429: insufficient_quota"), "Model account is out of quota or credit"},
		{errors.New("HTTP 503: upstream private details"), "HTTP 503 Service Unavailable"},
		{errors.New("unknown error with secret"), "Model service request failed"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			if got := retryReasonDescription(tt.err); got != tt.want {
				t.Fatalf("reason=%q, want %q", got, tt.want)
			}
		})
	}
}

func TestFallbackClientStopsWhenTaskEnds(t *testing.T) {
	for _, phase := range []string{"before request", "during request", "during backoff"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				notifications := 0
				ctx = WithRetryNotification(ctx, func(context.Context, RetryEvent) { notifications++ })
				if phase == "before request" {
					cancel()
				}
				calls, fallbackCalls := 0, 0
				client := NewFallbackClient(FallbackClientOptions{
					Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						calls++
						if phase == "during request" {
							cancel()
						} else if phase == "during backoff" {
							timer := time.AfterFunc(100*time.Millisecond, cancel)
							t.Cleanup(func() { timer.Stop() })
						}
						return llm.Result{}, context.DeadlineExceeded
					}},
					Fallbacks: []FallbackCandidate{{Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						fallbackCalls++
						return llm.Result{}, nil
					}}}},
				})
				start := time.Now()
				_, err := client.Chat(ctx, llm.Request{})
				wantCalls := 1
				if phase == "before request" {
					wantCalls = 0
				}
				if !errors.Is(err, context.Canceled) || calls != wantCalls || fallbackCalls != 0 || time.Since(start) > 100*time.Millisecond {
					t.Fatalf("err=%v calls=%d fallback=%d elapsed=%v", err, calls, fallbackCalls, time.Since(start))
				}
				wantNotifications := 0
				if phase == "during backoff" {
					wantNotifications = 1
				}
				if notifications != wantNotifications {
					t.Fatalf("notifications=%d, want %d", notifications, wantNotifications)
				}
			})
		})
	}
}

func TestFallbackClientRequestRetrySeparatesStreams(t *testing.T) {
	for _, alreadyDone := range []bool{false, true} {
		t.Run(fmt.Sprintf("alreadyDone=%v", alreadyDone), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				var buffer strings.Builder
				var streams []string
				client := NewFallbackClient(FallbackClientOptions{Primary: &testLLMClient{chatFn: func(_ context.Context, req llm.Request) (llm.Result, error) {
					calls++
					text := "partial"
					if calls == 2 {
						text = "complete"
					}
					if err := req.OnStream(llm.StreamEvent{Delta: text}); err != nil {
						return llm.Result{}, err
					}
					if buffer.String() != text {
						t.Fatalf("stream was buffered or mixed with previous attempt: %q", buffer.String())
					}
					if calls == 2 || alreadyDone {
						if err := req.OnStream(llm.StreamEvent{Done: true}); err != nil {
							return llm.Result{}, err
						}
					}
					if calls == 1 {
						return llm.Result{}, context.DeadlineExceeded
					}
					return llm.Result{Text: "complete"}, nil
				}}})
				result, err := client.Chat(context.Background(), llm.Request{OnStream: func(event llm.StreamEvent) error {
					buffer.WriteString(event.Delta)
					if event.Done {
						streams = append(streams, buffer.String())
						buffer.Reset()
					}
					return nil
				}})
				if err != nil || result.Text != "complete" || !reflect.DeepEqual(streams, []string{"partial", "complete"}) {
					t.Fatalf("result=%+v err=%v streams=%v", result, err, streams)
				}
			})
		})
	}
}

func TestFallbackClientTaskDeadlineInterruptsBackoff(t *testing.T) {
	for _, requestErr := range []error{context.DeadlineExceeded, io.EOF, errors.New("HTTP 400: floating point NaN")} {
		t.Run(requestErr.Error(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				defer cancel()
				calls := 0
				primary := &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
					calls++
					return llm.Result{}, requestErr
				}}
				client := NewFallbackClient(FallbackClientOptions{Primary: primary, Fallbacks: []FallbackCandidate{{Client: primary}}})
				start := time.Now()
				_, err := client.Chat(ctx, llm.Request{})
				if !errors.Is(err, context.DeadlineExceeded) || calls != 1 || time.Since(start) != 100*time.Millisecond {
					t.Fatalf("err=%v calls=%d elapsed=%s", err, calls, time.Since(start))
				}
			})
		})
	}
}

func TestFallbackClientDoesNotRetryStreamConsumerFailure(t *testing.T) {
	for _, failOnDone := range []bool{false, true} {
		t.Run(fmt.Sprint(failOnDone), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				consumerErr := errors.New("consumer stopped reading")
				calls, fallbackCalls := 0, 0
				client := NewFallbackClient(FallbackClientOptions{
					Primary: &testLLMClient{chatFn: func(_ context.Context, req llm.Request) (llm.Result, error) {
						calls++
						if err := req.OnStream(llm.StreamEvent{Delta: "partial"}); err != nil {
							return llm.Result{}, fmt.Errorf("stream: %w", err)
						}
						return llm.Result{}, io.EOF
					}},
					Fallbacks: []FallbackCandidate{{Client: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						fallbackCalls++
						return llm.Result{Text: "unexpected"}, nil
					}}}},
				})
				_, err := client.Chat(context.Background(), llm.Request{OnStream: func(event llm.StreamEvent) error {
					if event.Done == failOnDone {
						return consumerErr
					}
					return nil
				}})
				if !errors.Is(err, consumerErr) || calls != 1 || fallbackCalls != 0 {
					t.Fatalf("err=%v calls=%d fallback=%d", err, calls, fallbackCalls)
				}
			})
		})
	}
}

func TestFallbackClientResultValidationSeparatesStreams(t *testing.T) {
	for _, alreadyDone := range []bool{false, true} {
		t.Run(fmt.Sprint(alreadyDone), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				var buffer strings.Builder
				var streams []string
				client := NewFallbackClient(FallbackClientOptions{Primary: &testLLMClient{chatFn: func(_ context.Context, req llm.Request) (llm.Result, error) {
					calls++
					text := "null"
					if calls == 2 {
						text = "answer"
					}
					if err := req.OnStream(llm.StreamEvent{Delta: text}); err != nil {
						return llm.Result{}, err
					}
					if alreadyDone || calls == 2 {
						if err := req.OnStream(llm.StreamEvent{Done: true}); err != nil {
							return llm.Result{}, err
						}
					}
					return llm.Result{Text: text}, nil
				}}})
				result, err := client.Chat(context.Background(), llm.Request{
					ValidateResult: func(result llm.Result) error {
						if result.Text == "null" {
							return errors.New("empty answer")
						}
						return nil
					},
					OnStream: func(event llm.StreamEvent) error {
						buffer.WriteString(event.Delta)
						if event.Done {
							streams = append(streams, buffer.String())
							buffer.Reset()
						}
						return nil
					},
				})
				if err != nil || result.Text != "answer" || calls != 2 || !reflect.DeepEqual(streams, []string{"null", "answer"}) {
					t.Fatalf("result=%+v err=%v calls=%d streams=%v", result, err, calls, streams)
				}
			})
		})
	}
}

func TestFallbackClientDoesNotValidateUnrelatedJSON(t *testing.T) {
	calls := 0
	client := NewFallbackClient(FallbackClientOptions{Primary: &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
		calls++
		return llm.Result{Text: `{"title":"topic"}`}, nil
	}}})
	result, err := client.Chat(context.Background(), llm.Request{ForceJSON: true, Scene: "console.topic_title"})
	if err != nil || result.Text != `{"title":"topic"}` || calls != 1 {
		t.Fatalf("result=%+v err=%v calls=%d", result, err, calls)
	}
}

func TestFallbackClientRequestMaxRetries(t *testing.T) {
	for _, tt := range []struct {
		maxRetries int
		calls      int
	}{
		{-1, 6}, {0, 6}, {1, 1}, {3, 3}, {8, 8},
	} {
		t.Run(fmt.Sprint(tt.maxRetries), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := map[string]int{}
				clientFor := func(profile string) llm.Client {
					return &testLLMClient{chatFn: func(context.Context, llm.Request) (llm.Result, error) {
						calls[profile]++
						return llm.Result{}, context.DeadlineExceeded
					}}
				}
				var notices []RetryEvent
				ctx := WithRetryNotification(context.Background(), func(_ context.Context, event RetryEvent) {
					notices = append(notices, event)
				})
				client := NewFallbackClient(FallbackClientOptions{
					Primary:   clientFor("primary"),
					Fallbacks: []FallbackCandidate{{Profile: "backup", Client: clientFor("backup")}},
				})
				_, err := client.Chat(ctx, llm.Request{MaxRetries: tt.maxRetries})
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("Chat() error = %v", err)
				}
				// The limit is per profile, as the default is.
				if calls["primary"] != tt.calls || calls["backup"] != tt.calls {
					t.Fatalf("calls = %v, want %d on each profile", calls, tt.calls)
				}
				if len(notices) != 2*(tt.calls-1) {
					t.Fatalf("notices = %d, want %d", len(notices), 2*(tt.calls-1))
				}
				for _, notice := range notices {
					if notice.MaxRetries != tt.calls-1 {
						t.Fatalf("notice max retries = %d, want %d", notice.MaxRetries, tt.calls-1)
					}
				}
			})
		})
	}
}
