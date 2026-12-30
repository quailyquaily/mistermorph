// Package larkcmd is `morph lark`: run a Lark / Feishu bot over the long connection. Lark is the
// built-in channel-lark plugin; the command runs that plugin, and keeps the flags and the lark.*
// config keys the Go runtime had.
package larkcmd

import (
	"strings"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/larklegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lark",
		Short: "Run a Lark / Feishu bot with WebSocket ingress",
		Long: "Run the built-in channel-lark plugin: a Lark / Feishu bot over the long connection.\n" +
			"The app's credentials are read from the plugin's settings (Settings > Channels > Lark, or\n" +
			"LARK_APP_ID and LARK_APP_SECRET), then from lark.app_id and lark.app_secret in the config\n" +
			"file, then from MISTER_MORPH_LARK_APP_ID and MISTER_MORPH_LARK_APP_SECRET.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return pluginscmd.RunChannel(cmd.Context(), d, runOptions(cmd))
		},
	}

	cmd.Flags().String("lark-app-id", "", "Lark app id.")
	cmd.Flags().String("lark-app-secret", "", "Lark app secret.")
	cmd.Flags().StringArray("lark-allowed-chat-id", nil, "Allowed Lark chat id(s). If empty, allows all chats.")
	cmd.Flags().String("lark-group-trigger-mode", "", "Group trigger mode: strict|smart|talkative (default: the plugin's setting).")
	cmd.Flags().Float64("lark-addressing-confidence-threshold", configdefaults.DefaultAddressingThreshold, "Minimum confidence (0-1) required to accept an addressing LLM decision.")
	cmd.Flags().Float64("lark-addressing-interject-threshold", configdefaults.DefaultAddressingThreshold, "Minimum interject (0-1) required to accept an addressing LLM decision.")
	cmd.Flags().Duration("lark-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("lark-max-concurrency", configdefaults.DefaultChannelMaxConcurrency, "Max number of Lark conversations processed concurrently.")
	cmd.Flags().String("lark-base-url", "", "Lark Open API base URL (default: the plugin's setting, "+configdefaults.DefaultLarkBaseURL+").")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/prompt_lark_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/request_lark_YYYYMMDD_HHmmss.md.")

	return cmd
}

// runOptions turns the command's flags, and the lark.* keys behind them, into a run of the
// program's own Lark plugin. It is named as a built-in, never as a target to look up: a folder
// called channel-lark in the working directory, or an installed plugin that claims Lark, is not
// what `morph lark` runs. A credential or the allowlist is passed on only when its flag gives
// one; the plugin's own settings and the older keys are found by the run.
func runOptions(cmd *cobra.Command) pluginscmd.ChannelRun {
	legacy := larklegacy.RunSettingsFrom(viper.GetViper())
	o := pluginscmd.ChannelRun{
		Builtin:                       larklegacy.PluginName,
		TaskTimeout:                   configutil.FlagOrViperDuration(cmd, "lark-task-timeout", "lark.task_timeout"),
		MaxConcurrency:                configutil.FlagOrViperInt(cmd, "lark-max-concurrency", "lark.max_concurrency"),
		ServerListen:                  legacy.ServerListen,
		RecordUntriggered:             legacy.RecordUntriggered,
		AddressingConfidenceThreshold: configutil.FlagOrViperFloat64(cmd, "lark-addressing-confidence-threshold", "lark.addressing_confidence_threshold"),
		AddressingInterjectThreshold:  configutil.FlagOrViperFloat64(cmd, "lark-addressing-interject-threshold", "lark.addressing_interject_threshold"),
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
	setString("lark-app-id", larklegacy.AppIDField)
	setString("lark-app-secret", larklegacy.AppSecretField)
	if cmd.Flags().Changed("lark-allowed-chat-id") {
		values, _ := cmd.Flags().GetStringArray("lark-allowed-chat-id")
		var kept []string
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" {
				kept = append(kept, value)
			}
		}
		if len(kept) > 0 {
			o.Set = append(o.Set, "allowed_chat_ids="+strings.Join(kept, ","))
		}
	}
	setString("lark-base-url", "base_url")
	if cmd.Flags().Changed("lark-group-trigger-mode") {
		o.GroupTriggerMode, _ = cmd.Flags().GetString("lark-group-trigger-mode")
		o.GroupTriggerMode = strings.TrimSpace(o.GroupTriggerMode)
	}
	return o
}
