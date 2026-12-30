package linecmd

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/llmconfig"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/quailyquaily/mistermorph/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var lineEnvNames = []string{
	"LINE_CHANNEL_ACCESS_TOKEN", "LINE_CHANNEL_SECRET",
	"MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN", "MISTER_MORPH_LINE_CHANNEL_SECRET",
}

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

// `morph line` names the program's own plugin, never a target to look up, and serves the webhook
// where the Go runtime did: on 127.0.0.1:18080, with /line/webhook as a further path.
func TestRunOptionsNameTheBuiltinPlugin(t *testing.T) {
	resetViper(t)
	o := runOptions(parsed(t))
	if o.Builtin != "channel-line" || o.Target != "" {
		t.Fatalf("Builtin = %q, Target = %q; want the built-in channel-line and no target", o.Builtin, o.Target)
	}
	if len(o.Set) != 0 || o.GroupTriggerMode != "" {
		t.Fatalf("without flags nothing overrides the plugin's settings: Set %v, mode %q", o.Set, o.GroupTriggerMode)
	}
	if !o.RecordUntriggered || o.MaxConcurrency != configdefaults.DefaultChannelMaxConcurrency {
		t.Fatalf("defaults = %+v", o)
	}
	if o.WebhookListen != "127.0.0.1:18080" || len(o.WebhookAliases) != 1 || o.WebhookAliases["/line/webhook"] != "line" {
		t.Fatalf("webhook = %q, aliases %v", o.WebhookListen, o.WebhookAliases)
	}
}

// The flags the Go runtime had still work: they become settings of the plugin for this run.
func TestRunOptionsMapFlagsToPluginSettings(t *testing.T) {
	resetViper(t)
	o := runOptions(parsed(t,
		"--line-channel-access-token", " token-flag ", "--line-channel-secret", "secret-flag",
		"--line-allowed-group-id", "C1", "--line-allowed-group-id", " C2 ",
		"--line-group-trigger-mode", "smart", "--line-base-url", "https://line.example",
		"--line-task-timeout", "90s", "--line-max-concurrency", "5",
		"--line-addressing-confidence-threshold", "0.8", "--line-addressing-interject-threshold", "0.9",
		"--line-webhook-listen", "127.0.0.1:19090", "--line-webhook-path", "/hooks/line",
		"--inspect-prompt", "--inspect-request",
	))
	want := []string{"channel_access_token=token-flag", "channel_secret=secret-flag", "base_url=https://line.example", "allowed_group_ids=C1,C2"}
	if strings.Join(o.Set, " ") != strings.Join(want, " ") {
		t.Fatalf("Set = %v, want %v", o.Set, want)
	}
	if o.GroupTriggerMode != "smart" || o.TaskTimeout != 90*time.Second || o.MaxConcurrency != 5 ||
		o.AddressingConfidenceThreshold != 0.8 || o.AddressingInterjectThreshold != 0.9 || !o.InspectPrompt || !o.InspectRequest {
		t.Fatalf("run options = %+v", o)
	}
	if o.WebhookListen != "127.0.0.1:19090" || o.WebhookAliases["/hooks/line"] != "line" {
		t.Fatalf("webhook = %q, aliases %v", o.WebhookListen, o.WebhookAliases)
	}
}

// The line.* keys that configure the run and not the plugin are still read.
func TestRunOptionsReadLegacyRunKeys(t *testing.T) {
	resetViper(t)
	viper.Set("line.task_timeout", "45s")
	viper.Set("line.max_concurrency", 3)
	viper.Set("line.serve_listen", "127.0.0.1:8790")
	viper.Set("line.record_untriggered", false)
	viper.Set("line.addressing_confidence_threshold", 0.7)
	viper.Set("line.addressing_interject_threshold", 0.75)
	viper.Set("line.webhook_listen", "0.0.0.0:28080")
	viper.Set("line.webhook_path", "/callbacks/line")
	// The credentials and the allowlist are not passed on from here: the run finds them, under
	// the plugin's own settings.
	viper.Set("line.channel_access_token", "token-config")
	viper.Set("line.allowed_group_ids", []string{"C9"})
	o := runOptions(parsed(t))
	if o.TaskTimeout != 45*time.Second || o.MaxConcurrency != 3 || o.ServerListen != "127.0.0.1:8790" || o.RecordUntriggered ||
		o.AddressingConfidenceThreshold != 0.7 || o.AddressingInterjectThreshold != 0.75 {
		t.Fatalf("run options = %+v", o)
	}
	if o.WebhookListen != "0.0.0.0:28080" || o.WebhookAliases["/callbacks/line"] != "line" {
		t.Fatalf("webhook = %q, aliases %v", o.WebhookListen, o.WebhookAliases)
	}
	if len(o.Set) != 0 {
		t.Fatalf("config keys were turned into overrides: %v", o.Set)
	}
	// A flag wins over its key.
	if o := runOptions(parsed(t, "--line-task-timeout", "10s", "--line-webhook-path", "/flag")); o.TaskTimeout != 10*time.Second || o.WebhookAliases["/flag"] != "line" {
		t.Fatalf("flag over key: %+v", o)
	}
}

// The command itself, run in a folder that holds a plugin called channel-line and with another
// plugin installed that claims LINE: it runs neither. With no credentials anywhere it stops at
// the program's own plugin's required settings, which neither of the others has.
func TestCommandRunsTheBuiltinPluginOnly(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)
	for _, name := range lineEnvNames {
		t.Setenv(name, "")
	}

	writeClaimant := func(root, name string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(dir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name": "` + name + `", "description": "Not the program's LINE.", "channel": {"id": "line", "entry": "channel.js", "capabilities": ["dm"]}}`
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
	writeClaimant(cwd, "channel-line")
	t.Chdir(cwd)
	installed := writeClaimant(t.TempDir(), "my-line")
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
		t.Fatal("morph line ran without credentials")
	}
	for _, want := range []string{`plugin "channel-line" is missing required configuration`, "channel_access_token (or $LINE_CHANNEL_ACCESS_TOKEN)", "channel_secret (or $LINE_CHANNEL_SECRET)"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "CLAIMANT") {
		t.Fatalf("a claimant ran: %v", err)
	}
}

type stubLineCmdLLM struct{}

func (stubLineCmdLLM) Chat(context.Context, llm.Request) (llm.Result, error) {
	return llm.Result{Text: `{"type":"final","output":"ok"}`}, nil
}

func lineCommand() *cobra.Command {
	cmd := NewCommand(Dependencies{Dependencies: depsutil.CommonDependencies{
		Logger:     func() (*slog.Logger, error) { return slog.New(slog.NewTextHandler(io.Discard, nil)), nil },
		LogOptions: func() agent.LogOptions { return agent.LogOptions{} },
		ResolveLLMRoute: func(string) (llmutil.ResolvedRoute, error) {
			return llmutil.ResolvedRoute{ClientConfig: llmconfig.ClientConfig{Provider: "openai", Model: "gpt-test"}}, nil
		},
		CreateLLMClient:   func(llmutil.ResolvedRoute) (llm.Client, error) { return stubLineCmdLLM{}, nil },
		Registry:          func() *tools.Registry { return tools.NewRegistry() },
		AwarenessRegistry: func() *tools.Registry { return tools.NewRegistry() },
		PromptSpec: func(context.Context, *slog.Logger, agent.LogOptions, string, llm.Client, string, []string) (agent.PromptSpec, []string, error) {
			return agent.DefaultPromptSpec(), nil, nil
		},
	}})
	cmd.SetArgs(nil)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	return cmd
}

// A setup of the Go runtime, untouched: the credentials in line.* and MISTER_MORPH_LINE_*, and
// LINE told to call /line/webhook on line.webhook_listen. `morph line` takes a signed request
// there and at /webhooks/channel/line, answers both senders' commands, and refuses a request that is not
// signed with the channel secret at either path.
func TestMorphLineServesTheLegacyWebhookPathAndThePluginOne(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)
	for _, name := range lineEnvNames {
		t.Setenv(name, "")
	}
	const token, secret = "legacy-access-token-0123456789", "legacy-channel-secret"
	t.Setenv("MISTER_MORPH_LINE_CHANNEL_SECRET", secret)

	var mu sync.Mutex
	replies := map[string]string{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"Authentication failed"}`)
			return
		}
		switch r.URL.Path {
		case "/v2/bot/info":
			_, _ = io.WriteString(w, `{"userId":"Ubot","basicId":"@morph","displayName":"Morph"}`)
		case "/v2/bot/message/reply":
			var body struct {
				ReplyToken string `json:"replyToken"`
				Messages   []struct {
					Text string `json:"text"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if len(body.Messages) > 0 {
				replies[body.ReplyToken] = body.Messages[0].Text
			}
			mu.Unlock()
			_, _ = io.WriteString(w, `{"sentMessages":[{"id":"out-1"}]}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(api.Close)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := probe.Addr().String()
	_ = probe.Close()

	viper.Set("file_state_dir", stateDir)
	viper.Set("file_cache_dir", t.TempDir())
	viper.Set("contacts.agent_link.enabled", false)
	viper.Set("line.base_url", api.URL)
	viper.Set("line.channel_access_token", token)
	viper.Set("line.webhook_listen", listen)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- lineCommand().ExecuteContext(ctx) }()

	post := func(path, signWith, user, replyToken string) int {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"destination": "Ubot", "events": []any{map[string]any{
			"type": "message", "mode": "active", "timestamp": time.Now().UnixMilli(), "webhookEventId": "evt-" + replyToken,
			"replyToken": replyToken,
			"source":     map[string]any{"type": "user", "userId": user},
			"message":    map[string]any{"id": "msg-" + replyToken, "type": "text", "text": "/help"},
		}}})
		mac := hmac.New(sha256.New, []byte(signWith))
		mac.Write(body)
		req, _ := http.NewRequest(http.MethodPost, "http://"+listen+path, strings.NewReader(string(body)))
		req.Header.Set("X-Line-Signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0
		}
		defer res.Body.Close()
		return res.StatusCode
	}

	// The webhook answers 404 until the channel is up.
	deadline := time.Now().Add(20 * time.Second)
	for post("/line/webhook", "not the secret", "Uprobe", "probe") != http.StatusUnauthorized {
		select {
		case runErr := <-done:
			t.Fatalf("morph line stopped: %v", runErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the legacy webhook path never answered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code := post("/webhooks/channel/line", "not the secret", "Uprobe", "probe2"); code != http.StatusUnauthorized {
		t.Fatalf("an unsigned request at the plugin's path = %d, want 401", code)
	}
	if code := post("/line/webhook", secret, "U1", "rt-legacy"); code != http.StatusOK {
		t.Fatalf("a signed request at /line/webhook = %d, want 200", code)
	}
	if code := post("/webhooks/channel/line", secret, "U2", "rt-plugin"); code != http.StatusOK {
		t.Fatalf("a signed request at /webhooks/channel/line = %d, want 200", code)
	}
	if code := post("/line/webhooks", secret, "U3", "rt-other"); code != http.StatusNotFound {
		t.Fatalf("a path that is neither = %d, want 404", code)
	}
	for {
		mu.Lock()
		legacy, plugin, other, probes := replies["rt-legacy"], replies["rt-plugin"], replies["rt-other"], replies["probe"]+replies["probe2"]
		mu.Unlock()
		if legacy != "" && plugin != "" {
			// /help is answered by the runtime itself, with the reply token of each event.
			if !strings.Contains(legacy, "/help") || plugin != legacy || other != "" || probes != "" {
				t.Fatalf("replies = %q, %q; other %q, unsigned %q", legacy, plugin, other, probes)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("replies after the deadline: legacy %q, plugin %q", legacy, plugin)
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case runErr := <-done:
		if runErr != nil && !strings.Contains(runErr.Error(), "context canceled") {
			t.Fatalf("morph line exited with %v", runErr)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("morph line did not stop")
	}
}

// Standalone `morph line` fails promptly when LINE refuses the channel access token, and does not
// show it.
func TestMorphLineFailsFastOnRefusedToken(t *testing.T) {
	resetViper(t)
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	t.Setenv(plugins.EnvStateDir, stateDir)
	for _, name := range lineEnvNames {
		t.Setenv(name, "")
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"Authentication failed. Confirm that the access token in the authorization header is valid."}`)
	}))
	t.Cleanup(api.Close)

	viper.Set("file_state_dir", stateDir)
	viper.Set("file_cache_dir", t.TempDir())
	viper.Set("contacts.agent_link.enabled", false)
	viper.Set("line.base_url", api.URL)
	viper.Set("line.channel_access_token", "bad-cli-access-token")
	viper.Set("line.channel_secret", "bad-cli-secret")
	viper.Set("line.webhook_listen", "127.0.0.1:0")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := lineCommand().ExecuteContext(ctx)
	if err == nil || !strings.Contains(err.Error(), "Authentication failed") {
		t.Fatalf("morph line with a refused token = %v, want LINE's error", err)
	}
	if strings.Contains(err.Error(), "bad-cli-access-token") || strings.Contains(err.Error(), "bad-cli-secret") {
		t.Fatalf("the error shows a credential: %q", err.Error())
	}
}
