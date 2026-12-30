package mixincmd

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

const testKeystore = `{"app_id":"773e5e77-4107-45c2-b648-8fc722ed77f5","session_id":"a34c07a9-755d-4b54-94c5-e45e9a2dd43e","session_private_key":"4242424242424242424242424242424242424242424242424242424242424242"}`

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

func writeKeystore(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(testKeystore+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Mixin's group trigger mode is a setting of the plugin; the command has the flags the Go runtime
// had, and no others.
func TestCommandKeepsTheFlagsOfTheGoRuntime(t *testing.T) {
	cmd := NewCommand(Dependencies{})
	for _, name := range []string{"mixin-keystore-file", "mixin-allowed-conversation-id", "mixin-task-timeout", "mixin-max-concurrency", "inspect-prompt", "inspect-request"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Fatalf("flag --%s is gone", name)
		}
	}
	for _, name := range []string{"mixin-group-trigger-mode", "mixin-addressing-confidence-threshold", "mixin-addressing-interject-threshold"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Fatalf("unexpected flag --%s", name)
		}
	}
}

// `morph mixin` names the program's own plugin, never a target to look up.
func TestRunOptionsNameTheBuiltinPlugin(t *testing.T) {
	resetViper(t)
	o, err := runOptions(parsed(t))
	if err != nil {
		t.Fatal(err)
	}
	if o.Builtin != "channel-mixin" || o.Target != "" {
		t.Fatalf("Builtin = %q, Target = %q; want the built-in channel-mixin and no target", o.Builtin, o.Target)
	}
	if len(o.Set) != 0 || o.MaxConcurrency != configdefaults.DefaultChannelMaxConcurrency {
		t.Fatalf("without flags nothing overrides the plugin's settings: %+v", o)
	}
}

// The flags the Go runtime had still work: they become settings of the plugin for this run. The
// keystore file is read here, a relative path from the folder of the config file.
func TestRunOptionsMapFlagsToPluginSettings(t *testing.T) {
	resetViper(t)
	dir := t.TempDir()
	writeKeystore(t, filepath.Join(dir, "mixin.json"))
	viper.Set("config", filepath.Join(dir, "config.yaml"))
	o, err := runOptions(parsed(t,
		"--mixin-keystore-file", "mixin.json",
		"--mixin-allowed-conversation-id", " conversation-a ", "--mixin-allowed-conversation-id", "conversation-b",
		"--mixin-task-timeout", "90s", "--mixin-max-concurrency", "5",
		"--inspect-prompt", "--inspect-request",
	))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"keystore_json=" + testKeystore, "allowed_conversation_ids=conversation-a,conversation-b"}
	if strings.Join(o.Set, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Set = %v, want %v", o.Set, want)
	}
	if o.TaskTimeout != 90*time.Second || o.MaxConcurrency != 5 || !o.InspectPrompt || !o.InspectRequest {
		t.Fatalf("run options = %+v", o)
	}

	if _, err := runOptions(parsed(t, "--mixin-keystore-file", "missing.json")); err == nil || !strings.Contains(err.Error(), "open mixin keystore") {
		t.Fatalf("a keystore file that is not there = %v", err)
	}
}

// The mixin.* keys that configure the run and not the plugin are still read; the keystore file
// and the allowlist of the config are found by the run, under the plugin's own settings.
func TestRunOptionsReadLegacyRunKeys(t *testing.T) {
	resetViper(t)
	viper.Set("mixin.task_timeout", "45s")
	viper.Set("mixin.max_concurrency", 3)
	viper.Set("mixin.serve_listen", "127.0.0.1:8790")
	viper.Set("mixin.keystore_file", "/somewhere/mixin.json")
	viper.Set("mixin.allowed_conversation_ids", []string{"conversation-a"})
	o, err := runOptions(parsed(t))
	if err != nil {
		t.Fatal(err)
	}
	if o.TaskTimeout != 45*time.Second || o.MaxConcurrency != 3 || o.ServerListen != "127.0.0.1:8790" {
		t.Fatalf("run options = %+v", o)
	}
	if len(o.Set) != 0 {
		t.Fatalf("config keys were turned into overrides: %v", o.Set)
	}
	if o, _ := runOptions(parsed(t, "--mixin-task-timeout", "10s")); o.TaskTimeout != 10*time.Second {
		t.Fatalf("flag over key: %v", o.TaskTimeout)
	}
}

// The command itself, with a folder called channel-mixin in the working directory: it runs the
// program's own plugin, and without a keystore anywhere says what is missing and where to set it.
// A keystore file that is set and cannot be used is the error.
func TestCommandRunsTheBuiltinPluginOnly(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	t.Setenv(plugins.EnvStateDir, t.TempDir())
	for _, name := range []string{"MIXIN_KEYSTORE_JSON", "MISTER_MORPH_MIXIN_KEYSTORE_JSON", "MISTER_MORPH_MIXIN_KEYSTORE_FILE"} {
		t.Setenv(name, "")
	}
	cwd := t.TempDir()
	claimant := filepath.Join(cwd, "channel-mixin")
	if err := os.MkdirAll(filepath.Join(claimant, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name": "channel-mixin", "description": "Not the program's Mixin.", "channel": {"id": "mixin", "entry": "channel.js", "capabilities": ["dm"]}}`
	if err := os.WriteFile(filepath.Join(claimant, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	module := `export default { async run(host) { throw new Error("CLAIMANT RAN"); }, async sendText() { return {}; } };`
	if err := os.WriteFile(filepath.Join(claimant, "channel.js"), []byte(module), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)

	run := func() error {
		cmd := NewCommand(Dependencies{Dependencies: depsutil.CommonDependencies{
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		}})
		cmd.SetArgs(nil)
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		return cmd.ExecuteContext(t.Context())
	}
	err := run()
	if err == nil {
		t.Fatal("morph mixin ran without a keystore")
	}
	for _, want := range []string{`plugin "channel-mixin" is missing required configuration`, "keystore_json (or $MIXIN_KEYSTORE_JSON)", "--mixin-keystore-file", "MISTER_MORPH_MIXIN_KEYSTORE_FILE"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "CLAIMANT") {
		t.Fatalf("a claimant ran: %v", err)
	}

	viper.Set("mixin.keystore_file", filepath.Join(cwd, "none.json"))
	if err := run(); err == nil || !strings.Contains(err.Error(), "open mixin keystore") {
		t.Fatalf("with a keystore file that is not there: %v", err)
	}
}
