package consolecmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
)

// A channel plugin's webhook is reached without a Console session, under the Console's base
// path; the Console's own API still asks for one, and a channel that is not running is not found.
func TestConsoleServesPluginWebhooksWithoutSession(t *testing.T) {
	unregister := pluginchannel.RegisterWebhookHandler("console_hook_chat", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, "hooked "+r.Method+" "+r.URL.Path+" "+string(body))
	}))
	defer unregister()

	for _, basePath := range []string{"/", "/console"} {
		stateDir := t.TempDir()
		sessions := newSessionStore(stateDir)
		srv := &server{
			cfg:      serveConfig{basePath: basePath, sessionTTL: time.Hour, stateDir: stateDir, password: "hunter2"},
			sessions: sessions,
			limiter:  newLoginLimiter(),
		}
		h := srv.handler()
		prefix := strings.TrimSuffix(basePath, "/")
		do := func(method, path, body string) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(method, prefix+path, strings.NewReader(body)))
			return rec
		}

		if rec := do(http.MethodGet, "/api/auth/me", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: /api/auth/me without a session = %d, want 401", basePath, rec.Code)
		}
		for _, tc := range []struct{ method, path string }{
			{http.MethodPost, "/webhooks/channel/console_hook_chat"},
			{http.MethodPost, "/webhooks/channel/console_hook_chat/events"},
			{http.MethodGet, "/webhooks/channel/console_hook_chat/verify"},
		} {
			rec := do(tc.method, tc.path, "ping")
			if want := "hooked " + tc.method + " " + prefix + tc.path + " ping"; rec.Code != http.StatusOK || rec.Body.String() != want {
				t.Errorf("%s: %s %s = %d %q, want 200 %q", basePath, tc.method, tc.path, rec.Code, rec.Body.String(), want)
			}
		}
		for _, path := range []string{"/webhooks/channel/not_running", "/webhooks/channel/not_running/events", "/webhooks/channel/"} {
			if rec := do(http.MethodPost, path, "ping"); rec.Code != http.StatusNotFound {
				t.Errorf("%s: %s = %d, want 404", basePath, path, rec.Code)
			}
		}
		_ = sessions.Close()
	}

	unregister()
	srv := &server{cfg: serveConfig{basePath: "/", sessionTTL: time.Hour}, limiter: newLoginLimiter()}
	rec := httptest.NewRecorder()
	srv.handlePluginWebhook(rec, httptest.NewRequest(http.MethodPost, "/webhooks/channel/console_hook_chat", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a channel that stopped = %d, want 404", rec.Code)
	}
}
