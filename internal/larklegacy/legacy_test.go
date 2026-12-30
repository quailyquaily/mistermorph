package larklegacy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	// Every setting the legacy keys stand in for, in the plugin's order.
	if keys := FallbackKeys(v, store, p); strings.Join(keys, ",") != "app_id,app_secret,group_trigger_mode,allowed_chat_ids,base_url" {
		t.Fatalf("fallback keys = %v", keys)
	}
	// Without legacy settings only lark.base_url's registered default is left, and no credential.
	if keys := FallbackKeys(rootViper(t, ""), store, p); strings.Join(keys, ",") != "base_url" {
		t.Fatalf("fallback keys without legacy settings = %v", keys)
	}
	if keys := FallbackKeys(nil, store, p); len(keys) != 0 {
		t.Fatalf("fallback keys without a config = %v", keys)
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
		if got := ConfigFallback(store, p, v); got != nil {
			t.Fatalf("plugin %+v has a config fallback %v", p, got)
		}
	}
}

const migratedConfig = `
lark:
  app_id: cli_file
  app_secret: secret-file
  allowed_chat_ids: ["oc_1", "oc_2"]
  group_trigger_mode: talkative
  base_url: https://open.larksuite.com/open-apis
`

// consolePage is the Console's Plugins page for a state folder, wired to the legacy keys as
// cmd/mistermorph/consolecmd does it: what it lists for channel-lark, and a save from it.
type consolePage struct {
	t       *testing.T
	handler *plugins.HTTPHandler
}

func newConsolePage(t *testing.T, stateDir string, r ConfigReader) consolePage {
	t.Helper()
	return consolePage{t: t, handler: plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir: stateDir,
		LegacyConfigKeys: func(p *plugins.Plugin) []string {
			return FallbackKeys(r, plugins.NewStore(stateDir), p)
		},
		ConfigFallback: func(_ context.Context, store *plugins.Store, p *plugins.Plugin) map[string]any {
			return ConfigFallback(store, p, r)
		},
	})}
}

func (c consolePage) item(rec *httptest.ResponseRecorder) map[string]any {
	c.t.Helper()
	if rec.Code != http.StatusOK {
		c.t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	for _, secret := range []string{"secret-file", "secret-env", "secret-plugin"} {
		if strings.Contains(rec.Body.String(), secret) {
			c.t.Fatalf("the page shows the app secret: %s", rec.Body.String())
		}
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		c.t.Fatalf("list = %s: %v", rec.Body.String(), err)
	}
	for _, item := range body.Items {
		if item["name"] == PluginName {
			return item
		}
	}
	c.t.Fatalf("no %s in %s", PluginName, rec.Body.String())
	return nil
}

func (c consolePage) list() map[string]any {
	c.t.Helper()
	rec := httptest.NewRecorder()
	c.handler.Routes()["/settings/plugins"](rec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
	return c.item(rec)
}

func (c consolePage) save(values map[string]any) map[string]any {
	c.t.Helper()
	raw, err := json.Marshal(map[string]any{"name": PluginName, "values": values})
	if err != nil {
		c.t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	c.handler.Routes()["/settings/plugins/config"](rec, httptest.NewRequest(http.MethodPost, "/settings/plugins/config", strings.NewReader(string(raw))))
	return c.item(rec)
}

// shown are the non-secret settings the page shows for an item.
func shown(item map[string]any) map[string]any {
	config, _ := item["config"].(map[string]any)
	out := map[string]any{}
	for _, key := range []string{AppIDField, "group_trigger_mode", "allowed_chat_ids", "base_url"} {
		out[key] = config[key]
	}
	return out
}

func secretSet(item map[string]any) any {
	secrets, _ := item["config_secrets"].(map[string]any)
	status, _ := secrets[AppSecretField].(map[string]any)
	return status["configured"]
}

// A Lark that came over from the Go runtime runs on its lark.* keys, so the Console's page has to
// show those values and not the plugin's defaults: a reader who sees "strict" beside a channel
// that runs talkative cannot even save "strict", as the page finds nothing changed.
func TestConsoleShowsAndEditsTheLegacySettingsARunUses(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)

	// What the page shows is what a run is given, setting by setting.
	sameAsRun := func(t *testing.T, item map[string]any, v ConfigReader, store *plugins.Store) {
		t.Helper()
		run := resolve(t, v.(*viper.Viper), store)
		for key, value := range shown(item) {
			if value != run.Values[key] {
				t.Errorf("%s: the page shows %v, a run uses %v", key, value, run.Values[key])
			}
		}
	}

	t.Run("the legacy settings are shown when the plugin has saved none", func(t *testing.T) {
		stateDir := t.TempDir()
		v := rootViper(t, migratedConfig)
		item := newConsolePage(t, stateDir, v).list()
		want := map[string]any{
			AppIDField:           "cli_file",
			"group_trigger_mode": "talkative",
			"allowed_chat_ids":   "oc_1,oc_2",
			"base_url":           "https://open.larksuite.com/open-apis",
		}
		if got := shown(item); !reflect.DeepEqual(got, want) {
			t.Fatalf("the page shows %v, want %v", got, want)
		}
		if item["config_missing"] != nil || secretSet(item) != true {
			t.Fatalf("missing = %v, app secret set = %v", item["config_missing"], secretSet(item))
		}
		sameAsRun(t, item, v, plugins.NewStore(stateDir))
	})

	t.Run("the variables of the Go runtime count too", func(t *testing.T) {
		t.Setenv(AppIDEnv, "cli_env")
		t.Setenv(AppSecretEnv, "secret-env")
		stateDir := t.TempDir()
		v := rootViper(t, "")
		item := newConsolePage(t, stateDir, v).list()
		// A Lark on a legacy secret keeps the Go runtime's default group mode.
		if got := shown(item); got[AppIDField] != "cli_env" || got["group_trigger_mode"] != configdefaults.DefaultGroupTriggerMode {
			t.Fatalf("the page shows %v", got)
		}
		if item["config_missing"] != nil || secretSet(item) != true {
			t.Fatalf("missing = %v, app secret set = %v", item["config_missing"], secretSet(item))
		}
		sameAsRun(t, item, v, plugins.NewStore(stateDir))
	})

	t.Run("a change made on the page is saved and wins", func(t *testing.T) {
		stateDir := t.TempDir()
		v := rootViper(t, migratedConfig)
		page := newConsolePage(t, stateDir, v)
		store := plugins.NewStore(stateDir)
		if before := shown(page.list())["group_trigger_mode"]; before != "talkative" {
			t.Fatalf("group_trigger_mode before the change = %v", before)
		}

		// One setting changed: the others stay the legacy ones, shown and run.
		item := page.save(map[string]any{"group_trigger_mode": "strict"})
		want := map[string]any{
			AppIDField:           "cli_file",
			"group_trigger_mode": "strict",
			"allowed_chat_ids":   "oc_1,oc_2",
			"base_url":           "https://open.larksuite.com/open-apis",
		}
		if got := shown(item); !reflect.DeepEqual(got, want) {
			t.Fatalf("after the save the page shows %v, want %v", got, want)
		}
		sameAsRun(t, item, v, store)
		if run := resolve(t, v, store); run.Values["group_trigger_mode"] != "strict" {
			t.Fatalf("a run uses group_trigger_mode %v", run.Values["group_trigger_mode"])
		}

		// The whole form saved as it was shown changes nothing a run uses.
		shownNow := shown(item)
		item = page.save(shownNow)
		if got := shown(item); !reflect.DeepEqual(got, want) {
			t.Fatalf("after saving the form as shown the page shows %v, want %v", got, want)
		}
		sameAsRun(t, item, v, store)

		// And each of them can then be changed.
		item = page.save(map[string]any{"allowed_chat_ids": "oc_9", "base_url": DefaultBaseURL})
		want["allowed_chat_ids"], want["base_url"] = "oc_9", DefaultBaseURL
		if got := shown(item); !reflect.DeepEqual(got, want) {
			t.Fatalf("after the second save the page shows %v, want %v", got, want)
		}
		sameAsRun(t, item, v, store)
		if secretSet(item) != true || item["config_missing"] != nil {
			t.Fatalf("missing = %v, app secret set = %v", item["config_missing"], secretSet(item))
		}
	})

	t.Run("the plugin's saved settings are the ones shown", func(t *testing.T) {
		stateDir := t.TempDir()
		store := plugins.NewStore(stateDir)
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Values: map[string]any{
				AppIDField:           "cli_saved",
				"group_trigger_mode": "smart",
				"allowed_chat_ids":   "oc_7",
				"base_url":           DefaultBaseURL,
			},
			Secrets: map[string]string{AppSecretField: "secret-plugin"},
		}); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		v := rootViper(t, migratedConfig)
		item := newConsolePage(t, stateDir, v).list()
		want := map[string]any{
			AppIDField:           "cli_saved",
			"group_trigger_mode": "smart",
			"allowed_chat_ids":   "oc_7",
			"base_url":           DefaultBaseURL,
		}
		if got := shown(item); !reflect.DeepEqual(got, want) {
			t.Fatalf("the page shows %v, want %v", got, want)
		}
		if got := ConfigFallback(store, mustBuiltin(t, store), v); got != nil {
			t.Fatalf("ConfigFallback() = %v, want nothing for a plugin that saved everything", got)
		}
		sameAsRun(t, item, v, store)
	})

	t.Run("a plugin set up on its own keeps its own defaults", func(t *testing.T) {
		t.Setenv("LARK_APP_ID", "cli_plugin")
		t.Setenv("LARK_APP_SECRET", "secret-plugin")
		stateDir := t.TempDir()
		v := rootViper(t, "")
		item := newConsolePage(t, stateDir, v).list()
		if got := shown(item); got["group_trigger_mode"] != "strict" || got["base_url"] != DefaultBaseURL {
			t.Fatalf("the page shows %v", got)
		}
		sameAsRun(t, item, v, plugins.NewStore(stateDir))
	})

	t.Run("nothing set anywhere", func(t *testing.T) {
		stateDir := t.TempDir()
		v := rootViper(t, "")
		item := newConsolePage(t, stateDir, v).list()
		if !reflect.DeepEqual(item["config_missing"], []any{AppIDField, AppSecretField}) || secretSet(item) != false {
			t.Fatalf("missing = %v, app secret set = %v", item["config_missing"], secretSet(item))
		}
		if got := shown(item); got["group_trigger_mode"] != "strict" {
			t.Fatalf("the page shows %v", got)
		}
		sameAsRun(t, item, v, plugins.NewStore(stateDir))
	})
}

func mustBuiltin(t *testing.T, store *plugins.Store) *plugins.Plugin {
	t.Helper()
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
