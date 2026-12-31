package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/namesets"
)

// Worker roles: with a role set (internal/rolesets, tools.agent_role_set) in place of a name set,
// the agent gives each spawn and coder worker a role when it starts it. The worker goes by the
// role's name, reads the role's prompt and, for a spawn worker, runs on the role's model profile
// unless the call names one. A task takes the set when it starts, as it takes a name set, and keeps
// it across an approval pause (resumeState.WorkerRoleSet), so a role's prompt and model profile are
// what they were when the task began whatever the owner changed since.

// WorkerRole is one role of a role set.
type WorkerRole struct {
	// ID is what the agent passes as `role`.
	ID string `json:"id"`
	// Name is what a worker with the role is called.
	Name string `json:"name"`
	// UseWhen is the one line the agent chooses the role by.
	UseWhen string `json:"use_when,omitempty"`
	// Prompt is added to the worker's instructions; the agent that picks the role never sees it.
	Prompt string `json:"prompt,omitempty"`
	// ModelProfile, when set, is the model profile a spawn worker runs on, or "coder:<backend>"
	// for a role whose work a coding CLI does (see CoderBackend).
	ModelProfile string `json:"model_profile,omitempty"`
	// Tools, when set, are the only tools a worker with the role may use: a spawn worker gets no
	// tool outside the list, whatever the call asks for, and a coder, whose tools are its own
	// CLI's, cannot take the role.
	Tools []string `json:"tools,omitempty"`
}

// RoleCoderPrefix starts a role's ModelProfile that names a coding CLI in place of a model profile:
// "coder:codex". It is the value the Console's profile picker gives a coding agent (Jobs keeps the
// two apart in a job's own fields; a role has the one field).
const RoleCoderPrefix = "coder:"

// RoleProfileCoder reads a role's ModelProfile as a coding agent choice. isCoder is true for any
// value that starts with "coder:" (case and outer spaces aside): such a value is never the name
// of a model profile. backend is the coding CLI it names, "" when it names none this runtime
// knows.
func RoleProfileCoder(modelProfile string) (backend string, isCoder bool) {
	value := strings.ToLower(strings.TrimSpace(modelProfile))
	if !strings.HasPrefix(value, RoleCoderPrefix) {
		return "", false
	}
	switch name := strings.TrimSpace(strings.TrimPrefix(value, RoleCoderPrefix)); name {
	case coderBackendCodex, coderBackendClaude, coderBackendAgy, coderBackendGrok, coderBackendCopilot, coderBackendMuse:
		return name, true
	}
	return "", true
}

// CoderBackend is the coding CLI the role's work goes to, "" for a role on a model profile or on
// none.
func (r WorkerRole) CoderBackend() string {
	backend, _ := RoleProfileCoder(r.ModelProfile)
	return backend
}

// SpawnRoleError refuses a sub-agent for a role whose ModelProfile names a coding agent, nil for
// any other role: the value is not a model profile, and running the sub-agent on the parent's
// model would drop the owner's choice without a word. A call that names its own model_profile is
// not asked: that choice is the call's.
func SpawnRoleError(role *WorkerRole) error {
	if role == nil {
		return nil
	}
	backend, isCoder := RoleProfileCoder(role.ModelProfile)
	if !isCoder {
		return nil
	}
	if backend == "" {
		return fmt.Errorf("the role %s is set to run on %q, which is neither a model profile nor a coding agent this runtime knows: pass model_profile to run the sub-agent on a profile, or pick another role",
			role.ID, strings.TrimSpace(role.ModelProfile))
	}
	return fmt.Errorf("the role %s runs on the coding agent %s, not on a model profile: use the coder tool with this role, or pass model_profile to run a sub-agent on that profile",
		role.ID, backend)
}

// LimitsTools reports whether the role limits its worker's tools.
func (r WorkerRole) LimitsTools() bool { return len(r.Tools) > 0 }

// AllowsTool reports whether a worker with the role may use the tool name.
func (r WorkerRole) AllowsTool(name string) bool {
	if !r.LimitsTools() {
		return true
	}
	name = strings.TrimSpace(name)
	for _, allowed := range r.Tools {
		if strings.EqualFold(allowed, name) {
			return true
		}
	}
	return false
}

// CoderRoles are the roles a coder can take: those that limit no tools.
func CoderRoles(roles []WorkerRole) []WorkerRole {
	out := make([]WorkerRole, 0, len(roles))
	for _, role := range roles {
		if !role.LimitsTools() {
			out = append(out, role)
		}
	}
	return out
}

// WorkerRoleSet is the role set a task's workers take their roles from.
type WorkerRoleSet struct {
	ID    string       `json:"id"`
	Name  string       `json:"name,omitempty"`
	Roles []WorkerRole `json:"roles"`
}

// Role is the set's role with id.
func (s *WorkerRoleSet) Role(id string) (WorkerRole, bool) {
	if s == nil {
		return WorkerRole{}, false
	}
	id = strings.TrimSpace(id)
	for _, role := range s.Roles {
		if role.ID == id {
			return role, true
		}
	}
	return WorkerRole{}, false
}

func (s *WorkerRoleSet) clone() *WorkerRoleSet {
	if s == nil || len(s.Roles) == 0 {
		return nil
	}
	out := *s
	out.Roles = make([]WorkerRole, len(s.Roles))
	for i, role := range s.Roles {
		role.Tools = append([]string(nil), role.Tools...)
		out.Roles[i] = role
	}
	return &out
}

// RoleList is what the agent is told of a set's roles: each one's id, name and "use when" line,
// and the tools it is limited to, never its prompt.
func RoleList(roles []WorkerRole) string {
	parts := make([]string, 0, len(roles))
	for _, role := range roles {
		line := fmt.Sprintf("%s (%s)", role.ID, role.Name)
		if use := strings.TrimSpace(role.UseWhen); use != "" {
			line += ": " + use
		}
		if role.LimitsTools() {
			line += " [only these tools: " + strings.Join(role.Tools, ", ") + "]"
		}
		if backend := role.CoderBackend(); backend != "" {
			line += " [runs on the coding agent " + backend + "]"
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, "; ")
}

// RoleParamSchema is the `role` parameter of a tool that starts a helper, for roles.
func RoleParamSchema(helper string, roles []WorkerRole) map[string]any {
	ids := make([]string, 0, len(roles))
	for _, role := range roles {
		ids = append(ids, role.ID)
	}
	return map[string]any{
		"type":        "string",
		"enum":        ids,
		"description": fmt.Sprintf("Required. The role %s takes, chosen by what the work needs; it goes by the role's name and follows the role's own instructions. Roles: %s.", helper, RoleList(roles)),
	}
}

// PickRole reads the `role` a call gives and finds it in roles. A call without one, or with one the
// set does not have, fails, and the error lists the roles.
func PickRole(params map[string]any, roles []WorkerRole) (WorkerRole, error) {
	id, _ := params["role"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		return WorkerRole{}, fmt.Errorf("missing required param: role. Pick one of the roles: %s", RoleList(roles))
	}
	for _, role := range roles {
		if role.ID == id {
			return role, nil
		}
	}
	// A name given for an ID is still clear enough.
	for _, role := range roles {
		if strings.EqualFold(role.ID, id) || strings.EqualFold(role.Name, id) {
			return role, nil
		}
	}
	return WorkerRole{}, fmt.Errorf("unknown role %q. Pick one of the roles: %s", id, RoleList(roles))
}

// RolePromptBlock is a role's prompt as a block of its helper's system prompt; empty for a role
// without a prompt.
func RolePromptBlock(name, prompt string) PromptBlock {
	name, prompt = strings.TrimSpace(name), strings.TrimSpace(prompt)
	if prompt == "" {
		return PromptBlock{}
	}
	return PromptBlock{Content: fmt.Sprintf("## Your role: %s\n\nYour owner gave this role these instructions. Follow them in this work:\n\n%s", name, prompt)}
}

// RoleTaskText puts a role's prompt ahead of the task text a coding CLI is given: the CLI's system
// prompt is its own, so the task is where the role's instructions can go. A role without a prompt
// leaves the task as it is.
func RoleTaskText(name, prompt, task string) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return task
	}
	return fmt.Sprintf("Your role: %s\n%s\n\nTask:\n%s", strings.TrimSpace(name), prompt, task)
}

// workerRolesFromContext is the role set of the task the context runs in, nil for a task on a
// name set.
func workerRolesFromContext(ctx context.Context) *WorkerRoleSet {
	if ctx == nil {
		return nil
	}
	scope, ok := ctx.Value(workerScopeKey{}).(*workerScope)
	if !ok {
		return nil
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	return scope.roleSet
}

// workerRoleForCall is the role a spawn or coder call takes: nil in a task on a name set (a `role`
// given there is ignored), and required in a task on a role set.
func workerRoleForCall(ctx context.Context, params map[string]any) (*WorkerRole, error) {
	set := workerRolesFromContext(ctx)
	if set == nil {
		return nil, nil
	}
	role, err := PickRole(params, set.Roles)
	if err != nil {
		return nil, err
	}
	return &role, nil
}

// withWorkerScopeRoles is withWorkerScope for a task whose workers take roles from roles (nil for
// a task on a name set). A nested run keeps the scope, and so the roles, of its task.
func withWorkerScopeRoles(ctx context.Context, nameSet string, roles *WorkerRoleSet) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Value(workerScopeKey{}).(*workerScope); ok {
		return ctx
	}
	scope := newWorkerScope(newWorkerSeed(), nameSet)
	scope.roleSet = roles.clone()
	return context.WithValue(ctx, workerScopeKey{}, scope)
}

// withResumedWorkerRoles gives a resumed run's scope the role set its task had at the pause (nil
// for a task that was on a name set), whatever the preference is now.
func withResumedWorkerRoles(ctx context.Context, roles *WorkerRoleSet) context.Context {
	scope, ok := ctx.Value(workerScopeKey{}).(*workerScope)
	if !ok {
		return ctx
	}
	scope.mu.Lock()
	if len(scope.calls) == 0 {
		scope.roleSet = roles.clone()
	}
	scope.mu.Unlock()
	return ctx
}

// allocateToolWorker names the worker of a spawn or coder call. In a task on a name set that is
// allocateWorker. In a task on a role set the worker takes the role the call gives and goes by its
// name: "Builder", and "Builder-2" for a second one while the first still works. A call without a
// role the set has gets no worker (the tool refuses it). release frees the name when the call ends.
func allocateToolWorker(ctx context.Context, key string, params map[string]any) (worker *workerState, release func()) {
	release = func() {}
	scope := ctx.Value(workerScopeKey{}).(*workerScope)
	scope.mu.Lock()
	roles := scope.roleSet
	scope.mu.Unlock()
	if roles == nil {
		return allocateWorker(ctx, key), release
	}
	role, err := PickRole(params, roles.Roles)
	if err != nil {
		return nil, release
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if worker := scope.calls[key]; worker != nil {
		return worker, release
	}
	n := scope.next
	scope.next++
	if scope.roleBusy == nil {
		scope.roleBusy = map[string]map[int]bool{}
	}
	busy := scope.roleBusy[role.ID]
	if busy == nil {
		busy = map[int]bool{}
		scope.roleBusy[role.ID] = busy
	}
	ordinal := 1
	for busy[ordinal] {
		ordinal++
	}
	busy[ordinal] = true
	profileImageIndex := scope.profileImages[n%len(scope.profileImages)]
	worker = &workerState{metadata: WorkerMetadata{
		ID:                fmt.Sprintf("worker-%d", n+1),
		Name:              RoleHelperName(role.Name, ordinal),
		RoleSet:           roles.ID,
		Role:              role.ID,
		ProfileImageIndex: &profileImageIndex,
	}}
	scope.calls[key] = worker
	return worker, func() {
		scope.mu.Lock()
		delete(busy, ordinal)
		scope.mu.Unlock()
	}
}

// RoleHelperName is what the ordinal-th helper with a role at one time is called
// (namesets.RoleHelperName).
func RoleHelperName(name string, ordinal int) string {
	return namesets.RoleHelperName(name, ordinal)
}

// resolveCoderWorkerBackend returns the coding CLI backend ("codex", "claude", "agy", "grok",
// "copilot", "muse") a `coder` tool call targets: the explicit `coder` parameter when given, else the
// worker role's coding agent ("coder:<backend>"). Empty for non-coder tools or unrecognized backends.
func resolveCoderWorkerBackend(ctx context.Context, toolName string, params map[string]any) string {
	if strings.TrimSpace(toolName) != "coder" {
		return ""
	}
	if raw, _ := params["coder"].(string); strings.TrimSpace(raw) != "" {
		switch b := strings.ToLower(strings.TrimSpace(raw)); b {
		case coderBackendCodex, coderBackendClaude, coderBackendAgy, coderBackendGrok, coderBackendCopilot, coderBackendMuse:
			return b
		default:
			return ""
		}
	}
	role, err := workerRoleForCall(ctx, params)
	if err != nil || role == nil {
		return ""
	}
	return role.CoderBackend()
}
