// Package toolparams translates legacy built-in tool arguments before validation and execution.
package toolparams

import (
	"fmt"
	"maps"
	"reflect"
)

type alias struct{ old, current string }

var fileAliases = []alias{{"path", "file_path"}, {"filepath", "file_path"}, {"file", "file_path"}, {"filename", "file_path"}, {"target_file", "file_path"}, {"target_path", "file_path"}}

var shellAliases = []alias{{"cmd", "command"}, {"shell_command", "command"}, {"bash_command", "command"}, {"script", "command"}}

var aliases = map[string][]alias{
	"bash":                  shellAliases,
	"powershell":            shellAliases,
	"web_search":            {{"q", "query"}, {"max_results", "limit"}},
	"read_file":             fileAliases,
	"write_file":            fileAliases,
	"edit_file":             fileAliases,
	"job_manage":            {{"at", "run_at"}, {"tz", "timezone"}},
	"skill_install_preview": {{"link", "url"}},
	"work_thread":           {{"workspace", "workspace_dir"}},
	"send_file":             {{"message", "caption"}},
	"contacts_send":         {{"message_text", "text"}},
	"agent_send":            {{"message_text", "text"}},
}

// Normalize leaves the caller's map intact. When a schema is available, only
// translate aliases for fields the tool actually declares.
func Normalize(name string, params map[string]any, declares func(string) bool) (map[string]any, error) {
	out, err := rename(params, aliases[name], declares)
	if err != nil {
		return nil, err
	}
	if name == "read_file" && (declares == nil || declares("offset")) && (out["start_line"] != nil || out["end_line"] != nil || out["from_line"] != nil || out["to_line"] != nil) {
		return legacyRange(out)
	}
	if name == "job_manage" && (declares == nil || declares("run_at")) && out["add_triggers"] != nil {
		var items []any
		switch raw := out["add_triggers"].(type) {
		case []any:
			items = append([]any{}, raw...)
		case []map[string]any:
			for _, item := range raw {
				items = append(items, item)
			}
		default:
			return out, nil
		}
		for i, item := range items {
			if obj, ok := item.(map[string]any); ok {
				normalized, err := rename(obj, aliases[name], nil)
				if err != nil {
					return nil, fmt.Errorf("add_triggers[%d]: %w", i, err)
				}
				items[i] = normalized
			}
		}
		out = maps.Clone(out)
		out["add_triggers"] = items
	}
	return out, nil
}

func rename(params map[string]any, pairs []alias, declares func(string) bool) (map[string]any, error) {
	out := params
	copied := false
	for _, pair := range pairs {
		v, ok := params[pair.old]
		if !ok {
			continue
		}
		if declares != nil && (declares(pair.old) || !declares(pair.current)) {
			continue
		}
		if !copied {
			out = maps.Clone(params)
			copied = true
		}
		if existing, ok := out[pair.current]; ok && !reflect.DeepEqual(existing, v) {
			return nil, fmt.Errorf("conflicting alias parameters %q and %q", pair.old, pair.current)
		}
		out[pair.current] = v
		delete(out, pair.old)
	}
	return out, nil
}
