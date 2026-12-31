// Package configcmd is `morph config`: reading and changing the config where it is kept, in
// agent.db or in the file --config names.
package configcmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/configbootstrap"
	"github.com/quailyquaily/mistermorph/internal/configstore"
	"github.com/quailyquaily/mistermorph/internal/consoleuser"
	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

// New returns the `config` command.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read and change the config (in agent.db, or the file --config names)",
		Long: "Read and change the config. Without --config it is in agent.db in the state folder; with " +
			"--config it is that file. Values are kept as written: ${VAR} and secret references are " +
			"expanded when the config is read.",
	}
	cmd.AddCommand(newGetCmd(), newSetCmd(), newExportCmd(), newImportCmd(), newEditCmd(), newWhereCmd())
	return cmd
}

// ConfigPath is the config the command works on: the --config file, or agent.db's config.
func ConfigPath() string {
	path := strings.TrimSpace(viper.GetString("config"))
	if path == "" {
		return configstore.DBConfigPath(pathutil.ResolveStateDir(viper.GetString("file_state_dir")))
	}
	return pathutil.ExpandHomePath(path)
}

func readDocument(path string) (*yaml.Node, error) {
	raw, err := configstore.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return configbootstrap.NewEmptyDocument(), nil
		}
		return nil, err
	}
	return configbootstrap.LoadDocumentBytes(raw)
}

func splitPath(path string) ([]string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("a config path is required, such as llm.model")
	}
	parts := strings.Split(path, ".")
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("invalid config path %q", path)
		}
	}
	return parts, nil
}

// lookup finds the node at parts: mapping keys, or a sequence's index.
func lookup(node *yaml.Node, parts []string) *yaml.Node {
	for _, part := range parts {
		switch node.Kind {
		case yaml.MappingNode:
			node = configbootstrap.FindMappingValue(node, part)
		case yaml.SequenceNode:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(node.Content) {
				return nil
			}
			node = node.Content[i]
		default:
			return nil
		}
		if node == nil {
			return nil
		}
	}
	return node
}

// child is the node under parent at part, for a path that is being set: a mapping's value (nil
// when it has no such key) or the entry of a list at that index. An index the list does not have
// is an error: a list is not made longer by a path.
func child(parent *yaml.Node, part string) (*yaml.Node, error) {
	if parent.Kind != yaml.SequenceNode {
		return configbootstrap.FindMappingValue(parent, part), nil
	}
	i, err := strconv.Atoi(part)
	if err != nil || i < 0 || i >= len(parent.Content) {
		return nil, fmt.Errorf("%q is not the index of an entry (the list has %d)", part, len(parent.Content))
	}
	return parent.Content[i], nil
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <path>",
		Short: "Print one config value, as written (for example llm.model or llm.routes)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			parts, err := splitPath(args[0])
			if err != nil {
				return err
			}
			doc, err := readDocument(ConfigPath())
			if err != nil {
				return err
			}
			root, err := configbootstrap.DocumentMapping(doc)
			if err != nil {
				return err
			}
			node := lookup(root, parts)
			if node == nil {
				return fmt.Errorf("%s is not set", args[0])
			}
			if node.Kind == yaml.ScalarNode {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), node.Value)
				return err
			}
			out, err := yaml.Marshal(node)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(out)
			return err
		},
	}
}

func newSetCmd() *cobra.Command {
	var unset bool
	cmd := &cobra.Command{
		Use:   "set <path> [value]",
		Short: "Set one config value; the value is read as YAML (90s, true, 8, [a, b], \"text\")",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			parts, err := splitPath(args[0])
			if err != nil {
				return err
			}
			if !unset && len(args) != 2 {
				return fmt.Errorf("a value is required (or --unset)")
			}
			path := ConfigPath()
			doc, err := readDocument(path)
			if err != nil {
				return err
			}
			root, err := configbootstrap.DocumentMapping(doc)
			if err != nil {
				return err
			}
			// The way to the value goes through mappings and lists, as get reads them. A section
			// that is not set is made; a value on the way is never replaced.
			parent := root
			for i, part := range parts[:len(parts)-1] {
				at := strings.Join(parts[:i+1], ".")
				next, err := child(parent, part)
				if err != nil {
					if unset {
						return nil
					}
					return fmt.Errorf("%s: %w", at, err)
				}
				switch {
				case next == nil:
					if unset {
						return nil
					}
					next = configbootstrap.EnsureMappingValue(parent, part)
				case next.Kind == yaml.ScalarNode && next.ShortTag() == "!!null":
					if unset {
						return nil
					}
					*next = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				case next.Kind != yaml.MappingNode && next.Kind != yaml.SequenceNode:
					if unset {
						return nil
					}
					return fmt.Errorf("%s is a value, not a section: no key can be set under it", at)
				}
				parent = next
			}
			key := parts[len(parts)-1]
			index := -1
			if parent.Kind == yaml.SequenceNode {
				// In a list the last part is the index of an entry it has.
				if _, err := child(parent, key); err != nil {
					if unset {
						return nil
					}
					return fmt.Errorf("%s: %w", args[0], err)
				}
				index, _ = strconv.Atoi(key)
			}
			if unset {
				if index >= 0 {
					parent.Content = append(parent.Content[:index], parent.Content[index+1:]...)
				} else {
					configbootstrap.DeleteMappingKey(parent, key)
				}
				pruneEmpty(root, parts[:len(parts)-1])
			} else {
				var value yaml.Node
				if err := yaml.Unmarshal([]byte(args[1]), &value); err != nil {
					return fmt.Errorf("read %q as YAML: %w", args[1], err)
				}
				node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: ""}
				if len(value.Content) > 0 {
					node = value.Content[0]
				}
				if isConsoleUserNamePath(parts) {
					// The name is saved here by the rule the Console saves it by.
					if node, err = consoleUserNameNode(node, false); err != nil {
						return err
					}
				}
				if index >= 0 {
					parent.Content[index] = node
				} else {
					configbootstrap.DeleteMappingKey(parent, key)
					parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, node)
				}
			}
			// Also when the name came inside a larger value (config set console '{...}').
			if _, err := checkConsoleUserName(doc, nil); err != nil {
				return err
			}
			out, err := configbootstrap.MarshalDocument(doc)
			if err != nil {
				return err
			}
			// The config in agent.db cannot move the state folder it is in: say so, not drop it.
			if err := configstore.CheckBootstrapKeys(path, out); err != nil {
				return err
			}
			return configstore.WriteFileBy(path, out, configstore.ByCLI)
		},
	}
	cmd.Flags().BoolVar(&unset, "unset", false, "Remove the value instead of setting it.")
	return cmd
}

func newExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export <file>",
		Short: "Write the whole config as YAML, in the order of config.example.yaml (- for stdout)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := configstore.ReadFile(ConfigPath())
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			return writeOut(cmd.OutOrStdout(), args[0], raw)
		},
	}
}

func writeOut(stdout io.Writer, target string, data []byte) error {
	if target == "-" {
		_, err := stdout.Write(data)
		return err
	}
	return fsstore.WriteTextAtomic(pathutil.ExpandHomePath(target), string(data), fsstore.FileOptions{DirPerm: 0o700, FilePerm: 0o600})
}

// ImportDocument replaces the config at path with data, in one transaction for agent.db. data
// must be a YAML mapping (or empty).
func ImportDocument(path string, data []byte) error {
	if len(bytes.TrimSpace(data)) > 0 {
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("parse config: %w", err)
		}
		if len(doc.Content) > 0 && doc.Content[0].Kind != yaml.MappingNode && doc.Content[0].ShortTag() != "!!null" {
			return fmt.Errorf("config must be a mapping")
		}
		checked, err := checkConsoleUserName(&doc, data)
		if err != nil {
			return err
		}
		data = checked
	}
	return configstore.WriteFileBy(path, data, configstore.ByImport)
}

func isConsoleUserNamePath(parts []string) bool {
	return strings.EqualFold(strings.Join(parts, "."), consoleuser.ConfigKey)
}

// consoleUserNameNode is node as console.user_name is saved: a string, by the rule every save of
// the name goes by (consoleuser.NormalizeName). An empty value, which means no name, passes only
// with allowEmpty: a whole config may carry the key empty, as the template does.
func consoleUserNameNode(node *yaml.Node, allowEmpty bool) (*yaml.Node, error) {
	if node == nil || node.Kind != yaml.ScalarNode {
		return nil, fmt.Errorf("%s: must be text", consoleuser.ConfigKey)
	}
	if allowEmpty && (node.Value == "" || node.ShortTag() == "!!null") {
		return node, nil
	}
	name, err := consoleuser.NormalizeName(node.Value)
	if err != nil {
		if node.Value == "" {
			return nil, fmt.Errorf("%s: %w (use --unset to remove the name)", consoleuser.ConfigKey, err)
		}
		return nil, fmt.Errorf("%s: %w", consoleuser.ConfigKey, err)
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, nil
}

// checkConsoleUserName refuses a config whose console.user_name is not a name, and gives the
// config with the name as it is saved (the white space around it dropped). A config without the
// key, or with a name already in that form, comes back as it was given.
func checkConsoleUserName(doc *yaml.Node, data []byte) ([]byte, error) {
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return data, nil
	}
	parts := strings.Split(consoleuser.ConfigKey, ".")
	parent := doc.Content[0]
	for _, part := range parts[:len(parts)-1] {
		parent = configbootstrap.FindMappingValue(parent, part)
		if parent == nil || parent.Kind != yaml.MappingNode {
			return data, nil
		}
	}
	current := configbootstrap.FindMappingValue(parent, parts[len(parts)-1])
	if current == nil {
		return data, nil
	}
	checked, err := consoleUserNameNode(current, true)
	if err != nil {
		return nil, err
	}
	if checked == current || checked.Value == current.Value {
		return data, nil
	}
	current.Tag, current.Style, current.Value = checked.Tag, 0, checked.Value
	return configbootstrap.MarshalDocument(doc)
}

func newImportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "import <file>",
		Short: "Replace the config with a YAML file (comments are not kept)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var data []byte
			var err error
			if args[0] == "-" {
				data, err = io.ReadAll(cmd.InOrStdin())
			} else {
				data, err = os.ReadFile(pathutil.ExpandHomePath(args[0]))
			}
			if err != nil {
				return err
			}
			return ImportDocument(ConfigPath(), data)
		},
	}
}

// editorCommand runs the editor on a file; tests replace it.
var editorCommand = func(path string) error {
	editor := strings.TrimSpace(os.Getenv("VISUAL"))
	if editor == "" {
		editor = strings.TrimSpace(os.Getenv("EDITOR"))
	}
	if editor == "" {
		editor = "vi"
	}
	fields := strings.Fields(editor)
	run := exec.Command(fields[0], append(fields[1:], path)...)
	run.Stdin, run.Stdout, run.Stderr = os.Stdin, os.Stdout, os.Stderr
	return run.Run()
}

func newEditCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "edit",
		Short: "Open the config in $EDITOR: export, edit, then import",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ConfigPath()
			raw, err := configstore.ReadFile(path)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			dir, err := os.MkdirTemp("", "morph-config-")
			if err != nil {
				return err
			}
			defer func() { _ = os.RemoveAll(dir) }()
			file := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(file, raw, 0o600); err != nil {
				return err
			}
			if err := editorCommand(file); err != nil {
				return fmt.Errorf("editor: %w", err)
			}
			edited, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			if bytes.Equal(edited, raw) {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "config unchanged")
				return nil
			}
			if err := configstore.CheckBootstrapKeys(path, edited); err != nil {
				return fmt.Errorf("the edited config was not saved: %w", err)
			}
			if err := ImportDocument(path, edited); err != nil {
				return fmt.Errorf("the edited config was not saved: %w", err)
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "config saved")
			return nil
		},
	}
}

func newWhereCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "where",
		Short: "Print where the config is kept",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ConfigPath()
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s (%s)\n", path, configstore.Source(path))
			return err
		},
	}
}

// pruneEmpty removes the mappings along parts that an unset left empty, deepest first.
func pruneEmpty(root *yaml.Node, parts []string) {
	for depth := len(parts); depth > 0; depth-- {
		parent := lookup(root, parts[:depth-1])
		node := lookup(root, parts[:depth])
		if parent == nil || node == nil || node.Kind != yaml.MappingNode || len(node.Content) > 0 {
			return
		}
		configbootstrap.DeleteMappingKey(parent, parts[depth-1])
	}
}
