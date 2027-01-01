package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/jobconfig"
	"github.com/quailyquaily/mistermorph/internal/markdown"
)

// Agent is one agent file of a plugin (agents/<name>.md, in the form Claude Code plugins use): a
// role the owner's helpers can take. The plugin's agents are offered together as one role set
// (internal/rolesets), named RoleSetID.
type Agent struct {
	// ID is the role's ID: the name in lower case, its other characters as "-".
	ID string `json:"id"`
	// Name is what a helper with the role is called.
	Name string `json:"name"`
	// Description is the line the agent chooses the role by.
	Description string `json:"description,omitempty"`
	// Prompt is the file's body: the helper's own instructions.
	Prompt string `json:"-"`
	// Tools are the only tools a helper with the role may use, by their names here; none means
	// any. A name this runtime has no tool for stays in the list and matches nothing.
	Tools []string `json:"tools,omitempty"`
	// ModelProfile, when set, names one of llm.profiles.
	ModelProfile string `json:"model_profile,omitempty"`
	// File is the agent file's path.
	File string `json:"-"`
}

// RoleSetIDPrefix starts the ID of the role set a plugin's agents make. A set the owner makes can
// never have it: their IDs hold no colon.
const RoleSetIDPrefix = "plugin:"

// RoleSetID is the ID of the role set the agents of the plugin name make.
func RoleSetID(name string) string { return RoleSetIDPrefix + name }

const (
	maxAgents           = 50
	maxAgentFileBytes   = 64 * 1024
	maxAgentNameRunes   = 80
	maxAgentUseRunes    = 300
	maxAgentPromptRunes = 20000
	maxAgentIDLen       = 48
)

// toolNamesHere are this runtime's names for the tools agent files and hook disabledTools name
// natively or as Claude Code does.
var toolNamesHere = map[string]string{
	"bash":       "bash",
	"powershell": "powershell",
	"read":       "read_file",
	"read_file":  "read_file",
	"write":      "write_file",
	"edit":       "write_file",
	"multiedit":  "write_file",
	"write_file": "write_file",
	"edit_file":  "edit_file",
	"webfetch":   "url_fetch",
	"url_fetch":  "url_fetch",
	"websearch":  "web_search",
	"web_search": "web_search",
	"task":       "spawn",
	"agent":      "spawn",
	"spawn":      "spawn",
}

// editToolsHere are the names of Claude Code's tools that change a file in place. ToolNameHere
// gives write_file for them (it can do all they do); a list that names one covers edit_file too,
// so a plugin that takes Edit away, or grants it, does so for both.
var editToolsHere = map[string]bool{"edit": true, "multiedit": true}

func namesEditTool(name string) bool {
	name = strings.TrimSpace(name)
	if i := strings.IndexByte(name, '('); i > 0 {
		name = strings.TrimSpace(name[:i])
	}
	return editToolsHere[strings.ToLower(name)]
}

// ToolNameHere is the name here of a tool an allowlist names: Claude Code's names become this
// runtime's (Read is read_file), and every other name stays as written.
func ToolNameHere(name string) string {
	name = strings.TrimSpace(name)
	// "Bash(git *)" and the like name the tool; the pattern is not read.
	if i := strings.IndexByte(name, '('); i > 0 {
		name = strings.TrimSpace(name[:i])
	}
	if here, ok := toolNamesHere[strings.ToLower(name)]; ok {
		return here
	}
	return name
}

// NormalizeToolList is an allowlist as it is kept: each name as ToolNameHere gives it, once.
func NormalizeToolList(names []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, raw := range names {
		add(ToolNameHere(raw))
		if namesEditTool(raw) {
			add("edit_file")
		}
	}
	return out
}

// NormalizeDisabledTools canonicalizes tool names returned by SessionStart disabledTools into
// native registry tool names (mapping Claude Code aliases like Write, Edit, Bash, Task, legacy
// tool names like todo_update, and Claude Code mcp__<server>__<tool> prefixes), deduplicated in
// order.
func NormalizeDisabledTools(names []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	for _, raw := range names {
		name := ToolNameHere(raw)
		if name == "" {
			continue
		}
		if canonical := jobconfig.CanonicalToolName(name); canonical != "" {
			name = canonical
		}
		add(name)
		if namesEditTool(raw) {
			add("edit_file")
		}
		if strings.HasPrefix(name, "mcp__") {
			rest := strings.TrimPrefix(name, "mcp__")
			if rest != "" {
				add("mcp_" + rest)
			}
		}
	}
	return out
}

// badFrontmatter says what is wrong with a file whose frontmatter does not read.
const badFrontmatter = "its frontmatter is not valid YAML (a value that holds \": \" or starts with a quote, [ or { must be quoted)"

// hasFrontmatterFence reports whether text opens with a frontmatter block.
func hasFrontmatterFence(text string) bool {
	return strings.HasPrefix(strings.TrimLeft(text, "\ufeff \t\r\n"), "---")
}

type agentFrontmatter struct {
	Name            string `yaml:"name"`
	Description     string `yaml:"description"`
	Tools           any    `yaml:"tools"`
	DisallowedTools any    `yaml:"disallowedTools"`
	ModelProfile    string `yaml:"model_profile"`
}

// stringList reads a frontmatter value that is a list of names or one comma-separated line.
func stringList(raw any) []string {
	switch v := raw.(type) {
	case string:
		return strings.Split(v, ",")
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func clipRunes(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

func agentID(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
		if b.Len() >= maxAgentIDLen-4 {
			break
		}
	}
	return b.String()
}

// agentFiles are the agent files under an entry of the manifest's `agents` (or the agents folder):
// the entry itself when it is a .md file, else the .md files in it, in name order.
func agentFiles(path string) []string {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if !info.IsDir() {
		if strings.EqualFold(filepath.Ext(path), ".md") {
			return []string{path}
		}
		return nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			continue
		}
		out = append(out, filepath.Join(path, entry.Name()))
	}
	sort.Strings(out)
	return out
}

// readAgents reads the plugin's agent files: the agents folder, and what the manifest's `agents`
// names. A file that cannot be a role is left out, and AgentProblems says why.
func (p *Plugin) readAgents(m manifest) {
	entries := []string{"agents"}
	entries = append(entries, manifestPaths(m.Agents)...)
	seenFile := map[string]bool{}
	seenID := map[string]bool{}
	for _, rel := range entries {
		path, ok := insideRoot(p.Root, rel)
		if !ok {
			p.AgentProblems = append(p.AgentProblems, fmt.Sprintf("agents entry %q is not inside the plugin", rel))
			continue
		}
		p.sources = append(p.sources, path)
		for _, file := range agentFiles(path) {
			if seenFile[file] {
				continue
			}
			seenFile[file] = true
			p.sources = append(p.sources, file)
			rel, _ := filepath.Rel(p.Root, file)
			rel = filepath.ToSlash(rel)
			if len(p.Agents) >= maxAgents {
				p.AgentProblems = append(p.AgentProblems, fmt.Sprintf("%s: left out, a plugin has at most %d agents", rel, maxAgents))
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				p.AgentProblems = append(p.AgentProblems, fmt.Sprintf("%s: %v", rel, err))
				continue
			}
			if len(data) > maxAgentFileBytes {
				p.AgentProblems = append(p.AgentProblems, fmt.Sprintf("%s: larger than %d KB", rel, maxAgentFileBytes/1024))
				continue
			}
			fm, body, ok := markdown.ParseFrontmatter[agentFrontmatter](string(data))
			if !ok {
				if hasFrontmatterFence(string(data)) {
					p.AgentProblems = append(p.AgentProblems, fmt.Sprintf("%s: %s", rel, badFrontmatter))
					continue
				}
				// A file without frontmatter is its body, named after the file.
				fm, body = agentFrontmatter{}, string(data)
			}
			name := strings.Join(strings.Fields(fm.Name), " ")
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
			}
			id := agentID(name)
			switch {
			case id == "":
				p.AgentProblems = append(p.AgentProblems, fmt.Sprintf("%s: the name %q has no letter or digit to make an ID from", rel, name))
				continue
			case seenID[id]:
				p.AgentProblems = append(p.AgentProblems, fmt.Sprintf("%s: another agent is already named %q", rel, id))
				continue
			}
			seenID[id] = true
			agent := Agent{
				ID:           id,
				Name:         clipRunes(name, maxAgentNameRunes),
				Description:  clipRunes(strings.Join(strings.Fields(fm.Description), " "), maxAgentUseRunes),
				Prompt:       clipRunes(strings.TrimSpace(body), maxAgentPromptRunes),
				Tools:        NormalizeToolList(stringList(fm.Tools)),
				ModelProfile: strings.TrimSpace(fm.ModelProfile),
				File:         file,
			}
			var unknown []string
			for _, tool := range agent.Tools {
				// A name still written as Claude Code writes its tools has no counterpart here.
				if r, _ := utf8.DecodeRuneInString(tool); unicode.IsUpper(r) {
					unknown = append(unknown, tool)
				}
			}
			if len(unknown) > 0 {
				p.AgentNotes = append(p.AgentNotes, fmt.Sprintf("%s: no tool here is named %s; a helper with this role does not get one for it", rel, strings.Join(unknown, ", ")))
			}
			if len(stringList(fm.DisallowedTools)) > 0 {
				p.AgentNotes = append(p.AgentNotes, fmt.Sprintf("%s: disallowedTools is not read; list the allowed ones under tools", rel))
			}
			p.Agents = append(p.Agents, agent)
		}
	}
}
