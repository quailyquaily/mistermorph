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
			relDir:    filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-telegram"),
			wantName:  "channel-telegram",
			wantChan:  "telegram",
			setArgs:   []string{"bot_token=123:secret-telegram-token", "poll_timeout_seconds=20"},
			wantKey:   "poll_timeout_seconds",
			wantVal:   float64(20),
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

// A folder called channel-telegram in the directory `morph telegram` is run from is not the
// Telegram plugin: the command runs the one the program carries, and a plugin's name given to
// `plugins channel` is the installed plugin before it is a folder.
func TestBuiltinChannelIsNotTakenByAFolderOfItsName(t *testing.T) {
	plugins.BuiltinsForTest(t)
	store := plugins.NewStore(t.TempDir())
	builtinRoot := filepath.Join(store.Root(plugins.Record{Name: "channel-telegram", Builtin: true}))

	// The folder is a valid Telegram channel plugin of somebody else's making.
	cwd := t.TempDir()
	source, err := filepath.Abs(filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-telegram"))
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(cwd, "channel-telegram")
	if err := os.CopyFS(local, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	if report := plugins.Validate(local); !report.OK() {
		t.Fatalf("the folder is not a valid plugin, and the test shows nothing: %v", report.Problems)
	}

	p, err := loadChannelPlugin(store, ChannelRun{Builtin: "channel-telegram"})
	if err != nil {
		t.Fatalf("the built-in plugin: %v", err)
	}
	if p.Root != builtinRoot || p.Channel == nil || p.Channel.ID != "telegram" {
		t.Fatalf("morph telegram loaded %s (channel %+v), want the built-in plugin at %s", p.Root, p.Channel, builtinRoot)
	}
	for _, name := range []string{"channel-telegram", "telegram"} {
		p, err := loadChannelTarget(store, name)
		if err != nil {
			t.Fatalf("plugins channel %s: %v", name, err)
		}
		if p.Root != builtinRoot {
			t.Fatalf("plugins channel %s loaded %s, want the built-in plugin at %s", name, p.Root, builtinRoot)
		}
	}
	// Explicitly naming a folder must not let it replace a built-in channel.
	if folder, err := loadChannelTarget(store, "./channel-telegram"); err != nil || folder.Channel != nil || !strings.Contains(folder.ChannelProblem, "provided by the built-in plugin") {
		t.Fatalf("plugins channel ./channel-telegram = %v, want the built-in claim refused", err)
	}
	if err := os.Rename(local, filepath.Join(cwd, "my-channel")); err != nil {
		t.Fatal(err)
	}
	if folder, err := loadChannelTarget(store, "my-channel"); err != nil || folder.Channel != nil || !strings.Contains(folder.ChannelProblem, "provided by the built-in plugin") {
		t.Fatalf("plugins channel my-channel = %v, want the built-in claim refused", err)
	}

	t.Run("the folder cannot be installed in the built-in plugin's place either", func(t *testing.T) {
		if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: filepath.Join(cwd, "my-channel"), FromPerson: true}); err == nil {
			t.Fatal("a plugin was installed under the built-in plugin's name")
		}
		if p, err := loadChannelPlugin(store, ChannelRun{Builtin: "channel-telegram"}); err != nil || p.Root != builtinRoot {
			t.Fatalf("after the refused install: %+v, %v", p, err)
		}
	})
	t.Run("a disabled built-in plugin is not run", func(t *testing.T) {
		other := plugins.NewStore(t.TempDir())
		if err := other.SetEnabled("channel-telegram", false); err != nil {
			t.Fatal(err)
		}
		if _, err := loadChannelPlugin(other, ChannelRun{Builtin: "channel-telegram"}); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("err = %v, want disabled", err)
		}
	})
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

func TestRunChannelRejectsLocalFolderAndPreUpgradeClaimAndLegacyToken(t *testing.T) {
	plugins.BuiltinsForTest(t)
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

	for _, target := range []string{"channel-whatsapp", "whatsapp"} {
		p, err := loadChannelTarget(plugins.NewStore(cleanState), target)
		if err != nil || !p.Builtin || p.Name != whatsapplegacy.PluginName {
			t.Fatalf("loadChannelTarget(%q) = %+v, %v; want built-in WhatsApp", target, p, err)
		}
	}
	for _, target := range []string{sameNamedDir, "./channel-whatsapp", whatsappFolderDir, "./whatsapp"} {
		err := RunChannel(context.Background(), deps, ChannelRun{Target: target})
		if err == nil || !strings.Contains(err.Error(), `channel.id "whatsapp" is provided by the built-in plugin "channel-whatsapp"`) {
			t.Fatalf("RunChannel(%q) = %v; want built-in claim rejection", target, err)
		}
	}

	err := RunChannel(context.Background(), deps, ChannelRun{Target: otherChanSameNameDir})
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

	err = RunChannel(context.Background(), deps, ChannelRun{Target: "channel-whatsapp"})
	if err == nil || !strings.Contains(err.Error(), `channel.id "whatsapp" is provided by the built-in plugin "channel-whatsapp"`) {
		t.Fatalf("RunChannel(pre-upgrade channel-whatsapp) = %v; want built-in claim rejection", err)
	}
	err = RunChannel(context.Background(), deps, ChannelRun{Target: "whatsapp"})
	if err == nil || !strings.Contains(err.Error(), `no installed plugin or local folder matches "whatsapp"`) {
		t.Fatalf("RunChannel(whatsapp with shadowed non-built-in) = %v; want no match", err)
	}
	err = RunChannel(context.Background(), deps, ChannelRun{Builtin: "channel-whatsapp"})
	if err == nil || !strings.Contains(err.Error(), "shadowed by an installed plugin") {
		t.Fatalf("RunChannel(shadowed) = %v; want shadowed error", err)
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
	// A bare built-in name must not resolve to a local folder.
	if p, err := loadChannelTarget(store, "channel-slack"); err != nil || !p.Builtin || p.Root == local {
		t.Fatalf("loadChannelTarget(channel-slack) in a folder that has one = %+v, %v", p, err)
	}

	claimant := writeSlackClaimant(t, t.TempDir(), "my-slack")
	if _, err := store.Install(t.Context(), plugins.InstallOptions{Source: claimant, FromPerson: true}); err != nil {
		t.Fatalf("install the claimant: %v", err)
	}

	for _, o := range []ChannelRun{
		{Builtin: "channel-slack"},
		{Builtin: "channel-slack", Target: "channel-slack"},
		{Builtin: "channel-slack", Target: "my-slack"},
		{Builtin: "channel-slack", Target: local},
	} {
		p, err := loadChannelPlugin(store, o)
		if err != nil {
			t.Fatalf("loadChannelPlugin(%+v): %v", o, err)
		}
		if !p.Builtin || p.Name != "channel-slack" || p.Channel == nil || p.Channel.ID != "slack" || p.Root == local || p.Root == claimant {
			t.Fatalf("loadChannelPlugin(%+v) = %s at %s (builtin %v)", o, p.Name, p.Root, p.Builtin)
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
	if p, err := loadChannelPlugin(store, ChannelRun{Builtin: "channel-slack", Target: "my-slack"}); err == nil {
		t.Fatalf("a switched-off built-in resolved to %s at %s", p.Name, p.Root)
	}
	if _, err := loadChannelPlugin(store, ChannelRun{Builtin: "no-such-plugin"}); err == nil {
		t.Fatal("a built-in that does not exist resolved")
	}
}
