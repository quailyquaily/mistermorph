package larklegacy

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/viper"
)

// fileViper is the program's viper with the config file at path read into it.
func fileViper(t *testing.T, path, yaml string) *viper.Viper {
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

// runtimeReaders are the readers a runtime's Plugins page is given for the settings in live: never
// the viper itself, always a snapshot of it (consolecmd's managed runtime), or the reader of the
// file owner made from it (depsutil.ApplyRuntimeConfig), first and reloaded, or a snapshot of
// one of those (daemonruntime).
func runtimeReaders(t *testing.T, path string, live *viper.Viper) map[string]ConfigReader {
	t.Helper()
	owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{ConfigPath: path, Reader: live})
	candidate, err := owner.LoadCandidate()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]ConfigReader{
		"a snapshot":                           agentsettings.NewReaderSnapshot(live),
		"a snapshot of a snapshot":             agentsettings.NewReaderSnapshot(agentsettings.NewReaderSnapshot(live)),
		"the file owner's reader":              owner.CurrentReader(),
		"a snapshot of the file owner's":       agentsettings.NewReaderSnapshot(owner.CurrentReader()),
		"the file owner's reloaded reader":     candidate,
		"a snapshot of the reloaded reader":    agentsettings.NewReaderSnapshot(candidate),
		"the viper itself (the Console's own)": live,
	}
}

// A runtime resolves the plugin's settings from the program's viper, and its Plugins page reads
// the legacy keys from a snapshot of it. The page has to show what the run was given, whichever
// of the two it reads.
func TestSnapshotReaderGivesWhatARunUses(t *testing.T) {
	plugins.BuiltinsForTest(t)

	// check compares ConfigFallback on every reader a page is given with what Apply gave the run.
	check := func(t *testing.T, yaml string, setup func(*plugins.Store), assert func(t *testing.T, fallback map[string]any, run Resolved)) {
		t.Helper()
		stateDir := t.TempDir()
		store := plugins.NewStore(stateDir)
		if setup != nil {
			setup(store)
		}
		path := filepath.Join(t.TempDir(), "config.yaml")
		live := fileViper(t, path, yaml)
		run := resolve(t, live, store)
		p := mustBuiltin(t, store)
		own := store.OwnConfigKeys(p)
		// What Apply put over the plugin's own settings: the run's value of each setting the
		// plugin has none of its own for and a legacy key gives.
		want := ConfigFallback(store, p, live)
		for key, value := range want {
			if own[key] || run.Values[key] != value {
				t.Fatalf("%s: the run uses %v (own: %v), the viper's fallback is %v", key, run.Values[key], own[key], value)
			}
		}
		for name, reader := range runtimeReaders(t, path, live) {
			t.Run(name, func(t *testing.T) {
				got := ConfigFallback(store, p, reader)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("ConfigFallback() = %v, the run was given %v", got, want)
				}
				for key, value := range got {
					if run.Values[key] != value {
						t.Errorf("%s: the page shows %v, the run uses %v", key, value, run.Values[key])
					}
				}
				var wantKeys []string
				for _, field := range p.Config {
					if _, ok := want[field.Key]; ok {
						wantKeys = append(wantKeys, field.Key)
					}
				}
				if keys := FallbackKeys(reader, store, p); !reflect.DeepEqual(keys, wantKeys) {
					t.Errorf("FallbackKeys() = %v, want %v", keys, wantKeys)
				}
				assert(t, got, run)
			})
		}
	}
	pluginCredentials := func(store *plugins.Store) {
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Values:  map[string]any{AppIDField: "cli_plugin"},
			Secrets: map[string]string{AppSecretField: "secret-plugin"},
		}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
	}

	t.Run("the plugin's credentials alone leave the default group mode out", func(t *testing.T) {
		clearEnv(t)
		check(t, "console: {}\n", pluginCredentials, func(t *testing.T, fallback map[string]any, run Resolved) {
			if mode, ok := fallback["group_trigger_mode"]; ok {
				t.Errorf("the page shows the group mode %v, which nobody configured", mode)
			}
			if run.Values["group_trigger_mode"] != "strict" {
				t.Errorf("the run's group mode = %v, want the plugin's default", run.Values["group_trigger_mode"])
			}
		})
	})

	t.Run("the plugin's variables alone leave the default group mode out", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("LARK_APP_ID", "cli_plugin")
		t.Setenv("LARK_APP_SECRET", "secret-plugin")
		check(t, "console: {}\n", nil, func(t *testing.T, fallback map[string]any, run Resolved) {
			if _, ok := fallback["group_trigger_mode"]; ok || run.Values["group_trigger_mode"] != "strict" {
				t.Errorf("fallback = %v, the run's group mode = %v", fallback, run.Values["group_trigger_mode"])
			}
		})
	})

	t.Run("a talkative written in the config applies beside the plugin's credentials", func(t *testing.T) {
		clearEnv(t)
		check(t, "lark:\n  group_trigger_mode: talkative\n", pluginCredentials, func(t *testing.T, fallback map[string]any, run Resolved) {
			if fallback["group_trigger_mode"] != "talkative" || run.Values["group_trigger_mode"] != "talkative" {
				t.Errorf("fallback = %v, the run's group mode = %v, want talkative", fallback, run.Values["group_trigger_mode"])
			}
		})
	})

	t.Run("a talkative in the variable applies beside the plugin's credentials", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("MISTER_MORPH_LARK_GROUP_TRIGGER_MODE", "talkative")
		check(t, "console: {}\n", pluginCredentials, func(t *testing.T, fallback map[string]any, run Resolved) {
			if fallback["group_trigger_mode"] != "talkative" || run.Values["group_trigger_mode"] != "talkative" {
				t.Errorf("fallback = %v, the run's group mode = %v, want talkative", fallback, run.Values["group_trigger_mode"])
			}
		})
	})

	t.Run("the config's app ID comes before the variable's", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(AppIDEnv, "cli_env")
		t.Setenv(AppSecretEnv, "secret-env")
		check(t, "lark:\n  app_id: cli_file\n", nil, func(t *testing.T, fallback map[string]any, run Resolved) {
			if fallback[AppIDField] != "cli_file" || run.Values[AppIDField] != "cli_file" {
				t.Errorf("the page shows the app ID %v, the run uses %v, want the config's", fallback[AppIDField], run.Values[AppIDField])
			}
			if fallback[AppSecretField] != "secret-env" {
				t.Errorf("app secret = %v, want the variable's", fallback[AppSecretField])
			}
			// A Lark still on a legacy app secret keeps the Go runtime's group mode.
			if fallback["group_trigger_mode"] != configdefaults.DefaultGroupTriggerMode {
				t.Errorf("group mode = %v", fallback["group_trigger_mode"])
			}
		})
	})

	t.Run("the variables alone", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(AppIDEnv, "cli_env")
		t.Setenv(AppSecretEnv, "secret-env")
		check(t, "console: {}\n", nil, func(t *testing.T, fallback map[string]any, _ Resolved) {
			if fallback[AppIDField] != "cli_env" || fallback[AppSecretField] != "secret-env" {
				t.Errorf("fallback = %v", fallback)
			}
		})
	})

	t.Run("the whole legacy config", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(AppIDEnv, "cli_env")
		check(t, legacyConfig, nil, func(t *testing.T, fallback map[string]any, _ Resolved) {
			want := map[string]any{
				AppIDField: "cli_file", AppSecretField: "secret-file", "allowed_chat_ids": "oc_1,oc_2",
				"group_trigger_mode": "smart", "base_url": "https://open.larksuite.com/open-apis",
			}
			if !reflect.DeepEqual(fallback, want) {
				t.Errorf("fallback = %v, want %v", fallback, want)
			}
		})
	})
}
