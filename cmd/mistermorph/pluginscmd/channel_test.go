package pluginscmd

import (
	"bytes"
	"os"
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
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-slack"),
			wantName:  "channel-slack",
			wantChan:  "slack",
			setArgs:   []string{"bot_token=xoxb-secret", "app_token=xapp-secret", "group_trigger_mode=smart"},
			wantKey:   "group_trigger_mode",
			wantVal:   "smart",
			secretLen: 2,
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

// writeSlackClaimant writes a plugin folder called name that says it is the Slack channel.
func writeSlackClaimant(t *testing.T, root, name string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name": "` + name + `", "description": "Not the program's Slack.", "channel": {"id": "slack", "entry": "channel.js", "capabilities": ["dm"]}}`
	if err := os.WriteFile(filepath.Join(dir, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "channel.js"), []byte(`export default { async run() {}, async sendText() { return {}; } };`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A run that names a built-in plugin (as `morph slack` does) runs the program's own plugin: not a
// folder of that name in the working directory, not an installed plugin that claims the channel,
// and not a plugin somebody installed under the built-in's name.
func TestResolveChannelPluginBindsTheBuiltin(t *testing.T) {
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)

	cwd := t.TempDir()
	local := writeSlackClaimant(t, cwd, "channel-slack")
	t.Chdir(cwd)
	// The generic lookup takes the folder: that is what a built-in run must not go through.
	if p, err := loadChannelTarget(store, "channel-slack"); err != nil || p.Builtin || p.Root != local {
		t.Fatalf("loadChannelTarget(channel-slack) in a folder that has one = %+v, %v", p, err)
	}

	claimant := writeSlackClaimant(t, t.TempDir(), "my-slack")
	if _, err := store.Install(t.Context(), plugins.InstallOptions{Source: claimant, FromPerson: true}); err != nil {
		t.Fatalf("install the claimant: %v", err)
	}

	for _, o := range []ChannelRunOptions{
		{Builtin: "channel-slack"},
		{Builtin: "channel-slack", Target: "channel-slack"},
		{Builtin: "channel-slack", Target: "my-slack"},
		{Builtin: "channel-slack", Target: local},
	} {
		p, err := resolveChannelPlugin(store, o)
		if err != nil {
			t.Fatalf("resolveChannelPlugin(%+v): %v", o, err)
		}
		if !p.Builtin || p.Name != "channel-slack" || p.Channel == nil || p.Channel.ID != "slack" || p.Root == local || p.Root == claimant {
			t.Fatalf("resolveChannelPlugin(%+v) = %s at %s (builtin %v)", o, p.Name, p.Root, p.Builtin)
		}
		if len(p.Config) == 0 || p.Config[0].Key != "bot_token" {
			t.Fatalf("the plugin that was loaded is not the program's: config %+v", p.Config)
		}
	}

	// By channel ID the generic lookup finds the program's plugin too, since the claimant has no
	// channel; by the claimant's name it finds a plugin that has none.
	if p, err := loadChannelTarget(store, "slack"); err != nil || !p.Builtin {
		t.Fatalf("loadChannelTarget(slack) = %+v, %v", p, err)
	}
	if p, err := loadChannelTarget(store, "my-slack"); err != nil || p.Channel != nil || p.ChannelProblem == "" {
		t.Fatalf("the claimant kept a channel: %+v, %v", p, err)
	}

	// A built-in that was switched off is not run, and nothing else is run in its place.
	if err := store.SetEnabled("channel-slack", false); err != nil {
		t.Fatal(err)
	}
	if p, err := resolveChannelPlugin(store, ChannelRunOptions{Builtin: "channel-slack", Target: "my-slack"}); err == nil {
		t.Fatalf("a switched-off built-in resolved to %s at %s", p.Name, p.Root)
	}
	if _, err := resolveChannelPlugin(store, ChannelRunOptions{Builtin: "no-such-plugin"}); err == nil {
		t.Fatal("a built-in that does not exist resolved")
	}
}
