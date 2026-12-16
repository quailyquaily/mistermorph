package plugins

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/secref"
)

type memoryOSStore struct {
	mu      sync.Mutex
	entries map[string]string
}

func newMemoryOSStore() *memoryOSStore {
	return &memoryOSStore{entries: map[string]string{}}
}

func (m *memoryOSStore) Get(_ context.Context, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.entries[id]
	if !ok {
		return nil, secref.ErrOSSecretNotFound
	}
	return []byte(v), nil
}

func (m *memoryOSStore) Put(_ context.Context, id, _ string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[id] = string(value)
	return nil
}

func (m *memoryOSStore) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, id)
	return nil
}

func (m *memoryOSStore) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

func TestPluginConfigSchemaSecrefAndRuntimeEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hooks run with bash")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("EXTERNAL_API_TOKEN", "from-host-env")

	src := filepath.Join(t.TempDir(), "lingo")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "lingo",
  "version": "1.0.0",
  "hooks": "./hooks.json",
  "config": [
    {
      "key": "target_language",
      "type": "select",
      "label": "Target language",
      "default": "ja",
      "required": true,
      "options": [{"value": "ja", "label": "Japanese"}, {"value": "de", "label": "German"}],
      "env": "LINGO_LANG"
    },
    {
      "key": "max_seconds",
      "type": "number",
      "default": 180,
      "min": 60,
      "max": 600,
      "integer": true
    },
    {
      "key": "strict_mode",
      "type": "boolean",
      "default": false
    },
    {
      "key": "persona_notes",
      "type": "text"
    },
    {
      "key": "vocab_dir",
      "type": "path",
      "default": "~/vocab"
    },
    {
      "key": "api_key",
      "type": "secret",
      "required": true,
      "env": "LINGO_API_KEY"
    }
  ]
}`)
	writeFile(t, filepath.Join(src, "hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"type":"command",
  "command":"printf 'lang=%s|hook_lang=%s|sec=%s|strict=%s|notes=%s|dir=%s|key=%s' \"$LINGO_LANG\" \"$MORPH_PLUGIN_CONFIG_TARGET_LANGUAGE\" \"$MORPH_PLUGIN_CONFIG_MAX_SECONDS\" \"$MORPH_PLUGIN_CONFIG_STRICT_MODE\" \"$MORPH_PLUGIN_CONFIG_PERSONA_NOTES\" \"$MORPH_PLUGIN_CONFIG_VOCAB_DIR\" \"$LINGO_API_KEY\""}]}]}}`)

	state := t.TempDir()
	memStore := newMemoryOSStore()
	secSource := secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, memStore)

	// Wire the singleton Runtime's store to our memory OSStore so no host keyring is touched.
	rt := For(state)
	rt.store.WithSecretStore(memStore, secSource)

	routes := NewHTTPHandler(HTTPHandlerOptions{
		StateDir:     state,
		OSStore:      memStore,
		SecretSource: secSource,
	}).Routes()

	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		routes[path](rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body.String())
		}
		return rec.Code, out
	}

	// Preview exposes declared config fields.
	code, prevOut := call(http.MethodPost, "/settings/plugins/preview", `{"source":`+mustJSON(src)+`}`)
	if code != 200 {
		t.Fatalf("preview = %d %v", code, prevOut)
	}
	previewObj := prevOut["preview"].(map[string]any)
	if len(previewObj["config"].([]any)) != 6 {
		t.Fatalf("preview config = %v", previewObj["config"])
	}
	code, listOut := call(http.MethodPost, "/settings/plugins/install", mustJSON(map[string]any{
		"preview_id": previewObj["preview_id"],
		"name":       "lingo",
		"source":     src,
		"commit":     "",
	}))
	if code != 200 {
		t.Fatalf("install = %d %v", code, listOut)
	}

	// Initially defaults apply and required secret `api_key` is reported missing, with no plaintext.
	item := listOut["items"].([]any)[0].(map[string]any)
	cfgVals := item["config"].(map[string]any)
	if cfgVals["target_language"] != "ja" || cfgVals["max_seconds"] != float64(180) || cfgVals["strict_mode"] != false {
		t.Fatalf("initial config values = %v", cfgVals)
	}
	if _, leaked := cfgVals["api_key"]; leaked {
		t.Fatal("secret field appeared in non-secret config map")
	}
	if missing := item["config_missing"].([]any); len(missing) != 1 || missing[0] != "api_key" {
		t.Fatalf("initial config_missing = %v", missing)
	}

	// Run SessionStart with defaults before user saves custom config.
	run1 := rt.Begin(slog.Default(), "console:t1", "")
	block1 := run1.PromptBlock(context.Background())
	wantDir := filepath.Join(home, "vocab")
	if !strings.Contains(block1, "lang=ja|hook_lang=ja|sec=180|strict=false|notes=|dir="+wantDir+"|key=") {
		t.Fatalf("initial PromptBlock =\n%s", block1)
	}

	// Validation rejects out-of-range numbers and unknown select options.
	for _, bad := range []string{
		`{"name":"lingo","values":{"max_seconds":10}}`,
		`{"name":"lingo","values":{"max_seconds":180.5}}`,
		`{"name":"lingo","values":{"target_language":"fr"}}`,
		`{"name":"lingo","values":{"api_key":"wrong-channel"}}`,
	} {
		if c, _ := call(http.MethodPost, "/settings/plugins/config", bad); c != 400 {
			t.Fatalf("expected 400 for %s, got %d", bad, c)
		}
	}

	// Save valid config + secret -> secret goes into OSStore, disk file holds only ${secret:...},
	// and Runtime re-runs SessionStart automatically because Stamp() changed!
	code, savedOut := call(http.MethodPost, "/settings/plugins/config", `{
		"name": "lingo",
		"values": {
			"target_language": "de",
			"max_seconds": 300,
			"strict_mode": true,
			"persona_notes": "Be concise.",
			"vocab_dir": "~/de-vocab"
		},
		"secrets": {
			"api_key": "sk-super-secret-1"
		}
	}`)
	if code != 200 {
		t.Fatalf("save config = %d %v", code, savedOut)
	}
	if memStore.count() != 1 {
		t.Fatalf("OSStore count = %d, want 1", memStore.count())
	}
	diskBytes, err := os.ReadFile(rt.store.ConfigPath("lingo"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskBytes), "sk-super-secret-1") || !strings.Contains(string(diskBytes), "${secret:") {
		t.Fatalf("disk config leaked secret or missed OS ref: %s", diskBytes)
	}
	if _, err := os.Stat(filepath.Join(rt.store.DataDir("lingo"), "lingo.json")); !os.IsNotExist(err) {
		t.Fatal("config should not live inside MORPH_PLUGIN_DATA")
	}

	savedItem := savedOut["items"].([]any)[0].(map[string]any)
	secStatus := savedItem["config_secrets"].(map[string]any)["api_key"].(map[string]any)
	if secStatus["configured"] != true || secStatus["source"] != "os" {
		t.Fatalf("secret status = %v", secStatus)
	}
	if savedItem["config_missing"] != nil {
		t.Fatalf("expected no missing required fields, got %v", savedItem["config_missing"])
	}

	// Next run on the SAME conversation key console:t1 re-runs SessionStart with new config & secret!
	run2 := rt.Begin(slog.Default(), "console:t1", "")
	block2 := run2.PromptBlock(context.Background())
	wantDeDir := filepath.Join(home, "de-vocab")
	if !strings.Contains(block2, "lang=de|hook_lang=de|sec=300|strict=true|notes=Be concise.|dir="+wantDeDir+"|key=sk-super-secret-1") {
		t.Fatalf("updated PromptBlock =\n%s", block2)
	}
	// ToolEnv only exposes fields that explicitly declared `env` (not MORPH_PLUGIN_CONFIG_*).
	toolVars := rt.ToolEnv(slog.Default(), "console:t1")
	if toolVars["LINGO_LANG"] != "de" || toolVars["LINGO_API_KEY"] != "sk-super-secret-1" {
		t.Fatalf("ToolEnv = %v", toolVars)
	}
	if _, leaked := toolVars["MORPH_PLUGIN_CONFIG_STRICT_MODE"]; leaked {
		t.Fatalf("ToolEnv should not include implicit MORPH_PLUGIN_CONFIG_*: %v", toolVars)
	}

	// Swapping the secret to an ${ENV_VAR} reference deletes the old OSStore entry!
	code, envRefOut := call(http.MethodPost, "/settings/plugins/config", `{
		"name": "lingo",
		"secrets": {"api_key": "${EXTERNAL_API_TOKEN}"}
	}`)
	if code != 200 {
		t.Fatalf("env ref save = %d %v", code, envRefOut)
	}
	if memStore.count() != 0 {
		t.Fatalf("replaced OSStore entry was not cleaned up: count=%d", memStore.count())
	}
	envSecStatus := envRefOut["items"].([]any)[0].(map[string]any)["config_secrets"].(map[string]any)["api_key"].(map[string]any)
	if envSecStatus["configured"] != true || envSecStatus["source"] != "env" {
		t.Fatalf("env secret status = %v", envSecStatus)
	}
	if got := rt.ToolEnv(slog.Default(), "console:t1")["LINGO_API_KEY"]; got != "from-host-env" {
		t.Fatalf("resolved ${EXTERNAL_API_TOKEN} = %q", got)
	}

	// Store another OS secret, upgrade the plugin in place -> config & secret stay; Remove -> OS secret & .config file deleted!
	if c, _ := call(http.MethodPost, "/settings/plugins/config", `{"name":"lingo","secrets":{"api_key":"sk-keep-across-upgrade"}}`); c != 200 || memStore.count() != 1 {
		t.Fatalf("set os secret before upgrade failed: count=%d", memStore.count())
	}
	_, upPrev := call(http.MethodPost, "/settings/plugins/preview", `{"source":`+mustJSON(src)+`}`)
	upObj := upPrev["preview"].(map[string]any)
	if c, _ := call(http.MethodPost, "/settings/plugins/install", mustJSON(map[string]any{
		"preview_id": upObj["preview_id"],
		"name":       "lingo",
		"source":     src,
		"commit":     "",
		"replace":    true,
	})); c != 200 {
		t.Fatal("replace install failed")
	}
	if got := rt.ToolEnv(slog.Default(), "console:t1")["LINGO_API_KEY"]; got != "sk-keep-across-upgrade" {
		t.Fatalf("secret lost across upgrade: %q", got)
	}
	if c, _ := call(http.MethodPost, "/settings/plugins/remove", `{"name":"lingo"}`); c != 200 {
		t.Fatal("remove failed")
	}
	if memStore.count() != 0 {
		t.Fatalf("remove left OSStore entries behind: count=%d", memStore.count())
	}
	if _, err := os.Stat(rt.store.ConfigPath("lingo")); !os.IsNotExist(err) {
		t.Fatalf("remove left config file behind: %v", err)
	}
}

func TestPluginConfigHeadlessFileFallbackAndManifestValidation(t *testing.T) {
	src := filepath.Join(t.TempDir(), "headless")
	writeFile(t, filepath.Join(src, NativeManifest), `{
  "name": "headless",
  "version": "0.1.0",
  "config": [{"key": "token", "type": "secret", "env": "HEADLESS_TOKEN"}]
}`)
	state := t.TempDir()
	// nil OSStore simulates MISTER_MORPH_DISABLE_KEYRING=1 / headless server without Secret Service.
	store := NewStore(state).WithSecretStore(nil, secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, nil))
	rec, err := store.Install(context.Background(), InstallOptions{Source: src, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetConfig(context.Background(), "headless", ConfigUpdate{
		Secrets: map[string]string{"token": "plain-0600-fallback"},
	}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(store.ConfigPath("headless"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode = %o, want 0600", info.Mode().Perm())
	}
	p, err := store.Load(rec)
	if err != nil {
		t.Fatal(err)
	}
	snap := store.ConfigSnapshotOf(p)
	if snap.Secrets["token"].Source != "file" || !snap.Secrets["token"].Configured {
		t.Fatalf("fallback secret status = %+v", snap.Secrets["token"])
	}
	if p.ownEnv()["HEADLESS_TOKEN"] != "plain-0600-fallback" {
		t.Fatalf("fallback resolved env = %v", p.ownEnv())
	}

	// Malformed config blocks record ConfigProblem without crashing plugin load.
	for _, bad := range []string{
		`[{"key":"BadUpper","type":"string"}]`,
		`[{"key":"k","type":"secret","default":"nope"}]`,
		`[{"key":"k","type":"select","options":[]}]`,
		`[{"key":"k","type":"string","env":"PATH"}]`,
		`[{"key":"k","type":"number","min":10,"max":5}]`,
	} {
		dir := filepath.Join(t.TempDir(), "bad")
		writeFile(t, filepath.Join(dir, NativeManifest), `{"name":"bad","config":`+bad+`}`)
		loaded, err := Load(dir, LoadOptions{})
		if err != nil || loaded.ConfigProblem == "" || len(loaded.Config) != 0 {
			t.Fatalf("bad config %s => loaded=%+v err=%v", bad, loaded, err)
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
