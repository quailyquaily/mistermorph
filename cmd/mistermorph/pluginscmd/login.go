package pluginscmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/wechatlegacy"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// loginPollEvery is the wait between two polls of a sign-in; newLoginStore the store a sign-in
// saves to. Both are variables for the tests.
var (
	loginPollEvery = 2 * time.Second
	newLoginStore  = func() *plugins.Store { return plugins.NewStore(stateDir()) }
	// newLegacySecretStore is the system keyring a sign-out deletes a config file's ${secret:...}
	// token from.
	newLegacySecretStore = func() secref.OSStore { return secref.NewOSStore() }
)

// pluginsSwitchedOff says the plugins.enabled setting is false: no run uses a plugin then, and the
// Console's sign-in routes refuse to start or go on with a sign-in.
func pluginsSwitchedOff() bool {
	return strings.EqualFold(strings.TrimSpace(viper.GetString("plugins.enabled")), "false")
}

// signOut signs the channel of plugin out as the command line does it: the plugin's own sign-out,
// then, for the built-in WeChat plugin, the bot an older version left in the config file, which
// would be the plugin's again at the next start (wechatlegacy.SignOut). configPath names that
// file; nil takes the one this run read. It returns what is still to be said: the bot tokens the
// environment gives, which no sign-out clears.
func signOut(ctx context.Context, store *plugins.Store, plugin *plugins.Plugin, configPath func() (string, error)) (string, error) {
	if err := store.LoginLogout(ctx, plugin.Name); err != nil {
		return "", err
	}
	if !wechatlegacy.IsBuiltin(plugin) {
		return "", nil
	}
	if configPath == nil {
		configPath = readConfigPath
	}
	path, err := configPath()
	if err != nil {
		return "", err
	}
	if _, err := wechatlegacy.SignOut(ctx, plugin, viper.GetViper(), path, newLegacySecretStore()); err != nil {
		return "", err
	}
	return wechatlegacy.EnvNotice(), nil
}

// readConfigPath is the config file this run was given (--config) or read; "" when it has none.
func readConfigPath() (string, error) {
	path := strings.TrimSpace(viper.GetString("config"))
	if path == "" {
		path = strings.TrimSpace(viper.ConfigFileUsed())
	}
	return pathutil.ExpandHomePath(path), nil
}

func newLoginCmd(configPath func() (string, error)) *cobra.Command {
	var logout bool
	cmd := &cobra.Command{
		Use:   "login <plugin-name | channel-id>",
		Short: "Sign a channel plugin in (QR code or verification code)",
		Long: "Runs the interactive sign-in of an installed channel plugin whose manifest declares one\n" +
			"(channel.login): prints the link, the code or the QR code's text the service gives, waits\n" +
			"until the sign-in is confirmed, asks for a verification code when the service wants one, and\n" +
			"saves the credentials as the plugin's settings (secrets go to the system keyring).\n" +
			"--logout clears them; for channel-wechat it also removes the bot an older version left in\n" +
			"the config file (wechat.bot_token, wechat.bot_id, wechat.base_url).\n\n" +
			"  morph plugins login my-channel\n" +
			"  morph plugins login my-channel --logout\n\n" +
			"Exits with 1 when the sign-in expires or fails.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store := newLoginStore()
			plugin, err := loadLoginTarget(store, args[0])
			if err != nil {
				return err
			}
			if logout {
				notice, err := signOut(cmd.Context(), store, plugin, configPath)
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Signed out of %s.\n", plugin.Name)
				if notice != "" {
					fmt.Fprintln(cmd.OutOrStdout(), notice)
				}
				return nil
			}
			// As the Console's routes do: with plugins off a sign-in neither starts nor goes on,
			// while a sign-out, which only clears what is saved, still runs.
			if pluginsSwitchedOff() {
				return errors.New("plugins are switched off (plugins.enabled is false): switch them on to sign a channel plugin in")
			}
			return runLogin(cmd.Context(), store, plugin, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&logout, "logout", false, "Sign out: run the plugin's loginLogout and clear the saved credentials.")
	return cmd
}

// loadLoginTarget is the installed plugin a sign-in is for: one by that name, or the enabled one
// whose channel has that ID. A sign-in saves settings, so a folder that is not installed has none.
func loadLoginTarget(store *plugins.Store, target string) (*plugins.Plugin, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return nil, errors.New("plugin name or channel ID is required")
	}
	records, err := store.List()
	if err != nil {
		return nil, err
	}
	var found *plugins.Plugin
	for _, rec := range records {
		if strings.EqualFold(rec.Name, trimmed) {
			if found, err = store.Load(rec); err != nil {
				return nil, err
			}
			break
		}
	}
	if found == nil {
		for _, rec := range records {
			if !rec.Enabled {
				continue
			}
			p, loadErr := store.Load(rec)
			if loadErr == nil && p.Channel != nil && strings.EqualFold(p.Channel.ID, trimmed) {
				found = p
				break
			}
		}
	}
	switch {
	case found == nil:
		return nil, fmt.Errorf("no installed plugin or channel matches %q", trimmed)
	case found.ChannelProblem != "":
		return nil, fmt.Errorf("plugin %q has an invalid channel specification: %s", found.Name, found.ChannelProblem)
	case found.Channel == nil:
		return nil, fmt.Errorf("plugin %q does not define a channel", found.Name)
	case found.Channel.Login == nil:
		return nil, fmt.Errorf("plugin %q declares no channel login (channel.login in its manifest)", found.Name)
	}
	return found, nil
}

// runLogin is one sign-in from loginStart to the status that ends it.
func runLogin(ctx context.Context, store *plugins.Store, plugin *plugins.Plugin, in io.Reader, out io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	login := plugin.Channel.Login
	start, err := store.LoginStart(ctx, plugin.Name)
	if err != nil {
		return err
	}
	title := login.Title
	if title == "" {
		title = "Sign in to " + plugin.Channel.Title
	}
	fmt.Fprintln(out, title)
	if login.Description != "" {
		fmt.Fprintln(out, login.Description)
	}
	if start.QRText != "" {
		fmt.Fprintf(out, "QR code text (make a QR code of it, or open it on the phone):\n  %s\n", start.QRText)
	}
	if start.AuthURL != "" {
		fmt.Fprintf(out, "Open: %s\n", start.AuthURL)
	}
	if start.UserCode != "" {
		fmt.Fprintf(out, "Code: %s\n", start.UserCode)
	}
	if start.Message != "" {
		fmt.Fprintln(out, start.Message)
	}
	fmt.Fprintf(out, "Waiting for the sign-in (up to %s)...\n", (time.Duration(start.ExpiresInSec) * time.Second).String())

	deadline := time.Now().Add(time.Duration(start.ExpiresInSec) * time.Second)
	reader := bufio.NewReader(in)
	state := start.State
	code, lastSaid := "", ""
	for {
		// Before every poll, the one that carries a typed code too: past the deadline the sign-in
		// is over, and what a late poll confirmed would be saved after it.
		if !time.Now().Before(deadline) {
			return &exitError{code: 1, msg: "the sign-in expired: start again"}
		}
		if pluginsSwitchedOff() {
			return errors.New("plugins were switched off (plugins.enabled is false): the sign-in was stopped")
		}
		poll, err := store.LoginPoll(ctx, plugin.Name, state, code)
		if err != nil {
			return err
		}
		code = ""
		if poll.State != nil {
			state = poll.State
		}
		said := poll.Status + "\x00" + poll.Message
		switch poll.Status {
		case plugins.LoginStatusConfirmed:
			line := "Signed in."
			if poll.Account != "" {
				line = "Signed in as " + poll.Account + "."
			}
			fmt.Fprintln(out, line)
			if poll.Message != "" {
				fmt.Fprintln(out, poll.Message)
			}
			return nil
		case plugins.LoginStatusExpired:
			return &exitError{code: 1, msg: loginEnd("the sign-in expired: start again", poll.Message)}
		case plugins.LoginStatusError:
			return &exitError{code: 1, msg: loginEnd("the sign-in failed", poll.Message)}
		case plugins.LoginStatusNeedCode:
			if poll.Message != "" {
				fmt.Fprintln(out, poll.Message)
			}
			fmt.Fprint(out, "Verification code: ")
			line, readErr, waitErr := readLoginLine(ctx, reader, deadline)
			if waitErr != nil {
				fmt.Fprintln(out)
				return waitErr
			}
			if code = strings.TrimSpace(line); code == "" {
				fmt.Fprintln(out)
				if readErr != nil {
					return &exitError{code: 1, msg: "the sign-in needs a verification code, and none was given on standard input"}
				}
				return &exitError{code: 1, msg: "the sign-in needs a verification code, and none was typed"}
			}
			// The code goes with the next poll at once.
			lastSaid = ""
			continue
		case plugins.LoginStatusScanned:
			if said != lastSaid {
				fmt.Fprintln(out, loginEnd("Scanned. Confirm the sign-in on your phone", poll.Message))
			}
		default:
			if said != lastSaid && poll.Message != "" {
				fmt.Fprintln(out, poll.Message)
			}
		}
		lastSaid = said
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(loginPollEvery):
		}
	}
}

// readLoginLine waits for one line of standard input, for no longer than the sign-in lasts: a code
// typed after deadline is not sent, since the service's side of the sign-in is over and what a late
// poll returned would be saved past it. The wait ends with ctx as well.
//
// The read runs on a goroutine of its own, because a read of a terminal cannot be called off. When
// the wait ends first, that goroutine stays in its read until a line or the end of the input comes;
// the command is ending with an error by then, and the process with it. The line it may still read
// is left in its channel and used by no one.
func readLoginLine(ctx context.Context, reader *bufio.Reader, deadline time.Time) (line string, readErr, waitErr error) {
	expired := &exitError{code: 1, msg: "the sign-in expired before a verification code was typed: start again"}
	left := time.Until(deadline)
	if left <= 0 {
		return "", nil, expired
	}
	type read struct {
		line string
		err  error
	}
	got := make(chan read, 1)
	go func() {
		line, err := reader.ReadString('\n')
		got <- read{line, err}
	}()
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-timer.C:
		return "", nil, expired
	case r := <-got:
		// The line and the deadline may come together: the deadline wins.
		if !time.Now().Before(deadline) {
			return "", nil, expired
		}
		return r.line, r.err, nil
	}
}

// loginEnd is what is said of a status, with the plugin's own words when it gave some.
func loginEnd(what, message string) string {
	if message = strings.TrimSpace(message); message != "" {
		return what + ": " + message
	}
	return what + "."
}

// loadBuiltinLoginTarget is the built-in channel plugin name with its sign-in: the one this
// program carries, whatever plugin is installed under its name.
func loadBuiltinLoginTarget(store *plugins.Store, name string) (*plugins.Plugin, error) {
	plugin, err := store.LoadBuiltin(name)
	if err != nil {
		return nil, err
	}
	switch {
	case plugin.ChannelProblem != "":
		return nil, fmt.Errorf("plugin %q has an invalid channel specification: %s", plugin.Name, plugin.ChannelProblem)
	case plugin.Channel == nil:
		return nil, fmt.Errorf("plugin %q does not define a channel", plugin.Name)
	case plugin.Channel.Login == nil:
		return nil, fmt.Errorf("plugin %q declares no channel login (channel.login in its manifest)", plugin.Name)
	}
	return plugin, nil
}

// LoginBuiltin runs the interactive sign-in of the built-in channel plugin name, as
// `morph plugins login <name>` does. It is what a channel's own command (`morph wechat login`)
// runs.
func LoginBuiltin(ctx context.Context, name string, in io.Reader, out io.Writer) error {
	store := newLoginStore()
	plugin, err := loadBuiltinLoginTarget(store, name)
	if err != nil {
		return err
	}
	if pluginsSwitchedOff() {
		return errors.New("plugins are switched off (plugins.enabled is false): switch them on to sign a channel plugin in")
	}
	return runLogin(ctx, store, plugin, in, out)
}

// LogoutBuiltin signs the built-in channel plugin name out, as `morph plugins login <name>
// --logout` does: the plugin's loginLogout runs and the saved credentials are cleared, and with
// them what else would sign the channel in again (WeChat's bot of an older version in the config
// file configPath names). It returns what is still to be said to the person: "" or one line.
func LogoutBuiltin(ctx context.Context, name string, configPath func() (string, error)) (string, error) {
	store := newLoginStore()
	plugin, err := loadBuiltinLoginTarget(store, name)
	if err != nil {
		return "", err
	}
	return signOut(ctx, store, plugin, configPath)
}
