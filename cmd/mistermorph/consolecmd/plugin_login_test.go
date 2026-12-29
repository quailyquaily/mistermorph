package consolecmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/spf13/viper"
)

const pluginLoginSecret = "tok_console_5e4d3c2b1a"

// A channel whose sign-in goes wait -> need_code -> confirmed.
const pluginLoginModule = `
export async function run(host) {}
export async function sendText(host, req) { return {}; }
export function loginStart(host) {
  return { state: { step: 0, ticket: "ticket-console-1" }, qrText: "https://login.example/qr/console", expiresInSec: 90 };
}
export function loginPoll(host, req) {
  if (req.state.ticket !== "ticket-console-1") throw new Error("the state was lost");
  if (Number(req.state.step) === 0) return { status: "wait", state: { step: 1, ticket: req.state.ticket } };
  if (req.verifyCode !== "135790") return { status: "need_code" };
  return { status: "confirmed", account: "bot-9", secrets: { bot_token: "` + pluginLoginSecret + `" } };
}
export async function loginLogout(host) {}
`

func installPluginLoginFixture(t *testing.T, stateDir string) {
	t.Helper()
	root := t.TempDir()
	manifest := `{"name":"qr-chat","title":"QR Chat",
  "channel":{"id":"qr_chat","entry":"channel.js","login":{"mode":"qr","account_key":"account","secret_key":"bot_token"}},
  "config":[{"key":"bot_token","type":"secret"},{"key":"account","type":"string"}]}`
	for path, body := range map[string]string{filepath.Join(".morph-plugin", "plugin.json"): manifest, "channel.js": pluginLoginModule} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := plugins.NewStore(stateDir).Install(context.Background(), plugins.InstallOptions{Source: root, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
}

// runPluginLoginLifecycle signs the fixture in and out through post, which reaches the routes one
// way or another, and checks that no answer carries the secret or the login's state.
func runPluginLoginLifecycle(t *testing.T, stateDir string, post func(path string, body map[string]any) (int, string)) {
	t.Helper()
	call := func(path string, body map[string]any) (int, map[string]any) {
		t.Helper()
		code, raw := post(path, body)
		if strings.Contains(raw, pluginLoginSecret) || strings.Contains(raw, "ticket-console-1") {
			t.Fatalf("%s answered with the secret or the state: %s", path, raw)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("%s = %d: %v: %s", path, code, err, raw)
		}
		return code, out
	}
	signedIn := func() (bool, any) {
		t.Helper()
		store := plugins.NewStore(stateDir)
		records, err := store.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, rec := range records {
			if rec.Name == "qr-chat" {
				p, err := store.Load(rec)
				if err != nil {
					t.Fatal(err)
				}
				snap := store.ConfigSnapshotOf(p)
				return snap.Secrets["bot_token"].Configured, snap.Values["account"]
			}
		}
		t.Fatal("qr-chat is not installed")
		return false, nil
	}

	code, started := call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"})
	session, _ := started["session_id"].(string)
	if code != http.StatusOK || session == "" || started["mode"] != "qr" || started["qr_text"] != "https://login.example/qr/console" || started["expires_in_sec"] != float64(90) {
		t.Fatalf("start = %d %v", code, started)
	}
	if _, has := started["state"]; has {
		t.Fatalf("start answered with the state: %v", started)
	}
	for _, want := range []string{plugins.LoginStatusWait, plugins.LoginStatusNeedCode} {
		code, out := call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session})
		if code != http.StatusOK || out["status"] != want || out["done"] != false {
			t.Fatalf("poll = %d %v, want %s", code, out, want)
		}
	}
	if ok, _ := signedIn(); ok {
		t.Fatal("signed in before the code")
	}
	code, done := call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": "135790"})
	if code != http.StatusOK || done["status"] != plugins.LoginStatusConfirmed || done["done"] != true || done["connected"] != true || done["account"] != "bot-9" {
		t.Fatalf("confirmed = %d %v", code, done)
	}
	if _, has := done["secrets"]; has {
		t.Fatalf("the confirmation answered with secrets: %v", done)
	}
	if ok, account := signedIn(); !ok || account != "bot-9" {
		t.Fatalf("after the confirmation: signed in = %v, account = %v", ok, account)
	}
	// The plugin list says it is signed in, and holds no secret either.
	if code, raw := post("/settings/plugins", nil); code != http.StatusOK || strings.Contains(raw, pluginLoginSecret) ||
		!strings.Contains(raw, `"login":{"mode":"qr","account_key":"account","secret_key":"bot_token"}`) || !strings.Contains(raw, `"account":"bot-9"`) {
		t.Fatalf("list = %d %s", code, raw)
	}
	if code, out := call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session}); code != http.StatusGone {
		t.Fatalf("poll after the end = %d %v", code, out)
	}
	if code, out := call("/settings/plugins/login/logout", map[string]any{"name": "qr-chat"}); code != http.StatusOK || out["ok"] != true {
		t.Fatalf("logout = %d %v", code, out)
	}
	if ok, account := signedIn(); ok || account != nil {
		t.Fatalf("after the logout: signed in = %v, account = %v", ok, account)
	}
}

// The sign-in of a channel plugin over the Console's own API: behind the login like every other
// settings route, the whole way from the QR code to the saved secret and the sign-out.
func TestPluginChannelLoginOverConsoleAPI(t *testing.T) {
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	stateDir := t.TempDir()
	installPluginLoginFixture(t, stateDir)
	sessions := newSessionStore(stateDir)
	t.Cleanup(func() { _ = sessions.Close() })
	token, _, err := sessions.Create(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	srv := &server{
		cfg:      serveConfig{basePath: "/", stateDir: stateDir, password: "configured"},
		sessions: sessions,
	}
	handler := srv.handler()

	for _, path := range []string{"/settings/plugins/login/start", "/settings/plugins/login/poll", "/settings/plugins/login/logout"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api"+path, strings.NewReader(`{"name":"qr-chat"}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s without a login = %d, want 401 (%s)", path, rec.Code, rec.Body.String())
		}
	}
	runPluginLoginLifecycle(t, stateDir, func(path string, body map[string]any) (int, string) {
		method, payload := http.MethodPost, ""
		if body == nil {
			method = http.MethodGet
		} else {
			data, _ := json.Marshal(body)
			payload = string(data)
		}
		req := httptest.NewRequest(method, "/api"+path, strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	})
}

// The same sign-in for another agent's plugin, through the Console's proxy to that runtime.
func TestPluginChannelLoginThroughProxy(t *testing.T) {
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	stateDir := t.TempDir()
	installPluginLoginFixture(t, stateDir)
	settings := viper.New()
	configdefaults.Apply(settings)
	mux := http.NewServeMux()
	daemonruntime.RegisterRoutes(mux, daemonruntime.RoutesOptions{
		Mode:                 "console",
		AuthToken:            "token",
		AgentSettingsEnabled: true,
		RuntimePaths: runtimepaths.Paths{
			StateDir:   stateDir,
			PluginsDir: filepath.Join(stateDir, plugins.DirName),
		},
		AgentSettingsReader: settings,
	})
	// The runtime's own routes take no request without its token.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/settings/plugins/login/start", strings.NewReader(`{"name":"qr-chat"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("the runtime's route without its token = %d, want 401", rec.Code)
	}

	srv := endpointServer(newInProcessRuntimeEndpointClient(func() inProcessRuntimeView {
		return inProcessRuntimeView{handler: mux, authToken: "token"}
	}, nil))
	runPluginLoginLifecycle(t, stateDir, func(path string, body map[string]any) (int, string) {
		method, payload := http.MethodPost, ""
		if body == nil {
			method = http.MethodGet
		} else {
			data, _ := json.Marshal(body)
			payload = string(data)
		}
		req := httptest.NewRequest(method, "/api/proxy?endpoint=ep&uri="+path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.handleProxy(rec, req)
		return rec.Code, rec.Body.String()
	})
}
