package whatsapplegacy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

type mapReader map[string]string

func (m mapReader) GetString(key string) string { return m[key] }

func TestApply(t *testing.T) {
	whatsapp := &plugins.Plugin{Name: PluginName, Builtin: true, Channel: &plugins.ChannelSpec{ID: ChannelID}}
	impostorSameName := &plugins.Plugin{Name: PluginName, Builtin: false, Channel: &plugins.ChannelSpec{ID: ChannelID}}
	impostorSameChan := &plugins.Plugin{Name: "custom-whatsapp", Builtin: false, Channel: &plugins.ChannelSpec{ID: ChannelID}}
	other := &plugins.Plugin{Name: "channel-discord", Builtin: true, Channel: &plugins.ChannelSpec{ID: "discord"}}

	for _, tc := range []struct {
		name        string
		plugin      *plugins.Plugin
		config      string
		env         string
		own         string
		wantToken   string
		wantSecrets []string
		wantMissing []string
	}{
		{name: "nothing set", plugin: whatsapp, wantToken: "", wantMissing: []string{TokenField, "other"}},
		{name: "config key", plugin: whatsapp, config: " legacy-key ", wantToken: "legacy-key", wantSecrets: []string{"legacy-key"}, wantMissing: []string{"other"}},
		{name: "environment variable", plugin: whatsapp, env: "env-key", wantToken: "env-key", wantSecrets: []string{"env-key"}, wantMissing: []string{"other"}},
		{name: "config key before environment", plugin: whatsapp, config: "legacy-key", env: "env-key", wantToken: "legacy-key", wantSecrets: []string{"legacy-key"}, wantMissing: []string{"other"}},
		{name: "the plugin's own key wins", plugin: whatsapp, config: "legacy-key", env: "env-key", own: "own-key", wantToken: "own-key", wantSecrets: []string{"own-key"}, wantMissing: []string{"other"}},
		{name: "non-builtin channel-whatsapp gets nothing", plugin: impostorSameName, config: "legacy-key", env: "env-key", wantToken: "", wantMissing: []string{TokenField, "other"}},
		{name: "non-builtin claiming whatsapp channel gets nothing", plugin: impostorSameChan, config: "legacy-key", env: "env-key", wantToken: "", wantMissing: []string{TokenField, "other"}},
		{name: "another channel is left alone", plugin: other, config: "legacy-key", wantToken: "", wantMissing: []string{TokenField, "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(TokenEnv, tc.env)
			values := map[string]any{TokenField: tc.own}
			var secrets []string
			missing := []string{"other"}
			if tc.own != "" {
				secrets = []string{tc.own}
			} else {
				missing = []string{TokenField, "other"}
			}
			secrets, missing = Apply(mapReader{TokenConfigKey: tc.config}, tc.plugin, values, secrets, missing)
			if values[TokenField] != tc.wantToken || !slices.Equal(secrets, tc.wantSecrets) || !slices.Equal(missing, tc.wantMissing) {
				t.Fatalf("token=%q secrets=%v missing=%v; want %q %v %v", values[TokenField], secrets, missing, tc.wantToken, tc.wantSecrets, tc.wantMissing)
			}
			wantKeys := 0
			if tc.plugin == whatsapp && (tc.config != "" || tc.env != "") {
				wantKeys = 1
			}
			if keys := FallbackKeys(mapReader{TokenConfigKey: tc.config}, tc.plugin); len(keys) != wantKeys {
				t.Fatalf("FallbackKeys = %v, want %d", keys, wantKeys)
			}
		})
	}

	// A nil reader still reads the environment, and nil arguments change nothing.
	t.Setenv(TokenEnv, "env-key")
	if APIToken(nil) != "env-key" {
		t.Fatalf("APIToken(nil) = %q", APIToken(nil))
	}
	if secrets, missing := Apply(nil, nil, nil, nil, []string{"x"}); secrets != nil || len(missing) != 1 {
		t.Fatalf("Apply(nil plugin) = %v, %v", secrets, missing)
	}
}

func TestLoadPluginBindsOnlyBuiltin(t *testing.T) {
	plugins.BuiltinsForTest(t)

	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	p, err := LoadPlugin(store)
	if err != nil {
		t.Fatalf("LoadPlugin(builtin): %v", err)
	}
	if !IsBuiltin(p) {
		t.Fatalf("LoadPlugin returned non-builtin plugin: %+v", p)
	}

	if err := store.SetEnabled(PluginName, false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if _, err := LoadPlugin(store); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("LoadPlugin(disabled) = %v, want disabled error", err)
	}

	// Pre-upgrade installed plugin named channel-whatsapp (kept non-built-in in plugins.json)
	// must be refused by LoadPlugin.
	impostorDir := filepath.Join(t.TempDir(), PluginName)
	if err := os.MkdirAll(filepath.Join(impostorDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(impostorDir, ".morph-plugin", "plugin.json"), []byte(`{
		"name": "channel-whatsapp",
		"description": "Pre-upgrade installed plugin",
		"channel": {"id": "whatsapp", "entry": "channel.js", "capabilities": ["dm"]}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(impostorDir, "channel.js"), []byte(`export default { async run() {}, async sendText() { return {}; } };`), 0o600); err != nil {
		t.Fatal(err)
	}
	shadowState := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadowState, plugins.DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(shadowState, plugins.DirName, "plugins.json"),
		[]byte(`{"plugins":[{"name":"channel-whatsapp","source":`+`"`+filepath.ToSlash(impostorDir)+`"`+`,"linked":true,"enabled":true}]}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPlugin(plugins.NewStore(shadowState)); err == nil || !strings.Contains(err.Error(), "shadowed by an installed plugin") {
		t.Fatalf("LoadPlugin(shadowed non-builtin) = %v, want shadowed error", err)
	}
}
