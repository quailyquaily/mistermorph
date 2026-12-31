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
	if !isUnauthorized(err) {
		return sanitizeInferenceResultError(result, err, req.Model)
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
	result, err = c.chatWithToken(ctx, req, refreshed.AccessToken)
	if isUnauthorized(err) {
		return llm.Result{}, ErrUnauthorized
	}
	return sanitizeInferenceResultError(result, err, req.Model)
}

func (c *Client) chatWithToken(ctx context.Context, req llm.Request, accessToken string) (llm.Result, error) {
	req.OnStream = withoutStreamCost(req.OnStream)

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
	return base.Chat(ctx, req)
}

// inferenceHTTPStatus returns the HTTP status the inference request was answered with. It comes
// from the uniai HTTP error in err's chain, read by its fields alone: its cause and its body stay
// out of what this package returns. The inner client drops that error when its text held the
// access token, and keeps the status it saw as metadata; that status counts the same. An error
// without a status (a transport failure, an error event of a stream) is not an HTTP answer.
func inferenceHTTPStatus(err error) (status int, httpErr *uniaichat.HTTPError, ok bool) {
	if errors.As(err, &httpErr) && httpErr != nil && httpErr.StatusCode > 0 {
		return httpErr.StatusCode, httpErr, true
	}
	if meta, found := llm.ExtractHTTPErrorMeta(err); found && meta.StatusCode > 0 {
		return meta.StatusCode, nil, true
	}
	return 0, nil, false
}

func isUnauthorized(err error) bool {
	status, _, ok := inferenceHTTPStatus(err)
	return ok && status == http.StatusUnauthorized
}

func sanitizeInferenceResultError(result llm.Result, err error, model string) (llm.Result, error) {
	result.Usage.Cost = nil
	if err == nil {
		return result, nil
	}
	status, httpErr, ok := inferenceHTTPStatus(err)
	if !ok {
		return llm.Result{}, err
	}
	switch status {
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
