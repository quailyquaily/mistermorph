package taskdomain

import (
	"fmt"
	"strings"
)

// MaxTopicPlugins is how many plugins a topic can have loaded.
const MaxTopicPlugins = 16

const maxTopicPluginNameLength = 64

// NormalizeTopicPlugins trims the names of the plugins loaded in a topic, drops empty ones and
// keeps the first of names that differ only in case, in the given order. A name is a plugin's
// name: letters, digits, "-", "_" and ".". Whether a plugin of that name is installed is not
// checked: the list outlives a plugin that is removed and put back.
func NormalizeTopicPlugins(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		name := strings.TrimSpace(item)
		if name == "" {
			continue
		}
		if len(name) > maxTopicPluginNameLength || !topicPluginName(name) {
			return nil, fmt.Errorf("%q is not a plugin's name", name)
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	if len(out) > MaxTopicPlugins {
		return nil, fmt.Errorf("a topic can have at most %d plugins loaded", MaxTopicPlugins)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func topicPluginName(name string) bool {
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}
