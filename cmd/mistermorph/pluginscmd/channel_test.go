package pluginscmd

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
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
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-x"),
			wantName:  "channel-x",
			wantChan:  "x",
			setArgs:   []string{"client_id=cid", "refresh_token=secret-rt-token", "mentions_enabled=true", "max_reply_posts=2"},
			wantKey:   "mentions_enabled",
			wantVal:   true,
			secretLen: 1,
		},
		{
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-bluesky"),
			wantName:  "channel-bluesky",
			wantChan:  "bluesky",
			setArgs:   []string{"identifier=morph.example", "app_password=secret-app-pass", "mentions_enabled=false", "max_reply_posts=2"},
			wantKey:   "mentions_enabled",
			wantVal:   false,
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

// The Bluesky channel runs from the legacy bluesky.* keys alone, a setting saved for the plugin
// wins over its legacy key, --set wins over both, and no other channel reads the legacy keys.
func TestChannelRunConfigTakesLegacyBlueskyKeys(t *testing.T) {
	t.Setenv("BLUESKY_IDENTIFIER", "")
	t.Setenv("BLUESKY_APP_PASSWORD", "")
	t.Setenv("BLUESKY_OWNER_USER_IDS", "")
	ctx := context.Background()
	store := plugins.NewStore(t.TempDir())
	if _, err := store.Install(ctx, plugins.InstallOptions{
		Source:     filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-bluesky"),
		FromPerson: true,
	}); err != nil {
		t.Fatalf("Install(channel-bluesky): %v", err)
	}
	load := func() *plugins.Plugin {
		t.Helper()
		p, err := loadChannelTarget(store, "bluesky")
		if err != nil {
			t.Fatalf("loadChannelTarget(bluesky): %v", err)
		}
		return p
	}

	if _, _, err := resolveChannelRunConfig(ctx, store, load(), nil); err == nil ||
		!strings.Contains(err.Error(), "identifier (or $BLUESKY_IDENTIFIER)") || !strings.Contains(err.Error(), "app_password (or $BLUESKY_APP_PASSWORD)") {
		t.Fatalf("without any setting: err = %v, want both required settings named", err)
	}

	for key, value := range map[string]any{
		"bluesky.identifier":               "@legacy.example",
		"bluesky.app_password":             "legacy-pass",
		"bluesky.owners":                   []string{"owner.example"},
		"bluesky.dm.poll_interval":         "20s",
		"bluesky.mentions.max_reply_posts": 4,
	} {
		viper.Set(key, value)
	}
	t.Cleanup(func() {
		for _, key := range []string{"bluesky.identifier", "bluesky.app_password", "bluesky.owners", "bluesky.dm.poll_interval", "bluesky.mentions.max_reply_posts"} {
			viper.Set(key, nil)
		}
	})

	values, secrets, err := resolveChannelRunConfig(ctx, store, load(), nil)
	if err != nil {
		t.Fatalf("with the legacy keys: %v", err)
	}
	if values["identifier"] != "legacy.example" || values["app_password"] != "legacy-pass" || values["owner_user_ids"] != "owner.example" ||
		values["dm_poll_interval_sec"] != float64(20) || values["max_reply_posts"] != 4 {
		t.Fatalf("values = %#v, want the legacy keys", values)
	}
	if values["service_url"] != "https://bsky.social" || values["mentions_poll_interval_sec"] != float64(30) || values["posts_enabled"] != true {
		t.Fatalf("values = %#v, want the plugin's defaults where no legacy key is set", values)
	}
	if len(secrets) != 1 || secrets[0] != "legacy-pass" {
		t.Fatalf("secrets = %v, want the legacy app password redacted", secrets)
	}

	// Saved for the plugin: wins over the legacy key.
	if err := store.SetConfig(ctx, "channel-bluesky", plugins.ConfigUpdate{
		Values:  map[string]any{"identifier": "plugin.example", "max_reply_posts": 2},
		Secrets: map[string]string{"app_password": "plugin-pass"},
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	values, secrets, err = resolveChannelRunConfig(ctx, store, load(), []string{"owner_user_ids=flag.example"})
	if err != nil {
		t.Fatalf("with the plugin's own settings: %v", err)
	}
	if values["identifier"] != "plugin.example" || values["app_password"] != "plugin-pass" || fmt.Sprint(values["max_reply_posts"]) != "2" {
		t.Fatalf("values = %#v, want the plugin's own settings over the legacy keys", values)
	}
	if values["owner_user_ids"] != "flag.example" || values["dm_poll_interval_sec"] != float64(20) {
		t.Fatalf("values = %#v, want --set over the legacy key and the legacy key where nothing else is set", values)
	}
	for _, secret := range secrets {
		if secret == "legacy-pass" {
			t.Fatalf("secrets = %v: the legacy password is not in use", secrets)
		}
	}

	// The plugin's environment variable is the plugin's own setting too.
	if err := store.SetConfig(ctx, "channel-bluesky", plugins.ConfigUpdate{Unset: []string{"identifier"}}); err != nil {
		t.Fatalf("SetConfig(unset): %v", err)
	}
	t.Setenv("BLUESKY_IDENTIFIER", "env.example")
	if values, _, err = resolveChannelRunConfig(ctx, store, load(), nil); err != nil || values["identifier"] != "env.example" {
		t.Fatalf("with $BLUESKY_IDENTIFIER: identifier = %#v, %v; want env.example", values["identifier"], err)
	}
}
