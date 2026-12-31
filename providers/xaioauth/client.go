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

// chatWithToken runs one inference request. Nothing the service wrote about a failure leaves it:
// the error it returns is already sanitised (sanitizeInferenceResultError), the debug output of
// the request goes through a debugGate, and stream events carry model output only (llm.StreamEvent
// has no error field; a stream that fails ends in the returned error).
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
		return llm.Result{}, err
	}
	result, err := base.Chat(ctx, req)
	result, err = sanitizeInferenceResultError(result, err, req.Model)
	gate.finish(err)
	return result, err
}

// errUpstreamFailure stands for an error the service reported without an HTTP status: an error
// event of a stream, or a response that ended as failed.
var errUpstreamFailure = errors.New("xAI OAuth inference failed: the service reported an error while answering")

// unstructuredUpstreamErrors are the starts of uniai's Responses errors that quote text the service
// wrote and are not a chat.HTTPError: a response whose status is "failed", and the error event of
// a stream once the inner client has replaced it (it does when the text held the access token,
// which leaves the rest of the message in place).
var unstructuredUpstreamErrors = []string{
	"openai responses failed",
	"openai responses stream error",
}

// upstreamFailure tells whether err is something the service answered, as opposed to a failure on
// this side (a cancelled or expired context, a transport error, a request that was never sent),
// and returns its HTTP status, 0 when it has none. It reads the uniai HTTP error in err's chain by
// its fields alone: its cause and its body stay out of what this package returns. The inner client
// drops that error when its text held the access token, and keeps the status it saw as metadata;
// that status counts the same.
func upstreamFailure(err error) (status int, httpErr *uniaichat.HTTPError, ok bool) {
	if err == nil {
		return 0, nil, false
	}
	if errors.As(err, &httpErr) && httpErr != nil {
		status, ok = httpErr.StatusCode, true
	} else {
		httpErr = nil
	}
	if status <= 0 {
		status = 0
		if meta, found := llm.ExtractHTTPErrorMeta(err); found && meta.StatusCode > 0 {
			status, ok = meta.StatusCode, true
		}
	}
	if !ok {
		text := err.Error()
		for _, prefix := range unstructuredUpstreamErrors {
			if strings.Contains(text, prefix) {
				ok = true
				break
			}
		}
	}
	return status, httpErr, ok
}

// sanitizeInferenceResultError turns what the inner client returned into what this package may
// return. An error the service answered with is replaced by one written here, which keeps the
// status, the wait of a rate limit and the model name, and none of the service's text. Any other
// error is passed on as it is, so that errors.Is still finds a cancelled or expired context.
func sanitizeInferenceResultError(result llm.Result, err error, model string) (llm.Result, error) {
	result.Usage.Cost = nil
	if err == nil {
		return result, nil
	}
	status, httpErr, ok := upstreamFailure(err)
	if !ok {
		return llm.Result{}, err
	}
	switch status {
	case 0:
		return llm.Result{}, errUpstreamFailure
	case http.StatusUnauthorized:
		return llm.Result{}, ErrUnauthorized
	case http.StatusForbidden:
		return llm.Result{}, ErrEntitlement
	case http.StatusTooManyRequests:
		if retryAfter := formatRetryAfter(retryAfterValues(err, httpErr)); retryAfter != "" {
			return llm.Result{}, fmt.Errorf("xAI OAuth inference was rate limited (HTTP 429); retry after %s", retryAfter)
		}
		return llm.Result{}, fmt.Errorf("xAI OAuth inference was rate limited (HTTP 429)")
	case http.StatusNotFound:
		return llm.Result{}, fmt.Errorf("xAI OAuth model %q is unavailable for this account; select an available model", strings.TrimSpace(model))
	default:
		return llm.Result{}, fmt.Errorf("xAI OAuth inference failed with HTTP %d", status)
	}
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
