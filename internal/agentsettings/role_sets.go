package agentsettings

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/quailyquaily/mistermorph/internal/configbootstrap"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
)

// Role sets in the agent settings (internal/rolesets). The view lists every set, and the two picks
// (tools.agent_role_set, avatars.role_set) read as empty when they name none. A save may replace
// the whole list (AgentSettingsUpdate.RoleSets) and set the picks, together with everything else
// the call saves; it is refused when it would put a kind on a set that is not there.

// roleSetStore is the store of the role sets beside the config reader's state: agent.db in its
// file_state_dir. Without a reader it holds the templates only.
func roleSetStore(reader Reader) *rolesets.Store {
	if reader == nil || reflect.ValueOf(reader).Kind() == reflect.Pointer && reflect.ValueOf(reader).IsNil() {
		return rolesets.ForStateDir("")
	}
	// A reader with no state folder at all (one made without the defaults) has no store: it is
	// never taken to mean the default folder.
	dir := strings.TrimSpace(reader.GetString("file_state_dir"))
	if dir == "" {
		return rolesets.ForStateDir("")
	}
	return rolesets.ForStateDir(pathutil.ResolveStateDir(dir))
}

// viewRoleSets fills in the view's role sets, and blanks a pick that names none of them.
func viewRoleSets(ctx context.Context, store *rolesets.Store, view *AgentSettingsView) error {
	sets, err := store.List(ctx)
	if err != nil {
		return err
	}
	view.RoleSets = sets
	if _, ok := rolesets.Find(sets, view.Tools.AgentRoleSet); !ok {
		view.Tools.AgentRoleSet = ""
	}
	if _, ok := rolesets.Find(sets, view.Avatars.RoleSet); !ok {
		view.Avatars.RoleSet = ""
	}
	return nil
}

// configScalar reads the scalar at a dotted path of a config document, "" when it is not there.
func configScalar(data []byte, path string) string {
	if len(data) == 0 {
		return ""
	}
	doc, err := configbootstrap.LoadDocumentBytes(data)
	if err != nil {
		return ""
	}
	node, err := configbootstrap.DocumentMapping(doc)
	if err != nil {
		return ""
	}
	for _, key := range strings.Split(path, ".") {
		node = configbootstrap.FindMappingValue(node, key)
		if node == nil {
			return ""
		}
	}
	if node.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(node.Value)
}

// checkRoleSetPicks refuses a save that puts a kind of helper on a role set that is not in sets,
// or that has no roles: a pick the save makes, and a pick that held before and that the save's
// own list of sets would break (a set in use cannot be deleted or emptied). A pick the config
// already had that names nothing is left as it is: it reads as no pick.
func checkRoleSetPicks(next, previous []byte, sets, previousSets []rolesets.Set) error {
	for _, pick := range []struct{ path, kind string }{
		{rolesets.AvatarConfigKey, "the avatars"},
		{rolesets.WorkerConfigKey, "the subagents and coders"},
	} {
		id := configScalar(next, pick.path)
		if id == "" {
			continue
		}
		usable := func(list []rolesets.Set) bool {
			set, ok := rolesets.Find(list, id)
			return ok && len(set.Roles) > 0
		}
		if usable(sets) {
			continue
		}
		if id == configScalar(previous, pick.path) && !usable(previousSets) {
			continue
		}
		if set, ok := rolesets.Find(sets, id); ok && len(set.Roles) == 0 {
			return fmt.Errorf("%s: role set %q has no roles; add one, or pick another set for %s", pick.path, set.Name, pick.kind)
		}
		return fmt.Errorf("%s: there is no role set %q", pick.path, id)
	}
	return nil
}
