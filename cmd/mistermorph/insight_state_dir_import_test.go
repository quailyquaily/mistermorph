package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/spf13/viper"
)

// The one-time import of ~/.morph/config.yaml is recorded in the agent.db of whichever state
// folder the start that ran it was given, but it consumes the one file (renamed .imported). A
// single start with --state-dir <elsewhere> therefore moves the owner's config into that folder's
// agent.db, and every later start on the default state folder finds no config.yaml and an
// agent.db with no config: it runs on defaults, without a word. The default install must still
// read the config its own config.yaml held.
func TestInsight_OneOffStateDirDoesNotTakeTheDefaultConfig(t *testing.T) {
	resetRootConfigForTest(t)
	t.Setenv("MISTER_MORPH_FILE_STATE_DIR", "")
	os.Unsetenv("MISTER_MORPH_FILE_STATE_DIR")
	morph := filepath.Join(os.Getenv("HOME"), ".morph")
	if err := os.MkdirAll(morph, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(morph, "config.yaml"), []byte("llm:\n  model: owner-model\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	t.Cleanup(func() {
		_ = agentdb.CachedStateDir(elsewhere).Close()
		_ = agentdb.CachedStateDir(morph).Close()
	})

	// Start 1: a one-off run on another state folder (morph --state-dir <elsewhere> ...).
	cmd := rootCommandForTest(t)
	if err := cmd.PersistentFlags().Set("state-dir", elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := loadRootConfig(cmd); err != nil {
		t.Fatalf("start 1 (--state-dir): %v", err)
	}
	if got := viper.GetString("file_state_dir"); got != elsewhere {
		t.Fatalf("start 1: state folder = %q, want %q", got, elsewhere)
	}

	// Start 2: the ordinary start, on the default state folder.
	viper.Reset()
	if err := loadRootConfig(nil); err != nil {
		t.Fatalf("start 2 (default state folder): %v", err)
	}
	if got := viper.GetString("file_state_dir"); got != morph {
		t.Fatalf("start 2: state folder = %q, want %q", got, morph)
	}
	if got := viper.GetString("llm.model"); got != "owner-model" {
		_, statErr := os.Stat(filepath.Join(morph, "config.yaml"))
		t.Fatalf("start 2 on the default state folder: llm.model = %q, want %q: the config of ~/.morph went into %s/agent.db (config.yaml still there: %v)",
			got, "owner-model", elsewhere, statErr == nil)
	}
}
