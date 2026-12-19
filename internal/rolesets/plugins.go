package rolesets

import (
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// A plugin's agent files (agents/<name>.md) are a role set of their own, with the ID
// plugins.RoleSetID gives ("plugin:<name>"): each file a role, its description the "use when"
// line, its body the prompt and its tools the role's tools. The set is there while the plugin is
// installed and enabled, read from the plugin's folder each time, so nothing of it is in agent.db
// and the owner changes it by changing the plugin (or by copying its roles into a set of theirs).

// IsPluginSet reports whether set is a plugin's: by its Plugin, or by an ID only a plugin's set has.
func IsPluginSet(set Set) bool {
	return set.Plugin != "" || strings.HasPrefix(strings.TrimSpace(set.ID), plugins.RoleSetIDPrefix)
}

// PluginSets are the role sets of the enabled plugins of the store's state folder, in the order
// the plugins are listed. A plugin without a readable agent file has none.
func (s *Store) PluginSets() []Set {
	if s == nil || s.path == "" {
		return nil
	}
	var out []Set
	for _, plugin := range plugins.For(filepath.Dir(s.path)).Enabled(nil) {
		if len(plugin.Agents) == 0 {
			continue
		}
		set := Set{ID: plugins.RoleSetID(plugin.Name), Name: plugin.Name, Plugin: plugin.Name, Roles: make([]Role, 0, len(plugin.Agents))}
		for _, agent := range plugin.Agents {
			set.Roles = append(set.Roles, Role{
				ID:           agent.ID,
				Name:         agent.Name,
				UseWhen:      agent.Description,
				Prompt:       agent.Prompt,
				ModelProfile: agent.ModelProfile,
				Tools:        append([]string(nil), agent.Tools...),
			})
		}
		out = append(out, set)
	}
	return out
}
