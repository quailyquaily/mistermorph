// Package mixincmd is `morph mixin`: run a Mixin Messenger bot. Mixin is the built-in
// channel-mixin plugin; the command runs that plugin, and keeps the flags and the mixin.* config
// keys the Go runtime had.
package mixincmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/mixinlegacy"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mixin",
		Short: "Run a Mixin Messenger bot",
		Long: "Run the built-in channel-mixin plugin: a Mixin Messenger bot over the Blaze WebSocket.\n" +
			"The bot's keystore is read from the plugin's settings (Settings > Channels > Mixin, or\n" +
			"MIXIN_KEYSTORE_JSON), then from the file named by --mixin-keystore-file, mixin.keystore_file\n" +
			"in the config file or MISTER_MORPH_MIXIN_KEYSTORE_FILE, or from MISTER_MORPH_MIXIN_KEYSTORE_JSON.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			run, err := runOptions(cmd)
			if err != nil {
				return err
			}
			err = pluginscmd.RunChannel(cmd.Context(), d, run)
			if errors.Is(err, pluginscmd.ErrChannelNotConfigured) {
				// A keystore file that is set and cannot be used is the reason, said as such.
				if problem := mixinlegacy.Problem(viper.GetViper()); problem != nil {
					return problem
				}
				return fmt.Errorf("%w (set the keystore in Settings > Channels > Mixin, or via --mixin-keystore-file, mixin.keystore_file or MISTER_MORPH_MIXIN_KEYSTORE_FILE)", err)
			}
			return err
		},
	}

	cmd.Flags().String("mixin-keystore-file", "", "Mixin Messenger Ed25519 keystore file.")
	cmd.Flags().StringArray("mixin-allowed-conversation-id", nil, "Allowed Mixin conversation UUID(s). If empty, allows all conversations.")
	cmd.Flags().Duration("mixin-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("mixin-max-concurrency", configdefaults.DefaultChannelMaxConcurrency, "Max number of Mixin conversations processed concurrently.")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/prompt_mixin_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/request_mixin_YYYYMMDD_HHmmss.md.")

	return cmd
}

// runOptions turns the command's flags, and the mixin.* keys behind them, into a run of the
// program's own Mixin plugin. It is named as a built-in, never as a target to look up: a folder
// called channel-mixin in the working directory, or an installed plugin that claims Mixin, is
// not what `morph mixin` runs. A keystore or an allowlist is passed on only when its flag gives
// one; the plugin's own settings and the older keys are found by the run. It fails when
// --mixin-keystore-file names a file that cannot be used.
func runOptions(cmd *cobra.Command) (pluginscmd.ChannelRun, error) {
	legacy := mixinlegacy.RunSettingsFrom(viper.GetViper())
	o := pluginscmd.ChannelRun{
		Builtin:        mixinlegacy.PluginName,
		TaskTimeout:    configutil.FlagOrViperDuration(cmd, "mixin-task-timeout", "mixin.task_timeout"),
		MaxConcurrency: configutil.FlagOrViperInt(cmd, "mixin-max-concurrency", "mixin.max_concurrency"),
		ServerListen:   legacy.ServerListen,
		InspectPrompt:  configutil.FlagOrViperBool(cmd, "inspect-prompt", ""),
		InspectRequest: configutil.FlagOrViperBool(cmd, "inspect-request", ""),
	}
	if cmd.Flags().Changed("mixin-keystore-file") {
		path, _ := cmd.Flags().GetString("mixin-keystore-file")
		if path = strings.TrimSpace(path); path != "" {
			// A relative path is taken from the folder of the config file, as the Go runtime took it.
			keystore, err := mixinlegacy.ReadKeystoreFile(pathutil.ResolveConfigRelativePath(path, viper.GetString("config")))
			if err != nil {
				return pluginscmd.ChannelRun{}, err
			}
			o.Set = append(o.Set, mixinlegacy.KeystoreField+"="+keystore)
		}
	}
	if cmd.Flags().Changed("mixin-allowed-conversation-id") {
		values, _ := cmd.Flags().GetStringArray("mixin-allowed-conversation-id")
		var kept []string
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" {
				kept = append(kept, value)
			}
		}
		if len(kept) > 0 {
			o.Set = append(o.Set, mixinlegacy.AllowedConversationsField+"="+strings.Join(kept, ","))
		}
	}
	return o, nil
}
