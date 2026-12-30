package wechatlegacy

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/spf13/viper"
)

// rootViper is a viper set up as the program's own is (cmd/mistermorph/root.go): defaults, the
// MISTER_MORPH_ prefix and the automatic environment, then the config.
func rootViper(t *testing.T, yaml string) *viper.Viper {
	t.Helper()
	v := viper.New()
	configdefaults.Apply(v)
	v.SetEnvPrefix("MISTER_MORPH")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_", ".", "_"))
	v.AutomaticEnv()
	if yaml != "" {
		v.SetConfigType("yaml")
		if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

// keyring is a keyring in memory, so that a test never touches the machine's.
type keyring struct {
	mu      sync.Mutex
	entries map[string]string
}

func (k *keyring) Get(_ context.Context, id string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.entries[id]
	if !ok {
		return nil, secref.ErrOSSecretNotFound
	}
	return []byte(v), nil
}

func (k *keyring) Put(_ context.Context, id, _ string, value []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.entries[id] = string(value)
	return nil
}

func (k *keyring) Delete(_ context.Context, id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.entries, id)
	return nil
}

func newStore(t *testing.T) *plugins.Store {
	t.Helper()
	ring := &keyring{entries: map[string]string{}}
	return plugins.NewStore(t.TempDir()).WithSecretStore(ring, secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, ring))
}

func clearEnv(t *testing.T) {
	t.Helper()
	t.Setenv(TokenEnv, "")
	t.Setenv("WECHAT_BOT_TOKEN", "")
}

// resolved is what the channel runs with, and what Settings lists beside the plugin's own.
func resolved(t *testing.T, r Reader, store *plugins.Store) (values map[string]any, secrets, missing []string, fallback map[string]any) {
	t.Helper()
	p, err := LoadPlugin(store)
	if err != nil {
		t.Fatalf("LoadPlugin: %v", err)
	}
	values, secrets, missing, err = store.ResolveRuntimeConfig(context.Background(), p)
	if err != nil {
		t.Fatalf("ResolveRuntimeConfig: %v", err)
	}
	secrets, missing = Apply(r, store, p, values, secrets, missing)
	return values, secrets, missing, ConfigFallback(r, store, p)
}

const olderBot = `
wechat:
  bot_token: older-token
  bot_id: older@im.bot
  base_url: https://older.example.test/
`

func TestOlderBotStandsInWhileThePluginHasNoToken(t *testing.T) {
	plugins.BuiltinsForTest(t)

	t.Run("nothing set", func(t *testing.T) {
		clearEnv(t)
		values, secrets, missing, fallback := resolved(t, rootViper(t, ""), newStore(t))
		if !slices.Equal(missing, []string{TokenField}) || len(secrets) != 0 || fallback != nil || values[BaseURLField] != DefaultBaseURL {
			t.Fatalf("values=%v secrets=%v missing=%v fallback=%v", values, secrets, missing, fallback)
		}
	})

	t.Run("the config keys of an older login", func(t *testing.T) {
		clearEnv(t)
		values, secrets, missing, fallback := resolved(t, rootViper(t, olderBot), newStore(t))
		if values[TokenField] != "older-token" || values[BotIDField] != "older@im.bot" || values[BaseURLField] != "https://older.example.test" ||
			!slices.Equal(secrets, []string{"older-token"}) || len(missing) != 0 {
			t.Fatalf("values=%v secrets=%v missing=%v", values, secrets, missing)
		}
		// Settings shows what the channel runs with: the token as set, the bot and host by value.
		if fallback[TokenField] != "older-token" || fallback[BotIDField] != "older@im.bot" || fallback[BaseURLField] != "https://older.example.test" {
			t.Fatalf("fallback = %v", fallback)
		}
	})

	t.Run("the environment variable alone", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(TokenEnv, " env-token ")
		values, secrets, missing, fallback := resolved(t, rootViper(t, ""), newStore(t))
		if values[TokenField] != "env-token" || values[BotIDField] != "" || values[BaseURLField] != DefaultBaseURL ||
			!slices.Equal(secrets, []string{"env-token"}) || len(missing) != 0 {
			t.Fatalf("values=%v secrets=%v missing=%v", values, secrets, missing)
		}
		if _, has := fallback[BotIDField]; has || fallback[TokenField] != "env-token" {
			t.Fatalf("fallback = %v", fallback)
		}
	})

	t.Run("the config key comes before the environment variable", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(TokenEnv, "env-token")
		values, _, _, _ := resolved(t, rootViper(t, olderBot), newStore(t))
		if values[TokenField] != "older-token" {
			t.Fatalf("token = %v", values[TokenField])
		}
	})

	t.Run("a bot ID or host saved for the plugin stays", func(t *testing.T) {
		clearEnv(t)
		store := newStore(t)
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Values: map[string]any{BotIDField: "edited@im.bot", BaseURLField: "https://edited.example.test"},
		}); err != nil {
			t.Fatal(err)
		}
		values, _, missing, fallback := resolved(t, rootViper(t, olderBot), store)
		if values[TokenField] != "older-token" || values[BotIDField] != "edited@im.bot" || values[BaseURLField] != "https://edited.example.test" || len(missing) != 0 {
			t.Fatalf("values=%v missing=%v", values, missing)
		}
		if _, has := fallback[BotIDField]; has {
			t.Fatalf("fallback lists a setting the plugin holds: %v", fallback)
		}
	})

	t.Run("the plugin's own bot takes nothing from the older keys", func(t *testing.T) {
		clearEnv(t)
		store := newStore(t)
		if err := store.SetConfig(context.Background(), PluginName, plugins.ConfigUpdate{
			Secrets: map[string]string{TokenField: "own-token"},
		}); err != nil {
			t.Fatal(err)
		}
		t.Setenv(TokenEnv, "env-token")
		values, secrets, missing, fallback := resolved(t, rootViper(t, olderBot), store)
		if values[TokenField] != "own-token" || values[BaseURLField] != DefaultBaseURL || !slices.Equal(secrets, []string{"own-token"}) || len(missing) != 0 || fallback != nil {
			t.Fatalf("values=%v secrets=%v missing=%v fallback=%v", values, secrets, missing, fallback)
		}
		if id, _ := values[BotIDField].(string); id != "" {
			t.Fatalf("the older bot's ID was mixed in: %v", values)
		}
	})

	t.Run("the plugin's own variable counts as its own", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("WECHAT_BOT_TOKEN", "plugin-env-token")
		values, _, missing, fallback := resolved(t, rootViper(t, olderBot), newStore(t))
		if values[TokenField] != "plugin-env-token" || len(missing) != 0 || fallback != nil {
			t.Fatalf("values=%v missing=%v fallback=%v", values, missing, fallback)
		}
	})
}

func TestOnlyTheBuiltinPluginIsGivenTheOlderBot(t *testing.T) {
	clearEnv(t)
	t.Setenv(TokenEnv, "env-token")
	r := rootViper(t, olderBot)
	store := plugins.NewStore(t.TempDir())
	for name, p := range map[string]*plugins.Plugin{
		"installed under the same name": {Name: PluginName, Builtin: false, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		"another plugin of the channel": {Name: "my-wechat", Builtin: false, Channel: &plugins.ChannelSpec{ID: ChannelID}},
		"another built-in channel":      {Name: "channel-discord", Builtin: true, Channel: &plugins.ChannelSpec{ID: "discord"}},
		"no plugin":                     nil,
	} {
		values := map[string]any{}
		secrets, missing := Apply(r, store, p, values, nil, []string{TokenField})
		if len(values) != 0 || secrets != nil || !slices.Equal(missing, []string{TokenField}) || ConfigFallback(r, store, p) != nil || IsBuiltin(p) {
			t.Fatalf("%s: values=%v secrets=%v missing=%v", name, values, secrets, missing)
		}
	}
	if BotToken(nil) != "env-token" || EnvToken() != "env-token" {
		t.Fatalf("BotToken(nil) = %q", BotToken(nil))
	}
}

func TestLoadPluginBindsOnlyTheBuiltin(t *testing.T) {
	plugins.BuiltinsForTest(t)
	store := plugins.NewStore(t.TempDir())
	p, err := LoadPlugin(store)
	if err != nil || !IsBuiltin(p) || p.Channel.Login == nil {
		t.Fatalf("LoadPlugin() = %+v, %v", p, err)
	}
	if err := store.SetEnabled(PluginName, false); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPlugin(store); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("LoadPlugin() of the disabled plugin = %v", err)
	}
	if _, err := LoadPlugin(nil); err == nil {
		t.Fatal("LoadPlugin(nil) = nil")
	}
}

func TestClearConfigRemovesTheOlderBot(t *testing.T) {
	ctx := context.Background()
	tokenID, err := secref.NewOSSecretID()
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := secref.NewOSSecretID()
	if err != nil {
		t.Fatal(err)
	}
	ring := &keyring{entries: map[string]string{tokenID: "T", otherID: "kept"}}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	before := `llm:
  provider: openai
wechat:
  bot_token: ` + secref.OSSecretRef(tokenID) + `
  bot_id: older@im.bot
  base_url: https://older.example.test
  max_concurrency: 3
telegram:
  bot_token: ` + secref.OSSecretRef(otherID) + `
`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := ClearConfig(ctx, path, ring)
	if err != nil || !changed {
		t.Fatalf("ClearConfig() = %v, %v", changed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	after := string(raw)
	for _, gone := range []string{tokenID, "older@im.bot", "older.example.test"} {
		if strings.Contains(after, gone) {
			t.Fatalf("config still has %q:\n%s", gone, after)
		}
	}
	for _, kept := range []string{"provider: openai", "max_concurrency: 3", otherID} {
		if !strings.Contains(after, kept) {
			t.Fatalf("config lost %q:\n%s", kept, after)
		}
	}
	if _, has := ring.entries[tokenID]; has || ring.entries[otherID] != "kept" {
		t.Fatalf("keyring = %v", ring.entries)
	}

	// Nothing left to clear: the file is not written again.
	info, _ := os.Stat(path)
	if changed, err := ClearConfig(ctx, path, ring); err != nil || changed {
		t.Fatalf("second ClearConfig() = %v, %v", changed, err)
	}
	if again, _ := os.Stat(path); !again.ModTime().Equal(info.ModTime()) {
		t.Fatal("a config with no older bot was rewritten")
	}
	// A config that does not exist, and no config at all, are left alone.
	if changed, err := ClearConfig(ctx, filepath.Join(dir, "none.yaml"), ring); err != nil || changed {
		t.Fatalf("ClearConfig(missing file) = %v, %v", changed, err)
	}
	if changed, err := ClearConfig(ctx, "  ", ring); err != nil || changed {
		t.Fatalf("ClearConfig(no path) = %v, %v", changed, err)
	}
	// A plain token in the file is removed with no keyring at all.
	plain := filepath.Join(dir, "plain.yaml")
	if err := os.WriteFile(plain, []byte("wechat:\n  bot_token: plain-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := ClearConfig(ctx, plain, nil); err != nil || !changed {
		t.Fatalf("ClearConfig(plain) = %v, %v", changed, err)
	}
	if raw, _ := os.ReadFile(plain); strings.Contains(string(raw), "plain-token") {
		t.Fatalf("plain config = %s", raw)
	}
}
