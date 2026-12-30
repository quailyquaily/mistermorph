package mixinlegacy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/viper"
)

const (
	testKey      = "4242424242424242424242424242424242424242424242424242424242424242"
	testKeystore = `{"app_id":"773e5e77-4107-45c2-b648-8fc722ed77f5","session_id":"a34c07a9-755d-4b54-94c5-e45e9a2dd43e","session_private_key":"` + testKey + `"}`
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
	for _, name := range []string{KeystoreFileEnv, KeystoreJSONEnv, "MIXIN_KEYSTORE_JSON", "MISTER_MORPH_MIXIN_ALLOWED_CONVERSATION_IDS", "MISTER_MORPH_MIXIN_GROUP_TRIGGER_MODE"} {
		t.Setenv(name, "")
	}
}

func writeKeystore(t *testing.T, dir, name string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(testKeystore+"\n"), mode); err != nil {
		t.Fatal(err)
	}
	// Whatever the umask is.
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func resolve(t *testing.T, v *viper.Viper, store *plugins.Store) Resolved {
	t.Helper()
	resolved, err := Resolve(v, store)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	return resolved
}

// The keystore file the Go runtime was given runs the plugin: a relative path is taken from the
// folder of the config file, and the allowlist comes with it.
func TestKeystoreFileOfTheGoRuntime(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	dir := t.TempDir()
	writeKeystore(t, dir, "credentials/mixin.json", 0o600)

	v := rootViper(t, "mixin:\n  keystore_file: credentials/mixin.json\n  allowed_conversation_ids: [\"conversation-a\", \" conversation-b \"]\n  task_timeout: 90s\n  max_concurrency: 3\n  serve_listen: 127.0.0.1:9000\n")
	v.Set("config", filepath.Join(dir, "config.yaml"))
	if got := KeystoreFile(v); got != filepath.Join(dir, "credentials", "mixin.json") {
		t.Fatalf("KeystoreFile = %q", got)
	}
	got := resolve(t, v, plugins.NewStore(t.TempDir()))
	if got.Values[KeystoreField] != testKeystore || got.Values[AllowedConversationsField] != "conversation-a,conversation-b" || len(got.Missing) != 0 {
		t.Fatalf("values = %v, missing = %v", got.Values, got.Missing)
	}
	// The whole keystore and the private key inside it are kept out of the logs.
	if !slices.Contains(got.Secrets, testKeystore) || !slices.Contains(got.Secrets, testKey) {
		t.Fatalf("secrets to redact do not cover the keystore: %d entries", len(got.Secrets))
	}
	if run := RunSettingsFrom(v); run.TaskTimeout != 90*time.Second || run.MaxConcurrency != 3 || run.ServerListen != "127.0.0.1:9000" {
		t.Fatalf("run settings = %+v", run)
	}
	if settings := SettingsFrom(v); settings.Values[KeystoreField] != testKeystore || settings.Run.MaxConcurrency != 3 {
		t.Fatalf("settings = %+v", settings.Run)
	}

	t.Run("from the environment", func(t *testing.T) {
		t.Setenv(KeystoreFileEnv, filepath.Join(dir, "credentials", "mixin.json"))
		got := resolve(t, rootViper(t, ""), plugins.NewStore(t.TempDir()))
		if got.Values[KeystoreField] != testKeystore || len(got.Missing) != 0 {
			t.Fatalf("values = %v, missing = %v", got.Values, got.Missing)
		}
		// A reader that does not answer with the environment (a snapshot of the settings) finds it too.
		if keystore, err := Keystore(viper.New()); err != nil || keystore != testKeystore {
			t.Fatalf("Keystore(plain reader) = %q, %v", keystore, err)
		}
	})

	t.Run("the keystore itself in a variable comes before the file", func(t *testing.T) {
		other := strings.Replace(testKeystore, "a34c07a9", "b34c07a9", 1)
		t.Setenv(KeystoreJSONEnv, other)
		if got := resolve(t, v, plugins.NewStore(t.TempDir())); got.Values[KeystoreField] != other {
			t.Fatalf("keystore = %v", got.Values[KeystoreField])
		}
	})
}

// The plugin's own settings come first, each on its own: a saved keystore is not replaced by the
// file, and a saved allowlist not by the config's.
func TestOwnSettingsComeFirst(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	dir := t.TempDir()
	path := writeKeystore(t, dir, "mixin.json", 0o600)
	v := rootViper(t, "mixin:\n  keystore_file: "+path+"\n  allowed_conversation_ids: [\"conversation-a\"]\n")

	saved := strings.Replace(testKeystore, "a34c07a9", "c34c07a9", 1)
	store := plugins.NewStore(t.TempDir())
	if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
		Values:  map[string]any{"group_trigger_mode": "smart"},
		Secrets: map[string]string{KeystoreField: saved},
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	got := resolve(t, v, store)
	if got.Values[KeystoreField] != saved || got.Values["group_trigger_mode"] != "smart" || got.Values[AllowedConversationsField] != "conversation-a" {
		t.Fatalf("values = %v", got.Values)
	}
	if !slices.Contains(got.Secrets, testKey) {
		t.Fatal("the private key inside a saved keystore is not redacted")
	}
	// A settings page is shown what the legacy keys still give, the keystore not among them now.
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		t.Fatal(err)
	}
	fallback := ConfigFallback(store, p, v)
	if _, has := fallback[KeystoreField]; has || fallback[AllowedConversationsField] != "conversation-a" {
		t.Fatalf("fallback = %v", fallback)
	}

	t.Run("the plugin's own variable", func(t *testing.T) {
		fromEnv := strings.Replace(testKeystore, "a34c07a9", "d34c07a9", 1)
		t.Setenv("MIXIN_KEYSTORE_JSON", fromEnv)
		if got := resolve(t, v, plugins.NewStore(t.TempDir())); got.Values[KeystoreField] != fromEnv {
			t.Fatalf("keystore = %v, want the one in MIXIN_KEYSTORE_JSON", got.Values[KeystoreField])
		}
	})
}

// What a settings page shows of a Mixin still set up the old way: every setting the legacy keys
// give, not the keystore alone.
func TestConfigFallbackGivesEveryLegacySetting(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	path := writeKeystore(t, t.TempDir(), "mixin.json", 0o600)
	v := rootViper(t, "mixin:\n  keystore_file: "+path+"\n  allowed_conversation_ids: [\"conversation-a\", \"conversation-b\"]\n  group_trigger_mode: Talkative\n  api_base_url: https://api.example\n  blaze_url: wss://blaze.example/\n  owner_user_ids: \"7000123\"\n")
	store := plugins.NewStore(t.TempDir())
	p, err := store.LoadBuiltin(PluginName)
	if err != nil {
		t.Fatal(err)
	}
	got := ConfigFallback(store, p, v)
	want := map[string]any{
		KeystoreField:             testKeystore,
		AllowedConversationsField: "conversation-a,conversation-b",
		"group_trigger_mode":      "talkative",
		"api_base_url":            "https://api.example",
		"blaze_url":               "wss://blaze.example/",
		"owner_user_ids":          "7000123",
	}
	if len(got) != len(want) {
		t.Fatalf("fallback = %v", got)
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("fallback[%s] = %v, want %v", key, got[key], value)
		}
	}
	if ConfigFallback(store, &plugins.Plugin{Name: "other"}, v) != nil {
		t.Fatal("another plugin was given Mixin's legacy settings")
	}
	if ConfigFallback(store, p, rootViper(t, "mixin:\n  group_trigger_mode: loud\n")) != nil {
		t.Fatal("an unknown group trigger mode was passed on")
	}
}

// A keystore file that cannot be used gives no keystore, and Problem says why.
func TestUnusableKeystoreFile(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	dir := t.TempDir()
	for _, tc := range []struct {
		name  string
		path  func() string
		want  string
		posix bool
	}{
		{name: "missing", path: func() string { return filepath.Join(dir, "none.json") }, want: "open mixin keystore"},
		{name: "readable by others", path: func() string { return writeKeystore(t, dir, "open.json", 0o644) }, want: "permissions", posix: true},
		{name: "not a keystore", path: func() string {
			path := filepath.Join(dir, "bad.json")
			if err := os.WriteFile(path, []byte(`{"app_id":"x"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		}, want: "parse mixin keystore"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.posix && runtime.GOOS == "windows" {
				t.Skip("file permissions are not checked on Windows")
			}
			v := rootViper(t, "")
			v.Set("mixin.keystore_file", tc.path())
			if err := Problem(v); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Problem = %v, want containing %q", err, tc.want)
			}
			got := resolve(t, v, plugins.NewStore(t.TempDir()))
			if len(got.Missing) != 1 || got.Missing[0] != KeystoreField {
				t.Fatalf("missing = %v, want the keystore", got.Missing)
			}
		})
	}
	if err := Problem(rootViper(t, "")); err != nil {
		t.Fatalf("Problem with nothing set = %v", err)
	}
}

// A one-shot send without a running channel uses the plugin's own keystore, then the legacy one.
func TestSendCredentials(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	path := writeKeystore(t, t.TempDir(), "mixin.json", 0o600)
	v := rootViper(t, "mixin:\n  keystore_file: "+path+"\n")
	stateDir := t.TempDir()
	if keystore, apiBase := SendCredentials(v, stateDir); keystore != testKeystore || apiBase != "https://api.mixin.one" {
		t.Fatalf("legacy send credentials = %q, %q", keystore, apiBase)
	}
	if keystore, _ := SendCredentials(nil, stateDir); keystore != "" {
		t.Fatalf("send credentials with nothing configured = %q", keystore)
	}
	saved := strings.Replace(testKeystore, "a34c07a9", "e34c07a9", 1)
	if err := plugins.NewStore(stateDir).SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
		Values:  map[string]any{"api_base_url": "https://api.example"},
		Secrets: map[string]string{KeystoreField: saved},
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	if keystore, apiBase := SendCredentials(v, stateDir); keystore != saved || apiBase != "https://api.example" {
		t.Fatalf("own send credentials = %q, %q", keystore, apiBase)
	}
	if keystore, _ := SendCredentials(nil, stateDir); keystore != saved {
		t.Fatalf("own send credentials without a reader = %q", keystore)
	}
}

func TestRedactSecrets(t *testing.T) {
	pretty := "{\n  \"app_id\": \"a\",\n  \"private_key\" : \"" + testKey + "\",\n  \"spend_private_key\": \"spend-secret\"\n}"
	got := RedactSecrets(pretty)
	if !slices.Contains(got, pretty) || !slices.Contains(got, testKey) || !slices.Contains(got, "spend-secret") {
		t.Fatalf("RedactSecrets = %d entries", len(got))
	}
	if RedactSecrets("  ") != nil {
		t.Fatal("an empty keystore gave secrets")
	}
}

// The settings page of a Mixin still set up the old way (plugins.HTTPHandlerOptions.ConfigFallback,
// as the Console and the runtime API wire it): the allowlist and the group mode are shown with
// their legacy values, the keystore is listed as set, and nothing of it is in the answer.
func TestSettingsPageShowsLegacyValues(t *testing.T) {
	plugins.BuiltinsForTest(t)
	clearEnv(t)
	path := writeKeystore(t, t.TempDir(), "mixin.json", 0o600)
	v := rootViper(t, "mixin:\n  keystore_file: "+path+"\n  allowed_conversation_ids: [\"conversation-a\", \"conversation-b\"]\n  group_trigger_mode: smart\n")
	handler := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir: t.TempDir(),
		ConfigFallback: func(_ context.Context, store *plugins.Store, p *plugins.Plugin) map[string]any {
			return ConfigFallback(store, p, v)
		},
	})
	rec := httptest.NewRecorder()
	handler.List(rec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
	var listed struct {
		Items []plugins.View `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("List JSON: %v", err)
	}
	var view *plugins.View
	for i := range listed.Items {
		if listed.Items[i].Name == PluginName {
			view = &listed.Items[i]
		}
	}
	if view == nil || !view.Builtin {
		t.Fatalf("the built-in %s is not listed", PluginName)
	}
	if view.Config[AllowedConversationsField] != "conversation-a,conversation-b" || view.Config["group_trigger_mode"] != "smart" {
		t.Fatalf("config shown = %v", view.Config)
	}
	if status := view.ConfigSecrets[KeystoreField]; !status.Configured {
		t.Fatalf("keystore status = %+v", status)
	}
	if len(view.ConfigMissing) != 0 {
		t.Fatalf("missing = %v", view.ConfigMissing)
	}
	if _, shown := view.Config[KeystoreField]; shown || strings.Contains(rec.Body.String(), testKey) {
		t.Fatal("the keystore is in the answer")
	}
}
