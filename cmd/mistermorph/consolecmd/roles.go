package consolecmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

// Roles in the Console runtime (internal/rolesets). With the avatars on a role set
// (avatars.role_set), each new topic's avatar takes a role: the one work_thread gives a thread,
// or the set's first for a topic anything else starts. The avatar goes by the role's name, every
// task in its topic reads the role's prompt, and a work thread's tasks run on the role's model
// profile unless the task names one.

// avatarRoleSet is the role set the avatars are on in reader's config, as the topic store takes
// it; nil while they are on a name set.
func avatarRoleSet(reader rolesets.Reader) *taskdomain.AvatarRoleSet {
	set := rolesets.PickFrom(reader, rolesets.AvatarConfigKey).Set()
	if set == nil {
		return nil
	}
	out := &taskdomain.AvatarRoleSet{ID: set.ID, Roles: make([]taskdomain.AvatarRole, 0, len(set.Roles))}
	for _, role := range set.Roles {
		out.Roles = append(out.Roles, taskdomain.AvatarRole{ID: role.ID, Name: role.Name})
	}
	return out
}

// threadRoles is the roles work_thread offers an eligible run: the avatars' role set, nil without one.
func threadRoles(generation *consoleLocalRuntimeGeneration) *agent.WorkerRoleSet {
	if generation == nil || generation.reader == nil {
		return nil
	}
	return rolesets.ToWorkerRoles(rolesets.PickFrom(generation.reader, rolesets.AvatarConfigKey).Set())
}

func pluginsEnabledString(generation *consoleLocalRuntimeGeneration) string {
	if generation == nil || generation.reader == nil {
		return ""
	}
	return generation.reader.GetString("plugins.enabled")
}

// topicRole is the role of the avatar at work in a topic, as its set has it now, and the name the
// avatar goes by. ok is false for an avatar with a name from a name set, and for a role whose set
// or whose own entry the owner has since deleted: the avatar keeps its name, and nothing more.
func (r *consoleLocalRuntime) topicRole(generation *consoleLocalRuntimeGeneration, topicID string) (role rolesets.Role, name string, ok bool) {
	if r == nil || r.store == nil || generation == nil || strings.TrimSpace(topicID) == "" {
		return rolesets.Role{}, "", false
	}
	topic, found := r.store.GetTopic(topicID)
	if !found || topic == nil || topic.Avatar == nil || !topic.Avatar.HasRole() {
		return rolesets.Role{}, "", false
	}
	setID := strings.TrimSpace(topic.Avatar.RoleSet)
	roleID := strings.TrimSpace(topic.Avatar.Role)
	if setID != "" && roleID != "" {
		resolved, found, err := rolesets.ResolveQualifiedRole(context.Background(), generation.paths.StateDir, pluginsEnabledString(generation), setID+"/"+roleID)
		if err != nil || !found || resolved == nil {
			return rolesets.Role{}, "", false
		}
		return *resolved, strings.TrimSpace(topic.Avatar.Name), true
	}
	if strings.HasPrefix(setID, plugins.RoleSetIDPrefix) && strings.EqualFold(strings.TrimSpace(pluginsEnabledString(generation)), "false") {
		return rolesets.Role{}, "", false
	}
	set, found, err := rolesets.ForStateDir(generation.paths.StateDir).Get(context.Background(), setID)
	if err != nil || !found {
		return rolesets.Role{}, "", false
	}
	role, found = set.Role(roleID)
	if !found {
		return rolesets.Role{}, "", false
	}
	return role, strings.TrimSpace(topic.Avatar.Name), true
}

// topicExplicitRole is topicRole only for topics started with an explicit role assignment
// (TopicAvatar.RoleGiven), excluding unassigned topics whose avatar took the global set's first
// role by default. Only an explicitly assigned role restricts a topic's tool allowlist.
func (r *consoleLocalRuntime) topicExplicitRole(generation *consoleLocalRuntimeGeneration, topicID string) (role rolesets.Role, name string, ok bool) {
	if r == nil || r.store == nil || generation == nil || strings.TrimSpace(topicID) == "" {
		return rolesets.Role{}, "", false
	}
	topic, found := r.store.GetTopic(topicID)
	if !found || topic == nil || topic.Avatar == nil || !topic.Avatar.HasRole() || !topic.Avatar.RoleGiven {
		return rolesets.Role{}, "", false
	}
	return r.topicRole(generation, topicID)
}

// topicRolePromptBlock is the prompt of the role of the topic's avatar, for every task in the
// topic; empty without a role or a prompt.
func (r *consoleLocalRuntime) topicRolePromptBlock(generation *consoleLocalRuntimeGeneration, topicID string) agent.PromptBlock {
	role, name, ok := r.topicRole(generation, topicID)
	if !ok {
		return agent.PromptBlock{}
	}
	return agent.RolePromptBlock(name, role.Prompt)
}

// directCoderRoleTask is the task text a direct coder topic's CLI is given: the prompt of the role
// chosen for the topic goes ahead of it, for every task in the topic, as the coder tool does for a
// sub-agent's role (agent.RoleTaskText). The text is left as it is for a topic nobody chose a role
// for, for a role without a prompt, and for a task that starts with "/": that is a command for the
// CLI, which reads it only at the start of the text.
func (r *consoleLocalRuntime) directCoderRoleTask(generation *consoleLocalRuntimeGeneration, topicID string, coder daemonruntime.TopicCoder, taskText string) string {
	if !coder.RoleGiven || strings.HasPrefix(taskText, "/") {
		return taskText
	}
	role, name, ok := r.topicRole(generation, topicID)
	if !ok {
		return taskText
	}
	return agent.RoleTaskText(name, role.Prompt, taskText)
}

// validateThreadModelProfile checks that profile exists in generation's config and can run a
// text-capable agent loop, returning an error listing usable profiles otherwise.
func validateThreadModelProfile(generation *consoleLocalRuntimeGeneration, profile string) error {
	profile = strings.TrimSpace(profile)
	if profile == "" {
		return nil
	}
	if generation == nil {
		return fmt.Errorf("model_profile selection is unavailable")
	}
	if generation.commonDeps.LLMValues != nil {
		values, err := generation.commonDeps.LLMValues()
		if err != nil {
			return err
		}
		return llmutil.ValidateAgentProfile(values, profile)
	}
	if generation.commonDeps.ResolveLLMRouteWithProfile == nil {
		return fmt.Errorf("model_profile selection is unavailable")
	}
	route, err := generation.commonDeps.ResolveLLMRouteWithProfile(llmutil.RoutePurposeMainLoop, profile)
	if err != nil {
		return fmt.Errorf("model_profile %q: %w", profile, err)
	}
	if !llmutil.HasAbility(route.Values.Abilities, llmutil.AbilityText) {
		return fmt.Errorf("model_profile %q: profile %q does not have the text ability (abilities: %s)", profile, profile, strings.Join(route.Values.Abilities, ", "))
	}
	if route.ClientConfig.EvaluateOnly {
		return fmt.Errorf("model_profile %q: profile %q answers only Evaluate requests, not agent chat", profile, profile)
	}
	return nil
}

// threadAssignedModelProfile is the model profile assigned to a work thread or orchestrated topic
// when it was started, when the config still has it as a usable text-capable profile. If the stored
// profile is no longer available or cannot do text, it logs a warning and returns "".
func (r *consoleLocalRuntime) threadAssignedModelProfile(generation *consoleLocalRuntimeGeneration, topicID string) string {
	if r == nil || r.store == nil || generation == nil || daemonruntime.IsReservedTopicID(topicID) {
		return ""
	}
	topic, ok := r.store.GetTopic(topicID)
	if !ok || topic == nil || topic.Coder != nil {
		return ""
	}
	profile := strings.TrimSpace(topic.ModelProfile)
	if profile == "" {
		return ""
	}
	if err := validateThreadModelProfile(generation, profile); err != nil {
		if logger := generation.logger; logger != nil {
			logger.Warn("console_thread_model_profile_unavailable", "topic_id", topicID, "model_profile", profile, "error", err.Error())
		}
		return ""
	}
	return profile
}

// threadModelProfile is the model profile a work thread's task runs on when it names none: the
// thread's assigned profile when still usable, else its avatar's role's. Topics that are not work
// threads keep the model their own trigger gives them (the composer's choice, a job's profile,
// the heartbeat's route).
func (r *consoleLocalRuntime) threadModelProfile(generation *consoleLocalRuntimeGeneration, topicID string) string {
	if profile := r.threadAssignedModelProfile(generation, topicID); profile != "" {
		return profile
	}
	return r.threadRoleModelProfile(generation, topicID)
}

// threadRoleModelProfile is the model profile a work thread's task runs on when it names none: its
// avatar's role's, when the config still has that profile and it can do text. Topics that are not
// work threads keep the model their own trigger gives them (the composer's choice, a job's
// profile, the heartbeat's route).
func (r *consoleLocalRuntime) threadRoleModelProfile(generation *consoleLocalRuntimeGeneration, topicID string) string {
	if r == nil || r.store == nil || !r.store.TopicIsWorkThread(topicID) {
		return ""
	}
	role, _, ok := r.topicRole(generation, topicID)
	if !ok {
		return ""
	}
	profile, unavailable := usableRoleModelProfile(generation, role)
	if unavailable != "" {
		if logger := generation.logger; logger != nil {
			logger.Warn("console_thread_role_model_profile_unavailable", "topic_id", topicID, "role", role.ID, "model_profile", unavailable)
		}
	}
	return profile
}

// usableRoleModelProfile is the model profile role runs a work thread on: the one it names, when
// the config has it and it can do text. unavailable is the profile the role names when the config
// cannot run it; a role that names none, or names a coding agent, has neither.
func usableRoleModelProfile(generation *consoleLocalRuntimeGeneration, role rolesets.Role) (profile, unavailable string) {
	profile = strings.TrimSpace(role.ModelProfile)
	if profile == "" || generation == nil || generation.commonDeps.ResolveLLMRouteWithProfile == nil {
		return "", ""
	}
	// A role on a coding agent names no model profile (work_thread starts its threads as direct
	// coder threads): the value is never resolved as one.
	if _, isCoder := agent.RoleProfileCoder(profile); isCoder {
		return "", ""
	}
	route, err := generation.commonDeps.ResolveLLMRouteWithProfile(llmutil.RoutePurposeMainLoop, profile)
	if err != nil || !llmutil.HasAbility(route.Values.Abilities, llmutil.AbilityText) {
		return "", profile
	}
	return profile, ""
}

// newThreadRoleModelProfile is usableRoleModelProfile for the role a new work thread is asked to
// take (an ID in the avatars' role set), before the thread's topic exists.
func newThreadRoleModelProfile(generation *consoleLocalRuntimeGeneration, roleID string) (role rolesets.Role, profile, unavailable string) {
	roleID = strings.TrimSpace(roleID)
	if roleID == "" || generation == nil || generation.reader == nil {
		return rolesets.Role{}, "", ""
	}
	set := rolesets.PickFrom(generation.reader, rolesets.AvatarConfigKey).Set()
	if set == nil {
		return rolesets.Role{}, "", ""
	}
	role, ok := set.Role(roleID)
	if !ok {
		return rolesets.Role{}, "", ""
	}
	profile, unavailable = usableRoleModelProfile(generation, role)
	return role, profile, unavailable
}

// originTopicModelProfile is the model profile stored with a work thread's origin topic, empty
// when it has none.
func (r *consoleLocalRuntime) originTopicModelProfile(originTopicID string) string {
	originTopicID = strings.TrimSpace(originTopicID)
	if r == nil || r.store == nil || originTopicID == "" {
		return ""
	}
	topic, ok := r.store.GetTopic(originTopicID)
	if !ok || topic == nil || topic.DeletedAt != nil || topic.Coder != nil {
		return ""
	}
	return strings.TrimSpace(topic.ModelProfile)
}

// inheritedThreadModelProfile is the model profile a new model-backed work thread takes from where
// it was started, when neither the call nor the thread's role names a usable one: the profile the
// calling run was submitted with (runProfile; the composer's choice for that turn), else the one
// stored with the origin topic. A profile the config can no longer run as a text agent is not
// inherited: it is logged, and the thread runs on the default route.
func (r *consoleLocalRuntime) inheritedThreadModelProfile(generation *consoleLocalRuntimeGeneration, originTopicID, runProfile string) string {
	profile := strings.TrimSpace(runProfile)
	if profile == "" {
		profile = r.originTopicModelProfile(originTopicID)
	}
	if profile == "" {
		return ""
	}
	if err := validateThreadModelProfile(generation, profile); err != nil {
		if generation != nil && generation.logger != nil {
			generation.logger.Warn("console_thread_inherited_model_profile_unavailable", "origin_topic_id", strings.TrimSpace(originTopicID), "model_profile", profile, "error", err.Error())
		}
		return ""
	}
	return profile
}

type resolvedTopicCreationRole struct {
	SetID        string
	Role         rolesets.Role
	AvatarRole   *taskdomain.AvatarRole
	Coder        string
	ModelProfile string
}

// resolveExplicitTopicRole resolves a caller-specified role (either qualified "<set>/<role>" such
// as "plugin:showcase/inspector", or an unqualified role ID in the active avatars.role_set) for
// topic creation. Unknown, malformed, or disabled-plugin references return daemonruntime.BadRequest
// and never silently fall back to the global role set's first role.
func resolveExplicitTopicRole(ctx context.Context, generation *consoleLocalRuntimeGeneration, rawRole, explicitCoder, explicitModelProfile string) (resolvedTopicCreationRole, error) {
	rawRole = strings.TrimSpace(rawRole)
	explicitCoder = strings.ToLower(strings.TrimSpace(explicitCoder))
	explicitModelProfile = strings.TrimSpace(explicitModelProfile)
	if explicitCoder != "" && explicitModelProfile != "" {
		return resolvedTopicCreationRole{}, daemonruntime.BadRequest("model_profile cannot be combined with coder; the coding CLI runs its own model")
	}
	if explicitCoder != "" {
		normalized, ok := taskdomain.ValidTopicCoderBackend(explicitCoder)
		if !ok {
			return resolvedTopicCreationRole{}, daemonruntime.BadRequest(fmt.Sprintf("unsupported coder backend %q", explicitCoder))
		}
		explicitCoder = normalized
	}
	if explicitModelProfile != "" {
		if err := validateThreadModelProfile(generation, explicitModelProfile); err != nil {
			return resolvedTopicCreationRole{}, daemonruntime.BadRequest(err.Error())
		}
	}
	if rawRole == "" {
		return resolvedTopicCreationRole{
			Coder:        explicitCoder,
			ModelProfile: explicitModelProfile,
		}, nil
	}
	if generation == nil {
		return resolvedTopicCreationRole{}, fmt.Errorf("console runtime generation is not initialized")
	}

	var (
		setID string
		role  rolesets.Role
	)
	if strings.Contains(rawRole, "/") || strings.HasPrefix(rawRole, plugins.RoleSetIDPrefix) {
		var err error
		setID, role, err = rolesets.RequireQualifiedRole(ctx, generation.paths.StateDir, pluginsEnabledString(generation), rawRole)
		if err != nil {
			return resolvedTopicCreationRole{}, daemonruntime.BadRequest(err.Error())
		}
	} else {
		set := rolesets.PickFrom(generation.reader, rolesets.AvatarConfigKey).Set()
		if set == nil {
			return resolvedTopicCreationRole{}, daemonruntime.BadRequest(fmt.Sprintf("unknown role %q: no global avatars.role_set is active (pass a qualified role <set>/<role>)", rawRole))
		}
		found, ok := set.Role(rawRole)
		if !ok {
			return resolvedTopicCreationRole{}, daemonruntime.BadRequest(fmt.Sprintf("role %q not found in role set %q", rawRole, set.ID))
		}
		setID = set.ID
		role = found
	}

	effectiveCoder := explicitCoder
	effectiveProfile := explicitModelProfile
	if effectiveCoder == "" && effectiveProfile == "" {
		if backend, isCoder := agent.RoleProfileCoder(role.ModelProfile); isCoder {
			if backend == "" {
				return resolvedTopicCreationRole{}, daemonruntime.BadRequest(fmt.Sprintf("role %q is set to run on %q, which is not a supported coder backend", rawRole, strings.TrimSpace(role.ModelProfile)))
			}
			effectiveCoder = backend
		} else if roleProfile := strings.TrimSpace(role.ModelProfile); roleProfile != "" {
			if err := validateThreadModelProfile(generation, roleProfile); err != nil {
				return resolvedTopicCreationRole{}, daemonruntime.BadRequest(fmt.Sprintf("role %q: %s", rawRole, err.Error()))
			}
			effectiveProfile = roleProfile
		}
	}
	// Invariant: a role's tool allowlist is never silently dropped on any execution path.
	// A direct coding CLI runs its own tools, which cannot be restricted to role.Tools.
	if effectiveCoder != "" && rolesets.ToWorkerRole(role).LimitsTools() {
		return resolvedTopicCreationRole{}, daemonruntime.BadRequest(fmt.Sprintf(
			"the role %s may only use these tools: %s. A coding CLI has its own tools, which cannot be limited, so a coder cannot take this role",
			rawRole, strings.Join(role.Tools, ", "),
		))
	}

	return resolvedTopicCreationRole{
		SetID:        setID,
		Role:         role,
		AvatarRole:   &taskdomain.AvatarRole{ID: role.ID, Name: role.Name},
		Coder:        effectiveCoder,
		ModelProfile: effectiveProfile,
	}, nil
}
