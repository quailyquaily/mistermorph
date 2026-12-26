package llmutil

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/quailyquaily/mistermorph/llm"
)

var fallbackStatusPattern = regexp.MustCompile(`\b(?:status(?:\s+code)?|http)\s+(\d{3})\b`)

type FallbackCandidate struct {
	Profile string
	Model   string
	Client  llm.Client
}

type FallbackClientOptions struct {
	Primary        llm.Client
	PrimaryProfile string
	PrimaryModel   string
	Fallbacks      []FallbackCandidate
	Logger         *slog.Logger
}

type fallbackClient struct {
	primary        llm.Client
	primaryProfile string
	primaryModel   string
	fallbacks      []FallbackCandidate
	logger         *slog.Logger
}

func NewFallbackClient(opts FallbackClientOptions) llm.Client {
	if opts.Primary == nil {
		return nil
	}
	fallbacks := make([]FallbackCandidate, 0, len(opts.Fallbacks))
	for _, fallback := range opts.Fallbacks {
		if fallback.Client == nil {
			continue
		}
		fallback.Profile = strings.TrimSpace(fallback.Profile)
		fallback.Model = strings.TrimSpace(fallback.Model)
		fallbacks = append(fallbacks, fallback)
	}
	return &fallbackClient{
		primary:        opts.Primary,
		primaryProfile: strings.TrimSpace(opts.PrimaryProfile),
		primaryModel:   strings.TrimSpace(opts.PrimaryModel),
		fallbacks:      fallbacks,
		logger:         opts.Logger,
	}
}

// Unwrap is the primary client: the one a request goes to first.
func (c *fallbackClient) Unwrap() llm.Client {
	if c == nil {
		return nil
	}
	return c.primary
}

func (c *fallbackClient) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	if c == nil || c.primary == nil {
		return llm.Result{}, errors.New("fallback client is not initialized")
	}
	hasFallbacks := len(c.fallbacks) > 0
	result, primaryAttempts, primaryErr := c.chatWithRetryFrom(ctx, c.primary, req, c.primaryProfile, 0, hasFallbacks)
	if primaryErr == nil || ctx.Err() != nil || errors.Is(primaryErr, context.Canceled) || !hasFallbacks {
		return result, primaryErr
	}
	reason, ok := fallbackEligibleReason(primaryErr)
	if !ok {
		return llm.Result{}, primaryErr
	}
	c.logFallback("llm_profile_fallback_triggered", 0, "", "", reason, primaryErr)

	maxRetries := effectiveMaxRetries(req)
	primaryCanResume429 := primaryAttempts <= maxRetries && isRetryableTransient429(primaryErr, reason)

	lastErr := primaryErr
	for idx, fallback := range c.fallbacks {
		fallbackReq := req
		fallbackReq.Model = fallback.Model
		moreAlternatives := idx+1 < len(c.fallbacks) || primaryCanResume429

		result, _, err := c.chatWithRetryFrom(ctx, fallback.Client, fallbackReq, fallback.Profile, 0, moreAlternatives)
		if err == nil {
			c.logFallback("llm_profile_fallback_succeeded", idx+1, fallback.Profile, fallback.Model, reason, lastErr)
			return result, nil
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return llm.Result{}, err
		}
		if isContextLengthFailure(err, fallbackReq) {
			return llm.Result{}, llm.MarkContextLengthError(err)
		}
		lastErr = err
		nextReason, eligible := fallbackEligibleReason(err)
		if !eligible {
			return llm.Result{}, err
		}
		c.logFallback("llm_profile_fallback_candidate_failed", idx+1, fallback.Profile, fallback.Model, nextReason, err)
	}
	c.logFallback("llm_profile_fallback_exhausted", len(c.fallbacks), "", "", reason, lastErr)

	// When all fallbacks are exhausted and primary deferred remaining retries due to a transient
	// 429 (Retry-After <= 60s), finish primary's remaining retry budget up to maxRetries.
	if primaryCanResume429 {
		resumeAttempt := primaryAttempts - 1
		if shouldRetry, minDelay, capDelay := decideSameProfileRetry(primaryErr, reason, resumeAttempt, false); shouldRetry {
			if sleepErr := c.waitBeforeRetry(ctx, req, c.primaryProfile, resumeAttempt, maxRetries, normalizeRetryReason(primaryErr, reason), minDelay, capDelay, primaryErr); sleepErr != nil {
				return llm.Result{}, sleepErr
			}
			resumedRes, _, resumedErr := c.chatWithRetryFrom(ctx, c.primary, req, c.primaryProfile, primaryAttempts, false)
			if resumedErr == nil {
				return resumedRes, nil
			}
			return llm.Result{}, resumedErr
		}
	}
	return llm.Result{}, lastErr
}

func (c *fallbackClient) Close() error {
	if c == nil {
		return nil
	}
	clients := make([]llm.Client, 0, 1+len(c.fallbacks))
	clients = append(clients, c.primary)
	for _, fallback := range c.fallbacks {
		clients = append(clients, fallback.Client)
	}
	return closeDistinctClients(clients...)
}

func (c *fallbackClient) logFallback(event string, attempt int, profile string, model string, reason string, err error) {
	if c == nil || c.logger == nil {
		return
	}
	args := []any{
		"attempt", attempt,
		"primary_profile", c.primaryProfile,
		"primary_model", c.primaryModel,
		"reason", reason,
	}
	if profile = strings.TrimSpace(profile); profile != "" {
		args = append(args, "fallback_profile", profile)
	}
	if model = strings.TrimSpace(model); model != "" {
		args = append(args, "fallback_model", model)
	}
	if err != nil {
		args = append(args, "error", err.Error())
	}
	c.logger.Warn(event, args...)
}

func fallbackEligibleReason(err error) (string, bool) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, errStreamConsumer) || llm.IsContextLengthError(err) {
		return "", false
	}
	if errors.Is(err, errInvalidResponse) {
		return "invalid_response", true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout", true
	}
	if meta, ok := llm.ExtractHTTPErrorMeta(err); ok && meta.StatusCode >= 100 && meta.StatusCode <= 599 {
		return fmt.Sprintf("status_%d", meta.StatusCode), true
	}

	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	if status, ok := fallbackHTTPStatus(msg); ok {
		return fmt.Sprintf("status_%d", status), true
	}

	switch {
	case strings.Contains(msg, "too many requests"),
		strings.Contains(msg, "rate limit"):
		return "status_429", true
	case strings.Contains(msg, "context deadline exceeded"),
		strings.Contains(msg, "client.timeout exceeded"),
		strings.Contains(msg, "timeout exceeded while awaiting headers"),
		strings.Contains(msg, "i/o timeout"),
		strings.Contains(msg, "request timeout"),
		strings.Contains(msg, "deadline exceeded"),
		strings.Contains(msg, "timed out"):
		return "timeout", true
	default:
		return "request_error", true
	}
}

func fallbackHTTPStatus(msg string) (int, bool) {
	if msg = strings.TrimSpace(msg); msg == "" {
		return 0, false
	}
	match := fallbackStatusPattern.FindStringSubmatch(msg)
	if len(match) != 2 {
		return 0, false
	}
	status, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, false
	}
	return status, true
}
