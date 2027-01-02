// Package pluginscmd is `mistermorph plugins`: installing and managing plugins, and sending a
// message from a plugin's program into a conversation.
package pluginscmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/clifmt"
	"github.com/quailyquaily/mistermorph/internal/localconsole"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

func New() *cobra.Command {
	return NewWithChannel(ChannelDependencies{})
}

func NewWithChannel(channelDeps ChannelDependencies) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugins",
		Short: "Install and manage plugins (Claude Code plugin format)",
	}
	cmd.AddCommand(newListCmd(), newInstallCmd(), newUpdateCmd(), newRemoveCmd(),
		newEnableCmd(true), newEnableCmd(false), newConfigCmd(), newNotifyCmd(), newTopicCmd(), newFieldCmd(),
		newValidateCmd(), newJobsCmd(), newChannelCmd(channelDeps), newLoginCmd(channelDeps.ConfigPath))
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
		plugins.EventPostToolUse, plugins.EventPostToolUseFailure, plugins.EventSubagentStart, plugins.EventSubagentEnd,
		plugins.EventStop, plugins.EventTurnEnd} {
		if len(plugin.Hooks[event]) > 0 {
			events = append(events, event)
		}
	}
	source := record.Source
	if record.Builtin {
		source = "built in"
	}
	detail := fmt.Sprintf("%s  version=%s  skills=%d  hooks=%s  source=%s", state, orDash(plugin.Version), len(plugin.Skills), orDash(strings.Join(events, ",")), source)
	if len(plugin.Config) > 0 {
		snap := store.ConfigSnapshotOf(plugin)
		if len(snap.Missing) > 0 {
			detail += "  needs-setup=" + strings.Join(snap.Missing, ",")
		}
	}
	if len(plugin.Agents) > 0 {
		detail += fmt.Sprintf("  roles=%d", len(plugin.Agents))
	}
	if len(plugin.Jobs) > 0 {
		detail += fmt.Sprintf("  jobs-offered=%d", len(plugin.Jobs))
	}
	if plugin.Channel != nil {
		detail += "  channel=" + plugin.Channel.ID
	}
	if plugin.Memory != nil {
		detail += "  memory=" + plugin.Memory.Entry
	}
	if plugin.Tools != nil {
		detail += "  tools=" + plugin.Tools.Entry
	}
	if plugin.Service != nil {
		detail += "  service=" + plugin.Service.Entry
	}
	if plugin.Reader != nil {
		detail += "  reader=" + plugin.Reader.Entry
	}
	if len(plugin.MCPServers) > 0 {
		names := make([]string, 0, len(plugin.MCPServers))
		for _, server := range plugin.MCPServers {
			names = append(names, server.Name)
		}
		detail += "  mcp=" + strings.Join(names, ",")
	}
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
		Use:   "install <folder | .zip | URL>",
		Short: "Install a plugin",
		Long: "Install a plugin from a local folder (linked: read in place), a local or remote .zip archive,\n" +
			"an HTTP(S) plugin manifest/directory URL, or a git URL. For a plugin kept in a folder of a\n" +
			"GitHub repository, give the link to that folder (.../tree/<branch>/<folder>).\n\n" +
			"The plugin is fetched and read first, and shown: its skills and every shell command its hooks\n" +
			"run. It is installed only when you say yes (--yes says it beforehand).\n\n" +
			"A plugin's hooks are shell commands that run with your user's rights whenever the agent\n" +
			"starts a conversation, gets a message, calls a tool or finishes a reply, and PreToolUse\n" +
			"hooks can modify tool inputs before execution. Install only plugins you trust.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			yes, _ := cmd.Flags().GetBool("yes")
			replaceFlag, _ := cmd.Flags().GetBool("replace")
			store := plugins.NewStore(stateDir())
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			preview, err := store.Preview(ctx, plugins.InstallOptions{Source: args[0], FromPerson: true})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			printPreview(out, preview)
			if preview.Builtin {
				return fmt.Errorf("plugin %q comes with the program and cannot be replaced", preview.Name)
			}
			if !yes {
				prompt := "Install this plugin? [y/N] "
				if preview.Installed {
					prompt = fmt.Sprintf("Replace installed plugin %q (keeping its data)? [y/N] ", preview.Name)
				}
				ok, err := confirmInstallPrompt(cmd.InOrStdin(), out, prompt)
				if err != nil {
					return err
				}
				if !ok {
					fmt.Fprintln(out, "Not installed.")
					return nil
				}
			} else if preview.Installed && !replaceFlag {
				// --yes upgrades an installed plugin when --replace is given, or directly at the CLI.
				replaceFlag = true
			}
			record, err := store.InstallPreviewed(plugins.PreviewedInstall{
				PreviewID: preview.ID,
				Name:      preview.Name,
				Source:    preview.Source.URL,
				Commit:    preview.Source.Commit,
				Replace:   preview.Installed || replaceFlag,
			})
			if err != nil {
				return err
			}
			verb := "Installed"
			if preview.Installed {
				verb = "Updated"
			}
			fmt.Fprintf(out, "%s %s: %s\nConversations use it from their next message.\n", verb, record.Name, describe(store, record))
			return nil
		},
	}
	cmd.Flags().BoolP("yes", "y", false, "Install (or replace an installed plugin) without asking, after showing the plugin.")
	cmd.Flags().Bool("replace", false, "Replace an already installed plugin of the same name, keeping its data.")
	return cmd
}

// printPreview shows a fetched plugin as the person is asked about it: what it is, where it came
// from, its skills, and every command its hooks run.
func printPreview(out io.Writer, p plugins.Preview) {
	title := p.Name
	if p.Title != "" && p.Title != p.Name {
		title = p.Title + " (" + p.Name + ")"
	}
	if p.Version != "" {
		title += " " + p.Version
	}
	fmt.Fprintln(out, title)
	if p.PluginID != "" {
		fmt.Fprintf(out, "  ID: %s\n", p.PluginID)
	}
	if p.Description != "" {
		fmt.Fprintf(out, "  %s\n", p.Description)
	}
	switch {
	case p.Source.URL == "":
		// A folder read where it is (plugins validate): nothing was fetched.
	case p.Source.Linked:
		fmt.Fprintf(out, "  From: %s (linked: read in place, so later changes to the folder apply)\n", p.Source.URL)
	case p.Source.Subdir != "":
		fmt.Fprintf(out, "  From: %s, folder %s, commit %s\n", p.Source.URL, p.Source.Subdir, shortCommit(p.Source.Commit))
	default:
		fmt.Fprintf(out, "  From: %s, commit %s\n", p.Source.URL, shortCommit(p.Source.Commit))
	}
	if p.Installed && !p.Builtin {
		prev := p.Name
		if p.InstalledVersion != "" {
			prev += " " + p.InstalledVersion
		}
		if p.InstalledSource != "" {
			prev += " (" + p.InstalledSource + ")"
		}
		fmt.Fprintf(out, "  Replaces: %s — its data is kept\n", prev)
	}
	if len(p.Skills) > 0 {
		fmt.Fprintf(out, "\n  Skills (%d):\n", len(p.Skills))
		for _, skill := range p.Skills {
			fmt.Fprintf(out, "    %s", skill.Name)
			if skill.Description != "" {
				fmt.Fprintf(out, "  %s", clip(skill.Description, 100))
			}
			fmt.Fprintln(out)
		}
	}
	if len(p.Hooks) > 0 {
		fmt.Fprintf(out, "\n  Hooks (%d): shell commands it runs by itself, with your user's rights (PreToolUse hooks can modify tool inputs)\n", len(p.Hooks))
		for _, hook := range p.Hooks {
			when := hook.Event
			if hook.Matcher != "" {
				when += " [" + hook.Matcher + "]"
			}
			if hook.Async {
				when += " (in the background)"
			}
			fmt.Fprintf(out, "    %s\n      %s\n", when, hook.Command)
		}
	}
	if len(p.MCPServers) > 0 {
		fmt.Fprintf(out, "\n  MCP servers (%d): started or called while the plugin is on; their tools reach the model as mcp_<name>__<tool>\n", len(p.MCPServers))
		for _, server := range p.MCPServers {
			what := server.URL
			if server.Type == "stdio" {
				what = strings.Join(append([]string{server.Command}, server.Args...), " ") + "  (a program, run with your user's rights)"
			}
			if server.OnDemand {
				what += "  (on demand)"
			}
			fmt.Fprintf(out, "    %s\n      %s\n", server.Name, what)
			for _, name := range sortedKeys(server.Env) {
				fmt.Fprintf(out, "      env %s=%s\n", name, server.Env[name])
			}
			for _, name := range sortedKeys(server.Headers) {
				fmt.Fprintf(out, "      header %s: %s\n", name, server.Headers[name])
			}
		}
	}
	for _, problem := range p.MCPProblems {
		fmt.Fprintf(out, "  %s\n", clifmt.Warn("Not used: "+problem))
	}
	if len(p.Env) > 0 {
		names := make([]string, 0, len(p.Env))
		for name := range p.Env {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintln(out, "\n  Sets in the environment of its hooks and of the shell tools:")
		for _, name := range names {
			fmt.Fprintf(out, "    %s=%s\n", name, p.Env[name])
		}
	}
	if len(p.Capabilities) > 0 {
		fmt.Fprintf(out, "\n  Capabilities: %s\n", strings.Join(plugins.FormatPreviewCapabilities(p.Capabilities), ", "))
	}
	if p.Canvas != nil {
		fmt.Fprintf(out, "\n  Adds a page to the Console: %s\n", p.Canvas.Title)
		if len(p.Canvas.Media) > 0 {
			fmt.Fprintln(out, "  The page may play audio and video from:")
			for _, media := range p.Canvas.Media {
				if media.Config != "" {
					fmt.Fprintf(out, "    the address in its setting %q\n", media.Config)
				} else {
					fmt.Fprintf(out, "    %s\n", media.Origin)
				}
			}
		}
	}
	if len(p.Config) > 0 {
		fmt.Fprintf(out, "\n  Configuration (%d):\n", len(p.Config))
		for _, field := range p.Config {
			meta := field.Type
			if field.Required {
				meta += ", required"
			}
			if field.Env != "" {
				meta += ", env=" + field.Env
			}
			fmt.Fprintf(out, "    %s (%s)\n", field.Key, meta)
		}
	}
	if len(p.Agents) > 0 {
		fmt.Fprintf(out, "\n  Roles (%d): the role set %q, which you can put your helpers on\n", len(p.Agents), p.RoleSet)
		for _, agent := range p.Agents {
			fmt.Fprintf(out, "    %s", agent.ID)
			if agent.Description != "" {
				fmt.Fprintf(out, "  %s", clip(agent.Description, 100))
			}
			if len(agent.Tools) > 0 {
				fmt.Fprintf(out, "  [only: %s]", strings.Join(agent.Tools, ", "))
			}
			fmt.Fprintln(out)
		}
	}
	for _, text := range p.AgentProblems {
		fmt.Fprintf(out, "  Agent file left out: %s\n", text)
	}
	if len(p.Jobs) > 0 {
		fmt.Fprintf(out, "\n  Offers %d scheduled job(s); none is added until you add it (plugins jobs add %s <job>):\n", len(p.Jobs), p.Name)
		for _, job := range p.Jobs {
			fmt.Fprintf(out, "    %s  cron %q  %s\n", job.Name, job.Cron, clip(job.Title, 80))
		}
	}
	if p.JobsProblem != "" {
		fmt.Fprintf(out, "\n  Its jobs do not read: %s\n", p.JobsProblem)
	}
	if p.Channel != nil {
		caps := "-"
		if len(p.Channel.Capabilities) > 0 {
			caps = strings.Join(p.Channel.Capabilities, ", ")
		}
		fmt.Fprintf(out, "\n  Adds a JS channel: %s (id=%s, entry=%s, capabilities: %s)\n",
			p.Channel.Title, p.Channel.ID, p.Channel.Entry, caps)
	}
	if p.ChannelProblem != "" {
		fmt.Fprintf(out, "\n  Its channel does not read: %s\n", p.ChannelProblem)
	}
	if p.Memory != nil {
		whom := "everyone the agent answers"
		if len(p.Memory.Audiences) > 0 {
			whom = strings.Join(p.Memory.Audiences, ", ")
		}
		fmt.Fprintf(out, "\n  Keeps the agent's memories (entry=%s, for: %s): its script is told what is said in those conversations\n", p.Memory.Entry, whom)
	}
	if p.MemoryProblem != "" {
		fmt.Fprintf(out, "\n  Its memory does not read: %s\n", p.MemoryProblem)
	}
	if p.Tools != nil {
		mode := ""
		if p.Tools.Deferred() {
			mode = ", on demand"
		}
		fmt.Fprintf(out, "\n  Adds JS tools (entry=%s%s): registered as plugin_%s__<tool>\n", p.Tools.Entry, mode, p.Name)
	}
	if p.ToolsProblem != "" {
		fmt.Fprintf(out, "\n  Its tools do not read: %s\n", p.ToolsProblem)
	}
	if p.Service != nil {
		fmt.Fprintf(out, "\n  Runs a background JS service (entry=%s) while enabled\n", p.Service.Entry)
	}
	if p.ServiceProblem != "" {
		fmt.Fprintf(out, "\n  Its service does not read: %s\n", p.ServiceProblem)
	}
	if p.Reader != nil {
		fmt.Fprintf(out, "\n  Adds a URL reader (entry=%s) for url_fetch\n", p.Reader.Entry)
	}
	if p.ReaderProblem != "" {
		fmt.Fprintf(out, "\n  Its reader does not read: %s\n", p.ReaderProblem)
	}
	for _, problem := range p.HookProblems {
		fmt.Fprintf(out, "  %s\n", clifmt.Warn("Not used: "+problem))
	}
	if len(p.Skills) == 0 && len(p.Hooks) == 0 && len(p.Agents) == 0 && len(p.MCPServers) == 0 && p.Channel == nil && p.Memory == nil && p.Tools == nil && p.Service == nil && p.Reader == nil && p.Canvas == nil && len(p.Capabilities) == 0 {
		fmt.Fprintln(out, "\n  It has no skills, no hooks and no roles.")
	}
	if len(p.Skipped) > 0 {
		fmt.Fprintf(out, "\n  Not used here: %s\n", strings.Join(p.Skipped, ", "))
	}
	fmt.Fprintln(out)
}

func shortCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func clip(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > max {
		return string(runes[:max]) + "…"
	}
	return text
}

// confirmInstallPrompt asks whether to install or replace the plugin just shown. Anything but y or
// yes is no. Without a terminal to ask on there is no one to say yes: the command is refused, and
// --yes is how a script says it.
func confirmInstallPrompt(in io.Reader, out io.Writer, prompt string) (bool, error) {
	if file, ok := in.(*os.File); ok && !term.IsTerminal(int(file.Fd())) {
		return false, errors.New("not installed: there is no terminal to confirm on; pass --yes to install without the question")
	}
	fmt.Fprint(out, prompt)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(out)
		return false, nil
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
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

func newConfigCmd() *cobra.Command {
	var unsetKeys []string
	cmd := &cobra.Command{
		Use:   "config <name> [set <key>=<value>...]",
		Short: "Inspect or update an installed plugin's configuration",
		Long: "Inspect or update the configuration fields declared by an installed plugin.\n\n" +
			"  mistermorph plugins config lingo-call\n" +
			"  mistermorph plugins config lingo-call set target_language=ja max_duration_sec=180\n" +
			"  mistermorph plugins config lingo-call --unset dict_api_key",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store := plugins.NewStore(stateDir())
			name := args[0]
			records, err := store.List()
			if err != nil {
				return err
			}
			var found *plugins.Record
			for i := range records {
				if strings.EqualFold(records[i].Name, name) {
					found = &records[i]
					break
				}
			}
			if found == nil {
				return fmt.Errorf("plugin %q is not installed", name)
			}
			plugin, err := store.Load(*found)
			if err != nil {
				return err
			}
			if len(args) == 1 && len(unsetKeys) == 0 {
				if plugin.ConfigProblem != "" {
					return fmt.Errorf("plugin %q has an invalid config manifest: %s", found.Name, plugin.ConfigProblem)
				}
				if len(plugin.Config) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "Plugin %s declares no configuration fields.\n", found.Name)
					return nil
				}
				snap := store.ConfigSnapshotOf(plugin)
				rows := make([]clifmt.NameDetailRow, 0, len(plugin.Config))
				for _, field := range plugin.Config {
					valText := "(unset)"
					if field.Type == plugins.ConfigTypeSecret {
						st := snap.Secrets[field.Key]
						if st.Configured {
							valText = "(set: " + st.Source + ")"
						}
					} else if v, ok := snap.Values[field.Key]; ok && v != nil {
						valText = fmt.Sprint(v)
					}
					meta := field.Type
					if field.Required {
						meta += ", required"
					}
					if field.Env != "" {
						meta += ", env=" + field.Env
					}
					detail := fmt.Sprintf("value=%s  (%s)", valText, meta)
					if field.Description != "" {
						detail += "  " + field.Description
					}
					rows = append(rows, clifmt.NameDetailRow{Name: field.Key, Detail: detail})
				}
				clifmt.PrintNameDetailTable(cmd.OutOrStdout(), clifmt.NameDetailTableOptions{
					Title:          fmt.Sprintf("Configuration for %s", found.Name),
					Rows:           rows,
					NameHeader:     "KEY",
					DetailHeader:   "VALUE",
					MinDetailWidth: 48,
				})
				return nil
			}

			pairs := args[1:]
			if len(pairs) > 0 && pairs[0] == "set" {
				pairs = pairs[1:]
			}
			if len(pairs) == 0 && len(unsetKeys) == 0 {
				return errors.New("pass key=value after 'set', or --unset <key>")
			}
			fieldsByKey := make(map[string]plugins.ConfigField, len(plugin.Config))
			for _, f := range plugin.Config {
				fieldsByKey[f.Key] = f
			}
			upd := plugins.ConfigUpdate{
				Values:  map[string]any{},
				Secrets: map[string]string{},
				Unset:   unsetKeys,
			}
			for _, pair := range pairs {
				k, rawVal, ok := strings.Cut(pair, "=")
				if !ok || strings.TrimSpace(k) == "" {
					return fmt.Errorf("expected key=value, got %q", pair)
				}
				k = strings.TrimSpace(k)
				field, exists := fieldsByKey[k]
				if !exists {
					return fmt.Errorf("unknown config field %q", k)
				}
				if field.Type == plugins.ConfigTypeSecret {
					upd.Secrets[k] = rawVal
				} else if field.Type == plugins.ConfigTypeBoolean {
					switch strings.ToLower(strings.TrimSpace(rawVal)) {
					case "true", "1", "yes", "on":
						upd.Values[k] = true
					case "false", "0", "no", "off":
						upd.Values[k] = false
					default:
						return fmt.Errorf("%s: invalid boolean %q", k, rawVal)
					}
				} else {
					upd.Values[k] = rawVal
				}
			}
			if err := store.SetConfig(cmd.Context(), found.Name, upd); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated configuration for %s.\n", found.Name)
			return nil
		},
	}
	cmd.Flags().StringSliceVar(&unsetKeys, "unset", nil, "Reset config field(s) to default / clear secret.")
	return cmd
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

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
