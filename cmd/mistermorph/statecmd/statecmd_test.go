package statecmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestStateCompactCommandNoOpOnEmptyStateDir(t *testing.T) {
	prevStateDir := viper.GetString("file_state_dir")
	t.Cleanup(func() { viper.Set("file_state_dir", prevStateDir) })

	stateDir := t.TempDir()
	viper.Set("file_state_dir", stateDir)

	cmd := New()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"compact"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("state compact Execute() error = %v", err)
	}
	if !strings.Contains(out.String(), "compacted "+stateDir) {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestStateCompactCommandRejectsInvalidFlags(t *testing.T) {
	for _, args := range [][]string{
		{"compact", "--cold-snapshot-days", "-1"},
		{"compact", "--bus-retention-days", "-1"},
		{"compact", "--vacuum-min-free-ratio", "1.5"},
	} {
		cmd := New()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil {
			t.Fatalf("args %v: expected error, got nil", args)
		}
	}
}
