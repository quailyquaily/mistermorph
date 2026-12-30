package telegramlegacy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/viper"
)

// clearTokenEnv keeps the bot tokens of the person running the tests out of them.
func clearTokenEnv(t *testing.T) {
	t.Helper()
	t.Setenv(envBotToken, "")
	t.Setenv(envBotTokenLegacy, "")
}

func telegramStore(t *testing.T) (*plugins.Store, *plugins.Plugin, string) {
	t.Helper()
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	p, err := LoadPlugin(store)
	if err != nil {
		t.Fatalf("LoadPlugin() error = %v", err)
	}
	if !IsPlugin(p) {
		t.Fatalf("LoadPlugin() = %q serving %+v", p.Name, p.Channel)
	}
	return store, p, stateDir
}

func legacyReader(values map[string]any) *viper.Viper {
	v := viper.New()
	for key, value := range values {
		v.Set(key, value)
	}
	return v
}

func TestResolveRuntimeConfigFallsBackToLegacyKeys(t *testing.T) {
	clearTokenEnv(t)
	ctx := context.Background()
	store, p, stateDir := telegramStore(t)
	legacy := legacyReader(map[string]any{
		"telegram.bot_token":          " legacy-token ",
		"telegram.allowed_chat_ids":   []string{"1", "-1002"},
		"telegram.group_trigger_mode": "Smart",
		"telegram.poll_timeout":       "45s",
		"telegram.base_url":           "http://127.0.0.1:9",
	})

	t.Run("a bot set up with the telegram keys runs unchanged", func(t *testing.T) {
		values, secrets, missing, err := ResolveRuntimeConfig(ctx, store, p, legacy)
		if err != nil {
			t.Fatalf("ResolveRuntimeConfig() error = %v", err)
		}
		if len(missing) != 0 {
			t.Fatalf("missing = %v, want the legacy token to count", missing)
		}
		if !reflect.DeepEqual(secrets, []string{"legacy-token"}) {
			t.Fatalf("secrets = %v", secrets)
		}
		want := map[string]any{
			"bot_token":            "legacy-token",
			"allowed_chat_ids":     "1,-1002",
			"group_trigger_mode":   "smart",
			"poll_timeout_seconds": 45,
			"base_url":             "http://127.0.0.1:9",
		}
		for key, value := range want {
			if !reflect.DeepEqual(values[key], value) {
				t.Errorf("values[%q] = %#v, want %#v", key, values[key], value)
			}
		}
	})

	t.Run("without any setting the plugin's defaults hold and the token is missing", func(t *testing.T) {
		values, secrets, missing, err := ResolveRuntimeConfig(ctx, store, p, viper.New())
		if err != nil {
			t.Fatalf("ResolveRuntimeConfig() error = %v", err)
		}
		if !reflect.DeepEqual(missing, []string{"bot_token"}) || len(secrets) != 0 {
			t.Fatalf("missing = %v, secrets = %v", missing, secrets)
		}
		if values["group_trigger_mode"] != "strict" {
			t.Fatalf("group_trigger_mode = %#v, want the plugin's default", values["group_trigger_mode"])
		}
		if _, set := values["allowed_chat_ids"]; set {
			t.Fatalf("allowed_chat_ids = %#v, want unset", values["allowed_chat_ids"])
		}
	})

	t.Run("an unreadable legacy mode and an out-of-range timeout", func(t *testing.T) {
		values, _, _, err := ResolveRuntimeConfig(ctx, store, p, legacyReader(map[string]any{
			"telegram.group_trigger_mode": "loud",
			"telegram.poll_timeout":       "10m",
		}))
		if err != nil {
			t.Fatal(err)
		}
		if values["group_trigger_mode"] != "strict" || values["poll_timeout_seconds"] != 60 {
			t.Fatalf("mode/timeout = %#v/%#v, want strict/60", values["group_trigger_mode"], values["poll_timeout_seconds"])
		}
	})

	t.Run("what is saved in the plugin comes first", func(t *testing.T) {
		if err := store.SetConfig(ctx, PluginName, plugins.ConfigUpdate{
			Values:  map[string]any{"group_trigger_mode": "talkative"},
			Secrets: map[string]string{"bot_token": "plugin-token"},
		}); err != nil {
			t.Fatalf("SetConfig() error = %v", err)
		}
		values, secrets, missing, err := ResolveRuntimeConfig(ctx, store, p, legacy)
		if err != nil || len(missing) != 0 {
			t.Fatalf("ResolveRuntimeConfig() = missing %v, err %v", missing, err)
		}
		if values["bot_token"] != "plugin-token" || values["group_trigger_mode"] != "talkative" {
			t.Fatalf("plugin's own settings lost: %#v", values)
		}
		// The settings the plugin does not have saved still come from the keys.
		if values["allowed_chat_ids"] != "1,-1002" || values["poll_timeout_seconds"] != 45 {
			t.Fatalf("legacy settings not filled in: %#v", values)
		}
		if !reflect.DeepEqual(secrets, []string{"plugin-token"}) {
			t.Fatalf("secrets = %v", secrets)
		}

		token, baseURL := Credentials(ctx, legacyReader(map[string]any{
			"file_state_dir":     stateDir,
			"telegram.bot_token": "legacy-token",
		}))
		if token != "plugin-token" || baseURL != DefaultBaseURL {
			t.Fatalf("Credentials() = %q, %q", token, baseURL)
		}
	})
}

func TestBotTokenOrder(t *testing.T) {
	ctx := context.Background()
	store, p, stateDir := telegramStore(t)
	resolve := func(r Reader) string {
		t.Helper()
		values, _, _, err := ResolveRuntimeConfig(ctx, store, p, r)
		if err != nil {
			t.Fatal(err)
		}
		token, _ := values["bot_token"].(string)
		// A caller without the plugin (contacts_send from `morph run`) reads the same token.
		if direct, _ := Credentials(ctx, legacyWith(r, stateDir)); direct != token {
			t.Fatalf("Credentials() = %q, ResolveRuntimeConfig() = %q", direct, token)
		}
		return token
	}

	t.Setenv(envBotToken, "env-token")
	t.Setenv(envBotTokenLegacy, "bare-env-token")
	if got := resolve(legacyReader(map[string]any{"telegram.bot_token": "key-token"})); got != "key-token" {
		t.Fatalf("with the key set, token = %q", got)
	}
	if got := resolve(viper.New()); got != "env-token" {
		t.Fatalf("with both variables, token = %q, want MISTER_MORPH_TELEGRAM_BOT_TOKEN's", got)
	}
	t.Setenv(envBotToken, "")
	if got := resolve(viper.New()); got != "bare-env-token" {
		t.Fatalf("with TELEGRAM_BOT_TOKEN alone, token = %q", got)
	}
	t.Setenv(envBotTokenLegacy, "")
	if got := resolve(nil); got != "" {
		t.Fatalf("with nothing set, token = %q", got)
	}
}

// envReader is a config reader set up as the CLI's and the Console's are: it reads
// MISTER_MORPH_* by itself, and config is what its config file says.
func envReader(t *testing.T, config string) *viper.Viper {
	t.Helper()
	v := viper.New()
	v.SetEnvPrefix("MISTER_MORPH")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	v.AutomaticEnv()
	if config != "" {
		v.SetConfigType("yaml")
		if err := v.ReadConfig(strings.NewReader(config)); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

// The config reader of a real run puts MISTER_MORPH_TELEGRAM_BOT_TOKEN before the config's
// telegram.bot_token; the token is read in the documented order all the same.
func TestBotTokenOrderWithAReaderThatReadsTheEnvironment(t *testing.T) {
	ctx := context.Background()
	store, p, stateDir := telegramStore(t)
	resolve := func(r Reader) string {
		t.Helper()
		values, _, _, err := ResolveRuntimeConfig(ctx, store, p, r)
		if err != nil {
			t.Fatal(err)
		}
		token, _ := values["bot_token"].(string)
		if direct, _ := Credentials(ctx, layeredWith(r.(*viper.Viper), stateDir)); direct != token {
			t.Fatalf("Credentials() = %q, ResolveRuntimeConfig() = %q", direct, token)
		}
		// What the settings page lists as set from elsewhere is the same, until the plugin has its own.
		if listed, _ := ConfigFallback(ctx, store, p, r)["bot_token"].(string); listed != token && token != "plugin-token" {
			t.Fatalf("ConfigFallback() = %q, ResolveRuntimeConfig() = %q", listed, token)
		}
		return token
	}
	const withToken = "telegram:\n  bot_token: \" file-token \"\n  base_url: http://127.0.0.1:9\n"

	t.Setenv(envBotToken, "env-token")
	t.Setenv(envBotTokenLegacy, "bare-env-token")
	if got := envReader(t, withToken).GetString("telegram.bot_token"); got != "env-token" {
		t.Fatalf("the reader gives %q: it no longer puts the variable first, and this test shows nothing", got)
	}
	if got := resolve(envReader(t, withToken)); got != "file-token" {
		t.Fatalf("config and variable both set: token = %q, want the config's", got)
	}
	if got := resolve(envReader(t, "telegram:\n  base_url: http://127.0.0.1:9\n")); got != "env-token" {
		t.Fatalf("no token in the config: token = %q, want MISTER_MORPH_TELEGRAM_BOT_TOKEN's", got)
	}
	if got := resolve(envReader(t, "")); got != "env-token" {
		t.Fatalf("no config: token = %q, want MISTER_MORPH_TELEGRAM_BOT_TOKEN's", got)
	}
	t.Setenv(envBotToken, "file-token")
	if got := resolve(envReader(t, withToken)); got != "file-token" {
		t.Fatalf("config and variable agree: token = %q", got)
	}
	t.Setenv(envBotToken, "")
	if got := resolve(envReader(t, withToken)); got != "file-token" {
		t.Fatalf("config alone: token = %q", got)
	}
	if got := resolve(envReader(t, "")); got != "bare-env-token" {
		t.Fatalf("TELEGRAM_BOT_TOKEN alone: token = %q", got)
	}

	// A saved plugin setting comes before all of them.
	t.Setenv(envBotToken, "env-token")
	if err := store.SetConfig(ctx, PluginName, plugins.ConfigUpdate{Secrets: map[string]string{"bot_token": "plugin-token"}}); err != nil {
		t.Fatal(err)
	}
	if got := resolve(envReader(t, withToken)); got != "plugin-token" {
		t.Fatalf("plugin setting saved: token = %q", got)
	}
}

// stateDirReader is a viper reader that also names the state folder.
type stateDirReader struct {
	*viper.Viper
	stateDir string
}

func (r stateDirReader) GetString(key string) string {
	if key == "file_state_dir" {
		return r.stateDir
	}
	return r.Viper.GetString(key)
}

func layeredWith(v *viper.Viper, stateDir string) Reader { return stateDirReader{v, stateDir} }

type readerFunc func(string) string

func (f readerFunc) GetString(key string) string { return f(key) }

// legacyWith is r, also naming the state folder.
func legacyWith(r Reader, stateDir string) Reader {
	return readerFunc(func(key string) string {
		if key == "file_state_dir" {
			return stateDir
		}
		if r == nil || reflect.ValueOf(r).IsNil() {
			return ""
		}
		return r.GetString(key)
	})
}

func TestCredentialsWithoutThePlugin(t *testing.T) {
	clearTokenEnv(t)
	ctx := context.Background()
	// No state folder is named: nothing is read from the disk, and the keys decide.
	token, baseURL := Credentials(ctx, readerFunc(func(key string) string {
		return map[string]string{"telegram.bot_token": "key-token", "telegram.base_url": "http://127.0.0.1:9/"}[key]
	}))
	if token != "key-token" || baseURL != "http://127.0.0.1:9" {
		t.Fatalf("Credentials() = %q, %q", token, baseURL)
	}
	if token, baseURL := Credentials(ctx, nil); token != "" || baseURL != DefaultBaseURL {
		t.Fatalf("Credentials(nil) = %q, %q", token, baseURL)
	}
}

func TestLegacyConfigAndRunSettings(t *testing.T) {
	clearTokenEnv(t)
	if got := LegacyConfig(viper.New()); len(got) != 0 {
		t.Fatalf("LegacyConfig() with nothing set = %#v", got)
	}
	// A reader that only reads strings: a list is one string, and a duration is parsed.
	got := LegacyConfig(readerFunc(func(key string) string {
		return map[string]string{"telegram.allowed_chat_ids": "1, 2;3", "telegram.poll_timeout": "20s"}[key]
	}))
	if got["allowed_chat_ids"] != "1,2,3" || got["poll_timeout_seconds"] != 20 {
		t.Fatalf("LegacyConfig() = %#v", got)
	}

	settings := RunSettingsFromReader(legacyReader(map[string]any{
		"telegram.task_timeout":                    "90s",
		"telegram.max_concurrency":                 3,
		"telegram.addressing_confidence_threshold": 0.7,
		"telegram.addressing_interject_threshold":  0.8,
		"telegram.record_untriggered":              true,
		"telegram.serve_listen":                    " 127.0.0.1:8787 ",
	}))
	want := RunSettings{TaskTimeout: 90 * time.Second, MaxConcurrency: 3, AddressingConfidenceThreshold: 0.7, AddressingInterjectThreshold: 0.8, RecordUntriggered: true, ServerListen: "127.0.0.1:8787"}
	if settings != want {
		t.Fatalf("RunSettingsFromReader() = %+v, want %+v", settings, want)
	}
	if got := RunSettingsFromReader(nil); got != (RunSettings{}) {
		t.Fatalf("RunSettingsFromReader(nil) = %+v", got)
	}
}

func TestLoadPluginRefusesADisabledPlugin(t *testing.T) {
	store, _, _ := telegramStore(t)
	if err := store.SetEnabled(PluginName, false); err != nil {
		t.Fatalf("SetEnabled() error = %v", err)
	}
	if _, err := LoadPlugin(store); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("LoadPlugin() of a disabled plugin = %v", err)
	}
}

// The Console lists the plugin's settings from GET /settings/plugins. A bot that still has its
// token in telegram.bot_token is running, so the page must not call the token missing.
func TestConfigFallbackListsLegacySettingsAsSet(t *testing.T) {
	clearTokenEnv(t)
	ctx := context.Background()
	store, p, stateDir := telegramStore(t)
	legacy := legacyReader(map[string]any{
		"telegram.bot_token":        "legacy-token",
		"telegram.allowed_chat_ids": []string{"1", "-1002"},
	})

	view := func(t *testing.T, r Reader) map[string]any {
		t.Helper()
		handler := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
			StateDir: stateDir,
			ConfigFallback: func(ctx context.Context, store *plugins.Store, p *plugins.Plugin) map[string]any {
				return ConfigFallback(ctx, store, p, r)
			},
		})
		rec := httptest.NewRecorder()
		handler.Routes()["/settings/plugins"](rec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
		if strings.Contains(rec.Body.String(), "legacy-token") {
			t.Fatalf("the list shows the bot token: %s", rec.Body.String())
		}
		var body struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("list = %s: %v", rec.Body.String(), err)
		}
		for _, item := range body.Items {
			if item["name"] == PluginName {
				return item
			}
		}
		t.Fatalf("no %s in %s", PluginName, rec.Body.String())
		return nil
	}
	tokenSet := func(item map[string]any) any {
		secrets, _ := item["config_secrets"].(map[string]any)
		status, _ := secrets["bot_token"].(map[string]any)
		return status["configured"]
	}

	t.Run("nothing set anywhere", func(t *testing.T) {
		item := view(t, legacyReader(nil))
		if !reflect.DeepEqual(item["config_missing"], []any{"bot_token"}) || tokenSet(item) != false {
			t.Fatalf("missing = %v, token set = %v", item["config_missing"], tokenSet(item))
		}
	})
	t.Run("the legacy keys count as set", func(t *testing.T) {
		item := view(t, legacy)
		if item["config_missing"] != nil || tokenSet(item) != true {
			t.Fatalf("missing = %v, token set = %v", item["config_missing"], tokenSet(item))
		}
		config, _ := item["config"].(map[string]any)
		if config["allowed_chat_ids"] != "1,-1002" {
			t.Fatalf("config = %v", config)
		}
	})
	t.Run("a saved setting is the one shown", func(t *testing.T) {
		if err := store.SetConfig(ctx, PluginName, plugins.ConfigUpdate{Values: map[string]any{"allowed_chat_ids": "7"}}); err != nil {
			t.Fatalf("SetConfig() error = %v", err)
		}
		config, _ := view(t, legacy)["config"].(map[string]any)
		if config["allowed_chat_ids"] != "7" {
			t.Fatalf("config = %v", config)
		}
	})
	t.Run("another plugin gets nothing", func(t *testing.T) {
		other := *p
		other.Name = "channel-other"
		if got := ConfigFallback(ctx, store, &other, legacy); got != nil {
			t.Fatalf("ConfigFallback() = %v", got)
		}
	})
}
