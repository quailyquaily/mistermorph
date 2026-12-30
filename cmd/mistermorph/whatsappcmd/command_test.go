package whatsappcmd

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// `morph whatsapp` runs the built-in channel-whatsapp plugin, with the flags and the whatsapp.*
// config keys the Go runtime had.
func TestRunOptionsFromFlagsAndLegacyConfig(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	parse := func(args ...string) *cobra.Command {
		t.Helper()
		cmd := NewCommand(Dependencies{})
		if err := cmd.ParseFlags(args); err != nil {
			t.Fatalf("ParseFlags(%v): %v", args, err)
		}
		return cmd
	}

	plain := runOptions(parse())
	if plain.Target != "channel-whatsapp" || len(plain.Set) != 0 || plain.TaskTimeout != 0 || plain.MaxConcurrency != 0 || plain.InspectPrompt {
		t.Fatalf("without flags or config = %+v", plain)
	}

	viper.Set("whatsapp.api_token", "config-key")
	viper.Set("whatsapp.task_timeout", 3*time.Minute)
	viper.Set("whatsapp.max_concurrency", 4)
	viper.Set("whatsapp.serve_listen", " 127.0.0.1:8799 ")
	fromConfig := runOptions(parse())
	// The key in whatsapp.api_token is found by the run itself, behind the plugin's own settings.
	if len(fromConfig.Set) != 0 || fromConfig.TaskTimeout != 3*time.Minute || fromConfig.MaxConcurrency != 4 || fromConfig.ServerListen != "127.0.0.1:8799" {
		t.Fatalf("from whatsapp.* config = %+v", fromConfig)
	}

	fromFlags := runOptions(parse("--whatsapp-api-token", " flag-key ", "--whatsapp-task-timeout", "90s", "--whatsapp-max-concurrency", "2", "--inspect-prompt", "--inspect-request"))
	if !slices.Equal(fromFlags.Set, []string{"api_token=flag-key"}) || fromFlags.TaskTimeout != 90*time.Second || fromFlags.MaxConcurrency != 2 ||
		!fromFlags.InspectPrompt || !fromFlags.InspectRequest {
		t.Fatalf("from flags = %+v", fromFlags)
	}
}

func TestCommandNeedsRuntimeDependencies(t *testing.T) {
	cmd := NewCommand(Dependencies{})
	cmd.SetArgs(nil)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	if err := cmd.ExecuteContext(context.Background()); err == nil || !strings.Contains(err.Error(), "channel runtime dependencies are unavailable") {
		t.Fatalf("Execute() = %v", err)
	}
	if cmd.Use != "whatsapp" {
		t.Fatalf("Use = %q", cmd.Use)
	}
}
