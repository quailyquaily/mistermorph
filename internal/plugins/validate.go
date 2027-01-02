package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/quailyquaily/mistermorph/skills"
)

// Report is what Validate finds in a plugin's folder: what the plugin brings, the problems that
// keep a part of it from working, and the notes on what works with a caveat.
type Report struct {
	// Plugin is the plugin as an install would show it; nil when the folder does not load at all.
	Plugin   *Preview `json:"plugin,omitempty"`
	Problems []string `json:"problems"`
	Notes    []string `json:"notes"`
}

// OK reports whether the plugin loads with every part it declares.
func (r Report) OK() bool { return len(r.Problems) == 0 }

// Validate reads the plugin in root as an install would, without installing it, and reports what
// an install would skip without saying so loudly: a page, settings, jobs or agent files that do
// not read, a hook that can never match, a hook command that names a file the plugin lacks.
func Validate(root string) Report {
	report := Report{Problems: []string{}, Notes: []string{}}
	p, err := Load(root, LoadOptions{})
	if err != nil {
		report.Problems = append(report.Problems, err.Error())
		return report
	}
	preview := PreviewOf(p)
	report.Plugin = &preview
	problem := func(format string, args ...any) {
		report.Problems = append(report.Problems, fmt.Sprintf(format, args...))
	}
	note := func(format string, args ...any) { report.Notes = append(report.Notes, fmt.Sprintf(format, args...)) }

	if m, err := readManifest(p.Root); err == nil {
		if m.file == "" {
			note("no manifest (%s or %s): the plugin is named after its folder and has no version", NativeManifest, claudeManifest)
		} else if m.native && m.Logo != "" {
			if files, hasFiles, ferr := parseManifestFiles(m); ferr == nil && hasFiles {
				logoRel := p.Logo
				if logoRel == "" {
					if norm, nerr := validateManifestFilePath(m.Logo); nerr == nil {
						logoRel = norm
					}
				}
				if logoRel != "" && !slices.Contains(files, logoRel) {
					problem("logo: %q is not listed in files", logoRel)
				}
			}
		}
	}
	if p.LogoProblem != "" {
		problem("logo: %s", p.LogoProblem)
	}
	if p.CanvasProblem != "" {
		problem("canvas: %s", p.CanvasProblem)
	}
	if p.ConfigProblem != "" {
		problem("config: %s", p.ConfigProblem)
	}
	if p.JobsProblem != "" {
		problem("jobs: %s", p.JobsProblem)
	}
	if p.ChannelProblem != "" {
		problem("channel: %s", p.ChannelProblem)
	}
	if p.MemoryProblem != "" {
		problem("memory: %s", p.MemoryProblem)
	}
	if p.ToolsProblem != "" {
		problem("tools: %s", p.ToolsProblem)
	}
	if p.ServiceProblem != "" {
		problem("service: %s", p.ServiceProblem)
	}
	if p.ReaderProblem != "" {
		problem("reader: %s", p.ReaderProblem)
	}
	for _, text := range p.HookProblems {
		problem("%s", text)
	}
	for _, text := range p.MCPProblems {
		problem("%s", text)
	}
	for _, server := range p.MCPServers {
		for _, key := range p.mcpUndeclaredSettings(server) {
			problem("MCP server %q names the setting %q, which config does not declare", server.Name, key)
		}
	}
	for _, text := range p.AgentProblems {
		problem("agents: %s", text)
	}
	for _, text := range p.AgentNotes {
		note("agents: %s", text)
	}
	for _, agent := range p.Agents {
		rel, _ := filepath.Rel(p.Root, agent.File)
		if agent.Description == "" {
			note("agents: %s has no description: the agent cannot tell when to pick the role", filepath.ToSlash(rel))
		}
		if agent.Prompt == "" {
			note("agents: %s has no body: the role adds a name and nothing else", filepath.ToSlash(rel))
		}
	}
	for _, skill := range p.Skills {
		if skill.Description != "" {
			continue
		}
		rel, _ := filepath.Rel(p.Root, skill.File)
		rel = filepath.ToSlash(rel)
		if data, err := os.ReadFile(skill.File); err == nil && hasFrontmatterFence(string(data)) {
			if _, ok := skills.ParseFrontmatter(string(data)); !ok {
				problem("skills: %s: %s, so the skill has no description and the agent cannot tell when to read it", rel, badFrontmatter)
				continue
			}
		}
		note("skills: %s has no description: the agent cannot tell when to read it", rel)
	}
	events := make([]string, 0, len(p.Hooks))
	for event := range p.Hooks {
		events = append(events, event)
	}
	sort.Strings(events)
	for _, event := range events {
		for _, group := range p.Hooks[event] {
			if group.Matcher != "" && group.Matcher != "*" {
				if _, err := regexp.Compile("^(?:" + group.Matcher + ")$"); err != nil {
					problem("hooks: the %s matcher %q is not a regular expression, so its commands never run: %v", event, group.Matcher, err)
				}
			}
			for _, handler := range group.Handlers {
				for _, file := range rootFilesIn(handler.Command) {
					if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(file))); err != nil {
						problem("hooks: the %s command names %s, which the plugin does not have", event, file)
					}
				}
			}
		}
	}
	for _, skipped := range p.Skipped {
		note("not used here: %s", skipped)
	}
	if len(p.Skills) == 0 && len(p.Hooks) == 0 && len(p.Agents) == 0 && p.Canvas == nil && len(p.Jobs) == 0 && p.Channel == nil && p.Memory == nil && p.Tools == nil && p.Service == nil && p.Reader == nil && len(p.MCPServers) == 0 {
		note("the plugin brings nothing this runtime reads")
	}
	return report
}

var rootFileRE = regexp.MustCompile(`\$\{?(?:MORPH_PLUGIN_ROOT|CLAUDE_PLUGIN_ROOT)\}?/([A-Za-z0-9_./-]+)`)

// rootFilesIn are the files of the plugin a command names by ${MORPH_PLUGIN_ROOT}/<path>.
func rootFilesIn(command string) []string {
	var out []string
	seen := map[string]bool{}
	for _, match := range rootFileRE.FindAllStringSubmatch(command, -1) {
		file := strings.TrimRight(match[1], "./")
		if file == "" || seen[file] || strings.Contains(file, "..") {
			continue
		}
		seen[file] = true
		out = append(out, file)
	}
	return out
}
