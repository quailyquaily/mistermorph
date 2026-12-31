package consolecmd

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/ownertools"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/rolesets"
	"github.com/quailyquaily/mistermorph/internal/workspace"
	"github.com/quailyquaily/mistermorph/tools"
)

// consoleOwnerChatRun reports whether a Console task is the owner's own chat run: sent from the
// Console chat (or chat), in one of the owner's topics. Only such runs get the tools that reach
// other topics and workspaces (internal/ownertools). TODO items' runs, the Awareness topic, what
// an Agent Link agent sends and wake-ups do not, nor do the subtasks of any run.
func consoleOwnerChatRun(job consoleLocalTaskJob) bool {
	if !consoleAsksUser(job.Trigger) || !job.WakeSignal.IsZero() {
		return false
	}
	topicID := strings.TrimSpace(job.TopicID)
	switch {
	case daemonruntime.IsCronTopicID(topicID), daemonruntime.IsAgentLinkTopicID(topicID):
		return false
	case topicID == daemonruntime.ConsoleAwarenessTopicID:
		return false
	}
	return true
}

// consoleWorkThreadEligible reports whether a Console owner chat run may use work_thread:
// Solo's runs, and runs in ordinary owner topics that are not themselves work threads.
func (r *consoleLocalRuntime) consoleWorkThreadEligible(job consoleLocalTaskJob) bool {
	if !consoleOwnerChatRun(job) {
		return false
	}
	topicID := strings.TrimSpace(job.TopicID)
	if daemonruntime.IsSoloTopicID(topicID) {
		return true
	}
	if topicID == "" || r == nil || r.store == nil {
		return false
	}
	if topicID == daemonruntime.ConsoleDefaultTopicID {
		return !r.store.TopicIsWorkThread(topicID)
	}
	topic, ok := r.store.GetTopic(topicID)
	return ok && topic != nil && topic.DeletedAt == nil && strings.TrimSpace(topic.StartedFrom) == ""
}

// ownerTools builds workspace_list, workspace_use, topic_search and topic_read for one owner chat
// run, bound to its task ID and its workspace switch.
func (r *consoleLocalRuntime) ownerTools(generation *consoleLocalRuntimeGeneration, job consoleLocalTaskJob, sw *pathroots.WorkspaceSwitch) []tools.Tool {
	if r == nil || generation == nil || sw == nil {
		return nil
	}
	return ownertools.New(r.ownerToolDeps(generation, job, sw))
}

// ownerToolDeps is what the owner tools of one run use.
func (r *consoleLocalRuntime) ownerToolDeps(generation *consoleLocalRuntimeGeneration, job consoleLocalTaskJob, sw *pathroots.WorkspaceSwitch) ownertools.Deps {
	deps := r.knownWorkspaceDeps(generation)
	deps.RunID = job.TaskID
	deps.CallerTopicID = strings.TrimSpace(job.TopicID)
	deps.TopicWorkspace = func(ctx context.Context, topicID string) (string, string, error) {
		res, err := r.workspaceForTopic(ctx, topicID, deps.DefaultWorkspaceDir)
		return res.WorkspaceDir, res.Source, err
	}
	deps.Switch = sw
	deps.UserText = job.Task
	deps.ThreadRoles = func() *agent.WorkerRoleSet { return threadRoles(generation) }
	deps.CheckThreadModelProfile = func(profile string) error { return validateThreadModelProfile(generation, profile) }
	deps.ResolveQualifiedRole = func(ctx context.Context, ref string) (string, agent.WorkerRole, error) {
		setID, role, err := rolesets.RequireQualifiedRole(ctx, generation.paths.StateDir, pluginsEnabledString(generation), ref)
		if err != nil {
			return "", agent.WorkerRole{}, err
		}
		return setID, rolesets.ToWorkerRole(role), nil
	}
	return deps
}

// knownWorkspaceDeps is what gathers the workspaces the runtime knows, for its runs' tools and for
// the Console's list of them, of no run.
func (r *consoleLocalRuntime) knownWorkspaceDeps(generation *consoleLocalRuntimeGeneration) ownertools.Deps {
	deps := ownertools.Deps{
		Workspaces: r.currentWorkspaceStore(),
		StateDir:   r.runtimePaths.StateDir,
		HomeDir:    workspace.HostHomeDir(),
	}
	if generation != nil {
		deps.StateDir = generation.paths.StateDir
		if generation.reader != nil {
			deps.DefaultWorkspaceDir = strings.TrimSpace(generation.reader.GetString("workspace_dir"))
			deps.DenyPaths = generation.reader.GetStringSlice("tools.read_file.deny_paths")
		}
	}
	if r.store != nil {
		deps.Topics = r.store
	}
	return deps
}

// ownerToolsPromptBlock tells an owner chat run when to reach past its own topic and workspace.
// It is identical across Solo, ordinary owner topics, and work threads so they share one cached
// system prompt prefix.
func ownerToolsPromptBlock() agent.PromptBlock {
	content := "## Other Topics and Workspaces\n\n" +
		"This is the owner's own Console chat. When the user refers to another conversation or to earlier work you cannot see here, find it with topic_search and read it with topic_read. " +
		"When the task needs another project folder, see the known ones with workspace_list and switch this task to one with workspace_use: your file and shell tools then work there for the rest of the task, and the topic's attached workspace does not change. " +
		"When work has a goal of its own that needs a project folder or will take more than a short while (or the user asks for work \"in an avatar\"), start a work thread with work_thread (available in Solo and ordinary topics, not inside a work thread): it runs in the background in its own topic (with workspace_dir when the work belongs to a project folder, or omitting workspace_dir when it does not) while this topic stays free, and its card and summary arrive here. " +
		"workspace_list, topic_search, and work_thread are listed directly; find workspace_use and topic_read with tool_search when they are not listed."
	return agent.PromptBlock{Content: content}
}

// recordWorkspaceUse notes that a run started in dir, for workspace_list's recent workspaces.
func (r *consoleLocalRuntime) recordWorkspaceUse(dir string) {
	dir = strings.TrimSpace(dir)
	if r == nil || dir == "" {
		return
	}
	if err := r.currentWorkspaceStore().RecordUse(dir, time.Now()); err != nil {
		r.currentLogger().Warn("console_workspace_use_record_failed", "error", err.Error())
	}
}

// workspaceUseActivitySummary is what a finished workspace_use shows in the run's activity:
// "Using ~/proj/api".
func workspaceUseActivitySummary(event agent.Event) string {
	if strings.TrimSpace(event.ToolName) != ownertools.WorkspaceUseName || strings.TrimSpace(event.Error) != "" {
		return ""
	}
	var out struct {
		Activity string `json:"activity"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(event.Text)), &out) != nil {
		return ""
	}
	return strings.TrimSpace(out.Activity)
}
