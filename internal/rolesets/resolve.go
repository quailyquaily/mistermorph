package rolesets

import (
	"context"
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
