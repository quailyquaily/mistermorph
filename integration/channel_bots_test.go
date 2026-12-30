package integration

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/channelopts"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/depsutil"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
)

func TestNewTelegramBotRequiresToken(t *testing.T) {
	rt := New(DefaultConfig())

	if _, err := rt.NewTelegramBot(TelegramOptions{}); err == nil {
		t.Fatalf("expected error when telegram bot token is missing")
	}
}

func TestNewSlackBotRequiresTokens(t *testing.T) {
	rt := New(DefaultConfig())

	if _, err := rt.NewSlackBot(SlackOptions{}); err == nil {
		t.Fatalf("expected error when slack tokens are missing")
	}
	if _, err := rt.NewSlackBot(SlackOptions{BotToken: "xoxb-1"}); err == nil {
		t.Fatalf("expected error when slack app token is missing")
	}
}

func TestNewMixinBotValidatesCredentials(t *testing.T) {
	rt := New(DefaultConfig())
	if _, err := rt.NewMixinBot(MixinOptions{}); err == nil {
		t.Fatal("expected error when Mixin credentials are missing")
	}
	opts := validMixinOptions()
	runner, err := rt.NewMixinBot(opts)
	if err != nil {
		t.Fatalf("NewMixinBot() error = %v", err)
	}
	if runner == nil {
		t.Fatal("NewMixinBot() runner = nil")
	}
}

func validMixinOptions() MixinOptions {
	return MixinOptions{
		ClientID:   "773e5e77-4107-45c2-b648-8fc722ed77f5",
		SessionID:  "a34c07a9-755d-4b54-94c5-e45e9a2dd43e",
		PrivateKey: hex.EncodeToString(bytes.Repeat([]byte{0x42}, ed25519.SeedSize)),
	}
}

func TestNewChannelBotRejectsInvalidRuntime(t *testing.T) {
	initErr := errors.New("invalid runtime config")
	rt := New(DefaultConfig())
	rt.snap.InitErr = initErr

	tests := []struct {
		name string
		new  func() (BotRunner, error)
	}{
		{
			name: "telegram",
			new: func() (BotRunner, error) {
				return rt.NewTelegramBot(TelegramOptions{BotToken: "test"})
			},
		},
		{
			name: "slack",
			new: func() (BotRunner, error) {
				return rt.NewSlackBot(SlackOptions{BotToken: "xoxb-test", AppToken: "xapp-test"})
			},
		},
		{
			name: "mixin",
			new: func() (BotRunner, error) {
				return rt.NewMixinBot(validMixinOptions())
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runner, err := test.new()
			if runner != nil {
				t.Fatal("bot constructor returned a runner for an invalid runtime")
			}
			if !errors.Is(err, initErr) {
				t.Fatalf("bot constructor error = %v, want %v", err, initErr)
			}
		})
	}
}

func TestRunnerCloseAndReentrantGuard(t *testing.T) {
	rt := New(DefaultConfig())
	r, err := rt.NewSlackBot(SlackOptions{
		BotToken: "xoxb-1",
		AppToken: "xapp-1",
	})
	if err != nil {
		t.Fatalf("NewSlackBot() error = %v", err)
	}

	runner := r.(*slackBotRunner)
	runCtx, runCancel, err := runner.state.begin(context.Background(), "slack")
	if err != nil {
		t.Fatalf("beginRun() error = %v", err)
	}
	if runCtx == nil || runCancel == nil {
		t.Fatalf("beginRun() returned nil context/cancel")
	}
	if _, _, err := runner.state.begin(context.Background(), "slack"); err == nil {
		t.Fatalf("expected reentrant beginRun() to fail")
	}
	if err := runner.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	select {
	case <-runCtx.Done():
		if !errors.Is(runCtx.Err(), context.Canceled) {
			t.Fatalf("run context error = %v, want context canceled", runCtx.Err())
		}
	default:
		t.Fatal("Close() did not cancel the run context")
	}
	runner.state.end(runCancel)
}

// The Telegram bot is the channel-telegram plugin: the options become the plugin's settings, and
// what an option leaves out comes from the runtime's telegram.* keys.
func TestTelegramBotRunOptions(t *testing.T) {
	snap := runtimeSnapshot{Telegram: telegramSnapshot{
		Base: channelopts.PluginChannelConfig{
			GlobalTaskTimeout:                    2 * time.Minute,
			MaxConcurrency:                       8,
			DefaultAddressingConfidenceThreshold: 0.6,
			DefaultAddressingInterjectThreshold:  0.6,
			FileCacheDir:                         "cache",
		},
		Run: telegramlegacy.RunSettings{MaxConcurrency: 3, AddressingInterjectThreshold: 0.8, RecordUntriggered: true, ServerListen: "127.0.0.1:1"},
		Config: map[string]any{
			"bot_token":            "legacy-token",
			"allowed_chat_ids":     "100",
			"group_trigger_mode":   "smart",
			"poll_timeout_seconds": 20,
			"base_url":             "http://127.0.0.1:9",
		},
	}}

	t.Run("legacy keys fill what the options leave out", func(t *testing.T) {
		r := &telegramBotRunner{rt: New(DefaultConfig()), opts: TelegramOptions{BotToken: " option-token "}}
		got := r.runOptions(snap)
		want := map[string]any{
			"bot_token":            "option-token",
			"allowed_chat_ids":     "100",
			"group_trigger_mode":   "smart",
			"poll_timeout_seconds": 20,
			"base_url":             "http://127.0.0.1:9",
		}
		if !reflect.DeepEqual(got.Config, want) {
			t.Fatalf("Config = %#v, want %#v", got.Config, want)
		}
		if got.GroupTriggerMode != "smart" || got.TaskTimeout != 2*time.Minute || got.MaxConcurrency != 3 {
			t.Fatalf("mode/timeout/concurrency = %q/%v/%d", got.GroupTriggerMode, got.TaskTimeout, got.MaxConcurrency)
		}
		if got.AddressingConfidenceThreshold != 0.6 || got.AddressingInterjectThreshold != 0.8 {
			t.Fatalf("thresholds = %v/%v", got.AddressingConfidenceThreshold, got.AddressingInterjectThreshold)
		}
		if !got.RecordUntriggered || got.ServerListen != "127.0.0.1:1" || got.FileCacheDir != "cache" {
			t.Fatalf("run options = %+v", got)
		}
		if len(got.RedactSecrets) != 1 || got.RedactSecrets[0] != "option-token" {
			t.Fatalf("RedactSecrets = %#v", got.RedactSecrets)
		}
		if snap.Telegram.Config["bot_token"] != "legacy-token" {
			t.Fatal("runOptions changed the snapshot's settings")
		}
	})

	t.Run("options win", func(t *testing.T) {
		r := &telegramBotRunner{rt: New(DefaultConfig()), opts: TelegramOptions{
			BotToken:                      "option-token",
			AllowedChatIDs:                []int64{7, -1001},
			PollTimeout:                   5 * time.Minute,
			TaskTimeout:                   time.Minute,
			MaxConcurrency:                2,
			GroupTriggerMode:              " Talkative ",
			AddressingConfidenceThreshold: 0.9,
		}}
		got := r.runOptions(snap)
		if got.Config["allowed_chat_ids"] != "7,-1001" || got.Config["group_trigger_mode"] != "talkative" || got.Config["poll_timeout_seconds"] != 60 {
			t.Fatalf("Config = %#v", got.Config)
		}
		if got.GroupTriggerMode != "talkative" || got.TaskTimeout != time.Minute || got.MaxConcurrency != 2 || got.AddressingConfidenceThreshold != 0.9 {
			t.Fatalf("run options = %+v", got)
		}
	})
}

func TestSlackRuntimeHooksBridge(t *testing.T) {
	var inbound SlackInboundEvent
	var outbound SlackOutboundEvent
	var errEvents []SlackErrorEvent

	r := &slackBotRunner{
		opts: SlackOptions{
			Hooks: SlackHooks{
				OnInbound:  func(event SlackInboundEvent) { inbound = event },
				OnOutbound: func(event SlackOutboundEvent) { outbound = event },
				OnError:    func(event SlackErrorEvent) { errEvents = append(errEvents, event) },
			},
		},
	}
	obs := r.observer()
	expectedErr := errors.New("boom")

	obs.OnInbound(context.Background(), pluginchannel.InboundEvent{
		ChatID:         "T1:C1/1700000000.000100",
		MessageID:      "1700000000.000200",
		SenderID:       "T1:U1",
		SenderUsername: "alice",
		SenderName:     "Alice",
		Text:           "hello",
	})
	obs.OnReply(context.Background(), pluginchannel.ReplyEvent{
		ChatID:    "T1:C1/1700000000.000100",
		MessageID: "1700000000.000200",
		TaskID:    "c1",
		Text:      "ok",
	})
	obs.OnError(context.Background(), pluginchannel.ErrorEvent{
		Stage:     pluginchannel.ErrorStageSendReply,
		ChatID:    "T1:D9",
		MessageID: "1700000000.000300",
		TaskID:    "c2",
		Err:       expectedErr,
	})
	obs.OnError(context.Background(), pluginchannel.ErrorEvent{
		Stage: pluginchannel.ErrorStageConnect,
		Err:   expectedErr,
	})

	if inbound.ConversationKey != "slack:T1:C1/1700000000.000100" || inbound.TeamID != "T1" || inbound.ChannelID != "C1" ||
		inbound.ThreadTS != "1700000000.000100" || inbound.ChatType != "channel" || inbound.UserID != "U1" ||
		inbound.Username != "alice" || inbound.DisplayName != "Alice" || inbound.Text != "hello" {
		t.Fatalf("unexpected inbound event: %#v", inbound)
	}
	if outbound.ConversationKey != "slack:T1:C1/1700000000.000100" || outbound.ThreadTS != "1700000000.000100" ||
		outbound.CorrelationID != "c1" || outbound.Kind != "message" || outbound.Text != "ok" {
		t.Fatalf("unexpected outbound event: %#v", outbound)
	}
	if len(errEvents) != 2 || errEvents[0].Stage != SlackErrorStagePublishOutbound || errEvents[0].ConversationKey != "slack:T1:D9" ||
		errEvents[0].Err != expectedErr || errEvents[1].Stage != SlackErrorStageSocketConnect || errEvents[1].ConversationKey != "" {
		t.Fatalf("unexpected error events: %#v", errEvents)
	}
}

func TestNewWeChatAndWhatsAppBotsRequireCredentials(t *testing.T) {
	rt := New(DefaultConfig())
	if _, err := rt.NewWeChatBot(WeChatOptions{}); err == nil {
		t.Fatal("expected error when the WeChat bot token is missing")
	}
	if runner, err := rt.NewWeChatBot(WeChatOptions{BotToken: "token", BotID: "bot@im.bot"}); err != nil || runner == nil {
		t.Fatalf("NewWeChatBot() = %v, %v", runner, err)
	}
	if _, err := rt.NewWhatsAppBot(WhatsAppOptions{}); err == nil {
		t.Fatal("expected error when the WhatsApp API token is missing")
	}
	if runner, err := rt.NewWhatsAppBot(WhatsAppOptions{APIToken: "token"}); err != nil || runner == nil {
		t.Fatalf("NewWhatsAppBot() = %v, %v", runner, err)
	}

	// Embedded runWhatsAppPlugin must refuse a pre-upgrade non-built-in channel-whatsapp plugin in
	// plugins.json rather than handing it the embedder's API token.
	plugins.BuiltinsForTest(t)
	impostorDir := filepath.Join(t.TempDir(), "channel-whatsapp")
	if err := os.MkdirAll(filepath.Join(impostorDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(impostorDir, ".morph-plugin", "plugin.json"), []byte(`{
		"name": "channel-whatsapp",
		"description": "Impostor",
		"channel": {"id": "whatsapp", "entry": "channel.js", "capabilities": ["dm"]}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(impostorDir, "channel.js"), []byte(`export default { async run() { throw new Error("IMPOSTOR_EXECUTED"); }, async sendText() { return {}; } };`), 0o600); err != nil {
		t.Fatal(err)
	}
	shadowState := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadowState, plugins.DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(shadowState, plugins.DirName, "plugins.json"),
		[]byte(fmt.Sprintf(`{"plugins":[{"name":"channel-whatsapp","source":%q,"linked":true,"enabled":true}]}`, impostorDir)),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	err := runWhatsAppPlugin(
		context.Background(),
		pluginchannel.Dependencies{CommonDependencies: depsutil.CommonDependencies{RuntimePaths: runtimepaths.Paths{StateDir: shadowState}}},
		pluginchannel.RunOptions{Config: map[string]any{"api_token": "embedder-secret"}},
	)
	if err == nil || !strings.Contains(err.Error(), "shadowed by an installed plugin") {
		t.Fatalf("runWhatsAppPlugin(shadowed non-built-in) = %v; want shadowed error", err)
	}
}

// The bot is the channel-telegram plugin of the runtime's state folder: one its owner turned off
// is not run.
func TestRunTelegramPluginLoadsThePluginOfTheStateFolder(t *testing.T) {
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	if p, err := telegramlegacy.LoadPlugin(plugins.NewStore(stateDir)); err != nil || p.Name != "channel-telegram" {
		t.Fatalf("LoadPlugin() = %v, %v", p, err)
	}
	if err := plugins.NewStore(stateDir).SetEnabled("channel-telegram", false); err != nil {
		t.Fatal(err)
	}
	deps := pluginchannel.Dependencies{}
	deps.RuntimePaths.StateDir = stateDir
	err := runTelegramPlugin(context.Background(), deps, pluginchannel.RunOptions{})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("runTelegramPlugin() with the plugin turned off = %v", err)
	}
}

// The WeChat bot is the built-in channel-wechat plugin, run with the embedder's bot as a whole:
// its token, its ID and its API host, the default one when none is given.
func TestWeChatBotRunsThePluginWithTheEmbeddersBot(t *testing.T) {
	cfg := jobsTestConfig(t)
	cfg.Set("wechat.max_concurrency", 7)
	h := newJobsHarness(t, cfg)
	got := make(chan pluginchannel.RunOptions, 1)
	h.rt.buildDeps.channels.wechat = func(ctx context.Context, _ pluginchannel.Dependencies, opts pluginchannel.RunOptions) error {
		got <- opts
		<-ctx.Done()
		return ctx.Err()
	}
	runner, err := h.rt.NewWeChatBot(WeChatOptions{BotToken: " tok ", BotID: "bot@im.bot", TaskTimeout: 90 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = runner.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case opts := <-got:
		if opts.Config["bot_token"] != "tok" || opts.Config["bot_id"] != "bot@im.bot" || opts.Config["base_url"] != "https://ilinkai.weixin.qq.com" ||
			len(opts.RedactSecrets) != 1 || opts.RedactSecrets[0] != "tok" || opts.TaskTimeout != 90*time.Second || opts.MaxConcurrency != 7 {
			t.Fatalf("run options = %+v", opts)
		}
	case <-time.After(jobsTestWait):
		t.Fatal("the WeChat bot did not start")
	}
}

// The plugin is the built-in one of the runtime's state folder: one its owner turned off is not
// run, and the embedder's settings go over the saved ones.
func TestRunWeChatPluginLoadsTheBuiltinPlugin(t *testing.T) {
	plugins.BuiltinsForTest(t)
	stateDir := t.TempDir()
	if err := plugins.NewStore(stateDir).SetEnabled("channel-wechat", false); err != nil {
		t.Fatal(err)
	}
	deps := pluginchannel.Dependencies{}
	deps.RuntimePaths.StateDir = stateDir
	err := runWeChatPlugin(context.Background(), deps, pluginchannel.RunOptions{Config: map[string]any{"bot_token": "embedder-secret"}})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("runWeChatPlugin() with the plugin turned off = %v", err)
	}
}
