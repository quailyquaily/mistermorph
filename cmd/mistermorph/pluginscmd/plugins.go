// Package pluginscmd is `mistermorph plugins`: installing and managing plugins, and sending a
// message from a plugin's program into a conversation.
package pluginscmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/clifmt"
	"github.com/quailyquaily/mistermorph/internal/localconsole"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugins",
		Short: "Install and manage plugins (Claude Code plugin format)",
	}
	cmd.AddCommand(newListCmd(), newInstallCmd(), newUpdateCmd(), newRemoveCmd(),
		newEnableCmd(true), newEnableCmd(false), newNotifyCmd(), newFieldCmd())
	// A failed command says why; the usage text would bury that for the programs that call notify.
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
	}
	return cmd
}

// stateDir is the state folder: the one a running agent passed to its commands, else the
// configured one.
func stateDir() string {
	if dir := strings.TrimSpace(os.Getenv(plugins.EnvStateDir)); dir != "" {
		return dir
	}
	return pathutil.ResolveStateDir(viper.GetString("file_state_dir"))
}

func describe(store *plugins.Store, record plugins.Record) string {
	state := "enabled"
	if !record.Enabled {
		state = "disabled"
	}
	plugin, err := store.Load(record)
	if err != nil {
		return fmt.Sprintf("%s  unreadable: %v", state, err)
	}
	var events []string
	for _, event := range []string{plugins.EventSessionStart, plugins.EventUserPromptSubmit, plugins.EventPreToolUse,
		plugins.EventPostToolUse, plugins.EventPostToolUseFailure, plugins.EventStop} {
		if len(plugin.Hooks[event]) > 0 {
			events = append(events, event)
		}
	}
	source := record.Source
	if record.Builtin {
		source = "built in"
	}
	detail := fmt.Sprintf("%s  version=%s  skills=%d  hooks=%s  source=%s", state, orDash(plugin.Version), len(plugin.Skills), orDash(strings.Join(events, ",")), source)
	if len(plugin.Skipped) > 0 {
		detail += "  not used: " + strings.Join(plugin.Skipped, ", ")
	}
	return detail
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List installed plugins",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store := plugins.NewStore(stateDir())
			records, err := store.List()
			if err != nil {
				return err
			}
			rows := make([]clifmt.NameDetailRow, 0, len(records))
			for _, record := range records {
				rows = append(rows, clifmt.NameDetailRow{Name: record.Name, Detail: describe(store, record)})
			}
			clifmt.PrintNameDetailTable(cmd.OutOrStdout(), clifmt.NameDetailTableOptions{
				Title:          "Installed plugins",
				Rows:           rows,
				EmptyText:      "No plugins are installed.",
				NameHeader:     "NAME",
				DetailHeader:   "DETAILS",
				MinDetailWidth: 48,
			})
			return nil
		},
	}
}

func newInstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install <folder | git URL | owner/repo>",
		Short: "Install a plugin",
		Long: "Install a plugin from a local folder (linked: read in place), a git URL, or a GitHub owner/repo.\n\n" +
			"A plugin's hooks are shell commands that run with your user's rights whenever the agent\n" +
			"starts a conversation, gets a message, calls a tool or finishes a reply. Install only\n" +
			"plugins you trust.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			entry, _ := cmd.Flags().GetString("plugin")
			store := plugins.NewStore(stateDir())
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			record, err := store.Install(ctx, plugins.InstallOptions{Source: args[0], Entry: entry})
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Installed %s: %s\nConversations use it from their next message.\n", record.Name, describe(store, record))
			return nil
		},
	}
	cmd.Flags().String("plugin", "", "The plugin to take from a marketplace repository that lists several.")
	return cmd
}

func newUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "update <name>",
		Short: "Update an installed plugin from its source",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			if err := plugins.NewStore(stateDir()).Update(ctx, args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated %s.\n", args[0])
			return nil
		},
	}
}

func newRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <name>",
		Aliases: []string{"uninstall"},
		Short:   "Remove an installed plugin and its data",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := plugins.NewStore(stateDir()).Remove(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed %s.\n", args[0])
			return nil
		},
	}
}

func newEnableCmd(enable bool) *cobra.Command {
	use, short, done := "enable <name>", "Turn an installed plugin on", "Enabled"
	if !enable {
		use, short, done = "disable <name>", "Turn an installed plugin off without removing it", "Disabled"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := plugins.NewStore(stateDir()).SetEnabled(args[0], enable); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s.\n", done, args[0])
			return nil
		},
	}
}

// exitError ends the command with a chosen exit code.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// ExitCode is the exit code err asks for, 0 when it asks for none.
func ExitCode(err error) int {
	var exit *exitError
	if errors.As(err, &exit) {
		return exit.code
	}
	return 0
}

// newFieldCmd is for hook scripts: a hook gets a JSON object on standard input, and a shell has
// nothing to read one with.
func newFieldCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "field <name>",
		Short: "Print one field of the JSON object on standard input, for a hook script",
		Long: "Print one field of the JSON object on standard input: a string as it is, anything else as JSON.\n" +
			"A field the object does not have prints nothing. A hook script reads its input with it:\n\n" +
			"  prompt=$(\"$MISTERMORPH_BIN\" plugins field prompt)",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			var input map[string]json.RawMessage
			if err := json.NewDecoder(io.LimitReader(cmd.InOrStdin(), 16<<20)).Decode(&input); err != nil {
				return fmt.Errorf("standard input is not a JSON object: %w", err)
			}
			raw, ok := input[args[0]]
			if !ok || string(raw) == "null" {
				return nil
			}
			var text string
			if json.Unmarshal(raw, &text) == nil {
				fmt.Fprint(cmd.OutOrStdout(), text)
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), string(raw))
			return nil
		},
	}
}

func newNotifyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "notify [text]",
		Short: "Send a message into a running conversation, as a plugin's program does",
		Long: "Send text into a conversation of the local Console as a new message, so the agent acts on it.\n" +
			"A plugin's background program (a comment watcher, a build monitor) calls this to reach the\n" +
			"conversation that started it.\n\n" +
			"The conversation is --session, else $" + plugins.EnvSession + ", which the agent's shell commands and plugin\n" +
			"hooks have. The text is the arguments, else standard input. With --text-field the input is a JSON\n" +
			"object and the text is that field; --session-field reads the conversation from it too.\n\n" +
			"On success it prints {\"status\":\"queued\",\"id\":\"<task id>\"}.",
		RunE: runNotify,
	}
	cmd.Flags().String("session", "", "Conversation to send to (default: $"+plugins.EnvSession+").")
	cmd.Flags().String("text-field", "", "Read standard input as a JSON object and send this field of it.")
	cmd.Flags().String("session-field", "", "With --text-field: the JSON field that names the conversation.")
	cmd.Flags().Int("gone-exit-code", 1, "Exit code when the conversation no longer exists.")
	return cmd
}

func runNotify(cmd *cobra.Command, args []string) error {
	session, _ := cmd.Flags().GetString("session")
	textField, _ := cmd.Flags().GetString("text-field")
	sessionField, _ := cmd.Flags().GetString("session-field")
	goneCode, _ := cmd.Flags().GetInt("gone-exit-code")

	text := strings.Join(args, " ")
	if strings.TrimSpace(text) == "" {
		data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 1<<20))
		if err != nil {
			return err
		}
		text = string(data)
		if textField != "" {
			var object map[string]any
			if err := json.Unmarshal(data, &object); err != nil {
				return fmt.Errorf("standard input is not a JSON object: %w", err)
			}
			text, _ = object[textField].(string)
			if sessionField != "" && session == "" {
				session, _ = object[sessionField].(string)
			}
		}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("nothing to send")
	}
	if session = strings.TrimSpace(session); session == "" {
		session = strings.TrimSpace(os.Getenv(plugins.EnvSession))
	}
	topicID, ok := strings.CutPrefix(session, "console:")
	if !ok || topicID == "" {
		if session == "" {
			return errors.New("no conversation given: pass --session or set $" + plugins.EnvSession)
		}
		return fmt.Errorf("conversation %q cannot take messages from outside: only Console conversations can", session)
	}

	conn, found, err := localconsole.Load(stateDir())
	if err != nil {
		return err
	}
	if !found {
		return errors.New("no local Console is running")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 12*time.Second)
	defer cancel()
	status, _, err := conn.Call(ctx, http.MethodGet, "/topics/"+url.PathEscape(topicID), nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return &exitError{code: goneCode, msg: fmt.Sprintf("conversation %s no longer exists", session)}
	}
	status, body, err := conn.Call(ctx, http.MethodPost, "/tasks", map[string]any{"task": text, "topic_id": topicID})
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return fmt.Errorf("the Console refused the message (HTTP %d): %s", status, strings.TrimSpace(string(body)))
	}
	var submitted struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(body, &submitted)
	receipt, _ := json.Marshal(map[string]string{"status": "queued", "id": submitted.ID})
	fmt.Fprintln(cmd.OutOrStdout(), string(receipt))
	return nil
}
