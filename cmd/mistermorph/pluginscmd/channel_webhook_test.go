package pluginscmd

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
)

// --webhook-listen serves a running channel's webhook, answers 404 for any other path, and an
// address that cannot be listened on is an error.
func TestServeChannelWebhooks(t *testing.T) {
	unregister := pluginchannel.RegisterWebhookHandler("cli_hook_chat", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hooked "+r.URL.Path)
	}))
	defer unregister()

	// A free port: taken, released, and given to the server.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	_ = probe.Close()
	stop, err := serveChannelWebhooks(addr)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) (int, string) {
		t.Helper()
		res, err := http.Post("http://"+addr+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if code, body := get("/webhooks/channel/cli_hook_chat/events"); code != http.StatusOK || body != "hooked /webhooks/channel/cli_hook_chat/events" {
		t.Errorf("the channel's webhook = %d %q", code, body)
	}
	for _, path := range []string{"/webhooks/channel/other", "/", "/runtime/health"} {
		if code, _ := get(path); code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, code)
		}
	}
	if _, err := serveChannelWebhooks(addr); err == nil || !strings.Contains(err.Error(), "--webhook-listen") {
		t.Errorf("a taken address: err = %v", err)
	}
	stop()
	if _, err := http.Post("http://"+addr+"/webhooks/channel/cli_hook_chat", "application/json", strings.NewReader("{}")); err == nil {
		t.Error("the server still answers after it was stopped")
	}
}
