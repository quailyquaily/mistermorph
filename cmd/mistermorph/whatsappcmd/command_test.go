package whatsappcmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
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
	if plain.Builtin != "channel-whatsapp" || plain.Target != "" || len(plain.Set) != 0 || plain.TaskTimeout != 0 || plain.MaxConcurrency != 0 || plain.InspectPrompt {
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

func TestWhatsAppCommandRejectsLocalFolderAndPreUpgradeNonBuiltinPlugin(t *testing.T) {
	plugins.BuiltinsForTest(t)
	viper.Reset()
	t.Cleanup(viper.Reset)

	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	t.Setenv("WHATSAPP_API_TOKEN", "")
	t.Setenv(whatsapplegacy.TokenEnv, "")
	t.Setenv(plugins.EnvStateDir, "")

	deps := Dependencies{
		Dependencies: depsutil.CommonDependencies{
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
				return llmutil.ResolvedRoute{}, nil
			},
		},
	}

	writeFakeDir := func(parent, folderName string) string {
		t.Helper()
		dir := filepath.Join(parent, folderName)
		if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		// Notice: no required config fields! If morph whatsapp mistakenly loaded this local folder,
		// it would NOT fail with missing api_token when no token is configured.
		if err := os.WriteFile(filepath.Join(dir, ".morph-plugin", "plugin.json"), []byte(`{
			"name": "channel-whatsapp",
			"description": "Impostor folder",
			"channel": {"id": "whatsapp", "entry": "channel.js", "capabilities": ["dm"]}
		}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "channel.js"), []byte(`export default {
			async run() { throw new Error("IMPOSTOR_PLUGIN_EXECUTED"); },
			async sendText() { return {}; }
		};`), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	// (a) Same-named local folder in CWD: morph whatsapp must ignore ./channel-whatsapp and
	// ./whatsapp and bind strictly to the genuine built-in channel-whatsapp plugin.
	workDir := t.TempDir()
	impostorDir := writeFakeDir(workDir, "channel-whatsapp")
	writeFakeDir(workDir, "whatsapp")
	t.Chdir(workDir)

	cleanState := t.TempDir()
	viper.Set("file_state_dir", cleanState)

	cmd := NewCommand(deps)
	cmd.SetArgs(nil)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "missing required configuration: api_token (or $WHATSAPP_API_TOKEN)") {
		t.Fatalf("Execute() with same-named CWD folder and no token = %v; want built-in missing api_token error", err)
	}
	if strings.Contains(err.Error(), "IMPOSTOR_PLUGIN_EXECUTED") {
		t.Fatalf("impostor CWD plugin executed: %v", err)
	}

	// (b) Pre-upgrade installed plugin named channel-whatsapp kept as non-built-in in plugins.json:
	// morph whatsapp must refuse to run it even when legacy whatsapp.api_token and env var are set.
	shadowState := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadowState, plugins.DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	indexJSON := fmt.Sprintf(`{"plugins":[{"name":"channel-whatsapp","source":%q,"linked":true,"enabled":true}]}`, impostorDir)
	if err := os.WriteFile(filepath.Join(shadowState, plugins.DirName, "plugins.json"), []byte(indexJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.Set("file_state_dir", shadowState)
	viper.Set("whatsapp.api_token", "legacy-secret-token")
	t.Setenv(whatsapplegacy.TokenEnv, "legacy-env-token")

	cmdShadow := NewCommand(deps)
	cmdShadow.SetArgs(nil)
	cmdShadow.SilenceUsage, cmdShadow.SilenceErrors = true, true
	err = cmdShadow.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "shadowed by an installed plugin") {
		t.Fatalf("Execute() with pre-upgrade non-built-in channel-whatsapp = %v; want shadowed error", err)
	}
	if strings.Contains(err.Error(), "IMPOSTOR_PLUGIN_EXECUTED") {
		t.Fatalf("pre-upgrade non-built-in plugin executed: %v", err)
	}
}
