package daemonruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/spf13/viper"
)

// A runtime's Plugins page is never given the program's viper, only a snapshot of it or the
// reader of the file owner made from it. It has to show the Lark settings the run was given from
// the viper all the same.
func TestRuntimePluginsPageShowsTheLarkSettingsARunUses(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clear := func(t *testing.T) {
		for _, name := range []string{larklegacy.AppIDEnv, larklegacy.AppSecretEnv, "LARK_APP_ID", "LARK_APP_SECRET", "MISTER_MORPH_LARK_GROUP_TRIGGER_MODE"} {
			t.Setenv(name, "")
		}
	}
	programViper := func(t *testing.T, path, yaml string) *viper.Viper {
		t.Helper()
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		v := viper.New()
		configdefaults.Apply(v)
		v.SetEnvPrefix("MISTER_MORPH")
		v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
		v.AutomaticEnv()
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			t.Fatal(err)
		}
		return v
	}
	// shown is the config the page lists for channel-lark when the runtime's reader is reader.
	shown := func(t *testing.T, stateDir string, reader agentsettings.Reader) map[string]any {
		t.Helper()
		handler := NewHandler(RoutesOptions{
			Mode:                "lark",
			AuthToken:           "token",
			RuntimePaths:        runtimepaths.Paths{StateDir: stateDir, PluginsDir: filepath.Join(stateDir, plugins.DirName)},
			AgentSettingsReader: reader,
		})
		req := httptest.NewRequest(http.MethodGet, "/settings/plugins", nil)
		req.Header.Set("Authorization", "Bearer token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /settings/plugins = %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("list = %s: %v", rec.Body.String(), err)
		}
		for _, item := range body.Items {
			if item["name"] == larklegacy.PluginName {
				config, _ := item["config"].(map[string]any)
				return config
			}
		}
		t.Fatalf("no %s in %s", larklegacy.PluginName, rec.Body.String())
		return nil
	}
	check := func(t *testing.T, yaml string, setup func(*plugins.Store), want map[string]any) {
		t.Helper()
		stateDir := t.TempDir()
		store := plugins.NewStore(stateDir)
		if setup != nil {
			setup(store)
		}
		path := filepath.Join(t.TempDir(), "config.yaml")
		live := programViper(t, path, yaml)
		run, err := larklegacy.Resolve(live, store)
		if err != nil {
			t.Fatal(err)
		}
		owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{ConfigPath: path, Reader: live})
		candidate, err := owner.LoadCandidate()
		if err != nil {
			t.Fatal(err)
		}
		for name, reader := range map[string]agentsettings.Reader{
			"a snapshot (the Console's managed runtime)": agentsettings.NewReaderSnapshot(live),
			"the file owner's reader (morph lark)":       owner.CurrentReader(),
			"the file owner's reloaded reader":           candidate,
		} {
			t.Run(name, func(t *testing.T) {
				config := shown(t, stateDir, reader)
				for _, key := range []string{larklegacy.AppIDField, "group_trigger_mode", "allowed_chat_ids", "base_url"} {
					if config[key] != run.Values[key] {
						t.Errorf("%s: the page shows %v, the run uses %v", key, config[key], run.Values[key])
					}
				}
				for key, value := range want {
					if config[key] != value {
						t.Errorf("%s: the page shows %v, want %v", key, config[key], value)
					}
				}
			})
		}
	}
	pluginCredentials := func(store *plugins.Store) {
		if err := store.SetConfig(context.Background(), larklegacy.PluginName, plugins.ConfigUpdate{
			Values:  map[string]any{larklegacy.AppIDField: "cli_plugin"},
			Secrets: map[string]string{larklegacy.AppSecretField: "secret-plugin"},
		}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
	}

	t.Run("the plugin's credentials alone run strict", func(t *testing.T) {
		clear(t)
		check(t, "console: {}\n", pluginCredentials, map[string]any{larklegacy.AppIDField: "cli_plugin", "group_trigger_mode": "strict"})
	})
	t.Run("a talkative written in the config applies", func(t *testing.T) {
		clear(t)
		check(t, "lark:\n  group_trigger_mode: talkative\n", pluginCredentials, map[string]any{"group_trigger_mode": "talkative"})
	})
	t.Run("the config's app ID comes before the variable's", func(t *testing.T) {
		clear(t)
		t.Setenv(larklegacy.AppIDEnv, "cli_env")
		t.Setenv(larklegacy.AppSecretEnv, "secret-env")
		check(t, "lark:\n  app_id: cli_file\n", nil, map[string]any{larklegacy.AppIDField: "cli_file", "group_trigger_mode": "talkative"})
	})
}
