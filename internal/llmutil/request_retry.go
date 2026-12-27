package llmutil

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

const llmRequestRetries = 5

var errStreamConsumer = errors.New("llm stream consumer failed")
var errInvalidResponse = errors.New("invalid LLM response")

func effectiveMaxRetries(req llm.Request) int {
	if req.MaxRetries > 0 {
		return req.MaxRetries - 1
	}
	return llmRequestRetries
}

func (c *fallbackClient) chatWithRetry(ctx context.Context, client llm.Client, req llm.Request, profile string) (llm.Result, error) {
	res, attempts, err := c.chatWithRetryFrom(ctx, client, req, profile, 0, len(c.fallbacks) > 0)
	_ = attempts
	return res, err
}

func (c *fallbackClient) chatWithRetryFrom(
	ctx context.Context,
	client llm.Client,
	req llm.Request,
	profile string,
	startAttempt int,
	hasHealthyFallbacks bool,
) (llm.Result, int, error) {
	maxRetries := effectiveMaxRetries(req)
	attemptsUsed := startAttempt
	for attempt := startAttempt; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return llm.Result{}, attemptsUsed, err
		}
		// Each provider call creates a fresh request timeout under the task context.
		attemptReq := req
		streamOpen := false
		var streamErr error
		if req.OnStream != nil {
			attemptReq.OnStream = func(event llm.StreamEvent) error {
				streamOpen = !event.Done
				if err := req.OnStream(event); err != nil {
					streamErr = err
					return err
				}
				return nil
			}
		}
		attemptsUsed = attempt + 1
		result, err := client.Chat(ctx, attemptReq)
		if streamErr != nil {
			return llm.Result{}, attemptsUsed, errors.Join(errStreamConsumer, streamErr)
		}
		if err == nil && req.ValidateResult != nil {
			if validationErr := req.ValidateResult(result); validationErr != nil {
				err = fmt.Errorf("%w: %w", errInvalidResponse, validationErr)
			}
		}
		if err == nil {
			return result, attemptsUsed, nil
		}
		if ctx.Err() != nil {
			return llm.Result{}, attemptsUsed, ctx.Err()
		}
		if errors.Is(err, context.Canceled) {
			return llm.Result{}, attemptsUsed, err
		}
		// End a partial stream before another attempt or fallback starts. Done is
		// the per-request boundary used by streaming parsers, not task completion.
		if streamOpen {
			if streamErr := req.OnStream(llm.StreamEvent{Done: true}); streamErr != nil {
				return llm.Result{}, attemptsUsed, errors.Join(errStreamConsumer, streamErr)
			}
		}
		if isContextLengthFailure(err, req) {
			return llm.Result{}, attemptsUsed, llm.MarkContextLengthError(err)
		}
		reason, eligible := fallbackEligibleReason(err)
		if !eligible {
			return llm.Result{}, attemptsUsed, err
		}
		if attempt >= maxRetries {
			return llm.Result{}, attemptsUsed, maybeAnnotateLongRetryAfter(err, reason)
		}
		shouldRetry, minDelay, capDelay := decideSameProfileRetry(err, reason, attempt, hasHealthyFallbacks)
		if !shouldRetry {
			return llm.Result{}, attemptsUsed, maybeAnnotateLongRetryAfter(err, reason)
		}
		if sleepErr := c.waitBeforeRetry(ctx, req, profile, attempt, maxRetries, normalizeRetryReason(err, reason), minDelay, capDelay, err); sleepErr != nil {
			return llm.Result{}, attemptsUsed, sleepErr
		}
	}
}

func (c *fallbackClient) waitBeforeRetry(
	ctx context.Context,
	req llm.Request,
	profile string,
	attempt int,
	maxRetries int,
	reason string,
	minDelay time.Duration,
	capDelay time.Duration,
	err error,
) error {
	// Equal jitter: wait between half and all of 1, 2, 4, 8, then 16 seconds.
	limit := time.Second << min(attempt, 30)
	delay := limit/2 + time.Duration(rand.Int64N(int64(limit/2)))
	if minDelay > delay {
		delay = minDelay
	}
	if capDelay > 0 && delay > capDelay {
		delay = capDelay
	}
	if c.logger != nil {
		c.logger.Warn("llm_request_retry",
			"profile", profile, "model", req.Model, "scene", req.Scene,
			"retry", attempt+1, "max_retries", maxRetries, "reason", reason,
			"delay", delay, "error", err.Error())
	}
	if notify, ok := ctx.Value(retryNotificationKey{}).(func(context.Context, RetryEvent)); ok && notify != nil {
		notify(ctx, RetryEvent{
			Model: req.Model, Profile: profile, Scene: req.Scene,
			Attempt: attempt + 1, MaxRetries: maxRetries,
			Delay: delay, Reason: retryReasonDescription(err),
		})
	}
	timer := time.NewTimer(delay)
	select {
	case <-ctx.Done():
		timer.Stop()
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
