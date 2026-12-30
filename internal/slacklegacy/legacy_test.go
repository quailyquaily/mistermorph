package slacklegacy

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
	for _, name := range []string{BotTokenEnv, AppTokenEnv, "SLACK_BOT_TOKEN", "SLACK_APP_TOKEN"} {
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
slack:
  bot_token: xoxb-file
  app_token: xapp-file
  allowed_team_ids: ["T1", " T2 "]
  allowed_channel_ids: ["C1"]
  group_trigger_mode: smart
  base_url: https://slack.example/api
  task_timeout: 90s
  max_concurrency: 4
  serve_listen: 127.0.0.1:9000
  addressing_confidence_threshold: 0.7
  addressing_interject_threshold: 0.8
  record_untriggered: false
`

// The order of a token's sources, under the program's own automatic environment, where
// GetString("slack.bot_token") already answers with MISTER_MORPH_SLACK_BOT_TOKEN: the plugin's own
// value (saved, or its SLACK_* variable), then the slack.* key of the config, then the
// MISTER_MORPH_SLACK_* variable.
func TestTokenPrecedenceUnderAutomaticEnv(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)

	t.Run("the environment variable alone", func(t *testing.T) {
		t.Setenv(BotTokenEnv, "xoxb-env")
		t.Setenv(AppTokenEnv, "xapp-env")
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if got.Values[BotTokenField] != "xoxb-env" || got.Values[AppTokenField] != "xapp-env" || len(got.Missing) != 0 {
			t.Fatalf("values = %v, missing = %v", got.Values, got.Missing)
		}
		if strings.Join(got.Secrets, ",") != "xoxb-env,xapp-env" && strings.Join(got.Secrets, ",") != "xapp-env,xoxb-env" {
			t.Fatalf("secrets to redact = %v", got.Secrets)
		}
	})

	t.Run("the config key comes before the environment variable", func(t *testing.T) {
		t.Setenv(BotTokenEnv, "xoxb-env")
		t.Setenv(AppTokenEnv, "xapp-env")
		v := rootViper(t, legacyConfig)
		// What makes the order worth a test: viper itself answers with the variable.
		if v.GetString("slack.bot_token") != "xoxb-env" {
			t.Fatalf("viper = %q; the automatic environment is not in play", v.GetString("slack.bot_token"))
		}
		got := resolve(t, v, plugins.NewStore(t.TempDir()))
		if got.Values[BotTokenField] != "xoxb-file" || got.Values[AppTokenField] != "xapp-file" {
			t.Fatalf("values = %v, want the config's tokens", got.Values)
		}
		// A Slack still set up the old way keeps its old group mode.
		if got.Values["group_trigger_mode"] != "smart" {
			t.Fatalf("group_trigger_mode = %v, want the config's", got.Values["group_trigger_mode"])
		}
		if BotToken(v) != "xoxb-file" || AppToken(v) != "xapp-file" {
			t.Fatalf("BotToken = %q, AppToken = %q", BotToken(v), AppToken(v))
		}
	})

	t.Run("a value set on the config comes before the environment variable", func(t *testing.T) {
		t.Setenv(BotTokenEnv, "xoxb-env")
		v := rootViper(t, "")
		v.Set("slack.bot_token", "xoxb-set")
		if BotToken(v) != "xoxb-set" {
			t.Fatalf("BotToken = %q", BotToken(v))
		}
	})

	t.Run("the plugin's variable comes before both", func(t *testing.T) {
		t.Setenv(BotTokenEnv, "xoxb-env")
		t.Setenv("SLACK_BOT_TOKEN", "xoxb-plugin-env")
		got := resolve(t, rootViper(t, legacyConfig), plugins.NewStore(t.TempDir()))
		if got.Values[BotTokenField] != "xoxb-plugin-env" || got.Values[AppTokenField] != "xapp-file" {
			t.Fatalf("values = %v", got.Values)
		}
		// Explicitly set legacy slack.group_trigger_mode ("smart" in legacyConfig) still applies
		// when the plugin supplies bot_token without setting its own group_trigger_mode.
		if got.Values["group_trigger_mode"] != "smart" {
			t.Fatalf("group_trigger_mode = %v, want explicit legacy smart", got.Values["group_trigger_mode"])
		}
	})

	t.Run("explicit legacy talkative mode applies with plugin bot token while unconfigured mode uses plugin default", func(t *testing.T) {
		t.Setenv("SLACK_BOT_TOKEN", "xoxb-plugin-env")
		t.Setenv("SLACK_APP_TOKEN", "xapp-plugin-env")

		gotUnset := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if gotUnset.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("unconfigured legacy group_trigger_mode = %v, want plugin default strict", gotUnset.Values["group_trigger_mode"])
		}

		gotExplicit := resolve(t, rootViper(t, "slack:\n  group_trigger_mode: talkative\n"), plugins.NewStore(t.TempDir()))
		if gotExplicit.Values["group_trigger_mode"] != "talkative" {
			t.Fatalf("explicit legacy talkative = %v, want talkative", gotExplicit.Values["group_trigger_mode"])
		}

		store := plugins.NewStore(t.TempDir())
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Values: map[string]any{"group_trigger_mode": "strict"},
		}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		gotPluginMode := resolve(t, rootViper(t, "slack:\n  group_trigger_mode: smart\n"), store)
		if gotPluginMode.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("plugin own group_trigger_mode = %v, want strict", gotPluginMode.Values["group_trigger_mode"])
		}
	})

	t.Run("the plugin's saved settings come before both", func(t *testing.T) {
		t.Setenv(BotTokenEnv, "xoxb-env")
		t.Setenv(AppTokenEnv, "xapp-env")
		store := plugins.NewStore(t.TempDir())
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Values:  map[string]any{"allowed_channel_ids": "C9", "group_trigger_mode": "talkative"},
			Secrets: map[string]string{BotTokenField: "xoxb-saved"},
		}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		got := resolve(t, rootViper(t, legacyConfig), store)
		want := map[string]any{
			BotTokenField:         "xoxb-saved",
			AppTokenField:         "xapp-file",
			"allowed_channel_ids": "C9",
			"allowed_team_ids":    "T1,T2",
			"group_trigger_mode":  "talkative",
			"base_url":            "https://slack.example/api",
		}
		for key, value := range want {
			if got.Values[key] != value {
				t.Errorf("%s = %v, want %v", key, got.Values[key], value)
			}
		}
	})

	t.Run("ReadExpandedConfig preserves config key precedence over MISTER_MORPH_SLACK_* env", func(t *testing.T) {
		t.Setenv(BotTokenEnv, "xoxb-env")
		t.Setenv(AppTokenEnv, "xapp-env")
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
		if got.Values[BotTokenField] != "xoxb-file" || got.Values[AppTokenField] != "xapp-file" {
			t.Fatalf("values = %v, want config file tokens over MISTER_MORPH_SLACK_* env", got.Values)
		}
	})

	t.Run("nothing anywhere", func(t *testing.T) {
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if strings.Join(got.Missing, ",") != "bot_token,app_token" {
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
		run.AddressingConfidenceThreshold != 0.7 || run.AddressingInterjectThreshold != 0.8 || run.RecordUntriggered {
		t.Fatalf("run settings = %+v", run)
	}
	store := plugins.NewStore(t.TempDir())
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		t.Fatal(err)
	}
	if keys := FallbackKeys(v, store, p); strings.Join(keys, ",") != "bot_token,app_token" {
		t.Fatalf("fallback keys = %v", keys)
	}
	if keys := FallbackKeys(rootViper(t, ""), store, p); len(keys) != 0 {
		t.Fatalf("fallback keys without legacy settings = %v", keys)
	}
}

// The legacy tokens are the built-in plugin's alone: a plugin somebody installed, under any name
// and whatever channel it declares, is given none of them.
func TestApplyLeavesOtherPluginsAlone(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	t.Setenv(BotTokenEnv, "xoxb-env")
	v := rootViper(t, legacyConfig)
	store := plugins.NewStore(t.TempDir())
	for _, p := range []*plugins.Plugin{
		nil,
		{Name: PluginName, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		{Name: "other", Builtin: true, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		{Name: PluginName, Builtin: true},
	} {
		values := map[string]any{}
		secrets, missing := Apply(v, store, p, values, nil, []string{"bot_token"})
		if len(values) != 0 || len(secrets) != 0 || len(missing) != 1 {
			t.Fatalf("plugin %+v was given %v (secrets %v, missing %v)", p, values, secrets, missing)
		}
		if keys := FallbackKeys(v, store, p); len(keys) != 0 {
			t.Fatalf("plugin %+v has fallback keys %v", p, keys)
		}
	}
}
