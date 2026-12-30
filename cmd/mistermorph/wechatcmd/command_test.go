package wechatcmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func execute(t *testing.T, d Dependencies, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := NewCommand(d)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := cmd.ExecuteContext(ctx)
	return out.String(), err
}

// `morph wechat` runs the built-in channel-wechat plugin, with the flags and the wechat.* config
// keys the Go runtime had.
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
	if plain.Builtin != "channel-wechat" || plain.Target != "" || len(plain.Set) != 0 || plain.TaskTimeout != 0 || plain.MaxConcurrency != 0 || plain.InspectPrompt {
		t.Fatalf("without flags or config = %+v", plain)
	}

	viper.Set("wechat.bot_token", "config-token")
	viper.Set("wechat.task_timeout", 3*time.Minute)
	viper.Set("wechat.max_concurrency", 4)
	viper.Set("wechat.serve_listen", " 127.0.0.1:8799 ")
	fromConfig := runOptions(parse())
	// The token in wechat.bot_token is found by the run itself, behind the plugin's own settings.
	if len(fromConfig.Set) != 0 || fromConfig.TaskTimeout != 3*time.Minute || fromConfig.MaxConcurrency != 4 || fromConfig.ServerListen != "127.0.0.1:8799" {
		t.Fatalf("from wechat.* config = %+v", fromConfig)
	}

	fromFlags := runOptions(parse("--wechat-bot-token", " flag-token ", "--wechat-task-timeout", "90s", "--wechat-max-concurrency", "2", "--inspect-prompt", "--inspect-request"))
	if !slices.Equal(fromFlags.Set, []string{"bot_token=flag-token"}) || fromFlags.TaskTimeout != 90*time.Second || fromFlags.MaxConcurrency != 2 ||
		!fromFlags.InspectPrompt || !fromFlags.InspectRequest {
		t.Fatalf("from flags = %+v", fromFlags)
	}
}

func TestCommandNeedsRuntimeDependencies(t *testing.T) {
	_, err := execute(t, Dependencies{}, "")
	if err == nil || !strings.Contains(err.Error(), "channel runtime dependencies are unavailable") {
		t.Fatalf("Execute() = %v", err)
	}
}

func cleanState(t *testing.T) {
	t.Helper()
	plugins.BuiltinsForTest(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	t.Setenv("WECHAT_BOT_TOKEN", "")
	t.Setenv(wechatlegacy.TokenEnv, "")
	t.Setenv(plugins.EnvStateDir, "")
	viper.Set("file_state_dir", t.TempDir())
}

// With no bot bound, the run ends at once with an error that says how to bind one: it neither
// starts the channel nor panics.
func TestRunWithoutABotSaysToLogIn(t *testing.T) {
	cleanState(t)
	deps := Dependencies{ChannelDependencies: pluginscmd.ChannelDependencies{
		Dependencies: depsutil.CommonDependencies{
			ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) { return llmutil.ResolvedRoute{}, nil },
		},
	}}
	_, err := execute(t, deps, "")
	if err == nil || !errors.Is(err, pluginscmd.ErrChannelNotConfigured) {
		t.Fatalf("Execute() = %v; want the not-configured error", err)
	}
	for _, want := range []string{"bot_token (or $WECHAT_BOT_TOKEN)", "morph wechat login", "MISTER_MORPH_WECHAT_BOT_TOKEN"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("Execute() = %v; want it to mention %q", err, want)
		}
	}
	// An empty flag is no token either.
	if _, err := execute(t, deps, "", "--wechat-bot-token", "  "); err == nil || !errors.Is(err, pluginscmd.ErrChannelNotConfigured) {
		t.Fatalf("Execute(--wechat-bot-token '  ') = %v", err)
	}
}

// The run is given the built-in plugin and the flag's token.
func TestRunPassesTheFlagTokenToThePlugin(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	var got pluginscmd.ChannelRun
	previous := runChannel
	runChannel = func(_ context.Context, _ pluginscmd.ChannelDependencies, in pluginscmd.ChannelRun) error {
		got = in
		return nil
	}
	t.Cleanup(func() { runChannel = previous })
	if _, err := execute(t, Dependencies{}, "", "--wechat-bot-token", "tok"); err != nil {
		t.Fatal(err)
	}
	if got.Builtin != wechatlegacy.PluginName || !slices.Equal(got.Set, []string{"bot_token=tok"}) {
		t.Fatalf("run = %+v", got)
	}
}

// wechatHosts sends every request for the iLink hosts to the test's server.
type wechatHosts struct {
	target *url.URL
	base   http.RoundTripper
}

func (h wechatHosts) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = h.target.Scheme, h.target.Host
	return h.base.RoundTrip(clone)
}

// `morph wechat login` is the plugin's QR sign-in: it prints the link to scan, asks for the
// verification code, and saves the bot as the plugin's settings; `morph wechat logout` clears it
// and the bot of an older version in the config file.
func TestLoginAsksForTheVerificationCodeAndLogoutClears(t *testing.T) {
	cleanState(t)
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "get_bot_qrcode") {
			_, _ = io.WriteString(w, `{"qrcode":"Q","qrcode_img_content":"https://qr.example.test/Q"}`)
			return
		}
		polls++
		switch {
		case polls == 1:
			_, _ = io.WriteString(w, `{"status":"need_verifycode"}`)
		case r.URL.Query().Get("verify_code") == "246810":
			_, _ = io.WriteString(w, `{"status":"confirmed","bot_token":"T0KEN-0f-the-b0t","ilink_bot_id":"bot@im.bot","baseurl":"https://api.example.test"}`)
		default:
			t.Errorf("poll %d without the code: %s", polls, r.URL.RawQuery)
			_, _ = io.WriteString(w, `{"status":"expired"}`)
		}
	}))
	defer server.Close()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	plugins.LoginHTTPClientForTest(t, &http.Client{Transport: wechatHosts{target: target, base: http.DefaultTransport}})

	out, err := execute(t, Dependencies{}, "246810\n", "login")
	if err != nil {
		t.Fatalf("login = %v; output: %s", err, out)
	}
	for _, want := range []string{"https://qr.example.test/Q", "Verification code:", "Signed in as bot@im.bot.", "Start it with: morph wechat"} {
		if !strings.Contains(out, want) {
			t.Fatalf("login output lacks %q: %s", want, out)
		}
	}
	if strings.Contains(out, "T0KEN-0f-the-b0t") {
		t.Fatalf("login printed the token: %s", out)
	}
	store := plugins.NewStore(viper.GetString("file_state_dir"))
	plugin, err := wechatlegacy.LoadPlugin(store)
	if err != nil {
		t.Fatal(err)
	}
	values, _, missing, err := store.ResolveRuntimeConfig(context.Background(), plugin)
	if err != nil || len(missing) != 0 || values["bot_token"] != "T0KEN-0f-the-b0t" || values["bot_id"] != "bot@im.bot" || values["base_url"] != "https://api.example.test" {
		t.Fatalf("saved settings = %v, missing %v, err %v", values, missing, err)
	}

	// The sign-out clears the older bot from the config file too, and names every bot token the
	// environment still gives: the plugin's own variable as well as the Go runtime's.
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("wechat:\n  bot_token: older-token\n  bot_id: older@im.bot\n  max_concurrency: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logout := Dependencies{ChannelDependencies: pluginscmd.ChannelDependencies{ConfigPath: func() (string, error) { return configPath, nil }}}
	t.Setenv("WECHAT_BOT_TOKEN", "still-here")
	out, err = execute(t, logout, "", "logout")
	if err != nil || !strings.Contains(out, "Disconnected.") || !strings.Contains(out, "WECHAT_BOT_TOKEN is still set in the environment") || strings.Contains(out, "MISTER_MORPH_WECHAT_BOT_TOKEN") {
		t.Fatalf("logout with WECHAT_BOT_TOKEN = %v; output: %s", err, out)
	}
	if raw, _ := os.ReadFile(configPath); strings.Contains(string(raw), "older-token") || strings.Contains(string(raw), "older@im.bot") || !strings.Contains(string(raw), "max_concurrency: 3") {
		t.Fatalf("config after the logout:\n%s", raw)
	}
	t.Setenv(wechatlegacy.TokenEnv, "still-here")
	out, err = execute(t, logout, "", "logout")
	if err != nil || !strings.Contains(out, "WECHAT_BOT_TOKEN and MISTER_MORPH_WECHAT_BOT_TOKEN are still set in the environment") {
		t.Fatalf("logout with both variables = %v; output: %s", err, out)
	}
	t.Setenv("WECHAT_BOT_TOKEN", "")
	out, err = execute(t, logout, "", "logout")
	if err != nil || !strings.Contains(out, "MISTER_MORPH_WECHAT_BOT_TOKEN is still set in the environment") {
		t.Fatalf("logout with MISTER_MORPH_WECHAT_BOT_TOKEN = %v; output: %s", err, out)
	}
	t.Setenv(wechatlegacy.TokenEnv, "")
	plugin, err = wechatlegacy.LoadPlugin(store)
	if err != nil {
		t.Fatal(err)
	}
	values, _, missing, err = store.ResolveRuntimeConfig(context.Background(), plugin)
	if err != nil || !slices.Contains(missing, "bot_token") || values["bot_id"] != nil && values["bot_id"] != "" {
		t.Fatalf("after logout: settings = %v, missing %v, err %v", values, missing, err)
	}
}

// Standard input at its end when WeChat asks for a verification code: the sign-in stops with an
// error at the first code it cannot read, and does not ask again.
func TestLoginStopsWhenTheCodeCannotBeRead(t *testing.T) {
	cleanState(t)
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "get_bot_qrcode") {
			_, _ = io.WriteString(w, `{"qrcode":"Q","qrcode_img_content":"https://qr.example.test/Q"}`)
			return
		}
		polls++
		_, _ = io.WriteString(w, `{"status":"need_verifycode"}`)
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	plugins.LoginHTTPClientForTest(t, &http.Client{Transport: wechatHosts{target: target, base: http.DefaultTransport}})

	out, err := execute(t, Dependencies{}, "", "login")
	if err == nil || pluginscmd.ExitCode(err) != 1 || !strings.Contains(err.Error(), "needs a verification code") {
		t.Fatalf("login = %v; output: %s", err, out)
	}
	if polls > 2 || strings.Count(out, "Verification code:") != 1 {
		t.Fatalf("login kept asking: %d polls; output: %s", polls, out)
	}
}
