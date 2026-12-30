// Package linecmd is `morph line`: run a LINE bot with webhook ingress. LINE is the built-in
// channel-line plugin; the command runs that plugin, and keeps the flags and the line.* config
// keys the Go runtime had, among them the address and the path its webhook was served at.
package linecmd

import (
	"strings"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/linelegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "line",
		Short: "Run a LINE bot with webhook ingress",
		Long: "Run the built-in channel-line plugin: a LINE Messaging API bot told of messages by webhook.\n" +
			"The webhook is served on --line-webhook-listen at " + linelegacy.WebhookPath + " and at\n" +
			"--line-webhook-path (the path of the Go runtime this command replaced), so a reverse proxy\n" +
			"set up for either keeps working.\n" +
			"The channel access token and channel secret are read from the plugin's settings\n" +
			"(Settings > Channels > LINE, or LINE_CHANNEL_ACCESS_TOKEN and LINE_CHANNEL_SECRET), then from\n" +
			"line.channel_access_token and line.channel_secret in the config file, then from\n" +
			"MISTER_MORPH_LINE_CHANNEL_ACCESS_TOKEN and MISTER_MORPH_LINE_CHANNEL_SECRET.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return pluginscmd.RunChannel(cmd.Context(), d, runOptions(cmd))
		},
	}

	cmd.Flags().String("line-channel-access-token", "", "LINE channel access token.")
	cmd.Flags().String("line-channel-secret", "", "LINE channel secret for webhook signature verification.")
	cmd.Flags().StringArray("line-allowed-group-id", nil, "Allowed LINE group or room id(s). If empty, allows all groups and rooms.")
	cmd.Flags().String("line-group-trigger-mode", "", "Group trigger mode: strict|smart|talkative (default: the plugin's setting).")
	cmd.Flags().Float64("line-addressing-confidence-threshold", configdefaults.DefaultAddressingThreshold, "Minimum confidence (0-1) required to accept an addressing LLM decision.")
	cmd.Flags().Float64("line-addressing-interject-threshold", configdefaults.DefaultAddressingThreshold, "Minimum interject (0-1) required to accept an addressing LLM decision.")
	cmd.Flags().Duration("line-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("line-max-concurrency", configdefaults.DefaultChannelMaxConcurrency, "Max number of LINE conversations processed concurrently.")
	cmd.Flags().String("line-base-url", "", "LINE API base URL (default: the plugin's setting, "+configdefaults.DefaultLineBaseURL+").")
	cmd.Flags().String("line-webhook-listen", configdefaults.DefaultLineWebhookListen, "Listen address for LINE webhook server.")
	cmd.Flags().String("line-webhook-path", configdefaults.DefaultLineWebhookPath, "Further HTTP path for the LINE webhook callback, beside "+linelegacy.WebhookPath+".")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/prompt_line_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/request_line_YYYYMMDD_HHmmss.md.")

	return cmd
}

// runOptions turns the command's flags, and the line.* keys behind them, into a run of the
// program's own LINE plugin. It is named as a built-in, never as a target to look up: a folder
// called channel-line in the working directory, or an installed plugin that claims LINE, is not
// what `morph line` runs. A credential or the allowlist is passed on only when its flag gives
// one; the plugin's own settings and the older keys are found by the run.
func runOptions(cmd *cobra.Command) pluginscmd.ChannelRun {
	legacy := linelegacy.RunSettingsFrom(viper.GetViper())
	o := pluginscmd.ChannelRun{
		Builtin:                       linelegacy.PluginName,
		TaskTimeout:                   configutil.FlagOrViperDuration(cmd, "line-task-timeout", "line.task_timeout"),
		MaxConcurrency:                configutil.FlagOrViperInt(cmd, "line-max-concurrency", "line.max_concurrency"),
		ServerListen:                  legacy.ServerListen,
		RecordUntriggered:             viper.GetBool("line.record_untriggered"),
		AddressingConfidenceThreshold: configutil.FlagOrViperFloat64(cmd, "line-addressing-confidence-threshold", "line.addressing_confidence_threshold"),
		AddressingInterjectThreshold:  configutil.FlagOrViperFloat64(cmd, "line-addressing-interject-threshold", "line.addressing_interject_threshold"),
		WebhookListen:                 strings.TrimSpace(configutil.FlagOrViperString(cmd, "line-webhook-listen", "line.webhook_listen")),
		InspectPrompt:                 configutil.FlagOrViperBool(cmd, "inspect-prompt", ""),
		InspectRequest:                configutil.FlagOrViperBool(cmd, "inspect-request", ""),
	}
	if o.WebhookListen == "" {
		o.WebhookListen = configdefaults.DefaultLineWebhookListen
	}
	// The path LINE was told of before the channel was a plugin is still its webhook.
	if path := strings.TrimSpace(configutil.FlagOrViperString(cmd, "line-webhook-path", "line.webhook_path")); path != "" {
		o.WebhookAliases = map[string]string{path: linelegacy.ChannelID}
	}
	setString := func(flag, key string) {
		if !cmd.Flags().Changed(flag) {
			return
		}
		if value, _ := cmd.Flags().GetString(flag); strings.TrimSpace(value) != "" {
			o.Set = append(o.Set, key+"="+strings.TrimSpace(value))
		}
	}
	setString("line-channel-access-token", linelegacy.AccessTokenField)
	setString("line-channel-secret", linelegacy.SecretField)
	setString("line-base-url", "base_url")
	if cmd.Flags().Changed("line-allowed-group-id") {
		values, _ := cmd.Flags().GetStringArray("line-allowed-group-id")
		var kept []string
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" {
				kept = append(kept, value)
			}
		}
		if len(kept) > 0 {
			o.Set = append(o.Set, "allowed_group_ids="+strings.Join(kept, ","))
		}
	}
	if cmd.Flags().Changed("line-group-trigger-mode") {
		o.GroupTriggerMode, _ = cmd.Flags().GetString("line-group-trigger-mode")
		o.GroupTriggerMode = strings.TrimSpace(o.GroupTriggerMode)
	}
	return o
}
