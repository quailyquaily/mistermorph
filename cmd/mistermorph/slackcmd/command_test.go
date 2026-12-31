package slackcmd

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/relaytunnel"
	"github.com/quailyquaily/mistermorph/internal/websocket"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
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

// `morph slack` names the program's own plugin, never a target to look up.
func TestRunOptionsNameTheBuiltinPlugin(t *testing.T) {
	resetViper(t)
	o := runOptions(parsed(t))
	if o.Builtin != "channel-slack" || o.Target != "" {
		t.Fatalf("Builtin = %q, Target = %q; want the built-in channel-slack and no target", o.Builtin, o.Target)
	}
	if len(o.Set) != 0 || o.GroupTriggerMode != "" {
		t.Fatalf("without flags nothing overrides the plugin's settings: Set %v, mode %q", o.Set, o.GroupTriggerMode)
	}
	if !o.RecordUntriggered || o.MaxConcurrency != configdefaults.DefaultChannelMaxConcurrency {
		t.Fatalf("defaults = %+v", o)
	}
}

// The flags the Go runtime had still work: they become settings of the plugin for this run.
func TestRunOptionsMapFlagsToPluginSettings(t *testing.T) {
	resetViper(t)
	o := runOptions(parsed(t,
		"--slack-bot-token", " xoxb-flag ", "--slack-app-token", "xapp-flag",
		"--slack-allowed-team-id", "T1", "--slack-allowed-team-id", "T2",
		"--slack-allowed-channel-id", "C1",
		"--slack-group-trigger-mode", "smart",
		"--slack-task-timeout", "90s", "--slack-max-concurrency", "5",
		"--slack-addressing-confidence-threshold", "0.8", "--slack-addressing-interject-threshold", "0.9",
		"--inspect-prompt", "--inspect-request",
	))
	want := []string{"bot_token=xoxb-flag", "app_token=xapp-flag", "allowed_team_ids=T1,T2", "allowed_channel_ids=C1"}
	if strings.Join(o.Set, " ") != strings.Join(want, " ") {
		t.Fatalf("Set = %v, want %v", o.Set, want)
	}
	if o.GroupTriggerMode != "smart" || o.TaskTimeout != 90*time.Second || o.MaxConcurrency != 5 ||
		o.AddressingConfidenceThreshold != 0.8 || o.AddressingInterjectThreshold != 0.9 || !o.InspectPrompt || !o.InspectRequest {
		t.Fatalf("run options = %+v", o)
	}
}

// The slack.* keys that configure the run and not the plugin are still read.
func TestRunOptionsReadLegacyRunKeys(t *testing.T) {
	resetViper(t)
	viper.Set("slack.task_timeout", "45s")
	viper.Set("slack.max_concurrency", 3)
	viper.Set("slack.serve_listen", "127.0.0.1:8790")
	viper.Set("slack.record_untriggered", false)
	viper.Set("slack.addressing_confidence_threshold", 0.7)
	viper.Set("slack.addressing_interject_threshold", 0.75)
	// The tokens and allowlists are not passed on from here: the run finds them, under the
	// plugin's own settings.
	viper.Set("slack.bot_token", "xoxb-config")
	viper.Set("slack.allowed_channel_ids", []string{"C9"})
	o := runOptions(parsed(t))
	if o.TaskTimeout != 45*time.Second || o.MaxConcurrency != 3 || o.ServerListen != "127.0.0.1:8790" || o.RecordUntriggered ||
		o.AddressingConfidenceThreshold != 0.7 || o.AddressingInterjectThreshold != 0.75 {
		t.Fatalf("run options = %+v", o)
	}
	if len(o.Set) != 0 {
		t.Fatalf("config keys were turned into overrides: %v", o.Set)
	}
	// A flag wins over its key.
	if o := runOptions(parsed(t, "--slack-task-timeout", "10s")); o.TaskTimeout != 10*time.Second {
		t.Fatalf("flag over key: %v", o.TaskTimeout)
	}
}

// The command itself, run in a folder that holds a plugin called channel-slack and with another
// plugin installed that claims Slack: it runs neither. With no token anywhere it stops at the
// program's own plugin's required settings, which neither of the others has.
func TestCommandRunsTheBuiltinPluginOnly(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)
	for _, name := range []string{"SLACK_BOT_TOKEN", "SLACK_APP_TOKEN", "MISTER_MORPH_SLACK_BOT_TOKEN", "MISTER_MORPH_SLACK_APP_TOKEN"} {
		t.Setenv(name, "")
	}

	writeClaimant := func(root, name string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name": "` + name + `", "description": "Not the program's Slack.", "channel": {"id": "slack", "entry": "channel.js", "capabilities": ["dm"]}}`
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
	writeClaimant(cwd, "channel-slack")
	t.Chdir(cwd)
	installed := writeClaimant(t.TempDir(), "my-slack")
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
		t.Fatal("morph slack ran without tokens")
	}
	for _, want := range []string{`plugin "channel-slack" is missing required configuration`, "bot_token (or $SLACK_BOT_TOKEN)", "app_token (or $SLACK_APP_TOKEN)"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "CLAIMANT") {
		t.Fatalf("a claimant ran: %v", err)
	}
}

type stubSlackCmdLLM struct{}

func (stubSlackCmdLLM) Chat(context.Context, llm.Request) (llm.Result, error) {
	return llm.Result{Text: `{"type":"final","output":"ok"}`}, nil
}

// Standalone `morph slack` with only server.relay.enabled set (and no listen address) starts its
// runtime server and serves /runtime over the outbound relay tunnel.
func TestMorphSlackServesOverRelayWithoutListenAddress(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)
	for _, name := range []string{"SLACK_BOT_TOKEN", "SLACK_APP_TOKEN", "MISTER_MORPH_SLACK_BOT_TOKEN", "MISTER_MORPH_SLACK_APP_TOKEN"} {
		t.Setenv(name, "")
	}

	relay, err := relaytunnel.NewServer(relaytunnel.ServerOptions{Token: "relay-secret"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	relayHTTP := httptest.NewServer(relay.Handler())
	t.Cleanup(relayHTTP.Close)

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var slackSrv *httptest.Server
	slackSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth.test":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "user_id": "UBOT", "bot_id": "BBOT", "team_id": "T1", "user": "morphbot"})
		case "/api/apps.connections.open":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": "ws" + strings.TrimPrefix(slackSrv.URL, "http") + "/socket"})
		case "/socket":
			conn, upErr := upgrader.Upgrade(w, r)
			if upErr != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]any{"type": "hello"})
			for {
				if _, _, rErr := conn.ReadMessage(); rErr != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(slackSrv.Close)

	viper.Set("file_state_dir", stateDir)
	viper.Set("file_cache_dir", t.TempDir())
	viper.Set("contacts.agent_link.enabled", false)
	viper.Set("slack.base_url", slackSrv.URL+"/api")
	viper.Set("slack.bot_token", "xoxb-test")
	viper.Set("slack.app_token", "xapp-test")
	viper.Set("slack.serve_listen", "")
	viper.Set("server.auth_token", "runtime-token")
	viper.Set("server.relay.enabled", true)
	viper.Set("server.relay.url", relayHTTP.URL)
	viper.Set("server.relay.token", "relay-secret")
	viper.Set("server.relay.endpoint_id", "slack-cli-daemon")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := NewCommand(Dependencies{Dependencies: depsutil.CommonDependencies{
		Logger:     func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
		LogOptions: func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
			return llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-test"}}, nil
		},
		CreateLLMClient:   func(llmutil.ResolvedRoute) (llm.Client, error) { return stubSlackCmdLLM{}, nil },
		Registry:          func() *tools.Registry { return tools.NewRegistry() },
		AwarenessRegistry: func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
	}})
	cmd.SetArgs(nil)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true

	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
	}()

	deadline := time.Now().Add(8 * time.Second)
	for {
		select {
		case runErr := <-done:
			t.Fatalf("morph slack exited before relay connected: %v", runErr)
		default:
		}
		req, _ := http.NewRequest(http.MethodGet, relayHTTP.URL+"/e/slack-cli-daemon/runtime/health", nil)
		req.Header.Set("Authorization", "Bearer runtime-token")
		resp, doErr := http.DefaultClient.Do(req)
		status := 0
		if doErr == nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		if status == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("morph slack runtime not reachable over relay without listen address: status=%d err=%v", status, doErr)
		}
		time.Sleep(15 * time.Millisecond)
	}

	cancel()
	if runErr := <-done; runErr != nil && !strings.Contains(runErr.Error(), "context canceled") {
		t.Fatalf("morph slack exited with %v", runErr)
	}
}

// Standalone `morph slack` fails promptly with the Slack auth error when a token is refused
// instead of waiting silently for a 60s retry timer.
func TestMorphSlackFailsFastOnRefusedToken(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)
	for _, name := range []string{"SLACK_BOT_TOKEN", "SLACK_APP_TOKEN", "MISTER_MORPH_SLACK_BOT_TOKEN", "MISTER_MORPH_SLACK_APP_TOKEN"} {
		t.Setenv(name, "")
	}

	slackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid_auth"})
	}))
	t.Cleanup(slackSrv.Close)

	viper.Set("file_state_dir", stateDir)
	viper.Set("file_cache_dir", t.TempDir())
	viper.Set("contacts.agent_link.enabled", false)
	viper.Set("slack.base_url", slackSrv.URL+"/api")
	viper.Set("slack.bot_token", "xoxb-bad-cli-token")
	viper.Set("slack.app_token", "xapp-bad-cli-token")
	viper.Set("slack.serve_listen", "127.0.0.1:0")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := NewCommand(Dependencies{Dependencies: depsutil.CommonDependencies{
		Logger:     func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
		LogOptions: func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
			return llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-test"}}, nil
		},
		CreateLLMClient:   func(llmutil.ResolvedRoute) (llm.Client, error) { return stubSlackCmdLLM{}, nil },
		Registry:          func() *tools.Registry { return tools.NewRegistry() },
		AwarenessRegistry: func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
	}})
	cmd.SetArgs(nil)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true

	err := cmd.ExecuteContext(ctx)
	if err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Fatalf("morph slack with refused token = %v, want invalid_auth error", err)
	}
	if strings.Contains(err.Error(), "xoxb-bad-cli-token") || strings.Contains(err.Error(), "xapp-bad-cli-token") {
		t.Fatalf("morph slack error leaked token: %q", err.Error())
	}
}
