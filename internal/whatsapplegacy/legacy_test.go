package whatsapplegacy

import (
	"slices"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

type mapReader map[string]string

func (m mapReader) GetString(key string) string { return m[key] }

func TestApply(t *testing.T) {
	whatsapp := &plugins.Plugin{Name: PluginName, Channel: &plugins.ChannelSpec{ID: ChannelID}}
	other := &plugins.Plugin{Name: "channel-discord", Channel: &plugins.ChannelSpec{ID: "discord"}}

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
