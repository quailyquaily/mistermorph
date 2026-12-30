// Package whatsappcmd is `morph whatsapp`: run a WhatsApp agent. WhatsApp is the built-in
// channel-whatsapp plugin; the command runs it as `morph plugins channel whatsapp` does, and
// keeps the flags and the whatsapp.* config keys the Go runtime had.
package whatsappcmd

import (
	"strings"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/whatsapplegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Dependencies are those of `morph plugins channel`.
type Dependencies = pluginscmd.ChannelDependencies

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "whatsapp",
		Short: "Run a WhatsApp agent (a private chat with its creator, over the Agent Platform)",
		Long: "Run the built-in channel-whatsapp plugin: a WhatsApp agent's private chat with its creator.\n" +
			"The API key is read from the plugin's settings (Settings > Channels > WhatsApp, or\n" +
			"WHATSAPP_API_TOKEN), then from whatsapp.api_token or MISTER_MORPH_WHATSAPP_API_TOKEN.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return pluginscmd.RunBuiltinChannel(cmd.Context(), d, runOptions(cmd))
		},
	}
	cmd.Flags().String("whatsapp-api-token", "", "The agent's API key (WhatsApp > Settings > Agents, then Chat info > API key).")
	cmd.Flags().Duration("whatsapp-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("whatsapp-max-concurrency", 0, "Max number of WhatsApp conversations processed concurrently.")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/prompt_whatsapp_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/request_whatsapp_YYYYMMDD_HHmmss.md.")
	return cmd
}

// runOptions turns the command's flags, and the whatsapp.* keys behind them, into a run of the
// built-in plugin. The API key is passed on only when the flag gives one: the plugin's own
// settings and the older key are found by the run.
func runOptions(cmd *cobra.Command) pluginscmd.ChannelRunOptions {
	o := pluginscmd.ChannelRunOptions{
		Target:         whatsapplegacy.PluginName,
		Builtin:        true,
		TaskTimeout:    configutil.FlagOrViperDuration(cmd, "whatsapp-task-timeout", "whatsapp.task_timeout"),
		MaxConcurrency: configutil.FlagOrViperInt(cmd, "whatsapp-max-concurrency", "whatsapp.max_concurrency"),
		ServerListen:   strings.TrimSpace(viper.GetString("whatsapp.serve_listen")),
		InspectPrompt:  configutil.FlagOrViperBool(cmd, "inspect-prompt", ""),
		InspectRequest: configutil.FlagOrViperBool(cmd, "inspect-request", ""),
	}
	if cmd.Flags().Changed("whatsapp-api-token") {
		if token, _ := cmd.Flags().GetString("whatsapp-api-token"); strings.TrimSpace(token) != "" {
			o.Set = append(o.Set, whatsapplegacy.TokenField+"="+strings.TrimSpace(token))
		}
	}
	return o
}
