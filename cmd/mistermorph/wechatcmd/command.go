// Package wechatcmd is `morph wechat`: run the WeChat bot, and sign it in with a QR code. WeChat
// is the built-in channel-wechat plugin; the command runs it as `morph plugins channel wechat`
// does, signs it in as `morph plugins login channel-wechat` does, and keeps the flags and the
// wechat.* config keys the Go runtime had.
package wechatcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Dependencies are those of `morph plugins channel`, and the config file a sign-out clears the
// bot of an older version from.
type Dependencies struct {
	pluginscmd.ChannelDependencies
	// ConfigPath is the config file that may hold wechat.bot_token of an older version.
	ConfigPath func() (string, error)
}

// The plugin's sign-in and sign-out, and the run; a test puts its own in.
var (
	runChannel    = pluginscmd.RunChannel
	loginBuiltin  = pluginscmd.LoginBuiltin
	logoutBuiltin = pluginscmd.LogoutBuiltin
	clearLegacy   = func(ctx context.Context, configPath string) error {
		_, err := wechatlegacy.ClearConfig(ctx, configPath, secref.NewOSStore())
		return err
	}
)

func NewCommand(d Dependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "wechat",
		Short: "Run a WeChat bot (private chats, over Tencent's iLink protocol)",
		Long: "Run the built-in channel-wechat plugin: a WeChat bot's private chats.\n" +
			"The bot is bound with `morph wechat login` (or Settings > Channels > WeChat in the Console),\n" +
			"which saves its token as the plugin's settings. A token given as WECHAT_BOT_TOKEN, or left by\n" +
			"an older version in wechat.bot_token or MISTER_MORPH_WECHAT_BOT_TOKEN, is used as well.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			err := runChannel(cmd.Context(), d.ChannelDependencies, runOptions(cmd))
			if errors.Is(err, pluginscmd.ErrChannelNotConfigured) {
				return fmt.Errorf("%w\nno WeChat bot is connected: run `morph wechat login` first, or set %s", err, wechatlegacy.TokenEnv)
			}
			return err
		},
	}
	cmd.Flags().String("wechat-bot-token", "", "WeChat bot token (normally saved by `morph wechat login`).")
	cmd.Flags().Duration("wechat-task-timeout", 0, "Per-message agent timeout (0 uses --timeout).")
	cmd.Flags().Int("wechat-max-concurrency", 0, "Max number of WeChat conversations processed concurrently.")
	cmd.Flags().Bool("inspect-prompt", false, "Dump prompts (messages) to ./dump/prompt_wechat_YYYYMMDD_HHmmss.md.")
	cmd.Flags().Bool("inspect-request", false, "Dump LLM request/response payloads to ./dump/request_wechat_YYYYMMDD_HHmmss.md.")
	cmd.AddCommand(newLoginCommand(), newLogoutCommand(d))
	return cmd
}

// runOptions turns the command's flags, and the wechat.* keys behind them, into a run of the
// built-in plugin. The bot token is passed on only when the flag gives one: the plugin's own
// settings and the older keys are found by the run.
func runOptions(cmd *cobra.Command) pluginscmd.ChannelRun {
	o := pluginscmd.ChannelRun{
		Builtin:        wechatlegacy.PluginName,
		TaskTimeout:    configutil.FlagOrViperDuration(cmd, "wechat-task-timeout", "wechat.task_timeout"),
		MaxConcurrency: configutil.FlagOrViperInt(cmd, "wechat-max-concurrency", "wechat.max_concurrency"),
		ServerListen:   strings.TrimSpace(viper.GetString("wechat.serve_listen")),
		InspectPrompt:  configutil.FlagOrViperBool(cmd, "inspect-prompt", ""),
		InspectRequest: configutil.FlagOrViperBool(cmd, "inspect-request", ""),
	}
	if cmd.Flags().Changed("wechat-bot-token") {
		if token, _ := cmd.Flags().GetString("wechat-bot-token"); strings.TrimSpace(token) != "" {
			o.Set = append(o.Set, wechatlegacy.TokenField+"="+strings.TrimSpace(token))
		}
	}
	return o
}

func newLoginCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "login",
		Short: "Connect a WeChat bot by scanning a QR code",
		Long: "Runs the QR sign-in of the built-in channel-wechat plugin, as `morph plugins login\n" +
			"channel-wechat` does: prints the link whose QR code WeChat scans, waits until the sign-in is\n" +
			"confirmed on the phone, asks for the verification code when WeChat wants one, and saves the\n" +
			"bot as the plugin's settings (the token goes to the system keyring).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := loginBuiltin(cmd.Context(), wechatlegacy.PluginName, cmd.InOrStdin(), cmd.OutOrStdout()); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Start it with: morph wechat")
			return nil
		},
	}
}

func newLogoutCommand(d Dependencies) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Disconnect the WeChat bot and delete its token",
		Long: "Clears the bot the built-in channel-wechat plugin was signed in to, and the bot an older\n" +
			"version left in the config file (wechat.bot_token, wechat.bot_id, wechat.base_url).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := logoutBuiltin(cmd.Context(), wechatlegacy.PluginName); err != nil {
				return err
			}
			// The older bot would otherwise stand in for the plugin's own again.
			if d.ConfigPath != nil {
				configPath, err := d.ConfigPath()
				if err != nil {
					return err
				}
				if err := clearLegacy(cmd.Context(), configPath); err != nil {
					return err
				}
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Disconnected. Removed the WeChat bot.")
			if strings.TrimSpace(wechatlegacy.EnvToken()) != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "%s is still set in the environment: unset it to keep the bot disconnected.\n", wechatlegacy.TokenEnv)
			}
			return nil
		},
	}
}
