package mcphost

import (
	"context"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
)

const (
	placeholderConsoleTopicID = "{{console_topic_id}}"
	placeholderTopicID        = "{{topic_id}}"
	placeholderRuntime        = "{{runtime}}"
	placeholderRunID          = "{{run_id}}"
)

var runtimeHeaderPlaceholders = []string{
	placeholderConsoleTopicID,
	placeholderTopicID,
	placeholderRuntime,
	placeholderRunID,
}

// headerInjector is an http.RoundTripper that injects configured HTTP headers and expands
// opt-in per-request runtime context placeholders ({{console_topic_id}}, {{topic_id}},
// {{runtime}}, {{run_id}}) from the request's context.
//
// For task-scoped (on_demand) connections, fallbackScope and fallbackRunID supply the task's
// context to SDK transport requests sent on a detached background context (such as notifications),
// while per-call contexts on shared startup connections always take precedence and have an empty
// fallback so concurrent tasks never share context across calls.
type headerInjector struct {
	base          http.RoundTripper
	headers       map[string]string
	fallbackScope topiccontext.Scope
	fallbackRunID string
}

func newHeaderInjector(base http.RoundTripper, headers map[string]string, connectCtx context.Context) *headerInjector {
	cloned := make(map[string]string, len(headers))
	for k, v := range headers {
		cloned[k] = v
	}
	scope, _ := topiccontext.ScopeFromContext(connectCtx)
	runID := strings.TrimSpace(llmstats.RunIDFromContext(connectCtx))
	return &headerInjector{
		base:          base,
		headers:       cloned,
		fallbackScope: scope,
		fallbackRunID: runID,
	}
}

func (h *headerInjector) RoundTrip(req *http.Request) (*http.Response, error) {
	scope, runID := h.requestContext(req.Context())
	cloned := new(http.Request)
	*cloned = *req
	cloned.Header = req.Header.Clone()
	for k, tmpl := range h.headers {
		val, ok := expandHeaderTemplate(tmpl, scope, runID)
		if !ok {
			cloned.Header.Del(k)
			continue
		}
		cloned.Header.Set(k, val)
	}
	return h.base.RoundTrip(cloned)
}

func (h *headerInjector) requestContext(ctx context.Context) (topiccontext.Scope, string) {
	scope, ok := topiccontext.ScopeFromContext(ctx)
	if !ok {
		scope = h.fallbackScope
	}
	runID := strings.TrimSpace(llmstats.RunIDFromContext(ctx))
	if runID == "" {
		runID = h.fallbackRunID
	}
	return scope, runID
}

// expandHeaderTemplate substitutes known runtime context placeholders in tmpl.
// When tmpl contains no known runtime placeholders, it returns tmpl unchanged (including "").
// When tmpl contains one or more known runtime placeholders and every referenced placeholder
// resolves to empty (or an invalid HTTP header value), ok is false so the header is omitted.
func expandHeaderTemplate(tmpl string, scope topiccontext.Scope, runID string) (string, bool) {
	hasPlaceholder := false
	for _, token := range runtimeHeaderPlaceholders {
		if strings.Contains(tmpl, token) {
			hasPlaceholder = true
			break
		}
	}
	if !hasPlaceholder {
		return tmpl, true
	}

	runtimeName := sanitizeHeaderComponent(scope.Runtime)
	topicID := sanitizeHeaderComponent(scope.TopicID)
	consoleTopicID := ""
	if runtimeName == "console" {
		consoleTopicID = topicID
	}
	cleanRunID := sanitizeHeaderComponent(runID)

	values := map[string]string{
		placeholderConsoleTopicID: consoleTopicID,
		placeholderTopicID:        topicID,
		placeholderRuntime:        runtimeName,
		placeholderRunID:          cleanRunID,
	}

	anyResolved := false
	out := tmpl
	for _, token := range runtimeHeaderPlaceholders {
		if !strings.Contains(out, token) {
			continue
		}
		v := values[token]
		if v != "" {
			anyResolved = true
		}
		out = strings.ReplaceAll(out, token, v)
	}
	if !anyResolved || strings.TrimSpace(out) == "" {
		return "", false
	}
	return out, true
}

// sanitizeHeaderComponent trims surrounding whitespace and rejects strings containing control
// characters (including CR, LF, NUL, and DEL) so dynamic context IDs cannot inject HTTP headers.
func sanitizeHeaderComponent(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return ""
		}
	}
	return s
}
