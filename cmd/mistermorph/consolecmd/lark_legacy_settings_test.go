package consolecmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/spf13/viper"
)

// larkLegacyReader is a config as the program reads it, with a Lark the Go runtime was set up
// with: talkative in groups, two chats allowed, the Lark (not Feishu) Open API.
func larkLegacyReader(t *testing.T, stateDir, yaml string) *viper.Viper {
	t.Helper()
	v := viper.New()
	configdefaults.Apply(v)
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
		t.Fatal(err)
	}
	v.Set("file_state_dir", stateDir)
	return v
}

const larkLegacyYAML = `
lark:
  app_id: cli_legacy
  app_secret: legacy-app-secret
  allowed_chat_ids: ["oc_1", "oc_2"]
  group_trigger_mode: talkative
  base_url: https://open.larksuite.com/open-apis
`

// checkLarkLegacySettingsPage reads and saves channel-lark's settings through call, which reaches
// the Plugins page's routes one way or another. The page must show the settings the channel runs
// with (resolveManagedPluginChannel), and a change made there must be saved.
func checkLarkLegacySettingsPage(t *testing.T, reader *viper.Viper, call func(method, path, body string) (int, string)) {
	t.Helper()
	lark := func(method, path, body string) map[string]any {
		t.Helper()
		code, raw := call(method, path, body)
		if code != http.StatusOK || strings.Contains(raw, "legacy-app-secret") {
			t.Fatalf("%s %s = %d: %s", method, path, code, raw)
		}
		var out struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
		for _, item := range out.Items {
			if item["name"] == larklegacy.PluginName {
				return item
			}
		}
		t.Fatalf("no %s in %s", larklegacy.PluginName, raw)
		return nil
	}
	check := func(item map[string]any, want map[string]any) {
		t.Helper()
		config, _ := item["config"].(map[string]any)
		_, run, _, missing, _, err := resolveManagedPluginChannel(reader, larklegacy.ChannelID)
		if err != nil || missing != "" {
			t.Fatalf("resolveManagedPluginChannel: missing %q, err %v", missing, err)
		}
		for key, value := range want {
			if config[key] != value {
				t.Errorf("the page shows %s = %v, want %v", key, config[key], value)
			}
			if run[key] != value {
				t.Errorf("the channel runs with %s = %v, want %v", key, run[key], value)
			}
		}
		secrets, _ := item["config_secrets"].(map[string]any)
		status, _ := secrets["app_secret"].(map[string]any)
		if status["configured"] != true || item["config_missing"] != nil {
			t.Errorf("app secret = %v, missing = %v", status, item["config_missing"])
		}
	}

	want := map[string]any{
		"app_id":             "cli_legacy",
		"group_trigger_mode": "talkative",
		"allowed_chat_ids":   "oc_1,oc_2",
		"base_url":           "https://open.larksuite.com/open-apis",
	}
	check(lark(http.MethodGet, "/settings/plugins", ""), want)

	// "strict" differs from what the page showed, so the page saves it; the rest stays legacy.
	saved := lark(http.MethodPost, "/settings/plugins/config", `{"name":"channel-lark","values":{"group_trigger_mode":"strict"}}`)
	want["group_trigger_mode"] = "strict"
	check(saved, want)
	check(lark(http.MethodGet, "/settings/plugins", ""), want)
}

// A Lark that came over from the Go runtime, in the Console's own settings: the page shows the
// lark.* values the managed channel runs with, not the plugin's defaults, and saves over them.
func TestConsoleShowsLegacyLarkSettings(t *testing.T) {
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	for _, name := range []string{larklegacy.AppIDEnv, larklegacy.AppSecretEnv, "LARK_APP_ID", "LARK_APP_SECRET", "MISTER_MORPH_LARK_GROUP_TRIGGER_MODE"} {
		t.Setenv(name, "")
	}
	plugins.BuiltinsForTest(t)

	t.Run("the Console's own API", func(t *testing.T) {
		stateDir := t.TempDir()
		reader := larkLegacyReader(t, stateDir, larkLegacyYAML)
		sessions := newSessionStore(stateDir)
		t.Cleanup(func() { _ = sessions.Close() })
		token, _, err := sessions.Create(time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		srv := &server{
			cfg:          serveConfig{basePath: "/", stateDir: stateDir, password: "configured"},
			sessions:     sessions,
			localRuntime: &consoleLocalRuntime{generation: &consoleLocalRuntimeGeneration{reader: reader}},
		}
		handler := srv.handler()
		checkLarkLegacySettingsPage(t, reader, func(method, path, body string) (int, string) {
			req := httptest.NewRequest(method, "/api"+path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec.Code, rec.Body.String()
		})
	})

	t.Run("a runtime's own API", func(t *testing.T) {
		stateDir := t.TempDir()
		reader := larkLegacyReader(t, stateDir, larkLegacyYAML)
		mux := http.NewServeMux()
		daemonruntime.RegisterRoutes(mux, daemonruntime.RoutesOptions{
			Mode:                 "console",
			AuthToken:            "token",
			AgentSettingsEnabled: true,
			RuntimePaths: runtimepaths.Paths{
				StateDir:   stateDir,
				PluginsDir: filepath.Join(stateDir, plugins.DirName),
			},
			AgentSettingsReader: reader,
		})
		checkLarkLegacySettingsPage(t, reader, func(method, path, body string) (int, string) {
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer token")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			return rec.Code, rec.Body.String()
		})
	})

	// A Lark set up as a plugin, beside a config that has no lark.* keys of its own: neither page
	// may show the Go runtime's default group mode, which no run of it uses.
	t.Run("a plugin set up on its own shows its own defaults", func(t *testing.T) {
		t.Setenv("LARK_APP_ID", "cli_plugin")
		t.Setenv("LARK_APP_SECRET", "legacy-app-secret")
		stateDir := t.TempDir()
		reader := larkLegacyReader(t, stateDir, "console: {}\n")
		_, run, _, missing, _, err := resolveManagedPluginChannel(reader, larklegacy.ChannelID)
		if err != nil || missing != "" || run["group_trigger_mode"] != "strict" {
			t.Fatalf("run = %v, missing %q, err %v", run, missing, err)
		}
		mux := http.NewServeMux()
		daemonruntime.RegisterRoutes(mux, daemonruntime.RoutesOptions{
			Mode:                 "console",
			AuthToken:            "token",
			AgentSettingsEnabled: true,
			RuntimePaths:         runtimepaths.Paths{StateDir: stateDir, PluginsDir: filepath.Join(stateDir, plugins.DirName)},
			AgentSettingsReader:  reader,
		})
		srv := &server{
			cfg:          serveConfig{basePath: "/", stateDir: stateDir},
			localRuntime: &consoleLocalRuntime{generation: &consoleLocalRuntimeGeneration{reader: reader}},
		}
		own := http.NewServeMux()
		srv.registerConsoleOwnedSettingsRoutes(own, "", func(next http.HandlerFunc) http.HandlerFunc { return next })
		for name, target := range map[string]http.Handler{"runtime": mux, "console": own} {
			req := httptest.NewRequest(http.MethodGet, "/settings/plugins", nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			target.ServeHTTP(rec, req)
			var out struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("%s: %v: %s", name, err, rec.Body.String())
			}
			found := false
			for _, item := range out.Items {
				if item["name"] != larklegacy.PluginName {
					continue
				}
				found = true
				config, _ := item["config"].(map[string]any)
				if config["group_trigger_mode"] != "strict" || config["base_url"] != larklegacy.DefaultBaseURL {
					t.Errorf("%s shows %v", name, config)
				}
			}
			if !found {
				t.Fatalf("%s: no %s in %s", name, larklegacy.PluginName, rec.Body.String())
			}
		}
	})
}
