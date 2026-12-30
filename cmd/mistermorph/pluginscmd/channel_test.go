package pluginscmd

import (
	"bytes"
	"context"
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
	// The folder is still run when it is named as one.
	p, err = loadChannelTarget(store, "./channel-telegram")
	if err != nil {
		t.Fatalf("plugins channel ./channel-telegram: %v", err)
	}
	if got, _ := filepath.EvalSymlinks(p.Root); got != evalPath(t, local) {
		t.Fatalf("plugins channel ./channel-telegram loaded %s, want the folder %s", p.Root, local)
	}
	// A name the store does not have is a folder, as before.
	if err := os.Rename(local, filepath.Join(cwd, "my-channel")); err != nil {
		t.Fatal(err)
	}
	if p, err = loadChannelTarget(store, "my-channel"); err != nil || evalPath(t, p.Root) != evalPath(t, filepath.Join(cwd, "my-channel")) {
		t.Fatalf("plugins channel my-channel = %+v, %v", p, err)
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

func evalPath(t *testing.T, path string) string {
	t.Helper()
	got, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}
