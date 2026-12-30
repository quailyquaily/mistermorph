package pluginscmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
	"github.com/spf13/viper"
)

func TestChannelPluginsValidateAndLoadTarget(t *testing.T) {
	store := plugins.NewStore(t.TempDir())

	for _, tc := range []struct {
		relDir    string
		wantName  string
		wantChan  string
		setArgs   []string
		wantKey   string
		wantVal   any
		secretLen int
	}{
		{
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-discord"),
			wantName:  "channel-discord",
			wantChan:  "discord",
			setArgs:   []string{"bot_token=secret-discord-token", "group_trigger_mode=smart"},
			wantKey:   "group_trigger_mode",
			wantVal:   "smart",
			secretLen: 1,
		},
		{
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-whatsapp"),
			wantName:  "channel-whatsapp",
			wantChan:  "whatsapp",
			setArgs:   []string{"api_token=secret-whatsapp-key", "owner_user_ids=509,510"},
			wantKey:   "owner_user_ids",
			wantVal:   "509,510",
			secretLen: 1,
		},
		{
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-x"),
			wantName:  "channel-x",
			wantChan:  "x",
			setArgs:   []string{"client_id=cid", "refresh_token=secret-rt-token", "mentions_enabled=true", "max_reply_posts=2"},
			wantKey:   "mentions_enabled",
			wantVal:   true,
			secretLen: 1,
		},
	} {
		t.Run(tc.wantName, func(t *testing.T) {
			cmd := New()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"validate", tc.relDir})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("plugins validate %s failed: %v\n%s", tc.relDir, err, out.String())
			}
			if !strings.Contains(out.String(), "Adds a JS channel:") || !strings.Contains(out.String(), "id="+tc.wantChan) {
				t.Fatalf("unexpected validate output:\n%s", out.String())
			}

			p, err := loadChannelTarget(store, tc.relDir)
			if err != nil {
				t.Fatalf("loadChannelTarget(%s): %v", tc.relDir, err)
			}
			if p.Channel == nil || p.Channel.ID != tc.wantChan {
				t.Fatalf("loaded channel = %+v, want %s", p.Channel, tc.wantChan)
			}

			values := map[string]any{}
			var secrets []string
			if err := applyCLIConfigOverrides(p, values, &secrets, tc.setArgs); err != nil {
				t.Fatalf("applyCLIConfigOverrides: %v", err)
			}
			if values[tc.wantKey] != tc.wantVal {
				t.Fatalf("values[%q] = %#v, want %#v", tc.wantKey, values[tc.wantKey], tc.wantVal)
			}
			if len(secrets) != tc.secretLen {
				t.Fatalf("len(secrets) = %d, want %d", len(secrets), tc.secretLen)
			}
		})
	}
}

func TestRunChannelRejectsLocalFolderAndPreUpgradeClaimAndLegacyToken(t *testing.T) {
	plugins.BuiltinsInTest(t)
	viper.Reset()
	t.Cleanup(viper.Reset)

	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	t.Setenv("WHATSAPP_API_TOKEN", "")
	t.Setenv(whatsapplegacy.TokenEnv, "legacy-env-token")
	t.Setenv(plugins.EnvStateDir, "")

	deps := ChannelDependencies{
		Dependencies: depsutil.CommonDependencies{
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
				return llmutil.ResolvedRoute{}, nil
			},
		},
	}

	writePlugin := func(parent, folder, manifestName, channelID string) string {
		t.Helper()
		dir := filepath.Join(parent, folder)
		if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := fmt.Sprintf(`{
			"name": %q,
			"description": "Local folder test plugin",
			"channel": {"id": %q, "entry": "channel.js", "capabilities": ["dm"]},
			"config": [{"key": "api_token", "type": "secret", "required": true}]
		}`, manifestName, channelID)
		if err := os.WriteFile(filepath.Join(dir, ".morph-plugin", "plugin.json"), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "channel.js"), []byte(`export default {
			async run() { throw new Error("IMPOSTOR_EXECUTED"); },
			async sendText() { return {}; }
		};`), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	// (a) Local folders passed to `plugins channel`:
	// - A same-named local folder (`channel-whatsapp`) or a folder named `whatsapp` claiming
	//   channel.id="whatsapp" must hit the built-in claim guard and never receive the legacy token.
	// - A same-named local folder (`channel-whatsapp`) declaring a different channel.id must NOT
	//   receive either the legacy whatsapp.api_token or the built-in plugin's stored secret.
	workDir := t.TempDir()
	sameNamedDir := writePlugin(workDir, "channel-whatsapp", "channel-whatsapp", "whatsapp")
	whatsappFolderDir := writePlugin(workDir, "whatsapp", "custom-whatsapp", "whatsapp")
	otherChanSameNameDir := writePlugin(workDir, "other-folder", "channel-whatsapp", "custom_other")
	t.Chdir(workDir)

	cleanState := t.TempDir()
	viper.Set("file_state_dir", cleanState)
	viper.Set("whatsapp.api_token", "legacy-config-token")
	if err := plugins.NewStore(cleanState).SetConfig(context.Background(), "channel-whatsapp", plugins.ConfigUpdate{
		Secrets: map[string]string{"api_token": "stored-builtin-secret"},
	}); err != nil {
		t.Fatalf("SetConfig(builtin channel-whatsapp): %v", err)
	}

	for _, target := range []string{sameNamedDir, "channel-whatsapp", "./channel-whatsapp", whatsappFolderDir, "whatsapp", "./whatsapp"} {
		err := RunChannel(context.Background(), deps, ChannelRunOptions{Target: target})
		if err == nil || !strings.Contains(err.Error(), `channel.id "whatsapp" is provided by the built-in plugin "channel-whatsapp"`) {
			t.Fatalf("RunChannel(%q) = %v; want built-in claim rejection", target, err)
		}
	}

	err := RunChannel(context.Background(), deps, ChannelRunOptions{Target: otherChanSameNameDir})
	if err == nil || !strings.Contains(err.Error(), "missing required configuration: api_token") {
		t.Fatalf("RunChannel(same-named folder with custom channel) = %v; want missing api_token (must not receive legacy or stored built-in token)", err)
	}

	// (b) Pre-upgrade installed plugin named channel-whatsapp kept as non-built-in in plugins.json:
	// Move out of workDir so CWD has no matching folder; targets resolve through Store.List().
	t.Chdir(t.TempDir())
	shadowState := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadowState, plugins.DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	indexJSON := fmt.Sprintf(`{"plugins":[{"name":"channel-whatsapp","source":%q,"linked":true,"enabled":true}]}`, sameNamedDir)
	if err := os.WriteFile(filepath.Join(shadowState, plugins.DirName, "plugins.json"), []byte(indexJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.Set("file_state_dir", shadowState)

	err = RunChannel(context.Background(), deps, ChannelRunOptions{Target: "channel-whatsapp"})
	if err == nil || !strings.Contains(err.Error(), `channel.id "whatsapp" is provided by the built-in plugin "channel-whatsapp"`) {
		t.Fatalf("RunChannel(pre-upgrade channel-whatsapp) = %v; want built-in claim rejection", err)
	}
	err = RunChannel(context.Background(), deps, ChannelRunOptions{Target: "whatsapp"})
	if err == nil || !strings.Contains(err.Error(), `no installed plugin or local folder matches "whatsapp"`) {
		t.Fatalf("RunChannel(whatsapp with shadowed non-built-in) = %v; want no match", err)
	}
	err = RunBuiltinChannel(context.Background(), deps, ChannelRunOptions{Target: "channel-whatsapp"})
	if err == nil || !strings.Contains(err.Error(), "shadowed by an installed plugin") {
		t.Fatalf("RunBuiltinChannel(shadowed) = %v; want shadowed error", err)
	}
}
