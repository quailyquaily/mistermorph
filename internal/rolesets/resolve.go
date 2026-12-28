package rolesets

import (
	"context"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// The config keys that put a kind of helper on a role set. A key that is not empty is used in
// place of the kind's name set (avatars.name_set, tools.agent_name_set), whose key keeps its value
// for when the owner goes back to names.
const (
	AvatarConfigKey = "avatars.role_set"
	WorkerConfigKey = "tools.agent_role_set"
)

// Reader is the config a pick is read from.
type Reader interface {
	GetString(string) string
}

// Pick names the role set a kind of helper is on: the ID a config key holds, and the state folder
// whose agent.db has the owner's sets.
type Pick struct {
	ID       string
	StateDir string
}

// PickFrom reads the pick key holds in r. A nil reader, or an empty key, picks nothing.
func PickFrom(r Reader, key string) Pick {
	if r == nil {
		return Pick{}
	}
	id := strings.TrimSpace(r.GetString(key))
	if id == "" {
		return Pick{}
	}
	// With plugins switched off (plugins.enabled: false) a plugin's set is not there to pick.
	if strings.HasPrefix(id, plugins.RoleSetIDPrefix) && strings.EqualFold(strings.TrimSpace(r.GetString("plugins.enabled")), "false") {
		return Pick{}
	}
	return Pick{ID: id, StateDir: pathutil.ResolveStateDir(r.GetString("file_state_dir"))}
}

// Set is the picked set as it is now, or nil: for no pick, an ID that names no set (it reads as
// empty), a set without roles (nobody could be given one), or a store that cannot be read.
func (p Pick) Set() *Set {
	if p.ID == "" {
		return nil
	}
	set, ok, err := ForStateDir(p.StateDir).Get(context.Background(), p.ID)
	if err != nil || !ok || len(set.Roles) == 0 {
		return nil
	}
	return &set
}

// WorkerRoles is agent.EngineToolsConfig.WorkerRoles for the config in r: the role set the
// subagents and coders are on (tools.agent_role_set), read from the store each time it is asked
// for, so an edit the owner saves reaches the next task. nil when the key is empty.
func WorkerRoles(r Reader) func() *agent.WorkerRoleSet {
	pick := PickFrom(r, WorkerConfigKey)
	if pick.ID == "" {
		return nil
	}
	return func() *agent.WorkerRoleSet { return ToWorkerRoles(pick.Set()) }
}

// ToWorkerRoles is set as the engine takes it, nil for nil.
func ToWorkerRoles(set *Set) *agent.WorkerRoleSet {
	if set == nil || len(set.Roles) == 0 {
		return nil
	}
	out := &agent.WorkerRoleSet{ID: set.ID, Name: set.Name, Roles: make([]agent.WorkerRole, 0, len(set.Roles))}
	for _, role := range set.Roles {
		out.Roles = append(out.Roles, ToWorkerRole(role))
	}
	return out
}

// ToWorkerRole is role as the engine takes it.
func ToWorkerRole(role Role) agent.WorkerRole {
	return agent.WorkerRole{ID: role.ID, Name: role.Name, UseWhen: role.UseWhen, Prompt: role.Prompt, ModelProfile: role.ModelProfile, Tools: append([]string(nil), role.Tools...)}
}

// ParseQualifiedRoleRef parses "<set_id>/<role_id>" (such as "plugin:showcase/inspector" or
// "engineering/builder"). It rejects empty, multi-slash, whitespace-containing, or invalid IDs.
func ParseQualifiedRoleRef(ref string) (setID, roleID string, err error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", "", fmt.Errorf("invalid qualified role %q: expected <set_id>/<role_id>", ref)
	}
	setID, roleID, ok := strings.Cut(trimmed, "/")
	if !ok || setID == "" || roleID == "" || strings.Contains(roleID, "/") {
		return "", "", fmt.Errorf("invalid qualified role %q: expected <set_id>/<role_id>", ref)
	}
	if !ValidID(roleID) {
		return "", "", fmt.Errorf("invalid role id %q in %q", roleID, ref)
	}
	if pluginName, isPlugin := strings.CutPrefix(setID, plugins.RoleSetIDPrefix); isPlugin {
		if !plugins.ValidName(pluginName) {
			return "", "", fmt.Errorf("invalid plugin name %q in %q", pluginName, ref)
		}
		return setID, roleID, nil
	}
	if !ValidID(setID) {
		return "", "", fmt.Errorf("invalid role set id %q in %q", setID, ref)
	}
	return setID, roleID, nil
}

// ResolveQualifiedRole looks up "<set_id>/<role_id>" across built-in templates, owner sets in
// stateDir, and installed enabled plugin role sets ("plugin:<plugin>/<role>"). When set_id begins
// with "plugin:", it verifies that pluginsEnabled is not "false" and that <plugin> is currently
// installed and enabled. Malformed references return a non-nil error; missing or disabled sets/roles
// return (nil, false, nil).
func ResolveQualifiedRole(ctx context.Context, stateDir, pluginsEnabled, ref string) (*Role, bool, error) {
	setID, roleID, err := ParseQualifiedRoleRef(ref)
	if err != nil {
		return nil, false, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	resolvedDir := pathutil.ResolveStateDir(stateDir)
	if pluginName, isPlugin := strings.CutPrefix(setID, plugins.RoleSetIDPrefix); isPlugin {
		if strings.EqualFold(strings.TrimSpace(pluginsEnabled), "false") {
			return nil, false, nil
		}
		if strings.TrimSpace(resolvedDir) == "" {
			return nil, false, nil
		}
		store := plugins.NewStore(resolvedDir)
		records, err := store.List()
		if err != nil {
			return nil, false, err
		}
		for _, rec := range records {
			if rec.Name != pluginName {
				continue
			}
			if !rec.Enabled {
				return nil, false, nil
			}
			loaded, err := store.Load(rec)
			if err != nil {
				return nil, false, err
			}
			for _, ag := range loaded.Agents {
				if ag.ID == roleID {
					role := Role{
						ID:           ag.ID,
						Name:         ag.Name,
						UseWhen:      ag.Description,
						Prompt:       ag.Prompt,
						ModelProfile: ag.ModelProfile,
						Tools:        append([]string(nil), ag.Tools...),
					}
					return &role, true, nil
				}
			}
			return nil, false, nil
		}
		return nil, false, nil
	}

	set, ok, err := ForStateDir(resolvedDir).Get(ctx, setID)
	if err != nil {
		return nil, false, err
	}
	if !ok || IsPluginSet(set) {
		return nil, false, nil
	}
	role, ok := set.Role(roleID)
	if !ok {
		return nil, false, nil
	}
	cp := role
	cp.Tools = append([]string(nil), role.Tools...)
	return &cp, true, nil
}

// RequireQualifiedRole resolves ref via ResolveQualifiedRole and returns a descriptive error when
// the reference is malformed, plugins are disabled, the plugin or role set is missing/disabled, or
// the role does not exist.
func RequireQualifiedRole(ctx context.Context, stateDir, pluginsEnabled, ref string) (string, Role, error) {
	setID, roleID, err := ParseQualifiedRoleRef(ref)
	if err != nil {
		return "", Role{}, err
	}
	if pluginName, isPlugin := strings.CutPrefix(setID, plugins.RoleSetIDPrefix); isPlugin {
		if strings.EqualFold(strings.TrimSpace(pluginsEnabled), "false") {
			return "", Role{}, fmt.Errorf("role %q is unavailable because plugins are disabled", strings.TrimSpace(ref))
		}
		role, ok, err := ResolveQualifiedRole(ctx, stateDir, pluginsEnabled, ref)
		if err != nil {
			return "", Role{}, err
		}
		if !ok || role == nil {
			return "", Role{}, fmt.Errorf("role %q not found (plugin %q is missing, disabled, or defines no role %q)", strings.TrimSpace(ref), pluginName, roleID)
		}
		return setID, *role, nil
	}
	role, ok, err := ResolveQualifiedRole(ctx, stateDir, pluginsEnabled, ref)
	if err != nil {
		return "", Role{}, err
	}
	if !ok || role == nil {
		return "", Role{}, fmt.Errorf("role %q not found in role set %q", roleID, setID)
	}
	return setID, *role, nil
}
