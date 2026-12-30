package larklegacy

import (
	"context"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/viper"
)

// rootViper is a viper set up as the program's own is (cmd/mistermorph/root.go): defaults, the
// MISTER_MORPH_ prefix and the automatic environment, then the config.
func rootViper(t *testing.T, yaml string) *viper.Viper {
	t.Helper()
	v := viper.New()
	configdefaults.Apply(v)
	v.SetEnvPrefix("MISTER_MORPH")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	v.AutomaticEnv()
	if yaml != "" {
		v.SetConfigType("yaml")
		if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{AppIDEnv, AppSecretEnv, "LARK_APP_ID", "LARK_APP_SECRET", "MISTER_MORPH_LARK_GROUP_TRIGGER_MODE"} {
		t.Setenv(name, "")
	}
}

func resolve(t *testing.T, v *viper.Viper, store *plugins.Store) Resolved {
	t.Helper()
	resolved, err := Resolve(v, store)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return resolved
}

const legacyConfig = `
lark:
  app_id: cli_file
  app_secret: secret-file
  allowed_chat_ids: ["oc_1", " oc_2 "]
  group_trigger_mode: smart
  base_url: https://open.larksuite.com/open-apis
  task_timeout: 90s
  max_concurrency: 4
  serve_listen: 127.0.0.1:9000
  addressing_confidence_threshold: 0.7
  addressing_interject_threshold: 0.8
  record_untriggered: false
`

// The order of a credential's sources, under the program's own automatic environment, where
// GetString("lark.app_secret") already answers with MISTER_MORPH_LARK_APP_SECRET: the plugin's
// own value (saved, or its LARK_* variable), then the lark.* key of the config, then the
// MISTER_MORPH_LARK_* variable.
func TestCredentialPrecedenceUnderAutomaticEnv(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)

	t.Run("the environment variables alone", func(t *testing.T) {
		t.Setenv(AppIDEnv, "cli_env")
		t.Setenv(AppSecretEnv, "secret-env")
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if got.Values[AppIDField] != "cli_env" || got.Values[AppSecretField] != "secret-env" || len(got.Missing) != 0 {
			t.Fatalf("values = %v, missing = %v", got.Values, got.Missing)
		}
		if strings.Join(got.Secrets, ",") != "secret-env" {
			t.Fatalf("secrets to redact = %v", got.Secrets)
		}
		if got.Values["base_url"] != DefaultBaseURL {
			t.Fatalf("base_url = %v", got.Values["base_url"])
		}
	})

	t.Run("the config keys come before the environment variables", func(t *testing.T) {
		t.Setenv(AppIDEnv, "cli_env")
		t.Setenv(AppSecretEnv, "secret-env")
		v := rootViper(t, legacyConfig)
		// What makes the order worth a test: viper itself answers with the variable.
		if v.GetString("lark.app_secret") != "secret-env" {
			t.Fatalf("viper = %q; the automatic environment is not in play", v.GetString("lark.app_secret"))
		}
		got := resolve(t, v, plugins.NewStore(t.TempDir()))
		want := map[string]any{
			AppIDField:           "cli_file",
			AppSecretField:       "secret-file",
			"allowed_chat_ids":   "oc_1,oc_2",
			"group_trigger_mode": "smart",
			"base_url":           "https://open.larksuite.com/open-apis",
		}
		for key, value := range want {
			if got.Values[key] != value {
				t.Errorf("%s = %v, want %v", key, got.Values[key], value)
			}
		}
		if AppID(v) != "cli_file" || AppSecret(v) != "secret-file" {
			t.Fatalf("AppID = %q, AppSecret = %q", AppID(v), AppSecret(v))
		}
	})

	t.Run("the plugin's variables come before both", func(t *testing.T) {
		t.Setenv(AppSecretEnv, "secret-env")
		t.Setenv("LARK_APP_SECRET", "secret-plugin-env")
		got := resolve(t, rootViper(t, legacyConfig), plugins.NewStore(t.TempDir()))
		if got.Values[AppSecretField] != "secret-plugin-env" || got.Values[AppIDField] != "cli_file" {
			t.Fatalf("values = %v", got.Values)
		}
		// A lark.group_trigger_mode somebody wrote still applies.
		if got.Values["group_trigger_mode"] != "smart" {
			t.Fatalf("group_trigger_mode = %v, want the config's", got.Values["group_trigger_mode"])
		}
	})

	t.Run("the plugin's saved settings come before both", func(t *testing.T) {
		t.Setenv(AppSecretEnv, "secret-env")
		stateDir := t.TempDir()
		store := plugins.NewStore(stateDir)
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Values:  map[string]any{"allowed_chat_ids": "oc_9", "group_trigger_mode": "talkative"},
			Secrets: map[string]string{AppSecretField: "secret-saved"},
		}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		got := resolve(t, rootViper(t, legacyConfig), store)
		want := map[string]any{
			AppIDField:           "cli_file",
			AppSecretField:       "secret-saved",
			"allowed_chat_ids":   "oc_9",
			"group_trigger_mode": "talkative",
		}
		for key, value := range want {
			if got.Values[key] != value {
				t.Errorf("%s = %v, want %v", key, got.Values[key], value)
			}
		}
		creds := SendCredentials(rootViper(t, legacyConfig), stateDir)
		if creds.AppID != "cli_file" || creds.AppSecret != "secret-saved" || creds.BaseURL != "https://open.larksuite.com/open-apis" {
			t.Fatalf("SendCredentials = %+v", creds)
		}
	})

	t.Run("a plugin set up on its own keeps its own group mode", func(t *testing.T) {
		t.Setenv("LARK_APP_ID", "cli_plugin")
		t.Setenv("LARK_APP_SECRET", "secret-plugin")
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if got.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("group_trigger_mode = %v, want the plugin's default", got.Values["group_trigger_mode"])
		}
	})

	t.Run("nothing anywhere", func(t *testing.T) {
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if strings.Join(got.Missing, ",") != "app_id,app_secret" {
			t.Fatalf("missing = %v", got.Missing)
		}
		creds := SendCredentials(rootViper(t, ""), "")
		if creds.AppID != "" || creds.AppSecret != "" || creds.BaseURL != DefaultBaseURL {
			t.Fatalf("SendCredentials = %+v", creds)
		}
	})
}

func TestRunSettingsAndFallbackKeys(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	v := rootViper(t, legacyConfig)
	run := RunSettingsFrom(v)
	if run.TaskTimeout.String() != "1m30s" || run.MaxConcurrency != 4 || run.ServerListen != "127.0.0.1:9000" ||
		run.AddressingConfidenceThreshold != 0.7 || run.AddressingInterjectThreshold != 0.8 || run.RecordUntriggered {
		t.Fatalf("run settings = %+v", run)
	}
	store := plugins.NewStore(t.TempDir())
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		t.Fatal(err)
	}
	if keys := FallbackKeys(v, store, p); strings.Join(keys, ",") != "app_id,app_secret" {
		t.Fatalf("fallback keys = %v", keys)
	}
	if keys := FallbackKeys(rootViper(t, ""), store, p); len(keys) != 0 {
		t.Fatalf("fallback keys without legacy settings = %v", keys)
	}
}

// The legacy credentials are the built-in plugin's alone: a plugin somebody installed, under any
// name and whatever channel it declares, is given none of them.
func TestApplyLeavesOtherPluginsAlone(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	t.Setenv(AppSecretEnv, "secret-env")
	v := rootViper(t, legacyConfig)
	store := plugins.NewStore(t.TempDir())
	for _, p := range []*plugins.Plugin{
		nil,
		{Name: PluginName, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		{Name: "other", Builtin: true, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		{Name: PluginName, Builtin: true},
	} {
		values := map[string]any{}
		secrets, missing := Apply(v, store, p, values, nil, []string{"app_secret"})
		if len(values) != 0 || len(secrets) != 0 || len(missing) != 1 {
			t.Fatalf("plugin %+v was given %v (secrets %v, missing %v)", p, values, secrets, missing)
		}
		if keys := FallbackKeys(v, store, p); len(keys) != 0 {
			t.Fatalf("plugin %+v has fallback keys %v", p, keys)
		}
	}
}
