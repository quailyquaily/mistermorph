// Package blueskycmd is `morph bluesky`: run a Bluesky account (direct messages, mentions and
// posts). It runs the built-in channel-bluesky plugin, as `morph plugins channel bluesky` does,
// under the command and flags the Go runtime had.
package blueskycmd

import (
	"strings"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/blueskylegacy"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Dependencies are those of `morph plugins channel`.
type Dependencies = pluginscmd.ChannelDependencies

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bluesky",
		Short: "Run a Bluesky account: answer direct messages and public mentions",
		Long: "Run the built-in channel-bluesky plugin. Its settings are the plugin's (Settings > Channels,\n" +
			"`morph plugins config channel-bluesky`, or BLUESKY_IDENTIFIER and BLUESKY_APP_PASSWORD); a setting\n" +
			"left unset there is taken from the legacy bluesky.* config keys.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return pluginscmd.BuiltinChannelRun(cmd.Context(), d, blueskylegacy.PluginName, runOptions(cmd))
		},
	}
	cmd.Flags().String("bluesky-identifier", "", "Handle or DID of the agent's Bluesky account.")
	cmd.Flags().String("bluesky-app-password", "", "App password with direct-message access.")
	cmd.Flags().Duration("bluesky-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("bluesky-max-concurrency", 0, "Max number of Bluesky conversations processed concurrently.")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/.")
	return cmd
}

// runOptions turns the command's flags, and the legacy keys that configure the run, into what
// `plugins channel` takes. A flag that is given wins over every saved setting.
func runOptions(cmd *cobra.Command) pluginscmd.ChannelRunOptions {
	legacy := blueskylegacy.RunSettingsFrom(viper.GetViper())
	opts := pluginscmd.ChannelRunOptions{
		TaskTimeout:    legacy.TaskTimeout,
		MaxConcurrency: legacy.MaxConcurrency,
		ServerListen:   legacy.ServerListen,
		InspectPrompt:  configutil.FlagOrViperBool(cmd, "inspect-prompt", ""),
		InspectRequest: configutil.FlagOrViperBool(cmd, "inspect-request", ""),
	}
	if cmd.Flags().Changed("bluesky-task-timeout") {
		opts.TaskTimeout, _ = cmd.Flags().GetDuration("bluesky-task-timeout")
	}
	if cmd.Flags().Changed("bluesky-max-concurrency") {
		opts.MaxConcurrency, _ = cmd.Flags().GetInt("bluesky-max-concurrency")
	}
	if opts.MaxConcurrency <= 0 {
		opts.MaxConcurrency = configdefaults.DefaultChannelMaxConcurrency
	}
	for flag, key := range map[string]string{"bluesky-identifier": "identifier", "bluesky-app-password": "app_password"} {
		if value, _ := cmd.Flags().GetString(flag); strings.TrimSpace(value) != "" {
			opts.Set = append(opts.Set, key+"="+strings.TrimSpace(value))
		}
	}
	return opts
}
