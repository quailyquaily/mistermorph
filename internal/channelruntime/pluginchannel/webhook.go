package pluginchannel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// WebhookPathPrefix is the path a channel's webhook is served under, followed by its channel
	// id: /webhooks/channel/<id> and anything below it.
	WebhookPathPrefix = "/webhooks/channel/"
	// MaxWebhookBodyBytes is the largest request body a webhook takes; a larger one is answered 413.
	MaxWebhookBodyBytes = 1 << 20
)

// webhookCallTimeout bounds one onWebhook call.
var webhookCallTimeout = 30 * time.Second

// WebhookRequest is an HTTP request that came in for a channel, as onWebhook(host, req) is given it.
type WebhookRequest struct {
	Method string `json:"method"`
	// Path is what follows /webhooks/channel/<id>: "" or "/events".
	Path string `json:"path"`
	// Query is the raw query string, without the "?".
	Query string `json:"query"`
	// Headers have lower-case names; the values of a header sent more than once are joined with ", ".
	Headers map[string]string `json:"headers"`
	// Body is the body as text, BodyBase64 its exact bytes in standard base64.
	Body       string `json:"body"`
	BodyBase64 string `json:"bodyBase64"`
}

// WebhookResponse is what onWebhook returns. Every field may be left out.
type WebhookResponse struct {
	Status  int               `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    *string           `json:"body,omitempty"`
}

type webhookEntry struct{ handler http.Handler }

var (
	webhookMu       sync.RWMutex
	webhookHandlers = map[string]*webhookEntry{}
)

// RegisterWebhookHandler makes h the handler of the channel's webhook requests until the returned
// function is called. A running plugin channel registers itself when it declares the "webhook"
// capability and exports onWebhook. A second registration for one channel replaces the first;
// the first's unregister function then leaves the second in place.
func RegisterWebhookHandler(channelID string, h http.Handler) (unregister func()) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" || h == nil {
		return func() {}
	}
	entry := &webhookEntry{handler: h}
	webhookMu.Lock()
	webhookHandlers[channelID] = entry
	webhookMu.Unlock()
	return func() {
		webhookMu.Lock()
		if webhookHandlers[channelID] == entry {
			delete(webhookHandlers, channelID)
		}
		webhookMu.Unlock()
	}
}

// WebhookHandlerFor returns the handler of a channel that takes webhook requests now.
func WebhookHandlerFor(channelID string) (http.Handler, bool) {
	webhookMu.RLock()
	entry := webhookHandlers[strings.TrimSpace(channelID)]
	webhookMu.RUnlock()
	if entry == nil {
		return nil, false
	}
	return entry.handler, true
}

// splitWebhookPath finds /webhooks/channel/<id> in a request path, wherever the handler is
// mounted, and returns the id and what follows it ("" or "/...").
func splitWebhookPath(urlPath string) (channelID, subpath string, ok bool) {
	_, rest, found := strings.Cut(urlPath, WebhookPathPrefix)
	if !found {
		return "", "", false
	}
	channelID, after, hasMore := strings.Cut(rest, "/")
	if channelID == "" {
		return "", "", false
	}
	if hasMore {
		subpath = "/" + after
	}
	return channelID, subpath, true
}

// WebhookHTTPHandler serves /webhooks/channel/<id> and the paths below it for every channel that
// takes webhook requests, under any path prefix. A request for a channel that is not running,
// does not declare "webhook" or does not export onWebhook is answered 404.
func WebhookHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		channelID, _, ok := splitWebhookPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		h, ok := WebhookHandlerFor(channelID)
		if !ok {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// webhookCaller is the part of a module host a webhook needs.
type webhookCaller interface {
	CallHook(ctx context.Context, name string, arg any, out any) error
}

// newWebhookHandler returns the handler that gives a channel's webhook requests to its module's
// onWebhook(host, req) and writes what it returns.
func newWebhookHandler(host webhookCaller, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, subpath, ok := splitWebhookPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.ContentLength > MaxWebhookBodyBytes {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, MaxWebhookBodyBytes+1))
		if err != nil {
			http.Error(w, "cannot read request body", http.StatusBadRequest)
			return
		}
		if len(raw) > MaxWebhookBodyBytes {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		headers := make(map[string]string, len(r.Header)+1)
		for name, values := range r.Header {
			headers[strings.ToLower(name)] = strings.Join(values, ", ")
		}
		if r.Host != "" {
			// net/http keeps Host out of the header map; signatures are sometimes made over it.
			headers["host"] = r.Host
		}
		req := WebhookRequest{
			Method:     r.Method,
			Path:       subpath,
			Query:      r.URL.RawQuery,
			Headers:    headers,
			Body:       string(raw),
			BodyBase64: base64.StdEncoding.EncodeToString(raw),
		}

		callCtx, cancel := context.WithTimeout(r.Context(), webhookCallTimeout)
		defer cancel()
		var resp WebhookResponse
		if err := host.CallHook(callCtx, "onWebhook", req, &resp); err != nil {
			// The error can carry what the module was working with: it is logged, not sent.
			logger.Warn("plugin_channel_webhook_error", "method", r.Method, "path", subpath, "error", err.Error())
			http.Error(w, "webhook handler failed", http.StatusInternalServerError)
			return
		}
		writeWebhookResponse(w, logger, resp)
	})
}

func writeWebhookResponse(w http.ResponseWriter, logger *slog.Logger, resp WebhookResponse) {
	status := resp.Status
	if status == 0 {
		status = http.StatusOK
	}
	if status < 200 || status > 599 {
		logger.Warn("plugin_channel_webhook_error", "error", "onWebhook returned an unusable status", "status", status)
		http.Error(w, "webhook handler failed", http.StatusInternalServerError)
		return
	}
	bodyless := status == http.StatusNoContent || status == http.StatusNotModified
	body, isJSON := "", false
	switch {
	case bodyless:
	case resp.Body != nil:
		body = *resp.Body
		isJSON = json.Valid([]byte(body))
	case status < 300:
		body, isJSON = "{}", true
	}

	header := w.Header()
	hasContentType := false
	for name, value := range resp.Headers {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "":
			continue
		case "content-length", "transfer-encoding", "connection":
			// The server writes these from the body it sends.
			continue
		case "content-type":
			hasContentType = true
		}
		header.Set(name, value)
	}
	if !hasContentType && body != "" {
		if isJSON {
			header.Set("Content-Type", "application/json")
		} else {
			header.Set("Content-Type", "text/plain; charset=utf-8")
		}
	}
	w.WriteHeader(status)
	if body != "" {
		_, _ = io.WriteString(w, body)
	}
}
