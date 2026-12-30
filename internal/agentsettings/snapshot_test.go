package agentsettings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/spf13/viper"
)

// programViper is a viper set up as the program's own is: defaults, the MISTER_MORPH_ prefix and
// the automatic environment, then the config file at path.
func programViper(t *testing.T, path string) *viper.Viper {
	t.Helper()
	v := viper.New()
	configdefaults.Apply(v)
	v.SetEnvPrefix("MISTER_MORPH")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	v.AutomaticEnv()
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	return v
}

// plainReader is a reader that cannot tell which keys its config holds.
type plainReader struct{ Reader }

// A snapshot holds every setting as one merged layer. It keeps beside it which keys the source's
// config held, and what the config had for them, through every copy the runtime makes of it.
func TestReaderSnapshotKeepsTheConfigLayer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("lark:\n  app_id: cli_file\n  Base_URL: https://file.example\nworkspace_dir: /work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MISTER_MORPH_LARK_APP_ID", "cli_env")
	t.Setenv("MISTER_MORPH_LARK_APP_SECRET", "secret-env")
	live := programViper(t, path)
	if got := live.GetString("lark.app_id"); got != "cli_env" {
		t.Fatalf("live lark.app_id = %q: the test needs the variable to shadow the key", got)
	}

	owner := NewFileOwner(FileOwnerOptions{ConfigPath: path, Reader: live})
	candidate, err := owner.LoadCandidate()
	if err != nil {
		t.Fatal(err)
	}
	flavours := map[string]Reader{
		"a snapshot":                     NewReaderSnapshot(live),
		"a snapshot of a snapshot":       NewReaderSnapshot(NewReaderSnapshot(live)),
		"the file owner's reader":        owner.CurrentReader(),
		"the file owner's reloaded one":  candidate,
		"a snapshot of the reloaded one": NewReaderSnapshot(candidate),
	}
	for name, reader := range flavours {
		t.Run(name, func(t *testing.T) {
			snapshot, ok := reader.(*ReaderSnapshot)
			if !ok {
				t.Fatalf("reader is %T", reader)
			}
			// The merged settings are what the source read: the variable.
			if got := snapshot.GetString("lark.app_id"); got != "cli_env" {
				t.Errorf("GetString(lark.app_id) = %q, want the variable's", got)
			}
			for key, want := range map[string]bool{
				"lark.app_id":             true,
				"lark.base_url":           true,
				"LARK.Base_URL":           true,
				"lark":                    true,
				"workspace_dir":           true,
				"lark.app_secret":         false, // a variable alone
				"lark.group_trigger_mode": false, // a default alone
				"slack":                   false,
				"lark.app":                false, // not a key, only the start of one
			} {
				if got := snapshot.InConfig(key); got != want {
					t.Errorf("InConfig(%q) = %v, want %v", key, got, want)
				}
			}
			if value, ok := snapshot.ConfigValue("lark.app_id"); !ok || value != "cli_file" {
				t.Errorf("ConfigValue(lark.app_id) = %v, %v, want the config's", value, ok)
			}
			if value, ok := snapshot.ConfigValue("lark.base_url"); !ok || value != "https://file.example" {
				t.Errorf("ConfigValue(lark.base_url) = %v, %v", value, ok)
			}
			if value, ok := snapshot.ConfigValue("workspace_dir"); !ok || value != "/work" {
				t.Errorf("ConfigValue(workspace_dir) = %v, %v", value, ok)
			}
			for _, key := range []string{"lark.app_secret", "lark.group_trigger_mode", "lark"} {
				if value, ok := snapshot.ConfigValue(key); ok {
					t.Errorf("ConfigValue(%q) = %v, want none", key, value)
				}
			}
		})
	}

	t.Run("a source that cannot tell", func(t *testing.T) {
		snapshot := NewReaderSnapshot(plainReader{NewReaderSnapshot(live)})
		// Every key of it is one somebody merged in, as before.
		if !snapshot.InConfig("lark.group_trigger_mode") {
			t.Error("InConfig(lark.group_trigger_mode) = false")
		}
		if value, ok := snapshot.ConfigValue("lark.app_id"); !ok || value != "cli_env" {
			t.Errorf("ConfigValue(lark.app_id) = %v, %v, want the merged value", value, ok)
		}
	})

	t.Run("no source", func(t *testing.T) {
		snapshot := NewReaderSnapshot(nil)
		if snapshot.InConfig("lark.group_trigger_mode") {
			t.Error("InConfig(lark.group_trigger_mode) = true with nothing but defaults")
		}
		if value, ok := snapshot.ConfigValue("lark.app_id"); ok {
			t.Errorf("ConfigValue(lark.app_id) = %v", value)
		}
	})
}

// The sections a file owner reads anew from the config file take the file's word for what the
// config holds.
func TestLoadCandidateTakesRereadSectionsFromTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("lark:\n  app_id: cli_file\nllm:\n  model: first\n")
	owner := NewFileOwner(FileOwnerOptions{ConfigPath: path, Reader: programViper(t, path)})
	write("lark:\n  app_id: cli_later\ntools:\n  bash:\n    enabled: false\n")
	candidate, err := owner.LoadCandidate()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := candidate.(*ReaderSnapshot)
	if snapshot.InConfig("llm.model") {
		t.Error("InConfig(llm.model) = true after the file dropped it")
	}
	if value, ok := snapshot.ConfigValue("tools.bash.enabled"); !ok || value != false {
		t.Errorf("ConfigValue(tools.bash.enabled) = %v, %v", value, ok)
	}
	// Everything else is the base's, as the candidate's settings are.
	if value, _ := snapshot.ConfigValue("lark.app_id"); value != "cli_file" || snapshot.GetString("lark.app_id") != "cli_file" {
		t.Errorf("lark.app_id = %v / %q, want the base's", value, snapshot.GetString("lark.app_id"))
	}
}
