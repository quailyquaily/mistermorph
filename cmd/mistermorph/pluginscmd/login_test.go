package pluginscmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/spf13/viper"
)

// loginKeyring is a keyring in memory, so that a test never touches the machine's.
type loginKeyring struct {
	mu      sync.Mutex
	entries map[string]string
}

func (k *loginKeyring) Get(_ context.Context, id string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.entries[id]
	if !ok {
		return nil, secref.ErrOSSecretNotFound
	}
	return []byte(v), nil
}

func (k *loginKeyring) Put(_ context.Context, id, _ string, value []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.entries[id] = string(value)
	return nil
}

func (k *loginKeyring) Delete(_ context.Context, id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.entries, id)
	return nil
}

const loginCLISecret = "tok_cli_1a2b3c4d5e"

const loginCLIModule = `
export async function run(host) {}
export async function sendText(host, req) { return {}; }
export function loginStart(host) {
  const short = ["short", "late"].includes(String(host.config.outcome || ""));
  return { state: { step: 0 }, authUrl: "https://login.example/device", userCode: "AB-12", message: "Use the phone app.", expiresInSec: short ? 1 : 60 };
}
export async function loginPoll(host, req) {
  const outcome = String(host.config.outcome || "");
  const step = Number(req.state.step || 0);
  await host.storage.set("polls", Number((await host.storage.get("polls")) || 0) + 1);
  if (outcome === "late" && step === 1) return { status: "confirmed", account: "bot-late", secrets: { bot_token: "` + loginCLISecret + `" } };
  if (step === 0) return { status: "wait", state: { step: 1 } };
  if (step === 1) return { status: "scanned", state: { step: 2 } };
  if (outcome === "expired") return { status: "expired" };
  if (outcome === "error") return { status: "error", message: "The account is locked" };
  if (req.verifyCode !== "246810") return { status: "need_code", message: "A code was sent to your phone." };
  return { status: "confirmed", account: "bot-7", secrets: { bot_token: "` + loginCLISecret + `" } };
}
export async function loginLogout(host) {}
`

func setupLoginCLI(t *testing.T) (*plugins.Store, *loginKeyring) {
	t.Helper()
	state := t.TempDir()
	keyring := &loginKeyring{entries: map[string]string{}}
	open := func() *plugins.Store {
		return plugins.NewStore(state).WithSecretStore(keyring, secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, keyring))
	}
	previous, every := newLoginStore, loginPollEvery
	newLoginStore, loginPollEvery = open, time.Millisecond
	t.Cleanup(func() { newLoginStore, loginPollEvery = previous, every })

	write := func(root, manifest, module string) {
		for path, body := range map[string]string{filepath.Join(".morph-plugin", "plugin.json"): manifest, "channel.js": module} {
			full := filepath.Join(root, path)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	store := open()
	for manifest, module := range map[string]string{
		`{"name":"code-chat","title":"Code Chat","channel":{"id":"code_chat","entry":"channel.js","login":{"mode":"code","account_key":"account","secret_key":"bot_token","description":"Sign in with the Code Chat app."}},
  "config":[{"key":"bot_token","type":"secret"},{"key":"account","type":"string"},{"key":"outcome","type":"string"}]}`: loginCLIModule,
		`{"name":"plain-chat","channel":{"id":"plain_chat","entry":"channel.js"}}`: "export async function run(host) {}\nexport async function sendText(host, req) {}\n",
	} {
		root := t.TempDir()
		write(root, manifest, module)
		if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: root, FromPerson: true}); err != nil {
			t.Fatal(err)
		}
	}
	return store, keyring
}

// lateReader gives text once, after a wait.
type lateReader struct {
	after time.Duration
	text  string
	done  bool
}

func (r *lateReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	time.Sleep(r.after)
	r.done = true
	return copy(p, r.text), nil
}

func runLoginCLI(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	return runLoginCLIFrom(t, strings.NewReader(stdin), args...)
}

func runLoginCLIFrom(t *testing.T, stdin io.Reader, args ...string) (string, error) {
	t.Helper()
	cmd := New()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(stdin)
	cmd.SetArgs(append([]string{"login"}, args...))
	err := cmd.Execute()
	if strings.Contains(out.String(), loginCLISecret) {
		t.Fatalf("the command printed the secret:\n%s", out.String())
	}
	return out.String(), err
}

func loginCLISignedIn(t *testing.T, store *plugins.Store) (bool, any) {
	t.Helper()
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		if rec.Name == "code-chat" {
			p, err := store.Load(rec)
			if err != nil {
				t.Fatal(err)
			}
			snap := store.ConfigSnapshotOf(p)
			return snap.Secrets["bot_token"].Configured, snap.Values["account"]
		}
	}
	t.Fatal("code-chat is not installed")
	return false, nil
}

// loginCLIPolls is how many times code-chat's loginPoll ran: the module counts in its storage.
func loginCLIPolls(t *testing.T, store *plugins.Store) int {
	t.Helper()
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		if rec.Name != "code-chat" {
			continue
		}
		p, err := store.Load(rec)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(p.DataDir, "channel_login_state.json"))
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		var kept map[string]any
		if err := json.Unmarshal(raw, &kept); err != nil {
			t.Fatalf("%v: %s", err, raw)
		}
		polls, _ := kept["polls"].(float64)
		return int(polls)
	}
	t.Fatal("code-chat is not installed")
	return 0
}

func TestPluginsLogin(t *testing.T) {
	t.Run("signs in by the channel's ID, asks for the code, saves, and signs out", func(t *testing.T) {
		store, keyring := setupLoginCLI(t)
		out, err := runLoginCLI(t, "246810\n", "code_chat")
		if err != nil {
			t.Fatalf("login: %v\n%s", err, out)
		}
		for _, want := range []string{
			"Sign in to Code Chat", "Sign in with the Code Chat app.", "Open: https://login.example/device", "Code: AB-12",
			"Use the phone app.", "Scanned. Confirm the sign-in on your phone.", "A code was sent to your phone.",
			"Verification code: ", "Signed in as bot-7.",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("the output lacks %q:\n%s", want, out)
			}
		}
		if signedIn, account := loginCLISignedIn(t, store); !signedIn || account != "bot-7" || len(keyring.entries) != 1 {
			t.Fatalf("signed in = %v, account = %v, keyring = %d", signedIn, account, len(keyring.entries))
		}

		out, err = runLoginCLI(t, "", "code-chat", "--logout")
		if err != nil || !strings.Contains(out, "Signed out of code-chat.") {
			t.Fatalf("logout: %v\n%s", err, out)
		}
		if signedIn, account := loginCLISignedIn(t, store); signedIn || account != nil || len(keyring.entries) != 0 {
			t.Fatalf("after the logout: signed in = %v, account = %v, keyring = %d", signedIn, account, len(keyring.entries))
		}
	})

	t.Run("without a code on standard input it says so", func(t *testing.T) {
		store, _ := setupLoginCLI(t)
		out, err := runLoginCLI(t, "", "code-chat")
		if err == nil || ExitCode(err) != 1 || !strings.Contains(err.Error(), "needs a verification code") {
			t.Fatalf("err = %v\n%s", err, out)
		}
		if signedIn, _ := loginCLISignedIn(t, store); signedIn {
			t.Error("signed in without the code")
		}
	})

	for outcome, want := range map[string]string{"expired": "the sign-in expired: start again.", "error": "the sign-in failed: The account is locked"} {
		t.Run("ends with 1 when the sign-in is "+outcome, func(t *testing.T) {
			store, _ := setupLoginCLI(t)
			if err := store.SetConfig(context.Background(), "code-chat", plugins.ConfigUpdate{Values: map[string]any{"outcome": outcome}}); err != nil {
				t.Fatal(err)
			}
			out, err := runLoginCLI(t, "246810\n", "code-chat")
			if err == nil || ExitCode(err) != 1 || err.Error() != want {
				t.Fatalf("err = %v, want %q\n%s", err, want, out)
			}
			if signedIn, _ := loginCLISignedIn(t, store); signedIn {
				t.Error("signed in")
			}
		})
	}

	// The sign-in lasts one second here. The prompt for the code does not outlast it: a code that
	// comes late, or never, is not polled with, and nothing is saved.
	for name, stdin := range map[string]func(t *testing.T) io.Reader{
		"nothing is typed": func(t *testing.T) io.Reader {
			reader, writer := io.Pipe()
			t.Cleanup(func() { writer.Close() })
			return reader
		},
		"the code is typed late": func(t *testing.T) io.Reader {
			return &lateReader{after: 1500 * time.Millisecond, text: "246810\n"}
		},
	} {
		t.Run("the prompt for the code ends with the sign-in when "+name, func(t *testing.T) {
			store, keyring := setupLoginCLI(t)
			if err := store.SetConfig(context.Background(), "code-chat", plugins.ConfigUpdate{Values: map[string]any{"outcome": "short"}}); err != nil {
				t.Fatal(err)
			}
			began := time.Now()
			out, err := runLoginCLIFrom(t, stdin(t), "code-chat")
			if err == nil || ExitCode(err) != 1 || !strings.Contains(err.Error(), "expired before a verification code was typed") {
				t.Fatalf("err = %v\n%s", err, out)
			}
			if took := time.Since(began); took > 20*time.Second {
				t.Errorf("the prompt waited %s past a sign-in of one second", took)
			}
			if !strings.Contains(out, "Verification code: ") {
				t.Errorf("the code was not asked for:\n%s", out)
			}
			// Past the late reader's delay, so a poll with its code would have been made by now.
			time.Sleep(700 * time.Millisecond)
			if signedIn, _ := loginCLISignedIn(t, store); signedIn || len(keyring.entries) != 0 {
				t.Errorf("signed in past the sign-in's time: keyring = %d", len(keyring.entries))
			}
		})
	}

	// The sign-in lasts one second and the wait between two polls is longer: the poll that would
	// come after it, and would be confirmed, is not made.
	t.Run("no poll is made past the sign-in's time", func(t *testing.T) {
		store, keyring := setupLoginCLI(t)
		loginPollEvery = 1500 * time.Millisecond
		if err := store.SetConfig(context.Background(), "code-chat", plugins.ConfigUpdate{Values: map[string]any{"outcome": "late"}}); err != nil {
			t.Fatal(err)
		}
		out, err := runLoginCLI(t, "", "code-chat")
		if err == nil || ExitCode(err) != 1 || err.Error() != "the sign-in expired: start again" {
			t.Fatalf("err = %v\n%s", err, out)
		}
		if strings.Contains(out, "Signed in") {
			t.Errorf("signed in:\n%s", out)
		}
		if signedIn, account := loginCLISignedIn(t, store); signedIn || account != nil || len(keyring.entries) != 0 {
			t.Errorf("signed in past the sign-in's time: account = %v, keyring = %d", account, len(keyring.entries))
		}
		if polls := loginCLIPolls(t, store); polls != 1 {
			t.Errorf("loginPoll ran %d times, want once: before the sign-in's time was up", polls)
		}
	})

	// As the Console's routes: with plugins.enabled false a sign-in does not start, a sign-out
	// still clears what is saved.
	t.Run("with plugins switched off", func(t *testing.T) {
		store, keyring := setupLoginCLI(t)
		if out, err := runLoginCLI(t, "246810\n", "code-chat"); err != nil {
			t.Fatalf("login: %v\n%s", err, out)
		}
		before := loginCLIPolls(t, store)
		viper.Set("plugins.enabled", false)
		t.Cleanup(func() { viper.Set("plugins.enabled", nil) })
		out, err := runLoginCLI(t, "246810\n", "code-chat")
		if err == nil || !strings.Contains(err.Error(), "plugins are switched off") || strings.Contains(out, "Open:") {
			t.Fatalf("err = %v\n%s", err, out)
		}
		if polls := loginCLIPolls(t, store); polls != before {
			t.Errorf("loginPoll ran with plugins switched off: %d -> %d", before, polls)
		}
		if out, err = runLoginCLI(t, "", "code-chat", "--logout"); err != nil || !strings.Contains(out, "Signed out of code-chat.") {
			t.Fatalf("logout: %v\n%s", err, out)
		}
		if signedIn, _ := loginCLISignedIn(t, store); signedIn || len(keyring.entries) != 0 {
			t.Errorf("after the logout: signed in = %v, keyring = %d", signedIn, len(keyring.entries))
		}
		viper.Set("plugins.enabled", nil)
		if pluginsSwitchedOff() {
			t.Error("plugins read as switched off with the setting left out")
		}
	})

	t.Run("targets without a login", func(t *testing.T) {
		setupLoginCLI(t)
		for target, want := range map[string]string{
			"plain-chat": "declares no channel login",
			"plain_chat": "declares no channel login",
			"nobody":     `no installed plugin or channel matches "nobody"`,
		} {
			if out, err := runLoginCLI(t, "", target); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("login %s: err = %v, want %q\n%s", target, err, want, out)
			}
		}
	})
}

// `morph plugins login channel-wechat --logout` signs WeChat out as `morph wechat logout` does: the
// bot an older version left in the config file goes too, or it would be the plugin's again at the
// next start, and a bot token of the environment is named. Another plugin's sign-out leaves the
// config as it is.
func TestPluginsLoginLogoutOfWeChatClearsTheOlderBot(t *testing.T) {
	const older = "llm:\n  provider: openai\nwechat:\n  bot_token: older-token\n  bot_id: older@im.bot\n  base_url: https://older.example.test\n  max_concurrency: 3\n"
	setup := func(t *testing.T) (*plugins.Store, string) {
		t.Helper()
		plugins.BuiltinsForTest(t)
		t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
		t.Setenv(wechatlegacy.PluginTokenEnv, "")
		t.Setenv(wechatlegacy.TokenEnv, "")
		viper.Reset()
		t.Cleanup(viper.Reset)
		store, _ := setupLoginCLI(t)
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(older), 0o600); err != nil {
			t.Fatal(err)
		}
		return store, path
	}
	run := func(t *testing.T, configPath func() (string, error), args ...string) (string, error) {
		t.Helper()
		cmd := NewWithChannel(ChannelDependencies{ConfigPath: configPath})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"login"}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	// standsIn says whether the older bot is still the plugin's: what the next start would run.
	standsIn := func(t *testing.T, store *plugins.Store, path string) bool {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		v := viper.New()
		v.SetConfigType("yaml")
		if err := v.ReadConfig(bytes.NewReader(raw)); err != nil {
			t.Fatal(err)
		}
		p, err := wechatlegacy.LoadPlugin(store)
		if err != nil {
			t.Fatal(err)
		}
		values, _, missing, err := store.ResolveRuntimeConfig(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		_, missing = wechatlegacy.Apply(v, store, p, values, nil, missing)
		return len(missing) == 0
	}

	for _, target := range []string{"channel-wechat", "wechat"} {
		t.Run("by "+target, func(t *testing.T) {
			store, path := setup(t)
			if !standsIn(t, store, path) {
				t.Fatal("the older bot does not stand in before the sign-out")
			}
			out, err := run(t, func() (string, error) { return path, nil }, target, "--logout")
			if err != nil || !strings.Contains(out, "Signed out of channel-wechat.") || strings.Contains(out, "still set") {
				t.Fatalf("logout: %v\n%s", err, out)
			}
			raw, _ := os.ReadFile(path)
			if strings.Contains(string(raw), "older-token") || strings.Contains(string(raw), "older@im.bot") || !strings.Contains(string(raw), "max_concurrency: 3") || !strings.Contains(string(raw), "provider: openai") {
				t.Fatalf("config after the sign-out:\n%s", raw)
			}
			if standsIn(t, store, path) {
				t.Fatal("the older bot still stands in after the sign-out")
			}
		})
	}

	t.Run("the config the run read, when no other is named", func(t *testing.T) {
		store, path := setup(t)
		viper.Set("config", path)
		if out, err := run(t, nil, "channel-wechat", "--logout"); err != nil {
			t.Fatalf("logout: %v\n%s", err, out)
		}
		if standsIn(t, store, path) {
			t.Fatal("the older bot still stands in after the sign-out")
		}
	})

	t.Run("a token of the environment is named", func(t *testing.T) {
		_, path := setup(t)
		t.Setenv(wechatlegacy.PluginTokenEnv, "env-token")
		t.Setenv(wechatlegacy.TokenEnv, "env-token")
		out, err := run(t, func() (string, error) { return path, nil }, "channel-wechat", "--logout")
		if err != nil || !strings.Contains(out, "WECHAT_BOT_TOKEN and MISTER_MORPH_WECHAT_BOT_TOKEN are still set in the environment") {
			t.Fatalf("logout: %v\n%s", err, out)
		}
		if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "older-token") {
			t.Fatalf("config after the sign-out:\n%s", raw)
		}
	})

	t.Run("a config that cannot be found is an error", func(t *testing.T) {
		setup(t)
		out, err := run(t, func() (string, error) { return "", errors.New("no config here") }, "channel-wechat", "--logout")
		if err == nil || !strings.Contains(err.Error(), "no config here") || strings.Contains(out, "Signed out") {
			t.Fatalf("logout: %v\n%s", err, out)
		}
	})

	t.Run("another plugin's sign-out leaves the config", func(t *testing.T) {
		_, path := setup(t)
		t.Setenv(wechatlegacy.TokenEnv, "env-token")
		out, err := run(t, func() (string, error) { return path, nil }, "code-chat", "--logout")
		if err != nil || !strings.Contains(out, "Signed out of code-chat.") || strings.Contains(out, "still set") {
			t.Fatalf("logout: %v\n%s", err, out)
		}
		if raw, _ := os.ReadFile(path); string(raw) != older {
			t.Fatalf("another plugin's sign-out changed the config:\n%s", raw)
		}
	})
}
