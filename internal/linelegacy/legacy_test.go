package linelegacy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configutil"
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
	for _, name := range []string{AccessTokenEnv, SecretEnv, "LINE_CHANNEL_ACCESS_TOKEN", "LINE_CHANNEL_SECRET"} {
		t.Setenv(name, "")
	}
	// Unset, and not empty: an empty variable still stands in for the config's key.
	t.Setenv("MISTER_MORPH_LINE_GROUP_TRIGGER_MODE", "")
	os.Unsetenv("MISTER_MORPH_LINE_GROUP_TRIGGER_MODE")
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
line:
  channel_access_token: token-file
  channel_secret: secret-file
  allowed_group_ids: ["C1", " C2 "]
  group_trigger_mode: smart
  base_url: https://line.example/
  webhook_listen: 127.0.0.1:19090
  webhook_path: /hooks/line
  task_timeout: 90s
  max_concurrency: 4
  serve_listen: 127.0.0.1:9000
`

// The order of a credential's sources, under the program's own automatic environment, where
// GetString("line.channel_access_token") already answers with MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN:
// the plugin's own value (saved, or its LINE_* variable), then the line.* key of the config, then
// the MISTER_MORPH_LINE_* variable.
func TestCredentialPrecedenceUnderAutomaticEnv(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)

	t.Run("the environment variables alone", func(t *testing.T) {
		t.Setenv(AccessTokenEnv, "token-env")
		t.Setenv(SecretEnv, "secret-env")
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if got.Values[AccessTokenField] != "token-env" || got.Values[SecretField] != "secret-env" || len(got.Missing) != 0 {
			t.Fatalf("values = %v, missing = %v", got.Values, got.Missing)
		}
		if joined := strings.Join(got.Secrets, ","); !strings.Contains(joined, "token-env") || !strings.Contains(joined, "secret-env") {
			t.Fatalf("secrets to redact = %v", got.Secrets)
		}
		// The variables configure the plugin itself: its own default group mode, and not the
		// talkative default of line.group_trigger_mode.
		if got.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("group_trigger_mode = %v, want the plugin's strict", got.Values["group_trigger_mode"])
		}
		// LINE's own addresses: the API's, and for content the plugin's default.
		if got.Values["base_url"] != DefaultBaseURL || got.Values["data_base_url"] != "https://api-data.line.me" {
			t.Fatalf("addresses = %v, %v", got.Values["base_url"], got.Values["data_base_url"])
		}
	})

	t.Run("the config key comes before the environment variable", func(t *testing.T) {
		t.Setenv(AccessTokenEnv, "token-env")
		t.Setenv(SecretEnv, "secret-env")
		v := rootViper(t, legacyConfig)
		// What makes the order worth a test: viper itself answers with the variable.
		if v.GetString("line.channel_access_token") != "token-env" {
			t.Fatalf("viper = %q; the automatic environment is not in play", v.GetString("line.channel_access_token"))
		}
		got := resolve(t, v, plugins.NewStore(t.TempDir()))
		want := map[string]any{
			AccessTokenField:     "token-file",
			SecretField:          "secret-file",
			"allowed_group_ids":  "C1,C2",
			"group_trigger_mode": "smart",
			// An API address that is not LINE's own serves the content too, as it did.
			"base_url":      "https://line.example",
			"data_base_url": "https://line.example",
		}
		for key, value := range want {
			if got.Values[key] != value {
				t.Errorf("%s = %v, want %v", key, got.Values[key], value)
			}
		}
		if AccessToken(v) != "token-file" || ChannelSecret(v) != "secret-file" {
			t.Fatalf("AccessToken = %q, ChannelSecret = %q", AccessToken(v), ChannelSecret(v))
		}
	})

	t.Run("a value set on the config comes before the environment variable", func(t *testing.T) {
		t.Setenv(AccessTokenEnv, "token-env")
		v := rootViper(t, "")
		v.Set("line.channel_access_token", "token-set")
		if AccessToken(v) != "token-set" {
			t.Fatalf("AccessToken = %q", AccessToken(v))
		}
	})

	t.Run("the plugin's variable comes before both", func(t *testing.T) {
		t.Setenv(AccessTokenEnv, "token-env")
		t.Setenv("LINE_CHANNEL_ACCESS_TOKEN", "token-plugin-env")
		got := resolve(t, rootViper(t, legacyConfig), plugins.NewStore(t.TempDir()))
		if got.Values[AccessTokenField] != "token-plugin-env" || got.Values[SecretField] != "secret-file" {
			t.Fatalf("values = %v", got.Values)
		}
		// A group mode written in the config still applies when the plugin has a token of its
		// own and no group mode of its own.
		if got.Values["group_trigger_mode"] != "smart" {
			t.Fatalf("group_trigger_mode = %v, want the config's", got.Values["group_trigger_mode"])
		}
	})

	t.Run("a group mode nobody wrote is the plugin's default", func(t *testing.T) {
		t.Setenv("LINE_CHANNEL_ACCESS_TOKEN", "token-plugin-env")
		t.Setenv("LINE_CHANNEL_SECRET", "secret-plugin-env")
		if got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir())); got.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("group_trigger_mode = %v, want strict", got.Values["group_trigger_mode"])
		}
		if got := resolve(t, rootViper(t, "line:\n  group_trigger_mode: talkative\n"), plugins.NewStore(t.TempDir())); got.Values["group_trigger_mode"] != "talkative" {
			t.Fatalf("group_trigger_mode = %v, want the config's talkative", got.Values["group_trigger_mode"])
		}
		store := plugins.NewStore(t.TempDir())
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{Values: map[string]any{"group_trigger_mode": "strict"}}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		if got := resolve(t, rootViper(t, "line:\n  group_trigger_mode: smart\n"), store); got.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("group_trigger_mode = %v, want the plugin's own strict", got.Values["group_trigger_mode"])
		}
	})

	// MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN / _SECRET are the plugin's credentials from the
	// environment, and not a legacy bot: the group mode is the plugin's strict unless somebody
	// wrote one.
	t.Run("the environment variables alone leave the group mode to whoever wrote one", func(t *testing.T) {
		t.Setenv(AccessTokenEnv, "token-env")
		t.Setenv(SecretEnv, "secret-env")
		mode := func(v *viper.Viper, store *plugins.Store) any {
			t.Helper()
			got := resolve(t, v, store)
			if got.Values[AccessTokenField] != "token-env" || got.Values[SecretField] != "secret-env" || len(got.Missing) != 0 {
				t.Fatalf("values = %v, missing = %v", got.Values, got.Missing)
			}
			return got.Values["group_trigger_mode"]
		}
		if got := mode(rootViper(t, ""), plugins.NewStore(t.TempDir())); got != "strict" {
			t.Fatalf("group_trigger_mode = %v, want strict", got)
		}
		// Written in the config, also when it is the key's own default.
		for _, written := range []string{"talkative", "smart"} {
			if got := mode(rootViper(t, "line:\n  group_trigger_mode: "+written+"\n"), plugins.NewStore(t.TempDir())); got != written {
				t.Fatalf("group_trigger_mode = %v, want the config's %s", got, written)
			}
		}
		// Given by its variable.
		t.Run("the mode's variable", func(t *testing.T) {
			t.Setenv("MISTER_MORPH_LINE_GROUP_TRIGGER_MODE", "talkative")
			if got := mode(rootViper(t, ""), plugins.NewStore(t.TempDir())); got != "talkative" {
				t.Fatalf("group_trigger_mode = %v, want the variable's talkative", got)
			}
			// The plugin's own saved mode comes before the variable and the config.
			store := plugins.NewStore(t.TempDir())
			if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{Values: map[string]any{"group_trigger_mode": "smart"}}); err != nil {
				t.Fatalf("SetConfig: %v", err)
			}
			if got := mode(rootViper(t, "line:\n  group_trigger_mode: talkative\n"), store); got != "smart" {
				t.Fatalf("group_trigger_mode = %v, want the plugin's own smart", got)
			}
		})
		// The program's own reading of a config file puts the variables in place of the keys:
		// still the variables' credentials, and still strict.
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfgPath, []byte("line:\n  channel_access_token: token-file\n  channel_secret: secret-file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		v := rootViper(t, "")
		if err := configutil.ReadExpandedConfig(v, cfgPath, nil); err != nil {
			t.Fatalf("ReadExpandedConfig: %v", err)
		}
		if got := mode(v, plugins.NewStore(t.TempDir())); got != "strict" {
			t.Fatalf("group_trigger_mode = %v, want strict", got)
		}
		// The page that lists what is set, and a one-shot push, have the credentials too.
		store := plugins.NewStore(t.TempDir())
		p, err := store.LoadBuiltin(PluginName)
		if err != nil {
			t.Fatal(err)
		}
		if keys := FallbackKeys(rootViper(t, ""), store, p); strings.Join(keys, ",") != AccessTokenField+","+SecretField {
			t.Fatalf("fallback keys = %v", keys)
		}
		if token, base := SendCredentials(rootViper(t, ""), t.TempDir()); token != "token-env" || base != DefaultBaseURL {
			t.Fatalf("SendCredentials = %q, %q", token, base)
		}
	})

	// A bot of the config's line.* keys is still applied as a unit, with the group mode those
	// keys default to, as the Go runtime ran it.
	t.Run("a legacy bot of the config keeps the legacy default group mode", func(t *testing.T) {
		yaml := "line:\n  channel_access_token: token-file\n  channel_secret: secret-file\n"
		if got := resolve(t, rootViper(t, yaml), plugins.NewStore(t.TempDir())); got.Values["group_trigger_mode"] != "talkative" || got.Values[AccessTokenField] != "token-file" {
			t.Fatalf("values = %v, want the legacy talkative", got.Values)
		}
		v := rootViper(t, "")
		v.Set("line.channel_access_token", "token-set")
		v.Set("line.channel_secret", "secret-set")
		if got := resolve(t, v, plugins.NewStore(t.TempDir())); got.Values["group_trigger_mode"] != "talkative" || got.Values[AccessTokenField] != "token-set" {
			t.Fatalf("values = %v, want the legacy talkative", got.Values)
		}
		// Also beside a variable the config's token comes before.
		t.Setenv(AccessTokenEnv, "token-env")
		if got := resolve(t, rootViper(t, yaml), plugins.NewStore(t.TempDir())); got.Values["group_trigger_mode"] != "talkative" || got.Values[AccessTokenField] != "token-file" {
			t.Fatalf("values = %v, want the legacy talkative", got.Values)
		}
	})

	t.Run("the plugin's saved settings come before both", func(t *testing.T) {
		t.Setenv(AccessTokenEnv, "token-env")
		t.Setenv(SecretEnv, "secret-env")
		store := plugins.NewStore(t.TempDir())
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Values:  map[string]any{"allowed_group_ids": "C9", "group_trigger_mode": "talkative", "base_url": "https://own.example"},
			Secrets: map[string]string{AccessTokenField: "token-saved"},
		}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		got := resolve(t, rootViper(t, legacyConfig), store)
		want := map[string]any{
			AccessTokenField:     "token-saved",
			SecretField:          "secret-file",
			"allowed_group_ids":  "C9",
			"group_trigger_mode": "talkative",
			"base_url":           "https://own.example",
			// The legacy content address went with the legacy API address, not with this one.
			"data_base_url": "https://api-data.line.me",
		}
		for key, value := range want {
			if got.Values[key] != value {
				t.Errorf("%s = %v, want %v", key, got.Values[key], value)
			}
		}
		if token, base := OwnSendCredentials(""); token != "" || base != "" {
			t.Fatalf("OwnSendCredentials without a state folder = %q, %q", token, base)
		}
	})

	// The program reads its config file with the MISTER_MORPH_* variables already put in place
	// of the keys they name, so there a variable still wins over the file, as it did for the Go
	// runtime.
	t.Run("a config file read by the program takes the variable, as before", func(t *testing.T) {
		t.Setenv(AccessTokenEnv, "token-env")
		t.Setenv(SecretEnv, "secret-env")
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfgPath, []byte(legacyConfig), 0o600); err != nil {
			t.Fatal(err)
		}
		v := viper.New()
		configdefaults.Apply(v)
		v.SetEnvPrefix("MISTER_MORPH")
		v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
		v.AutomaticEnv()
		if err := configutil.ReadExpandedConfig(v, cfgPath, nil); err != nil {
			t.Fatalf("ReadExpandedConfig: %v", err)
		}
		got := resolve(t, v, plugins.NewStore(t.TempDir()))
		if got.Values[AccessTokenField] != "token-env" || got.Values[SecretField] != "secret-env" {
			t.Fatalf("values = %v, want the variables' credentials", got.Values)
		}
		if got.Values["allowed_group_ids"] != "C1,C2" || got.Values["group_trigger_mode"] != "smart" {
			t.Fatalf("values = %v, want the file's group settings", got.Values)
		}
	})

	t.Run("nothing anywhere", func(t *testing.T) {
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if strings.Join(got.Missing, ",") != AccessTokenField+","+SecretField {
			t.Fatalf("missing = %v", got.Missing)
		}
		if got.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("group_trigger_mode = %v", got.Values["group_trigger_mode"])
		}
	})
}

func TestRunSettingsAndFallbackKeys(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	v := rootViper(t, legacyConfig)
	run := RunSettingsFrom(v)
	if run.TaskTimeout.String() != "1m30s" || run.MaxConcurrency != 4 || run.ServerListen != "127.0.0.1:9000" ||
		run.WebhookListen != "127.0.0.1:19090" || run.WebhookPath != "/hooks/line" {
		t.Fatalf("run settings = %+v", run)
	}
	if got := RunSettingsFrom(nil); got != (RunSettings{}) {
		t.Fatalf("run settings without a config = %+v", got)
	}
	store := plugins.NewStore(t.TempDir())
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		t.Fatal(err)
	}
	if keys := FallbackKeys(v, store, p); strings.Join(keys, ",") != AccessTokenField+","+SecretField {
		t.Fatalf("fallback keys = %v", keys)
	}
	if keys := FallbackKeys(rootViper(t, ""), store, p); len(keys) != 0 {
		t.Fatalf("fallback keys without legacy settings = %v", keys)
	}
	if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{Secrets: map[string]string{AccessTokenField: "token-saved"}}); err != nil {
		t.Fatal(err)
	}
	if keys := FallbackKeys(v, store, p); strings.Join(keys, ",") != SecretField {
		t.Fatalf("fallback keys beside a saved token = %v", keys)
	}
}

// What a one-shot push uses when no LINE channel runs: the plugin's own token and address, then
// the legacy ones.
func TestSendCredentials(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	stateDir := t.TempDir()

	if token, base := SendCredentials(rootViper(t, ""), stateDir); token != "" || base != DefaultBaseURL {
		t.Fatalf("with nothing set = %q, %q", token, base)
	}
	v := rootViper(t, legacyConfig)
	if token, base := SendCredentials(v, stateDir); token != "token-file" || base != "https://line.example" {
		t.Fatalf("with the legacy keys = %q, %q", token, base)
	}
	if token, base := SendCredentials(v, ""); token != "token-file" || base != "https://line.example/" {
		t.Fatalf("without a state folder = %q, %q", token, base)
	}
	if token, base := OwnSendCredentials(stateDir); token != "" || base != "" {
		t.Fatalf("the plugin's own, with none saved = %q, %q", token, base)
	}

	if err := plugins.NewStore(stateDir).SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
		Values:  map[string]any{"base_url": "https://own.example"},
		Secrets: map[string]string{AccessTokenField: "token-saved"},
	}); err != nil {
		t.Fatal(err)
	}
	if token, base := SendCredentials(v, stateDir); token != "token-saved" || base != "https://own.example" {
		t.Fatalf("with the plugin's own = %q, %q", token, base)
	}
	if token, base := OwnSendCredentials(stateDir); token != "token-saved" || base != "https://own.example" {
		t.Fatalf("the plugin's own = %q, %q", token, base)
	}
}

// The legacy credentials are the built-in plugin's alone: a plugin somebody installed, under any
// name and whatever channel it declares, is given none of them.
func TestApplyLeavesOtherPluginsAlone(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	t.Setenv(AccessTokenEnv, "token-env")
	v := rootViper(t, legacyConfig)
	store := plugins.NewStore(t.TempDir())
	for _, p := range []*plugins.Plugin{
		nil,
		{Name: PluginName, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		{Name: "other", Builtin: true, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		{Name: PluginName, Builtin: true},
	} {
		values := map[string]any{}
		secrets, missing := Apply(v, store, p, values, nil, []string{AccessTokenField})
		if len(values) != 0 || len(secrets) != 0 || len(missing) != 1 {
			t.Fatalf("plugin %+v was given %v (secrets %v, missing %v)", p, values, secrets, missing)
		}
		if keys := FallbackKeys(v, store, p); len(keys) != 0 {
			t.Fatalf("plugin %+v has fallback keys %v", p, keys)
		}
	}
}
