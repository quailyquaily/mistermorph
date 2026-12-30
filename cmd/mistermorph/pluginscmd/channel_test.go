package pluginscmd

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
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
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-telegram"),
			wantName:  "channel-telegram",
			wantChan:  "telegram",
			setArgs:   []string{"bot_token=123:secret-telegram-token", "poll_timeout_seconds=20"},
			wantKey:   "poll_timeout_seconds",
			wantVal:   float64(20),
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
