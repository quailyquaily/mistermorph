package telegramcmd

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/spf13/viper"
)

// runTelegram runs `morph telegram` with args and returns what it asked `plugins channel` for.
func runTelegram(t *testing.T, runErr error, args ...string) (pluginscmd.ChannelRun, error) {
	t.Helper()
	var got pluginscmd.ChannelRun
	calls := 0
	prev := runChannel
	runChannel = func(_ context.Context, _ pluginscmd.ChannelDependencies, in pluginscmd.ChannelRun) error {
		calls++
		got = in
		return runErr
	}
	t.Cleanup(func() { runChannel = prev })

	cmd := NewCommand(Dependencies{})
	cmd.SetArgs(args)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.Execute()
	if calls != 1 {
		t.Fatalf("the plugin channel was run %d times, want once", calls)
	}
	return got, err
}

// `morph telegram` runs the channel-telegram plugin. With no flags it asks for nothing of its
// own: the plugin's settings and the telegram.* keys decide.
func TestTelegramCommandRunsThePluginChannel(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	got, err := runTelegram(t, nil)
	if err != nil {
		t.Fatalf("morph telegram: %v", err)
	}
	if got.Builtin != "channel-telegram" || got.Target != "" {
		t.Fatalf("Builtin = %q, Target = %q: want the built-in plugin, and nothing looked up by name", got.Builtin, got.Target)
	}
	if len(got.Set) != 0 || got.GroupTriggerMode != "" || got.TaskTimeout != 0 || got.MaxConcurrency != 0 || got.ServerListen != "" {
		t.Fatalf("with no flags the command asked for %+v", got)
	}
}

func TestTelegramCommandFlagsAndLegacyKeys(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("telegram.task_timeout", "90s")
	viper.Set("telegram.max_concurrency", 3)
	viper.Set("telegram.record_untriggered", true)
	viper.Set("telegram.serve_listen", "127.0.0.1:8787")
	viper.Set("telegram.addressing_confidence_threshold", 0.7)
	viper.Set("telegram.addressing_interject_threshold", 0.8)

	t.Run("the telegram keys say how the channel is run", func(t *testing.T) {
		got, err := runTelegram(t, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := pluginscmd.ChannelRun{
			Builtin: "channel-telegram", RecordUntriggered: true, TaskTimeout: 90 * time.Second, MaxConcurrency: 3,
			ServerListen: "127.0.0.1:8787", AddressingConfidenceThreshold: 0.7, AddressingInterjectThreshold: 0.8,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("run = %+v, want %+v", got, want)
		}
	})

	t.Run("a flag comes before the plugin's setting and the key", func(t *testing.T) {
		got, err := runTelegram(t, nil,
			"--telegram-bot-token", " 1:flag-token ",
			"--telegram-allowed-chat-id", "5", "--telegram-allowed-chat-id", "-100123",
			"--telegram-poll-timeout", "5m",
			"--telegram-group-trigger-mode", "smart",
			"--telegram-task-timeout", "30s",
			"--telegram-max-concurrency", "2",
			"--telegram-addressing-confidence-threshold", "0.9",
			"--inspect-prompt",
		)
		if err != nil {
			t.Fatal(err)
		}
		wantSet := []string{"bot_token=1:flag-token", "allowed_chat_ids=5,-100123", "poll_timeout_seconds=60"}
		if !reflect.DeepEqual(got.Set, wantSet) {
			t.Fatalf("Set = %q, want %q", got.Set, wantSet)
		}
		if got.GroupTriggerMode != "smart" || got.TaskTimeout != 30*time.Second || got.MaxConcurrency != 2 {
			t.Fatalf("run = %+v", got)
		}
		if got.AddressingConfidenceThreshold != 0.9 || got.AddressingInterjectThreshold != 0.8 {
			t.Fatalf("thresholds = %v/%v, want the flag and the key", got.AddressingConfidenceThreshold, got.AddressingInterjectThreshold)
		}
		if !got.InspectPrompt || got.InspectRequest {
			t.Fatalf("inspect flags = %v/%v", got.InspectPrompt, got.InspectRequest)
		}
	})
}

func TestTelegramCommandSaysWhereTheTokenGoes(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)

	_, err := runTelegram(t, fmt.Errorf("plugin %q is %w: bot_token", "channel-telegram", pluginscmd.ErrChannelNotConfigured))
	if err == nil {
		t.Fatal("a missing bot token did not fail")
	}
	for _, want := range []string{"missing Telegram bot token", "--telegram-bot-token", "telegram.bot_token", "MISTER_MORPH_TELEGRAM_BOT_TOKEN"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	other := fmt.Errorf("plugin is disabled")
	if _, err := runTelegram(t, other); err != other {
		t.Fatalf("another failure was reworded: %v", err)
	}
}
