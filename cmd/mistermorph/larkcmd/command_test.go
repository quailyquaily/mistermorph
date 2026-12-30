package larkcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func resetViper(t *testing.T) {
	t.Helper()
	viper.Reset()
	configdefaults.Apply(viper.GetViper())
	t.Cleanup(viper.Reset)
}

func parsed(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	cmd := NewCommand(Dependencies{})
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags(%v): %v", args, err)
	}
	return cmd
}

// `morph lark` names the program's own plugin, never a target to look up.
func TestRunOptionsNameTheBuiltinPlugin(t *testing.T) {
	resetViper(t)
	o := runOptions(parsed(t))
	if o.Builtin != "channel-lark" || o.Target != "" {
		t.Fatalf("Builtin = %q, Target = %q; want the built-in channel-lark and no target", o.Builtin, o.Target)
	}
	if len(o.Set) != 0 || o.GroupTriggerMode != "" {
		t.Fatalf("without flags nothing overrides the plugin's settings: Set %v, mode %q", o.Set, o.GroupTriggerMode)
	}
}

// The flags the Go runtime had still work: they become settings of the plugin for this run.
func TestRunOptionsMapFlagsToPluginSettings(t *testing.T) {
	resetViper(t)
	o := runOptions(parsed(t,
		"--lark-app-id", " cli_flag ", "--lark-app-secret", "secret-flag",
		"--lark-allowed-chat-id", "oc_1", "--lark-allowed-chat-id", "oc_2",
		"--lark-base-url", "https://open.larksuite.com/open-apis",
		"--lark-group-trigger-mode", "smart",
		"--lark-task-timeout", "90s", "--lark-max-concurrency", "5",
		"--lark-addressing-confidence-threshold", "0.8", "--lark-addressing-interject-threshold", "0.9",
		"--inspect-prompt", "--inspect-request",
	))
	want := []string{"app_id=cli_flag", "app_secret=secret-flag", "allowed_chat_ids=oc_1,oc_2", "base_url=https://open.larksuite.com/open-apis"}
	if strings.Join(o.Set, " ") != strings.Join(want, " ") {
		t.Fatalf("Set = %v, want %v", o.Set, want)
	}
	if o.GroupTriggerMode != "smart" || o.TaskTimeout != 90*time.Second || o.MaxConcurrency != 5 ||
		o.AddressingConfidenceThreshold != 0.8 || o.AddressingInterjectThreshold != 0.9 || !o.InspectPrompt || !o.InspectRequest {
		t.Fatalf("run options = %+v", o)
	}
}

// The lark.* keys that configure the run and not the plugin are still read.
func TestRunOptionsReadLegacyRunKeys(t *testing.T) {
	resetViper(t)
	viper.Set("lark.task_timeout", "45s")
	viper.Set("lark.max_concurrency", 3)
	viper.Set("lark.serve_listen", "127.0.0.1:8790")
	viper.Set("lark.record_untriggered", false)
	viper.Set("lark.addressing_confidence_threshold", 0.7)
	viper.Set("lark.addressing_interject_threshold", 0.75)
	// The credentials and the allowlist are not passed on from here: the run finds them, under
	// the plugin's own settings.
	viper.Set("lark.app_secret", "secret-config")
	viper.Set("lark.allowed_chat_ids", []string{"oc_9"})
	o := runOptions(parsed(t))
	if o.TaskTimeout != 45*time.Second || o.MaxConcurrency != 3 || o.ServerListen != "127.0.0.1:8790" || o.RecordUntriggered ||
		o.AddressingConfidenceThreshold != 0.7 || o.AddressingInterjectThreshold != 0.75 {
		t.Fatalf("run options = %+v", o)
	}
	if len(o.Set) != 0 {
		t.Fatalf("config keys were turned into overrides: %v", o.Set)
	}
	// A flag wins over its key.
	if o := runOptions(parsed(t, "--lark-task-timeout", "10s")); o.TaskTimeout != 10*time.Second {
		t.Fatalf("flag over key: %v", o.TaskTimeout)
	}
}

// The command itself, run in a folder that holds a plugin called channel-lark and with another
// plugin installed that claims Lark: it runs neither. With no credentials anywhere it stops at
// the program's own plugin's required settings, which neither of the others has.
func TestCommandRunsTheBuiltinPluginOnly(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)
	for _, name := range []string{"LARK_APP_ID", "LARK_APP_SECRET", "MISTER_MORPH_LARK_APP_ID", "MISTER_MORPH_LARK_APP_SECRET"} {
		t.Setenv(name, "")
	}

	writeClaimant := func(root, name string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name": "` + name + `", "description": "Not the program's Lark.", "channel": {"id": "lark", "entry": "channel.js", "capabilities": ["dm"]}}`
		if err := os.WriteFile(filepath.Join(dir, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		// A module that would give itself away if it ever ran.
		module := `export default { async run(host) { throw new Error("CLAIMANT RAN ` + name + `"); }, async sendText() { return {}; } };`
		if err := os.WriteFile(filepath.Join(dir, "channel.js"), []byte(module), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	cwd := t.TempDir()
	writeClaimant(cwd, "channel-lark")
	t.Chdir(cwd)
	installed := writeClaimant(t.TempDir(), "my-lark")
	if _, err := plugins.NewStore(stateDir).Install(t.Context(), plugins.InstallOptions{Source: installed, FromPerson: true}); err != nil {
		t.Fatalf("install the claimant: %v", err)
	}

	cmd := NewCommand(Dependencies{Dependencies: depsutil.CommonDependencies{
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
	}})
	cmd.SetArgs(nil)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.ExecuteContext(t.Context())
	if err == nil {
		t.Fatal("morph lark ran without credentials")
	}
	for _, want := range []string{`plugin "channel-lark" is missing required configuration`, "app_id (or $LARK_APP_ID)", "app_secret (or $LARK_APP_SECRET)"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "CLAIMANT") {
		t.Fatalf("a claimant ran: %v", err)
	}
}
