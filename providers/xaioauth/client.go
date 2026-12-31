package xaioauth

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/xaiauth"
	"github.com/quailyquaily/mistermorph/llm"
	uniaiProvider "github.com/quailyquaily/mistermorph/providers/uniai"
	uniaiapi "github.com/quailyquaily/uniai"
	uniaichat "github.com/quailyquaily/uniai/chat"
)

var (
	ErrUnauthorized = errors.New("xAI OAuth authorization was rejected; run `mistermorph auth xai login` to sign in again")
	ErrEntitlement  = errors.New("xAI OAuth inference is unavailable for this account; subscription entitlement, region, or team policy may not allow it")
)

type Config struct {
	Model   string
	Headers map[string]string

	RequestTimeout     time.Duration
	Temperature        *float64
	ReasoningEffort    string
	ToolsEmulationMode string
	StateDir           string
	OAuth              xaiauth.OAuthConfig
}

type Client struct {
	cfg Config
}

func New(cfg Config) *Client {
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" {
		cfg.Model = xaiauth.DefaultModel
	}
	cfg.Headers = sanitizeHeaders(cfg.Headers)
	cfg.ReasoningEffort = strings.TrimSpace(cfg.ReasoningEffort)
	cfg.ToolsEmulationMode = strings.TrimSpace(cfg.ToolsEmulationMode)
	cfg.StateDir = strings.TrimSpace(cfg.StateDir)
	if cfg.Temperature != nil {
		temperature := *cfg.Temperature
		cfg.Temperature = &temperature
	}
	return &Client{cfg: cfg}
}

func (c *Client) Chat(ctx context.Context, req llm.Request) (llm.Result, error) {
	if c == nil {
		return llm.Result{}, fmt.Errorf("xAI OAuth provider is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout := max(c.cfg.RequestTimeout, req.MinRequestTimeout); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	// This deadline covers the token and the request. The inner client has no timeout of its own, so
	// the minimum would become its limit and cut a longer one short.
	req.MinRequestTimeout = 0
	if strings.TrimSpace(req.Model) == "" {
		req.Model = c.cfg.Model
	}
	if strings.TrimSpace(req.InferenceProvider) == "" {
		req.InferenceProvider = xaiauth.ProviderName
	}
	token, err := xaiauth.ResolveToken(ctx, c.cfg.StateDir, c.cfg.OAuth)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Result{}, ctxErr
		}
		return llm.Result{}, err
	}
	result, err := c.chatWithToken(ctx, req, token.AccessToken)
	if !errors.Is(err, ErrUnauthorized) {
		return result, err
	}

	refreshed, refreshErr := xaiauth.RefreshRejectedToken(
		ctx,
		c.cfg.StateDir,
		c.cfg.OAuth,
		token.AccessToken,
	)
	if refreshErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Result{}, ctxErr
		}
		return llm.Result{}, fmt.Errorf("%w; refresh failed: %v", ErrUnauthorized, refreshErr)
	}
	// A second 401 comes back as ErrUnauthorized and is not refreshed again.
	return c.chatWithToken(ctx, req, refreshed.AccessToken)
}

// chatWithToken runs one inference request, and is the one place an error of the inner client
// leaves this package from. Nothing the service wrote about a failure gets past it: the error is
// sanitised first (sanitizeInferenceResultError), the debug output of the request goes through a
// debugGate that is closed with that sanitised error, and stream events carry model output only
// (llm.StreamEvent has no error field; a stream that fails ends in the returned error).
func (c *Client) chatWithToken(ctx context.Context, req llm.Request, accessToken string) (llm.Result, error) {
	req.OnStream = withoutStreamCost(req.OnStream)
	gate := newDebugGate(req.DebugFn)
	req.DebugFn = gate.debugFn()

	base, err := uniaiProvider.New(uniaiProvider.Config{
		Provider:           "openai_resp",
		InferenceProvider:  xaiauth.ProviderName,
		Endpoint:           xaiauth.DefaultAPIBase,
		APIKey:             strings.TrimSpace(accessToken),
		Model:              c.cfg.Model,
		Headers:            c.cfg.Headers,
		Pricing:            &uniaiapi.PricingCatalog{},
		Temperature:        c.cfg.Temperature,
		CacheTTL:           "off",
		ToolsEmulationMode: c.cfg.ToolsEmulationMode,
		ReasoningEffort:    c.cfg.ReasoningEffort,
	})
	if err != nil {
		// Made from the configuration alone: no request was sent, so no debug output is held.
		return llm.Result{}, err
	}
	result, err := base.Chat(ctx, req)
	// Sanitise before the gate is closed: the gate only ever sees the error this package returns.
	result, err = sanitizeInferenceResultError(ctx, result, err, req.Model)
	gate.finish(err)
	return result, err
}

// inferenceError is an error this package wrote about a request that failed. Its text is made
// here, from a status, a parsed wait or the local model name, and never from what the service or
// the inner client wrote; it has no cause to unwrap.
type inferenceError struct {
	text string
}

func (e *inferenceError) Error() string { return e.text }

// errUpstreamFailure stands for a failure of the inner client that came with no HTTP status: an
// error event of a stream, a response that ended as failed or incomplete, an answer that could
// not be read, a connection that broke.
var errUpstreamFailure error = &inferenceError{text: "xAI OAuth inference failed: the request did not complete, or the service reported an error while answering"}

// isLocalStop tells whether err is this side stopping the request: a cancelled context or a
// deadline. errors.Is finds these through the inner client's wrapping, and through the error it
// puts in place of one whose text held the access token (it keeps both as what the error "is").
func isLocalStop(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// upstreamStatus returns the HTTP status of a failed request, 0 when none is known, and the uniai
// HTTP error in err's chain, when there is one. That error is read by its fields alone. The inner
// client drops it when its text held the access token, and keeps the status it saw as metadata;
// that status counts the same.
func upstreamStatus(err error) (status int, httpErr *uniaichat.HTTPError) {
	if errors.As(err, &httpErr) && httpErr != nil {
		status = httpErr.StatusCode
	} else {
		httpErr = nil
	}
	if status <= 0 {
		status = 0
		if meta, found := llm.ExtractHTTPErrorMeta(err); found && meta.StatusCode > 0 {
			status = meta.StatusCode
		}
	}
	return status, httpErr
}

// sanitizeInferenceResultError turns what the inner client returned into what this package may
// return. It goes by where an error comes from, not by what it says: every error of the inner
// client may quote the service (a response body, an error event, the reason a response was left
// incomplete, a payload that could not be decoded), so every one is replaced by an error written
// here, which keeps the status, the wait of a rate limit and the model name, and none of the text.
// A new kind of error from the inner client is replaced like the rest.
//
// The one exception is a request this side stopped: a cancelled context or a deadline is passed on
// as the same error, so that errors.Is and the callers' own handling of it keep working. When the
// context of the call has ended and the error does not say so, the context's own error is
// returned.
func sanitizeInferenceResultError(ctx context.Context, result llm.Result, err error, model string) (llm.Result, error) {
	result.Usage.Cost = nil
	if err == nil {
		return result, nil
	}
	if isLocalStop(err) {
		return llm.Result{}, err
	}
	if ctx != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Result{}, ctxErr
		}
	}
	status, httpErr := upstreamStatus(err)
	switch status {
	case 0:
		return llm.Result{}, errUpstreamFailure
	case http.StatusUnauthorized:
		return llm.Result{}, ErrUnauthorized
	case http.StatusForbidden:
		return llm.Result{}, ErrEntitlement
	case http.StatusTooManyRequests:
		if retryAfter := formatRetryAfter(retryAfterValues(err, httpErr)); retryAfter != "" {
			return llm.Result{}, &inferenceError{text: fmt.Sprintf("xAI OAuth inference was rate limited (HTTP 429); retry after %s", retryAfter)}
		}
		return llm.Result{}, &inferenceError{text: "xAI OAuth inference was rate limited (HTTP 429)"}
	case http.StatusNotFound:
		return llm.Result{}, &inferenceError{text: fmt.Sprintf("xAI OAuth model %q is unavailable for this account; select an available model", strings.TrimSpace(model))}
	default:
		return llm.Result{}, &inferenceError{text: fmt.Sprintf("xAI OAuth inference failed with HTTP %d", status)}
	}
}

// debugErrorText is what debug output may say about the error of a call: the text of an error
// this package wrote, or the plain name of a local stop. For any other error it is empty, so that
// an error that was not sanitised cannot reach debug output through it.
func debugErrorText(err error) string {
	var written *inferenceError
	switch {
	case err == nil:
		return ""
	case err == ErrUnauthorized || err == ErrEntitlement:
		return err.Error()
	case errors.As(err, &written) && written != nil:
		return written.Error()
	case errors.Is(err, context.Canceled):
		return context.Canceled.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded.Error()
	}
	return ""
}

// retryAfterValues returns the Retry-After and Retry-After-Ms values of a rate-limited request.
// The inner client records both headers as the response arrived; the HTTP error itself carries
// one value, which stands in when nothing was recorded.
func retryAfterValues(err error, httpErr *uniaichat.HTTPError) (retryAfter, retryAfterMS string) {
	if meta, ok := llm.ExtractHTTPErrorMeta(err); ok && (strings.TrimSpace(meta.RetryAfter) != "" || strings.TrimSpace(meta.RetryAfterMS) != "") {
		return meta.RetryAfter, meta.RetryAfterMS
	}
	if httpErr == nil {
		return "", ""
	}
	return httpErr.RetryAfter, ""
}

// formatRetryAfter renders how long to wait, with Retry-After-Ms first. retryAfter may be seconds,
// an HTTP date, or a duration with a unit such as "250ms" (how uniai writes a Retry-After-Ms
// header); a value that is none of these gives "". Only the parsed wait is returned, never the
// raw text.
func formatRetryAfter(retryAfter, retryAfterMS string) string {
	if raw := strings.TrimSpace(retryAfterMS); raw != "" {
		if wait := scaledWait(raw, time.Millisecond); wait > 0 {
			return wait.String()
		}
	}
	raw := strings.TrimSpace(retryAfter)
	if raw == "" {
		return ""
	}
	if _, err := strconv.ParseFloat(raw, 64); err == nil {
		if wait := scaledWait(raw, time.Second); wait > 0 {
			return wait.String()
		}
		return ""
	}
	if wait, err := time.ParseDuration(raw); err == nil {
		if wait > 0 {
			return wait.String()
		}
		return ""
	}
	if deadline, err := http.ParseTime(raw); err == nil {
		if wait := time.Until(deadline); wait > 0 {
			return wait.Round(time.Second).String()
		}
	}
	return ""
}

// scaledWait reads raw as a count of unit, and returns 0 for anything but a positive wait that a
// Duration can hold.
func scaledWait(raw string, unit time.Duration) time.Duration {
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || value <= 0 {
		return 0
	}
	nanos := value * float64(unit)
	if nanos >= float64(math.MaxInt64) {
		return 0
	}
	return time.Duration(nanos)
}

func withoutStreamCost(handler llm.StreamHandler) llm.StreamHandler {
	if handler == nil {
		return nil
	}
	return func(event llm.StreamEvent) error {
		if event.Usage != nil {
			usage := *event.Usage
			usage.Cost = nil
			event.Usage = &usage
		}
		return handler(event)
	}
}

func sanitizeHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for key, value := range headers {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "authorization", "proxy-authorization", "x-api-key", "api-key":
			continue
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
