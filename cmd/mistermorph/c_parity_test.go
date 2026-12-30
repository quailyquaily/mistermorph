//go:build morph_c

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/c/parity"
	"github.com/spf13/cobra"
)

func TestCParityRoot(t *testing.T) {
	for _, tc := range rootDispatchCases {
		t.Run(tc.name, func(t *testing.T) {
			got := parity.CLI(t, tc.wantError, tc.args...)
			switch {
			case tc.wantError != "":
				return
			case tc.wantHelp:
				if !strings.Contains(got, "Available Commands:") {
					t.Fatal(got)
				}
			case tc.wantRun == "morph version":
				if got != "morph "+version+"\n" {
					t.Fatal(got)
				}
			default:
				if got != "chat|"+tc.wantModel+"|"+tc.wantConfig {
					t.Fatalf("unexpected C dispatch %q", got)
				}
			}
		})
	}
}

func TestCParityCommandHelp(t *testing.T) {
	resetRootConfigForTest(t)
	root := rootCommandForTest(t)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	var visit func(*cobra.Command)
	visit = func(cmd *cobra.Command) {
		if cmd.Hidden {
			return
		}
		cmd.InitDefaultHelpFlag()
		output.Reset()
		if err := cmd.Help(); err != nil {
			t.Fatal(err)
		}
		args := strings.Fields(cmd.CommandPath())[1:]
		if got := parity.CLI(t, "", append(args, "--help")...); got != output.String() {
			t.Errorf("%s --help differs from Cobra", cmd.CommandPath())
		}
		for _, child := range cmd.Commands() {
			visit(child)
		}
	}
	visit(root)
}

// Compare path resolution without opening either runtime's database.
func TestCParityStateDir(t *testing.T) {
	resetRootConfigForTest(t)
	t.Setenv("MISTER_MORPH_FILE_STATE_DIR", "")
	root := rootCommandForTest(t)
	check := func(args ...string) {
		t.Helper()
		want := filepath.Join(bootstrapStateDir(root), "agent.db#config.yaml") + " (agent_db)"
		cmd := exec.Command(os.Getenv("MORPH_C_BIN"), append(args, "config", "where")...)
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("config where %v = %q (%v), want %q", args, out, err, want)
		}
	}
	check()
	home := os.Getenv("HOME")
	dir := filepath.Join(home, ".morph")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("file_state_dir: ${HOME}/old-state\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Rename(path, path+".imported"); err != nil {
		t.Fatal(err)
	}
	check()
	t.Setenv("MISTER_MORPH_FILE_STATE_DIR", "~/environment")
	check()
	if err := root.PersistentFlags().Set("state-dir", "~/flag"); err != nil {
		t.Fatal(err)
	}
	check("--state-dir", "~/flag")
}
