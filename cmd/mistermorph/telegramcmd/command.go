// Package telegramcmd is `morph telegram`: the command a Telegram bot was started with before
// Telegram became the built-in channel-telegram plugin. It runs that plugin, as
// `morph plugins channel telegram` does, and takes the flags and the telegram.* config keys of old.
package telegramcmd

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/telegramlegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Dependencies are those of `plugins channel`.
type Dependencies = pluginscmd.ChannelDependencies

// runChannel runs the plugin; a test puts its own in to see what the command asks for.
var runChannel = pluginscmd.RunChannel

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "telegram",
		Short: "Run a Telegram bot that chats with the agent",
		Long: "Run the built-in Telegram channel plugin (the same as `morph plugins channel telegram`).\n" +
			"The bot's settings are the plugin's (Console Settings > Channels); a setting that is not made\n" +
			"there is read from the telegram.* config keys and MISTER_MORPH_TELEGRAM_BOT_TOKEN.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			err := runChannel(cmd.Context(), d, channelRun(cmd, viper.GetViper()))
			if errors.Is(err, pluginscmd.ErrChannelNotConfigured) {
				return fmt.Errorf("missing Telegram bot token: set it in Console Settings > Channels, or pass --telegram-bot-token, or set telegram.bot_token or MISTER_MORPH_TELEGRAM_BOT_TOKEN")
			}
			return err
		},
	}

	cmd.Flags().String("telegram-bot-token", "", "Telegram bot token.")
	cmd.Flags().StringArray("telegram-allowed-chat-id", nil, "Allowed chat id(s). If empty, allows all.")
	cmd.Flags().String("telegram-group-trigger-mode", "", "Group trigger mode: strict|smart|talkative (default: the plugin's setting, else strict).")
	cmd.Flags().Float64("telegram-addressing-confidence-threshold", configdefaults.DefaultAddressingThreshold, "Minimum confidence (0-1) required to accept an addressing LLM decision.")
	cmd.Flags().Float64("telegram-addressing-interject-threshold", configdefaults.DefaultAddressingThreshold, "Minimum interject (0-1) allowed to accept an addressing LLM decision.")
	cmd.Flags().Duration("telegram-poll-timeout", configdefaults.DefaultTelegramPollTimeout, "Long polling timeout for getUpdates (1s to 60s).")
	cmd.Flags().Duration("telegram-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("telegram-max-concurrency", configdefaults.DefaultChannelMaxConcurrency, "Max number of chats processed concurrently.")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/.")

	return cmd
}

// channelRun is the run the command's flags and the legacy telegram.* keys ask for. A flag that
// was given comes before the plugin's own setting; a legacy key comes after it, which
// telegramlegacy sees to when the plugin's settings are read.
func channelRun(cmd *cobra.Command, r telegramlegacy.RunReader) pluginscmd.ChannelRun {
	legacy := telegramlegacy.RunSettingsFromReader(r)
	flags := cmd.Flags()
	in := pluginscmd.ChannelRun{
		// The plugin this program carries, and no folder or installed plugin of its name: the
		// command hands it the bot's token.
		Builtin:                       telegramlegacy.PluginName,
		RecordUntriggered:             legacy.RecordUntriggered,
		TaskTimeout:                   legacy.TaskTimeout,
		MaxConcurrency:                legacy.MaxConcurrency,
		ServerListen:                  legacy.ServerListen,
		AddressingConfidenceThreshold: legacy.AddressingConfidenceThreshold,
		AddressingInterjectThreshold:  legacy.AddressingInterjectThreshold,
	}
	if flags.Changed("telegram-bot-token") {
		token, _ := flags.GetString("telegram-bot-token")
		in.Set = append(in.Set, "bot_token="+strings.TrimSpace(token))
	}
	if flags.Changed("telegram-allowed-chat-id") {
		ids, _ := flags.GetStringArray("telegram-allowed-chat-id")
		in.Set = append(in.Set, "allowed_chat_ids="+strings.Join(ids, ","))
	}
	if flags.Changed("telegram-poll-timeout") {
		timeout, _ := flags.GetDuration("telegram-poll-timeout")
		seconds := min(max(int(timeout/time.Second), 1), 60)
		in.Set = append(in.Set, "poll_timeout_seconds="+strconv.Itoa(seconds))
	}
	if flags.Changed("telegram-group-trigger-mode") {
		in.GroupTriggerMode, _ = flags.GetString("telegram-group-trigger-mode")
	}
	if flags.Changed("telegram-addressing-confidence-threshold") {
		in.AddressingConfidenceThreshold, _ = flags.GetFloat64("telegram-addressing-confidence-threshold")
	}
	if flags.Changed("telegram-addressing-interject-threshold") {
		in.AddressingInterjectThreshold, _ = flags.GetFloat64("telegram-addressing-interject-threshold")
	}
	if flags.Changed("telegram-task-timeout") {
		in.TaskTimeout, _ = flags.GetDuration("telegram-task-timeout")
	}
	if flags.Changed("telegram-max-concurrency") {
		in.MaxConcurrency, _ = flags.GetInt("telegram-max-concurrency")
	}
	in.InspectPrompt, _ = flags.GetBool("inspect-prompt")
	in.InspectRequest, _ = flags.GetBool("inspect-request")
	return in
}
