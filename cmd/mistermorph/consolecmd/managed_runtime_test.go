package consolecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
	"github.com/spf13/viper"
)

func TestManagedRuntimeSupervisorReloadWaitsForPreviousChildren(t *testing.T) {
	oldStarted := make(chan struct{})
	oldCanceled := make(chan struct{})
	releaseOld := make(chan struct{})
	oldCleaned := make(chan struct{})
	newStarted := make(chan struct{})
	newExited := make(chan struct{})
	var newStartedBeforeCleanup atomic.Bool

	supervisor := newManagedRuntimeSupervisor(nil, false, false)
	supervisor.pendingPrepared = &managedRuntimePrepared{
		reader: viper.New(),
		kinds:  []string{"old"},
		children: []managedPreparedRuntime{{
			kind: "old",
			run: func(ctx context.Context) error {
				close(oldStarted)
				<-ctx.Done()
				close(oldCanceled)
				<-releaseOld
				return ctx.Err()
			},
			cleanup: func() { close(oldCleaned) },
		}},
	}
	if err := supervisor.Start(context.Background(), nil); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	select {
	case <-oldStarted:
	case <-time.After(time.Second):
		t.Fatal("old managed runtime did not start")
	}

	next := &managedRuntimePrepared{
		reader: viper.New(),
		kinds:  []string{"new"},
		children: []managedPreparedRuntime{{
			kind: "new",
			run: func(ctx context.Context) error {
				select {
				case <-oldCleaned:
				default:
					newStartedBeforeCleanup.Store(true)
				}
				close(newStarted)
				<-ctx.Done()
				close(newExited)
				return ctx.Err()
			},
		}},
	}
	applyDone := make(chan error, 1)
	go func() {
		applyDone <- supervisor.ApplyPrepared(next)
	}()

	select {
	case <-oldCanceled:
	case <-time.After(time.Second):
		t.Fatal("reload did not cancel the old managed runtime")
	}
	startedEarly := false
	select {
	case <-newStarted:
		startedEarly = true
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseOld)
	select {
	case err := <-applyDone:
		if err != nil {
			t.Fatalf("ApplyPrepared() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ApplyPrepared() did not return after the old runtime exited")
	}
	select {
	case <-newStarted:
	case <-time.After(time.Second):
		t.Fatal("new managed runtime did not start")
	}

	supervisor.Close()
	select {
	case <-newExited:
	case <-time.After(time.Second):
		t.Fatal("new managed runtime did not exit on close")
	}
	if startedEarly {
		t.Error("new managed runtime started before the old runtime exited")
	}
	if newStartedBeforeCleanup.Load() {
		t.Error("new managed runtime started before old cleanup completed")
	}
}

func TestManagedRuntimeSupervisorCloseWaitsForChildren(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	cleaned := make(chan struct{})

	supervisor := newManagedRuntimeSupervisor(nil, false, false)
	supervisor.pendingPrepared = &managedRuntimePrepared{
		reader: viper.New(),
		kinds:  []string{"test"},
		children: []managedPreparedRuntime{{
			kind: "test",
			run: func(ctx context.Context) error {
				close(started)
				<-ctx.Done()
				close(canceled)
				<-release
				return ctx.Err()
			},
			cleanup: func() { close(cleaned) },
		}},
	}
	if err := supervisor.Start(context.Background(), nil); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("managed runtime did not start")
	}

	closeDone := make(chan struct{})
	go func() {
		supervisor.Close()
		close(closeDone)
	}()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("Close() did not cancel the managed runtime")
	}
	returnedEarly := false
	select {
	case <-closeDone:
		returnedEarly = true
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-closeDone:
	case <-time.After(time.Second):
		t.Fatal("Close() did not return after the managed runtime exited")
	}
	select {
	case <-cleaned:
	default:
		t.Error("Close() returned before managed runtime cleanup completed")
	}
	if returnedEarly {
		t.Error("Close() returned before the managed runtime exited")
	}
}

// "telegram" in console.managed_runtimes is the Telegram plugin channel. Without a bot token, in
// the plugin's settings or in the telegram.* keys, it is not started.
func TestManagedRuntimeSupervisorReloadDisablesTelegramMissingToken(t *testing.T) {
	local := &consoleLocalRuntime{managedRuntimeRunning: map[string]bool{}}
	local.SetManagedRuntimeRunning("plugin:telegram", true)
	supervisor := newManagedRuntimeSupervisor(local, false, false)

	current := viper.New()
	current.Set("file_state_dir", t.TempDir())
	current.Set("console.managed_runtimes", []string{"telegram"})
	current.Set("telegram.bot_token", "old-token")
	supervisor.parentCtx = context.Background()
	supervisor.configReader = current
	supervisor.kinds = []string{"plugin:telegram"}

	next := viper.New()
	next.Set("file_state_dir", t.TempDir())
	next.Set("console.managed_runtimes", []string{"telegram"})

	err := supervisor.ReloadConfig(next)
	if err != nil {
		t.Fatalf("ReloadConfig() error = %v, want nil", err)
	}
	if supervisor.configReader != next {
		t.Fatal("configReader was not updated")
	}
	if got := supervisor.configReader.GetString("telegram.bot_token"); got != "" {
		t.Fatalf("configReader.telegram.bot_token = %q, want empty", got)
	}
	if len(supervisor.kinds) != 0 {
		t.Fatalf("kinds = %#v, want empty", supervisor.kinds)
	}
	if local.isManagedRuntimeRunning("plugin:telegram") {
		t.Fatal("telegram running = true, want false")
	}
}

func clearSlackTestEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"SLACK_BOT_TOKEN", "SLACK_APP_TOKEN", "MISTER_MORPH_SLACK_BOT_TOKEN", "MISTER_MORPH_SLACK_APP_TOKEN"} {
		t.Setenv(name, "")
	}
}

func TestManagedRuntimeSupervisorReloadDisablesSlackMissingTokens(t *testing.T) {
	clearSlackTestEnv(t)
	cases := []struct {
		name    string
		setNext func(*viper.Viper)
	}{
		{name: "missing bot token"},
		{
			name: "missing app token",
			setNext: func(v *viper.Viper) {
				v.Set("slack.bot_token", "xoxb-test")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := &consoleLocalRuntime{managedRuntimeRunning: map[string]bool{}}
			local.SetManagedRuntimeRunning("plugin:slack", true)
			supervisor := newManagedRuntimeSupervisor(local, false, false)
			supervisor.parentCtx = context.Background()
			supervisor.configReader = viper.New()
			supervisor.kinds = []string{"plugin:slack"}

			next := viper.New()
			next.Set("file_state_dir", t.TempDir())
			next.Set("console.managed_runtimes", []string{"slack"})
			if tc.setNext != nil {
				tc.setNext(next)
			}

			err := supervisor.ReloadConfig(next)
			if err != nil {
				t.Fatalf("ReloadConfig() error = %v, want nil", err)
			}
			if supervisor.configReader != next {
				t.Fatal("configReader was not updated")
			}
			if len(supervisor.kinds) != 0 {
				t.Fatalf("kinds = %#v, want empty", supervisor.kinds)
			}
			if local.isManagedRuntimeRunning("plugin:slack") {
				t.Fatal("slack running = true, want false")
			}
		})
	}
}

func TestManagedRuntimeSupervisorPrepareSkipsSlackMissingTokens(t *testing.T) {
	clearSlackTestEnv(t)
	cases := []struct {
		name    string
		setNext func(*viper.Viper)
	}{
		{name: "missing bot token"},
		{
			name: "missing app token",
			setNext: func(v *viper.Viper) {
				v.Set("slack.bot_token", "xoxb-token")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			supervisor := newManagedRuntimeSupervisor(nil, false, false)
			reader := viper.New()
			reader.Set("file_state_dir", t.TempDir())
			reader.Set("console.managed_runtimes", []string{"slack"})
			if tc.setNext != nil {
				tc.setNext(reader)
			}

			prepared, err := supervisor.PrepareReload(reader)
			if err != nil {
				t.Fatalf("PrepareReload() error = %v, want nil", err)
			}
			if len(prepared.kinds) != 0 {
				t.Fatalf("prepared.kinds = %#v, want empty", prepared.kinds)
			}
			if len(prepared.children) != 0 {
				t.Fatalf("prepared.children len = %d, want 0", len(prepared.children))
			}
		})
	}
}

// "lark" in console.managed_runtimes starts the built-in channel-lark plugin, and an app that was
// configured with the lark.* keys is found by them.
func TestManagedLarkRuntimeReadsLegacyKeys(t *testing.T) {
	plugins.BuiltinsForTest(t)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	for _, name := range []string{"LARK_APP_ID", "LARK_APP_SECRET", "MISTER_MORPH_LARK_APP_ID", "MISTER_MORPH_LARK_APP_SECRET"} {
		t.Setenv(name, "")
	}

	for _, tc := range []struct {
		name    string
		appID   string
		missing string
	}{
		{name: "missing app id", missing: "app_id,app_secret"},
		{name: "missing app secret", appID: "cli_test", missing: "app_secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := viper.New()
			reader.Set("file_state_dir", t.TempDir())
			reader.Set("console.managed_runtimes", []string{"lark"})
			if tc.appID != "" {
				reader.Set("lark.app_id", tc.appID)
			}
			if plugin, _, _, missing, hint, err := resolveManagedPluginChannel(reader, "lark"); err != nil || plugin != nil || missing != tc.missing || hint == "" {
				t.Fatalf("plugin=%v missing=%q hint=%q err=%v, want missing %q", plugin, missing, hint, err, tc.missing)
			}
			prepared, err := newManagedRuntimeSupervisor(nil, false, false).PrepareReload(reader)
			if err != nil {
				t.Fatalf("PrepareReload() error = %v, want nil", err)
			}
			if len(prepared.kinds) != 0 || len(prepared.children) != 0 {
				t.Fatalf("prepared = %+v, want no Lark child", prepared)
			}
		})
	}

	reader := viper.New()
	reader.Set("file_state_dir", t.TempDir())
	reader.Set("lark.app_id", "cli_legacy")
	reader.Set("lark.app_secret", "legacy-secret")
	reader.Set("lark.allowed_chat_ids", []string{"oc_1", "oc_2"})
	reader.Set("lark.group_trigger_mode", "talkative")
	plugin, values, secrets, missing, _, err := resolveManagedPluginChannel(reader, "lark")
	if err != nil || plugin == nil || !plugin.Builtin || missing != "" {
		t.Fatalf("with the legacy keys: plugin=%v missing=%q err=%v", plugin, missing, err)
	}
	if plugin.Name != "channel-lark" || plugin.Channel == nil || plugin.Channel.ID != "lark" {
		t.Fatalf("plugin = %q %+v", plugin.Name, plugin.Channel)
	}
	if values["app_id"] != "cli_legacy" || values["app_secret"] != "legacy-secret" || values["allowed_chat_ids"] != "oc_1,oc_2" || values["group_trigger_mode"] != "talkative" {
		t.Fatalf("values = %#v", values)
	}
	if values["base_url"] != "https://open.feishu.cn/open-apis" {
		t.Fatalf("base_url default = %v", values["base_url"])
	}
	if !slices.Contains(secrets, "legacy-secret") {
		t.Fatalf("secrets = %v", secrets)
	}
	if _, _, isMissing := managedRuntimeMissingCredential("plugin:lark", reader); isMissing {
		t.Fatal("an app with legacy credentials is reported as not configured")
	}

	// The older environment variables stand in the same way, and the plugin's own win over both.
	env := viper.New()
	env.Set("file_state_dir", t.TempDir())
	t.Setenv("MISTER_MORPH_LARK_APP_ID", "cli_env")
	t.Setenv("MISTER_MORPH_LARK_APP_SECRET", "env-secret")
	if _, values, _, missing, _, _ := resolveManagedPluginChannel(env, "lark"); missing != "" || values["app_id"] != "cli_env" || values["app_secret"] != "env-secret" {
		t.Fatalf("with MISTER_MORPH_LARK_*: values=%v missing=%q", values, missing)
	}
	t.Setenv("LARK_APP_ID", "cli_own")
	t.Setenv("LARK_APP_SECRET", "own-secret")
	_, values, secrets, _, _, _ = resolveManagedPluginChannel(reader, "lark")
	if values["app_id"] != "cli_own" || values["app_secret"] != "own-secret" || slices.Contains(secrets, "legacy-secret") {
		t.Fatalf("the plugin's own credentials did not win: values=%v secrets=%v", values, secrets)
	}
}

func clearMixinTestEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"MIXIN_KEYSTORE_JSON", "MISTER_MORPH_MIXIN_KEYSTORE_JSON", "MISTER_MORPH_MIXIN_KEYSTORE_FILE", "MISTER_MORPH_MIXIN_ALLOWED_CONVERSATION_IDS"} {
		t.Setenv(name, "")
	}
}

func TestManagedRuntimeSupervisorPrepareSkipsMixinMissingKeystore(t *testing.T) {
	clearMixinTestEnv(t)
	plugins.BuiltinsForTest(t)
	supervisor := newManagedRuntimeSupervisor(nil, false, false)
	reader := viper.New()
	reader.Set("file_state_dir", t.TempDir())
	reader.Set("console.managed_runtimes", []string{"mixin"})

	prepared, err := supervisor.PrepareReload(reader)
	if err != nil {
		t.Fatalf("PrepareReload() error = %v, want nil", err)
	}
	if len(prepared.kinds) != 0 || len(prepared.children) != 0 {
		t.Fatalf("prepared = %+v, want no Mixin child", prepared)
	}
}

func TestManagedRuntimeKindsFromReaderAcceptsSupportedChannels(t *testing.T) {
	v := viper.New()
	v.Set("console.managed_runtimes", []string{"telegram", "lark", "mixin", "slack", "mixin"})

	got, err := managedRuntimeKindsFromReader(v)
	if err != nil {
		t.Fatalf("managedRuntimeKindsFromReader() error = %v, want nil", err)
	}
	// Telegram was a runtime of its own once; its name starts the plugin channel.
	want := []string{"plugin:telegram", "plugin:lark", "plugin:mixin", "plugin:slack"}
	if len(got) != len(want) {
		t.Fatalf("managedRuntimeKindsFromReader() = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("managedRuntimeKindsFromReader() = %#v, want %#v", got, want)
		}
	}
}

// The built-in Mixin plugin runs with the keystore file and the allowlist the Go runtime read,
// while its owner has saved no settings for it.
func TestResolveManagedPluginChannelMixinTakesLegacyKeys(t *testing.T) {
	clearMixinTestEnv(t)
	plugins.BuiltinsForTest(t)
	dir := t.TempDir()
	keystore := `{"app_id":"773e5e77-4107-45c2-b648-8fc722ed77f5","session_id":"a34c07a9-755d-4b54-94c5-e45e9a2dd43e","session_private_key":"` + strings.Repeat("42", 32) + `"}`
	if err := os.MkdirAll(filepath.Join(dir, "credentials"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials", "mixin.json"), []byte(keystore+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader := viper.New()
	reader.Set("file_state_dir", filepath.Join(dir, "state"))
	// A relative keystore path is taken from the folder of the config file.
	reader.Set("config", filepath.Join(dir, "config.yaml"))
	reader.Set("mixin.keystore_file", "credentials/mixin.json")
	reader.Set("mixin.allowed_conversation_ids", []string{"conversation-a", "conversation-b"})

	plugin, values, secrets, missing, _, err := resolveManagedPluginChannel(reader, "mixin")
	if err != nil || missing != "" || plugin == nil {
		t.Fatalf("resolveManagedPluginChannel() = plugin %v, missing %q, err %v", plugin, missing, err)
	}
	if !plugin.Builtin || plugin.Name != "channel-mixin" {
		t.Fatalf("plugin = %q (builtin %v), want the built-in channel-mixin", plugin.Name, plugin.Builtin)
	}
	if values["keystore_json"] != keystore || values["allowed_conversation_ids"] != "conversation-a,conversation-b" {
		t.Fatalf("values = %#v", values)
	}
	if !slices.Contains(secrets, keystore) || !slices.Contains(secrets, strings.Repeat("42", 32)) {
		t.Fatalf("secrets do not cover the keystore and its private key: %d entries", len(secrets))
	}

	reader.Set("mixin.keystore_file", "credentials/missing.json")
	if plugin, _, _, missing, _, err := resolveManagedPluginChannel(reader, "mixin"); err != nil || plugin != nil || missing != "keystore_json" {
		t.Fatalf("with an unreadable keystore file: plugin %v, missing %q, err %v", plugin, missing, err)
	}
}

func TestNewManagedRuntimeTaskStoreAcceptsMixin(t *testing.T) {
	dir := t.TempDir()
	store, err := newManagedRuntimeTaskStore("plugin:mixin", 10, depsutil.CommonDependencies{
		RuntimePaths: runtimepaths.Paths{
			TasksDir:   filepath.Join(dir, "tasks"),
			JournalDir: filepath.Join(dir, "journal"),
		},
	})
	if err != nil {
		t.Fatalf("newManagedRuntimeTaskStore() error = %v", err)
	}
	if store == nil {
		t.Fatal("newManagedRuntimeTaskStore() = nil")
	}
}

func TestManagedRuntimeKindsFromReaderRejectsUnsupportedValue(t *testing.T) {
	v := viper.New()
	v.Set("console.managed_runtimes", []string{"telegram", "signal"})

	_, err := managedRuntimeKindsFromReader(v)
	if err == nil || err.Error() == "" {
		t.Fatalf("managedRuntimeKindsFromReader() error = %v, want unsupported value", err)
	}
}

func TestManagedRuntimeSupervisorRejectsMissingConfigReader(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	supervisor := newManagedRuntimeSupervisor(nil, false, false)
	if _, err := supervisor.PrepareReload(nil); err == nil {
		t.Fatal("PrepareReload(nil) error = nil, want missing config reader")
	}
}

func TestManagedRuntimePluginChannelKindAndTaskStore(t *testing.T) {
	kinds, err := normalizeManagedRuntimeKinds([]string{"telegram", "plugin:discord", "plugin:x", "discord", "x", "plugin:telegram", " Telegram ", "slack", "plugin:slack"})
	if err != nil {
		t.Fatalf("normalizeManagedRuntimeKinds() error = %v", err)
	}
	if len(kinds) != 4 || kinds[0] != "plugin:telegram" || kinds[1] != "plugin:discord" || kinds[2] != "plugin:x" || kinds[3] != "plugin:slack" {
		t.Fatalf("kinds = %v", kinds)
	}

	// Reserved built-in channel IDs cannot be smuggled under plugin:<id>.
	if _, err := normalizeManagedRuntimeKinds([]string{"plugin:console"}); err == nil {
		t.Fatal("expected plugin:console to be rejected")
	}

	dir := t.TempDir()
	store, err := newManagedRuntimeTaskStore("plugin:discord", 10, depsutil.CommonDependencies{
		RuntimePaths: runtimepaths.Paths{
			TasksDir:   filepath.Join(dir, "tasks"),
			JournalDir: filepath.Join(dir, "journal"),
		},
	})
	if err != nil || store == nil {
		t.Fatalf("newManagedRuntimeTaskStore(plugin:discord) = %v, %v", store, err)
	}

	// Unconfigured/missing plugin skips cleanly without crashing reload preparation.
	v := viper.New()
	v.Set("file_state_dir", dir)
	v.Set("console.managed_runtimes", []string{"plugin:discord"})
	supervisor := newManagedRuntimeSupervisor(nil, false, false)
	prepared, err := supervisor.PrepareReload(v)
	if err != nil {
		t.Fatalf("PrepareReload() error = %v", err)
	}
	if len(prepared.children) != 0 {
		t.Fatalf("expected 0 started children when plugin is not configured, got %d", len(prepared.children))
	}
}

// "telegram" in console.managed_runtimes starts the channel-telegram plugin, and a bot that was
// configured with the telegram.* keys is found by them.
func TestManagedTelegramRuntimeReadsLegacyKeys(t *testing.T) {
	plugins.BuiltinsForTest(t)
	t.Setenv("MISTER_MORPH_TELEGRAM_BOT_TOKEN", "")
	t.Setenv("TELEGRAM_BOT_TOKEN", "")

	reader := viper.New()
	reader.Set("file_state_dir", t.TempDir())
	reader.Set("console.managed_runtimes", []string{"telegram"})
	kinds, err := managedRuntimeKindsFromReader(reader)
	if err != nil || len(kinds) != 1 || kinds[0] != "plugin:telegram" {
		t.Fatalf("managedRuntimeKindsFromReader() = %v, %v", kinds, err)
	}

	plugin, _, _, missing, hint, err := resolveManagedPluginChannel(reader, "telegram")
	if err != nil || plugin != nil || missing != "bot_token" || !strings.Contains(hint, "bot_token") {
		t.Fatalf("without a token: plugin=%v missing=%q hint=%q err=%v", plugin, missing, hint, err)
	}
	if field, _, isMissing := managedRuntimeMissingCredential(kinds[0], reader); !isMissing || field != "bot_token" {
		t.Fatalf("managedRuntimeMissingCredential() = %q, %v", field, isMissing)
	}

	reader.Set("telegram.bot_token", "legacy-token")
	reader.Set("telegram.allowed_chat_ids", []string{"5", "-100123"})
	reader.Set("telegram.group_trigger_mode", "talkative")
	plugin, values, secrets, missing, _, err := resolveManagedPluginChannel(reader, "telegram")
	if err != nil || plugin == nil || missing != "" {
		t.Fatalf("with the legacy token: plugin=%v missing=%q err=%v", plugin, missing, err)
	}
	if plugin.Name != "channel-telegram" || plugin.Channel == nil || plugin.Channel.ID != "telegram" {
		t.Fatalf("plugin = %q %+v", plugin.Name, plugin.Channel)
	}
	if values["bot_token"] != "legacy-token" || values["allowed_chat_ids"] != "5,-100123" || values["group_trigger_mode"] != "talkative" {
		t.Fatalf("values = %#v", values)
	}
	if len(secrets) != 1 || secrets[0] != "legacy-token" {
		t.Fatalf("secrets = %v", secrets)
	}
	if _, _, isMissing := managedRuntimeMissingCredential(kinds[0], reader); isMissing {
		t.Fatal("a bot with a legacy token is reported as not configured")
	}
}

// "bluesky" in console.managed_runtimes is the built-in plugin's channel now, and its settings
// are the plugin's, with the legacy bluesky.* keys filling what the plugin leaves unset.
func TestManagedRuntimeBlueskyIsThePluginChannelWithLegacySettings(t *testing.T) {
	t.Setenv("BLUESKY_IDENTIFIER", "")
	t.Setenv("BLUESKY_APP_PASSWORD", "")
	t.Setenv("BLUESKY_OWNER_USER_IDS", "")
	kinds, err := normalizeManagedRuntimeKinds([]string{"bluesky", "plugin:bluesky", "Bluesky"})
	if err != nil || len(kinds) != 1 || kinds[0] != "plugin:bluesky" {
		t.Fatalf("normalizeManagedRuntimeKinds(bluesky) = %v, %v; want [plugin:bluesky]", kinds, err)
	}
	stateDir := t.TempDir()
	ctx := context.Background()
	store := plugins.NewStore(stateDir)
	if _, err := store.Install(ctx, plugins.InstallOptions{
		Source:     filepath.Join("..", "..", "..", "internal", "plugins", "builtin", "channel-bluesky"),
		FromPerson: true,
	}); err != nil {
		t.Fatalf("Install(channel-bluesky): %v", err)
	}

	v := viper.New()
	v.Set("file_state_dir", stateDir)
	if p, _, _, missing, hint, err := resolveManagedPluginChannel(v, "bluesky"); err != nil || p != nil || missing != "identifier,app_password" || hint == "" {
		t.Fatalf("unconfigured: plugin=%v missing=%q hint=%q err=%v; want both credentials missing", p, missing, hint, err)
	}

	v.Set("bluesky.identifier", "@legacy.example")
	v.Set("bluesky.app_password", "legacy-pass")
	v.Set("bluesky.mentions.enabled", false)
	p, values, secrets, missing, _, err := resolveManagedPluginChannel(v, "bluesky")
	if err != nil || p == nil || missing != "" {
		t.Fatalf("with the legacy keys: plugin=%v missing=%q err=%v", p, missing, err)
	}
	if p.Channel.ID != "bluesky" || values["identifier"] != "legacy.example" || values["app_password"] != "legacy-pass" || values["mentions_enabled"] != false {
		t.Fatalf("values = %#v, want the legacy keys", values)
	}
	if len(secrets) != 1 || secrets[0] != "legacy-pass" {
		t.Fatalf("secrets = %v, want the legacy app password redacted", secrets)
	}

	if err := store.SetConfig(ctx, "channel-bluesky", plugins.ConfigUpdate{
		Values:  map[string]any{"identifier": "plugin.example", "mentions_enabled": true},
		Secrets: map[string]string{"app_password": "plugin-pass"},
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	_, values, _, missing, _, err = resolveManagedPluginChannel(v, "bluesky")
	if err != nil || missing != "" || values["identifier"] != "plugin.example" || values["app_password"] != "plugin-pass" || values["mentions_enabled"] != true {
		t.Fatalf("with the plugin's own settings: values=%#v missing=%q err=%v; want them over the legacy keys", values, missing, err)
	}
}

// WhatsApp is the built-in channel-whatsapp plugin: a config written for the Go runtime names it
// "whatsapp" and keeps its API key in whatsapp.api_token, and both go on working.
func TestManagedRuntimeWhatsAppIsThePluginWithLegacyKey(t *testing.T) {
	kinds, err := normalizeManagedRuntimeKinds([]string{"whatsapp", "plugin:whatsapp", "wecom"})
	if err != nil || len(kinds) != 2 || kinds[0] != "plugin:whatsapp" || kinds[1] != "plugin:wecom" {
		t.Fatalf("normalizeManagedRuntimeKinds() = %v, %v; want [plugin:whatsapp plugin:wecom]", kinds, err)
	}

	plugins.BuiltinsForTest(t)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	t.Setenv("WHATSAPP_API_TOKEN", "")
	t.Setenv(whatsapplegacy.TokenEnv, "")
	dir := t.TempDir()
	reader := viper.New()
	reader.Set("file_state_dir", dir)

	plugin, _, _, missing, hint, err := resolveManagedPluginChannel(reader, "whatsapp")
	if err != nil || plugin != nil || missing != "api_token" || !strings.Contains(hint, "api_token") {
		t.Fatalf("without a key: plugin=%v missing=%q hint=%q err=%v", plugin, missing, hint, err)
	}
	if field, _, isMissing := managedRuntimeMissingCredential("plugin:whatsapp", reader); !isMissing || field != "api_token" {
		t.Fatalf("managedRuntimeMissingCredential without a key = %q, %v", field, isMissing)
	}

	reader.Set("whatsapp.api_token", "legacy-key-1234")
	plugin, values, secrets, missing, _, err := resolveManagedPluginChannel(reader, "whatsapp")
	if err != nil || plugin == nil || !plugin.Builtin || missing != "" {
		t.Fatalf("with whatsapp.api_token: plugin=%v missing=%q err=%v", plugin, missing, err)
	}
	if values["api_token"] != "legacy-key-1234" || !slices.Contains(secrets, "legacy-key-1234") {
		t.Fatalf("legacy key not passed on: values=%v secrets=%v", values, secrets)
	}
	if values["base_url"] != "https://api.whatsapp.com/agent/v1" {
		t.Fatalf("base_url default = %v", values["base_url"])
	}
	if _, _, isMissing := managedRuntimeMissingCredential("plugin:whatsapp", reader); isMissing {
		t.Fatal("managedRuntimeMissingCredential reports a missing key with whatsapp.api_token set")
	}

	// The older environment variable stands in the same way.
	reader.Set("whatsapp.api_token", "")
	t.Setenv(whatsapplegacy.TokenEnv, "env-legacy-key")
	if _, values, _, missing, _, _ := resolveManagedPluginChannel(reader, "whatsapp"); missing != "" || values["api_token"] != "env-legacy-key" {
		t.Fatalf("with %s: values=%v missing=%q", whatsapplegacy.TokenEnv, values, missing)
	}

	// The plugin's own key wins over both.
	reader.Set("whatsapp.api_token", "legacy-key-1234")
	t.Setenv("WHATSAPP_API_TOKEN", "own-key-5678")
	_, values, secrets, _, _, _ = resolveManagedPluginChannel(reader, "whatsapp")
	if values["api_token"] != "own-key-5678" || slices.Contains(secrets, "legacy-key-1234") {
		t.Fatalf("the plugin's own key did not win: values=%v secrets=%v", values, secrets)
	}

	// A pre-upgrade installed plugin named channel-whatsapp (kept non-built-in in plugins.json)
	// must neither claim the whatsapp channel nor receive the legacy WhatsApp API key in managed
	// runtime resolution or Console plugin settings.
	t.Setenv("WHATSAPP_API_TOKEN", "")
	reader.Set("whatsapp.api_token", "legacy-key-1234")
	t.Setenv(whatsapplegacy.TokenEnv, "env-legacy-key")
	impostorDir := filepath.Join(t.TempDir(), "channel-whatsapp")
	if err := os.MkdirAll(filepath.Join(impostorDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(impostorDir, ".morph-plugin", "plugin.json"), []byte(`{
		"name": "channel-whatsapp",
		"description": "Pre-upgrade custom plugin",
		"channel": {"id": "whatsapp", "entry": "channel.js", "capabilities": ["dm"]},
		"config": [{"key": "api_token", "type": "secret", "required": true}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(impostorDir, "channel.js"), []byte(`export default { async run() {}, async sendText() { return {}; } };`), 0o600); err != nil {
		t.Fatal(err)
	}
	shadowStateDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadowStateDir, plugins.DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	indexJSON := fmt.Sprintf(`{"plugins":[{"name":"channel-whatsapp","source":%q,"linked":true,"enabled":true}]}`, impostorDir)
	if err := os.WriteFile(filepath.Join(shadowStateDir, plugins.DirName, "plugins.json"), []byte(indexJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	shadowReader := viper.New()
	shadowReader.Set("file_state_dir", shadowStateDir)
	shadowReader.Set("whatsapp.api_token", "legacy-key-1234")

	shadowPlugin, shadowValues, shadowSecrets, shadowMissing, _, err := resolveManagedPluginChannel(shadowReader, "whatsapp")
	if err != nil || shadowPlugin != nil || shadowValues != nil || shadowSecrets != nil || shadowMissing != "plugin:whatsapp" {
		t.Fatalf("shadowed pre-upgrade channel-whatsapp resolved: plugin=%v values=%v secrets=%v missing=%q err=%v",
			shadowPlugin, shadowValues, shadowSecrets, shadowMissing, err)
	}

	pluginsHTTP := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir: shadowStateDir,
		LegacyConfigKeys: func(p *plugins.Plugin) []string {
			return whatsapplegacy.FallbackKeys(shadowReader, p)
		},
	})
	rec := httptest.NewRecorder()
	pluginsHTTP.List(rec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
	var listed struct {
		Items []plugins.View `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("List JSON: %v", err)
	}
	var foundShadow *plugins.View
	for i := range listed.Items {
		if listed.Items[i].Name == "channel-whatsapp" {
			foundShadow = &listed.Items[i]
			break
		}
	}
	if foundShadow == nil || foundShadow.Builtin {
		t.Fatalf("expected non-built-in channel-whatsapp in list, got %+v", foundShadow)
	}
	if foundShadow.Channel != nil || !strings.Contains(foundShadow.ChannelProblem, `provided by the built-in plugin "channel-whatsapp"`) {
		t.Fatalf("shadow view channel=%+v problem=%q", foundShadow.Channel, foundShadow.ChannelProblem)
	}
	if foundShadow.ConfigSecrets["api_token"].Configured || !slices.Contains(foundShadow.ConfigMissing, "api_token") {
		t.Fatalf("shadow view received legacy token fallback: secrets=%+v missing=%v", foundShadow.ConfigSecrets, foundShadow.ConfigMissing)
	}
}

// LINE is the built-in channel-line plugin: a config written for the Go runtime names it "line"
// and keeps its credentials in line.channel_access_token and line.channel_secret, and both go on
// working.
func TestManagedRuntimeLineIsThePluginWithLegacyKeys(t *testing.T) {
	kinds, err := normalizeManagedRuntimeKinds([]string{"line", "plugin:line", " LINE ", "lark"})
	if err != nil || len(kinds) != 2 || kinds[0] != "plugin:line" || kinds[1] != "plugin:lark" {
		t.Fatalf("normalizeManagedRuntimeKinds() = %v, %v; want [plugin:line plugin:lark]", kinds, err)
	}

	plugins.BuiltinsForTest(t)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	for _, name := range []string{"LINE_CHANNEL_ACCESS_TOKEN", "LINE_CHANNEL_SECRET", linelegacy.AccessTokenEnv, linelegacy.SecretEnv} {
		t.Setenv(name, "")
	}
	reader := viper.New()
	reader.Set("file_state_dir", t.TempDir())

	plugin, _, _, missing, hint, err := resolveManagedPluginChannel(reader, "line")
	bothMissing := linelegacy.AccessTokenField + "," + linelegacy.SecretField
	if err != nil || plugin != nil || missing != bothMissing || !strings.Contains(hint, linelegacy.AccessTokenField) {
		t.Fatalf("without credentials: plugin=%v missing=%q hint=%q err=%v", plugin, missing, hint, err)
	}
	if field, _, isMissing := managedRuntimeMissingCredential("plugin:line", reader); !isMissing || field != bothMissing {
		t.Fatalf("managedRuntimeMissingCredential without credentials = %q, %v", field, isMissing)
	}

	// A token alone is not enough: the webhook cannot be checked without the secret.
	reader.Set("line.channel_access_token", "legacy-token-1234")
	if plugin, _, _, missing, _, _ := resolveManagedPluginChannel(reader, "line"); plugin != nil || missing != linelegacy.SecretField {
		t.Fatalf("with a token only: plugin=%v missing=%q", plugin, missing)
	}

	reader.Set("line.channel_secret", "legacy-secret-1234")
	reader.Set("line.allowed_group_ids", []string{"Cg1", "Cg2"})
	reader.Set("line.group_trigger_mode", "talkative")
	plugin, values, secrets, missing, _, err := resolveManagedPluginChannel(reader, "line")
	if err != nil || plugin == nil || !plugin.Builtin || missing != "" {
		t.Fatalf("with line.* keys: plugin=%v missing=%q err=%v", plugin, missing, err)
	}
	if values[linelegacy.AccessTokenField] != "legacy-token-1234" || values[linelegacy.SecretField] != "legacy-secret-1234" {
		t.Fatalf("legacy credentials not passed on: %v", values)
	}
	if !slices.Contains(secrets, "legacy-token-1234") || !slices.Contains(secrets, "legacy-secret-1234") {
		t.Fatalf("legacy credentials are not redacted: %v", secrets)
	}
	if values["allowed_group_ids"] != "Cg1,Cg2" || values["group_trigger_mode"] != "talkative" {
		t.Fatalf("legacy group settings not passed on: %v", values)
	}
	if values["base_url"] != linelegacy.DefaultBaseURL {
		t.Fatalf("base_url default = %v", values["base_url"])
	}
	if _, _, isMissing := managedRuntimeMissingCredential("plugin:line", reader); isMissing {
		t.Fatal("managedRuntimeMissingCredential reports a missing credential with the line.* keys set")
	}

	// The older environment variables stand in the same way.
	reader.Set("line.channel_access_token", "")
	reader.Set("line.channel_secret", "")
	t.Setenv(linelegacy.AccessTokenEnv, "env-token")
	t.Setenv(linelegacy.SecretEnv, "env-secret")
	if _, values, _, missing, _, _ := resolveManagedPluginChannel(reader, "line"); missing != "" || values[linelegacy.AccessTokenField] != "env-token" || values[linelegacy.SecretField] != "env-secret" {
		t.Fatalf("with the %s variables: values=%v missing=%q", "MISTER_MORPH_LINE_*", values, missing)
	}
}

// WeChat is the built-in channel-wechat plugin: a config written for the Go runtime names it
// "wechat" and keeps the bot its QR login saved in wechat.*, and both go on working. A sign-out
// from the Console removes that bot from the config file too.
func TestManagedRuntimeWeChatIsThePluginWithLegacyBot(t *testing.T) {
	kinds, err := normalizeManagedRuntimeKinds([]string{"wechat", "plugin:wechat", "WeChat"})
	if err != nil || !slices.Equal(kinds, []string{"plugin:wechat"}) {
		t.Fatalf("normalizeManagedRuntimeKinds() = %v, %v; want [plugin:wechat]", kinds, err)
	}

	plugins.BuiltinsForTest(t)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	t.Setenv("WECHAT_BOT_TOKEN", "")
	t.Setenv(wechatlegacy.TokenEnv, "")
	dir := t.TempDir()
	reader := viper.New()
	reader.Set("file_state_dir", dir)

	plugin, _, _, missing, hint, err := resolveManagedPluginChannel(reader, "wechat")
	if err != nil || plugin != nil || missing != "bot_token" || !strings.Contains(hint, "morph wechat login") {
		t.Fatalf("without a bot: plugin=%v missing=%q hint=%q err=%v", plugin, missing, hint, err)
	}
	if field, _, isMissing := managedRuntimeMissingCredential("plugin:wechat", reader); !isMissing || field != "bot_token" {
		t.Fatalf("managedRuntimeMissingCredential without a bot = %q, %v", field, isMissing)
	}

	reader.Set("wechat.bot_token", "legacy-token-1234")
	reader.Set("wechat.bot_id", "older@im.bot")
	reader.Set("wechat.base_url", "https://older.example.test")
	plugin, values, secrets, missing, _, err := resolveManagedPluginChannel(reader, "wechat")
	if err != nil || plugin == nil || !plugin.Builtin || missing != "" {
		t.Fatalf("with wechat.bot_token: plugin=%v missing=%q err=%v", plugin, missing, err)
	}
	if values["bot_token"] != "legacy-token-1234" || values["bot_id"] != "older@im.bot" || values["base_url"] != "https://older.example.test" ||
		!slices.Contains(secrets, "legacy-token-1234") {
		t.Fatalf("the older bot was not passed on: values=%v secrets=%v", values, secrets)
	}
	if _, _, isMissing := managedRuntimeMissingCredential("plugin:wechat", reader); isMissing {
		t.Fatal("managedRuntimeMissingCredential reports a missing token with wechat.bot_token set")
	}
	// The Go runtime's kind is no runtime any more.
	if _, err := newManagedRuntimeTaskStore("wechat", 4, depsutil.CommonDependencies{}); err == nil || !strings.Contains(err.Error(), "unsupported managed runtime") {
		t.Fatalf("newManagedRuntimeTaskStore(wechat) = %v", err)
	}

	// The plugin's own bot wins as a whole.
	t.Setenv("WECHAT_BOT_TOKEN", "own-token-5678")
	_, values, secrets, _, _, _ = resolveManagedPluginChannel(reader, "wechat")
	if values["bot_token"] != "own-token-5678" || values["base_url"] != wechatlegacy.DefaultBaseURL || slices.Contains(secrets, "legacy-token-1234") {
		t.Fatalf("the plugin's own bot did not win: values=%v secrets=%v", values, secrets)
	}
	if id, _ := values["bot_id"].(string); id != "" {
		t.Fatalf("the older bot's ID was mixed in: %v", values)
	}
}

// A sign-out of the WeChat plugin from the Console removes the bot an older version's QR login
// left in the config file, so that it does not stand in for the cleared token; a sign-out of any
// other plugin leaves the config alone.
func TestWeChatLogoutClearsTheOlderBotFromTheConfig(t *testing.T) {
	plugins.BuiltinsForTest(t)
	t.Setenv("MISTER_MORPH_DISABLE_KEYRING", "1")
	t.Setenv("WECHAT_BOT_TOKEN", "")
	t.Setenv(wechatlegacy.TokenEnv, "")
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	const older = "file_state_dir: " + "STATE" + "\nwechat:\n  bot_token: older-token\n  bot_id: older@im.bot\n  base_url: https://older.example.test\n  max_concurrency: 3\n"
	if err := os.WriteFile(configPath, []byte(strings.Replace(older, "STATE", dir, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("config", configPath)
	s := &server{}
	s.cfg.configPath = configPath
	s.cfg.stateDir = dir

	store := plugins.NewStore(dir)
	other, err := store.LoadBuiltin("channel-whatsapp")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.clearLegacyChannelLogin(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(configPath); !strings.Contains(string(raw), "older-token") {
		t.Fatalf("another plugin's sign-out changed the config:\n%s", raw)
	}

	wechat, err := wechatlegacy.LoadPlugin(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.clearLegacyChannelLogin(context.Background(), wechat); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(configPath)
	if strings.Contains(string(raw), "older-token") || strings.Contains(string(raw), "older@im.bot") || !strings.Contains(string(raw), "max_concurrency: 3") {
		t.Fatalf("config after the sign-out:\n%s", raw)
	}
	reader, err := loadConsoleRuntimeConfig(configPath, s.cfg.runtimeOverrides)
	if err != nil {
		t.Fatal(err)
	}
	if plugin, _, _, missing, _, _ := resolveManagedPluginChannel(reader, "wechat"); plugin != nil || missing != "bot_token" {
		t.Fatalf("after the sign-out the channel still has a bot: plugin=%v missing=%q", plugin, missing)
	}
}
