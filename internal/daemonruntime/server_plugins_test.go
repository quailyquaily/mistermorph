package daemonruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/pluginservice"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/spf13/viper"
)

func TestRuntimePluginRoutesDecoupledFromAgentSettingsEnabled(t *testing.T) {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 256, 256))); err != nil {
		t.Fatal(err)
	}
	srcDir := filepath.Join(t.TempDir(), "logo-demo")
	if err := os.MkdirAll(filepath.Join(srcDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".morph-plugin", "plugin.json"), []byte(`{"name":"logo-demo","logo":"logo.png"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "logo.png"), pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: srcDir, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	preview, err := store.Preview(context.Background(), plugins.InstallOptions{Source: srcDir, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("state dir configured without AgentSettingsEnabled", func(t *testing.T) {
		handler := NewHandler(RoutesOptions{
			Mode:      "console",
			AuthToken: "token",
			RuntimePaths: runtimepaths.Paths{
				StateDir:   stateDir,
				PluginsDir: filepath.Join(stateDir, plugins.DirName),
			},
		})

		// Auth is enforced on plugin routes.
		unauthRec := httptest.NewRecorder()
		handler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/plugins/logo?name=logo-demo", nil))
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated /plugins/logo = %d, want 401", unauthRec.Code)
		}

		// Plugin logo (installed and preview) and plugin list work with active=true.
		for _, path := range []string{"/plugins/logo?name=logo-demo", "/plugins/logo?preview_id=" + preview.ID} {
			logoReq := httptest.NewRequest(http.MethodGet, path, nil)
			logoReq.Header.Set("Authorization", "Bearer token")
			logoRec := httptest.NewRecorder()
			handler.ServeHTTP(logoRec, logoReq)
			if logoRec.Code != http.StatusOK || logoRec.Header().Get("Content-Type") != "image/png" {
				t.Fatalf("GET %s = %d %q (%s), want 200 image/png", path, logoRec.Code, logoRec.Header().Get("Content-Type"), logoRec.Body.String())
			}
		}

		listReq := httptest.NewRequest(http.MethodGet, "/settings/plugins", nil)
		listReq.Header.Set("Authorization", "Bearer token")
		listRec := httptest.NewRecorder()
		handler.ServeHTTP(listRec, listReq)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET /settings/plugins = %d (%s), want 200", listRec.Code, listRec.Body.String())
		}
		var listPayload struct {
			Active bool `json:"active"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listPayload); err != nil {
			t.Fatalf("decode /settings/plugins: %v", err)
		}
		if !listPayload.Active {
			t.Fatal("GET /settings/plugins active = false, want true")
		}

		// Agent settings and codex auth stay disabled.
		for _, path := range []string{"/settings/agent", "/auth/codex/status"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404 (%s)", path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("plugins disabled (empty PluginsDir, non-empty StateDir) still serves inactive plugin routes", func(t *testing.T) {
		handler := NewHandler(RoutesOptions{
			Mode:      "console",
			AuthToken: "token",
			RuntimePaths: runtimepaths.Paths{
				StateDir: stateDir,
			},
		})

		listReq := httptest.NewRequest(http.MethodGet, "/settings/plugins", nil)
		listReq.Header.Set("Authorization", "Bearer token")
		listRec := httptest.NewRecorder()
		handler.ServeHTTP(listRec, listReq)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET /settings/plugins = %d (%s), want 200", listRec.Code, listRec.Body.String())
		}
		var listPayload struct {
			Active bool `json:"active"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listPayload); err != nil {
			t.Fatalf("decode /settings/plugins: %v", err)
		}
		if listPayload.Active {
			t.Fatal("GET /settings/plugins active = true, want false when PluginsDir is empty")
		}

		logoReq := httptest.NewRequest(http.MethodGet, "/plugins/logo?name=logo-demo", nil)
		logoReq.Header.Set("Authorization", "Bearer token")
		logoRec := httptest.NewRecorder()
		handler.ServeHTTP(logoRec, logoReq)
		if logoRec.Code != http.StatusOK {
			t.Fatalf("GET /plugins/logo = %d (%s), want 200", logoRec.Code, logoRec.Body.String())
		}
	})

	t.Run("partial RuntimePaths with empty StateDir does not register plugin routes", func(t *testing.T) {
		handler := NewHandler(RoutesOptions{
			Mode:      "console",
			AuthToken: "token",
			RuntimePaths: runtimepaths.Paths{
				CronPath: filepath.Join(t.TempDir(), "cron.json"),
			},
		})
		for _, path := range []string{"/plugins/logo?name=logo-demo", "/settings/plugins"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s with empty StateDir = %d, want 404 (%s)", path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("AgentSettingsEnabled with reader and zero RuntimePaths still serves both settings and plugin routes", func(t *testing.T) {
		reader := viper.New()
		reader.Set("file_state_dir", stateDir)
		handler := NewHandler(RoutesOptions{
			Mode:                 "telegram",
			AuthToken:            "token",
			AgentSettingsEnabled: true,
			AgentSettingsReader:  reader,
		})
		for _, path := range []string{"/settings/agent", "/plugins/logo?name=logo-demo", "/settings/plugins"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200 (%s)", path, rec.Code, rec.Body.String())
			}
		}
	})
}

func TestStartServerStartsAndStopsPluginBackgroundServicesWithDaemonLifecycle(t *testing.T) {
	stateDir := t.TempDir()
	srcDir := filepath.Join(t.TempDir(), "daemon-svc")
	if err := os.MkdirAll(filepath.Join(srcDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".morph-plugin", "plugin.json"), []byte(`{
  "name": "daemon-svc",
  "service": { "entry": "service.js" }
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "service.js"), []byte(`
export async function run(host, signal) {
  await host.canvas.writeState({ booted: true });
  while (!signal.aborted) {
    await host.sleep(60000);
  }
  await host.storage.set("stopped_cleanly", signal.aborted);
}
`), 0o644); err != nil {
		t.Fatal(err)
	}

	store := plugins.NewStore(stateDir)
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: srcDir, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pluginservice.For(stateDir).Close)

	srvCtx, cancelSrv := context.WithCancel(context.Background())
	defer cancelSrv()
	_, err := StartServer(srvCtx, nil, ServerOptions{
		Listen: "127.0.0.1:0",
		Routes: RoutesOptions{
			Mode:      "telegram",
			AuthToken: "token",
			RuntimePaths: runtimepaths.Paths{
				StateDir:   stateDir,
				PluginsDir: filepath.Join(stateDir, plugins.DirName),
			},
			HealthEnabled: true,
		},
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}

	// Service must start automatically on server startup without any model task or HTTP call.
	stateFile := filepath.Join(store.DataDir("daemon-svc"), plugins.CanvasStateFile)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if b, err := os.ReadFile(stateFile); err == nil && strings.Contains(string(b), `"booted":true`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background service did not start on standalone daemon server startup")
		}
	}

	// Shutting down the server must stop the background service cleanly.
	cancelSrv()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(15 * time.Millisecond) {
		if len(pluginservice.For(stateDir).Running()) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background service still running after daemon shutdown: %v", pluginservice.For(stateDir).Running())
		}
	}
	storageBytes, err := os.ReadFile(filepath.Join(store.DataDir("daemon-svc"), "service_state.json"))
	if err != nil || !strings.Contains(string(storageBytes), `"stopped_cleanly": true`) {
		t.Fatalf("service_state.json after daemon shutdown = %q, %v", string(storageBytes), err)
	}
}

// A runtime's own sign-out route (POST /settings/plugins/login/logout) signs WeChat out for good:
// the bot an older version left in the config file is removed with the plugin's own, or it would
// be the plugin's again at the next start. A bot token the environment gives is not passed over
// as a sign-out done, and another plugin's sign-out leaves the config as it is.
func TestRuntimePluginLogoutOfWeChatClearsTheOlderBot(t *testing.T) {
	const older = "llm:\n  provider: openai\nwechat:\n  bot_token: older-token\n  bot_id: older@im.bot\n  base_url: https://older.example.test\n  max_concurrency: 3\n"
	setup := func(t *testing.T, knownConfig bool) (http.Handler, string) {
		t.Helper()
		plugins.BuiltinsForTest(t)
		t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
		t.Setenv(wechatlegacy.PluginTokenEnv, "")
		t.Setenv(wechatlegacy.TokenEnv, "")
		stateDir := t.TempDir()
		configPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(configPath, []byte(older), 0o600); err != nil {
			t.Fatal(err)
		}
		reader := viper.New()
		if knownConfig {
			reader.SetConfigFile(configPath)
			if err := reader.ReadInConfig(); err != nil {
				t.Fatal(err)
			}
		} else {
			// The settings were given to the runtime without the file they came from.
			reader.SetConfigType("yaml")
			if err := reader.ReadConfig(strings.NewReader(older)); err != nil {
				t.Fatal(err)
			}
		}
		reader.Set("file_state_dir", stateDir)
		handler := NewHandler(RoutesOptions{
			Mode:                "wechat",
			AuthToken:           "token",
			AgentSettingsReader: reader,
			RuntimePaths:        runtimepaths.Paths{StateDir: stateDir, PluginsDir: filepath.Join(stateDir, plugins.DirName)},
		})
		return handler, configPath
	}
	logout := func(t *testing.T, handler http.Handler, name string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/settings/plugins/login/logout", strings.NewReader(`{"name":"`+name+`"}`))
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	cleared := func(t *testing.T, configPath string) bool {
		t.Helper()
		raw, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if !strings.Contains(text, "max_concurrency: 3") || !strings.Contains(text, "provider: openai") {
			t.Fatalf("the sign-out took more than the bot:\n%s", text)
		}
		return !strings.Contains(text, "older-token") && !strings.Contains(text, "older@im.bot") && !strings.Contains(text, "older.example.test")
	}

	t.Run("the older bot is removed", func(t *testing.T) {
		handler, configPath := setup(t, true)
		if code, body := logout(t, handler, wechatlegacy.PluginName); code != http.StatusOK || !strings.Contains(body, `"ok":true`) {
			t.Fatalf("logout = %d %s", code, body)
		}
		if !cleared(t, configPath) {
			t.Fatal("the older bot is still in the config after the sign-out")
		}
	})

	t.Run("a token of the environment is said", func(t *testing.T) {
		handler, configPath := setup(t, true)
		t.Setenv(wechatlegacy.PluginTokenEnv, "env-token")
		code, body := logout(t, handler, wechatlegacy.PluginName)
		if code == http.StatusOK || !strings.Contains(body, "WECHAT_BOT_TOKEN is still set in the environment") {
			t.Fatalf("logout = %d %s", code, body)
		}
		if !cleared(t, configPath) {
			t.Fatal("the older bot is still in the config after the sign-out")
		}
	})

	t.Run("a config that is not known is an error while it holds the bot", func(t *testing.T) {
		handler, configPath := setup(t, false)
		code, body := logout(t, handler, wechatlegacy.PluginName)
		if code == http.StatusOK || !strings.Contains(body, "wechat.bot_token") {
			t.Fatalf("logout = %d %s", code, body)
		}
		if cleared(t, configPath) {
			t.Fatal("a config the runtime does not know was written")
		}
	})

	t.Run("another plugin's sign-out leaves the config", func(t *testing.T) {
		handler, configPath := setup(t, true)
		t.Setenv(wechatlegacy.TokenEnv, "env-token")
		if code, body := logout(t, handler, "channel-whatsapp"); code != http.StatusOK && !strings.Contains(body, "login") {
			t.Fatalf("logout = %d %s", code, body)
		}
		if raw, _ := os.ReadFile(configPath); string(raw) != older {
			t.Fatalf("another plugin's sign-out changed the config:\n%s", raw)
		}
	})
}
