// Package plugins loads Claude Code-format plugins and runs their hooks.
//
// A plugin is a folder: an optional .claude-plugin/plugin.json, skills (skills/<name>/SKILL.md)
// and command hooks (hooks/hooks.json). The Store keeps installed plugins under
// <file_state_dir>/plugins; the Runtime gives a run their skills, the context their SessionStart
// and UserPromptSubmit hooks add, and their tool and stop hooks. Its agents (agents/<name>.md)
// are a role set the owner can put the helpers on, and the jobs a native manifest lists are
// offered, never added by themselves. Its MCP servers (mcp.go) give the model their tools while the
// plugin is switched on. Commands and monitors of a plugin are not read.
package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/skills"
)

// Hook events a plugin can listen to here.
const (
	EventSessionStart       = "SessionStart"
	EventUserPromptSubmit   = "UserPromptSubmit"
	EventPreToolUse         = "PreToolUse"
	EventPostToolUse        = "PostToolUse"
	EventPostToolUseFailure = "PostToolUseFailure"
	EventSubagentStart      = "SubagentStart"
	EventSubagentEnd        = "SubagentEnd"
	EventStop               = "Stop"
	// EventTurnEnd fires when a turn transitions to waiting or finishes (done, error, cancelled);
	// its hooks run in the background and their output is not read.
	EventTurnEnd = "TurnEnd"
)

var supportedEvents = map[string]bool{
	EventSessionStart:       true,
	EventUserPromptSubmit:   true,
	EventPreToolUse:         true,
	EventPostToolUse:        true,
	EventPostToolUseFailure: true,
	EventSubagentStart:      true,
	EventSubagentEnd:        true,
	EventStop:               true,
	EventTurnEnd:            true,
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidName reports whether name can name an installed plugin (and its folder). The folder is
// beside the store's own files, so their names are taken: the index (and the temporary files it is
// written through), and everything that starts with a dot (.staging, .data, .builtin).
func ValidName(name string) bool {
	if lower := strings.ToLower(name); lower == indexName || strings.HasPrefix(lower, indexName+".") {
		return false
	}
	return nameRE.MatchString(name) && !strings.Contains(name, "..")
}

// Skill is one skill of a plugin.
type Skill struct {
	// Name is "<plugin>:<skill>".
	Name        string
	Description string
	// File is the absolute path of its SKILL.md.
	File string
}

// HookTypeMCPTool is the type of a hook handler that calls an MCP tool, as Claude Code names it.
const HookTypeMCPTool = "mcp_tool"

// HookTypeJS is the type of a hook handler executed in-process by an embedded moejs module.
const HookTypeJS = "js"

// DefaultJSHookExport is the default function name called on a `js` hook handler's module.
const DefaultJSHookExport = "onHook"

// hookMCPServer is the plugin's MCP server a hook names: by its name, or as Claude Code scopes a
// plugin's server (plugin:<plugin>:<server>). "" when the plugin has no such server.
func (p *Plugin) hookMCPServer(name string) string {
	name = strings.TrimSpace(name)
	if rest, ok := strings.CutPrefix(name, "plugin:"); ok {
		if i := strings.LastIndex(rest, ":"); i >= 0 {
			name = rest[i+1:]
		}
	}
	for _, server := range p.MCPServers {
		if strings.EqualFold(server.Name, name) {
			return server.Name
		}
	}
	return ""
}

// Handler is one thing a hook does: a shell command, a call of a tool of one of the plugin's
// own MCP servers, or an in-process moejs JavaScript function call.
type Handler struct {
	// Type is "command" (or ""), HookTypeMCPTool ("mcp_tool"), or HookTypeJS ("js").
	Type string
	// Command is the shell command; "" for an MCP tool or JS handler.
	Command string
	// MCPServer and MCPTool name the tool a `mcp_tool` handler calls, and MCPInput its arguments,
	// in which ${path} is filled in from the hook's input (${tool_input.file_path}).
	MCPServer string
	MCPTool   string
	MCPInput  map[string]any
	// Entry and Export name the relative ES module and exported function of a `js` handler.
	Entry  string
	Export string
	// TimeoutSeconds is 0 for the default.
	TimeoutSeconds float64
	// Async commands are started and not waited for; their output is not read.
	Async bool
}

// HookGroup is a matcher and the commands it starts.
type HookGroup struct {
	Matcher  string
	Handlers []Handler
}

// Plugin is a plugin as loaded from its folder.
type Plugin struct {
	Name string
	// ID is the identifier the developer gave the plugin in a native manifest, in the form of a
	// reversed domain name (com.example.notes); "" without one. Two installed plugins cannot
	// share one.
	ID string
	// Title is the name people are shown for the plugin, its page and its channel; "" without
	// one, when Name is shown (DisplayTitle).
	Title       string
	Version     string
	Description string
	// Logo is the plugin's validated square logo path (relative POSIX path inside Root);
	// LogoFile is its absolute path, LogoMIME its validated MIME type, LogoHash the first 16 hex
	// characters of its SHA-256 digest, and LogoProblem says why a declared logo was left out.
	Logo        string
	LogoFile    string
	LogoMIME    string
	LogoHash    string
	LogoProblem string
	// Root is the plugin's folder; DataDir is the folder it may keep data in.
	Root    string
	DataDir string
	// StateDir is the state folder the plugin is installed in; empty for one loaded on its own.
	StateDir     string
	Skills       []Skill
	Hooks        map[string][]HookGroup
	HookProblems []string
	// Skipped names what the folder has that is not read (unsupported events, monitors, ...).
	Skipped []string
	// Native plugins have a manifest written for this runtime (.morph-plugin/plugin.json).
	Native bool
	// Builtin reports whether this plugin is a compiled-in built-in plugin unpacked from builtinFS.
	Builtin bool
	// Capabilities are the host bridges and context permissions a native manifest declares at its
	// root.
	Capabilities []string
	// Env is what a native manifest adds to the environment of the plugin's hooks and of the
	// shell tools' commands.
	Env map[string]string
	// Canvas is the page a native manifest claims (canvas.go); nil when it claims none, or when
	// the claim does not read (CanvasProblem then says why, and the rest of the plugin works).
	Canvas        *Canvas
	CanvasProblem string
	// Config are the user-configurable settings a native manifest declares (config.go);
	// ConfigProblem says why a malformed `config` block was skipped.
	Config        []ConfigField
	ConfigProblem string
	// Agents are the plugin's agent files (agents.go), offered as the role set RoleSetID(Name).
	// AgentProblems names the files left out and why; AgentNotes what was read with a caveat.
	Agents        []Agent
	AgentProblems []string
	AgentNotes    []string
	// Jobs are the scheduled jobs a native manifest offers (jobs.go); JobsProblem says why a
	// malformed `jobs` block was skipped.
	Jobs        []JobOffer
	JobsProblem string
	// Channel is the JS channel adapter a native manifest defines (channel.go); ChannelProblem says
	// why a malformed `channel` block was skipped.
	Channel        *ChannelSpec
	ChannelProblem string
	// MCPServers are the MCP servers the plugin brings (mcp.go); MCPProblems names the ones left
	// out and why.
	MCPServers  []MCPServer
	MCPProblems []string
	// Memory is the memory a native manifest says the plugin keeps (memory.go); MemoryProblem says
	// why a declaration was left out.
	Memory        *MemorySpec
	MemoryProblem string
	// Tools is the embedded JS tools module a native manifest declares (tools_spec.go);
	// ToolsProblem says why a malformed `tools` block was left out.
	Tools        *ToolsSpec
	ToolsProblem string
	// Service is the managed background JS service module a native manifest declares
	// (service_spec.go); ServiceProblem says why a malformed `service` block was left out.
	Service        *ServiceSpec
	ServiceProblem string
	// Reader is the embedded JS web-reader module a native manifest declares (reader_spec.go);
	// ReaderProblem says why a malformed `reader` block was left out.
	Reader          *ReaderSpec
	ReaderProblem   string
	store           *Store
	localDir        bool
	configHookEnv   map[string]string
	configSharedEnv map[string]string

	// sources are the files and folders the plugin was read from, and the ones it would have been
	// read from had they been there: a change of one of them is a change of the plugin.
	sources []string
}

// HasCapability reports whether the plugin declares the named host capability.
func (p *Plugin) HasCapability(name string) bool {
	if p == nil {
		return false
	}
	for _, item := range p.Capabilities {
		if item == name {
			return true
		}
	}
	return false
}

// baseSources are the sources every plugin in root has: its folder, its manifests, its hooks file
// and its skills.
func baseSources(root string) []string {
	return []string{
		root,
		filepath.Join(root, filepath.FromSlash(NativeManifest)),
		filepath.Join(root, filepath.FromSlash(claudeManifest)),
		filepath.Join(root, "hooks"),
		filepath.Join(root, "hooks", "hooks.json"),
		filepath.Join(root, "skills"),
		filepath.Join(root, "SKILL.md"),
		filepath.Join(root, "agents"),
	}
}

type manifest struct {
	SchemaVersion json.RawMessage `json:"schema_version"`
	Name          string          `json:"name"`
	// ID and Title are read from a native manifest only.
	ID          string `json:"id"`
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description"`
	// Logo is read from a native manifest only.
	Logo string `json:"logo"`
	// Skills and Agents are paths, or lists of paths, besides skills/ and agents/. They are read
	// from a Claude Code manifest only: a native plugin keeps to the two folders.
	Skills json.RawMessage `json:"skills"`
	Agents json.RawMessage `json:"agents"`
	Hooks  json.RawMessage `json:"hooks"`
	// MCPServers is the servers by name, or the path of a file that has them: mcp_servers in a
	// native manifest, where Claude Code's spelling (mcpServers) is read too.
	MCPServers      json.RawMessage `json:"mcp_servers"`
	MCPServersCamel json.RawMessage `json:"mcpServers"`
	// Jobs is read from a native manifest only.
	Jobs json.RawMessage `json:"jobs"`
	// Channel is read from a native manifest only.
	Channel json.RawMessage `json:"channel"`
	// Memory is read from a native manifest only.
	Memory json.RawMessage `json:"memory"`
	// Tools is read from a native manifest only.
	Tools json.RawMessage `json:"tools"`
	// Service is read from a native manifest only.
	Service json.RawMessage `json:"service"`
	// Reader is read from a native manifest only.
	Reader json.RawMessage `json:"reader"`
	// Capabilities is read from a native manifest only.
	Capabilities json.RawMessage `json:"capabilities"`
	// Env is read from a native manifest only.
	Env map[string]string `json:"env"`
	// Canvas is read from a native manifest only.
	Canvas json.RawMessage `json:"canvas"`
	// Config is read from a native manifest only.
	Config json.RawMessage `json:"config"`
	// Files is an optional list of relative POSIX file paths in a native manifest.
	Files json.RawMessage `json:"files"`

	// moved names the fields a native manifest still has that are no longer read, each with what
	// to use in its place.
	moved []string
	// file is the manifest's path under the plugin's folder; "" when the plugin has none.
	file   string
	native bool
}

// NativeManifest is the manifest a plugin ships for this runtime. A folder that has it is read by
// it, and its Claude Code manifest is not looked at.
const NativeManifest = ".morph-plugin/plugin.json"

const claudeManifest = ".claude-plugin/plugin.json"

// readManifest reads the plugin's manifest: the native one, else Claude Code's; a plugin may have
// neither.
func readManifest(root string) (manifest, error) {
	for _, rel := range []string{NativeManifest, claudeManifest} {
		var m manifest
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return m, err
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return m, fmt.Errorf("%s: %w", rel, err)
		}
		m.file, m.native = rel, rel == NativeManifest
		if m.native {
			if len(m.SchemaVersion) == 0 {
				m.SchemaVersion = json.RawMessage("1")
			}
			if string(m.SchemaVersion) != "1" && string(m.SchemaVersion) != "2" {
				return m, fmt.Errorf("%s: unsupported schema_version %s (expected 1 or 2)", rel, m.SchemaVersion)
			}
			m.moved = movedManifestFields(data)
			m.Skills, m.Agents = nil, nil
			if len(m.MCPServers) == 0 || string(m.MCPServers) == "null" {
				m.MCPServers = m.MCPServersCamel
			}
		} else {
			m.Capabilities, m.Env, m.Canvas, m.Config, m.Files, m.Jobs, m.Channel, m.Memory, m.Tools, m.Service = nil, nil, nil, nil, nil, nil, nil, nil, nil, nil
			m.ID, m.Title, m.Logo, m.MCPServers = "", "", "", m.MCPServersCamel
		}
		return m, nil
	}
	return manifest{}, nil
}

// pluginIDRE is a reversed domain name: lower-case labels of letters, digits and "-", at least two,
// joined by dots.
var pluginIDRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// ValidID reports whether id can identify a plugin.
func ValidID(id string) bool {
	return len(id) <= 128 && pluginIDRE.MatchString(id)
}

// manifestID is the identifier a native manifest gives the plugin; "" when it gives none.
func manifestID(m manifest) (string, error) {
	id := strings.TrimSpace(m.ID)
	if id == "" {
		return "", nil
	}
	if !ValidID(id) {
		return "", fmt.Errorf("%s: id %q must be a reversed domain name in lower case, such as com.example.notes", m.file, m.ID)
	}
	return id, nil
}

// manifestTitle is the name a native manifest gives the plugin for people to read: one line of at
// most 64 characters. Anything else is left out, and the plugin's name is shown.
func manifestTitle(m manifest) string {
	title := strings.TrimSpace(m.Title)
	if utf8.RuneCountInString(title) > 64 || strings.ContainsAny(title, "\r\n") {
		return ""
	}
	return title
}

// DisplayTitle is the name people are shown for the plugin: its title, else its name.
func (p *Plugin) DisplayTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.Name
}

// movedManifestFields names the fields of a native manifest that were read once and are not any
// more, each with what to write in its place. They are reported, never read.
func movedManifestFields(data []byte) []string {
	var raw struct {
		Skills  json.RawMessage              `json:"skills"`
		Agents  json.RawMessage              `json:"agents"`
		Canvas  map[string]json.RawMessage   `json:"canvas"`
		Channel map[string]json.RawMessage   `json:"channel"`
		Config  []map[string]json.RawMessage `json:"config"`
	}
	_ = json.Unmarshal(data, &raw)
	var out []string
	has := func(v json.RawMessage) bool { return len(v) > 0 && string(v) != "null" }
	if has(raw.Skills) {
		out = append(out, "manifest field skills (skills are read from skills/)")
	}
	if has(raw.Agents) {
		out = append(out, "manifest field agents (agent files are read from agents/)")
	}
	if has(raw.Canvas["title"]) {
		out = append(out, "manifest field canvas.title (use title)")
	}
	if has(raw.Canvas["capabilities"]) {
		out = append(out, "manifest field canvas.capabilities (use capabilities)")
	}
	if has(raw.Channel["title"]) {
		out = append(out, "manifest field channel.title (use title)")
	}
	if has(raw.Channel["contact_protocols"]) {
		out = append(out, "manifest field channel.contact_protocols (use channel.contact_prefixes)")
	}
	for _, field := range raw.Config {
		if has(field["help"]) {
			out = append(out, "manifest field config[].help (use description)")
			break
		}
	}
	return out
}

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// manifestEnv checks the variables a native manifest sets. A plugin names its own; it does not
// replace the ones the runtime and the shell depend on.
func manifestEnv(m manifest) (map[string]string, error) {
	if len(m.Env) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(m.Env))
	for name, value := range m.Env {
		if err := checkPluginEnvName(m.file, "env", name); err != nil {
			return nil, err
		}
		out[name] = value
	}
	return out, nil
}

// parseManifestFiles parses and validates the optional "files" array of a native manifest.
// It returns (files, declared, err), where declared is true when "files" was set to a non-null value.
func parseManifestFiles(m manifest) ([]string, bool, error) {
	if !m.native || len(m.Files) == 0 {
		return nil, false, nil
	}
	trimmed := strings.TrimSpace(string(m.Files))
	if trimmed == "" || trimmed == "null" {
		return nil, false, nil
	}
	var raw []string
	if err := json.Unmarshal(m.Files, &raw); err != nil {
		return nil, false, fmt.Errorf("%s: files must be an array of relative file paths: %w", m.file, err)
	}
	files, err := validateManifestFiles(m.file, raw)
	if err != nil {
		return nil, false, err
	}
	return files, true, nil
}

func validateManifestFiles(manifestFile string, raw []string) ([]string, error) {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		norm, err := validateManifestFilePath(entry)
		if err != nil {
			return nil, fmt.Errorf("%s: files entry %q: %w", manifestFile, entry, err)
		}
		if seen[norm] {
			return nil, fmt.Errorf("%s: files contains duplicate path %q", manifestFile, norm)
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out, nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validateManifestFilePath(entry string) (string, error) {
	if entry == "" || strings.TrimSpace(entry) == "" {
		return "", fmt.Errorf("path cannot be empty")
	}
	if hasControlChar(entry) {
		return "", fmt.Errorf("path contains control characters")
	}
	if strings.ContainsRune(entry, '\\') {
		return "", fmt.Errorf("path must use forward slashes")
	}
	if strings.HasPrefix(entry, "/") {
		return "", fmt.Errorf("path must be relative")
	}
	if strings.HasSuffix(entry, "/") {
		return "", fmt.Errorf("path must name a file, not a directory")
	}
	parts := strings.Split(entry, "/")
	for i, seg := range parts {
		if seg == "" {
			return "", fmt.Errorf("path contains empty segment")
		}
		if seg != strings.TrimSpace(seg) {
			return "", fmt.Errorf("path segment %q cannot have leading or trailing whitespace", seg)
		}
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("path cannot contain %q segments", seg)
		}
		if i == 0 && strings.EqualFold(seg, ".git") {
			return "", fmt.Errorf("path cannot reference .git")
		}
	}
	clean := path.Clean(entry)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("path escapes plugin root")
	}
	return clean, nil
}

func verifyManifestFiles(root, manifestFile string, files []string) error {
	cleanRoot := filepath.Clean(root)
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return fmt.Errorf("%s: resolve plugin root: %w", manifestFile, err)
	}
	realRoot = filepath.Clean(realRoot)
	realPrefix := realRoot
	if !strings.HasSuffix(realPrefix, string(filepath.Separator)) {
		realPrefix += string(filepath.Separator)
	}

	for _, rel := range files {
		full, ok := insideRootExact(cleanRoot, rel)
		if !ok {
			return fmt.Errorf("%s: listed file %q escapes plugin root", manifestFile, rel)
		}
		parts := strings.Split(rel, "/")
		cur := cleanRoot
		for i := 0; i < len(parts)-1; i++ {
			cur = filepath.Join(cur, parts[i])
			pinfo, err := os.Lstat(cur)
			if err != nil {
				if os.IsNotExist(err) {
					return fmt.Errorf("%s: listed file %q does not exist", manifestFile, rel)
				}
				return fmt.Errorf("%s: listed file %q: %w", manifestFile, rel, err)
			}
			if pinfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%s: listed file %q traverses symlink %q", manifestFile, rel, strings.Join(parts[:i+1], "/"))
			}
			if !pinfo.IsDir() {
				return fmt.Errorf("%s: listed file %q is not a regular file", manifestFile, rel)
			}
		}
		realDir, err := filepath.EvalSymlinks(filepath.Dir(full))
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("%s: listed file %q does not exist", manifestFile, rel)
			}
			return fmt.Errorf("%s: listed file %q: %w", manifestFile, rel, err)
		}
		realDir = filepath.Clean(realDir)
		if realDir != realRoot && !strings.HasPrefix(realDir, realPrefix) {
			return fmt.Errorf("%s: listed file %q resolves outside plugin root", manifestFile, rel)
		}
		info, err := os.Lstat(full)
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("%s: listed file %q does not exist", manifestFile, rel)
			}
			return fmt.Errorf("%s: listed file %q: %w", manifestFile, rel, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s: listed file %q is not a regular file", manifestFile, rel)
		}
	}
	return nil
}

func manifestCapabilities(m manifest) ([]string, error) {
	if !m.native || len(m.Capabilities) == 0 || string(m.Capabilities) == "null" {
		return nil, nil
	}
	var raw any
	if err := json.Unmarshal(m.Capabilities, &raw); err != nil {
		return nil, fmt.Errorf("%s: capabilities: %w", m.file, err)
	}
	caps, err := parseCapabilityList(raw, "capabilities")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", m.file, err)
	}
	return caps, nil
}

// LoadOptions change how a folder is read as a plugin.
type LoadOptions struct {
	// Name replaces the manifest's name (the name the plugin is installed under).
	Name string
	// SkillDirs, when set, are the only skill folders taken (relative to the root).
	SkillDirs []string
	// DataDir and StateDir are Plugin's.
	DataDir  string
	StateDir string
	// builtin says the folder is a built-in plugin's, unpacked from the program itself.
	builtin bool
}

// Load reads the plugin in root.
func Load(root string, opts LoadOptions) (*Plugin, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("plugin folder %s does not exist", root)
	}
	m, err := readManifest(root)
	if err != nil {
		return nil, err
	}
	files, hasFiles, err := parseManifestFiles(m)
	if err != nil {
		return nil, err
	}
	if hasFiles {
		if err := verifyManifestFiles(root, m.file, files); err != nil {
			return nil, err
		}
	}
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = strings.TrimSpace(m.Name)
	}
	if name == "" {
		name = filepath.Base(root)
	}
	if !ValidName(name) {
		return nil, fmt.Errorf("invalid plugin name %q", name)
	}
	id, err := manifestID(m)
	if err != nil {
		return nil, err
	}
	p := &Plugin{
		Name:        name,
		ID:          id,
		Title:       manifestTitle(m),
		Version:     strings.TrimSpace(m.Version),
		Description: strings.TrimSpace(m.Description),
		Root:        root,
		DataDir:     opts.DataDir,
		StateDir:    opts.StateDir,
		Hooks:       map[string][]HookGroup{},
		Native:      m.native,
		sources:     baseSources(root),
	}
	if p.Capabilities, err = manifestCapabilities(m); err != nil {
		return nil, err
	}
	if p.Env, err = manifestEnv(m); err != nil {
		return nil, err
	}

	p.readLogo(m)
	p.readCanvas(m, files, hasFiles)
	if m.native && len(m.Config) > 0 {
		if cfg, err := parseManifestConfig(m.file, m.Config, p.Env); err != nil {
			p.ConfigProblem = err.Error()
		} else {
			p.Config = cfg
		}
	}
	// A media source that names a setting needs that setting, as text: a page with a source that
	// can never resolve is a mistake in the manifest, said here and not found out while it plays.
	if p.Canvas != nil {
		for _, media := range p.Canvas.Media {
			if media.Config == "" {
				continue
			}
			found := false
			for _, field := range p.Config {
				if field.Key == media.Config && field.Type == ConfigTypeString {
					found = true
				}
			}
			if !found {
				p.CanvasProblem = fmt.Sprintf("canvas.media names the setting %q, which is not a `string` field of this plugin's config", media.Config)
				p.Canvas = nil
				break
			}
		}
	}
	if m.native && len(m.Jobs) > 0 && string(m.Jobs) != "null" {
		if jobs, sources, err := parseManifestJobs(root, m.file, m.Jobs); err != nil {
			p.JobsProblem = err.Error()
		} else {
			p.Jobs = jobs
			p.sources = append(p.sources, sources...)
		}
	}
	if m.native && len(m.Channel) > 0 && strings.TrimSpace(string(m.Channel)) != "null" {
		if ch, sources, err := parseManifestChannel(root, m.file, m.Channel, p.Title, p.Config, opts.builtin); err != nil {
			p.ChannelProblem = err.Error()
		} else {
			p.Channel = ch
			p.sources = append(p.sources, sources...)
		}
	}
	if m.native && len(m.Memory) > 0 && strings.TrimSpace(string(m.Memory)) != "null" {
		if mem, sources, err := parseManifestMemory(root, m.file, m.Memory); err != nil {
			p.MemoryProblem = err.Error()
		} else {
			p.Memory = mem
			p.sources = append(p.sources, sources...)
		}
	}
	if m.native && len(m.Tools) > 0 && strings.TrimSpace(string(m.Tools)) != "null" {
		toolsSpec, sources, err := parseManifestTools(root, m.file, m.Tools, files, hasFiles)
		p.sources = append(p.sources, sources...)
		if err != nil {
			p.ToolsProblem = err.Error()
		} else {
			p.Tools = toolsSpec
		}
	}
	if m.native && len(m.Service) > 0 && strings.TrimSpace(string(m.Service)) != "null" {
		svcSpec, sources, err := parseManifestService(root, m.file, m.Service, files, hasFiles)
		p.sources = append(p.sources, sources...)
		if err != nil {
			p.ServiceProblem = err.Error()
		} else {
			p.Service = svcSpec
		}
	}
	if m.native && len(m.Reader) > 0 && strings.TrimSpace(string(m.Reader)) != "null" {
		readerSpec, sources, err := parseManifestReader(root, m.file, m.Reader, files, hasFiles)
		p.sources = append(p.sources, sources...)
		if err != nil {
			p.ReaderProblem = err.Error()
		} else {
			p.Reader = readerSpec
		}
	}
	p.readAgents(m)
	p.readMCP(m, root)

	skillDirs := opts.SkillDirs
	if len(skillDirs) == 0 {
		skillDirs = defaultSkillDirs(root)
		skillDirs = append(skillDirs, manifestPaths(m.Skills)...)
	}
	seen := map[string]bool{}
	for _, rel := range skillDirs {
		dir, ok := insideRoot(root, rel)
		if !ok {
			continue
		}
		// An entry is a skill folder, or a folder of skill folders.
		candidates := []string{dir}
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
			candidates = childDirs(dir)
		}
		p.sources = append(p.sources, dir)
		for _, candidate := range candidates {
			file := filepath.Join(candidate, "SKILL.md")
			if seen[file] {
				continue
			}
			p.sources = append(p.sources, candidate, file)
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			seen[file] = true
			if len(data) > 64*1024 {
				data = data[:64*1024]
			}
			skillName := filepath.Base(candidate)
			description := ""
			if fm, ok := skills.ParseFrontmatter(string(data)); ok {
				if n := strings.TrimSpace(fm.Name); n != "" {
					skillName = n
				}
				description = strings.TrimSpace(fm.Description)
			}
			p.Skills = append(p.Skills, Skill{Name: name + ":" + skillName, Description: description, File: file})
		}
	}
	sort.Slice(p.Skills, func(i, j int) bool { return p.Skills[i].Name < p.Skills[j].Name })

	hookFiles := []string{filepath.Join(root, "hooks", "hooks.json")}
	// A native manifest that names its hooks replaces Claude Code's hooks file: a plugin for
	// several agents keeps one file per agent, and running both would run each hook twice.
	if m.native && len(m.Hooks) > 0 {
		hookFiles = nil
	}
	var inline json.RawMessage
	if len(m.Hooks) > 0 {
		var path string
		if json.Unmarshal(m.Hooks, &path) == nil {
			if file, ok := insideRoot(root, path); ok {
				hookFiles = append(hookFiles, file)
			}
		} else {
			inline = m.Hooks
		}
	}
	skipped := map[string]bool{}
	p.sources = append(p.sources, hookFiles...)
	for _, file := range hookFiles {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if err := p.addHooks(data, skipped, files, hasFiles); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
	}
	if inline != nil {
		if err := p.addHooks(inline, skipped, files, hasFiles); err != nil {
			return nil, fmt.Errorf("%s hooks: %w", m.file, err)
		}
	}
	for event := range skipped {
		p.Skipped = append(p.Skipped, event)
	}
	for rel, what := range map[string]string{
		"monitors/monitors.json": "monitors",
		"commands":               "commands",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			p.Skipped = append(p.Skipped, what)
		}
	}
	p.Skipped = append(p.Skipped, m.moved...)
	sort.Strings(p.Skipped)
	return p, nil
}

func defaultSkillDirs(root string) []string {
	if _, err := os.Stat(filepath.Join(root, "skills")); err == nil {
		return []string{"skills"}
	}
	// A root SKILL.md with no skills/ is the plugin's one skill.
	if _, err := os.Stat(filepath.Join(root, "SKILL.md")); err == nil {
		return []string{"."}
	}
	return nil
}

// manifestPaths reads a manifest field that is a path or a list of paths.
func manifestPaths(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}

func insideRoot(root, rel string) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || filepath.IsAbs(rel) {
		return "", false
	}
	path := filepath.Join(root, filepath.FromSlash(rel))
	if path != root && !strings.HasPrefix(path, root+string(filepath.Separator)) {
		return "", false
	}
	return path, true
}

// insideRootExact resolves a pre-validated relative POSIX path inside root without altering its spelling.
func insideRootExact(root, rel string) (string, bool) {
	if rel == "" || filepath.IsAbs(rel) {
		return "", false
	}
	cleanRoot := filepath.Clean(root)
	prefix := cleanRoot
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	target := filepath.Join(cleanRoot, filepath.FromSlash(rel))
	if target == cleanRoot || !strings.HasPrefix(target, prefix) {
		return "", false
	}
	return target, true
}

func childDirs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			out = append(out, path)
		}
	}
	return out
}

// addHooks reads a hooks file: {"hooks": {"<Event>": [{"matcher", "hooks": [{"type": "command"|"mcp_tool"|"js", ...}]}]}}.
func (p *Plugin) addHooks(data []byte, skipped map[string]bool, listedFiles []string, hasFiles bool) error {
	var file struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string         `json:"type"`
				Command string         `json:"command"`
				Server  string         `json:"server"`
				Tool    string         `json:"tool"`
				Input   map[string]any `json:"input"`
				Entry   string         `json:"entry"`
				Export  string         `json:"export"`
				Timeout float64        `json:"timeout"`
				Async   bool           `json:"async"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return err
	}
	events := make([]string, 0, len(file.Hooks))
	for event := range file.Hooks {
		events = append(events, event)
	}
	sort.Strings(events)
	for _, event := range events {
		groups := file.Hooks[event]
		if !supportedEvents[event] {
			skipped["hook event "+event] = true
			continue
		}
		for _, group := range groups {
			out := HookGroup{Matcher: strings.TrimSpace(group.Matcher)}
			for _, h := range group.Hooks {
				switch kind := strings.TrimSpace(h.Type); kind {
				case "", "command":
					if strings.TrimSpace(h.Command) != "" {
						out.Handlers = append(out.Handlers, Handler{Type: "command", Command: h.Command, TimeoutSeconds: h.Timeout, Async: h.Async})
					}
				case HookTypeMCPTool:
					server, tool := p.hookMCPServer(h.Server), strings.TrimSpace(h.Tool)
					if server == "" || tool == "" {
						skipped["hook "+HookTypeMCPTool+" "+strings.TrimSpace(h.Server)+"/"+tool+" (needs a tool of one of the plugin's own MCP servers)"] = true
						continue
					}
					out.Handlers = append(out.Handlers, Handler{Type: HookTypeMCPTool, MCPServer: server, MCPTool: tool, MCPInput: h.Input, TimeoutSeconds: h.Timeout, Async: h.Async})
				case HookTypeJS:
					entryRel, candidateAbs, err := validateJSModuleEntry(p.Root, fmt.Sprintf("hooks: %s js entry", event), h.Entry, listedFiles, hasFiles)
					if candidateAbs != "" {
						p.sources = append(p.sources, candidateAbs)
					}
					if err != nil {
						p.HookProblems = append(p.HookProblems, err.Error())
						continue
					}
					exportName := strings.TrimSpace(h.Export)
					if exportName == "" {
						exportName = DefaultJSHookExport
					}
					if !validJSExportName(exportName) {
						p.HookProblems = append(p.HookProblems, fmt.Sprintf("hooks: %s js export %q is not a valid JavaScript identifier", event, exportName))
						continue
					}
					out.Handlers = append(out.Handlers, Handler{
						Type:           HookTypeJS,
						Entry:          entryRel,
						Export:         exportName,
						TimeoutSeconds: h.Timeout,
						Async:          h.Async,
					})
				default:
					skipped["hook type "+kind] = true
				}
			}
			if len(out.Handlers) > 0 {
				p.Hooks[event] = append(p.Hooks[event], out)
			}
		}
	}
	return nil
}

// matches reports whether a group's matcher takes value (a tool name, a session source). An
// empty matcher or "*" takes everything; anything else is a regular expression over the whole
// value.
func (g HookGroup) matches(values ...string) bool {
	if g.Matcher == "" || g.Matcher == "*" {
		return true
	}
	re, err := regexp.Compile("^(?:" + g.Matcher + ")$")
	if err != nil {
		return false
	}
	for _, value := range values {
		if value != "" && re.MatchString(value) {
			return true
		}
	}
	return false
}
