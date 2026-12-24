package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func TestConsoleDefaultsToServe(t *testing.T) {
	for _, args := range [][]string{
		{"console", "--console-listen", "127.0.0.1:9081"},
		{"console", "serve", "--console-listen", "127.0.0.1:9081"},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			resetRootConfigForTest(t)
			root := rootCommandForTest(t)
			console, _, _ := root.Find([]string{"console"})
			serve, _, _ := root.Find([]string{"console", "serve"})
			if console.RunE == nil || reflect.ValueOf(console.RunE).Pointer() != reflect.ValueOf(serve.RunE).Pointer() {
				t.Fatal("console must reuse the serve handler")
			}
			serve.Flags().VisitAll(func(flag *pflag.Flag) {
				if console.Flags().Lookup(flag.Name) != flag {
					t.Errorf("console must share serve flag %q", flag.Name)
				}
			})
			path := writeMalformedConfig(t)
			root.SetArgs(append([]string{"--config", path}, args...))
			var output bytes.Buffer
			root.SetOut(&output)
			root.SetErr(&output)
			ran := false
			run := func(cmd *cobra.Command, _ []string) error {
				ran = true
				listen, _ := cmd.Flags().GetString("console-listen")
				if listen != "127.0.0.1:9081" {
					t.Errorf("console-listen = %q", listen)
				}
				if !isConsoleRepairCommand(cmd) || !shouldCheckOSSecretStore(cmd) || shouldPrepareRootRegistry(cmd) {
					t.Error("incorrect console preflight policy")
				}
				return nil
			}
			console.RunE, serve.RunE = run, run
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if !ran || !strings.Contains(output.String(), "repair mode") {
				t.Fatalf("console did not run in repair mode: %s", output.String())
			}
		})
	}
}

func TestConsoleHelpAndUnknownCommand(t *testing.T) {
	for _, arg := range []string{"--help", "serv"} {
		t.Run(arg, func(t *testing.T) {
			resetRootConfigForTest(t)
			root := rootCommandForTest(t)
			root.SetArgs([]string{"console", arg})
			var output bytes.Buffer
			root.SetOut(&output)
			root.SetErr(&output)
			root.PersistentPreRunE = func(*cobra.Command, []string) error {
				t.Fatal("help and invalid commands must not start console preflight")
				return nil
			}
			err := root.Execute()
			if arg == "--help" {
				if err != nil || !strings.Contains(output.String(), "--console-listen") {
					t.Fatalf("help error = %v, output = %s", err, output.String())
				}
			} else if err == nil || !strings.Contains(err.Error(), "unknown command") {
				t.Fatalf("error = %v, want unknown command", err)
			}
		})
	}
}

// brokenStateDirForTest is a state folder whose saved config has a password and does not load:
// another setting names a secret that cannot be resolved.
func brokenStateDirForTest(t *testing.T) string {
	t.Helper()
	stateDir := t.TempDir()
	path := configstore.DBConfigPath(stateDir)
	doc := "console:\n  password: hunter2\ntelegram:\n  bot_token: \"${secret:another_secret_that_is_gone_01}\"\n"
	if err := configstore.WriteFile(path, []byte(doc)); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", path, err)
	}
	return stateDir
}

func TestConsoleRepairModeKnowsWhereItsConfigIs(t *testing.T) {
	resetRootConfigForTest(t)
	stateDir := brokenStateDirForTest(t)
	root := rootCommandForTest(t)
	serve, _, _ := root.Find([]string{"console", "serve"})
	root.SetArgs([]string{"--state-dir", stateDir, "console", "serve"})
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	ran := false
	serve.RunE = func(*cobra.Command, []string) error {
		ran = true
		// The console goes by this path to tell what is broken and what login it had.
		if got, want := viper.GetString("config"), configstore.DBConfigPath(stateDir); got != want {
			t.Errorf("config = %q, want %q", got, want)
		}
		if got := viper.GetString("console.password"); got != "" {
			t.Errorf("console.password = %q, want the defaults-only config", got)
		}
		return nil
	}
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !ran || !strings.Contains(output.String(), "repair mode") {
		t.Fatalf("console did not run in repair mode: %s", output.String())
	}
}

func TestConfigCommandsRunOnAConfigThatDoesNotLoad(t *testing.T) {
	resetRootConfigForTest(t)
	stateDir := brokenStateDirForTest(t)
	run := func(args ...string) (string, error) {
		t.Helper()
		viper.Reset()
		root := rootCommandForTest(t)
		root.SetArgs(append([]string{"--state-dir", stateDir}, args...))
		var output bytes.Buffer
		root.SetOut(&output)
		root.SetErr(&output)
		err := root.Execute()
		return output.String(), err
	}
	if out, err := run("config", "get", "telegram.bot_token"); err != nil || !strings.Contains(out, "${secret:another_secret_that_is_gone_01}") {
		t.Fatalf("config get = %q, %v; want the reference as written", out, err)
	}
	if out, err := run("config", "set", "telegram.bot_token", "--unset"); err != nil {
		t.Fatalf("config set --unset = %q, %v", out, err)
	}
	if out, err := run("config", "get", "console.password"); err != nil || strings.Contains(out, "warn:") || !strings.Contains(out, "hunter2") {
		t.Fatalf("config get after the repair = %q, %v; want the password and no warning", out, err)
	}
	// Another command still refuses a config that does not load.
	stateDir = brokenStateDirForTest(t)
	if _, err := run("skills", "list"); err == nil || !strings.Contains(err.Error(), "read config") {
		t.Fatalf("skills list on a config that does not load: error = %v, want the config's", err)
	}
}
