// Package slackcmd is `morph slack`: run a Slack bot over Socket Mode. Slack is the built-in
// channel-slack plugin; the command runs that plugin, and keeps the flags and the slack.* config
// keys the Go runtime had.
package slackcmd

import (
	"strings"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/slacklegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "slack",
		Short: "Run a Slack bot with Socket Mode",
		Long: "Run the built-in channel-slack plugin: a Slack bot over Socket Mode.\n" +
			"The tokens are read from the plugin's settings (Settings > Channels > Slack, or\n" +
			"SLACK_BOT_TOKEN and SLACK_APP_TOKEN), then from slack.bot_token and slack.app_token\n" +
			"in the config file, then from MISTER_MORPH_SLACK_BOT_TOKEN and MISTER_MORPH_SLACK_APP_TOKEN.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return pluginscmd.RunChannel(cmd.Context(), d, runOptions(cmd))
		},
	}

	cmd.Flags().String("slack-bot-token", "", "Slack bot token (xoxb-...).")
	cmd.Flags().String("slack-app-token", "", "Slack app-level token for Socket Mode (xapp-...).")
	cmd.Flags().StringArray("slack-allowed-team-id", nil, "Allowed Slack team id(s). If empty, every workspace the app is in is allowed.")
	cmd.Flags().StringArray("slack-allowed-channel-id", nil, "Allowed Slack channel id(s). If empty, allows all channels in allowed teams.")
	cmd.Flags().String("slack-group-trigger-mode", "", "Group trigger mode: strict|smart|talkative (default: the plugin's setting).")
	cmd.Flags().Float64("slack-addressing-confidence-threshold", configdefaults.DefaultAddressingThreshold, "Minimum confidence (0-1) required to accept an addressing LLM decision.")
	cmd.Flags().Float64("slack-addressing-interject-threshold", configdefaults.DefaultAddressingThreshold, "Minimum interject (0-1) required to accept an addressing LLM decision.")
	cmd.Flags().Duration("slack-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("slack-max-concurrency", configdefaults.DefaultChannelMaxConcurrency, "Max number of Slack conversations processed concurrently.")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/prompt_slack_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/request_slack_YYYYMMDD_HHmmss.md.")

	return cmd
}

// runOptions turns the command's flags, and the slack.* keys behind them, into a run of the
// program's own Slack plugin. It is named as a built-in, never as a target to look up: a folder
// called channel-slack in the working directory, or an installed plugin that claims Slack, is
// not what `morph slack` runs. A token or an allowlist is passed on only when its flag gives
// one; the plugin's own settings and the older keys are found by the run.
func runOptions(cmd *cobra.Command) pluginscmd.ChannelRunOptions {
	legacy := slacklegacy.RunSettingsFrom(viper.GetViper())
	o := pluginscmd.ChannelRunOptions{
		Builtin:                       slacklegacy.PluginName,
		TaskTimeout:                   configutil.FlagOrViperDuration(cmd, "slack-task-timeout", "slack.task_timeout"),
		MaxConcurrency:                configutil.FlagOrViperInt(cmd, "slack-max-concurrency", "slack.max_concurrency"),
		ServerListen:                  legacy.ServerListen,
		RecordUntriggered:             legacy.RecordUntriggered,
		AddressingConfidenceThreshold: configutil.FlagOrViperFloat64(cmd, "slack-addressing-confidence-threshold", "slack.addressing_confidence_threshold"),
		AddressingInterjectThreshold:  configutil.FlagOrViperFloat64(cmd, "slack-addressing-interject-threshold", "slack.addressing_interject_threshold"),
		InspectPrompt:                 configutil.FlagOrViperBool(cmd, "inspect-prompt", ""),
		InspectRequest:                configutil.FlagOrViperBool(cmd, "inspect-request", ""),
	}
	setString := func(flag, key string) {
		if !cmd.Flags().Changed(flag) {
			return
		}
		if value, _ := cmd.Flags().GetString(flag); strings.TrimSpace(value) != "" {
			o.Set = append(o.Set, key+"="+strings.TrimSpace(value))
		}
	}
	setList := func(flag, key string) {
		if !cmd.Flags().Changed(flag) {
			return
		}
		values, _ := cmd.Flags().GetStringArray(flag)
		var kept []string
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" {
				kept = append(kept, value)
			}
		}
		if len(kept) > 0 {
			o.Set = append(o.Set, key+"="+strings.Join(kept, ","))
		}
	}
	setString("slack-bot-token", slacklegacy.BotTokenField)
	setString("slack-app-token", slacklegacy.AppTokenField)
	setList("slack-allowed-team-id", "allowed_team_ids")
	setList("slack-allowed-channel-id", "allowed_channel_ids")
	if cmd.Flags().Changed("slack-group-trigger-mode") {
		o.GroupTriggerMode, _ = cmd.Flags().GetString("slack-group-trigger-mode")
		o.GroupTriggerMode = strings.TrimSpace(o.GroupTriggerMode)
	}
	return o
}
