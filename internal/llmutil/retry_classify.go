package llmutil

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/llm"
)

const (
	maxRateLimitRetryDelay       = 60 * time.Second
	shortRateLimitRetryThreshold = 2 * time.Second
)

var (
	hardQuotaPattern = regexp.MustCompile(`(?i)insufficient_quota|quota[ _-]exceeded|usage[ _-]limit[ _-]reached|billing[ _-]hard[ _-]limit|credit balance (?:is )?too low|out of (?:credits|allowance)|\b(?:\d+-hour|weekly|monthly|daily) (?:usage )?limit\b|余额不足|额度不足|额度已用尽|配额已用尽|账户(?:已)?欠费`)

	transient400Pattern = regexp.MustCompile(`(?i)floating point nan|not-a-number|internal error|server overloaded|temporarily unavailable|upstream (?:error|timeout)`)

	retryAfterMSPattern       = regexp.MustCompile(`(?i)\bretry[-_]after[-_]ms["']?\s*[:=]\s*["']?(-?[0-9]+(?:\.[0-9]+)?)"?`)
	retryAfterHTTPDatePattern = regexp.MustCompile(`(?i)\bretry[-_ ]after["']?\s*[:=]?\s*["']?((?:mon|tue|wed|thu|fri|sat|sun)[a-z]*,?\s+(?:\d{1,2}[\s-][a-z]{3}[\s-]\d{2,4}\s+\d{2}:\d{2}:\d{2}\s+[a-z]{3}|[a-z]{3}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}\s+\d{4}))"?`)
	retryAfterHeaderPattern   = regexp.MustCompile(`(?i)\bretry[-_]after["']?\s*[:=]\s*["']?([^\s,;)"'}]+)"?`)
	retryAfterPhrasePattern   = regexp.MustCompile(`(?i)\bretry\s+after\s+["']?([^\s,;)"'}]+)"?(?:\s*(milliseconds?|ms|seconds?|secs?))?`)
	statusHeaderOrWordPattern = regexp.MustCompile(`(?i)\b(?:status(?:\s+code)?|http)(?:[:=]|/\d(?:\.\d)?)?\s*(\d{3})\b`)
)

func isContextLengthFailure(err error, req llm.Request) bool {
	if err == nil {
		return false
	}
	if llm.IsContextLengthError(err) {
		return true
	}
	return llm.IsContextLengthErrorForTokens(err, llm.EstimateRequestTokens(req))
}

func isHardQuotaError(err error) bool {
	if err == nil {
		return false
	}
	if hardQuotaPattern.MatchString(err.Error()) {
		return true
	}
	if meta, ok := llm.ExtractHTTPErrorMeta(err); ok && !meta.BodyEmpty && meta.Body != "" {
		return hardQuotaPattern.MatchString(meta.Body)
	}
	return false
}

func isTransient400Error(err error) bool {
	if err == nil {
		return false
	}
	if transient400Pattern.MatchString(err.Error()) {
		return true
	}
	if meta, ok := llm.ExtractHTTPErrorMeta(err); ok && !meta.BodyEmpty && meta.Body != "" {
		return transient400Pattern.MatchString(meta.Body)
	}
	return false
}

func classifyHTTPStatus(err error) (int, bool) {
	if err == nil {
		return 0, false
	}
	if meta, ok := llm.ExtractHTTPErrorMeta(err); ok && meta.StatusCode >= 100 && meta.StatusCode <= 599 {
		return meta.StatusCode, true
	}
	raw := strings.TrimSpace(err.Error())
	if raw == "" {
		return 0, false
	}
	if status, ok := fallbackHTTPStatus(strings.ToLower(raw)); ok {
		return status, true
	}
	if match := statusHeaderOrWordPattern.FindStringSubmatch(raw); len(match) == 2 {
		if status, parseErr := strconv.Atoi(match[1]); parseErr == nil {
			return status, true
		}
	}
	if match := retrySDKStatusPattern.FindStringSubmatch(raw); len(match) == 2 {
		if status, parseErr := strconv.Atoi(match[1]); parseErr == nil {
			return status, true
		}
	}
	return 0, false
}

func parseRetryAfter(err error) time.Duration {
	if err == nil {
		return 0
	}
	meta, hasMeta := llm.ExtractHTTPErrorMeta(err)
	if hasMeta {
		if d := parseRetryAfterHeaders(meta.RetryAfter, meta.RetryAfterMS); d > 0 {
			return d
		}
	}
	if d := parseRetryAfterFromText(err.Error()); d > 0 {
		return d
	}
	if hasMeta && !meta.BodyEmpty && meta.Body != "" {
		return parseRetryAfterFromText(meta.Body)
	}
	return 0
}

func parseRetryAfterFromText(msg string) time.Duration {
	if strings.TrimSpace(msg) == "" {
		return 0
	}

	if match := retryAfterMSPattern.FindStringSubmatch(msg); len(match) == 2 {
		return durationFromFloat(match[1], time.Millisecond)
	}
	if match := retryAfterHTTPDatePattern.FindStringSubmatch(msg); len(match) == 2 {
		return parseHTTPDateRetryAfter(match[1])
	}
	if match := retryAfterHeaderPattern.FindStringSubmatch(msg); len(match) == 2 {
		if d := parseDurationOrSeconds(match[1], ""); d > 0 {
			return d
		}
		return 0
	}
	if match := retryAfterPhrasePattern.FindStringSubmatch(msg); len(match) >= 2 {
		unit := ""
		if len(match) >= 3 {
			unit = match[2]
		}
		if d := parseDurationOrSeconds(match[1], unit); d > 0 {
			return d
		}
	}
	return 0
}

func parseRetryAfterHeaders(retryAfter, retryAfterMS string) time.Duration {
	if rawMS := strings.TrimSpace(retryAfterMS); rawMS != "" {
		if d := durationFromFloat(rawMS, time.Millisecond); d > 0 {
			return d
		}
	}
	raw := strings.TrimSpace(retryAfter)
	if raw == "" {
		return 0
	}
	if d := parseDurationOrSeconds(raw, ""); d > 0 {
		return d
	}
	return parseHTTPDateRetryAfter(raw)
}

func parseHTTPDateRetryAfter(raw string) time.Duration {
	deadline, err := http.ParseTime(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	if wait := time.Until(deadline); wait > 0 {
		return wait
	}
	return 0
}

func parseDurationOrSeconds(token, unit string) time.Duration {
	token = strings.TrimSpace(token)
	token = strings.TrimRight(token, ".,:;)]}'\"`")
	if token == "" {
		return 0
	}
	if unit == "" {
		if d, err := time.ParseDuration(token); err == nil {
			if d > 0 {
				return d
			}
			return 0
		}
	}
	scale := time.Second
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "ms", "millisecond", "milliseconds":
		scale = time.Millisecond
	}
	return durationFromFloat(token, scale)
}

func durationFromFloat(raw string, unit time.Duration) time.Duration {
	val, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return 0
	}
	nanos := val * float64(unit)
	if nanos <= 0 || nanos >= float64(math.MaxInt64) {
		return 0
	}
	return time.Duration(nanos)
}

// normalizeRetryReason resolves HTTP status codes carried in structured metadata or SDK-formatted
// error text so retry classification does not depend on a particular provider prefix.
func normalizeRetryReason(err error, reason string) string {
	if reason == "request_error" {
		if status, ok := classifyHTTPStatus(err); ok {
			return fmt.Sprintf("status_%d", status)
		}
	}
	return reason
}

// isRetryableTransient429 reports whether err is a transient HTTP 429 rate-limit failure whose
// Retry-After hint (when present) does not exceed maxRateLimitRetryDelay (60s).
func isRetryableTransient429(err error, reason string) bool {
	if err == nil || isHardQuotaError(err) {
		return false
	}
	if normalizeRetryReason(err, reason) != "status_429" {
		return false
	}
	return parseRetryAfter(err) <= maxRateLimitRetryDelay
}

func decideSameProfileRetry(err error, reason string, attempt int, hasHealthyFallbacks bool) (retry bool, minDelay time.Duration, capDelay time.Duration) {
	if err == nil {
		return false, 0, 0
	}
	reason = normalizeRetryReason(err, reason)
	if isHardQuotaError(err) {
		return false, 0, 0
	}
	switch reason {
	case "status_401", "status_403", "status_404", "status_413", "status_415", "status_422":
		return false, 0, 0
	case "status_400":
		return isTransient400Error(err), 0, 0
	case "status_429":
		retryAfter := parseRetryAfter(err)
		if retryAfter > maxRateLimitRetryDelay {
			return false, 0, 0
		}
		if hasHealthyFallbacks {
			// Preserve fast failover while allowing one quick primary retry when Retry-After <= 2s.
			if attempt > 0 || retryAfter <= 0 || retryAfter > shortRateLimitRetryThreshold {
				return false, 0, 0
			}
		}
		return true, retryAfter, maxRateLimitRetryDelay
	default:
		return true, 0, 0
	}
}

type longRetryAfterError struct {
	cause      error
	retryAfter time.Duration
}

func (e *longRetryAfterError) Error() string {
	rounded := e.retryAfter.Round(time.Second)
	if rounded <= maxRateLimitRetryDelay {
		rounded = e.retryAfter.Round(time.Millisecond)
	}
	return fmt.Sprintf("%s (rate limit reset window %s exceeds %s retry cap)", e.cause.Error(), rounded, maxRateLimitRetryDelay)
}

func (e *longRetryAfterError) Unwrap() error {
	return e.cause
}

func maybeAnnotateLongRetryAfter(err error, reason string) error {
	if err == nil || isHardQuotaError(err) {
		return err
	}
	if normalizeRetryReason(err, reason) != "status_429" {
		return err
	}
	retryAfter := parseRetryAfter(err)
	if retryAfter <= maxRateLimitRetryDelay {
		return err
	}
	var existing *longRetryAfterError
	if errors.As(err, &existing) {
		return err
	}
	return &longRetryAfterError{cause: err, retryAfter: retryAfter}
}
