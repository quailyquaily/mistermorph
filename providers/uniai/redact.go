package uniai

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
	"github.com/quailyquaily/uniai/evaluate"
)

const redactedPlaceholder = "[redacted]"

var preservedErrorSentinels = []error{
	context.Canceled,
	context.DeadlineExceeded,
	uniaiapi.ErrTokenCountUnsupported,
	evaluate.ErrUnsupported,
	evaluate.ErrInvalidRequest,
	evaluate.ErrInvalidResponse,
}

func uniaiRawDebugEnabled(debug bool, credentials []string) bool {
	return debug && len(credentials) == 0
}

func collectCredentials(cfg Config) []string {
	candidates := []string{
		cfg.APIKey,
		cfg.AzureAPIKey,
		cfg.CloudflareAPIToken,
		cfg.AwsSecret,
		cfg.AwsSessionToken,
	}
	seen := make(map[string]struct{}, len(candidates))
	var out []string
	for _, raw := range candidates {
		secret := strings.TrimSpace(raw)
		if secret == "" {
			continue
		}
		if _, ok := seen[secret]; ok {
			continue
		}
		seen[secret] = struct{}{}
		out = append(out, secret)
	}
	// Replace longer secrets first so overlapping tokens never leave partial fragments.
	sort.Slice(out, func(i, j int) bool {
		return len(out[i]) > len(out[j])
	})
	return out
}

func redactText(s string, credentials []string) (string, bool) {
	if s == "" || len(credentials) == 0 {
		return s, false
	}
	changed := false
	out := s
	for _, cred := range credentials {
		if cred != "" && strings.Contains(out, cred) {
			out = strings.ReplaceAll(out, cred, redactedPlaceholder)
			changed = true
		}
	}
	return out, changed
}

func (c *Client) redactDebugFn(debug func(string, string)) func(string, string) {
	if debug == nil || c == nil || len(c.credentials) == 0 {
		return debug
	}
	creds := c.credentials
	return func(label, payload string) {
		redacted, _ := redactText(payload, creds)
		debug(label, redacted)
	}
}

func matchedSentinels(err error) []error {
	var matched []error
	for _, sentinel := range preservedErrorSentinels {
		if errors.Is(err, sentinel) {
			matched = append(matched, sentinel)
		}
	}
	return matched
}

func (c *Client) redactError(err error) error {
	if err == nil || c == nil || len(c.credentials) == 0 {
		return err
	}
	msg, changed := redactText(err.Error(), c.credentials)
	if !changed {
		return err
	}
	// Break the original error chain so upstream SDK request/response structs are not retained.
	return &redactedError{
		msg:       msg,
		sentinels: matchedSentinels(err),
	}
}

// normalizeAndRedactHTTPError preserves structured HTTP status, Retry-After headers, and non-OpenAI
// error bodies from upstream SDK errors while breaking the raw struct chain whenever credentials
// appear in either err.Error() or the response body.
func (c *Client) normalizeAndRedactHTTPError(rawErr error) error {
	return c.normalizeAndRedactHTTPErrorWithState(rawErr, nil)
}

func (c *Client) normalizeAndRedactHTTPErrorWithState(rawErr error, state *chatAttemptState) error {
	if rawErr == nil {
		return nil
	}
	meta, extraBody, hasMeta := inspectProviderHTTPError(rawErr)
	if wireMeta, _, hasWire := state.getHTTPFailure(); hasWire {
		if wireMeta.StatusCode != 0 {
			meta.StatusCode = wireMeta.StatusCode
		}
		if wireMeta.RetryAfter != "" {
			meta.RetryAfter = wireMeta.RetryAfter
		}
		if wireMeta.RetryAfterMS != "" {
			meta.RetryAfterMS = wireMeta.RetryAfterMS
		}
		if wireMeta.BodyKnown {
			meta.BodyKnown = true
			meta.BodyEmpty = wireMeta.BodyEmpty
			meta.Body = wireMeta.Body
		}
		hasMeta = true
	}
	var creds []string
	hasSub := false
	if c != nil {
		creds = c.credentials
		hasSub = c.hasSubscription
	}
	if hasSub {
		meta.Body = ""
		if !meta.BodyEmpty {
			meta.BodyKnown = false
		}
		extraBody = ""
	}
	redactedMsg, msgChanged := redactText(rawErr.Error(), creds)
	redactedBody, bodyChanged := redactText(extraBody, creds)
	var metaBodyChanged bool
	meta.RetryAfter, _ = redactText(meta.RetryAfter, creds)
	meta.RetryAfterMS, _ = redactText(meta.RetryAfterMS, creds)
	meta.Body, metaBodyChanged = redactText(meta.Body, creds)

	fullMsg := strings.TrimSpace(redactedMsg)
	overrideMsg := ""
	if redactedBody != "" && !strings.Contains(fullMsg, redactedBody) {
		fullMsg = strings.TrimSpace(fullMsg + " " + redactedBody)
		overrideMsg = fullMsg
	}

	var baseErr error = rawErr
	if msgChanged || bodyChanged || metaBodyChanged {
		baseErr = &redactedError{
			msg:       fullMsg,
			sentinels: matchedSentinels(rawErr),
		}
		overrideMsg = ""
	}
	if !hasMeta && overrideMsg == "" {
		return baseErr
	}
	return llm.WrapHTTPError(baseErr, overrideMsg, meta)
}

type redactedError struct {
	msg       string
	sentinels []error
}

func (e *redactedError) Error() string {
	return e.msg
}

func (e *redactedError) Is(target error) bool {
	for _, s := range e.sentinels {
		if errors.Is(s, target) {
			return true
		}
	}
	return false
}
