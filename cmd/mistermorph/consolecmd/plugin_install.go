package consolecmd

import (
	"encoding/json"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/caprefs"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/quailyquaily/mistermorph/tools"
)

// pluginInstallTools are console-only, as the skill install tools are (skillInstallTools): the
// Console is where the person reads the preview and approves the install. A task that names
// $plugin_install_preview or $plugin_install gets them for that run; with tools.tool_search on,
// every other task gets both as deferred tools. Without plugins (plugins.enabled false) there are
// none.
func (r *consoleLocalRuntime) pluginInstallTools(generation *consoleLocalRuntimeGeneration, task string) []tools.Tool {
	if generation == nil || strings.TrimSpace(generation.paths.PluginsDir) == "" {
		return nil
	}
	reader := generation.reader
	refs := pluginInstallToolRefs(task, skillsutil.ResolveTaskSkillRefs(task, skillsutil.SkillsConfigFromReader(reader)))
	named := len(refs) > 0
	searchable := !named && reader != nil && reader.GetBool("tools.tool_search.enabled")
	if !named && !searchable {
		return nil
	}
	stateDir := generation.paths.StateDir
	preview, install := plugins.NewTools(plugins.ToolDeps{
		StateDir: func() string { return stateDir },
		Deferred: searchable,
	})
	var out []tools.Tool
	for _, tool := range []tools.Tool{preview, install} {
		if searchable || refs[tool.Name()] {
			out = append(out, tool)
		}
	}
	return out
}

// pluginInstallToolRefs finds $plugin_install_preview and $plugin_install in a task, skipping
// names a skill of the same name already took.
func pluginInstallToolRefs(task string, consumed map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, name := range caprefs.Names(task) {
		name = strings.ToLower(strings.TrimSpace(name))
		if consumed[name] {
			continue
		}
		if name == plugins.PreviewToolName || name == plugins.InstallToolName {
			out[name] = true
		}
	}
	return out
}

// pluginInstallOnlyTask reports whether a task names the plugin install tools. Such a task runs
// with only the install tools (restrictToSkillInstallTools), so the agent cannot install the
// plugin around the preview and the approval, and the plugin's untrusted text cannot steer it
// into doing so.
func pluginInstallOnlyTask(generation *consoleLocalRuntimeGeneration, task string) bool {
	if generation == nil {
		return false
	}
	consumed := skillsutil.ResolveTaskSkillRefs(task, skillsutil.SkillsConfigFromReader(generation.reader))
	return len(pluginInstallToolRefs(task, consumed)) > 0
}

// withPluginInstallPreview attaches, to a plugin_install approval, the preview that call would
// install, so the approval card lists every hook command before the person approves.
func withPluginInstallPreview(info daemonruntime.ApprovalInfo) daemonruntime.ApprovalInfo {
	if !strings.EqualFold(strings.TrimSpace(info.ToolName), plugins.InstallToolName) {
		return info
	}
	id, _ := info.ToolParams["preview_id"].(string)
	preview, ok := plugins.LookupPreview(id)
	if !ok {
		return info
	}
	data, err := json.Marshal(preview)
	if err != nil {
		return info
	}
	info.PluginPreview = data
	return info
}

// withInstallPreview attaches the preview an install approval would install, a skill's or a plugin's.
func withInstallPreview(info daemonruntime.ApprovalInfo) daemonruntime.ApprovalInfo {
	return withPluginInstallPreview(withSkillInstallPreview(info))
}
